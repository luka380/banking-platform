import { useCallback, useEffect, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { useAppDispatch } from '@/hooks/useAppDispatch'
import { useAppSelector } from '@/hooks/useAppSelector'
import { useClientAccounts } from '@/hooks/useAccounts'
import { useClientMe } from '@/hooks/useClients'
import { useExecuteTransfer, useTransferPreview } from '@/hooks/useTransfers'
import {
  resetTransferFlow,
  setChallengeId,
  setTransferFormData,
  setTransferStep,
  setVerificationError,
  submitTransfer,
} from '@/store/slices/transferSlice'
import { createChallenge, submitVerificationCode } from '@/lib/api/verification'
import { parseApiError } from '@/lib/errors'
import { isUnknownResult } from '@/lib/unconfirmed'
import { VerificationStep } from '@/views/auth/verification/VerificationStep'
import { CreateTransferForm } from '@/views/transfers/components/CreateTransferForm'
import { TransferPreview } from '@/views/transfers/components/TransferPreview'
import { LoadingState, ViewShell } from '@/views/shared'

export function CreateTransferView() {
  const dispatch = useAppDispatch()
  const navigate = useNavigate()
  const { data: client } = useClientMe()
  const {
    step,
    formData,
    submitting,
    result,
    transactionId,
    challengeId,
    codeRequested,
    verificationError,
  } = useAppSelector((s) => s.transfer)
  const { data: accountsData, isFetched } = useClientAccounts()
  const accounts = accountsData?.accounts ?? []

  const fromAcc = accounts.find((a) => a.account_number === formData?.from_account_number)
  const toAcc = accounts.find((a) => a.account_number === formData?.to_account_number)

  const { data: previewData } = useTransferPreview(formData ?? null)

  const executeTransfer = useExecuteTransfer()
  const [verifying, setVerifying] = useState(false)
  const [awaitingBank, setAwaitingBank] = useState(false)

  useEffect(() => {
    return () => {
      dispatch(resetTransferFlow())
    }
  }, [dispatch])

  useEffect(() => {
    if (step === 'verification' && transactionId !== null && challengeId === null) {
      createChallenge({
        source_service: 'transfer',
        source_id: transactionId,
        method: 'code_pull',
      })
        .then((res) => {
          dispatch(setChallengeId(res.challenge_id))
        })
        .catch(() => {
          dispatch(setVerificationError('Failed to create verification challenge.'))
        })
    }
  }, [step, transactionId, challengeId, dispatch])

  const handleExecute = useCallback(() => {
    if (transactionId === null || challengeId === null) return
    setVerifying(true)
    dispatch(setVerificationError(null))
    executeTransfer.mutate(
      { id: transactionId, challengeId },
      {
        onSuccess: (transfer) => {
          setVerifying(false)
          setAwaitingBank(transfer.status === 'processing')
          dispatch(setTransferStep('success'))
        },
        onError: (err) => {
          setVerifying(false)
          dispatch(
            setVerificationError(
              isUnknownResult(err)
                ? parseApiError(err).message
                : `Transfer execution failed. ${parseApiError(err).message}`
            )
          )
        },
      }
    )
  }, [transactionId, challengeId, executeTransfer, dispatch])

  // Only before the first answer. Later the form would lose what is typed there.
  if (!isFetched) {
    return (
      <ViewShell>
        <LoadingState />
      </ViewShell>
    )
  }

  const handleFormSubmit = (data: {
    from_account_number: string
    to_account_number: string
    amount: string
  }) => {
    dispatch(setTransferFormData(data))
    dispatch(setTransferStep('confirmation'))
  }

  const handleConfirm = () => {
    if (!formData) return
    dispatch(
      submitTransfer({
        from_account_number: formData.from_account_number,
        to_account_number: formData.to_account_number,
        amount: formData.amount,
      })
    )
  }

  if (step === 'success' && result) {
    return (
      <ViewShell title={awaitingBank ? 'Transfer sent' : 'Transfer successful!'}>
        <Card>
          <CardContent className="pt-6 space-y-4 text-center">
            <p>Transaction ID: {result.id}</p>
            {awaitingBank && <p>The transfer is not finished yet. Do not make it again.</p>}
            <div className="flex justify-center gap-3">
              <Button onClick={() => navigate('/transfers/history')}>History</Button>
              <Button variant="outline" onClick={() => dispatch(resetTransferFlow())}>
                New Transfer
              </Button>
            </div>
          </CardContent>
        </Card>
      </ViewShell>
    )
  }

  if (step === 'verification' && transactionId !== null) {
    return (
      <ViewShell title="Verify transfer">
        <VerificationStep
          challengeId={challengeId}
          codeRequested={codeRequested && challengeId !== null}
          loading={verifying || executeTransfer.isPending}
          error={verificationError}
          refused={
            executeTransfer.isError &&
            !isUnknownResult(executeTransfer.error) &&
            executeTransfer.variables?.challengeId === challengeId
          }
          unknown={isUnknownResult(executeTransfer.error)}
          onStatusVerified={() => {
            // The approval stays, but what the bank has refused is not sent again.
            if (executeTransfer.variables?.challengeId !== challengeId) handleExecute()
          }}
          onVerified={async (code) => {
            if (challengeId === null) return
            setVerifying(true)
            dispatch(setVerificationError(null))
            try {
              const submitResult = await submitVerificationCode(challengeId, code)
              if (!submitResult.success) {
                dispatch(
                  setVerificationError(
                    `Invalid code. ${submitResult.remaining_attempts} attempts remaining.`
                  )
                )
                setVerifying(false)
                return
              }
              handleExecute()
            } catch {
              setVerifying(false)
              dispatch(setVerificationError('Verification failed. Please try again.'))
            }
          }}
          onBack={() => dispatch(setTransferStep('confirmation'))}
        />
      </ViewShell>
    )
  }

  if (step === 'confirmation' && formData) {
    return (
      <ViewShell title="Confirm transfer">
        <TransferPreview
          clientName={client ? `${client.first_name} ${client.last_name}` : ''}
          fromAccount={formData.from_account_number}
          toAccount={formData.to_account_number}
          amount={formData.amount}
          fromCurrency={previewData?.from_currency ?? fromAcc?.currency_code ?? ''}
          toCurrency={previewData?.to_currency ?? toAcc?.currency_code ?? ''}
          rate={previewData?.exchange_rate}
          commission={previewData?.total_fee}
          finalAmount={previewData?.converted_amount}
          onConfirm={handleConfirm}
          onBack={() => dispatch(setTransferStep('form'))}
          submitting={submitting}
        />
      </ViewShell>
    )
  }

  return (
    <ViewShell
      title="New Transfer"
      subtitle="Move money between two of your accounts, also in different currencies."
    >
      <Card>
        <CardContent className="pt-6">
          <CreateTransferForm accounts={accounts} onSubmit={handleFormSubmit} />
        </CardContent>
      </Card>
    </ViewShell>
  )
}
