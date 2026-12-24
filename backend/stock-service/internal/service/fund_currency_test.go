package service

import (
	"context"
	"errors"
	"testing"

	"github.com/shopspring/decimal"

	accountpb "github.com/exbanka/contract/accountpb"
)

// failOn fails the first movement of an account and records the others.
type failOn struct {
	*fakeFundAccountClient
	account string
}

func (f *failOn) CreditAccount(ctx context.Context, number string, amount decimal.Decimal, memo, key string) (*accountpb.AccountResponse, error) {
	if number == f.account {
		f.account = ""
		return nil, errors.New("refused")
	}
	return f.fakeFundAccountClient.CreditAccount(ctx, number, amount, memo, key)
}

func (f *failOn) DebitAccount(ctx context.Context, number string, amount decimal.Decimal, memo, key string) (*accountpb.AccountResponse, error) {
	if number == f.account {
		f.account = ""
		return nil, errors.New("refused")
	}
	return f.fakeFundAccountClient.DebitAccount(ctx, number, amount, memo, key)
}

// When an investor uses another currency than RSD, the bank takes one currency and gives
// the other. Nothing appears or disappears, also when a movement is refused.
func TestFundMoney_InAnotherCurrency_StaysInTheBank(t *testing.T) {
	currencyOf := map[string]string{"USER": "EUR", "FUND": "RSD", "BANK-RSD": "RSD", "bank-RSD": "RSD", "bank-EUR": "EUR"}
	fee := &fakeFundSettings{values: map[string]decimal.Decimal{"fund_redemption_fee_pct": dinars("0.005")}}
	for name, run := range map[string]func(t *testing.T, refuse string) (*fakeFundAccountClient, error){
		"investment": func(t *testing.T, refuse string) (*fakeFundAccountClient, error) {
			fx := newInvestSagaFixture(t)
			fx.accounts.setOwner(5001, 99, "EUR")
			fx.exch.rate, fx.exch.convert = "117", "5850"
			fx.svc.accounts = &failOn{fx.accounts, refuse}
			_, err := fx.svc.Invest(context.Background(), InvestInput{
				FundID: fx.fund.ID, ActorUserID: 99, ActorSystemType: "client", SourceAccountID: 5001, Amount: decimal.NewFromInt(50), Currency: "EUR",
			})
			return fx.accounts, err
		},
		"withdrawal": func(t *testing.T, refuse string) (*fakeFundAccountClient, error) {
			fx := newRedeemFixture(t, fee, true)
			seedPosition(t, fx.pos, fx.fund.ID, 99, decimal.NewFromInt(1000))
			fx.accounts.setOwner(5001, 99, "EUR")
			fx.svc.exchange = &fakeFundExchangeClient{convert: "8.4", rate: "0.0085"}
			fx.svc.accounts = &failOn{fx.accounts, refuse}
			_, err := fx.svc.Redeem(context.Background(), RedeemInput{
				FundID: fx.fund.ID, ActorUserID: 99, ActorSystemType: "client", AmountRSD: decimal.NewFromInt(1000), TargetAccountID: 5001,
			})
			return fx.accounts, err
		},
	} {
		for _, refuse := range []string{"", "bank-EUR", "bank-RSD", "USER", "FUND"} {
			t.Run(name+" "+refuse, func(t *testing.T) {
				accounts, err := run(t, refuse)
				if (err == nil) != (refuse == "") {
					t.Fatalf("answer %v", err)
				}
				total := map[string]decimal.Decimal{}
				for number, currency := range currencyOf {
					change := accounts.sumCredited(number).Sub(accounts.sumDebited(number))
					if refuse != "" && !change.IsZero() {
						t.Errorf("%s changed by %s after a failure", number, change)
					}
					total[currency] = total[currency].Add(change)
				}
				for currency, change := range total {
					if !change.IsZero() {
						t.Errorf("%s %s appeared", change, currency)
					}
				}
				if refuse == "" && !accounts.sumCredited("bank-EUR").Add(accounts.sumDebited("bank-EUR")).IsPositive() {
					t.Error("the bank did not change the currency")
				}
			})
		}
	}
}
