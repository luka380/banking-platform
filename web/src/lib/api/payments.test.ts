import { apiClient } from '@/lib/api/axios'
import { getPayments } from '@/lib/api/payments'

jest.mock('@/lib/api/axios', () => ({ apiClient: { get: jest.fn() } }))

const mockGet = jest.mocked(apiClient.get)

describe('getPayments', () => {
  it('sends the filters in the form the API uses', async () => {
    mockGet.mockResolvedValueOnce({ data: { payments: [], total: 0 } })
    await getPayments({ status_filter: 'PENDING', date_to: '2026-05-10', amount_min: 5 })
    const { params } = mockGet.mock.calls[0][1] as { params: URLSearchParams }
    expect(Object.fromEntries(params)).toEqual({
      status_filter: 'pending_verification,processing',
      date_to: '2026-05-10',
      amount_min: '5',
    })
  })

  it('groups the API statuses into the three the app shows', async () => {
    const statuses = ['completed', 'failed', 'pending_verification', 'processing']
    mockGet.mockResolvedValueOnce({
      data: { payments: statuses.map((status) => ({ status })), total: 4 },
    })
    const { payments } = await getPayments()
    expect(payments.map((p) => p.status)).toEqual(['COMPLETED', 'FAILED', 'PENDING', 'PENDING'])
  })
})
