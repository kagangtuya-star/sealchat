import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'weather.blizzard', name: '暴雪', description: '横向狂风中拉成细线的雪粒与白茫茫的雪雾。', category: 'weather', color: '#eef8ff',
  program: 'snow', variant: 'blizzard',
  defaults: { intensity: 1, speed: 1.4, windDirection: 165, windStrength: 0.7, spread: 0.4 },
  defaultOpacity: 0.94,
})
