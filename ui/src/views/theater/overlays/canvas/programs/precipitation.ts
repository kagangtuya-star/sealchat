import { clamp, createRandom, mixRgb, randomBetween, rgbCss, stringConfig, type Rgb } from '../canvas-math'
import { sharedNoise } from '../canvas-noise'
import {
  drawSprite,
  populationTarget,
  readMotionParams,
  resetContext,
  stepFades,
  syncPopulation,
  type MotionParams,
  type PopulationMember,
} from '../canvas-population'
import {
  cachedSprite,
  createPatternMatrix,
  createSpriteCanvas,
  noiseTexture,
  setPatternTransform,
  softDotSprite,
  streakTexture,
  tintSprite,
  type SpriteCanvas,
} from '../canvas-sprites'
import type { CanvasProgram, CanvasProgramConfig, CanvasProgramEnv, CanvasSurface } from '../canvas-types'
import { WindField } from '../canvas-wind'

/**
 * Rain family: drizzle, light/medium/heavy rain, storm, sleet and hail.
 *
 * Intensity is not just a count. Each variant has its own depth distribution, streak
 * exposure (motion blur), width/alpha per depth band, a far "unresolved" curtain
 * texture, gust behaviour and density curtains. Hail and sleet add solid pellets
 * that fall with a different weight and wind response.
 */

type Variant = 'drizzle' | 'light' | 'medium' | 'heavy' | 'storm' | 'sleet' | 'hail'

interface VariantSpec {
  count: number
  fall: number
  windReach: number
  exposure: number
  length: [number, number]
  width: [number, number]
  alpha: [number, number]
  depthPower: number
  veil: number
  mist: number
  gustiness: number
  wobble: number
  curtain: number
  jitter: number
  pellets: number
  pelletKind: 'hail' | 'slush' | null
}

const variants: Record<Variant, VariantSpec> = {
  drizzle: { count: 620, fall: 430, windReach: 520, exposure: 0.016, length: [0.6, 1.3], width: [0.45, 0.95], alpha: [0.2, 0.42], depthPower: 1.7, veil: 0, mist: 0.16, gustiness: 0.3, wobble: 0.08, curtain: 0.12, jitter: 0.22, pellets: 0, pelletKind: null },
  light: { count: 260, fall: 1150, windReach: 900, exposure: 0.02, length: [0.55, 1.15], width: [0.5, 1.15], alpha: [0.16, 0.46], depthPower: 1.5, veil: 0.05, mist: 0, gustiness: 0.25, wobble: 0.06, curtain: 0.12, jitter: 0.06, pellets: 0, pelletKind: null },
  medium: { count: 560, fall: 1400, windReach: 1050, exposure: 0.024, length: [0.6, 1.25], width: [0.55, 1.35], alpha: [0.16, 0.48], depthPower: 1.35, veil: 0.11, mist: 0, gustiness: 0.32, wobble: 0.07, curtain: 0.18, jitter: 0.05, pellets: 0, pelletKind: null },
  heavy: { count: 920, fall: 1700, windReach: 1250, exposure: 0.03, length: [0.7, 1.35], width: [0.6, 1.6], alpha: [0.15, 0.5], depthPower: 1.2, veil: 0.2, mist: 0.05, gustiness: 0.42, wobble: 0.08, curtain: 0.3, jitter: 0.045, pellets: 0, pelletKind: null },
  storm: { count: 1050, fall: 1800, windReach: 1650, exposure: 0.032, length: [0.7, 1.45], width: [0.6, 1.7], alpha: [0.14, 0.5], depthPower: 1.2, veil: 0.24, mist: 0.07, gustiness: 0.85, wobble: 0.26, curtain: 0.62, jitter: 0.06, pellets: 0, pelletKind: null },
  sleet: { count: 640, fall: 980, windReach: 900, exposure: 0.02, length: [0.5, 1], width: [0.6, 1.4], alpha: [0.22, 0.55], depthPower: 1.35, veil: 0.07, mist: 0.04, gustiness: 0.4, wobble: 0.1, curtain: 0.2, jitter: 0.08, pellets: 0.34, pelletKind: 'slush' },
  hail: { count: 300, fall: 1500, windReach: 420, exposure: 0.016, length: [0.5, 0.9], width: [0.5, 1.1], alpha: [0.12, 0.3], depthPower: 1.3, veil: 0.05, mist: 0, gustiness: 0.3, wobble: 0.05, curtain: 0.15, jitter: 0.03, pellets: 0.72, pelletKind: 'hail' },
}

