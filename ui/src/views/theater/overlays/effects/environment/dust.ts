import { createParticleSceneOverlayEffect } from '../shared/particle-effect'

export default createParticleSceneOverlayEffect({
  id: 'environment.dust', name: '浮尘', description: '光线中缓慢漂浮的细尘，偶有微光闪烁。', category: 'environment', color: '#d8c49a',
  program: 'floaters', variant: 'dust',
  defaults: { intensity: 0.35, speed: 0.45, windDirection: 25, windStrength: 0.12, spread: 0.75 },
  sizeControl: { min: 0.5, max: 2 }, defaultOpacity: 0.58,
})
