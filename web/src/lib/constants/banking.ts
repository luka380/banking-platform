export const SUPPORTED_CURRENCIES = [
  'RSD',
  'EUR',
  'CHF',
  'USD',
  'GBP',
  'JPY',
  'CAD',
  'AUD',
] as const
export const FOREIGN_CURRENCIES = ['EUR', 'CHF', 'USD', 'GBP', 'JPY', 'CAD', 'AUD'] as const

export const LOAN_TYPES = [
  { value: 'CASH', label: 'Cash' },
  { value: 'HOUSING', label: 'Housing' },
  { value: 'AUTO', label: 'Auto' },
  { value: 'REFINANCING', label: 'Refinancing' },
  { value: 'STUDENT', label: 'Student' },
] as const

export const LOAN_PERIODS_BY_TYPE: Record<string, number[]> = {
  CASH: [12, 24, 36, 48, 60, 72, 84],
  AUTO: [12, 24, 36, 48, 60, 72, 84],
  STUDENT: [12, 24, 36, 48, 60, 72, 84],
  REFINANCING: [12, 24, 36, 48, 60, 72, 84],
  HOUSING: [60, 120, 180, 240, 300, 360],
}

export const INTEREST_TYPES = [
  { value: 'FIXED', label: 'Fixed' },
  { value: 'VARIABLE', label: 'Variable' },
] as const

export const EMPLOYMENT_STATUSES = [
  { value: 'EMPLOYED', label: 'Permanent Employment' },
  { value: 'SELF_EMPLOYED', label: 'Temporary Employment' },
  { value: 'UNEMPLOYED', label: 'Unemployed' },
  { value: 'RETIRED', label: 'Retired' },
] as const

export const PAYMENT_CODES = [
  { value: '221', label: '221 - Payment Transactions' },
  { value: '253', label: '253 - Utilities' },
  { value: '289', label: '289 - Other' },
] as const

export const CARD_STATUS_LABELS: Record<string, string> = {
  ACTIVE: 'Active',
  BLOCKED: 'Blocked',
  DEACTIVATED: 'Deactivated',
}
