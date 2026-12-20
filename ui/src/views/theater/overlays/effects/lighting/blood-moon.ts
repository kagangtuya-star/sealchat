import { createColorSceneOverlayEffect } from '../shared/color-effect'

export default createColorSceneOverlayEffect({
  id: 'lighting.blood-moon', name: '血月', description: '高悬的血月光源，暗红压迫的夜色与深重暗角。', color: '#8f1d2c', secondaryColor: '#26070c',
  rig: 'blood-moon', light: { x: 70, y: 14 }, defaultOpacity: 0.55, defaultBlendMode: 'soft-light',
})
