import { ref, computed } from 'vue'
import type { TTSQuickOverride } from '@/features/tts/types'
import { defineStore } from 'pinia'
import { WebSocketSubject, webSocket } from 'rxjs/webSocket';
import type { User, Opcode, GatewayPayloadStructure, Channel, Event, GuildMember } from '@satorijs/protocol'
import type { APIChannelCreateResp, APIChannelListResp, APIMessage, AvatarDecoration, BotWhisperForwardConfig, ChannelAddWorldMembersResponse, ChannelIcOocRoleConfig, ChannelIdentity, ChannelIdentityFolder, ChannelIdentityManageCandidate, ChannelIdentityManageCandidatesResponse, ChannelIdentityVariant, ChannelMemberCandidatesResponse, ChannelRoleModel, ExportTaskListResponse, FriendInfo, FriendRequestModel, MessageReaction, MessageReactionEvent, PaginationListResponse, SatoriMessage, SChannel, UserInfo, UserRoleModel } from '@/types';
import type { TheaterPresentation, TheaterPresentationPatch, WorldTheaterPresentationTemplate } from '@/types/theaterPresentation';
import type { AudioPlaybackStatePayload } from '@/types/audio';
import type { WorldMessageStatsByChannel, WorldMessageStatsOverview, WorldMessageStatsQuery, WorldMessageStatsTimeline } from '@/types/worldMessageStats';
import { nanoid } from 'nanoid'
import { groupBy } from 'lodash-es';
import { Emitter } from '@/utils/event';
import { useUserStore } from './user';
import { api, urlBase } from './_config';
import { useAudioStudioStore } from '@/stores/audioStudio';
import { useMessage } from 'naive-ui';
import { memoizeWithTimeout } from '@/utils/tools';
import type { MenuOptions } from '@imengyu/vue3-context-menu';
import type { PermTreeNode } from '@/types-perm';
import type { DisplaySettings } from './display';
import { useDisplayStore } from './display';
import { normalizeAttachmentId } from '@/composables/useAttachmentResolver';
import { getCategoriesKey as getBgCategoriesKey, getStorageKey as getBgStorageKey } from '@/utils/backgroundPreset';
import { resolveNextMentionStateForMessageNotice, resolveNextUnreadCountForMessageNotice } from './chatUnreadNotice';
import { mergeCharacterApiRuntimeStateIntoChannels } from './chatChannelRuntimeState';
import { findChannelByIdFromTree, findFirstEnterableChannel, isDeletedChannelForAccess } from './chatChannelSelection';
import { addWhisperTargetUnique } from './whisperTargetSelection';
import { parseLastChannelByWorldMap, resolvePreferredChannelForWorld, updateLastChannelByWorldMap } from './chatWorldChannelSession';
import { normalizeStoredChannelIcOocMode, resolveChannelRestorePreference, resolveChannelSessionRestoreStrategy as resolveChannelSessionRestoreState, type StoredChannelIcOocMode } from '@/utils/channelSessionRestore';
import { isMobileBrowserRuntime, resolveWindowFocusState, shouldSuppressExternalNotification } from '@/utils/windowFocusState';
import { canCreateChannelSession } from '@/utils/channelCreateGuard';
import { buildAutoCorrectPunctuationExportPayload } from '@/utils/exportPunctuationOption';
import { fetchDiscussion } from '@/features/channel-discussion/api';

const inFlightChannelIdentityLoads = new Map<string, Promise<ChannelIdentity[]>>();
const inFlightChannelIdentityVariantLoads = new Map<string, Promise<Record<string, ChannelIdentityVariant[]>>>();
const inFlightChannelMemberRoleLoads = new Map<string, Promise<Record<string, string[]>>>();
const inFlightRolePermLoads = new Map<string, Promise<void>>();
const pendingChannelIdentityGatewayRefreshTimers = new Map<string, ReturnType<typeof setTimeout>>();

const botApiPrefixes = ['character.', 'bot.'];
let botApiPending = 0;
let normalApiInFlight = 0;
let botApiChain: Promise<void> = Promise.resolve();
const botIdleWaiters: Array<() => void> = [];
const normalDrainWaiters: Array<() => void> = [];

const isBotRelatedApi = (api: string) => botApiPrefixes.some((prefix) => api.startsWith(prefix));
// backend.call may wait for app I/O; it must not hold up the normal queue.
const shouldBypassApiScheduling = (api: string) => api === 'bot.interact' || api === 'channel.extension.backend.call';
const waitForBotIdle = () => new Promise<void>((resolve) => {
  if (botApiPending === 0) {
    resolve();
    return;
  }
  botIdleWaiters.push(resolve);
});
const waitForNormalDrain = () => new Promise<void>((resolve) => {
  if (normalApiInFlight === 0) {
    resolve();
    return;
  }
  normalDrainWaiters.push(resolve);
});
const notifyBotIdle = () => {
  if (botApiPending !== 0) {
    return;
  }
  const waiters = botIdleWaiters.splice(0);
  waiters.forEach((resolve) => resolve());
};
const notifyNormalDrain = () => {
  if (normalApiInFlight !== 0) {
    return;
  }
  const waiters = normalDrainWaiters.splice(0);
  waiters.forEach((resolve) => resolve());
};
type ChannelUnreadStatePayload = {
  counts: Record<string, number>;
  mentions: Record<string, boolean>;
};

type ChannelIdentityAvatarReissueResult = {
  channelId: string;
  processedUserCount: number;
  processedIdentityCount: number;
  processedVariantCount: number;
  refreshedIdentityCount: number;
  refreshedVariantCount: number;
  createdAttachmentCount: number;
  failedCount: number;
  failed: Array<{
    scope: string;
    referenceId: string;
    targetUserId: string;
    sourceToken?: string;
    reason: string;
  }>;
};

const normalizeChannelUnreadStatePayload = (data: unknown): ChannelUnreadStatePayload => {
  if (!data || typeof data !== 'object' || Array.isArray(data)) {
    return { counts: {}, mentions: {} };
  }
  const raw = data as Record<string, unknown>;
  const countsSource = raw.counts && typeof raw.counts === 'object' && !Array.isArray(raw.counts)
    ? raw.counts as Record<string, unknown>
    : raw as Record<string, unknown>;
  const mentionsSource = raw.mentions && typeof raw.mentions === 'object' && !Array.isArray(raw.mentions)
    ? raw.mentions as Record<string, unknown>
    : {};

  const counts: Record<string, number> = {};
  Object.entries(countsSource).forEach(([channelId, value]) => {
    const count = Number(value);
    if (channelId && Number.isFinite(count) && count > 0) {
      counts[channelId] = Math.trunc(count);
    }
  });

  const mentions: Record<string, boolean> = {};
  Object.entries(mentionsSource).forEach(([channelId, value]) => {
    if (channelId && value === true) {
      mentions[channelId] = true;
    }
  });

  return { counts, mentions };
};

const enqueueBotApi = async <T>(fn: () => Promise<T>): Promise<T> => {
  botApiPending += 1;
  const run = botApiChain.then(async () => {
    await waitForNormalDrain();
    return fn();
  });
  botApiChain = run.then(() => undefined, () => undefined);
  try {
    return await run;
  } finally {
    botApiPending -= 1;
    notifyBotIdle();
  }
};

const enqueueNormalApi = async <T>(fn: () => Promise<T>): Promise<T> => {
  await waitForBotIdle();
  normalApiInFlight += 1;
  try {
    return await fn();
  } finally {
    normalApiInFlight -= 1;
    notifyNormalDrain();
  }
};

interface ChatState {
  subject: WebSocketSubject<any> | null;
  // user: User,
  channelTree: SChannel[],
  channelTreeByWorld: Record<string, SChannel[]>,
  channelTreeReady: Record<string, boolean>,
  channelTreePrivate: SChannel[],
  channelTreePrivateReady: boolean,
  favoriteChannelCandidatesByWorld: Record<string, SChannel[]>,
  favoriteChannelCandidatesReady: Record<string, boolean>,
  curChannel: SChannel | null,
  currentWorldId: string,
  lastConsumedWorldInvite: { slug: string; worldId: string } | null,
  observerMode: boolean,
  observerWorldId: string,
  observerChannelId: string,
  observerSlug: string,
  joinedWorldIds: string[],
  worldListCache: { items: any[]; total: number; page: number; pageSize: number } | null,
  archivedWorldCache: { items: any[]; total: number; page: number; pageSize: number } | null,
  worldLobbyMode: 'mine' | 'explore' | 'archive',
  myWorldCache: { owned: any[]; joined: any[] },
  exploreWorldCache: { items: any[]; total: number; page: number; pageSize: number } | null,
  worldMap: Record<string, any>,
  worldDetailMap: Record<string, any>,
  worldSectionCache: Record<string, any>,
  curMember: GuildMember | null,
  channelCollapseState: Record<string, boolean>,
  connectState: 'connecting' | 'connected' | 'disconnected' | 'reconnecting',
  iReconnectAfterTime: number,
  curReplyTo: SatoriMessage | null; // Message 会报错
  curChannelUsers: User[],
  sidebarTab: 'channels' | 'privateChats',
  atOptionsOn: boolean,

  // 频道未读: id - 数量
  unreadCountMap: { [key: string]: number },
  // 频道未处理 @ 提醒: id - 是否存在
  channelMentionMap: { [key: string]: boolean },

  whisperTargets: User[],

  messageInsertTarget: {
    enabled: boolean,
    channelId: string,
    messageId: string,
    summary: string,
    /** 插到目标上方或下方；菜单指定位置固定为 before。 */
    position: 'before' | 'after',
    /** menu：持续生效直到取消；drag：只绑定当前草稿，发送或清空草稿后解除。 */
    source: 'menu' | 'drag',
  },

  messageMenu: {
    show: boolean
    optionsComponent: MenuOptions
    item: SatoriMessage | null
    hasImage: boolean
  },

  avatarMenu: {
    show: boolean,
    optionsComponent: MenuOptions,
    item: SatoriMessage | null
  },

  editing: {
    messageId: string;
    channelId: string;
    originalContent: string;
    draft: string;
    mode?: 'plain' | 'rich';
    isWhisper?: boolean;
    whisperTargetId?: string | null;
    whisperTargets?: User[];
    icMode?: 'ic' | 'ooc';
    identityId?: string | null;
    identityVariantId?: string | null;
    initialIdentityId?: string | null;
    initialIdentityVariantId?: string | null;
    identitySnapshot?: EditingIdentitySnapshot | null;
    activeIdentityBackup?: string | null;
  } | null
  revokedDrafts: Record<string, RevokedDraftEntry>
  guildMemberListMemoized: ((guildId: string, next?: string) => Promise<any>) | null

  canReorderAllMessages: boolean;
  channelIdentities: Record<string, ChannelIdentity[]>;
  channelIdentityVariants: Record<string, Record<string, ChannelIdentityVariant[]>>;
  activeChannelIdentity: Record<string, string>;
  activeChannelIdentityVariant: Record<string, Record<string, string>>;
  channelIdentityFolders: Record<string, ChannelIdentityFolder[]>;
  channelIdentityFavorites: Record<string, string[]>;
  channelIdentityMembership: Record<string, Record<string, string[]>>;
  channelIdentityLoadedAt: Record<string, number>;
  channelIdentityVariantLoadedAt: Record<string, number>;
  channelIdentityRecentSpokenAt: Record<string, Record<string, number>>;

  // 新增状态
  icMode: 'ic' | 'ooc';
  presenceMap: Record<string, { lastPing: number; latencyMs: number; isFocused: boolean }>;
  isAppFocused: boolean;
  lastGatewayAckAt: number;
  lastPingSentAt: number | null;
  lastLatencyMs: number;
  serverTimeOffsetMs: number;
  filterState: {
    icFilter: 'all' | 'ic' | 'ooc';
    showArchived: boolean;
    roleIds: string[];
    whisperOnly: boolean;
    fromTime: number | null;
    toTime: number | null;
  };
  channelSessionRestoreFilterOverride: 'all' | 'ic' | 'ooc';
  channelRoleCache: Record<string, string[]>;
  channelMemberRoleMap: Record<string, Record<string, string[]>>;
  channelAdminMap: Record<string, Record<string, boolean>>;
  channelMemberPermMap: Record<string, Record<string, string[]>>;
  botListCache: PaginationListResponse<UserInfo> | null;
  botListCacheUpdatedAt: number;
  favoriteWorldIds: string[];
  archivedWorldIds: string[];
  joinedWorldRequest: number;
  channelIcOocRoleConfig: Record<string, ChannelIcOocRoleConfig>;
  // 临时显示的归档频道（查看归档频道时使用，切换后清除）
  temporaryArchivedChannel: SChannel | null;
  // 多选模式状态
  multiSelect: {
    active: boolean;
    selectedIds: Set<string>;
    rangeAnchorId: string | null;
    rangeModeEnabled: boolean; // 范围选择模式：首条是起点，第二条是终点
    relocate: {
      active: boolean;
      sourceMessageIds: string[];
      targetMessageId: string | null;
    };
  } | null;
  // 当前频道的第一条未读消息信息
  firstUnreadInfo: {
    channelId: string;
    messageId: string;
    messageTime: number;
  } | null;
  pendingMessageJump: PendingMessageJump | null;
  messageReactions: Record<string, MessageReaction[]>;
  messageReactionLoaded: Record<string, boolean>;
  messageReactionLoading: Record<string, boolean>;
}

export interface PendingMessageJump {
  requestKey: string;
  worldId: string;
  channelId: string;
  messageId: string;
  requestedAt: number;
  source: 'route';
}

interface RevokedDraftEntry {
  messageId: string;
  channelId: string;
  content: string;
  mode: 'plain' | 'rich';
  isWhisper: boolean;
  whisperTargetId: string | null;
  icMode: 'ic' | 'ooc';
  identityId: string | null;
  identityVariantId: string | null;
  cachedAt: number;
}

interface EditingIdentitySnapshot {
  identityId?: string | null;
  displayName?: string;
  color?: string;
  avatarAttachmentId?: string;
  avatarTextStyle?: ChannelIdentity['avatarTextStyle'];
  avatarDecorations?: AvatarDecoration[] | null;
  chatSkin?: Record<string, any> | null;
  isTemporary?: boolean;
}

interface ChannelCopyOptions {
  copyRoles: boolean;
  copyMembers: boolean;
  copyIdentities: boolean;
  copyStickyNotes: boolean;
  copyGallery: boolean;
  copyIForms: boolean;
  copyDiceMacros: boolean;
  copyAudioScenes: boolean;
  copyAudioState: boolean;
  copyWebhooks: boolean;
}

interface ChannelCopyPayload {
  name?: string;
  worldId?: string;
  parentId?: string;
  options: ChannelCopyOptions;
}

interface ChannelCopyResponse {
  channelId: string;
  identityMap?: Record<string, string>;
  summary?: {
    copied?: string[];
    skipped?: string[];
  };
}

interface PendingApiRequest {
  resolve: (value: any) => void;
  reject: (reason?: any) => void;
}

const REVOKED_DRAFT_CACHE_TTL_MS = 2 * 60 * 60 * 1000;
const REVOKED_DRAFT_CACHE_MAX = 240;
const REVOKED_DRAFT_SESSION_KEY = 'sealchat_revoked_drafts_v1';
const CHANNEL_IDENTITY_RECENT_SPOKEN_STORAGE_KEY = 'sealchat_identity_recent_spoken_v1';
const normalizeIdentityScopeUserId = (userId?: string | null) => String(userId || '').trim();
const buildChannelIdentityScopeKey = (channelId: string, targetUserId?: string | null, currentUserId?: string | null) => {
  const normalizedChannelId = String(channelId || '').trim();
  if (!normalizedChannelId) {
    return '';
  }
  const normalizedTargetUserId = normalizeIdentityScopeUserId(targetUserId);
  const normalizedCurrentUserId = normalizeIdentityScopeUserId(currentUserId);
  if (!normalizedTargetUserId || (normalizedCurrentUserId && normalizedTargetUserId === normalizedCurrentUserId)) {
    return normalizedChannelId;
  }
  return `${normalizedChannelId}::${normalizedTargetUserId}`;
};
const getChannelIdentityStorageKey = (scopeKey: string) => `channelIdentity:${scopeKey}`;
const getChannelIdentityVariantStorageKey = (scopeKey: string, identityId: string) => `channelIdentityVariant:${scopeKey}:${identityId}`;
const getChannelIcOocModeStorageKey = (scopeKey: string) => `channelIcOocMode:${scopeKey}`;
const EMPTY_CHANNEL_IC_OOC_ROLE_CONFIG: ChannelIcOocRoleConfig = Object.freeze({ icRoleId: null, oocRoleId: null });

const readChannelIdentityFromStorage = (scopeKey: string): string => {
  if (typeof window === 'undefined' || !scopeKey) {
    return '';
  }
  try {
    return localStorage.getItem(getChannelIdentityStorageKey(scopeKey)) || '';
  } catch {
    return '';
  }
};

const writeChannelIdentityToStorage = (scopeKey: string, identityId: string) => {
  if (typeof window === 'undefined' || !scopeKey) {
    return;
  }
  try {
    const key = getChannelIdentityStorageKey(scopeKey);
    if (!identityId) {
      localStorage.removeItem(key);
      return;
    }
    localStorage.setItem(key, identityId);
  } catch {
    // ignore storage failures
  }
};

const readChannelIdentityVariantFromStorage = (scopeKey: string, identityId: string): string => {
  if (typeof window === 'undefined') {
    return '';
  }
  try {
    return localStorage.getItem(getChannelIdentityVariantStorageKey(scopeKey, identityId)) || '';
  } catch {
    return '';
  }
};

const writeChannelIdentityVariantToStorage = (scopeKey: string, identityId: string, variantId: string) => {
  if (typeof window === 'undefined') {
    return;
  }
  try {
    const key = getChannelIdentityVariantStorageKey(scopeKey, identityId);
    if (!variantId) {
      localStorage.removeItem(key);
      return;
    }
    localStorage.setItem(key, variantId);
  } catch {
    // ignore storage failures
  }
};

const readChannelIcOocModeFromStorage = (scopeKey: string): StoredChannelIcOocMode => {
  if (typeof window === 'undefined' || !scopeKey) {
    return 'ic';
  }
  try {
    return normalizeStoredChannelIcOocMode(localStorage.getItem(getChannelIcOocModeStorageKey(scopeKey)));
  } catch {
    return 'ic';
  }
};

const writeChannelIcOocModeToStorage = (scopeKey: string, mode: 'ic' | 'ooc') => {
  if (typeof window === 'undefined' || !scopeKey) {
    return;
  }
  try {
    localStorage.setItem(getChannelIcOocModeStorageKey(scopeKey), normalizeStoredChannelIcOocMode(mode));
  } catch {
    // ignore storage failures
  }
};

const normalizeChannelIcOocRoleConfigValue = (value: unknown): string | null => {
  if (typeof value !== 'string') {
    return null;
  }
  const trimmed = value.trim();
  return trimmed ? trimmed : null;
};

const normalizeChannelIcOocRoleConfig = (config?: Partial<ChannelIcOocRoleConfig> | null): ChannelIcOocRoleConfig => ({
  icRoleId: normalizeChannelIcOocRoleConfigValue(config?.icRoleId),
  oocRoleId: normalizeChannelIcOocRoleConfigValue(config?.oocRoleId),
});

const writeChannelIcOocRoleConfigToStorage = (scopeKey: string, userId: string | null | undefined, config: ChannelIcOocRoleConfig) => {
  if (typeof window === 'undefined' || !scopeKey) {
    return;
  }
  const scopedKey = userId ? `channelIcOocRole:${userId}:${scopeKey}` : '';
  const legacyKey = `channelIcOocRole:${scopeKey}`;
  const isEmpty = !config.icRoleId && !config.oocRoleId;
  try {
    if (isEmpty) {
      if (scopedKey) {
        localStorage.removeItem(scopedKey);
      }
      localStorage.removeItem(legacyKey);
      return;
    }
    const serialized = JSON.stringify(config);
    if (scopedKey) {
      localStorage.setItem(scopedKey, serialized);
      localStorage.removeItem(legacyKey);
      return;
    }
    localStorage.setItem(legacyKey, serialized);
  } catch (err) {
    console.warn('Failed to save IC/OOC role config to localStorage', err);
  }
};
const buildRevokedDraftKey = (channelId: string, messageId: string) => `${channelId}:${messageId}`;
const detectRevokedDraftMode = (content: string): 'plain' | 'rich' => {
  const trimmed = String(content || '').trim();
  if (!trimmed) {
    return 'plain';
  }
  if ((trimmed.startsWith('{') && trimmed.endsWith('}')) || (trimmed.startsWith('[') && trimmed.endsWith(']'))) {
    try {
      const parsed = JSON.parse(trimmed);
      if (parsed && typeof parsed === 'object' && (
        (parsed as any).type === 'doc'
        || Array.isArray((parsed as any).content)
      )) {
        return 'rich';
      }
    } catch {
      // ignore invalid json content
    }
  }
  return 'plain';
};
const normalizeRevokedDraftEntry = (raw: any): RevokedDraftEntry | null => {
  const messageId = String(raw?.messageId || '').trim();
  const channelId = String(raw?.channelId || '').trim();
  const content = typeof raw?.content === 'string' ? raw.content : '';
  const cachedAt = Number(raw?.cachedAt || 0);
  if (!messageId || !channelId || !content || !Number.isFinite(cachedAt) || cachedAt <= 0) {
    return null;
  }
  return {
    messageId,
    channelId,
    content,
    mode: raw?.mode === 'rich' ? 'rich' : detectRevokedDraftMode(content),
    isWhisper: raw?.isWhisper === true,
    whisperTargetId: String(raw?.whisperTargetId || '').trim() || null,
    icMode: raw?.icMode === 'ooc' ? 'ooc' : 'ic',
    identityId: String(raw?.identityId || '').trim() || null,
    identityVariantId: String(raw?.identityVariantId || '').trim() || null,
    cachedAt,
  };
};
const loadRevokedDraftsFromSessionStorage = (): Record<string, RevokedDraftEntry> => {
  if (typeof window === 'undefined') {
    return {};
  }
  try {
    const raw = sessionStorage.getItem(REVOKED_DRAFT_SESSION_KEY);
    if (!raw) {
      return {};
    }
    const parsed = JSON.parse(raw);
    if (!parsed || typeof parsed !== 'object') {
      return {};
    }
    const now = Date.now();
    const normalized = Object.entries(parsed as Record<string, any>)
      .map(([key, value]) => {
        const entry = normalizeRevokedDraftEntry(value);
        if (!entry) {
          return null;
        }
        if (now - entry.cachedAt > REVOKED_DRAFT_CACHE_TTL_MS) {
          return null;
        }
        return [key, entry] as const;
      })
      .filter((item): item is readonly [string, RevokedDraftEntry] => !!item)
      .sort((a, b) => a[1].cachedAt - b[1].cachedAt)
      .slice(-REVOKED_DRAFT_CACHE_MAX);
    return Object.fromEntries(normalized);
  } catch {
    return {};
  }
};
const persistRevokedDraftsToSessionStorage = (drafts: Record<string, RevokedDraftEntry>) => {
  if (typeof window === 'undefined') {
    return;
  }
  try {
    const entries = Object.entries(drafts);
    if (!entries.length) {
      sessionStorage.removeItem(REVOKED_DRAFT_SESSION_KEY);
      return;
    }
    sessionStorage.setItem(REVOKED_DRAFT_SESSION_KEY, JSON.stringify(drafts));
  } catch {
    // ignore storage quota / privacy mode errors
  }
};
const normalizeIdentityRecentSpokenMap = (raw: any): Record<string, Record<string, number>> => {
  if (!raw || typeof raw !== 'object') {
    return {};
  }
  const normalized: Record<string, Record<string, number>> = {};
  Object.entries(raw as Record<string, any>).forEach(([channelId, channelData]) => {
    const normalizedChannelId = String(channelId || '').trim();
    if (!normalizedChannelId || !channelData || typeof channelData !== 'object') {
      return;
    }
    const perChannel: Record<string, number> = {};
    Object.entries(channelData as Record<string, any>).forEach(([identityId, value]) => {
      const normalizedIdentityId = String(identityId || '').trim();
      const timestamp = Number(value);
      if (!normalizedIdentityId || !Number.isFinite(timestamp) || timestamp <= 0) {
        return;
      }
      perChannel[normalizedIdentityId] = Math.floor(timestamp);
    });
    if (Object.keys(perChannel).length > 0) {
      normalized[normalizedChannelId] = perChannel;
    }
  });
  return normalized;
};
const loadIdentityRecentSpokenFromStorage = (): Record<string, Record<string, number>> => {
  if (typeof window === 'undefined') {
    return {};
  }
  try {
    const raw = localStorage.getItem(CHANNEL_IDENTITY_RECENT_SPOKEN_STORAGE_KEY);
    if (!raw) {
      return {};
    }
    return normalizeIdentityRecentSpokenMap(JSON.parse(raw));
  } catch {
    return {};
  }
};
const persistIdentityRecentSpokenToStorage = (value: Record<string, Record<string, number>>) => {
  if (typeof window === 'undefined') {
    return;
  }
  try {
    if (!value || Object.keys(value).length === 0) {
      localStorage.removeItem(CHANNEL_IDENTITY_RECENT_SPOKEN_STORAGE_KEY);
      return;
    }
    localStorage.setItem(CHANNEL_IDENTITY_RECENT_SPOKEN_STORAGE_KEY, JSON.stringify(value));
  } catch {
    // ignore storage failures
  }
};

const apiMap = new Map<string, PendingApiRequest>();
const pendingConnectResolvers: Array<() => void> = [];

const enqueueConnectResolver = (resolve: () => void) => {
  pendingConnectResolvers.push(resolve);
};

const resolvePendingConnectResolvers = () => {
  if (!pendingConnectResolvers.length) {
    return;
  }
  const resolvers = pendingConnectResolvers.splice(0);
  resolvers.forEach((resolve) => {
    try {
      resolve();
    } catch {
      // ignore
    }
  });
};

const rejectPendingApiRequests = (reason: string) => {
  if (!apiMap.size) {
    return;
  }
  const error = new Error(reason);
  const pendingRequests = Array.from(apiMap.values());
  apiMap.clear();
  pendingRequests.forEach((pending) => {
    try {
      pending.reject(error);
    } catch {
      // ignore
    }
  });
};

const ROLELESS_FILTER_ID = '__roleless__';
const defaultOocRoleCreateTasks = new Map<string, Promise<string | null>>();

const normalizeRoleFilterIds = (roleIds?: string[]) => {
  const raw = Array.isArray(roleIds) ? roleIds : [];
  const normalized = raw
    .map((id) => String(id ?? '').trim())
    .filter((id) => id.length > 0);
  const includeRoleless = normalized.includes(ROLELESS_FILTER_ID);
  const filteredRoleIds = normalized.filter((id) => id !== ROLELESS_FILTER_ID);
  return { roleIds: filteredRoleIds, includeRoleless };
};

const resolveEmbedPaneId = (): string | null => {
  if (typeof window === 'undefined') return null;
  const hash = window.location.hash || '';
  if (!hash.startsWith('#/embed')) return null;
  const queryIndex = hash.indexOf('?');
  if (queryIndex === -1) return null;
  try {
    const params = new URLSearchParams(hash.slice(queryIndex + 1));
    const paneId = params.get('paneId');
    return paneId && paneId.trim() ? paneId.trim() : null;
  } catch {
    return null;
  }
};

const resolveScopedStorageKey = (baseKey: string) => {
  const paneId = resolveEmbedPaneId();
  if (!paneId) return baseKey;
  if (baseKey !== 'currentWorldId' && baseKey !== 'lastChannel' && baseKey !== 'lastChannelByWorld') return baseKey;
  return `sc:embed:${paneId}:${baseKey}`;
};

const readScopedLocalStorage = (baseKey: string) => {
  try {
    return localStorage.getItem(resolveScopedStorageKey(baseKey));
  } catch {
    return null;
  }
};

const writeScopedLocalStorage = (baseKey: string, value: string) => {
  try {
    localStorage.setItem(resolveScopedStorageKey(baseKey), value);
  } catch {
    // ignore
  }
};

const readLastChannelByWorldMapFromStorage = () => (
  parseLastChannelByWorldMap(readScopedLocalStorage('lastChannelByWorld'))
);

const writeLastChannelByWorldMapToStorage = (value: Record<string, string>) => {
  try {
    localStorage.setItem(resolveScopedStorageKey('lastChannelByWorld'), JSON.stringify(value));
  } catch {
    // ignore
  }
};

const persistLastChannelForWorld = (worldId: string, channelId: string) => {
  const normalizedWorldId = String(worldId || '').trim();
  const normalizedChannelId = String(channelId || '').trim();
  if (!normalizedChannelId) {
    return;
  }
  writeScopedLocalStorage('lastChannel', normalizedChannelId);
  if (!normalizedWorldId) {
    return;
  }
  const nextMap = updateLastChannelByWorldMap(
    readLastChannelByWorldMapFromStorage(),
    normalizedWorldId,
    normalizedChannelId,
  );
  writeLastChannelByWorldMapToStorage(nextMap);
};

interface ObserverSessionEntry {
  worldId: string;
  channelId: string;
  updatedAt: number;
}

const OBSERVER_SESSION_STORAGE_KEY = 'sealchat_observer_session_v1';
const OBSERVER_SESSION_MAX_ITEMS = 20;

const resolveObserverSessionKey = (observerSlug: string, worldId: string) => {
  const normalizedSlug = String(observerSlug || '').trim();
  if (normalizedSlug) {
    return `slug:${normalizedSlug}`;
  }
  const normalizedWorldId = String(worldId || '').trim();
  if (normalizedWorldId) {
    return `world:${normalizedWorldId}`;
  }
  return '';
};

const normalizeObserverSessionEntry = (raw: any): ObserverSessionEntry | null => {
  const worldId = String(raw?.worldId || '').trim();
  const channelId = String(raw?.channelId || '').trim();
  const updatedAt = Number(raw?.updatedAt || 0);
  if (!worldId || !channelId || !Number.isFinite(updatedAt) || updatedAt <= 0) {
    return null;
  }
  return {
    worldId,
    channelId,
    updatedAt: Math.floor(updatedAt),
  };
};

const normalizeObserverSessionMap = (raw: any): Record<string, ObserverSessionEntry> => {
  if (!raw || typeof raw !== 'object') {
    return {};
  }
  const entries = Object.entries(raw as Record<string, any>)
    .map(([key, value]) => {
      const normalizedKey = String(key || '').trim();
      const normalizedValue = normalizeObserverSessionEntry(value);
      if (!normalizedKey || !normalizedValue) {
        return null;
      }
      return [normalizedKey, normalizedValue] as const;
    })
    .filter((item): item is readonly [string, ObserverSessionEntry] => !!item)
    .sort((a, b) => a[1].updatedAt - b[1].updatedAt)
    .slice(-OBSERVER_SESSION_MAX_ITEMS);
  return Object.fromEntries(entries);
};

const loadObserverSessionMap = (): Record<string, ObserverSessionEntry> => {
  if (typeof window === 'undefined') {
    return {};
  }
  try {
    const raw = localStorage.getItem(OBSERVER_SESSION_STORAGE_KEY);
    if (!raw) {
      return {};
    }
    const parsed = JSON.parse(raw);
    return normalizeObserverSessionMap(parsed);
  } catch {
    return {};
  }
};

const persistObserverSessionMap = (value: Record<string, ObserverSessionEntry>) => {
  if (typeof window === 'undefined') {
    return;
  }
  try {
    if (!value || Object.keys(value).length === 0) {
      localStorage.removeItem(OBSERVER_SESSION_STORAGE_KEY);
      return;
    }
    localStorage.setItem(OBSERVER_SESSION_STORAGE_KEY, JSON.stringify(value));
  } catch {
    // ignore
  }
};

