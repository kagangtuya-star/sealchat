<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import type { StageObjectTransform } from '@/views/theater/shared/stage-types'
import { THEATER_EFFECT_DESIGN_HEIGHT, THEATER_EFFECT_DESIGN_WIDTH } from '@/views/theater/effects/theater-effect-types'
import {
  moveTheaterEffectFrame, resizeTheaterEffectFrame, snapTheaterEffectValue, THEATER_EFFECT_SNAP_DISTANCE,
  type TheaterEffectFrameBox, type TheaterEffectFrameHandle,
} from '@/views/theater/effects/theater-effect-position'

// Placement handles over a 16:9 stage. The same component sits on the editor canvas and
// on the real screen; only its rendered size differs.
const props = defineProps<{
  transform: StageObjectTransform
  disabled?: boolean
  /** Every drag draws a new frame, even one that starts on the current frame. */
  drawing?: boolean
}>()
const emit = defineEmits<{ update: [transform: StageObjectTransform], drawn: [] }>()

const MIN_WIDTH = 80
const MIN_HEIGHT = 40
const handles: TheaterEffectFrameHandle[] = ['nw', 'n', 'ne', 'e', 'se', 's', 'sw', 'w']
const root = ref<HTMLElement>()
const width = ref(THEATER_EFFECT_DESIGN_WIDTH)
const guides = ref<{ x: number | null, y: number | null }>({ x: null, y: null })
const active = ref(false)
let gesture: { id: number, type: 'move' | 'draw' | TheaterEffectFrameHandle, x: number, y: number, start: StageObjectTransform, moved: boolean } | undefined

const observer = new ResizeObserver(([entry]) => { width.value = Math.max(1, entry.contentRect.width) })
onMounted(() => observer.observe(root.value!))
onBeforeUnmount(() => observer.disconnect())

const point = (event: PointerEvent) => {
  const rect = root.value!.getBoundingClientRect()
  return {
    x: ((event.clientX - rect.left) / rect.width) * THEATER_EFFECT_DESIGN_WIDTH,
    y: ((event.clientY - rect.top) / rect.height) * THEATER_EFFECT_DESIGN_HEIGHT,
  }
}
const apply = (box: TheaterEffectFrameBox, rotation = props.transform.rotation) => emit('update', {
  ...props.transform, rotation,
  x: Math.round(box.x), y: Math.round(box.y), width: Math.round(box.width), height: Math.round(box.height),
})

const down = (event: PointerEvent) => {
  if (props.disabled || event.button !== 0 || gesture) return
  const target = event.target as HTMLElement
  const type = props.drawing ? 'draw' : target.dataset.handle as TheaterEffectFrameHandle | undefined
    ?? (target.closest('[data-frame]') ? 'move' : 'draw')
  gesture = { id: event.pointerId, type, ...point(event), start: { ...props.transform }, moved: false }
  root.value!.setPointerCapture(event.pointerId)
  root.value!.focus({ preventScroll: true })
  event.preventDefault()
}
const move = (event: PointerEvent) => {
  if (!gesture || event.pointerId !== gesture.id) return
  const at = point(event)
  const dx = at.x - gesture.x
  const dy = at.y - gesture.y
  const threshold = (4 * THEATER_EFFECT_DESIGN_WIDTH) / width.value
  if (!gesture.moved && Math.hypot(dx, dy) < threshold) return
  gesture.moved = active.value = true
  // Alt places freely.
  const snap = event.altKey ? 0 : THEATER_EFFECT_SNAP_DISTANCE
  if (gesture.type === 'move') {
    const next = moveTheaterEffectFrame(gesture.start, gesture.start.x + dx, gesture.start.y + dy, snap)
    guides.value = next.guides
    apply(next.box)
  } else if (gesture.type === 'draw') {
    const clampX = (value: number) => snapTheaterEffectValue(Math.min(THEATER_EFFECT_DESIGN_WIDTH, Math.max(0, value)), [0, 960, 1920], snap)
    const clampY = (value: number) => snapTheaterEffectValue(Math.min(THEATER_EFFECT_DESIGN_HEIGHT, Math.max(0, value)), [0, 540, 1080], snap)
    const x1 = clampX(gesture.x)
    const y1 = clampY(gesture.y)
    const w = Math.max(MIN_WIDTH, Math.abs(clampX(at.x) - x1))
    const h = Math.max(MIN_HEIGHT, Math.abs(clampY(at.y) - y1))
    apply({ x: x1 + (dx < 0 ? -w : w) / 2, y: y1 + (dy < 0 ? -h : h) / 2, width: w, height: h }, 0)
  } else {
    const next = resizeTheaterEffectFrame(gesture.start, gesture.type, dx, dy, {
      minWidth: MIN_WIDTH, minHeight: MIN_HEIGHT, snap, rotation: gesture.start.rotation,
    })
    guides.value = next.guides
    apply(next.box)
  }
}
const finish = (event: PointerEvent) => {
  if (!gesture || event.pointerId !== gesture.id) return
  const { type, moved, start } = gesture
  gesture = undefined
  active.value = false
  guides.value = { x: null, y: null }
  if (event.type === 'pointercancel') emit('update', start)
  else if (moved && type === 'draw') emit('drawn')
}

