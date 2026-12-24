export const REPLAY_TIMING = {
  TTS_TAIL_MS: 400,
  TEXT_BASE_MS: 1200,
  TEXT_PER_CHAR_MS: 60,
  TEXT_MAX_MS: 8000,
  STAGE_BEAT_TAIL_MS: 800,
  MIN_AUTOPLAY_MS: 300,
  FAST_FORWARD_MS: 140,
} as const

export type ReplayEntityMap = Record<string, unknown>

export interface ReplayTakeSummary {
  id: string
  channelId?: string
  channelName: string
  status: string
  startedAt: string
  stoppedAt: string | null
}

export interface ReplayChannelTakes {
  channelId?: string
  channelName: string
  isRecording: boolean
  takes: ReplayTakeSummary[]
}

export interface ReplayArchiveOverview {
  exists: boolean
  worldId: string
  worldName: string
  isAdmin: boolean
  shareEnabled: boolean
  shareSlug?: string
  recordingChannelIds: string[]
  channels: ReplayChannelTakes[]
  takes: ReplayTakeSummary[]
}

export interface ReplayPublicManifest {
  worldName: string
  channels: ReplayChannelTakes[]
  takes: ReplayTakeSummary[]
}

export interface ReplayBeatEvent {
  id: number
  kind: 'keyframe' | 'stage_diff' | 'audio' | 'fx' | string
  offsetMs: number
  payload: Record<string, unknown>
}

export interface ReplayMusic {
  id: string
  title: string
  platform: string
  url: string
  position: number
  started: number
  paused: boolean
}

export function normalizeReplayMusic(raw: unknown): ReplayMusic | null {
  if (!isRecord(raw)) return null
  const { id, title, platform, url, position, started, paused } = raw
  if (typeof id !== 'string' || !id || typeof title !== 'string' || typeof platform !== 'string' ||
    typeof url !== 'string' || typeof paused !== 'boolean' || typeof started !== 'number' ||
    typeof position !== 'number' || !Number.isSafeInteger(position) || position < 0) return null
  return { id, title, platform, url, position, started, paused }
}

export interface ReplayMessageTTS {
  status?: string
  audioUrl?: string
  audio_url?: string
  durationMs?: number
  duration_ms?: number
  durationSec?: number
  duration_sec?: number
  duration?: number
  messageRevision?: number
  segments?: Array<{
    audioUrl?: string
    audio_url?: string
    durationMs?: number
    duration_ms?: number
    duration?: number
    text?: string
  }>
  [key: string]: unknown
}

export interface ReplayMessageData {
  id: string
  content: string
  createdAt?: number
  created_at?: number
  updatedAt?: number
  displayOrder?: number
  display_order?: number
  icMode?: string
  ic_mode?: string
  isWhisper?: boolean
  isArchived?: boolean
  isDeleted?: boolean
  widgetData?: string
  widget_data?: string
  tts?: ReplayMessageTTS | null
  channel?: { id: string; name?: string }
  user?: {
    id: string
    name?: string
    nick?: string
    avatar?: string
    is_bot?: boolean
  }
  member?: {
    id?: string
    nick?: string
    avatar?: string
  }
  identity?: {
    id?: string
    sharedIdentityId?: string
    variantId?: string
    displayName?: string
    color?: string
    avatarAttachment?: string
    theaterPresentation?: Record<string, unknown> | null
    [key: string]: unknown
  }
  quote?: ReplayMessageData | null
  [key: string]: unknown
}

export interface ReplayAudioTrack {
  type: 'music' | 'ambience' | 'sfx' | string
  assetId: string | null
  format?: string
  volume: number
  muted: boolean
  solo: boolean
  fadeIn: number
  fadeOut: number
  isPlaying: boolean
  position: number
  loopEnabled: boolean
  playbackRate: number
  ended?: boolean
  playlistFolderId?: string | null
  playlistMode?: string | null
  playlistAssetIds?: string[]
  playlistIndex?: number
}

export interface ReplayAudioState {
  scopeType?: string
  scopeId?: string
  tracks: ReplayAudioTrack[]
  positionSec: number
  isPlaying: boolean
  loopEnabled: boolean
  playbackRate: number
}

export interface ReplayAudioDirective {
  mode: 'seek' | 'update'
  state: ReplayAudioState | null
  reason: 'enter' | 'jump' | 'event' | 'beat' | 'reset'
}

export interface ReplayFxPayload {
  v?: number
  effectId: string
  sceneId?: string
  triggerId: string
}

export interface ReplayBeat {
  kind: 'message' | 'stage'
  index: number
  prelude?: ReplayBeatEvent[]
  events?: ReplayBeatEvent[]
  message?: ReplayMessageData | null
  audio?: ReplayAudioState | null
  networkMusic?: ReplayMusic | null
}

const presentationLayers = ['background', 'foreground', 'particles', 'board'] as const
type PresentationLayer = typeof presentationLayers[number]
export type ReplayLayers = Partial<Record<PresentationLayer, Record<string, unknown>>>
export interface ReplayPresentationCue {
  scope: 'channel' | 'world'
  target: string
  effect?: unknown
  executionId?: string
}
export interface ReplayPageResponse {
  presentation?: {
    layers?: Partial<Record<PresentationLayer, string>>
    resources?: Record<string, Record<string, unknown>>
  }
  take: ReplayTakeSummary
  version: string
  cursor: string
  next: string
  totalBeats: number
  pageStartIndex: number
  pageStartState: ReplayEntityMap
  pageStartAudio: ReplayAudioState | null
  pageStartMusic?: ReplayMusic | null
  audioFormats?: Record<string, string>
  beats: ReplayBeat[]
}

export interface ReplayLocateResponse {
  takeId: string
  messageId: string
  version: string
  cursor: string
  beatIndex: number
  pageStartIndex: number
  totalBeats: number
}

export interface ReplayTheaterSnapshot {
  dialogueController?: Record<string, unknown> | null
  dialogueControllerTemplate?: Record<string, unknown> | null
  activeSceneId: string | null
  liveState: Record<string, unknown>
  sceneFolders: Array<{ id: string; name: string }>
  scenes: Record<string, Record<string, unknown> & { objects: Record<string, Record<string, unknown>> }>
  persistentObjects: Record<string, Record<string, unknown>>
  characters: Record<string, Record<string, unknown>>
  resources: Record<string, Record<string, unknown>>
}

export interface ReplayDataSource {
  fetchPage(takeId: string, cursor?: string, limit?: number): Promise<ReplayPageResponse>
  locateMessage(takeId: string, messageId: string): Promise<ReplayLocateResponse>
}

export interface ReplayScheduler {
  setTimeout(fn: () => void, delayMs: number): unknown
  clearTimeout(handle: unknown): void
}

export class ReplayStaleError extends Error {
  readonly code = 'theater_replay_stale'
  constructor(message = 'theater_replay_stale') {
    super(message)
    this.name = 'ReplayStaleError'
  }
}

export interface ReplayEngineState {
  presentation: ReplayLayers
  transitionMs: number
  takeId: string
  take: ReplayTakeSummary | null
  version: string
  totalBeats: number
  currentBeatIndex: number
  currentBeat: ReplayBeat | null
  currentMessage: ReplayMessageData | null
  currentAudio: ReplayAudioState | null
  currentMusic: ReplayMusic | null
  playbackPaused: boolean
  currentEntities: ReplayEntityMap
  currentSnapshot: ReplayTheaterSnapshot
  animateTransition: boolean
  preludePending: boolean
  autoplay: boolean
  fastForward: boolean
  speed: number
  loading: boolean
  error: string | null
  finished: boolean
  loadedBeats: ReplayBeat[]
  audioFormats: Record<string, string>
}

