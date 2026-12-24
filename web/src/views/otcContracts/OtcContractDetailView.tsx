import { useState } from 'react'
import { useNavigate, useParams } from 'react-router-dom'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { ErrorFallback } from '@/components/shared/ErrorFallback'
import { useExerciseOtcOptionContract, useOtcOptionContract } from '@/hooks/useOtcOptions'
import { notifySuccess } from '@/lib/errors'
import { ExerciseContractDialog } from '@/views/otcContracts/components/ExerciseContractDialog'
import { OtcOptionStatusBadge } from '@/views/otcContracts/components/OtcOptionStatusBadge'
import { ViewShell } from '@/views/shared'
import { isPending } from '@/lib/utils/pending'
import { formatDate, formatNumber, formatPrice } from '@/lib/utils/format'
import { formatActor } from '@/views/otcOptions/lib/actor'
import type { OtcParty } from '@/types/otcOption'

export function OtcContractDetailView() {
  const { id } = useParams<{ id: string }>()
  const contractId = Number(id) || 0
  const navigate = useNavigate()

  const { data, isLoading, isError } = useOtcOptionContract(contractId)

  const exerciseMutation = useExerciseOtcOptionContract(contractId)
  const [exerciseOpen, setExerciseOpen] = useState(false)

  if (isLoading) {
    return (
      <ViewShell>
        <Skeleton className="h-64 w-full rounded-xl" />
      </ViewShell>
    )
  }
  // `data.contract` can be null while a cross-bank contract is still settling
  // on the counterparty bank — treat it like a not-yet-available contract
  // rather than rendering (which would crash on `contract.*`).
  if (isError || !data?.contract) {
    return (
      <ViewShell title="Contract">
        <ErrorFallback message="Could not load the contract. If you just accepted a deal with another bank, it may still be settling — check back shortly." />
      </ViewShell>
    )
  }

  const { contract } = data
  // Only the buyer/holder (me_owner) may exercise; the seller/writer gets no
  // action — the backend 404s their attempt (REST_API_v3 §30).
  const canExercise = contract.status === 'ACTIVE' && contract.me_owner

  return (
    <ViewShell
      title={
        <span className="flex items-center gap-3">
          <Button variant="ghost" size="sm" onClick={() => navigate('/otc/contracts')}>
            ← Back
          </Button>
          Contract {contract.id}
          <OtcOptionStatusBadge status={contract.status} />
        </span>
      }
      actions={
        canExercise ? (
          <Button onClick={() => setExerciseOpen(true)}>Exercise contract</Button>
        ) : null
      }
    >
      <Card>
        <CardHeader>
          <CardTitle>Details</CardTitle>
        </CardHeader>
        <CardContent className="grid grid-cols-1 min-[420px]:grid-cols-2 sm:grid-cols-3 gap-4 text-sm">
          <Metric label="Stock" value={contract.ticker} />
          <Metric label="Quantity" value={formatNumber(contract.quantity)} />
          <Metric
            label="Strike price"
            value={formatPrice(contract.strike_price, contract.strike_currency)}
          />
          <Metric label="Premium" value={formatPrice(contract.premium, contract.strike_currency)} />
          <Metric label="Settlement" value={formatDate(contract.settlement_date)} />
          <Metric label="Buyer" value={partyName(contract.buyer)} />
          <Metric label="Seller" value={partyName(contract.seller)} />
        </CardContent>
      </Card>

      {exerciseOpen && (
        <ExerciseContractDialog
          open
          onOpenChange={setExerciseOpen}
          contract={contract}
          loading={exerciseMutation.isPending}
          onSubmit={(payload) =>
            exerciseMutation.mutate(payload, {
              onSuccess: (result) => {
                notifySuccess(
                  isPending(result)
                    ? `Contract ${contract.id} is being exercised. The shares follow shortly.`
                    : `Contract ${contract.id} exercised.`
                )
                setExerciseOpen(false)
                navigate('/portfolio')
              },
            })
          }
        />
      )}
    </ViewShell>
  )
}

function partyName(party: OtcParty): string {
  return party.name ?? formatActor(party.owner_type, party.owner_id)
}

function Metric({ label, value }: { label: string; value: string }) {
  return (
    <div>
      <p className="text-xs uppercase tracking-wider text-muted-foreground">{label}</p>
      <p className="font-medium">{value}</p>
    </div>
  )
}
