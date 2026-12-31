<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, type ComponentPublicInstance, watch } from 'vue'
import { NIcon, useMessage } from 'naive-ui'
import { calculateVisibleActionCount } from './chatActionRibbonLayout'
import {
  Archive as ArchiveIcon,
  Book as LogLayoutIcon,
  Code as CustomUiIcon,
  Download as DownloadIcon,
  Eye as ObserverLinkIcon,
  DotsVertical as MoreIcon,
  Heartbeat as BridgeStatusIcon,
  Link as LinkIcon,
  LayoutBoardSplit as SplitIcon,
  Presentation as TheaterIcon,
  ScreenShare as ScreenDrawIcon,
  MoodSmile as EmojiIcon,
  Palette,
  Stack,
  Photo as PhotoIcon,
  Star as StarIcon,
  Stars as PresentationIcon,
  LetterT,
  Upload as UploadIcon,
  Users as UsersIcon,
  Volume as SpeechIcon,
  Id as CharacterCardIcon,
  Message2 as CharacterRemarkIcon,
	Dice as Dice3DIcon,
  Bulb as ClueBoxIcon,
  LayoutBoard as ClueBoardIcon,
  Bolt as ShortcutCommandIcon,
  Bookmark as MessageFavoritesIcon,
} from '@vicons/tabler'
import { ChatbubblesOutline, DocumentTextOutline, MailOutline, NotificationsOutline } from '@vicons/ionicons5'
import ObserverFilterModal from '../../components/ObserverFilterModal.vue'
import { useSpeechStore } from '@/features/tts/store'
import TTSWorldActivationDialog from '@/features/tts/TTSWorldActivationDialog.vue'
import { useDisplayStore } from '@/stores/display'
import { useChatStore } from '@/stores/chat'
import { useUtilsStore } from '@/stores/utils'
import { applyActionRibbonLayout, resolveActionRibbonLayout } from '@/features/action-ribbon-layout/actionRibbonLayout'

interface FilterState {
  icFilter: 'all' | 'ic' | 'ooc'
  showArchived: boolean
  roleIds: string[]
  whisperOnly: boolean
  fromTime: number | null
  toTime: number | null
}

interface RoleOption {
  id: string
  label?: string
  name?: string
}

interface Props {
  speechActive?: boolean
  filters: FilterState
  roles: RoleOption[]
  archiveActive?: boolean
  exportActive?: boolean
  identityActive?: boolean
  galleryActive?: boolean
  displayActive?: boolean
  glassBackgroundActive?: boolean
  sceneOverlayActive?: boolean
  sceneOverlayEnabled?: boolean
  shortcutCommandActive?: boolean
  favoriteActive?: boolean
  messageFavoritesEnabled?: boolean
  messageFavoritesActive?: boolean
  channelImagesActive?: boolean
  discussionEnabled?: boolean
  discussionActive?: boolean
  battleSummaryEnabled?: boolean
  battleSummaryActive?: boolean
  canImport?: boolean
  importActive?: boolean
  splitEnabled?: boolean
  splitActive?: boolean
  theaterEnabled?: boolean
  theaterActive?: boolean
  worldPresentationEnabled?: boolean
  textEffectEnabled?: boolean
  textEffectActive?: boolean
  worldPresentationActive?: boolean
  icOocSplitEnabled?: boolean
  icOocSplitActive?: boolean
  stickyNoteEnabled?: boolean
  stickyNoteActive?: boolean
  clueBoxEnabled?: boolean
  clueBoxActive?: boolean
  clueBoxAttention?: boolean
	clueBoardEnabled?: boolean
	clueBoardActive?: boolean
  /** 仅主聊天页传入 true；省略时（嵌入、分屏等）不显示屏幕画板入口。 */
  screenDrawVisible?: boolean
  screenDrawEnabled?: boolean
  screenDrawActive?: boolean
  screenDrawLabel?: string
  screenDrawDisabledReason?: string
	dice3dEnabled?: boolean
	dice3dActive?: boolean
  webhookEnabled?: boolean
  webhookActive?: boolean
  bridgeStatusActive?: boolean
  emailNotificationEnabled?: boolean
  emailNotificationActive?: boolean
  characterCardEnabled?: boolean
  characterCardActive?: boolean
  characterRemarkActive?: boolean
  worldManagementActive?: boolean
  accountUtilityActive?: boolean
  /** 解析世界级入口布局所用的世界；缺省时使用当前聊天世界。 */
  worldId?: string
}

interface Emits {
  (e: 'open-speech'): void
  (e: 'update:filters', filters: FilterState): void
  (e: 'open-archive'): void
  (e: 'open-export'): void
  (e: 'open-import'): void
  (e: 'open-identity-manager'): void
  (e: 'open-gallery'): void
  (e: 'open-display-settings'): void
  (e: 'open-glass-background'): void
  (e: 'open-scene-overlay'): void
  (e: 'open-shortcut-command'): void
  (e: 'open-favorites'): void
  (e: 'open-message-favorites'): void
  (e: 'open-channel-images'): void
  (e: 'open-discussions'): void
  (e: 'open-battle-summary'): void
  (e: 'open-split'): void
  (e: 'open-theater', mode: 'standard' | 'pip'): void
  (e: 'open-world-presentation'): void
  (e: 'open-text-effect'): void
  (e: 'open-ic-ooc-split', side: 'left' | 'right'): void
  (e: 'open-inline-chat-split'): void
  (e: 'toggle-sticky-note'): void
  (e: 'toggle-clue-box'): void
	(e: 'open-clue-board'): void
  (e: 'toggle-screen-draw'): void
	(e: 'open-dice3d'): void
  (e: 'open-webhook'): void
  (e: 'open-bridge-status'): void
  (e: 'open-email-notification'): void
  (e: 'open-log-layout-management'): void
  (e: 'open-observer-link-management'): void
  (e: 'open-custom-ui-management'): void
  (e: 'open-input-stats'): void
  (e: 'open-app-notification-settings'): void
  (e: 'open-character-card'): void
  (e: 'open-character-remark'): void
  (e: 'clear-filters'): void
}

const props = defineProps<Props>()
const emit = defineEmits<Emits>()
const speech = useSpeechStore()
const display = useDisplayStore()
const chat = useChatStore()
const utils = useUtilsStore()
const message = useMessage()

// Ref for measuring container width
const actionsContainerRef = ref<HTMLElement | null>(null)
const actionMeasureRef = ref<HTMLElement | null>(null)
const filterModalVisible = ref(false)
const roleSelectExpanded = ref(false)

// Number of visible buttons (dynamically calculated)
const visibleCount = ref(7)

// Define all action buttons
interface ActionButton {
  key: string
  label: string
  icon: any
  emitEvent: string
  activeKey: keyof Props
  template?: 'default' | 'split-dual' | 'theater-dual'
  disabled?: () => boolean
  disabledReason?: string
}

const SPLIT_DUAL_MORE_LEFT_KEY = 'ic-ooc-split:left'
const SPLIT_DUAL_MORE_RIGHT_KEY = 'ic-ooc-split:right'
const SPLIT_DUAL_MORE_INLINE_KEY = 'ic-ooc-split:inline'
const THEATER_MORE_STANDARD_KEY = 'theater:standard'
const THEATER_MORE_PIP_KEY = 'theater:pip'
const splitChooserExpanded = ref(false)
const dualSplitActionRef = ref<HTMLElement | null>(null)
const theaterChooserExpanded = ref(false)
const theaterActionRef = ref<HTMLElement | null>(null)
const moreExpanded = ref(false)
const moreMenuVisible = ref(false)
const moreModeExpandedKey = ref<string | null>(null)
const useExpandedMore = computed(() => display.settings.actionRibbonExpandMoreEnabled !== false)

