import { useState } from 'react'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogFooter,
} from '@/components/ui/dialog'
import { AmountInput } from '@/components/shared/AmountInput'
import { FormField } from '@/components/shared/FormField'
import { Button } from '@/components/ui/button'
import { VerificationStep } from '@/views/auth/verification/VerificationStep'
import { useUpdateAccountLimits } from '@/hooks/useAccounts'
import { createChallenge, submitVerificationCode } from '@/lib/api/verification'
import { notifySuccess, parseApiError } from '@/lib/errors'
import { compareDecimals, isDecimal, normalizeDecimal } from '@/lib/utils/decimal'
import { formatCurrency } from '@/lib/utils/format'
import { amountError } from '@/lib/utils/validation'
import type { Account } from '@/types/account'

interface ChangeLimitsDialogProps {
  account: Account
  onClose: () => void
}

function initialText(limit: string | undefined): string {
  return isDecimal(limit) ? normalizeDecimal(limit) : ''
}

export function ChangeLimitsDialog({ account, onClose }: ChangeLimitsDialogProps) {
  const currentDaily = initialText(account.daily_limit)
  const currentMonthly = initialText(account.monthly_limit)
  const [daily, setDaily] = useState(currentDaily)
  const [monthly, setMonthly] = useState(currentMonthly)
  const [step, setStep] = useState<'form' | 'verification'>('form')
  const [challengeId, setChallengeId] = useState<number | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const updateLimits = useUpdateAccountLimits(account.id)

  const dailyError = amountError(daily)
  const monthlyError =
    amountError(monthly) ??
    (!dailyError && compareDecimals(daily, monthly) > 0
      ? 'The monthly limit cannot be lower than the daily limit'
      : null)
  const hasChanged = daily !== currentDaily || monthly !== currentMonthly

  const startVerification = async () => {
    setBusy(true)
    setError(null)
    try {
      const challenge = await createChallenge({
        source_service: 'account',
        source_id: account.id,
        method: 'code_pull',
      })
      setChallengeId(challenge.challenge_id)
      setStep('verification')
    } catch (err) {
      setError(parseApiError(err).message)
    } finally {
      setBusy(false)
    }
  }

  const save = async (code: string) => {
    if (challengeId === null) return
    setBusy(true)
    setError(null)
    try {
      if (code) {
        const result = await submitVerificationCode(challengeId, code)
        if (!result.success) {
          setError(`Invalid code. ${result.remaining_attempts} attempts remaining.`)
          return
        }
      }
      await updateLimits.mutateAsync({
        daily_limit: daily,
        monthly_limit: monthly,
        verification_code: code,
        challenge_id: challengeId,
      })
      notifySuccess('The limits were changed.')
      onClose()
    } catch (err) {
      setError(parseApiError(err).message)
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Change Limits</DialogTitle>
        </DialogHeader>
        {step === 'verification' ? (
          <VerificationStep
            challengeId={challengeId}
            codeRequested
            loading={busy}
            error={error}
            onStatusVerified={() => save('')}
            onVerified={save}
            onBack={() => {
              setError(null)
              setStep('form')
            }}
          />
        ) : (
          <>
            <div className="space-y-4 py-4">
              <p className="text-sm text-muted-foreground">
                Current: {formatCurrency(account.daily_limit, account.currency_code)} / day,{' '}
                {formatCurrency(account.monthly_limit, account.currency_code)} / month
              </p>
              <FormField label="Daily Limit" id="daily-limit" error={dailyError ?? undefined}>
                <AmountInput
                  id="daily-limit"
                  value={daily}
                  onChange={(e) => setDaily(e.target.value)}
                />
              </FormField>
              <FormField label="Monthly Limit" id="monthly-limit" error={monthlyError ?? undefined}>
                <AmountInput
                  id="monthly-limit"
                  value={monthly}
                  onChange={(e) => setMonthly(e.target.value)}
                />
              </FormField>
              {error && <p className="text-sm text-destructive">{error}</p>}
            </div>
            <DialogFooter>
              <Button variant="outline" onClick={onClose}>
                Cancel
              </Button>
              <Button
                onClick={startVerification}
                disabled={!hasChanged || !!dailyError || !!monthlyError || busy}
              >
                Continue
              </Button>
            </DialogFooter>
          </>
        )}
      </DialogContent>
    </Dialog>
  )
}
