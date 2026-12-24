<script setup lang="ts">
import { useSpeechStore } from '@/features/tts/store'
import { computed, onBeforeUnmount, onMounted, reactive, ref, toRaw, watch } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { NLayout, NLayoutContent, NLayoutHeader, NLayoutSider, NDrawer, NDrawerContent, useMessage } from 'naive-ui';
import { useWindowSize } from '@vueuse/core';
import { debounce } from 'lodash-es';
import ChatActionRibbon from '@/views/chat/components/ChatActionRibbon.vue';
import WorldPresentationHost from '@/features/presentation/WorldPresentationHost.vue';
import GlassBackgroundPanel from '@/views/chat/components/GlassBackgroundPanel.vue';
import { scenePanelOpen, sceneChannels, temporarilyHidden } from '@/features/scene-overlay/foreground';
import { hiddenParticles, invalidateParticles } from '@/features/scene-overlay/particles';
import { hiddenTextEffects, receiveTextPlaybacks, setPaneTextEffects } from '@/features/text-effect/text-effect-layer';
import { createTextImageResolver } from '@/features/text-effect/text-effect-media';
import { TEXT_EFFECT_COMMAND, TEXT_EFFECT_PLAYBACKS, TEXT_EFFECT_RESULT, textEffectControl, type TextEffectControl } from '@/features/text-effect/text-effect-control';
import SplitHeader from '@/views/split/components/SplitHeader.vue';
import SplitChannelSidebar, { type PaneId, type SplitChannelNode } from '@/views/split/components/SplitChannelSidebar.vue';
import { replaceChannelTitle } from '@/stores/utils';
import { useChatStore } from '@/stores/chat';
import { useAudioStudioStore } from '@/stores/audioStudio';
import { characterApiUnsupportedText } from '@/stores/characterCard';
import {
  clearWorldGlassExternalContext,
  foregroundWorld,
  invalidateWorldGlass,
  setWorldGlassExternalContext,
} from '@/composables/useWorldGlassBackground';
import {
  isSplitPaneFilterRestored,
  type SplitSessionPaneSnapshot,
  type SplitSessionSnapshot,
  isSplitPaneLocationRestored,
  readSplitSessionSnapshot,
  writeSplitSessionSnapshot,
} from '@/utils/splitSessionStorage';

type ConnectState = 'connecting' | 'connected' | 'disconnected' | 'reconnecting';
type PaneMode = 'chat' | 'web';
type PresenceData = {
  lastPing: number;
  latencyMs: number;
  isFocused: boolean;
};
type PresenceMember = {
  id: string;
  nick?: string;
  name?: string;
  avatar?: string;
  identity?: {
    displayName?: string;
    color?: string;
  };
};

type FilterState = {
  icFilter: 'all' | 'ic' | 'ooc';
  showArchived: boolean;
  roleIds: string[];
  whisperOnly: boolean;
  fromTime: number | null;
  toTime: number | null;
};

type RoleOption = { id: string; label?: string; name?: string };

type EmbedStateMessage = {
  type: 'sealchat.embed.state' | 'sealchat.embed.ready';
  paneId: PaneId;
  worldId?: string;
  worldName?: string;
  worldOptions?: Array<{ value: string; label: string }>;
  channelId?: string;
  channelName?: string;
  channelPermType?: string;
  connectState?: ConnectState;
  onlineMembersCount?: number;
  members?: PresenceMember[];
  presenceMap?: Record<string, PresenceData>;
  currentChannelUnread?: number;
  audioStudioDrawerVisible?: boolean;
  filterState?: FilterState;
  identityId?: string;
  identityVariantId?: string;
  roleOptions?: RoleOption[];
  canImport?: boolean;
  channelTree?: SplitChannelNode[];
  searchPanelVisible?: boolean;
  stickyNoteVisible?: boolean;
  clueBoxVisible?: boolean;
  clueBoardEnabled?: boolean;
  presentationEnabled?: boolean;
  presentationOpen?: boolean;
  battleSummaryEnabled?: boolean;
  characterCardVisible?: boolean;
  characterCardEnabled?: boolean;
  characterCardReason?: string;
  iFormButtonActive?: boolean;
  iFormHasAttention?: boolean;
};

type EmbedFocusMessage = {
  type: 'sealchat.embed.focus';
  paneId: PaneId;
};

type EmbedToggleSidebarMessage = {
  type: 'sealchat.embed.requestToggleSidebar';
  paneId: PaneId;
};

type EmbedRestoreSessionMessage = {
  type: 'sealchat.embed.restoreSession';
  paneId: PaneId;
  snapshot: SplitSessionPaneSnapshot;
};

type EmbedRefreshPresenceMessage = {
  type: 'sealchat.embed.refreshPresence';
  paneId: PaneId;
  silent?: boolean;
};

type EmbedWorldGlassInvalidatedMessage = {
  foreground?: boolean;
  type: 'sealchat.embed.worldGlassInvalidated' | 'sealchat.embed.particlesInvalidated';
  worldId: string;
  revision: number;
};

type EmbedMessage =
  | EmbedStateMessage
  | EmbedFocusMessage
  | EmbedToggleSidebarMessage
  | EmbedRestoreSessionMessage
  | EmbedRefreshPresenceMessage
  | EmbedWorldGlassInvalidatedMessage;

interface PaneState {
  id: PaneId;
  iframeKey: number;
  src: string;
  ready: boolean;
  mode: PaneMode;
  webUrl: string;
  worldId: string;
  worldName: string;
  worldOptions: Array<{ value: string; label: string }>;
  channelId: string;
  channelName: string;
  channelPermType: string;
  connectState: ConnectState;
  onlineMembersCount: number;
  members: PresenceMember[];
  presenceMap: Record<string, PresenceData>;
  currentChannelUnread: number;
  audioStudioDrawerVisible: boolean;
  filterState: FilterState;
  identityId: string;
  identityVariantId: string;
  roleOptions: RoleOption[];
  canImport: boolean;
  channelTree: SplitChannelNode[];
  searchPanelVisible: boolean;
  stickyNoteVisible: boolean;
  clueBoxVisible: boolean;
  clueBoardEnabled: boolean;
  presentationEnabled?: boolean;
  presentationOpen?: boolean;
  battleSummaryEnabled: boolean;
  characterCardVisible: boolean;
  characterCardEnabled: boolean;
  characterCardReason: string;
  embedPanelActive: boolean;
  embedPanelHasAttention: boolean;
  notifyOwner: boolean;
}

type OperationTarget = 'follow' | PaneId;

const router = useRouter();
const route = useRoute();
const audioStudio = useAudioStudioStore();
// 分屏壳页面自身不需要 WS：关闭主实例连接，避免占用连接数导致 iframe embed 连接失败
useChatStore().disconnect('split-shell');
// 进入分屏时，主 SPA 壳层不应继续持有本地音频播放，否则会与 iframe owner 形成双播。
audioStudio.setPlaybackAuthority(false);
const message = useMessage();
const { width } = useWindowSize();

const isMobileViewport = computed(() => width.value < 700);

const activePaneId = ref<PaneId>('A');
const operationTarget = ref<OperationTarget>('follow');
const audioPlaybackTarget = ref<OperationTarget>('A');
const lockSameWorld = ref(false);
const notifyOwnerPaneId = ref<PaneId | null>(null);
const webTargetPaneId = ref<PaneId>('A');

const actionRibbonVisible = ref(false);
const glassBackgroundPanelVisible = ref(false);

