import { clamp, type Rgb } from './canvas-math'
import { createSpriteCanvas } from './canvas-sprites'

/**
 * Coarse, continuously evaluated density grid for gaseous media (fog, sand veil, gas).
 *
 * A sampler is evaluated per cell every frame (true 3D noise evolution and domain
 * warping instead of translating a fixed picture), written into a tiny ImageData and
 * upscaled with smoothing. Finer detail is layered on top by the programs with tiled
 * noise patterns, so the expensive part stays at a few thousand samples per frame.
 */
export class DensityField {
  cols = 1
  rows = 1
  readonly canvas: HTMLCanvasElement
  private readonly ctx: CanvasRenderingContext2D
  private image: ImageData

  constructor() {
    const { canvas, ctx } = createSpriteCanvas(1, 1)
    this.canvas = canvas
    this.ctx = ctx
    this.image = ctx.createImageData(1, 1)
  }

  resize(width: number, height: number, columns: number) {
    const cols = Math.max(8, Math.round(columns))
    const rows = Math.max(6, Math.round(cols * height / Math.max(1, width)))
    if (cols === this.cols && rows === this.rows) return
    this.cols = cols
    this.rows = rows
    this.canvas.width = cols
    this.canvas.height = rows
    this.image = this.ctx.createImageData(cols, rows)
  }

  /**
   * Evaluate `sample(u, v)` (u, v in 0..1 at cell centres; returns density 0..1) and
   * shade it between `thin` (low density) and `thick` (high density) colours.
   */
  render(sample: (u: number, v: number) => number, thin: Rgb, thick: Rgb, maxAlpha: number) {
    const { cols, rows } = this
    const data = this.image.data
    let offset = 0
    for (let row = 0; row < rows; row += 1) {
      const v = (row + 0.5) / rows
      for (let col = 0; col < cols; col += 1) {
        const u = (col + 0.5) / cols
        const density = clamp(sample(u, v), 0, 1)
        data[offset] = thin.r + (thick.r - thin.r) * density
        data[offset + 1] = thin.g + (thick.g - thin.g) * density
        data[offset + 2] = thin.b + (thick.b - thin.b) * density
        data[offset + 3] = density * maxAlpha * 255
        offset += 4
      }
    }
    this.ctx.putImageData(this.image, 0, 0)
  }

  /** Upscale onto the target; whole-image draws clamp at the border, so edges stay dense. */
  draw(ctx: CanvasRenderingContext2D, width: number, height: number, alpha = 1) {
    ctx.imageSmoothingEnabled = true
    ctx.imageSmoothingQuality = 'high'
    ctx.globalAlpha = alpha
    ctx.drawImage(this.canvas, 0, 0, width, height)
    ctx.globalAlpha = 1
  }
}