const setDualSplitActionRef = (element: Element | ComponentPublicInstance | null) => {
  dualSplitActionRef.value = element instanceof HTMLElement ? element : null
}

const setTheaterActionRef = (element: Element | ComponentPublicInstance | null) => {
  theaterActionRef.value = element instanceof HTMLElement ? element : null
}

const defaultActionButtons = computed<ActionButton[]>(() => {
  const buttons: ActionButton[] = [
    { key: 'display', label: '常规设置', icon: Palette, emitEvent: 'open-display-settings', activeKey: 'displayActive' },
    { key: 'identity', label: '角色管理', icon: UsersIcon, emitEvent: 'open-identity-manager', activeKey: 'identityActive' },
    {
      key: 'character-card',
      label: '人物卡',
      icon: CharacterCardIcon,
      emitEvent: 'open-character-card',
      activeKey: 'characterCardActive',
      disabled: () => props.characterCardEnabled === false,
    },
    { key: 'export', label: '导出记录', icon: DownloadIcon, emitEvent: 'open-export', activeKey: 'exportActive' },
    { key: 'gallery', label: '表情资源', icon: EmojiIcon, emitEvent: 'open-gallery', activeKey: 'galleryActive' },
    { key: 'channel-images', label: '图片浏览', icon: PhotoIcon, emitEvent: 'open-channel-images', activeKey: 'channelImagesActive' },
    ...(props.discussionEnabled ? [{
      key: 'discussions',
      label: '讨论区',
      icon: ChatbubblesOutline,
      emitEvent: 'open-discussions',
      activeKey: 'discussionActive' as const,
    }] : []),
  ]

  // 小剧场入口紧邻且位于分屏之前
  if (props.theaterEnabled !== undefined) {
    buttons.push({
      key: 'theater',
      label: '小剧场',
      icon: TheaterIcon,
      emitEvent: 'open-theater',
      activeKey: 'theaterActive',
      template: 'theater-dual',
      disabled: () => props.theaterEnabled === false,
      disabledReason: '请先进入频道',
    })
  }

  if (props.splitEnabled !== false) {
    buttons.push({ key: 'split', label: '分屏', icon: SplitIcon, emitEvent: 'open-split', activeKey: 'splitActive' })
  }

  if (props.icOocSplitEnabled !== false) {
    buttons.push({
      key: 'ic-ooc-split',
      label: '场内外分屏',
      icon: SplitIcon,
      emitEvent: 'open-ic-ooc-split',
      activeKey: 'icOocSplitActive',
      template: 'split-dual',
    })
  }

  if (props.worldPresentationEnabled) {
    buttons.push({ key: 'world-presentation', label: '演出管理器', icon: PresentationIcon, emitEvent: 'open-world-presentation', activeKey: 'worldPresentationActive' })
  }
  if (props.textEffectEnabled) {
    buttons.push({ key: 'text-effect', label: '特效文字', icon: LetterT, emitEvent: 'open-text-effect', activeKey: 'textEffectActive' })
  }

  buttons.push(
    { key: 'battle-summary', label: '战报总结', icon: DocumentTextOutline, emitEvent: 'open-battle-summary', activeKey: 'battleSummaryActive', disabled: () => props.battleSummaryEnabled === false },
    { key: 'clue-box', label: props.clueBoxAttention ? '线索箱 ·' : '线索箱', icon: ClueBoxIcon, emitEvent: 'toggle-clue-box', activeKey: 'clueBoxActive', disabled: () => props.clueBoxEnabled === false },
    { key: 'clue-board', label: '线索画板', icon: ClueBoardIcon, emitEvent: 'open-clue-board', activeKey: 'clueBoardActive', disabled: () => props.clueBoardEnabled === false || props.clueBoxEnabled === false },
    { key: 'favorites', label: '频道收藏', icon: StarIcon, emitEvent: 'open-favorites', activeKey: 'favoriteActive' },
    {
      key: 'message-favorites',
      label: '消息收藏',
      icon: MessageFavoritesIcon,
      emitEvent: 'open-message-favorites',
      activeKey: 'messageFavoritesActive',
      disabled: () => props.messageFavoritesEnabled === false,
    },
    { key: 'character-remark', label: '角色备注', icon: CharacterRemarkIcon, emitEvent: 'open-character-remark', activeKey: 'characterRemarkActive' },
  )
  if (props.canImport) {
    buttons.push({ key: 'import', label: '导入记录', icon: UploadIcon, emitEvent: 'open-import', activeKey: 'importActive' })
  }
  buttons.push({ key: 'archive', label: '消息归档', icon: ArchiveIcon, emitEvent: 'open-archive', activeKey: 'archiveActive' })
  buttons.push({ key: 'speech', label: '语音朗读', icon: SpeechIcon, emitEvent: 'open-speech', activeKey: 'speechActive' })

  // 便签入口（置于“分屏”之后）
  if (props.stickyNoteEnabled !== false) {
    buttons.push({ key: 'sticky-note', label: '便签', icon: DocumentTextOutline, emitEvent: 'toggle-sticky-note', activeKey: 'stickyNoteActive' })
  }

	if (props.dice3dEnabled !== false) {
		buttons.push({ key: 'dice3d', label: '3D 骰子', icon: Dice3DIcon, emitEvent: 'open-dice3d', activeKey: 'dice3dActive' })
	}

  // Webhook 授权管理入口（通常在分屏模式下启用）
  if (props.webhookEnabled) {
    buttons.push({ key: 'webhook', label: 'Webhook', icon: LinkIcon, emitEvent: 'open-webhook', activeKey: 'webhookActive' })
  }

  if (props.screenDrawVisible) {
    buttons.push({
      key: 'screen-draw',
      label: props.screenDrawLabel || '屏幕画板',
      icon: ScreenDrawIcon,
      emitEvent: 'toggle-screen-draw',
      activeKey: 'screenDrawActive',
      disabled: () => props.screenDrawEnabled === false,
      disabledReason: props.screenDrawDisabledReason || '主持人开始共享后可用',
    })
  }
  buttons.push({ key: 'glass-background', label: '玻璃背景', icon: Palette, emitEvent: 'open-glass-background', activeKey: 'glassBackgroundActive' })
  if (props.sceneOverlayEnabled) {
    buttons.push({ key: 'scene-overlay', label: '场景叠加', icon: Stack, emitEvent: 'open-scene-overlay', activeKey: 'sceneOverlayActive' })
  }
  buttons.push({ key: 'shortcut-command', label: '快捷命令', icon: ShortcutCommandIcon, emitEvent: 'open-shortcut-command', activeKey: 'shortcutCommandActive' })
  buttons.push({ key: 'log-layout-management', label: 'LOG 排版', icon: LogLayoutIcon, emitEvent: 'open-log-layout-management', activeKey: 'worldManagementActive' })
  buttons.push({ key: 'observer-link-management', label: '旁观链接', icon: ObserverLinkIcon, emitEvent: 'open-observer-link-management', activeKey: 'worldManagementActive' })
  buttons.push({ key: 'custom-ui-management', label: '定制界面', icon: CustomUiIcon, emitEvent: 'open-custom-ui-management', activeKey: 'worldManagementActive' })
  buttons.push({ key: 'input-stats', label: '输入统计', icon: DocumentTextOutline, emitEvent: 'open-input-stats', activeKey: 'accountUtilityActive' })
  buttons.push({ key: 'app-notification-settings', label: 'APP 推送', icon: NotificationsOutline, emitEvent: 'open-app-notification-settings', activeKey: 'accountUtilityActive' })

  // 诊断与提醒入口固定收在最后。
  buttons.push({ key: 'bridge-status', label: '桥接状态', icon: BridgeStatusIcon, emitEvent: 'open-bridge-status', activeKey: 'bridgeStatusActive' })
  if (props.emailNotificationEnabled !== false) {
    buttons.push({ key: 'email-notification', label: '未读提醒', icon: MailOutline, emitEvent: 'open-email-notification', activeKey: 'emailNotificationActive' })
  }
  return buttons
})