const drawerVisible = ref(false);
const sidebarCollapsed = ref(false);
const computedCollapsed = computed(() => isMobileViewport.value || sidebarCollapsed.value);
const defaultFilterState: FilterState = {
  icFilter: 'all',
  showArchived: false,
  roleIds: [],
  whisperOnly: false,
  fromTime: null,
  toTime: null,
};
const normalizeFilterState = (filters: FilterState): FilterState => {
  const rawRoleIds = Array.isArray(filters.roleIds) ? toRaw(filters.roleIds) : [];
  const roleIds = Array.isArray(rawRoleIds) ? rawRoleIds.map((id) => String(id ?? '')).filter(Boolean) : [];
  const icFilter = ['all', 'ic', 'ooc'].includes(filters.icFilter) ? filters.icFilter : 'all';
  return {
    icFilter,
    showArchived: !!filters.showArchived,
    roleIds,
    whisperOnly: !!filters.whisperOnly,
    fromTime: typeof filters.fromTime === 'number' && Number.isFinite(filters.fromTime) ? filters.fromTime : null,
    toTime: typeof filters.toTime === 'number' && Number.isFinite(filters.toTime) ? filters.toTime : null,
  };
};
const storagePrefix = 'sealchat.split.pane';
const paneStorageKey = (paneId: PaneId, key: 'mode' | 'url' | 'stickyNoteVisible' | 'clueBoxVisible' | 'characterCardVisible') => `${storagePrefix}.${paneId}.${key}`;
const resolveScopeWorldIdFromRoute = () => {
  const scopeWorldId = typeof route.query.scopeWorldId === 'string' ? route.query.scopeWorldId.trim() : '';
  if (scopeWorldId) return scopeWorldId;
  return typeof route.query.worldId === 'string' ? route.query.worldId.trim() : '';
};
const isIcOocPresetScopeWorldId = (scopeWorldId: string) => scopeWorldId.includes('::preset:ic-ooc');
const normalizeUrl = (value: string) => value.trim();
const isHttpUrl = (value: string) => {
  try {
    const url = new URL(value);
    return url.protocol === 'http:' || url.protocol === 'https:';
  } catch {
    return false;
  }
};
const getWebHost = (value: string) => {
  if (!isHttpUrl(value)) return '';
  try {
    return new URL(value).host;
  } catch {
    return '';
  }
};
const loadPaneStorage = (pane: PaneState) => {
  if (typeof window === 'undefined') return;
  const mode = window.localStorage.getItem(paneStorageKey(pane.id, 'mode'));
  if (mode === 'chat' || mode === 'web') {
    pane.mode = mode;
  }
  const url = window.localStorage.getItem(paneStorageKey(pane.id, 'url'));
  if (typeof url === 'string') {
    pane.webUrl = url;
  }
  const stickyVisible = window.localStorage.getItem(paneStorageKey(pane.id, 'stickyNoteVisible'));
  if (stickyVisible === 'true' || stickyVisible === 'false') {
    pane.stickyNoteVisible = stickyVisible === 'true';
  }
  const clueBoxVisible = window.localStorage.getItem(paneStorageKey(pane.id, 'clueBoxVisible'));
  if (clueBoxVisible !== null) pane.clueBoxVisible = clueBoxVisible === 'true';
  const cardVisible = window.localStorage.getItem(paneStorageKey(pane.id, 'characterCardVisible'));
  if (cardVisible === 'true' || cardVisible === 'false') {
    pane.characterCardVisible = cardVisible === 'true';
  }
};
const persistPaneStorage = (pane: PaneState) => {
  if (typeof window === 'undefined') return;
  window.localStorage.setItem(paneStorageKey(pane.id, 'mode'), pane.mode);
  window.localStorage.setItem(paneStorageKey(pane.id, 'url'), pane.webUrl);
  window.localStorage.setItem(paneStorageKey(pane.id, 'stickyNoteVisible'), String(!!pane.stickyNoteVisible));
  window.localStorage.setItem(paneStorageKey(pane.id, 'clueBoxVisible'), String(!!pane.clueBoxVisible));
  window.localStorage.setItem(paneStorageKey(pane.id, 'characterCardVisible'), String(!!pane.characterCardVisible));
};
const splitScopeWorldId = ref(resolveScopeWorldIdFromRoute());
const restoringSession = ref(false);
const restorePendingByPane = reactive<Record<PaneId, boolean>>({ A: false, B: false });
const restoreFilterSentByPane = reactive<Record<PaneId, boolean>>({ A: false, B: false });
let initialSessionSnapshot: SplitSessionSnapshot | null = null;

const splitContainerRef = ref<HTMLElement | null>(null);
const splitRatio = ref(0.5);
const splitDragging = ref(false);

const paneA = reactive<PaneState>({
  id: 'A',
  iframeKey: 0,
  src: '',
  ready: false,
  mode: 'chat',
  webUrl: '',
  worldId: typeof route.query.worldId === 'string' ? route.query.worldId : '',
  worldName: '',
  worldOptions: [],
  channelId: typeof route.query.a === 'string' ? route.query.a : '',
  channelName: '',
  channelPermType: '',
  connectState: 'connecting',
  onlineMembersCount: 0,
  members: [],
  presenceMap: {},
  currentChannelUnread: 0,
  audioStudioDrawerVisible: false,
  filterState: { ...defaultFilterState },
  identityId: '',
  identityVariantId: '',
  roleOptions: [],
  canImport: false,
  channelTree: [],
  searchPanelVisible: false,
  stickyNoteVisible: false,
  clueBoxVisible: false,
  clueBoardEnabled: false,
  battleSummaryEnabled: false,
  characterCardVisible: false,
  characterCardEnabled: false,
  characterCardReason: characterApiUnsupportedText,
  embedPanelActive: false,
  embedPanelHasAttention: false,
  notifyOwner: false,
});

const paneB = reactive<PaneState>({
  id: 'B',
  iframeKey: 0,
  src: '',
  ready: false,
  mode: 'chat',
  webUrl: '',
  worldId: typeof route.query.worldId === 'string' ? route.query.worldId : '',
  worldName: '',
  worldOptions: [],
  channelId: typeof route.query.b === 'string' ? route.query.b : '',
  channelName: '',
  channelPermType: '',
  connectState: 'connecting',
  onlineMembersCount: 0,
  members: [],
  presenceMap: {},
  currentChannelUnread: 0,
  audioStudioDrawerVisible: false,
  filterState: { ...defaultFilterState },
  identityId: '',
  identityVariantId: '',
  roleOptions: [],
  canImport: false,
  channelTree: [],
  searchPanelVisible: false,
  stickyNoteVisible: false,
  clueBoxVisible: false,
  clueBoardEnabled: false,
  battleSummaryEnabled: false,
  characterCardVisible: false,
  characterCardEnabled: false,
  characterCardReason: characterApiUnsupportedText,
  embedPanelActive: false,
  embedPanelHasAttention: false,
  notifyOwner: false,
});

const panes = computed(() => [paneA, paneB]);
const getPaneById = (paneId: PaneId) => (paneId === 'A' ? paneA : paneB);
const activePane = computed(() => (activePaneId.value === 'A' ? paneA : paneB));
const inactivePane = computed(() => (activePaneId.value === 'A' ? paneB : paneA));
const sharedHost = ref<InstanceType<typeof WorldPresentationHost>>();
const sharedPane = computed(() => {
  if (!paneA.worldId || !panes.value.every(p => p.mode === 'chat' && p.channelId && p.worldId === paneA.worldId)) return;
  return paneA;
});
const framePresentation = computed(() => ({
  'data-presentation-world': sharedPane.value?.worldId || '',
  'data-presentation-effects': JSON.stringify(sharedHost.value?.worldEffects ?? []),
  'data-hide-particles': hiddenParticles.value ? '' : undefined,
  'data-hide-foreground': temporarilyHidden.value ? '' : undefined,
  'data-hide-text': hiddenTextEffects.value ? '' : undefined,
}));
const notifyLayout = () => window.dispatchEvent(new Event('presentation-frames'));
const glassContextPane = computed<PaneState | null>(() => {
  if (activePane.value.mode === 'chat') {
    return activePane.value;
  }
  if (inactivePane.value.mode === 'chat') {
    return inactivePane.value;
  }
  return null;
});
const glassChannelTree = computed(() => glassContextPane.value?.channelTree || []);
watch(glassChannelTree, tree => { sceneChannels.value = tree; }, { immediate: true });
const effectiveTargetPaneId = computed<PaneId>(() => (operationTarget.value === 'follow' ? activePaneId.value : operationTarget.value));
const operationPane = computed(() => (effectiveTargetPaneId.value === 'A' ? paneA : paneB));
const effectiveAudioPaneId = computed<PaneId>(() => {
  const preferredPaneId = audioPlaybackTarget.value === 'follow' ? activePaneId.value : audioPlaybackTarget.value;
  if (getPaneById(preferredPaneId).mode === 'chat') {
    return preferredPaneId;
  }
  const fallbackPaneId: PaneId = preferredPaneId === 'A' ? 'B' : 'A';
  if (getPaneById(fallbackPaneId).mode === 'chat') {
    return fallbackPaneId;
  }
  return preferredPaneId;
});
const activePaneHasChannel = computed(() => activePane.value.mode === 'chat' && !!activePane.value.channelId);
watch(() => activePane.value.channelId, channelId => { useSpeechStore().scopeChannel = channelId || '' }, { immediate: true });
onBeforeUnmount(() => { useSpeechStore().scopeChannel = '' });

