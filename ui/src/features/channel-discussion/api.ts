import { api } from '@/stores/_config'

// 讨论区 REST 契约的唯一归一化边界。服务端见 api/channel_discussion.go 与 service/channel_discussion.go。

export type DiscussionSourceStatus = 'available' | 'unavailable' | 'deleted' | 'revoked'
export type DiscussionAudienceMode = 'channel' | 'whisper'
export type DiscussionConfigSource = 'parent' | 'override'

export interface DiscussionSourceRef {
  messageId: string
  status: DiscussionSourceStatus
  senderId: string
  senderName: string
  color: string
  avatarId: string
  // 仅 available 时存在；其余状态不携带正文，避免快照泄露。
  preview: string
  icMode: string
  isWhisper: boolean
  isEdited: boolean
  createdAt: number
}

export interface DiscussionDiceConfig {
  defaultDiceExpr: string
  builtInDiceEnabled: boolean
  botFeatureEnabled: boolean
  primaryBotId: string
  eventBotIds: string[]
}

export interface DiscussionConfigView {
  effective: DiscussionDiceConfig
  parent: DiscussionDiceConfig
  sources: Record<'defaultDiceExpr' | 'diceMode', DiscussionConfigSource>
  // 自定义骰子模式时，事件机器人列表是否为显式值（含显式清空）；false 表示沿用父频道列表。
  eventBotIdsOverridden: boolean
  boundBotIds: string[]
}

export interface DiscussionPermissions {
  canSend: boolean
  canManage: boolean
  canModerate: boolean
  canConfigure: boolean
  // 当前归档可由该用户恢复；活跃时为 false。
  canUnarchive: boolean
  canDelete: boolean
}

export type DiscussionArchiveReason = '' | 'auto' | 'creator' | 'admin'

export interface DiscussionView {
  id: string
  worldId: string
  parentChannelId: string
  parentChannelName: string
  sourceMessageId: string
  creatorId: string
  // 仅详情返回。
  creatorName: string
  title: string
  titleCustom: boolean
  audienceMode: DiscussionAudienceMode
  isArchived: boolean
  archiveReason: DiscussionArchiveReason
  archivedAt: number
  // 0 表示永不自动归档。
  autoArchiveMinutes: number
  isLocked: boolean
  replyCount: number
  lastMessageAt: number
  lastSpeakerName: string
  following: boolean
  unreadCount: number
  createdAt: number
  source: DiscussionSourceRef | null
  config: DiscussionConfigView | null
  permissions: DiscussionPermissions | null
}

// channel-discussion-updated 携带的公开摘要；不含逐用户字段（关注、未读、权限）。
export interface DiscussionSummaryPatch {
  title?: string
  titleCustom?: boolean
  replyCount?: number
  lastMessageAt?: number
  lastSpeakerName?: string
  isArchived?: boolean
  archiveReason?: DiscussionArchiveReason
  isLocked?: boolean
  audienceMode?: DiscussionAudienceMode
}

export interface DiscussionUpdatedEvent {
  type: 'channel-discussion-updated'
  discussionId: string
  parentChannelId?: string
  sourceMessageId?: string
  worldId?: string
  // access_lost 只携带讨论区 ID，不透露来源或摘要。
  reason: 'created' | 'state' | 'config' | 'message' | 'source' | 'deleted' | 'access_lost' | string
  timestamp: number
  summary?: DiscussionSummaryPatch
}

export interface DiscussionNoticeEvent {
  type: 'channel-discussion-notice'
  discussionId: string
  parentChannelId: string
  sourceMessageId: string
  worldId: string
  title: string
  channelName: string
  messageId: string
  senderUserId: string
  speakerName: string
  preview: string
  mentioned: boolean
  createdAt: number
}

export type DiscussionErrorCode = 'not_found' | 'forbidden' | 'manage_denied' | 'delete_denied' | 'conflict' | 'invalid_source' | 'closed' | 'invalid_input' | 'internal_error' | 'network'

export class DiscussionRequestError extends Error {
  constructor(message: string, readonly code: DiscussionErrorCode, readonly status: number, readonly deletedId = '') {
    super(message)
  }
}

