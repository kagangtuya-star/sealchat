<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { NButton, NIcon, NPopover, NSelect, NSlider, NTooltip } from 'naive-ui'
import {
  ArrowLeft,
  ChevronLeft,
  ChevronRight,
  Eye,
  EyeOff,
  Focus,
  Headphones,
  HeadphonesOff,
  History,
  Movie,
  PlayerPause,
  PlayerPlay,
  PlayerSkipForward,
  Volume,
  Volume3,
} from '@vicons/tabler'

const props = withDefaults(defineProps<{
  takeTitle: string
  zoom: number
  canSwitchTake: boolean
  currentIndex: number
  totalBeats: number
  autoplay: boolean
  fastForward: boolean
  speed: number
  ttsMuted: boolean
  audioMuted?: boolean
  audioPaused?: boolean
  audioVolume?: number
  hasAudio?: boolean
  uiHidden: boolean
  loading: boolean
  showExit?: boolean
}>(), {
  showExit: true,
})

const emit = defineEmits<{
  zoom: [factor: number]
  fit: []
  exit: []
  prev: []
  next: []
  seek: [index: number]
  scrubbing: [active: boolean]
  toggleAutoplay: []
  toggleFastForward: []
  changeSpeed: [speed: number]
  toggleTtsMute: []
  toggleAudioMute: []
  toggleAudioPause: []
  changeAudioVolume: [volume: number]
  toggleHideUi: []
  openBacklog: []
  openPicker: []
}>()

const speedOptions = [
  { label: '0.5×', value: 0.5 },
  { label: '1×', value: 1 },
  { label: '1.5×', value: 1.5 },
  { label: '2×', value: 2 },
]

const preview = ref<number>()
const zoomOpen = ref(false)
watch(() => props.uiHidden, () => { zoomOpen.value = false })
const progressText = computed(() => {
  if (props.totalBeats <= 0) return '0 / 0 拍'
  return `第 ${Math.max(0, (preview.value ?? props.currentIndex) + 1)} / ${props.totalBeats} 拍`
})

const audioVolumePercent = computed(() => Math.round(Math.max(0, Math.min(1, props.audioVolume ?? 1)) * 100))
</script>

