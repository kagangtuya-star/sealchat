import { TAU, clamp, mixRgb, numberConfig, parseHexColor, rgbCss, smoothstep, stringConfig, type Rgb } from '../canvas-math'
import { drawSprite, resetContext } from '../canvas-population'
import { createPatternMatrix, glowSprite, noiseTexture, setPatternTransform, softDotSprite, tintSprite } from '../canvas-sprites'
import type { CanvasProgram, CanvasProgramConfig, CanvasProgramEnv, CanvasSurface } from '../canvas-types'

/**
 * Periodic special effects driven by one cycle (`frequency` cycles per second):
 *
 * - blackout: darkness creeps in from the edges with smoky, uneven fronts, swallows the
 *   frame completely (real occlusion at `strength`), holds, then recedes.
 * - heartbeat (pulse-red): a lub-dub envelope that presses a red vignette inward.
 * - surge (pulse-magic): energy gathers at the centre (charge), bursts (release), a ring
 *   travels outward (spread) and leaves a fading haze (dissipate).
 */

type Variant = 'blackout' | 'heartbeat' | 'surge'

const BLACK: Rgb = { r: 0, g: 0, b: 0 }
const WHITE: Rgb = { r: 255, g: 255, b: 255 }
const MOTES = 16

const beat = (t: number, attack: number, decay: number) => {
  if (t < 0) return 0
  if (t < attack) {
    const x = t / attack
    return x * x * (3 - 2 * x)
  }
  return Math.exp(-(t - attack) / decay)
}

class PulseInstance {
  readonly resolution: number
  readonly fps: number
  private variant: Variant
  private color: Rgb = BLACK
  private strength = 0.6
  private frequency = 0.3
  private surface: CanvasSurface | null = null
  /** Cycle phase in [0, 1); advanced by dt * frequency so frequency edits never jump. */
  private phase = 0
  private cycle = 0
  private clock = 0
  private readonly matrix = createPatternMatrix()
  private pattern: CanvasPattern | null = null

  constructor(config: CanvasProgramConfig, private readonly env: CanvasProgramEnv) {
    const variant = stringConfig(config, 'variant', 'heartbeat')
    this.variant = variant === 'blackout' || variant === 'surge' ? variant : 'heartbeat'
    this.resolution = this.variant === 'surge' ? 0.5 : 0.3
    this.fps = env.reducedMotion ? 0 : this.variant === 'surge' ? 60 : 30
    this.update(config)
  }

  update(config: CanvasProgramConfig) {
    const defaults = {
      blackout: { color: '#000000', strength: 0.92, frequency: 0.12, maxFrequency: 1 },
      heartbeat: { color: '#d21f32', strength: 0.65, frequency: 0.35, maxFrequency: 2 },
      surge: { color: '#7655ff', strength: 0.58, frequency: 0.45, maxFrequency: 2 },
    }[this.variant]
    this.color = this.variant === 'blackout' ? BLACK : parseHexColor(config.color, defaults.color)
    this.strength = numberConfig(config, 'strength', defaults.strength, 0.05, 1)
    this.frequency = numberConfig(config, 'frequency', defaults.frequency, 0.03, defaults.maxFrequency)
  }

  resize(surface: CanvasSurface) {
    this.surface = surface
    this.pattern = null
  }

  frame(ctx: CanvasRenderingContext2D, dt: number, _time: number) {
    const surface = this.surface
    if (!surface) return
    this.clock += dt
    this.phase += dt * this.frequency
    if (this.phase >= 1) {
      this.cycle += Math.floor(this.phase)
      this.phase %= 1
    }
    const { width, height } = surface
    ctx.clearRect(0, 0, width, height)
    if (this.variant === 'blackout') this.drawBlackout(ctx, surface)
    else if (this.variant === 'heartbeat') this.drawHeartbeat(ctx, width, height)
    else this.drawSurge(ctx, surface)
    resetContext(ctx)
  }