// 平台/世界入口布局只在这里对业务条件已决定的按钮做隐藏与重排，不会新增按钮；
// 未配置时 applyActionRibbonLayout 原样返回默认数组。
const layoutWorldId = computed(() => {
  if (props.worldId !== undefined) return props.worldId.trim()
  return String((chat.observerMode ? chat.observerWorldId || chat.currentWorldId : chat.currentWorldId) || '').trim()
})
const layoutWorld = computed(() => {
  const id = layoutWorldId.value
  return id ? chat.worldDetailMap[id]?.world || chat.worldMap[id] || null : null
})
// 分屏等宿主显式指定世界时，该世界详情可能尚未缓存。
watch(() => props.worldId?.trim() || '', (id) => {
  if (id && !layoutWorld.value) {
    void chat.worldDetail(id).catch(() => undefined)
  }
}, { immediate: true })
const actionRibbonLayout = computed(() => resolveActionRibbonLayout(
  utils.config?.actionRibbonLayout,
  layoutWorld.value?.actionRibbonLayout,
))
const allActionButtons = computed<ActionButton[]>(() => applyActionRibbonLayout(defaultActionButtons.value, actionRibbonLayout.value))

// Visible buttons (shown directly)
const visibleButtons = computed(() => {
  return allActionButtons.value.slice(0, visibleCount.value)
})

// Overflow buttons (shown in dropdown)
const overflowButtons = computed(() => {
  return allActionButtons.value.slice(visibleCount.value)
})

const renderedButtons = computed(() => (
  useExpandedMore.value && moreExpanded.value
    ? allActionButtons.value
    : visibleButtons.value
))

// Check if any overflow action is active
const hasActiveOverflowAction = computed(() => {
  return overflowButtons.value.some(
    btn => btn.key !== 'sticky-note' && props[btn.activeKey],
  )
})

const hasOverflowButtons = computed(() => {
  return overflowButtons.value.length > 0
})

const emitAction = (button: ActionButton) => {
  if (button.disabled?.() === true) return
  if (button.key === 'speech' && !speech.quota?.enabled) {
    message.warning('功能未开启，请平台管理员前往“平台设置 → AI语音配置”开启语音朗读。')
    return
  }
  emit(button.emitEvent as any)
}

const handleMoreMenuSelect = (key: string) => {
  moreMenuVisible.value = false
  moreModeExpandedKey.value = null
  if (key === THEATER_MORE_STANDARD_KEY) {
    emit('open-theater', 'standard')
    return
  }
  if (key === THEATER_MORE_PIP_KEY) {
    emit('open-theater', 'pip')
    return
  }
  if (key === SPLIT_DUAL_MORE_LEFT_KEY) {
    emit('open-ic-ooc-split', 'left')
    return
  }
  if (key === SPLIT_DUAL_MORE_RIGHT_KEY) {
    emit('open-ic-ooc-split', 'right')
    return
  }
  if (key === SPLIT_DUAL_MORE_INLINE_KEY) {
    emit('open-inline-chat-split')
    return
  }
  const button = allActionButtons.value.find(btn => btn.key === key)
  if (!button) return
  emitAction(button)
}

const handleMoreModeTriggerClick = (button: ActionButton) => {
  if (button.disabled?.() === true) return
  if (window.matchMedia('(hover: hover) and (pointer: fine)').matches) return
  moreModeExpandedKey.value = moreModeExpandedKey.value === button.key ? null : button.key
}

const handleButtonClick = (button: ActionButton) => {
  emitAction(button)
}

const handleSplitChooserPointerEnter = (button: ActionButton) => {
  if (isMobile() || button.disabled?.() === true) return
  theaterChooserExpanded.value = false
  splitChooserExpanded.value = true
}

const handleSplitChooserPointerLeave = () => {
  if (isMobile()) return
  splitChooserExpanded.value = false
}

const handleSplitChooserFocusIn = (button: ActionButton) => {
  if (button.disabled?.() === true || isMobile()) return
  theaterChooserExpanded.value = false
  splitChooserExpanded.value = true
}

const handleSplitChooserTriggerClick = (button: ActionButton) => {
  if (button.disabled?.() === true) return
  theaterChooserExpanded.value = false
  splitChooserExpanded.value = !splitChooserExpanded.value
}

const handleSplitChooserFocusOut = (event: FocusEvent) => {
  const nextTarget = event.relatedTarget as Node | null
  if (nextTarget && dualSplitActionRef.value?.contains(nextTarget)) {
    return
  }
  splitChooserExpanded.value = false
}

const handleSplitChooserSelect = (side: 'left' | 'right' | 'inline') => {
  splitChooserExpanded.value = false
  if (side === 'inline') {
    emit('open-inline-chat-split')
    return
  }
  emit('open-ic-ooc-split', side)
}

const handleTheaterChooserPointerEnter = (button: ActionButton) => {
  if (isMobile() || button.disabled?.() === true) return
  splitChooserExpanded.value = false
  theaterChooserExpanded.value = true
}

const handleTheaterChooserPointerLeave = () => {
  if (isMobile()) return
  theaterChooserExpanded.value = false
}

const handleTheaterChooserFocusIn = (button: ActionButton) => {
  if (button.disabled?.() === true || isMobile()) return
  splitChooserExpanded.value = false
  theaterChooserExpanded.value = true
}

const handleTheaterChooserTriggerClick = (button: ActionButton) => {
  if (button.disabled?.() === true) return
  splitChooserExpanded.value = false
  theaterChooserExpanded.value = !theaterChooserExpanded.value
}

const handleTheaterChooserFocusOut = (event: FocusEvent) => {
  const nextTarget = event.relatedTarget as Node | null
  if (nextTarget && theaterActionRef.value?.contains(nextTarget)) {
    return
  }
  theaterChooserExpanded.value = false
}

const handleTheaterChooserSelect = (mode: 'standard' | 'pip') => {
  theaterChooserExpanded.value = false
  emit('open-theater', mode)
}

const BUTTON_GAP = 8 // gap between buttons (0.5rem)
const MOBILE_BREAKPOINT = 768 // mobile breakpoint in px
const FALLBACK_MORE_BUTTON_WIDTH = 78

// Check if current viewport is mobile
const isMobile = () => window.innerWidth <= MOBILE_BREAKPOINT

const getMeasurementElement = (key: string) => {
  return actionMeasureRef.value?.querySelector<HTMLElement>(`[data-action-key="${key}"]`) ?? null
}

