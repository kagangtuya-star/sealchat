import { TAU, createRandom, mixRgb, randomBetween, rgbCss } from '../canvas-math'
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
 * Arcane: geometric order. Several precessing, tilted orbital systems carry motes
 * along exact ellipses; each mote draws a fine luminous arc behind it. The orbits
 * themselves are faintly inscribed with dashed rings and rotating tick marks, like
 * the construction lines of a spell diagram. Motion is precise, never jittery.
 */

interface OrbitSystem {
  cx: number
  cy: number
  radius: number
  tilt: number
  precession: number
  rings: number
  seed: number
}

interface Rider extends PopulationMember {
  system: number
  ring: number
  angle: number
  angularSpeed: number
  trail: number
  size: number
}

const TRAIL_STEPS = 10

class ArcaneInstance {
  readonly resolution = 1
  readonly fps = 60
  private params!: MotionParams
  private surface: CanvasSurface | null = null
  private readonly random = createRandom(4049)
  private readonly systems: OrbitSystem[] = []
  private readonly riders: Rider[] = []
  private glow: SpriteCanvas | null = null
  private lineColor = ''
  private trailColor = ''
  private headColor = ''

  constructor(config: CanvasProgramConfig, private readonly env: CanvasProgramEnv) {
    this.update(config)
    const layout = [[0.24, 0.32, 0.95], [0.74, 0.58, 1.2], [0.52, 0.16, 0.7]]
    layout.forEach(([x, y, radius], index) => {
      this.systems.push({
        cx: x,
        cy: y,
        radius,
        tilt: randomBetween(this.random, 0.32, 0.62),
        precession: randomBetween(this.random, -1, 1) * TAU,
        rings: 2 + (index % 2),
        seed: index * 17.3,
      })
    })
  }

  update(config: CanvasProgramConfig) {
    this.params = readMotionParams(config, '#725cff')
    const color = this.params.color
    const light = mixRgb(color, { r: 235, g: 240, b: 255 }, 0.6)
    this.glow = glowSprite(color, light, 64)
    this.lineColor = rgbCss(color, 1)
    this.trailColor = rgbCss(mixRgb(color, light, 0.4), 1)
    this.headColor = rgbCss(light, 1)
  }

  resize(surface: CanvasSurface) {
    const first = !this.surface
    this.surface = surface
    if (first) syncPopulation(this.riders, this.target(), () => this.spawn(true))
  }

  private target() {
    return this.surface ? populationTarget(54, this.params.intensity, this.surface, this.env.quality()) : 0
  }

  private spawn(initial: boolean): Rider {
    const system = Math.floor(this.random() * this.systems.length)
    const direction = system % 2 ? -1 : 1
    return {
      fade: initial ? 1 : 0,
      dying: false,
      system,
      ring: Math.floor(this.random() * this.systems[system].rings),
      angle: this.random() * TAU,
      angularSpeed: randomBetween(this.random, 0.22, 0.55) * direction,
      trail: randomBetween(this.random, 0.35, 0.9),
      size: randomBetween(this.random, 0.7, 1.5),
    }
  }

  /** Position on a tilted, precessing ellipse in canvas pixels. */
  private orbitPoint(system: OrbitSystem, ring: number, angle: number, time: number, surface: CanvasSurface, out: { x: number, y: number }) {
    const scale = surface.unit
    const spread = 0.65 + this.params.spread * 0.7
    const radius = system.radius * 150 * (1 + ring * 0.42) * scale * spread
    const minor = radius * (0.38 + ring * 0.08)
    const rotation = system.precession + time * 0.035 * (ring % 2 ? -1 : 1)
    const ex = Math.cos(angle) * radius
    const ey = Math.sin(angle) * minor
    const cos = Math.cos(rotation)
    const sin = Math.sin(rotation)
    const drift = this.params.windStrength * 0.08
    const dx = Math.cos(this.params.windDirection * Math.PI / 180) * drift
    const dy = Math.sin(this.params.windDirection * Math.PI / 180) * drift
    const cx = (system.cx + dx + sharedNoise.noise1(time * 0.02 + system.seed) * 0.04) * surface.width
    const cy = (system.cy + dy + sharedNoise.noise1(time * 0.02 + system.seed + 50) * 0.04) * surface.height
    out.x = cx + ex * cos - ey * sin
    out.y = cy + ex * sin + ey * cos
  }

