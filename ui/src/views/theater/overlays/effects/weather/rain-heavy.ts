import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'weather.rain.heavy', name: '暴雨', description: '密集长雨线、成片雨帘与低处水雾，阵风推动雨幕摆动。', category: 'weather', color: '#9fcfff',
  program: 'precipitation', variant: 'heavy',
  defaults: { intensity: 0.85, speed: 1.2, windDirection: 110, windStrength: 0.25, spread: 0.08 },
  controls: { windStrength: { max: 0.9 } }, defaultOpacity: 0.9,
})
