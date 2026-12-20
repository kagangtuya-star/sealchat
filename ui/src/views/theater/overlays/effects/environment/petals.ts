import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'environment.petals', name: '花瓣', description: '轻柔旋转、正反面交替的花瓣。', category: 'environment', color: '#f2a7bd',
  program: 'foliage', variant: 'petals',
  defaults: { intensity: 0.48, speed: 0.65, windDirection: 150, windStrength: 0.25, spread: 0.68 },
  defaultOpacity: 0.86,
})
