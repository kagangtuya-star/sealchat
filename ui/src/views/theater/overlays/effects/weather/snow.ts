import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'weather.snow', name: '飘雪', description: '大小不一的雪花与雪团随风翻飞，远近分层。', category: 'weather', color: '#ffffff',
  program: 'snow', variant: 'normal',
  defaults: { intensity: 0.62, speed: 0.9, windDirection: 135, windStrength: 0.25, spread: 0.48 },
  sizeControl: { min: 0.4, max: 2.5 }, defaultOpacity: 0.9,
})