const activeChannelTitle = computed(() => {
  if (activePane.value.mode === 'web') {
    const host = getWebHost(normalizeUrl(activePane.value.webUrl));
    return host ? `网页分屏 · ${host}` : '网页分屏';
  }
  const raw = activePane.value.channelName || '';
  const name = raw.trim();
  return name ? `# ${name}` : '海豹尬聊 SealChat';
});

const activePaneConnectState = computed<ConnectState>(() => (activePane.value.mode === 'chat' ? activePane.value.connectState : 'disconnected'));
const activePaneOnlineMembersCount = computed(() => (activePane.value.mode === 'chat' ? activePane.value.onlineMembersCount : 0));
const activePanePresenceMembers = computed(() => (activePane.value.mode === 'chat' ? activePane.value.members : []));
const activePanePresenceMap = computed(() => (activePane.value.mode === 'chat' ? activePane.value.presenceMap : {}));
const activePaneAudioStudioActive = computed(() => activePane.value.mode === 'chat' && activePane.value.audioStudioDrawerVisible);
const activePaneSearchActive = computed(() => activePane.value.mode === 'chat' && activePane.value.searchPanelVisible);
const activePaneStickyNoteActive = computed(() => activePane.value.mode === 'chat' && activePane.value.stickyNoteVisible);
const activePaneClueBoxActive = computed(() => activePane.value.mode === 'chat' && activePane.value.clueBoxVisible);
const activePaneCharacterCardEnabled = computed(
  () => activePane.value.mode === 'chat' && !!activePane.value.channelId && activePane.value.characterCardEnabled !== false,
);
const activePaneCharacterCardUnavailableReason = computed(() => {
  if (!activePaneHasChannel.value) {
    return '请先选择频道';
  }
  const reason = (activePane.value.characterCardReason || '').trim();
  return reason || characterApiUnsupportedText;
});
const activePaneCharacterCardActive = computed(() => activePaneCharacterCardEnabled.value && activePane.value.characterCardVisible);
const activePaneEmbedPanelActive = computed(() => activePane.value.mode === 'chat' && activePane.value.embedPanelActive);
const activePaneEmbedPanelHasAttention = computed(() => activePane.value.mode === 'chat' && activePane.value.embedPanelHasAttention);

watch(
  () => sharedPane.value?.worldId || '',
  world => setWorldGlassExternalContext(world, ''),
  { immediate: true },
);

watch(
  () => [activePaneId.value, activePane.value.channelName] as const,
  () => {
    replaceChannelTitle(activePane.value.channelName || '');
  },
  { immediate: true },
);


const buildEmbedSrc = (pane: PaneState) => {
  const params = new URLSearchParams();
  params.set('paneId', pane.id);
  if (splitScopeWorldId.value) params.set('scopeWorldId', splitScopeWorldId.value);
  if (pane.worldId) params.set('worldId', pane.worldId);
  if (pane.channelId) params.set('channelId', pane.channelId);
  if (notifyOwnerPaneId.value === pane.id) params.set('notifyOwner', '1');
  params.set('audioOwner', effectiveAudioPaneId.value === pane.id ? '1' : '0');
  // 不能直接用 import.meta.env.BASE_URL（vite base='./' 时会变成 ./#/embed，导致 iframe 请求落到 /app/ 而非 /app/index.html）
  // 这里用当前页面的 pathname+search，确保与 split 同一份 HTML（支持 /index.html#/split、/subdir/#/split 等部署形态）
  const base = typeof window === 'undefined' ? '/' : `${window.location.pathname}${window.location.search}`;
  const src = `${base}#/embed?${params.toString()}`;
  return src;
};

const buildPaneSrc = (pane: PaneState) => {
  if (pane.mode === 'web') {
    const url = normalizeUrl(pane.webUrl);
    return isHttpUrl(url) ? url : 'about:blank';
  }
  return buildEmbedSrc(pane);
};

const refreshPaneSrc = (pane: PaneState) => {
  pane.ready = pane.mode !== 'chat';
  pane.presentationEnabled = pane.presentationOpen = false;
  pane.src = buildPaneSrc(pane);
  pane.iframeKey += 1;
};

const persistRouteQuery = () => {
  router.replace({
    name: 'split',
    query: {
      scopeWorldId: splitScopeWorldId.value || undefined,
      worldId: activePane.value.worldId || '',
      a: paneA.channelId || '',
      b: paneB.channelId || '',
    },
  });
};

const getPaneIframe = (paneId: PaneId) => document.getElementById(`sc-split-iframe-${paneId}`) as HTMLIFrameElement | null;

const getChatPaneByMessageSource = (source: MessageEventSource | null): PaneState | null => {
  if (!source) return null;
  if (paneA.mode === 'chat' && getPaneIframe('A')?.contentWindow === source) {
    return paneA;
  }
  if (paneB.mode === 'chat' && getPaneIframe('B')?.contentWindow === source) {
    return paneB;
  }
  return null;
};

const postToPane = (paneId: PaneId, payload: any) => {
  const pane = getPaneById(paneId);
  if (pane.mode !== 'chat') return false;
  const iframe = getPaneIframe(paneId);
  const targetWindow = iframe?.contentWindow;
  if (!targetWindow) return false;
  targetWindow.postMessage(payload, window.location.origin);
  return true;
};

// The scene panel lives in this window, but only a pane is connected to its channel.
const textCommands = new Map<string, { paneId: PaneId; finish: (ok: boolean) => void }>();
let textCommandSeq = 0;
const textControl = computed<TextEffectControl | null>(() => {
  const { id, worldId, channelId, worldName, channelName, presentationEnabled } = activePane.value;
  if (activePane.value.mode !== 'chat' || !presentationEnabled || !worldId || !channelId) return null;
  const send = (scope: 'world' | 'channel', effectId: string, revision: string, mode?: 'stop') => new Promise<boolean>(resolve => {
    const requestId = `text-${++textCommandSeq}`;
    const finish = (ok: boolean) => {
      clearTimeout(timer);
      textCommands.delete(requestId);
      resolve(ok);
    };
    const timer = setTimeout(() => finish(false), 15000);
    textCommands.set(requestId, { paneId: id, finish });
    if (!postToPane(id, { type: TEXT_EFFECT_COMMAND, requestId, worldId, channelId, scope, effectId, revision, mode })) finish(false);
  });
  return {
    worldId, channelId, worldName: worldName || worldId, channelName: channelName || channelId,
    play: (scope, effectId, revision) => send(scope, effectId, revision),
    stop: (scope, effectId, revision) => send(scope, effectId, revision, 'stop'),
  };
});
watch(textControl, value => { textEffectControl.value = value; }, { immediate: true });
for (const pane of [paneA, paneB]) {
  watch(() => [pane.iframeKey, pane.mode, pane.worldId, pane.channelId], () => {
    setPaneTextEffects(`pane-${pane.id}`);
    for (const command of textCommands.values()) if (command.paneId === pane.id) command.finish(false);
  });
}
onBeforeUnmount(() => {
  textEffectControl.value = null;
  textCommands.forEach(command => command.finish(false));
  setPaneTextEffects('pane-A');
  setPaneTextEffects('pane-B');
});

const ensureWorldAlignment = async (sourcePaneId: PaneId) => {
  if (restoringSession.value) return;
  if (!lockSameWorld.value) return;
  const source = sourcePaneId === 'A' ? paneA : paneB;
  const target = sourcePaneId === 'A' ? paneB : paneA;
  const worldId = source.worldId;
  if (!worldId || target.worldId === worldId) return;
  postToPane(target.id, { type: 'sealchat.embed.setWorld', paneId: target.id, worldId });
};

