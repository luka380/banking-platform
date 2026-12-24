export function maskCardNumber(cardNumber: string): string {
  if (cardNumber.length < 8) return cardNumber
  const first = cardNumber.slice(0, 4)
  const last = cardNumber.slice(-4)
  const middleLen = cardNumber.length - 8
  const middleGroups = '*'.repeat(middleLen).match(/.{1,4}/g) ?? []
  return [first, ...middleGroups, last].join(' ')
}

export function formatAccountNumber(accountNumber: string): string {
  if (!accountNumber) return ''
  // Format as XXX-XXXXXXXXXX-XX
  if (accountNumber.length === 18) {
    return `${accountNumber.slice(0, 3)}-${accountNumber.slice(3, 16)}-${accountNumber.slice(16)}`
  }
  return accountNumber
}

// Human label for an account in a picker/dropdown. Anchors on the full account
// number so an option is always identifiable even when `account_name` is blank
// — prevents a Select trigger from falling back to the raw account id.
export function formatAccountOption(account: {
  account_name?: string | null
  account_number: string
  currency_code?: string | null
}): string {
  const number = formatAccountNumber(account.account_number)
  const base = account.account_name ? `${account.account_name} · ${number}` : number
  return account.currency_code ? `${base} (${account.currency_code})` : base
}

type Numeric = string | number | null | undefined

const NO_VALUE = '—'

/** Formats a number or a decimal string of the API, exactly and with thousands separators. */
export function formatNumber(value: Numeric, minDecimals = 0, maxDecimals = 4): string {
  if (value === null || value === undefined || value === '' || Number.isNaN(Number(value))) {
    return NO_VALUE
  }
  return new Intl.NumberFormat('en-US', {
    minimumFractionDigits: minDecimals,
    maximumFractionDigits: maxDecimals,
    signDisplay: 'negative',
  }).format(value as number | Intl.StringNumericLiteral)
}

/** An amount of money: "1,234.50 EUR". */
export function formatCurrency(amount: Numeric, currency = ''): string {
  const number = formatNumber(amount, 2, 2)
  return number === NO_VALUE ? number : `${number} ${currency}`.trim()
}

/** An amount of dinars: "1,234.50 RSD". */
export const formatRsd = (amount: Numeric): string => formatCurrency(amount, 'RSD')

/** A price, which may need more than two decimals: "1.0823". */
export function formatPrice(price: Numeric, currency = ''): string {
  const number = formatNumber(price, 2, 4)
  return number === NO_VALUE ? number : `${number} ${currency}`.trim()
}

/** An exchange rate, always with four decimals: "117.4323". */
export function formatRate(rate: Numeric, currency = ''): string {
  const number = formatNumber(rate, 4, 4)
  return number === NO_VALUE ? number : `${number} ${currency}`.trim()
}

/** The change of a price, with its sign: "+0.25" or "-0.25". */
export function formatChange(change: Numeric): string {
  const number = formatPrice(change)
  return Number(change) > 0 ? `+${number}` : number
}

/** Formats a percentage such as "12.5" as "12.50%". */
export function formatPercent(percent: Numeric): string {
  const number = formatNumber(percent, 2, 2)
  return number === NO_VALUE ? number : `${number}%`
}

/** A change in percent, with its sign: "+0.56%" or "-0.24%". */
export function formatPercentChange(percent: Numeric): string {
  const number = formatPercent(percent)
  return Number(percent) > 0 ? `+${number}` : number
}

/** Formats a fraction such as "0.125" as "12.50%". */
export function formatShare(fraction: Numeric): string {
  return formatPercent(
    fraction === null || fraction === undefined ? fraction : Number(fraction) * 100
  )
}

type DateInput = string | number | null | undefined

function toDate(value: DateInput): Date | null {
  if (value === null || value === undefined || value === '' || value === 0) return null
  const date =
    typeof value === 'number'
      ? new Date(value < 1e12 ? value * 1000 : value)
      : new Date(value.replace(/ UTC$/, 'Z'))
  return Number.isNaN(date.getTime()) ? null : date
}

const DATE: Intl.DateTimeFormatOptions = { day: '2-digit', month: 'short', year: 'numeric' }

/** "24 Dec 2026". Accepts an ISO date or a Unix time in seconds. */
export function formatDate(value: DateInput): string {
  const date = toDate(value)
  if (!date) return NO_VALUE
  // A plain date has no time zone, so it must not move to the day before.
  const timeZone = typeof value === 'string' && value.length === 10 ? 'UTC' : undefined
  return date.toLocaleDateString('en-GB', { ...DATE, timeZone })
}

/** "24 Dec 2026, 14:05". */
export function formatDateTime(value: DateInput): string {
  const date = toDate(value)
  return date
    ? date.toLocaleString('en-GB', { ...DATE, hour: '2-digit', minute: '2-digit' })
    : NO_VALUE
}

/** A number of things: "1 order", "2 orders". */
export function formatCount(count: number, one: string, many = `${one}s`): string {
  return `${formatNumber(count)} ${count === 1 ? one : many}`
}

/** Turns a code of the API into words: "stop_limit" becomes "Stop limit". */
export function formatLabel(code: string | null | undefined): string {
  const words = (code ?? '').replaceAll('_', ' ').toLowerCase().trim()
  return words ? words[0].toUpperCase() + words.slice(1) : NO_VALUE
}
