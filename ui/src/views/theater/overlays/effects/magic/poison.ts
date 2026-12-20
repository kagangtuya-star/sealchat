import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'magic.poison', name: '毒性微粒', description: '缓慢鼓胀的毒雾团与破裂成环的毒泡。', category: 'magic', color: '#85d32f',
  program: 'magic.poison',
  defaults: { intensity: 0.6, speed: 0.55, windDirection: 10, windStrength: 0.18, spread: 0.88 },
  defaultOpacity: 0.82, defaultBlendMode: 'screen',
})
