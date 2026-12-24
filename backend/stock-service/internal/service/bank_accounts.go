package service

import "context"

// BankAccounts finds the bank's own account in a currency. When a client pays in one
// currency and somebody gets another one, the bank takes the first into its account and
// pays the second from its account, so that no currency appears or disappears.
type BankAccounts interface {
	BankAccountNumber(ctx context.Context, currency string) (string, error)
}
