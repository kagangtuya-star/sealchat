export const TAU = Math.PI * 2

export const clamp = (value: number, minimum: number, maximum: number) => (
  value < minimum ? minimum : value > maximum ? maximum : value
)
export const lerp = (from: number, to: number, t: number) => from + (to - from) * t
export const smoothstep = (edge0: number, edge1: number, value: number) => {
  const t = clamp((value - edge0) / (edge1 - edge0), 0, 1)
  return t * t * (3 - 2 * t)
}
/** Frame-rate independent exponential approach factor for a time constant in seconds. */
export const approach = (dt: number, tau: number) => 1 - Math.exp(-dt / Math.max(1e-4, tau))

/** mulberry32: small deterministic PRNG. */
export const createRandom = (seed: number) => {
  let state = seed >>> 0
  return () => {
    state = (state + 0x6d2b79f5) >>> 0
    let t = state
    t = Math.imul(t ^ (t >>> 15), t | 1)
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61)
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }
}

export const randomBetween = (random: () => number, minimum: number, maximum: number) => minimum + (maximum - minimum) * random()
/** Skewed toward the minimum; good for size distributions where most items are small. */
export const randomSkewed = (random: () => number, minimum: number, maximum: number, power = 2) => (
  minimum + (maximum - minimum) * random() ** power
)

export const numberConfig = (config: Record<string, unknown>, key: string, fallback: number, minimum: number, maximum: number) => {
  const value = config[key]
  return typeof value === 'number' && Number.isFinite(value) ? clamp(value, minimum, maximum) : fallback
}
export const stringConfig = (config: Record<string, unknown>, key: string, fallback: string) => {
  const value = config[key]
  return typeof value === 'string' && value ? value : fallback
}

export interface Rgb { r: number, g: number, b: number }

export const parseHexColor = (value: unknown, fallback = '#ffffff'): Rgb => {
  const hex = typeof value === 'string' && /^#[0-9a-f]{6}$/i.test(value) ? value : fallback
  return {
    r: Number.parseInt(hex.slice(1, 3), 16),
    g: Number.parseInt(hex.slice(3, 5), 16),
    b: Number.parseInt(hex.slice(5, 7), 16),
  }
}
export const rgbCss = (color: Rgb, alpha = 1) => (
  `rgba(${Math.round(clamp(color.r, 0, 255))},${Math.round(clamp(color.g, 0, 255))},${Math.round(clamp(color.b, 0, 255))},${clamp(alpha, 0, 1).toFixed(4)})`
)
export const rgbKey = (color: Rgb) => `${Math.round(color.r)},${Math.round(color.g)},${Math.round(color.b)}`
export const mixRgb = (from: Rgb, to: Rgb, t: number): Rgb => ({
  r: lerp(from.r, to.r, t),
  g: lerp(from.g, to.g, t),
  b: lerp(from.b, to.b, t),
})
export const scaleRgb = (color: Rgb, factor: number): Rgb => ({
  r: clamp(color.r * factor, 0, 255),
  g: clamp(color.g * factor, 0, 255),
  b: clamp(color.b * factor, 0, 255),
})

const rgbToHsl = ({ r, g, b }: Rgb) => {
  const rn = r / 255
  const gn = g / 255
  const bn = b / 255
  const maximum = Math.max(rn, gn, bn)
  const minimum = Math.min(rn, gn, bn)
  const lightness = (maximum + minimum) / 2
  if (maximum === minimum) return { h: 0, s: 0, l: lightness }
  const delta = maximum - minimum
  const saturation = lightness > 0.5 ? delta / (2 - maximum - minimum) : delta / (maximum + minimum)
  let hue = maximum === rn ? (gn - bn) / delta + (gn < bn ? 6 : 0) : maximum === gn ? (bn - rn) / delta + 2 : (rn - gn) / delta + 4
  hue /= 6
  return { h: hue, s: saturation, l: lightness }
}
const hueToChannel = (p: number, q: number, t: number) => {
  let value = t
  if (value < 0) value += 1
  if (value > 1) value -= 1
  if (value < 1 / 6) return p + (q - p) * 6 * value
  if (value < 1 / 2) return q
  if (value < 2 / 3) return p + (q - p) * (2 / 3 - value) * 6
  return p
}
const hslToRgb = (h: number, s: number, l: number): Rgb => {
  if (s === 0) return { r: l * 255, g: l * 255, b: l * 255 }
  const q = l < 0.5 ? l * (1 + s) : l + s - l * s
  const p = 2 * l - q
  return {
    r: hueToChannel(p, q, h + 1 / 3) * 255,
    g: hueToChannel(p, q, h) * 255,
    b: hueToChannel(p, q, h - 1 / 3) * 255,
  }
}
/** Shift hue (degrees), and offset saturation/lightness (absolute, -1..1). */
export const adjustRgb = (color: Rgb, hueDegrees: number, saturation = 0, lightness = 0): Rgb => {
  const hsl = rgbToHsl(color)
  return hslToRgb(
    ((hsl.h + hueDegrees / 360) % 1 + 1) % 1,
    clamp(hsl.s + saturation, 0, 1),
    clamp(hsl.l + lightness, 0, 1),
  )
}
export const luminance = (color: Rgb) => (0.2126 * color.r + 0.7152 * color.g + 0.0722 * color.b) / 255
