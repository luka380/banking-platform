import { apiClient } from '@/lib/api/axios'
import type {
  Payment,
  PaymentListResponse,
  PaymentFilters,
  CreatePaymentRequest,
  PaymentPreview,
  PaymentRecipient,
  CreatePaymentRecipientRequest,
} from '@/types/payment'

// The app shows three states; the API has more, written in lower case.
const API_STATUSES: Record<string, string> = {
  COMPLETED: 'completed',
  FAILED: 'failed,rejected,cancelled',
  PENDING: 'pending_verification,processing',
}

function normalizePayment(raw: Payment): Payment {
  const known = Object.entries(API_STATUSES).find(([, api]) => api.split(',').includes(raw.status))
  return { ...raw, status: known ? known[0] : raw.status }
}

export async function createPayment(payload: CreatePaymentRequest): Promise<Payment> {
  const response = await apiClient.post<Payment>('/me/payments', payload)
  return response.data
}

export async function getPaymentPreview(payload: CreatePaymentRequest): Promise<PaymentPreview> {
  const response = await apiClient.post<PaymentPreview>('/me/payments/preview', {
    from_account_number: payload.from_account_number,
    to_account_number: payload.to_account_number,
    amount: payload.amount,
  })
  return response.data
}

const RESULT_POLL_MS = 1000
const RESULT_POLLS = 20

/**
 * Executes an approved payment. Another bank may need a while to answer: after 20 seconds
 * the payment is returned with the status 'processing'.
 */
export async function executePayment(id: number, challengeId: number): Promise<Payment> {
  const { data } = await apiClient.post<Payment>(`/me/payments/${id}/execute`, {
    challenge_id: challengeId,
  })
  let payment = data
  for (let i = 0; i < RESULT_POLLS && payment.status === 'processing'; i++) {
    await new Promise((resolve) => setTimeout(resolve, RESULT_POLL_MS))
    // The money may already be on its way, so a failed status check is not a failed payment.
    payment = await apiClient
      .get<Payment>(`/me/payments/${id}`)
      .then((response) => response.data)
      .catch(() => payment)
  }
  if (payment.status === 'failed') {
    throw new Error(payment.failure_reason ?? 'The payment failed.')
  }
  return payment
}

export async function getPayments(filters?: PaymentFilters): Promise<PaymentListResponse> {
  const params = new URLSearchParams()
  if (filters?.date_from) params.append('date_from', filters.date_from)
  if (filters?.date_to) params.append('date_to', filters.date_to)
  if (filters?.status_filter) {
    params.append('status_filter', API_STATUSES[filters.status_filter] ?? filters.status_filter)
  }
  if (filters?.amount_min) params.append('amount_min', String(filters.amount_min))
  if (filters?.amount_max) params.append('amount_max', String(filters.amount_max))
  if (filters?.page) params.append('page', String(filters.page))
  if (filters?.page_size) params.append('page_size', String(filters.page_size))
  const response = await apiClient.get<PaymentListResponse>('/me/payments', { params })
  return { ...response.data, payments: (response.data.payments ?? []).map(normalizePayment) }
}

export async function getPaymentRecipients(): Promise<PaymentRecipient[]> {
  const response = await apiClient.get<{ recipients: PaymentRecipient[] }>('/me/payment-recipients')
  return response.data.recipients
}

export async function createPaymentRecipient(
  payload: Pick<CreatePaymentRecipientRequest, 'recipient_name' | 'account_number'>
): Promise<PaymentRecipient> {
  const response = await apiClient.post<PaymentRecipient>('/me/payment-recipients', payload)
  return response.data
}

export async function updatePaymentRecipient(
  id: number,
  payload: Partial<Pick<CreatePaymentRecipientRequest, 'recipient_name' | 'account_number'>>
): Promise<PaymentRecipient> {
  const response = await apiClient.put<PaymentRecipient>(`/me/payment-recipients/${id}`, payload)
  return response.data
}

export async function deletePaymentRecipient(id: number): Promise<void> {
  await apiClient.delete(`/me/payment-recipients/${id}`)
}
