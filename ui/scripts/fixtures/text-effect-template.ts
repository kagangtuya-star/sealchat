import { createApp, h, nextTick, reactive, ref, type Component } from 'vue'
import TwinLayerMessage from '@/components/chat/TwinLayerMessage.vue'
import TextEffectView from '@/features/text-effect/TextEffectView.vue'
import { applyTextEffectPreset, textEffectPresets } from '@/features/text-effect/text-effect-presets'
import { createDefaultTextEffectConfig, normalizeTextEffectConfig } from '@/features/text-effect/text-effect-config'
import { textEffectTemplates, textEffectWorldKey, vTextEffects } from '@/features/text-effect-template'
import TextEffectTemplatePreview from '@/features/text-effect-template/TextEffectTemplatePreview.vue'
import { mayRunTextEffectScript } from '@/features/text-effect-template/manage'
import { normalizeUICustomizationPolicy } from '@/services/ui-customization/types'
import { isScopedStyleSheet, scopeTextEffectCss, textEffectClass } from '@/features/text-effect-template/css-scope'
import { buildTextEffectTemplateDocument, parseTextEffectTemplateFile, textEffectTemplateFileName } from '@/features/text-effect-template/transfer'
import { normalizeTextEffectTemplateId } from '@/utils/text-effect-template-id'
import { UI_CUSTOMIZATION_TRUST_KEY } from '@/services/ui-customization/trust'
import { tiptapJsonToHtml } from '@/utils/tiptap-render'
import DOMPurify from 'dompurify'
import { requests, server } from './text-effect-template-stores'

// Runs in a real browser: styles, animations and module scripts behave as they do in the app.
declare global { interface Window { textEffectResults: Promise<Array<{ name: string, error?: string }>>, guide: any[], log: string[] } }

const assert = (value: unknown, message: string) => { if (!value) throw new Error(message) }
const equal = (actual: unknown, expected: unknown, message: string) => {
  const [a, b] = [JSON.stringify(actual), JSON.stringify(expected)]
  if (a !== b) throw new Error(`${message}: ${a} !== ${b}`)
}
const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms))
const until = async (check: () => unknown, message: string, limit = 3000) => {
  for (const end = performance.now() + limit; performance.now() < end; await wait(15)) {
    try { if (check()) return } catch { /* not rendered yet */ }
  }
  throw new Error(`timed out: ${message}`)
}

const template = (id: string, more: Record<string, unknown> = {}) => ({
  id, scopeType: 'platform', kind: 'inline', name: id, css: '.char { color: rgb(1, 2, 3); }', js: '', jsHash: '', requiresTrust: false, updatedAt: 1, ...more,
})
const world = (id: string, more: Record<string, unknown> = {}) => template(id, { scopeType: 'world', requiresTrust: Boolean(more.js), ...more })
/** Logs `id:mount:<chars>:<duration>` and `id:clean`. */
const logged = (id: string, version = '') => ({
  js: `function mount({ root, chars, duration, signal }) {
    window.log.push('${id}${version}:mount:' + chars.map((char) => char.textContent).join('') + ':' + (duration === null ? 'null' : typeof duration));
    chars[0].style.letterSpacing = '3px';
    signal.addEventListener('abort', () => window.log.push('${id}${version}:abort'));
    return () => window.log.push('${id}${version}:clean');
  }`, jsHash: `hash-${id}${version}`,
})

let user = 0
/** A fresh visitor on a page of world A. */
const visit = async (templates: Record<string, unknown[]>, options: { worldId?: string, surface?: 'chat' | 'embed' | 'internal' | 'lobby', safe?: boolean } = {}) => {
  localStorage.clear()
  window.log = []
  requests.length = 0
  server.respond = ({ worldId }) => ({ worldId: worldId ?? '', templates: [...templates.platform ?? [], ...templates[worldId] ?? []] })
  textEffectTemplates.configure({ surface: options.surface ?? 'chat', worldId: options.worldId ?? 'A', slug: '' }, { safe: options.safe ?? false, authority: `user-${++user}` })
  await wait(0)
}

