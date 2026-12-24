import { Fragment, useState } from 'react'
import { ArrowLeft } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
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
import { AccountSelect } from '@/components/shared/AccountSelect'
import { normalizeDecimal } from '@/lib/utils/decimal'
import { formatDate, formatLabel, formatNumber, formatPrice } from '@/lib/utils/format'
import { CounterForm } from '@/views/otcOptions/components/CounterForm'
import { formatActor } from '@/views/otcOptions/lib/actor'
import { isPositive } from '@/views/otcOptions/lib/terms'
import type { Account } from '@/types/account'
import type {
  OtcNegotiation,
  OtcOptionRow,
  OtcParty,
  CounterNegotiationPayload,
} from '@/views/otcOptions/types'
import {
  useAcceptNegotiation,
  useCancelOtcOption,
  useCounterNegotiation,
  useRejectNegotiation,
  useUpdateOtcOption,
} from '@/views/otcOptions/hooks/useOtcOptionMutations'
import {
  useOtcOfferTimeline,
  useOtcNegotiationRevisions,
  useOtcOptionNegotiations,
} from '@/views/otcOptions/hooks/useOtcOptionsLists'
import { NegotiationRevisionsTable } from '@/views/otcOptions/components/NegotiationRevisionsTable'
import { OfferHistoryTable } from '@/views/otcOptions/components/OfferHistoryTable'
import { parseApiError } from '@/lib/errors'
import { isNegotiationActive } from '@/views/otcOptions/lib/negotiationStatus'
import { resolveListingId } from '@/views/otcOptions/lib/listingId'
import { counterpartyAuthoredLatest } from '@/views/otcOptions/lib/chainTurn'

interface Props {
  offer: OtcOptionRow
  accounts: Account[]
  /** Caller's identity — used to render their own revisions as "You". */
  currentPrincipal?: OtcParty | null
  onBack: () => void
}

