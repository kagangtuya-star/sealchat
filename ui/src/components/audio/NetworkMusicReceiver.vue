<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue';
import { ChevronDown, ChevronUp, ExternalLink, GripVertical, Headphones, HeadphonesOff, Music, PlayerPause, Volume3 } from '@vicons/tabler';
import { useDraggable, useResizeObserver, useWindowSize } from '@vueuse/core';
import { playerURL, type NetworkMusic } from './networkMusic';

type Receiver = Pick<NetworkMusic, 'current' | 'following' | 'expanded' | 'status' | 'offset' | 'toggleFollow'>;
const { music, volume, replay, skipping } = defineProps<{ music: Receiver; volume: number; replay?: boolean; skipping?: boolean }>();
defineEmits<{ volume: [value: number] }>();
const frame = ref<HTMLIFrameElement>();
const card = computed(() => music.current?.card);
const enabled = computed(() => music.following && volume > 0);
const soundCloud = computed(() => card.value?.platform === 'SoundCloud');
const mountedId = ref('');
const waiting = ref(false);
watch([() => music.current?.id, enabled, () => skipping || (replay && !soundCloud.value && music.current?.paused)], ([id, on, paused], _, cleanup) => {
  mountedId.value = '';
  waiting.value = false;
  if (!id || !on || paused) return;
  const controller = new AbortController();
  const { signal } = controller;
  const mount = () => {
    if (signal.aborted) return;
    waiting.value = false;
    if (replay) music.status = 'loading';
    mountedId.value = id;
  };
  // Live receivers can coexist as before. A replay needs exclusive local audio focus.
  const acquire = () => {
    if (!navigator.locks) return mount();
    waiting.value = true;
    void navigator.locks.request('sealchat:network-music', { mode: replay ? 'exclusive' : 'shared', signal }, () => {
      if (signal.aborted) return;
      mount();
      return new Promise<void>(resolve => signal.addEventListener('abort', () => resolve(), { once: true }));
    }).catch(mount);
  };
  // Cancel transient tracks during rapid skips before creating a cross-origin frame.
  const timer = window.setTimeout(acquire, replay ? 160 : 0);
  cleanup(() => { clearTimeout(timer); controller.abort(); });
}, { immediate: true });
watch(frame, (element, _, cleanup) => {
  if (!element || !replay) return;
  const timer = window.setTimeout(() => {
    if (frame.value === element && music.status === 'loading') music.status = 'failed';
  }, 12000);
  cleanup(() => clearTimeout(timer));
});
function frameLoaded(event: Event) {
  if (replay && frame.value === event.target && !soundCloud.value && music.status === 'loading') music.status = 'delivered';
}
function frameBlocked(event: SecurityPolicyViolationEvent) {
  if (event.disposition === 'enforce' && event.effectiveDirective === 'frame-src' && frame.value &&
    event.blockedURI && (frame.value.src === event.blockedURI || new URL(frame.value.src).origin === event.blockedURI)) {
    music.status = 'failed';
  }
}
const panel = ref<HTMLElement>();
const handle = ref<HTMLElement>();
const anchor = ref<{ x: number; y: number }>();
const { width, height } = useWindowSize();
const phone = computed(() => width.value <= 600 || (height.value <= 500 && width.value <= 960));
const mini = computed(() => phone.value && !music.expanded);
const panelWidth = ref(0);
const panelHeight = ref(0);
useResizeObserver(panel, () => {
  panelWidth.value = panel.value?.offsetWidth ?? 0;
  panelHeight.value = panel.value?.offsetHeight ?? 0;
});
let startX = 0;
let startY = 0;
let dragged = false;
const { isDragging } = useDraggable(panel, {
  handle, preventDefault: true,
  onStart: (_, event) => {
    if (event.button !== 0 || !event.isPrimary) return false;
    startX = event.clientX;
    startY = event.clientY;
    dragged = false;
  },
  onMove: (point, event) => {
    if (!dragged && Math.hypot(event.clientX - startX, event.clientY - startY) < 6) return;
    dragged = true;
    anchor.value = point;
  },
});
// 只限制显示位置，展开时为播放器让出的空间不改变迷你按钮的落点。
const position = computed(() => anchor.value ? {
  left: `clamp(max(8px, env(safe-area-inset-left)), ${anchor.value.x}px, calc(${width.value - panelWidth.value - 8}px - env(safe-area-inset-right)))`,
  top: `clamp(var(--panel-min-top, max(8px, env(safe-area-inset-top))), ${anchor.value.y}px, calc(${height.value - panelHeight.value - 8}px - env(safe-area-inset-bottom)))`,
  right: 'auto',
} : undefined);
function openMini(event: MouseEvent) {
  if (!dragged || event.detail === 0) music.expanded = true;
}

