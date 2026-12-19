import type { StageSceneOverlayBlendMode, StageSceneOverlayParams } from '../../../shared/stage-types'
import type { SceneOverlayCategory, SceneOverlayEffectDefinition } from '../../scene-overlay-types'
import { colorParam, numberParam } from '../effect-helpers'
import { particleMotionControls, type ParticleMotionControlOverrides } from './particle-controls'
import { normalizeParticleMotionParams, type ParticleMotionDefaults } from './particle-motion'

interface ParticleEffectSpec {
  id: string
  name: string
  description: string
  category: Extract<SceneOverlayCategory, 'weather' | 'environment' | 'magic'>
  color: string
  /** Canvas program id (see `canvas/programs/index.ts`). */
  program: string
  /** Program variant; each program interprets its own variants. */
  variant?: string
  sizeControl?: { min: number, max: number }
  defaults: ParticleMotionDefaults
  controls?: ParticleMotionControlOverrides
  defaultOpacity?: number
  defaultBlendMode?: StageSceneOverlayBlendMode
}

/**
 * Builds a weather / environment / magic effect rendered by a procedural canvas program.
 * The public parameters (intensity, speed, windDirection, windStrength, spread, size,
 * color and the legacy `wind`) keep their names, ranges and meaning; the program
 * decides how they shape its own motion model.
 */
export const createParticleSceneOverlayEffect = (spec: ParticleEffectSpec): SceneOverlayEffectDefinition => ({
  id: spec.id,
  name: spec.name,
  description: spec.description,
  category: spec.category,
  defaultParams: { ...spec.defaults, ...(spec.sizeControl ? { size: 1 } : {}), color: spec.color },
  controls: [
    ...particleMotionControls(spec.controls),
    ...(spec.sizeControl ? [{ type: 'number' as const, key: 'size', label: '大小', min: spec.sizeControl.min, max: spec.sizeControl.max, step: 0.1 }] : []),
    { type: 'color', key: 'color', label: '颜色' },
  ],
  defaultOpacity: spec.defaultOpacity ?? 0.8,
  defaultBlendMode: spec.defaultBlendMode,
  buildRenderDescriptor(params: StageSceneOverlayParams) {
    const motion = normalizeParticleMotionParams(params, spec.defaults)
    return {
      renderer: 'canvas',
      config: {
        program: spec.program,
        ...(spec.variant ? { variant: spec.variant } : {}),
        ...motion,
        size: spec.sizeControl ? numberParam(params, 'size', 1, spec.sizeControl.min, spec.sizeControl.max) : 1,
        color: colorParam(params, 'color', spec.color),
      },
    }
  },
})
