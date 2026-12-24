import {
  amountError,
  amountFilter,
  createInternalTransferSchema,
  createLoanRequestSchema,
  createPaymentSchema,
  createTransferSchema,
} from '@/lib/utils/validation'

const accounts = { from_account_number: '1', to_account_number: '2' }

function messages(result: { success: boolean; error?: { issues: { message: string }[] } }) {
  return result.error?.issues.map((issue) => issue.message) ?? []
}

describe('amounts in forms', () => {
  it.each([
    ['payment', createPaymentSchema, { recipient_name: 'Ana', payment_code: '289' }],
    ['transfer', createTransferSchema, {}],
    ['internal transfer', createInternalTransferSchema, {}],
  ])('a %s accepts decimals and keeps them as text', (_name, schema, rest) => {
    const result = schema.safeParse({ ...accounts, ...rest, amount: '100.50' })
    expect(result.data?.amount).toBe('100.50')
  })

  it.each([
    ['', 'Enter an amount'],
    ['abc', 'Enter a number with at most two decimals, such as 1000.50'],
    ['10,55', 'Enter a number with at most two decimals, such as 1000.50'],
    ['1.234', 'Enter a number with at most two decimals, such as 1000.50'],
    ['-5', 'Enter a number with at most two decimals, such as 1000.50'],
    ['0', 'Amount must be greater than 0'],
    ['0.00', 'Amount must be greater than 0'],
  ])('explains what is wrong with "%s"', (value, message) => {
    expect(amountError(value)).toBe(message)
  })

  it('ignores an unfinished number in a filter', () => {
    expect(amountFilter('10.')).toBeUndefined()
    expect(amountFilter('10.5')).toBe('10.5')
    expect(amountFilter(undefined)).toBeUndefined()
  })
})

describe('empty forms', () => {
  it.each([
    ['payment', createPaymentSchema],
    ['transfer', createTransferSchema],
    ['internal transfer', createInternalTransferSchema],
    ['loan request', createLoanRequestSchema],
  ])('an empty %s form has a readable message for every field', (_name, schema) => {
    const texts = messages(schema.safeParse({}))
    expect(texts.length).toBeGreaterThan(2)
    expect(texts.join()).not.toMatch(/invalid input|expected|undefined|NaN/i)
  })
})
