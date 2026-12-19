import { adjustRgb, approach, createRandom, randomBetween, randomSkewed, stringConfig, type Rgb } from '../canvas-math'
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
import type { CanvasProgram, CanvasProgramConfig, CanvasProgramEnv, CanvasSurface } from '../canvas-types'
import { WindField } from '../canvas-wind'
import { foliageSprites, type FoliageKind, type FoliageSpriteSet } from './foliage-sprites'

/**
 * Falling foliage with a "falling leaf" aerodynamic model: lateral pendulum glides
 * coupled to tilt (the leaf banks into each swing and drops fastest at the bottom of
 * the arc), 3D tumble shown by foreshortening with a paler underside, occasional spin,
 * and mass-dependent wind response. Materials differ:
 * - leaves: moderate glide, slow tumble.
 * - autumn: dry, crisp and more chaotic, mixed maple / oak / birch silhouettes.
 * - petals: very light, fluttering spin, carried far by gusts.
 * - feathers: long slow pendulum, almost no tumble, drift for a long time.
 */

type Variant = 'leaves' | 'autumn' | 'petals' | 'feathers'

interface VariantSpec {
  count: number
  kinds: FoliageKind[]
  size: [number, number]
  fall: number
  swingFreq: [number, number]
  swingAmp: [number, number]
  tilt: number
  flipRate: [number, number]
  spin: number
  windResponse: number
  turbulence: number
  palette: Array<[number, number, number]>
}

const variants: Record<Variant, VariantSpec> = {
  leaves: { count: 46, kinds: ['leaf', 'leaf', 'birch'], size: [22, 46], fall: 62, swingFreq: [0.35, 0.7], swingAmp: [40, 90], tilt: 0.7, flipRate: [0.4, 1.4], spin: 0.5, windResponse: 1, turbulence: 30, palette: [[0, 0, 0], [12, 0.02, 0.06], [-10, -0.05, -0.06], [24, -0.05, 0.03]] },
  autumn: { count: 52, kinds: ['maple', 'maple', 'oak', 'birch'], size: [24, 50], fall: 72, swingFreq: [0.45, 0.9], swingAmp: [40, 110], tilt: 0.85, flipRate: [0.8, 2.4], spin: 1.2, windResponse: 1.15, turbulence: 45, palette: [[0, 0, 0], [-16, 0.05, -0.08], [18, 0.04, 0.06], [32, -0.05, 0.1], [-6, -0.25, -0.18]] },
  petals: { count: 96, kinds: ['petal'], size: [17, 30], fall: 44, swingFreq: [0.6, 1.3], swingAmp: [30, 80], tilt: 1, flipRate: [1.5, 3.8], spin: 2.2, windResponse: 1.45, turbulence: 55, palette: [[0, 0, 0], [6, -0.06, 0.08], [-6, 0.04, -0.04], [0, -0.15, 0.14]] },
  feathers: { count: 18, kinds: ['feather'], size: [44, 76], fall: 30, swingFreq: [0.18, 0.32], swingAmp: [50, 110], tilt: 1.15, flipRate: [0.1, 0.35], spin: 0.15, windResponse: 1.3, turbulence: 22, palette: [[0, 0, 0], [8, -0.05, -0.04], [-6, 0, 0.04]] },
}

interface Leaf extends PopulationMember {
  x: number
  y: number
  z: number
  vx: number
  vy: number
  size: number
  set: number
  swing: number
  swingFreq: number
  swingAmp: number
  baseRot: number
  spinV: number
  flip: number
  flipV: number
}

class FoliageInstance {
  readonly resolution = 1
  readonly fps = 60
  private variant: Variant = 'leaves'
  private spec: VariantSpec = variants.leaves
  private params!: MotionParams
  private surface: CanvasSurface | null = null
  private readonly leaves: Leaf[] = []
  private readonly random = createRandom(5113)
  private readonly wind = new WindField(63.1, 0.55, 0.18)
  private readonly curl = { x: 0, y: 0 }
  private sets: FoliageSpriteSet[] = []

  constructor(config: CanvasProgramConfig, private readonly env: CanvasProgramEnv) {
    this.update(config)
  }

  update(config: CanvasProgramConfig) {
    const variant = stringConfig(config, 'variant', 'leaves') as Variant
    this.variant = variants[variant] ? variant : 'leaves'
    this.spec = variants[this.variant]
    this.params = readMotionParams(config, '#769447')
    this.wind.setWind(this.params.windDirection, this.params.windStrength)
    const color = this.params.color
    this.sets = []
    this.spec.palette.forEach(([hue, saturation, lightness], paletteIndex) => {
      const tone: Rgb = adjustRgb(color, hue, saturation, lightness)
      this.spec.kinds.forEach((kind, kindIndex) => {
        this.sets.push(foliageSprites(kind, tone, paletteIndex * 7 + kindIndex))
      })
    })
  }

  resize(surface: CanvasSurface) {
    const first = !this.surface
    this.surface = surface
    if (first) syncPopulation(this.leaves, this.target(), () => this.spawn(true))
  }

  private target() {
    return this.surface ? populationTarget(this.spec.count, this.params.intensity, this.surface, this.env.quality()) : 0
  }

