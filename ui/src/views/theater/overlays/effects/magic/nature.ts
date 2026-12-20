import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'magic.nature', name: '自然灵光', description: '生长的藤蔓与叶芽灵光，螺旋飘升的种子。', category: 'magic', color: '#77d96a',
  program: 'magic.nature',
  defaults: { intensity: 0.48, speed: 0.55, windDirection: 20, windStrength: 0.12, spread: 0.82 },
  defaultOpacity: 0.82, defaultBlendMode: 'screen',
})
