import { createColorSceneOverlayEffect } from '../shared/color-effect'

export default createColorSceneOverlayEffect({
  id: 'lighting.warm-day', name: '暖昼', description: '高处斜射的温暖日光，明暗方向清晰。', color: '#ffe1a3', rig: 'warm-day',
  light: { x: 30, y: -5 }, defaultOpacity: 0.2, defaultBlendMode: 'soft-light',
})
