import { formatRsd } from '@/lib/utils/format'
import type { PortfolioSummary } from '@/types/portfolio'

interface PortfolioSummaryCardProps {
  summary: PortfolioSummary
}

export function PortfolioSummaryCard({ summary }: PortfolioSummaryCardProps) {
  return (
    <div className="grid grid-cols-1 min-[420px]:grid-cols-2 md:grid-cols-4 gap-4 mb-6">
      <div className="rounded-lg border p-4">
        <p className="text-sm text-muted-foreground">Unrealised profit</p>
        <p className="text-xl font-bold">{formatRsd(summary.unrealized_profit)}</p>
      </div>
      <div className="rounded-lg border p-4">
        <p className="text-sm text-muted-foreground">Realised profit, all time</p>
        <p className="text-xl font-bold">{formatRsd(summary.realized_profit_lifetime_rsd)}</p>
      </div>
      <div className="rounded-lg border p-4">
        <p className="text-sm text-muted-foreground">Tax paid this year</p>
        <p className="text-xl font-bold">{formatRsd(summary.tax_paid_this_year)}</p>
      </div>
      <div className="rounded-lg border p-4">
        <p className="text-sm text-muted-foreground">Open positions</p>
        <p className="text-xl font-bold">{summary.open_positions_count}</p>
      </div>
    </div>
  )
}
