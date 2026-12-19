import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'environment.cinders', name: '焦屑', description: '外缘暗红发光、内芯焦黑的翻转燃烧碎屑。', category: 'environment', color: '#9d3e20',
  program: 'fire', variant: 'cinders',
  defaults: { intensity: 0.48, speed: 0.75, windDirection: 315, windStrength: 0.22, spread: 0.55 },
  defaultOpacity: 0.76, defaultBlendMode: 'screen',
})
