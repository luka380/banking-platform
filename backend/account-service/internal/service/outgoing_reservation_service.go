package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/shopspring/decimal"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/exbanka/account-service/internal/cache"
	"github.com/exbanka/account-service/internal/model"
	"github.com/exbanka/account-service/internal/repository"
	shared "github.com/exbanka/contract/shared"
)

// OutgoingReservationService owns the debit-side reservation lifecycle for
// cross-bank (SI-TX) money DEBIT legs — the spec's reserve-then-settle shape
// (Celina-5 OTC SAGA step 1 / transfer §2), debit-side mirror of
// IncomingReservationService:
//
//   - ReserveOutgoing: AvailableBalance -= amount (Balance unchanged); pending
//     row. The HOLD: money can't be spent elsewhere but hasn't left yet.
//     Idempotent on reservation_key.
//   - SettleOutgoing: the commit — Balance -= amount (Available already
//     reduced), writes a debit ledger entry, marks settled. Idempotent.
//   - ReleaseOutgoing: NO vote / rollback / abandoned — AvailableBalance +=
//     amount (Balance untouched), marks released. No ledger entry. Idempotent.
//
// Net effect: reserve→settle = a clean debit; reserve→release = a no-op on the
// customer's Balance, with only AvailableBalance dipping during the in-flight
// window.
type OutgoingReservationService struct {
	db          *gorm.DB
	accountRepo *repository.AccountRepository
	resRepo     *repository.OutgoingReservationRepository
	cache       *cache.RedisCache // optional; invalidated after every balance mutation
}

func NewOutgoingReservationService(
	db *gorm.DB,
	accountRepo *repository.AccountRepository,
	resRepo *repository.OutgoingReservationRepository,
) *OutgoingReservationService {
	return &OutgoingReservationService{db: db, accountRepo: accountRepo, resRepo: resRepo}
}

// WithCache wires the shared account Redis cache so reserve/settle/release
// (all of which move AvailableBalance and/or Balance) evict the cached account,
// keeping GetAccount/GetAccountByNumber reads fresh. Returns the service for chaining.
func (s *OutgoingReservationService) WithCache(c *cache.RedisCache) *OutgoingReservationService {
	s.cache = c
	return s
}

// ReserveOutgoing places a hold: reduces AvailableBalance (not Balance) under a
// FOR UPDATE lock after verifying sufficiency, and writes a pending row.
// Idempotent on key. Returns FailedPrecondition for insufficient available
// balance / inactive account / currency mismatch (caller maps to a NO vote),
// NotFound if the account is missing.
func (s *OutgoingReservationService) ReserveOutgoing(
	ctx context.Context,
	accountNumber string,
	amount decimal.Decimal,
	currency, key string,
) (*model.OutgoingReservation, error) {
	amount = model.Money(amount)
	if !amount.IsPositive() {
		return nil, status.Error(codes.InvalidArgument, "amount must be > 0")
	}
	if existing, err := s.resRepo.GetByKey(key); err == nil {
		return replayedHold(existing)
	}

	var out *model.OutgoingReservation
	var acctID uint64
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var acct model.Account
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("account_number = ?", accountNumber).First(&acct).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return status.Error(codes.NotFound, "account_not_found")
			}
			return err
		}
		acctID = acct.ID
		if acct.CheckUsable(ctx) != nil {
			return status.Error(codes.FailedPrecondition, "account_inactive")
		}
		if acct.CurrencyCode != currency {
			return status.Errorf(codes.FailedPrecondition,
				"currency_not_supported: account %s is %s, requested %s",
				accountNumber, acct.CurrencyCode, currency)
		}
		// Enforce the daily/monthly spending limit for client accounts, mirroring
		// the authoritative check in repository.UpdateBalance — so cross-bank
		// (SI-TX) outflows are gated like domestic debits. Checked and counted at
		// reserve: several held payments together must fit. FailedPrecondition so
		// the interbank caller maps it to a NO vote, like insufficient funds.
		// Message is generic — never leak our client's spending/limits to a peer bank.
		if !acct.IsBankAccount {
			if !acct.DailyLimit.IsZero() && acct.DailySpending.Add(amount).GreaterThan(acct.DailyLimit) {
				return status.Error(codes.FailedPrecondition, "daily_spending_limit_exceeded")
			}
			if !acct.MonthlyLimit.IsZero() && acct.MonthlySpending.Add(amount).GreaterThan(acct.MonthlyLimit) {
				return status.Error(codes.FailedPrecondition, "monthly_spending_limit_exceeded")
			}
		}
		if acct.AvailableBalance.LessThan(amount) {
			return status.Errorf(codes.FailedPrecondition,
				"insufficient available balance: have %s, need %s", acct.AvailableBalance, amount)
		}
		acct.AvailableBalance = acct.AvailableBalance.Sub(amount)
		acct.Spend(amount)
		saveRes := tx.Save(&acct)
		if saveRes.Error != nil {
			return saveRes.Error
		}
		if saveRes.RowsAffected == 0 {
			return shared.ErrOptimisticLock
		}
		res := &model.OutgoingReservation{
			AccountNumber:  accountNumber,
			Amount:         amount,
			Currency:       currency,
			ReservationKey: key,
			Status:         model.OutgoingReservationStatusPending,
			Counted:        true,
		}
		if err := s.resRepo.WithTx(tx).Create(res); err != nil {
			return err
		}
		out = res
		return nil
	})
	if err != nil {
		// Race: a concurrent caller inserted the same key. Re-fetch for idempotency.
		if existing, getErr := s.resRepo.GetByKey(key); getErr == nil {
			return replayedHold(existing)
		}
		return nil, err
	}
	// AvailableBalance dropped → drop the stale cached account.
	evictAccountCache(s.cache, acctID, accountNumber)
	return out, nil
}

