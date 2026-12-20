import { approach, clamp, createRandom, mixRgb, randomBetween, randomSkewed, rgbCss, stringConfig } from '../canvas-math'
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
  blurSprite,
  cachedSprite,
  createPatternMatrix,
  createSpriteCanvas,
  noiseTexture,
  setPatternTransform,
  softDotSprite,
  tintSprite,
  type SpriteCanvas,
} from '../canvas-sprites'
import type { CanvasProgram, CanvasProgramConfig, CanvasProgramEnv, CanvasSurface } from '../canvas-types'
import { WindField } from '../canvas-wind'

/**
 * Snow family: light snow, snowfall and blizzard.
 *
 * Flakes are drag-dominated: they ease toward the local air velocity (wind + gust +
 * curl eddies) instead of moving at a fixed angle, sway on individual pendulum
 * rhythms and tumble (crystal flakes foreshorten as they turn). Depth controls size,
 * blur (near flakes are defocused bokeh), speed and alpha. Blizzard adds strong eddies,
 * motion-stretched flakes and a gust-driven whiteout veil that changes visibility.
 */

type Variant = 'light' | 'normal' | 'blizzard'

interface VariantSpec {
  count: number
  fall: number
  windReach: number
  turbulence: number
  eddy: number
  sway: [number, number]
  size: [number, number]
  crystalShare: number
  nearShare: number
  veil: number
  gustiness: number
  stretch: number
}

const variants: Record<Variant, VariantSpec> = {
  light: { count: 210, fall: 62, windReach: 150, turbulence: 26, eddy: 420, sway: [14, 42], size: [2.8, 12], crystalShare: 0.3, nearShare: 0.05, veil: 0, gustiness: 0.25, stretch: 0 },
  normal: { count: 380, fall: 82, windReach: 220, turbulence: 38, eddy: 360, sway: [12, 36], size: [2.8, 14], crystalShare: 0.26, nearShare: 0.07, veil: 0, gustiness: 0.35, stretch: 0 },
  blizzard: { count: 860, fall: 150, windReach: 980, turbulence: 240, eddy: 300, sway: [4, 12], size: [2.2, 10], crystalShare: 0.08, nearShare: 0.06, veil: 0.24, gustiness: 0.9, stretch: 0.0065 },
}

interface Flake extends PopulationMember {
  x: number
  y: number
  z: number
  size: number
  kind: 0 | 1 | 2
  sprite: number
  swayPhase: number
  swayFreq: number
  swayAmp: number
  rot: number
  rotV: number
  flip: number
  flipV: number
  vx: number
  vy: number
  near: boolean
}

const crystalSprite = (seed: number) => cachedSprite(`snow:crystal:${seed}`, () => {
  const size = 72
  const random = createRandom(seed * 7919 + 3)
  const { canvas, ctx } = createSpriteCanvas(size, size)
  const center = size / 2
  const arm = size * 0.42
  const plate = seed % 3 === 2
  ctx.strokeStyle = 'rgba(255,255,255,1)'
  ctx.lineCap = 'round'
  ctx.lineJoin = 'round'
  const branches = Array.from({ length: 2 + Math.floor(random() * 3) }, () => ({
    at: randomBetween(random, 0.28, 0.82),
    length: randomBetween(random, 0.18, 0.42),
  }))
  for (let index = 0; index < 6; index += 1) {
    const angle = index * Math.PI / 3
    const cos = Math.cos(angle)
    const sin = Math.sin(angle)
    ctx.lineWidth = 2.6
    ctx.beginPath()
    ctx.moveTo(center, center)
    ctx.lineTo(center + cos * arm, center + sin * arm)
    ctx.stroke()
    ctx.lineWidth = 1.8
    for (const branch of branches) {
      const bx = center + cos * arm * branch.at
      const by = center + sin * arm * branch.at
      const length = arm * branch.length * (1 - branch.at * 0.45)
      for (const side of [-1, 1]) {
        const branchAngle = angle + side * Math.PI / 3
        ctx.beginPath()
        ctx.moveTo(bx, by)
        ctx.lineTo(bx + Math.cos(branchAngle) * length, by + Math.sin(branchAngle) * length)
        ctx.stroke()
      }
    }
  }
  if (plate) {
    ctx.lineWidth = 1.6
    ctx.beginPath()
    for (let index = 0; index <= 6; index += 1) {
      const angle = index * Math.PI / 3 + Math.PI / 6
      const x = center + Math.cos(angle) * arm * 0.36
      const y = center + Math.sin(angle) * arm * 0.36
      if (index) ctx.lineTo(x, y)
      else ctx.moveTo(x, y)
    }
    ctx.stroke()
  }
  const glow = ctx.createRadialGradient(center, center, 0, center, center, arm * 0.5)
  glow.addColorStop(0, 'rgba(255,255,255,0.9)')
  glow.addColorStop(1, 'rgba(255,255,255,0)')
  ctx.fillStyle = glow
  ctx.fillRect(0, 0, size, size)
  return blurSprite(canvas, 0.7)
})

