// Amounts travel as decimal strings ("2999.0499"). Floating point would lose cents, so
// every calculation here works on whole numbers of the smallest unit.

interface Scaled {
  units: bigint
  scale: number
}

function parse(value: string): Scaled {
  const match = /^(-?)(\d+)(?:\.(\d+))?$/.exec(value.trim())
  if (!match) throw new Error(`Not a decimal number: "${value}"`)
  const [, sign, whole, fraction = ''] = match
  const units = BigInt(whole + fraction)
  return { units: sign ? -units : units, scale: fraction.length }
}

function rescale({ units, scale }: Scaled, target: number): bigint {
  return units * 10n ** BigInt(target - scale)
}

function toText({ units, scale }: Scaled): string {
  const digits = (units < 0n ? -units : units).toString().padStart(scale + 1, '0')
  const whole = digits.slice(0, digits.length - scale)
  const fraction = digits.slice(digits.length - scale).replace(/0+$/, '')
  return `${units < 0n ? '-' : ''}${whole}${fraction && `.${fraction}`}`
}

export function isDecimal(value: string | null | undefined): value is string {
  return typeof value === 'string' && /^-?\d+(\.\d+)?$/.test(value.trim())
}

/** Removes needless zeros: "100000.0000" becomes "100000". */
export function normalizeDecimal(value: string): string {
  return toText(parse(value))
}

/** Cuts the decimals after `decimals` off, without rounding up. */
export function truncateDecimal(value: string, decimals: number): string {
  const { units, scale } = parse(value)
  return scale <= decimals
    ? toText({ units, scale })
    : toText({ units: units / 10n ** BigInt(scale - decimals), scale: decimals })
}

/** Negative, zero or positive, like the result of a sort function. */
export function compareDecimals(a: string, b: string): number {
  const left = parse(a)
  const right = parse(b)
  const scale = Math.max(left.scale, right.scale)
  const difference = rescale(left, scale) - rescale(right, scale)
  return difference < 0n ? -1 : difference > 0n ? 1 : 0
}

export function subtractDecimals(a: string, b: string): string {
  const left = parse(a)
  const right = parse(b)
  const scale = Math.max(left.scale, right.scale)
  return toText({ units: rescale(left, scale) - rescale(right, scale), scale })
}

export function multiplyDecimals(...values: string[]): string {
  return toText(
    values.map(parse).reduce(
      (product, factor) => ({
        units: product.units * factor.units,
        scale: product.scale + factor.scale,
      }),
      { units: 1n, scale: 0 }
    )
  )
}