const buildPaneSessionSnapshot = (pane: PaneState): SplitSessionPaneSnapshot => ({
  mode: pane.mode,
  worldId: pane.worldId || '',
  channelId: pane.channelId || '',
  webUrl: pane.webUrl || '',
  filterState: normalizeFilterState(pane.filterState),
  identityId: pane.identityId || '',
  identityVariantId: pane.identityVariantId || '',
  searchPanelVisible: !!pane.searchPanelVisible,
  stickyNoteVisible: !!pane.stickyNoteVisible,
  clueBoxVisible: !!pane.clueBoxVisible,
  characterCardVisible: !!pane.characterCardVisible,
  audioStudioDrawerVisible: !!pane.audioStudioDrawerVisible,
  embedPanelActive: !!pane.embedPanelActive,
});

const buildSplitSessionSnapshot = (): SplitSessionSnapshot | null => {
  const scopeWorldId = splitScopeWorldId.value.trim();
  if (!scopeWorldId) return null;
  return {
    version: 1,
    scopeWorldId,
    updatedAt: Date.now(),
    shell: {
      activePaneId: activePaneId.value,
      operationTarget: operationTarget.value,
      audioPlaybackTarget: audioPlaybackTarget.value,
      lockSameWorld: lockSameWorld.value,
      notifyOwnerPaneId: notifyOwnerPaneId.value,
      webTargetPaneId: webTargetPaneId.value,
      sidebarCollapsed: sidebarCollapsed.value,
      splitRatio: splitRatio.value,
      actionRibbonVisible: actionRibbonVisible.value,
    },
    panes: {
      A: buildPaneSessionSnapshot(paneA),
      B: buildPaneSessionSnapshot(paneB),
    },
  };
};

const persistSplitSessionNow = () => {
  if (restoringSession.value) return;
  const snapshot = buildSplitSessionSnapshot();
  if (!snapshot) return;
  writeSplitSessionSnapshot(splitScopeWorldId.value, snapshot);
};

const schedulePersistSplitSession = debounce(() => {
  persistSplitSessionNow();
}, 120);

const finalizeRestoreIfReady = () => {
  if (restorePendingByPane.A || restorePendingByPane.B) return;
  if (!restoringSession.value) return;
  restoringSession.value = false;
  schedulePersistSplitSession.cancel();
  persistSplitSessionNow();
};

const applyPaneSnapshotToState = (pane: PaneState, snapshot: SplitSessionPaneSnapshot) => {
  pane.mode = snapshot.mode;
  pane.worldId = snapshot.worldId;
  pane.channelId = snapshot.channelId;
  pane.webUrl = snapshot.webUrl;
  pane.filterState = normalizeFilterState(snapshot.filterState);
  pane.identityId = snapshot.identityId || '';
  pane.identityVariantId = snapshot.identityVariantId || '';
  pane.searchPanelVisible = !!snapshot.searchPanelVisible;
  pane.stickyNoteVisible = !!snapshot.stickyNoteVisible;
  pane.clueBoxVisible = !!snapshot.clueBoxVisible;
  pane.characterCardVisible = !!snapshot.characterCardVisible;
  pane.audioStudioDrawerVisible = !!snapshot.audioStudioDrawerVisible;
  pane.embedPanelActive = !!snapshot.embedPanelActive;
};

const restorePaneRuntimeState = (pane: PaneState, snapshot: SplitSessionPaneSnapshot) => {
  if (pane.mode !== 'chat') {
    restorePendingByPane[pane.id] = false;
    finalizeRestoreIfReady();
    return;
  }
  restoreFilterSentByPane[pane.id] = true;
  postToPane(pane.id, {
    type: 'sealchat.embed.restoreSession',
    paneId: pane.id,
    snapshot: {
      ...snapshot,
      filterState: normalizeFilterState(snapshot.filterState),
    },
  });
};

const handleEmbedMessage = (event: MessageEvent) => {
  if (event.origin !== window.location.origin) return;
  const data = event.data as EmbedMessage | undefined;
  if (!data || typeof data !== 'object') return;
  const type = (data as any).type;
  if (typeof type !== 'string') return;
  if (type === 'sealchat.embed.presentationPlayback' || type === 'sealchat.embed.presentationReload') {
    const pane = getChatPaneByMessageSource(event.source)
    const msg = event.data
    if (!pane || !sharedPane.value || pane.worldId !== sharedPane.value.worldId ||
        pane.channelId !== msg.channelId || pane.worldId !== msg.worldId) return
    if (type === 'sealchat.embed.presentationReload') sharedHost.value?.refreshScene()
    else if (msg.payload?.scope === 'world' && msg.payload.worldId === pane.worldId &&
        typeof msg.payload.executionId === 'string' && typeof msg.payload.kind === 'string') {
      void sharedHost.value?.onPlayback({ worldPresentationPlayback: msg.payload })
    }
    return
  }

  if (type === TEXT_EFFECT_PLAYBACKS) {
    const pane = getChatPaneByMessageSource(event.source);
    const frame = pane && getPaneIframe(pane.id);
    const { worldId, channelId, playbacks } = event.data;
    if (!pane || !frame || pane.worldId !== worldId || pane.channelId !== channelId || !Array.isArray(playbacks)) return;
    setPaneTextEffects(`pane-${pane.id}`, {
      scope: 'channel', worldId, frame, playbacks: receiveTextPlaybacks(playbacks), resolveImage: createTextImageResolver(worldId),
    });
    return;
  }
  if (type === TEXT_EFFECT_RESULT) {
    const command = textCommands.get(event.data.requestId);
    if (command && command.paneId === getChatPaneByMessageSource(event.source)?.id) command.finish(event.data.ok === true);
    return;
  }

  if (type === 'sealchat.embed.worldGlassInvalidated' || type === 'sealchat.embed.particlesInvalidated') {
    const sourcePane = getChatPaneByMessageSource(event.source);
    if (!sourcePane) return;
    const msg = data as EmbedWorldGlassInvalidatedMessage;
    if (
      typeof msg.worldId === 'string'
      && msg.worldId.trim()
      && typeof msg.revision === 'number'
      && Number.isFinite(msg.revision)
    ) {
      const invalidate = type === 'sealchat.embed.particlesInvalidated' ? invalidateParticles :
        msg.foreground === true ? foregroundWorld.invalidateWorldGlass : invalidateWorldGlass;
      invalidate(msg.worldId.trim(), msg.revision);
    }
    return;
  }

  if (type === 'sealchat.embed.focus') {
    const paneId = (data as EmbedFocusMessage).paneId;
    if (paneId === 'A' || paneId === 'B') {
      activePaneId.value = paneId;
    }
    return;
  }

  if (type === 'sealchat.embed.requestToggleSidebar') {
    if (isMobileViewport.value) {
      drawerVisible.value = !drawerVisible.value;
    } else {
      sidebarCollapsed.value = !sidebarCollapsed.value;
    }
    return;
  }

  if (type === 'sealchat.embed.state' || type === 'sealchat.embed.ready') {
    const msg = data as EmbedStateMessage;
    const target = msg.paneId === 'A' ? paneA : msg.paneId === 'B' ? paneB : null;
    if (!target || getChatPaneByMessageSource(event.source) !== target) return;
    if (target.mode !== 'chat') return;
    const isReadyMessage = type === 'sealchat.embed.ready';
    target.ready = true;
    if (typeof msg.worldId === 'string') target.worldId = msg.worldId;
    if (typeof msg.worldName === 'string') target.worldName = msg.worldName;
    if (Array.isArray(msg.worldOptions)) target.worldOptions = msg.worldOptions;
    if (typeof msg.channelId === 'string') target.channelId = msg.channelId;
    if (typeof msg.channelName === 'string') target.channelName = msg.channelName;
    if (typeof msg.channelPermType === 'string') target.channelPermType = msg.channelPermType;
    if (typeof msg.connectState === 'string') {
      if (msg.connectState === 'connected' && (target.connectState === 'reconnecting' || target.connectState === 'disconnected')
        && glassContextPane.value?.id === target.id) void foregroundWorld.loadWorldGlassEffective();
      target.connectState = msg.connectState;
    }
    if (typeof msg.onlineMembersCount === 'number') target.onlineMembersCount = msg.onlineMembersCount;
    if (Array.isArray(msg.members)) target.members = msg.members;
    if (msg.presenceMap && typeof msg.presenceMap === 'object') target.presenceMap = msg.presenceMap;
    if (typeof msg.currentChannelUnread === 'number') target.currentChannelUnread = msg.currentChannelUnread;
    if (typeof msg.audioStudioDrawerVisible === 'boolean') target.audioStudioDrawerVisible = msg.audioStudioDrawerVisible;
    if (msg.filterState) target.filterState = normalizeFilterState(msg.filterState);
    if (typeof msg.identityId === 'string') target.identityId = msg.identityId;
    if (typeof msg.identityVariantId === 'string') target.identityVariantId = msg.identityVariantId;
    if (Array.isArray(msg.roleOptions)) target.roleOptions = msg.roleOptions;
    if (typeof msg.canImport === 'boolean') target.canImport = msg.canImport;
    if (Array.isArray(msg.channelTree)) target.channelTree = msg.channelTree;
    if (typeof msg.searchPanelVisible === 'boolean') target.searchPanelVisible = msg.searchPanelVisible;
    if (!isReadyMessage) {
      if (typeof msg.stickyNoteVisible === 'boolean') target.stickyNoteVisible = msg.stickyNoteVisible;
      if (typeof msg.clueBoxVisible === 'boolean') target.clueBoxVisible = msg.clueBoxVisible;
      if (typeof msg.characterCardVisible === 'boolean') target.characterCardVisible = msg.characterCardVisible;
    }
    if (typeof msg.characterCardEnabled === 'boolean') target.characterCardEnabled = msg.characterCardEnabled;
    if (typeof msg.clueBoardEnabled === 'boolean') target.clueBoardEnabled = msg.clueBoardEnabled;
    target.presentationEnabled = msg.presentationEnabled === true;
    target.presentationOpen = msg.presentationOpen === true;
    if (typeof msg.battleSummaryEnabled === 'boolean') target.battleSummaryEnabled = msg.battleSummaryEnabled;
    if (typeof msg.characterCardReason === 'string') target.characterCardReason = msg.characterCardReason;
    if (!target.characterCardEnabled) {
      target.characterCardVisible = false;
    }
    if (typeof msg.iFormButtonActive === 'boolean') target.embedPanelActive = msg.iFormButtonActive;
    if (typeof msg.iFormHasAttention === 'boolean') target.embedPanelHasAttention = msg.iFormHasAttention;

    if (initialSessionSnapshot && restorePendingByPane[target.id] && !restoreFilterSentByPane[target.id]) {
      restorePaneRuntimeState(target, initialSessionSnapshot.panes[target.id]);
    }

    persistPaneStorage(target);
    persistRouteQuery();
    ensureWorldAlignment(target.id);
    if (isReadyMessage) {
      syncPanePanelVisibility(target);
    } else if (initialSessionSnapshot && restorePendingByPane[target.id]) {
      const expectedSnapshot = initialSessionSnapshot.panes[target.id];
      const locationOk = isSplitPaneLocationRestored(expectedSnapshot, {
        mode: target.mode,
        worldId: target.worldId,
        channelId: target.channelId,
      });
      const filterOk = isSplitPaneFilterRestored(expectedSnapshot, {
        mode: target.mode,
        worldId: target.worldId,
        channelId: target.channelId,
        filterState: target.filterState,
      });
      if (locationOk && filterOk) {
        restorePendingByPane[target.id] = false;
        restoreFilterSentByPane[target.id] = false;
        finalizeRestoreIfReady();
      }
    }
    schedulePersistSplitSession();
  }
};

