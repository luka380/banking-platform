import {
  maskCardNumber,
  formatAccountOption,
  formatCurrency,
  formatDate,
  formatDateTime,
  formatNumber,
  formatPercent,
  formatPercentChange,
  formatPrice,
  formatShare,
} from './format'

describe('formatAccountOption', () => {
  it('shows name, full account number and currency', () => {
    expect(
      formatAccountOption({
        account_name: 'Main',
        account_number: '265000000000123423',
        currency_code: 'USD',
      })
    ).toBe('Main · 265-0000000001234-23 (USD)')
  })

  it('falls back to the account number when the name is blank (never shows just an id)', () => {
    expect(
      formatAccountOption({ account_name: '', account_number: '111222333', currency_code: 'EUR' })
    ).toBe('111222333 (EUR)')
  })

  it('omits the currency when it is missing', () => {
    expect(
      formatAccountOption({ account_name: 'Savings', account_number: '999', currency_code: '' })
    ).toBe('Savings · 999')
  })
})

describe('maskCardNumber', () => {
  it('masks 16-digit card with spaced format', () => {
    expect(maskCardNumber('4111111111111111')).toBe('4111 **** **** 1111')
  })

  it('masks 15-digit AMEX card', () => {
    expect(maskCardNumber('341111111111111')).toBe('3411 **** *** 1111')
  })

  it('returns short numbers as-is', () => {
    expect(maskCardNumber('1234567')).toBe('1234567')
  })
})

describe('formatShare', () => {
  it('shows the fraction the API sends as a percentage', () => {
    expect(formatShare('1')).toBe('100.00%')
    expect(formatShare('0.085')).toBe('8.50%')
  })
})

describe('formatPercentChange', () => {
  it('shows the sign of a change', () => {
    expect(formatPercentChange('0.56')).toBe('+0.56%')
    expect(formatPercentChange('-0.24')).toBe('-0.24%')
    expect(formatPercentChange('0')).toBe('0.00%')
    expect(formatPercentChange(null)).toBe('—')
  })
})

describe('numbers', () => {
  it('shows money with two decimals, thousands separators and the currency', () => {
    expect(formatCurrency('2999.0499', 'EUR')).toBe('2,999.05 EUR')
    expect(formatCurrency(1234567.5, 'RSD')).toBe('1,234,567.50 RSD')
    expect(formatCurrency('-12.3', 'USD')).toBe('-12.30 USD')
  })

  it('shortens the long decimals of fund values and keeps large amounts exact', () => {
    expect(formatCurrency('105.12345678901234567890', 'RSD')).toBe('105.12 RSD')
    expect(formatCurrency('9007199254740993.01', 'RSD')).toBe('9,007,199,254,740,993.01 RSD')
  })

  it('does not show a negative zero', () => {
    expect(formatCurrency('-0.001', 'RSD')).toBe('0.00 RSD')
  })

  it('shows a dash for a missing or unreadable value', () => {
    expect(formatCurrency('', 'RSD')).toBe('—')
    expect(formatCurrency(undefined, 'RSD')).toBe('—')
    expect(formatPrice('n/a')).toBe('—')
    expect(formatPercent(null)).toBe('—')
    expect(formatDate(null)).toBe('—')
    expect(formatDateTime('not a date')).toBe('—')
  })

  it('shows prices with up to four decimals', () => {
    expect(formatPrice('1.08234')).toBe('1.0823')
    expect(formatPrice('190', 'USD')).toBe('190.00 USD')
  })

  it('shows quantities without needless decimals', () => {
    expect(formatNumber(1500000)).toBe('1,500,000')
    expect(formatNumber('2.5000')).toBe('2.5')
  })
})

describe('dates', () => {
  it('shows one format for every kind of date the API sends', () => {
    expect(formatDate('2026-12-24')).toBe('24 Dec 2026')
    expect(formatDate('2026-12-24T10:00:00Z')).toBe('24 Dec 2026')
    expect(formatDate('2026-12-24 10:00:00 UTC')).toBe('24 Dec 2026')
    expect(formatDate(Date.UTC(2026, 11, 24, 10) / 1000)).toBe('24 Dec 2026')
  })

  it('adds the time in the 24-hour format', () => {
    expect(formatDateTime('2026-12-24T14:05:00')).toBe('24 Dec 2026, 14:05')
  })
})