const toError = (error: unknown, fallback: string): DiscussionRequestError => {
  const resp = (error as any)?.response
  if (!resp) {
    return new DiscussionRequestError(fallback, 'network', 0)
  }
  const data = resp.data
  const message = String(data?.error || data?.message || '').trim() || fallback
  const code = String(data?.code || '').trim() as DiscussionErrorCode
  const deletedId = resp.status === 404 && code === 'not_found' ? str(data?.deletedId) : ''
  return new DiscussionRequestError(message, code || 'internal_error', Number(resp.status) || 0, deletedId)
}

const str = (value: unknown) => (typeof value === 'string' ? value : '')
const num = (value: unknown) => (typeof value === 'number' && Number.isFinite(value) ? value : 0)
const strList = (value: unknown) => (Array.isArray(value) ? value.filter((v): v is string => typeof v === 'string') : [])

const normalizeDice = (raw: any): DiscussionDiceConfig => ({
  defaultDiceExpr: str(raw?.defaultDiceExpr),
  builtInDiceEnabled: raw?.builtInDiceEnabled === true,
  botFeatureEnabled: raw?.botFeatureEnabled === true,
  primaryBotId: str(raw?.primaryBotId),
  eventBotIds: strList(raw?.eventBotIds),
})

const normalizeSourceStatus = (raw: unknown): DiscussionSourceStatus => (
  raw === 'available' || raw === 'deleted' || raw === 'revoked' ? raw : 'unavailable'
)

const normalizeArchiveReason = (raw: unknown): DiscussionArchiveReason => (
  raw === 'auto' || raw === 'creator' || raw === 'admin' ? raw : ''
)

export const normalizeDiscussion = (raw: any): DiscussionView => ({
  id: str(raw?.id),
  worldId: str(raw?.worldId),
  parentChannelId: str(raw?.parentChannelId),
  parentChannelName: str(raw?.parentChannelName),
  sourceMessageId: str(raw?.sourceMessageId),
  creatorId: str(raw?.creatorId),
  creatorName: str(raw?.creatorName),
  title: str(raw?.title),
  titleCustom: raw?.titleCustom === true,
  audienceMode: raw?.audienceMode === 'whisper' ? 'whisper' : 'channel',
  isArchived: raw?.isArchived === true,
  archiveReason: normalizeArchiveReason(raw?.archiveReason),
  archivedAt: num(raw?.archivedAt),
  autoArchiveMinutes: num(raw?.autoArchiveMinutes),
  isLocked: raw?.isLocked === true,
  replyCount: num(raw?.replyCount),
  lastMessageAt: num(raw?.lastMessageAt),
  lastSpeakerName: str(raw?.lastSpeakerName),
  following: raw?.following === true,
  unreadCount: num(raw?.unreadCount),
  createdAt: num(raw?.createdAt),
  source: raw?.source
    ? {
        messageId: str(raw.source.messageId),
        status: normalizeSourceStatus(raw.source.status),
        senderId: str(raw.source.senderId),
        senderName: str(raw.source.senderName),
        color: str(raw.source.color),
        avatarId: str(raw.source.avatarId),
        preview: str(raw.source.preview),
        icMode: str(raw.source.icMode),
        isWhisper: raw.source.isWhisper === true,
        isEdited: raw.source.isEdited === true,
        createdAt: num(raw.source.createdAt),
      }
    : null,
  config: raw?.config
    ? {
        effective: normalizeDice(raw.config.effective),
        parent: normalizeDice(raw.config.parent),
        sources: {
          defaultDiceExpr: raw.config.sources?.defaultDiceExpr === 'override' ? 'override' : 'parent',
          diceMode: raw.config.sources?.diceMode === 'override' ? 'override' : 'parent',
        },
        eventBotIdsOverridden: Array.isArray(raw.config.overrides?.diceMode?.eventBotIds),
        boundBotIds: strList(raw.config.boundBotIds),
      }
    : null,
  permissions: raw?.permissions
    ? {
        canSend: raw.permissions.canSend === true,
        canManage: raw.permissions.canManage === true,
        canModerate: raw.permissions.canModerate === true,
        canConfigure: raw.permissions.canConfigure === true,
        canUnarchive: raw.permissions.canUnarchive === true,
        canDelete: raw.permissions.canDelete === true,
      }
    : null,
})

