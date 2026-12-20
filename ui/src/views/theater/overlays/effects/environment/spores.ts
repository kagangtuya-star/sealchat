import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'environment.spores', name: '孢子', description: '成簇缓慢漂浮、略带湿气的微绿孢子。', category: 'environment', color: '#9fbf72',
  program: 'floaters', variant: 'spores',
  defaults: { intensity: 0.45, speed: 0.42, windDirection: 10, windStrength: 0.12, spread: 0.88 },
  defaultOpacity: 0.72,
})
