import type { InternalSurfaceType } from '@/utils/internalSurfaceLink'
import type { WebPresentation } from '@/features/web-presentation/webPresentation'

export type TheaterFloatingWindowSource = 'internal' | 'web' | 'chat'

export const MAX_PERSISTED_WINDOWS = 32

const storageNames = {
  stage: 'theater-floating-windows',
  viewport: 'internal-floating-windows',
  workbench: 'workbench-floating-windows',
}

export const floatingWindowStorage = (mode: keyof typeof storageNames, worldId: string, channelId: string, userId: string) => {
  if (!worldId || !channelId || !userId) return null
  const prefix = `sealchat:${storageNames[mode]}`
  const scope = `${encodeURIComponent(worldId)}:${encodeURIComponent(channelId)}`
  return {
    key: `${prefix}:v2:${encodeURIComponent(userId)}:${scope}`,
    legacyKey: mode === 'workbench' ? null : `${prefix}:v1:${scope}`,
  }
}

export const readFloatingWindowEntries = (storage: Storage, keys: NonNullable<ReturnType<typeof floatingWindowStorage>>): unknown[] => {
  const current = storage.getItem(keys.key)
  const raw = current ?? (keys.legacyKey && storage.getItem(keys.legacyKey))
  if (!raw) return []
  const entries: unknown = JSON.parse(raw)
  if (!Array.isArray(entries)) return []
  const windows: unknown[] = entries.slice(0, MAX_PERSISTED_WINDOWS)
  if (current !== null) return windows
  // v1 仅线索记录标明归属。保留旧窗口和位置，不继承无主网页的个人外观。
  return windows.map(entry => {
    if (!entry || typeof entry !== 'object' || Array.isArray(entry)) return entry
    const { presentation: _presentation, chrome, ...rest } = entry as Record<string, unknown>
    const nonWeb = rest.source === 'chat' || (rest.source !== 'web' && rest.resourceType && rest.resourceType !== 'iform')
    return nonWeb && chrome === 'minimal' ? { ...rest, chrome } : rest
  })
}

export interface TheaterFloatingWindowSummary {
  id: string
  key: string
  title: string
  source: TheaterFloatingWindowSource
  resourceType?: InternalSurfaceType
  targetChannelId?: string
  width: number
  height: number
  url?: string
  hidden: boolean
  minimized: boolean
  zIndex: number
  /** 布局频道的临时弹出窗口：不持久化，刷新或切换频道后消失。 */
  transient?: boolean
}

/** key/transient 只由布局频道使用：固定 key 让同一面板只对应一个浮窗。 */
export type TheaterFloatingCustomWindowInput = ({
  source: 'web'
  title: string
  url: string
  width?: number
  height?: number
  presentation?: WebPresentation
} | {
  source: 'chat'
  title: string
  targetChannelId: string
}) & { key?: string; transient?: boolean }

export type TheaterFloatingCustomWindowUpdate = {
  source: 'web'
  id: string
  title: string
  url: string
  width?: number
  height?: number
} | {
  source: 'chat'
  id: string
  title: string
  targetChannelId: string
}

export type TheaterFloatingWindowAction =
  | { type: 'focus' | 'toggle-hidden' | 'toggle-minimized' | 'close'; id: string }
  | { type: 'close-all' }
  | { type: 'add-web'; title: string; url: string; width?: number; height?: number }
  | { type: 'add-chat'; channelId: string }
  | { type: 'update-web'; id: string; title: string; url: string; width?: number; height?: number }
  | { type: 'update-chat'; id: string; channelId: string }

/** 浮窗 / 布局频道共用的 Embed Chat 地址：普通 embed 端点，不接管音频，不携带桥接能力。 */
export const buildEmbedChatWindowUrl = (worldId: string, channelId: string, floatingChat = true) => {
  const url = new URL(window.location.href)
  const params = new URLSearchParams({ worldId, channelId, scopeWorldId: worldId, viewport: 'mobile', audioOwner: '0', toolbar: '1' })
  if (floatingChat) params.set('floatingChat', '1')
  url.hash = `/embed?${params}`
  return url.toString()
}
