import { useState } from 'react'
import axios from 'axios'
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
import { useMyCard, useSetCardPin } from '@/hooks/useCards'
import { notifySuccess, notifyError } from '@/lib/errors'

interface Props {
  open: boolean
  onOpenChange: (open: boolean) => void
  cardId: number
}

const PIN_RE = /^\d{4}$/

export function SetCardPinDialog({ open, onOpenChange, cardId }: Props) {
  const { data: card, isLoading: isCardLoading } = useMyCard(cardId)
  const hasExistingPin = card?.has_pin === true
  const [current, setCurrent] = useState('')
  const [pin, setPin] = useState('')
  const [confirm, setConfirm] = useState('')
  const [currentError, setCurrentError] = useState('')
  const setPinMutation = useSetCardPin()

  const isValid = PIN_RE.test(pin) && pin === confirm && (!hasExistingPin || PIN_RE.test(current))

  const handleSubmit = () => {
    if (!isValid) return
    setCurrentError('')
    setPinMutation.mutate(hasExistingPin ? { cardId, pin, currentPin: current } : { cardId, pin }, {
      onSuccess: () => {
        notifySuccess(hasExistingPin ? 'PIN changed successfully.' : 'PIN set successfully.')
        setCurrent('')
        setPin('')
        setConfirm('')
        onOpenChange(false)
      },
      onError: (err) => {
        // The form checks the format, so 400 means that the current PIN is wrong.
        if (hasExistingPin && axios.isAxiosError(err) && err.response?.status === 400) {
          setCurrentError('Incorrect current PIN. The card is blocked after 3 wrong attempts.')
        } else {
          notifyError(err)
        }
      },
    })
  }

  const isPending = setPinMutation.isPending

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{hasExistingPin ? 'Change card PIN' : 'Set card PIN'}</DialogTitle>
        </DialogHeader>
        {isCardLoading ? (
          <div className="py-8 text-center text-sm text-muted-foreground">Loading card...</div>
        ) : (
          <>
            <div className="space-y-3 py-2">
              {hasExistingPin && (
                <div>
                  <Label htmlFor="card-pin-current">Current PIN</Label>
                  <Input
                    id="card-pin-current"
                    aria-label="Current PIN"
                    type="password"
                    inputMode="numeric"
                    maxLength={4}
                    value={current}
                    onChange={(e) => setCurrent(e.target.value.replace(/\D/g, '').slice(0, 4))}
                    autoComplete="current-password"
                  />
                  {currentError && <p className="text-xs text-destructive mt-1">{currentError}</p>}
                </div>
              )}
              <div>
                <Label htmlFor="card-pin-new">New PIN</Label>
                <Input
                  id="card-pin-new"
                  aria-label="New PIN"
                  type="password"
                  inputMode="numeric"
                  maxLength={4}
                  value={pin}
                  onChange={(e) => setPin(e.target.value.replace(/\D/g, '').slice(0, 4))}
                  autoComplete="new-password"
                />
              </div>
              <div>
                <Label htmlFor="card-pin-confirm">Confirm PIN</Label>
                <Input
                  id="card-pin-confirm"
                  aria-label="Confirm PIN"
                  type="password"
                  inputMode="numeric"
                  maxLength={4}
                  value={confirm}
                  onChange={(e) => setConfirm(e.target.value.replace(/\D/g, '').slice(0, 4))}
                  autoComplete="new-password"
                  aria-invalid={confirm.length === 4 && confirm !== pin}
                />
                {confirm.length === 4 && confirm !== pin && (
                  <p className="text-xs text-destructive mt-1">PINs do not match.</p>
                )}
              </div>
            </div>
            <DialogFooter>
              <Button variant="outline" onClick={() => onOpenChange(false)}>
                Cancel
              </Button>
              <Button onClick={handleSubmit} disabled={!isValid || isPending || isCardLoading}>
                {isPending ? 'Saving...' : 'Save PIN'}
              </Button>
            </DialogFooter>
          </>
        )}
      </DialogContent>
    </Dialog>
  )
}
