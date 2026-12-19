import { createColorSceneOverlayEffect } from '../shared/color-effect'

export default createColorSceneOverlayEffect({
  id: 'lighting.moonless', name: '无月夜', description: '近乎全黑的无月夜，仅画面中央保留可辨细节。', color: '#07101d', secondaryColor: '#010308',
  rig: 'moonless', defaultOpacity: 0.68, defaultBlendMode: 'multiply',
})
