import { useState } from 'react'
import { AmountField } from '@/components/shared/AmountField'
import { Button } from '@/components/ui/button'
import { DialogFooter } from '@/components/ui/dialog'
import { toJsonNumber } from '@/lib/api/amount'
import { compareDecimals } from '@/lib/utils/decimal'
import { amountError, amountSchema, isAmount, rateSchema } from '@/lib/utils/validation'
import type { CreateTierPayload } from '@/types/interestRateTiers'

type TierValues = Record<keyof CreateTierPayload, string>

const NEW_TIER: TierValues = { amount_from: '', amount_to: '', fixed_rate: '', variable_base: '' }

interface TierFormProps {
  /** Keeps the ids of the fields apart when two dialogs are on the page. */
  idPrefix: string
  initialValues?: TierValues
  submitLabel: string
  onSubmit: (payload: CreateTierPayload) => void
  loading: boolean
}

export function TierForm({
  idPrefix,
  initialValues = NEW_TIER,
  submitLabel,
  onSubmit,
  loading,
}: TierFormProps) {
  const [values, setValues] = useState(initialValues)
  const set = (key: keyof TierValues) => (value: string) =>
    setValues((current) => ({ ...current, [key]: value }))

  const from = values.amount_from || '0'
  const to = values.amount_to || '0'
  const isOrdered =
    !isAmount(from) ||
    !isAmount(to) ||
    compareDecimals(to, '0') === 0 ||
    compareDecimals(to, from) > 0
  const isValid =
    isOrdered &&
    [from, to].every((value) => amountError(value, amountSchema) === null) &&
    [values.fixed_rate, values.variable_base].every((v) => amountError(v, rateSchema) === null)

  return (
    <>
      <div className="flex flex-col gap-4 py-2">
        <AmountField
          id={`${idPrefix}-amount-from`}
          label="Amount From (RSD)"
          value={values.amount_from}
          onChange={set('amount_from')}
        />
        <AmountField
          id={`${idPrefix}-amount-to`}
          label="Amount To (RSD), empty for no upper end"
          value={values.amount_to}
          onChange={set('amount_to')}
        />
        {!isOrdered && (
          <p role="alert" className="text-sm text-destructive">
            The upper end must be greater than the lower end.
          </p>
        )}
        <AmountField
          id={`${idPrefix}-fixed-rate`}
          label="Fixed Rate (%)"
          value={values.fixed_rate}
          onChange={set('fixed_rate')}
          schema={rateSchema}
        />
        <AmountField
          id={`${idPrefix}-variable-base`}
          label="Variable Base (%)"
          value={values.variable_base}
          onChange={set('variable_base')}
          schema={rateSchema}
        />
      </div>
      <DialogFooter>
        <Button
          onClick={() =>
            onSubmit({
              amount_from: toJsonNumber(from),
              amount_to: toJsonNumber(to),
              fixed_rate: toJsonNumber(values.fixed_rate),
              variable_base: toJsonNumber(values.variable_base),
            })
          }
          disabled={!isValid || loading}
        >
          {loading ? 'Saving...' : submitLabel}
        </Button>
      </DialogFooter>
    </>
  )
}
