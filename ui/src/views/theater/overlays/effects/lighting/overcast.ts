import { createColorSceneOverlayEffect } from '../shared/color-effect'

export default createColorSceneOverlayEffect({
  id: 'lighting.overcast', name: '阴天', description: '无方向的漫射天光，上亮下暗、低饱和。', color: '#73828c', secondaryColor: '#a4adb1',
  rig: 'overcast', defaultOpacity: 0.35, defaultBlendMode: 'multiply',
})
