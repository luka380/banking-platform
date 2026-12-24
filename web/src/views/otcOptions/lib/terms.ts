import { compareDecimals, isDecimal, normalizeDecimal } from '@/lib/utils/decimal'

/** What the two sides of an option negotiate about, as the user typed it. */
export interface OtcTerms {
  quantity: string
  strike_price: string
  premium: string
  settlement_date: string
}

/** Fills the form with the terms on the table; a missing term stays empty. */
export function toTerms(source: {
  quantity?: string | number | null
  strike_price?: string | null
  premium?: string | null
  settlement_date?: string | null
}): OtcTerms {
  const text = (value: string | number | null | undefined) =>
    isDecimal(String(value ?? '')) ? normalizeDecimal(String(value)) : ''
  return {
    quantity: text(source.quantity),
    strike_price: text(source.strike_price),
    premium: text(source.premium),
    settlement_date: source.settlement_date?.slice(0, 10) ?? '',
  }
}

export function isPositive(value: string): boolean {
  return isDecimal(value) && compareDecimals(value, '0') > 0
}

export function areTermsValid(terms: OtcTerms): boolean {
  return (
    isPositive(terms.quantity) &&
    isPositive(terms.strike_price) &&
    isPositive(terms.premium) &&
    terms.settlement_date !== ''
  )
}
