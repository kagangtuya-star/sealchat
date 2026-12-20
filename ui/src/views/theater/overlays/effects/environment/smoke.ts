import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'environment.smoke', name: '烟尘', description: '翻滚上升、随风扩散的烟团。', category: 'environment', color: '#6f7478',
  program: 'smoke', variant: 'smoke',
  defaults: { intensity: 0.5, speed: 0.6, windDirection: 280, windStrength: 0.2, spread: 0.72 },
  defaultOpacity: 0.64,
})
