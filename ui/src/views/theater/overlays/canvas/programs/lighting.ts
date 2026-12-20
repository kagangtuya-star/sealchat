import { clamp, createRandom, mixRgb, numberConfig, parseHexColor, rgbCss, scaleRgb, stringConfig, type Rgb } from '../canvas-math'
import { sharedNoise } from '../canvas-noise'
import { drawSprite, resetContext } from '../canvas-population'
import {
  cachedSprite,
  causticTexture,
  createPatternMatrix,
  createSpriteCanvas,
  noiseTexture,
  setPatternTransform,
  tintSprite,
} from '../canvas-sprites'
import type { CanvasProgram, CanvasProgramConfig, CanvasProgramEnv, CanvasSurface } from '../canvas-types'
import { beamSprite } from './magic-holy'

/**
 * Scene lighting rigs. A rig paints a low-frequency light map (key light position and
 * falloff, sky/ground gradient, horizon band, soft shafts, vignette) that is composited
 * with the binding's blend mode (soft-light / multiply), so the background keeps its
 * detail while gaining a recognisable time of day, colour temperature and direction.
 *
 * `color` is the key light / lit tone and `secondaryColor` the shadow tone, preserving
 * the meaning of the original two-colour parameters. Static rigs are painted once per
 * resize or parameter change; only fire, candle, underwater, dream and toxic animate.
 */

type Rig =
  | 'dawn' | 'sunrise' | 'warm-day' | 'overcast' | 'dusk' | 'sunset' | 'twilight' | 'night'
  | 'moonlight' | 'moonless' | 'eclipse' | 'firelight' | 'candlelight' | 'underwater' | 'dream'
  | 'blood-moon' | 'toxic' | 'cold'

const animatedRigs: Partial<Record<Rig, number>> = {
  firelight: 30,
  candlelight: 30,
  underwater: 15,
  dream: 15,
  toxic: 12,
}

interface LightParams {
  color: Rgb
  shade: Rgb
  lightX: number
  lightY: number
  flicker: number
  caustics: number
}

const WHITE: Rgb = { r: 255, g: 255, b: 255 }
const lift = (color: Rgb, amount: number) => mixRgb(color, WHITE, amount)

const radial = (
  ctx: CanvasRenderingContext2D,
  x: number,
  y: number,
  radius: number,
  stops: Array<[number, Rgb, number]>,
  scaleY = 1,
) => {
  ctx.save()
  ctx.translate(x, y)
  ctx.scale(1, scaleY)
  const gradient = ctx.createRadialGradient(0, 0, 0, 0, 0, radius)
  for (const [offset, color, alpha] of stops) gradient.addColorStop(offset, rgbCss(color, alpha))
  ctx.fillStyle = gradient
  ctx.fillRect(-radius, -radius, radius * 2, radius * 2)
  ctx.restore()
}

const linear = (
  ctx: CanvasRenderingContext2D,
  width: number,
  height: number,
  x0: number,
  y0: number,
  x1: number,
  y1: number,
  stops: Array<[number, Rgb, number]>,
) => {
  const gradient = ctx.createLinearGradient(x0, y0, x1, y1)
  for (const [offset, color, alpha] of stops) gradient.addColorStop(offset, rgbCss(color, alpha))
  ctx.fillStyle = gradient
  ctx.fillRect(0, 0, width, height)
}

const vignette = (ctx: CanvasRenderingContext2D, width: number, height: number, color: Rgb, strength: number, inner = 0.45) => {
  const radius = Math.hypot(width, height) * 0.56
  const gradient = ctx.createRadialGradient(width / 2, height * 0.48, radius * inner, width / 2, height * 0.48, radius)
  gradient.addColorStop(0, rgbCss(color, 0))
  gradient.addColorStop(1, rgbCss(color, strength))
  ctx.fillStyle = gradient
  ctx.fillRect(0, 0, width, height)
}

