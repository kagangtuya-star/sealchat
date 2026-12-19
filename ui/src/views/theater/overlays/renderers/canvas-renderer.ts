import type { SceneOverlayRenderer } from '../scene-overlay-types'

type CanvasEngineModule = typeof import('../canvas/canvas-engine')

let enginePromise: Promise<CanvasEngineModule> | null = null

const loadEngine = () => {
  if (!enginePromise) {
    enginePromise = import('../canvas/canvas-engine').catch((error) => {
      enginePromise = null
      throw error
    })
  }
  return enginePromise
}

/**
 * Procedural Canvas 2D renderer for the built-in scene effects. The engine and all
 * effect programs live in one lazily loaded chunk so the theater page does not pay for
 * them until a scene actually uses an effect.
 */
export const canvasSceneOverlayRenderer: SceneOverlayRenderer = {
  type: 'canvas',
  async mount(host, config, context) {
    const engine = await loadEngine()
    return engine.mountCanvasProgram(host, config, context)
  },
}
