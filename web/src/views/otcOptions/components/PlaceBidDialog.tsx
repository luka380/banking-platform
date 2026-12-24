import { useState } from 'react'
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogDescription,
} from '@/components/ui/dialog'
import { Label } from '@/components/ui/label'
import { Button } from '@/components/ui/button'
import { AccountSelect } from '@/components/shared/AccountSelect'
import { compareDecimals } from '@/lib/utils/decimal'
import { formatPrice } from '@/lib/utils/format'
import { OtcTermsFields } from '@/views/otcOptions/components/OtcTermsFields'
import { areTermsValid, isPositive, toTerms, type OtcTerms } from '@/views/otcOptions/lib/terms'
import type { Account } from '@/types/account'
import type { OtcOptionRow } from '@/views/otcOptions/types'
import { resolveListingId } from '@/views/otcOptions/lib/listingId'
import { hasOwnNegotiationChain } from '@/views/otcOptions/lib/myNegotiation'

interface BidInput extends OtcTerms {
  account_id: number
}

interface Props {
  open: boolean
  onOpenChange: (open: boolean) => void
  offer: OtcOptionRow | null
  accounts: Account[]
  submitting: boolean
  onSubmit: (input: BidInput) => void
}

export function PlaceBidDialog({
  open,
  onOpenChange,
  offer,
  accounts,
  submitting,
  onSubmit,
}: Props) {
  if (!offer) return null

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>Bid on {offer.ticker}</DialogTitle>
          <DialogDescription>
            {hasOwnNegotiationChain(offer.my_negotiation_id)
              ? 'You already negotiate about this offer, so your terms go to the owner as a counteroffer.'
              : 'Your terms go to the owner, who can accept them, refuse them or send a counteroffer.'}
          </DialogDescription>
        </DialogHeader>
        <PlaceBidForm
          key={`${offer.bank_code}-${resolveListingId(offer)}`}
          offer={offer}
          accounts={accounts}
          submitting={submitting}
          onCancel={() => onOpenChange(false)}
          onSubmit={onSubmit}
        />
      </DialogContent>
    </Dialog>
  )
}

interface PremiumFloor {
  value: string
  source: 'best_bid' | 'strike'
}

/** The lowest premium of a first bid: the best bid so far, otherwise the strike price. */
function premiumFloor(offer: OtcOptionRow): PremiumFloor | null {
  if (isPositive(offer.best_bid ?? '')) return { value: offer.best_bid!, source: 'best_bid' }
  if (isPositive(offer.strike_price)) return { value: offer.strike_price, source: 'strike' }
  return null
}

function PlaceBidForm({
  offer,
  accounts,
  submitting,
  onCancel,
  onSubmit,
}: {
  offer: OtcOptionRow
  accounts: Account[]
  submitting: boolean
  onCancel: () => void
  onSubmit: (input: BidInput) => void
}) {
  const [accountId, setAccountId] = useState<number | undefined>(accounts[0]?.id)
  const [terms, setTerms] = useState(() => toTerms({ ...offer, quantity: offer.amount }))
  const [premiumTouched, setPremiumTouched] = useState(false)

  const minSettlement = (() => {
    const d = new Date()
    d.setDate(d.getDate() + 1)
    const y = d.getFullYear()
    const m = String(d.getMonth() + 1).padStart(2, '0')
    const day = String(d.getDate()).padStart(2, '0')
    return `${y}-${m}-${day}`
  })()

  // Only a first bid has a lowest premium; a counteroffer may name any.
  const floor = hasOwnNegotiationChain(offer.my_negotiation_id) ? null : premiumFloor(offer)
  const meetsFloor =
    floor === null || !isPositive(terms.premium) || compareDecimals(terms.premium, floor.value) >= 0
  const isValid =
    accountId !== undefined &&
    areTermsValid(terms) &&
    terms.settlement_date >= minSettlement &&
    meetsFloor

  return (
    <>
      <div className="space-y-3 py-2">
        <div>
          <Label htmlFor="bid-account">Account</Label>
          <AccountSelect
            id="bid-account"
            label="Account"
            accounts={accounts}
            valueKey="id"
            value={accountId?.toString()}
            onChange={(id) => setAccountId(Number(id))}
          />
        </div>
        <OtcTermsFields
          idPrefix="bid"
          terms={terms}
          onChange={(next) => {
            if (next.premium !== terms.premium) setPremiumTouched(true)
            setTerms(next)
          }}
          currency={offer.strike_currency}
          minDate={minSettlement}
          premiumHelp={
            floor && (
              <PremiumFloorHelp
                floor={floor}
                currency={offer.premium_currency}
                violated={premiumTouched && !meetsFloor}
              />
            )
          }
        />
      </div>
      <DialogFooter>
        <Button variant="outline" onClick={onCancel}>
          Cancel
        </Button>
        <Button
          disabled={!isValid || submitting}
          onClick={() => {
            if (accountId !== undefined) onSubmit({ account_id: accountId, ...terms })
          }}
        >
          {submitting ? 'Submitting…' : 'Submit bid'}
        </Button>
      </DialogFooter>
    </>
  )
}

function PremiumFloorHelp({
  floor,
  currency,
  violated,
}: {
  floor: PremiumFloor
  currency: string
  violated: boolean
}) {
  const reason = floor.source === 'best_bid' ? 'the best bid so far' : 'the strike price'
  return (
    <p className={`text-xs mt-1 ${violated ? 'text-destructive' : 'text-muted-foreground'}`}>
      At least {formatPrice(floor.value, currency)}, {reason}
    </p>
  )
}
