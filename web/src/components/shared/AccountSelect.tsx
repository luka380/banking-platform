import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { formatAccountNumber, formatAccountOption, formatCurrency } from '@/lib/utils/format'
import type { Account } from '@/types/account'

interface AccountSelectProps {
  id?: string
  /** Name for screen readers. */
  label: string
  accounts: Account[]
  /** Which field of the account `value` holds. */
  valueKey?: 'account_number' | 'id'
  value: string | undefined
  onChange: (value: string) => void
  placeholder?: string
  disabled?: boolean
}

/** Picks one of the accounts. Every account is shown with its name, number and balance. */
export function AccountSelect({
  id,
  label,
  accounts,
  valueKey = 'account_number',
  value,
  onChange,
  placeholder = 'Select account',
  disabled,
}: AccountSelectProps) {
  const selected = accounts.find((a) => String(a[valueKey]) === value)
  return (
    <Select
      value={selected ? String(selected[valueKey]) : ''}
      onValueChange={(next) => next && onChange(next)}
      disabled={disabled}
    >
      <SelectTrigger
        id={id}
        aria-label={label}
        className="w-full whitespace-normal data-[size=default]:h-auto data-[size=default]:min-h-8"
      >
        <SelectValue placeholder={placeholder} className="line-clamp-none">
          {selected ? formatAccountOption(selected) : null}
        </SelectValue>
      </SelectTrigger>
      <SelectContent>
        {accounts.map((account) => (
          <SelectItem key={account.id} value={String(account[valueKey])}>
            <span className="flex flex-col">
              <span>{account.account_name || formatAccountNumber(account.account_number)}</span>
              <span className="text-xs text-muted-foreground">
                {account.account_name && `${formatAccountNumber(account.account_number)} · `}
                {formatCurrency(account.available_balance, account.currency_code)}
              </span>
            </span>
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}
