<script setup lang="ts">
import { computed } from 'vue'
import { NIcon, NSlider } from 'naive-ui'
import { Headphones, PlayerStop } from '@vicons/tabler'
import { DEFAULT_TRACK_TYPES, useAudioStudioStore, type TrackRuntime } from '@/stores/audioStudio'
import { isTrackPlaybackActive } from '@/stores/audioPlaybackState'
import { useSoundboardStore } from './store'
import { useLayerProgress } from './useLayerProgress'

// 当前真实发声的声部列表：音效板窗口底部与音频工作台播放页共用。
// 数据全部来自 audioStudio（基础三轨 + 叠加层），因此任何一端的操作都会立即反映到另一端，
// 包括其他 GM 触发的层与本机试听层。

const props = withDefaults(defineProps<{ showBase?: boolean; dense?: boolean }>(), { showBase: false, dense: false })

const audio = useAudioStudioStore()
const board = useSoundboardStore()
const baseLabels: Record<string, string> = { music: '工作台·音乐', ambience: '工作台·环境', sfx: '工作台·音效' }

const layerActive = (track: TrackRuntime) => track.playRequested || track.status === 'loading'
const layers = computed(() => audio.layerList.filter(layerActive))
const baseTracks = computed(() => (props.showBase
  ? DEFAULT_TRACK_TYPES.map((type) => audio.tracks[type]).filter((track) => track.assetId && isTrackPlaybackActive(track))
  : []))
const activeKeys = computed(() => layers.value.map((track) => track.key))
const progress = useLayerProgress(activeKeys)

const rows = computed(() => [
  ...baseTracks.value.map((track) => ({
    key: track.key,
    track,
    base: true,
    name: track.asset?.name || '未命名',
    tag: baseLabels[track.type] || track.type,
    color: '',
    cue: false,
  })),
  ...layers.value.map((track) => {
    const info = board.describeLayer(track)
    return {
      key: track.key,
      track,
      base: false,
      name: info.name,
      tag: info.cue ? '试听' : track.loopEnabled ? 'LOOP' : '1-SHOT',
      color: info.color,
      cue: info.cue,
    }
  }),
])

const canControl = (row: { base: boolean; cue: boolean }) => row.cue || audio.canManage

function stop(row: { key: string; base: boolean }) {
  if (row.base) audio.pauseTrack(row.key as typeof DEFAULT_TRACK_TYPES[number])
  else audio.stopLayer(row.key)
}

function setVolume(row: { key: string; base: boolean }, value: number) {
  if (row.base) audio.setTrackVolume(row.key as typeof DEFAULT_TRACK_TYPES[number], value)
  else audio.setLayerVolume(row.key, value)
}
</script>

<template>
  <div class="sb-voices" :class="{ 'is-dense': dense }" data-sc-soundboard-part="voices">
    <div v-if="!rows.length" class="sb-voices__empty">没有正在播放的声部</div>
    <div
      v-for="row in rows"
      :key="row.key"
      class="sb-voice"
      :class="{ 'is-cue': row.cue, 'is-base': row.base, 'is-blocked': row.track.autoplayBlocked }"
      :style="row.color ? { '--voice': row.color } : undefined"
      :title="row.track.autoplayBlocked ? '浏览器阻止了自动播放，点击页面任意位置恢复' : row.name"
    >
      <span class="sb-voice__bar" />
      <span class="sb-voice__main">
        <span class="sb-voice__line">
          <NIcon v-if="row.cue" :size="11" class="sb-voice__cue"><Headphones /></NIcon>
          <span class="sb-voice__tag">{{ row.tag }}</span>
          <span class="sb-voice__name">{{ row.name }}</span>
        </span>
        <span class="sb-voice__line">
          <NSlider
            class="sb-voice__fader"
            :value="row.track.volume"
            :min="0"
            :max="1"
            :step="0.01"
            :tooltip="false"
            :disabled="!canControl(row)"
            :aria-label="`${row.name} 音量`"
            @update:value="(value: number) => setVolume(row, value)"
          />
          <span class="sb-voice__vol">{{ Math.round(row.track.volume * 100) }}</span>
        </span>
      </span>
      <button type="button" class="sb-voice__stop" :disabled="!canControl(row)" :aria-label="`停止 ${row.name}`" title="停止" @click="stop(row)">
        <NIcon :size="14"><PlayerStop /></NIcon>
      </button>
      <span v-if="!row.base" class="sb-voice__progress" :style="{ transform: `scaleX(${progress[row.key] || 0})` }" />
    </div>
  </div>
</template>

<style scoped>
.sb-voices {
  --voice: var(--sc-text-secondary);
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(176px, 1fr));
  gap: 4px;
}

.sb-voices__empty {
  grid-column: 1 / -1;
  padding: 6px 2px;
  font-size: 12px;
  color: var(--sc-text-secondary);
}

.sb-voice {
  position: relative;
  display: flex;
  align-items: stretch;
  gap: 6px;
  min-width: 0;
  padding: 4px 4px 6px 0;
  overflow: hidden;
  border: 1px solid var(--sc-border-mute);
  border-radius: var(--sb-radius, 3px);
  background: var(--sc-bg-elevated);
}

.sb-voice.is-base {
  --voice: var(--primary-color, var(--sc-text-secondary));
}

.sb-voice.is-cue {
  border-style: dashed;
}

.sb-voice__bar {
  width: 3px;
  flex: none;
  background: var(--voice);
}

.sb-voice__main {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.sb-voice__line {
  display: flex;
  align-items: center;
  gap: 5px;
  min-width: 0;
}

.sb-voice__tag,
.sb-voice__vol {
  flex: none;
  font-family: var(--sc-code-font, ui-monospace, monospace);
  font-size: 9.5px;
  letter-spacing: 0.04em;
  color: var(--sc-text-secondary);
  font-variant-numeric: tabular-nums;
}

.sb-voice__vol {
  width: 22px;
  text-align: right;
}

.sb-voice__cue {
  color: var(--sb-cue, var(--sc-text-secondary));
}

.sb-voice__name {
  display: -webkit-box;
  min-width: 0;
  overflow: hidden;
  font-size: 12px;
  font-weight: 600;
  overflow-wrap: anywhere;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 1;
}

.sb-voice__fader {
  flex: 1;
  min-width: 0;
  --n-rail-height: 3px;
  --n-handle-size: 11px;
}

.sb-voice__stop {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 26px;
  flex: none;
  padding: 0;
  border: 1px solid var(--sc-border-mute);
  border-radius: 2px;
  background: transparent;
  color: var(--sc-text-primary);
  cursor: pointer;
}

.sb-voice__stop:hover:not(:disabled) {
  border-color: var(--sb-danger, #d9493f);
  color: var(--sb-danger, #d9493f);
}

.sb-voice__stop:disabled {
  opacity: 0.4;
  cursor: default;
}

.sb-voice__progress {
  position: absolute;
  left: 0;
  right: 0;
  bottom: 0;
  height: 2px;
  background: var(--voice);
  transform-origin: left center;
  opacity: 0.85;
}

.sb-voice.is-blocked .sb-voice__name {
  color: var(--sc-text-secondary);
}

.sb-voices.is-dense {
  grid-template-columns: repeat(auto-fill, minmax(150px, 1fr));
}
</style>