const defaultScheduler: ReplayScheduler = {
  setTimeout: (fn, delayMs) => globalThis.setTimeout(fn, delayMs),
  clearTimeout: (handle) => globalThis.clearTimeout(handle as ReturnType<typeof setTimeout>),
}

const isRecord = (val: unknown): val is Record<string, unknown> => (
  Boolean(val) && typeof val === 'object' && !Array.isArray(val)
)

const cloneEntityMap = (src: ReplayEntityMap | null | undefined): ReplayEntityMap => {
  if (!src) return {}
  return { ...src }
}

const finiteNumber = (val: unknown, fallback: number): number => (
  typeof val === 'number' && Number.isFinite(val) ? val : fallback
)

export function normalizeReplayAudioState(raw: unknown): ReplayAudioState | null {
  if (!isRecord(raw)) return null
  const topRateRaw = finiteNumber(raw.playbackRate, 1)
  const topRate = topRateRaw > 0 ? topRateRaw : 1
  const topLoop = raw.loopEnabled === true
  const topPlaying = raw.isPlaying !== false
  const fallbackPos = Math.max(0, finiteNumber(raw.positionSec, finiteNumber(raw.basePositionSec, finiteNumber(raw.position, 0))))
  const rawTracks = Array.isArray(raw.tracks) ? raw.tracks : []
  const anyTrackPos = rawTracks.some((item) => isRecord(item) && finiteNumber(item.position, 0) > 0)

  const tracks: ReplayAudioTrack[] = []
  let anyPlaying = false
  let primaryPos: number | null = null

  for (const item of rawTracks) {
    if (!isRecord(item)) continue
    const assetId = typeof item.assetId === 'string' ? item.assetId.trim() : ''
    if (!assetId) continue
    const type = typeof item.type === 'string' && item.type.trim() ? item.type.trim() : 'music'
    const trackRateRaw = finiteNumber(item.playbackRate, topRate)
    const playbackRate = trackRateRaw > 0 ? trackRateRaw : topRate
    const rawPos = finiteNumber(item.position, 0)
    const position = Math.max(0, rawPos === 0 && !anyTrackPos && fallbackPos > 0 ? fallbackPos : rawPos)
    const ended = item.ended === true
    const muted = item.muted === true
    const trackPlayingFlag = typeof item.isPlaying === 'boolean' ? item.isPlaying : topPlaying
    const isPlaying = !ended && topPlaying && trackPlayingFlag
    const playlistAssetIds = Array.isArray(item.playlistAssetIds)
      ? item.playlistAssetIds.filter((id): id is string => typeof id === 'string' && id.trim() !== '')
      : undefined
    const playlistMode = typeof item.playlistMode === 'string' && item.playlistMode.trim() ? item.playlistMode.trim() : null
    let loopEnabled = item.loopEnabled === true || topLoop
    if (playlistMode && playlistAssetIds && playlistAssetIds.length > 0) {
      loopEnabled = playlistMode === 'single'
    }
    const format = typeof item.format === 'string' && item.format.trim() ? item.format.trim().toLowerCase() : undefined
    const track: ReplayAudioTrack = {
      type,
      assetId,
      ...(format ? { format } : {}),
      volume: Math.max(0, Math.min(1, finiteNumber(item.volume, 0.8))),
      muted,
      solo: item.solo === true,
      fadeIn: Math.max(0, Math.round(finiteNumber(item.fadeIn, 0))),
      fadeOut: Math.max(0, Math.round(finiteNumber(item.fadeOut, 0))),
      isPlaying,
      position,
      loopEnabled,
      playbackRate,
      ...(ended ? { ended: true } : {}),
      ...(typeof item.playlistFolderId === 'string' ? { playlistFolderId: item.playlistFolderId } : {}),
      ...(playlistMode ? { playlistMode } : {}),
      ...(playlistAssetIds && playlistAssetIds.length > 0 ? { playlistAssetIds } : {}),
      ...(typeof item.playlistIndex === 'number' ? { playlistIndex: item.playlistIndex } : {}),
    }
    tracks.push(track)
    if (isPlaying && !muted && !ended) {
      anyPlaying = true
      if (primaryPos === null) primaryPos = position
    }
  }
  tracks.sort((a, b) => a.type.localeCompare(b.type))
  const positionSec = primaryPos !== null
    ? primaryPos
    : tracks.length > 0
      ? tracks[0].position
      : fallbackPos

  return {
    ...(typeof raw.scopeType === 'string' && raw.scopeType ? { scopeType: raw.scopeType } : {}),
    ...(typeof raw.scopeId === 'string' && raw.scopeId ? { scopeId: raw.scopeId } : {}),
    tracks,
    positionSec,
    isPlaying: anyPlaying,
    loopEnabled: topLoop,
    playbackRate: topRate,
  }
}

export function replayAudioTrackSignature(state: ReplayAudioState | null | undefined): string {
  if (!state || !Array.isArray(state.tracks) || state.tracks.length === 0) return ''
  return state.tracks
    .filter((t) => typeof t.assetId === 'string' && t.assetId.trim() !== '')
    .map((t) => `${String(t.type || '').trim()}:${String(t.assetId || '').trim()}`)
    .sort()
    .join('|')
}

export function applyReplayEventToEntities(
  entities: ReplayEntityMap,
  event: ReplayBeatEvent,
): ReplayEntityMap {
  const payload = isRecord(event.payload) ? event.payload : null
  if (!payload) return entities
  if (event.kind === 'keyframe') {
    return cloneEntityMap(isRecord(payload.entities) ? payload.entities : {})
  }
  if (event.kind === 'stage_diff') {
    const next = cloneEntityMap(entities)
    if (isRecord(payload.upsert)) {
      for (const [path, value] of Object.entries(payload.upsert)) {
        next[path] = value
      }
    }
    if (Array.isArray(payload.delete)) {
      for (const path of payload.delete) {
        if (typeof path === 'string') {
          delete next[path]
        }
      }
    }
    return next
  }
  return entities
}

export function foldReplayEvents(
  baseEntities: ReplayEntityMap,
  events: readonly ReplayBeatEvent[] | undefined,
): ReplayEntityMap {
  let state = cloneEntityMap(baseEntities)
  if (!events || events.length === 0) return state
  for (const ev of events) {
    state = applyReplayEventToEntities(state, ev)
  }
  return state
}

