/// <reference lib="es2022.intl" />
import DOMPurify from 'dompurify'
import { createTextEffectChars, createTextEffectRoot, markTextEffect } from '@/features/text-effect-template/dom'
import { tiptapJsonToHtml } from '@/utils/tiptap-render'
import { normalizeTextEffectTemplateId } from '@/utils/text-effect-template-id'
import {
  isAnimatedPerformanceEnterMode,
  normalizePerformanceEffect,
  normalizePerformanceEnterMode,
  type PerformanceEnterMode,
} from '@/utils/tiptap-performance-mark'
import type { TextEffectNode } from './text-effect-config'
import type { TextEffectToken } from './text-effect-timing'

// Turns the complete rich text HTML into an animatable document. Nothing is flattened:
// blocks, tables, lists and images keep their elements, and only text runs are split.
// Every run carries its own copy of the inline formatting around it, so a highlight or
// an underline appears together with its characters and never ahead of them. The DOM is
// final from the first frame; revealing only changes opacity, transform and filter.

export interface TextEffectPart {
  el: HTMLElement
  /** Index of the token that reveals this element. */
  token: number
  mode: PerformanceEnterMode | 'appear'
  speed: number
}

export interface PreparedTextEffect {
  tokens: TextEffectToken[]
  parts: TextEffectPart[]
  /** Inline text effect templates inside the document. */
  inline: Array<ReturnType<typeof markTextEffect>>
}

/** Sanitizes in an inert document; image addresses are applied afterwards, before anything can load. */
export const mountTextEffectDoc = (root: HTMLElement, doc: TextEffectNode, resolveImage: (src: string) => string) => {
  const sources: string[] = []
  const content = DOMPurify.sanitize(tiptapJsonToHtml(doc, {
    preserveColors: true,
    imageClass: 'tfx-image',
    linkClass: 'tfx-link',
    attachmentResolver: (src) => `#tfx-image-${sources.push(src) - 1}`,
  }), { RETURN_DOM_FRAGMENT: true })
  content.querySelectorAll('img').forEach((img) => {
    const index = /^#tfx-image-(\d+)$/.exec(img.getAttribute('src') || '')?.[1]
    const url = index ? resolveImage(sources[Number(index)] ?? '') : ''
    if (url) img.src = url
    else img.removeAttribute('src')
  })
  root.replaceChildren(content)
}

const blockTags = new Set([
  'P', 'H1', 'H2', 'H3', 'H4', 'H5', 'H6', 'UL', 'OL', 'LI', 'BLOCKQUOTE', 'PRE', 'DIV', 'HR',
  'TABLE', 'COLGROUP', 'COL', 'THEAD', 'TBODY', 'TR', 'TH', 'TD',
])
const isBlock = (node: Node): node is HTMLElement => node instanceof HTMLElement && blockTags.has(node.tagName)

