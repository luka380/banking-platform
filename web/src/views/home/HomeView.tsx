import { useNavigate } from 'react-router-dom'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { useClientAccounts } from '@/hooks/useAccounts'
import { useClientMe } from '@/hooks/useClients'
import { usePayments } from '@/hooks/usePayments'
import { AccountCard } from '@/views/accounts/components/AccountCard'
import { QuickPayment } from '@/views/home/components/QuickPayment'
import { ExchangeCalculator } from '@/views/home/components/ExchangeCalculator'
import { RecentTransactions } from '@/views/accounts/components/RecentTransactions'
import { ViewShell } from '@/views/shared'

export function HomeView() {
  const navigate = useNavigate()
  const { data: client } = useClientMe()
  const { data: accountsData, isLoading } = useClientAccounts()
  const accounts = accountsData?.accounts ?? []

  const { data: paymentsData } = usePayments({ page_size: 5 })
  const recentTransactions = paymentsData?.payments ?? []

  return (
    <ViewShell
      title={client ? `Welcome, ${client.first_name}!` : 'Welcome!'}
      subtitle="Your accounts overview"
    >
      <div className="grid gap-4 md:grid-cols-2">
        <Card>
          <CardHeader>
            <CardTitle className="text-sm">Quick Actions</CardTitle>
          </CardHeader>
          <CardContent>
            <QuickPayment />
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle className="text-sm">Currency Exchange</CardTitle>
          </CardHeader>
          <CardContent>
            <ExchangeCalculator />
          </CardContent>
        </Card>
      </div>

      <div className="space-y-3">
        <h2 className="text-lg font-semibold">My Accounts</h2>
        {isLoading && (
          <div className="space-y-3" data-testid="home-accounts-skeleton">
            {Array.from({ length: 2 }).map((_, i) => (
              <Skeleton key={i} className="h-24 w-full rounded-xl" />
            ))}
          </div>
        )}
        {accounts.map((account) => (
          <AccountCard
            key={account.id}
            account={account}
            onClick={() => navigate(`/accounts/${account.id}`)}
          />
        ))}
        {!isLoading && accounts.length === 0 && (
          <p className="text-muted-foreground">You have no active accounts.</p>
        )}
      </div>

      {accounts.length > 0 && (
        <Card>
          <CardHeader>
            <CardTitle className="text-sm">Recent Transactions</CardTitle>
          </CardHeader>
          <CardContent>
            <RecentTransactions
              transactions={recentTransactions}
              ownAccountNumbers={accounts.map((a) => a.account_number)}
            />
          </CardContent>
        </Card>
      )}
    </ViewShell>
  )
}
