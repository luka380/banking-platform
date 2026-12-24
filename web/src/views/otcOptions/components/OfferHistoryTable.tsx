import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import {
  formatDate,
  formatDateTime,
  formatLabel,
  formatNumber,
  formatPrice,
} from '@/lib/utils/format'
import type { RevisionWithChain } from '@/views/otcOptions/hooks/useOtcOptionsLists'
import type { OtcParty } from '@/views/otcOptions/types'
import { formatActor } from '@/views/otcOptions/lib/actor'

interface Props {
  /** The currency of the strike price and the premium. */
  currency: string
  revisions: RevisionWithChain[]
  /** When provided, revisions authored by this principal render as "You". */
  currentPrincipal?: OtcParty | null
}

function chainBidderLabel(r: RevisionWithChain): string {
  if (r.chain_bidder_name) return r.chain_bidder_name
  if (!r.chain_bidder) return '—'
  return formatActor(r.chain_bidder.owner_type, r.chain_bidder.owner_id)
}

function actorLabel(r: RevisionWithChain, currentPrincipal: OtcParty | null | undefined): string {
  return formatActor(r.action_by_principal_type, r.action_by_principal_id, currentPrincipal, r.mine)
}

export function OfferHistoryTable({ currency, revisions, currentPrincipal }: Props) {
  if (revisions.length === 0) {
    return <p className="text-sm text-muted-foreground">No bids yet.</p>
  }

  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>When</TableHead>
          <TableHead>Bidder</TableHead>
          <TableHead>Action</TableHead>
          <TableHead>By</TableHead>
          <TableHead className="text-right">Quantity</TableHead>
          <TableHead className="text-right">Strike price</TableHead>
          <TableHead className="text-right">Premium</TableHead>
          <TableHead>Settles</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {revisions.map((r) => (
          <TableRow key={`${r.chain_id}-${r.id}`}>
            <TableCell className="text-xs text-muted-foreground">
              {formatDateTime(r.created_at)}
            </TableCell>
            <TableCell className="text-xs">{chainBidderLabel(r)}</TableCell>
            <TableCell className="text-xs font-medium">{formatLabel(r.action)}</TableCell>
            <TableCell className="text-xs">{actorLabel(r, currentPrincipal)}</TableCell>
            <TableCell className="text-right">{formatNumber(r.quantity)}</TableCell>
            <TableCell className="text-right">{formatPrice(r.strike_price, currency)}</TableCell>
            <TableCell className="text-right">{formatPrice(r.premium, currency)}</TableCell>
            <TableCell className="text-xs">{formatDate(r.settlement_date)}</TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}
