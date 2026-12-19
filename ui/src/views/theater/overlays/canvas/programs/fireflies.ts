import { clamp, createRandom, mixRgb, randomBetween, smoothstep } from '../canvas-math'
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
 * Fireflies as small autonomous agents: they cruise, hover in place, turn with
 * smooth noise-driven steering and avoid the frame edges. Each one runs its own
 * bioluminescent rhythm (dark pause, quick rise, short hold, slower decay, sometimes
 * a double pulse) instead of a shared sine wave.
 */

type BlinkStage = 0 | 1 | 2 | 3

interface Firefly extends PopulationMember {
  x: number
  y: number
  z: number
  heading: number
  speed: number
  cruise: number
  modeTimer: number
  hovering: boolean
  stage: BlinkStage
  stageTimer: number
  glow: number
  pulsesLeft: number
  seed: number
}

class FirefliesInstance {
  readonly resolution = 1
  readonly fps = 60
  private params!: MotionParams
  private surface: CanvasSurface | null = null
  private readonly flies: Firefly[] = []
  private readonly random = createRandom(3301)
  private glow: SpriteCanvas | null = null
  private haze: SpriteCanvas | null = null

  constructor(config: CanvasProgramConfig, private readonly env: CanvasProgramEnv) {
    this.update(config)
  }

  update(config: CanvasProgramConfig) {
    this.params = readMotionParams(config, '#dfff70')
    const color = this.params.color
    this.glow = glowSprite(color, mixRgb(color, { r: 255, g: 255, b: 235 }, 0.7), 96)
    this.haze = glowSprite(mixRgb(color, { r: 120, g: 160, b: 60 }, 0.25), color, 64)
  }

  resize(surface: CanvasSurface) {
    const first = !this.surface
    this.surface = surface
    if (first) syncPopulation(this.flies, this.target(), () => this.spawn(true))
  }

  private target() {
    return this.surface ? populationTarget(56, this.params.intensity, this.surface, this.env.quality()) : 0
  }

  private spawn(initial: boolean): Firefly {
    const surface = this.surface!
    const fly: Firefly = {
      fade: initial ? 1 : 0,
      dying: false,
      x: this.random() * surface.width,
      y: randomBetween(this.random, 0.25, 0.95) * surface.height,
      z: this.random() ** 1.3,
      heading: this.random() * Math.PI * 2,
      speed: 0,
      cruise: randomBetween(this.random, 18, 46),
      modeTimer: randomBetween(this.random, 0.5, 4),
      hovering: this.random() < 0.3,
      stage: 0,
      stageTimer: randomBetween(this.random, 0.2, 4),
      glow: 0,
      pulsesLeft: 0,
      seed: this.random() * 1000,
    }
    return fly
  }

  private stepBlink(fly: Firefly, dt: number) {
    fly.stageTimer -= dt
    if (fly.stage === 0) {
      fly.glow = Math.max(0, fly.glow - dt * 1.5)
      if (fly.stageTimer <= 0) {
        fly.stage = 1
        fly.stageTimer = randomBetween(this.random, 0.18, 0.35)
        if (fly.pulsesLeft <= 0) fly.pulsesLeft = this.random() < 0.25 ? 2 : 1
      }
    } else if (fly.stage === 1) {
      fly.glow = Math.min(1, fly.glow + dt / 0.22)
      if (fly.stageTimer <= 0) {
        fly.stage = 2
        fly.stageTimer = randomBetween(this.random, 0.25, 0.9)
      }
    } else if (fly.stage === 2) {
      fly.glow = 0.92 + 0.08 * Math.sin(fly.stageTimer * 30)
      if (fly.stageTimer <= 0) {
        fly.stage = 3
        fly.stageTimer = randomBetween(this.random, 0.45, 0.9)
      }
    } else {
      fly.glow = Math.max(0, fly.glow - dt / 0.7)
      if (fly.stageTimer <= 0) {
        fly.pulsesLeft -= 1
        fly.stage = 0
        fly.stageTimer = fly.pulsesLeft > 0 ? randomBetween(this.random, 0.15, 0.35) : randomBetween(this.random, 0.6, 2.8)
      }
    }
  }

  frame(ctx: CanvasRenderingContext2D, dt: number, time: number) {
    const surface = this.surface
    if (!surface) return
    const params = this.params
    const unit = surface.unit
    const speed = params.speed
    const step = dt * speed
    if (dt > 0) syncPopulation(this.flies, this.target(), () => this.spawn(false))
    stepFades(this.flies, dt, 2.5, 2)
    const wander = 0.6 + params.spread * 1.6
    for (const fly of this.flies) {
      this.stepBlink(fly, step)
      fly.modeTimer -= step
      if (fly.modeTimer <= 0) {
        fly.hovering = !fly.hovering && this.random() < 0.45
        fly.modeTimer = fly.hovering ? randomBetween(this.random, 0.6, 2.2) : randomBetween(this.random, 1.5, 6)
        if (!fly.hovering) fly.cruise = randomBetween(this.random, 16, 48)
      }
      const targetSpeed = fly.hovering ? 3 : fly.cruise
      fly.speed += (targetSpeed - fly.speed) * clamp(step * 1.6, 0, 1)
      // Smooth steering plus soft avoidance of frame edges and the upper sky.
      let turn = sharedNoise.noise1(time * 0.35 * speed + fly.seed) * wander
      const nx = fly.x / surface.width
      const ny = fly.y / surface.height
      const desiredX = nx < 0.06 ? 1 : nx > 0.94 ? -1 : 0
      const desiredY = ny < 0.2 ? 1 : ny > 0.97 ? -1 : 0
      if (desiredX || desiredY) {
        const desired = Math.atan2(desiredY, desiredX)
        const delta = Math.atan2(Math.sin(desired - fly.heading), Math.cos(desired - fly.heading))
        turn += delta * 1.8
      }
      fly.heading += turn * step
      const perspective = 0.4 + 0.8 * fly.z
      const bob = Math.sin(time * 1.7 * speed + fly.seed) * 6
      fly.x += Math.cos(fly.heading) * fly.speed * perspective * unit * step
      fly.y += (Math.sin(fly.heading) * fly.speed + bob) * perspective * unit * step
      fly.x = clamp(fly.x, -20 * unit, surface.width + 20 * unit)
      fly.y = clamp(fly.y, 0, surface.height + 10 * unit)
    }

    ctx.clearRect(0, 0, surface.width, surface.height)
    if (!this.glow || !this.haze) return
    ctx.globalCompositeOperation = 'lighter'
    const sizeScale = params.size
    for (const fly of this.flies) {
      const residual = 0.08
      const brightness = (residual + fly.glow * (1 - residual)) * fly.fade
      if (brightness <= 0.01) continue
      const depth = 0.45 + fly.z * 0.9
      const halo = 66 * depth * unit * sizeScale * (0.7 + fly.glow * 0.5)
      drawSprite(ctx, this.haze, fly.x, fly.y, halo * 2.2, halo * 2.2, 0, brightness * 0.22 * smoothstep(0, 0.6, fly.glow))
      drawSprite(ctx, this.glow, fly.x, fly.y, halo, halo, 0, brightness * (0.55 + fly.z * 0.45))
    }
    resetContext(ctx)
  }
}

export const firefliesProgram: CanvasProgram = {
  create: (config, env) => new FirefliesInstance(config, env),
}
