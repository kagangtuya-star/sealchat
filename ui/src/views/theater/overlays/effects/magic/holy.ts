import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'magic.holy', name: '圣光粒子', description: '随风微斜的圣光光柱与其中上升的金白光尘。', category: 'magic', color: '#fff1a8',
  program: 'magic.holy',
  defaults: { intensity: 0.52, speed: 0.55, windDirection: 120, windStrength: 0.08, spread: 0.65 },
  defaultOpacity: 0.9, defaultBlendMode: 'screen',
})
