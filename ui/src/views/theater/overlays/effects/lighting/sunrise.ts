import { createColorSceneOverlayEffect } from '../shared/color-effect'

export default createColorSceneOverlayEffect({
  id: 'lighting.sunrise', name: '朝霞', description: '低角度朝阳从一侧照入，粉橙光晕与柔和光束。', color: '#f08a72', secondaryColor: '#ffd19a',
  rig: 'sunrise', light: { x: 22, y: 62 }, defaultOpacity: 0.34, defaultBlendMode: 'soft-light',
})