export function unflattenEntitiesToSnapshot(entities: ReplayEntityMap): ReplayTheaterSnapshot {
  const snapshot: ReplayTheaterSnapshot = {
    activeSceneId: null,
    liveState: {},
    sceneFolders: [],
    scenes: {},
    persistentObjects: {},
    characters: {},
    resources: {},
  }

  const pendingSceneObjects: Array<{ sceneId: string; objectId: string; obj: Record<string, unknown> }> = []

  for (const [path, value] of Object.entries(entities || {})) {
    if (path === 'root/activeSceneId') {
      snapshot.activeSceneId = typeof value === 'string' && value.trim() ? value : null
    } else if (path === 'root/liveState') {
      snapshot.liveState = isRecord(value) ? { ...value } : {}
    } else if (path === 'root/dialogueController') {
      snapshot.dialogueController = isRecord(value) ? { ...value } : null
    } else if (path === 'root/dialogueControllerTemplate') {
      snapshot.dialogueControllerTemplate = isRecord(value) ? { ...value } : null
    } else if (path === 'root/sceneFolders') {
      if (Array.isArray(value)) {
        snapshot.sceneFolders = value
          .filter((item): item is { id: string; name: string } => (
            isRecord(item) && typeof item.id === 'string' && typeof item.name === 'string'
          ))
          .map((item) => ({ id: item.id, name: item.name }))
      }
    } else if (path.startsWith('scene/')) {
      const sceneId = path.slice('scene/'.length)
      if (sceneId && isRecord(value)) {
        const existingObjects = snapshot.scenes[sceneId]?.objects || {}
        snapshot.scenes[sceneId] = {
          ...value,
          id: typeof value.id === 'string' && value.id ? value.id : sceneId,
          objects: existingObjects,
        }
      }
    } else if (path.startsWith('object/')) {
      const rest = path.slice('object/'.length)
      const slash = rest.indexOf('/')
      if (slash > 0 && slash < rest.length - 1 && isRecord(value)) {
        const sceneId = rest.slice(0, slash)
        const objectId = rest.slice(slash + 1)
        pendingSceneObjects.push({ sceneId, objectId, obj: { ...value } })
      }
    } else if (path.startsWith('persistent/')) {
      const objectId = path.slice('persistent/'.length)
      if (objectId && isRecord(value)) {
        snapshot.persistentObjects[objectId] = { ...value }
      }
    } else if (path.startsWith('character/')) {
      const charId = path.slice('character/'.length)
      if (charId && isRecord(value)) {
        snapshot.characters[charId] = { ...value }
      }
    } else if (path.startsWith('resource/')) {
      const resId = path.slice('resource/'.length)
      if (resId && isRecord(value)) {
        snapshot.resources[resId] = { ...value }
      }
    }
  }

  for (const item of pendingSceneObjects) {
    const scene = snapshot.scenes[item.sceneId]
    if (scene) {
      scene.objects[item.objectId] = item.obj
    }
  }

  return snapshot
}

export function hydrateReplayResourceUrls(
  input: unknown,
  resolveResourceUrl: (resourceId: string) => string,
): unknown {
  const walk = (node: unknown): unknown => {
    if (Array.isArray(node)) {
      return node.map(walk)
    }
    if (!isRecord(node)) {
      return node
    }
    const next: Record<string, unknown> = {}
    for (const [k, v] of Object.entries(node)) {
      next[k] = walk(v)
    }
    const resId = typeof next.resourceId === 'string' ? next.resourceId.trim() : ''
    const url = typeof next.url === 'string' ? next.url.trim() : ''
    if (resId && !url) {
      const resolved = resolveResourceUrl(resId)
      if (resolved) next.url = resolved
    }
    return next
  }

  return walk(input)
}

export function hydrateReplaySnapshotResourceUrls(
  snapshot: ReplayTheaterSnapshot,
  resolveResourceUrl: (resourceId: string) => string,
): ReplayTheaterSnapshot {
  const walk = (node: unknown) => hydrateReplayResourceUrls(node, resolveResourceUrl)
  return {
    ...snapshot,
    liveState: walk(snapshot.liveState) as Record<string, unknown>,
    scenes: Object.fromEntries(
      Object.entries(snapshot.scenes || {}).map(([id, scene]) => [
        id,
        {
          ...scene,
          state: walk(scene.state) as Record<string, unknown>,
          objects: walk(scene.objects) as Record<string, Record<string, unknown>>,
        },
      ]),
    ),
    persistentObjects: walk(snapshot.persistentObjects) as Record<string, Record<string, unknown>>,
    characters: walk(snapshot.characters) as Record<string, Record<string, unknown>>,
  }
}

export function extractVisibleText(rawContent: string | null | undefined): string {
  if (!rawContent) return ''
  const trimmed = rawContent.trim()
  if (trimmed.startsWith('{')) {
    try {
      const parsed = JSON.parse(trimmed) as unknown
      if (!isRecord(parsed) || parsed.type !== 'doc') return trimmed
      const parts: string[] = []
      const walk = (node: unknown) => {
        if (!node || typeof node !== 'object') return
        if (Array.isArray(node)) {
          node.forEach(walk)
          return
        }
        const rec = node as Record<string, unknown>
        if (typeof rec.text === 'string') parts.push(rec.text)
        if (rec.type === 'hardBreak') parts.push('\n')
        if (rec.type === 'mention' || rec.type === 'satoriMention') {
          const attrs = isRecord(rec.attrs) ? rec.attrs : {}
          parts.push(`@${attrs.name || attrs.id || '用户'}`)
        }
        if (Array.isArray(rec.content)) rec.content.forEach(walk)
        if (rec.type === 'paragraph' || rec.type === 'heading' || rec.type === 'listItem') parts.push('\n')
      }
      walk(parsed)
      return parts.join('').trim()
    } catch {
      // fall through to plain text stripping
    }
  }
  return trimmed
    .replace(/<br\s*\/?>/gi, '\n')
    .replace(/<\/(?:p|div|li|blockquote|h[1-6]|pre)>/gi, '\n')
    .replace(/<[^>]*>/g, '')
    .trim()
}

export function countVisibleCharacters(rawContent: string | null | undefined): number {
  const text = extractVisibleText(rawContent)
  return Array.from(text).length
}

export function resolveTTSDurationMs(tts: ReplayMessageTTS | null | undefined): number {
  if (!tts) return 0
  if (tts.status && tts.status !== 'ready' && tts.status !== 'done' && tts.status !== 'completed') {
    // Allow explicit duration even if status omitted; skip pending/failed.
    if (tts.status === 'pending' || tts.status === 'running' || tts.status === 'failed' || tts.status === 'error') {
      return 0
    }
  }
  const directMs = typeof tts.durationMs === 'number'
    ? tts.durationMs
    : typeof tts.duration_ms === 'number'
      ? tts.duration_ms
      : 0
  if (directMs > 0) return directMs

  const directSec = typeof tts.durationSec === 'number'
    ? tts.durationSec
    : typeof tts.duration_sec === 'number'
      ? tts.duration_sec
      : typeof tts.duration === 'number'
        ? tts.duration
        : 0
  if (directSec > 0) return directSec > 1000 ? directSec : Math.round(directSec * 1000)

  if (Array.isArray(tts.segments) && tts.segments.length > 0) {
    let total = 0
    for (const seg of tts.segments) {
      if (typeof seg.durationMs === 'number' && seg.durationMs > 0) {
        total += seg.durationMs
      } else if (typeof seg.duration_ms === 'number' && seg.duration_ms > 0) {
        total += seg.duration_ms
      } else if (typeof seg.duration === 'number' && seg.duration > 0) {
        total += seg.duration > 1000 ? seg.duration : Math.round(seg.duration * 1000)
      }
    }
    if (total > 0) return total
  }
  return 0
}

