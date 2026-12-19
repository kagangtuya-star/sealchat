<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue';
import { ChevronDown, ChevronUp, Music, Pencil, PlayerPlay, Refresh, Star, Trash } from '@vicons/tabler';
import { useAudioStudioStore } from '@/stores/audioStudio';
import { playerURL, type MusicCard, type NetworkMusic } from './networkMusic';

const { music } = defineProps<{ music: NetworkMusic }>();
const audio = useAudioStudioStore();
const audition = ref(false);
const position = ref(0);
const dragURL = ref('');
const favorites = computed(() => music.snapshot?.favorites || []);
const groups = computed(() => [...new Set(favorites.value.map(item => item.group || '未分组'))]);
const group = ref('');
const visible = computed(() => favorites.value.filter(item => !group.value || (item.group || '未分组') === group.value));
const isSaved = computed(() => favorites.value.some(item => item.url === music.preview?.url));
const locked = computed(() => music.busy || !music.channel || !music.snapshot);
const target = computed(() => audio.worldPlaybackEnabled ? '世界' : '频道');
const reports = computed(() => {
  const counts = music.snapshot?.reports || {};
  return Object.entries({ playing: '播放中', delivered: '已送达', paused: '暂停', off: '未收听', failed: '失败', finished: '已结束' })
    .filter(([key]) => counts[key]).map(([key, name]) => `${counts[key]} 人${name}`).join(' · ') || '等待收听回执';
});
watch(() => music.preview, () => { audition.value = false; });
watch(() => music.current?.id, () => { position.value = 0; });
watch(groups, values => { if (!values.includes(group.value)) group.value = ''; });

async function play(card: MusicCard) {
  audition.value = false;
  const draft = music.preview;
  if (await music.command('play', card) && draft === card && draft === music.preview) {
    music.raw = '';
    music.preview = undefined;
  }
}
function edit(card: MusicCard) {
  music.raw = '';
  // Changing the input cancels any outstanding parse before applying the saved card.
  void nextTick(() => { music.preview = { ...card }; });
}
function move(card: MusicCard, to: MusicCard) {
  if (card.url !== to.url) void music.command('move', card, favorites.value.indexOf(to));
}
function drop(to: MusicCard) {
  const item = favorites.value.find(entry => entry.url === dragURL.value);
  if (item) move(item, to);
  dragURL.value = '';
}
function openReceiver() {
  music.expanded = true;
  audio.toggleDrawer(false);
}
</script>

