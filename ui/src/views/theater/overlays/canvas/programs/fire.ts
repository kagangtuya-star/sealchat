import { adjustRgb, approach, clamp, createRandom, mixRgb, randomBetween, rgbCss, scaleRgb, stringConfig, type Rgb } from '../canvas-math'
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
import { cachedSprite, createSpriteCanvas, glowSprite, tintSprite, type SpriteCanvas } from '../canvas-sprites'
import type { CanvasProgram, CanvasProgramConfig, CanvasProgramEnv, CanvasSurface } from '../canvas-types'
import { WindField } from '../canvas-wind'

/**
 * Burning particles with a temperature model. Every particle carries `heat` (1 = white
 * hot, 0 = extinguished); colour, size, brightness and buoyancy all derive from it.
 * - embers: drift up in heat shimmer from wandering fire sources, cool through
 *   yellow / orange / deep red and wink out.
 * - sparks: ejected in bursts, fly ballistic arcs with gravity, leave short trails and
 *   cool within a second.
 * - cinders: burning flakes with glowing rims that tumble up, lose heat and sink.
 */

type Variant = 'embers' | 'sparks' | 'cinders'

interface Particle extends PopulationMember {
  x: number
  y: number
  z: number
  vx: number
  vy: number
  heat: number
  cool: number
  size: number
  phase: number
  rot: number
  rotV: number
  flip: number
  flipV: number
  sprite: number
  alive: boolean
}

const HEAT_LEVELS = 10

const cinderSprite = (seed: number) => cachedSprite(`fire:cinder:${seed}`, () => {
  const size = 40
  const random = createRandom(seed * 313 + 17)
  const { canvas, ctx } = createSpriteCanvas(size, size)
  const center = size / 2
  const points = 7 + Math.floor(random() * 3)
  ctx.beginPath()
  for (let index = 0; index < points; index += 1) {
    const angle = (index / points) * Math.PI * 2
    const radius = size * randomBetween(random, 0.2, 0.42)
    const x = center + Math.cos(angle) * radius
    const y = center + Math.sin(angle) * radius * 0.8
    if (index) ctx.lineTo(x, y)
    else ctx.moveTo(x, y)
  }
  ctx.closePath()
  ctx.fillStyle = 'rgba(255,255,255,1)'
  ctx.fill()
  return canvas
})

const cinderCore = (seed: number) => cachedSprite(`fire:cinder-core:${seed}`, () => {
  const source = cinderSprite(seed)
  const { canvas, ctx } = createSpriteCanvas(source.width, source.height)
  ctx.translate(source.width / 2, source.height / 2)
  ctx.scale(0.72, 0.72)
  ctx.drawImage(source, -source.width / 2, -source.height / 2)
  ctx.setTransform(1, 0, 0, 1, 0, 0)
  ctx.globalCompositeOperation = 'source-in'
  ctx.fillStyle = 'rgba(28,14,10,1)'
  ctx.fillRect(0, 0, canvas.width, canvas.height)
  return canvas
})

class FireInstance {
  readonly resolution = 1
  readonly fps = 60
  private variant: Variant = 'embers'
  private params!: MotionParams
  private surface: CanvasSurface | null = null
  private readonly particles: Particle[] = []
  private readonly random = createRandom(1201)
  private readonly wind = new WindField(41.3, 0.35, 0.15)
  private readonly curl = { x: 0, y: 0 }
  private heatGlows: SpriteCanvas[] = []
  private heatStrokes: string[] = []
  private heatColors: Rgb[] = []
  /** Rim sprites per heat level and shape, tinted once per colour change. */
  private cinderRims: SpriteCanvas[][] = []
  private cinderCores: SpriteCanvas[] = []
  private burstTimer = 0
  private time = 0

  constructor(config: CanvasProgramConfig, private readonly env: CanvasProgramEnv) {
    this.update(config)
  }

