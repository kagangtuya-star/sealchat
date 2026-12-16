<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useResizeObserver } from '@vueuse/core'
import { NIcon } from 'naive-ui'
import { ExternalLink, Pin, Pinned } from '@vicons/tabler'
import { AppsOutline } from '@vicons/ionicons5'
import { chatEvent } from '@/stores/chat'
import { useUserStore } from '@/stores/user'
import { resolveSafeStageIframeUrl } from '../shared/stage-types'
import { buildEmbedChatWindowUrl, type TheaterFloatingCustomWindowInput, type TheaterFloatingCustomWindowUpdate, type TheaterFloatingWindowSummary } from './theater-floating-window'
import {
  buildInternalSurfaceResourceKey,
  parseInternalSurfaceLink,
  openInternalSurfaceLink,
  type InternalSurfaceType,
} from '@/utils/internalSurfaceLink'
import {
  THEATER_FLOATING_TAKEOVER_REQUEST,
  THEATER_FLOATING_TAKEOVER_ACK,
  isTheaterFloatingTakeoverRequest,
  requestChatFloatingTakeover,
  type TheaterFloatingResource,
  type TheaterFloatingTakeoverAck,
  type TheaterFloatingTakeoverRequest,
} from '@/utils/theaterFloatingBridge'

interface TheaterFloatingWindowState extends TheaterFloatingWindowSummary {
  id: string
  key: string
  url: string
  title: string
  x: number
  y: number
  width: number
  height: number
  zIndex: number
  minimized: boolean
  expandedX?: number
  expandedY?: number
  minimizedX?: number
  minimizedY?: number
  chrome: 'default' | 'minimal'
  ownerUserId?: string
  avatarUrl?: string
}

interface InternalSurfaceFloatingOpenPayload {
  resource?: TheaterFloatingResource
  clientX?: number
  clientY?: number
  onOpened?: (accepted: boolean) => void
}

const props = withDefaults(defineProps<{
  chatFrame?: HTMLIFrameElement | null
  worldId: string
  channelId: string
  /** workbench：布局频道的个人浮窗层，内部窗口按世界校验，支持临时（不持久化）窗口。 */
  hostMode?: 'stage' | 'viewport' | 'workbench'
  workbenchScope?: string
  dockMinimizedCharacters?: boolean
  visible?: boolean
}>(), {
  chatFrame: null,
  hostMode: 'stage',
  dockMinimizedCharacters: false,
  visible: true,
})

const hostMode = computed(() => props.hostMode)
const emit = defineEmits<{ 'windows-change': [windows: TheaterFloatingWindowSummary[]] }>()
const user = useUserStore()
const currentUserId = computed(() => String(user.info?.id || '').trim())

const hostRef = ref<HTMLElement | null>(null)
const windows = ref<TheaterFloatingWindowState[]>([])
const chatIframeRefs = new Map<string, HTMLIFrameElement>()
const zCounter = ref(40)
const interaction = ref<{
  kind: 'drag' | 'resize'
  id: string
  pointerId: number
  startClientX: number
  startClientY: number
  startX: number
  startY: number
  startWidth: number
  startHeight: number
  target: HTMLElement
  moved: boolean
  offsetX: number
  offsetY: number
} | null>(null)
const suppressedRestoreClickId = ref<string | null>(null)

const MIN_WIDTH = 320
const MIN_HEIGHT = 220
const DEFAULT_WIDTH = 520
const DEFAULT_HEIGHT = 440
const EDGE_PADDING = 8
const MINIMIZED_HEIGHT = 38
const MINIMIZED_TITLE_WIDTH = 200
const MINIMIZED_CHARACTER_SIZE = 52
const STAGE_STORAGE_PREFIX = 'sealchat:theater-floating-windows:v1:'
const VIEWPORT_STORAGE_PREFIX = 'sealchat:internal-floating-windows:v1:'
const WORKBENCH_STORAGE_PREFIX = 'sealchat:workbench-floating-windows:v2:'
// 与 IForm 外链 iframe 相同；只在布局频道浮窗中启用，不改变小剧场既有网页窗口。
const WORKBENCH_WEB_SANDBOX = 'allow-same-origin allow-scripts allow-forms allow-pointer-lock allow-popups allow-popups-to-escape-sandbox'
const MAX_PERSISTED_WINDOWS = 32
const PERSIST_DELAY = 150

let mounted = false
let restoring = false
let restoreEpoch = 0
let loadedWorldId = ''
let loadedChannelId = ''
let loadedUserId = ''
let persistTimer: number | null = null

const findWindow = (id: string) => windows.value.find(item => item.id === id)
const hostRect = () => hostRef.value?.getBoundingClientRect()
const clamp = (value: number, min: number, max: number) => Math.min(Math.max(value, min), Math.max(min, max))
const minimizedWidth = (item: TheaterFloatingWindowState) => (
  item.resourceType === 'character' ? MINIMIZED_CHARACTER_SIZE : Math.min(MINIMIZED_TITLE_WIDTH, item.width)
)
const minimizedHeight = (item: TheaterFloatingWindowState) => (
  item.resourceType === 'character' ? MINIMIZED_CHARACTER_SIZE : MINIMIZED_HEIGHT
)
// 窄屏下最小化的人物卡统一显示在停靠区；停靠区只是 windows 的派生视图，不改变窗口状态与持久化字段
const isDockedCharacter = (item: TheaterFloatingWindowState) => (
  props.dockMinimizedCharacters && item.minimized && item.resourceType === 'character'
)
const dockedCharacters = computed(() => windows.value.filter(item => !item.hidden && isDockedCharacter(item)))

