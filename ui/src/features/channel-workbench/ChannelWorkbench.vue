<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { NAlert, NBadge, NButton, NDropdown, NEmpty, NIcon, NSpin, NTooltip, useDialog, useMessage, type DropdownOption, type SelectOption } from 'naive-ui'
import {
  ArrowBackUp,
  ArrowForwardUp,
  ArrowsMaximize,
  ArrowsMinimize,
  DeviceDesktop,
  DeviceFloppy,
  DeviceMobile,
  DotsVertical,
  Eye,
  LayoutGrid,
  LayoutGridAdd,
  Link,
  Maximize,
  Minimize,
  Movie,
  Pencil,
  Presentation,
  SortAscendingNumbers,
  Template,
  Wand,
  X,
} from '@vicons/tabler'
import TheaterFloatingHost from '@/views/theater/host/TheaterFloatingHost.vue'
import type { TheaterFloatingWindowSummary } from '@/views/theater/host/theater-floating-window'
import { openInternalSurfaceLink } from '@/utils/internalSurfaceLink'
import { useChatStore } from '@/stores/chat'
import type { ChannelSearchTarget } from '@/stores/channelSearch'
import { useUserStore } from '@/stores/user'
import type { SChannel } from '@/types'
import WorkbenchPanelView from './WorkbenchPanel.vue'
import WorkbenchDesignCanvas from './WorkbenchDesignCanvas.vue'
import WorkbenchDesignMenu from './WorkbenchDesignMenu.vue'
import WorkbenchInspector from './WorkbenchInspector.vue'
import WorkbenchTransferModal from './WorkbenchTransferModal.vue'
import WorkbenchMobilePreview from './WorkbenchMobilePreview.vue'
import { useChannelWorkbench } from './useChannelWorkbench'
import { WorkbenchConflictError, workbenchErrorMessage } from './api'
import {
  addWorkbenchPanel,
  autoArrangeWorkbench,
  cloneWorkbenchLayout,
  duplicateWorkbenchPanel,
  filterWorkbenchForPlayer,
  isWorkbenchPanelHidden,
  layoutsEqual,
  nextWorkbenchPanelId,
  removeWorkbenchPanel,
  sortWorkbenchPanelsByDesktopOrder,
  validateWorkbenchLayout,
  workbenchPanelOnDevice,
  workbenchPanelPresentable,
} from './layout'
import { resolveWorkbenchSource, WORKBENCH_SURFACE_LABELS, workbenchPanelTitle, type WorkbenchResolvedSource } from './sources'
import type { WorkbenchImportResult } from './transfer'
import type { WorkbenchDevice, WorkbenchLayout, WorkbenchPanel, WorkbenchSource, WorkbenchSurfaceType } from './types'
import { detectWorkbenchPhone, resolveWorkbenchDevice, type WorkbenchDevicePreference } from './device'
import {
  emptyWorkbenchViewState,
  readWorkbenchDevicePreference,
  readWorkbenchDraft,
  readWorkbenchViewState,
  writeWorkbenchDevicePreference,
  writeWorkbenchDraft,
  writeWorkbenchViewState,
  type WorkbenchDraft,
  type WorkbenchLocalViewState,
  type WorkbenchPanelToolbarPref,
} from './viewState'
import { publishWorkbenchRuntimeState, resetWorkbenchRuntimeState } from './runtimeState'

// 布局频道宿主。状态分三层：
//   1. 布局定义（服务端，layoutRevision，管理者在设计模式编辑草稿后保存）；
//   2. GM 展示状态（服务端，presentationRevision：面板对玩家显隐、共享聚焦）；
//   3. 本地显示状态（localStorage：折叠、展开、移动端标签、已读聚焦、未保存草稿、浏览布局手动选择；浮窗由 Floating Host 自己持久化）。
// 设备编排有三个互不混用的状态：
//   - appliedDevice：浏览 / 玩家视角实际采用的编排（自动规则见 device.ts，可被本地手动选择覆盖）；
//   - editDevice：设计模式中正在编辑和预览的目标端，只影响设计界面；
//   - mode === 'preview'：玩家视角，与设备正交，按 appliedDevice 编排并过滤对玩家隐藏的面板。

const props = defineProps<{
  channel: SChannel
  worldId: string
  immersive: boolean
  designing?: boolean
  visible?: boolean
  /** 宿主处于窄屏外壳（隐藏侧栏等）；只影响工具栏入口，面板编排由 appliedDevice 决定。 */
  isMobile: boolean
}>()

const emit = defineEmits<{
  'update:immersive': [value: boolean]
  'update:designing': [value: boolean]
  'search-channels-change': [value: { channelId: string; channels: ChannelSearchTarget[] }]
}>()

const chat = useChatStore()
const user = useUserStore()
const router = useRouter()
const message = useMessage()
const dialog = useDialog()

const channelId = computed(() => String(props.channel?.id || '').trim())
const userId = computed(() => String(user.info?.id || '').trim())
const enabled = computed(() => !!channelId.value && !!props.worldId)
const mode = ref<'view' | 'design' | 'preview'>('view')
const useDesignToolbar = computed(() => mode.value === 'design')
const { view, loading, error, reload, saveLayout, applyPresentation } = useChannelWorkbench(channelId, enabled, useDesignToolbar)
const canManage = computed(() => view.value?.canManage === true)
const transferVisible = ref(false)
const headerActionsTarget = ref<HTMLElement | null>(null)
const headerStatusTarget = ref<HTMLElement | null>(null)
const dockMenuVisible = ref(false)
const syncHeaderTargets = () => {
  if (typeof document === 'undefined') return
  headerActionsTarget.value = document.getElementById('sc-workbench-header-actions')
  headerStatusTarget.value = document.getElementById('sc-workbench-header-status')
}
const useHeaderIntegration = computed(() => !useDesignToolbar.value && !props.immersive && !!headerActionsTarget.value)
const useFloatingDock = computed(() => !useDesignToolbar.value && !useHeaderIntegration.value)
watch(() => mode.value === 'design', (value) => {
  emit('update:designing', value)
}, { immediate: true })
watch([() => props.immersive, mode], () => { void nextTick(syncHeaderTargets) })

// ---------------------------------------------------------------------------
// 本地显示状态

const localView = ref<WorkbenchLocalViewState>(emptyWorkbenchViewState())
// The original design retains the pre-upgrade local keys.
const designScope = computed(() => {
  const current = view.value
  if (!current || current.channelId !== channelId.value) return ''
  return current.designId === current.channelId ? current.channelId : `${current.channelId}:${current.designId}`
})
let localViewOwner = ''
watch([userId, designScope], ([uid, cid]) => {
  localViewOwner = `${uid}\u0000${cid}`
  localView.value = readWorkbenchViewState(uid, cid)
}, { immediate: true })
watch(localView, (state) => {
  if (localViewOwner !== `${userId.value}\u0000${designScope.value}`) return
  writeWorkbenchViewState(userId.value, designScope.value, state)
}, { deep: true })

// ---------------------------------------------------------------------------
// 浏览布局（设备编排）选择

const rootRef = ref<HTMLElement | null>(null)
const containerWidth = ref(0)
const phoneRuntime = ref(detectWorkbenchPhone())
const autoDevice = ref<WorkbenchDevice>('desktop')
const devicePreference = ref<WorkbenchDevicePreference>('auto')
watch(userId, (uid) => { devicePreference.value = readWorkbenchDevicePreference(uid) }, { immediate: true })
const updateAutoDevice = () => {
  // 尚未测量容器时用窗口宽度近似，避免首屏先按桌面挂载全部面板。
  const width = containerWidth.value || (typeof window !== 'undefined' ? window.innerWidth : 0)
  autoDevice.value = resolveWorkbenchDevice('auto', { width, phone: phoneRuntime.value, previous: autoDevice.value })
}
updateAutoDevice()
watch([containerWidth, phoneRuntime], updateAutoDevice)
const appliedDevice = computed<WorkbenchDevice>(() => (devicePreference.value === 'auto' ? autoDevice.value : devicePreference.value))
const setDevicePreference = (value: WorkbenchDevicePreference) => {
  devicePreference.value = value
  writeWorkbenchDevicePreference(userId.value, value)
}
const DEVICE_NAMES: Record<WorkbenchDevice, string> = { desktop: '桌面', mobile: '手机' }
const EDIT_DEVICES: WorkbenchDevice[] = ['desktop', 'mobile']

let resizeObserver: ResizeObserver | null = null
const measureContainer = () => {
  const width = rootRef.value?.getBoundingClientRect().width || 0
  if (width > 0) containerWidth.value = Math.round(width)
}
const handleWindowResize = () => {
  phoneRuntime.value = detectWorkbenchPhone()
  if (!resizeObserver) measureContainer()
}

// ---------------------------------------------------------------------------
// 设计草稿

// 草稿是整份布局（共享面板 + 桌面编排 + 手机编排），保存、取消、撤销、重做都覆盖两端；
// 历史记录修改发生时的编辑目标，撤销 / 重做跨端修改时切换到对应端，让变化可见。
type DraftHistoryEntry = { layout: WorkbenchLayout; device: WorkbenchDevice }
const draft = ref<WorkbenchLayout | null>(null)
const draftBaseRevision = ref(0)
const editDevice = ref<WorkbenchDevice>('desktop')
const undoStack = ref<DraftHistoryEntry[]>([])
const redoStack = ref<DraftHistoryEntry[]>([])
const selectedPanelId = ref('')
const saving = ref(false)
const recoverableDraft = ref<WorkbenchDraft | null>(null)
const HISTORY_LIMIT = 50
const DRAFT_PERSIST_DELAY = 400
let draftPersistTimer: number | null = null
let draftPersistTask: (() => void) | null = null

