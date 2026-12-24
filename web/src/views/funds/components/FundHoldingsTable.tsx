import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { formatDate, formatNumber, formatRsd } from '@/lib/utils/format'
import type { FundHolding } from '@/types/fund'

interface FundHoldingsTableProps {
  holdings: FundHolding[] | null
}

export function FundHoldingsTable({ holdings }: FundHoldingsTableProps) {
  if (!holdings || holdings.length === 0) {
    return <p className="text-sm text-muted-foreground">This fund holds no securities yet.</p>
  }
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Ticker</TableHead>
          <TableHead className="text-right">Quantity</TableHead>
          <TableHead className="text-right">Avg price</TableHead>
          <TableHead className="text-right">Current price</TableHead>
          <TableHead className="text-right">Current value</TableHead>
          <TableHead>Acquired</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {holdings.map((h) => (
          <TableRow key={`${h.security_id}-${h.acquired_at}`}>
            <TableCell className="font-mono font-semibold">{h.ticker}</TableCell>
            <TableCell className="text-right">{formatNumber(h.quantity)}</TableCell>
            <TableCell className="text-right">{formatRsd(h.average_price_rsd)}</TableCell>
            <TableCell className="text-right">{formatRsd(h.current_price_rsd)}</TableCell>
            <TableCell className="text-right">{formatRsd(h.current_value_rsd)}</TableCell>
            <TableCell>{formatDate(h.acquired_at)}</TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}
