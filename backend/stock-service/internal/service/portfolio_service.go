package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"google.golang.org/grpc/codes"
	"gorm.io/gorm"

	accountpb "github.com/exbanka/contract/accountpb"
	exchangepb "github.com/exbanka/contract/exchangepb"
	"github.com/exbanka/contract/shared/orderkind"
	"github.com/exbanka/contract/shared/saga"
	"github.com/exbanka/contract/shared/svcerr"
	"github.com/exbanka/stock-service/internal/model"
	"github.com/exbanka/stock-service/internal/repository"
	stocksaga "github.com/exbanka/stock-service/internal/saga"
)

// FillAccountClient is the subset of grpc.AccountClient the fill saga needs.
// Expressed as an interface so tests can stub it without the real wrapper.
// The fill saga calls:
//   - PartialSettleReservation to commit the held funds on buy fills,
//   - CreditAccount to credit the user (sell proceeds) or the bank commission
//     account, and to reverse-compensate on buy-side holding failures,
//   - DebitAccount to reverse-compensate a sell-side credit when the
//     holding-decrement step fails (Task 14),
//   - Stub() for direct GetAccount/UpdateBalance access on paths that predate
//     Phase 2 (stateAccountNo-based commission, legacy helpers, exercise-option).
type FillAccountClient interface {
	PartialSettleReservation(ctx context.Context, orderID, orderTransactionID uint64, amount decimal.Decimal, memo, idempotencyKey, orderKind string) (*accountpb.PartialSettleReservationResponse, error)
	// CreditAccount and DebitAccount take an idempotencyKey (empty string
	// opts out). Callers driven by the fill/compensation saga pass a
	// deterministic key derived from the order-transaction ID so a retried
	// call after a crash becomes a safe no-op at the account-service layer.
	CreditAccount(ctx context.Context, accountNumber string, amount decimal.Decimal, memo, idempotencyKey string) (*accountpb.AccountResponse, error)
	DebitAccount(ctx context.Context, accountNumber string, amount decimal.Decimal, memo, idempotencyKey string) (*accountpb.AccountResponse, error)
	// ReleaseReservation drops any residual held balance for a buy order once
	// it has fully filled. Reservations include a slippage+commission buffer
	// on top of the expected fill amount; settlement only consumes the actual
	// fill, leaving the buffer stuck on the user's account until this is
	// called. Safe to call when nothing is reserved.
	ReleaseReservation(ctx context.Context, orderID uint64, idempotencyKey, orderKind string) (*accountpb.ReleaseReservationResponse, error)
	Stub() accountpb.AccountServiceClient
}

// FillHoldingReservationAPI is the narrow slice of HoldingReservationService
// the sell fill saga needs. Expressed as an interface so tests can stub
// PartialSettle without standing up a real DB + reservation ledger.
//
// PartialSettle is the quantity-side mirror of account-service's
// PartialSettleReservation: it decrements both Holding.ReservedQuantity and
// Holding.Quantity by `qty` under a SELECT FOR UPDATE transaction, and is
// idempotent on orderTransactionID via ON CONFLICT DO NOTHING on the
// settlements table.
type FillHoldingReservationAPI interface {
	PartialSettle(ctx context.Context, orderID, orderTransactionID uint64, qty int64) (*PartialSettleHoldingResult, error)
	Release(ctx context.Context, orderID uint64) (*ReleaseHoldingResult, error)
}

// FillSagaLogRepo extends SagaLogRepo with the lookup the fill saga needs
// for linking a compensation step to its forward (settle_reservation) step.
// The broader SagaLogRepo keeps a minimal surface to avoid ripple-updates to
// every service that uses it; this interface is only consumed here.
type FillSagaLogRepo interface {
	SagaLogRepo
	GetByStepName(orderID uint64, stepName string) (*model.SagaLog, error)
	HasCompensations(sagaID string) (bool, error)
}

type PortfolioService struct {
	holdingRepo     HoldingRepo
	capitalGainRepo CapitalGainRepo
	listingRepo     ListingRepo
	stockRepo       StockRepo
	optionRepo      OptionRepo
	accountClient   accountpb.AccountServiceClient
	nameResolver    UserNameResolver
	// stateAccountNo is retained ONLY for the legacy ExerciseOption path
	// (line 1024) which still credits the bank's RSD account. The commissions of
	// fills go to bankAccounts.
	stateAccountNo string
	// bankAccounts receive the commissions. Without them (in tests) stateAccountNo does.
	bankAccounts BankAccounts
	// Phase-2 fill-saga dependencies (Task 13 / Task 14). All optional: when
	// nil the service falls back to the legacy (pre-saga) behaviour so tests
	// that target ExerciseOption and legacy fill paths don't need to thread
	// them. The sell-fill saga additionally needs holdingReservationSvc.
	sagaRepo              FillSagaLogRepo
	txRepo                OrderTransactionRepo
	exchangeClient        exchangepb.ExchangeServiceClient
	fillClient            FillAccountClient
	holdingReservationSvc FillHoldingReservationAPI
	// forexFillSvc handles forex buy fills (debit quote, credit base). When
	// nil, forex fills short-circuit with a warning — this matches the
	// pre-Task-15 behaviour and keeps legacy tests compiling without the
	// ForexFillService dependency.
	forexFillSvc *ForexFillService
	// holdingTxRepo backs the Part-B per-holding transaction history
	// endpoint. Nil in legacy tests — ListHoldingTransactions degrades to
	// an empty response in that case.
	holdingTxRepo HoldingTransactionRepo
	// fundHoldingRepo backs on-behalf-of-fund order fills (Celina 4 Task 18).
	// Nil = upsertHoldingForBuy errors when an order has FundID set, which
	// surfaces as a saga compensation. Wired via WithFundHoldings.
	fundHoldingRepo FundHoldingUpserter
}

// FundHoldingUpserter is the narrow surface PortfolioService needs to
// materialise fund-side fills. Implemented by *repository.FundHoldingRepository.
type FundHoldingUpserter interface {
	Upsert(h *model.FundHolding) error
	// UpsertIdempotent is the marker-guarded variant the fill saga uses so a
	// crash-recovery replay credits the fund's shares exactly once.
	UpsertIdempotent(h *model.FundHolding, idemKey string) error
}

// WithFundHoldings wires the fund-holdings repo. Call this on the same
// receiver returned by WithFillSaga / WithBankAccounts builders.
func (s *PortfolioService) WithFundHoldings(repo FundHoldingUpserter) *PortfolioService {
	cp := *s
	cp.fundHoldingRepo = repo
	return &cp
}

