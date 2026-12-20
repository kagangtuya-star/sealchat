<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch, type Component } from 'vue'
import { NIcon, NTooltip } from 'naive-ui'
import {
  ArrowBackUp,
  ArrowForwardUp,
  ArrowUpRight,
  Check,
  Circle,
  Dots,
  Eraser,
  Highlight,
  Line,
  Pencil,
  Select,
  Square,
  Typography,
  GripVertical, Adjustments, Photo, ChevronDown, ChevronUp, Folders, Lock, LockOpen,
} from '@vicons/tabler'
import { QUICKDRAW_TOOL_META } from '@/components/quickdraw/quickdrawMeta'
import { useScreenDrawingStore, type ScreenDrawingToolbarDock } from './store'
import { useFloatingPanel } from '../screen-overlay/useFloatingPanel'
import ScreenLibrary from './ScreenLibrary.vue'
import type { ScreenBoardDocument } from './types'
import type { ScreenBoardSyncStatus } from './screenBoardSync'

export type ScreenDrawingToolKey = 'select' | 'draw' | 'highlight' | 'arrow' | 'line' | 'rectangle' | 'ellipse' | 'text' | 'eraser' | 'note' | 'laser'

const props = defineProps<{
  snapshot: () => ScreenBoardDocument
  uploading: boolean
  lockImages: boolean
  contain: boolean
  drawing: boolean
  canDraw: boolean
  canManage: boolean
  active: boolean
  isPresenter: boolean
  membersCanDraw: boolean
  tool: ScreenDrawingToolKey
  imageError: boolean
  canUndo: boolean
  canRedo: boolean
  opacity: number
  minOpacity: number
  halo: boolean
  dock: ScreenDrawingToolbarDock
  syncStatus: ScreenBoardSyncStatus
  syncMessage: string
  notice: string
  busy: boolean
  portalTarget: () => HTMLElement | undefined
}>()

const emit = defineEmits<{
  (event: 'image' | 'fit' | 'lock-images'): void
  (event: 'toggle-draw'): void
  (event: 'set-tool', tool: ScreenDrawingToolKey): void
  (event: 'undo'): void
  (event: 'redo'): void
  (event: 'hide'): void
  (event: 'exit-local'): void
  (event: 'clear-mine'): void
  (event: 'clear-all'): void
  (event: 'end-presentation'): void
  (event: 'members-can-draw', value: boolean): void
  (event: 'set-opacity', value: number): void
  (event: 'set-halo', value: boolean): void
  (event: 'set-dock', value: ScreenDrawingToolbarDock): void
  (event: 'retry'): void
  (event: 'dismiss-notice'): void
}>()

interface ToolButton {
  key: ScreenDrawingToolKey
  label: string
  shortcut: string
  icon: Component
}

const TOOLS: ToolButton[] = [
  { key: 'select', label: '选择', shortcut: 'V', icon: Select },
  { key: 'draw', label: '画笔', shortcut: 'D', icon: Pencil },
  { key: 'highlight', label: QUICKDRAW_TOOL_META.highlight.label, shortcut: 'I', icon: Highlight },
  { key: 'arrow', label: '箭头', shortcut: 'A', icon: ArrowUpRight },
  { key: 'line', label: QUICKDRAW_TOOL_META.line.label, shortcut: 'L', icon: Line },
  { key: 'rectangle', label: '矩形', shortcut: 'R', icon: Square },
  { key: 'ellipse', label: '椭圆', shortcut: 'O', icon: Circle },
  { key: 'text', label: QUICKDRAW_TOOL_META.text.label, shortcut: 'T', icon: Typography },
  { key: 'note', label: '便签', shortcut: 'N', icon: QUICKDRAW_TOOL_META.note.icon },
  { key: 'laser', label: '本地激光笔', shortcut: 'K', icon: QUICKDRAW_TOOL_META.laser.icon },
  { key: 'eraser', label: '橡皮（只擦除可编辑的笔迹）', shortcut: 'E', icon: Eraser },
]
const store = useScreenDrawingStore()
const { element, position, drag, reset } = useFloatingPanel(store.prefs.barPosition, barPosition => store.setPrefs({ barPosition }))
const libraryOpen = ref(false)
const side = computed(() => position.value ? (position.value.y < window.innerHeight / 2 ? 'top' : 'bottom') : props.dock)

