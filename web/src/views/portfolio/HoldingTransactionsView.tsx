import { useState } from 'react'
import { useParams, useNavigate } from 'react-router-dom'
import { Button } from '@/components/ui/button'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { PaginationControls } from '@/components/shared/PaginationControls'
import { useHoldingTransactions } from '@/hooks/usePortfolio'
import { EmptyState, LoadingState, ViewShell } from '@/views/shared'
import { DirectionBadge } from '@/components/shared/DirectionBadge'
import { formatCurrency, formatDateTime, formatPrice } from '@/lib/utils/format'

const PAGE_SIZE = 10

export function HoldingTransactionsView() {
  const { id } = useParams<{ id: string }>()
  const navigate = useNavigate()
  const holdingId = Number(id) || 0
  const [page, setPage] = useState(1)

  const { data, isLoading } = useHoldingTransactions(holdingId, { page, page_size: PAGE_SIZE })
  const totalPages = Math.max(1, Math.ceil((data?.total_count ?? 0) / PAGE_SIZE))

  return (
    <ViewShell
      title={
        <span className="flex items-center gap-3">
          <Button variant="ghost" size="sm" onClick={() => navigate('/portfolio')}>
            ← Back
          </Button>
          Holding Transactions
        </span>
      }
    >
      {isLoading ? (
        <LoadingState />
      ) : data?.transactions.length ? (
        <>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Date</TableHead>
                <TableHead>Ticker</TableHead>
                <TableHead>Direction</TableHead>
                <TableHead>Quantity</TableHead>
                <TableHead>Price per Unit</TableHead>
                <TableHead>Amount</TableHead>
                <TableHead>Amount on the Account</TableHead>
                <TableHead>Exchange Rate</TableHead>
                <TableHead>Commission</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {data.transactions.map((txn) => (
                <TableRow key={txn.id}>
                  <TableCell>{formatDateTime(txn.executed_at)}</TableCell>
                  <TableCell className="font-mono font-semibold">{txn.ticker}</TableCell>
                  <TableCell>
                    <DirectionBadge direction={txn.direction} />
                  </TableCell>
                  <TableCell>{txn.quantity}</TableCell>
                  <TableCell>{formatPrice(txn.price_per_unit, txn.native_currency)}</TableCell>
                  <TableCell>{formatCurrency(txn.native_amount, txn.native_currency)}</TableCell>
                  <TableCell>
                    {formatCurrency(txn.converted_amount, txn.account_currency)}
                  </TableCell>
                  <TableCell>{formatPrice(txn.fx_rate)}</TableCell>
                  <TableCell>{formatCurrency(txn.commission, txn.account_currency)}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
          <p className="text-sm text-muted-foreground mt-2">{data.total_count} transactions</p>
          <PaginationControls page={page} totalPages={totalPages} onPageChange={setPage} />
        </>
      ) : (
        <EmptyState title="No transactions found for this holding." />
      )}
    </ViewShell>
  )
}
