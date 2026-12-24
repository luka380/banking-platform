import type { Order } from '@/types/order'

export function createMockOrder(overrides: Partial<Order> = {}): Order {
  return {
    id: 1,
    listing_id: 42,
    direction: 'buy',
    order_type: 'market',
    status: 'pending',
    state: 'pending',
    filled_quantity: 0,
    is_done: false,
    quantity: 10,
    security_type: 'stock',
    contract_size: 1,
    price_per_unit: '178.5000',
    approximate_price: '1785.0000',
    limit_value: null,
    stop_value: null,
    all_or_none: false,
    margin: false,
    account_id: 1,
    ticker: 'AAPL',
    security_name: 'Apple Inc.',
    created_at: '2026-04-01T10:00:00Z',
    updated_at: '2026-04-01T10:00:00Z',
    ...overrides,
  }
}
