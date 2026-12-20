import { approach, clamp, createRandom, mixRgb, randomBetween, rgbCss, rgbKey, scaleRgb, type Rgb } from '../canvas-math'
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
import { cachedSprite, createSpriteCanvas, softDotSprite, tintSprite, type SpriteCanvas } from '../canvas-sprites'
import type { CanvasProgram, CanvasProgramConfig, CanvasProgramEnv, CanvasSurface } from '../canvas-types'
import { WindField } from '../canvas-wind'

/**
 * Blood magic: heavy liquid. Beads gather along the top of the frame, swell with a
 * slight wobble and then let go, accelerating under gravity and stretching into
 * glossy teardrops with a thin wet streak behind them. A fine sanguine mist sinks
 * slowly and viscously through the scene.
 */

interface Drop extends PopulationMember {
  x: number
  y: number
  z: number
  size: number
  grow: number
  growth: number
  falling: boolean
  vy: number
  vx: number
  wobble: number
  originY: number
}

interface Speck extends PopulationMember {
  x: number
  y: number
  z: number
  size: number
  vx: number
  seed: number
}

const dropSprite = (color: Rgb) => cachedSprite(`blood:drop:${rgbKey(color)}`, () => {
  const width = 40
  const height = 64
  const { canvas, ctx } = createSpriteCanvas(width, height)
  const cx = width / 2
  const r = width * 0.4
  const cy = height - r - 3
  ctx.beginPath()
  ctx.moveTo(cx, 3)
  ctx.bezierCurveTo(cx + r * 0.2, height * 0.32, cx + r, cy - r * 0.6, cx + r, cy)
  ctx.arc(cx, cy, r, 0, Math.PI)
  ctx.bezierCurveTo(cx - r, cy - r * 0.6, cx - r * 0.2, height * 0.32, cx, 3)
  ctx.closePath()
  const body = ctx.createRadialGradient(cx - r * 0.3, cy - r * 0.35, r * 0.1, cx, cy, r * 1.3)
  body.addColorStop(0, rgbCss(mixRgb(color, { r: 255, g: 120, b: 120 }, 0.25)))
  body.addColorStop(0.55, rgbCss(color))
  body.addColorStop(1, rgbCss(scaleRgb(color, 0.42)))
  ctx.fillStyle = body
  ctx.fill()
  ctx.fillStyle = 'rgba(255,235,235,0.85)'
  ctx.beginPath()
  ctx.ellipse(cx - r * 0.38, cy - r * 0.38, r * 0.2, r * 0.32, -0.5, 0, Math.PI * 2)
  ctx.fill()
  ctx.strokeStyle = rgbCss(mixRgb(color, { r: 255, g: 160, b: 160 }, 0.3), 0.6)
  ctx.lineWidth = 1.2
  ctx.beginPath()
  ctx.arc(cx, cy, r * 0.86, Math.PI * 0.15, Math.PI * 0.6)
  ctx.stroke()
  return canvas
})

class BloodInstance {
  readonly resolution = 1
  readonly fps = 60
  private params!: MotionParams
  private surface: CanvasSurface | null = null
  private readonly random = createRandom(6131)
  private readonly wind = new WindField(11.9, 0.2, 0.08)
  private readonly curl = { x: 0, y: 0 }
  private readonly drops: Drop[] = []
  private readonly specks: Speck[] = []
  private drop: SpriteCanvas | null = null
  private speck: SpriteCanvas | null = null
  private streak = ''

  constructor(config: CanvasProgramConfig, private readonly env: CanvasProgramEnv) {
    this.update(config)
  }

  update(config: CanvasProgramConfig) {
    this.params = readMotionParams(config, '#b51f32')
    this.wind.setWind(this.params.windDirection, this.params.windStrength)
    this.drop = dropSprite(this.params.color)
    this.speck = tintSprite(softDotSprite(0.45), scaleRgb(this.params.color, 0.8), 'blood:speck')
    this.streak = rgbCss(scaleRgb(this.params.color, 0.85), 0.35)
  }

  resize(surface: CanvasSurface) {
    const first = !this.surface
    this.surface = surface
    if (first) {
      syncPopulation(this.drops, this.dropTarget(), () => this.spawnDrop(true))
      syncPopulation(this.specks, this.speckTarget(), () => this.spawnSpeck(true))
    }
  }

  private dropTarget() {
    return this.surface ? populationTarget(30, this.params.intensity, this.surface, this.env.quality()) : 0
  }

  private speckTarget() {
    return this.surface ? populationTarget(110, this.params.intensity, this.surface, this.env.quality()) : 0
  }

  private resetDrop(drop: Drop, initial: boolean) {
    const surface = this.surface!
    drop.x = this.random() * surface.width
    drop.originY = randomBetween(this.random, -0.01, 0.035) * surface.height
    drop.y = drop.originY
    drop.size = randomBetween(this.random, 8, 16)
    drop.growth = randomBetween(this.random, 1.2, 3.4)
    drop.grow = initial ? this.random() : 0
    drop.falling = false
    drop.vy = 0
    drop.vx = 0
    if (initial && this.random() < 0.5) {
      drop.falling = true
      drop.grow = 1
      drop.y = this.random() * surface.height
      drop.vy = randomBetween(this.random, 200, 600)
    }
  }

