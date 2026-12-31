import { api, urlBase } from '@/stores/_config'
import {
  ReplayStaleError,
  type ReplayArchiveOverview,
  type ReplayDataSource,
  type ReplayLocateResponse,
  type ReplayPageResponse,
  type ReplayPublicManifest,
  type ReplayTakeSummary,
} from './replay-engine'

const worldReplayBase = (worldId: string) => `api/v1/worlds/${encodeURIComponent(worldId)}/theater-replay`
const publicReplayBase = (slug: string) => `api/v1/public/theater-replay/${encodeURIComponent(slug)}`

// Use fetch(..., { credentials: 'omit' }) for anonymous public replay endpoints so browsers never
// send same-origin session cookies (unlike XHR/Axios withCredentials: false).
async function fetchPublicReplayJson<T>(
  relativePath: string,
  params?: Record<string, string | number>,
): Promise<T> {
  const base = normalizedApiOriginBase()
  const cleanPath = relativePath.replace(/^\/+/, '')
  let url = base ? `${base}/${cleanPath}` : `/${cleanPath}`
  if (params) {
    const qs = new URLSearchParams()
    for (const [k, v] of Object.entries(params)) {
      const str = String(v ?? '').trim()
      if (str) qs.set(k, str)
    }
    const encoded = qs.toString()
    if (encoded) url += `?${encoded}`
  }
  const resp = await fetch(url, {
    method: 'GET',
    credentials: 'omit',
    headers: { Accept: 'application/json' },
  })
  let data: unknown = null
  try {
    data = await resp.json()
  } catch {
    data = null
  }
  if (!resp.ok) {
    const err = new Error(`HTTP ${resp.status}`) as Error & {
      response?: { status: number; data: unknown }
    }
    err.response = { status: resp.status, data }
    wrapReplayError(err)
  }
  return data as T
}