const initialize = () => {
  splitScopeWorldId.value = resolveScopeWorldIdFromRoute();
  if (route.query.quick === 'channel-pair') {
    const worldId = typeof route.query.worldId === 'string' ? route.query.worldId.trim() : '';
    const channelA = typeof route.query.a === 'string' ? route.query.a.trim() : '';
    const channelB = typeof route.query.b === 'string' ? route.query.b.trim() : '';
    const existingSnapshot = readSplitSessionSnapshot(splitScopeWorldId.value);
    if (existingSnapshot) {
      activePaneId.value = existingSnapshot.shell.activePaneId;
      operationTarget.value = existingSnapshot.shell.operationTarget;
      audioPlaybackTarget.value = existingSnapshot.shell.audioPlaybackTarget;
      lockSameWorld.value = existingSnapshot.shell.lockSameWorld;
      notifyOwnerPaneId.value = existingSnapshot.shell.notifyOwnerPaneId;
      webTargetPaneId.value = existingSnapshot.shell.webTargetPaneId;
      sidebarCollapsed.value = existingSnapshot.shell.sidebarCollapsed;
      splitRatio.value = existingSnapshot.shell.splitRatio;
      actionRibbonVisible.value = existingSnapshot.shell.actionRibbonVisible;
    }
    paneA.mode = 'chat';
    paneB.mode = 'chat';
    paneA.worldId = worldId;
    paneB.worldId = worldId;
    paneA.channelId = channelA;
    paneB.channelId = channelB;
    paneA.webUrl = '';
    paneB.webUrl = '';
    initialSessionSnapshot = null;
    restoringSession.value = false;
    restorePendingByPane.A = false;
    restorePendingByPane.B = false;
    restoreFilterSentByPane.A = false;
    restoreFilterSentByPane.B = false;
    refreshPaneSrc(paneA);
    refreshPaneSrc(paneB);
    persistRouteQuery();
    finalizeRestoreIfReady();
    return;
  }
  initialSessionSnapshot = readSplitSessionSnapshot(splitScopeWorldId.value);
  if (initialSessionSnapshot) {
    restoringSession.value = true;
    activePaneId.value = initialSessionSnapshot.shell.activePaneId;
    operationTarget.value = initialSessionSnapshot.shell.operationTarget;
    audioPlaybackTarget.value = initialSessionSnapshot.shell.audioPlaybackTarget;
    lockSameWorld.value = initialSessionSnapshot.shell.lockSameWorld;
    notifyOwnerPaneId.value = initialSessionSnapshot.shell.notifyOwnerPaneId;
    webTargetPaneId.value = initialSessionSnapshot.shell.webTargetPaneId;
    sidebarCollapsed.value = initialSessionSnapshot.shell.sidebarCollapsed;
    splitRatio.value = initialSessionSnapshot.shell.splitRatio;
    actionRibbonVisible.value = initialSessionSnapshot.shell.actionRibbonVisible;
    applyPaneSnapshotToState(paneA, initialSessionSnapshot.panes.A);
    applyPaneSnapshotToState(paneB, initialSessionSnapshot.panes.B);
    restorePendingByPane.A = paneA.mode === 'chat';
    restorePendingByPane.B = paneB.mode === 'chat';
    restoreFilterSentByPane.A = false;
    restoreFilterSentByPane.B = false;
  } else {
    loadPaneStorage(paneA);
    loadPaneStorage(paneB);
    restorePendingByPane.A = false;
    restorePendingByPane.B = false;
    restoreFilterSentByPane.A = false;
    restoreFilterSentByPane.B = false;
  }
  refreshPaneSrc(paneA);
  refreshPaneSrc(paneB);
  persistRouteQuery();
  finalizeRestoreIfReady();
};

const syncPanePanelVisibility = (pane: PaneState) => {
  if (pane.mode !== 'chat') return;
  postToPane(pane.id, {
    type: 'sealchat.embed.setStickyNoteVisible',
    paneId: pane.id,
    visible: !!pane.stickyNoteVisible,
  });
  postToPane(pane.id, {
    type: 'sealchat.embed.setClueBoxVisible',
    paneId: pane.id,
    visible: !!pane.clueBoxVisible,
  });
  if (pane.characterCardVisible && pane.characterCardEnabled) {
    postToPane(pane.id, {
      type: 'sealchat.embed.setCharacterCardVisible',
      paneId: pane.id,
      visible: true,
    });
  }
};

