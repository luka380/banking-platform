import { createMockPayment } from '@/__tests__/fixtures/payment-fixtures'
import { formatPaymentAmount, isReceived, paymentStatusLabel } from '@/lib/utils/payment'

const sent = createMockPayment({
  from_account_number: 'mine',
  to_account_number: 'theirs',
  initial_amount: '5000.0000',
  currency_code: 'RSD',
})
const received = createMockPayment({
  from_account_number: 'theirs',
  to_account_number: 'mine',
  initial_amount: '5000.0000',
  currency_code: 'RSD',
})

describe('payments', () => {
  it('marks sent payments with a minus and received ones with a plus', () => {
    expect(formatPaymentAmount(sent, ['mine'])).toBe('-5,000.00 RSD')
    expect(formatPaymentAmount(received, ['mine'])).toBe('+5,000.00 RSD')
  })

  it('shows what a converted payment brought to the own account', () => {
    const converted = { ...received, received_amount: '42.5000', recipient_currency: 'EUR' }
    expect(formatPaymentAmount(converted, ['mine'])).toBe('+42.50 EUR')
  })

  it('counts a payment between two own accounts as sent', () => {
    expect(isReceived(sent, ['mine', 'theirs'])).toBe(false)
  })

  it('has a separate name for every state', () => {
    expect(paymentStatusLabel('pending_verification')).toBe('Waiting for approval')
    expect(paymentStatusLabel('processing')).toBe('Processing')
    expect(paymentStatusLabel('cancelled')).toBe('Cancelled')
    expect(paymentStatusLabel('rejected')).toBe('Rejected')
  })
})
