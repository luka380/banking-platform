import { useState } from 'react'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogFooter,
} from '@/components/ui/dialog'
import { AccountSelect } from '@/components/shared/AccountSelect'
import { AmountInput } from '@/components/shared/AmountInput'
import { Label } from '@/components/ui/label'
import { Button } from '@/components/ui/button'
import type { Fund, InvestPayload } from '@/types/fund'
import type { Account } from '@/types/account'
import { compareDecimals, isDecimal } from '@/lib/utils/decimal'
import { formatCurrency } from '@/lib/utils/format'
import { amountError } from '@/lib/utils/validation'

interface Props {
  open: boolean
  onOpenChange: (open: boolean) => void
  fund: Fund
  accounts: Account[]
  onSubmit: (payload: InvestPayload) => void
  loading: boolean
  /** When true, the page is mounted by an employee acting on behalf of the bank. */
  asBank?: boolean
}

export function InvestInFundDialog({
  open,
  onOpenChange,
  fund,
  accounts,
  onSubmit,
  loading,
  asBank = false,
}: Props) {
  const [accountId, setAccountId] = useState<number | undefined>(undefined)
  const [amount, setAmount] = useState('')

  const account = accounts.find((a) => a.id === accountId)
  const currency = account?.currency_code
  // The minimum is in dinars. The bank converts a payment from another account and checks it.
  const minimum = isDecimal(fund.minimum_contribution_rsd) ? fund.minimum_contribution_rsd : '0'
  const hasMinimum = compareDecimals(minimum, '0') > 0

  const amountProblem = (): string | null => {
    const problem = amountError(amount)
    if (problem || !account) return problem
    if (currency === 'RSD' && compareDecimals(amount, minimum) < 0) {
      return `Minimum contribution is ${formatCurrency(minimum, 'RSD')}.`
    }
    return compareDecimals(amount, account.available_balance) > 0
      ? `Insufficient balance. Available: ${formatCurrency(account.available_balance, account.currency_code)}.`
      : null
  }
  const problem = amount === '' ? null : amountProblem()
  const isValid = account !== undefined && amount !== '' && !problem

  const handleSubmit = () => {
    if (!isValid || !account) return
    const payload: InvestPayload = {
      source_account_id: account.id,
      amount,
      currency: account.currency_code,
    }
    if (asBank) payload.on_behalf_of_type = 'bank'
    onSubmit(payload)
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>Invest in {fund.name}</DialogTitle>
        </DialogHeader>
        <div className="space-y-4 py-2">
          {hasMinimum && (
            <p className="text-sm text-muted-foreground">
              Minimum: <strong>{formatCurrency(minimum, 'RSD')}</strong>
              {currency && currency !== 'RSD' && ` or the same value in ${currency}`}
            </p>
          )}
          <div>
            <Label htmlFor="invest-account">Source account</Label>
            <AccountSelect
              id="invest-account"
              label="Source account"
              accounts={accounts}
              valueKey="id"
              value={accountId?.toString()}
              onChange={(id) => setAccountId(Number(id))}
            />
          </div>
          <div>
            <Label htmlFor="invest-amount">Amount{currency && ` (${currency})`}</Label>
            <AmountInput
              id="invest-amount"
              value={amount}
              onChange={(e) => setAmount(e.target.value)}
              aria-invalid={problem !== null}
            />
            {problem && <p className="text-xs text-destructive mt-1">{problem}</p>}
          </div>
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          <Button onClick={handleSubmit} disabled={!isValid || loading}>
            {loading ? 'Investing...' : 'Invest'}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
