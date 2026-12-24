import { screen, fireEvent } from '@testing-library/react'
import { renderWithProviders } from '@/__tests__/utils/test-utils'
import { OptionsChain } from '@/views/securities/components/OptionsChain'
import { createMockOption } from '@/__tests__/fixtures/security-fixtures'

const options = ['170.0000', '175.0000', '180.0000', '185.0000'].flatMap((strike_price, i) => [
  createMockOption({ id: i + 1, option_type: 'call', strike_price, premium: `${12 - i}.50` }),
  createMockOption({ id: i + 11, option_type: 'put', strike_price, premium: `${i + 1}.25` }),
])

describe('OptionsChain', () => {
  const defaultProps = {
    options,
    sharePrice: '178.0000',
    settlementDates: ['2026-04-17', '2026-05-15'],
    selectedDate: '2026-04-17',
    onDateChange: jest.fn(),
  }

  beforeEach(() => jest.clearAllMocks())

  it('shows the call and the put of every strike price', () => {
    renderWithProviders(<OptionsChain {...defaultProps} />)
    expect(screen.getByRole('columnheader', { name: 'Calls' })).toBeInTheDocument()
    expect(screen.getByRole('columnheader', { name: 'Puts' })).toBeInTheDocument()
    const rows = screen.getAllByRole('row').slice(2)
    expect(rows).toHaveLength(4)
    expect(rows[0]).toHaveTextContent('12.5025.00%170.001.2525.00%')
    expect(rows[3]).toHaveTextContent('9.5025.00%185.004.2525.00%')
  })

  it('shows only the strikes nearest to the price of the share', () => {
    renderWithProviders(<OptionsChain {...defaultProps} />)
    fireEvent.change(screen.getByLabelText('Strikes shown'), { target: { value: '1' } })
    expect(screen.queryByText('170.00')).not.toBeInTheDocument()
    expect(screen.getByText('175.00')).toBeInTheDocument()
    expect(screen.getByText('185.00')).toBeInTheDocument()
  })

  it('displays market price', () => {
    renderWithProviders(<OptionsChain {...defaultProps} />)
    expect(screen.getByText('Market Price: 178.00 USD')).toBeInTheDocument()
  })

  it('calls onDateChange when settlement date changes', () => {
    renderWithProviders(<OptionsChain {...defaultProps} />)
    expect(screen.getByRole('option', { name: '17 Apr 2026' })).toBeInTheDocument()
    fireEvent.change(screen.getByLabelText('Settlement Date'), { target: { value: '2026-05-15' } })
    expect(defaultProps.onDateChange).toHaveBeenCalledWith('2026-05-15')
  })
})
