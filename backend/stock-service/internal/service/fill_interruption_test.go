package service

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	accountpb "github.com/exbanka/contract/accountpb"
	"github.com/exbanka/contract/cronreg"
	"github.com/exbanka/contract/shared/saga"
	"github.com/exbanka/stock-service/internal/model"
	"github.com/exbanka/stock-service/internal/repository"
)

// outage makes one call to account-service or one write to the database fail.
type outage struct {
	at       int  // the number of the call that fails; 0 = none
	answered bool // account-service does the work, but its answer is lost
	calls    int
}

func (o *outage) hits() bool { o.calls++; return o.calls == o.at }

// testLedger is account-service: the balances, and the keys it has already seen.
type testLedger struct {
	outage   *outage
	accounts map[uint64]*accountpb.AccountResponse
	balance  map[string]decimal.Decimal
	seen     map[string]bool
	refuse   string // number of an account that no money can be put on
}

func (l *testLedger) Stub() accountpb.AccountServiceClient { return ledgerStub{l: l} }

type ledgerStub struct {
	accountpb.AccountServiceClient
	l *testLedger
}

func (s ledgerStub) GetAccount(_ context.Context, in *accountpb.GetAccountRequest, _ ...grpc.CallOption) (*accountpb.AccountResponse, error) {
	if s.l.outage.hits() {
		return nil, status.Error(codes.Unavailable, "account-service is away")
	}
	return s.l.accounts[in.Id], nil
}

func (l *testLedger) book(account string, amount decimal.Decimal, key string) error {
	lost := l.outage.hits()
	if lost && !l.outage.answered {
		return status.Error(codes.Unavailable, "account-service is away")
	}
	if account == l.refuse && amount.IsPositive() {
		return status.Error(codes.FailedPrecondition, "account is closed")
	}
	if !l.seen[key] {
		l.seen[key] = true
		l.balance[account] = l.balance[account].Add(amount)
	}
	if lost {
		return status.Error(codes.Unavailable, "the answer is lost")
	}
	return nil
}

func (l *testLedger) PartialSettleReservation(_ context.Context, _, txnID uint64, amount decimal.Decimal, _, _, _ string) (*accountpb.PartialSettleReservationResponse, error) {
	return &accountpb.PartialSettleReservationResponse{}, l.book("client", amount.Neg(), fmt.Sprint("settle-", txnID))
}

func (l *testLedger) CreditAccount(_ context.Context, account string, amount decimal.Decimal, _, key string) (*accountpb.AccountResponse, error) {
	return &accountpb.AccountResponse{}, l.book(account, amount, key)
}

func (l *testLedger) DebitAccount(_ context.Context, account string, amount decimal.Decimal, _, key string) (*accountpb.AccountResponse, error) {
	return &accountpb.AccountResponse{}, l.book(account, amount.Neg(), key)
}

func (l *testLedger) ReleaseReservation(context.Context, uint64, string, string) (*accountpb.ReleaseReservationResponse, error) {
	return &accountpb.ReleaseReservationResponse{}, nil
}

type fillWorld struct {
	db     *gorm.DB
	ledger *testLedger
	svc    *PortfolioService
	orders *repository.OrderRepository
	txns   *repository.OrderTransactionRepository
	order  *model.Order
}

