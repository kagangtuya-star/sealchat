<template>
  <NetworkMusicReceiver :music="music" :volume="audio.masterVolume" @volume="audio.setMasterVolume" />
  <n-drawer
    :show="audio.drawerVisible"
    placement="right"
    :width="drawerWidth"
    :mask-closable="true"
    :close-on-esc="true"
    @update:show="audio.toggleDrawer"
    class="audio-drawer"
  >
    <n-drawer-content>
      <template #header>
        <div class="audio-drawer__title">
          <n-button v-if="isMobileLayout" size="tiny" quaternary @click="audio.toggleDrawer(false)">
            返回
          </n-button>
          <span>音频工作台</span>
        </div>
      </template>

      <template v-if="audio.ffmpegAvailable || audio.canManage">
        <div class="audio-drawer__header">
          <div>
            <p class="audio-drawer__subtitle">多音轨播放 / 素材管理</p>
            <div class="audio-drawer__modes">
              <n-tag size="small">{{ audio.worldPlaybackEnabled ? '世界模式' : '频道模式' }}</n-tag>
              <n-tooltip trigger="hover">
                <template #trigger>
                  <div class="audio-drawer__world-mode">
                    <span>世界模式</span>
                    <n-switch
                      size="small"
                      :value="audio.worldPlaybackEnabled"
                      :disabled="!audio.canManage"
                      @update:value="audio.setWorldPlaybackEnabled"
                    />
                  </div>
                </template>
                开启后，音频播放在同一世界内跨频道保持一致，切换频道不会中断。
              </n-tooltip>
            </div>
          </div>
          <div class="audio-drawer__actions">
            <n-button v-if="soundboard.available" size="small" secondary title="打开音效板：Pad 触发、叠加循环与场景切换" @click="soundboard.requestOpen()">音效板</n-button>
            <n-button quaternary size="small" @click="audio.ensureInitialized">刷新数据</n-button>
          </div>
        </div>

        <n-tabs type="segment" :value="audio.activeTab" @update:value="handleTabChange">
          <n-tab-pane name="player" tab="播放控制">
            <FFmpegMissingAlert v-if="!audio.ffmpegAvailable" />
            <div v-else class="audio-drawer__player">
              <TransportBar />
              <div class="audio-drawer__tracks">
                <TrackMixerCard v-for="track in tracks" :key="track.id" :track="track" />
              </div>
              <section v-if="audio.layerList.length" class="audio-drawer__layers" aria-label="叠加层">
                <header class="audio-drawer__layers-head">
                  <span>叠加层</span>
                  <span class="audio-drawer__layers-hint">音效板与试听声部，与音效板实时同步</span>
                </header>
                <SoundboardVoiceStrip />
              </section>
            </div>
          </n-tab-pane>
          <n-tab-pane v-if="audio.canManage" name="network" tab="网络音乐">
            <NetworkMusicPanel :music="music" />
          </n-tab-pane>
          <n-tab-pane v-if="audio.canManage && audio.ffmpegAvailable" name="playlist" tab="播放列表">
            <ScenePlaylist />
          </n-tab-pane>
          <n-tab-pane v-if="audio.canManage && audio.ffmpegAvailable" name="library" tab="素材库">
            <AudioAssetManager />
          </n-tab-pane>
        </n-tabs>

        <n-alert v-if="audio.error" type="error" class="audio-drawer__alert">{{ audio.error }}</n-alert>
      </template>
      <FFmpegMissingAlert v-else />
    </n-drawer-content>
  </n-drawer>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue';
import { useAudioStudioStore } from '@/stores/audioStudio';
import TransportBar from './TransportBar.vue';
import TrackMixerCard from './TrackMixerCard.vue';
import ScenePlaylist from './ScenePlaylist.vue';
import AudioAssetManager from './AudioAssetManager.vue';
import FFmpegMissingAlert from './FFmpegMissingAlert.vue';
import SoundboardVoiceStrip from '@/features/soundboard/SoundboardVoiceStrip.vue';
import { useSoundboardStore } from '@/features/soundboard/store';
import NetworkMusicPanel from './NetworkMusicPanel.vue';
import NetworkMusicReceiver from './NetworkMusicReceiver.vue';
import { useNetworkMusic } from './networkMusic';

