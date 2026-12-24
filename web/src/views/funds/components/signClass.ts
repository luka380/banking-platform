/** Tailwind text-colour class for a signed value: green ≥ 0, red < 0, '' when it is unknown. */
export function signClass(value: string | null | undefined): string {
  const num = Number(value)
  if (!Number.isFinite(num)) return ''
  return num >= 0 ? 'text-emerald-600 dark:text-emerald-400' : 'text-red-600 dark:text-red-400'
}
