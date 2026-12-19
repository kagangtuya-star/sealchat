import { TAU, createRandom, mixRgb, randomBetween, randomSkewed, rgbCss, smoothstep } from '../canvas-math'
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
import { glowSprite, tintSprite, type SpriteCanvas } from '../canvas-sprites'
import type { CanvasProgram, CanvasProgramConfig, CanvasProgramEnv, CanvasSurface } from '../canvas-types'
import { WindField } from '../canvas-wind'
import { puffSprite } from './smoke'

/**
 * Poison: an unstable, polluting gas. Toxic clouds hug the lower part of the frame and
 * swell and shrink irregularly (they never hold a steady shape), sickly specks drift
 * through them, and small bubbles rise, wobble and pop into a brief ring.
 */

interface Cloud extends PopulationMember {
  x: number
  y: number
  size: number
  seed: number
  rot: number
  sprite: number
}

interface Bubble extends PopulationMember {
  x: number
  y: number
  radius: number
  age: number
  life: number
  phase: number
}

class PoisonInstance {
  readonly resolution = 1
  readonly fps = 60
  private params!: MotionParams
  private surface: CanvasSurface | null = null
  private readonly random = createRandom(5303)
  private readonly wind = new WindField(81.3, 0.3, 0.1)
  private readonly curl = { x: 0, y: 0 }
  private readonly clouds: Cloud[] = []
  private readonly bubbles: Bubble[] = []
  private puffs: SpriteCanvas[] = []
  private glow: SpriteCanvas | null = null
  private ring = ''

  constructor(config: CanvasProgramConfig, private readonly env: CanvasProgramEnv) {
    this.update(config)
  }

  update(config: CanvasProgramConfig) {
    this.params = readMotionParams(config, '#85d32f')
    this.wind.setWind(this.params.windDirection, this.params.windStrength)
    const color = this.params.color
    this.puffs = [0, 1, 2, 3].map((seed) => tintSprite(puffSprite(seed), color, `smoke:puff:${seed}`))
    this.glow = glowSprite(color, mixRgb(color, { r: 245, g: 255, b: 200 }, 0.6), 48)
    this.ring = rgbCss(mixRgb(color, { r: 240, g: 255, b: 200 }, 0.4), 1)
  }

  resize(surface: CanvasSurface) {
    const first = !this.surface
    this.surface = surface
    if (first) {
      syncPopulation(this.clouds, this.cloudTarget(), () => this.spawnCloud(true))
      syncPopulation(this.bubbles, this.bubbleTarget(), () => this.spawnBubble(true))
    }
  }

  private cloudTarget() {
    return this.surface ? populationTarget(16, this.params.intensity, this.surface, Math.min(1, this.env.quality() + 0.2)) : 0
  }

  private bubbleTarget() {
    return this.surface ? populationTarget(70, this.params.intensity, this.surface, this.env.quality()) : 0
  }

  private spawnCloud(initial: boolean): Cloud {
    const surface = this.surface!
    return {
      fade: initial ? 1 : 0,
      dying: false,
      x: this.random() * surface.width,
      y: randomBetween(this.random, 0.62, 1.05) * surface.height,
      size: randomBetween(this.random, 200, 380),
      seed: this.random() * 100,
      rot: this.random() * TAU,
      sprite: Math.floor(this.random() * 4),
    }
  }

  private resetBubble(bubble: Bubble, initial: boolean) {
    const surface = this.surface!
    bubble.x = this.random() * surface.width
    bubble.y = randomBetween(this.random, 0.7, 1.02) * surface.height
    bubble.radius = randomSkewed(this.random, 1.5, 6, 2)
    bubble.life = randomBetween(this.random, 2.5, 7)
    bubble.age = initial ? this.random() * bubble.life : 0
  }

  private spawnBubble(initial: boolean): Bubble {
    const bubble: Bubble = { fade: initial ? 1 : 0, dying: false, x: 0, y: 0, radius: 3, age: 0, life: 4, phase: this.random() * TAU }
    this.resetBubble(bubble, initial)
    return bubble
  }

