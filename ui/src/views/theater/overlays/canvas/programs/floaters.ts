import { createRandom, mixRgb, randomBetween, randomSkewed, smoothstep, stringConfig } from '../canvas-math'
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
import {
  blurSprite,
  cachedSprite,
  createSpriteCanvas,
  glowSprite,
  softDotSprite,
  tintSprite,
  type SpriteCanvas,
} from '../canvas-sprites'
import type { CanvasProgram, CanvasProgramConfig, CanvasProgramEnv, CanvasSurface } from '../canvas-types'
import { WindField } from '../canvas-wind'

/**
 * Suspended micro-particles that live inside the frame (no edge spawning):
 * - dust: near-weightless motes in slow Brownian eddies; they only flash when their
 *   facets catch the light (sparse specular glints), plus a few defocused near motes.
 * - pollen: warm, slightly buoyant grains with a soft glow and twinkle.
 * - spores: fuzzy translucent spheres released in loose puffs that unravel along
 *   larger curling air currents and breathe in and out of visibility.
 */

type Variant = 'dust' | 'pollen' | 'spores'

interface VariantSpec {
  count: number
  life: [number, number]
  size: [number, number]
  drift: number
  lift: number
  eddy: number
  wander: number
  near: number
  glint: number
  clusters: boolean
}

const variants: Record<Variant, VariantSpec> = {
  dust: { count: 220, life: [9, 22], size: [0.6, 2.1], drift: 34, lift: 1.5, eddy: 220, wander: 9, near: 0.05, glint: 0.8, clusters: false },
  pollen: { count: 170, life: [10, 24], size: [0.9, 2.6], drift: 30, lift: 5, eddy: 260, wander: 11, near: 0.06, glint: 0.55, clusters: false },
  spores: { count: 150, life: [12, 26], size: [1.4, 3.8], drift: 26, lift: 3.5, eddy: 420, wander: 16, near: 0.05, glint: 0, clusters: true },
}

interface Mote extends PopulationMember {
  x: number
  y: number
  z: number
  size: number
  age: number
  life: number
  spin: number
  spinV: number
  phase: number
  near: boolean
}

const sporeSprite = () => cachedSprite('floater:spore', () => {
  const size = 48
  const { canvas, ctx } = createSpriteCanvas(size, size)
  const r = size / 2
  const body = ctx.createRadialGradient(r, r, 0, r, r, r)
  body.addColorStop(0, 'rgba(255,255,255,0.75)')
  body.addColorStop(0.18, 'rgba(255,255,255,0.32)')
  body.addColorStop(0.55, 'rgba(255,255,255,0.5)')
  body.addColorStop(0.7, 'rgba(255,255,255,0.22)')
  body.addColorStop(1, 'rgba(255,255,255,0)')
  ctx.fillStyle = body
  ctx.fillRect(0, 0, size, size)
  return canvas
})

class FloaterInstance {
  readonly resolution = 1
  readonly fps = 60
  private variant: Variant = 'dust'
  private spec: VariantSpec = variants.dust
  private params!: MotionParams
  private surface: CanvasSurface | null = null
  private readonly motes: Mote[] = []
  private readonly random = createRandom(9001)
  private readonly wind = new WindField(91.7, 0.25, 0.3)
  private readonly curl = { x: 0, y: 0 }
  private readonly cluster = { x: 0, y: 0, left: 0 }
  private sprite: SpriteCanvas | null = null
  private nearSprite: SpriteCanvas | null = null
  private glow: SpriteCanvas | null = null

  constructor(config: CanvasProgramConfig, private readonly env: CanvasProgramEnv) {
    this.update(config)
  }

  update(config: CanvasProgramConfig) {
    const variant = stringConfig(config, 'variant', 'dust') as Variant
    this.variant = variants[variant] ? variant : 'dust'
    this.spec = variants[this.variant]
    this.params = readMotionParams(config, '#d8c49a')
    this.wind.setWind(this.params.windDirection, this.params.windStrength)
    const color = this.params.color
    const light = mixRgb(color, { r: 255, g: 255, b: 255 }, 0.55)
    if (this.variant === 'spores') {
      this.sprite = tintSprite(sporeSprite(), color, 'floater:spore')
      this.nearSprite = tintSprite(cachedSprite('floater:spore-near', () => blurSprite(sporeSprite(), 3)), color, 'floater:spore-near')
    } else {
      this.sprite = tintSprite(softDotSprite(this.variant === 'dust' ? 0.5 : 0.3), color, `floater:${this.variant}`)
      this.nearSprite = tintSprite(cachedSprite('floater:bokeh', () => blurSprite(softDotSprite(0.7), 4)), color, 'floater:bokeh')
    }
    this.glow = glowSprite(color, light, 64)
  }

  resize(surface: CanvasSurface) {
    const first = !this.surface
    this.surface = surface
    if (first) syncPopulation(this.motes, this.target(), () => this.spawn(true))
  }

  private target() {
    return this.surface ? populationTarget(this.spec.count, this.params.intensity, this.surface, this.env.quality()) : 0
  }

