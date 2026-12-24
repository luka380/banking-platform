package service

import (
	"context"
	"sync"
	"testing"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	accountpb "github.com/exbanka/contract/accountpb"
	"github.com/exbanka/stock-service/internal/model"
	"github.com/exbanka/stock-service/internal/repository"
)

// moneyBox is account-service: accounts by number, with keys that work once.
type moneyBox struct {
	mu      sync.Mutex
	balance map[string]decimal.Decimal
	id      map[uint64]string
	owner   map[uint64]uint64
	used    map[string]bool
	refuse  string // credits to this account fail

	// lose makes the next booking on an account end without an answer: true after it was
	// booked, false before.
	lose map[string]bool
}

func (b *moneyBox) GetAccount(_ context.Context, in *accountpb.GetAccountRequest) (*accountpb.AccountResponse, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	number := b.id[in.Id]
	balance := b.balance[number].String()
	return &accountpb.AccountResponse{Id: in.Id, AccountNumber: number, OwnerId: b.owner[in.Id], CurrencyCode: "RSD", Balance: balance, AvailableBalance: balance}, nil
}

func (b *moneyBox) move(number string, amount decimal.Decimal, key string) (*accountpb.AccountResponse, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.refuse == number && amount.IsPositive() {
		return nil, errRefused
	}
	booked, lost := b.lose[number]
	if lost {
		delete(b.lose, number)
		if !booked {
			return nil, errNoReply
		}
	}
	if !b.used[key] {
		if b.balance[number].Add(amount).IsNegative() {
			return nil, status.Error(codes.FailedPrecondition, "insufficient funds")
		}
		b.used[key] = true
		b.balance[number] = b.balance[number].Add(amount)
	}
	if lost {
		return nil, errNoReply
	}
	return &accountpb.AccountResponse{AccountNumber: number}, nil
}

func (b *moneyBox) CreditAccount(_ context.Context, number string, amount decimal.Decimal, _, key string) (*accountpb.AccountResponse, error) {
	return b.move(number, amount, key)
}

func (b *moneyBox) DebitAccount(_ context.Context, number string, amount decimal.Decimal, _, key string) (*accountpb.AccountResponse, error) {
	return b.move(number, amount.Neg(), key)
}

func dinars(s string) decimal.Decimal { return decimal.RequireFromString(s) }

type sharesFixture struct {
	t         *testing.T
	svc       *FundService
	money     *moneyBox
	positions *repository.ClientFundPositionRepository
	fund      *model.InvestmentFund
	db        *gorm.DB
	notices   *fakeRecurringNotifier
}

// newSharesFixture has a fund without securities and clients 1 and 2 with 10000 RSD each.
// The value of the fund changes with its cash.
func newSharesFixture(t *testing.T) *sharesFixture {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&model.InvestmentFund{}, &model.ClientFundPosition{}, &model.FundPositionSettlement{}, &model.FundContribution{}, &model.FundHolding{}, &model.SagaLog{}, &model.Order{}, &model.Listing{}, &model.StockExchange{}))
	money := &moneyBox{
		id:      map[uint64]string{100: "FUND", 1: "ONE", 2: "TWO"},
		owner:   map[uint64]uint64{1: 1, 2: 2},
		balance: map[string]decimal.Decimal{"ONE": dinars("10000"), "TWO": dinars("10000")},
		used:    map[string]bool{},
		lose:    map[string]bool{},
	}
	positions := repository.NewClientFundPositionRepository(db)
	funds := repository.NewFundRepository(db)
	svc := NewFundService(funds, &fakeBankAccountClient{}, nil).WithSaga(repository.NewSagaLogRepository(db), money, nil,
		repository.NewFundContributionRepository(db), positions, repository.NewFundHoldingRepository(db),
		&fakeFundSettings{values: map[string]decimal.Decimal{"fund_redemption_fee_pct": dinars("0.005")}},
		func(context.Context) (string, uint64, error) { return "BANK", 9, nil })
	fund := &model.InvestmentFund{Name: "Alpha", ManagerEmployeeID: 1, RSDAccountID: 100, Active: true}
	require.NoError(t, funds.Create(fund))
	notices := &fakeRecurringNotifier{}
	return &sharesFixture{t: t, svc: svc.WithNotifier(notices), money: money, positions: positions, fund: fund, db: db, notices: notices}
}

