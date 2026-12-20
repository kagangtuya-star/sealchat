<script setup lang="ts">
import { ref, watch } from 'vue'
import { NButton, NTooltip, useMessage } from 'naive-ui'
import {
  getTheaterReplayOverview,
  setTheaterReplayRecording,
} from './replay-api'

const props = defineProps<{
  worldId: string
  channelId: string
}>()

const toast = useMessage()
const recording = ref(false)
const busy = ref(false)
let syncGen = 0

const refreshStatus = async () => {
  const wid = props.worldId.trim()
  const cid = props.channelId.trim()
  const gen = ++syncGen
  if (!wid || !cid) {
    recording.value = false
    return
  }
  try {
    const overview = await getTheaterReplayOverview(wid)
    if (gen !== syncGen) return
    recording.value = overview.recordingChannelIds.includes(cid)
  } catch {
    // Silent fallback when overview is temporarily unavailable.
  }
}

watch(() => [props.worldId, props.channelId], () => {
  void refreshStatus()
}, { immediate: true })

const toggle = async () => {
  const wid = props.worldId.trim()
  const cid = props.channelId.trim()
  if (!wid || !cid || busy.value) return
  busy.value = true
  const nextAction = recording.value ? 'stop' : 'start'
  try {
    const result = await setTheaterReplayRecording(wid, cid, nextAction)
    recording.value = result.recording
    toast.success(result.recording ? '已开始录制小剧场回访' : '已停止录制小剧场回访')
  } catch (err: unknown) {
    const resp = (err as { response?: { data?: { message?: string } } })?.response
    toast.error(resp?.data?.message || (nextAction === 'start' ? '开启录制失败' : '停止录制失败'))
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <n-tooltip trigger="hover">
    <template #trigger>
      <n-button
        class="theater-replay-rec-btn"
        :class="{ 'is-recording': recording }"
        quaternary
        size="small"
        :loading="busy"
        :aria-label="recording ? '停止录制小剧场回访' : '开始录制小剧场回访'"
        @click="toggle"
      >
        <span class="theater-replay-rec-dot" :class="{ 'is-recording': recording }" />
        <span class="theater-replay-rec-text">{{ recording ? '录影中' : '录制' }}</span>
      </n-button>
    </template>
    {{ recording ? '点击停止当前频道的小剧场回访录制' : '点击开始当前频道的小剧场回访录制' }}
  </n-tooltip>
</template>

<style scoped>
.theater-replay-rec-btn {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-size: 12px;
}

.theater-replay-rec-btn.is-recording {
  color: #ef4444;
}

.theater-replay-rec-dot {
  display: inline-block;
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: currentColor;
  opacity: 0.65;
  margin-right: 4px;
}

.theater-replay-rec-dot.is-recording {
  background: #ef4444;
  opacity: 1;
  box-shadow: 0 0 0 3px rgba(239, 68, 68, 0.25);
}
</style>
