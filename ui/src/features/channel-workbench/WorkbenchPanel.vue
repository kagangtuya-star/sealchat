<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { NButton, NDropdown, NIcon, NTooltip, type DropdownOption } from 'naive-ui'
import {
  AlertTriangle,
  ArrowBackUp,
  ArrowsMaximize,
  ArrowsMinimize,
  ChevronDown,
  ChevronUp,
  DotsVertical,
  ExternalLink,
  Eye,
  EyeOff,
  Focus2,
  GripHorizontal,
  GripVertical,
  Link,
  Presentation,
  AppWindow,
} from '@vicons/tabler'
import { AppsOutline } from '@vicons/ionicons5'
import { WORKBENCH_WEB_SANDBOX, workbenchSourceTypeLabel, type WorkbenchResolvedSource } from './sources'
import type { WorkbenchPanel } from './types'
import type { WorkbenchMinimalToolbarOrientation, WorkbenchPanelToolbarPref } from './viewState'
import WebPresentationViewport from '../web-presentation/WebPresentationViewport.vue'
import { resolveWebPresentation } from '../web-presentation/webPresentation'
import { workbenchPanelPresentable } from './layout'

// 单个面板：内容 iframe + 个人操作。iframe 在折叠、展开、聚焦时保持同一元素不重载；
// 弹出到浮窗时卸载，避免同一资源同时运行两个 SealChat 运行时。

const props = defineProps<{
  panel: WorkbenchPanel
  showFramelessActions?: boolean
  minimalActionsPlacement: 'inside' | 'outside'
  title: string
  resolved: WorkbenchResolvedSource
  collapsed: boolean
  focused: boolean
  spotlighted: boolean
  poppedOut: 'transient' | 'pinned' | null
  canManage: boolean
  hiddenForPlayers: boolean
  missingChannel: boolean
  /** 移动端标签模式中未激活的面板保持挂载但不显示；首次激活前不加载 iframe。 */
  mounted: boolean
  toolbarPref?: WorkbenchPanelToolbarPref
}>()

const emit = defineEmits<{
  'toggle-collapse': []
  'toggle-focus': []
  popout: [transient: boolean]
  'take-back': []
  'open-window': []
  'toggle-visibility': []
  spotlight: []
  'update-toolbar-pref': [pref: WorkbenchPanelToolbarPref]
}>()

const WEB_LOAD_TIMEOUT = 9000
const TOOLBAR_HOVER_LEAVE_DELAY = 160
const TOOLBAR_DRAG_MARGIN = 4
const HOTZONE_WIDTH = 26
const HOTZONE_HEIGHT = 22
const panelRef = ref<HTMLElement | null>(null)
const headerRef = ref<HTMLElement | null>(null)
const frameRef = ref<HTMLIFrameElement | null>(null)
const loaded = ref(false)
const loadTimedOut = ref(false)
const menuVisible = ref(false)
const actionsHovered = ref(false)
const dragEnabled = ref(false)
const isDragging = ref(false)
const dragPreviewPos = ref<{ left: number; top: number } | null>(null)
const panelSize = ref({ width: 0, height: 0 })
const headerSize = ref({ width: 0, height: 0 })
let loadTimer: number | null = null
let hoverLeaveTimer: number | null = null
let resizeObserver: ResizeObserver | null = null

type DragSession = {
  pointerId: number
  panelRect: DOMRect
  headerWidth: number
  headerHeight: number
  offsetX: number
  offsetY: number
  startLeft: number
  startTop: number
  currentLeft: number
  currentTop: number
  moved: boolean
}
let dragSession: DragSession | null = null

// 非网页面板兼容旧布局中的 frameless，仍保留极简操作入口。
const isFrameless = computed(() => props.panel.chrome === 'frameless' && workbenchPanelPresentable(props.panel))
const isMinimal = computed(() => props.panel.chrome === 'minimal' || props.panel.chrome === 'frameless')
const look = computed(() => resolveWebPresentation(workbenchPanelPresentable(props.panel) ? props.panel.presentation : null))
const isMinimalFloating = computed(() => isMinimal.value && !props.collapsed)
const toolbarOrientation = computed<WorkbenchMinimalToolbarOrientation>(() => (
  props.toolbarPref?.orientation === 'vertical' ? 'vertical' : 'horizontal'
))
const isVerticalToolbar = computed(() => isMinimalFloating.value && toolbarOrientation.value === 'vertical')
const customPosition = computed(() => (isMinimalFloating.value ? props.toolbarPref?.position : undefined))
const hasCustomPosition = computed(() => !!customPosition.value)
const headerFocused = ref(false)
const actionsVisible = computed(() => {
  if (!isMinimal.value) return true
  return (
    props.collapsed
    || (isFrameless.value && !!props.showFramelessActions)
    || actionsHovered.value
    || headerFocused.value
    || menuVisible.value
    || (isMinimalFloating.value && (dragEnabled.value || isDragging.value))
  )
})