<template>
  <div class="network-panel">
    <section v-if="music.current" class="broadcast">
      <div class="line">
        <b>{{ music.current.world ? '世界' : '频道' }}广播 · {{ music.current.paused ? '已暂停' : music.current.card.platform }}</b>
        <n-button quaternary size="small" @click="openReceiver">查看播放器</n-button>
      </div>
      <strong>{{ music.current.card.title }}</strong>
      <small>{{ reports }}</small>
      <div class="actions">
        <n-button v-if="music.current.card.platform === 'SoundCloud'" size="small" :disabled="locked"
          @click="music.command(music.current.paused ? 'resume' : 'pause')">{{ music.current.paused ? '继续' : '暂停' }}</n-button>
        <n-button size="small" :disabled="locked" @click="play(music.current.card)">重新广播到{{ target }}</n-button>
        <n-button size="small" type="error" secondary :disabled="locked" @click="music.command('stop')">停止广播</n-button>
      </div>
      <div v-if="music.current.card.platform === 'SoundCloud'" class="line">
        <n-input-number v-model:value="position" :min="0" :max="86400" :precision="0" size="small" placeholder="跳转秒数" />
        <n-button size="small" :disabled="locked || position == null" @click="music.command('seek', undefined, position * 1000)">跳至该秒</n-button>
      </div>
    </section>
    <div class="line">
      <b>添加音乐</b>
      <n-button size="small" circle quaternary title="刷新广播和收藏" @click="music.refresh()"><n-icon :component="Refresh" /></n-button>
    </div>
    <small v-if="!music.channel">请先进入可播放的频道</small>
    <n-input v-model:value="music.raw" clearable :disabled="!music.channel" :loading="music.resolving"
      placeholder="粘贴音乐链接或完整分享文本" :maxlength="4096" />
    <small v-if="!music.preview && !music.error">网易云音乐、QQ 音乐、SoundCloud、Apple Music 等</small>
    <n-alert v-if="music.error" type="warning">{{ music.error }}</n-alert>
    <section v-if="music.preview" class="preview">
      <div class="line">
        <img v-if="music.preview.cover" :src="music.preview.cover" alt="" referrerpolicy="no-referrer" />
        <n-icon v-else size="28" :component="Music" />
        <div class="name">
          <a :href="music.preview.url" target="_blank" rel="noopener noreferrer">{{ music.preview.platform }} · 打开原站</a>
          <small>{{ !music.preview.embed ? '仅支持原站收听' : music.preview.platform === 'SoundCloud' ? '可同步暂停与跳转' : '部分设备需手动点播' }}</small>
        </div>
        <n-button size="small" quaternary @click="music.raw = ''; music.preview = undefined">取消</n-button>
      </div>
      <template v-if="music.preview.embed">
        <n-input v-model:value="music.preview.title" :maxlength="128" placeholder="歌曲名或场景别名" />
        <n-input v-model:value="music.preview.group" :maxlength="32" placeholder="收藏分组（可选）" />
        <iframe v-if="audition" :title="`仅自己试听：${music.preview.title}`" :height="music.preview.height"
          :src="playerURL(music.preview, true)" allow="autoplay; encrypted-media"
          sandbox="allow-scripts allow-same-origin allow-popups" referrerpolicy="no-referrer" />
        <div class="actions">
          <n-button size="small" :disabled="locked" @click="music.command('save', music.preview)">
            <template #icon><n-icon :component="Star" /></template>{{ isSaved ? '更新收藏' : '收藏' }}
          </n-button>
          <n-button size="small" @click="audition = !audition">{{ audition ? '结束试听' : '仅自己试听' }}</n-button>
          <n-button type="primary" size="small" :disabled="locked" @click="play(music.preview)">
            {{ music.current ? '切换' : '广播' }}到{{ target }}
          </n-button>
        </div>
      </template>
    </section>
    <div class="line">
      <b>世界收藏 · {{ favorites.length }}</b>
      <n-select v-if="groups.length" v-model:value="group" size="small" style="width: 145px"
        :options="['', ...groups].map(value => ({ label: value || '全部分组', value }))" />
    </div>
    <small v-if="!favorites.length">暂无收藏</small>
    <div v-for="(item, i) in visible" :key="item.url" class="line entry" draggable="true"
      @dragstart="dragURL = item.url" @dragend="dragURL = ''" @dragover.prevent @drop.prevent="drop(item)">
      <img v-if="item.cover" :src="item.cover" alt="" referrerpolicy="no-referrer" />
      <n-icon v-else :component="Music" size="20" />
      <div class="name"><b :title="item.title">{{ item.title }}</b><small>{{ item.group || item.platform }}</small></div>
      <n-button quaternary circle size="small" :disabled="locked" :title="`广播到${target}`" @click="play(item)"><n-icon :component="PlayerPlay" /></n-button>
      <n-button quaternary circle size="small" title="编辑收藏" @click="edit(item)"><n-icon :component="Pencil" /></n-button>
      <n-button quaternary circle size="small" title="上移" :disabled="locked || !i" @click="move(item, visible[i-1])"><n-icon :component="ChevronUp" /></n-button>
      <n-button quaternary circle size="small" title="下移" :disabled="locked || i === visible.length-1" @click="move(item, visible[i+1])"><n-icon :component="ChevronDown" /></n-button>
      <n-popconfirm @positive-click="music.command('remove', item)">
        <template #trigger><n-button quaternary circle size="small" title="删除收藏" :disabled="locked"><n-icon :component="Trash" /></n-button></template>
        从世界收藏中移除？
      </n-popconfirm>
    </div>
    <b v-if="music.snapshot?.recent?.length">最近广播</b>
    <div v-for="item in music.snapshot?.recent" :key="item.url" class="line entry">
      <img v-if="item.cover" :src="item.cover" alt="" referrerpolicy="no-referrer" />
      <n-icon v-else :component="Music" size="20" />
      <div class="name"><b :title="item.title">{{ item.title }}</b><small>{{ item.platform }}</small></div>
      <n-button quaternary circle size="small" title="编辑并收藏" @click="edit(item)"><n-icon :component="Star" /></n-button>
      <n-button quaternary circle size="small" :disabled="locked" :title="`广播到${target}`" @click="play(item)"><n-icon :component="PlayerPlay" /></n-button>
    </div>
  </div>
</template>

<style scoped>
.network-panel, section { display: grid; grid-template-columns: minmax(0, 1fr); gap: 10px; }
.network-panel { padding: 8px 0 24px; }
section { padding: 12px; border: 1px solid var(--sc-border-mute); border-radius: 8px; }
.broadcast { background: var(--audio-card-surface, var(--sc-bg-elevated)); }
.broadcast small { white-space: normal; }
.line, .actions { display: flex; align-items: center; gap: 6px; }
.line { justify-content: space-between; }
.actions { flex-wrap: wrap; }
.entry { gap: 2px; border-bottom: 1px solid var(--sc-border-mute); padding-bottom: 8px; }
.name { flex: 1; min-width: 0; margin-inline: 6px; }
.name b, small { display: block; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
small { color: var(--sc-text-secondary); font-size: 12px; }
strong { overflow-wrap: anywhere; font-size: 16px; }
a { color: inherit; }
img { width: 36px; height: 36px; border-radius: 4px; object-fit: cover; }
iframe { width: 100%; border: 0; }
@media (max-width: 400px) {
  .entry img, .entry > .n-icon { display: none; }
  .entry { gap: 0; }
}
</style>
