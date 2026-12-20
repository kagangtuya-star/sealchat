// S3 素材源：只是“另一个文件夹”。这里只放路径、拖拽协议和纯函数，
// 导入后的资源完全交给现有小剧场资源系统管理，不保留任何外部引用。

export interface TheaterS3LibrarySettings {
  enabled: boolean
  available: boolean
  scope: 'world' | 'shared' | string
  canBrowse: boolean
  canWrite: boolean
  canDelete: boolean
  imageMaxBytes: number
  videoMaxBytes: number
}

export interface TheaterS3LibraryFolder {
  path: string
  name: string
}

export type TheaterS3LibraryEntryKind = 'image' | 'video' | 'other'

export interface TheaterS3LibraryEntry {
  path: string
  name: string
  kind: TheaterS3LibraryEntryKind
  size: number
  lastModified?: string
  etag?: string
}

export interface TheaterS3LibraryListResult {
  prefix: string
  folders: TheaterS3LibraryFolder[]
  items: TheaterS3LibraryEntry[]
  nextCursor?: string
  isTruncated: boolean
}

export interface TheaterS3LibraryItemRef {
  path: string
  folder: boolean
}

export interface TheaterS3LibraryScope {
  worldId: string
  channelId: string
  scopeType?: 'channel' | 'world'
}

/** 导入目标：舞台图片组件、背景/前景、图片素材库、场景叠加素材、替换选中图片组件。 */
export type TheaterS3ImportTarget = 'stage' | 'background' | 'foreground' | 'image-asset' | 'overlay' | 'replace-selected'

export interface TheaterS3ImportRequest {
  entries: TheaterS3LibraryEntry[]
  target: TheaterS3ImportTarget
}

export const THEATER_S3_OBJECT_DRAG_TYPE = 'application/x-sealchat-theater-s3-object'
export const THEATER_S3_DRAG_LIMIT = 24

export const theaterS3LibraryPath = (scope: TheaterS3LibraryScope, suffix = '') => {
  const base = scope.scopeType === 'world'
    ? `api/v1/worlds/${encodeURIComponent(scope.worldId)}/theater/s3-library`
    : `api/v1/worlds/${encodeURIComponent(scope.worldId)}/channels/${encodeURIComponent(scope.channelId)}/theater/s3-library`
  return suffix ? `${base}/${suffix}` : base
}

export const theaterS3ScopeKey = (scope: TheaterS3LibraryScope) => `${scope.scopeType || 'channel'}:${scope.worldId}:${scope.channelId}`

const entryExtension = (name: string) => {
  const index = name.lastIndexOf('.')
  return index >= 0 ? name.slice(index + 1).toLowerCase() : ''
}

/** 舞台组件与背景只接受图片和 WebM（与本地上传一致，MP4 不进入舞台）。 */
export const isTheaterS3StageCompatible = (entry: Pick<TheaterS3LibraryEntry, 'kind' | 'name'>) => (
  entry.kind === 'image' || (entry.kind === 'video' && entryExtension(entry.name) === 'webm')
)

/** 角色外观：图片与 WebM。 */
export const isTheaterS3AppearanceCompatible = isTheaterS3StageCompatible

export const theaterS3ParentPath = (path: string) => {
  const index = path.lastIndexOf('/')
  return index > 0 ? path.slice(0, index) : ''
}

export const theaterS3PathSegments = (path: string) => {
  const parts = path.split('/').filter(Boolean)
  return parts.map((name, index) => ({ name, path: parts.slice(0, index + 1).join('/') }))
}

export const theaterS3DisplayName = (name: string) => name.replace(/\.[^.]+$/, '').trim() || name

export const formatTheaterS3Bytes = (value: number) => {
  if (!Number.isFinite(value) || value < 0) return ''
  if (value < 1024) return `${value} B`
  if (value < 1024 * 1024) return `${(value / 1024).toFixed(value < 10 * 1024 ? 1 : 0)} KB`
  if (value < 1024 * 1024 * 1024) return `${(value / 1024 / 1024).toFixed(1)} MB`
  return `${(value / 1024 / 1024 / 1024).toFixed(2)} GB`
}

export const theaterS3EntryKey = (entry: Pick<TheaterS3LibraryEntry, 'path' | 'etag'>) => `${entry.path}\u0000${entry.etag || ''}`

/** 拖拽只携带相对路径等展示信息；服务端在导入时重新校验路径、权限与内容。 */
export const encodeTheaterS3DragPayload = (scope: TheaterS3LibraryScope, entries: TheaterS3LibraryEntry[]) => JSON.stringify({
  scope: theaterS3ScopeKey(scope),
  entries: entries.slice(0, THEATER_S3_DRAG_LIMIT).map((entry) => ({
    path: entry.path,
    name: entry.name,
    kind: entry.kind,
    size: entry.size,
    etag: entry.etag || '',
  })),
})

export const decodeTheaterS3DragPayload = (raw: string, scope: TheaterS3LibraryScope): TheaterS3LibraryEntry[] => {
  if (!raw) return []
  try {
    const value = JSON.parse(raw) as { scope?: unknown, entries?: unknown }
    if (value?.scope !== theaterS3ScopeKey(scope) || !Array.isArray(value.entries)) return []
    return value.entries.slice(0, THEATER_S3_DRAG_LIMIT).flatMap((item): TheaterS3LibraryEntry[] => {
      if (!item || typeof item !== 'object') return []
      const { path, name, kind, size, etag } = item as Record<string, unknown>
      if (typeof path !== 'string' || !path || path.length > 2048 || typeof name !== 'string') return []
      if (kind !== 'image' && kind !== 'video' && kind !== 'other') return []
      return [{
        path,
        name: name.slice(0, 255),
        kind,
        size: typeof size === 'number' && Number.isFinite(size) ? size : 0,
        etag: typeof etag === 'string' ? etag.slice(0, 128) : '',
      }]
    })
  } catch {
    return []
  }
}

export const theaterS3ErrorMessage = (error: unknown, fallback: string) => {
  const value = error as { response?: { data?: unknown }, message?: string, code?: string, isAxiosError?: boolean }
  if (value?.code === 'ERR_CANCELED') return ''
  if (value?.isAxiosError && !value.response) return `${fallback}：网络连接失败或超时`
  const data = value?.response?.data as string | { error?: { message?: string }, message?: string } | undefined
  if (typeof data === 'string' && data.trim() && !data.trim().startsWith('<')) return data.trim()
  if (data && typeof data === 'object') return data.error?.message || data.message || fallback
  return value?.message || fallback
}
