import { useCallback, useState } from 'react'
import { Card, CardContent } from '@/components/ui/card'
import { FilterBar } from '@/components/ui/FilterBar'
import { PaginationControls } from '@/components/shared/PaginationControls'
import { useAllOrders, useApproveOrder, useDeclineOrder } from '@/hooks/useOrders'
import { useListingMap } from '@/hooks/useSecurities'
import { formatCount } from '@/lib/utils/format'
import type { AdminOrderFilters } from '@/types/order'
import type { FilterFieldDef, FilterValues } from '@/types/filters'
import { useOrderOwner } from '@/views/orders/components/useOrderOwner'
import { ORDER_FILTER_FIELDS, toOrderFilters } from '@/views/orders/components/orderFilters'
import { OrderTable } from '@/views/orders/components/OrderTable'
import { EmptyState, LoadingState, ViewShell } from '@/views/shared'

const PAGE_SIZE = 10

const FILTER_FIELDS: FilterFieldDef[] = [
  ...ORDER_FILTER_FIELDS,
  { key: 'agent_email', label: 'Email of the agent', type: 'text' },
]

export function AdminOrdersView() {
  const [filterValues, setFilterValues] = useState<FilterValues>({})
  const [page, setPage] = useState(1)

  const apiFilters: AdminOrderFilters = {
    ...toOrderFilters(filterValues),
    page,
    page_size: PAGE_SIZE,
    agent_email: (filterValues.agent_email as string) || undefined,
  }

  const { data, isLoading } = useAllOrders(apiFilters)
  const securities = useListingMap()
  const totalPages = Math.max(1, Math.ceil((data?.total_count ?? 0) / PAGE_SIZE))
  const placedBy = useOrderOwner()
  const approveMutation = useApproveOrder()
  const declineMutation = useDeclineOrder()

  const orders = data?.orders ?? []

  const handleFilterChange = (newFilters: FilterValues) => {
    setFilterValues(newFilters)
    setPage(1)
  }

  const handleApprove = useCallback(
    (id: number) => {
      approveMutation.mutate(id)
    },
    [approveMutation]
  )

  const handleDecline = useCallback(
    (id: number) => {
      declineMutation.mutate(id)
    },
    [declineMutation]
  )

  return (
    <ViewShell
      title="Order Approval"
      subtitle="Every order of clients, agents and funds. Approve or decline the pending ones."
    >
      <FilterBar fields={FILTER_FIELDS} values={filterValues} onChange={handleFilterChange} />

      <Card>
        <CardContent className="pt-6">
          {isLoading && <LoadingState />}
          {!isLoading && orders.length === 0 && <EmptyState title="No orders found." />}
          {!isLoading && orders.length > 0 && (
            <>
              <OrderTable
                placedBy={placedBy}
                orders={orders}
                securities={securities}
                onApprove={handleApprove}
                onDecline={handleDecline}
              />
              <p className="text-sm text-muted-foreground mt-2">
                {formatCount(data?.total_count ?? 0, 'order')}
              </p>
              <PaginationControls page={page} totalPages={totalPages} onPageChange={setPage} />
            </>
          )}
        </CardContent>
      </Card>
    </ViewShell>
  )
}
