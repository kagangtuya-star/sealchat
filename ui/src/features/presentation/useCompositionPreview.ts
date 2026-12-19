import { onBeforeUnmount, shallowRef, type ShallowRef } from 'vue'
import { nanoid } from 'nanoid'
import { waitAbortable } from '@/views/theater/stage/theater-action-sequence-runtime'
import { playWorldSequence } from './world-presentation-runtime'
import { layers, isLayer, type Choice, type Composition, type Layer, type Scene, type Selection, type WorldSequence } from './composition'
import type { WorldPresentationEditor } from './useWorldPresentationEditor'

export function useCompositionPreview(editor: WorldPresentationEditor, initial: () => Record<Layer, Selection>, scene: () => Scene | undefined) {
  const selections: ShallowRef<Record<Layer, Selection> | undefined> = shallowRef()
  const transitionMs = shallowRef(0)
  let session: AbortController | undefined
  function stop() {
    session?.abort()
    selections.value = undefined
    editor.stopPreview()
  }
  function start(item: Composition | WorldSequence) {
    stop()
    session = new AbortController()
    const signal = session.signal
    const templateLayers = new Set(layers.filter(k => scene()?.layers[k]?.source.endsWith('template')))
    transitionMs.value = 0
    selections.value = initial()
    const play = (id: string) => {
      const object = editor.draft.value.effects.find(e => e.id === id)
      if (object) editor.previewEffect(object)
    }
    function applyTemplate(template: Composition) {
      const next = { ...selections.value! }
      transitionMs.value = template.transitionMs
      for (const k of layers) if (template.layers[k].mode !== 'keep') {
        next[k] = template.layers[k]
        templateLayers.add(k)
      }
      selections.value = next
      for (const e of template.entryEffects) {
        void waitAbortable(e.delayMs, signal).then(() => { if (!signal.aborted) play(e.effectId) })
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
      } else if (kind === 'effect') editor.stopPreviewEffect(targetId)
      else if (isLayer(kind) && mode !== 'wait' && mode !== 'stop') {
        transitionMs.value = choice.transitionMs
        templateLayers.delete(kind)
        selections.value = { ...selections.value!, [kind]: { mode, presetId: targetId } }
      }
    }
    if ('steps' in item) void playWorldSequence({ ...item, enabled: true }, nanoid(), play, signal, apply)
    else applyTemplate(item)
  }
  onBeforeUnmount(stop)
  return { selections, transitionMs, start, stop }
}
