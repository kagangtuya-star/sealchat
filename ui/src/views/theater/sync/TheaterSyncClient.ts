import { watch, type WatchStopHandle } from 'vue'

import { api } from '@/stores/_config'
import { chatEvent } from '@/stores/chat'
import type { SceneFolder, StageAction, StageActionTriggeredPayload, StageClueActionEntry, StageDrawing, StageImageRef, StageLiveState, StageObject, StageObjectType, StagePointerTrace, StagePointerTraceInput, StageScene, StageSurfaceFit, StageWorkspaceState } from '../shared/stage-types'
import { isSafeStageImageUrl, normalizeStageAudioRef, normalizeStageObjectCoordinateSpace, normalizeStageViewportPosition, normalizeStageEntranceConfig, normalizeStageImageAnnotation, normalizeStageMusicSnapshot, normalizeStageSceneOverlays, normalizeStageSceneTransition, normalizeStageSurfaceStyle, normalizeStageSurfaceEmbeds } from '../shared/stage-types'
import { createInitialTheaterStageState, type TheaterStageStore } from '../stage/StageStore'
import { normalizeSurfaceVariantState } from '../shared/stage-surface-variants'
import { STAGE_ACTION_CANCELLED } from '../stage/theater-action-sequence-runtime'
import { stageActionSchema, type StageSequenceTriggeredPayload } from '../bridge/theater-bridge-protocol'
import { defaultDialogueController, publishDialogueController, registerDialogueControllerWriter, type DialogueController, type DialogueControllerTemplate, type DialogueControllerPatch } from '../dialogue/theater-dialogue-controller'
import type { DialoguePosition } from '../dialogue/theater-dialogue-layout'

type JsonObject = Record<string, unknown>

interface TheaterObjectSnapshot {
  id: string
  sceneId?: string | null
  parentId?: string | null
  kind: string
  name: string
  x: number
  y: number
  width: number
  height: number
  rotation: number
  scale?: number
  scaleX?: number
  scaleY?: number
  z: number
  orderKey: string
  // Omitted for world objects (and by servers predating screen-fixed objects); viewportX/Y only
  // travel with coordinateSpace 'viewport'.
  coordinateSpace?: 'world' | 'viewport'
  viewportX?: number
  viewportY?: number
  visible: boolean
  locked: boolean
  aspectRatioLocked?: boolean
  interactive: boolean
  editable: boolean
  ownerUserId?: string | null
  characterIdentityId?: string | null
  content: JsonObject
  actions: unknown[]
  metadata: JsonObject
}

interface TheaterSceneSnapshot {
  id: string
  name: string
  switchText: string
  order: number
  folderId?: string
  locked: boolean
  published: boolean
  state: JsonObject
  objects: Record<string, TheaterObjectSnapshot>
}

interface TheaterDocument {
  activeSceneId: string | null
  liveState: JsonObject
  sceneFolders: SceneFolder[]
  scenes: Record<string, TheaterSceneSnapshot>
  persistentObjects: Record<string, TheaterObjectSnapshot>
}

interface TheaterSnapshotResponse {
  revision: number
  schemaVersion: number
  permissions: string[]
  constructionSceneId?: string | null
  snapshot: {
    dialogueController?: DialogueController
    dialogueControllerTemplate?: DialogueControllerTemplate | null
    activeSceneId?: string | null
    liveState?: JsonObject
    sceneFolders?: SceneFolder[]
    scenes?: Record<string, TheaterSceneSnapshot>
    persistentObjects?: Record<string, TheaterObjectSnapshot>
  }
}

export interface TheaterRuntimeState {
  revision: number
  constructionSceneId: string | null
  dialogueController: DialogueController
  dialogueControllerTemplate: DialogueControllerTemplate | null
}

interface TheaterMutation {
  type: string
  payload: JsonObject
  permission: 'stage.object.edit' | 'stage.scene.switch'
}

export interface TheaterVisibilityChange {
  objectId: string
  visible: boolean
}

const visibilityChangesFromMutation = (input: unknown): TheaterVisibilityChange[] => {
  const mutation = asObject(input)
  const payload = asObject(mutation.payload)
  const changes: TheaterVisibilityChange[] = []
  const append = (objectIdValue: unknown, visibleValue: unknown) => {
    const objectId = typeof objectIdValue === 'string' ? objectIdValue.trim() : ''
    if (objectId && typeof visibleValue === 'boolean') changes.push({ objectId, visible: visibleValue })
  }
  if (mutation.type === 'object.toggle') {
    append(payload.objectId, payload.visible)
  } else if (mutation.type === 'object.update') {
    append(payload.objectId, asObject(payload.fields).visible)
  } else if (mutation.type === 'object.batchUpdate' && Array.isArray(payload.updates)) {
    payload.updates.forEach((item) => {
      const update = asObject(item)
      append(update.objectId, asObject(update.fields).visible)
    })
  }
  return changes
}

interface TheaterSyncOptions {
  worldId: string
  channelId: string
  inputChannelId?: string
  getChatIdentity?: () => { identityId: string; identityVariantId?: string } | undefined
  scopeType?: 'channel' | 'world'
  store: TheaterStageStore
  readOnly?: boolean
  sendGatewayAPI: (apiName: string, data: Record<string, unknown>) => Promise<any>
  onPermissionsChange?: (permissions: string[]) => void
  onRuntimeStateChange?: (state: TheaterRuntimeState) => void
  onSyncingChange?: (syncing: boolean) => void
  onPreloadRequested?: (sceneIds: string[], requestId: string) => void
  onPointerTrace?: (trace: StagePointerTrace) => void
  onEffectTriggered?: (effectId: string, triggerId: string, sceneId?: string, stop?: boolean) => boolean | void
  onSceneAudioTriggered?: (assetId: string, volume: number, triggerId: string, sceneId: string) => void
  onVisibilityTriggered?: (changes: TheaterVisibilityChange[], triggerId: string) => void
  onError?: (message: string) => void
  confirmClueEntry?: (entry: StageClueActionEntry) => Promise<boolean>
}

type ClueStageActionTriggeredPayload = Omit<StageActionTriggeredPayload, 'action'> & {
  action: Extract<StageAction, { type: 'clue.execute' }>
}

const clone = <T>(value: T): T => structuredClone(value)
const asObject = (value: unknown): JsonObject => value && typeof value === 'object' && !Array.isArray(value)
  ? value as JsonObject
  : {}
const finite = (value: unknown, fallback: number) => Number.isFinite(value) ? Number(value) : fallback

// These state extensions are part of the server contract but are not rendered
// directly by the stage store. Keep them explicitly; never round-trip unknown
// top-level keys from persisted state.
const sceneStateExtensionKeys = ['resources', 'ccfolia', 'theaterSequences'] as const
const sceneStateExtensionsFromRaw = (raw: JsonObject): JsonObject => Object.fromEntries(
  sceneStateExtensionKeys.flatMap((key) => (
    Object.prototype.hasOwnProperty.call(raw, key) ? [[key, clone(raw[key])]] : []
  )),
)
const isRecord = (value: unknown): value is JsonObject => Boolean(value) && typeof value === 'object' && !Array.isArray(value)

const same = (left: unknown, right: unknown): boolean => {
  if (Object.is(left, right)) return true
  if (Array.isArray(left) || Array.isArray(right)) {
    return Array.isArray(left)
      && Array.isArray(right)
      && left.length === right.length
      && left.every((value, index) => same(value, right[index]))
  }
  if (!isRecord(left) || !isRecord(right)) return false
  const leftKeys = Object.keys(left)
  const rightKeys = Object.keys(right)
  return leftKeys.length === rightKeys.length
    && leftKeys.every((key) => Object.prototype.hasOwnProperty.call(right, key) && same(left[key], right[key]))
}
const mutationId = (prefix: string) => `${prefix}-${typeof crypto !== 'undefined' && crypto.randomUUID ? crypto.randomUUID() : `${Date.now()}-${Math.random().toString(16).slice(2)}`}`
const objectBatchUpdateLimit = 200
const normalizeSwitchText = (value: unknown) => typeof value === 'string'
  ? Array.from(value).slice(0, 10_000).join('')
  : ''

const mergeThreeWay = (base: unknown, local: unknown, remote: unknown): unknown => {
  if (same(local, base)) return clone(remote)
  if (same(remote, base) || local === undefined) return clone(local)
  if (!isRecord(local) || !isRecord(remote)) return clone(local)
  const baseRecord = isRecord(base) ? base : {}
  const result: JsonObject = {}
  const keys = new Set([...Object.keys(baseRecord), ...Object.keys(local), ...Object.keys(remote)])
  keys.forEach((key) => {
    const value = mergeThreeWay(baseRecord[key], local[key], remote[key])
    if (value !== undefined) result[key] = value
  })
  return result
}