const clumpSprite = (seed: number) => cachedSprite(`snow:clump:${seed}`, () => {
  const size = 48
  const random = createRandom(seed * 131 + 11)
  const { canvas, ctx } = createSpriteCanvas(size, size)
  const dot = softDotSprite(0.45)
  for (let index = 0; index < 7; index += 1) {
    const radius = randomBetween(random, 4, 9)
    const x = size / 2 + randomBetween(random, -8, 8)
    const y = size / 2 + randomBetween(random, -8, 8)
    ctx.globalAlpha = randomBetween(random, 0.55, 1)
    ctx.drawImage(dot, x - radius, y - radius, radius * 2, radius * 2)
  }
  return canvas
})

class SnowInstance {
  readonly resolution = 1
  readonly fps = 60
  private variant: Variant = 'normal'
  private spec: VariantSpec = variants.normal
  private params!: MotionParams
  private surface: CanvasSurface | null = null
  private readonly flakes: Flake[] = []
  private readonly random = createRandom(4441)
  private readonly wind = new WindField(51.3)
  private readonly curl = { x: 0, y: 0 }
  private readonly matrix = createPatternMatrix()
  private veilPattern: CanvasPattern | null = null
  private veilScroll = [0, 0]
  private softSprites: SpriteCanvas[] = []
  private crystalSprites: SpriteCanvas[] = []
  private clumpSprites: SpriteCanvas[] = []
  private nearSprite: SpriteCanvas | null = null

  constructor(config: CanvasProgramConfig, private readonly env: CanvasProgramEnv) {
    this.update(config)
  }

  update(config: CanvasProgramConfig) {
    const variant = stringConfig(config, 'variant', 'normal') as Variant
    this.variant = variants[variant] ? variant : 'normal'
    this.spec = variants[this.variant]
    this.params = readMotionParams(config, '#ffffff')
    this.wind.gustiness = this.spec.gustiness * (0.35 + this.params.windStrength)
    this.wind.maxWobble = this.variant === 'blizzard' ? 0.32 : 0.12
    this.wind.setWind(this.params.windDirection, this.params.windStrength)
    const color = this.params.color
    const soft = softDotSprite(0.32)
    this.softSprites = [tintSprite(soft, color, 'snow:soft'), tintSprite(softDotSprite(0.6), color, 'snow:soft-hard')]
    this.crystalSprites = [0, 1, 2, 3, 4, 5].map((seed) => tintSprite(crystalSprite(seed), color, `snow:crystal:${seed}`))
    this.clumpSprites = [0, 1, 2].map((seed) => tintSprite(clumpSprite(seed), color, `snow:clump:${seed}`))
    this.nearSprite = tintSprite(cachedSprite('snow:bokeh', () => blurSprite(softDotSprite(0.55), 5)), color, 'snow:bokeh')
    this.veilPattern = null
  }

  resize(surface: CanvasSurface) {
    const first = !this.surface
    this.surface = surface
    this.veilPattern = null
    if (first) syncPopulation(this.flakes, this.target(), () => this.spawn(true))
  }

