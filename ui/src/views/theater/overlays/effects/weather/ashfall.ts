import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'weather.ashfall', name: '火山灰', description: '翻转飘落的火山灰片与昏黄灰霾，偶见残余火光。', category: 'weather', color: '#77726f',
  program: 'ash', variant: 'ashfall',
  defaults: { intensity: 0.65, speed: 0.8, windDirection: 145, windStrength: 0.35, spread: 0.6 },
  defaultOpacity: 0.72,
})
