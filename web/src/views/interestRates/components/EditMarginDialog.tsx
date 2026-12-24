import { useState } from 'react'
import type { BankMargin } from '@/types/bankMargins'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogFooter,
} from '@/components/ui/dialog'
import { AmountField } from '@/components/shared/AmountField'
import { toJsonNumber } from '@/lib/api/amount'
import { normalizeDecimal } from '@/lib/utils/decimal'
import { formatLabel } from '@/lib/utils/format'
import { amountError, rateSchema } from '@/lib/utils/validation'
import { Button } from '@/components/ui/button'

interface EditMarginDialogProps {
  open: boolean
  margin: BankMargin | null
  onClose: () => void
  onSave: (id: number, margin: number) => void
  loading: boolean
}

function EditMarginDialogInner({
  margin,
  onSave,
  loading,
}: {
  margin: BankMargin
  onSave: (id: number, margin: number) => void
  loading: boolean
}) {
  const [value, setValue] = useState(normalizeDecimal(margin.margin))

  return (
    <>
      <DialogHeader>
        <DialogTitle>Edit Margin — {formatLabel(margin.loan_type)}</DialogTitle>
      </DialogHeader>
      <div className="py-2">
        <AmountField
          id="edit-margin-value"
          label="Margin (%)"
          value={value}
          onChange={setValue}
          schema={rateSchema}
        />
      </div>
      <DialogFooter>
        <Button
          onClick={() => onSave(margin.id, toJsonNumber(value))}
          disabled={amountError(value, rateSchema) !== null || loading}
        >
          {loading ? 'Saving...' : 'Save'}
        </Button>
      </DialogFooter>
    </>
  )
}

export function EditMarginDialog({
  open,
  margin,
  onClose,
  onSave,
  loading,
}: EditMarginDialogProps) {
  return (
    <Dialog
      open={open}
      onOpenChange={(isOpen) => {
        if (!isOpen) onClose()
      }}
    >
      <DialogContent>
        {open && margin && (
          <EditMarginDialogInner margin={margin} onSave={onSave} loading={loading} />
        )}
      </DialogContent>
    </Dialog>
  )
}
