import { createColorSceneOverlayEffect } from '../shared/color-effect'

export default createColorSceneOverlayEffect({
  id: 'lighting.cold', name: '冷蓝色调', description: '自左上方洒下的清冷蓝光，暗部偏深蓝。', color: '#507ba1', secondaryColor: '#182d4c',
  rig: 'cold', defaultOpacity: 0.38, defaultBlendMode: 'soft-light',
})
