import { apiClient } from '@/lib/api/axios'
import { tracked } from '@/lib/unconfirmed'
import type {
  Card,
  CreateCardPayload,
  CreateVirtualCardPayload,
  VirtualCardResponse,
  SetCardPinResponse,
  VerifyCardPinResponse,
} from '@/types/card'
import type {
  CreateAuthorizedPersonRequest,
  CreateAuthorizedPersonPayload,
  AuthorizedPerson,
} from '@/types/authorized-person'
import type { CardRequest, CardRequestListResponse, CardRequestFilters } from '@/types/cardRequest'

type RawCard = Omit<Card, 'brand' | 'limit'> & { card_brand: string; card_limit: string }

/** The server writes codes in lower case and has other names for two fields. */
function toCard({ card_brand, card_limit, ...card }: RawCard): Card {
  return {
    ...card,
    brand: card_brand.toUpperCase() as Card['brand'],
    limit: card_limit,
    status: card.status.toUpperCase() as Card['status'],
  }
}

export async function getCards(): Promise<Card[]> {
  const response = await apiClient.get<{ cards: RawCard[] }>('/me/cards')
  return (response.data.cards ?? []).map(toCard)
}

export async function getMyCard(id: number): Promise<Card> {
  const response = await apiClient.get<RawCard>(`/me/cards/${id}`)
  return toCard(response.data)
}

export async function getAccountCards(accountId: number): Promise<Card[]> {
  const response = await apiClient.get<{ cards: RawCard[] }>(`/accounts/${accountId}/cards`)
  return (response.data.cards ?? []).map(toCard)
}

export async function requestCard(
  account_number: string,
  card_brand?: string,
  card_name?: string
): Promise<CardRequest> {
  const response = await tracked('cardRequest', (config) =>
    apiClient.post<CardRequest>(
      '/me/cards/requests',
      {
        account_number,
        ...(card_brand ? { card_brand } : {}),
        ...(card_name ? { card_name } : {}),
      },
      config
    )
  )
  return response.data
}

export async function temporaryBlockCard(
  cardId: number,
  durationHours: number = 12,
  reason?: string
): Promise<void> {
  await apiClient.post(`/me/cards/${cardId}/temporary-block`, {
    duration_hours: durationHours,
    ...(reason ? { reason } : {}),
  })
}

export async function blockCard(cardId: number): Promise<void> {
  await apiClient.post(`/cards/${cardId}/block`)
}

export async function unblockCard(cardId: number): Promise<void> {
  await apiClient.post(`/cards/${cardId}/unblock`)
}

export async function deactivateCard(cardId: number): Promise<void> {
  await apiClient.post(`/cards/${cardId}/deactivate`)
}

export async function requestCardForAuthorizedPerson(
  authorized_person: CreateAuthorizedPersonRequest & { account_id: number }
): Promise<{ id: number }> {
  const response = await apiClient.post<{ id: number }>(
    '/cards/authorized-persons',
    authorized_person
  )
  return response.data
}

export async function getCardRequests(
  filters?: CardRequestFilters
): Promise<CardRequestListResponse> {
  const response = await apiClient.get<CardRequestListResponse>('/cards/requests', {
    params: filters,
  })
  return response.data
}

export async function approveCardRequest(id: number): Promise<void> {
  await apiClient.post(`/cards/requests/${id}/approve`)
}

export async function rejectCardRequest(id: number, reason: string): Promise<void> {
  await apiClient.post(`/cards/requests/${id}/reject`, { reason })
}

export async function createAuthorizedPerson(
  payload: CreateAuthorizedPersonPayload
): Promise<AuthorizedPerson & { id: number }> {
  const response = await apiClient.post<AuthorizedPerson & { id: number }>(
    '/cards/authorized-persons',
    payload
  )
  return response.data
}

export async function createCard(payload: CreateCardPayload): Promise<Card> {
  const response = await tracked('card', (config) =>
    apiClient.post<RawCard>('/cards', payload, config)
  )
  return toCard(response.data)
}

export async function createVirtualCard(
  payload: CreateVirtualCardPayload
): Promise<VirtualCardResponse> {
  const response = await tracked('virtualCard', (config) =>
    apiClient.post<VirtualCardResponse>('/me/cards/virtual', payload, config)
  )
  return response.data
}

/** The full number. All other answers show it masked. */
export async function getCardNumber(cardId: number): Promise<string> {
  const response = await apiClient.get<{ card_number: string }>(`/me/cards/${cardId}/number`)
  return response.data.card_number
}

export async function setCardPin(
  cardId: number,
  pin: string,
  currentPin?: string
): Promise<SetCardPinResponse> {
  const response = await apiClient.post<SetCardPinResponse>(`/me/cards/${cardId}/pin`, {
    pin,
    ...(currentPin ? { current_pin: currentPin } : {}),
  })
  return response.data
}

export async function verifyCardPin(cardId: number, pin: string): Promise<VerifyCardPinResponse> {
  const response = await apiClient.post<VerifyCardPinResponse>(`/me/cards/${cardId}/verify-pin`, {
    pin,
  })
  return response.data
}