const closing = /^[\p{Pe}\p{Pf}、。，．,.!?！？:：;；…‥・ー～〜%％‰°々ゝゞヽヾぁぃぅぇぉっゃゅょゎァィゥェォッャュョヮ]/u
const opening = /[\p{Ps}\p{Pi}$￥¥#＃@]$/u
const word = /^[\p{Script=Latin}\p{Script=Cyrillic}\p{Script=Greek}\p{Nd}\p{M}'’_-]+$/u
// Letters of these scripts change shape next to each other, so they are never split inside a word.
const joined = /[\p{Script=Arabic}\p{Script=Syriac}\p{Script=Mongolian}\p{Script=Devanagari}\p{Script=Bengali}\p{Script=Tamil}\p{Script=Telugu}\p{Script=Thai}\p{Script=Khmer}\p{Script=Myanmar}\p{Script=Tibetan}]/u

const segmenter = typeof Intl.Segmenter === 'function' ? new Intl.Segmenter(undefined, { granularity: 'grapheme' }) : null
const graphemes = (text: string) => segmenter
  ? Array.from(segmenter.segment(text), (item) => item.segment)
  : text.match(/\P{M}(?:\p{M}|\u200d\P{M}|[\ufe0f\u{1f3fb}-\u{1f3ff}])*/gu) ?? []

/** Splits text into the units that animate separately; whitespace stays in its own pieces. */
export const splitTextEffectText = (text: string, byWord: boolean) => {
  const pieces: string[] = []
  for (const chunk of text.split(/(\s+)/)) {
    if (!chunk) continue
    if (/^\s/.test(chunk) || joined.test(chunk)) { pieces.push(chunk); continue }
    const units = graphemes(chunk)
    if (!byWord) { pieces.push(...units); continue }
    let run = ''
    for (const unit of units) {
      if (word.test(unit)) { run += unit; continue }
      if (run) pieces.push(run)
      run = ''
      pieces.push(unit)
    }
    if (run) pieces.push(run)
  }
  return pieces
}

interface Performance {
  effect: string
  mode: PerformanceEnterMode | null
  speed?: number
  tone: number | null
  custom: string | null
}
interface Atom { el: HTMLElement, text: string, unit: boolean, custom?: string }

const span = (className: string) => {
  const el = document.createElement('span')
  el.className = className
  return el
}

const readPerformance = (el: HTMLElement, outer: Performance | null): Performance => {
  const data = el.dataset
  const optional = (value?: string) => value !== undefined && value !== '' && Number.isFinite(Number(value)) ? Number(value) : null
  const scaleTone = data.performanceScale === 'shout' ? 3 : data.performanceScale === 'whisper' ? -3 : null
  return {
    effect: normalizePerformanceEffect(data.performanceEffect) ?? outer?.effect ?? '',
    mode: normalizePerformanceEnterMode(data.performanceEnterMode) ?? outer?.mode ?? null,
    speed: optional(data.performanceEnterSpeed) ?? outer?.speed,
    tone: optional(data.performanceToneIntensity) ?? scaleTone ?? outer?.tone ?? null,
    custom: normalizeTextEffectTemplateId(data.performanceCustomEffect) ?? outer?.custom ?? null,
  }
}

/** Interactive nodes become plain labels: a performance can be watched, never operated. */
const neutralize = (root: HTMLElement) => {
  root.querySelectorAll<HTMLElement>('a, button, [role="button"], [tabindex]').forEach((el) => {
    const label = span(el.classList.contains('tiptap-message-action')
      ? `tfx-action${el.classList.contains('tiptap-message-action--button') ? ' tfx-action--button' : ''}`
      : 'tfx-link')
    label.append(...el.childNodes)
    el.replaceWith(label)
  })
}

const applyPerformance = (el: HTMLElement, performance: Performance | null) => {
  if (performance?.tone == null) return
  el.classList.add('tfx-tone')
  el.style.setProperty('--performance-tone-intensity', String(performance.tone))
}

/**
 * Wraps a copy of `chain` around `content`. The innermost size and color also move to
 * the outside element, so em based motion and currentColor based effects match the glyphs.
 */
const wrap = (outer: HTMLElement, chain: HTMLElement[], content: Node) => {
  const masked = chain.some((el) => el.matches('.tiptap-spoiler, [data-ruby-spoiler="true"]'))
  let host = outer
  for (const source of chain) {
    const el = source.cloneNode(false) as HTMLElement
    const { fontSize, color } = el.style
    if (/^[\d.]+px$/.test(fontSize)) outer.style.fontSize = fontSize
    if (color) {
      if (!masked) outer.style.color = color
      el.style.removeProperty('color')
    }
    host.append(el)
    host = el
  }
  if (masked) outer.classList.add('tfx-masked')
  host.append(content)
}

export const prepareTextEffectDom = (root: HTMLElement, stageTemplate?: string): PreparedTextEffect => {
  const tokens: TextEffectToken[] = []
  const parts: TextEffectPart[] = []
  const boxes: Array<{ el: HTMLElement, from: number }> = []
  let glyph = 0
  neutralize(root)

  // Template characters sit inside the revealed element, so both keep their own animation.
  const content = (text: string, performance: Performance | null): Node => {
    const custom = performance?.custom
    if (!custom && !stageTemplate) return document.createTextNode(text)
    return createTextEffectChars(text, [
      ...(custom ? [{ kind: 'inline' as const, id: custom }] : []),
      ...(stageTemplate ? [{ kind: 'stage' as const, id: stageTemplate }] : []),
    ])
  }

  const appear = (el: HTMLElement, token: number) => {
    el.classList.add('tfx-part')
    parts.push({ el, token, mode: 'appear', speed: 5 })
  }
  const now = (el: HTMLElement, text?: string) => {
    tokens.push({ kind: 'now', text })
    appear(el, tokens.length - 1)
  }

  const collect = (node: Node, chain: HTMLElement[], performance: Performance | null, atoms: Atom[]) => {
    const custom = performance?.custom || undefined
    if (node instanceof Text) {
      const mode = performance?.mode ?? null
      const typed = isAnimatedPerformanceEnterMode(mode)
      if (!typed && !performance?.effect) {
        const text = node.data
        // Punctuation that must not start a line stays attached to an animated character before it.
        const previous = atoms[atoms.length - 1]
        const lead = previous?.unit ? /^[\p{Pe}\p{Pf}、。，．,.!?！？:：;；…]+/u.exec(text)?.[0] ?? '' : ''
        for (const piece of [lead, text.slice(lead.length)]) {
          if (!piece) continue
          const run = span('tfx-run')
          applyPerformance(run, performance)
          wrap(run, chain, content(piece, performance))
          now(run, piece)
          atoms.push({ el: run, text: piece, unit: piece === lead, custom })
        }
        return
      }
      for (const piece of splitTextEffectText(node.data, !typed)) {
        if (/^\s/.test(piece)) {
          const run = span('tfx-run')
          wrap(run, chain, document.createTextNode(piece))
          now(run)
          atoms.push({ el: run, text: piece, unit: false, custom })
          continue
        }
        const unit = span('tfx-unit tfx-part')
        const body = span(`tfx-glyph${performance?.effect ? ` tfx-fx-${performance.effect}` : ''}`)
        applyPerformance(unit, performance)
        body.style.setProperty('--performance-char-index', String(glyph++ % 60))
        wrap(body, chain, content(piece, performance))
        if (body.style.fontSize) unit.style.fontSize = body.style.fontSize
        unit.append(body)
        if (typed) {
          tokens.push({ kind: 'char', text: piece, mode: mode!, speed: performance?.speed })
          parts.push({ el: unit, token: tokens.length - 1, mode: mode!, speed: performance?.speed ?? 5 })
        } else now(unit, piece)
        atoms.push({ el: unit, text: piece, unit: true, custom })
      }
      return
    }
    if (!(node instanceof HTMLElement)) return
    if (node.dataset.performanceCommand) {
      tokens.push(node.dataset.performanceCommand === 'pause'
        ? { kind: 'pause' }
        : { kind: 'delay', ms: Number(node.dataset.performanceValue) || 0 })
      return
    }
    if (node.classList.contains('tiptap-performance')) {
      const next = readPerformance(node, performance)
      node.childNodes.forEach((child) => collect(child, chain, next, atoms))
      return
    }
    if (node.tagName === 'RUBY') {
      const ruby = node.cloneNode(false) as HTMLElement
      const base = span('tfx-ruby__base')
      const note = span('tfx-ruby__note')
      ruby.className = 'tfx-ruby'
      note.textContent = node.dataset.rubyText || ''
      if (node.dataset.rubySpoiler === 'true') ruby.classList.add('tfx-masked')
      const inner: Atom[] = []
      const first = tokens.length
      node.childNodes.forEach((child) => {
        if (!(child instanceof HTMLElement && child.tagName === 'RT')) collect(child, [], performance, inner)
      })
      base.append(...inner.map((atom) => atom.el))
      ruby.append(base, note)
      const holder = span('tfx-run tfx-ruby-box')
      wrap(holder, chain, ruby)
      if (tokens.length > first) {
        appear(holder, first)
        // The annotation lands with the last character it explains.
        appear(note, tokens.length - 1)
      }
      atoms.push({ el: holder, text: inner.map((atom) => atom.text).join(''), unit: true, custom })
      return
    }
    if (node.tagName === 'IMG' || node.tagName === 'BR' || node.classList.contains('mention-capsule')) {
      if (node.tagName === 'BR') { atoms.push({ el: node, text: '\n', unit: false }); return }
      const holder = span('tfx-run')
      wrap(holder, chain, node.cloneNode(true))
      now(holder, node.textContent || '')
      atoms.push({ el: holder, text: '', unit: false })
      return
    }
    node.childNodes.forEach((child) => collect(child, [...chain, node], performance, atoms))
  }

  const instances: Array<{ id: string, root: HTMLElement, text: HTMLElement }> = []
  const layout = (atoms: Atom[]) => {
    const result: HTMLElement[] = []
    let group: Atom[] = []
    let instance: { id: string, root: HTMLElement, text: HTMLElement } | undefined
    const flush = () => {
      const custom = group[0]?.custom
      const nodes = group.map((atom) => atom.el)
      if (group.length > 1 && group.some((atom) => atom.unit)) {
        const box = span('tfx-word')
        box.append(...nodes.splice(0))
        nodes.push(box)
      }
      if (custom && nodes.length) {
        if (instance?.id !== custom) {
          instance = { id: custom, ...createTextEffectRoot() }
          result.push(instance.root)
          instances.push(instance)
        }
        instance.text.append(...nodes)
      } else if (nodes.length) {
        instance = undefined
        result.push(...nodes)
      }
      group = []
    }
    let length = 0
    for (const atom of atoms) {
      const last = group[group.length - 1]
      const together = last && last.unit && atom.unit && last.custom === atom.custom && length < 24
        && (closing.test(atom.text) || opening.test(last.text) || (word.test(last.text) && word.test(atom.text)))
      if (!together) { flush(); length = 0 }
      group.push(atom)
      length += atom.text.length
    }
    flush()
    return result
  }

  const visit = (block: HTMLElement) => {
    if (block.matches('li, blockquote, pre, hr, .tiptap-table-wrapper')) boxes.push({ el: block, from: tokens.length })
    if (block.tagName === 'HR') { tokens.push({ kind: 'now' }); return }
    let atoms: Atom[] = []
    const children = [...block.childNodes]
    for (const child of children) {
      if (isBlock(child)) {
        block.insertBefore(fragment(layout(atoms)), child)
        atoms = []
        visit(child)
      } else {
        collect(child, [], null, atoms)
        child.parentNode?.removeChild(child)
      }
    }
    block.append(fragment(layout(atoms)))
  }
  const fragment = (nodes: Node[]) => {
    const result = document.createDocumentFragment()
    result.append(...nodes)
    return result
  }

  visit(root)
  // Markers, borders and grids show up with the first thing inside them.
  for (const { el, from } of boxes) {
    let token = from
    while (token < tokens.length && (tokens[token].kind === 'delay' || tokens[token].kind === 'pause')) token += 1
    if (token < tokens.length) appear(el, token)
  }
  return {
    tokens,
    parts,
    inline: instances.map(({ id, root: element, text }) => markTextEffect({ kind: 'inline', id }, element, text)),
  }
}
