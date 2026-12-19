import { TAU, clamp, createRandom, mixRgb, randomBetween, randomSkewed, rgbCss, rgbKey, type Rgb } from '../canvas-math'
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
 * Frost magic: crystallisation.
 * - Diamond dust: hexagonal plates, prisms and needles hang in the air, turning slowly
 *   in 3D; a crystal only flashes at the instant one of its faces aligns with the light.
 * - Rime creeps in from the frame edges as branching dendrites (generated once per
 *   size and colour), leaving the centre clear for characters.
 */

interface Crystal extends PopulationMember {
  x: number
  y: number
  z: number
  size: number
  kind: number
  rot: number
  rotV: number
  flip: number
  flipV: number
  vx: number
}

const crystalShape = (kind: number) => cachedSprite(`frost:shape:${kind}`, () => {
  const size = 64
  const { canvas, ctx } = createSpriteCanvas(size, size)
  const c = size / 2
  ctx.strokeStyle = 'rgba(255,255,255,0.95)'
  ctx.fillStyle = 'rgba(255,255,255,0.18)'
  ctx.lineJoin = 'round'
  if (kind === 0) {
    ctx.beginPath()
    for (let index = 0; index < 6; index += 1) {
      const angle = index * Math.PI / 3
      const x = c + Math.cos(angle) * size * 0.4
      const y = c + Math.sin(angle) * size * 0.4
      if (index) ctx.lineTo(x, y)
      else ctx.moveTo(x, y)
    }
    ctx.closePath()
    ctx.fill()
    ctx.lineWidth = 2
    ctx.stroke()
    ctx.lineWidth = 1
    ctx.beginPath()
    for (let index = 0; index < 3; index += 1) {
      const angle = index * Math.PI / 3
      ctx.moveTo(c - Math.cos(angle) * size * 0.32, c - Math.sin(angle) * size * 0.32)
      ctx.lineTo(c + Math.cos(angle) * size * 0.32, c + Math.sin(angle) * size * 0.32)
    }
    ctx.stroke()
  } else if (kind === 1) {
    ctx.beginPath()
    ctx.moveTo(c, size * 0.04)
    ctx.lineTo(c + size * 0.07, c)
    ctx.lineTo(c, size * 0.96)
    ctx.lineTo(c - size * 0.07, c)
    ctx.closePath()
    ctx.fill()
    ctx.lineWidth = 1.6
    ctx.stroke()
  } else {
    ctx.beginPath()
    ctx.moveTo(c - size * 0.12, size * 0.14)
    ctx.lineTo(c + size * 0.12, size * 0.14)
    ctx.lineTo(c + size * 0.18, size * 0.24)
    ctx.lineTo(c + size * 0.18, size * 0.76)
    ctx.lineTo(c + size * 0.12, size * 0.86)
    ctx.lineTo(c - size * 0.12, size * 0.86)
    ctx.lineTo(c - size * 0.18, size * 0.76)
    ctx.lineTo(c - size * 0.18, size * 0.24)
    ctx.closePath()
    ctx.fill()
    ctx.lineWidth = 1.6
    ctx.stroke()
    ctx.beginPath()
    ctx.moveTo(c, size * 0.16)
    ctx.lineTo(c, size * 0.84)
    ctx.stroke()
  }
  return blurSprite(canvas, 0.5)
})

const sparkleSprite = () => cachedSprite('frost:sparkle', () => {
  const size = 64
  const { canvas, ctx } = createSpriteCanvas(size, size)
  const c = size / 2
  for (const [angle, length] of [[0, 0.48], [Math.PI / 2, 0.48], [Math.PI / 4, 0.22], [-Math.PI / 4, 0.22]] as const) {
    const gradient = ctx.createLinearGradient(c - Math.cos(angle) * size * length, c - Math.sin(angle) * size * length, c + Math.cos(angle) * size * length, c + Math.sin(angle) * size * length)
    gradient.addColorStop(0, 'rgba(255,255,255,0)')
    gradient.addColorStop(0.5, 'rgba(255,255,255,1)')
    gradient.addColorStop(1, 'rgba(255,255,255,0)')
    ctx.strokeStyle = gradient
    ctx.lineWidth = 1.4
    ctx.beginPath()
    ctx.moveTo(c - Math.cos(angle) * size * length, c - Math.sin(angle) * size * length)
    ctx.lineTo(c + Math.cos(angle) * size * length, c + Math.sin(angle) * size * length)
    ctx.stroke()
  }
  const core = ctx.createRadialGradient(c, c, 0, c, c, size * 0.12)
  core.addColorStop(0, 'rgba(255,255,255,1)')
  core.addColorStop(1, 'rgba(255,255,255,0)')
  ctx.fillStyle = core
  ctx.fillRect(0, 0, size, size)
  return canvas
})