const readObserverSessionChannel = (observerSlug: string, worldId: string): string => {
  const normalizedWorldId = String(worldId || '').trim();
  if (!normalizedWorldId) {
    return '';
  }
  const map = loadObserverSessionMap();
  const slugKey = resolveObserverSessionKey(observerSlug, normalizedWorldId);
  const worldKey = resolveObserverSessionKey('', normalizedWorldId);
  const orderedKeys = slugKey ? [slugKey, worldKey] : [worldKey];
  for (const key of orderedKeys) {
    if (!key) {
      continue;
    }
    const entry = normalizeObserverSessionEntry(map[key]);
    if (!entry) {
      continue;
    }
    if (entry.worldId === normalizedWorldId && entry.channelId) {
      return entry.channelId;
    }
  }
  return '';
};

const writeObserverSessionChannel = (observerSlug: string, worldId: string, channelId: string) => {
  const normalizedWorldId = String(worldId || '').trim();
  const normalizedChannelId = String(channelId || '').trim();
  if (!normalizedWorldId || !normalizedChannelId) {
    return;
  }
  const map = loadObserverSessionMap();
  const entry: ObserverSessionEntry = {
    worldId: normalizedWorldId,
    channelId: normalizedChannelId,
    updatedAt: Date.now(),
  };
  const slugKey = resolveObserverSessionKey(observerSlug, normalizedWorldId);
  const worldKey = resolveObserverSessionKey('', normalizedWorldId);
  if (slugKey) {
    map[slugKey] = entry;
  }
  if (worldKey) {
    map[worldKey] = entry;
  }
  persistObserverSessionMap(normalizeObserverSessionMap(map));
};

interface ChannelIdentityUpdatedEvent {
  identity?: ChannelIdentity;
  channelId?: string;
  removedId?: string;
  replacedId?: string;
}

interface ChannelIdentitiesGatewayEvent {
  type?: string;
  channel?: {
    id?: string;
  };
  argv?: {
    options?: Record<string, any>;
    Options?: Record<string, any>;
  };
}

interface SearchJumpEvent {
  messageId: string;
  channelId?: string;
  displayOrder?: number;
  createdAt?: string | number | Date;
}

export interface InlineChatSplitOpenPayload {
  worldId: string;
  channelId: string;
  title?: string;
  forceOoc?: boolean;
}

interface ChatEventMap {
  [event: string]: (...args: any[]) => void;
  'channel-identity-updated': (payload?: ChannelIdentityUpdatedEvent) => void;
  'channel-identities-updated': (event?: ChannelIdentitiesGatewayEvent) => void;
  'search-jump': (payload?: SearchJumpEvent) => void;
  'inline-chat-split-open': (payload: InlineChatSplitOpenPayload) => void;
}

export const chatEvent = new Emitter<ChatEventMap>();

let worldGatewayBound = false;
let channelIdentityGatewayBound = false;
const ensureWorldGateway = () => {
  if (worldGatewayBound) return;
  chatEvent.on('world-updated' as any, (event: any) => {
    const rawArgv = event?.argv || {};
    const options = (rawArgv.options || rawArgv.Options || {}) as Record<string, any>;
    const world = options.world;
    if (!world || !world.id) {
      return;
    }
    const store = useChatStore();
    store.$patch((state) => {
      state.worldMap[world.id] = world;
      if (state.worldDetailMap[world.id]) {
        state.worldDetailMap[world.id] = {
          ...state.worldDetailMap[world.id],
          world,
        };
      }
    });
  });
  worldGatewayBound = true;
};

const ensureChannelIdentityGateway = () => {
  if (channelIdentityGatewayBound) return;
  chatEvent.on('channel-identities-updated' as any, (event?: ChannelIdentitiesGatewayEvent) => {
    const rawArgv = event?.argv || {};
    const options = (rawArgv.options || rawArgv.Options || {}) as Record<string, any>;
    const channelId = String(options.channelId || event?.channel?.id || '').trim();
    if (!channelId) {
      return;
    }
    const targetUserId = normalizeIdentityScopeUserId(options.targetUserId);
    const chat = useChatStore();
    if (typeof window !== 'undefined') {
      window.dispatchEvent(new CustomEvent('sealchat:theater-appearance-invalidated', {
        detail: { channelId, targetUserId },
      }));
    }
    const currentUserId = normalizeIdentityScopeUserId(useUserStore().info?.id);
    if (targetUserId && targetUserId !== currentUserId) {
      return;
    }
    const scopeKey = chat.resolveChannelIdentityScopeKey(channelId, targetUserId);
    if (!scopeKey) {
      return;
    }
    const existing = pendingChannelIdentityGatewayRefreshTimers.get(scopeKey);
    if (existing) {
      clearTimeout(existing);
    }
    const timer = setTimeout(() => {
      pendingChannelIdentityGatewayRefreshTimers.delete(scopeKey);
      void chat.refreshChannelIdentityScopeFromGateway(channelId, targetUserId, String(options.reason || '').trim());
    }, 80);
    pendingChannelIdentityGatewayRefreshTimers.set(scopeKey, timer);
  });
  channelIdentityGatewayBound = true;
};

let pingTimer: number | null = null;
let latencyTimer: number | null = null;
let channelMembersCountRefreshTimer: ReturnType<typeof setInterval> | null = null;
let channelListRefreshTimer: ReturnType<typeof setInterval> | null = null;
let focusListenersBound = false;
let channelTreeRefreshTimer: ReturnType<typeof setTimeout> | null = null;
const resolveActiveWorldId = (chat: any): string => {
  if (!chat) return '';
  if (chat.observerMode) {
    return String(chat.observerWorldId || chat.currentWorldId || '').trim();
  }
  return String(chat.currentWorldId || '').trim();
};

const invalidateChannelTreeCache = (chat: any, worldId: string) => {
  const normalizedWorldId = String(worldId || '').trim();
  if (!chat || !normalizedWorldId) return;
  if (chat.channelTreeByWorld?.[normalizedWorldId]) {
    const nextTreeByWorld = { ...chat.channelTreeByWorld };
    delete nextTreeByWorld[normalizedWorldId];
    chat.channelTreeByWorld = nextTreeByWorld;
  }
  if (chat.favoriteChannelCandidatesByWorld?.[normalizedWorldId]) {
    const nextFavoriteMap = { ...chat.favoriteChannelCandidatesByWorld };
    delete nextFavoriteMap[normalizedWorldId];
    chat.favoriteChannelCandidatesByWorld = nextFavoriteMap;
  }
  chat.channelTreeReady = {
    ...chat.channelTreeReady,
    [normalizedWorldId]: false,
  };
};

const scheduleChannelTreeRefresh = (chat: any, worldId?: string) => {
  const targetWorldId = String(worldId || resolveActiveWorldId(chat) || '').trim();
  if (!targetWorldId) return;
  if (channelTreeRefreshTimer) return;
  channelTreeRefreshTimer = setTimeout(() => {
    channelTreeRefreshTimer = null;
    if (resolveActiveWorldId(chat) === targetWorldId) {
      void chat.channelList(targetWorldId, true);
    }
  }, 150);
};
const pendingLatencyProbes: Record<string, number> = {};
const LATENCY_PROBE_TIMEOUT = 8000;
const WS_FOREGROUND_PROBE_TIMEOUT_MS = 7000;
const WS_FOREGROUND_RECOVERY_DEBOUNCE_MS = 1500;
const WS_DEFAULT_API_TIMEOUT_MS = 15_000;
let wsForegroundProbeTimer: number | null = null;
let wsLastForegroundRecoverAt = 0;

let wsReconnectTimer: number | null = null;
let wsConnectionEpoch = 0;
let wsConnectInFlight = false;
let worldInit: { userId: string; pending: Promise<unknown> } | null = null;
let wsReconnectSuppressedEpoch = 0;
let observerSessionInitInFlight: {
  epoch: number;
  worldId: string;
  observerSlug: string;
  promise: Promise<boolean>;
} | null = null;
let observerSessionInitialized: {
  epoch: number;
  worldId: string;
  observerSlug: string;
  channelId: string;
} | null = null;
let channelSwitchEpoch = 0;
const channelSwitchGuard: {
  recent: Array<{ id: string; at: number }>;
  blockedUntil: number;
  lastReloadAt: number;
} = {
  recent: [],
  blockedUntil: 0,
  lastReloadAt: 0,
};
const CHANNEL_SWITCH_WINDOW_MS = 1500;
const CHANNEL_SWITCH_THRESHOLD = 6;
const CHANNEL_SWITCH_BLOCK_MS = 1500;
const CHANNEL_SWITCH_RELOAD_COOLDOWN_MS = 10_000;
// 嵌入页初始化期间由 query 指定的初始频道；仅在自动回退选频道时作为首选候选，不持久化
let initialChannelPreference: { worldId: string; channelId: string } | null = null;

const clearWsReconnectTimer = (store?: { iReconnectAfterTime: number }) => {
  if (wsReconnectTimer) {
    clearInterval(wsReconnectTimer);
    wsReconnectTimer = null;
  }
  if (store) {
    store.iReconnectAfterTime = 0;
  }
};

const clearPendingLatencyProbes = () => {
  Object.keys(pendingLatencyProbes).forEach((key) => {
    delete pendingLatencyProbes[key];
  });
};

const cleanupPendingLatencyProbes = () => {
  const now = Date.now();
  Object.entries(pendingLatencyProbes).forEach(([key, sentAt]) => {
    if (now - sentAt > LATENCY_PROBE_TIMEOUT) {
      delete pendingLatencyProbes[key];
    }
  });
};

const clearForegroundProbeTimer = () => {
  if (wsForegroundProbeTimer) {
    clearTimeout(wsForegroundProbeTimer);
    wsForegroundProbeTimer = null;
  }
};

const checkChannelSwitchGuard = (targetId: string, currentId?: string | null) => {
  if (!targetId || targetId === currentId) {
    return { action: 'allow' as const };
  }
  const now = Date.now();
  if (channelSwitchGuard.blockedUntil > now) {
    return { action: 'block' as const };
  }
  channelSwitchGuard.recent = channelSwitchGuard.recent.filter((item) => now - item.at <= CHANNEL_SWITCH_WINDOW_MS);
  channelSwitchGuard.recent.push({ id: targetId, at: now });
  const uniqueIds = Array.from(new Set(channelSwitchGuard.recent.map((item) => item.id)));
  if (uniqueIds.length !== 2 || channelSwitchGuard.recent.length < CHANNEL_SWITCH_THRESHOLD) {
    return { action: 'allow' as const };
  }
  const isAlternating = channelSwitchGuard.recent
    .slice(1)
    .every((item, index) => item.id !== channelSwitchGuard.recent[index].id);
  if (!isAlternating) {
    return { action: 'allow' as const };
  }
  channelSwitchGuard.blockedUntil = now + CHANNEL_SWITCH_BLOCK_MS;
  if (now - channelSwitchGuard.lastReloadAt > CHANNEL_SWITCH_RELOAD_COOLDOWN_MS) {
    channelSwitchGuard.lastReloadAt = now;
    return { action: 'reload' as const, ids: uniqueIds };
  }
  return { action: 'block' as const, ids: uniqueIds };
};

const createChannelSwitchEvent = (channelId: string, previousChannelId?: string | null) => ({
  type: 'channel-switch-to',
  argv: {
    channelId: channelId || '',
    previousChannelId: previousChannelId || '',
    reenter: !!channelId && !!previousChannelId && channelId === previousChannelId,
  },
});