const storagePrefix = () => {
  if (hostMode.value === 'viewport') return VIEWPORT_STORAGE_PREFIX
  if (hostMode.value === 'workbench') return WORKBENCH_STORAGE_PREFIX
  return STAGE_STORAGE_PREFIX
}
const storageKey = (worldId: string, channelId: string, userId: string) => (
  `${storagePrefix()}${hostMode.value === 'workbench' ? `${encodeURIComponent(userId)}:` : ''}${encodeURIComponent(worldId)}:${encodeURIComponent(channelId)}`
)
// 布局频道可以引用同世界其他频道的内部资源；其他宿主仍要求与当前频道一致。
const internalChannelAccepted = (resourceChannelId: string, channelId: string) => (
  hostMode.value === 'workbench' || resourceChannelId === channelId
)

const normalizeStoredWindow = (value: unknown, worldId: string, channelId: string, userId: string): TheaterFloatingWindowState | null => {
  if (!value || typeof value !== 'object') return null
  const stored = value as Record<string, unknown>
  const key = typeof stored.key === 'string' ? stored.key : ''
  let url = typeof stored.url === 'string' ? stored.url : ''
  const source = stored.source === undefined ? 'internal' : stored.source
  let resourceType: InternalSurfaceType | undefined
  let targetChannelId: string | undefined
  const ownerUserId = typeof stored.ownerUserId === 'string' ? stored.ownerUserId.trim() : ''
  if (source === 'internal') {
    const parsed = parseInternalSurfaceLink(url)
    if (!parsed || parsed.worldId !== worldId || !internalChannelAccepted(parsed.channelId, channelId)
      || !key || buildInternalSurfaceResourceKey(parsed) !== key) return null
    resourceType = parsed.type
    if (parsed.type === 'clue' && (!userId || !ownerUserId || ownerUserId !== userId)) return null
  } else if (source === 'web') {
    if (!key.startsWith('custom:') || !resolveSafeStageIframeUrl(url)) return null
  } else if (source === 'chat') {
    targetChannelId = typeof stored.targetChannelId === 'string' ? stored.targetChannelId.trim() : ''
    const isLegacyChatKey = key === `chat:${worldId}:${targetChannelId}`
    const isChatWindowKey = key.startsWith('chat-window:')
    if (!targetChannelId || (!isLegacyChatKey && !isChatWindowKey) || !resolveSafeStageIframeUrl(url)) return null
    try {
      const embed = new URL(url)
      const query = new URLSearchParams(embed.hash.slice('#/embed?'.length))
      if (embed.origin !== window.location.origin || !embed.hash.startsWith('#/embed?')
        || query.get('worldId') !== worldId || query.get('channelId') !== targetChannelId) return null
    } catch {
      return null
    }
    // Restore only the ordinary embed endpoint, with no bridge or audio ownership.
    url = buildEmbedChatWindowUrl(worldId, targetChannelId)
  } else return null
  const finite = (input: unknown, fallback: number) => (
    typeof input === 'number' && Number.isFinite(input) ? input : fallback
  )
  const finiteOptional = (input: unknown) => (
    typeof input === 'number' && Number.isFinite(input) ? input : undefined
  )
  return {
    id: key,
    key,
    url,
    source,
    hidden: stored.hidden === true,
    targetChannelId,
    title: typeof stored.title === 'string' && stored.title.trim() ? stored.title : '内部窗口',
    x: finite(stored.x, EDGE_PADDING),
    y: finite(stored.y, EDGE_PADDING),
    width: Math.max(MIN_WIDTH, finite(stored.width, DEFAULT_WIDTH)),
    height: Math.max(MIN_HEIGHT, finite(stored.height, DEFAULT_HEIGHT)),
    zIndex: Math.max(1, finite(stored.zIndex, 40)),
    minimized: stored.minimized === true,
    expandedX: finiteOptional(stored.expandedX),
    expandedY: finiteOptional(stored.expandedY),
    minimizedX: finiteOptional(stored.minimizedX),
    minimizedY: finiteOptional(stored.minimizedY),
    resourceType,
    chrome: stored.chrome === 'minimal' ? 'minimal' : 'default',
    ownerUserId: resourceType === 'clue' ? ownerUserId : undefined,
    avatarUrl: typeof stored.avatarUrl === 'string' && stored.avatarUrl ? stored.avatarUrl : undefined,
  }
}

const readStoredWindows = (worldId: string, channelId: string, userId: string) => {
  if (!worldId || !channelId || (hostMode.value === 'workbench' && !userId)) return []
  try {
    const value = JSON.parse(window.localStorage.getItem(storageKey(worldId, channelId, userId)) || '[]')
    if (!Array.isArray(value)) return []
    const keys = new Set<string>()
    return value.slice(0, MAX_PERSISTED_WINDOWS).flatMap((entry) => {
      const item = normalizeStoredWindow(entry, worldId, channelId, userId)
      if (!item || keys.has(item.key)) return []
      keys.add(item.key)
      return [item]
    })
  } catch {
    return []
  }
}

