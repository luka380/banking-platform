package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	accountpb "github.com/exbanka/contract/accountpb"
	kafkamsg "github.com/exbanka/contract/kafka"
	"github.com/exbanka/contract/shared/saga"
	"github.com/exbanka/stock-service/internal/model"
)

// fundSagaAccounts are the account numbers a contribution moves money between.
type fundSagaAccounts struct {
	fund, investor string
	bankRSD        string // for the fee
}

// sagaAccounts looks up the accounts of a stored contribution.
func (s *FundService) sagaAccounts(ctx context.Context, fund *model.InvestmentFund, c *model.FundContribution) (fundSagaAccounts, error) {
	var accts fundSagaAccounts
	fundAcct, err := s.accounts.GetAccount(ctx, &accountpb.GetAccountRequest{Id: fund.RSDAccountID})
	if err != nil {
		return accts, fmt.Errorf("get fund account: %w", err)
	}
	investorAcct, err := s.accounts.GetAccount(ctx, &accountpb.GetAccountRequest{Id: c.SourceOrTargetAccountID})
	if err != nil {
		return accts, fmt.Errorf("get account of the investor: %w", err)
	}
	accts.fund, accts.investor = fundAcct.AccountNumber, investorAcct.AccountNumber
	if !c.FeeRSD.IsZero() {
		if s.bankRSDAccountFn == nil {
			return accts, errors.New("bank RSD account resolver not wired (required for fee credit)")
		}
		if accts.bankRSD, _, err = s.bankRSDAccountFn(ctx); err != nil {
			return accts, fmt.Errorf("resolve bank RSD account: %w", err)
		}
	}
	return accts, nil
}

// buildFundSaga builds the same saga for a request and for its recovery.
func (s *FundService) buildFundSaga(c *model.FundContribution, accts fundSagaAccounts) (*saga.Saga, *saga.State) {
	if c.Direction == model.FundDirectionInvest {
		return s.buildInvestSaga(c.SagaID, investSagaParams{
			fundID: c.FundID, contribID: c.ID,
			posOwnerType: c.OwnerType, posOwnerID: c.OwnerID,
			srcAcctNumber: accts.investor, fundAcctNumber: accts.fund,
			amountNative: c.AmountNative, nativeCurrency: c.NativeCurrency,
			amountRSD: c.AmountRSD, units: c.Units,
		})
	}
	return s.buildRedeemSaga(c.SagaID, redeemSagaParams{
		fundID: c.FundID, contribID: c.ID,
		posOwnerType: c.OwnerType, posOwnerID: c.OwnerID,
		fundAcctNumber: accts.fund, targetAcctNumber: accts.investor, bankRSDAcctNumber: accts.bankRSD,
		amountRSD: c.AmountRSD, feeRSD: c.FeeRSD, units: c.Units, costRSD: c.CostRSD,
		payout: c.AmountNative, payoutCurrency: c.NativeCurrency,
	})
}

// perform runs the saga of a stored contribution and records how it ended. When an answer was
// lost, nobody knows: the contribution stays pending, and later says how that is told. false: to
// the investor, who gets the pending contribution and no error. true: to the recovery, as
// saga.ErrInterrupted; the investor has had his answer and hears about the end by a notice.
func (s *FundService) perform(ctx context.Context, c *model.FundContribution, accts fundSagaAccounts, later bool) error {
	sg, state := s.buildFundSaga(c, accts)
	err := sg.Execute(ctx, state)
	if errors.Is(err, saga.ErrInterrupted) {
		log.Printf("WARN: fund transaction %d will be finished later: %v", c.ID, err)
		if later {
			return err
		}
		return nil
	}
	if err != nil {
		s.finishContribution(ctx, c, model.FundContributionStatusFailed, later)
		return err
	}
	s.finishContribution(ctx, c, model.FundContributionStatusCompleted, later)
	return nil
}

// performLater is perform for the recovery. A refusal is an end, too.
func (s *FundService) performLater(ctx context.Context, c *model.FundContribution, accts fundSagaAccounts) error {
	err := s.perform(ctx, c, accts, true)
	if err != nil && !errors.Is(err, saga.ErrInterrupted) {
		log.Printf("fund transaction %d was refused: %v", c.ID, err)
		return nil
	}
	return err
}

