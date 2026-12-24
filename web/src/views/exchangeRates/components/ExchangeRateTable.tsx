import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { formatPrice } from '@/lib/utils/format'
import type { ExchangeRate } from '@/types/exchange'
import { hoverLift, rowEnter } from '@/views/shared'

interface ExchangeRateTableProps {
  rates: ExchangeRate[]
}

export function ExchangeRateTable({ rates }: ExchangeRateTableProps) {
  if (rates.length === 0) {
    return <p className="text-muted-foreground">No exchange rate data available.</p>
  }

  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Currency</TableHead>
          <TableHead className="text-right">Buy Rate</TableHead>
          <TableHead className="text-right">Sell Rate</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {rates.map((rate) => (
          <TableRow key={rate.from_currency} className={`${hoverLift} ${rowEnter}`}>
            <TableCell className="font-medium">{rate.from_currency}</TableCell>
            <TableCell className="text-right">
              {formatPrice(rate.buy_rate, rate.to_currency)}
            </TableCell>
            <TableCell className="text-right">
              {formatPrice(rate.sell_rate, rate.to_currency)}
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}
