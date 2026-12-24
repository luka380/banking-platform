import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderWithProviders } from '@/__tests__/utils/test-utils'
import { PaymentConfirmation } from '@/views/payments/components/PaymentConfirmation'

const defaultFormData = {
  from_account_number: '111000100000000011',
  to_account_number: '111000100000000099',
  recipient_name: 'Elektro Beograd',
  amount: '5000',
  payment_code: '221',
  reference_number: '97 1234567890',
  payment_purpose: 'Račun za struju',
}

describe('PaymentConfirmation', () => {
  const onConfirm = jest.fn()
  const onBack = jest.fn()

  beforeEach(() => jest.clearAllMocks())

  it('renders payment details for review', () => {
    renderWithProviders(
      <PaymentConfirmation
        formData={defaultFormData}
        currency="RSD"
        onConfirm={onConfirm}
        onBack={onBack}
        submitting={false}
        error={null}
      />
    )
    expect(screen.getByText('Elektro Beograd')).toBeInTheDocument()
    expect(screen.getByText('111-0001000000000-11')).toBeInTheDocument()
    expect(screen.getByText('111-0001000000000-99')).toBeInTheDocument()
  })

  it('renders Confirm and Back buttons', () => {
    renderWithProviders(
      <PaymentConfirmation
        formData={defaultFormData}
        currency="RSD"
        onConfirm={onConfirm}
        onBack={onBack}
        submitting={false}
        error={null}
      />
    )
    expect(screen.getByRole('button', { name: /confirm/i })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /back/i })).toBeInTheDocument()
  })

  it('calls onConfirm when Confirm clicked', async () => {
    const user = userEvent.setup()
    renderWithProviders(
      <PaymentConfirmation
        formData={defaultFormData}
        currency="RSD"
        onConfirm={onConfirm}
        onBack={onBack}
        submitting={false}
        error={null}
      />
    )
    await user.click(screen.getByRole('button', { name: /confirm/i }))
    expect(onConfirm).toHaveBeenCalled()
  })

  it('calls onBack when Back clicked', async () => {
    const user = userEvent.setup()
    renderWithProviders(
      <PaymentConfirmation
        formData={defaultFormData}
        currency="RSD"
        onConfirm={onConfirm}
        onBack={onBack}
        submitting={false}
        error={null}
      />
    )
    await user.click(screen.getByRole('button', { name: /back/i }))
    expect(onBack).toHaveBeenCalled()
  })

  it('shows loading state when submitting is true', () => {
    renderWithProviders(
      <PaymentConfirmation
        formData={defaultFormData}
        currency="RSD"
        onConfirm={onConfirm}
        onBack={onBack}
        submitting={true}
        error={null}
      />
    )
    expect(screen.getByText(/processing/i)).toBeInTheDocument()
  })

  it('displays amount with the provided currency', () => {
    renderWithProviders(
      <PaymentConfirmation
        formData={defaultFormData}
        currency="EUR"
        onConfirm={jest.fn()}
        onBack={jest.fn()}
        submitting={false}
        error={null}
      />
    )
    expect(screen.getByText(/EUR/)).toBeInTheDocument()
  })

  it('shows the commission and what the recipient gets in another currency', () => {
    renderWithProviders(
      <PaymentConfirmation
        formData={defaultFormData}
        currency="RSD"
        preview={{
          currency: 'RSD',
          total_fee: '25.0000',
          total_debit: '5025.0000',
          recipient_currency: 'EUR',
          amount_received: '42.5000',
          exchange_rate: '0.0085',
        }}
        onConfirm={onConfirm}
        onBack={onBack}
        submitting={false}
        error={null}
      />
    )
    expect(screen.getByText('Total debit').nextSibling).toHaveTextContent('5,025.00 RSD')
    expect(screen.getByText('Recipient gets').nextSibling).toHaveTextContent('42.50 EUR')
    expect(screen.getByText('Rate').nextSibling).toHaveTextContent('0.0085')
  })

  it('does not guess what a client of another bank gets', () => {
    renderWithProviders(
      <PaymentConfirmation
        formData={defaultFormData}
        currency="RSD"
        preview={{ currency: 'RSD', total_fee: '25.0000', total_debit: '5025.0000' }}
        onConfirm={onConfirm}
        onBack={onBack}
        submitting={false}
        error={null}
      />
    )
    expect(screen.getByText('Commission').nextSibling).toHaveTextContent('25.00 RSD')
    expect(screen.queryByText('Recipient gets')).not.toBeInTheDocument()
  })
})
