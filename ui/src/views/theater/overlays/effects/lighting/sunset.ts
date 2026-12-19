import { createColorSceneOverlayEffect } from '../shared/color-effect'

export default createColorSceneOverlayEffect({
  id: 'lighting.sunset', name: '夕阳', description: '浓郁的夕阳光源与放射状光束，暗部偏紫红。', color: '#e36d32', secondaryColor: '#7c3041',
  rig: 'sunset', light: { x: 78, y: 58 }, defaultOpacity: 0.4, defaultBlendMode: 'soft-light',
})
