package service

import (
	"context"
	"fmt"

	"github.com/shopspring/decimal"

	accountpb "github.com/exbanka/contract/accountpb"
	"github.com/exbanka/contract/shared/orderkind"
	"github.com/exbanka/contract/shared/saga"
	"github.com/exbanka/stock-service/internal/model"
	stocksaga "github.com/exbanka/stock-service/internal/saga"
)

// ForexFillService handles the settlement side of a forex fill.
//
// Forex orders follow the same placement pipeline as stocks (reservations +
// saga) but their fill is a pure intra-user transfer: the buyer pays in the
// pair's quote currency and receives base currency on their own base
// account. No holding row is touched, no exchange-service.Convert call is
// made — the forex listing's own price is the conversion rate.
//
// Saga shape for a forex buy (driven by saga.Saga):
//
//	record_transaction          (audit only)
//	settle_reservation_quote    (PartialSettleReservation on quote account)
//	credit_base                 (CreditAccount on base account)
//
// On credit_base failure the executor walks back to settle_reservation_quote
// and runs its Backward (reverse-credit the quote account, refunding the
// user). The commission step runs AFTER the saga as best-effort — its
// failure must not unwind a valid trade.
type ForexFillService struct {
	sagaRepo      FillSagaLogRepo
	accountClient FillAccountClient
	txRepo        OrderTransactionRepo
	bankAccounts  BankAccounts
}

// NewForexFillService constructs the forex-specific fill service.
// `bankAccounts` may be nil, in which case the commission is not credited to anybody.
func NewForexFillService(
	sagaRepo FillSagaLogRepo,
	accountClient FillAccountClient,
	txRepo OrderTransactionRepo,
	bankAccounts BankAccounts,
) *ForexFillService {
	return &ForexFillService{
		sagaRepo:      sagaRepo,
		accountClient: accountClient,
		txRepo:        txRepo,
		bankAccounts:  bankAccounts,
	}
}

// ProcessForexBuy settles a forex buy fill by debiting the quote-currency
// account (where funds were reserved at placement) and crediting the
// base-currency account. The client pays the commission together with the quote amount.
func (s *ForexFillService) ProcessForexBuy(ctx context.Context, order *model.Order, txn *model.OrderTransaction) error {
	if order.SecurityType != "forex" {
		return fmt.Errorf("forex fill: unexpected security_type %q", order.SecurityType)
	}

	sg, state, err := s.buildForexBuySaga(ctx, fillSagaID(txn), order, txn)
	if err := runFillSaga(ctx, s.sagaRepo, sg, state, txn, err); err != nil {
		return err
	}

	if s.bankAccounts == nil {
		return nil
	}
	return creditCommission(ctx, sg, order, txn, txn.Commission, order.ReservationCurrency, s.accountClient, s.bankAccounts.BankAccountNumber)
}

