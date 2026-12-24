package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"google.golang.org/grpc/codes"

	accountpb "github.com/exbanka/contract/accountpb"
	exchangepb "github.com/exbanka/contract/exchangepb"
	"github.com/exbanka/contract/shared/saga"
	"github.com/exbanka/contract/shared/svcerr"
	"github.com/exbanka/stock-service/internal/model"
	stocksaga "github.com/exbanka/stock-service/internal/saga"
)

// RedeemInput captures the parameters of a single Redeem call.
type RedeemInput struct {
	FundID          uint64
	ActorUserID     uint64
	ActorSystemType string
	AmountRSD       decimal.Decimal
	All             bool // the whole share instead of AmountRSD
	TargetAccountID uint64
	OnBehalfOfType  string // "self" | "bank"
}

// Redeem pays AmountRSD out of the caller's share of the fund, at what the share is worth now.
//  1. The fund sells securities when its cash does not cover the amount.
//  2. The saga takes the units from the position, the amount from the account of the fund,
//     and pays the amount without the fee to the target account, in its currency, which the bank changes over its own accounts. The fee
//     (fund_redemption_fee_pct; the bank pays none) goes to the bank.
//
// Every step can be undone and repeated. When the sales take longer, or an answer of
// account-service is lost, the contribution stays "pending" and FinishContributions goes on.
func (s *FundService) Redeem(ctx context.Context, in RedeemInput) (*model.FundContribution, error) {
	if s.sagaRepo == nil || s.accounts == nil || s.contribs == nil || s.positions == nil {
		return nil, errSagaDepsNotWired
	}
	fund, err := s.repo.GetByID(in.FundID)
	if err != nil {
		return nil, fmt.Errorf("fund not found: %v: %w", err, ErrFundNotFound)
	}
	// Closed-end funds never allow mid-life redemptions — the supervisor
	// liquidates the whole pool at maturity and distributes pro-rata.
	if fund.FundType == model.FundTypeClosed && fund.FundStatus != model.FundStatusOpen {
		return nil, fmt.Errorf("closed funds do not allow mid-life redemptions (status=%s): %w", fund.FundStatus, ErrFundInactive)
	}
	if !fund.Active {
		return nil, fmt.Errorf("fund is inactive: %w", ErrFundInactive)
	}
	if !in.All && in.AmountRSD.LessThanOrEqual(decimal.Zero) {
		return nil, fmt.Errorf("amount_rsd must be positive: %w", ErrFundInvalidInput)
	}

	// Resolve the position owner. Self-redeem is the actor (client owner);
	// bank-on-behalf is the bank owner (OwnerType=bank, owner_id=NULL).
	posOwnerType, posOwnerID := model.OwnerFromLegacy(in.ActorUserID, in.ActorSystemType)
	if in.OnBehalfOfType == "bank" {
		if in.ActorSystemType == string(model.OwnerClient) {
			return nil, ErrOnlyEmployeesActForBank
		}
		posOwnerType, posOwnerID = model.OwnerBank, nil
	}
	pos, err := s.positions.GetByFundAndOwner(in.FundID, posOwnerType, posOwnerID)
	if err != nil {
		return nil, fmt.Errorf("no position: %w", err)
	}
	amount, _, err := s.redeemable(ctx, fund, pos, in.AmountRSD, in.All)
	if err != nil {
		return nil, err
	}

	targetAcct, err := s.accounts.GetAccount(ctx, &accountpb.GetAccountRequest{Id: in.TargetAccountID})
	if err != nil {
		return nil, fmt.Errorf("get target account: %w", err)
	}
	payoutCurrency := targetAcct.GetCurrencyCode()
	if err := checkInvestorAccount(targetAcct, posOwnerType, posOwnerID, payoutCurrency); err != nil {
		return nil, err
	}

	cash, err := s.fundCashRSD(ctx, fund)
	if err != nil {
		return nil, fmt.Errorf("get fund account: %w", err)
	}
	if cash.LessThan(amount) {
		// With All the shares may bring less than they are worth now (commission, price).
		// The share is valued again below.
		if err := s.LiquidateAndAwait(ctx, fund, amount.Sub(cash), "liq-redeem"); err != nil && !errors.Is(err, ErrInsufficientFundCash) {
			return nil, err
		}
	}

	defer lockFund(fund.ID)()
	if err := s.checkNothingPending(fund.ID, posOwnerType, posOwnerID); err != nil {
		return nil, err
	}
	contrib := &model.FundContribution{
		FundID:                  in.FundID,
		OwnerType:               posOwnerType,
		OwnerID:                 posOwnerID,
		ActingEmployeeID:        actingEmployee(in.ActorUserID, in.ActorSystemType),
		Direction:               model.FundDirectionRedeem,
		NativeCurrency:          payoutCurrency,
		AmountRSD:               in.AmountRSD,
		WholeShare:              in.All,
		SourceOrTargetAccountID: in.TargetAccountID,
		SagaID:                  uuid.NewString(),
		Status:                  model.FundContributionStatusPending,
	}
	switch err := s.quoteRedemption(ctx, fund, contrib); {
	case errors.Is(err, ErrInsufficientFundCash):
		selling, sellErr := s.contribs.FundIsSelling(fund.ID)
		if sellErr != nil || !selling {
			return nil, err
		}
		contrib.Waiting = true
		if err := s.contribs.Create(contrib); err != nil {
			return nil, err
		}
		s.notifyInvestor(ctx, contrib, fund, "FUND_PAYOUT_DELAYED")
		return contrib, nil
	case err != nil:
		return nil, err
	}
	accts, err := s.sagaAccounts(ctx, fund, contrib)
	if err != nil {
		return nil, err
	}
	if err := s.contribs.Create(contrib); err != nil {
		return nil, err
	}
	return contrib, s.perform(ctx, contrib, accts, false)
}

