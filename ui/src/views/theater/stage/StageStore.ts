import { computed, reactive, watch, type ComputedRef } from 'vue'
import { THEATER_SEQUENCES_STATE_KEY, theaterSequencesFromServerState } from '../sequences/theater-sequence-types'
import {
  createDefaultStageSurfaceStyle,
  createDefaultStageSceneTransition,
  isStageActionOwner,
  isSafeStageImageUrl,
  setStageObjectEmbedEventBindings,
  stageObjectEmbedEventBindings,
  normalizeStageIframeContent,
  normalizeStageSurfaceEmbed,
  normalizeStageSurfaceEmbeds,
  resolveSafeStageIframeUrl,
  normalizeStageImageAnnotation,
  normalizeStageEntranceConfig,
  normalizeStageAudioRef,
  normalizeStageMusicSnapshot,
  normalizeStageSceneOverlays,
  normalizeStageSceneTransition,
  normalizeStageActionSchedule,
  normalizeStageSurfaceStyle,
  normalizeStageObjectCoordinateSpace,
  normalizeStageViewportPosition,
  STAGE_VIEWPORT_POSITION_DEFAULT,
  WORLD_UNIT_PX,
  type StageAction,
  type StageActionSchedule,
  type StageAudioRef,
  type StageDrawing,
  type StageImageRef,
  type StageLiveState,
  type StageMusicSnapshot,
  type StageObject,
  type StageObjectScope,
  type StageObjectTransform,
  type StageObjectType,
  type StageScene,
  type StageSceneOverlayBinding,
  type SceneFolder,
  type StageSceneTransition,
  type StageSurfaceStyle,
  type StageSurfaceStylePatch,
  type StageSurfaceTarget,
  type StageSurfaceEmbed,
  type StageSurfaceEmbedPatch,
  type StageWorkspaceState,
} from '../shared/stage-types'
import { normalizeStageClueExecutePayload, normalizeStageRandomTablePayload, normalizeStageSequenceAction } from '../shared/stage-actions'
import { normalizeSurfaceVariantState, operateSurfaceVariant, surfaceVariantsFor, type SurfaceVariantOperation } from '../shared/stage-surface-variants'
import {
  applyObjectHistoryEntry,
  cloneStageData,
  collectObjectSubtree,
  copyStageObjectActions,
  createObjectHistoryEntry,
  instantiateClipboardBundle,
  type StageClipboardBundle,
  type StageCopyMode,
  type StageObjectCollectionsSnapshot,
  type StageSelectionSnapshot,
} from './stage-editing'
import {
  createStageSelectionGroup,
  stageSelectionRootIds,
  type StageSelectionGroup,
} from './stage-selection'
import {
  compareStageLayersTopToBottom,
  stageLayerRankBetween,
  type StageLayerRank,
} from './stage-layer-order'
import { createDefaultTheaterEffectConfig, normalizeTheaterEffectConfig } from '../effects/theater-effect-types'
import {
  applyStageRootPose,
  stageObjectEffectiveCoordinateSpace,
  stageObjectIsRoot,
  stageObjectTreeRoot,
  type StageRootPose,
} from './stage-coordinate-space'

const palette = ['#60a5fa', '#a78bfa', '#f472b6', '#34d399', '#fbbf24', '#fb7185']
const newObjectOffsets = [
  { x: 0, y: 0 },
  { x: 2, y: -1.5 },
  { x: -2, y: 1.5 },
  { x: -2, y: -1.5 },
  { x: 2, y: 1.5 },
] as const
const stageObjectTypes: StageObjectType[] = ['group', 'drawing', 'text', 'image', 'button', 'character', 'video', 'effect', 'iframe']
type StageInsertableObjectType = Exclude<StageObjectType, 'drawing'>

// Optional initial world-unit center (and size) applied inside the same "添加对象" history entry.
// Omitted width/height keep the type's default size from makeObject.
export interface StageObjectPlacement {
  x: number
  y: number
  width?: number
  height?: number
}

const snapStageCoordinate = (value: number, fieldSize: number, gridSize: number) => {
  const step = Math.max(0.25, gridSize)
  const origin = -fieldSize / 2
  return Number((origin + Math.round((value - origin) / step) * step).toFixed(6))
}

const objectParents = (object: StageObject, objects: Record<string, StageObject>) => {
  const parents: StageObject[] = []
  const visited = new Set<string>()
  let parentId = object.parentId
  while (parentId && !visited.has(parentId)) {
    visited.add(parentId)
    const parent = objects[parentId]
    if (!parent) break
    parents.push(parent)
    parentId = parent.parentId
  }
  return parents
}

const objectWorldPosition = (object: StageObject, objects: Record<string, StageObject>) => {
  let x = object.transform.x
  let y = object.transform.y
  objectParents(object, objects).forEach((parent) => {
    const scaleX = parent.transform.scaleX || 1
    const scaleY = parent.transform.scaleY || 1
    const angle = parent.transform.rotation * Math.PI / 180
    const scaledX = x * scaleX
    const scaledY = y * scaleY
    const rotatedX = scaledX * Math.cos(angle) - scaledY * Math.sin(angle)
    const rotatedY = scaledX * Math.sin(angle) + scaledY * Math.cos(angle)
    x = rotatedX + parent.transform.x
    y = rotatedY + parent.transform.y
  })
  return { x, y }
}

const setObjectWorldPosition = (
  object: StageObject,
  objects: Record<string, StageObject>,
  worldPosition: { x: number, y: number },
) => {
  let x = worldPosition.x
  let y = worldPosition.y
  const parents = objectParents(object, objects)
  parents.reverse().forEach((parent) => {
    const angle = parent.transform.rotation * Math.PI / 180
    const translatedX = x - parent.transform.x
    const translatedY = y - parent.transform.y
    const rotatedX = translatedX * Math.cos(angle) + translatedY * Math.sin(angle)
    const rotatedY = -translatedX * Math.sin(angle) + translatedY * Math.cos(angle)
    x = rotatedX / (parent.transform.scaleX || 1)
    y = rotatedY / (parent.transform.scaleY || 1)
  })
  object.transform.x = Number(x.toFixed(6))
  object.transform.y = Number(y.toFixed(6))
}

const snapObjectToGrid = (
  object: StageObject,
  liveState: StageLiveState,
  objects: Record<string, StageObject>,
  anchor: 'center' | 'bounds' = 'center',
) => {
  // Effects use an independent 1920x1080 design canvas, not world coordinates.
  if (!liveState.alignWithGrid || object.type === 'effect') return
  // Screen-fixed trees are not placed on the world map grid (first version: no viewport snapping).
  if (stageObjectEffectiveCoordinateSpace(object, objects) === 'viewport') return
  const world = objectWorldPosition(object, objects)
  if (anchor === 'bounds' && object.type !== 'group') {
    const angle = object.transform.rotation * Math.PI / 180
    const halfWidth = Math.max(0.5, object.transform.width) * Math.abs(object.transform.scaleX || 1) / 2
    const halfHeight = Math.max(0.5, object.transform.height) * Math.abs(object.transform.scaleY || 1) / 2
    const extentX = Math.abs(Math.cos(angle)) * halfWidth + Math.abs(Math.sin(angle)) * halfHeight
    const extentY = Math.abs(Math.sin(angle)) * halfWidth + Math.abs(Math.cos(angle)) * halfHeight
    const left = world.x - extentX
    const top = world.y - extentY
    setObjectWorldPosition(object, objects, {
      x: world.x + snapStageCoordinate(left, liveState.fieldWidth, liveState.gridSize) - left,
      y: world.y + snapStageCoordinate(top, liveState.fieldHeight, liveState.gridSize) - top,
    })
    return
  }
  setObjectWorldPosition(object, objects, {
    x: snapStageCoordinate(world.x, liveState.fieldWidth, liveState.gridSize),
    y: snapStageCoordinate(world.y, liveState.fieldHeight, liveState.gridSize),
  })
}

const uid = (prefix: string) => {
  const id = typeof crypto !== 'undefined' && crypto.randomUUID
    ? crypto.randomUUID()
    : `${Date.now()}-${Math.random().toString(16).slice(2)}`
  return `${prefix}-${id}`
}

const clone = cloneStageData

const isRichTextValue = (value: unknown) => {
  if (typeof value !== 'string' || !value.trim()) return false
  try {
    return JSON.parse(value)?.type === 'doc'
  } catch {
    return false
  }
}

const createImageRef = (
  url: string,
  alt?: string,
  resourceId?: string,
  mimeType?: string,
  animated?: boolean,
  loopCount?: number,
): StageImageRef | null => {
  const normalized = url.trim()
  if (!normalized || !isSafeStageImageUrl(normalized)) return null
  return {
    resourceId: resourceId?.trim() || uid('resource'),
    url: normalized,
    ...(alt ? { alt } : {}),
    ...(mimeType?.trim() ? { mimeType: mimeType.trim().toLowerCase() } : {}),
    ...(animated === true ? { animated: true } : {}),
    ...(Number.isInteger(loopCount) && (loopCount || 0) > 0 && (loopCount || 0) <= 65_535 ? { loopCount } : {}),
  }
}

const makeObject = (
  name: string,
  type: StageObjectType,
  order: number,
  overrides: Partial<StageObject> = {},
): StageObject => ({
  id: uid('object'),
  parentId: null,
  type,
  name,
  transform: {
    x: type === 'effect' ? 960 : newObjectOffsets[order % newObjectOffsets.length].x,
    y: type === 'effect' ? 540 : newObjectOffsets[order % newObjectOffsets.length].y,
    width: type === 'effect' ? 1600 : type === 'group' ? 12 : type === 'iframe' ? 16 : type === 'image' ? 9 : 7,
    height: type === 'effect' ? 900 : type === 'group' ? 8 : type === 'iframe' ? 9 : type === 'image' ? 6 : 4.5,
    rotation: 0,
    scaleX: 1,
    scaleY: 1,
    z: 0,
    order,
  },
  coordinateSpace: 'world',
  viewportX: STAGE_VIEWPORT_POSITION_DEFAULT,
  viewportY: STAGE_VIEWPORT_POSITION_DEFAULT,
  visible: true,
  locked: false,
  aspectRatioLocked: type === 'text' || type === 'iframe' ? false : type !== 'effect',
  interactive: type !== 'effect' && type !== 'group',
  editable: false,
  fill: type === 'text' ? '#ffffff' : palette[order % palette.length],
  text: type === 'text' ? name : undefined,
  content: type === 'effect'
    ? { effect: createDefaultTheaterEffectConfig() }
    : type === 'iframe'
      ? { iframe: normalizeStageIframeContent(null) }
      : {},
  metadata: type === 'text'
    ? { textEditorMode: 'plain', entrance: normalizeStageEntranceConfig(null) }
    : type === 'image'
      ? { entrance: normalizeStageEntranceConfig(null) }
      : {},
  actions: [],
  ...overrides,
})

