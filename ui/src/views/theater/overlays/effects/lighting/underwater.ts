import { createColorSceneOverlayEffect } from '../shared/color-effect'

export default createColorSceneOverlayEffect({
  id: 'lighting.underwater', name: '水下色调', description: '自水面摇曳射下的光束与流动的焦散光纹。', color: '#167c91', secondaryColor: '#073b5a',
  rig: 'underwater', defaultOpacity: 0.5, defaultBlendMode: 'soft-light',
})