  update(config: CanvasProgramConfig) {
    const variant = stringConfig(config, 'variant', 'embers') as Variant
    this.variant = variant === 'sparks' || variant === 'cinders' ? variant : 'embers'
    this.params = readMotionParams(config, '#ff6b1a')
    this.wind.setWind(this.params.windDirection, this.params.windStrength)
    const base = this.params.color
    const hot = mixRgb(base, { r: 255, g: 246, b: 214 }, 0.8)
    const warm = mixRgb(base, { r: 255, g: 200, b: 90 }, 0.35)
    const deep = scaleRgb(adjustRgb(base, -12, 0.05, -0.08), 0.8)
    const dark = scaleRgb(adjustRgb(base, -18, 0, -0.2), 0.45)
    this.heatColors = []
    this.heatGlows = []
    this.heatStrokes = []
    for (let level = 0; level < HEAT_LEVELS; level += 1) {
      const heat = level / (HEAT_LEVELS - 1)
      const color = heat > 0.75 ? mixRgb(warm, hot, (heat - 0.75) / 0.25)
        : heat > 0.45 ? mixRgb(base, warm, (heat - 0.45) / 0.3)
          : heat > 0.2 ? mixRgb(deep, base, (heat - 0.2) / 0.25)
            : mixRgb(dark, deep, heat / 0.2)
      this.heatColors.push(color)
      this.heatGlows.push(glowSprite(color, mixRgb(color, { r: 255, g: 255, b: 240 }, 0.5 + heat * 0.4), 64))
      this.heatStrokes.push(rgbCss(mixRgb(color, { r: 255, g: 255, b: 230 }, heat * 0.4), 0.9))
    }
    const shapes = [0, 1, 2, 3].map((seed) => cinderSprite(seed))
    this.cinderRims = this.heatColors.map((color, level) => shapes.map((shape, seed) => tintSprite(shape, color, `fire:cinder:${seed}:${level}`)))
    this.cinderCores = [0, 1, 2, 3].map((seed) => cinderCore(seed))
  }

  resize(surface: CanvasSurface) {
    const first = !this.surface
    this.surface = surface
    if (first) syncPopulation(this.particles, this.target(), () => this.create(true))
  }

  private target() {
    if (!this.surface) return 0
    const base = this.variant === 'sparks' ? 140 : this.variant === 'cinders' ? 84 : 150
    return populationTarget(base, this.params.intensity, this.surface, this.env.quality())
  }

  /** Fire sources wander slowly along the bottom edge so embers come in streams. */
  private sourceX(slot: number) {
    const surface = this.surface!
    const drift = sharedNoise.noise1(this.time * 0.05 + slot * 13.1) * 0.35
    return clamp(((slot + 0.5) / 3 + drift), 0.02, 0.98) * surface.width
  }

  private create(initial: boolean): Particle {
    const particle: Particle = {
      fade: initial ? 1 : 0,
      dying: false,
      x: 0,
      y: 0,
      z: this.random() ** 1.2,
      vx: 0,
      vy: 0,
      heat: 0,
      cool: 0,
      size: 1,
      phase: this.random() * 100,
      rot: this.random() * Math.PI * 2,
      rotV: randomBetween(this.random, -2.5, 2.5),
      flip: this.random() * Math.PI * 2,
      flipV: randomBetween(this.random, 1, 4),
      sprite: Math.floor(this.random() * 4),
      alive: false,
    }
    if (this.variant !== 'sparks') this.ignite(particle, initial)
    return particle
  }

  private ignite(particle: Particle, initial: boolean) {
    const surface = this.surface!
    const unit = surface.unit
    const clustered = this.random() < 0.65
    particle.x = clustered
      ? this.sourceX(Math.floor(this.random() * 3)) + (this.random() - 0.5) * (this.random() * 260) * unit
      : this.random() * surface.width
    particle.y = surface.height + randomBetween(this.random, 4, 40) * unit
    particle.alive = true
    if (this.variant === 'cinders') {
      particle.heat = randomBetween(this.random, 0.55, 1)
      particle.cool = randomBetween(this.random, 0.05, 0.12)
      particle.size = randomBetween(this.random, 3, 8)
      particle.vy = -randomBetween(this.random, 50, 110)
    } else {
      particle.heat = randomBetween(this.random, 0.7, 1)
      particle.cool = randomBetween(this.random, 0.09, 0.22)
      particle.size = randomBetween(this.random, 1, 2.8)
      particle.vy = -randomBetween(this.random, 90, 170)
    }
    particle.vx = (this.random() - 0.5) * 30
    if (initial) {
      const progress = this.random()
      particle.y = surface.height * (1 - progress)
      particle.heat = Math.max(0.1, particle.heat - progress * 0.75)
    }
  }

