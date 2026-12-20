import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'environment.soot', name: '黑灰', description: '卷曲翻转、随风飘落的黑色灰烬。', category: 'environment', color: '#34383a',
  program: 'ash', variant: 'soot',
  defaults: { intensity: 0.46, speed: 0.65, windDirection: 155, windStrength: 0.28, spread: 0.62 },
  defaultOpacity: 0.62,
})
