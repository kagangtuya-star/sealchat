import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'weather.hail', name: '冰雹', description: '快速坠落、带运动模糊的冰粒，偶有大颗冰雹。', category: 'weather', color: '#f2fbff',
  program: 'precipitation', variant: 'hail',
  defaults: { intensity: 0.6, speed: 1.1, windDirection: 105, windStrength: 0.12, spread: 0.08 },
  defaultOpacity: 0.9,
})
