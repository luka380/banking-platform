import { apiClient } from '@/lib/api/axios'
import { tracked } from '@/lib/unconfirmed'
import { toJsonNumber } from '@/lib/api/amount'
import type {
  Loan,
  LoanListResponse,
  LoanInstallment,
  LoanInstallmentListResponse,
  LoanRequest,
  LoanRequestListResponse,
  LoanFilters,
  LoanRequestFilters,
  CreateLoanRequest,
} from '@/types/loan'

// The API writes loan types, interest types and statuses in lower case; the app
// uses upper case.
const upper = <T extends string | undefined>(value: T) => value?.toUpperCase() as T

function normalizeInstallment(raw: LoanInstallment): LoanInstallment {
  const status = upper(raw.status as string)
  return { ...raw, status: (status === 'UNPAID' ? 'PENDING' : status) as LoanInstallment['status'] }
}

function normalizeLoanRequest(raw: LoanRequest): LoanRequest {
  return {
    ...raw,
    loan_type: upper(raw.loan_type),
    interest_type: upper(raw.interest_type),
    status: upper(raw.status),
  }
}

function normalizeLoan(raw: Loan & { repayment_period?: number }): Loan {
  return {
    ...raw,
    period: raw.period ?? raw.repayment_period,
    interest_rate: raw.interest_rate ?? raw.nominal_interest_rate,
    installment_amount: raw.installment_amount ?? raw.next_installment_amount,
    loan_type: upper(raw.loan_type),
    interest_type: upper(raw.interest_type),
    status: upper(raw.status),
  }
}

export async function getLoans(): Promise<LoanListResponse> {
  const response = await apiClient.get<LoanListResponse>('/me/loans')
  return { ...response.data, loans: response.data.loans.map(normalizeLoan) }
}

export async function getLoan(id: number): Promise<Loan> {
  const response = await apiClient.get<Loan>(`/me/loans/${id}`)
  return normalizeLoan(response.data)
}

export async function createLoanRequest(payload: CreateLoanRequest): Promise<LoanRequest> {
  const response = await tracked('loanRequest', (config) =>
    apiClient.post<LoanRequest>(
      '/me/loan-requests',
      {
        ...payload,
        amount: toJsonNumber(payload.amount),
        monthly_salary: payload.monthly_salary && toJsonNumber(payload.monthly_salary),
      },
      config
    )
  )
  return response.data
}

export async function getLoanRequests(
  filters?: LoanRequestFilters
): Promise<LoanRequestListResponse> {
  const params = new URLSearchParams()
  if (filters?.loan_type) params.append('loan_type_filter', filters.loan_type.toLowerCase())
  if (filters?.account_number) params.append('account_number_filter', filters.account_number)
  if (filters?.status) params.append('status_filter', filters.status.toLowerCase())
  if (filters?.page) params.append('page', String(filters.page))
  if (filters?.page_size) params.append('page_size', String(filters.page_size))
  const response = await apiClient.get<LoanRequestListResponse>('/loan-requests', { params })
  return {
    ...response.data,
    requests: (response.data.requests ?? []).map(normalizeLoanRequest),
  }
}

export async function approveLoanRequest(id: number): Promise<void> {
  await apiClient.post(`/loan-requests/${id}/approve`)
}

export async function rejectLoanRequest(id: number): Promise<void> {
  await apiClient.post(`/loan-requests/${id}/reject`)
}

export async function getLoanInstallments(loanId: number): Promise<LoanInstallment[]> {
  const response = await apiClient.get<LoanInstallmentListResponse>(
    `/me/loans/${loanId}/installments`
  )
  return (response.data.installments ?? []).map(normalizeInstallment)
}

export async function getAllLoans(filters?: LoanFilters): Promise<LoanListResponse> {
  const params = new URLSearchParams()
  if (filters?.loan_type) params.append('loan_type_filter', filters.loan_type.toLowerCase())
  if (filters?.account_number) params.append('account_number_filter', filters.account_number)
  if (filters?.status) params.append('status_filter', filters.status.toLowerCase())
  if (filters?.page) params.append('page', String(filters.page))
  if (filters?.page_size) params.append('page_size', String(filters.page_size))
  const response = await apiClient.get<LoanListResponse>('/loans', { params })
  return { ...response.data, loans: response.data.loans.map(normalizeLoan) }
}
