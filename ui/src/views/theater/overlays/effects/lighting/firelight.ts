import { createColorSceneOverlayEffect } from '../shared/color-effect'

export default createColorSceneOverlayEffect({
  id: 'lighting.firelight', name: '火光', description: '自下方火源照亮场景，多频摇曳与远处暖色反光。', color: '#e65b20', secondaryColor: '#6b2015',
  rig: 'firelight', light: { x: 50, y: 96 }, flicker: 0.7, defaultOpacity: 0.46, defaultBlendMode: 'soft-light',
})
