import { screen } from '@testing-library/react'
import { renderWithProviders } from '@/__tests__/utils/test-utils'
import { StockTable } from '@/views/securities/components/StockTable'
import { createMockStock } from '@/__tests__/fixtures/security-fixtures'

describe('StockTable', () => {
  const defaultProps = {
    onRowClick: jest.fn(),
    onBuy: jest.fn(),
  }

  it('shows every price with its currency', () => {
    renderWithProviders(
      <StockTable
        stocks={[
          createMockStock({ id: 1, ticker: 'AAPL', price: '178.5000', currency: 'USD' }),
          createMockStock({ id: 2, ticker: 'BMW', price: '91.2000', currency: 'EUR' }),
        ]}
        {...defaultProps}
      />
    )
    expect(screen.getByText('178.50 USD')).toBeInTheDocument()
    expect(screen.getByText('91.20 EUR')).toBeInTheDocument()
  })
})