const clamp = (value: number, min: number, max: number) => Math.min(max, Math.max(min, value))
const clamp01 = (value: number) => Math.min(1, Math.max(0, value))

const measureBoxes = () => {
  if (panelRef.value) {
    panelSize.value = {
      width: panelRef.value.clientWidth,
      height: panelRef.value.clientHeight,
    }
  }
  if (headerRef.value) {
    headerSize.value = {
      width: headerRef.value.offsetWidth,
      height: headerRef.value.offsetHeight,
    }
  }
}

const resolvedToolbarCoords = computed(() => {
  if (!isMinimalFloating.value) return null
  if (dragPreviewPos.value) return dragPreviewPos.value
  const pos = customPosition.value
  if (!pos || panelSize.value.width <= 0 || headerSize.value.width <= 0) return null
  const travelX = Math.max(0, panelSize.value.width - headerSize.value.width - TOOLBAR_DRAG_MARGIN * 2)
  const travelY = Math.max(0, panelSize.value.height - headerSize.value.height - TOOLBAR_DRAG_MARGIN * 2)
  return {
    left: Math.round(TOOLBAR_DRAG_MARGIN + pos.rx * travelX),
    top: Math.round(TOOLBAR_DRAG_MARGIN + pos.ry * travelY),
  }
})

const headerStyle = computed(() => {
  const coords = resolvedToolbarCoords.value
  if (!coords) return undefined
  return {
    left: `${coords.left}px`,
    top: `${coords.top}px`,
    right: 'auto',
  }
})

const hotzoneStyle = computed(() => {
  const coords = resolvedToolbarCoords.value
  const pos = customPosition.value
  if (!coords || !pos || panelSize.value.width <= 0 || headerSize.value.width <= 0) return undefined
  const anchorRight = pos.rx >= 0.5
  const anchorBottom = pos.ry >= 0.5
  const left = anchorRight
    ? Math.max(0, coords.left + headerSize.value.width - HOTZONE_WIDTH)
    : coords.left
  const top = anchorBottom
    ? Math.max(0, coords.top + headerSize.value.height - HOTZONE_HEIGHT)
    : coords.top
  return {
    left: `${left}px`,
    top: `${top}px`,
    right: 'auto',
  }
})

const dropdownPlacement = computed(() => {
  if (isMinimalFloating.value && customPosition.value) {
    const { rx, ry } = customPosition.value
    if (isVerticalToolbar.value) {
      return rx < 0.5
        ? (ry > 0.65 ? 'right-end' : 'right-start')
        : (ry > 0.65 ? 'left-end' : 'left-start')
    }
    return ry > 0.65
      ? (rx < 0.5 ? 'top-start' : 'top-end')
      : (rx < 0.5 ? 'bottom-start' : 'bottom-end')
  }
  return isVerticalToolbar.value ? 'left-start' : 'bottom-end'
})

const clearHoverLeaveTimer = () => {
  if (hoverLeaveTimer !== null) {
    window.clearTimeout(hoverLeaveTimer)
    hoverLeaveTimer = null
  }
}

const handleHotzoneEnter = () => {
  if (!isMinimalFloating.value) return
  clearHoverLeaveTimer()
  actionsHovered.value = true
}

const handleHotzoneLeave = () => {
  if (!isMinimalFloating.value || isDragging.value) return
  clearHoverLeaveTimer()
  hoverLeaveTimer = window.setTimeout(() => {
    actionsHovered.value = false
    hoverLeaveTimer = null
  }, TOOLBAR_HOVER_LEAVE_DELAY)
}

const handleHeaderFocusIn = () => {
  headerFocused.value = true
}

const handleHeaderFocusOut = (event: FocusEvent) => {
  const next = event.relatedTarget as Node | null
  if (next && headerRef.value?.contains(next)) return
  headerFocused.value = false
}

const emitToolbarPref = (patch: { orientation?: WorkbenchMinimalToolbarOrientation; position?: WorkbenchPanelToolbarPref['position'] }) => {
  emit('update-toolbar-pref', {
    ...(patch.orientation === 'vertical' ? { orientation: 'vertical' } : {}),
    ...(patch.position ? { position: patch.position } : {}),
  })
}