// quoteRedemption sets what a withdrawal takes from the share and pays at this moment. The
// price may have changed since the investor asked, or another withdrawal may have come first.
func (s *FundService) quoteRedemption(ctx context.Context, fund *model.InvestmentFund, c *model.FundContribution) error {
	pos, err := s.positions.GetByFundAndOwner(fund.ID, c.OwnerType, c.OwnerID)
	if err != nil {
		return fmt.Errorf("no position: %w", err)
	}
	amount, units, err := s.redeemable(ctx, fund, pos, c.AmountRSD, c.WholeShare)
	if err != nil {
		return err
	}
	if c.WholeShare {
		c.AmountRSD = amount // for a withdrawal that has to wait
	}
	cash, err := s.fundCashRSD(ctx, fund)
	if err != nil {
		return fmt.Errorf("get fund account: %w", err)
	}
	if cash.LessThan(amount) {
		return ErrInsufficientFundCash
	}
	cost := pos.TotalContributedRSD
	if units.LessThan(pos.Units) {
		cost = pos.TotalContributedRSD.Mul(units).DivRound(pos.Units, 4)
	}

	feeRSD := decimal.Zero
	// Only client owners pay redemption fees; the bank as owner exits free.
	if c.OwnerType == model.OwnerClient && s.settings != nil {
		feePct, err := s.settings.GetDecimal("fund_redemption_fee_pct")
		if err == nil && !feePct.IsZero() {
			feeRSD = amount.Mul(feePct).Round(4)
		}
	}

	payout := amount.Sub(feeRSD)
	var fxRate *decimal.Decimal
	if c.NativeCurrency != "RSD" {
		if s.exchange == nil {
			return svcerr.New(codes.Internal, "cross-currency redeem requires exchange client")
		}
		conv, err := s.exchange.Convert(ctx, &exchangepb.ConvertRequest{
			FromCurrency: "RSD", ToCurrency: c.NativeCurrency, Amount: payout.String(),
		})
		if err != nil {
			return fmt.Errorf("FX convert: %w", err)
		}
		if payout, err = decimal.NewFromString(conv.ConvertedAmount); err != nil || !payout.IsPositive() {
			return svcerr.New(codes.Internal, "exchange returned an invalid payout")
		}
		if rate, err := decimal.NewFromString(conv.EffectiveRate); err == nil {
			fxRate = &rate
		}
	}
	c.AmountRSD, c.Units, c.CostRSD, c.FeeRSD = amount, units, cost, feeRSD
	c.AmountNative, c.FxRate = payout, fxRate
	return nil
}

// redeemable returns the amount to pay out and the units it takes from the position.
func (s *FundService) redeemable(ctx context.Context, fund *model.InvestmentFund, pos *model.ClientFundPosition, asked decimal.Decimal, all bool) (amount, units decimal.Decimal, err error) {
	worth, _, err := s.shareValue(ctx, fund, pos.Units)
	if err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	worth = worth.RoundDown(2)
	if all && worth.IsPositive() {
		return worth, pos.Units, nil
	}
	if !worth.IsPositive() || asked.GreaterThan(worth) {
		return decimal.Zero, decimal.Zero, fmt.Errorf("the share is worth %s RSD now: %w", worth.StringFixed(2), ErrFundExceedsPosition)
	}
	if asked.Equal(worth) {
		return asked, pos.Units, nil
	}
	units = pos.Units.Mul(asked).Div(worth).RoundUp(unitPlaces)
	return asked, decimal.Min(units, pos.Units), nil
}

// redeemSagaParams bundles what buildRedeemSaga needs, so Redeem (from the
// request) and RecoverRedeemSaga (from the persisted contribution) build the
// identical saga.
type redeemSagaParams struct {
	fundID            uint64
	contribID         uint64
	posOwnerType      model.OwnerType
	posOwnerID        *uint64
	fundAcctNumber    string
	targetAcctNumber  string
	bankRSDAcctNumber string
	amountRSD         decimal.Decimal
	feeRSD            decimal.Decimal // part of amountRSD
	units             decimal.Decimal
	costRSD           decimal.Decimal
	payout            decimal.Decimal // amountRSD without the fee, in the currency of the target account
	payoutCurrency    string
}