const persistWindows = () => {
  if (restoring || !loadedWorldId || !loadedChannelId || (hostMode.value === 'workbench' && !loadedUserId)) return
  try {
    // 切换账号的 watch 会先 flush；必须使用旧窗口实际所属的 loadedUserId。
    const key = storageKey(loadedWorldId, loadedChannelId, loadedUserId)
    let storedEntries: unknown[] = []
    try {
      const parsed = JSON.parse(window.localStorage.getItem(key) || '[]')
      if (Array.isArray(parsed)) storedEntries = parsed
    } catch {
      storedEntries = []
    }

    const merged: unknown[] = []
    const nonClueKeys = new Set<string>()
    const clueKeys = new Set<string>()
    const addWindow = (entry: unknown) => {
      if (!entry || typeof entry !== 'object') return
      const stored = entry as Record<string, unknown>
      const entryKey = typeof stored.key === 'string' ? stored.key : ''
      if (!entryKey) return
      if (stored.resourceType === 'clue') {
        const ownerUserId = typeof stored.ownerUserId === 'string' ? stored.ownerUserId.trim() : ''
        const dedupeKey = `${ownerUserId}\u0000${entryKey}`
        if (clueKeys.has(dedupeKey)) return
        clueKeys.add(dedupeKey)
      } else {
        if (nonClueKeys.has(entryKey)) return
        nonClueKeys.add(entryKey)
      }
      merged.push(entry)
    }

    // 临时窗口只存在于本次页面会话。
    windows.value.filter(item => !item.transient).forEach(addWindow)
    const preservedClueKeys = new Set<string>()
    storedEntries.forEach((entry) => {
      if (!entry || typeof entry !== 'object') return
      const stored = entry as Record<string, unknown>
      if (stored.resourceType !== 'clue') return
      const entryKey = typeof stored.key === 'string' ? stored.key : ''
      const url = typeof stored.url === 'string' ? stored.url : ''
      const ownerUserId = typeof stored.ownerUserId === 'string' ? stored.ownerUserId.trim() : ''
      const parsed = parseInternalSurfaceLink(url)
      if (
        !entryKey
        || !ownerUserId
        || ownerUserId === loadedUserId
        || !parsed
        || parsed.type !== 'clue'
        || parsed.worldId !== loadedWorldId
        || parsed.channelId !== loadedChannelId
        || buildInternalSurfaceResourceKey(parsed) !== entryKey
      ) return
      const dedupeKey = `${ownerUserId}\u0000${entryKey}`
      if (clueKeys.has(dedupeKey) || preservedClueKeys.has(dedupeKey)) return
      preservedClueKeys.add(dedupeKey)
      addWindow(entry)
    })

    window.localStorage.setItem(key, JSON.stringify(merged.slice(0, MAX_PERSISTED_WINDOWS)))
  } catch {
    // Private browsing or storage policy may disable local persistence.
  }
}

const flushPersist = () => {
  if (persistTimer !== null) {
    window.clearTimeout(persistTimer)
    persistTimer = null
  }
  persistWindows()
}

const schedulePersist = () => {
  if (restoring || !loadedWorldId) return
  if (persistTimer !== null) window.clearTimeout(persistTimer)
  persistTimer = window.setTimeout(() => {
    persistTimer = null
    persistWindows()
  }, PERSIST_DELAY)
}

const bringToFront = (id: string) => {
  const item = findWindow(id)
  if (!item) return
  item.zIndex = ++zCounter.value
}

const clampWindowPosition = (item: TheaterFloatingWindowState) => {
  const rect = hostRect()
  if (!rect) return
  const visibleWidth = item.minimized ? minimizedWidth(item) : item.width
  const visibleHeight = item.minimized ? minimizedHeight(item) : item.height
  item.x = clamp(item.x, EDGE_PADDING, rect.width - visibleWidth - EDGE_PADDING)
  item.y = clamp(item.y, EDGE_PADDING, rect.height - visibleHeight - EDGE_PADDING)
}

const setMinimized = (item: TheaterFloatingWindowState, nextMinimized: boolean) => {
  if (item.minimized !== nextMinimized) {
    if (nextMinimized) {
      item.expandedX = item.x
      item.expandedY = item.y
      if (typeof item.minimizedX === 'number' && Number.isFinite(item.minimizedX)
        && typeof item.minimizedY === 'number' && Number.isFinite(item.minimizedY)) {
        item.x = item.minimizedX
        item.y = item.minimizedY
      }
      item.minimized = true
    } else {
      item.minimizedX = item.x
      item.minimizedY = item.y
      if (typeof item.expandedX === 'number' && Number.isFinite(item.expandedX)
        && typeof item.expandedY === 'number' && Number.isFinite(item.expandedY)) {
        item.x = item.expandedX
        item.y = item.expandedY
      }
      item.minimized = false
    }
  }
  bringToFront(item.id)
  clampWindowPosition(item)
}

const fitWindowsToHost = () => {
  const rect = hostRect()
  if (!rect || rect.width <= 0 || rect.height <= 0) return
  windows.value.forEach((item) => {
    item.width = clamp(item.width, MIN_WIDTH, rect.width - EDGE_PADDING * 2)
    item.height = clamp(item.height, MIN_HEIGHT, rect.height - EDGE_PADDING * 2)
    // 停靠中的人物卡不按自由位置显示，保留其最小化坐标，回到宽屏后再由下一次 fit 收敛
    if (!isDockedCharacter(item)) clampWindowPosition(item)
  })
}

const restoreWindows = async (worldId: string, channelId: string, userId: string) => {
  const epoch = ++restoreEpoch
  restoring = true
  loadedWorldId = worldId.trim()
  loadedChannelId = channelId.trim()
  loadedUserId = userId.trim()
  windowSummarySignature = ''
  windows.value = readStoredWindows(loadedWorldId, loadedChannelId, loadedUserId)
  zCounter.value = Math.max(40, ...windows.value.map(item => item.zIndex))
  await nextTick()
  if (epoch !== restoreEpoch) return
  fitWindowsToHost()
  restoring = false
  publishWindowSummaries()
  schedulePersist()
}