// NewPortfolioService is the legacy constructor retained for existing call
// sites. It wires the pre-Phase-2 fields only; ProcessBuyFill will run in
// legacy mode (direct debit, no saga, no cross-currency conversion) unless
// the caller upgrades to NewPortfolioServiceWithFillSaga.
func NewPortfolioService(
	holdingRepo HoldingRepo,
	capitalGainRepo CapitalGainRepo,
	listingRepo ListingRepo,
	stockRepo StockRepo,
	optionRepo OptionRepo,
	accountClient accountpb.AccountServiceClient,
	nameResolver UserNameResolver,
	stateAccountNo string,
) *PortfolioService {
	return &PortfolioService{
		holdingRepo:     holdingRepo,
		capitalGainRepo: capitalGainRepo,
		listingRepo:     listingRepo,
		stockRepo:       stockRepo,
		optionRepo:      optionRepo,
		accountClient:   accountClient,
		nameResolver:    nameResolver,
		stateAccountNo:  stateAccountNo,
	}
}

// WithFillSaga returns a shallow copy of the receiver with the fill-saga
// dependencies populated. Call sites in cmd/main.go that have the saga
// repository, exchange client, fill client and holding-reservation service
// available use this to upgrade the service to the Phase-2
// ProcessBuyFill / ProcessSellFill paths. The holdingReservationSvc is only
// required by ProcessSellFill (Task 14); ProcessBuyFill ignores it.
func (s *PortfolioService) WithFillSaga(
	sagaRepo FillSagaLogRepo,
	txRepo OrderTransactionRepo,
	exchangeClient exchangepb.ExchangeServiceClient,
	fillClient FillAccountClient,
	holdingReservationSvc FillHoldingReservationAPI,
) *PortfolioService {
	cp := *s
	cp.sagaRepo = sagaRepo
	cp.txRepo = txRepo
	cp.exchangeClient = exchangeClient
	cp.fillClient = fillClient
	cp.holdingReservationSvc = holdingReservationSvc
	return &cp
}

// WithBankAccounts sets where the commissions go: to the bank's account in the currency in
// which the client has paid.
func (s *PortfolioService) WithBankAccounts(accounts BankAccounts) *PortfolioService {
	cp := *s
	cp.bankAccounts = accounts
	return &cp
}

// WithForexFillService returns a shallow copy of the receiver with the
// forex-fill delegate populated. Separate from WithFillSaga because the
// forex path is independent of the stock/futures/options saga deps — it
// doesn't need exchangeClient or holdingReservationSvc — and because
// ForexFillService is constructed after PortfolioService in main.go.
func (s *PortfolioService) WithForexFillService(forexFillSvc *ForexFillService) *PortfolioService {
	cp := *s
	cp.forexFillSvc = forexFillSvc
	return &cp
}

// ProcessBuyFill handles a buy order fill for stocks / futures / options
// and routes forex fills to the ForexFillService when wired.
//
// Phase-2 path (when fill-saga deps are wired): runs a five-step saga —
// record_transaction → convert_amount → settle_reservation → update_holding →
// credit_commission. On update_holding failure the settle is reverse-credited
// via CreditAccount. Commission failure is logged and left for recovery so
// the trade remains valid.
//
// Forex buys delegate to ForexFillService (Task 15): settlement is a pure
// intra-user transfer (debit quote, credit base) with no holding row and no
// exchange-service call. When forexFillSvc is nil the fill short-circuits
// with a warning so legacy tests and callers that don't wire the service
// still compile and run.
//
// Legacy path (when sagaRepo is nil): falls back to the original direct-debit
// behaviour so tests and call sites that haven't upgraded to the saga path
// keep working.
func (s *PortfolioService) ProcessBuyFill(order *model.Order, txn *model.OrderTransaction) error {
	if order.SecurityType == "forex" {
		if s.forexFillSvc == nil {
			log.Printf("WARN: forex buy fill for order %d — forex_fill_service not wired", order.ID)
			return nil
		}
		return s.forexFillSvc.ProcessForexBuy(context.Background(), order, txn)
	}

	if s.sagaRepo == nil || s.fillClient == nil || s.txRepo == nil {
		return s.processBuyFillLegacy(order, txn)
	}
	return s.processBuyFillSaga(order, txn)
}

// processBuyFillSaga runs the saga of one transaction (see FillHandler) and then credits
// the bank's commission.
func (s *PortfolioService) processBuyFillSaga(order *model.Order, txn *model.OrderTransaction) error {
	ctx := context.Background()
	sg, state, sh, err := s.buildBuyFillSaga(ctx, fillSagaID(txn), order, txn)
	if err := runFillSaga(ctx, s.sagaRepo, sg, state, txn, err); err != nil {
		return err
	}
	return s.creditFillCommission(ctx, sg, order, txn, sh)
}

// fillSagaID returns the saga of a transaction. Every transaction has its own: with the
// saga of the order, the second one would count as done.
func fillSagaID(txn *model.OrderTransaction) string {
	if txn.SagaID == "" {
		txn.SagaID = uuid.NewString()
	}
	return txn.SagaID
}

// runFillSaga runs a fill saga, or completes its rollback when that had started. Its
// errors are the ones FillHandler describes. buildErr is the error of the function that
// built the saga.
func runFillSaga(ctx context.Context, sagaRepo FillSagaLogRepo, sg *saga.Saga, state *saga.State, txn *model.OrderTransaction, buildErr error) error {
	if buildErr != nil {
		// Without a converted amount no step has run yet.
		if txn.ConvertedAmount == nil && !saga.Uncertain(buildErr) {
			return buildErr
		}
		return fmt.Errorf("%w: %w", saga.ErrInterrupted, buildErr)
	}
	undoing, err := sagaRepo.HasCompensations(sg.ID())
	if err != nil {
		return fmt.Errorf("%w: %w", saga.ErrInterrupted, err)
	}
	if undoing {
		if err := sg.Compensate(ctx, state); err != nil {
			return fmt.Errorf("%w: %w", saga.ErrInterrupted, err)
		}
		return errFillUndone
	}
	return sg.WithInterrupt(saga.Uncertain).Execute(ctx, state)
}

var errFillUndone = errors.New("fill undone")

func (s *PortfolioService) creditFillCommission(ctx context.Context, sg *saga.Saga, order *model.Order, txn *model.OrderTransaction, sh *fillShared) error {
	return creditCommission(ctx, sg, order, txn, fillCommission(txn, sh.convertedAmount), sh.accountCurrency, s.fillClient, s.commissionRecipientAccount)
}

// creditCommission pays the bank the commission that the client has paid with the fill.
// It does not undo or hold up the trade when it fails: its row stays pending and
// SagaRecovery repeats it.
func creditCommission(ctx context.Context, sg *saga.Saga, order *model.Order, txn *model.OrderTransaction, amount decimal.Decimal, currency string,
	accounts FillAccountClient, recipient func(ctx context.Context, currency string) (string, error)) error {
	if !amount.IsPositive() {
		return nil
	}
	state := saga.NewState()
	state.Set("order_id", order.ID)
	state.Set("order_transaction_id", txn.ID)
	state.Set("step:credit_commission:amount", amount)
	state.Set("step:credit_commission:currency", currency)
	recorded := false
	err := sg.NewSubSaga("commission").WithInterrupt(func(error) bool { return true }).Add(saga.Step{
		Name: saga.StepCreditCommission,
		Forward: func(ctx context.Context, _ *saga.State) error {
			recorded = true
			account, err := recipient(ctx, currency)
			if err != nil {
				return err
			}
			memo := fmt.Sprintf("Commission for order #%d fill #%d", order.ID, txn.ID)
			_, err = accounts.CreditAccount(ctx, account, amount, memo, recoveryKeyFor("credit_commission", txn.ID))
			return err
		},
	}).Execute(ctx, state)
	if err != nil && !recorded {
		return err // nobody would repeat it
	}
	if err != nil {
		log.Printf("WARN: commission credit failed for order %d fill %d: %v (recovery will retry)", order.ID, txn.ID, err)
	}
	return nil
}

