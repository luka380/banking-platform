import { useState } from 'react'
import { useParams, useNavigate } from 'react-router-dom'
import { Button } from '@/components/ui/button'
import { PaginationControls } from '@/components/shared/PaginationControls'
import { useAccountActivity } from '@/hooks/useAccounts'
import { parseApiError } from '@/lib/errors'
import { EmptyState, LoadingState, ViewShell } from '@/views/shared'
import { AccountActivityTable } from '@/views/accounts/components/AccountActivityTable'
import { formatCount } from '@/lib/utils/format'

const PAGE_SIZE = 20

export function AccountActivityView() {
  const { id } = useParams<{ id: string }>()
  const navigate = useNavigate()
  const accountId = Number(id) || 0
  const [page, setPage] = useState(1)

  const { data, isLoading, isError, error } = useAccountActivity(accountId, {
    page,
    page_size: PAGE_SIZE,
  })
  const totalPages = Math.max(1, Math.ceil((data?.total_count ?? 0) / PAGE_SIZE))
  const isForbidden = isError && parseApiError(error).status === 403

  return (
    <ViewShell
      title={
        <span className="flex items-center gap-3">
          <Button variant="ghost" size="sm" onClick={() => navigate('/accounts')}>
            ← Back
          </Button>
          Account Activity
        </span>
      }
    >
      {isLoading ? (
        <LoadingState />
      ) : isError ? (
        <EmptyState
          title={
            isForbidden
              ? "You don't have permission to view this account's activity."
              : 'Could not load activity.'
          }
          hint={
            isForbidden
              ? 'Only the account owner can see the activity of a personal account.'
              : undefined
          }
        />
      ) : data?.entries.length ? (
        <>
          <AccountActivityTable entries={data.entries} />
          <p className="text-sm text-muted-foreground mt-2">
            {formatCount(data.total_count, 'entry', 'entries')}
          </p>
          <PaginationControls page={page} totalPages={totalPages} onPageChange={setPage} />
        </>
      ) : (
        <EmptyState title="No activity found for this account." />
      )}
    </ViewShell>
  )
}
