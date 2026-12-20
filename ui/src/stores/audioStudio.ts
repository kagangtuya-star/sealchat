import { defineStore } from 'pinia';
import { Howl, Howler } from 'howler';
import { nanoid } from 'nanoid';
import { markRaw } from 'vue';
import { api, buildAuthorizedJsonRequestInit, urlBase } from './_config';
import { useUserStore } from './user';
import { useUtilsStore } from './utils';
import { chatEvent, useChatStore } from './chat';
import { audioDb, toCachedMeta } from '@/models/audio-cache';
import { ensurePinyinLoaded, matchText } from '@/utils/pinyinMatch';
import { detectEmbeddedRuntime, type EmbeddedRuntimeInfo } from '@/utils/embeddedRuntime';
import { getUploadTimeoutMs } from '@/utils/uploadTimeout';
import { hasAnyActivePlayback, isTrackPlaybackActive, normalizeTrackStatus } from './audioPlaybackState';
import { upsertAudioAssetCollections } from './audioStudioAssetCollections';
import { buildSceneListRequestParams, shouldAutoplayLoadedTrack } from './audioStudioSceneHelpers';
import { normalizeStageMusicSnapshot, type StageMusicSnapshot } from '@/views/theater/shared/stage-types';
import { AudioPlaybackApplyQueue } from '@/utils/audioPlaybackApplyQueue';
import type { AudioLibraryAsset, AudioLibraryPrefix, AudioLibrarySettings } from '@/types/audio-library';
import type {
  AudioAsset,
  AudioAssetBatchDeleteSummary,
  AudioBulkDeleteFailure,
  AudioDeleteConflictPayload,
  AudioDeleteResult,
  AudioFolder,
  AudioFolderPayload,
  AudioImportBrowseResult,
  AudioImportJobStatus,
  AudioAssetListResult,
  AudioAssetMutationPayload,
  AudioQuotaSummary,
  AudioAssetQueryParams,
  AudioAssetScope,
  AudioScene,
  AudioSceneInput,
  AudioSceneTrack,
  AudioSearchFilters,
  AudioTrackType,
  AudioLayerKey,
  AudioTrackKey,
  AudioLibraryMode,
  AudioPlayableStreamResponse,
  AudioPlaybackStatePayload,
  AudioTrackStatePayload,
  PaginatedResult,
  PlaylistMode,
  UploadTaskState,
} from '@/types/audio';

export interface TrackRuntime extends AudioSceneTrack {
  id: string;
  /** 运行时槽位：基础轨道等于 type，叠加层为 `layer:*`，同步时作为 type 发送。 */
  key: AudioTrackKey;
  /** 仅本机试听的叠加层，不进入同步快照，也不会被远端状态覆盖。 */
  localOnly: boolean;
  layerOriginator?: boolean;
  /** 叠加层的本地显示名，不参与同步。 */
  label: string;
  asset?: AudioAsset | null;
  howl?: Howl | null;
  status: 'idle' | 'loading' | 'ready' | 'playing' | 'paused' | 'error';
  progress: number;
  buffered: number;
  duration: number;
  muted: boolean;
  solo: boolean;
  error?: string;
  pendingSeek?: number | null;
  pausedPosition?: number | null;
  loadRequestId: number;
  playRequested: boolean;
  playPending: boolean;
  autoplayBlocked: boolean;
  soundId: number | null;
  endedRevision: number | null;
  endSyncPending: boolean;
  playlistFolderId: string | null;
  playlistMode: PlaylistMode | null;
  playlistAssets: AudioAsset[];
  playlistAssetIds: string[];
  playlistIndex: number;
}

interface AudioStudioState {
  drawerVisible: boolean;
  initialized: boolean;
  activeTab: 'player' | 'network' | 'playlist' | 'library';
  scenes: AudioScene[];
  scenesLoading: boolean;
  sceneFilters: {
    query: string;
    tags: string[];
    folderId: string | null;
  };
  scenePagination: PaginationState;
  selectedSceneId: string | null;
  currentSceneId: string | null;
  tracks: Record<AudioTrackType, TrackRuntime>;
  /** 基础三轨之外的叠加层（音效板等），与基础轨共用同一套播放器、同步与恢复逻辑。 */
  layers: Record<string, TrackRuntime>;
  assets: AudioAsset[];
  filteredAssets: AudioAsset[];
  trackSelectableAssets: AudioAsset[];
  assetsLoading: boolean;
  quotaSummary: AudioQuotaSummary | null;
  assetPagination: PaginationState;
  selectedAssetId: string | null;
  assetMutationLoading: boolean;
  assetBulkLoading: boolean;
  folders: AudioFolder[];
  folderPathLookup: Record<string, string>;
  folderActionLoading: boolean;
  filters: AudioSearchFilters;
  uploadTasks: UploadTaskState[];
  importBrowse: AudioImportBrowseResult | null;
  importDirectoryTree: AudioImportBrowseResult['tree'];
  importCurrentPath: string;
  importBrowseLoading: boolean;
  importJobLoading: boolean;
  importJobStatus: AudioImportJobStatus | null;
  importError: string | null;
  networkMode: 'normal' | 'constrained' | 'minimal';
  bufferMessage: string;
  isPlaying: boolean;
  loopEnabled: boolean;
  playbackRate: number;
  masterVolume: number;
  worldPlaybackEnabled: boolean;
  error: string | null;
  currentChannelId: string | null;
  currentWorldId: string | null;
  runtimeKind: EmbeddedRuntimeInfo['runtimeKind'];
  thirdPartyFrameLikely: boolean;
  playbackAuthority: 'active' | 'standby';
  remoteState: AudioPlaybackStatePayload | null;
  isApplyingRemoteState: boolean;
  deferredLayerSync: { persist?: boolean; syncReason?: string } | null;
  pendingSyncHandle: number | null;
  pendingRemotePlay: boolean;
  interactionListenerBound: boolean;
  syncLifecycleBound: boolean;
  retrySyncHandle: number | null;
  syncRetryAttempt: number;
  pendingCommitPayload: PlaybackSyncPayload | null;
  playableStreamCacheByAsset: Record<string, PlayableStreamCacheEntry>;
  lastAppliedRevisionByScope: Record<string, number>;
  lastAppliedCapturedAtByScope: Record<string, number>;
  lastSnapshotFetchedAtByScope: Record<string, number>;
  channelSwitchSeq: number;
  playbackContextGeneration: number;
  audioLibrary: AudioLibrarySettings;
  audioLibraryPrefixes: AudioLibraryPrefix[];
  audioLibraryCursor: string;
  audioLibraryAssetCursors: Record<number, string>;
  audioLibraryResolveCache: Record<string, AudioAsset>;
  audioLibraryError: string | null;
  s3FolderFetchSeq: number;
  s3AssetFetchSeq: number;
  s3SelectableFetchSeq: number;
}

interface PlaybackSyncPayload {
  channelId: string;
  sceneId: string | null;
  tracks: AudioTrackStatePayload[];
  isPlaying: boolean;
  position: number;
  basePositionSec: number;
  capturedAtMs: number;
  loopEnabled: boolean;
  playbackRate: number;
  worldPlaybackEnabled: boolean;
  baseRevision: number;
  scopeType?: 'channel' | 'world';
  scopeId?: string;
  persist?: boolean;
  syncReason?: string;
}

interface PlaybackFetchOptions {
  force?: boolean;
  reason?: string;
}

interface RemotePlaybackApplyOptions {
  source?: 'push' | 'pull' | 'ack';
  reason?: string;
}

interface PlayableStreamCacheEntry {
  streamUrl: string;
  expiresAt: number;
}

export const DEFAULT_TRACK_TYPES: AudioTrackType[] = ['music', 'ambience', 'sfx'];
export const AUDIO_LAYER_PREFIX = 'layer:';
/** 同时存在的叠加层上限（含本机试听），保护 HTML5 音频池与同步快照体积。 */
export const MAX_AUDIO_LAYERS = 24;
const AUDIO_LAYER_KEY_MAX_LENGTH = 96;

export function isAudioLayerKey(value: unknown): value is AudioLayerKey {
  return typeof value === 'string'
    && value.startsWith(AUDIO_LAYER_PREFIX)
    && value.length > AUDIO_LAYER_PREFIX.length
    && value.length <= AUDIO_LAYER_KEY_MAX_LENGTH;
}

export interface AudioLayerPlayInput {
  assetId: string;
  asset?: AudioAsset | null;
  volume?: number;
  fadeIn?: number;
  fadeOut?: number;
  loop?: boolean;
  playbackRate?: number;
  /** 仅用于本地展示的分类：决定在工作台中按音乐/环境/音效哪种语义呈现。 */
  category?: AudioTrackType;
  label?: string;
  localOnly?: boolean;
}
const MASTER_VOLUME_STORAGE_KEY = 'sealchat.audioStudio.masterVolume';
const DEFAULT_MASTER_VOLUME = 1;

function normalizeMasterVolume(volume: number) {
  if (!Number.isFinite(volume)) {
    return DEFAULT_MASTER_VOLUME;
  }
  return Math.max(0, Math.min(1, volume));
}

function readPersistedMasterVolume() {
  if (typeof window === 'undefined') {
    return DEFAULT_MASTER_VOLUME;
  }
  try {
    const stored = window.localStorage.getItem(MASTER_VOLUME_STORAGE_KEY);
    if (stored == null) {
      return DEFAULT_MASTER_VOLUME;
    }
    return normalizeMasterVolume(Number(stored));
  } catch {
    return DEFAULT_MASTER_VOLUME;
  }
}

function persistMasterVolume(volume: number) {
  if (typeof window === 'undefined') {
    return;
  }
  try {
    window.localStorage.setItem(MASTER_VOLUME_STORAGE_KEY, String(normalizeMasterVolume(volume)));
  } catch (error) {
    console.warn('保存音频工作台总音量失败', error);
  }
}

function applyMasterVolume(volume: number) {
  const normalized = normalizeMasterVolume(volume);
  Howler.volume(normalized);
  return normalized;
}

if (typeof window !== 'undefined' && typeof Howler !== 'undefined') {
  // 增加音频池大小以支持更多并发播放
  const desiredPool = 30;
  if ((Howler as typeof Howler & { html5PoolSize?: number }).html5PoolSize < desiredPool) {
    (Howler as typeof Howler & { html5PoolSize?: number }).html5PoolSize = desiredPool;
  }
  // 用户首次交互时解锁音频上下文
  const unlockAudio = () => {
    if (Howler.ctx?.state === 'suspended') {
      Howler.ctx.resume().catch(() => {});
    }
    document.removeEventListener('click', unlockAudio);
    document.removeEventListener('touchstart', unlockAudio);
    document.removeEventListener('keydown', unlockAudio);
  };
  document.addEventListener('click', unlockAudio, { once: true });
  document.addEventListener('touchstart', unlockAudio, { once: true });
  document.addEventListener('keydown', unlockAudio, { once: true });
}
let progressTimer: number | null = null;
let transcodeTimer: number | null = null;
let importJobPollingTimer: number | null = null;
let sceneApplySeq = 0;
// 叠加层的延迟回收计时器：停止渐出或自然结束后释放播放器并从同步快照中移除。
const layerDisposeTimers = new Map<string, number>();
// 本机已发起但尚未被服务端确认的叠加层；期间到达的旧快照不能把它们移除。
const pendingLayerKeys = new Set<string>();
const LAYER_END_GRACE_MS = 1500;
const LAYER_STOP_GRACE_MS = 400;
const clamp01 = (value: unknown, fallback: number) => {
  const num = Number(value);
  return Number.isFinite(num) ? Math.max(0, Math.min(1, num)) : fallback;
};
const clampFadeMs = (value: unknown, fallback: number) => {
  const num = Number(value);
  return Number.isFinite(num) ? Math.max(0, Math.min(10_000, Math.round(num))) : fallback;
};
function clearLayerDisposeTimer(key: string) {
  const timer = layerDisposeTimers.get(key);
  if (timer != null && typeof window !== 'undefined') window.clearTimeout(timer);
  layerDisposeTimers.delete(key);
}
function clearAllLayerDisposeTimers() {
  Array.from(layerDisposeTimers.keys()).forEach(clearLayerDisposeTimer);
}
const SYNC_DEBOUNCE_MS = 300;
const SNAPSHOT_FETCH_MIN_INTERVAL_MS = 1200;
const SYNC_RETRY_BASE_MS = 600;
const SYNC_RETRY_MAX_MS = 10_000;
const DEFAULT_WORLD_PLAYBACK_ENABLED = true;
const PLAYABLE_STREAM_REFRESH_SKEW_MS = 15_000;
const remotePlaybackApplyQueue = new AudioPlaybackApplyQueue();
const playbackSyncQueue = new AudioPlaybackApplyQueue();
const initialEmbeddedRuntime = detectEmbeddedRuntime();
const isDebugEnabled = () => typeof window !== 'undefined' && (window as any).__SC_DEBUG__ === true;
const useRawProtectedStreamMode = () =>
  typeof window !== 'undefined' && (window as any).__SC_AUDIO_RAW_STREAM__ === true;
const warnAudioSync = (...args: unknown[]) => {
  if (isDebugEnabled()) {
    console.warn(...args);
  }
};

function createEmptyTrack(type: AudioTrackType, key: AudioTrackKey = type): TrackRuntime {
  return {
    id: nanoid(),
    type,
    key,
    localOnly: false,
    label: '',
    assetId: null,
    asset: null,
    volume: 0.8,
    fadeIn: 2000,
    fadeOut: 2000,
    loopEnabled: true,
    playbackRate: 1,
    howl: null,
    status: 'idle',
    progress: 0,
    buffered: 0,
    duration: 0,
    muted: false,
    solo: false,
    pendingSeek: null,
    pausedPosition: null,
    loadRequestId: 0,
    playRequested: false,
    playPending: false,
    autoplayBlocked: false,
    soundId: null,
    endedRevision: null,
    endSyncPending: false,
    playlistFolderId: null,
    playlistMode: null,
    playlistAssets: [],
    playlistAssetIds: [],
    playlistIndex: 0,
  };
}

function syncTrackPlaylistIndex(track: TrackRuntime, assetId: string | null | undefined) {
  if (!track.playlistAssetIds?.length) {
    track.playlistIndex = 0;
    return;
  }
  if (!assetId) {
    return;
  }
  const nextIndex = track.playlistAssetIds.indexOf(assetId);
  if (nextIndex >= 0) {
    track.playlistIndex = nextIndex;
  }
}

function startProgressWatcher(store: ReturnType<typeof useAudioStudioStore>) {
  if (typeof window === 'undefined') return;
  if (progressTimer) return;
  progressTimer = window.setInterval(() => {
    store.updateProgressFromPlayers();
  }, 500);
}

function startTranscodeWatcher(store: ReturnType<typeof useAudioStudioStore>) {
  if (typeof window === 'undefined') return;
  if (transcodeTimer) return;
  transcodeTimer = window.setInterval(() => {
    store.refreshTranscodeTasks();
  }, 3000);
}

function serializeRuntimeTracks(tracks: Record<AudioTrackType, TrackRuntime>): AudioSceneTrack[] {
  return DEFAULT_TRACK_TYPES.map((type) => {
    const runtime = tracks[type] || createEmptyTrack(type);
    return {
      type,
      assetId: runtime.assetId || null,
      volume: typeof runtime.volume === 'number' ? runtime.volume : 0.8,
      fadeIn: runtime.fadeIn ?? 2000,
      fadeOut: runtime.fadeOut ?? 2000,
      loopEnabled: runtime.loopEnabled ?? true,
      playbackRate: runtime.playbackRate ?? 1,
      playlistFolderId: runtime.playlistFolderId || null,
      playlistMode: runtime.playlistMode || null,
      playlistAssetIds: runtime.playlistAssetIds || [],
      playlistIndex: runtime.playlistIndex || 0,
    } as AudioSceneTrack;
  });
}

function stopProgressWatcher() {
  if (typeof window === 'undefined') return;
  if (!progressTimer) return;
  window.clearInterval(progressTimer);
  progressTimer = null;
}

function stopTranscodeWatcher() {
  if (typeof window === 'undefined') return;
  if (!transcodeTimer) return;
  window.clearInterval(transcodeTimer);
  transcodeTimer = null;
}

function buildFolderPathLookup(folders: AudioFolder[]): Record<string, string> {
  const lookup: Record<string, string> = {};
  const walk = (items: AudioFolder[], parentPath: string) => {
    items.forEach((folder) => {
      const path = folder.path || (parentPath ? `${parentPath}/${folder.name}` : folder.name);
      lookup[folder.id] = path;
      if (folder.children?.length) {
        walk(folder.children, path);
      }
    });
  };
  walk(folders, '');
  return lookup;
}

interface TrackMutationOptions {
  force?: boolean;
  initialSeek?: number;
  deferLoad?: boolean;
  autoPlay?: boolean;
  autoAdvance?: boolean;
}

// 单曲循环只由 Howler 驱动；列表切歌只由 end 回调驱动。
function shouldLoopTrack(track: TrackRuntime) {
  if (track.playlistMode && track.playlistAssetIds.length) {
    return track.playlistMode === 'single';
  }
  return track.loopEnabled ?? true;
}

interface TrackFade {
  gain: number;
  target: number;
  timer: number | null;
}

// 独立的渐变系数允许同步、音量和静音更新而不重启渐变。
const trackFades = new WeakMap<Howl, TrackFade>();
const networkMusicDucked = new WeakSet<TrackRuntime>();

function applyTrackGain(track: TrackRuntime) {
  if (!track.howl) return;
  const gain = trackFades.get(track.howl)?.gain ?? 1;
  const volume = (track.muted || networkMusicDucked.has(track) ? 0 : track.volume) * gain;
  if (track.soundId === null) track.howl.volume(volume);
  else track.howl.volume(volume, track.soundId);
}

function cancelTrackFade(track: TrackRuntime) {
  const howl = track.howl;
  if (!howl) return;
  const fade = trackFades.get(howl);
  if (fade?.timer != null) window.clearInterval(fade.timer);
  trackFades.delete(howl);
}

function fadeTrackGain(track: TrackRuntime, target: number, duration: number, complete?: () => void) {
  const howl = track.howl;
  if (!howl) return;
  const previous = trackFades.get(howl);
  if (previous?.timer != null && previous.target === target) return;
  const from = previous?.gain ?? 1;
  cancelTrackFade(track);
  const fade: TrackFade = { gain: from, target, timer: null };
  trackFades.set(howl, fade);
  const milliseconds = Number.isFinite(duration) ? Math.max(0, Math.min(10000, duration)) : 0;
  const startedAt = Date.now();
  const update = () => {
    // 已取消或已释放的旧任务不能改变新的播放状态。
    if (track.howl !== howl || trackFades.get(howl) !== fade) return;
    const elapsed = Math.max(0, Date.now() - startedAt);
    const progress = milliseconds > 0 ? Math.min(1, elapsed / milliseconds) : 1;
    fade.gain = from + (target - from) * progress;
    applyTrackGain(track);
    if (progress === 1) {
      if (fade.timer !== null) window.clearInterval(fade.timer);
      fade.timer = null;
      complete?.();
    }
  };
  if (milliseconds === 0 || from === target || track.muted || track.volume === 0 || typeof window === 'undefined') {
    fade.gain = target;
    applyTrackGain(track);
    complete?.();
  } else {
    fade.timer = window.setInterval(update, 16);
    update();
  }
}

interface TrackPlaybackClock {
  position: number;
  capturedAtMs: number;
  rate: number;
  blocked: boolean;
}

// 本地自动播放受限不会停止共享时间线；成功播放后重新以播放器位置为准。
const trackPlaybackClocks = new WeakMap<Howl, TrackPlaybackClock>();

function startTrackPlaybackClock(track: TrackRuntime, position: number): TrackPlaybackClock {
  const clock = {
    position: Number.isFinite(position) ? Math.max(0, position) : 0,
    capturedAtMs: Date.now(),
    rate: track.playbackRate ?? 1,
    blocked: false,
  };
  if (track.howl) trackPlaybackClocks.set(track.howl, clock);
  return clock;
}

function rebaseTrackPlaybackClock(track: TrackRuntime, position: number, rate = track.playbackRate ?? 1) {
  const clock = track.howl && trackPlaybackClocks.get(track.howl);
  if (!clock) return;
  clock.position = position;
  clock.capturedAtMs = Date.now();
  clock.rate = rate;
}

