import { apiClient } from '@/lib/api/axios'
import { createAccount, updateAccountLimits, updateAccountName } from '@/lib/api/accounts'

jest.mock('@/lib/api/axios', () => ({ apiClient: { put: jest.fn(), post: jest.fn() } }))

beforeEach(() => {
  jest.clearAllMocks()
  jest.mocked(apiClient.put).mockResolvedValue({ data: {} })
  jest.mocked(apiClient.post).mockResolvedValue({ data: {} })
})

describe('own accounts', () => {
  it('renames an account through the route for clients', async () => {
    await updateAccountName(3, { new_name: 'Holiday' })
    expect(apiClient.put).toHaveBeenCalledWith('/me/accounts/3/name', { new_name: 'Holiday' })
  })

  it('changes the limits through the route for clients', async () => {
    const payload = {
      daily_limit: '100.50',
      monthly_limit: '2000',
      verification_code: '123456',
      challenge_id: 9,
    }
    await updateAccountLimits(3, payload)
    expect(apiClient.put).toHaveBeenCalledWith('/me/accounts/3/limits', {
      ...payload,
      daily_limit: 100.5,
      monthly_limit: 2000,
    })
  })
})

describe('createAccount', () => {
  const account = {
    owner_id: 1,
    account_kind: 'current' as const,
    account_type: 'standard',
    currency_code: 'RSD',
  }

  it('sends an initial balance with decimals as a JSON number', async () => {
    await createAccount({ ...account, initial_balance: '1000.50' })
    expect(apiClient.post).toHaveBeenCalledWith(
      '/accounts',
      {
        ...account,
        initial_balance: 1000.5,
      },
      {
        headers: { 'Idempotency-Key': expect.any(String) },
      }
    )
  })

  it('leaves an empty initial balance out', async () => {
    await createAccount(account)
    expect(apiClient.post).toHaveBeenCalledWith('/accounts', account, {
      headers: { 'Idempotency-Key': expect.any(String) },
    })
  })
})
