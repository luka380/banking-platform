import { ORDER_TYPES } from '@/lib/utils/trading'
import type { MyOrderFilters } from '@/types/order'
import type { FilterFieldDef, FilterValues } from '@/types/filters'

export const ORDER_FILTER_FIELDS: FilterFieldDef[] = [
  {
    key: 'status',
    label: 'Status',
    type: 'select',
    options: [
      { value: 'pending', label: 'Pending' },
      { value: 'approved', label: 'Approved' },
      { value: 'declined', label: 'Declined' },
      { value: 'cancelled', label: 'Cancelled' },
    ],
  },
  {
    key: 'direction',
    label: 'Direction',
    type: 'select',
    options: [
      { value: 'buy', label: 'Buy' },
      { value: 'sell', label: 'Sell' },
    ],
  },
  { key: 'order_type', label: 'Type', type: 'select', options: ORDER_TYPES },
]

export function toOrderFilters(values: FilterValues): MyOrderFilters {
  return {
    status: (values.status as MyOrderFilters['status']) || undefined,
    direction: (values.direction as MyOrderFilters['direction']) || undefined,
    order_type: (values.order_type as MyOrderFilters['order_type']) || undefined,
  }
}