// buildForexBuySaga assembles the forex buy-fill saga under sagaID and persists
// the txn's audit fields (idempotent overwrite). Pure assembly: every value
// derives from (order, txn), so crash recovery rebuilds the identical saga and
// forward-resumes it. Steps: record (no-op), settle_reservation_quote (keyed),
// credit_base (keyed).
func (s *ForexFillService) buildForexBuySaga(ctx context.Context, sagaID string, order *model.Order, txn *model.OrderTransaction) (*saga.Saga, *saga.State, error) {
	if order.BaseAccountID == nil {
		return nil, nil, fmt.Errorf("forex fill order %d: missing base_account_id", order.ID)
	}

	contractSize := order.ContractSize
	if contractSize <= 0 {
		contractSize = 1
	}
	quoteAmount := txn.TotalPrice
	baseAmount := decimal.NewFromInt(txn.Quantity).Mul(decimal.NewFromInt(contractSize))

	// Persist audit fields on the transaction (idempotent overwrite). No FX rate
	// is recorded because no exchange-service conversion happened; the effective
	// rate is the forex listing's own price (txn.PricePerUnit), already stored.
	paid := quoteAmount.Add(txn.Commission)
	native := quoteAmount
	txn.NativeAmount = &native
	txn.NativeCurrency = order.ReservationCurrency
	converted := quoteAmount
	txn.ConvertedAmount = &converted
	txn.AccountCurrency = order.ReservationCurrency
	if err := s.txRepo.Update(txn); err != nil {
		return nil, nil, fmt.Errorf("persist txn audit fields: %w", err)
	}

	quoteMemo := fmt.Sprintf("Forex buy order #%d fill #%d — debit quote", order.ID, txn.ID)
	baseMemo := fmt.Sprintf("Forex buy order #%d fill #%d — credit base", order.ID, txn.ID)

	state := saga.NewState()
	state.Set("order_id", order.ID)
	state.Set("order_transaction_id", txn.ID)
	state.Set("step:record_transaction:amount", txn.TotalPrice)
	state.Set("step:record_transaction:currency", order.ReservationCurrency)
	state.Set("step:settle_reservation_quote:amount", paid)
	state.Set("step:settle_reservation_quote:currency", order.ReservationCurrency)
	state.Set("step:credit_base:amount", baseAmount)
	// credit_base's currency is set inside its Forward once we resolve baseAcct.

	sg := saga.NewSagaWithID(sagaID, stocksaga.NewRecorder(s.sagaRepo)).
		Add(saga.Step{
			Name: saga.StepRecordTransaction,
			Forward: func(ctx context.Context, _ *saga.State) error {
				// Audit-only step; the txn was already persisted above. The
				// row exists so saga recovery can replay from this point.
				return nil
			},
		}).
		Add(saga.Step{
			Name: saga.StepSettleReservationQuote,
			Forward: func(ctx context.Context, _ *saga.State) error {
				_, e := s.accountClient.PartialSettleReservation(ctx, order.ID, txn.ID, paid, quoteMemo,
					saga.IdempotencyKey(sagaID, saga.StepSettleReservationQuote), orderkind.StockOrder)
				return e
			},
			Backward: func(ctx context.Context, _ *saga.State) error {
				// Reverse-credit the quote account so the user is made whole.
				quoteAcct, gerr := s.accountClient.Stub().GetAccount(ctx, &accountpb.GetAccountRequest{Id: order.AccountID})
				if gerr != nil {
					return gerr
				}
				reverseMemo := fmt.Sprintf("Compensating forex order #%d fill #%d — refund quote", order.ID, txn.ID)
				_, cerr := s.accountClient.CreditAccount(ctx, quoteAcct.AccountNumber, paid, reverseMemo, recoveryKeyFor("compensate_quote_settle", txn.ID))
				return cerr
			},
		}).
		Add(saga.Step{
			Name: saga.StepCreditBase,
			Forward: func(ctx context.Context, st *saga.State) error {
				baseAcct, err := s.accountClient.Stub().GetAccount(ctx, &accountpb.GetAccountRequest{Id: *order.BaseAccountID})
				if err != nil {
					return fmt.Errorf("base account lookup: %w", err)
				}
				st.Set("step:credit_base:currency", baseAcct.CurrencyCode)
				_, cerr := s.accountClient.CreditAccount(saga.WithMoneyUnderWay(ctx), baseAcct.AccountNumber, baseAmount, baseMemo, recoveryKeyFor("credit_base", txn.ID))
				return cerr
			},
			// Last money step in the saga. Nothing after, so no Backward.
		})

	return sg, state, nil
}

// RecoverForexBuySaga re-drives a crash-stranded forex buy-fill saga to a
// terminal state. Rebuilds the saga under the persisted sagaID from (order, txn)
// and forward-resumes (or rolls back when it was already aborting). All steps
// are idempotency-keyed, so the replay is safe. Best-effort commission is
// recovered separately via the credit_commission reconciler.
func (s *ForexFillService) RecoverForexBuySaga(ctx context.Context, sagaID string, order *model.Order, txn *model.OrderTransaction, rollingBack bool) error {
	sg, state, err := s.buildForexBuySaga(ctx, sagaID, order, txn)
	if err != nil {
		return err
	}
	if rollingBack {
		return sg.Compensate(ctx, state)
	}
	return sg.Execute(ctx, state)
}
