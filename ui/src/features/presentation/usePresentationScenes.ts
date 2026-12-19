import { onBeforeUnmount, ref, watch } from 'vue'
import { chatEvent } from '@/stores/chat'
import { channelScene, worldScene } from './scene'
import { readScene, readViewerScene, type PresentationScope, type Viewer } from './world-presentation-api'
import type { Progress } from './composition'

export function usePresentationScenes(worldId: string, getChannelId: () => string, viewer: Viewer | undefined, shared: boolean) {
  const lifetime = new AbortController()
  const scenes = { world: worldScene, channel: channelScene }
  const pending = { world: 0, channel: 0 }
  const reads: Partial<Record<PresentationScope, Promise<void>>> = {}
  const wanted = { world: 0, channel: 0 }
  const progressVersion = { world: 0, channel: 0 }
  const errors = ref({ world: '', channel: '' })
  const load = async (scope: PresentationScope) => {
    const slot = scenes[scope]
    const channelId = getChannelId()
    const token = ++pending[scope]
    const version = progressVersion[scope]
    const { signal } = lifetime
    try {
      const scene = viewer ? await readViewerScene(viewer, signal) : await readScene(worldId, channelId, signal, scope)
      if (signal.aborted || token !== pending[scope] || channelId !== getChannelId()) return
      if (scene.worldId !== worldId || scene.channelId !== (scope === 'world' ? '' : channelId) || scene.revision < wanted[scope]) {
        errors.value[scope] = scope === 'world' && scene.channelId === channelId
          ? '服务端返回了频道现场，请检查后端是否已更新并重启'
          : '现场范围或版本不匹配，请重新加载'
        return
      }
      if (version !== progressVersion[scope]) scene.progress = slot.value?.progress
      slot.value = scene
      wanted[scope] = scene.revision
      errors.value[scope] = ''
    } catch {
      if (signal.aborted || token !== pending[scope]) return
      errors.value[scope] = scope === 'world' ? '世界现场加载失败' : '频道现场加载失败'
      slot.value = undefined
    }
  }
  const refresh = (scope: PresentationScope) => {
    const request = load(scope).finally(() => {
      if (reads[scope] === request) delete reads[scope]
    })
    reads[scope] = request
    return request
  }
  // The broadcast normally precedes the command reply. Share its read, or
  // fetch after the reply if the notification never reached this viewport.
  const confirmWrite = async (scope: PresentationScope, before: number) => {
    const newer = () => (scenes[scope].value?.revision ?? -1) > before
    if (newer()) return true
    if (wanted[scope] <= before || !reads[scope]) void refresh(scope)
    while (!lifetime.signal.aborted && reads[scope] && !newer()) await reads[scope]
    if (lifetime.signal.aborted) return false
    if (!newer()) errors.value[scope] ||= '未收到更新后的现场，请重新加载'
    return newer()
  }
  const reload = () => {
    if (!shared) void refresh('channel')
    if (!viewer) void refresh('world')
  }
  const update = (scope: PresentationScope, revision: number, progress?: Progress) => {
    if (viewer) {
      // Progress-only messages don't change the viewer's visible layers.
      if (revision) void refresh('channel')
      return
    }
    const slot = scenes[scope]
    if (revision && revision < wanted[scope]) return
    if (slot.value) {
      progressVersion[scope]++
      slot.value = { ...slot.value, progress }
    }
    if (!slot.value || revision > wanted[scope]) {
      wanted[scope] = Math.max(wanted[scope], revision)
      void refresh(scope)
    }
  }
  const invalidations = ['world-glass-background-updated', 'world-glass-foreground-updated', 'world-particle-effects-updated']
  const onVisibility = () => { if (!document.hidden) reload() }
  document.addEventListener('visibilitychange', onVisibility)
  chatEvent.on('connected', reload)
  if (viewer) invalidations.forEach(name => chatEvent.on(name, reload))
  watch(getChannelId, reload, { immediate: true })
  onBeforeUnmount(() => {
    lifetime.abort()
    document.removeEventListener('visibilitychange', onVisibility)
    chatEvent.off('connected', reload)
    if (viewer) invalidations.forEach(name => chatEvent.off(name, reload))
    worldScene.value = channelScene.value = undefined
  })
  return { scenes, reload, update, errors, confirmWrite }
}
