import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'weather.storm', name: '风暴雨幕', description: '强风裹挟的倾斜雨幕，阵风成片扫过画面。', category: 'weather', color: '#8abce8',
  program: 'precipitation', variant: 'storm',
  defaults: { intensity: 0.95, speed: 1.35, windDirection: 150, windStrength: 0.6, spread: 0.12 },
  defaultOpacity: 0.92,
})
