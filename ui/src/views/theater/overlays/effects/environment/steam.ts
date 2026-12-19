import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'environment.steam', name: '蒸汽', description: '快速上升并逐渐消散的白色蒸汽。', category: 'environment', color: '#e6eeee',
  program: 'smoke', variant: 'steam',
  defaults: { intensity: 0.5, speed: 0.8, windDirection: 300, windStrength: 0.16, spread: 0.78 },
  defaultOpacity: 0.6, defaultBlendMode: 'screen',
})