/** Soft fan of light shafts from a point, aimed toward `aim` (radians). */
/** Per-beam random offsets, generated once per seed so animated rigs allocate nothing per frame. */
const shaftJitterCache = new Map<number, Float32Array>()
const shaftJitter = (seed: number, count: number) => {
  let values = shaftJitterCache.get(seed)
  if (!values || values.length < count * 3) {
    const random = createRandom(seed)
    values = new Float32Array(count * 3)
    for (let index = 0; index < values.length; index += 1) values[index] = random()
    shaftJitterCache.set(seed, values)
  }
  return values
}

const shafts = (
  ctx: CanvasRenderingContext2D,
  x: number,
  y: number,
  aim: number,
  spread: number,
  count: number,
  length: number,
  width: number,
  color: Rgb,
  alpha: number,
  seed: number,
  sway = 0,
) => {
  const jitter = shaftJitter(seed, count)
  const sprite = tintSprite(beamSprite(), color, 'holy:beam')
  for (let index = 0; index < count; index += 1) {
    const t = count > 1 ? index / (count - 1) - 0.5 : 0
    const angle = aim + t * spread + (jitter[index * 3] - 0.5) * spread * 0.3 + sway * Math.sin(index * 1.7)
    const beamWidth = width * (0.5 + jitter[index * 3 + 1] * 0.9)
    const beamAlpha = alpha * (0.45 + jitter[index * 3 + 2] * 0.55)
    // The beam sprite points "down" (+y); rotate it toward the aim angle.
    const rotation = angle - Math.PI / 2
    const cx = x + Math.cos(angle) * length * 0.36
    const cy = y + Math.sin(angle) * length * 0.36
    drawSprite(ctx, sprite, cx, cy, beamWidth, length, rotation, beamAlpha)
  }
  ctx.setTransform(1, 0, 0, 1, 0, 0)
  ctx.globalAlpha = 1
}

const ditherTile = () => cachedSprite('lighting:dither', () => {
  const size = 64
  const random = createRandom(4242)
  const { canvas, ctx } = createSpriteCanvas(size, size)
  const image = ctx.createImageData(size, size)
  for (let index = 0; index < size * size; index += 1) {
    const value = random() * 255
    image.data[index * 4] = value
    image.data[index * 4 + 1] = value
    image.data[index * 4 + 2] = value
    image.data[index * 4 + 3] = 255
  }
  ctx.putImageData(image, 0, 0)
  return canvas
})

class LightingInstance {
  resolution = 0.5
  fps = 0
  private rig: Rig = 'night'
  /** Overlay contrast passes; soft-light needs a high-contrast map to read at all. */
  private boost = 0
  private light!: LightParams
  private surface: CanvasSurface | null = null
  private readonly matrix = createPatternMatrix()
  private patternA: CanvasPattern | null = null
  private patternB: CanvasPattern | null = null
  private ditherPattern: CanvasPattern | null = null
  private work: { canvas: HTMLCanvasElement, ctx: CanvasRenderingContext2D } | null = null
  private depthMask: HTMLCanvasElement | null = null

  constructor(config: CanvasProgramConfig, private readonly env: CanvasProgramEnv) {
    this.update(config)
  }

  update(config: CanvasProgramConfig) {
    this.rig = stringConfig(config, 'rig', 'night') as Rig
    const color = parseHexColor(config.color, '#5b7cfa')
    this.light = {
      color,
      shade: typeof config.secondaryColor === 'string' ? parseHexColor(config.secondaryColor, '#000000') : scaleRgb(color, 0.55),
      lightX: numberConfig(config, 'lightX', 50, -20, 120) / 100,
      lightY: numberConfig(config, 'lightY', 10, -20, 120) / 100,
      flicker: numberConfig(config, 'flicker', 0.6, 0, 1),
      caustics: numberConfig(config, 'caustics', 0.6, 0, 1),
    }
    const blend = stringConfig(config, 'blend', 'soft-light')
    this.boost = blend === 'soft-light' ? 2 : blend === 'overlay' || blend === 'hard-light' ? 1 : 0
    const animatedFps = animatedRigs[this.rig] ?? 0
    this.fps = this.env.reducedMotion ? 0 : animatedFps
    this.resolution = animatedFps ? (this.rig === 'underwater' ? 0.32 : 0.3) : 0.5
    this.patternA = null
    this.patternB = null
  }