export const DEFAULT_NEW_SCENE_COLOR = '#172033'

export const createDefaultSceneBackgroundStyle = () => (
  createDefaultStageSurfaceStyle('cover', { opacity: 0.9, blurPx: 10, brightness: 1, overlay: { enabled: false, color: '#000000', opacity: 0.4 } })
)

const createLiveState = (color: string, sceneObjects: Record<string, StageObject> = {}): StageLiveState => ({
  background: null,
  foreground: null,
  surfaceEmbeds: normalizeStageSurfaceEmbeds(null),
  surfaceStyles: {
    background: createDefaultSceneBackgroundStyle(),
    foreground: createDefaultStageSurfaceStyle(),
  },
  backgroundColor: color,
  fieldWidth: 40,
  fieldHeight: 24,
  fieldObjectFit: 'cover',
  displayGrid: false,
  gridOnTop: false,
  gridSize: 1,
  alignWithGrid: false,
  sceneObjects,
  transition: createDefaultStageSceneTransition(),
  switchAudio: null,
  musicSnapshot: null,
  sceneOverlays: [],
})

const createScene = (name: string, order: number, color: string): StageScene => {
  const title = makeObject('场景标题', 'text', 0, {
    text: name,
    transform: { x: 0, y: 0, width: 12, height: 4, rotation: 0, scaleX: 1, scaleY: 1, z: 0, order: 0 },
  })
  return {
    id: uid('scene'),
    name,
    switchText: '',
    order,
    locked: false,
    published: false,
    state: createLiveState(color, {
      [title.id]: title,
    }),
  }
}

export const createInitialTheaterStageState = (): StageWorkspaceState => {
  const opening = createScene('序幕', 0, '#111827')
  const tavern = createScene('酒馆', 1, '#2b1d18')
  return {
    activeSceneId: opening.id,
    liveState: clone(opening.state),
    scenes: { [opening.id]: opening, [tavern.id]: tavern },
    sceneFolders: [],
    persistentObjects: {},
    camera: { x: 0, y: 0, zoom: 0.5 },
    selectedObjectId: null,
  }
}

const normalizeImageRef = (input: unknown): StageImageRef | null => {
  if (!input || typeof input !== 'object') return null
  const value = input as Partial<StageImageRef>
  if (typeof value.url !== 'string' || !isSafeStageImageUrl(value.url)) return null
  return {
    resourceId: typeof value.resourceId === 'string' && value.resourceId.trim()
      ? value.resourceId.trim()
      : uid('resource'),
    url: value.url.trim(),
    ...(typeof value.alt === 'string' ? { alt: value.alt } : {}),
    ...(typeof value.mimeType === 'string' && value.mimeType.trim() ? { mimeType: value.mimeType.trim().toLowerCase() } : {}),
    ...(value.animated === true ? { animated: true } : {}),
    ...(Number.isInteger(value.loopCount) && (value.loopCount || 0) > 0 && (value.loopCount || 0) <= 65_535 ? { loopCount: value.loopCount } : {}),
  }
}

const normalizeActions = (input: unknown): StageAction[] => {
  if (!Array.isArray(input)) return []
  return input.reduce<StageAction[]>((result, value) => {
    if (!value || typeof value !== 'object') return result
    const action = value as Partial<StageAction> & { schedule?: unknown, payload?: Record<string, unknown> }
    const id = typeof action.id === 'string' ? action.id.trim() : ''
    if (!id || !action.payload || typeof action.payload !== 'object') return result
    const schedule = normalizeStageActionSchedule(action.schedule)
    if (action.type === 'chat.send') {
      const content = typeof action.payload.content === 'string' ? action.payload.content : ''
      if (!content || content.length > 10_000) return result
      result.push({
        id,
        type: action.type,
        schedule,
        payload: {
          content,
          ...(typeof action.payload.channelId === 'string' && action.payload.channelId.trim()
            ? { channelId: action.payload.channelId.trim() }
            : {}),
          ...(typeof action.payload.characterId === 'string' && action.payload.characterId.trim()
            ? { characterId: action.payload.characterId.trim() }
            : {}),
        },
      })
    } else if (action.type === 'chat.random-table') {
      const payload = normalizeStageRandomTablePayload(action.payload)
      if (payload) result.push({ id, type: action.type, schedule, payload })
    } else if (action.type === 'chat.insert') {
      const content = typeof action.payload.content === 'string' ? action.payload.content : ''
      if (content && content.length <= 10_000) result.push({ id, type: action.type, schedule, payload: { content } })
    } else if (action.type === 'scene.apply') {
      const sceneId = typeof action.payload.sceneId === 'string' ? action.payload.sceneId.trim() : ''
      if (sceneId) result.push({ id, type: action.type, schedule, payload: { sceneId } })
    } else if (action.type === 'effect.play') {
      const effectId = typeof action.payload.effectId === 'string' ? action.payload.effectId.trim() : ''
      if (effectId) result.push({ id, type: action.type, schedule, payload: { effectId, ...(action.payload.stop === true ? { stop: true } : {}) } })
    } else if (action.type === 'clue.execute') {
      const payload = normalizeStageClueExecutePayload(action.payload)
      if (payload) result.push({ id, type: action.type, schedule, payload })
    } else if (action.type === 'object.toggle' || action.type === 'object.trigger') {
      const objectId = typeof action.payload.objectId === 'string' ? action.payload.objectId.trim() : ''
      if (objectId) result.push({ id, type: action.type, schedule, payload: { objectId } })
    } else if (action.type === 'action.sequence') {
      const sequence = normalizeStageSequenceAction(value)
      if (sequence) result.push(sequence)
    }
    return result
  }, []).slice(0, 32)
}

const normalizeDrawing = (input: unknown): StageDrawing | undefined => {
  if (!input || typeof input !== 'object') return undefined
  const value = input as Partial<StageDrawing>
  const tools: StageDrawing['tool'][] = ['pen', 'highlighter', 'line', 'arrow', 'rectangle', 'ellipse', 'triangle', 'polygon']
  if (!value.tool || !tools.includes(value.tool) || !value.style || typeof value.style !== 'object') return undefined
  const style = value.style
  const dash = style.dash === 'dashed' || style.dash === 'dotted' ? style.dash : 'solid'
  const points = Array.isArray(value.points)
    ? value.points.filter((point): point is number => Number.isFinite(point)).slice(0, 2_000)
    : undefined
  if ((value.tool === 'pen' || value.tool === 'highlighter') && (!points || points.length < 2 || points.length % 2 !== 0)) return undefined
  return {
    tool: value.tool,
    style: {
      stroke: typeof style.stroke === 'string' ? style.stroke : '#f8fafc',
      strokeWidth: Number.isFinite(style.strokeWidth) ? Math.min(128, Math.max(1, style.strokeWidth)) : 4,
      opacity: Number.isFinite(style.opacity) ? Math.min(1, Math.max(0.05, style.opacity)) : 1,
      fill: typeof style.fill === 'string' ? style.fill : null,
      dash,
    },
    ...(points ? { points } : {}),
    ...(value.tool === 'polygon' ? { sides: Math.min(12, Math.max(5, Math.round(value.sides || 6))) } : {}),
    ...(value.tool === 'pen' || value.tool === 'highlighter'
      ? { smoothing: typeof value.smoothing === 'number' && Number.isFinite(value.smoothing) ? Math.min(1, Math.max(0, value.smoothing)) : 0.35 }
      : {}),
  }
}

const normalizeObject = (input: StageObject): StageObject | null => {
  if (!stageObjectTypes.includes(input.type)) return null
  const drawing = input.type === 'drawing' ? normalizeDrawing(input.drawing) : undefined
  if (input.type === 'drawing' && !drawing) return null
  const legacyTransform = input.transform as StageObjectTransform & { scale?: number }
  const legacyScale = Number.isFinite(legacyTransform?.scale) && (legacyTransform.scale || 0) > 0
    ? Math.min(100, Math.max(0.01, legacyTransform.scale!))
    : 1
  const transform = { ...legacyTransform }
  delete transform.scale
  const normalizeScale = (value: number | undefined) => Number.isFinite(value) && (value || 0) > 0
    ? Math.min(100, Math.max(0.01, value!))
    : legacyScale
  const metadata = input.metadata && typeof input.metadata === 'object' ? input.metadata : {}
  const normalizedMetadata = (input.type === 'image' || input.type === 'text')
    ? { ...metadata, entrance: normalizeStageEntranceConfig(metadata.entrance) }
    : metadata
  return {
    ...input,
    transform: {
      ...transform,
      scaleX: normalizeScale(input.transform?.scaleX),
      scaleY: normalizeScale(input.transform?.scaleY),
    },
    type: input.type,
    parentId: typeof input.parentId === 'string' ? input.parentId : null,
    // Objects saved before screen-fixed support have no coordinate fields and stay in world space.
    coordinateSpace: normalizeStageObjectCoordinateSpace(input.coordinateSpace, input.type),
    viewportX: normalizeStageViewportPosition(input.viewportX),
    viewportY: normalizeStageViewportPosition(input.viewportY),
    visible: input.visible !== false,
    locked: input.locked === true,
    aspectRatioLocked: input.type === 'iframe' ? input.aspectRatioLocked === true : input.aspectRatioLocked !== false,
    interactive: input.type === 'group' ? false : input.interactive !== false,
    editable: input.type === 'group' ? false : input.editable === true,
    fill: input.type === 'text' ? '#ffffff' : typeof input.fill === 'string' ? input.fill : '#60a5fa',
    drawing,
    image: normalizeImageRef(input.image) || undefined,
    annotation: input.type === 'image'
      ? normalizeStageImageAnnotation(input.annotation || input.content?.annotation)
      : undefined,
    content: input.type === 'effect'
      ? {
          ...(input.content && typeof input.content === 'object' ? input.content : {}),
          effect: normalizeTheaterEffectConfig(input.content?.effect),
        }
      : input.type === 'iframe'
        ? { iframe: normalizeStageIframeContent(input.content?.iframe) }
      : input.content && typeof input.content === 'object' ? input.content : {},
    actions: input.type === 'group' ? [] : normalizeActions(input.actions),
    metadata: input.type === 'text'
      ? {
          ...normalizedMetadata,
          textEditorMode: normalizedMetadata.textEditorMode === 'rich' || isRichTextValue(input.text) ? 'rich' : 'plain',
        }
      : normalizedMetadata,
  }
}

