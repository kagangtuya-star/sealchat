import { clamp, createRandom, mixRgb, randomBetween, randomSkewed, smoothstep } from '../canvas-math'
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

/**
 * Holy light: layered shafts descend from above at the wind angle, each breathing on
 * its own slow rhythm (wide soft veils behind narrow brighter cores). Fine light dust
 * rises gently through them and brightens while it crosses a shaft, the way motes
 * light up in a sunbeam. No hard stars, no neon.
 */

interface Beam {
  x: number
  width: number
  phase: number
  rate: number
  core: boolean
}

interface Mote extends PopulationMember {
  x: number
  y: number
  z: number
  size: number
  sway: number
  swayFreq: number
  rise: number
  age: number
  life: number
}

export const beamSprite = () => cachedSprite('holy:beam', () => {
  const width = 64
  const height = 256
  const { canvas, ctx } = createSpriteCanvas(width, height)
  const image = ctx.createImageData(width, height)
  for (let y = 0; y < height; y += 1) {
    const v = y / height
    const along = smoothstep(0, 0.12, v) * (1 - smoothstep(0.45, 1, v))
    for (let x = 0; x < width; x += 1) {
      const u = (x / (width - 1)) * 2 - 1
      const across = Math.exp(-u * u * 3.2)
      const offset = (y * width + x) * 4
      image.data[offset] = 255
      image.data[offset + 1] = 255
      image.data[offset + 2] = 255
      image.data[offset + 3] = across * along * 255
    }
  }
  ctx.putImageData(image, 0, 0)
  return canvas
})

class HolyInstance {
  readonly resolution = 1
  readonly fps = 60
  private params!: MotionParams
  private surface: CanvasSurface | null = null
  private readonly random = createRandom(7717)
  private readonly beams: Beam[] = []
  private readonly motes: Mote[] = []
  private beam: SpriteCanvas | null = null
  private glow: SpriteCanvas | null = null
  private angle = 0

  constructor(config: CanvasProgramConfig, private readonly env: CanvasProgramEnv) {
    this.update(config)
    const positions = [0.12, 0.3, 0.46, 0.63, 0.8, 0.94]
    positions.forEach((x, index) => {
      this.beams.push({ x: x + randomBetween(this.random, -0.04, 0.04), width: randomBetween(this.random, 110, 230), phase: this.random() * 10, rate: randomBetween(this.random, 0.05, 0.11), core: false })
      if (index % 2 === 0) this.beams.push({ x: x + randomBetween(this.random, -0.02, 0.02), width: randomBetween(this.random, 30, 60), phase: this.random() * 10, rate: randomBetween(this.random, 0.08, 0.16), core: true })
    })
  }

  update(config: CanvasProgramConfig) {
    this.params = readMotionParams(config, '#fff1a8')
    const color = this.params.color
    this.beam = tintSprite(beamSprite(), mixRgb(color, { r: 255, g: 255, b: 255 }, 0.25), 'holy:beam')
    this.glow = glowSprite(color, mixRgb(color, { r: 255, g: 255, b: 255 }, 0.75), 64)
  }

  resize(surface: CanvasSurface) {
    const first = !this.surface
    this.surface = surface
    if (first) syncPopulation(this.motes, this.target(), () => this.spawn(true))
  }

  private target() {
    return this.surface ? populationTarget(110, this.params.intensity, this.surface, this.env.quality()) : 0
  }

  private spawn(initial: boolean): Mote {
    const surface = this.surface!
    const mote: Mote = {
      fade: initial ? 1 : 0,
      dying: false,
      x: this.random() * surface.width,
      y: this.random() * surface.height,
      z: this.random() ** 1.2,
      size: randomSkewed(this.random, 0.8, 2.6, 2),
      sway: this.random() * Math.PI * 2,
      swayFreq: randomBetween(this.random, 0.15, 0.45),
      rise: randomBetween(this.random, 7, 20),
      age: 0,
      life: randomBetween(this.random, 8, 18),
    }
    mote.age = initial ? this.random() * mote.life : 0
    return mote
  }

  /** Brightness boost when a point lies inside a shaft (0..1). */
  private shaftLight(x: number, y: number, surface: CanvasSurface, time: number) {
    const slope = Math.tan(this.angle)
    let light = 0
    for (const beam of this.beams) {
      const centre = beam.x * surface.width + slope * y
      const half = beam.width * 0.5 * surface.unit
      const distance = Math.abs(x - centre) / half
      if (distance < 1) light = Math.max(light, (1 - distance) * this.beamAlpha(beam, time))
    }
    return clamp(light * 4, 0, 1)
  }

  private beamAlpha(beam: Beam, time: number) {
    const breath = sharedNoise.fbm1(time * beam.rate + beam.phase, 2) * 0.5 + 0.5
    return (beam.core ? 0.11 : 0.075) * smoothstep(0.15, 0.85, breath)
  }

  frame(ctx: CanvasRenderingContext2D, dt: number, time: number) {
    const surface = this.surface
    if (!surface) return
    const params = this.params
    const unit = surface.unit
    const t = time * params.speed
    // Shafts lean with the wind direction (90° = straight down); clamp to a believable range.
    const lean = Math.cos(params.windDirection * Math.PI / 180) * (0.15 + params.windStrength * 0.6)
    this.angle = clamp(lean, -0.55, 0.55)
    if (dt > 0) syncPopulation(this.motes, this.target(), () => this.spawn(false))
    stepFades(this.motes, dt, 1.5, 1.5)
    for (const mote of this.motes) {
      mote.age += dt * params.speed
      if (mote.age > mote.life) {
        mote.age = 0
        mote.x = this.random() * surface.width
        mote.y = randomBetween(this.random, 0.3, 1.05) * surface.height
      }
      mote.sway += mote.swayFreq * Math.PI * 2 * dt * params.speed
      const perspective = 0.4 + 0.8 * mote.z
      mote.x += Math.cos(mote.sway) * (6 + params.spread * 14) * perspective * unit * dt * params.speed
      mote.y -= mote.rise * perspective * unit * dt * params.speed
      if (mote.y < -10 * unit) mote.y = surface.height + 10 * unit
    }

    ctx.clearRect(0, 0, surface.width, surface.height)
    ctx.globalCompositeOperation = 'lighter'
    const intensity = 0.4 + params.intensity * 0.8
    if (this.beam) {
      const length = surface.height * 1.5
      for (const beam of this.beams) {
        const alpha = this.beamAlpha(beam, t) * intensity
        if (alpha <= 0.003) continue
        const width = beam.width * unit
        const x = beam.x * surface.width + Math.tan(this.angle) * length * 0.3
        drawSprite(ctx, this.beam, x, length * 0.3, width, length, -this.angle, alpha)
      }
    }
    if (this.glow) {
      for (const mote of this.motes) {
        const lifeT = mote.age / mote.life
        const envelope = smoothstep(0, 0.15, lifeT) * (1 - smoothstep(0.7, 1, lifeT))
        const lit = this.shaftLight(mote.x, mote.y, surface, t)
        const twinkle = 0.75 + 0.25 * Math.sin(t * 1.3 + mote.sway * 2)
        const alpha = envelope * mote.fade * (0.25 + lit * 0.75) * twinkle * (0.5 + mote.z * 0.5)
        const size = mote.size * (6 + mote.z * 9) * unit * params.size * (1 + lit * 0.4)
        drawSprite(ctx, this.glow, mote.x, mote.y, size, size, 0, alpha)
      }
    }
    resetContext(ctx)
  }
}

export const holyProgram: CanvasProgram = {
  create: (config, env) => new HolyInstance(config, env),
}
