import { screen, fireEvent } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderWithProviders } from '@/__tests__/utils/test-utils'
import { PortfolioView } from '@/views/portfolio/PortfolioView'
import * as portfolioApi from '@/lib/api/portfolio'
import * as useFundsHook from '@/hooks/useFunds'
import * as useAccountsHook from '@/hooks/useAccounts'
import { notifySuccess } from '@/lib/errors'
import * as recurringOrdersApi from '@/lib/api/recurringOrders'
import {
  createMockPortfolioResponse,
  createMockSecurityPosition,
  createMockPortfolioSummary,
} from '@/__tests__/fixtures/portfolio-fixtures'
import { createMockClientFundPosition } from '@/__tests__/fixtures/fund-fixtures'
import { createMockAccount } from '@/__tests__/fixtures/account-fixtures'

jest.mock('@/lib/api/portfolio')
jest.mock('@/hooks/useFunds')
jest.mock('@/hooks/useAccounts')
jest.mock('@/lib/api/recurringOrders')
jest.mock('@/lib/errors', () => ({
  ...jest.requireActual('@/lib/errors'),
  notifySuccess: jest.fn(),
}))

const mockNavigate = jest.fn()
jest.mock('react-router-dom', () => ({
  ...jest.requireActual('react-router-dom'),
  useNavigate: () => mockNavigate,
}))

const mockRedeemMutate = jest.fn()

beforeEach(() => {
  jest.clearAllMocks()
  jest.mocked(portfolioApi.getPortfolio).mockResolvedValue(
    createMockPortfolioResponse({
      securities: {
        total_value_rsd: '2200',
        total_profit_rsd: '200',
        total_profit_pct: '10',
        positions: [createMockSecurityPosition({ holding_id: 1, symbol: 'AAPL', quantity: 10 })],
      },
    })
  )
  jest.mocked(portfolioApi.getPortfolioSummary).mockResolvedValue(createMockPortfolioSummary())
  jest.mocked(portfolioApi.exerciseOption).mockResolvedValue({
    id: 32,
    option_ticker: 'AAPL260116C00200000',
    exercised_quantity: 1,
    shares_affected: 100,
    profit: '10.00',
    status: 'completed',
  })
  jest.mocked(useFundsHook.useMyFundPositions).mockReturnValue({
    data: { positions: [] },
    isLoading: false,
  } as any)
  jest.mocked(useFundsHook.useRedeemFund).mockReturnValue({
    mutate: mockRedeemMutate,
    isPending: false,
  } as any)
  jest.mocked(useAccountsHook.useClientAccounts).mockReturnValue({
    data: { accounts: [createMockAccount()], total: 1 },
    isLoading: false,
  } as any)
  jest.mocked(useAccountsHook.useBankAccounts).mockReturnValue({
    data: { accounts: [], total: 0 },
    isLoading: false,
  } as any)
  jest.mocked(recurringOrdersApi.getMyRecurringOrders).mockResolvedValue([
    {
      id: 1,
      listing_id: 7,
      side: 'buy',
      quantity: 10,
      account_id: 42,
      interval: 'monthly',
      day_of_month: 15,
      start_date_unix: 1731699200,
      end_date_unix: 0,
      status: 'active',
      created_at: '2026-05-30T00:00:00Z',
      updated_at: '2026-05-30T00:00:00Z',
    },
  ])
})

