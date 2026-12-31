<script setup lang="ts">
import { computed } from 'vue'
import { urlBase } from '@/stores/_config'
import TheaterEffectOverlay from '@/views/theater/effects/TheaterEffectOverlay.vue'
import type { TheaterEffectPlayback } from '@/views/theater/effects/theater-effect-runtime'
import type { StageImageRef } from '@/views/theater/shared/stage-types'
import { resolveTheaterStageMediaLocation } from '@/views/theater/stage/stage-media'
import { isTextPlayback, useTextEffectSource } from '@/features/text-effect/text-effect-layer'
import { createTextImageResolver } from '@/features/text-effect/text-effect-media'

// Elevated overlays sit above open consoles and modals so admins can see what they play.
// Text is published to the shared text layer; every other kind is drawn here.
const props = defineProps<{
  worldId: string
  publicReplaySlug?: string
  playbacks: TheaterEffectPlayback[]
  elevated?: boolean
  viewerMedia?: Map<string, string>
  textScope?: 'world' | 'channel' | 'local'
  /** The parent window draws this window's text instead. */
  textForwarded?: boolean
}>()
const others = computed(() => props.playbacks.filter(playback => !isTextPlayback(playback)))
const resolveText = createTextImageResolver(props.worldId, props.viewerMedia)
useTextEffectSource(computed(() => props.textForwarded ? [] : props.playbacks), () => ({
  scope: props.textScope ?? 'local', worldId: props.worldId, resolveImage: resolveText,
}))
const resolveMedia = (image: StageImageRef) => {
  if (props.viewerMedia && image.url.includes('/theater/resources/')) {
    const url = props.viewerMedia.get(image.url)
    return url ? { url, managed: false, sourceKind: image.mimeType?.startsWith('video/') ? 'video' as const : 'image' as const } : null
  }
  return resolveTheaterStageMediaLocation(image, { worldId: props.worldId, channelId: '', scopeType: 'world', urlBase, publicReplaySlug: props.publicReplaySlug })
}
</script>

<template>
  <Teleport to="body">
    <div v-if="others.length" class="world-presentation-overlay" :class="{ 'is-elevated': elevated }" aria-hidden="true" inert>
      <TheaterEffectOverlay :playbacks="others" :resolve-media="resolveMedia" />
    </div>
  </Teleport>
</template>

<style scoped>
.world-presentation-overlay {
  position: fixed;
  inset: 0;
  z-index: 900;
  pointer-events: none;
}
.world-presentation-overlay.is-elevated { z-index: 4000; }
</style>