const mounted: Array<() => void> = []
const mount = (component: Component, props: Record<string, unknown>, worldId?: string) => {
  const host = document.createElement('div')
  document.body.append(host)
  const state = reactive({ ...props })
  const child = ref<any>()
  const app = createApp({ render: () => h(component, { ...state, ref: child }) })
  if (worldId) app.provide(textEffectWorldKey, ref(worldId))
  app.mount(host)
  const unmount = () => { app.unmount(); host.remove() }
  mounted.push(unmount)
  return { host, state, child, unmount: () => { mounted.splice(mounted.indexOf(unmount), 1); unmount() } }
}
const text = (value: string, id?: string, attrs: Record<string, unknown> = {}, marks: unknown[] = []) => ({
  type: 'text', text: value, marks: [...marks, ...(id ? [{ type: 'performance', attrs: { effect: null, enterMode: null, enterSpeed: null, toneIntensity: null, scale: null, customEffectId: id, ...attrs } }] : [])],
})
const message = (...content: unknown[]) => JSON.stringify({ type: 'doc', content: [{ type: 'paragraph', content }] })
const stageConfig = (id: string | undefined, ...content: unknown[]) => normalizeTextEffectConfig({
  ...createDefaultTextEffectConfig(), doc: JSON.parse(message(...content)), customTemplateId: id,
})
const transform = { x: 960, y: 540, width: 1400, height: 500, rotation: 0, scaleX: 1, scaleY: 1, order: 0, z: 0 }
const stage = (config: unknown, playMs = 0, props: Record<string, unknown> = {}) => mount({
  render: () => h('div', { style: 'position:relative;width:960px;height:540px' }, [
    h(TextEffectView, { config, transform, resolveImage: () => '', ...(playMs ? { playback: { durationMs: playMs, expiresAt: Date.now() + playMs } } : {}), ...props } as any),
  ]),
}, {})
const chars = (host: Element, id: string, kind = 'inline', part = '') => Array.from(host.querySelectorAll<HTMLElement>(`${part} .${textEffectClass(kind, id)}-char`))
const base = '.twin-layer-message__base'