  private launchSpark(particle: Particle, originX: number) {
    const surface = this.surface!
    const unit = surface.unit
    const angle = -Math.PI / 2 + (this.random() - 0.5) * (0.7 + this.params.spread * 0.9)
    const power = randomBetween(this.random, 460, 980)
    particle.x = originX + (this.random() - 0.5) * 30 * unit
    particle.y = surface.height + 6 * unit
    particle.vx = Math.cos(angle) * power
    particle.vy = Math.sin(angle) * power
    particle.heat = randomBetween(this.random, 0.8, 1)
    particle.cool = randomBetween(this.random, 0.45, 0.95)
    particle.size = randomBetween(this.random, 0.9, 2)
    particle.alive = true
    particle.fade = 1
  }

  frame(ctx: CanvasRenderingContext2D, dt: number, time: number) {
    const surface = this.surface
    if (!surface) return
    this.time = time
    const params = this.params
    const speed = params.speed
    this.wind.tick(dt, time * speed)
    if (dt > 0) syncPopulation(this.particles, this.target(), () => this.create(false))
    stepFades(this.particles, dt, 0.8, 0.8)
    if (this.variant === 'sparks') this.stepSparks(dt * speed, surface)
    else this.stepRising(dt * speed, surface, time * speed)
    ctx.clearRect(0, 0, surface.width, surface.height)
    if (this.variant === 'sparks') this.drawSparks(ctx, surface)
    else if (this.variant === 'cinders') this.drawCinders(ctx, surface, time)
    else this.drawEmbers(ctx, surface, time)
    resetContext(ctx)
  }

  private stepRising(dt: number, surface: CanvasSurface, time: number) {
    const unit = surface.unit
    const cinders = this.variant === 'cinders'
    const windX = this.wind.dirX * this.wind.strength * (cinders ? 170 : 130)
    const windY = this.wind.dirY * this.wind.strength * 60
    const turbulence = (cinders ? 70 : 55) * (0.4 + this.params.spread * 1.2)
    const k = approach(dt, cinders ? 0.6 : 0.45)
    for (const particle of this.particles) {
      if (!particle.alive) continue
      particle.heat -= particle.cool * dt
      const perspective = 0.4 + 0.8 * particle.z
      this.wind.curl(particle.x / unit, particle.y / unit, time * 0.25, cinders ? 260 : 160, this.curl)
      // Buoyancy follows temperature: hot particles climb, cooled cinders start to sink.
      const buoyancy = cinders ? -110 * particle.heat + 45 : -150 * particle.heat - 25
      particle.vx += (windX * this.wind.gust + this.curl.x * turbulence - particle.vx) * k
      particle.vy += (buoyancy + windY + this.curl.y * turbulence * 0.5 - particle.vy) * k
      particle.x += particle.vx * perspective * unit * dt
      particle.y += particle.vy * perspective * unit * dt
      particle.rot += particle.rotV * dt
      particle.flip += particle.flipV * dt
      const gone = particle.heat <= 0.02 || particle.y < -40 * unit || particle.y > surface.height + 60 * unit
        || particle.x < -60 * unit || particle.x > surface.width + 60 * unit
      if (gone) this.ignite(particle, false)
    }
  }

  private stepSparks(dt: number, surface: CanvasSurface) {
    const unit = surface.unit
    const gravity = 620
    const windX = this.wind.dirX * this.wind.strength * 220
    this.burstTimer -= dt
    if (this.burstTimer <= 0) {
      this.burstTimer = randomBetween(this.random, 0.2, 0.9) / (0.4 + this.params.intensity)
      const origin = this.sourceX(Math.floor(this.random() * 3)) + (this.random() - 0.5) * 120 * unit
      let launched = 0
      const burst = 6 + Math.floor(this.random() * 12)
      for (const particle of this.particles) {
        if (launched >= burst) break
        if (particle.alive || particle.dying) continue
        this.launchSpark(particle, origin)
        launched += 1
      }
    }
    const drag = Math.exp(-dt * 0.9)
    for (const particle of this.particles) {
      if (!particle.alive) continue
      particle.heat -= particle.cool * dt
      particle.vx = particle.vx * drag + windX * (1 - drag)
      particle.vy = particle.vy * drag + gravity * dt
      const perspective = 0.5 + 0.7 * particle.z
      particle.x += particle.vx * perspective * unit * dt
      particle.y += particle.vy * perspective * unit * dt
      if (particle.heat <= 0 || particle.y > surface.height + 30 * unit) particle.alive = false
    }
  }

