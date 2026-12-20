import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'weather.drizzle', name: '毛毛雨', description: '极细短的雨丝伴随潮湿薄雾，缓慢斜飘。', category: 'weather', color: '#c9e4f5',
  program: 'precipitation', variant: 'drizzle',
  defaults: { intensity: 0.38, speed: 0.7, windDirection: 100, windStrength: 0.1, spread: 0.45 },
  defaultOpacity: 0.58,
})
