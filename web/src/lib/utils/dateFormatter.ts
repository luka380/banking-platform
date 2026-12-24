export const todayISO = (): string => new Date().toISOString().split('T')[0]

export const dateToUnixTimestamp = (dateStr: string): number => {
  if (!dateStr) return 0
  return Math.floor(new Date(dateStr).getTime() / 1000)
}
