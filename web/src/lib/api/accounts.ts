import { apiClient } from '@/lib/api/axios'
import { tracked } from '@/lib/unconfirmed'
import { toJsonNumber } from '@/lib/api/amount'
import type {
  Account,
  AccountListResponse,
  AccountFilters,
  Company,
  CreateAccountRequest,
  UpdateAccountNameRequest,
  UpdateAccountLimitsRequest,
  AccountActivityResponse,
  AccountActivityFilters,
} from '@/types/account'

export async function getClientAccounts(): Promise<AccountListResponse> {
  const response = await apiClient.get<AccountListResponse>('/me/accounts')
  return response.data
}

export async function getAccount(id: number): Promise<Account> {
  const response = await apiClient.get<Account>(`/accounts/${id}`)
  return response.data
}

export async function getClientAccount(id: number): Promise<Account> {
  const response = await apiClient.get<Account>(`/me/accounts/${id}`)
  return response.data
}

interface SavedCompany {
  id: number
  owner_id: number
  tax_number: string
}

/** Finds a company that the bank knows already; null when it is new. */
export async function findCompany(registrationNumber: string): Promise<SavedCompany | null> {
  const response = await apiClient.get<SavedCompany>('/companies', {
    params: { registration_number: registrationNumber },
    validateStatus: (status) => status === 200 || status === 404,
  })
  return response.status === 404 ? null : response.data
}

/** Saves the company that will own a business account and returns its id. */
export async function createCompany(
  { name, ...details }: Company,
  ownerId: number
): Promise<number> {
  const response = await apiClient.post<{ id: number }>('/companies', {
    ...details,
    company_name: name,
    owner_id: ownerId,
  })
  return response.data.id
}

export async function createAccount(payload: CreateAccountRequest): Promise<Account> {
  const response = await tracked('account', (config) =>
    apiClient.post<Account>(
      '/accounts',
      {
        ...payload,
        initial_balance: payload.initial_balance && toJsonNumber(payload.initial_balance),
      },
      config
    )
  )
  return response.data
}

export async function updateAccountName(
  id: number,
  payload: UpdateAccountNameRequest
): Promise<Account> {
  const response = await apiClient.put<Account>(`/me/accounts/${id}/name`, payload)
  return response.data
}

export async function updateAccountLimits(
  id: number,
  payload: UpdateAccountLimitsRequest
): Promise<Account> {
  const response = await apiClient.put<Account>(`/me/accounts/${id}/limits`, {
    ...payload,
    daily_limit: toJsonNumber(payload.daily_limit),
    monthly_limit: toJsonNumber(payload.monthly_limit),
  })
  return response.data
}

export async function getAllAccounts(filters?: AccountFilters): Promise<AccountListResponse> {
  const params = new URLSearchParams()
  if (filters?.name_filter) params.append('name_filter', filters.name_filter)
  if (filters?.account_number_filter)
    params.append('account_number_filter', filters.account_number_filter)
  if (filters?.type_filter) params.append('type_filter', filters.type_filter)
  if (filters?.page) params.append('page', String(filters.page))
  if (filters?.page_size) params.append('page_size', String(filters.page_size))
  const response = await apiClient.get<AccountListResponse>('/accounts', { params })
  return response.data
}

export async function getAccountsByClient(clientId: number): Promise<AccountListResponse> {
  const response = await apiClient.get<AccountListResponse>(`/clients/${clientId}/accounts`)
  return response.data
}

export async function getBankAccounts(): Promise<AccountListResponse> {
  const response = await apiClient.get<{ accounts: Account[] }>('/bank-accounts')
  return { accounts: response.data.accounts, total: response.data.accounts.length }
}

export async function getAccountActivity(
  id: number,
  filters: AccountActivityFilters = {}
): Promise<AccountActivityResponse> {
  const { data } = await apiClient.get<AccountActivityResponse>(`/me/accounts/${id}/activity`, {
    params: filters,
  })
  return { ...data, entries: data.entries ?? [] }
}

export async function getBankAccountActivity(
  id: number,
  filters: AccountActivityFilters = {}
): Promise<AccountActivityResponse> {
  const { data } = await apiClient.get<AccountActivityResponse>(`/bank-accounts/${id}/activity`, {
    params: filters,
  })
  return { ...data, entries: data.entries ?? [] }
}
