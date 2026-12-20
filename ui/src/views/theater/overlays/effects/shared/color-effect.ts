import type { StageSceneOverlayBlendMode } from '../../../shared/stage-types'
import type { SceneOverlayControl, SceneOverlayEffectDefinition } from '../../scene-overlay-types'
import { colorParam, numberParam } from '../effect-helpers'

/** Light rigs implemented by the canvas `lighting` program. */
export type LightingRig =
  | 'dawn' | 'sunrise' | 'warm-day' | 'overcast' | 'dusk' | 'sunset' | 'twilight' | 'night'
  | 'moonlight' | 'moonless' | 'eclipse' | 'firelight' | 'candlelight' | 'underwater' | 'dream'
  | 'blood-moon' | 'toxic' | 'cold'

interface ColorEffectSpec {
  id: string
  name: string
  description: string
  color: string
  secondaryColor?: string
  /** Light rig; without one the effect stays a flat colour wash (`color` renderer). */
  rig?: LightingRig
  /** Default key-light position in percent of the stage; enables the position controls. */
  light?: { x: number, y: number }
  /** Default flame flicker amount; enables the flicker control. */
  flicker?: number
  defaultOpacity: number
  defaultBlendMode: StageSceneOverlayBlendMode
}

export const createColorSceneOverlayEffect = (spec: ColorEffectSpec): SceneOverlayEffectDefinition => {
  const controls: SceneOverlayControl[] = [
    { type: 'color', key: 'color', label: '主色' },
    ...(spec.secondaryColor ? [{ type: 'color' as const, key: 'secondaryColor', label: '辅色' }] : []),
  ]
  if (spec.light) {
    controls.push(
      { type: 'number', key: 'lightX', label: '光源横向', min: -20, max: 120, step: 1, suffix: '%' },
      { type: 'number', key: 'lightY', label: '光源纵向', min: -20, max: 120, step: 1, suffix: '%' },
    )
  }
  if (spec.flicker !== undefined) controls.push({ type: 'number', key: 'flicker', label: '摇曳', min: 0, max: 1, step: 0.05 })
  return {
    id: spec.id,
    name: spec.name,
    description: spec.description,
    category: 'lighting',
    defaultParams: {
      color: spec.color,
      ...(spec.secondaryColor ? { secondaryColor: spec.secondaryColor } : {}),
      ...(spec.light ? { lightX: spec.light.x, lightY: spec.light.y } : {}),
      ...(spec.flicker !== undefined ? { flicker: spec.flicker } : {}),
    },
    controls,
    defaultOpacity: spec.defaultOpacity,
    defaultBlendMode: spec.defaultBlendMode,
    buildRenderDescriptor(params, _context, binding) {
      const color = colorParam(params, 'color', spec.color)
      if (!spec.rig) {
        return { renderer: 'color', config: { mode: 'solid', color, secondaryColor: color } }
      }
      return {
        renderer: 'canvas',
        config: {
          program: 'lighting',
          rig: spec.rig,
          // The light map is shaped for the blend mode it will be composited with.
          blend: binding.blendMode,
          color,
          ...(spec.secondaryColor ? { secondaryColor: colorParam(params, 'secondaryColor', spec.secondaryColor) } : {}),
          lightX: numberParam(params, 'lightX', spec.light?.x ?? 50, -20, 120),
          lightY: numberParam(params, 'lightY', spec.light?.y ?? 10, -20, 120),
          flicker: numberParam(params, 'flicker', spec.flicker ?? 0.6, 0, 1),
        },
      }
    },
  }
}
