package service

import (
	"context"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	accountpb "github.com/exbanka/contract/accountpb"
	"github.com/exbanka/contract/cronreg"
	"github.com/exbanka/stock-service/internal/model"
	"github.com/exbanka/stock-service/internal/repository"
)

func (f *sharesFixture) last() *model.FundContribution {
	f.t.Helper()
	var c model.FundContribution
	require.NoError(f.t, f.db.Order("id DESC").First(&c).Error)
	return &c
}

// finish runs the sweep and the saga recovery as if a few minutes had passed.
func (f *sharesFixture) finish() {
	f.t.Helper()
	past := time.Now().Add(-5 * time.Minute)
	require.NoError(f.t, f.db.Exec("UPDATE fund_contributions SET updated_at = ?", past).Error)
	require.NoError(f.t, f.db.Exec("UPDATE saga_logs SET updated_at = ?", past).Error)
	r := NewSagaRecovery(repository.NewSagaLogRepository(f.db), nil, nil, "", nil, cronreg.NewRegistry("test", nil)).WithFundRecoverer(f.svc)
	r.AlsoRun(f.svc.FinishContributions)
	require.NoError(f.t, r.Reconcile(context.Background()))
}

func (f *sharesFixture) noticed(kinds ...string) {
	f.t.Helper()
	var got []string
	for _, m := range f.notices.msgs {
		got = append(got, m.Type)
	}
	require.Equal(f.t, kinds, got)
}

func (f *sharesFixture) nothingOpen() {
	f.t.Helper()
	var n int64
	require.NoError(f.t, f.db.Model(&model.SagaLog{}).Where("status IN ('pending', 'compensating')").Count(&n).Error)
	require.Zero(f.t, n, "open steps")
}

func TestFund_ALostAnswerIsNotAFailure(t *testing.T) {
	for _, booked := range []bool{true, false} {
		for _, account := range []string{"ONE", "FUND"} {
			f := newSharesFixture(t)
			f.invest(2, "1000")
			f.money.lose[account] = booked
			f.invest(1, "3000")
			require.Equal(t, "pending", f.last().Status, account)
			require.ErrorIs(t, f.redeem(2, "500"), ErrFundBusy, "nobody knows the value of the fund now")
			for range 3 {
				f.finish()
			}
			require.Equal(t, "completed", f.last().Status)
			f.has("ONE", "7000.00")
			f.has("FUND", "4000.00")
			require.Equal(t, "3000.00", f.worth(1))
			f.noticed("FUND_INVESTMENT_COMPLETED")
			f.nothingOpen()
		}
		for _, account := range []string{"FUND", "ONE", "BANK"} {
			f := newSharesFixture(t)
			f.invest(1, "3000")
			f.money.lose[account] = booked
			require.NoError(t, f.redeem(1, "1000"))
			require.Equal(t, "pending", f.last().Status, account)
			for range 3 {
				f.finish()
			}
			f.has("ONE", "7995.00")
			f.has("FUND", "2000.00")
			f.has("BANK", "5.00")
			require.Equal(t, "2000.00", f.worth(1))
			f.noticed("FUND_PAYOUT_COMPLETED")
			f.nothingOpen()
		}
	}
}

func TestFund_RefusedAfterALostAnswer(t *testing.T) {
	f := newSharesFixture(t)
	f.money.lose["FUND"] = false
	f.invest(1, "3000")
	f.money.refuse = "FUND"
	for range 3 {
		f.finish()
	}
	require.Equal(t, "failed", f.last().Status)
	f.has("ONE", "10000.00")
	f.has("FUND", "0.00")
	f.noticed("FUND_INVESTMENT_FAILED")
	f.nothingOpen()

	f.money.refuse = ""
	f.invest(1, "3000")
	f.money.lose["ONE"] = false
	require.NoError(t, f.redeem(1, "all"))
	f.money.refuse = "ONE" // his account was closed
	for range 3 {
		f.finish()
	}
	require.Equal(t, "failed", f.last().Status)
	f.has("FUND", "3000.00")
	require.Equal(t, "3000.00", f.worth(1))
}

