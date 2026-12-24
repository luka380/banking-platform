import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { StatusBadge } from '@/components/shared/StatusBadge'
import { formatDate } from '@/lib/utils/format'
import { formatPaymentAmount, paymentStatusLabel } from '@/lib/utils/payment'
import type { Payment } from '@/types/payment'

interface RecentTransactionsProps {
  transactions: Payment[]
  ownAccountNumbers: string[]
}

export function RecentTransactions({ transactions, ownAccountNumbers }: RecentTransactionsProps) {
  if (transactions.length === 0) {
    return <p className="text-sm text-muted-foreground py-4">No transactions.</p>
  }

  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Date</TableHead>
          <TableHead>Recipient</TableHead>
          <TableHead className="text-right">Amount</TableHead>
          <TableHead>Status</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {transactions.map((tx) => (
          <TableRow key={tx.id}>
            <TableCell className="text-sm">{formatDate(tx.timestamp)}</TableCell>
            <TableCell className="text-sm">{tx.recipient_name}</TableCell>
            <TableCell className="text-sm text-right">
              {formatPaymentAmount(tx, ownAccountNumbers)}
            </TableCell>
            <TableCell>
              <StatusBadge status={tx.status}>{paymentStatusLabel(tx.status)}</StatusBadge>
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}
