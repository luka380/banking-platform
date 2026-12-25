import { apiClient } from '@/lib/api/axios'
import { tracked } from '@/lib/unconfirmed'
import type {
  Fund,
  FundFilters,
  FundListResponse,
  FundDetailResponse,
  CreateFundPayload,
  InvestPayload,
  RedeemPayload,
  FundContribution,
  MyFundPositionsResponse,
} from '@/types/fund'

export async function getFunds(filters: FundFilters = {}): Promise<FundListResponse> {
  const { data } = await apiClient.get<FundListResponse>('/investment-funds', {
    params: filters,
  })
  return { ...data, funds: data.funds ?? [] }
}

export async function getFund(id: number): Promise<FundDetailResponse> {
  const { data } = await apiClient.get<FundDetailResponse>(`/investment-funds/${id}`)
  return {
    ...data,
    holdings: data.holdings ?? [],
  }
}

export async function createFund(payload: CreateFundPayload): Promise<{ fund: Fund }> {
  const { data } = await apiClient.post<{ fund: Fund }>('/investment-funds', payload)
  return data
}

export async function investInFund(
  id: number,
  payload: InvestPayload
): Promise<{ contribution: FundContribution }> {
  const { data } = await tracked('fundInvestment', (config) =>
    apiClient.post<{ contribution: FundContribution }>(
      `/investment-funds/${id}/invest`,
      payload,
      config
    )
  )
  return data
}

export async function redeemFromFund(
  id: number,
  payload: RedeemPayload
): Promise<{ contribution: FundContribution }> {
  const { data } = await tracked('fundPayout', (config) =>
    apiClient.post<{ contribution: FundContribution }>(
      `/investment-funds/${id}/redeem`,
      payload,
      config
    )
  )
  return data
}

export async function getMyFundPositions(): Promise<MyFundPositionsResponse> {
  const { data } = await apiClient.get<MyFundPositionsResponse>('/me/investment-funds')
  return { positions: data.positions ?? [] }
}