const measureActionButtonWidths = () => {
  return allActionButtons.value.map(button => Math.ceil(getMeasurementElement(button.key)?.offsetWidth ?? 0))
}

const measureMoreButtonWidth = () => {
  return Math.ceil(getMeasurementElement('__more')?.offsetWidth ?? FALLBACK_MORE_BUTTON_WIDTH)
}

// Calculate how many buttons can fit
const calculateVisibleCount = () => {
  if (!actionsContainerRef.value) return

  const containerWidth = actionsContainerRef.value.offsetWidth
  const buttonWidths = measureActionButtonWidths()
  const moreButtonWidth = measureMoreButtonWidth()

  if (buttonWidths.length !== allActionButtons.value.length || buttonWidths.some(width => width <= 0) || moreButtonWidth <= 0) {
    return
  }

  visibleCount.value = calculateVisibleActionCount({
    isMobile: isMobile(),
    containerWidth,
    moreButtonWidth,
    buttonGap: BUTTON_GAP,
    buttonWidths,
  })
}

// ResizeObserver for container
let resizeObserver: ResizeObserver | null = null
let layoutFrameId: number | null = null

const scheduleVisibleCountCalculation = () => {
  if (layoutFrameId !== null) {
    cancelAnimationFrame(layoutFrameId)
  }
  layoutFrameId = requestAnimationFrame(() => {
    layoutFrameId = null
    calculateVisibleCount()
  })
}

const handleViewportResize = () => {
  scheduleVisibleCountCalculation()
}

const handleDocumentPointerDown = (event: PointerEvent) => {
  const target = event.target as Node | null
  if (splitChooserExpanded.value && !(target && dualSplitActionRef.value?.contains(target))) {
    splitChooserExpanded.value = false
  }
  if (theaterChooserExpanded.value && !(target && theaterActionRef.value?.contains(target))) {
    theaterChooserExpanded.value = false
  }
}

onMounted(() => {
  nextTick(() => {
    scheduleVisibleCountCalculation()

    if (actionsContainerRef.value) {
      resizeObserver = new ResizeObserver(() => {
        scheduleVisibleCountCalculation()
      })
      resizeObserver.observe(actionsContainerRef.value)
    }
    if (actionMeasureRef.value) {
      resizeObserver ??= new ResizeObserver(() => {
        scheduleVisibleCountCalculation()
      })
      resizeObserver.observe(actionMeasureRef.value)
    }
  })

  window.addEventListener('resize', handleViewportResize)
  window.visualViewport?.addEventListener('resize', handleViewportResize)
  document.addEventListener('pointerdown', handleDocumentPointerDown)
})

onBeforeUnmount(() => {
  if (resizeObserver) {
    resizeObserver.disconnect()
    resizeObserver = null
  }
  if (layoutFrameId !== null) {
    cancelAnimationFrame(layoutFrameId)
    layoutFrameId = null
  }
  window.removeEventListener('resize', handleViewportResize)
  window.visualViewport?.removeEventListener('resize', handleViewportResize)
  document.removeEventListener('pointerdown', handleDocumentPointerDown)
})

watch(
  () => allActionButtons.value.map(button => button.key).join('|'),
  () => {
    nextTick(scheduleVisibleCountCalculation)
  }
)

watch(() => props.filters.roleIds.length, () => {
  nextTick(scheduleVisibleCountCalculation)
})

watch(roleSelectExpanded, () => {
  nextTick(scheduleVisibleCountCalculation)
})

watch(moreMenuVisible, (visible) => {
  if (!visible) {
    moreModeExpandedKey.value = null
  }
})

watch(useExpandedMore, (expandedMode) => {
  moreExpanded.value = false
  if (expandedMode) {
    moreMenuVisible.value = false
  }
})

watch(hasOverflowButtons, (hasOverflow) => {
  if (!hasOverflow) {
    moreExpanded.value = false
    moreMenuVisible.value = false
  }
})

const roleSelectOptions = computed(() => {
  return props.roles.map(role => ({
    label: role.label || role.name || '未命名角色',
    value: role.id,
  }))
})

const selectedRoleCount = computed(() => props.filters.roleIds.length)
const isRoleSelectCompact = computed(() => selectedRoleCount.value === 0 && !roleSelectExpanded.value)
const selectedRoleSummary = computed(() => (
  selectedRoleCount.value > 0
    ? `已选 ${selectedRoleCount.value} 人`
    : '角色'
))
const renderRoleTagSummary = () => selectedRoleSummary.value

const activeFiltersCount = computed(() => {
  let count = 0
  if (props.filters.icFilter !== 'all') count++
  if (props.filters.showArchived) count++
  if (props.filters.roleIds.length > 0) count++
  if (props.filters.whisperOnly) count++
  if (props.filters.fromTime !== null || props.filters.toTime !== null) count++
  return count
})

const updateFilter = (key: keyof FilterState, value: any) => {
  emit('update:filters', {
    ...props.filters,
    [key]: value,
  })
}

const clearAllFilters = () => {
  emit('clear-filters')
}

const icFilterLabel = computed(() => {
  switch (props.filters.icFilter) {
    case 'ic': return '只看场内'
    case 'ooc': return '只看场外'
    default: return '全部消息'
  }
})

const cycleIcFilter = () => {
  const order: Array<'all' | 'ic' | 'ooc'> = ['all', 'ic', 'ooc']
  const idx = order.indexOf(props.filters.icFilter)
  const next = order[(idx + 1) % order.length]
  updateFilter('icFilter', next)
}
</script>

