import { clamp, createRandom, randomBetween, smoothstep, stringConfig } from '../canvas-math'
import { Noise, sharedNoise } from '../canvas-noise'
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
 * Rising gases built from irregular, noise-textured puffs (never plain circles).
 * - smoke: grey, dense, slow and long-lived; puffs keep expanding, slow down as they
 *   lose heat, curl in large eddies and bend with the wind more the higher they get.
 * - steam: white, fast initial rise that stalls quickly, vertical wisps that expand
 *   and evaporate within a few seconds near the bottom of the frame.
 */

type Variant = 'smoke' | 'steam'

interface VariantSpec {
  count: number
  life: [number, number]
  size: [number, number]
  growth: number
  rise: [number, number]
  riseDecay: number
  eddy: number
  curl: number
  alpha: number
  stretch: number
  spawnBand: [number, number]
}

const variants: Record<Variant, VariantSpec> = {
  smoke: { count: 44, life: [9, 15], size: [70, 140], growth: 0.22, rise: [26, 48], riseDecay: 0.08, eddy: 320, curl: 34, alpha: 0.32, stretch: 1, spawnBand: [1.02, 1.18] },
  steam: { count: 58, life: [3.2, 6], size: [40, 90], growth: 0.55, rise: [80, 130], riseDecay: 0.42, eddy: 150, curl: 40, alpha: 0.26, stretch: 1.45, spawnBand: [0.9, 1.12] },
}

interface Puff extends PopulationMember {
  x: number
  y: number
  z: number
  size: number
  age: number
  life: number
  rot: number
  rotV: number
  rise: number
  vx: number
  sprite: number
  seed: number
}

export const puffSprite = (seed: number) => cachedSprite(`smoke:puff:${seed}`, () => {
  const size = 128
  const noise = new Noise(seed * 7 + 3)
  const { canvas, ctx } = createSpriteCanvas(size, size)
  const image = ctx.createImageData(size, size)
  const data = image.data
  for (let y = 0; y < size; y += 1) {
    for (let x = 0; x < size; x += 1) {
      const u = x / size - 0.5
      const v = y / size - 0.5
      const distance = Math.sqrt(u * u + v * v) * 2
      const n = noise.fbm3(u * 3.2, v * 3.2, seed * 1.7, 4) * 0.5 + 0.5
      const edge = 1 - smoothstep(0.35 + n * 0.25, 1, distance + (0.5 - n) * 0.35)
      const density = clamp(edge * (0.45 + n * 0.75), 0, 1)
      // Shading: brighter towards the upper-left, darker in the dense core.
      const shade = 205 + (0.5 - v) * 50 - density * 20
      const offset = (y * size + x) * 4
      data[offset] = clamp(shade + 14, 0, 255)
      data[offset + 1] = clamp(shade + 14, 0, 255)
      data[offset + 2] = clamp(shade + 14, 0, 255)
      data[offset + 3] = density * density * 255
    }
  }
  ctx.putImageData(image, 0, 0)
  return blurSprite(canvas, 2)
})

class SmokeInstance {
  readonly resolution = 0.5
  readonly fps = 30
  private variant: Variant = 'smoke'
  private spec: VariantSpec = variants.smoke
  private params!: MotionParams
  private surface: CanvasSurface | null = null
  private readonly puffs: Puff[] = []
  private readonly random = createRandom(2711)
  private readonly wind = new WindField(37.9, 0.4, 0.15)
  private readonly curl = { x: 0, y: 0 }
  private sprites: SpriteCanvas[] = []
  private time = 0

  constructor(config: CanvasProgramConfig, private readonly env: CanvasProgramEnv) {
    this.update(config)
  }

  update(config: CanvasProgramConfig) {
    const variant = stringConfig(config, 'variant', 'smoke') as Variant
    this.variant = variants[variant] ? variant : 'smoke'
    this.spec = variants[this.variant]
    this.params = readMotionParams(config, '#6f7478')
    this.wind.setWind(this.params.windDirection, this.params.windStrength)
    this.sprites = [0, 1, 2, 3].map((seed) => tintSprite(puffSprite(seed), this.params.color, `smoke:puff:${seed}`))
  }

  resize(surface: CanvasSurface) {
    const first = !this.surface
    this.surface = surface
    if (first) syncPopulation(this.puffs, this.target(), () => this.spawn(true))
  }

  private target() {
    return this.surface ? populationTarget(this.spec.count, this.params.intensity, this.surface, this.env.quality()) : 0
  }

