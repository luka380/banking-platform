import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { useMemo } from 'react'
import { useAppSelector } from '@/hooks/useAppSelector'
import { selectUserType } from '@/store/selectors/authSelectors'
import {
  getStocks,
  getStock,
  getStockHistory,
  getFutures,
  getFuture,
  getFutureHistory,
  getForexPairs,
  getForexPair,
  getForexHistory,
  getOptions,
  getAllOptions,
  getOption,
  createOptionOrder,
  exerciseOption,
} from '@/lib/api/securities'
import type { TradedSecurity } from '@/lib/utils/trading'
import type {
  StockFilters,
  FuturesFilters,
  ForexFilters,
  OptionsFilters,
  PriceHistoryFilters,
  CreateOptionOrderPayload,
} from '@/types/security'

export function useStocks(filters: StockFilters = {}) {
  return useQuery({ queryKey: ['stocks', filters], queryFn: () => getStocks(filters) })
}

export function useStock(id: number) {
  return useQuery({ queryKey: ['stock', id], queryFn: () => getStock(id), enabled: id > 0 })
}

export function useStockHistory(id: number, filters: PriceHistoryFilters = {}) {
  return useQuery({
    queryKey: ['stock-history', id, filters],
    queryFn: () => getStockHistory(id, filters),
    enabled: id > 0,
    refetchInterval: 60_000,
  })
}

export function useFutures(filters: FuturesFilters = {}) {
  return useQuery({ queryKey: ['futures', filters], queryFn: () => getFutures(filters) })
}

export function useFuture(id: number) {
  return useQuery({ queryKey: ['future', id], queryFn: () => getFuture(id), enabled: id > 0 })
}

export function useFutureHistory(id: number, filters: PriceHistoryFilters = {}) {
  return useQuery({
    queryKey: ['future-history', id, filters],
    queryFn: () => getFutureHistory(id, filters),
    enabled: id > 0,
    refetchInterval: 60_000,
  })
}

export function useForexPairs(filters: ForexFilters = {}, enabled = true) {
  return useQuery({
    queryKey: ['forex', filters],
    queryFn: () => getForexPairs(filters),
    enabled,
  })
}

export function useForexPair(id: number) {
  return useQuery({
    queryKey: ['forex-pair', id],
    queryFn: () => getForexPair(id),
    enabled: id > 0,
  })
}

export function useForexHistory(id: number, filters: PriceHistoryFilters = {}) {
  return useQuery({
    queryKey: ['forex-history', id, filters],
    queryFn: () => getForexHistory(id, filters),
    enabled: id > 0,
    refetchInterval: 60_000,
  })
}

export function useOptions(filters: OptionsFilters, enabled = true) {
  return useQuery({
    queryKey: ['options', filters],
    queryFn: () => getOptions(filters),
    enabled: enabled && filters.stock_id > 0,
  })
}

export function useAllOptions(stockId: number, enabled: boolean) {
  return useQuery({
    queryKey: ['all-options', stockId],
    queryFn: () => getAllOptions(stockId),
    enabled: enabled && stockId > 0,
    refetchInterval: 60_000,
  })
}

export function useOption(id: number) {
  return useQuery({
    queryKey: ['option', id],
    queryFn: () => getOption(id),
    enabled: id > 0,
  })
}

export function useCreateOptionOrder() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ optionId, payload }: { optionId: number; payload: CreateOptionOrderPayload }) =>
      createOptionOrder(optionId, payload),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['my-orders'] })
      qc.invalidateQueries({ queryKey: ['portfolio'] })
    },
  })
}

export function useExerciseOption() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (optionId: number) => exerciseOption(optionId),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['portfolio'] })
      qc.invalidateQueries({ queryKey: ['my-orders'] })
    },
  })
}

export interface ListingOption {
  listing_id: number
  label: string
}

/**
 * Returns available listing options for a given security type and ticker.
 * Used by the sell order form so the user can pick which venue to sell on.
 */
export function useListingsForSell(
  securityType: string | undefined,
  ticker: string | undefined
): ListingOption[] {
  const { data: stocksData } = useStocks(
    securityType === 'stock' && ticker ? { search: ticker, page_size: 50 } : {}
  )
  const { data: futuresData } = useFutures(
    securityType === 'futures' && ticker ? { search: ticker, page_size: 50 } : {}
  )

  return useMemo(() => {
    if (securityType === 'stock') {
      return (stocksData?.stocks ?? [])
        .filter((s) => s.listing_id !== undefined && s.ticker === ticker)
        .map((s) => ({
          listing_id: s.listing_id!,
          label: `${s.exchange_acronym} — ${s.ticker}`,
        }))
    }
    if (securityType === 'futures') {
      return (futuresData?.futures ?? [])
        .filter((f) => f.listing_id !== undefined && f.ticker === ticker)
        .map((f) => ({
          listing_id: f.listing_id!,
          label: `${f.exchange_acronym} — ${f.ticker}`,
        }))
    }
    return []
  }, [securityType, ticker, stocksData, futuresData])
}

/** Everything the app shows about a listing, by the id of the listing. */
export function useListingMap(): Map<number, TradedSecurity> {
  // Forex is only for employees; clients must never call the forex API
  // (this hook backs My Orders, Portfolio, Price Alerts, Recurring Orders).
  const isClient = useAppSelector(selectUserType) === 'client'
  const { data: stocksData } = useStocks({ page_size: 500 })
  const { data: futuresData } = useFutures({ page_size: 500 })
  const { data: forexData } = useForexPairs({ page_size: 500 }, !isClient)

  return useMemo(() => {
    const map = new Map<number, TradedSecurity>()
    // The bank counts the price of stocks and futures per unit.
    for (const s of [...(stocksData?.stocks ?? []), ...(futuresData?.futures ?? [])])
      if (s.listing_id != null) map.set(s.listing_id, { ...toSecurity(s), contractSize: 1 })
    for (const fx of forexData?.forex_pairs ?? [])
      if (fx.listing_id != null)
        map.set(fx.listing_id, {
          ...toSecurity({ ...fx, currency: fx.quote_currency }),
          contractSize: fx.contract_size,
        })
    return map
  }, [stocksData, futuresData, forexData])
}

function toSecurity({ ticker, name, price, currency }: Omit<TradedSecurity, 'contractSize'>) {
  return { ticker, name, price, currency }
}
