import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'environment.feathers', name: '羽毛', description: '缓慢摆荡、盘旋下落的羽毛。', category: 'environment', color: '#f4f1e8',
  program: 'foliage', variant: 'feathers',
  defaults: { intensity: 0.34, speed: 0.5, windDirection: 145, windStrength: 0.28, spread: 0.82 },
  defaultOpacity: 0.78,
})
