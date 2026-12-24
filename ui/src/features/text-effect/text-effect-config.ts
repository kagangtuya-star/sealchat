import {
  createDefaultMediaFxMotion,
  normalizeMediaFxMotion,
  type MediaFxMotion,
} from '../media-fx/media-fx'
import {
  isSafeStageImageUrl,
  normalizeStageSceneOverlays,
  type StageImageRef,
  type StageSceneOverlayBinding,
} from '../../views/theater/shared/stage-types'
import { normalizeTextEffectTemplateId } from '../../utils/text-effect-template-id'

// The text half of a theater effect. Placement, duration, cooldown, keywords and sound
// stay on the shared effect config; only what text needs on its own lives here.

/** UTF-8 bytes of the serialized TipTap document. Larger documents are refused, never cut. */
export const TEXT_EFFECT_DOC_MAX_BYTES = 128 * 1024
export const TEXT_EFFECT_MAX_IMAGES = 16
export const textEffectAssetWaitMs = (durationMs: number) => Math.min(1500, Math.ceil(durationMs * 0.2))

export interface TextEffectNode {
  type: string
  attrs?: Record<string, unknown>
  content?: TextEffectNode[]
  text?: string
  marks?: Array<{ type: string, attrs?: Record<string, unknown> }>
}

export const textEffectEnterEffects = [
  'none', 'fade', 'rise', 'sink', 'slide-left', 'slide-right', 'zoom', 'elastic',
  'blur', 'wipe-x', 'wipe-y', 'impact', 'slam', 'push', 'glitch',
] as const
export const textEffectExitEffects = [
  'none', 'fade', 'rise', 'sink', 'slide-left', 'slide-right', 'zoom', 'shrink',
  'blur', 'wipe-x', 'wipe-y', 'push', 'glitch', 'afterimage',
] as const
export type TextEffectEnter = typeof textEffectEnterEffects[number]
export type TextEffectExit = typeof textEffectExitEffects[number]

export const textEffectSurfaces = ['none', 'panel', 'gradient', 'banner'] as const
export const textEffectOrnaments = ['none', 'lines', 'frame', 'corners'] as const

export interface TextEffectConfig {
  version: 1
  doc: TextEffectNode
  /** Uploaded resources used inside `doc`. Derived from the document, never edited by hand. */
  images: Array<{ resourceId: string, url: string }>
  layout: {
    align: 'left' | 'center' | 'right'
    valign: 'top' | 'middle' | 'bottom'
    fit: 'shrink' | 'none' | 'clip'
    /** Uniform magnification of the whole document. */
    scale: number
    padding: number
    /** Size of text that has no explicit size. */
    fontSize: number
    lineHeight: number
    letterSpacing: number
  }
  timing: {
    mode: 'auto' | 'original'
    enter: { effect: TextEffectEnter, durationMs: number }
    exit: { effect: TextEffectExit, durationMs: number }
  }
  motion: MediaFxMotion
  style: {
    color: string
    stroke: { width: number, color: string }
    shadow: { x: number, y: number, blur: number, color: string }
    glow: { size: number, color: string }
    neon: { size: number, color: string }
    chroma: number
    sweep: { strength: number, color: string, durationMs: number }
  }
  backdrop: {
    surface: typeof textEffectSurfaces[number]
    color: string
    opacity: number
    radius: number
    ornament: typeof textEffectOrnaments[number]
    accent: string
    image: StageImageRef | null
    imageOpacity: number
    dim: number
    vignette: number
    letterbox: number
  }
  companion: {
    effect: Omit<StageSceneOverlayBinding, 'layer' | 'media'>
    area: 'frame' | 'screen'
    depth: 'back' | 'front'
  } | null
  /** Reference to a stage text effect template of the world; the code is never stored here. */
  customTemplateId?: string
}

