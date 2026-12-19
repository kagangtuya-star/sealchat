import { createColorSceneOverlayEffect } from '../shared/color-effect'

export default createColorSceneOverlayEffect({
  id: 'lighting.dawn', name: '黎明', description: '冷灰蓝的天光，地平线一侧开始泛起暖色。', color: '#8aa5bd', secondaryColor: '#d4a581',
  rig: 'dawn', light: { x: 80, y: 72 }, defaultOpacity: 0.3, defaultBlendMode: 'soft-light',
})
