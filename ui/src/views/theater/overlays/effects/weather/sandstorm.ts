import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'weather.sandstorm', name: '沙尘暴', description: '随阵风起伏的沙尘帘幕与贴地跳跃的沙粒。', category: 'weather', color: '#c49a58',
  program: 'sandstorm',
  defaults: { intensity: 0.9, speed: 1.1, windDirection: 180, windStrength: 0.8, spread: 0.55 },
  sizeControl: { min: 0.5, max: 2 }, defaultOpacity: 0.78,
})
