import { buildGlobalFontFamilyStack, sanitizeFontFamilyName } from './fontUtils'
import { registerFontFromBlob } from './fontLoader'
import {
  buildPlatformFontFileUrl,
  buildPlatformFontManifestUrl,
  buildPlatformFontSubsetUrl,
  getPlatformFontManifest,
  getPlatformFontMeta,
} from './platformFontApi'
import type { PlatformFontAsset } from './platformFontTypes'

const inflightLoads = new Map<string, Promise<string>>()
const loadedFamilies = new Map<string, string>()
const failedLoads = new Set<string>()
const loadedSubsetStyles = new Map<string, HTMLStyleElement>()
const singleFontSources = new Map<string, Blob>()
const editorStyles = new Map<string, HTMLStyleElement>()

const isAbsoluteSubsetAssetUrl = (value: string): boolean => /^(data:|blob:|https?:|\/\/|\/)/iu.test(String(value || '').trim())

const resolveSubsetBaseUrl = (value: string): string => {
  const trimmed = String(value || '').trim()
  if (!trimmed) {
    if (typeof window !== 'undefined') {
      return window.location.href
    }
    return 'http://localhost/'
  }
  if (/^https?:\/\//iu.test(trimmed)) {
    return trimmed
  }
  if (/^\/\//u.test(trimmed)) {
    if (typeof window !== 'undefined') {
      return `${window.location.protocol}${trimmed}`
    }
    return `http:${trimmed}`
  }
  if (/^\//u.test(trimmed)) {
    if (typeof window !== 'undefined') {
      return new URL(trimmed, window.location.origin).toString()
    }
    return `http://localhost${trimmed}`
  }
  return trimmed
}