const dirty = computed(() => mode.value === 'design' && !!draft.value && !!view.value && !layoutsEqual(draft.value, view.value.layout))
const remoteNewer = computed(() => mode.value === 'design' && !!view.value && view.value.layoutRevision > draftBaseRevision.value)

const flushDraftPersist = () => {
  if (draftPersistTimer !== null) {
    window.clearTimeout(draftPersistTimer)
    draftPersistTimer = null
  }
  draftPersistTask?.()
  draftPersistTask = null
}

watch(draft, () => {
  if (mode.value !== 'design' || !draft.value) return
  // 捕获当前频道，延迟写入也不会落到切换后的频道上。
  const uid = userId.value
  const cid = designScope.value
  if (recoverableDraft.value && !dirty.value) return
  const snapshot: WorkbenchDraft | null = dirty.value
    ? { baseRevision: draftBaseRevision.value, savedAt: Date.now(), layout: cloneWorkbenchLayout(draft.value) }
    : null
  if (draftPersistTimer !== null) window.clearTimeout(draftPersistTimer)
  draftPersistTask = () => writeWorkbenchDraft(uid, cid, snapshot)
  draftPersistTimer = window.setTimeout(() => {
    draftPersistTimer = null
    draftPersistTask?.()
    draftPersistTask = null
  }, DRAFT_PERSIST_DELAY)
})

const resetDesign = () => {
  flushDraftPersist()
  draft.value = null
  undoStack.value = []
  redoStack.value = []
  selectedPanelId.value = ''
  recoverableDraft.value = null
}

const enterDesign = () => {
  if (!canManage.value || !view.value) return
  resetDesign()
  draft.value = cloneWorkbenchLayout(view.value.layout)
  draftBaseRevision.value = view.value.layoutRevision
  editDevice.value = appliedDevice.value
  const stored = readWorkbenchDraft(userId.value, designScope.value)
  if (stored && !layoutsEqual(stored.layout, view.value.layout)) recoverableDraft.value = stored
  mode.value = 'design'
}

const applyDraft = (next: WorkbenchLayout) => {
  if (!draft.value || layoutsEqual(next, draft.value)) return
  undoStack.value = [...undoStack.value.slice(-(HISTORY_LIMIT - 1)), { layout: draft.value, device: editDevice.value }]
  redoStack.value = []
  draft.value = next
  if (selectedPanelId.value && !next.panels.some(panel => panel.id === selectedPanelId.value)) selectedPanelId.value = ''
}

const restoreHistory = (from: typeof undoStack, to: typeof undoStack) => {
  const entry = from.value[from.value.length - 1]
  if (!entry || !draft.value) return
  from.value = from.value.slice(0, -1)
  to.value = [...to.value, { layout: draft.value, device: entry.device }]
  draft.value = entry.layout
  editDevice.value = entry.device
  if (selectedPanelId.value && !entry.layout.panels.some(panel => panel.id === selectedPanelId.value)) selectedPanelId.value = ''
}
const undo = () => restoreHistory(undoStack, redoStack)
const redo = () => restoreHistory(redoStack, undoStack)

const recoverDraft = () => {
  const stored = recoverableDraft.value
  recoverableDraft.value = null
  if (!stored) return
  applyDraft(stored.layout)
  draftBaseRevision.value = Math.min(draftBaseRevision.value, stored.baseRevision || draftBaseRevision.value)
}

const discardRecoverableDraft = () => {
  recoverableDraft.value = null
  writeWorkbenchDraft(userId.value, designScope.value, null)
}

const leaveDesign = (discard: boolean) => {
  if (discard) {
    flushDraftPersist()
    writeWorkbenchDraft(userId.value, designScope.value, null)
  }
  resetDesign()
  mode.value = 'view'
}

const cancelDesign = () => {
  if (!dirty.value) {
    leaveDesign(!recoverableDraft.value)
    return
  }
  dialog.warning({
    title: '放弃未保存的修改？',
    content: '草稿已暂存在本浏览器，下次进入设计时可以恢复；选择“放弃”会同时删除暂存。',
    positiveText: '放弃',
    negativeText: '保留草稿并退出',
    onPositiveClick: () => leaveDesign(true),
    onNegativeClick: () => leaveDesign(false),
  })
}

const selecting = ref(false)
const selectDesign = async (id: string, discard = false) => {
  if (selecting.value || saving.value || id === view.value?.designId) return
  const scope = designScope.value
  const stillEditing = () => mode.value === 'design' && scope === designScope.value
  if (dirty.value && !discard) {
    dialog.warning({
      title: '保存当前设计的修改？', content: '切换后将打开另一套独立布局。',
      positiveText: '保存并切换', negativeText: '放弃并切换', closable: true,
      onPositiveClick: () => { if (stillEditing()) void persistLayout(draftBaseRevision.value, id) },
      onNegativeClick: () => { if (stillEditing()) void selectDesign(id, true) },
    })
    return
  }
  selecting.value = true
  flushDraftPersist()
  try {
    const next = await reload(id)
    if (next && discard && next.designId === id) writeWorkbenchDraft(userId.value, scope, null)
    if (!next && error.value) message.error(error.value)
  } finally {
    selecting.value = false
  }
}

watch(() => view.value?.designId, (id, previous) => {
  if (id && previous && id !== previous && mode.value === 'design') enterDesign()
})
watch(() => view.value?.switchRevision, (revision, previous) => {
  if (revision && previous !== undefined && revision > previous && mode.value !== 'design') {
    const name = view.value?.designs.find(d => d.id === view.value?.activeDesignId)?.name
    if (name) message.info(`已同步至 ${name}`)
  }
})

const persistLayout = async (baseRevision: number, nextId?: string) => {
  const layout = draft.value
  if (!layout || selecting.value || saving.value) return
  const scope = designScope.value
  const invalid = validateWorkbenchLayout(layout)
  if (invalid) return void message.error(invalid)
  saving.value = true
  try {
    await saveLayout(layout, baseRevision)
    if (scope !== designScope.value || mode.value !== 'design') return
    message.success('布局已保存')
    if (nextId) {
      saving.value = false
      await selectDesign(nextId, true)
    } else leaveDesign(true)
  } catch (err) {
    if (scope !== designScope.value || mode.value !== 'design') return
    if (err instanceof WorkbenchConflictError) {
      const latestRevision = err.layoutRevision
      dialog.warning({
        title: '布局已被其他管理员更新',
        content: `服务端已是版本 ${latestRevision}。覆盖保存会替换对方的修改；也可以载入最新布局（放弃你的草稿）。`,
        positiveText: '覆盖保存',
        negativeText: '载入最新',
        onPositiveClick: () => { if (scope === designScope.value) void persistLayout(latestRevision, nextId) },
        onNegativeClick: async () => {
          if (scope !== designScope.value) return
          const latest = await reload()
          if (!latest || mode.value !== 'design' || scope !== designScope.value) return
          undoStack.value = []
          redoStack.value = []
          draft.value = cloneWorkbenchLayout(latest.layout)
          draftBaseRevision.value = latest.layoutRevision
          writeWorkbenchDraft(userId.value, designScope.value, null)
        },
      })
      return
    }
    message.error(workbenchErrorMessage(err, '布局保存失败'))
  } finally {
    saving.value = false
  }
}

const save = () => {
  void persistLayout(draftBaseRevision.value)
}

const loadLatestIntoDraft = () => {
  if (!view.value) return
  dialog.warning({
    title: '载入最新布局？',
    content: '你的草稿修改会被丢弃。',
    positiveText: '载入最新',
    negativeText: '取消',
    onPositiveClick: () => {
      if (!view.value) return
      applyDraft(cloneWorkbenchLayout(view.value.layout))
      draftBaseRevision.value = view.value.layoutRevision
    },
  })
}

// 添加面板
const panelAddOption = (key: string, label: string): DropdownOption => ({
  key,
  label,
  children: [
    { key: `both:${key}`, label: '两端显示' },
    { key: `desktop:${key}`, label: '仅桌面' },
    { key: `mobile:${key}`, label: '仅手机' },
  ],
})
const addOptions: DropdownOption[] = [
  ...(Object.entries(WORKBENCH_SURFACE_LABELS).map(([surface, label]) => panelAddOption(`surface:${surface}`, label))),
  { type: 'divider', key: 'divider' },
  panelAddOption('chat', '聊天'),
  panelAddOption('theater', '小剧场'),
  panelAddOption('web', '外部网页'),
]

const addPanel = (key: string) => {
  if (!draft.value) return
  const [target, ...parts] = key.split(':')
  if (target !== 'both' && target !== 'desktop' && target !== 'mobile') return
  const sourceKey = parts.join(':')
  const source: WorkbenchSource = sourceKey.startsWith('surface:')
    ? { type: 'surface', surface: sourceKey.slice('surface:'.length) as WorkbenchSurfaceType }
    : { type: sourceKey as WorkbenchSource['type'] }
  if (source.surface === 'clue-board') source.resourceId = 'main'
  const id = nextWorkbenchPanelId(draft.value.panels.map(panel => panel.id))
  const chrome = workbenchPanelPresentable({ source }) ? 'frameless' : 'minimal'
  const next = addWorkbenchPanel(draft.value, { id, source, chrome, ...(target === 'both' ? {} : { devices: target }) })
  if (!next) {
    message.warning('网格已满或面板数量已达上限')
    return
  }
  applyDraft(next)
  selectedPanelId.value = id
}