const rebaseDocument = (base: TheaterDocument, local: TheaterDocument, remote: TheaterDocument): TheaterDocument => {
  const result = mergeThreeWay(base, local, remote) as TheaterDocument
  if (!result.activeSceneId || !result.scenes[result.activeSceneId]) {
    result.activeSceneId = remote.activeSceneId && result.scenes[remote.activeSceneId]
      ? remote.activeSceneId
      : Object.values(result.scenes).sort((left, right) => left.order - right.order)[0]?.id || null
    if (result.activeSceneId === remote.activeSceneId) result.liveState = clone(remote.liveState)
  }
  return result
}

const imageRef = (value: unknown): StageImageRef | null => {
  const raw = asObject(value)
  const url = typeof raw.url === 'string' ? raw.url.trim() : ''
  if (!url || !isSafeStageImageUrl(url)) return null
  return {
    resourceId: typeof raw.resourceId === 'string' && raw.resourceId.trim() ? raw.resourceId.trim() : `resource-${url}`,
    url,
    ...(typeof raw.alt === 'string' ? { alt: raw.alt } : {}),
    ...(typeof raw.mimeType === 'string' && raw.mimeType.trim() ? { mimeType: raw.mimeType.trim().toLowerCase() } : {}),
    ...(raw.animated === true ? { animated: true } : {}),
    ...(Number.isInteger(raw.loopCount) && Number(raw.loopCount) > 0 && Number(raw.loopCount) <= 65_535 ? { loopCount: Number(raw.loopCount) } : {}),
  }
}

const drawingRef = (value: unknown): StageDrawing | undefined => {
  const raw = asObject(value)
  const style = asObject(raw.style)
  const tools: StageDrawing['tool'][] = ['pen', 'highlighter', 'line', 'arrow', 'rectangle', 'ellipse', 'triangle', 'polygon']
  const tool = tools.includes(raw.tool as StageDrawing['tool']) ? raw.tool as StageDrawing['tool'] : null
  if (!tool) return undefined
  const points = Array.isArray(raw.points)
    ? raw.points.filter((point): point is number => typeof point === 'number' && Number.isFinite(point)).slice(0, 2_000)
    : undefined
  if ((tool === 'pen' || tool === 'highlighter') && (!points || points.length < 2 || points.length % 2 !== 0)) return undefined
  return {
    tool,
    style: {
      stroke: typeof style.stroke === 'string' ? style.stroke : '#f8fafc',
      strokeWidth: Math.min(128, Math.max(1, finite(style.strokeWidth, 4))),
      opacity: Math.min(1, Math.max(0.05, finite(style.opacity, 1))),
      fill: typeof style.fill === 'string' ? style.fill : null,
      dash: style.dash === 'dashed' || style.dash === 'dotted' ? style.dash : 'solid',
    },
    ...(points ? { points } : {}),
    ...(tool === 'polygon' ? { sides: Math.min(12, Math.max(5, Math.round(finite(raw.sides, 6)))) } : {}),
    ...(tool === 'pen' || tool === 'highlighter'
      ? { smoothing: Math.min(1, Math.max(0, finite(raw.smoothing, 0.35))) }
      : {}),
  }
}

const stageStateFromServer = (value: unknown, objects: Record<string, StageObject>): StageLiveState => {
  const raw = asObject(value)
  const grid = asObject(raw.grid)
  const surfaceStyles = asObject(raw.surfaceStyles)
  const legacyFit: StageSurfaceFit = grid.objectFit === 'fill' || grid.objectFit === 'contain' ? grid.objectFit : 'cover'
  const state: StageLiveState = {
    background: imageRef(raw.background),
    foreground: imageRef(raw.foreground),
    ...(raw.surfaceVariants ? { surfaceVariants: clone(raw.surfaceVariants) as StageLiveState['surfaceVariants'] } : {}),
    surfaceEmbeds: normalizeStageSurfaceEmbeds(raw.surfaceEmbeds),
    surfaceStyles: {
      background: normalizeStageSurfaceStyle(surfaceStyles.background, legacyFit, { opacity: 0.9, blurPx: 10 }),
      foreground: normalizeStageSurfaceStyle(surfaceStyles.foreground, legacyFit),
    },
    backgroundColor: typeof grid.backgroundColor === 'string' ? grid.backgroundColor : '#111827',
    fieldWidth: Math.max(1, finite(raw.fieldWidth, 40)),
    fieldHeight: Math.max(1, finite(raw.fieldHeight, 24)),
    fieldObjectFit: grid.objectFit === 'fill' || grid.objectFit === 'contain' ? grid.objectFit : 'cover',
    displayGrid: grid.display === true,
    gridOnTop: grid.onTop === true,
    gridSize: Math.max(0.01, finite(grid.size, 1)),
    alignWithGrid: grid.align === true,
    sceneObjects: objects,
    transition: normalizeStageSceneTransition(raw.transition),
    switchAudio: normalizeStageAudioRef(raw.switchAudio),
    musicSnapshot: normalizeStageMusicSnapshot(raw.musicSnapshot),
    sceneOverlays: normalizeStageSceneOverlays(raw.sceneOverlays),
    serverState: sceneStateExtensionsFromRaw(raw),
  }
  normalizeSurfaceVariantState(state)
  return state
}

const serverStateFromStage = (state: StageLiveState): JsonObject => ({
  ...sceneStateExtensionsFromRaw(asObject(state.serverState)),
  background: state.background,
  foreground: state.foreground,
  ...(state.surfaceVariants ? { surfaceVariants: clone(state.surfaceVariants) } : {}),
  surfaceEmbeds: normalizeStageSurfaceEmbeds(state.surfaceEmbeds),
  surfaceStyles: clone(state.surfaceStyles),
  fieldWidth: state.fieldWidth,
  fieldHeight: state.fieldHeight,
  grid: {
    backgroundColor: state.backgroundColor,
    objectFit: state.fieldObjectFit,
    display: state.displayGrid,
    onTop: state.gridOnTop,
    size: state.gridSize,
    align: state.alignWithGrid,
  },
  transition: state.transition,
  switchAudio: state.switchAudio,
  musicSnapshot: state.musicSnapshot,
  sceneOverlays: clone(state.sceneOverlays),
})

const objectFromServer = (value: TheaterObjectSnapshot): StageObject | null => {
  const content = asObject(value.content)
  const metadata = asObject(value.metadata)
  const legacyScale = finite(value.scale, 1) > 0 ? Math.min(100, finite(value.scale, 1)) : 1
  const kind = ['group', 'drawing', 'text', 'image', 'button', 'character', 'video', 'effect', 'iframe'].includes(value.kind)
    ? value.kind as StageObjectType
    : null
  if (!kind) return null
  const drawing = kind === 'drawing' ? drawingRef(content.drawing) : undefined
  if (kind === 'drawing' && !drawing) return null
  const structuralGroup = kind === 'group'
  return {
    id: value.id,
    parentId: typeof value.parentId === 'string' && value.parentId ? value.parentId : null,
    type: kind,
    name: value.name || '未命名对象',
    transform: {
      x: finite(value.x, 0),
      y: finite(value.y, 0),
      width: finite(value.width, 1),
      height: finite(value.height, 1),
      rotation: finite(value.rotation, 0),
      scaleX: finite(value.scaleX, legacyScale) > 0 ? Math.min(100, finite(value.scaleX, legacyScale)) : legacyScale,
      scaleY: finite(value.scaleY, legacyScale) > 0 ? Math.min(100, finite(value.scaleY, legacyScale)) : legacyScale,
      z: finite(value.z, 0),
      order: finite(Number.parseFloat(value.orderKey), 0),
    },
    coordinateSpace: normalizeStageObjectCoordinateSpace(value.coordinateSpace, kind),
    viewportX: normalizeStageViewportPosition(value.viewportX),
    viewportY: normalizeStageViewportPosition(value.viewportY),
    visible: value.visible !== false,
    locked: value.locked === true,
    aspectRatioLocked: kind === 'iframe' ? value.aspectRatioLocked === true : value.aspectRatioLocked !== false,
    interactive: structuralGroup ? false : value.interactive !== false,
    editable: structuralGroup ? false : value.editable === true,
    fill: typeof content.fill === 'string' ? content.fill : '#60a5fa',
    drawing,
    ...(typeof content.text === 'string' ? { text: content.text } : {}),
    ...(imageRef(content.image) ? { image: imageRef(content.image)! } : {}),
    ...(kind === 'image' && normalizeStageImageAnnotation(content.annotation)
      ? { annotation: normalizeStageImageAnnotation(content.annotation)! }
      : {}),
    content,
    ownerUserId: typeof value.ownerUserId === 'string' ? value.ownerUserId : null,
    characterIdentityId: typeof value.characterIdentityId === 'string' ? value.characterIdentityId : null,
    actions: structuralGroup ? [] : Array.isArray(value.actions) ? value.actions as StageObject['actions'] : [],
    metadata: kind === 'image' || kind === 'text'
      ? { ...metadata, entrance: normalizeStageEntranceConfig(metadata.entrance) }
      : metadata,
  }
}