  private target() {
    return this.surface ? populationTarget(this.spec.count, this.params.intensity, this.surface, this.env.quality()) : 0
  }

  private spawn(initial: boolean): Flake {
    const surface = this.surface!
    const spec = this.spec
    const near = this.random() < spec.nearShare
    const z = near ? randomBetween(this.random, 0.86, 1) : this.random() ** 1.4 * 0.85
    const kindRoll = this.random()
    const kind: Flake['kind'] = !near && z > 0.35 && kindRoll < spec.crystalShare ? 1 : kindRoll > 0.88 ? 2 : 0
    const flake: Flake = {
      fade: initial ? 1 : 0,
      dying: false,
      x: this.random() * surface.width,
      y: initial ? this.random() * surface.height : -this.random() * 40 * surface.unit,
      z,
      size: randomSkewed(this.random, spec.size[0], spec.size[1], 2.2),
      kind,
      sprite: Math.floor(this.random() * 6),
      swayPhase: this.random() * Math.PI * 2,
      swayFreq: randomBetween(this.random, 0.35, 1.1),
      swayAmp: randomBetween(this.random, spec.sway[0], spec.sway[1]),
      rot: this.random() * Math.PI * 2,
      rotV: randomBetween(this.random, -0.9, 0.9),
      flip: this.random() * Math.PI * 2,
      flipV: randomBetween(this.random, 0.4, 1.8) * (this.random() < 0.5 ? -1 : 1),
      vx: 0,
      vy: spec.fall * 0.8,
      near,
    }
    return flake
  }

  frame(ctx: CanvasRenderingContext2D, dt: number, time: number) {
    const surface = this.surface
    if (!surface) return
    const spec = this.spec
    const params = this.params
    const unit = surface.unit
    const speed = params.speed
    this.wind.tick(dt, time * (0.55 + speed * 0.45))
    if (dt > 0) syncPopulation(this.flakes, this.target(), () => this.spawn(false))
    stepFades(this.flakes, dt, 1.4, 1)

    const windX = this.wind.dirX * this.wind.strength * spec.windReach
    const windY = this.wind.dirY * this.wind.strength * spec.windReach * 0.35
    const turbulence = spec.turbulence * (0.35 + params.spread * 1.3)
    const k = approach(dt * speed, this.variant === 'blizzard' ? 0.35 : 0.7)
    const margin = 30 * unit
    const evolve = time * speed * (this.variant === 'blizzard' ? 0.35 : 0.12)

    for (const flake of this.flakes) {
      const perspective = 0.3 + 0.85 * flake.z
      const xr = flake.x / unit
      const yr = flake.y / unit
      const gust = this.wind.gustAt(xr * this.wind.dirX + yr * this.wind.dirY, time * speed)
      this.wind.curl(xr / perspective, yr / perspective, evolve, spec.eddy, this.curl)
      flake.swayPhase += flake.swayFreq * dt * speed * Math.PI * 2
      const sway = Math.cos(flake.swayPhase) * flake.swayAmp * (0.6 + params.spread * 0.8)
      const heavy = 0.75 + flake.size / spec.size[1] * 0.5
      const targetVx = windX * gust + this.curl.x * turbulence + sway
      const targetVy = spec.fall * heavy + windY * gust + this.curl.y * turbulence * 0.55
      flake.vx += (targetVx - flake.vx) * k
      flake.vy += (targetVy - flake.vy) * k
      flake.x += flake.vx * perspective * speed * unit * dt
      flake.y += Math.max(-spec.fall * 0.6, flake.vy) * perspective * speed * unit * dt
      flake.rot += flake.rotV * dt * speed
      flake.flip += flake.flipV * dt * speed
      if (flake.y > surface.height + margin) {
        flake.y = -margin * (0.5 + this.random())
        flake.x = this.random() * surface.width - windX * 0.6 * unit
      } else if (flake.y < -margin * 3) {
        flake.y = surface.height + margin
      }
      if (flake.x < -margin) flake.x += surface.width + margin * 2
      else if (flake.x > surface.width + margin) flake.x -= surface.width + margin * 2
    }

    ctx.clearRect(0, 0, surface.width, surface.height)
    if (spec.veil > 0) this.drawVeil(ctx, surface, dt, windX)
    this.drawFlakes(ctx, surface)
    resetContext(ctx)
  }