const followLabel = computed(() => music.following ? '退出收听' : replay ? `加入收听（加载${card.value?.platform}第三方播放器）` : '加入收听');
const expandLabel = computed(() => music.expanded ? '收起播放器' : '展开播放器');
const stateLabel = computed(() => {
  if (!music.following) return replay ? card.value?.platform : '未收听';
  if (!enabled.value) return '主音量已静音';
  if (waiting.value) return '其他页面正在收听';
  if (music.status === 'failed') return '无法播放';
  if (music.status === 'finished') return '播放结束';
  if (music.current?.paused || music.status === 'paused') return '已暂停';
  return music.status === 'playing' ? '播放中' : '';
});
const origin = 'https://w.soundcloud.com';
let ready = false;
let pendingSeek = 0;

// Keep third-party scripts inside the sandbox. Only the active widget can send receipts.
function send(method: string, value?: string | number) {
  if (soundCloud.value && ready) frame.value?.contentWindow?.postMessage(JSON.stringify({ method, value }), origin);
}
function sync() {
  const item = music.current;
  if (!item || !ready) return;
  pendingSeek = item.position + (item.paused ? 0 : Math.max(0, Date.now() + music.offset - item.started));
  send(item.paused ? 'pause' : 'play');
  if (item.paused || music.status === 'playing') {
    send('seekTo', pendingSeek);
    pendingSeek = 0;
  }
}
function receive(event: MessageEvent) {
  if (!soundCloud.value || event.origin !== origin || !frame.value || event.source !== frame.value.contentWindow) return;
  let message: { method?: string };
  try { message = JSON.parse(event.data); } catch { return; }
  switch (message?.method) {
    case 'ready':
      if (ready) return;
      ready = true;
      for (const name of ['play', 'pause', 'finish', 'error']) send('addEventListener', name);
      send('setVolume', volume * 100);
      if (replay) music.status = 'delivered';
      sync();
      break;
    case 'play':
      if (replay && music.current?.paused) { send('pause'); return; }
      if (pendingSeek > 1000) send('seekTo', pendingSeek);
      pendingSeek = 0;
      music.status = 'playing';
      break;
    case 'finish': music.status = 'finished'; break;
    case 'pause': music.status = 'paused'; break;
    case 'error': music.status = 'failed'; break;
  }
}
watch([() => music.current?.id, enabled, () => skipping], () => {
  ready = false;
  pendingSeek = 0;
}, { immediate: true });
watch([() => music.current?.started, () => music.current?.paused, () => music.current?.position], sync);
watch(() => volume, value => send('setVolume', value * 100));
onMounted(() => {
  window.addEventListener('message', receive);
  if (replay) document.addEventListener('securitypolicyviolation', frameBlocked);
});
onBeforeUnmount(() => {
  window.removeEventListener('message', receive);
  document.removeEventListener('securitypolicyviolation', frameBlocked);
});
</script>