export function computeAutoplayDelayMs(beat: ReplayBeat, speed = 1): number {
  const safeSpeed = Number.isFinite(speed) && speed > 0 ? speed : 1
  if (beat.kind === 'stage') {
    const maxOffset = (beat.events || []).reduce((acc, ev) => Math.max(acc, Math.max(0, ev.offsetMs || 0)), 0)
    const raw = maxOffset + REPLAY_TIMING.STAGE_BEAT_TAIL_MS
    return Math.max(REPLAY_TIMING.MIN_AUTOPLAY_MS, Math.round(raw / safeSpeed))
  }
  const ttsMs = resolveTTSDurationMs(beat.message?.tts)
  if (ttsMs > 0) {
    return Math.max(REPLAY_TIMING.MIN_AUTOPLAY_MS, Math.round((ttsMs + REPLAY_TIMING.TTS_TAIL_MS) / safeSpeed))
  }
  const charCount = countVisibleCharacters(beat.message?.content)
  const raw = Math.min(
    REPLAY_TIMING.TEXT_MAX_MS,
    REPLAY_TIMING.TEXT_BASE_MS + charCount * REPLAY_TIMING.TEXT_PER_CHAR_MS,
  )
  return Math.max(REPLAY_TIMING.MIN_AUTOPLAY_MS, Math.round(raw / safeSpeed))
}

function isStaleError(err: unknown): boolean {
  if (err instanceof ReplayStaleError) return true
  if (isRecord(err)) {
    if (err.code === 'theater_replay_stale') return true
    if (err.status === 409) return true
    if (isRecord(err.response) && err.response.status === 409) return true
  }
  return false
}

export class ReplayEngine {
  private presentation: ReplayLayers = {}
  private transitionMs = 0
  private readonly present?: (cue: ReplayPresentationCue | null) => void
  private readonly dataSource: ReplayDataSource
  private readonly scheduler: ReplayScheduler
  private readonly pageLimit: number

  private readonly listeners = new Set<(state: ReplayEngineState) => void>()
  private readonly fxListeners = new Set<(event: ReplayBeatEvent) => void>()
  private readonly audioListeners = new Set<(directive: ReplayAudioDirective) => void>()

  private pages = new Map<number, ReplayPageResponse>()
  private beatToPageStart = new Map<number, number>()
  private messageToBeatIndex = new Map<string, number>()
  private audioFormats: Record<string, string> = {}

  private takeId = ''
  private take: ReplayTakeSummary | null = null
  private version = ''
  private totalBeats = 0
  private currentBeatIndex = -1
  private currentBeat: ReplayBeat | null = null
  private currentMessage: ReplayMessageData | null = null
  private currentAudio: ReplayAudioState | null = null
  private currentMusic: ReplayMusic | null = null
  private playbackPaused = false
  private scrubbing = false
  private pauseCluster: (() => void) | null = null
  private resumeCluster: (() => void) | null = null
  private currentEntities: ReplayEntityMap = {}
  private currentSnapshot: ReplayTheaterSnapshot = unflattenEntitiesToSnapshot({})
  private stageDirty = false
  private animateTransition = false
  private preludePending = false
  private autoplay = false
  private fastForward = false
  private speed = 1
  private loading = false
  private error: string | null = null
  private finished = false
  private messagePlaybackPending = false
  private readonly waitForMessageCompletion: boolean

  private eventTimers: unknown[] = []
  private pendingRemainingEvents: ReplayBeatEvent[] = []
  private pendingSkipInlineAudio = false
  private pendingDialogueAfterPrelude: ReplayMessageData | null = null
  private autoplayTimer: unknown | null = null
  private loadGeneration = 0
  private disposed = false

  constructor(options: {
    present?: (cue: ReplayPresentationCue | null) => void
    dataSource: ReplayDataSource
    scheduler?: ReplayScheduler
    pageLimit?: number
    waitForMessageCompletion?: boolean
  }) {
    this.dataSource = options.dataSource
    this.present = options.present
    this.scheduler = options.scheduler ?? defaultScheduler
    this.pageLimit = options.pageLimit ?? 100
    this.waitForMessageCompletion = options.waitForMessageCompletion === true
  }

  subscribe(listener: (state: ReplayEngineState) => void): () => void {
    this.listeners.add(listener)
    listener(this.getState())
    return () => {
      this.listeners.delete(listener)
    }
  }

  onFx(listener: (event: ReplayBeatEvent) => void): () => void {
    this.fxListeners.add(listener)
    return () => {
      this.fxListeners.delete(listener)
    }
  }

  onAudio(listener: (directive: ReplayAudioDirective) => void): () => void {
    this.audioListeners.add(listener)
    return () => {
      this.audioListeners.delete(listener)
    }
  }

  getState(): ReplayEngineState {
    const loadedByIndex = new Map<number, ReplayBeat>()
    const sortedStarts = Array.from(this.pages.keys()).sort((a, b) => a - b)
    for (const start of sortedStarts) {
      const page = this.pages.get(start)
      if (page) for (const beat of page.beats) loadedByIndex.set(beat.index, beat)
    }
    const loadedBeats = [...loadedByIndex.values()].sort((a, b) => a.index - b.index)
    return {
      takeId: this.takeId,
      take: this.take,
      version: this.version,
      totalBeats: this.totalBeats,
      currentBeatIndex: this.currentBeatIndex,
      currentBeat: this.currentBeat,
      currentMessage: this.currentMessage,
      currentAudio: this.currentAudio,
      currentMusic: this.currentMusic,
      presentation: this.presentation,
      transitionMs: this.transitionMs,
      playbackPaused: this.playbackPaused,
      currentEntities: this.currentEntities,
      currentSnapshot: this.currentSnapshot,
      animateTransition: this.animateTransition,
      preludePending: this.preludePending,
      autoplay: this.autoplay,
      fastForward: this.fastForward,
      speed: this.speed,
      loading: this.loading,
      error: this.error,
      finished: this.finished,
      loadedBeats,
      audioFormats: { ...this.audioFormats },
    }
  }

  setMessagePlaybackPending(messageId: string, pending: boolean): void {
    if (this.disposed || this.preludePending || this.currentMessage?.id !== messageId) return
    if (this.messagePlaybackPending === pending) return
    this.messagePlaybackPending = pending
    this.finished = !pending && this.currentBeatIndex >= this.totalBeats - 1
    this.scheduleAutoplayIfActive()
    this.emit()
  }

  async loadMoreBeats(): Promise<void> {
    if (this.disposed || this.loading || !this.takeId) return
    let targetIndex = 0
    while (this.beatToPageStart.has(targetIndex)) targetIndex++
    if (targetIndex >= this.totalBeats) return
    this.error = null
    const result = await this.ensureBeatLoaded(targetIndex, this.loadGeneration, { advanceFromCurrentOnStale: false })
    if (result.ok) this.scheduleAutoplayIfActive()
  }

