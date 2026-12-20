import { createColorSceneOverlayEffect } from '../shared/color-effect'

export default createColorSceneOverlayEffect({
  id: 'lighting.night', name: '夜间', description: '深蓝夜色，上方保留天光、四周逐渐沉入黑暗。', color: '#102b58', secondaryColor: '#050b1c',
  rig: 'night', defaultOpacity: 0.58, defaultBlendMode: 'multiply',
})
