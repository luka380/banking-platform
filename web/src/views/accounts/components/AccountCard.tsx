import { Card, CardContent } from '@/components/ui/card'
import { StatusBadge } from '@/components/shared/StatusBadge'
import { formatAccountNumber, formatCurrency, formatLabel } from '@/lib/utils/format'
import type { Account } from '@/types/account'

interface AccountCardProps {
  account: Account
  onClick?: () => void
}

export function AccountCard({ account, onClick }: AccountCardProps) {
  return (
    <Card
      className={onClick ? 'cursor-pointer hover:bg-accent/50 transition-colors' : ''}
      onClick={onClick}
    >
      <CardContent className="p-4">
        <div className="flex items-start justify-between gap-4">
          <div className="space-y-1">
            {account.account_name && <p className="font-semibold">{account.account_name}</p>}
            <p className="text-sm text-muted-foreground font-mono">
              {formatAccountNumber(account.account_number)}
            </p>
            <p className="text-sm text-muted-foreground">
              {account.account_kind === 'foreign' ? 'Foreign currency' : 'Current'} account •{' '}
              {account.currency_code}
            </p>
          </div>
          <div className="text-right space-y-1">
            <p className="text-lg font-bold">
              {formatCurrency(account.available_balance, account.currency_code)}
            </p>
            <StatusBadge status={account.status}>{formatLabel(account.status)}</StatusBadge>
          </div>
        </div>
      </CardContent>
    </Card>
  )
}
