<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, useTemplateRef, watch } from 'vue'
import { useElementVisibility } from '@vueuse/core'
import { nanoid } from 'nanoid'
import { createDefaultTextEffectConfig, normalizeTextEffectConfig, type TextEffectConfig } from '@/features/text-effect/text-effect-config'
import { useReducedTextMotion } from '@/features/text-effect/text-effect-layer'
import TextEffectView from '@/features/text-effect/TextEffectView.vue'
import PerformanceEffectPreview from '@/views/chat/components/inputs/PerformanceEffectPreview.vue'
import type { StageObjectTransform } from '@/views/theater/shared/stage-types'
import { textEffectTemplates } from './index'
import type { TextEffectTemplate } from './types'

// Shows a template with the real renderers under a private draft ID, so neither the stored
// template nor other instances of it notice. `js` runs as given: pass '' unless it may run.
export interface TextEffectStageContext {
  config: TextEffectConfig
  transform: StageObjectTransform
  durationMs: number
  worldId: string
  resolveImage: (url: string, resourceId?: string) => string
}
const props = defineProps<{
  template: Pick<TextEffectTemplate, 'kind' | 'name' | 'css' | 'js' | 'jsHash'>
  text?: string
  /** The presentation being edited, instead of a sample. */
  stage?: TextEffectStageContext
}>()

const id = `draft_${nanoid(16)}`
const root = useTemplateRef<HTMLElement>('root')
const visible = useElementVisibility(root)
const reduced = useReducedTextMotion()
const error = computed(() => textEffectTemplates.errors.get(id) ?? '')

watch(() => props.template, ({ kind, name, css, js, jsHash }) => {
  textEffectTemplates.setDraft({ id, kind, name, css, js, jsHash })
}, { immediate: true })

const attrs = { effect: null, enterMode: 'normal' as const, enterSpeed: 5, toneIntensity: 0, scale: null, customEffectId: id }

const sampleTransform: StageObjectTransform = { x: 960, y: 540, width: 1920, height: 1080, rotation: 0, scaleX: 1, scaleY: 1, order: 0, z: 0 }
const sample = (text: string) => {
  const base = createDefaultTextEffectConfig()
  return normalizeTextEffectConfig({
    ...base,
    doc: { type: 'doc', content: [{ type: 'paragraph', content: text ? [{ type: 'text', text }] : [] }] },
    layout: { ...base.layout, fontSize: 400 },
    timing: { mode: 'auto', enter: { effect: 'none', durationMs: 0 }, exit: { effect: 'none', durationMs: 0 } },
  })
}
const config = computed(() => normalizeTextEffectConfig({ ...(props.stage?.config ?? sample(props.text || '文字演出')), customTemplateId: id }))
const durationMs = computed(() => props.stage?.durationMs ?? 4000)

const run = ref(0)
const playback = ref<{ durationMs: number, expiresAt: number }>()
let timer: ReturnType<typeof setTimeout> | undefined
/** Mounts the text again, which ends the previous script first. */
const replay = () => {
  clearTimeout(timer)
  run.value += 1
  if (props.template.kind !== 'stage') return
  playback.value = reduced.value ? undefined : { durationMs: durationMs.value, expiresAt: Date.now() + durationMs.value }
  if (playback.value) timer = setTimeout(replay, durationMs.value + 300)
}
onMounted(() => watch([visible, durationMs, reduced, () => props.text, () => props.stage?.config], ([shown]) => {
  if (shown) replay()
  else clearTimeout(timer)
}, { immediate: true }))
onBeforeUnmount(() => {
  clearTimeout(timer)
  textEffectTemplates.removeDraft(id)
})
defineExpose({ replay, error })
</script>

<template>
  <div ref="root" class="fxt-preview" :class="`is-${template.kind}`">
    <template v-if="visible">
      <PerformanceEffectPreview v-if="template.kind === 'inline'" :key="run" class="fxt-preview__inline" :attrs="attrs" :text="text || '文字演出'" />
      <TextEffectView v-else :key="`stage:${run}`" :config="config" :transform="stage?.transform ?? sampleTransform" :playback="playback" :reduced="reduced"
        :resolve-image="stage?.resolveImage ?? (() => '')" :world-id="stage?.worldId" />
    </template>
  </div>
</template>

<style scoped>
.fxt-preview { position: relative; display: grid; place-items: center; min-width: 0; overflow: hidden; }
.fxt-preview.is-stage { background: linear-gradient(160deg, #2b3440, #171c24); }
.fxt-preview__inline { max-width: 100%; font-size: inherit; line-height: 1.6; }
</style>
