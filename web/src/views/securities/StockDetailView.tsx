import { useState } from 'react'
import { useNavigate, useParams } from 'react-router-dom'
import { Button } from '@/components/ui/button'
import { useAppSelector } from '@/hooks/useAppSelector'
import { useAllOptions, useStock, useStockHistory } from '@/hooks/useSecurities'
import { selectUserType } from '@/store/selectors/authSelectors'
import {
  formatChange,
  formatCurrency,
  formatNumber,
  formatPrice,
  formatShare,
} from '@/lib/utils/format'
import type { PriceHistoryPeriod } from '@/types/security'
import { OptionsChain } from '@/views/securities/components/OptionsChain'
import { PriceChart } from '@/views/securities/components/PriceChart'
import { SecurityInfoPanel } from '@/views/securities/components/SecurityInfoPanel'
import { EmptyState, LoadingState, ViewShell } from '@/views/shared'

export function StockDetailView() {
  const { id } = useParams<{ id: string }>()
  const navigate = useNavigate()
  const stockId = Number(id) || 0
  const [period, setPeriod] = useState<PriceHistoryPeriod>('month')
  const [optionDate, setOptionDate] = useState('')

  // GET /securities/options is an employee-only route; a client opening this
  // page must not trigger it (403). Clients simply don't see the options chain.
  const isClient = useAppSelector(selectUserType) === 'client'

  const { data: stock, isLoading } = useStock(stockId)
  const { data: history, isLoading: historyLoading } = useStockHistory(stockId, { period })
  const { data: options = [] } = useAllOptions(stockId, !isClient)

  if (isLoading) {
    return (
      <ViewShell>
        <LoadingState />
      </ViewShell>
    )
  }
  if (!stock) {
    return (
      <ViewShell title="Stock">
        <EmptyState title="Stock not found." />
      </ViewShell>
    )
  }

  const infoEntries = [
    { label: 'Ticker', value: stock.ticker },
    { label: 'Name', value: stock.name },
    { label: 'Price', value: formatPrice(stock.price, stock.currency) },
    { label: 'Change', value: formatChange(stock.change) },
    { label: 'Volume', value: formatNumber(stock.volume) },
    { label: 'Exchange', value: stock.exchange_acronym },
    { label: 'Market Cap', value: formatCurrency(stock.market_cap, stock.currency) },
    { label: 'Dividend Yield', value: formatShare(stock.dividend_yield) },
    {
      label: 'Maintenance Margin',
      value: formatCurrency(stock.maintenance_margin, stock.currency),
    },
    {
      label: 'Initial Margin Cost',
      value: formatCurrency(stock.initial_margin_cost, stock.currency),
    },
  ]

  const settlementDates = [...new Set(options.map((o) => o.settlement_date))].sort()
  const selectedDate = optionDate || settlementDates[0]

  return (
    <ViewShell
      title={`${stock.ticker} — ${stock.name}`}
      actions={
        <Button
          onClick={() =>
            navigate(
              `/securities/order/new?listingId=${stock.listing_id ?? stock.id}&direction=buy`
            )
          }
        >
          Buy
        </Button>
      }
    >
      <PriceChart
        data={history?.history ?? []}
        selectedPeriod={period}
        onPeriodChange={setPeriod}
        isLoading={historyLoading}
      />

      <SecurityInfoPanel entries={infoEntries} />

      {settlementDates.length > 0 && (
        <div className="mt-2">
          <h2 className="text-xl font-bold mb-4">Options Chain</h2>
          <OptionsChain
            options={options.filter((o) => o.settlement_date === selectedDate)}
            sharePrice={stock.price}
            settlementDates={settlementDates}
            selectedDate={selectedDate}
            onDateChange={setOptionDate}
          />
        </div>
      )}
    </ViewShell>
  )
}
