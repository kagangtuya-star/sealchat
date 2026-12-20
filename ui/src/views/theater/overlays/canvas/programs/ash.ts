import { approach, clamp, createRandom, mixRgb, randomBetween, randomSkewed, rgbCss, stringConfig, type Rgb } from '../canvas-math'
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
  blurSprite,
  cachedSprite,
  createPatternMatrix,
  createSpriteCanvas,
  glowSprite,
  noiseTexture,
  setPatternTransform,
  softDotSprite,
  tintSprite,
  type SpriteCanvas,
} from '../canvas-sprites'
import type { CanvasProgram, CanvasProgramConfig, CanvasProgramEnv, CanvasSurface } from '../canvas-types'
import { WindField } from '../canvas-wind'

/**
 * Falling combustion residue.
 * - ashfall (volcanic): irregular grey flakes that sink slowly, tumble, and get caught
 *   in slow updrafts; a few still glow and cool; a faint ash haze drifts behind.
 * - soot: smaller, darker, curled flakes that flutter quickly and fall faster.
 */

type Variant = 'ashfall' | 'soot'

interface VariantSpec {
  count: number
  fall: number
  windReach: number
  turbulence: number
  updraft: number
  size: [number, number]
  spin: number
  embers: number
  haze: number
}

const variants: Record<Variant, VariantSpec> = {
  ashfall: { count: 260, fall: 34, windReach: 150, turbulence: 46, updraft: 42, size: [1.4, 7], spin: 0.9, embers: 0.05, haze: 0.16 },
  soot: { count: 150, fall: 62, windReach: 170, turbulence: 34, updraft: 14, size: [1.4, 5.4], spin: 3.4, embers: 0, haze: 0 },
}

interface Flake extends PopulationMember {
  x: number
  y: number
  z: number
  size: number
  sprite: number
  rot: number
  rotV: number
  flip: number
  flipV: number
  vx: number
  vy: number
  ember: number
  emberPhase: number
  dust: boolean
}

const flakeSprite = (seed: number, curled: boolean) => cachedSprite(`ash:flake:${seed}:${curled ? 1 : 0}`, () => {
  const size = 48
  const random = createRandom(seed * 977 + (curled ? 5 : 1))
  const { canvas, ctx } = createSpriteCanvas(size, size)
  const center = size / 2
  const points = 6 + Math.floor(random() * 4)
  ctx.beginPath()
  for (let index = 0; index < points; index += 1) {
    const angle = (index / points) * Math.PI * 2 + random() * 0.4
    const radius = size * (curled ? randomBetween(random, 0.16, 0.4) : randomBetween(random, 0.22, 0.44))
    const x = center + Math.cos(angle) * radius * (curled ? 1.25 : 1)
    const y = center + Math.sin(angle) * radius * (curled ? 0.7 : 1)
    if (index) ctx.lineTo(x, y)
    else ctx.moveTo(x, y)
  }
  ctx.closePath()
  const fill = ctx.createRadialGradient(center * 0.9, center * 0.85, 1, center, center, size * 0.45)
  fill.addColorStop(0, 'rgba(255,255,255,0.95)')
  fill.addColorStop(0.7, 'rgba(205,205,205,0.9)')
  fill.addColorStop(1, 'rgba(150,150,150,0.75)')
  ctx.fillStyle = fill
  ctx.fill()
  if (curled) {
    // Curled edge: a darker rolled lip on one side.
    ctx.globalCompositeOperation = 'source-atop'
    ctx.strokeStyle = 'rgba(110,110,110,0.9)'
    ctx.lineWidth = 4
    ctx.beginPath()
    ctx.arc(center, center + size * 0.2, size * 0.32, Math.PI * 1.1, Math.PI * 1.9)
    ctx.stroke()
  }
  return blurSprite(canvas, 0.6)
})