func (s *FundService) finishContribution(ctx context.Context, c *model.FundContribution, status string, later bool) {
	ended, err := s.contribs.Finish(c.ID, status)
	if err != nil {
		log.Printf("WARN: fund transaction %d is %s but could not be marked: %v", c.ID, status, err)
		return // still pending; the recovery repeats it without moving money
	}
	c.Status, c.Waiting = status, false
	if !ended {
		return
	}
	if status == model.FundContributionStatusCompleted {
		s.publishContribution(ctx, c)
	}
	if !later {
		return
	}
	fund, err := s.repo.GetByID(c.FundID)
	if err != nil {
		log.Printf("WARN: notice for fund transaction %d: %v", c.ID, err)
		return
	}
	s.notifyInvestor(ctx, c, fund, map[string]string{
		model.FundDirectionInvest + model.FundContributionStatusCompleted: "FUND_INVESTMENT_COMPLETED",
		model.FundDirectionInvest + model.FundContributionStatusFailed:    "FUND_INVESTMENT_FAILED",
		model.FundDirectionRedeem + model.FundContributionStatusCompleted: "FUND_PAYOUT_COMPLETED",
		model.FundDirectionRedeem + model.FundContributionStatusFailed:    "FUND_PAYOUT_FAILED",
	}[c.Direction+status])
}

func (s *FundService) publishContribution(ctx context.Context, c *model.FundContribution) {
	if s.producer == nil {
		return
	}
	topic := kafkamsg.TopicStockFundRedeemed
	var payload any = kafkamsg.StockFundRedeemedMessage{
		MessageID:       uuid.NewString(),
		OccurredAt:      time.Now().UTC().Format(time.RFC3339),
		FundID:          c.FundID,
		OwnerType:       string(c.OwnerType),
		OwnerID:         c.OwnerID,
		AmountRSD:       c.AmountRSD.String(),
		FeeRSD:          c.FeeRSD.String(),
		TargetAccountID: c.SourceOrTargetAccountID,
		SagaID:          c.SagaID,
		ContributionID:  c.ID,
	}
	if c.Direction == model.FundDirectionInvest {
		fxRate := ""
		if c.FxRate != nil {
			fxRate = c.FxRate.String()
		}
		topic = kafkamsg.TopicStockFundInvested
		payload = kafkamsg.StockFundInvestedMessage{
			MessageID:      uuid.NewString(),
			OccurredAt:     time.Now().UTC().Format(time.RFC3339),
			FundID:         c.FundID,
			OwnerType:      string(c.OwnerType),
			OwnerID:        c.OwnerID,
			AmountNative:   c.AmountNative.String(),
			NativeCurrency: c.NativeCurrency,
			AmountRSD:      c.AmountRSD.String(),
			FxRate:         fxRate,
			SagaID:         c.SagaID,
			ContributionID: c.ID,
		}
	}
	if data, err := json.Marshal(payload); err == nil {
		publishSagaEvent(ctx, s.outbox, s.outboxDB, s.producer, topic, data, c.SagaID)
	}
}

// notifyInvestor tells the client, or the employee who acts for the bank.
func (s *FundService) notifyInvestor(ctx context.Context, c *model.FundContribution, fund *model.InvestmentFund, kind string) {
	if s.notifier == nil {
		return
	}
	msg := kafkamsg.GeneralNotificationMessage{
		Type:    kind,
		Data:    map[string]string{"fund_name": fund.Name, "amount_rsd": c.AmountRSD.StringFixed(2)},
		RefType: "fund",
		RefID:   fund.ID,
	}
	switch {
	case c.OwnerType == model.OwnerClient && c.OwnerID != nil:
		msg.UserID = *c.OwnerID
	case c.ActingEmployeeID != nil:
		msg.UserID, msg.SystemType = *c.ActingEmployeeID, "employee"
	default:
		return
	}
	if err := s.notifier.PublishGeneralNotification(ctx, msg); err != nil {
		log.Printf("WARN: notice %s for fund transaction %d: %v", kind, c.ID, err)
	}
}

// fundBusyFor is how long an unfinished transaction keeps others out of a fund. One that
// cannot end, as an account was closed for example, must not close the fund for everybody.
const fundBusyFor = time.Hour

// checkNothingPending refuses a transaction while a withdrawal of the same investor waits, or
// while the money of another transaction may be on its way: the cash of the fund would then
// not match its units, and somebody would get a wrong price.
func (s *FundService) checkNothingPending(fundID uint64, ownerType model.OwnerType, ownerID *uint64) error {
	pending, err := s.contribs.ListPendingOfFund(fundID)
	if err != nil {
		return err
	}
	for _, c := range pending {
		if c.Waiting && c.OwnerType == ownerType && ownerIDEqual(c.OwnerID, ownerID) {
			return ErrFundPayoutPending
		}
		if !c.Waiting && time.Since(c.CreatedAt) < fundBusyFor {
			return ErrFundBusy
		}
	}
	return nil
}

