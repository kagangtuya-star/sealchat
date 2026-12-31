<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, shallowReactive, watch } from 'vue';
import { usePreferredReducedMotion } from '@vueuse/core';
import { api } from '@/stores/_config';
import { readViewerAsset, type Viewer } from '@/features/presentation/world-presentation-api';
import { registerBuiltInSceneOverlayEffects } from '@/views/theater/overlays/effects';
import { registerBuiltInSceneOverlayRenderers } from '@/views/theater/overlays/renderers';
import { SceneOverlayRuntime } from '@/views/theater/overlays/scene-overlay-runtime';
import { frameScheduler } from '@/views/theater/overlays/canvas/canvas-scheduler';
import type { StageSceneOverlayBinding } from '@/views/theater/shared/stage-types';
import { effective, temporarilyHidden } from './foreground';
import { motion, playbackNote, quality, visibleParticles as liveParticles, type Particle } from './particles';
import { supportsAlpha } from './ForegroundMedia.vue';

registerBuiltInSceneOverlayEffects();
registerBuiltInSceneOverlayRenderers();
const props = defineProps<{ preview?: Particle[]; viewer?: Viewer; loadMedia?: (id: string, signal: AbortSignal) => Promise<Blob> }>();
const visibleParticles = computed(() => props.preview ?? liveParticles.value);
const surface = ref<HTMLElement>();
const preference = usePreferredReducedMotion();
const reduced = computed(() => motion.value === 'reduced' || (motion.value === 'system' && preference.value === 'reduce'));
const constrained = frameScheduler.constrained;
const low = computed(() => quality.value === 'low');
const alpha = ref<boolean>();
const failed = shallowReactive(new Set<string>());
const urls = shallowReactive(new Map<string, string>());
const requests = new Map<string, AbortController>();
let disposed = false;
let runtime: SceneOverlayRuntime | undefined;

const assets = computed(() => {
  const selected = new Map<string, string>();
  let slots = constrained || low.value ? 1 : 2;
  if (!temporarilyHidden.value && effective.value.enabled && effective.value.mimeType === 'video/webm' && effective.value.attachmentId) slots--;
  for (const { id, media } of visibleParticles.value) {
    if (!media) continue;
    const video = media.mimeType === 'video/webm';
    const play = video && !reduced.value && slots > 0 && !failed.has(media.attachmentId) && alpha.value !== false;
    if (play) slots--;
    const key = !video || (play && alpha.value) ? media.attachmentId : play ? undefined : media.fallbackAttachmentId;
    if (key && !failed.has(key)) selected.set(id, key);
  }
  return selected;
});

function fail(id: string) {
  if (disposed) return;
  failed.add(id);
}
async function load(id: string) {
  const controller = new AbortController();
  requests.set(id, controller);
  try {
    const blob = props.loadMedia ? await props.loadMedia(id, controller.signal) :
      props.viewer ? await readViewerAsset(props.viewer, 'particles', id, controller.signal) :
      (await api.get<Blob>(`api/v1/scene-overlay/media/${encodeURIComponent(id)}`, {
      responseType: 'blob', signal: controller.signal,
    })).data;
    if (!controller.signal.aborted) urls.set(id, URL.createObjectURL(blob));
  } catch {
    if (!controller.signal.aborted) fail(id);
  } finally {
    if (requests.get(id) === controller) requests.delete(id);
  }
}
function releaseExcept(keep: Set<string>) {
  for (const [key, controller] of requests) if (!keep.has(key)) {
    controller.abort();
    requests.delete(key);
  }
  for (const [key, url] of urls) if (!keep.has(key)) {
    urls.delete(key);
    URL.revokeObjectURL(url);
  }
}
watch(assets, selected => {
  for (const id of failed) {
    if (!visibleParticles.value.some(b => b.media?.attachmentId === id || b.media?.fallbackAttachmentId === id)) failed.delete(id);
  }
  const keep = new Set(selected.values());
  releaseExcept(keep);
  for (const id of keep) if (!urls.has(id) && !requests.has(id)) void load(id);
  const videos = visibleParticles.value.filter(b => b.media?.mimeType === 'video/webm');
  if (videos.length && !reduced.value && alpha.value === undefined) {
    void supportsAlpha().then(ok => { if (!disposed) alpha.value = ok; });
  }
  if (!props.preview) playbackNote.value = failed.size ? '部分素材加载失败，已尝试静态回退' :
    videos.some(b => selected.get(b.id) !== b.media?.attachmentId) && (reduced.value || alpha.value !== undefined)
      ? '部分动态素材已使用静态图' : '';
}, { immediate: true });