  private heatLevel(heat: number) {
    return clamp(Math.round(heat * (HEAT_LEVELS - 1)), 0, HEAT_LEVELS - 1)
  }

  private drawEmbers(ctx: CanvasRenderingContext2D, surface: CanvasSurface, time: number) {
    const unit = surface.unit
    ctx.globalCompositeOperation = 'lighter'
    for (const particle of this.particles) {
      if (!particle.alive || particle.heat <= 0.02) continue
      const heat = particle.heat
      const flicker = 0.68 + 0.32 * sharedNoise.noise1(time * 7 + particle.phase)
      const size = particle.size * (0.5 + particle.z * 0.9) * (0.55 + heat * 0.7) * unit * this.params.size * 18
      const velocity = Math.hypot(particle.vx, particle.vy)
      const stretch = 1 + velocity * 0.0035
      const alpha = clamp(heat * 1.4, 0, 1) * flicker * particle.fade * (0.55 + particle.z * 0.45)
      drawSprite(ctx, this.heatGlows[this.heatLevel(heat)], particle.x, particle.y, size, size * stretch, Math.atan2(particle.vy, particle.vx) - Math.PI / 2, alpha)
    }
  }

  private drawSparks(ctx: CanvasRenderingContext2D, surface: CanvasSurface) {
    const unit = surface.unit
    ctx.globalCompositeOperation = 'lighter'
    ctx.lineCap = 'round'
    for (let level = 1; level < HEAT_LEVELS; level += 1) {
      ctx.strokeStyle = this.heatStrokes[level]
      ctx.lineWidth = (1 + level * 0.18) * unit * this.params.size
      ctx.globalAlpha = 0.35 + level * 0.07
      ctx.beginPath()
      for (const particle of this.particles) {
        if (!particle.alive || this.heatLevel(particle.heat) !== level) continue
        const trail = 0.03 + particle.heat * 0.03
        ctx.moveTo(particle.x - particle.vx * trail * unit, particle.y - particle.vy * trail * unit)
        ctx.lineTo(particle.x, particle.y)
      }
      ctx.stroke()
    }
    ctx.globalAlpha = 1
    for (const particle of this.particles) {
      if (!particle.alive || particle.heat <= 0.05) continue
      const size = particle.size * 11 * unit * this.params.size * (0.5 + particle.heat * 0.6)
      drawSprite(ctx, this.heatGlows[this.heatLevel(particle.heat)], particle.x, particle.y, size, size, 0, particle.heat * 0.9)
    }
  }

  private drawCinders(ctx: CanvasRenderingContext2D, surface: CanvasSurface, time: number) {
    const unit = surface.unit
    for (const particle of this.particles) {
      if (!particle.alive) continue
      const heat = clamp(particle.heat, 0, 1)
      const life = clamp(particle.heat * 3, 0, 1)
      const size = particle.size * (0.5 + particle.z * 0.9) * unit * this.params.size * 4
      const tumble = 0.25 + Math.abs(Math.cos(particle.flip)) * 0.75
      const flicker = 0.7 + 0.3 * sharedNoise.noise1(time * 5 + particle.phase)
      const rim = this.cinderRims[this.heatLevel(heat)][particle.sprite]
      ctx.globalCompositeOperation = 'lighter'
      drawSprite(ctx, this.heatGlows[this.heatLevel(heat)], particle.x, particle.y, size * 2.6, size * 2.6, 0, heat * 0.4 * flicker * particle.fade)
      drawSprite(ctx, rim, particle.x, particle.y, size, size, particle.rot, life * flicker * particle.fade, tumble, 1)
      ctx.globalCompositeOperation = 'source-over'
      drawSprite(ctx, this.cinderCores[particle.sprite], particle.x, particle.y, size, size, particle.rot, life * particle.fade * 0.9, tumble, 1)
    }
  }
}

export const fireProgram: CanvasProgram = {
  create: (config, env) => new FireInstance(config, env),
}