  private drawBlackout(ctx: CanvasRenderingContext2D, surface: CanvasSurface) {
    const { width, height } = surface
    const strength = this.strength
    if (this.fps === 0) {
      // Reduced motion keeps the original static semantics: the darkness at full strength.
      ctx.fillStyle = `rgba(0,0,0,${strength.toFixed(3)})`
      ctx.fillRect(0, 0, width, height)
      return
    }
    const p = this.phase
    // Creep in (slow, accelerating), hold, then recede faster than it came.
    const cover = smoothstep(0.04, 0.5, p) * (1 - smoothstep(0.66, 0.96, p))
    const base = strength * 0.12
    ctx.fillStyle = '#000'
    ctx.globalAlpha = base
    ctx.fillRect(0, 0, width, height)
    if (cover <= 0.001) return
    const cx = width / 2
    const cy = height * 0.5
    const diagonal = Math.hypot(width, height) / 2
    // The lit hole shrinks as darkness closes in; at full cover it is gone.
    const outer = diagonal * (1.15 - cover * 1.05)
    const inner = Math.max(0, outer * (0.2 + (1 - cover) * 0.35))
    const peak = strength - base
    const gradient = ctx.createRadialGradient(cx, cy, inner, cx, cy, Math.max(inner + 1, outer))
    gradient.addColorStop(0, 'rgba(0,0,0,0)')
    gradient.addColorStop(1, `rgba(0,0,0,${clamp(peak * Math.min(1, cover * 1.6), 0, 1).toFixed(3)})`)
    ctx.globalAlpha = 1
    ctx.fillStyle = gradient
    ctx.fillRect(0, 0, width, height)
    // Uniform deepening so the peak is a true, even blackout rather than a vignette.
    ctx.globalAlpha = clamp(peak * smoothstep(0.55, 1, cover), 0, 1)
    ctx.fillRect(0, 0, width, height)
    // Smoky tendrils at the advancing front.
    const tendrils = Math.sin(Math.PI * cover)
    if (tendrils > 0.02) {
      const tile = tintSprite(noiseTexture({ seed: 313, period: 3, octaves: 4, low: 0.42, high: 0.9 }), BLACK, 'blackout:smoke')
      if (!this.pattern) this.pattern = ctx.createPattern(tile, 'repeat')
      if (this.pattern) {
        setPatternTransform(this.pattern, this.matrix, tile.width, tile.height, height / 256 * 1.2, 0, this.clock * 6, this.clock * 2.5)
        ctx.globalAlpha = clamp(peak * tendrils * 0.6, 0, 1)
        ctx.fillStyle = this.pattern
        ctx.fillRect(0, 0, width, height)
      }
    }
  }

  private heartbeatLevel() {
    if (this.fps === 0) return 0.45
    const period = 1 / this.frequency
    const scale = Math.min(1, period / 1.1)
    const t = this.phase * period
    const lub = beat(t, 0.07 * scale, 0.17 * scale)
    const dub = beat(t - 0.3 * scale, 0.06 * scale, 0.2 * scale) * 0.68
    const level = Math.min(1, lub + dub)
    return this.env.systemReducedMotion ? 0.3 + level * 0.35 : level
  }

  private drawHeartbeat(ctx: CanvasRenderingContext2D, width: number, height: number) {
    const level = this.heartbeatLevel()
    const strength = this.strength
    const deep = mixRgb(this.color, BLACK, 0.35)
    const cx = width / 2
    const cy = height * 0.5
    const radius = Math.hypot(width, height) / 2
    // Edges throb inward with every contraction; the centre only warms slightly.
    const inner = radius * (0.62 - level * 0.22)
    const gradient = ctx.createRadialGradient(cx, cy, inner * 0.35, cx, cy, radius)
    gradient.addColorStop(0, rgbCss(this.color, strength * (0.08 + level * 0.14)))
    gradient.addColorStop(inner / radius, rgbCss(this.color, strength * (0.18 + level * 0.32)))
    gradient.addColorStop(1, rgbCss(deep, strength * (0.55 + level * 0.45)))
    ctx.fillStyle = gradient
    ctx.fillRect(0, 0, width, height)
  }

