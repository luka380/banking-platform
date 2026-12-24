package model

import "github.com/shopspring/decimal"

// Money rounds an amount to the four decimals that the database keeps. Every amount goes
// through it before it is used. Otherwise the balance, the held money and the ledger are
// each rounded on their own, and an order can leave 0.0001 more than there was.
func Money(amount decimal.Decimal) decimal.Decimal { return amount.Round(4) }