// replayedHold answers a repeated reserve. A hold that was given back holds no money
// any more, so its transaction must not go on.
func replayedHold(res *model.OutgoingReservation) (*model.OutgoingReservation, error) {
	if res.Status == model.OutgoingReservationStatusReleased {
		return nil, status.Error(codes.FailedPrecondition, "outgoing_reservation already released")
	}
	return res, nil
}

// CheckNotReleased refuses a key whose hold was already given back.
func (s *OutgoingReservationService) CheckNotReleased(key string) error {
	res, err := s.resRepo.GetByKey(key)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err == nil {
		_, err = replayedHold(res)
	}
	return err
}

// lockHold reads the reservation again after its account was locked: another request
// may have settled or released it in the meantime.
func lockHold(tx *gorm.DB, key string) (string, error) {
	var res model.OutgoingReservation
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("reservation_key = ?", key).First(&res).Error
	return res.Status, err
}

// SettleOutgoing finalizes a pending reservation: debits Balance (Available was
// already reduced at reserve), writes a debit ledger entry, marks settled.
// Idempotent on key — a second call after settle returns nil.
func (s *OutgoingReservationService) SettleOutgoing(ctx context.Context, key string) (*model.Account, error) {
	res, err := s.resRepo.GetByKey(key)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, status.Error(codes.NotFound, "outgoing_reservation not found")
		}
		return nil, err
	}
	if res.Status == model.OutgoingReservationStatusSettled {
		return s.accountRepo.GetByNumber(res.AccountNumber)
	}
	if res.Status != model.OutgoingReservationStatusPending {
		return nil, status.Errorf(codes.FailedPrecondition, "outgoing_reservation already %s", res.Status)
	}

	var outAcct *model.Account
	err = s.db.Transaction(func(tx *gorm.DB) error {
		var acct model.Account
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("account_number = ?", res.AccountNumber).First(&acct).Error; err != nil {
			return err
		}
		if now, err := lockHold(tx, res.ReservationKey); err != nil {
			return err
		} else if now == model.OutgoingReservationStatusSettled {
			outAcct = &acct
			return nil
		} else if now != model.OutgoingReservationStatusPending {
			return status.Errorf(codes.FailedPrecondition, "outgoing_reservation already %s", now)
		}
		before := acct.Balance
		// AvailableBalance was already reduced at reserve; settle only moves
		// Balance down to match (the money now actually leaves).
		acct.Balance = acct.Balance.Sub(res.Amount)
		if !res.Counted { // held by an older version
			acct.Spend(res.Amount)
		}
		saveRes := tx.Save(&acct)
		if saveRes.Error != nil {
			return saveRes.Error
		}
		if saveRes.RowsAffected == 0 {
			return shared.ErrOptimisticLock
		}
		entry := &model.LedgerEntry{
			AccountNumber:  res.AccountNumber,
			EntryType:      "debit",
			Amount:         res.Amount,
			BalanceBefore:  before,
			BalanceAfter:   acct.Balance,
			Description:    fmt.Sprintf("Inter-bank debit (tx=%s)", res.ReservationKey),
			ReferenceID:    res.ReservationKey,
			ReferenceType:  "interbank_debit",
			IdempotencyKey: "outgoing-" + res.ReservationKey,
		}
		if err := tx.Create(entry).Error; err != nil {
			return err
		}
		if err := s.resRepo.WithTx(tx).MarkSettled(tx, res.ReservationKey); err != nil {
			return err
		}
		outAcct = &acct
		return nil
	})
	if err == nil && outAcct != nil {
		// Balance debited → drop the stale cached account.
		evictAccountCache(s.cache, outAcct.ID, outAcct.AccountNumber)
	}
	return outAcct, err
}

// ReleaseOutgoing returns a pending hold to AvailableBalance (Balance never
// changed) and marks the row released. Idempotent: no-op on non-pending rows.
// Used on NO vote / ROLLBACK_TX / abandoned holds.
func (s *OutgoingReservationService) ReleaseOutgoing(ctx context.Context, key string) error {
	res, err := s.resRepo.GetByKey(key)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return status.Error(codes.NotFound, "outgoing_reservation not found")
		}
		return err
	}
	if res.Status != model.OutgoingReservationStatusPending {
		return nil // already settled/released — idempotent
	}
	var acctID uint64
	err = s.db.Transaction(func(tx *gorm.DB) error {
		var acct model.Account
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("account_number = ?", res.AccountNumber).First(&acct).Error; err != nil {
			return err
		}
		if now, err := lockHold(tx, res.ReservationKey); err != nil || now != model.OutgoingReservationStatusPending {
			return err
		}
		acctID = acct.ID
		acct.AvailableBalance = acct.AvailableBalance.Add(res.Amount)
		if res.Counted {
			acct.Unspend(res.Amount, res.CreatedAt, time.Now())
		}
		saveRes := tx.Save(&acct)
		if saveRes.Error != nil {
			return saveRes.Error
		}
		if saveRes.RowsAffected == 0 {
			return shared.ErrOptimisticLock
		}
		return s.resRepo.WithTx(tx).MarkReleased(tx, res.ReservationKey)
	})
	if err == nil {
		// AvailableBalance restored → drop the stale cached account.
		evictAccountCache(s.cache, acctID, res.AccountNumber)
	}
	return err
}

// ListStalePending lists the oldest holds that are still open. Only interbank-service
// knows how their transactions ended, so it decides what happens to them.
func (s *OutgoingReservationService) ListStalePending(before time.Time, limit int) ([]model.OutgoingReservation, error) {
	return s.resRepo.ListStalePendingOlderThan(before, limit)
}
