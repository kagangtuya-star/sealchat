import { TAU, adjustRgb, createRandom, randomBetween, rgbCss, smoothstep } from '../canvas-math'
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

/**
 * Psychic: dislocation. Points of thought ride slow interfering wave fields and phase
 * in and out of perception. Every element is drawn as two hue-split copies whose
 * registration drifts apart and back together, and faint concentric ripples spread
 * outward from shifting centres, also doubled. Slow, quiet, slightly wrong.
 */

interface Thought extends PopulationMember {
  x: number
  y: number
  z: number
  size: number
  seed: number
}

interface Ripple {
  x: number
  y: number
  age: number
  life: number
  reach: number
}

class PsychicInstance {
  readonly resolution = 1
  readonly fps = 60
  private params!: MotionParams
  private surface: CanvasSurface | null = null
  private readonly random = createRandom(3907)
  private readonly thoughts: Thought[] = []
  private readonly ripples: Ripple[] = []
  private glowA: SpriteCanvas | null = null
  private glowB: SpriteCanvas | null = null
  private ringA = ''
  private ringB = ''
  private rippleTimer = 0

  constructor(config: CanvasProgramConfig, private readonly env: CanvasProgramEnv) {
    this.update(config)
  }

  update(config: CanvasProgramConfig) {
    this.params = readMotionParams(config, '#e45cff')
    const color = this.params.color
    const shiftA = adjustRgb(color, -38, 0, 0.05)
    const shiftB = adjustRgb(color, 42, 0, 0.08)
    this.glowA = glowSprite(shiftA, adjustRgb(shiftA, 0, -0.2, 0.3), 64)
    this.glowB = glowSprite(shiftB, adjustRgb(shiftB, 0, -0.2, 0.3), 64)
    this.ringA = rgbCss(shiftA, 1)
    this.ringB = rgbCss(shiftB, 1)
  }

  resize(surface: CanvasSurface) {
    const first = !this.surface
    this.surface = surface
    if (first) syncPopulation(this.thoughts, this.target(), () => this.spawn(true))
  }

  private target() {
    return this.surface ? populationTarget(80, this.params.intensity, this.surface, this.env.quality()) : 0
  }

  private spawn(initial: boolean): Thought {
    const surface = this.surface!
    return {
      fade: initial ? 1 : 0,
      dying: false,
      x: this.random() * surface.width,
      y: this.random() * surface.height,
      z: this.random() ** 1.2,
      size: randomBetween(this.random, 0.8, 2.6),
      seed: this.random() * 100,
    }
  }

  frame(ctx: CanvasRenderingContext2D, dt: number, time: number) {
    const surface = this.surface
    if (!surface) return
    const params = this.params
    const unit = surface.unit
    const step = dt * params.speed
    const t = time * params.speed
    if (dt > 0) syncPopulation(this.thoughts, this.target(), () => this.spawn(false))
    stepFades(this.thoughts, dt, 2, 2)
    const amplitude = 18 + params.spread * 30
    const drift = params.windStrength * 30
    const driftX = Math.cos(params.windDirection * Math.PI / 180) * drift
    const driftY = Math.sin(params.windDirection * Math.PI / 180) * drift
    for (const thought of this.thoughts) {
      const xr = thought.x / unit
      const yr = thought.y / unit
      // Two interfering travelling waves give slow, coherent but non-repeating flow.
      const vx = Math.sin(yr * 0.008 + t * 0.35) * amplitude + Math.sin((xr + yr) * 0.005 - t * 0.21) * amplitude * 0.6 + driftX
      const vy = Math.cos(xr * 0.007 - t * 0.28) * amplitude * 0.7 + Math.cos((xr - yr) * 0.006 + t * 0.17) * amplitude * 0.4 + driftY
      const perspective = 0.4 + 0.8 * thought.z
      thought.x += vx * perspective * unit * step
      thought.y += vy * perspective * unit * step
      const margin = 20 * unit
      if (thought.x < -margin) thought.x += surface.width + margin * 2
      else if (thought.x > surface.width + margin) thought.x -= surface.width + margin * 2
      if (thought.y < -margin) thought.y += surface.height + margin * 2
      else if (thought.y > surface.height + margin) thought.y -= surface.height + margin * 2
    }
    this.rippleTimer -= step
    if (this.rippleTimer <= 0 && dt > 0) {
      this.rippleTimer = randomBetween(this.random, 3.5, 8) / (0.5 + params.intensity)
      this.ripples.push({
        x: randomBetween(this.random, 0.15, 0.85) * surface.width,
        y: randomBetween(this.random, 0.15, 0.85) * surface.height,
        age: 0,
        life: randomBetween(this.random, 6, 10),
        reach: randomBetween(this.random, 260, 460),
      })
    }
    for (let index = this.ripples.length - 1; index >= 0; index -= 1) {
      this.ripples[index].age += step
      if (this.ripples[index].age > this.ripples[index].life) this.ripples.splice(index, 1)
    }

    ctx.clearRect(0, 0, surface.width, surface.height)
    ctx.globalCompositeOperation = 'lighter'
    const intensity = 0.4 + params.intensity * 0.7
    // Registration error between the two hue copies breathes slowly.
    const split = (2 + 5 * (0.5 + 0.5 * Math.sin(t * 0.4))) * unit
    const splitAngle = t * 0.13
    const ox = Math.cos(splitAngle) * split
    const oy = Math.sin(splitAngle) * split
    for (const ripple of this.ripples) {
      const progress = ripple.age / ripple.life
      const radius = ripple.reach * unit * (0.15 + progress * 0.85)
      const alpha = 0.1 * smoothstep(0, 0.15, progress) * (1 - progress) * intensity
      ctx.lineWidth = 1.2 * unit
      for (const [color, sign] of [[this.ringA, -1], [this.ringB, 1]] as const) {
        ctx.strokeStyle = color
        for (let ring = 0; ring < 3; ring += 1) {
          ctx.globalAlpha = alpha * (1 - ring * 0.3)
          ctx.beginPath()
          ctx.arc(ripple.x + ox * sign, ripple.y + oy * sign, radius * (1 - ring * 0.14), 0, TAU)
          ctx.stroke()
        }
      }
    }
    ctx.globalAlpha = 1
    if (!this.glowA || !this.glowB) return
    for (const thought of this.thoughts) {
      const presence = smoothstep(-0.15, 0.55, sharedNoise.noise1(t * 0.22 + thought.seed))
      const alpha = presence * thought.fade * (0.35 + thought.z * 0.5) * intensity
      if (alpha <= 0.01) continue
      const size = thought.size * (11 + thought.z * 16) * unit * params.size
      drawSprite(ctx, this.glowA, thought.x - ox, thought.y - oy, size, size, 0, alpha)
      drawSprite(ctx, this.glowB, thought.x + ox, thought.y + oy, size, size, 0, alpha)
    }
    resetContext(ctx)
  }
}

export const psychicProgram: CanvasProgram = {
  create: (config, env) => new PsychicInstance(config, env),
}
