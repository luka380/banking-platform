import type { z } from 'zod'
import { AmountInput } from '@/components/shared/AmountInput'
import { FieldError } from '@/components/shared/FieldError'
import { Label } from '@/components/ui/label'
import { amountError, amountSchema } from '@/lib/utils/validation'

interface AmountFieldProps {
  id: string
  label: string
  value: string
  onChange: (value: string) => void
  /** Which numbers are allowed; the default is zero or more, with at most two decimals. */
  schema?: z.ZodType
}

/** A labelled field for an amount or a rate, with the reason under it when it is wrong. */
export function AmountField({
  id,
  label,
  value,
  onChange,
  schema = amountSchema,
}: AmountFieldProps) {
  const error = value === '' ? null : amountError(value, schema)
  return (
    <div className="flex flex-col gap-2">
      <Label htmlFor={id}>{label}</Label>
      <AmountInput
        id={id}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        aria-invalid={error !== null}
      />
      <FieldError message={error} />
    </div>
  )
}