interface Drop extends PopulationMember {
  x: number
  y: number
  z: number
  band: number
  vis: number
  len: number
  jitter: number
  pellet: boolean
  size: number
  phase: number
  sprite: number
  vx: number
  vy: number
}

const BANDS = 5

const hailSprite = () => cachedSprite('precip:hail', () => {
  const size = 48
  const { canvas, ctx } = createSpriteCanvas(size, size)
  const r = size / 2
  const body = ctx.createRadialGradient(r * 0.78, r * 0.72, r * 0.08, r, r, r * 0.92)
  body.addColorStop(0, 'rgba(255,255,255,1)')
  body.addColorStop(0.35, 'rgba(236,244,250,0.95)')
  body.addColorStop(0.8, 'rgba(196,214,228,0.75)')
  body.addColorStop(1, 'rgba(180,200,220,0)')
  ctx.fillStyle = body
  ctx.beginPath()
  ctx.arc(r, r, r * 0.92, 0, Math.PI * 2)
  ctx.fill()
  ctx.fillStyle = 'rgba(255,255,255,0.9)'
  ctx.beginPath()
  ctx.ellipse(r * 0.72, r * 0.66, r * 0.18, r * 0.11, -0.6, 0, Math.PI * 2)
  ctx.fill()
  return canvas
})

const slushSprite = (seed: number) => cachedSprite(`precip:slush:${seed}`, () => {
  const size = 40
  const random = createRandom(seed * 101 + 7)
  const { canvas, ctx } = createSpriteCanvas(size, size)
  const dot = softDotSprite(0.35)
  for (let index = 0; index < 6; index += 1) {
    const radius = randomBetween(random, 5, 10)
    const x = size / 2 + randomBetween(random, -6, 6)
    const y = size / 2 + randomBetween(random, -6, 6)
    ctx.globalAlpha = randomBetween(random, 0.45, 0.85)
    ctx.drawImage(dot, x - radius, y - radius, radius * 2, radius * 2)
  }
  return canvas
})

class PrecipitationInstance {
  readonly resolution = 1
  readonly fps = 60
  private variant: Variant = 'medium'
  private spec: VariantSpec = variants.medium
  private params!: MotionParams
  private surface: CanvasSurface | null = null
  private readonly drops: Drop[] = []
  private readonly random = createRandom(2087)
  private readonly wind = new WindField(13.7)
  private readonly matrix = createPatternMatrix()
  private veilPattern: CanvasPattern | null = null
  private mistPattern: CanvasPattern | null = null
  private veilScroll = [0, 0]
  private mistScroll = 0
  private bandColors: string[] = []
  private tailColors: string[] = []
  private pelletSprites: SpriteCanvas[] = []
  private time = 0

  constructor(config: CanvasProgramConfig, private readonly env: CanvasProgramEnv) {
    this.update(config)
  }