func newFillWorld(t *testing.T, name, kind string, o *outage) *fillWorld {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+name+"?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Discard, TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&model.StockExchange{}, &model.Listing{}, &model.Order{}, &model.OrderTransaction{}, &model.SagaLog{},
		&model.Holding{}, &model.HoldingCreditMarker{}, &model.HoldingReservation{}, &model.HoldingReservationSettlement{}, &model.CapitalGain{}); err != nil {
		t.Fatal(err)
	}
	client := uint64(7)
	listing := stockListing(1, 100, 100)
	listings := newMockListingRepo()
	listings.addListing(listing)
	if err := db.Create(listing).Error; err != nil {
		t.Fatal(err)
	}
	order := &model.Order{
		OwnerType: model.OwnerClient, OwnerID: &client, ListingID: 1, SecurityType: "stock", Ticker: "AAPL",
		Direction: "buy", OrderType: "market", Quantity: 5, RemainingPortions: 5, ContractSize: 1,
		PricePerUnit: decimal.NewFromInt(100), ApproximatePrice: decimal.NewFromInt(500),
		AccountID: 1, Status: "approved", ReservationCurrency: "RSD",
	}
	w := &fillWorld{db: db, order: order, orders: repository.NewOrderRepository(db), txns: repository.NewOrderTransactionRepository(db)}
	w.ledger = &testLedger{
		outage: o, seen: map[string]bool{}, balance: map[string]decimal.Decimal{},
		accounts: map[uint64]*accountpb.AccountResponse{
			1: {Id: 1, AccountNumber: "client", CurrencyCode: "RSD"},
			2: {Id: 2, AccountNumber: "client-base", CurrencyCode: "EUR"},
		},
	}
	exchange := newMockExchangeClient()
	exchange.setRate("USD", "RSD", decimal.NewFromInt(110))
	holdings := repository.NewHoldingRepository(db)
	reservations := NewHoldingReservationService(db, holdings, repository.NewHoldingReservationRepository(db))
	sagas := repository.NewSagaLogRepository(db)
	bank := bankAccountName("bank")
	w.svc = NewPortfolioService(holdings, repository.NewCapitalGainRepository(db), listings, nil, nil, w.ledger.Stub(), nil, "").
		WithFillSaga(sagas, w.txns, exchange, w.ledger, reservations).
		WithBankAccounts(bank).
		WithForexFillService(NewForexFillService(sagas, w.ledger, w.txns, bank))

	switch kind {
	case "sell":
		order.Direction = "sell"
		if err := db.Create(&model.Holding{
			OwnerType: model.OwnerClient, OwnerID: &client, SecurityType: "stock", SecurityID: 100, ListingID: 1,
			Ticker: "AAPL", Name: "Apple", Quantity: 5, AveragePrice: decimal.NewFromInt(60), AccountID: 1,
		}).Error; err != nil {
			t.Fatal(err)
		}
	case "forex":
		base := uint64(2)
		order.SecurityType, order.BaseAccountID = "forex", &base
	}
	if err := w.orders.Create(order); err != nil {
		t.Fatal(err)
	}
	if kind == "sell" {
		if _, err := reservations.Reserve(context.Background(), model.OwnerClient, &client, "stock", 100, order.ID, 5); err != nil {
			t.Fatal(err)
		}
	}
	// From here on every write to the database can fail.
	fail := func(tx *gorm.DB) {
		if o.hits() {
			_ = tx.AddError(errors.New("the database is away"))
		}
	}
	_ = db.Callback().Create().Before("gorm:create").Register("test:outage", fail)
	_ = db.Callback().Update().Before("gorm:update").Register("test:outage", fail)
	return w
}

type bankAccountName string

func (b bankAccountName) BankAccountNumber(context.Context, string) (string, error) {
	return string(b), nil
}

// fill processes one transaction the way the engine does: the same one again, until the
// result is known.
func (w *fillWorld) fill(t *testing.T) error {
	t.Helper()
	txn := &model.OrderTransaction{
		OrderID: w.order.ID, Quantity: 5, PricePerUnit: decimal.NewFromInt(100),
		TotalPrice: decimal.NewFromInt(500), Commission: decimal.NewFromInt(7), ExecutedAt: time.Now(), Pending: true, SagaID: "fill-saga",
	}
	for w.txns.Create(txn) != nil {
		txn.ID = 0
	}
	for range 10 {
		// A restarted service knows only what is stored.
		stored, err := w.txns.PendingFill(w.order.ID)
		if err != nil || stored == nil {
			t.Fatalf("pending fill: %v, %v", stored, err)
		}
		process := w.svc.ProcessBuyFill
		if w.order.Direction == "sell" {
			process = w.svc.ProcessSellFill
		}
		if err = process(w.order, stored); !errors.Is(err, saga.ErrInterrupted) {
			return err
		}
	}
	t.Fatal("the fill does not end")
	return nil
}

func (w *fillWorld) shares(t *testing.T) (held, reserved int64) {
	t.Helper()
	var h model.Holding
	if err := w.db.Where("security_id = 100").Limit(1).Find(&h).Error; err != nil {
		t.Fatal(err)
	}
	return h.Quantity, h.ReservedQuantity
}

