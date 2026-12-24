import type { ReactNode } from 'react'
import { AmountInput } from '@/components/shared/AmountInput'
import { FieldError } from '@/components/shared/FieldError'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { isPositive, type OtcTerms } from '@/views/otcOptions/lib/terms'

interface OtcTermsFieldsProps {
  idPrefix: string
  terms: OtcTerms
  onChange: (terms: OtcTerms) => void
  currency: string
  /** The earliest settlement date, as YYYY-MM-DD. */
  minDate?: string
  premiumHelp?: ReactNode
}

/** Quantity, strike price, premium and settlement date of a bid or a counteroffer. */
export function OtcTermsFields({
  idPrefix,
  terms,
  onChange,
  currency,
  minDate,
  premiumHelp,
}: OtcTermsFieldsProps) {
  const unit = currency ? ` (${currency})` : ''
  const numberField = (key: 'quantity' | 'strike_price' | 'premium', id: string, label: string) => {
    const isWrong = terms[key] !== '' && !isPositive(terms[key])
    return (
      <div>
        <Label htmlFor={`${idPrefix}-${id}`}>{label}</Label>
        <AmountInput
          id={`${idPrefix}-${id}`}
          value={terms[key]}
          onChange={(e) => onChange({ ...terms, [key]: e.target.value })}
          aria-invalid={isWrong}
        />
        <FieldError message={isWrong ? 'Enter a number greater than 0' : null} />
        {key === 'premium' && premiumHelp}
      </div>
    )
  }

  return (
    <div className="grid gap-3 min-[420px]:grid-cols-2">
      {numberField('quantity', 'qty', 'Quantity')}
      {numberField('strike_price', 'strike', `Strike price${unit}`)}
      {numberField('premium', 'premium', `Premium${unit}`)}
      <div>
        <Label htmlFor={`${idPrefix}-settlement`}>Settlement date</Label>
        <Input
          id={`${idPrefix}-settlement`}
          type="date"
          min={minDate}
          value={terms.settlement_date}
          onChange={(e) => onChange({ ...terms, settlement_date: e.target.value })}
        />
      </div>
    </div>
  )
}
