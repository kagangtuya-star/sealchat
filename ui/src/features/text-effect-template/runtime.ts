import { onScopeDispose, shallowReactive, shallowRef } from 'vue'
import type { UICustomizationContext } from '@/services/ui-customization/types'
import type { TrustStore, TrustSubject } from '@/services/ui-customization/trust'
import { isScopedStyleSheet, scopeTextEffectCss, textEffectClass } from './css-scope'
import type { RuntimeTextEffectTemplate, TextEffectTemplateKind, TextEffectTemplateMount } from './types'

// Resolves template references for one page. Renderers only build the DOM contract and
// attach it; styles, script authorization, updates and cleanup all happen here, so a
// template that is missing, disabled or broken leaves the plain text untouched.

export interface TextEffectTemplateRequest {
  surface: UICustomizationContext['surface']
  worldId: string
  slug: string
}
type Mount = (context: TextEffectTemplateMount) => unknown

export interface TextEffectInstance {
  kind: TextEffectTemplateKind
  id: string
  /** World that owns the content; empty for the world of the page. */
  worldId?: string
  root: HTMLElement
  text: HTMLElement
  chars: HTMLElement[]
  duration?: () => number
  /** Applies styles only; `play(true)` starts the script. */
  still?: boolean
}

interface LiveInstance extends TextEffectInstance {
  running: string
  controller?: AbortController
  cleanup?: () => void
  restore: Array<[HTMLElement, string | null]>
}
interface PageContext {
  worldId: string
  templates: Map<string, RuntimeTextEffectTemplate>
  loaded: boolean
  loading?: Promise<void>
  /** References that stayed unknown after a reload; asked for once per context. */
  missing: Set<string>
}

const isDynamic = (animation: Animation) => !(typeof CSSAnimation !== 'undefined' && animation instanceof CSSAnimation)
  && !(typeof CSSTransition !== 'undefined' && animation instanceof CSSTransition)

