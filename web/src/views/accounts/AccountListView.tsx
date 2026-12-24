import { useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { useClientAccounts } from '@/hooks/useAccounts'
import { usePayments } from '@/hooks/usePayments'
import { AccountCard } from '@/views/accounts/components/AccountCard'
import { RecentTransactions } from '@/views/accounts/components/RecentTransactions'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { Button } from '@/components/ui/button'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Label } from '@/components/ui/label'
import type { Payment } from '@/types/payment'
import { EmptyState, ViewShell } from '@/views/shared'

export function AccountListView() {
  const navigate = useNavigate()
  const { data: accountsData, isLoading } = useClientAccounts()
  const accounts = accountsData?.accounts ?? []
  const [sortBy, setSortBy] = useState<'date' | 'status'>('date')

  const { data: paymentsData } = usePayments({ page_size: 5 })

  const sortedTransactions = [...(paymentsData?.payments ?? [])].sort((a: Payment, b: Payment) => {
    if (sortBy === 'date') return new Date(b.timestamp).getTime() - new Date(a.timestamp).getTime()
    return a.status.localeCompare(b.status)
  })

  if (isLoading) {
    return (
      <ViewShell>
        <div className="space-y-4" data-testid="accounts-skeleton">
          <Skeleton className="h-8 w-48" />
          <div className="space-y-3">
            {Array.from({ length: 3 }).map((_, i) => (
              <Skeleton key={i} className="h-24 w-full rounded-xl" />
            ))}
          </div>
          <Skeleton className="h-40 w-full rounded-xl" />
        </div>
      </ViewShell>
    )
  }

  return (
    <ViewShell title="My Accounts" subtitle="Your bank accounts at EXBanka.">
      <div className="space-y-3">
        {accounts.map((account) => (
          <AccountCard
            key={account.id}
            account={account}
            onClick={() => navigate(`/accounts/${account.id}`)}
          />
        ))}
        {accounts.length === 0 && <EmptyState title="You have no active accounts." />}
      </div>

      {accounts.length > 0 && (
        <Card>
          <CardHeader className="flex flex-row items-center justify-between pb-2">
            <CardTitle className="text-base">Recent Transactions</CardTitle>
            <Button variant="outline" size="sm" onClick={() => navigate('/payments/history')}>
              All Payments
            </Button>
          </CardHeader>
          <CardContent>
            <div className="flex items-center gap-2 mb-2">
              <Label>Sort by:</Label>
              <Select value={sortBy} onValueChange={(v) => setSortBy(v as 'date' | 'status')}>
                <SelectTrigger className="w-40" aria-label="Sort by">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="date">Date</SelectItem>
                  <SelectItem value="status">Status</SelectItem>
                </SelectContent>
              </Select>
            </div>
            <RecentTransactions
              transactions={sortedTransactions}
              ownAccountNumbers={accounts.map((a) => a.account_number)}
            />
          </CardContent>
        </Card>
      )}
    </ViewShell>
  )
}