// fillShared carries the conversion-resolved values a fill saga's steps and
// post-saga commission leg both need. Resolved once, up-front in buildXFillSaga
// (recoverable from the persisted txn), so a forward-resume that skips
// convert_amount still has them.
type fillShared struct {
	convertedAmount decimal.Decimal
	accountCurrency string
	accountNumber   string         // sell-side credit target
	listing         *model.Listing // sell-side capital-gain lookup
}

// resolveFillConversion computes the account currency and the converted
// (account-currency) settle amount for a fill. When the txn already carries a
// ConvertedAmount (a prior, crashed run's convert_amount persisted it) it is
// reused verbatim so a recovery replay settles the exact original amount; only
// a never-converted txn triggers a fresh exchange-service call.
func (s *PortfolioService) resolveFillConversion(ctx context.Context, order *model.Order, txn *model.OrderTransaction, listingCurrency string) (sh *fillShared, fxRate *decimal.Decimal, err error) {
	sh = &fillShared{}
	sh.accountCurrency, err = s.accountCurrency(ctx, order.AccountID)
	if err != nil {
		return nil, nil, err
	}
	if txn.ConvertedAmount != nil {
		sh.convertedAmount = *txn.ConvertedAmount
		return sh, txn.FxRate, nil
	}
	if listingCurrency == sh.accountCurrency || sh.accountCurrency == "" {
		sh.convertedAmount = txn.TotalPrice
		return sh, nil, nil
	}
	// Bound the exchange call so a slow/unreachable exchange-service can't
	// block the fill goroutine forever.
	convCtx, convCancel := context.WithTimeout(ctx, 10*time.Second)
	resp, cerr := s.exchangeClient.Convert(convCtx, &exchangepb.ConvertRequest{
		FromCurrency: listingCurrency, ToCurrency: sh.accountCurrency, Amount: txn.TotalPrice.String(),
		ClientBuys: order.Direction == "buy",
	})
	convCancel()
	if cerr != nil {
		return nil, nil, fmt.Errorf("exchange convert: %w", cerr)
	}
	conv, perr := decimal.NewFromString(resp.ConvertedAmount)
	if perr != nil {
		return nil, nil, fmt.Errorf("parse converted amount: %w", perr)
	}
	sh.convertedAmount = conv
	if rate, rerr := decimal.NewFromString(resp.EffectiveRate); rerr == nil {
		fxRate = &rate
	}
	return sh, fxRate, nil
}

// buildBuyFillSaga assembles the stock buy-fill saga under sagaID. Pure
// assembly with the conversion resolved up-front (from the txn or exchange) so
// crash recovery can rebuild the identical saga from just (order, txn) and
// forward-resume it. Every step is idempotent: record (no-op), convert
// (audit-field overwrite), settle (idempotency-keyed), update_holding
// (marker-guarded). Returns the resolved fillShared for the post-saga
// commission leg.
func (s *PortfolioService) buildBuyFillSaga(ctx context.Context, sagaID string, order *model.Order, txn *model.OrderTransaction) (*saga.Saga, *saga.State, *fillShared, error) {
	listing, err := s.listingRepo.GetByID(order.ListingID)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("listing lookup: %w", err)
	}
	listingCurrency := listing.Exchange.Currency
	sh, fxRate, err := s.resolveFillConversion(ctx, order, txn, listingCurrency)
	if err != nil {
		return nil, nil, nil, err
	}
	sh.listing = listing

	state := saga.NewState()
	state.Set("order_id", order.ID)
	state.Set("order_transaction_id", txn.ID)
	state.Set("step:record_transaction:amount", txn.TotalPrice)
	state.Set("step:record_transaction:currency", order.ReservationCurrency)
	state.Set("step:convert_amount:amount", txn.TotalPrice)

	sg := saga.NewSagaWithID(sagaID, stocksaga.NewRecorder(s.sagaRepo)).
		Add(saga.Step{
			Name: saga.StepRecordTransaction,
			// Caller already persisted the txn; this step exists for
			// recovery visibility only.
			Forward: func(ctx context.Context, _ *saga.State) error { return nil },
		}).
		Add(saga.Step{
			Name: saga.StepConvertAmount,
			Forward: func(ctx context.Context, _ *saga.State) error {
				native := txn.TotalPrice
				txn.NativeAmount = &native
				txn.NativeCurrency = listingCurrency
				txn.AccountCurrency = sh.accountCurrency
				c := sh.convertedAmount
				txn.ConvertedAmount = &c
				if fxRate != nil {
					txn.FxRate = fxRate
				}
				return s.txRepo.Update(txn)
			},
			// Pure audit-field writes (idempotent overwrite); nothing to roll back.
		}).
		Add(saga.Step{
			Name: saga.StepSettleReservation,
			Forward: func(ctx context.Context, st *saga.State) error {
				commissionAmount := fillCommission(txn, sh.convertedAmount)
				settleAmount := sh.convertedAmount.Add(commissionAmount)
				memo := fmt.Sprintf("Order #%d partial fill (txn #%d)", order.ID, txn.ID)
				st.Set("step:settle_reservation:amount", settleAmount)
				st.Set("step:settle_reservation:currency", sh.accountCurrency)
				_, serr := s.fillClient.PartialSettleReservation(ctx, order.ID, txn.ID, settleAmount, memo,
					saga.IdempotencyKey(sagaID, saga.StepSettleReservation), orderkind.StockOrder)
				return serr
			},
			Backward: func(ctx context.Context, _ *saga.State) error {
				// Reverse-credit the settle amount to the user's account.
				commissionAmount := fillCommission(txn, sh.convertedAmount)
				settleAmount := sh.convertedAmount.Add(commissionAmount)
				reverseMemo := fmt.Sprintf("Compensating order #%d fill #%d", order.ID, txn.ID)
				acct, gerr := s.fillClient.Stub().GetAccount(ctx, &accountpb.GetAccountRequest{Id: order.AccountID})
				if gerr != nil {
					return gerr
				}
				_, cerr := s.fillClient.CreditAccount(ctx, acct.AccountNumber, settleAmount, reverseMemo, recoveryKeyFor("compensate_settle_via_credit", txn.ID))
				return cerr
			},
		}).
		Add(saga.Step{
			Name: saga.StepUpdateHolding,
			Forward: func(ctx context.Context, _ *saga.State) error {
				return s.upsertHoldingForBuy(ctx, order, txn)
			},
			// upsertHoldingForBuy is marker-guarded (idempotent on txn.ID), so a
			// replay credits the shares exactly once.
		})

	return sg, state, sh, nil
}

