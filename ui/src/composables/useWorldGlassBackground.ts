import { computed, onBeforeUnmount, readonly, shallowRef, watch } from 'vue';
import { api } from '@/stores/_config';
import { chatEvent, useChatStore } from '@/stores/chat';
import type { GlassBackgroundSettings } from './useGlassBackground';
import { acceptParticles, changeParticleContext, refreshParticles, type ParticleState } from '@/features/scene-overlay/particles';

export type WorldGlassAppearance = Omit<GlassBackgroundSettings, 'enabled' | 'attachmentId'>;
export interface WorldGlassPreset {
  id: string; worldId: string; name: string; attachmentId: string;
  settings: WorldGlassAppearance; sortOrder: number;
}
export interface WorldGlassTrigger {
  id: string; worldId: string; presetId: string; triggerType: 'channel';
  triggerKey: string; enabled: boolean; sortOrder: number;
}
export interface WorldGlassState {
  worldId: string; enabled: boolean; revision: number; activePresetId: string;
}
export interface WorldGlassEffectiveState extends WorldGlassState {
  channelId: string; source: 'default' | 'channel' | 'none'; effectivePresetId: string;
  preset: WorldGlassPreset | null; matchedTrigger: Pick<WorldGlassTrigger, 'id' | 'triggerType'> | null; canManage: boolean;
}
export interface WorldGlassManagement {
  presets: WorldGlassPreset[]; triggers: WorldGlassTrigger[]; state: WorldGlassState; canManage: boolean;
}

type WorldGlassContext = { worldId: string; channelId: string };
export const externalContext = shallowRef<WorldGlassContext | null>(null);

export const worldGlassURL = (worldId: string) => `api/v1/worlds/${encodeURIComponent(worldId)}`;

export function setWorldGlassExternalContext(worldId: string, channelId: string) {
  externalContext.value = {
    worldId: String(worldId || '').trim(),
    channelId: String(channelId || '').trim(),
  };
}

export function clearWorldGlassExternalContext() {
  externalContext.value = null;
}

function createWorldGlass(foreground: boolean) {
  const state = shallowRef<WorldGlassEffectiveState | null>(null);
  const loadError = shallowRef('');
  let context = { worldId: '', channelId: '' };
  let generation = 0;
  let wantedRevision = 0;
  const layer = foreground ? 'glass-foreground' : 'glass-background';
  const eventName = foreground ? 'world-glass-foreground-updated' : 'world-glass-background-updated';
  const title = foreground ? '世界前景' : '世界背景';
  const base = (id: string) => `${worldGlassURL(id)}/${layer}`;
  const presets = (id: string) => foreground ? `${base(id)}/presets` : `${worldGlassURL(id)}/glass-presets`;

  async function loadWorldGlassEffective() {
    const token = ++generation;
    const { worldId, channelId } = context;
    if (!worldId) { state.value = null; return; }
    try {
      const { data } = await api.get<WorldGlassEffectiveState & { particles?: ParticleState }>(base(worldId), {
        params: { channelId, include: foreground ? 'particles' : undefined },
      });
      if (foreground && token === generation) {
        acceptParticles(data.particles);
        delete data.particles;
      }
      if (token !== generation || data.worldId !== worldId || data.channelId !== channelId || data.revision < wantedRevision) return;
      wantedRevision = data.revision;
      state.value = data;
      loadError.value = '';
    } catch {
      if (token !== generation) return;
      if (foreground) void refreshParticles();
      if (state.value?.worldId !== worldId) state.value = null;
      loadError.value = state.value
        ? `${title}加载失败，已保留当前${title}`
        : `${title}加载失败，暂用个人设置`;
    }
  }

  function invalidateWorldGlass(worldId: string, revision: number) {
    if (worldId !== context.worldId || !Number.isFinite(revision) || revision <= (state.value?.revision ?? -1)) return;
    if (revision < wantedRevision || (revision === wantedRevision && !loadError.value)) return;
    wantedRevision = revision;
    void loadWorldGlassEffective();
  }

  function useRuntime(session: () => string = () => 'background') {
    const chat = useChatStore();
    const runtimeContext = computed<WorldGlassContext>(() => !session() ? { worldId: '', channelId: '' } : externalContext.value ?? {
      worldId: chat.currentWorldId || '',
      channelId: chat.curChannel?.id || '',
    });
    const stop = watch([() => runtimeContext.value.worldId, () => runtimeContext.value.channelId, session], ([worldId, channelId, account], previous) => {
      const worldChanged = context.worldId !== worldId.trim() || previous?.[2] !== account;
      context = { worldId: worldId.trim(), channelId: channelId.trim() };
      if (foreground) changeParticleContext(context, worldChanged);
      if (worldChanged) wantedRevision = 0;
      if (worldChanged || foreground) state.value = null;
      loadError.value = '';
      void loadWorldGlassEffective();
    }, { immediate: true, flush: 'sync' });
    const onUpdate = (event: { worldGlass?: { worldId: string; revision: number } }) => {
      if (!event.worldGlass) return;
      const { worldId, revision } = event.worldGlass;
      invalidateWorldGlass(worldId, revision);
      if (typeof window !== 'undefined' && window.parent !== window) {
        window.parent.postMessage({
          type: 'sealchat.embed.worldGlassInvalidated', foreground, worldId, revision,
        }, window.location.origin);
      }
    };
    const onConnected = () => { void loadWorldGlassEffective(); };
    chatEvent.on(eventName, onUpdate);
    chatEvent.on('connected', onConnected);
    onBeforeUnmount(() => {
      stop(); generation++; context = { worldId: '', channelId: '' }; state.value = null; wantedRevision = 0;
      chatEvent.off(eventName, onUpdate);
      chatEvent.off('connected', onConnected);
    });
  }
  return {
    worldGlassState: readonly(state), worldGlassLoadError: readonly(loadError),
    loadWorldGlassEffective, invalidateWorldGlass, useRuntime, base, presets,
  };
}

export const backgroundWorld = createWorldGlass(false);
export const foregroundWorld = createWorldGlass(true);
export const { worldGlassState, worldGlassLoadError, loadWorldGlassEffective, invalidateWorldGlass, useRuntime: useWorldGlassBackgroundRuntime } = backgroundWorld;