  private drawFlakes(ctx: CanvasRenderingContext2D, surface: CanvasSurface) {
    const unit = surface.unit
    const sizeScale = this.params.size
    const stretchFactor = this.spec.stretch
    for (const flake of this.flakes) {
      const depthSize = flake.near ? 3.2 + (flake.z - 0.86) * 12 : 0.45 + flake.z * 1.25
      const size = flake.size * depthSize * unit * sizeScale
      const depthAlpha = flake.near ? 0.32 : 0.28 + flake.z * 0.72
      const alpha = depthAlpha * flake.fade
      if (flake.near && this.nearSprite) {
        drawSprite(ctx, this.nearSprite, flake.x, flake.y, size, size, 0, alpha)
        continue
      }
      if (flake.kind === 1 && size > 3.2 * unit) {
        const sprite = this.crystalSprites[flake.sprite % this.crystalSprites.length]
        const tumble = 0.35 + 0.65 * Math.abs(Math.cos(flake.flip))
        drawSprite(ctx, sprite, flake.x, flake.y, size * 1.35, size * 1.35, flake.rot, alpha, tumble, 1)
        continue
      }
      if (flake.kind === 2) {
        const sprite = this.clumpSprites[flake.sprite % this.clumpSprites.length]
        drawSprite(ctx, sprite, flake.x, flake.y, size * 1.2, size * 1.2, flake.rot, alpha * 0.9)
        continue
      }
      const sprite = this.softSprites[flake.z > 0.5 ? 1 : 0]
      if (stretchFactor > 0) {
        const velocity = Math.hypot(flake.vx, flake.vy)
        const stretch = 1 + velocity * stretchFactor
        drawSprite(ctx, sprite, flake.x, flake.y, size, size * stretch, Math.atan2(flake.vy, flake.vx) - Math.PI / 2, alpha)
      } else {
        drawSprite(ctx, sprite, flake.x, flake.y, size, size, 0, alpha)
      }
    }
  }

  /** Blowing-snow whiteout: two noise sheets racing with the wind, alpha follows gusts. */
  private drawVeil(ctx: CanvasRenderingContext2D, surface: CanvasSurface, dt: number, windX: number) {
    const tile = noiseTexture({ seed: 211, period: 4, periodY: 2, octaves: 5, low: 0.35, high: 0.95 })
    if (!this.veilPattern) this.veilPattern = ctx.createPattern(tile, 'repeat')
    const pattern = this.veilPattern
    if (!pattern) return
    const unit = surface.unit
    const params = this.params
    const visibility = clamp((this.wind.gust - 0.55) / 1.2, 0, 1)
    const rotation = Math.atan2(this.wind.dirY, this.wind.dirX) * 0.25
    const layers = [[3.4, 0.55], [2.1, 0.9]] as const
    layers.forEach(([scale, pace], index) => {
      const s = scale * unit
      this.veilScroll[index] -= ((Math.abs(windX) + 120) * pace * params.speed * unit * dt) / s * Math.sign(windX || 1)
      setPatternTransform(pattern, this.matrix, tile.width, tile.height, s, rotation, this.veilScroll[index], index * 61)
      ctx.globalAlpha = clamp(this.spec.veil * (0.35 + params.intensity * 0.65) * (0.35 + visibility * 1.1) * (index ? 0.7 : 1), 0, 0.55)
      ctx.fillStyle = pattern
      ctx.fillRect(0, 0, surface.width, surface.height)
    })
    ctx.globalAlpha = 1
    ctx.globalCompositeOperation = 'source-atop'
    ctx.fillStyle = rgbCss(mixRgb(params.color, { r: 230, g: 238, b: 246 }, 0.4))
    ctx.fillRect(0, 0, surface.width, surface.height)
    ctx.globalCompositeOperation = 'source-over'
  }
}

export const snowProgram: CanvasProgram = {
  create: (config, env) => new SnowInstance(config, env),
}