// The refund of a refused investment gets lost, too.
func TestFund_AnUndoIsFinished(t *testing.T) {
	f := newSharesFixture(t)
	f.money.refuse = "FUND"
	f.svc.accounts = &loseSecondBooking{moneyBox: f.money, account: "ONE"}
	f.invest(1, "3000")
	require.Equal(t, "pending", f.last().Status)
	f.has("ONE", "7000.00")
	for range 3 {
		f.finish()
	}
	require.Equal(t, "failed", f.last().Status)
	f.has("ONE", "10000.00")
	f.nothingOpen()
}

type loseSecondBooking struct {
	*moneyBox
	account string
	seen    int
}

func (l *loseSecondBooking) before(account string) {
	if account == l.account {
		if l.seen++; l.seen == 2 {
			l.lose[account] = false
		}
	}
}

func (l *loseSecondBooking) DebitAccount(ctx context.Context, number string, amount decimal.Decimal, memo, key string) (*accountpb.AccountResponse, error) {
	l.before(number)
	return l.moneyBox.DebitAccount(ctx, number, amount, memo, key)
}

func (l *loseSecondBooking) CreditAccount(ctx context.Context, number string, amount decimal.Decimal, memo, key string) (*accountpb.AccountResponse, error) {
	l.before(number)
	return l.moneyBox.CreditAccount(ctx, number, amount, memo, key)
}

// The process ended after the contribution was stored and before the first step.
func TestFund_AStoredContributionIsFinished(t *testing.T) {
	f := newSharesFixture(t)
	one := uint64(1)
	require.NoError(t, f.db.Create(&model.FundContribution{
		FundID: f.fund.ID, OwnerType: model.OwnerClient, OwnerID: &one, Direction: "invest", AmountNative: dinars("3000"), NativeCurrency: "RSD",
		AmountRSD: dinars("3000"), Units: dinars("3000"), CostRSD: dinars("3000"), SourceOrTargetAccountID: 1, SagaID: "s", Status: "pending",
	}).Error)
	f.finish()
	require.Equal(t, "completed", f.last().Status)
	require.Equal(t, "3000.00", f.worth(1))
	f.has("ONE", "7000.00")
}

func TestFund_OneInvestmentPerSaga(t *testing.T) {
	f := newSharesFixture(t)
	for range 2 {
		c, err := f.svc.Invest(context.Background(), InvestInput{FundID: f.fund.ID, ActorUserID: 1, ActorSystemType: "client", SourceAccountID: 1, Amount: dinars("3000"), Currency: "RSD", SagaID: "september"})
		require.NoError(t, err)
		require.Equal(t, "completed", c.Status)
	}
	f.has("ONE", "7000.00")
}

// slowMarket stores the sales; fill pays them.
type slowMarket struct {
	f     *sharesFixture
	price string
	full  bool // nothing can be sold
}

func (m *slowMarket) CreateOrder(_ context.Context, in CreateOrderRequest) (*model.Order, error) {
	if m.full {
		return nil, errRefused
	}
	order := &model.Order{FundID: &in.OnBehalfOfFundID, OwnerType: model.OwnerBank, Direction: "sell", OrderType: "market", Quantity: in.Quantity, Status: "approved"}
	return order, m.f.db.Create(order).Error
}

func (m *slowMarket) fill() {
	var orders []model.Order
	require.NoError(m.f.t, m.f.db.Find(&orders, "NOT is_done").Error)
	for _, o := range orders {
		m.f.money.balance["FUND"] = m.f.money.balance["FUND"].Add(dinars(m.price).Mul(decimal.NewFromInt(o.Quantity)))
		require.NoError(m.f.t, m.f.db.Exec("UPDATE orders SET is_done = true WHERE id = ?", o.ID).Error)
		require.NoError(m.f.t, m.f.db.Exec("UPDATE fund_holdings SET quantity = quantity - ?", o.Quantity).Error)
	}
}

