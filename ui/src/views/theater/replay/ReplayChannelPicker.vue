<script setup lang="ts">
import { ref } from 'vue'
import { NDrawer, NIcon } from 'naive-ui'
import { Movie, X } from '@vicons/tabler'
import type { ReplayTakeSummary } from './replay-engine'

defineProps<{
  show: boolean
  worldName: string
  takes: ReplayTakeSummary[]
  activeTakeId: string
}>()

const emit = defineEmits<{
  'update:show': [value: boolean]
  selectTake: [takeId: string]
}>()

const list = ref<HTMLElement>()
const locateTake = () => list.value?.querySelector('[aria-current="true"]')?.scrollIntoView({ block: 'center' })
const formatTime = (value: string) => new Date(value).toLocaleString([], {
  month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit',
})

const pick = (takeId: string) => {
  emit('selectTake', takeId)
  emit('update:show', false)
}
</script>

<template>
  <n-drawer
    :show="show" width="min(350px, 94vw)" placement="left"
    style="background: transparent"
    @after-enter="locateTake"
    @update:show="emit('update:show', $event)"
  >
    <div class="replay-panel" @click.stop>
      <header>
        <n-icon size="19" color="var(--accent)"><Movie /></n-icon>
        <div>
          <h2>切换录制</h2>
          <small :title="worldName">{{ worldName }}</small>
        </div>
        <button class="icon-button" aria-label="关闭录制列表" title="关闭" @click="emit('update:show', false)">
          <n-icon><X /></n-icon>
        </button>
      </header>
      <div ref="list" class="replay-scroll">
        <button
          v-for="take in takes" :key="take.id"
          class="recording" :aria-current="take.id === activeTakeId"
          @click="pick(take.id)"
        >
          <strong>{{ take.channelName }}</strong>
          <span v-if="take.status === 'recording'" class="live">录制中</span>
          <small>{{ formatTime(take.startedAt) }}<template v-if="take.stoppedAt"> 至 {{ formatTime(take.stoppedAt) }}</template></small>
        </button>
      </div>
    </div>
  </n-drawer>
</template>

<style scoped src="./replay-panel.css"></style>
<style scoped>
.replay-scroll { padding-inline: 10px; }
.replay-panel .recording {
  width: 100%;
  padding: 9px 8px 9px 24px;
  overflow-wrap: anywhere;
  text-align: left;
  border-bottom: 1px solid var(--line);
}
.recording small {
  display: block;
  margin-top: 4px;
  color: var(--muted);
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}
[aria-current="true"] strong { color: var(--accent); }
.live { margin-left: 10px; font-size: 12px; color: #ffa7ad; }
</style>
