package model

// PaymentFilter narrows a payment list. Zero fields do not filter.
type PaymentFilter struct {
	DateFrom  string // RFC 3339 or YYYY-MM-DD
	DateTo    string // RFC 3339 or YYYY-MM-DD, meaning the whole day
	Status    string // one status, or several separated by commas
	AmountMin float64
	AmountMax float64
}
