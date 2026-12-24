import { useCallback, useState } from 'react'
import { Card, CardContent } from '@/components/ui/card'
import { FilterBar } from '@/components/ui/FilterBar'
import { PaginationControls } from '@/components/shared/PaginationControls'
import { useCancelOrder, useMyOrders } from '@/hooks/useOrders'
import { useListingMap } from '@/hooks/useSecurities'
import { formatCount } from '@/lib/utils/format'
import type { MyOrderFilters } from '@/types/order'
import type { FilterValues } from '@/types/filters'
import { ORDER_FILTER_FIELDS, toOrderFilters } from '@/views/orders/components/orderFilters'
import { OrderTable } from '@/views/orders/components/OrderTable'
import { EmptyState, LoadingState, ViewShell } from '@/views/shared'

const PAGE_SIZE = 10

export function MyOrdersView() {
  const [filterValues, setFilterValues] = useState<FilterValues>({})
  const [page, setPage] = useState(1)

  const apiFilters: MyOrderFilters = {
    ...toOrderFilters(filterValues),
    page,
    page_size: PAGE_SIZE,
  }

  const { data, isLoading } = useMyOrders(apiFilters)
  const securities = useListingMap()
  const totalPages = Math.max(1, Math.ceil((data?.total_count ?? 0) / PAGE_SIZE))
  const cancelMutation = useCancelOrder()

  const orders = data?.orders ?? []

  const handleFilterChange = (newFilters: FilterValues) => {
    setFilterValues(newFilters)
    setPage(1)
  }

  const handleCancel = useCallback(
    (id: number) => {
      cancelMutation.mutate(id)
    },
    [cancelMutation]
  )

  return (
    <ViewShell title="My Orders" subtitle="Orders you've placed; cancel any that are still open.">
      <FilterBar fields={ORDER_FILTER_FIELDS} values={filterValues} onChange={handleFilterChange} />

      <Card>
        <CardContent className="pt-6">
          {isLoading && <LoadingState />}
          {!isLoading && orders.length === 0 && <EmptyState title="No orders found." />}
          {!isLoading && orders.length > 0 && (
            <>
              <OrderTable orders={orders} securities={securities} onCancel={handleCancel} />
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
