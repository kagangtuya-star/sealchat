<script setup lang="ts">
import { computed, defineAsyncComponent, ref, shallowRef, watch } from 'vue'
import { normalizeGlassBackgroundSettings } from '@/composables/useGlassBackground'
import { backgroundWorld, foregroundWorld } from '@/composables/useWorldGlassBackground'
import ForegroundMedia from '@/features/scene-overlay/ForegroundMedia.vue'
import { normalizeParticles, particleWorld } from '@/features/scene-overlay/particles'
import { getDraft } from '@/features/screen-drawing/api'
import type { ScreenDraft } from '@/features/screen-drawing/types'
import type { Catalog, Layer, Selection } from './composition'

const props = defineProps<{ worldId: string; selections: Record<Layer, Selection>; catalog: Catalog; transitionMs?: number }>()
const ParticleHost = defineAsyncComponent(() => import('@/features/scene-overlay/ParticleHost.vue'))
const PresentationBoard = defineAsyncComponent(() => import('./PresentationBoard.vue'))
const select = (key: Layer) => {
  const choice = props.selections[key]
  if (choice.mode === 'set') return choice.presetId
  if (choice.mode !== 'default' || key === 'board') return ''
  const state = key === 'background' ? backgroundWorld.worldGlassState.value :
    key === 'foreground' ? foregroundWorld.worldGlassState.value : particleWorld.value
  return state?.worldId === props.worldId && state.enabled ? state.preset?.id : ''
}
const glass = (key: 'background' | 'foreground') => {
  const p = props.catalog[key].find(p => p.id === select(key))
  return p && normalizeGlassBackgroundSettings({ ...p.settings, attachmentId: p.attachmentId, enabled: true }, key === 'foreground')
}
const background = computed(() => glass('background'))
const foreground = computed(() => glass('foreground'))
const particles = computed(() => normalizeParticles(props.catalog.particles.find(p => p.id === select('particles'))?.settings.overlays)
  .filter(item => item.enabled && item.opacity > 0))
const board = shallowRef<ScreenDraft>()
const failed = ref(false)
watch(() => select('board'), async (id, _, cleanup) => {
  let stale = false
  cleanup(() => { stale = true })
  board.value = undefined
  failed.value = false
  if (!id || !props.catalog.board.some(p => p.id === id)) return
  try {
    const data = await getDraft(props.worldId, id)
    if (!stale && data.scope === 'shared') board.value = data
  } catch { if (!stale) failed.value = true }
}, { immediate: true })
</script>

<template>
  <div class="preview" aria-label="本地预览" :style="{ '--wp-transition': `${transitionMs || 0}ms` }">
    <ForegroundMedia v-if="background" :key="`bg:${select('background')}`" :settings="background" />
    <ParticleHost v-if="particles.length" :key="`p:${select('particles')}`" :preview="particles" />
    <ForegroundMedia v-if="foreground" :key="`fg:${select('foreground')}`" :settings="foreground" />
    <PresentationBoard v-if="board?.document" :key="board.id" :world-id="worldId" :board="board.id" :document="board.document" />
    <span v-if="failed">画板加载失败</span>
  </div>
</template>

<style scoped>
.preview { position: relative; overflow: hidden; isolation: isolate; width: 100%; aspect-ratio: 16/9; background: var(--sc-bg-page); }
.preview span { position: absolute; inset: 45% 0 auto; text-align: center; }
@media (prefers-reduced-motion: no-preference) { .preview > * { animation: enter var(--wp-transition); } }
@keyframes enter { from { opacity: 0; } }
</style>
