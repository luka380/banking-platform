import { apiClient } from '@/lib/api/axios'
import type { ExchangeRate, ConversionResult, ConvertCurrencyRequest } from '@/types/exchange'

export async function getExchangeRates(): Promise<ExchangeRate[]> {
  const response = await apiClient.get<{ rates: ExchangeRate[] }>('/exchange/rates')
  return response.data.rates
}

export async function convertCurrency(params: ConvertCurrencyRequest): Promise<ConversionResult> {
  const response = await apiClient.post<ConversionResult>('/exchange/calculate', {
    fromCurrency: params.from_currency,
    toCurrency: params.to_currency,
    amount: params.amount,
  })
  return response.data
}
