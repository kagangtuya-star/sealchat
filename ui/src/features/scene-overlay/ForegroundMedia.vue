<script lang="ts">
import alphaProbe from './alpha-probe.webm?url';

let alphaSupport: Promise<boolean> | undefined;
// canPlayType cannot distinguish an opaque decoder from one that preserves alpha.
export function supportsAlpha() {
  return alphaSupport ??= new Promise<boolean>(resolve => {
    const probe = document.createElement('video');
    const finish = (ok: boolean) => {
      if (!ok) alphaSupport = undefined;
      clearTimeout(timeout);
      probe.onloadeddata = probe.onerror = null;
      probe.removeAttribute('src');
      probe.load();
      resolve(ok);
    };
    const timeout = setTimeout(() => finish(false), 4000);
    probe.muted = probe.playsInline = true;
    probe.preload = 'auto';
    probe.onloadeddata = () => {
      const ctx = document.createElement('canvas').getContext('2d');
      try {
        ctx?.drawImage(probe, 0, 0);
        finish(ctx?.getImageData(0, 0, 1, 1).data[3] === 0);
      } catch { finish(false); }
    };
    probe.onerror = () => finish(false);
    probe.src = alphaProbe;
    probe.load();
  });
}
</script>

<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { useDocumentVisibility, useElementVisibility, usePreferredReducedMotion, useResizeObserver } from '@vueuse/core';
import { resolveAttachmentUrl } from '@/composables/useAttachmentResolver';
import type { GlassBackgroundSettings } from '@/composables/useGlassBackground';
import { buildBackgroundImageStyle, buildBackgroundOverlayStyle } from '@/utils/backgroundPresentation';
import { allowReducedMotionVideo, videoRetry } from './foreground';

const props = defineProps<{ settings: Readonly<GlassBackgroundSettings>; thumbnail?: boolean; viewer?: boolean }>();
const emit = defineEmits<{ fallback: [reason: string] }>();
const video = ref<HTMLVideoElement>();
const surface = ref<HTMLElement>();
const visible = useElementVisibility(surface);
const canvas = ref<HTMLCanvasElement>();
const visibility = useDocumentVisibility();
const motion = usePreferredReducedMotion();
const reduced = computed(() => motion.value === 'reduce' && !allowReducedMotionVideo.value);
const webm = computed(() => props.settings.mimeType === 'video/webm');
const playable = ref(false);
function fallback(reason: string) {
  playable.value = false;
  emit('fallback', reason);
}
watch([() => props.settings.attachmentId, webm, reduced, videoRetry], async ([, isVideo, paused], _, cleanup) => {
  let stale = false;
  cleanup(() => { stale = true; });
  fallback('');
  if (!isVideo || paused) return;
  const supported = await supportsAlpha();
  if (stale) return;
  if (supported) playable.value = true;
  else fallback('透明 WebM 检测未通过，已显示静态图');
}, { immediate: true });
const tiled = computed(() => props.settings.mode === 'tile');
const mediaStyle = computed(() => {
  const { backgroundBlur: blur, backgroundBrightness: brightness, saturation, backgroundOpacity } = props.settings;
  return {
    opacity: backgroundOpacity / 100,
    filter: blur || brightness !== 100 || saturation !== 100
      ? `blur(${blur}px) brightness(${brightness}%) saturate(${saturation}%)` : 'none',
  };
});
const imageStyle = computed(() => {
  const s = props.settings;
  const image = buildBackgroundImageStyle(webm.value ? s.fallbackAttachmentId : s.attachmentId, s, !props.viewer);
  return { ...image, ...(s.mode === 'stretch' ? { backgroundSize: '100% 100%' } : {}), ...mediaStyle.value };
});
const fit = computed(() => props.settings.mode === 'stretch' ? 'fill' : props.settings.mode === 'center' ? 'none' :
  props.settings.mode === 'contain' ? 'contain' : 'cover');

// Only tiled WebM needs compositing. One decoder, one pattern per decoded frame.
function paint() {
  const el = video.value, target = canvas.value;
  if (!el || !target || el.readyState < 2) return;
  const ctx = target.getContext('2d');
  const pattern = ctx?.createPattern(el, 'repeat');
  if (!ctx || !pattern) return;
  ctx.clearRect(0, 0, target.width, target.height);
  ctx.fillStyle = pattern;
  ctx.fillRect(0, 0, target.width, target.height);
}
useResizeObserver(canvas, ([entry]) => {
  if (!canvas.value || !entry) return;
  canvas.value.width = entry.contentRect.width;
  canvas.value.height = entry.contentRect.height;
  paint();
});
watch([video, visibility, tiled, visible], ([el, state, tile, inView], _, cleanup) => {
  if (!el || state !== 'visible' || !inView) return;
  let stopped = false;
  let frame = 0;
  const tick = () => {
    paint();
    frame = el.requestVideoFrameCallback(tick);
  };
  if (tile && typeof el.requestVideoFrameCallback === 'function') tick();
  else if (tile) el.addEventListener('timeupdate', paint);
  void el.play().catch(() => {
    if (!stopped && el.paused && !el.error) fallback('视频播放被阻止，已显示静态图');
  });
  cleanup(() => {
    stopped = true;
    el.pause();
    if (frame) el.cancelVideoFrameCallback(frame);
    el.removeEventListener('timeupdate', paint);
  });
}, { flush: 'post' });
</script>

<template>
  <div ref="surface" class="sc-foreground" aria-hidden="true" inert>
    <template v-if="webm && playable && (!thumbnail || visible)">
      <video ref="video" :key="settings.attachmentId" :src="resolveAttachmentUrl(settings.attachmentId, { fetchMeta: false })"
        :style="[mediaStyle, { objectFit: fit, visibility: tiled ? 'hidden' : 'visible' }]"
        muted loop playsinline disablepictureinpicture @error="fallback('视频加载或解码失败，已显示静态图')" />
      <canvas v-if="tiled" ref="canvas" :style="mediaStyle" />
    </template>
    <div v-else-if="!thumbnail || visible" :style="imageStyle" />
    <div v-if="settings.overlayOpacity" :style="buildBackgroundOverlayStyle(settings)" />
  </div>
</template>

<style scoped>
.sc-foreground, .sc-foreground > * { position: absolute; inset: 0; width: 100%; height: 100%; pointer-events: none; overflow: hidden; user-select: none; }
</style>
