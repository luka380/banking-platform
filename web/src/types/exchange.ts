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
  /** What the client gets, after the commission. */
  converted_amount: string
  /** A fraction: "0.005" is 0.5%. */
  commission_rate: string
  effective_rate: string
}

export interface ConvertCurrencyRequest {
  from_currency: string
  to_currency: string
  amount: string
}
