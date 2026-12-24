export interface ExchangeRate {
  from_currency: string
  to_currency: string
  buy_rate: string
  sell_rate: string
  updated_at: string
}

export interface ConversionResult {
  from_currency: string
  to_currency: string
  input_amount: string
  /** What the client gets. The commission is charged besides it. */
  converted_amount: string
  /** In the source currency, as for a transfer. */
  commission: string
  /** The same as a fraction of the amount. */
  commission_rate: string
  effective_rate: string
}

export interface ConvertCurrencyRequest {
  from_currency: string
  to_currency: string
  amount: string
}
