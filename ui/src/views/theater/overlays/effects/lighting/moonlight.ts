import { createColorSceneOverlayEffect } from '../shared/color-effect'

export default createColorSceneOverlayEffect({
  id: 'lighting.moonlight', name: '月光', description: '高处斜照的银蓝月光与淡淡光束。', color: '#9ec7e8', secondaryColor: '#334d76',
  rig: 'moonlight', light: { x: 75, y: 8 }, defaultOpacity: 0.34, defaultBlendMode: 'soft-light',
})
