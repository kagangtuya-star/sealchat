import type { StageObject, StageSceneTransitionPhase } from '../shared/stage-types'
import { compareStageLayersBottomToTop } from './stage-layer-order'

// Ignore scene-specific IDs and transition keys, but include the whole rendered subtree.
export const stageSceneObjectVisualSignature = (root: StageObject, objects: Record<string, StageObject>): string => {
  const visited = new Set<string>()
  const visualState = (object: StageObject): unknown => {
    if (visited.has(object.id)) return null
    visited.add(object.id)
    const { transitionKey: _transitionKey, ...metadata } = object.metadata
    return {
      type: object.type,
      label: object.type === 'button' ? object.text || object.name : object.text,
      transform: object.transform,
      coordinateSpace: object.coordinateSpace,
      viewportX: object.viewportX,
      viewportY: object.viewportY,
      visible: object.visible,
      fill: object.fill,
      image: object.image,
      drawing: object.drawing,
      content: object.content,
      annotation: object.annotation,
      ownerUserId: object.ownerUserId,
      characterIdentityId: object.characterIdentityId,
      metadata,
      children: Object.values(objects).filter(child => child.parentId === object.id)
        .sort(compareStageLayersBottomToTop).map(visualState),
    }
  }
  return JSON.stringify(visualState(root), (_key, value) => (
    value && typeof value === 'object' && !Array.isArray(value)
      ? Object.fromEntries(Object.entries(value).sort(([left], [right]) => left < right ? -1 : left > right ? 1 : 0))
      : value
  ))
}

export type StageSceneTransitionDirection = 'enter' | 'exit'

const endpoints = (direction: StageSceneTransitionDirection, hidden: Keyframe, visible: Keyframe) => (
  direction === 'enter' ? [hidden, visible] : [visible, hidden]
)

export const stageSceneTransitionKeyframes = (
  phase: StageSceneTransitionPhase,
  direction: StageSceneTransitionDirection,
): Keyframe[] => {
  switch (phase.type) {
    case 'none':
      return []
    case 'fade':
      return endpoints(direction, { opacity: 0 }, { opacity: 1 })
    case 'slide':
      return direction === 'enter'
        ? [{ opacity: 0, transform: 'translate3d(12%, 0, 0)' }, { opacity: 1, transform: 'translate3d(0, 0, 0)' }]
        : [{ opacity: 1, transform: 'translate3d(0, 0, 0)' }, { opacity: 0, transform: 'translate3d(-12%, 0, 0)' }]
    case 'dissolve':
      return endpoints(direction,
        { opacity: 0, filter: 'contrast(180%) brightness(160%) blur(8px)' },
        { opacity: 1, filter: 'contrast(100%) brightness(100%) blur(0px)' })
    case 'zoom':
      return endpoints(direction,
        { opacity: 0, transform: direction === 'enter' ? 'scale(1.08)' : 'scale(0.92)' },
        { opacity: 1, transform: 'scale(1)' })
    case 'mask':
      return endpoints(direction,
        { clipPath: 'circle(0% at 50% 50%)' },
        { clipPath: 'circle(150% at 50% 50%)' })
    case 'flip':
      return endpoints(direction,
        { opacity: 0, transform: `perspective(1200px) rotateY(${direction === 'enter' ? -90 : 90}deg) scale(0.96)` },
        { opacity: 1, transform: 'perspective(1200px) rotateY(0deg) scale(1)' })
    case 'blur':
      return endpoints(direction,
        { opacity: 0, filter: 'blur(24px)' },
        { opacity: 1, filter: 'blur(0px)' })
    case 'rotate':
      return endpoints(direction,
        { opacity: 0, transform: `rotate(${direction === 'enter' ? -8 : 8}deg) scale(${direction === 'enter' ? 1.08 : 0.92})` },
        { opacity: 1, transform: 'rotate(0deg) scale(1)' })
    case 'curtain':
      return []
  }
}

export const stageSceneTransitionOptions = (phase: StageSceneTransitionPhase): KeyframeAnimationOptions => ({
  duration: phase.durationMs,
  easing: 'cubic-bezier(0.22, 1, 0.36, 1)',
  fill: 'both',
})

// Canvas equivalent of the surface-compatible scene presets. It animates a local
// Group only; it never enters the scene composite/screenshot pipeline.
export const stageSurfaceTransitionFrame = (phase: StageSceneTransitionPhase, direction: StageSceneTransitionDirection, progress: number) => {
  const p = Math.min(1, Math.max(0, progress))
  const hidden = direction === 'enter' ? 1 - p : p
  return {
    opacity: 1 - hidden,
    offsetX: phase.type === 'slide' ? (direction === 'enter' ? 0.12 : -0.12) * hidden : 0,
    scale: phase.type === 'zoom' ? 1 + (direction === 'enter' ? 0.08 : -0.08) * hidden : 1,
    blurPx: phase.type === 'blur' ? 24 * hidden : phase.type === 'dissolve' ? 8 * hidden : 0,
    contrast: phase.type === 'dissolve' ? 1 + 0.8 * hidden : 1,
    brightness: phase.type === 'dissolve' ? 1 + 0.6 * hidden : 1,
  }
}
