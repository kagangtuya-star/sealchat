import { clamp, createRandom, mixRgb, numberConfig, parseHexColor, randomBetween, rgbCss, stringConfig, type Rgb } from '../canvas-math'
import { drawSprite, resetContext } from '../canvas-population'
import { softDotSprite, tintSprite } from '../canvas-sprites'
import type { CanvasProgram, CanvasProgramConfig, CanvasProgramEnv, CanvasSurface } from '../canvas-types'

/**
 * Lightning and strong flash.
 *
 * A strike is a short list of light pulses (attack + exponential decay) summed into one
 * envelope: a dim pre-flash (stepped leader), the return stroke, 0-2 re-strikes along
 * the same channel and a slow afterglow. Light comes from a cloud position (soft
 * radial bloom) plus a weaker uniform fill, so the flash has a direction instead of a
 * flat white frame.
 *
 * Photosensitivity: each event has at most three distinct peaks inside ~0.5s, events are
 * at least 1.2s apart (so never more than three flashes per second), full-frame
 * luminance is capped below the configured strength, and the system
 * `prefers-reduced-motion` setting turns strikes into a single slow, dimmer swell.
 */

type Variant = 'lightning' | 'flash'

interface Pulse {
  start: number
  attack: number
  decay: number
  amp: number
}

const MAX_PULSES = 6
const MAX_BOLT_POINTS = 160

const pulseValue = (pulse: Pulse, t: number) => {
  const local = t - pulse.start
  if (local < 0 || pulse.amp <= 0) return 0
  if (local < pulse.attack) return pulse.amp * (local / pulse.attack)
  return pulse.amp * Math.exp(-(local - pulse.attack) / pulse.decay)
}

class FlashInstance {
  readonly resolution: number
  readonly fps: number
  private variant: Variant
  private color: Rgb = { r: 255, g: 255, b: 255 }
  private strength = 0.85
  private frequency = 0.2
  private surface: CanvasSurface | null = null
  private readonly random = createRandom(7331)
  private clock = 0
  private nextAt = 0
  private eventStart = -100
  private eventLength = 0
  private readonly pulses: Pulse[] = Array.from({ length: MAX_PULSES }, () => ({ start: 0, attack: 1, decay: 1, amp: 0 }))
  private pulseCount = 0
  private mainPulse = 0
  private centerX = 0.5
  private centerY = 0
  private cleared = true
  // Bolt polyline segments: [x0, y0, x1, y1, weight] in normalised stage units.
  private readonly bolt = new Float32Array(MAX_BOLT_POINTS * 5)
  private boltSegments = 0

  constructor(config: CanvasProgramConfig, private readonly env: CanvasProgramEnv) {
    this.variant = stringConfig(config, 'variant', 'lightning') === 'flash' ? 'flash' : 'lightning'
    this.resolution = this.variant === 'lightning' ? 0.5 : 0.25
    this.fps = env.reducedMotion ? 0 : 60
    this.update(config)
    this.nextAt = Math.min(2.2, 0.45 / this.frequency) * randomBetween(this.random, 0.6, 1.1)
  }

  update(config: CanvasProgramConfig) {
    const isFlash = this.variant === 'flash'
    this.color = parseHexColor(config.color, isFlash ? '#fffbea' : '#e8f4ff')
    this.strength = numberConfig(config, 'strength', isFlash ? 1 : 0.85, 0.05, 1)
    const previousFrequency = this.frequency
    this.frequency = numberConfig(config, 'frequency', isFlash ? 0.08 : 0.2, 0.03, 2)
    // A higher frequency should take effect soon, without restarting the current strike.
    if (this.frequency > previousFrequency * 1.2) this.nextAt = Math.min(this.nextAt, this.clock + this.interval())
  }

  resize(surface: CanvasSurface) {
    this.surface = surface
    this.cleared = false
  }

  private interval() {
    const mean = 1 / this.frequency
    const u = Math.max(1e-3, this.random())
    const sample = clamp(-Math.log(u) * mean, mean * 0.35, mean * 2.4)
    return Math.max(this.variant === 'lightning' ? 1.2 : 1, sample)
  }

