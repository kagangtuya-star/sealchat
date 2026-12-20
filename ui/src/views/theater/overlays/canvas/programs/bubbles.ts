import { clamp, createRandom, randomSkewed } from '../canvas-math'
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
import { blurSprite, cachedSprite, createSpriteCanvas, tintSprite, type SpriteCanvas } from '../canvas-sprites'
import type { CanvasProgram, CanvasProgramConfig, CanvasProgramEnv, CanvasSurface } from '../canvas-types'
import { WindField } from '../canvas-wind'

/**
 * Underwater bubbles: thin bright rims with a crescent highlight and a clear centre.
 * Buoyancy scales with radius (big bubbles rise faster and zig-zag with a lower
 * frequency, small ones climb straight), large bubbles wobble out of round, and
 * most rise in streams from a few drifting sources on the sea floor.
 */

interface Bubble extends PopulationMember {
  x: number
  y: number
  z: number
  radius: number
  phase: number
  wobbleFreq: number
  vx: number
}

const bubbleSprite = () => cachedSprite('bubble:body', () => {
  const size = 96
  const { canvas, ctx } = createSpriteCanvas(size, size)
  const c = size / 2
  const r = size * 0.46
  const body = ctx.createRadialGradient(c, c, r * 0.55, c, c, r)
  body.addColorStop(0, 'rgba(255,255,255,0.04)')
  body.addColorStop(0.82, 'rgba(255,255,255,0.16)')
  body.addColorStop(0.95, 'rgba(255,255,255,0.75)')
  body.addColorStop(1, 'rgba(255,255,255,0)')
  ctx.fillStyle = body
  ctx.beginPath()
  ctx.arc(c, c, r, 0, Math.PI * 2)
  ctx.fill()
  ctx.strokeStyle = 'rgba(255,255,255,0.85)'
  ctx.lineWidth = size * 0.045
  ctx.lineCap = 'round'
  ctx.beginPath()
  ctx.arc(c, c, r * 0.72, Math.PI * 1.08, Math.PI * 1.42)
  ctx.stroke()
  const spot = ctx.createRadialGradient(c - r * 0.38, c - r * 0.42, 0, c - r * 0.38, c - r * 0.42, r * 0.22)
  spot.addColorStop(0, 'rgba(255,255,255,0.95)')
  spot.addColorStop(1, 'rgba(255,255,255,0)')
  ctx.fillStyle = spot
  ctx.fillRect(0, 0, size, size)
  ctx.strokeStyle = 'rgba(255,255,255,0.35)'
  ctx.lineWidth = size * 0.03
  ctx.beginPath()
  ctx.arc(c, c, r * 0.78, Math.PI * 0.15, Math.PI * 0.45)
  ctx.stroke()
  return canvas
})

class BubblesInstance {
  readonly resolution = 1
  readonly fps = 60
  private params!: MotionParams
  private surface: CanvasSurface | null = null
  private readonly bubbles: Bubble[] = []
  private readonly random = createRandom(8087)
  private readonly wind = new WindField(17.3, 0.25, 0.1)
  private sprite: SpriteCanvas | null = null
  private nearSprite: SpriteCanvas | null = null
  private time = 0

  constructor(config: CanvasProgramConfig, private readonly env: CanvasProgramEnv) {
    this.update(config)
  }

  update(config: CanvasProgramConfig) {
    this.params = readMotionParams(config, '#bdefff')
    this.wind.setWind(this.params.windDirection, this.params.windStrength)
    this.sprite = tintSprite(bubbleSprite(), this.params.color, 'bubble:body')
    this.nearSprite = tintSprite(cachedSprite('bubble:near', () => blurSprite(bubbleSprite(), 4)), this.params.color, 'bubble:near')
  }

  resize(surface: CanvasSurface) {
    const first = !this.surface
    this.surface = surface
    if (first) syncPopulation(this.bubbles, this.target(), () => this.spawn(true))
  }

