import { createRandom, mixRgb, randomBetween, rgbCss, scaleRgb, smoothstep } from '../canvas-math'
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
import { createPatternMatrix, glowSprite, noiseTexture, setPatternTransform, type SpriteCanvas } from '../canvas-sprites'
import type { CanvasProgram, CanvasProgramConfig, CanvasProgramEnv, CanvasSurface } from '../canvas-types'
import { WindField } from '../canvas-wind'

/**
 * Necrotic: weightlessness and decay.
 * - Grave motes hang almost still, drifting in every direction; their light gutters
 *   irregularly and dies out instead of twinkling.
 * - Soul wisps wander on curling paths and leave long tapering ghost trails that
 *   linger after them.
 * - A low murk creeps along the ground.
 */

interface Mote extends PopulationMember {
  x: number
  y: number
  z: number
  size: number
  age: number
  life: number
  seed: number
}

interface Wisp {
  x: number
  y: number
  trail: Float32Array
  head: number
  count: number
  age: number
  life: number
  seed: number
  sampleClock: number
}

const TRAIL = 28

class NecroticInstance {
  readonly resolution = 1
  readonly fps = 60
  private params!: MotionParams
  private surface: CanvasSurface | null = null
  private readonly random = createRandom(6661)
  private readonly wind = new WindField(29.1, 0.2, 0.1)
  private readonly curl = { x: 0, y: 0 }
  private readonly motes: Mote[] = []
  private readonly wisps: Wisp[] = []
  private readonly matrix = createPatternMatrix()
  private murkPattern: CanvasPattern | null = null
  private glow: SpriteCanvas | null = null
  private wispGlow: SpriteCanvas | null = null
  private wispColor = ''
  private murkColor = ''

  constructor(config: CanvasProgramConfig, private readonly env: CanvasProgramEnv) {
    this.update(config)
  }

  update(config: CanvasProgramConfig) {
    this.params = readMotionParams(config, '#63b86a')
    this.wind.setWind(this.params.windDirection, this.params.windStrength)
    const color = this.params.color
    const pale = mixRgb(color, { r: 220, g: 255, b: 225 }, 0.45)
    this.glow = glowSprite(scaleRgb(color, 0.9), pale, 64)
    this.wispGlow = glowSprite(color, pale, 48)
    this.wispColor = rgbCss(mixRgb(color, pale, 0.3), 1)
    this.murkColor = rgbCss(scaleRgb(color, 0.55), 1)
  }

  resize(surface: CanvasSurface) {
    const first = !this.surface
    this.surface = surface
    this.murkPattern = null
    if (first) syncPopulation(this.motes, this.target(), () => this.spawn(true))
  }

  private target() {
    return this.surface ? populationTarget(110, this.params.intensity, this.surface, this.env.quality()) : 0
  }

  private spawn(initial: boolean): Mote {
    const surface = this.surface!
    const mote: Mote = {
      fade: initial ? 1 : 0,
      dying: false,
      x: this.random() * surface.width,
      y: randomBetween(this.random, 0.15, 1) * surface.height,
      z: this.random() ** 1.3,
      size: randomBetween(this.random, 0.8, 2.4),
      age: 0,
      life: randomBetween(this.random, 5, 13),
      seed: this.random() * 100,
    }
    mote.age = initial ? this.random() * mote.life : 0
    return mote
  }

  private newWisp(): Wisp {
    const surface = this.surface!
    const wisp: Wisp = {
      x: this.random() * surface.width,
      y: randomBetween(this.random, 0.45, 1) * surface.height,
      trail: new Float32Array(TRAIL * 2),
      head: 0,
      count: 0,
      age: 0,
      life: randomBetween(this.random, 6, 12),
      seed: this.random() * 100,
      sampleClock: 0,
    }
    return wisp
  }