const detachDragListeners = () => {
  window.removeEventListener('pointermove', handleDragMove)
  window.removeEventListener('pointerup', handleDragEnd)
  window.removeEventListener('pointercancel', handleDragCancel)
}

const finishDragSession = () => {
  const active = dragSession
  dragSession = null
  isDragging.value = false
  dragPreviewPos.value = null
  detachDragListeners()
  if (active) {
    try {
      if (headerRef.value?.hasPointerCapture?.(active.pointerId)) {
        headerRef.value.releasePointerCapture(active.pointerId)
      }
    } catch {
      // 忽略已释放或不可用的 pointer capture。
    }
  }
}

function handleDragMove(event: PointerEvent) {
  const active = dragSession
  if (!active || event.pointerId !== active.pointerId) return
  const maxLeft = Math.max(TOOLBAR_DRAG_MARGIN, active.panelRect.width - active.headerWidth - TOOLBAR_DRAG_MARGIN)
  const maxTop = Math.max(TOOLBAR_DRAG_MARGIN, active.panelRect.height - active.headerHeight - TOOLBAR_DRAG_MARGIN)
  const nextLeft = Math.round(clamp(event.clientX - active.panelRect.left - active.offsetX, TOOLBAR_DRAG_MARGIN, maxLeft))
  const nextTop = Math.round(clamp(event.clientY - active.panelRect.top - active.offsetY, TOOLBAR_DRAG_MARGIN, maxTop))
  if (Math.abs(nextLeft - active.startLeft) >= 2 || Math.abs(nextTop - active.startTop) >= 2) {
    active.moved = true
  }
  active.currentLeft = nextLeft
  active.currentTop = nextTop
  dragPreviewPos.value = { left: nextLeft, top: nextTop }
}

function handleDragEnd(event: PointerEvent) {
  const active = dragSession
  if (!active || event.pointerId !== active.pointerId) return
  if (active.moved) {
    const travelX = Math.max(0, active.panelRect.width - active.headerWidth - TOOLBAR_DRAG_MARGIN * 2)
    const travelY = Math.max(0, active.panelRect.height - active.headerHeight - TOOLBAR_DRAG_MARGIN * 2)
    const rx = travelX > 0 ? clamp01((active.currentLeft - TOOLBAR_DRAG_MARGIN) / travelX) : 1
    const ry = travelY > 0 ? clamp01((active.currentTop - TOOLBAR_DRAG_MARGIN) / travelY) : 0
    emitToolbarPref({
      orientation: toolbarOrientation.value,
      position: { rx, ry },
    })
  }
  finishDragSession()
}

function handleDragCancel(event: PointerEvent) {
  if (!dragSession || event.pointerId !== dragSession.pointerId) return
  finishDragSession()
}

const startToolbarDrag = (event: PointerEvent) => {
  if (!isMinimalFloating.value || !dragEnabled.value) return
  if (event.pointerType === 'mouse' && event.button !== 0) return
  const target = event.target as HTMLElement | null
  if (target?.closest('button')) return
  const panelEl = panelRef.value
  const headerEl = headerRef.value
  if (!panelEl || !headerEl) return
  event.preventDefault()
  clearHoverLeaveTimer()
  const panelRect = panelEl.getBoundingClientRect()
  const headerRect = headerEl.getBoundingClientRect()
  const startLeft = headerRect.left - panelRect.left
  const startTop = headerRect.top - panelRect.top
  dragSession = {
    pointerId: event.pointerId,
    panelRect,
    headerWidth: headerRect.width,
    headerHeight: headerRect.height,
    offsetX: event.clientX - headerRect.left,
    offsetY: event.clientY - headerRect.top,
    startLeft,
    startTop,
    currentLeft: startLeft,
    currentTop: startTop,
    moved: false,
  }
  isDragging.value = true
  dragPreviewPos.value = { left: Math.round(startLeft), top: Math.round(startTop) }
  try {
    headerEl.setPointerCapture?.(event.pointerId)
  } catch {
    // 忽略不支持 pointer capture 的环境。
  }
  window.addEventListener('pointermove', handleDragMove)
  window.addEventListener('pointerup', handleDragEnd)
  window.addEventListener('pointercancel', handleDragCancel)
}

