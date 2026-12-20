import { TAU, clamp, createRandom, mixRgb, randomBetween, rgbCss, scaleRgb } from '../canvas-math'
import { sharedNoise } from '../canvas-noise'
import {
  populationTarget,
  readMotionParams,
  resetContext,
  stepFades,
  syncPopulation,
  type MotionParams,
  type PopulationMember,
} from '../canvas-population'
import type { CanvasProgram, CanvasProgramConfig, CanvasProgramEnv, CanvasSurface } from '../canvas-types'

/**
 * Void: space being pulled inward. Matter spirals into a drifting singularity on
 * tightening orbits (angular speed rises as radius shrinks), stretches along its path
 * and heats up just before it is swallowed. A dark core with a thin accretion rim
 * sits at the centre. Anomalies: some fragments stall, slip backwards or blink out
 * and reappear a little further along their path.
 */

interface Fragment extends PopulationMember {
  angle: number
  radius: number
  startRadius: number
  spin: number
  pull: number
  size: number
  glitch: number
  seed: number
}

const BANDS = 4

class VoidInstance {
  readonly resolution = 1
  readonly fps = 60
  private params!: MotionParams
  private surface: CanvasSurface | null = null
  private readonly random = createRandom(6007)
  private readonly fragments: Fragment[] = []
  private bandColors: string[] = []
  private core = { r: 10, g: 4, b: 18 }
  private rim = ''
  private cx = 0
  private cy = 0

  constructor(config: CanvasProgramConfig, private readonly env: CanvasProgramEnv) {
    this.update(config)
  }

  update(config: CanvasProgramConfig) {
    this.params = readMotionParams(config, '#4b2678')
    const color = this.params.color
    const hot = mixRgb(color, { r: 236, g: 214, b: 255 }, 0.75)
    this.bandColors = []
    for (let band = 0; band < BANDS; band += 1) {
      const heat = band / (BANDS - 1)
      this.bandColors.push(rgbCss(mixRgb(mixRgb(color, { r: 120, g: 90, b: 170 }, 0.35), hot, heat), 0.45 + heat * 0.45))
    }
    this.core = scaleRgb(color, 0.12)
    this.rim = rgbCss(hot, 1)
  }

  resize(surface: CanvasSurface) {
    const first = !this.surface
    this.surface = surface
    if (first) syncPopulation(this.fragments, this.target(), () => this.spawn(true))
  }

  private target() {
    return this.surface ? populationTarget(170, this.params.intensity, this.surface, this.env.quality()) : 0
  }

  private outerRadius() {
    const surface = this.surface!
    return Math.hypot(surface.width, surface.height) * (0.32 + this.params.spread * 0.3)
  }

  private reset(fragment: Fragment, initial: boolean) {
    const outer = this.outerRadius()
    fragment.startRadius = outer * randomBetween(this.random, 0.55, 1.05)
    fragment.radius = initial ? fragment.startRadius * this.random() ** 0.6 : fragment.startRadius
    fragment.angle = this.random() * TAU
    fragment.spin = randomBetween(this.random, 0.7, 1.3)
    fragment.pull = randomBetween(this.random, 0.7, 1.3)
    fragment.size = randomBetween(this.random, 0.6, 1.8)
    fragment.glitch = 0
  }

  private spawn(initial: boolean): Fragment {
    const fragment: Fragment = {
      fade: initial ? 1 : 0,
      dying: false,
      angle: 0,
      radius: 0,
      startRadius: 0,
      spin: 1,
      pull: 1,
      size: 1,
      glitch: 0,
      seed: this.random() * 100,
    }
    this.reset(fragment, initial)
    return fragment
  }

