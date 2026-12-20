import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'weather.rain.light', name: '小雨', description: '稀疏细长的雨丝分远近层次落下，远处雨幕淡而柔。', category: 'weather', color: '#b9dcff',
  program: 'precipitation', variant: 'light',
  defaults: { intensity: 0.45, speed: 1, windDirection: 100, windStrength: 0.08, spread: 0.04 },
  controls: { windStrength: { max: 0.8 } }, defaultOpacity: 0.72,
})
