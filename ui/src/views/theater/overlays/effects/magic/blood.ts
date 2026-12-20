import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'magic.blood', name: '血色微粒', description: '自上方凝聚、坠落拉长的血珠与缓慢下沉的血雾。', category: 'magic', color: '#b51f32',
  program: 'magic.blood',
  defaults: { intensity: 0.55, speed: 0.7, windDirection: 130, windStrength: 0.12, spread: 0.5 },
  defaultOpacity: 0.86, defaultBlendMode: 'normal',
})
