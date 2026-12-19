import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'magic.motes', name: '魔法微粒', description: '柔和呼吸闪烁的魔法光点与远景光斑。', category: 'magic', color: '#9d8cff',
  program: 'magic.motes',
  defaults: { intensity: 0.5, speed: 0.55, windDirection: 20, windStrength: 0.1, spread: 0.9 },
  defaultOpacity: 0.84, defaultBlendMode: 'screen',
})
