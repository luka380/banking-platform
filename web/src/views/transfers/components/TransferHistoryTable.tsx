import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import {
  formatCurrency,
  formatAccountNumber,
  formatDateTime,
  formatPrice,
} from '@/lib/utils/format'
import type { Transfer } from '@/types/transfer'

interface TransferHistoryTableProps {
  transfers: Transfer[]
}

export function TransferHistoryTable({ transfers }: TransferHistoryTableProps) {
  if (transfers.length === 0) {
    return <p className="text-muted-foreground">No transfers.</p>
  }

  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Date</TableHead>
          <TableHead>From Account</TableHead>
          <TableHead>To Account</TableHead>
          <TableHead>Amount</TableHead>
          <TableHead>Amount Received</TableHead>
          <TableHead>Rate</TableHead>
          <TableHead>Commission</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {transfers.map((t) => (
          <TableRow key={t.id}>
            <TableCell>{formatDateTime(t.timestamp)}</TableCell>
            <TableCell>{formatAccountNumber(t.from_account_number)}</TableCell>
            <TableCell>{formatAccountNumber(t.to_account_number)}</TableCell>
            <TableCell>{formatCurrency(t.initial_amount, t.from_currency ?? 'RSD')}</TableCell>
            <TableCell>{formatCurrency(t.final_amount, t.to_currency ?? 'RSD')}</TableCell>
            <TableCell>{formatPrice(t.exchange_rate)}</TableCell>
            <TableCell>{formatCurrency(t.commission, t.from_currency ?? 'RSD')}</TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}
