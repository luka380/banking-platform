import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { formatCurrency, formatAccountNumber } from '@/lib/utils/format'
import type { CreateInternalTransferRequest } from '@/types/payment'

interface TransferConfirmationProps {
  formData: CreateInternalTransferRequest
  currency: string
  onConfirm: () => void
  onBack: () => void
  submitting: boolean
  error: string | null
}

function ConfirmRow({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex justify-between gap-4 border-b pb-2 [&>span:last-child]:text-right">
      <span className="text-muted-foreground">{label}</span>
      <span className="font-medium">{value}</span>
    </div>
  )
}

export function TransferConfirmation({
  formData,
  currency,
  onConfirm,
  onBack,
  submitting,
  error,
}: TransferConfirmationProps) {
  return (
    <Card>
      <CardHeader>
        <CardTitle>Confirm Transfer</CardTitle>
      </CardHeader>
      <CardContent className="space-y-3">
        <ConfirmRow
          label="From Account"
          value={formatAccountNumber(formData.from_account_number)}
        />
        <ConfirmRow label="To Account" value={formatAccountNumber(formData.to_account_number)} />
        <ConfirmRow label="Amount" value={formatCurrency(formData.amount, currency)} />
        {formData.payment_purpose && (
          <ConfirmRow label="Description" value={formData.payment_purpose} />
        )}
        <div className="flex gap-3 pt-4">
          <Button variant="outline" className="flex-1" onClick={onBack}>
            Back
          </Button>
          <Button className="flex-1" disabled={submitting} onClick={onConfirm}>
            {submitting ? 'Processing...' : 'Confirm'}
          </Button>
        </div>
        {error && <p className="text-sm text-destructive">{error}</p>}
      </CardContent>
    </Card>
  )
}
