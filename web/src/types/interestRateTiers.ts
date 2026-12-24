export interface InterestRateTier {
  id: number
  amount_from: string
  /** Zero means that the tier has no upper end. */
  amount_to: string
  fixed_rate: string
  variable_base: string
  active: boolean
  created_at: string
  updated_at: string
}

export interface CreateTierPayload {
  amount_from: number
  amount_to: number
  fixed_rate: number
  variable_base: number
}
