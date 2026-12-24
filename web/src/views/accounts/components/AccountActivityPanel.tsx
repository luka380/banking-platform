import { useState } from 'react'
import { PaginationControls } from '@/components/shared/PaginationControls'
import { LoadingSpinner } from '@/components/shared/LoadingSpinner'
import { useAccountActivity } from '@/hooks/useAccounts'
import { AccountActivityTable } from '@/views/accounts/components/AccountActivityTable'

const PAGE_SIZE = 20

interface AccountActivityPanelProps {
  accountId: number
}

export function AccountActivityPanel({ accountId }: AccountActivityPanelProps) {
  const [page, setPage] = useState(1)
  const { data, isLoading } = useAccountActivity(accountId, { page, page_size: PAGE_SIZE })
  const totalPages = Math.max(1, Math.ceil((data?.total_count ?? 0) / PAGE_SIZE))

  if (isLoading) return <LoadingSpinner />

  if (!data?.entries.length) {
    return <p className="text-sm text-muted-foreground">No activity yet.</p>
  }

  return (
    <>
      <AccountActivityTable entries={data.entries} />
      <p className="text-sm text-muted-foreground mt-2">{data.total_count} entries</p>
      <PaginationControls page={page} totalPages={totalPages} onPageChange={setPage} />
    </>
  )
}
