import { useQuery, useMutation } from '@tanstack/react-query'
import { getExchangeRates, convertCurrency } from '@/lib/api/exchange'
import type { ConvertCurrencyRequest } from '@/types/exchange'

export function useExchangeRates() {
  return useQuery({
    queryKey: ['exchange-rates'],
    queryFn: getExchangeRates,
  })
}

export function useConvertCurrency() {
  return useMutation({
    mutationFn: (params: ConvertCurrencyRequest) => convertCurrency(params),
  })
}