  async loadTake(takeId: string, startBeatIndex = 0): Promise<void> {
    const gen = ++this.loadGeneration
    this.clearAllTimers()
    this.resetInternalState(takeId)
    this.loading = true
    this.emit()

    try {
      const page = await this.dataSource.fetchPage(takeId, undefined, this.pageLimit)
      if (this.disposed || gen !== this.loadGeneration) return
      this.storePage(page)
      this.loading = false
      this.restorePresentation(page, -1)

      if (this.totalBeats === 0) {
        this.currentEntities = cloneEntityMap(page.pageStartState)
        this.currentSnapshot = unflattenEntitiesToSnapshot(this.currentEntities)
        this.finished = true
        const startAudio = normalizeReplayAudioState(page.pageStartAudio)
        this.emitAudio('seek', startAudio, 'enter')
        this.emit()
        return
      }

      const clampedStart = Math.max(0, Math.min(startBeatIndex, this.totalBeats - 1))
      if (clampedStart === 0) {
        this.currentEntities = cloneEntityMap(page.pageStartState)
        this.currentSnapshot = unflattenEntitiesToSnapshot(this.currentEntities)
        this.stageDirty = true
        const beat0 = page.beats.find((b) => b.index === 0)
        this.currentMusic = normalizeReplayMusic(page.pageStartMusic)
        const beat0Audio = normalizeReplayAudioState(beat0?.audio)
        const startAudio = normalizeReplayAudioState(page.pageStartAudio)
        if (beat0Audio === null && startAudio !== null) {
          this.emitAudio('seek', startAudio, 'enter')
        }
        this.enterBeatSequential(0, true)
      } else {
        await this.jumpToBeat(clampedStart)
      }
    } catch (err) {
      if (this.disposed || gen !== this.loadGeneration) return
      this.loading = false
      this.error = err instanceof Error ? err.message : String(err)
      this.emit()
    }
  }

  async next(): Promise<void> {
    if (this.disposed || this.loading || this.totalBeats === 0) return

    // If current beat still has un-applied prelude/cluster events, complete them immediately first.
    if (this.pendingRemainingEvents.length > 0 || this.preludePending) {
      this.completePendingBeatEvents(true)
      this.scheduleAutoplayIfActive()
      return
    }

    const nextIdx = this.currentBeatIndex + 1
    if (nextIdx >= this.totalBeats) {
      this.finished = true
      this.autoplay = false
      this.fastForward = false
      this.clearAutoplayTimer()
      this.emit()
      return
    }

    const gen = this.loadGeneration
    const loadResult = await this.ensureBeatLoaded(nextIdx, gen, {
      advanceFromCurrentOnStale: true,
    })
    if (!loadResult.ok || this.disposed || gen !== this.loadGeneration) return

    const targetIdx = loadResult.targetIndex
    if (targetIdx >= this.totalBeats) {
      this.finished = true
      this.autoplay = false
      this.fastForward = false
      this.clearAutoplayTimer()
      this.emit()
      return
    }
    this.enterBeatSequential(targetIdx)
  }

  async prev(): Promise<void> {
    if (this.disposed || this.loading || this.totalBeats === 0) return
    const target = Math.max(0, this.currentBeatIndex - 1)
    await this.jumpToBeat(target)
  }

  async jumpToBeat(targetIndex: number): Promise<void> {
    if (this.disposed || this.totalBeats === 0) return
    const clamped = Math.max(0, Math.min(targetIndex, this.totalBeats - 1))
    this.clearAllTimers()
    const gen = ++this.loadGeneration
    this.loading = false

    const loadResult = await this.ensureBeatLoaded(clamped, gen, {
      advanceFromCurrentOnStale: false,
    })
    if (!loadResult.ok || this.disposed || gen !== this.loadGeneration) return

    const resolvedIdx = Math.max(0, Math.min(loadResult.targetIndex, this.totalBeats - 1))
    const pageStart = this.beatToPageStart.get(resolvedIdx)
    if (pageStart === undefined) return
    const page = this.pages.get(pageStart)
    if (!page) return

    // Fold directly from pageStartState through resolvedIdx (skipping intermediate animations and fx).
    let entities = cloneEntityMap(page.pageStartState)
    let targetBeat: ReplayBeat | null = null
    for (const beat of page.beats) {
      const evs = beat.kind === 'message' ? beat.prelude : beat.events
      entities = foldReplayEvents(entities, evs)
      if (beat.index === resolvedIdx) {
        targetBeat = beat
        break
      }
    }
    if (!targetBeat) return
    this.restorePresentation(page, resolvedIdx)

    this.currentBeatIndex = resolvedIdx
    this.currentBeat = targetBeat
    this.currentMessage = targetBeat.kind === 'message' ? (targetBeat.message ?? null) : null
    this.messagePlaybackPending = this.waitForMessageCompletion && Boolean(this.currentMessage)
    this.currentEntities = entities
    this.currentSnapshot = unflattenEntitiesToSnapshot(entities)
    this.stageDirty = false
    this.animateTransition = false
    this.preludePending = false
    this.pendingRemainingEvents = []
    this.pendingSkipInlineAudio = false
    this.pendingDialogueAfterPrelude = null
    this.finished = clamped >= this.totalBeats - 1 && !this.messagePlaybackPending
    const targetAudio = normalizeReplayAudioState(targetBeat.audio)
    this.currentMusic = normalizeReplayMusic(targetBeat.networkMusic)
    this.emitAudio('seek', targetAudio, 'jump')
    this.emit()
    this.scheduleAutoplayIfActive()
  }

  async jumpToMessage(messageId: string): Promise<boolean> {
    if (this.disposed || !this.takeId || !messageId) return false
    const knownIndex = this.messageToBeatIndex.get(messageId)
    if (knownIndex !== undefined) {
      await this.jumpToBeat(knownIndex)
      return true
    }

    const gen = ++this.loadGeneration
    this.clearAllTimers()
    this.loading = true
    this.emit()

    try {
      const loc = await this.dataSource.locateMessage(this.takeId, messageId)
      if (this.disposed || gen !== this.loadGeneration) return false
      if (loc.version !== this.version) {
        this.pages.clear()
        this.beatToPageStart.clear()
        this.messageToBeatIndex.clear()
        this.version = loc.version
        this.totalBeats = loc.totalBeats
      }
      const page = await this.dataSource.fetchPage(this.takeId, loc.cursor, this.pageLimit)
      if (this.disposed || gen !== this.loadGeneration) return false
      this.storePage(page)
      this.loading = false
      await this.jumpToBeat(loc.beatIndex)
      return true
    } catch (err) {
      if (this.disposed || gen !== this.loadGeneration) return false
      this.loading = false
      this.error = err instanceof Error ? err.message : String(err)
      this.emit()
      return false
    }
  }

  setScrubbing(active: boolean): void {
    if (active === this.scrubbing) return
    this.scrubbing = active
    if (active) {
      this.clearAutoplayTimer()
      this.pauseCluster?.()
    } else if (!this.playbackPaused) {
      this.resumeCluster?.()
      this.scheduleAutoplayIfActive()
    }
  }

  setAutoplay(enabled: boolean): void {
    if (!enabled && this.autoplay) {
      this.playbackPaused = true
      this.pauseCluster?.()
    } else if (enabled) {
      this.playbackPaused = false
      this.resumeCluster?.()
    }
    this.autoplay = enabled
    if (!enabled) {
      this.fastForward = false
      this.clearAutoplayTimer()
    } else if (!this.finished) {
      this.scheduleAutoplayIfActive()
    }
    this.emit()
  }

  setFastForward(enabled: boolean): void {
    if (this.fastForward && !enabled && !this.pendingRemainingEvents.length) {
      this.currentMusic = normalizeReplayMusic(this.currentBeat?.networkMusic)
    }
    this.fastForward = enabled
    if (enabled) {
      this.present?.(null)
      this.transitionMs = 0
      this.playbackPaused = false
      this.resumeCluster?.()
      this.autoplay = true
      this.clearAutoplayTimer()
      if (!this.finished) {
        this.scheduleAutoplayIfActive()
      }
    } else {
      this.clearAutoplayTimer()
      if (this.autoplay && !this.finished) {
        this.scheduleAutoplayIfActive()
      }
    }
    this.emit()
  }

