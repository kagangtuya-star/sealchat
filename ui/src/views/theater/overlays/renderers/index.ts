import { registerSceneOverlayRenderer } from '../scene-overlay-registry'
import { canvasSceneOverlayRenderer } from './canvas-renderer'
import { colorSceneOverlayRenderer } from './color-renderer'
import { mediaSceneOverlayRenderer } from './media-renderer'
import { particlesSceneOverlayRenderer } from './particles-renderer'

let registered = false

export const registerBuiltInSceneOverlayRenderers = () => {
  if (registered) return
  registered = true
  registerSceneOverlayRenderer(canvasSceneOverlayRenderer)
  registerSceneOverlayRenderer(particlesSceneOverlayRenderer)
  registerSceneOverlayRenderer(colorSceneOverlayRenderer)
  registerSceneOverlayRenderer(mediaSceneOverlayRenderer)
}