function trackPlaybackPosition(track: TrackRuntime, now = Date.now()): number {
  const clock = track.howl && trackPlaybackClocks.get(track.howl);
  if (track.playRequested && clock?.blocked) {
    return clock.position + Math.max(0, now - clock.capturedAtMs) / 1000 * clock.rate;
  }
  return track.pausedPosition ?? (track.howl ? track.howl.seek() as number : 0);
}

function seekPlaybackClock(track: TrackRuntime, position = trackPlaybackPosition(track)) {
  if (!track.howl) return;
  const duration = track.howl.duration();
  track.howl.seek(duration > 0
    ? (shouldLoopTrack(track) ? position % duration : Math.min(position, duration))
    : position);
}

function markTrackPlaybackBlocked(track: TrackRuntime) {
  if (!track.playRequested || !track.howl) return;
  const clock = trackPlaybackClocks.get(track.howl) ?? startTrackPlaybackClock(track, trackPlaybackPosition(track));
  clock.blocked = true;
  track.autoplayBlocked = true;
  track.status = 'paused';
}

function releaseTrackPlayer(track: TrackRuntime) {
  cancelTrackFade(track);
  if (track.howl) trackPlaybackClocks.delete(track.howl);
  track.loadRequestId += 1;
  track.playRequested = false;
  track.playPending = false;
  track.autoplayBlocked = false;
  track.soundId = null;
  track.pausedPosition = null;
  const howl = track.howl;
  track.howl = null;
  howl?.unload();
}

interface PaginationState {
  page: number;
  pageSize: number;
  total: number;
}

function normalizeAssetTags(tags: AudioAsset['tags'] | null | undefined): string[] {
  if (!Array.isArray(tags)) return [];
  return tags.map((tag) => String(tag));
}

function normalizeAudioAsset(asset: AudioAsset): AudioAsset {
  return {
    ...asset,
    sortOrder: Number(asset.sortOrder ?? 0) || 0,
    manualSorted: !!asset.manualSorted,
    tags: normalizeAssetTags(asset.tags),
  };
}

function normalizeAudioAssets(assets: AudioAsset[]): AudioAsset[] {
  return assets.map((asset) => normalizeAudioAsset(asset));
}

