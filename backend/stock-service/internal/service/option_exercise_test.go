package service

import (
	"context"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	contract "github.com/exbanka/contract/kafka"
	"github.com/exbanka/contract/testutil"
	"github.com/exbanka/stock-service/internal/model"
	"github.com/exbanka/stock-service/internal/repository"
)

type sentNotifications []contract.GeneralNotificationMessage

func (s *sentNotifications) PublishGeneralNotification(_ context.Context, msg contract.GeneralNotificationMessage) error {
	*s = append(*s, msg)
	return nil
}

// exerciseWorld is a client with 2 options (200 shares at 100 dollars) and 250 shares, and a
// real database.
type exerciseWorld struct {
	svc      *PortfolioService
	mocks    *portfolioMocks
	holdings *repository.HoldingRepository
	repo     *repository.OptionExerciseRepository
	option   *model.Holding
	sent     sentNotifications
}

func newExerciseWorld(t *testing.T, optionType string) *exerciseWorld {
	db := testutil.SetupTestDB(t, &model.Holding{}, &model.OptionExercise{}, &model.CapitalGain{})
	w := &exerciseWorld{holdings: repository.NewHoldingRepository(db), repo: repository.NewOptionExerciseRepository(db)}
	w.svc, w.mocks = buildPortfolioService()
	w.svc.holdingRepo = w.holdings
	w.svc = w.svc.WithOptionExercises(w.repo, &w.sent)
	price := map[string]float64{"call": 150, "put": 50}[optionType]
	w.mocks.listingRepo.addListing(stockListing(10, 500, price))
	w.mocks.stockRepo.addStock(&model.Stock{ID: 500, Ticker: "AAPL"})
	w.mocks.optionRepo.addOption(&model.Option{
		ID: 1, OptionType: optionType, StockID: 500, StrikePrice: decimal.NewFromInt(100), SettlementDate: time.Now().AddDate(0, 1, 0),
	})
	w.option = &model.Holding{OwnerType: model.OwnerClient, OwnerID: ptrU64(42), SecurityType: "option", SecurityID: 1, Ticker: "OPT", Quantity: 2, AveragePrice: decimal.NewFromInt(5), ContractSize: 100, AccountID: 1}
	shares := &model.Holding{OwnerType: model.OwnerClient, OwnerID: ptrU64(42), SecurityType: "stock", SecurityID: 500, Ticker: "AAPL", Quantity: 250, AveragePrice: decimal.NewFromInt(90), AccountID: 1}
	for _, h := range []*model.Holding{w.option, shares} {
		if err := w.holdings.Upsert(context.Background(), h); err != nil {
			t.Fatal(err)
		}
	}
	return w
}

func (w *exerciseWorld) exercise() (*ExerciseResult, error) {
	return w.svc.ExerciseOption(w.option.ID, model.OwnerClient, ptrU64(42))
}

// has returns how many options and shares the client holds.
func (w *exerciseWorld) has() (options, shares int64) {
	if h, err := w.holdings.GetByOwnerAndSecurity(model.OwnerClient, ptrU64(42), "option", 1); err == nil {
		options = h.Quantity
	}
	if h, err := w.holdings.GetByOwnerAndSecurity(model.OwnerClient, ptrU64(42), "stock", 500); err == nil {
		shares = h.Quantity
	}
	return options, shares
}

func (w *exerciseWorld) check(t *testing.T, when string, wantOptions, wantShares int64) {
	t.Helper()
	if options, shares := w.has(); options != wantOptions || shares != wantShares {
		t.Errorf("%s: %d options and %d shares, want %d and %d", when, options, shares, wantOptions, wantShares)
	}
}

func TestExerciseOption_ALostAnswerIsAskedForAgain(t *testing.T) {
	for kind, after := range map[string]int64{"call": 450, "put": 50} {
		t.Run(kind, func(t *testing.T) {
			w := newExerciseWorld(t, kind)
			w.mocks.accountClient.updateBalErr = status.Error(codes.Unavailable, "account-service is away")
			result, err := w.exercise()
			if err != nil || result.Status != model.OptionExercisePending {
				t.Fatalf("got %+v, %v; want a pending exercise", result, err)
			}
			if _, err := w.exercise(); err == nil {
				t.Fatal("the same options were exercised again")
			}
			if err := w.svc.FinishExercises(context.Background()); err != nil {
				t.Fatal(err)
			}
			if options, _ := w.has(); options != 0 || len(w.sent) != 0 {
				t.Fatalf("still no answer, but %d options are back and %d notifications were sent", options, len(w.sent))
			}

			w.mocks.accountClient.updateBalErr = nil
			w.mocks.accountClient.updateBalCalls = nil
			for range 2 {
				if err := w.svc.FinishExercises(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			w.check(t, "finished", 0, after)
			calls := w.mocks.accountClient.updateBalCalls
			if len(calls) != 1 || calls[0].IdempotencyKey != "option-exercise-1" {
				t.Errorf("money moved with %+v", calls)
			}
			if len(w.sent) != 1 || w.sent[0].Type != "OPTION_EXERCISED" || w.sent[0].UserID != 42 {
				t.Errorf("notifications: %+v", w.sent)
			}
		})
	}
}

func TestExerciseOption_ARefusalGivesEverythingBack(t *testing.T) {
	for _, kind := range []string{"call", "put"} {
		t.Run(kind, func(t *testing.T) {
			w := newExerciseWorld(t, kind)
			w.mocks.accountClient.updateBalErr = status.Error(codes.FailedPrecondition, "insufficient funds")
			if _, err := w.exercise(); status.Code(err) != codes.FailedPrecondition {
				t.Fatalf("got %v", err)
			}
			w.check(t, "refused", 2, 250)
			got, err := w.holdings.GetByID(w.option.ID)
			if err != nil || !got.AveragePrice.Equal(decimal.NewFromInt(5)) || got.ContractSize != 100 {
				t.Errorf("the holding came back as %+v (%v)", got, err)
			}
			w.mocks.accountClient.updateBalErr = nil
			if _, err := w.exercise(); err != nil {
				t.Errorf("with money: %v", err)
			}
		})
	}
}

func TestExerciseOption_NotWhileASellOrderHoldsTheOptions(t *testing.T) {
	w := newExerciseWorld(t, "call")
	w.option.ReservedQuantity = 1
	if err := w.holdings.Update(w.option); err != nil {
		t.Fatal(err)
	}
	if _, err := w.exercise(); status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("got %v", err)
	}
	w.check(t, "refused", 2, 250)
	if len(w.mocks.accountClient.updateBalCalls) != 0 {
		t.Error("money was taken")
	}
}
