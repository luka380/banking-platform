import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Button } from '@/components/ui/button'
import { StatusBadge } from '@/components/shared/StatusBadge'
import { formatCurrency, formatDateTime, formatAccountNumber } from '@/lib/utils/format'
import { formatPaymentAmount, isReceived, paymentStatusLabel } from '@/lib/utils/payment'
import { toPlainMessage } from '@/lib/errors'
import { generateReceiptPdf } from '@/lib/utils/receipt-pdf'
import type { Payment } from '@/types/payment'

interface TransactionDetailsDialogProps {
  payment: Payment | null
  ownAccountNumbers: string[]
  open: boolean
  onOpenChange: (open: boolean) => void
}

export function TransactionDetailsDialog({
  payment,
  ownAccountNumbers,
  open,
  onOpenChange,
}: TransactionDetailsDialogProps) {
  if (!payment) return null

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Transaction Details</DialogTitle>
        </DialogHeader>
        <div className="space-y-2 text-sm">
          <div className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-2 [&>*:nth-child(even)]:min-w-0 [&>*:nth-child(even)]:break-words">
            <span className="text-muted-foreground">Transaction ID</span>
            <span>{payment.id}</span>
            <span className="text-muted-foreground">From Account</span>
            <span>{formatAccountNumber(payment.from_account_number)}</span>
            <span className="text-muted-foreground">To Account</span>
            <span>{formatAccountNumber(payment.to_account_number)}</span>
            <span className="text-muted-foreground">Recipient</span>
            <span>{payment.recipient_name}</span>
            <span className="text-muted-foreground">Amount</span>
            <span>{formatPaymentAmount(payment, ownAccountNumbers)}</span>
            {!isReceived(payment, ownAccountNumbers) &&
              payment.received_amount &&
              payment.recipient_currency !== payment.currency_code && (
                <>
                  <span className="text-muted-foreground">Recipient gets</span>
                  <span>
                    {formatCurrency(payment.received_amount, payment.recipient_currency ?? 'RSD')}
                  </span>
                </>
              )}
            <span className="text-muted-foreground">Payment Code</span>
            <span>{payment.payment_code}</span>
            {payment.reference_number && (
              <>
                <span className="text-muted-foreground">Reference Number</span>
                <span>{payment.reference_number}</span>
              </>
            )}
            {payment.payment_purpose && (
              <>
                <span className="text-muted-foreground">Purpose</span>
                <span>{payment.payment_purpose}</span>
              </>
            )}
            <span className="text-muted-foreground">Status</span>
            <span>
              <StatusBadge status={payment.status}>
                {paymentStatusLabel(payment.status)}
              </StatusBadge>
            </span>
            {payment.failure_reason && (
              <>
                <span className="text-muted-foreground">Reason</span>
                <span>
                  {toPlainMessage(payment.failure_reason) ?? 'The bank could not carry it out.'}
                </span>
              </>
            )}
            <span className="text-muted-foreground">Date</span>
            <span>{formatDateTime(payment.timestamp)}</span>
          </div>
        </div>
        <div className="flex justify-end pt-4">
          <Button variant="outline" onClick={() => generateReceiptPdf(payment)}>
            Print Receipt
          </Button>
        </div>
      </DialogContent>
    </Dialog>
  )
}