const duplicatePanel = (id: string) => {
  if (!draft.value) return
  const result = duplicateWorkbenchPanel(draft.value, id)
  if (!result) {
    message.warning('没有足够空间复制该面板')
    return
  }
  applyDraft(result.layout)
  selectedPanelId.value = result.panelId
}

const removePanel = (id: string) => {
  if (!draft.value) return
  applyDraft(removeWorkbenchPanel(draft.value, id))
}

const applyTransfer = (result: WorkbenchImportResult) => {
  if (mode.value !== 'design') enterDesign()
  if (!draft.value) return
  applyDraft(result.layout)
  selectedPanelId.value = ''
  const pending = Object.keys(designIssues.value).length
  message.info(pending ? `已应用到草稿，${pending} 个面板需要绑定资源，保存后生效` : '已应用到草稿，保存后生效')
}

// ---------------------------------------------------------------------------
// 频道与资源解析

const channelIndex = computed(() => {
  const map = new Map<string, string>()
  const walk = (items?: SChannel[]) => {
    for (const item of items || []) {
      if (!item?.id || (item as any).isPrivate) continue
      map.set(item.id, item.name || item.id)
      walk(item.children as SChannel[] | undefined)
    }
  }
  walk(chat.channelTree as SChannel[])
  return map
})
const channelOptions = computed<SelectOption[]>(() => [...channelIndex.value.entries()]
  .filter(([id]) => id !== channelId.value)
  .map(([id, name]) => ({ label: name, value: id })))
const sourceContext = computed(() => ({ worldId: props.worldId, channelId: channelId.value }))
const isChannelMissing = (panel: WorkbenchPanel) => {
  const target = panel.source.type === 'web' ? '' : (panel.source.channelId || '')
  return !!target && channelIndex.value.size > 0 && !channelIndex.value.has(target)
}

const displayLayout = computed<WorkbenchLayout | null>(() => {
  const current = view.value
  if (!current || current.channelId !== channelId.value) return null
  if (mode.value === 'design') return draft.value
  if (mode.value === 'preview') return filterWorkbenchForPlayer(current.layout, current.presentation)
  return current.layout
})
const panels = computed(() => displayLayout.value?.panels || [])
/** 设计模式桌面目标：不占用桌面网格的仅手机面板，在画布上方列出以便选中。 */
const mobileOnlyDraftPanels = computed(() => (mode.value === 'design' && editDevice.value === 'desktop'
  ? panels.value.filter(panel => panel.devices === 'mobile')
  : []))
const draftHiddenIds = computed(() => panels.value
  .filter(panel => isWorkbenchPanelHidden(panel, view.value?.presentation))
  .map(panel => panel.id))
const resolvedSources = computed(() => {
  const map: Record<string, WorkbenchResolvedSource> = {}
  for (const panel of panels.value) map[panel.id] = resolveWorkbenchSource(panel, sourceContext.value)
  return map
})
// 顶部搜索属于布局中的聊天来源，不属于外层布局频道的消息流。
const searchChannels = computed<ChannelSearchTarget[]>(() => {
  const current = view.value
  if (!current || current.channelId !== channelId.value) return []
  const layout = current.canManage && mode.value !== 'preview'
    ? current.layout
    : filterWorkbenchForPlayer(current.layout, current.presentation)
  const targets = new Map<string, ChannelSearchTarget>()
  for (const panel of layout.panels) {
    if (panel.source.type !== 'chat' || isChannelMissing(panel)) continue
    const id = (panel.source.channelId || '').trim() || channelId.value
    targets.set(id, { id, name: channelIndex.value.get(id) || id })
  }
  return [...targets.values()]
})
watch([channelId, searchChannels], ([id, channels]) => {
  emit('search-channels-change', { channelId: id, channels })
}, { immediate: true })

const designIssues = computed(() => {
  const issues: Record<string, string> = {}
  if (!draft.value) return issues
  for (const panel of draft.value.panels) {
    const resolved = resolveWorkbenchSource(panel, sourceContext.value)
    if (isChannelMissing(panel)) issues[panel.id] = '频道不可用，需重新绑定'
    else if (resolved.kind === 'unbound' || resolved.kind === 'invalid') issues[panel.id] = resolved.reason
  }
  return issues
})
const selectNextIssue = () => {
  const ids = Object.keys(designIssues.value)
  if (!ids.length) return
  const index = ids.indexOf(selectedPanelId.value)
  selectedPanelId.value = ids[(index + 1) % ids.length]
}

// ---------------------------------------------------------------------------
// 个人浮窗（Floating Host，workbench 模式）

const floatingHostRef = ref<InstanceType<typeof TheaterFloatingHost> | null>(null)
const floatingSummaries = ref<TheaterFloatingWindowSummary[]>([])
const floatingKeyOf = (panel: WorkbenchPanel) => {
  const resolved = resolvedSources.value[panel.id]
  return resolved && 'floatingKey' in resolved ? resolved.floatingKey : ''
}
const poppedState = (panel: WorkbenchPanel): 'transient' | 'pinned' | null => {
  if (mode.value === 'design') return null
  const key = floatingKeyOf(panel)
  const summary = key ? floatingSummaries.value.find(item => item.key === key) : undefined
  if (!summary) return null
  return summary.transient ? 'transient' : 'pinned'
}

// 网页弹出时沿用面板的呈现设置，之后的浮窗调整只属于个人。
const panelPresentation = (panel: WorkbenchPanel) => (
  workbenchPanelPresentable(panel) ? { ...panel.presentation, chrome: panel.chrome || 'default' as const } : {}
)

const popoutPanel = (panel: WorkbenchPanel, transient: boolean) => {
  const host = floatingHostRef.value
  const resolved = resolvedSources.value[panel.id]
  const title = workbenchPanelTitle(panel)
  let opened = false
  if (host && resolved?.kind === 'surface') {
    opened = host.openResource({ key: resolved.floatingKey, url: resolved.url, title, presentation: { ...panelPresentation(panel), transient } })
  } else if (host && resolved?.kind === 'chat') {
    opened = host.openCustomWindow({ source: 'chat', title, targetChannelId: resolved.targetChannelId, key: resolved.floatingKey, transient })
  } else if (host && resolved?.kind === 'web' && resolved.display === 'embed') {
    opened = host.openCustomWindow({ source: 'web', title, url: resolved.url, key: resolved.floatingKey, transient, presentation: panelPresentation(panel) })
  }
  if (!opened) {
    message.warning('该面板不支持弹出为浮窗')
    return
  }
  if (localView.value.focusedPanelId === panel.id) localView.value.focusedPanelId = ''
}

const takeBackPanel = (panel: WorkbenchPanel) => {
  const key = floatingKeyOf(panel)
  const summary = floatingSummaries.value.find(item => item.key === key)
  if (summary) floatingHostRef.value?.closeWindow(summary.id)
}

const openPanelWindow = (panel: WorkbenchPanel) => {
  const resolved = resolvedSources.value[panel.id]
  if (!resolved) return
  if (resolved.kind === 'web') {
    window.open(resolved.url, '_blank', 'noopener,noreferrer')
    return
  }
  const url = resolved.kind === 'surface' ? resolved.url : resolved.kind === 'chat' || resolved.kind === 'theater' ? resolved.externalUrl : ''
  if (url && !openInternalSurfaceLink(url)) message.warning('浏览器阻止了新窗口')
}

// GM 收回或删除面板后，关闭对应的个人浮窗，避免已隐藏的内容继续显示。
watch([() => view.value, floatingSummaries, mode], () => {
  const current = view.value
  if (!current || current.channelId !== channelId.value || mode.value === 'design' || !floatingHostRef.value) return
  const keys = new Set(current.layout.panels
    .filter(panel => current.canManage || !isWorkbenchPanelHidden(panel, current.presentation))
    .map(panel => {
      const resolved = resolveWorkbenchSource(panel, sourceContext.value)
      return 'floatingKey' in resolved ? resolved.floatingKey : ''
    }))
  for (const summary of floatingSummaries.value) {
    if (!keys.has(summary.key)) floatingHostRef.value.closeWindow(summary.id)
  }
}, { flush: 'post' })
watch(designScope, () => { floatingSummaries.value = [] })

// ---------------------------------------------------------------------------
// 展开、聚焦、折叠

const spotlight = computed(() => view.value?.presentation.spotlight || null)
const spotlightPanel = computed(() => {
  const target = spotlight.value?.panelId
  return target ? panels.value.find(panel => panel.id === target) || null : null
})
const spotlightActive = computed(() => (
  mode.value !== 'design' && !!spotlightPanel.value && localView.value.dismissedSpotlightAt !== spotlight.value?.at
))
const focusedPanelId = computed(() => {
  if (mode.value === 'design') return ''
  if (spotlightActive.value && spotlightPanel.value && !poppedState(spotlightPanel.value)) return spotlightPanel.value.id
  // GM 聚焦越过设备编排；个人展开只对当前端可见的面板生效。
  const id = localView.value.focusedPanelId
  const panel = id ? panels.value.find(item => item.id === id) : undefined
  return panel && !poppedState(panel) && workbenchPanelOnDevice(panel, appliedDevice.value) ? panel.id : ''
})