  setSpeed(speed: number): void {
    if (!Number.isFinite(speed) || speed <= 0) return
    this.speed = speed
    if (this.autoplay && !this.finished) {
      this.clearAutoplayTimer()
      this.scheduleAutoplayIfActive()
    }
    this.emit()
  }

  dispose(): void {
    this.disposed = true
    this.clearAllTimers()
    this.listeners.clear()
    this.fxListeners.clear()
    this.audioListeners.clear()
  }

  private resetInternalState(takeId: string): void {
    this.present?.(null)
    this.presentation = {}
    this.transitionMs = 0
    this.pages.clear()
    this.beatToPageStart.clear()
    this.messageToBeatIndex.clear()
    this.takeId = takeId
    this.take = null
    this.version = ''
    this.totalBeats = 0
    this.currentBeatIndex = -1
    this.currentBeat = null
    this.currentMessage = null
    this.currentAudio = null
    this.currentMusic = null
    this.scrubbing = false
    this.playbackPaused = false
    this.currentEntities = {}
    this.currentSnapshot = unflattenEntitiesToSnapshot({})
    this.stageDirty = false
    this.animateTransition = false
    this.preludePending = false
    this.pendingRemainingEvents = []
    this.pendingSkipInlineAudio = false
    this.pendingDialogueAfterPrelude = null
    this.error = null
    this.finished = false
    this.messagePlaybackPending = false
    this.audioFormats = {}
  }

  private storePage(page: ReplayPageResponse): void {
    if (this.version && this.version !== page.version) {
      this.pages.clear()
      this.beatToPageStart.clear()
      this.messageToBeatIndex.clear()
      this.audioFormats = {}
    }
    this.take = page.take
    this.version = page.version
    this.totalBeats = page.totalBeats
    if (page.audioFormats && isRecord(page.audioFormats)) {
      for (const [assetId, fmt] of Object.entries(page.audioFormats)) {
        if (typeof fmt === 'string' && fmt.trim()) {
          this.audioFormats[assetId] = fmt.trim().toLowerCase()
        }
      }
    }
    this.pages.set(page.pageStartIndex, page)
    for (const beat of page.beats) {
      this.beatToPageStart.set(beat.index, page.pageStartIndex)
      if (beat.kind === 'message' && beat.message?.id) {
        this.messageToBeatIndex.set(beat.message.id, beat.index)
      }
    }
  }

  private async ensureBeatLoaded(
    targetIndex: number,
    gen: number,
    options: { advanceFromCurrentOnStale: boolean },
  ): Promise<{ ok: boolean; targetIndex: number }> {
    if (this.beatToPageStart.has(targetIndex)) {
      return { ok: true, targetIndex }
    }

    this.loading = true
    this.emit()
    try {
      const fetched = await this.fetchUntilBeatLoaded(targetIndex, gen)
      if (this.disposed || gen !== this.loadGeneration) return { ok: false, targetIndex }
      this.loading = false
      this.emit()
      return { ok: fetched, targetIndex }
    } catch (err) {
      if (this.disposed || gen !== this.loadGeneration) return { ok: false, targetIndex }
      if (isStaleError(err)) {
        return await this.recoverFromStale(targetIndex, gen, options.advanceFromCurrentOnStale)
      }
      this.loading = false
      this.error = err instanceof Error ? err.message : String(err)
      this.emit()
      return { ok: false, targetIndex }
    }
  }

  private async fetchUntilBeatLoaded(targetIndex: number, gen: number): Promise<boolean> {
    if (this.beatToPageStart.has(targetIndex)) return true
    let cursorToFetch: string | undefined
    const starts = Array.from(this.pages.keys()).sort((a, b) => a - b)
    for (let i = starts.length - 1; i >= 0; i--) {
      const p = this.pages.get(starts[i])
      if (p && p.pageStartIndex <= targetIndex && p.next) {
        cursorToFetch = p.next
        break
      }
    }
    let safety = 0
    while (!this.beatToPageStart.has(targetIndex) && safety < 200) {
      safety++
      const page = await this.dataSource.fetchPage(this.takeId, cursorToFetch, this.pageLimit)
      if (this.disposed || gen !== this.loadGeneration) return false
      this.storePage(page)
      if (this.beatToPageStart.has(targetIndex) || !page.next) {
        break
      }
      cursorToFetch = page.next
    }
    return this.beatToPageStart.has(targetIndex)
  }

  private foldStateThroughBeatOnPage(page: ReplayPageResponse, targetBeatIndex: number): ReplayEntityMap {
    let entities = cloneEntityMap(page.pageStartState)
    for (const beat of page.beats) {
      const evs = beat.kind === 'message' ? beat.prelude : beat.events
      entities = foldReplayEvents(entities, evs)
      if (beat.index === targetBeatIndex) break
    }
    return entities
  }

  private async recoverFromStale(
    fallbackIndex: number,
    gen: number,
    advanceFromCurrent: boolean,
  ): Promise<{ ok: boolean; targetIndex: number }> {
    try {
      const anchorMessageId = this.currentMessage?.id
      if (anchorMessageId) {
        try {
          const loc = await this.dataSource.locateMessage(this.takeId, anchorMessageId)
          if (this.disposed || gen !== this.loadGeneration) return { ok: false, targetIndex: fallbackIndex }
          this.pages.clear()
          this.beatToPageStart.clear()
          this.messageToBeatIndex.clear()
          const page = await this.dataSource.fetchPage(this.takeId, loc.cursor, this.pageLimit)
          if (this.disposed || gen !== this.loadGeneration) return { ok: false, targetIndex: fallbackIndex }
          this.storePage(page)

          // Re-fold state from pageStartState through the relocated anchor beat so stage & index match the new version.
          this.currentEntities = this.foldStateThroughBeatOnPage(page, loc.beatIndex)
          this.restorePresentation(page, loc.beatIndex)
          this.currentSnapshot = unflattenEntitiesToSnapshot(this.currentEntities)
          this.currentBeatIndex = loc.beatIndex
          const anchorBeat = page.beats.find((b) => b.index === loc.beatIndex) ?? null
          this.currentBeat = anchorBeat
          this.currentMessage = anchorBeat?.kind === 'message' ? (anchorBeat.message ?? null) : null
          this.currentAudio = normalizeReplayAudioState(anchorBeat?.audio ?? page.pageStartAudio)
          this.currentMusic = normalizeReplayMusic(anchorBeat ? anchorBeat.networkMusic : page.pageStartMusic)

          const nextTarget = advanceFromCurrent ? loc.beatIndex + 1 : Math.min(fallbackIndex, Math.max(0, this.totalBeats - 1))
          if (nextTarget >= this.totalBeats) {
            this.loading = false
            this.emit()
            return { ok: true, targetIndex: nextTarget }
          }
          const loadedNext = await this.fetchUntilBeatLoaded(nextTarget, gen)
          if (this.disposed || gen !== this.loadGeneration) return { ok: false, targetIndex: nextTarget }
          this.loading = false
          this.emit()
          return { ok: loadedNext, targetIndex: nextTarget }
        } catch {
          // Anchor message no longer exists (e.g. deleted/revoked): fall through to start-page fallback.
        }
      }

      this.pages.clear()
      this.beatToPageStart.clear()
      this.messageToBeatIndex.clear()
      const page = await this.dataSource.fetchPage(this.takeId, undefined, this.pageLimit)
      if (this.disposed || gen !== this.loadGeneration) return { ok: false, targetIndex: 0 }
      this.storePage(page)
      if (this.totalBeats === 0) {
        this.restorePresentation(page, -1)
        this.currentEntities = cloneEntityMap(page.pageStartState)
        this.currentSnapshot = unflattenEntitiesToSnapshot(this.currentEntities)
        this.currentBeatIndex = -1
        this.currentBeat = null
        this.currentMessage = null
        this.loading = false
        this.finished = true
        this.emit()
        return { ok: false, targetIndex: 0 }
      }
      const safeTarget = Math.max(0, Math.min(fallbackIndex, this.totalBeats - 1))
      const loadedSafe = await this.fetchUntilBeatLoaded(safeTarget, gen)
      if (this.disposed || gen !== this.loadGeneration) return { ok: false, targetIndex: safeTarget }
      // Fold up to before safeTarget so sequential entry starts from an accurate stage state.
      const targetPageStart = this.beatToPageStart.get(safeTarget)
      const targetPage = targetPageStart !== undefined ? this.pages.get(targetPageStart) : undefined
      if (targetPage) {
        this.restorePresentation(targetPage, safeTarget - 1)
        let base = cloneEntityMap(targetPage.pageStartState)
        for (const beat of targetPage.beats) {
          if (beat.index >= safeTarget) break
          const evs = beat.kind === 'message' ? beat.prelude : beat.events
          base = foldReplayEvents(base, evs)
        }
        this.currentEntities = base
        this.currentSnapshot = unflattenEntitiesToSnapshot(base)
      }
      this.loading = false
      this.emit()
      return { ok: loadedSafe, targetIndex: safeTarget }
    } catch (err) {
      this.loading = false
      this.error = err instanceof Error ? err.message : String(err)
      this.emit()
      return { ok: false, targetIndex: fallbackIndex }
    }
  }