/** Arrow keys move, with Ctrl they resize; Shift takes bigger steps. Returns whether it was handled. */
const nudge = (event: KeyboardEvent) => {
  const step = event.shiftKey ? 10 : 1
  const [dx, dy] = ({ ArrowLeft: [-step, 0], ArrowRight: [step, 0], ArrowUp: [0, -step], ArrowDown: [0, step] } as Record<string, number[]>)[event.key] ?? []
  if (dx === undefined || props.disabled || event.isComposing) return false
  const { transform: t } = props
  if (event.ctrlKey || event.metaKey) apply({ x: t.x, y: t.y, width: Math.max(MIN_WIDTH, t.width + dx * 2), height: Math.max(MIN_HEIGHT, t.height + dy * 2) })
  else apply({ ...t, x: t.x + dx, y: t.y + dy })
  event.preventDefault()
  return true
}
defineExpose({ nudge })

const percent = (value: number, stage: number) => `${(value / stage) * 100}%`
const boxStyle = computed(() => {
  const t = props.transform
  return {
    left: percent(t.x - t.width / 2, THEATER_EFFECT_DESIGN_WIDTH),
    top: percent(t.y - t.height / 2, THEATER_EFFECT_DESIGN_HEIGHT),
    width: percent(t.width, THEATER_EFFECT_DESIGN_WIDTH),
    height: percent(t.height, THEATER_EFFECT_DESIGN_HEIGHT),
    transform: `rotate(${t.rotation}deg)`,
  }
})
</script>

<template>
  <div ref="root" class="tfx-placement" :class="{ 'is-disabled': disabled }" tabindex="0" role="group"
    aria-label="演出范围：拖动移动，拖边角缩放，在空白处拖动重新框选，方向键微调"
    @pointerdown="down" @pointermove="move" @pointerup="finish" @pointercancel="finish" @keydown="nudge">
    <i v-if="guides.x !== null" class="tfx-placement__guide is-x" :style="{ left: percent(guides.x, 1920) }" />
    <i v-if="guides.y !== null" class="tfx-placement__guide is-y" :style="{ top: percent(guides.y, 1080) }" />
    <div v-show="!drawing || active" class="tfx-placement__box" data-frame :style="boxStyle">
      <template v-if="!disabled">
        <span v-for="handle in handles" :key="handle" class="tfx-placement__handle" :class="`is-${handle}`" :data-handle="handle" />
      </template>
      <output v-if="active">{{ transform.width }} × {{ transform.height }}</output>
    </div>
  </div>
</template>

<style scoped>
.tfx-placement { position: absolute; inset: 0; outline: none; cursor: crosshair; touch-action: none; user-select: none; }
.tfx-placement.is-disabled { pointer-events: none; }
.tfx-placement__box { position: absolute; box-sizing: border-box; outline: 1.5px dashed var(--tfx-accent, #38bdf8); cursor: move; }
.tfx-placement:focus-visible .tfx-placement__box { outline-style: solid; }
.tfx-placement__handle { position: absolute; width: 11px; height: 11px; margin: -6px; box-sizing: border-box; border: 2px solid var(--tfx-accent, #38bdf8); border-radius: 3px; background: #fff; }
.tfx-placement__handle::after { position: absolute; inset: -8px; content: ''; }
.is-n, .is-s { left: 50%; cursor: ns-resize; }
.is-e, .is-w { top: 50%; cursor: ew-resize; }
.is-n, .is-ne, .is-nw { top: 0; }
.is-s, .is-se, .is-sw { top: 100%; }
.is-w, .is-nw, .is-sw { left: 0; }
.is-e, .is-ne, .is-se { left: 100%; }
.is-nw, .is-se { cursor: nwse-resize; }
.is-ne, .is-sw { cursor: nesw-resize; }
.tfx-placement__box output { position: absolute; top: 6px; left: 6px; padding: 2px 6px; border-radius: 4px; color: #fff; background: rgba(15, 23, 42, .8); font-size: 11px; font-variant-numeric: tabular-nums; }
.tfx-placement__guide { position: absolute; background: #f43f5e; pointer-events: none; }
.tfx-placement__guide.is-x { top: 0; bottom: 0; width: 1px; }
.tfx-placement__guide.is-y { right: 0; left: 0; height: 1px; }
</style>
