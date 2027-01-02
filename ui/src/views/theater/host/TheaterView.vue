<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, toRaw, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useMediaQuery, useWindowSize } from '@vueuse/core'
import { NButton, NIcon, useDialog, useMessage } from 'naive-ui'
import { ArrowsMaximize, MessageOff } from '@vicons/tabler'
import { useChatStore } from '@/stores/chat'
import { useAudioStudioStore } from '@/stores/audioStudio'
import { useUserStore } from '@/stores/user'
import StageApp from '../stage/StageApp.vue'
import WorldPresentationHost from '@/features/presentation/WorldPresentationHost.vue'
import { createTheaterStageStore } from '../stage/StageStore'
import {
  mergeTheaterBridgePermissions,
  TheaterHostBridge,
  type TheaterChatBridgeStatus,
} from '../bridge/TheaterHostBridge'
import { createTheaterBridgeId } from '../bridge/theater-bridge-protocol'
import type { ChatCharactersSnapshotPayload, ChatClueAccessReadResult, ChatClueOptionsReadResult, TheaterDialogueMessagePayload } from '../bridge/theater-bridge-protocol'
import { TheaterSyncClient } from '../sync/TheaterSyncClient'
import { TheaterRendererClient } from '../sync/TheaterRendererClient'
import { requestTheaterDisplayCapture } from '../stage/theater-mcp-capture'
import { normalizeStageIframeContent, stageMusicSnapshotHasContent, type StageClueActionEntry, type StagePointerTraceInput } from '../shared/stage-types'
import { dialogAskConfirm } from '@/utils/dialog'
import {
  hasTheaterDialoguePerformanceContent,
  resolveTheaterDialoguePresentation,
  TheaterDialogueRuntime,
  type TheaterDialogueRuntimeSnapshot,
} from '../dialogue/theater-dialogue-runtime'
import type { TheaterDialogueMessage } from '../bridge/theater-dialogue-queue'
import {
  THEATER_DIALOGUE_SURFACE_MESSAGE_TYPES,
  isTheaterDialogueSurfaceCommandMessage,
  isTheaterDialogueSurfaceDisposeMessage,
  isTheaterDialogueSurfaceReadyMessage,
  parseTheaterDialogueSurfaceUrl,
  type TheaterDialogueSurfaceContext,
} from '../dialogue/theater-dialogue-surface'
import { DEFAULT_THEATER_PORTRAIT_FADE_DURATION_MS, theaterPresentationSchema, theaterTransformSchema, theaterVisualStyleSchema, type TheaterPresentation, type TheaterTransform, type TheaterVisualStyle } from '@/types/theaterPresentation'
import type { TheaterEditorCommand, TheaterSection, TheaterSelection } from '@/components/theater-presentation/theaterPresentationEditorState'
import DiceOverlayLoader from '@/features/dice3d/components/DiceOverlayLoader.vue'
import TheaterFloatingHost from './TheaterFloatingHost.vue'
import type { TheaterFloatingWindowAction, TheaterFloatingWindowSummary } from './theater-floating-window'
import type { SChannel } from '@/types'
import { formatSplitChannelDisplayName } from '@/views/split/splitChannelDisplay'
import {
  THEATER_CHAT_FLOATING_OPEN_ACK,
  THEATER_CHAT_FLOATING_OPEN_REQUEST,
  isTheaterChatFloatingOpenRequest,
  type TheaterFloatingResource,
} from '@/utils/theaterFloatingBridge'
import { dice3dRuntime, isDice3DTheaterMessage } from '@/features/dice3d/runtime'
import { useDisplayStore } from '@/stores/display'
import { activateWorldTheater, isTheaterActivationRequired } from '@/services/theaterActivation'
import {
  installTheaterBridgeDebugConsoleCommand,
  isTheaterBridgeDebugEnabled,
} from '../bridge/theater-bridge-debug'
import { resolveTheaterReducedMotion } from '../shared/theater-reduced-motion'
import { defaultDialogueController, dialogueControllerStates, type DialogueController, type DialogueControllerTemplate, type DialogueControllerPatch } from '../dialogue/theater-dialogue-controller'
import type { DialoguePosition } from '../dialogue/theater-dialogue-layout'
import type { InternalSurfaceLinkParams } from '@/utils/internalSurfaceLink'
import TheaterSurfaceLinkModal from './TheaterSurfaceLinkModal.vue'
import TheaterDialogueOverlay from '../dialogue/TheaterDialogueOverlay.vue'

const props = defineProps<{
  surfaceContext?: Pick<InternalSurfaceLinkParams, 'worldId' | 'channelId'>
  transparentBackground?: boolean
  fullMode?: boolean
  dialogueOnly?: boolean
}>()
const emit = defineEmits<{ ready: []; error: [message: string] }>()
const isSurface = computed(() => Boolean(props.surfaceContext))
const presentationOnly = computed(() => isSurface.value && !props.fullMode)
const surfaceLinkVisible = ref(false)

const route = useRoute()
const router = useRouter()
const message = useMessage()
const dialog = useDialog()
const chat = useChatStore()
const user = useUserStore()
const display = useDisplayStore()
const audioStudio = useAudioStudioStore()
const { width } = useWindowSize()

const routeWorldId = computed(() => typeof route.query.worldId === 'string' ? route.query.worldId.trim() : '')
const routeChannelId = computed(() => typeof route.query.channelId === 'string' ? route.query.channelId.trim() : '')
const routePipPreference = computed<boolean | null>(() => {
  if (route.query.pip === '1') return true
  if (route.query.pip === '0') return false
  return null
})
const routeChatPreference = computed<boolean | null>(() => {
  if (route.query.chat === '1') return true
  if (route.query.chat === '0') return false
  return null
})
const worldId = ref(props.surfaceContext?.worldId || routeWorldId.value)
const channelId = ref(props.surfaceContext?.channelId || routeChannelId.value)
const stageStore = createTheaterStageStore()
const sessionId = createTheaterBridgeId('session')
const presentationHost = ref<InstanceType<typeof WorldPresentationHost> | null>(null)
const stageSession = computed(() => !isSurface.value && window === window.top ? sessionId : undefined)
const presentationRole = computed(() => chat.worldDetailMap[worldId.value]?.memberRole)
const canManagePresentation = computed(() => presentationRole.value === 'admin' || presentationRole.value === 'owner')
const presentationReady = computed(() => stageSession.value && !chat.observerMode && user.info.id &&
  chat.currentWorldId === worldId.value && chat.curChannel?.worldId === worldId.value && chat.curChannel.id === channelId.value)
const dialogueRuntime = new TheaterDialogueRuntime()
const dialogueController = ref<DialogueController>(defaultDialogueController())
const dialogueControllerTemplate = ref<DialogueControllerTemplate | null>(null)
const canDragPortraits = computed(() => !presentationOnly.value && (isWorldAdmin.value || chat.worldDetailMap[worldId.value]?.memberRole === 'member'))
const saveDialogueController = async (patch: DialogueControllerPatch) => {
  if (presentationOnly.value) throw new Error('展示浮层不支持修改公共演出设定')
  if (!theaterSync) throw new Error('小剧场尚未连接')
  await theaterSync.patchDialogueController(patch)
}
const savePortraitPosition = async (key: string, position: DialoguePosition) => {
  if (presentationOnly.value) return
  if (!theaterSync) throw new Error('小剧场尚未连接')
  await theaterSync.setDialoguePosition(key, position)
}

installTheaterBridgeDebugConsoleCommand()

const layoutRef = ref<HTMLDivElement | null>(null)
const iframeRef = ref<HTMLIFrameElement | null>(null)
const stageAppRef = ref<InstanceType<typeof StageApp> | null>(null)
const theaterFloatingHostRef = ref<InstanceType<typeof TheaterFloatingHost> | null>(null)
const floatingWindows = ref<TheaterFloatingWindowSummary[]>([])
const floatingChannelOptions = computed(() => {
  const options: { value: string; label: string; title: string }[] = []
  const walk = (nodes: SChannel[], parent = '') => {
    for (const node of nodes) {
      const title = formatSplitChannelDisplayName(node)
      const label = parent ? `${parent} / ${title}` : title
      if (node.id) options.push({ value: node.id, label, title })
      if (node.children?.length) walk(node.children, label)
    }
  }
  walk(chat.currentWorldId === worldId.value ? chat.channelTree : (chat.channelTreeByWorld[worldId.value] || []))
  return options
})
const handleFloatingWindowAction = (action: TheaterFloatingWindowAction) => {
  const host = theaterFloatingHostRef.value
  if (!host) return
  switch (action.type) {
    case 'focus': host.focusWindow(action.id); break
    case 'toggle-hidden': {
      const item = floatingWindows.value.find(item => item.id === action.id)
      if (item) host.setWindowHidden(item.id, !item.hidden)
      break
    }
    case 'toggle-minimized': host.toggleWindowMinimized(action.id); break
    case 'close': host.closeWindow(action.id); break
    case 'close-all': host.closeAllWindows(); break
    case 'add-web':
      if (!host.openCustomWindow({ ...action, source: 'web' })) message.warning('网页浮窗打开失败，请检查 URL')
      break
    case 'add-chat': {
      const channel = floatingChannelOptions.value.find(item => item.value === action.channelId)
      if (!channel || !host.openCustomWindow({ source: 'chat', targetChannelId: channel.value, title: channel.title })) {
        message.warning('聊天频道不可用')
      }
      break
    }
    case 'update-web':
      if (!host.updateCustomWindow({
        source: 'web',
        id: action.id,
        title: action.title,
        url: action.url,
        width: action.width,
        height: action.height,
      })) message.warning('网页浮窗更新失败，请检查 URL')
      break
    case 'update-chat': {
      const channel = floatingChannelOptions.value.find(item => item.value === action.channelId)
      if (!channel || !host.updateCustomWindow({
        source: 'chat',
        id: action.id,
        targetChannelId: channel.value,
        title: channel.title,
      })) message.warning('聊天频道不可用')
      break
    }
  }
}
const stageSurfaceRef = ref<HTMLElement | null>(null)
const splitRatio = ref(0.7)
const splitDragging = ref(false)
const chatHidden = ref(isSurface.value || routeChatPreference.value === false)
const mobileTab = ref<'stage' | 'chat'>('stage')
const mobilePipWidth = ref<number | null>(null)
const mobilePipMinimumWidth = 140
const mobilePipOffset = ref({ x: 0, y: 0 })
let mobilePipResize: { pointerId: number, startX: number, startWidth: number, maximumWidth: number } | null = null
let mobilePipMove: {
  pointerId: number
  startX: number
  startY: number
  startLeft: number
  startTop: number
  startOffsetX: number
  startOffsetY: number
  width: number
  height: number
} | null = null
// 竖屏标准模式下用户拖动后的舞台显式高度；null 表示沿用默认 16:9
const mobileStageHeight = ref<number | null>(null)
const mobileStageResizing = ref(false)
let mobileStageResize: { pointerId: number, startY: number, startHeight: number } | null = null
const isNarrow = computed(() => width.value < 840)
const isPortrait = useMediaQuery('(orientation: portrait)')
const mobilePortraitInputLock = ref(false)
const isMobilePortrait = computed(() => (
  isNarrow.value
  && (isPortrait.value || mobilePortraitInputLock.value)
))
const chatComposerFocused = ref(false)
let mobilePortraitUnlockFrame: number | null = null
const manualPipActive = computed(() => (
  routePipPreference.value === true
))
const mobileAutoPipActive = computed(() => (
  !isSurface.value
  && routePipPreference.value !== false
  && isMobilePortrait.value
  && display.settings.mobileTheaterPipEnabled
))
const theaterPipActive = computed(() => (
  !chatHidden.value
  && (
    manualPipActive.value
    || mobileAutoPipActive.value
  )
))
const resolvedMobilePipWidth = computed(() => mobilePipWidth.value ?? (
  width.value <= 420 ? width.value * 0.54 : Math.min(width.value * 0.58, 320)
))
const theaterPipCompact = computed(() => theaterPipActive.value)
const theaterPipMinimal = computed(() => theaterPipActive.value && resolvedMobilePipWidth.value < 240)
const mobileStageHiddenByInput = computed(() => (
  isMobilePortrait.value
  && display.settings.mobileTheaterHideWhileTyping
  && chatComposerFocused.value
))
const chatVisible = computed(() => (
  !presentationOnly.value && (isMobilePortrait.value
    ? !chatHidden.value
    : isNarrow.value
      ? mobileTab.value === 'chat'
      : !chatHidden.value)
))
const theaterDividerWidth = 7
const mobileStageDividerHeight = 12
const mobileStageResizeEnabled = computed(() => (
  isMobilePortrait.value
  && !theaterPipActive.value
  && !chatHidden.value
  && !mobileStageHiddenByInput.value
))
const chatBridgeOnline = ref(false)
const chatBridgeStatus = ref<TheaterChatBridgeStatus>('connecting')
const theaterSyncing = ref(false)
const theaterSyncReady = ref(false)
const theaterPermissions = ref<string[]>([])
const constructionSceneId = ref<string | null>(null)
const isWorldAdmin = computed(() => {
  const detail = chat.worldDetailMap[worldId.value]
  const role = detail?.memberRole
  const ownerId = detail?.world?.ownerId || chat.worldMap[worldId.value]?.ownerId
  return role === 'owner' || role === 'admin' || String(ownerId || '') === String(user.info?.id || '')
})