export function OfferActivityPanel({ offer, accounts, currentPrincipal, onBack }: Props) {
  const offerId = resolveListingId(offer)
  // Bidders table renders the current-state-per-chain snapshot directly from
  // the listing-scoped /otc/options/:id/negotiations response.
  const { data, isLoading, error } = useOtcOptionNegotiations(offerId)
  const accept = useAcceptNegotiation(offerId)
  const reject = useRejectNegotiation(offerId)
  const counter = useCounterNegotiation(offerId)
  const cancelListing = useCancelOtcOption()

  const [counteringId, setCounteringId] = useState<number | null>(null)
  const [acceptingId, setAcceptingId] = useState<number | null>(null)
  const [historyChain, setHistoryChain] = useState<OtcNegotiation | null>(null)

  const negotiations = data?.negotiations ?? []

  // History table is populated by GET /otc/options/:id/timeline — the backend
  // merges every chain's bid/counter/accept/reject revisions into one stream
  // for the listing owner, so the FE makes a single call instead of fanning
  // out per chain.
  const revisionsQ = useOtcOfferTimeline(offerId)

  const handleAccept = (neg: OtcNegotiation, acceptorAccountId: number) => {
    accept.mutate(
      { negotiationId: neg.id, payload: { acceptor_account_id: acceptorAccountId } },
      { onSettled: () => setAcceptingId(null) }
    )
  }

  const handleCounter = (neg: OtcNegotiation, payload: CounterNegotiationPayload) => {
    counter.mutate({ negotiationId: neg.id, payload }, { onSettled: () => setCounteringId(null) })
  }

  const handleCancelListing = () => {
    cancelListing.mutate(offerId, { onSuccess: onBack })
  }

  if (historyChain) {
    return (
      <ChainRevisionsView
        offer={offer}
        chain={historyChain}
        currentPrincipal={currentPrincipal ?? undefined}
        onBack={() => setHistoryChain(null)}
      />
    )
  }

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
              {offer.direction === 'sell_initiated' ? 'Sell offer' : 'Buy offer'}
              {offer.strike_price &&
                ` · strike price ${formatPrice(offer.strike_price, offer.strike_currency)}`}
              {offer.premium && ` · premium ${formatPrice(offer.premium, offer.premium_currency)}`}
              {offer.settlement_date && ` · settles ${formatDate(offer.settlement_date)}`}
            </p>
            <AmountEditor offerId={offerId} amount={offer.amount} />
          </div>
        </div>
        <Button
          variant="destructive"
          size="sm"
          onClick={handleCancelListing}
          disabled={cancelListing.isPending}
        >
          {cancelListing.isPending ? 'Withdrawing…' : 'Withdraw offer'}
        </Button>
      </div>

      <Card>
        <CardHeader>
          <CardTitle className="text-base">Bidders ({negotiations.length})</CardTitle>
        </CardHeader>
        <CardContent>
          {isLoading && <p className="text-sm text-muted-foreground">Loading…</p>}
          {error && (
            <p className="text-sm text-destructive">
              {parseApiError(error).status === 403
                ? 'This offer belongs to somebody else. Go back and open it again.'
                : 'Could not load the bids.'}
            </p>
          )}
          {!isLoading && !error && negotiations.length === 0 && (
            <p className="text-sm text-muted-foreground">No bids yet.</p>
          )}
          {!isLoading && !error && negotiations.length > 0 && (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Bidder</TableHead>
                  <TableHead>Status</TableHead>
                  <TableHead className="text-right">Quantity</TableHead>
                  <TableHead className="text-right">Strike price</TableHead>
                  <TableHead className="text-right">Premium</TableHead>
                  <TableHead>Settles</TableHead>
                  <TableHead className="text-right">Actions</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {negotiations.map((neg) => {
                  const isActive = isNegotiationActive(neg.status)
                  // Turn from the chain's latest revision via the per-caller `mine` flag
                  // (identity-robust): the owner may act when the BIDDER moved last.
                  const bidderMovedLast = counterpartyAuthoredLatest(revisionsQ.revisions, neg.id)
                  const ownerTurn = isActive && bidderMovedLast === true
                  const showWaiting = isActive && bidderMovedLast === false
                  return (
                    <Fragment key={neg.id}>
                      <TableRow>
                        <TableCell className="text-xs">{bidderName(neg)}</TableCell>
                        <TableCell className="text-xs">{formatLabel(neg.status)}</TableCell>
                        <TableCell className="text-right">{formatNumber(neg.quantity)}</TableCell>
                        <TableCell className="text-right">
                          {formatPrice(neg.strike_price, offer.strike_currency)}
                        </TableCell>
                        <TableCell className="text-right">
                          {formatPrice(neg.premium, offer.premium_currency)}
                        </TableCell>
                        <TableCell className="text-xs">{formatDate(neg.settlement_date)}</TableCell>
                        <TableCell className="text-right">
                          <div className="flex gap-1 justify-end flex-wrap">
                            <Button size="sm" variant="ghost" onClick={() => setHistoryChain(neg)}>
                              See history
                            </Button>
                            {ownerTurn && (
                              <>
                                <Button
                                  size="sm"
                                  onClick={() => setAcceptingId(neg.id)}
                                  disabled={accept.isPending}
                                >
                                  Accept
                                </Button>
                                <Button
                                  size="sm"
                                  variant="outline"
                                  onClick={() => setCounteringId(neg.id)}
                                  disabled={counter.isPending}
                                >
                                  Counteroffer
                                </Button>
                                <Button
                                  size="sm"
                                  variant="destructive"
                                  onClick={() => reject.mutate(neg.id)}
                                  disabled={reject.isPending}
                                >
                                  Reject
                                </Button>
                              </>
                            )}
                            {showWaiting && (
                              <span className="text-xs text-muted-foreground self-center">
                                Waiting for the bidder
                              </span>
                            )}
                          </div>
                        </TableCell>
                      </TableRow>
                      {acceptingId === neg.id && (
                        <AcceptRow
                          neg={neg}
                          accounts={accounts}
                          onCancel={() => setAcceptingId(null)}
                          onConfirm={(accId) => handleAccept(neg, accId)}
                          submitting={accept.isPending}
                        />
                      )}
                      {counteringId === neg.id && (
                        <TableRow className="bg-muted/30">
                          <TableCell colSpan={7}>
                            <CounterForm
                              idPrefix={`counter-${neg.id}`}
                              negotiation={neg}
                              currency={offer.strike_currency}
                              onCancel={() => setCounteringId(null)}
                              onSubmit={(payload) => handleCounter(neg, payload)}
                              submitting={counter.isPending}
                            />
                          </TableCell>
                        </TableRow>
                      )}
                    </Fragment>
                  )
                })}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="text-base">History ({revisionsQ.revisions.length})</CardTitle>
        </CardHeader>
        <CardContent>
          {revisionsQ.isLoading && <p className="text-sm text-muted-foreground">Loading…</p>}
          {!!revisionsQ.error && (
            <p className="text-sm text-destructive">Could not load the history.</p>
          )}
          {!revisionsQ.isLoading && !revisionsQ.error && (
            <OfferHistoryTable
              currency={offer.strike_currency}
              revisions={revisionsQ.revisions}
              currentPrincipal={currentPrincipal}
            />
          )}
        </CardContent>
      </Card>
    </div>
  )
}

function bidderName({ bidder, bidder_name }: OtcNegotiation): string {
  return bidder_name || formatActor(bidder?.owner_type, bidder?.owner_id)
}

function ChainRevisionsView({
  offer,
  chain,
  currentPrincipal,
  onBack,
}: {
  offer: OtcOptionRow
  chain: OtcNegotiation
  currentPrincipal?: OtcParty
  onBack: () => void
}) {
  const { data, isLoading, error } = useOtcNegotiationRevisions(chain.id)
  const bidderLabel = bidderName(chain)
  return (
    <div className="space-y-4">
      <div className="flex items-center gap-2 min-w-0">
        <Button variant="ghost" size="sm" onClick={onBack}>
          <ArrowLeft className="h-4 w-4 mr-1" />
          Back
        </Button>
        <div className="min-w-0">
          <h2 className="text-xl font-semibold truncate">
            {offer.ticker} · negotiation {chain.id}
          </h2>
          <p className="text-xs text-muted-foreground">Bidder: {bidderLabel}</p>
        </div>
      </div>

      <Card>
        <CardHeader>
          <CardTitle className="text-base">History</CardTitle>
        </CardHeader>
        <CardContent>
          {isLoading && <p className="text-sm text-muted-foreground">Loading…</p>}
          {error && <p className="text-sm text-destructive">Could not load the history.</p>}
          {!isLoading && !error && (
            <NegotiationRevisionsTable
              currency={offer.strike_currency}
              revisions={data?.revisions ?? []}
              currentPrincipal={currentPrincipal}
            />
          )}
        </CardContent>
      </Card>
    </div>
  )
}

function AcceptRow({
  neg,
  accounts,
  onCancel,
  onConfirm,
  submitting,
}: {
  neg: OtcNegotiation
  accounts: Account[]
  onCancel: () => void
  onConfirm: (accountId: number) => void
  submitting: boolean
}) {
  const [accId, setAccId] = useState<number | undefined>(accounts[0]?.id)
  return (
    <TableRow className="bg-muted/30">
      <TableCell colSpan={7}>
        <div className="flex flex-wrap items-end gap-2 py-2">
          <div className="grow min-w-[220px]">
            <Label htmlFor={`accept-acc-${neg.id}`}>Settlement account</Label>
            <AccountSelect
              id={`accept-acc-${neg.id}`}
              label="Settlement account"
              accounts={accounts}
              valueKey="id"
              value={accId?.toString()}
              onChange={(id) => setAccId(Number(id))}
            />
          </div>
          <Button
            size="sm"
            disabled={accId == null || submitting}
            onClick={() => accId != null && onConfirm(accId)}
          >
            {submitting ? 'Accepting…' : 'Confirm'}
          </Button>
          <Button size="sm" variant="ghost" onClick={onCancel}>
            Cancel
          </Button>
        </div>
      </TableCell>
    </TableRow>
  )
}

function AmountEditor({ offerId, amount }: { offerId: number; amount: number | string }) {
  const update = useUpdateOtcOption()
  const [editing, setEditing] = useState(false)
  const [value, setValue] = useState(String(amount))

  if (!editing) {
    return (
      <div className="flex items-center gap-2 text-xs text-muted-foreground mt-0.5">
        <span>Quantity: {formatNumber(amount)}</span>
        <Button
          variant="ghost"
          size="sm"
          className="h-6 px-2"
          onClick={() => {
            setValue(normalizeDecimal(String(amount)))
            setEditing(true)
          }}
        >
          Edit
        </Button>
      </div>
    )
  }

  const valid = isPositive(value.trim())

  return (
    <div className="flex items-center gap-2 mt-1">
      <Label htmlFor="edit-amount" className="text-xs">
        Quantity
      </Label>
      <Input
        id="edit-amount"
        inputMode="decimal"
        value={value}
        onChange={(e) => setValue(e.target.value)}
        className="h-7 w-28"
      />
      <Button
        size="sm"
        className="h-7"
        disabled={!valid || update.isPending}
        onClick={() =>
          update.mutate(
            { offerId, payload: { quantity: value.trim() } },
            { onSuccess: () => setEditing(false) }
          )
        }
      >
        {update.isPending ? 'Saving…' : 'Save'}
      </Button>
      <Button size="sm" variant="ghost" className="h-7" onClick={() => setEditing(false)}>
        Cancel
      </Button>
    </div>
  )
}
