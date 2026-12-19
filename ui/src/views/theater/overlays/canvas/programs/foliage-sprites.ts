import { adjustRgb, createRandom, mixRgb, randomBetween, rgbCss, rgbKey, scaleRgb, type Rgb } from '../canvas-math'
import { blurSprite, cachedSprite, createSpriteCanvas, type SpriteCanvas } from '../canvas-sprites'

/**
 * Procedural silhouettes for falling foliage. Each sprite is drawn once per colour
 * with shading, veins and a paler underside variant, so particles read as real
 * leaves / petals / feathers rather than tinted dots.
 */

export type FoliageKind = 'leaf' | 'maple' | 'oak' | 'birch' | 'petal' | 'feather'

const leafBody = (ctx: CanvasRenderingContext2D, length: number, width: number) => {
  ctx.beginPath()
  ctx.moveTo(0, length / 2)
  ctx.bezierCurveTo(width * 0.95, length * 0.28, width * 0.75, -length * 0.28, 0, -length / 2)
  ctx.bezierCurveTo(-width * 0.75, -length * 0.28, -width * 0.95, length * 0.28, 0, length / 2)
  ctx.closePath()
}

const mapleBody = (ctx: CanvasRenderingContext2D, radius: number) => {
  const lobes = [-90, -90 - 58, -90 + 58, -90 - 118, -90 + 118].map((degrees) => degrees * Math.PI / 180)
  const lengths = [1, 0.86, 0.86, 0.6, 0.6]
  ctx.beginPath()
  const steps = 160
  for (let index = 0; index <= steps; index += 1) {
    const theta = -Math.PI / 2 + (index / steps) * Math.PI * 2
    let lobe = 0
    lobes.forEach((center, lobeIndex) => {
      const delta = Math.atan2(Math.sin(theta - center), Math.cos(theta - center))
      const shape = Math.max(0, Math.cos(delta * 3.1)) ** 1.6 * lengths[lobeIndex]
      lobe = Math.max(lobe, shape)
    })
    const serration = Math.abs(Math.sin(theta * 26)) * 0.05 * lobe
    const bottomGap = Math.max(0, Math.cos(theta - Math.PI / 2)) ** 6 * 0.12
    const r = radius * (0.3 + lobe * 0.7 + serration - bottomGap)
    const x = Math.cos(theta) * r
    const y = Math.sin(theta) * r
    if (index) ctx.lineTo(x, y)
    else ctx.moveTo(x, y)
  }
  ctx.closePath()
}

const oakBody = (ctx: CanvasRenderingContext2D, length: number, width: number) => {
  ctx.beginPath()
  const steps = 140
  for (let index = 0; index <= steps; index += 1) {
    const t = index / steps
    const theta = t * Math.PI * 2
    const along = Math.cos(theta)
    const side = Math.sin(theta)
    const taper = 0.55 + 0.45 * Math.sin(((along + 1) / 2) * Math.PI) ** 0.7
    const lobes = 0.8 + 0.2 * Math.cos(along * Math.PI * 4.5)
    const x = side * width * taper * lobes
    const y = -along * length / 2
    if (index) ctx.lineTo(x, y)
    else ctx.moveTo(x, y)
  }
  ctx.closePath()
}

const petalBody = (ctx: CanvasRenderingContext2D, length: number, width: number) => {
  const half = length / 2
  ctx.beginPath()
  ctx.moveTo(0, half)
  ctx.bezierCurveTo(width * 0.55, half * 0.6, width * 1.05, -half * 0.35, width * 0.55, -half * 0.92)
  ctx.quadraticCurveTo(width * 0.22, -half * 1.02, 0, -half * 0.78)
  ctx.quadraticCurveTo(-width * 0.22, -half * 1.02, -width * 0.55, -half * 0.92)
  ctx.bezierCurveTo(-width * 1.05, -half * 0.35, -width * 0.55, half * 0.6, 0, half)
  ctx.closePath()
}

const drawVeins = (ctx: CanvasRenderingContext2D, length: number, width: number, color: string, count: number) => {
  ctx.strokeStyle = color
  ctx.lineCap = 'round'
  ctx.lineWidth = Math.max(1, width * 0.08)
  ctx.beginPath()
  ctx.moveTo(0, length * 0.5)
  ctx.lineTo(0, -length * 0.46)
  ctx.stroke()
  ctx.lineWidth = Math.max(0.6, width * 0.035)
  for (let index = 1; index <= count; index += 1) {
    const y = length * 0.4 - (index / (count + 1)) * length * 0.85
    const reach = width * 0.75 * Math.sin((index / (count + 1)) * Math.PI)
    for (const side of [-1, 1]) {
      ctx.beginPath()
      ctx.moveTo(0, y)
      ctx.quadraticCurveTo(side * reach * 0.5, y - length * 0.03, side * reach, y - length * 0.1)
      ctx.stroke()
    }
  }
}