const theaterActionErrorMessage = (error: unknown, fallback: string) => {
  const responseMessage = (error as { response?: { data?: { error?: { message?: unknown } } } })
    ?.response?.data?.error?.message
  if (typeof responseMessage === 'string' && responseMessage.trim()) return responseMessage
  return error instanceof Error ? error.message : fallback
}

const sceneDialogueStorageKey = 'sealchat.theater.scene-switch-text.enabled.v1'
const readSceneDialogueEnabled = () => {
  try {
    return window.localStorage.getItem(sceneDialogueStorageKey) === '1'
  } catch {
    return false
  }
}
const sceneDialogueEnabled = ref(typeof window !== 'undefined' && readSceneDialogueEnabled())
const sceneAudioStorageKey = 'sealchat.theater.scene-switch-audio.enabled.v1'
const readSceneAudioEnabled = () => {
  try {
    return window.localStorage.getItem(sceneAudioStorageKey) === '1'
  } catch {
    return false
  }
}
const sceneAudioEnabled = ref(typeof window !== 'undefined' && readSceneAudioEnabled())
type AppearancePreviewState = {
  previewId: string
  draft: TheaterPresentation
  selection: TheaterSelection
  activeSection: TheaterSection
  previewName: string
  previewText: string
  controllerArea?: TheaterTransform
  controllerPortraitStyle?: TheaterVisualStyle
  multiplayerPortraitTransform?: TheaterTransform
}
const appearancePreview = ref<AppearancePreviewState | null>(null)
const characterSnapshot = ref<ChatCharactersSnapshotPayload>({
  revision: 0,
  updatedAt: 0,
  activeIdentityId: null,
  characters: [],
})
let theaterBridge: TheaterHostBridge | null = null
let theaterBridgeGeneration = 0
let theaterSync: TheaterSyncClient | null = null
let theaterRenderer: TheaterRendererClient | null = null
let rendererDisplayStream: MediaStream | null = null
const rendererAuthorized = ref(false)
const rendererAuthorizing = ref(false)
const releaseRendererDisplayStream = () => {
  const stream = rendererDisplayStream
  rendererDisplayStream = null
  stageAppRef.value?.setRendererDisplayStream(null)
  stream?.getTracks().forEach(track => track.stop())
}
const revokeRenderer = () => {
  theaterRenderer?.stop()
  theaterRenderer = null
  releaseRendererDisplayStream()
  rendererAuthorized.value = false
}
const toggleRenderer = async () => {
  if (rendererAuthorized.value) return revokeRenderer()
  if (rendererAuthorizing.value || !theaterSync || !user.info?.id) return
  rendererAuthorizing.value = true
  const sync = theaterSync
  const targetWorld = worldId.value, targetChannel = channelId.value
  const targetUserId = String(user.info.id)
  try {
    const allowed = await dialogAskConfirm(dialog, '允许 AI 协作当前小剧场', '同账号、已授权的 MCP Key 可操作当前视图、执行有业务权限的动作及截图。为完整捕获网页嵌入、视频与跨域 iframe，浏览器会继续请求共享当前标签页；请选择当前 SealChat 标签页。关闭页面、停止共享、断线或切换世界后自动撤销。')
    if (!allowed || theaterSync !== sync || worldId.value !== targetWorld || channelId.value !== targetChannel || user.info?.id !== targetUserId) return
    const displayStream = await requestTheaterDisplayCapture()
    if (theaterSync !== sync || worldId.value !== targetWorld || channelId.value !== targetChannel || user.info?.id !== targetUserId) {
      displayStream.getTracks().forEach(track => track.stop())
      return
    }
    rendererDisplayStream = displayStream
    stageAppRef.value?.setRendererDisplayStream(displayStream)
    const captureTrack = displayStream.getVideoTracks()[0]
    if (!captureTrack || captureTrack.readyState !== 'live') throw new Error('浏览器画面共享已结束')
    const client = new TheaterRendererClient({
      scope: { worldId: targetWorld, scopeType: 'world', channelId: '', inputChannelId: targetChannel },
      userId: targetUserId, sync, getStage: () => stageAppRef.value,
      send: (name, data) => chat.sendAPI(name, data),
      insert: async payload => {
        if (!theaterBridge) throw new Error('chat_bridge_unavailable')
        const result = await theaterBridge.insertRendererChat(payload)
        if (!result.ok) throw new Error('chat_insert_failed')
      },
      confirm: async () => await dialogAskConfirm(dialog, '确认 AI 线索动作', 'AI 请求执行已保存的线索动作，是否继续？') === true,
      onInvalidated: () => { if (theaterRenderer === client) revokeRenderer() },
    })
    theaterRenderer = client
    captureTrack.addEventListener('ended', () => {
      if (rendererDisplayStream === displayStream) revokeRenderer()
    }, { once: true })
    await client.start()
    if (theaterRenderer === client && rendererDisplayStream === displayStream && captureTrack.readyState === 'live') {
      rendererAuthorized.value = true
    } else {
      client.stop()
    }
  } catch (error) {
    revokeRenderer()
    message.warning(error instanceof Error ? error.message : 'renderer 授权失败')
  } finally { rendererAuthorizing.value = false }
}
watch(worldId, revokeRenderer)
watch(() => user.info?.id, revokeRenderer)
let theaterSyncGeneration = 0
const dialogueSurfaceTargets = new Map<Window, TheaterDialogueSurfaceContext>()
interface DialogueSurfaceRuntimeEntry {
  runtime: TheaterDialogueRuntime
  unsubscribe: () => void
}
const dialogueSurfaceRuntimes = new Map<string, DialogueSurfaceRuntimeEntry>()
interface DialogueSurfacePortraitGateState {
  settledKey: string
  pendingKey: string
}
const dialogueSurfacePortraitGateStates = new Map<string, DialogueSurfacePortraitGateState>()
let dialogueSurfaceModeActive = false
let disposed = false
const theaterActivationVisible = ref(false)
const theaterActivationCode = ref('')
const theaterActivationError = ref('')
const theaterActivationSubmitting = ref(false)
let resolveTheaterActivation: ((activated: boolean) => void) | null = null

audioStudio.setPlaybackAuthority(false)

const iframeSrc = computed(() => {
  if (typeof window === 'undefined') return ''
  const url = new URL(window.location.href)
  // 小剧场被嵌入布局频道时，内层聊天与外层文档同址；加标记避免 Chromium 拦截同 URL 的多级嵌套。
  if (window.self !== window.top) url.searchParams.set('__sc_surface', 'theater-chat')
  const params = new URLSearchParams({
    mode: 'theater',
    viewport: 'mobile',
    paneId: 'theater-chat',
    worldId: worldId.value,
    channelId: channelId.value,
    sessionId,
    // 嵌入方（布局频道）已负责频道音频时传 audioOwner=0，避免重复播放。
    audioOwner: presentationOnly.value || route.query.audioOwner === '0' ? '0' : '1',
  })
  url.hash = `/embed?${params.toString()}`
  return url.toString()
})

const normalizeRatio = (value: number) => Math.min(1, Math.max(0, value))

const splitPaneWidth = (ratio: number) => {
  const normalized = normalizeRatio(ratio)
  return `calc(${normalized * 100}% - ${normalized * theaterDividerWidth}px)`
}

const stageSurfaceStyle = computed(() => {
  if (theaterPipActive.value) {
    const style: Record<string, string> = {
      '--mobile-theater-pip-translate-x': `${mobilePipOffset.value.x}px`,
      '--mobile-theater-pip-translate-y': `${mobilePipOffset.value.y}px`,
      '--mobile-theater-pip-min-width': `${mobilePipMinimumWidth}px`,
    }
    if (mobilePipWidth.value !== null) {
      style['--mobile-theater-pip-width'] = `${mobilePipWidth.value}px`
    }
    return style
  }
  if (!isNarrow.value && !chatHidden.value) return { width: splitPaneWidth(splitRatio.value) }
  if (mobileStageResizeEnabled.value && mobileStageHeight.value !== null) {
    // max-height 在视口变化（旋转、软键盘）时保护聊天区，不改写用户拖动得到的高度
    return {
      height: `${mobileStageHeight.value}px`,
      maxHeight: `calc(100% - ${mobileStageDividerHeight}px - min(240px, 35%))`,
      aspectRatio: 'auto',
    }
  }
  return undefined
})

const updateRatio = (clientX: number) => {
  const rect = layoutRef.value?.getBoundingClientRect()
  if (!rect?.width) return
  const availableWidth = Math.max(0, rect.width - theaterDividerWidth)
  if (!availableWidth) return
  const stageWidth = Math.min(availableWidth, Math.max(0, clientX - rect.left))
  splitRatio.value = stageWidth / availableWidth
}

const handleDividerDown = (event: PointerEvent) => {
  if (event.button !== 0) return
  splitDragging.value = true
  ;(event.currentTarget as HTMLElement | null)?.setPointerCapture?.(event.pointerId)
  updateRatio(event.clientX)
}

const handleDividerMove = (event: PointerEvent) => {
  if (splitDragging.value) updateRatio(event.clientX)
}

const stopDivider = (event: PointerEvent) => {
  if (!splitDragging.value) return
  splitDragging.value = false
  ;(event.currentTarget as HTMLElement | null)?.releasePointerCapture?.(event.pointerId)
}