// upsertHoldingForBuy materialises the Holding row for a buy fill. Called
// inside the update_holding saga step. Mirrors the legacy path (resolves
// first/last name via nameResolver, stock name via stockRepo when possible).
//
// When order.FundID is set the fill is on behalf of an investment fund: the
// quantity goes into fund_holdings instead of holdings, keyed by
// (FundID, SecurityType, SecurityID). The fund-holdings repo applies a
// weighted-average upsert just like the user-side holdings repo.
func (s *PortfolioService) upsertHoldingForBuy(ctx context.Context, order *model.Order, txn *model.OrderTransaction) error {
	listing, err := s.listingRepo.GetByID(order.ListingID)
	if err != nil {
		return err
	}

	// Per-fill idempotency: the weighted-average upsert is not naturally
	// idempotent, so a crash-recovery replay of update_holding would double-
	// credit. Key the credit on the order-transaction id (globally unique per
	// fill) so it lands exactly once.
	holdingKey := fmt.Sprintf("fill-holding-%d", txn.ID)

	if order.FundID != nil {
		if s.fundHoldingRepo == nil {
			return fmt.Errorf("fund holding repository not wired — on-behalf-of-fund fills cannot be persisted: %w", ErrFundHoldingRepoMissing)
		}
		// A fund pays from its RSD account, so the amount the fill was converted
		// to gives the RSD price per share.
		avgPriceRSD := txn.PricePerUnit
		if txn.ConvertedAmount != nil && txn.TotalPrice.IsPositive() {
			avgPriceRSD = txn.PricePerUnit.Mul(*txn.ConvertedAmount).Div(txn.TotalPrice)
		}
		fh := &model.FundHolding{
			FundID:          *order.FundID,
			SecurityType:    order.SecurityType,
			SecurityID:      listing.SecurityID,
			Quantity:        txn.Quantity,
			AveragePriceRSD: avgPriceRSD,
			ContractSize:    order.ContractSize,
		}
		return s.fundHoldingRepo.UpsertIdempotent(fh, holdingKey)
	}

	firstName, lastName := "", ""
	if s.nameResolver != nil {
		if fn, ln, err := s.nameResolver(order.OwnerType, order.OwnerID); err == nil {
			firstName, lastName = fn, ln
		}
	}

	securityName := order.Ticker
	if order.SecurityType == "stock" && s.stockRepo != nil {
		if stock, serr := s.stockRepo.GetByID(listing.SecurityID); serr == nil {
			securityName = stock.Name
		}
	}

	holding := &model.Holding{
		OwnerType:     order.OwnerType,
		OwnerID:       order.OwnerID,
		UserFirstName: firstName,
		UserLastName:  lastName,
		SecurityType:  order.SecurityType,
		SecurityID:    listing.SecurityID,
		ListingID:     order.ListingID,
		Ticker:        order.Ticker,
		Name:          securityName,
		Quantity:      txn.Quantity,
		AveragePrice:  txn.PricePerUnit,
		ContractSize:  order.ContractSize,
		AccountID:     order.AccountID,
	}
	return s.holdingRepo.UpsertIdempotent(ctx, holding, holdingKey)
}

// commissionRecipientAccount returns the bank's account in the currency of the commission,
// which is the currency the client has paid in. Without the accounts of the bank (in
// tests) it is stateAccountNo.
func (s *PortfolioService) commissionRecipientAccount(ctx context.Context, currency string) (string, error) {
	if s.bankAccounts != nil {
		return s.bankAccounts.BankAccountNumber(ctx, currency)
	}
	return s.stateAccountNo, nil
}

// fillCommission returns the commission of a transaction in the currency of the account.
// converted is the price of the transaction in that currency.
func fillCommission(txn *model.OrderTransaction, converted decimal.Decimal) decimal.Decimal {
	if !txn.TotalPrice.IsPositive() {
		return decimal.Zero
	}
	return txn.Commission.Mul(converted).DivRound(txn.TotalPrice, 4)
}

// accountCurrency resolves an account's currency_code via account-service.
// Empty string (not an error) when the stub isn't configured — the caller
// treats that as "same currency as listing" for graceful degradation.
func (s *PortfolioService) accountCurrency(ctx context.Context, accountID uint64) (string, error) {
	if s.fillClient == nil {
		return "", nil
	}
	stub := s.fillClient.Stub()
	if stub == nil {
		return "", nil
	}
	resp, err := stub.GetAccount(ctx, &accountpb.GetAccountRequest{Id: accountID})
	if err != nil {
		return "", fmt.Errorf("account lookup: %w", err)
	}
	return resp.GetCurrencyCode(), nil
}

// processBuyFillLegacy is the pre-Phase-2 direct-debit path retained for
// unit tests and call sites that haven't upgraded to the saga constructor.
// It mirrors the original ProcessBuyFill behaviour exactly.
func (s *PortfolioService) processBuyFillLegacy(order *model.Order, txn *model.OrderTransaction) error {
	// Look up user name for new holdings
	firstName, lastName := "", ""
	if s.nameResolver != nil {
		fn, ln, err := s.nameResolver(order.OwnerType, order.OwnerID)
		if err == nil {
			firstName, lastName = fn, ln
		}
	}

	// Look up listing for security info
	listing, err := s.listingRepo.GetByID(order.ListingID)
	if err != nil {
		return err
	}

	// Look up security name
	securityName := order.Ticker
	if order.SecurityType == "stock" {
		if stock, err := s.stockRepo.GetByID(listing.SecurityID); err == nil {
			securityName = stock.Name
		}
	}

	holding := &model.Holding{
		OwnerType:     order.OwnerType,
		OwnerID:       order.OwnerID,
		UserFirstName: firstName,
		UserLastName:  lastName,
		SecurityType:  order.SecurityType,
		SecurityID:    listing.SecurityID,
		ListingID:     order.ListingID,
		Ticker:        order.Ticker,
		Name:          securityName,
		Quantity:      txn.Quantity,
		AveragePrice:  txn.PricePerUnit,
		ContractSize:  order.ContractSize,
		AccountID:     order.AccountID,
	}

	if err := s.holdingRepo.Upsert(context.Background(), holding); err != nil {
		return err
	}

	// Debit buyer's account: total_price + proportional commission
	proportionalCommission := order.Commission.Mul(
		decimal.NewFromInt(txn.Quantity),
	).Div(decimal.NewFromInt(order.Quantity))
	debitAmount := txn.TotalPrice.Add(proportionalCommission)

	if err := s.debitAccount(order.AccountID, debitAmount, fmt.Sprintf("legacy-buyfill-debit-%d-%d", order.ID, txn.ID)); err != nil {
		return err
	}

	// Credit bank account with commission
	if err := s.creditBankCommission(proportionalCommission, fmt.Sprintf("legacy-buyfill-commission-%d-%d", order.ID, txn.ID)); err != nil {
		return err
	}

	return nil
}

