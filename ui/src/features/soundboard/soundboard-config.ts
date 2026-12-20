import { nanoid } from 'nanoid'
import type { AudioAsset, AudioTrackType } from '@/types/audio'

// 音效板配置只描述“怎么触发”：音源引用、名称、颜色和演出行为。
// 真实播放状态全部在 audioStudio 的叠加层中，配置里不保存任何运行时字段。
// 配置按 用户 × 世界 保存在浏览器本地，可导出/导入 JSON 在设备或 GM 之间迁移。

export type SoundboardPadMode = 'oneshot' | 'loop'
/** 单次音效再次触发时：重新开始 / 叠加新声部 / 停止。循环音效总是切换开关。 */
export type SoundboardRetrigger = 'restart' | 'overlap' | 'toggle'

export interface SoundboardPad {
  id: string
  name: string
  color: string
  assetId: string
  /** 素材名快照，素材列表尚未加载或素材被删除时用于显示。 */
  assetName: string
  /** 时长快照（秒），0 表示未知。 */
  duration: number
  mode: SoundboardPadMode
  retrigger: SoundboardRetrigger
  /** 互斥组：同组 Pad 启动时，组内其他正在播放的 Pad 渐出。空字符串表示不互斥。 */
  group: string
  volume: number
  fadeIn: number
  fadeOut: number
}

export interface SoundboardSceneEntry {
  padId: string
  volume: number
}

/** 混音场景：一组循环层及其音量；切换时未包含的循环层渐出，包含的单次音效触发一次。 */
export interface SoundboardScene {
  id: string
  name: string
  entries: SoundboardSceneEntry[]
}

export interface SoundboardBoard {
  id: string
  name: string
  /** 音效板总线增益，作用于本板所有 Pad 的广播音量。 */
  gain: number
  pads: SoundboardPad[]
  scenes: SoundboardScene[]
}

export interface SoundboardDocument {
  version: 1
  activeBoardId: string
  boards: SoundboardBoard[]
}

export interface SoundboardBehaviorPreset {
  key: 'bgm' | 'ambience' | 'sfx' | 'layered'
  label: string
  hint: string
  mode: SoundboardPadMode
  retrigger: SoundboardRetrigger
  group: string
  fadeIn: number
  fadeOut: number
  color: string
}

export const SOUNDBOARD_LIMITS = {
  boards: 12,
  pads: 64,
  scenes: 16,
  name: 40,
  group: 16,
  voicesPerPad: 4,
} as const

export const SOUNDBOARD_FILE_KIND = 'sealchat.soundboard'

/** Pad 颜色候选：取中等明度，叠加在日/夜背景上都能保持文字可读。 */
export const SOUNDBOARD_COLORS = [
  '#5b6cf0', '#3f8ef5', '#1fa5a5', '#2fa36b', '#8fa82a',
  '#d99a1e', '#e0702a', '#d9493f', '#c9408a', '#8a5bd6', '#7d8794',
] as const

export const SOUNDBOARD_BEHAVIORS: SoundboardBehaviorPreset[] = [
  { key: 'bgm', label: '背景音乐', hint: '循环 · 互斥组 BGM · 交叉渐变', mode: 'loop', retrigger: 'toggle', group: 'BGM', fadeIn: 1500, fadeOut: 2000, color: '#5b6cf0' },
  { key: 'ambience', label: '环境循环', hint: '循环 · 可叠加多层', mode: 'loop', retrigger: 'toggle', group: '', fadeIn: 2000, fadeOut: 2000, color: '#1fa5a5' },
  { key: 'sfx', label: '即时音效', hint: '单次 · 再按重新开始', mode: 'oneshot', retrigger: 'restart', group: '', fadeIn: 0, fadeOut: 150, color: '#d99a1e' },
  { key: 'layered', label: '叠加音效', hint: '单次 · 再按叠加新声部', mode: 'oneshot', retrigger: 'overlap', group: '', fadeIn: 0, fadeOut: 150, color: '#e0702a' },
]

const HEX_COLOR = /^#[0-9a-f]{6}$/i
const PAD_ID = /^[A-Za-z0-9_-]{1,24}$/