class AshInstance {
  readonly resolution = 1
  readonly fps = 60
  private variant: Variant = 'ashfall'
  private spec: VariantSpec = variants.ashfall
  private params!: MotionParams
  private surface: CanvasSurface | null = null
  private readonly flakes: Flake[] = []
  private readonly random = createRandom(7331)
  private readonly wind = new WindField(23.9, 0.4, 0.2)
  private readonly curl = { x: 0, y: 0 }
  private readonly matrix = createPatternMatrix()
  private hazePattern: CanvasPattern | null = null
  private hazeScroll = 0
  private sprites: SpriteCanvas[] = []
  private dustSprite: SpriteCanvas | null = null
  private emberGlow: SpriteCanvas | null = null
  private hazeColor = ''

  constructor(config: CanvasProgramConfig, private readonly env: CanvasProgramEnv) {
    this.update(config)
  }

  update(config: CanvasProgramConfig) {
    const variant = stringConfig(config, 'variant', 'ashfall') as Variant
    this.variant = variants[variant] ? variant : 'ashfall'
    this.spec = variants[this.variant]
    this.params = readMotionParams(config, this.variant === 'soot' ? '#34383a' : '#77726f')
    this.wind.setWind(this.params.windDirection, this.params.windStrength)
    const color = this.params.color
    const curled = this.variant === 'soot'
    this.sprites = [0, 1, 2, 3, 4].map((seed) => tintSprite(flakeSprite(seed, curled), color, `ash:flake:${seed}:${curled ? 1 : 0}`))
    this.dustSprite = tintSprite(softDotSprite(0.4), color, 'ash:dust')
    this.emberGlow = glowSprite({ r: 255, g: 110, b: 30 }, { r: 255, g: 210, b: 140 }, 64)
    this.hazeColor = rgbCss(mixRgb(color, { r: 120, g: 115, b: 112 } as Rgb, 0.3))
  }

  resize(surface: CanvasSurface) {
    const first = !this.surface
    this.surface = surface
    this.hazePattern = null
    if (first) syncPopulation(this.flakes, this.target(), () => this.spawn(true))
  }

  private target() {
    return this.surface ? populationTarget(this.spec.count, this.params.intensity, this.surface, this.env.quality()) : 0
  }

  private spawn(initial: boolean): Flake {
    const surface = this.surface!
    const spec = this.spec
    const z = this.random() ** 1.3
    const dust = this.random() < 0.35
    return {
      fade: initial ? 1 : 0,
      dying: false,
      x: this.random() * surface.width,
      y: initial ? this.random() * surface.height : -this.random() * 30 * surface.unit,
      z,
      size: dust ? randomBetween(this.random, 0.8, 2) : randomSkewed(this.random, spec.size[0], spec.size[1], 1.8),
      sprite: Math.floor(this.random() * 5),
      rot: this.random() * Math.PI * 2,
      rotV: randomBetween(this.random, -spec.spin, spec.spin),
      flip: this.random() * Math.PI * 2,
      flipV: randomBetween(this.random, 0.6, 2.2) * spec.spin * (this.random() < 0.5 ? -1 : 1),
      vx: 0,
      vy: spec.fall,
      ember: !dust && this.random() < spec.embers ? randomBetween(this.random, 0.5, 1) : 0,
      emberPhase: this.random() * 100,
      dust,
    }
  }

