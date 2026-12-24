package service

import (
	"context"
	"errors"
	"testing"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	accountpb "github.com/exbanka/contract/accountpb"
	shared "github.com/exbanka/contract/shared"
	"github.com/exbanka/transaction-service/internal/model"
)

// newConversionFixture: client 1 pays 10,000 RSD to the EUR account of client 2.
// The rate gives 85 EUR and the commission is 0.5%.
func newConversionFixture(t *testing.T) (*PaymentService, *mockPaymentRepo, *mockAccountClientForTransfer, *recordingNotifier) {
	t.Helper()
	repo, notes := newMockPaymentRepo(), &recordingNotifier{}
	accounts := &mockAccountClientForTransfer{ownerOverrides: map[string]uint64{"FROM-RSD": 1, "TO-EUR-001": 2}}
	svc := NewPaymentService(repo, accounts, newTestFeeService(0, 0.5), nil, "BANK-RSD", nil).
		WithExchange(&mockExchangeClient{convertedAmount: decimal.NewFromInt(85), effectiveRate: decimal.RequireFromString("0.0085")}).
		WithBankAccounts(&mockBankAccountClient{accounts: []*accountpb.AccountResponse{
			{AccountNumber: "BANK-RSD", CurrencyCode: "RSD", AvailableBalance: "1000000"},
			{AccountNumber: "BANK-EUR-EMPTY", CurrencyCode: "EUR", AvailableBalance: "0"},
			{AccountNumber: "BANK-EUR", CurrencyCode: "EUR", AvailableBalance: "1000"},
		}})
	svc.retryConfig = shared.RetryConfig{MaxAttempts: 1}
	svc.notifier = notes
	return svc, repo, accounts, notes
}

func createConversion(t *testing.T, svc *PaymentService) *model.Payment {
	t.Helper()
	p := &model.Payment{IdempotencyKey: "fx", ClientID: 1, FromAccountNumber: "FROM-RSD", ToAccountNumber: "TO-EUR-001", InitialAmount: decimal.NewFromInt(10000)}
	require.NoError(t, svc.CreatePayment(context.Background(), p))
	return p
}

func TestPaymentConversion_CreateFixesRateAndCommission(t *testing.T) {
	svc, _, accounts, _ := newConversionFixture(t)
	p := createConversion(t, svc)
	assert.Equal(t, "RSD", p.CurrencyCode)
	assert.Equal(t, "50", p.Commission.String())
	assert.Equal(t, "10050", p.FinalAmount.String())
	assert.Equal(t, "EUR", p.RecipientCurrency)
	assert.Equal(t, "85", p.ReceivedAmount.String())
	assert.Equal(t, "0.0085", p.ExchangeRate.String())
	assert.Empty(t, accounts.calls, "no money moves before the code")
}

func TestPaymentConversion_GoesThroughTheBankOnce(t *testing.T) {
	svc, repo, accounts, notes := newConversionFixture(t)
	p := createConversion(t, svc)
	for range 3 {
		require.NoError(t, svc.ExecutePayment(context.Background(), p.ID))
	}
	assert.Equal(t, []balanceCall{
		{"FROM-RSD", "-10050.0000"}, {"BANK-RSD", "10050.0000"}, {"BANK-EUR", "-85.0000"}, {"TO-EUR-001", "85.0000"},
	}, accounts.calls)
	got, err := repo.GetByID(p.ID)
	require.NoError(t, err)
	assert.Equal(t, "completed", got.Status)
	require.Len(t, notes.notifs, 2)
	assert.Equal(t, "10000.00 RSD", notes.notifs[0].Data["amount"])
	assert.Equal(t, "85.00 EUR", notes.notifs[1].Data["amount"], "the recipient is told what arrived")
}

func TestPaymentConversion_FailedStepGivesTheMoneyBack(t *testing.T) {
	for failOn := 1; failOn <= 4; failOn++ {
		svc, repo, accounts, _ := newConversionFixture(t)
		p := createConversion(t, svc)
		accounts.failOnCall = failOn
		require.Error(t, svc.ExecutePayment(context.Background(), p.ID))

		sum := map[string]decimal.Decimal{}
		for i, c := range accounts.calls {
			if i+1 != failOn {
				sum[c.accountNumber] = sum[c.accountNumber].Add(decimal.RequireFromString(c.amount))
			}
		}
		for account, total := range sum {
			assert.True(t, total.IsZero(), "step %d failed: %s is left with %s", failOn, account, total)
		}
		got, err := repo.GetByID(p.ID)
		require.NoError(t, err)
		assert.Equal(t, "failed", got.Status)
	}
}

func TestPaymentConversion_Refused(t *testing.T) {
	cases := map[string]func(*PaymentService){
		"no rate":     func(s *PaymentService) { s.exchange = &mockExchangeClient{err: errors.New("no rate")} },
		"no exchange": func(s *PaymentService) { s.exchange = nil },
		"rounds to 0": func(s *PaymentService) { s.exchange = &mockExchangeClient{} },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			svc, repo, _, _ := newConversionFixture(t)
			change(svc)
			p := &model.Payment{IdempotencyKey: "fx", FromAccountNumber: "FROM-RSD", ToAccountNumber: "TO-EUR-001", InitialAmount: decimal.NewFromInt(1)}
			require.Error(t, svc.CreatePayment(context.Background(), p))
			assert.Empty(t, repo.payments)
		})
	}
}

func TestPaymentConversion_NoBankAccountFailsBeforeAnyDebit(t *testing.T) {
	svc, repo, accounts, _ := newConversionFixture(t)
	p := createConversion(t, svc)
	svc.bankAccounts = &mockBankAccountClient{}
	require.Error(t, svc.ExecutePayment(context.Background(), p.ID))
	assert.Empty(t, accounts.calls)
	got, err := repo.GetByID(p.ID)
	require.NoError(t, err)
	assert.Equal(t, "failed", got.Status)
}

func TestPayment_ReceivedOfAnOldRow(t *testing.T) {
	old := &model.Payment{CurrencyCode: "RSD", InitialAmount: decimal.NewFromInt(7)}
	currency, amount, rate := old.Received()
	assert.Equal(t, "RSD 7 1", currency+" "+amount.String()+" "+rate.String())
	assert.False(t, old.Converts())
}
