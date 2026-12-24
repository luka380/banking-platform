import { Link } from 'react-router-dom'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { Button } from '@/components/ui/button'
import { OtcOptionStatusBadge } from '@/views/otcContracts/components/OtcOptionStatusBadge'
import { formatDate, formatNumber, formatPrice } from '@/lib/utils/format'
import type { OptionContract } from '@/types/otcOption'

interface Props {
  contracts: OptionContract[]
  onExercise: (contract: OptionContract) => void
}

export function OtcContractsTable({ contracts, onExercise }: Props) {
  if (contracts.length === 0) {
    return <p className="text-muted-foreground">No contracts.</p>
  }
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Contract</TableHead>
          <TableHead>Stock</TableHead>
          <TableHead className="text-right">Quantity</TableHead>
          <TableHead className="text-right">Strike price</TableHead>
          <TableHead className="text-right">Premium</TableHead>
          <TableHead>Settlement</TableHead>
          <TableHead>Status</TableHead>
          <TableHead className="text-right">Actions</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {contracts.map((c) => (
          <TableRow key={c.id}>
            <TableCell className="font-medium">
              <Link to={`/otc/contracts/${c.id}`} className="hover:underline">
                {c.id}
              </Link>
            </TableCell>
            <TableCell>{c.ticker}</TableCell>
            <TableCell className="text-right">{formatNumber(c.quantity)}</TableCell>
            <TableCell className="text-right">
              {formatPrice(c.strike_price, c.strike_currency)}
            </TableCell>
            <TableCell className="text-right">
              {formatPrice(c.premium, c.strike_currency)}
            </TableCell>
            <TableCell>{formatDate(c.settlement_date)}</TableCell>
            <TableCell>
              <OtcOptionStatusBadge status={c.status} />
            </TableCell>
            <TableCell className="text-right">
              {/* Only the buyer/holder may exercise (me_owner). The seller/writer
                  gets no button — the backend 404s their attempt. */}
              {c.status === 'ACTIVE' && c.me_owner ? (
                <Button size="sm" onClick={() => onExercise(c)}>
                  Exercise
                </Button>
              ) : (
                <span className="text-muted-foreground">—</span>
              )}
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}