const dismissSpotlight = () => {
  if (spotlight.value) localView.value.dismissedSpotlightAt = spotlight.value.at
}
const reopenSpotlight = () => { localView.value.dismissedSpotlightAt = 0 }

const toggleFocus = (panel: WorkbenchPanel) => {
  if (spotlightActive.value && spotlight.value?.panelId === panel.id) {
    dismissSpotlight()
    return
  }
  localView.value.focusedPanelId = focusedPanelId.value === panel.id ? '' : panel.id
}

const toggleCollapse = (panel: WorkbenchPanel) => {
  const collapsed = new Set(localView.value.collapsed)
  if (collapsed.has(panel.id)) collapsed.delete(panel.id)
  else collapsed.add(panel.id)
  localView.value.collapsed = [...collapsed]
}

const updatePanelToolbarPref = (panel: WorkbenchPanel, pref: WorkbenchPanelToolbarPref) => {
  const nextPrefs = { ...(localView.value.toolbarPrefs || {}) }
  if (pref.orientation === 'vertical' || pref.position) {
    nextPrefs[panel.id] = {
      ...(pref.orientation === 'vertical' ? { orientation: 'vertical' } : {}),
      ...(pref.position ? { position: pref.position } : {}),
    }
  } else {
    delete nextPrefs[panel.id]
  }
  localView.value.toolbarPrefs = Object.keys(nextPrefs).length ? nextPrefs : undefined
}

// ---------------------------------------------------------------------------
// GM 展示状态

const presentationBusy = ref(false)
const runPresentation = async (input: Parameters<typeof applyPresentation>[0]) => {
  if (!view.value?.layoutRevision) {
    message.warning('请先保存布局')
    return
  }
  presentationBusy.value = true
  try {
    await applyPresentation(input)
  } catch (err) {
    message.error(workbenchErrorMessage(err, '展示状态更新失败'))
  } finally {
    presentationBusy.value = false
  }
}

const panelHiddenForPlayers = (panel: WorkbenchPanel) => canManage.value && isWorkbenchPanelHidden(panel, view.value?.presentation)

const toggleVisibility = (panel: WorkbenchPanel) => {
  const hidden = isWorkbenchPanelHidden(panel, view.value?.presentation)
  const target = hidden ? 'shown' : 'hidden'
  // 与默认值相同时清除覆盖，保持展示状态最小。
  const visibility = (target === 'hidden') === (panel.hiddenByDefault === true) ? 'default' : target
  void runPresentation({ action: 'visibility', panelId: panel.id, visibility })
}

const spotlightToAll = (panel: WorkbenchPanel) => {
  if (!isWorkbenchPanelHidden(panel, view.value?.presentation)) {
    void runPresentation({ action: 'spotlight', panelId: panel.id })
    return
  }
  dialog.info({
    title: '聚焦隐藏面板',
    content: '该面板当前对玩家隐藏，聚焦会同时对玩家显示它。',
    positiveText: '显示并聚焦',
    negativeText: '取消',
    onPositiveClick: () => { void runPresentation({ action: 'spotlight', panelId: panel.id, reveal: true }) },
  })
}

const clearSpotlight = () => { void runPresentation({ action: 'clear-spotlight' }) }
const resetPresentation = () => {
  dialog.warning({
    title: '重置展示状态？',
    content: '所有面板恢复默认显隐，并结束当前聚焦。',
    positiveText: '重置',
    negativeText: '取消',
    onPositiveClick: () => { void runPresentation({ action: 'reset' }) },
  })
}

// ---------------------------------------------------------------------------
// 移动端

// 浏览时两端共用同一组面板元素（v-for 顺序 = 数组顺序，两端相同），切换编排只改样式与 v-show，
// 不移动、不卸载 iframe；面板首次显示后保持挂载，聊天输入、滚动位置等运行状态得以保留。

const mobileMode = computed(() => (displayLayout.value?.settings.mobileMode === 'stack' ? 'stack' : 'tabs'))
const minimalActionsPlacement = computed(() => displayLayout.value?.settings.minimalActionsPlacement === 'outside' ? 'outside' : 'inside')
/** 当前呈现的端：设计时为编辑目标，其余为实际采用的编排。 */
const presentedDevice = computed<WorkbenchDevice>(() => (mode.value === 'design' ? editDevice.value : appliedDevice.value))
const layoutVariant = computed(() => (presentedDevice.value === 'mobile' ? mobileMode.value : 'grid'))
const devicePanels = computed(() => panels.value.filter(panel => workbenchPanelOnDevice(panel, appliedDevice.value)))
const mobileActiveId = computed(() => {
  if (focusedPanelId.value) return focusedPanelId.value
  const stored = localView.value.mobilePanelId
  return devicePanels.value.some(panel => panel.id === stored) ? stored : devicePanels.value[0]?.id || ''
})
const panelDisplayed = (panel: WorkbenchPanel) => {
  const focused = focusedPanelId.value
  if (layoutVariant.value === 'grid') return panel.id === focused || workbenchPanelOnDevice(panel, 'desktop')
  if (focused) return panel.id === focused
  if (layoutVariant.value === 'tabs') return panel.id === mobileActiveId.value
  return workbenchPanelOnDevice(panel, 'mobile')
}
const deviceEmpty = computed(() => !!panels.value.length && !devicePanels.value.length && !focusedPanelId.value)
const activatedPanels = reactive(new Set<string>())
let activatedChannelId = ''
watch(() => [designScope.value, mode.value === 'design' ? [] : panels.value.filter(panelDisplayed).map(panel => panel.id)] as const, ([cid, ids]) => {
  // 不同频道可能使用相同的面板 ID，换频道时先清空。
  if (cid !== activatedChannelId) {
    activatedChannelId = cid
    activatedPanels.clear()
  }
  ids.forEach(id => activatedPanels.add(id))
}, { immediate: true })
const selectMobilePanel = (id: string) => {
  localView.value.mobilePanelId = id
  if (localView.value.focusedPanelId && localView.value.focusedPanelId !== id) localView.value.focusedPanelId = ''
}
const panelMounted = (panel: WorkbenchPanel) => activatedPanels.has(panel.id)

const switchEditDevice = (device: WorkbenchDevice) => {
  // 只切换编辑与预览目标，草稿与历史保持不变。
  editDevice.value = device
}
const sortDraftByDesktopOrder = () => {
  if (!draft.value) return
  const next = sortWorkbenchPanelsByDesktopOrder(draft.value)
  if (next === draft.value) message.info('手机顺序已与桌面阅读顺序一致')
  else applyDraft(next)
}

// ---------------------------------------------------------------------------
// 网格样式

const gridStyle = computed(() => {
  const layout = displayLayout.value
  if (!layout || layoutVariant.value !== 'grid') return {}
  return {
    gridTemplateColumns: `repeat(${layout.grid.columns}, minmax(0, 1fr))`,
    gridTemplateRows: `repeat(${layout.grid.rows}, minmax(0, 1fr))`,
    gap: `${layout.grid.gap}px`,
  }
})
const panelStyle = (panel: WorkbenchPanel) => {
  if (layoutVariant.value !== 'grid') return {}
  if (focusedPanelId.value === panel.id) return { gridColumn: '1 / -1', gridRow: '1 / -1', zIndex: 5 }
  return { gridColumn: `${panel.rect.x + 1} / span ${panel.rect.w}`, gridRow: `${panel.rect.y + 1} / span ${panel.rect.h}` }
}
const layoutGap = computed(() => displayLayout.value?.grid.gap ?? 8)
const isFlushLayout = computed(() => (
  mode.value !== 'design'
  && minimalActionsPlacement.value !== 'outside'
  && (
    layoutVariant.value === 'tabs'
    || !!focusedPanelId.value
    || (layoutVariant.value === 'grid' && layoutGap.value === 0)
  )
))
const rootStyle = computed(() => {
  const accent = displayLayout.value?.settings.accent
  return accent ? { '--sc-workbench-accent': accent } : {}
})

// ---------------------------------------------------------------------------
// 沉浸与浏览器全屏

const browserFullscreen = ref(false)
const handleFullscreenChange = () => { browserFullscreen.value = !!document.fullscreenElement }
const setImmersive = (value: boolean) => {
  if (!value && document.fullscreenElement) void document.exitFullscreen().catch(() => undefined)
  emit('update:immersive', value)
}
const toggleBrowserFullscreen = async () => {
  try {
    if (document.fullscreenElement) {
      await document.exitFullscreen()
      return
    }
    // 全屏整个文档，浮窗层（Teleport 到 body）仍然可见。
    await document.documentElement.requestFullscreen()
    emit('update:immersive', true)
  } catch {
    message.warning('浏览器拒绝了全屏请求')
  }
}
const handleKeydown = (event: KeyboardEvent) => {
  if (props.visible === false || event.key !== 'Escape' || event.defaultPrevented) return
  if (document.querySelector('.n-modal-container .n-modal, .n-dialog')) return
  if (focusedPanelId.value && !spotlightActive.value) {
    localView.value.focusedPanelId = ''
    return
  }
  if (props.immersive) setImmersive(false)
}

const enterTheater = async () => {
  if (!props.worldId || !channelId.value) return
  try {
    await router.push({ name: 'theater', query: { worldId: props.worldId, channelId: channelId.value, pip: '0' } })
  } catch (err) {
    message.error(err instanceof Error ? err.message : '进入小剧场失败')
  }
}