// World objects keep the pre-screen-fixed wire shape; their stored viewport position is irrelevant.
const coordinateSpaceForServer = (object: StageObject): Pick<TheaterObjectSnapshot, 'coordinateSpace' | 'viewportX' | 'viewportY'> => (
  object.coordinateSpace === 'viewport'
    ? { coordinateSpace: 'viewport', viewportX: object.viewportX, viewportY: object.viewportY }
    : {}
)

const objectForServer = (object: StageObject, sceneId: string | null): TheaterObjectSnapshot => {
  const content = { ...asObject(object.content) }
  if (object.type === 'image' && object.annotation) content.annotation = clone(object.annotation)
  else delete content.annotation
  return {
    id: object.id,
    sceneId,
    parentId: object.parentId,
    kind: object.type,
    name: object.name,
    x: object.transform.x,
    y: object.transform.y,
    width: object.transform.width,
    height: object.transform.height,
    rotation: object.transform.rotation,
    scaleX: object.transform.scaleX,
    scaleY: object.transform.scaleY,
    z: object.transform.z,
    orderKey: String(object.transform.order),
    ...coordinateSpaceForServer(object),
    visible: object.visible,
    locked: object.locked,
    aspectRatioLocked: object.aspectRatioLocked,
    interactive: object.type === 'group' ? false : object.interactive,
    editable: object.type === 'group' ? false : object.editable,
    ownerUserId: object.ownerUserId || null,
    characterIdentityId: object.characterIdentityId || null,
    content: {
      ...content,
      ...(object.type === 'image' && !Object.prototype.hasOwnProperty.call(asObject(object.content), 'fill')
        ? {}
        : { fill: object.fill }),
      ...(object.text === undefined ? {} : { text: object.text }),
      ...(object.image === undefined ? {} : { image: object.image }),
      ...(object.drawing === undefined ? {} : { drawing: object.drawing }),
    },
    actions: object.type === 'group' ? [] : clone(object.actions),
    metadata: clone(object.metadata),
  }
}

const normalizeObjectSnapshots = (
  objects: Record<string, TheaterObjectSnapshot> | undefined,
  sceneId: string | null,
): Record<string, TheaterObjectSnapshot> => Object.fromEntries(
  Object.entries(objects || {}).flatMap(([id, object]) => {
    const parsed = objectFromServer({ ...object, id })
    return parsed ? [[id, objectForServer(parsed, sceneId)]] : []
  }),
)

const normalizeDocument = (snapshot: TheaterSnapshotResponse['snapshot']): TheaterDocument => ({
  activeSceneId: typeof snapshot.activeSceneId === 'string' && snapshot.activeSceneId ? snapshot.activeSceneId : null,
  liveState: serverStateFromStage(stageStateFromServer(snapshot.liveState, {})),
  sceneFolders: Array.isArray(snapshot.sceneFolders)
    ? snapshot.sceneFolders.filter((folder) => folder && typeof folder.id === 'string' && typeof folder.name === 'string' && folder.id.trim() && folder.name.trim()).map((folder) => ({ id: folder.id.trim(), name: folder.name.trim() }))
    : [],
  scenes: Object.fromEntries(Object.entries(snapshot.scenes || {}).map(([id, scene]) => [id, {
    ...scene,
    id,
    switchText: normalizeSwitchText(scene.switchText),
    folderId: typeof scene.folderId === 'string' && scene.folderId.trim() ? scene.folderId.trim() : undefined,
    published: scene.published === true,
    state: serverStateFromStage(stageStateFromServer(scene.state, {})),
    objects: normalizeObjectSnapshots(scene.objects, id),
  }])),
  persistentObjects: normalizeObjectSnapshots(snapshot.persistentObjects, null),
})

const documentFromWorkspace = (workspace: StageWorkspaceState): TheaterDocument => ({
  activeSceneId: workspace.activeSceneId || null,
  liveState: serverStateFromStage(workspace.liveState),
  sceneFolders: Array.isArray(workspace.sceneFolders) ? clone(workspace.sceneFolders) : [],
  scenes: Object.fromEntries(Object.values(workspace.scenes).map((scene) => [scene.id, {
    id: scene.id,
    name: scene.name,
    switchText: scene.switchText,
    order: scene.order,
    ...(scene.folderId ? { folderId: scene.folderId } : {}),
    locked: scene.locked,
    published: scene.published,
    state: serverStateFromStage(scene.state),
    objects: Object.fromEntries(Object.values(scene.state.sceneObjects).map((object) => [
      object.id,
      objectForServer(object, scene.id),
    ])),
  }])),
  persistentObjects: Object.fromEntries(Object.values(workspace.persistentObjects).map((object) => [
    object.id,
    objectForServer(object, null),
  ])),
})

const workspaceFromDocument = (document: TheaterDocument): StageWorkspaceState => {
  if (!Object.keys(document.scenes).length) {
    const initial = createInitialTheaterStageState()
    initial.sceneFolders = Array.isArray(document.sceneFolders) ? clone(document.sceneFolders) : []
    return initial
  }
  const scenes = Object.fromEntries(Object.values(document.scenes).map((scene) => {
    const objects = Object.fromEntries(Object.values(scene.objects).flatMap((object) => {
      const parsed = objectFromServer(object)
      return parsed ? [[object.id, parsed]] : []
    }))
    const value: StageScene = {
      id: scene.id,
      name: scene.name,
      switchText: scene.switchText,
      order: scene.order,
      ...(scene.folderId ? { folderId: scene.folderId } : {}),
      locked: scene.locked,
      published: scene.published,
      state: stageStateFromServer(scene.state, objects),
    }
    return [scene.id, value]
  }))
  const activeSceneId = document.activeSceneId && scenes[document.activeSceneId]
    ? document.activeSceneId
    : Object.values(scenes).sort((a, b) => a.order - b.order)[0].id
  const persistentObjects = Object.fromEntries(Object.values(document.persistentObjects).flatMap((object) => {
    const parsed = objectFromServer(object)
    return parsed ? [[object.id, parsed]] : []
  }))
  return {
    activeSceneId,
    liveState: clone(scenes[activeSceneId].state),
    scenes,
    sceneFolders: Array.isArray(document.sceneFolders) ? clone(document.sceneFolders) : [],
    persistentObjects,
    camera: { x: 0, y: 0, zoom: 0.5 },
    selectedObjectId: null,
  }
}

export const workspaceStateFromTheaterSnapshot = (
  snapshot: TheaterSnapshotResponse['snapshot'],
): StageWorkspaceState => workspaceFromDocument(normalizeDocument(snapshot))

const objectFields = (object: TheaterObjectSnapshot, previous: TheaterObjectSnapshot): JsonObject => {
  const values: JsonObject = {
    sceneId: object.sceneId || '',
    parentId: object.parentId || '',
    name: object.name,
    x: object.x,
    y: object.y,
    width: object.width,
    height: object.height,
    rotation: object.rotation,
    scaleX: object.scaleX ?? object.scale ?? 1,
    scaleY: object.scaleY ?? object.scale ?? 1,
    z: object.z,
    orderKey: object.orderKey,
    coordinateSpace: object.coordinateSpace || 'world',
    viewportX: object.viewportX,
    viewportY: object.viewportY,
    visible: object.visible,
    locked: object.locked,
    aspectRatioLocked: object.aspectRatioLocked,
    interactive: object.interactive,
    editable: object.editable,
    content: object.content,
    actions: object.actions,
    metadata: object.metadata,
  }
  const previousValues: JsonObject = {
    sceneId: previous.sceneId || '',
    parentId: previous.parentId || '',
    name: previous.name,
    x: previous.x,
    y: previous.y,
    width: previous.width,
    height: previous.height,
    rotation: previous.rotation,
    scaleX: previous.scaleX ?? previous.scale ?? 1,
    scaleY: previous.scaleY ?? previous.scale ?? 1,
    z: previous.z,
    orderKey: previous.orderKey,
    coordinateSpace: previous.coordinateSpace || 'world',
    viewportX: previous.viewportX,
    viewportY: previous.viewportY,
    visible: previous.visible,
    locked: previous.locked,
    aspectRatioLocked: previous.aspectRatioLocked,
    interactive: previous.interactive,
    editable: previous.editable,
    content: previous.content,
    actions: previous.actions,
    metadata: previous.metadata,
  }
  // Leaving viewport space drops viewportX/Y from the wire shape; that is not a field change.
  const fields = Object.fromEntries(Object.entries(values).filter(([key, value]) => (
    value !== undefined && !same(value, previousValues[key])
  )))
  // Reparent is a geometry operation, not just a hierarchy pointer change. Force the complete
  // target-space pose even when one numeric component happens to equal its previous value, so the
  // server can reject ambiguous parent-only writes without breaking the StageApp diff path.
  if ((object.parentId || '') !== (previous.parentId || '')) {
    const required = !object.parentId && object.coordinateSpace === 'viewport'
      ? ['viewportX', 'viewportY', 'rotation', 'scaleX', 'scaleY']
      : ['x', 'y', 'rotation', 'scaleX', 'scaleY']
    required.forEach((key) => {
      const value = values[key]
      if (value !== undefined) fields[key] = value
    })
  }
  return fields
}