const setPaneMode = (paneId: PaneId, mode: PaneMode) => {
  const pane = getPaneById(paneId);
  if (pane.mode === mode) return;
  pane.mode = mode;
  if (initialSessionSnapshot) {
    restorePendingByPane[paneId] = mode === 'chat';
    if (mode !== 'chat') {
      finalizeRestoreIfReady();
    }
  }
  persistPaneStorage(pane);
  refreshPaneSrc(pane);
  schedulePersistSplitSession();
};

const setPaneWebUrl = (paneId: PaneId, url: string) => {
  const pane = getPaneById(paneId);
  const normalized = normalizeUrl(url);
  if (pane.webUrl === normalized) return;
  pane.webUrl = normalized;
  persistPaneStorage(pane);
  if (pane.mode === 'web') {
    refreshPaneSrc(pane);
  }
  schedulePersistSplitSession();
};

const isPaneWebUrlInvalid = (pane: PaneState) => pane.mode === 'web' && !isHttpUrl(normalizeUrl(pane.webUrl));
const canOperateChatPane = (paneId: PaneId) => getPaneById(paneId).mode === 'chat';

const setActivePane = (paneId: PaneId) => {
  activePaneId.value = paneId;
};

const setWorldForTargetPane = (worldId: string) => {
  const normalized = typeof worldId === 'string' ? worldId.trim() : '';
  if (!normalized) return;
  const targetPaneId = effectiveTargetPaneId.value;
  if (!canOperateChatPane(targetPaneId)) return;
  postToPane(targetPaneId, { type: 'sealchat.embed.setWorld', paneId: targetPaneId, worldId: normalized });
  setActivePane(targetPaneId);
  if (lockSameWorld.value) {
    const other: PaneId = targetPaneId === 'A' ? 'B' : 'A';
    postToPane(other, { type: 'sealchat.embed.setWorld', paneId: other, worldId: normalized });
  }
};

const setNotifyOwner = (paneId: PaneId | null) => {
  notifyOwnerPaneId.value = paneId;
  postToPane('A', { type: 'sealchat.embed.setNotifyOwner', paneId: 'A', enabled: paneId === 'A' });
  postToPane('B', { type: 'sealchat.embed.setNotifyOwner', paneId: 'B', enabled: paneId === 'B' });
};

const syncAudioOwner = () => {
  const owner = effectiveAudioPaneId.value;
  postToPane('A', { type: 'sealchat.embed.setAudioOwner', paneId: 'A', enabled: owner === 'A' });
  postToPane('B', { type: 'sealchat.embed.setAudioOwner', paneId: 'B', enabled: owner === 'B' });
};

watch(
  () => effectiveAudioPaneId.value,
  () => {
    syncAudioOwner();
  },
  { immediate: true },
);

const toggleLockSameWorld = (enabled: boolean) => {
  lockSameWorld.value = enabled;
  if (enabled) {
    ensureWorldAlignment(activePaneId.value);
  }
};

const openChannelInTargetPane = (channelId: string) => {
  if (!channelId) return;
  const worldId = operationPane.value.worldId;
  if (!worldId) return;
  const targetPaneId = effectiveTargetPaneId.value;
  if (!canOperateChatPane(targetPaneId)) return;
  postToPane(targetPaneId, { type: 'sealchat.embed.setWorld', paneId: targetPaneId, worldId, channelId });
  setActivePane(targetPaneId);

  if (lockSameWorld.value) {
    const other: PaneId = targetPaneId === 'A' ? 'B' : 'A';
    postToPane(other, { type: 'sealchat.embed.setWorld', paneId: other, worldId });
  }
};

const swapPanes = () => {
  if (!canOperateChatPane('A') || !canOperateChatPane('B')) return;
  const a = paneA.channelId;
  const aw = paneA.worldId;
  const b = paneB.channelId;
  const bw = paneB.worldId;
  postToPane('A', { type: 'sealchat.embed.setWorld', paneId: 'A', worldId: bw, channelId: b });
  postToPane('B', { type: 'sealchat.embed.setWorld', paneId: 'B', worldId: aw, channelId: a });
};

const toggleSearch = () => {
  if (!canOperateChatPane(activePaneId.value)) return;
  postToPane(activePaneId.value, { type: 'sealchat.embed.openPanel', paneId: activePaneId.value, panel: 'search' });
};

const openAudioStudio = () => {
  const targetPaneId = effectiveAudioPaneId.value;
  if (!canOperateChatPane(targetPaneId)) return;
  postToPane(targetPaneId, { type: 'sealchat.embed.openAudioStudio', paneId: targetPaneId });
};

const refreshPresenceForActivePane = () => {
  if (!activePaneHasChannel.value) return;
  if (!canOperateChatPane(activePaneId.value)) return;
  postToPane(activePaneId.value, { type: 'sealchat.embed.refreshPresence', paneId: activePaneId.value, silent: false });
};

const openEmbedPanel = () => {
  if (!activePaneHasChannel.value) return;
  if (!canOperateChatPane(activePaneId.value)) return;
  postToPane(activePaneId.value, { type: 'sealchat.embed.openIFormDrawer', paneId: activePaneId.value });
};

const setStickyNoteVisibleForActivePane = (visible: boolean) => {
  if (!activePaneHasChannel.value) return;
  if (!canOperateChatPane(activePaneId.value)) return;
  postToPane(activePaneId.value, { type: 'sealchat.embed.setStickyNoteVisible', paneId: activePaneId.value, visible });
};

const toggleStickyNoteForActivePane = () => {
  setStickyNoteVisibleForActivePane(!activePane.value.stickyNoteVisible);
};

const setClueBoxVisibleForActivePane = (visible: boolean) => {
  if (!activePaneHasChannel.value || !canOperateChatPane(activePaneId.value)) return;
  postToPane(activePaneId.value, { type: 'sealchat.embed.setClueBoxVisible', paneId: activePaneId.value, visible });
};

const toggleClueBoxForActivePane = () => setClueBoxVisibleForActivePane(!activePane.value.clueBoxVisible);

const openCharacterCardForActivePane = () => {
  if (!activePaneHasChannel.value) {
    message.warning('请先选择频道');
    return;
  }
  if (!activePaneCharacterCardEnabled.value) {
    message.warning(activePaneCharacterCardUnavailableReason.value);
    return;
  }
  if (!canOperateChatPane(activePaneId.value)) return;
  postToPane(activePaneId.value, { type: 'sealchat.embed.setCharacterCardVisible', paneId: activePaneId.value, visible: true });
};

const toggleActionRibbon = () => {
  actionRibbonVisible.value = !actionRibbonVisible.value;
};


const setFilters = (filters: FilterState) => {
  if (!canOperateChatPane(activePaneId.value)) return;
  const normalized = normalizeFilterState(filters);
  postToPane(activePaneId.value, { type: 'sealchat.embed.setFilterState', paneId: activePaneId.value, filterState: normalized });
};

const clearFilters = () => {
  setFilters({ ...defaultFilterState });
};

const openPanel = (panel: string) => {
  if (!canOperateChatPane(activePaneId.value)) return;
  postToPane(activePaneId.value, { type: 'sealchat.embed.openPanel', paneId: activePaneId.value, panel });
};

const getSidebarWorldActionPaneId = (): PaneId | null => {
  const targetPaneId = effectiveTargetPaneId.value;
  if (canOperateChatPane(targetPaneId)) {
    return targetPaneId;
  }
  if (canOperateChatPane(activePaneId.value)) {
    return activePaneId.value;
  }
  return null;
};

const requireSidebarWorldActionPane = () => {
  const paneId = getSidebarWorldActionPaneId();
  if (!paneId) {
    message.warning('当前没有可用的聊天窗格');
    return null;
  }
  const pane = getPaneById(paneId);
  if (!pane.worldId) {
    message.warning('请选择一个世界');
    return null;
  }
  return { paneId, pane };
};

const goWorldLobby = async () => {
  await router.push({ name: 'world-lobby' });
};

const goWorldManage = async () => {
  const action = requireSidebarWorldActionPane();
  if (!action) {
    await router.push({ name: 'world-lobby' });
    return;
  }
  await router.push({ name: 'world-detail', params: { worldId: action.pane.worldId } });
};

