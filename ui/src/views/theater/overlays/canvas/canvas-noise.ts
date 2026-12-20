import { createRandom } from './canvas-math'

/**
 * Seeded simplex noise (2D/3D, after Stefan Gustavson) plus a smooth 1D value noise.
 * Shared, allocation free, and deterministic so repeated mounts look the same.
 */

const grad3 = new Float32Array([
  1, 1, 0, -1, 1, 0, 1, -1, 0, -1, -1, 0,
  1, 0, 1, -1, 0, 1, 1, 0, -1, -1, 0, -1,
  0, 1, 1, 0, -1, 1, 0, 1, -1, 0, -1, -1,
])

const F2 = 0.5 * (Math.sqrt(3) - 1)
const G2 = (3 - Math.sqrt(3)) / 6
const F3 = 1 / 3
const G3 = 1 / 6

export class Noise {
  private readonly perm = new Uint8Array(512)
  private readonly permMod12 = new Uint8Array(512)
  private readonly values = new Float32Array(256)

  constructor(seed = 1) {
    const random = createRandom(seed)
    const source = new Uint8Array(256)
    for (let index = 0; index < 256; index += 1) source[index] = index
    for (let index = 255; index > 0; index -= 1) {
      const swap = Math.floor(random() * (index + 1))
      const value = source[index]
      source[index] = source[swap]
      source[swap] = value
    }
    for (let index = 0; index < 512; index += 1) {
      this.perm[index] = source[index & 255]
      this.permMod12[index] = this.perm[index] % 12
    }
    for (let index = 0; index < 256; index += 1) this.values[index] = random() * 2 - 1
  }

  /** Smooth 1D value noise in [-1, 1]. */
  noise1(x: number) {
    const floor = Math.floor(x)
    const t = x - floor
    const smooth = t * t * t * (t * (t * 6 - 15) + 10)
    const a = this.values[this.perm[floor & 255]]
    const b = this.values[this.perm[(floor + 1) & 255]]
    return a + (b - a) * smooth
  }

  /** 1D fractal value noise in roughly [-1, 1]. */
  fbm1(x: number, octaves = 3) {
    let sum = 0
    let amplitude = 0.5
    let frequency = 1
    let normalizer = 0
    for (let octave = 0; octave < octaves; octave += 1) {
      sum += this.noise1(x * frequency + octave * 17.31) * amplitude
      normalizer += amplitude
      amplitude *= 0.5
      frequency *= 2.03
    }
    return sum / normalizer
  }

  noise2(xin: number, yin: number) {
    const s = (xin + yin) * F2
    const i = Math.floor(xin + s)
    const j = Math.floor(yin + s)
    const t = (i + j) * G2
    const x0 = xin - (i - t)
    const y0 = yin - (j - t)
    const i1 = x0 > y0 ? 1 : 0
    const j1 = x0 > y0 ? 0 : 1
    const x1 = x0 - i1 + G2
    const y1 = y0 - j1 + G2
    const x2 = x0 - 1 + 2 * G2
    const y2 = y0 - 1 + 2 * G2
    const ii = i & 255
    const jj = j & 255
    let n0 = 0
    let n1 = 0
    let n2 = 0
    let t0 = 0.5 - x0 * x0 - y0 * y0
    if (t0 > 0) {
      const g = this.permMod12[ii + this.perm[jj]] * 3
      t0 *= t0
      n0 = t0 * t0 * (grad3[g] * x0 + grad3[g + 1] * y0)
    }
    let t1 = 0.5 - x1 * x1 - y1 * y1
    if (t1 > 0) {
      const g = this.permMod12[ii + i1 + this.perm[jj + j1]] * 3
      t1 *= t1
      n1 = t1 * t1 * (grad3[g] * x1 + grad3[g + 1] * y1)
    }
    let t2 = 0.5 - x2 * x2 - y2 * y2
    if (t2 > 0) {
      const g = this.permMod12[ii + 1 + this.perm[jj + 1]] * 3
      t2 *= t2
      n2 = t2 * t2 * (grad3[g] * x2 + grad3[g + 1] * y2)
    }
    return 70 * (n0 + n1 + n2)
  }

