import { useState } from 'react'
import { Card, CardContent } from '@/components/ui/card'
import { FilterBar } from '@/components/ui/FilterBar'
import { PaginationControls } from '@/components/shared/PaginationControls'
import { useClientAccounts } from '@/hooks/useAccounts'
import { usePayments } from '@/hooks/usePayments'
import { PAYMENT_STATUSES } from '@/lib/utils/payment'
import { amountFilter } from '@/lib/utils/validation'
import type { PaymentFilters as PaymentFiltersType } from '@/types/payment'
import type { FilterFieldDef, FilterValues } from '@/types/filters'
import { PaymentHistoryTable } from '@/views/payments/components/PaymentHistoryTable'
import { LoadingState, ViewShell } from '@/views/shared'

const PAGE_SIZE = 10

const PAYMENT_FILTER_FIELDS: FilterFieldDef[] = [
  { key: 'date_from', label: 'From Date', type: 'date' },
  { key: 'date_to', label: 'To Date', type: 'date' },
  {
    key: 'status_filter',
    label: 'Status',
    type: 'multiselect',
    options: [...PAYMENT_STATUSES],
  },
  { key: 'amount_min', label: 'Min Amount', type: 'amount' },
  { key: 'amount_max', label: 'Max Amount', type: 'amount' },
]

export function PaymentHistoryView() {
  const [filterValues, setFilterValues] = useState<FilterValues>({})
  const [page, setPage] = useState(1)

  const handleFilterChange = (newFilters: FilterValues) => {
    setFilterValues(newFilters)
    setPage(1)
  }

  const apiFilters: PaymentFiltersType = {
    date_from: (filterValues.date_from as string) || undefined,
    date_to: (filterValues.date_to as string) || undefined,
    status_filter: (filterValues.status_filter as string[])?.join(',') || undefined,
    amount_min: amountFilter(filterValues.amount_min),
    amount_max: amountFilter(filterValues.amount_max),
    page,
    page_size: PAGE_SIZE,
  }

  const { data, isLoading } = usePayments(apiFilters)
  const { data: accountsData } = useClientAccounts()
  const ownAccountNumbers = (accountsData?.accounts ?? []).map((a) => a.account_number)
  const payments = data?.payments ?? []
  const totalPages = Math.max(1, Math.ceil((data?.total ?? 0) / PAGE_SIZE))

  return (
    <ViewShell title="Payment History" subtitle="Payments you sent and received.">
      <FilterBar
        fields={PAYMENT_FILTER_FIELDS}
        values={filterValues}
        onChange={handleFilterChange}
      />
      <Card>
        <CardContent className="pt-6">
          {isLoading ? (
            <LoadingState />
          ) : (
            <>
              <PaymentHistoryTable payments={payments} ownAccountNumbers={ownAccountNumbers} />
              <PaginationControls page={page} totalPages={totalPages} onPageChange={setPage} />
            </>
          )}
        </CardContent>
      </Card>
    </ViewShell>
  )
}
