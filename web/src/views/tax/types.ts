export interface TaxRecord {
  user_id: number
  /** Missing when the service of the clients does not know the user. */
  first_name?: string
  last_name?: string
  user_type: 'client' | 'actuary'
  total_debt_rsd: string
  last_collection?: string | null
}

export interface TaxListResponse {
  tax_records: TaxRecord[]
  total_count: number
}

export interface TaxFilters {
  page?: number
  page_size?: number
  user_type?: 'client' | 'actuary'
  search?: string
}

export interface CollectTaxResponse {
  collected_count: number
  total_collected_rsd: string
  failed_count: number
}