<template>
  <div v-if="uiHidden" class="replay-restore-ui">
    <n-tooltip trigger="hover">
      <template #trigger>
        <n-button circle size="small" secondary @click.stop="emit('toggleHideUi')">
          <template #icon><n-icon><Eye /></n-icon></template>
        </n-button>
      </template>
      显示控制栏 (H)
    </n-tooltip>
  </div>

  <div v-else class="replay-controls-bar" @click.stop>
    <div class="replay-controls-group">
      <n-tooltip v-if="showExit" trigger="hover">
        <template #trigger>
          <n-button quaternary size="small" @click="emit('exit')">
            <template #icon><n-icon><ArrowLeft /></n-icon></template>
          </n-button>
        </template>
        退出回访
      </n-tooltip>

      <n-button v-if="canSwitchTake" quaternary size="small" class="replay-take-btn" aria-label="切换录制" :title="`切换录制 · ${takeTitle}`" @click="emit('openPicker')">
        <template #icon><n-icon><Movie /></n-icon></template>
        <span class="replay-take-label">{{ takeTitle }}</span>
      </n-button>
      <span v-else class="replay-take-label" :title="takeTitle">{{ takeTitle }}</span>
      <n-popover v-model:show="zoomOpen" trigger="click" placement="bottom">
        <template #trigger>
          <n-button quaternary size="small" aria-label="舞台缩放" title="舞台缩放"
            :aria-expanded="zoomOpen" @keydown.esc.stop="zoomOpen = false">
            <template #icon><n-icon><Focus /></n-icon></template>
          </n-button>
        </template>
        <div class="replay-zoom-actions" role="group" aria-label="舞台缩放" @click.stop @keydown.esc.stop="zoomOpen = false">
          <n-button size="small" quaternary aria-label="缩小舞台" @click="emit('zoom', 1 / 1.2)">−</n-button>
          <span>{{ Math.round(zoom * 100) }}%</span>
          <n-button size="small" quaternary aria-label="放大舞台" @click="emit('zoom', 1.2)">+</n-button>
          <n-button size="small" quaternary aria-label="适应舞台大小" @click="emit('fit')">适应</n-button>
        </div>
      </n-popover>
    </div>

    <div class="replay-controls-group">
      <n-tooltip trigger="hover">
        <template #trigger>
          <n-button quaternary size="small" :disabled="loading || currentIndex <= 0" @click="emit('prev')">
            <template #icon><n-icon><ChevronLeft /></n-icon></template>
          </n-button>
        </template>
        上一条 (←)
      </n-tooltip>

      <n-tooltip trigger="hover">
        <template #trigger>
          <n-button
            :type="autoplay && !fastForward ? 'primary' : 'default'"
            :quaternary="!(autoplay && !fastForward)"
            size="small"
            :disabled="loading || totalBeats <= 0"
            @click="emit('toggleAutoplay')"
          >
            <template #icon><n-icon><component :is="autoplay && !fastForward ? PlayerPause : PlayerPlay" /></n-icon></template>
          </n-button>
        </template>
        {{ autoplay && !fastForward ? '暂停自动播放' : '自动播放' }}
      </n-tooltip>

      <n-tooltip trigger="hover">
        <template #trigger>
          <n-button
            :type="fastForward ? 'warning' : 'default'"
            :quaternary="!fastForward"
            size="small"
            :disabled="loading || totalBeats <= 0"
            @click="emit('toggleFastForward')"
          >
            <template #icon><n-icon><PlayerSkipForward /></n-icon></template>
          </n-button>
        </template>
        快进
      </n-tooltip>

      <n-tooltip trigger="hover">
        <template #trigger>
          <n-button quaternary size="small" :disabled="loading || totalBeats <= 0" @click="emit('next')">
            <template #icon><n-icon><ChevronRight /></n-icon></template>
          </n-button>
        </template>
        下一条 (空格 / 回车)
      </n-tooltip>

      <n-select
        class="replay-speed-select"
        size="tiny"
        :value="speed"
        :options="speedOptions"
        :consistent-menu-width="false"
        @update:value="(v: number) => emit('changeSpeed', v)"
      />

      <n-popover trigger="hover" placement="bottom">
        <template #trigger>
          <n-button
            quaternary
            size="small"
            :type="audioPaused ? 'warning' : 'default'"
            @click="emit('toggleAudioMute')"
          >
            <template #icon><n-icon><component :is="audioMuted ? HeadphonesOff : Headphones" /></n-icon></template>
          </n-button>
        </template>
        <div class="replay-audio-popover" @click.stop>
          <div class="replay-audio-popover-row">
            <span class="replay-audio-popover-label">音轨音量</span>
            <span class="replay-audio-popover-val">{{ audioMuted ? '静音' : `${audioVolumePercent}%` }}</span>
          </div>
          <n-slider
            :value="audioVolumePercent"
            :min="0"
            :max="100"
            :step="5"
            @update:value="(v: number) => emit('changeAudioVolume', v / 100)"
          />
          <div class="replay-audio-popover-actions">
            <n-button size="tiny" secondary @click="emit('toggleAudioMute')">
              {{ audioMuted ? '取消静音' : '静音' }}
            </n-button>
            <n-button size="tiny" secondary :disabled="!hasAudio" @click="emit('toggleAudioPause')">
              {{ audioPaused ? '继续音轨' : '暂停音轨' }}
            </n-button>
          </div>
        </div>
      </n-popover>

      <n-tooltip trigger="hover">
        <template #trigger>
          <n-button quaternary size="small" @click="emit('toggleTtsMute')">
            <template #icon><n-icon><component :is="ttsMuted ? Volume3 : Volume" /></n-icon></template>
          </n-button>
        </template>
        {{ ttsMuted ? '开启语音' : '静音语音' }}
      </n-tooltip>

      <n-tooltip trigger="hover">
        <template #trigger>
          <n-button quaternary size="small" aria-label="对话记录" @click="emit('openBacklog')">
            <template #icon><n-icon><History /></n-icon></template>
            <span class="history-label">记录</span>
          </n-button>
        </template>
        对话记录 (B)
      </n-tooltip>

      <n-tooltip trigger="hover">
        <template #trigger>
          <n-button quaternary size="small" @click="emit('toggleHideUi')">
            <template #icon><n-icon><EyeOff /></n-icon></template>
          </n-button>
        </template>
        隐藏界面 (H)
      </n-tooltip>
    </div>
    <output v-if="preview !== undefined" class="progress-preview">{{ progressText }}</output>
    <input class="progress-track" type="range" aria-label="播放进度" :aria-valuetext="progressText"
      :min="0" :max="Math.max(0, totalBeats - 1)" :disabled="totalBeats < 2 || loading"
      :value="preview ?? currentIndex"
      @input="preview = ($event.target as HTMLInputElement).valueAsNumber"
      @pointerdown="emit('scrubbing', true)"
      @pointerup="emit('scrubbing', false)"
      @lostpointercapture="preview = undefined; emit('scrubbing', false)"
      @pointercancel="preview = undefined; emit('scrubbing', false)"
      @change="emit('seek', ($event.target as HTMLInputElement).valueAsNumber); preview = undefined" />
  </div>
