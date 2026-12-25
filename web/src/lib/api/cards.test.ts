import { apiClient } from '@/lib/api/axios'
import { createAuthorizedPerson, createCard, getAccountCards, getCards } from '@/lib/api/cards'
import type { CreateAuthorizedPersonPayload, AuthorizedPerson } from '@/types/authorized-person'
import type { CreateCardPayload, Card } from '@/types/card'

jest.mock('@/lib/api/axios', () => ({
  apiClient: { get: jest.fn(), post: jest.fn() },
}))

const mockAuthorizedPerson: AuthorizedPerson & { id: number } = {
  id: 1,
  first_name: 'Ana',
  last_name: 'Anić',
  date_of_birth: 892857600000,
  gender: 'F',
  email: 'ana@example.com',
  phone: '+381 60 123 4567',
  address: '123 Main St',
}

const mockCard: Card = {
  id: 1,
  card_number: '4111111111111111',
  card_type: 'DEBIT',
  card_name: 'My Card',
  brand: 'VISA',
  created_at: '2026-04-06T10:00:00Z',
  expires_at: '2028-04-06T10:00:00Z',
  account_number: '265-0000000010-00',
  limit: '5000',
  status: 'ACTIVE',
  owner_name: 'Ana Anić',
}

// The same card as the server writes it.
const { brand, limit, status, ...common } = mockCard
const rawCard = {
  ...common,
  card_brand: brand.toLowerCase(),
  card_limit: limit,
  status: status.toLowerCase(),
}

beforeEach(() => jest.clearAllMocks())

describe('lists of cards', () => {
  it.each([
    ['own cards', () => getCards(), '/me/cards'],
    ['cards of an account', () => getAccountCards(7), '/accounts/7/cards'],
  ])('reads the brand, limit and status of the %s', async (_name, load, url) => {
    jest.mocked(apiClient.get).mockResolvedValue({ data: { cards: [rawCard] } })
    expect(await load()).toEqual([mockCard])
    expect(apiClient.get).toHaveBeenCalledWith(url)
  })
})

describe('createAuthorizedPerson', () => {
  it('posts payload to /api/cards/authorized-persons and returns response data', async () => {
    const payload: CreateAuthorizedPersonPayload = {
      first_name: 'Ana',
      last_name: 'Anić',
      account_id: 10,
    }

    jest.mocked(apiClient.post).mockResolvedValue({ data: mockAuthorizedPerson })

    const result = await createAuthorizedPerson(payload)

    expect(apiClient.post).toHaveBeenCalledWith('/cards/authorized-persons', payload)
    expect(result).toEqual(mockAuthorizedPerson)
  })
})

describe('createCard', () => {
  it('posts payload to /api/cards and returns response data', async () => {
    const payload: CreateCardPayload = {
      account_number: '265-0000000010-00',
      owner_id: 42,
      owner_type: 'AUTHORIZED_PERSON',
      card_brand: 'VISA',
    }

    jest.mocked(apiClient.post).mockResolvedValue({ data: rawCard })

    const result = await createCard(payload)

    expect(apiClient.post).toHaveBeenCalledWith('/cards', payload, {
      headers: { 'Idempotency-Key': expect.any(String) },
    })
    expect(result).toEqual(mockCard)
  })
})
