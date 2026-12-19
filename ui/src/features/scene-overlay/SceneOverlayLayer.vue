<script setup lang="ts">
import { defineAsyncComponent } from 'vue';
import { NDialogProvider, NMessageProvider } from 'naive-ui';
import type { ScreenOverlayAppContext } from '@/features/screen-overlay/types';
import { externalContext } from '@/composables/useWorldGlassBackground';
import { effective, scenePanelOpen, sceneChannels, temporarilyHidden } from './foreground';
import ForegroundMedia from './ForegroundMedia.vue';
import { useDocumentVisibility } from '@vueuse/core';
import { visibleParticles } from './particles';

const props = defineProps<{ overlay: ScreenOverlayAppContext }>();
const target = props.overlay.portalTarget();
const Panel = defineAsyncComponent(() => import('@/views/chat/components/GlassBackgroundPanel.vue'));
const ParticleHost = defineAsyncComponent(() => import('./ParticleHost.vue'));
const visibility = useDocumentVisibility();
</script>

<template>
  <ParticleHost v-if="overlay.state.visible && visibility === 'visible' && visibleParticles.length" />
  <ForegroundMedia v-if="!temporarilyHidden && effective.enabled && effective.attachmentId" :settings="effective" />
  <NMessageProvider v-if="scenePanelOpen && target" :to="target">
    <NDialogProvider :to="target">
      <Panel :portal="target" :world-id="externalContext?.worldId" :channel-id="externalContext?.channelId"
        :channel-tree="sceneChannels" @close="scenePanelOpen = false" />
    </NDialogProvider>
  </NMessageProvider>
</template>

<style>
.sc-screen-overlay:has(.sc-glass-settings-panel) > .n-modal-container { pointer-events: auto; }
</style>