// FinishContributions goes on with every contribution that a request left pending: a lost
// answer, a process that ended, or a withdrawal that waits for sales.
func (s *FundService) FinishContributions(ctx context.Context) error {
	pending, err := s.contribs.ListPending(time.Now().Add(-unfinishedAfter))
	if err != nil {
		return err
	}
	var failed error
	for i := range pending {
		c := &pending[i]
		if c.Waiting {
			err = s.payOutWaiting(ctx, c.SagaID)
		} else {
			err = s.RecoverFundSaga(ctx, c.SagaID, c.ID)
		}
		if err != nil {
			failed = errors.Join(failed, fmt.Errorf("fund transaction %d: %w", c.ID, err))
		}
	}
	return failed
}

// payOutWaiting pays a withdrawal out once the fund has the money. When its sales have ended
// and the cash still does not suffice, it sells more; without anything to sell it gives up.
func (s *FundService) payOutWaiting(ctx context.Context, sagaID string) error {
	c, err := s.contribs.GetBySagaID(sagaID)
	if err != nil {
		return err
	}
	fund, err := s.repo.GetByID(c.FundID)
	if err != nil {
		return err
	}
	defer lockFund(fund.ID)()
	if c, err = s.contribs.GetBySagaID(sagaID); err != nil || !c.Waiting || c.Status != model.FundContributionStatusPending {
		return err
	}

	err = s.quoteRedemption(ctx, fund, c)
	switch {
	case errors.Is(err, ErrInsufficientFundCash):
		selling, err := s.contribs.FundIsSelling(fund.ID)
		if err != nil || selling {
			return err
		}
		cash, err := s.fundCashRSD(ctx, fund)
		if err != nil {
			return err
		}
		holdings, err := s.holdings.ListByFundFIFO(fund.ID)
		if err != nil {
			return err
		}
		sales, err := s.sellHoldings(ctx, fund, holdings, c.AmountRSD.Sub(cash), "liq-redeem")
		if err == nil && sales == 0 {
			s.finishContribution(ctx, c, model.FundContributionStatusFailed, true)
		}
		return err
	case errors.Is(err, ErrFundExceedsPosition), errors.Is(err, gorm.ErrRecordNotFound):
		s.finishContribution(ctx, c, model.FundContributionStatusFailed, true)
		return nil
	case err != nil:
		return err
	}
	accts, err := s.sagaAccounts(ctx, fund, c)
	if err != nil {
		return err
	}
	c.Waiting = false
	if err := s.contribs.Save(c); err != nil {
		return err
	}
	return s.performLater(ctx, c, accts)
}

// RecoverFundSaga brings a contribution whose saga stopped to its end: it goes on, or it
// finishes the undo when that had begun. Repeating it changes nothing.
func (s *FundService) RecoverFundSaga(ctx context.Context, sagaID string, contribID uint64) error {
	if sagaID == "" {
		return errors.New("recover fund saga: empty sagaID")
	}
	contrib, err := s.contribs.GetBySagaID(sagaID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil // nothing was begun
	}
	if err != nil {
		return fmt.Errorf("recover fund saga %s: load contribution: %w", sagaID, err)
	}
	fund, err := s.repo.GetByID(contrib.FundID)
	if err != nil {
		return fmt.Errorf("recover fund saga %s: load fund %d: %w", sagaID, contrib.FundID, err)
	}
	accts, err := s.sagaAccounts(ctx, fund, contrib)
	if err != nil {
		return fmt.Errorf("recover fund saga %s: %w", sagaID, err)
	}

	// A request that still works on it holds the lock.
	defer lockFund(fund.ID)()
	if contrib, err = s.contribs.GetBySagaID(sagaID); err != nil {
		return err
	}
	if contrib.Status == model.FundContributionStatusCompleted || contrib.Waiting {
		return nil
	}

	// From before the units existed: one unit per dinar.
	if contrib.Units.IsZero() {
		contrib.Units, contrib.CostRSD = contrib.AmountRSD, contrib.AmountRSD
	}

	rollingBack := false
	if chk, ok := s.sagaRepo.(sagaCompensationChecker); ok {
		if rollingBack, err = chk.HasCompensations(sagaID); err != nil {
			return fmt.Errorf("recover fund saga %s: compensation check: %w", sagaID, err)
		}
	}
	if rollingBack {
		sg, state := s.buildFundSaga(contrib, accts)
		if err := sg.Compensate(ctx, state); err != nil {
			return err
		}
		s.finishContribution(ctx, contrib, model.FundContributionStatusFailed, true)
		return nil
	}
	if contrib.Status == model.FundContributionStatusFailed {
		return nil
	}
	return s.performLater(ctx, contrib, accts)
}
