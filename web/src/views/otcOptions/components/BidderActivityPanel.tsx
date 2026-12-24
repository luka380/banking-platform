import { useMemo, useState } from 'react'
import { ArrowLeft } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { formatDate, formatLabel, formatNumber, formatPrice } from '@/lib/utils/format'
import { CounterForm } from '@/views/otcOptions/components/CounterForm'
import type { Account } from '@/types/account'
import type {
  CounterNegotiationPayload,
  OtcNegotiation,
  OtcOptionRow,
  OtcParty,
} from '@/views/otcOptions/types'
import {
  useAcceptNegotiation,
  useCounterNegotiation,
  useWithdrawNegotiation,
} from '@/views/otcOptions/hooks/useOtcOptionMutations'
import {
  useAllMyOtcNegotiations,
  useOtcNegotiationRevisions,
} from '@/views/otcOptions/hooks/useOtcOptionsLists'
import { NegotiationRevisionsTable } from '@/views/otcOptions/components/NegotiationRevisionsTable'
import { isNegotiationActive } from '@/views/otcOptions/lib/negotiationStatus'
import { hasOwnNegotiationChain } from '@/views/otcOptions/lib/myNegotiation'
import { resolveListingId } from '@/views/otcOptions/lib/listingId'
import { counterpartyAuthoredLatestRevision } from '@/views/otcOptions/lib/chainTurn'

interface Props {
  offer: OtcOptionRow
  accounts: Account[]
  currentBidder: OtcParty
  onBack: () => void
  onPlaceBid: (offer: OtcOptionRow) => void
}

export function BidderActivityPanel({ offer, accounts, currentBidder, onBack, onPlaceBid }: Props) {
  const offerId = resolveListingId(offer)
  // Source the bidder's own chain from the caller-scoped endpoint so the
  // bidder page never reads competitors' chains via /otc/options/:id/...
  // The /me/... response is already filtered to chains the caller is a party
  // to; we just narrow to this listing.
  const { data, isLoading, error } = useAllMyOtcNegotiations()
  const counter = useCounterNegotiation(offerId)
  const withdraw = useWithdrawNegotiation(offerId)
  const accept = useAcceptNegotiation(offerId)

  const myChain: OtcNegotiation | undefined = useMemo(() => {
    if (!data?.negotiations) return undefined
    // Primary: use the offer's my_negotiation_id — the direct bidder-chain id
    // returned by the discovery feed (spec §47.2). For remote offers the
    // parent_offer_id on the mirror row is the seller-bank's id (not our local
    // surrogate), so we can't rely on that fallback alone.
    if (hasOwnNegotiationChain(offer.my_negotiation_id)) {
      const negotiationId = Number(offer.my_negotiation_id)
      return data.negotiations.find((n) => n.id === negotiationId)
    }
    return data.negotiations.find((n) => Number(n.parent_offer_id ?? n.offer_id ?? 0) === offerId)
  }, [data, offer.my_negotiation_id, offerId])

  return (
    <div className="space-y-4">
      <div className="flex items-center justify-between gap-3 flex-wrap">
        <div className="flex items-center gap-2 min-w-0">
          <Button variant="ghost" size="sm" onClick={onBack}>
            <ArrowLeft className="h-4 w-4 mr-1" />
            Back
          </Button>
          <div className="min-w-0">
            <h2 className="text-xl font-semibold truncate">
              {offer.ticker} · offer {offerId}
            </h2>
            <p className="text-xs text-muted-foreground">
              {offer.direction === 'sell_initiated' ? 'Sell offer' : 'Buy offer'} ·{' '}
              {offer.kind === 'remote' ? `Bank ${offer.bank_code}` : 'This bank'} ·{' '}
              {offer.active_chains_count ?? 0} bidder
              {offer.active_chains_count === 1 ? '' : 's'}
            </p>
          </div>
        </div>
      </div>

      <Card>
        <CardHeader>
          <CardTitle className="text-base">The offer</CardTitle>
        </CardHeader>
        <CardContent className="text-sm space-y-1">
          <Row label="Quantity" value={formatNumber(offer.amount)} />
          <Row
            label="Strike price"
            value={formatPrice(offer.strike_price, offer.strike_currency)}
          />
          <Row label="Premium" value={formatPrice(offer.premium, offer.premium_currency)} />
          <Row label="Settlement" value={formatDate(offer.settlement_date)} />
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="text-base">Your bidding history</CardTitle>
        </CardHeader>
        <CardContent className="text-sm">
          {isLoading && <p className="text-muted-foreground">Loading…</p>}
          {error && <p className="text-destructive">Could not load your bids.</p>}
          {!isLoading && !error && !myChain && (
            <div className="space-y-3">
              <p className="text-muted-foreground">You haven't placed a bid on this offer yet.</p>
              <Button size="sm" onClick={() => onPlaceBid(offer)}>
                Place bid
              </Button>
            </div>
          )}
          {!isLoading && !error && myChain && (
            <YourChainBody
              chain={myChain}
              currency={offer.strike_currency}
              currentBidder={currentBidder}
              accounts={accounts}
              counterPending={counter.isPending}
              withdrawPending={withdraw.isPending}
              acceptPending={accept.isPending}
              onCounter={(payload) => counter.mutate({ negotiationId: myChain.id, payload })}
              onWithdraw={() => withdraw.mutate(myChain.id, { onSuccess: onBack })}
              onAccept={(acceptorAccountId) =>
                accept.mutate({
                  negotiationId: myChain.id,
                  payload: { acceptor_account_id: acceptorAccountId },
                })
              }
            />
          )}
        </CardContent>
      </Card>
    </div>
  )
}

