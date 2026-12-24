import { onBeforeUnmount, shallowRef, watch, type ShallowRef } from 'vue'
import { nanoid } from 'nanoid'
import { waitAbortable } from '@/views/theater/stage/theater-action-sequence-runtime'
import { theaterEffectConfigFromObject } from '@/views/theater/effects/theater-effect-types'
import { playWorldSequence } from './world-presentation-runtime'
import { layers, isLayer, type Choice, type Composition, type Layer, type Scene, type Selection, type WorldSequence } from './composition'
import type { WorldPresentationEditor } from './useWorldPresentationEditor'

export function useCompositionPreview(editor: WorldPresentationEditor, initial: () => Record<Layer, Selection>, scene: () => Scene | undefined) {
  const selections: ShallowRef<Record<Layer, Selection> | undefined> = shallowRef()
  const transitionMs = shallowRef(0)
  let session: AbortController | undefined
  let finished = false
  function finishIfIdle() {
    if (finished && !editor.previewPlaybacks.value.length) stop()
  }
  watch(editor.previewPlaybacks, finishIfIdle)
  function stop() {
    finished = false
    session?.abort()
    selections.value = undefined
    editor.stopPreview()
  }
  function start(item: Composition | WorldSequence) {
    stop()
    session = new AbortController()
    const signal = session.signal
    const entries: Promise<void>[] = []
    let includesText = false
    const templateLayers = new Set(layers.filter(k => scene()?.layers[k]?.source.endsWith('template')))
    transitionMs.value = 0
    selections.value = initial()
    const effect = (id: string, stop = false) => {
      const object = editor.draft.value.effects.find(e => e.id === id)
      if (object && theaterEffectConfigFromObject(object).kind === 'text') includesText = true
      if (stop) editor.stopPreviewEffect(id)
      else if (object) editor.previewEffect(object)
    }
    const play = (id: string) => effect(id)
    function applyTemplate(template: Composition) {
      const next = { ...selections.value! }
      transitionMs.value = template.transitionMs
      for (const k of layers) if (template.layers[k].mode !== 'keep') {
        next[k] = template.layers[k]
        templateLayers.add(k)
      }
      selections.value = next
      for (const e of template.entryEffects) {
        entries.push(waitAbortable(e.delayMs, signal).then(() => { if (!signal.aborted) play(e.effectId) }))
      }
    }
    function apply(choice: Choice) {
      const { kind, mode, targetId } = choice
      if (kind === 'template') {
        const template = editor.draft.value.templates?.find(t => t.id === targetId)
        if (mode === 'default') {
          const next = { ...selections.value! }
          for (const key of templateLayers) next[key] = { mode: 'default' }
          templateLayers.clear()
          transitionMs.value = 0
          selections.value = next
        } else if (template) applyTemplate(template)
      } else if (kind === 'effect') effect(targetId, true)
      else if (isLayer(kind) && mode !== 'wait' && mode !== 'stop') {
        transitionMs.value = choice.transitionMs
        templateLayers.delete(kind)
        selections.value = { ...selections.value!, [kind]: { mode, presetId: targetId } }
      }
    }
    if (!('steps' in item)) return applyTemplate(item)
    // Dispatch completes before the last effect expires, including delayed template entries.
    void playWorldSequence({ ...item, enabled: true }, nanoid(), play, signal, apply).then(async () => {
      await Promise.all(entries)
      if (signal.aborted || !includesText) return
      finished = true
      finishIfIdle()
    })
  }
  onBeforeUnmount(stop)
  return { selections, transitionMs, start, stop }
}
