<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import TextEffectView from './TextEffectView.vue'
import { textEffectTool, useReducedTextMotion, visibleTextEffects, type TextEffectSource } from './text-effect-layer'

const reduced = useReducedTextMotion()

// Panes move with the split handle and the sidebar, so forwarded text follows its frame.
const rects = ref(new Map<HTMLElement, DOMRect>())
const frames = computed(() => [...new Set(visibleTextEffects.value.flatMap(({ source }) => source.frame ? [source.frame] : []))])
const measure = () => { rects.value = new Map(frames.value.map((frame) => [frame, frame.getBoundingClientRect()])) }
const observer = new ResizeObserver(measure)
watch(frames, (list) => {
  observer.disconnect()
  list.forEach((frame) => observer.observe(frame))
  measure()
}, { immediate: true })
onMounted(() => window.addEventListener('resize', measure))
onBeforeUnmount(() => {
  observer.disconnect()
  window.removeEventListener('resize', measure)
})

const regionStyle = ({ frame, scope }: TextEffectSource) => {
  const rect = frame && rects.value.get(frame)
  if (rect) return { left: `${rect.left}px`, top: `${rect.top}px`, width: `${rect.width}px`, height: `${rect.height}px` }
  return { inset: '0', ...(scope === 'local' ? {} : { clipPath: `var(--presentation-text-${scope}-clip, none)` }) }
}
</script>

<template>
  <div v-for="{ key, playback, source } in visibleTextEffects" :key="key" class="tfx-region" :style="regionStyle(source)" inert data-text-effect>
    <TextEffectView :config="playback.config.text!" :transform="playback.object.transform" :reduced="reduced" :resolve-image="source.resolveImage" :world-id="source.worldId"
      :playback="{ durationMs: playback.config.durationMs, expiresAt: playback.expiresAt }" />
  </div>
  <component :is="textEffectTool.component" v-if="textEffectTool" v-bind="textEffectTool.props" />
</template>

<style scoped>
.tfx-region { position: absolute; overflow: hidden; pointer-events: none; }
</style>