  private target() {
    return this.surface ? populationTarget(90, this.params.intensity, this.surface, this.env.quality()) : 0
  }

  private sourceX(slot: number) {
    const surface = this.surface!
    return clamp((slot + 0.5) / 3 + sharedNoise.noise1(this.time * 0.03 + slot * 9.7) * 0.3, 0.04, 0.96) * surface.width
  }

  private place(bubble: Bubble, initial: boolean) {
    const surface = this.surface!
    const streamed = this.random() < 0.55
    bubble.x = streamed ? this.sourceX(Math.floor(this.random() * 3)) + (this.random() - 0.5) * 24 * surface.unit : this.random() * surface.width
    bubble.y = initial ? this.random() * surface.height : surface.height + bubble.radius * 3 * surface.unit + this.random() * 40 * surface.unit
    bubble.radius = randomSkewed(this.random, 1.5, 13, 2.4) * (streamed ? 0.7 : 1)
    bubble.wobbleFreq = 1 + 7 / (bubble.radius + 1)
  }

  private spawn(initial: boolean): Bubble {
    const bubble: Bubble = {
      fade: initial ? 1 : 0,
      dying: false,
      x: 0,
      y: 0,
      z: this.random() ** 1.3,
      radius: 3,
      phase: this.random() * Math.PI * 2,
      wobbleFreq: 2,
      vx: 0,
    }
    this.place(bubble, initial)
    return bubble
  }

  frame(ctx: CanvasRenderingContext2D, dt: number, time: number) {
    const surface = this.surface
    if (!surface) return
    this.time = time
    const params = this.params
    const unit = surface.unit
    const step = dt * params.speed
    this.wind.tick(dt, time)
    if (dt > 0) syncPopulation(this.bubbles, this.target(), () => this.spawn(false))
    stepFades(this.bubbles, dt, 1, 1)
    const current = this.wind.dirX * this.wind.strength * 70
    for (const bubble of this.bubbles) {
      bubble.phase += bubble.wobbleFreq * Math.PI * 2 * step
      const perspective = 0.35 + 0.85 * bubble.z
      const rise = 26 + bubble.radius * 9
      const wobble = Math.sin(bubble.phase) * (bubble.radius * 1.6 + 5) * (0.4 + params.spread)
      bubble.vx += (current * this.wind.gust - bubble.vx) * Math.min(1, step * 0.8)
      bubble.x += (bubble.vx + wobble) * perspective * unit * step
      bubble.y -= rise * perspective * unit * step
      if (bubble.y < -bubble.radius * 4 * unit) this.place(bubble, false)
      if (bubble.x < -30 * unit) bubble.x += surface.width + 60 * unit
      else if (bubble.x > surface.width + 30 * unit) bubble.x -= surface.width + 60 * unit
    }

    ctx.clearRect(0, 0, surface.width, surface.height)
    if (!this.sprite || !this.nearSprite) return
    const sizeScale = params.size
    for (const bubble of this.bubbles) {
      const near = bubble.z > 0.9
      const diameter = bubble.radius * 3.2 * (0.45 + bubble.z * 1.0) * (near ? 1.8 : 1) * unit * sizeScale
      const squash = bubble.radius > 7 ? Math.sin(bubble.phase * 2) * 0.07 : 0
      const topFade = clamp(bubble.y / (surface.height * 0.08), 0, 1)
      const alpha = (near ? 0.35 : 0.5 + bubble.z * 0.5) * bubble.fade * topFade
      drawSprite(ctx, near ? this.nearSprite : this.sprite, bubble.x, bubble.y, diameter, diameter, Math.sin(bubble.phase) * 0.15, alpha, 1 + squash, 1 - squash)
    }
    resetContext(ctx)
  }
}

export const bubblesProgram: CanvasProgram = {
  create: (config, env) => new BubblesInstance(config, env),
}