describe('PortfolioView', () => {
  it('renders page title', () => {
    renderWithProviders(<PortfolioView />)
    expect(screen.getByText('Portfolio')).toBeInTheDocument()
  })

  it('displays positions on load', async () => {
    renderWithProviders(<PortfolioView />)
    await screen.findByText('AAPL')
  })

  it('displays summary card', async () => {
    renderWithProviders(<PortfolioView />)
    await screen.findByText('Unrealised profit')
    expect(screen.getByText('1,500.00 RSD')).toBeInTheDocument()
  })

  it('shows loading state', () => {
    jest.mocked(portfolioApi.getPortfolio).mockReturnValue(new Promise(() => {}))
    renderWithProviders(<PortfolioView />)
    expect(screen.getByTestId('view-loading')).toBeInTheDocument()
  })

  it('shows empty state', async () => {
    jest.mocked(portfolioApi.getPortfolio).mockResolvedValue(
      createMockPortfolioResponse({
        securities: {
          total_value_rsd: '0',
          total_profit_rsd: '0',
          total_profit_pct: '0',
          positions: [],
        },
      })
    )
    renderWithProviders(<PortfolioView />)
    await screen.findByText('No holdings found.')
  })

  it('shows recurring orders when the Recurring Orders tab is selected', async () => {
    const user = userEvent.setup()
    renderWithProviders(<PortfolioView />)

    await user.click(screen.getByRole('tab', { name: /recurring orders/i }))

    expect(await screen.findByText(/^Quantity$/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /^pause$/i })).toBeInTheDocument()
  })

  it('navigates to sell order page when Sell clicked', async () => {
    renderWithProviders(<PortfolioView />)
    const sellBtn = await screen.findByRole('button', { name: /sell/i })
    fireEvent.click(sellBtn)
    expect(mockNavigate).toHaveBeenCalledWith(
      '/securities/order/new?direction=sell&securityType=stock&ticker=AAPL'
    )
  })

  it('navigates to holding transactions when row clicked', async () => {
    renderWithProviders(<PortfolioView />)
    await screen.findByText('AAPL')
    fireEvent.click(screen.getByText('AAPL'))
    expect(mockNavigate).toHaveBeenCalledWith('/portfolio/holdings/1/transactions')
  })

  it('does not render a Make Public action on holdings (feature removed)', async () => {
    renderWithProviders(<PortfolioView />)
    await screen.findByText('AAPL')
    expect(screen.queryByRole('button', { name: /make public/i })).not.toBeInTheDocument()
  })

  it('opens the Redeem dialog when the Redeem button is clicked on a fund position', async () => {
    jest.mocked(useFundsHook.useMyFundPositions).mockReturnValue({
      data: {
        positions: [createMockClientFundPosition({ fund_id: 101, fund_name: 'Alpha Growth Fund' })],
      },
      isLoading: false,
    } as any)

    renderWithProviders(<PortfolioView />, { route: '/portfolio?tab=funds' })

    await userEvent.click(await screen.findByRole('button', { name: /redeem/i }))

    expect(
      await screen.findByRole('heading', { name: /redeem from alpha growth fund/i })
    ).toBeInTheDocument()
  })

  it.each([
    ['pending', /is being processed and follows shortly/],
    ['completed', /^Redeemed from/],
  ])('says what happened to a payout that is %s', async (status, text) => {
    jest.mocked(useFundsHook.useMyFundPositions).mockReturnValue({
      data: { positions: [createMockClientFundPosition()] },
      isLoading: false,
    } as any)
    mockRedeemMutate.mockImplementation((_payload, { onSuccess }) =>
      onSuccess({ contribution: { status } })
    )
    renderWithProviders(<PortfolioView />, { route: '/portfolio?tab=funds' })
    await userEvent.click(await screen.findByRole('button', { name: /redeem/i }))
    await userEvent.type(await screen.findByLabelText(/amount/i), '100')
    await userEvent.click(screen.getByRole('combobox', { name: /Target account/i }))
    await userEvent.click((await screen.findAllByRole('option'))[0])
    await userEvent.click(screen.getByRole('button', { name: /^redeem$/i }))
    expect(notifySuccess).toHaveBeenCalledWith(expect.stringMatching(text))
  })

  it('uses bank accounts (not client accounts) in the Redeem dialog when the user is an employee', async () => {
    jest.mocked(useFundsHook.useMyFundPositions).mockReturnValue({
      data: {
        positions: [createMockClientFundPosition({ fund_id: 101, fund_name: 'Alpha Growth Fund' })],
      },
      isLoading: false,
    } as any)
    jest.mocked(useAccountsHook.useClientAccounts).mockReturnValue({
      data: { accounts: [createMockAccount({ id: 1, account_name: 'Client Acct' })], total: 1 },
      isLoading: false,
    } as any)
    jest.mocked(useAccountsHook.useBankAccounts).mockReturnValue({
      data: { accounts: [createMockAccount({ id: 99, account_name: 'Bank Op' })], total: 1 },
      isLoading: false,
    } as any)

    renderWithProviders(<PortfolioView />, {
      route: '/portfolio?tab=funds',
      preloadedState: { auth: { userType: 'employee' } as any },
    })

    await userEvent.click(await screen.findByRole('button', { name: /redeem/i }))

    // Open the Target account dropdown
    await userEvent.click(await screen.findByRole('combobox', { name: /Target account/i }))
    // Bank account shows, client account does not
    expect(await screen.findByText(/Bank Op/)).toBeInTheDocument()
    expect(screen.queryByText(/Client Acct/)).not.toBeInTheDocument()
  })
})