const showFramelessActions = ref(false)
const hasFramelessPanels = computed(() => panels.value.some(panel =>
  panel.chrome === 'frameless' && workbenchPanelPresentable(panel) && panelDisplayed(panel),
))
watch([designScope, mode, hasFramelessPanels], () => { showFramelessActions.value = false })
const moreOptions = computed<DropdownOption[]>(() => {
  const options: DropdownOption[] = [{ key: 'theater', label: '进入小剧场' }]
  if (hasFramelessPanels.value) {
    options.push({ key: 'frameless-actions', label: showFramelessActions.value ? '隐藏无框面板操作栏' : '显示无框面板操作栏' })
  }
  if (canManage.value) {
    if (props.isMobile) options.unshift({ key: 'preview', label: mode.value === 'preview' ? '退出玩家视角' : '玩家视角' })
    options.push({ key: 'transfer', label: '模板与导入导出' })
    if (spotlight.value) options.push({ key: 'clear-spotlight', label: '结束聚焦' })
    options.push({ key: 'reset-presentation', label: '重置展示状态' })
  }
  const mark = (value: WorkbenchDevicePreference) => (devicePreference.value === value ? '✓ ' : '')
  options.push({
    key: 'device',
    label: `浏览布局：${DEVICE_NAMES[appliedDevice.value]}${devicePreference.value === 'auto' ? '（自动）' : ''}`,
    children: [
      { key: 'device:auto', label: `${mark('auto')}自动（按设备与可用宽度，当前${DEVICE_NAMES[autoDevice.value]}）` },
      { key: 'device:desktop', label: `${mark('desktop')}始终使用桌面布局` },
      { key: 'device:mobile', label: `${mark('mobile')}始终使用手机布局` },
    ],
  })
  options.push({ key: 'fullscreen', label: browserFullscreen.value ? '退出浏览器全屏' : '浏览器全屏' })
  return options
})
const handleMore = (key: string) => {
  switch (key) {
    case 'preview':
      if (canManage.value) mode.value = mode.value === 'preview' ? 'view' : 'preview'
      break
    case 'theater': void enterTheater(); break
    case 'frameless-actions': showFramelessActions.value = !showFramelessActions.value; break
    case 'transfer': transferVisible.value = true; break
    case 'clear-spotlight': clearSpotlight(); break
    case 'reset-presentation': resetPresentation(); break
    case 'fullscreen': void toggleBrowserFullscreen(); break
    case 'device:auto': setDevicePreference('auto'); break
    case 'device:desktop': setDevicePreference('desktop'); break
    case 'device:mobile': setDevicePreference('mobile'); break
  }
}

// ---------------------------------------------------------------------------
// 频道切换与界面自定义集成

watch(channelId, () => {
  resetDesign()
  mode.value = 'view'
  transferVisible.value = false
})
watch(canManage, (value) => {
  if (!value && mode.value !== 'view') {
    resetDesign()
    mode.value = 'view'
  }
})

watch(() => [channelId.value, mode.value, presentedDevice.value, props.immersive, focusedPanelId.value, spotlightActive.value ? spotlight.value?.panelId || '' : ''] as const,
  ([cid, currentMode, device, immersive, focused, spotlighted]) => {
    publishWorkbenchRuntimeState({ active: true, channelId: cid, mode: currentMode, device, immersive, focusedPanelId: focused, spotlightPanelId: spotlighted })
    const root = document.documentElement.dataset
    root.scWorkbench = currentMode
    if (immersive) root.scImmersive = 'true'
    else delete root.scImmersive
  }, { immediate: true })

onMounted(() => {
  window.addEventListener('keydown', handleKeydown)
  window.addEventListener('resize', handleWindowResize)
  document.addEventListener('fullscreenchange', handleFullscreenChange)
  syncHeaderTargets()
  void nextTick(syncHeaderTargets)
  measureContainer()
  if (typeof ResizeObserver !== 'undefined' && rootRef.value) {
    resizeObserver = new ResizeObserver((entries) => {
      const width = entries[entries.length - 1]?.contentRect.width || 0
      if (width > 0) containerWidth.value = Math.round(width)
    })
    resizeObserver.observe(rootRef.value)
  }
})

onBeforeUnmount(() => {
  emit('update:designing', false)
  flushDraftPersist()
  resizeObserver?.disconnect()
  resizeObserver = null
  window.removeEventListener('resize', handleWindowResize)
  window.removeEventListener('keydown', handleKeydown)
  document.removeEventListener('fullscreenchange', handleFullscreenChange)
  resetWorkbenchRuntimeState()
  delete document.documentElement.dataset.scWorkbench
  delete document.documentElement.dataset.scImmersive
})
</script>

