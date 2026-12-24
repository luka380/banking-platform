import { useState } from 'react'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogFooter,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Button } from '@/components/ui/button'
import { useCardNumber, useVerifyCardPin } from '@/hooks/useCards'
import { notifyError } from '@/lib/errors'
import { formatDate } from '@/lib/utils/format'
import type { Card as CardModel } from '@/types/card'

interface Props {
  open: boolean
  onOpenChange: (open: boolean) => void
  card: CardModel
  holderName: string
}

const PIN_RE = /^\d{4}$/

export function VerifyCardPinDialog({ open, onOpenChange, card, holderName }: Props) {
  const [pin, setPin] = useState('')
  const [number, setNumber] = useState('')
  const verified = number !== ''
  const verifyMutation = useVerifyCardPin()
  const numberMutation = useCardNumber()
  const isPending = verifyMutation.isPending || numberMutation.isPending

  const handleSubmit = () => {
    if (!PIN_RE.test(pin)) return
    verifyMutation.mutate(
      { cardId: card.id, pin },
      {
        onSuccess: (response) => {
          if (response.valid) {
            numberMutation.mutate(card.id, {
              onSuccess: setNumber,
              onError: (err) => notifyError(err),
            })
          } else {
            notifyError('Incorrect PIN. The card is blocked after 3 failed attempts.')
            setPin('')
          }
        },
        onError: (err) => notifyError(err),
      }
    )
  }

  const handleClose = (next: boolean) => {
    if (!next) {
      setPin('')
      setNumber('')
    }
    onOpenChange(next)
  }

  return (
    <Dialog open={open} onOpenChange={handleClose}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{verified ? 'Card details' : 'Enter PIN'}</DialogTitle>
        </DialogHeader>
        {!verified ? (
          <>
            <div className="space-y-3 py-2">
              <p className="text-sm text-muted-foreground">
                Enter the card's 4-digit PIN to view its details.
              </p>
              <div>
                <Label htmlFor="verify-pin">PIN</Label>
                <Input
                  id="verify-pin"
                  type="password"
                  inputMode="numeric"
                  maxLength={4}
                  value={pin}
                  onChange={(e) => setPin(e.target.value.replace(/\D/g, '').slice(0, 4))}
                  autoComplete="off"
                />
              </div>
            </div>
            <DialogFooter>
              <Button variant="outline" onClick={() => handleClose(false)}>
                Cancel
              </Button>
              <Button onClick={handleSubmit} disabled={!PIN_RE.test(pin) || isPending}>
                {isPending ? 'Verifying...' : 'Verify'}
              </Button>
            </DialogFooter>
          </>
        ) : (
          <>
            <div className="space-y-3 py-2">
              <Detail label="Card number" value={number.replace(/(.{4})(?=.)/g, '$1 ')} mono />
              <Detail label="Cardholder" value={holderName} />
              <Detail label="Expires" value={formatDate(card.expires_at)} />
              <Detail label="PIN" value={pin} mono />
            </div>
            <DialogFooter>
              <Button onClick={() => handleClose(false)}>Done</Button>
            </DialogFooter>
          </>
        )}
      </DialogContent>
    </Dialog>
  )
}

function Detail({ label, value, mono }: { label: string; value: string; mono?: boolean }) {
  return (
    <div className="flex justify-between gap-4 border-b pb-2 [&>span:last-child]:text-right">
      <span className="text-sm text-muted-foreground">{label}</span>
      <span className={`text-sm font-medium ${mono ? 'font-mono tracking-wider' : ''}`}>
        {value}
      </span>
    </div>
  )
}