const acceptTakeover = (request: TheaterFloatingTakeoverRequest) => {
  const rect = hostRect()
  if (!rect) return false
  if (
    request.clientX < rect.left
    || request.clientX > rect.right
    || request.clientY < rect.top
    || request.clientY > rect.bottom
  ) return false

  const parsed = parseInternalSurfaceLink(request.resource.url)
  if (
    !parsed
    || parsed.worldId !== props.worldId
    || !internalChannelAccepted(parsed.channelId, props.channelId)
    || buildInternalSurfaceResourceKey(parsed) !== request.resource.key
  ) return false
  const requestedTransient = hostMode.value === 'workbench' ? request.resource.presentation?.transient : undefined

  const existing = windows.value.find(item => item.key === request.resource.key)
  if (existing) {
    existing.hidden = false
    existing.url = request.resource.url
    existing.title = request.resource.title || existing.title
    existing.chrome = request.resource.presentation?.chrome === 'minimal' ? 'minimal' : 'default'
    if (parsed.type === 'clue') existing.ownerUserId = currentUserId.value || undefined
    existing.avatarUrl = request.resource.presentation?.avatarUrl || existing.avatarUrl
    if (requestedTransient !== undefined) existing.transient = requestedTransient || undefined
    setMinimized(existing, false)
    clampWindowPosition(existing)
    return true
  }

  const requestedWidth = request.resource.presentation?.width
  const requestedHeight = request.resource.presentation?.height
  const width = clamp(requestedWidth ?? DEFAULT_WIDTH, MIN_WIDTH, rect.width - EDGE_PADDING * 2)
  const height = clamp(requestedHeight ?? DEFAULT_HEIGHT, MIN_HEIGHT, rect.height - EDGE_PADDING * 2)
  const initiallyMinimized = request.resource.presentation?.minimized === true
  const item: TheaterFloatingWindowState = {
    source: 'internal',
    hidden: false,
    id: request.resource.key,
    key: request.resource.key,
    url: request.resource.url,
    title: request.resource.title || '内部窗口',
    x: request.clientX - rect.left - (initiallyMinimized && parsed.type === 'character' ? MINIMIZED_CHARACTER_SIZE / 2 : 80),
    y: request.clientY - rect.top - 18,
    width,
    height,
    zIndex: ++zCounter.value,
    minimized: initiallyMinimized,
    resourceType: parsed.type,
    chrome: request.resource.presentation?.chrome === 'minimal' ? 'minimal' : 'default',
    ownerUserId: parsed.type === 'clue' ? (currentUserId.value || undefined) : undefined,
    avatarUrl: request.resource.presentation?.avatarUrl || undefined,
    transient: requestedTransient || undefined,
  }
  clampWindowPosition(item)
  windows.value.push(item)
  return true
}

const openResource = (
  resource: TheaterFloatingResource,
  point?: { clientX: number; clientY: number },
) => {
  const rect = hostRect()
  if (!rect) return false
  const fallbackPoint = {
    clientX: rect.left + rect.width / 2,
    clientY: rect.top + rect.height / 2,
  }
  const clientX = point && point.clientX >= rect.left && point.clientX <= rect.right
    ? point.clientX
    : fallbackPoint.clientX
  const clientY = point && point.clientY >= rect.top && point.clientY <= rect.bottom
    ? point.clientY
    : fallbackPoint.clientY
  return acceptTakeover({
    type: THEATER_FLOATING_TAKEOVER_REQUEST,
    requestId: `theater-floating-direct-${Date.now()}`,
    resource,
    clientX,
    clientY,
  })
}

const openExternal = (item: TheaterFloatingWindowState) => {
  if (hostMode.value === 'workbench' && item.source === 'web') {
    window.open(item.url, '_blank', 'noopener,noreferrer')
    return
  }
  const url = item.source === 'chat' && item.targetChannelId
    ? buildEmbedChatWindowUrl(props.worldId, item.targetChannelId, false)
    : item.url
  openInternalSurfaceLink(url, { width: item.width, height: item.height })
}

const focusWindow = (id: string) => {
  const item = findWindow(id)
  if (!item) return
  item.hidden = false
  bringToFront(id)
}

const openCustomWindow = (input: TheaterFloatingCustomWindowInput) => {
  const rect = hostRect()
  if (!rect || !props.worldId || !props.channelId) return false
  const targetChannelId = input.source === 'chat' ? input.targetChannelId.trim() : undefined
  if (input.source === 'chat' && !targetChannelId) return false
  const url = input.source === 'chat'
    ? buildEmbedChatWindowUrl(props.worldId, targetChannelId!)
    : resolveSafeStageIframeUrl(input.url)
  if (!url) return false
  const keyPrefix = input.source === 'chat' ? 'chat-window:' : 'custom:'
  const requestedKey = input.key?.startsWith(keyPrefix) ? input.key : ''
  const key = requestedKey
    || `${keyPrefix}${globalThis.crypto?.randomUUID?.() || `${Date.now()}-${Math.random().toString(36).slice(2)}`}`
  const transient = hostMode.value === 'workbench' && input.transient === true ? true : undefined
  if (input.source !== 'chat' || requestedKey) {
    const existing = windows.value.find(item => item.key === key)
    if (existing) {
      if (requestedKey) existing.transient = transient
      focusWindow(existing.id)
      setMinimized(existing, false)
      return true
    }
  }
  const dimension = (value: number | undefined, fallback: number) => (
    typeof value === 'number' && Number.isFinite(value) ? value : fallback
  )
  const width = clamp(input.source === 'web' ? dimension(input.width, DEFAULT_WIDTH) : DEFAULT_WIDTH, MIN_WIDTH, rect.width - EDGE_PADDING * 2)
  const height = clamp(input.source === 'web' ? dimension(input.height, DEFAULT_HEIGHT) : DEFAULT_HEIGHT, MIN_HEIGHT, rect.height - EDGE_PADDING * 2)
  const item: TheaterFloatingWindowState = {
    id: key, key, url, source: input.source, targetChannelId,
    title: input.title.trim() || (input.source === 'chat' ? '聊天' : '网页'),
    x: (rect.width - width) / 2, y: (rect.height - height) / 2,
    width, height, zIndex: ++zCounter.value, hidden: false, minimized: false, chrome: 'default', transient,
  }
  clampWindowPosition(item)
  windows.value.push(item)
  return true
}

