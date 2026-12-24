import { useState } from 'react'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogFooter,
} from '@/components/ui/dialog'
import { Button } from '@/components/ui/button'
import { AmountField } from '@/components/shared/AmountField'
import { normalizeDecimal } from '@/lib/utils/decimal'
import { amountError, amountSchema } from '@/lib/utils/validation'
import type { Actuary } from '@/types/actuary'

interface EditLimitDialogProps {
  open: boolean
  actuary: Actuary | null
  onClose: () => void
  onConfirm: (limit: string) => void
}

function EditLimitDialogInner({
  actuary,
  onClose,
  onConfirm,
}: Pick<EditLimitDialogProps, 'actuary' | 'onClose' | 'onConfirm'>) {
  const [limit, setLimit] = useState(actuary ? normalizeDecimal(actuary.limit) : '')

  return (
    <>
      <DialogHeader>
        <DialogTitle>
          Edit Limit — {actuary?.first_name} {actuary?.last_name}
        </DialogTitle>
      </DialogHeader>
      <div className="py-4">
        <AmountField id="limit-input" label="New Limit (RSD)" value={limit} onChange={setLimit} />
      </div>
      <DialogFooter>
        <Button variant="ghost" onClick={onClose}>
          Cancel
        </Button>
        <Button
          onClick={() => onConfirm(limit.trim())}
          disabled={amountError(limit, amountSchema) !== null}
        >
          Save
        </Button>
      </DialogFooter>
    </>
  )
}

export function EditLimitDialog({ open, actuary, onClose, onConfirm }: EditLimitDialogProps) {
  return (
    <Dialog
      open={open}
      onOpenChange={(isOpen) => {
        if (!isOpen) onClose()
      }}
    >
      <DialogContent>
        {open && actuary && (
          <EditLimitDialogInner actuary={actuary} onClose={onClose} onConfirm={onConfirm} />
        )}
      </DialogContent>
    </Dialog>
  )
}
