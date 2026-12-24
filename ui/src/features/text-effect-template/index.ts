import type { Directive, InjectionKey, Ref } from 'vue'
import { createBlobModuleImporter } from '@/services/ui-customization/jsRuntime'
import { createTrustStore } from '@/services/ui-customization/trust'
import { loadTextEffectTemplates } from './api'
import { playInlineTextEffects } from './dom'
import { createTextEffectTemplateRuntime } from './runtime'

const storage = () => {
  try { return window.localStorage } catch { return null }
}

/** The page's templates; its context comes from installUICustomizationRuntime. */
export const textEffectTemplates = createTextEffectTemplateRuntime({
  load: loadTextEffectTemplates,
  trust: createTrustStore(storage()),
  importModule: (source) => createBlobModuleImporter()(source),
  // Renderers are also imported where there is no page, which never attaches anything.
  document: globalThis.document,
})

/** World of rich text that is shown on a page of another world, such as theater surfaces. */
export const textEffectWorldKey: InjectionKey<Readonly<Ref<string>>> = Symbol('text-effect-world')

const running = new WeakMap<HTMLElement, { html: unknown, stop: () => void }>()
const play = (element: HTMLElement, html: unknown) => {
  running.get(element)?.stop()
  running.set(element, { html, stop: playInlineTextEffects(textEffectTemplates, element) })
}

const tooltips = new Map<HTMLElement, () => void>()
/** Tooltips are removed without notice, so they only get styles, released by the next one. */
export const styleTooltipTextEffects = (element: HTMLElement) => {
  for (const [tooltip, stop] of tooltips) {
    if (tooltip !== element && tooltip.isConnected) continue
    stop()
    tooltips.delete(tooltip)
  }
  tooltips.set(element, playInlineTextEffects(textEffectTemplates, element, { scripts: false }))
}

/** Runs inline templates in a `v-html` element: `v-html="html" v-text-effects="html"`. */
export const vTextEffects: Directive<HTMLElement, unknown> = {
  mounted: (element, { value }) => play(element, value),
  updated: (element, { value }) => { if (running.get(element)?.html !== value) play(element, value) },
  unmounted: (element) => {
    running.get(element)?.stop()
    running.delete(element)
  },
}
