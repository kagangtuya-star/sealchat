<script setup lang="ts">
import { NDrawer, NDrawerContent, NEmpty, NTag } from 'naive-ui'
import type { ReplayChannelTakes } from './replay-engine'

defineProps<{
  show: boolean
  channels: ReplayChannelTakes[]
  activeTakeId: string
}>()

const emit = defineEmits<{
  'update:show': [value: boolean]
  selectTake: [takeId: string]
}>()

const formatDateTime = (raw: string | null | undefined) => {
  if (!raw) return '录制中'
  try {
    return new Date(raw).toLocaleString([], {
      month: '2-digit',
      day: '2-digit',
      hour: '2-digit',
      minute: '2-digit',
    })
  } catch {
    return raw
  }
}

const pick = (takeId: string) => {
  emit('selectTake', takeId)
  emit('update:show', false)
}
</script>

<template>
  <n-drawer
    :show="show"
    width="min(420px, 92vw)"
    placement="left"
    @update:show="(v: boolean) => emit('update:show', v)"
  >
    <n-drawer-content title="选择频道与分段" closable :native-scrollbar="false">
      <n-empty v-if="channels.length === 0" description="该世界尚无回访录制分段" />
      <div v-else class="replay-picker-channels">
        <section v-for="(ch, chIdx) in channels" :key="ch.channelId || `${ch.channelName}-${chIdx}`" class="replay-picker-channel">
          <header class="replay-picker-channel-head">
            <span class="replay-picker-channel-name"># {{ ch.channelName }}</span>
            <n-tag v-if="ch.isRecording" size="tiny" type="error" :bordered="false">录制中</n-tag>
          </header>
          <div class="replay-picker-takes">
            <button
              v-for="(take, idx) in ch.takes"
              :key="take.id"
              type="button"
              class="replay-picker-take"
              :class="{ 'is-active': take.id === activeTakeId }"
              @click="pick(take.id)"
            >
              <div class="replay-picker-take-title">
                <span>分段 {{ idx + 1 }}</span>
                <n-tag
                  size="tiny"
                  :type="take.status === 'recording' ? 'error' : 'default'"
                  :bordered="false"
                >
                  {{ take.status === 'recording' ? '录制中' : '已结束' }}
                </n-tag>
              </div>
              <div class="replay-picker-take-time">
                {{ formatDateTime(take.startedAt) }} — {{ formatDateTime(take.stoppedAt) }}
              </div>
            </button>
          </div>
        </section>
      </div>
    </n-drawer-content>
  </n-drawer>
</template>

<style scoped>
.replay-picker-channels {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.replay-picker-channel-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 8px;
}

.replay-picker-channel-name {
  font-weight: 600;
  font-size: 14px;
}

.replay-picker-takes {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.replay-picker-take {
  width: 100%;
  text-align: left;
  padding: 10px 12px;
  border-radius: 8px;
  border: 1px solid var(--sc-border-mute, rgba(148, 163, 184, 0.25));
  background: transparent;
  color: inherit;
  cursor: pointer;
}

.replay-picker-take:hover,
.replay-picker-take.is-active {
  border-color: var(--sc-primary, #3b82f6);
  background: color-mix(in srgb, var(--sc-primary, #3b82f6) 10%, transparent);
}

.replay-picker-take-title {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: 13px;
  font-weight: 500;
}

.replay-picker-take-time {
  margin-top: 4px;
  font-size: 11px;
  opacity: 0.72;
}
</style>
