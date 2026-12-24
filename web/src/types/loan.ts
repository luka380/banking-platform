export type LoanType = 'CASH' | 'HOUSING' | 'AUTO' | 'REFINANCING' | 'STUDENT'
// APPROVED: the money is still on its way to the client.
export type LoanStatus = 'APPROVED' | 'DISBURSEMENT_FAILED' | 'ACTIVE' | 'PAID_OFF' | 'DELINQUENT'
export type LoanRequestStatus = 'PENDING' | 'APPROVED' | 'REJECTED'
export type InstallmentStatus = 'PAID' | 'PENDING' | 'OVERDUE'
export type InterestType = 'FIXED' | 'VARIABLE'

export interface LoanInstallment {
  id: number
  loan_id: number
  expected_date: string
  actual_date: string | null
  amount: string
  interest_rate?: string
  currency_code?: string
  status: InstallmentStatus
}

export interface LoanInstallmentListResponse {
  installments: LoanInstallment[]
}

export interface Loan {
  id: number
  loan_number: string
  loan_type: LoanType
  account_number: string
  amount: string
  interest_rate?: string
  nominal_interest_rate?: string
  effective_interest_rate?: string
  interest_type?: InterestType
  period?: number
  installment_amount?: string
  contract_date?: string
  maturity_date?: string
  next_installment_amount?: string
  next_installment_date?: string
  remaining_debt?: string
  currency_code?: string
  status: LoanStatus
  created_at: string
  installments?: LoanInstallment[]
}

export interface LoanListResponse {
  loans: Loan[]
  total: number
}

export interface LoanRequest {
  id: number
  client_id?: number
  loan_type: LoanType
  interest_type?: InterestType
  account_number: string
  amount: string
  interest_rate: string
  currency_code?: string
  purpose?: string
  monthly_salary?: string
  employment_status?: string
  employment_period?: number
  repayment_period: number
  phone?: string
  status: LoanRequestStatus
  created_at: string
}

export interface LoanRequestListResponse {
  requests: LoanRequest[]
  total: number
}

export interface LoanFilters {
  loan_type?: LoanType
  account_number?: string
  status?: LoanStatus
  page?: number
  page_size?: number
}

export interface LoanRequestFilters {
  loan_type?: LoanType
  account_number?: string
  status?: string
  page?: number
  page_size?: number
}

export interface CreateLoanRequest {
  client_id: number
  loan_type: LoanType
  interest_type?: InterestType
  account_number: string
  amount: string
  currency_code?: string
  purpose?: string
  monthly_salary?: string
  employment_status?: string
  employment_period?: number
  repayment_period: number
  phone?: string
}
