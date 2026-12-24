import { onScopeDispose, shallowRef, watch } from 'vue'
import { TheaterEffectRuntime } from '@/views/theater/effects/theater-effect-runtime'
import type { StageObject } from '@/views/theater/shared/stage-types'
import { normalizeWorldPresentationConfig } from '@/features/presentation/world-presentation-config'
import { theaterEffectConfigFromObject } from '@/views/theater/effects/theater-effect-types'
import { setTextEffectSource } from './text-effect-layer'
import { createTextImageResolver } from './text-effect-media'

// Personal text effects: stored in this browser per account and played in this window only.
// They use the same effect objects as a world, but never touch the server or a broadcast.

export const PERSONAL_TEXT_EFFECT_LIMIT = 20
export const personalTextEffects = shallowRef<StageObject[]>([])
export const personalActiveIds = shallowRef<string[]>([])
let storageKey = ''

const read = (raw: string | null): StageObject[] => {
  try {
    const data = JSON.parse(raw || 'null')
    if (data?.version !== 1) return []
    return normalizeWorldPresentationConfig({ effects: data.effects }).effects
      .filter((object) => theaterEffectConfigFromObject(object).kind === 'text').slice(0, PERSONAL_TEXT_EFFECT_LIMIT)
  } catch { return [] }
}

/** Written at once and only kept when it reached storage, so a full disk never loses work silently. */
export const savePersonalTextEffects = (effects: StageObject[]) => {
  if (!storageKey) return false
  try {
    localStorage.setItem(storageKey, JSON.stringify({ version: 1, effects }))
  } catch { return false }
  personalTextEffects.value = effects
  return true
}

const runtime = new TheaterEffectRuntime({ getObjects: () => personalTextEffects.value })
runtime.subscribe((playbacks) => {
  personalActiveIds.value = playbacks.map(({ effectId }) => effectId)
  setTextEffectSource('personal', { scope: 'local', playbacks, resolveImage: createTextImageResolver('') })
})
export const playPersonalTextEffect = (id: string) => runtime.play(id)
export const previewPersonalTextEffect = runtime.preview
export const stopPersonalTextEffect = (id?: string) => { (id ? [id] : personalActiveIds.value).forEach(runtime.stop) }

export const usePersonalTextEffects = (session: () => string) => {
  const sync = (event: StorageEvent) => {
    if (storageKey && event.storageArea === localStorage && (event.key === null || event.key === storageKey)) personalTextEffects.value = read(event.newValue)
  }
  watch(session, (id) => {
    stopPersonalTextEffect()
    storageKey = id && `sealchat.text-effects.v1:${id}`
    let raw = null
    try { raw = storageKey ? localStorage.getItem(storageKey) : null } catch { /* Storage is optional. */ }
    personalTextEffects.value = read(raw)
  }, { immediate: true })
  window.addEventListener('storage', sync)
  onScopeDispose(() => {
    window.removeEventListener('storage', sync)
    stopPersonalTextEffect()
  })
}