const audio = useAudioStudioStore();
const soundboard = useSoundboardStore();
const music = useNetworkMusic();
type AudioTab = typeof audio.activeTab;
const tracks = computed(() => Object.values(audio.tracks || {}));
const viewportWidth = ref(typeof window === 'undefined' ? 0 : window.innerWidth);
const updateWidth = () => {
  if (typeof window === 'undefined') return;
  viewportWidth.value = window.innerWidth;
};
const drawerWidth = computed(() => {
  const preferred = audio.activeTab === 'player' ? 420 : audio.activeTab === 'network' ? 496 : audio.activeTab === 'library' ? 1440 : 960;
  if (!viewportWidth.value) return preferred;
  if (viewportWidth.value < 520 && audio.activeTab === 'network') return viewportWidth.value;
  const margin = audio.activeTab === 'library' ? 20 : 24;
  const maxAllow = Math.max(320, viewportWidth.value - margin);
  return Math.min(preferred, maxAllow);
});
const isMobileLayout = computed(() => viewportWidth.value > 0 && viewportWidth.value < 640);
const handleTabChange = (val: string | number) => {
  audio.selectTab((val as AudioTab) || 'player');
};

onMounted(() => {
  audio.ensureInitialized();
  updateWidth();
  window.addEventListener('resize', updateWidth);
});

onBeforeUnmount(() => {
  if (typeof window === 'undefined') return;
  window.removeEventListener('resize', updateWidth);
});
</script>

<style scoped lang="scss">
.audio-drawer :deep(.n-drawer-body) {
  background: var(--audio-panel-surface, var(--sc-bg-elevated));
  border-left: 1px solid var(--audio-panel-border, var(--sc-border-mute));
  box-shadow: var(--audio-panel-shadow, 0 20px 40px rgba(15, 23, 42, 0.08));
  color: var(--sc-text-primary);
}

.audio-drawer :deep(.n-drawer-body-content-wrapper) {
  background: transparent;
}

.audio-drawer__title {
  display: flex;
  align-items: center;
  gap: 0.5rem;
}

.audio-drawer__header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 0.75rem;
}

.audio-drawer__subtitle {
  margin: 0;
  font-size: 0.85rem;
  color: var(--sc-text-secondary);
}

.audio-drawer__modes {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  margin-top: 0.25rem;
}

.audio-drawer__world-mode {
  display: inline-flex;
  align-items: center;
  gap: 0.4rem;
  font-size: 0.78rem;
  color: var(--sc-text-secondary);
  cursor: help;
}

.audio-drawer__player {
  display: flex;
  flex-direction: column;
  gap: 1rem;
  padding: 0.5rem 0;
}

.audio-drawer__tracks {
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
}

.audio-drawer__alert {
  margin-top: 0.5rem;
}

.audio-drawer__actions {
  display: flex;
  align-items: center;
  gap: 0.25rem;
}

.audio-drawer__layers {
  display: flex;
  flex-direction: column;
  gap: 0.4rem;
}

.audio-drawer__layers-head {
  display: flex;
  align-items: baseline;
  gap: 0.5rem;
  font-size: 0.82rem;
  font-weight: 600;
}

.audio-drawer__layers-hint {
  font-size: 0.75rem;
  font-weight: 400;
  color: var(--sc-text-secondary);
}

@media (max-width: 720px) {
  .audio-drawer__header {
    flex-direction: column;
    align-items: stretch;
    gap: 0.75rem;
  }

  .audio-drawer__modes {
    flex-wrap: wrap;
  }
}
</style>

<!-- 非 scoped 样式用于自定义主题覆盖 -->
<style lang="scss">
:root[data-custom-theme='true'] .audio-drawer :deep(.n-drawer-body),
:root[data-custom-theme='true'] .audio-drawer.n-drawer .n-drawer-body {
  background: var(--sc-bg-elevated) !important;
  border-left-color: var(--sc-border-mute) !important;
  box-shadow: none !important;
}
</style>