  private addPulse(start: number, attack: number, decay: number, amp: number) {
    if (this.pulseCount >= MAX_PULSES) return
    const pulse = this.pulses[this.pulseCount]
    pulse.start = start
    pulse.attack = attack
    pulse.decay = decay
    pulse.amp = amp
    this.pulseCount += 1
  }

  private trigger() {
    const random = this.random
    const gentle = this.env.systemReducedMotion
    this.pulseCount = 0
    this.eventStart = this.clock
    if (this.variant === 'flash') {
      this.centerX = randomBetween(random, 0.35, 0.65)
      this.centerY = randomBetween(random, 0.3, 0.55)
      this.mainPulse = 0
      this.addPulse(0, gentle ? 0.22 : 0.045, gentle ? 0.6 : randomBetween(random, 0.32, 0.45), gentle ? 0.55 : 1)
      // Slow tail: the eye's afterimage / lingering glare.
      this.addPulse(0.02, 0.1, gentle ? 1.4 : 1.1, 0.16)
      this.eventLength = gentle ? 4 : 3.5
      this.boltSegments = 0
      return
    }
    this.centerX = randomBetween(random, 0.08, 0.92)
    this.centerY = randomBetween(random, -0.12, 0.22)
    if (gentle) {
      this.mainPulse = 0
      this.addPulse(0, 0.16, 0.45, 0.5)
      this.addPulse(0.1, 0.2, 1.1, 0.1)
      this.eventLength = 4
      this.boltSegments = 0
      return
    }
    // Stepped leader: a faint, short glimmer.
    this.addPulse(0, 0.025, 0.04, randomBetween(random, 0.1, 0.22))
    let start = randomBetween(random, 0.05, 0.12)
    this.mainPulse = this.pulseCount
    this.addPulse(start, 0.014, randomBetween(random, 0.07, 0.11), 1)
    let amp = 1
    const restrikes = random() < 0.25 ? 0 : random() < 0.6 ? 1 : 2
    for (let index = 0; index < restrikes; index += 1) {
      start += randomBetween(random, 0.09, 0.2)
      amp *= randomBetween(random, 0.45, 0.8)
      this.addPulse(start, 0.012, randomBetween(random, 0.05, 0.08), amp)
    }
    // Afterglow: lit clouds fading out.
    this.addPulse(start + 0.04, 0.08, randomBetween(random, 0.6, 1.1), randomBetween(random, 0.06, 0.12))
    this.eventLength = start + 4
    if (random() < 0.55) this.buildBolt()
    else this.boltSegments = 0
  }

  /** Branching channel confined to the upper sky so it never cuts through portraits. */
  private buildBolt() {
    const random = this.random
    let count = 0
    const push = (x0: number, y0: number, x1: number, y1: number, weight: number) => {
      if (count >= MAX_BOLT_POINTS) return
      const offset = count * 5
      this.bolt[offset] = x0
      this.bolt[offset + 1] = y0
      this.bolt[offset + 2] = x1
      this.bolt[offset + 3] = y1
      this.bolt[offset + 4] = weight
      count += 1
    }
    const walk = (x: number, y: number, heading: number, length: number, weight: number, depth: number) => {
      const steps = Math.max(4, Math.round(length / 0.018))
      for (let step = 0; step < steps; step += 1) {
        const stepLength = length / steps * randomBetween(random, 0.6, 1.4)
        heading += randomBetween(random, -0.55, 0.55)
        // Pull back toward the overall direction so the channel does not curl.
        heading += (Math.PI / 2 - heading) * 0.12
        const nx = x + Math.cos(heading) * stepLength * 0.62
        const ny = y + Math.sin(heading) * stepLength
        const fade = weight * (1 - step / steps * 0.55)
        push(x, y, nx, ny, fade)
        if (depth < 2 && random() < 0.11) {
          walk(nx, ny, heading + (random() < 0.5 ? -1 : 1) * randomBetween(random, 0.45, 1.1), length * randomBetween(random, 0.2, 0.42), fade * 0.5, depth + 1)
        }
        x = nx
        y = ny
        if (y > 0.46) break
      }
    }
    walk(this.centerX, Math.max(-0.05, this.centerY - 0.08), Math.PI / 2 + randomBetween(random, -0.3, 0.3), randomBetween(random, 0.22, 0.42), 1, 0)
    this.boltSegments = count
  }

