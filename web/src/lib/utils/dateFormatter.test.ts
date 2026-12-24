import { todayISO, dateToUnixTimestamp } from '@/lib/utils/dateFormatter'

describe('todayISO', () => {
  it('returns a string in YYYY-MM-DD format', () => {
    expect(todayISO()).toMatch(/^\d{4}-\d{2}-\d{2}$/)
  })

  it("matches today's date", () => {
    const today = new Date().toISOString().split('T')[0]
    expect(todayISO()).toBe(today)
  })
})

describe('dateToUnixTimestamp', () => {
  it('returns 0 for empty string', () => {
    expect(dateToUnixTimestamp('')).toBe(0)
  })

  it('converts YYYY-MM-DD to Unix timestamp in seconds', () => {
    // 2000-01-01 UTC = 946684800
    expect(dateToUnixTimestamp('2000-01-01')).toBe(946684800)
  })

  it('returns a positive integer for a valid date', () => {
    const ts = dateToUnixTimestamp('1990-05-15')
    expect(ts).toBeGreaterThan(0)
    expect(Number.isInteger(ts)).toBe(true)
  })
})