  resize(surface: CanvasSurface) {
    this.surface = surface
    this.patternA = null
    this.patternB = null
    this.ditherPattern = null
    this.work = null
  }

  frame(ctx: CanvasRenderingContext2D, _dt: number, time: number) {
    const surface = this.surface
    if (!surface) return
    const { width, height } = surface
    ctx.clearRect(0, 0, width, height)
    this.paint(ctx, width, height, time)
    resetContext(ctx)
    if (this.boost) {
      // Self-overlay pushes every channel away from mid-grey (2c^2 / 1-2(1-c)^2), which is
      // what contrast blend modes respond to; the hue and the light layout stay the same.
      ctx.globalCompositeOperation = 'overlay'
      for (let pass = 0; pass < this.boost; pass += 1) ctx.drawImage(ctx.canvas, 0, 0)
      ctx.globalCompositeOperation = 'source-over'
    }
    if (!this.fps) this.dither(ctx, width, height)
  }

  private dither(ctx: CanvasRenderingContext2D, width: number, height: number) {
    if (!this.ditherPattern) this.ditherPattern = ctx.createPattern(ditherTile(), 'repeat')
    if (!this.ditherPattern) return
    // ±1-2 levels of noise breaks gradient banding without visible grain.
    ctx.globalCompositeOperation = 'source-atop'
    ctx.globalAlpha = 0.018
    ctx.fillStyle = this.ditherPattern
    ctx.fillRect(0, 0, width, height)
    ctx.globalAlpha = 1
    ctx.globalCompositeOperation = 'source-over'
  }