  private spawnDrop(initial: boolean): Drop {
    const drop: Drop = { fade: initial ? 1 : 0, dying: false, x: 0, y: 0, z: this.random() ** 1.3, size: 8, grow: 0, growth: 2, falling: false, vy: 0, vx: 0, wobble: this.random() * 10, originY: 0 }
    this.resetDrop(drop, initial)
    return drop
  }

  private spawnSpeck(initial: boolean): Speck {
    const surface = this.surface!
    return {
      fade: initial ? 1 : 0,
      dying: false,
      x: this.random() * surface.width,
      y: initial ? this.random() * surface.height : -10 * surface.unit,
      z: this.random() ** 1.4,
      size: randomBetween(this.random, 0.8, 2.2),
      vx: 0,
      seed: this.random() * 100,
    }
  }

  frame(ctx: CanvasRenderingContext2D, dt: number, time: number) {
    const surface = this.surface
    if (!surface) return
    const params = this.params
    const unit = surface.unit
    const step = dt * params.speed
    this.wind.tick(dt, time * params.speed)
    if (dt > 0) {
      syncPopulation(this.drops, this.dropTarget(), () => this.spawnDrop(false))
      syncPopulation(this.specks, this.speckTarget(), () => this.spawnSpeck(false))
    }
    stepFades(this.drops, dt, 1, 1)
    stepFades(this.specks, dt, 1.5, 1.5)
    const windX = this.wind.dirX * this.wind.strength * 60
    for (const drop of this.drops) {
      if (!drop.falling) {
        drop.grow += step / drop.growth
        drop.wobble += step * 7
        if (drop.grow >= 1) {
          drop.falling = true
          drop.vy = 20
        }
        continue
      }
      const perspective = 0.45 + 0.75 * drop.z
      drop.vy = Math.min(1500, drop.vy + 980 * step)
      drop.vx += (windX * 0.3 - drop.vx) * approach(step, 1.2)
      drop.x += drop.vx * perspective * unit * step
      drop.y += drop.vy * perspective * unit * step
      if (drop.y > surface.height + 60 * unit) this.resetDrop(drop, false)
    }
    const k = approach(step, 1.5)
    for (const speck of this.specks) {
      const perspective = 0.4 + 0.8 * speck.z
      this.wind.curl(speck.x / unit, speck.y / unit, time * params.speed * 0.05 + speck.seed, 240, this.curl)
      speck.vx += (windX + this.curl.x * (6 + params.spread * 14) - speck.vx) * k
      speck.x += speck.vx * perspective * unit * step
      speck.y += (10 + this.curl.y * 4) * perspective * unit * step
      if (speck.y > surface.height + 10 * unit) { speck.y = -10 * unit; speck.x = this.random() * surface.width }
      if (speck.x < -10 * unit) speck.x += surface.width + 20 * unit
      else if (speck.x > surface.width + 10 * unit) speck.x -= surface.width + 20 * unit
    }

    ctx.clearRect(0, 0, surface.width, surface.height)
    if (this.speck) {
      for (const speck of this.specks) {
        const size = speck.size * (0.5 + speck.z * 1.1) * unit * params.size * 3
        drawSprite(ctx, this.speck, speck.x, speck.y, size, size, 0, (0.18 + speck.z * 0.32) * speck.fade)
      }
    }
    ctx.lineCap = 'round'
    ctx.strokeStyle = this.streak
    for (const drop of this.drops) {
      if (!drop.falling) continue
      const width = drop.size * (0.45 + drop.z * 0.75) * unit * params.size
      const trail = clamp(drop.vy * 0.06, 0, 140) * unit
      ctx.globalAlpha = drop.fade
      ctx.lineWidth = Math.max(0.6, width * 0.22)
      ctx.beginPath()
      ctx.moveTo(drop.x - drop.vx * 0.06 * unit, drop.y - trail)
      ctx.lineTo(drop.x, drop.y - width * 0.4)
      ctx.stroke()
    }
    ctx.globalAlpha = 1
    if (!this.drop) return
    for (const drop of this.drops) {
      const base = drop.size * (0.45 + drop.z * 0.75) * unit * params.size
      if (!drop.falling) {
        const swell = clamp(drop.grow, 0, 1)
        const wobble = Math.sin(drop.wobble) * 0.06 * swell
        const width = base * (0.35 + swell * 0.65)
        const height = width * (1.1 + swell * 0.5)
        drawSprite(ctx, this.drop, drop.x, drop.originY + height * 0.45, width * (1 + wobble), height * (1 - wobble), 0, drop.fade * (0.5 + swell * 0.5))
        continue
      }
      const stretch = 1.2 + clamp(drop.vy / 1500, 0, 1) * 1.4
      drawSprite(ctx, this.drop, drop.x, drop.y, base, base * stretch, Math.atan2(drop.vy, drop.vx) - Math.PI / 2, drop.fade)
    }
    resetContext(ctx)
  }
}

export const bloodProgram: CanvasProgram = {
  create: (config, env) => new BloodInstance(config, env),
}
