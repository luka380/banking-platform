import { formatCurrency } from '@/lib/utils/format'
import type { Payment } from '@/types/payment'

export const PAYMENT_STATUSES = [
  { value: 'pending_verification', label: 'Waiting for approval' },
  { value: 'processing', label: 'Processing' },
  { value: 'completed', label: 'Completed' },
  { value: 'failed', label: 'Failed' },
  { value: 'rejected', label: 'Rejected' },
  { value: 'cancelled', label: 'Cancelled' },
] as const

export function paymentStatusLabel(status: string): string {
  return PAYMENT_STATUSES.find((s) => s.value === status)?.label ?? status
}

/** A payment between two of the own accounts counts as sent. */
export function isReceived(payment: Payment, ownAccountNumbers: string[]): boolean {
  return (
    !ownAccountNumbers.includes(payment.from_account_number) &&
    ownAccountNumbers.includes(payment.to_account_number)
  )
}

/** "+42.50 EUR" for money that came in and "-5,000.00 RSD" for money that went out. */
export function formatPaymentAmount(payment: Payment, ownAccountNumbers: string[]): string {
  const paid = formatCurrency(payment.initial_amount, payment.currency_code ?? 'RSD')
  if (!isReceived(payment, ownAccountNumbers)) return `-${paid}`
  return `+${
    payment.received_amount
      ? formatCurrency(payment.received_amount, payment.recipient_currency ?? 'RSD')
      : paid
  }`
}
