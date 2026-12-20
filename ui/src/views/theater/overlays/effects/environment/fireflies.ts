import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'environment.fireflies', name: '萤火虫', description: '悬停与游走交替、成对闪烁的萤火虫。', category: 'environment', color: '#dfff70',
  program: 'fireflies',
  defaults: { intensity: 0.42, speed: 0.45, windDirection: 20, windStrength: 0.08, spread: 0.95 },
  sizeControl: { min: 0.5, max: 2.5 }, controls: { windDirection: false, windStrength: false }, defaultOpacity: 0.92, defaultBlendMode: 'screen',
})