// TestFill_InterruptedAtEveryStep lets account-service or the database fail once at every
// call of a fill. The money, the shares and the capital gain must always move exactly once.
func TestFill_InterruptedAtEveryStep(t *testing.T) {
	for _, kind := range []string{"buy", "sell", "forex"} {
		// Without an outage: what must come out, and how many calls there are.
		o := &outage{}
		expected := newFillWorld(t, t.Name()+kind, kind, o)
		if err := expected.fill(t); err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		wantShares, _ := expected.shares(t)
		if wantShares == 0 && kind == "buy" || wantShares != 0 && kind == "sell" || expected.ledger.balance["client"].IsZero() {
			t.Fatalf("%s: the fill did nothing", kind)
		}
		// The bank gets exactly the commission that the client pays: 7 of 500, in the
		// currency of the client.
		price := map[string]int64{"buy": -55770, "sell": 54230, "forex": -507}[kind]
		commission := map[string]int64{"buy": 770, "sell": 770, "forex": 7}[kind]
		if got := expected.ledger.balance; !got["client"].Equal(decimal.NewFromInt(price)) || !got["bank"].Equal(decimal.NewFromInt(commission)) {
			t.Fatalf("%s: client %s, want %d; bank %s, want %d", kind, got["client"], price, got["bank"], commission)
		}
		calls := o.calls

		for at := 1; at <= calls; at++ {
			for _, answered := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%d/%v", kind, at, answered), func(t *testing.T) {
					w := newFillWorld(t, t.Name(), kind, &outage{at: at, answered: answered})
					if err := w.fill(t); err != nil {
						t.Fatalf("the fill failed: %v", err)
					}
					for _, account := range []string{"client", "client-base"} {
						if got, want := w.ledger.balance[account], expected.ledger.balance[account]; !got.Equal(want) {
							t.Errorf("%s: %s, want %s", account, got, want)
						}
					}
					if shares, _ := w.shares(t); shares != wantShares {
						t.Errorf("%d shares, want %d", shares, wantShares)
					}
					if kind == "sell" {
						var gains []model.CapitalGain
						if err := w.db.Find(&gains).Error; err != nil || len(gains) != 1 || !gains[0].TotalGain.Equal(decimal.NewFromInt(200)) {
							t.Errorf("gains = %+v (%v), want one of 200", gains, err)
						}
					}
					// The commission does not hold up the trade. When it failed, its row
					// stays pending and SagaRecovery repeats it.
					rows, err := repository.NewSagaLogRepository(w.db).ListStuckSagas(-time.Hour)
					if err != nil {
						t.Fatal(err)
					}
					for _, row := range rows {
						if row.StepName != string(saga.StepCreditCommission) {
							t.Errorf("unfinished step %s", row.StepName)
						}
					}
					if len(rows) > 0 {
						txn, err := w.txns.GetByID(*rows[0].OrderTransactionID)
						if err != nil {
							t.Fatal(err)
						}
						if err := w.db.Model(txn).UpdateColumn("pending", false).Error; err != nil {
							t.Fatal(err)
						}
						r := NewSagaRecovery(repository.NewSagaLogRepository(w.db), w.ledger, w.orders, "state", nil, cronreg.NewRegistry("test", nil)).
							WithBankAccounts(bankAccountName("bank")).WithFillRecoverer(w.svc, w.txns)
						if err := r.reconcileStep(context.Background(), rows[0]); err != nil {
							t.Fatal(err)
						}
					}
					if got, want := w.ledger.balance["bank"], expected.ledger.balance["bank"]; !got.Equal(want) {
						t.Errorf("bank: %s, want %s", got, want)
					}
				})
			}
		}
	}
}

// TestFill_RefusedIsUndoneCompletely: when a later step is refused, nothing of the
// transaction is left, also when the undoing is interrupted.
func TestFill_RefusedIsUndoneCompletely(t *testing.T) {
	run := func(t *testing.T, o *outage) *fillWorld {
		w := newFillWorld(t, t.Name(), "forex", o)
		w.ledger.refuse = "client-base"
		if err := w.fill(t); err == nil {
			t.Fatal("the fill succeeded")
		}
		if got := w.ledger.balance["client"]; !got.IsZero() {
			t.Errorf("client: %s, want 0", got)
		}
		if got := w.ledger.balance["bank"]; !got.IsZero() {
			t.Errorf("bank: %s, want 0", got)
		}
		return w
	}
	o := &outage{}
	t.Run("plain", func(t *testing.T) { run(t, o) })
	for at := 1; at <= o.calls; at++ {
		for _, answered := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d/%v", at, answered), func(t *testing.T) { run(t, &outage{at: at, answered: answered}) })
		}
	}
}

// TestSagaRecovery_LeavesUnfinishedFillsToTheEngine: both working on the same saga could
// complete a step that is being undone.
func TestSagaRecovery_LeavesUnfinishedFillsToTheEngine(t *testing.T) {
	w := newFillWorld(t, t.Name(), "buy", &outage{})
	txn := &model.OrderTransaction{OrderID: w.order.ID, Quantity: 5, Pending: true, ExecutedAt: time.Now()}
	if err := w.txns.Create(txn); err != nil {
		t.Fatal(err)
	}
	r := NewSagaRecovery(repository.NewSagaLogRepository(w.db), w.ledger, w.orders, "", nil, cronreg.NewRegistry("test", nil)).WithFillRecoverer(w.svc, w.txns)
	step := model.SagaLog{OrderTransactionID: &txn.ID}
	if !r.engineOwns(step) {
		t.Error("the step of an unfinished transaction is taken")
	}
	if _, err := w.orders.FinishFill(txn); err != nil {
		t.Fatal(err)
	}
	if r.engineOwns(step) {
		t.Error("the step of a finished transaction is not taken")
	}
}
