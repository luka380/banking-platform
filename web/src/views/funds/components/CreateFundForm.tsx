import { useState } from 'react'
import { AmountInput } from '@/components/shared/AmountInput'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Button } from '@/components/ui/button'
import { compareDecimals } from '@/lib/utils/decimal'
import { amountError, amountSchema } from '@/lib/utils/validation'
import type { CreateFundPayload } from '@/types/fund'

interface CreateFundFormProps {
  onSubmit: (payload: CreateFundPayload) => void
  submitting: boolean
}

const MAX_MINIMUM_RSD = '10000000'

export function CreateFundForm({ onSubmit, submitting }: CreateFundFormProps) {
  const [name, setName] = useState('')
  const [description, setDescription] = useState('')
  const [minimum, setMinimum] = useState('')
  const [touched, setTouched] = useState(false)

  const nameProblem = name.trim() ? null : 'Name is required.'
  const minimumProblem =
    minimum === ''
      ? null
      : (amountError(minimum, amountSchema) ??
        (compareDecimals(minimum, MAX_MINIMUM_RSD) > 0
          ? 'Minimum contribution cannot exceed 10,000,000 RSD.'
          : null))
  const nameError = touched ? nameProblem : null
  const minimumError = touched ? minimumProblem : null

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault()
    setTouched(true)
    if (nameProblem || minimumProblem) return
    const payload: CreateFundPayload = { name: name.trim() }
    if (description.trim()) payload.description = description.trim()
    if (minimum) payload.minimum_contribution_rsd = minimum
    onSubmit(payload)
  }

  return (
    <form onSubmit={handleSubmit} className="space-y-4 max-w-lg">
      <div>
        <Label htmlFor="fund-name">Name</Label>
        <Input
          id="fund-name"
          value={name}
          onChange={(e) => setName(e.target.value)}
          aria-invalid={Boolean(nameError)}
        />
        {nameError && <p className="text-xs text-destructive mt-1">{nameError}</p>}
      </div>
      <div>
        <Label htmlFor="fund-description">Description</Label>
        <Input
          id="fund-description"
          value={description}
          onChange={(e) => setDescription(e.target.value)}
        />
      </div>
      <div>
        <Label htmlFor="fund-minimum">Minimum contribution (RSD)</Label>
        <AmountInput
          id="fund-minimum"
          value={minimum}
          onChange={(e) => setMinimum(e.target.value)}
          aria-invalid={Boolean(minimumError)}
        />
        {minimumError && <p className="text-xs text-destructive mt-1">{minimumError}</p>}
      </div>
      <Button type="submit" disabled={submitting}>
        {submitting ? 'Creating...' : 'Create fund'}
      </Button>
    </form>
  )
}
