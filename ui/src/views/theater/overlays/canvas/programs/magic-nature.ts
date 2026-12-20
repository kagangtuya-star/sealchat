import { TAU, createRandom, mixRgb, randomBetween, rgbCss, smoothstep } from '../canvas-math'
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
import { glowSprite, type SpriteCanvas } from '../canvas-sprites'
import type { CanvasProgram, CanvasProgramConfig, CanvasProgramEnv, CanvasSurface } from '../canvas-types'
import { WindField } from '../canvas-wind'
import { foliageSprites, type FoliageSpriteSet } from './foliage-sprites'

/**
 * Nature: life and growth. Luminous tendrils sprout from the lower edges, unfurl along
 * curling paths (curvature oscillates like a climbing vine), bud small leaves, then
 * dissolve from the root upward. Glowing seeds rise in slow spirals on organic air
 * currents. Movement accelerates and eases like something alive, never mechanically.
 */

const MAX_POINTS = 96

interface Tendril {
  points: Float32Array
  count: number
  tail: number
  x: number
  y: number
  heading: number
  curlRate: number
  curlPhase: number
  growth: number
  maxLength: number
  length: number
  hold: number
  stage: 0 | 1 | 2
  sinceSample: number
  seed: number
  side: number
}

interface Seed extends PopulationMember {
  x: number
  y: number
  z: number
  size: number
  phase: number
  age: number
  life: number
}

class NatureInstance {
  readonly resolution = 1
  readonly fps = 60
  private params!: MotionParams
  private surface: CanvasSurface | null = null
  private readonly random = createRandom(1901)
  private readonly wind = new WindField(55.5, 0.25, 0.1)
  private readonly curl = { x: 0, y: 0 }
  private readonly tendrils: Tendril[] = []
  private readonly seeds: Seed[] = []
  private glow: SpriteCanvas | null = null
  private leaf: FoliageSpriteSet | null = null
  private stemColor = ''
  private stemGlow = ''

  constructor(config: CanvasProgramConfig, private readonly env: CanvasProgramEnv) {
    this.update(config)
  }

  update(config: CanvasProgramConfig) {
    this.params = readMotionParams(config, '#77d96a')
    this.wind.setWind(this.params.windDirection, this.params.windStrength)
    const color = this.params.color
    const light = mixRgb(color, { r: 245, g: 255, b: 210 }, 0.55)
    this.glow = glowSprite(color, light, 64)
    this.leaf = foliageSprites('leaf', mixRgb(color, light, 0.3), 91)
    this.stemColor = rgbCss(light, 1)
    this.stemGlow = rgbCss(color, 1)
  }

  resize(surface: CanvasSurface) {
    const first = !this.surface
    this.surface = surface
    if (first) syncPopulation(this.seeds, this.seedTarget(), () => this.spawnSeed(true))
  }

  private seedTarget() {
    return this.surface ? populationTarget(90, this.params.intensity, this.surface, this.env.quality()) : 0
  }

  private spawnSeed(initial: boolean): Seed {
    const surface = this.surface!
    const seed: Seed = {
      fade: initial ? 1 : 0,
      dying: false,
      x: this.random() * surface.width,
      y: randomBetween(this.random, 0.2, 1.05) * surface.height,
      z: this.random() ** 1.2,
      size: randomBetween(this.random, 0.8, 2.2),
      phase: this.random() * TAU,
      age: 0,
      life: randomBetween(this.random, 7, 15),
    }
    seed.age = initial ? this.random() * seed.life : 0
    return seed
  }

  private newTendril(): Tendril {
    const surface = this.surface!
    const fromSide = this.random() < 0.3
    const side = this.random() < 0.5 ? -1 : 1
    const x = fromSide ? (side < 0 ? 0 : surface.width) : this.random() * surface.width
    const y = fromSide ? randomBetween(this.random, 0.55, 1) * surface.height : surface.height + 4 * surface.unit
    const heading = fromSide ? (side < 0 ? -0.5 : -Math.PI + 0.5) : -Math.PI / 2 + randomBetween(this.random, -0.5, 0.5)
    const tendril: Tendril = {
      points: new Float32Array(MAX_POINTS * 2),
      count: 1,
      tail: 0,
      x,
      y,
      heading,
      curlRate: randomBetween(this.random, 0.6, 1.4),
      curlPhase: this.random() * TAU,
      growth: randomBetween(this.random, 38, 70),
      maxLength: randomBetween(this.random, 180, 420),
      length: 0,
      hold: randomBetween(this.random, 1, 2.5),
      stage: 0,
      sinceSample: 0,
      seed: this.random() * 100,
      side: this.random() < 0.5 ? -1 : 1,
    }
    tendril.points[0] = x
    tendril.points[1] = y
    return tendril
  }

  private stepTendril(tendril: Tendril, step: number, unit: number, time: number) {
    if (tendril.stage === 0) {
      // Growth eases out as the vine reaches its length, like a shoot slowing down.
      const progress = tendril.length / tendril.maxLength
      const speed = tendril.growth * (1 - smoothstep(0.6, 1, progress) * 0.85)
      const curvature = Math.sin(time * tendril.curlRate + tendril.curlPhase) * (0.9 + progress * 1.8) * tendril.side
        + sharedNoise.noise1(time * 0.4 + tendril.seed) * 0.6
      // Phototropism: gently bias back toward "up".
      const up = Math.atan2(Math.sin(-Math.PI / 2 - tendril.heading), Math.cos(-Math.PI / 2 - tendril.heading))
      tendril.heading += (curvature + up * 0.6) * step
      const distance = speed * step
      tendril.x += Math.cos(tendril.heading) * distance * unit
      tendril.y += Math.sin(tendril.heading) * distance * unit
      tendril.length += distance
      tendril.sinceSample += distance
      if (tendril.sinceSample >= 5 && tendril.count < MAX_POINTS) {
        tendril.sinceSample = 0
        tendril.points[tendril.count * 2] = tendril.x
        tendril.points[tendril.count * 2 + 1] = tendril.y
        tendril.count += 1
      }
      if (tendril.length >= tendril.maxLength || tendril.count >= MAX_POINTS) tendril.stage = 1
    } else if (tendril.stage === 1) {
      tendril.hold -= step
      if (tendril.hold <= 0) tendril.stage = 2
    } else {
      tendril.tail += step * 14
    }
  }

