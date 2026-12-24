import type { CreateTierPayload, InterestRateTier } from '@/types/interestRateTiers'
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { normalizeDecimal } from '@/lib/utils/decimal'
import { TierForm } from '@/views/interestRates/components/TierForm'

interface EditTierDialogProps {
  open: boolean
  tier: InterestRateTier | null
  onClose: () => void
  onSave: (id: number, payload: CreateTierPayload) => void
  loading: boolean
}

export function EditTierDialog({ open, tier, onClose, onSave, loading }: EditTierDialogProps) {
  return (
    <Dialog open={open} onOpenChange={(isOpen) => !isOpen && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Edit Interest Rate Tier</DialogTitle>
        </DialogHeader>
        {tier && (
          <TierForm
            idPrefix="edit-tier"
            submitLabel="Save"
            initialValues={{
              amount_from: normalizeDecimal(tier.amount_from),
              amount_to: normalizeDecimal(tier.amount_to),
              fixed_rate: normalizeDecimal(tier.fixed_rate),
              variable_base: normalizeDecimal(tier.variable_base),
            }}
            onSubmit={(payload) => onSave(tier.id, payload)}
            loading={loading}
          />
        )}
      </DialogContent>
    </Dialog>
  )
}