const openWorldGlossary = () => {
  const action = requireSidebarWorldActionPane();
  if (!action) return;
  postToPane(action.paneId, {
    type: 'sealchat.embed.openPanel',
    paneId: action.paneId,
    panel: 'world-glossary',
  });
};

const openWorldAnnouncements = () => {
  const action = requireSidebarWorldActionPane();
  if (!action) return;
  postToPane(action.paneId, {
    type: 'sealchat.embed.openPanel',
    paneId: action.paneId,
    panel: 'world-announcement',
  });
};

const exitSplit = async () => {
  schedulePersistSplitSession.flush();
  persistSplitSessionNow();
  await router.push({ name: 'home' });
};

const clampSplitRatio = (ratio: number) => Math.min(0.85, Math.max(0.15, ratio));

const updateSplitRatioFromClientX = (clientX: number) => {
  const el = splitContainerRef.value;
  if (!el) return;
  const rect = el.getBoundingClientRect();
  if (!rect.width) return;
  const ratio = (clientX - rect.left) / rect.width;
  splitRatio.value = clampSplitRatio(ratio);
};

const handleSplitDividerPointerDown = (event: PointerEvent) => {
  if (event.button !== 0) return;
  splitDragging.value = true;
  try {
    (event.currentTarget as HTMLElement | null)?.setPointerCapture?.(event.pointerId);
  } catch {
    // ignore
  }
  updateSplitRatioFromClientX(event.clientX);
};

const handleSplitDividerPointerMove = (event: PointerEvent) => {
  if (!splitDragging.value) return;
  updateSplitRatioFromClientX(event.clientX);
};

const handleSplitDividerPointerUp = (event: PointerEvent) => {
  if (!splitDragging.value) return;
  splitDragging.value = false;
  try {
    (event.currentTarget as HTMLElement | null)?.releasePointerCapture?.(event.pointerId);
  } catch {
    // ignore
  }
};

const handleSplitDividerPointerCancel = (event: PointerEvent) => {
  if (!splitDragging.value) return;
  splitDragging.value = false;
  try {
    (event.currentTarget as HTMLElement | null)?.releasePointerCapture?.(event.pointerId);
  } catch {
    // ignore
  }
};

onMounted(() => {
  initialize();
  window.addEventListener('message', handleEmbedMessage);
});

onBeforeUnmount(() => {
  schedulePersistSplitSession.flush();
  persistSplitSessionNow();
  schedulePersistSplitSession.cancel();
  clearWorldGlassExternalContext();
  sceneChannels.value = undefined;
  audioStudio.setPlaybackAuthority(true);
  window.removeEventListener('message', handleEmbedMessage);
});

const collapsedWidth = computed(() => 0);

watch(
  () => [
    activePaneId.value,
    operationTarget.value,
    audioPlaybackTarget.value,
    lockSameWorld.value,
    notifyOwnerPaneId.value,
    webTargetPaneId.value,
    sidebarCollapsed.value,
    splitRatio.value,
    actionRibbonVisible.value,
  ] as const,
  () => {
    schedulePersistSplitSession();
  },
);
</script>

