import { useState } from 'react'
import { AmountInput } from '@/components/shared/AmountInput'
import { Label } from '@/components/ui/label'
import { Button } from '@/components/ui/button'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { useConvertCurrency } from '@/hooks/useExchange'
import { SUPPORTED_CURRENCIES } from '@/lib/constants/banking'
import { amountError } from '@/lib/utils/validation'
import { formatCurrency } from '@/lib/utils/format'

export function ExchangeCalculator() {
  const [amount, setAmount] = useState('')
  const [fromCurrency, setFromCurrency] = useState('RSD')
  const [toCurrency, setToCurrency] = useState('EUR')
  const convert = useConvertCurrency()

  const isSameCurrency = fromCurrency === toCurrency
  const invalidAmount = amount === '' ? null : amountError(amount)

  const handleConvert = () => {
    convert.mutate({ from_currency: fromCurrency, to_currency: toCurrency, amount })
  }

  return (
    <div className="space-y-3">
      <h3 className="font-semibold text-sm">Quick Conversion</h3>
      <div>
        <Label htmlFor="calc-amount">Amount</Label>
        <AmountInput id="calc-amount" value={amount} onChange={(e) => setAmount(e.target.value)} />
        {invalidAmount && <p className="text-sm text-destructive mt-1">{invalidAmount}</p>}
      </div>
      <div className="grid grid-cols-2 gap-2">
        <div>
          <Label>From</Label>
          <Select value={fromCurrency} onValueChange={(v) => setFromCurrency(v ?? 'RSD')}>
            <SelectTrigger>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {SUPPORTED_CURRENCIES.map((c) => (
                <SelectItem key={c} value={c}>
                  {c}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        <div>
          <Label>To</Label>
          <Select value={toCurrency} onValueChange={(v) => setToCurrency(v ?? 'EUR')}>
            <SelectTrigger>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {SUPPORTED_CURRENCIES.map((c) => (
                <SelectItem key={c} value={c}>
                  {c}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
      </div>
      {isSameCurrency && (
        <p className="text-sm text-destructive">Choose two different currencies.</p>
      )}
      <Button
        onClick={handleConvert}
        className="w-full"
        disabled={amount === '' || !!invalidAmount || isSameCurrency || convert.isPending}
      >
        {convert.isPending ? 'Calculating...' : 'Calculate'}
      </Button>
      {convert.data && (
        <p className="text-lg font-bold text-center">
          {formatCurrency(convert.data.converted_amount, convert.data.to_currency)}
        </p>
      )}
    </div>
  )
}
