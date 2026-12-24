import { useState } from 'react'
import { AmountField } from '@/components/shared/AmountField'
import { normalizeDecimal } from '@/lib/utils/decimal'
import { amountError, amountSchema, rateSchema } from '@/lib/utils/validation'
import type { TransferFee, UpdateFeePayload } from '@/views/adminFees/types'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogFooter,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { SUPPORTED_CURRENCIES } from '@/lib/constants/banking'

interface EditFeeDialogProps {
  open: boolean
  fee: TransferFee | null
  onClose: () => void
  onSave: (id: number, payload: UpdateFeePayload) => void
  loading: boolean
}

/** The bank stores zero when a fee has no limit; the form shows an empty field. */
function limitText(value: string | undefined): string {
  return Number(value) > 0 ? normalizeDecimal(value as string) : ''
}

function EditFeeDialogInner({
  fee,
  onSave,
  loading,
}: {
  fee: TransferFee
  onSave: (id: number, payload: UpdateFeePayload) => void
  loading: boolean
}) {
  const [name, setName] = useState(fee.name)
  const [feeType, setFeeType] = useState<'percentage' | 'fixed'>(fee.fee_type)
  const [feeValue, setFeeValue] = useState(normalizeDecimal(fee.fee_value))
  const [minAmount, setMinAmount] = useState(limitText(fee.min_amount))
  const [maxFee, setMaxFee] = useState(limitText(fee.max_fee))
  const [transactionType, setTransactionType] = useState<'payment' | 'transfer' | 'all'>(
    fee.transaction_type
  )
  const [currencyCode, setCurrencyCode] = useState(fee.currency_code || '')
  const [active, setActive] = useState(fee.active)

  const isValid =
    name.trim() !== '' &&
    amountError(feeValue, rateSchema) === null &&
    [minAmount, maxFee].every((v) => v === '' || amountError(v, amountSchema) === null)

  function handleSave() {
    if (!isValid) return
    const payload: UpdateFeePayload = {
      name: name.trim(),
      fee_type: feeType,
      fee_value: feeValue,
      min_amount: minAmount || '0',
      max_fee: maxFee || '0',
      transaction_type: transactionType,
      currency_code: currencyCode || undefined,
      active,
    }
    onSave(fee.id, payload)
  }

  return (
    <>
      <DialogHeader>
        <DialogTitle>Edit Fee Rule</DialogTitle>
      </DialogHeader>
      <div className="flex flex-col gap-4 py-2">
        <div className="flex flex-col gap-2">
          <Label htmlFor="edit-fee-name">Name *</Label>
          <Input id="edit-fee-name" value={name} onChange={(e) => setName(e.target.value)} />
        </div>
        <div className="flex flex-col gap-2">
          <Label>Fee Type</Label>
          <Select
            value={feeType}
            onValueChange={(v) => v && setFeeType(v as 'percentage' | 'fixed')}
          >
            <SelectTrigger>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="percentage">Percentage</SelectItem>
              <SelectItem value="fixed">Fixed</SelectItem>
            </SelectContent>
          </Select>
        </div>
        <AmountField
          id="edit-fee-value"
          label={feeType === 'percentage' ? 'Fee (%)' : 'Fee'}
          value={feeValue}
          onChange={setFeeValue}
          schema={rateSchema}
        />
        <AmountField
          id="edit-fee-min-amount"
          label="From Amount, empty for every amount"
          value={minAmount}
          onChange={setMinAmount}
        />
        <AmountField
          id="edit-fee-max-fee"
          label="Highest Fee, empty for no limit"
          value={maxFee}
          onChange={setMaxFee}
        />
        <div className="flex flex-col gap-2">
          <Label>Transaction Type</Label>
          <Select
            value={transactionType}
            onValueChange={(v) => v && setTransactionType(v as 'payment' | 'transfer' | 'all')}
          >
            <SelectTrigger>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="payment">Payment</SelectItem>
              <SelectItem value="transfer">Transfer</SelectItem>
              <SelectItem value="all">All</SelectItem>
            </SelectContent>
          </Select>
        </div>
        <div className="flex flex-col gap-2">
          <Label>Currency</Label>
          <Select value={currencyCode} onValueChange={(v) => setCurrencyCode(v ?? '')}>
            <SelectTrigger>
              <SelectValue placeholder="All currencies" />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="">All currencies</SelectItem>
              {SUPPORTED_CURRENCIES.map((currency) => (
                <SelectItem key={currency} value={currency}>
                  {currency}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        <div className="flex items-center gap-2">
          <Checkbox
            id="edit-fee-active"
            checked={active}
            onCheckedChange={(checked) => setActive(checked === true)}
          />
          <Label htmlFor="edit-fee-active" className="text-sm font-normal">
            Active
          </Label>
        </div>
      </div>
      <DialogFooter>
        <Button onClick={handleSave} disabled={!isValid || loading}>
          {loading ? 'Saving...' : 'Save'}
        </Button>
      </DialogFooter>
    </>
  )
}

export function EditFeeDialog({ open, fee, onClose, onSave, loading }: EditFeeDialogProps) {
  return (
    <Dialog
      open={open}
      onOpenChange={(isOpen) => {
        if (!isOpen) onClose()
      }}
    >
      <DialogContent>
        {open && fee && <EditFeeDialogInner fee={fee} onSave={onSave} loading={loading} />}
      </DialogContent>
    </Dialog>
  )
}
