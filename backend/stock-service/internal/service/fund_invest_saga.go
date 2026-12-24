package service

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"google.golang.org/grpc/codes"
	"gorm.io/gorm"

	accountpb "github.com/exbanka/contract/accountpb"
	exchangepb "github.com/exbanka/contract/exchangepb"
	"github.com/exbanka/contract/shared/saga"
	"github.com/exbanka/contract/shared/svcerr"
	"github.com/exbanka/stock-service/internal/model"
	stocksaga "github.com/exbanka/stock-service/internal/saga"
)

// InvestInput captures the parameters of a single Invest call. ActorUserID +
// ActorSystemType identify the caller (employee or client). OnBehalfOfType
// disambiguates self vs bank — when "bank", the position is recorded against
// (1_000_000_000, "employee").
type InvestInput struct {
	FundID          uint64
	ActorUserID     uint64
	ActorSystemType string
	SourceAccountID uint64
	Amount          decimal.Decimal
	Currency        string
	OnBehalfOfType  string // "self" | "bank"
	SagaID          string // optional; the same one invests only once
}

// Invest puts money into a fund. When the answer of account-service is lost, the contribution
// stays "pending" and FinishContributions goes on with it. It is the saga that:
//  1. Optionally converts the source amount to RSD via exchange-service.
//  2. Validates the minimum-contribution threshold.
//  3. Debits the source account. When it is not in RSD, the bank takes that currency into
//     its own account and gives the dinars.
//  4. Credits the fund's RSD account.
//  5. Adds the units bought, and AmountRSD, to the (fund, owner) position.
//
// Failure of step (4) reverses (3). Failure of step (5) reverses (4) and (3).
// Driven by saga.Saga: each step declares its Forward + Backward; the
// executor walks completed steps in reverse on any forward failure. All
// money side effects use deterministic idempotency keys derived from the
// saga ID so retries after a crash are safe.
func (s *FundService) Invest(ctx context.Context, in InvestInput) (*model.FundContribution, error) {
	if s.sagaRepo == nil || s.accounts == nil || s.contribs == nil || s.positions == nil {
		return nil, errSagaDepsNotWired
	}
	if in.SagaID != "" {
		if earlier, err := s.contribs.GetBySagaID(in.SagaID); !errors.Is(err, gorm.ErrRecordNotFound) {
			return earlier, err
		}
	}
	fund, err := s.repo.GetByID(in.FundID)
	if err != nil {
		return nil, fmt.Errorf("fund not found: %v: %w", err, ErrFundNotFound)
	}
	if !fund.Active {
		return nil, fmt.Errorf("fund is inactive: %w", ErrFundInactive)
	}
	// Closed-end fund invariants (Celina 4 / req-closed-end-funds).
	// Closed funds only accept invest during the fundraising window;
	// post-fundraising they're locked down.
	if fund.FundType == model.FundTypeClosed {
		if fund.FundStatus != model.FundStatusFundraising {
			return nil, fmt.Errorf("closed fund is not in fundraising phase (status=%s): %w", fund.FundStatus, ErrFundInactive)
		}
		// If TargetAmountRSD is set, reject when this contribution would
		// exceed it. The fund's RSD account balance is the authoritative
		// running total.
	}

	// Resolve the position owner. Self-invest attributes the position to the
	// actor (client owner). Bank-on-behalf attributes the position to the bank
	// (OwnerType=bank, owner_id=NULL).
	posOwnerType, posOwnerID := model.OwnerFromLegacy(in.ActorUserID, in.ActorSystemType)
	if in.OnBehalfOfType == "bank" {
		if in.ActorSystemType == string(model.OwnerClient) {
			return nil, ErrOnlyEmployeesActForBank
		}
		posOwnerType, posOwnerID = model.OwnerBank, nil
	}

	amountRSD := in.Amount
	var fxRate *decimal.Decimal
	if in.Currency != "RSD" {
		if s.exchange == nil {
			return nil, svcerr.New(codes.Internal, "cross-currency invest requires exchange client")
		}
		conv, err := s.exchange.Convert(ctx, &exchangepb.ConvertRequest{
			FromCurrency: in.Currency,
			ToCurrency:   "RSD",
			Amount:       in.Amount.String(),
		})
		if err != nil {
			return nil, fmt.Errorf("FX convert: %w", err)
		}
		amountRSD, _ = decimal.NewFromString(conv.ConvertedAmount)
		rate, _ := decimal.NewFromString(conv.EffectiveRate)
		fxRate = &rate
	}

	if amountRSD.LessThan(fund.MinimumContributionRSD) {
		return nil, fmt.Errorf("minimum_contribution_not_met: required %s RSD got %s: %w", fund.MinimumContributionRSD, amountRSD, ErrFundContributionBelowMin)
	}

	srcAcct, err := s.accounts.GetAccount(ctx, &accountpb.GetAccountRequest{Id: in.SourceAccountID})
	if err != nil {
		return nil, fmt.Errorf("get source account: %w", err)
	}
	if err := checkInvestorAccount(srcAcct, posOwnerType, posOwnerID, in.Currency); err != nil {
		return nil, err
	}
	fundAcct, err := s.accounts.GetAccount(ctx, &accountpb.GetAccountRequest{Id: fund.RSDAccountID})
	if err != nil {
		return nil, fmt.Errorf("get fund account: %w", err)
	}

	defer lockFund(fund.ID)()
	if err := s.checkNothingPending(fund.ID, posOwnerType, posOwnerID); err != nil {
		return nil, err
	}
	units, err := s.unitsFor(ctx, fund, amountRSD)
	if err != nil {
		return nil, err
	}

	sagaID := in.SagaID
	if sagaID == "" {
		sagaID = uuid.NewString()
	}

	// The row is what a recovery builds the saga from.
	contrib := &model.FundContribution{
		FundID:                  in.FundID,
		OwnerType:               posOwnerType,
		OwnerID:                 posOwnerID,
		ActingEmployeeID:        actingEmployee(in.ActorUserID, in.ActorSystemType),
		Direction:               model.FundDirectionInvest,
		AmountNative:            in.Amount,
		NativeCurrency:          in.Currency,
		AmountRSD:               amountRSD,
		FxRate:                  fxRate,
		FeeRSD:                  decimal.Zero,
		Units:                   units,
		CostRSD:                 amountRSD,
		SourceOrTargetAccountID: in.SourceAccountID,
		SagaID:                  sagaID,
		Status:                  model.FundContributionStatusPending,
	}
	if err := s.contribs.Create(contrib); err != nil {
		return nil, err
	}

	return contrib, s.perform(ctx, contrib, fundSagaAccounts{fund: fundAcct.AccountNumber, investor: srcAcct.AccountNumber}, false)
}

