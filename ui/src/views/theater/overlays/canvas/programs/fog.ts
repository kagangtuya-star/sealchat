import { clamp, mixRgb, scaleRgb, smoothstep, stringConfig } from '../canvas-math'
import { DensityField } from '../canvas-density'
import { sharedNoise } from '../canvas-noise'
import { readMotionParams, resetContext, type MotionParams } from '../canvas-population'
import {
  createPatternMatrix,
  createSpriteCanvas,
  noiseTexture,
  setPatternTransform,
} from '../canvas-sprites'
import type { CanvasProgram, CanvasProgramConfig, CanvasProgramEnv, CanvasSurface } from '../canvas-types'

/**
 * Mist and fog as a continuous medium.
 *
 * Far layer: a domain-warped 3D noise density field evaluated every frame (it evolves,
 * folds and thins out locally instead of sliding as a picture), shaped by a height
 * profile so mist pools along the ground while fog fills the volume.
 * Detail: a billowy noise sheet erodes the field ("destination-out"), opening drifting
 * gaps. Near layer: two large noise sheets moving at different speeds are intersected
 * so foreground wisps form, stretch and dissolve with parallax.
 */

type Variant = 'mist' | 'fog'

interface VariantSpec {
  frequency: number
  stretchY: number
  maxAlpha: number
  drift: number
  windReach: number
  evolve: number
  erosion: number
  near: number
}

const variants: Record<Variant, VariantSpec> = {
  mist: { frequency: 1.35, stretchY: 2.6, maxAlpha: 0.72, drift: 7, windReach: 70, evolve: 0.045, erosion: 0.42, near: 0.26 },
  fog: { frequency: 1.05, stretchY: 1.5, maxAlpha: 0.86, drift: 5, windReach: 55, evolve: 0.035, erosion: 0.3, near: 0.34 },
}

class FogInstance {
  readonly resolution = 0.34
  readonly fps = 30
  private variant: Variant = 'fog'
  private spec: VariantSpec = variants.fog
  private params!: MotionParams
  private surface: CanvasSurface | null = null
  private readonly field = new DensityField()
  private readonly matrix = createPatternMatrix()
  private erosionPattern: CanvasPattern | null = null
  private nearPatternA: CanvasPattern | null = null
  private nearPatternB: CanvasPattern | null = null
  private nearCanvas: HTMLCanvasElement | null = null
  private nearCtx: CanvasRenderingContext2D | null = null
  /** Advection offsets in screen-height units. */
  private advectX = 0
  private advectY = 0
  private motionTime = 0
  private windX = 0
  private windY = 0
  private aspect = 16 / 9

  constructor(config: CanvasProgramConfig, private readonly env: CanvasProgramEnv) {
    this.update(config)
  }

  update(config: CanvasProgramConfig) {
    const variant = stringConfig(config, 'variant', 'fog') as Variant
    this.variant = variants[variant] ? variant : 'fog'
    this.spec = variants[this.variant]
    this.params = readMotionParams(config, '#cbd5d8')
  }

  resize(surface: CanvasSurface) {
    this.surface = surface
    this.aspect = surface.width / Math.max(1, surface.height)
    const columns = (this.env.constrained ? 44 : 60) * clamp(this.env.quality() + 0.2, 0.6, 1)
    this.field.resize(surface.width, surface.height, columns)
    this.erosionPattern = null
    this.nearPatternA = null
    this.nearPatternB = null
    const near = createSpriteCanvas(surface.width, surface.height)
    this.nearCanvas = near.canvas
    this.nearCtx = near.ctx
  }

  frame(ctx: CanvasRenderingContext2D, dt: number) {
    const surface = this.surface
    if (!surface) return
    const spec = this.spec
    const params = this.params
    const motionDt = dt * params.speed
    this.motionTime += motionDt
    const radians = params.windDirection * Math.PI / 180
    const strength = params.windStrength
    // Ease wind so live edits glide instead of snapping the whole layer.
    const targetX = Math.cos(radians) * (spec.drift + strength * spec.windReach) + 4
    const targetY = Math.sin(radians) * (spec.drift + strength * spec.windReach) * 0.35
    const ease = dt > 0 ? 1 - Math.exp(-dt / 1.5) : 1
    this.windX += (targetX - this.windX) * ease
    this.windY += (targetY - this.windY) * ease
    // Reference speeds are px/s on a 720px-tall stage; convert to screen heights.
    this.advectX += (this.windX / 720) * motionDt
    this.advectY += (this.windY / 720) * motionDt
    const evolveTime = this.motionTime * spec.evolve + 3.1

    const intensity = params.intensity
    const frequency = spec.frequency
    const stretch = spec.stretchY
    const aspect = this.aspect
    const ax = this.advectX
    const ay = this.advectY
    const mist = this.variant === 'mist'
    const coverage = 0.62 - intensity * 0.32
    const sample = (u: number, v: number) => {
      const x = u * aspect
      const y = v
      const wx = sharedNoise.noise3(x * 0.7 - ax * 0.6, y * 0.9, evolveTime * 0.7) * 0.42
      const wy = sharedNoise.noise3(x * 0.7 + 7.3, y * 0.9 - ay * 0.6, evolveTime * 0.7) * 0.28
      const n = sharedNoise.fbm3((x + wx - ax) * frequency, (y + wy - ay) * frequency * stretch, evolveTime, 3) * 0.5 + 0.5
      if (mist) {
        const ground = smoothstep(0.18, 0.95, v)
        const band = smoothstep(coverage, coverage + 0.38, n)
        return band * (0.25 + ground * 0.95) * (0.55 + intensity * 0.5)
      }
      const veil = 0.18 + v * 0.22
      const body = smoothstep(coverage - 0.08, coverage + 0.42, n)
      return clamp(veil + body * (0.55 + v * 0.35), 0, 1) * (0.42 + intensity * 0.62)
    }
    const color = params.color
    this.field.render(sample, scaleRgb(color, 0.9), mixRgb(color, { r: 255, g: 255, b: 255 }, 0.18), spec.maxAlpha)

    ctx.clearRect(0, 0, surface.width, surface.height)
    this.field.draw(ctx, surface.width, surface.height)
    this.erode(ctx, surface, this.motionTime)
    this.drawNear(ctx, surface, this.motionTime)
    resetContext(ctx)
  }

