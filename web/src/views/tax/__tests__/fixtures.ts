import type { TaxRecord } from '@/views/tax/types'

export function createMockTaxRecord(overrides: Partial<TaxRecord> = {}): TaxRecord {
  return {
    user_id: 1,
    first_name: 'John',
    last_name: 'Doe',
    user_type: 'client',
    total_debt_rsd: '750.00',
    last_collection: null,
    ...overrides,
  }
}
