package service

import (
	"context"
	"fmt"

	"github.com/shopspring/decimal"

	"github.com/exbanka/contract/shared/saga"
)

// BankAccounts finds the bank's own account in a currency. When a client pays in one
// currency and somebody gets another one, the bank takes the first into its account and
// pays the second from its account, so that no currency appears or disappears.
type BankAccounts interface {
	BankAccountNumber(ctx context.Context, currency string) (string, error)
}

type money struct {
	amount   decimal.Decimal
	currency string
}

// addExchangeSteps adds the two steps with which the bank takes one amount into its
// account and gives the other one from its account. They can be repeated and undone.
func addExchangeSteps(sg *saga.Saga, accounts FundAccountClient, banks BankAccounts, takes, gives saga.StepKind, in, out money, memo func() string, key string) *saga.Saga {
	move := func(amount decimal.Decimal, currency, key string) func(context.Context, *saga.State) error {
		return func(ctx context.Context, _ *saga.State) error {
			if amount.IsZero() {
				return nil
			}
			if banks == nil {
				return errSagaDepsNotWired
			}
			number, err := banks.BankAccountNumber(ctx, currency)
			if err != nil {
				return fmt.Errorf("account of the bank in %s: %w", currency, err)
			}
			if amount.IsPositive() {
				_, err = accounts.CreditAccount(ctx, number, amount, memo(), key)
			} else {
				_, err = accounts.DebitAccount(ctx, number, amount.Neg(), memo(), key)
			}
			return err
		}
	}
	return sg.
		Add(saga.Step{
			Name:     takes,
			Forward:  move(in.amount, in.currency, key+"-bank-in"),
			Backward: move(in.amount.Neg(), in.currency, key+"-bank-in-comp"),
		}).
		Add(saga.Step{
			Name:     gives,
			Forward:  move(out.amount.Neg(), out.currency, key+"-bank-out"),
			Backward: move(out.amount, out.currency, key+"-bank-out-comp"),
		})
}