function Row({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex justify-between gap-2">
      <span className="text-muted-foreground">{label}</span>
      <span className="font-medium text-right break-words">{value}</span>
    </div>
  )
}

function YourChainBody({
  chain,
  currency,
  currentBidder,
  accounts,
  counterPending,
  withdrawPending,
  acceptPending,
  onCounter,
  onWithdraw,
  onAccept,
}: {
  chain: OtcNegotiation
  currency: string
  currentBidder: OtcParty
  accounts: Account[]
  counterPending: boolean
  withdrawPending: boolean
  acceptPending: boolean
  onCounter: (payload: CounterNegotiationPayload) => void
  onWithdraw: () => void
  onAccept: (acceptorAccountId: number) => void
}) {
  const [showCounterForm, setShowCounterForm] = useState(false)
  const isTerminal = !isNegotiationActive(chain.status)
  const revisionsQ = useOtcNegotiationRevisions(chain.id)
  // Turn from the chain's latest revision via the per-caller `mine` flag
  // (identity-robust): the bidder may act when the OWNER moved last.
  const ownerMovedLast = counterpartyAuthoredLatestRevision(revisionsQ.data?.revisions ?? [])
  const myTurn = !isTerminal && ownerMovedLast === true
  const whoseTurn: 'you' | 'owner' | null =
    ownerMovedLast === true ? 'you' : ownerMovedLast === false ? 'owner' : null

  return (
    <div className="space-y-3">
      <div className="space-y-1">
        <Row label="Status" value={formatLabel(chain.status)} />
        {whoseTurn && (
          <Row
            label="Waiting for"
            value={whoseTurn === 'you' ? 'You: the owner sent a counteroffer' : 'The owner'}
          />
        )}
      </div>

      <div className="border-t pt-3">
        {revisionsQ.isLoading && <p className="text-muted-foreground">Loading history…</p>}
        {revisionsQ.error && <p className="text-destructive">Could not load the history.</p>}
        {!revisionsQ.isLoading && !revisionsQ.error && (
          <NegotiationRevisionsTable
            currency={currency}
            revisions={revisionsQ.data?.revisions ?? []}
            currentPrincipal={currentBidder}
            accept={myTurn ? { accounts, pending: acceptPending, onAccept } : undefined}
          />
        )}
      </div>

      {!isTerminal && !showCounterForm && (
        <div className="space-y-2 pt-1">
          {ownerMovedLast === false && (
            <p className="text-xs text-muted-foreground">
              Waiting for the owner. You can accept or send a counteroffer after the answer.
            </p>
          )}
          <div className="flex gap-2">
            {myTurn && (
              <Button
                size="sm"
                variant="secondary"
                onClick={() => setShowCounterForm(true)}
                disabled={counterPending}
              >
                Counteroffer
              </Button>
            )}
            <Button size="sm" variant="destructive" onClick={onWithdraw} disabled={withdrawPending}>
              {withdrawPending ? 'Withdrawing…' : 'Withdraw'}
            </Button>
          </div>
        </div>
      )}

      {!isTerminal && showCounterForm && (
        <CounterForm
          idPrefix="bidder-counter"
          negotiation={chain}
          currency={currency}
          submitting={counterPending}
          onCancel={() => setShowCounterForm(false)}
          onSubmit={(payload) => {
            onCounter(payload)
            setShowCounterForm(false)
          }}
        />
      )}
    </div>
  )
}
