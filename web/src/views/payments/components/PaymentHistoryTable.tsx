import { useState } from 'react'
import { StatusBadge } from '@/components/shared/StatusBadge'
import { Button } from '@/components/ui/button'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { TransactionDetailsDialog } from '@/views/payments/components/TransactionDetailsDialog'
import { cn } from '@/lib/utils'
import { formatDate, formatAccountNumber } from '@/lib/utils/format'
import { formatPaymentAmount, isReceived, paymentStatusLabel } from '@/lib/utils/payment'
import { generateReceiptPdf } from '@/lib/utils/receipt-pdf'
import type { Payment } from '@/types/payment'

interface PaymentHistoryTableProps {
  payments: Payment[]
  /** Numbers of the client's accounts, to tell sent payments from received ones. */
  ownAccountNumbers: string[]
}

export function PaymentHistoryTable({ payments, ownAccountNumbers }: PaymentHistoryTableProps) {
  const [selectedPayment, setSelectedPayment] = useState<Payment | null>(null)

  return (
    <>
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>Date</TableHead>
            <TableHead>From Account</TableHead>
            <TableHead>Recipient</TableHead>
            <TableHead>Amount</TableHead>
            <TableHead>Status</TableHead>
            <TableHead>Receipt</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {payments.map((p) => (
            <TableRow key={p.id} className="cursor-pointer" onClick={() => setSelectedPayment(p)}>
              <TableCell>{formatDate(p.timestamp)}</TableCell>
              <TableCell className="font-mono text-sm">
                {formatAccountNumber(p.from_account_number)}
              </TableCell>
              <TableCell>{p.recipient_name}</TableCell>
              <TableCell
                className={cn(
                  'whitespace-nowrap',
                  isReceived(p, ownAccountNumbers) && 'text-emerald-700 dark:text-emerald-400'
                )}
              >
                {formatPaymentAmount(p, ownAccountNumbers)}
              </TableCell>
              <TableCell>
                <StatusBadge status={p.status}>{paymentStatusLabel(p.status)}</StatusBadge>
              </TableCell>
              <TableCell>
                <Button
                  variant="outline"
                  size="sm"
                  onClick={(e) => {
                    e.stopPropagation()
                    generateReceiptPdf(p)
                  }}
                >
                  PDF
                </Button>
              </TableCell>
            </TableRow>
          ))}
          {payments.length === 0 && (
            <TableRow>
              <TableCell colSpan={6} className="text-center text-muted-foreground">
                No payments.
              </TableCell>
            </TableRow>
          )}
        </TableBody>
      </Table>
      <TransactionDetailsDialog
        payment={selectedPayment}
        ownAccountNumbers={ownAccountNumbers}
        open={!!selectedPayment}
        onOpenChange={(open) => !open && setSelectedPayment(null)}
      />
    </>
  )
}