// buildRedeemSaga assembles the fund-redeem saga under sagaID. Every money step
// is idempotency-keyed, so a crash-recovery forward-resume replays safely.
// state["order_id"]=contribID so saga_logs rows carry it for recovery lookup.
func (s *FundService) buildRedeemSaga(sagaID string, p redeemSagaParams) (*saga.Saga, *saga.State) {
	debitMemo := fmt.Sprintf("Redeem fund #%d (saga=%s)", p.fundID, sagaID)
	debitKey := fmt.Sprintf("redeem-%s-debit-fund", sagaID)
	creditMemo := fmt.Sprintf("Redemption from fund #%d (saga=%s)", p.fundID, sagaID)
	creditKey := fmt.Sprintf("redeem-%s-credit-target", sagaID)
	compFundMemo := fmt.Sprintf("Comp redeem fund saga=%s", sagaID)
	compFundKey := fmt.Sprintf("redeem-%s-comp-fund", sagaID)
	compTargetMemo := fmt.Sprintf("Comp redeem target saga=%s", sagaID)
	compTargetKey := fmt.Sprintf("redeem-%s-comp-target", sagaID)
	feeKey := fmt.Sprintf("redeem-%s-fee", sagaID)
	feeMemo := fmt.Sprintf("Fund redemption fee saga=%s", sagaID)

	state := saga.NewState()
	state.Set("order_id", p.contribID)
	state.Set("step:upsert_position:amount", p.costRSD)
	state.Set("step:upsert_position:currency", "RSD")
	state.Set("step:debit_fund:amount", p.amountRSD)
	state.Set("step:debit_fund:currency", "RSD")
	state.Set("step:credit_target:amount", p.payout)
	state.Set("step:credit_target:currency", p.payoutCurrency)
	if !p.feeRSD.IsZero() {
		state.Set("step:credit_bank_fee:amount", p.feeRSD)
		state.Set("step:credit_bank_fee:currency", "RSD")
	}

	sg := saga.NewSagaWithID(sagaID, stocksaga.NewRecorder(s.sagaRepo)).
		WithInterrupt(saga.Uncertain).
		Add(saga.Step{
			// First, so that two withdrawals cannot both take the same units.
			Name: saga.StepUpsertPosition,
			Forward: func(context.Context, *saga.State) error {
				return s.positions.DecrementContribution(p.fundID, p.posOwnerType, p.posOwnerID, p.costRSD, p.units, p.contribID)
			},
			Backward: func(context.Context, *saga.State) error {
				return s.positions.RestoreContribution(p.contribID)
			},
		}).
		Add(saga.Step{
			Name: saga.StepDebitFund,
			Forward: func(ctx context.Context, _ *saga.State) error {
				_, e := s.accounts.DebitAccount(ctx, p.fundAcctNumber, p.amountRSD, debitMemo, debitKey)
				return e
			},
			Backward: func(ctx context.Context, _ *saga.State) error {
				_, e := s.accounts.CreditAccount(ctx, p.fundAcctNumber, p.amountRSD, compFundMemo, compFundKey)
				return e
			},
		})
	if p.payoutCurrency != "RSD" {
		sg = addExchangeSteps(sg, s.accounts, s.bankAccounts, saga.StepBankTakesCurrency, saga.StepBankGivesCurrency,
			money{p.amountRSD.Sub(p.feeRSD), "RSD"}, money{p.payout, p.payoutCurrency},
			func() string { return creditMemo }, "redeem-"+sagaID)
	}
	sg = sg.
		Add(saga.Step{
			Name: saga.StepCreditTarget,
			Forward: func(ctx context.Context, _ *saga.State) error {
				_, e := s.accounts.CreditAccount(ctx, p.targetAcctNumber, p.payout, creditMemo, creditKey)
				return e
			},
			Backward: func(ctx context.Context, _ *saga.State) error {
				_, e := s.accounts.DebitAccount(ctx, p.targetAcctNumber, p.payout, compTargetMemo, compTargetKey)
				return e
			},
		}).
		AddIf(!p.feeRSD.IsZero(), saga.Step{
			Name: saga.StepCreditBankFee,
			Forward: func(ctx context.Context, _ *saga.State) error {
				_, e := s.accounts.CreditAccount(ctx, p.bankRSDAcctNumber, p.feeRSD, feeMemo, feeKey)
				return e
			},
			// Last money step. Nothing after it to fail, so no Backward needed.
		})

	return sg, state
}

// ErrInsufficientFundCash is returned when the fund has too little cash and could not sell
// enough of its securities in time.
var ErrInsufficientFundCash = svcerr.New(codes.FailedPrecondition, "insufficient_fund_cash")