/** Dendritic rime along the frame border. */
const buildRime = (width: number, height: number, unit: number, color: Rgb) => {
  const { canvas, ctx } = createSpriteCanvas(width, height)
  const random = createRandom(1777)
  const minSide = Math.min(width, height)
  const edge = ctx.createRadialGradient(width / 2, height / 2, minSide * 0.42, width / 2, height / 2, Math.hypot(width, height) * 0.55)
  edge.addColorStop(0, rgbCss(color, 0))
  edge.addColorStop(1, rgbCss(color, 0.32))
  ctx.fillStyle = edge
  ctx.fillRect(0, 0, width, height)
  ctx.lineCap = 'round'
  const stroke = rgbCss(mixRgb(color, { r: 255, g: 255, b: 255 }, 0.5), 1)
  ctx.strokeStyle = stroke
  const branch = (x: number, y: number, angle: number, length: number, thickness: number, depth: number) => {
    let px = x
    let py = y
    let heading = angle
    let travelled = 0
    const stepLength = 5 * unit
    while (travelled < length) {
      heading += (random() - 0.5) * 0.32
      const nx = px + Math.cos(heading) * stepLength
      const ny = py + Math.sin(heading) * stepLength
      ctx.globalAlpha = clamp(0.55 * (1 - travelled / length) + 0.1, 0, 1)
      ctx.lineWidth = Math.max(0.5, thickness * (1 - travelled / length * 0.7))
      ctx.beginPath()
      ctx.moveTo(px, py)
      ctx.lineTo(nx, ny)
      ctx.stroke()
      px = nx
      py = ny
      travelled += stepLength
      if (depth < 3 && random() < 0.16) {
        const side = random() < 0.5 ? -1 : 1
        branch(px, py, heading + side * randomBetween(random, 0.8, 1.15), (length - travelled) * randomBetween(random, 0.35, 0.6), thickness * 0.7, depth + 1)
      }
    }
  }
  const seeds = Math.round((width + height) * 2 / (34 * unit))
  for (let index = 0; index < seeds; index += 1) {
    const side = Math.floor(random() * 4)
    const along = random()
    const cornerBoost = 1 + Math.max(0, 1 - Math.min(along, 1 - along) * 5) * 1.6
    const length = randomBetween(random, 20, 90) * unit * cornerBoost
    const thickness = randomBetween(random, 0.8, 1.6) * unit
    if (side === 0) branch(along * width, 0, Math.PI / 2 + (random() - 0.5) * 0.8, length, thickness, 0)
    else if (side === 1) branch(width, along * height, Math.PI + (random() - 0.5) * 0.8, length, thickness, 0)
    else if (side === 2) branch(along * width, height, -Math.PI / 2 + (random() - 0.5) * 0.8, length, thickness, 0)
    else branch(0, along * height, (random() - 0.5) * 0.8, length, thickness, 0)
  }
  ctx.globalAlpha = 1
  return canvas
}

class FrostInstance {
  readonly resolution = 1
  readonly fps = 60
  private params!: MotionParams
  private surface: CanvasSurface | null = null
  private readonly random = createRandom(2203)
  private readonly wind = new WindField(14.3, 0.2, 0.08)
  private readonly curl = { x: 0, y: 0 }
  private readonly crystals: Crystal[] = []
  private shapes: SpriteCanvas[] = []
  private sparkle: SpriteCanvas | null = null
  private rime: HTMLCanvasElement | null = null
  private rimeKey = ''
  private rimePendingKey = ''
  private rimePendingSince = 0

  constructor(config: CanvasProgramConfig, private readonly env: CanvasProgramEnv) {
    this.update(config)
  }

  update(config: CanvasProgramConfig) {
    this.params = readMotionParams(config, '#a5e8ff')
    this.wind.setWind(this.params.windDirection, this.params.windStrength)
    const color = this.params.color
    this.shapes = [0, 1, 2].map((kind) => tintSprite(crystalShape(kind), color, `frost:shape:${kind}`))
    this.sparkle = tintSprite(sparkleSprite(), mixRgb(color, { r: 255, g: 255, b: 255 }, 0.6), 'frost:sparkle')
  }

  resize(surface: CanvasSurface) {
    const first = !this.surface
    this.surface = surface
    if (first) syncPopulation(this.crystals, this.target(), () => this.spawn(true))
  }

