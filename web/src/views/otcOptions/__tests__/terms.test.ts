import { areTermsValid, toTerms } from '@/views/otcOptions/lib/terms'
import { formatActor } from '@/views/otcOptions/lib/actor'

const terms = {
  quantity: '10',
  strike_price: '100.50',
  premium: '5',
  settlement_date: '2027-01-15',
}

describe('OTC terms', () => {
  it('fills the form with the terms on the table, without needless zeros', () => {
    expect(
      toTerms({
        quantity: 10,
        strike_price: '100.5000',
        premium: null,
        settlement_date: '2027-01-15T00:00:00Z',
      })
    ).toEqual({
      quantity: '10',
      strike_price: '100.5',
      premium: '',
      settlement_date: '2027-01-15',
    })
  })

  it('accepts only positive numbers and a date', () => {
    expect(areTermsValid(terms)).toBe(true)
    expect(areTermsValid({ ...terms, premium: '-5' })).toBe(false)
    expect(areTermsValid({ ...terms, strike_price: 'abc' })).toBe(false)
    expect(areTermsValid({ ...terms, quantity: '0' })).toBe(false)
    expect(areTermsValid({ ...terms, settlement_date: '' })).toBe(false)
  })
})

describe('formatActor', () => {
  it('names the parties in words', () => {
    expect(formatActor('client', 42)).toBe('Client 42')
    expect(formatActor('bank', null)).toBe('The bank')
    expect(formatActor('buyer', null)).toBe('Buyer')
    expect(formatActor('client', 42, null, true)).toBe('You')
    expect(formatActor(undefined, undefined)).toBe('—')
  })
})
