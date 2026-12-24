import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { PaymentHistoryTable } from '@/views/payments/components/PaymentHistoryTable'
import { createMockPayment } from '@/__tests__/fixtures/payment-fixtures'

jest.mock('@/lib/utils/receipt-pdf', () => ({
  generateReceiptPdf: jest.fn(),
}))

describe('PaymentHistoryTable', () => {
  it('renders payment rows', () => {
    const payments = [
      createMockPayment({ id: 1, recipient_name: 'Elektro Beograd', initial_amount: '5000' }),
      createMockPayment({ id: 2, recipient_name: 'Vodovod', initial_amount: '1200' }),
    ]
    render(<PaymentHistoryTable payments={payments} ownAccountNumbers={['mine']} />)

    expect(screen.getByText('Elektro Beograd')).toBeInTheDocument()
    expect(screen.getByText('Vodovod')).toBeInTheDocument()
  })

  it('renders table headers', () => {
    render(<PaymentHistoryTable payments={[]} ownAccountNumbers={['mine']} />)

    expect(screen.getByText('Date')).toBeInTheDocument()
    expect(screen.getByText('From Account')).toBeInTheDocument()
    expect(screen.getByText('Recipient')).toBeInTheDocument()
    expect(screen.getByText('Amount')).toBeInTheDocument()
    expect(screen.getByText('Status')).toBeInTheDocument()
  })

  it('shows empty state when no payments', () => {
    render(<PaymentHistoryTable payments={[]} ownAccountNumbers={['mine']} />)
    expect(screen.getByText(/no payments/i)).toBeInTheDocument()
  })

  it('renders status badge for each payment', () => {
    const payments = [
      createMockPayment({ id: 1, status: 'completed' }),
      createMockPayment({ id: 2, status: 'cancelled' }),
    ]
    render(<PaymentHistoryTable payments={payments} ownAccountNumbers={['mine']} />)

    expect(screen.getByText('Completed')).toBeInTheDocument()
    expect(screen.getByText('Cancelled')).toBeInTheDocument()
  })

  it('renders formatted amount for each payment', () => {
    const payments = [createMockPayment({ id: 1, initial_amount: '5000' })]
    render(<PaymentHistoryTable payments={payments} ownAccountNumbers={['mine']} />)

    expect(screen.getByText('-5,000.00 RSD')).toBeInTheDocument()
  })

  it('shows a received payment with a plus sign', () => {
    const payment = createMockPayment({ to_account_number: 'mine', initial_amount: '5000' })
    render(<PaymentHistoryTable payments={[payment]} ownAccountNumbers={['mine']} />)
    expect(screen.getByText('+5,000.00 RSD')).toBeInTheDocument()
  })

  it('clicking PDF button does not open the transaction detail dialog', async () => {
    const user = userEvent.setup()
    const payment = createMockPayment()
    render(<PaymentHistoryTable payments={[payment]} ownAccountNumbers={['mine']} />)

    const pdfButton = screen.getByText('PDF')
    await user.click(pdfButton)

    // The detail dialog should NOT be open
    expect(screen.queryByText('Transaction Details')).not.toBeInTheDocument()
  })
})
