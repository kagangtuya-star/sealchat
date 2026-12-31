import { DOMSerializer, type Node } from '@tiptap/pm/model'
import { Plugin } from '@tiptap/pm/state'
import { Decoration, DecorationSet, type MarkViewConstructor } from '@tiptap/pm/view'
import { normalizeTextEffectTemplateId } from '@/utils/text-effect-template-id'
import { textEffectClass } from './css-scope'
import { createTextEffectRoot, markTextEffect, prefersReducedMotion, textEffectPieces } from './dom'
import { textEffectTemplates } from './index'

// ProseMirror owns editable text nodes. Decorations split only their display, never the document.
const decorate = (doc: Node) => {
  const decorations: Decoration[] = []
  doc.descendants((node, pos) => {
    if (!node.isText || !node.text) return
    const mark = node.marks.find(mark => mark.type.name === 'performance')
    const id = normalizeTextEffectTemplateId(mark?.attrs.customEffectId)
    if (!id) return
    const attrs = { class: `sc-fx-char ${textEffectClass('inline', id)}-char` }
    for (const match of node.text.matchAll(/\S+/gu)) {
      let from = pos + match.index
      for (const piece of textEffectPieces(match[0])) {
        decorations.push(Decoration.inline(from, from + piece.length, attrs))
        from += piece.length
      }
    }
  })
  return DecorationSet.create(doc, decorations)
}

export const createTextEffectPreviewPlugin = (worldId?: string) => {
  const previews = new Set<() => void>()
  let renderedDoc: Node | undefined
  const performance: MarkViewConstructor = (mark, view, inline) => {
    const rendered = DOMSerializer.renderSpec(view.dom.ownerDocument, mark.type.spec.toDOM!(mark, inline))
    const id = normalizeTextEffectTemplateId(mark.attrs.customEffectId)
    if (!id || !rendered.contentDOM) return rendered

    const { root, text } = createTextEffectRoot()
    rendered.contentDOM.append(root)
    const still = prefersReducedMotion()
    root.classList.toggle('sc-fx-still', still)
    let handle: ReturnType<typeof textEffectTemplates.attach> | undefined
    let chars: HTMLElement[] = []
    let content = ''
    const sync = () => {
      const next = text.querySelectorAll('.sc-fx-char')
      if (content === text.textContent && chars.length === next.length && chars.every((char, i) => char === next[i])) return
      handle?.stop()
      const instance = markTextEffect({ kind: 'inline', id }, root, text)
      chars = instance.chars
      content = text.textContent ?? ''
      handle = chars.length ? textEffectTemplates.attach({ ...instance, worldId, still }) : undefined
    }
    previews.add(sync)
    // Mounting EditorContent can rebuild mark views without changing the document.
    renderedDoc = undefined
    return {
      dom: rendered.dom,
      contentDOM: text,
      ignoreMutation: mutation => mutation.type !== 'selection'
        && (mutation.type === 'attributes' || !text.contains(mutation.target)),
      destroy() {
        previews.delete(sync)
        handle?.stop()
      },
    }
  }

  return new Plugin<DecorationSet>({
    state: {
      init: (_, state) => decorate(state.doc),
      apply: (tr, previous) => tr.docChanged ? decorate(tr.doc) : previous,
    },
    props: {
      decorations(state) { return this.getState(state) },
      markViews: { performance },
    },
    // Only sync after ProseMirror draws the document, never on a script's own DOM changes.
    view(view) {
      const update = () => {
        if (renderedDoc === view.state.doc) return
        renderedDoc = view.state.doc
        previews.forEach(sync => sync())
      }
      update()
      return { update }
    },
  })
}
