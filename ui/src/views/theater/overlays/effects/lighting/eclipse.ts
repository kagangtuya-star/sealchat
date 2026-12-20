import { createColorSceneOverlayEffect } from '../shared/color-effect'

export default createColorSceneOverlayEffect({
  id: 'lighting.eclipse', name: '日蚀', description: '日冕环绕的暗日与压抑的铜黑天色。', color: '#5b493f', secondaryColor: '#11131a',
  rig: 'eclipse', light: { x: 62, y: 18 }, defaultOpacity: 0.62, defaultBlendMode: 'multiply',
})
