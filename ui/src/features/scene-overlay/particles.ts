import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue';
import { api } from '@/stores/_config';
import { chatEvent } from '@/stores/chat';
import { liveScene } from '@/features/presentation/scene';
import type { WorldGlassEffectiveState, WorldGlassState, WorldGlassTrigger } from '@/composables/useWorldGlassBackground';
import { normalizeStageSceneOverlays, type StageSceneOverlayBinding } from '@/views/theater/shared/stage-types';

export interface ParticleMedia { attachmentId: string; mimeType: string; fallbackAttachmentId?: string }
export type Particle = Omit<StageSceneOverlayBinding, 'layer' | 'media'> & { media?: ParticleMedia };
export interface ParticlePreset { id: string; name: string; settings: { version: 1; overlays: Particle[] } }
export interface ParticleManagement { presets: ParticlePreset[]; triggers: WorldGlassTrigger[]; state: WorldGlassState }
export type ParticleState = Omit<WorldGlassEffectiveState, 'preset'> & { preset: ParticlePreset | null };
export const particleBase = (world: string) => `api/v1/worlds/${encodeURIComponent(world)}/particle-effects`;
export const maxEffects = 12;
export const particleWorld = shallowRef<ParticleState | null>(null);
export const particleError = ref('');
export const hiddenParticles = ref(false);
export const particlePreview = shallowRef<Particle[] | null>(null);
export const playbackNote = ref('');
export const personalParticles = shallowRef<Particle[]>([]);
export const particlePresets = shallowRef<ParticlePreset[]>([]);
export const particlesEnabled = ref(false);
export const quality = ref<'auto' | 'high' | 'low'>('auto');
export const motion = ref<'system' | 'full' | 'reduced'>('full');

export function normalizeParticles(input: unknown): Particle[] {
  if (!Array.isArray(input)) return [];
  const result: Particle[] = [];
  const seen = new Set<string>();
  let mediaCount = 0;
  for (const raw of input.slice(0, maxEffects)) {
    const item = normalizeStageSceneOverlays([raw])[0];
    if (!item || seen.has(item.id)) continue;
    seen.add(item.id);
    const { layer: _layer, media: _media, ...binding } = item;
    if (item.effectId !== 'custom.media') { result.push(binding); continue; }
    const media = raw.media;
    if (typeof media?.attachmentId !== 'string' || !/^[a-zA-Z0-9]{16}$/.test(media.attachmentId) || ++mediaCount > 3) continue;
    result.push({ ...binding, media: {
      attachmentId: media.attachmentId, mimeType: ['video/webm', 'image/png', 'image/jpeg'].includes(media.mimeType) ? media.mimeType : 'image/webp',
      fallbackAttachmentId: typeof media.fallbackAttachmentId === 'string' && /^[a-zA-Z0-9]{16}$/.test(media.fallbackAttachmentId)
        ? media.fallbackAttachmentId : undefined,
    } });
  }
  return result;
}

export const appliedPreset = computed(() => particleWorld.value?.enabled ? particleWorld.value.preset : null);
export const visibleParticles = computed(() => {
  if (hiddenParticles.value) return [];
  const live = liveScene.value?.layers.particles;
  const selected = live?.mode === 'off' ? [] : live?.preset ? normalizeParticles(live.preset.settings.overlays) : undefined;
  const overlays = particlePreview.value ?? selected ?? (particleWorld.value?.source === 'off' ? [] : appliedPreset.value?.settings.overlays) ??
    (particlesEnabled.value ? personalParticles.value : []);
  return overlays.filter(item => item.enabled && item.opacity > 0);
});