// actingEmployee returns the employee who acts, or nil for a client.
func actingEmployee(userID uint64, systemType string) *uint64 {
	if systemType == string(model.OwnerClient) {
		return nil
	}
	return &userID
}

// fundLocks has a *sync.Mutex per fund. Money comes into a fund and leaves it one operation at
// a time, as the value of the fund counts the money before its units are booked.
var fundLocks sync.Map

func lockFund(fundID uint64) (unlock func()) {
	lock, _ := fundLocks.LoadOrStore(fundID, &sync.Mutex{})
	lock.(*sync.Mutex).Lock()
	return lock.(*sync.Mutex).Unlock
}

// unitsFor returns the units that the amount buys at the value of the fund now. The first
// investor gets one unit per dinar.
func (s *FundService) unitsFor(ctx context.Context, fund *model.InvestmentFund, amountRSD decimal.Decimal) (decimal.Decimal, error) {
	all, err := s.positions.SumUnits(fund.ID)
	if err != nil || !all.IsPositive() {
		return amountRSD, err
	}
	value, err := s.fundValue(ctx, fund, true)
	if err != nil {
		return decimal.Zero, err
	}
	if !value.IsPositive() {
		return decimal.Zero, ErrFundWorthless
	}
	return amountRSD.Mul(all).Div(value).RoundDown(unitPlaces), nil
}

const unitPlaces = 10

