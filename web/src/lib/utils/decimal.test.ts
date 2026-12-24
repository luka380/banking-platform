import {
  compareDecimals,
  isDecimal,
  multiplyDecimals,
  normalizeDecimal,
  subtractDecimals,
  truncateDecimal,
} from '@/lib/utils/decimal'

describe('decimal', () => {
  it('calculates without the rounding errors of floating point', () => {
    expect(0.1 * 3).not.toBe(0.3)
    expect(multiplyDecimals('0.1', '3')).toBe('0.3')
    expect(multiplyDecimals('100', '1.0823', '5')).toBe('541.15')
    expect(subtractDecimals('0.3', '0.1')).toBe('0.2')
    expect(subtractDecimals('5', '7.25')).toBe('-2.25')
  })

  it('keeps every digit of a large amount', () => {
    expect(multiplyDecimals('9007199254740993', '1.01')).toBe('9097271247288402.93')
  })

  it('compares amounts with a different number of decimals', () => {
    expect(compareDecimals('100', '100.00')).toBe(0)
    expect(compareDecimals('9.5', '10')).toBeLessThan(0)
    expect(compareDecimals('10.01', '10')).toBeGreaterThan(0)
    expect(compareDecimals('-1', '0')).toBeLessThan(0)
  })

  it('removes needless zeros', () => {
    expect(normalizeDecimal('100000.0000')).toBe('100000')
    expect(normalizeDecimal('0.50')).toBe('0.5')
    expect(normalizeDecimal('-0.0')).toBe('0')
  })

  it('cuts decimals off without rounding up', () => {
    expect(truncateDecimal('105.129999', 2)).toBe('105.12')
    expect(truncateDecimal('105.1', 2)).toBe('105.1')
  })

  it('knows what a decimal number is', () => {
    expect(isDecimal('10.50')).toBe(true)
    expect(isDecimal('-3')).toBe(true)
    expect(isDecimal('')).toBe(false)
    expect(isDecimal('10,5')).toBe(false)
    expect(isDecimal('1e3')).toBe(false)
    expect(isDecimal(undefined)).toBe(false)
    expect(() => multiplyDecimals('abc', '1')).toThrow('Not a decimal number')
  })
})
