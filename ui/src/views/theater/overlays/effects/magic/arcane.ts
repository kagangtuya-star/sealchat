import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'magic.arcane', name: '奥术粒子', description: '缓慢旋进的奥术轨道、刻度光环与弧形拖尾。', category: 'magic', color: '#725cff',
  program: 'magic.arcane',
  defaults: { intensity: 0.62, speed: 1, windDirection: 45, windStrength: 0.2, spread: 0.78 },
  defaultOpacity: 0.9, defaultBlendMode: 'screen',
})