watch(isMinimalFloating, (floating) => {
  if (!floating) {
    clearHoverLeaveTimer()
    actionsHovered.value = false
    dragEnabled.value = false
    finishDragSession()
  }
  void nextTick(measureBoxes)
})

watch([isVerticalToolbar, dragEnabled], () => {
  void nextTick(measureBoxes)
})

onMounted(() => {
  measureBoxes()
  if (typeof ResizeObserver !== 'undefined') {
    resizeObserver = new ResizeObserver(measureBoxes)
    if (panelRef.value) resizeObserver.observe(panelRef.value)
    if (headerRef.value) resizeObserver.observe(headerRef.value)
  }
})

const frameUrl = computed(() => {
  const resolved = props.resolved
  if (resolved.kind === 'web' && resolved.display === 'link') return ''
  return 'url' in resolved ? resolved.url : ''
})
const showFrame = computed(() => props.mounted && !props.poppedOut && !props.missingChannel && !!frameUrl.value)
const isWeb = computed(() => props.resolved.kind === 'web')
const isTransparent = computed(() => showFrame.value && look.value.background === 'transparent')
const isDisplay = computed(() => showFrame.value && look.value.interaction === 'display')
const isBleeding = computed(() => showFrame.value && look.value.bleedPercent > 0)
const canPopout = computed(() => props.resolved.kind === 'surface' || props.resolved.kind === 'chat' || (props.resolved.kind === 'web' && props.resolved.display !== 'link'))
const canOpenWindow = computed(() => props.resolved.kind !== 'unbound' && props.resolved.kind !== 'invalid' && !props.missingChannel)
const state = computed(() => {
  if (props.poppedOut) return 'popped'
  if (props.missingChannel || props.resolved.kind === 'invalid') return 'error'
  if (props.resolved.kind === 'unbound') return 'unbound'
  if (props.collapsed) return 'collapsed'
  return props.focused ? 'focused' : 'ready'
})

const clearLoadTimer = () => {
  if (loadTimer !== null) {
    window.clearTimeout(loadTimer)
    loadTimer = null
  }
}

watch([showFrame, frameUrl], ([visible]) => {
  clearLoadTimer()
  loaded.value = false
  loadTimedOut.value = false
  // 外部网站可能以 X-Frame-Options / CSP 拒绝嵌入，浏览器不会告知父页面；超时后给出新窗口打开的提示。
  if (visible && isWeb.value) loadTimer = window.setTimeout(() => { loadTimedOut.value = !loaded.value }, WEB_LOAD_TIMEOUT)
}, { immediate: true })

const handleLoad = () => {
  loaded.value = true
  loadTimedOut.value = false
  clearLoadTimer()
}

onBeforeUnmount(() => {
  clearLoadTimer()
  clearHoverLeaveTimer()
  finishDragSession()
  resizeObserver?.disconnect()
  resizeObserver = null
})

const toggleChatRibbon = () => {
  frameRef.value?.contentWindow?.postMessage({ type: 'sealchat.embed.toggleActionRibbon' }, window.location.origin)
}

const menuOptions = computed<DropdownOption[]>(() => {
  const options: DropdownOption[] = []
  if (canPopout.value && !props.poppedOut) {
    options.push({ key: 'popout-transient', label: '临时弹出（刷新后关闭）' })
    options.push({ key: 'popout-pinned', label: '固定弹出（刷新后保留）' })
  }
  if (props.poppedOut) options.push({ key: 'take-back', label: '收回到布局' })
  if (canOpenWindow.value) options.push({ key: 'open-window', label: '在新窗口打开' })
  if (isMinimalFloating.value) {
    if (options.length) options.push({ type: 'divider', key: 'toolbar-divider' })
    options.push({
      key: 'toggle-toolbar-orientation',
      label: toolbarOrientation.value === 'vertical' ? '切换为横向显示' : '切换为竖向显示',
    })
    options.push({
      key: 'toggle-toolbar-drag',
      label: dragEnabled.value ? '锁定悬浮窗位置' : '允许拖动悬浮窗',
    })
    if (hasCustomPosition.value) {
      options.push({ key: 'reset-toolbar-position', label: '重置悬浮窗位置' })
    }
  }
  if (props.canManage) {
    options.push({ type: 'divider', key: 'gm-divider' })
    options.push({ key: 'toggle-visibility', label: props.hiddenForPlayers ? '对玩家显示' : '对玩家隐藏' })
    options.push({ key: 'spotlight', label: props.spotlighted ? '已在聚焦中' : '聚焦给所有人', disabled: props.spotlighted })
  }
  return options
})

