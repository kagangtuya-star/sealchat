import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'environment.sparks', name: '火星', description: '迸射后受重力回落的明亮火星，带短拖尾。', category: 'environment', color: '#ffd25a',
  program: 'fire', variant: 'sparks',
  defaults: { intensity: 0.48, speed: 1.1, windDirection: 320, windStrength: 0.2, spread: 0.65 },
  defaultOpacity: 0.92, defaultBlendMode: 'screen',
})
