<script setup lang="ts">
import { computed } from 'vue'
import { NIcon } from 'naive-ui'
import { AlertTriangle, Headphones, Repeat } from '@vicons/tabler'
import { formatDuration, type SoundboardPad } from './soundboard-config'
import type { PadState } from './store'

// 单个触发器。演出模式下按下即触发；编辑模式下点击选中、可拖动排序。
// 颜色只作用于色条、状态底色和进度条，文字始终使用主题文字色以保证可读性。

const props = defineProps<{
  pad: SoundboardPad
  index: number
  state: PadState
  cueState: PadState
  progress: number
  voices: number
  editing: boolean
  selected: boolean
  missing: boolean
}>()

const emit = defineEmits<{
  (event: 'trigger', pad: SoundboardPad): void
  (event: 'select', pad: SoundboardPad): void
  (event: 'stop', pad: SoundboardPad): void
}>()

const live = computed(() => props.state !== 'idle' && props.state !== 'error')
const cueLive = computed(() => props.cueState !== 'idle' && props.cueState !== 'error')
const modeLabel = computed(() => {
  if (props.pad.mode === 'loop') return 'LOOP'
  if (props.pad.retrigger === 'overlap') return 'STACK'
  if (props.pad.retrigger === 'toggle') return 'GATE'
  return '1-SHOT'
})
const slot = computed(() => String(props.index + 1).padStart(2, '0'))
const stateLabel = computed(() => {
  const map: Record<PadState, string> = { idle: '', loading: '载入中', playing: '播放中', blocked: '等待点击解锁', error: '加载失败' }
  return map[props.state] || map[props.cueState] || ''
})

function onPointerDown(event: PointerEvent) {
  // 鼠标左键 / 触摸 / 笔在按下时立即触发，避免 click 的额外延迟；键盘走 click。
  if (props.editing || (event.pointerType === 'mouse' && event.button !== 0)) return
  event.preventDefault()
  emit('trigger', props.pad)
}

function onClick(event: MouseEvent) {
  if (props.editing) {
    emit('select', props.pad)
    return
  }
  // detail === 0 表示键盘激活（Enter / Space）。
  if (event.detail === 0) emit('trigger', props.pad)
}

function onContextMenu(event: MouseEvent) {
  if (props.editing) return
  event.preventDefault()
  emit('stop', props.pad)
}
</script>

<template>
  <button
    type="button"
    class="sb-pad"
    :class="[`is-${state}`, { 'is-live': live, 'is-cue': cueLive, 'is-selected': selected, 'is-editing': editing, 'is-missing': missing }]"
    :style="{ '--pad': pad.color }"
    :data-sc-soundboard-pad-state="live ? state : cueLive ? `cue-${cueState}` : state"
    :aria-pressed="live"
    :aria-label="`${pad.name}${stateLabel ? `，${stateLabel}` : ''}`"
    :title="editing ? '点击编辑，拖动排序' : `${pad.name}\n左键触发 · 右键停止`"
    @pointerdown="onPointerDown"
    @click="onClick"
    @contextmenu="onContextMenu"
  >
    <span class="sb-pad__top">
      <span class="sb-pad__slot">{{ slot }}</span>
      <span class="sb-pad__mode">
        <NIcon v-if="pad.mode === 'loop'" :size="11"><Repeat /></NIcon>
        {{ modeLabel }}
      </span>
      <span v-if="pad.group" class="sb-pad__group">{{ pad.group }}</span>
      <span class="sb-pad__spacer" />
      <NIcon v-if="missing" class="sb-pad__warn" :size="12" title="素材库中找不到该音源"><AlertTriangle /></NIcon>
      <NIcon v-if="cueLive" class="sb-pad__cue" :size="12" title="本机试听中"><Headphones /></NIcon>
      <span class="sb-pad__led" aria-hidden="true" />
    </span>
    <span class="sb-pad__name">{{ pad.name }}</span>
    <span class="sb-pad__meta">
      <span>{{ formatDuration(pad.duration) }}</span>
      <span v-if="voices > 1" class="sb-pad__voices">×{{ voices }}</span>
      <span class="sb-pad__spacer" />
      <span class="sb-pad__vol">{{ Math.round(pad.volume * 100) }}</span>
    </span>
    <span class="sb-pad__progress" aria-hidden="true" :style="{ transform: `scaleX(${live || cueLive ? progress : 0})` }" />
  </button>
</template>

