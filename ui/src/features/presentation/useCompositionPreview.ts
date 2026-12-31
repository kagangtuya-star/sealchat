import { onBeforeUnmount, shallowRef, watch, type ShallowRef } from 'vue'
import { nanoid } from 'nanoid'
import { waitAbortable } from '@/views/theater/stage/theater-action-sequence-runtime'
import { playWorldSequence } from './world-presentation-runtime'
import { layers, isLayer, type Choice, type Composition, type Layer, type Scene, type Selection, type WorldSequence } from './composition'
import type { WorldPresentationEditor } from './useWorldPresentationEditor'

export function useCompositionPreview(editor: WorldPresentationEditor, initial: () => Record<Layer, Selection>, scene: () => Scene | undefined) {
  const selections: ShallowRef<Record<Layer, Selection> | undefined> = shallowRef()
  const transitionMs = shallowRef(0)
  const active = shallowRef(false)
  let session: AbortController | undefined
  let finished = false
  function finishIfIdle() {
    if (finished && !editor.previewPlaybacks.value.length) stop()
  }
  watch(editor.previewPlaybacks, finishIfIdle)
  function stop() {
    finished = false
    session?.abort()
    active.value = false
    selections.value = undefined
    editor.stopPreview()
  }
  function start(item: Composition | WorldSequence) {
    stop()
    session = new AbortController()
    const signal = session.signal
    const entries: Promise<void>[] = []
    const snapshot = initial()
    const templateLayers = new Set(layers.filter(k => scene()?.layers[k]?.source.endsWith('template')))
    transitionMs.value = 0
    active.value = true
    const play = (id: string) => {
      const object = editor.draft.value.effects.find(e => e.id === id)
      if (object) editor.previewEffect(object)
    }
    function applyTemplate(template: Composition) {
      const next = { ...(selections.value ?? snapshot) }
      let changed = false
      transitionMs.value = template.transitionMs
      for (const k of layers) if (template.layers[k].mode !== 'keep') {
        next[k] = template.layers[k]
        changed = true
        templateLayers.add(k)
      }
      if (changed || !('steps' in item)) selections.value = next
      for (const e of template.entryEffects) {
        entries.push(waitAbortable(e.delayMs, signal).then(() => { if (!signal.aborted) play(e.effectId) }))
      }
    }
    function apply(choice: Choice) {
      const { kind, mode, targetId } = choice
      if (kind === 'template') {
        const template = editor.draft.value.templates?.find(t => t.id === targetId)
        if (mode === 'default') {
          if (!templateLayers.size) return
          const next = { ...(selections.value ?? snapshot) }
          for (const key of templateLayers) next[key] = { mode: 'default' }
          templateLayers.clear()
          transitionMs.value = 0
          selections.value = next
        } else if (template) applyTemplate(template)
      } else if (kind === 'effect') editor.stopPreviewEffect(targetId)
      else if (isLayer(kind) && mode !== 'wait' && mode !== 'stop') {
        transitionMs.value = choice.transitionMs
        templateLayers.delete(kind)
        selections.value = { ...(selections.value ?? snapshot), [kind]: { mode, presetId: targetId } }
      }
    }
    if (!('steps' in item)) return applyTemplate(item)
    // Dispatch completes before the last effect expires, including delayed template entries.
    void playWorldSequence({ ...item, enabled: true }, nanoid(), play, signal, apply).then(async () => {
      await Promise.all(entries)
      // Keep scene changes visible for inspection; transient effects expire on their own.
      if (signal.aborted || selections.value) return
      finished = true
      finishIfIdle()
    })
  }
  onBeforeUnmount(stop)
  return { active, selections, transitionMs, start, stop }
}