export const createTextEffectTemplateRuntime = ({ load, trust, importModule, document: doc, now = Date.now }: {
  load: (request: TextEffectTemplateRequest) => Promise<{ worldId: string, templates: RuntimeTextEffectTemplate[] }>
  trust: TrustStore
  importModule: (source: string) => Promise<Record<string, unknown>>
  document: Document
  now?: () => number
}) => {
  const contexts = shallowReactive(new Map<string, PageContext>())
  const drafts = shallowReactive(new Map<string, RuntimeTextEffectTemplate>())
  const pending = shallowRef<TrustSubject[]>([])
  const errors = shallowReactive(new Map<string, string>())
  const live = new Set<LiveInstance>()
  const styles = new Map<string, { element: HTMLStyleElement, css: string }>()
  const modules = new Map<string, Promise<Mount>>()
  const postponed = new Set<string>()
  const wanted = new Map<string, number>()
  let base: TextEffectTemplateRequest | null = null
  let baseKey = ''
  let authority = ''
  let safe = false
  let generation = 0
  let syncing = false
  let lastReload = 0

  const contextKey = (worldId?: string) => worldId && worldId !== base?.worldId ? worldId : ''
  const lookup = (kind: TextEffectTemplateKind, id: string, worldId?: string) => {
    if (safe) return null
    const template = drafts.get(id) ?? contexts.get(contextKey(worldId))?.templates.get(id)
    return template?.kind === kind ? template : null
  }

  const report = (template: RuntimeTextEffectTemplate, error: unknown) => {
    const message = error instanceof Error ? error.message : String(error)
    if (errors.get(template.id) === message) return
    errors.set(template.id, message)
    console.error(`[SealChat text effect] "${template.name}" (${template.id}) failed:`, error)
  }

  const useStyle = (template: RuntimeTextEffectTemplate) => {
    const scope = textEffectClass(template.kind, template.id)
    const previous = styles.get(scope)
    if (previous?.css === template.css) return
    previous?.element.remove()
    const element = doc.createElement('style')
    element.dataset.scTextEffect = template.id
    styles.set(scope, { element, css: template.css })
    try {
      // Transforms need boxes; without a stylesheet the characters stay ordinary inline text.
      element.textContent = `:where(.${scope}-root .${scope}-char) { display: inline-block; }\n${scopeTextEffectCss(template.css, scope).css}`
      doc.head.appendChild(element)
      if (element.sheet && !isScopedStyleSheet(element.sheet.cssRules, scope)) throw new Error('CSS 包含无法隔离的规则')
      errors.delete(template.id)
    } catch (error) {
      element.remove()
      report(template, error)
    }
  }

  const loadMount = (template: RuntimeTextEffectTemplate) => {
    const key = `${template.id}:${template.jsHash}`
    let module = modules.get(key)
    if (!module) {
      const source = /^\s*export\s+default\b/m.test(template.js) ? template.js : `${template.js}\n;export { mount as default };`
      module = importModule(source).then((loaded) => {
        if (typeof loaded.default !== 'function') throw new Error('JavaScript 须定义 mount 函数')
        return loaded.default as Mount
      })
      modules.set(key, module)
      module.catch(() => {})
    }
    return module
  }

  const subject = (template: RuntimeTextEffectTemplate, worldId: string): TrustSubject => ({
    id: template.id, jsHash: template.jsHash, name: template.name, worldId,
  })
  const decision = (template: RuntimeTextEffectTemplate) => template.requiresTrust ? trust.decisionOf(template.id, template.jsHash) : 'trusted'

  const stop = (instance: LiveInstance) => {
    if (!instance.running) return
    instance.running = ''
    const { controller, cleanup, restore } = instance
    instance.controller = instance.cleanup = undefined
    instance.restore = []
    delete instance.root.dataset.scFxScript
    controller?.abort()
    try { cleanup?.() } catch (error) { console.error('[SealChat text effect] cleanup failed:', error) }
    for (const [element, style] of restore) {
      element.getAnimations?.().filter(isDynamic).forEach((animation) => animation.cancel())
      if (style === null) element.removeAttribute('style')
      else element.setAttribute('style', style)
    }
  }

  const detach = (instance: LiveInstance) => {
    instance.root.classList.remove(`${textEffectClass(instance.kind, instance.id)}-root`)
    stop(instance)
  }

  const start = (instance: LiveInstance, template: RuntimeTextEffectTemplate) => {
    const controller = new AbortController()
    instance.running = template.jsHash
    instance.controller = controller
    loadMount(template).then((mount) => {
      if (controller.signal.aborted) return undefined
      instance.restore = [instance.root, instance.text, ...instance.chars].map((element) => [element, element.getAttribute('style')])
      instance.root.dataset.scFxScript = ''
      return mount({
        root: instance.root, chars: [...instance.chars], signal: controller.signal,
        duration: instance.duration ? Math.max(0, Math.round(instance.duration())) : null,
      })
    }).then((cleanup) => {
      if (typeof cleanup !== 'function') return
      if (controller.signal.aborted) cleanup()
      else instance.cleanup = cleanup as () => void
    }).catch((error) => {
      if (controller.signal.aborted) return
      report(template, error)
      // The effect ends, the text stays. `running` keeps the broken script from being retried.
      if (instance.controller === controller) {
        stop(instance)
        instance.running = template.jsHash
      }
    })
  }

  const sync = () => {
    syncing = false
    const waiting = new Map<string, TrustSubject>()
    const used = new Set<string>()
    for (const instance of live) {
      const template = lookup(instance.kind, instance.id, instance.worldId)
      const scope = textEffectClass(instance.kind, instance.id)
      instance.root.classList.toggle(`${scope}-root`, !!template)
      if (template) {
        used.add(scope)
        useStyle(template)
      }
      const scripted = template?.js && !instance.still
      const allowed = scripted ? decision(template) : null
      if (scripted && !allowed && !postponed.has(`${template.id}:${template.jsHash}`)) {
        waiting.set(template.id, subject(template, contexts.get(contextKey(instance.worldId))?.worldId ?? ''))
      }
      const hash = template && allowed === 'trusted' ? template.jsHash : ''
      if (instance.running === hash) continue
      stop(instance)
      if (hash) start(instance, template!)
    }
    for (const [scope, { element }] of styles) {
      if (used.has(scope)) continue
      element.remove()
      styles.delete(scope)
    }
    pending.value = [...waiting.values()]
  }
  const schedule = () => {
    if (syncing) return
    syncing = true
    queueMicrotask(sync)
  }

  const fetchContext = (key: string): Promise<void> => {
    if (!base) return Promise.resolve()
    const current = contexts.get(key) ?? { worldId: '', templates: new Map(), loaded: false, missing: new Set<string>() }
    contexts.set(key, current)
    const epoch = generation
    const { surface } = base
    // Pages without a world of their own still show other worlds' content, with the access
    // rules of the theater for members and of public embeds for internal pages.
    const request = !key ? base : {
      surface: surface === 'internal' ? 'embed' as const : surface === 'lobby' || surface === 'auth' || surface === 'status' ? 'theater' as const : surface,
      worldId: key, slug: '',
    }
    const loading = load(request.surface === 'internal' ? { ...request, surface: 'embed', worldId: '' } : request)
      .catch(() => null)
      .then((result) => {
        if (epoch !== generation || contexts.get(key)?.loading !== loading) return
        if (!result) contexts.delete(key)
        else contexts.set(key, {
          worldId: result.worldId, loaded: true, missing: current.missing,
          templates: new Map(result.templates.map((template) => [template.id, template])),
        })
        schedule()
      })
    contexts.set(key, { ...current, loading })
    return loading
  }

  /** Loads the templates of a world once; later calls share the cached result. */
  const ensure = (worldId = ''): Promise<void> => {
    const context = contexts.get(contextKey(worldId))
    return context?.loading ?? (context?.loaded || safe ? Promise.resolve() : fetchContext(contextKey(worldId)))
  }

  // A world may have several panes and editors. Only live consumers follow navigation.
  const retain = (worldId = '') => {
    wanted.set(worldId, (wanted.get(worldId) ?? 0) + 1)
    return () => {
      const count = wanted.get(worldId) ?? 0
      if (count > 1) wanted.set(worldId, count - 1)
      else {
        wanted.delete(worldId)
        // Rebuilding a preview can replace its last instance in the same render.
        const epoch = generation
        if (contextKey(worldId)) queueMicrotask(() => {
          if (epoch === generation && !wanted.has(worldId)) contexts.delete(worldId)
        })
      }
    }
  }

  const refresh = () => {
    lastReload = now()
    const keys = new Set([...wanted.keys()].map(contextKey))
    if (contexts.has('')) keys.add('')
    return Promise.all([...keys].map(fetchContext)).then(() => undefined)
  }

  // Someone may use a template that was enabled after this page loaded its list.
  const requestMissing = (instance: TextEffectInstance) => {
    const context = contexts.get(contextKey(instance.worldId))
    if (!context?.loaded || context.missing.has(instance.id) || lookup(instance.kind, instance.id, instance.worldId)) return
    // A reference that comes too soon after a reload stays unmarked, so later content asks again.
    if (!context.loading && now() - lastReload <= 5000) return
    context.missing.add(instance.id)
    if (context.loading) return
    lastReload = now()
    void fetchContext(contextKey(instance.worldId))
  }

  return {
    pending,
    errors,
    ensure,
    refresh,
    useWorld(worldId = '') {
      onScopeDispose(retain(worldId))
      return ensure(worldId)
    },

    /** Follows the page context of UI customization. `force` reloads after a saved change. */
    configure(request: TextEffectTemplateRequest, options: { safe: boolean, authority: string, force?: boolean }) {
      const key = JSON.stringify([request.surface, request.worldId, request.slug])
      const changed = key !== baseKey || options.authority !== authority
      safe = options.safe
      if (changed) {
        generation += 1
        const sameUser = options.authority === authority
        const platform = sameUser ? [...contexts.get('')?.templates ?? []].filter(([, template]) => template.scopeType === 'platform') : []
        base = { ...request }
        baseKey = key
        authority = options.authority
        contexts.clear()
        errors.clear()
        // World effects of the previous page stop at once; platform effects simply continue.
        if (platform.length) contexts.set('', { worldId: '', templates: new Map(platform), loaded: false, missing: new Set() })
      } else if (options.force && !safe) void refresh()
      if (!safe) for (const worldId of wanted.keys()) void ensure(worldId)
      schedule()
    },

    /** Keeps the template's styles, and its script while playing, until `stop()` is called. */
    attach(instance: TextEffectInstance) {
      const entry: LiveInstance = { ...instance, running: '', restore: [] }
      live.add(entry)
      const release = retain(instance.worldId)
      void ensure(instance.worldId).then(() => { if (live.has(entry)) requestMissing(entry) })
      schedule()
      return {
        play(active: boolean) {
          if (entry.still === !active) return
          entry.still = !active
          if (!active) stop(entry)
          schedule()
        },
        stop() {
          if (!live.delete(entry)) return
          release()
          detach(entry)
          schedule()
        },
      }
    },

    /** Reactive: enabled templates an editor can offer, in management order. Call `ensure` first. */
    list: (kind: TextEffectTemplateKind, worldId?: string) => (
      safe ? [] : [...contexts.get(contextKey(worldId))?.templates.values() ?? []].filter((template) => template.kind === kind)
    ),

    /** Previews unsaved code in this window only. The caller decides whether `js` may run. */
    setDraft(draft: { id: string, kind: TextEffectTemplateKind, name: string, css: string, js: string, jsHash: string }) {
      errors.delete(draft.id)
      drafts.set(draft.id, { ...draft, scopeType: 'platform', updatedAt: 0, requiresTrust: false })
      schedule()
    },
    removeDraft(id: string) {
      drafts.delete(id)
      errors.delete(id)
      for (const key of modules.keys()) if (key.startsWith(`${id}:`)) modules.delete(key)
      schedule()
    },
    isTrusted: (id: string, jsHash: string) => trust.isTrusted(id, jsHash),

    trust(ids: string[]) { trust.trust(pending.value.filter(({ id }) => ids.includes(id))); schedule() },
    deny(ids: string[]) { trust.deny(pending.value.filter(({ id }) => ids.includes(id))); schedule() },
    postpone(ids: string[]) {
      for (const { id, jsHash } of pending.value) if (ids.includes(id)) postponed.add(`${id}:${jsHash}`)
      schedule()
    },
    reevaluate: schedule,
    dispose() {
      generation += 1
      live.forEach(detach)
      live.clear()
      wanted.clear()
      contexts.clear()
      drafts.clear()
      sync()
    },
  }
}

export type TextEffectTemplateRuntime = ReturnType<typeof createTextEffectTemplateRuntime>
