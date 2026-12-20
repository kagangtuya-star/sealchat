import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'environment.autumn-leaves', name: '秋叶', description: '枫叶、橡叶等多种秋叶翻飞飘落。', category: 'environment', color: '#c85d2b',
  program: 'foliage', variant: 'autumn',
  defaults: { intensity: 0.5, speed: 0.8, windDirection: 155, windStrength: 0.42, spread: 0.58 },
  defaultOpacity: 0.86,
})