const handleMobilePipResizeDown = (event: PointerEvent) => {
  if (event.button !== 0 || !theaterPipActive.value) return
  const stage = stageSurfaceRef.value?.getBoundingClientRect()
  if (!stage) return
  mobilePipResize = {
    pointerId: event.pointerId,
    startX: event.clientX,
    startWidth: stage.width,
    maximumWidth: Math.max(mobilePipMinimumWidth, Math.min(
      stage.right - 8,
      (window.innerHeight - stage.top - 8) * 16 / 9,
    )),
  }
  ;(event.currentTarget as HTMLElement | null)?.setPointerCapture?.(event.pointerId)
  event.preventDefault()
}

const handleMobilePipResizeMove = (event: PointerEvent) => {
  if (!mobilePipResize || mobilePipResize.pointerId !== event.pointerId) return
  mobilePipWidth.value = Math.min(mobilePipResize.maximumWidth, Math.max(mobilePipMinimumWidth,
    mobilePipResize.startWidth + mobilePipResize.startX - event.clientX,
  ))
}

const stopMobilePipResize = (event: PointerEvent) => {
  if (!mobilePipResize || mobilePipResize.pointerId !== event.pointerId) return
  mobilePipResize = null
  ;(event.currentTarget as HTMLElement | null)?.releasePointerCapture?.(event.pointerId)
}

const handleMobilePipMoveDown = (event: PointerEvent) => {
  if (event.button !== 0 || !theaterPipActive.value) return
  const stage = stageSurfaceRef.value?.getBoundingClientRect()
  if (!stage) return
  mobilePipMove = {
    pointerId: event.pointerId,
    startX: event.clientX,
    startY: event.clientY,
    startLeft: stage.left,
    startTop: stage.top,
    startOffsetX: mobilePipOffset.value.x,
    startOffsetY: mobilePipOffset.value.y,
    width: stage.width,
    height: stage.height,
  }
  ;(event.currentTarget as HTMLElement | null)?.setPointerCapture?.(event.pointerId)
  event.preventDefault()
}

const handleMobilePipMove = (event: PointerEvent) => {
  if (!mobilePipMove || mobilePipMove.pointerId !== event.pointerId) return
  const left = Math.min(
    window.innerWidth - mobilePipMove.width - 8,
    Math.max(8, mobilePipMove.startLeft + event.clientX - mobilePipMove.startX),
  )
  const top = Math.min(
    window.innerHeight - mobilePipMove.height - 8,
    Math.max(8, mobilePipMove.startTop + event.clientY - mobilePipMove.startY),
  )
  mobilePipOffset.value = {
    x: mobilePipMove.startOffsetX + left - mobilePipMove.startLeft,
    y: mobilePipMove.startOffsetY + top - mobilePipMove.startTop,
  }
}

const stopMobilePipMove = (event: PointerEvent) => {
  if (!mobilePipMove || mobilePipMove.pointerId !== event.pointerId) return
  mobilePipMove = null
  ;(event.currentTarget as HTMLElement | null)?.releasePointerCapture?.(event.pointerId)
}

const clampMobileStageHeight = (value: number) => {
  const layoutHeight = layoutRef.value?.getBoundingClientRect().height || 0
  if (!layoutHeight) return value
  const available = Math.max(0, layoutHeight - mobileStageDividerHeight)
  // 聊天至少保留约 35% 可用高度（不超过 240px），舞台至少保留约 15%（不低于 96px）
  const maximum = Math.max(0, available - Math.min(240, available * 0.35))
  const minimum = Math.min(maximum, Math.max(96, available * 0.15))
  return Math.min(maximum, Math.max(minimum, value))
}

const handleMobileStageResizeDown = (event: PointerEvent) => {
  if (event.button !== 0 || !mobileStageResizeEnabled.value) return
  const stage = stageSurfaceRef.value?.getBoundingClientRect()
  if (!stage) return
  mobileStageResize = { pointerId: event.pointerId, startY: event.clientY, startHeight: stage.height }
  mobileStageResizing.value = true
  ;(event.currentTarget as HTMLElement | null)?.setPointerCapture?.(event.pointerId)
  event.preventDefault()
}

const handleMobileStageResizeMove = (event: PointerEvent) => {
  if (!mobileStageResize || mobileStageResize.pointerId !== event.pointerId) return
  mobileStageHeight.value = clampMobileStageHeight(
    mobileStageResize.startHeight + event.clientY - mobileStageResize.startY,
  )
}

const stopMobileStageResize = (event: PointerEvent) => {
  if (!mobileStageResize || mobileStageResize.pointerId !== event.pointerId) return
  mobileStageResize = null
  mobileStageResizing.value = false
  const target = event.currentTarget as HTMLElement | null
  if (target?.hasPointerCapture?.(event.pointerId)) target.releasePointerCapture(event.pointerId)
}

const resetMobileStageHeight = () => {
  mobileStageHeight.value = null
}

// 拖动中途拖动柄被卸载（输入隐藏舞台、进入画中画等）时不会再收到 pointerup，这里补做清理
watch(mobileStageResizeEnabled, (enabled) => {
  if (enabled) return
  mobileStageResize = null
  mobileStageResizing.value = false
})

const resetLayout = () => {
  splitRatio.value = 0.7
  chatHidden.value = isSurface.value || routeChatPreference.value === false
  mobileTab.value = 'stage'
  mobilePipWidth.value = null
  mobilePipOffset.value = { x: 0, y: 0 }
  mobileStageHeight.value = null
}

const toggleChat = () => {
  if (presentationOnly.value) return
  if (isNarrow.value && !isMobilePortrait.value) {
    mobileTab.value = mobileTab.value === 'chat' ? 'stage' : 'chat'
    if (mobileTab.value === 'chat') chatHidden.value = false
    return
  }
  chatHidden.value = !chatHidden.value
}

const exitTheater = async () => {
  await router.push({
    name: 'world-channel',
    params: { worldId: worldId.value, channelId: channelId.value },
  })
}

const dismissTheaterActivation = (activated: boolean) => {
  theaterActivationVisible.value = false
  const resolve = resolveTheaterActivation
  resolveTheaterActivation = null
  resolve?.(activated)
}

const requestTheaterActivation = () => new Promise<boolean>((resolve) => {
  theaterActivationCode.value = ''
  theaterActivationError.value = ''
  resolveTheaterActivation = resolve
  theaterActivationVisible.value = true
})

const submitTheaterActivation = async () => {
  const activationCode = theaterActivationCode.value.trim()
  if (!activationCode) {
    theaterActivationError.value = '请输入激活码'
    return
  }
  theaterActivationSubmitting.value = true
  theaterActivationError.value = ''
  try {
    await activateWorldTheater(worldId.value, activationCode)
    dismissTheaterActivation(true)
  } catch (error) {
    theaterActivationError.value = isTheaterActivationRequired(error)
      ? '激活码错误，请重试'
      : (error instanceof Error ? error.message : '小剧场激活失败')
  } finally {
    theaterActivationSubmitting.value = false
  }
}

const ensureTheaterActivation = async () => {
  try {
    await activateWorldTheater(worldId.value)
    return true
  } catch (error) {
    if (isSurface.value || !isTheaterActivationRequired(error)) throw error
  }
  return requestTheaterActivation()
}

const selectChatCharacter = async (identityId: string) => {
  try {
    await theaterBridge?.selectChatCharacter(identityId)
  } catch (error) {
    message.warning(error instanceof Error ? error.message : '切换角色失败')
  }
}

const selectChatCharacterVariant = async (payload: { identityId: string, variantId: string | null }) => {
  try {
    await theaterBridge?.selectChatCharacterVariant(payload.identityId, payload.variantId)
  } catch (error) {
    message.warning(error instanceof Error ? error.message : '切换差分失败')
  }
}

const openCharacterCard = (payload: {
  resource: TheaterFloatingResource
  clientX: number
  clientY: number
}) => {
  if (!theaterFloatingHostRef.value?.openResource(payload.resource, payload)) {
    message.warning('人物卡浮窗打开失败')
  }
}

const requestTheaterPreload = async (sceneIds: string[]) => {
  try {
    await theaterSync?.requestPreload(sceneIds)
  } catch (error) {
    message.warning(error instanceof Error ? error.message : '场景预加载请求失败')
  }
}

const publishTheaterPointerTrace = (trace: StagePointerTraceInput) => {
  void theaterSync?.publishPointerTrace(trace).catch((error) => {
    message.warning(error instanceof Error ? error.message : '临时轨迹同步失败')
  })
}

const sendSceneDialogue = async (sceneId: string) => {
  const scene = stageStore.state.scenes[sceneId]
  if (chatBridgeStatus.value === 'manual-disconnected' || !sceneDialogueEnabled.value || !scene?.switchText) return
  try {
    const result = await theaterBridge?.sendChatMessage({
      content: scene.switchText,
      channelId: channelId.value,
      preserveComposer: true,
      ...(characterSnapshot.value.activeIdentityId ? { characterId: characterSnapshot.value.activeIdentityId } : {}),
    })
    if (result && !result.ok) message.warning(`场景已切换，台词发送失败：${result.error.message}`)
  } catch (error) {
    message.warning(`场景已切换，台词发送失败：${error instanceof Error ? error.message : '未知错误'}`)
  }
}

const broadcastSceneAudio = async (sceneId: string) => {
  const audio = stageStore.state.scenes[sceneId]?.state.switchAudio
  if (!sceneAudioEnabled.value || !audio || !theaterSync) return
  try {
    await theaterSync.flushPendingChanges()
    await theaterSync.requestSceneAudio(sceneId)
  } catch (error) {
    message.warning(`场景已切换，音效同步失败：${error instanceof Error ? error.message : '未知错误'}`)
  }
}

const applySceneMusic = async (sceneId: string) => {
  const scene = stageStore.state.scenes[sceneId]
  const snapshot = scene?.state.musicSnapshot
  if (chatBridgeStatus.value === 'manual-disconnected' || !scene || !stageMusicSnapshotHasContent(snapshot) || !theaterBridge) return
  try {
    const result = await theaterBridge.applyChatAudioPlaybackSnapshot({
      sceneId,
      sceneName: scene.name,
      snapshot: snapshot!,
    })
    if (!result.ok) message.warning(`场景已切换，音乐应用失败：${result.error.message}`)
  } catch (error) {
    message.warning(`场景已切换，音乐应用失败：${error instanceof Error ? error.message : '未知错误'}`)
  }
}

const runSceneSwitchSideEffects = async (sceneId: string) => {
  // Member switches apply their saved music on the server, without chat controls.
  if (presentationOnly.value || !theaterPermissions.value.includes('stage.scene.switch')) return
  await Promise.all([
    sendSceneDialogue(sceneId),
    broadcastSceneAudio(sceneId),
    applySceneMusic(sceneId),
  ])
}

const recordSceneMusic = async (sceneId: string) => {
  try {
    const result = await theaterBridge?.readChatAudioPlaybackSnapshot()
    if (!result) throw new Error('聊天桥尚未就绪')
    if (!result.ok) throw new Error(result.error.message)
    const scene = stageStore.state.scenes[sceneId]
    if (!scene) throw new Error('场景不存在')
    if (new TextEncoder().encode(JSON.stringify(result.snapshot)).byteLength > (48 << 10)) {
      throw new Error('当前播放列表过大，超过场景 64 KiB 限制')
    }
    stageStore.updateSceneMusicSnapshot(sceneId, result.snapshot)
    await flushTheaterSync()
    message.success(result.snapshot ? '已记录场景音乐' : '音乐工作台为空，已清空场景音乐')
  } catch (error) {
    message.warning(error instanceof Error ? error.message : '记录场景音乐失败')
  }
}

