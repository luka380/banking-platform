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

/** The server puts numbers of its own in brackets at the end: "Invest in fund #1 (saga=162f…)". */
const withoutReference = (description: string) =>
  description.replace(/\s*\((?:saga|txn)[^)]*\)$/, '')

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
          const description = withoutReference(entry.description)
          return (
            <TableRow key={entry.id}>
              <TableCell>{formatDateTime(entry.occurred_at)}</TableCell>
              <TableCell className="max-w-xs truncate" title={description}>
                {description}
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
