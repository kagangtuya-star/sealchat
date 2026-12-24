/// <reference lib="es2022.intl" />
import { textEffectClass } from './css-scope'
import type { TextEffectTemplateRuntime } from './runtime'
import './text-effect-template.css'

// The DOM contract of templates: .root > .text > .char, where every character carries --i
// and the root carries --count. Elements depend only on references in the content, so a
// template can arrive, change or disappear without rendering the text again.

const closing = /^[\p{Pe}\p{Pf}、。，．,.!?！？:：;；…‥・ー～〜%％‰°々ゝゞヽヾぁぃぅぇぉっゃゅょゎァィゥェォッャュョヮ]/u
const opening = /[\p{Ps}\p{Pi}$￥¥#＃@]$/u
const latin = /^[\p{Script=Latin}\p{Script=Cyrillic}\p{Script=Greek}\p{Nd}\p{M}'’_-]+$/u
// Letters of these scripts change shape next to each other, so they are never split inside a word.
const joined = /[\p{Script=Arabic}\p{Script=Syriac}\p{Script=Mongolian}\p{Script=Devanagari}\p{Script=Bengali}\p{Script=Tamil}\p{Script=Telugu}\p{Script=Thai}\p{Script=Khmer}\p{Script=Myanmar}\p{Script=Tibetan}]/u
const segmenter = typeof Intl !== 'undefined' && typeof Intl.Segmenter === 'function' ? new Intl.Segmenter(undefined, { granularity: 'grapheme' }) : null
export const textEffectPieces = (chunk: string) => joined.test(chunk) ? [chunk]
  : segmenter ? Array.from(segmenter.segment(chunk), (item) => item.segment) : Array.from(chunk)

export interface TextEffectReference { kind: 'inline' | 'stage', id: string }

const span = (className: string) => {
  const element = document.createElement('span')
  element.className = className
  return element
}

const createChar = (piece: string, references: TextEffectReference[]) => {
  let node: Node = document.createTextNode(piece)
  for (const { kind, id } of references) {
    const char = span(`sc-fx-char ${textEffectClass(kind, id)}-char`)
    char.append(node)
    node = char
  }
  return node
}

/**
 * One `.char` per visible character and reference, innermost reference first. Words and
 * closing punctuation stay together, so lines break where they did before.
 */
export const createTextEffectChars = (text: string, references: TextEffectReference[]) => {
  const result = document.createDocumentFragment()
  for (const chunk of text.split(/(\s+)/)) {
    if (!chunk) continue
    if (/^\s/.test(chunk)) { result.append(chunk); continue }
    const pieces = textEffectPieces(chunk)
    let group: string[] = []
    const flush = () => {
      const nodes = group.map((piece) => createChar(piece, references))
      if (nodes.length > 1) {
        const word = span('sc-fx-word')
        word.append(...nodes)
        result.append(word)
      } else result.append(...nodes)
      group = []
    }
    for (const piece of pieces) {
      const last = group[group.length - 1]
      if (last && !(group.length < 24 && (closing.test(piece) || opening.test(last) || (latin.test(last) && latin.test(piece))))) flush()
      group.push(piece)
    }
    flush()
  }
  return result
}

/** Turns existing elements into one instance and numbers its characters. */
export const markTextEffect = (reference: TextEffectReference, root: HTMLElement, text: HTMLElement, count?: number) => {
  const scope = textEffectClass(reference.kind, reference.id)
  const chars = Array.from(text.querySelectorAll<HTMLElement>(`.${scope}-char`))
  // Only the runtime may activate the scoped root, after resolving this world's reference.
  root.classList.add('sc-fx-root')
  text.classList.add('sc-fx-text', `${scope}-text`)
  root.style.setProperty('--count', String(count ?? chars.length))
  chars.forEach((char, index) => {
    char.style.setProperty('--i', String(index))
    // Lines under and through text do not reach into inline blocks, so the characters draw them.
    if (char.querySelector('.sc-fx-char')) return
    char.classList.toggle('sc-fx-underline', Boolean(char.closest('u, a, .tfx-link')))
    char.classList.toggle('sc-fx-strike', Boolean(char.closest('s, del')))
  })
  return { ...reference, root, text, chars }
}

export const createTextEffectRoot = () => {
  const root = span('')
  const text = span('')
  root.append(text)
  return { root, text }
}

const selector = '.tiptap-performance[data-performance-custom-effect]'

/**
 * Prepares every inline reference inside rendered rich text. Neighbouring marks of one
 * effect, such as a selection that is partly bold, become a single instance.
 */
export const prepareInlineTextEffects = (container: HTMLElement) => {
  const groups: Array<{ id: string, tops: ChildNode[] }> = []
  for (const mark of Array.from(container.querySelectorAll<HTMLElement>(selector))) {
    if (mark.dataset.scFx) continue
    mark.dataset.scFx = 'true'
    const id = mark.dataset.performanceCustomEffect!
    const reference: TextEffectReference = { kind: 'inline', id }
    const walker = document.createTreeWalker(mark, NodeFilter.SHOW_TEXT)
    const texts: Text[] = []
    while (walker.nextNode()) if (!walker.currentNode.parentElement?.closest('rt')) texts.push(walker.currentNode as Text)
    texts.forEach((node) => node.replaceWith(createTextEffectChars(node.data, [reference])))

    let top: HTMLElement = mark
    while (top.parentElement && top.parentElement !== container && top.parentElement.childNodes.length === 1
      && !/^(?:P|LI|TD|TH|DIV|H[1-6]|BLOCKQUOTE)$/.test(top.parentElement.tagName)) top = top.parentElement
    const last = groups[groups.length - 1]
    let previous = top.previousSibling
    const commands: ChildNode[] = []
    while (previous instanceof HTMLElement && previous.dataset.performanceCommand) {
      commands.unshift(previous)
      previous = previous.previousSibling
    }
    if (last?.id === id && previous === last.tops[last.tops.length - 1]) last.tops.push(...commands, top)
    else groups.push({ id, tops: [top] })
  }
  return groups.map(({ id, tops }) => {
    const { root, text } = createTextEffectRoot()
    tops[0].before(root)
    text.append(...tops)
    return markTextEffect({ kind: 'inline', id }, root, text)
  })
}

/** For rich text without playback: notes, clues, announcements and tooltips. */
export const playInlineTextEffects = (runtime: Pick<TextEffectTemplateRuntime, 'attach'>, container: HTMLElement, options: { scripts?: boolean } = {}) => {
  const reduced = prefersReducedMotion()
  container.classList.toggle('sc-fx-still', reduced)
  const instances = prepareInlineTextEffects(container)
  const handles = instances.map((instance) => runtime.attach({ ...instance, still: reduced || options.scripts === false }))
  return () => handles.forEach((handle) => handle.stop())
}

export const prefersReducedMotion = () => typeof window !== 'undefined'
  && window.matchMedia?.('(prefers-reduced-motion: reduce)').matches === true
