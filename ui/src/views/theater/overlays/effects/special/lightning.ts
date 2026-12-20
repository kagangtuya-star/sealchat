import type { SceneOverlayEffectDefinition } from '../../scene-overlay-types'
import { colorParam, numberParam } from '../effect-helpers'

// Round down to the control step for the renderer's 1.2 s minimum interval.
const maxFrequency = 0.83

export default {
  id: 'special.lightning',
  name: '闪电',
  description: '云层中的预闪、主闪与随机回闪，伴随余辉与远处电光。每组闪电随机触发，间隔至少 1.2 秒。',
  category: 'special',
  defaultParams: { strength: 0.85, frequency: 0.2, color: '#e8f4ff' },
  controls: [
    { type: 'number', key: 'strength', label: '亮度', min: 0.05, max: 1, step: 0.05 },
    { type: 'number', key: 'frequency', label: '目标频率', min: 0.03, max: maxFrequency, step: 0.01, suffix: '组/秒' },
    { type: 'color', key: 'color', label: '颜色' },
  ],
  defaultBlendMode: 'screen',
  buildRenderDescriptor(params) {
    return {
      renderer: 'canvas',
      config: {
        program: 'flash',
        variant: 'lightning',
        color: colorParam(params, 'color', '#e8f4ff'),
        strength: numberParam(params, 'strength', 0.85, 0.05, 1),
        frequency: numberParam(params, 'frequency', 0.2, 0.03, maxFrequency),
      },
    }
  },
} satisfies SceneOverlayEffectDefinition
