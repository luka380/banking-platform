import { apiClient } from '@/lib/api/axios'
import { getPermissions } from '@/lib/api/permissions'

jest.mock('@/lib/api/axios', () => ({
  apiClient: { get: jest.fn() },
}))

const mockGet = jest.mocked(apiClient.get)

beforeEach(() => jest.clearAllMocks())

describe('permissions API', () => {
  it('GET /api/permissions returns permissions list', async () => {
    const mockData = {
      permissions: [
        { id: 1, code: 'clients.read', description: 'View clients', category: 'clients' },
      ],
    }
    mockGet.mockResolvedValue({ data: mockData })

    const result = await getPermissions()

    expect(mockGet).toHaveBeenCalledWith('/permissions')
    expect(result).toEqual(mockData)
  })

  it('GET /api/permissions coerces null permissions to empty array', async () => {
    mockGet.mockResolvedValue({ data: { permissions: null } })

    const result = await getPermissions()

    expect(result).toEqual({ permissions: [] })
  })
})