const bindings = computed(() => {
  const result: StageSceneOverlayBinding[] = [];
  const effects = visibleParticles.value;
  const lights = effects.filter(b => b.effectId.startsWith('lighting.')).length;
  const flashes = effects.filter(b => b.effectId.startsWith('special.')).length;
  for (const { media, ...b } of effects) {
    const binding: StageSceneOverlayBinding = { ...b, layer: 'aboveCharacters' };
    // The top layer has no chat backdrop. Keep the light map translucent and
    // blend against earlier effects without obscuring the text beneath it.
    if (b.effectId.startsWith('lighting.')) {
      binding.opacity *= (b.blendMode === 'multiply' ? 0.52 : 0.38) / Math.sqrt(lights);
    } else if (b.effectId.startsWith('special.')) {
      if (reduced.value) continue;
      binding.opacity *= 0.46 / flashes;
      binding.params = { ...b.params, frequency: Math.min(0.3, Number(b.params.frequency ?? 0.15)) };
    }
    if (media) {
      const key = assets.value.get(b.id);
      if (!key || !urls.has(key)) continue;
      binding.media = { resourceId: key, mimeType: key === media.attachmentId ? media.mimeType : 'image/webp' };
      binding.opacity *= 0.8;
    }
    result.push(binding);
  }
  return result;
});

let pending = 0;
const canvases = computed(() => bindings.value.filter(b => !b.media && b.effectId !== 'lighting.color-wash'));
function schedule() {
  if (pending) return;
  pending = requestAnimationFrame(() => {
    pending = 0;
    runtime?.reconcile(bindings.value, reduced.value ? 'still' : 'motion');
  });
}
onMounted(() => {
  const host = surface.value!;
  runtime = new SceneOverlayRuntime({
    belowCharactersHost: host, aboveCharactersHost: host, stableOrder: true,
    buildContext: binding => {
      const cap = constrained ? 3_000_000 : 8_000_000;
      const maxAnimated = low.value ? 2 : constrained ? 3 : 6;
      const fps = low.value ? 20 : constrained ? 30 : quality.value === 'high' || canvases.value.length <= 2 ? 60 : 30;
      return {
        reducedMotion: reduced.value,
        canvasBudget: binding.media ? undefined : {
          pixels: cap * (low.value ? 0.5 : 1) / Math.max(1, canvases.value.length),
          quality: low.value ? 0.65 : 1,
          fps: canvases.value.findIndex(b => b.id === binding.id) >= maxAnimated ? 0 : fps,
        },
        resolveResourceUrl: id => urls.get(id) ?? '',
        onMediaError: fail,
      };
    },
  });
  schedule();
});
watch([bindings, reduced, quality], schedule);
onBeforeUnmount(() => {
  disposed = true;
  cancelAnimationFrame(pending);
  void runtime?.destroy();
  releaseExcept(new Set());
  if (!props.preview) playbackNote.value = '';
});
</script>

<template>
  <div ref="surface" class="sc-particles" inert aria-hidden="true" />
</template>

<style scoped>
.sc-particles, .sc-particles :deep(.scene-overlay-effect-host) {
  position: absolute; inset: 0; overflow: hidden; pointer-events: none; user-select: none;
}
.sc-particles { isolation: isolate; opacity: .88; }
</style>
