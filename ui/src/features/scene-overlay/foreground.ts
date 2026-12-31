import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue';
import { useRoute } from 'vue-router';
import { useUserStore } from '@/stores/user';
import { useChatStore } from '@/stores/chat';
import { normalizeGlassBackgroundSettings, type GlassBackgroundSettings } from '@/composables/useGlassBackground';
import { externalContext, foregroundWorld } from '@/composables/useWorldGlassBackground';
import { useScreenOverlayStore } from '@/features/screen-overlay/store';
import type { GlassBackgroundChannelNode } from '@/views/chat/components/glassBackgroundTypes';
import { useParticles, visibleParticles } from './particles';
import { liveScene } from '@/features/presentation/scene';
import { usePersonalTextEffects } from '@/features/text-effect/text-effect-personal';
import { bodyTextLayer, hiddenTextEffects, textEffectTool, visibleTextEffects } from '@/features/text-effect/text-effect-layer';

export const scenePanelOpen = ref(false);
export const sceneChannels = shallowRef<GlassBackgroundChannelNode[]>();
export const temporarilyHidden = ref(false);
export const independentPanes = computed(() => externalContext.value?.worldId === '');
export const allowReducedMotionVideo = ref(true);
export const videoRetry = ref(0);
export const normalizeForeground = (input: unknown) => normalizeGlassBackgroundSettings(input, true);
export const personal = shallowRef(normalizeForeground({}));
export const saved = shallowRef<{ name: string; settings: GlassBackgroundSettings }[]>([]);
export const effective = computed(() => {
  const live = liveScene.value?.layers.foreground;
  if (live?.mode === 'off') return normalizeForeground({});
  if (live?.preset) return normalizeForeground({ ...live.preset.settings, enabled: true, attachmentId: live.preset.attachmentId });
  const world = foregroundWorld.worldGlassState.value;
  if (world?.source === 'off') return normalizeForeground({});
  return world?.enabled && world.preset
    ? normalizeForeground({ ...world.preset.settings, enabled: true, attachmentId: world.preset.attachmentId })
    : personal.value;
});
export function updatePersonal(patch: Partial<GlassBackgroundSettings>) {
  personal.value = normalizeForeground({ ...personal.value, ...patch });
}
export function resetPersonal() {
  const { enabled, attachmentId, mimeType, fallbackAttachmentId } = personal.value;
  personal.value = normalizeForeground({ enabled, attachmentId, mimeType, fallbackAttachmentId });
}

function restore(raw: string | null) {
  let data;
  try { data = JSON.parse(raw || 'null'); } catch { /* Invalid local data. */ }
  if (data?.version !== 1) data = {};
  allowReducedMotionVideo.value = data.allowReducedMotionVideo !== false;
  personal.value = normalizeForeground(data.settings);
  saved.value = Array.isArray(data.presets) ? data.presets.slice(0, 20)
    .filter((item: { name?: unknown }) => typeof item?.name === 'string' && item.name.trim())
    .map((item: { name: string; settings: unknown }) => ({ name: item.name.slice(0, 80), settings: normalizeForeground(item.settings) })) : [];
}

export function useSceneOverlayRuntime() {
  const route = useRoute();
  const user = useUserStore();
  const chat = useChatStore();
  const overlay = useScreenOverlayStore();
  const active = computed(() => !!user.info.id && !chat.observerMode &&
    (['home', 'world-channel', 'split', 'theater'].includes(String(route.name)) ||
      (route.name === 'embed' && route.query.mode !== 'theater')));
  foregroundWorld.useRuntime(() => active.value ? user.info.id : '');
  useParticles(() => active.value ? user.info.id : '');
  usePersonalTextEffects(() => active.value ? user.info.id : '');
  watch(() => active.value ? user.info.id : '', (id, _, cleanup) => {
    scenePanelOpen.value = temporarilyHidden.value = hiddenTextEffects.value = false;
    if (!id) { restore(null); return; }
    const key = `sealchat.glass-foreground.v1:${id}`;
    try { restore(localStorage.getItem(key)); } catch { restore(null); }
    let timer: ReturnType<typeof setTimeout> | undefined;
    const flush = () => {
      if (timer === undefined) return;
      clearTimeout(timer);
      timer = undefined;
      try {
        localStorage.setItem(key, JSON.stringify({
          version: 1, settings: personal.value, presets: saved.value, allowReducedMotionVideo: allowReducedMotionVideo.value,
        }));
      }
      catch { /* Storage is optional. */ }
    };
    const stop = watch([personal, saved, allowReducedMotionVideo], () => {
      clearTimeout(timer);
      timer = setTimeout(flush, 180);
    }, { flush: 'sync' });
    const sync = (e: StorageEvent) => {
      if (e.storageArea !== localStorage || (e.key !== null && e.key !== key)) return;
      restore(e.newValue);
      clearTimeout(timer);
      timer = undefined;
    };
    window.addEventListener('pagehide', flush);
    window.addEventListener('storage', sync);
    cleanup(() => {
      stop(); flush();
      window.removeEventListener('pagehide', flush);
      window.removeEventListener('storage', sync);
    });
  }, { immediate: true });
  const topLevel = computed(() => active.value && route.name !== 'embed' && window === window.parent);
  // Text plays on its own: it needs neither a persistent layer nor a chat route (world settings previews).
  const text = computed(() => window === window.parent && !bodyTextLayer.value && (visibleTextEffects.value.length > 0 || !!textEffectTool.value));
  watch([topLevel, () => user.info.id, scenePanelOpen,
    () => !independentPanes.value && (visibleParticles.value.length > 0 || (!temporarilyHidden.value && effective.value.enabled && !!effective.value.attachmentId)), text],
  ([enabled, , panel, render, playing]) => {
    if ((enabled && (panel || render)) || playing) overlay.open('scene-overlay', { input: 'passthrough' });
    else void overlay.close('scene-overlay');
  }, { immediate: true, flush: 'post' });
  onBeforeUnmount(() => { void overlay.close('scene-overlay'); });
}
