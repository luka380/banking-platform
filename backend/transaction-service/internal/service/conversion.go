package service

import (
	"context"
	"fmt"

	"github.com/shopspring/decimal"

	accountpb "github.com/exbanka/contract/accountpb"
	shared "github.com/exbanka/contract/shared"
	sharedsaga "github.com/exbanka/contract/shared/saga"
)

// conversion is money that changes currency on its way between two accounts. The
// bank takes debit (with the commission) in one currency and pays received in the
// other, from its own accounts.
type conversion struct {
	sagaID                   string
	memo                     string // the text on the statements
	from, to                 string // account numbers
	fromCurrency, toCurrency string
	debit, received          decimal.Decimal
}

// conversionSteps returns the four saga steps: debit the sender, credit the bank,
// debit the bank, credit the recipient. A failed step undoes the ones before it.
func conversionSteps(ctx context.Context, accounts accountpb.AccountServiceClient, bankAccounts accountpb.BankAccountServiceClient,
	retry shared.RetryConfig, c conversion) ([]sagaStep, error) {
	var bank *accountpb.ListBankAccountsResponse
	if err := shared.Retry(ctx, retry, func() error {
		var e error
		bank, e = bankAccounts.ListBankAccounts(ctx, &accountpb.ListBankAccountsRequest{})
		return e
	}); err != nil {
		return nil, fmt.Errorf("failed to fetch bank accounts: %w", err)
	}
	bankFrom, err := findBankAccountByCurrency(bank.GetAccounts(), c.fromCurrency)
	if err != nil {
		return nil, fmt.Errorf("no bank account for from-currency %s: %w", c.fromCurrency, err)
	}
	// The gateway creates bank accounts without money, so pick one that can pay.
	bankTo, err := findBankAccountByCurrencyWithBalance(bank.GetAccounts(), c.toCurrency, c.received)
	if err != nil {
		return nil, fmt.Errorf("no bank account with sufficient balance for to-currency %s: %w", c.toCurrency, err)
	}

	step := func(name sharedsaga.StepKind, account string, amount decimal.Decimal) sagaStep {
		return sagaStep{
			name: name, accountNumber: account, amount: amount,
			execute: func(ctx context.Context) error {
				return shared.Retry(ctx, retry, func() error {
					_, e := accounts.UpdateBalance(ctx, &accountpb.UpdateBalanceRequest{
						AccountNumber: account, Amount: amount.StringFixed(4), UpdateAvailable: true, Memo: c.memo,
						IdempotencyKey: sharedsaga.IdempotencyKey(c.sagaID, name),
					})
					return e
				})
			},
		}
	}
	return []sagaStep{
		step(sharedsaga.StepDebitUserFrom, c.from, c.debit.Neg()),
		step(sharedsaga.StepCreditBankFrom, bankFrom, c.debit),
		step(sharedsaga.StepDebitBankTo, bankTo, c.received.Neg()),
		step(sharedsaga.StepCreditUserTo, c.to, c.received),
	}, nil
}