const objectInput = (object: TheaterObjectSnapshot): JsonObject => ({
  id: object.id,
  parentId: object.parentId || null,
  kind: object.kind,
  name: object.name,
  x: object.x,
  y: object.y,
  width: object.width,
  height: object.height,
  rotation: object.rotation,
  scaleX: object.scaleX ?? object.scale ?? 1,
  scaleY: object.scaleY ?? object.scale ?? 1,
  z: object.z,
  orderKey: object.orderKey,
  ...(object.coordinateSpace === 'viewport'
    ? { coordinateSpace: 'viewport', viewportX: object.viewportX, viewportY: object.viewportY }
    : {}),
  visible: object.visible,
  locked: object.locked,
  aspectRatioLocked: object.aspectRatioLocked,
  interactive: object.interactive,
  editable: object.editable,
  ownerUserId: object.ownerUserId || null,
  characterIdentityId: object.characterIdentityId || null,
  content: object.content,
  actions: object.actions,
  metadata: object.metadata,
})

const allObjects = (document: TheaterDocument) => {
  const result: Record<string, TheaterObjectSnapshot> = { ...document.persistentObjects }
  Object.values(document.scenes).forEach((scene) => Object.assign(result, scene.objects))
  return result
}

const sortObjectsByParent = (objects: TheaterObjectSnapshot[]) => {
  const byId = new Map(objects.map((object) => [object.id, object]))
  const depth = (object: TheaterObjectSnapshot, seen = new Set<string>()): number => {
    if (!object.parentId || seen.has(object.id)) return 0
    const parent = byId.get(object.parentId)
    if (!parent) return 0
    seen.add(object.id)
    return depth(parent, seen) + 1
  }
  return [...objects].sort((left, right) => depth(left) - depth(right))
}

const diffDocuments = (before: TheaterDocument, after: TheaterDocument): TheaterMutation[] => {
  const mutations: TheaterMutation[] = []
  if (!same(before.sceneFolders, after.sceneFolders)) mutations.push({
    type: 'scene.folders.update',
    permission: 'stage.object.edit',
    payload: { folders: after.sceneFolders },
  })
  const beforeObjects = allObjects(before)
  const afterObjects = allObjects(after)
  const sharedSceneIDs = Object.keys(after.scenes).filter((sceneID) => Boolean(before.scenes[sceneID]))
  const scenesHaveSameMembership = sharedSceneIDs.length === Object.keys(before.scenes).length
    && sharedSceneIDs.length === Object.keys(after.scenes).length
  const sceneOrderChanged = scenesHaveSameMembership && sharedSceneIDs.some((sceneID) => (
    after.scenes[sceneID].order !== before.scenes[sceneID].order
  ))

  if (sceneOrderChanged) mutations.push({
    type: 'scene.reorder',
    permission: 'stage.object.edit',
    payload: { sceneIds: Object.values(after.scenes).sort((left, right) => left.order - right.order).map((scene) => scene.id) },
  })

  Object.values(after.scenes)
    .filter((scene) => !before.scenes[scene.id])
    .sort((left, right) => left.order - right.order)
    .forEach((scene) => {
      mutations.push({
        type: 'scene.create',
        permission: 'stage.object.edit',
        payload: { sceneId: scene.id, name: scene.name, switchText: scene.switchText, order: scene.order, ...(scene.folderId ? { folderId: scene.folderId } : {}), state: scene.state },
      })
      if (scene.published) mutations.push({
        type: 'scene.update',
        permission: 'stage.object.edit',
        payload: { sceneId: scene.id, fields: { published: true } },
      })
    })

  Object.values(after.scenes).forEach((scene) => {
    const previous = before.scenes[scene.id]
    if (!previous) return
    const fields: JsonObject = {}
    if (scene.name !== previous.name) fields.name = scene.name
    if (scene.switchText !== previous.switchText) fields.switchText = scene.switchText
    if ((scene.folderId || '') !== (previous.folderId || '')) fields.folderId = scene.folderId || ''
    if (!sceneOrderChanged && scene.order !== previous.order) fields.order = scene.order
    if (scene.locked !== previous.locked) fields.locked = scene.locked
    if (scene.published !== previous.published) fields.published = scene.published
    if (!same(scene.state, previous.state)) fields.state = scene.state
    if (Object.keys(fields).length) mutations.push({
      type: 'scene.update',
      permission: 'stage.object.edit',
      payload: { sceneId: scene.id, fields },
    })
  })

  sortObjectsByParent(Object.values(afterObjects).filter((object) => !beforeObjects[object.id])).forEach((object) => mutations.push({
    type: 'object.create',
    permission: 'stage.object.edit',
    payload: { sceneId: object.sceneId || null, object: objectInput(object) },
  }))

  const objectUpdates: { objectId: string, fields: JsonObject, isolated?: boolean }[] = []
  sortObjectsByParent(Object.values(afterObjects)).forEach((object) => {
    const previous = beforeObjects[object.id]
    if (!previous) return
    const fields = objectFields(object, previous)
    if (!Object.keys(fields).length) return
    const effect = asObject(asObject(fields.content).effect)
    const web = asObject(effect.web)
    if (object.kind === 'effect' && typeof web.html === 'string') {
      const { content, ...remainingFields } = fields
      objectUpdates.push({ objectId: object.id, fields: { content }, isolated: true })
      if (Object.keys(remainingFields).length) objectUpdates.push({ objectId: object.id, fields: remainingFields })
      return
    }
    objectUpdates.push({ objectId: object.id, fields })
  })
  let batch: typeof objectUpdates = []
  const flushObjectUpdates = () => {
    if (!batch.length) return
    const updates = batch.map(({ objectId, fields }) => ({ objectId, fields }))
    mutations.push(updates.length === 1 ? {
      type: 'object.update',
      permission: 'stage.object.edit',
      payload: updates[0],
    } : {
      type: 'object.batchUpdate',
      permission: 'stage.object.edit',
      payload: { updates },
    })
    batch = []
  }
  objectUpdates.forEach((update) => {
    if (update.isolated) {
      flushObjectUpdates()
      mutations.push({
        type: 'object.update',
        permission: 'stage.object.edit',
        payload: { objectId: update.objectId, fields: update.fields },
      })
      return
    }
    batch.push(update)
    if (batch.length >= objectBatchUpdateLimit) flushObjectUpdates()
  })
  flushObjectUpdates()

  const removedObjectIds = new Set(Object.keys(beforeObjects).filter((id) => !afterObjects[id]))
  Object.values(beforeObjects)
    .filter((object) => removedObjectIds.has(object.id) && (!object.parentId || !removedObjectIds.has(object.parentId)))
    .filter((object) => !object.sceneId || Boolean(after.scenes[object.sceneId]))
    .forEach((object) => mutations.push({
      type: 'object.delete',
      permission: 'stage.object.edit',
      payload: { objectId: object.id, cascade: true },
    }))

  Object.values(before.scenes)
    .filter((scene) => !after.scenes[scene.id])
    .forEach((scene) => mutations.push({
      type: 'scene.delete',
      permission: 'stage.object.edit',
      payload: { sceneId: scene.id, fallbackSceneId: after.activeSceneId || '' },
    }))

  if (after.activeSceneId && after.activeSceneId !== before.activeSceneId) mutations.push({
    type: 'scene.apply',
    permission: 'stage.scene.switch',
    payload: { sceneId: after.activeSceneId },
  })
  return mutations
}

// Members may move a screen-fixed editable object (viewportX/Y, like x/y) but never toggle its
// coordinateSpace; that stays a full-editor field. Keep in sync with delegatedTheaterObjectFields.
const delegatedObjectFields = new Set([
  'name', 'x', 'y', 'viewportX', 'viewportY', 'width', 'height', 'rotation', 'scaleX', 'scaleY', 'z', 'orderKey', 'content',
  'locked', 'aspectRatioLocked', 'metadata',
])
const delegatedLockedObjectFields = new Set(['locked', 'aspectRatioLocked', 'content', 'metadata'])

const canApplyMutation = (mutation: TheaterMutation, permissions: string[], baseDocument: TheaterDocument) => {
  if (permissions.includes(mutation.permission)) return true
  if (!permissions.includes('stage.object.edit.delegated')) return false
  const objects = allObjects(baseDocument)
  const updates = mutation.type === 'object.update'
    ? [mutation.payload]
    : mutation.type === 'object.batchUpdate' && Array.isArray(mutation.payload.updates)
      ? mutation.payload.updates
      : []
  if (!updates.length) return false
  return updates.every((update) => {
    const objectId = typeof update?.objectId === 'string' ? update.objectId : ''
    const object = objects[objectId]
    const fields = asObject(update?.fields)
    if (!object?.editable || !Object.keys(fields).every((field) => delegatedObjectFields.has(field))) return false
    return !object.locked || Object.keys(fields).every((field) => delegatedLockedObjectFields.has(field))
  })
}