  private ensureRime(surface: CanvasSurface) {
    const key = `${surface.width}x${surface.height}:${rgbKey(this.params.color)}`
    if (this.rime && this.rimeKey === key) return this.rime
    // Debounce regeneration while a window is being resized; stretch the old rime meanwhile.
    const now = performance.now()
    if (this.rime && this.rimePendingKey !== key) {
      this.rimePendingKey = key
      this.rimePendingSince = now
    }
    if (this.rime && now - this.rimePendingSince < 300 && this.rimeKey.split(':')[1] === key.split(':')[1]) return this.rime
    if (this.rime) {
      this.rime.width = 0
      this.rime.height = 0
    }
    this.rime = buildRime(surface.width, surface.height, surface.unit, this.params.color)
    this.rimeKey = key
    return this.rime
  }

  private target() {
    return this.surface ? populationTarget(95, this.params.intensity, this.surface, this.env.quality()) : 0
  }

  private spawn(initial: boolean): Crystal {
    const surface = this.surface!
    return {
      fade: initial ? 1 : 0,
      dying: false,
      x: this.random() * surface.width,
      y: initial ? this.random() * surface.height : -20 * surface.unit,
      z: this.random() ** 1.3,
      size: randomSkewed(this.random, 3, 11, 2),
      kind: Math.floor(this.random() * 3),
      rot: this.random() * TAU,
      rotV: randomBetween(this.random, -0.4, 0.4),
      flip: this.random() * TAU,
      flipV: randomBetween(this.random, 0.4, 1.4) * (this.random() < 0.5 ? -1 : 1),
      vx: 0,
    }
  }

  frame(ctx: CanvasRenderingContext2D, dt: number, time: number) {
    const surface = this.surface
    if (!surface) return
    const params = this.params
    const unit = surface.unit
    const step = dt * params.speed
    this.wind.tick(dt, time * params.speed)
    if (dt > 0) syncPopulation(this.crystals, this.target(), () => this.spawn(false))
    stepFades(this.crystals, dt, 1.5, 1.2)
    const windX = this.wind.dirX * this.wind.strength * 70
    const windY = this.wind.dirY * this.wind.strength * 25
    for (const crystal of this.crystals) {
      const perspective = 0.4 + 0.8 * crystal.z
      this.wind.curl(crystal.x / unit, crystal.y / unit, time * params.speed * 0.05, 300, this.curl)
      crystal.vx += (windX + this.curl.x * (8 + params.spread * 16) - crystal.vx) * Math.min(1, step)
      crystal.x += crystal.vx * perspective * unit * step
      crystal.y += (11 + windY + this.curl.y * 6) * perspective * unit * step
      crystal.rot += crystal.rotV * step
      crystal.flip += crystal.flipV * step
      const margin = 20 * unit
      if (crystal.y > surface.height + margin) { crystal.y = -margin; crystal.x = this.random() * surface.width }
      if (crystal.x < -margin) crystal.x += surface.width + margin * 2
      else if (crystal.x > surface.width + margin) crystal.x -= surface.width + margin * 2
    }

    ctx.clearRect(0, 0, surface.width, surface.height)
    const intensity = 0.45 + params.intensity * 0.65
    const rime = this.ensureRime(surface)
    ctx.globalAlpha = clamp((0.35 + params.intensity * 0.6) * (0.9 + 0.1 * Math.sin(time * 0.25)), 0, 1)
    ctx.drawImage(rime, 0, 0, surface.width, surface.height)
    ctx.globalAlpha = 1
    ctx.globalCompositeOperation = 'lighter'
    for (const crystal of this.crystals) {
      const size = crystal.size * (0.5 + crystal.z * 1.1) * unit * params.size
      const facing = Math.cos(crystal.flip)
      const foreshorten = 0.15 + Math.abs(facing) * 0.85
      const alpha = (0.25 + crystal.z * 0.4) * crystal.fade * intensity
      drawSprite(ctx, this.shapes[crystal.kind], crystal.x, crystal.y, size, size, crystal.rot, alpha, foreshorten, 1)
      const glint = Math.abs(facing) > 0.985 ? (Math.abs(facing) - 0.985) / 0.015 : 0
      if (glint > 0 && this.sparkle) {
        drawSprite(ctx, this.sparkle, crystal.x, crystal.y, size * 3.4, size * 3.4, 0, glint * crystal.fade * intensity)
      }
    }
    resetContext(ctx)
  }

  destroy() {
    if (this.rime) {
      this.rime.width = 0
      this.rime.height = 0
      this.rime = null
    }
  }
}

export const frostProgram: CanvasProgram = {
  create: (config, env) => new FrostInstance(config, env),
}