  private enterBeatSequential(beatIndex: number, isInitialEnter = false): void {
    const pageStart = this.beatToPageStart.get(beatIndex)
    if (pageStart === undefined) return
    const page = this.pages.get(pageStart)
    const beat = page?.beats.find((b) => b.index === beatIndex)
    if (!beat) return

    this.clearEventTimers()
    this.clearAutoplayTimer()

    this.currentBeatIndex = beatIndex
    this.currentBeat = beat
    this.messagePlaybackPending = this.waitForMessageCompletion && beat.kind === 'message' && Boolean(beat.message)
    this.animateTransition = true
    this.finished = beatIndex >= this.totalBeats - 1 && !((beat.kind === 'message' ? beat.prelude : beat.events)?.length)

    const events = (beat.kind === 'message' ? beat.prelude : beat.events) || []
    if (!events.some(ev => ev.kind === 'network_music')) {
      if (isInitialEnter || beat.networkMusic?.id !== this.currentMusic?.id) {
        this.currentMusic = normalizeReplayMusic(beat.networkMusic)
      }
    }
    const hasInlineAudioEvent = events.some((ev) => ev.kind === 'audio')
    const beatAudio = normalizeReplayAudioState(beat.audio)
    let skipInlineAudio = false
    if (isInitialEnter && beatAudio !== null) {
      // Entering the initial beat uses server-positioned beat.audio so enter and jump stay identical.
      this.emitAudio('seek', beatAudio, 'enter')
      skipInlineAudio = true
    } else if (!hasInlineAudioEvent) {
      this.reconcileBeatAudioWithoutEvent(beat, isInitialEnter)
    }

    if (beat.kind === 'message') {
      if (events.length === 0) {
        this.preludePending = false
        this.currentMessage = beat.message ?? null
        this.finished = beatIndex >= this.totalBeats - 1 && !this.messagePlaybackPending
        this.emit()
        this.scheduleAutoplayIfActive()
        return
      }
      // Play prelude first, then reveal dialogue message.
      this.preludePending = true
      this.currentMessage = null
      this.pendingDialogueAfterPrelude = beat.message ?? null
      this.scheduleClusterEvents(events, () => {
        this.preludePending = false
        this.currentMessage = this.pendingDialogueAfterPrelude
        this.pendingDialogueAfterPrelude = null
        this.finished = this.currentBeatIndex >= this.totalBeats - 1 && !this.messagePlaybackPending
        this.emit()
        this.scheduleAutoplayIfActive()
      }, skipInlineAudio)
      this.emit()
      return
    }

    // Stage beat: hide dialogue (or leave clear) and run events by offsetMs.
    this.preludePending = false
    this.currentMessage = null
    if (events.length === 0) {
      this.finished = beatIndex >= this.totalBeats - 1
      this.emit()
      this.scheduleAutoplayIfActive()
      return
    }
    this.scheduleClusterEvents(events, () => {
      this.finished = this.currentBeatIndex >= this.totalBeats - 1
      this.emit()
      this.scheduleAutoplayIfActive()
    }, skipInlineAudio)
    this.emit()
  }

  private reconcileBeatAudioWithoutEvent(beat: ReplayBeat, isInitialEnter: boolean): void {
    const nextAudio = normalizeReplayAudioState(beat.audio)
    if (isInitialEnter) {
      if (nextAudio !== null && replayAudioTrackSignature(nextAudio) !== replayAudioTrackSignature(this.currentAudio)) {
        this.emitAudio('seek', nextAudio, 'enter')
      } else if (nextAudio !== null && this.currentAudio === null) {
        this.emitAudio('seek', nextAudio, 'enter')
      }
      return
    }
    const prevSig = replayAudioTrackSignature(this.currentAudio)
    const nextSig = replayAudioTrackSignature(nextAudio)
    if (prevSig !== nextSig) {
      this.emitAudio('seek', nextAudio, 'beat')
    }
  }

  private scheduleClusterEvents(
    events: readonly ReplayBeatEvent[],
    onDone: () => void,
    skipInlineAudio = false,
  ): void {
    this.pendingRemainingEvents = [...events]
    this.pendingSkipInlineAudio = skipInlineAudio
    const safeSpeed = this.fastForward ? Math.max(this.speed, 4) : (this.speed > 0 ? this.speed : 1)
    let elapsedMs = 0

    // Execute strictly in placement order via a single serial timer so out-of-order offsets never invert stage folding.
    const drainDue = () => {
      while (this.pendingRemainingEvents.length > 0) {
        const next = this.pendingRemainingEvents[0]
        const targetMs = Math.max(elapsedMs, Math.max(0, Math.round((next.offsetMs || 0) / safeSpeed)))
        const delta = targetMs - elapsedMs
        if (delta > 0) {
          const fire = () => {
            if (this.disposed) return
            this.pauseCluster = null
            this.eventTimers = []
            elapsedMs = targetMs
            drainDue()
            if (this.pendingRemainingEvents.length > 0) {
              this.emit()
            }
          }
          const arm = (remaining: number) => {
            this.resumeCluster = null
            const start = Date.now()
            const handle = this.scheduler.setTimeout(fire, remaining)
            this.eventTimers = [handle]
            this.pauseCluster = () => {
              this.scheduler.clearTimeout(handle)
              this.eventTimers = []
              this.pauseCluster = null
              const left = Math.max(0, remaining - (Date.now() - start))
              this.resumeCluster = () => arm(left)
            }
          }
          arm(delta)
          if (this.playbackPaused || this.scrubbing) this.pauseCluster?.()
          return
        }
        this.pendingRemainingEvents.shift()
        this.applySingleEvent(next, !this.fastForward, skipInlineAudio)
      }
      this.pendingSkipInlineAudio = false
      this.clearEventTimers()
      onDone()
    }

    drainDue()
  }