  private paint(ctx: CanvasRenderingContext2D, w: number, h: number, time: number) {
    const { color, shade, lightX, lightY } = this.light
    const sx = lightX * w
    const sy = lightY * h
    const diagonal = Math.hypot(w, h)
    switch (this.rig) {
      case 'dawn': {
        // Cool pre-dawn sky, a warm band forming at the horizon on the sun's side.
        linear(ctx, w, h, 0, 0, 0, h, [[0, scaleRgb(color, 0.86), 1], [0.65, color, 1], [1, mixRgb(color, shade, 0.35), 1]])
        radial(ctx, sx, sy, diagonal * 0.75, [[0, lift(shade, 0.2), 0.95], [0.35, shade, 0.55], [1, shade, 0]], 0.55)
        linear(ctx, w, h, 0, sy - h * 0.18, 0, sy + h * 0.18, [[0, shade, 0], [0.5, lift(shade, 0.3), 0.32], [1, shade, 0]])
        vignette(ctx, w, h, scaleRgb(color, 0.6), 0.35)
        break
      }
      case 'sunrise': {
        linear(ctx, w, h, 0, 0, 0, h, [[0, scaleRgb(color, 0.8), 1], [0.7, color, 1], [1, mixRgb(color, shade, 0.3), 1]])
        radial(ctx, sx, sy, diagonal * 0.7, [[0, shade, 0.95], [0.4, mixRgb(shade, color, 0.5), 0.5], [1, color, 0]], 0.7)
        radial(ctx, sx, sy, diagonal * 0.14, [[0, lift(shade, 0.6), 0.9], [1, shade, 0]])
        shafts(ctx, sx, sy, Math.atan2(h * 0.5 - sy, w * 0.5 - sx), 1.3, 7, diagonal * 1.1, diagonal * 0.09, lift(shade, 0.5), 0.22, 17)
        vignette(ctx, w, h, scaleRgb(color, 0.55), 0.3)
        break
      }
      case 'warm-day': {
        const angle = Math.atan2(h * 0.6 - sy, w * 0.5 - sx)
        linear(ctx, w, h, sx, sy, sx + Math.cos(angle) * diagonal, sy + Math.sin(angle) * diagonal, [[0, lift(color, 0.28), 1], [0.55, color, 1], [1, scaleRgb(color, 0.88), 1]])
        radial(ctx, sx, sy, diagonal * 0.6, [[0, lift(color, 0.5), 0.6], [1, color, 0]])
        vignette(ctx, w, h, scaleRgb(color, 0.75), 0.25, 0.55)
        break
      }
      case 'overcast': {
        // Diffuse skylight: brighter from above, no direction, softly closed edges.
        linear(ctx, w, h, 0, 0, 0, h, [[0, shade, 1], [0.55, mixRgb(shade, color, 0.6), 1], [1, color, 1]])
        vignette(ctx, w, h, scaleRgb(color, 0.85), 0.5, 0.5)
        break
      }
      case 'dusk': {
        linear(ctx, w, h, 0, 0, 0, h, [[0, shade, 1], [0.6, mixRgb(shade, color, 0.55), 1], [1, mixRgb(shade, color, 0.35), 1]])
        const away = sx > w / 2 ? 0 : w
        linear(ctx, w, h, sx, 0, away, 0, [[0, color, 0.55], [1, shade, 0.5]])
        radial(ctx, sx, sy, diagonal * 0.8, [[0, lift(color, 0.25), 0.95], [0.3, color, 0.6], [1, color, 0]], 0.5)
        linear(ctx, w, h, 0, sy - h * 0.12, 0, sy + h * 0.12, [[0, color, 0], [0.5, lift(color, 0.2), 0.35], [1, color, 0]])
        vignette(ctx, w, h, scaleRgb(shade, 0.7), 0.45)
        break
      }
      case 'sunset': {
        linear(ctx, w, h, 0, 0, 0, h, [[0, shade, 1], [0.55, mixRgb(shade, color, 0.65), 1], [1, mixRgb(shade, color, 0.4), 1]])
        radial(ctx, sx, sy, diagonal * 0.85, [[0, color, 0.95], [0.35, color, 0.55], [1, color, 0]], 0.6)
        radial(ctx, sx, sy, diagonal * 0.12, [[0, lift(color, 0.65), 0.95], [0.5, lift(color, 0.35), 0.5], [1, color, 0]])
        shafts(ctx, sx, sy, Math.atan2(-h, (w * 0.5 - sx) * 0.4), 1.9, 6, diagonal * 0.95, diagonal * 0.08, lift(color, 0.45), 0.16, 29)
        vignette(ctx, w, h, scaleRgb(shade, 0.65), 0.45)
        break
      }
      case 'twilight': {
        // After sunset: deep blue zenith, residual mauve glow along the horizon line.
        linear(ctx, w, h, 0, 0, 0, h, [[0, scaleRgb(color, 0.8), 1], [0.55, color, 1], [1, mixRgb(color, shade, 0.3), 1]])
        linear(ctx, w, h, 0, sy - h * 0.35, 0, sy + h * 0.25, [[0, shade, 0], [0.6, lift(shade, 0.12), 0.75], [1, shade, 0.3]])
        radial(ctx, sx, sy, diagonal * 0.5, [[0, lift(shade, 0.25), 0.45], [1, shade, 0]], 0.45)
        vignette(ctx, w, h, scaleRgb(color, 0.55), 0.4)
        break
      }
      case 'night': {
        // Multiply: lighter = less darkening. Skylight from above, a readable centre.
        linear(ctx, w, h, 0, 0, 0, h, [[0, lift(color, 0.22), 1], [0.6, color, 1], [1, mixRgb(color, shade, 0.6), 1]])
        radial(ctx, w * 0.5, h * 0.5, diagonal * 0.42, [[0, lift(color, 0.2), 0.7], [1, color, 0]], 0.75)
        vignette(ctx, w, h, shade, 0.85, 0.35)
        break
      }
      case 'moonlight': {
        linear(ctx, w, h, sx, sy, w - sx, h, [[0, lift(color, 0.15), 1], [0.5, mixRgb(color, shade, 0.4), 1], [1, shade, 1]])
        radial(ctx, sx, sy, diagonal * 0.6, [[0, lift(color, 0.4), 0.9], [0.3, color, 0.5], [1, color, 0]])
        shafts(ctx, sx, sy, Math.atan2(h - sy, w * 0.5 - sx), 0.5, 4, diagonal * 1.2, diagonal * 0.1, lift(color, 0.35), 0.16, 41)
        vignette(ctx, w, h, scaleRgb(shade, 0.7), 0.5)
        break
      }
      case 'moonless': {
        linear(ctx, w, h, 0, 0, 0, h, [[0, lift(color, 0.06), 1], [1, mixRgb(color, shade, 0.7), 1]])
        // Keep a little of the scene readable in the centre (eyes adapt to the dark).
        radial(ctx, w * 0.5, h * 0.5, diagonal * 0.45, [[0, lift(color, 0.28), 0.75], [0.6, lift(color, 0.1), 0.3], [1, color, 0]], 0.7)
        vignette(ctx, w, h, shade, 0.95, 0.3)
        break
      }
      case 'eclipse': {
        linear(ctx, w, h, 0, 0, 0, h, [[0, mixRgb(color, shade, 0.4), 1], [1, shade, 1]])
        const radius = Math.min(w, h) * 0.09
        // Corona: a ring of light around the occluded sun (light region under multiply).
        radial(ctx, sx, sy, radius * 6, [[0, shade, 0.9], [0.16, shade, 0.9], [0.2, lift(color, 0.75), 0.95], [0.32, lift(color, 0.35), 0.6], [1, color, 0]])
        radial(ctx, w * 0.5, h * 0.55, diagonal * 0.45, [[0, color, 0.65], [1, color, 0]], 0.7)
        vignette(ctx, w, h, shade, 0.7, 0.35)
        break
      }
      case 'blood-moon': {
        linear(ctx, w, h, 0, 0, 0, h, [[0, mixRgb(color, shade, 0.3), 1], [1, shade, 1]])
        radial(ctx, sx, sy, diagonal * 0.55, [[0, lift(color, 0.35), 0.95], [0.25, color, 0.75], [1, color, 0]])
        radial(ctx, sx, sy, Math.min(w, h) * 0.08, [[0, lift(color, 0.55), 0.9], [1, color, 0]])
        vignette(ctx, w, h, scaleRgb(shade, 0.6), 0.75, 0.3)
        break
      }
      case 'cold': {
        linear(ctx, w, h, 0, 0, w * 0.35, h, [[0, lift(color, 0.22), 1], [0.55, color, 1], [1, mixRgb(color, shade, 0.65), 1]])
        vignette(ctx, w, h, shade, 0.45, 0.45)
        break
      }
      case 'firelight':
        this.paintFire(ctx, w, h, time, false)
        break
      case 'candlelight':
        this.paintFire(ctx, w, h, time, true)
        break
      case 'underwater':
        this.paintUnderwater(ctx, w, h, time)
        break
      case 'dream':
        this.paintDream(ctx, w, h, time)
        break
      case 'toxic':
        this.paintToxic(ctx, w, h, time)
        break
    }
  }