const handleMenu = (key: string) => {
  switch (key) {
    case 'popout-transient': emit('popout', true); break
    case 'popout-pinned': emit('popout', false); break
    case 'take-back': emit('take-back'); break
    case 'open-window': emit('open-window'); break
    case 'toggle-toolbar-orientation':
      emitToolbarPref({
        orientation: toolbarOrientation.value === 'vertical' ? 'horizontal' : 'vertical',
        position: customPosition.value,
      })
      break
    case 'toggle-toolbar-drag':
      dragEnabled.value = !dragEnabled.value
      break
    case 'reset-toolbar-position':
      emitToolbarPref({
        orientation: toolbarOrientation.value,
        position: undefined,
      })
      break
    case 'toggle-visibility': emit('toggle-visibility'); break
    case 'spotlight': emit('spotlight'); break
  }
}
</script>

<template>
  <section
    ref="panelRef"
    class="wb-panel"
    data-sc-ui="workbench-panel"
    :data-sc-panel-id="panel.id"
    :data-sc-panel-type="panel.source.type === 'surface' ? panel.source.surface : panel.source.type"
    :data-sc-panel-state="state"
    :data-sc-actions-placement="minimalActionsPlacement"
    :class="{
      'is-collapsed': collapsed && !focused,
      'is-focused': focused,
      'is-spotlighted': spotlighted,
      'is-minimal': isMinimal,
      'is-frameless': isFrameless,
      'is-transparent': isTransparent,
      'is-display': isDisplay,
      'is-bleeding': isBleeding,
      'is-actions-open': menuVisible,
      'is-actions-visible': actionsVisible,
      'is-dragging-toolbar': isDragging,
      'is-hidden-for-players': hiddenForPlayers,
    }"
    :aria-label="`${title}${hiddenForPlayers ? '（对玩家隐藏）' : ''}${spotlighted ? '（GM 聚焦中）' : ''}`"
  >
    <div
      v-if="isMinimalFloating && !isFrameless"
      class="wb-panel__hotzone"
      :style="hotzoneStyle"
      aria-hidden="true"
      @pointerenter="handleHotzoneEnter"
      @pointerleave="handleHotzoneLeave"
    />
    <header
      ref="headerRef"
      class="wb-panel__header"
      :class="{
        'is-vertical': isVerticalToolbar,
        'is-draggable': isMinimalFloating && dragEnabled,
        'is-dragging': isDragging,
      }"
      :style="headerStyle"
      @dblclick="emit('toggle-focus')"
      @pointerenter="handleHotzoneEnter"
      @pointerleave="handleHotzoneLeave"
      @focusin="handleHeaderFocusIn"
      @focusout="handleHeaderFocusOut"
      @pointerdown="startToolbarDrag"
    >
      <span
        v-if="isMinimalFloating && dragEnabled"
        class="wb-panel__drag-handle"
        aria-label="拖动悬浮窗"
        title="按住拖动悬浮窗"
        @dblclick.stop
      >
        <NIcon><GripHorizontal v-if="isVerticalToolbar" /><GripVertical v-else /></NIcon>
      </span>
      <span class="wb-panel__title" :title="title" role="heading" aria-level="2">
        <NIcon v-if="spotlighted" class="wb-panel__badge" aria-hidden="true"><Presentation /></NIcon>
        <NIcon v-if="hiddenForPlayers" class="wb-panel__badge is-muted" aria-hidden="true"><EyeOff /></NIcon>
        {{ title }}
        <span v-if="hiddenForPlayers" class="sr-only">（对玩家隐藏）</span>
      </span>
      <span class="wb-panel__actions" @dblclick.stop>
        <NTooltip v-if="resolved.kind === 'chat' && showFrame" :delay="400">
          <template #trigger>
            <button type="button" class="wb-panel__action" aria-label="更多跑团功能" @click="toggleChatRibbon">
              <NIcon><AppsOutline /></NIcon>
            </button>
          </template>
          更多跑团功能
        </NTooltip>
        <button
          v-if="canManage"
          type="button"
          class="wb-panel__action"
          :aria-label="hiddenForPlayers ? '对玩家显示' : '对玩家隐藏'"
          :title="hiddenForPlayers ? '当前对玩家隐藏，点击显示' : '当前对玩家可见，点击隐藏'"
          @click="emit('toggle-visibility')"
        >
          <NIcon><EyeOff v-if="hiddenForPlayers" /><Eye v-else /></NIcon>
        </button>
        <button
          v-if="!focused"
          type="button"
          class="wb-panel__action"
          :aria-label="collapsed ? '展开面板内容' : '折叠面板'"
          :title="collapsed ? '展开内容' : '折叠'"
          :aria-expanded="!collapsed"
          @click="emit('toggle-collapse')"
        >
          <NIcon><ChevronDown v-if="collapsed" /><ChevronUp v-else /></NIcon>
        </button>
        <button
          type="button"
          class="wb-panel__action"
          :aria-label="focused ? '退出展开' : '展开到整个工作台'"
          :title="focused ? '退出展开' : '展开（Focus）'"
          :aria-pressed="focused"
          @click="emit('toggle-focus')"
        >
          <NIcon><ArrowsMinimize v-if="focused" /><ArrowsMaximize v-else /></NIcon>
        </button>
        <button
          v-if="canPopout && !poppedOut"
          type="button"
          class="wb-panel__action"
          aria-label="临时弹出为浮窗"
          title="临时弹出为浮窗"
          @click="emit('popout', true)"
        >
          <NIcon><AppWindow /></NIcon>
        </button>
        <NDropdown v-model:show="menuVisible" trigger="click" :options="menuOptions" :placement="dropdownPlacement" @select="handleMenu">
          <button type="button" class="wb-panel__action" aria-label="更多面板操作" title="更多">
            <NIcon><DotsVertical /></NIcon>
          </button>
        </NDropdown>
      </span>
    </header>

    <div v-show="!collapsed || focused" class="wb-panel__body">
      <div v-if="poppedOut" class="wb-panel__placeholder">
        <NIcon size="22"><AppWindow /></NIcon>
        <p>已{{ poppedOut === 'pinned' ? '固定' : '临时' }}弹出为浮窗</p>
        <NButton size="small" @click="emit('take-back')">
          <template #icon><NIcon><ArrowBackUp /></NIcon></template>
          收回
        </NButton>
      </div>
      <div v-else-if="missingChannel" class="wb-panel__placeholder is-error" role="alert">
        <NIcon size="22"><AlertTriangle /></NIcon>
        <p>引用的频道不存在或你无权访问</p>
        <p v-if="canManage" class="wb-panel__hint">在设计模式中为该面板重新绑定频道</p>
      </div>
      <div v-else-if="resolved.kind === 'unbound'" class="wb-panel__placeholder">
        <NIcon size="22"><Link /></NIcon>
        <p>{{ workbenchSourceTypeLabel(panel.source) }}：{{ resolved.reason }}</p>
        <p v-if="canManage" class="wb-panel__hint">在设计模式中选择要显示的资源</p>
      </div>
      <div v-else-if="resolved.kind === 'invalid'" class="wb-panel__placeholder is-error" role="alert">
        <NIcon size="22"><AlertTriangle /></NIcon>
        <p>{{ resolved.reason }}</p>
      </div>
      <div v-else-if="resolved.kind === 'web' && resolved.display === 'link'" class="wb-panel__placeholder">
        <NIcon size="22"><ExternalLink /></NIcon>
        <p class="wb-panel__url">{{ resolved.url }}</p>
        <NButton size="small" type="primary" secondary @click="emit('open-window')">在新窗口打开</NButton>
      </div>
      <template v-else-if="showFrame">
        <WebPresentationViewport :presentation="look" :internal="!isWeb">
          <iframe
            ref="frameRef"
            class="wb-panel__frame"
            :src="frameUrl"
            :title="title"
            :sandbox.attr="isWeb ? WORKBENCH_WEB_SANDBOX : undefined"
            :referrerpolicy="isWeb ? 'no-referrer' : undefined"
            :loading="isWeb ? 'lazy' : undefined"
            frameborder="0"
            allow="autoplay; clipboard-read; clipboard-write; fullscreen"
            @load="handleLoad"
          />
        </WebPresentationViewport>
        <div v-if="isWeb && loadTimedOut" class="wb-panel__web-hint" role="status">
          <NIcon><AlertTriangle /></NIcon>
          <span>网页长时间未加载，可能拒绝被嵌入（X-Frame-Options / CSP）。</span>
          <NButton size="tiny" @click="emit('open-window')">新窗口打开</NButton>
        </div>
      </template>
      <div v-else class="wb-panel__placeholder is-idle">
        <NIcon size="22"><Focus2 /></NIcon>
        <p>切换到该面板后加载</p>
      </div>
    </div>
  </section>
