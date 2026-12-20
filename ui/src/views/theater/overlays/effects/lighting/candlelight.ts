import { createColorSceneOverlayEffect } from '../shared/color-effect'

export default createColorSceneOverlayEffect({
  id: 'lighting.candlelight', name: '烛光', description: '近处一点烛火的小范围暖光，偶尔轻微跳动。', color: '#f2b35f', secondaryColor: '#6f3b27',
  rig: 'candlelight', light: { x: 50, y: 78 }, flicker: 0.45, defaultOpacity: 0.32, defaultBlendMode: 'soft-light',
})