// ProcessSellFill handles a sell order fill for stocks / futures / options.
//
// Phase-2 path (when fill-saga deps are wired): runs a mirror-image saga of
// ProcessBuyFill — record_transaction → convert_amount → credit_proceeds →
// decrement_holding → credit_commission. The ORDER MATTERS: the user is
// credited BEFORE their holding is decremented so a holding-decrement
// failure is compensated by reverse-debiting the credit (and the reservation
// itself stays active for the fill loop to retry).
//
// Forex sells short-circuit defensively — forex sells are rejected at
// placement (Task 12), so this branch is only reachable on a bug.
//
// Legacy path (when any fill-saga dep is nil): falls back to the original
// direct credit + holding-update behaviour so tests and call sites that
// haven't upgraded to the saga constructor keep working.
func (s *PortfolioService) ProcessSellFill(order *model.Order, txn *model.OrderTransaction) error {
	if order.SecurityType == "forex" {
		// Forex sells are rejected at placement (Task 12); reaching here
		// would indicate a placement-saga bug, not a legitimate fill.
		log.Printf("WARN: forex sell fill for order %d — forex sells are rejected at placement; no-op", order.ID)
		return nil
	}

	if s.sagaRepo == nil || s.fillClient == nil || s.txRepo == nil || s.holdingReservationSvc == nil {
		return s.processSellFillLegacy(order, txn)
	}
	return s.processSellFillSaga(order, txn)
}

// processSellFillSaga runs the saga of one transaction (see FillHandler), records the
// capital gain and credits the bank's commission.
func (s *PortfolioService) processSellFillSaga(order *model.Order, txn *model.OrderTransaction) error {
	ctx := context.Background()
	sg, state, sh, err := s.buildSellFillSaga(ctx, fillSagaID(txn), order, txn)
	if err := runFillSaga(ctx, s.sagaRepo, sg, state, txn, err); err != nil {
		return err
	}
	// The gain comes after the saga, because a sale is not undone for it. The gain has a
	// key, so it can be repeated until it is stored.
	if err := s.recordCapitalGain(order, txn, sh.listing); err != nil {
		return fmt.Errorf("%w: capital gain: %w", saga.ErrInterrupted, err)
	}
	return s.creditFillCommission(ctx, sg, order, txn, sh)
}

// buildSellFillSaga assembles the stock sell-fill saga under sagaID. Pure
// assembly with the conversion + seller account resolved up-front (recoverable
// from the txn) so crash recovery can rebuild from just (order, txn) and
// forward-resume. Steps: record (no-op), convert (audit overwrite), credit
// (keyed), decrement_holding (idempotent on txn.ID via holding settlement).
func (s *PortfolioService) buildSellFillSaga(ctx context.Context, sagaID string, order *model.Order, txn *model.OrderTransaction) (*saga.Saga, *saga.State, *fillShared, error) {
	listing, err := s.listingRepo.GetByID(order.ListingID)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("listing lookup: %w", err)
	}
	listingCurrency := listing.Exchange.Currency

	// Resolve the seller account (number + currency) up-front so a forward-
	// resume that skips convert_amount still has them for credit_proceeds.
	acct, err := s.fillClient.Stub().GetAccount(ctx, &accountpb.GetAccountRequest{Id: order.AccountID})
	if err != nil {
		return nil, nil, nil, fmt.Errorf("get account: %w", err)
	}
	sh, fxRate, err := s.resolveFillConversion(ctx, order, txn, listingCurrency)
	if err != nil {
		return nil, nil, nil, err
	}
	sh.listing = listing
	sh.accountNumber = acct.AccountNumber
	// accountCurrency is authoritative from the seller account row.
	sh.accountCurrency = acct.CurrencyCode

	state := saga.NewState()
	state.Set("order_id", order.ID)
	state.Set("order_transaction_id", txn.ID)
	state.Set("step:record_transaction:amount", txn.TotalPrice)
	state.Set("step:convert_amount:amount", txn.TotalPrice)

	sg := saga.NewSagaWithID(sagaID, stocksaga.NewRecorder(s.sagaRepo)).
		Add(saga.Step{
			Name:    saga.StepRecordTransaction,
			Forward: func(ctx context.Context, _ *saga.State) error { return nil },
		}).
		Add(saga.Step{
			Name: saga.StepConvertAmount,
			Forward: func(ctx context.Context, _ *saga.State) error {
				native := txn.TotalPrice
				txn.NativeAmount = &native
				txn.NativeCurrency = listingCurrency
				txn.AccountCurrency = sh.accountCurrency
				c := sh.convertedAmount
				txn.ConvertedAmount = &c
				if fxRate != nil {
					txn.FxRate = fxRate
				}
				return s.txRepo.Update(txn)
			},
		}).
		Add(saga.Step{
			Name: saga.StepCreditProceeds,
			Forward: func(ctx context.Context, st *saga.State) error {
				commissionAmount := fillCommission(txn, sh.convertedAmount)
				netProceeds := sh.convertedAmount.Sub(commissionAmount)
				st.Set("step:credit_proceeds:amount", netProceeds)
				st.Set("step:credit_proceeds:currency", sh.accountCurrency)
				creditMemo := fmt.Sprintf("Sell fill for order #%d (txn #%d) — net of commission", order.ID, txn.ID)
				// The shares are sold, so the money must reach the account whatever its status.
				_, cerr := s.fillClient.CreditAccount(saga.WithMoneyUnderWay(ctx), sh.accountNumber, netProceeds, creditMemo, recoveryKeyFor("credit_proceeds", txn.ID))
				return cerr
			},
			Backward: func(ctx context.Context, _ *saga.State) error {
				commissionAmount := fillCommission(txn, sh.convertedAmount)
				netProceeds := sh.convertedAmount.Sub(commissionAmount)
				reverseMemo := fmt.Sprintf("Compensating sell order #%d fill #%d", order.ID, txn.ID)
				_, derr := s.fillClient.DebitAccount(ctx, sh.accountNumber, netProceeds, reverseMemo, recoveryKeyFor("compensate_credit_via_debit", txn.ID))
				return derr
			},
		}).
		Add(saga.Step{
			Name: saga.StepDecrementHolding,
			Forward: func(ctx context.Context, _ *saga.State) error {
				_, perr := s.holdingReservationSvc.PartialSettle(ctx, order.ID, txn.ID, txn.Quantity)
				return perr
			},
			// PartialSettle is idempotent on the order-transaction id (holding
			// settlement row), so a replay decrements the shares exactly once.
		})

	return sg, state, sh, nil
}

