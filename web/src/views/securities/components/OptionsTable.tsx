import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { Button } from '@/components/ui/button'
import { Badge } from '@/components/ui/badge'
import { formatDate, formatPrice, formatShare } from '@/lib/utils/format'
import { OPTION_CURRENCY } from '@/lib/utils/trading'
import type { Option } from '@/types/security'
import { hoverLift, rowEnter } from '@/views/shared'
import { WatchlistButton } from '@/views/securities/components/WatchlistButton'

interface OptionsTableProps {
  options: Option[]
  onRowClick: (id: number) => void
  onBuy: (option: Option) => void
  watchlistIds?: Set<number>
  onOpenWatchlist?: (listingId: number, ticker: string) => void
}

export function OptionsTable({
  options,
  onRowClick,
  onBuy,
  watchlistIds,
  onOpenWatchlist,
}: OptionsTableProps) {
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Ticker</TableHead>
          <TableHead>Type</TableHead>
          <TableHead>Strike Price</TableHead>
          <TableHead>Premium</TableHead>
          <TableHead>Settlement Date</TableHead>
          <TableHead>Implied Volatility</TableHead>
          <TableHead>Actions</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {options.map((option) => (
          <TableRow
            key={option.id}
            className={`${hoverLift} ${rowEnter}`}
            onClick={() => onRowClick(option.id)}
          >
            <TableCell className="font-mono font-semibold">{option.ticker}</TableCell>
            <TableCell>
              <Badge variant={option.option_type === 'call' ? 'default' : 'secondary'}>
                {option.option_type === 'call' ? 'Call' : 'Put'}
              </Badge>
            </TableCell>
            <TableCell>{formatPrice(option.strike_price, OPTION_CURRENCY)}</TableCell>
            <TableCell>{formatPrice(option.premium, OPTION_CURRENCY)}</TableCell>
            <TableCell>{formatDate(option.settlement_date)}</TableCell>
            <TableCell>{formatShare(option.implied_volatility)}</TableCell>
            <TableCell>
              <div className="flex gap-2">
                <Button
                  size="sm"
                  onClick={(e) => {
                    e.stopPropagation()
                    onBuy(option)
                  }}
                >
                  Buy
                </Button>
                {onOpenWatchlist && option.listing_id !== undefined && (
                  <WatchlistButton
                    listingId={option.listing_id}
                    ticker={option.ticker}
                    inWatchlist={watchlistIds?.has(option.listing_id) ?? false}
                    onOpen={onOpenWatchlist}
                  />
                )}
              </div>
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}
