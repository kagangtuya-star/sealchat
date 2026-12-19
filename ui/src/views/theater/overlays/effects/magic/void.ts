import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'magic.void', name: '虚空微粒', description: '螺旋坠入暗色奇点的碎屑，伴随空间错位闪烁。', category: 'magic', color: '#4b2678',
  program: 'magic.void',
  defaults: { intensity: 0.55, speed: 0.75, windDirection: 30, windStrength: 0.28, spread: 0.96 },
  defaultOpacity: 0.86, defaultBlendMode: 'normal',
})
