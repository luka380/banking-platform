import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderWithProviders } from '@/__tests__/utils/test-utils'
import { EquivalenceCalculator } from '@/views/exchangeRates/components/EquivalenceCalculator'

describe('EquivalenceCalculator', () => {
  const onConvert = jest.fn()

  beforeEach(() => jest.clearAllMocks())

  it('renders amount input, currency selectors, and calculate button', () => {
    renderWithProviders(
      <EquivalenceCalculator onConvert={onConvert} result={null} loading={false} />
    )
    expect(screen.getByLabelText(/amount/i)).toBeInTheDocument()
    expect(screen.getByLabelText(/from currency/i)).toBeInTheDocument()
    expect(screen.getByLabelText(/to currency/i)).toBeInTheDocument()
    expect(screen.getByText(/calculate/i)).toBeInTheDocument()
  })

  it('displays conversion result', () => {
    const result = {
      from_currency: 'EUR',
      to_currency: 'RSD',
      input_amount: '100',
      converted_amount: '11691.2500',
      commission: '5.1000',
      commission_rate: '0.051',
      effective_rate: '116.9125',
    }
    renderWithProviders(
      <EquivalenceCalculator onConvert={onConvert} result={result} loading={false} />
    )
    expect(screen.getByText('100.00 EUR = 11,691.25 RSD')).toBeInTheDocument()
    expect(screen.getByText('Rate: 116.9125 · Commission: 5.10 EUR')).toBeInTheDocument()
  })

  it('converts an amount with decimals and explains a wrong one', async () => {
    renderWithProviders(
      <EquivalenceCalculator onConvert={onConvert} result={null} loading={false} />
    )
    const calculate = screen.getByRole('button', { name: /calculate/i })
    await userEvent.type(screen.getByLabelText(/amount/i), '10.555')
    expect(screen.getByText(/at most two decimals/i)).toBeInTheDocument()
    expect(calculate).toBeDisabled()
    await userEvent.type(screen.getByLabelText(/amount/i), '{Backspace}')
    await userEvent.click(calculate)
    expect(onConvert).toHaveBeenCalledWith({
      from_currency: 'RSD',
      to_currency: 'EUR',
      amount: '10.55',
    })
  })
})
