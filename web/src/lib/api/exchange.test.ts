import { apiClient } from '@/lib/api/axios'
import { getExchangeRates, convertCurrency } from '@/lib/api/exchange'

jest.mock('@/lib/api/axios', () => ({
  apiClient: { get: jest.fn(), post: jest.fn() },
}))

const mockRate = {
  from_currency: 'EUR',
  to_currency: 'RSD',
  buy_rate: '116.5',
  sell_rate: '117.8',
  updated_at: '2026-03-13T08:00:00Z',
}

beforeEach(() => jest.clearAllMocks())

describe('getExchangeRates', () => {
  it('calls /api/exchange/rates and unwraps the rates array', async () => {
    jest.mocked(apiClient.get).mockResolvedValue({ data: { rates: [mockRate] } })

    const result = await getExchangeRates()

    expect(apiClient.get).toHaveBeenCalledWith('/exchange/rates')
    expect(result).toEqual([mockRate])
  })
})

describe('convertCurrency', () => {
  it('lets the bank calculate and passes the amount as text', async () => {
    const answer = {
      from_currency: 'EUR',
      to_currency: 'RSD',
      input_amount: '100.5000',
      converted_amount: '11714.8300',
      commission: '5.0000',
      commission_rate: '0.05',
      effective_rate: '116.5655',
    }
    jest.mocked(apiClient.post).mockResolvedValue({ data: answer })

    const result = await convertCurrency({
      from_currency: 'EUR',
      to_currency: 'RSD',
      amount: '100.50',
    })

    expect(apiClient.post).toHaveBeenCalledWith('/exchange/calculate', {
      fromCurrency: 'EUR',
      toCurrency: 'RSD',
      amount: '100.50',
    })
    expect(result).toEqual(answer)
  })
})
