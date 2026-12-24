import { approximateTotal, type TradedSecurity } from './trading'

const stock: TradedSecurity = {
  ticker: 'BAC',
  name: 'Bank of America Corp.',
  price: '41.8000',
  currency: 'USD',
  contractSize: 1,
}
const order = { orderType: 'market' as const, quantity: '3', limitValue: '', stopValue: '' }

describe('approximateTotal', () => {
  it('uses the current price for a market order', () => {
    expect(approximateTotal(stock, order)).toBe('125.4')
  })

  it('uses the limit or the stop price of the other orders', () => {
    const prices = { limitValue: '20.10', stopValue: '19.05' }
    expect(approximateTotal(stock, { ...order, ...prices, orderType: 'limit' })).toBe('60.3')
    expect(approximateTotal(stock, { ...order, ...prices, orderType: 'stop' })).toBe('57.15')
    expect(approximateTotal(stock, { ...order, ...prices, orderType: 'stop_limit' })).toBe('60.3')
  })

  it('counts the units of every contract', () => {
    expect(approximateTotal({ ...stock, price: '5.37', contractSize: 100 }, order)).toBe('1611')
  })

  it.each(['', '1.5', '-1', 'abc'])('has no total for the quantity "%s"', (quantity) => {
    expect(approximateTotal(stock, { ...order, quantity })).toBeNull()
  })

  it('has no total without a limit price', () => {
    expect(approximateTotal(stock, { ...order, orderType: 'limit' })).toBeNull()
  })
})