func (f *sharesFixture) invest(client uint64, amount string) {
	f.t.Helper()
	_, err := f.svc.Invest(context.Background(), InvestInput{FundID: f.fund.ID, ActorUserID: client, ActorSystemType: "client", SourceAccountID: client, Amount: dinars(amount), Currency: "RSD"})
	require.NoError(f.t, err)
}

func (f *sharesFixture) redeem(client uint64, amount string) error {
	in := RedeemInput{FundID: f.fund.ID, ActorUserID: client, ActorSystemType: "client", TargetAccountID: client, All: amount == "all"}
	if !in.All {
		in.AmountRSD = dinars(amount)
	}
	_, err := f.svc.Redeem(context.Background(), in)
	return err
}

// worth is the value of the client's share as the client reads it.
func (f *sharesFixture) worth(client uint64) string {
	f.t.Helper()
	rows, err := f.svc.ListMyPositionsDTO(context.Background(), model.OwnerClient, &client)
	require.NoError(f.t, err)
	if len(rows) == 0 {
		return "0.00"
	}
	return rows[0].CurrentValueRSD.StringFixed(2)
}

func (f *sharesFixture) has(account, want string) {
	f.t.Helper()
	if got := f.money.balance[account].StringFixed(2); got != want {
		f.t.Errorf("%s has %s, want %s", account, got, want)
	}
}

func TestFundShares_ALossIsSharedByAll(t *testing.T) {
	f := newSharesFixture(t)
	f.invest(1, "3000")
	f.invest(2, "1000")
	f.money.balance["FUND"] = dinars("3600") // -10%

	require.ErrorIs(t, f.redeem(2, "1000"), ErrFundExceedsPosition, "more than the share is worth")
	require.NoError(t, f.redeem(2, "900"))
	f.has("TWO", "9895.50") // 900 without the fee of 0.5%
	f.has("BANK", "4.50")
	f.has("FUND", "2700.00")
	require.Equal(t, "2700.00", f.worth(1), "the others keep their value")
	require.Equal(t, "0.00", f.worth(2))
}

func TestFundShares_AGainCanBeWithdrawn(t *testing.T) {
	f := newSharesFixture(t)
	f.invest(1, "1000")
	f.money.balance["FUND"] = dinars("1500")

	f.invest(2, "1000") // buys at the value now, and does not get a part of the gain
	require.Equal(t, "1500.00", f.worth(1))
	require.Equal(t, "1000.00", f.worth(2))

	require.NoError(t, f.redeem(1, "300"))
	require.Equal(t, "1200.00", f.worth(1))
	require.Equal(t, "1000.00", f.worth(2))
	one := uint64(1)
	pos, err := f.positions.GetByFundAndOwner(f.fund.ID, model.OwnerClient, &one)
	require.NoError(t, err)
	require.Equal(t, "800.00", pos.TotalContributedRSD.StringFixed(2), "300 of 1500 is a fifth of what was paid in")

	require.NoError(t, f.redeem(1, "all"))
	require.NoError(t, f.redeem(2, "all"))
	f.has("FUND", "0.00")
	f.has("BANK", "12.50")
	f.has("ONE", "10492.50")
	f.has("TWO", "9995.00")
}

func TestFundShares_TheSameShareIsPaidOnce(t *testing.T) {
	f := newSharesFixture(t)
	f.invest(1, "1000")
	f.invest(2, "1000")
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = f.redeem(1, "600")
		}()
	}
	wg.Wait()
	f.has("FUND", "1400.00")
	f.has("ONE", "9597.00")
	require.Equal(t, "400.00", f.worth(1))
	require.Equal(t, "1000.00", f.worth(2))
}

func TestFundShares_ARefusedPayoutGivesTheShareBack(t *testing.T) {
	f := newSharesFixture(t)
	f.invest(1, "1000")
	f.money.refuse = "ONE"
	require.Error(t, f.redeem(1, "400"))
	f.has("FUND", "1000.00")
	f.has("BANK", "0.00")
	require.Equal(t, "1000.00", f.worth(1))
}
