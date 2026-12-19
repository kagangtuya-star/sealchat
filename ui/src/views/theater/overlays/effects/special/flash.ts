import type { SceneOverlayEffectDefinition } from '../../scene-overlay-types'
import { colorParam, numberParam } from '../effect-helpers'

export default {
  id: 'special.flash',
  name: '强光闪烁',
  description: '低频强光：瞬间亮起后自然衰减，并留下短暂的残光。',
  category: 'special',
  defaultParams: { strength: 1, frequency: 0.08, color: '#fffbea' },
  controls: [
    { type: 'number', key: 'strength', label: '亮度', min: 0.05, max: 1, step: 0.05 },
    { type: 'number', key: 'frequency', label: '频率', min: 0.03, max: 1, step: 0.01, suffix: '次/秒' },
    { type: 'color', key: 'color', label: '颜色' },
  ],
  defaultBlendMode: 'screen',
  buildRenderDescriptor(params) {
    return {
      renderer: 'canvas',
      config: {
        program: 'flash',
        variant: 'flash',
        color: colorParam(params, 'color', '#fffbea'),
        strength: numberParam(params, 'strength', 1, 0.05, 1),
        frequency: numberParam(params, 'frequency', 0.08, 0.03, 1),
      },
    }
  },
} satisfies SceneOverlayEffectDefinition
