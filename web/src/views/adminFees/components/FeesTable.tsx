import { formatCurrency, formatLabel, formatPercent } from '@/lib/utils/format'
import type { TransferFee } from '@/views/adminFees/types'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { hoverLift, rowEnter } from '@/views/shared'

interface FeesTableProps {
  fees: TransferFee[]
  onEdit: (fee: TransferFee) => void
  onDeactivate: (fee: TransferFee) => void
  onReactivate: (fee: TransferFee) => void
}

/** The bank stores zero when a fee has no limit. */
function formatLimit(value: string | undefined, currency: string | undefined): string {
  return Number(value) > 0 ? formatCurrency(value, currency || 'RSD') : 'None'
}

export function FeesTable({ fees, onEdit, onDeactivate, onReactivate }: FeesTableProps) {
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Name</TableHead>
          <TableHead>Type</TableHead>
          <TableHead>Value</TableHead>
          <TableHead>From Amount</TableHead>
          <TableHead>Highest Fee</TableHead>
          <TableHead>Transaction Type</TableHead>
          <TableHead>Currency</TableHead>
          <TableHead>Active</TableHead>
          <TableHead>Actions</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {fees.map((fee) => (
          <TableRow key={fee.id} className={`${hoverLift} ${rowEnter}`}>
            <TableCell className="font-medium">{fee.name}</TableCell>
            <TableCell>
              <Badge variant={fee.fee_type === 'percentage' ? 'default' : 'secondary'}>
                {formatLabel(fee.fee_type)}
              </Badge>
            </TableCell>
            <TableCell>
              {fee.fee_type === 'percentage'
                ? formatPercent(fee.fee_value)
                : formatCurrency(fee.fee_value, fee.currency_code || 'RSD')}
            </TableCell>
            <TableCell>{formatLimit(fee.min_amount, fee.currency_code)}</TableCell>
            <TableCell>{formatLimit(fee.max_fee, fee.currency_code)}</TableCell>
            <TableCell>{formatLabel(fee.transaction_type)}</TableCell>
            <TableCell>{fee.currency_code || 'All'}</TableCell>
            <TableCell>
              <Badge variant={fee.active ? 'default' : 'secondary'}>
                {fee.active ? 'Active' : 'Inactive'}
              </Badge>
            </TableCell>
            <TableCell>
              <div className="flex gap-2">
                <Button variant="outline" size="sm" onClick={() => onEdit(fee)}>
                  Edit
                </Button>
                {fee.active ? (
                  <Button variant="destructive" size="sm" onClick={() => onDeactivate(fee)}>
                    Deactivate
                  </Button>
                ) : (
                  <Button variant="outline" size="sm" onClick={() => onReactivate(fee)}>
                    Reactivate
                  </Button>
                )}
              </div>
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}
