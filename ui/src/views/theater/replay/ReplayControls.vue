<script setup lang="ts">
import { computed } from 'vue'
import { NButton, NIcon, NPopover, NSelect, NSlider, NTooltip } from 'naive-ui'
import {
  ArrowLeft,
  ChevronLeft,
  ChevronRight,
  Eye,
  EyeOff,
  Headphones,
  HeadphonesOff,
  History,
  List,
  PlayerPause,
  PlayerPlay,
  PlayerSkipForward,
  Volume,
  Volume3,
} from '@vicons/tabler'

const props = withDefaults(defineProps<{
  takeTitle: string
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
  exit: []
  prev: []
  next: []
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

const progressText = computed(() => {
  if (props.totalBeats <= 0) return '0 / 0 拍'
  return `第 ${Math.max(0, props.currentIndex + 1)} / ${props.totalBeats} 拍`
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

      <n-button quaternary size="small" class="replay-take-btn" @click="emit('openPicker')">
        <template #icon><n-icon><List /></n-icon></template>
        <span class="replay-take-label">{{ takeTitle || '选择频道与分段' }}</span>
      </n-button>

      <span class="replay-progress">{{ progressText }}</span>
    </div>

    <div class="replay-controls-group">
      <n-tooltip trigger="hover">
        <template #trigger>
          <n-button quaternary size="small" :disabled="loading || currentIndex <= 0" @click="emit('prev')">
            <template #icon><n-icon><ChevronLeft /></n-icon></template>
          </n-button>
        </template>
        上一拍 (←)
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
        下一拍 (空格 / 回车)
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
          <n-button quaternary size="small" @click="emit('openBacklog')">
            <template #icon><n-icon><History /></n-icon></template>
          </n-button>
        </template>
        回看列表 (B)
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
  top: 12px;
  left: 50%;
  transform: translateX(-50%);
  z-index: 60;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  max-width: calc(100vw - 24px);
  padding: 6px 12px;
  border-radius: 999px;
  background: rgba(15, 23, 42, 0.78);
  backdrop-filter: blur(12px);
  border: 1px solid rgba(255, 255, 255, 0.14);
  color: #f8fafc;
  box-shadow: 0 8px 24px rgba(0, 0, 0, 0.35);
}

.replay-controls-group {
  display: flex;
  align-items: center;
  gap: 4px;
  min-width: 0;
}

.replay-take-btn {
  max-width: 240px;
}

.replay-take-label {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.replay-progress {
  font-size: 12px;
  font-variant-numeric: tabular-nums;
  color: rgba(248, 250, 252, 0.76);
  padding: 0 6px;
  white-space: nowrap;
}

.replay-speed-select {
  width: 72px;
}

.replay-controls-bar :deep(.n-button) {
  color: #f8fafc;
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
</style>
