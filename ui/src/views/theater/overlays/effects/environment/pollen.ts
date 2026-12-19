import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'environment.pollen', name: '花粉 / 光尘', description: '在光中发亮、缓慢漂浮的金色花粉。', category: 'environment', color: '#f8e58c',
  program: 'floaters', variant: 'pollen',
  defaults: { intensity: 0.36, speed: 0.4, windDirection: 20, windStrength: 0.1, spread: 0.9 },
  defaultOpacity: 0.76, defaultBlendMode: 'screen',
})