  noise3(xin: number, yin: number, zin: number) {
    const s = (xin + yin + zin) * F3
    const i = Math.floor(xin + s)
    const j = Math.floor(yin + s)
    const k = Math.floor(zin + s)
    const t = (i + j + k) * G3
    const x0 = xin - (i - t)
    const y0 = yin - (j - t)
    const z0 = zin - (k - t)
    let i1: number, j1: number, k1: number, i2: number, j2: number, k2: number
    if (x0 >= y0) {
      if (y0 >= z0) { i1 = 1; j1 = 0; k1 = 0; i2 = 1; j2 = 1; k2 = 0 }
      else if (x0 >= z0) { i1 = 1; j1 = 0; k1 = 0; i2 = 1; j2 = 0; k2 = 1 }
      else { i1 = 0; j1 = 0; k1 = 1; i2 = 1; j2 = 0; k2 = 1 }
    } else if (y0 < z0) { i1 = 0; j1 = 0; k1 = 1; i2 = 0; j2 = 1; k2 = 1 }
    else if (x0 < z0) { i1 = 0; j1 = 1; k1 = 0; i2 = 0; j2 = 1; k2 = 1 }
    else { i1 = 0; j1 = 1; k1 = 0; i2 = 1; j2 = 1; k2 = 0 }
    const x1 = x0 - i1 + G3
    const y1 = y0 - j1 + G3
    const z1 = z0 - k1 + G3
    const x2 = x0 - i2 + 2 * G3
    const y2 = y0 - j2 + 2 * G3
    const z2 = z0 - k2 + 2 * G3
    const x3 = x0 - 1 + 3 * G3
    const y3 = y0 - 1 + 3 * G3
    const z3 = z0 - 1 + 3 * G3
    const ii = i & 255
    const jj = j & 255
    const kk = k & 255
    const perm = this.perm
    const permMod12 = this.permMod12
    let total = 0
    let t0 = 0.6 - x0 * x0 - y0 * y0 - z0 * z0
    if (t0 > 0) {
      const g = permMod12[ii + perm[jj + perm[kk]]] * 3
      t0 *= t0
      total += t0 * t0 * (grad3[g] * x0 + grad3[g + 1] * y0 + grad3[g + 2] * z0)
    }
    let t1 = 0.6 - x1 * x1 - y1 * y1 - z1 * z1
    if (t1 > 0) {
      const g = permMod12[ii + i1 + perm[jj + j1 + perm[kk + k1]]] * 3
      t1 *= t1
      total += t1 * t1 * (grad3[g] * x1 + grad3[g + 1] * y1 + grad3[g + 2] * z1)
    }
    let t2 = 0.6 - x2 * x2 - y2 * y2 - z2 * z2
    if (t2 > 0) {
      const g = permMod12[ii + i2 + perm[jj + j2 + perm[kk + k2]]] * 3
      t2 *= t2
      total += t2 * t2 * (grad3[g] * x2 + grad3[g + 1] * y2 + grad3[g + 2] * z2)
    }
    let t3 = 0.6 - x3 * x3 - y3 * y3 - z3 * z3
    if (t3 > 0) {
      const g = permMod12[ii + 1 + perm[jj + 1 + perm[kk + 1]]] * 3
      t3 *= t3
      total += t3 * t3 * (grad3[g] * x3 + grad3[g + 1] * y3 + grad3[g + 2] * z3)
    }
    return 32 * total
  }

  fbm3(x: number, y: number, z: number, octaves = 3, lacunarity = 2.02, gain = 0.5) {
    let sum = 0
    let amplitude = 1
    let frequency = 1
    let normalizer = 0
    for (let octave = 0; octave < octaves; octave += 1) {
      sum += this.noise3(x * frequency, y * frequency, z * frequency + octave * 7.13) * amplitude
      normalizer += amplitude
      amplitude *= gain
      frequency *= lacunarity
    }
    return sum / normalizer
  }
}

/** Shared noise instance; seeds per effect are applied via coordinate offsets. */
export const sharedNoise = new Noise(9173)