<template>
  <main class="h-screen sc-app-shell">
    <WorldPresentationHost v-if="sharedPane" ref="sharedHost" shared :can-manage="false"
      :key="sharedPane.worldId" :world-id="sharedPane.worldId" :channel-id="sharedPane.channelId" />
    <n-layout-header class="sc-layout-header">
      <SplitHeader
        :sidebar-collapsed="computedCollapsed"
        :channel-title="activeChannelTitle"
        :connect-state="activePaneConnectState"
        :online-members-count="activePaneOnlineMembersCount"
        :presence-members="activePanePresenceMembers"
        :presence-map="activePanePresenceMap"
        :audio-studio-active="activePaneAudioStudioActive"
        :search-active="activePaneSearchActive"
        :embed-panel-active="activePaneEmbedPanelActive"
        :embed-panel-has-attention="activePaneEmbedPanelHasAttention"
        :embed-panel-disabled="!activePaneHasChannel"
        :action-ribbon-active="actionRibbonVisible"
        @toggle-sidebar="isMobileViewport ? (drawerVisible = !drawerVisible) : (sidebarCollapsed = !sidebarCollapsed)"
        @request-presence-refresh="refreshPresenceForActivePane"
        @open-audio-studio="openAudioStudio"
        @toggle-search="toggleSearch"
        @open-embed-panel="openEmbedPanel"
        @toggle-action-ribbon="toggleActionRibbon"
        @open-display-settings="openPanel('display')"
      />
    </n-layout-header>

    <n-layout class="sc-layout-root" has-sider position="absolute" style="margin-top: 3.5rem;">
  <n-layout-sider
        class="sc-layout-sider"
        collapse-mode="width"
        :collapsed="computedCollapsed"
        :collapsed-width="collapsedWidth"
        :native-scrollbar="false"
      >
        <SplitChannelSidebar
          :active-pane-id="activePaneId"
          :panes="[
            { id: 'A', channelName: paneA.channelName, channelPermType: paneA.channelPermType, unread: paneA.currentChannelUnread, worldName: paneA.worldName },
            { id: 'B', channelName: paneB.channelName, channelPermType: paneB.channelPermType, unread: paneB.currentChannelUnread, worldName: paneB.worldName },
          ]"
          :world-id="operationPane.worldId"
          :world-options="operationPane.worldOptions"
          :lock-same-world="lockSameWorld"
          :notify-owner-pane-id="notifyOwnerPaneId"
          :operation-target="operationTarget"
          :audio-playback-target="audioPlaybackTarget"
          :world-name="operationPane.worldName"
          :web-target-pane-id="webTargetPaneId"
          :pane-modes="{ A: paneA.mode, B: paneB.mode }"
          :pane-web-urls="{ A: paneA.webUrl, B: paneB.webUrl }"
          :channel-tree="operationPane.channelTree"
          @set-active-pane="setActivePane"
          @set-operation-target="operationTarget = $event"
          @set-audio-playback-target="audioPlaybackTarget = $event"
          @set-world="setWorldForTargetPane"
          @go-world-lobby="goWorldLobby"
          @go-world-manage="goWorldManage"
          @open-world-glossary="openWorldGlossary"
          @open-world-announcements="openWorldAnnouncements"
          @toggle-lock-same-world="toggleLockSameWorld"
          @set-notify-owner="setNotifyOwner"
          @open-channel="openChannelInTargetPane"
          @set-web-target="webTargetPaneId = $event"
          @set-pane-mode="setPaneMode"
          @set-pane-url="setPaneWebUrl"
          @swap-panes="swapPanes"
          @exit-split="exitSplit"
        />
      </n-layout-sider>

      <n-layout class="sc-layout-content">
        <div class="sc-split-content">
          <div v-if="actionRibbonVisible" class="px-4 pt-4">
            <ChatActionRibbon
              :world-id="activePane.worldId || ''"
              :filters="activePane.filterState"
              :roles="activePane.roleOptions"
              :archive-active="false"
              :export-active="false"
              :identity-active="false"
              :gallery-active="false"
              :display-active="false"
              :glass-background-active="glassBackgroundPanelVisible"
              scene-overlay-enabled
              :scene-overlay-active="scenePanelOpen"
              :world-presentation-enabled="activePaneHasChannel && activePane.presentationEnabled && !inactivePane.presentationOpen"
              :world-presentation-active="activePane.presentationOpen"
              @open-world-presentation="postToPane(activePane.id, { type: 'sealchat.embed.openPanel', paneId: activePane.id,
                panel: 'world-presentation', worldId: activePane.worldId, channelId: activePane.channelId })"
              @open-scene-overlay="scenePanelOpen = true"
              :favorite-active="false"
              :channel-images-active="false"
              :can-import="activePane.canImport"
              :import-active="false"
              :split-enabled="false"
              :split-active="false"
              :sticky-note-enabled="activePaneHasChannel"
              :sticky-note-active="activePaneStickyNoteActive"
              :clue-box-enabled="activePaneHasChannel"
              :message-favorites-enabled="activePaneHasChannel"
              :clue-box-active="activePaneClueBoxActive"
              :clue-board-enabled="activePaneHasChannel && activePane.clueBoardEnabled"
              :battle-summary-enabled="activePaneHasChannel && activePane.battleSummaryEnabled"
              :dice3d-enabled="activePaneHasChannel"
              :dice3d-active="false"
              :character-card-enabled="activePaneHasChannel"
              :character-card-active="activePaneCharacterCardActive"
              @update:filters="setFilters"
              @clear-filters="clearFilters"
              @open-archive="openPanel('archive')"
              @open-export="openPanel('export')"
              @open-import="openPanel('import')"
              @open-identity-manager="openPanel('identity')"
              @open-speech="useSpeechStore().open(activePane.channelId || '')"
              :speech-active="useSpeechStore().visible"
              @open-gallery="openPanel('gallery')"
              @open-display-settings="openPanel('display')"
              @open-glass-background="glassBackgroundPanelVisible = true"
              @open-shortcut-command="openPanel('shortcut-command')"
              @open-favorites="openPanel('favorites')"
              @open-message-favorites="openPanel('message-favorites')"
              @open-channel-images="openPanel('channel-images')"
              @open-character-remark="openPanel('character-remark')"
              @toggle-sticky-note="toggleStickyNoteForActivePane"
              @toggle-clue-box="toggleClueBoxForActivePane"
              @open-clue-board="openPanel('clue-board')"
              @open-battle-summary="openPanel('battle-summary')"
              @open-dice3d="openPanel('dice3d')"
              @open-character-card="openCharacterCardForActivePane"
            />
          </div>

          <div
            ref="splitContainerRef"
            class="sc-split-panes"
            :class="{ 'is-dragging': splitDragging }"
            :style="{
              '--sc-split-ratio': String(splitRatio),
            }"
          >
            <div class="sc-split-pane" :style="{ width: `${splitRatio * 100}%` }">
              <div class="sc-split-pane__frame">
                <iframe
                  :id="`sc-split-iframe-A`"
                  :key="paneA.iframeKey"
                  class="sc-split-iframe"
                  :class="{ 'is-chat': paneA.mode === 'chat' }"
                  v-bind="paneA.mode === 'chat' ? framePresentation : {}"
                  @load="notifyLayout"
                  :src="paneA.src"
                  frameborder="0"
                />
                <div v-if="isPaneWebUrlInvalid(paneA)" class="sc-split-web-placeholder">
                  <div class="sc-split-web-placeholder__title">请输入 http/https 网址</div>
                  <div class="sc-split-web-placeholder__desc">部分站点禁止 iframe 嵌入，会显示空白。</div>
                </div>
              </div>
            </div>

            <div
              class="sc-split-divider"
              role="separator"
              aria-label="调整分屏大小"
              tabindex="0"
              @pointerdown="handleSplitDividerPointerDown"
              @pointermove="handleSplitDividerPointerMove"
              @pointerup="handleSplitDividerPointerUp"
              @pointercancel="handleSplitDividerPointerCancel"
            />

            <div class="sc-split-pane" :style="{ width: `${(1 - splitRatio) * 100}%` }">
              <div class="sc-split-pane__frame">
                <iframe
                  :id="`sc-split-iframe-B`"
                  :key="paneB.iframeKey"
                  class="sc-split-iframe"
                  :class="{ 'is-chat': paneB.mode === 'chat' }"
                  v-bind="paneB.mode === 'chat' ? framePresentation : {}"
                  @load="notifyLayout"
                  :src="paneB.src"
                  frameborder="0"
                />
                <div v-if="isPaneWebUrlInvalid(paneB)" class="sc-split-web-placeholder">
                  <div class="sc-split-web-placeholder__title">请输入 http/https 网址</div>
                  <div class="sc-split-web-placeholder__desc">部分站点禁止 iframe 嵌入，会显示空白。</div>
                </div>
              </div>
            </div>
          </div>
        </div>

        <n-drawer v-model:show="drawerVisible" :width="'80%'" placement="left">
          <n-drawer-content closable body-content-style="padding: 0">
            <template #header>频道</template>
            <SplitChannelSidebar
              :active-pane-id="activePaneId"
              :panes="[
                { id: 'A', channelName: paneA.channelName, channelPermType: paneA.channelPermType, unread: paneA.currentChannelUnread, worldName: paneA.worldName },
                { id: 'B', channelName: paneB.channelName, channelPermType: paneB.channelPermType, unread: paneB.currentChannelUnread, worldName: paneB.worldName },
              ]"
              :world-id="operationPane.worldId"
              :world-options="operationPane.worldOptions"
              :lock-same-world="lockSameWorld"
              :notify-owner-pane-id="notifyOwnerPaneId"
              :operation-target="operationTarget"
              :audio-playback-target="audioPlaybackTarget"
              :world-name="operationPane.worldName"
              :web-target-pane-id="webTargetPaneId"
              :pane-modes="{ A: paneA.mode, B: paneB.mode }"
              :pane-web-urls="{ A: paneA.webUrl, B: paneB.webUrl }"
              :channel-tree="operationPane.channelTree"
              @set-active-pane="setActivePane"
              @set-operation-target="operationTarget = $event"
              @set-audio-playback-target="audioPlaybackTarget = $event"
              @set-world="setWorldForTargetPane"
              @go-world-lobby="() => { void goWorldLobby(); drawerVisible = false; }"
              @go-world-manage="() => { void goWorldManage(); drawerVisible = false; }"
              @open-world-glossary="() => { openWorldGlossary(); drawerVisible = false; }"
              @open-world-announcements="() => { openWorldAnnouncements(); drawerVisible = false; }"
              @toggle-lock-same-world="toggleLockSameWorld"
              @set-notify-owner="setNotifyOwner"
              @open-channel="(id) => { openChannelInTargetPane(id); drawerVisible = false; }"
              @set-web-target="webTargetPaneId = $event"
              @set-pane-mode="setPaneMode"
              @set-pane-url="setPaneWebUrl"
              @swap-panes="swapPanes"
              @exit-split="exitSplit"
            />
          </n-drawer-content>
        </n-drawer>

      </n-layout>
    </n-layout>

  </main>
  <GlassBackgroundPanel
    v-if="glassBackgroundPanelVisible"
    :world-id="glassContextPane ? glassContextPane.worldId : ''"
    :channel-id="glassContextPane?.channelId || ''"
    :channel-tree="glassChannelTree"
    @close="glassBackgroundPanelVisible = false"
  />
</template>

<style scoped>
.sc-split-content {
  height: 100%;
  min-height: 0;
  display: flex;
  flex-direction: column;
}

.sc-split-panes {
  flex: 1;
  min-height: 0;
  display: flex;
  align-items: stretch;
}

.sc-split-pane {
  min-width: 0;
  min-height: 0;
  flex: 0 0 auto;
  overflow: hidden;
}

.sc-split-pane__frame {
  position: relative;
  width: 100%;
  height: 100%;
  min-height: 0;
}

.sc-split-divider {
  width: 8px;
  flex: 0 0 8px;
  cursor: col-resize;
  background: transparent;
  position: relative;
  user-select: none;
  touch-action: none;
}

.sc-split-divider::before {
  content: '';
  position: absolute;
  top: 0;
  bottom: 0;
  left: 50%;
  width: 1px;
  transform: translateX(-50%);
  background: var(--sc-border-strong);
}

.sc-split-divider:hover::before,
.sc-split-panes.is-dragging .sc-split-divider::before {
  width: 2px;
  background: rgba(14, 165, 233, 0.65);
}

.sc-split-iframe {
  border: 0;
  width: 100%;
  height: 100%;
  min-height: 0;
  display: block;
  background: var(--sc-bg-surface);
}
:global(html[data-sc-glass-background] .sc-split-iframe.is-chat) { background: transparent; }

.sc-split-web-placeholder {
  position: absolute;
  inset: 0;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 8px;
  padding: 16px;
  text-align: center;
  color: var(--sc-text-secondary);
  background: var(--sc-bg-surface);
}

.sc-split-web-placeholder__title {
  font-weight: 600;
  color: var(--sc-text-primary);
}

.sc-split-web-placeholder__desc {
  font-size: 12px;
}

.sc-split-panes.is-dragging .sc-split-iframe {
  pointer-events: none;
}
</style>