const updateCustomWindow = (input: TheaterFloatingCustomWindowUpdate) => {
  const item = findWindow(input.id)
  const rect = hostRect()
  if (!item || !rect || item.source !== input.source) return false

  if (input.source === 'web') {
    const url = resolveSafeStageIframeUrl(input.url)
    if (!url) return false
    const dimension = (value: number | undefined, fallback: number) => (
      typeof value === 'number' && Number.isFinite(value) ? value : fallback
    )
    item.title = input.title.trim() || '网页'
    item.url = url
    item.width = clamp(dimension(input.width, item.width), MIN_WIDTH, rect.width - EDGE_PADDING * 2)
    item.height = clamp(dimension(input.height, item.height), MIN_HEIGHT, rect.height - EDGE_PADDING * 2)
    clampWindowPosition(item)
    return true
  }

  const targetChannelId = input.targetChannelId.trim()
  if (!targetChannelId) return false
  item.url = buildEmbedChatWindowUrl(props.worldId, targetChannelId)
  item.targetChannelId = targetChannelId
  item.title = input.title.trim() || '聊天'
  clampWindowPosition(item)
  return true
}

const postAck = (event: MessageEvent, requestId: string, accepted: boolean) => {
  const target = props.chatFrame?.contentWindow
  if (!target || event.source !== target) return
  const ack: TheaterFloatingTakeoverAck = {
    type: THEATER_FLOATING_TAKEOVER_ACK,
    requestId,
    accepted,
  }
  target.postMessage(ack, event.origin)
}

const handleTakeoverMessage = async (event: MessageEvent<unknown>) => {
  if (hostMode.value !== 'stage') return
  if (event.origin !== window.location.origin) return
  if (event.source !== props.chatFrame?.contentWindow) return
  if (!isTheaterFloatingTakeoverRequest(event.data)) return
  const accepted = event.data.intent === 'open'
    ? openResource(event.data.resource, { clientX: event.data.clientX, clientY: event.data.clientY })
    : acceptTakeover(event.data)
  if (accepted) await nextTick()
  postAck(event, event.data.requestId, accepted)
}

const handleInternalSurfaceFloatingOpen = (payload?: InternalSurfaceFloatingOpenPayload) => {
  if (hostMode.value !== 'viewport' || !payload?.resource) return
  const point = Number.isFinite(payload.clientX) && Number.isFinite(payload.clientY)
    ? { clientX: Number(payload.clientX), clientY: Number(payload.clientY) }
    : undefined
  const accepted = openResource(payload.resource, point)
  payload.onOpened?.(accepted)
}

const windowStyle = (item: TheaterFloatingWindowState) => {
  const width = item.minimized ? minimizedWidth(item) : item.width
  const height = item.minimized ? minimizedHeight(item) : item.height
  return {
    left: `${item.x}px`,
    top: `${item.y}px`,
    width: `${width}px`,
    height: `${height}px`,
    zIndex: item.zIndex,
  }
}

const titleInitial = (item: TheaterFloatingWindowState) => item.title.trim().charAt(0) || '?'

const startInteraction = (
  kind: 'drag' | 'resize',
  item: TheaterFloatingWindowState,
  event: PointerEvent,
) => {
  if (event.pointerType === 'mouse' && event.button !== 0) return
  event.preventDefault()
  event.stopPropagation()
  bringToFront(item.id)
  const target = event.currentTarget as HTMLElement
  const rect = hostRect()
  if (!rect) return
  target.setPointerCapture?.(event.pointerId)
  interaction.value = {
    kind,
    id: item.id,
    pointerId: event.pointerId,
    startClientX: event.clientX,
    startClientY: event.clientY,
    startX: item.x,
    startY: item.y,
    startWidth: item.width,
    startHeight: item.height,
    target,
    moved: false,
    offsetX: event.clientX - rect.left - item.x,
    offsetY: event.clientY - rect.top - item.y,
  }
}

const handlePointerMove = (event: PointerEvent) => {
  const active = interaction.value
  if (!active || active.pointerId !== event.pointerId) return
  const item = findWindow(active.id)
  const rect = hostRect()
  if (!item || !rect) return
  event.preventDefault()
  const deltaX = event.clientX - active.startClientX
  const deltaY = event.clientY - active.startClientY
  if (Math.hypot(deltaX, deltaY) >= 4) active.moved = true
  if (active.kind === 'drag') {
    item.x = active.startX + deltaX
    item.y = active.startY + deltaY
    clampWindowPosition(item)
    return
  }
  item.width = clamp(active.startWidth + deltaX, MIN_WIDTH, rect.width - item.x - EDGE_PADDING)
  item.height = clamp(active.startHeight + deltaY, MIN_HEIGHT, rect.height - item.y - EDGE_PADDING)
}