  /** Multi-frequency flame intensity with occasional gusts that make it gutter. */
  private flame(time: number, candle: boolean) {
    const amount = this.light.flicker
    const slow = sharedNoise.noise1(time * (candle ? 0.6 : 1.1))
    const mid = sharedNoise.noise1(time * (candle ? 2.3 : 4.3) + 11)
    const fast = sharedNoise.noise1(time * (candle ? 7 : 11) + 23)
    let value = 1 + (slow * 0.09 + mid * 0.06 + fast * (candle ? 0.015 : 0.04)) * amount * 1.6
    const gutter = sharedNoise.noise1(time * (candle ? 0.21 : 0.33) + 57)
    if (gutter > 0.62) value -= (gutter - 0.62) * (candle ? 0.9 : 0.6) * amount
    return clamp(value, 0.55, 1.3)
  }

  private paintFire(ctx: CanvasRenderingContext2D, w: number, h: number, time: number, candle: boolean) {
    const { color, shade, lightX, lightY } = this.light
    const intensity = this.flame(time, candle)
    const jitter = this.light.flicker * (candle ? 0.004 : 0.012)
    const sx = (lightX + sharedNoise.noise1(time * 3.1 + 5) * jitter) * w
    const sy = (lightY + sharedNoise.noise1(time * 2.7 + 9) * jitter) * h
    const reach = Math.hypot(w, h) * (candle ? 0.42 : 0.75) * (0.9 + intensity * 0.12)
    ctx.fillStyle = rgbCss(shade)
    ctx.fillRect(0, 0, w, h)
    const hot = mixRgb(color, { r: 255, g: 226, b: 160 }, 0.3 + (intensity - 1) * 0.6)
    radial(ctx, sx, sy, reach, [
      [0, lift(hot, candle ? 0.3 : 0.2), clamp(intensity, 0, 1)],
      [0.22, hot, 0.92 * intensity],
      [0.55, mixRgb(color, shade, 0.35), 0.6 * intensity],
      [1, shade, 0],
    ])
    // Warm bounce light on the far surfaces, slower to react than the flame itself.
    radial(ctx, sx, sy, reach * 1.6, [[0, color, 0.18], [1, color, 0]], 0.8)
    vignette(ctx, w, h, scaleRgb(shade, 0.6), candle ? 0.55 : 0.35, 0.4)
  }

