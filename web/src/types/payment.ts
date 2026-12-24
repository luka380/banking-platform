export type PaymentStatus = string

export interface Payment {
  id: number
  from_account_number: string
  to_account_number: string
  initial_amount: string
  final_amount: string
  commission: string
  currency_code?: string
  /** Differs from `currency_code` when the bank converted the payment. */
  recipient_currency?: string
  received_amount?: string
  exchange_rate?: string
  recipient_name: string
  payment_code: string
  reference_number?: string
  payment_purpose?: string
  status: PaymentStatus
  /** Why it failed or was cancelled. */
  failure_reason?: string
  timestamp: string
}

export interface PaymentListResponse {
  payments: Payment[]
  total: number
}

export interface PaymentFilters {
  date_from?: string
  date_to?: string
  status_filter?: string
  amount_min?: string
  amount_max?: string
  page?: number
  page_size?: number
}

export interface CreatePaymentRequest {
  from_account_number: string
  to_account_number: string
  recipient_name: string
  amount: string
  payment_code: string
  reference_number?: string
  payment_purpose?: string
}

export interface PaymentPreview {
  currency: string
  total_fee: string
  total_debit: string
  // Missing for an account at another bank, which does not say what its client gets.
  recipient_currency?: string
  amount_received?: string
  exchange_rate?: string
}

export interface CreateInternalTransferRequest {
  from_account_number: string
  to_account_number: string
  amount: string
  payment_purpose?: string
}

export interface PaymentRecipient {
  id: number
  client_id: number
  recipient_name: string
  account_number: string
  created_at: string
}

export interface CreatePaymentRecipientRequest {
  client_id: number
  recipient_name: string
  account_number: string
}