const filterLocalSceneBrowsingMutations = (mutations: TheaterMutation[], permissions: string[]) => (
  permissions.includes('stage.scene.switch')
    ? mutations
    : mutations.filter((mutation) => mutation.type !== 'scene.apply')
)

const filterDelegatedMutation = (mutation: TheaterMutation, baseDocument: TheaterDocument): TheaterMutation | null => {
  if (mutation.type !== 'object.update' && mutation.type !== 'object.batchUpdate') return null
  const objects = allObjects(baseDocument)
  const rawUpdates = mutation.type === 'object.update'
    ? [mutation.payload]
    : Array.isArray(mutation.payload.updates) ? mutation.payload.updates : []
  const updates = rawUpdates.flatMap((update) => {
    const objectId = typeof update?.objectId === 'string' ? update.objectId : ''
    const object = objects[objectId]
    if (!object?.editable) return []
    const fields = asObject(update?.fields)
    const filtered = Object.fromEntries(Object.entries(fields).filter(([field]) => (
      delegatedObjectFields.has(field)
      && (!object.locked || delegatedLockedObjectFields.has(field))
    )))
    return Object.keys(filtered).length ? [{ objectId, fields: filtered }] : []
  })
  if (!updates.length) return null
  if (mutation.type === 'object.update' || updates.length === 1) {
    return { type: 'object.update', permission: mutation.permission, payload: updates[0] }
  }
  return { type: 'object.batchUpdate', permission: mutation.permission, payload: { updates } }
}

const errorMessage = (error: unknown) => {
  const value = error as any
  return value?.response?.data?.error?.message || value?.message || '小剧场同步失败'
}

const isRevisionConflict = (error: unknown) => {
  const value = error as any
  return value?.response?.status === 409
    && value?.response?.data?.error?.code === 'STAGE_REVISION_CONFLICT'
}

const isPermissionDenied = (error: unknown) => {
  const value = error as any
  return value?.response?.status === 403
    || value?.response?.data?.error?.code === 'STAGE_PERMISSION_DENIED'
}

export class TheaterSyncClient {
  private inputChannelId: string
  private revision = 0
  private schemaVersion = 1
  private permissions: string[] = []
  private baseDocument: TheaterDocument = normalizeDocument({})
  private stopWatch: WatchStopHandle | null = null
  private flushTimer: ReturnType<typeof setTimeout> | null = null
  private reconcileTimer: ReturnType<typeof setInterval> | null = null
  private started = false
  private applyingRemote = false
  private saving = false
  private flushAgain = false
  private pendingRemoteRevision = 0
  private hasLoaded = false
  // Scene changes, visibility mutations, and effect triggers retain request
  // order so a scene-local effect cannot race ahead of its scene switch.
  private mutationActionQueue: Promise<void> = Promise.resolve()
  private pendingEffectTriggers = new Map<string, { effectId: string, sceneId: string, revision: number, expiresAt: number }>()
  private pendingSceneAudioTriggers = new Map<string, { assetId: string, volume: number, sceneId: string, revision: number, expiresAt: number }>()
  private consecutiveConflicts = 0
  private readonly runningClueExecutions = new Set<string>()

  private theaterBase() {
    if (this.options.scopeType === 'world' || !this.options.channelId) {
      return `api/v1/worlds/${encodeURIComponent(this.options.worldId)}/theater`
    }
    return `api/v1/worlds/${encodeURIComponent(this.options.worldId)}/channels/${encodeURIComponent(this.options.channelId)}/theater`
  }

  private pendingSurfaceRevision = 0
  private surfaceAnimationEpoch = 0
  private readonly onGatewayMutation = (event: any) => this.onGatewayEvent(event, true)
  private readonly onGatewayEvent = (event: any, animateSurfaceChanges = false) => {
    const theater = event?.theater
    if (!theater || theater.worldId !== this.options.worldId || theater.channelId !== (this.options.scopeType === 'world' ? '' : this.options.channelId)) return
    const revision = finite(theater.revision, 0)
    if (revision <= this.revision) return
    if (animateSurfaceChanges) this.pendingSurfaceRevision = Math.max(this.pendingSurfaceRevision, revision)
    if (this.saving) {
      this.pendingRemoteRevision = Math.max(this.pendingRemoteRevision, revision)
      return
    }
    if (this.flushTimer) {
      this.pendingRemoteRevision = Math.max(this.pendingRemoteRevision, revision)
      void this.flushNow()
      return
    }
    void this.reload(false, undefined, false, true, animateSurfaceChanges)
  }

  private readonly onPreloadRequested = (event: any) => {
    const theater = event?.theater
    if (!theater || theater.worldId !== this.options.worldId || theater.channelId !== (this.options.scopeType === 'world' ? '' : this.options.channelId)) return
    const payload = asObject(theater.payload)
    const sceneIds = Array.isArray(payload.sceneIds)
      ? [...new Set(payload.sceneIds.filter((sceneId): sceneId is string => typeof sceneId === 'string' && Boolean(sceneId.trim())).map((sceneId) => sceneId.trim()))]
      : []
    if (!sceneIds.length) return
    this.options.onPreloadRequested?.(sceneIds, typeof payload.requestId === 'string' ? payload.requestId : '')
  }

  private readonly onPointerTrace = (event: any) => {
    const theater = event?.theater
    if (!theater || theater.worldId !== this.options.worldId || theater.channelId !== (this.options.scopeType === 'world' ? '' : this.options.channelId)) return
    const payload = asObject(theater.payload)
    const traceId = typeof payload.traceId === 'string' ? payload.traceId.trim() : ''
    const displayName = typeof payload.displayName === 'string' ? payload.displayName.trim() : ''
    const color = typeof payload.color === 'string' ? payload.color.trim() : ''
    const points = Array.isArray(payload.points)
      ? payload.points.filter((point): point is number => typeof point === 'number' && Number.isFinite(point)).slice(0, 128)
      : []
    if (!traceId || !displayName || !color || points.length < 2 || points.length % 2 !== 0) return
    this.options.onPointerTrace?.({ traceId, displayName, color, points, finished: payload.finished === true })
  }

  private readonly onEffectTriggered = (event: any) => {
    const theater = event?.theater
    if (!theater || theater.worldId !== this.options.worldId || theater.channelId !== (this.options.scopeType === 'world' ? '' : this.options.channelId)) return
    const payload = asObject(theater.payload)
    const effectId = typeof payload.effectId === 'string' ? payload.effectId.trim() : ''
    const triggerId = typeof payload.triggerId === 'string' ? payload.triggerId.trim() : ''
    const sceneId = typeof payload.sceneId === 'string' ? payload.sceneId.trim() : ''
    if (!effectId || !triggerId) return
    if (payload.stop === true) {
      for (const [id, pending] of this.pendingEffectTriggers) {
        if (pending.effectId === effectId) this.pendingEffectTriggers.delete(id)
      }
      this.options.onEffectTriggered?.(effectId, triggerId, sceneId, true)
      return
    }
    if (this.options.onEffectTriggered?.(effectId, triggerId, sceneId) === false) {
      if (this.pendingEffectTriggers.size >= 256) this.pendingEffectTriggers.delete(this.pendingEffectTriggers.keys().next().value || '')
      this.pendingEffectTriggers.set(triggerId, { effectId, sceneId, revision: finite(theater.revision, 0), expiresAt: Date.now() + 15_000 })
      void this.reload(true)
    }
  }

  private readonly onSceneAudioTriggered = (event: any) => {
    const theater = event?.theater
    if (!theater || theater.worldId !== this.options.worldId || theater.channelId !== (this.options.scopeType === 'world' ? '' : this.options.channelId)) return
    const payload = asObject(theater.payload)
    const assetId = typeof payload.assetId === 'string' ? payload.assetId.trim() : ''
    const triggerId = typeof payload.triggerId === 'string' ? payload.triggerId.trim() : ''
    const sceneId = typeof payload.sceneId === 'string' ? payload.sceneId.trim() : ''
    const volume = typeof payload.volume === 'number' && Number.isFinite(payload.volume)
      ? Math.min(1, Math.max(0, payload.volume))
      : -1
    if (!assetId || !triggerId || !sceneId || volume < 0) return
    const revision = finite(theater.revision, 0)
    if (revision > this.revision || sceneId !== this.options.store.state.activeSceneId) {
      if (this.pendingSceneAudioTriggers.size >= 64) this.pendingSceneAudioTriggers.delete(this.pendingSceneAudioTriggers.keys().next().value || '')
      this.pendingSceneAudioTriggers.set(triggerId, { assetId, volume, sceneId, revision, expiresAt: Date.now() + 15_000 })
      void this.reload(true)
      return
    }
    this.options.onSceneAudioTriggered?.(assetId, volume, triggerId, sceneId)
  }

