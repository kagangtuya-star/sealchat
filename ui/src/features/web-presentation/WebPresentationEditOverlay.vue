<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import { NButton, NIcon, NPopover } from 'naive-ui'
import { CheckmarkOutline, CloseOutline, LocateOutline, OptionsOutline, RefreshOutline } from '@vicons/ionicons5'

export type WebPresentationResizeDirection = 'n' | 's' | 'e' | 'w' | 'ne' | 'nw' | 'se' | 'sw'

/** 浮窗编辑层：覆盖逻辑窗口并接管指针，网页保持渲染但不会抢占操作。 */
const props = withDefaults(defineProps<{
  title: string
  width: number
  height: number
  zIndex?: number
  openSettings?: boolean
  directions?: readonly WebPresentationResizeDirection[]
}>(), {
  zIndex: undefined,
  openSettings: false,
  directions: () => ['n', 's', 'e', 'w', 'ne', 'nw', 'se', 'sw'],
})
const emit = defineEmits<{
  move: [event: PointerEvent]
  resize: [direction: WebPresentationResizeDirection, event: PointerEvent]
  /** 键盘微调：方向键移动，Shift + 方向键调整大小。 */
  nudge: [delta: { x: number; y: number; width: number; height: number }]
  restore: []
  'reset-position': []
  close: []
  done: []
}>()

const root = ref<HTMLElement | null>(null)
const showSettings = ref(props.openSettings)

const handleKeydown = (event: KeyboardEvent) => {
  if (event.key === 'Escape') {
    event.preventDefault()
    event.stopPropagation()
    if (showSettings.value) showSettings.value = false
    else emit('done')
    return
  }
  if (event.target !== root.value) return
  const step = event.altKey ? 1 : 10
  const x = event.key === 'ArrowLeft' ? -step : event.key === 'ArrowRight' ? step : 0
  const y = event.key === 'ArrowUp' ? -step : event.key === 'ArrowDown' ? step : 0
  if (!x && !y) return
  event.preventDefault()
  emit('nudge', event.shiftKey ? { x: 0, y: 0, width: x, height: y } : { x, y, width: 0, height: 0 })
}

watch(() => props.openSettings, value => { if (value) showSettings.value = true })

onMounted(() => root.value?.focus({ preventScroll: true }))
</script>

<template>
  <div
    ref="root"
    class="web-presentation-edit"
    role="group"
    tabindex="0"
    :aria-label="`正在编辑浮窗：${title}。方向键移动，Shift 加方向键调整大小，Esc 完成`"
    @keydown="handleKeydown"
    @pointerdown.stop.prevent="root?.focus({ preventScroll: true }); emit('move', $event)"
  >
    <div class="web-presentation-edit__bar" @pointerdown.stop>
      <span class="web-presentation-edit__title" :title="title">{{ title }}</span>
      <span class="web-presentation-edit__size">{{ Math.round(width) }}×{{ Math.round(height) }}</span>
      <n-popover v-model:show="showSettings" trigger="click" placement="bottom-end" :z-index="zIndex" class="web-presentation-popover">
        <template #trigger>
          <n-button size="small" quaternary title="呈现设置" aria-label="呈现设置"><template #icon><n-icon :component="OptionsOutline" /></template></n-button>
        </template>
        <div class="web-presentation-edit__settings"><slot name="settings" /></div>
      </n-popover>
      <n-button size="small" quaternary title="重置位置" aria-label="重置位置" @click="emit('reset-position')"><template #icon><n-icon :component="LocateOutline" /></template></n-button>
      <n-button size="small" quaternary title="恢复标准外观" aria-label="恢复标准外观" @click="emit('restore')"><template #icon><n-icon :component="RefreshOutline" /></template></n-button>
      <n-button size="small" quaternary title="关闭浮窗" aria-label="关闭浮窗" @click="emit('close')"><template #icon><n-icon :component="CloseOutline" /></template></n-button>
      <n-button size="small" type="primary" title="完成编辑" aria-label="完成编辑" @click="emit('done')"><template #icon><n-icon :component="CheckmarkOutline" /></template></n-button>
    </div>
    <div
      v-for="direction in directions"
      :key="direction"
      class="web-presentation-edit__handle"
      :class="`is-${direction}`"
      @pointerdown.stop.prevent="emit('resize', direction, $event)"
    />
  </div>
</template>

<style scoped>
.web-presentation-edit { position: absolute; z-index: 20; inset: 0; box-sizing: border-box; border: 2px solid var(--primary-color, #3388de); background: color-mix(in srgb, var(--primary-color, #3388de) 10%, transparent); cursor: move; touch-action: none; user-select: none; pointer-events: auto; }
.web-presentation-edit:focus-visible { outline: 2px solid #fff; outline-offset: 1px; }
.web-presentation-edit__bar { position: absolute; top: 6px; left: 6px; right: 6px; display: flex; align-items: center; justify-content: flex-end; gap: 2px; min-width: 0; padding: 3px 3px 3px 8px; border: 1px solid var(--sc-border-strong, rgba(15, 23, 42, .2)); border-radius: 8px; color: var(--sc-text-primary, #0f172a); background: var(--sc-bg-elevated, #fff); cursor: default; }
.web-presentation-edit__title { flex: 1; min-width: 0; overflow: hidden; font-size: 13px; font-weight: 600; text-overflow: ellipsis; white-space: nowrap; }
.web-presentation-edit__size { flex: none; color: var(--sc-text-secondary, #64748b); font-size: 11px; font-variant-numeric: tabular-nums; }
.web-presentation-edit__bar :deep(.n-button) { flex: none; width: 28px; padding: 0; }
.web-presentation-edit__settings { width: min(320px, calc(100vw - 48px)); }
.web-presentation-edit__handle { position: absolute; width: 14px; height: 14px; margin: -7px; box-sizing: border-box; border: 2px solid var(--primary-color, #3388de); border-radius: 50%; background: #fff; touch-action: none; }
.web-presentation-edit__handle::after { position: absolute; content: ''; inset: -10px; }
.is-n { top: 0; left: 50%; cursor: ns-resize; }
.is-s { top: 100%; left: 50%; cursor: ns-resize; }
.is-w { top: 50%; left: 0; cursor: ew-resize; }
.is-e { top: 50%; left: 100%; cursor: ew-resize; }
.is-nw { top: 0; left: 0; cursor: nwse-resize; }
.is-se { top: 100%; left: 100%; cursor: nwse-resize; }
.is-ne { top: 0; left: 100%; cursor: nesw-resize; }
.is-sw { top: 100%; left: 0; cursor: nesw-resize; }
@container (max-width: 260px) { .web-presentation-edit__size { display: none; } }
@media (pointer: coarse) {
  .web-presentation-edit__handle { width: 20px; height: 20px; margin: -10px; }
  .web-presentation-edit__size { display: none; }
}
</style>