let context = { worldId: '', channelId: '' };
let generation = 0;
let wanted = 0;
let queued = false;
export function changeParticleContext(next: typeof context, reset: boolean) {
  context = next;
  generation++;
  if (reset) wanted = 0;
  particleWorld.value = particlePreview.value = null;
  particleError.value = '';
}
export function acceptParticles(data?: ParticleState) {
  if (!data) {
    // An older server may omit the extension. Recheck previously granted access.
    if (particleWorld.value || wanted) void refreshParticles();
    return;
  }
  if (data.worldId !== context.worldId || data.channelId !== context.channelId ||
      !Number.isSafeInteger(data.revision) || data.revision < wanted) return;
  wanted = data.revision;
  if (data.preset) data.preset.settings.overlays = normalizeParticles(data.preset.settings.overlays);
  particleWorld.value = data;
  particleError.value = '';
}
export async function refreshParticles() {
  const { worldId, channelId } = context;
  if (!worldId) return;
  const token = ++generation;
  try {
    const { data } = await api.get<ParticleState>(particleBase(worldId), { params: { channelId } });
    if (token === generation) acceptParticles(data);
  } catch (err) {
    if (token !== generation) return;
    const status = (err as { response?: { status: number } }).response?.status;
    if (status === 403 || status === 404) particleWorld.value = particlePreview.value = null;
    particleError.value = '世界粒子特效加载失败';
  }
}
export function invalidateParticles(worldId: string, revision: number) {
  if (!worldId || worldId !== context.worldId || !Number.isSafeInteger(revision) || revision <= wanted) return;
  wanted = revision;
  if (queued) return;
  queued = true;
  queueMicrotask(() => {
    queued = false;
    if (context.worldId === worldId && wanted > (particleWorld.value?.revision ?? 0)) void refreshParticles();
  });
}

function restore(raw: string | null) {
  let data;
  try { data = JSON.parse(raw || 'null'); } catch { /* corrupted preferences */ }
  if (data?.version !== 1) data = {};
  particlesEnabled.value = data.enabled === true;
  personalParticles.value = normalizeParticles(data.overlays);
  quality.value = data.quality === 'low' || data.quality === 'high' ? data.quality : 'auto';
  // The original format wrote "system" even when the user never chose it.
  const mode = data.motionMode ?? (data.motion === 'reduced' ? 'reduced' : 'full');
  motion.value = mode === 'system' || mode === 'reduced' ? mode : 'full';
  particlePresets.value = Array.isArray(data.presets) ? data.presets.slice(0, 20)
    .filter((p: ParticlePreset) => typeof p?.name === 'string' && typeof p.id === 'string')
    .map((p: ParticlePreset) => ({ id: p.id, name: p.name.slice(0, 80), settings: {
      version: 1, overlays: normalizeParticles(p.settings?.overlays),
    } })) : [];
}

export function useParticles(session: () => string) {
  const update = (event: { worldParticleEffects?: { worldId: string; revision: number } }) => {
    if (!event.worldParticleEffects) return;
    const { worldId, revision } = event.worldParticleEffects;
    if (window.parent !== window) {
      window.parent.postMessage({ type: 'sealchat.embed.particlesInvalidated', worldId, revision }, window.location.origin);
    }
    invalidateParticles(worldId, revision);
  };
  chatEvent.on('world-particle-effects-updated', update);
  onBeforeUnmount(() => {
    chatEvent.off('world-particle-effects-updated', update);
    changeParticleContext({ worldId: '', channelId: '' }, true);
  });
  watch(session, (id, _, cleanup) => {
    hiddenParticles.value = false;
    const key = `sealchat.scene-particles.v1:${id}`;
    try { restore(id ? localStorage.getItem(key) : null); } catch { restore(null); }
    if (!id) return;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const flush = () => {
      if (timer === undefined) return;
      clearTimeout(timer);
      timer = undefined;
      try {
        localStorage.setItem(key, JSON.stringify({ version: 1, enabled: particlesEnabled.value,
          overlays: personalParticles.value, presets: particlePresets.value, quality: quality.value, motionMode: motion.value }));
      } catch { particleError.value = '本机存储空间不足或不可用，个人设置未保存'; }
    };
    const stop = watch([personalParticles, particlePresets, particlesEnabled, quality, motion], () => {
      clearTimeout(timer);
      timer = setTimeout(flush, 180);
    }, { flush: 'sync' });
    const sync = (e: StorageEvent) => {
      if (e.storageArea !== localStorage || (e.key !== null && e.key !== key)) return;
      restore(e.newValue);
      clearTimeout(timer);
      timer = undefined;
    };
    window.addEventListener('storage', sync);
    window.addEventListener('pagehide', flush);
    cleanup(() => {
      stop(); flush();
      window.removeEventListener('storage', sync);
      window.removeEventListener('pagehide', flush);
    });
  }, { immediate: true, flush: 'sync' });
}
