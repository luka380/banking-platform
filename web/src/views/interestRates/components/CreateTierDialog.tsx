import type { CreateTierPayload } from '@/types/interestRateTiers'
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { TierForm } from '@/views/interestRates/components/TierForm'

interface CreateTierDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  onSubmit: (data: CreateTierPayload) => void
  loading: boolean
}

export function CreateTierDialog({ open, onOpenChange, onSubmit, loading }: CreateTierDialogProps) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Create Interest Rate Tier</DialogTitle>
        </DialogHeader>
        <TierForm idPrefix="tier" submitLabel="Create" onSubmit={onSubmit} loading={loading} />
      </DialogContent>
    </Dialog>
  )
}