  frame(ctx: CanvasRenderingContext2D, dt: number, time: number) {
    const surface = this.surface
    if (!surface) return
    const params = this.params
    const unit = surface.unit
    const step = dt * params.speed
    const t = time * params.speed
    const radians = params.windDirection * Math.PI / 180
    const offset = params.windStrength * 0.25
    this.cx = surface.width * (0.5 + Math.cos(radians) * offset + sharedNoise.noise1(t * 0.03) * 0.06)
    this.cy = surface.height * (0.44 + Math.sin(radians) * offset * 0.6 + sharedNoise.noise1(t * 0.03 + 40) * 0.05)
    if (dt > 0) syncPopulation(this.fragments, this.target(), () => this.spawn(false))
    stepFades(this.fragments, dt, 1.2, 1)
    const coreRadius = 22 * unit
    for (const fragment of this.fragments) {
      const r = Math.max(fragment.radius, coreRadius)
      const normalized = r / this.outerRadius()
      // Keplerian-ish: tighter orbits spin faster, infall accelerates near the core.
      const angular = fragment.spin * 0.22 / Math.max(0.05, normalized) ** 0.9
      const infall = fragment.pull * (14 + 90 / Math.max(0.08, normalized) ** 0.7) * unit
      if (fragment.glitch > 0) fragment.glitch -= step
      else if (this.random() < step * 0.06) {
        fragment.glitch = randomBetween(this.random, 0.15, 0.5)
        if (this.random() < 0.5) fragment.angle -= randomBetween(this.random, 0.1, 0.35)
        else fragment.radius *= randomBetween(this.random, 1.02, 1.12)
      }
      const stalled = fragment.glitch > 0 ? 0.08 : 1
      fragment.angle += angular * step * stalled
      fragment.radius -= infall * step * stalled
      if (fragment.radius <= coreRadius * 0.9) this.reset(fragment, false)
    }

    ctx.clearRect(0, 0, surface.width, surface.height)
    this.drawCore(ctx, coreRadius, t)
    ctx.globalCompositeOperation = 'lighter'
    ctx.lineCap = 'round'
    const outer = this.outerRadius()
    for (let band = 0; band < BANDS; band += 1) {
      ctx.strokeStyle = this.bandColors[band]
      ctx.lineWidth = (0.8 + band * 0.4) * unit * params.size
      ctx.beginPath()
      for (const fragment of this.fragments) {
        const normalized = fragment.radius / outer
        const heat = clamp(1 - normalized * 1.6, 0, 0.999)
        if (Math.floor(heat * BANDS) !== band) continue
        if (fragment.glitch > 0 && Math.sin(fragment.seed + t * 40) > 0) continue
        const x = this.cx + Math.cos(fragment.angle) * fragment.radius
        const y = this.cy + Math.sin(fragment.angle) * fragment.radius * 0.82
        // Streak back along the spiral: longer when moving fast near the core.
        const arc = (0.03 + heat * 0.22) * fragment.spin
        const tailAngle = fragment.angle - arc
        const tailRadius = fragment.radius + (6 + heat * 26) * unit
        const alphaEdge = clamp((outer * 1.05 - fragment.radius) / (outer * 0.25), 0, 1) * fragment.fade
        if (alphaEdge < 0.35) continue
        ctx.moveTo(this.cx + Math.cos(tailAngle) * tailRadius, this.cy + Math.sin(tailAngle) * tailRadius * 0.82)
        ctx.lineTo(x, y)
      }
      ctx.stroke()
    }
    resetContext(ctx)
  }

  private drawCore(ctx: CanvasRenderingContext2D, radius: number, time: number) {
    const intensity = 0.5 + this.params.intensity * 0.5
    const halo = ctx.createRadialGradient(this.cx, this.cy, radius * 0.5, this.cx, this.cy, radius * 5)
    halo.addColorStop(0, rgbCss(this.core, 0.85 * intensity))
    halo.addColorStop(0.25, rgbCss(this.core, 0.4 * intensity))
    halo.addColorStop(1, rgbCss(this.core, 0))
    ctx.fillStyle = halo
    ctx.fillRect(this.cx - radius * 5, this.cy - radius * 5, radius * 10, radius * 10)
    ctx.globalCompositeOperation = 'lighter'
    ctx.strokeStyle = this.rim
    ctx.lineWidth = radius * 0.08
    const shimmer = 0.5 + 0.5 * sharedNoise.noise1(time * 1.7)
    ctx.globalAlpha = (0.25 + shimmer * 0.25) * intensity
    ctx.beginPath()
    ctx.ellipse(this.cx, this.cy, radius * 1.05, radius * 0.86, 0, 0, TAU)
    ctx.stroke()
    ctx.globalAlpha = 1
    ctx.globalCompositeOperation = 'source-over'
  }
}

export const voidProgram: CanvasProgram = {
  create: (config, env) => new VoidInstance(config, env),
}
