import { clamp, numberConfig, parseHexColor, type Rgb } from './canvas-math'
import type { CanvasProgramConfig, CanvasSurface } from './canvas-types'

/**
 * Helpers shared by particle programs: population budgeting and smooth
 * population changes, plus the common motion parameter block.
 */

export interface PopulationMember {
  /** 0..1 visibility used for soft birth and retirement. */
  fade: number
  dying: boolean
}

const REFERENCE_AREA = 1280 * 720

/** Relative stage area, clamped so tiny previews and 4K stages stay sensible. */
export const areaFactor = (surface: CanvasSurface) => clamp(
  (surface.cssWidth * surface.cssHeight) / REFERENCE_AREA,
  0.22,
  2.4,
)

export const populationTarget = (base: number, intensity: number, surface: CanvasSurface, quality: number) => (
  Math.round(base * intensity * areaFactor(surface) * quality)
)

/**
 * Grow or shrink a population without pops: new members fade in, surplus members are
 * marked dying and fade out. A small dead band avoids churn while quality adapts.
 */
export const syncPopulation = <T extends PopulationMember>(
  list: T[],
  target: number,
  spawn: () => T,
) => {
  let alive = 0
  for (let index = 0; index < list.length; index += 1) if (!list[index].dying) alive += 1
  if (alive < target) {
    for (let index = list.length - 1; index >= 0 && alive < target; index -= 1) {
      if (list[index].dying) {
        list[index].dying = false
        alive += 1
      }
    }
    while (alive < target) {
      list.push(spawn())
      alive += 1
    }
    return
  }
  const surplus = alive - target
  if (surplus <= Math.max(1, target * 0.03)) return
  for (let index = list.length - 1, removed = 0; index >= 0 && removed < surplus; index -= 1) {
    if (!list[index].dying) {
      list[index].dying = true
      removed += 1
    }
  }
}

/** Advance fades and drop fully retired members (swap-remove, order is irrelevant). */
export const stepFades = <T extends PopulationMember>(list: T[], dt: number, fadeInSeconds = 1.2, fadeOutSeconds = 1.2) => {
  for (let index = list.length - 1; index >= 0; index -= 1) {
    const member = list[index]
    if (member.dying) {
      member.fade -= dt / fadeOutSeconds
      if (member.fade <= 0) {
        list[index] = list[list.length - 1]
        list.pop()
      }
    } else if (member.fade < 1) {
      member.fade = Math.min(1, member.fade + dt / fadeInSeconds)
    }
  }
}

export interface MotionParams {
  intensity: number
  speed: number
  windDirection: number
  windStrength: number
  spread: number
  size: number
  color: Rgb
}

export const readMotionParams = (config: CanvasProgramConfig, fallbackColor = '#ffffff'): MotionParams => ({
  intensity: numberConfig(config, 'intensity', 0.5, 0, 1),
  speed: numberConfig(config, 'speed', 1, 0.1, 3),
  windDirection: numberConfig(config, 'windDirection', 90, 0, 360),
  windStrength: numberConfig(config, 'windStrength', 0, 0, 1),
  spread: numberConfig(config, 'spread', 0.5, 0, 1),
  size: numberConfig(config, 'size', 1, 0.2, 3),
  color: parseHexColor(config.color, fallbackColor),
})

/** Unit vector from the angle convention used by the inspector (0 = right, 90 = down). */
export const directionVector = (degrees: number) => {
  const radians = degrees * Math.PI / 180
  return { x: Math.cos(radians), y: Math.sin(radians) }
}

/** Reset transform/alpha/composite state between draw passes. */
export const resetContext = (ctx: CanvasRenderingContext2D) => {
  ctx.setTransform(1, 0, 0, 1, 0, 0)
  ctx.globalAlpha = 1
  ctx.globalCompositeOperation = 'source-over'
}

/** Draw a centered sprite with rotation, optional per-axis scale (3D flip) and alpha. */
export const drawSprite = (
  ctx: CanvasRenderingContext2D,
  sprite: CanvasImageSource,
  x: number,
  y: number,
  width: number,
  height: number,
  rotation: number,
  alpha: number,
  scaleX = 1,
  scaleY = 1,
) => {
  if (alpha <= 0.003) return
  const cos = Math.cos(rotation)
  const sin = Math.sin(rotation)
  ctx.globalAlpha = alpha > 1 ? 1 : alpha
  ctx.setTransform(cos * scaleX, sin * scaleX, -sin * scaleY, cos * scaleY, x, y)
  ctx.drawImage(sprite, -width / 2, -height / 2, width, height)
}
