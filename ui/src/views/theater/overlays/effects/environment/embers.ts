import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'environment.embers', name: '余烬', description: '从下方升起、明暗呼吸的余烬，随热气流摇摆。', category: 'environment', color: '#ff6b1a',
  program: 'fire', variant: 'embers',
  defaults: { intensity: 0.55, speed: 0.85, windDirection: 300, windStrength: 0.15, spread: 0.42 },
  sizeControl: { min: 0.5, max: 2 }, defaultOpacity: 0.88, defaultBlendMode: 'screen',
})