const text = (value: unknown, max: number, fallback = '') => {
  const raw = typeof value === 'string' ? value.replace(/[\u0000-\u001f\u007f]/g, ' ').trim() : ''
  return raw ? Array.from(raw).slice(0, max).join('') : fallback
}
const unit = (value: unknown, fallback: number) => {
  const num = Number(value)
  return Number.isFinite(num) ? Math.max(0, Math.min(1, num)) : fallback
}
const fade = (value: unknown, fallback: number) => {
  const num = Number(value)
  return Number.isFinite(num) ? Math.max(0, Math.min(10_000, Math.round(num))) : fallback
}
const safeId = (value: unknown) => (typeof value === 'string' && PAD_ID.test(value) ? value : newSoundboardId())

export const newSoundboardId = () => nanoid(10).replace(/[^A-Za-z0-9_-]/g, '_')

export function behaviorOf(pad: Pick<SoundboardPad, 'mode' | 'retrigger' | 'group'>): SoundboardBehaviorPreset['key'] {
  if (pad.mode === 'loop') return pad.group ? 'bgm' : 'ambience'
  return pad.retrigger === 'overlap' ? 'layered' : 'sfx'
}

/** 叠加层在工作台中呈现的语义分类，仅影响显示。 */
export function padCategory(pad: SoundboardPad): AudioTrackType {
  if (pad.mode === 'oneshot') return 'sfx'
  return pad.group ? 'music' : 'ambience'
}

/** 按时长给出新 Pad 的默认行为；用户随后可以自由修改，不与素材分类绑定。 */
export function guessBehavior(asset: Pick<AudioAsset, 'duration'> | null | undefined): SoundboardBehaviorPreset {
  const duration = Number(asset?.duration) || 0
  const key = duration >= 90 ? 'bgm' : duration >= 12 ? 'ambience' : 'sfx'
  return SOUNDBOARD_BEHAVIORS.find((item) => item.key === key)!
}

export function stripExtension(name: string) {
  return name.replace(/\.[A-Za-z0-9]{1,5}$/, '')
}

export function createPad(asset: Pick<AudioAsset, 'id' | 'name' | 'duration'>, behavior = guessBehavior(asset)): SoundboardPad {
  return {
    id: newSoundboardId(),
    name: text(stripExtension(asset.name || ''), SOUNDBOARD_LIMITS.name, '未命名'),
    color: behavior.color,
    assetId: asset.id,
    assetName: text(asset.name, 120),
    duration: Number(asset.duration) > 0 ? Number(asset.duration) : 0,
    mode: behavior.mode,
    retrigger: behavior.retrigger,
    group: behavior.group,
    volume: 0.8,
    fadeIn: behavior.fadeIn,
    fadeOut: behavior.fadeOut,
  }
}

export function applyBehavior(pad: SoundboardPad, behavior: SoundboardBehaviorPreset) {
  pad.mode = behavior.mode
  pad.retrigger = behavior.retrigger
  pad.group = behavior.group
  pad.fadeIn = behavior.fadeIn
  pad.fadeOut = behavior.fadeOut
}

export function createBoard(name = '音效板'): SoundboardBoard {
  return { id: newSoundboardId(), name: text(name, SOUNDBOARD_LIMITS.name, '音效板'), gain: 1, pads: [], scenes: [] }
}

export function createDocument(): SoundboardDocument {
  const board = createBoard()
  return { version: 1, activeBoardId: board.id, boards: [board] }
}

