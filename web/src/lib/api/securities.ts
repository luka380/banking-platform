import { apiClient } from '@/lib/api/axios'
import { tracked } from '@/lib/unconfirmed'
import type {
  ForexFilters,
  ForexListResponse,
  ForexPair,
  FuturesContract,
  FuturesFilters,
  FuturesListResponse,
  Option,
  OptionsFilters,
  OptionsListResponse,
  PriceHistoryFilters,
  PriceHistoryResponse,
  Stock,
  StockFilters,
  StockListResponse,
  CreateOptionOrderPayload,
  ExerciseOptionResponse,
} from '@/types/security'
import type { Order } from '@/types/order'

function flattenListing<T>(item: T): T {
  const raw = item as unknown as Record<string, unknown>
  if (raw && typeof raw === 'object' && 'listing' in raw && raw.listing) {
    const { listing, ...rest } = raw
    const { id: listingId, ...listingRest } = listing as Record<string, unknown>
    return {
      ...rest,
      ...listingRest,
      ...(listingId !== undefined ? { listing_id: listingId } : {}),
    } as T
  }
  return item
}

export async function getStocks(filters: StockFilters = {}): Promise<StockListResponse> {
  const { data } = await apiClient.get<StockListResponse>('/securities/stocks', {
    params: filters,
  })
  return { ...data, stocks: (data.stocks ?? []).map(flattenListing) }
}

export async function getStock(id: number): Promise<Stock> {
  const { data } = await apiClient.get<Stock>(`/securities/stocks/${id}`)
  return flattenListing(data)
}

export async function getStockHistory(
  id: number,
  filters: PriceHistoryFilters = {}
): Promise<PriceHistoryResponse> {
  const { data } = await apiClient.get<PriceHistoryResponse>(`/securities/stocks/${id}/history`, {
    params: filters,
  })
  return { ...data, history: data.history ?? [] }
}

export async function getFutures(filters: FuturesFilters = {}): Promise<FuturesListResponse> {
  const { data } = await apiClient.get<FuturesListResponse>('/securities/futures', {
    params: filters,
  })
  return { ...data, futures: (data.futures ?? []).map(flattenListing) }
}

export async function getFuture(id: number): Promise<FuturesContract> {
  const { data } = await apiClient.get<FuturesContract>(`/securities/futures/${id}`)
  return flattenListing(data)
}

export async function getFutureHistory(
  id: number,
  filters: PriceHistoryFilters = {}
): Promise<PriceHistoryResponse> {
  const { data } = await apiClient.get<PriceHistoryResponse>(`/securities/futures/${id}/history`, {
    params: filters,
  })
  return { ...data, history: data.history ?? [] }
}

export async function getForexPairs(filters: ForexFilters = {}): Promise<ForexListResponse> {
  const { data } = await apiClient.get<ForexListResponse>('/securities/forex', {
    params: filters,
  })
  return { ...data, forex_pairs: (data.forex_pairs ?? []).map(flattenListing) }
}

export async function getForexPair(id: number): Promise<ForexPair> {
  const { data } = await apiClient.get<ForexPair>(`/securities/forex/${id}`)
  return flattenListing(data)
}

export async function getForexHistory(
  id: number,
  filters: PriceHistoryFilters = {}
): Promise<PriceHistoryResponse> {
  const { data } = await apiClient.get<PriceHistoryResponse>(`/securities/forex/${id}/history`, {
    params: filters,
  })
  return { ...data, history: data.history ?? [] }
}

export async function getOptions(filters: OptionsFilters): Promise<OptionsListResponse> {
  const { data } = await apiClient.get<OptionsListResponse>('/securities/options', {
    params: filters,
  })
  return { ...data, options: (data.options ?? []).map(flattenListing) }
}

/** Every option of a stock; the server sends at most 100 at a time. */
export async function getAllOptions(stockId: number): Promise<Option[]> {
  const first = await getOptions({ stock_id: stockId, page: 1, page_size: 100 })
  const pageCount = Math.ceil(first.total_count / 100)
  const others = await Promise.all(
    Array.from({ length: Math.max(0, pageCount - 1) }, (_, i) =>
      getOptions({ stock_id: stockId, page: i + 2, page_size: 100 })
    )
  )
  return [first, ...others].flatMap((page) => page.options)
}

export async function getOption(id: number): Promise<Option> {
  const { data } = await apiClient.get<Option>(`/securities/options/${id}`)
  return flattenListing(data)
}

export async function createOptionOrder(
  optionId: number,
  payload: CreateOptionOrderPayload
): Promise<Order> {
  const { data } = await tracked('order', (config) =>
    apiClient.post<Order>(`/options/${optionId}/orders`, payload, config)
  )
  return data
}

export async function exerciseOption(optionId: number): Promise<ExerciseOptionResponse> {
  const { data } = await apiClient.post<ExerciseOptionResponse>(`/options/${optionId}/exercise`)
  return data
}
