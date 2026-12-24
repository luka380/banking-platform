import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { formatCurrency, formatDateTime } from '@/lib/utils/format'
import type { AccountActivityEntry } from '@/types/account'

/** Every change of the balance of an account. */
export function AccountActivityTable({ entries }: { entries: AccountActivityEntry[] }) {
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Date</TableHead>
          <TableHead>Description</TableHead>
          <TableHead className="text-right">Amount</TableHead>
          <TableHead className="text-right">Balance Before</TableHead>
          <TableHead className="text-right">Balance After</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {entries.map((entry) => {
          const isCredit = entry.entry_type === 'credit'
          return (
            <TableRow key={entry.id}>
              <TableCell>{formatDateTime(entry.occurred_at)}</TableCell>
              <TableCell className="max-w-xs truncate" title={entry.description}>
                {entry.description}
              </TableCell>
              <TableCell
                className={`text-right font-medium ${isCredit ? 'text-green-600' : 'text-red-600'}`}
              >
                {isCredit ? '+' : '-'}
                {formatCurrency(entry.amount, entry.currency)}
              </TableCell>
              <TableCell className="text-right">
                {formatCurrency(entry.balance_before, entry.currency)}
              </TableCell>
              <TableCell className="text-right">
                {formatCurrency(entry.balance_after, entry.currency)}
              </TableCell>
            </TableRow>
          )
        })}
      </TableBody>
    </Table>
  )
}
