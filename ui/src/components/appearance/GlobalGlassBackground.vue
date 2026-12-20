<script setup lang="ts">
import { computed } from 'vue';
import { useChatStore } from '@/stores/chat';
import { liveScene } from '@/features/presentation/scene';
import { useGlassBackground, useGlassBackgroundRuntime } from '@/composables/useGlassBackground';
import { useWorldGlassBackgroundRuntime } from '@/composables/useWorldGlassBackground';
import { useSceneOverlayRuntime } from '@/features/scene-overlay/foreground';
import { buildBackgroundImageStyle, buildBackgroundOverlayStyle } from '@/utils/backgroundPresentation';

const { effectiveSettings: settings } = useGlassBackground();
const chat = useChatStore();
const presentation = computed(() => ({
  mode: settings.value.mode, opacity: settings.value.backgroundOpacity, blur: settings.value.backgroundBlur,
  brightness: settings.value.backgroundBrightness, overlayColor: settings.value.overlayColor, overlayOpacity: settings.value.overlayOpacity,
}));
useGlassBackgroundRuntime();
useWorldGlassBackgroundRuntime();
useSceneOverlayRuntime();
const imageStyle = computed(() => ({
  ...buildBackgroundImageStyle(settings.value.attachmentId, { ...presentation.value, blur: 0 }, !chat.observerMode),
  inset: 0,
}));
const blurStyle = computed(() => ({
  backdropFilter: `blur(${settings.value.backgroundBlur}px)`,
  WebkitBackdropFilter: `blur(${settings.value.backgroundBlur}px)`,
}));
const overlayStyle = computed(() => buildBackgroundOverlayStyle(presentation.value));
</script>

<template>
  <div v-if="settings.enabled && settings.attachmentId" :key="settings.attachmentId" class="sc-global-glass-background" aria-hidden="true"
    :style="{ animationDuration: `${liveScene?.transitionMs || 0}ms` }">
    <div class="sc-global-glass-background__image" :style="imageStyle" />
    <div v-if="settings.backgroundBlur > 0" class="sc-global-glass-background__blur" :style="blurStyle" />
    <div v-if="overlayStyle" class="sc-global-glass-background__overlay" :style="overlayStyle" />
  </div>
</template>

<style scoped>
.sc-global-glass-background { position: fixed; inset: 0; z-index: -1; overflow: hidden; pointer-events: none; clip-path: var(--presentation-background-clip, none); }
:global(html[data-inherit-background] .sc-global-glass-background) { display: none; }
:global(html[data-inherit-background][data-sc-glass-background] :is(body, #app, .sc-embed-root)) { background: transparent !important; }
:global(html[data-inherit-background][data-sc-glass-background]) { background: transparent !important; }
.sc-global-glass-background__image, .sc-global-glass-background__blur, .sc-global-glass-background__overlay { position: absolute; inset: 0; }
.sc-global-glass-background__blur { pointer-events: none; }
@media (prefers-reduced-motion: no-preference) {
  .sc-global-glass-background { animation-name: sc-enter; }
}
@keyframes sc-enter { from { opacity: 0; } }
</style>