  private drawSurge(ctx: CanvasRenderingContext2D, surface: CanvasSurface) {
    const { width, height, unit } = surface
    const strength = this.strength * (this.env.systemReducedMotion ? 0.6 : 1)
    const color = this.color
    const hot = mixRgb(color, WHITE, 0.55)
    const cx = width / 2
    const cy = height * 0.52
    const reach = Math.hypot(width, height) * 0.62
    const p = this.fps === 0 ? 0.5 : this.phase
    const release = 0.42
    const glow = tintSprite(softDotSprite(0, 128), color, 'surge:glow')
    ctx.globalCompositeOperation = 'lighter'
    if (p < release) {
      // Charge: an accelerating gather toward the centre.
      const charge = (p / release) ** 2
      const coreSize = (60 + charge * 140) * unit
      drawSprite(ctx, glow, cx, cy, coreSize * 2.4, coreSize * 2.4, 0, strength * charge * 0.45)
      const mote = glowSprite(color, hot, 64)
      for (let index = 0; index < MOTES; index += 1) {
        // Deterministic per cycle: no allocation, a different pattern every pulse.
        const seed = Math.sin((this.cycle * 31 + index) * 12.9898) * 43758.5453
        const jitter = seed - Math.floor(seed)
        const startRadius = reach * (0.45 + jitter * 0.4)
        const local = clamp((p / release - jitter * 0.3) / 0.7, 0, 1)
        if (local <= 0) continue
        const eased = local * local
        const r = startRadius * (1 - eased)
        const angle = (index / MOTES) * TAU + jitter * 2 + eased * 1.6
        const size = (10 + jitter * 12) * unit * (0.6 + eased * 0.6)
        drawSprite(ctx, mote, cx + Math.cos(angle) * r, cy + Math.sin(angle) * r * 0.8, size * 3, size * 3, 0, strength * Math.sin(Math.PI * local) * 0.9)
      }
    } else {
      const q = (p - release) / (1 - release)
      // Release: a short bright core flash.
      const burst = Math.exp(-q * 9)
      const coreSize = 260 * unit * (1 + q * 0.8)
      drawSprite(ctx, glow, cx, cy, coreSize * 2, coreSize * 2, 0, strength * burst * 0.75)
      ctx.setTransform(1, 0, 0, 1, 0, 0)
      // Spread: two rings, the second lagging, easing out as they lose energy.
      for (let ring = 0; ring < 2; ring += 1) {
        const rq = clamp((q - ring * 0.1) / (1 - ring * 0.1), 0, 1)
        if (rq <= 0 || rq >= 1) continue
        const travel = 1 - (1 - rq) ** 3
        const radius = travel * reach
        const thickness = (18 + rq * 90) * unit * (ring ? 0.7 : 1)
        const alpha = strength * (1 - rq) ** 1.6 * (ring ? 0.45 : 0.85)
        const innerRadius = Math.max(0, radius - thickness)
        const outerRadius = radius + thickness * 0.35
        const gradient = ctx.createRadialGradient(cx, cy, innerRadius, cx, cy, outerRadius)
        const crest = clamp(thickness / Math.max(1, outerRadius - innerRadius), 0, 1)
        gradient.addColorStop(0, rgbCss(color, 0))
        gradient.addColorStop(crest * 0.75, rgbCss(color, alpha * 0.5))
        gradient.addColorStop(crest, rgbCss(hot, alpha))
        gradient.addColorStop(1, rgbCss(color, 0))
        ctx.globalAlpha = 1
        ctx.fillStyle = gradient
        ctx.fillRect(cx - outerRadius, cy - outerRadius, outerRadius * 2, outerRadius * 2)
      }
      // Dissipate: residual haze that lingers after the wave passes.
      const haze = Math.sin(Math.PI * Math.min(1, q * 1.4)) * (1 - q)
      drawSprite(ctx, glow, cx, cy, reach * 2.2, reach * 1.6, 0, strength * haze * 0.22)
    }
  }
}

export const pulseProgram: CanvasProgram = {
  create: (config, env) => new PulseInstance(config, env),
}