  private ensureWork(w: number, h: number) {
    if (!this.work || this.work.canvas.width !== w || this.work.canvas.height !== h) {
      this.work = createSpriteCanvas(w, h)
      this.depthMask = null
    }
    return this.work
  }

  /** Vertical falloff for caustics (bright near the surface), built once per size. */
  private ensureDepthMask(w: number, h: number) {
    if (this.depthMask && this.depthMask.width === w && this.depthMask.height === h) return this.depthMask
    const { canvas, ctx } = createSpriteCanvas(w, h)
    const depth = ctx.createLinearGradient(0, 0, 0, h)
    depth.addColorStop(0, 'rgba(0,0,0,1)')
    depth.addColorStop(0.55, 'rgba(0,0,0,0.45)')
    depth.addColorStop(1, 'rgba(0,0,0,0.05)')
    ctx.fillStyle = depth
    ctx.fillRect(0, 0, w, h)
    this.depthMask = canvas
    return canvas
  }

  private paintUnderwater(ctx: CanvasRenderingContext2D, w: number, h: number, time: number) {
    const { color, shade } = this.light
    linear(ctx, w, h, 0, 0, 0, h, [[0, lift(color, 0.32), 1], [0.45, color, 1], [1, shade, 1]])
    const diagonal = Math.hypot(w, h)
    // Swaying god rays from the surface.
    shafts(ctx, w * 0.5 + Math.sin(time * 0.11) * w * 0.05, -h * 0.15, Math.PI / 2 + 0.18, 1.1, 6, diagonal * 0.95, diagonal * 0.06, lift(color, 0.55), 0.2, 53, Math.sin(time * 0.23) * 0.04)
    if (this.light.caustics > 0) {
      const work = this.ensureWork(w, h)
      // Tiles are pre-tinted to the caustic colour, so no full-frame recolouring pass is needed.
      const tint = lift(color, 0.75)
      const tile = tintSprite(causticTexture(61, 256, 6), tint, 'lighting:caustic-a')
      const tileB = tintSprite(causticTexture(67, 256, 5), tint, 'lighting:caustic-b')
      if (!this.patternA) this.patternA = work.ctx.createPattern(tile, 'repeat')
      if (!this.patternB) this.patternB = work.ctx.createPattern(tileB, 'repeat')
      const pa = this.patternA
      const pb = this.patternB
      if (pa && pb) {
        const scale = h / 256 * 0.55
        const wctx = work.ctx
        wctx.globalCompositeOperation = 'copy'
        setPatternTransform(pa, this.matrix, tile.width, tile.height, scale, 0.2, time * 9, time * 5)
        wctx.globalAlpha = 0.75
        wctx.fillStyle = pa
        wctx.fillRect(0, 0, w, h)
        setPatternTransform(pb, this.matrix, tileB.width, tileB.height, scale * 1.3, -0.35, -time * 7, time * 8)
        wctx.globalCompositeOperation = 'lighter'
        wctx.globalAlpha = 1
        wctx.fillStyle = pb
        wctx.fillRect(0, 0, w, h)
        // Caustics fade with depth.
        wctx.globalCompositeOperation = 'destination-in'
        wctx.drawImage(this.ensureDepthMask(w, h), 0, 0)
        wctx.globalCompositeOperation = 'source-over'
        ctx.globalAlpha = 0.55 * this.light.caustics
        ctx.drawImage(work.canvas, 0, 0)
        ctx.globalAlpha = 1
      }
    }
    vignette(ctx, w, h, scaleRgb(shade, 0.7), 0.4, 0.4)
  }