<template>
  <div
    ref="rootRef"
    class="sc-workbench-root"
    data-sc-ui="workbench"
    :data-sc-workbench-mode="mode"
    :data-sc-workbench-device="presentedDevice"
    :data-sc-workbench-layout="layoutVariant"
    :data-sc-panel-style="displayLayout?.settings.panelStyle || 'default'"
    :data-sc-minimal-actions-placement="minimalActionsPlacement"
    :data-sc-workbench-flush="isFlushLayout ? 'true' : undefined"
    :data-sc-immersive="immersive ? 'true' : undefined"
    :style="rootStyle"
  >
    <Teleport v-if="useHeaderIntegration && headerStatusTarget && (mode === 'preview' || devicePreference !== 'auto')" :to="isMobile && headerActionsTarget ? headerActionsTarget : headerStatusTarget">
      <span class="wb-hdr-group" :style="rootStyle">
        <button
          v-if="mode === 'preview'"
          type="button"
          class="wb-hdr-tag"
          title="当前处于玩家视角，点击退出"
          @click="mode = 'view'"
        >
          <span>玩家视角 · {{ DEVICE_NAMES[appliedDevice] }}</span>
          <NIcon size="12" aria-hidden="true"><X /></NIcon>
        </button>
        <button
          v-if="devicePreference !== 'auto'"
          type="button"
          class="wb-hdr-tag"
          title="已手动固定浏览布局，点击恢复自动选择"
          @click="setDevicePreference('auto')"
        >
          <span>{{ DEVICE_NAMES[appliedDevice] }}布局 · 手动</span>
          <NIcon size="12" aria-hidden="true"><X /></NIcon>
        </button>
      </span>
    </Teleport>

    <Teleport v-if="useHeaderIntegration && headerActionsTarget" :to="headerActionsTarget">
      <span class="wb-hdr-group" :style="rootStyle">
        <WorkbenchDesignMenu v-if="view" :key="channelId" :view="view" :mobile="isMobile" :busy="selecting"
          @select="selectDesign" @manage="enterDesign" @refresh="reload()" />
        <NTooltip v-if="!isMobile" placement="bottom">
          <template #trigger>
            <button type="button" class="wb-hdr-btn" aria-label="进入小剧场" @click="enterTheater">
              <NIcon size="16"><Movie /></NIcon>
            </button>
          </template>
          进入小剧场
        </NTooltip>
        <template v-if="canManage && !isMobile">
          <NTooltip placement="bottom">
            <template #trigger>
              <button
                type="button"
                class="wb-hdr-btn"
                :class="{ 'is-active': mode === 'preview' }"
                :aria-pressed="mode === 'preview'"
                :aria-label="mode === 'preview' ? '退出玩家视角' : '玩家视角'"
                @click="mode = mode === 'preview' ? 'view' : 'preview'"
              >
                <NIcon size="16"><Eye /></NIcon>
              </button>
            </template>
            {{ mode === 'preview' ? '退出玩家视角' : '玩家视角（模拟玩家所见）' }}
          </NTooltip>
          <NTooltip v-if="!isMobile" placement="bottom">
            <template #trigger>
              <button
                type="button"
                class="wb-hdr-btn wb-hdr-btn--pill"
                :disabled="!view"
                aria-label="设计布局"
                @click="enterDesign"
              >
                <NIcon size="15"><Pencil /></NIcon>
                <span class="wb-hdr-btn__label">设计</span>
              </button>
            </template>
            设计布局
          </NTooltip>
        </template>
        <NTooltip placement="bottom">
          <template #trigger>
            <button
              type="button"
              class="wb-hdr-btn"
              :aria-pressed="immersive"
              aria-label="沉浸模式"
              @click="setImmersive(true)"
            >
              <NIcon size="16"><Maximize /></NIcon>
            </button>
          </template>
          沉浸模式：隐藏导航与侧栏
        </NTooltip>
        <NDropdown trigger="click" :options="moreOptions" placement="bottom-end" @select="handleMore">
          <button type="button" class="wb-hdr-btn" aria-label="更多布局操作" title="更多">
            <NIcon size="16"><DotsVertical /></NIcon>
          </button>
        </NDropdown>
      </span>
    </Teleport>

    <header v-if="useDesignToolbar" class="wb-toolbar" data-sc-ui="workbench-toolbar">
      <span class="wb-toolbar__title">
        <NIcon aria-hidden="true"><LayoutGrid /></NIcon>
        <strong>{{ channel.name }}</strong>
        <span class="wb-toolbar__tag">设计中{{ dirty ? ' · 未保存' : '' }}</span>
      </span>

      <span class="wb-toolbar__group">
        <WorkbenchDesignMenu v-if="view" :key="channelId" :view="view" editing :busy="saving || selecting" :dirty="dirty"
          @select="selectDesign" @refresh="reload()" />
        <span class="wb-device-switch" role="radiogroup" aria-label="编辑目标">
          <NTooltip v-for="device in EDIT_DEVICES" :key="device">
            <template #trigger>
              <button
                type="button"
                role="radio"
                class="wb-device-switch__item"
                :class="{ 'is-active': editDevice === device }"
                :aria-checked="editDevice === device"
                :aria-label="`编辑${DEVICE_NAMES[device]}布局`"
                @click="switchEditDevice(device)"
              >
                <NIcon><DeviceDesktop v-if="device === 'desktop'" /><DeviceMobile v-else /></NIcon>
              </button>
            </template>
            编辑并预览{{ DEVICE_NAMES[device] }}布局（面板内容两端共享，未保存修改切换后保留）
          </NTooltip>
        </span>
        <NDropdown trigger="click" :options="addOptions" @select="addPanel">
          <NButton size="small" type="primary" secondary>
            <template #icon><NIcon><LayoutGridAdd /></NIcon></template>
            添加面板
          </NButton>
        </NDropdown>
        <NTooltip><template #trigger><NButton size="small" quaternary :disabled="!undoStack.length" aria-label="撤销" @click="undo"><template #icon><NIcon><ArrowBackUp /></NIcon></template></NButton></template>撤销</NTooltip>
        <NTooltip><template #trigger><NButton size="small" quaternary :disabled="!redoStack.length" aria-label="重做" @click="redo"><template #icon><NIcon><ArrowForwardUp /></NIcon></template></NButton></template>重做</NTooltip>
        <NTooltip v-if="editDevice === 'desktop'"><template #trigger><NButton size="small" quaternary aria-label="自动排列" @click="draft && applyDraft(autoArrangeWorkbench(draft))"><template #icon><NIcon><Wand /></NIcon></template></NButton></template>自动排列（紧凑填充空隙）</NTooltip>
        <NTooltip v-else><template #trigger><NButton size="small" quaternary aria-label="按桌面阅读顺序排列" @click="sortDraftByDesktopOrder"><template #icon><NIcon><SortAscendingNumbers /></NIcon></template></NButton></template>手机顺序按桌面阅读顺序（上→下、左→右）重排</NTooltip>
        <NButton size="small" quaternary @click="transferVisible = true">
          <template #icon><NIcon><Template /></NIcon></template>
          模板 / 导入导出
        </NButton>
        <NBadge v-if="Object.keys(designIssues).length" :value="Object.keys(designIssues).length" type="warning">
          <NButton size="small" quaternary @click="selectNextIssue">
            <template #icon><NIcon><Link /></NIcon></template>
            待绑定
          </NButton>
        </NBadge>
      </span>
      <span class="wb-toolbar__group">
        <NButton size="small" :disabled="saving || selecting" @click="cancelDesign">取消</NButton>
        <NButton size="small" type="primary" :loading="saving" :disabled="!dirty || selecting" @click="save">
          <template #icon><NIcon><DeviceFloppy /></NIcon></template>
          保存
        </NButton>
      </span>
    </header>

    <div
      v-if="useFloatingDock"
      class="wb-immersive-dock"
      :class="{ 'is-open': dockMenuVisible || mode === 'preview' || devicePreference !== 'auto' }"
      data-sc-ui="workbench-toolbar"
      role="toolbar"
      aria-label="工作台操作"
    >
      <WorkbenchDesignMenu v-if="view" :key="channelId" :view="view" :mobile="isMobile" :busy="selecting"
        @select="selectDesign" @manage="enterDesign" @refresh="reload()" />
      <button
        v-if="mode === 'preview'"
        type="button"
        class="wb-hdr-tag"
        title="当前处于玩家视角，点击退出"
        @click="mode = 'view'"
      >
        <span>玩家视角</span>
        <NIcon size="12" aria-hidden="true"><X /></NIcon>
      </button>
      <button
        v-if="devicePreference !== 'auto'"
        type="button"
        class="wb-hdr-tag"
        title="已手动固定浏览布局，点击恢复自动选择"
        @click="setDevicePreference('auto')"
      >
        <span>{{ DEVICE_NAMES[appliedDevice] }}</span>
        <NIcon size="12" aria-hidden="true"><X /></NIcon>
      </button>
      <template v-if="canManage && !isMobile">
        <NTooltip placement="bottom">
          <template #trigger>
            <button
              type="button"
              class="wb-hdr-btn"
              :class="{ 'is-active': mode === 'preview' }"
              :aria-pressed="mode === 'preview'"
              :aria-label="mode === 'preview' ? '退出玩家视角' : '玩家视角'"
              @click="mode = mode === 'preview' ? 'view' : 'preview'"
            >
              <NIcon size="15"><Eye /></NIcon>
            </button>
          </template>
          {{ mode === 'preview' ? '退出玩家视角' : '玩家视角' }}
        </NTooltip>
        <NTooltip v-if="!isMobile" placement="bottom">
          <template #trigger>
            <button type="button" class="wb-hdr-btn" :disabled="!view" aria-label="设计布局" @click="enterDesign">
              <NIcon size="15"><Pencil /></NIcon>
            </button>
          </template>
          设计布局
        </NTooltip>
      </template>
      <NTooltip v-if="immersive" placement="bottom">
        <template #trigger>
          <button
            type="button"
            class="wb-hdr-btn wb-hdr-btn--pill"
            aria-label="退出沉浸模式"
            @click="setImmersive(false)"
          >
            <NIcon size="15"><Minimize /></NIcon>
            <span>{{ isMobile ? '退出' : '退出沉浸' }}</span>
          </button>
        </template>
        退出沉浸（Esc）
      </NTooltip>
      <NDropdown v-model:show="dockMenuVisible" trigger="click" :options="moreOptions" placement="bottom-end" @select="handleMore">
        <button type="button" class="wb-hdr-btn" aria-label="更多布局操作" title="更多">
          <NIcon size="15"><DotsVertical /></NIcon>
        </button>
      </NDropdown>
    </div>

    <div v-if="spotlight && spotlightPanel && mode !== 'design'" class="wb-spotlight" data-sc-ui="workbench-spotlight" role="status">
      <NIcon aria-hidden="true"><Presentation /></NIcon>
      <span>GM 正在聚焦：<strong>{{ workbenchPanelTitle(spotlightPanel) }}</strong></span>
      <NButton v-if="spotlightActive" size="tiny" quaternary @click="dismissSpotlight">
        <template #icon><NIcon><ArrowsMinimize /></NIcon></template>
        退出聚焦
      </NButton>
      <NButton v-else size="tiny" quaternary @click="reopenSpotlight">
        <template #icon><NIcon><ArrowsMaximize /></NIcon></template>
        查看聚焦
      </NButton>
      <NButton v-if="canManage" size="tiny" type="primary" secondary :loading="presentationBusy" @click="clearSpotlight">
        <template #icon><NIcon><X /></NIcon></template>
        结束聚焦
      </NButton>
    </div>

    <NAlert v-if="mode === 'design' && recoverableDraft" type="info" :bordered="false" class="wb-notice">
      发现 {{ new Date(recoverableDraft.savedAt).toLocaleString() }} 暂存的未保存草稿。
      <NButton size="tiny" type="primary" secondary @click="recoverDraft">恢复</NButton>
      <NButton size="tiny" quaternary @click="discardRecoverableDraft">丢弃</NButton>
    </NAlert>
    <NAlert v-if="remoteNewer" type="warning" :bordered="false" class="wb-notice">
      其他管理员已把布局更新到版本 {{ view?.layoutRevision }}，保存时需要确认是否覆盖。
      <NButton size="tiny" quaternary @click="loadLatestIntoDraft">载入最新</NButton>
    </NAlert>

    <NAlert v-if="error && displayLayout" type="warning" :bordered="false" class="wb-notice">
      {{ error }} <NButton size="tiny" @click="reload()">重试</NButton>
    </NAlert>
    <div :key="designScope" class="wb-stage" :inert="selecting || saving">
      <div v-if="loading && !displayLayout" class="wb-state"><NSpin size="small" /> 正在加载布局…</div>
      <div v-else-if="error && !displayLayout" class="wb-state" role="alert">
        <p>{{ error }}</p>
        <NButton size="small" @click="reload()">重试</NButton>
      </div>

      <template v-else-if="displayLayout && mode === 'design'">
        <div class="wb-design-shell">
          <div v-if="editDevice === 'mobile'" class="wb-scroll wb-scroll--preview">
            <WorkbenchMobilePreview
              :layout="displayLayout"
              :selected-id="selectedPanelId"
              :issues="designIssues"
              :context="sourceContext"
              :hidden-ids="draftHiddenIds"
              @select="id => (selectedPanelId = id)"
            />
          </div>
          <div v-else class="wb-scroll wb-scroll--canvas">
            <div v-if="mobileOnlyDraftPanels.length" class="wb-design-extra" aria-label="仅手机显示的面板">
              <NIcon aria-hidden="true"><DeviceMobile /></NIcon>
              <span>仅手机：</span>
              <button
                v-for="panel in mobileOnlyDraftPanels"
                :key="panel.id"
                type="button"
                class="wb-design-extra__chip"
                :class="{ 'is-selected': panel.id === selectedPanelId }"
                @click="selectedPanelId = panel.id"
              >
                {{ workbenchPanelTitle(panel) }}
              </button>
            </div>
            <WorkbenchDesignCanvas
              :layout="displayLayout"
              :selected-id="selectedPanelId"
              :issues="designIssues"
              @select="id => (selectedPanelId = id)"
              @change="applyDraft"
              @rejected="text => message.warning(text)"
              @remove="removePanel"
            />
          </div>
          <WorkbenchInspector
            class="wb-design-shell__inspector"
            :layout="displayLayout"
            :panel-id="selectedPanelId"
            :device="editDevice"
            :world-id="worldId"
            :channel-id="channelId"
            :channel-options="channelOptions"
            @change="applyDraft"
            @rejected="text => message.warning(text)"
            @duplicate="duplicatePanel"
            @remove="removePanel"
            @select="id => (selectedPanelId = id)"
          />
        </div>
      </template>

      <template v-else-if="displayLayout">
        <div v-if="!panels.length" class="wb-state">
          <NEmpty :description="canManage ? '这个布局还没有面板' : 'GM 尚未配置布局，或当前没有对你显示的面板'">
            <template #extra>
              <span class="wb-state__actions">
                <template v-if="canManage && !isMobile">
                  <NButton size="small" type="primary" @click="enterDesign(); transferVisible = true">选择预设</NButton>
                  <NButton size="small" @click="enterDesign">开始设计</NButton>
                </template>
              </span>
            </template>
          </NEmpty>
        </div>
        <template v-else>
          <div class="wb-scroll" :class="{ 'is-focused': !!focusedPanelId, 'is-grid': layoutVariant === 'grid', 'is-stack': layoutVariant === 'stack', 'is-tabs': layoutVariant === 'tabs', 'is-flush': isFlushLayout }">
            <div class="wb-grid" :class="`wb-grid--${layoutVariant}`" :style="gridStyle">
              <WorkbenchPanelView
                v-for="panel in panels"
                v-show="panelDisplayed(panel)"
                :key="panel.id"
                class="sc-workbench-panel"
                :class="{ 'is-covered': !!focusedPanelId && focusedPanelId !== panel.id && layoutVariant === 'grid' }"
                :style="panelStyle(panel)"
                :data-sc-mobile-size="panel.mobileSize || 'medium'"
                :panel="panel"
                :show-frameless-actions="showFramelessActions"
                :minimal-actions-placement="minimalActionsPlacement"
                :title="workbenchPanelTitle(panel)"
                :resolved="resolvedSources[panel.id]"
                :collapsed="localView.collapsed.includes(panel.id) && layoutVariant !== 'tabs'"
                :focused="focusedPanelId === panel.id"
                :spotlighted="spotlight?.panelId === panel.id"
                :popped-out="poppedState(panel)"
                :can-manage="canManage && mode === 'view'"
                :hidden-for-players="panelHiddenForPlayers(panel)"
                :missing-channel="isChannelMissing(panel)"
                :mounted="panelMounted(panel)"
                :toolbar-pref="localView.toolbarPrefs?.[panel.id]"
                @toggle-collapse="toggleCollapse(panel)"
                @toggle-focus="toggleFocus(panel)"
                @popout="transient => popoutPanel(panel, transient)"
                @take-back="takeBackPanel(panel)"
                @open-window="openPanelWindow(panel)"
                @toggle-visibility="toggleVisibility(panel)"
                @spotlight="spotlightToAll(panel)"
                @update-toolbar-pref="pref => updatePanelToolbarPref(panel, pref)"
              />
            </div>
            <div v-if="deviceEmpty" class="wb-state wb-state--overlay">
              <NEmpty :description="`${DEVICE_NAMES[appliedDevice]}布局中没有面板`">
                <template #extra>
                  <NButton size="small" @click="setDevicePreference(appliedDevice === 'mobile' ? 'desktop' : 'mobile')">
                    改用{{ appliedDevice === 'mobile' ? '桌面' : '手机' }}布局
                  </NButton>
                </template>
              </NEmpty>
            </div>
          </div>
          <nav v-if="layoutVariant === 'tabs' && devicePanels.length > 1" class="wb-tabs" aria-label="面板">
            <button
              v-for="panel in devicePanels"
              :key="panel.id"
              type="button"
              class="wb-tabs__item"
              :class="{ 'is-active': panel.id === mobileActiveId }"
              :aria-current="panel.id === mobileActiveId ? 'page' : undefined"
              @click="selectMobilePanel(panel.id)"
            >
              {{ workbenchPanelTitle(panel) }}
            </button>
          </nav>
        </template>
      </template>
    </div>

    <TheaterFloatingHost
      v-if="designScope"
      :key="designScope"
      :workbench-scope="designScope"
      ref="floatingHostRef"
      host-mode="workbench"
      :world-id="worldId"
      :channel-id="channelId"
      :dock-minimized-characters="isMobile"
      :visible="visible !== false"
      @windows-change="summaries => (floatingSummaries = summaries)"
    />
    <WorkbenchTransferModal
      v-model:show="transferVisible"
      :layout="draft || view?.layout || { version: 1, grid: { columns: 24, rows: 12, gap: 8 }, settings: {}, panels: [] }"
      :world-id="worldId"
      :channel-id="channelId"
      :channel-name="channel.name || ''"
      :can-import="canManage && !isMobile"
      @apply="applyTransfer"
    />
  </div>