const clearSceneMusic = async (sceneId: string) => {
  stageStore.updateSceneMusicSnapshot(sceneId, null)
  try {
    await flushTheaterSync()
    message.success('已清空场景音乐，当前播放不受影响')
  } catch (error) {
    message.warning(error instanceof Error ? error.message : '清空场景音乐失败')
  }
}

const requestSceneSwitch = async (sceneId: string) => {
  if (constructionSceneId.value && !isWorldAdmin.value && sceneId !== constructionSceneId.value) return
  if (theaterPermissions.value.includes('stage.scene.switch.published')) {
    const client = theaterSync
    if (!client || !stageStore.state.scenes[sceneId]?.published) return
    try {
      await client.switchPublishedScene(sceneId)
    } catch (error) {
      if (client === theaterSync) message.warning(theaterActionErrorMessage(error, '场景切换失败'))
    }
    return
  }
  if (!stageStore.applyScene(sceneId)) return
  if (theaterPermissions.value.includes('stage.scene.switch')) void runSceneSwitchSideEffects(sceneId)
}

const canFollowSceneSwitch = () => !constructionSceneId.value || isWorldAdmin.value

const setConstructionScene = async (sceneId: string | null) => {
  try {
    await theaterSync?.setConstructionScene(sceneId)
    message.success(sceneId ? '施工模式已设定' : '施工模式已关闭')
  } catch (error) {
    message.warning(theaterActionErrorMessage(error, '施工模式设置失败'))
  }
}

watch(width, () => { splitRatio.value = normalizeRatio(splitRatio.value) })
watch(sceneDialogueEnabled, (enabled) => {
  try {
    window.localStorage.setItem(sceneDialogueStorageKey, enabled ? '1' : '0')
  } catch {
    // The setting remains active for this page when storage is unavailable.
  }
})
watch(sceneAudioEnabled, (enabled) => {
  try {
    window.localStorage.setItem(sceneAudioStorageKey, enabled ? '1' : '0')
  } catch {
    // The setting remains active for this page when storage is unavailable.
  }
})

const emptyCharacterSnapshot = (): ChatCharactersSnapshotPayload => ({
  revision: 0,
  updatedAt: 0,
  activeIdentityId: null,
  characters: [],
})

const dialogueSurfaceContextMatches = (context: TheaterDialogueSurfaceContext) => (
  context.worldId === worldId.value && context.channelId === channelId.value
)

const findDialogueSurfaceFrame = (
  source: MessageEventSource | null,
  identityId = '',
): { target: Window; context: TheaterDialogueSurfaceContext } | null => {
  if (!source) return null
  const frames = stageSurfaceRef.value?.querySelectorAll<HTMLIFrameElement>('.theater-iframe-visual-object__frame') || []
  for (const frame of frames) {
    const target = frame.contentWindow
    if (!target || target !== source) continue
    const context = parseTheaterDialogueSurfaceUrl(frame.src)
    if (!context || !dialogueSurfaceContextMatches(context) || (identityId && context.identityId !== identityId)) return null
    return { target, context }
  }
  return null
}

const postDialogueSurfaceRuntime = (
  target: Window,
  context: TheaterDialogueSurfaceContext,
  snapshot: TheaterDialogueRuntimeSnapshot,
) => {
  target.postMessage({
    type: THEATER_DIALOGUE_SURFACE_MESSAGE_TYPES.runtime,
    ...context,
    sessionId,
    snapshot: toRaw(snapshot),
  }, window.location.origin)
}

const postDialogueSurfaceCharacters = (
  target: Window,
  context: TheaterDialogueSurfaceContext,
  snapshot = characterSnapshot.value,
) => {
  target.postMessage({
    type: THEATER_DIALOGUE_SURFACE_MESSAGE_TYPES.characters,
    ...context,
    sessionId,
    snapshot: toRaw(snapshot),
  }, window.location.origin)
}

const forEachDialogueSurface = (visit: (target: Window, context: TheaterDialogueSurfaceContext) => void) => {
  for (const [target, registration] of dialogueSurfaceTargets) {
    const current = findDialogueSurfaceFrame(target, registration.identityId)
    if (!current) {
      dialogueSurfaceTargets.delete(target)
      continue
    }
    visit(current.target, current.context)
  }
}

const getConfiguredDialogueSurfaceIdentityIds = () => {
  const identityIds = new Set<string>()
  for (const object of Object.values(stageStore.activeObjects.value)) {
    if (object.type !== 'iframe') continue
    const context = parseTheaterDialogueSurfaceUrl(normalizeStageIframeContent(object.content?.iframe).url)
    if (context && dialogueSurfaceContextMatches(context)) identityIds.add(context.identityId)
  }
  return identityIds
}

const isStageObjectEffectivelyVisible = (objectId: string) => {
  const objects = stageStore.activeObjects.value
  let current = objects[objectId]
  const visited = new Set<string>()

  while (current) {
    if (!current.visible) return false
    if (!current.parentId) return true
    if (visited.has(current.id)) return false
    visited.add(current.id)
    current = objects[current.parentId]
  }

  return false
}

const hasRenderableDialogueSurfaceForIdentity = (identityId: string | null) => {
  if (!identityId) return false
  const objects = stageStore.activeObjects.value
  for (const object of Object.values(objects)) {
    if (object.type !== 'iframe' || !isStageObjectEffectivelyVisible(object.id)) continue
    const context = parseTheaterDialogueSurfaceUrl(normalizeStageIframeContent(object.content?.iframe).url)
    if (context && dialogueSurfaceContextMatches(context) && context.identityId === identityId) return true
  }
  return false
}

const getDialogueSurfacePortraitGateState = (identityId: string) => {
  let state = dialogueSurfacePortraitGateStates.get(identityId)
  if (!state) {
    state = { settledKey: '', pendingKey: '' }
    dialogueSurfacePortraitGateStates.set(identityId, state)
  }
  return state
}

const resolveDialogueSurfacePortraitGate = (
  identityId: string,
  message: TheaterDialogueMessage,
  reducedMotion: boolean,
) => {
  const state = getDialogueSurfacePortraitGateState(identityId)
  if (!hasRenderableDialogueSurfaceForIdentity(identityId)) {
    state.settledKey = ''
    state.pendingKey = ''
    return false
  }

  const presentation = resolveTheaterDialoguePresentation(message, characterSnapshot.value)
  const portrait = presentation.portrait?.enabled ? presentation.portrait : null
  const portraitKey = portrait
    ? JSON.stringify([
        message.actor.identityId,
        message.actor.variantId || null,
        portrait.media.assetId,
        portrait.media.resourceAttachmentId,
      ])
    : ''
  const fadeDurationMs = portrait?.fadeDurationMs ?? DEFAULT_THEATER_PORTRAIT_FADE_DURATION_MS

  if (reducedMotion || !portrait || presentation.narration.enabled || fadeDurationMs <= 0) {
    state.settledKey = portraitKey
    state.pendingKey = ''
    return false
  }
  if (portraitKey === state.settledKey) {
    state.pendingKey = ''
    return false
  }
  state.pendingKey = portraitKey
  return true
}

const ensureUnrenderedPerformanceDialogueProgressForIdentity = (
  identityId: string,
  snapshot?: TheaterDialogueRuntimeSnapshot,
) => {
  const entry = dialogueSurfaceRuntimes.get(identityId)
  if (!entry) return
  const currentSnapshot = snapshot ?? entry.runtime.getSnapshot()
  const current = currentSnapshot.queue.current
  if (
    !current
    || currentSnapshot.phase !== 'typing'
    || !hasTheaterDialoguePerformanceContent(current.message)
    || hasRenderableDialogueSurfaceForIdentity(identityId)
  ) return
  entry.runtime.completeCurrent(current.message.messageId)
}

const broadcastDialogueRuntimeForIdentity = (
  identityId: string,
  snapshot: TheaterDialogueRuntimeSnapshot,
) => {
  forEachDialogueSurface((target, context) => {
    if (context.identityId === identityId) postDialogueSurfaceRuntime(target, context, snapshot)
  })
}

const broadcastDialogueCharacters = (snapshot = characterSnapshot.value) => {
  forEachDialogueSurface((target, context) => postDialogueSurfaceCharacters(target, context, snapshot))
}

const disposeAllDialogueSurfaceRuntimes = () => {
  for (const [identityId, entry] of dialogueSurfaceRuntimes) {
    entry.unsubscribe()
    entry.runtime.dispose()
    dialogueSurfaceRuntimes.delete(identityId)
  }
  dialogueSurfacePortraitGateStates.clear()
}

const reconcileDialogueSurfaceRuntimes = () => {
  // No per-character iframe is mounted in the dialogue-only surface.
  if (props.dialogueOnly || dialogueController.value.enabled) return
  const configuredIdentityIds = getConfiguredDialogueSurfaceIdentityIds()
  const nextSurfaceMode = configuredIdentityIds.size > 0

  if (nextSurfaceMode !== dialogueSurfaceModeActive) {
    dialogueRuntime.reset()
    dialogueSurfaceModeActive = nextSurfaceMode
    if (!nextSurfaceMode) disposeAllDialogueSurfaceRuntimes()
  }

  if (!nextSurfaceMode) return

  for (const [identityId, entry] of dialogueSurfaceRuntimes) {
    if (configuredIdentityIds.has(identityId)) continue
    entry.unsubscribe()
    entry.runtime.dispose()
    dialogueSurfaceRuntimes.delete(identityId)
    dialogueSurfacePortraitGateStates.delete(identityId)
  }

  for (const identityId of configuredIdentityIds) {
    if (dialogueSurfaceRuntimes.has(identityId)) continue
    const runtime = new TheaterDialogueRuntime({
      reducedMotion: resolveTheaterReducedMotion().effectiveReducedMotion,
      shouldPauseBeforeCurrent: (message, reducedMotion) => (
        resolveDialogueSurfacePortraitGate(identityId, message, reducedMotion)
      ),
    })
    const entry: DialogueSurfaceRuntimeEntry = {
      runtime,
      unsubscribe: () => undefined,
    }
    dialogueSurfaceRuntimes.set(identityId, entry)
    entry.unsubscribe = runtime.subscribe((snapshot) => {
      broadcastDialogueRuntimeForIdentity(identityId, snapshot)
      ensureUnrenderedPerformanceDialogueProgressForIdentity(identityId, snapshot)
    })
  }
}

const handleDialogueMessageCreated = (payload: TheaterDialogueMessagePayload) => {
  if (dialogueController.value.enabled) { dialogueRuntime.created(payload); return }
  reconcileDialogueSurfaceRuntimes()
  if (!dialogueSurfaceModeActive) {
    dialogueRuntime.created(payload)
    return
  }
  const identityId = payload.actor.identityId
  if (!identityId) return
  dialogueSurfaceRuntimes.get(identityId)?.runtime.created(payload)
}

