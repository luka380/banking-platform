/** The bank took the order, but the money is not confirmed yet. It finishes within minutes. */
export function isPending(result: { status?: string } | null | undefined): boolean {
  return result?.status?.toLowerCase() === 'pending'
}