const stopInteraction = (event: PointerEvent) => {
  const active = interaction.value
  if (!active || active.pointerId !== event.pointerId) return
  const item = findWindow(active.id)
  try {
    active.target.releasePointerCapture?.(event.pointerId)
  } catch {
    // Pointer capture can already be released by browser.
  }
  if (active.kind === 'drag' && active.moved) {
    suppressedRestoreClickId.value = active.id
    window.setTimeout(() => {
      if (suppressedRestoreClickId.value === active.id) suppressedRestoreClickId.value = null
    }, 0)
  }
  interaction.value = null
  const chatFrame = props.chatFrame
  if (hostMode.value === 'stage' && active.kind === 'drag' && event.type === 'pointerup' && item?.source === 'internal' && chatFrame) {
    void requestChatFloatingTakeover({
      key: item.key,
      url: item.url,
      title: item.title,
      presentation: {
        chrome: item.chrome,
        minimized: item.minimized,
        avatarUrl: item.avatarUrl,
        width: item.width,
        height: item.height,
      },
    }, event, chatFrame, {
      x: active.offsetX,
      y: active.offsetY,
    }).then((accepted) => {
      if (accepted) closeWindow(item.id)
    })
  }
}

const toggleMinimized = (item: TheaterFloatingWindowState) => {
  setMinimized(item, !item.minimized)
}

const restoreMinimized = (item: TheaterFloatingWindowState) => {
  if (!item.minimized) return
  if (suppressedRestoreClickId.value === item.id) {
    suppressedRestoreClickId.value = null
    return
  }
  toggleMinimized(item)
}

const closeWindow = (id: string) => {
  if (interaction.value?.id === id) interaction.value = null
  chatIframeRefs.delete(id)
  windows.value = windows.value.filter(item => item.id !== id)
}

const setChatIframeRef = (id: string, element: unknown) => {
  if (findWindow(id)?.source === 'chat' && element instanceof HTMLIFrameElement) {
    chatIframeRefs.set(id, element)
  } else {
    chatIframeRefs.delete(id)
  }
}

const toggleChatActionRibbon = (item: TheaterFloatingWindowState) => {
  if (item.source !== 'chat') return
  const targetWindow = chatIframeRefs.get(item.id)?.contentWindow
  if (!targetWindow) return
  targetWindow.postMessage({ type: 'sealchat.embed.toggleActionRibbon' }, window.location.origin)
}

const toggleWindowPinned = (item: TheaterFloatingWindowState) => {
  if (hostMode.value !== 'workbench') return
  item.transient = item.transient ? undefined : true
}

const setWindowHidden = (id: string, hidden: boolean) => {
  const item = findWindow(id)
  if (!item) return
  item.hidden = hidden
  if (!hidden) bringToFront(id)
}
const toggleWindowMinimized = (id: string) => {
  const item = findWindow(id)
  if (item) toggleMinimized(item)
}
const closeAllWindows = () => {
  interaction.value = null
  chatIframeRefs.clear()
  windows.value = []
}

const buildWindowSummaries = (): TheaterFloatingWindowSummary[] => windows.value.map((item) => ({
  id: item.id,
  key: item.key,
  title: item.title,
  source: item.source,
  resourceType: item.resourceType,
  targetChannelId: item.targetChannelId,
  width: item.width,
  height: item.height,
  ...(item.source === 'web' ? { url: item.url } : {}),
  hidden: item.hidden,
  minimized: item.minimized,
  zIndex: item.zIndex,
  ...(item.transient ? { transient: true } : {}),
}))

let windowSummarySignature = ''
const publishWindowSummaries = () => {
  const summaries = buildWindowSummaries()
  const signature = JSON.stringify(summaries)
  if (signature === windowSummarySignature) return
  windowSummarySignature = signature
  emit('windows-change', summaries)
}

watch(windows, () => {
  schedulePersist()
  publishWindowSummaries()
}, { deep: true })
const storageScope = computed(() => hostMode.value === 'workbench' && props.workbenchScope || props.channelId)
watch(() => [props.worldId, storageScope.value, hostMode.value, currentUserId.value] as const, ([worldId, channelId, , userId]) => {
  if (!mounted) return
  flushPersist()
  void restoreWindows(worldId, channelId, userId)
})

useResizeObserver(hostRef, fitWindowsToHost)

onMounted(() => {
  mounted = true
  if (hostMode.value === 'stage') window.addEventListener('message', handleTakeoverMessage)
  if (hostMode.value === 'viewport') chatEvent.on('internal-surface-floating-open' as any, handleInternalSurfaceFloatingOpen as any)
  void restoreWindows(props.worldId, storageScope.value, currentUserId.value)
})
onBeforeUnmount(() => {
  flushPersist()
  chatIframeRefs.clear()
  mounted = false
  if (hostMode.value === 'stage') window.removeEventListener('message', handleTakeoverMessage)
  if (hostMode.value === 'viewport') chatEvent.off('internal-surface-floating-open' as any, handleInternalSurfaceFloatingOpen as any)
})

defineExpose({ openResource, openCustomWindow, updateCustomWindow, setWindowHidden, toggleWindowMinimized, focusWindow, closeWindow, closeAllWindows })
</script>