watch(() => dialogueController.value.enabled, (enabled, previous) => {
  if (enabled === previous) return
  if (enabled) {
    if (!dialogueSurfaceModeActive) return
    const snapshots = [...dialogueSurfaceRuntimes.values()].map(entry => entry.runtime.takeSnapshot())
    const template = dialogueRuntime.takeSnapshot()
    const pending = snapshots.flatMap(snapshot => [snapshot.queue.current, ...snapshot.queue.waiting].filter((item): item is NonNullable<typeof item> => item !== null))
      .sort((a, b) => (a.message.displayOrder ?? a.message.createdAt) - (b.message.displayOrder ?? b.message.createdAt) || a.message.messageId.localeCompare(b.message.messageId))
    const unique = [...new Map(pending.map(item => [item.message.messageId, item])).values()]
    const items = unique.map((item, index) => ({ ...item, sequence: index + 1 }))
    template.queue.current = items[0] || null
    template.queue.waiting = items.slice(1)
    template.queue.lastSequence = items.length
    template.queue.dismissedThroughSequence = 0
    template.queue.recentMessageIds = [...new Set([...template.queue.recentMessageIds, ...snapshots.flatMap(snapshot => snapshot.queue.recentMessageIds)])].slice(-512)
    disposeAllDialogueSurfaceRuntimes()
    dialogueSurfaceModeActive = false
    dialogueRuntime.restoreSnapshot(template)
  } else {
    const snapshot = dialogueRuntime.takeSnapshot()
    reconcileDialogueSurfaceRuntimes()
    if (!dialogueSurfaceModeActive) { dialogueRuntime.restoreSnapshot(snapshot); return }
    const pending = [snapshot.queue.current, ...snapshot.queue.waiting].filter((item): item is NonNullable<typeof item> => item !== null)
    for (const [identityId, entry] of dialogueSurfaceRuntimes) {
      const items = pending.filter(item => item.message.actor.identityId === identityId)
      entry.runtime.restoreSnapshot({ ...snapshot, queue: { ...snapshot.queue, current: items[0] || null, waiting: items.slice(1) } })
    }
  }
}, { flush: 'sync' })

const handleDialogueMessageUpdated = (payload: TheaterDialogueMessagePayload) => {
  if (dialogueController.value.enabled) { dialogueRuntime.updated(payload); return }
  reconcileDialogueSurfaceRuntimes()
  if (!dialogueSurfaceModeActive) {
    dialogueRuntime.updated(payload)
    return
  }
  const identityId = payload.actor.identityId
  for (const [runtimeIdentityId, entry] of dialogueSurfaceRuntimes) {
    if (runtimeIdentityId === identityId) entry.runtime.updated(payload)
    else entry.runtime.removed(payload.messageId)
  }
}

const handleDialogueMessageRemoved = (messageId: string) => {
  if (dialogueController.value.enabled) { dialogueRuntime.removed(messageId); return }
  reconcileDialogueSurfaceRuntimes()
  if (!dialogueSurfaceModeActive) {
    dialogueRuntime.removed(messageId)
    return
  }
  for (const entry of dialogueSurfaceRuntimes.values()) entry.runtime.removed(messageId)
}

const handleDialogueSurfaceMessage = (event: MessageEvent) => {
  if (event.origin !== window.location.origin) return
  if (event.source === iframeRef.value?.contentWindow && event.data?.type === 'sealchat.theater.dialogue-controller.patch') {
    if (event.data.worldId !== worldId.value || typeof event.data.requestId !== 'string') return
    const target = iframeRef.value.contentWindow
    const requestedWorld = worldId.value
    const requestId = event.data.requestId
    void saveDialogueController(event.data.patch).then(() => {
      if (worldId.value !== requestedWorld) return
      target?.postMessage({ type: 'sealchat.theater.dialogue-controller.result', requestId, ok: true, state: { ...dialogueControllerStates.value[requestedWorld], canManage: !presentationOnly.value && isWorldAdmin.value, canDrag: canDragPortraits.value } }, window.location.origin)
    }).catch(() => target?.postMessage({ type: 'sealchat.theater.dialogue-controller.result', requestId, ok: false, error: '公共演出设定保存失败' }, window.location.origin))
    return
  }
  if (dialogueController.value.enabled) return
  if (isTheaterDialogueSurfaceReadyMessage(event.data)) {
    if (!dialogueSurfaceContextMatches(event.data)) return
    const surface = findDialogueSurfaceFrame(event.source, event.data.identityId)
    if (!surface) return
    reconcileDialogueSurfaceRuntimes()
    dialogueSurfaceTargets.set(surface.target, surface.context)
    const entry = dialogueSurfaceRuntimes.get(surface.context.identityId)
    if (!entry) return
    postDialogueSurfaceRuntime(surface.target, surface.context, entry.runtime.getSnapshot())
    postDialogueSurfaceCharacters(surface.target, surface.context)
    return
  }
  if (isTheaterDialogueSurfaceDisposeMessage(event.data)) {
    if (!dialogueSurfaceContextMatches(event.data)) return
    for (const [target, registration] of dialogueSurfaceTargets) {
      if (target === event.source && registration.identityId === event.data.identityId) {
        dialogueSurfaceTargets.delete(target)
        break
      }
    }
    return
  }
  if (!isTheaterDialogueSurfaceCommandMessage(event.data)) return
  if (event.data.sessionId !== sessionId || !dialogueSurfaceContextMatches(event.data)) return
  const surface = findDialogueSurfaceFrame(event.source, event.data.identityId)
  if (!surface || dialogueSurfaceTargets.get(surface.target)?.identityId !== surface.context.identityId) return
  reconcileDialogueSurfaceRuntimes()
  const entry = dialogueSurfaceRuntimes.get(surface.context.identityId)
  if (!entry) return
  const runtime = entry.runtime
  const command = event.data.command
  if (command.name === 'complete-current') runtime.completeCurrent(command.messageId)
  else if (command.name === 'skip') runtime.skip()
  else if (command.name === 'close') {
    dialogueSurfacePortraitGateStates.delete(surface.context.identityId)
    runtime.close()
  }
  else if (command.name === 'set-reduced-motion') runtime.setReducedMotion(command.value)
  else if (command.name === 'set-playback-paused') {
    if (!command.value) {
      const currentMessageId = runtime.getSnapshot().queue.current?.message.messageId || ''
      if (!command.messageId || command.messageId !== currentMessageId) return
      if (typeof command.portraitKey === 'string') {
        const state = getDialogueSurfacePortraitGateState(surface.context.identityId)
        state.settledKey = command.portraitKey
        state.pendingKey = ''
      }
    }
    runtime.setPlaybackPaused(command.value, command.portraitKey, command.messageId)
  }
  else runtime.setCharactersPerSecond(command.value)
}

watch(characterSnapshot, snapshot => broadcastDialogueCharacters(snapshot))
watch(
  () => stageStore.state.activeSceneId,
  () => {
    disposeAllDialogueSurfaceRuntimes()
    reconcileDialogueSurfaceRuntimes()
    forEachDialogueSurface(() => undefined)
  },
  { flush: 'post' },
)
watch(
  () => props.dialogueOnly ? null : stageStore.activeObjects.value,
  () => {
    reconcileDialogueSurfaceRuntimes()
    forEachDialogueSurface(() => undefined)
    for (const identityId of dialogueSurfaceRuntimes.keys()) {
      ensureUnrenderedPerformanceDialogueProgressForIdentity(identityId)
    }
  },
  { deep: true, flush: 'post' },
)

const resolveBridgePermissions = (stagePermissions: readonly string[]) => {
  if (presentationOnly.value) return stagePermissions.filter(permission => permission === 'stage.view')
  const memberRole = chat.worldDetailMap[worldId.value]?.memberRole
  const canControlMusic = (memberRole === 'owner' || memberRole === 'admin')
    || (stagePermissions.includes('stage.scene.switch') && stagePermissions.includes('stage.object.edit'))
  return mergeTheaterBridgePermissions(stagePermissions, canControlMusic, isWorldAdmin.value)
}

const readClueOptions = async (): Promise<ChatClueOptionsReadResult> => {
  if (!theaterBridge) return { ok: false, error: { code: 'BRIDGE_NOT_READY', message: '聊天桥接尚未初始化' } }
  return theaterBridge.readClueOptions()
}

const readClueAccess = async (clueId: string): Promise<ChatClueAccessReadResult> => {
  if (!theaterBridge) return { ok: false, error: { code: 'BRIDGE_NOT_READY', message: '聊天桥接尚未初始化' } }
  return theaterBridge.readClueAccess(clueId)
}

const confirmClueEntry = async (entry: StageClueActionEntry) => {
  let clueName = entry.clueId
  try {
    const result = await readClueOptions()
    if (result.ok) clueName = result.clues.find((clue) => clue.id === entry.clueId)?.title || entry.clueId
  } catch {
    // Fall back to the persisted clue id when the live title cannot be read.
  }
  const configuredCount = entry.targets.filter((target) => target.access !== 'keep').length
  return (await dialogAskConfirm(dialog, '确认触发线索动作', `将触发线索“${clueName}”，并应用 ${configuredCount} 名成员的权限配置。`)) === true
}

const startTheaterBridge = () => {
  if (!worldId.value || !channelId.value || typeof window === 'undefined') return
  const generation = ++theaterBridgeGeneration
  disposeAllDialogueSurfaceRuntimes()
  dialogueSurfaceModeActive = false
  dialogueSurfaceTargets.clear()
  dialogueRuntime.reset()
  theaterBridge?.stop()
  theaterBridge = null
  chatBridgeOnline.value = false
  chatBridgeStatus.value = 'connecting'
  characterSnapshot.value = emptyCharacterSnapshot()
  const memberRole = chat.worldDetailMap[worldId.value]?.memberRole
  const stagePermissions = theaterPermissions.value.length
    ? theaterPermissions.value
    : memberRole === 'owner' || memberRole === 'admin'
      ? ['stage.view', 'stage.scene.switch', 'stage.object.edit', 'stage.action.trigger']
      : ['stage.view', 'stage.object.edit.delegated', 'stage.action.trigger']
  const permissions = resolveBridgePermissions(stagePermissions)
  let bridge: TheaterHostBridge
  bridge = new TheaterHostBridge({
    context: { worldId: worldId.value, channelId: channelId.value, sessionId },
    stageStore,
    getChatWindow: () => iframeRef.value?.contentWindow || null,
    origin: window.location.origin,
    userId: user.info?.id ? String(user.info.id) : '',
    permissions,
    debug: () => import.meta.env.DEV || route.query.bridgeDebug === '1' || isTheaterBridgeDebugEnabled(),
    onChatOnlineChange: (online) => {
      if (generation === theaterBridgeGeneration && theaterBridge === bridge) chatBridgeOnline.value = online
    },
    onChatBridgeStatusChange: (status) => {
      if (generation === theaterBridgeGeneration && theaterBridge === bridge) chatBridgeStatus.value = status
    },
    onCharacterSnapshotChange: (snapshot) => {
      if (generation === theaterBridgeGeneration && theaterBridge === bridge) characterSnapshot.value = snapshot
    },
    onChatMessageCreated: payload => {
      if (generation === theaterBridgeGeneration && theaterBridge === bridge) handleDialogueMessageCreated(payload)
    },
    onChatMessageUpdated: payload => {
      if (generation === theaterBridgeGeneration && theaterBridge === bridge) handleDialogueMessageUpdated(payload)
    },
    onChatMessageRemoved: ({ messageId }) => {
      if (generation === theaterBridgeGeneration && theaterBridge === bridge) handleDialogueMessageRemoved(messageId)
    },
    onSceneApplied: (sceneId) => {
      if (generation === theaterBridgeGeneration && theaterBridge === bridge) {
        void runSceneSwitchSideEffects(sceneId)
      }
    },
    triggerSequenceScene: async (payload, sceneId, stepId, loop) => {
      if (!theaterSync || !canFollowSceneSwitch()) throw new Error('当前无法切换场景')
      try {
        await theaterSync.triggerSequenceScene(payload, sceneId, stepId, loop)
      } catch (error) {
        message.warning(theaterActionErrorMessage(error, '场景序列切换失败'))
        throw error
      }
    },
    triggerStageAction: async (payload) => {
      if (!theaterSync) return false
      try {
        const handled = await theaterSync.triggerAction(payload)
        if (handled === true && payload.action.type === 'scene.apply' && canFollowSceneSwitch()) {
          await runSceneSwitchSideEffects(stageStore.state.activeSceneId)
        }
        return handled
      } catch (error) {
        message.warning(theaterActionErrorMessage(error, '舞台动作执行失败'))
        if (payload.stepId) throw error
        return true
      }
    },
    triggerStageActionBatch: async (payloads) => {
      if (!theaterSync) return false
      try {
        const handled = await theaterSync.triggerActionBatch(payloads)
        if (handled === true && payloads.some((payload) => payload.action.type === 'scene.apply') && canFollowSceneSwitch()) {
          await runSceneSwitchSideEffects(stageStore.state.activeSceneId)
        }
        return handled
      } catch (error) {
        message.warning(theaterActionErrorMessage(error, '舞台动作批量执行失败'))
        return true
      }
    },
    playStageEffect: (effectId, triggerId, stop) => stageAppRef.value?.playEffect(effectId, triggerId, stop) === true,
    playAutomaticText: (id, execution, stop) => stageAppRef.value?.playAutomaticText(id, execution, stop) === true,
  })
  theaterBridge = bridge
  void bridge.start().catch((error) => {
    if (generation === theaterBridgeGeneration && theaterBridge === bridge) chatBridgeStatus.value = 'error'
    console.warn('[theater-bridge] host startup failed', error)
  })
}