  frame(ctx: CanvasRenderingContext2D, dt: number, time: number) {
    const surface = this.surface
    if (!surface) return
    const params = this.params
    const unit = surface.unit
    const step = dt * params.speed
    const t = time * params.speed
    this.wind.tick(dt, t)
    if (dt > 0) syncPopulation(this.motes, this.target(), () => this.spawn(false))
    stepFades(this.motes, dt, 1.6, 1.6)
    const windX = this.wind.dirX * this.wind.strength * 30
    const windY = this.wind.dirY * this.wind.strength * 20
    const wander = 5 + params.spread * 10
    for (const mote of this.motes) {
      mote.age += step
      if (mote.age > mote.life) {
        mote.age = 0
        mote.life = randomBetween(this.random, 5, 13)
        mote.x = this.random() * surface.width
        mote.y = randomBetween(this.random, 0.15, 1) * surface.height
      }
      this.wind.curl(mote.x / unit, mote.y / unit, t * 0.04 + mote.seed, 260, this.curl)
      mote.x += (windX + this.curl.x * wander) * unit * step
      mote.y += (windY + this.curl.y * wander - 2.5) * unit * step
    }

    const wispTarget = Math.max(0, Math.round((3 + params.intensity * 7) * Math.min(1.4, this.env.quality() + 0.2)))
    while (this.wisps.length < wispTarget) this.wisps.push(this.newWisp())
    if (this.wisps.length > wispTarget) this.wisps.length = wispTarget
    for (let index = 0; index < this.wisps.length; index += 1) {
      const wisp = this.wisps[index]
      wisp.age += step
      if (wisp.age > wisp.life) {
        this.wisps[index] = this.newWisp()
        continue
      }
      this.wind.curl(wisp.x / unit, wisp.y / unit, t * 0.12 + wisp.seed, 180, this.curl)
      wisp.x += (windX + this.curl.x * 46) * unit * step
      wisp.y += (windY + this.curl.y * 30 - 16) * unit * step
      wisp.sampleClock += step
      if (wisp.sampleClock > 0.06 || wisp.count === 0) {
        wisp.sampleClock = 0
        wisp.trail[wisp.head * 2] = wisp.x
        wisp.trail[wisp.head * 2 + 1] = wisp.y
        wisp.head = (wisp.head + 1) % TRAIL
        wisp.count = Math.min(TRAIL, wisp.count + 1)
      }
    }

    ctx.clearRect(0, 0, surface.width, surface.height)
    this.drawMurk(ctx, surface, t)
    ctx.globalCompositeOperation = 'lighter'
    const intensity = 0.45 + params.intensity * 0.6
    // Ghost trails: older segments are thinner and dimmer.
    ctx.lineCap = 'round'
    ctx.strokeStyle = this.wispColor
    for (const wisp of this.wisps) {
      const lifeT = wisp.age / wisp.life
      const envelope = smoothstep(0, 0.15, lifeT) * (1 - smoothstep(0.6, 1, lifeT))
      for (let segment = 1; segment < wisp.count; segment += 1) {
        const a = (wisp.head - wisp.count + segment - 1 + TRAIL * 2) % TRAIL
        const b = (a + 1) % TRAIL
        const age = segment / wisp.count
        ctx.globalAlpha = 0.16 * age * age * envelope * intensity
        ctx.lineWidth = (1 + age * 5) * unit
        ctx.beginPath()
        ctx.moveTo(wisp.trail[a * 2], wisp.trail[a * 2 + 1])
        ctx.lineTo(wisp.trail[b * 2], wisp.trail[b * 2 + 1])
        ctx.stroke()
      }
      if (this.wispGlow) drawSprite(ctx, this.wispGlow, wisp.x, wisp.y, 46 * unit, 46 * unit, 0, 0.8 * envelope * intensity)
    }
    if (this.glow) {
      for (const mote of this.motes) {
        const lifeT = mote.age / mote.life
        const envelope = smoothstep(0, 0.2, lifeT) * (1 - smoothstep(0.55, 1, lifeT))
        // Guttering: mostly steady, with irregular dips like a failing light.
        const gutter = sharedNoise.noise1(t * 3.2 + mote.seed)
        const flicker = gutter < -0.35 ? 0.25 : 0.8 + gutter * 0.2
        const size = mote.size * (10 + mote.z * 17) * unit * params.size
        drawSprite(ctx, this.glow, mote.x, mote.y, size, size, 0, envelope * flicker * mote.fade * (0.6 + mote.z * 0.4) * intensity)
      }
    }
    resetContext(ctx)
  }

  private drawMurk(ctx: CanvasRenderingContext2D, surface: CanvasSurface, time: number) {
    const tile = noiseTexture({ seed: 811, period: 4, periodY: 2, octaves: 4, low: 0.4, high: 0.95 })
    if (!this.murkPattern) this.murkPattern = ctx.createPattern(tile, 'repeat')
    const pattern = this.murkPattern
    if (!pattern) return
    const scale = surface.height / tile.height * 1.1
    setPatternTransform(pattern, this.matrix, tile.width, tile.height, scale, 0, time * 4, time * 1.5)
    const top = surface.height * 0.55
    ctx.save()
    ctx.beginPath()
    ctx.rect(0, top, surface.width, surface.height - top)
    ctx.clip()
    ctx.globalAlpha = 0.14 + this.params.intensity * 0.16
    ctx.fillStyle = pattern
    ctx.fillRect(0, top, surface.width, surface.height - top)
    ctx.globalCompositeOperation = 'destination-in'
    const fade = ctx.createLinearGradient(0, top, 0, surface.height)
    fade.addColorStop(0, 'rgba(0,0,0,0)')
    fade.addColorStop(1, 'rgba(0,0,0,1)')
    ctx.globalAlpha = 1
    ctx.fillStyle = fade
    ctx.fillRect(0, top, surface.width, surface.height - top)
    ctx.globalCompositeOperation = 'source-atop'
    ctx.fillStyle = this.murkColor
    ctx.fillRect(0, top, surface.width, surface.height - top)
    ctx.restore()
  }
}

export const necroticProgram: CanvasProgram = {
  create: (config, env) => new NecroticInstance(config, env),
}
