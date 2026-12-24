/**
 * Some routes take an amount as a JSON number. The text is only converted here, on the way
 * out, and never used in a calculation, so no cent is lost.
 */
export function toJsonNumber(amount: string): number {
  return Number(amount)
}
