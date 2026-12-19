import { approach, clamp } from './canvas-math'
import { sharedNoise } from './canvas-noise'

/**
 * Continuous wind model shared by weather and environment programs.
 *
 * - Base wind comes from the user's direction/strength and eases toward new values,
 *   so live parameter edits do not snap the scene.
 * - Gusts are low-frequency noise over time, and also travel across the screen as
 *   fronts (`gustAt`) so a rain curtain thickens in bands rather than all at once.
 * - Turbulence is a divergence-free (curl) noise field, giving eddies instead of jitter.
 */
export class WindField {
  /** Smoothed unit direction and strength (0..1). */
  dirX = 0
  dirY = 0
  strength = 0
  /** Global gust multiplier, around 1. */
  gust = 1
  /** Slow direction wobble in radians. */
  wobble = 0
  private targetAngle = 0
  private targetStrength = 0
  private angle = 0
  private initialized = false

  constructor(
    private readonly seed: number,
    /** How strongly gusts vary (0 calm .. 1 stormy). */
    public gustiness = 0.35,
    /** Max wobble of the wind direction in radians. */
    public maxWobble = 0.12,
  ) {}

  setWind(directionDegrees: number, strength: number) {
    this.targetAngle = directionDegrees * Math.PI / 180
    this.targetStrength = clamp(strength, 0, 1)
    if (!this.initialized) {
      this.initialized = true
      this.angle = this.targetAngle
      this.strength = this.targetStrength
      this.updateDirection()
    }
  }

  tick(dt: number, time: number) {
    const k = approach(dt, 1.1)
    let delta = this.targetAngle - this.angle
    delta = Math.atan2(Math.sin(delta), Math.cos(delta))
    this.angle += delta * k
    this.strength += (this.targetStrength - this.strength) * k
    const gustNoise = sharedNoise.fbm1(time * 0.11 + this.seed, 3)
    // Asymmetric: gusts spike above the mean and lulls are shallower.
    const shaped = gustNoise > 0 ? gustNoise * 1.7 : gustNoise * 0.9
    this.gust = clamp(1 + shaped * this.gustiness, 0.25, 2.4)
    this.wobble = sharedNoise.fbm1(time * 0.05 + this.seed * 3.1, 2) * this.maxWobble
    this.updateDirection()
  }

  private updateDirection() {
    const angle = this.angle + this.wobble
    this.dirX = Math.cos(angle)
    this.dirY = Math.sin(angle)
  }

  /**
   * Local gust factor travelling with the wind: positions downwind see a front later.
   * `along` is the coordinate along the wind in reference units.
   */
  gustAt(along: number, time: number) {
    const value = sharedNoise.fbm1(time * 0.35 - along * 0.0021 + this.seed * 7.7, 3)
    const shaped = value > 0 ? value * 1.6 : value * 0.85
    return clamp(1 + shaped * this.gustiness, 0.15, 2.6)
  }

  /**
   * Curl-noise turbulence at a point (reference units). Writes a unit-ish vector to `out`.
   * `scale` is the eddy size in reference px, `time` drives evolution.
   */
  curl(x: number, y: number, time: number, scale: number, out: { x: number, y: number }) {
    const inv = 1 / scale
    const nx = x * inv
    const ny = y * inv
    const e = 0.35
    const n1 = sharedNoise.noise3(nx, ny + e, time + this.seed)
    const n2 = sharedNoise.noise3(nx, ny - e, time + this.seed)
    const n3 = sharedNoise.noise3(nx + e, ny, time + this.seed)
    const n4 = sharedNoise.noise3(nx - e, ny, time + this.seed)
    out.x = (n1 - n2) / (2 * e)
    out.y = -(n3 - n4) / (2 * e)
  }
}