  private flushPendingEffectTriggers() {
    const now = Date.now()
    for (const [triggerId, pending] of this.pendingEffectTriggers) {
      if (pending.expiresAt <= now) {
        this.pendingEffectTriggers.delete(triggerId)
        continue
      }
      if (pending.revision > this.revision) continue
      if (pending.sceneId && pending.sceneId !== this.options.store.state.activeSceneId) continue
      if (this.options.onEffectTriggered?.(pending.effectId, triggerId, pending.sceneId) !== false) this.pendingEffectTriggers.delete(triggerId)
    }
  }

  private flushPendingSceneAudioTriggers() {
    const now = Date.now()
    for (const [triggerId, pending] of this.pendingSceneAudioTriggers) {
      if (pending.expiresAt <= now) {
        this.pendingSceneAudioTriggers.delete(triggerId)
        continue
      }
      if (pending.revision > this.revision || pending.sceneId !== this.options.store.state.activeSceneId) continue
      this.options.onSceneAudioTriggered?.(pending.assetId, pending.volume, triggerId, pending.sceneId)
      this.pendingSceneAudioTriggers.delete(triggerId)
    }
  }

  private readonly onVisibilityTriggered = (event: any) => {
    const theater = event?.theater
    if (!theater || theater.worldId !== this.options.worldId || theater.channelId !== (this.options.scopeType === 'world' ? '' : this.options.channelId)) return
    const payload = asObject(theater.payload)
    const triggerId = typeof payload.triggerId === 'string' ? payload.triggerId.trim() : ''
    const changes = Array.isArray(payload.changes)
      ? payload.changes.reduce<TheaterVisibilityChange[]>((result, item) => {
          const value = asObject(item)
          const objectId = typeof value.objectId === 'string' ? value.objectId.trim() : ''
          if (objectId && typeof value.visible === 'boolean') result.push({ objectId, visible: value.visible })
          return result
        }, [])
      : []
    if (!triggerId || !changes.length) return
    this.options.onVisibilityTriggered?.(changes, triggerId)
  }

  private readonly onGatewayConnected = () => {
    this.pendingSurfaceRevision = 0
    this.surfaceAnimationEpoch++
    void this.subscribe()
  }

  constructor(private readonly options: TheaterSyncOptions) {
    this.inputChannelId = options.inputChannelId || options.channelId
  }

  private unregisterDialogueWriter: (() => void) | null = null

  setInputChannelId(channelId: string) {
    this.inputChannelId = channelId.trim()
  }

  getRendererState() {
    return {
      revision: this.revision,
      sceneId: this.options.store.state.activeSceneId,
      dirty: !this.hasLoaded || this.saving || this.applyingRemote
        || diffDocuments(this.baseDocument, documentFromWorkspace(this.options.store.getSnapshot())).length > 0,
    }
  }

  // Collaboration never flushes an editor draft on behalf of an MCP request.
  async ensureRendererRevision(revision: number, sceneId: string) {
    if (!this.started || this.getRendererState().dirty) throw new Error('renderer_uncommitted_edits')
    if (this.revision < revision) await this.reload()
    const state = this.getRendererState()
    if (state.dirty || state.revision !== revision || state.sceneId !== sceneId) throw new Error('renderer_revision_mismatch')
    return state
  }

  async acceptRendererActionRevision(revision: number) {
    if (!this.started || this.getRendererState().dirty) throw new Error('renderer_uncommitted_edits')
    await this.reload()
    const state = this.getRendererState()
    if (state.dirty || state.revision !== revision) throw new Error('renderer_revision_mismatch')
    return state
  }

  async start() {
    if (this.started) return
    this.started = true
    if (!this.options.readOnly) this.unregisterDialogueWriter = registerDialogueControllerWriter(this.options.worldId, patch => this.patchDialogueController(patch))
    chatEvent.on('theater.snapshot' as any, this.onGatewayEvent)
    chatEvent.on('theater.mutation.applied' as any, this.onGatewayMutation)
    chatEvent.on('theater.mutation.rejected' as any, this.onGatewayEvent)
    chatEvent.on('theater.preload.requested' as any, this.onPreloadRequested)
    chatEvent.on('theater.pointer.trace' as any, this.onPointerTrace)
    chatEvent.on('theater.effect.triggered' as any, this.onEffectTriggered)
    chatEvent.on('theater.scene.audio.triggered' as any, this.onSceneAudioTriggered)
    chatEvent.on('theater.visibility.triggered' as any, this.onVisibilityTriggered)
    chatEvent.on('connected' as any, this.onGatewayConnected)
    await this.reload()
    if (!this.started) return
    if (!this.options.readOnly) this.stopWatch = watch(() => [
      this.options.store.state.activeSceneId,
      this.options.store.state.liveState,
      this.options.store.state.scenes,
      this.options.store.state.sceneFolders,
      this.options.store.state.persistentObjects,
    ], () => this.scheduleFlush(), { deep: true, flush: 'sync' })
    await this.subscribe()
    if (!this.started) return
    if (!Object.keys(this.baseDocument.scenes).length && this.permissions.includes('stage.object.edit')) this.scheduleFlush(0)
    this.reconcileTimer = setInterval(() => { void this.reloadIfIdle() }, 30_000)
  }

  async stop() {
    if (!this.started) return
    this.started = false
    this.pendingSurfaceRevision = 0
    this.surfaceAnimationEpoch++
    this.unregisterDialogueWriter?.()
    this.unregisterDialogueWriter = null
    this.stopWatch?.()
    this.stopWatch = null
    if (this.flushTimer) clearTimeout(this.flushTimer)
    if (this.reconcileTimer) clearInterval(this.reconcileTimer)
    this.flushTimer = null
    this.reconcileTimer = null
    this.pendingEffectTriggers.clear()
    this.pendingSceneAudioTriggers.clear()
    this.runningClueExecutions.clear()
    chatEvent.off('theater.snapshot' as any, this.onGatewayEvent)
    chatEvent.off('theater.mutation.applied' as any, this.onGatewayMutation)
    chatEvent.off('theater.mutation.rejected' as any, this.onGatewayEvent)
    chatEvent.off('theater.preload.requested' as any, this.onPreloadRequested)
    chatEvent.off('theater.pointer.trace' as any, this.onPointerTrace)
    chatEvent.off('theater.effect.triggered' as any, this.onEffectTriggered)
    chatEvent.off('theater.scene.audio.triggered' as any, this.onSceneAudioTriggered)
    chatEvent.off('theater.visibility.triggered' as any, this.onVisibilityTriggered)
    chatEvent.off('connected' as any, this.onGatewayConnected)
    try {
      await this.options.sendGatewayAPI('theater.unsubscribe', {})
    } catch {
      // Connection may already be closed while leaving theater.
    }
  }

  async triggerAction(payload: StageActionTriggeredPayload) {
    if (this.options.readOnly) return false
    if (payload.action.type === 'clue.execute') return this.triggerClueExecute(payload as ClueStageActionTriggeredPayload)
    if (payload.action.type !== 'scene.apply' && payload.action.type !== 'object.toggle' && payload.action.type !== 'effect.play') {
      return this.triggerActionNow(payload)
    }
    return this.queueMutationAction(() => this.triggerActionNow(payload))
  }

  private async queueMutationAction<T>(run: () => Promise<T>) {
    const previous = this.mutationActionQueue
    let release!: () => void
    this.mutationActionQueue = new Promise<void>((resolve) => { release = resolve })
    await previous
    try {
      return await run()
    } finally {
      release()
    }
  }

  async triggerLiveText(effectId: string, stop: boolean, requestId?: string) {
    const sceneId = this.options.store.state.activeSceneId
    const channel = this.inputChannelId
    return this.queueMutationAction(async () => {
      await this.flushPendingChanges()
      if (!this.started || this.options.readOnly || channel !== this.inputChannelId || sceneId !== this.options.store.state.activeSceneId) throw new Error('场景或频道已切换')
      await api.post(`${this.theaterBase()}/actions/trigger`, {
        actionRequestId: requestId || mutationId('effect'), inputChannelId: channel,
        expectedRevision: this.revision, liveEffect: { effectId, stop },
      })
    })
  }

  async triggerSequenceScene({ sequenceId, triggerId, executionId }: StageSequenceTriggeredPayload, sceneId: string, stepId: string, loop: number) {
    return this.queueMutationAction(async () => {
      await this.flushPendingChanges()
      const post = () => {
        if (this.options.readOnly || !this.started) throw new Error('场景序列已停止')
        return api.post(`${this.theaterBase()}/actions/trigger`, {
          actionRequestId: executionId, stepId, expectedRevision: this.revision,
          inputChannelId: this.inputChannelId,
          sceneSequence: { sceneId, sequenceId, triggerId, loop },
        })
      }
      const response = await post().catch(async (error) => {
        if (!isRevisionConflict(error)) throw error
        await this.reload(true)
        return post()
      })
      const mutation = response.data?.result?.mutation
      if (this.started && mutation?.sceneMusicError) this.options.onError?.(mutation.sceneMusicError)
      this.revision = Math.max(this.revision, finite(mutation?.revision, this.revision))
      await this.reload(true)
      return this.started && !mutation?.idempotent && mutation?.payload?.sceneId === this.options.store.state.activeSceneId
    })
  }

