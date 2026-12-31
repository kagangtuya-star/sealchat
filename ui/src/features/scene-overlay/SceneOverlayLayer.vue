<script setup lang="ts">
import { defineAsyncComponent } from 'vue';
import { NDialogProvider, NMessageProvider } from 'naive-ui';
import type { ScreenOverlayAppContext } from '@/features/screen-overlay/types';
import { externalContext } from '@/composables/useWorldGlassBackground';
import { effective, independentPanes, scenePanelOpen, sceneChannels, temporarilyHidden } from './foreground';
import ForegroundMedia from './ForegroundMedia.vue';
import { useDocumentVisibility } from '@vueuse/core';
import { visibleParticles } from './particles';
import { liveScene } from '@/features/presentation/scene';
import { textEffectTool, visibleTextEffects } from '@/features/text-effect/text-effect-layer';

const props = defineProps<{ overlay: ScreenOverlayAppContext }>();
const target = props.overlay.portalTarget();
const Panel = defineAsyncComponent(() => import('@/views/chat/components/GlassBackgroundPanel.vue'));
const ParticleHost = defineAsyncComponent(() => import('./ParticleHost.vue'));
const TextEffectLayer = defineAsyncComponent(() => import('@/features/text-effect/TextEffectLayer.vue'));
const visibility = useDocumentVisibility();
</script>

<template>
  <ParticleHost v-if="!independentPanes && overlay.state.visible && visibility === 'visible' && visibleParticles.length"
    :key="liveScene?.layers.particles?.execution" class="sc-layer-enter" :style="{ clipPath: 'var(--presentation-particles-clip, none)', animationDuration: `${liveScene?.transitionMs || 0}ms` }" />
  <ForegroundMedia v-if="!independentPanes && !temporarilyHidden && effective.enabled && effective.attachmentId" :settings="effective"
    :key="effective.attachmentId" class="sc-layer-enter" :style="{ clipPath: 'var(--presentation-foreground-clip, none)', animationDuration: `${liveScene?.transitionMs || 0}ms` }" />
  <TextEffectLayer v-if="visibleTextEffects.length || textEffectTool" />
  <NMessageProvider v-if="scenePanelOpen && target" :to="target">
    <NDialogProvider :to="target">
      <Panel :portal="target" :world-id="externalContext?.worldId" :channel-id="externalContext?.channelId"
        :channel-tree="sceneChannels" @close="scenePanelOpen = false" />
    </NDialogProvider>
  </NMessageProvider>
</template>

<style>
.sc-screen-overlay:has(.sc-glass-settings-panel) > .n-modal-container { pointer-events: auto; }
@media (prefers-reduced-motion: no-preference) {
  .sc-layer-enter { animation-name: sc-overlay-enter; }
}
@keyframes sc-overlay-enter { from { opacity: 0; } }
</style>
