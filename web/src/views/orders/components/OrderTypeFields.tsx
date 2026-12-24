import { AmountInput } from '@/components/shared/AmountInput'
import { FieldError } from '@/components/shared/FieldError'
import { Label } from '@/components/ui/label'
import { ORDER_TYPES } from '@/lib/utils/trading'
import type { OrderType } from '@/types/order'

interface OrderTypeFieldsProps {
  orderType: OrderType
  onOrderTypeChange: (value: OrderType) => void
  limitValue: string
  onLimitValueChange: (value: string) => void
  stopValue: string
  onStopValueChange: (value: string) => void
  showLimit: boolean
  showStop: boolean
  limitError: string | null
  stopError: string | null
}

export function OrderTypeFields({
  orderType,
  onOrderTypeChange,
  limitValue,
  onLimitValueChange,
  stopValue,
  onStopValueChange,
  showLimit,
  showStop,
  limitError,
  stopError,
}: OrderTypeFieldsProps) {
  return (
    <>
      <div>
        <Label htmlFor="order-type">Order Type</Label>
        <select
          id="order-type"
          className="w-full border rounded px-3 py-2 text-sm mt-1"
          value={orderType}
          onChange={(e) => onOrderTypeChange(e.target.value as OrderType)}
        >
          {ORDER_TYPES.map((type) => (
            <option key={type.value} value={type.value}>
              {type.label}
            </option>
          ))}
        </select>
      </div>

      {showLimit && (
        <div>
          <Label htmlFor="limit-value">Limit Price</Label>
          <AmountInput
            id="limit-value"
            value={limitValue}
            onChange={(e) => onLimitValueChange(e.target.value)}
            className="mt-1"
          />
          <FieldError message={limitError} />
        </div>
      )}

      {showStop && (
        <div>
          <Label htmlFor="stop-value">Stop Price</Label>
          <AmountInput
            id="stop-value"
            value={stopValue}
            onChange={(e) => onStopValueChange(e.target.value)}
            className="mt-1"
          />
          <FieldError message={stopError} />
        </div>
      )}
    </>
  )
}