// newSlowFund has 3000 RSD of client 1 and 1000 RSD of client 2: 500 in cash and 35 shares.
func newSlowFund(t *testing.T) (*sharesFixture, *slowMarket) {
	saved := defaultLiquidationConfig
	defaultLiquidationConfig = liquidationConfig{pollEvery: time.Millisecond, timeout: 5 * time.Millisecond}
	t.Cleanup(func() { defaultLiquidationConfig = saved })
	f := newSharesFixture(t)
	f.invest(1, "3000")
	f.invest(2, "1000")
	f.money.balance["FUND"] = dinars("500")
	require.NoError(t, f.db.Create(&model.StockExchange{ID: 1, Currency: "RSD"}).Error)
	require.NoError(t, f.db.Create(&model.Listing{ID: 1, SecurityID: 10, SecurityType: "stock", ExchangeID: 1, Price: dinars("100")}).Error)
	require.NoError(t, f.db.Create(&model.FundHolding{FundID: f.fund.ID, SecurityType: "stock", SecurityID: 10, Quantity: 35, AveragePriceRSD: dinars("100")}).Error)
	market := &slowMarket{f: f, price: "100"}
	f.svc = f.svc.WithPositionReads(repository.NewListingRepository(f.db)).WithLiquidation(market)
	return f, market
}

func TestFund_APayoutWaitsForTheSales(t *testing.T) {
	f, market := newSlowFund(t)
	require.NoError(t, f.redeem(1, "2000"))
	c := f.last()
	require.True(t, c.Status == "pending" && c.Waiting, "%+v", c)
	f.noticed("FUND_PAYOUT_DELAYED")
	require.Equal(t, uint64(1), f.notices.msgs[0].UserID)

	_, err := f.svc.Invest(context.Background(), InvestInput{FundID: f.fund.ID, ActorUserID: 1, ActorSystemType: "client", SourceAccountID: 1, Amount: dinars("100"), Currency: "RSD"})
	require.ErrorIs(t, err, ErrFundPayoutPending)
	require.ErrorIs(t, f.redeem(1, "100"), ErrFundPayoutPending)
	f.invest(2, "200") // the others go on

	f.finish()
	require.True(t, f.last().Waiting || f.last().Direction == "invest")
	f.has("ONE", "7000.00")

	market.fill()
	for range 2 {
		f.finish()
	}
	f.has("ONE", "8990.00")
	f.has("BANK", "10.00")
	require.Equal(t, "1000.00", f.worth(1))
	f.noticed("FUND_PAYOUT_DELAYED", "FUND_PAYOUT_COMPLETED")
}

func TestFund_AWaitingPayoutEnds(t *testing.T) {
	f, market := newSlowFund(t)
	require.NoError(t, f.redeem(1, "all"))
	market.price = "10" // the market falls; the share is worth less, and all of it was asked for
	require.NoError(t, f.db.Exec("UPDATE listings SET price = 10").Error)
	for range 3 {
		market.fill()
		f.finish()
	}
	require.Equal(t, "completed", f.last().Status)
	require.Equal(t, "0.00", f.worth(1))

	f, market = newSlowFund(t)
	require.NoError(t, f.redeem(1, "2000"))
	require.NoError(t, f.db.Exec("UPDATE orders SET is_done = true").Error) // cancelled
	market.full = true
	f.finish()
	require.Equal(t, "failed", f.last().Status)
	require.Equal(t, "3000.00", f.worth(1))
	f.noticed("FUND_PAYOUT_DELAYED", "FUND_PAYOUT_FAILED")

	f, market = newSlowFund(t)
	market.full = true
	require.ErrorIs(t, f.redeem(1, "2000"), ErrInsufficientFundCash)
}

func TestSagaRecovery_WaitsForAService(t *testing.T) {
	require.True(t, willEnd(status.Error(codes.Unavailable, "down")))
	require.False(t, willEnd(errRefused))
}
