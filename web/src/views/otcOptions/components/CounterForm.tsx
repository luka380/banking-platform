import { useState } from 'react'
import { Button } from '@/components/ui/button'
import { OtcTermsFields } from '@/views/otcOptions/components/OtcTermsFields'
import { areTermsValid, toTerms } from '@/views/otcOptions/lib/terms'
import type { CounterNegotiationPayload, OtcNegotiation } from '@/views/otcOptions/types'

interface CounterFormProps {
  idPrefix: string
  negotiation: OtcNegotiation
  currency: string
  submitting: boolean
  onCancel: () => void
  onSubmit: (payload: CounterNegotiationPayload) => void
}

/** Answers the other side with different terms, starting from the current ones. */
export function CounterForm({
  idPrefix,
  negotiation,
  currency,
  submitting,
  onCancel,
  onSubmit,
}: CounterFormProps) {
  const [terms, setTerms] = useState(() => toTerms(negotiation))
  return (
    <div className="space-y-2 py-2">
      <OtcTermsFields idPrefix={idPrefix} terms={terms} onChange={setTerms} currency={currency} />
      <div className="flex justify-end gap-2">
        <Button size="sm" variant="ghost" onClick={onCancel}>
          Cancel
        </Button>
        <Button
          size="sm"
          disabled={!areTermsValid(terms) || submitting}
          onClick={() => onSubmit(terms)}
        >
          {submitting ? 'Sending…' : 'Send counteroffer'}
        </Button>
      </div>
    </div>
  )
}