  private spawn(initial: boolean): Leaf {
    const surface = this.surface!
    const spec = this.spec
    const leaf: Leaf = {
      fade: initial ? 1 : 0,
      dying: false,
      x: this.random() * surface.width,
      y: initial ? this.random() * surface.height : -40 * surface.unit,
      z: this.random() ** 1.5,
      vx: 0,
      vy: spec.fall,
      size: randomSkewed(this.random, spec.size[0], spec.size[1], 1.4),
      set: Math.floor(this.random() * this.sets.length),
      swing: this.random() * Math.PI * 2,
      swingFreq: randomBetween(this.random, spec.swingFreq[0], spec.swingFreq[1]),
      swingAmp: randomBetween(this.random, spec.swingAmp[0], spec.swingAmp[1]),
      baseRot: this.random() * Math.PI * 2,
      spinV: this.random() < 0.3 ? randomBetween(this.random, -spec.spin, spec.spin) * 2 : randomBetween(this.random, -spec.spin, spec.spin) * 0.3,
      flip: this.random() * Math.PI * 2,
      flipV: randomBetween(this.random, spec.flipRate[0], spec.flipRate[1]) * (this.random() < 0.5 ? -1 : 1),
    }
    return leaf
  }

  /** Re-enter from the top or, under strong wind, from the upwind side. */
  private recycle(leaf: Leaf, windX: number) {
    const surface = this.surface!
    const margin = 50 * surface.unit
    const sideShare = Math.min(0.7, Math.abs(windX) / (Math.abs(windX) + this.spec.fall * 1.5))
    if (this.random() < sideShare) {
      leaf.x = windX > 0 ? -margin : surface.width + margin
      leaf.y = this.random() * surface.height * 0.8
    } else {
      leaf.x = this.random() * surface.width
      leaf.y = -margin
    }
    leaf.vx = windX * 0.5
    leaf.set = Math.floor(this.random() * this.sets.length)
  }

  frame(ctx: CanvasRenderingContext2D, dt: number, time: number) {
    const surface = this.surface
    if (!surface) return
    const spec = this.spec
    const params = this.params
    const unit = surface.unit
    const speed = params.speed
    const step = dt * speed
    this.wind.tick(dt, time * speed)
    if (dt > 0) syncPopulation(this.leaves, this.target(), () => this.spawn(false))
    stepFades(this.leaves, dt, 1.5, 1.2)
    const reach = 140 + spec.windResponse * 160
    const windX = this.wind.dirX * this.wind.strength * reach
    const windY = this.wind.dirY * this.wind.strength * reach * 0.3
    const turbulence = spec.turbulence * (0.4 + params.spread * 1.3)
    const swingScale = 0.5 + params.spread
    const margin = 60 * unit
    for (const leaf of this.leaves) {
      leaf.swing += leaf.swingFreq * Math.PI * 2 * step
      leaf.flip += leaf.flipV * step
      leaf.baseRot += leaf.spinV * step
      const perspective = 0.4 + 0.8 * leaf.z
      const xr = leaf.x / unit
      const yr = leaf.y / unit
      const gust = this.wind.gustAt(xr * this.wind.dirX + yr * this.wind.dirY, time * speed)
      this.wind.curl(xr, yr, time * speed * 0.1, 320, this.curl)
      const swing = Math.sin(leaf.swing)
      // Edge-on leaves present less area to the air: they fall faster and glide less.
      const face = Math.abs(Math.cos(leaf.flip))
      const lift = 0.5 + 0.5 * face
      const glide = Math.cos(leaf.swing) * leaf.swingAmp * swingScale * lift
      const targetVx = windX * gust * spec.windResponse + glide + this.curl.x * turbulence
      const targetVy = spec.fall * (0.55 + 0.6 * Math.abs(swing)) * (1.25 - lift * 0.4) + windY * gust + this.curl.y * turbulence * 0.5
      const k = approach(step, 0.35 + leaf.size / 120)
      leaf.vx += (targetVx - leaf.vx) * k
      leaf.vy += (targetVy - leaf.vy) * k
      leaf.x += leaf.vx * perspective * unit * step
      leaf.y += leaf.vy * perspective * unit * step
      const out = leaf.y > surface.height + margin || leaf.y < -margin * 3
        || (windX >= 0 ? leaf.x > surface.width + margin : leaf.x < -margin)
      if (out) this.recycle(leaf, windX)
      else if (leaf.x < -margin * 2) leaf.x += surface.width + margin * 3
      else if (leaf.x > surface.width + margin * 2) leaf.x -= surface.width + margin * 3
    }

    ctx.clearRect(0, 0, surface.width, surface.height)
    const sizeScale = params.size
    // Draw far to near so near (defocused) leaves overlap correctly.
    this.leaves.sort((a, b) => a.z - b.z)
    for (const leaf of this.leaves) {
      const set = this.sets[leaf.set % this.sets.length]
      if (!set) continue
      const near = leaf.z > 0.9
      const size = leaf.size * (0.45 + leaf.z * 1.05) * (near ? 1.5 : 1) * unit * sizeScale
      const tilt = Math.sin(leaf.swing) * spec.tilt
      const rotation = leaf.baseRot + tilt
      const fold = Math.cos(leaf.flip)
      const sprite = near ? set.blurred : fold >= 0 ? set.front : set.back
      const thickness = 0.12 + Math.abs(fold) * 0.88
      const alpha = (near ? 0.55 : 0.72 + leaf.z * 0.28) * leaf.fade
      const aspect = sprite.height / sprite.width
      drawSprite(ctx, sprite, leaf.x, leaf.y, size, size * aspect, rotation, alpha, 1, this.variant === 'feathers' ? 1 : thickness)
    }
    resetContext(ctx)
  }
}

export const foliageProgram: CanvasProgram = {
  create: (config, env) => new FoliageInstance(config, env),
}