</template>

<style scoped>
.replay-restore-ui {
  position: fixed;
  top: 14px;
  right: 14px;
  z-index: 60;
}

.replay-controls-bar {
  position: fixed;
  inset: 0 0 auto;
  z-index: 60;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: max(5px, env(safe-area-inset-top)) max(14px, env(safe-area-inset-right)) 6px max(14px, env(safe-area-inset-left));
  background: rgb(21 18 22 / 84%);
  backdrop-filter: blur(8px);
  cursor: default;
  color: #f3d99d;
}

.progress-track {
  position: absolute;
  inset: auto 0 -9px;
  width: 100%;
  height: 14px;
  margin: 0;
  accent-color: #ebce8d;
  cursor: pointer;
  touch-action: none;
}
.progress-preview {
  position: absolute;
  top: calc(100% + 10px);
  left: 50%;
  transform: translateX(-50%);
  padding: 3px 8px;
  background: rgb(21 18 22 / 90%);
  pointer-events: none;
}

.replay-controls-group {
  display: flex;
  align-items: center;
  gap: 4px;
  min-width: 0;
}

.replay-controls-group:nth-child(2) { flex: none; }
.replay-controls-group .replay-take-btn {
  min-width: 0;
  flex-shrink: 1;
  font-size: 15px;
}
.replay-take-btn :deep(.n-button__content) { min-width: 0; }

.replay-take-label {
  color: #f3d99d;
  font: 600 15px "Songti SC", "SimSun", serif;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.replay-speed-select {
  width: 72px;
}

.replay-controls-bar :deep(.n-button) {
  color: #fff6e2;
}

.replay-zoom-actions {
  display: flex;
  align-items: center;
  gap: 4px;
}

.replay-zoom-actions span {
  min-width: 6ch;
  text-align: center;
  font-variant-numeric: tabular-nums;
}

.replay-audio-popover {
  width: 176px;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.replay-audio-popover-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: 12px;
}

.replay-audio-popover-val {
  font-variant-numeric: tabular-nums;
  opacity: 0.78;
}

.replay-audio-popover-actions {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
}

@media (max-width: 800px) {
  .replay-controls-bar {
    flex-direction: column;
    gap: 4px;
    padding: max(5px, env(safe-area-inset-top)) 8px 7px;
  }
  .replay-controls-group { width: 100%; gap: 0; }
  .replay-controls-group:nth-child(2) { justify-content: space-between; max-width: 480px; }
  .history-label { display: none; }
  .replay-controls-group :deep(.n-button:not(.replay-take-btn)) {
    width: 32px;
    padding: 0;
  }
  .replay-controls-group :deep([aria-label="对话记录"] .n-button__icon) { margin: 0; }
  .replay-speed-select { width: 60px; }
}

@media (max-width: 340px) {
  .replay-controls-group :deep(.n-button:not(.replay-take-btn)) { width: 29px; }
}
</style>
