import { useState } from 'react'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { compareDecimals } from '@/lib/utils/decimal'
import { formatDate, formatPrice, formatShare } from '@/lib/utils/format'
import { OPTION_CURRENCY } from '@/lib/utils/trading'
import type { Option } from '@/types/security'

interface OptionsChainProps {
  /** The options that settle on the selected date. */
  options: Option[]
  sharePrice: string
  settlementDates: string[]
  selectedDate: string
  onDateChange: (date: string) => void
}

const IN_THE_MONEY = 'bg-green-50 dark:bg-green-950'

export function OptionsChain({
  options,
  sharePrice,
  settlementDates,
  selectedDate,
  onDateChange,
}: OptionsChainProps) {
  const [strikeCount, setStrikeCount] = useState(5)

  const strikes = [...new Set(options.map((o) => o.strike_price))].sort(compareDecimals)
  const firstAbove = strikes.findIndex((strike) => compareDecimals(strike, sharePrice) >= 0)
  const middle = firstAbove === -1 ? strikes.length : firstAbove
  const visibleStrikes = strikes.slice(Math.max(0, middle - strikeCount), middle + strikeCount + 1)

  const find = (type: Option['option_type'], strike: string) =>
    options.find((o) => o.option_type === type && o.strike_price === strike)

  return (
    <div>
      <div className="flex flex-wrap items-center gap-4 mb-4">
        <div>
          <Label htmlFor="chain-date">Settlement Date</Label>
          <select
            id="chain-date"
            className="mt-1 border rounded px-2 py-1 text-sm"
            value={selectedDate}
            onChange={(e) => onDateChange(e.target.value)}
          >
            {settlementDates.map((d) => (
              <option key={d} value={d}>
                {formatDate(d)}
              </option>
            ))}
          </select>
        </div>
        <div>
          <Label htmlFor="strike-count">Strikes shown</Label>
          <Input
            id="strike-count"
            type="number"
            min={1}
            value={strikeCount}
            onChange={(e) => setStrikeCount(Math.max(1, Math.trunc(Number(e.target.value)) || 1))}
            className="w-20 mt-1"
          />
        </div>
        <p className="text-sm font-semibold">
          Market Price: {formatPrice(sharePrice, OPTION_CURRENCY)}
        </p>
      </div>

      <Table>
        <TableHeader>
          <TableRow>
            <TableHead colSpan={2} className="text-center border-r">
              Calls
            </TableHead>
            <TableHead className="text-center">Strike</TableHead>
            <TableHead colSpan={2} className="text-center border-l">
              Puts
            </TableHead>
          </TableRow>
          <TableRow>
            <TableHead>Premium</TableHead>
            <TableHead className="border-r">Volatility</TableHead>
            <TableHead className="text-center font-bold">Price</TableHead>
            <TableHead className="border-l">Premium</TableHead>
            <TableHead>Volatility</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {visibleStrikes.map((strike) => {
            const call = find('call', strike)
            const put = find('put', strike)
            const position = compareDecimals(strike, sharePrice)
            const callColor = position < 0 ? IN_THE_MONEY : ''
            const putColor = position > 0 ? IN_THE_MONEY : ''
            return (
              <TableRow key={strike}>
                <TableCell className={callColor}>{formatPrice(call?.premium)}</TableCell>
                <TableCell className={`${callColor} border-r`}>
                  {formatShare(call?.implied_volatility)}
                </TableCell>
                <TableCell className="text-center font-bold">{formatPrice(strike)}</TableCell>
                <TableCell className={`${putColor} border-l`}>
                  {formatPrice(put?.premium)}
                </TableCell>
                <TableCell className={putColor}>{formatShare(put?.implied_volatility)}</TableCell>
              </TableRow>
            )
          })}
        </TableBody>
      </Table>
    </div>
  )
}
