import type { SceneOverlayEffectDefinition } from '../../scene-overlay-types'
import { numberParam } from '../effect-helpers'

export default {
  id: 'special.blackout',
  name: '瞬间黑暗',
  description: '黑暗从四周带着烟状边缘向内吞没画面，完全遮蔽后再退去。',
  category: 'special',
  defaultParams: { strength: 0.92, frequency: 0.12 },
  controls: [
    { type: 'number', key: 'strength', label: '强度', min: 0.05, max: 1, step: 0.05 },
    { type: 'number', key: 'frequency', label: '频率', min: 0.03, max: 1, step: 0.01, suffix: '次/秒' },
  ],
  defaultBlendMode: 'multiply',
  buildRenderDescriptor(params) {
    return {
      renderer: 'canvas',
      config: {
        program: 'pulse',
        variant: 'blackout',
        strength: numberParam(params, 'strength', 0.92, 0.05, 1),
        frequency: numberParam(params, 'frequency', 0.12, 0.03, 1),
      },
    }
  },
} satisfies SceneOverlayEffectDefinition
