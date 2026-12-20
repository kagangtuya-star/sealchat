import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'magic.psychic', name: '精神波动微粒', description: '波场驱动的粉紫光点与色散涟漪。', category: 'magic', color: '#e45cff',
  program: 'magic.psychic',
  defaults: { intensity: 0.55, speed: 0.9, windDirection: 210, windStrength: 0.3, spread: 1 },
  defaultOpacity: 0.88, defaultBlendMode: 'screen',
})
