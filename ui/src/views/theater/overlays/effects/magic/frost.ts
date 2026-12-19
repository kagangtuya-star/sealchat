import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'magic.frost', name: '寒霜魔力', description: '闪烁的冰晶碎片，画面边缘缓慢生长霜花。', category: 'magic', color: '#a5e8ff',
  program: 'magic.frost',
  defaults: { intensity: 0.56, speed: 0.65, windDirection: 160, windStrength: 0.25, spread: 0.72 },
  defaultOpacity: 0.88, defaultBlendMode: 'screen',
})