export const useChatStore = defineStore({
  id: 'chat',
  state: (): ChatState => ({
    // user: { id: '1', },
    subject: null,
    channelTree: [] as any,
    channelTreeByWorld: {},
    channelTreeReady: {},
    channelTreePrivate: [] as any,
    channelTreePrivateReady: false,
    favoriteChannelCandidatesByWorld: {},
    favoriteChannelCandidatesReady: {},
    curChannel: null,
    currentWorldId: readScopedLocalStorage('currentWorldId') || '',
    lastConsumedWorldInvite: null,
    observerMode: false,
    observerWorldId: '',
    observerChannelId: '',
    observerSlug: '',
	    joinedWorldIds: [],
	    worldListCache: null,
	    archivedWorldCache: null,
	    worldLobbyMode: 'mine',
	    myWorldCache: { owned: [], joined: [] },
    exploreWorldCache: null,
    worldMap: {},
    worldDetailMap: {},
    worldSectionCache: {},
    curMember: null,
    channelCollapseState: {},
    connectState: 'connecting',
    iReconnectAfterTime: 0,
    curReplyTo: null,
    curChannelUsers: [],

    sidebarTab: 'channels',
    unreadCountMap: {},
    channelMentionMap: {},

    // 太遮挡视线，先关闭了
    atOptionsOn: false,

    whisperTargets: [],

    messageInsertTarget: {
      enabled: false,
      channelId: '',
      messageId: '',
      summary: '',
      position: 'before',
      source: 'menu',
    },

    messageMenu: {
      show: false,
      optionsComponent: {
        iconFontClass: 'iconfont',
        customClass: "class-a",
        zIndex: 3,
        minWidth: 230,
        closeWhenScroll: false,
        x: 500,
        y: 200,
      } as MenuOptions,
      item: null,
      hasImage: false
    },
    avatarMenu: {
      show: false,
      optionsComponent: {
        iconFontClass: 'iconfont',
        customClass: "class-a",
        zIndex: 3,
        minWidth: 230,
        x: 500,
        y: 200,
      } as MenuOptions,
      item: null,
    },

    editing: null,
    revokedDrafts: loadRevokedDraftsFromSessionStorage(),
    guildMemberListMemoized: null,
    canReorderAllMessages: false,
    channelIdentities: {},
    channelIdentityVariants: {},
    activeChannelIdentity: {},
    activeChannelIdentityVariant: {},
    channelIdentityFolders: {},
    channelIdentityFavorites: {},
    channelIdentityMembership: {},
    channelIdentityLoadedAt: {},
    channelIdentityVariantLoadedAt: {},
    channelIdentityRecentSpokenAt: loadIdentityRecentSpokenFromStorage(),

    // 新增状态初始值
    icMode: 'ic',
    presenceMap: {},
    isAppFocused: true,
    lastGatewayAckAt: 0,
    lastPingSentAt: null,
    lastLatencyMs: 0,
    serverTimeOffsetMs: 0,
    filterState: {
      icFilter: 'all',
      showArchived: false,
      roleIds: [],
      whisperOnly: false,
      fromTime: null,
      toTime: null,
    },
    channelSessionRestoreFilterOverride: 'all',
    channelRoleCache: {},
    channelMemberRoleMap: {},
    channelAdminMap: {},
    channelMemberPermMap: {},
    botListCache: null,
    botListCacheUpdatedAt: 0,
	    favoriteWorldIds: (() => {
      if (typeof window === 'undefined') return [];
      try {
        const stored = localStorage.getItem('favoriteWorldIds');
        return stored ? JSON.parse(stored) : [];
      } catch (err) {
        console.warn('parse favoriteWorldIds failed', err);
        return [];
      }
	    })(),
    archivedWorldIds: [],
    joinedWorldRequest: 0,
	    channelIcOocRoleConfig: {},
    temporaryArchivedChannel: null,
    multiSelect: null,
    firstUnreadInfo: null,
    pendingMessageJump: null,
    messageReactions: {},
    messageReactionLoaded: {},
    messageReactionLoading: {},
  }),

  getters: {
    _lastChannel: (state) => {
      return readScopedLocalStorage('lastChannel') || '';
    },
    _lastChannelByWorld: () => {
      return readLastChannelByWorldMapFromStorage();
    },
    isObserver: (state) => {
      return state.observerMode;
    },
    unreadCountPrivate: (state) => {
      return Object.entries(state.unreadCountMap).reduce((sum, [key, count]) => {
        return key.includes(':') ? sum + count : sum;
      }, 0);
    },
    unreadCountPublic: (state) => {
      const collectIds = (nodes?: SChannel[]) => {
        const ids: Set<string> = new Set();
        const traverse = (list?: SChannel[]) => {
          if (!Array.isArray(list)) return;
          list.forEach((item: SChannel) => {
            ids.add(item.id);
            if (Array.isArray(item.children)) {
              traverse(item.children as SChannel[]);
            }
          });
        };
        traverse(nodes);
        return ids;
      };
      const currentTree =
        state.channelTreeByWorld[state.currentWorldId] && state.channelTreeByWorld[state.currentWorldId].length
          ? state.channelTreeByWorld[state.currentWorldId]
          : state.channelTree;
      const validIds = collectIds(currentTree);
      if (validIds.size === 0) {
        return Object.entries(state.unreadCountMap).reduce((sum, [key, count]) => {
          return key.includes(':') ? sum : sum + count;
        }, 0);
      }
      return Object.entries(state.unreadCountMap).reduce((sum, [key, count]) => {
        if (key.includes(':')) return sum;
        return validIds.has(key) ? sum + count : sum;
      }, 0);
    },
    currentWorld(state) {
      if (!state.currentWorldId) return null;
      return state.worldMap[state.currentWorldId] || null;
    },
    currentWorldChannels(state) {
      if (!state.currentWorldId) return [] as SChannel[];
      return state.channelTreeByWorld[state.currentWorldId] || [];
    },
    joinedWorldOptions(state) {
      return state.joinedWorldIds.map((id) => {
        const world = state.worldMap[id];
        return {
          value: id,
          label: world?.name || `世界 ${id.slice(0, 6)}`,
        };
      });
    },
    favoriteWorldSet(state) {
      return new Set(state.favoriteWorldIds);
    },
    ownedWorlds(state) {
      return state.myWorldCache.owned || [];
    },
    joinedWorldsOnly(state) {
      return state.myWorldCache.joined || [];
    },
  },

  actions: {
    queuePendingMessageJump(payload: {
      worldId: string;
      channelId: string;
      messageId: string;
      source?: PendingMessageJump['source'];
    }) {
      const worldId = String(payload?.worldId || '').trim();
      const channelId = String(payload?.channelId || '').trim();
      const messageId = String(payload?.messageId || '').trim();
      if (!worldId || !channelId || !messageId) {
        return '';
      }
      const pending: PendingMessageJump = {
        requestKey: nanoid(),
        worldId,
        channelId,
        messageId,
        requestedAt: Date.now(),
        source: payload?.source === 'route' ? payload.source : 'route',
      };
      this.pendingMessageJump = pending;
      return pending.requestKey;
    },

    clearPendingMessageJump(requestKey?: string) {
      if (!requestKey) {
        this.pendingMessageJump = null;
        return;
      }
      if (this.pendingMessageJump?.requestKey === requestKey) {
        this.pendingMessageJump = null;
      }
    },

    enableObserverMode(worldId: string, channelId?: string, observerSlug?: string) {
      const normalizedWorldId = typeof worldId === 'string' ? worldId.trim() : '';
      const normalizedChannelId = typeof channelId === 'string' ? channelId.trim() : '';
      const normalizedObserverSlug = typeof observerSlug === 'string'
        ? observerSlug.trim()
        : this.observerSlug;
      const cachedChannelId = readObserverSessionChannel(normalizedObserverSlug, normalizedWorldId);
      const effectiveChannelId = normalizedChannelId || cachedChannelId;
      const wasObserver = this.observerMode;
      const prevWorldId = this.observerWorldId;
      const prevObserverSlug = this.observerSlug;
      this.observerMode = true;
      this.observerWorldId = normalizedWorldId;
      this.observerChannelId = effectiveChannelId;
      this.observerSlug = normalizedObserverSlug;
      if (!wasObserver || prevObserverSlug !== normalizedObserverSlug) {
        this.setFilterState({
          icFilter: 'ic',
          showArchived: false,
          roleIds: [],
          whisperOnly: false,
          fromTime: null,
          toTime: null,
        });
      }
      if (normalizedWorldId) {
        this.joinedWorldRequest++;
        this.setCurrentWorld(normalizedWorldId);
        if (!this.joinedWorldIds.includes(normalizedWorldId)) {
          this.joinedWorldIds = [normalizedWorldId];
        }
      }
      if (normalizedWorldId && effectiveChannelId) {
        writeObserverSessionChannel(normalizedObserverSlug, normalizedWorldId, effectiveChannelId);
      }
      const shouldReconnect = !!this.subject && (
        !wasObserver
        || prevWorldId !== normalizedWorldId
        || prevObserverSlug !== normalizedObserverSlug
      );
      if (shouldReconnect) {
        this.disconnect('observer-enable');
        this.connect();
      }
    },

    disableObserverMode() {
      if (!this.observerMode) {
        return;
      }
      observerSessionInitialized = null;
      this.observerMode = false;
      this.observerWorldId = '';
      this.observerChannelId = '';
      this.observerSlug = '';
      this.joinedWorldIds = [];
      worldInit = null;
      this.setFilterState({ whisperOnly: false, fromTime: null, toTime: null });
      if (this.subject) {
        this.disconnect('observer-disable');
        this.connect();
      }
    },

    async initObserverSession(options?: { connectionEpoch?: number }) {
      const worldId = this.observerWorldId ? this.observerWorldId.trim() : '';
      if (!worldId) {
        return false;
      }
      const observerSlug = this.observerSlug ? this.observerSlug.trim() : '';
      const epoch = typeof options?.connectionEpoch === 'number'
        ? options.connectionEpoch
        : wsConnectionEpoch;
      const initialized = observerSessionInitialized;
      if (
        initialized
        && initialized.epoch === epoch
        && initialized.worldId === worldId
        && initialized.observerSlug === observerSlug
        && initialized.channelId === (this.observerChannelId ? this.observerChannelId.trim() : '')
      ) {
        return true;
      }
      if (
        observerSessionInitInFlight
        && observerSessionInitInFlight.epoch === epoch
        && observerSessionInitInFlight.worldId === worldId
        && observerSessionInitInFlight.observerSlug === observerSlug
      ) {
        return observerSessionInitInFlight.promise;
      }

      const isCurrentSession = () => (
        this.observerMode
        && this.observerWorldId.trim() === worldId
        && this.observerSlug.trim() === observerSlug
        && (typeof options?.connectionEpoch !== 'number' || options.connectionEpoch === wsConnectionEpoch)
      );
      const task = (async () => {
        try {
          if (!isCurrentSession()) {
            return false;
          }
          const detail = await this.worldDetail(worldId);
          if (!detail || !isCurrentSession()) {
            return false;
          }
          this.setCurrentWorld(worldId);
          if (!this.joinedWorldIds.includes(worldId)) {
            this.joinedWorldIds = [worldId];
          }
          await this.channelList(worldId, true);
          if (!isCurrentSession()) {
            return false;
          }
          let targetChannel = this.observerChannelId ? this.observerChannelId.trim() : '';
          if (!targetChannel) {
            targetChannel = readObserverSessionChannel(observerSlug, worldId);
          }
          const world = this.worldMap[worldId];
          const firstChannelId = findFirstEnterableChannel(this.channelTreeByWorld[worldId] || [])?.id || '';
          const fallbackChannel = firstChannelId || world?.defaultChannelId || '';
          if (!targetChannel) {
            targetChannel = fallbackChannel;
          }
          if (targetChannel) {
            this.observerChannelId = targetChannel;
            let switched = await this.channelSwitchTo(targetChannel);
            if (!isCurrentSession()) {
              return false;
            }
            if (!switched && fallbackChannel && fallbackChannel !== targetChannel) {
              this.observerChannelId = fallbackChannel;
              switched = await this.channelSwitchTo(fallbackChannel);
              if (!isCurrentSession()) {
                return false;
              }
            }
            if (!switched) {
              return false;
            }
          }
          if (!isCurrentSession()) {
            return false;
          }
          observerSessionInitialized = {
            epoch,
            worldId,
            observerSlug,
            channelId: this.observerChannelId ? this.observerChannelId.trim() : '',
          };
          return true;
        } catch (err) {
          console.warn('[observer] init failed', err);
          return false;
        }
      })();
      observerSessionInitInFlight = { epoch, worldId, observerSlug, promise: task };
      try {
        return await task;
      } finally {
        if (observerSessionInitInFlight?.promise === task) {
          observerSessionInitInFlight = null;
        }
      }
    },

    disconnect(reason?: string) {
      // 用于分屏壳页面等场景：明确关闭当前 WS，避免占用连接数
      clearWsReconnectTimer(this);
      clearForegroundProbeTimer();
      this.stopPingLoop();
      clearPendingLatencyProbes();
      rejectPendingApiRequests(reason || 'ws disconnected');
      wsReconnectSuppressedEpoch = wsConnectionEpoch;
      wsConnectInFlight = false;
      try {
        this.subject?.complete();
        this.subject?.unsubscribe();
      } catch (e) {
        console.warn('[WS] disconnect cleanup failed', reason, e);
      }
      this.subject = null;
      this.connectState = 'disconnected';
      chatEvent.emit('connection.changed' as any, { state: this.connectState });
      this.lastGatewayAckAt = 0;
    },

    async connect() {
      // 已连接或正在连接时，避免重复 connect 触发“自断线”
      if (this.subject && (this.connectState === 'connected' || this.connectState === 'connecting' || this.connectState === 'reconnecting')) {
        return;
      }
      if (wsConnectInFlight) {
        return;
      }
      wsConnectInFlight = true;
      try {
        // 若存在重连倒计时，直接取消，立即发起连接
        clearWsReconnectTimer(this);

        const epoch = ++wsConnectionEpoch;

        // 先清理现有连接，防止连接泄漏
        const oldSubject = this.subject;
        if (oldSubject) {
          rejectPendingApiRequests('ws connection replaced');
          try {
            oldSubject.complete();
            oldSubject.unsubscribe();
            console.log('[WS] 清理旧连接');
          } catch (e) {
            console.warn('[WS] 清理旧连接失败', e);
          }
          this.subject = null;
        }

        this.stopPingLoop();
        if (!focusListenersBound && typeof window !== 'undefined' && typeof document !== 'undefined') {
          focusListenersBound = true;
          const store = this;
          const updateFocusState = () => {
            const { hasFocus, isVisible } = resolveWindowFocusState();
            store.setFocusState(hasFocus && isVisible);
          };
          const reportNotificationState = () => {
            updateFocusState();
            store.sendPresencePing(true);
          };
          const triggerForegroundRecover = (reason: string) => {
            if (document.visibilityState !== 'visible') {
              return;
            }
            store.recoverConnectionOnForeground(reason);
          };
          window.addEventListener('focus', () => {
            updateFocusState();
            triggerForegroundRecover('window-focus');
          });
          window.addEventListener('blur', updateFocusState);
          window.addEventListener('online', () => {
            triggerForegroundRecover('network-online');
          });
          window.addEventListener('pageshow', () => {
            reportNotificationState();
            triggerForegroundRecover('window-pageshow');
          });
          window.addEventListener('pagehide', reportNotificationState);
          document.addEventListener('visibilitychange', () => {
            reportNotificationState();
            if (document.visibilityState === 'visible') {
              triggerForegroundRecover('visibility-visible');
            }
          });
          updateFocusState();
        }
        const u: User = {
          id: '',
        }
        // 初次连接用 connecting；断线后的重连一直显示 reconnecting 直到恢复
        this.connectState = wsConnectionEpoch === 1 ? 'connecting' : 'reconnecting';
        chatEvent.emit('connection.changed' as any, { state: this.connectState });

        // 'ws://localhost:3212/ws/seal'
        // const subject = webSocket(`ws:${urlBase}/ws/seal`);
        const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
        const subject = webSocket(`${protocol}${urlBase}/ws/seal`);

        let isReady = false;

        // 发送协议握手
        // Opcode.IDENTIFY: 3
        const user = useUserStore();
        subject.next({
          op: 3, body: {
            token: user.token,
            observer: this.observerMode,
            observerSlug: this.observerSlug,
            mobileBrowser: isMobileBrowserRuntime(),
            suppressExternalNotification: shouldSuppressExternalNotification(),
          }
        });
 
        // 保存当前 subject 引用，供错误处理使用
        const currentSubject = subject;

        subject.subscribe({
          next: (msg: any) => {
            if (epoch !== wsConnectionEpoch) {
              return;
            }
            this.markGatewayActivity();
            // Opcode.READY
            if (msg.op === 4) {
              console.log('svr ready', msg);
              isReady = true
              this.connectReady(epoch);
            } else if (msg.op === 0) {
              // Opcode.EVENT
              const e = (msg.body || msg) as Event;
              this.eventDispatch(e);
            } else if (msg.op === 2) {
              this.handlePong();
            } else if (msg.op === 6) {
              this.handleLatencyResult(msg?.body);
            } else if (apiMap.get(msg.echo)) {
              const pending = apiMap.get(msg.echo);
              apiMap.delete(msg.echo);
              pending?.resolve(msg);
            }
          },
          error: err => {
            if (epoch !== wsConnectionEpoch) {
              return;
            }
            const reconnectSuppressed = wsReconnectSuppressedEpoch === epoch;
            if (reconnectSuppressed) {
              wsReconnectSuppressedEpoch = 0;
            }
            console.log('[WS] 连接错误', err);
            rejectPendingApiRequests('ws connection error');
            this.subject = null;
            this.connectState = reconnectSuppressed ? 'disconnected' : 'reconnecting';
            chatEvent.emit('connection.changed' as any, { state: this.connectState });
            clearForegroundProbeTimer();
            this.stopPingLoop();
            this.lastGatewayAckAt = 0;
            if (reconnectSuppressed) {
              try {
                err.target?.close();
                currentSubject?.unsubscribe();
              } catch {
                // ignore
              }
              return;
            }
            this.reconnectAfter(5, () => {
              try {
                if (epoch !== wsConnectionEpoch) {
                  return;
                }
                err.target?.close();
                // 使用保存的引用而非 this.subject（此时已为 null）
                currentSubject?.unsubscribe();
                console.log('[WS] 错误后清理完成');
              } catch (e) {
                console.warn('[WS] 错误后清理失败', e)
              }
            })
          }, // Called if at any point WebSocket API signals some kind of error.
          complete: () => {
            if (epoch !== wsConnectionEpoch) {
              return;
            }
            const reconnectSuppressed = wsReconnectSuppressedEpoch === epoch;
            if (reconnectSuppressed) {
              wsReconnectSuppressedEpoch = 0;
            }
            console.log('[WS] 连接关闭');
            rejectPendingApiRequests('ws connection closed');
            this.subject = null;
            this.connectState = reconnectSuppressed ? 'disconnected' : 'reconnecting';
            chatEvent.emit('connection.changed' as any, { state: this.connectState });
            clearForegroundProbeTimer();
            this.stopPingLoop();
            this.lastGatewayAckAt = 0;
            if (reconnectSuppressed) {
              try {
                currentSubject?.unsubscribe();
              } catch {
                // ignore
              }
              return;
            }
            this.reconnectAfter(5, () => {
              try {
                if (epoch !== wsConnectionEpoch) {
                  return;
                }
                currentSubject?.unsubscribe();
              } catch {
                // ignore
              }
            })
          }
        });

        this.subject = subject;
      } finally {
        wsConnectInFlight = false;
      }
    },

    async reconnectAfter(secs: number, beforeConnect?: Function) {
      if (typeof window === 'undefined') {
        return;
      }
      if (this.subject && this.connectState === 'connected') {
        clearWsReconnectTimer(this);
        return;
      }
      if (wsReconnectTimer) {
        return;
      }
      this.connectState = 'reconnecting';
      chatEvent.emit('connection.changed' as any, { state: this.connectState });
      let remain = Math.max(0, Math.floor(secs));
      this.iReconnectAfterTime = remain;

      if (remain <= 0) {
        clearWsReconnectTimer(this);
        if (beforeConnect) beforeConnect();
        this.connect();
        return;
      }

      wsReconnectTimer = window.setInterval(() => {
        if (this.subject && this.connectState === 'connected') {
          clearWsReconnectTimer(this);
          return;
        }
        remain -= 1;
        this.iReconnectAfterTime = Math.max(0, remain);
        if (remain <= 0) {
          clearWsReconnectTimer(this);
          if (beforeConnect) beforeConnect();
          this.connect();
        }
      }, 1000);
    },

    async connectReady(epoch?: number) {
      if (typeof epoch === 'number' && epoch !== wsConnectionEpoch) {
        return;
      }
      this.connectState = 'connected';
      chatEvent.emit('connection.changed' as any, { state: this.connectState });
      this.markGatewayActivity();
      clearWsReconnectTimer(this);

      chatEvent.emit('connected', undefined);
      this.startPingLoop();
      this.sendPresencePing(true);

      if (this.observerMode) {
        await this.initObserverSession({ connectionEpoch: epoch });
        resolvePendingConnectResolvers();
        return;
      }

      if (await this.ensureWorldReady()) {
        if (this.curChannel?.id) {
          await this.channelSwitchTo(this.curChannel.id);
        }
        await this.channelList(this.currentWorldId, true);
      }
      await this.ChannelPrivateList();
      await this.channelMembersCountRefresh();

      resolvePendingConnectResolvers();
    },

    /** try to initialize */
    async tryInit() {
      if (this.connectState === 'connected') {
        return;
      }
      return new Promise<void>((resolve) => {
        enqueueConnectResolver(resolve);
        if (!this.subject && !wsConnectInFlight) {
          this.connect();
        }
      });
    },

    async ensureConnectionReady(options?: { timeoutMs?: number }) {
      const isConnected = () => this.connectState === 'connected';
      if (isConnected()) {
        return;
      }
      if (options?.timeoutMs) {
        // Route entry must remain recoverable when the gateway is unavailable.
        return new Promise<void>((resolve, reject) => {
          const cleanup = () => {
            clearTimeout(timer);
            chatEvent.off('connected', onConnected);
          };
          const onConnected = () => {
            cleanup();
            resolve();
          };
          const fail = (error: unknown) => {
            cleanup();
            reject(error);
          };
          const timer = setTimeout(() => fail(new Error('ws connection timeout')), options.timeoutMs);
          chatEvent.on('connected', onConnected);
          if (!this.subject && !wsConnectInFlight) {
            void this.connect().catch(fail);
          }
        });
      }
      if (!this.subject) {
        await this.tryInit();
      }
      if (isConnected()) {
        return;
      }
      await new Promise<void>((resolve) => {
        const handler = () => {
          chatEvent.off('connected', handler as any);
          resolve();
        };
        chatEvent.on('connected', handler as any);
      });
    },

    async setReplayTo(item: any) {
      this.curReplyTo = item;
    },

    setMessageInsertTarget(payload: {
      channelId: string;
      messageId: string;
      summary?: string;
      position?: 'before' | 'after';
      source?: 'menu' | 'drag';
    }) {
      const channelId = String(payload?.channelId || '').trim();
      const messageId = String(payload?.messageId || '').trim();
      if (!channelId || !messageId) {
        return;
      }
      // 拖动与菜单共用同一目标，最后一次操作生效；旧调用默认插到上方且持续生效。
      this.messageInsertTarget = {
        enabled: true,
        channelId,
        messageId,
        summary: String(payload?.summary || '').trim(),
        position: payload?.position === 'after' ? 'after' : 'before',
        source: payload?.source === 'drag' ? 'drag' : 'menu',
      };
    },

    clearMessageInsertTarget(channelId?: string) {
      const targetChannelId = String(channelId || '').trim();
      if (targetChannelId && this.messageInsertTarget.channelId && this.messageInsertTarget.channelId !== targetChannelId) {
        return;
      }
      this.messageInsertTarget = {
        enabled: false,
        channelId: '',
        messageId: '',
        summary: '',
        position: 'before',
        source: 'menu',
      };
    },

    isMessageInsertTarget(channelId?: string, messageId?: string) {
      if (!this.messageInsertTarget.enabled) {
        return false;
      }
      return this.messageInsertTarget.channelId === String(channelId || '').trim()
        && this.messageInsertTarget.messageId === String(messageId || '').trim();
    },

    async sendAPI<T = any>(api: string, data: object, options?: { timeoutMs?: number }): Promise<T> {
      const doSend = () => {
        const echo = nanoid();
        return new Promise((resolve, reject) => {
          if (!this.subject) {
            reject(new Error('ws not connected'));
            return;
          }
          const rawTimeout = options?.timeoutMs;
          const timeoutMs = rawTimeout === undefined
            ? WS_DEFAULT_API_TIMEOUT_MS
            : (Number.isFinite(rawTimeout) ? Math.max(0, Number(rawTimeout)) : WS_DEFAULT_API_TIMEOUT_MS);
          let timeoutTimer: ReturnType<typeof setTimeout> | null = null;
          const cleanupTimeout = () => {
            if (timeoutTimer) {
              clearTimeout(timeoutTimer);
              timeoutTimer = null;
            }
          };
          apiMap.set(echo, {
            resolve: (resp: any) => {
              cleanupTimeout();
              resolve(resp);
            },
            reject: (reason?: any) => {
              cleanupTimeout();
              reject(reason);
            },
          });
          if (timeoutMs > 0) {
            timeoutTimer = setTimeout(() => {
              const pending = apiMap.get(echo);
              if (!pending) {
                return;
              }
              apiMap.delete(echo);
              pending.reject(new Error(`${api} timeout`));
            }, timeoutMs);
          }
          this.subject.next({ api, data, echo });
        });
      };
      const run = shouldBypassApiScheduling(api)
        ? doSend()
        : (isBotRelatedApi(api) ? enqueueBotApi(doSend) : enqueueNormalApi(doSend));
      return run.then((resp: any) => {
        if (resp?.err) {
          const error = new Error(resp.err);
          (error as any).response = resp;
          throw error;
        }
        return resp;
      });
    },

    async send(channelId: string, content: string) {
      let msg: APIMessage = {
        // api: 'message.create',
        channel_id: channelId,
        content: content
      }
      this.subject?.next(msg);
    },

    setInitialChannelPreference(preference: { worldId: string; channelId: string } | null) {
      const worldId = String(preference?.worldId || '').trim();
      const channelId = String(preference?.channelId || '').trim();
      initialChannelPreference = worldId && channelId ? { worldId, channelId } : null;
    },

    setCurrentWorld(worldId: string) {
      if (!worldId || this.currentWorldId === worldId) return;
      this.currentWorldId = worldId;
      writeScopedLocalStorage('currentWorldId', worldId);
    },

    async initWorlds() {
      if (this.observerMode) {
        if (!this.currentWorldId && this.observerWorldId) {
          this.setCurrentWorld(this.observerWorldId);
        }
        return;
      }
      const userId = useUserStore().info.id;
      if (!this.joinedWorldIds.length) {
        if (!worldInit || worldInit.userId !== userId) {
          const pending = this.refreshJoinedWorldState().finally(() => {
            if (worldInit?.pending === pending) worldInit = null;
          });
          worldInit = { userId, pending };
        }
        try {
          await worldInit.pending;
        } catch (err) {
          console.warn('initWorlds failed', err);
          return;
        }
      }
      if (this.observerMode || useUserStore().info.id !== userId) return;
      const current = this.currentWorldId;
      if (current && (this.joinedWorldIds.includes(current) || this.archivedWorldIds.includes(current))) return;
      const stored = readScopedLocalStorage('currentWorldId');
      if (stored && this.joinedWorldIds.includes(stored)) {
        this.currentWorldId = stored;
      } else if (current) {
        this.currentWorldId = '';
        writeScopedLocalStorage('currentWorldId', '');
      }
    },

    setJoinedWorldItems(items: ChatState['myWorldCache']['owned']) {
      this.joinedWorldRequest++;
      this.joinedWorldIds = items.map(item => item.world.id);
      const userId = useUserStore().info.id;
      this.myWorldCache = {
        owned: items.filter(item => item.world.ownerId === userId),
        joined: items.filter(item => item.world.ownerId !== userId),
      };
    },

    async refreshJoinedWorldState() {
      const request = ++this.joinedWorldRequest;
      const userId = useUserStore().info.id;
      const joinedAtStart = new Set(this.joinedWorldIds);
      const pageSize = 50;
      let page = 1;
      let total = 0;
      const aggregatedItems: any[] = [];
      const seenWorldIds = new Set<string>();

      while (true) {
        const resp = await api.get('/api/v1/worlds', {
          params: { joined: true, page, pageSize },
        });
        const data = resp.data;
        if (request !== this.joinedWorldRequest || userId !== useUserStore().info.id) return;
        const items = Array.isArray(data?.items) ? data.items : [];
        const nextTotal = typeof data?.total === 'number' && data.total >= 0 ? data.total : items.length;
        const nextPageSize = typeof data?.pageSize === 'number' && data.pageSize > 0 ? data.pageSize : pageSize;
        total = nextTotal;

        if (Array.isArray(data?.archivedWorldIds)) this.archivedWorldIds = data.archivedWorldIds;
        if (Array.isArray(data?.favoriteWorldIds)) {
          this.favoriteWorldIds = data.favoriteWorldIds;
          this.persistFavoriteWorlds();
        }

        for (const item of items) {
          const worldId = item?.world?.id;
          if (!worldId || seenWorldIds.has(worldId)) {
            continue;
          }
          seenWorldIds.add(worldId);
          aggregatedItems.push(item);
          this.worldMap[worldId] = item.world;
        }

        if (!items.length || aggregatedItems.length >= total || page * nextPageSize >= total) {
          break;
        }
        page += 1;
      }

      // Preserve joins and leaves completed while the world list was in flight.
      const joinedNow = new Set(this.joinedWorldIds);
      const currentItems = aggregatedItems.filter(
        item => !joinedAtStart.has(item.world.id) || joinedNow.has(item.world.id),
      );
      for (const worldId of joinedNow) {
        if (!joinedAtStart.has(worldId) && !seenWorldIds.has(worldId) && this.worldMap[worldId]) {
          currentItems.push({ world: this.worldMap[worldId] });
        }
      }
      this.setJoinedWorldItems(currentItems);

      return {
        items: currentItems,
        total: currentItems.length,
        page: 1,
        pageSize,
      };
    },

    async ensureWorldReady() {
      if (this.observerMode) {
        if (this.observerWorldId && this.currentWorldId !== this.observerWorldId) {
          this.setCurrentWorld(this.observerWorldId);
        }
        return !!this.currentWorldId;
      }
      await this.initWorlds();
      return !!this.currentWorldId;
    },

    async worldList(params: { page: number; pageSize: number; joined: boolean; keyword?: string; archived?: boolean; includeArchived?: boolean; visibility?: string }) {
      const resp = await api.get('/api/v1/worlds', { params });
      return resp.data;
    },

    // Only commit a page after the lobby has accepted its request sequence.
    applyWorldPage(data: NonNullable<ChatState['worldListCache']> & { favoriteWorldIds?: string[]; archivedWorldIds?: string[] }, mode: ChatState['worldLobbyMode'], keyword: string) {
      for (const item of data.items) {
        if (item?.world?.id) this.worldMap[item.world.id] = item.world;
      }
      if (Array.isArray(data.favoriteWorldIds)) {
        this.favoriteWorldIds = data.favoriteWorldIds;
        this.persistFavoriteWorlds();
      }
      if (Array.isArray(data.archivedWorldIds)) this.archivedWorldIds = data.archivedWorldIds;
      if (mode === 'archive') {
        this.archivedWorldCache = data;
      } else if (mode === 'explore') {
        this.exploreWorldCache = data;
      } else {
        this.worldListCache = data;
        if (!keyword && data.page === 1 && data.items.length === data.total) {
          this.setJoinedWorldItems(data.items);
        } else {
          // A filtered or paginated result proves membership only for its own rows.
          for (const { world } of data.items) {
            if (!this.joinedWorldIds.includes(world.id)) this.joinedWorldIds.push(world.id);
          }
          if (!keyword && data.page === 1) {
            void this.refreshJoinedWorldState().catch(() => console.warn('刷新已加入世界失败'));
          }
        }
      }
    },

    async createWorld(payload: {
      name: string;
      description?: string;
      visibility?: string;
      avatar?: string;
      coverAttachmentId?: string;
      channelDefaultDiceMode?: 'builtin' | 'bot' | 'disabled';
      channelDefaultBotIds?: string[];
      channelDefaultBotId?: string;
      channelDefaultEventBotIds?: string[];
    }) {
      const resp = await api.post('/api/v1/worlds', payload);
      const worldId = resp.data.world?.id;
      if (worldId) {
        await this.initWorlds();
        this.worldMap[worldId] = resp.data.world;
        if (!this.joinedWorldIds.includes(worldId)) {
          this.joinedWorldIds.push(worldId);
        }
        this.setCurrentWorld(worldId);
        await this.channelList(worldId, true);
      }
      return resp.data;
    },

    persistFavoriteWorlds() {
      if (typeof window === 'undefined') return;
      writeScopedLocalStorage('favoriteWorldIds', JSON.stringify(this.favoriteWorldIds));
    },

    async fetchFavoriteWorlds() {
      const resp = await api.get('/api/v1/worlds/favorites');
      const ids: string[] = resp.data?.worldIds || [];
      this.favoriteWorldIds = ids;
      this.persistFavoriteWorlds();
      return ids;
    },

	    async toggleWorldFavorite(worldId: string) {
      if (!worldId) return;
      const willFavorite = !this.favoriteWorldIds.includes(worldId);
      const resp = await api.post('/api/v1/worlds/' + worldId + '/favorite', { favorite: willFavorite });
      const ids: string[] = resp.data?.worldIds || [];
      this.favoriteWorldIds = ids;
      this.persistFavoriteWorlds();
	      return ids;
	    },

	    async archiveWorld(worldId: string) {
	      const resp = await api.post(`/api/v1/worlds/${worldId}/archive`, {});
	      if (!this.archivedWorldIds.includes(worldId)) {
	        this.archivedWorldIds.push(worldId);
	      }
	      this.joinedWorldIds = this.joinedWorldIds.filter(id => id !== worldId);
	      return resp.data;
	    },

	    async restoreArchivedWorld(worldId: string) {
	      const resp = await api.delete(`/api/v1/worlds/${worldId}/archive`);
	      this.archivedWorldIds = this.archivedWorldIds.filter(id => id !== worldId);
	      await this.refreshJoinedWorldState();
	      return resp.data;
	    },

    isWorldFavorited(worldId: string) {
      return this.favoriteWorldIds.includes(worldId);
    },

    async joinWorld(worldId: string, options?: { autoSwitch?: boolean; connectionTimeoutMs?: number }) {
      await api.post(`/api/v1/worlds/${worldId}/join`, {});
      if (!this.joinedWorldIds.includes(worldId)) {
        this.joinedWorldIds.push(worldId);
      }
      this.setCurrentWorld(worldId);
      await this.channelList(worldId, true, { autoSwitch: options?.autoSwitch, connectionTimeoutMs: options?.connectionTimeoutMs ?? 10000 });
    },

    async leaveWorld(worldId: string) {
      await api.post(`/api/v1/worlds/${worldId}/leave`, {});
      this.joinedWorldIds = this.joinedWorldIds.filter(id => id !== worldId);
      if (this.currentWorldId === worldId) {
        this.currentWorldId = this.joinedWorldIds[0] || '';
        writeScopedLocalStorage('currentWorldId', this.currentWorldId);
      }
      delete this.channelTreeByWorld[worldId];
    },

    async worldDetail(worldId: string, options?: { force?: boolean }) {
      if (!worldId) return null;
      if (!options?.force && this.worldDetailMap[worldId]) {
        return this.worldDetailMap[worldId];
      }
      try {
        if (this.observerMode && this.observerSlug) {
          const resp = await api.get(`/api/v1/public/ob/${encodeURIComponent(this.observerSlug)}`);
          const resolvedWorldId = typeof resp?.data?.worldId === 'string' ? resp.data.worldId.trim() : '';
          if (resolvedWorldId && resolvedWorldId !== worldId) {
            return null;
          }
          const detail = {
            world: resp?.data?.world || { id: worldId },
            isMember: false,
            memberRole: 'spectator',
            memberCount: 0,
          };
          this.worldDetailMap[worldId] = detail;
          if (detail.world) {
            this.worldMap[worldId] = {
              ...(this.worldMap[worldId] || {}),
              ...detail.world,
              id: worldId,
            };
          }
          const resolvedChannelId = typeof resp?.data?.channelId === 'string' ? resp.data.channelId.trim() : '';
          if (!this.observerChannelId) {
            const cachedChannelId = readObserverSessionChannel(this.observerSlug, worldId);
            this.observerChannelId = cachedChannelId || resolvedChannelId;
          }
          return detail;
        }
        const endpoint = this.observerMode ? `/api/v1/public/worlds/${worldId}` : `/api/v1/worlds/${worldId}`;
        const resp = await api.get(endpoint);
        this.worldDetailMap[worldId] = resp.data;
        if (resp.data.world) {
          this.worldMap[worldId] = resp.data.world;
        }
        return resp.data;
      } catch (error) {
        if (this.observerMode) {
          console.warn('[observer] world detail failed', error);
          return null;
        }
        throw error;
      }
    },

    async worldUpdate(worldId: string, payload: {
      name?: string;
      description?: string;
      visibility?: string;
      avatar?: string;
      enforceMembership?: boolean;
      messageSortBasis?: 'inherit' | 'typing_start' | 'send_time';
      allowAdminEditMessages?: boolean;
      allowMemberAccessLogLayout?: boolean;
      exportRespectMessageVisibility?: boolean;
      allowMemberExportMessages?: boolean;
      allowManageOtherUserChannelIdentities?: boolean;
      allowMemberEditKeywords?: boolean;
      strictWhisperPrivacy?: boolean;
      channelDefaultDiceMode?: 'builtin' | 'bot' | 'disabled';
      channelDefaultBotIds?: string[];
      channelDefaultBotId?: string;
      channelDefaultEventBotIds?: string[];
      characterCardBadgeTemplate?: string;
      cursorTheme?: import('@/services/cursor/cursorTypes').CursorThemeConfig;
      actionRibbonLayout?: import('@/features/action-ribbon-layout/actionRibbonLayout').WorldActionRibbonLayout;
      stickyNoteDefaultAppearance?: unknown;
      coverAttachmentId?: string;
    }) {
      const resp = await api.patch(`/api/v1/worlds/${worldId}`, payload);
      if (resp.data?.world) {
        this.worldMap[worldId] = resp.data.world;
        this.worldDetailMap[worldId] = resp.data;
      }
      return resp.data;
    },

    async worldTheaterPresentationTemplateSet(worldId: string, template: WorldTheaterPresentationTemplate) {
      const resp = await api.put(`/api/v1/worlds/${worldId}/theater-presentation-template`, template);
      if (resp.data?.world) {
        this.worldMap[worldId] = resp.data.world;
        this.worldDetailMap[worldId] = {
          ...(this.worldDetailMap[worldId] || {}),
          world: resp.data.world,
        };
      }
      return resp.data;
    },

    async worldDelete(worldId: string) {
      const resp = await api.delete(`/api/v1/worlds/${worldId}`);
      delete this.worldMap[worldId];
      delete this.worldDetailMap[worldId];
      delete this.worldSectionCache[worldId];
      this.joinedWorldIds = this.joinedWorldIds.filter(id => id !== worldId);
      if (this.currentWorldId === worldId) {
        this.currentWorldId = this.joinedWorldIds[0] || '';
      }
      return resp.data;
    },

    async worldAckEditNotice(worldId: string) {
      const resp = await api.post(`/api/v1/worlds/${worldId}/ack-edit-notice`);
      if (this.worldDetailMap[worldId]) {
        this.worldDetailMap[worldId].editNoticeAcked = true;
      }
      return resp.data;
    },

    async worldAckManageIdentityNotice(worldId: string) {
      const resp = await api.post(`/api/v1/worlds/${worldId}/ack-manage-identity-notice`);
      if (this.worldDetailMap[worldId]) {
        this.worldDetailMap[worldId].manageIdentityNoticeAcked = true;
      }
      return resp.data;
    },

    async worldObserverLinkGet(worldId: string) {
      if (!worldId) throw new Error('world id required');
      const resp = await api.get(`/api/v1/worlds/${worldId}/observer-link`);
      return resp.data;
    },

    async worldObserverLinkUpdate(worldId: string, payload: { slug?: string; enabled: boolean }) {
      if (!worldId) throw new Error('world id required');
      const resp = await api.put(`/api/v1/worlds/${worldId}/observer-link`, payload);
      if (resp.data?.world) {
        this.worldMap[worldId] = resp.data.world;
        if (this.worldDetailMap[worldId]) {
          this.worldDetailMap[worldId] = {
            ...this.worldDetailMap[worldId],
            world: resp.data.world,
          };
        }
      }
      return resp.data;
    },

    async resolveObserverLink(slug: string) {
      const normalizedSlug = typeof slug === 'string' ? slug.trim() : '';
      if (!normalizedSlug) throw new Error('slug required');
      const resp = await api.get(`/api/v1/public/ob/${encodeURIComponent(normalizedSlug)}`);
      return resp.data;
    },

    async createWorldInvite(worldId: string, payload: { ttlMinutes?: number; maxUse?: number; memo?: string }) {
      if (!worldId) throw new Error('world id required');
      const resp = await api.post(`/api/v1/worlds/${worldId}/invites`, payload);
      return resp.data;
    },

    async worldMemberList(worldId: string, params?: { page?: number; pageSize?: number; keyword?: string }) {
      const resp = await api.get(`/api/v1/worlds/${worldId}/members`, { params });
      return resp.data;
    },

    async worldMessageStatsOverview(worldId: string, params?: WorldMessageStatsQuery) {
      const resp = await api.get<WorldMessageStatsOverview>(`/api/v1/worlds/${encodeURIComponent(worldId)}/stats/overview`, { params });
      return resp.data;
    },

    async worldMessageStatsByChannel(worldId: string, params?: WorldMessageStatsQuery) {
      const resp = await api.get<WorldMessageStatsByChannel>(`/api/v1/worlds/${encodeURIComponent(worldId)}/stats/by-channel`, { params });
      return resp.data;
    },

    async worldMessageStatsTimeline(worldId: string, params?: WorldMessageStatsQuery) {
      const resp = await api.get<WorldMessageStatsTimeline>(`/api/v1/worlds/${encodeURIComponent(worldId)}/stats/timeline`, { params });
      return resp.data;
    },

    async worldMemberSetRole(worldId: string, userId: string, role: string) {
      const resp = await api.post(`/api/v1/worlds/${worldId}/members/${userId}/role`, { role });
      return resp.data;
    },

    async worldMemberRemove(worldId: string, userId: string) {
      const resp = await api.delete(`/api/v1/worlds/${worldId}/members/${userId}`);
      return resp.data;
    },

    async worldTransferOwner(worldId: string, targetUserId: string) {
      const resp = await api.post(`/api/v1/worlds/${worldId}/transfer-owner`, { targetUserId });
      if (resp.data?.world?.id) {
        this.worldMap[worldId] = resp.data.world;
      }
      delete this.worldDetailMap[worldId];
      return resp.data;
    },

    async consumeWorldInvite(slug: string) {
      const resp = await api.post(`/api/v1/worlds/invites/${slug}/consume`, {});
      const worldId = resp.data?.world?.id;
      if (worldId) {
        this.worldMap[worldId] = resp.data.world;
        if (!this.joinedWorldIds.includes(worldId)) {
          this.joinedWorldIds.push(worldId);
        }
        this.setCurrentWorld(worldId);
        this.lastConsumedWorldInvite = { slug, worldId };
      }
      return resp.data;
    },

    async loadWorldSections(worldId: string, sections: string[] = ['channels']) {
      const resp = await api.get(`/api/v1/worlds/${worldId}/sections`, { params: { sections: sections.join(',') } });
      const key = `${worldId}-${sections.sort().join(',')}`;
      this.worldSectionCache[key] = resp.data;
      if (resp.data.channels) {
        this.applyChannelTree(worldId, resp.data.channels);
      }
      return resp.data;
    },

    applyChannelTree(worldId: string, channels: Channel[]) {
      const previousTree = (this.channelTreeByWorld?.[worldId] || []) as SChannel[];
      const normalizedChannels = mergeCharacterApiRuntimeStateIntoChannels(
        channels as SChannel[],
        previousTree,
      );
      const groupedData = groupBy(normalizedChannels, 'parentId');
      const buildTree = (parentId: string): any => {
        const children = groupedData[parentId] || [];
        return children.map((child: Channel) => ({
          ...child,
          children: buildTree(child.id),
        }));
      };
      const tree = buildTree('');
      this.channelTreeByWorld = {
        ...this.channelTreeByWorld,
        [worldId]: tree,
      };
      this.channelTreeReady = {
        ...this.channelTreeReady,
        [worldId]: true,
      };
      if (this.currentWorldId === worldId) {
        this.channelTree = tree;
      }
      this.ensureChannelCollapseState(tree as SChannel[]);
      return tree;
    },

    async switchWorld(worldId: string, options?: { force?: boolean; autoSwitch?: boolean; connectionTimeoutMs?: number }) {
      if (!worldId) {
        return;
      }
      if (this.observerMode) {
        this.enableObserverMode(worldId, this.observerChannelId);
        await this.initObserverSession();
        return;
      }
      const connectionTimeoutMs = options?.connectionTimeoutMs ?? 10000;
      await this.ensureConnectionReady({ timeoutMs: connectionTimeoutMs });
      if (!this.joinedWorldIds.includes(worldId) && !this.archivedWorldIds.includes(worldId)) {
        await this.joinWorld(worldId, { autoSwitch: false, connectionTimeoutMs });
      } else {
        this.setCurrentWorld(worldId);
        await this.channelList(worldId, options?.force ?? true, { autoSwitch: false, connectionTimeoutMs });
      }
      if (this.currentWorldId !== worldId) return;
      const currentChannelId = this.curChannel?.id ? String(this.curChannel.id).trim() : '';
      if (currentChannelId && !findChannelByIdFromTree(this.channelTree, currentChannelId)) {
        this.clearCurrentChannelContext('switchWorld:currentChannelNotInTargetTree');
      }
      if (options?.autoSwitch !== false) {
        const targetChannelId = resolvePreferredChannelForWorld({
          worldId,
          tree: this.channelTree,
          defaultChannelId: this.worldMap[worldId]?.defaultChannelId,
          lastChannelByWorld: this._lastChannelByWorld,
          fallbackLastChannel: this._lastChannel,
        });
        if (targetChannelId) {
          await this.channelSwitchTo(targetChannelId);
        }
      }
    },

    async channelCreate(data: any) {
      const user = useUserStore();
      if (!canCreateChannelSession({
        token: user.token,
        isObserver: this.isObserver,
        observerMode: this.observerMode,
        observerWorldId: this.observerWorldId,
      })) {
        throw new Error('guest readonly');
      }
      const targetWorldId = data.worldId || this.currentWorldId;
      if (!targetWorldId) {
        throw new Error('worldId 缺失，无法创建频道');
      }
      const payload = {
        ...data,
        worldId: targetWorldId,
        world_id: targetWorldId, // 兼容旧字段
      };
      const resp = await this.sendAPI('channel.create', payload) as APIChannelCreateResp;
      if (resp?.err) {
        throw new Error(resp.err || '创建频道失败');
      }
      await this.channelList(targetWorldId, true);
      return resp;
    },

    async channelCopy(channelId: string, payload: ChannelCopyPayload) {
      if (!channelId) {
        throw new Error('缺少频道ID');
      }
      const resp = await api.post(`api/v1/channels/${channelId}/copy`, payload);
      return resp.data as ChannelCopyResponse;
    },

    async channelPrivateCreate(userId: string) {
      const resp = await this.sendAPI('channel.private.create', { 'user_id': userId });
      console.log('channel.private.create', resp);
      return resp.data;
    },

    setChannelUnreadCount(channelId: string, count: number) {
      if (!channelId) {
        return;
      }
      if (this.unreadCountMap[channelId] === count && channelId in this.unreadCountMap) {
        return;
      }
      this.unreadCountMap = {
        ...this.unreadCountMap,
        [channelId]: count,
      };
    },

    setChannelMentionState(channelId: string, mentioned: boolean) {
      if (!channelId) {
        return;
      }
      const normalized = mentioned === true;
      if (this.channelMentionMap[channelId] === normalized && channelId in this.channelMentionMap) {
        return;
      }
      this.channelMentionMap = {
        ...this.channelMentionMap,
        [channelId]: normalized,
      };
    },

    async channelSwitchTo(id: string) {
      const guard = checkChannelSwitchGuard(id, this.curChannel?.id);
      if (guard.action !== 'allow') {
        channelSwitchEpoch += 1;
        if (guard.action === 'reload') {
          console.warn('[channel-switch-guard] rapid toggling detected, reload skipped to preserve draft', guard.ids || []);
        } else {
          console.warn('[channel-switch-guard] rapid toggling detected, blocking', guard.ids || []);
        }
        return true;
      }
      const previousChannelId = this.curChannel?.id || '';
      const switchEpoch = ++channelSwitchEpoch;
      const isStale = () => switchEpoch !== channelSwitchEpoch;
      console.info('[channel-load] switch-start', {
        channelId: id,
        previousChannelId,
        switchEpoch,
        ts: Date.now(),
      });

      let nextChannel: SChannel | null = findChannelByIdFromTree(this.channelTree, id);

      let isFromArchive = false;

      if (!nextChannel) {
        nextChannel = this.channelTreePrivate.find(c => c.id === id) || null;
      }

      // 如果本地找不到（可能是归档频道），尝试从 API 获取
      if (!nextChannel) {
        if (this.observerMode) {
          console.warn('[observer] channel not found in public list');
          return;
        }
        try {
          const channelResp = await this.channelInfoGet(id);
          if (isStale()) {
            return true;
          }
          // 确保返回的频道有有效的 id
          if (channelResp?.item && channelResp.item.id && !isDeletedChannelForAccess(channelResp.item)) {
            nextChannel = channelResp.item as SChannel;
            // 标记为从归档获取的频道
            if ((nextChannel as any).status === 'archived') {
              isFromArchive = true;
            }
          }
        } catch (error) {
          console.warn('获取频道信息失败', error);
        }
      }

      if (!nextChannel) {
        alert('频道不存在');
        return false;
      }
      if (isDeletedChannelForAccess(nextChannel)) {
        alert('频道已被解散');
        return false;
      }

      // 如果切换到的不是归档频道，清除之前的临时归档频道
      if (!isFromArchive) {
        this.temporaryArchivedChannel = null;
      } else {
        // 保存为临时归档频道，以便在侧边栏显示
        this.temporaryArchivedChannel = nextChannel as SChannel;
      }

      this.cancelEditing();

      let oldChannel = this.curChannel;
      this.curChannel = nextChannel;
      const syncCharacterCapabilityFromEnter = (payload: any) => {
        const enabled = payload?.character_api_enabled === true;
        const reason = typeof payload?.character_api_reason === 'string'
          ? payload.character_api_reason.trim()
          : '';
        this.patchChannelAttributes(id, {
          characterApiEnabled: enabled,
          characterApiReason: enabled ? '' : reason,
        });
      };
      if (this.observerMode) {
        try {
          const resp = await this.sendAPI('channel.enter', { 'channel_id': id });
          if (isStale()) {
            return true;
          }
          if (!resp.data?.member) {
            this.curChannel = oldChannel;
            return false;
          }
          this.curMember = resp.data.member;
          syncCharacterCapabilityFromEnter(resp.data);
          this.curChannelUsers = [];
          this.whisperTargets = [];
          this.observerChannelId = id;
          writeObserverSessionChannel(this.observerSlug, this.observerWorldId || this.currentWorldId, id);
          persistLastChannelForWorld(this.observerWorldId || this.currentWorldId, id);
          this.setIcMode(this.resolveChannelSessionRestoreMode(id).mode, id, undefined, { persist: false });
          this.setChannelUnreadCount(id, 0);
          if (isStale()) {
            return true;
          }
          chatEvent.emit('channel-switch-to', createChannelSwitchEvent(id, previousChannelId) as any);
          return true;
        } catch (error) {
          console.warn('[observer] channel.enter failed', error);
          if (isStale()) {
            return true;
          }
          this.curChannel = oldChannel;
          return false;
        }
      }
      const { roleIds: filterRoleIds, includeRoleless } = normalizeRoleFilterIds(this.filterState.roleIds);
      const enterPayload: Record<string, any> = {
        channel_id: id,
        include_archived: this.filterState.showArchived,
        ic_filter: this.filterState.icFilter,
      };
      if (filterRoleIds.length > 0 || includeRoleless) {
        enterPayload.role_ids = filterRoleIds;
        enterPayload.include_roleless = includeRoleless;
      }
      const resp = await this.sendAPI('channel.enter', enterPayload);
      if (isStale()) {
        return true;
      }
      // console.log('switch', resp, this.curChannel);

      if (!resp.data?.member) {
        if (isStale()) {
          return true;
        }
        this.curChannel = oldChannel;
        return false;
      }

      this.curMember = resp.data.member;
      syncCharacterCapabilityFromEnter(resp.data);

      // 保存第一条未读消息信息（在标记已读之前）
      const firstUnreadMsgId = resp.data.first_unread_message_id;
      const firstUnreadMsgTime = resp.data.first_unread_msg_time;
      if (firstUnreadMsgId) {
        this.firstUnreadInfo = {
          channelId: id,
          messageId: firstUnreadMsgId,
          messageTime: firstUnreadMsgTime || 0,
        };
      } else {
        this.firstUnreadInfo = null;
      }

      // 讨论区只在分屏中打开，不作为世界的“上次所在频道”。
      if (!nextChannel.discussionParentId) {
        persistLastChannelForWorld(this.currentWorldId, id);
      }
      this.setIcMode(this.resolveChannelSessionRestoreMode(id).mode, id, undefined, { persist: false });
      this.setChannelUnreadCount(id, 0);
      this.setChannelMentionState(id, false);
      this.curChannelUsers = [];
      this.whisperTargets = [];

      if (isStale()) {
        return true;
      }
      console.info('[channel-load] channel-entered', {
        channelId: id,
        switchEpoch,
        ts: Date.now(),
      });
      chatEvent.emit('channel-switch-to', createChannelSwitchEvent(id, previousChannelId) as any);

      const postEnterChannelId = id;
      void (async () => {
        console.info('[channel-load] post-enter-tasks-start', {
          channelId: postEnterChannelId,
          switchEpoch,
          ts: Date.now(),
        });
        let identitiesLoaded = false;
        try {
          await this.loadChannelIdentities(postEnterChannelId);
          identitiesLoaded = true;
        } catch (error) {
          console.warn('loadChannelIdentities failed', error);
        }
        if (isStale()) {
          return;
        }
        if (identitiesLoaded) {
          try {
            // 确保默认场外角色存在
            await this.ensureDefaultOocRole(postEnterChannelId);
          } catch (error) {
            console.warn('ensureDefaultOocRole failed', error);
          }
        }
        if (isStale()) {
          return;
        }
        try {
          const resp2 = await this.sendAPI('channel.member.list.online', { 'channel_id': postEnterChannelId });
          if (isStale()) {
            return;
          }
          this.curChannelUsers = resp2.data.data;
        } catch (error) {
          console.warn('channel.member.list.online failed', error);
        }
        if (isStale()) {
          return;
        }
        try {
          await this.ensureChannelPermissionCache(postEnterChannelId);
        } catch (error) {
          console.warn('ensureChannelPermissionCache failed', error);
        }
        console.info('[channel-load] post-enter-tasks-finish', {
          channelId: postEnterChannelId,
          switchEpoch,
          ts: Date.now(),
        });
      })();

      // 设置网页标题为频道名字，并检查是否需要清除未读通知
      import('./utils').then(({ setChannelTitle, clearUnreadTitleNotification }) => {
        if (this.curChannel?.id !== id) {
          return;
        }
        setChannelTitle(nextChannel?.name || '');
        // 检查是否所有未读都已清零，如果是，清除标题通知
        const totalUnread = Object.values(this.unreadCountMap).reduce((sum, count) => sum + (count || 0), 0);
        if (totalUnread === 0) {
          clearUnreadTitleNotification();
        }
      });

      if (isStale()) {
        return true;
      }
      this.channelList(this.currentWorldId);
      return true;
    },

    resolveStoredChannelIcOocMode(channelId: string, targetUserId?: string | null): StoredChannelIcOocMode {
      const scopeKey = this.resolveChannelIdentityScopeKey(channelId, targetUserId);
      if (!scopeKey) {
        return 'ic';
      }
      return readChannelIcOocModeFromStorage(scopeKey);
    },

    setChannelSessionRestoreFilterOverride(filter: 'all' | 'ic' | 'ooc') {
      this.channelSessionRestoreFilterOverride = filter === 'ic' || filter === 'ooc' ? filter : 'all';
    },

    resolveChannelSessionRestoreMode(channelId: string, targetUserId?: string | null) {
      const scopeKey = this.resolveChannelIdentityScopeKey(channelId, targetUserId);
      return resolveChannelSessionRestoreState({
        splitFilter: scopeKey === channelId ? this.channelSessionRestoreFilterOverride : 'all',
        storedMode: scopeKey ? readChannelIcOocModeFromStorage(scopeKey) : 'ic',
      });
    },

    restoreChannelIdentitySession(channelId: string, items: ChannelIdentity[], targetUserId?: string | null) {
      const scopeKey = this.resolveChannelIdentityScopeKey(channelId, targetUserId);
      const defaultItem = items.find(item => item.isDefault) || items[0];
      const restoreState = this.resolveChannelSessionRestoreMode(channelId, targetUserId);
      const currentActiveIdentityId = String(this.activeChannelIdentity[scopeKey] || '').trim();
      const hasCurrentActiveIdentity = (
        currentActiveIdentityId.length > 0
        && items.some((item) => item.id === currentActiveIdentityId)
      );
      if (!scopeKey) {
        this.setIcMode(restoreState.mode, channelId, targetUserId, { persist: restoreState.useStoredIdentity });
        return {
          mode: restoreState.mode,
          identityId: '',
          preferIdentityModeMapping: false,
        };
      }
      if (scopeKey !== channelId) {
        const savedActive = readChannelIdentityFromStorage(scopeKey);
        const activeId = hasCurrentActiveIdentity
          ? currentActiveIdentityId
          : (savedActive && items.some(item => item.id === savedActive)
            ? savedActive
            : (defaultItem?.id || ''));
        if (activeId) {
          this.setActiveIdentity(channelId, activeId, targetUserId);
        } else {
          this.activeChannelIdentity = {
            ...this.activeChannelIdentity,
            [scopeKey]: '',
          };
        }
        return {
          mode: 'ic' as const,
          identityId: activeId,
          preferIdentityModeMapping: false,
        };
      }
      const config = this.getChannelIcOocRoleConfig(channelId, targetUserId);
      const restored = resolveChannelRestorePreference({
        storedMode: restoreState.mode,
        currentIdentityId: hasCurrentActiveIdentity ? currentActiveIdentityId : '',
        storedIdentityId: restoreState.useStoredIdentity ? readChannelIdentityFromStorage(scopeKey) : '',
        defaultIdentityId: defaultItem?.id || '',
        icRoleId: config.icRoleId,
        oocRoleId: config.oocRoleId,
        preferStoredIdentity: false,
        validIdentityIds: items.map((item) => item.id),
      });
      if (restored.identityId) {
        this.setActiveIdentity(channelId, restored.identityId, targetUserId, {
          persist: restoreState.useStoredIdentity,
          syncIcOocFromRole: restoreState.useStoredIdentity,
        });
      } else {
        this.activeChannelIdentity = {
          ...this.activeChannelIdentity,
          [scopeKey]: '',
        };
      }
      if (!restored.preferIdentityModeMapping) {
        this.setIcMode(restored.mode, channelId, targetUserId, { persist: restoreState.useStoredIdentity });
      }
      return restored;
    },


    resolveChannelIdentityScopeKey(channelId?: string, targetUserId?: string | null) {
      return buildChannelIdentityScopeKey(channelId || '', targetUserId, useUserStore().info?.id);
    },

    getScopedChannelIdentities(channelId?: string, targetUserId?: string | null) {
      const scopeKey = this.resolveChannelIdentityScopeKey(channelId, targetUserId);
      if (!scopeKey) {
        return [] as ChannelIdentity[];
      }
      return this.channelIdentities[scopeKey] || [];
    },

    getScopedChannelIdentityFolders(channelId?: string, targetUserId?: string | null) {
      const scopeKey = this.resolveChannelIdentityScopeKey(channelId, targetUserId);
      if (!scopeKey) {
        return [] as ChannelIdentityFolder[];
      }
      return this.channelIdentityFolders[scopeKey] || [];
    },

    getScopedChannelIdentityFavorites(channelId?: string, targetUserId?: string | null) {
      const scopeKey = this.resolveChannelIdentityScopeKey(channelId, targetUserId);
      if (!scopeKey) {
        return [] as string[];
      }
      return this.channelIdentityFavorites[scopeKey] || [];
    },

    getScopedChannelIdentityMembership(channelId?: string, targetUserId?: string | null) {
      const scopeKey = this.resolveChannelIdentityScopeKey(channelId, targetUserId);
      if (!scopeKey) {
        return {} as Record<string, string[]>;
      }
      return this.channelIdentityMembership[scopeKey] || {};
    },

    getActiveIdentity(channelId?: string) {
      const targetId = channelId || this.curChannel?.id || '';
      if (!targetId) {
        return null;
      }
      const list = this.channelIdentities[targetId] || [];
      const activeId = this.activeChannelIdentity[targetId];
      const found = activeId ? list.find(item => item.id === activeId) : undefined;
      if (found) {
        return found;
      }
      return list.length > 0 ? list[0] : null;
    },

    getActiveIdentityId(channelId?: string) {
      return this.getActiveIdentity(channelId)?.id || '';
    },

    getIdentityVariants(channelId?: string, identityId?: string, targetUserId?: string | null) {
      const targetChannelId = channelId || this.curChannel?.id || '';
      const targetIdentityId = identityId || this.getActiveIdentityId(targetChannelId);
      if (!targetChannelId || !targetIdentityId) {
        return [] as ChannelIdentityVariant[];
      }
      const scopeKey = this.resolveChannelIdentityScopeKey(targetChannelId, targetUserId);
      return this.channelIdentityVariants[scopeKey]?.[targetIdentityId] || [];
    },

    getActiveIdentityVariantId(channelId?: string, identityId?: string) {
      const targetChannelId = channelId || this.curChannel?.id || '';
      const targetIdentityId = identityId || this.getActiveIdentityId(targetChannelId);
      if (!targetChannelId || !targetIdentityId) {
        return '';
      }
      return this.activeChannelIdentityVariant[targetChannelId]?.[targetIdentityId] || '';
    },

    getActiveIdentityVariant(channelId?: string, identityId?: string) {
      const targetChannelId = channelId || this.curChannel?.id || '';
      const targetIdentityId = identityId || this.getActiveIdentityId(targetChannelId);
      if (!targetChannelId || !targetIdentityId) {
        return null as ChannelIdentityVariant | null;
      }
      const items = this.getIdentityVariants(targetChannelId, targetIdentityId);
      const activeId = this.getActiveIdentityVariantId(targetChannelId, targetIdentityId);
      if (!items.length || !activeId) {
        return null;
      }
      return items.find(item => item.id === activeId) || null;
    },

    getIdentityLastSpokenAt(channelId?: string, identityId?: string) {
      const normalizedChannelId = String(channelId || '').trim();
      const normalizedIdentityId = String(identityId || '').trim();
      if (!normalizedChannelId || !normalizedIdentityId) {
        return 0;
      }
      return this.channelIdentityRecentSpokenAt?.[normalizedChannelId]?.[normalizedIdentityId] || 0;
    },

    recordIdentitySpoken(channelId: string, identityId: string, spokenAt?: number) {
      const normalizedChannelId = String(channelId || '').trim();
      const normalizedIdentityId = String(identityId || '').trim();
      if (!normalizedChannelId || !normalizedIdentityId) {
        return;
      }
      const resolvedAt = Number(spokenAt ?? Date.now());
      if (!Number.isFinite(resolvedAt) || resolvedAt <= 0) {
        return;
      }
      const perChannel = {
        ...(this.channelIdentityRecentSpokenAt[normalizedChannelId] || {}),
      };
      const current = perChannel[normalizedIdentityId] || 0;
      const next = Math.floor(resolvedAt);
      if (current >= next) {
        return;
      }
      perChannel[normalizedIdentityId] = next;
      this.channelIdentityRecentSpokenAt = {
        ...this.channelIdentityRecentSpokenAt,
        [normalizedChannelId]: perChannel,
      };
      persistIdentityRecentSpokenToStorage(this.channelIdentityRecentSpokenAt);
    },

    pruneIdentityRecentSpoken(channelId: string, validIdentityIds?: string[]) {
      const normalizedChannelId = String(channelId || '').trim();
      if (!normalizedChannelId) {
        return;
      }
      const current = this.channelIdentityRecentSpokenAt[normalizedChannelId];
      if (!current) {
        return;
      }
      const validSet = new Set(
        (Array.isArray(validIdentityIds) ? validIdentityIds : [])
          .map((id) => String(id || '').trim())
          .filter((id) => id.length > 0),
      );
      const nextEntries = Object.entries(current).filter(([identityId, spokenAt]) => {
        if (!validSet.size) {
          return false;
        }
        if (!validSet.has(identityId)) {
          return false;
        }
        const ts = Number(spokenAt);
        return Number.isFinite(ts) && ts > 0;
      });
      const nextMap = { ...this.channelIdentityRecentSpokenAt };
      if (!nextEntries.length) {
        delete nextMap[normalizedChannelId];
      } else {
        nextMap[normalizedChannelId] = Object.fromEntries(nextEntries);
      }
      this.channelIdentityRecentSpokenAt = nextMap;
      persistIdentityRecentSpokenToStorage(this.channelIdentityRecentSpokenAt);
    },

    setActiveIdentity(
      channelId: string,
      identityId: string,
      targetUserId?: string | null,
      options?: { persist?: boolean; syncIcOocFromRole?: boolean },
    ) {
      const scopeKey = this.resolveChannelIdentityScopeKey(channelId, targetUserId);
      if (!scopeKey) {
        return;
      }
      this.activeChannelIdentity = {
        ...this.activeChannelIdentity,
        [scopeKey]: identityId,
      };
      if (options?.persist !== false) {
        writeChannelIdentityToStorage(scopeKey, identityId || '');
      }
      // 反向自动切换：切换角色时检查是否需要切换场内外模式
      if (scopeKey === channelId && options?.syncIcOocFromRole !== false) {
        this.autoSwitchIcOocOnRoleChange(channelId, identityId, options?.persist !== false);
      }
      if (scopeKey === channelId) {
        const identity = (this.channelIdentities[scopeKey] || []).find(item => item.id === identityId);
        chatEvent.emit('channel-identity-updated', { channelId, identity } as any);
      }
    },

    setActiveIdentityVariant(
      channelId: string,
      identityId: string,
      variantId: string,
      targetUserId?: string | null,
      options?: { persist?: boolean },
    ) {
      const scopeKey = this.resolveChannelIdentityScopeKey(channelId, targetUserId);
      if (!scopeKey || !identityId) {
        return;
      }
      const perChannel = {
        ...(this.activeChannelIdentityVariant[scopeKey] || {}),
        [identityId]: variantId,
      };
      this.activeChannelIdentityVariant = {
        ...this.activeChannelIdentityVariant,
        [scopeKey]: perChannel,
      };
      if (options?.persist !== false) {
        writeChannelIdentityVariantToStorage(scopeKey, identityId, variantId || '');
      }
      if (scopeKey === channelId) {
        const identity = (this.channelIdentities[scopeKey] || []).find(item => item.id === identityId);
        chatEvent.emit('channel-identity-updated', { channelId, identity } as any);
      }
    },

    getIdentityIcOocMode(channelId: string, identityId: string, targetUserId?: string | null): 'ic' | 'ooc' | null {
      if (!channelId || !identityId) return null;
      const config = this.getChannelIcOocRoleConfig(channelId, targetUserId);
      const isIcRole = config.icRoleId === identityId;
      const isOocRole = config.oocRoleId === identityId;
      if (isIcRole && !isOocRole) return 'ic';
      if (isOocRole && !isIcRole) return 'ooc';

      const scopeKey = this.resolveChannelIdentityScopeKey(channelId, targetUserId);
      const identities = this.channelIdentities[scopeKey] || [];
      const targetIdentity = identities.find((identity) => identity.id === identityId);
      const activateMode = String(targetIdentity?.icOocOnActivate || '').trim().toLowerCase();
      if (activateMode === 'ic' || activateMode === 'ooc') {
        return activateMode;
      }
      if (targetIdentity && !targetIdentity.isTemporary) return 'ic';
      return null;
    },

    /**
     * 切换角色时的反向自动切换场内外
     * 唯一的频道场内外映射优先，否则使用角色自己的默认模式
     */
    autoSwitchIcOocOnRoleChange(channelId: string, newRoleId: string, persist = true) {
      const display = useDisplayStore();
      // 检查是否启用自动切换
      if (!display.settings.autoSwitchRoleOnIcOocToggle) {
        return;
      }
      const targetMode = this.getIdentityIcOocMode(channelId, newRoleId);

      if (targetMode && this.icMode !== targetMode) {
        this.setIcMode(targetMode, channelId, undefined, { persist });
      }
    },

    upsertChannelIdentity(identity: ChannelIdentity, targetUserId?: string | null) {
      const scopeKey = this.resolveChannelIdentityScopeKey(identity.channelId, targetUserId);
      const list = [...(this.channelIdentities[scopeKey] || [])];
      const idx = list.findIndex(item => item.id === identity.id);
      if (idx >= 0) {
        list.splice(idx, 1, identity);
      } else {
        list.push(identity);
      }
      list.sort((a, b) => a.sortOrder - b.sortOrder);
      this.channelIdentities = {
        ...this.channelIdentities,
        [scopeKey]: list,
      };
      this.pruneIdentityRecentSpoken(scopeKey, list.map(item => item.id));
      if (identity.isDefault || !this.activeChannelIdentity[scopeKey]) {
        this.setActiveIdentity(identity.channelId, identity.id, targetUserId);
      }
      if (identity.folderIds) {
        const membership = {
          ...(this.channelIdentityMembership[scopeKey] || {}),
          [identity.id]: [...identity.folderIds],
        };
        this.channelIdentityMembership = {
          ...this.channelIdentityMembership,
          [scopeKey]: membership,
        };
      }
      if (typeof window !== 'undefined') {
        window.dispatchEvent(new CustomEvent('sealchat:theater-appearance-invalidated', {
          detail: {
            channelId: identity.channelId,
            targetUserId: normalizeIdentityScopeUserId(targetUserId),
          },
        }));
      }
      chatEvent.emit('channel-identity-updated', { identity, channelId: identity.channelId });
    },

    removeChannelIdentity(channelId: string, identityId: string, targetUserId?: string | null) {
      const scopeKey = this.resolveChannelIdentityScopeKey(channelId, targetUserId);
      const list = (this.channelIdentities[scopeKey] || []).filter(item => item.id !== identityId);
      this.channelIdentities = {
        ...this.channelIdentities,
        [scopeKey]: list,
      };
      this.pruneIdentityRecentSpoken(scopeKey, list.map(item => item.id));
      const currentConfig = this.channelIcOocRoleConfig[scopeKey];
      if (currentConfig) {
        const nextConfig = this.sanitizeChannelIcOocRoleConfig(channelId, currentConfig, targetUserId);
        this.applyChannelIcOocRoleConfig(channelId, nextConfig, targetUserId);
      }
      if (this.activeChannelIdentity[scopeKey] === identityId) {
        const fallback = list.find(item => item.isDefault) || list[0];
        this.setActiveIdentity(channelId, fallback?.id || '', targetUserId);
      }
      if (this.channelIdentityMembership[scopeKey]) {
        const membership = { ...this.channelIdentityMembership[scopeKey] };
        delete membership[identityId];
        this.channelIdentityMembership = {
          ...this.channelIdentityMembership,
          [scopeKey]: membership,
        };
      }
      if (this.channelIdentityVariants[scopeKey]?.[identityId]) {
        const variants = { ...(this.channelIdentityVariants[scopeKey] || {}) };
        delete variants[identityId];
        this.channelIdentityVariants = {
          ...this.channelIdentityVariants,
          [scopeKey]: variants,
        };
      }
      if (this.activeChannelIdentityVariant[scopeKey]?.[identityId] !== undefined) {
        const activeVariants = { ...(this.activeChannelIdentityVariant[scopeKey] || {}) };
        delete activeVariants[identityId];
        this.activeChannelIdentityVariant = {
          ...this.activeChannelIdentityVariant,
          [scopeKey]: activeVariants,
        };
        writeChannelIdentityVariantToStorage(scopeKey, identityId, '');
      }
    },

    async loadChannelIdentities(channelId: string, force = false, targetUserId?: string | null) {
      const scopeKey = this.resolveChannelIdentityScopeKey(channelId, targetUserId);
      if (!scopeKey) {
        return [];
      }
      if (!force && this.channelIdentities[scopeKey]) {
        const items = this.channelIdentities[scopeKey];
        this.pruneIdentityRecentSpoken(scopeKey, items.map(item => item.id));
        if (!this.channelIdentityVariants[scopeKey]) {
          void this.loadChannelIdentityVariants(channelId, false, targetUserId);
        }
        this.restoreChannelIdentitySession(channelId, items, targetUserId);
        return items;
      }
      const existing = inFlightChannelIdentityLoads.get(scopeKey);
      if (existing) {
        return await existing;
      }
      const task = (async () => {
        const params: Record<string, string> = { channelId };
        if (normalizeIdentityScopeUserId(targetUserId)) {
          params.targetUserId = normalizeIdentityScopeUserId(targetUserId);
        }
        const resp = await api.get<{
          items: ChannelIdentity[];
          folders: ChannelIdentityFolder[];
          favorites: string[];
          membership: Record<string, string[]>;
          icOocConfig?: ChannelIcOocRoleConfig | null;
        }>('api/v1/channel-identities', { params });
        const membership = resp.data.membership || {};
        const items = (resp.data.items || []).slice().sort((a, b) => a.sortOrder - b.sortOrder);
        items.forEach(item => {
          item.folderIds = membership[item.id] ? [...membership[item.id]] : [];
        });
        this.channelIdentities = {
          ...this.channelIdentities,
          [scopeKey]: items,
        };
        this.channelIdentityFolders = {
          ...this.channelIdentityFolders,
          [scopeKey]: resp.data.folders || [],
        };
        this.channelIdentityFavorites = {
          ...this.channelIdentityFavorites,
          [scopeKey]: resp.data.favorites || [],
        };
        this.channelIdentityMembership = {
          ...this.channelIdentityMembership,
          [scopeKey]: membership,
        };
        this.channelIdentityLoadedAt = {
          ...this.channelIdentityLoadedAt,
          [scopeKey]: Date.now(),
        };
        this.applyChannelIcOocRoleConfig(channelId, resp.data.icOocConfig || EMPTY_CHANNEL_IC_OOC_ROLE_CONFIG, targetUserId);
        this.restoreChannelIdentitySession(channelId, items, targetUserId);
        this.pruneIdentityRecentSpoken(scopeKey, items.map(item => item.id));
        void this.loadChannelIdentityVariants(channelId, force, targetUserId);
        return items;
      })();
      inFlightChannelIdentityLoads.set(scopeKey, task);
      try {
        return await task;
      } finally {
        const inflight = inFlightChannelIdentityLoads.get(scopeKey);
        if (inflight === task) {
          inFlightChannelIdentityLoads.delete(scopeKey);
        }
      }
    },

    applyChannelIdentityVariants(channelId: string, items: ChannelIdentityVariant[], targetUserId?: string | null) {
      const scopeKey = this.resolveChannelIdentityScopeKey(channelId, targetUserId);
      const grouped: Record<string, ChannelIdentityVariant[]> = {};
      (items || []).forEach((item) => {
        if (!item?.identityId) {
          return;
        }
        const identityId = String(item.identityId);
        if (!grouped[identityId]) {
          grouped[identityId] = [];
        }
        grouped[identityId].push(item);
      });
      Object.keys(grouped).forEach((identityId) => {
        grouped[identityId] = grouped[identityId].slice().sort((a, b) => a.sortOrder - b.sortOrder);
      });
      this.channelIdentityVariants = {
        ...this.channelIdentityVariants,
        [scopeKey]: grouped,
      };
      const nextActive = { ...(this.activeChannelIdentityVariant[scopeKey] || {}) };
      const relatedIdentityIds = new Set<string>([
        ...Object.keys(nextActive),
        ...Object.keys(grouped),
        ...(this.channelIdentities[scopeKey] || []).map((item) => String(item?.id || '')).filter(Boolean),
      ]);
      relatedIdentityIds.forEach((identityId) => {
        const variants = grouped[identityId] || [];
        const stored = readChannelIdentityVariantFromStorage(scopeKey, identityId);
        const selected = variants.length > 0 && stored && variants.some(item => item.id === stored)
          ? stored
          : (
            variants.length > 0 && nextActive[identityId] && variants.some(item => item.id === nextActive[identityId])
              ? nextActive[identityId]
              : ''
          );
        nextActive[identityId] = selected || '';
        writeChannelIdentityVariantToStorage(scopeKey, identityId, nextActive[identityId] || '');
      });
      this.activeChannelIdentityVariant = {
        ...this.activeChannelIdentityVariant,
        [scopeKey]: nextActive,
      };
      this.channelIdentityVariantLoadedAt = {
        ...this.channelIdentityVariantLoadedAt,
        [scopeKey]: Date.now(),
      };
      return grouped;
    },

    async loadChannelIdentityVariants(channelId: string, force = false, targetUserId?: string | null) {
      const scopeKey = this.resolveChannelIdentityScopeKey(channelId, targetUserId);
      if (!scopeKey) {
        return {} as Record<string, ChannelIdentityVariant[]>;
      }
      if (!force && this.channelIdentityVariants[scopeKey]) {
        return this.channelIdentityVariants[scopeKey];
      }
      const existing = inFlightChannelIdentityVariantLoads.get(scopeKey);
      if (existing) {
        return await existing;
      }
      const task = (async () => {
        const params: Record<string, string> = { channelId };
        if (normalizeIdentityScopeUserId(targetUserId)) {
          params.targetUserId = normalizeIdentityScopeUserId(targetUserId);
        }
        const resp = await api.get<{ items: ChannelIdentityVariant[] }>('api/v1/channel-identity-variants', {
          params,
        });
        return this.applyChannelIdentityVariants(channelId, resp.data?.items || [], targetUserId);
      })();
      inFlightChannelIdentityVariantLoads.set(scopeKey, task);
      try {
        return await task;
      } finally {
        const inflight = inFlightChannelIdentityVariantLoads.get(scopeKey);
        if (inflight === task) {
          inFlightChannelIdentityVariantLoads.delete(scopeKey);
        }
      }
    },

    async refreshChannelIdentityScopeFromGateway(channelId: string, targetUserId?: string | null, _reason?: string) {
      const normalizedChannelId = String(channelId || '').trim();
      if (!normalizedChannelId) {
        return;
      }
      const normalizedTargetUserId = normalizeIdentityScopeUserId(targetUserId);
      const scopeKey = this.resolveChannelIdentityScopeKey(normalizedChannelId, normalizedTargetUserId);
      if (!scopeKey) {
        return;
      }
      const isCurrentChannel = this.curChannel?.id === normalizedChannelId;
      const hasScopeCache = Boolean(
        this.channelIdentities[scopeKey]
        || this.channelIdentityVariants[scopeKey]
        || this.channelIdentityFolders[scopeKey]
        || this.channelIdentityLoadedAt[scopeKey]
        || this.activeChannelIdentity[scopeKey] !== undefined
      );
      if (!isCurrentChannel && !hasScopeCache) {
        return;
      }
      await Promise.all([
        this.loadChannelIdentities(normalizedChannelId, true, normalizedTargetUserId),
        this.loadChannelIdentityVariants(normalizedChannelId, true, normalizedTargetUserId),
      ]);

      const currentUserId = normalizeIdentityScopeUserId(useUserStore().info?.id);
      const isSelfScope = normalizedTargetUserId === '' || normalizedTargetUserId === currentUserId;
      if (!isCurrentChannel || !isSelfScope) {
        return;
      }

      const activeIdentityId = this.activeChannelIdentity[scopeKey];
      const identities = this.channelIdentities[scopeKey] || [];
      const activeIdentity = (activeIdentityId ? identities.find(item => item.id === activeIdentityId) : undefined)
        || identities.find(item => item.isDefault)
        || identities[0];
      if (activeIdentity) {
        chatEvent.emit('channel-identity-updated', { identity: activeIdentity, channelId: normalizedChannelId });
      }
    },

    async channelIdentityVariantCreate(payload: {
      channelId: string;
      targetUserId?: string;
      identityId: string;
      selectorEmoji: string;
      keyword: string;
      matchMode: 'prefix' | 'keyword' | 'regex';
      matchConfig: string;
      note: string;
      avatarAttachmentId: string;
      displayName?: string;
      color?: string;
      appearance?: Record<string, any>;
      theaterPresentation?: TheaterPresentationPatch | null;
      skipTheaterAssetValidation?: boolean;
      expectedRevision?: number;
      enabled: boolean;
    }) {
      const resp = await api.post<{ item: ChannelIdentityVariant }>('api/v1/channel-identity-variants', payload);
      await this.loadChannelIdentityVariants(payload.channelId, true, payload.targetUserId);
      return resp.data.item;
    },

    async channelIdentityVariantUpdate(variantId: string, payload: {
      channelId: string;
      targetUserId?: string;
      identityId: string;
      selectorEmoji: string;
      keyword: string;
      matchMode: 'prefix' | 'keyword' | 'regex';
      matchConfig: string;
      note: string;
      avatarAttachmentId: string;
      displayName?: string;
      color?: string;
      appearance?: Record<string, any>;
      theaterPresentation?: TheaterPresentationPatch | null;
      skipTheaterAssetValidation?: boolean;
      expectedRevision?: number;
      enabled: boolean;
    }) {
      const resp = await api.put<{ item: ChannelIdentityVariant }>(`api/v1/channel-identity-variants/${variantId}`, payload);
      await this.loadChannelIdentityVariants(payload.channelId, true, payload.targetUserId);
      return resp.data.item;
    },

    async channelIdentityVariantDelete(channelId: string, variantId: string, targetUserId?: string | null) {
      const params: Record<string, string> = { channelId };
      if (normalizeIdentityScopeUserId(targetUserId)) {
        params.targetUserId = normalizeIdentityScopeUserId(targetUserId);
      }
      await api.delete(`api/v1/channel-identity-variants/${variantId}`, { params });
      await this.loadChannelIdentityVariants(channelId, true, targetUserId);
    },

    async channelIdentityVariantReorder(channelId: string, identityId: string, ids: string[], targetUserId?: string | null) {
      const scopeKey = this.resolveChannelIdentityScopeKey(channelId, targetUserId);
      const resp = await api.post<{ items: ChannelIdentityVariant[] }>('api/v1/channel-identity-variants/reorder', {
        channelId,
        targetUserId: normalizeIdentityScopeUserId(targetUserId) || undefined,
        identityId,
        ids,
      });
      const current = { ...(this.channelIdentityVariants[scopeKey] || {}) };
      current[identityId] = (resp.data?.items || []).slice().sort((a, b) => a.sortOrder - b.sortOrder);
      this.channelIdentityVariants = {
        ...this.channelIdentityVariants,
        [scopeKey]: current,
      };
      return current[identityId];
    },

    async channelIdentityCreate(payload: { channelId: string; targetUserId?: string; displayName: string; color: string; avatarAttachmentId: string; avatarTextStyle?: ChannelIdentity['avatarTextStyle']; avatarDecorations?: AvatarDecoration[] | null; theaterPresentation?: TheaterPresentation | null; skipTheaterAssetValidation?: boolean; isDefault: boolean; isTemporary?: boolean; botAppearanceMode?: 'inherit' | 'custom' | ''; variantResetMatchMode?: 'prefix' | 'keyword' | 'regex' | ''; variantResetMatchConfig?: string; variantResetMatchContent?: string; icOocOnActivate?: '' | 'ic' | 'ooc'; folderIds?: string[]; }) {
      const resp = await api.post<{ item: ChannelIdentity }>('api/v1/channel-identities', payload);
      const identity = resp.data.item;
      this.upsertChannelIdentity(identity, payload.targetUserId);
      this.setActiveIdentity(payload.channelId, identity.id, payload.targetUserId);
      return identity;
    },

    async channelIdentityUpdate(identityId: string, payload: { channelId: string; targetUserId?: string; displayName: string; color: string; avatarAttachmentId: string; avatarTextStyle?: ChannelIdentity['avatarTextStyle']; avatarDecorations?: AvatarDecoration[] | null; theaterPresentation?: TheaterPresentation | null; skipTheaterAssetValidation?: boolean; isDefault: boolean; isTemporary?: boolean; botAppearanceMode?: 'inherit' | 'custom' | ''; variantResetMatchMode?: 'prefix' | 'keyword' | 'regex' | ''; variantResetMatchConfig?: string; variantResetMatchContent?: string; icOocOnActivate?: '' | 'ic' | 'ooc'; folderIds?: string[]; promoteToShared?: boolean; }) {
      const resp = await api.put<{ item: ChannelIdentity }>(`api/v1/channel-identities/${identityId}`, payload);
      const identity = resp.data.item;
      this.upsertChannelIdentity(identity, payload.targetUserId);
      return identity;
    },

    async sharedChannelIdentityTheaterPresentationSet(identityId: string, payload: {
      channelId: string;
      theaterPresentation: TheaterPresentation | null;
      expectedRevision?: number;
    }) {
      const resp = await api.put<{
        item: ChannelIdentity;
        presentation: TheaterPresentation | null;
        revision: number;
      }>(`api/v1/channel-identities/${identityId}/shared-theater-presentation`, payload);
      const presentation = resp.data.presentation
        || resp.data.item?.theaterPresentation
        || payload.theaterPresentation;
      const identity: ChannelIdentity = {
        ...resp.data.item,
        theaterPresentation: presentation,
        sharedRevision: resp.data.revision,
      };
      this.upsertChannelIdentity(identity);
      return identity;
    },

    /** 保存角色基础聊天装扮；chatSkin 为 null 时清除。共享角色会同步到全部频道副本。 */
    async channelIdentityChatSkinSet(identityId: string, payload: {
      channelId: string;
      targetUserId?: string;
      chatSkin: Record<string, any> | null;
    }) {
      const resp = await api.put<{ item: ChannelIdentity }>(`api/v1/channel-identities/${identityId}/chat-skin`, {
        channelId: payload.channelId,
        targetUserId: normalizeIdentityScopeUserId(payload.targetUserId) || undefined,
        chatSkin: payload.chatSkin,
      });
      const identity = resp.data.item;
      this.upsertChannelIdentity(identity, payload.targetUserId);
      return identity;
    },

    /** 保存差分的聊天装扮覆写；chatSkin 为 null 时回到基础装扮。 */
    async channelIdentityVariantChatSkinSet(variantId: string, payload: {
      channelId: string;
      targetUserId?: string;
      chatSkin: { mode: 'merge' | 'replace' | 'none'; skin: Record<string, any> | null } | null;
      skipReload?: boolean;
    }) {
      const resp = await api.put<{ item: ChannelIdentityVariant }>(`api/v1/channel-identity-variants/${variantId}/chat-skin`, {
        channelId: payload.channelId,
        targetUserId: normalizeIdentityScopeUserId(payload.targetUserId) || undefined,
        chatSkin: payload.chatSkin,
      });
      if (!payload.skipReload) {
        await this.loadChannelIdentityVariants(payload.channelId, true, payload.targetUserId);
      }
      return resp.data.item;
    },

    async channelIdentityReplaceTemporary(identityId: string, payload: { channelId: string; targetUserId?: string; displayName: string; color: string; avatarAttachmentId: string; avatarDecorations?: AvatarDecoration[] | null; theaterPresentation?: TheaterPresentation | null; isDefault: boolean; icOocOnActivate?: '' | 'ic' | 'ooc'; folderIds?: string[]; }) {
      const resp = await api.post<{ item: ChannelIdentity; removedId?: string; oldIdentityId?: string }>(`api/v1/channel-identities/${identityId}/replace-temporary`, payload);
      const identity = resp.data.item;
      const removedId = resp.data.removedId || resp.data.oldIdentityId || identityId;
      const channelId = payload.channelId;
      const scopeKey = this.resolveChannelIdentityScopeKey(channelId, payload.targetUserId);

      const list = (this.channelIdentities[scopeKey] || [])
        .filter(item => item.id !== removedId && item.id !== identity.id);
      list.push(identity);
      list.sort((a, b) => a.sortOrder - b.sortOrder);
      this.channelIdentities = {
        ...this.channelIdentities,
        [scopeKey]: list,
      };
      this.pruneIdentityRecentSpoken(scopeKey, list.map(item => item.id));

      const currentConfig = this.channelIcOocRoleConfig[scopeKey];
      if (currentConfig) {
        this.applyChannelIcOocRoleConfig(channelId, {
          icRoleId: currentConfig.icRoleId === removedId ? identity.id : currentConfig.icRoleId,
          oocRoleId: currentConfig.oocRoleId === removedId ? identity.id : currentConfig.oocRoleId,
        }, payload.targetUserId);
      }

      const membership = { ...(this.channelIdentityMembership[scopeKey] || {}) };
      delete membership[removedId];
      membership[identity.id] = identity.folderIds ? [...identity.folderIds] : [];
      this.channelIdentityMembership = {
        ...this.channelIdentityMembership,
        [scopeKey]: membership,
      };

      if (this.channelIdentityVariants[scopeKey]?.[removedId]) {
        const variants = { ...(this.channelIdentityVariants[scopeKey] || {}) };
        delete variants[removedId];
        this.channelIdentityVariants = {
          ...this.channelIdentityVariants,
          [scopeKey]: variants,
        };
      }

      if (this.activeChannelIdentityVariant[scopeKey]?.[removedId] !== undefined) {
        const activeVariants = { ...(this.activeChannelIdentityVariant[scopeKey] || {}) };
        delete activeVariants[removedId];
        this.activeChannelIdentityVariant = {
          ...this.activeChannelIdentityVariant,
          [scopeKey]: activeVariants,
        };
        writeChannelIdentityVariantToStorage(scopeKey, removedId, '');
      }

      this.setActiveIdentity(channelId, identity.id, payload.targetUserId);
      chatEvent.emit('channel-identity-updated', { identity, channelId, removedId, replacedId: removedId });
      return identity;
    },

    async channelIdentityDelete(channelId: string, identityId: string, targetUserId?: string | null) {
      const params: Record<string, string> = { channelId };
      if (normalizeIdentityScopeUserId(targetUserId)) {
        params.targetUserId = normalizeIdentityScopeUserId(targetUserId);
      }
      await api.delete('api/v1/channel-identities/' + identityId, { params });
      this.removeChannelIdentity(channelId, identityId, targetUserId);
      chatEvent.emit('channel-identity-updated', { channelId, removedId: identityId });
    },

    async reissueChannelIdentityAvatars(channelId: string) {
      const resp = await api.post<ChannelIdentityAvatarReissueResult>(`api/v1/channels/${channelId}/channel-identity-avatar-reissue`, {});
      return resp.data;
    },

    async createChannelIdentityFolder(channelId: string, name: string, sortOrder?: number, targetUserId?: string | null) {
      const scopeKey = this.resolveChannelIdentityScopeKey(channelId, targetUserId);
      const resp = await api.post<{ item: ChannelIdentityFolder }>('api/v1/channel-identity-folders', {
        channelId,
        targetUserId: normalizeIdentityScopeUserId(targetUserId) || undefined,
        name,
        sortOrder,
      });
      const list = [...(this.channelIdentityFolders[scopeKey] || []), resp.data.item].sort((a, b) => a.sortOrder - b.sortOrder);
      this.channelIdentityFolders = {
        ...this.channelIdentityFolders,
        [scopeKey]: list,
      };
      return resp.data.item;
    },

    async updateChannelIdentityFolder(folderId: string, channelId: string, payload: { name?: string; sortOrder?: number; targetUserId?: string | null }) {
      const scopeKey = this.resolveChannelIdentityScopeKey(channelId, payload.targetUserId);
      const resp = await api.put<{ item: ChannelIdentityFolder }>(`api/v1/channel-identity-folders/${folderId}`, {
        channelId,
        targetUserId: normalizeIdentityScopeUserId(payload.targetUserId) || undefined,
        name: payload.name,
        sortOrder: payload.sortOrder,
      });
      const list = (this.channelIdentityFolders[scopeKey] || []).map(folder => (folder.id === folderId ? resp.data.item : folder)).sort((a, b) => a.sortOrder - b.sortOrder);
      this.channelIdentityFolders = {
        ...this.channelIdentityFolders,
        [scopeKey]: list,
      };
      return resp.data.item;
    },

    async deleteChannelIdentityFolder(folderId: string, channelId: string, targetUserId?: string | null) {
      const scopeKey = this.resolveChannelIdentityScopeKey(channelId, targetUserId);
      const params: Record<string, string> = { channelId };
      if (normalizeIdentityScopeUserId(targetUserId)) {
        params.targetUserId = normalizeIdentityScopeUserId(targetUserId);
      }
      await api.delete(`api/v1/channel-identity-folders/${folderId}`, { params });
      const list = (this.channelIdentityFolders[scopeKey] || []).filter(folder => folder.id !== folderId);
      this.channelIdentityFolders = {
        ...this.channelIdentityFolders,
        [scopeKey]: list,
      };
      const favorites = (this.channelIdentityFavorites[scopeKey] || []).filter(id => id !== folderId);
      this.channelIdentityFavorites = {
        ...this.channelIdentityFavorites,
        [scopeKey]: favorites,
      };
      this.removeFolderFromIdentityMembership(channelId, folderId, targetUserId);
    },

    async toggleChannelIdentityFolderFavorite(folderId: string, channelId: string, favorite: boolean, targetUserId?: string | null) {
      const scopeKey = this.resolveChannelIdentityScopeKey(channelId, targetUserId);
      const resp = await api.post<{ favorites: string[] }>(`api/v1/channel-identity-folders/${folderId}/favorite`, {
        channelId,
        targetUserId: normalizeIdentityScopeUserId(targetUserId) || undefined,
        favorite,
      });
      this.channelIdentityFavorites = {
        ...this.channelIdentityFavorites,
        [scopeKey]: resp.data.favorites || [],
      };
    },

    async assignIdentitiesToFolders(channelId: string, identityIds: string[], folderIds: string[], mode: 'replace' | 'append' | 'remove', targetUserId?: string | null) {
      const resp = await api.post<{ membership: Record<string, string[]> }>('api/v1/channel-identity-folders/assign', {
        channelId,
        targetUserId: normalizeIdentityScopeUserId(targetUserId) || undefined,
        identityIds,
        folderIds,
        mode,
      });
      this.applyIdentityMembershipUpdate(channelId, resp.data.membership || {}, targetUserId);
    },

    applyIdentityMembershipUpdate(channelId: string, updates: Record<string, string[]>, targetUserId?: string | null) {
      const scopeKey = this.resolveChannelIdentityScopeKey(channelId, targetUserId);
      if (!updates || Object.keys(updates).length === 0) {
        return;
      }
      const currentMembership = { ...(this.channelIdentityMembership[scopeKey] || {}) };
      const list = (this.channelIdentities[scopeKey] || []).map(identity => {
        if (updates[identity.id]) {
          const folders = updates[identity.id] || [];
          currentMembership[identity.id] = folders;
          return { ...identity, folderIds: folders } as ChannelIdentity;
        }
        return identity;
      });
      Object.entries(updates).forEach(([id, folders]) => {
        if (!currentMembership[id]) {
          currentMembership[id] = folders || [];
        }
      });
      if (list.length) {
        this.channelIdentities = {
          ...this.channelIdentities,
          [scopeKey]: list,
        };
      }
      this.channelIdentityMembership = {
        ...this.channelIdentityMembership,
        [scopeKey]: currentMembership,
      };
    },

    removeFolderFromIdentityMembership(channelId: string, folderId: string, targetUserId?: string | null) {
      const scopeKey = this.resolveChannelIdentityScopeKey(channelId, targetUserId);
      const currentMembership = { ...(this.channelIdentityMembership[scopeKey] || {}) };
      let changed = false;
      const list = (this.channelIdentities[scopeKey] || []).map(identity => {
        if (identity.folderIds && identity.folderIds.includes(folderId)) {
          const folders = identity.folderIds.filter(id => id !== folderId);
          currentMembership[identity.id] = folders;
          changed = true;
          return { ...identity, folderIds: folders } as ChannelIdentity;
        }
        return identity;
      });
      Object.keys(currentMembership).forEach(key => {
        const folders = currentMembership[key] || [];
        const filtered = folders.filter(id => id !== folderId);
        if (filtered.length !== folders.length) {
          currentMembership[key] = filtered;
          changed = true;
        }
      });
      if (changed) {
        this.channelIdentities = {
          ...this.channelIdentities,
          [scopeKey]: list,
        };
        this.channelIdentityMembership = {
          ...this.channelIdentityMembership,
          [scopeKey]: currentMembership,
        };
      }
    },

    findChannelById(channelId: string): SChannel | null {
      return findChannelByIdFromTree(this.channelTree, channelId) || this.channelTreePrivate.find(item => item.id === channelId) || null;
    },

    getChannelOwnerId(channelId?: string) {
      if (!channelId) {
        return '';
      }
      if (this.curChannel?.id === channelId) {
        return (this.curChannel as any)?.userId || '';
      }
      const target = this.findChannelById(channelId) as any;
      return target?.userId || '';
    },

    isChannelOwner(channelId?: string, userId?: string) {
      if (!channelId || !userId) {
        return false;
      }
      return this.getChannelOwnerId(channelId) === userId;
    },

    getChannelRoleRank(channelId?: string, userId?: string) {
      if (!channelId || !userId) {
        return 0;
      }

      let rank = 0;
      if (this.isChannelOwner(channelId, userId)) {
        rank = Math.max(rank, 4);
      }

      const roleIds = this.channelMemberRoleMap[channelId]?.[userId] || [];
      if (Array.isArray(roleIds)) {
        roleIds.forEach((roleId) => {
          if (typeof roleId !== 'string') {
            return;
          }
          if (roleId.endsWith('-owner')) {
            rank = Math.max(rank, 4);
          } else if (roleId.endsWith('-admin')) {
            rank = Math.max(rank, 3);
          } else if (roleId.endsWith('-member')) {
            rank = Math.max(rank, 2);
          } else if (roleId.endsWith('-spectator')) {
            rank = Math.max(rank, 1);
          }
        });
      }

      const channelWorldId = (() => {
        if (this.curChannel?.id === channelId) {
          return (this.curChannel as any)?.worldId || this.currentWorldId;
        }
        const target = this.findChannelById(channelId) as any;
        return target?.worldId || '';
      })();
      if (channelWorldId) {
        const worldOwnerId = this.worldDetailMap[channelWorldId]?.world?.ownerId || this.worldMap[channelWorldId]?.ownerId;
        if (worldOwnerId && worldOwnerId === userId) {
          rank = Math.max(rank, 4);
        }
      }

      return rank;
    },

    canModerateTargetByRole(channelId?: string, operatorUserId?: string, targetUserId?: string) {
      if (!channelId || !operatorUserId || !targetUserId) {
        return false;
      }
      if (operatorUserId === targetUserId) {
        return true;
      }
      return this.getChannelRoleRank(channelId, operatorUserId) > this.getChannelRoleRank(channelId, targetUserId);
    },

    async ensureRolePermissions(roleId: string): Promise<string[]> {
      if (!roleId) {
        return [];
      }
      if (!this.channelRoleCache[roleId]) {
        await this.ensureRolePermissionsBatch([roleId]);
      }
      return this.channelRoleCache[roleId] || [];
    },

    async ensureRolePermissionsBatch(roleIds: string[]) {
      const ids = Array.from(new Set((roleIds || []).map(id => id?.trim()).filter(Boolean)));
      if (ids.length === 0) {
        return;
      }
      const missing = ids.filter(id => !this.channelRoleCache[id]);
      if (missing.length === 0) {
        return;
      }
      const waitingPromises: Promise<void>[] = [];
      const toFetch: string[] = [];
      for (const roleId of missing) {
        const inFlight = inFlightRolePermLoads.get(roleId);
        if (inFlight) {
          waitingPromises.push(inFlight);
          continue;
        }
        toFetch.push(roleId);
      }
      const waiters = Array.from(new Set(waitingPromises));
      if (toFetch.length === 0) {
        if (waiters.length > 0) {
          await Promise.all(waiters);
        }
        return;
      }
      const task = (async () => {
        try {
          const resp = await api.post<{ data: Record<string, string[]> }>('api/v1/channel-role-perms-batch', { roleIds: toFetch });
          const payload = resp?.data?.data || {};
          const nextCache = { ...this.channelRoleCache };
          for (const roleId of toFetch) {
            const perms = payload[roleId];
            nextCache[roleId] = Array.isArray(perms) ? perms : [];
          }
          this.channelRoleCache = nextCache;
        } catch (error) {
          const nextCache = { ...this.channelRoleCache };
          for (const roleId of toFetch) {
            nextCache[roleId] = [];
          }
          this.channelRoleCache = nextCache;
        }
      })().finally(() => {
        for (const roleId of toFetch) {
          if (inFlightRolePermLoads.get(roleId) === task) {
            inFlightRolePermLoads.delete(roleId);
          }
        }
      });
      for (const roleId of toFetch) {
        inFlightRolePermLoads.set(roleId, task);
      }
      await Promise.all([...waiters, task]);
    },

    async loadChannelMemberRoles(channelId: string, force = false) {
      if (!channelId) {
        return {} as Record<string, string[]>;
      }
      if (!force && this.channelMemberRoleMap[channelId]) {
        return this.channelMemberRoleMap[channelId];
      }
      const existing = inFlightChannelMemberRoleLoads.get(channelId);
      if (existing) {
        return await existing;
      }
      const task = (async () => {
        const pageSize = 200;
        let page = 1;
        const aggregated: Record<string, string[]> = {};
        while (true) {
          const resp = await api.get<PaginationListResponse<UserRoleModel>>('api/v1/channel-member-list', {
            params: { id: channelId, page, pageSize },
          });
          const items = resp.data?.items || [];
          for (const item of items) {
            if (item.roleType !== 'channel') {
              continue;
            }
            if (!aggregated[item.userId]) {
              aggregated[item.userId] = [];
            }
            aggregated[item.userId].push(item.roleId);
          }
          const total = resp.data?.total ?? items.length;
          if (!total || page * pageSize >= total || items.length === 0) {
            break;
          }
          page += 1;
        }
        this.channelMemberRoleMap = {
          ...this.channelMemberRoleMap,
          [channelId]: aggregated,
        };
        this.channelMemberPermMap = {
          ...this.channelMemberPermMap,
          [channelId]: {},
        };
        return aggregated;
      })();
      inFlightChannelMemberRoleLoads.set(channelId, task);
      try {
        return await task;
      } finally {
        const inflight = inFlightChannelMemberRoleLoads.get(channelId);
        if (inflight === task) {
          inFlightChannelMemberRoleLoads.delete(channelId);
        }
      }
    },

    async updateChannelAdminMap(channelId: string, force = false) {
      if (!channelId) {
        return {} as Record<string, boolean>;
      }
      if (!force && this.channelAdminMap[channelId]) {
        return this.channelAdminMap[channelId];
      }
      const roleMap = await this.loadChannelMemberRoles(channelId, force);
      const uniqueRoleIds = new Set<string>();
      Object.values(roleMap).forEach((roleIds) => {
        roleIds.forEach((id) => {
          if (id) {
            uniqueRoleIds.add(id);
          }
        });
      });
      const roleIds = Array.from(uniqueRoleIds);
      await this.ensureRolePermissionsBatch(roleIds);
      const rolePermMap: Record<string, string[]> = {};
      roleIds.forEach((roleId) => {
        rolePermMap[roleId] = this.channelRoleCache[roleId] || [];
      });
      const adminPerms = new Set([
        'func_channel_message_archive',
        'func_channel_message_delete',
        'func_channel_manage_info',
        'func_channel_manage_role',
        'func_channel_manage_role_root',
        'func_channel_role_link_root',
        'func_channel_role_unlink_root',
      ]);
      const adminMap: Record<string, boolean> = {};
      const ownerId = this.getChannelOwnerId(channelId);
      if (ownerId) {
        adminMap[ownerId] = true;
      }
      for (const [userId, roleIds] of Object.entries(roleMap)) {
        if (!userId) {
          continue;
        }
        const perms = new Set<string>();
        for (const roleId of roleIds) {
          (rolePermMap[roleId] || []).forEach((perm) => perms.add(perm));
        }
        const hasAdminPerm = Array.from(adminPerms).some((perm) => perms.has(perm));
        if (hasAdminPerm) {
          adminMap[userId] = true;
        }
      }
      this.channelAdminMap = {
        ...this.channelAdminMap,
        [channelId]: adminMap,
      };
      return adminMap;
    },

    async hasChannelPermission(channelId: string, permKey: string, userId?: string) {
      if (!channelId || !permKey) {
        return false;
      }
      const currentUser = useUserStore().info.id;
      const targetUser = userId || currentUser;
      if (!targetUser) {
        return false;
      }
      const channel = this.curChannel?.id === channelId ? this.curChannel : this.findChannelById(channelId);
      if (channel?.discussionParentId && permKey === 'func_channel_text_send') {
        // 讨论区不创建独立角色；发送能力还受受众、锁定与归档限制，以服务端当前用户视图为准。
        if (this.observerMode || targetUser !== currentUser) {
          return false;
        }
        const discussion = await fetchDiscussion(channelId);
        return discussion.permissions?.canSend === true;
      }
      await this.ensureChannelPermissionCache(channelId);
      if (!this.channelMemberPermMap[channelId]) {
        this.channelMemberPermMap[channelId] = {};
      }
      if (!this.channelMemberPermMap[channelId][targetUser]) {
        const roleIds = this.channelMemberRoleMap[channelId]?.[targetUser] || [];
        const permSet = new Set<string>();
        await Promise.all(roleIds.map(async (roleId) => {
          const perms = await this.ensureRolePermissions(roleId);
          perms.forEach((perm) => permSet.add(perm));
        }));
        this.channelMemberPermMap[channelId][targetUser] = Array.from(permSet);
      }
      return this.channelMemberPermMap[channelId][targetUser]?.includes(permKey) ?? false;
    },

    async ensureChannelPermissionCache(channelId: string) {
      if (!channelId) {
        return;
      }
      await this.loadChannelMemberRoles(channelId);
      await this.updateChannelAdminMap(channelId);
    },

    isChannelAdmin(channelId?: string, userId?: string) {
      if (!channelId || !userId) {
        return false;
      }
      return !!this.channelAdminMap[channelId]?.[userId];
    },

    toggleChannelCollapse(channelId: string) {
      const next = !this.channelCollapseState[channelId];
      this.setChannelCollapse(channelId, next);
    },

    setChannelCollapse(channelId: string, collapsed: boolean) {
      if (!channelId) return;
      if (this.channelCollapseState[channelId] === collapsed) {
        return;
      }
      this.channelCollapseState = {
        ...this.channelCollapseState,
        [channelId]: collapsed,
      };
    },

    collapseAllChannelGroups(collapsed = true) {
      const next = { ...this.channelCollapseState };
      this.channelTree.forEach((channel) => {
        if (channel.children?.length) {
          next[channel.id] = collapsed;
        }
      });
      this.channelCollapseState = next;
    },

    ensureChannelCollapseState(tree?: SChannel[]) {
      const next = { ...this.channelCollapseState };
      const traverse = (items?: SChannel[]) => {
        if (!items) return;
        items.forEach((item) => {
          if (item.children?.length) {
            if (next[item.id] === undefined) {
              next[item.id] = false;
            }
            traverse(item.children as SChannel[]);
          }
        });
      };
      traverse(tree || this.channelTree);
      this.channelCollapseState = next;
    },

    async channelList(worldId?: string, force = false, options?: { autoSwitch?: boolean; preserveCurrentChannel?: boolean; refreshUnread?: boolean; connectionTimeoutMs?: number }) {
      let targetWorld = worldId || this.currentWorldId;
      if (!targetWorld && this.observerMode && this.observerWorldId) {
        targetWorld = this.observerWorldId;
      }
      if (!targetWorld && !this.observerMode) {
        await this.initWorlds();
      }
      const finalWorld = targetWorld || this.currentWorldId || (this.observerMode ? this.observerWorldId : '');
      if (!finalWorld) {
        return [];
      }
      await this.ensureConnectionReady({ timeoutMs: options?.connectionTimeoutMs });
      if (!force && this.channelTreeByWorld[finalWorld]) {
        if (this.currentWorldId === finalWorld) {
          this.channelTree = this.channelTreeByWorld[finalWorld];
        }
        if (!this.channelTreeReady[finalWorld]) {
          this.channelTreeReady = {
            ...this.channelTreeReady,
            [finalWorld]: true,
          };
        }
        return this.channelTree;
      }
      const resp = await this.sendAPI('channel.list', { world_id: finalWorld, worldId: finalWorld }) as APIChannelListResp;
      const d = resp.data;
      const chns = d.data ?? [];
      const tree = this.applyChannelTree(finalWorld, chns);
      const isCurrentWorldRequest = finalWorld === this.currentWorldId;
      const shouldPreserveCurrentChannel = options?.preserveCurrentChannel === true || !isCurrentWorldRequest;
      const currentChannelId = this.curChannel?.id ? String(this.curChannel.id).trim() : '';
      const curItem = currentChannelId && isCurrentWorldRequest ? findChannelByIdFromTree(tree as SChannel[], currentChannelId) : null;
      const preserveDetachedChannel = currentChannelId
        && (
          this.temporaryArchivedChannel?.id === currentChannelId
          || (this.curChannel as any)?.isPrivate === true
        );
      if (curItem) {
        this.curChannel = curItem;
      } else if (currentChannelId && !preserveDetachedChannel && !shouldPreserveCurrentChannel) {
        this.clearCurrentChannelContext('channelList:currentChannelMissingInTree');
      }

      if (!this.curChannel && options?.autoSwitch !== false && isCurrentWorldRequest) {
        const initialChannelId = initialChannelPreference?.worldId === finalWorld
          ? initialChannelPreference.channelId
          : '';
        const targetChannelId = resolvePreferredChannelForWorld({
          worldId: finalWorld,
          tree: tree as SChannel[],
          defaultChannelId: this.worldMap[finalWorld]?.defaultChannelId,
          lastChannelByWorld: initialChannelId
            ? { ...this._lastChannelByWorld, [finalWorld]: initialChannelId }
            : this._lastChannelByWorld,
          fallbackLastChannel: this._lastChannel,
        });
        if (targetChannelId) {
          await this.channelSwitchTo(targetChannelId);
        }
      }

      if (!this.observerMode && options?.refreshUnread !== false) {
        const unreadState = await this.channelUnreadCount(finalWorld);
        this.unreadCountMap = unreadState.counts;
        this.channelMentionMap = unreadState.mentions;
        if (this.curChannel?.id) {
          this.setChannelMentionState(this.curChannel.id, false);
        }
      }
      // console.log('countMap', countMap);

      return tree;
    },

    async channelFavoriteCandidateList(worldId?: string, force = false) {
      let targetWorld = worldId || this.currentWorldId;
      if (!targetWorld && this.observerMode && this.observerWorldId) {
        targetWorld = this.observerWorldId;
      }
      if (!targetWorld && !this.observerMode) {
        await this.initWorlds();
      }
      const finalWorld = targetWorld || this.currentWorldId || (this.observerMode ? this.observerWorldId : '');
      if (!finalWorld) {
        return [];
      }
      await this.ensureConnectionReady();
      if (!force && this.favoriteChannelCandidatesByWorld[finalWorld]) {
        this.favoriteChannelCandidatesReady = {
          ...this.favoriteChannelCandidatesReady,
          [finalWorld]: true,
        };
        return this.favoriteChannelCandidatesByWorld[finalWorld];
      }
      try {
        const resp = await this.sendAPI('channel.favorite.list', { world_id: finalWorld, worldId: finalWorld }) as APIChannelListResp;
        const chns = resp?.data?.data ?? [];
        this.favoriteChannelCandidatesByWorld = {
          ...this.favoriteChannelCandidatesByWorld,
          [finalWorld]: chns as SChannel[],
        };
        return chns as SChannel[];
      } finally {
        this.favoriteChannelCandidatesReady = {
          ...this.favoriteChannelCandidatesReady,
          [finalWorld]: true,
        };
      }
    },

    patchChannelAttributes(channelId: string, attrs: Partial<SChannel>) {
      if (!channelId) {
        return;
      }
      const normalizedPatch: Partial<SChannel> = {};
      Object.entries(attrs).forEach(([key, value]) => {
        if (value !== undefined) {
          (normalizedPatch as any)[key] = value;
        }
      });
      if (Object.keys(normalizedPatch).length === 0) {
        return;
      }
      const apply = (items?: SChannel[]) => {
        if (!Array.isArray(items)) {
          return;
        }
        items.forEach((item) => {
          if (!item) return;
          if (item.id === channelId) {
            Object.assign(item, normalizedPatch);
          }
          if (item.children) {
            apply(item.children as SChannel[]);
          }
        });
      };
      apply(this.channelTree as any);
      Object.values(this.channelTreeByWorld).forEach((tree) => {
        apply(tree as SChannel[]);
      });
      apply(this.channelTreePrivate as any);
      if (this.curChannel?.id === channelId) {
        Object.assign(this.curChannel as Record<string, any>, normalizedPatch);
      }
    },

    patchChannelDefaultDice(channelId: string, expr: string) {
      if (!channelId || !expr) {
        return;
      }
      this.patchChannelAttributes(channelId, { defaultDiceExpr: expr });
    },

    async updateChannelDefaultDice(expr: string) {
      if (!this.curChannel?.id) {
        return;
      }
      const resp = await this.sendAPI('channel.dice.default.set', {
        channel_id: this.curChannel.id,
        default_dice_expr: expr,
      }) as { data?: { channel_id?: string; default_dice_expr?: string } };
      const payload = resp?.data;
      const channelId = payload?.channel_id || this.curChannel.id;
      const nextExpr = payload?.default_dice_expr || expr;
      this.patchChannelDefaultDice(channelId, nextExpr);
    },

    async updateChannelFeatures(channelId: string, updates: { builtInDiceEnabled?: boolean; botFeatureEnabled?: boolean; primaryBotId?: string | null; eventBotIds?: string[] | null }) {
      if (!channelId) {
        return null;
      }
      const body: Record<string, any> = { channel_id: channelId };
      if (typeof updates.builtInDiceEnabled === 'boolean') {
        body.built_in_dice_enabled = updates.builtInDiceEnabled;
      }
      if (typeof updates.botFeatureEnabled === 'boolean') {
        body.bot_feature_enabled = updates.botFeatureEnabled;
      }
      if (updates.primaryBotId !== undefined) {
        body.primary_bot_id = String(updates.primaryBotId || '').trim();
      }
      if (updates.eventBotIds !== undefined) {
        body.event_bot_ids = Array.from(new Set((updates.eventBotIds || []).map((id) => String(id || '').trim()).filter(Boolean)));
      }
      const resp = await this.sendAPI('channel.feature.update', body) as {
        data?: {
          channel_id?: string;
          built_in_dice_enabled?: boolean;
          bot_feature_enabled?: boolean;
          primary_bot_id?: string;
          event_bot_ids?: string[];
          character_api_enabled?: boolean;
          character_api_reason?: string;
        };
      };
      const payload = resp?.data;
      const targetId = payload?.channel_id || channelId;
      const patch: Partial<SChannel> = {};
      if (typeof payload?.built_in_dice_enabled === 'boolean') {
        patch.builtInDiceEnabled = payload.built_in_dice_enabled;
      } else if (typeof updates.builtInDiceEnabled === 'boolean') {
        patch.builtInDiceEnabled = updates.builtInDiceEnabled;
      }
      if (typeof payload?.bot_feature_enabled === 'boolean') {
        patch.botFeatureEnabled = payload.bot_feature_enabled;
      } else if (typeof updates.botFeatureEnabled === 'boolean') {
        patch.botFeatureEnabled = updates.botFeatureEnabled;
      }
      if (typeof payload?.primary_bot_id === 'string') {
        patch.primaryBotId = payload.primary_bot_id;
      } else if (updates.primaryBotId !== undefined) {
        patch.primaryBotId = String(updates.primaryBotId || '').trim();
      }
      if (Array.isArray(payload?.event_bot_ids)) {
        patch.eventBotIds = Array.from(new Set((payload?.event_bot_ids || []).map((id) => String(id || '').trim()).filter(Boolean)));
      } else if (updates.eventBotIds !== undefined) {
        patch.eventBotIds = Array.from(new Set((updates.eventBotIds || []).map((id) => String(id || '').trim()).filter(Boolean)));
      }
      if (typeof payload?.character_api_enabled === 'boolean') {
        patch.characterApiEnabled = payload.character_api_enabled;
        patch.characterApiReason = payload.character_api_enabled
          ? ''
          : String(payload?.character_api_reason || '').trim();
      }
      this.patchChannelAttributes(targetId, patch);
      return payload;
    },

    async updateChannelBotWhisperForwardConfig(
      channelId: string,
      config: BotWhisperForwardConfig,
      options?: { applyToWorld?: boolean },
    ) {
      if (!channelId) {
        return null;
      }
      const applyToWorld = options?.applyToWorld === true;
      const configJson = JSON.stringify(config ?? {});
      const resp = await this.sendAPI('channel.bot_whisper.forward.update', {
        channel_id: channelId,
        config_json: configJson,
        apply_to_world: applyToWorld,
      }) as {
        data?: {
          channel_id?: string;
          channel_ids?: string[];
          updated_count?: number;
          config_json?: string;
          apply_to_world?: boolean;
          world_id?: string;
        };
      };
      const payload = resp?.data || {};
      const patchJson = payload.config_json || configJson;
      const targetIdsRaw = Array.isArray(payload.channel_ids) && payload.channel_ids.length > 0
        ? payload.channel_ids
        : [payload.channel_id || channelId];
      const targetIds = Array.from(new Set(targetIdsRaw.map((id) => String(id || '').trim()).filter(Boolean)));
      targetIds.forEach((id) => {
        this.patchChannelAttributes(id, {
          botWhisperForwardConfig: patchJson,
        });
      });
      return payload;
    },

    async channelMembersCountRefresh() {
      if (this.observerMode) {
        return;
      }
      if (this.channelTree) {
        const m: any = {}
        const lst = this.channelTree.map(i => {
          m[i.id] = i
          return i.id
        })
        const resp = await this.sendAPI('channel.members_count', {
          channel_ids: lst
        });
        for (let [k, v] of Object.entries(resp.data)) {
          m[k].membersCount = v
        }
      }
    },

    async channelRefreshSetup() {
      if (this.observerMode) {
        return;
      }
      if (!channelMembersCountRefreshTimer) {
        channelMembersCountRefreshTimer = setInterval(() => {
          void this.channelMembersCountRefresh();
        }, 10000);
      }

      if (!channelListRefreshTimer) {
        channelListRefreshTimer = setInterval(() => {
          void this.channelList();
        }, 20000);
      }
    },

    async messageList(channelId: string, next?: string, options?: {
      includeArchived?: boolean;
      includeOoc?: boolean;
      archivedOnly?: boolean;
      icOnly?: boolean;
      oocOnly?: boolean;
      whisperOnly?: boolean;
      fromTime?: number;
      toTime?: number;
      userIds?: string[];
      roleIds?: string[];
      includeRoleless?: boolean;
      limit?: number;
      direction?: 'before' | 'after';
    }) {
      const payload: Record<string, any> = {
        channel_id: channelId,
      };
      if (next) {
        payload.next = next;
      }
      if (options) {
        if (typeof options.includeArchived === 'boolean') {
          payload.include_archived = options.includeArchived;
        }
        if (typeof options.includeOoc === 'boolean') {
          payload.include_ooc = options.includeOoc;
        }
        if (typeof options.archivedOnly === 'boolean') {
          payload.archived_only = options.archivedOnly;
        }
        if (typeof options.icOnly === 'boolean') {
          payload.ic_only = options.icOnly;
        }
        if (typeof options.oocOnly === 'boolean') {
          payload.ooc_only = options.oocOnly;
        }
        if (typeof options.whisperOnly === 'boolean') {
          payload.whisper_only = options.whisperOnly;
        }
        if (typeof options.fromTime === 'number' || typeof options.toTime === 'number') {
          payload.type = 'time';
          if (typeof options.fromTime === 'number') {
            payload.from_time = options.fromTime;
          }
          if (typeof options.toTime === 'number') {
            payload.to_time = options.toTime;
          }
        }
        if (options.userIds && options.userIds.length > 0) {
          payload.user_ids = options.userIds;
        }
        if (options.roleIds && options.roleIds.length > 0) {
          payload.role_ids = options.roleIds;
        }
        if (typeof options.includeRoleless === 'boolean') {
          payload.include_roleless = options.includeRoleless;
        }
        if (typeof options.limit === 'number') {
          const normalizedLimit = Number(options.limit);
          if (Number.isFinite(normalizedLimit) && normalizedLimit > 0) {
            payload.limit = normalizedLimit;
          }
        }
        if (options.direction === 'after') {
          payload.direction = 'after';
        }
      }
      const resp = await this.sendAPI('message.list', payload as APIMessage);
      this.canReorderAllMessages = !!resp.data?.can_reorder_all;
      return resp.data;
    },

    async messageListDuring(channelId: string, fromTime: any, toTime: any, options?: {
      includeArchived?: boolean;
      includeOoc?: boolean;
      icOnly?: boolean;
      oocOnly?: boolean;
      whisperOnly?: boolean;
      userIds?: string[];
      roleIds?: string[];
      includeRoleless?: boolean;
      limit?: number;
    }) {
      const payload: Record<string, any> = {
        channel_id: channelId,
        type: 'time',
        from_time: fromTime,
        to_time: toTime,
      };
      if (options) {
        if (typeof options.includeArchived === 'boolean') {
          payload.include_archived = options.includeArchived;
        }
        if (typeof options.includeOoc === 'boolean') {
          payload.include_ooc = options.includeOoc;
        }
        if (typeof options.icOnly === 'boolean') {
          payload.ic_only = options.icOnly;
        }
        if (typeof options.oocOnly === 'boolean') {
          payload.ooc_only = options.oocOnly;
        }
        if (typeof options.whisperOnly === 'boolean') {
          payload.whisper_only = options.whisperOnly;
        }
        if (options.userIds && options.userIds.length > 0) {
          payload.user_ids = options.userIds;
        }
        if (options.roleIds && options.roleIds.length > 0) {
          payload.role_ids = options.roleIds;
        }
        if (typeof options.includeRoleless === 'boolean') {
          payload.include_roleless = options.includeRoleless;
        }
        if (typeof options.limit === 'number') {
          const normalizedLimit = Number(options.limit);
          if (Number.isFinite(normalizedLimit) && normalizedLimit > 0) {
            payload.limit = normalizedLimit;
          }
        }
      }
      const resp = await this.sendAPI('message.list', payload);
      this.canReorderAllMessages = !!resp.data?.can_reorder_all;
      return resp.data;
    },

    async guildMemberListRaw(guildId: string, next?: string) {
      const resp = await this.sendAPI('guild.member.list', { guild_id: guildId, next });
      // console.log(resp)
      return resp.data;
    },

    async guildMemberList(guildId: string, next?: string) {
      if (!this.guildMemberListMemoized) {
        this.guildMemberListMemoized = memoizeWithTimeout(
          (targetGuildId: string, targetNext?: string) => this.guildMemberListRaw(targetGuildId, targetNext),
          30000,
        );
      }
      return this.guildMemberListMemoized(guildId, next);
    },

    async messageDelete(channel_id: string, message_id: string) {
      const resp = await this.sendAPI('message.delete', { channel_id, message_id });
      return resp.data;
    },

    async messageRemove(channel_id: string, message_id: string) {
      const resp = await this.sendAPI('message.remove', { channel_id, message_id });
      return resp.data;
    },

    async removeMessages(messageIds: string[]) {
      if (!this.curChannel?.id || messageIds.length === 0) return;
      const resp = await this.sendAPI('message.remove', {
        channel_id: this.curChannel.id,
        message_ids: messageIds,
      });
      const payload = resp?.data as { message_ids?: string[] } | undefined;
      if (!payload || !Array.isArray(payload.message_ids) || payload.message_ids.length === 0) {
        throw new Error('删除失败：未找到目标消息或无权限操作');
      }
      return payload;
    },

    pruneRevokedDrafts(now = Date.now()) {
      const entries = Object.entries(this.revokedDrafts);
      if (!entries.length) {
        return;
      }
      let changed = false;
      for (const [key, draft] of entries) {
        const cachedAt = typeof draft?.cachedAt === 'number' ? draft.cachedAt : 0;
        if (!cachedAt || now - cachedAt > REVOKED_DRAFT_CACHE_TTL_MS) {
          delete this.revokedDrafts[key];
          changed = true;
        }
      }
      if (changed) {
        persistRevokedDraftsToSessionStorage(this.revokedDrafts);
        return;
      }
      const currentEntries = Object.entries(this.revokedDrafts);
      if (currentEntries.length <= REVOKED_DRAFT_CACHE_MAX) {
        return;
      }
      currentEntries
        .sort((a, b) => (a[1].cachedAt || 0) - (b[1].cachedAt || 0))
        .slice(0, currentEntries.length - REVOKED_DRAFT_CACHE_MAX)
        .forEach(([key]) => {
          delete this.revokedDrafts[key];
        });
      persistRevokedDraftsToSessionStorage(this.revokedDrafts);
    },

    cacheRevokedDraft(payload: {
      messageId: string;
      channelId: string;
      content: string;
      mode?: 'plain' | 'rich';
      isWhisper?: boolean;
      whisperTargetId?: string | null;
      icMode?: 'ic' | 'ooc';
      identityId?: string | null;
      identityVariantId?: string | null;
    }) {
      const messageId = String(payload?.messageId || '').trim();
      const channelId = String(payload?.channelId || '').trim();
      const content = typeof payload?.content === 'string' ? payload.content : '';
      if (!messageId || !channelId || !content) {
        return;
      }
      const key = buildRevokedDraftKey(channelId, messageId);
      const next: RevokedDraftEntry = {
        messageId,
        channelId,
        content,
        mode: payload.mode === 'rich' ? 'rich' : detectRevokedDraftMode(content),
        isWhisper: payload.isWhisper === true,
        whisperTargetId: payload.whisperTargetId || null,
        icMode: payload.icMode === 'ooc' ? 'ooc' : 'ic',
        identityId: payload.identityId || null,
        identityVariantId: payload.identityVariantId || null,
        cachedAt: Date.now(),
      };
      this.revokedDrafts[key] = next;
      this.pruneRevokedDrafts(next.cachedAt);
      persistRevokedDraftsToSessionStorage(this.revokedDrafts);
    },

    getRevokedDraft(channelId: string, messageId: string): RevokedDraftEntry | null {
      const normalizedChannelId = String(channelId || '').trim();
      const normalizedMessageId = String(messageId || '').trim();
      if (!normalizedChannelId || !normalizedMessageId) {
        return null;
      }
      const key = buildRevokedDraftKey(normalizedChannelId, normalizedMessageId);
      const draft = this.revokedDrafts[key];
      if (!draft) {
        return null;
      }
      const cachedAt = typeof draft.cachedAt === 'number' ? draft.cachedAt : 0;
      if (!cachedAt || Date.now() - cachedAt > REVOKED_DRAFT_CACHE_TTL_MS) {
        return null;
      }
      return draft;
    },

    hasRevokedDraft(channelId: string, messageId: string) {
      return !!this.getRevokedDraft(channelId, messageId);
    },

    clearRevokedDraft(channelId: string, messageId: string) {
      const normalizedChannelId = String(channelId || '').trim();
      const normalizedMessageId = String(messageId || '').trim();
      if (!normalizedChannelId || !normalizedMessageId) {
        return;
      }
      const key = buildRevokedDraftKey(normalizedChannelId, normalizedMessageId);
      if (this.revokedDrafts[key]) {
        delete this.revokedDrafts[key];
        persistRevokedDraftsToSessionStorage(this.revokedDrafts);
      }
    },

    async fetchRevokedDraft(channelId: string, messageId: string): Promise<RevokedDraftEntry | null> {
      const normalizedChannelId = String(channelId || '').trim();
      const normalizedMessageId = String(messageId || '').trim();
      if (!normalizedChannelId || !normalizedMessageId) {
        return null;
      }
      const cached = this.getRevokedDraft(normalizedChannelId, normalizedMessageId);
      if (cached) {
        return cached;
      }
      const resp = await this.sendAPI<{ data?: any }>('message.revoked.draft', {
        channel_id: normalizedChannelId,
        message_id: normalizedMessageId,
      });
      const data = (resp as any)?.data;
      const content = typeof data?.content === 'string' ? data.content : '';
      if (!content) {
        return null;
      }
      const resultChannelId = String(data?.channel_id || normalizedChannelId).trim();
      const resultMessageId = String(data?.message_id || normalizedMessageId).trim();
      if (!resultChannelId || !resultMessageId) {
        return null;
      }
      const rawWhisperTargetId = data?.whisper_to ?? data?.whisperTargetId;
      const whisperTargetId = String(rawWhisperTargetId || '').trim() || null;
      const rawIdentityId = data?.identity_id ?? data?.identityId ?? data?.sender_identity_id;
      const identityId = String(rawIdentityId || '').trim() || null;
      const rawIdentityVariantId = data?.identity_variant_id ?? data?.identityVariantId ?? data?.sender_identity_variant_id;
      const identityVariantId = String(rawIdentityVariantId || '').trim() || null;
      const rawIcMode = String(data?.ic_mode ?? data?.icMode ?? 'ic').toLowerCase();
      this.cacheRevokedDraft({
        messageId: resultMessageId,
        channelId: resultChannelId,
        content,
        mode: data?.mode === 'rich' ? 'rich' : detectRevokedDraftMode(content),
        isWhisper: Boolean(data?.is_whisper ?? data?.isWhisper),
        whisperTargetId,
        icMode: rawIcMode === 'ooc' ? 'ooc' : 'ic',
        identityId,
        identityVariantId,
      });
      return this.getRevokedDraft(resultChannelId, resultMessageId);
    },

    async interactWithWidget(messageId: string, widgetIndex: number, operation: 'rotate' | 'reveal' = 'rotate') {
      if (this.connectState !== 'connected') return
      await this.sendAPI('widget.interact', {
        message_id: messageId,
        widget_index: widgetIndex,
        operation,
      })
    },

    async messageGetById(channel_id: string, message_id: string): Promise<{ id: string; channel_id: string; created_at: number; display_order: number } | null> {
      const resp = await this.sendAPI<{ data: { id: string; channel_id: string; created_at: number; display_order: number } | null }>('message.get', { channel_id, message_id });
      return (resp as any)?.data || null;
    },

    async messageFirst(channel_id: string): Promise<{ id: string; channel_id: string; created_at: number; display_order: number } | null> {
      const resp = await this.sendAPI<{ data: { id: string; channel_id: string; created_at: number; display_order: number } | null }>('message.first', { channel_id } as APIMessage);
      return (resp as any)?.data || null;
    },

    async messageContext(
      channel_id: string,
      message_id: string,
      options?: {
        before?: number;
        after?: number;
        includeArchived?: boolean;
        includeOoc?: boolean;
        icOnly?: boolean;
      }
    ): Promise<{
      data: any[];
      target_id?: string;
      before_cursor?: string;
      after_cursor?: string;
      has_more_before?: boolean;
      has_more_after?: boolean;
      not_found_reason?: 'deleted' | 'no_permission' | 'not_exists' | string;
    } | null> {
      const payload: Record<string, any> = {
        channel_id,
        message_id,
      };
      if (typeof options?.before === 'number') {
        payload.before = options.before;
      }
      if (typeof options?.after === 'number') {
        payload.after = options.after;
      }
      if (typeof options?.includeArchived === 'boolean') {
        payload.include_archived = options.includeArchived;
      }
      if (typeof options?.includeOoc === 'boolean') {
        payload.include_ooc = options.includeOoc;
      }
      if (typeof options?.icOnly === 'boolean') {
        payload.ic_only = options.icOnly;
      }
      const resp = await this.sendAPI<{ data: any }>('message.context', payload as APIMessage);
      return (resp as any)?.data || null;
    },

    async messageUpdate(channel_id: string, message_id: string, content: string, options?: { icMode?: 'ic' | 'ooc'; identityId?: string | null; identityVariantId?: string | null; whisperTargetIds?: string[] }) {
      const payload: Record<string, any> = { channel_id, message_id, content };
      if (options?.icMode) {
        payload.ic_mode = options.icMode;
      }
      if (options && 'identityId' in options) {
        payload.identity_id = options.identityId ?? '';
      }
      if (options && 'identityVariantId' in options) {
        payload.identity_variant_id = options.identityVariantId ?? '';
      }
      if (options && 'whisperTargetIds' in options) {
        const whisperTargetIds = Array.from(new Set((options.whisperTargetIds || []).map((id) => String(id || '').trim()).filter(Boolean)));
        payload.whisper_to_ids = whisperTargetIds;
      }
      const resp = await this.sendAPI<{ data: { message: SatoriMessage }, err?: string }>('message.update', payload);
      if ((resp as any)?.err) {
        throw new Error((resp as any).err);
      }
      return (resp as any).data?.message;
    },

    getMessageReactions(messageId: string): MessageReaction[] {
      return this.messageReactions[messageId] || [];
    },

    async fetchMessageReactions(messageId: string, options?: { force?: boolean }) {
      if (!messageId) return [];
      const force = options?.force === true;
      if (!force && (this.messageReactionLoaded[messageId] || this.messageReactionLoading[messageId])) {
        return this.messageReactions[messageId] || [];
      }
      this.messageReactionLoading[messageId] = true;
      try {
        const resp = await api.get(`api/v1/messages/${messageId}/reactions`);
        const items = resp?.data?.items || [];
        this.setMessageReactions(messageId, items);
        return items;
      } finally {
        this.messageReactionLoading[messageId] = false;
      }
    },

    setMessageReactions(messageId: string, items: MessageReaction[]) {
      this.messageReactions[messageId] = Array.isArray(items) ? items : [];
      this.messageReactionLoaded[messageId] = true;
    },

    async addReaction(messageId: string, emoji: string) {
      const normalized = emoji?.trim();
      if (!messageId || !normalized) return;
      const identityId = this.getActiveIdentityId(this.curChannel?.id);
      const payload: Record<string, any> = { emoji: normalized };
      if (identityId) {
        payload.identity_id = identityId;
      }
      this.optimisticAddReaction(messageId, normalized);
      try {
        const resp = await api.post(`api/v1/messages/${messageId}/reactions`, payload);
        this.updateReactionFromServer(messageId, resp?.data);
      } catch (error) {
        await this.fetchMessageReactions(messageId, { force: true });
        throw error;
      }
    },

    async removeReaction(messageId: string, emoji: string) {
      const normalized = emoji?.trim();
      if (!messageId || !normalized) return;
      const identityId = this.getActiveIdentityId(this.curChannel?.id);
      const payload: Record<string, any> = { emoji: normalized };
      if (identityId) {
        payload.identity_id = identityId;
      }
      this.optimisticRemoveReaction(messageId, normalized);
      try {
        const resp = await api.delete(`api/v1/messages/${messageId}/reactions`, { data: payload });
        this.updateReactionFromServer(messageId, resp?.data);
      } catch (error) {
        await this.fetchMessageReactions(messageId, { force: true });
        throw error;
      }
    },

    optimisticAddReaction(messageId: string, emoji: string) {
      const reactions = [...(this.messageReactions[messageId] || [])];
      const idx = reactions.findIndex((item) => item.emoji === emoji);
      if (idx >= 0) {
        if (!reactions[idx].meReacted) {
          reactions[idx] = { ...reactions[idx], count: reactions[idx].count + 1, meReacted: true };
        }
      } else {
        reactions.push({ emoji, count: 1, meReacted: true });
      }
      this.messageReactions[messageId] = reactions;
      this.messageReactionLoaded[messageId] = true;
    },

    optimisticRemoveReaction(messageId: string, emoji: string) {
      const reactions = [...(this.messageReactions[messageId] || [])];
      const idx = reactions.findIndex((item) => item.emoji === emoji);
      if (idx >= 0 && reactions[idx].meReacted) {
        const nextCount = reactions[idx].count - 1;
        if (nextCount <= 0) {
          reactions.splice(idx, 1);
        } else {
          reactions[idx] = { ...reactions[idx], count: nextCount, meReacted: false };
        }
        this.messageReactions[messageId] = reactions;
      }
      this.messageReactionLoaded[messageId] = true;
    },

    updateReactionFromServer(messageId: string, payload?: any) {
      const emoji = String(payload?.emoji || '').trim();
      if (!messageId || !emoji) return;
      const count = typeof payload?.count === 'number' ? payload.count : 0;
      const meReacted = !!payload?.meReacted;
      const reactions = [...(this.messageReactions[messageId] || [])];
      const idx = reactions.findIndex((item) => item.emoji === emoji);
      if (count <= 0) {
        if (idx >= 0) {
          reactions.splice(idx, 1);
        }
      } else if (idx >= 0) {
        reactions[idx] = { ...reactions[idx], count, meReacted };
      } else {
        reactions.push({ emoji, count, meReacted });
      }
      this.messageReactions[messageId] = reactions;
      this.messageReactionLoaded[messageId] = true;
    },

    handleReactionEvent(event: MessageReactionEvent) {
      if (!event?.messageId || !event?.emoji) {
        return;
      }
      const reactions = [...(this.messageReactions[event.messageId] || [])];
      const idx = reactions.findIndex((item) => item.emoji === event.emoji);
      const user = useUserStore();
      if (event.action === 'add') {
        if (idx >= 0) {
          reactions[idx] = {
            ...reactions[idx],
            count: event.count,
            meReacted: event.userId === user.info.id ? true : reactions[idx].meReacted,
          };
        } else {
          reactions.push({
            emoji: event.emoji,
            count: event.count,
            meReacted: event.userId === user.info.id,
          });
        }
      } else {
        if (idx >= 0) {
          const next = {
            ...reactions[idx],
            count: event.count,
            meReacted: event.userId === user.info.id ? false : reactions[idx].meReacted,
          };
          if (event.count <= 0) {
            reactions.splice(idx, 1);
          } else {
            reactions[idx] = next;
          }
        }
      }
      this.messageReactions[event.messageId] = reactions;
      this.messageReactionLoaded[event.messageId] = true;
    },

    async messageDisplayOrders(channelId: string, messageIds: string[]): Promise<Array<{ id: string; display_order: number }>> {
      const ids = Array.from(new Set(messageIds.filter(Boolean)));
      const orders: Array<{ id: string; display_order: number }> = [];
      for (let offset = 0; offset < ids.length; offset += 200) {
        const resp = await this.sendAPI<{ data: Array<{ id: string; display_order: number }> }>('message.order.get', {
          channel_id: channelId,
          message_ids: ids.slice(offset, offset + 200),
        } as APIMessage);
        if (!Array.isArray(resp.data)) throw new Error('Failed to refresh message display orders');
        orders.push(...resp.data);
      }
      return orders;
    },

    async messageReorder(channel_id: string, payload: { messageId: string; beforeId?: string; afterId?: string; clientOpId?: string }) {
      const resp = await this.sendAPI('message.reorder', {
        channel_id,
        message_id: payload.messageId,
        before_id: payload.beforeId || '',
        after_id: payload.afterId || '',
        client_op_id: payload.clientOpId || '',
      });
      return resp.data;
    },

    async messageReorderBatch(channel_id: string, payload: { messageIds: string[]; clientOpId?: string }) {
      if (!this.curChannel?.id || !Array.isArray(payload.messageIds) || payload.messageIds.length === 0) {
        return;
      }
      const resp = await this.sendAPI('message.reorder.batch', {
        channel_id,
        message_ids: payload.messageIds,
        client_op_id: payload.clientOpId || '',
      });
      const data = resp?.data as { message_ids?: string[] } | undefined;
      if (!data || !Array.isArray(data.message_ids) || data.message_ids.length === 0) {
        throw new Error('置底失败：未找到目标消息或无权限操作');
      }
      return data;
    },

    async messageForwardBatch(
      sourceChannelId: string,
      payload: {
        messageIds: string[];
        targets: Array<{ channelId: string; identityId?: string; identityVariantId?: string }>;
        clientId?: string;
        whisperConfirmed?: boolean;
      },
    ) {
      const channelId = String(sourceChannelId || '').trim();
      const messageIds = Array.from(new Set((payload.messageIds || []).map((id) => String(id || '').trim()).filter(Boolean)));
      const targets = (payload.targets || [])
        .map((target) => ({
          channel_id: String(target.channelId || '').trim(),
          identity_id: String(target.identityId || '').trim(),
          identity_variant_id: String(target.identityVariantId || '').trim(),
        }))
        .filter((target) => target.channel_id);
      if (!channelId || messageIds.length === 0 || targets.length === 0) {
        throw new Error('转发失败：缺少源消息或目标频道');
      }
      const resp = await this.sendAPI('message.forward.batch', {
        source_channel_id: channelId,
        message_ids: messageIds,
        targets,
        client_id: payload.clientId || nanoid(),
        whisper_confirmed: payload.whisperConfirmed === true,
      }, { timeoutMs: 15_000 });
      const data = resp?.data as { created?: Array<{ message_id?: string }>; failed?: unknown[] } | undefined;
      if (!data || !Array.isArray(data.created) || data.created.length === 0 || (data.failed && data.failed.length > 0)) {
        throw new Error('转发失败：服务端未创建消息');
      }
      return data;
    },

    async messageRelocateBatch(
      channel_id: string,
      payload: { messageIds: string[]; targetMessageId: string; placement?: 'after'; clientOpId?: string },
    ) {
      if (!this.curChannel?.id || !Array.isArray(payload.messageIds) || payload.messageIds.length === 0) {
        return;
      }
      const resp = await this.sendAPI('message.relocate.batch', {
        channel_id,
        message_ids: payload.messageIds,
        target_message_id: payload.targetMessageId,
        placement: payload.placement || 'after',
        client_op_id: payload.clientOpId || '',
      });
      const data = resp?.data as { message_ids?: string[]; target_message_id?: string } | undefined;
      if (!data || !Array.isArray(data.message_ids) || data.message_ids.length === 0 || !data.target_message_id) {
        throw new Error('重定位失败：未找到目标消息或无权限操作');
      }
      return data;
    },

    async messageCreate(
      content: string,
      quote_id?: string,
      whisper_to?: string,
      clientId?: string,
      identityId?: string | null,
      displayOrder?: number,
      whisperTargetIds?: string[],
      typingDurationMs?: number,
      position?: { beforeId?: string; afterId?: string },
      identityVariantId?: string,
      icMode?: 'ic' | 'ooc',
      channelIdOverride?: string,
      ttsAuto = false,
      ttsOverride?: TTSQuickOverride,
    ) {
      const payload: Record<string, any> = {
        channel_id: channelIdOverride || this.curChannel?.id,
        content,
        ic_mode: icMode || this.icMode,
        tts_auto: ttsAuto === true,
        ...(ttsAuto && ttsOverride ? { tts_override: { ...ttsOverride } } : {}),
      };
      if (quote_id) {
        payload.quote_id = quote_id;
      }
      const explicitWhisperIds = Array.isArray(whisperTargetIds)
        ? whisperTargetIds
        : this.whisperTargets.map((target) => target?.id);
      const whisperIds = [
        whisper_to,
        ...explicitWhisperIds,
      ].map((id) => String(id || '').trim()).filter(Boolean) as string[];
      const uniqueWhisperIds = Array.from(new Set(whisperIds));
      if (uniqueWhisperIds.length > 0) {
        payload.whisper_to_ids = uniqueWhisperIds;
        payload.whisper_to = uniqueWhisperIds[0];
      }
      if (clientId) {
        payload.client_id = clientId;
      }
      const resolvedIdentityId = identityId === null ? '' : identityId || this.getActiveIdentityId(this.curChannel?.id);
      if (resolvedIdentityId) {
        payload.identity_id = resolvedIdentityId;
      }
      const resolvedIdentityVariantId = identityId === null ? '' : identityVariantId || this.getActiveIdentityVariantId(this.curChannel?.id, resolvedIdentityId);
      if (resolvedIdentityVariantId) {
        payload.identity_variant_id = resolvedIdentityVariantId;
      }
      if (typeof displayOrder === 'number' && displayOrder > 0) {
        payload.display_order = displayOrder;
      }
      if (position?.beforeId) {
        payload.before_id = position.beforeId;
      }
      if (position?.afterId) {
        payload.after_id = position.afterId;
      }
      if (typeof typingDurationMs === 'number' && Number.isFinite(typingDurationMs) && typingDurationMs > 0) {
        payload.typing_duration_ms = Math.floor(typingDurationMs);
      }
      const resp = await this.sendAPI('message.create', payload, { timeoutMs: 5_000 });
      const message = resp?.data;
      if (!message || typeof message !== 'object') {
        return null;
      }
      return message;
    },

    async messageTyping(
      state: 'indicator' | 'content' | 'silent',
      content: string,
      channelId?: string,
      extra?: {
        mode?: string;
        messageId?: string;
        whisperTo?: string;
        icMode?: 'ic' | 'ooc';
        orderKey?: number;
        identityId?: string | null;
        identityVariantId?: string | null;
        /** 同一份输入草稿的标识，仅用于关联预览与停止事件。 */
        draftId?: string;
        /** 草稿已输入时长（本机单调计时），服务端换算为服务端时间的输入起点。 */
        draftElapsedMs?: number;
        /** 草稿明确落位；新客户端每次输入更新都携带，auto 表示明确恢复自动。 */
        placement?: { mode: 'auto' } | { mode: 'before' | 'after'; messageId: string };
      },
    ) {
      const targetChannelId = channelId || this.curChannel?.id;
      if (!targetChannelId) {
        return;
      }
      try {
        const payload: Record<string, any> = {
          channel_id: targetChannelId,
          state,
          enabled: state === 'content',
          content,
        };
        if (extra?.mode) {
          payload.mode = extra.mode;
        }
        if (extra?.messageId) {
          payload.message_id = extra.messageId;
        }
        if (extra?.icMode) {
          payload.ic_mode = extra.icMode;
        }
        let whisperTargetId: string | null | undefined = extra?.whisperTo;
        if (!whisperTargetId && this.whisperTargets[0]?.id) {
          whisperTargetId = this.whisperTargets[0].id;
        }
        if (!whisperTargetId && extra?.messageId && this.editing?.messageId === extra.messageId && this.editing?.whisperTargetId) {
          whisperTargetId = this.editing.whisperTargetId;
        }
        if (!whisperTargetId && extra?.mode === 'editing' && this.editing?.whisperTargetId) {
          whisperTargetId = this.editing.whisperTargetId;
        }
        if (whisperTargetId) {
          payload.whisper_to = whisperTargetId;
        }
        const resolvedIdentityId = String(extra?.identityId || '').trim() || this.getActiveIdentityId(targetChannelId);
        if (resolvedIdentityId) {
          payload.identity_id = resolvedIdentityId;
        }
        const resolvedIdentityVariantId = String(extra?.identityVariantId || '').trim()
          || this.getActiveIdentityVariantId(targetChannelId, resolvedIdentityId);
        if (resolvedIdentityVariantId) {
          payload.identity_variant_id = resolvedIdentityVariantId;
        }
        if (typeof extra?.orderKey === 'number' && Number.isFinite(extra.orderKey) && extra.orderKey > 0) {
          payload.order_key = extra.orderKey;
        }
        if (extra?.draftId) {
          payload.draft_id = extra.draftId;
        }
        if (typeof extra?.draftElapsedMs === 'number' && Number.isFinite(extra.draftElapsedMs) && extra.draftElapsedMs >= 0) {
          payload.draft_elapsed_ms = Math.floor(extra.draftElapsedMs);
        }
        if (extra?.placement) {
          payload.placement = extra.placement.mode === 'auto'
            ? { mode: 'auto' }
            : { mode: extra.placement.mode, message_id: extra.placement.messageId };
        }
        const debugEnabled =
          typeof window !== 'undefined' &&
          (window as any).__SC_DEBUG_TYPING__ === true;
        if (debugEnabled) {
          console.debug(
            '[chat:messageTyping]',
            'state=', payload.state,
            'mode=', payload.mode,
            'channel=', payload.channel_id,
            'messageId=', payload.message_id,
            'identityId=', payload.identity_id || '(none)',
            'identityVariantId=', payload.identity_variant_id || '(none)',
            'contentSample=',
            typeof payload.content === 'string' ? payload.content.slice(0, 20) : payload.content,
          );
        }
        await this.sendAPI('message.typing', payload as APIMessage);
      } catch (error) {
        console.warn('message.typing 调用失败', error);
      }
    },

    toggleWhisperTarget(target: User) {
      const index = this.whisperTargets.findIndex((item) => item.id === target.id);
      if (index > -1) {
        this.whisperTargets.splice(index, 1);
        return;
      }
      this.whisperTargets.push(target);
    },

    addWhisperTarget(target: User) {
      this.whisperTargets = addWhisperTargetUnique(this.whisperTargets, target);
    },

    removeWhisperTarget(target: User) {
      this.whisperTargets = this.whisperTargets.filter((item) => item.id !== target.id);
    },

    clearWhisperTargets() {
      this.whisperTargets = [];
    },

    // 一次性替换接收人列表（按 id 去重），避免逐个清空/添加暴露中间状态。
    setWhisperTargets(targets: User[]) {
      this.whisperTargets = targets.reduce<User[]>((next, target) => addWhisperTargetUnique(next, target), []);
    },

    confirmWhisperTargets() {
      // 保留已选目标，仅关闭面板
    },

    startEditingMessage(payload: { messageId: string; channelId: string; originalContent: string; draft: string; mode?: 'plain' | 'rich'; isWhisper?: boolean; whisperTargetId?: string | null; whisperTargets?: User[]; icMode?: 'ic' | 'ooc'; identityId?: string | null; identityVariantId?: string | null; identitySnapshot?: EditingIdentitySnapshot | null }) {
      const normalizedIdentityId = typeof payload.identityId === 'undefined' ? null : (payload.identityId || null);
      const normalizedIdentityVariantId = typeof payload.identityVariantId === 'undefined' ? null : (payload.identityVariantId || null);
      const normalizedWhisperTargets = Array.isArray(payload.whisperTargets)
        ? payload.whisperTargets
          .filter((target) => target?.id)
          .map((target) => ({ ...target }))
        : [];
      const previousActiveIdentity = payload.channelId ? this.getActiveIdentityId(payload.channelId) : '';
      this.editing = {
        ...payload,
        whisperTargets: normalizedWhisperTargets,
        whisperTargetId: payload.whisperTargetId || normalizedWhisperTargets[0]?.id || null,
        identityId: normalizedIdentityId,
        identityVariantId: normalizedIdentityVariantId,
        initialIdentityId: normalizedIdentityId,
        initialIdentityVariantId: normalizedIdentityVariantId,
        identitySnapshot: payload.identitySnapshot ? { ...payload.identitySnapshot } : null,
        activeIdentityBackup: previousActiveIdentity || null,
      };
    },

    updateEditingDraft(draft: string) {
      if (this.editing) {
        this.editing.draft = draft;
      }
    },

    updateEditingIcMode(mode: 'ic' | 'ooc') {
      if (this.editing) {
        this.editing.icMode = mode;
        // 同步切换编辑状态中的角色（场内外绑定能力）
        const display = useDisplayStore();
        if (display.settings.autoSwitchRoleOnIcOocToggle) {
          const channelId = this.editing.channelId;
          if (channelId) {
            const config = this.getChannelIcOocRoleConfig(channelId);
            const targetRoleId = mode === 'ic' ? config.icRoleId : config.oocRoleId;
            if (targetRoleId) {
              const identities = this.channelIdentities[channelId] || [];
              const targetRole = identities.find((identity) => identity.id === targetRoleId);
              if (targetRole) {
                this.updateEditingIdentity(targetRoleId);
              }
            }
          }
        }
      }
    },

    updateEditingIdentity(identityId?: string | null) {
      if (this.editing) {
        const nextIdentityId = identityId || null;
        const previousIdentityId = this.editing.identityId || null;
        this.editing.identityId = nextIdentityId;
        if (!nextIdentityId || previousIdentityId !== nextIdentityId) {
          this.editing.identityVariantId = null;
        }
      }
    },

    updateEditingIdentityVariant(identityVariantId?: string | null) {
      if (this.editing) {
        this.editing.identityVariantId = identityVariantId || null;
      }
    },

    restoreEditingIdentity() {
      if (!this.editing?.channelId) {
        return;
      }
      const fallback = this.editing.activeIdentityBackup ?? '';
      this.setActiveIdentity(this.editing.channelId, fallback);
    },

    cancelEditing() {
      if (this.editing) {
        this.restoreEditingIdentity();
      }
      this.clearWhisperTargets();
      this.editing = null;
    },

    isEditingMessage(messageId?: string | null) {
      return !!(this.editing && messageId && this.editing.messageId === messageId);
    },

    // friend

    async ChannelPrivateList() {
      if (this.observerMode) {
        this.channelTreePrivate = [];
        this.channelTreePrivateReady = true;
        return this.channelTreePrivate;
      }
      try {
        const resp = await this.sendAPI<{ data: { data: SChannel[] } }>('channel.private.list', {});
        this.channelTreePrivate = resp?.data.data || [];
        return this.channelTreePrivate;
      } finally {
        this.channelTreePrivateReady = true;
      }
    },

    // 好友相关的API
    // 获取试图加我好友的人
    async friendRequestList() {
      const resp = await this.sendAPI<{ data: { data: FriendRequestModel[] } }>('friend.request.list', {});
      return resp?.data.data;
    },

    // 删除好友
    async friendDelete(userId: string) {
      const resp = await this.sendAPI<{ data: any }>('friend.delete', { 'user_id': userId });
      return resp?.data;
    },

    // 获取我正在试图加好友的人
    async friendRequestingList() {
      const resp = await this.sendAPI<{ data: { data: FriendRequestModel[] } }>('friend.request.sender.list', {});
      return resp?.data.data;
    },

    // 通过好友审批
    async friendRequestApprove(requestId: string, accept = true) {
      const resp = await this.sendAPI<{ data: boolean }>('friend.approve', {
        "message_id": requestId,
        "approve": accept,
        // "comment"
      });
      return resp?.data;
    },

    // 获取未读信息
    async channelUnreadCount(worldId?: string) {
      if (this.observerMode) {
        return { counts: {}, mentions: {} };
      }
      const payload: { world_id?: string } = {};
      if (worldId) {
        payload.world_id = worldId;
      }
      const resp = await this.sendAPI<{ data: ChannelUnreadStatePayload | Record<string, number> }>('unread.count', payload);
      return normalizeChannelUnreadStatePayload(resp?.data);
    },

    async friendRequestCreate(senderId: string, receiverId: string, note: string = '') {
      const resp = await this.sendAPI<{ data: { status: number } }>('friend.request.create', {
        senderId,
        receiverId,
        note,
      });
      return resp?.data;
    },

    // 频道设置
    async channelRoleList(id: string, params?: { page?: number; pageSize?: number; aggregate?: boolean }) {
      const shouldAggregate = params?.aggregate ?? (params?.page == null && params?.pageSize == null);
      if (!shouldAggregate) {
        const resp = await api.get<PaginationListResponse<ChannelRoleModel>>('api/v1/channel-role-list', {
          params: {
            id,
            page: params?.page,
            pageSize: params?.pageSize,
          },
        });
        return resp;
      }

      const pageSize = 200;
      let page = 1;
      let total = 0;
      let firstResp: Awaited<ReturnType<typeof api.get<PaginationListResponse<ChannelRoleModel>>>> | null = null;
      const roleMap = new Map<string, ChannelRoleModel>();

      while (true) {
        const resp = await api.get<PaginationListResponse<ChannelRoleModel>>('api/v1/channel-role-list', {
          params: { id, page, pageSize },
        });
        if (!firstResp) {
          firstResp = resp;
        }
        const items = resp.data?.items || [];
        total = resp.data?.total ?? items.length;
        for (const item of items) {
          if (item?.id) {
            roleMap.set(item.id, item);
          }
        }
        if (!items.length || roleMap.size >= total) {
          break;
        }
        page += 1;
      }

      if (!firstResp) {
        return await api.get<PaginationListResponse<ChannelRoleModel>>('api/v1/channel-role-list', {
          params: { id, page: 1, pageSize },
        });
      }

      const items = Array.from(roleMap.values());
      return {
        ...firstResp,
        data: {
          ...firstResp.data,
          items,
          page: 1,
          pageSize: items.length || pageSize,
          total: Math.max(total, items.length),
        },
      };
    },

    // 频道设置
    async channelMemberList(id: string, params?: { page?: number; pageSize?: number }) {
      const resp = await api.get<PaginationListResponse<UserRoleModel>>('api/v1/channel-member-list', {
        params: {
          id,
          page: params?.page,
          pageSize: params?.pageSize,
        },
      });
      return resp;
    },

    async channelMemberListAll(id: string, pageSize = 200) {
      let page = 1;
      let total = 0;
      let firstResp: Awaited<ReturnType<typeof api.get<PaginationListResponse<UserRoleModel>>>> | null = null;
      const itemMap = new Map<string, UserRoleModel>();

      while (true) {
        const resp = await api.get<PaginationListResponse<UserRoleModel>>('api/v1/channel-member-list', {
          params: { id, page, pageSize },
        });
        if (!firstResp) {
          firstResp = resp;
        }
        const items = resp.data?.items || [];
        total = resp.data?.total ?? items.length;
        for (const item of items) {
          if (item?.id) {
            itemMap.set(item.id, item);
          }
        }
        if (!items.length || itemMap.size >= total) {
          break;
        }
        page += 1;
      }

      if (!firstResp) {
        return await api.get<PaginationListResponse<UserRoleModel>>('api/v1/channel-member-list', {
          params: { id, page: 1, pageSize },
        });
      }

      const items = Array.from(itemMap.values());
      return {
        ...firstResp,
        data: {
          ...firstResp.data,
          items,
          page: 1,
          pageSize: items.length || pageSize,
          total: Math.max(total, items.length),
        },
      };
    },

    async channelMemberCandidates(channelId: string, params?: { page?: number; pageSize?: number; keyword?: string; roleKey?: string; includeSpectator?: boolean; excludeExisting?: boolean }) {
      const resp = await api.get<ChannelMemberCandidatesResponse>(`api/v1/channels/${channelId}/member-candidates`, {
        params: {
          page: params?.page,
          pageSize: params?.pageSize,
          keyword: params?.keyword,
          roleKey: params?.roleKey,
          includeSpectator: params?.includeSpectator,
          excludeExisting: params?.excludeExisting,
        },
      });
      return resp.data;
    },

    async channelMemberOptions(channelId: string) {
      if (!channelId) {
        return { items: [], total: 0 };
      }
      const resp = await api.get<{ items: Array<{ id: string; label: string }>; total: number }>(
        `api/v1/channels/${channelId}/member-options`,
      );
      return resp.data;
    },

    async channelSpeakerOptions(channelId: string) {
      if (!channelId) {
        return { items: [], total: 0 };
      }
      const observerMode = this.observerMode;
      const observerSlug = observerMode ? String(this.observerSlug || '').trim() : '';
      const endpoint = observerMode
        ? `api/v1/public/ob/channels/${channelId}/speaker-options`
        : `api/v1/channels/${channelId}/speaker-options`;
      const resp = await api.get<{ items: Array<{ id: string; label: string; color?: string }>; total: number }>(
        endpoint,
        { params: observerMode ? { ob_slug: observerSlug } : undefined },
      );
      return resp.data;
    },

    async channelExportColorProfileGet(channelId: string) {
      if (!channelId) {
        return {
          channelId: '',
          exists: false,
          colors: {} as Record<string, string>,
          profiles: {} as Record<string, { color?: string; name?: string; originalName?: string }>,
        };
      }
      const resp = await api.get<{
        channelId: string;
        exists: boolean;
        colors: Record<string, string>;
        profiles: Record<string, { color?: string; name?: string; originalName?: string }>;
        updatedAt?: number;
      }>(`api/v1/channels/${channelId}/export-color-profile`);
      return resp.data;
    },

    async channelExportColorProfileUpsert(
      channelId: string,
      profiles: Record<string, { color?: string; name?: string; originalName?: string }>,
    ) {
      if (!channelId) {
        throw new Error('缺少频道 ID');
      }
      const resp = await api.post<{
        channelId: string;
        exists: boolean;
        colors: Record<string, string>;
        profiles: Record<string, { color?: string; name?: string; originalName?: string }>;
        updatedAt?: number;
      }>(`api/v1/channels/${channelId}/export-color-profile`, { profiles });
      return resp.data;
    },

    async channelExportColorProfileDelete(channelId: string) {
      if (!channelId) {
        throw new Error('缺少频道 ID');
      }
      const resp = await api.delete<{
        channelId: string;
        exists: boolean;
        colors: Record<string, string>;
        success: boolean;
      }>(`api/v1/channels/${channelId}/export-color-profile`);
      return resp.data;
    },

    async channelSpeakerRoleOptions(channelId: string) {
      if (!channelId) {
        return { items: [], total: 0 };
      }
      const resp = await api.get<{ items: Array<{ id: string; label: string }>; total: number }>(
        `api/v1/channels/${channelId}/speaker-role-options`,
      );
      return resp.data;
    },

    // 添加用户角色
    async userRoleLink(roleId: string, userIds: string[]) {
      const resp = await api.post<{ data: boolean }>('api/v1/user-role-link', { roleId, userIds });
      return resp?.data;
    },

    // 移除用户角色
    async userRoleUnlink(roleId: string, userIds: string[]) {
      const resp = await api.post<{ message: string; removedCount: number }>('api/v1/user-role-unlink', { roleId, userIds });
      return resp?.data;
    },

    async channelAddWorldMembers(channelId: string, payload?: { includeSpectator?: boolean }) {
      const resp = await api.post<ChannelAddWorldMembersResponse>(`api/v1/channels/${channelId}/add-world-members`, payload || {});
      return resp.data;
    },

    async friendList() {
      const resp = await api.get<PaginationListResponse<FriendInfo>>('api/v1/friend-list', {});
      return resp?.data;
    },

    async botList(forceReload = false) {
      if (!forceReload && this.botListCache) {
        return this.botListCache;
      }
      const resp = await api.get<PaginationListResponse<UserInfo>>('api/v1/bot-list', {});
      if (resp?.data) {
        const items = (resp.data.items || []).map((item: any) => ({
          ...item,
          avatar: item.avatar || item.avatarAttachmentId || item.avatar_id || item.avatarId || item.avatar_attachment_id || '',
        }));
        this.botListCache = {
          ...resp.data,
          items,
        };
        this.botListCacheUpdatedAt = Date.now();
        return this.botListCache;
      }
      return resp?.data;
    },

    async botInteract(channelId: string, command: string, options?: { timeoutMs?: number; legacyQuiet?: boolean }) {
      const normalizedChannelId = String(channelId || '').trim();
      const normalizedCommand = String(command || '').trim();
      if (!normalizedChannelId) {
        throw new Error('缺少频道 ID');
      }
      if (!normalizedCommand) {
        throw new Error('缺少指令内容');
      }
      const requestedTimeout = options?.timeoutMs ?? 5_000;
      const finiteTimeout = Number.isFinite(requestedTimeout) ? Math.trunc(requestedTimeout) : 5_000;
      const serverTimeoutMs = Math.min(15_000, Math.max(1_000, finiteTimeout));
      const quietExtraMs = options?.legacyQuiet === true ? 5_000 : 0;
      const resp = await this.sendAPI<{
        data?: {
          ok: boolean;
          request_id: string;
          matched_by: 'structured' | 'quote' | 'context';
          content: string;
          data: unknown;
        };
      }>('bot.interact', {
        channel_id: normalizedChannelId,
        command: normalizedCommand,
        timeout_ms: serverTimeoutMs,
        legacy_quiet: options?.legacyQuiet === true,
      } as APIMessage, { timeoutMs: serverTimeoutMs + quietExtraMs + 2_000 });
      return resp.data;
    },

    async botNicknameSyncDispatch(channelId: string, command: string) {
      const normalizedChannelId = String(channelId || '').trim();
      const normalizedCommand = String(command || '').trim();
      if (!normalizedChannelId) {
        throw new Error('缺少频道 ID');
      }
      if (!normalizedCommand) {
        throw new Error('缺少指令内容');
      }
      const resp = await this.sendAPI<{ data?: { ok?: boolean } }>('bot.nickname_sync.dispatch', {
        channel_id: normalizedChannelId,
        command: normalizedCommand,
      } as APIMessage);
      if (resp?.data?.ok !== true) {
        throw new Error('BOT 昵称同步失败');
      }
      return resp.data;
    },

    invalidateBotListCache() {
      this.botListCache = null;
      this.botListCacheUpdatedAt = 0;
    },

    async channelInfoGet(id: string) {
      const resp = await api.get<{ item: SChannel }>(`api/v1/channel-info`, { params: { id } });
      return resp?.data;
    },

    // 编辑频道信息
    async channelInfoEdit(id: string, updates: {
      name?: string;
      note?: string;
      permType?: string;
      sortOrder?: number;
    }) {
      const resp = await api.post<{ message: string }>(`api/v1/channel-info-edit`, updates, { params: { id } });
      return resp?.data;
    },

    async channelMove(channelId: string, parentId?: string | null) {
      const resp = await api.post<{ message: string }>(`api/v1/channels/${channelId}/move`, {
        parentId: parentId || '',
      });
      return resp?.data;
    },

    // 编辑频道背景
    async channelBackgroundEdit(id: string, updates: {
      backgroundAttachmentId?: string;
      backgroundSettings?: string;
    }) {
      const resp = await api.post<{ message: string }>(`api/v1/channel-background-edit`, updates, { params: { id } });
      if (this.curChannel?.id === id) {
        const channelResp = await this.channelInfoGet(id);
        if (channelResp?.item) {
          this.patchChannelAttributes(id, {
            backgroundAttachmentId: channelResp.item.backgroundAttachmentId,
            backgroundSettings: channelResp.item.backgroundSettings,
          });
        }
      }
      return resp?.data;
    },

    async channelDissolve(channelId: string) {
      if (!channelId) {
        throw new Error('缺少频道ID');
      }
      const wasCurrent = this.curChannel?.id === channelId;
      const worldId = this.currentWorldId;
      await api.delete(`api/v1/channels/${channelId}`);
      if (wasCurrent) {
        this.clearCurrentChannelContext('channelDissolve:currentChannelDeleted');
      }
      await this.channelList(worldId, true, { autoSwitch: !wasCurrent });
      const fallbackChannelId = findFirstEnterableChannel(this.channelTree)?.id || '';
      if (wasCurrent && fallbackChannelId) {
        await this.channelSwitchTo(fallbackChannelId);
      }
    },

    clearCurrentChannelContext(reason = '') {
      const previousChannelId = this.curChannel?.id || '';
      this.curChannel = null;
      this.curMember = null;
      this.curChannelUsers = [];
      this.whisperTargets = [];
      this.firstUnreadInfo = null;
      this.temporaryArchivedChannel = null;
      chatEvent.emit('channel-context-cleared', {
        type: 'channel-context-cleared',
        argv: { previousChannelId, reason },
      } as any);
    },

    // 频道归档
    async archiveChannels(channelIds: string[], includeChildren = true) {
      if (!channelIds.length) {
        throw new Error('频道ID列表不能为空');
      }
      const resp = await api.post('api/v1/channels/archive', {
        channelIds,
        includeChildren,
      });
      // 刷新频道列表
      if (this.currentWorldId) {
        await this.channelList(this.currentWorldId, true);
      }
      return resp.data;
    },

    // 恢复归档频道
    async unarchiveChannels(channelIds: string[], includeChildren = true) {
      if (!channelIds.length) {
        throw new Error('频道ID列表不能为空');
      }
      const resp = await api.post('api/v1/channels/unarchive', {
        channelIds,
        includeChildren,
      });
      // 刷新频道列表
      if (this.currentWorldId) {
        await this.channelList(this.currentWorldId, true);
      }
      return resp.data;
    },

    // 永久删除归档频道
    async deleteArchivedChannels(channelIds: string[], confirmToken: string) {
      if (!channelIds.length) {
        throw new Error('频道ID列表不能为空');
      }
      const resp = await api.delete('api/v1/channels/archived', {
        data: {
          channelIds,
          confirmToken,
        },
      });
      return resp.data;
    },

    // 获取归档频道列表
    async getArchivedChannels(
      worldId: string,
      params?: { keyword?: string; page?: number; pageSize?: number },
    ): Promise<{ items: any[]; total: number; canManage: boolean; canDelete: boolean }> {
      if (!worldId) {
        throw new Error('世界ID不能为空');
      }
      const resp = await api.get(`api/v1/worlds/${worldId}/archived-channels`, {
        params: {
          keyword: params?.keyword,
          page: params?.page,
          pageSize: params?.pageSize,
        },
      });
      return resp.data;
    },

    // 获取频道权限树
    async channelPermTree() {
      const resp = await api.get<{ items: PermTreeNode[] }>('api/v1/channel-perm-tree');
      return resp?.data;
    },

    // 获取系统权限树
    async systemPermTree() {
      const resp = await api.get<{ items: any }>('api/v1/system-perm-tree');
      return resp?.data;
    },

    // 获取频道角色权限
    async channelRolePermsGet(channelId: string, roleId: string) {
      const resp = await api.get<{ data: any }>('api/v1/channel-role-perms', { params: { channelId, roleId } });
      return resp?.data;
    },

    // 批量获取频道角色权限
    async channelRolePermsBatch(roleIds: string[]) {
      const ids = Array.from(new Set((roleIds || []).map(id => id?.trim()).filter(Boolean)));
      if (ids.length === 0) {
        return { data: {} as Record<string, string[]> };
      }
      const resp = await api.post<{ data: Record<string, string[]> }>('api/v1/channel-role-perms-batch', { roleIds: ids });
      return resp?.data;
    },

    // 更新频道角色权限
    async rolePermsSet(roleId: string, permissions: string[]) {
      const resp = await api.post<{ data: boolean }>('api/v1/role-perms-apply', {
        roleId,
        permissions
      });
      return resp?.data;
    },

    // 获取可 @ 成员列表
    async fetchMentionableMembers(channelId: string, icMode?: 'ic' | 'ooc') {
      if (!channelId || channelId.length > 30) {
        return { items: [], total: 0, canAtAll: false };
      }
      const resp = await api.get<{
        items: Array<{
          userId: string;
          displayName: string;
          color: string;
          avatar: string;
          identityId?: string;
          identityType: 'ic' | 'ooc' | 'user';
        }>;
        total: number;
        canAtAll: boolean;
      }>(`api/v1/channels/${channelId}/mentionable-members-all`, {
        params: icMode ? { icMode } : undefined,
      });
      return resp.data;
    },

    async fetchWhisperCandidates(channelId: string) {
      if (!channelId || channelId.length > 30) {
        return { items: [], total: 0 };
      }
      const resp = await api.get<{
        items: Array<{
          userId: string;
          userDisplayName: string;
          userColor?: string;
          avatar: string;
          icIdentityId?: string;
          icDisplayName?: string;
          icColor?: string;
          icAvatar?: string;
          oocIdentityId?: string;
          oocDisplayName?: string;
          oocColor?: string;
          oocAvatar?: string;
        }>;
        total: number;
      }>(`api/v1/channels/${channelId}/whisper-candidates`);
      return resp.data;
    },

    async eventDispatch(e: Event) {
      if (e.type === 'audio-state-updated') {
        const audioPayload = (e as any).audioState as AudioPlaybackStatePayload | undefined;
        if (audioPayload) {
          const audioStudio = useAudioStudioStore();
          await audioStudio.handleRemotePlaybackEvent(audioPayload);
        }
      }
      chatEvent.emit(e.type as any, e);
    },

    // 新增方法
    setIcMode(
      mode: 'ic' | 'ooc',
      channelId?: string,
      targetUserId?: string | null,
      options?: { persist?: boolean },
    ) {
      const normalizedMode = normalizeStoredChannelIcOocMode(mode);
      this.icMode = normalizedMode;
      const targetChannelId = String(channelId || this.curChannel?.id || '').trim();
      if (!targetChannelId) {
        return;
      }
      const scopeKey = this.resolveChannelIdentityScopeKey(targetChannelId, targetUserId);
      if (!scopeKey) {
        return;
      }
      if (options?.persist !== false) {
        writeChannelIcOocModeToStorage(scopeKey, normalizedMode);
      }
    },

    markGatewayActivity() {
      this.lastGatewayAckAt = Date.now();
      clearForegroundProbeTimer();
    },

    recoverConnectionOnForeground(reason = 'foreground-resume') {
      if (typeof window === 'undefined') {
        return;
      }
      if (typeof document !== 'undefined' && document.visibilityState === 'hidden') {
        return;
      }
      const now = Date.now();
      if (now - wsLastForegroundRecoverAt < WS_FOREGROUND_RECOVERY_DEBOUNCE_MS) {
        return;
      }
      wsLastForegroundRecoverAt = now;

      if (this.connectState === 'connecting') {
        return;
      }

      if (!this.subject || this.connectState !== 'connected') {
        if (this.subject) {
          this.disconnect(`foreground force reconnect:${reason}`);
        }
        clearWsReconnectTimer(this);
        this.connect();
        return;
      }

      const probeStartAt = Date.now();
      try {
        this.sendPresencePing(true);
        this.measureLatency();
      } catch (error) {
        console.warn('[WS] foreground probe send failed, reconnecting', { reason, error });
        this.disconnect(`foreground probe send failed:${reason}`);
        this.connect();
        return;
      }
      clearForegroundProbeTimer();
      wsForegroundProbeTimer = window.setTimeout(() => {
        if (this.connectState !== 'connected') {
          return;
        }
        if (this.lastGatewayAckAt >= probeStartAt) {
          return;
        }
        console.warn('[WS] foreground probe timeout, reconnecting', {
          reason,
          probeStartAt,
          lastGatewayAckAt: this.lastGatewayAckAt,
        });
        this.disconnect(`foreground probe timeout:${reason}`);
        this.connect();
      }, WS_FOREGROUND_PROBE_TIMEOUT_MS);
    },

    startPingLoop() {
      if (typeof window === 'undefined' || pingTimer) {
        return;
      }
      pingTimer = window.setInterval(() => {
        this.sendPresencePing();
      }, 5000);
      this.startLatencyProbeLoop();
    },

    stopPingLoop() {
      if (pingTimer) {
        clearInterval(pingTimer);
        pingTimer = null;
      }
      this.stopLatencyProbeLoop();
    },

    startLatencyProbeLoop() {
      if (typeof window === 'undefined' || latencyTimer) {
        return;
      }
      this.measureLatency();
      latencyTimer = window.setInterval(() => {
        this.measureLatency();
      }, 10000);
    },

    stopLatencyProbeLoop() {
      if (latencyTimer) {
        clearInterval(latencyTimer);
        latencyTimer = null;
      }
      clearPendingLatencyProbes();
    },

    measureLatency() {
      if (!this.subject) {
        return;
      }
      cleanupPendingLatencyProbes();
      const now = Date.now();
      const probeId = nanoid();
      const body = {
        id: probeId,
        clientSentAt: now,
      };
      pendingLatencyProbes[probeId] = now;
      this.subject.next({
        op: 5,
        body,
      });
    },

    handleLatencyResult(payload: any) {
      if (!payload) {
        return;
      }
      const probeId = typeof payload?.id === 'string' ? payload.id : undefined;
      const sentAtFromPending = probeId ? pendingLatencyProbes[probeId] : undefined;
      const fallbackSentAt = typeof payload?.clientSentAt === 'number' ? payload.clientSentAt : undefined;
      const sentAt = typeof sentAtFromPending === 'number' ? sentAtFromPending : fallbackSentAt;
      if (typeof sentAt !== 'number' || sentAt <= 0) {
        return;
      }
      if (probeId) {
        delete pendingLatencyProbes[probeId];
      }
      const now = Date.now();
      const rtt = now - sentAt;
      if (rtt <= 0 || rtt > 60_000) {
        return;
      }
      this.lastLatencyMs = Math.round(rtt);
      const serverSentAt = Number(payload?.serverSentAt);
      if (Number.isFinite(serverSentAt) && serverSentAt > 0) {
        const estimatedServerNow = serverSentAt + Math.floor(rtt / 2);
        this.syncServerTime(estimatedServerNow);
      }
      if (this.curChannel?.id) {
        this.updatePresence(useUserStore().info.id, {
          lastPing: Date.now(),
          latencyMs: this.lastLatencyMs,
          isFocused: this.isAppFocused,
        });
      }
    },

    setFocusState(focused: boolean) {
      const normalized = !!focused;
      if (this.isAppFocused === normalized) {
        return;
      }
      this.isAppFocused = normalized;
      this.sendPresencePing(true);

      // 当窗口获得焦点时，清除网页标题中的新消息提示
      if (normalized) {
        import('./utils').then(({ clearUnreadTitleNotification }) => {
          clearUnreadTitleNotification();
        });
      }
    },

    updatePresence(userId: string, data: { lastPing: number; latencyMs: number; isFocused: boolean }) {
      this.presenceMap = {
        ...this.presenceMap,
        [userId]: data,
      };
    },

    syncServerTime(serverNowMs: number) {
      if (typeof serverNowMs !== 'number' || !Number.isFinite(serverNowMs) || serverNowMs <= 0) {
        return;
      }
      let normalizedServerNowMs = serverNowMs;
      // 兼容秒/毫秒/微秒级时间戳，统一转换为毫秒。
      if (normalizedServerNowMs < 1e11) {
        normalizedServerNowMs *= 1000;
      } else if (normalizedServerNowMs > 1e14) {
        normalizedServerNowMs = Math.floor(normalizedServerNowMs / 1000);
      }
      const measuredOffset = Date.now() - normalizedServerNowMs;
      if (!Number.isFinite(this.serverTimeOffsetMs)) {
        this.serverTimeOffsetMs = measuredOffset;
        return;
      }
      // 偏移突变时直接收敛，避免单位异常导致排序时间漂移。
      if (Math.abs(this.serverTimeOffsetMs - measuredOffset) > 5 * 60 * 1000) {
        this.serverTimeOffsetMs = measuredOffset;
        return;
      }
      const alpha = 0.2;
      this.serverTimeOffsetMs = this.serverTimeOffsetMs * (1 - alpha) + measuredOffset * alpha;
    },

    serverTsToLocal(serverTsMs: number) {
      if (typeof serverTsMs !== 'number' || !Number.isFinite(serverTsMs) || serverTsMs <= 0) {
        return Date.now();
      }
      return serverTsMs + this.serverTimeOffsetMs;
    },

    clearPresenceMap() {
      this.presenceMap = {};
    },

    async sendPresencePing(force = false) {
      if (!this.subject) {
        return;
      }
      const now = Date.now();
      if (!force && this.lastPingSentAt && now - this.lastPingSentAt < 1500) {
        return;
      }
      const user = useUserStore();
      if (!user.token) {
        return;
      }
      const latency = Math.round(this.lastLatencyMs);
      this.lastPingSentAt = now;
      this.subject.next({
        op: 1,
        body: {
          token: user.token,
          focused: this.isAppFocused,
          mobileBrowser: isMobileBrowserRuntime(),
          suppressExternalNotification: shouldSuppressExternalNotification(),
          clientSentAt: now,
          ...(latency > 0 && latency <= 60_000 ? { latency } : {}),
        },
      });
    },

    handlePong() {
      if (!this.lastPingSentAt) {
        return;
      }
      const latency = Date.now() - this.lastPingSentAt;
      if (latency >= 0 && latency <= 60_000) {
        this.lastLatencyMs = latency;
      }
      this.lastPingSentAt = null;
    },

    setFilterState(filters: Partial<{
      icFilter: 'all' | 'ic' | 'ooc';
      showArchived: boolean;
      roleIds: string[];
      whisperOnly: boolean;
      fromTime: number | null;
      toTime: number | null;
    }>) {
      this.filterState = {
        ...this.filterState,
        ...filters,
      };
    },

    // 多选模式相关方法
    enterMultiSelectMode(anchorMessageId?: string) {
      this.multiSelect = {
        active: true,
        selectedIds: new Set(anchorMessageId ? [anchorMessageId] : []),
        rangeAnchorId: anchorMessageId ?? null,
        rangeModeEnabled: false,
        relocate: {
          active: false,
          sourceMessageIds: [],
          targetMessageId: null,
        },
      };
    },

    exitMultiSelectMode() {
      this.multiSelect = null;
    },

    toggleMessageSelection(messageId: string) {
      if (!this.multiSelect) {
        return;
      }
      if (this.multiSelect.relocate.active) {
        return;
      }
      if (this.multiSelect.selectedIds.has(messageId)) {
        this.multiSelect.selectedIds.delete(messageId);
      } else {
        this.multiSelect.selectedIds.add(messageId);
      }
      // 更新锚点为最后操作的消息
      this.multiSelect.rangeAnchorId = messageId;
    },

    setRangeAnchor(messageId: string) {
      if (!this.multiSelect) {
        return;
      }
      this.multiSelect.rangeAnchorId = messageId;
    },

    selectMessagesByIds(messageIds: string[]) {
      if (!this.multiSelect) {
        return;
      }
      messageIds.forEach(id => this.multiSelect!.selectedIds.add(id));
    },

    clearMultiSelection() {
      if (!this.multiSelect) {
        return;
      }
      this.multiSelect.selectedIds.clear();
      this.multiSelect.rangeAnchorId = null;
      this.multiSelect.relocate = {
        active: false,
        sourceMessageIds: [],
        targetMessageId: null,
      };
    },

    isMessageSelected(messageId: string): boolean {
      return this.multiSelect?.selectedIds.has(messageId) ?? false;
    },

    toggleRangeMode() {
      if (!this.multiSelect) return;
      if (this.multiSelect.relocate.active) {
        return;
      }
      this.multiSelect.rangeModeEnabled = !this.multiSelect.rangeModeEnabled;
      // 开启范围模式时清空锚点，等待用户选择起点
      if (this.multiSelect.rangeModeEnabled) {
        this.multiSelect.rangeAnchorId = null;
      }
    },

    startMultiSelectRelocate(sourceMessageIds: string[]) {
      if (!this.multiSelect) {
        return;
      }
      const ids = Array.from(new Set((sourceMessageIds || []).map(id => String(id || '').trim()).filter(Boolean)));
      if (!ids.length) {
        return;
      }
      this.multiSelect.rangeModeEnabled = false;
      this.multiSelect.rangeAnchorId = null;
      this.multiSelect.relocate = {
        active: true,
        sourceMessageIds: ids,
        targetMessageId: null,
      };
    },

    setMultiSelectRelocateTarget(messageId: string | null) {
      if (!this.multiSelect) {
        return;
      }
      this.multiSelect.relocate.targetMessageId = String(messageId || '').trim() || null;
    },

    cancelMultiSelectRelocate() {
      if (!this.multiSelect) {
        return;
      }
      this.multiSelect.relocate = {
        active: false,
        sourceMessageIds: [],
        targetMessageId: null,
      };
    },

    isRelocateSourceMessage(messageId: string): boolean {
      if (!this.multiSelect?.relocate.active) {
        return false;
      }
      return this.multiSelect.relocate.sourceMessageIds.includes(String(messageId || '').trim());
    },

    // 范围选择处理：点击消息时调用
    handleRangeClick(messageId: string, allMessageIds: string[]) {
      if (!this.multiSelect?.rangeModeEnabled) return false;

      if (!this.multiSelect.rangeAnchorId) {
        // 设置起点
        this.multiSelect.rangeAnchorId = messageId;
        this.multiSelect.selectedIds.add(messageId);
        return true;
      } else {
        // 选择起点到当前点之间的所有消息
        const anchorIdx = allMessageIds.indexOf(this.multiSelect.rangeAnchorId);
        const targetIdx = allMessageIds.indexOf(messageId);
        if (anchorIdx >= 0 && targetIdx >= 0) {
          const [start, end] = anchorIdx < targetIdx ? [anchorIdx, targetIdx] : [targetIdx, anchorIdx];
          for (let i = start; i <= end; i++) {
            this.multiSelect.selectedIds.add(allMessageIds[i]);
          }
        }
        // 更新锚点为当前点，支持继续范围选择
        this.multiSelect.rangeAnchorId = messageId;
        return true;
      }
    },

    async archiveMessages(messageIds: string[]) {
      if (!this.curChannel?.id || messageIds.length === 0) return;
      const resp = await this.sendAPI('message.archive', {
        channel_id: this.curChannel.id,
        message_ids: messageIds,
        reason: '整理消息',
      });
      const payload = resp?.data as { message_ids?: string[] } | undefined;
      if (!payload || !Array.isArray(payload.message_ids) || payload.message_ids.length === 0) {
        throw new Error('归档失败：未找到可归档的消息或无权限操作');
      }
      return payload;
    },

    async archiveMessagesBefore(messageId: string) {
      const channelId = this.curChannel?.id;
      const normalizedMessageId = String(messageId || '').trim();
      if (!channelId || !normalizedMessageId) {
        throw new Error('归档失败：缺少频道或目标消息');
      }
      const resp = await this.sendAPI('message.archive.before', {
        channel_id: channelId,
        message_id: normalizedMessageId,
      });
      const archivedCount = resp?.data?.archived_count;
      if (typeof archivedCount !== 'number') {
        throw new Error('归档失败：服务端未返回有效结果');
      }
      return archivedCount;
    },

    async unarchiveMessages(messageIds: string[]) {
      if (!this.curChannel?.id || messageIds.length === 0) return;
      const resp = await this.sendAPI('message.unarchive', {
        channel_id: this.curChannel.id,
        message_ids: messageIds,
      });
      const payload = resp?.data as { message_ids?: string[] } | undefined;
      if (!payload || !Array.isArray(payload.message_ids) || payload.message_ids.length === 0) {
        throw new Error('取消归档失败：未找到目标消息或无权限操作');
      }
      return payload;
    },

    async pinMessages(messageIds: string[]) {
      if (!this.curChannel?.id || messageIds.length === 0) return;
      const resp = await this.sendAPI('message.pin', {
        channel_id: this.curChannel.id,
        message_ids: messageIds,
      });
      const payload = resp?.data as { message_ids?: string[] } | undefined;
      if (!payload || !Array.isArray(payload.message_ids) || payload.message_ids.length === 0) {
        throw new Error('置顶失败：未找到可置顶的消息或无权限操作');
      }
      return payload;
    },

    async unpinMessages(messageIds: string[]) {
      if (!this.curChannel?.id || messageIds.length === 0) return;
      const resp = await this.sendAPI('message.unpin', {
        channel_id: this.curChannel.id,
        message_ids: messageIds,
      });
      const payload = resp?.data as { message_ids?: string[] } | undefined;
      if (!payload || !Array.isArray(payload.message_ids) || payload.message_ids.length === 0) {
        throw new Error('取消置顶失败：未找到目标消息或无权限操作');
      }
      return payload;
    },

    async pinnedMessageList(channelId: string, limit = 20) {
      if (!channelId) {
        return [];
      }
      const payload: Record<string, any> = {
        channel_id: channelId,
      };
      if (typeof limit === 'number' && Number.isFinite(limit) && limit > 0) {
        payload.limit = Math.min(100, Math.max(1, Math.floor(limit)));
      }
      const resp = await this.sendAPI<{ data?: any[] }>('message.pin.list', payload as APIMessage);
      return (resp?.data as any)?.data || [];
    },

    async getChannelPresence(channelId?: string) {
      const targetId = channelId || this.curChannel?.id;
      if (!targetId) return;
      const resp = await api.get('api/v1/channel-presence', {
        params: { channel_id: targetId },
      });
      return resp.data;
    },

    async createExportTask(params: {
      channelId: string;
      format: string;
      timeRange?: [number, number];
      includeOoc?: boolean;
      includeArchived?: boolean;
      includeImages?: boolean;
      includeDiceCommands?: boolean;
      withoutTimestamp?: boolean;
      withoutOocParentheses?: boolean;
      mergeMessages?: boolean;
      autoCorrectPunctuation?: boolean;
      textColorizeBBCode?: boolean;
      sliceLimit?: number;
      maxConcurrency?: number;
      displaySettings?: DisplaySettings;
      displayName?: string;
      textColorizeBBCodeMap?: Record<string, string>;
      textColorizeBBCodeNameMap?: Record<string, string>;
    }) {
      const payload: Record<string, any> = {
        channel_id: params.channelId,
        format: params.format,
        include_ooc: params.includeOoc ?? true,
        include_archived: params.includeArchived ?? false,
        include_images: params.includeImages ?? true,
        include_dice_commands: params.includeDiceCommands ?? true,
        without_timestamp: params.withoutTimestamp ?? false,
        without_ooc_parentheses: params.withoutOocParentheses ?? false,
        merge_messages: params.mergeMessages ?? true,
        ...buildAutoCorrectPunctuationExportPayload(params.autoCorrectPunctuation),
      };
      if (params.displayName) {
        payload.display_name = params.displayName;
      }
      if (params.timeRange && params.timeRange.length === 2) {
        payload.time_range = params.timeRange;
      }
      if (params.sliceLimit) {
        payload.slice_limit = params.sliceLimit;
      }
      if (params.maxConcurrency) {
        payload.max_concurrency = params.maxConcurrency;
      }
      if (params.displaySettings) {
        payload.display_settings = params.displaySettings;
      }
      if (params.textColorizeBBCode) {
        payload.text_bbcode_colorize = true;
      }
      if (params.textColorizeBBCode || params.format.toLowerCase() === 'docx') {
        if (params.textColorizeBBCodeMap && Object.keys(params.textColorizeBBCodeMap).length > 0) {
          payload.text_bbcode_color_map = params.textColorizeBBCodeMap;
        }
        if (params.textColorizeBBCodeNameMap && Object.keys(params.textColorizeBBCodeNameMap).length > 0) {
          payload.text_bbcode_name_map = params.textColorizeBBCodeNameMap;
        }
      }
      const resp = await api.post('api/v1/chat/export', payload);
      return resp.data as {
        task_id: string;
        status: string;
        message?: string;
        requested_at?: number;
      };
    },

    async createBatchExportTask(params: {
      channelId: string;
      channelIds: string[];
      format: string;
      timeRange?: [number, number];
      includeOoc?: boolean;
      includeArchived?: boolean;
      includeImages?: boolean;
      includeDiceCommands?: boolean;
      withoutTimestamp?: boolean;
      withoutOocParentheses?: boolean;
      mergeMessages?: boolean;
      autoCorrectPunctuation?: boolean;
      textColorizeBBCode?: boolean;
      sliceLimit?: number;
      maxConcurrency?: number;
      displaySettings?: DisplaySettings;
      displayName?: string;
      textColorizeBBCodeMap?: Record<string, string>;
      textColorizeBBCodeNameMap?: Record<string, string>;
    }) {
      const payload: Record<string, any> = {
        channel_id: params.channelId,
        channel_ids: params.channelIds,
        format: params.format,
        include_ooc: params.includeOoc ?? true,
        include_archived: params.includeArchived ?? false,
        include_images: params.includeImages ?? true,
        include_dice_commands: params.includeDiceCommands ?? true,
        without_timestamp: params.withoutTimestamp ?? false,
        without_ooc_parentheses: params.withoutOocParentheses ?? false,
        merge_messages: params.mergeMessages ?? true,
        ...buildAutoCorrectPunctuationExportPayload(params.autoCorrectPunctuation),
      };
      if (params.displayName) payload.display_name = params.displayName;
      if (params.timeRange?.length === 2) payload.time_range = params.timeRange;
      if (params.sliceLimit) payload.slice_limit = params.sliceLimit;
      if (params.maxConcurrency) payload.max_concurrency = params.maxConcurrency;
      if (params.displaySettings) payload.display_settings = params.displaySettings;
      if (params.textColorizeBBCode) {
        payload.text_bbcode_colorize = true;
      }
      if (params.textColorizeBBCode || params.format.toLowerCase() === 'docx') {
        if (params.textColorizeBBCodeMap && Object.keys(params.textColorizeBBCodeMap).length > 0) {
          payload.text_bbcode_color_map = params.textColorizeBBCodeMap;
        }
        if (params.textColorizeBBCodeNameMap && Object.keys(params.textColorizeBBCodeNameMap).length > 0) {
          payload.text_bbcode_name_map = params.textColorizeBBCodeNameMap;
        }
      }
      const resp = await api.post('api/v1/chat/export/batch', payload);
      return resp.data as {
        task_id: string;
        status: string;
        message?: string;
        requested_at?: number;
      };
    },

    async getExportTaskStatus(taskId: string) {
      const resp = await api.get(`api/v1/chat/export/${taskId}`);
      return resp.data as {
        task_id: string;
        status: string;
        file_name?: string;
        message?: string;
        finished_at?: number;
        log_pdf_warnings?: Partial<Record<'ANCHOR_GROUP_BREAK' | 'ANCHOR_GROUP_OVERSIZE', number>>;
        log_pdf_missing_fonts?: string[];
      };
    },

    async getChannelMessageActiveDays(channelId: string, month: string) {
      const resp = await api.get(`api/v1/channels/${channelId}/message-active-days`, {
        params: { month },
      });
      return resp.data as {
        channel_id: string;
        month: string;
        timezone?: string;
        days?: string[];
      };
    },

    async listExportTasks(
      channelId: string,
      opts?: { page?: number; size?: number; status?: string; keyword?: string }
    ) {
      if (!channelId) {
        throw new Error('缺少频道 ID');
      }
      const params: Record<string, any> = { channel_id: channelId };
      if (opts?.page) {
        params.page = opts.page;
      }
      if (opts?.size) {
        params.size = opts.size;
      }
      if (opts?.status) {
        params.status = opts.status;
      }
      if (opts?.keyword) {
        params.keyword = opts.keyword;
      }
      const resp = await api.get('api/v1/chat/export', { params });
      return resp.data as ExportTaskListResponse;
    },

    async downloadExportResult(taskId: string, fileNameHint?: string, options?: { timeout?: number }) {
      const resp = await api.get<Blob>(`api/v1/chat/export/${taskId}`, {
        params: { download: 1 },
        responseType: 'blob',
        timeout: options?.timeout ?? 60000,
      });
      const headers = resp.headers ?? {};
      const disposition = (headers['content-disposition'] || headers['Content-Disposition']) as string | undefined;
      let fileName = fileNameHint;
      if (!fileName && disposition) {
        const match = disposition.match(/filename\*?=(?:UTF-8'')?\"?([^\";]+)\"?/i);
        if (match && match[1]) {
          try {
            fileName = decodeURIComponent(match[1]);
          } catch {
            fileName = match[1];
          }
        }
      }
      if (!fileName) {
        fileName = `channel-export-${taskId}`;
      }
      return {
        blob: resp.data,
        fileName,
      };
    },

    async uploadExportTask(taskId: string, payload?: { name?: string }) {
      const resp = await api.post(`api/v1/chat/export/${taskId}/upload`, payload ?? {});
      return resp.data as {
        url: string;
        name?: string;
        file_name?: string;
        uploaded_at?: number;
      };
    },

    async uploadBatchExportTask(taskId: string) {
      const resp = await api.post(`api/v1/chat/export/${taskId}/upload-batch`);
      return resp.data as {
        items: Array<{
          url: string;
          name?: string;
          file_name?: string;
          uploaded_at?: number;
        }>;
      };
    },

    async retryExportTask(taskId: string) {
      const resp = await api.post(`api/v1/chat/export/${taskId}/retry`);
      return resp.data as {
        task_id: string;
        status: string;
        message?: string;
        requested_at?: number;
        display_name?: string;
      };
    },

    async deleteExportTask(taskId: string) {
      const resp = await api.delete(`api/v1/chat/export/${taskId}`);
      return resp.data as {
        task_id: string;
        file_deleted?: boolean;
      };
    },

    // IC/OOC 角色配置相关方法
    sanitizeChannelIcOocRoleConfig(channelId: string, config?: Partial<ChannelIcOocRoleConfig> | null, targetUserId?: string | null): ChannelIcOocRoleConfig {
      const normalized = normalizeChannelIcOocRoleConfig(config);
      const scopeKey = this.resolveChannelIdentityScopeKey(channelId, targetUserId);
      const identities = this.channelIdentities[scopeKey] || [];
      if (!identities.length) {
        return normalized;
      }
      const validIds = new Set(identities.map(item => item.id));
      return {
        icRoleId: normalized.icRoleId && validIds.has(normalized.icRoleId) ? normalized.icRoleId : null,
        oocRoleId: normalized.oocRoleId && validIds.has(normalized.oocRoleId) ? normalized.oocRoleId : null,
      };
    },

    applyChannelIcOocRoleConfig(channelId: string, config?: Partial<ChannelIcOocRoleConfig> | null, targetUserId?: string | null) {
      const scopeKey = this.resolveChannelIdentityScopeKey(channelId, targetUserId);
      if (!scopeKey) {
        return EMPTY_CHANNEL_IC_OOC_ROLE_CONFIG;
      }
      const user = useUserStore();
      const normalized = this.sanitizeChannelIcOocRoleConfig(channelId, config, targetUserId);
      this.channelIcOocRoleConfig = {
        ...this.channelIcOocRoleConfig,
        [scopeKey]: normalized,
      };
      writeChannelIcOocRoleConfigToStorage(scopeKey, user.info?.id, normalized);
      return normalized;
    },

    getChannelIcOocRoleConfig(channelId: string, targetUserId?: string | null): ChannelIcOocRoleConfig {
      const scopeKey = this.resolveChannelIdentityScopeKey(channelId, targetUserId);
      if (!scopeKey) {
        return EMPTY_CHANNEL_IC_OOC_ROLE_CONFIG;
      }
      return this.channelIcOocRoleConfig[scopeKey] || EMPTY_CHANNEL_IC_OOC_ROLE_CONFIG;
    },

    async setChannelIcOocRoleConfig(
      channelId: string,
      config: { icRoleId?: string | null; oocRoleId?: string | null },
      targetUserId?: string | null
    ) {
      if (!channelId) {
        return EMPTY_CHANNEL_IC_OOC_ROLE_CONFIG;
      }
      const current = this.getChannelIcOocRoleConfig(channelId, targetUserId);
      const previous = normalizeChannelIcOocRoleConfig(current);
      const updated = this.sanitizeChannelIcOocRoleConfig(channelId, {
        icRoleId: config.icRoleId !== undefined ? config.icRoleId : current.icRoleId,
        oocRoleId: config.oocRoleId !== undefined ? config.oocRoleId : current.oocRoleId,
      }, targetUserId);
      this.applyChannelIcOocRoleConfig(channelId, updated, targetUserId);
      try {
        const resp = await api.put<{ channelId: string; exists: boolean; config?: ChannelIcOocRoleConfig | null }>(
          `api/v1/channels/${channelId}/identity-mode-config`,
          {
            ...updated,
            targetUserId: normalizeIdentityScopeUserId(targetUserId) || undefined,
          },
        );
        const applied = this.applyChannelIcOocRoleConfig(channelId, resp.data?.config || EMPTY_CHANNEL_IC_OOC_ROLE_CONFIG, targetUserId);
        const scopeKey = this.resolveChannelIdentityScopeKey(channelId, targetUserId);
        const identities = this.channelIdentities[scopeKey] || [];
        let changed = false;
        const nextIdentities = identities.map((identity) => {
          const nextMode: 'ic' | 'ooc' | null = identity.id === applied.icRoleId ? 'ic'
            : identity.id === applied.oocRoleId ? 'ooc' : null;
          if (!nextMode || identity.icOocOnActivate === nextMode) {
            return identity;
          }
          changed = true;
          return { ...identity, icOocOnActivate: nextMode };
        });
        if (changed) {
          this.channelIdentities = {
            ...this.channelIdentities,
            [scopeKey]: nextIdentities,
          };
        }
        return applied;
      } catch (error) {
        this.applyChannelIcOocRoleConfig(channelId, previous, targetUserId);
        throw error;
      }
    },

    async channelIdentityManageCandidates(channelId: string, params?: { keyword?: string; page?: number; pageSize?: number }) {
      const resp = await api.get<ChannelIdentityManageCandidatesResponse>(`api/v1/channels/${channelId}/identity-manage-candidates`, {
        params: {
          keyword: params?.keyword || '',
          page: params?.page || 1,
          pageSize: params?.pageSize || 20,
        },
      });
      const data = resp.data || { items: [], total: 0, page: 1, pageSize: 20 };
      return {
        ...data,
        items: Array.isArray(data.items) ? data.items : [] as ChannelIdentityManageCandidate[],
      };
    },

    copyLocalChannelSettings(
      sourceChannelId: string,
      targetChannelId: string,
      userId?: string,
      identityMap?: Record<string, string>
    ) {
      if (typeof window === 'undefined') return;
      if (!sourceChannelId || !targetChannelId || sourceChannelId === targetChannelId) return;

      const hasIdentityMap = !!identityMap && Object.keys(identityMap).length > 0;
      const resolveMappedIdentityId = (sourceId?: string | null) => {
        if (!sourceId || !hasIdentityMap) return null;
        return identityMap?.[sourceId] || null;
      };

      const tryCopy = (fromKey: string, toKey: string) => {
        try {
          const value = localStorage.getItem(fromKey);
          if (value !== null) {
            localStorage.setItem(toKey, value);
          }
        } catch (err) {
          console.warn('Failed to copy localStorage key', fromKey, err);
        }
      };

      const tryCopyActiveIdentity = () => {
        if (!hasIdentityMap) return;
        try {
          const value = localStorage.getItem(`channelIdentity:${sourceChannelId}`);
          if (value === null) return;
          const mapped = resolveMappedIdentityId(value);
          localStorage.setItem(`channelIdentity:${targetChannelId}`, mapped || '');
        } catch (err) {
          console.warn('Failed to copy active channel identity', err);
        }
      };

      tryCopyActiveIdentity();
      tryCopy(getBgStorageKey(sourceChannelId), getBgStorageKey(targetChannelId));
      tryCopy(getBgCategoriesKey(sourceChannelId), getBgCategoriesKey(targetChannelId));

      const copyHistoryEntry = (storageKey: string) => {
        try {
          const raw = localStorage.getItem(storageKey);
          if (!raw) return;
          const store = JSON.parse(raw) as Record<string, unknown>;
          if (!store || typeof store !== 'object') return;
          const sourceKey = String(sourceChannelId);
          if (!(sourceKey in store)) return;
          store[String(targetChannelId)] = store[sourceKey];
          localStorage.setItem(storageKey, JSON.stringify(store));
        } catch (err) {
          console.warn('Failed to copy history storage', storageKey, err);
        }
      };

      copyHistoryEntry('sealchat_input_history_v1');

      if (userId) {
        tryCopy(`sealchat_sticky_notes:${userId}:${sourceChannelId}`, `sealchat_sticky_notes:${userId}:${targetChannelId}`);
        tryCopy(`sticky-note-ui-visible:${userId}:${sourceChannelId}`, `sticky-note-ui-visible:${userId}:${targetChannelId}`);
      }
    },

    autoSwitchRoleOnIcOocChange(newMode: 'ic' | 'ooc') {
      const display = useDisplayStore();
      // 检查是否启用自动切换
      if (!display.settings.autoSwitchRoleOnIcOocToggle) {
        return;
      }
      const channelId = this.curChannel?.id;
      if (!channelId) {
        return;
      }
      const config = this.getChannelIcOocRoleConfig(channelId);
      const targetRoleId = newMode === 'ic' ? config.icRoleId : config.oocRoleId;

      // 如果没有配置对应的角色，不进行切换
      if (!targetRoleId) {
        return;
      }

      // 检查角色是否存在
      const identities = this.channelIdentities[channelId] || [];
      const targetRole = identities.find((identity) => identity.id === targetRoleId);
      if (!targetRole) {
        console.warn(`Target role ${targetRoleId} for ${newMode} mode not found`);
        return;
      }

      // 执行角色切换
      this.setActiveIdentity(channelId, targetRoleId, undefined, { syncIcOocFromRole: false });
    },

    async ensureDefaultOocRole(channelId: string) {
      const display = useDisplayStore();
      const user = useUserStore();

      // 检查是否启用自动切换
      if (!display.settings.autoSwitchRoleOnIcOocToggle) {
        return null;
      }

      if (!channelId) {
        return null;
      }

      // 获取已加载的角色列表
      const identities = this.channelIdentities[channelId] || [];

      // 检查是否已经配置了场外角色，并验证该角色是否仍然存在
      const config = this.getChannelIcOocRoleConfig(channelId);
      if (config.oocRoleId) {
        const configuredRoleExists = identities.some(
          (identity) => identity.id === config.oocRoleId
        );
        if (configuredRoleExists) {
          return config.oocRoleId;
        }
        // 配置的角色已不存在，清除无效配置
        await this.setChannelIcOocRoleConfig(channelId, { oocRoleId: null });
      }

      // 检查是否有正在进行的创建任务（防止竞态条件）
      const inFlight = defaultOocRoleCreateTasks.get(channelId);
      if (inFlight) {
        return inFlight;
      }

      // 优先复用一个不同于 IC 默认角色的现有角色，避免同一角色同时映射场内和场外
      const existingOocRole = identities.find((identity) => identity.id !== config.icRoleId);
      if (existingOocRole) {
        await this.setChannelIcOocRoleConfig(channelId, { oocRoleId: existingOocRole.id });
        return existingOocRole.id;
      }

      // 没有可复用的独立角色时，自动创建默认场外角色
      const displayName = user.info.nick || user.info.username || '场外';
      const avatarAttachmentId = normalizeAttachmentId(user.info.avatar || '');

      const task = (async () => {
        try {
          const identity = await this.channelIdentityCreate({
            channelId,
            displayName,
            color: '',
            avatarAttachmentId,
            isDefault: false,
          });

          // 设置为场外默认角色
          await this.setChannelIcOocRoleConfig(channelId, { oocRoleId: identity.id });

          console.log(`Created default OOC role for channel ${channelId}`, identity);
          return identity.id;
        } catch (err) {
          console.warn('Failed to create default OOC role', err);
          return null;
        }
      })();

      defaultOocRoleCreateTasks.set(channelId, task);
      task.finally(() => {
        defaultOocRoleCreateTasks.delete(channelId);
      });
      return task;
    },
  }
});

chatEvent.on('message-created-notice', (data: any) => {
  const chId = data.channelId;
  const chat = useChatStore();
  const nextCount = resolveNextUnreadCountForMessageNotice({
    channelId: chId,
    currentChannelId: chat.curChannel?.id || '',
    unreadCountMap: chat.unreadCountMap,
    channelTree: chat.channelTree,
    channelTreePrivate: chat.channelTreePrivate,
  });
  if (nextCount !== null) {
    chat.setChannelUnreadCount(chId, nextCount);
  }
  const nextMentionState = resolveNextMentionStateForMessageNotice({
    channelId: chId,
    currentChannelId: chat.curChannel?.id || '',
    mentioned: data?.mentioned === true,
    mentionMap: chat.channelMentionMap,
    channelTree: chat.channelTree,
    channelTreePrivate: chat.channelTreePrivate,
  });
  if (nextMentionState !== null) {
    chat.setChannelMentionState(chId, nextMentionState);
  }
});

chatEvent.on('message.reaction', (event: any) => {
  const chat = useChatStore();
  const payload = event?.messageReaction || event?.reaction || event;
  if (!payload) {
    return;
  }
  chat.handleReactionEvent(payload as MessageReactionEvent);
});

chatEvent.on('channel-updated', (event) => {
  const rawArgv = event?.argv || {};
  const options = (rawArgv.options || rawArgv.Options || {}) as Record<string, any>;
  const treeChanged = options.treeChanged === true || options.tree_changed === true;
  const chat = useChatStore();
  if (treeChanged) {
    const targetWorldId = String(options.worldId || options.world_id || (event.channel as any)?.worldId || '').trim();
    if (!targetWorldId) {
      scheduleChannelTreeRefresh(chat);
      return;
    }
    invalidateChannelTreeCache(chat, targetWorldId);
    if (resolveActiveWorldId(chat) === targetWorldId) {
      scheduleChannelTreeRefresh(chat, targetWorldId);
    }
    return;
  }
  const channelId = event?.channel?.id;
  if (!channelId) {
    return;
  }
  const existsInTree = (items: SChannel[] | undefined): boolean => {
    if (!Array.isArray(items)) return false;
    for (const item of items) {
      if (!item) continue;
      if (item.id === channelId) return true;
      if (existsInTree(item.children as SChannel[] | undefined)) return true;
    }
    return false;
  };
  if (!existsInTree(chat.channelTree as SChannel[]) && !existsInTree(chat.channelTreePrivate as SChannel[])) {
    scheduleChannelTreeRefresh(chat);
    return;
  }
  const patch: Partial<SChannel> = {};
  if (typeof event.channel?.name === 'string') {
    patch.name = event.channel.name;
  }
  if (typeof event.channel?.note === 'string') {
    patch.note = event.channel.note;
  }
  if (typeof event.channel?.permType === 'string') {
    patch.permType = event.channel.permType;
  }
  if (typeof event.channel?.sortOrder === 'number') {
    patch.sortOrder = event.channel.sortOrder;
  }
  if (event.channel?.defaultDiceExpr) {
    patch.defaultDiceExpr = event.channel.defaultDiceExpr;
  }
  if (typeof (event.channel as any)?.botWhisperForwardConfig === 'string') {
    patch.botWhisperForwardConfig = (event.channel as any).botWhisperForwardConfig;
  }
  if (typeof event.channel?.builtInDiceEnabled === 'boolean') {
    patch.builtInDiceEnabled = event.channel.builtInDiceEnabled;
  }
  if (typeof event.channel?.botFeatureEnabled === 'boolean') {
    patch.botFeatureEnabled = event.channel.botFeatureEnabled;
  }
  if (typeof (event.channel as any)?.primaryBotId === 'string') {
    patch.primaryBotId = (event.channel as any).primaryBotId;
  }
  if (Array.isArray((event.channel as any)?.eventBotIds)) {
    patch.eventBotIds = Array.from(new Set(((event.channel as any)?.eventBotIds || []).map((id: any) => String(id || '').trim()).filter(Boolean)));
  }
  if (typeof (event.channel as any)?.characterApiEnabled === 'boolean') {
    patch.characterApiEnabled = (event.channel as any).characterApiEnabled;
  }
  if (typeof (event.channel as any)?.characterApiReason === 'string') {
    patch.characterApiReason = (event.channel as any).characterApiReason;
  }
  if (typeof event.channel?.backgroundAttachmentId === 'string') {
    patch.backgroundAttachmentId = event.channel.backgroundAttachmentId;
  }
  if (typeof event.channel?.backgroundSettings === 'string') {
    patch.backgroundSettings = event.channel.backgroundSettings;
  }
  chat.patchChannelAttributes(channelId, patch);
});

ensureWorldGateway();
ensureChannelIdentityGateway();