function normalizePad(input: unknown, seen: Set<string>): SoundboardPad | null {
  if (!input || typeof input !== 'object') return null
  const raw = input as Record<string, unknown>
  const assetId = text(raw.assetId, 256)
  if (!assetId) return null
  let id = safeId(raw.id)
  while (seen.has(id)) id = newSoundboardId()
  seen.add(id)
  const mode: SoundboardPadMode = raw.mode === 'loop' ? 'loop' : 'oneshot'
  const retrigger: SoundboardRetrigger = raw.retrigger === 'overlap' || raw.retrigger === 'toggle' ? raw.retrigger : 'restart'
  return {
    id,
    name: text(raw.name, SOUNDBOARD_LIMITS.name, '未命名'),
    color: typeof raw.color === 'string' && HEX_COLOR.test(raw.color) ? raw.color.toLowerCase() : SOUNDBOARD_COLORS[0],
    assetId,
    assetName: text(raw.assetName, 120),
    duration: Number(raw.duration) > 0 && Number.isFinite(Number(raw.duration)) ? Number(raw.duration) : 0,
    mode,
    retrigger: mode === 'loop' ? 'toggle' : retrigger,
    group: text(raw.group, SOUNDBOARD_LIMITS.group),
    volume: unit(raw.volume, 0.8),
    fadeIn: fade(raw.fadeIn, 0),
    fadeOut: fade(raw.fadeOut, 150),
  }
}

function normalizeBoard(input: unknown, seenBoards: Set<string>): SoundboardBoard | null {
  if (!input || typeof input !== 'object') return null
  const raw = input as Record<string, unknown>
  let id = safeId(raw.id)
  while (seenBoards.has(id)) id = newSoundboardId()
  seenBoards.add(id)
  const seenPads = new Set<string>()
  const pads = (Array.isArray(raw.pads) ? raw.pads : [])
    .map((pad) => normalizePad(pad, seenPads))
    .filter((pad): pad is SoundboardPad => !!pad)
    .slice(0, SOUNDBOARD_LIMITS.pads)
  const padIds = new Set(pads.map((pad) => pad.id))
  const scenes = (Array.isArray(raw.scenes) ? raw.scenes : [])
    .map((scene): SoundboardScene | null => {
      if (!scene || typeof scene !== 'object') return null
      const item = scene as Record<string, unknown>
      const entries = (Array.isArray(item.entries) ? item.entries : [])
        .map((entry) => {
          const value = entry && typeof entry === 'object' ? entry as Record<string, unknown> : {}
          const padId = typeof value.padId === 'string' ? value.padId : ''
          return padIds.has(padId) ? { padId, volume: unit(value.volume, 0.8) } : null
        })
        .filter((entry): entry is SoundboardSceneEntry => !!entry)
        .slice(0, SOUNDBOARD_LIMITS.pads)
      return { id: safeId(item.id), name: text(item.name, SOUNDBOARD_LIMITS.name, '场景'), entries }
    })
    .filter((scene): scene is SoundboardScene => !!scene)
    .slice(0, SOUNDBOARD_LIMITS.scenes)
  return { id, name: text(raw.name, SOUNDBOARD_LIMITS.name, '音效板'), gain: unit(raw.gain, 1), pads, scenes }
}

export function normalizeDocument(input: unknown): SoundboardDocument {
  const raw = input && typeof input === 'object' ? input as Record<string, unknown> : {}
  if (raw.version !== 1) return createDocument()
  const seen = new Set<string>()
  const boards = (Array.isArray(raw.boards) ? raw.boards : [])
    .map((board) => normalizeBoard(board, seen))
    .filter((board): board is SoundboardBoard => !!board)
    .slice(0, SOUNDBOARD_LIMITS.boards)
  if (!boards.length) return createDocument()
  const activeBoardId = boards.some((board) => board.id === raw.activeBoardId) ? String(raw.activeBoardId) : boards[0].id
  return { version: 1, activeBoardId, boards }
}

export const soundboardStorageKey = (userId: string, worldId: string) => `sealchat:soundboard:v1:${userId || 'anonymous'}:${worldId || 'none'}`

export function readDocument(key: string) {
  let raw: string | null = null
  try {
    raw = localStorage.getItem(key)
    return { raw, document: raw ? normalizeDocument(JSON.parse(raw)) : createDocument() }
  } catch {
    return { raw, document: createDocument() }
  }
}

export function writeDocument(key: string, doc: SoundboardDocument, previous: string | null) {
  if (localStorage.getItem(key) !== previous) throw new Error('其他页面已修改音效板，本页未保存。请先导出本板再刷新。')
  const raw = JSON.stringify(doc)
  localStorage.setItem(key, raw)
  return raw
}

