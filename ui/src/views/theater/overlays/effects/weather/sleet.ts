import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'weather.sleet', name: '雨夹雪', description: '冰冷雨线与湿重雪团混合落下。', category: 'weather', color: '#d8efff',
  program: 'precipitation', variant: 'sleet',
  defaults: { intensity: 0.7, speed: 1, windDirection: 120, windStrength: 0.25, spread: 0.22 },
  defaultOpacity: 0.82,
})