const cases: Record<string, () => Promise<void> | void> = {
  'css cannot leave its instance': () => {
    const scope = 'sc-fx-inline-x'
    const outside = document.createElement('p')
    outside.className = 'char'
    outside.innerHTML = '<b>outside</b>'
    document.body.append(outside)
    const style = document.createElement('style')
    document.head.append(style)
    for (const source of [
      'body, .char { color: red }', '* { color: red }', ':root { color: red }', '.root ~ p, p.char { color: red }', 'p:is(.char, *) { color: red }',
      '.char { color: blue } } p { color: red }', '.char { &, body p { color: red } }', '.char { color: blue; } /* } */ p { color: red }',
      '@media all { p, b { color: red } }', ':not(.x) { color: red }', '.root + p { color: red }', '.x::before, p { color: red }',
      '.char { background: url("a)b") } p { color: red }', 'p\\{ { color: red }', '@supports (color: red) { @media all { p b { color: red } } }',
      '.a:where(p) { color: red }', '@scope (body) { p { color: red } }', '@layer x { p { color: red } }', '.char { --x: } p { color: red } }',
      ':host, html p { color: red }', '.char { @media all { body p & , p { color: red } } }', '.char { background: url(a{b) } p { color: red }',
    ]) {
      let css = ''
      try { css = scopeTextEffectCss(source, scope).css } catch { continue }
      style.textContent = css
      for (const element of [outside, outside.firstElementChild!, document.body, document.documentElement]) {
        assert(getComputedStyle(element).color !== 'rgb(255, 0, 0)', `escaped with ${source} -> ${css}`)
      }
      if (style.sheet!.cssRules.length) assert(isScopedStyleSheet(style.sheet!.cssRules, scope), `unscoped rule from ${source}`)
    }
    outside.remove()
    style.remove()
    equal(scopeTextEffectCss('@import "x"; .char { position: fixed; color: red } @font-face { font-family: x }', scope).ignored.sort(), ['@font-face', '@import', 'position: fixed'], 'ignored parts')
    for (const broken of ['.char { color: red', 'color: red', '.char { content: "x }', '/* open', '@keyframes a { sometimes { color: red } }']) {
      let failed = false
      try { scopeTextEffectCss(broken, scope) } catch { failed = true }
      assert(failed, `accepted ${broken}`)
    }
  },

  'references are plain IDs and survive the renderers': () => {
    equal(['aB3_-x', '', 'a b', '"><img>', 'a'.repeat(65), null, { js: 'x' }].map(normalizeTextEffectTemplateId), ['aB3_-x', null, null, null, null, null, null], 'IDs')
    const html = DOMPurify.sanitize(tiptapJsonToHtml(message(text('幽', 'tpl'), text('灵', '" onclick="x'))))
    assert(html.includes('data-performance-custom-effect="tpl"') && !html.includes('onclick'), html)
    const old = tiptapJsonToHtml(message(text('旧', undefined), { type: 'text', text: '波浪', marks: [{ type: 'performance', attrs: { effect: 'wave' } }] }))
    assert(!old.includes('custom-effect') && old.includes('wave'), old)
    equal(stageConfig('bad id').customTemplateId, undefined, 'stage ID')
    assert(!('customTemplateId' in JSON.parse(JSON.stringify(createDefaultTextEffectConfig()))), 'old stage objects stay as they are')
    const config = stageConfig('stage1', text('字'))
    equal(applyTextEffectPreset(config, textEffectPresets.find((preset) => !JSON.stringify(preset).includes('companion')) ?? textEffectPresets[0], ((effectId: string) => ({ id: 'x', effectId })) as any).customTemplateId, 'stage1', 'presets keep the template')
  },

  'exports read back without scope, state or IDs': () => {
    const document = buildTextEffectTemplateDocument([world('secret', { name: '引号"与\\换行\n', enabled: true, scopeId: 'A', createdBy: 'me', js: 'function mount() {}' }) as any, template('b', { kind: 'stage' }) as any])
    equal(Object.keys(document), ['format', 'version', 'templates'], 'document')
    equal(document.templates.map((item) => Object.keys(item)), [['kind', 'name', 'css', 'js'], ['kind', 'name', 'css', 'js']], 'fields')
    equal(parseTextEffectTemplateFile(`\ufeff${JSON.stringify(document, null, 2)}`), document, 'round trip')
    equal(textEffectTemplateFileName('幽灵/低语 1'), 'sealchat-text-effect-幽灵_低语_1.json', 'file name')
  },

  'history, playback and replay share one effect': async () => {
    await visit({ platform: [template('p', logged('p'))] })
    const content = message(text('普通'), text('幽灵 ', 'p', { enterMode: 'typewriter', enterSpeed: 9 }), text('低', 'p', {}, [{ type: 'bold' }]), text('尾'))
    const history = mount(TwinLayerMessage, { content })
    await until(() => window.log.length, 'history script')
    equal(window.log, ['p:mount:幽灵低:null'], 'history')
    const settled = chars(history.host, 'p', 'inline', base)
    equal(settled.map((char) => [char.textContent, char.style.getPropertyValue('--i')]), [['幽', '0'], ['灵', '1'], ['低', '2']], 'characters')
    equal(getComputedStyle(settled[1]).getPropertyValue('--count'), '3', 'count')
    equal(getComputedStyle(settled[0]).color, 'rgb(1, 2, 3)', 'style')
    assert(settled[2].closest('strong'), 'formatting lost')
    equal(history.host.querySelector(base)!.textContent!.replace(/\s/g, ' '), '普通幽灵 低尾', 'text changed')
    history.unmount()
    equal(window.log.slice(1), ['p:abort', 'p:clean'], 'unmount')

    window.log = []
    const live = mount(TwinLayerMessage, { content, autoplay: true })
    await until(() => chars(live.host, 'p', 'inline', '.twin-layer-message__overlay').length, 'overlay characters')
    equal(getComputedStyle(chars(live.host, 'p', 'inline', '.twin-layer-message__overlay')[0]).color, 'rgb(1, 2, 3)', 'style while appearing')
    await until(() => live.host.querySelector('.is-completed') && window.log.length, 'completion')
    await wait(120)
    const running = () => window.log.filter((line) => line.includes('mount')).length - window.log.filter((line) => line.includes('clean')).length
    equal(running(), 1, 'one running script after playback')
    for (let i = 0; i < 3; i += 1) await live.child.value.replay()
    await until(() => live.host.querySelector('.is-completed'), 'replay completion')
    await wait(150)
    equal(running(), 1, 'one running script after replays')
    live.unmount()
    equal(running(), 0, 'nothing left')
  },

  'worlds do not share templates': async () => {
    await visit({ platform: [template('p')], A: [world('a')], B: [world('b')] })
    const page = mount(TwinLayerMessage, { content: message(text('甲', 'a'), text('乙', 'b'), text('平', 'p')) })
    const foreign = mount(TwinLayerMessage, { content: message(text('甲', 'a'), text('乙', 'b')) }, 'B')
    const color = (host: Element, id: string) => getComputedStyle(chars(host, id, 'inline', base)[0]).color
    await until(() => color(page.host, 'a') === 'rgb(1, 2, 3)' && color(foreign.host, 'b') === 'rgb(1, 2, 3)', 'styles')
    await wait(50)
    // World A may ask once more, for the reference it does not know.
    equal([requests.filter(({ worldId }) => worldId === 'B').length, requests.length <= 3], [1, true], 'requests')
    equal(textEffectTemplates.list('inline').map(({ id }) => id), ['p', 'a'], 'offered on the page')
    equal(textEffectTemplates.list('inline', 'B').map(({ id }) => id), ['p', 'b'], 'offered in B')
    assert(color(page.host, 'b') !== 'rgb(1, 2, 3)' && color(foreign.host, 'a') !== 'rgb(1, 2, 3)', 'styles crossed worlds while both were mounted')
    foreign.unmount()
    await wait(20)
    assert(color(page.host, 'b') !== 'rgb(1, 2, 3)', 'template of B used in A')
    textEffectTemplates.configure({ surface: 'chat', worldId: 'B', slug: '' }, { safe: false, authority: `user-${user}` })
    await wait(50)
    assert(color(page.host, 'a') !== 'rgb(1, 2, 3)', 'template of A survived the world switch')
    equal(color(page.host, 'b'), 'rgb(1, 2, 3)', 'template of B missing after the switch')
    equal(color(page.host, 'p'), 'rgb(1, 2, 3)', 'platform template after the switch')
  },

  'failed requests retry but successful empty lists stay cached': async () => {
    await visit({ B: [world('b')] })
    const respond = server.respond
    server.respond = () => { throw new Error('offline') }
    await textEffectTemplates.ensure('B')
    server.respond = respond
    await Promise.all([textEffectTemplates.ensure('B'), textEffectTemplates.ensure('B')])
    equal(textEffectTemplates.list('inline', 'B').map(({ id }) => id), ['b'], 'retry after network failure')
    equal(requests.filter(({ worldId }) => worldId === 'B').length, 2, 'concurrent retries share one request')
    await textEffectTemplates.ensure()
    await textEffectTemplates.ensure()
    equal(requests.filter(({ worldId }) => worldId === 'A').length, 1, 'empty list is a valid result')
  },

  'navigation forgets inactive worlds and keeps shared panes': async () => {
    await visit({ A: [world('a')], B: [world('b')], C: [world('c')] })
    const picker = { setup() { void textEffectTemplates.useWorld('B'); return () => null } }
    const first = mount(picker, {})
    await textEffectTemplates.ensure('B')
    first.unmount()
    const second = mount(picker, {})
    const third = mount(picker, {})
    second.unmount()
    await textEffectTemplates.ensure('B')
    equal(requests.length, 1, 'replacing a preview reuses its request')
    const pane = mount(TwinLayerMessage, { content: message(text('甲', 'a')) }, 'A')
    await until(() => textEffectTemplates.list('inline', 'A').length, 'active pane')
    requests.length = 0
    textEffectTemplates.configure({ surface: 'chat', worldId: 'C', slug: '' }, { safe: false, authority: `user-${user}` })
    await textEffectTemplates.ensure('C')
    equal(requests.map(({ worldId }) => worldId).sort(), ['A', 'B', 'C'], 'live pane and last shared picker follow navigation')
    third.unmount()
    pane.unmount()
    requests.length = 0
    await textEffectTemplates.refresh()
    equal(requests.map(({ worldId }) => worldId), ['C'], 'closed pane did not reload')
    equal(['A', 'B'].map((id) => textEffectTemplates.list('inline', id).length), [0, 0], 'closed worlds released their lists')
    requests.length = 0
    textEffectTemplates.configure({ surface: 'chat', worldId: 'B', slug: '' }, { safe: false, authority: `user-${user}` })
    await textEffectTemplates.ensure('B')
    equal(requests.map(({ worldId }) => worldId), ['B'], 'navigation did not reload closed worlds')
  },

  'disabled trusted scripts stay off in automatic previews': async () => {
    await visit({})
    const script = { id: 'off', scopeType: 'world' as const, ...logged('off') }
    localStorage.setItem(UI_CUSTOMIZATION_TRUST_KEY, JSON.stringify({ off: { jsHash: script.jsHash, decision: 'trusted' } }))
    const policy = normalizeUICustomizationPolicy({ allowWorldJs: true })
    const canRun = (enabled: boolean) => mayRunTextEffectScript({ ...script, enabled }, { type: 'world', worldId: 'A' }, policy)
    equal([canRun(false), canRun(true)], [false, true], 'automatic preview respects enablement')
  },

  'blank stage samples have text': async () => {
    await visit({})
    const page = mount(TextEffectTemplatePreview, { template: world('s', { kind: 'stage' }), text: '', style: 'width:400px;height:225px' })
    await until(() => page.host.querySelector('.tfx-view.is-ready'), 'stage preview')
    equal(page.host.querySelector('.tfx-doc')!.textContent, '文字演出', 'default sample')
  },

  'kinds are not interchangeable': async () => {
    await visit({ platform: [template('p')], A: [world('s', { kind: 'stage' })] })
    const page = mount(TwinLayerMessage, { content: message(text('台', 's')) })
    const show = stage(stageConfig('p', text('字')))
    await wait(150)
    assert(getComputedStyle(chars(page.host, 's', 'inline', base)[0]).color !== 'rgb(1, 2, 3)', 'stage template in rich text')
    assert(getComputedStyle(chars(show.host, 'p', 'stage')[0]).color !== 'rgb(1, 2, 3)', 'inline template on stage')
  },

  'equal keyframe names stay apart': async () => {
    const css = (to: string) => `.char { animation: same 1s linear infinite } @keyframes same { from, to { color: ${to} } }`
    await visit({ platform: [template('k1', { css: css('rgb(10, 0, 0)') }), template('k2', { css: css('rgb(0, 20, 0)') })] })
    const page = mount(TwinLayerMessage, { content: message(text('一', 'k1'), text('二', 'k2')) })
    const color = (id: string) => getComputedStyle(chars(page.host, id, 'inline', base)[0]).color
    await until(() => color('k1') === 'rgb(10, 0, 0)' && color('k2') === 'rgb(0, 20, 0)', 'separate animations')
  },

  'world scripts wait for trust of their exact version': async () => {
    const templates = { A: [world('t', logged('t', '1'))] }
    await visit(templates)
    const page = mount(TwinLayerMessage, { content: message(text('信', 't')) })
    await until(() => textEffectTemplates.pending.value.length, 'trust question')
    equal(textEffectTemplates.pending.value.map(({ id, jsHash, worldId }) => [id, jsHash, worldId]), [['t', 'hash-t1', 'A']], 'question')
    equal(getComputedStyle(chars(page.host, 't', 'inline', base)[0]).color, 'rgb(1, 2, 3)', 'styles need no trust')
    equal(window.log, [], 'ran without trust')
    textEffectTemplates.deny(['t'])
    await wait(30)
    equal([window.log.length, textEffectTemplates.pending.value.length], [0, 0], 'denied')
    localStorage.removeItem(UI_CUSTOMIZATION_TRUST_KEY)
    textEffectTemplates.reevaluate()
    await until(() => textEffectTemplates.pending.value.length, 'question after reset')
    textEffectTemplates.trust(['t'])
    await until(() => window.log.length, 'trusted script')
    templates.A = [world('t', logged('t', '2'))]
    await textEffectTemplates.refresh()
    await until(() => textEffectTemplates.pending.value.length, 'question after a change')
    equal(window.log, ['t1:mount:信:null', 't1:abort', 't1:clean'], 'changed script ran without a new decision')
    textEffectTemplates.postpone(['t'])
    await wait(30)
    equal([window.log.length, textEffectTemplates.pending.value.length], [3, 0], 'postponed')
  },

  'failures leave readable text': async () => {
    await visit({ platform: [
      template('syntax', { js: 'function mount( {', jsHash: 'e1' }), template('nomount', { js: 'const x = 1', jsHash: 'e2' }),
      template('throws', { js: "function mount({ root, chars }) { root.style.opacity = '0'; chars.forEach((c) => c.animate([{ opacity: 0 }, { opacity: 0 }], { duration: 1e6 })); throw new Error('boom') }", jsHash: 'e3' }),
      template('rejects', { js: "async function mount({ text, root }) { root.style.display = 'none'; await null; throw new Error('later') }", jsHash: 'e4' }),
      template('css', { css: '.char { color: red' }),
    ] })
    const errors = console.error
    console.error = () => {}
    const ids = ['syntax', 'nomount', 'throws', 'rejects', 'css', 'gone']
    const page = mount(TwinLayerMessage, { content: message(...ids.map((id) => text('文', id))) })
    await until(() => textEffectTemplates.errors.size === 5, 'reported errors')
    await wait(50)
    console.error = errors
    equal(textEffectTemplates.errors.get('throws'), 'boom', 'message')
    for (const id of ids) {
      const [char] = chars(page.host, id, 'inline', base)
      const style = getComputedStyle(char.closest('.sc-fx-root')!)
      equal([char.textContent, style.opacity, style.display === 'none', getComputedStyle(char).opacity], ['文', '1', false, '1'], id)
    }
  },

  'updates, removal and safe mode apply to what is on screen': async () => {
    const templates = { platform: [template('u', logged('u'))] as unknown[] }
    await visit(templates)
    const page = mount(TwinLayerMessage, { content: message(text('改', 'u')) })
    await until(() => window.log.length, 'script')
    const color = () => getComputedStyle(chars(page.host, 'u', 'inline', base)[0]).color
    const before = document.querySelectorAll('style[data-sc-text-effect]').length
    templates.platform = [template('u', { css: '.char { color: rgb(9, 9, 9) }', ...logged('u') })]
    await textEffectTemplates.refresh()
    await until(() => color() === 'rgb(9, 9, 9)', 'new styles')
    equal([window.log.length, document.querySelectorAll('style[data-sc-text-effect]').length], [1, before], 'style edits restart nothing')
    templates.platform = []
    await textEffectTemplates.refresh()
    await until(() => window.log.includes('u:clean'), 'removal')
    equal([page.host.querySelector(base)!.textContent, chars(page.host, 'u', 'inline', base)[0].style.letterSpacing], ['改', ''], 'text after removal')
    templates.platform = [template('u', logged('u'))]
    await textEffectTemplates.refresh()
    await until(() => window.log.at(-1)?.includes('mount'), 'return')
    textEffectTemplates.configure({ surface: 'chat', worldId: 'A', slug: '' }, { safe: true, authority: `user-${user}` })
    await wait(30)
    equal([window.log.at(-1), document.querySelectorAll('style[data-sc-text-effect]').length, textEffectTemplates.list('inline').length], ['u:clean', 0, 0], 'safe mode')
    page.unmount()
    requests.length = 0
    const later = mount(TwinLayerMessage, { content: message(text('安', 'u')) })
    await wait(50)
    equal([requests.length, later.host.querySelector(base)!.textContent], [0, '安'], 'safe mode asks for nothing')
  },

  'drafts stay in their preview': async () => {
    await visit({ A: [world('d')] })
    const page = mount(TwinLayerMessage, { content: message(text('正', 'd'), text('稿', 'draft_1')) })
    textEffectTemplates.setDraft({ id: 'draft_1', kind: 'inline', name: '稿', css: '.char { color: rgb(7, 7, 7) }', ...logged('draft', '1') })
    await until(() => window.log.length, 'draft script')
    equal(['d', 'draft_1'].map((id) => getComputedStyle(chars(page.host, id, 'inline', base)[0]).color), ['rgb(1, 2, 3)', 'rgb(7, 7, 7)'], 'styles')
    equal(textEffectTemplates.list('inline').map(({ id }) => id), ['d'], 'drafts are not offered')
    textEffectTemplates.setDraft({ id: 'draft_1', kind: 'inline', name: '稿', css: '.char { color: rgb(8, 8, 8) }', ...logged('draft', '1') })
    await wait(40)
    equal(window.log.length, 1, 'a style change restarted the script')
    textEffectTemplates.removeDraft('draft_1')
    await until(() => window.log.includes('draft1:clean'), 'draft cleanup')
  },

  'stage previews stand still and playback runs with inline effects': async () => {
    await visit({ platform: [template('p', logged('p'))], A: [world('s', { kind: 'stage', css: '.root { outline: 1px solid rgb(4, 5, 6) } .char { background-color: rgb(1, 1, 1) }', ...logged('s') })] })
    const config = stageConfig('s', text('演出'), text('正文', 'p', { effect: 'wave', enterMode: 'typewriter' }))
    const still = stage(config)
    await until(() => getComputedStyle(chars(still.host, 's', 'stage')[0] ?? document.body).backgroundColor === 'rgb(1, 1, 1)', 'still styles')
    await wait(60)
    equal([window.log.length, textEffectTemplates.pending.value.length], [0, 0], 'a still composition asks for and runs nothing')
    const plain = stage(stageConfig(undefined, text('演出正文')))
    await wait(80)
    const size = (host: Element) => { const { width, height } = host.querySelector('.tfx-doc')!.getBoundingClientRect(); return [Math.round(width), Math.round(height)] }
    equal(size(still.host), size(plain.host), 'layout')
    still.unmount()
    plain.unmount()

    const live = stage(config, 2500)
    await until(() => textEffectTemplates.pending.value.length, 'trust question during playback')
    textEffectTemplates.trust(['s'])
    await until(() => window.log.length === 2, 'both scripts')
    equal([...window.log].sort(), ['p:mount:正文:number', 's:mount:演出正文:number'], 'mounts')
    const [char] = chars(live.host, 'p', 'inline')
    assert(char.closest(`.${textEffectClass('stage', 's')}-char`) || char.querySelector(`.${textEffectClass('stage', 's')}-char`), 'both effects on one character')
    equal([getComputedStyle(char).color, getComputedStyle(live.host.querySelector(`.${textEffectClass('stage', 's')}-root`)!).outlineColor], ['rgb(1, 2, 3)', 'rgb(4, 5, 6)'], 'both styles')
    const frame = live.host.querySelector('.tfx-frame')!.getBoundingClientRect()
    const root = live.host.querySelector(`.${textEffectClass('stage', 's')}-root`)!.getBoundingClientRect()
    equal([root.width, root.height].map(Math.round), [frame.width, frame.height].map(Math.round), 'the root fills the frame')
    live.unmount()
    equal(window.log.filter((line) => line.includes('clean')).length, 2, 'cleanup')

    window.log = []
    const calm = stage(config, 1500, { reduced: true })
    await wait(300)
    equal([window.log.length, calm.host.querySelector('.tfx-doc')!.textContent], [0, '演出正文'], 'reduced motion')
  },

  'a missing stage template keeps the presentation': async () => {
    await visit({})
    const live = stage(stageConfig('gone', text('照常演出')), 1200)
    await until(() => live.host.querySelector('.tfx-view.is-ready .is-playing'), 'playback')
    equal(live.host.querySelector('.tfx-doc')!.textContent, '照常演出', 'text')
  },

  'plain rich text runs effects through the directive': async () => {
    await visit({ platform: [template('p', logged('p'))] })
    const html = ref(DOMPurify.sanitize(tiptapJsonToHtml(message(text('便签', 'p')))))
    const note = mount({ directives: { textEffects: vTextEffects }, setup: () => ({ html }), render: undefined, template: '<div v-html="html" v-text-effects="html" />' } as Component, {})
    await until(() => window.log.length, 'script')
    html.value = DOMPurify.sanitize(tiptapJsonToHtml(message(text('改写', 'p'))))
    await nextTick()
    await until(() => window.log.length === 4, 'rerun')
    equal(window.log, ['p:mount:便签:null', 'p:abort', 'p:clean', 'p:mount:改写:null'], 'log')
    note.unmount()
    equal(window.log.length, 6, 'cleanup')
  },

  'both guide examples work as described': async () => {
    const [ghost, ember] = ['幽灵低语', '余烬聚字'].map((name) => window.guide.flatMap(({ templates }) => templates).find((item) => item.name === name))
    await visit({ platform: [template('ghost', ghost)], A: [template('ember', { ...ember, jsHash: 'ember' })] })
    for (const { css } of [ghost, ember]) equal(scopeTextEffectCss(css, 'x').ignored, [], 'unsupported parts')
    const chat = mount(TwinLayerMessage, { content: message(text('低语', 'ghost')) })
    await until(() => chars(chat.host, 'ghost', 'inline', base)[1]?.getAnimations().length, 'ghost animation')
    const [first, second] = chars(chat.host, 'ghost', 'inline', base)
    equal([first, second].map((char) => char.getAnimations()[0].effect!.getTiming().delay), [0, 90], 'delays')
    equal(getComputedStyle(first).color, 'rgb(47, 174, 148)', 'colour')
    const show = stage(stageConfig('ember', text('余烬')), 3000)
    await until(() => chars(show.host, 'ember', 'stage')[0]?.getAnimations().length === 2, 'ember animations')
    const char = chars(show.host, 'ember', 'stage')[1]
    const entrance = char.getAnimations().find((animation) => !(animation instanceof CSSAnimation))!
    assert(Number(entrance.effect!.getTiming().duration) <= 3000 * 0.35, 'the entrance follows the duration')
    entrance.currentTime = 0
    equal([getComputedStyle(char).opacity, getComputedStyle(char).transform === 'none'], ['0', false], 'gathering')
    entrance.finish()
    equal([getComputedStyle(char).opacity, char.getAnimations().length], ['1', 1], 'gathered')
    assert(getComputedStyle(char).textShadow !== 'none', 'glow')
    equal(textEffectTemplates.errors.size, 0, 'errors')
  },
}

window.textEffectResults = (async () => {
  const results = []
  for (const [name, run] of Object.entries(cases)) {
    let error: string | undefined
    try { await run() } catch (cause) { error = cause instanceof Error ? cause.message : String(cause) }
    mounted.splice(0).forEach((unmount) => unmount())
    results.push({ name, error })
  }
  return results
})()
