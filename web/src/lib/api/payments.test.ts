import { apiClient } from '@/lib/api/axios'
import { executePayment, getPayments } from '@/lib/api/payments'

jest.mock('@/lib/api/axios', () => ({ apiClient: { get: jest.fn(), post: jest.fn() } }))

const mockGet = jest.mocked(apiClient.get)

describe('getPayments', () => {
  it('sends the filters in the form the API uses', async () => {
    mockGet.mockResolvedValueOnce({ data: { payments: [], total: 0 } })
    await getPayments({
      status_filter: 'pending_verification,processing',
      date_to: '2026-05-10',
      amount_min: '5',
    })
    const { params } = mockGet.mock.calls[0][1] as { params: URLSearchParams }
    expect(Object.fromEntries(params)).toEqual({
      status_filter: 'pending_verification,processing',
      date_to: '2026-05-10',
      amount_min: '5',
    })
  })
})

describe('executePayment', () => {
  const processing = { id: 5, status: 'processing' }

  beforeEach(() => {
    jest.useFakeTimers()
    mockGet.mockReset()
    jest.mocked(apiClient.post).mockResolvedValue({ data: processing })
  })
  afterEach(() => jest.useRealTimers())

  const run = async (ms: number) => {
    const outcome = executePayment(5, 9).catch((error: Error) => error)
    await jest.advanceTimersByTimeAsync(ms)
    return outcome
  }

  it('returns a finished payment at once', async () => {
    jest.mocked(apiClient.post).mockResolvedValue({ data: { id: 5, status: 'completed' } })
    expect(await run(0)).toEqual({ id: 5, status: 'completed' })
    expect(apiClient.post).toHaveBeenCalledWith(
      '/me/payments/5/execute',
      { challenge_id: 9 },
      { timeout: 60_000 }
    )
    expect(mockGet).not.toHaveBeenCalled()
  })

  it('waits for the answer of another bank', async () => {
    mockGet
      .mockResolvedValueOnce({ data: processing })
      .mockResolvedValueOnce({ data: { id: 5, status: 'completed' } })
    expect(await run(2000)).toEqual({ id: 5, status: 'completed' })
    expect(mockGet).toHaveBeenCalledWith('/me/payments/5', { timeout: 10_000 })
  })

  it('reports why another bank refused', async () => {
    mockGet.mockResolvedValue({ data: { id: 5, status: 'failed', failure_reason: 'refused' } })
    expect(await run(1000)).toEqual(new Error('refused'))
  })

  it('never calls an unanswered payment failed', async () => {
    mockGet.mockRejectedValue(new Error('offline'))
    expect(await run(20000)).toEqual(processing)
  })
})
