import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'weather.mist', name: '薄雾', description: '贴地蔓延的稀薄雾气，缓慢流动、边缘柔和。', category: 'weather', color: '#dce6e8',
  program: 'fog', variant: 'mist',
  defaults: { intensity: 0.35, speed: 0.45, windDirection: 0, windStrength: 0.08, spread: 0.62 },
  controls: { spread: false }, defaultOpacity: 0.42,
})
