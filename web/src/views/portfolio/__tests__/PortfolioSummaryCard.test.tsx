import { screen } from '@testing-library/react'
import { renderWithProviders } from '@/__tests__/utils/test-utils'
import { PortfolioSummaryCard } from '@/views/portfolio/components/PortfolioSummaryCard'
import { createMockPortfolioSummary } from '@/__tests__/fixtures/portfolio-fixtures'

describe('PortfolioSummaryCard', () => {
  it('renders summary values', () => {
    renderWithProviders(<PortfolioSummaryCard summary={createMockPortfolioSummary()} />)
    expect(screen.getByText('1,500.00 RSD')).toBeInTheDocument()
    expect(screen.getByText('3,000.00 RSD')).toBeInTheDocument()
    expect(screen.getByText('300.00 RSD')).toBeInTheDocument()
    expect(screen.getByText('5')).toBeInTheDocument()
  })

  it('renders labels', () => {
    renderWithProviders(<PortfolioSummaryCard summary={createMockPortfolioSummary()} />)
    expect(screen.getByText('Unrealised profit')).toBeInTheDocument()
    expect(screen.getByText('Realised profit, all time')).toBeInTheDocument()
    expect(screen.getByText('Tax paid this year')).toBeInTheDocument()
    expect(screen.getByText('Open positions')).toBeInTheDocument()
  })
})
