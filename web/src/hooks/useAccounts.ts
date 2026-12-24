import { useRef } from 'react'
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import {
  getClientAccounts,
  getAccount,
  getClientAccount,
  createAccount,
  createCompany,
  updateAccountName,
  updateAccountLimits,
  getAllAccounts,
  getAccountsByClient,
  getBankAccounts,
  getAccountActivity,
  getBankAccountActivity,
} from '@/lib/api/accounts'
import type {
  AccountFilters,
  Company,
  CreateAccountRequest,
  UpdateAccountNameRequest,
  UpdateAccountLimitsRequest,
  AccountActivityFilters,
} from '@/types/account'

export function useClientAccounts(enabled = true) {
  return useQuery({
    queryKey: ['accounts', 'me'],
    queryFn: () => getClientAccounts(),
    enabled,
  })
}

export function useAccount(id: number) {
  return useQuery({
    queryKey: ['account', id],
    queryFn: () => getAccount(id),
    enabled: id > 0,
  })
}

export function useClientAccount(id: number) {
  return useQuery({
    queryKey: ['account', 'me', id],
    queryFn: () => getClientAccount(id),
    enabled: id > 0,
  })
}

export type NewAccount = CreateAccountRequest & { company?: Company }

/** Opens an account; the company of a business account is saved first. */
export function useCreateAccount() {
  const queryClient = useQueryClient()
  // A company can be saved only once, so a second try with the same company reuses it.
  const savedCompany = useRef<{ key: string; id: number } | null>(null)
  return useMutation({
    mutationFn: async ({ company, ...account }: NewAccount) => {
      if (!company) return createAccount(account)
      const key = JSON.stringify([company, account.owner_id])
      if (savedCompany.current?.key !== key) {
        savedCompany.current = { key, id: await createCompany(company, account.owner_id) }
      }
      return createAccount({ ...account, company_id: savedCompany.current.id })
    },
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['accounts'] })
    },
  })
}

export function useUpdateAccountName(id: number) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (payload: UpdateAccountNameRequest) => updateAccountName(id, payload),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['accounts'] })
      queryClient.invalidateQueries({ queryKey: ['account'] })
    },
  })
}

export function useUpdateAccountLimits(id: number) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (payload: UpdateAccountLimitsRequest) => updateAccountLimits(id, payload),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['accounts'] })
      queryClient.invalidateQueries({ queryKey: ['account'] })
    },
    // The dialog shows the error itself.
    onError: () => {},
  })
}

export function useAllAccounts(filters?: AccountFilters) {
  return useQuery({
    queryKey: ['accounts', 'all', filters],
    queryFn: () => getAllAccounts(filters),
  })
}

export function useBankAccounts(enabled = true) {
  return useQuery({
    queryKey: ['accounts', 'bank'],
    queryFn: () => getBankAccounts(),
    enabled,
  })
}

export function useAccountsByClient(clientId: number) {
  return useQuery({
    queryKey: ['accounts', 'client', clientId],
    queryFn: () => getAccountsByClient(clientId),
    enabled: clientId > 0,
  })
}

export function useSearchAccounts(query: string) {
  return useQuery({
    queryKey: ['accounts', 'search', query],
    queryFn: () => getAllAccounts({ account_number_filter: query, page_size: 10 }),
    enabled: query.length > 0,
  })
}

export function useAccountActivity(id: number, filters: AccountActivityFilters = {}) {
  return useQuery({
    queryKey: ['accountActivity', id, filters],
    queryFn: () => getAccountActivity(id, filters),
    enabled: id > 0,
    meta: { suppressGlobalError: true },
  })
}

export function useBankAccountActivity(id: number, filters: AccountActivityFilters = {}) {
  return useQuery({
    queryKey: ['bankAccountActivity', id, filters],
    queryFn: () => getBankAccountActivity(id, filters),
    enabled: id > 0,
    meta: { suppressGlobalError: true },
  })
}