<template>
  <div class="action-ribbon">
    <TTSWorldActivationDialog v-if="!speech.quota?.enabled && speech.quota?.worldAccess?.canActivate" />
    <!-- 筛选区域 -->
    <div class="ribbon-section ribbon-section--filters">
      <div class="filter-group">
        <n-button
          size="small"
          :type="filters.icFilter !== 'all' ? 'primary' : 'default'"
          :tertiary="filters.icFilter === 'all'"
          @click="cycleIcFilter"
        >
          {{ icFilterLabel }}
        </n-button>
      </div>

      <div class="filter-group">
        <n-button
          size="small"
          @click="filterModalVisible = true"
        >
          更多筛选
        </n-button>
      </div>

      <div class="filter-group">
        <n-select
          :value="filters.roleIds"
          @update:value="updateFilter('roleIds', $event)"
          @update:show="roleSelectExpanded = $event"
          :options="roleSelectOptions"
          :class="['ribbon-role-select', { 'ribbon-role-select--compact': isRoleSelectCompact }]"
          multiple
          placeholder="角色"
          size="small"
          clearable
          :max-tag-count="0"
          :max-tag-placeholder="renderRoleTagSummary"
        />
      </div>
    </div>

    <!-- 功能入口区域 -->
    <div
      class="ribbon-section ribbon-section--actions"
      :class="{
        'is-action-chooser-expanded': splitChooserExpanded || theaterChooserExpanded,
        'is-more-expanded': useExpandedMore && moreExpanded,
      }"
      ref="actionsContainerRef"
    >
      <div class="ribbon-actions-viewport">
        <div class="ribbon-actions-grid">
          <template v-for="button in renderedButtons" :key="button.key">
            <div
              v-if="button.template === 'theater-dual'"
              :ref="setTheaterActionRef"
              class="ribbon-dual-split ribbon-theater-chooser"
              :class="{ 'is-expanded': theaterChooserExpanded, 'is-active': props[button.activeKey], 'is-disabled': button.disabled?.() === true }"
              @mouseenter="handleTheaterChooserPointerEnter(button)"
              @mouseleave="handleTheaterChooserPointerLeave"
              @focusin="handleTheaterChooserFocusIn(button)"
              @focusout="handleTheaterChooserFocusOut"
            >
              <button
                type="button"
                class="ribbon-dual-split__trigger"
                :disabled="button.disabled?.() === true"
                :aria-expanded="theaterChooserExpanded ? 'true' : 'false'"
                @click="handleTheaterChooserTriggerClick(button)"
              >
                <span class="ribbon-dual-split__trigger-icon">
                  <n-icon :component="button.icon" />
                </span>
                <span class="ribbon-dual-split__trigger-label">{{ button.label }}</span>
              </button>
              <div class="ribbon-dual-split__overlay ribbon-theater-chooser__overlay" :class="{ 'is-expanded': theaterChooserExpanded }">
                <button
                  type="button"
                  class="ribbon-dual-split__choice ribbon-theater-chooser__choice"
                  @click.stop="handleTheaterChooserSelect('standard')"
                >
                  标准模式
                </button>
                <button
                  type="button"
                  class="ribbon-dual-split__choice ribbon-theater-chooser__choice"
                  @click.stop="handleTheaterChooserSelect('pip')"
                >
                  画中画模式
                </button>
              </div>
            </div>
            <div
              v-else-if="button.template === 'split-dual'"
              :ref="setDualSplitActionRef"
              class="ribbon-dual-split"
              :class="{ 'is-expanded': splitChooserExpanded, 'is-active': props[button.activeKey], 'is-disabled': button.disabled?.() === true }"
              @mouseenter="handleSplitChooserPointerEnter(button)"
              @mouseleave="handleSplitChooserPointerLeave"
              @focusin="handleSplitChooserFocusIn(button)"
              @focusout="handleSplitChooserFocusOut"
            >
              <button
                type="button"
                class="ribbon-dual-split__trigger"
                :disabled="button.disabled?.() === true"
                :aria-expanded="splitChooserExpanded ? 'true' : 'false'"
                @click="handleSplitChooserTriggerClick(button)"
              >
                <span class="ribbon-dual-split__trigger-icon">
                  <n-icon :component="button.icon" />
                </span>
                <span class="ribbon-dual-split__trigger-label">{{ button.label }}</span>
              </button>
              <div class="ribbon-dual-split__overlay" :class="{ 'is-expanded': splitChooserExpanded }">
                <button
                  type="button"
                  class="ribbon-dual-split__choice ribbon-dual-split__choice--left"
                  @click.stop="handleSplitChooserSelect('left')"
                >
                  左场内
                </button>
                <button
                  type="button"
                  class="ribbon-dual-split__choice ribbon-dual-split__choice--right"
                  @click.stop="handleSplitChooserSelect('right')"
                >
                  右场内
                </button>
                <button
                  type="button"
                  class="ribbon-dual-split__choice ribbon-dual-split__choice--inline"
                  @click.stop="handleSplitChooserSelect('inline')"
                >
                  页内分屏
                </button>
              </div>
            </div>
            <n-button
              v-else
              type="tertiary"
              class="ribbon-action-button"
              :class="{ 'is-active': props[button.activeKey] }"
              :disabled="button.disabled?.() === true"
              :title="button.disabled?.() === true ? button.disabledReason : undefined"
              @click="handleButtonClick(button)"
            >
              <template #icon>
                <n-icon :component="button.icon" />
              </template>
              {{ button.label }}
            </n-button>
          </template>
        </div>
      </div>

      <div v-if="hasOverflowButtons" class="ribbon-actions-anchor">
        <n-button
          v-if="useExpandedMore"
          type="tertiary"
          class="ribbon-action-button ribbon-more-button"
          :class="{ 'is-active': moreExpanded || hasActiveOverflowAction }"
          :aria-expanded="moreExpanded"
          @click="moreExpanded = !moreExpanded"
        >
          <template #icon>
            <n-icon :component="MoreIcon" />
          </template>
          {{ moreExpanded ? '收起' : '更多' }}
        </n-button>
        <n-popover
          v-else
          v-model:show="moreMenuVisible"
          placement="bottom-end"
          trigger="click"
          :show-arrow="false"
          raw
        >
          <template #trigger>
            <n-button
              type="tertiary"
              class="ribbon-action-button ribbon-more-button"
              :class="{ 'is-active': hasActiveOverflowAction }"
            >
              <template #icon>
                <n-icon :component="MoreIcon" />
              </template>
              更多
            </n-button>
          </template>

          <div class="ribbon-more-panel" @click.stop>
            <div class="ribbon-more-panel__grid">
              <template v-for="button in overflowButtons" :key="`more-${button.key}`">
                <div
                  v-if="button.template === 'theater-dual'"
                  class="ribbon-more-mode-card"
                  :class="{
                    'is-active': props[button.activeKey],
                    'is-disabled': button.disabled?.() === true,
                    'is-expanded': moreModeExpandedKey === button.key,
                  }"
                  :title="button.disabled?.() === true ? button.disabledReason : undefined"
                >
                  <button
                    type="button"
                    class="ribbon-more-mode-card__title"
                    :disabled="button.disabled?.() === true"
                    :aria-expanded="moreModeExpandedKey === button.key ? 'true' : 'false'"
                    @click="handleMoreModeTriggerClick(button)"
                  >
                    <n-icon :component="button.icon" />
                    <span>{{ button.label }}</span>
                    <span class="ribbon-more-mode-card__hint" aria-hidden="true">›</span>
                  </button>
                  <div class="ribbon-more-mode-card__choices ribbon-more-mode-card__choices--two">
                    <button type="button" class="ribbon-more-mode-card__choice" :disabled="button.disabled?.() === true" @click="handleMoreMenuSelect(THEATER_MORE_STANDARD_KEY)">标准模式</button>
                    <button type="button" class="ribbon-more-mode-card__choice" :disabled="button.disabled?.() === true" @click="handleMoreMenuSelect(THEATER_MORE_PIP_KEY)">画中画</button>
                  </div>
                </div>

                <div
                  v-else-if="button.template === 'split-dual'"
                  class="ribbon-more-mode-card"
                  :class="{ 'is-active': props[button.activeKey], 'is-expanded': moreModeExpandedKey === button.key }"
                >
                  <button
                    type="button"
                    class="ribbon-more-mode-card__title"
                    :aria-expanded="moreModeExpandedKey === button.key ? 'true' : 'false'"
                    @click="handleMoreModeTriggerClick(button)"
                  >
                    <n-icon :component="button.icon" />
                    <span>{{ button.label }}</span>
                    <span class="ribbon-more-mode-card__hint" aria-hidden="true">›</span>
                  </button>
                  <div class="ribbon-more-mode-card__choices ribbon-more-mode-card__choices--three">
                    <button type="button" class="ribbon-more-mode-card__choice" @click="handleMoreMenuSelect(SPLIT_DUAL_MORE_LEFT_KEY)">左场内</button>
                    <button type="button" class="ribbon-more-mode-card__choice" @click="handleMoreMenuSelect(SPLIT_DUAL_MORE_RIGHT_KEY)">右场内</button>
                    <button type="button" class="ribbon-more-mode-card__choice" @click="handleMoreMenuSelect(SPLIT_DUAL_MORE_INLINE_KEY)">页内分屏</button>
                  </div>
                </div>

                <button
                  v-else
                  type="button"
                  class="ribbon-more-item"
                  :class="{ 'is-active': button.key !== 'sticky-note' && props[button.activeKey] }"
                  :disabled="button.disabled?.() === true"
                  :title="button.disabled?.() === true ? button.disabledReason : undefined"
                  @click="handleMoreMenuSelect(button.key)"
                >
                  <n-icon :component="button.icon" />
                  <span>{{ button.label }}</span>
                </button>
              </template>
            </div>
          </div>
        </n-popover>
      </div>

      <div ref="actionMeasureRef" class="ribbon-action-measurements" aria-hidden="true">
        <div
          v-for="button in allActionButtons"
          :key="`measure-${button.key}`"
          class="ribbon-action-measurement-item"
          :data-action-key="button.key"
        >
          <template v-if="button.template === 'split-dual' || button.template === 'theater-dual'">
            <div class="ribbon-dual-split ribbon-dual-split--measurement">
              <button type="button" class="ribbon-dual-split__trigger">
                <span class="ribbon-dual-split__trigger-icon">
                  <n-icon :component="button.icon" />
                </span>
                <span class="ribbon-dual-split__trigger-label">{{ button.label }}</span>
              </button>
            </div>
          </template>
          <n-button v-else type="tertiary" class="ribbon-action-button">
            <template #icon>
              <n-icon :component="button.icon" />
            </template>
            {{ button.label }}
          </n-button>
        </div>
        <div class="ribbon-action-measurement-item" data-action-key="__more">
          <n-button type="tertiary" class="ribbon-action-button ribbon-more-button">
            <template #icon>
              <n-icon :component="MoreIcon" />
            </template>
            更多
          </n-button>
        </div>
      </div>
    </div>

    <ObserverFilterModal
      v-model:show="filterModalVisible"
      :filters="filters"
      :roles="roleSelectOptions"
      @apply="emit('update:filters', $event)"
    />

    <!-- 筛选摘要 -->
    <div class="ribbon-section ribbon-section--summary">
      <div v-if="activeFiltersCount > 0" class="filter-summary">
        <n-tag size="small" type="info">
          {{ activeFiltersCount }}个筛选
        </n-tag>
        <n-button text size="tiny" @click="clearAllFilters">
          清除
        </n-button>
      </div>
      <div v-else class="filter-summary">
        <span class="text-gray-400 text-sm">无筛选</span>
      </div>
    </div>
  </div>