  update(config: CanvasProgramConfig) {
    const variant = stringConfig(config, 'variant', 'medium') as Variant
    this.variant = variants[variant] ? variant : 'medium'
    this.spec = variants[this.variant]
    this.params = readMotionParams(config, '#acd5ff')
    this.wind.gustiness = this.spec.gustiness * (0.4 + this.params.windStrength)
    this.wind.maxWobble = this.spec.wobble
    this.wind.setWind(this.params.windDirection, this.params.windStrength)
    const base = this.params.color
    const highlight = mixRgb(base, { r: 255, g: 255, b: 255 }, 0.35)
    this.bandColors = []
    this.tailColors = []
    for (let band = 0; band < BANDS; band += 1) {
      const t = band / (BANDS - 1)
      const alpha = this.spec.alpha[0] + (this.spec.alpha[1] - this.spec.alpha[0]) * Math.sin(t * Math.PI * 0.62)
      const color = mixRgb(base, highlight, t)
      this.bandColors.push(rgbCss(color, alpha))
      this.tailColors.push(rgbCss(color, alpha * 0.42))
    }
    this.pelletSprites = this.spec.pelletKind === 'hail'
      ? [tintSprite(hailSprite(), mixRgb(base, { r: 255, g: 255, b: 255 }, 0.55), 'precip:hail')]
      : this.spec.pelletKind === 'slush'
        ? [0, 1, 2].map((seed) => tintSprite(slushSprite(seed), mixRgb(base, { r: 240, g: 246, b: 250 }, 0.7), `precip:slush:${seed}`))
        : []
    this.veilPattern = null
    this.mistPattern = null
    for (const drop of this.drops) this.assignKind(drop)
  }

  resize(surface: CanvasSurface) {
    const first = !this.surface
    this.surface = surface
    this.veilPattern = null
    this.mistPattern = null
    if (first) this.populate(true)
  }

  private target() {
    if (!this.surface) return 0
    return populationTarget(this.spec.count, this.params.intensity, this.surface, this.env.quality())
  }

  private populate(initial: boolean) {
    syncPopulation(this.drops, this.target(), () => this.spawn(initial))
  }

  private assignKind(drop: Drop) {
    drop.pellet = this.spec.pellets > 0 && drop.phase / (Math.PI * 2) < this.spec.pellets
    drop.sprite = Math.floor(drop.vis * 997) % Math.max(1, this.pelletSprites.length)
    drop.size = drop.pellet
      ? (this.spec.pelletKind === 'hail' ? randomBetween(this.random, 2.2, 5.2) + (this.random() < 0.08 ? 2.5 : 0) : randomBetween(this.random, 4, 9))
      : 0
  }

  private spawn(initial: boolean): Drop {
    const surface = this.surface!
    const z = 1 - this.random() ** this.spec.depthPower
    const drop: Drop = {
      fade: 1,
      dying: false,
      x: this.random() * surface.width,
      y: initial ? this.random() * surface.height : -this.random() * surface.height * 0.25,
      z,
      band: Math.min(BANDS - 1, Math.floor(z * BANDS)),
      vis: this.random(),
      len: randomBetween(this.random, this.spec.length[0], this.spec.length[1]),
      jitter: this.random() * 2 - 1,
      pellet: false,
      size: 0,
      phase: this.random() * Math.PI * 2,
      sprite: 0,
      vx: 0,
      vy: 0,
    }
    this.assignKind(drop)
    return drop
  }

  private respawnTop(drop: Drop, driftX: number) {
    const surface = this.surface!
    const pad = Math.abs(driftX)
    drop.x = driftX > 0 ? randomBetween(this.random, -pad, surface.width) : randomBetween(this.random, 0, surface.width + pad)
    drop.y = -this.random() * surface.height * 0.12 - drop.len * 40 * surface.unit
    drop.vis = this.random()
  }