</template>

<style scoped>
.sc-workbench-root { position: relative; display: flex; height: 100%; min-height: 0; flex-direction: column; color: var(--sc-text-primary, inherit); background: var(--sc-workbench-canvas-bg, var(--sc-bg-page, var(--sc-bg-surface))); }
.wb-toolbar { display: flex; flex: none; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 6px 12px; min-height: 44px; padding: 4px 12px; border-bottom: 1px solid var(--sc-border-mute, rgba(127, 127, 127, .2)); background: color-mix(in srgb, var(--sc-workbench-toolbar-bg, var(--sc-bg-header, var(--sc-bg-surface))) 92%, transparent); backdrop-filter: blur(10px); -webkit-backdrop-filter: blur(10px); }
.wb-toolbar__title { display: inline-flex; min-width: 0; align-items: center; gap: 6px; }
.wb-toolbar__title strong { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.wb-toolbar__tag { padding: 1px 8px; border-radius: 999px; color: var(--sc-workbench-accent, var(--primary-color, #3b82f6)); background: color-mix(in srgb, var(--sc-workbench-accent, var(--primary-color, #3b82f6)) 12%, transparent); font-size: 12px; white-space: nowrap; }
.wb-toolbar__group { display: inline-flex; flex-wrap: wrap; align-items: center; gap: 4px; }
.wb-hdr-group { display: inline-flex; align-items: center; gap: 0.25rem; }
.wb-hdr-tag { display: inline-flex; align-items: center; gap: 3px; height: 22px; padding: 0 8px; border: 1px solid color-mix(in srgb, var(--sc-workbench-accent, var(--primary-color, #3b82f6)) 32%, transparent); border-radius: 999px; color: var(--sc-workbench-accent, var(--primary-color, #3b82f6)); background: color-mix(in srgb, var(--sc-workbench-accent, var(--primary-color, #3b82f6)) 12%, transparent); font-size: 11px; font-weight: 600; line-height: 1; white-space: nowrap; cursor: pointer; transition: background-color .15s ease, border-color .15s ease; }
.wb-hdr-tag:hover, .wb-hdr-tag:focus-visible { background: color-mix(in srgb, var(--sc-workbench-accent, var(--primary-color, #3b82f6)) 20%, transparent); border-color: color-mix(in srgb, var(--sc-workbench-accent, var(--primary-color, #3b82f6)) 50%, transparent); outline: none; }
.wb-hdr-btn { display: inline-flex; align-items: center; justify-content: center; gap: 4px; width: 30px; height: 30px; padding: 0; border: 1px solid transparent; border-radius: 999px; color: var(--sc-text-secondary, inherit); background: transparent; font-size: 12px; font-weight: 500; line-height: 1; cursor: pointer; transition: color .15s ease, background-color .15s ease, border-color .15s ease, transform .15s ease; }
.wb-hdr-btn:hover, .wb-hdr-btn:focus-visible { color: var(--sc-workbench-accent, #0ea5e9); background: color-mix(in srgb, var(--sc-workbench-accent, #0ea5e9) 12%, transparent); outline: none; }
.wb-hdr-btn:disabled { opacity: .45; cursor: not-allowed; }
.wb-hdr-btn.is-active { color: var(--sc-workbench-accent, #0369a1); border-color: color-mix(in srgb, var(--sc-workbench-accent, #0ea5e9) 38%, transparent); background: color-mix(in srgb, var(--sc-workbench-accent, #0ea5e9) 18%, transparent); }
.wb-hdr-btn--pill { width: auto; height: 28px; padding: 0 9px; border-color: color-mix(in srgb, var(--sc-border-mute, rgba(127, 127, 127, .35)) 85%, transparent); color: var(--sc-text-primary, inherit); background: color-mix(in srgb, var(--sc-bg-surface, #fff) 45%, transparent); }
.wb-hdr-btn--pill:hover, .wb-hdr-btn--pill:focus-visible { border-color: color-mix(in srgb, var(--sc-workbench-accent, #0ea5e9) 45%, transparent); background: color-mix(in srgb, var(--sc-workbench-accent, #0ea5e9) 14%, transparent); }
.wb-immersive-dock { position: absolute; top: 8px; right: 10px; z-index: 20; display: inline-flex; align-items: center; gap: 2px; padding: 3px 5px; border: 1px solid color-mix(in srgb, var(--sc-border-mute, rgba(127, 127, 127, .3)) 85%, transparent); border-radius: 999px; background: color-mix(in srgb, var(--sc-workbench-toolbar-bg, var(--sc-bg-header, var(--sc-bg-surface, #fff))) 78%, transparent); box-shadow: 0 4px 16px rgba(0, 0, 0, .14); backdrop-filter: blur(12px) saturate(1.2); -webkit-backdrop-filter: blur(12px) saturate(1.2); opacity: .44; transition: opacity .18s ease, box-shadow .18s ease; }
.wb-immersive-dock:hover, .wb-immersive-dock:focus-within, .wb-immersive-dock.is-open { opacity: 1; box-shadow: 0 6px 20px rgba(0, 0, 0, .2); }
.wb-spotlight { display: flex; flex: none; flex-wrap: wrap; align-items: center; gap: 6px; padding: 3px 10px; border-bottom: 1px solid color-mix(in srgb, var(--sc-workbench-accent, var(--primary-color, #3b82f6)) 30%, transparent); color: var(--sc-text-primary, inherit); background: color-mix(in srgb, var(--sc-workbench-accent, var(--primary-color, #3b82f6)) 10%, var(--sc-bg-surface, transparent)); font-size: 12px; }
.wb-spotlight > :deep(.n-icon) { color: var(--sc-workbench-accent, var(--primary-color, #3b82f6)); }
.wb-notice { flex: none; border-radius: 0; }
.wb-notice :deep(.n-button) { margin-left: 6px; }
.wb-stage { position: relative; display: flex; flex: 1; min-height: 0; flex-direction: column; }
@media (prefers-reduced-motion: no-preference) {
  .wb-stage { animation: wb-enter .14s ease-out; }
  @keyframes wb-enter { from { opacity: .55; } to { opacity: 1; } }
}
.wb-scroll { position: relative; flex: 1; min-height: 0; padding: var(--sc-workbench-padding, 4px); overflow: auto; scrollbar-width: none; -ms-overflow-style: none; }
.wb-grid:has(.wb-panel.is-bleeding) { overflow: clip; overflow-clip-margin: 8px; }
.wb-scroll::-webkit-scrollbar { width: 0; height: 0; display: none; }
.wb-scroll.is-flush { padding: 0; }
.sc-workbench-root[data-sc-minimal-actions-placement='outside'] .wb-scroll { padding: max(var(--sc-workbench-padding, 8px), 8px); }
.wb-scroll.is-focused,
.wb-scroll.is-grid,
.wb-scroll.is-tabs { overflow: hidden; }
.wb-grid--grid { display: grid; height: 100%; min-height: 0; }
.wb-grid--tabs { height: 100%; }
.wb-grid--tabs > .sc-workbench-panel { height: 100%; }
/* 纵向堆叠：高度相对工作台可视区（cqh），旧浏览器回退到 vh。 */
.wb-scroll.is-stack { container-type: size; }
.wb-grid--stack { display: flex; flex-direction: column; gap: 6px; }
.wb-grid--stack > .sc-workbench-panel { height: max(60vh, 320px); height: max(60cqh, 320px); flex: none; }
.wb-grid--stack > .sc-workbench-panel[data-sc-mobile-size='compact'] { height: max(36vh, 200px); height: max(36cqh, 200px); }
.wb-grid--stack > .sc-workbench-panel[data-sc-mobile-size='tall'] { height: max(80vh, 420px); height: max(85cqh, 360px); }
.wb-grid--stack > .sc-workbench-panel[data-sc-mobile-size='fill'],
.wb-grid--stack > .sc-workbench-panel.is-focused { height: 80vh; height: 100cqh; }
.wb-grid--stack > .sc-workbench-panel.is-collapsed { height: auto; }
.sc-workbench-panel.is-covered { visibility: hidden; }
/* 手机标签栏在底部，便于单手切换；触控目标不小于 40px，并避开系统手势区。 */
.wb-tabs { display: flex; flex: none; gap: 4px; padding: 6px 8px max(6px, env(safe-area-inset-bottom)); overflow-x: auto; border-top: 1px solid var(--sc-border-mute, rgba(127, 127, 127, .2)); background: var(--sc-workbench-toolbar-bg, var(--sc-bg-header, var(--sc-bg-surface))); scrollbar-width: none; overscroll-behavior-x: contain; }
.wb-tabs::-webkit-scrollbar { display: none; }
.wb-tabs__item { flex: none; min-height: 40px; max-width: 45vw; padding: 0 14px; overflow: hidden; border: 1px solid transparent; border-radius: 12px; color: var(--sc-text-secondary, inherit); background: transparent; font-size: 14px; text-overflow: ellipsis; white-space: nowrap; cursor: pointer; touch-action: manipulation; }
.wb-tabs__item.is-active { border-color: var(--sc-workbench-accent, var(--primary-color, #3b82f6)); color: var(--sc-text-primary, inherit); background: color-mix(in srgb, var(--sc-workbench-accent, var(--primary-color, #3b82f6)) 12%, var(--sc-bg-surface, transparent)); font-weight: 600; }
.wb-state { display: flex; flex: 1; flex-direction: column; align-items: center; justify-content: center; gap: 10px; padding: 24px; color: var(--sc-text-secondary, #888); text-align: center; }
.wb-state p { margin: 0; }
.wb-state__actions { display: inline-flex; flex-wrap: wrap; justify-content: center; gap: 8px; }
.wb-state--overlay { position: absolute; inset: 0; }
.wb-device-switch { display: inline-flex; padding: 2px; margin-right: 4px; border: 1px solid var(--sc-border-mute, rgba(127, 127, 127, .25)); border-radius: 8px; }
.wb-device-switch__item { display: inline-grid; width: 28px; height: 24px; padding: 0; place-items: center; border: 0; border-radius: 6px; color: var(--sc-text-secondary, inherit); background: transparent; cursor: pointer; }
.wb-device-switch__item.is-active { color: var(--sc-workbench-accent, var(--primary-color, #3b82f6)); background: color-mix(in srgb, var(--sc-workbench-accent, var(--primary-color, #3b82f6)) 14%, transparent); }
.wb-scroll--canvas { display: flex; flex-direction: column; gap: 8px; }
.wb-scroll--canvas > .wb-design { flex: 1; }
.wb-scroll--preview { overflow: auto; }
.wb-design-extra { display: flex; flex: none; flex-wrap: wrap; align-items: center; gap: 4px; color: var(--sc-text-secondary, #888); font-size: 12px; }
.wb-design-extra__chip { padding: 2px 10px; border: 1px dashed var(--sc-border-strong, rgba(127, 127, 127, .45)); border-radius: 999px; color: var(--sc-text-primary, inherit); background: var(--sc-bg-surface, transparent); font-size: 12px; cursor: pointer; }
.wb-design-extra__chip.is-selected { border-style: solid; border-color: var(--sc-workbench-accent, var(--primary-color, #3b82f6)); }
.wb-design-shell { display: grid; flex: 1; min-height: 0; grid-template-columns: minmax(0, 1fr) minmax(260px, 320px); }
.wb-design-shell > .wb-scroll { min-height: 0; }

/* 布局级面板风格；全部基于 --sc-* 令牌，日间 / 夜间自动适配。 */
.sc-workbench-root[data-sc-workbench-flush='true'] :deep(.wb-panel) { border-radius: 0; }
.sc-workbench-root[data-sc-workbench-flush='true'] :deep(.wb-panel:not(.is-minimal)) { box-shadow: none; }
.sc-workbench-root[data-sc-panel-style='flat'] :deep(.wb-panel:not(.is-minimal)) { border-color: transparent; border-radius: var(--sc-workbench-panel-radius, 4px); box-shadow: none; }
.sc-workbench-root[data-sc-panel-style='outlined'] :deep(.wb-panel:not(.is-minimal, .is-transparent)) { border-color: var(--sc-border-strong, rgba(127, 127, 127, .45)); box-shadow: none; }
.sc-workbench-root[data-sc-panel-style='outlined'] :deep(.wb-panel:not(.is-minimal) .wb-panel__header) { background: transparent; }
.sc-workbench-root[data-sc-panel-style='glass'] :deep(.wb-panel:not(.is-minimal, .is-transparent)) { border-color: color-mix(in srgb, var(--sc-border-mute, #888) 60%, transparent); background: color-mix(in srgb, var(--sc-bg-surface, #fff) 72%, transparent); backdrop-filter: blur(12px) saturate(1.2); -webkit-backdrop-filter: blur(12px) saturate(1.2); }
.sc-workbench-root[data-sc-panel-style='glass'] :deep(.wb-panel:not(.is-minimal) .wb-panel__header) { background: transparent; }

@media (hover: none) {
  .wb-immersive-dock { opacity: 1; }
}
@media (max-width: 899px) {
  .wb-hdr-group .wb-hdr-btn--pill { width: 30px; padding: 0; border-color: transparent; background: transparent; }
  .wb-hdr-btn__label { display: none; }
}
@media (max-width: 699px) {
  .wb-immersive-dock { opacity: 1; max-width: calc(100% - 20px); }
  .wb-immersive-dock .wb-hdr-btn--pill { flex: none; min-height: 36px; }
  .wb-hdr-group .wb-hdr-btn { min-width: 40px; min-height: 40px; }
  .wb-toolbar { padding: 4px 8px; }
  .wb-scroll { padding: var(--sc-workbench-padding, 4px); }
  .wb-scroll.is-flush { padding: 0; }
  .wb-hdr-tag { max-width: 112px; overflow: hidden; text-overflow: ellipsis; }
}
@media (prefers-reduced-motion: reduce) {
  .wb-immersive-dock, .wb-hdr-btn, .wb-hdr-tag { transition: none; }
}
</style>
