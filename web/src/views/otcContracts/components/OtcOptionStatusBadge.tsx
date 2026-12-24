import { formatLabel } from '@/lib/utils/format'
import type { OtcOfferStatus, OptionContractStatus } from '@/types/otcOption'

const COLOR: Record<string, string> = {
  // legacy /otc/offers statuses, kept for forward-compat
  PENDING: 'bg-amber-500/15 text-amber-700 dark:text-amber-300',
  ACCEPTED: 'bg-emerald-500/15 text-emerald-700 dark:text-emerald-300',
  REJECTED: 'bg-destructive/15 text-destructive',
  EXPIRED: 'bg-muted text-muted-foreground',
  // /otc/options listing statuses (Phase 8)
  open: 'bg-amber-500/15 text-amber-700 dark:text-amber-300',
  consumed: 'bg-emerald-500/15 text-emerald-700 dark:text-emerald-300',
  cancelled: 'bg-destructive/15 text-destructive',
  expired: 'bg-muted text-muted-foreground',
  // contract statuses
  ACTIVE: 'bg-emerald-500/15 text-emerald-700 dark:text-emerald-300',
  EXERCISING: 'bg-amber-500/15 text-amber-700 dark:text-amber-300',
  FAILED: 'bg-destructive/15 text-destructive',
  EXERCISED: 'bg-accent-2/15 text-accent-2-foreground',
}

interface OtcOptionStatusBadgeProps {
  status: OtcOfferStatus | OptionContractStatus
}

export function OtcOptionStatusBadge({ status }: OtcOptionStatusBadgeProps) {
  const cls = COLOR[status] ?? 'bg-muted text-muted-foreground'
  return (
    <span
      className={`inline-flex items-center px-2 py-0.5 rounded-full text-xs font-medium ${cls}`}
    >
      {formatLabel(status)}
    </span>
  )
}