const disconnectTheaterChatBridge = () => {
  dialogueRuntime.close()
  for (const entry of dialogueSurfaceRuntimes.values()) entry.runtime.close()
  theaterBridge?.disconnectChatBridge()
}

const reconnectTheaterChatBridge = () => {
  try {
    theaterBridge?.reconnectChatBridge()
  } catch (error) {
    message.warning(error instanceof Error ? error.message : '聊天桥接重连失败')
  }
}

const startTheaterSync = async () => {
  revokeRenderer()
  const generation = ++theaterSyncGeneration
  const targetWorldId = worldId.value
  const targetChannelId = channelId.value
  const previousClient = theaterSync
  theaterSync = null
  theaterSyncReady.value = false
  theaterSyncing.value = false
  theaterPermissions.value = []
  constructionSceneId.value = null
  dialogueRuntime.reset()
  disposeAllDialogueSurfaceRuntimes()
  dialogueController.value = defaultDialogueController()
  dialogueControllerTemplate.value = null
  await previousClient?.stop()
  const isCurrent = () => generation === theaterSyncGeneration
  if (!isCurrent() || !targetWorldId || !targetChannelId) return
  // InternalSurfaceView 已建立上下文，独立浮层只启动业务运行时。
  if (!isSurface.value) {
    if (chat.currentWorldId !== targetWorldId) chat.setCurrentWorld(targetWorldId)
    await chat.tryInit()
    if (!isCurrent()) return
    await chat.worldDetail(targetWorldId)
    if (!isCurrent()) return
    const currentChannelId = channelId.value
    if (chat.curChannel?.id !== currentChannelId) {
      const switched = await chat.channelSwitchTo(currentChannelId)
      if (!isCurrent()) return
      if (!switched) throw new Error('无法进入小剧场频道')
    }
  }
  const client = new TheaterSyncClient({
    worldId: targetWorldId,
    channelId: '',
    inputChannelId: channelId.value,
    getChatIdentity: () => {
      const { activeIdentityId, characters } = characterSnapshot.value
      const active = characters.find(character => character.identityId === activeIdentityId)
      return active && { identityId: active.identityId, identityVariantId: active.activeVariantId ?? undefined }
    },
    scopeType: 'world',
    store: stageStore,
    readOnly: presentationOnly.value,
    sendGatewayAPI: (apiName, data) => chat.sendAPI(apiName, data),
    onPermissionsChange: (permissions) => {
      if (!isCurrent() || theaterSync !== client) return
      theaterPermissions.value = permissions
      theaterBridge?.setPermissions(resolveBridgePermissions(permissions))
    },
    onRuntimeStateChange: (state) => {
      if (!isCurrent() || theaterSync !== client) return
      dialogueController.value = state.dialogueController
      dialogueControllerTemplate.value = state.dialogueControllerTemplate
      iframeRef.value?.contentWindow?.postMessage({ type: 'sealchat.theater.dialogue-controller.state', worldId: worldId.value, state: { controller: state.dialogueController, template: state.dialogueControllerTemplate, revision: state.revision, canManage: !presentationOnly.value && isWorldAdmin.value, canDrag: canDragPortraits.value } }, window.location.origin)
      constructionSceneId.value = state.constructionSceneId
    },
    onSyncingChange: (syncing) => {
      if (isCurrent() && theaterSync === client) theaterSyncing.value = syncing
    },
    onPreloadRequested: (sceneIds, requestId) => {
      if (isCurrent() && theaterSync === client) void stageAppRef.value?.preloadScenes(sceneIds, requestId)
    },
    onPointerTrace: (trace) => {
      if (isCurrent() && theaterSync === client) stageAppRef.value?.appendPointerTrace(trace)
    },
    onEffectTriggered: (effectId, triggerId, sceneId, stop) => {
      if (isCurrent() && theaterSync === client) {
        if (sceneId && sceneId !== stageStore.state.activeSceneId) return false
        return stageAppRef.value?.playEffect(effectId, triggerId, stop) === true
      }
      return false
    },
    onSceneAudioTriggered: (assetId, volume, triggerId) => {
      if (!presentationOnly.value && isCurrent() && theaterSync === client) stageAppRef.value?.playSceneAudio(assetId, volume, triggerId)
    },
    onVisibilityTriggered: (changes, triggerId) => {
      if (isCurrent() && theaterSync === client) stageAppRef.value?.playVisibilityTransitions(changes, triggerId)
    },
    onError: (error) => {
      if (isCurrent() && theaterSync === client) message.warning(error)
    },
    confirmClueEntry,
  })
  if (!isCurrent()) return
  theaterSync = client
  try {
    await client.start()
    if (!isCurrent() || theaterSync !== client) {
      await client.stop()
      return
    }
    theaterSyncReady.value = true
    emit('ready')
  } catch (error) {
    await client.stop()
    if (theaterSync === client) theaterSync = null
    if (isCurrent()) throw error
  }
}

const flushTheaterSync = async () => {
  await theaterSync?.flushPendingChanges()
}

const cancelMobilePortraitUnlock = () => {
  if (mobilePortraitUnlockFrame === null) return
  cancelAnimationFrame(mobilePortraitUnlockFrame)
  mobilePortraitUnlockFrame = null
}

const postTheaterLayoutState = () => {
  iframeRef.value?.contentWindow?.postMessage({
    type: 'sealchat.theater.layout-state',
    sessionId,
    pipActive: theaterPipActive.value,
  }, window.location.origin)
}

const handleChatFrameLoad = () => {
  cancelMobilePortraitUnlock()
  chatComposerFocused.value = false
  mobilePortraitInputLock.value = false
  theaterBridge?.handleChatFrameLoad()
  postTheaterLayoutState()
}

watch(theaterPipActive, () => {
  postTheaterLayoutState()
})

const handleTheaterContext = (event: MessageEvent) => {
  if (event.origin === location.origin && event.data?.type === 'sealchat.theater.open-presentation') {
    const data = event.data
    if (!presentationReady.value || data.sessionId !== sessionId || data.worldId !== worldId.value || data.channelId !== channelId.value ||
      (event.source !== iframeRef.value?.contentWindow && !theaterFloatingHostRef.value?.ownsChatSource(event.source))) return
    if (data.panel === 'world-presentation' && canManagePresentation.value) presentationHost.value?.open()
    if (data.panel === 'text-effect' && (canManagePresentation.value || presentationRole.value === 'member')) presentationHost.value?.openText()
    return
  }
  if (event.origin !== window.location.origin || event.source !== iframeRef.value?.contentWindow) return
  const data = event.data as Record<string, unknown> | null
  if (!data) return
  if (data.type === 'sealchat.theater.world-navigation') {
    if (isSurface.value || data.sessionId !== sessionId) return
    if (data.target === 'world-lobby') {
      void router.push({ name: 'world-lobby' })
    } else if (data.target === 'world-detail') {
      void router.push({ name: 'world-detail', params: { worldId: worldId.value } })
    }
    return
  }
  if (data.type === 'sealchat.theater.composer-focus') {
    if (data.sessionId !== sessionId || typeof data.focused !== 'boolean') return
    if (data.focused) {
      cancelMobilePortraitUnlock()
      if (isMobilePortrait.value) mobilePortraitInputLock.value = true
    } else {
      chatComposerFocused.value = false
      cancelMobilePortraitUnlock()
      mobilePortraitUnlockFrame = requestAnimationFrame(() => {
        mobilePortraitUnlockFrame = null
        if (!chatComposerFocused.value) mobilePortraitInputLock.value = false
      })
      return
    }
    chatComposerFocused.value = data.focused
    return
  }
  if (data.type === THEATER_CHAT_FLOATING_OPEN_REQUEST) {
    if (!isTheaterChatFloatingOpenRequest(data)) return
    const channel = floatingChannelOptions.value.find(item => item.value === data.channelId.trim())
    const accepted = !!channel && theaterFloatingHostRef.value?.openCustomWindow({
      source: 'chat',
      targetChannelId: channel.value,
      title: channel.title,
    }) === true
    iframeRef.value?.contentWindow?.postMessage({
      type: THEATER_CHAT_FLOATING_OPEN_ACK,
      requestId: data.requestId,
      accepted,
    }, window.location.origin)
    return
  }
  if (data.type === 'sealchat.theater.appearance-preview.stop') {
    appearancePreview.value = null
    return
  }
  if (data.type === 'sealchat.theater.appearance.invalidated') {
    if (data.sessionId !== sessionId || typeof data.channelId !== 'string') return
    window.dispatchEvent(new CustomEvent('sealchat:theater-appearance-invalidated', {
      detail: { channelId: data.channelId, targetUserId: data.targetUserId },
    }))
    return
  }
  if (data.type === 'sealchat.theater.appearance-preview.start' || data.type === 'sealchat.theater.appearance-preview.update') {
    const parsed = theaterPresentationSchema.safeParse(data.draft)
    const controllerArea = data.controllerArea === undefined ? undefined : theaterTransformSchema.safeParse(data.controllerArea)
    const controllerPortraitStyle = data.controllerPortraitStyle === undefined ? undefined : theaterVisualStyleSchema.safeParse(data.controllerPortraitStyle)
    const multiplayerPortraitTransform = data.multiplayerPortraitTransform === undefined ? undefined : theaterTransformSchema.safeParse(data.multiplayerPortraitTransform)
    if (!parsed.success || controllerArea?.success === false || controllerPortraitStyle?.success === false || multiplayerPortraitTransform?.success === false || typeof data.previewId !== 'string' || !data.selection || typeof data.selection !== 'object' || typeof data.activeSection !== 'string') return
    appearancePreview.value = {
      previewId: data.previewId,
      draft: parsed.data,
      selection: data.selection as TheaterSelection,
      activeSection: data.activeSection as TheaterSection,
      previewName: typeof data.previewName === 'string' ? data.previewName : '角色名',
      previewText: typeof data.previewText === 'string' ? data.previewText : '夜色正好，我们该出发了。',
      controllerArea: controllerArea?.data,
      controllerPortraitStyle: controllerPortraitStyle?.data,
      multiplayerPortraitTransform: multiplayerPortraitTransform?.data,
    }
    return
  }
  if (
    data.type !== 'sealchat.theater.context'
    || data.sessionId !== sessionId
    || typeof data.worldId !== 'string'
    || typeof data.channelId !== 'string'
  ) return
  const nextWorldId = data.worldId.trim()
  const nextChannelId = data.channelId.trim()
  if (!nextWorldId || !nextChannelId || (nextWorldId === worldId.value && nextChannelId === channelId.value)) return
  if (isSurface.value) return
  const worldChanged = nextWorldId !== worldId.value
  worldId.value = nextWorldId
  channelId.value = nextChannelId
  void router.replace({
    name: 'theater',
    query: { ...route.query, worldId: nextWorldId, channelId: nextChannelId },
  })
  startTheaterBridge()
  if (worldChanged) {
    void startTheaterSync().catch((error) => {
      message.error(error instanceof Error ? error.message : '小剧场同步启动失败')
    })
  } else {
    theaterSync?.setInputChannelId(nextChannelId)
    theaterRenderer?.setInputChannelId(nextChannelId)
    if (chat.curChannel?.id !== nextChannelId) {
      void chat.channelSwitchTo(nextChannelId)
    }
  }
}