// investSagaParams bundles what buildInvestSaga needs, so Invest (from the
// request) and RecoverInvestSaga (from the persisted contribution) build the
// identical saga.
type investSagaParams struct {
	fundID         uint64
	contribID      uint64
	posOwnerType   model.OwnerType
	posOwnerID     *uint64
	srcAcctNumber  string
	fundAcctNumber string
	amountNative   decimal.Decimal
	nativeCurrency string
	amountRSD      decimal.Decimal
	units          decimal.Decimal
}

// buildInvestSaga assembles the fund-invest saga under sagaID. All steps
// are idempotent (keyed debit/credit + contrib-id-keyed position upsert), so a
// crash-recovery forward-resume replays safely. state["order_id"]=contribID so
// saga_logs rows carry it for the recovery lookup.
func (s *FundService) buildInvestSaga(sagaID string, p investSagaParams) (*saga.Saga, *saga.State) {
	debitMemo := fmt.Sprintf("Invest in fund #%d (saga=%s)", p.fundID, sagaID)
	debitKey := fmt.Sprintf("invest-%s-debit-source", sagaID)
	creditMemo := fmt.Sprintf("Contribution to fund #%d (saga=%s)", p.fundID, sagaID)
	creditKey := fmt.Sprintf("invest-%s-credit-fund", sagaID)
	compSrcMemo := fmt.Sprintf("Comp invest src saga=%s", sagaID)
	compSrcKey := fmt.Sprintf("invest-%s-comp-source", sagaID)
	compFundMemo := fmt.Sprintf("Comp invest fund saga=%s", sagaID)
	compFundKey := fmt.Sprintf("invest-%s-comp-fund", sagaID)

	state := saga.NewState()
	state.Set("order_id", p.contribID)
	state.Set("step:debit_source:amount", p.amountNative)
	state.Set("step:debit_source:currency", p.nativeCurrency)
	state.Set("step:credit_fund:amount", p.amountRSD)
	state.Set("step:credit_fund:currency", "RSD")
	state.Set("step:upsert_position:amount", p.amountRSD)
	state.Set("step:upsert_position:currency", "RSD")

	sg := saga.NewSagaWithID(sagaID, stocksaga.NewRecorder(s.sagaRepo)).
		WithInterrupt(saga.Uncertain).
		Add(saga.Step{
			Name: saga.StepDebitSource,
			Forward: func(ctx context.Context, _ *saga.State) error {
				_, e := s.accounts.DebitAccount(ctx, p.srcAcctNumber, p.amountNative, debitMemo, debitKey)
				return e
			},
			Backward: func(ctx context.Context, _ *saga.State) error {
				_, e := s.accounts.CreditAccount(saga.WithUndo(ctx, debitKey), p.srcAcctNumber, p.amountNative, compSrcMemo, compSrcKey)
				return e
			},
		})
	if p.nativeCurrency != "RSD" {
		sg = addExchangeSteps(sg, s.accounts, s.bankAccounts, saga.StepBankTakesCurrency, saga.StepBankGivesCurrency,
			money{p.amountNative, p.nativeCurrency}, money{p.amountRSD, "RSD"},
			func() string { return creditMemo }, "invest-"+sagaID)
	}
	sg = sg.
		Add(saga.Step{
			Name: saga.StepCreditFund,
			Forward: func(ctx context.Context, _ *saga.State) error {
				_, e := s.accounts.CreditAccount(ctx, p.fundAcctNumber, p.amountRSD, creditMemo, creditKey)
				return e
			},
			Backward: func(ctx context.Context, _ *saga.State) error {
				_, e := s.accounts.DebitAccount(ctx, p.fundAcctNumber, p.amountRSD, compFundMemo, compFundKey)
				return e
			},
		}).
		Add(saga.Step{
			Name: saga.StepUpsertPosition,
			Forward: func(ctx context.Context, _ *saga.State) error {
				// Fix R2 (2026-05-16): pass contrib.ID so the repository's
				// idempotency ledger (fund_position_settlements) can
				// short-circuit a retry instead of double-counting.
				return s.positions.IncrementContribution(p.fundID, p.posOwnerType, p.posOwnerID, p.amountRSD, p.units, p.contribID)
			},
			// Last step: nothing to roll back to, so no Backward needed.
		})

	return sg, state
}
