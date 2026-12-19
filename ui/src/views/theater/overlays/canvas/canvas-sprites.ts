import { clamp, createRandom, type Rgb, rgbCss, rgbKey } from './canvas-math'

/**
 * Sprite and texture factory. Everything here is generated once, cached module-wide
 * and reused by all overlay instances; per-frame code only calls drawImage.
 */

export type SpriteCanvas = HTMLCanvasElement

const MAX_CACHE = 320
const cache = new Map<string, SpriteCanvas>()

export const createSpriteCanvas = (width: number, height: number) => {
  const canvas = document.createElement('canvas')
  canvas.width = Math.max(1, Math.ceil(width))
  canvas.height = Math.max(1, Math.ceil(height))
  const ctx = canvas.getContext('2d')
  if (!ctx) throw new Error('Canvas 2D is unavailable')
  return { canvas, ctx }
}

export const cachedSprite = (key: string, build: () => SpriteCanvas): SpriteCanvas => {
  const existing = cache.get(key)
  if (existing) {
    cache.delete(key)
    cache.set(key, existing)
    return existing
  }
  const sprite = build()
  cache.set(key, sprite)
  if (cache.size > MAX_CACHE) {
    const oldest = cache.keys().next().value
    if (oldest !== undefined) cache.delete(oldest)
  }
  return sprite
}

let filterSupport: boolean | null = null
const supportsCanvasFilter = () => {
  if (filterSupport !== null) return filterSupport
  try {
    const { ctx } = createSpriteCanvas(1, 1)
    ctx.filter = 'blur(2px)'
    filterSupport = ctx.filter === 'blur(2px)'
  } catch {
    filterSupport = false
  }
  return filterSupport
}

/** Gaussian-ish blur with transparent padding; falls back to down/up sampling. */
export const blurSprite = (source: SpriteCanvas, radius: number): SpriteCanvas => {
  const pad = Math.ceil(radius * 2.2)
  const { canvas, ctx } = createSpriteCanvas(source.width + pad * 2, source.height + pad * 2)
  if (radius <= 0) {
    ctx.drawImage(source, pad, pad)
    return canvas
  }
  if (supportsCanvasFilter()) {
    ctx.filter = `blur(${radius}px)`
    ctx.drawImage(source, pad, pad)
    ctx.filter = 'none'
    return canvas
  }
  const factor = clamp(1 / (1 + radius * 0.5), 0.08, 1)
  const { canvas: small, ctx: smallCtx } = createSpriteCanvas(canvas.width * factor, canvas.height * factor)
  smallCtx.imageSmoothingQuality = 'high'
  smallCtx.drawImage(source, pad * factor, pad * factor, source.width * factor, source.height * factor)
  ctx.imageSmoothingQuality = 'high'
  ctx.drawImage(small, 0, 0, canvas.width, canvas.height)
  return canvas
}

/** Recolor a white/greyscale sprite while keeping its alpha and shading. */
export const tintSprite = (source: SpriteCanvas, color: Rgb, key: string): SpriteCanvas => cachedSprite(
  `tint:${key}:${rgbKey(color)}`,
  () => {
    const { canvas, ctx } = createSpriteCanvas(source.width, source.height)
    ctx.drawImage(source, 0, 0)
    ctx.globalCompositeOperation = 'multiply'
    ctx.fillStyle = rgbCss(color)
    ctx.fillRect(0, 0, canvas.width, canvas.height)
    ctx.globalCompositeOperation = 'destination-in'
    ctx.drawImage(source, 0, 0)
    return canvas
  },
)

/** Radial soft dot. `hardness` 0 = pure gaussian falloff, 1 = crisp disc. */
export const softDotSprite = (hardness: number, size = 64) => cachedSprite(`dot:${hardness.toFixed(2)}:${size}`, () => {
  const { canvas, ctx } = createSpriteCanvas(size, size)
  const radius = size / 2
  const gradient = ctx.createRadialGradient(radius, radius, 0, radius, radius, radius)
  const core = clamp(hardness, 0, 0.95)
  gradient.addColorStop(0, 'rgba(255,255,255,1)')
  gradient.addColorStop(core, 'rgba(255,255,255,1)')
  gradient.addColorStop(core + (1 - core) * 0.45, `rgba(255,255,255,${0.35 + hardness * 0.3})`)
  gradient.addColorStop(1, 'rgba(255,255,255,0)')
  ctx.fillStyle = gradient
  ctx.fillRect(0, 0, size, size)
  return canvas
})

