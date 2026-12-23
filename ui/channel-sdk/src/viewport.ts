// Embed viewport: tells a page how the host presents it. The host may render
// the iframe larger than its logical window ("bleed"); the page then keeps its
// main UI inside `safeArea` and may paint decoration outside of it.
//
// Only layout numbers are exchanged, so this needs no session, capability or
// bridge policy. The host sends the logical area as fractions of the rendered
// viewport; pixels are always computed here from the page's own innerWidth and
// innerHeight, so they stay page CSS px under host zoom and stage cameras.
export const EMBED_VIEWPORT_SUBSCRIBE = 'sealchat.embed.viewport.subscribe'
export const EMBED_VIEWPORT_STATE = 'sealchat.embed.viewport.state'

export interface EmbedViewportRect { x: number; y: number; width: number; height: number }

export interface EmbedViewport {
  /** Actual page viewport in CSS px. */
  width: number
  height: number
  /** Logical window inside the viewport; equals the viewport without bleed. */
  safeArea: EmbedViewportRect
  /** Effective extra size per side relative to the logical window (0.25 = 25%). */
  bleed: number
  /** The host shows its own content behind transparent page areas. */
  transparent: boolean
  /** false when the host presents the page as display only. */
  interactive: boolean
  /** false until a host that supports this protocol answered. */
  hosted: boolean
}

export interface EmbedViewportInsets { left: number; top: number; right: number; bottom: number }

export type EmbedViewportHandler = (viewport: EmbedViewport) => void

interface HostState {
  insets: EmbedViewportInsets
  bleed: number
  transparent: boolean
  interactive: boolean
  hosted: boolean
}

const DEFAULT_HOST: HostState = { insets: { left: 0, top: 0, right: 0, bottom: 0 }, bleed: 0, transparent: false, interactive: true, hosted: false }
const round = (value: number) => Math.round(value * 100) / 100
const fraction = (value: unknown) => typeof value === 'number' && Number.isFinite(value) ? Math.min(0.49, Math.max(0, value)) : 0

export const computeEmbedViewport = (width: number, height: number, host: Partial<HostState> = {}): EmbedViewport => {
  const { insets, bleed, transparent, interactive, hosted } = { ...DEFAULT_HOST, ...host }
  const x = round(width * insets.left)
  const y = round(height * insets.top)
  return {
    width,
    height,
    safeArea: { x, y, width: round(width - x - width * insets.right), height: round(height - y - height * insets.bottom) },
    bleed,
    transparent,
    interactive,
    hosted,
  }
}

/** Returns null for anything that is not a valid viewport state message. */
export const parseEmbedViewportState = (value: unknown): HostState | null => {
  if (!value || typeof value !== 'object') return null
  const data = value as Record<string, any>
  if (data.type !== EMBED_VIEWPORT_STATE || data.version !== 1 || !data.insets || typeof data.insets !== 'object') return null
  return {
    insets: { left: fraction(data.insets.left), top: fraction(data.insets.top), right: fraction(data.insets.right), bottom: fraction(data.insets.bottom) },
    bleed: typeof data.bleed === 'number' && Number.isFinite(data.bleed) ? Math.min(1, Math.max(0, data.bleed)) : 0,
    transparent: data.transparent === true,
    interactive: data.interactive !== false,
    hosted: true,
  }
}

const createEmbedViewport = () => {
  const handlers = new Set<EmbedViewportHandler>()
  let host: HostState = DEFAULT_HOST
  let started = false
  let signature = ''
  let current: EmbedViewport | null = null

  const refresh = () => {
    const next = computeEmbedViewport(window.innerWidth, window.innerHeight, host)
    const nextSignature = JSON.stringify(next)
    if (nextSignature === signature) return
    signature = nextSignature
    current = next
    const style = document.documentElement?.style
    if (style) {
      style.setProperty('--sc-safe-left', `${next.safeArea.x}px`)
      style.setProperty('--sc-safe-top', `${next.safeArea.y}px`)
      style.setProperty('--sc-safe-width', `${next.safeArea.width}px`)
      style.setProperty('--sc-safe-height', `${next.safeArea.height}px`)
    }
    for (const handler of [...handlers]) handler(next)
  }

  const start = () => {
    if (started || typeof window === 'undefined' || typeof document === 'undefined') return
    started = true
    // One listener pair for the page's lifetime; the page itself is the owner.
    window.addEventListener('resize', refresh)
    if (window.parent !== window) {
      window.addEventListener('message', (event: MessageEvent) => {
        if (event.source !== window.parent) return
        const next = parseEmbedViewportState(event.data)
        if (!next) return
        host = next
        refresh()
      })
      const subscribe = () => window.parent.postMessage({ type: EMBED_VIEWPORT_SUBSCRIBE, version: 1 }, '*')
      subscribe()
      if (document.readyState !== 'complete') window.addEventListener('load', () => { if (!host.hosted) subscribe() }, { once: true })
    }
    refresh()
  }

  return {
    /** Current viewport. Older SealChat hosts never answer: the safe area is then the whole page. */
    get(): EmbedViewport {
      start()
      return current ? { ...current, safeArea: { ...current.safeArea } } : computeEmbedViewport(0, 0)
    },
    /** Calls handler now and after every real change; returns the unsubscribe function. */
    onChanged(handler: EmbedViewportHandler): () => void {
      start()
      handlers.add(handler)
      handler(this.get())
      return () => { handlers.delete(handler) }
    },
  }
}

export const embedViewport = createEmbedViewport()