  async triggerActionBatch(payloads: readonly StageActionTriggeredPayload[]) {
    if (this.options.readOnly) return false
    if (!payloads.length || !payloads.every((payload) => payload.action.type === 'object.toggle')) return false
    const first = payloads[0]
    return this.queueMutationAction(async () => {
      await this.waitForSaving()
      await this.flushNow()
      await this.waitForSaving()
      let response
      try {
        response = await this.postActionBatch(first, payloads)
      } catch (error) {
        if (isPermissionDenied(error)) {
          await this.reload(true, undefined, true, false)
          return true
        }
        if (!isRevisionConflict(error)) throw error
        await this.reload(true)
        response = await this.postActionBatch(first, payloads)
      }
      if (response.data?.result?.mutation?.revision !== undefined) {
        this.revision = finite(response.data.result.mutation.revision, this.revision)
      }
      this.notifyMutationVisibility(response.data?.result?.mutation)
      await this.reload(true)
      return true
    })
  }

  async flushPendingChanges() {
    await this.waitForSaving()
    await this.flushNow()
    await this.waitForSaving()
  }

  async requestPreload(sceneIds: string[]) {
    if (this.options.readOnly) return
    const normalized = [...new Set(sceneIds.map((sceneId) => sceneId.trim()).filter(Boolean))]
    if (!normalized.length) return
    await this.options.sendGatewayAPI('theater.preload', {
      worldId: this.options.worldId,
      channelId: this.options.scopeType === 'world' ? '' : this.options.channelId,
      requestId: mutationId('preload'),
      sceneIds: normalized,
    })
  }

  async requestSceneAudio(sceneId: string) {
    if (this.options.readOnly) return
    const normalizedSceneId = sceneId.trim()
    if (!normalizedSceneId) return
    await this.options.sendGatewayAPI('theater.scene.audio', {
      worldId: this.options.worldId,
      channelId: this.options.scopeType === 'world' ? '' : this.options.channelId,
      sceneId: normalizedSceneId,
      triggerId: mutationId('scene-audio'),
    })
  }

  async setConstructionScene(sceneId: string | null) {
    return this.submitRoomMutation('room.construction.set', { sceneId: sceneId?.trim() || null })
  }

  patchDialogueController(patch: DialogueControllerPatch) {
    return this.submitRoomMutation('room.dialogue.patch', structuredClone(patch))
  }

  setDialoguePosition(actorKey: string, position: DialoguePosition) {
    return this.submitRoomMutation('room.dialogue.position.set', { actorKey, position: { ...position } })
  }

  switchPublishedScene(sceneId: string) {
    return this.submitRoomMutation('scene.apply', { sceneId })
  }

  private async submitRoomMutation(type: string, payload: JsonObject) {
    if (this.options.readOnly) throw new Error('展示浮层不支持修改舞台')
    const sourceSceneId = this.options.store.state.activeSceneId
    const previous = this.mutationActionQueue
    let release!: () => void
    this.mutationActionQueue = new Promise<void>(resolve => { release = resolve })
    await previous
    try {
      await this.flushPendingChanges()
      if (!this.started) throw new Error('小剧场已关闭')
      // Hold the same saving gate used by automatic stage flushes throughout
      // retry/reload. Fields are replayed; positions are never replaced wholesale.
      this.saving = true
      for (let attempt = 0; attempt < 3; attempt++) {
        if (!this.started) throw new Error('小剧场已关闭')
        if (type === 'scene.apply' && sourceSceneId !== this.options.store.state.activeSceneId) return
        try {
          const response = await api.post(`${this.theaterBase()}/mutations`, {
            mutationId: mutationId('room'),
            ...(type === 'scene.apply' ? { inputChannelId: this.inputChannelId } : {}),
            worldId: this.options.worldId,
            channelId: this.options.scopeType === 'world' ? '' : this.options.channelId,
            expectedRevision: this.revision,
            type,
            payload,
          })
          if (!this.started) return
          if (response.data?.sceneMusicError) this.options.onError?.(response.data.sceneMusicError)
          this.revision = finite(response.data?.revision, this.revision + 1)
          await this.reload(true)
          return
        } catch (error) {
          if (!this.started || !isRevisionConflict(error) || attempt === 2) throw error
          await this.reload(true)
        }
      }
    } finally {
      this.saving = false
      release()
      const remoteChanged = this.pendingRemoteRevision > this.revision
      this.pendingRemoteRevision = 0
      if (this.started && remoteChanged) void this.reload().catch(() => undefined)
      if (this.started && this.flushAgain) { this.flushAgain = false; this.scheduleFlush(0) }
    }
  }

  async publishPointerTrace(trace: StagePointerTraceInput) {
    if (this.options.readOnly) return
    await this.options.sendGatewayAPI('theater.pointer', {
      worldId: this.options.worldId,
      channelId: this.options.scopeType === 'world' ? '' : this.options.channelId,
      inputChannelId: this.inputChannelId || this.options.channelId,
      traceId: trace.traceId,
      identityId: trace.identityId,
      variantId: trace.variantId || '',
      points: trace.points,
      finished: trace.finished,
    })
  }

  private async triggerActionNow(payload: StageActionTriggeredPayload) {
    await this.waitForSaving()
    await this.flushNow()
    await this.waitForSaving()
    let response
    try {
      response = await this.postAction(payload)
    } catch (error) {
      if (isPermissionDenied(error)) {
        await this.reload(true, undefined, true, false)
        return true
      }
      if (!isRevisionConflict(error)) throw error
      await this.reload(true)
      try {
        response = await this.postAction(payload)
      } catch (retryError) {
        if (isPermissionDenied(retryError)) {
          await this.reload(true, undefined, true, false)
          return true
        }
        throw retryError
      }
    }
    const result = response.data?.result
    if (this.started && result?.mutation?.sceneMusicError) this.options.onError?.(result.mutation.sceneMusicError)
    if (result?.mutation?.revision !== undefined) this.revision = finite(result.mutation.revision, this.revision)
    if (result?.kind === 'mutation') {
      this.notifyMutationVisibility(result.mutation)
      await this.reload(true)
    }
    if (result?.kind === 'local') {
      const action = stageActionSchema.safeParse({
        ...payload.action,
        payload: result.descriptor,
      })
      return action.success ? action.data : true
    }
    return true
  }

  private async triggerClueExecute(payload: ClueStageActionTriggeredPayload) {
    const key = `${payload.objectId}:${payload.actionId}:${payload.stepId || ''}`
    if (this.runningClueExecutions.has(key)) return true
    this.runningClueExecutions.add(key)
    try {
      for (const entry of payload.action.payload.entries) {
        if (entry.confirm) {
          const confirmed = this.options.confirmClueEntry
            ? await this.options.confirmClueEntry(entry)
            : false
          if (!confirmed) return STAGE_ACTION_CANCELLED
        }
        await this.waitForSaving()
        await this.flushNow()
        await this.waitForSaving()
        // Clue entries are intentionally not retried: a failed request stops the
        // local sequence and must remain visible to the caller.
        await this.postAction(payload, entry.id)
      }
      return true
    } finally {
      this.runningClueExecutions.delete(key)
    }
  }

  private postAction(payload: StageActionTriggeredPayload, entryId?: string) {
    return api.post(`${this.theaterBase()}/actions/trigger`, {
      actionRequestId: mutationId('action'),
      ...(payload.action.type === 'chat.send' || payload.action.type === 'chat.random-table'
        ? this.options.getChatIdentity?.()
        : {}),
      objectId: payload.objectId,
      actionId: payload.actionId,
      ...(payload.embedEvent ? { embedEvent: payload.embedEvent } : {}),
      ...(payload.stepId ? { stepId: payload.stepId } : {}),
      ...(entryId ? { entryId } : {}),
      inputChannelId: this.inputChannelId || this.options.channelId,
      expectedRevision: this.revision,
    })
  }

  private notifyMutationVisibility(mutation: unknown) {
    const value = asObject(mutation)
    const triggerId = typeof value.mutationId === 'string' ? value.mutationId.trim() : ''
    const changes = visibilityChangesFromMutation(value)
    if (triggerId && changes.length) this.options.onVisibilityTriggered?.(changes, triggerId)
  }

  private postActionBatch(first: StageActionTriggeredPayload, payloads: readonly StageActionTriggeredPayload[]) {
    return api.post(`${this.theaterBase()}/actions/trigger-batch`, {
      actionRequestId: mutationId('action-batch'),
      objectId: first.objectId,
      actionIds: payloads.map((payload) => payload.actionId),
      ...(first.embedEvent ? { embedEvent: first.embedEvent } : {}),
      expectedRevision: this.revision,
    })
  }

  private async reloadIfIdle() {
    if (!this.saving && !this.flushTimer) await this.reload()
  }

  private async waitForSaving() {
    while (this.saving) await new Promise((resolve) => setTimeout(resolve, 20))
  }