export const resolvePlatformFontSubsetCssUrl = (fontId: string, cssName: string, cssUrl?: string): string => {
  const normalizedCssName = String(cssName || '').trim()
  const normalizedCssUrl = String(cssUrl || '').trim()
  if (!normalizedCssName) {
    return normalizedCssUrl
  }
  if (!normalizedCssUrl) {
    return buildPlatformFontSubsetUrl(fontId, normalizedCssName)
  }
  if (isAbsoluteSubsetAssetUrl(normalizedCssUrl)) {
    return normalizedCssUrl
  }
  const normalizedRelative = normalizedCssUrl.replace(/^\.?\//u, '')
  return buildPlatformFontSubsetUrl(fontId, normalizedRelative || normalizedCssName)
}

const fetchFontBlob = async (url: string): Promise<Blob> => {
  const resp = await fetch(url, { credentials: 'include' })
  if (!resp.ok) {
    throw new Error(`字体请求失败（HTTP ${resp.status}）`)
  }
  return await resp.blob()
}

const loadSinglePlatformFont = async (fontId: string, family: string): Promise<string> => {
  const blob = await fetchFontBlob(buildPlatformFontFileUrl(fontId))
  await registerFontFromBlob(family, blob)
  singleFontSources.set(fontId, blob)
  return family
}

const attachSubsetStyle = (fontId: string, cssText: string, baseUrl: string): void => {
  if (typeof document === 'undefined') return
  if (loadedSubsetStyles.has(fontId)) return
  const resolvedBaseUrl = resolveSubsetBaseUrl(baseUrl)
  const resolvedCss = cssText.replace(
    /url\((['"]?)([^)'"]+)\1\)/gu,
    (_all, quote: string, rawUrl: string) => {
      const trimmed = String(rawUrl || '').trim()
      if (!trimmed || isAbsoluteSubsetAssetUrl(trimmed)) {
        return `url(${quote || ''}${trimmed}${quote || ''})`
      }
      const normalized = trimmed.replace(/^\.?\//u, '')
      const absolute = new URL(normalized, `${resolvedBaseUrl.replace(/\/+$/u, '')}/`).toString()
      return `url(${quote || ''}${absolute}${quote || ''})`
    },
  )
  const style = document.createElement('style')
  style.dataset.platformFontSubset = fontId
  style.textContent = resolvedCss
  document.head.appendChild(style)
  loadedSubsetStyles.set(fontId, style)
}

const tryLoadSubsetPlatformFont = async (fontId: string, family: string): Promise<boolean> => {
  try {
    const manifest = await getPlatformFontManifest(fontId)
    const cssName = String(manifest?.cssName || manifest?.entry || '').trim()
    if (!cssName) {
      return false
    }
    const cssUrl = resolvePlatformFontSubsetCssUrl(fontId, cssName, manifest?.cssUrl)
    const resp = await fetch(cssUrl, { credentials: 'include' })
    if (!resp.ok) {
      return false
    }
    const cssText = await resp.text()
    attachSubsetStyle(fontId, cssText, buildPlatformFontManifestUrl(fontId).replace(/\/subset-manifest$/u, '/subset/'))
    if (typeof document !== 'undefined' && document.fonts) {
      await document.fonts.load(`1em "${family}"`)
    }
    return true
  } catch {
    return false
  }
}

export const ensurePlatformFontLoaded = async (
  fontId: string,
  preferredFamily?: string,
): Promise<string> => {
  const normalizedId = String(fontId || '').trim()
  if (!normalizedId) {
    throw new Error('缺少平台字体 ID')
  }
  const cached = loadedFamilies.get(normalizedId)
  if (cached) {
    return cached
  }
  const inflight = inflightLoads.get(normalizedId)
  if (inflight) {
    return inflight
  }
  const task = (async () => {
    const meta = await getPlatformFontMeta(normalizedId)
    const family = sanitizeFontFamilyName(preferredFamily || meta.family || meta.displayName)
    if (!family) {
      throw new Error('平台字体缺少可用字体名')
    }
    if (meta.deliveryMode === 'subset') {
      const subsetLoaded = await tryLoadSubsetPlatformFont(normalizedId, family)
      if (!subsetLoaded) {
        await loadSinglePlatformFont(normalizedId, family)
      }
    } else {
      await loadSinglePlatformFont(normalizedId, family)
    }
    loadedFamilies.set(normalizedId, family)
    failedLoads.delete(normalizedId)
    return family
  })()
  inflightLoads.set(normalizedId, task)
  try {
    return await task
  } catch (error) {
    failedLoads.add(normalizedId)
    throw error
  } finally {
    inflightLoads.delete(normalizedId)
  }
}

export const resolvePlatformFontFamily = async (fontId: string, preferredFamily?: string): Promise<string> => {
  const family = await ensurePlatformFontLoaded(fontId, preferredFamily)
  return buildGlobalFontFamilyStack(family)
}

export const ensurePlatformFontAssetLoaded = async (
  asset: Pick<PlatformFontAsset, 'id' | 'family' | 'displayName' | 'deliveryMode'>,
  preferredFamily?: string,
): Promise<string> => {
  const normalizedId = String(asset?.id || '').trim()
  if (!normalizedId) {
    throw new Error('缺少平台字体 ID')
  }
  const cached = loadedFamilies.get(normalizedId)
  if (cached) {
    return cached
  }
  const inflight = inflightLoads.get(normalizedId)
  if (inflight) {
    return inflight
  }
  const task = (async () => {
    const family = sanitizeFontFamilyName(preferredFamily || asset.family || asset.displayName)
    if (!family) {
      throw new Error('平台字体缺少可用字体名')
    }
    if (asset.deliveryMode === 'subset') {
      const subsetLoaded = await tryLoadSubsetPlatformFont(normalizedId, family)
      if (!subsetLoaded) {
        await loadSinglePlatformFont(normalizedId, family)
      }
    } else {
      await loadSinglePlatformFont(normalizedId, family)
    }
    loadedFamilies.set(normalizedId, family)
    failedLoads.delete(normalizedId)
    return family
  })()
  inflightLoads.set(normalizedId, task)
  try {
    return await task
  } catch (error) {
    failedLoads.add(normalizedId)
    throw error
  } finally {
    inflightLoads.delete(normalizedId)
  }
}

// 编辑器按资源 ID 区分同名和已改名的字体。别名只在样式表里使用，不写入消息或剪贴板。
export const ensureEditorPlatformFont = async (font: PlatformFontAsset | string): Promise<string> => {
  const id = typeof font === 'string' ? font : font.id
  if (!/^[A-Za-z0-9_-]{1,100}$/.test(id)) throw new Error('无效的平台字体 ID')
  const alias = `sc-editor-platform-${id}`
  if (editorStyles.has(id)) return alias
  if (typeof font === 'string') await ensurePlatformFontLoaded(id)
  else await ensurePlatformFontAssetLoaded(font)
  if (editorStyles.has(id)) return alias

  const style = document.createElement('style')
  const family = `"${alias}", var(--log-font-family, sans-serif)`
  style.textContent = `
    .tiptap-content span:not(.tiptap-ruby)[data-platform-font-id="${id}"] { font-family: ${family} !important; }
    .tiptap-content .tiptap-ruby[data-platform-font-id="${id}"] { --ruby-font-family: ${family} !important; }
    .tiptap-content .tiptap-ruby[data-ruby-base-font-asset-id="${id}"] { --ruby-base-font-family: ${family} !important; }
    .tiptap-content .tiptap-ruby[data-ruby-rt-font-asset-id="${id}"] { --ruby-rt-font-family: ${family} !important; }`
  const blob = singleFontSources.get(id)
  if (blob) {
    const url = URL.createObjectURL(blob)
    style.dataset.fontUrl = url
    style.textContent += `@font-face { font-family: "${alias}"; src: url("${url}"); font-display: swap; }`
    singleFontSources.delete(id)
  } else {
    // 仅复制已解析的字体声明，保留原分片 URL、字重和 unicode-range。
    const rules = loadedSubsetStyles.get(id)?.sheet?.cssRules
    const faces = Array.from(rules || []).filter(rule => rule instanceof CSSFontFaceRule)
    if (!faces.length) throw new Error('缺少平台字体分片样式')
    style.textContent += faces.map(rule => `@font-face { ${rule.style.cssText} font-family: "${alias}"; }`).join('\n')
  }
  document.head.appendChild(style)
  editorStyles.set(id, style)
  return alias
}

export const preloadPlatformFontsFromDom = async (root?: ParentNode | null): Promise<void> => {
  if (typeof document === 'undefined') return
  const host = root || document
  const nodes = host.querySelectorAll<HTMLElement>(
    '[data-platform-font-id], [data-ruby-base-font-asset-id], [data-ruby-rt-font-asset-id]',
  )
  const tasks: Promise<unknown>[] = []
  nodes.forEach((node) => {
    const entries = [
      {
        fontId: node.dataset.platformFontId?.trim(),
        family: sanitizeFontFamilyName(node.dataset.platformFontFamily || ''),
        apply: (loadedFamily: string) => {
          node.style.fontFamily = buildGlobalFontFamilyStack(loadedFamily)
        },
      },
      {
        fontId: node.dataset.rubyBaseFontAssetId?.trim(),
        family: sanitizeFontFamilyName(node.dataset.rubyBasePlatformFontFamily || ''),
        apply: (loadedFamily: string) => {
          node.style.setProperty('--ruby-base-font-family', `"${loadedFamily}"`)
        },
      },
      {
        fontId: node.dataset.rubyRtFontAssetId?.trim(),
        family: sanitizeFontFamilyName(node.dataset.rubyRtPlatformFontFamily || ''),
        apply: (loadedFamily: string) => {
          node.style.setProperty('--ruby-rt-font-family', `"${loadedFamily}"`)
        },
      },
    ]
    entries.forEach(({ fontId, family, apply }) => {
      if (!fontId || failedLoads.has(fontId)) return
      tasks.push(
        ensurePlatformFontLoaded(fontId, family).then((loadedFamily) => {
          apply(loadedFamily)
        }).catch((error) => {
          console.warn('平台字体预加载失败', fontId, error)
        }),
      )
    })
  })
  if (tasks.length > 0) {
    await Promise.allSettled(tasks)
  }
}

export const clearPlatformFontRegistry = () => {
  inflightLoads.clear()
  loadedFamilies.clear()
  failedLoads.clear()
  if (typeof document !== 'undefined') {
    document.querySelectorAll<HTMLStyleElement>('style[data-platform-font-subset]').forEach((node) => node.remove())
  }
  loadedSubsetStyles.clear()
  singleFontSources.clear()
  for (const style of editorStyles.values()) {
    if (style.dataset.fontUrl) URL.revokeObjectURL(style.dataset.fontUrl)
    style.remove()
  }
  editorStyles.clear()
}