/** Light emitter: tight bright core plus a wide, low halo (premultiplied look under 'lighter'). */
export const glowSprite = (color: Rgb, core: Rgb, size = 96) => cachedSprite(`glow:${rgbKey(color)}:${rgbKey(core)}:${size}`, () => {
  const { canvas, ctx } = createSpriteCanvas(size, size)
  const radius = size / 2
  const halo = ctx.createRadialGradient(radius, radius, 0, radius, radius, radius)
  halo.addColorStop(0, rgbCss(color, 0.7))
  halo.addColorStop(0.2, rgbCss(color, 0.38))
  halo.addColorStop(0.5, rgbCss(color, 0.1))
  halo.addColorStop(1, rgbCss(color, 0))
  ctx.fillStyle = halo
  ctx.fillRect(0, 0, size, size)
  const coreGradient = ctx.createRadialGradient(radius, radius, 0, radius, radius, radius * 0.22)
  coreGradient.addColorStop(0, rgbCss(core, 1))
  coreGradient.addColorStop(0.5, rgbCss(core, 0.75))
  coreGradient.addColorStop(1, rgbCss(color, 0))
  ctx.fillStyle = coreGradient
  ctx.fillRect(0, 0, size, size)
  return canvas
})

// ---------------------------------------------------------------------------
// Tileable procedural textures
// ---------------------------------------------------------------------------

const createGradientTable = (seed: number) => {
  const random = createRandom(seed)
  const perm = new Uint16Array(512)
  const source = Array.from({ length: 256 }, (_, index) => index)
  for (let index = 255; index > 0; index -= 1) {
    const swap = Math.floor(random() * (index + 1))
    ;[source[index], source[swap]] = [source[swap], source[index]]
  }
  for (let index = 0; index < 512; index += 1) perm[index] = source[index & 255]
  const gx = new Float32Array(256)
  const gy = new Float32Array(256)
  for (let index = 0; index < 256; index += 1) {
    const angle = random() * Math.PI * 2
    gx[index] = Math.cos(angle)
    gy[index] = Math.sin(angle)
  }
  return { perm, gx, gy }
}

/** Gradient noise that repeats every `period` lattice cells on both axes. */
const periodicPerlin = (table: ReturnType<typeof createGradientTable>, x: number, y: number, periodX: number, periodY: number) => {
  const xi = Math.floor(x)
  const yi = Math.floor(y)
  const xf = x - xi
  const yf = y - yi
  const x0 = ((xi % periodX) + periodX) % periodX
  const y0 = ((yi % periodY) + periodY) % periodY
  const x1 = (x0 + 1) % periodX
  const y1 = (y0 + 1) % periodY
  const { perm, gx, gy } = table
  const h00 = perm[perm[x0] + y0]
  const h10 = perm[perm[x1] + y0]
  const h01 = perm[perm[x0] + y1]
  const h11 = perm[perm[x1] + y1]
  const n00 = gx[h00] * xf + gy[h00] * yf
  const n10 = gx[h10] * (xf - 1) + gy[h10] * yf
  const n01 = gx[h01] * xf + gy[h01] * (yf - 1)
  const n11 = gx[h11] * (xf - 1) + gy[h11] * (yf - 1)
  const u = xf * xf * xf * (xf * (xf * 6 - 15) + 10)
  const v = yf * yf * yf * (yf * (yf * 6 - 15) + 10)
  const nx0 = n00 + (n10 - n00) * u
  const nx1 = n01 + (n11 - n01) * u
  return (nx0 + (nx1 - nx0) * v) * 1.414
}

export interface NoiseTextureOptions {
  seed: number
  size?: number
  /** Lattice cells across the tile for the first octave (integer for tiling). */
  period?: number
  /** Vertical period; smaller than `period` stretches structures horizontally. */
  periodY?: number
  octaves?: number
  gain?: number
  /** Remap: alpha = smoothstep(low, high, n). */
  low?: number
  high?: number
  /** Billowy (abs) noise reads like cloud puffs instead of smooth blobs. */
  billow?: boolean
}

/** White texture with fractal noise in the alpha channel; tiles seamlessly. */
export const noiseTexture = (options: NoiseTextureOptions) => {
  const size = options.size ?? 256
  const period = options.period ?? 4
  const periodY = options.periodY ?? period
  const octaves = options.octaves ?? 5
  const gain = options.gain ?? 0.52
  const low = options.low ?? 0.3
  const high = options.high ?? 0.85
  const key = `noise:${options.seed}:${size}:${period}:${periodY}:${octaves}:${gain}:${low}:${high}:${options.billow ? 1 : 0}`
  return cachedSprite(key, () => {
    const table = createGradientTable(options.seed)
    const { canvas, ctx } = createSpriteCanvas(size, size)
    const image = ctx.createImageData(size, size)
    const data = image.data
    for (let py = 0; py < size; py += 1) {
      for (let px = 0; px < size; px += 1) {
        let sum = 0
        let amplitude = 1
        let normalizer = 0
        let scale = 1
        for (let octave = 0; octave < octaves; octave += 1) {
          const pX = period * scale
          const pY = periodY * scale
          let value = periodicPerlin(table, (px / size) * pX, (py / size) * pY, pX, pY)
          if (options.billow) value = 1 - Math.abs(value) * 2
          sum += value * amplitude
          normalizer += amplitude
          amplitude *= gain
          scale *= 2
        }
        const n = clamp(sum / normalizer * 0.5 + 0.5, 0, 1)
        const t = clamp((n - low) / (high - low), 0, 1)
        const offset = (py * size + px) * 4
        data[offset] = 255
        data[offset + 1] = 255
        data[offset + 2] = 255
        data[offset + 3] = Math.round(t * t * (3 - 2 * t) * 255)
      }
    }
    ctx.putImageData(image, 0, 0)
    return canvas
  })
}

