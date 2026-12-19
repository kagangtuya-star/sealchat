import { createColorSceneOverlayEffect } from '../shared/color-effect'

export default createColorSceneOverlayEffect({
  id: 'lighting.twilight', name: '暮色', description: '深蓝天顶与地平线上残留的紫红余光。', color: '#4f518c', secondaryColor: '#9b5f85',
  rig: 'twilight', light: { x: 50, y: 72 }, defaultOpacity: 0.42, defaultBlendMode: 'soft-light',
})