// recordCapitalGain persists a CapitalGain row for a sell fill. Called
// inside the decrement_holding saga step (and by the legacy path) so gain
// recording is atomic with the holding transition from the caller's POV.
// Looks up the pre-fill AveragePrice on the holding via the repo; the
// average_price on a sell is the cost basis so it does not change as shares
// leave the position.
func (s *PortfolioService) recordCapitalGain(order *model.Order, txn *model.OrderTransaction, listing *model.Listing) error {
	// On-behalf-of-fund sells draw from fund_holdings, not the order's
	// (bank-sentinel) holdings, and funds are capital-gains tax-deferred — the
	// CapitalGain owner CHECK only admits 'client'/'bank', so attributing a
	// fund sale to the bank sentinel would be wrong. Skip CG recording for funds.
	if order.FundID != nil {
		return nil
	}
	holding, err := s.holdingRepo.GetByOwnerAndSecurity(
		order.OwnerType, order.OwnerID, order.SecurityType, listing.SecurityID,
	)
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		log.Printf("WARN: capital gain skipped for order %d fill %d (holding not found after partial settle): %v",
			order.ID, txn.ID, err)
		return nil
	}
	currency := ""
	if listing != nil {
		currency = listing.Exchange.Currency
	}
	gain := txn.PricePerUnit.Sub(holding.AveragePrice).Mul(decimal.NewFromInt(txn.Quantity * max(order.ContractSize, 1)))
	key := fmt.Sprintf("fill-gain-%d", txn.ID)
	capitalGain := &model.CapitalGain{
		OwnerType:          order.OwnerType,
		OwnerID:            order.OwnerID,
		OrderTransactionID: txn.ID,
		OTC:                false,
		SecurityType:       order.SecurityType,
		Ticker:             order.Ticker,
		Quantity:           txn.Quantity,
		BuyPricePerUnit:    holding.AveragePrice,
		SellPricePerUnit:   txn.PricePerUnit,
		TotalGain:          gain,
		Currency:           currency,
		AccountID:          order.AccountID,
		TaxYear:            time.Now().Year(),
		TaxMonth:           int(time.Now().Month()),
		ActingEmployeeID:   order.ActingEmployeeID,
		IdempotencyKey:     &key,
	}
	return s.capitalGainRepo.Create(capitalGain)
}

// ReleaseResidualReservation returns the money or the shares that a closed order still
// holds. A buy order holds more than it costs, because the price may rise. Repeating it
// is safe.
func (s *PortfolioService) ReleaseResidualReservation(ctx context.Context, orderID uint64) error {
	if s.holdingReservationSvc != nil {
		if _, err := s.holdingReservationSvc.Release(ctx, orderID); err != nil {
			return err
		}
	}
	if s.fillClient == nil {
		return nil
	}
	_, err := s.fillClient.ReleaseReservation(ctx, orderID, fmt.Sprintf("release-residual-%d", orderID), orderkind.StockOrder)
	return err
}

// processSellFillLegacy is the pre-Phase-2 direct-credit path retained for
// unit tests and call sites that haven't upgraded to the saga constructor.
// It mirrors the original ProcessSellFill behaviour exactly.
func (s *PortfolioService) processSellFillLegacy(order *model.Order, txn *model.OrderTransaction) error {
	listing, err := s.listingRepo.GetByID(order.ListingID)
	if err != nil {
		return err
	}

	holding, err := s.holdingRepo.GetByOwnerAndSecurity(
		order.OwnerType, order.OwnerID, order.SecurityType, listing.SecurityID,
	)
	if err != nil {
		return fmt.Errorf("holding not found for sell order: %w", ErrHoldingNotFound)
	}

	if holding.Quantity < txn.Quantity {
		return fmt.Errorf("insufficient holding quantity for sell: %w", ErrInsufficientHolding)
	}

	gain := txn.PricePerUnit.Sub(holding.AveragePrice).Mul(decimal.NewFromInt(txn.Quantity * max(order.ContractSize, 1)))
	capitalGain := &model.CapitalGain{
		OwnerType:          order.OwnerType,
		OwnerID:            order.OwnerID,
		OrderTransactionID: txn.ID,
		OTC:                false,
		SecurityType:       order.SecurityType,
		Ticker:             order.Ticker,
		Quantity:           txn.Quantity,
		BuyPricePerUnit:    holding.AveragePrice,
		SellPricePerUnit:   txn.PricePerUnit,
		TotalGain:          gain,
		Currency:           listing.Exchange.Currency,
		AccountID:          order.AccountID,
		TaxYear:            time.Now().Year(),
		TaxMonth:           int(time.Now().Month()),
		ActingEmployeeID:   order.ActingEmployeeID,
	}
	if err := s.capitalGainRepo.Create(capitalGain); err != nil {
		return err
	}

	holding.Quantity -= txn.Quantity

	if holding.Quantity == 0 {
		if err := s.holdingRepo.Delete(holding.ID); err != nil {
			return err
		}
	} else {
		if err := s.holdingRepo.Update(holding); err != nil {
			return err
		}
	}

	proportionalCommission := order.Commission.Mul(
		decimal.NewFromInt(txn.Quantity),
	).Div(decimal.NewFromInt(order.Quantity))
	creditAmount := txn.TotalPrice.Sub(proportionalCommission)

	if err := s.creditAccount(order.AccountID, creditAmount, fmt.Sprintf("legacy-sellfill-credit-%d-%d", order.ID, txn.ID)); err != nil {
		return err
	}

	return s.creditBankCommission(proportionalCommission, fmt.Sprintf("legacy-sellfill-commission-%d-%d", order.ID, txn.ID))
}

// ListHoldings returns an (owner_type, owner_id) owner's holdings with
// computed profit.
func (s *PortfolioService) ListHoldings(ownerType model.OwnerType, ownerID *uint64, filter HoldingFilter) ([]model.Holding, int64, error) {
	return s.holdingRepo.ListByOwner(ownerType, ownerID, filter)
}

// WithHoldingTxRepo injects the Part-B read-side repository. Separate from
// the constructor so existing call sites (legacy tests) don't need the new
// dependency wired in — ListHoldingTransactions returns an empty result if
// nil.
func (s *PortfolioService) WithHoldingTxRepo(repo HoldingTransactionRepo) *PortfolioService {
	cp := *s
	cp.holdingTxRepo = repo
	return &cp
}

// ListHoldingTransactions returns the per-purchase transaction history for a
// given holding. Ownership is verified by loading the holding and checking
// the (owner_type, owner_id) match — cross-owner lookups return "holding not
// found" without leaking existence.
func (s *PortfolioService) ListHoldingTransactions(
	holdingID uint64,
	ownerType model.OwnerType,
	ownerID *uint64,
	direction string,
	page, pageSize int,
) ([]repository.HoldingTransactionRow, int64, error) {
	holding, err := s.holdingRepo.GetByID(holdingID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, 0, fmt.Errorf("holding not found: %w", ErrHoldingNotFound)
		}
		return nil, 0, err
	}
	if holding.OwnerType != ownerType || !ownerIDEqual(holding.OwnerID, ownerID) {
		// Non-owner access. Match the existing portfolio-handler convention
		// of returning a not-found message so the gateway surfaces HTTP 404
		// rather than leaking the row's existence.
		return nil, 0, fmt.Errorf("holding not found: %w", ErrHoldingNotFound)
	}
	if s.holdingTxRepo == nil {
		return nil, 0, nil
	}
	return s.holdingTxRepo.ListByHolding(
		holding.OwnerType, holding.OwnerID, holding.SecurityType, holding.SecurityID,
		direction, page, pageSize,
	)
}

