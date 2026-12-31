import { api } from '@/stores/_config'
import { theaterEffectConfigFromObject } from '@/views/theater/effects/theater-effect-types'
import { textEffectAssetWaitMs } from '@/features/text-effect/text-effect-config'
import { normalizeWorldPresentationConfig, type WorldPresentationConfig } from './world-presentation-config'
import type { Scene } from './composition'

interface WorldPresentationResponse {
  config: unknown
  revision: string
}

const settingsPath = (worldId: string) => `api/v1/worlds/${encodeURIComponent(worldId)}/presentation`

export type PresentationScope = 'channel' | 'world'
export const readScene = async (worldId: string, channelId: string, signal: AbortSignal, scope: PresentationScope = 'channel') =>
  (await api.get<Scene>(`${settingsPath(worldId)}/live/${encodeURIComponent(channelId)}`, { signal, params: { scope } })).data

export interface Viewer { channelId: string; slug: string }
const viewerPath = (viewer: Viewer) => `api/v1/public/ob/channels/${encodeURIComponent(viewer.channelId)}/presentation`
const viewerHeaders = (viewer: Viewer) => viewer.slug ? { 'X-Observer-Slug': viewer.slug } : {}
export const readViewerScene = async (viewer: Viewer, signal: AbortSignal) =>
  (await api.get<Scene>(viewerPath(viewer), { signal, headers: viewerHeaders(viewer) })).data

export const readViewerAsset = async (viewer: Viewer, kind: 'board' | 'particles', id: string, signal: AbortSignal) =>
  (await api.get<Blob>(`${viewerPath(viewer)}/assets/${kind}/${encodeURIComponent(id)}`, {
    signal, headers: viewerHeaders(viewer), responseType: 'blob',
  })).data

export async function readViewerEffect(viewer: Viewer, execution: string, signal: AbortSignal, urls: Map<string, string>) {
  const path = `${viewerPath(viewer)}/effects/${encodeURIComponent(execution)}`
  const headers = viewerHeaders(viewer)
  const { data } = await api.get<unknown>(path, { signal, headers })
  const effect = normalizeWorldPresentationConfig({ effects: [data] }).effects[0]
  if (!effect) return
  const config = theaterEffectConfigFromObject(effect)
  const images = config.kind === 'text' ? [config.text?.backdrop.image, ...(config.text?.images ?? [])] : [effect.image, config.media]
  const missing = new Map<string, string>()
  for (const image of images) {
    if (image?.url.includes('/theater/resources/') && !urls.has(image.url)) missing.set(image.url, image.resourceId)
  }
  // A slow or expired grant must not hold up every subsequent inline image.
  const timeout = config.kind === 'text' ? textEffectAssetWaitMs(config.durationMs) : undefined
  const loaded = await Promise.all([...missing].map(async ([url, id]) => {
    try {
      const media = await api.get<Blob>(`${path}/media/${encodeURIComponent(id)}`, {
        signal, headers, responseType: 'blob', timeout,
      })
      return { url, blob: media.data }
    } catch {
      return null
    }
  }))
  if (signal.aborted) return
  for (const image of loaded) {
    if (image && !urls.has(image.url)) urls.set(image.url, URL.createObjectURL(image.blob))
  }
  return effect
}

const normalizeResponse = ({ config, revision }: WorldPresentationResponse) => ({
  config: normalizeWorldPresentationConfig(config),
  revision,
})

export const readWorldPresentation = async (worldId: string, signal: AbortSignal) => (
  normalizeResponse((await api.get<WorldPresentationResponse>(settingsPath(worldId), { signal })).data)
)

export const saveWorldPresentation = async (worldId: string, config: WorldPresentationConfig, revision: string, signal: AbortSignal) => (
  normalizeResponse((await api.put<WorldPresentationResponse>(settingsPath(worldId), { config, revision }, { signal })).data)
)