  private completePendingBeatEvents(emitFx: boolean): void {
    this.clearEventTimers()
    const rest = this.pendingRemainingEvents
    const skipAudio = this.pendingSkipInlineAudio
    this.pendingRemainingEvents = []
    this.pendingSkipInlineAudio = false
    for (const ev of rest) {
      this.applySingleEvent(ev, emitFx && !this.fastForward, skipAudio)
    }
    if (this.preludePending) {
      this.preludePending = false
      this.currentMessage = this.pendingDialogueAfterPrelude
      this.pendingDialogueAfterPrelude = null
    }
    this.finished = this.currentBeatIndex >= this.totalBeats - 1 && !this.messagePlaybackPending
    this.emit()
  }

  private patchPresentation(page: ReplayPageResponse, layers: unknown): void {
    if (!isRecord(layers)) return
    const next = { ...this.presentation }
    for (const name of presentationLayers) {
      if (!(name in layers)) continue
      const ref = layers[name]
      const resource = typeof ref === 'string' && ref ? page.presentation?.resources?.[ref] : undefined
      if (isRecord(resource)) next[name] = resource
      else delete next[name]
    }
    this.presentation = next
  }

  private restorePresentation(page: ReplayPageResponse, through: number): void {
    this.present?.(null)
    this.presentation = {}
    this.transitionMs = 0
    this.patchPresentation(page, page.presentation?.layers)
    for (const beat of page.beats) {
      if (beat.index > through) break
      for (const ev of (beat.kind === 'message' ? beat.prelude : beat.events) ?? []) {
        if (ev.kind === 'presentation' && ev.payload.op === 'patch') this.patchPresentation(page, ev.payload.layers)
      }
    }
  }

  private applySingleEvent(ev: ReplayBeatEvent, emitFx: boolean, skipInlineAudio = false): void {
    if (ev.kind === 'keyframe' || ev.kind === 'stage_diff') {
      this.currentEntities = applyReplayEventToEntities(this.currentEntities, ev)
      this.currentSnapshot = unflattenEntitiesToSnapshot(this.currentEntities)
      this.stageDirty = true
      this.animateTransition = true
    } else if (ev.kind === 'presentation') {
      const page = this.pages.get(this.beatToPageStart.get(this.currentBeatIndex) ?? -1)
      if (!page) return
      const { op, layers, transitionMs, scope, target, ref, executionId } = ev.payload
      if (op === 'patch') {
        this.patchPresentation(page, layers)
        this.transitionMs = emitFx && !this.fastForward && typeof transitionMs === 'number' ? transitionMs / this.speed : 0
      } else if (scope === 'world' || scope === 'channel') {
        if (op === 'stop') this.present?.({ scope, target: typeof target === 'string' ? target : '' })
        if (op === 'play' && emitFx && !this.fastForward && typeof ref === 'string' && typeof executionId === 'string' && typeof target === 'string') {
          const effect = page.presentation?.resources?.[ref]
          if (effect) this.present?.({ scope, target, effect, executionId })
        }
      }
    } else if (ev.kind === 'network_music') {
      this.currentMusic = normalizeReplayMusic(ev.payload?.current)
      const at = ev.payload?.at
      if (this.currentMusic && !this.currentMusic.paused && typeof at === 'number' && Number.isSafeInteger(at)) {
        this.currentMusic.position += Math.max(0, at - this.currentMusic.started)
      }
    } else if (ev.kind === 'audio') {
      if (skipInlineAudio) return
      const nextAudio = normalizeReplayAudioState(ev.payload)
      if (nextAudio !== null) {
        const prevSig = replayAudioTrackSignature(this.currentAudio)
        const nextSig = replayAudioTrackSignature(nextAudio)
        if (prevSig !== nextSig) {
          this.emitAudio('seek', nextAudio, 'event')
        } else {
          this.emitAudio('update', nextAudio, 'event')
        }
      }
    } else if (ev.kind === 'fx' && emitFx && !this.fastForward) {
      if (this.stageDirty) {
        this.emit()
      }
      for (const listener of this.fxListeners) {
        listener(ev)
      }
    }
  }

  private emitAudio(
    mode: ReplayAudioDirective['mode'],
    state: ReplayAudioState | null,
    reason: ReplayAudioDirective['reason'],
  ): void {
    this.currentAudio = state
    const directive: ReplayAudioDirective = { mode, state, reason }
    for (const listener of this.audioListeners) {
      listener(directive)
    }
  }

  private scheduleAutoplayIfActive(): void {
    this.clearAutoplayTimer()
    if (!this.autoplay || this.disposed || this.loading || this.scrubbing || this.preludePending || this.pendingRemainingEvents.length > 0) {
      return
    }
    if (this.currentBeatIndex >= this.totalBeats - 1 || !this.currentBeat) {
      return
    }
    if (!this.fastForward && this.waitForMessageCompletion && this.messagePlaybackPending) return
    const safeSpeed = Number.isFinite(this.speed) && this.speed > 0 ? this.speed : 1
    // Stage beat cluster offsets have already elapsed before scheduleAutoplayIfActive runs;
    // wait only the tail delay so total beat duration equals (maxOffset + STAGE_BEAT_TAIL_MS) / speed.
    const delay = this.fastForward
      ? REPLAY_TIMING.FAST_FORWARD_MS
      : this.currentBeat.kind === 'stage'
        ? Math.max(REPLAY_TIMING.MIN_AUTOPLAY_MS, Math.round(REPLAY_TIMING.STAGE_BEAT_TAIL_MS / safeSpeed))
        : this.waitForMessageCompletion
          ? Math.round(REPLAY_TIMING.TTS_TAIL_MS / safeSpeed)
          : computeAutoplayDelayMs(this.currentBeat, safeSpeed)
    this.autoplayTimer = this.scheduler.setTimeout(() => {
      this.autoplayTimer = null
      if (!this.disposed && this.autoplay) {
        void this.next()
      }
    }, delay)
  }

  private clearEventTimers(): void {
    this.pauseCluster = this.resumeCluster = null
    for (const handle of this.eventTimers) {
      this.scheduler.clearTimeout(handle)
    }
    this.eventTimers = []
  }

  private clearAutoplayTimer(): void {
    if (this.autoplayTimer !== null) {
      this.scheduler.clearTimeout(this.autoplayTimer)
      this.autoplayTimer = null
    }
  }

  private clearAllTimers(): void {
    this.clearEventTimers()
    this.clearAutoplayTimer()
    this.pendingRemainingEvents = []
    this.pendingSkipInlineAudio = false
    this.pendingDialogueAfterPrelude = null
    this.preludePending = false
  }

  private emit(): void {
    this.stageDirty = false
    const snap = this.getState()
    for (const listener of this.listeners) {
      listener(snap)
    }
  }
}
