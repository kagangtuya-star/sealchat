<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { NDrawer, NIcon } from 'naive-ui'
import { Book, Focus2, Movie, Search, Volume, X } from '@vicons/tabler'
import RichTextContent from '@/components/rich-text/RichTextContent.vue'
import { extractVisibleText, type ReplayBeat } from './replay-engine'
import { hasReplayVoice, replayMessageSpeakerName } from './replay-dialogue-adapter'

const props = defineProps<{
  show: boolean
  takeTitle: string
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

const filters = { all: '全部', message: '对白', stage: '演出' }
const filter = ref<keyof typeof filters>('all')
const query = ref('')
const list = ref<HTMLElement>()

const stageSummary = (beat: ReplayBeat) => {
  const labels = new Set((beat.events || []).map((event) => (
    event.kind === 'audio' ? '音频变化' : event.kind === 'fx' ? '特效演出' : '场景或舞台变化'
  )))
  return [...labels].join('、') || '舞台演出'
}

const entries = computed(() => [...props.beats].sort((a, b) => a.index - b.index).map(beat => {
  const speaker = beat.kind === 'stage' ? '舞台' : beat.message ? replayMessageSpeakerName(beat.message) : '消息'
  const text = beat.kind === 'stage' ? stageSummary(beat) : extractVisibleText(beat.message?.content)
  const ms = beat.message?.createdAt ?? beat.message?.created_at
  const time = ms ? new Date(ms).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' }) : ''
  return { beat, speaker, text, time, search: `${speaker} ${text}`.toLowerCase() }
}))

const visibleEntries = computed(() => {
  const keyword = query.value.trim().toLowerCase()
  return entries.value.filter(({ beat, search }) =>
    (filter.value === 'all' || beat.kind === filter.value) && search.includes(keyword))
})

watch([query, filter], () => list.value?.scrollTo(0, 0))
watch(() => props.show, show => {
  if (show) {
    query.value = ''
    filter.value = 'all'
  }
})

const locateCurrent = async () => {
  query.value = ''
  filter.value = 'all'
  await nextTick()
  list.value?.querySelector('[aria-current="true"]')?.scrollIntoView({ block: 'center' })
}

const handleSelect = (beatIndex: number) => {
  emit('jump', beatIndex)
  emit('update:show', false)
}
</script>

<template>
  <n-drawer
    :show="show" placement="bottom" height="100%" show-mask="transparent"
    style="background: transparent"
    @after-enter="locateCurrent"
    @update:show="emit('update:show', $event)"
  >
    <div class="replay-panel backlog" @click.stop>
      <header>
        <n-icon size="19" color="var(--accent)"><Book /></n-icon>
        <div>
          <h2>对话记录</h2>
          <small :title="takeTitle">{{ takeTitle }}</small>
        </div>
        <button class="icon-button" title="关闭" aria-label="关闭对话记录" @click="emit('update:show', false)">
          <n-icon><X /></n-icon>
        </button>
      </header>

      <div ref="list" class="replay-scroll">
        <button
          v-for="{ beat, speaker, text, time } in visibleEntries" :key="beat.index"
          class="entry" :class="{ stage: beat.kind === 'stage' }"
          :aria-current="beat.index === currentBeatIndex"
          :title="time || undefined"
          @click="handleSelect(beat.index)"
        >
          <span class="speaker">
            <n-icon v-if="beat.kind === 'stage'"><Movie /></n-icon>
            {{ speaker }}
          </span>
          <div class="line">
            <RichTextContent
              v-if="beat.kind === 'message' && beat.message?.content"
              :content="beat.message.content"
              :attachment-resolver="props.attachmentResolver"
            />
            <span v-else>{{ text || '该消息暂无可显示内容' }}</span>
          </div>
          <span v-if="beat.kind === 'message' && hasReplayVoice(beat.message)" class="voice" title="有语音" role="img" aria-label="有语音">
            <n-icon size="17"><Volume /></n-icon>
          </span>
        </button>
        <p v-if="!visibleEntries.length && !loading && !error">
          {{ beats.length ? '已加载的记录中没有匹配项' : '暂无对话记录' }}
        </p>
        <p v-if="error" role="alert">{{ error }}</p>
        <button v-if="beats.length < totalBeats" class="more" :disabled="loading" @click="emit('loadMore')">
          {{ loading ? '加载中…' : '加载更多记录' }}
        </button>
      </div>

      <footer>
        <label>
          <n-icon size="18"><Search /></n-icon>
          <input v-model="query" type="search" aria-label="搜索已加载记录" placeholder="搜索角色、台词或演出" />
        </label>
        <div class="filters">
          <button v-for="(name, key) in filters" :key="key" :aria-pressed="filter === key" @click="filter = key">
            {{ name }}
          </button>
        </div>
        <button class="icon-button" aria-label="回到当前位置" title="回到当前位置" @click="locateCurrent">
          <n-icon><Focus2 /></n-icon>
        </button>
      </footer>
    </div>
  </n-drawer>
</template>

<style scoped src="./replay-panel.css"></style>
<style scoped>
.backlog {
  background: rgb(15 12 16 / 79%);
  backdrop-filter: blur(3px);
}
.backlog header, .replay-scroll {
  margin-inline: max(6px, (100% - 1040px) / 2);
}
.replay-scroll { padding-block: 8px; text-align: center; }
.backlog .entry {
  display: grid;
  width: 100%;
  grid-template-columns: 15% minmax(0, 1fr) 20px;
  gap: 16px;
  align-items: baseline;
  padding: 7px 14px 7px 25px;
  font-size: 16px;
  line-height: 1.6;
  text-align: left;
  overflow-wrap: anywhere;
}
.speaker {
  text-align: right;
  font: 600 15px/1.6 var(--title);
  color: var(--accent);
}
.line {
  pointer-events: none;
  overflow: hidden;
  padding-left: 16px;
  border-left: 1px solid var(--line);
}
.line :deep(img) { max-width: 100%; max-height: 36vh; object-fit: contain; }
.voice { display: flex; align-self: center; color: var(--accent); }
.backlog .stage, .stage .speaker { color: var(--muted); font-size: 14px; }
.stage .speaker { font-weight: 400; }
.backlog .more { padding: 12px 24px; color: var(--accent); }
footer, label, .filters { display: flex; align-items: center; }
footer {
  align-self: center;
  margin: 6px 0 max(10px, env(safe-area-inset-bottom));
  padding: 2px 6px;
  max-width: calc(100% - 24px);
  box-sizing: border-box;
  border: 3px double #ccb17b88;
  gap: 6px;
  background: #191519ed;
  box-shadow: 0 6px 24px #0004;
}
label { min-width: 0; padding-left: 8px; gap: 8px; }
label:focus-within { color: var(--accent); }
input {
  width: 210px;
  min-width: 0;
  background: none;
  border: 0;
  outline: none;
  color: white;
  color-scheme: dark;
  font: inherit;
}
input::placeholder { color: var(--muted); }
.filters { border-inline: 1px solid var(--line); padding-inline: 8px; }
.filters button { white-space: nowrap; padding: 5px 12px; }
.filters [aria-pressed="true"] { color: var(--accent); box-shadow: inset 0 -1px var(--accent); }
@media (max-width: 640px) {
  .backlog .entry { grid-template-columns: 24% minmax(0, 1fr) 17px; gap: 7px; padding: 8px 4px 8px 22px; font-size: 15px; }
  .speaker { font-size: 14px; }
  .line { padding-left: 8px; }
  footer { width: 100%; max-width: calc(100% - 12px); gap: 2px; }
  label { flex: 1; gap: 3px; padding-left: 2px; }
  input { flex: 1; font-size: 16px; }
  .filters { padding: 0 2px; }
  .filters button { padding: 6px 5px; font-size: 13px; }
}
</style>
