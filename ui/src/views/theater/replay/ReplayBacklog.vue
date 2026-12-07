<script setup lang="ts">
import { computed } from 'vue'
import { NButton, NDrawer, NDrawerContent, NEmpty, NTag } from 'naive-ui'
import RichTextContent from '@/components/rich-text/RichTextContent.vue'
import { extractVisibleText, type ReplayBeat } from './replay-engine'
import { replayMessageSpeakerName } from './replay-dialogue-adapter'

const props = defineProps<{
  show: boolean
  beats: ReplayBeat[]
  currentBeatIndex: number
  totalBeats: number
  loading: boolean
  error?: string | null
  attachmentResolver?: (src: string) => string
}>()

const emit = defineEmits<{
  'update:show': [value: boolean]
  jump: [beatIndex: number]
  loadMore: []
}>()

const visibleEntries = computed(() => (
  [...props.beats].sort((a, b) => a.index - b.index)
))

const stageSummary = (beat: ReplayBeat) => {
  const labels = new Set((beat.events || []).map((event) => (
    event.kind === 'audio' ? '音频变化' : event.kind === 'fx' ? '特效演出' : '场景或舞台变化'
  )))
  return [...labels].join('、') || '舞台演出'
}

const formatTime = (ms: number | undefined) => {
  if (!ms) return ''
  try {
    return new Date(ms).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' })
  } catch {
    return ''
  }
}

const handleSelect = (beatIndex: number) => {
  emit('jump', beatIndex)
  emit('update:show', false)
}
</script>

<template>
  <n-drawer
    :show="show"
    width="min(460px, 94vw)"
    placement="right"
    @click.stop
    @update:show="(v: boolean) => emit('update:show', v)"
  >
    <n-drawer-content title="回看列表" closable :native-scrollbar="false">
      <p class="replay-backlog-status">已加载 {{ visibleEntries.length }} / {{ totalBeats }} 拍，包含对白与舞台演出</p>
      <n-empty v-if="visibleEntries.length === 0" description="当前暂无已加载的节拍" />
      <div v-else class="replay-backlog-list">
        <button
          v-for="beat in visibleEntries"
          :key="beat.index"
          type="button"
          class="replay-backlog-item"
          :class="{ 'is-current': beat.index === currentBeatIndex }"
          @click="handleSelect(beat.index)"
        >
          <div class="replay-backlog-head">
            <span
              class="replay-backlog-speaker"
              :style="beat.message?.identity?.color ? { color: beat.message.identity.color } : undefined"
            >
              {{ beat.kind === 'stage' ? '舞台变化' : beat.message ? replayMessageSpeakerName(beat.message) : '消息' }}
            </span>
            <div class="replay-backlog-meta">
              <n-tag v-if="beat.index === currentBeatIndex" size="tiny" type="primary" :bordered="false">当前</n-tag>
              <span class="replay-backlog-index">第 {{ beat.index + 1 }} 拍</span>
              <span class="replay-backlog-time">{{ formatTime(beat.message?.createdAt ?? beat.message?.created_at) }}</span>
            </div>
          </div>
          <div class="replay-backlog-body">
            <RichTextContent
              v-if="beat.kind === 'message' && beat.message?.content"
              :content="beat.message.content"
              :attachment-resolver="props.attachmentResolver"
            />
            <span v-else>{{ beat.kind === 'stage' ? stageSummary(beat) : extractVisibleText(beat.message?.content) || '该消息暂无可显示内容' }}</span>
          </div>
        </button>
      </div>
      <p v-if="error" role="alert" class="replay-backlog-status">{{ error }}</p>
      <n-button v-if="visibleEntries.length < totalBeats" block :loading="loading" :disabled="loading" @click="emit('loadMore')">加载更多节拍</n-button>
    </n-drawer-content>
  </n-drawer>
</template>

<style scoped>
.replay-backlog-status {
  font-size: 12px;
  opacity: 0.7;
  margin: 0 0 12px;
}

.replay-backlog-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
  margin-bottom: 12px;
}

.replay-backlog-item {
  width: 100%;
  text-align: left;
  padding: 10px 12px;
  border-radius: 10px;
  border: 1px solid var(--sc-border-mute, rgba(148, 163, 184, 0.25));
  background: var(--sc-bg-elevated, rgba(255, 255, 255, 0.04));
  color: inherit;
  cursor: pointer;
  transition: border-color 0.15s ease, background-color 0.15s ease;
}

.replay-backlog-item:hover {
  border-color: var(--sc-primary, #3b82f6);
}

.replay-backlog-item.is-current {
  border-color: var(--sc-primary, #3b82f6);
  background: color-mix(in srgb, var(--sc-primary, #3b82f6) 10%, transparent);
}

.replay-backlog-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin-bottom: 4px;
}

.replay-backlog-speaker {
  font-weight: 600;
  font-size: 13px;
}

.replay-backlog-meta {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 11px;
  opacity: 0.7;
}

.replay-backlog-body {
  font-size: 13px;
  line-height: 1.5;
  pointer-events: none;
  word-break: break-word;
}
</style>