<template>
  <Teleport to="body" :disabled="hostMode === 'stage'">
    <div v-show="visible" ref="hostRef" class="theater-floating-host" :class="`theater-floating-host--${hostMode}`" aria-label="小剧场浮窗层">
    <section
      v-for="item in windows"
      v-show="!item.hidden"
      :key="item.id"
      class="theater-floating-window"
      :class="{
        'is-minimized': item.minimized,
        'is-character': item.resourceType === 'character',
        'is-minimal': item.chrome === 'minimal',
        'is-transparent': parseInternalSurfaceLink(item.url)?.transparent === true,
        'is-chat': item.source === 'chat',
        'is-docked': isDockedCharacter(item),
        'is-transient': item.transient,
      }"
      :style="windowStyle(item)"
      @pointerdown="bringToFront(item.id)"
    >
      <button
        v-if="item.minimized && item.resourceType === 'character'"
        type="button"
        class="theater-floating-window__character-badge"
        :title="`${item.title}（点击恢复）`"
        @pointerdown="startInteraction('drag', item, $event)"
        @pointermove="handlePointerMove"
        @pointerup="stopInteraction"
        @pointercancel="stopInteraction"
        @click="restoreMinimized(item)"
      >
        <img v-if="item.avatarUrl" :src="item.avatarUrl" :alt="item.title">
        <span v-else>{{ titleInitial(item) }}</span>
      </button>
      <button
        v-if="item.minimized && item.resourceType !== 'character'"
        type="button"
        class="theater-floating-window__title-badge"
        :title="`${item.title}（点击恢复）`"
        @pointerdown="startInteraction('drag', item, $event)"
        @pointermove="handlePointerMove"
        @pointerup="stopInteraction"
        @pointercancel="stopInteraction"
        @click="restoreMinimized(item)"
      >
        {{ item.title }}
      </button>
      <header
        class="theater-floating-window__header"
        :class="{ 'is-hidden': item.minimized }"
        @pointerdown="startInteraction('drag', item, $event)"
        @pointermove="handlePointerMove"
        @pointerup="stopInteraction"
        @pointercancel="stopInteraction"
        @dblclick="toggleMinimized(item)"
      >
        <span class="theater-floating-window__title">{{ item.title }}</span>
        <span v-if="!item.minimized" class="theater-floating-window__actions" @pointerdown.stop>
          <button v-if="item.source === 'chat'" type="button" title="更多跑团功能" aria-label="更多跑团功能" @click="toggleChatActionRibbon(item)">
            <NIcon><AppsOutline /></NIcon>
          </button>
          <button
            v-if="hostMode === 'workbench'"
            type="button"
            :title="item.transient ? '固定弹出（刷新后保留）' : '改为临时弹出（刷新后关闭）'"
            :aria-label="item.transient ? '固定弹出' : '改为临时弹出'"
            :aria-pressed="!item.transient"
            @click="toggleWindowPinned(item)"
          >
            <NIcon><Pin v-if="item.transient" /><Pinned v-else /></NIcon>
          </button>
          <button type="button" :title="item.minimized ? '恢复' : '最小化'" @click="toggleMinimized(item)">
            {{ item.minimized ? '□' : '—' }}
          </button>
          <button type="button" title="独立弹出" aria-label="独立弹出" @click="openExternal(item)">
            <NIcon><ExternalLink /></NIcon>
          </button>
          <button type="button" title="关闭" @click="closeWindow(item.id)">×</button>
        </span>
      </header>
      <div class="theater-floating-window__body" :class="{ 'is-hidden': item.minimized }">
        <iframe
          class="theater-floating-window__frame"
          :ref="element => setChatIframeRef(item.id, element)"
          :src="item.url"
          :title="item.title"
          :sandbox.attr="hostMode === 'workbench' && item.source === 'web' ? WORKBENCH_WEB_SANDBOX : undefined"
          :referrerpolicy="hostMode === 'workbench' && item.source === 'web' ? 'no-referrer' : undefined"
          frameborder="0"
          allow="autoplay; clipboard-read; clipboard-write"
        />
      </div>
      <div
        class="theater-floating-window__resize"
        :class="{ 'is-hidden': item.minimized }"
        @pointerdown="startInteraction('resize', item, $event)"
        @pointermove="handlePointerMove"
        @pointerup="stopInteraction"
        @pointercancel="stopInteraction"
      />
    </section>
    <div v-if="dockedCharacters.length" class="theater-floating-character-dock" aria-label="已最小化的人物卡">
      <button
        v-for="item in dockedCharacters"
        :key="item.id"
        type="button"
        class="theater-floating-character-dock__item"
        :title="`${item.title}（点击恢复）`"
        :aria-label="`恢复人物卡：${item.title}`"
        @click="restoreMinimized(item)"
      >
        <img v-if="item.avatarUrl" :src="item.avatarUrl" :alt="item.title">
        <span v-else>{{ titleInitial(item) }}</span>
      </button>
    </div>
    </div>
  </Teleport>
</template>