  private erode(ctx: CanvasRenderingContext2D, surface: CanvasSurface, time: number) {
    const tile = noiseTexture({ seed: 401, period: 4, periodY: this.variant === 'mist' ? 2 : 3, octaves: 5, low: 0.42, high: 0.92, billow: true })
    if (!this.erosionPattern) this.erosionPattern = ctx.createPattern(tile, 'repeat')
    const pattern = this.erosionPattern
    if (!pattern) return
    const scale = surface.height / tile.height * 0.95
    const u = (this.advectX * 1.45 * surface.height) / scale
    const v = (this.advectY * 1.45 * surface.height) / scale + time * 0.8
    setPatternTransform(pattern, this.matrix, tile.width, tile.height, scale, 0, -u, -v * 0.15)
    ctx.globalCompositeOperation = 'destination-out'
    ctx.globalAlpha = this.spec.erosion * (1.05 - this.params.intensity * 0.45)
    ctx.fillStyle = pattern
    ctx.fillRect(0, 0, surface.width, surface.height)
    ctx.globalCompositeOperation = 'source-over'
    ctx.globalAlpha = 1
  }

  /** Foreground wisps: intersection of two drifting sheets, so shapes form and dissolve. */
  private drawNear(ctx: CanvasRenderingContext2D, surface: CanvasSurface, time: number) {
    const near = this.nearCtx
    const nearCanvas = this.nearCanvas
    if (!near || !nearCanvas) return
    const tileA = noiseTexture({ seed: 503, period: 3, periodY: 2, octaves: 4, low: 0.45, high: 0.95 })
    const tileB = noiseTexture({ seed: 509, period: 2, periodY: 2, octaves: 3, low: 0.35, high: 0.85 })
    if (!this.nearPatternA) this.nearPatternA = near.createPattern(tileA, 'repeat')
    if (!this.nearPatternB) this.nearPatternB = near.createPattern(tileB, 'repeat')
    const patternA = this.nearPatternA
    const patternB = this.nearPatternB
    if (!patternA || !patternB) return
    const height = surface.height
    const scaleA = height / tileA.height * 1.7
    const scaleB = height / tileB.height * 2.3
    near.globalCompositeOperation = 'source-over'
    near.clearRect(0, 0, surface.width, surface.height)
    setPatternTransform(patternA, this.matrix, tileA.width, tileA.height, scaleA, 0, -(this.advectX * 2.4 * height) / scaleA, -(this.advectY * 2 * height) / scaleA)
    near.fillStyle = patternA
    near.fillRect(0, 0, surface.width, surface.height)
    setPatternTransform(patternB, this.matrix, tileB.width, tileB.height, scaleB, 0, -(this.advectX * 1.3 * height) / scaleB + time * 0.9, time * 0.4)
    near.globalCompositeOperation = 'destination-in'
    near.fillStyle = patternB
    near.fillRect(0, 0, surface.width, surface.height)
    if (this.variant === 'mist') {
      const ground = near.createLinearGradient(0, 0, 0, height)
      ground.addColorStop(0, 'rgba(0,0,0,0)')
      ground.addColorStop(0.45, 'rgba(0,0,0,0.25)')
      ground.addColorStop(1, 'rgba(0,0,0,1)')
      near.fillStyle = ground
      near.fillRect(0, 0, surface.width, surface.height)
    }
    near.globalCompositeOperation = 'source-in'
    near.fillStyle = `rgb(${Math.round(this.params.color.r)},${Math.round(this.params.color.g)},${Math.round(this.params.color.b)})`
    near.fillRect(0, 0, surface.width, surface.height)
    near.globalCompositeOperation = 'source-over'
    ctx.globalAlpha = this.spec.near * (0.4 + this.params.intensity * 0.75)
    ctx.drawImage(nearCanvas, 0, 0)
    ctx.globalAlpha = 1
  }
}

export const fogProgram: CanvasProgram = {
  create: (config, env) => new FogInstance(config, env),
}