/**
 * Animated-water caustic network: tileable Voronoi "F2 - F1" ridges.
 * Two of these sliding against each other with a `darken` composite gives the
 * shimmering, constantly re-forming light web seen on shallow sea floors.
 */
export const causticTexture = (seed: number, size = 256, cells = 6) => cachedSprite(`caustic:${seed}:${size}:${cells}`, () => {
  const random = createRandom(seed)
  const points = new Float32Array(cells * cells * 2)
  for (let index = 0; index < cells * cells; index += 1) {
    points[index * 2] = 0.15 + random() * 0.7
    points[index * 2 + 1] = 0.15 + random() * 0.7
  }
  const { canvas, ctx } = createSpriteCanvas(size, size)
  const image = ctx.createImageData(size, size)
  const data = image.data
  for (let py = 0; py < size; py += 1) {
    for (let px = 0; px < size; px += 1) {
      const fx = (px / size) * cells
      const fy = (py / size) * cells
      const cx = Math.floor(fx)
      const cy = Math.floor(fy)
      let f1 = 9
      let f2 = 9
      for (let oy = -1; oy <= 1; oy += 1) {
        for (let ox = -1; ox <= 1; ox += 1) {
          const gx = cx + ox
          const gy = cy + oy
          const wx = ((gx % cells) + cells) % cells
          const wy = ((gy % cells) + cells) % cells
          const index = (wy * cells + wx) * 2
          const dx = gx + points[index] - fx
          const dy = gy + points[index + 1] - fy
          const distance = dx * dx + dy * dy
          if (distance < f1) { f2 = f1; f1 = distance }
          else if (distance < f2) f2 = distance
        }
      }
      const edge = Math.sqrt(f2) - Math.sqrt(f1)
      const ridge = clamp(1 - edge / 0.22, 0, 1)
      const offset = (py * size + px) * 4
      data[offset] = 255
      data[offset + 1] = 255
      data[offset + 2] = 255
      data[offset + 3] = Math.round(ridge ** 2.6 * 255)
    }
  }
  ctx.putImageData(image, 0, 0)
  return canvas
})

/** Tileable sheet of faint vertical streaks: the far, unresolved part of a rain curtain. */
export const streakTexture = (seed: number, size = 256, count = 150) => cachedSprite(`streak:${seed}:${size}:${count}`, () => {
  const random = createRandom(seed)
  const { canvas, ctx } = createSpriteCanvas(size, size)
  ctx.lineCap = 'round'
  for (let index = 0; index < count; index += 1) {
    const x = random() * size
    const y = random() * size
    const length = 10 + random() * 34
    const alpha = 0.12 + random() * 0.4
    const width = 0.6 + random() * 0.9
    const gradient = ctx.createLinearGradient(0, y, 0, y + length)
    gradient.addColorStop(0, 'rgba(255,255,255,0)')
    gradient.addColorStop(1, `rgba(255,255,255,${alpha})`)
    ctx.strokeStyle = gradient
    ctx.lineWidth = width
    for (const wrap of [0, -size]) {
      ctx.beginPath()
      ctx.moveTo(x, y + wrap)
      ctx.lineTo(x, y + length + wrap)
      ctx.stroke()
    }
  }
  return canvas
})

/** Reusable pattern-transform matrix (avoids allocating DOMMatrix every frame). */
export const createPatternMatrix = () => (typeof DOMMatrix !== 'undefined' ? new DOMMatrix() : null)

/**
 * Place a tiled pattern: `scale`/`rotation` map pattern pixels to canvas pixels and
 * (`scrollU`, `scrollV`) scroll it in pattern space. Scrolling wraps by the tile size,
 * so long sessions never accumulate float error.
 */
export const setPatternTransform = (
  pattern: CanvasPattern,
  matrix: DOMMatrix | null,
  tileWidth: number,
  tileHeight: number,
  scale: number,
  rotation: number,
  scrollU: number,
  scrollV: number,
  originX = 0,
  originY = 0,
) => {
  if (!matrix || typeof pattern.setTransform !== 'function') return
  const cos = Math.cos(rotation) * scale
  const sin = Math.sin(rotation) * scale
  const u = ((scrollU % tileWidth) + tileWidth) % tileWidth
  const v = ((scrollV % tileHeight) + tileHeight) % tileHeight
  matrix.a = cos
  matrix.b = sin
  matrix.c = -sin
  matrix.d = cos
  matrix.e = originX + cos * u - sin * v
  matrix.f = originY + sin * u + cos * v
  pattern.setTransform(matrix)
}
