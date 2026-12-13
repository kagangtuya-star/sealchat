import { normalizeWorkbenchDevicePreference, type WorkbenchDevicePreference } from './device'
import { sanitizeWorkbenchLayout } from './layout'
import type { WorkbenchLayout } from './types'

// 三类状态的第三类：每个用户在本浏览器的本地显示状态（折叠、展开、移动端标签、已读聚焦、未保存草稿）。
// 布局定义与 GM 展示状态在服务端；这里的任何内容都不会影响其他成员。

const VIEW_PREFIX = 'sealchat:workbench-view:v1:'
const DRAFT_PREFIX = 'sealchat:workbench-draft:v1:'
/** 浏览布局的手动选择（auto / desktop / mobile），按用户、按浏览器，对所有布局频道生效。 */
const DEVICE_PREFIX = 'sealchat:workbench-device:v1:'
const MAX_IDS = 64

export type WorkbenchMinimalToolbarOrientation = 'horizontal' | 'vertical'

export interface WorkbenchMinimalToolbarPosition {
  /** 相对面板可用拖动范围的横向比例 [0, 1]（0 为左缘，1 为右缘）。 */
  rx: number
  /** 相对面板可用拖动范围的纵向比例 [0, 1]（0 为上缘，1 为下缘）。 */
  ry: number
}

export interface WorkbenchPanelToolbarPref {
  orientation?: WorkbenchMinimalToolbarOrientation
  position?: WorkbenchMinimalToolbarPosition
}

export interface WorkbenchLocalViewState {
  collapsed: string[]
  focusedPanelId: string
  mobilePanelId: string
  /** 已在本地退出的 GM 聚焦（按 spotlight.at 识别，新的聚焦会再次显示）。 */
  dismissedSpotlightAt: number
  /** 极简面板右上角悬浮工具栏的本地方向与拖动位置偏好（按 panelId 索引）。 */
  toolbarPrefs?: Record<string, WorkbenchPanelToolbarPref>
}

export interface WorkbenchDraft {
  baseRevision: number
  savedAt: number
  layout: WorkbenchLayout
}

const storage = () => {
  try { return typeof window === 'undefined' ? null : window.localStorage } catch { return null }
}

const scopeKey = (userId: string, channelId: string) => `${encodeURIComponent(userId)}:${encodeURIComponent(channelId)}`

const clamp01 = (value: number) => Math.min(1, Math.max(0, value))

export const sanitizeToolbarPrefs = (raw: unknown): Record<string, WorkbenchPanelToolbarPref> | undefined => {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return undefined
  const out: Record<string, WorkbenchPanelToolbarPref> = {}
  let count = 0
  for (const [id, entry] of Object.entries(raw as Record<string, unknown>)) {
    if (!id || count >= MAX_IDS || !entry || typeof entry !== 'object' || Array.isArray(entry)) continue
    const candidate = entry as Record<string, unknown>
    const pref: WorkbenchPanelToolbarPref = {}
    if (candidate.orientation === 'vertical') pref.orientation = 'vertical'
    if (candidate.position && typeof candidate.position === 'object' && !Array.isArray(candidate.position)) {
      const pos = candidate.position as Record<string, unknown>
      if (typeof pos.rx === 'number' && Number.isFinite(pos.rx) && typeof pos.ry === 'number' && Number.isFinite(pos.ry)) {
        pref.position = { rx: clamp01(pos.rx), ry: clamp01(pos.ry) }
      }
    }
    if (pref.orientation || pref.position) {
      out[id] = pref
      count += 1
    }
  }
  return count > 0 ? out : undefined
}

export const emptyWorkbenchViewState = (): WorkbenchLocalViewState => ({
  collapsed: [],
  focusedPanelId: '',
  mobilePanelId: '',
  dismissedSpotlightAt: 0,
})

export const readWorkbenchViewState = (userId: string, channelId: string): WorkbenchLocalViewState => {
  const fallback = emptyWorkbenchViewState()
  if (!userId || !channelId) return fallback
  try {
    const raw = JSON.parse(storage()?.getItem(VIEW_PREFIX + scopeKey(userId, channelId)) || 'null')
    if (!raw || typeof raw !== 'object') return fallback
    const ids = (value: unknown) => (Array.isArray(value) ? value.filter((id): id is string => typeof id === 'string' && !!id).slice(0, MAX_IDS) : [])
    const toolbarPrefs = sanitizeToolbarPrefs(raw.toolbarPrefs)
    return {
      collapsed: ids(raw.collapsed),
      focusedPanelId: typeof raw.focusedPanelId === 'string' ? raw.focusedPanelId : '',
      mobilePanelId: typeof raw.mobilePanelId === 'string' ? raw.mobilePanelId : '',
      dismissedSpotlightAt: Number.isFinite(raw.dismissedSpotlightAt) ? Number(raw.dismissedSpotlightAt) : 0,
      ...(toolbarPrefs ? { toolbarPrefs } : {}),
    }
  } catch {
    return fallback
  }
}

export const writeWorkbenchViewState = (userId: string, channelId: string, state: WorkbenchLocalViewState) => {
  if (!userId || !channelId) return
  try {
    const toolbarPrefs = sanitizeToolbarPrefs(state.toolbarPrefs)
    const payload: WorkbenchLocalViewState = {
      collapsed: state.collapsed.slice(0, MAX_IDS),
      focusedPanelId: state.focusedPanelId,
      mobilePanelId: state.mobilePanelId,
      dismissedSpotlightAt: state.dismissedSpotlightAt,
      ...(toolbarPrefs ? { toolbarPrefs } : {}),
    }
    storage()?.setItem(VIEW_PREFIX + scopeKey(userId, channelId), JSON.stringify(payload))
  } catch {
    // 隐私模式或存储策略可能禁用持久化；本地显示状态丢失不影响功能。
  }
}

export const readWorkbenchDraft = (userId: string, channelId: string): WorkbenchDraft | null => {
  if (!userId || !channelId) return null
  try {
    const raw = JSON.parse(storage()?.getItem(DRAFT_PREFIX + scopeKey(userId, channelId)) || 'null')
    if (!raw || typeof raw !== 'object') return null
    return {
      baseRevision: Number(raw.baseRevision) || 0,
      savedAt: Number(raw.savedAt) || 0,
      layout: sanitizeWorkbenchLayout(raw.layout).layout,
    }
  } catch {
    return null
  }
}

export const writeWorkbenchDraft = (userId: string, channelId: string, draft: WorkbenchDraft | null) => {
  if (!userId || !channelId) return
  try {
    const key = DRAFT_PREFIX + scopeKey(userId, channelId)
    if (draft) storage()?.setItem(key, JSON.stringify(draft))
    else storage()?.removeItem(key)
  } catch {
    // 同上。
  }
}

export const readWorkbenchDevicePreference = (userId: string): WorkbenchDevicePreference => {
  if (!userId) return 'auto'
  try {
    return normalizeWorkbenchDevicePreference(storage()?.getItem(DEVICE_PREFIX + encodeURIComponent(userId)))
  } catch {
    return 'auto'
  }
}

export const writeWorkbenchDevicePreference = (userId: string, preference: WorkbenchDevicePreference) => {
  if (!userId) return
  try {
    const key = DEVICE_PREFIX + encodeURIComponent(userId)
    if (preference === 'auto') storage()?.removeItem(key)
    else storage()?.setItem(key, preference)
  } catch {
    // 同上。
  }
}