  /** Emission varies along the floor so plumes form instead of an even sheet. */
  private emitX() {
    const surface = this.surface!
    for (let attempt = 0; attempt < 4; attempt += 1) {
      const u = this.random()
      const emission = sharedNoise.fbm1(u * 4 + this.time * 0.02, 2) * 0.5 + 0.5
      if (this.random() < 0.25 + emission * 0.9) return u * surface.width
    }
    return this.random() * surface.width
  }

  private reset(puff: Puff, initial: boolean) {
    const surface = this.surface!
    const spec = this.spec
    puff.x = this.emitX()
    puff.y = randomBetween(this.random, spec.spawnBand[0], spec.spawnBand[1]) * surface.height
    puff.life = randomBetween(this.random, spec.life[0], spec.life[1])
    puff.age = initial ? this.random() * puff.life : 0
    puff.size = randomBetween(this.random, spec.size[0], spec.size[1])
    puff.rise = randomBetween(this.random, spec.rise[0], spec.rise[1])
    puff.vx = 0
    puff.sprite = Math.floor(this.random() * this.sprites.length)
    if (initial) {
      // Pre-advance so the first frame already shows a developed plume.
      const decay = Math.exp(-spec.riseDecay * puff.age)
      puff.y -= puff.rise * (1 - decay) / Math.max(0.01, spec.riseDecay) * surface.unit
    }
  }

  private spawn(initial: boolean): Puff {
    const puff: Puff = {
      fade: initial ? 1 : 0,
      dying: false,
      x: 0,
      y: 0,
      z: this.random(),
      size: 80,
      age: 0,
      life: 10,
      rot: this.random() * Math.PI * 2,
      rotV: randomBetween(this.random, -0.12, 0.12),
      rise: 40,
      vx: 0,
      sprite: 0,
      seed: this.random() * 100,
    }
    this.reset(puff, initial)
    return puff
  }

  frame(ctx: CanvasRenderingContext2D, dt: number, time: number) {
    const surface = this.surface
    if (!surface) return
    this.time = time
    const spec = this.spec
    const params = this.params
    const unit = surface.unit
    const step = dt * params.speed
    this.wind.tick(dt, time * params.speed)
    if (dt > 0) syncPopulation(this.puffs, this.target(), () => this.spawn(false))
    stepFades(this.puffs, dt, 2, 2)
    const windX = this.wind.dirX * this.wind.strength * 120
    const windY = this.wind.dirY * this.wind.strength * 40
    const curlAmp = spec.curl * (0.4 + params.spread * 1.2)
    for (const puff of this.puffs) {
      puff.age += step
      if (puff.age >= puff.life) {
        this.reset(puff, false)
        continue
      }
      const ageT = puff.age / puff.life
      const rise = puff.rise * Math.exp(-spec.riseDecay * puff.age)
      this.wind.curl(puff.x / unit, puff.y / unit, time * params.speed * 0.05 + puff.seed, spec.eddy, this.curl)
      // The plume bends more with height: wind takes hold as the gas slows down.
      const bend = smoothstep(0, 0.5, ageT)
      puff.vx += (windX * this.wind.gust * bend - puff.vx) * Math.min(1, step * 0.6)
      puff.x += (puff.vx + this.curl.x * curlAmp) * unit * step
      puff.y += (-rise + windY * bend + this.curl.y * curlAmp * 0.6) * unit * step
      puff.rot += puff.rotV * step
    }

    ctx.clearRect(0, 0, surface.width, surface.height)
    const sizeScale = params.size
    for (const puff of this.puffs) {
      const ageT = puff.age / puff.life
      const envelope = smoothstep(0, 0.16, ageT) * (1 - smoothstep(this.variant === 'steam' ? 0.35 : 0.55, 1, ageT))
      const alpha = spec.alpha * envelope * puff.fade * (0.6 + puff.z * 0.4)
      if (alpha <= 0.004) continue
      const size = puff.size * (1 + puff.age * spec.growth) * (0.7 + puff.z * 0.5) * unit * sizeScale
      const sprite = this.sprites[puff.sprite % this.sprites.length]
      drawSprite(ctx, sprite, puff.x, puff.y, size, size * spec.stretch, puff.rot, alpha)
    }
    resetContext(ctx)
  }
}

export const smokeProgram: CanvasProgram = {
  create: (config, env) => new SmokeInstance(config, env),
}
