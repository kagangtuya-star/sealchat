<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, useTemplateRef } from 'vue'
import { NButton, NIcon, useThemeVars } from 'naive-ui'
import { ArrowBackUp, Check, Marquee, PlayerPlay, X } from '@vicons/tabler'
import type { StageObjectTransform } from '@/views/theater/shared/stage-types'
import type { TextEffectConfig } from './text-effect-config'
import TextEffectFrame from './TextEffectFrame.vue'
import TextEffectView from './TextEffectView.vue'
import { useReducedTextMotion } from './text-effect-layer'

// Sits above everything on the real screen while the editor steps aside. `place` edits the
// frame over the live scene, `preview` only watches the local playback.
const props = defineProps<{
  mode: 'place' | 'preview'
  config: TextEffectConfig
  transform: StageObjectTransform
  resolveImage: (url: string, resourceId?: string) => string
  worldId?: string
  onDone: (transform?: StageObjectTransform) => void
  onReplay: () => void
}>()

const themeVars = useThemeVars()
const reduced = useReducedTextMotion()
const draft = ref({ ...props.transform })
const drawing = ref(false)
const frame = useTemplateRef<InstanceType<typeof TextEffectFrame>>('frame')

// Keys are taken before the page: focus may still belong to a hidden dialog's focus trap.
const onKeydown = (event: KeyboardEvent) => {
  if (event.isComposing) return
  if (event.key === 'Escape') drawing.value ? drawing.value = false : props.onDone()
  else if (event.key === 'Enter' && props.mode === 'place') props.onDone(draft.value)
  else if (!(props.mode === 'place' && frame.value?.nudge(event))) return
  event.preventDefault()
  event.stopImmediatePropagation()
}
onMounted(() => window.addEventListener('keydown', onKeydown, true))
onBeforeUnmount(() => window.removeEventListener('keydown', onKeydown, true))
</script>

<template>
  <div class="tfx-tool" :class="{ 'is-placing': mode === 'place' }" :style="{ '--tfx-accent': themeVars.primaryColor }" :data-overlay-hit="mode === 'place' ? '' : undefined">
    <template v-if="mode === 'place'">
      <TextEffectView :config="config" :transform="draft" :resolve-image="resolveImage" :reduced="reduced" :world-id="worldId" />
      <div class="tfx-tool__stage"><TextEffectFrame ref="frame" :transform="draft" :drawing="drawing" @update="draft = $event" @drawn="drawing = false" /></div>
    </template>
    <div class="tfx-tool__bar" data-overlay-hit role="toolbar" :aria-label="mode === 'place' ? '框选演出范围' : '屏幕预览'">
      <template v-if="mode === 'place'">
        <span>{{ drawing ? '拖动画出新的范围' : `${draft.width} × ${draft.height}` }}</span>
        <NButton size="small" quaternary @click="drawing = !drawing"><template #icon><NIcon :component="Marquee" /></template>重新框选</NButton>
        <NButton size="small" quaternary @click="draft = { ...transform }"><template #icon><NIcon :component="ArrowBackUp" /></template>重置</NButton>
        <NButton size="small" quaternary @click="onDone()">取消</NButton>
        <NButton size="small" type="primary" @click="onDone(draft)"><template #icon><NIcon :component="Check" /></template>完成</NButton>
      </template>
      <template v-else>
        <span>屏幕预览 · 仅你可见</span>
        <NButton size="small" quaternary @click="onReplay"><template #icon><NIcon :component="PlayerPlay" /></template>重播</NButton>
        <NButton size="small" type="primary" @click="onDone()"><template #icon><NIcon :component="X" /></template>停止并返回</NButton>
      </template>
    </div>
  </div>
</template>

<style scoped>
.tfx-tool { position: absolute; inset: 0; pointer-events: none; }
.tfx-tool.is-placing { pointer-events: auto; }
/* The same letterboxed 16:9 area the renderer scales into. */
.tfx-tool__stage { position: absolute; inset: 0; margin: auto; aspect-ratio: 16 / 9; width: min(100%, 100dvh * 16 / 9); }
.tfx-tool__bar { position: absolute; top: calc(env(safe-area-inset-top, 0px) + 12px); left: 50%; translate: -50% 0; max-width: calc(100vw - 24px); box-sizing: border-box; display: flex; flex-wrap: wrap; align-items: center; justify-content: center; gap: 4px; padding: 6px 8px 6px 14px; border: 1px solid var(--sc-border-strong); border-radius: 10px; color: var(--sc-text-primary); background: var(--sc-bg-elevated); box-shadow: 0 10px 30px rgba(0, 0, 0, .3); font-size: 13px; pointer-events: auto; }
.tfx-tool__bar > span { margin-right: 6px; font-variant-numeric: tabular-nums; }
</style>