const normalizeObjects = (input: unknown) => {
  if (!input || typeof input !== 'object') return {}
  return Object.entries(input as Record<string, StageObject>).reduce<Record<string, StageObject>>((result, [id, object]) => {
    if (!object || typeof object !== 'object' || typeof object.id !== 'string') return result
    const normalized = normalizeObject(object)
    if (normalized) result[id] = normalized
    return result
  }, {})
}

const normalizeLiveState = (input: Partial<StageLiveState> | undefined, fallbackColor = '#111827'): StageLiveState => normalizeSurfaceVariantState({
  background: normalizeImageRef(input?.background),
  foreground: normalizeImageRef(input?.foreground),
  ...(input?.surfaceVariants ? { surfaceVariants: clone(input.surfaceVariants) } : {}),
  surfaceEmbeds: normalizeStageSurfaceEmbeds(input?.surfaceEmbeds),
  surfaceStyles: {
    background: normalizeStageSurfaceStyle(input?.surfaceStyles?.background, input?.fieldObjectFit || 'cover', { opacity: 0.9, blurPx: 10 }),
    foreground: normalizeStageSurfaceStyle(input?.surfaceStyles?.foreground, input?.fieldObjectFit || 'cover'),
  },
  backgroundColor: typeof input?.backgroundColor === 'string' ? input.backgroundColor : fallbackColor,
  fieldWidth: typeof input?.fieldWidth === 'number' && input.fieldWidth > 0 ? input.fieldWidth : 40,
  fieldHeight: typeof input?.fieldHeight === 'number' && input.fieldHeight > 0 ? input.fieldHeight : 24,
  fieldObjectFit: input?.fieldObjectFit === 'fill' || input?.fieldObjectFit === 'contain'
    ? input.fieldObjectFit
    : 'cover',
  displayGrid: input?.displayGrid === true,
  gridOnTop: input?.gridOnTop === true,
  gridSize: typeof input?.gridSize === 'number' && input.gridSize > 0 ? input.gridSize : 1,
  alignWithGrid: input?.alignWithGrid === true,
  sceneObjects: normalizeObjects(input?.sceneObjects),
  transition: normalizeStageSceneTransition(input?.transition),
  switchAudio: normalizeStageAudioRef(input && Object.prototype.hasOwnProperty.call(input, 'switchAudio')
    ? input.switchAudio
    : input?.serverState?.switchAudio),
  musicSnapshot: normalizeStageMusicSnapshot(input && Object.prototype.hasOwnProperty.call(input, 'musicSnapshot')
    ? input.musicSnapshot
    : input?.serverState?.musicSnapshot),
  sceneOverlays: normalizeStageSceneOverlays(input?.sceneOverlays),
  serverState: input?.serverState && typeof input.serverState === 'object' ? input.serverState : {},
})

// Initial values for a scene appended without switching to it. Omitted fields keep
// the regular new-scene defaults.
export interface StageSceneCreateOptions {
  name: string
  folderId?: string | null
  backgroundColor?: string
  background?: { image: StageImageRef, name?: string }
  backgroundStyle?: StageSurfaceStyle
}

interface ImageDimensions {
  width: number
  height: number
  sizing?: 'fit' | 'original'
}

export interface TheaterStageStore {
  state: StageWorkspaceState
  surfaceChanges: Record<StageSurfaceTarget | 'reset', number>
  operateSurfaceVariant: (target: StageSurfaceTarget, operation: SurfaceVariantOperation) => boolean
  rollbackFailedSurfaceVariant: (target: StageSurfaceTarget, image: StageImageRef | null) => boolean
  scenes: ComputedRef<StageScene[]>
  activeScene: ComputedRef<StageScene>
  activeObjects: ComputedRef<Record<string, StageObject>>
  selection: TheaterStageSelectionState
  selectionGroup: ComputedRef<StageSelectionGroup>
  selectedObjects: ComputedRef<StageObject[]>
  setBulkSelectionMode: (enabled: boolean) => void
  selectObject: (objectId: string | null, additive?: boolean) => void
  setSelectedObjectIds: (objectIds: string[], primaryId?: string | null) => void
  clearSelection: () => void
  patchSelectedObjects: (patch: StageObjectBatchPatch) => number
  setObjectFlag: (objectId: string, key: StageObjectQuickFlag, value: boolean) => boolean
  selectScene: (sceneId: string) => void
  addScene: () => void
  appendScene: (options: StageSceneCreateOptions) => string | null
  duplicateScene: (sourceSceneId?: string, activateDuplicate?: boolean) => { sceneId: string, objectIdMap: ReadonlyMap<string, string> }
  removeScene: (sceneId?: string) => void
  updateSceneDetails: (sceneId: string, name: string, switchText: string) => boolean
  updateSceneTransition: (sceneId: string, transition: StageSceneTransition) => boolean
  updateSceneSwitchAudio: (sceneId: string, audio: StageAudioRef | null) => boolean
  updateSceneMusicSnapshot: (sceneId: string, snapshot: StageMusicSnapshot | null) => boolean
  updateSceneOverlays: (sceneId: string, overlays: StageSceneOverlayBinding[]) => boolean
  updateSceneServerStateExtension: (sceneId: string, key: string, value: unknown) => boolean
  createSceneFolder: (name: string) => SceneFolder | null
  renameSceneFolder: (folderId: string, name: string) => boolean
  deleteSceneFolder: (folderId: string) => boolean
  moveSceneToFolder: (sceneId: string, folderId: string | null) => boolean
  setScenePublished: (sceneId: string, published: boolean) => boolean
  reorderScenes: (sceneId: string, targetId: string, placement: 'before' | 'after') => boolean
  moveScene: (sceneId: string, target: StageSceneMoveTarget) => boolean
  addObject: (type: StageInsertableObjectType, scope?: StageObjectScope, placement?: StageObjectPlacement, initialize?: (object: StageObject) => void) => StageObject
  addDrawing: (
    drawing: StageDrawing,
    transform: Pick<StageObjectTransform, 'x' | 'y' | 'width' | 'height' | 'rotation'>,
  ) => StageObject
  removeObjects: (objectIds: string[], recordHistory?: boolean) => number
  removeSelectedObjects: (recordHistory?: boolean) => number
  removeSelectedObject: (recordHistory?: boolean) => void
  copySelectedObjects: (mode?: StageCopyMode) => boolean
  cutSelectedObjects: () => boolean
  copySelectedObject: () => boolean
  cutSelectedObject: () => boolean
  pasteObject: () => StageObject | null
  undo: () => boolean
  canCopy: ComputedRef<boolean>
  canCut: ComputedRef<boolean>
  canPaste: ComputedRef<boolean>
  canUndo: ComputedRef<boolean>
  beginObjectEdit: (label?: string) => void
  commitObjectEdit: () => void
  cancelObjectEdit: () => void
  canSetParent: (objectId: string, parentId: string | null) => boolean
  setParent: (objectId: string, parentId: string | null) => boolean
  reparentObject: (
    objectId: string,
    parentId: string | null,
    transform: StageObjectReparentTransform,
  ) => boolean
  moveObject: (
    objectId: string,
    parentId: string | null,
    transform: StageObjectReparentTransform,
    targetId?: string | null,
    placement?: 'before' | 'after',
  ) => boolean
  setRootCoordinateSpaces: (poses: Record<string, StageRootPose>) => number
  moveOrder: (objectId: string, direction: -1 | 1) => void
  reorderObject: (objectId: string, targetId: string, placement: 'before' | 'after') => void
  setSceneImage: (target: 'background' | 'foreground', url: string, resourceId?: string, mimeType?: string, animated?: boolean, loopCount?: number) => boolean
  patchSceneSurfaceStyle: (target: StageSurfaceTarget, patch: StageSurfaceStylePatch) => void
  resetSceneSurfaceStyle: (target: StageSurfaceTarget) => void
  setSceneSurfaceEmbed: (target: StageSurfaceTarget, embed: StageSurfaceEmbed | null) => boolean
  patchSceneSurfaceEmbed: (target: StageSurfaceTarget, patch: StageSurfaceEmbedPatch) => boolean
  removeSceneSurfaceEmbed: (target: StageSurfaceTarget) => boolean
  setObjectImage: (
    objectId: string,
    url: string,
    resourceId?: string,
    mimeType?: string,
    animated?: boolean,
    loopCount?: number,
    dimensions?: ImageDimensions,
  ) => boolean
  addObjectAction: (objectId: string, action: StageAction) => boolean
  removeObjectAction: (objectId: string, actionId: string) => boolean
  setObjectActionSchedule: (objectId: string, actionId: string, patch: Partial<StageActionSchedule>) => boolean
  moveObjectAction: (objectId: string, actionId: string, targetIndex: number) => boolean
  toggleObject: (objectId: string) => boolean
  setEffectScope: (objectId: string, scope: StageObjectScope) => boolean
  isSceneFixedObject: (objectId: string) => boolean
  resetCamera: () => void
  getSnapshot: () => StageWorkspaceState
  applyScene: (sceneId: string) => boolean
  replaceState: (next: StageWorkspaceState, animateSurfaceChanges?: boolean) => void
}

// A scene target adopts that scene's folder; a folder target appends to it.
export type StageSceneMoveTarget =
  | { kind: 'scene', sceneId: string, placement: 'before' | 'after' }
  | { kind: 'folder', folderId: string | null }

export interface TheaterStageSelectionState {
  bulkMode: boolean
  selectedIds: string[]
}

export type StageObjectBatchPatch = Partial<Pick<StageObject,
  'visible' | 'interactive' | 'editable' | 'locked' | 'aspectRatioLocked' | 'fill'
>>

export type StageObjectQuickFlag = 'visible' | 'editable' | 'locked'

// Pose that keeps a reparented object visually still. A child needs parent-local x/y; a new top-level
// root carries its coordinate space and, when screen-fixed, viewportX/Y instead of world x/y.
export type StageObjectReparentTransform = Pick<StageObjectTransform, 'rotation' | 'scaleX' | 'scaleY'>
  & Partial<Pick<StageObjectTransform, 'x' | 'y'>>
  & Partial<Pick<StageObject, 'coordinateSpace' | 'viewportX' | 'viewportY'>>