  frame(ctx: CanvasRenderingContext2D, dt: number, time: number) {
    const surface = this.surface
    if (!surface) return
    this.time = time
    const spec = this.spec
    const params = this.params
    const unit = surface.unit
    const speed = params.speed
    this.wind.tick(dt, time * (0.6 + speed * 0.4))
    if (dt > 0) this.populate(false)
    stepFades(this.drops, dt, 0.8, 0.6)

    const windX = this.wind.dirX * this.wind.strength * spec.windReach
    const windY = this.wind.dirY * this.wind.strength * spec.windReach * 0.45
    const meanVx = windX * this.wind.gust
    const meanVy = spec.fall + windY
    const driftX = (meanVx / Math.max(80, meanVy)) * surface.height
    const margin = 60 * unit
    const curtainTime = time * speed

    ctx.clearRect(0, 0, surface.width, surface.height)
    this.drawVeil(ctx, surface, dt, meanVx, meanVy)

    for (const drop of this.drops) {
      const perspective = 0.3 + 0.82 * drop.z ** 1.15
      const along = (drop.x * this.wind.dirX + drop.y * this.wind.dirY) / unit
      const gust = this.wind.gustAt(along, curtainTime)
      const weight = drop.pellet ? (spec.pelletKind === 'hail' ? 0.35 : 1.1) : 1
      const fallScale = drop.pellet ? (spec.pelletKind === 'hail' ? 1.05 : 0.42) : 1
      const sway = drop.pellet && spec.pelletKind === 'slush' ? Math.sin(time * 2.2 + drop.phase) * 38 : 0
      const lateral = windX * gust * weight + drop.jitter * spec.jitter * spec.fall * (0.4 + params.spread) + sway
      const vertical = spec.fall * fallScale * (0.86 + drop.vis * 0.28) + windY * gust * weight
      drop.vx = lateral * perspective * speed * unit
      drop.vy = vertical * perspective * speed * unit
      drop.x += drop.vx * dt
      drop.y += drop.vy * dt
      if (drop.y - drop.vy * spec.exposure * drop.len > surface.height + margin) this.respawnTop(drop, driftX)
      const span = surface.width + margin * 2 + Math.abs(driftX)
      if (drop.x < -margin - Math.max(0, driftX)) drop.x += span
      else if (drop.x > surface.width + margin + Math.max(0, -driftX)) drop.x -= span
    }

    this.drawStreaks(ctx, surface, curtainTime)
    if (this.pelletSprites.length) this.drawPellets(ctx, surface)
    resetContext(ctx)
  }

  /** Curtain density in [0, 1]: travelling bands of heavier and lighter rain. */
  private density(drop: Drop, curtainTime: number, unit: number) {
    if (this.spec.curtain <= 0) return 1
    const along = (drop.x * this.wind.dirX - drop.y * this.wind.dirY * 0.25) / unit
    const band = sharedNoise.fbm1(along * 0.0042 - curtainTime * 0.45 + 31.7, 2) * 0.5 + 0.5
    const gust = clamp(this.wind.gust, 0.6, 1.4)
    return clamp((1 - this.spec.curtain + this.spec.curtain * band * 1.25) * gust, 0, 1)
  }

  private drawStreaks(ctx: CanvasRenderingContext2D, surface: CanvasSurface, curtainTime: number) {
    const spec = this.spec
    const unit = surface.unit
    for (let band = 0; band < BANDS; band += 1) {
      const t = band / (BANDS - 1)
      ctx.lineWidth = Math.max(0.35, (spec.width[0] + (spec.width[1] - spec.width[0]) * t * t) * unit)
      ctx.lineCap = band >= 3 ? 'round' : 'butt'
      for (let pass = 0; pass < 2; pass += 1) {
        ctx.strokeStyle = pass === 0 ? this.tailColors[band] : this.bandColors[band]
        ctx.beginPath()
        for (const drop of this.drops) {
          if (drop.band !== band || drop.pellet || drop.fade < 0.5) continue
          if (drop.vis > this.density(drop, curtainTime, unit)) continue
          const ex = spec.exposure * drop.len
          const dx = drop.vx * ex
          const dy = drop.vy * ex
          if (pass === 0) {
            ctx.moveTo(drop.x - dx, drop.y - dy)
            ctx.lineTo(drop.x - dx * 0.45, drop.y - dy * 0.45)
          } else {
            ctx.moveTo(drop.x - dx * 0.5, drop.y - dy * 0.5)
            ctx.lineTo(drop.x, drop.y)
          }
        }
        ctx.stroke()
      }
    }
  }