  frame(ctx: CanvasRenderingContext2D, dt: number, time: number) {
    const surface = this.surface
    if (!surface) return
    const spec = this.spec
    const params = this.params
    const unit = surface.unit
    const speed = params.speed
    this.wind.tick(dt, time * speed)
    if (dt > 0) syncPopulation(this.flakes, this.target(), () => this.spawn(false))
    stepFades(this.flakes, dt, 1.4, 1)
    const windX = this.wind.dirX * this.wind.strength * spec.windReach
    const windY = this.wind.dirY * this.wind.strength * spec.windReach * 0.3
    const turbulence = spec.turbulence * (0.4 + params.spread * 1.2)
    const k = approach(dt * speed, 0.8)
    const margin = 24 * unit
    for (const flake of this.flakes) {
      const perspective = 0.35 + 0.8 * flake.z
      const xr = flake.x / unit
      const yr = flake.y / unit
      this.wind.curl(xr, yr, time * speed * 0.08, 300, this.curl)
      // Slow thermals: broad regions of rising air that sweep across the scene.
      const thermal = sharedNoise.fbm1(time * speed * 0.07 + xr * 0.0016, 2)
      const lift = thermal > 0.2 ? (thermal - 0.2) * spec.updraft * 2.2 : 0
      const drag = flake.dust ? 0.55 : 0.85 + Math.abs(Math.cos(flake.flip)) * 0.4
      flake.vx += (windX * this.wind.gust + this.curl.x * turbulence - flake.vx) * k
      flake.vy += (spec.fall * drag + windY + this.curl.y * turbulence * 0.6 - lift - flake.vy) * k
      flake.x += flake.vx * perspective * speed * unit * dt
      flake.y += flake.vy * perspective * speed * unit * dt
      flake.rot += flake.rotV * dt * speed
      flake.flip += flake.flipV * dt * speed
      if (flake.ember > 0) flake.ember = Math.max(0.02, flake.ember - dt * 0.03)
      if (flake.y > surface.height + margin) {
        flake.y = -margin
        flake.x = this.random() * surface.width
        if (spec.embers && !flake.dust) flake.ember = this.random() < spec.embers ? randomBetween(this.random, 0.5, 1) : 0
      } else if (flake.y < -margin * 4) flake.y = surface.height + margin
      if (flake.x < -margin) flake.x += surface.width + margin * 2
      else if (flake.x > surface.width + margin) flake.x -= surface.width + margin * 2
    }

    ctx.clearRect(0, 0, surface.width, surface.height)
    if (spec.haze > 0) this.drawHaze(ctx, surface, dt, windX)
    for (const flake of this.flakes) {
      const size = flake.size * (0.45 + flake.z * 1.15) * unit * params.size * 1.6
      const alpha = (0.35 + flake.z * 0.6) * flake.fade
      if (flake.dust) {
        drawSprite(ctx, this.dustSprite!, flake.x, flake.y, size, size, 0, alpha * 0.7)
        continue
      }
      const tumble = Math.cos(flake.flip)
      drawSprite(ctx, this.sprites[flake.sprite], flake.x, flake.y, size * 1.5, size * 1.5, flake.rot, alpha * (0.75 + Math.abs(tumble) * 0.25), 0.2 + Math.abs(tumble) * 0.8, 1)
    }
    if (spec.embers && this.emberGlow) {
      ctx.globalCompositeOperation = 'lighter'
      for (const flake of this.flakes) {
        if (flake.ember <= 0.03) continue
        const flicker = 0.65 + 0.35 * sharedNoise.noise1(time * 6 + flake.emberPhase)
        const size = flake.size * (0.45 + flake.z * 1.15) * unit * params.size * 5
        drawSprite(ctx, this.emberGlow, flake.x, flake.y, size, size, 0, flake.ember * flicker * flake.fade * 0.85)
      }
      ctx.globalCompositeOperation = 'source-over'
    }
    resetContext(ctx)
  }

  private drawHaze(ctx: CanvasRenderingContext2D, surface: CanvasSurface, dt: number, windX: number) {
    const tile = noiseTexture({ seed: 709, period: 3, periodY: 2, octaves: 4, low: 0.35, high: 0.95 })
    if (!this.hazePattern) this.hazePattern = ctx.createPattern(tile, 'repeat')
    const pattern = this.hazePattern
    if (!pattern) return
    const scale = surface.height / tile.height * 1.6
    this.hazeScroll -= ((windX + 10) * this.params.speed * surface.unit * dt * 0.5) / scale
    setPatternTransform(pattern, this.matrix, tile.width, tile.height, scale, 0, this.hazeScroll, 0)
    ctx.globalAlpha = clamp(this.spec.haze * (0.3 + this.params.intensity), 0, 0.3)
    ctx.fillStyle = pattern
    ctx.fillRect(0, 0, surface.width, surface.height)
    ctx.globalAlpha = 1
    ctx.globalCompositeOperation = 'source-atop'
    ctx.fillStyle = this.hazeColor
    ctx.fillRect(0, 0, surface.width, surface.height)
    ctx.globalCompositeOperation = 'source-over'
  }
}

export const ashProgram: CanvasProgram = {
  create: (config, env) => new AshInstance(config, env),
}