export const createTheaterStageStore = (_storageKey?: string): TheaterStageStore => {
  const state = reactive<StageWorkspaceState>(createInitialTheaterStageState())
  const surfaceChanges = reactive({ background: 0, foreground: 0, reset: 0 })
  const rollbackStates: Partial<Record<StageSurfaceTarget, { sceneId: string, before: ReturnType<typeof surfaceVariantsFor>, after: string }>> = {}
  const editSurfaceVariant = (target: StageSurfaceTarget, operation: SurfaceVariantOperation) => {
    const beforeImage = JSON.stringify(state.liveState[target])
    const beforeGroup = clone(surfaceVariantsFor(state.liveState, target))
    const changed = operateSurfaceVariant(state.liveState, target, operation)
    if (changed && beforeImage !== JSON.stringify(state.liveState[target])) {
      rollbackStates[target] = { sceneId: state.activeSceneId, before: beforeGroup, after: JSON.stringify(surfaceVariantsFor(state.liveState, target)) }
      surfaceChanges[target]++
    }
    return changed
  }
  const rollbackFailedSurfaceVariant = (target: StageSurfaceTarget, image: StageImageRef | null) => {
    const previous = rollbackStates[target]
    if (!previous || previous.sceneId !== state.activeSceneId
      || previous.after !== JSON.stringify(surfaceVariantsFor(state.liveState, target))
      || JSON.stringify(state.liveState[target]) !== JSON.stringify(image)) return false
    delete rollbackStates[target]
    state.liveState.surfaceVariants = { ...state.liveState.surfaceVariants, [target]: previous.before }
    state.liveState[target] = previous.before.slots.find(slot => slot.id === previous.before.activeId)?.image ?? null
    surfaceChanges[target]++
    return true
  }
  const scenes = computed(() => Object.values(state.scenes).sort((a, b) => a.order - b.order))
  const activeScene = computed(() => state.scenes[state.activeSceneId] || scenes.value[0])
  const activeObjects = computed(() => ({ ...state.liveState.sceneObjects, ...state.persistentObjects }))
  const selection = reactive<TheaterStageSelectionState>({ bulkMode: false, selectedIds: [] })
  const selectionGroup = computed(() => createStageSelectionGroup(
    activeObjects.value,
    selection.selectedIds,
    state.selectedObjectId,
    (objectId) => state.persistentObjects[objectId] ? 'scene-fixed' : 'scene',
  ))
  const selectedObjects = computed(() => selectionGroup.value.members)
  const editingState = reactive({ historyDepth: 0, clipboardReady: false })
  const history: (NonNullable<ReturnType<typeof createObjectHistoryEntry>> | {
    kind: 'surface-embed'
    sceneId: string
    target: StageSurfaceTarget
    before: StageSurfaceEmbed | null
  })[] = []
  let clipboard: StageClipboardBundle | null = null
  let pasteCount = 0
  let transaction: {
    label: string
    before: StageObjectCollectionsSnapshot
    selectionBefore: StageSelectionSnapshot
  } | null = null

  const snapshotObjectCollections = (): StageObjectCollectionsSnapshot => ({
    sceneId: state.activeSceneId,
    sceneObjects: clone(state.liveState.sceneObjects),
    persistentObjects: clone(state.persistentObjects),
  })

  const snapshotObjectSubset = (objectIds: Iterable<string>): StageObjectCollectionsSnapshot => {
    const sceneObjects: Record<string, StageObject> = {}
    const persistentObjects: Record<string, StageObject> = {}
    for (const id of objectIds) {
      if (state.liveState.sceneObjects[id]) sceneObjects[id] = clone(state.liveState.sceneObjects[id])
      if (state.persistentObjects[id]) persistentObjects[id] = clone(state.persistentObjects[id])
    }
    return { sceneId: state.activeSceneId, sceneObjects, persistentObjects }
  }

  const snapshotSelection = (): StageSelectionSnapshot => ({
    selectedIds: [...selection.selectedIds],
    primaryId: state.selectedObjectId,
  })

  const beginObjectEdit = (label = '修改对象') => {
    if (transaction) return
    transaction = {
      label,
      before: snapshotObjectCollections(),
      selectionBefore: snapshotSelection(),
    }
  }

  const commitObjectEdit = () => {
    if (!transaction) return
    const current = transaction
    transaction = null
    const entry = createObjectHistoryEntry(
      current.label,
      current.before,
      snapshotObjectCollections(),
      current.selectionBefore,
      snapshotSelection(),
    )
    if (!entry) return
    history.push(entry)
    if (history.length > 100) history.shift()
    editingState.historyDepth = history.length
  }

  const commitObjectSubsetEdit = (
    label: string,
    before: StageObjectCollectionsSnapshot,
    selectionBefore: StageSelectionSnapshot,
    objectIds: Iterable<string>,
  ) => {
    const entry = createObjectHistoryEntry(
      label,
      before,
      snapshotObjectSubset(objectIds),
      selectionBefore,
      snapshotSelection(),
    )
    if (!entry) return
    history.push(entry)
    if (history.length > 100) history.shift()
    editingState.historyDepth = history.length
  }

  const cancelObjectEdit = () => {
    if (!transaction) return
    const current = transaction
    transaction = null
    if (current.before.sceneId !== state.activeSceneId) return
    state.liveState.sceneObjects = clone(current.before.sceneObjects)
    state.persistentObjects = clone(current.before.persistentObjects)
    setSelectedObjectIds(current.selectionBefore.selectedIds, current.selectionBefore.primaryId)
  }

  const runObjectEdit = <T>(label: string, mutate: () => T): T => {
    const ownsTransaction = !transaction
    if (ownsTransaction) beginObjectEdit(label)
    try {
      const result = mutate()
      if (ownsTransaction) commitObjectEdit()
      return result
    } catch (error) {
      if (ownsTransaction) cancelObjectEdit()
      throw error
    }
  }

  const canCopy = computed(() => selectionGroup.value.rootIds.length > 0)
  const canCut = computed(() => canCopy.value)
  const canPaste = computed(() => editingState.clipboardReady)
  const canUndo = computed(() => editingState.historyDepth > 0)

  const setSelectedObjectIds = (objectIds: string[], primaryId?: string | null) => {
    const next = [...new Set(objectIds)].filter((id) => Boolean(activeObjects.value[id]))
    const primary = primaryId && next.includes(primaryId) ? primaryId : next[next.length - 1] || null
    selection.selectedIds = next
    state.selectedObjectId = primary
  }

  const clearSelection = () => setSelectedObjectIds([])

  const setBulkSelectionMode = (enabled: boolean) => {
    selection.bulkMode = enabled
    setSelectedObjectIds(state.selectedObjectId ? [state.selectedObjectId] : [])
  }

  const selectObject = (objectId: string | null, additive = false) => {
    if (!objectId) {
      clearSelection()
      return
    }
    if (!activeObjects.value[objectId]) return
    if (!selection.bulkMode || !additive) {
      setSelectedObjectIds([objectId], objectId)
      return
    }
    const selected = selection.selectedIds.includes(objectId)
    const next = selected
      ? selection.selectedIds.filter((id) => id !== objectId)
      : [...selection.selectedIds, objectId]
    setSelectedObjectIds(next, selected ? undefined : objectId)
  }

  const patchSelectedObjects = (patch: StageObjectBatchPatch) => runObjectEdit('批量修改对象', () => {
    const entries = Object.entries(patch) as [keyof StageObjectBatchPatch, StageObjectBatchPatch[keyof StageObjectBatchPatch]][]
    let changed = 0
    selectedObjects.value.forEach((object) => {
      let objectChanged = false
      entries.forEach(([key, value]) => {
        if (object.type === 'group' && (key === 'interactive' || key === 'editable')) return
        if (value === undefined || object[key] === value) return
        ;(object as unknown as Record<string, unknown>)[key] = value
        objectChanged = true
      })
      if (objectChanged) changed += 1
    })
    return changed
  })

  const setObjectFlag = (objectId: string, key: StageObjectQuickFlag, value: boolean) => runObjectEdit('快速修改对象', () => {
    const object = activeObjects.value[objectId]
    if (object?.type === 'group' && key === 'editable') return false
    if (!object || object[key] === value) return false
    object[key] = value
    return true
  })

  const saveLiveState = () => {
    const scene = state.scenes[state.activeSceneId]
    if (scene) scene.state = clone(state.liveState)
  }

  const selectScene = (sceneId: string) => {
    if (!state.scenes[sceneId] || sceneId === state.activeSceneId) return
    saveLiveState()
    state.activeSceneId = sceneId
    state.liveState = clone(state.scenes[sceneId].state)
    clearSelection()
  }

  const updateSceneDetails = (sceneId: string, name: string, switchText: string) => {
    const scene = state.scenes[sceneId]
    const nextName = name.trim()
    if (!scene || !nextName || [...nextName].length > 512 || [...switchText].length > 10_000) return false
    if (scene.name === nextName && scene.switchText === switchText) return false
    scene.name = nextName
    scene.switchText = switchText
    return true
  }

  const updateSceneTransition = (sceneId: string, transition: StageSceneTransition) => {
    const scene = state.scenes[sceneId]
    if (!scene) return false
    const normalized = normalizeStageSceneTransition(transition)
    scene.state.transition = normalized
    if (sceneId === state.activeSceneId) state.liveState.transition = clone(normalized)
    return true
  }

  const updateSceneSwitchAudio = (sceneId: string, audio: StageAudioRef | null) => {
    const scene = state.scenes[sceneId]
    if (!scene) return false
    const normalized = normalizeStageAudioRef(audio)
    if (JSON.stringify(scene.state.switchAudio) === JSON.stringify(normalized)) return false
    scene.state.switchAudio = normalized
    if (sceneId === state.activeSceneId) state.liveState.switchAudio = clone(normalized)
    return true
  }

  const updateSceneMusicSnapshot = (sceneId: string, snapshot: StageMusicSnapshot | null) => {
    const scene = state.scenes[sceneId]
    if (!scene) return false
    const normalized = normalizeStageMusicSnapshot(snapshot)
    if (JSON.stringify(scene.state.musicSnapshot) === JSON.stringify(normalized)) return false
    scene.state.musicSnapshot = normalized
    if (sceneId === state.activeSceneId) state.liveState.musicSnapshot = clone(normalized)
    return true
  }

  const updateSceneOverlays = (sceneId: string, overlays: StageSceneOverlayBinding[]) => {
    const scene = state.scenes[sceneId]
    if (!scene) return false
    const normalized = normalizeStageSceneOverlays(overlays)
    if (JSON.stringify(scene.state.sceneOverlays) === JSON.stringify(normalized)) return false
    scene.state.sceneOverlays = normalized
    if (sceneId === state.activeSceneId) state.liveState.sceneOverlays = clone(normalized)
    return true
  }

  // Callers normalize extension values; unknown serverState keys are preserved.
  const updateSceneServerStateExtension = (sceneId: string, key: string, value: unknown) => {
    const scene = state.scenes[sceneId]
    if (!scene || !key) return false
    if (JSON.stringify(scene.state.serverState?.[key]) === JSON.stringify(value)) return false
    scene.state.serverState = { ...scene.state.serverState, [key]: clone(value) }
    if (sceneId === state.activeSceneId) {
      state.liveState.serverState = { ...state.liveState.serverState, [key]: clone(value) }
    }
    return true
  }

  const createSceneFolder = (name: string): SceneFolder | null => {
    const normalized = name.trim()
    if (!normalized || [...normalized].length > 128) return null
    if (state.sceneFolders.length >= 200) return null
    if (state.sceneFolders.some((folder) => folder.name === normalized)) return null
    const folder: SceneFolder = { id: uid('scene-folder'), name: normalized }
    state.sceneFolders.push(folder)
    return folder
  }

  const renameSceneFolder = (folderId: string, name: string) => {
    const folder = state.sceneFolders.find((item) => item.id === folderId)
    const normalized = name.trim()
    if (!folder || !normalized || [...normalized].length > 128) return false
    if (folder.name === normalized) return false
    if (state.sceneFolders.some((item) => item.id !== folderId && item.name === normalized)) return false
    folder.name = normalized
    return true
  }

  const deleteSceneFolder = (folderId: string) => {
    const index = state.sceneFolders.findIndex((item) => item.id === folderId)
    if (index < 0) return false
    state.sceneFolders.splice(index, 1)
    Object.values(state.scenes).forEach((scene) => {
      if (scene.folderId === folderId) delete scene.folderId
    })
    return true
  }

  const moveSceneToFolder = (sceneId: string, folderId: string | null) => {
    const scene = state.scenes[sceneId]
    const normalized = folderId?.trim() || ''
    if (!scene) return false
    if (normalized && !state.sceneFolders.some((folder) => folder.id === normalized)) return false
    if ((scene.folderId || '') === normalized) return false
    if (normalized) scene.folderId = normalized
    else delete scene.folderId
    return true
  }

  const setScenePublished = (sceneId: string, published: boolean) => {
    const scene = state.scenes[sceneId]
    if (!scene || scene.published === published) return false
    scene.published = published
    return true
  }

  const reorderScenes = (sceneId: string, targetId: string, placement: 'before' | 'after') => {
    if (sceneId === targetId) return false
    const ordered = [...scenes.value]
    const sourceIndex = ordered.findIndex((scene) => scene.id === sceneId)
    const targetIndex = ordered.findIndex((scene) => scene.id === targetId)
    if (sourceIndex < 0 || targetIndex < 0) return false

    const [scene] = ordered.splice(sourceIndex, 1)
    const insertionIndex = ordered.findIndex((item) => item.id === targetId) + (placement === 'after' ? 1 : 0)
    if (insertionIndex < 0) return false
    ordered.splice(insertionIndex, 0, scene)
    if (ordered.every((item, index) => item.order === index)) return false
    ordered.forEach((item, index) => { item.order = index })
    return true
  }

  const effectiveSceneFolderId = (scene: StageScene) => (
    scene.folderId && state.sceneFolders.some((folder) => folder.id === scene.folderId) ? scene.folderId : ''
  )

  // Folder and order change together so one sync flush carries the whole move.
  const moveScene = (sceneId: string, target: StageSceneMoveTarget) => {
    const scene = state.scenes[sceneId]
    if (!scene) return false
    let folderId = ''
    let anchorId: string | null = null
    let placement: 'before' | 'after' = 'after'
    if (target.kind === 'scene') {
      const anchor = state.scenes[target.sceneId]
      if (!anchor || anchor.id === sceneId) return false
      folderId = effectiveSceneFolderId(anchor)
      anchorId = anchor.id
      placement = target.placement
    } else {
      folderId = target.folderId?.trim() || ''
      if (folderId && !state.sceneFolders.some((folder) => folder.id === folderId)) return false
      const folderScenes = scenes.value.filter((item) => item.id !== sceneId && effectiveSceneFolderId(item) === folderId)
      anchorId = folderScenes.length ? folderScenes[folderScenes.length - 1].id : null
    }
    const current = scenes.value
    const ordered = current.filter((item) => item.id !== sceneId)
    const insertionIndex = anchorId
      ? ordered.findIndex((item) => item.id === anchorId) + (placement === 'after' ? 1 : 0)
      : current.findIndex((item) => item.id === sceneId)
    if (insertionIndex < 0) return false
    ordered.splice(insertionIndex, 0, scene)
    const folderChanged = (scene.folderId || '') !== folderId
    const orderChanged = ordered.some((item, index) => item.order !== index)
    if (!folderChanged && !orderChanged) return false
    if (folderChanged) {
      if (folderId) scene.folderId = folderId
      else delete scene.folderId
    }
    if (orderChanged) ordered.forEach((item, index) => { item.order = index })
    return true
  }

  const nextSceneOrder = () => scenes.value.reduce((highest, item) => Math.max(highest, item.order), -1) + 1

  // Appends after the last scene and leaves activeSceneId/liveState untouched.
  const appendScene = (options: StageSceneCreateOptions): string | null => {
    const name = options.name.trim()
    const folderId = options.folderId?.trim() || ''
    const color = options.backgroundColor?.trim() || ''
    if (!name || [...name].length > 512) return null
    if (folderId && !state.sceneFolders.some((folder) => folder.id === folderId)) return null
    const scene = createScene(name, nextSceneOrder(), color && color.length <= 64 ? color : DEFAULT_NEW_SCENE_COLOR)
    if (options.backgroundStyle) {
      scene.state.surfaceStyles.background = normalizeStageSurfaceStyle(options.backgroundStyle, 'cover', createDefaultSceneBackgroundStyle())
    }
    if (options.background && (!options.background.image || !operateSurfaceVariant(scene.state, 'background', {
      type: 'add',
      id: uid('surface'),
      name: options.background.name?.trim() || '图片 1',
      image: options.background.image,
    }))) return null
    if (folderId) scene.folderId = folderId
    state.scenes[scene.id] = scene
    return scene.id
  }

  const addScene = () => {
    saveLiveState()
    const sceneId = appendScene({ name: `场景 ${nextSceneOrder() + 1}` })
    if (!sceneId) return
    state.activeSceneId = sceneId
    state.liveState = clone(state.scenes[sceneId].state)
    clearSelection()
  }

  const duplicateScene = (sourceSceneId = state.activeSceneId, activateDuplicate = true) => {
    saveLiveState()
    const source = state.scenes[sourceSceneId] || activeScene.value
    const sceneId = uid('scene')
    const idMap = new Map<string, string>()
    Object.keys(source.state.sceneObjects).forEach((id) => idMap.set(id, uid('object')))
    const objects = Object.values(source.state.sceneObjects).reduce<Record<string, StageObject>>((result, object) => {
      const id = idMap.get(object.id)!
      const transitionKey = typeof object.metadata.transitionKey === 'string' && object.metadata.transitionKey.trim()
        ? object.metadata.transitionKey.trim()
        : object.id
      object.metadata = { ...object.metadata, transitionKey }
      result[id] = {
        ...clone(object),
        id,
        parentId: object.parentId ? idMap.get(object.parentId) || null : null,
        metadata: { ...clone(object.metadata), transitionKey },
      }
      return result
    }, {})
    const scene: StageScene = {
      ...clone(source),
      id: sceneId,
      name: `${source.name} 副本`,
      order: scenes.value.reduce((highest, item) => Math.max(highest, item.order), -1) + 1,
      published: false,
      state: { ...clone(source.state), sceneObjects: objects },
    }
    state.scenes[scene.id] = scene
    const sceneIdMap = new Map([[source.id, scene.id]])
    const sequences = theaterSequencesFromServerState(scene.state.serverState)
    if (scene.state.serverState && sequences.length) {
      for (const sequence of sequences) {
        for (const trigger of sequence.triggers) {
          if (trigger.type === 'component.click') trigger.objectId = idMap.get(trigger.objectId) ?? trigger.objectId
        }
        for (const step of sequence.steps) {
          if (step.sceneId === source.id) step.sceneId = scene.id
          const action = step.action
          if (action.type === 'effect.play') action.payload.effectId = idMap.get(action.payload.effectId) ?? action.payload.effectId
          if (action.type === 'object.trigger') action.payload.objectId = idMap.get(action.payload.objectId) ?? action.payload.objectId
          if (action.type === 'scene.apply' && action.payload.sceneId === source.id) action.payload.sceneId = scene.id
        }
      }
      scene.state.serverState[THEATER_SEQUENCES_STATE_KEY] = sequences
    }
    Object.values(scene.state.sceneObjects).forEach((object) => {
      copyStageObjectActions(object, uid, idMap, sceneIdMap)
    })
    if (activateDuplicate) {
      state.activeSceneId = scene.id
      state.liveState = clone(scene.state)
      clearSelection()
    }
    return { sceneId, objectIdMap: idMap }
  }

  const removeScene = (sceneId = state.activeSceneId) => {
    if (scenes.value.length <= 1) return
    const currentIndex = scenes.value.findIndex((scene) => scene.id === sceneId)
    if (currentIndex < 0) return
    const wasActive = sceneId === state.activeSceneId
    delete state.scenes[sceneId]
    if (!wasActive) return
    const remaining = scenes.value
    const next = remaining[Math.max(0, currentIndex - 1)] || remaining[0]
    state.activeSceneId = next.id
    state.liveState = clone(next.state)
    clearSelection()
  }

  const placeObjectAbove = (
    object: StageObject,
    collection: Record<string, StageObject>,
    referenceId: string | null = state.selectedObjectId,
  ) => {
    const reference = referenceId ? activeObjects.value[referenceId] : undefined
    if (reference && collection[reference.id]) {
      // A tree has one coordinate space: a reference inside a tree of another space only decides
      // the z-order, and the object is placed above that tree's root instead of joining it.
      const anchor = stageObjectEffectiveCoordinateSpace(reference, activeObjects.value) === object.coordinateSpace
        ? reference
        : stageObjectTreeRoot(reference, activeObjects.value)
      object.parentId = anchor.parentId
      reorderObject(object.id, anchor.id, 'before')
      return
    }

    object.parentId = null
    const topObject = Object.values(activeObjects.value)
      .filter((item) => item.parentId === null && item.id !== object.id)
      .sort(compareStageLayersTopToBottom)[0]
    if (topObject) reorderObject(object.id, topObject.id, 'before')
  }

  const objectCollectionForScope = (scope: StageObjectScope) => scope === 'scene-fixed'
    ? state.persistentObjects
    : state.liveState.sceneObjects

  const applyObjectPlacement = (object: StageObject, placement: StageObjectPlacement) => {
    const parents = objectParents(object, activeObjects.value)
    const scaleX = parents.reduce((scale, parent) => scale * Math.abs(parent.transform.scaleX || 1), 1)
    const scaleY = parents.reduce((scale, parent) => scale * Math.abs(parent.transform.scaleY || 1), 1)
    const hasExplicitBounds = placement.width !== undefined && placement.height !== undefined
    if (hasExplicitBounds && parents.length) {
      const parentRotation = parents.reduce((rotation, parent) => rotation + parent.transform.rotation, 0)
      object.transform.rotation = Number((object.transform.rotation - parentRotation).toFixed(6))
    }
    if (placement.width !== undefined) object.transform.width = Number((placement.width / scaleX).toFixed(6))
    if (placement.height !== undefined) object.transform.height = Number((placement.height / scaleY).toFixed(6))
    setObjectWorldPosition(object, activeObjects.value, placement)
  }

  const addObject = (
    type: StageInsertableObjectType,
    scope: StageObjectScope = 'scene',
    placement?: StageObjectPlacement,
    initialize?: (object: StageObject) => void,
  ) => runObjectEdit('添加对象', () => {
    const objects = objectCollectionForScope(type === 'group' ? 'scene' : scope)
    const object = makeObject(
      type === 'group'
        ? '新建组'
        : type === 'text'
          ? '新建文字'
          : type === 'image'
            ? '新建图片'
            : type === 'button'
              ? '新建按钮'
              : type === 'iframe'
                ? '新建网页'
                : type === 'effect'
                  ? '新建特效'
                  : '新建对象',
      type,
      Object.keys(objects).length,
    )
    initialize?.(object)
    objects[object.id] = object
    placeObjectAbove(object, objects)
    if (placement) applyObjectPlacement(object, placement)
    const hasPlacedBounds = placement?.width !== undefined && placement?.height !== undefined
    // Drag placement already snaps its world-space corners before it reaches the store.
    // Re-snapping a counter-rotated child would use local bounds and shift it away from the preview.
    if (!hasPlacedBounds) snapObjectToGrid(object, state.liveState, activeObjects.value, 'bounds')
    setSelectedObjectIds([object.id], object.id)
    return object
  })

  const drawingNames: Record<StageDrawing['tool'], string> = {
    pen: '画笔',
    highlighter: '荧光笔',
    line: '直线',
    arrow: '箭头',
    rectangle: '矩形',
    ellipse: '椭圆',
    triangle: '三角形',
    polygon: '多边形',
  }

  const addDrawing = (
    drawing: StageDrawing,
    transform: Pick<StageObjectTransform, 'x' | 'y' | 'width' | 'height' | 'rotation'>,
  ) => runObjectEdit('添加绘制对象', () => {
    const objects = state.liveState.sceneObjects
    const order = Object.keys(objects).length
    const object = makeObject(`新建${drawingNames[drawing.tool]}`, 'drawing', order, {
      drawing: clone(drawing),
      fill: drawing.style.fill || drawing.style.stroke,
      interactive: false,
      aspectRatioLocked: false,
      transform: { ...transform, scaleX: 1, scaleY: 1, z: 0, order },
    })
    objects[object.id] = object
    placeObjectAbove(object, objects)
    setSelectedObjectIds([object.id], object.id)
    return object
  })

  const getObject = (objectId: string) => activeObjects.value[objectId]
  const getObjectCollection = (objectId: string) => state.persistentObjects[objectId]
    ? state.persistentObjects
    : state.liveState.sceneObjects

  const collectDescendants = (objectId: string): string[] => {
    const result: string[] = []
    const visited = new Set<string>([objectId])
    const childrenByParent = new Map<string, string[]>()
    Object.values(activeObjects.value).forEach((object) => {
      if (!object.parentId) return
      const children = childrenByParent.get(object.parentId) || []
      children.push(object.id)
      childrenByParent.set(object.parentId, children)
    })
    const visit = (id: string) => {
      childrenByParent.get(id)?.forEach((childId) => {
        if (visited.has(childId)) return
        visited.add(childId)
        result.push(childId)
        visit(childId)
      })
    }
    visit(objectId)
    return result
  }

  type HierarchyComponentScope = StageObjectScope | 'mixed' | null

  const componentScopeInSubtree = (objectId: string): HierarchyComponentScope => {
    let scope: HierarchyComponentScope = null
    for (const id of [objectId, ...collectDescendants(objectId)]) {
      const object = getObject(id)
      if (!object || object.type === 'group') continue
      const next: StageObjectScope = isSceneFixedObject(id) ? 'scene-fixed' : 'scene'
      if (scope && scope !== next) return 'mixed'
      scope = next
    }
    return scope
  }

  const rootGroupId = (groupId: string) => {
    let rootId = groupId
    let parentId = getObject(rootId)?.parentId || null
    while (parentId && getObject(parentId)?.type === 'group') {
      rootId = parentId
      parentId = getObject(rootId)?.parentId || null
    }
    return rootId
  }

  const reconcileGroupScopes = () => {
    const objects = Object.values(activeObjects.value)
    const groups = objects.filter((object) => object.type === 'group')
    const roots = [...new Set(groups.map((group) => rootGroupId(group.id)))]
    const childrenByParent = new Map<string, StageObject[]>()
    objects.forEach((object) => {
      if (!object.parentId) return
      const children = childrenByParent.get(object.parentId) || []
      children.push(object)
      childrenByParent.set(object.parentId, children)
    })
    roots.forEach((rootId) => {
      const subtree: StageObject[] = []
      const visited = new Set<string>()
      const visit = (id: string) => {
        if (visited.has(id)) return
        visited.add(id)
        const object = getObject(id)
        if (!object) return
        subtree.push(object)
        childrenByParent.get(id)?.forEach((child) => visit(child.id))
      }
      visit(rootId)
      let componentScope: HierarchyComponentScope = null
      for (const object of subtree) {
        if (object.type === 'group') continue
        const next: StageObjectScope = isSceneFixedObject(object.id) ? 'scene-fixed' : 'scene'
        if (componentScope && componentScope !== next) {
          componentScope = 'mixed'
          break
        }
        componentScope = next
      }
      if (componentScope === 'mixed') return
      const target = objectCollectionForScope(componentScope === 'scene-fixed' ? 'scene-fixed' : 'scene')
      subtree.forEach((group) => {
        if (group.type !== 'group') return
        const id = group.id
        if (target[id]) return
        delete state.liveState.sceneObjects[id]
        delete state.persistentObjects[id]
        target[id] = group
      })
    })
  }

  const setEffectScope = (objectId: string, scope: StageObjectScope) => runObjectEdit(
    scope === 'scene-fixed' ? '设为跨场景特效' : '设为当前场景特效',
    () => {
      const object = activeObjects.value[objectId]
      if (object?.type !== 'effect') return false
      const currentScope: StageObjectScope = state.persistentObjects[objectId] ? 'scene-fixed' : 'scene'
      if (currentScope === scope) return false

      delete objectCollectionForScope(currentScope)[objectId]
      object.parentId = null
      objectCollectionForScope(scope)[objectId] = object
      reconcileGroupScopes()
      setSelectedObjectIds(selection.selectedIds, state.selectedObjectId)
      return true
    },
  )

  const selectedRootIds = (objectIds: string[]) => stageSelectionRootIds(activeObjects.value, objectIds)

  const removeObjectsNow = (objectIds: string[]) => {
    const removedIds = new Set<string>()
    selectedRootIds(objectIds).forEach((id) => {
      removedIds.add(id)
      collectDescendants(id).forEach((childId) => removedIds.add(childId))
    })
    removedIds.forEach((id) => delete getObjectCollection(id)[id])
    if (removedIds.size) reconcileGroupScopes()
    if (removedIds.size) {
      setSelectedObjectIds(selection.selectedIds.filter((id) => !removedIds.has(id)))
    }
    return removedIds.size
  }

  const removeObjects = (objectIds: string[], recordHistory = true) => {
    if (!recordHistory) return removeObjectsNow(objectIds)
    const rootCount = selectedRootIds(objectIds).length
    if (!rootCount) return 0
    return runObjectEdit(rootCount > 1 ? '批量删除组件' : '删除组件', () => removeObjectsNow(objectIds))
  }

  const removeSelectedObjects = (recordHistory = true) => removeObjects([...selection.selectedIds], recordHistory)

  const removeSelectedObject = (recordHistory = true) => {
    const id = state.selectedObjectId
    if (id) removeObjects([id], recordHistory)
  }

  const copySelectedObjects = (copyMode: StageCopyMode = 'offset') => {
    const roots = selectionGroup.value.rootIds
    if (!roots.length) return false
    const clipboardRoots: StageClipboardBundle['roots'] = []
    const clipboardObjects: StageClipboardBundle['objects'] = []
    roots.forEach((rootId) => {
      const scope: StageObjectScope = isSceneFixedObject(rootId) ? 'scene-fixed' : 'scene'
      const collection = objectCollectionForScope(scope)
      const objects = collectObjectSubtree(collection, rootId)
      if (!objects.length) return
      clipboardRoots.push({ id: rootId, scope })
      objects.forEach((object) => clipboardObjects.push({ scope, object }))
    })
    if (!clipboardRoots.length) return false
    clipboard = {
      version: 2,
      copyMode,
      sourceSceneId: state.activeSceneId,
      roots: clipboardRoots,
      objects: clipboardObjects,
    }
    pasteCount = 0
    editingState.clipboardReady = true
    return true
  }

  const cutSelectedObjects = () => {
    if (!copySelectedObjects()) return false
    runObjectEdit(
      selectionGroup.value.rootIds.length > 1 ? '批量剪切对象' : '剪切对象',
      () => removeObjectsNow([...selectionGroup.value.rootIds]),
    )
    return true
  }

  const copySelectedObject = () => copySelectedObjects()
  const cutSelectedObject = () => cutSelectedObjects()

  const pasteObject = () => {
    if (!clipboard) return null
    return runObjectEdit('粘贴对象', () => {
      const bundle = clipboard!
      const rootParentIds = new Map<string, string | null>()
      bundle.roots.forEach((root) => {
        const collection = objectCollectionForScope(root.scope)
        const sourceRoot = bundle.objects.find(({ object }) => object.id === root.id)?.object
        const keepParent = sourceRoot?.parentId
          && (root.scope === 'scene-fixed' || bundle.sourceSceneId === state.activeSceneId)
          && Boolean(collection[sourceRoot.parentId])
        rootParentIds.set(root.id, keepParent && sourceRoot?.parentId ? sourceRoot.parentId : null)
      })
      const offset = bundle.copyMode === 'offset' ? ++pasteCount : 0
      const pasted = instantiateClipboardBundle(
        bundle,
        uid,
        offset,
        rootParentIds,
      )
      pasted.objects.forEach(({ scope, object }) => {
        objectCollectionForScope(scope)[object.id] = object
      })
      pasted.roots.forEach((root) => {
        const collection = objectCollectionForScope(root.scope)
        const object = collection[root.id]
        if (!object) return
        if (collection[root.sourceId]) {
          placeObjectAbove(object, collection, root.sourceId)
        } else if (!object.parentId || !collection[object.parentId]) {
          placeObjectAbove(object, collection, null)
        }
        snapObjectToGrid(object, state.liveState, activeObjects.value)
      })
      reconcileGroupScopes()
      reconcileCoordinateSpaces()
      const pastedRootIds = pasted.roots.map((root) => root.id)
      const primaryId = pastedRootIds[pastedRootIds.length - 1] || null
      setSelectedObjectIds(pastedRootIds, primaryId)
      return primaryId ? activeObjects.value[primaryId] || null : null
    })
  }

  const undo = () => {
    commitObjectEdit()
    while (history.length) {
      const entry = history.pop()!
      editingState.historyDepth = history.length
      const scene = state.scenes[entry.sceneId]
      if (!scene) continue
      if ('kind' in entry) {
        const liveState = entry.sceneId === state.activeSceneId ? state.liveState : scene.state
        liveState.surfaceEmbeds[entry.target] = clone(entry.before)
        return true
      }
      const sceneObjects = entry.sceneId === state.activeSceneId
        ? state.liveState.sceneObjects
        : scene.state.sceneObjects
      applyObjectHistoryEntry(entry, 'undo', sceneObjects, state.persistentObjects)
      const restoredSelection = entry.selectionBefore
      setSelectedObjectIds(restoredSelection.selectedIds, restoredSelection.primaryId)
      return true
    }
    return false
  }

  // Descendants mirror their root's coordinate space so a detached child keeps the tree's space.
  const reconcileCoordinateSpaces = () => {
    const objects = activeObjects.value
    Object.values(objects).forEach((object) => {
      const space = stageObjectEffectiveCoordinateSpace(object, objects)
      if (object.coordinateSpace !== space) object.coordinateSpace = space
    })
  }

  const applyReparentTransform = (object: StageObject, transform: StageObjectReparentTransform) => {
    if (transform.x !== undefined) object.transform.x = transform.x
    if (transform.y !== undefined) object.transform.y = transform.y
    object.transform.rotation = transform.rotation
    object.transform.scaleX = Math.min(100, Math.max(0.01, transform.scaleX))
    object.transform.scaleY = Math.min(100, Math.max(0.01, transform.scaleY))
    if (transform.coordinateSpace !== undefined) {
      object.coordinateSpace = normalizeStageObjectCoordinateSpace(transform.coordinateSpace, object.type)
    }
    if (transform.viewportX !== undefined) object.viewportX = normalizeStageViewportPosition(transform.viewportX)
    if (transform.viewportY !== undefined) object.viewportY = normalizeStageViewportPosition(transform.viewportY)
  }

  const canSetParent = (objectId: string, parentId: string | null) => {
    const object = getObject(objectId)
    if (!object || objectId === parentId) return false
    if (!parentId) return true
    const parent = getObject(parentId)
    if (!parent || parent.type !== 'group') return false
    if (collectDescendants(objectId).includes(parentId)) return false
    // World and screen-fixed trees never mix: toggle the object or the group first.
    if (
      stageObjectEffectiveCoordinateSpace(object, activeObjects.value)
      !== stageObjectEffectiveCoordinateSpace(parent, activeObjects.value)
    ) return false
    const objectScope = componentScopeInSubtree(objectId)
    const parentScope = componentScopeInSubtree(rootGroupId(parentId))
    if (objectScope === 'mixed' || parentScope === 'mixed') return false
    if (objectScope && parentScope && objectScope !== parentScope) return false
    return true
  }

  const setParent = (objectId: string, parentId: string | null) => runObjectEdit('调整对象分组', () => {
    if (!canSetParent(objectId, parentId)) return false
    const object = getObject(objectId)!
    object.parentId = parentId
    reconcileGroupScopes()
    reconcileCoordinateSpaces()
    return true
  })

  const reparentObject = (
    objectId: string,
    parentId: string | null,
    transform: StageObjectReparentTransform,
  ) => runObjectEdit('调整对象分组', () => {
    if (!canSetParent(objectId, parentId)) return false
    const object = getObject(objectId)!
    object.parentId = parentId
    applyReparentTransform(object, transform)
    reconcileGroupScopes()
    reconcileCoordinateSpaces()
    return true
  })

  const moveObject = (
    objectId: string,
    parentId: string | null,
    transform: StageObjectReparentTransform,
    targetId: string | null = null,
    placement: 'before' | 'after' = 'after',
  ) => {
    const object = getObject(objectId)
    const target = targetId ? getObject(targetId) : null
    if (!object || !canSetParent(objectId, parentId)) return false
    if (targetId && (!target || target.id === objectId || target.parentId !== parentId)) return false

    let siblings: StageObject[] = []
    let insertIndex = -1
    let rank: StageLayerRank | null = null
    let normalizeRanks = false
    if (target) {
      siblings = Object.values(activeObjects.value)
        .filter((item) => item.parentId === parentId && item.id !== objectId)
        .sort(compareStageLayersTopToBottom)
      const targetIndex = siblings.findIndex((item) => item.id === target.id)
      if (targetIndex < 0) return false
      insertIndex = targetIndex + (placement === 'after' ? 1 : 0)
      const above = siblings[insertIndex - 1]
      const below = siblings[insertIndex]
      rank = stageLayerRankBetween(above, below)
      normalizeRanks = rank === null
    }

    const affectedIds = new Set<string>([objectId, ...collectDescendants(objectId)])
    Object.values(activeObjects.value).forEach((item) => {
      if (item.type === 'group') affectedIds.add(item.id)
    })
    if (normalizeRanks) siblings.forEach((item) => affectedIds.add(item.id))
    const before = snapshotObjectSubset(affectedIds)
    const selectionBefore = snapshotSelection()

    object.parentId = parentId
    applyReparentTransform(object, transform)

    if (target) {
      if (normalizeRanks) {
        siblings.splice(insertIndex, 0, object)
        siblings.forEach((item, index) => {
          const normalizedRank = siblings.length - index
          item.transform.z = normalizedRank
          item.transform.order = normalizedRank
        })
      } else {
        object.transform.z = rank!.z
        object.transform.order = rank!.order
      }
    }

    reconcileGroupScopes()
    reconcileCoordinateSpaces()
    setSelectedObjectIds([objectId], objectId)
    commitObjectSubsetEdit('调整对象层级', before, selectionBefore, affectedIds)
    return true
  }

  // Poses come from the view (camera + viewport size) so the switch keeps every root visually still.
  const setRootCoordinateSpaces = (poses: Record<string, StageRootPose>) => runObjectEdit('切换屏幕固定', () => {
    let changed = 0
    Object.entries(poses).forEach(([objectId, pose]) => {
      const object = getObject(objectId)
      if (!object || object.type === 'effect' || !stageObjectIsRoot(object, activeObjects.value)) return
      applyStageRootPose(object, pose)
      changed += 1
    })
    if (changed) reconcileCoordinateSpaces()
    return changed
  })

  const moveOrder = (objectId: string, direction: -1 | 1) => runObjectEdit('调整对象顺序', () => {
    const object = getObject(objectId)
    if (!object) return
    const siblings = Object.values(activeObjects.value)
      .filter((item) => item.parentId === object.parentId)
      .sort(compareStageLayersTopToBottom)
    const index = siblings.findIndex((item) => item.id === objectId)
    const target = siblings[index - direction]
    if (!target) return
    reorderObject(objectId, target.id, direction > 0 ? 'before' : 'after')
  })

  const reorderObject = (objectId: string, targetId: string, placement: 'before' | 'after') => runObjectEdit('调整对象顺序', () => {
    const object = getObject(objectId)
    const target = getObject(targetId)
    if (!object || !target || object.id === target.id || object.parentId !== target.parentId) return
    const siblings = Object.values(activeObjects.value)
      .filter((item) => item.parentId === object.parentId)
      .sort(compareStageLayersTopToBottom)
      .filter((item) => item.id !== objectId)
    const targetIndex = siblings.findIndex((item) => item.id === targetId)
    if (targetIndex < 0) return
    const insertionIndex = targetIndex + (placement === 'after' ? 1 : 0)
    const rank = stageLayerRankBetween(siblings[insertionIndex - 1], siblings[insertionIndex])
    if (rank) {
      object.transform.z = rank.z
      object.transform.order = rank.order
      return
    }
    siblings.splice(insertionIndex, 0, object)
    siblings.forEach((item, index) => {
      const normalizedRank = siblings.length - index
      item.transform.z = normalizedRank
      item.transform.order = normalizedRank
    })
  })

  const setSceneImage = (target: 'background' | 'foreground', url: string, resourceId?: string, mimeType?: string, animated?: boolean, loopCount?: number) => {
    const image = url.trim() ? createImageRef(url, target === 'background' ? '场景背景' : '场景前景', resourceId, mimeType, animated, loopCount) : null
    if (url.trim() && !image) return false
    const group = surfaceVariantsFor(state.liveState, target)
    const id = group.activeId
    if (!id) return image ? editSurfaceVariant(target, { type: 'add', id: uid('surface'), name: '默认', image }) : true
    return editSurfaceVariant(target, { type: 'replace', id, image })
  }

  const patchSceneSurfaceStyle = (target: StageSurfaceTarget, patch: StageSurfaceStylePatch) => {
    const current = state.liveState.surfaceStyles[target]
    const next: Record<string, unknown> = {
      ...current,
      ...patch,
      overlay: {
        ...current.overlay,
        ...patch.overlay,
      },
    }
    if (patch.mediaFx === null) delete next.mediaFx
    else if (patch.mediaFx === undefined) next.mediaFx = current.mediaFx
    state.liveState.surfaceStyles[target] = normalizeStageSurfaceStyle(next, current.fit)
  }

  const resetSceneSurfaceStyle = (target: StageSurfaceTarget) => {
    state.liveState.surfaceStyles[target] = target === 'background'
      ? createDefaultStageSurfaceStyle('cover', { opacity: 0.9, blurPx: 10 })
      : createDefaultStageSurfaceStyle()
  }

  const setSceneSurfaceEmbed = (target: StageSurfaceTarget, embed: StageSurfaceEmbed | null) => {
    const next = normalizeStageSurfaceEmbed(embed)
    if (embed && (!next || next.iframe.url.length > 8192 || (next.iframe.url && !resolveSafeStageIframeUrl(next.iframe.url)))) return false
    const before = state.liveState.surfaceEmbeds[target]
    if (JSON.stringify(before) === JSON.stringify(next)) return false
    commitObjectEdit()
    history.push({ kind: 'surface-embed', sceneId: state.activeSceneId, target, before: clone(before) })
    if (history.length > 100) history.shift()
    editingState.historyDepth = history.length
    state.liveState.surfaceEmbeds[target] = next
    return true
  }

  const patchSceneSurfaceEmbed = (target: StageSurfaceTarget, patch: StageSurfaceEmbedPatch) => {
    const current = state.liveState.surfaceEmbeds[target]
    if (!current) return false
    return setSceneSurfaceEmbed(target, { ...current, ...patch, iframe: { ...current.iframe, ...patch.iframe } })
  }
  const removeSceneSurfaceEmbed = (target: StageSurfaceTarget) => setSceneSurfaceEmbed(target, null)

  const setObjectImage = (
    objectId: string,
    url: string,
    resourceId?: string,
    mimeType?: string,
    animated?: boolean,
    loopCount?: number,
    dimensions?: ImageDimensions,
  ) => runObjectEdit('修改对象图片', () => {
    const object = getObject(objectId)
    if (!object || (object.type !== 'image' && object.type !== 'effect')) return false
    if (!url.trim()) {
      object.image = undefined
      if (object.type === 'image') {
        const { image: _image, ...content } = object.content || {}
        object.content = content
      } else {
        const config = normalizeTheaterEffectConfig(object.content?.effect)
        config.media = null
        delete config.mediaLoopCount
        object.content = { ...object.content, effect: config }
      }
      return true
    }
    const image = createImageRef(url, object.name, resourceId, mimeType, animated, loopCount)
    if (!image) return false
    const effectConfig = object.type === 'effect'
      ? normalizeTheaterEffectConfig(object.content?.effect)
      : null
    const initializeImageFrame = Boolean(
      object.type === 'image'
      && !object.image
      && dimensions
      && Number.isFinite(dimensions.width)
      && Number.isFinite(dimensions.height)
      && dimensions.width > 0
      && dimensions.height > 0,
    )
    const initializeMediaFrame = Boolean(
      effectConfig?.kind === 'media'
      && !object.image
      && !effectConfig.media
      && dimensions
      && Number.isFinite(dimensions.width)
      && Number.isFinite(dimensions.height)
      && dimensions.width > 0
      && dimensions.height > 0,
    )
    object.image = image
    if (object.type === 'image') {
      if (initializeImageFrame && dimensions) {
        const frameWidth = Math.max(0.5, object.transform.width)
        const frameHeight = Math.max(0.5, object.transform.height)
        const scale = dimensions.sizing === 'original'
          ? 1 / WORLD_UNIT_PX
          : Math.min(frameWidth / dimensions.width, frameHeight / dimensions.height)
        object.transform = {
          ...object.transform,
          width: Number(Math.max(0.5, dimensions.width * scale).toFixed(6)),
          height: Number(Math.max(0.5, dimensions.height * scale).toFixed(6)),
        }
        // Initial frame fitting is setup state; keep it out of object edit history.
        const beforeObject = state.persistentObjects[object.id]
          ? transaction?.before.persistentObjects[object.id]
          : transaction?.before.sceneObjects[object.id]
        if (beforeObject) {
          beforeObject.transform.width = object.transform.width
          beforeObject.transform.height = object.transform.height
        }
      }
      object.content = { ...object.content, image }
    } else if (effectConfig) {
      effectConfig.media = image
      if (image.animated && image.loopCount) effectConfig.mediaLoopCount = image.loopCount
      else delete effectConfig.mediaLoopCount
      if (initializeMediaFrame && dimensions) {
        object.transform = {
          ...object.transform,
          x: 960,
          y: 540,
          width: Math.round(dimensions.width),
          height: Math.round(dimensions.height),
          rotation: 0,
          scaleX: 1,
          scaleY: 1,
        }
        effectConfig.builtin.mediaTransform = {
          x: 0,
          y: 0,
          scale: 1,
          rotation: 0,
          mirror: false,
        }
      }
      object.content = { ...object.content, effect: effectConfig }
    }
    return true
  })

  const addObjectAction = (objectId: string, action: StageAction) => runObjectEdit('添加对象动作', () => {
    const object = getObject(objectId)
    if (!object || !isStageActionOwner(object.type)) return false
    const normalizedAction = normalizeActions([action])[0]
    if (!normalizedAction) return false
    const enableDrawingInteraction = object.type === 'drawing' && object.actions.length === 0
    object.actions.push(clone(normalizedAction))
    if (enableDrawingInteraction) object.interactive = true
    return true
  })

  const removeObjectAction = (objectId: string, actionId: string) => runObjectEdit('删除对象动作', () => {
    const object = getObject(objectId)
    if (!object) return false
    const index = object.actions.findIndex((action) => action.id === actionId)
    if (index < 0) return false
    object.actions.splice(index, 1)
    // Prune in the same edit: the server rejects bindings to missing actions.
    if (object.metadata?.embedEventBindings !== undefined) {
      setStageObjectEmbedEventBindings(object, stageObjectEmbedEventBindings(object))
    }
    return true
  })

  const setObjectActionSchedule = (
    objectId: string,
    actionId: string,
    patch: Partial<StageActionSchedule>,
  ) => runObjectEdit('修改对象动作时序', () => {
    const action = getObject(objectId)?.actions.find((item) => item.id === actionId)
    if (!action) return false
    const currentSchedule = normalizeStageActionSchedule(action.schedule)
    const schedule = normalizeStageActionSchedule({ ...currentSchedule, ...patch })
    if (schedule.delayMs === currentSchedule.delayMs) return false
    action.schedule = schedule
    return true
  })

  const moveObjectAction = (objectId: string, actionId: string, targetIndex: number) => runObjectEdit('调整对象动作顺序', () => {
    const actions = getObject(objectId)?.actions
    if (!actions || !Number.isFinite(targetIndex)) return false
    const sourceIndex = actions.findIndex((action) => action.id === actionId)
    if (sourceIndex < 0) return false
    const boundedTarget = Math.max(0, Math.min(Math.round(targetIndex), actions.length - 1))
    if (boundedTarget === sourceIndex) return false
    const [action] = actions.splice(sourceIndex, 1)
    actions.splice(boundedTarget, 0, action)
    return true
  })

  const toggleObject = (objectId: string) => {
    const object = getObject(objectId)
    if (!object) return false
    object.visible = !object.visible
    if (!object.visible && selection.selectedIds.includes(objectId)) {
      setSelectedObjectIds(selection.selectedIds.filter((id) => id !== objectId))
    }
    return true
  }

  const isSceneFixedObject = (objectId: string) => !!state.persistentObjects[objectId]
  const resetCamera = () => Object.assign(state.camera, { x: 0, y: 0, zoom: 0.5 })
  const getSnapshot = () => clone(state)
  const applyScene = (sceneId: string) => {
    if (!state.scenes[sceneId]) return false
    selectScene(sceneId)
    return true
  }
  const replaceState = (next: StageWorkspaceState, animateSurfaceChanges = false) => {
    delete rollbackStates.background
    delete rollbackStates.foreground
    transaction = null
    const value = clone(next)
    value.liveState.surfaceEmbeds = normalizeStageSurfaceEmbeds(value.liveState.surfaceEmbeds)
    normalizeSurfaceVariantState(value.liveState)
    Object.values(value.scenes).forEach(scene => {
      scene.state.surfaceEmbeds = normalizeStageSurfaceEmbeds(scene.state.surfaceEmbeds)
      normalizeSurfaceVariantState(scene.state)
    })
    if (animateSurfaceChanges && state.activeSceneId === value.activeSceneId) {
      for (const target of ['background', 'foreground'] as const) {
        if (JSON.stringify(state.liveState[target]) !== JSON.stringify(value.liveState[target])) surfaceChanges[target]++
      }
    } else surfaceChanges.reset++
    value.sceneFolders = Array.isArray(value.sceneFolders)
      ? value.sceneFolders.filter((folder) => folder && typeof folder.id === 'string' && typeof folder.name === 'string' && folder.id.trim() && folder.name.trim())
        .map((folder) => ({ id: folder.id.trim(), name: folder.name.trim() }))
      : []
    // Remote member snapshots contain only the incoming active scene. Install
    // scene metadata before changing activeSceneId, while keeping the outgoing
    // liveState mounted long enough for the synchronous transition watcher to
    // capture its visual state and build the incoming media readiness batch.
    state.scenes = value.scenes
    state.sceneFolders = value.sceneFolders
    state.persistentObjects = value.persistentObjects
    state.activeSceneId = value.activeSceneId
    state.liveState = value.liveState
    state.camera = value.camera
    reconcileGroupScopes()
    setSelectedObjectIds(value.selectedObjectId ? [value.selectedObjectId] : [], value.selectedObjectId)
  }

  watch(() => state.liveState, saveLiveState, { deep: true, flush: 'sync' })
  watch(activeObjects, () => {
    const valid = selection.selectedIds.filter((id) => Boolean(activeObjects.value[id]))
    if (valid.length !== selection.selectedIds.length) setSelectedObjectIds(valid)
  })

  return {
    state,
    surfaceChanges,
    operateSurfaceVariant: editSurfaceVariant,
    rollbackFailedSurfaceVariant,
    scenes,
    activeScene,
    activeObjects,
    selection,
    selectionGroup,
    selectedObjects,
    setBulkSelectionMode,
    selectObject,
    setSelectedObjectIds,
    clearSelection,
    patchSelectedObjects,
    setObjectFlag,
    selectScene,
    updateSceneDetails,
    updateSceneTransition,
    updateSceneSwitchAudio,
    updateSceneMusicSnapshot,
    updateSceneOverlays,
    updateSceneServerStateExtension,
    createSceneFolder,
    renameSceneFolder,
    deleteSceneFolder,
    moveSceneToFolder,
    setScenePublished,
    reorderScenes,
    moveScene,
    addScene,
    appendScene,
    duplicateScene,
    removeScene,
    addObject,
    addDrawing,
    removeObjects,
    removeSelectedObjects,
    removeSelectedObject,
    copySelectedObjects,
    cutSelectedObjects,
    copySelectedObject,
    cutSelectedObject,
    pasteObject,
    undo,
    canCopy,
    canCut,
    canPaste,
    canUndo,
    beginObjectEdit,
    commitObjectEdit,
    cancelObjectEdit,
    canSetParent,
    setParent,
    reparentObject,
    setRootCoordinateSpaces,
    moveObject,
    moveOrder,
    reorderObject,
    setSceneImage,
    patchSceneSurfaceStyle,
    resetSceneSurfaceStyle,
    setSceneSurfaceEmbed,
    patchSceneSurfaceEmbed,
    removeSceneSurfaceEmbed,
    setObjectImage,
    addObjectAction,
    removeObjectAction,
    setObjectActionSchedule,
    moveObjectAction,
    toggleObject,
    setEffectScope,
    isSceneFixedObject,
    resetCamera,
    getSnapshot,
    applyScene,
    replaceState,
  }
}