  frame(ctx: CanvasRenderingContext2D, dt: number, time: number) {
    const surface = this.surface
    if (!surface) return
    const params = this.params
    const unit = surface.unit
    const step = dt * params.speed
    const t = time * params.speed
    this.wind.tick(dt, t)
    if (dt > 0) syncPopulation(this.seeds, this.seedTarget(), () => this.spawnSeed(false))
    stepFades(this.seeds, dt, 1.5, 1.5)
    const tendrilTarget = Math.round((2 + params.intensity * 6) * Math.min(1, this.env.quality() + 0.25))
    if (this.tendrils.length < tendrilTarget && dt > 0 && this.random() < step * 0.8) this.tendrils.push(this.newTendril())
    for (let index = this.tendrils.length - 1; index >= 0; index -= 1) {
      const tendril = this.tendrils[index]
      this.stepTendril(tendril, step, unit, t)
      if (tendril.tail >= tendril.count) this.tendrils.splice(index, 1)
    }
    const windX = this.wind.dirX * this.wind.strength * 40
    for (const seed of this.seeds) {
      seed.age += step
      if (seed.age > seed.life) {
        seed.age = 0
        seed.x = this.random() * surface.width
        seed.y = randomBetween(this.random, 0.55, 1.05) * surface.height
      }
      seed.phase += step * 1.6
      this.wind.curl(seed.x / unit, seed.y / unit, t * 0.06, 280, this.curl)
      const perspective = 0.4 + 0.8 * seed.z
      const spiral = 10 + params.spread * 14
      seed.x += (windX + Math.cos(seed.phase) * spiral + this.curl.x * 12) * perspective * unit * step
      seed.y += (-16 + Math.sin(seed.phase) * spiral * 0.4 + this.curl.y * 8) * perspective * unit * step
      if (seed.y < -10 * unit) seed.y = surface.height + 10 * unit
      if (seed.x < -10 * unit) seed.x += surface.width + 20 * unit
      else if (seed.x > surface.width + 10 * unit) seed.x -= surface.width + 20 * unit
    }

    ctx.clearRect(0, 0, surface.width, surface.height)
    ctx.globalCompositeOperation = 'lighter'
    const intensity = 0.45 + params.intensity * 0.6
    ctx.lineCap = 'round'
    ctx.lineJoin = 'round'
    for (const tendril of this.tendrils) this.drawTendril(ctx, tendril, unit, intensity)
    if (this.glow) {
      for (const seed of this.seeds) {
        const lifeT = seed.age / seed.life
        const envelope = smoothstep(0, 0.15, lifeT) * (1 - smoothstep(0.7, 1, lifeT))
        const size = seed.size * (10 + seed.z * 15) * unit * params.size
        drawSprite(ctx, this.glow, seed.x, seed.y, size, size, 0, envelope * seed.fade * (0.6 + seed.z * 0.4) * intensity)
      }
    }
    resetContext(ctx)
  }

  private drawTendril(ctx: CanvasRenderingContext2D, tendril: Tendril, unit: number, intensity: number) {
    const start = Math.floor(tendril.tail)
    if (tendril.count - start < 2) return
    const points = tendril.points
    const chunk = 6
    for (let pass = 0; pass < 2; pass += 1) {
      ctx.strokeStyle = pass === 0 ? this.stemGlow : this.stemColor
      for (let from = start; from < tendril.count - 1; from += chunk) {
        const to = Math.min(tendril.count - 1, from + chunk)
        const along = from / Math.max(1, tendril.count)
        const width = (1 - along * 0.7) * (pass === 0 ? 11 : 2.6) * unit * this.params.size
        const dissolve = smoothstep(start, start + 10, from)
        ctx.globalAlpha = (pass === 0 ? 0.12 : 0.62) * intensity * (start > 0 ? dissolve : 1)
        ctx.lineWidth = width
        ctx.beginPath()
        ctx.moveTo(points[from * 2], points[from * 2 + 1])
        for (let index = from + 1; index <= to; index += 1) ctx.lineTo(points[index * 2], points[index * 2 + 1])
        ctx.stroke()
      }
    }
    const leaf = this.leaf
    if (leaf) {
      for (let index = Math.max(start, 6); index < tendril.count - 2; index += 9) {
        const x = points[index * 2]
        const y = points[index * 2 + 1]
        const dx = points[index * 2 + 2] - x
        const dy = points[index * 2 + 3] - y
        const side = (index / 9) % 2 < 1 ? 1 : -1
        const angle = Math.atan2(dy, dx) + side * 0.9
        const grow = Math.min(1, (tendril.count - index) / 12)
        const size = 24 * unit * grow * this.params.size
        drawSprite(ctx, leaf.front, x + Math.cos(angle) * size * 0.4, y + Math.sin(angle) * size * 0.4, size, size, angle + Math.PI / 2, 0.7 * intensity)
      }
    }
    if (tendril.stage === 0 && this.glow) {
      const size = 34 * unit
      drawSprite(ctx, this.glow, tendril.x, tendril.y, size, size, 0, 0.8 * intensity)
    }
  }
}

export const natureProgram: CanvasProgram = {
  create: (config, env) => new NatureInstance(config, env),
}
