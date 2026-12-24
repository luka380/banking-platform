import { cn } from '@/lib/utils'
import { formatNumber, formatPercent } from '@/lib/utils/format'
import { signClass } from '@/views/funds/components/signClass'
import type { Fund } from '@/types/fund'

interface FundRiskMetricsProps {
  fund: Fund
}

export function FundRiskMetrics({ fund }: FundRiskMetricsProps) {
  if (fund.metrics_available === false) {
    return (
      <p className="text-sm text-muted-foreground mb-6" data-testid="fund-risk-unavailable">
        Risk &amp; return metrics aren&apos;t available yet — they appear once the fund has enough
        daily values.
      </p>
    )
  }

  return (
    <div className="grid grid-cols-1 min-[420px]:grid-cols-2 md:grid-cols-4 gap-4 mb-6">
      <Stat
        label="Annualized return"
        value={formatPercent(fund.annualized_return_pct)}
        valueClassName={signClass(fund.annualized_return_pct)}
      />
      <Stat label="Volatility" value={formatPercent(fund.volatility_pct)} />
      <Stat label="Reward to variability" value={formatNumber(fund.reward_to_variability, 2, 2)} />
      <Stat
        label="Max drawdown"
        value={formatPercent(fund.max_drawdown_pct)}
        valueClassName={signClass(fund.max_drawdown_pct)}
      />
    </div>
  )
}

function Stat({
  label,
  value,
  valueClassName,
}: {
  label: string
  value: string
  valueClassName?: string
}) {
  return (
    <div className="rounded-lg border p-4">
      <p className="text-xs uppercase tracking-wider text-muted-foreground">{label}</p>
      <p className={cn('text-lg font-semibold', valueClassName)}>{value}</p>
    </div>
  )
}