// GetCurrentPrice retrieves current listing price for a holding.
func (s *PortfolioService) GetCurrentPrice(listingID uint64) (price decimal.Decimal, currency string, err error) {
	listing, err := s.listingRepo.GetByID(listingID)
	if err != nil {
		return decimal.Zero, "", err
	}
	return listing.Price, listing.Exchange.Currency, nil
}

// GetHoldingByID returns the raw Holding row for the gRPC GetHolding
// RPC. Used by api-gateway for the ownership pre-check
// before mutating ops like ExerciseOption (Fix R5, 2026-05-16).
// Returns ErrHoldingNotFound if missing.
func (s *PortfolioService) GetHoldingByID(holdingID uint64) (*model.Holding, error) {
	holding, err := s.holdingRepo.GetByID(holdingID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("holding not found: %w", ErrHoldingNotFound)
		}
		return nil, err
	}
	return holding, nil
}

// ExerciseOption exercises an option holding if it's in the money and not
// expired. Ownership is enforced on (owner_type, owner_id) so cross-owner ID
// collisions cannot exercise another owner's option.
func (s *PortfolioService) ExerciseOption(holdingID uint64, ownerType model.OwnerType, ownerID *uint64) (*ExerciseResult, error) {
	holding, err := s.holdingRepo.GetByID(holdingID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("holding not found: %w", ErrHoldingNotFound)
		}
		return nil, err
	}
	if holding.OwnerType != ownerType || !ownerIDEqual(holding.OwnerID, ownerID) {
		return nil, fmt.Errorf("holding does not belong to user: %w", ErrHoldingOwnership)
	}
	if holding.SecurityType != "option" {
		return nil, fmt.Errorf("holding is not an option: %w", ErrHoldingNotOption)
	}

	// Look up the option to get strike, type, settlement, stock info
	option, err := s.optionRepo.GetByID(holding.SecurityID)
	if err != nil {
		return nil, fmt.Errorf("option not found: %w", ErrOptionNotFound)
	}

	// Check settlement date hasn't passed
	if time.Now().After(option.SettlementDate) {
		return nil, fmt.Errorf("option has expired (settlement date passed): %w", ErrOptionExpired)
	}

	// Look up current stock price via listing
	stockListing, err := s.listingRepo.GetBySecurityIDAndType(option.StockID, "stock")
	if err != nil {
		return nil, fmt.Errorf("stock listing not found for option's underlying: %w", ErrListingNotFound)
	}

	sharesAffected := holding.Quantity * option.ContractSizeValue()
	var profit decimal.Decimal

	// Per-holding deterministic idempotency keys for the option-exercise
	// path. Compensation steps reuse the original step's prefix so account-
	// service's ledger dedup absorbs replays. ExerciseOption is a single
	// shot per holding row (the holding is deleted at the end) so re-entry
	// for the same holding can only happen on retry of a failed leg.
	exDebitKey := fmt.Sprintf("exercise-option-%d:debit", holdingID)
	exDebitCompStockErr := fmt.Sprintf("exercise-option-%d:debit-comp-stock-lookup", holdingID)
	exDebitCompUpsert := fmt.Sprintf("exercise-option-%d:debit-comp-upsert", holdingID)
	exCreditKey := fmt.Sprintf("exercise-option-%d:credit", holdingID)
	exCreditCompDelete := fmt.Sprintf("exercise-option-%d:credit-comp-delete", holdingID)
	exCreditCompUpdate := fmt.Sprintf("exercise-option-%d:credit-comp-update", holdingID)
	exCreditCompCapGain := fmt.Sprintf("exercise-option-%d:credit-comp-capgain", holdingID)

	if option.OptionType == "call" {
		// CALL: stock price must be > strike price
		if stockListing.Price.LessThanOrEqual(option.StrikePrice) {
			return nil, fmt.Errorf("call option is not in the money: %w", ErrCallNotInTheMoney)
		}
		profit = stockListing.Price.Sub(option.StrikePrice).Mul(decimal.NewFromInt(sharesAffected))

		// Debit account by strike × shares (buying stock at strike price)
		debitAmount, err := s.strikeInAccountCurrency(holding.AccountID, option, sharesAffected, stockListing.Exchange.Currency)
		if err != nil {
			return nil, err
		}
		if err := s.debitAccount(holding.AccountID, debitAmount, exDebitKey); err != nil {
			return nil, err
		}

		// Create/update stock holding at strike price
		stock, err := s.stockRepo.GetByID(option.StockID)
		if err != nil {
			// Compensate: re-credit the debit amount
			_ = s.creditAccount(holding.AccountID, debitAmount, exDebitCompStockErr)
			return nil, err
		}
		stockHolding := &model.Holding{
			OwnerType:     holding.OwnerType,
			OwnerID:       holding.OwnerID,
			UserFirstName: holding.UserFirstName,
			UserLastName:  holding.UserLastName,
			SecurityType:  "stock",
			SecurityID:    option.StockID,
			ListingID:     stockListing.ID,
			Ticker:        stock.Ticker,
			Name:          stock.Name,
			Quantity:      sharesAffected,
			AveragePrice:  option.StrikePrice,
			AccountID:     holding.AccountID,
		}
		if err := s.holdingRepo.Upsert(context.Background(), stockHolding); err != nil {
			// Compensate: re-credit the debit amount
			_ = s.creditAccount(holding.AccountID, debitAmount, exDebitCompUpsert)
			return nil, err
		}

	} else { // "put"
		// PUT: stock price must be < strike price
		if stockListing.Price.GreaterThanOrEqual(option.StrikePrice) {
			return nil, fmt.Errorf("put option is not in the money: %w", ErrPutNotInTheMoney)
		}
		profit = option.StrikePrice.Sub(stockListing.Price).Mul(decimal.NewFromInt(sharesAffected))

		// User must hold enough stock
		stock, err := s.stockRepo.GetByID(option.StockID)
		if err != nil {
			return nil, err
		}
		stockHolding, err := s.holdingRepo.GetByOwnerAndSecurity(holding.OwnerType, holding.OwnerID, "stock", option.StockID)
		if err != nil || stockHolding.Quantity-stockHolding.ReservedQuantity < sharesAffected {
			return nil, fmt.Errorf("insufficient stock holdings to exercise put option: %w", ErrInsufficientStockForPut)
		}

		// Credit account by strike × shares (selling stock at strike price)
		creditAmount, err := s.strikeInAccountCurrency(holding.AccountID, option, sharesAffected, stockListing.Exchange.Currency)
		if err != nil {
			return nil, err
		}
		if err := s.creditAccount(holding.AccountID, creditAmount, exCreditKey); err != nil {
			return nil, err
		}

		// Record the average price before modifying stockHolding for capital gain calculation
		avgPriceBeforeUpdate := stockHolding.AveragePrice

		// Decrease stock holding
		stockHolding.Quantity -= sharesAffected

		if stockHolding.Quantity == 0 {
			if err := s.holdingRepo.Delete(stockHolding.ID); err != nil {
				// Compensate: re-debit the credit amount
				_ = s.debitAccount(holding.AccountID, creditAmount, exCreditCompDelete)
				return nil, err
			}
		} else {
			if err := s.holdingRepo.Update(stockHolding); err != nil {
				// Compensate: re-debit the credit amount
				_ = s.debitAccount(holding.AccountID, creditAmount, exCreditCompUpdate)
				return nil, err
			}
		}

		// Record capital gain for the stock sale
		gain := option.StrikePrice.Sub(avgPriceBeforeUpdate).Mul(decimal.NewFromInt(sharesAffected))
		capitalGain := &model.CapitalGain{
			OwnerType:        holding.OwnerType,
			OwnerID:          holding.OwnerID,
			SecurityType:     "stock",
			Ticker:           stock.Ticker,
			Quantity:         sharesAffected,
			BuyPricePerUnit:  avgPriceBeforeUpdate,
			SellPricePerUnit: option.StrikePrice,
			TotalGain:        gain,
			Currency:         stockListing.Exchange.Currency,
			AccountID:        holding.AccountID,
			TaxYear:          time.Now().Year(),
			TaxMonth:         int(time.Now().Month()),
		}
		if err := s.capitalGainRepo.Create(capitalGain); err != nil {
			// Compensate: re-debit the credit amount
			_ = s.debitAccount(holding.AccountID, creditAmount, exCreditCompCapGain)
			return nil, err
		}
	}

	// Delete option holding
	if err := s.holdingRepo.Delete(holdingID); err != nil {
		return nil, err
	}

	return &ExerciseResult{
		ID:                holdingID,
		OptionTicker:      holding.Ticker,
		ExercisedQuantity: holding.Quantity,
		SharesAffected:    sharesAffected,
		Profit:            profit,
	}, nil
}

