import { useMemo, useState } from 'react'
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Label } from '@/components/ui/label'
import { Button } from '@/components/ui/button'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { AccountSelect } from '@/components/shared/AccountSelect'
import { AmountInput } from '@/components/shared/AmountInput'
import { FieldError } from '@/components/shared/FieldError'
import { formatNumber } from '@/lib/utils/format'
import { isPositive } from '@/views/otcOptions/lib/terms'
import type { Account } from '@/types/account'
import type { CreateOtcOptionPayload, OtcOptionDirection } from '@/views/otcOptions/types'
import { useMyStockHoldings, useStockCatalog } from '@/views/otcOptions/hooks/useTickerPickers'

interface Props {
  open: boolean
  onOpenChange: (open: boolean) => void
  accounts: Account[]
  submitting: boolean
  onSubmit: (payload: CreateOtcOptionPayload) => void
}

export function CreateOtcOptionDialog({
  open,
  onOpenChange,
  accounts,
  submitting,
  onSubmit,
}: Props) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>New option offer</DialogTitle>
        </DialogHeader>
        {open && (
          <CreateOtcOptionForm
            accounts={accounts}
            submitting={submitting}
            onCancel={() => onOpenChange(false)}
            onSubmit={onSubmit}
          />
        )}
      </DialogContent>
    </Dialog>
  )
}

interface TickerOption {
  value: string
  label: string
}

function CreateOtcOptionForm({
  accounts,
  submitting,
  onCancel,
  onSubmit,
}: {
  accounts: Account[]
  submitting: boolean
  onCancel: () => void
  onSubmit: (payload: CreateOtcOptionPayload) => void
}) {
  const [direction, setDirection] = useState<OtcOptionDirection>('sell_initiated')
  const [ticker, setTicker] = useState('')
  const [quantity, setQuantity] = useState('')
  const [accountId, setAccountId] = useState<number | undefined>(accounts[0]?.id)

  const isSell = direction === 'sell_initiated'
  const holdingsQ = useMyStockHoldings(isSell)
  const catalogQ = useStockCatalog(!isSell)

  const tickerOptions: TickerOption[] = useMemo(() => {
    if (isSell) {
      // Picker sources stock positions from the unified portfolio (spec §48.1).
      const seen = new Set<string>()
      const out: TickerOption[] = []
      for (const p of holdingsQ.data?.securities.positions ?? []) {
        if (p.asset_type !== 'stock') continue
        if (p.quantity <= 0) continue
        if (seen.has(p.symbol)) continue
        seen.add(p.symbol)
        out.push({
          value: p.symbol,
          label: `${p.symbol} (you hold ${formatNumber(p.quantity)})`,
        })
      }
      return out
    }
    return (catalogQ.data?.stocks ?? []).map((s) => ({
      value: s.ticker,
      label: `${s.ticker} — ${s.name}`,
    }))
  }, [isSell, holdingsQ.data, catalogQ.data])

  const tickerLoading = isSell ? holdingsQ.isLoading : catalogQ.isLoading
  const tickerEmpty = !tickerLoading && tickerOptions.length === 0

  const handleDirectionChange = (next: OtcOptionDirection) => {
    setDirection(next)
    setTicker('') // the previous picker source no longer applies
  }

  const isValid = ticker !== '' && isPositive(quantity.trim()) && accountId != null

  return (
    <>
      <div className="space-y-3 py-2">
        <div>
          <Label htmlFor="new-direction">Direction</Label>
          <Select
            value={direction}
            onValueChange={(v) => handleDirectionChange(v as OtcOptionDirection)}
          >
            <SelectTrigger id="new-direction" className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="sell_initiated">Sell: I offer my shares</SelectItem>
              <SelectItem value="buy_initiated">Buy: I want shares</SelectItem>
            </SelectContent>
          </Select>
        </div>
        <div>
          <Label htmlFor="new-ticker">Stock</Label>
          <Select
            value={ticker}
            onValueChange={(v) => setTicker(v ?? '')}
            disabled={tickerLoading || tickerEmpty}
          >
            <SelectTrigger id="new-ticker" className="w-full">
              <SelectValue
                placeholder={
                  tickerLoading
                    ? 'Loading…'
                    : tickerEmpty
                      ? isSell
                        ? 'You hold no stocks to sell options on'
                        : 'No stocks available'
                      : 'Select a stock'
                }
              />
            </SelectTrigger>
            <SelectContent>
              {tickerOptions.map((o) => (
                <SelectItem key={o.value} value={o.value}>
                  {o.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          {isSell && !tickerLoading && !tickerEmpty && (
            <p className="text-xs text-muted-foreground mt-1">
              You can offer only the stocks that you hold.
            </p>
          )}
        </div>
        <div>
          <Label htmlFor="new-qty">Quantity</Label>
          <AmountInput
            id="new-qty"
            value={quantity}
            onChange={(e) => setQuantity(e.target.value)}
          />
          <FieldError
            message={
              quantity !== '' && !isPositive(quantity.trim())
                ? 'Enter a number greater than 0'
                : null
            }
          />
        </div>
        <div>
          <Label htmlFor="new-account">Settlement account</Label>
          <AccountSelect
            id="new-account"
            label="Settlement account"
            accounts={accounts}
            valueKey="id"
            value={accountId?.toString()}
            onChange={(id) => setAccountId(Number(id))}
          />
        </div>
      </div>
      <DialogFooter>
        <Button variant="outline" onClick={onCancel}>
          Cancel
        </Button>
        <Button
          disabled={!isValid || submitting}
          onClick={() => {
            if (!isValid) return
            onSubmit({
              direction,
              ticker,
              quantity: quantity.trim(),
              account_id: accountId!,
            })
          }}
        >
          {submitting ? 'Publishing…' : 'Publish offer'}
        </Button>
      </DialogFooter>
    </>
  )
}
