import type { StageObjectTransform } from '../shared/stage-types'
import { THEATER_EFFECT_DESIGN_HEIGHT, THEATER_EFFECT_DESIGN_WIDTH } from './theater-effect-types'

// Editor-only placement helpers over the existing StageObject.transform; anchors are
// never persisted, they only compute a centre position inside the 1920×1080 design stage.
export type TheaterEffectAnchor =
  | 'top-left' | 'top' | 'top-right'
  | 'left' | 'center' | 'right'
  | 'bottom-left' | 'bottom' | 'bottom-right'

export const theaterEffectAnchors: TheaterEffectAnchor[] = [
  'top-left', 'top', 'top-right',
  'left', 'center', 'right',
  'bottom-left', 'bottom', 'bottom-right',
]

export const theaterEffectAnchorLabels: Record<TheaterEffectAnchor, string> = {
  'top-left': '左上',
  top: '上方',
  'top-right': '右上',
  left: '左侧',
  center: '居中',
  right: '右侧',
  'bottom-left': '左下',
  bottom: '下方',
  'bottom-right': '右下',
}

export const DEFAULT_THEATER_EFFECT_FRAME = { x: 960, y: 540, width: 1600, height: 900 }

// Rendered size of the frame: the overlay applies scaleX/scaleY around the centre.
const visualSize = (transform: StageObjectTransform) => ({
  width: transform.width * Math.abs(transform.scaleX || 1),
  height: transform.height * Math.abs(transform.scaleY || 1),
})

const axis = (anchor: TheaterEffectAnchor) => ({
  column: anchor.endsWith('left') ? 0 : anchor.endsWith('right') ? 2 : 1,
  row: anchor.startsWith('top') ? 0 : anchor.startsWith('bottom') ? 2 : 1,
})

const axisPosition = (index: number, size: number, stage: number) => (
  index === 0 ? size / 2 : index === 2 ? stage - size / 2 : stage / 2
)

export const theaterEffectAnchorPosition = (transform: StageObjectTransform, anchor: TheaterEffectAnchor) => {
  const size = visualSize(transform)
  const { column, row } = axis(anchor)
  return {
    x: Math.round(axisPosition(column, size.width, THEATER_EFFECT_DESIGN_WIDTH)),
    y: Math.round(axisPosition(row, size.height, THEATER_EFFECT_DESIGN_HEIGHT)),
  }
}

// A full-stage frame satisfies every anchor at once; report it as centred.
const anchorMatchOrder: TheaterEffectAnchor[] = ['center', ...theaterEffectAnchors.filter((anchor) => anchor !== 'center')]

export const matchTheaterEffectAnchor = (transform: StageObjectTransform): TheaterEffectAnchor | null => (
  anchorMatchOrder.find((anchor) => {
    const position = theaterEffectAnchorPosition(transform, anchor)
    return Math.abs(position.x - transform.x) < 1 && Math.abs(position.y - transform.y) < 1
  }) ?? null
)

export type TheaterEffectFrameBox = Pick<StageObjectTransform, 'x' | 'y' | 'width' | 'height'>
export interface TheaterEffectFrameGuides { x: number | null, y: number | null }
/** Compass directions of the resize handles; `n` moves the top edge. */
export type TheaterEffectFrameHandle = 'n' | 's' | 'e' | 'w' | 'ne' | 'nw' | 'se' | 'sw'

export const THEATER_EFFECT_SNAP_DISTANCE = 12

export const snapTheaterEffectValue = (value: number, targets: number[], distance = THEATER_EFFECT_SNAP_DISTANCE) => {
  let result = value
  let nearest = distance
  for (const target of targets) {
    const gap = Math.abs(value - target)
    if (gap <= nearest) { nearest = gap; result = target }
  }
  return result
}

/** Moves one axis so that its centre or either edge lands on a stage line. */
const snapAxis = (center: number, size: number, stage: number, snap: number) => {
  let result = { center, guide: null as number | null }
  let nearest = snap
  for (const [offset, line] of [[0, stage / 2], [-size / 2, 0], [size / 2, stage]]) {
    const gap = Math.abs(center + offset - line)
    if (gap <= nearest) { nearest = gap; result = { center: line - offset, guide: line } }
  }
  return result
}

export const moveTheaterEffectFrame = (box: TheaterEffectFrameBox, x: number, y: number, snap: number) => {
  const horizontal = snapAxis(x, box.width, THEATER_EFFECT_DESIGN_WIDTH, snap)
  const vertical = snapAxis(y, box.height, THEATER_EFFECT_DESIGN_HEIGHT, snap)
  return {
    box: { ...box, x: horizontal.center, y: vertical.center },
    guides: { x: horizontal.guide, y: vertical.guide } as TheaterEffectFrameGuides,
  }
}

const resizeAxis = (center: number, size: number, side: -1 | 0 | 1, delta: number, minimum: number, stage: number, snap: number) => {
  if (!side) return { center, size, guide: null }
  const fixed = center - (side * size) / 2
  const raw = center + (side * size) / 2 + delta
  const edge = snapTheaterEffectValue(raw, [0, stage / 2, stage], snap)
  const next = Math.max(minimum, (edge - fixed) * side)
  return { center: fixed + (side * next) / 2, size: next, guide: snap && edge !== raw && next > minimum ? edge : null }
}

/** Drags one edge or corner; the opposite side stays where it is, also for a rotated frame. */
export const resizeTheaterEffectFrame = (
  box: TheaterEffectFrameBox, handle: TheaterEffectFrameHandle, dx: number, dy: number,
  options: { minWidth: number, minHeight: number, snap: number, rotation?: number },
) => {
  const angle = ((options.rotation || 0) * Math.PI) / 180
  const cos = Math.cos(angle)
  const sin = Math.sin(angle)
  const snap = angle ? 0 : options.snap
  const horizontal = resizeAxis(box.x, box.width, handle.includes('e') ? 1 : handle.includes('w') ? -1 : 0,
    dx * cos + dy * sin, options.minWidth, THEATER_EFFECT_DESIGN_WIDTH, snap)
  const vertical = resizeAxis(box.y, box.height, handle.includes('s') ? 1 : handle.includes('n') ? -1 : 0,
    dy * cos - dx * sin, options.minHeight, THEATER_EFFECT_DESIGN_HEIGHT, snap)
  const localX = horizontal.center - box.x
  const localY = vertical.center - box.y
  return {
    box: {
      x: box.x + localX * cos - localY * sin,
      y: box.y + localX * sin + localY * cos,
      width: horizontal.size,
      height: vertical.size,
    },
    guides: { x: horizontal.guide, y: vertical.guide } as TheaterEffectFrameGuides,
  }
}
