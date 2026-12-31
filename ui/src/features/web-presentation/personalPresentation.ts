import { ref } from 'vue'
import { normalizeWebPresentation, type WebPresentation, type WebPresentationSurface } from './webPresentation'

// 个人本地覆盖：只存在当前浏览器，按账号、频道、控件和宿主区分，不会影响其他成员。
const STORAGE_PREFIX = 'sealchat:iform-presentation:v1:'
const MAX_ENTRIES = 300

export interface PersonalPresentationTarget { userId: string; channelId: string; formId: string; surface: WebPresentationSurface }
type Entries = Record<string, WebPresentation>

export const parsePersonalPresentations = (raw: string | null): Entries => {
  if (!raw) return {}
  try {
    const stored = JSON.parse(raw)
    if (stored?.version !== 1 || !stored.entries || typeof stored.entries !== 'object') return {}
    const entries: Entries = {}
    for (const [key, value] of Object.entries(stored.entries).slice(-MAX_ENTRIES)) {
      const normalized = normalizeWebPresentation(value)
      if (Object.keys(normalized).length) entries[key] = normalized
    }
    return entries
  } catch {
    return {}
  }
}

const cache = ref<Record<string, Entries>>({})
const entryKey = (target: PersonalPresentationTarget) => [target.channelId, target.formId, target.surface].map(encodeURIComponent).join('|')
const read = (userId: string) => {
  try { return parsePersonalPresentations(window.localStorage.getItem(STORAGE_PREFIX + userId)) } catch { return {} }
}
const entriesOf = (userId: string) => {
  if (!cache.value[userId]) cache.value[userId] = read(userId)
  return cache.value[userId]
}

if (typeof window !== 'undefined') {
  window.addEventListener('storage', (event) => {
    if (!event.key?.startsWith(STORAGE_PREFIX)) return
    const userId = event.key.slice(STORAGE_PREFIX.length)
    if (cache.value[userId]) cache.value[userId] = parsePersonalPresentations(event.newValue)
  })
}

export const getPersonalPresentation = (target: PersonalPresentationTarget): WebPresentation | null => (
  target.userId && target.formId ? entriesOf(target.userId)[entryKey(target)] || null : null
)

/** 传入空配置即删除覆盖，恢复跟随频道共享设置。 */
export const setPersonalPresentation = (target: PersonalPresentationTarget, value: WebPresentation | null) => {
  if (!target.userId || !target.formId) return
  // 先读最新存储，避免覆盖另一个标签页刚保存的其它窗口。
  const entries = { ...entriesOf(target.userId), ...read(target.userId) }
  const key = entryKey(target)
  delete entries[key]
  const normalized = normalizeWebPresentation(value)
  if (Object.keys(normalized).length) entries[key] = normalized
  cache.value[target.userId] = entries
  try {
    window.localStorage.setItem(STORAGE_PREFIX + target.userId, JSON.stringify({ version: 1, entries }))
  } catch {
    // 存储不可用时仅在本次会话生效。
  }
}