const request = async <T>(fn: () => Promise<T>, fallback: string): Promise<T> => {
  try {
    return await fn()
  } catch (error) {
    throw toError(error, fallback)
  }
}

export const createDiscussion = (sourceMessageId: string, title = '') => request(async () => {
  const resp = await api.post('api/v1/channel-discussions', { sourceMessageId, title })
  return { item: normalizeDiscussion(resp.data?.item), created: resp.data?.created === true }
}, '创建讨论区失败')

export const fetchDiscussion = (id: string) => request(async () => {
  const resp = await api.get(`api/v1/channel-discussions/${encodeURIComponent(id)}`)
  return normalizeDiscussion(resp.data?.item)
}, '加载讨论区失败')

export const markDiscussionRead = (id: string) => api.put(`api/v1/channel-discussions/${encodeURIComponent(id)}/read`)

const listFrom = (data: any) => (Array.isArray(data?.items) ? data.items.map(normalizeDiscussion) : []) as DiscussionView[]

export const fetchDiscussionSummaries = (channelId: string, messageIds: string[]) => request(async () => {
  const resp = await api.get('api/v1/channel-discussions', { params: { channelId, messageIds: messageIds.join(',') } })
  return listFrom(resp.data)
}, '加载讨论区摘要失败')

// truncated 表示服务端还有更多讨论区未返回，标题搜索只覆盖已返回的部分。
export interface DiscussionListPage {
  items: DiscussionView[]
  truncated: boolean
}
const pageFrom = (data: any): DiscussionListPage => ({ items: listFrom(data), truncated: data?.truncated === true })

export const fetchChannelDiscussions = (channelId: string, archived: boolean) => request(async () => {
  const resp = await api.get('api/v1/channel-discussions', { params: { channelId, archived: archived ? '1' : '0' } })
  return pageFrom(resp.data)
}, '加载讨论区列表失败')

export const fetchFollowedDiscussions = (worldId: string) => request(async () => {
  const resp = await api.get('api/v1/channel-discussions', { params: { followed: '1', worldId } })
  return pageFrom(resp.data)
}, '加载关注的讨论区失败')

export interface DiscussionStatePatch {
  title?: string
  archived?: boolean
  locked?: boolean
  autoArchiveMinutes?: number
}

export const updateDiscussion = (id: string, patch: DiscussionStatePatch) => request(async () => {
  const resp = await api.patch(`api/v1/channel-discussions/${encodeURIComponent(id)}`, patch)
  return normalizeDiscussion(resp.data?.item)
}, '更新讨论区失败')

export const deleteDiscussion = (id: string) => request(async () => {
  await api.delete(`api/v1/channel-discussions/${encodeURIComponent(id)}`)
}, '删除讨论区失败')

export const setDiscussionFollow = (id: string, following: boolean) => request(async () => {
  const resp = await api.put(`api/v1/channel-discussions/${encodeURIComponent(id)}/follow`, { following })
  return resp.data?.item ? normalizeDiscussion(resp.data.item) : null
}, '更新关注失败')

// follow=true 表示恢复跟随父频道；否则为显式自定义值。eventBotIds 为 undefined 时沿用父频道列表，[] 为显式清空。
export interface DiscussionConfigPatch {
  defaultDiceExpr?: { follow: true } | { follow: false, value: string }
  diceMode?: { follow: true } | {
    follow: false
    builtInDiceEnabled: boolean
    botFeatureEnabled: boolean
    primaryBotId: string
    eventBotIds?: string[]
  }
}

export const updateDiscussionConfig = (id: string, patch: DiscussionConfigPatch) => request(async () => {
  const resp = await api.put(`api/v1/channel-discussions/${encodeURIComponent(id)}/config`, patch)
  return normalizeDiscussion(resp.data?.item)
}, '更新讨论区配置失败')