  private async reload(
    force = false,
    localChange?: { base: TheaterDocument, desired: TheaterDocument },
    silent = false,
    preserveLocalChanges = true,
    animateSurfaceChanges = false,
  ) {
    if (!this.started) return
    const surfaceAnimationEpoch = this.surfaceAnimationEpoch
    try {
      const response = await api.get<TheaterSnapshotResponse>(this.theaterBase())
      if (!this.started) return
      const data = response.data
      const nextRevision = finite(data.revision, 0)
      if (this.hasLoaded && nextRevision < this.revision) return
      this.schemaVersion = finite(data.schemaVersion, 1)
      this.permissions = Array.isArray(data.permissions) ? data.permissions.filter((item): item is string => typeof item === 'string') : []
      if (this.options.readOnly) this.permissions = this.permissions.filter(permission => permission === 'stage.view')
      this.options.onPermissionsChange?.([...this.permissions])
      this.options.onRuntimeStateChange?.({
        revision: nextRevision,
        dialogueController: data.snapshot.dialogueController || defaultDialogueController(),
        dialogueControllerTemplate: data.snapshot.dialogueControllerTemplate || null,
        constructionSceneId: typeof data.constructionSceneId === 'string' && data.constructionSceneId.trim()
          ? data.constructionSceneId.trim()
          : null,
      })
      publishDialogueController(this.options.worldId, {
        revision: nextRevision,
        controller: data.snapshot.dialogueController || defaultDialogueController(),
        template: data.snapshot.dialogueControllerTemplate || null,
      })
      if (!force && this.hasLoaded && nextRevision === this.revision) {
        this.flushPendingEffectTriggers()
        this.flushPendingSceneAudioTriggers()
        return
      }
      const remoteDocument = normalizeDocument(data.snapshot || {})
      const currentWorkspace = this.hasLoaded ? this.options.store.getSnapshot() : null
      const currentDocument = currentWorkspace ? documentFromWorkspace(currentWorkspace) : null
      const hasPendingLocalChanges = Boolean(
        !this.options.readOnly && currentDocument && diffDocuments(this.baseDocument, currentDocument).length,
      )
      const nextDocument = localChange
        ? rebaseDocument(localChange.base, localChange.desired, remoteDocument)
        : hasPendingLocalChanges && preserveLocalChanges
          ? rebaseDocument(this.baseDocument, currentDocument!, remoteDocument)
          : remoteDocument
      // A local preview is not a pending edit. Keep delegated object edits, but
      // never rebase a member's old scene selection over an authoritative switch.
      if (!this.permissions.includes('stage.scene.switch') && nextDocument.activeSceneId !== remoteDocument.activeSceneId) {
        nextDocument.activeSceneId = remoteDocument.activeSceneId
        nextDocument.liveState = remoteDocument.liveState
      }
      const shouldAnimateSurfaces = !force && this.hasLoaded && surfaceAnimationEpoch === this.surfaceAnimationEpoch
        && (animateSurfaceChanges || this.pendingSurfaceRevision > this.revision)
      this.revision = nextRevision
      if (this.pendingSurfaceRevision <= nextRevision) this.pendingSurfaceRevision = 0
      this.baseDocument = remoteDocument
      this.applyingRemote = true
      try {
        const selectedIds = [...this.options.store.selection.selectedIds]
        const primaryId = this.options.store.state.selectedObjectId
        const current = currentWorkspace
        const workspace = workspaceFromDocument(nextDocument)
        if (current) {
          workspace.camera = current.camera
          workspace.selectedObjectId = current.selectedObjectId && (
            workspace.persistentObjects[current.selectedObjectId]
            || workspace.liveState.sceneObjects[current.selectedObjectId]
          ) ? current.selectedObjectId : null
        }
        this.options.store.replaceState(workspace, shouldAnimateSurfaces)
        if (this.options.store.selection.bulkMode) {
          const validIds = selectedIds.filter((id) => (
            workspace.persistentObjects[id] || workspace.liveState.sceneObjects[id]
          ))
          this.options.store.setSelectedObjectIds(validIds, primaryId)
        }
      } finally {
        this.applyingRemote = false
      }
      this.hasLoaded = true
      this.flushPendingEffectTriggers()
      this.flushPendingSceneAudioTriggers()
    } catch (error) {
      if (!this.started) return
      if (!silent) {
        this.options.onError?.(errorMessage(error))
        throw error
      }
    }
  }

  private async subscribe() {
    if (!this.started) return
    try {
      await this.options.sendGatewayAPI('theater.subscribe', {
        worldId: this.options.worldId,
        channelId: this.options.scopeType === 'world' ? '' : this.options.channelId,
        knownRevision: this.revision,
      })
    } catch (error) {
      this.options.onError?.(errorMessage(error))
    }
  }

  private scheduleFlush(delay = 350) {
    if (!this.started || this.applyingRemote || this.options.readOnly) return
    if (this.flushTimer) clearTimeout(this.flushTimer)
    this.flushTimer = setTimeout(() => {
      this.flushTimer = null
      void this.flushNow()
    }, delay)
  }

  private async flushNow() {
    if (!this.started || this.applyingRemote || this.options.readOnly) return
    if (this.flushTimer) {
      clearTimeout(this.flushTimer)
      this.flushTimer = null
    }
    if (this.saving) {
      this.flushAgain = true
      return
    }
    const desired = documentFromWorkspace(this.options.store.getSnapshot())
    const baseAtFlush = clone(this.baseDocument)
    let mutations = diffDocuments(this.baseDocument, desired)
    mutations = filterLocalSceneBrowsingMutations(mutations, this.permissions)
    if (this.permissions.includes('stage.object.edit.delegated') && !this.permissions.includes('stage.object.edit')) {
      mutations = mutations.flatMap((mutation) => {
        const filtered = filterDelegatedMutation(mutation, this.baseDocument)
        return filtered ? [filtered] : []
      })
    }
    if (!mutations.length) {
      const shouldReload = this.pendingRemoteRevision > this.revision
      this.pendingRemoteRevision = 0
      if (shouldReload) await this.reload()
      return
    }
    const denied = mutations.find((mutation) => !canApplyMutation(mutation, this.permissions, this.baseDocument))
    // The member snapshot can lag behind local state normalization. Delegated
    // edits must reach the server, which validates current object settings and
    // permitted fields transactionally.
    if (denied && !this.permissions.includes('stage.object.edit.delegated')) {
      this.options.onError?.('当前账号没有修改该小剧场组件的权限')
      await this.reload(true, undefined, true, false)
      return
    }
    this.saving = true
    this.options.onSyncingChange?.(true)
    try {
      for (const mutation of mutations) {
        if (!this.started) return
        const response = await api.post(`${this.theaterBase()}/mutations`, {
          mutationId: mutationId('mutation'),
          worldId: this.options.worldId,
          channelId: this.options.scopeType === 'world' ? '' : this.options.channelId,
          expectedRevision: this.revision,
          type: mutation.type,
          payload: mutation.payload,
        })
        if (!this.started) return
        this.revision = finite(response.data?.revision, this.revision + 1)
      }
      this.baseDocument = this.permissions.includes('stage.scene.switch')
        ? desired
        : { ...desired, activeSceneId: baseAtFlush.activeSceneId, liveState: baseAtFlush.liveState }
      this.consecutiveConflicts = 0
    } catch (error) {
      if (!this.started) return
      const conflict = isRevisionConflict(error)
      const permissionDenied = isPermissionDenied(error)
      if (!conflict) this.options.onError?.(errorMessage(error))
      if (conflict) {
        this.flushAgain = false
        if (this.flushTimer) clearTimeout(this.flushTimer)
        this.flushTimer = null
        this.consecutiveConflicts += 1
        await this.reload(true, { base: baseAtFlush, desired })
        if (this.consecutiveConflicts <= 2) {
          this.flushAgain = true
        } else {
          this.options.onError?.('舞台状态持续冲突，本地修改已保留，请稍后重试')
        }
      } else {
        await this.reload(true, undefined, permissionDenied, !permissionDenied)
      }
    } finally {
      this.saving = false
      this.options.onSyncingChange?.(false)
      const shouldReload = this.pendingRemoteRevision > this.revision
      this.pendingRemoteRevision = 0
      const remainingMutations = filterLocalSceneBrowsingMutations(
        diffDocuments(this.baseDocument, documentFromWorkspace(this.options.store.getSnapshot())),
        this.permissions,
      )
      const hasLocalChanges = this.flushAgain
        || Boolean(this.flushTimer)
        || remainingMutations.length > 0
      if (shouldReload && !hasLocalChanges) await this.reload()
      if (this.flushAgain) {
        this.flushAgain = false
        this.scheduleFlush(0)
      }
    }
  }
}

export const theaterSyncTesting = {
  canApplyMutation,
  diffDocuments,
  documentFromWorkspace,
  filterLocalSceneBrowsingMutations,
  normalizeDocument,
  rebaseDocument,
  serverStateFromStage,
  stageStateFromServer,
  workspaceFromDocument,
}
