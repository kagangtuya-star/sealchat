import { createColorSceneOverlayEffect } from '../shared/color-effect'

export default createColorSceneOverlayEffect({
  id: 'lighting.dusk', name: '黄昏', description: '低垂的暖橙余晖自一侧照入，背光侧沉入暗红。', color: '#b85f2c', secondaryColor: '#4a241f',
  rig: 'dusk', light: { x: 85, y: 60 }, defaultOpacity: 0.42, defaultBlendMode: 'soft-light',
})