<style scoped>
.sb-pad {
  --pad: #5b6cf0;
  position: relative;
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
  min-height: var(--sb-pad-height, 84px);
  padding: 6px 8px 9px 11px;
  overflow: hidden;
  border: 1px solid var(--sc-border-mute);
  border-radius: var(--sb-radius);
  background: var(--sb-pad-surface);
  background: color-mix(in srgb, var(--pad) 6%, var(--sb-pad-surface));
  box-shadow: inset 3px 0 0 var(--pad);
  color: var(--sc-text-primary);
  font: inherit;
  text-align: left;
  cursor: pointer;
  touch-action: manipulation;
  user-select: none;
  -webkit-tap-highlight-color: transparent;
  transition: background-color 0.12s ease, border-color 0.12s ease, box-shadow 0.12s ease;
}

.sb-pad:hover {
  border-color: color-mix(in srgb, var(--pad) 50%, var(--sc-border-mute));
}

.sb-pad:active:not(.is-editing) {
  background: color-mix(in srgb, var(--pad) 32%, var(--sb-pad-surface));
}

.sb-pad:focus-visible {
  outline: 2px solid var(--sb-accent);
  outline-offset: 1px;
}

.sb-pad.is-live {
  border-color: var(--pad);
  background: color-mix(in srgb, var(--pad) 22%, var(--sb-pad-surface));
  box-shadow: inset 3px 0 0 var(--pad), inset 0 0 0 1px color-mix(in srgb, var(--pad) 60%, transparent);
}

.sb-pad.is-live.is-playing {
  animation: sb-pad-hit 0.24s ease-out;
}

.sb-pad.is-selected {
  outline: 2px solid var(--sb-accent);
  outline-offset: 1px;
}

.sb-pad.is-editing {
  cursor: grab;
}

.sb-pad.is-missing .sb-pad__name {
  color: var(--sc-text-secondary);
}

.sb-pad__top,
.sb-pad__meta {
  display: flex;
  align-items: center;
  gap: 5px;
  min-width: 0;
  font-family: var(--sc-code-font, ui-monospace, SFMono-Regular, Menlo, Consolas, monospace);
  font-size: 10px;
  line-height: 1;
  letter-spacing: 0.04em;
  color: var(--sc-text-secondary);
  font-variant-numeric: tabular-nums;
}

.sb-pad__slot {
  opacity: 0.7;
}

.sb-pad__mode {
  display: inline-flex;
  align-items: center;
  gap: 2px;
}

.sb-pad__group {
  padding: 1px 3px;
  border: 1px solid color-mix(in srgb, var(--pad) 55%, var(--sc-border-mute));
  border-radius: 2px;
  color: var(--sc-text-primary);
}

.sb-pad__spacer {
  flex: 1;
}

.sb-pad__warn {
  color: var(--sb-danger);
}

.sb-pad__cue {
  color: var(--sb-cue);
}

.sb-pad__led {
  width: 7px;
  height: 7px;
  flex: none;
  border-radius: 1px;
  background: var(--sc-border-strong, var(--sc-border-mute));
}

.sb-pad.is-live .sb-pad__led {
  background: var(--sb-live);
  box-shadow: 0 0 6px var(--sb-live);
}

.sb-pad.is-loading .sb-pad__led,
.sb-pad.is-blocked .sb-pad__led {
  background: var(--sb-cue);
  box-shadow: none;
  animation: sb-led-blink 0.7s steps(2, start) infinite;
}

.sb-pad.is-error .sb-pad__led {
  background: var(--sb-danger);
}

.sb-pad__name {
  display: -webkit-box;
  flex: none;
  overflow: hidden;
  font-size: 13px;
  font-weight: 600;
  line-height: 1.25;
  overflow-wrap: anywhere;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
}

.sb-pad__meta {
  margin-top: auto;
}

.sb-pad__voices {
  color: var(--sc-text-primary);
}

.sb-pad__progress {
  position: absolute;
  left: 0;
  right: 0;
  bottom: 0;
  height: 3px;
  background: var(--pad);
  transform-origin: left center;
  pointer-events: none;
}

.sb-pad.is-cue:not(.is-live) .sb-pad__progress {
  background: var(--sb-cue);
}

@keyframes sb-pad-hit {
  from { filter: brightness(1.25); }
  to { filter: none; }
}

@keyframes sb-led-blink {
  to { visibility: hidden; }
}

@media (prefers-reduced-motion: reduce) {
  .sb-pad,
  .sb-pad.is-live.is-playing,
  .sb-pad.is-loading .sb-pad__led,
  .sb-pad.is-blocked .sb-pad__led {
    animation: none;
    transition: none;
  }
}
</style>
