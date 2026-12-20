import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'weather.snow.light', name: '小雪', description: '稀疏的六角雪花摇曳飘落，近景有虚化雪片。', category: 'weather', color: '#ffffff',
  program: 'snow', variant: 'light',
  defaults: { intensity: 0.4, speed: 0.7, windDirection: 120, windStrength: 0.14, spread: 0.4 },
  defaultOpacity: 0.82,
})
