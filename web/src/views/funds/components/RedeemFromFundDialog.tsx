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
import { Checkbox } from '@/components/ui/checkbox'
import { compareDecimals, truncateDecimal } from '@/lib/utils/decimal'
import { formatCurrency } from '@/lib/utils/format'
import { amountError } from '@/lib/utils/validation'
import type { ClientFundPosition, RedeemPayload } from '@/types/fund'
import type { Account } from '@/types/account'

interface Props {
  open: boolean
  onOpenChange: (open: boolean) => void
  position: ClientFundPosition
  accounts: Account[]
  onSubmit: (payload: RedeemPayload) => void
  loading: boolean
  asBank?: boolean
}

export function RedeemFromFundDialog({
  open,
  onOpenChange,
  position,
  accounts,
  onSubmit,
  loading,
  asBank = false,
}: Props) {
  const [accountId, setAccountId] = useState<number | undefined>(undefined)
  const [amount, setAmount] = useState('')
  const [withdrawAll, setWithdrawAll] = useState(false)

  const handleWithdrawAllChange = (next: boolean) => {
    setWithdrawAll(next)
    if (next) setAmount(truncateDecimal(position.current_value_rsd, 2))
  }

  const problem =
    amount === ''
      ? null
      : (amountError(amount) ??
        (compareDecimals(amount, position.current_value_rsd) > 0
          ? 'Cannot redeem more than the current position value.'
          : null))
  const isValid = accountId !== undefined && amount !== '' && !problem

  const handleSubmit = () => {
    if (!isValid || accountId === undefined) return
    onSubmit({
      // The value of the share can change until the bank gets the request.
      ...(withdrawAll ? { all: true } : { amount_rsd: amount }),
      target_account_id: accountId,
      ...(asBank && { on_behalf_of_type: 'bank' }),
    })
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>Redeem from {position.fund_name}</DialogTitle>
        </DialogHeader>
        <div className="space-y-4 py-2">
          <p className="text-sm text-muted-foreground">
            Current value: <strong>{formatCurrency(position.current_value_rsd, 'RSD')}</strong>
          </p>
          <p className="text-sm text-muted-foreground">
            {asBank
              ? 'Bank redemptions are fee-free.'
              : 'The bank takes its redemption fee from the amount.'}
          </p>
          <div className="flex items-center gap-2">
            <Checkbox
              id="redeem-all"
              checked={withdrawAll}
              onCheckedChange={(v) => handleWithdrawAllChange(Boolean(v))}
            />
            <Label htmlFor="redeem-all">Withdraw full position</Label>
          </div>
          <div>
            <Label htmlFor="redeem-amount">Amount (RSD)</Label>
            <AmountInput
              id="redeem-amount"
              value={amount}
              onChange={(e) => setAmount(e.target.value)}
              disabled={withdrawAll}
              aria-invalid={problem !== null}
            />
            {problem && <p className="text-xs text-destructive mt-1">{problem}</p>}
          </div>
          <div>
            <Label htmlFor="redeem-account">Target account</Label>
            <AccountSelect
              id="redeem-account"
              label="Target account"
              accounts={accounts}
              valueKey="id"
              value={accountId?.toString()}
              onChange={(id) => setAccountId(Number(id))}
            />
          </div>
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          <Button onClick={handleSubmit} disabled={!isValid || loading}>
            {loading ? 'Redeeming...' : 'Redeem'}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
