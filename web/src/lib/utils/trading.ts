import type { OrderType } from '@/types/order'
import { isDecimal, multiplyDecimals } from '@/lib/utils/decimal'

/** The bank trades options on American stocks, so strike prices and premiums are in dollars. */
export const OPTION_CURRENCY = 'USD'

export const ORDER_TYPES: { value: OrderType; label: string }[] = [
  { value: 'market', label: 'Market' },
  { value: 'limit', label: 'Limit' },
  { value: 'stop', label: 'Stop' },
  { value: 'stop_limit', label: 'Stop limit' },
]

/** What an order is placed for: the current price, and how many units one contract holds. */
export interface TradedSecurity {
  ticker: string
  name: string
  price: string
  currency: string
  contractSize: number
}

/** Units × price × quantity, or null while the order is not filled in completely. */
export function approximateTotal(
  security: TradedSecurity,
  order: { orderType: OrderType; quantity: string; limitValue: string; stopValue: string }
): string | null {
  const price = {
    market: security.price,
    limit: order.limitValue,
    stop: order.stopValue,
    stop_limit: order.limitValue,
  }[order.orderType].trim()
  const quantity = order.quantity.trim()
  if (!isDecimal(price) || !/^\d+$/.test(quantity)) return null
  return multiplyDecimals(price, quantity, String(security.contractSize))
}