export function receiveBoardCopy(key: string, jobId: string, payload: unknown) {
  // Do not let readDocument's empty-board fallback overwrite damaged or newer data.
  const raw = localStorage.getItem(key)
  const doc: SoundboardDocument | null = raw === null ? null : JSON.parse(raw)
  if (raw !== null && (!doc || doc.version !== 1 || !Array.isArray(doc.boards))) {
    throw new Error('目标世界的音效板数据无法读取')
  }
  const existing = doc?.boards.find(item => item.id === jobId)
  if (existing) return existing
  if (doc && doc.boards.length >= SOUNDBOARD_LIMITS.boards) {
    throw new Error('目标世界音效板已满，腾出位置后重试')
  }
  const board = parseBoardFile(JSON.stringify(payload))
  board.id = jobId
  const names = new Set(doc?.boards.map(item => item.name))
  const base = board.name
  for (let n = 2; names.has(board.name); n++) {
    const suffix = ` ${n}`
    board.name = Array.from(base).slice(0, SOUNDBOARD_LIMITS.name - suffix.length).join('') + suffix
  }
  const next = doc ?? { version: 1, boards: [], activeBoardId: board.id }
  next.boards.push(board)
  writeDocument(key, next, raw)
  return board
}

/** 导出单张音效板。素材以 ID 引用，导入到其他世界时需要对应素材可访问。 */
export function exportBoard(board: SoundboardBoard): string {
  return JSON.stringify({ kind: SOUNDBOARD_FILE_KIND, version: 1, exportedAt: new Date().toISOString(), board }, null, 2)
}

/** 解析导入文件（不可信输入）。导入的板与其 Pad、场景都会获得新 ID，避免与现有声部槽位冲突。 */
export function parseBoardFile(content: string): SoundboardBoard {
  let parsed: unknown
  try {
    parsed = JSON.parse(content)
  } catch {
    throw new Error('文件不是有效的 JSON')
  }
  const raw = parsed && typeof parsed === 'object' ? parsed as Record<string, unknown> : {}
  if (raw.kind !== SOUNDBOARD_FILE_KIND || raw.version !== 1) throw new Error('不是 SealChat 音效板文件')
  const board = normalizeBoard(raw.board, new Set())
  if (!board) throw new Error('音效板内容无效')
  const idMap = new Map<string, string>()
  board.id = newSoundboardId()
  board.pads.forEach((pad) => {
    const next = newSoundboardId()
    idMap.set(pad.id, next)
    pad.id = next
  })
  board.scenes.forEach((scene) => {
    scene.id = newSoundboardId()
    scene.entries = scene.entries.map((entry) => ({ ...entry, padId: idMap.get(entry.padId) || entry.padId }))
  })
  return board
}

// ===== 声部槽位 =====
// 每次触发都会创建新的叠加层槽位（声部）：远端据此可靠地重新开始单次音效，
// 循环层停止渐出时重新启动也能与旧声部交叉渐变。
// 广播：layer:sb.<padId>.<voice>；本机试听：layer:cue.<padId>.<voice>。

export type SoundboardVoiceBus = 'sb' | 'cue'
const VOICE_KEY = /^layer:(sb|cue)\.([A-Za-z0-9_-]{1,24})\.([A-Za-z0-9]{1,16})$/
let voiceCounter = 0

export function newVoiceKey(bus: SoundboardVoiceBus, padId: string) {
  voiceCounter = (voiceCounter + 1) % 1_679_616
  const voice = `${Date.now().toString(36).slice(-5)}${voiceCounter.toString(36)}`
  return `layer:${bus}.${padId}.${voice}` as const
}

export function parseVoiceKey(key: string): { bus: SoundboardVoiceBus; padId: string } | null {
  const match = VOICE_KEY.exec(key)
  return match ? { bus: match[1] as SoundboardVoiceBus, padId: match[2] } : null
}

export function formatDuration(seconds: number) {
  if (!Number.isFinite(seconds) || seconds <= 0) return '--:--'
  const total = Math.round(seconds)
  const m = Math.floor(total / 60)
  const s = total % 60
  return `${m}:${String(s).padStart(2, '0')}`
}