const menuOpen = ref(false)
const confirming = ref<'' | 'clear-all' | 'end'>('')
const menuRef = ref<HTMLElement | null>(null)
const menuButtonRef = ref<HTMLElement | null>(null)

const dotLabel = computed(() => {
  if (props.syncStatus === 'error') return props.syncMessage || '同步失败'
  if (props.syncStatus === 'retrying') return '网络重试中'
  if (props.uploading) return '上传中'
  if (props.syncStatus === 'saving') return '保存中'
  if (props.syncStatus === 'loading') return '正在载入'
  if (!props.canDraw) return props.membersCanDraw || props.canManage ? '仅查看' : '主持人已暂停成员绘制'
  return props.drawing ? '绘制中' : '查看中'
})

const statusTone = computed(() => {
  if (props.syncStatus === 'error' || props.syncStatus === 'retrying') return 'warning'
  if (props.uploading || props.syncStatus === 'saving' || props.syncStatus === 'loading') return 'saving'
  return 'live'
})

const opacityPercent = computed(() => Math.round(props.opacity * 100))

const closeMenu = () => {
  menuOpen.value = false
  confirming.value = ''
}

const toggleMenu = () => {
  libraryOpen.value = false
  if (menuOpen.value) closeMenu()
  else menuOpen.value = true
}

const handleDocumentPointer = (event: PointerEvent) => {
  const target = event.target as Node | null
  if (!target) return
  if (menuRef.value?.contains(target) || menuButtonRef.value?.contains(target)) return
  closeMenu()
}

const handleMenuKeydown = (event: KeyboardEvent) => {
  if (event.key !== 'Escape') return
  event.preventDefault()
  event.stopPropagation()
  if (confirming.value) confirming.value = ''
  else {
    closeMenu()
    menuButtonRef.value?.focus()
  }
}

watch(menuOpen, (open) => {
  if (open) document.addEventListener('pointerdown', handleDocumentPointer, true)
  else document.removeEventListener('pointerdown', handleDocumentPointer, true)
})

onBeforeUnmount(() => document.removeEventListener('pointerdown', handleDocumentPointer, true))

const runMenu = (action: () => void) => {
  action()
  closeMenu()
}

const confirmOrRun = (kind: 'clear-all' | 'end') => {
  if (confirming.value !== kind) {
    confirming.value = kind
    return
  }
  confirming.value = ''
  closeMenu()
  if (kind === 'clear-all') emit('clear-all')
  else emit('end-presentation')
}

const handleOpacity = (event: Event) => {
  const value = Number((event.target as HTMLInputElement).value)
  if (Number.isFinite(value)) emit('set-opacity', value / 100)
}

watch(() => props.notice, (notice, _old, onCleanup) => {
  if (!notice) return
  const timer = setTimeout(() => emit('dismiss-notice'), 4500)
  onCleanup(() => clearTimeout(timer))
})
</script>