</template>

<style lang="scss" scoped>
.action-ribbon {
  display: flex;
  align-items: center;
  justify-content: flex-start;
  gap: 1rem;
  padding: 0.9rem 1.1rem;
  background: var(--sc-bg-elevated);
  border: 1px solid var(--sc-border-strong);
  border-radius: 0.75rem;
  color: var(--sc-text-primary);
  box-shadow: 0 12px 24px rgba(15, 23, 42, 0.06);
  transition: background-color 0.25s ease, border-color 0.25s ease, box-shadow 0.25s ease;
}

:root[data-display-palette='night'] .action-ribbon {
  box-shadow: 0 14px 32px rgba(0, 0, 0, 0.55);
}

.ribbon-section {
  display: flex;
  align-items: center;
  gap: 0.75rem;
}

.ribbon-section--filters {
  flex: 0 0 auto;
}

.ribbon-role-select {
  width: 7.25rem;
  min-width: 7.25rem;
  max-width: 7.25rem;
}

.ribbon-role-select--compact {
  width: 4.5rem;
  min-width: 4.5rem;
  max-width: 4.5rem;
}

.ribbon-role-select :deep(.n-base-selection),
.ribbon-role-select :deep(.n-base-selection-label),
.ribbon-role-select :deep(.n-base-selection-tags) {
  min-width: 0;
}

.ribbon-role-select :deep(.n-base-selection-tags) {
  flex-wrap: nowrap;
  overflow: hidden;
}

.ribbon-role-select :deep(.n-tag) {
  max-width: 100%;
}

