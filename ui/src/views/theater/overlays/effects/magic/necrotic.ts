import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'magic.necrotic', name: '死灵粒子', description: '摇曳的幽绿冥火、拖尾游魂与贴地阴霾。', category: 'magic', color: '#63b86a',
  program: 'magic.necrotic',
  defaults: { intensity: 0.58, speed: 0.7, windDirection: 300, windStrength: 0.15, spread: 0.8 },
  defaultOpacity: 0.82, defaultBlendMode: 'screen',
})
