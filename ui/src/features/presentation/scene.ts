import { computed, shallowRef } from 'vue'
import type { Scene } from './composition'

// Each document owns one keyed viewport. Never merge across worlds, and never
// write the resolved layers back into either scheduler's editable snapshot.
export const worldScene = shallowRef<Scene>()
export const channelScene = shallowRef<Scene>()
export const liveScene = computed(() => {
  const world = worldScene.value
  const channel = channelScene.value
  if (!channel || !world || channel.worldId !== world.worldId) return channel ?? world
  return { ...channel, layers: { ...world.layers, ...channel.layers },
    transitionMs: Object.keys(channel.layers).length ? channel.transitionMs : world.transitionMs }
})
