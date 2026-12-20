import {
  SCREEN_BOARD_FRAME_MAX_HEIGHT,
  SCREEN_BOARD_FRAME_MIN_HEIGHT,
  SCREEN_BOARD_FRAME_WIDTH,
  type ScreenBoardFrame,
} from './types'

export interface ScreenFrameFit {
  /** Device-independent CSS pixels per logical unit. */
  scale: number
  /** CSS pixel offset of the frame's top-left corner inside the viewport. */
  offsetX: number
  offsetY: number
  /** Rendered frame size in CSS pixels. */
  width: number
  height: number
  /** True when the frame leaves empty bands around it. */
  letterboxed: boolean
  /** Quickdraw camera that renders the frame at this fit (screen = (page + cam) * z). */
  camera: { x: number; y: number; z: number }
}

/** The logical frame a presenter shares: fixed width, their aspect ratio. */
export function frameForViewport(width: number, height: number): ScreenBoardFrame {
  const w = Number.isFinite(width) && width > 0 ? width : 16
  const h = Number.isFinite(height) && height > 0 ? height : 9
  const frameHeight = Math.round((SCREEN_BOARD_FRAME_WIDTH * h) / w)
  return {
    width: SCREEN_BOARD_FRAME_WIDTH,
    height: Math.min(SCREEN_BOARD_FRAME_MAX_HEIGHT, Math.max(SCREEN_BOARD_FRAME_MIN_HEIGHT, frameHeight)),
  }
}

/**
 * Fit the logical frame into a viewport (contain + centre). The result only
 * depends on the viewport, never on device pixel ratio: Quickdraw scales its
 * backing store by DPR itself.
 */
export function fitScreenFrame(frame: ScreenBoardFrame, viewportWidth: number, viewportHeight: number): ScreenFrameFit {
  const fw = frame.width > 0 ? frame.width : SCREEN_BOARD_FRAME_WIDTH
  const fh = frame.height > 0 ? frame.height : Math.round(fw * 9 / 16)
  const vw = Math.max(1, viewportWidth)
  const vh = Math.max(1, viewportHeight)
  const scale = Math.min(vw / fw, vh / fh)
  const width = fw * scale
  const height = fh * scale
  const offsetX = (vw - width) / 2
  const offsetY = (vh - height) / 2
  return {
    scale,
    offsetX,
    offsetY,
    width,
    height,
    letterboxed: offsetX >= 1 || offsetY >= 1,
    camera: { x: offsetX / scale, y: offsetY / scale, z: scale },
  }
}

export function sameCamera(a: { x: number; y: number; z: number }, b: { x: number; y: number; z: number }): boolean {
  return Math.abs(a.x - b.x) < 1e-3 && Math.abs(a.y - b.y) < 1e-3 && Math.abs(a.z - b.z) < 1e-6
}

/** Keep Quickdraw's uniform camera, then stretch its entire editing surface
 * (including selection handles and the text editor) to the viewport. */
export function screenSurface(frame: ScreenBoardFrame, width: number, height: number) {
  const fit = fitScreenFrame(frame, width, height)
  return {
    camera: { x: 0, y: 0, z: fit.scale },
    style: {
      width: `${fit.width}px`,
      height: `${fit.height}px`,
      transformOrigin: '0 0',
      transform: frame.contain ? `translate(${fit.offsetX}px, ${fit.offsetY}px)` : `scale(${width / fit.width}, ${height / fit.height})`,
    },
  }
}