  private paintDream(ctx: CanvasRenderingContext2D, w: number, h: number, time: number) {
    const { color, shade } = this.light
    const base = mixRgb(color, shade, 0.5)
    ctx.fillStyle = rgbCss(base)
    ctx.fillRect(0, 0, w, h)
    const diagonal = Math.hypot(w, h)
    const t = time * 0.05
    const blobs: Array<[Rgb, number, number, number]> = [
      [color, 0.3 + Math.sin(t * 1.3) * 0.25, 0.35 + Math.cos(t * 0.9) * 0.2, 0.55],
      [shade, 0.7 + Math.cos(t * 1.1 + 2) * 0.22, 0.6 + Math.sin(t * 0.7 + 1) * 0.2, 0.6],
      [lift(color, 0.35), 0.5 + Math.sin(t * 0.8 + 4) * 0.3, 0.5 + Math.sin(t * 1.2 + 3) * 0.25, 0.4],
    ]
    for (const [tone, x, y, size] of blobs) {
      radial(ctx, x * w, y * h, diagonal * size, [[0, tone, 0.85], [0.5, tone, 0.35], [1, tone, 0]])
    }
    // A pale, luminous edge haze instead of a dark vignette.
    vignette(ctx, w, h, lift(base, 0.55), 0.55, 0.4)
  }

  private paintToxic(ctx: CanvasRenderingContext2D, w: number, h: number, time: number) {
    const { color, shade } = this.light
    linear(ctx, w, h, 0, 0, 0, h, [[0, shade, 1], [0.6, mixRgb(shade, color, 0.65), 1], [1, lift(color, 0.12), 1]])
    const tile = noiseTexture({ seed: 911, period: 3, periodY: 2, octaves: 4, low: 0.35, high: 0.9 })
    if (!this.patternA) this.patternA = ctx.createPattern(tile, 'repeat')
    const pattern = this.patternA
    if (pattern) {
      // Uneven, slowly crawling patches of contaminated air.
      setPatternTransform(pattern, this.matrix, tile.width, tile.height, h / 256 * 1.4, 0, time * 2.2, -time * 0.8)
      ctx.globalAlpha = 0.45
      ctx.fillStyle = pattern
      ctx.fillRect(0, 0, w, h)
      ctx.globalAlpha = 1
      ctx.globalCompositeOperation = 'source-atop'
      ctx.fillStyle = rgbCss(lift(color, 0.25), 0.55)
      ctx.fillRect(0, 0, w, h)
      ctx.globalCompositeOperation = 'source-over'
    }
    vignette(ctx, w, h, scaleRgb(shade, 0.7), 0.5, 0.4)
  }
}

export const lightingProgram: CanvasProgram = {
  create: (config, env) => new LightingInstance(config, env),
}