<template>
  <Teleport to="body">
    <aside v-if="card && music.current" ref="panel" class="network-receiver" aria-label="网络音乐广播"
      :class="{ compact: !music.expanded || (!phone && !enabled), dragging: isDragging, mini, replay }"
      :style="position">
      <button v-if="mini" ref="handle" class="mini-toggle" type="button" :title="card.title"
        :aria-label="`展开播放器：${card.title} ${stateLabel}`" aria-expanded="false" @click="openMini">
        <n-icon :size="21" :component="!music.following ? HeadphonesOff : !enabled ? Volume3 :
          music.current.paused || music.status === 'paused' ? PlayerPause : Music" />
      </button>
      <div v-else class="receiver-row">
        <div ref="handle" class="receiver-handle" :title="`${card.title} · ${card.platform} · 拖动移位`">
          <n-icon :component="GripVertical" :size="16" />
          <strong>{{ !replay && music.expanded && enabled ? card.platform : card.title }}</strong>
          <small v-if="stateLabel">{{ stateLabel }}</small>
        </div>
        <a :href="card.url" target="_blank" rel="noopener noreferrer" title="在原平台打开" aria-label="在原平台打开">
          <n-icon :component="ExternalLink" :size="15" />
        </a>
        <n-button quaternary circle size="small" :title="followLabel" :aria-label="followLabel" @click="music.toggleFollow">
          <n-icon :component="music.following ? Headphones : HeadphonesOff" />
        </n-button>
        <n-button v-if="enabled || phone" quaternary circle size="small" :title="expandLabel" :aria-label="expandLabel"
          :aria-expanded="music.expanded" @click="music.expanded = !music.expanded">
          <n-icon :component="music.expanded ? ChevronUp : ChevronDown" />
        </n-button>
      </div>
      <div v-show="music.expanded" class="receiver-body">
        <iframe v-if="mountedId === music.current.id" :key="music.current.id" ref="frame" :title="card.title"
          @load="frameLoaded" @error="replay && (music.status = 'failed')"
          :src="playerURL(card, !music.current.paused && !soundCloud)" :height="card.height"
          allow="autoplay; encrypted-media" sandbox="allow-scripts allow-same-origin allow-popups" referrerpolicy="no-referrer" />
        <div v-if="soundCloud && music.following" class="receiver-row">
          <span>主音量</span>
          <n-slider style="width: 65%" :value="volume" :min="0" :max="1" :step="0.01"
            :format-tooltip="(value: number) => `${Math.round(value * 100)}%`" @update:value="$emit('volume', $event)" />
        </div>
      </div>
    </aside>
  </Teleport>
</template>

<style scoped>
.network-receiver {
  position: fixed;
  top: calc(60px + env(safe-area-inset-top));
  right: max(12px, env(safe-area-inset-right));
  z-index: 900;
  width: 296px;
  max-width: calc(100vw - 20px - env(safe-area-inset-left) - env(safe-area-inset-right));
  max-height: min(66dvh, calc(100dvh - 16px - env(safe-area-inset-top) - env(safe-area-inset-bottom)));
  display: flex;
  flex-direction: column;
  overflow: hidden;
  box-sizing: border-box;
  background: var(--sc-bg-elevated, Canvas);
  color: var(--sc-text-primary, CanvasText);
  border: 1px solid var(--sc-border-mute);
  border-radius: 8px;
  box-shadow: 0 4px 16px #0002;
}
.compact { width: 236px; }
.replay {
  --panel-min-top: calc(58px + env(safe-area-inset-top));
  top: var(--panel-min-top);
  max-height: max(44px, calc(68dvh - var(--panel-min-top)));
  z-index: 55;
}
@media (max-width: 800px) {
  .replay { --panel-min-top: calc(122px + env(safe-area-inset-top)); }
}
.mini { width: 44px; height: 44px; border-radius: 50%; }
.mini-toggle {
  display: grid;
  place-items: center;
  width: 100%;
  height: 100%;
  border: 0;
  padding: 0;
  background: transparent;
  color: inherit;
  touch-action: none;
  user-select: none;
  cursor: grab;
  border-radius: 50%;
  outline-offset: -3px;
}
.mini-toggle:active { cursor: grabbing; background: var(--sc-border-mute); }
.receiver-row { display: flex; align-items: center; flex: none; padding: 0 3px; }
.receiver-handle {
  display: flex;
  align-items: center;
  gap: 5px;
  flex: 1;
  min-width: 0;
  min-height: 32px;
  padding: 0 5px 0 2px;
  cursor: grab;
  touch-action: none;
  user-select: none;
}
.dragging .receiver-handle { cursor: grabbing; }
.dragging iframe { pointer-events: none; }
.receiver-handle :deep(.n-icon), small { flex: none; color: var(--sc-text-secondary); }
strong { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 13px; font-weight: 500; }
small { font-size: 11px; white-space: nowrap; }
a, .receiver-row :deep(.n-button) { width: 28px; height: 28px; flex: none; color: inherit; }
.receiver-row :deep(.n-button .n-icon) { color: var(--sc-text-primary, CanvasText); }
a { display: grid; place-items: center; border-radius: 50%; }
a:hover { background: var(--sc-border-mute); }
.receiver-body { overflow: auto; }
.receiver-body .receiver-row { justify-content: space-between; padding: 4px 10px; font-size: 12px; color: var(--sc-text-secondary); }
iframe { border: 0; width: 100%; display: block; }
@media (pointer: coarse) {
  a, .receiver-row :deep(.n-button) { width: 34px; height: 34px; }
  .receiver-handle { min-height: 36px; }
}
</style>
