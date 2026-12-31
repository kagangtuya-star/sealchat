import { usePreferredReducedMotion } from '@vueuse/core'
import { motion } from '@/features/scene-overlay/particles'
import { computed, onBeforeUnmount, ref, shallowReactive, shallowRef, watch, type Component, type Ref } from 'vue'
import type { TheaterEffectPlayback } from '@/views/theater/effects/theater-effect-runtime'
import { theaterEffectConfigFromObject } from '@/views/theater/effects/theater-effect-types'
import { compareStageLayersBottomToTop } from '@/views/theater/stage/stage-layer-order'

// Every text playback in this window is published here and drawn by one TextEffectLayer,
// whichever entry point started it. Runtimes keep owning the instances; this only mirrors.

export interface TextEffectSource {
  /** `channel` text stays out of other channels' panes, `world` text out of other worlds'. */
  scope: 'world' | 'channel' | 'local'
  playbacks: TheaterEffectPlayback[]
  resolveImage: (url: string, resourceId?: string) => string
  /** World of the playbacks; needed when this page belongs to another one. */
  worldId?: string
  /** Pane the playback was forwarded from; it is drawn inside that pane only. */
  frame?: HTMLElement
}

const sources = shallowReactive(new Map<string, TextEffectSource>())

/** "Hide on this device". Explicit previews stay visible, and nothing is paused or rescheduled. */
export const hiddenTextEffects = ref(false)

/** Embeds and viewers draw text in the page; elsewhere the screen overlay host does. */
export const bodyTextLayer = ref(0)

/** A temporary on-screen control (placement, full-size preview) shown above every text effect. */
export const textEffectTool = shallowRef<{ component: Component, props: Record<string, unknown> } | null>(null)

/** The device's motion choice, shared with the scene particles. */
export const useReducedTextMotion = () => {
  const preference = usePreferredReducedMotion()
  return computed(() => motion.value === 'reduced' || (motion.value === 'system' && preference.value === 'reduce'))
}

export const isTextPlayback = (playback: TheaterEffectPlayback) => playback.config.kind === 'text'

export const setTextEffectSource = (id: string, source?: TextEffectSource) => {
  if (source?.playbacks.length) sources.set(id, source)
  else sources.delete(id)
}

export const visibleTextEffects = computed(() => [...sources].flatMap(([id, source]) => source.playbacks
  .filter((playback) => playback.config.text && (playback.preview || !hiddenTextEffects.value))
  .map((playback) => ({
    key: `${id}:${playback.instanceId}:${playback.expiresAt}`,
    playback,
    source,
  }))).sort((a, b) => Number(a.playback.preview) - Number(b.playback.preview)
    || compareStageLayersBottomToTop(a.playback.object, b.playback.object)))

let nextSource = 0
/** Publishes the text part of a playback list for as long as the calling component lives. */
export const useTextEffectSource = (
  playbacks: Readonly<Ref<TheaterEffectPlayback[]>>,
  source: () => Omit<TextEffectSource, 'playbacks'>,
) => {
  const id = `source-${++nextSource}`
  watch([playbacks, source], ([list, options]) => {
    setTextEffectSource(id, { ...options, playbacks: list.filter(isTextPlayback) })
  }, { immediate: true })
  onBeforeUnmount(() => setTextEffectSource(id))
}

/** Rebuilds playbacks that crossed a frame boundary; anything malformed is dropped. */
export const receiveTextPlaybacks = (input: unknown): TheaterEffectPlayback[] => {
  if (!Array.isArray(input)) return []
  const now = Date.now()
  return input.slice(0, 8).flatMap((raw) => {
    const item = raw as TheaterEffectPlayback | null
    if (!item?.object?.transform || typeof item.instanceId !== 'string' || !(item.expiresAt > now)) return []
    const config = theaterEffectConfigFromObject(item.object)
    if (config.kind !== 'text') return []
    return [{ ...item, effectId: String(item.effectId), config, preview: item.preview === true }]
  })
}

/** Mirrors a pane's own channel text. The deadline covers panes that vanish without a goodbye. */
const paneTimers = new Map<string, ReturnType<typeof setTimeout>>()
export const setPaneTextEffects = (id: string, source?: TextEffectSource) => {
  clearTimeout(paneTimers.get(id))
  paneTimers.delete(id)
  setTextEffectSource(id, source)
  if (source?.playbacks.length) {
    const end = Math.max(...source.playbacks.map(({ expiresAt }) => expiresAt))
    paneTimers.set(id, setTimeout(() => setPaneTextEffects(id), Math.min(31_000, end - Date.now() + 500)))
  }
}