const ATTACHMENT_PATH_PATTERN = /\/api\/v1\/attachment\/(?:id:)?([^/?#]+)/i

function normalizedApiOriginBase(): string {
  const raw = String(urlBase || '').trim()
  if (!raw) return ''
  if (raw.startsWith('//') && typeof window !== 'undefined' && window.location?.protocol) {
    return `${window.location.protocol}${raw}`.replace(/\/+$/, '')
  }
  return raw.replace(/\/+$/, '')
}

export type PublicReplayAssetKind = 'theater_resource' | 'audio_asset' | 'attachment' | 'tts' | 'glass' | 'particle' | 'board'

export async function fetchReplayPresentationMedia(world: string, take: string, slug: string, kind: 'board' | 'particle', id: string, signal: AbortSignal) {
  if (slug) {
    const response = await fetch(buildPublicReplayAssetUrl(slug, kind, id, { proxy: '1' }), { signal, credentials: 'omit' })
    if (!response.ok) throw new Error(`HTTP ${response.status}`)
    return response.blob()
  }
  const path = kind === 'board' ? `${worldReplayBase(world)}/takes/${encodeURIComponent(take)}/assets/board` : 'api/v1/scene-overlay/media'
  return (await api.get<Blob>(`${path}/${encodeURIComponent(id)}`, { signal, responseType: 'blob' })).data
}

export function buildPublicReplayAssetUrl(
  slug: string,
  kind: PublicReplayAssetKind,
  id: string,
  query?: Record<string, string>,
): string {
  const s = slug.trim()
  const assetId = id.trim()
  if (!s || !assetId) return ''
  const base = normalizedApiOriginBase()
  let path = `${base}/api/v1/public/theater-replay/${encodeURIComponent(s)}/assets/${encodeURIComponent(kind)}/${encodeURIComponent(assetId)}`
  if (query) {
    const params = new URLSearchParams()
    for (const [k, v] of Object.entries(query)) {
      if (v && v.trim()) params.set(k, v.trim())
    }
    const qs = params.toString()
    if (qs) path += `?${qs}`
  }
  return path
}

export function createPublicReplayAttachmentResolver(slug: string): (value?: string) => string {
  const normalizedSlug = slug.trim()
  return (value?: string) => {
    const raw = (value || '').trim()
    if (!raw) return ''
    if (!normalizedSlug) return ''
    if (/^(https?:|blob:|data:|\/\/)/i.test(raw)) {
      const match = raw.match(ATTACHMENT_PATH_PATTERN)
      if (match?.[1]) {
        return buildPublicReplayAssetUrl(normalizedSlug, 'attachment', match[1])
      }
      return raw
    }
    if (raw.startsWith('/api/v1/public/theater-replay/')) {
      return `${normalizedApiOriginBase()}${raw}`
    }
    const pathMatch = raw.match(ATTACHMENT_PATH_PATTERN)
    if (pathMatch?.[1]) {
      return buildPublicReplayAssetUrl(normalizedSlug, 'attachment', pathMatch[1])
    }
    if (raw.startsWith('id:')) {
      const attId = raw.slice(3).trim()
      return attId ? buildPublicReplayAssetUrl(normalizedSlug, 'attachment', attId) : ''
    }
    if (raw.startsWith('/') || raw.includes('/')) {
      return `${normalizedApiOriginBase()}/${raw.replace(/^\/+/, '')}`
    }
    return buildPublicReplayAssetUrl(normalizedSlug, 'attachment', raw)
  }
}

function wrapReplayError(err: unknown): never {
  const status = (err as { response?: { status?: number; data?: { code?: string; error?: string } } })?.response?.status
  const code = (err as { response?: { data?: { code?: string; error?: string } } })?.response?.data?.code
    || (err as { response?: { data?: { error?: string } } })?.response?.data?.error
  if (status === 409 || code === 'theater_replay_stale') {
    throw new ReplayStaleError()
  }
  throw err
}

export async function getTheaterReplayOverview(worldId: string): Promise<ReplayArchiveOverview> {
  const { data } = await api.get<ReplayArchiveOverview>(worldReplayBase(worldId))
  return data
}

export async function setTheaterReplayRecording(
  worldId: string,
  channelId: string,
  action: 'start' | 'stop',
): Promise<{ ok: boolean; recording: boolean; take: ReplayTakeSummary | null }> {
  const { data } = await api.post<{ ok: boolean; recording: boolean; take: ReplayTakeSummary | null }>(
    `${worldReplayBase(worldId)}/channels/${encodeURIComponent(channelId)}/record`,
    { action },
  )
  return data
}

export async function updateTheaterReplayShare(
  worldId: string,
  payload: { enabled?: boolean; resetSlug?: boolean; slug?: string },
): Promise<{ shareEnabled: boolean; shareSlug: string }> {
  const { data } = await api.patch<{ shareEnabled: boolean; shareSlug: string }>(
    `${worldReplayBase(worldId)}/share`,
    payload,
  )
  return data
}

export async function deleteTheaterReplayArchive(worldId: string): Promise<void> {
  await api.delete(worldReplayBase(worldId))
}

export async function fetchTheaterReplayPage(
  worldId: string,
  takeId: string,
  cursor?: string,
  limit = 100,
): Promise<ReplayPageResponse> {
  try {
    const params: Record<string, string | number> = { limit }
    if (cursor) params.cursor = cursor
    const { data } = await api.get<ReplayPageResponse>(
      `${worldReplayBase(worldId)}/takes/${encodeURIComponent(takeId)}/beats`,
      { params },
    )
    return data
  } catch (err) {
    wrapReplayError(err)
  }
}

export async function locateTheaterReplayMessage(
  worldId: string,
  takeId: string,
  messageId: string,
): Promise<ReplayLocateResponse> {
  try {
    const { data } = await api.get<ReplayLocateResponse>(
      `${worldReplayBase(worldId)}/takes/${encodeURIComponent(takeId)}/locate`,
      { params: { messageId } },
    )
    return data
  } catch (err) {
    wrapReplayError(err)
  }
}

export function createPrivateReplayDataSource(worldId: string): ReplayDataSource {
  return {
    fetchPage: (takeId, cursor, limit) => fetchTheaterReplayPage(worldId, takeId, cursor, limit),
    locateMessage: (takeId, messageId) => locateTheaterReplayMessage(worldId, takeId, messageId),
  }
}

export async function getPublicTheaterReplayManifest(slug: string): Promise<ReplayPublicManifest> {
  return fetchPublicReplayJson<ReplayPublicManifest>(publicReplayBase(slug))
}

export async function fetchPublicTheaterReplayPage(
  slug: string,
  takeId: string,
  cursor?: string,
  limit = 100,
): Promise<ReplayPageResponse> {
  const params: Record<string, string | number> = { limit }
  if (cursor) params.cursor = cursor
  return fetchPublicReplayJson<ReplayPageResponse>(
    `${publicReplayBase(slug)}/takes/${encodeURIComponent(takeId)}/beats`,
    params,
  )
}

export async function locatePublicTheaterReplayMessage(
  slug: string,
  takeId: string,
  messageId: string,
): Promise<ReplayLocateResponse> {
  return fetchPublicReplayJson<ReplayLocateResponse>(
    `${publicReplayBase(slug)}/takes/${encodeURIComponent(takeId)}/locate`,
    { messageId },
  )
}

export function createPublicReplayDataSource(slug: string): ReplayDataSource {
  return {
    fetchPage: (takeId, cursor, limit) => fetchPublicTheaterReplayPage(slug, takeId, cursor, limit),
    locateMessage: (takeId, messageId) => locatePublicTheaterReplayMessage(slug, takeId, messageId),
  }
}