  private drawPellets(ctx: CanvasRenderingContext2D, surface: CanvasSurface) {
    const unit = surface.unit
    const hail = this.spec.pelletKind === 'hail'
    for (const drop of this.drops) {
      if (!drop.pellet) continue
      const sprite = this.pelletSprites[drop.sprite] || this.pelletSprites[0]
      const size = drop.size * (0.45 + drop.z * 0.85) * unit * this.params.size
      const velocity = Math.hypot(drop.vx, drop.vy)
      const stretch = 1 + (velocity * (hail ? 0.011 : 0.006)) / Math.max(1, size)
      const angle = Math.atan2(drop.vy, drop.vx) - Math.PI / 2
      const alpha = (hail ? 0.55 + drop.z * 0.4 : 0.5 + drop.z * 0.4) * drop.fade
      drawSprite(ctx, sprite, drop.x, drop.y, size, size * stretch, angle, alpha)
    }
  }

  private drawVeil(ctx: CanvasRenderingContext2D, surface: CanvasSurface, dt: number, meanVx: number, meanVy: number) {
    const spec = this.spec
    const params = this.params
    const unit = surface.unit
    if (spec.veil > 0 && params.intensity > 0) {
      const tile = streakTexture(31, 256, this.variant === 'storm' || this.variant === 'heavy' ? 190 : 140)
      if (!this.veilPattern) this.veilPattern = ctx.createPattern(tile, 'repeat')
      const pattern = this.veilPattern
      if (pattern) {
        const rotation = Math.atan2(-meanVx, meanVy)
        const fallSpeed = Math.hypot(meanVx, meanVy) * params.speed
        const layers = [[0.85, 0.42], [1.5, 0.62]] as const
        ctx.fillStyle = pattern
        layers.forEach(([scale, pace], index) => {
          const scrollScale = scale * unit
          this.veilScroll[index] -= (fallSpeed * pace * unit * dt) / scrollScale
          setPatternTransform(pattern, this.matrix, tile.width, tile.height, scrollScale, rotation, index * 97, this.veilScroll[index])
          const gustAlpha = this.variant === 'storm' ? clamp(this.wind.gust, 0.45, 1.6) : 1
          ctx.globalAlpha = clamp(spec.veil * params.intensity * gustAlpha * (index ? 0.8 : 1), 0, 0.6)
          ctx.fillStyle = pattern
          ctx.fillRect(0, 0, surface.width, surface.height)
        })
        ctx.globalAlpha = 1
      }
    }
    if (spec.mist > 0 && params.intensity > 0) {
      const tile = noiseTexture({ seed: 77, period: 3, periodY: 2, octaves: 4, low: 0.32, high: 0.9 })
      if (!this.mistPattern) this.mistPattern = ctx.createPattern(tile, 'repeat')
      const pattern = this.mistPattern
      if (pattern) {
        const scale = 3.2 * unit
        this.mistScroll += ((this.wind.dirX * (12 + this.wind.strength * 60)) * params.speed * unit * dt) / scale
        setPatternTransform(pattern, this.matrix, tile.width, tile.height, scale, 0, this.mistScroll, this.time * 2)
        ctx.globalAlpha = clamp(spec.mist * (0.4 + params.intensity), 0, 0.4)
        ctx.fillStyle = pattern
        ctx.fillRect(0, 0, surface.width, surface.height)
        ctx.globalAlpha = 1
      }
    }
    // Tint the veil layers to the rain colour without allocating gradients per frame.
    if ((spec.veil > 0 || spec.mist > 0) && params.intensity > 0) {
      ctx.globalCompositeOperation = 'source-atop'
      ctx.fillStyle = rgbCss(mixRgb(params.color, { r: 255, g: 255, b: 255 } as Rgb, 0.25))
      ctx.fillRect(0, 0, surface.width, surface.height)
      ctx.globalCompositeOperation = 'source-over'
    }
  }
}

export const precipitationProgram: CanvasProgram = {
  create: (config, env) => new PrecipitationInstance(config, env),
}