const record = (value: unknown): Record<string, unknown> => (
  value && typeof value === 'object' && !Array.isArray(value) ? value as Record<string, unknown> : {}
)
const number = (value: unknown, fallback: number, minimum: number, maximum: number) => (
  typeof value === 'number' && Number.isFinite(value) ? Math.min(maximum, Math.max(minimum, value)) : fallback
)
const oneOf = <T extends string>(value: unknown, allowed: readonly T[], fallback: T): T => (
  (allowed as readonly unknown[]).includes(value) ? value as T : fallback
)
// Colors are assigned through CSSOM, but keep them to actual color syntax anyway.
const colorPattern = /^(?:#[0-9a-f]{3,8}|(?:rgb|hsl)a?\([\d\s.,%/+-]{1,64}\)|[a-z]{3,24})$/i
const color = (value: unknown, fallback: string) => (
  typeof value === 'string' && colorPattern.test(value.trim()) ? value.trim() : fallback
)

export const emptyTextEffectDoc = (): TextEffectNode => ({ type: 'doc', content: [{ type: 'paragraph' }] })

const isDoc = (value: unknown): value is TextEffectNode => record(value).type === 'doc'

const encoder = new TextEncoder()
export const textEffectDocBytes = (doc: TextEffectNode) => encoder.encode(JSON.stringify(doc)).length

export const walkTextEffectDoc = (node: TextEffectNode, visit: (node: TextEffectNode) => void) => {
  visit(node)
  if (Array.isArray(node.content)) node.content.forEach((child) => child && walkTextEffectDoc(child, visit))
}

/** Every image source in the document, including images used as smart link labels. */
export const textEffectImageSources = (doc: TextEffectNode) => {
  const sources = new Set<string>()
  walkTextEffectDoc(doc, ({ attrs, type }) => {
    if (type === 'image' && typeof attrs?.src === 'string') sources.add(attrs.src)
    else if (attrs?.textType === 'image' && typeof attrs.textValue === 'string') sources.add(attrs.textValue)
  })
  sources.delete('')
  return [...sources]
}

/** Points the document at different image sources (used when a personal effect moves to a world). */
export const replaceTextEffectImages = (doc: TextEffectNode, urls: Map<string, string>): TextEffectNode => {
  const next = structuredClone(doc)
  walkTextEffectDoc(next, (node) => {
    if (!node.attrs) return
    const key = node.type === 'image' ? 'src' : node.attrs.textType === 'image' ? 'textValue' : ''
    const url = key && urls.get(String(node.attrs[key]))
    if (url) node.attrs[key] = url
  })
  return next
}

/** Web addresses, own paths and chat attachment ids; never inline data or local objects. */
export const isTextEffectImageUrl = (url: string) => url.length <= 8192 && (/^id:/i.test(url) || isSafeStageImageUrl(url))

const resourcePattern = /\/theater\/resources\/([A-Za-z0-9_-]{1,128})(?:\/|$)/
export const textEffectResourceId = (url: string) => resourcePattern.exec(url)?.[1] ?? ''

const imageCache = new WeakMap<object, TextEffectConfig['images']>()
const docImages = (doc: TextEffectNode) => {
  let images = imageCache.get(doc)
  if (!images) {
    images = textEffectImageSources(doc)
      .map((url) => ({ resourceId: textEffectResourceId(url), url }))
      .filter((image) => image.resourceId)
      .slice(0, TEXT_EFFECT_MAX_IMAGES)
    imageCache.set(doc, images)
  }
  return images
}

const normalizeImage = (input: unknown): StageImageRef | null => {
  const image = record(input)
  const url = typeof image.url === 'string' ? image.url.trim() : ''
  if (!url || !isTextEffectImageUrl(url)) return null
  return {
    url,
    resourceId: typeof image.resourceId === 'string' ? image.resourceId.trim().slice(0, 128) : '',
    ...(typeof image.mimeType === 'string' ? { mimeType: image.mimeType.trim().toLowerCase().slice(0, 128) } : {}),
    ...(image.animated === true ? { animated: true } : {}),
  }
}

export const createDefaultTextEffectConfig = (): TextEffectConfig => ({
  version: 1,
  doc: { type: 'doc', content: [{ type: 'paragraph', content: [{ type: 'text', text: '在此输入文字' }] }] },
  images: [],
  layout: { align: 'center', valign: 'middle', fit: 'shrink', scale: 1, padding: 48, fontSize: 96, lineHeight: 1.35, letterSpacing: 0 },
  timing: {
    mode: 'auto',
    enter: { effect: 'fade', durationMs: 700 },
    exit: { effect: 'fade', durationMs: 600 },
  },
  motion: createDefaultMediaFxMotion(),
  style: {
    color: '#ffffff',
    stroke: { width: 0, color: '#000000' },
    shadow: { x: 0, y: 4, blur: 18, color: 'rgba(0, 0, 0, 0.75)' },
    glow: { size: 0, color: '#ffffff' },
    neon: { size: 0, color: '#38bdf8' },
    chroma: 0,
    sweep: { strength: 0, color: '#ffffff', durationMs: 2400 },
  },
  backdrop: {
    surface: 'none', color: '#000000', opacity: 0.55, radius: 0, ornament: 'none', accent: '#ffffff',
    image: null, imageOpacity: 1, dim: 0, vignette: 0, letterbox: 0,
  },
  companion: null,
})

/** Unknown fields are dropped and numbers clamped; the document itself is passed through untouched. */
export const normalizeTextEffectConfig = (input: unknown): TextEffectConfig => {
  const base = createDefaultTextEffectConfig()
  const value = record(input)
  const layout = record(value.layout)
  const timing = record(value.timing)
  const enter = record(timing.enter)
  const exit = record(timing.exit)
  const style = record(value.style)
  const stroke = record(style.stroke)
  const shadow = record(style.shadow)
  const glow = record(style.glow)
  const neon = record(style.neon)
  const sweep = record(style.sweep)
  const backdrop = record(value.backdrop)
  const companion = record(value.companion)
  const particle = normalizeStageSceneOverlays([companion.effect])[0]
  const doc = isDoc(value.doc) ? value.doc : emptyTextEffectDoc()
  const customTemplateId = normalizeTextEffectTemplateId(value.customTemplateId)
  let companionEffect: TextEffectConfig['companion'] = null
  // Uploaded overlay media belongs to another resource library, so it cannot travel with a text effect.
  if (particle && particle.effectId !== 'custom.media') {
    const { layer: _layer, media: _media, ...effect } = particle
    companionEffect = {
      effect,
      area: companion.area === 'frame' ? 'frame' : 'screen',
      depth: companion.depth === 'front' ? 'front' : 'back',
    }
  }
  return {
    version: 1,
    doc,
    images: docImages(doc),
    layout: {
      align: oneOf(layout.align, ['left', 'center', 'right'], base.layout.align),
      valign: oneOf(layout.valign, ['top', 'middle', 'bottom'], base.layout.valign),
      fit: oneOf(layout.fit, ['shrink', 'none', 'clip'], base.layout.fit),
      scale: number(layout.scale, base.layout.scale, 0.25, 6),
      padding: number(layout.padding, base.layout.padding, 0, 300),
      fontSize: number(layout.fontSize, base.layout.fontSize, 8, 400),
      lineHeight: number(layout.lineHeight, base.layout.lineHeight, 0.8, 3),
      letterSpacing: number(layout.letterSpacing, base.layout.letterSpacing, -0.1, 2),
    },
    timing: {
      mode: timing.mode === 'original' ? 'original' : 'auto',
      enter: {
        effect: oneOf(enter.effect, textEffectEnterEffects, base.timing.enter.effect),
        durationMs: Math.round(number(enter.durationMs, base.timing.enter.durationMs, 0, 10_000)),
      },
      exit: {
        effect: oneOf(exit.effect, textEffectExitEffects, base.timing.exit.effect),
        durationMs: Math.round(number(exit.durationMs, base.timing.exit.durationMs, 0, 10_000)),
      },
    },
    motion: normalizeMediaFxMotion(value.motion),
    style: {
      color: color(style.color, base.style.color),
      stroke: { width: number(stroke.width, 0, 0, 24), color: color(stroke.color, base.style.stroke.color) },
      shadow: {
        x: number(shadow.x, base.style.shadow.x, -60, 60),
        y: number(shadow.y, base.style.shadow.y, -60, 60),
        blur: number(shadow.blur, base.style.shadow.blur, 0, 120),
        color: color(shadow.color, base.style.shadow.color),
      },
      glow: { size: number(glow.size, 0, 0, 120), color: color(glow.color, base.style.glow.color) },
      neon: { size: number(neon.size, 0, 0, 60), color: color(neon.color, base.style.neon.color) },
      chroma: number(style.chroma, 0, 0, 24),
      sweep: {
        strength: number(sweep.strength, 0, 0, 1),
        color: color(sweep.color, base.style.sweep.color),
        durationMs: Math.round(number(sweep.durationMs, base.style.sweep.durationMs, 600, 10_000)),
      },
    },
    backdrop: {
      surface: oneOf(backdrop.surface, textEffectSurfaces, 'none'),
      color: color(backdrop.color, base.backdrop.color),
      opacity: number(backdrop.opacity, base.backdrop.opacity, 0, 1),
      radius: number(backdrop.radius, 0, 0, 200),
      ornament: oneOf(backdrop.ornament, textEffectOrnaments, 'none'),
      accent: color(backdrop.accent, base.backdrop.accent),
      image: normalizeImage(backdrop.image),
      imageOpacity: number(backdrop.imageOpacity, 1, 0, 1),
      dim: number(backdrop.dim, 0, 0, 1),
      vignette: number(backdrop.vignette, 0, 0, 1),
      letterbox: number(backdrop.letterbox, 0, 0, 0.3),
    },
    companion: companionEffect,
    ...(customTemplateId ? { customTemplateId } : {}),
  }
}

/** Resource ids a config keeps alive: document images plus the backdrop image. */
export const textEffectResourceIds = (config: TextEffectConfig) => [
  ...config.images.map((image) => image.resourceId),
  config.backdrop.image?.resourceId || '',
].filter(Boolean)
