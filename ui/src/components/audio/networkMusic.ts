import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue';
import { api } from '@/stores/_config';
import { useAudioStudioStore } from '@/stores/audioStudio';
import { chatEvent } from '@/stores/chat';
import { useUserStore } from '@/stores/user';

export interface MusicCard {
  url: string;
  embed: string;
  height: number;
  platform: string;
  title: string;
  cover?: string;
  group?: string;
}
interface Broadcast {
  id: string;
  card: MusicCard;
  world: boolean;
  paused: boolean;
  started: number;
  position: number;
}
interface Snapshot {
  current: Broadcast | null;
  revision: number;
  now: number;
  recent?: MusicCard[];
  favorites?: MusicCard[];
  reports?: Record<string, number>;
}
type Action = 'play' | 'stop' | 'pause' | 'resume' | 'seek' | 'save' | 'move' | 'remove';
const endpoint = '/api/v1/audio/network-music';

export function playerURL(card: MusicCard, autoplay: boolean) {
  const url = new URL(card.embed);
  if (card.platform === '网易云音乐') url.searchParams.set('auto', autoplay ? '1' : '0');
  if (card.platform === 'SoundCloud') url.searchParams.set('auto_play', String(autoplay));
  return url.href;
}

export function useNetworkMusic() {
  const audio = useAudioStudioStore();
  const user = useUserStore();
  const snapshot = ref<Snapshot>();
  const current = computed(() => snapshot.value?.current);
  const channel = computed(() => audio.hasPlaybackAuthority && audio.currentWorldId ? audio.currentChannelId : null);
  const error = ref('');
  const busy = ref(false);
  const following = ref(true);
  const expanded = ref(true);
  const status = ref('delivered');
  const preview = ref<MusicCard>();
  const raw = ref('');
  const resolving = ref(false);
  const offset = ref(0);
  let generation = 0;
  let readSeq = 0;
  let resolveSeq = 0;
  let receiptRefresh: number | undefined;
  let restoreRetry: number | undefined;
  const followKey = computed(() => `sealchat.networkMusic.follow:${user.info.id}:${audio.currentWorldId}`);

  function accept(state: Snapshot) {
    if (snapshot.value && state.revision < snapshot.value.revision) return;
    offset.value = state.now - Date.now();
    snapshot.value = state;
  }
  async function refresh() {
    clearTimeout(restoreRetry);
    if (!channel.value) return;
    const seq = ++readSeq;
    try {
      const { data } = await api.get<Snapshot>(endpoint, { params: { channelId: channel.value } });
      if (seq === readSeq) {
        accept(data);
        if (error.value === '无法读取网络音乐，请重试') error.value = '';
      }
    } catch (e) {
      if (seq !== readSeq) return;
      const code = (e as { response?: { status?: number } }).response?.status;
      if (code === 403 || code === 401) snapshot.value = undefined;
      if (!snapshot.value && (!code || code >= 500)) {
        restoreRetry = window.setTimeout(refresh, 5000);
      }
      if (audio.activeTab === 'network') error.value = '无法读取网络音乐，请重试';
    }
  }
  async function command(action: Action, card?: MusicCard, value?: number) {
    if (!channel.value || !audio.canManage || busy.value || !snapshot.value) return false;
    const context = generation;
    busy.value = true;
    error.value = '';
    try {
      const { data } = await api.post<Snapshot>(endpoint, {
        action, channelId: channel.value, revision: snapshot.value.revision, card,
        world: audio.worldPlaybackEnabled, index: action === 'move' ? value : undefined,
        position: action === 'seek' ? value : undefined,
      });
      if (generation !== context) return false;
      accept(data);
      return true;
    } catch (e) {
      if (generation !== context) return false;
      const response = (e as { response?: { status: number; data?: { message?: string } } }).response;
      error.value = response?.data?.message || '操作失败，请重试';
      if (response?.status === 409) void refresh();
      return false;
    } finally {
      if (generation === context) busy.value = false;
    }
  }
  function report() {
    if (!current.value || !channel.value) return;
    void api.post(`${endpoint}/report`, {
      channelId: channel.value, id: current.value.id, status: following.value ? status.value : 'off',
    }).catch(() => { /* A receipt must not interrupt playback. */ });
  }
  function toggleFollow() {
    following.value = !following.value;
    try { localStorage.setItem(followKey.value, following.value ? '1' : '0'); } catch { /* private browsing */ }
  }
  watch(followKey, key => {
    try { following.value = localStorage.getItem(key) !== '0'; } catch { following.value = true; }
  }, { immediate: true });
  watch([channel, followKey, () => audio.canManage], ([id, key], old) => {
    generation++;
    readSeq++;
    resolveSeq++;
    busy.value = resolving.value = false;
    error.value = raw.value = '';
    preview.value = undefined;
    if (!id || key !== old?.[1] || !current.value?.world) snapshot.value = undefined;
    if (!audio.canManage && audio.activeTab === 'network') audio.selectTab('player');
    void refresh();
  }, { immediate: true });
  watch(raw, (text, _, cleanup) => {
    const seq = ++resolveSeq;
    preview.value = undefined;
    resolving.value = !!text.trim();
    error.value = '';
    if (!resolving.value) return;
    const controller = new AbortController();
    const timer = window.setTimeout(async () => {
      try {
        const { data } = await api.post<MusicCard>(endpoint, { action: 'resolve', channelId: channel.value, text }, { signal: controller.signal });
        if (seq === resolveSeq) preview.value = data;
      } catch (e) {
        if (seq === resolveSeq) error.value = (e as { response?: { data?: { message?: string } } }).response?.data?.message || '解析失败，请重试';
      } finally {
        if (seq === resolveSeq) resolving.value = false;
      }
    }, 280);
    cleanup(() => { clearTimeout(timer); controller.abort(); });
  });
  watch([() => current.value?.id, following, () => audio.masterVolume > 0], () => {
    status.value = following.value && audio.masterVolume > 0 ? 'delivered' : 'off';
    expanded.value = following.value;
  });
  watch([() => current.value?.id, following, status], report);
  watch([() => audio.tracks.music, () => !!current.value && following.value && !['failed', 'finished'].includes(status.value) && audio.masterVolume > 0],
    ([, active]) => audio.duckForNetworkMusic(active), { immediate: true });
  const panelActive = computed(() => audio.canManage && audio.drawerVisible && audio.activeTab === 'network');
  watch(panelActive, open => { if (open) void refresh(); });
  watch([panelActive, () => current.value?.id], ([open, id]) => {
    clearTimeout(receiptRefresh);
    if (open && id) receiptRefresh = window.setTimeout(refresh, 2200);
  });
  const onUpdate = (event: { channel?: { worldId?: string } }) => {
    if (event.channel?.worldId === audio.currentWorldId) void refresh();
  };
  chatEvent.on('network-music-updated', onUpdate);
  chatEvent.on('connected', refresh);
  const timer = window.setInterval(() => {
    if (current.value) report();
    if (current.value || panelActive.value) void refresh();
  }, 20000);
  onBeforeUnmount(() => {
    generation++;
    readSeq++;
    resolveSeq++;
    clearInterval(timer);
    clearTimeout(receiptRefresh);
    clearTimeout(restoreRetry);
    chatEvent.off('network-music-updated', onUpdate);
    chatEvent.off('connected', refresh);
    audio.duckForNetworkMusic(false);
  });
  return reactive({ snapshot, current, channel, busy, error, following, expanded, status, preview, raw,
    resolving, offset, refresh, command, toggleFollow, panelActive });
}
export type NetworkMusic = ReturnType<typeof useNetworkMusic>;
