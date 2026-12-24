import { screen, fireEvent } from '@testing-library/react'
import { renderWithProviders } from '@/__tests__/utils/test-utils'
import { OrderTable } from '@/views/orders/components/OrderTable'
import type { TradedSecurity } from '@/lib/utils/trading'
import { createMockOrder } from '@/__tests__/fixtures/order-fixtures'

const securities = new Map<number, TradedSecurity>([
  [42, { ticker: 'AAPL', name: 'Apple Inc.', price: '178.50', currency: 'USD', contractSize: 1 }],
])

const pendingOrder = createMockOrder({
  id: 1,
  ticker: 'AAPL',
  security_name: 'Apple Inc.',
  direction: 'buy',
  order_type: 'market',
  quantity: 10,
  status: 'pending',
  state: 'pending',
  filled_quantity: 0,
  is_done: false,
})

const filledOrder = createMockOrder({
  id: 2,
  ticker: 'MSFT',
  security_name: 'Microsoft',
  direction: 'sell',
  order_type: 'limit',
  quantity: 5,
  status: 'filled',
  state: 'filled',
  filled_quantity: 5,
  is_done: true,
})

const approvedOrder = createMockOrder({
  id: 3,
  ticker: 'TSLA',
  security_name: 'Tesla',
  direction: 'buy',
  order_type: 'market',
  quantity: 8,
  status: 'approved',
  state: 'approved',
  filled_quantity: 3,
  is_done: false,
})

describe('OrderTable', () => {
  const defaultProps = {
    orders: [pendingOrder, filledOrder],
    onCancel: jest.fn(),
    securities,
  }

  beforeEach(() => jest.clearAllMocks())

  it('renders a column for everything about an order', () => {
    renderWithProviders(<OrderTable {...defaultProps} />)
    expect(screen.getAllByRole('columnheader').map((h) => h.textContent)).toEqual([
      'Placed',
      'Security',
      'Direction',
      'Type',
      'Price',
      'Approximate total',
      'Filled',
      'Status',
      'Actions',
    ])
  })

  it('shows the price, the total, the date and the type in words', () => {
    const order = createMockOrder({
      order_type: 'stop_limit',
      quantity: 3,
      price_per_unit: '41.8000',
      approximate_price: '125.4000',
    })
    renderWithProviders(<OrderTable orders={[order]} securities={securities} />)
    expect(screen.getByText('Stop limit')).toBeInTheDocument()
    expect(screen.getByText('41.80 USD')).toBeInTheDocument()
    expect(screen.getByText('125.40 USD')).toBeInTheDocument()
    expect(screen.getByText(/^01 Apr 2026, /)).toBeInTheDocument()
  })

  it('takes the ticker and the name from the listing when the order has none', () => {
    const order = createMockOrder({ ticker: '', security_name: '' })
    renderWithProviders(<OrderTable orders={[order]} securities={securities} />)
    expect(screen.getByText('AAPL')).toBeInTheDocument()
    expect(screen.getByText('Apple Inc.')).toBeInTheDocument()
  })

  it('says who placed an order when the page asks for it', () => {
    renderWithProviders(
      <OrderTable orders={[pendingOrder]} securities={securities} placedBy={() => 'Ana Anic'} />
    )
    expect(screen.getByRole('columnheader', { name: 'Placed by' })).toBeInTheDocument()
    expect(screen.getByText('Ana Anic')).toBeInTheDocument()
  })

  it.each(['declined', 'cancelled', 'filled'] as const)('does not cancel a %s order', (state) => {
    const order = createMockOrder({ state, status: state, is_done: false })
    renderWithProviders(
      <OrderTable orders={[order]} securities={securities} onCancel={jest.fn()} />
    )
    expect(screen.queryByRole('button', { name: 'Cancel' })).not.toBeInTheDocument()
  })

  it('renders order rows', () => {
    renderWithProviders(<OrderTable {...defaultProps} />)
    expect(screen.getByText('AAPL')).toBeInTheDocument()
    expect(screen.getByText('Apple Inc.')).toBeInTheDocument()
    expect(screen.getByText('MSFT')).toBeInTheDocument()
  })

  it('shows filled_quantity in the Filled column', () => {
    renderWithProviders(
      <OrderTable securities={securities} orders={[approvedOrder]} onCancel={jest.fn()} />
    )
    expect(screen.getByText('3 / 8')).toBeInTheDocument()
  })

  it('shows Cancel only for orders that are not done and not filled', () => {
    renderWithProviders(<OrderTable {...defaultProps} />)
    const cancelButtons = screen.getAllByRole('button', { name: /cancel/i })
    expect(cancelButtons).toHaveLength(1)
  })

  it('shows Cancel for approved (not done, not filled) order', () => {
    renderWithProviders(
      <OrderTable securities={securities} orders={[approvedOrder]} onCancel={jest.fn()} />
    )
    expect(screen.getByRole('button', { name: /cancel/i })).toBeInTheDocument()
  })

  it('hides Cancel for filled order (is_done=true)', () => {
    renderWithProviders(
      <OrderTable securities={securities} orders={[filledOrder]} onCancel={jest.fn()} />
    )
    expect(screen.queryByRole('button', { name: /cancel/i })).not.toBeInTheDocument()
  })

  it('calls onCancel with order id when Cancel clicked', () => {
    renderWithProviders(<OrderTable {...defaultProps} />)
    fireEvent.click(screen.getByRole('button', { name: /cancel/i }))
    expect(defaultProps.onCancel).toHaveBeenCalledWith(1)
  })

  it('renders approve/decline buttons when provided', () => {
    renderWithProviders(
      <OrderTable {...defaultProps} onApprove={jest.fn()} onDecline={jest.fn()} />
    )
    expect(screen.getByRole('button', { name: /approve/i })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /decline/i })).toBeInTheDocument()
  })

  it('displays state in the Status column', () => {
    renderWithProviders(
      <OrderTable securities={securities} orders={[approvedOrder]} onCancel={jest.fn()} />
    )
    expect(screen.getByText('Approved')).toBeInTheDocument()
  })
})