  private place(mote: Mote) {
    const surface = this.surface!
    if (this.spec.clusters && this.random() < 0.75) {
      if (this.cluster.left <= 0) {
        this.cluster.x = randomBetween(this.random, 0.05, 0.95) * surface.width
        this.cluster.y = randomBetween(this.random, 0.25, 0.95) * surface.height
        this.cluster.left = 6 + Math.floor(this.random() * 10)
      }
      this.cluster.left -= 1
      const spread = 60 * surface.unit
      mote.x = this.cluster.x + (this.random() - 0.5) * spread * 2
      mote.y = this.cluster.y + (this.random() - 0.5) * spread
      return
    }
    mote.x = this.random() * surface.width
    mote.y = this.random() * surface.height
  }

  private spawn(initial: boolean): Mote {
    const spec = this.spec
    const near = this.random() < spec.near
    const mote: Mote = {
      fade: initial ? 1 : 0,
      dying: false,
      x: 0,
      y: 0,
      z: near ? randomBetween(this.random, 0.85, 1) : this.random() ** 1.2 * 0.85,
      size: randomSkewed(this.random, spec.size[0], spec.size[1], 1.6),
      age: 0,
      life: randomBetween(this.random, spec.life[0], spec.life[1]),
      spin: this.random() * Math.PI * 2,
      spinV: randomBetween(this.random, 0.4, 1.6),
      phase: this.random() * Math.PI * 2,
      near,
    }
    this.place(mote)
    mote.age = initial ? this.random() * mote.life : 0
    return mote
  }

  frame(ctx: CanvasRenderingContext2D, dt: number, time: number) {
    const surface = this.surface
    if (!surface) return
    const spec = this.spec
    const params = this.params
    const unit = surface.unit
    const speed = params.speed
    this.wind.tick(dt, time * speed)
    if (dt > 0) syncPopulation(this.motes, this.target(), () => this.spawn(false))
    stepFades(this.motes, dt, 1.5, 1.5)
    const windX = this.wind.dirX * this.wind.strength * spec.drift * 3
    const windY = this.wind.dirY * this.wind.strength * spec.drift * 1.5
    const wander = spec.wander * (0.5 + params.spread)
    const evolve = time * speed * 0.06
    const margin = 20 * unit
    for (const mote of this.motes) {
      mote.age += dt * speed
      if (mote.age > mote.life) {
        mote.age = 0
        mote.life = randomBetween(this.random, spec.life[0], spec.life[1])
        this.place(mote)
      }
      const perspective = 0.35 + 0.85 * mote.z
      this.wind.curl(mote.x / unit, mote.y / unit, evolve + mote.z * 3, spec.eddy, this.curl)
      const vx = windX * this.wind.gust + this.curl.x * wander * 2
      const vy = windY - spec.lift + this.curl.y * wander * 2
      mote.x += vx * perspective * speed * unit * dt
      mote.y += vy * perspective * speed * unit * dt
      mote.spin += mote.spinV * dt * speed
      if (mote.x < -margin) mote.x += surface.width + margin * 2
      else if (mote.x > surface.width + margin) mote.x -= surface.width + margin * 2
      if (mote.y < -margin) mote.y += surface.height + margin * 2
      else if (mote.y > surface.height + margin) mote.y -= surface.height + margin * 2
    }

    ctx.clearRect(0, 0, surface.width, surface.height)
    const sprite = this.sprite
    const nearSprite = this.nearSprite
    if (!sprite || !nearSprite) return
    const sizeScale = params.size
    const pollen = this.variant === 'pollen'
    const spores = this.variant === 'spores'
    for (const mote of this.motes) {
      const lifeT = mote.age / mote.life
      const envelope = smoothstep(0, 0.14, lifeT) * (1 - smoothstep(0.78, 1, lifeT))
      let alpha = envelope * mote.fade
      if (alpha <= 0.01) continue
      if (mote.near) {
        const size = mote.size * 11 * unit * sizeScale
        drawSprite(ctx, nearSprite, mote.x, mote.y, size, size, 0, alpha * (spores ? 0.2 : 0.16))
        continue
      }
      const size = mote.size * (0.5 + mote.z * 1.2) * unit * sizeScale * (spores ? 3.4 : 1.8)
      if (spores) alpha *= 0.6 + 0.35 * (0.5 + 0.5 * Math.sin(time * 0.6 * speed + mote.phase))
      else {
        const facet = Math.sin(mote.spin)
        const glint = facet > 0 ? facet ** 12 : 0
        alpha *= (pollen ? 0.62 : 0.42 + mote.z * 0.38) + glint * spec.glint
      }
      drawSprite(ctx, sprite, mote.x, mote.y, size, size, 0, alpha)
    }
    if (pollen && this.glow) {
      ctx.globalCompositeOperation = 'lighter'
      for (const mote of this.motes) {
        if (mote.near) continue
        const facet = Math.sin(mote.spin * 0.7 + mote.phase)
        if (facet < 0.6) continue
        const lifeT = mote.age / mote.life
        const envelope = smoothstep(0, 0.14, lifeT) * (1 - smoothstep(0.78, 1, lifeT))
        const size = mote.size * (0.5 + mote.z * 1.2) * unit * sizeScale * 11
        drawSprite(ctx, this.glow, mote.x, mote.y, size, size, 0, (facet - 0.6) * 0.9 * envelope * mote.fade)
      }
    }
    resetContext(ctx)
  }
}

export const floatersProgram: CanvasProgram = {
  create: (config, env) => new FloaterInstance(config, env),
}
