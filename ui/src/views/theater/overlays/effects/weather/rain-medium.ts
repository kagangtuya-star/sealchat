import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'weather.rain.medium', name: '中雨', description: '远中近三层雨线与随阵风起伏的雨幕。', category: 'weather', color: '#acd5ff',
  program: 'precipitation', variant: 'medium',
  defaults: { intensity: 0.65, speed: 1.05, windDirection: 105, windStrength: 0.15, spread: 0.06 },
  controls: { windStrength: { max: 0.85 } }, defaultOpacity: 0.82,
})