  frame(ctx: CanvasRenderingContext2D, dt: number, _time: number) {
    const surface = this.surface
    if (!surface) return
    if (this.fps === 0) {
      // Reduced motion: no flashes at all.
      if (!this.cleared) ctx.clearRect(0, 0, surface.width, surface.height)
      this.cleared = true
      return
    }
    this.clock += dt
    if (this.clock >= this.nextAt && this.clock - this.eventStart > this.eventLength * 0.5) {
      this.trigger()
      this.nextAt = this.clock + this.interval()
    }
    const local = this.clock - this.eventStart
    let level = 0
    for (let index = 0; index < this.pulseCount; index += 1) level += pulseValue(this.pulses[index], local)
    level = Math.min(1.15, level)
    if (level < 0.002 || local > this.eventLength) {
      if (!this.cleared) {
        ctx.clearRect(0, 0, surface.width, surface.height)
        this.cleared = true
      }
      return
    }
    this.cleared = false
    const { width, height } = surface
    ctx.clearRect(0, 0, width, height)
    const strength = this.strength
    const isFlash = this.variant === 'flash'
    // Uniform fill: capped so a full-frame white-out never reaches the configured peak.
    ctx.globalAlpha = clamp(level * strength * (isFlash ? 0.62 : 0.32), 0, 0.8)
    ctx.fillStyle = rgbCss(this.color)
    ctx.fillRect(0, 0, width, height)
    // Directional bloom from the light source (cloud / blast).
    const bloom = tintSprite(softDotSprite(0, 128), this.color, 'flash:bloom')
    const size = Math.hypot(width, height) * (isFlash ? 1.5 + (1 - Math.min(1, level)) * 0.4 : 1.7)
    drawSprite(ctx, bloom, this.centerX * width, this.centerY * height, size, size * (isFlash ? 1 : 0.7), 0, clamp(level * strength * (isFlash ? 0.75 : 0.85), 0, 0.95))
    ctx.setTransform(1, 0, 0, 1, 0, 0)
    if (this.boltSegments) this.drawBolt(ctx, surface, local, strength)
    resetContext(ctx)
  }

  private drawBolt(ctx: CanvasRenderingContext2D, surface: CanvasSurface, local: number, strength: number) {
    // The channel is only visible while current flows (return stroke and re-strikes).
    let current = 0
    for (let index = this.mainPulse; index < this.pulseCount - 1; index += 1) current += pulseValue(this.pulses[index], local)
    current = Math.min(1, current)
    if (current < 0.04) return
    const { width, height, unit } = surface
    const core = mixRgb(this.color, { r: 255, g: 255, b: 255 }, 0.6)
    ctx.lineCap = 'round'
    ctx.lineJoin = 'round'
    for (let pass = 0; pass < 2; pass += 1) {
      ctx.strokeStyle = rgbCss(pass === 0 ? this.color : core)
      for (let index = 0; index < this.boltSegments; index += 1) {
        const offset = index * 5
        const weight = this.bolt[offset + 4]
        ctx.globalAlpha = clamp(current * strength * weight * (pass === 0 ? 0.22 : 0.75), 0, 1)
        ctx.lineWidth = Math.max(0.6, unit * (pass === 0 ? 7 : 1.6) * (0.4 + weight * 0.6))
        ctx.beginPath()
        ctx.moveTo(this.bolt[offset] * width, this.bolt[offset + 1] * height)
        ctx.lineTo(this.bolt[offset + 2] * width, this.bolt[offset + 3] * height)
        ctx.stroke()
      }
    }
  }
}

export const flashProgram: CanvasProgram = {
  create: (config, env) => new FlashInstance(config, env),
}
