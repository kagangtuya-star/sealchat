import { createRandom, mixRgb, randomBetween, randomSkewed, smoothstep } from '../canvas-math'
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
import { blurSprite, cachedSprite, glowSprite, softDotSprite, tintSprite, type SpriteCanvas } from '../canvas-sprites'
import type { CanvasProgram, CanvasProgramConfig, CanvasProgramEnv, CanvasSurface } from '../canvas-types'
import { WindField } from '../canvas-wind'

/**
 * Magic motes: the quiet baseline of enchantment. Sparse points of light at three
 * depths drift on a slow lifting current, each breathing on its own long cycle;
 * a handful of defocused foreground orbs add depth. Deliberately restrained so it
 * can sit under any other effect for a whole session.
 */

interface Mote extends PopulationMember {
  x: number
  y: number
  z: number
  size: number
  seed: number
  breath: number
  age: number
  life: number
  near: boolean
}

class MotesInstance {
  readonly resolution = 1
  readonly fps = 60
  private params!: MotionParams
  private surface: CanvasSurface | null = null
  private readonly random = createRandom(9137)
  private readonly wind = new WindField(66.1, 0.2, 0.1)
  private readonly curl = { x: 0, y: 0 }
  private readonly motes: Mote[] = []
  private glow: SpriteCanvas | null = null
  private bokeh: SpriteCanvas | null = null

  constructor(config: CanvasProgramConfig, private readonly env: CanvasProgramEnv) {
    this.update(config)
  }

  update(config: CanvasProgramConfig) {
    this.params = readMotionParams(config, '#9d8cff')
    this.wind.setWind(this.params.windDirection, this.params.windStrength)
    const color = this.params.color
    this.glow = glowSprite(color, mixRgb(color, { r: 245, g: 245, b: 255 }, 0.7), 64)
    this.bokeh = tintSprite(cachedSprite('motes:bokeh', () => blurSprite(softDotSprite(0.75), 3)), color, 'motes:bokeh')
  }

  resize(surface: CanvasSurface) {
    const first = !this.surface
    this.surface = surface
    if (first) syncPopulation(this.motes, this.target(), () => this.spawn(true))
  }

  private target() {
    return this.surface ? populationTarget(120, this.params.intensity, this.surface, this.env.quality()) : 0
  }

  private spawn(initial: boolean): Mote {
    const surface = this.surface!
    const near = this.random() < 0.06
    const mote: Mote = {
      fade: initial ? 1 : 0,
      dying: false,
      x: this.random() * surface.width,
      y: this.random() * surface.height,
      z: near ? randomBetween(this.random, 0.88, 1) : this.random() ** 1.3 * 0.85,
      size: randomSkewed(this.random, 0.7, 2.4, 1.8),
      seed: this.random() * 100,
      breath: randomBetween(this.random, 0.08, 0.25),
      age: 0,
      life: randomBetween(this.random, 10, 22),
      near,
    }
    mote.age = initial ? this.random() * mote.life : 0
    return mote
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
    stepFades(this.motes, dt, 2, 2)
    const windX = this.wind.dirX * this.wind.strength * 35
    const windY = this.wind.dirY * this.wind.strength * 20
    const wander = 6 + params.spread * 14
    for (const mote of this.motes) {
      mote.age += step
      if (mote.age > mote.life) {
        mote.age = 0
        mote.x = this.random() * surface.width
        mote.y = this.random() * surface.height
      }
      const perspective = 0.4 + 0.8 * mote.z
      this.wind.curl(mote.x / unit, mote.y / unit, t * 0.05 + mote.z * 2, 300, this.curl)
      mote.x += (windX + this.curl.x * wander) * perspective * unit * step
      mote.y += (windY - 5 + this.curl.y * wander) * perspective * unit * step
      const margin = 16 * unit
      if (mote.x < -margin) mote.x += surface.width + margin * 2
      else if (mote.x > surface.width + margin) mote.x -= surface.width + margin * 2
      if (mote.y < -margin) mote.y += surface.height + margin * 2
      else if (mote.y > surface.height + margin) mote.y -= surface.height + margin * 2
    }

    ctx.clearRect(0, 0, surface.width, surface.height)
    ctx.globalCompositeOperation = 'lighter'
    const intensity = 0.45 + params.intensity * 0.6
    for (const mote of this.motes) {
      const lifeT = mote.age / mote.life
      const envelope = smoothstep(0, 0.12, lifeT) * (1 - smoothstep(0.8, 1, lifeT))
      const breath = 0.55 + 0.45 * (sharedNoise.noise1(t * mote.breath + mote.seed) * 0.5 + 0.5)
      const alpha = envelope * breath * mote.fade * intensity
      if (mote.near) {
        if (!this.bokeh) continue
        const size = mote.size * 28 * unit * params.size
        drawSprite(ctx, this.bokeh, mote.x, mote.y, size, size, 0, alpha * 0.16)
        continue
      }
      if (!this.glow) continue
      const size = mote.size * (9 + mote.z * 17) * unit * params.size
      drawSprite(ctx, this.glow, mote.x, mote.y, size, size, 0, alpha * (0.6 + mote.z * 0.4))
    }
    resetContext(ctx)
  }
}

export const motesProgram: CanvasProgram = {
  create: (config, env) => new MotesInstance(config, env),
}