const buildLeaf = (kind: FoliageKind, color: Rgb, back: boolean, seed: number) => {
  const random = createRandom(seed * 37 + kind.length * 101 + (back ? 7 : 0))
  const size = kind === 'feather' ? 128 : 72
  const { canvas, ctx } = createSpriteCanvas(size, size)
  ctx.translate(size / 2, size / 2)
  const face = back ? adjustRgb(color, 0, -0.18, 0.12) : color
  const edge = scaleRgb(face, 0.72)
  const vein = back ? adjustRgb(face, 0, -0.1, 0.12) : adjustRgb(face, 6, -0.05, 0.14)

  if (kind === 'feather') {
    const length = size * 0.92
    const curve = randomBetween(random, -0.08, 0.08)
    const shaft = (t: number) => ({ x: Math.sin(t * Math.PI) * length * curve, y: length / 2 - t * length })
    for (let index = 0; index < 120; index += 1) {
      const t = 0.06 + (index / 120) * 0.92
      const point = shaft(t)
      const profile = Math.sin(Math.min(1, t * 1.25) * Math.PI) ** 0.8
      const downy = t < 0.28
      for (const side of [-1, 1]) {
        const reach = size * (side < 0 ? 0.16 : 0.12) * profile * (downy ? 0.85 : 1) * randomBetween(random, 0.85, 1.05)
        const sweep = -length * 0.12 * (downy ? 0.4 : 1)
        ctx.strokeStyle = rgbCss(mixRgb(face, edge, random() * 0.4), downy ? 0.35 : 0.72)
        ctx.lineWidth = downy ? 1.3 : 0.9
        ctx.beginPath()
        ctx.moveTo(point.x, point.y)
        ctx.quadraticCurveTo(point.x + side * reach * 0.6, point.y + sweep * 0.2 + (downy ? randomBetween(random, -6, 6) : 0), point.x + side * reach, point.y + sweep)
        ctx.stroke()
      }
    }
    ctx.strokeStyle = rgbCss(scaleRgb(face, 0.85), 0.95)
    ctx.lineWidth = 1.6
    ctx.beginPath()
    for (let index = 0; index <= 20; index += 1) {
      const point = shaft(index / 20)
      if (index) ctx.lineTo(point.x, point.y)
      else ctx.moveTo(point.x, point.y)
    }
    ctx.stroke()
    return blurSprite(canvas, 0.45)
  }

  const gradient = ctx.createLinearGradient(-size * 0.3, -size * 0.3, size * 0.3, size * 0.35)
  gradient.addColorStop(0, rgbCss(mixRgb(face, { r: 255, g: 255, b: 255 }, kind === 'petal' ? 0.42 : 0.1)))
  gradient.addColorStop(0.55, rgbCss(face))
  gradient.addColorStop(1, rgbCss(edge))
  ctx.fillStyle = gradient

  if (kind === 'maple') {
    mapleBody(ctx, size * 0.44)
    ctx.fill()
    ctx.save()
    ctx.clip()
    ctx.strokeStyle = rgbCss(vein, 0.55)
    ctx.lineWidth = 1.2
    for (const degrees of [-90, -148, -32, -208, 28]) {
      const radians = degrees * Math.PI / 180
      ctx.beginPath()
      ctx.moveTo(0, size * 0.06)
      ctx.lineTo(Math.cos(radians) * size * 0.38, Math.sin(radians) * size * 0.38)
      ctx.stroke()
    }
    ctx.restore()
    ctx.strokeStyle = rgbCss(edge, 0.9)
    ctx.lineWidth = 1.4
    ctx.beginPath()
    ctx.moveTo(0, size * 0.06)
    ctx.lineTo(size * 0.02, size * 0.44)
    ctx.stroke()
    return canvas
  }

  const length = kind === 'petal' ? size * 0.56 : size * 0.86
  const width = kind === 'petal' ? size * 0.26 : kind === 'birch' ? size * 0.3 : size * 0.24
  if (kind === 'oak') oakBody(ctx, length, width * 1.1)
  else if (kind === 'petal') petalBody(ctx, length, width)
  else leafBody(ctx, length, width)
  ctx.fill()
  if (kind === 'petal') {
    ctx.save()
    ctx.clip()
    const blush = ctx.createRadialGradient(0, length * 0.5, 0, 0, length * 0.5, length * 0.55)
    blush.addColorStop(0, rgbCss(adjustRgb(face, -8, 0.1, -0.12), 0.75))
    blush.addColorStop(1, rgbCss(face, 0))
    ctx.fillStyle = blush
    ctx.fillRect(-size / 2, -size / 2, size, size)
    ctx.strokeStyle = rgbCss(adjustRgb(face, 0, -0.1, -0.05), 0.25)
    ctx.lineWidth = 0.8
    for (const offset of [-0.35, 0, 0.35]) {
      ctx.beginPath()
      ctx.moveTo(0, length * 0.45)
      ctx.quadraticCurveTo(width * offset, 0, width * offset * 1.3, -length * 0.38)
      ctx.stroke()
    }
    ctx.restore()
    return canvas
  }
  ctx.save()
  ctx.clip()
  drawVeins(ctx, length, width, rgbCss(vein, back ? 0.45 : 0.6), kind === 'birch' ? 6 : 5)
  ctx.restore()
  ctx.strokeStyle = rgbCss(edge, 0.9)
  ctx.lineWidth = 1.5
  ctx.beginPath()
  ctx.moveTo(0, length * 0.48)
  ctx.lineTo(0, length * 0.62)
  ctx.stroke()
  return canvas
}

/** Front/back sprite pair (plus a defocused front for near particles). */
export interface FoliageSpriteSet {
  front: SpriteCanvas
  back: SpriteCanvas
  blurred: SpriteCanvas
}

export const foliageSprites = (kind: FoliageKind, color: Rgb, seed: number): FoliageSpriteSet => {
  const key = `foliage:${kind}:${rgbKey(color)}:${seed}`
  const front = cachedSprite(`${key}:front`, () => buildLeaf(kind, color, false, seed))
  const back = cachedSprite(`${key}:back`, () => buildLeaf(kind, color, true, seed))
  const blurred = cachedSprite(`${key}:blur`, () => blurSprite(front, kind === 'feather' ? 5 : 3.5))
  return { front, back, blurred }
}