  frame(ctx: CanvasRenderingContext2D, dt: number, time: number) {
    const surface = this.surface
    if (!surface) return
    const params = this.params
    const unit = surface.unit
    const step = dt * params.speed
    const t = time * params.speed
    this.wind.tick(dt, t)
    if (dt > 0) {
      syncPopulation(this.clouds, this.cloudTarget(), () => this.spawnCloud(false))
      syncPopulation(this.bubbles, this.bubbleTarget(), () => this.spawnBubble(false))
    }
    stepFades(this.clouds, dt, 3, 3)
    stepFades(this.bubbles, dt, 1, 1)
    const windX = this.wind.dirX * this.wind.strength * 40
    const windY = this.wind.dirY * this.wind.strength * 15
    for (const cloud of this.clouds) {
      this.wind.curl(cloud.x / unit, cloud.y / unit, t * 0.05 + cloud.seed, 400, this.curl)
      cloud.x += (windX + this.curl.x * (10 + params.spread * 18)) * unit * step
      cloud.y += (windY + this.curl.y * 6) * unit * step
      cloud.rot += 0.03 * step
      const margin = cloud.size * unit
      if (cloud.x < -margin) cloud.x += surface.width + margin * 2
      else if (cloud.x > surface.width + margin) cloud.x -= surface.width + margin * 2
      if (cloud.y < surface.height * 0.5) cloud.y += 2 * unit * step
    }
    for (const bubble of this.bubbles) {
      bubble.age += step
      if (bubble.age > bubble.life + 0.25) this.resetBubble(bubble, false)
      bubble.phase += step * (3 + 8 / bubble.radius)
      if (bubble.age < bubble.life) {
        bubble.x += (windX * 0.5 + Math.sin(bubble.phase) * bubble.radius * 3) * unit * step
        bubble.y -= (10 + bubble.radius * 4) * unit * step
      }
    }

    ctx.clearRect(0, 0, surface.width, surface.height)
    const intensity = 0.45 + params.intensity * 0.6
    for (const cloud of this.clouds) {
      // Unstable breathing: two incommensurate noise rates swell and squeeze the gas.
      const breath = sharedNoise.noise1(t * 0.31 + cloud.seed) * 0.22 + sharedNoise.noise1(t * 0.83 + cloud.seed * 2) * 0.1
      const size = cloud.size * (1 + breath) * unit * params.size
      const alpha = (0.2 + sharedNoise.noise1(t * 0.5 + cloud.seed * 3) * 0.06) * cloud.fade * intensity
      drawSprite(ctx, this.puffs[cloud.sprite], cloud.x, cloud.y, size * 1.4, size * (0.75 - breath * 0.3), cloud.rot, alpha)
    }
    ctx.globalCompositeOperation = 'lighter'
    ctx.strokeStyle = this.ring
    for (const bubble of this.bubbles) {
      const radius = bubble.radius * unit * params.size
      if (bubble.age < bubble.life) {
        const envelope = smoothstep(0, 0.2, bubble.age / bubble.life)
        ctx.globalAlpha = 0.5 * envelope * bubble.fade * intensity
        ctx.lineWidth = Math.max(0.6, radius * 0.25)
        ctx.beginPath()
        ctx.arc(bubble.x, bubble.y, radius, 0, TAU)
        ctx.stroke()
        if (this.glow) drawSprite(ctx, this.glow, bubble.x - radius * 0.35, bubble.y - radius * 0.35, radius * 2.5, radius * 2.5, 0, 0.45 * envelope * bubble.fade)
        ctx.globalAlpha = 1
      } else {
        // Pop: a fast, thin expanding ring that vanishes.
        const pop = (bubble.age - bubble.life) / 0.25
        ctx.globalAlpha = (1 - pop) * 0.6 * bubble.fade * intensity
        ctx.lineWidth = Math.max(0.5, radius * 0.12)
        ctx.beginPath()
        ctx.arc(bubble.x, bubble.y, radius * (1 + pop * 1.8), 0, TAU)
        ctx.stroke()
      }
    }
    resetContext(ctx)
  }
}

export const poisonProgram: CanvasProgram = {
  create: (config, env) => new PoisonInstance(config, env),
}
