import { approach, clamp, createRandom, mixRgb, randomBetween, rgbCss, scaleRgb, smoothstep } from '../canvas-math'
import { DensityField } from '../canvas-density'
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
  noiseTexture,
  setPatternTransform,
  softDotSprite,
  tintSprite,
  type SpriteCanvas,
} from '../canvas-sprites'
import type { CanvasProgram, CanvasProgramConfig, CanvasProgramEnv, CanvasSurface } from '../canvas-types'
import { WindField } from '../canvas-wind'

/**
 * Sandstorm: three coupled layers driven by one gusty wind.
 * - Sand veil: stretched, fast-advecting density field whose thickness follows gusts
 *   (visibility drops when a gust front passes).
 * - Saltating grains: dense near the ground, bouncing in eddies, drawn as short
 *   motion-blurred dashes.
 * - Near grit: a few large defocused streaks rushing past the camera.
 */

interface Grain extends PopulationMember {
  x: number
  y: number
  z: number
  size: number
  vx: number
  vy: number
  band: number
  near: boolean
  hop: number
}

const BANDS = 3

class SandstormInstance {
  readonly resolution = 1
  readonly fps = 60
  private params!: MotionParams
  private surface: CanvasSurface | null = null
  private readonly grains: Grain[] = []
  private readonly random = createRandom(6151)
  private readonly wind = new WindField(77.1, 0.85, 0.16)
  private readonly field = new DensityField()
  private readonly matrix = createPatternMatrix()
  private readonly curl = { x: 0, y: 0 }
  private erosionPattern: CanvasPattern | null = null
  private fieldClock = 1
  private advect = 0
  private advectY = 0
  private bandColors: string[] = []
  private nearSprite: SpriteCanvas | null = null

  constructor(config: CanvasProgramConfig, private readonly env: CanvasProgramEnv) {
    this.update(config)
  }

  update(config: CanvasProgramConfig) {
    this.params = readMotionParams(config, '#c49a58')
    this.wind.gustiness = 0.45 + this.params.windStrength * 0.6
    this.wind.setWind(this.params.windDirection, Math.max(0.12, this.params.windStrength))
    const color = this.params.color
    this.bandColors = [0, 1, 2].map((band) => rgbCss(mixRgb(scaleRgb(color, 0.8), { r: 255, g: 236, b: 200 }, band * 0.18), 0.32 + band * 0.18))
    this.nearSprite = tintSprite(cachedSprite('sand:near', () => blurSprite(softDotSprite(0.5), 4)), color, 'sand:near')
  }

  resize(surface: CanvasSurface) {
    const first = !this.surface
    this.surface = surface
    this.field.resize(surface.width, surface.height, this.env.constrained ? 40 : 56)
    this.erosionPattern = null
    if (first) syncPopulation(this.grains, this.target(), () => this.spawn(true))
  }

  private target() {
    return this.surface ? populationTarget(760, this.params.intensity, this.surface, this.env.quality()) : 0
  }

  private spawn(initial: boolean): Grain {
    const surface = this.surface!
    const near = this.random() < 0.035
    const z = near ? randomBetween(this.random, 0.9, 1) : this.random() ** 1.3 * 0.88
    // Saltation keeps most grains low; higher grains are suspended dust.
    const height = 1 - this.random() ** 2.2
    const grain: Grain = {
      fade: initial ? 1 : 0,
      dying: false,
      x: this.random() * surface.width,
      y: height * surface.height,
      z,
      size: randomBetween(this.random, 0.6, 1.6),
      vx: 0,
      vy: 0,
      band: Math.min(BANDS - 1, Math.floor(z * BANDS)),
      near,
      hop: this.random() * Math.PI * 2,
    }
    return grain
  }

