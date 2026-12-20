import { createColorSceneOverlayEffect } from '../shared/color-effect'

export default createColorSceneOverlayEffect({
  id: 'lighting.toxic', name: '毒绿色调', description: '自下方泛起的病态绿光，斑驳污浊的空气缓慢蠕动。', color: '#5d8f35', secondaryColor: '#183b27',
  rig: 'toxic', defaultOpacity: 0.44, defaultBlendMode: 'soft-light',
})