export function getHowlerAudioFormat(asset: AudioAsset): string | undefined {
  const metadata = asset as AudioAsset & { extension?: string; contentType?: string };
  const key = (asset.objectKey || '').split(/[?#]/, 1)[0];
  const extension = key.match(/\.([a-z0-9]+)$/i)?.[1]?.toLowerCase()
    || metadata.extension?.replace(/^\./, '').toLowerCase();
  // 数据库转码目录中的 .ogg 实际使用 Opus 编码。
  if (extension === 'ogg' && key.startsWith('opus/')) return 'opus';
  if (extension && /^(mp3|mpeg|ogg|oga|opus|wav|aac|flac|webm|weba|mp4|m4a|m4b)$/.test(extension)) {
    return extension;
  }
  const contentType = metadata.contentType?.split(';', 1)[0].trim().toLowerCase();
  return ({
    'audio/mpeg': 'mp3', 'audio/ogg': 'ogg', 'audio/opus': 'opus',
    'audio/wav': 'wav', 'audio/x-wav': 'wav', 'audio/aac': 'aac',
    'audio/flac': 'flac', 'audio/webm': 'webm', 'audio/mp4': 'mp4',
  } as Record<string, string>)[contentType || ''];
}

export type AudioSceneLibraryMode = AudioLibraryMode | 'mixed' | null;

export function isS3AudioRef(value: string | null | undefined): boolean {
  const ref = String(value || '').trim();
  return ref.startsWith('aud:s3:v1:') || ref.startsWith('aud:s3p:v1:');
}

export function sceneUsesS3DirectRead(scene: Pick<AudioScene, 'tracks'> | null | undefined): boolean {
  return (scene?.tracks || []).some((track) => [
    track.assetId,
    track.playlistFolderId,
    ...(track.playlistAssetIds || []),
  ].some((ref) => isS3AudioRef(ref)));
}

export function getAudioSceneLibraryMode(scene: Pick<AudioScene, 'tracks'> | null | undefined): AudioSceneLibraryMode {
  if (!scene) return null;
  const modes = new Set<AudioLibraryMode>();
  for (const track of scene.tracks || []) {
    const refs = [track.assetId, track.playlistFolderId, ...(track.playlistAssetIds || [])];
    refs.forEach((ref) => {
      if (!String(ref || '').trim()) return;
      modes.add(isS3AudioRef(ref) ? 's3' : 'database');
    });
  }
  if (modes.size > 1) return 'mixed';
  return modes.values().next().value || null;
}

function getAudioSceneModeMismatchMessage(scene: AudioScene, currentMode: AudioLibraryMode): string | null {
  const sceneMode = getAudioSceneLibraryMode(scene);
  if (!sceneMode || (sceneMode !== 'mixed' && sceneMode === currentMode)) return null;
  if (sceneMode === 'mixed') {
    return '播放列表包含数据库与 S3 直读素材，模式不匹配，无法切换或播放';
  }
  const sceneLabel = sceneMode === 's3' ? 'S3直读' : '数据库';
  const currentLabel = currentMode === 's3' ? 'S3直读' : '数据库';
  return `播放列表为${sceneLabel}模式，当前素材库为${currentLabel}模式，模式不匹配，无法切换或播放`;
}

function normalizeS3LibraryAsset(asset: AudioLibraryAsset): AudioAsset {
  const result = {
    id: asset.ref,
    name: asset.name,
    size: asset.size,
    storageType: 's3',
    objectKey: asset.key,
    tags: [],
    folderId: null,
    createdAt: asset.lastModified,
    updatedAt: asset.lastModified,
  } as unknown as AudioAsset;
  (result as any).etag = asset.etag;
  (result as any).extension = asset.extension;
  (result as any).contentType = asset.contentType;
  return result;
}

function audioLibraryErrorMessage(error: unknown, fallback: string): string {
  const value = error as any;
  return String(value?.response?.data?.message || value?.response?.data?.error || value?.message || fallback);
}

function audioLibraryCacheBust(): number {
  return Date.now();
}

interface FetchAssetsOptions {
  filters?: Partial<AudioSearchFilters>;
  pagination?: Partial<PaginationState>;
  silent?: boolean;
}

interface FetchFoldersOptions {
  scope?: AudioAssetScope;
  worldId?: string | null;
  includeCommon?: boolean;
  applyState?: boolean;
}

function normalizeFolderId(input: string | null | undefined): string | null {
  if (input === undefined || input === null) return null;
  const trimmed = String(input).trim();
  if (!trimmed || trimmed === 'undefined' || trimmed === 'null') {
    return null;
  }
  return trimmed;
}

function buildAssetQueryParams(filters: AudioSearchFilters, pagination: PaginationState): AudioAssetQueryParams {
  const params: AudioAssetQueryParams = {
    page: pagination.page,
    pageSize: pagination.pageSize,
  };
  const query = filters.query?.trim();
  if (query) {
    params.query = query;
  }
  if (filters.tags?.length) {
    params.tags = filters.tags;
  }
  const normalizedFolderId = normalizeFolderId(filters.folderId);
  if (normalizedFolderId) {
    params.folderId = normalizedFolderId;
  }
  if (filters.creatorIds?.length) {
    params.creatorIds = filters.creatorIds;
  }
  if (filters.durationRange && filters.durationRange.length === 2) {
    params.durationMin = filters.durationRange[0];
    params.durationMax = filters.durationRange[1];
  }
  if (filters.hasSceneOnly) {
    params.hasSceneOnly = true;
  }
  if (filters.scope) {
    params.scope = filters.scope;
  }
  if (filters.worldId) {
    params.worldId = filters.worldId;
  }
  if (filters.includeCommon !== undefined) {
    params.includeCommon = filters.includeCommon;
  }
  if (filters.sortBy) {
    params.sortBy = filters.sortBy;
  }
  if (filters.sortOrder) {
    params.sortOrder = filters.sortOrder;
  }
  if (filters.manualSort !== undefined) {
    params.manualSort = filters.manualSort;
  }
  return params;
}

export const useAudioStudioStore = defineStore('audioStudio', {
  state: (): AudioStudioState => ({
    drawerVisible: false,
    initialized: false,
    activeTab: 'player',
    scenes: [],
    scenesLoading: false,
    sceneFilters: {
      query: '',
      tags: [],
      folderId: null,
    },
    scenePagination: { page: 1, pageSize: 10, total: 0 },
    selectedSceneId: null,
    currentSceneId: null,
    tracks: DEFAULT_TRACK_TYPES.reduce((acc, type) => {
      acc[type] = createEmptyTrack(type);
      return acc;
    }, {} as Record<AudioTrackType, TrackRuntime>),
    layers: {},
    assets: [],
    filteredAssets: [],
    trackSelectableAssets: [],
    assetsLoading: false,
    quotaSummary: null,
    assetPagination: { page: 1, pageSize: 20, total: 0 },
    selectedAssetId: null,
    assetMutationLoading: false,
    assetBulkLoading: false,
    folders: [],
    folderPathLookup: {},
    folderActionLoading: false,
    filters: {
      query: '',
      tags: [],
      folderId: null,
      creatorIds: [],
      durationRange: null,
      hasSceneOnly: false,
      sortBy: 'name',
      sortOrder: 'asc',
      manualSort: true,
      scope: undefined,
      worldId: null,
      includeCommon: true,
    },
    uploadTasks: [],
    importBrowse: null,
    importDirectoryTree: [],
    importCurrentPath: '',
    importBrowseLoading: false,
    importJobLoading: false,
    importJobStatus: null,
    importError: null,
    networkMode: 'normal',
    bufferMessage: '',
    isPlaying: false,
    loopEnabled: false,
    playbackRate: 1,
    masterVolume: readPersistedMasterVolume(),
    worldPlaybackEnabled: DEFAULT_WORLD_PLAYBACK_ENABLED,
    error: null,
    currentChannelId: null,
    currentWorldId: null,
    runtimeKind: initialEmbeddedRuntime.runtimeKind,
    thirdPartyFrameLikely: initialEmbeddedRuntime.thirdPartyFrameLikely,
    playbackAuthority: 'active',
    remoteState: null,
    isApplyingRemoteState: false,
    deferredLayerSync: null,
    pendingSyncHandle: null,
    pendingRemotePlay: false,
    interactionListenerBound: false,
    syncLifecycleBound: false,
    retrySyncHandle: null,
    syncRetryAttempt: 0,
    pendingCommitPayload: null,
    playableStreamCacheByAsset: {},
    lastAppliedRevisionByScope: {},
    lastAppliedCapturedAtByScope: {},
    lastSnapshotFetchedAtByScope: {},
    channelSwitchSeq: 0,
    playbackContextGeneration: 0,
    audioLibrary: {
      mode: 'database',
      prefix: '',
      selectorDepth: 2,
      sourceId: '',
      s3Available: false,
      bucketLabel: '',
      canConfigure: false,
      version: 1,
    },
    audioLibraryPrefixes: [],
    audioLibraryCursor: '',
    audioLibraryAssetCursors: {},
    audioLibraryResolveCache: {},
    audioLibraryError: null,
    s3FolderFetchSeq: 0,
    s3AssetFetchSeq: 0,
    s3SelectableFetchSeq: 0,
  }),

  getters: {
    currentScene(state): AudioScene | null {
      return state.scenes.find((scene) => scene.id === state.currentSceneId) || null;
    },

    selectedScene(state): AudioScene | null {
      if (!state.selectedSceneId) return null;
      return state.scenes.find((scene) => scene.id === state.selectedSceneId) || null;
    },

    selectedAsset(state): AudioAsset | null {
      if (!state.selectedAssetId) return null;
      return state.filteredAssets.find((asset) => asset.id === state.selectedAssetId) || null;
    },

    canManage(): boolean {
      return this.canManageCurrentWorld;
    },

    hasPlaybackAuthority(state): boolean {
      return state.playbackAuthority === 'active';
    },

    isSystemAdmin(): boolean {
      const user = useUserStore();
      return Boolean(user.checkPerm?.('mod_admin'));
    },

    canManageCurrentWorld(state): boolean {
      const user = useUserStore();
      if (user.checkPerm?.('mod_admin')) return true;
      const utils = useUtilsStore();
      if (!utils.config?.audio?.allowWorldAudioWorkbench) return false;
      if (!state.currentWorldId) return false;
      const chat = useChatStore();
      const worldDetail = chat.worldDetailMap?.[state.currentWorldId];
      const memberRole = worldDetail?.memberRole;
      const ownerId = worldDetail?.world?.ownerId || chat.worldMap?.[state.currentWorldId]?.ownerId;
      return memberRole === 'owner' || memberRole === 'admin' || ownerId === user.info.id;
    },

    ffmpegAvailable(): boolean {
      const utils = useUtilsStore();
      return utils.config?.ffmpegAvailable === true;
    },

    importEnabled(): boolean {
      const utils = useUtilsStore();
      return utils.config?.audioImportEnabled === true;
    },

    hasAnyTrackPlaying(): boolean {
      return DEFAULT_TRACK_TYPES.some((type) => {
        const track = this.tracks[type];
        return track?.status === 'playing';
      });
    },

    layerList(state): TrackRuntime[] {
      return Object.values(state.layers);
    },

    hasAnyLayerPlaying(state): boolean {
      return hasAnyActivePlayback(Object.values(state.layers));
    },
  },

  actions: {
    getScopeKey(channelId?: string | null, worldPlaybackEnabled?: boolean) {
      if (worldPlaybackEnabled) {
        return `world:${this.currentWorldId || 'unknown'}`;
      }
      const normalizedChannelId = String(channelId || this.currentChannelId || '').trim();
      return `channel:${normalizedChannelId || 'unknown'}`;
    },

    getRevisionFromPayload(payload: AudioPlaybackStatePayload | null | undefined) {
      const raw = (payload as any)?.revision;
      if (typeof raw === 'number' && Number.isFinite(raw) && raw > 0) {
        return Math.floor(raw);
      }
      if (typeof raw === 'string') {
        const parsed = Number(raw);
        if (Number.isFinite(parsed) && parsed > 0) {
          return Math.floor(parsed);
        }
      }
      return 0;
    },

    getCapturedAtFromPayload(payload: AudioPlaybackStatePayload | null | undefined) {
      const raw = (payload as any)?.capturedAtMs;
      if (typeof raw === 'number' && Number.isFinite(raw) && raw > 0) {
        return Math.floor(raw);
      }
      if (typeof raw === 'string') {
        const parsed = Number(raw);
        if (Number.isFinite(parsed) && parsed > 0) {
          return Math.floor(parsed);
        }
      }
      return 0;
    },

    getScopeKeyFromPayload(payload: AudioPlaybackStatePayload | null | undefined) {
      const scopeType = String((payload as any)?.scopeType || '').trim();
      const scopeId = String((payload as any)?.scopeId || '').trim();
      if (scopeType && scopeId) {
        return `${scopeType}:${scopeId}`;
      }
      return this.getScopeKey(payload?.channelId || this.currentChannelId, !!payload?.worldPlaybackEnabled);
    },

    markAppliedState(scopeKey: string, revision: number, capturedAtMs?: number) {
      if (!scopeKey) {
        return;
      }
      const nextRevisionMap = { ...this.lastAppliedRevisionByScope };
      const currentRevision = nextRevisionMap[scopeKey] || 0;
      if (Number.isFinite(revision) && revision > currentRevision) {
        nextRevisionMap[scopeKey] = Math.floor(revision);
      }
      this.lastAppliedRevisionByScope = nextRevisionMap;
      const nextCapturedMap = { ...this.lastAppliedCapturedAtByScope };
      const currentCapturedAt = nextCapturedMap[scopeKey] || 0;
      if (Number.isFinite(capturedAtMs) && (capturedAtMs as number) > currentCapturedAt) {
        nextCapturedMap[scopeKey] = Math.floor(capturedAtMs as number);
      }
      this.lastAppliedCapturedAtByScope = nextCapturedMap;
    },

    clearRetrySyncTimer() {
      if (typeof window === 'undefined') {
        return;
      }
      if (this.retrySyncHandle) {
        window.clearTimeout(this.retrySyncHandle);
        this.retrySyncHandle = null;
      }
    },

    refreshEmbeddedRuntimeSnapshot() {
      const runtime = detectEmbeddedRuntime();
      this.runtimeKind = runtime.runtimeKind;
      this.thirdPartyFrameLikely = runtime.thirdPartyFrameLikely;
      return runtime;
    },

    async postPlaybackStateKeepalive(payload: PlaybackSyncPayload, reason: string) {
      if (typeof fetch !== 'function') {
        return false;
      }
      try {
        const endpoint = `${urlBase}/api/v1/audio/state`;
        const requestInit = buildAuthorizedJsonRequestInit({
          method: 'POST',
          keepalive: true,
          body: JSON.stringify(payload),
        });
        const resp = await fetch(endpoint, requestInit);
        return resp.ok;
      } catch (error) {
        warnAudioSync('[AudioSync] keepalive fetch failed', {
          runtime: this.runtimeKind,
          thirdPartyFrameLikely: this.thirdPartyFrameLikely,
          syncReason: reason,
          syncPath: 'keepalive-fetch',
          error,
        });
        return false;
      }
    },

    flushPlaybackStateOnExit(reason: string) {
      if (!this.hasPlaybackAuthority || !this.canManage || this.isApplyingRemoteState || !this.currentChannelId) {
        return;
      }
      this.refreshEmbeddedRuntimeSnapshot();
      if (typeof window !== 'undefined' && this.pendingSyncHandle) {
        window.clearTimeout(this.pendingSyncHandle);
        this.pendingSyncHandle = null;
      }
      const payload = this.serializePlaybackState({ persist: true, syncReason: reason });
      if (!payload) {
        return;
      }
      void (async () => {
        const keepaliveCommitted = await this.postPlaybackStateKeepalive(payload, reason);
        if (keepaliveCommitted) {
          return;
        }
        if (typeof navigator !== 'undefined' && typeof navigator.sendBeacon === 'function') {
          try {
            const blob = new Blob([JSON.stringify(payload)], { type: 'application/json' });
            const endpoint = `${urlBase}/api/v1/audio/state`;
            if (navigator.sendBeacon(endpoint, blob)) {
              warnAudioSync('[AudioSync] fallback sendBeacon used', {
                runtime: this.runtimeKind,
                thirdPartyFrameLikely: this.thirdPartyFrameLikely,
                syncReason: reason,
                syncPath: 'sendBeacon',
              });
              return;
            }
          } catch (error) {
            warnAudioSync('[AudioSync] sendBeacon fallback failed', {
              runtime: this.runtimeKind,
              thirdPartyFrameLikely: this.thirdPartyFrameLikely,
              syncReason: reason,
              syncPath: 'sendBeacon',
              error,
            });
          }
        }
        this.pendingCommitPayload = payload;
        void this.flushPendingPlaybackSync('commit');
      })();
    },

    deactivatePlaybackRuntime() {
      if (typeof window !== 'undefined' && this.pendingSyncHandle) {
        window.clearTimeout(this.pendingSyncHandle);
        this.pendingSyncHandle = null;
      }
      this.pendingCommitPayload = null;
      this.clearRetrySyncTimer();
      this.syncRetryAttempt = 0;
      this.currentChannelId = null;
      this.remoteState = null;
      this.drawerVisible = false;
      this.resetLocalPlaybackRuntime();
    },

    setPlaybackAuthority(enabled: boolean) {
      const nextAuthority = enabled ? 'active' : 'standby';
      if (this.playbackAuthority === nextAuthority) {
        if (!enabled) {
          this.deactivatePlaybackRuntime();
        }
        return;
      }
      this.playbackAuthority = nextAuthority;
      if (!enabled) {
        this.deactivatePlaybackRuntime();
      }
    },

    ensureSyncLifecycleBindings() {
      if (this.syncLifecycleBound) {
        return;
      }
      this.syncLifecycleBound = true;
      chatEvent.on('connected', () => {
        if (!this.currentChannelId) {
          return;
        }
        void this.fetchPlaybackState(this.currentChannelId, { force: true, reason: 'connected' });
      });
      chatEvent.on('channel-switch-to' as any, (event: any) => {
        const channelId = String(event?.argv?.channelId || '').trim();
        if (!channelId || this.currentChannelId !== channelId) {
          return;
        }
        const reason = event?.argv?.reenter ? 'channel-reenter' : 'channel-switch';
        void this.fetchPlaybackState(channelId, { force: true, reason });
      });
      if (typeof document !== 'undefined') {
        document.addEventListener(
          'visibilitychange',
          () => {
            if (document.visibilityState === 'hidden') {
              this.flushPlaybackStateOnExit('visibility-hidden');
              return;
            }
            if (document.visibilityState !== 'visible' || !this.currentChannelId) {
              return;
            }
            void this.fetchPlaybackState(this.currentChannelId, { force: true, reason: 'visible' });
          },
          { capture: true },
        );
      }
      if (typeof window !== 'undefined') {
        const flushHandler = () => {
          this.flushPlaybackStateOnExit('pagehide');
        };
        window.addEventListener('pagehide', flushHandler, { capture: true });
        window.addEventListener('beforeunload', flushHandler, { capture: true });
      }
    },

    scheduleRetrySync() {
      if (!this.pendingCommitPayload || typeof window === 'undefined') {
        return;
      }
      this.clearRetrySyncTimer();
      const attempt = this.syncRetryAttempt;
      const baseDelay = Math.min(SYNC_RETRY_MAX_MS, SYNC_RETRY_BASE_MS * 2 ** attempt);
      const jitter = Math.floor(Math.random() * 250);
      const delay = baseDelay + jitter;
      this.syncRetryAttempt = Math.min(attempt + 1, 6);
      this.retrySyncHandle = window.setTimeout(() => {
        this.retrySyncHandle = null;
        void this.flushPendingPlaybackSync('retry');
      }, delay);
      warnAudioSync('[AudioSync] schedule retry', { attempt: this.syncRetryAttempt, delay });
    },

    async flushPendingPlaybackSync(source: 'commit' | 'retry' = 'commit') {
      const generation = this.playbackContextGeneration;
      await playbackSyncQueue.enqueue(`runtime:${generation}`, () => {
        if (generation !== this.playbackContextGeneration) return;
        return this.flushPendingPlaybackSyncInternal(source);
      });
    },

    async flushPendingPlaybackSyncInternal(source: 'commit' | 'retry' = 'commit') {
      const payload = this.pendingCommitPayload;
      if (!payload) {
        return;
      }
      if (!this.hasPlaybackAuthority || !this.canManage || this.isApplyingRemoteState || !this.currentChannelId) {
        return;
      }
      if (payload.channelId !== this.currentChannelId && !payload.worldPlaybackEnabled) {
        this.pendingCommitPayload = null;
        this.clearRetrySyncTimer();
        this.syncRetryAttempt = 0;
        return;
      }
      const generation = this.playbackContextGeneration;
      try {
        const resp = await api.post('/api/v1/audio/state', payload);
        if (generation !== this.playbackContextGeneration) return;
        if (this.pendingCommitPayload === payload) this.pendingCommitPayload = null;
        this.clearRetrySyncTimer();
        this.syncRetryAttempt = 0;
        const state = resp?.data?.state as AudioPlaybackStatePayload | undefined;
        if (state) {
          const scopeKey = this.getScopeKeyFromPayload(state);
          const revision = this.getRevisionFromPayload(state);
          this.markAppliedState(scopeKey, revision, this.getCapturedAtFromPayload(state));
          // 较早的“开始播放”应答可能晚于本地 end；该应答不能让同版本快照复活已结束的音轨。
          this.allTrackRuntimes().forEach((track) => {
            const sent = payload.tracks.find((item) => item.type === track.key);
            if (track.endedRevision !== null && sent?.assetId === track.assetId && sent.isPlaying) {
              track.endedRevision = Math.max(track.endedRevision, revision);
            }
          });
          // 已被服务端接受的叠加层不再需要防止旧快照覆盖。
          payload.tracks.forEach((item) => {
            if (isAudioLayerKey(item.type) && this.layers[item.type]?.assetId === item.assetId) pendingLayerKeys.delete(item.type);
          });
          const pending = this.pendingCommitPayload;
          if (pending && this.getScopeKeyFromPayload(pending) === scopeKey && pending.baseRevision === payload.baseRevision) {
            pending.baseRevision = this.getRevisionFromPayload(state);
          }
        }
      } catch (err: any) {
        if (generation !== this.playbackContextGeneration) return;
        const status = Number(err?.response?.status || 0);
        if (status === 409) {
          const latest = err?.response?.data?.state as AudioPlaybackStatePayload | undefined;
          if (this.pendingCommitPayload !== payload) {
            if (latest && this.pendingCommitPayload && this.getScopeKeyFromPayload(latest) === this.getScopeKeyFromPayload(this.pendingCommitPayload)) {
              this.pendingCommitPayload.baseRevision = this.getRevisionFromPayload(latest);
            }
            this.scheduleRetrySync();
            return;
          }
          this.pendingCommitPayload = null;
          this.clearRetrySyncTimer();
          this.syncRetryAttempt = 0;
          warnAudioSync('[AudioSync] revision conflict, pulling latest state');
          if (latest) {
            await this.applyRemotePlayback(latest, { source: 'ack', reason: 'revision-conflict' });
          } else if (this.currentChannelId) {
            void this.fetchPlaybackState(this.currentChannelId, { force: true, reason: 'revision-conflict' });
          }
          return;
        }
        console.warn('同步音频状态失败', err);
        this.scheduleRetrySync();
      }
    },

    setCurrentWorld(worldId: string | null) {
      const changed = this.currentWorldId !== worldId;
      if (changed) {
        // 世界是音频播放状态的硬边界。先失效旧请求并释放本地播放器，
        // 再等待新频道触发新世界快照，绝不能复用旧世界频道拉取状态。
        this.playbackContextGeneration += 1;
        this.channelSwitchSeq += 1;
        if (typeof window !== 'undefined' && this.pendingSyncHandle) {
          window.clearTimeout(this.pendingSyncHandle);
          this.pendingSyncHandle = null;
        }
        this.pendingCommitPayload = null;
        this.clearRetrySyncTimer();
        this.syncRetryAttempt = 0;
        this.currentChannelId = null;
        this.resetLocalPlaybackRuntime();
      }
      this.currentWorldId = worldId;
      if (changed) {
        // 世界切换时先回到默认值；若服务端有显式配置，后续快照会覆盖。
        this.worldPlaybackEnabled = DEFAULT_WORLD_PLAYBACK_ENABLED;
        this.currentSceneId = null;
        this.selectedSceneId = null;
        this.scenes = [];
        this.scenePagination = {
          ...this.scenePagination,
          page: 1,
          total: 0,
        };
        this.audioLibrary = {
          mode: 'database',
          prefix: '',
          selectorDepth: 2,
          sourceId: '',
          s3Available: false,
          bucketLabel: '',
          canConfigure: false,
          version: 1,
        };
        this.audioLibraryPrefixes = [];
        this.audioLibraryCursor = '';
        this.audioLibraryAssetCursors = {};
        this.audioLibraryResolveCache = {};
        this.audioLibraryError = null;
      }
      if (worldId) {
        this.filters.worldId = worldId;
        this.filters.includeCommon = true;
        if (!this.isSystemAdmin) {
          this.filters.scope = 'world';
        }
      } else {
        this.filters.worldId = null;
        this.filters.includeCommon = true;
        if (!this.isSystemAdmin) {
          this.filters.scope = undefined;
        }
      }
      if (changed && this.initialized) {
        void (async () => {
          try {
            await this.fetchAudioLibrarySettings();
          } catch (error) {
            console.warn('fetch audio library settings on world switch failed', error);
          }
          await Promise.all([
            this.fetchScenes(),
            this.fetchFolders(),
            this.fetchTrackSelectableAssets(),
            this.fetchAssets({ pagination: { page: 1 } }),
          ]);
        })();
      }
    },

    canEditAsset(asset: AudioAsset): boolean {
      if (this.isSystemAdmin) return true;
      if (this.audioLibrary.mode === 's3') return false;
      if (asset.scope === 'common') return false;
      if (!this.canManageCurrentWorld) return false;
      return asset.worldId === this.currentWorldId;
    },

    canDeleteAsset(asset: AudioAsset): boolean {
      return this.canEditAsset(asset);
    },

    resetLocalPlaybackRuntime() {
      this.playbackContextGeneration += 1;
      sceneApplySeq += 1;
      stopProgressWatcher();
      this.pendingRemotePlay = false;
      this.isApplyingRemoteState = false;
      this.deferredLayerSync = null;
      this.remoteState = null;
      DEFAULT_TRACK_TYPES.forEach((type) => {
        const track = this.tracks[type];
        if (track?.howl) {
          try {
            releaseTrackPlayer(track);
          } catch (err) {
            console.warn(`cleanup track ${type} failed`, err);
          }
        }
        this.tracks[type] = createEmptyTrack(type);
      });
      // 世界/频道上下文是叠加层的硬边界，包括本机试听层。
      clearAllLayerDisposeTimers();
      pendingLayerKeys.clear();
      Object.values(this.layers).forEach((track) => {
        try {
          releaseTrackPlayer(track);
        } catch (err) {
          console.warn(`cleanup layer ${track.key} failed`, err);
        }
      });
      this.layers = {};
      this.isPlaying = false;
    },

    // ===== 叠加层（音效板等快捷演出入口）=====
    // 叠加层与基础三轨共用 Howl 生命周期、渐变、自动播放恢复和同步队列；
    // 区别只在于槽位是动态的，并在停止或结束后被回收。

    resolveTrack(key: AudioTrackKey | string): TrackRuntime | null {
      if (isAudioLayerKey(key)) return this.layers[key] || null;
      return (this.tracks as Record<string, TrackRuntime>)[key] || null;
    },

    allTrackRuntimes(): TrackRuntime[] {
      return [...DEFAULT_TRACK_TYPES.map((type) => this.tracks[type]), ...Object.values(this.layers)].filter(Boolean);
    },

    getTrackPosition(key: AudioTrackKey | string): number {
      const track = this.resolveTrack(key);
      if (!track?.howl) return 0;
      const value = trackPlaybackPosition(track);
      return typeof value === 'number' && Number.isFinite(value) ? value : 0;
    },

    disposeLayer(key: string) {
      clearLayerDisposeTimer(key);
      pendingLayerKeys.delete(key);
      const track = this.layers[key];
      if (!track) return false;
      try {
        releaseTrackPlayer(track);
      } catch (err) {
        console.warn(`dispose layer ${key} failed`, err);
      }
      const next = { ...this.layers };
      delete next[key];
      this.layers = next;
      return true;
    },

    scheduleLayerDisposal(key: string, delayMs: number, sync = true) {
      clearLayerDisposeTimer(key);
      if (typeof window === 'undefined') return;
      const generation = this.playbackContextGeneration;
      const timer = window.setTimeout(() => {
        layerDisposeTimers.delete(key);
        if (generation !== this.playbackContextGeneration) return;
        const track = this.layers[key];
        // 回收期间被重新触发的层保持不动。
        if (!track || track.playRequested) return;
        const shouldSync = sync && !track.localOnly;
        this.disposeLayer(key);
        if (shouldSync && this.canManage) this.queuePlaybackSync({ syncReason: 'layer-release' });
      }, Math.max(0, delayMs));
      layerDisposeTimers.set(key, timer);
    },

    // 超出上限时优先回收已停止/已结束的层，其次是最早创建的单次层。
    enforceLayerLimit(incomingKey: string, localOnly: boolean) {
      const others = Object.values(this.layers).filter((track) => track.key !== incomingKey);
      let overflow = others.length + 1 - MAX_AUDIO_LAYERS;
      if (overflow <= 0) return true;
      const candidates = localOnly ? others.filter((track) => track.localOnly) : others;
      if (candidates.length < overflow) return false;
      const idle = candidates.filter((track) => !track.playRequested);
      const oneShots = candidates.filter((track) => track.playRequested && !track.loopEnabled);
      const loops = candidates.filter((track) => track.playRequested && track.loopEnabled);
      for (const track of [...idle, ...oneShots, ...loops]) {
        if (overflow <= 0) break;
        if (this.disposeLayer(track.key)) {
          overflow -= 1;
        }
      }
      return overflow === 0;
    },

    /**
     * 在叠加层播放一段音频。同一 key 会被替换（新声部从头开始）。
     * localOnly 层只在本机试听；其余层需要工作台管理权限并会立即广播到频道。
     */
    async playLayer(key: string, input: AudioLayerPlayInput): Promise<TrackRuntime | null> {
      if (!isAudioLayerKey(key)) return null;
      const assetId = String(input.assetId || '').trim();
      if (!assetId || !this.hasPlaybackAuthority) return null;
      const localOnly = !!input.localOnly;
      if (!localOnly && (!this.canManage || !this.currentChannelId)) return null;
      const previous = this.layers[key];
      if (previous && previous.localOnly !== localOnly) return null;
      if (!this.enforceLayerLimit(key, localOnly)) return null;
      if (previous) this.disposeLayer(key);
      const loop = !!input.loop;
      const created = createEmptyTrack(input.category ?? (loop ? 'ambience' : 'sfx'), key);
      created.localOnly = localOnly;
      created.layerOriginator = true;
      created.label = String(input.label || '').slice(0, 80);
      created.volume = clamp01(input.volume, 0.8);
      created.fadeIn = clampFadeMs(input.fadeIn, 0);
      created.fadeOut = clampFadeMs(input.fadeOut, 300);
      created.loopEnabled = loop;
      created.playbackRate = Number.isFinite(input.playbackRate) && (input.playbackRate as number) > 0
        ? Math.max(0.25, Math.min(4, input.playbackRate as number))
        : 1;
      created.asset = input.asset && input.asset.id === assetId ? input.asset : null;
      created.assetId = assetId;
      created.status = 'loading';
      this.layers = { ...this.layers, [key]: created };
      if (!localOnly) pendingLayerKeys.add(key);
      const loading = this.loadTrackAsset(key, assetId, { force: true, autoPlay: true, initialSeek: 0 });
      // loadTrackAsset 在第一次 await 前已登记播放意图，先广播再等待本机加载，降低远端延迟。
      if (!localOnly) void this.commitPlaybackSync({ syncReason: 'layer-play' });
      await loading;
      return this.layers[key] || null;
    },

    handleLayerLoadFailure(track: TrackRuntime, wasRequested: boolean) {
      if (!isAudioLayerKey(track.key)) return;
      // 听众端的加载错误不能让其他客户端停播。
      if (wasRequested && track.layerOriginator && !track.localOnly) {
        pendingLayerKeys.delete(track.key);
        void this.commitPlaybackSync({ syncReason: 'layer-error' });
      }
      this.scheduleLayerDisposal(track.key, 3000, false);
    },

    stopLayer(key: string, options?: { immediate?: boolean; fadeOut?: number; sync?: boolean; syncRelease?: boolean }) {
      const track = this.layers[key];
      if (!track) return false;
      if (!track.localOnly && !this.canManage) return false;
      if (typeof options?.fadeOut === 'number') track.fadeOut = clampFadeMs(options.fadeOut, track.fadeOut);
      pendingLayerKeys.delete(key);
      if (track.playRequested || track.status === 'loading') {
        this.pauseTrack(key as AudioLayerKey, { force: true, immediate: !!options?.immediate });
        this.scheduleLayerDisposal(key, (options?.immediate ? 0 : track.fadeOut) + LAYER_STOP_GRACE_MS, options?.syncRelease);
      } else {
        this.disposeLayer(key);
      }
      if (!track.localOnly && options?.sync !== false) void this.commitPlaybackSync({ syncReason: 'layer-stop' });
      return true;
    },

    stopLayers(predicate?: (track: TrackRuntime) => boolean, options?: { immediate?: boolean; fadeOut?: number }) {
      let changedBroadcast = false;
      Object.values(this.layers)
        .filter((track) => !predicate || predicate(track))
        .forEach((track) => {
          if (this.stopLayer(track.key, { ...options, sync: false }) && !track.localOnly) changedBroadcast = true;
        });
      if (changedBroadcast) void this.commitPlaybackSync({ syncReason: 'layer-stop' });
      return changedBroadcast;
    },

    setLayerVolume(key: string, volume: number) {
      const track = this.layers[key];
      if (!track || (!track.localOnly && !this.canManage)) return;
      track.volume = clamp01(volume, track.volume);
      this.applyEffectiveVolume(key as AudioLayerKey);
      if (!track.localOnly) this.queuePlaybackSync({ syncReason: 'layer-volume' });
    },

    /** 快捷停止：暂停工作台基础轨并停止全部叠加层，只提交一次同步。 */
    stopAllPlayback(options?: { immediate?: boolean }) {
      if (!this.canManage) {
        this.stopLayers((track) => track.localOnly, options);
        return;
      }
      DEFAULT_TRACK_TYPES.forEach((type) => this.pauseTrack(type, { force: true, immediate: options?.immediate }));
      this.isPlaying = false;
      if (this.pendingSyncHandle !== null) {
        window.clearTimeout(this.pendingSyncHandle);
        this.pendingSyncHandle = null;
      }
      Object.values(this.layers).forEach((track) => this.stopLayer(track.key, { immediate: options?.immediate, sync: false, syncRelease: false }));
      void this.commitPlaybackSync({ persist: true, syncReason: 'stop-all' });
    },

    async setActiveChannel(channelId: string | null) {
      const switchSeq = ++this.channelSwitchSeq;
      this.ensureInteractionListener();
      this.ensureSyncLifecycleBindings();
      if (!this.canManage && this.activeTab !== 'player') {
        this.activeTab = 'player';
      }
      const normalizedChannelId = channelId ? String(channelId).trim() : null;
      if (this.currentChannelId === normalizedChannelId) {
        if (normalizedChannelId) {
          void this.fetchPlaybackState(normalizedChannelId, { force: true, reason: 'channel-reenter' });
        }
        return;
      }
      const previousChannelId = this.currentChannelId;
      const shouldFlushBeforeSwitch =
        !!previousChannelId &&
        !this.isApplyingRemoteState &&
        this.canManage &&
        (!!this.pendingSyncHandle || this.pendingCommitPayload?.channelId === previousChannelId);
      if (typeof window !== 'undefined' && this.pendingSyncHandle) {
        window.clearTimeout(this.pendingSyncHandle);
        this.pendingSyncHandle = null;
      }
      if (shouldFlushBeforeSwitch) {
        await this.commitPlaybackSync({ persist: true, syncReason: 'channel-switch' });
        if (switchSeq !== this.channelSwitchSeq) {
          return;
        }
      }
      if (!this.hasPlaybackAuthority || !this.worldPlaybackEnabled) {
        this.resetLocalPlaybackRuntime();
      }
      if (switchSeq !== this.channelSwitchSeq) {
        return;
      }
      this.currentChannelId = normalizedChannelId;
      if (
        this.pendingCommitPayload &&
        !this.pendingCommitPayload.worldPlaybackEnabled &&
        this.pendingCommitPayload.channelId !== (normalizedChannelId || '')
      ) {
        this.pendingCommitPayload = null;
        this.clearRetrySyncTimer();
        this.syncRetryAttempt = 0;
      }
      if (!normalizedChannelId) {
        return;
      }
      this.syncNaturalEnds();
      void this.fetchPlaybackState(normalizedChannelId, { force: true, reason: 'channel-changed' });
    },

    setWorldPlaybackEnabled(enabled: boolean) {
      if (this.worldPlaybackEnabled === enabled) {
        return;
      }
      this.worldPlaybackEnabled = enabled;
      if (this.canManage) {
        void this.commitPlaybackSync({ persist: true, syncReason: 'world-mode-toggle' });
      }
    },

    ensureInteractionListener() {
      if (this.interactionListenerBound || typeof document === 'undefined') {
        return;
      }
      const handler = (event: Event) => {
        // 按钮的键盘激活由随后的 click 处理，不能先恢复播放再被 toggle 暂停。
        if (event.type === 'keydown' && ['Enter', ' '].includes((event as KeyboardEvent).key)) return;
        this.tryResumeRemotePlayback();
      };
      document.addEventListener('click', handler);
      document.addEventListener('keydown', handler);
      this.interactionListenerBound = true;
    },

    async fetchPlaybackState(channelId: string, options?: PlaybackFetchOptions) {
      if (!this.hasPlaybackAuthority) return;
      const normalizedChannelId = String(channelId || '').trim();
      if (!normalizedChannelId) return;
      const contextGeneration = this.playbackContextGeneration;
      const contextWorldId = this.currentWorldId;
      const scopeKey = this.getScopeKey(normalizedChannelId, this.worldPlaybackEnabled);
      const now = Date.now();
      const lastFetchedAt = this.lastSnapshotFetchedAtByScope[scopeKey] || 0;
      if (!options?.force && now - lastFetchedAt < SNAPSHOT_FETCH_MIN_INTERVAL_MS) {
        return;
      }
      this.lastSnapshotFetchedAtByScope = {
        ...this.lastSnapshotFetchedAtByScope,
        [scopeKey]: now,
      };
      try {
        // 断线期间的自然结束必须先补交，不能先用旧的播放快照重新启动。
        if (this.pendingCommitPayload && this.canManage) {
          await this.flushPendingPlaybackSync();
          if (this.pendingCommitPayload) return;
        }
        const resp = await api.get('/api/v1/audio/state', { params: { channelId: normalizedChannelId } });
        if (
          contextGeneration !== this.playbackContextGeneration
          || contextWorldId !== this.currentWorldId
          || normalizedChannelId !== this.currentChannelId
        ) {
          return;
        }
        await this.applyRemotePlayback(resp.data?.state || null, {
          source: 'pull',
          reason: options?.reason || 'snapshot',
        });
      } catch (err) {
        console.warn('fetchPlaybackState failed', err);
      }
    },

    async handleRemotePlaybackEvent(payload: AudioPlaybackStatePayload | null, options?: RemotePlaybackApplyOptions) {
      if (!this.hasPlaybackAuthority) {
        return;
      }
      await this.applyRemotePlayback(payload, options);
    },

    async applyRemotePlayback(payload: AudioPlaybackStatePayload | null, options?: RemotePlaybackApplyOptions) {
      if (!this.hasPlaybackAuthority) {
        return;
      }
      const scopeKey = this.getScopeKeyFromPayload(payload);
      const generation = this.playbackContextGeneration;
      // 所有 scope 共用同一组播放器，不能按 scope 并发修改同一音轨。
      await remotePlaybackApplyQueue.enqueue(`runtime:${generation}`, () => {
        if (generation !== this.playbackContextGeneration) return;
        return this.applyRemotePlaybackInternal(payload, options, scopeKey);
      });
    },

    async applyRemotePlaybackInternal(
      payload: AudioPlaybackStatePayload | null,
      options?: RemotePlaybackApplyOptions,
      queuedScopeKey?: string,
    ) {
      if (!this.hasPlaybackAuthority) {
        return;
      }
      if (payload && !this.isPayloadInCurrentPlaybackContext(payload)) {
        return;
      }
      if (
        !payload &&
        queuedScopeKey &&
        queuedScopeKey !== this.getScopeKey(this.currentChannelId, this.worldPlaybackEnabled)
      ) {
        return;
      }
      const source = options?.source || 'push';
      if (payload && typeof payload.worldPlaybackEnabled === 'boolean') {
        this.worldPlaybackEnabled = payload.worldPlaybackEnabled;
      }
      const allowWorld = !!payload?.worldPlaybackEnabled;
      if (!this.currentChannelId && !allowWorld) {
        return;
      }
      if (payload && !allowWorld && payload.channelId !== this.currentChannelId) {
        return;
      }
      const scopeKey = this.getScopeKeyFromPayload(payload);
      const incomingRevision = this.getRevisionFromPayload(payload);
      const incomingCapturedAt = this.getCapturedAtFromPayload(payload);
      const lastAppliedRevision = this.lastAppliedRevisionByScope[scopeKey] || 0;
      const lastCapturedAt = this.lastAppliedCapturedAtByScope[scopeKey] || 0;
      const reason = options?.reason || '';
      const allowReplayOnSnapshotPull =
        source === 'pull' &&
        (reason === 'channel-changed' ||
          reason === 'channel-reenter' ||
          reason === 'channel-switch' ||
          reason === 'connected' ||
          reason === 'visible') &&
        this.allTracksIdle();
      if (incomingRevision > 0 && incomingRevision < lastAppliedRevision) {
        return;
      }
      if (
        !allowReplayOnSnapshotPull &&
        incomingRevision > 0 &&
        incomingRevision === lastAppliedRevision &&
        incomingCapturedAt > 0 &&
        incomingCapturedAt <= lastCapturedAt
      ) {
        return;
      }
      const hasRevisionGap = incomingRevision > 0 && lastAppliedRevision > 0 && incomingRevision > lastAppliedRevision + 1;
      const user = useUserStore();
      // Members never commit local playback. Their own scene switch is played by the server.
      if (this.canManage && payload && payload.updatedBy && payload.updatedBy === user.info.id && source === 'push') {
        this.markAppliedState(scopeKey, incomingRevision, incomingCapturedAt);
        return;
      }

      this.remoteState = payload;
      if (!payload?.isPlaying) {
        this.pendingRemotePlay = false;
      }
      this.isApplyingRemoteState = true;
      const generation = this.playbackContextGeneration;

      if (!payload) {
        if (source === 'pull') {
          // 对于无历史状态的新频道/新世界，使用默认世界模式。
          this.worldPlaybackEnabled = DEFAULT_WORLD_PLAYBACK_ENABLED;
        }
        // 清空所有轨道（本机试听层与尚未确认的本机叠加层除外）
        stopProgressWatcher();
        DEFAULT_TRACK_TYPES.forEach((type) => {
          const track = this.tracks[type];
          if (track?.howl) {
            try {
              releaseTrackPlayer(track);
            } catch (e) {
              console.warn('cleanup howl failed', e);
            }
          }
          this.tracks[type] = createEmptyTrack(type);
        });
        Object.values(this.layers).forEach((track) => {
          if (!track.localOnly && !pendingLayerKeys.has(track.key)) this.disposeLayer(track.key);
        });
        this.isPlaying = false;
        this.isApplyingRemoteState = false;
        return;
      }

      let preservedPendingLayer = false;
      try {
        this.loopEnabled = payload.loopEnabled ?? this.loopEnabled;
        this.playbackRate = payload.playbackRate || 1;
        this.currentSceneId = payload.sceneId || null;
        const trackStates = payload.tracks || [];

        // 叠加层槽位：远端快照中的层 + 本机已有的同步层（试听层不受远端状态影响）。
        const layerKeys = new Set<AudioLayerKey>();
        trackStates.forEach((item) => {
          // 远端快照不可信：层数受同一上限约束。
          if (layerKeys.size >= MAX_AUDIO_LAYERS) return;
          if (isAudioLayerKey(item?.type) && !this.layers[item.type]?.localOnly) layerKeys.add(item.type);
        });
        Object.values(this.layers).forEach((track) => {
          if (!track.localOnly && isAudioLayerKey(track.key)) layerKeys.add(track.key);
        });

        // 逐轨道增量更新
        await Promise.all(
          [...DEFAULT_TRACK_TYPES, ...layerKeys].map(async (key: AudioTrackKey) => {
            const isLayer = isAudioLayerKey(key);
            const type: AudioTrackType = isLayer ? 'sfx' : key as AudioTrackType;
            const incoming = trackStates.find((t) => t.type === key);
            const current = this.resolveTrack(key);
            const assignRuntime = (track: TrackRuntime) => {
              if (isLayer) this.layers = { ...this.layers, [key]: track };
              else this.tracks[type] = track;
            };

            // 无远程状态 -> 清空轨道
            if (!incoming || !incoming.assetId) {
              if (isLayer) {
                // 本机刚触发、尚未被服务端确认的层不能被更早的快照移除。
                if (pendingLayerKeys.has(key)) {
                  preservedPendingLayer = true;
                  return;
                }
                this.disposeLayer(key);
                return;
              }
              if (current?.howl) {
                releaseTrackPlayer(current);
              }
              this.tracks[type] = createEmptyTrack(type);
              return;
            }

            const targetPosition = typeof incoming.position === 'number' ? incoming.position : (payload.position ?? 0);
            // 兼容未提供轨道级 isPlaying 的旧快照。
            const trackIsPlaying = typeof incoming.isPlaying === 'boolean' ? incoming.isPlaying : payload.isPlaying;
            const shouldPlay = trackIsPlaying && !incoming.muted && !(
              current?.assetId === incoming.assetId && current.endedRevision !== null && incomingRevision <= current.endedRevision
            );

            // 资源相同 -> 仅更新状态
            if (current?.assetId === incoming.assetId && current.howl) {
              current.volume = typeof incoming.volume === 'number' ? incoming.volume : current.volume;
              current.muted = incoming.muted ?? current.muted;
              current.solo = incoming.solo ?? current.solo;
              current.fadeIn = incoming.fadeIn ?? current.fadeIn;
              current.fadeOut = incoming.fadeOut ?? current.fadeOut;
              current.loopEnabled = incoming.loopEnabled ?? current.loopEnabled ?? true;
              current.playbackRate = incoming.playbackRate ?? current.playbackRate ?? 1;
              current.playlistFolderId = incoming.playlistFolderId ?? null;
              current.playlistMode = incoming.playlistMode ?? null;
              current.playlistAssetIds = incoming.playlistAssetIds ?? [];
              current.playlistIndex = incoming.playlistIndex ?? 0;

              // 应用音量、倍速、循环（使用轨道级设置）
              this.applyEffectiveVolume(key);
              current.howl.rate(current.playbackRate);
              current.howl.loop(shouldLoopTrack(current));

              // 同步播放状态（防止重复播放）
              const isCurrentlyPlaying = isTrackPlaybackActive(current);
              const clock = trackPlaybackClocks.get(current.howl);
              if (shouldPlay && clock?.blocked) {
                rebaseTrackPlaybackClock(current, targetPosition);
                // 快照只校准受阻时间线，恢复播放仍须等待用户手势。
                if (current.autoplayBlocked || current.playPending) return;
              }
              if (shouldPlay && !isCurrentlyPlaying) {
                current.pendingSeek = targetPosition;
                current.pausedPosition = null;
                if (current.howl.state() === 'loaded') current.howl.seek(targetPosition);
                this.startTrackPlayback(current);
              } else if (!shouldPlay) {
                current.pausedPosition = targetPosition;
                this.pauseTrack(key, { force: true, immediate: !!incoming.muted });
                if (isLayer) this.scheduleLayerDisposal(key, current.fadeOut + LAYER_STOP_GRACE_MS, false);
              } else if (shouldPlay && isCurrentlyPlaying) {
                // 已在播放，仅同步位置（如果差距较大）
                if (current.howl.state() !== 'loaded') {
                  current.pendingSeek = targetPosition;
                } else {
                  const currentPos = current.howl.seek() as number;
                  if (Math.abs(currentPos - targetPosition) > 2) current.howl.seek(targetPosition);
                }
              }
              return;
            }

            // 远端已停止且本机没有该层时无需加载：它只会在回收前短暂停留在快照中。
            if (isLayer && !shouldPlay) {
              this.disposeLayer(key);
              return;
            }
            if (isLayer) clearLayerDisposeTimer(key);

            // 资源不同 -> 重建轨道
            if (current?.howl) {
              try {
                releaseTrackPlayer(current);
              } catch (e) {
                console.warn(`Failed to unload track ${key}`, e);
              }
            }

            const track = isLayer
              ? createEmptyTrack(incoming.loopEnabled ? 'ambience' : 'sfx', key)
              : createEmptyTrack(type);
            track.volume = typeof incoming.volume === 'number' ? incoming.volume : 0.8;
            track.muted = incoming.muted ?? false;
            track.solo = incoming.solo ?? false;
            track.fadeIn = incoming.fadeIn ?? 2000;
            track.fadeOut = incoming.fadeOut ?? 2000;
            track.loopEnabled = incoming.loopEnabled ?? true;
            track.playbackRate = incoming.playbackRate ?? 1;
            track.playlistFolderId = incoming.playlistFolderId ?? null;
            track.playlistMode = incoming.playlistMode ?? null;
            track.playlistAssetIds = incoming.playlistAssetIds ?? [];
            track.playlistIndex = incoming.playlistIndex ?? 0;
            track.assetId = incoming.assetId;
            track.status = 'loading';

            assignRuntime(track);
            await this.loadTrackAsset(key, incoming.assetId, { force: true, initialSeek: targetPosition, autoPlay: shouldPlay });
          }),
        );

        // 更新全局播放状态（基于是否有任何轨道在播放）
        if (generation !== this.playbackContextGeneration) return;
        this.isPlaying = this.anyTrackPlaying();
        if (this.anyTrackPlaying()) {
          startProgressWatcher(this);
        } else {
          stopProgressWatcher();
        }
      } finally {
        if (generation === this.playbackContextGeneration) {
          this.isApplyingRemoteState = false;
          this.markAppliedState(scopeKey, incomingRevision, incomingCapturedAt);
          this.syncNaturalEnds();
          const deferred = this.deferredLayerSync;
          this.deferredLayerSync = null;
          if (deferred) void this.commitPlaybackSync(deferred);
          else if (preservedPendingLayer && this.canManage) this.queuePlaybackSync({ syncReason: 'layer-resync' });
        }
      }

      if (hasRevisionGap && payload?.channelId) {
        void this.fetchPlaybackState(payload.channelId, { force: true, reason: 'revision-gap' });
      }
    },

    isPayloadInCurrentPlaybackContext(payload: AudioPlaybackStatePayload) {
      const scopeType = String(payload.scopeType || '').trim();
      const scopeId = String(payload.scopeId || '').trim();
      if (scopeType === 'world') {
        return !!scopeId && scopeId === String(this.currentWorldId || '').trim();
      }
      if (scopeType === 'channel') {
        return !!payload.channelId && payload.channelId === this.currentChannelId;
      }
      // 后端已为所有播放状态提供 scope；无 scope 消息不能跨上下文应用。
      return false;
    },

    tryResumeRemotePlayback() {
      if (!this.hasPlaybackAuthority) {
        return;
      }
      if (!this.pendingRemotePlay) {
        return;
      }
      this.allTrackRuntimes().forEach((track) => {
        if (track?.playRequested && track.autoplayBlocked && track.howl && track.endedRevision === null) this.startTrackPlayback(track);
      });
      this.pendingRemotePlay = this.allTrackRuntimes().some((track) => track.autoplayBlocked);
    },

    queuePlaybackSync(options?: { persist?: boolean; syncReason?: string }) {
      if (this.isApplyingRemoteState && options?.syncReason?.startsWith('layer-')) {
        void this.commitPlaybackSync(options);
        return;
      }
      if (!this.hasPlaybackAuthority || !this.canManage || this.isApplyingRemoteState || !this.currentChannelId) {
        return;
      }
      if (typeof window === 'undefined') {
        void this.commitPlaybackSync(options);
        return;
      }
      if (this.pendingSyncHandle) {
        window.clearTimeout(this.pendingSyncHandle);
      }
      this.pendingSyncHandle = window.setTimeout(() => {
        this.pendingSyncHandle = null;
        void this.commitPlaybackSync(options);
      }, SYNC_DEBOUNCE_MS);
    },

    async commitPlaybackSync(options?: { persist?: boolean; syncReason?: string }) {
      if (!this.hasPlaybackAuthority || !this.canManage || !this.currentChannelId) return;
      if (this.isApplyingRemoteState) {
        if (options?.syncReason === 'stop-all' || options?.syncReason?.startsWith('layer-')) {
          this.deferredLayerSync = { ...options, persist: options.persist || this.deferredLayerSync?.persist };
        }
        return;
      }
      const payload = this.serializePlaybackState(options);
      if (!payload) return;

      this.pendingCommitPayload = payload;
      await this.flushPendingPlaybackSync('commit');
    },

    serializePlaybackState(options?: { persist?: boolean; syncReason?: string }): PlaybackSyncPayload | null {
      if (!this.currentChannelId) return null;
      const scopeKey = this.getScopeKey(this.currentChannelId, this.worldPlaybackEnabled);
      const baseRevision = this.lastAppliedRevisionByScope[scopeKey] || 0;
      const capturedAtMs = Date.now();
      const tracks = this.buildTrackStatePayload(capturedAtMs);
      const basePositionSec = this.estimatePlaybackPosition(capturedAtMs);
      const scopeType = this.worldPlaybackEnabled ? 'world' : 'channel';
      const scopeId = this.worldPlaybackEnabled
        ? String(this.currentWorldId || '').trim()
        : String(this.currentChannelId || '').trim();
      return {
        channelId: this.currentChannelId,
        sceneId: this.currentSceneId,
        tracks,
        isPlaying: tracks.some((track) => track.isPlaying),
        position: basePositionSec,
        basePositionSec,
        capturedAtMs,
        loopEnabled: this.loopEnabled,
        playbackRate: this.playbackRate,
        worldPlaybackEnabled: this.worldPlaybackEnabled,
        baseRevision,
        scopeType,
        scopeId,
        persist: !!options?.persist,
        syncReason: options?.syncReason || 'runtime-sync',
      };
    },

    buildTrackStatePayload(capturedAtMs = Date.now()): AudioTrackStatePayload[] {
      const base = DEFAULT_TRACK_TYPES.map((type) => this.tracks[type] || createEmptyTrack(type));
      // 叠加层以槽位 key 作为 type；本机试听层和空层不进入快照。
      const layers = Object.values(this.layers).filter((track) => !track.localOnly && !!track.assetId);
      return [...base, ...layers].map((track) => {
        // 同步播放意图，不能把本机的自动播放限制广播成暂停。
        const trackIsPlaying = Boolean(track.assetId && !track.muted && track.playRequested);
        const trackPosition = trackPlaybackPosition(track, capturedAtMs);
        return {
          type: track.key,
          assetId: track.assetId,
          volume: track.volume,
          muted: track.muted,
          solo: track.solo,
          fadeIn: track.fadeIn,
          fadeOut: track.fadeOut,
          isPlaying: trackIsPlaying,
          position: typeof trackPosition === 'number' ? trackPosition : 0,
          loopEnabled: track.loopEnabled ?? true,
          playbackRate: track.playbackRate ?? 1,
          playlistFolderId: track.playlistFolderId || null,
          playlistMode: track.playlistMode || null,
          playlistAssetIds: track.playlistAssetIds || [],
          playlistIndex: track.playlistIndex || 0,
        };
      });
    },

    estimatePlaybackPosition(capturedAtMs = Date.now()) {
      const candidates = Object.values(this.tracks || {});
      for (const track of candidates) {
        if (track?.howl) {
          const value = trackPlaybackPosition(track, capturedAtMs);
          if (typeof value === 'number' && value >= 0) {
            return value;
          }
        }
      }
      return 0;
    },

    async toggleDrawer(next?: boolean) {
      const target = typeof next === 'boolean' ? next : !this.drawerVisible;
      if (target && !this.hasPlaybackAuthority) {
        this.drawerVisible = false;
        return;
      }
      this.drawerVisible = target;
      if (target) {
        await this.ensureInitialized();
      }
    },

    async fetchAudioLibrarySettings() {
      const resp = await api.get('/api/v1/audio/library/settings', { params: { worldId: this.currentWorldId || undefined, _refresh: audioLibraryCacheBust() } });
      this.audioLibrary = resp.data as AudioLibrarySettings;
      this.audioLibraryError = null;
      return this.audioLibrary;
    },

    async saveAudioLibrarySettings(mode: 'database' | 's3', prefix: string, selectorDepth?: number) {
      if (selectorDepth === undefined) selectorDepth = this.audioLibrary.selectorDepth;
      const resp = await api.put('/api/v1/audio/library/settings', { worldId: this.currentWorldId || undefined, mode, prefix, selectorDepth });
      this.audioLibrary = resp.data as AudioLibrarySettings;
      this.audioLibraryPrefixes = [];
      this.audioLibraryCursor = '';
      this.audioLibraryAssetCursors = {};
      this.audioLibraryResolveCache = {};
      this.audioLibraryError = null;
      this.playableStreamCacheByAsset = {};
      this.filters.folderId = null;
      this.selectedAssetId = null;
      this.assets = [];
      this.filteredAssets = [];
      this.trackSelectableAssets = [];
      await Promise.all([
        this.fetchFolders(),
        this.fetchAssets({ pagination: { page: 1 } }),
        this.fetchTrackSelectableAssets(),
      ]);
      return this.audioLibrary;
    },

    async fetchAudioLibraryPrefixes(prefix = '', cursor = '') {
      if (this.audioLibrary.mode !== 's3') return [] as AudioLibraryPrefix[];
      const resp = await api.get('/api/v1/audio/library/s3/prefixes', { params: { worldId: this.currentWorldId || undefined, prefix, cursor, limit: 100, _refresh: audioLibraryCacheBust() } });
      const prefixes = (resp.data?.prefixes || []) as AudioLibraryPrefix[];
      if (!cursor) this.audioLibraryPrefixes = prefixes;
      else this.audioLibraryPrefixes = [...this.audioLibraryPrefixes, ...prefixes];
      this.audioLibraryCursor = String(resp.data?.nextCursor || '');
      return prefixes;
    },

    async ensureInitialized() {
      if (this.initialized) return;
      this.refreshEmbeddedRuntimeSnapshot();
      try {
        await this.fetchAudioLibrarySettings();
      } catch (error) {
        console.warn('fetch audio library settings failed', error);
      }
      await Promise.all([this.fetchScenes(), this.fetchFolders(), this.fetchTrackSelectableAssets()]);
      await this.fetchAssets();
      this.initialized = true;
      if (this.canManage && !this.currentSceneId && this.scenes.length) {
        void this.applyScene(this.scenes[0].id).catch((error) => {
          console.warn('初始播放列表模式不匹配', error);
        });
      }
    },

    async fetchScenes(filters?: Partial<AudioStudioState['sceneFilters']>) {
      try {
        this.scenesLoading = true;
        if (!this.canManage) {
          this.scenes = [];
          this.selectedSceneId = null;
          this.currentSceneId = null;
          this.scenePagination = {
            ...this.scenePagination,
            page: 1,
            total: 0,
          };
          return;
        }
        if (filters) {
          this.sceneFilters = {
            ...this.sceneFilters,
            ...filters,
            folderId: normalizeFolderId(filters.folderId) ?? null,
          };
        }
        if (filters && filters.query !== undefined) {
          this.scenePagination.page = 1;
        }
        if (!this.isSystemAdmin) {
          if (!this.currentWorldId) {
            throw new Error('当前世界上下文缺失，无法加载播放列表');
          }
        }
        const params = buildSceneListRequestParams({
          canManage: this.canManage,
          isSystemAdmin: this.isSystemAdmin,
          currentWorldId: this.currentWorldId,
          sceneFilters: this.sceneFilters,
          page: this.scenePagination.page,
          pageSize: this.scenePagination.pageSize,
        });
        const resp = await api.get('/api/v1/audio/scenes', { params });
        const raw = resp.data as PaginatedResult<AudioScene> | AudioScene[] | undefined;
        const items = Array.isArray(raw) ? raw : raw?.items || [];
        this.scenes = items;
        if (!Array.isArray(raw) && raw) {
          this.scenePagination = {
            page: raw.page ?? this.scenePagination.page,
            pageSize: raw.pageSize ?? this.scenePagination.pageSize,
            total: raw.total ?? items.length,
          };
        } else {
          this.scenePagination = {
            ...this.scenePagination,
            total: items.length,
          };
        }
        if (!this.selectedSceneId && items.length) {
          this.selectedSceneId = items[0].id;
        } else if (this.selectedSceneId && !items.some((scene) => scene.id === this.selectedSceneId)) {
          this.selectedSceneId = items[0]?.id ?? null;
        }
        if (this.audioLibrary.mode === 's3') {
          const refs = [...new Set(items.flatMap((scene) => scene.tracks.flatMap((track) => [
            track.assetId,
            ...(track.playlistAssetIds || []),
          ]).filter((ref): ref is string => Boolean(ref))))];
          if (refs.length) {
            try {
              const resolved = await api.post('/api/v1/audio/library/assets/resolve', { worldId: this.currentWorldId || undefined, refs });
              for (const item of (resolved.data?.items || []) as AudioLibraryAsset[]) {
                const normalized = normalizeS3LibraryAsset(item);
                this.audioLibraryResolveCache[normalized.id] = normalized;
              }
            } catch (resolveError) {
              console.warn('resolve S3 scene assets failed', resolveError);
            }
          }
        }
      } catch (err) {
        console.error('fetchScenes failed', err);
        this.error = '无法加载音频场景';
      } finally {
        this.scenesLoading = false;
      }
    },

    setScenePage(page: number) {
      if (page <= 0) return;
      this.scenePagination.page = page;
      this.fetchScenes();
    },

    setScenePageSize(pageSize: number) {
      if (pageSize <= 0) return;
      this.scenePagination.pageSize = pageSize;
      this.scenePagination.page = 1;
      this.fetchScenes();
    },

    setSelectedScene(sceneId: string | null) {
      this.selectedSceneId = sceneId;
    },


    async createSceneFromCurrentTracks(payload: Omit<AudioSceneInput, 'tracks'> & { autoPlayAfterSave?: boolean }) {
      if (!this.canManage) {
        throw new Error('无权限创建播放列表');
      }
      const scenePayload: AudioSceneInput = {
        name: payload.name,
        description: payload.description,
        tags: payload.tags || [],
        tracks: serializeRuntimeTracks(this.tracks),
        folderId: normalizeFolderId(payload.folderId) ?? null,
        channelScope: payload.channelScope ?? this.currentChannelId ?? null,
        order: payload.order,
      };
      if (this.isSystemAdmin) {
        if (payload.scope) {
          scenePayload.scope = payload.scope;
        }
        if (payload.worldId !== undefined) {
          scenePayload.worldId = payload.worldId;
        }
      } else {
        if (!this.currentWorldId) {
          throw new Error('当前世界上下文缺失，无法创建播放列表');
        }
        scenePayload.scope = 'world';
        scenePayload.worldId = this.currentWorldId;
      }
      const resp = await api.post('/api/v1/audio/scenes', scenePayload);
      const created = resp.data?.item as AudioScene | undefined;
      if (created) {
        this.scenes.unshift(created);
        this.scenePagination.total += 1;
        this.selectedSceneId = created.id;
        await this.fetchScenes();
      }
      if (payload.autoPlayAfterSave && created) {
        await this.applyScene(created.id, { autoPlay: true });
      }
      return created;
    },

    async updateScene(sceneId: string, payload: Partial<AudioSceneInput>) {
      if (!this.canManage || !sceneId) return null;
      const existing = this.scenes.find((scene) => scene.id === sceneId);
      const normalized: AudioSceneInput = {
        name: payload.name || existing?.name || '无标题',
        description: payload.description,
        tags: payload.tags,
        tracks: payload.tracks || [],
        folderId: normalizeFolderId(payload.folderId) ?? null,
        channelScope: payload.channelScope ?? existing?.channelScope ?? null,
        order: payload.order ?? existing?.order,
      };
      if (this.isSystemAdmin) {
        if (payload.scope) {
          normalized.scope = payload.scope;
        }
        if (payload.worldId !== undefined) {
          normalized.worldId = payload.worldId;
        }
      } else {
        const effectiveWorldId = this.currentWorldId || existing?.worldId || null;
        if (!effectiveWorldId) {
          throw new Error('当前世界上下文缺失，无法更新播放列表');
        }
        normalized.scope = 'world';
        normalized.worldId = effectiveWorldId;
      }
      if (!normalized.tracks.length) {
        normalized.tracks = existing ? existing.tracks : serializeRuntimeTracks(this.tracks);
      }
      const resp = await api.patch(`/api/v1/audio/scenes/${sceneId}`, normalized);
      const updated = resp.data?.item as AudioScene | undefined;
      if (updated) {
        const index = this.scenes.findIndex((scene) => scene.id === sceneId);
        if (index >= 0) {
          this.scenes[index] = updated;
        } else {
          this.scenes.unshift(updated);
        }
        if (this.currentSceneId === sceneId) {
          await this.applyScene(sceneId, { skipSync: true });
          this.queuePlaybackSync();
        }
        await this.fetchScenes();
      }
      return updated;
    },

    async deleteScenes(sceneIds: string[]) {
      if (!this.canManage || !sceneIds.length) return { success: 0, failed: 0 };
      let success = 0;
      for (const id of sceneIds) {
        try {
          await api.delete(`/api/v1/audio/scenes/${id}`);
          success += 1;
          this.scenes = this.scenes.filter((scene) => scene.id !== id);
        } catch (err) {
          console.error('delete scene failed', err);
        }
      }
      if (success) {
        this.scenePagination.total = Math.max(0, this.scenePagination.total - success);
        await this.fetchScenes();
      }
      if (sceneIds.includes(this.currentSceneId || '')) {
        this.currentSceneId = this.scenes[0]?.id ?? null;
      }
      return { success, failed: sceneIds.length - success };
    },

    async fetchAssets(options?: FetchAssetsOptions) {
      const requestSeq = ++this.s3AssetFetchSeq;
      if (!options?.silent) {
        this.assetsLoading = true;
      }
      try {
        const mergedFilters: AudioSearchFilters = {
          ...this.filters,
          ...(options?.filters || {}),
        };
        mergedFilters.folderId = normalizeFolderId(mergedFilters.folderId) ?? null;
        this.filters = mergedFilters;

        const pagination: PaginationState = {
          ...this.assetPagination,
          ...(options?.pagination || {}),
        };
        if (this.audioLibrary.mode === 's3') {
          if (!options?.pagination) pagination.page = 1;
          if (pagination.page === 1) this.audioLibraryAssetCursors = {};
          const resp = await api.get('/api/v1/audio/library/assets', {
            params: {
              worldId: this.currentWorldId || undefined,
              prefix: (this.filters.folderId && this.folderPathLookup[this.filters.folderId]) || this.audioLibrary.prefix,
              cursor: this.audioLibraryAssetCursors[pagination.page] || '',
              limit: pagination.pageSize,
              _refresh: audioLibraryCacheBust(),
            },
          });
          if (requestSeq !== this.s3AssetFetchSeq) return;
          const libraryItems = (resp.data?.items || []) as AudioLibraryAsset[];
          const items = libraryItems.map(normalizeS3LibraryAsset);
          const query = String(mergedFilters.query || '').trim().toLowerCase();
          const visibleItems = query
            ? items.filter((asset) => `${asset.name} ${(asset as any).objectKey || ''}`.toLowerCase().includes(query))
            : items;
          this.assets = visibleItems;
          this.filteredAssets = visibleItems;
          this.assetPagination = { page: pagination.page, pageSize: pagination.pageSize, total: visibleItems.length + (resp.data?.isTruncated ? pagination.pageSize : 0) };
          this.quotaSummary = null;
          this.audioLibraryError = null;
          this.audioLibraryCursor = String(resp.data?.nextCursor || '');
          if (resp.data?.nextCursor) {
            this.audioLibraryAssetCursors = { ...this.audioLibraryAssetCursors, [pagination.page + 1]: String(resp.data.nextCursor) };
          }
          if (!visibleItems.some((asset) => asset.id === this.selectedAssetId)) {
            this.selectedAssetId = visibleItems[0]?.id ?? null;
          }
          return;
        }
        const params = buildAssetQueryParams(mergedFilters, pagination);
        const resp = await api.get('/api/v1/audio/assets', { params });
        if (requestSeq !== this.s3AssetFetchSeq) return;
        const raw = resp.data as AudioAssetListResult | PaginatedResult<AudioAsset> | AudioAsset[] | undefined;
        const items = normalizeAudioAssets(Array.isArray(raw) ? raw : raw?.items || []);
        const page = !Array.isArray(raw) && raw?.page ? raw.page : pagination.page;
        const pageSize = !Array.isArray(raw) && raw?.pageSize ? raw.pageSize : pagination.pageSize;
        const total = !Array.isArray(raw) && typeof raw?.total === 'number' ? raw.total : items.length;
        this.assetPagination = {
          page,
          pageSize,
          total,
        };
        this.quotaSummary = !Array.isArray(raw) && raw && 'quota' in raw ? raw.quota || null : null;
        this.assets = items;
        this.filteredAssets = items;
        if (!this.selectedAssetId && items.length) {
          this.selectedAssetId = items[0].id;
        } else if (this.selectedAssetId && !items.some((asset) => asset.id === this.selectedAssetId)) {
          this.selectedAssetId = items[0]?.id ?? null;
        }
        await this.persistAssetsToCache();
      } catch (err) {
        if (requestSeq !== this.s3AssetFetchSeq) return;
        if (this.audioLibrary.mode === 's3') {
          console.warn('fetch S3 audio library failed', err);
          this.audioLibraryError = audioLibraryErrorMessage(err, '读取 S3 音频素材失败');
          this.assets = [];
          this.filteredAssets = [];
          this.assetPagination = { ...this.assetPagination, page: 1, total: 0 };
          this.quotaSummary = null;
          return;
        }
        console.warn('fetchAssets failed, fallback to cache', err);
        const query = (this.filters.query ?? '').trim().toLowerCase();
        const cached = query
          ? await audioDb.assets.where('searchIndex').startsWith(query).toArray()
          : await audioDb.assets.orderBy('updatedAt').reverse().toArray();
        const fallback = cached.map((meta) => normalizeAudioAsset({
          id: meta.id,
          name: meta.name,
          folderId: meta.folderId,
          tags: meta.tags,
          createdBy: meta.creator,
          duration: meta.duration,
          updatedAt: new Date(meta.updatedAt).toISOString(),
          updatedBy: meta.creator,
          size: 0,
          bitrate: 0,
          storageType: 'local',
          objectKey: '',
          visibility: 'public',
          createdAt: new Date(meta.updatedAt).toISOString(),
          description: meta.description,
          scope: 'common',
          worldId: null,
        } as AudioAsset));
        this.assets = fallback;
        this.filteredAssets = fallback;
        this.assetPagination = {
          ...this.assetPagination,
          page: 1,
          total: fallback.length,
        };
        this.quotaSummary = null;
        if (!fallback.some((asset) => asset.id === this.selectedAssetId)) {
          this.selectedAssetId = fallback[0]?.id ?? null;
        }
      } finally {
        if (requestSeq === this.s3AssetFetchSeq) {
          this.assetsLoading = false;
        }
      }
    },

    async fetchAllAssetsByFolder(folderId: string, pageSize = 200) {
      const normalizedFolderId = normalizeFolderId(folderId);
      if (!normalizedFolderId) {
        return [] as AudioAsset[];
      }
      if (this.audioLibrary.mode === 's3') {
        const prefix = this.folderPathLookup[normalizedFolderId] || normalizedFolderId;
        const resp = await api.get('/api/v1/audio/library/assets', { params: { worldId: this.currentWorldId || undefined, prefix, limit: pageSize, _refresh: audioLibraryCacheBust() } });
        return ((resp.data?.items || []) as AudioLibraryAsset[]).map(normalizeS3LibraryAsset);
      }

      const playlistFilters: AudioSearchFilters = {
        query: '',
        tags: [],
        folderId: normalizedFolderId,
        creatorIds: [],
        durationRange: null,
        hasSceneOnly: false,
        scope: this.filters.scope,
        worldId: this.filters.worldId ?? this.currentWorldId,
        includeCommon: this.filters.includeCommon,
      };

      let page = 1;
      let total = 0;
      const assetMap = new Map<string, AudioAsset>();

      while (true) {
        const params = buildAssetQueryParams(playlistFilters, { page, pageSize, total: 0 });
        const resp = await api.get('/api/v1/audio/assets', { params });
        const raw = resp.data as PaginatedResult<AudioAsset> | AudioAsset[] | undefined;
        const items = normalizeAudioAssets(Array.isArray(raw) ? raw : raw?.items || []);
        total = !Array.isArray(raw) && typeof raw?.total === 'number' ? raw.total : items.length;
        for (const item of items) {
          if (item?.id) {
            assetMap.set(item.id, item);
          }
        }
        if (!items.length || assetMap.size >= total) {
          break;
        }
        page += 1;
      }

      return Array.from(assetMap.values());
    },

    async fetchTrackSelectableAssets(pageSize = 1000) {
      const requestSeq = ++this.s3SelectableFetchSeq;
      if (this.audioLibrary.mode === 's3') {
        try {
          const resp = await api.get('/api/v1/audio/library/assets/selector', { params: { worldId: this.currentWorldId || undefined, prefix: this.audioLibrary.prefix, depth: this.audioLibrary.selectorDepth, limit: pageSize, _refresh: audioLibraryCacheBust() } });
          if (requestSeq !== this.s3SelectableFetchSeq) return [] as AudioAsset[];
          const result = ((resp.data?.items || []) as AudioLibraryAsset[]).map(normalizeS3LibraryAsset);
          this.trackSelectableAssets = result;
          return result;
        } catch (err) {
          if (requestSeq !== this.s3SelectableFetchSeq) return [] as AudioAsset[];
          this.audioLibraryError = audioLibraryErrorMessage(err, '读取 S3 音频素材失败');
          this.trackSelectableAssets = [];
          return [] as AudioAsset[];
        }
      }
      const worldId = this.currentWorldId ?? this.filters.worldId ?? null;
      if (!this.isSystemAdmin && !worldId) {
        this.trackSelectableAssets = [];
        return [];
      }

      const playlistFilters: AudioSearchFilters = {
        query: '',
        tags: [],
        folderId: null,
        creatorIds: [],
        durationRange: null,
        hasSceneOnly: false,
        scope: this.isSystemAdmin ? undefined : 'world',
        worldId,
        includeCommon: true,
      };

      let page = 1;
      let total = 0;
      const assetMap = new Map<string, AudioAsset>();

      while (true) {
        const params = buildAssetQueryParams(playlistFilters, { page, pageSize, total: 0 });
        const resp = await api.get('/api/v1/audio/assets', { params });
        const raw = resp.data as PaginatedResult<AudioAsset> | AudioAsset[] | undefined;
        const items = normalizeAudioAssets(Array.isArray(raw) ? raw : raw?.items || []);
        total = !Array.isArray(raw) && typeof raw?.total === 'number' ? raw.total : items.length;
        for (const item of items) {
          if (item?.id) {
            assetMap.set(item.id, item);
          }
        }
        if (!items.length || assetMap.size >= total) {
          break;
        }
        page += 1;
      }

      const result = Array.from(assetMap.values());
      this.trackSelectableAssets = result;
      return result;
    },

    async fetchFolders(options?: FetchFoldersOptions) {
      const requestSeq = ++this.s3FolderFetchSeq;
      try {
        const params: Record<string, unknown> = {};
        const targetScope = options?.scope ?? this.filters.scope;
        const targetWorldId = normalizeFolderId(options?.worldId ?? this.filters.worldId);
        const includeCommon = options?.includeCommon ?? this.filters.includeCommon;
        const applyState = options?.applyState ?? true;
        if (this.audioLibrary.mode === 's3') {
          const resp = await api.get('/api/v1/audio/library/s3/prefixes', {
            params: { worldId: this.currentWorldId || undefined, prefix: this.audioLibrary.prefix, cursor: '', limit: 100, _refresh: audioLibraryCacheBust() },
          });
          if (requestSeq !== this.s3FolderFetchSeq) return [] as AudioFolder[];
          const prefixes = (resp.data?.prefixes || []) as AudioLibraryPrefix[];
          const items = prefixes.map((item) => ({
            id: item.ref,
            parentId: null,
            name: item.name,
            path: item.prefix,
          })) as unknown as AudioFolder[];
          if (applyState) {
            this.folders = items;
            this.folderPathLookup = buildFolderPathLookup(this.folders);
            this.audioLibraryPrefixes = prefixes;
            this.audioLibraryError = null;
          }
          return items;
        }
        if (!this.isSystemAdmin && !targetWorldId) {
          if (applyState) {
            this.folders = [];
            this.folderPathLookup = {};
          }
          return [];
        }
        if (targetScope) {
          params.scope = targetScope;
        }
        if (targetWorldId) {
          params.worldId = targetWorldId;
        }
        if (includeCommon !== undefined) {
          params.includeCommon = includeCommon;
        }
        const resp = await api.get('/api/v1/audio/folders', { params });
        if (requestSeq !== this.s3FolderFetchSeq) return [] as AudioFolder[];
        const items = (resp.data?.items || []) as AudioFolder[];
        if (applyState) {
          this.folders = items;
          this.folderPathLookup = buildFolderPathLookup(this.folders);
          await this.refreshLocalCacheWithFolderPaths();
        }
        return items;
      } catch (err) {
        if (requestSeq !== this.s3FolderFetchSeq) return [] as AudioFolder[];
        console.error('fetchFolders failed', err);
        if (this.audioLibrary.mode === 's3') {
          this.audioLibraryError = audioLibraryErrorMessage(err, '读取 S3 文件夹失败');
        }
        if (options?.applyState ?? true) {
          this.folders = [];
          this.folderPathLookup = {};
        }
        return [];
      }
    },

    async createFolder(payload: AudioFolderPayload) {
      this.folderActionLoading = true;
      try {
        if (this.audioLibrary.mode === 's3') {
          const parentPath = payload.parentId ? this.folderPathLookup[payload.parentId] || '' : this.audioLibrary.prefix;
          const prefix = `${String(parentPath || '').replace(/\/$/, '')}/${payload.name}`.replace(/^\//, '');
          await api.post('/api/v1/audio/library/folders', { prefix }, { params: { worldId: this.currentWorldId || undefined } });
          await this.fetchFolders();
          return null;
        }
        const effectivePayload = { ...payload };
        if (!effectivePayload.scope) {
          if (this.filters.scope) {
            effectivePayload.scope = this.filters.scope;
          } else if (!this.isSystemAdmin) {
            effectivePayload.scope = 'world';
          } else {
            effectivePayload.scope = 'common';
          }
        }
        if (effectivePayload.scope === 'world' && !effectivePayload.worldId) {
          effectivePayload.worldId = this.filters.worldId ?? this.currentWorldId ?? undefined;
        }
        const resp = await api.post('/api/v1/audio/folders', effectivePayload);
        await this.fetchFolders();
        return (resp.data?.item || null) as AudioFolder | null;
      } catch (err) {
        console.error('createFolder failed', err);
        throw err;
      } finally {
        this.folderActionLoading = false;
      }
    },

    async updateFolder(folderId: string, payload: Partial<AudioFolderPayload>) {
      if (!folderId) return;
      this.folderActionLoading = true;
      try {
        if (this.audioLibrary.mode === 's3') {
          throw new Error('S3 文件夹不支持数据库元数据编辑');
        }
        await api.patch(`/api/v1/audio/folders/${folderId}`, payload);
        await this.fetchFolders();
      } catch (err) {
        console.error('updateFolder failed', err);
        throw err;
      } finally {
        this.folderActionLoading = false;
      }
    },

    async deleteFolder(folderId: string) {
      if (!folderId) return;
      this.folderActionLoading = true;
      try {
        if (this.audioLibrary.mode === 's3') {
          const prefix = this.folderPathLookup[folderId];
          if (!prefix) throw new Error('S3 文件夹不存在');
          await api.delete('/api/v1/audio/library/folders', { params: { worldId: this.currentWorldId || undefined }, data: { prefix } });
          if (this.filters.folderId === folderId) this.filters.folderId = null;
          await this.fetchFolders();
          await this.fetchAssets({ pagination: { page: 1 } });
          return;
        }
        await api.delete(`/api/v1/audio/folders/${folderId}`);
        if (this.filters.folderId === folderId) {
          this.filters.folderId = null;
        }
        await this.fetchFolders();
        await this.fetchAssets({ pagination: { page: 1 } });
      } catch (err) {
        console.error('deleteFolder failed', err);
        throw err;
      } finally {
        this.folderActionLoading = false;
      }
    },

    selectTab(tab: AudioStudioState['activeTab']) {
      if (!this.canManage && tab !== 'player') {
        this.activeTab = 'player';
        return;
      }
      this.activeTab = tab;
    },

    // 本地让出背景音乐，不改写同步快照、音效板或用户的静音设置。
    duckForNetworkMusic(active: boolean) {
      const track = this.tracks.music;
      if (active) networkMusicDucked.add(track);
      else networkMusicDucked.delete(track);
      applyTrackGain(track);
    },

    async applyScene(sceneId: string | null, options?: { autoPlay?: boolean; force?: boolean; skipSync?: boolean }) {
      if (!sceneId || (!this.canManage && !options?.force)) return;
      const scene = this.scenes.find((item) => item.id === sceneId);
      if (!scene) return;
      const modeMismatchMessage = getAudioSceneModeMismatchMessage(scene, this.audioLibrary.mode);
      if (modeMismatchMessage) {
        throw new Error(modeMismatchMessage);
      }
      const applySeq = ++sceneApplySeq;
      const shouldPlay = options?.autoPlay ?? this.isPlaying;

      if (typeof window !== 'undefined' && this.pendingSyncHandle) {
        window.clearTimeout(this.pendingSyncHandle);
        this.pendingSyncHandle = null;
      }
      this.pendingCommitPayload = null;
      this.clearRetrySyncTimer();
      this.syncRetryAttempt = 0;
      this.pauseAll({ force: true, immediate: true });
      this.currentSceneId = sceneId;
      DEFAULT_TRACK_TYPES.forEach((type) => {
        const trackMeta = scene.tracks.find((t) => t.type === type) || createEmptyTrack(type);
        this.assignTrack(type, trackMeta, { force: true, deferLoad: true });
      });

      await Promise.all(
        DEFAULT_TRACK_TYPES.map(async (type) => {
          const assetId = this.tracks[type]?.assetId;
          if (assetId) {
            await this.loadTrackAsset(type, assetId, { force: true });
          }
        }),
      );
      if (applySeq !== sceneApplySeq || this.currentSceneId !== sceneId) {
        return;
      }
      if (shouldPlay) {
        await this.playAll({ force: true });
      } else {
        this.pauseAll({ force: true, immediate: true });
      }
      if (!options?.force && !options?.skipSync) {
        this.queuePlaybackSync({ syncReason: shouldPlay ? 'scene-switch-play' : 'scene-switch' });
      }
    },

    async captureStageMusicSnapshot(): Promise<StageMusicSnapshot | null> {
      if (!this.canManage) throw new Error('无权限读取音乐工作台');
      const serialized = serializeRuntimeTracks(this.tracks);
      if (serialized.some((track) => (track.playlistAssetIds?.length || 0) > 64)) {
        throw new Error('单轨播放列表不能超过 64 首');
      }
      const assetLookup = new Map<string, AudioAsset>();
      const remember = (asset: AudioAsset | null | undefined) => {
        if (asset?.id) assetLookup.set(asset.id, asset);
      };
      this.assets.forEach(remember);
      this.trackSelectableAssets.forEach(remember);
      DEFAULT_TRACK_TYPES.forEach((type) => {
        remember(this.tracks[type]?.asset);
        this.tracks[type]?.playlistAssets?.forEach(remember);
      });
      const referencedIds = [...new Set(serialized.flatMap((track) => [
        track.assetId,
        ...(track.playlistAssetIds || []),
      ]).filter((id): id is string => Boolean(id)))];
      await Promise.all(referencedIds.map(async (assetId) => {
        if (!assetLookup.has(assetId)) assetLookup.set(assetId, await this.fetchSingleAsset(assetId));
      }));
      return normalizeStageMusicSnapshot({
        version: 1,
        tracks: serialized.map((track) => ({
          type: track.type,
          asset: track.assetId ? { assetId: track.assetId, name: assetLookup.get(track.assetId)?.name || track.assetId } : null,
          volume: track.volume,
          fadeIn: track.fadeIn,
          fadeOut: track.fadeOut,
          loopEnabled: track.loopEnabled !== false,
          playbackRate: track.playbackRate || 1,
          playlistMode: track.playlistMode || null,
          playlist: (track.playlistAssetIds || []).map((assetId) => ({
            assetId,
            name: assetLookup.get(assetId)?.name || assetId,
          })),
          playlistIndex: track.playlistIndex || 0,
        })),
      });
    },

    async applyStageMusicSnapshot(snapshot: StageMusicSnapshot) {
      if (!this.canManage) throw new Error('无权限控制音乐工作台');
      const normalized = normalizeStageMusicSnapshot(snapshot);
      if (!normalized) return;
      const generation = this.playbackContextGeneration;
      const applySeq = ++sceneApplySeq;
      const referencedAssetIds = [...new Set(normalized.tracks.flatMap((track) => [
        track.asset?.assetId,
        ...track.playlist.map((asset) => asset.assetId),
      ]).filter((assetId): assetId is string => Boolean(assetId)))];
      await Promise.allSettled(referencedAssetIds.map((assetId) => (
        this.assets.some((asset) => asset.id === assetId)
          ? Promise.resolve()
          : this.fetchSingleAsset(assetId)
      )));
      if (generation !== this.playbackContextGeneration || applySeq !== sceneApplySeq) return;
      this.currentSceneId = null;
      this.isPlaying = true;
      normalized.tracks.forEach((track) => {
        this.assignTrack(track.type, {
          type: track.type,
          assetId: track.asset?.assetId || null,
          volume: track.volume,
          fadeIn: track.fadeIn,
          fadeOut: track.fadeOut,
          loopEnabled: track.loopEnabled,
          playbackRate: track.playbackRate,
          playlistFolderId: null,
          playlistMode: track.playlistMode,
          playlistAssetIds: track.playlist.map((asset) => asset.assetId),
          playlistIndex: track.playlistIndex,
        }, { force: true, deferLoad: true });
      });
      await Promise.all(normalized.tracks.map((track) => (
        track.asset ? this.loadTrackAsset(track.type, track.asset.assetId, { force: true }) : Promise.resolve()
      )));
      if (generation !== this.playbackContextGeneration || applySeq !== sceneApplySeq) return;
      await this.playAll();
      await this.commitPlaybackSync({ persist: true, syncReason: 'theater-scene-music' });
    },

    assignTrack(type: AudioTrackType, payload: AudioSceneTrack, options?: TrackMutationOptions) {
      if (!options?.force && !this.canManage) {
        return;
      }
      const prev = this.tracks[type];
      if (prev) releaseTrackPlayer(prev);
      this.tracks[type] = {
        ...createEmptyTrack(type),
        ...payload,
        id: prev?.id || nanoid(),
        status: payload.assetId ? 'loading' : 'idle',
        pendingSeek: options?.initialSeek ?? null,
      };
      if (payload.assetId && !options?.deferLoad) {
        this.loadTrackAsset(type, payload.assetId, options);
      }
      if (this.audioLibrary.mode === 's3' && payload.playlistAssetIds?.length) {
        const track = this.tracks[type];
        const refs = [...new Set(payload.playlistAssetIds.filter(Boolean))];
        void api.post('/api/v1/audio/library/assets/resolve', { worldId: this.currentWorldId || undefined, refs }).then((response) => {
          if (this.tracks[type] !== track) return;
          const assets = ((response.data?.items || []) as AudioLibraryAsset[]).map(normalizeS3LibraryAsset);
          assets.forEach((asset) => { this.audioLibraryResolveCache[asset.id] = asset; });
          track.playlistAssets = assets;
        }).catch((error) => {
          console.warn('resolve S3 playlist assets failed', error);
        });
      }
      if (!options?.force) {
        this.queuePlaybackSync();
      }
    },

    async assignAssetToTrack(type: AudioTrackType, asset: AudioAsset, options?: TrackMutationOptions) {
      const track = this.tracks[type];
      if (!track) return;
      if (!options?.force && !this.canManage) {
        return;
      }
      track.asset = asset;
      await this.loadTrackAsset(type, asset.id, options);
    },

    async loadTrackAsset(type: AudioTrackKey, assetId: string, options?: TrackMutationOptions) {
      const track = this.resolveTrack(type);
      if (!track) return;
      if (!options?.force && !this.canManage) {
        // 非管理端仅在远端同步时传 force
        return;
      }
      const autoPlay = options?.autoPlay ?? shouldAutoplayLoadedTrack(this.isPlaying, !!track.muted);
      releaseTrackPlayer(track);
      const requestId = track.loadRequestId;
      const isCurrent = () => this.resolveTrack(type) === track && track.loadRequestId === requestId && track.assetId === assetId;
      track.assetId = assetId;
      syncTrackPlaylistIndex(track, assetId);
      track.playRequested = autoPlay;
      track.endedRevision = null;
      track.endSyncPending = false;
      track.pendingSeek = options?.initialSeek ?? 0;
      track.status = 'loading';
      track.error = undefined;
      try {
        const asset = (track.asset?.id === assetId ? track.asset : null)
          || this.assets.find((item) => item.id === assetId) || (await this.fetchSingleAsset(assetId));
        if (!isCurrent()) return;
        track.asset = asset;
        const howl = await this.createHowlInstance(track, asset, { requestId, autoAdvance: !!options?.autoAdvance });
        if (!isCurrent()) {
          howl?.unload();
          return;
        }
      } catch (err) {
        if (!isCurrent()) return;
        console.error('loadTrackAsset error', err);
        const wasRequested = track.playRequested;
        const failedAutoAdvance = !!options?.autoAdvance && wasRequested;
        releaseTrackPlayer(track);
        track.status = 'error';
        track.error = '资源加载失败';
        this.handleLayerLoadFailure(track, wasRequested);
        this.refreshPlaybackFlags();
        if (failedAutoAdvance) this.markTrackEnded(track);
      }
      if (!options?.force) {
        this.queuePlaybackSync();
      }
    },

    async fetchSingleAsset(assetId: string) {
      if (this.audioLibrary.mode === 's3') {
        if (this.audioLibraryResolveCache[assetId]) return this.audioLibraryResolveCache[assetId];
        const resp = await api.post('/api/v1/audio/library/assets/resolve', { worldId: this.currentWorldId || undefined, refs: [assetId] });
        const item = (resp.data?.items || [])[0] as AudioLibraryAsset | undefined;
        if (!item) throw new Error('S3 audio asset not found');
        const asset = normalizeS3LibraryAsset(item);
        this.audioLibraryResolveCache[asset.id] = asset;
        this.upsertAssetLocally(asset);
        return asset;
      }
      const isOthersRestricted = (item: AudioAsset) => item.visibility === 'restricted' && item.createdBy !== useUserStore().info.id;
      const cached = this.audioLibraryResolveCache[assetId];
      if (cached && isOthersRestricted(cached)) return cached;
      const resp = await api.get(`/api/v1/audio/assets/${assetId}`);
      const asset = normalizeAudioAsset(resp.data as AudioAsset);
      if (isOthersRestricted(asset)) {
        this.audioLibraryResolveCache[asset.id] = asset;
        return asset;
      }
      this.upsertAssetLocally(asset);
      await audioDb.assets.put(toCachedMeta(asset));
      return asset;
    },

    buildRawStreamUrl(assetId: string) {
      return `${urlBase}/api/v1/audio/stream/${assetId}`;
    },

    async fetchPlayableStreamUrl(assetId: string) {
      const normalizedAssetId = String(assetId || '').trim();
      if (!normalizedAssetId) {
        throw new Error('assetId is empty');
      }
      if (useRawProtectedStreamMode()) {
        warnAudioSync('[AudioPlayback] raw stream fallback enabled', {
          runtime: this.runtimeKind,
          thirdPartyFrameLikely: this.thirdPartyFrameLikely,
          playSource: 'raw-stream',
          assetId: normalizedAssetId,
        });
        return this.buildRawStreamUrl(normalizedAssetId);
      }
      const now = Date.now();
      const cached = this.playableStreamCacheByAsset[normalizedAssetId];
      if (cached && cached.expiresAt - now > PLAYABLE_STREAM_REFRESH_SKEW_MS) {
        return cached.streamUrl;
      }
      this.refreshEmbeddedRuntimeSnapshot();
      const resp = this.audioLibrary.mode === 's3'
        ? await api.post('/api/v1/audio/library/play-token', { worldId: this.currentWorldId || undefined, ref: normalizedAssetId })
        : await api.post(`/api/v1/audio/assets/${normalizedAssetId}/play-token`);
      const data = resp.data as AudioPlayableStreamResponse;
      const streamUrl = String(data?.streamUrl || '').trim();
      if (!streamUrl) {
        throw new Error('play token response missing streamUrl');
      }
      const expiresAt = Number(data?.expiresAt || 0);
      this.playableStreamCacheByAsset = {
        ...this.playableStreamCacheByAsset,
        [normalizedAssetId]: {
          streamUrl,
          expiresAt: Number.isFinite(expiresAt) && expiresAt > 0 ? expiresAt : now + PLAYABLE_STREAM_REFRESH_SKEW_MS,
        },
      };
      return streamUrl;
    },

    async createHowlInstance(track: TrackRuntime, asset: AudioAsset, options: { requestId: number; autoAdvance: boolean }) {
      applyMasterVolume(this.masterVolume);
      const src = await this.fetchPlayableStreamUrl(asset.id);
      const format = getHowlerAudioFormat(asset);
      const ownsRequest = () => this.resolveTrack(track.key) === track
        && track.loadRequestId === options.requestId && track.assetId === asset.id;
      if (!ownsRequest()) return null;
      let discarded = false;
      const isCurrent = (id?: number) => {
        if (ownsRequest() && track.howl === howl) {
          return id === undefined || track.soundId === null || id === track.soundId;
        }
        if (!discarded) {
          discarded = true;
          howl.unload();
        }
        return false;
      };
      const howl = markRaw(new Howl({
        src: [src],
        format: format ? [format] : undefined,
        html5: true,
        preload: false,
        volume: track.muted ? 0 : track.volume,
        loop: shouldLoopTrack(track),
        rate: track.playbackRate ?? 1,
        onplay: (id) => {
          if (!isCurrent(id)) return;
          if (!track.playRequested) {
            howl.pause(id);
            return;
          }
          const starting = track.playPending;
          track.soundId = id;
          track.playPending = false;
          track.autoplayBlocked = false;
          if (trackPlaybackClocks.get(howl)?.blocked) seekPlaybackClock(track);
          trackPlaybackClocks.delete(howl);
          if (starting) fadeTrackGain(track, 1, track.fadeIn);
          track.status = 'playing';
          if (!isAudioLayerKey(track.key)) this.isPlaying = true;
          if (!this.isApplyingRemoteState) {
            startProgressWatcher(this);
          }
          this.pendingRemotePlay = this.allTrackRuntimes().some((item) => item.autoplayBlocked);
        },
        onpause: (id) => {
          if (!isCurrent(id)) return;
          track.playPending = false;
          if (track.playRequested) {
            if (!track.autoplayBlocked) this.startTrackPlayback(track);
            return;
          }
          track.status = 'paused';
          this.refreshPlaybackFlags();
        },
        onstop: (id) => {
          if (!isCurrent(id) || track.playRequested) return;
          cancelTrackFade(track);
          trackPlaybackClocks.delete(howl);
          track.playPending = false;
          track.status = 'ready';
          this.refreshPlaybackFlags();
        },
        onend: (id) => {
          if (!isCurrent(id) || track.autoplayBlocked || shouldLoopTrack(track) || howl.playing()) return;
          cancelTrackFade(track);
          trackPlaybackClocks.delete(howl);
          if (!track.playRequested) {
            if (track.pausedPosition != null) howl.seek(track.pausedPosition);
            return;
          }
          track.playRequested = false;
          track.playPending = false;
          track.autoplayBlocked = false;
          track.soundId = null;
          track.status = 'ready';
          // 播放列表模式下自动播放下一曲
          if (track.playlistMode && track.playlistAssetIds?.length) {
            void this.advancePlaylist(track.type, 1, { force: true, autoPlay: true, autoAdvance: true });
            return;
          }
          // 仅当所有轨道都空闲时停止进度监控
          this.refreshPlaybackFlags();
          if (!this.isApplyingRemoteState && this.allTracksIdle()) {
            stopProgressWatcher();
          }
          this.markTrackEnded(track);
          if (isAudioLayerKey(track.key)) this.scheduleLayerDisposal(track.key, LAYER_END_GRACE_MS);
        },
        onload: () => {
          if (!isCurrent()) return;
          track.duration = howl.duration();
          const targetSeek = track.pendingSeek ?? 0;
          if (targetSeek && targetSeek > 0 && !Number.isNaN(targetSeek)) {
            seekPlaybackClock(track, targetSeek);
          }
          if (track.playRequested) startTrackPlaybackClock(track, targetSeek);
          track.pendingSeek = null;
          if (track.status !== 'paused') track.status = 'ready';
          if (track.playRequested) this.startTrackPlayback(track);
        },
        onloaderror: (_, err) => {
          if (!isCurrent()) return;
          const wasRequested = track.playRequested;
          const failedAutoAdvance = options.autoAdvance && wasRequested;
          releaseTrackPlayer(track);
          track.status = 'error';
          track.error = String(err);
          this.handleLayerLoadFailure(track, wasRequested);
          warnAudioSync('[AudioPlayback] stream load failed', {
            runtime: this.runtimeKind,
            thirdPartyFrameLikely: this.thirdPartyFrameLikely,
            assetId: asset.id,
            playSource: useRawProtectedStreamMode() ? 'raw-stream' : 'signed-stream',
            status: 'load-error',
            error: String(err),
          });
          this.refreshPlaybackFlags();
          if (failedAutoAdvance) this.markTrackEnded(track);
        },
        onplayerror: (id, err) => {
          if (!isCurrent(id) || howl.playing()) return;
          cancelTrackFade(track);
          track.playPending = false;
          // 暂停后的迟到回调不能恢复重试；重复错误也不能清除播放意图。
          if (!track.playRequested) return;
          markTrackPlaybackBlocked(track);
          // 自动播放被阻止时，设置为暂停状态而非错误状态
          // 用户可以通过点击播放按钮手动触发
          console.warn('Play error (likely autoplay blocked):', err);
          warnAudioSync('[AudioPlayback] play error', {
            runtime: this.runtimeKind,
            thirdPartyFrameLikely: this.thirdPartyFrameLikely,
            assetId: asset.id,
            playSource: useRawProtectedStreamMode() ? 'raw-stream' : 'signed-stream',
            status: 'play-error',
            error: String(err),
          });
          this.refreshPlaybackFlags();
          this.pendingRemotePlay = true;
          // 尝试解锁音频上下文
          if (typeof Howler !== 'undefined' && Howler.ctx?.state === 'suspended') {
            Howler.ctx.resume().catch(() => {});
          }
        },
      }));
      track.howl = howl;
      howl.load();
      return howl;
    },

    // 唯一的播放启动入口。先记录意图和 pending，再调用 Howler，避免加载及解锁期间重复排队。
    startTrackPlayback(track: TrackRuntime) {
      const howl = track.howl;
      if (this.resolveTrack(track.key) !== track || !howl || !track.assetId || !this.hasPlaybackAuthority) return;
      const isLayer = isAudioLayerKey(track.key);
      const wasRequested = track.playRequested;
      track.playRequested = true;
      track.endedRevision = null;
      if (track.pausedPosition != null && howl.state() === 'loaded') {
        howl.seek(track.pausedPosition);
        track.pausedPosition = null;
      }
      if (howl.playing()) {
        if (!wasRequested) fadeTrackGain(track, 1, track.fadeIn);
        track.status = 'playing';
        track.autoplayBlocked = false;
        if (!isLayer) this.isPlaying = true;
        return;
      }
      if (track.playPending || howl.state() !== 'loaded') return;
      if (trackPlaybackClocks.get(howl)?.blocked) {
        seekPlaybackClock(track);
      } else if (!trackPlaybackClocks.has(howl)) {
        startTrackPlaybackClock(track, trackPlaybackPosition(track));
      }
      howl.loop(shouldLoopTrack(track));
      howl.rate(track.playbackRate ?? 1);
      fadeTrackGain(track, track.fadeIn > 0 ? 0 : 1, 0);
      track.playPending = true;
      track.autoplayBlocked = false;
      track.status = 'playing';
      if (!isLayer) this.isPlaying = true;
      if (Howler.ctx?.state === 'suspended') Howler.ctx.resume().catch(() => {});
      try {
        const id = howl.play(track.soundId ?? undefined);
        if (typeof id === 'number') {
          track.soundId = id;
        } else if (id !== undefined) {
          trackPlaybackClocks.delete(howl);
          track.playRequested = false;
          track.playPending = false;
          track.status = 'paused';
          this.refreshPlaybackFlags();
        }
        // seek 已到结尾时 Howler 返回 undefined，随后异步派发 end；保留意图供 end 完成同步。
      } catch (err) {
        cancelTrackFade(track);
        track.playPending = false;
        markTrackPlaybackBlocked(track);
        this.pendingRemotePlay = true;
        this.refreshPlaybackFlags();
        warnAudioSync('[AudioPlayback] start failed', err);
      }
    },

    markTrackEnded(track: TrackRuntime) {
      const scopeKey = this.getScopeKey(this.currentChannelId, this.worldPlaybackEnabled);
      const applyingRevision = this.getScopeKeyFromPayload(this.remoteState) === scopeKey
        ? this.getRevisionFromPayload(this.remoteState) : 0;
      track.endedRevision = Math.max(this.lastAppliedRevisionByScope[scopeKey] || 0, applyingRevision);
      track.endSyncPending = true;
      this.syncNaturalEnds();
    },

    syncNaturalEnds() {
      if (this.isApplyingRemoteState || !this.canManage || !this.hasPlaybackAuthority || !this.currentChannelId) return;
      const ended = this.allTrackRuntimes().filter((track) => track.endSyncPending && !track.localOnly);
      if (!ended.length) return;
      ended.forEach((track) => { track.endSyncPending = false; });
      void this.commitPlaybackSync({ persist: true, syncReason: 'track-ended' });
    },

    async playAll(options?: { force?: boolean }) {
      if (!options?.force && !this.canManage) {
        return;
      }
      this.isPlaying = true;
      DEFAULT_TRACK_TYPES.forEach((type) => {
        const track = this.tracks[type];
        if (track?.howl && track.assetId && !track.muted) {
          this.startTrackPlayback(track);
        } else if (track?.assetId && !track.muted && track.status === 'loading') {
          track.playRequested = true;
        }
      });
      startProgressWatcher(this);
      if (!options?.force) {
        this.queuePlaybackSync({ syncReason: 'play-all' });
      }
    },

    pauseAll(options?: { force?: boolean; immediate?: boolean }) {
      if (!options?.force && !this.canManage) {
        return;
      }
      DEFAULT_TRACK_TYPES.forEach((type) => {
        this.pauseTrack(type, { force: true, immediate: options?.immediate });
      });
      this.isPlaying = false;
      stopProgressWatcher();
      if (!options?.force) {
        void this.commitPlaybackSync({ persist: true, syncReason: 'pause-all' });
      }
    },

    togglePlay() {
      if (!this.canManage) return;
      this.refreshPlaybackFlags();
      if (this.isPlaying) {
        this.pauseAll();
      } else {
        this.playAll();
      }
    },

    seekAll(deltaSeconds: number, options?: { force?: boolean }) {
      if (!options?.force && !this.canManage) {
        return;
      }
      DEFAULT_TRACK_TYPES.forEach((type) => {
        const track = this.tracks[type];
        if (!track?.howl) return;
        const current = trackPlaybackPosition(track);
        if (!track.playRequested) this.pauseTrack(type, { force: true, immediate: true });
        const target = Math.max(0, current + deltaSeconds);
        track.howl.seek(target);
        rebaseTrackPlaybackClock(track, target);
        if (!track.playRequested) track.pausedPosition = target;
      });
      this.updateProgressFromPlayers();
      if (!options?.force) {
        void this.commitPlaybackSync({ persist: true, syncReason: 'seek-all' });
      }
    },

    seekToSeconds(position: number, options?: { force?: boolean }) {
      const target = Math.max(0, position);
      DEFAULT_TRACK_TYPES.forEach((type) => {
        const track = this.tracks[type];
        if (!track) return;
        if (track.howl) {
          if (!track.playRequested) this.pauseTrack(type, { force: true, immediate: true });
          track.howl.seek(target);
          rebaseTrackPlaybackClock(track, target);
          if (!track.playRequested) track.pausedPosition = target;
        } else {
          track.pendingSeek = target;
        }
      });
      this.updateProgressFromPlayers();
      if (!options?.force && this.canManage) {
        void this.commitPlaybackSync({ persist: true, syncReason: 'seek-to-seconds' });
      }
    },

    seekTrack(type: AudioTrackKey, position: number) {
      const track = this.resolveTrack(type);
      if (!track) return;
      const target = Math.max(0, position);
      if (track.howl) {
        if (!track.playRequested) this.pauseTrack(type, { force: true, immediate: true });
        track.howl.seek(target);
        rebaseTrackPlaybackClock(track, target);
        if (!track.playRequested) track.pausedPosition = target;
      } else {
        track.pendingSeek = target;
      }
      this.updateProgressFromPlayers();
      if (this.canManage) {
        void this.commitPlaybackSync({ persist: true, syncReason: 'seek-track' });
      }
    },

    playTrack(type: AudioTrackKey) {
      const track = this.resolveTrack(type);
      if (!track?.assetId) return;
      if (!track.howl && track.status === 'loading') {
        track.playRequested = true;
        if (!isAudioLayerKey(type)) this.isPlaying = true;
      } else {
        this.startTrackPlayback(track);
      }
      // 启动进度监控（如果未启动）
      startProgressWatcher(this);
      if (this.canManage) {
        this.queuePlaybackSync();
      }
    },

    pauseTrack(type: AudioTrackKey, options?: { force?: boolean; immediate?: boolean }) {
      const track = this.resolveTrack(type);
      if (!track) return;
      const pausePosition = trackPlaybackPosition(track);
      track.playRequested = false;
      track.autoplayBlocked = false;
      const howl = track.howl;
      if (howl?.state() === 'loaded' && track.pausedPosition == null) {
        track.pausedPosition = pausePosition;
      }
      if (howl) trackPlaybackClocks.delete(howl);
      const finishPause = () => {
        if (this.resolveTrack(type) !== track || track.howl !== howl || track.playRequested || !howl) return;
        howl.pause(track.soundId ?? undefined);
        if (howl.state() === 'loaded' && track.pausedPosition != null) howl.seek(track.pausedPosition);
      };
      // 保留 pending 锁直到 Howler 的 pause/playerror 回调，避免尚未兑现的 play 被再次启动。
      if (howl && !options?.immediate && !track.playPending && howl.playing()) {
        fadeTrackGain(track, 0, track.fadeOut, finishPause);
      } else {
        cancelTrackFade(track);
        if (howl && (track.playPending || howl.playing())) finishPause();
        else if (howl?.state() === 'loaded' && track.pausedPosition != null) howl.seek(track.pausedPosition);
      }
      track.status = 'paused';
      this.refreshPlaybackFlags();
      // 仅当所有轨道都空闲时才停止进度监控
      if (this.allTracksIdle()) {
        stopProgressWatcher();
      }
      if (!options?.force && this.canManage) {
        this.queuePlaybackSync();
      }
    },

    toggleTrackPlay(type: AudioTrackType) {
      const track = this.tracks[type];
      if (!track?.howl) return;
      if (isTrackPlaybackActive(track)) {
        this.pauseTrack(type);
      } else {
        this.playTrack(type);
      }
    },

    setTrackFadeIn(type: AudioTrackType, value: number) {
      const track = this.tracks[type];
      if (!track) return;
      track.fadeIn = value;
      if (this.canManage) {
        this.queuePlaybackSync();
      }
    },

    setTrackFadeOut(type: AudioTrackType, value: number) {
      const track = this.tracks[type];
      if (!track) return;
      track.fadeOut = value;
      if (this.canManage) {
        this.queuePlaybackSync();
      }
    },

    setTrackLoop(type: AudioTrackType, enabled: boolean) {
      const track = this.tracks[type];
      if (!track) return;
      track.loopEnabled = enabled;
      if (track.howl) {
        track.howl.loop(shouldLoopTrack(track));
      }
      if (this.canManage) {
        this.queuePlaybackSync();
      }
    },

    toggleTrackLoop(type: AudioTrackType) {
      const track = this.tracks[type];
      if (!track) return;
      this.setTrackLoop(type, !(track.loopEnabled ?? true));
    },

    setTrackPlaybackRate(type: AudioTrackType, rate: number) {
      const track = this.tracks[type];
      if (!track) return;
      rebaseTrackPlaybackClock(track, trackPlaybackPosition(track), rate);
      track.playbackRate = rate;
      if (track.howl) {
        track.howl.rate(rate);
      }
      if (this.canManage) {
        this.queuePlaybackSync();
      }
    },

    setMasterVolume(volume: number) {
      this.masterVolume = applyMasterVolume(volume);
      persistMasterVolume(this.masterVolume);
    },

    clearTrack(type: AudioTrackType) {
      const track = this.tracks[type];
      if (!track) return;
      releaseTrackPlayer(track);
      this.tracks[type] = createEmptyTrack(type);
      this.refreshPlaybackFlags();
      if (this.allTracksIdle()) {
        this.isPlaying = false;
        stopProgressWatcher();
      }
      if (this.canManage) {
        this.queuePlaybackSync();
      }
    },

    setTrackVolume(type: AudioTrackKey, value: number) {
      const track = this.resolveTrack(type);
      if (!track) return;
      track.volume = value;
      this.applyEffectiveVolume(type);
      if (this.canManage) {
        this.queuePlaybackSync();
      }
    },

    toggleTrackMute(type: AudioTrackKey) {
      const track = this.resolveTrack(type);
      if (!track) return;
      track.muted = !track.muted;
      track.solo = false;
      this.applyEffectiveVolume(type);
      if (this.canManage) {
        this.queuePlaybackSync();
      }
    },

    toggleTrackSolo(type: AudioTrackType) {
      const target = this.tracks[type];
      if (!target) return;
      const nextState = !target.solo;
      DEFAULT_TRACK_TYPES.forEach((key) => {
        const track = this.tracks[key];
        if (!track) return;
        track.solo = key === type ? nextState : false;
        track.muted = nextState ? key !== type : track.muted;
        this.applyEffectiveVolume(key);
      });
      if (this.canManage) {
        this.queuePlaybackSync();
      }
    },

    applyEffectiveVolume(type: AudioTrackKey) {
      const track = this.resolveTrack(type);
      if (!track?.howl) return;
      applyTrackGain(track);
    },

    setPlaybackRate(rate: number, options?: { force?: boolean }) {
      if (!options?.force && !this.canManage) return;
      this.playbackRate = rate;
      DEFAULT_TRACK_TYPES.forEach((type) => {
        const track = this.tracks[type];
        if (track) rebaseTrackPlaybackClock(track, trackPlaybackPosition(track), rate);
        track?.howl?.rate(rate);
      });
      if (!options?.force) {
        this.queuePlaybackSync();
      }
    },

    toggleLoop(options?: { force?: boolean }) {
      if (!options?.force && !this.canManage) return;
      this.loopEnabled = !this.loopEnabled;
      DEFAULT_TRACK_TYPES.forEach((type) => {
        const track = this.tracks[type];
        if (track) track.loopEnabled = this.loopEnabled;
        if (track?.howl) {
          track.howl.loop(shouldLoopTrack(track));
        }
      });
      if (!options?.force) {
        this.queuePlaybackSync();
      }
    },

    updateProgressFromPlayers() {
      let anyBuffering = false;
      DEFAULT_TRACK_TYPES.forEach((type) => {
        const track = this.tracks[type];
        if (!track?.howl) return;
        const duration = track.howl.duration();
        if (duration > 0) {
          track.progress = trackPlaybackPosition(track) / duration;
        }
        const sound = (track.howl as any)?._sounds?.[0]?._node as HTMLAudioElement | undefined;
        if (sound && sound.buffered.length) {
          const end = sound.buffered.end(sound.buffered.length - 1);
          track.buffered = Math.min(1, end / duration);
          anyBuffering = track.buffered < 1;
        }
      });
      this.bufferMessage = anyBuffering ? '正在边下边播' : '已缓存全部音频';
    },

    allTracksIdle() {
      return DEFAULT_TRACK_TYPES.every((type) => {
        const track = this.tracks[type];
        const status = normalizeTrackStatus(track);
        return !track || status === 'idle' || status === 'ready' || status === 'paused';
      });
    },

    anyTrackPlaying() {
      return hasAnyActivePlayback(DEFAULT_TRACK_TYPES.map((type) => this.tracks[type]));
    },

    refreshPlaybackFlags() {
      DEFAULT_TRACK_TYPES.forEach((type) => {
        const track = this.tracks[type];
        if (!track) return;
        track.status = normalizeTrackStatus(track);
      });
      this.isPlaying = this.anyTrackPlaying();
    },

    async applyFilters(filters: Partial<AudioSearchFilters>) {
      const mergedFilters: AudioSearchFilters = {
        ...this.filters,
        ...filters,
      };
      mergedFilters.folderId = normalizeFolderId(mergedFilters.folderId) ?? null;
      this.filters = mergedFilters;
      this.assetPagination.page = 1;
      await this.fetchFolders();
      await this.fetchAssets({ pagination: { page: 1 } });
    },

    async searchAssetsLocally(keyword: string) {
      this.filters.query = keyword;
      if (!keyword.trim()) {
        this.filteredAssets = this.assets;
        return;
      }
      const normalizedKeyword = keyword.trim();
      const loadPromise = ensurePinyinLoaded();
      const lookup = this.folderPathLookup;
      const applyLocalFilter = () => {
        this.filteredAssets = this.assets.filter((asset) => {
          const folderPath = asset.folderId ? lookup[asset.folderId] ?? '' : '';
          const description = asset.description ?? '';
          const targets = [
            asset.name,
            (asset as any).objectKey ?? '',
            asset.tags.join(' '),
            asset.createdBy,
            folderPath,
            description,
          ];
          return targets.some((target) => matchText(normalizedKeyword, target || ''));
        });
      };
      applyLocalFilter();
      void loadPromise.then((loaded) => {
        if (!loaded) return;
        if (this.filters.query !== keyword) return;
        applyLocalFilter();
      });
      if (this.filteredAssets.length === 0) {
        try {
          await this.fetchAssets({ filters: { query: keyword }, pagination: { page: 1 } });
        } catch (err) {
          console.warn('远程搜索失败', err);
        }
      }
    },

    async setAssetPage(page: number) {
      if (page <= 0) return;
      this.assetPagination.page = page;
      await this.fetchAssets({ pagination: { page } });
    },

    async setAssetPageSize(pageSize: number) {
      if (pageSize <= 0) return;
      this.assetPagination.pageSize = pageSize;
      this.assetPagination.page = 1;
      await this.fetchAssets({ pagination: { page: 1, pageSize } });
    },

    async setAssetSort(sortBy: NonNullable<AudioSearchFilters['sortBy']>) {
      const currentSortBy = this.filters.sortBy ?? 'updatedAt';
      const currentSortOrder = this.filters.sortOrder ?? 'asc';
      const nextSortOrder = currentSortBy === sortBy ? (currentSortOrder === 'asc' ? 'desc' : 'asc') : 'asc';
      await this.applyFilters({
        sortBy,
        sortOrder: nextSortOrder,
      });
    },

    async setManualSortEnabled(enabled: boolean) {
      await this.applyFilters({
        manualSort: enabled,
      });
    },

    setSelectedAsset(assetId: string | null) {
      this.selectedAssetId = assetId;
    },

    upsertAssetLocally(asset: AudioAsset) {
      const normalizedAsset = normalizeAudioAsset(asset);
      const next = upsertAudioAssetCollections(
        {
          assets: this.assets,
          filteredAssets: this.filteredAssets,
          trackSelectableAssets: this.trackSelectableAssets,
          selectedAssetId: this.selectedAssetId,
        },
        normalizedAsset,
      );
      this.assets = next.assets;
      this.filteredAssets = next.filteredAssets;
      this.trackSelectableAssets = next.trackSelectableAssets;
      this.selectedAssetId = next.selectedAssetId;
    },

    removeAssetLocally(assetId: string) {
      const filterList = (list: AudioAsset[]) => list.filter((item) => item.id !== assetId);
      this.assets = filterList(this.assets);
      this.filteredAssets = filterList(this.filteredAssets);
      this.trackSelectableAssets = filterList(this.trackSelectableAssets);
      if (this.selectedAssetId === assetId) {
        this.selectedAssetId = this.filteredAssets[0]?.id ?? null;
      }
    },

    async updateAssetMeta(assetId: string, payload: AudioAssetMutationPayload) {
      if (!assetId) return;
      this.assetMutationLoading = true;
      try {
        if (this.audioLibrary.mode === 's3') {
          const existing = this.assets.find((item) => item.id === assetId);
          const targetPrefix = payload.folderId ? this.folderPathLookup[payload.folderId] || this.audioLibrary.prefix : this.audioLibrary.prefix;
          const resp = await api.patch('/api/v1/audio/library/assets', {
            ref: assetId,
            name: payload.name || existing?.name,
            targetPrefix,
            expectedEtag: (existing as any)?.etag || '',
            ...(payload.contentType ? { contentType: payload.contentType } : {}),
          }, { params: { worldId: this.currentWorldId || undefined } });
          if (resp.data?.item) this.upsertAssetLocally(normalizeS3LibraryAsset(resp.data.item as AudioLibraryAsset));
          await this.fetchAssets({ pagination: { page: this.assetPagination.page }, silent: true });
          return;
        }
        const resp = await api.patch(`/api/v1/audio/assets/${assetId}`, payload);
        const updated = resp.data as AudioAsset | undefined;
        if (updated) {
          this.upsertAssetLocally(updated);
        } else {
          const existing = this.assets.find((item) => item.id === assetId);
          if (existing) {
            this.upsertAssetLocally({ ...existing, ...payload });
          }
        }
        await this.persistAssetsToCache();
        await this.fetchAssets({ pagination: { page: this.assetPagination.page }, silent: true });
      } catch (err) {
        console.error('updateAssetMeta failed', err);
        throw err;
      } finally {
        this.assetMutationLoading = false;
      }
    },

    async deleteAsset(assetId: string, options?: { forceDetach?: boolean }) {
      if (!assetId) return;
      this.assetMutationLoading = true;
      try {
        if (this.audioLibrary.mode === 's3') {
          await api.delete('/api/v1/audio/library/assets', {
            params: { worldId: this.currentWorldId || undefined },
            data: { ref: assetId, forceDetach: options?.forceDetach === true, expectedEtag: (this.assets.find((item) => item.id === assetId) as any)?.etag || '' },
          });
          this.removeAssetLocally(assetId);
          await this.fetchAssets({ pagination: { page: this.assetPagination.page }, silent: false });
          return { message: 'ok' } as AudioDeleteResult;
        }
        const resp = await api.delete<AudioDeleteResult>(`/api/v1/audio/assets/${assetId}`, {
          params: options?.forceDetach ? { forceDetach: true } : undefined,
        });
        this.removeAssetLocally(assetId);
        this.assetPagination.total = Math.max(0, this.assetPagination.total - 1);
        const nextPage = this.filteredAssets.length
          ? this.assetPagination.page
          : Math.max(1, this.assetPagination.page - 1);
        await this.fetchAssets({ pagination: { page: nextPage }, silent: false });
        return resp.data;
      } catch (err) {
        console.error('deleteAsset failed', err);
        throw err;
      } finally {
        this.assetMutationLoading = false;
      }
    },

    async batchUpdateAssets(assetIds: string[], payload: AudioAssetMutationPayload) {
      if (!assetIds?.length) {
        return { success: 0, failed: 0, failures: [] };
      }
      if ((payload.scope || payload.worldId !== undefined) && !this.isSystemAdmin) {
        throw new Error('无权限调整素材级别');
      }
      this.assetBulkLoading = true;
      try {
        const tasks = assetIds.map((id) => api.patch(`/api/v1/audio/assets/${id}`, payload));
        const results = await Promise.allSettled(tasks);
        let success = 0;
        const failures: { assetId: string; reason: string }[] = [];
        results.forEach((result, index) => {
          if (result.status === 'fulfilled') {
            success += 1;
            const updated = result.value.data as AudioAsset | undefined;
            if (updated) {
              this.upsertAssetLocally(updated);
            } else {
              const existing = this.assets.find((item) => item.id === assetIds[index]);
              if (existing) {
                this.upsertAssetLocally({ ...existing, ...payload });
              }
            }
            return;
          }
          failures.push({
            assetId: assetIds[index],
            reason: result.reason?.response?.data?.message || result.reason?.response?.data?.error || result.reason?.message || '更新失败',
          });
        });
        if (success) {
          await this.persistAssetsToCache();
          await this.fetchAssets({ pagination: { page: this.assetPagination.page }, silent: true });
        }
        return { success, failed: failures.length, failures };
      } finally {
        this.assetBulkLoading = false;
      }
    },

    async batchDeleteAssets(assetIds: string[]): Promise<AudioAssetBatchDeleteSummary> {
      if (!assetIds?.length) {
        return { success: 0, failed: 0, failures: [] };
      }
      this.assetBulkLoading = true;
      try {
        const tasks = assetIds.map((id) => api.delete(`/api/v1/audio/assets/${id}`));
        const results = await Promise.allSettled(tasks);
        let success = 0;
        const failures: AudioBulkDeleteFailure[] = [];
        results.forEach((result, index) => {
          if (result.status === 'fulfilled') {
            success += 1;
            this.removeAssetLocally(assetIds[index]);
            return;
          }
          const payload = result.reason?.response?.data as AudioDeleteConflictPayload | undefined;
          failures.push({
            assetId: assetIds[index],
            reason: payload?.message || result.reason?.response?.data?.error || result.reason?.message || '删除失败',
            usageSummary: payload?.usage,
          });
        });
        if (success) {
          this.assetPagination.total = Math.max(0, this.assetPagination.total - success);
        }
        await this.fetchAssets({ pagination: { page: this.assetPagination.page }, silent: false });
        return { success, failed: failures.length, failures };
      } finally {
        this.assetBulkLoading = false;
      }
    },

    async reorderAssets(assetIds: string[], movedIds: string[]) {
      if (!assetIds.length) return;
      this.assetBulkLoading = true;
      const previousAssets = [...this.assets];
      const previousFilteredAssets = [...this.filteredAssets];
      try {
        const draggedAssets = this.filteredAssets.filter((asset) => assetIds.includes(asset.id));
        const positiveOrders = draggedAssets.map((asset) => asset.sortOrder ?? 0).filter((order) => order > 0);
        const baseSortOrder = positiveOrders.length ? Math.min(...positiveOrders) : 1000;
        const orderMap = new Map(assetIds.map((id, index) => [id, baseSortOrder + index * 1000] as const));
        const applyLocalOrder = (list: AudioAsset[]) =>
          list.map((asset) => ({
            ...asset,
            sortOrder: orderMap.get(asset.id) ?? asset.sortOrder ?? 0,
            manualSorted: movedIds.includes(asset.id) ? true : asset.manualSorted,
          }));
        this.assets = applyLocalOrder(this.assets);
        this.filteredAssets = applyLocalOrder(this.filteredAssets);
        const resp = await api.post<{ items?: AudioAsset[] }>('/api/v1/audio/assets/reorder', { ids: assetIds, movedIds });
        const items = normalizeAudioAssets(resp.data?.items || []);
        items.forEach((item) => this.upsertAssetLocally(item));
        await this.persistAssetsToCache();
        await this.fetchAssets({ pagination: { page: this.assetPagination.page }, silent: true });
      } catch (err) {
        this.assets = previousAssets;
        this.filteredAssets = previousFilteredAssets;
        throw err;
      } finally {
        this.assetBulkLoading = false;
      }
    },

    async persistAssetsToCache() {
      if (this.audioLibrary.mode === 's3') return;
      if (!this.assets.length) return;
      const lookup = this.folderPathLookup;
      try {
        const metas = this.assets.map((asset) => {
          const folderPath = asset.folderId ? lookup[asset.folderId] ?? '' : '';
          return toCachedMeta(asset, folderPath);
        });
        await audioDb.assets.bulkPut(metas);
      } catch (cacheErr) {
        console.warn('audio cache write skipped', cacheErr);
      }
    },

    async refreshLocalCacheWithFolderPaths() {
      await this.persistAssetsToCache();
    },

    async handleUpload(
      files: FileList | File[],
      options?: { scope?: AudioAssetScope; worldId?: string; folderId?: string | null }
    ) {
      if (!this.canManage && !this.canManageCurrentWorld) return [] as UploadTaskState[];
      const uploadScope = options?.scope ?? (this.isSystemAdmin ? 'common' : 'world');
      const uploadWorldId = options?.worldId ?? (uploadScope === 'world' ? this.currentWorldId : null);
      const uploadFolderId = normalizeFolderId(options?.folderId) ?? null;
      const list = Array.from(files);
      const tasks: UploadTaskState[] = [];
      for (const file of list) {
        const task: UploadTaskState = {
          id: nanoid(),
          filename: file.name,
          size: file.size,
          progress: 0,
          status: 'pending',
          retryCount: 0,
          createdAt: Date.now(),
        };
        tasks.push(task);
        this.uploadTasks.push(task);
      }
      const concurrency = 2;
      const uploadTask = async (file: File, task: UploadTaskState) => {
        await this.uploadSingleFile(file, task, {
          scope: uploadScope,
          worldId: uploadWorldId ?? undefined,
          folderId: uploadFolderId ?? undefined,
        });
      };
      const queue = list.map((file, i) => ({ file, task: tasks[i] }));
      const running: Promise<void>[] = [];
      for (const item of queue) {
        const promise = uploadTask(item.file, item.task).finally(() => {
          const idx = running.indexOf(promise);
          if (idx >= 0) running.splice(idx, 1);
        });
        running.push(promise);
        if (running.length >= concurrency) {
          await Promise.race(running);
        }
      }
      await Promise.all(running);
      const results = await Promise.allSettled([
        this.fetchAssets(),
        this.fetchTrackSelectableAssets(),
      ]);
      if (results[0]?.status === 'rejected') {
        console.warn('refresh assets after upload failed', results[0].reason);
      }
      if (results[1]?.status === 'rejected') {
        console.warn('refresh selectable assets after upload failed', results[1].reason);
      }
      // 返回本次任务（含服务端分配的 assetId），供音效板等调用方直接引用新素材。
      return tasks;
    },

    async uploadSingleFile(
      file: File,
      task: UploadTaskState,
      options?: { scope?: AudioAssetScope; worldId?: string; folderId?: string }
    ) {
      const maxRetries = 2;
      const doUpload = async (): Promise<boolean> => {
        try {
          task.status = 'uploading';
          task.error = undefined;
          task.progress = 0;
          const formData = new FormData();
          formData.append('file', file);
          if (options?.scope) {
            formData.append('scope', options.scope);
          }
          if (options?.worldId) {
            formData.append('worldId', options.worldId);
          }
          if (options?.folderId) {
            formData.append('folderId', options.folderId);
          }
          const uploadEndpoint = this.audioLibrary.mode === 's3' ? '/api/v1/audio/library/upload' : '/api/v1/audio/assets/upload';
          if (this.audioLibrary.mode === 's3') {
            formData.append('prefix', (this.filters.folderId && this.folderPathLookup[this.filters.folderId]) || this.audioLibrary.prefix);
            if (this.currentWorldId) formData.append('worldId', this.currentWorldId);
          }
          const resp = await api.post(uploadEndpoint, formData, {
            headers: { 'Content-Type': 'multipart/form-data' },
            timeout: Math.max(getUploadTimeoutMs(), 180_000),
          });
          if (!resp.data || typeof resp.data !== 'object' || !resp.data.item) {
            task.status = 'error';
            task.error = '上传接口返回了非预期响应，请检查服务器或反向代理的上传限制';
            return false;
          }
          const serverStatus = resp.data?.status;
          const uploadedAsset = this.audioLibrary.mode === 's3'
            ? (resp.data?.item ? normalizeS3LibraryAsset(resp.data.item as AudioLibraryAsset) : undefined)
            : (resp.data?.item as AudioAsset | undefined);
          const assetId = this.audioLibrary.mode === 's3' ? resp.data?.item?.ref : resp.data?.item?.id;
          if (assetId) {
            task.assetId = assetId;
          }
          if (uploadedAsset) {
            this.upsertAssetLocally(uploadedAsset);
          }
          if (this.audioLibrary.mode === 's3') {
            task.status = 'success';
          } else if (serverStatus === 'processing') {
            task.status = 'transcoding';
            startTranscodeWatcher(this);
          } else if (serverStatus === 'failed') {
            task.status = 'error';
            task.error = '转码失败';
          } else if (serverStatus) {
            task.status = 'success';
          } else {
            task.status = resp.data?.needsTranscode ? 'transcoding' : 'success';
          }
          task.progress = 100;
          return true;
        } catch (err: any) {
          const status = err?.response?.status;
          const isRetryable = !status || status >= 500 || status === 429;
          if (isRetryable && (task.retryCount ?? 0) < maxRetries) {
            task.retryCount = (task.retryCount ?? 0) + 1;
            task.progress = 0;
            await new Promise((r) => setTimeout(r, 1000 * task.retryCount!));
            return doUpload();
          }
          task.status = 'error';
          const responseData = err?.response?.data;
          const isHtmlResponse = (typeof responseData === 'string' && /<\s*!doctype html|<\s*html/i.test(responseData))
            || /unexpected token.*</i.test(String(err?.message || ''));
          task.error = isHtmlResponse
            ? `服务器返回了 HTML 错误页（HTTP ${status || '未知'}），请检查反向代理上传限制与服务端日志`
            : responseData?.message || responseData?.error || err?.message || '上传失败';
          return false;
        }
      };
      await doUpload();
    },

    async fetchImportBrowser(path = '') {
      if (!this.canManage) return null;
      if (!this.importEnabled) {
        this.importError = '未启用导入目录';
        return null;
      }
      this.importBrowseLoading = true;
      this.importError = null;
      try {
        const params = path ? { path } : undefined;
        const resp = await api.get('/api/v1/audio/assets/import/browser', { params });
        const browse = resp.data as AudioImportBrowseResult;
        this.importBrowse = browse;
        this.importDirectoryTree = browse.tree || [];
        this.importCurrentPath = browse.currentPath || '';
        return browse;
      } catch (err: any) {
        this.importError = err?.response?.data?.message || err?.message || '读取导入目录失败';
        this.importBrowse = null;
        this.importDirectoryTree = [];
        this.importCurrentPath = '';
        return null;
      } finally {
        this.importBrowseLoading = false;
      }
    },

    async startImportJob(options: {
      directory?: string;
      all: boolean;
      paths?: string[];
      scope?: AudioAssetScope;
      worldId?: string;
      folderId?: string | null;
    }) {
      if (!this.canManage) return null;
      if (!this.importEnabled) {
        this.importError = '未启用导入目录';
        return null;
      }
      this.importJobLoading = true;
      this.importError = null;
      this.importJobStatus = null;
      try {
        const resp = await api.post('/api/v1/audio/assets/import', {
          directory: options.directory ?? this.importCurrentPath,
          all: options.all,
          paths: options.paths || [],
          scope: options.scope,
          worldId: options.worldId,
          folderId: normalizeFolderId(options.folderId) ?? undefined,
        });
        this.importJobStatus = resp.data as AudioImportJobStatus;
        return this.importJobStatus;
      } catch (err: any) {
        this.importError = err?.response?.data?.message || err?.message || '导入失败';
        return null;
      } finally {
        this.importJobLoading = false;
      }
    },

    async pollImportJobStatus(jobId?: string) {
      const targetJobId = (jobId || this.importJobStatus?.jobId || '').trim();
      if (!targetJobId) {
        return null;
      }
      try {
        const resp = await api.get(`/api/v1/audio/assets/import/jobs/${targetJobId}`);
        const status = resp.data as AudioImportJobStatus;
        this.importJobStatus = status;
        if (status.status === 'done' || status.status === 'failed') {
          this.stopImportJobPolling();
          if (status.status === 'done') {
            const refreshResults = await Promise.allSettled([
              this.fetchAssets({ pagination: { page: 1 } }),
              this.fetchTrackSelectableAssets(),
              this.fetchImportBrowser(this.importCurrentPath),
            ]);
            refreshResults.forEach((result, index) => {
              if (result.status === 'rejected') {
                console.warn(`audio import refresh ${index} failed`, result.reason);
              }
            });
          }
        }
        return status;
      } catch (err: any) {
        this.importError = err?.response?.data?.message || err?.message || '读取导入任务失败';
        this.stopImportJobPolling();
        return null;
      }
    },

    startImportJobPolling(jobId?: string) {
      const targetJobId = (jobId || this.importJobStatus?.jobId || '').trim();
      if (!targetJobId) {
        return;
      }
      this.stopImportJobPolling();
      void this.pollImportJobStatus(targetJobId);
      if (typeof window === 'undefined') {
        return;
      }
      importJobPollingTimer = window.setInterval(() => {
        void this.pollImportJobStatus(targetJobId);
      }, 2000);
    },

    stopImportJobPolling() {
      if (importJobPollingTimer !== null) {
        clearInterval(importJobPollingTimer);
        importJobPollingTimer = null;
      }
    },

    async previewImport() {
      return this.fetchImportBrowser('');
    },

    async importFromDir(options: {
      directory?: string;
      all: boolean;
      paths?: string[];
      scope?: AudioAssetScope;
      worldId?: string;
      folderId?: string | null;
    }) {
      return this.startImportJob(options);
    },

    async refreshTranscodeTasks() {
      const tasks = this.uploadTasks.filter((task) => task.status === 'transcoding' && task.assetId);
      if (!tasks.length) {
        stopTranscodeWatcher();
        return;
      }
      const results = await Promise.allSettled(tasks.map((task) => this.fetchSingleAsset(task.assetId!)));
      results.forEach((result, index) => {
        if (result.status !== 'fulfilled') return;
        const asset = result.value;
        const task = tasks[index];
        if (asset.transcodeStatus === 'ready') {
          task.status = 'success';
          task.progress = 100;
        } else if (asset.transcodeStatus === 'failed') {
          task.status = 'error';
          task.error = '转码失败';
        }
      });
    },

    removeUploadTask(taskId: string) {
      this.uploadTasks = this.uploadTasks.filter((task) => task.id !== taskId);
    },

    clearCompletedUploadTasks() {
      this.uploadTasks = this.uploadTasks.filter((task) => task.status !== 'success' && task.status !== 'error');
    },

    clearAllUploadTasks() {
      this.uploadTasks = [];
      stopTranscodeWatcher();
    },

    retryFailedUploadTask(taskId: string, file: File, options?: { scope?: AudioAssetScope; worldId?: string }) {
      const task = this.uploadTasks.find((t) => t.id === taskId);
      if (!task || task.status !== 'error') return;
      task.retryCount = 0;
      task.progress = 0;
      task.error = undefined;
      this.uploadSingleFile(file, task, options);
    },

    setNetworkMode(mode: AudioStudioState['networkMode']) {
      this.networkMode = mode;
    },

    setError(message: string | null) {
      this.error = message;
    },

    async setTrackPlaylistFolder(type: AudioTrackType, folderId: string | null) {
      const track = this.tracks[type];
      if (!track) return;
      const normalizedFolderId = normalizeFolderId(folderId);
      track.playlistFolderId = normalizedFolderId;
      track.playlistAssets = [];
      track.playlistAssetIds = [];
      track.playlistIndex = 0;
      track.howl?.loop(shouldLoopTrack(track));
      if (!normalizedFolderId) {
        if (!this.trackSelectableAssets.length) {
          await this.fetchTrackSelectableAssets();
        }
        if (this.canManage) {
          this.queuePlaybackSync();
        }
        return;
      }
      try {
        const items = await this.fetchAllAssetsByFolder(normalizedFolderId, 200);
        if (this.tracks[type] !== track || track.playlistFolderId !== normalizedFolderId) {
          return;
        }
        track.playlistAssets = items;
        track.playlistAssetIds = items.map((a) => a.id);
        track.howl?.loop(shouldLoopTrack(track));
        const currentIndex = track.assetId ? items.findIndex((item) => item.id === track.assetId) : -1;
        track.playlistIndex = currentIndex >= 0 ? currentIndex : 0;
        if (items.length && currentIndex < 0) {
          await this.assignAssetToTrack(type, items[0]);
        }
      } catch (err) {
        console.warn('fetch folder assets for playlist failed', err);
      }
      if (this.canManage) {
        this.queuePlaybackSync();
      }
    },

    setTrackPlaylistMode(type: AudioTrackType, mode: PlaylistMode | null) {
      const track = this.tracks[type];
      if (!track) return;
      track.playlistMode = mode;
      track.howl?.loop(shouldLoopTrack(track));
      if (this.canManage) {
        this.queuePlaybackSync();
      }
    },

    async playNextInPlaylist(type: AudioTrackType) {
      await this.advancePlaylist(type, 1);
    },

    async playPrevInPlaylist(type: AudioTrackType) {
      await this.advancePlaylist(type, -1);
    },

    async advancePlaylist(type: AudioTrackType, direction: 1 | -1, options?: TrackMutationOptions) {
      const track = this.tracks[type];
      if (!track || !track.playlistAssetIds?.length) return;
      if (!options?.force && !this.canManage) return;
      const autoPlay = options?.autoPlay ?? isTrackPlaybackActive(track);
      const mode = track.playlistMode;
      if (mode === 'single') {
        track.pendingSeek = 0;
        if (track.howl?.state() === 'loaded') track.howl.seek(0);
        if (autoPlay) this.startTrackPlayback(track);
        if (this.canManage) {
          if (options?.autoAdvance) {
            track.endSyncPending = true;
            this.syncNaturalEnds();
          } else {
            this.queuePlaybackSync();
          }
        }
        return;
      }
      const count = track.playlistAssetIds.length;
      track.playlistIndex = mode === 'shuffle'
        ? Math.floor(Math.random() * count)
        : (track.playlistIndex + direction + count) % count;
      const assetId = track.playlistAssetIds[track.playlistIndex];
      if (!assetId) return;
      // 在第一次 await 前占用新请求；素材查询和签名 URL 都服从同一代次。
      const loading = this.loadTrackAsset(type, assetId, { force: true, autoPlay: autoPlay && !track.muted, initialSeek: 0, autoAdvance: !!options?.autoAdvance });
      const requestId = track.loadRequestId;
      await loading;
      if (this.canManage && this.tracks[type] === track && track.assetId === assetId && track.loadRequestId === requestId) {
        if (options?.autoAdvance || options?.force) {
          track.endSyncPending = true;
          this.syncNaturalEnds();
        } else {
          this.queuePlaybackSync();
        }
      }
    },

    getPlaylistModeLabel(mode: PlaylistMode | null): string {
      switch (mode) {
        case 'single':
          return '单曲循环';
        case 'sequential':
          return '顺序播放';
        case 'shuffle':
          return '随机播放';
        default:
          return '无';
      }
    },
  },
});