  frame(ctx: CanvasRenderingContext2D, dt: number, time: number) {
    const surface = this.surface
    if (!surface) return
    const params = this.params
    const unit = surface.unit
    const speed = params.speed
    this.wind.tick(dt, time * speed)
    if (dt > 0) syncPopulation(this.grains, this.target(), () => this.spawn(false))
    stepFades(this.grains, dt, 1, 0.8)
    const reach = 260 + params.windStrength * 640
    const windX = this.wind.dirX * reach
    const windY = this.wind.dirY * reach * 0.25
    const k = approach(dt * speed, 0.25)
    const turbulence = 60 + params.spread * 140
    const margin = 40 * unit
    for (const grain of this.grains) {
      const perspective = 0.35 + 0.9 * grain.z + (grain.near ? 1.4 : 0)
      const xr = grain.x / unit
      const yr = grain.y / unit
      const gust = this.wind.gustAt(xr * this.wind.dirX, time * speed)
      this.wind.curl(xr, yr, time * speed * 0.5, 180, this.curl)
      grain.hop += dt * speed * 3
      const hop = Math.sin(grain.hop) * 30 * (grain.y / surface.height)
      grain.vx += (windX * gust + this.curl.x * turbulence - grain.vx) * k
      grain.vy += (windY * gust + this.curl.y * turbulence * 0.7 + hop - grain.vy) * k
      grain.x += grain.vx * perspective * speed * unit * dt
      grain.y += grain.vy * perspective * speed * unit * dt
      const span = surface.width + margin * 2
      if (grain.x < -margin) { grain.x += span; grain.y = (1 - this.random() ** 2.2) * surface.height }
      else if (grain.x > surface.width + margin) { grain.x -= span; grain.y = (1 - this.random() ** 2.2) * surface.height }
      if (grain.y < -margin) grain.y += surface.height + margin
      else if (grain.y > surface.height + margin) grain.y -= surface.height + margin
    }

    this.advect += (windX / 720) * 0.55 * speed * dt
    this.advectY += (windY / 720) * 0.4 * speed * dt
    this.fieldClock += dt
    if (this.fieldClock >= 1 / 30) {
      this.fieldClock = 0
      this.renderField(time)
    }

    ctx.clearRect(0, 0, surface.width, surface.height)
    const gustVeil = clamp(0.82 + (this.wind.gust - 1) * 0.5, 0.55, 1.25)
    this.field.draw(ctx, surface.width, surface.height, clamp(gustVeil, 0, 1))
    this.erode(ctx, surface, time)
    this.drawGrains(ctx, surface)
    resetContext(ctx)
  }

  private renderField(time: number) {
    const params = this.params
    const aspect = (this.surface?.width ?? 16) / Math.max(1, this.surface?.height ?? 9)
    const ax = this.advect
    const ay = this.advectY
    const evolve = time * params.speed * 0.08
    const intensity = params.intensity
    const sample = (u: number, v: number) => {
      const x = u * aspect
      const warp = sharedNoise.noise3(x * 0.6, v * 2, evolve) * 0.35
      const n = sharedNoise.fbm3((x - ax) * 1.1 + warp, (v - ay) * 4.2, evolve, 3) * 0.5 + 0.5
      const ground = 0.35 + smoothstep(0.1, 1, v) * 0.75
      return (0.32 + smoothstep(0.3, 0.85, n) * 0.8) * ground * (0.4 + intensity * 0.75)
    }
    const color = params.color
    this.field.render(sample, scaleRgb(color, 0.78), mixRgb(color, { r: 255, g: 230, b: 190 }, 0.2), 0.88)
  }

  private erode(ctx: CanvasRenderingContext2D, surface: CanvasSurface, time: number) {
    const tile = noiseTexture({ seed: 613, period: 6, periodY: 2, octaves: 5, low: 0.4, high: 0.95 })
    if (!this.erosionPattern) this.erosionPattern = ctx.createPattern(tile, 'repeat')
    const pattern = this.erosionPattern
    if (!pattern) return
    const scale = surface.height / tile.height * 0.9
    setPatternTransform(pattern, this.matrix, tile.width, tile.height, scale, 0, -(this.advect * 2.2 * surface.height) / scale, time * 3)
    ctx.globalCompositeOperation = 'destination-out'
    ctx.globalAlpha = 0.32
    ctx.fillStyle = pattern
    ctx.fillRect(0, 0, surface.width, surface.height)
    ctx.globalCompositeOperation = 'source-over'
    ctx.globalAlpha = 1
  }

  private drawGrains(ctx: CanvasRenderingContext2D, surface: CanvasSurface) {
    const unit = surface.unit
    const sizeScale = this.params.size
    ctx.lineCap = 'round'
    for (let band = 0; band < BANDS; band += 1) {
      ctx.strokeStyle = this.bandColors[band]
      ctx.lineWidth = (0.7 + band * 0.55) * unit * sizeScale
      ctx.beginPath()
      for (const grain of this.grains) {
        if (grain.near || grain.band !== band || grain.fade < 0.5) continue
        const blur = 0.012 + grain.z * 0.012
        ctx.moveTo(grain.x - grain.vx * blur * unit, grain.y - grain.vy * blur * unit)
        ctx.lineTo(grain.x, grain.y)
      }
      ctx.stroke()
    }
    if (!this.nearSprite) return
    for (const grain of this.grains) {
      if (!grain.near) continue
      const size = grain.size * 9 * unit * sizeScale
      const velocity = Math.hypot(grain.vx, grain.vy)
      drawSprite(ctx, this.nearSprite, grain.x, grain.y, size, size * (1 + velocity * 0.02), Math.atan2(grain.vy, grain.vx) - Math.PI / 2, 0.22 * grain.fade)
    }
  }
}

export const sandstormProgram: CanvasProgram = {
  create: (config, env) => new SandstormInstance(config, env),
}