const sendAppearancePreviewCommand = (command: TheaterEditorCommand, transient = false) => {
  const preview = appearancePreview.value
  const target = iframeRef.value?.contentWindow
  if (!preview || !target) return
  target.postMessage({
    type: 'sealchat.theater.appearance-preview.command',
    previewId: preview.previewId,
    command,
    transient,
  }, window.location.origin)
}

const sendAppearancePreviewPhase = (phase: 'start' | 'end') => {
  const preview = appearancePreview.value
  const target = iframeRef.value?.contentWindow
  if (!preview || !target) return
  target.postMessage({
    type: 'sealchat.theater.appearance-preview.command',
    previewId: preview.previewId,
    phase,
  }, window.location.origin)
}

onMounted(async () => {
  if (!worldId.value || !channelId.value) {
    message.warning('请先进入频道')
    await router.replace({ name: 'home' })
    return
  }
  try {
    const activated = await ensureTheaterActivation()
    if (disposed) return
    if (!activated) {
      await exitTheater()
      return
    }
    startTheaterBridge()
    window.addEventListener('message', handleTheaterContext)
    window.addEventListener('message', handleDialogueSurfaceMessage)
	if (!props.dialogueOnly) window.addEventListener('message', handleDice3DMessage)
    await startTheaterSync()
  } catch (error) {
    if (disposed) return
    const description = error instanceof Error ? error.message : '小剧场同步启动失败'
    if (isSurface.value) emit('error', description)
    else message.error(description)
  }
})

onBeforeUnmount(() => {
  disposed = true
  revokeRenderer()
  cancelMobilePortraitUnlock()
  theaterBridgeGeneration += 1
  theaterSyncGeneration += 1
  window.removeEventListener('message', handleTheaterContext)
  window.removeEventListener('message', handleDialogueSurfaceMessage)
	window.removeEventListener('message', handleDice3DMessage)
  disposeAllDialogueSurfaceRuntimes()
  dialogueSurfaceTargets.clear()
  appearancePreview.value = null
  theaterBridge?.stop()
  theaterBridge = null
  chatBridgeOnline.value = false
  chatBridgeStatus.value = 'disconnected'
  dialogueRuntime.dispose()
  void theaterSync?.stop()
  theaterSync = null
  audioStudio.setPlaybackAuthority(true)
})

function handleDice3DMessage(event: MessageEvent) {
	if (!isDice3DTheaterMessage(event)) return
	dice3dRuntime.play(event.data.payload)
}
</script>

<template>
  <main
    class="theater-host"
    :class="{ 'is-surface': isSurface, 'is-transparent': props.transparentBackground }"
    :data-rich-message-world-id="worldId || undefined"
    :data-rich-message-channel-id="channelId || undefined"
  >
    <WorldPresentationHost v-if="presentationReady" ref="presentationHost" :key="`${user.info.id}:${worldId}:${channelId}`"
      :world-id="worldId" :channel-id="channelId" :can-manage="canManagePresentation" />
    <TheaterSurfaceLinkModal v-if="!presentationOnly" v-model:show="surfaceLinkVisible" :world-id="worldId" :channel-id="channelId" />
    <n-modal
      v-model:show="theaterActivationVisible"
      preset="dialog"
      title="激活小剧场"
      :mask-closable="false"
      :close-on-esc="false"
      :closable="false"
    >
      <n-form-item label="激活码" :validation-status="theaterActivationError ? 'error' : undefined" :feedback="theaterActivationError">
        <n-input
          v-model:value="theaterActivationCode"
          type="password"
          show-password-on="click"
          placeholder="请输入激活码"
          :disabled="theaterActivationSubmitting"
          @keyup.enter="submitTheaterActivation"
        />
      </n-form-item>
      <template #action>
        <n-space justify="end">
          <n-button :disabled="theaterActivationSubmitting" @click="dismissTheaterActivation(false)">取消</n-button>
          <n-button type="primary" :loading="theaterActivationSubmitting" @click="submitTheaterActivation">确定</n-button>
        </n-space>
      </template>
    </n-modal>
    <div
      ref="layoutRef"
      class="theater-host-layout"
      :class="{
        'is-dragging': splitDragging,
        'is-mobile-stage-resizing': mobileStageResizing,
        'is-narrow': isNarrow,
        'is-chat-hidden': chatHidden,
        'is-mobile-portrait': isMobilePortrait,
        'is-theater-pip': theaterPipActive,
        'is-mobile-stage-hidden': mobileStageHiddenByInput,
      }"
    >
      <section
		ref="stageSurfaceRef"
		v-show="theaterPipActive || isMobilePortrait || !isNarrow || mobileTab === 'stage'"
        class="theater-host-stage"
        :class="{ 'is-sync-pending': !theaterSyncReady }"
        :style="stageSurfaceStyle"
      >
        <TheaterDialogueOverlay
          v-if="props.dialogueOnly"
          :runtime="dialogueRuntime"
          :character-snapshot="characterSnapshot"
          :world-id="worldId"
          :channel-id="channelId"
          :controller="dialogueController"
          :controller-template="dialogueControllerTemplate"
          :can-drag-portraits="canDragPortraits"
          :save-portrait-position="savePortraitPosition"
        />
        <StageApp
          v-else
          ref="stageAppRef"
          :store="stageStore"
          :transparent-backdrop="theaterPipActive || props.transparentBackground"
          :hide-background="props.transparentBackground"
          :presentation-only="presentationOnly"
          :fit-to-viewport="isSurface"
          :pip-compact="theaterPipCompact"
          :pip-minimal="theaterPipMinimal"
          :floating-windows="floatingWindows"
          :floating-channel-options="floatingChannelOptions"
          @floating-window-action="handleFloatingWindowAction"
          :world-id="worldId"
          :channel-id="channelId"
          scope-type="world"
          :character-snapshot="characterSnapshot"
          :chat-bridge-online="chatBridgeOnline"
          :chat-bridge-status="chatBridgeStatus"
          :chat-visible="chatVisible"
          :sync-ready="theaterSyncReady"
          :syncing="theaterSyncing"
          :renderer-authorized="rendererAuthorized"
          :renderer-authorizing="rendererAuthorizing"
          :permissions="theaterPermissions"
          :construction-scene-id="constructionSceneId"
          :dialogue-runtime="dialogueRuntime"
          :dialogue-controller="dialogueController"
          :dialogue-controller-template="dialogueControllerTemplate"
          :can-manage-dialogue="!presentationOnly && isWorldAdmin"
          :can-drag-portraits="canDragPortraits"
          :save-dialogue-controller="saveDialogueController"
          :save-portrait-position="savePortraitPosition"
          :appearance-preview="appearancePreview"
          :scene-dialogue-enabled="sceneDialogueEnabled"
          :scene-audio-enabled="sceneAudioEnabled"
          :sync-before-organizer-write="flushTheaterSync"
          :read-clue-options="readClueOptions"
          :read-clue-access="readClueAccess"
          @action-triggered="theaterBridge?.triggerStageAction($event)"
          @sequence-triggered="theaterBridge?.triggerStageSequence($event)"
          @live-text="(id, stop, requestId) => theaterSync?.triggerLiveText(id, stop, requestId).catch(error => message.warning(theaterActionErrorMessage(error, '文字特效操作失败')))"
          @pointer-trace="publishTheaterPointerTrace($event)"
          @preload-requested="requestTheaterPreload"
          @scene-switch-requested="requestSceneSwitch"
          @construction-scene-change-requested="setConstructionScene"
          @scene-music-record-requested="recordSceneMusic"
          @scene-music-clear-requested="clearSceneMusic"
          @update-scene-dialogue-enabled="sceneDialogueEnabled = $event"
          @update-scene-audio-enabled="sceneAudioEnabled = $event"
          @select-character="selectChatCharacter"
          @select-character-variant="selectChatCharacterVariant"
          @open-character-card="openCharacterCard"
          @toggle-chat="toggleChat"
          @open-surface-link="surfaceLinkVisible = true"
          @disconnect-chat-bridge="disconnectTheaterChatBridge"
          @reconnect-chat-bridge="reconnectTheaterChatBridge"
          @toggle-renderer="toggleRenderer"
          @reset-layout="resetLayout"
          @exit-theater="exitTheater"
          @appearance-preview-command="sendAppearancePreviewCommand"
          @appearance-preview-phase="sendAppearancePreviewPhase"
        />
        <div v-if="!props.dialogueOnly && !theaterSyncReady" class="theater-sync-loading">正在加载后端舞台……</div>
		<DiceOverlayLoader
          v-if="!props.dialogueOnly && display.settings.dice3dEnabled"
          :surface-element="stageSurfaceRef"
          :chat-surface-element="iframeRef"
        />
			<TheaterFloatingHost v-if="!isSurface" ref="theaterFloatingHostRef" :stage-session="stageSession" :chat-frame="iframeRef" :world-id="worldId" :channel-id="channelId" :dock-minimized-characters="isNarrow" @windows-change="floatingWindows = $event" />
        <div
          v-if="theaterPipActive"
          class="theater-mobile-pip-move"
          role="button"
          aria-label="移动小剧场画中画"
          @pointerdown.stop="handleMobilePipMoveDown"
          @pointermove.stop="handleMobilePipMove"
          @pointerup.stop="stopMobilePipMove"
          @pointercancel.stop="stopMobilePipMove"
        />
        <div
          v-if="theaterPipActive"
          class="theater-mobile-pip-resize"
          role="separator"
          aria-label="调整小剧场画中画大小"
          @pointerdown.stop="handleMobilePipResizeDown"
          @pointermove.stop="handleMobilePipResizeMove"
          @pointerup.stop="stopMobilePipResize"
          @pointercancel.stop="stopMobilePipResize"
        />
      </section>

      <div
        v-if="mobileStageResizeEnabled"
        class="theater-mobile-stage-divider"
        role="separator"
        aria-orientation="horizontal"
        aria-label="调整舞台与聊天高度"
        title="拖动调整舞台高度，双击恢复 16:9"
        @pointerdown="handleMobileStageResizeDown"
        @pointermove="handleMobileStageResizeMove"
        @pointerup="stopMobileStageResize"
        @pointercancel="stopMobileStageResize"
        @lostpointercapture="stopMobileStageResize"
        @dblclick="resetMobileStageHeight"
      />

      <div
        v-if="!isNarrow && !chatHidden && !theaterPipActive"
        class="theater-host-divider"
        role="separator"
        aria-label="调整舞台与聊天宽度"
        @pointerdown="handleDividerDown"
        @pointermove="handleDividerMove"
        @pointerup="stopDivider"
        @pointercancel="stopDivider"
      ><n-icon><ArrowsMaximize /></n-icon></div>

      <section
        v-show="!chatHidden && (theaterPipActive || isMobilePortrait || !isNarrow || mobileTab === 'chat')"
        class="theater-host-chat"
        :style="!isNarrow ? { width: splitPaneWidth(1 - splitRatio) } : undefined"
      >
        <n-button
          v-if="isNarrow"
          class="theater-host-chat-close"
          quaternary
          circle
          aria-label="隐藏聊天"
          @click="toggleChat"
        ><template #icon><n-icon><MessageOff /></n-icon></template></n-button>
        <iframe
          ref="iframeRef"
          :data-stage-session="stageSession"
          class="theater-host-chat-frame"
          title="SealChat 小剧场聊天"
          :src="iframeSrc"
          frameborder="0"
          allow="autoplay; clipboard-read; clipboard-write"
          @load="handleChatFrameLoad"
        />
      </section>
    </div>
  </main>
