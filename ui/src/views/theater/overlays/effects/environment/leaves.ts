import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'environment.leaves', name: '落叶', description: '翻转滑翔、具有真实叶形的绿色落叶。', category: 'environment', color: '#769447',
  program: 'foliage', variant: 'leaves',
  defaults: { intensity: 0.48, speed: 0.75, windDirection: 160, windStrength: 0.35, spread: 0.5 },
  defaultOpacity: 0.82,
})