<style scoped>
.theater-floating-host { position: absolute; z-index: 30; inset: 0; overflow: hidden; pointer-events: none; }
.theater-floating-host--stage { z-index: 10001; }
.theater-floating-host--viewport, .theater-floating-host--workbench { position: fixed; z-index: 23990; }
.theater-floating-window { position: absolute; display: flex; flex-direction: column; overflow: hidden; pointer-events: auto; border: 1px solid var(--sc-border-mute, rgba(255, 255, 255, .12)); border-radius: 10px; background: var(--sc-bg-surface, #1b1b20); box-shadow: 0 14px 36px rgba(0, 0, 0, .32); }
.theater-floating-window.is-minimal { border-color: transparent; border-radius: 5px; background: transparent; box-shadow: 0 8px 24px rgba(0, 0, 0, .2); }
.theater-floating-window__header { box-sizing: border-box; display: flex; flex: 0 0 38px; align-items: center; justify-content: space-between; min-width: 0; padding: 0 6px 0 12px; color: var(--sc-text-primary, #f4f4f5); background: color-mix(in srgb, var(--sc-bg-elevated, #26262c) 94%, transparent); cursor: move; touch-action: none; user-select: none; }
.theater-floating-window.is-chat { border-radius: 12px; }
.theater-floating-window.is-chat .theater-floating-window__header { flex-basis: 36px; padding: 0 6px 0 10px; }
.theater-floating-window.is-minimal .theater-floating-window__header { flex-basis: 20px; padding: 0 3px 0 7px; background: transparent; opacity: .35; }
.theater-floating-window.is-minimal .theater-floating-window__header:hover, .theater-floating-window.is-minimal .theater-floating-window__header:focus-within { opacity: 1; }
.theater-floating-window__header.is-hidden { display: none; }
.theater-floating-window__title { flex: 1; min-width: 0; overflow: hidden; font-size: 13px; font-weight: 600; text-overflow: ellipsis; white-space: nowrap; }
.theater-floating-window__actions { display: inline-flex; gap: 2px; }
.theater-floating-window__actions button { width: 28px; height: 28px; padding: 0; border: 0; border-radius: 5px; color: inherit; background: transparent; cursor: pointer; }
.theater-floating-window.is-chat .theater-floating-window__actions button { width: 26px; height: 26px; border-radius: 6px; }
.theater-floating-window__actions button:hover { background: var(--sc-bg-hover, rgba(255, 255, 255, .08)); }
.theater-floating-window.is-minimal .theater-floating-window__actions { opacity: .7; }
.theater-floating-window.is-minimal .theater-floating-window__actions button { width: 22px; height: 20px; }
.theater-floating-window.is-minimal .theater-floating-window__actions button:hover, .theater-floating-window.is-minimal .theater-floating-window__actions button:focus-visible { background: var(--sc-bg-hover, rgba(255, 255, 255, .12)); opacity: 1; }
.theater-floating-window__body { position: relative; flex: 1; min-height: 0; }
.theater-floating-window__body.is-hidden { visibility: hidden; pointer-events: none; }
.theater-floating-window__frame { display: block; width: 100%; height: 100%; margin: 0; border: 0; outline: 0; background: var(--sc-bg-surface, #fff); }
.theater-floating-window.is-minimal .theater-floating-window__frame { background: transparent; }
.theater-floating-window.is-transparent, .theater-floating-window.is-transparent .theater-floating-window__frame { background: transparent; }
.theater-floating-window__resize { position: absolute; z-index: 2; right: 0; bottom: 0; width: 18px; height: 18px; cursor: nwse-resize; touch-action: none; }
.theater-floating-window__resize.is-hidden { display: none; }
.theater-floating-window.is-minimized { min-width: 0; }
.theater-floating-window__title-badge,
.theater-floating-window__character-badge { position: absolute; z-index: 3; inset: 0; box-sizing: border-box; width: 100%; height: 100%; padding: 0; border: 0; color: var(--sc-text-primary, #f4f4f5); background: transparent; cursor: move; touch-action: none; user-select: none; }
.theater-floating-window__title-badge { overflow: hidden; padding: 0 14px; font-size: 13px; font-weight: 600; text-align: left; text-overflow: ellipsis; white-space: nowrap; background: color-mix(in srgb, var(--sc-bg-elevated, #26262c) 94%, transparent); }
.theater-floating-window.is-minimal .theater-floating-window__title-badge { background: transparent; opacity: .55; }
.theater-floating-window.is-minimal .theater-floating-window__title-badge:hover, .theater-floating-window.is-minimal .theater-floating-window__title-badge:focus-visible { opacity: 1; }
.theater-floating-window.is-character.is-minimized { border-radius: 50%; background: var(--sc-bg-elevated, #26262c); box-shadow: 0 8px 24px rgba(0, 0, 0, .28); }
.theater-floating-window__character-badge img { display: block; width: 100%; height: 100%; object-fit: cover; }
.theater-floating-window__character-badge span { display: flex; width: 100%; height: 100%; align-items: center; justify-content: center; font-size: 20px; font-weight: 700; }
.theater-floating-window.is-docked { display: none; }
/* 停靠区位于舞台工具栏（46px）下方右侧；容器自身不接收指针，只有头像可点击，过多时横向滚动 */
.theater-floating-character-dock { position: absolute; z-index: 1000000; top: calc(max(8px, env(safe-area-inset-top, 0px)) + 46px); right: max(8px, env(safe-area-inset-right, 0px)); box-sizing: border-box; display: flex; flex-wrap: nowrap; gap: 6px; width: max-content; max-width: calc(100% - 16px); padding: 2px; overflow-x: auto; overflow-y: hidden; overscroll-behavior-x: contain; scrollbar-width: none; pointer-events: none; }
.theater-floating-character-dock::-webkit-scrollbar { display: none; }
.theater-floating-character-dock__item { flex: 0 0 auto; box-sizing: border-box; width: 44px; height: 44px; padding: 0; overflow: hidden; border: 1px solid var(--sc-border-mute, rgba(255, 255, 255, .12)); border-radius: 50%; color: var(--sc-text-primary, #f4f4f5); background: var(--sc-bg-elevated, #26262c); box-shadow: 0 6px 16px rgba(0, 0, 0, .28); cursor: pointer; pointer-events: auto; touch-action: pan-x; user-select: none; }
.theater-floating-character-dock__item img { display: block; width: 100%; height: 100%; object-fit: cover; }
.theater-floating-character-dock__item span { display: flex; width: 100%; height: 100%; align-items: center; justify-content: center; font-size: 18px; font-weight: 700; }
</style>
