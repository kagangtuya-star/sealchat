import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'environment.bubbles', name: '水下气泡', description: '带高光与折射边缘、摇摆上浮的气泡。', category: 'environment', color: '#bdefff',
  program: 'bubbles',
  defaults: { intensity: 0.48, speed: 0.65, windDirection: 0, windStrength: 0.08, spread: 0.38 },
  defaultOpacity: 0.76, defaultBlendMode: 'screen',
})
