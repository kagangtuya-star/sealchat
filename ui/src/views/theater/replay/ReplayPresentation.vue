<script setup lang="ts">
import { computed, defineAsyncComponent } from 'vue'
import { normalizeGlassBackgroundSettings } from '@/composables/useGlassBackground'
import { normalizeParticles } from '@/features/scene-overlay/particles'
import type { ScreenBoardDocument } from '@/features/screen-drawing/types'
import { buildPublicReplayAssetUrl, fetchReplayPresentationMedia } from './replay-api'
import type { ReplayLayers } from './replay-engine'

const ForegroundMedia = defineAsyncComponent(() => import('@/features/scene-overlay/ForegroundMedia.vue'))
const ParticleHost = defineAsyncComponent(() => import('@/features/scene-overlay/ParticleHost.vue'))
const PresentationBoard = defineAsyncComponent(() => import('@/features/presentation/PresentationBoard.vue'))
const props = defineProps<{ layers: ReplayLayers; transitionMs: number; worldId: string; take: string; slug: string }>()
const glass = (name: 'background' | 'foreground') => computed(() => {
  const preset = props.layers[name]
  if (!preset) return
  const settings = normalizeGlassBackgroundSettings({
    ...(typeof preset.settings === 'object' ? preset.settings : {}),
    enabled: true, attachmentId: preset.attachmentId,
  }, name === 'foreground')
  if (!settings.attachmentId) return
  if (props.slug) {
    settings.attachmentId = buildPublicReplayAssetUrl(props.slug, 'glass', settings.attachmentId)
    if (settings.fallbackAttachmentId) settings.fallbackAttachmentId = buildPublicReplayAssetUrl(props.slug, 'glass', settings.fallbackAttachmentId)
  }
  return settings
})
const background = glass('background')
const foreground = glass('foreground')
const particles = computed(() => {
  const settings = props.layers.particles?.settings
  return normalizeParticles(settings && typeof settings === 'object' && 'overlays' in settings ? settings.overlays : [])
    .filter(item => item.enabled && item.opacity > 0)
})
const board = computed(() => props.layers.board?.document as ScreenBoardDocument | undefined)
const load = (kind: 'board' | 'particle') => (id: string, signal: AbortSignal) =>
  fetchReplayPresentationMedia(props.worldId, props.take, props.slug, kind, id, signal)
const loadImage = load('board')
const loadMedia = load('particle')
</script>

<template>
  <div class="replay-presentation" inert aria-hidden="true" :style="{ '--enter': `${transitionMs}ms` }">
    <ForegroundMedia v-if="background" :key="`bg:${background.attachmentId}`" class="backdrop" :settings="background" viewer />
    <ParticleHost v-if="particles.length" :key="`particles:${layers.particles?.id}`" :preview="particles" :load-media="loadMedia" />
    <ForegroundMedia v-if="foreground" :key="`fg:${foreground.attachmentId}`" :settings="foreground" viewer />
    <PresentationBoard v-if="board" :key="`${layers.board?.id}:${layers.board?.revision}`"
      :world-id="worldId" board="replay" :document="board" :load-image="loadImage" :style="{ animationDuration: 'var(--enter)' }" />
  </div>
</template>

<style scoped>
.replay-presentation { position: absolute; inset: 0; pointer-events: none; }
.replay-presentation > :not(.wp-board, .backdrop) { z-index: 880; }
.replay-presentation > .wp-board { z-index: 890; }
@media (prefers-reduced-motion: no-preference) {
  .replay-presentation > :not(.wp-board) { animation: enter var(--enter) ease-out; }
}
@keyframes enter { from { opacity: 0; } }
</style>
