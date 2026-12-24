import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { formatCurrency, formatAccountNumber, formatRate } from '@/lib/utils/format'
import type { CreatePaymentRequest, PaymentPreview } from '@/types/payment'

interface PaymentConfirmationProps {
  formData: CreatePaymentRequest
  currency: string
  preview?: PaymentPreview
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

export function PaymentConfirmation({
  formData,
  currency,
  preview,
  onConfirm,
  onBack,
  submitting,
  error,
}: PaymentConfirmationProps) {
  return (
    <Card>
      <CardHeader>
        <CardTitle>Confirm Payment</CardTitle>
      </CardHeader>
      <CardContent className="space-y-3">
        <ConfirmRow
          label="From Account"
          value={formatAccountNumber(formData.from_account_number)}
        />
        <ConfirmRow label="To Account" value={formatAccountNumber(formData.to_account_number)} />
        <ConfirmRow label="Recipient" value={formData.recipient_name} />
        <ConfirmRow label="Amount" value={formatCurrency(formData.amount, currency)} />
        {preview && (
          <>
            <ConfirmRow
              label="Commission"
              value={formatCurrency(preview.total_fee, preview.currency)}
            />
            <ConfirmRow
              label="Total debit"
              value={formatCurrency(preview.total_debit, preview.currency)}
            />
            {preview.recipient_currency && preview.recipient_currency !== preview.currency && (
              <>
                <ConfirmRow label="Rate" value={formatRate(preview.exchange_rate ?? '1')} />
                <ConfirmRow
                  label="Recipient gets"
                  value={formatCurrency(preview.amount_received ?? '0', preview.recipient_currency)}
                />
              </>
            )}
          </>
        )}
        <ConfirmRow label="Code" value={formData.payment_code} />
        {formData.reference_number && (
          <ConfirmRow label="Reference Number" value={formData.reference_number} />
        )}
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