</template>

<style scoped>
.theater-host { position: relative; height: 100vh; width: 100vw; overflow: hidden; color: var(--sc-text-primary, #f4f4f5); background: var(--sc-bg-page, #141418); }
.theater-host.is-transparent { background: transparent; }
.theater-host.is-transparent :deep(.theater-stage-app), .theater-host.is-transparent :deep(.theater-stage-viewport) { background: transparent; }
.theater-host.is-surface .theater-host-stage { border: 0; }
.theater-host-layout { width: 100%; height: 100%; display: flex; overflow: hidden; }
.theater-host-stage, .theater-host-chat { min-width: 0; height: 100%; overflow: hidden; }
.theater-host-stage { position: relative; }
.theater-host-stage.is-sync-pending :deep(.theater-stage-app) { pointer-events: none; opacity: .55; }
.theater-sync-loading { position: absolute; z-index: 20; inset: 0; display: grid; place-items: center; color: var(--sc-text-primary, #f4f4f5); background: color-mix(in srgb, var(--sc-bg-page, #141418) 76%, transparent); font-size: 13px; }
.theater-host-layout.is-chat-hidden .theater-host-stage { width: 100% !important; }
.theater-host-divider { position: relative; z-index: 3; width: 7px; flex: 0 0 7px; display: grid; place-items: center; overflow: visible; color: var(--sc-fg-muted, #71717a); background: var(--sc-bg-header, #262626); cursor: col-resize; touch-action: none; user-select: none; }
.theater-host-divider::before { content: ''; position: absolute; inset: 0 2px; background: var(--sc-border-mute, rgba(255, 255, 255, .08)); }
.theater-host-divider :deep(svg) { position: relative; width: 12px; padding: 2px 0; border-radius: 4px; background: var(--sc-bg-header, #262626); }
.theater-host-divider:hover::before, .is-dragging .theater-host-divider::before { background: #3b82f6; }
.theater-host-chat { position: relative; border-left: 1px solid var(--sc-border-mute, rgba(255, 255, 255, .08)); background: var(--sc-bg-surface, #1b1b20); }
.theater-host-chat-frame { width: 100%; height: 100%; display: block; box-sizing: border-box; margin: 0; border: 0; outline: 0; background: var(--sc-bg-surface, #1b1b20); }
.is-dragging .theater-host-chat-frame, .is-mobile-stage-resizing .theater-host-chat-frame { pointer-events: none; }
.theater-host-chat-close { position: absolute; z-index: 4; top: 8px; left: 8px; width: 34px; height: 34px; background: color-mix(in srgb, var(--sc-bg-elevated, #26262c) 92%, transparent); box-shadow: 0 6px 18px rgba(0, 0, 0, .2); }
.theater-host-layout.is-narrow { display: block; }
/* 窄屏把隐藏聊天按钮移到右侧、聊天头部下方，避免覆盖 iframe 内左上频道切换入口与右侧头部操作 */
.theater-host-layout.is-narrow .theater-host-chat-close { top: calc(3.5rem + max(8px, env(safe-area-inset-top, 0px))); right: max(8px, env(safe-area-inset-right, 0px)); left: auto; }
.theater-host-layout.is-narrow .theater-host-stage, .theater-host-layout.is-narrow .theater-host-chat { width: 100%; }
.theater-host-layout.is-mobile-portrait { display: flex; flex-direction: column; }
.theater-host-layout.is-mobile-portrait .theater-host-stage { width: 100% !important; height: auto; aspect-ratio: 16 / 9; flex: 0 0 auto; border-bottom: 1px solid var(--sc-border-mute, rgba(255, 255, 255, .08)); }
.theater-host-layout.is-mobile-portrait.is-chat-hidden .theater-host-stage { height: 100%; flex: 1 1 auto; aspect-ratio: auto; }
.theater-host-layout.is-mobile-portrait .theater-host-chat { width: 100% !important; height: auto; min-height: 0; flex: 1 1 auto; border-left: 0; }
.theater-mobile-stage-divider { position: relative; z-index: 3; flex: 0 0 12px; height: 12px; touch-action: none; user-select: none; cursor: row-resize; background: var(--sc-bg-header, #262626); }
.theater-mobile-stage-divider::after { position: absolute; top: 50%; left: 50%; width: 36px; height: 4px; border-radius: 999px; background: var(--sc-fg-muted, #71717a); transform: translate(-50%, -50%); content: ''; }
.theater-mobile-stage-divider:active::after, .is-mobile-stage-resizing .theater-mobile-stage-divider::after { background: #3b82f6; }
.theater-host-layout.is-mobile-portrait .theater-host-stage :deep(.theater-dialogue-actions) { top: max(.416667cqw, env(safe-area-inset-top)); right: max(.416667cqw, env(safe-area-inset-right)); gap: max(4px, .208333cqw); }
.theater-host-layout.is-theater-pip .theater-host-stage :deep(.theater-dialogue-actions) { top: max(4px, .416667cqw); right: max(4px, .416667cqw); }
.theater-host-layout.is-mobile-portrait .theater-host-stage :deep(.theater-dialogue-actions .n-button), .theater-host-layout.is-theater-pip .theater-host-stage :deep(.theater-dialogue-actions .n-button) { width: clamp(24px, 2.291667cqw, 44px); height: clamp(24px, 2.291667cqw, 44px); min-width: clamp(24px, 2.291667cqw, 44px); padding: 0; }
.theater-host-layout.is-mobile-portrait .theater-host-stage :deep(.theater-dialogue-actions svg), .theater-host-layout.is-theater-pip .theater-host-stage :deep(.theater-dialogue-actions svg) { width: clamp(12px, .9375cqw, 18px); height: clamp(12px, .9375cqw, 18px); }
.theater-host-layout.is-mobile-portrait .theater-host-stage :deep(.theater-floating-host--stage), .theater-host-layout.is-theater-pip .theater-host-stage :deep(.theater-floating-host--stage) { position: fixed; inset: 0; overflow: hidden; }
.theater-host-layout.is-theater-pip .theater-host-stage { position: fixed; top: calc(env(safe-area-inset-top, 0px) + 12px + var(--mobile-theater-pip-translate-y, 0px)); right: calc(12px - var(--mobile-theater-pip-translate-x, 0px)); z-index: 30; width: var(--mobile-theater-pip-width, min(58vw, 320px)) !important; height: auto; aspect-ratio: 16 / 9; flex: none; overflow: hidden; border: 1px solid var(--sc-border-mute, rgba(255, 255, 255, .12)); border-radius: 14px; background: transparent; box-shadow: 0 10px 30px rgba(0, 0, 0, .28); }
.theater-host-layout.is-theater-pip .theater-host-chat { width: 100% !important; height: 100%; flex: 1 1 100%; border-left: 0; }
.theater-host-layout.is-theater-pip .theater-host-stage :deep(.theater-stage-app) { background: transparent; }
.theater-host-layout.is-theater-pip .theater-host-stage :deep(.theater-stage-viewport) { background: transparent; }
/* 画中画时浮窗层铺满视口，停靠区优先放在画中画下方；按 48px 高度限制底部位置，确保头像可点击恢复 */
.theater-host-layout.is-theater-pip .theater-host-stage :deep(.theater-floating-character-dock) { top: min(calc(env(safe-area-inset-top, 0px) + 20px + var(--mobile-theater-pip-translate-y, 0px) + var(--mobile-theater-pip-width, min(58vw, 320px)) * 9 / 16), calc(100dvh - env(safe-area-inset-bottom, 0px) - 48px - 8px)); right: max(8px, calc(12px - var(--mobile-theater-pip-translate-x, 0px))); }
.theater-mobile-pip-move { position: absolute; z-index: 10020; top: 0; left: 50%; width: 52px; height: 24px; touch-action: none; cursor: move; transform: translateX(-50%); }
.theater-mobile-pip-move::after { position: absolute; top: 6px; left: 50%; width: 24px; height: 4px; border-radius: 999px; background: rgba(255, 255, 255, .82); box-shadow: 0 1px 3px rgba(0, 0, 0, .72); transform: translateX(-50%); content: ''; }
.theater-mobile-pip-resize { position: absolute; z-index: 10020; bottom: 0; left: 0; width: 34px; height: 34px; touch-action: none; cursor: nesw-resize; }
.theater-mobile-pip-resize::before { position: absolute; bottom: 4px; left: 4px; width: 22px; height: 22px; border-radius: 7px; background: rgba(0, 0, 0, .32); box-shadow: 0 1px 4px rgba(0, 0, 0, .34); content: ''; }
.theater-mobile-pip-resize::after { position: absolute; bottom: 8px; left: 8px; width: 13px; height: 13px; border-bottom: 2px solid rgba(255, 255, 255, .9); border-left: 2px solid rgba(255, 255, 255, .9); filter: drop-shadow(0 1px 2px rgba(0, 0, 0, .72)); content: ''; }
.theater-host-layout.is-mobile-portrait.is-mobile-stage-hidden .theater-host-stage { height: 0; min-height: 0; flex-basis: 0; opacity: 0; visibility: hidden; pointer-events: none; border: 0; }

@media (max-width: 420px) {
  .theater-host-layout.is-mobile-portrait.is-theater-pip .theater-host-stage { width: var(--mobile-theater-pip-width, 54vw) !important; min-width: var(--mobile-theater-pip-min-width, 140px); }
  .theater-host-layout.is-mobile-portrait.is-theater-pip .theater-host-stage :deep(.theater-floating-character-dock) { top: min(calc(env(safe-area-inset-top, 0px) + 20px + var(--mobile-theater-pip-translate-y, 0px) + max(var(--mobile-theater-pip-width, 54vw), var(--mobile-theater-pip-min-width, 140px)) * 9 / 16), calc(100dvh - env(safe-area-inset-bottom, 0px) - 48px - 8px)); }
}
</style>
