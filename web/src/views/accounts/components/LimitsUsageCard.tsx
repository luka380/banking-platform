import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { compareDecimals, isDecimal } from '@/lib/utils/decimal'
import { formatCurrency } from '@/lib/utils/format'

interface LimitsUsageCardProps {
  dailyLimit: string | undefined
  monthlyLimit: string | undefined
  dailySpending: string | undefined
  monthlySpending: string | undefined
  currency: string
}

function getProgressColor(percentage: number): string {
  if (percentage >= 90) return 'bg-red-500'
  if (percentage >= 70) return 'bg-yellow-500'
  return 'bg-green-500'
}

function LimitRow({
  label,
  spent,
  limit,
  currency,
}: {
  label: string
  spent: string | undefined
  limit: string | undefined
  currency: string
}) {
  if (!isDecimal(limit) || compareDecimals(limit, '0') === 0) {
    return (
      <div className="space-y-1">
        <span className="text-sm font-medium">{label}</span>
        <p className="text-sm text-muted-foreground">No limit configured</p>
      </div>
    )
  }

  const spentAmount = isDecimal(spent) ? spent : '0'
  // Only the length of the bar, so rounding does not matter here.
  const percentage = Math.min(Math.round((Number(spentAmount) / Number(limit)) * 100), 100)

  return (
    <div className="space-y-1">
      <div className="flex justify-between gap-4 text-sm">
        <span className="font-medium">{label}</span>
        <span className="text-right text-muted-foreground">
          {formatCurrency(spentAmount, currency)} / {formatCurrency(limit, currency)} ({percentage}
          %)
        </span>
      </div>
      <div className="h-2 rounded-full bg-gray-200 dark:bg-gray-700">
        <div
          data-testid="progress-fill"
          className={`h-2 rounded-full transition-all ${getProgressColor(percentage)}`}
          style={{ width: `${percentage}%` }}
        />
      </div>
    </div>
  )
}

export function LimitsUsageCard({
  dailyLimit,
  monthlyLimit,
  dailySpending,
  monthlySpending,
  currency,
}: LimitsUsageCardProps) {
  return (
    <Card>
      <CardHeader>
        <CardTitle>Spending Limits</CardTitle>
      </CardHeader>
      <CardContent className="space-y-4">
        <LimitRow label="Daily" spent={dailySpending} limit={dailyLimit} currency={currency} />
        <LimitRow
          label="Monthly"
          spent={monthlySpending}
          limit={monthlyLimit}
          currency={currency}
        />
      </CardContent>
    </Card>
  )
}
