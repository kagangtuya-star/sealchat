import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'weather.fog', name: '浓雾', description: '多尺度噪声构成的连续浓雾，团块缓慢翻涌漂移。', category: 'weather', color: '#cbd5d8',
  program: 'fog', variant: 'fog',
  defaults: { intensity: 0.72, speed: 0.35, windDirection: 15, windStrength: 0.16, spread: 0.72 },
  controls: { spread: false }, defaultOpacity: 0.58,
})
