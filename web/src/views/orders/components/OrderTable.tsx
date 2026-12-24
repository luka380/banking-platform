import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { Button } from '@/components/ui/button'
import { DirectionBadge } from '@/components/shared/DirectionBadge'
import { OrderStatusBadge } from '@/views/orders/components/OrderStatusBadge'
import { formatCurrency, formatDateTime, formatLabel, formatPrice } from '@/lib/utils/format'
import type { TradedSecurity } from '@/lib/utils/trading'
import type { Order } from '@/types/order'

interface OrderTableProps {
  orders: Order[]
  /** The names and currencies of the securities, by the id of the listing. */
  securities: Map<number, TradedSecurity>
  /** Adds a column that says for whom the order is and who placed it. */
  placedBy?: (order: Order) => string
  onCancel?: (id: number) => void
  onApprove?: (id: number) => void
  onDecline?: (id: number) => void
}

const OPEN_STATES = ['pending', 'approved', 'filling', 'partial']

export function OrderTable({
  orders,
  securities,
  placedBy,
  onCancel,
  onApprove,
  onDecline,
}: OrderTableProps) {
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Placed</TableHead>
          {placedBy && <TableHead>Placed by</TableHead>}
          <TableHead>Security</TableHead>
          <TableHead>Direction</TableHead>
          <TableHead>Type</TableHead>
          <TableHead className="text-right">Price</TableHead>
          <TableHead className="text-right">Approximate total</TableHead>
          <TableHead>Filled</TableHead>
          <TableHead>Status</TableHead>
          <TableHead>Actions</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {orders.map((order) => {
          const state = order.state ?? order.status
          const security = securities.get(order.listing_id)
          const currency = security?.currency ?? ''
          return (
            <TableRow key={order.id}>
              <TableCell>{formatDateTime(order.created_at)}</TableCell>
              {placedBy && <TableCell>{placedBy(order)}</TableCell>}
              <TableCell>
                <p className="font-mono font-semibold">{order.ticker || security?.ticker}</p>
                <p className="text-xs text-muted-foreground">
                  {order.security_name || security?.name}
                </p>
              </TableCell>
              <TableCell>
                <DirectionBadge direction={order.direction} />
              </TableCell>
              <TableCell>{formatLabel(order.order_type)}</TableCell>
              <TableCell className="text-right">
                {formatPrice(order.price_per_unit, currency)}
              </TableCell>
              <TableCell className="text-right">
                {formatCurrency(order.approximate_price, currency)}
              </TableCell>
              <TableCell>
                {order.filled_quantity ?? 0} / {order.quantity}
              </TableCell>
              <TableCell>
                <OrderStatusBadge status={state} />
              </TableCell>
              <TableCell>
                <div className="flex gap-2">
                  {onCancel && !order.is_done && OPEN_STATES.includes(state) && (
                    <Button size="sm" variant="outline" onClick={() => onCancel(order.id)}>
                      Cancel
                    </Button>
                  )}
                  {onApprove && order.status === 'pending' && (
                    <Button size="sm" onClick={() => onApprove(order.id)}>
                      Approve
                    </Button>
                  )}
                  {onDecline && order.status === 'pending' && (
                    <Button size="sm" variant="destructive" onClick={() => onDecline(order.id)}>
                      Decline
                    </Button>
                  )}
                </div>
              </TableCell>
            </TableRow>
          )
        })}
      </TableBody>
    </Table>
  )
}