.ribbon-role-select :deep(.n-tag__content) {
  display: block;
  max-width: 8rem;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.filter-group {
  display: flex;
  align-items: center;
  min-width: 0;
}

.filter-group:last-child {
  flex: 0 0 auto;
}

.ribbon-section--actions {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  justify-content: flex-start;
  position: relative;
  gap: 0.5rem;
  flex-wrap: nowrap;
}

.ribbon-section--actions.is-action-chooser-expanded {
  overflow: visible;
}

.ribbon-section--actions.is-more-expanded {
  align-items: flex-start;
  overflow: visible;
}

.ribbon-section--summary {
  flex-shrink: 0;
  min-width: 0;
  margin-left: auto;
  justify-content: flex-end;
}

.filter-summary {
  display: flex;
  align-items: center;
  gap: 0.375rem;
  color: var(--sc-text-secondary);
  white-space: nowrap;
}

.ribbon-action-button {
  cursor: var(--sc-cursor-pointer, pointer) !important;
  transition: background-color 0.2s ease, color 0.2s ease;
  border-radius: 999px;
  padding: 0 0.85rem;
  --n-text-color: var(--sc-text-primary);
  --n-text-color-hover: var(--sc-action-ribbon-hover-text, var(--sc-text-primary));
  color: var(--sc-text-primary);
  border: 1px solid transparent;
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
  background-color: transparent;
  flex-shrink: 0;
}

.ribbon-action-button :deep(*) {
  cursor: inherit !important;
}

.ribbon-action-button.n-button--disabled {
  cursor: var(--sc-cursor-not-allowed, not-allowed) !important;
}

.ribbon-dual-split {
  position: relative;
  flex-shrink: 0;
  min-width: 0;
}

.ribbon-dual-split__trigger {
  width: 100%;
  min-height: 2.1rem;
  border-radius: 999px;
  border: 1px solid transparent;
  border-color: var(--sc-border-strong);
  padding: 0.45rem 0.9rem;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 0.35rem;
  color: var(--sc-text-primary);
  background: transparent;
  transition: opacity 0.2s ease, background-color 0.2s ease, color 0.2s ease, border-color 0.2s ease;
}

.ribbon-dual-split__trigger:hover {
  background-color: var(--sc-chip-bg);
}

.ribbon-dual-split__trigger-icon,
.ribbon-dual-split__trigger-label {
  display: inline-flex;
  align-items: center;
}

.ribbon-dual-split__trigger-label {
  white-space: nowrap;
}

.ribbon-dual-split__overlay {
  position: absolute;
  top: 0;
  right: auto;
  bottom: 0;
  left: 50%;
  width: max(100%, 15rem);
  display: flex;
  opacity: 0;
  pointer-events: none;
  transform: translateX(-50%) scale(0.985);
  transition: opacity 0.18s ease, transform 0.18s ease;
  border-radius: 999px;
  overflow: hidden;
  border: 1px solid var(--sc-border-strong);
  background: var(--sc-bg-elevated);
  box-shadow: 0 10px 22px rgba(15, 23, 42, 0.14);
  z-index: 2;
}

.ribbon-dual-split__overlay.is-expanded {
  opacity: 1;
  pointer-events: auto;
  transform: translateX(-50%) scale(1);
}

.ribbon-theater-chooser__overlay {
  width: max(100%, 11rem);
}

.ribbon-theater-chooser__choice {
  flex-basis: 50%;
}

.ribbon-dual-split.is-expanded .ribbon-dual-split__trigger {
  opacity: 0;
}

.ribbon-dual-split__choice {
  flex: 1 1 33.333%;
  min-width: 0;
  border: none;
  background: transparent;
  color: var(--sc-text-primary);
  font-size: 0.78rem;
  font-weight: 600;
  letter-spacing: 0.01em;
  padding: 0 0.2rem;
  white-space: nowrap;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  transition: background-color 0.18s ease, color 0.18s ease;
}

.ribbon-dual-split__choice + .ribbon-dual-split__choice {
  border-left: 1px solid var(--sc-border-strong);
}

.ribbon-dual-split__choice--left {
  background: color-mix(in srgb, #10b981 12%, var(--sc-bg-elevated));
}

.ribbon-dual-split__choice--right {
  background: color-mix(in srgb, #f59e0b 12%, var(--sc-bg-elevated));
}

.ribbon-dual-split__choice--inline {
  background: color-mix(in srgb, #3b82f6 12%, var(--sc-bg-elevated));
}

.ribbon-dual-split__choice:hover {
  background: color-mix(in srgb, var(--sc-chip-bg) 74%, white 0%);
}

.ribbon-action-button:hover {
  background-color: var(--sc-chip-bg);
  color: var(--sc-action-ribbon-hover-text, var(--sc-text-primary));
}

.ribbon-action-button:hover :deep(.n-icon) {
  color: var(--sc-action-ribbon-hover-text, var(--sc-text-primary));
}

.ribbon-action-button:hover :deep(.n-button__content) {
  color: var(--sc-action-ribbon-hover-text, var(--sc-text-primary)) !important;
}

.ribbon-actions-grid {
  display: flex;
  flex-wrap: nowrap;
  gap: 0.5rem;
  min-width: 0;
}

.ribbon-actions-viewport {
  flex: 0 1 auto;
  min-width: 0;
  overflow: hidden;
}

.ribbon-section--actions.is-more-expanded .ribbon-actions-viewport {
  flex: 1 1 auto;
  overflow: visible;
}

.ribbon-section--actions.is-more-expanded .ribbon-actions-grid {
  flex-wrap: wrap;
}

.ribbon-section--actions.is-action-chooser-expanded .ribbon-actions-viewport {
  overflow: visible;
}

.ribbon-actions-anchor {
  flex: 0 0 auto;
  display: flex;
  align-items: center;
}

.ribbon-action-measurements {
  position: absolute;
  left: 0;
  top: 0;
  height: 0;
  overflow: hidden;
  visibility: hidden;
  pointer-events: none;
  white-space: nowrap;
}

.ribbon-action-measurement-item {
  display: inline-flex;
  margin-right: 0.5rem;
}

.ribbon-more-panel {
  width: min(430px, calc(100vw - 24px));
  max-height: min(520px, calc(100vh - 112px));
  overflow-y: auto;
  overscroll-behavior: contain;
  padding: 10px;
  border: 1px solid var(--sc-border-strong);
  border-radius: 12px;
  background: var(--sc-bg-elevated);
  color: var(--sc-text-primary);
}

.ribbon-more-panel__grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 6px;
}

.ribbon-more-item {
  min-width: 0;
  min-height: 40px;
  padding: 0 10px;
  border: 1px solid var(--sc-border-strong);
  border-radius: 8px;
  background: transparent;
  color: var(--sc-text-primary);
  display: flex;
  align-items: center;
  gap: 9px;
  text-align: left;
  font: inherit;
  cursor: pointer;
  transition: background-color 0.16s ease, border-color 0.16s ease, color 0.16s ease;
}

.ribbon-more-item:hover:not(:disabled),
.ribbon-more-item:focus-visible {
  background: var(--sc-chip-bg);
  border-color: var(--sc-border-strong);
}

.ribbon-more-item.is-active {
  background: color-mix(in srgb, var(--primary-color, var(--sc-accent, var(--sc-primary-color, #3388de))) 12%, var(--sc-bg-elevated));
  border-color: color-mix(in srgb, var(--primary-color, var(--sc-accent, var(--sc-primary-color, #3388de))) 32%, var(--sc-border-strong));
  color: var(--primary-color, var(--sc-accent, var(--sc-primary-color, #3388de)));
}

.ribbon-more-item:disabled {
  opacity: 0.42;
  cursor: not-allowed;
}

.ribbon-more-item .n-icon {
  flex: 0 0 auto;
  font-size: 18px;
}

.ribbon-more-item span {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.ribbon-more-mode-card {
  position: relative;
  min-width: 0;
  min-height: 40px;
  border: 1px solid var(--sc-border-strong);
  border-radius: 8px;
  background: transparent;
  overflow: hidden;
  transition: background-color 0.16s ease, border-color 0.16s ease;
}

.ribbon-more-mode-card.is-active {
  border-color: color-mix(in srgb, var(--primary-color, var(--sc-accent, var(--sc-primary-color, #3388de))) 34%, var(--sc-border-strong));
  background: color-mix(in srgb, var(--primary-color, var(--sc-accent, var(--sc-primary-color, #3388de))) 10%, var(--sc-bg-elevated));
}

.ribbon-more-mode-card.is-disabled {
  opacity: 0.5;
}

.ribbon-more-mode-card__title {
  width: 100%;
  min-height: 40px;
  padding: 0 10px;
  border: 0;
  background: transparent;
  color: inherit;
  font: inherit;
  display: flex;
  align-items: center;
  gap: 8px;
  text-align: left;
  font-weight: 500;
  white-space: nowrap;
  cursor: pointer;
}

.ribbon-more-mode-card__title .n-icon {
  flex: 0 0 auto;
  font-size: 18px;
}

.ribbon-more-mode-card__title span:not(.ribbon-more-mode-card__hint) {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
}

.ribbon-more-mode-card__hint {
  margin-left: auto;
  color: var(--sc-text-secondary);
  font-size: 18px;
  line-height: 1;
  transition: transform 0.16s ease;
}

.ribbon-more-mode-card__choices {
  position: absolute;
  inset: 3px;
  display: grid;
  gap: 4px;
  opacity: 0;
  pointer-events: none;
  transform: scale(0.985);
  transition: opacity 0.14s ease, transform 0.14s ease;
}

.ribbon-more-mode-card__choices--two {
  grid-template-columns: repeat(2, minmax(0, 1fr));
}

.ribbon-more-mode-card__choices--three {
  grid-template-columns: repeat(3, minmax(0, 1fr));
}

.ribbon-more-mode-card__choice {
  min-width: 0;
  min-height: 30px;
  border: 1px solid var(--sc-border-strong);
  border-radius: 7px;
  padding: 4px 7px;
  background: var(--sc-bg-elevated);
  color: var(--sc-text-primary);
  font: inherit;
  font-size: 12px;
  cursor: pointer;
  white-space: nowrap;
  transition: background-color 0.16s ease, border-color 0.16s ease;
}

.ribbon-more-mode-card.is-expanded .ribbon-more-mode-card__choices {
  opacity: 1;
  pointer-events: auto;
  transform: scale(1);
}

.ribbon-more-mode-card.is-expanded .ribbon-more-mode-card__hint {
  transform: rotate(90deg);
}

@media (hover: hover) and (pointer: fine) {
  .ribbon-more-mode-card:hover,
  .ribbon-more-mode-card:focus-within {
    border-color: var(--sc-border-strong);
    background: var(--sc-chip-bg);
  }

  .ribbon-more-mode-card:hover .ribbon-more-mode-card__choices,
  .ribbon-more-mode-card:focus-within .ribbon-more-mode-card__choices {
    opacity: 1;
    pointer-events: auto;
    transform: scale(1);
  }

  .ribbon-more-mode-card:hover .ribbon-more-mode-card__title,
  .ribbon-more-mode-card:focus-within .ribbon-more-mode-card__title {
    opacity: 0;
    visibility: hidden;
    pointer-events: none;
  }
}

.ribbon-more-mode-card__choice:hover:not(:disabled),
.ribbon-more-mode-card__choice:focus-visible {
  background: var(--sc-chip-bg);
  border-color: color-mix(in srgb, var(--sc-text-secondary) 55%, var(--sc-border-strong));
}

.ribbon-more-mode-card__choice:disabled {
  cursor: not-allowed;
}

:root[data-display-palette='night'] .ribbon-more-item.is-active {
  background: color-mix(in srgb, var(--primary-color, var(--sc-accent, var(--sc-primary-color, #60a5fa))) 18%, var(--sc-bg-elevated));
  border-color: color-mix(in srgb, var(--primary-color, var(--sc-accent, var(--sc-primary-color, #60a5fa))) 38%, var(--sc-border-strong));
  color: color-mix(in srgb, var(--primary-color, var(--sc-accent, var(--sc-primary-color, #60a5fa))) 76%, white 24%);
}

:root[data-display-palette='night'] .ribbon-action-button:hover {
  background-color: rgba(244, 244, 245, 0.08);
}

:root[data-display-palette='night'] .ribbon-dual-split__overlay {
  box-shadow: 0 14px 28px rgba(0, 0, 0, 0.38);
}

:root[data-display-palette='night'] .ribbon-dual-split__choice--left {
  background: color-mix(in srgb, #34d399 16%, var(--sc-bg-elevated));
}

:root[data-display-palette='night'] .ribbon-dual-split__choice--right {
  background: color-mix(in srgb, #fbbf24 16%, var(--sc-bg-elevated));
}

:root[data-display-palette='night'] .ribbon-dual-split__choice--inline {
  background: color-mix(in srgb, #60a5fa 16%, var(--sc-bg-elevated));
}

.ribbon-action-button.is-active {
  --n-text-color: var(--primary-color, var(--sc-accent, var(--sc-primary-color, #3388de)));
  --n-text-color-hover: var(--primary-color, var(--sc-accent, var(--sc-primary-color, #3388de)));
  background-color: color-mix(in srgb, var(--primary-color, var(--sc-accent, var(--sc-primary-color, #3388de))) 16%, var(--sc-bg-elevated));
  color: var(--primary-color, var(--sc-accent, var(--sc-primary-color, #3388de)));
  border-color: color-mix(in srgb, var(--primary-color, var(--sc-accent, var(--sc-primary-color, #3388de))) 38%, var(--sc-border-strong));
}

.ribbon-action-button.is-active :deep(.n-icon),
.ribbon-action-button.is-active :deep(.n-button__content) {
  color: var(--primary-color, var(--sc-accent, var(--sc-primary-color, #3388de))) !important;
}

:root[data-display-palette='night'] .ribbon-action-button.is-active {
  --n-text-color: color-mix(in srgb, var(--primary-color, var(--sc-accent, var(--sc-primary-color, #60a5fa))) 76%, white 24%);
  --n-text-color-hover: color-mix(in srgb, var(--primary-color, var(--sc-accent, var(--sc-primary-color, #60a5fa))) 76%, white 24%);
  background-color: color-mix(in srgb, var(--primary-color, var(--sc-accent, var(--sc-primary-color, #60a5fa))) 22%, var(--sc-bg-elevated));
  color: var(--n-text-color);
  border-color: color-mix(in srgb, var(--primary-color, var(--sc-accent, var(--sc-primary-color, #60a5fa))) 46%, var(--sc-border-strong));
}

:root[data-display-palette='night'] .ribbon-action-button.is-active :deep(.n-icon),
:root[data-display-palette='night'] .ribbon-action-button.is-active :deep(.n-button__content) {
  color: var(--n-text-color) !important;
}

.ribbon-dual-split.is-active .ribbon-dual-split__trigger {
  color: var(--primary-color, var(--sc-accent, var(--sc-primary-color, #3388de)));
  background-color: color-mix(in srgb, var(--primary-color, var(--sc-accent, var(--sc-primary-color, #3388de))) 16%, var(--sc-bg-elevated));
  border-color: color-mix(in srgb, var(--primary-color, var(--sc-accent, var(--sc-primary-color, #3388de))) 38%, var(--sc-border-strong));
}

:root[data-display-palette='night'] .ribbon-dual-split.is-active .ribbon-dual-split__trigger {
  color: color-mix(in srgb, var(--primary-color, var(--sc-accent, var(--sc-primary-color, #60a5fa))) 76%, white 24%);
  background-color: color-mix(in srgb, var(--primary-color, var(--sc-accent, var(--sc-primary-color, #60a5fa))) 22%, var(--sc-bg-elevated));
  border-color: color-mix(in srgb, var(--primary-color, var(--sc-accent, var(--sc-primary-color, #60a5fa))) 46%, var(--sc-border-strong));
}

.ribbon-dual-split.is-disabled .ribbon-dual-split__trigger {
  opacity: 0.45;
  cursor: not-allowed;
}

@media (max-width: 768px) {
  .action-ribbon {
    flex-direction: column;
    align-items: stretch;
    gap: 0.75rem;
  }

  .ribbon-section {
    justify-content: center;
  }

  .ribbon-section--filters {
    flex-wrap: wrap;
    overflow: visible;
  }

  .filter-group:last-child {
    flex: 1 1 10rem;
  }

  .ribbon-section--actions {
    flex-direction: column;
    align-items: stretch;
    overflow: visible;
  }

  .ribbon-role-select {
    width: 100%;
    min-width: 0;
    max-width: none;
  }

  .ribbon-actions-grid {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: 0.5rem;
  }

  .ribbon-actions-grid :deep(.n-button) {
    width: 100%;
    justify-content: center;
  }

  .ribbon-dual-split {
    width: 100%;
  }

  .ribbon-dual-split__trigger {
    justify-content: center;
    padding-inline: 0.7rem;
  }

  .ribbon-actions-anchor :deep(.n-button) {
    width: 100%;
    justify-content: center;
  }

  .ribbon-action-measurements {
    left: -9999px;
  }

  .ribbon-section--summary {
    min-width: auto;
    justify-content: center;
  }
}

@media (max-width: 520px) {
  .ribbon-actions-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }

  .ribbon-more-panel {
    width: calc(100vw - 16px);
    max-height: min(70vh, 520px);
    padding: 8px;
  }

  .ribbon-more-panel__grid {
    grid-template-columns: 1fr;
  }

  .ribbon-more-mode-card {
    grid-column: auto;
  }
}

@media (hover: none), (pointer: coarse) {
  .ribbon-more-mode-card.is-expanded {
    min-height: auto;
    padding-bottom: 6px;
    border-color: var(--sc-border-strong);
    background: var(--sc-chip-bg);
  }

  .ribbon-more-mode-card.is-expanded .ribbon-more-mode-card__choices {
    position: static;
    margin: 0 6px;
    opacity: 1;
    pointer-events: auto;
    transform: none;
  }
}
</style>