</template>

<style scoped>
.wb-panel { position: relative; display: flex; flex-direction: column; min-width: 0; min-height: 0; overflow: hidden; border: 1px solid var(--sc-workbench-panel-border, var(--sc-border-mute, rgba(127, 127, 127, .2))); border-radius: var(--sc-workbench-panel-radius, 6px); color: var(--sc-text-primary, inherit); background: var(--sc-workbench-panel-bg, var(--sc-bg-surface, #fff)); box-shadow: var(--sc-workbench-panel-shadow, 0 1px 2px rgba(0, 0, 0, .05)); }
.wb-panel.is-collapsed { align-self: start; }
.wb-panel.is-spotlighted { border-color: var(--sc-workbench-accent, var(--primary-color, #3b82f6)); box-shadow: 0 0 0 2px color-mix(in srgb, var(--sc-workbench-accent, var(--primary-color, #3b82f6)) 45%, transparent); }
.wb-panel.is-hidden-for-players { border-style: dashed; }
.wb-panel__header { display: flex; flex: 0 0 30px; align-items: center; gap: 6px; min-width: 0; padding: 0 4px 0 9px; border-bottom: 1px solid color-mix(in srgb, var(--sc-border-mute, rgba(127, 127, 127, .16)) 80%, transparent); background: var(--sc-workbench-header-bg, var(--sc-bg-elevated, transparent)); user-select: none; }
.wb-panel.is-collapsed .wb-panel__header { border-bottom-color: transparent; }
.wb-panel.is-minimal { overflow: visible; border: 0; background: transparent; box-shadow: none; }
.wb-panel.is-minimal .wb-panel__body { width: 100%; overflow: hidden; border-radius: inherit; }
.wb-panel.is-minimal.is-collapsed { min-height: 36px; }
.wb-panel.is-minimal .wb-panel__hotzone { position: absolute; z-index: 2; top: 0; right: 0; width: 26px; height: 22px; pointer-events: auto; }
.wb-panel.is-minimal[data-sc-actions-placement='outside'] .wb-panel__hotzone { top: -6px; right: -6px; }
.wb-panel.is-minimal .wb-panel__header { position: absolute; z-index: 3; top: 5px; right: 5px; flex: none; max-width: 100%; padding: 2px; border: 0; border-radius: 999px; background: color-mix(in srgb, var(--sc-workbench-header-bg, var(--sc-bg-elevated, #fff)) 84%, transparent); box-shadow: 0 2px 8px rgba(0, 0, 0, .14); backdrop-filter: blur(8px); -webkit-backdrop-filter: blur(8px); opacity: 0; pointer-events: none; transform: translateY(-2px); transition: opacity .15s ease, transform .15s ease; }
.wb-panel.is-minimal .wb-panel__header.is-vertical { flex-direction: column; align-items: center; gap: 2px; max-height: calc(100% - 10px); border-radius: 16px; }
.wb-panel.is-minimal .wb-panel__header.is-vertical .wb-panel__actions { flex: 0 1 auto; flex-direction: column; flex-wrap: nowrap; align-items: center; justify-content: flex-start; min-height: 0; overflow-y: auto; }
.wb-panel.is-minimal .wb-panel__header.is-vertical .wb-panel__action { flex-shrink: 0; }
.wb-panel.is-minimal .wb-panel__header.is-draggable { cursor: grab; outline: 1px dashed color-mix(in srgb, var(--sc-workbench-accent, var(--primary-color, #3b82f6)) 55%, transparent); outline-offset: 1px; touch-action: none; }
.wb-panel.is-minimal .wb-panel__header.is-dragging { cursor: grabbing; transition: none; }
.wb-panel.is-minimal .wb-panel__drag-handle { display: inline-grid; width: 20px; height: 20px; place-items: center; color: var(--sc-text-secondary, #888); cursor: grab; opacity: .85; }
.wb-panel.is-minimal .wb-panel__header.is-vertical .wb-panel__drag-handle { width: 24px; height: 16px; }
.wb-panel.is-minimal .wb-panel__header.is-dragging .wb-panel__drag-handle { cursor: grabbing; }
.wb-panel.is-minimal .wb-panel__title { position: absolute; width: 1px; height: 1px; overflow: hidden; clip: rect(0 0 0 0); white-space: nowrap; }
.wb-panel.is-minimal.is-collapsed .wb-panel__header { opacity: 1; pointer-events: auto; transform: none; }
.wb-panel.is-minimal.is-collapsed .wb-panel__title { position: static; width: auto; height: auto; max-width: min(180px, 45vw); clip: auto; }
.wb-panel.is-minimal .wb-panel__actions { flex-wrap: wrap; justify-content: flex-end; }
.wb-panel.is-minimal[data-sc-actions-placement='outside'] .wb-panel__header { top: -6px; right: -6px; }
.wb-panel.is-minimal.is-actions-visible, .wb-panel.is-minimal.is-actions-open { z-index: 6; }
.wb-panel.is-minimal.is-actions-visible .wb-panel__header, .wb-panel.is-minimal.is-actions-open .wb-panel__header { opacity: 1; pointer-events: auto; transform: translateY(0); }
.wb-panel.is-dragging-toolbar .wb-panel__frame { pointer-events: none; }
@media (hover: none), (max-width: 699px) {
  .wb-panel.is-minimal .wb-panel__hotzone { display: none; }
  .wb-panel.is-minimal .wb-panel__header, .wb-panel.is-minimal[data-sc-actions-placement='outside'] .wb-panel__header { top: 6px; right: 6px; transform: none; }
  .wb-panel.is-minimal:not(.is-frameless) .wb-panel__header { opacity: 1; pointer-events: auto; }
}
@media (pointer: coarse) {
  .wb-panel__header { flex-basis: 40px; }
  .wb-panel__action { width: 34px; height: 34px; }
}
@media (prefers-reduced-motion: reduce) {
  .wb-panel.is-minimal .wb-panel__header { transition: none; }
}
.wb-panel__title { display: inline-flex; flex: 1; align-items: center; gap: 4px; min-width: 0; overflow: hidden; font-size: 12px; font-weight: 600; text-overflow: ellipsis; white-space: nowrap; }
.wb-panel__badge { flex: none; color: var(--sc-workbench-accent, var(--primary-color, #3b82f6)); }
.wb-panel__badge.is-muted { color: var(--sc-text-secondary, #888); }
.wb-panel__actions { display: inline-flex; flex: none; gap: 1px; }
.wb-panel__action { display: inline-grid; width: 24px; height: 24px; padding: 0; place-items: center; border: 0; border-radius: 6px; color: var(--sc-text-secondary, inherit); background: transparent; cursor: pointer; }
.wb-panel__action:hover, .wb-panel__action:focus-visible { color: var(--sc-text-primary, inherit); background: var(--sc-bg-hover, rgba(127, 127, 127, .12)); }
.wb-panel__body { position: relative; flex: 1; min-height: 0; }
.wb-panel__frame { display: block; width: 100%; height: 100%; border: 0; background: var(--sc-bg-surface, transparent); }
.wb-panel.is-minimal .wb-panel__frame { background: transparent; }
.wb-panel.is-transparent, .wb-panel.is-transparent .wb-panel__frame { background: transparent; }
.wb-panel.is-transparent { box-shadow: none; }
.wb-panel.is-transparent:not(.is-spotlighted, .is-hidden-for-players) { border-color: transparent; }
.wb-panel.is-frameless { border-radius: 0; }
.wb-panel.is-minimal.is-bleeding .wb-panel__body { overflow: visible; }
.wb-panel.is-display { pointer-events: none; }
.wb-panel.is-display .wb-panel__web-hint, .wb-panel.is-display:not(.is-minimal) .wb-panel__header { pointer-events: auto; }
.wb-panel__placeholder { display: flex; height: 100%; min-height: 96px; flex-direction: column; align-items: center; justify-content: center; gap: 6px; padding: 12px; color: var(--sc-text-secondary, #888); font-size: 13px; text-align: center; }
.wb-panel__placeholder p { margin: 0; }
.wb-panel__placeholder.is-error { color: var(--sc-color-error, #d03050); }
.wb-panel__hint { font-size: 12px; opacity: .8; }
.wb-panel__url { max-width: 100%; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.wb-panel__web-hint { position: absolute; right: 8px; bottom: 8px; left: 8px; display: flex; align-items: center; gap: 6px; padding: 6px 8px; border: 1px solid var(--sc-border-mute, rgba(127, 127, 127, .2)); border-radius: 8px; color: var(--sc-text-primary, inherit); background: var(--sc-bg-elevated, #fff); font-size: 12px; box-shadow: 0 4px 12px rgba(0, 0, 0, .12); }
.wb-panel__web-hint span { flex: 1; min-width: 0; }
.sr-only { position: absolute; width: 1px; height: 1px; overflow: hidden; clip: rect(0 0 0 0); white-space: nowrap; }
</style>