  frame(ctx: CanvasRenderingContext2D, dt: number, time: number) {
    const surface = this.surface
    if (!surface) return
    const params = this.params
    const unit = surface.unit
    const t = time * params.speed
    if (dt > 0) syncPopulation(this.riders, this.target(), () => this.spawn(false))
    stepFades(this.riders, dt, 1.5, 1.2)
    for (const rider of this.riders) rider.angle += rider.angularSpeed * dt * params.speed

    ctx.clearRect(0, 0, surface.width, surface.height)
    ctx.globalCompositeOperation = 'lighter'
    const point = { x: 0, y: 0 }
    const intensity = 0.35 + params.intensity * 0.65

    // Construction lines: dashed rings and slowly rotating tick marks.
    ctx.strokeStyle = this.lineColor
    ctx.lineWidth = 0.8 * unit
    for (const system of this.systems) {
      for (let ring = 0; ring < system.rings; ring += 1) {
        ctx.globalAlpha = (0.05 + ring * 0.015) * intensity
        ctx.setLineDash(ring % 2 ? [2 * unit, 9 * unit] : [])
        ctx.beginPath()
        for (let step = 0; step <= 96; step += 1) {
          this.orbitPoint(system, ring, (step / 96) * TAU, t, surface, point)
          if (step) ctx.lineTo(point.x, point.y)
          else ctx.moveTo(point.x, point.y)
        }
        ctx.stroke()
      }
      ctx.setLineDash([])
      const ticks = 24
      ctx.globalAlpha = 0.14 * intensity
      ctx.beginPath()
      const outer = system.rings - 1
      for (let tick = 0; tick < ticks; tick += 1) {
        const angle = (tick / ticks) * TAU + t * 0.06
        this.orbitPoint(system, outer, angle, t, surface, point)
        const x0 = point.x
        const y0 = point.y
        this.orbitPoint(system, outer + 0.08, angle, t, surface, point)
        ctx.moveTo(x0, y0)
        ctx.lineTo(point.x, point.y)
      }
      ctx.stroke()
    }

    // Light trails: each rider strokes the arc it just travelled.
    ctx.lineCap = 'round'
    for (const rider of this.riders) {
      const system = this.systems[rider.system]
      const span = rider.trail * Math.sign(rider.angularSpeed)
      for (let segment = 0; segment < 2; segment += 1) {
        const from = segment === 0 ? 1 : 0.35
        ctx.strokeStyle = segment === 0 ? this.trailColor : this.headColor
        ctx.lineWidth = (segment === 0 ? 0.9 : 1.4) * rider.size * unit
        ctx.globalAlpha = (segment === 0 ? 0.22 : 0.55) * rider.fade * intensity
        ctx.beginPath()
        for (let step = 0; step <= TRAIL_STEPS; step += 1) {
          const angle = rider.angle - span * from * (1 - step / TRAIL_STEPS)
          this.orbitPoint(system, rider.ring, angle, t, surface, point)
          if (step) ctx.lineTo(point.x, point.y)
          else ctx.moveTo(point.x, point.y)
        }
        ctx.stroke()
      }
      this.orbitPoint(system, rider.ring, rider.angle, t, surface, point)
      const pulse = 0.75 + 0.25 * Math.sin(t * 2.3 + rider.angle * 3)
      const size = 28 * rider.size * unit * params.size
      if (this.glow) drawSprite(ctx, this.glow, point.x, point.y, size, size, 0, rider.fade * pulse * intensity)
    }
    resetContext(ctx)
  }
}

export const arcaneProgram: CanvasProgram = {
  create: (config, env) => new ArcaneInstance(config, env),
}