// strikeInAccountCurrency returns the strike price of the shares in the currency of the
// account that pays it (call) or gets it (put).
func (s *PortfolioService) strikeInAccountCurrency(accountID uint64, option *model.Option, shares int64, currency string) (decimal.Decimal, error) {
	ctx := context.Background()
	amount := option.StrikePrice.Mul(decimal.NewFromInt(shares))
	account, err := s.accountClient.GetAccount(ctx, &accountpb.GetAccountRequest{Id: accountID})
	if err != nil {
		return decimal.Zero, err
	}
	if account.CurrencyCode == "" || currency == "" || account.CurrencyCode == currency {
		return amount, nil
	}
	if s.exchangeClient == nil {
		return decimal.Zero, svcerr.New(codes.Internal, "exercising in another currency requires exchange-service")
	}
	resp, err := s.exchangeClient.Convert(ctx, &exchangepb.ConvertRequest{
		FromCurrency: currency, ToCurrency: account.CurrencyCode, Amount: amount.String(), ClientBuys: option.OptionType == "call",
	})
	if err != nil {
		return decimal.Zero, fmt.Errorf("convert the strike price: %w", err)
	}
	return decimal.NewFromString(resp.GetConvertedAmount())
}

// ExerciseOptionByOptionID exercises an option identified by its option_id.
// When holdingID > 0, the specified holding is exercised directly (delegates
// to ExerciseOption). When holdingID == 0, the (owner_type, owner_id) owner's
// oldest long holding for the given optionID is auto-resolved and exercised.
func (s *PortfolioService) ExerciseOptionByOptionID(ctx context.Context, optionID uint64, ownerType model.OwnerType, ownerID *uint64, holdingID uint64) (*ExerciseResult, error) {
	if holdingID > 0 {
		return s.ExerciseOption(holdingID, ownerType, ownerID)
	}

	// Auto-resolve: find the owner's oldest long holding on this option.
	holding, err := s.holdingRepo.FindOldestLongOptionHolding(ownerType, ownerID, optionID)
	if err != nil {
		return nil, err
	}
	if holding == nil {
		return nil, fmt.Errorf("option holding not found: %w", ErrOptionHoldingNotFound)
	}
	return s.ExerciseOption(holding.ID, ownerType, ownerID)
}

// --- Account helpers ---
//
// All three helpers require a non-empty idempotencyKey. account-service's
// UpdateBalance rejects empty keys with InvalidArgument since the Phase-2
// ledger work; callers must thread a deterministic per-step key so retries
// dedup at the ledger level instead of double-debiting / double-crediting.

func (s *PortfolioService) debitAccount(accountID uint64, amount decimal.Decimal, idempotencyKey string) error {
	acctResp, err := s.accountClient.GetAccount(context.Background(), &accountpb.GetAccountRequest{Id: accountID})
	if err != nil {
		return err
	}
	_, err = s.accountClient.UpdateBalance(context.Background(), &accountpb.UpdateBalanceRequest{
		AccountNumber:   acctResp.AccountNumber,
		Amount:          amount.Neg().StringFixed(4), // negative for debit
		UpdateAvailable: true,
		Memo:            "Exercise of an option",
		IdempotencyKey:  idempotencyKey,
	})
	return err
}

func (s *PortfolioService) creditAccount(accountID uint64, amount decimal.Decimal, idempotencyKey string) error {
	acctResp, err := s.accountClient.GetAccount(context.Background(), &accountpb.GetAccountRequest{Id: accountID})
	if err != nil {
		return err
	}
	_, err = s.accountClient.UpdateBalance(context.Background(), &accountpb.UpdateBalanceRequest{
		AccountNumber:   acctResp.AccountNumber,
		Amount:          amount.StringFixed(4), // positive for credit
		UpdateAvailable: true,
		Memo:            "Exercise of an option",
		IdempotencyKey:  idempotencyKey,
	})
	return err
}

func (s *PortfolioService) creditBankCommission(commission decimal.Decimal, idempotencyKey string) error {
	if commission.IsZero() {
		return nil
	}
	_, err := s.accountClient.UpdateBalance(context.Background(), &accountpb.UpdateBalanceRequest{
		AccountNumber:   s.stateAccountNo,
		Amount:          commission.StringFixed(4),
		UpdateAvailable: true,
		IdempotencyKey:  idempotencyKey,
	})
	return err
}

// --- Types ---

type ExerciseResult struct {
	ID                uint64
	OptionTicker      string
	ExercisedQuantity int64
	SharesAffected    int64
	Profit            decimal.Decimal
}