<template>
  <div
    ref="element"
    class="screen-draw-toolbar"
    :style="position && { left: '0', top: '0', right: 'auto', bottom: 'auto', transform: `translate3d(${position.x}px, ${position.y}px, 0)` }"
    :class="[`screen-draw-toolbar--${side}`, { 'is-drawing': drawing, compact: store.prefs.collapsed }]"
    data-sc-ui="screen-draw-toolbar"
    :data-sc-screen-draw-mode="drawing ? 'draw' : 'view'"
    :data-sc-screen-draw-dock="dock"
    data-overlay-hit
  >
    <div
      v-if="notice"
      class="screen-draw-toolbar__notice sc-overlay"
      data-sc-ui="screen-draw-notice"
      role="status"
      @click="emit('dismiss-notice')"
    >
      {{ notice }}
    </div>

    <div class="screen-draw-toolbar__bar sc-overlay" role="toolbar" aria-label="屏幕画板">
      <button class="screen-draw-toolbar__btn grip" aria-label="拖动画板工具栏" title="拖动工具栏，双击复位" @pointerdown="drag" @dblclick="reset"><NIcon :component="GripVertical" :size="18" /></button>
      <div class="screen-draw-toolbar__status" :data-tone="statusTone">
        <span class="screen-draw-toolbar__dot" role="img" :aria-label="dotLabel" :title="dotLabel" />
        <button class="library-trigger" :disabled="!store.canContribute" :title="store.draft ? '画板库' : '画板库（当前为共享演示）'" aria-label="画板库" :aria-expanded="libraryOpen" @click="closeMenu(); libraryOpen = !libraryOpen">
          <NIcon :component="Folders" :size="17" />画板库
        </button>
        <span v-if="store.draft && !store.prefs.collapsed" class="screen-draw-toolbar__state" :title="store.draft.name">{{ store.draft.name }}</span>
        <button
          v-if="syncStatus === 'error' || imageError"
          type="button"
          class="screen-draw-toolbar__link"
          @click="emit('retry')"
        >重试</button>
      </div>

      <template v-if="drawing && !store.prefs.collapsed">
        <span class="screen-draw-toolbar__sep" aria-hidden="true" />
        <div class="screen-draw-toolbar__group screen-draw-toolbar__tools">
          <NTooltip v-for="item in TOOLS" :key="item.key" :to="portalTarget()" :placement="dock === 'top' ? 'bottom' : 'top'">
            <template #trigger>
              <button
                type="button"
                class="screen-draw-toolbar__btn"
                :class="{ 'is-active': tool === item.key }"
                :aria-pressed="tool === item.key"
                :aria-label="item.label"
                :data-sc-screen-draw-tool="item.key"
                @click="emit('set-tool', item.key)"
              >
                <NIcon :component="item.icon" :size="18" />
              </button>
            </template>
            {{ item.label }}（{{ item.shortcut }}）
          </NTooltip>
          <button class="screen-draw-toolbar__btn" title="添加图片" aria-label="添加图片" :disabled="uploading" @click="emit('image')"><NIcon :component="Photo" :size="18" /></button>
          <button class="screen-draw-toolbar__btn" :class="{ 'is-active': lockImages }" :title="lockImages ? '解锁图片' : '锁定图片'" :aria-label="lockImages ? '解锁图片' : '锁定图片'" :aria-pressed="lockImages" @click="emit('lock-images')"><NIcon :component="lockImages ? Lock : LockOpen" :size="18" /></button>
          <button class="screen-draw-toolbar__btn" title="绘图属性" aria-label="绘图属性" :class="{ 'is-active': store.prefs.inspector }" @click="store.setPrefs({ inspector: !store.prefs.inspector })"><NIcon :component="Adjustments" :size="18" /></button>
        </div>
        <span class="screen-draw-toolbar__sep" aria-hidden="true" />
        <div class="screen-draw-toolbar__group">
          <button type="button" class="screen-draw-toolbar__btn" :disabled="!canUndo" aria-label="撤销" title="撤销（Ctrl+Z）" @click="emit('undo')">
            <NIcon :component="ArrowBackUp" :size="18" />
          </button>
          <button type="button" class="screen-draw-toolbar__btn" :disabled="!canRedo" aria-label="重做" title="重做（Ctrl+Shift+Z）" @click="emit('redo')">
            <NIcon :component="ArrowForwardUp" :size="18" />
          </button>
        </div>
      </template>

      <span class="screen-draw-toolbar__sep" aria-hidden="true" />
      <div class="screen-draw-toolbar__group">
        <button v-if="drawing" class="screen-draw-toolbar__btn" :title="store.prefs.collapsed ? '展开工具栏' : '折叠工具栏'" :aria-label="store.prefs.collapsed ? '展开工具栏' : '折叠工具栏'" @click="store.setPrefs({ collapsed: !store.prefs.collapsed })">
          <NIcon :component="store.prefs.collapsed ? ChevronUp : ChevronDown" :size="18" />
        </button>
        <button
          v-if="canDraw"
          type="button"
          class="screen-draw-toolbar__primary"
          :class="{ 'is-drawing': drawing }"
          :title="drawing ? '完成绘制，恢复页面操作（Esc / Alt+Shift+D）' : '开始在屏幕上绘制（Alt+Shift+D）'"
          data-sc-screen-draw-action="toggle-draw"
          @click="emit('toggle-draw')"
        >
          <NIcon :component="drawing ? Check : Pencil" :size="16" />
          <span>{{ drawing ? '完成' : '绘制' }}</span>
        </button>
        <button
          ref="menuButtonRef"
          type="button"
          class="screen-draw-toolbar__btn"
          :class="{ 'is-active': menuOpen }"
          aria-label="更多选项"
          title="更多选项"
          :aria-expanded="menuOpen"
          aria-haspopup="menu"
          data-sc-screen-draw-action="menu"
          @click="toggleMenu"
        >
          <NIcon :component="Dots" :size="18" />
        </button>
        <button
          type="button"
          class="screen-draw-toolbar__btn local-hide"
          title="仅在本机隐藏画板"
          data-sc-screen-draw-action="hide"
          @click="emit('hide')"
        >
          本地隐藏
        </button>
      </div>

    </div>
    <Teleport v-if="libraryOpen" :to="portalTarget() ?? 'body'">
      <ScreenLibrary :snapshot="snapshot" @close="libraryOpen = false" />
    </Teleport>
      <div
        v-if="menuOpen"
        ref="menuRef"
        class="screen-draw-toolbar__menu sc-overlay"
        data-sc-ui="screen-draw-menu"
        role="menu"
        @keydown="handleMenuKeydown"
      >
        <div class="screen-draw-toolbar__menu-section">
          <label v-if="store.draft" class="screen-draw-toolbar__menu-row screen-draw-toolbar__check">
            <input type="checkbox" :checked="contain" @change="emit('fit')">等比显示画板
          </label>
          <label class="screen-draw-toolbar__menu-row">
            <span>笔迹不透明度</span>
            <span class="screen-draw-toolbar__menu-value">{{ opacityPercent }}%</span>
          </label>
          <input
            class="screen-draw-toolbar__range"
            type="range"
            :min="Math.round(minOpacity * 100)"
            max="100"
            step="5"
            :value="opacityPercent"
            aria-label="笔迹不透明度"
            @input="handleOpacity"
          >
          <label class="screen-draw-toolbar__menu-row screen-draw-toolbar__check">
            <input type="checkbox" :checked="halo" @change="emit('set-halo', ($event.target as HTMLInputElement).checked)">
            <span>笔迹描边（复杂背景更清晰）</span>
          </label>
          <div class="screen-draw-toolbar__menu-row">
            <span>工具栏位置</span>
            <span class="screen-draw-toolbar__segmented">
              <button type="button" :class="{ 'is-active': dock === 'top' }" @click="reset(); emit('set-dock', 'top')">顶部</button>
              <button type="button" :class="{ 'is-active': dock === 'bottom' }" @click="reset(); emit('set-dock', 'bottom')">底部</button>
            </span>
          </div>
        </div>

        <div class="screen-draw-toolbar__menu-section">
          <button v-if="canDraw" type="button" role="menuitem" class="screen-draw-toolbar__menu-item" @click="runMenu(() => emit('clear-mine'))">
            清除我的笔迹<span class="screen-draw-toolbar__menu-hint">可撤销</span>
          </button>
          <button type="button" role="menuitem" class="screen-draw-toolbar__menu-item" @click="runMenu(() => emit('exit-local'))">
            退出本地画板<span class="screen-draw-toolbar__menu-hint">不影响其他人</span>
          </button>
        </div>

        <div v-if="canManage && active && !store.draft" class="screen-draw-toolbar__menu-section" data-sc-screen-draw-part="manage">
          <label class="screen-draw-toolbar__menu-row screen-draw-toolbar__check">
            <input
              type="checkbox"
              :checked="membersCanDraw"
              :disabled="busy"
              @change="emit('members-can-draw', ($event.target as HTMLInputElement).checked)"
            >
            <span>允许成员绘制</span>
          </label>
          <button
            type="button"
            role="menuitem"
            class="screen-draw-toolbar__menu-item is-danger"
            :disabled="busy"
            @click="confirmOrRun('clear-all')"
          >
            {{ confirming === 'clear-all' ? '确认清空所有人的笔迹？再次点击执行' : '清空共享画板' }}
          </button>
          <button
            type="button"
            role="menuitem"
            class="screen-draw-toolbar__menu-item is-danger"
            :disabled="busy"
            @click="confirmOrRun('end')"
          >
            {{ confirming === 'end' ? '确认结束共享？所有人的画板将关闭' : '结束共享' }}
          </button>
        </div>
      </div>
  </div>
