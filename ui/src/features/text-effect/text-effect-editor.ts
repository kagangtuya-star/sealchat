import { shallowRef } from 'vue'
import type { StageObject } from '@/views/theater/shared/stage-types'

export interface TextEffectEditorRequest {
  object: StageObject
  /** Empty for personal effects, which never leave this device. */
  worldId: string
  /** Shown next to the name, so it is always clear what a save changes. */
  scopeLabel: string
  isNew?: boolean
  /** Resolves to true once stored; anything else keeps the editor open with the draft. */
  save: (object: StageObject, uploaded: readonly string[]) => Promise<boolean>
}

/**
 * The editor lives at the app root rather than inside its two entry points. One of them is
 * in the browser top layer and the other in a modal, and the rich text toolbar opens its
 * own popups in the page body, which must end up above the editor in both cases.
 */
export const textEffectEditorRequest = shallowRef<TextEffectEditorRequest | null>(null)

export const openTextEffectEditor = (request: TextEffectEditorRequest) => {
  if (!textEffectEditorRequest.value) textEffectEditorRequest.value = request
  return () => { if (textEffectEditorRequest.value === request) textEffectEditorRequest.value = null }
}
