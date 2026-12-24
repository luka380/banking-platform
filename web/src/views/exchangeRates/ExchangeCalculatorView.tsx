import { useConvertCurrency } from '@/hooks/useExchange'
import { EquivalenceCalculator } from '@/views/exchangeRates/components/EquivalenceCalculator'
import { ViewShell } from '@/views/shared'

export function ExchangeCalculatorView() {
  const conversion = useConvertCurrency()

  return (
    <ViewShell
      title="Currency Calculator"
      subtitle="Convert between supported currencies at the live exchange rate."
    >
      <div className="max-w-lg">
        <EquivalenceCalculator
          onConvert={(params) => conversion.mutate(params)}
          result={conversion.data ?? null}
          loading={conversion.isPending}
        />
      </div>
    </ViewShell>
  )
}