</template>

<style scoped>
.screen-draw-toolbar {
  z-index: 2;
  width: max-content;
  --screen-draw-accent: var(--sc-screen-draw-accent, var(--primary-color, #3388de));
  --screen-draw-accent-text: var(--sc-screen-draw-accent-text, #fff);
  --screen-draw-radius: var(--sc-screen-draw-radius, 14px);
  --screen-draw-shadow: var(--sc-screen-draw-shadow, 0 10px 28px rgba(15, 23, 42, 0.18));
  position: absolute;
  left: 50%;
  transform: translateX(-50%);
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 6px;
  max-width: calc(100vw - 16px);
}

.screen-draw-toolbar--bottom {
  bottom: calc(env(safe-area-inset-bottom, 0px) + 12px);
  flex-direction: column-reverse;
}

.screen-draw-toolbar--top {
  top: calc(env(safe-area-inset-top, 0px) + 12px);
}

.screen-draw-toolbar__bar {
  box-sizing: border-box;
  overflow-x: auto;
  overflow-y: hidden;
  scrollbar-width: none;
  overscroll-behavior: contain;
  position: relative;
  display: flex;
  align-items: center;
  gap: 4px;
  max-width: 100%;
  height: 44px;
  flex: none;
  padding: 4px 6px;
  border: 1px solid var(--sc-border-strong);
  border-radius: var(--screen-draw-radius);
  box-shadow: var(--screen-draw-shadow);
}

.screen-draw-toolbar__bar::-webkit-scrollbar {
  display: none;
}

:root[data-sc-glass-background='true'] .screen-draw-toolbar__bar,
:root[data-sc-glass-background='true'] .screen-draw-toolbar__menu,
:root[data-sc-glass-background='true'] .screen-draw-toolbar__notice {
  background-color: var(--sc-glass-elevated, var(--sc-bg-elevated));
  border-color: var(--sc-glass-border, var(--sc-border-mute));
  -webkit-backdrop-filter: blur(var(--sc-glass-effective-blur, 12px));
  backdrop-filter: blur(var(--sc-glass-effective-blur, 12px));
}

/* Avoid repainting the moving backdrop and its shadow over the canvas. */
.screen-draw-toolbar .screen-draw-toolbar__bar:has(.grip:active) {
  background-color: var(--sc-bg-elevated);
  -webkit-backdrop-filter: none;
  backdrop-filter: none;
  box-shadow: none;
}

.screen-draw-toolbar__status {
  display: flex;
  align-items: center;
  gap: 6px;
  flex: none;
  padding: 0 6px;
  font-size: 12px;
  white-space: nowrap;
}

.screen-draw-toolbar__dot {
  flex: none;
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: var(--sc-text-secondary);
  opacity: .45;
}

.screen-draw-toolbar.is-drawing .screen-draw-toolbar__dot {
  opacity: 1;
  background: var(--sc-screen-draw-live, #e5484d);
  box-shadow: 0 0 0 3px color-mix(in srgb, var(--sc-screen-draw-live, #e5484d) 22%, transparent);
}

.screen-draw-toolbar__status[data-tone='saving'] .screen-draw-toolbar__dot,
.screen-draw-toolbar__status[data-tone='warning'] .screen-draw-toolbar__dot {
  opacity: 1;
  color: var(--screen-draw-accent);
  background: currentColor;
  box-shadow: 0 0 0 3px color-mix(in srgb, currentColor 22%, transparent);
}

.screen-draw-toolbar__status[data-tone='warning'] .screen-draw-toolbar__dot {
  color: var(--sc-screen-draw-warning, #f59e0b);
}

.screen-draw-toolbar__title {
  font-weight: 600;
  color: var(--sc-text-primary);
}

.screen-draw-toolbar__state {
  max-width: 100px;
  color: var(--sc-text-secondary);
  overflow: hidden;
  text-overflow: ellipsis;
}

.screen-draw-toolbar__link {
  padding: 0;
  border: 0;
  background: none;
  color: var(--screen-draw-accent);
  font-size: 12px;
  cursor: pointer;
}

.screen-draw-toolbar__sep {
  flex: none;
  width: 1px;
  height: 22px;
  margin: 0 2px;
  background: var(--sc-border-strong);
}

.screen-draw-toolbar__group {
  display: flex;
  align-items: center;
  gap: 2px;
  flex: none;
}

.screen-draw-toolbar__btn {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 34px;
  height: 34px;
  padding: 0;
  border: 0;
  border-radius: calc(var(--screen-draw-radius) - 6px);
  background: transparent;
  color: var(--sc-text-primary);
  cursor: pointer;
  transition: background-color 0.12s ease, color 0.12s ease;
}

.screen-draw-toolbar__btn:hover:not(:disabled),
.screen-draw-toolbar__btn:focus-visible {
  background: var(--sc-bg-hover);
  outline: none;
}

.screen-draw-toolbar__btn.is-active {
  background: color-mix(in srgb, var(--screen-draw-accent) 16%, transparent);
  color: var(--screen-draw-accent);
}

.screen-draw-toolbar__btn:disabled {
  opacity: 0.38;
  cursor: default;
}

.grip { cursor: grab; touch-action: none; }
.grip:active { cursor: grabbing; }
.library-trigger { display: flex; align-items: center; gap: 5px; padding: 6px 2px; border: 0; background: none; color: var(--sc-text-primary); font-weight: 600; cursor: pointer; }
.library-trigger:hover:not(:disabled) { color: var(--screen-draw-accent); }
.library-trigger:disabled { cursor: default; opacity: .6; }
.screen-draw-toolbar__btn.local-hide {
  width: auto;
  padding: 0 9px;
  font-size: 13px;
  white-space: nowrap;
}

.screen-draw-toolbar__primary {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  height: 32px;
  padding: 0 12px;
  border: 1px solid var(--screen-draw-accent);
  border-radius: calc(var(--screen-draw-radius) - 6px);
  background: transparent;
  color: var(--screen-draw-accent);
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
  white-space: nowrap;
}

.screen-draw-toolbar__primary.is-drawing,
.screen-draw-toolbar__primary:hover {
  background: var(--screen-draw-accent);
  color: var(--screen-draw-accent-text);
}

.screen-draw-toolbar__primary:focus-visible {
  outline: 2px solid var(--screen-draw-accent);
  outline-offset: 2px;
}

.screen-draw-toolbar__menu {
  box-sizing: border-box;
  max-height: calc(50vh - 64px);
  overflow: auto;
  position: absolute;
  right: 0;
  width: 264px;
  max-width: calc(100vw - 16px);
  padding: 6px;
  border: 1px solid var(--sc-border-strong);
  border-radius: var(--screen-draw-radius);
  box-shadow: var(--screen-draw-shadow);
  font-size: 13px;
}

.screen-draw-toolbar--bottom .screen-draw-toolbar__menu {
  bottom: calc(100% + 8px);
}

.screen-draw-toolbar--top .screen-draw-toolbar__menu {
  top: calc(100% + 8px);
}

.screen-draw-toolbar__menu-section {
  display: flex;
  flex-direction: column;
  gap: 2px;
  padding: 4px 0;
}

.screen-draw-toolbar__menu-section + .screen-draw-toolbar__menu-section {
  border-top: 1px solid var(--sc-border-mute);
}

.screen-draw-toolbar__menu-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  min-height: 30px;
  padding: 0 8px;
  color: var(--sc-text-primary);
}

.screen-draw-toolbar__check {
  justify-content: flex-start;
  cursor: pointer;
}

.screen-draw-toolbar__check input {
  accent-color: var(--screen-draw-accent);
}

.screen-draw-toolbar__menu-value,
.screen-draw-toolbar__menu-hint {
  color: var(--sc-text-secondary);
  font-size: 12px;
}

.screen-draw-toolbar__range {
  width: calc(100% - 16px);
  margin: 0 8px 4px;
  accent-color: var(--screen-draw-accent);
}

.screen-draw-toolbar__segmented {
  display: inline-flex;
  padding: 2px;
  border-radius: 8px;
  background: var(--sc-bg-hover);
}

.screen-draw-toolbar__segmented button {
  padding: 2px 10px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--sc-text-secondary);
  font-size: 12px;
  cursor: pointer;
}

.screen-draw-toolbar__segmented button.is-active {
  background: var(--sc-bg-elevated);
  color: var(--sc-text-primary);
  box-shadow: 0 1px 2px rgba(15, 23, 42, 0.12);
}

.screen-draw-toolbar__menu-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  min-height: 32px;
  padding: 0 8px;
  border: 0;
  border-radius: 8px;
  background: transparent;
  color: var(--sc-text-primary);
  font-size: 13px;
  text-align: left;
  cursor: pointer;
}

.screen-draw-toolbar__menu-item:hover:not(:disabled),
.screen-draw-toolbar__menu-item:focus-visible {
  background: var(--sc-bg-hover);
  outline: none;
}

.screen-draw-toolbar__menu-item.is-danger {
  color: var(--sc-screen-draw-danger, #d03050);
}

.screen-draw-toolbar__menu-item:disabled {
  opacity: 0.5;
  cursor: default;
}

.screen-draw-toolbar__notice {
  max-width: min(420px, calc(100vw - 32px));
  padding: 6px 12px;
  border: 1px solid var(--sc-border-strong);
  border-radius: 999px;
  box-shadow: var(--screen-draw-shadow);
  font-size: 12px;
  cursor: pointer;
}

@media (max-width: 720px) {
  .screen-draw-toolbar {
    left: 8px;
    right: 8px;
    transform: none;
    align-items: stretch;
  }

  .screen-draw-toolbar__bar {
    height: 48px;
  }

  .screen-draw-toolbar__title {
    display: none;
  }

  .screen-draw-toolbar__btn {
    width: 38px;
    height: 38px;
  }

  .screen-draw-toolbar__menu {
    left: 0;
    right: auto;
  }

  .screen-draw-toolbar--bottom .screen-draw-toolbar__menu {
    bottom: calc(100% + 8px);
  }

  .screen-draw-toolbar--top .screen-draw-toolbar__menu {
    top: calc(100% + 8px);
  }

  .screen-draw-toolbar__notice {
    align-self: center;
  }
}
</style>
