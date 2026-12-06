<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { NAlert, NButton, NSpin, NTag, useDialog, useMessage } from 'naive-ui'
import {
  deleteTheaterReplayArchive,
  getTheaterReplayOverview,
} from '@/views/theater/replay/replay-api'
import type { ReplayArchiveOverview } from '@/views/theater/replay/replay-engine'

const props = defineProps<{
  worldId: string
  canManage: boolean
}>()

const router = useRouter()
const dialog = useDialog()
const toast = useMessage()

const loading = ref(false)
const deleting = ref(false)
const error = ref('')
const overview = ref<ReplayArchiveOverview | null>(null)

const load = async () => {
  if (!props.worldId) return
  loading.value = true
  error.value = ''
  try {
    overview.value = await getTheaterReplayOverview(props.worldId)
  } catch (err: unknown) {
    const resp = (err as { response?: { data?: { message?: string } } })?.response
    error.value = resp?.data?.message || '读取回访档案状态失败'
  } finally {
    loading.value = false
  }
}

watch(() => props.worldId, () => { void load() }, { immediate: true })

const takeCount = computed(() => overview.value?.takes.length ?? 0)
const recordingCount = computed(() => overview.value?.recordingChannelIds.length ?? 0)

const openReplay = () => {
  void router.push({ name: 'theater-replay', params: { worldId: props.worldId } })
}

const confirmDeleteArchive = () => {
  dialog.error({
    title: '删除小剧场回访档案',
    content: '将永久删除该世界的所有回访分段与舞台日志，并释放回访占用的小剧场资源保留标记。频道原有消息不受影响。确认删除？',
    positiveText: '确认删除',
    negativeText: '取消',
    onPositiveClick: async () => {
      deleting.value = true
      try {
        await deleteTheaterReplayArchive(props.worldId)
        toast.success('回访档案已删除')
        await load()
      } catch (err: unknown) {
        const resp = (err as { response?: { data?: { message?: string } } })?.response
        toast.error(resp?.data?.message || '删除回访档案失败')
      } finally {
        deleting.value = false
      }
    },
  })
}
</script>

<template>
  <div class="replay-card">
    <p class="replay-card__desc">
      回访以频道录制分段为单位，按当前消息内容与顺序实时投影并同步还原录制期间的舞台变化。在各频道小剧场工具栏中可随时开启或停止录制。
    </p>
    <n-spin :show="loading">
      <n-alert v-if="error" type="error" :show-icon="false" class="replay-card__err">{{ error }}</n-alert>

      <div v-if="overview" class="replay-card__status">
        <div class="replay-card__stat-row">
          <span>档案状态</span>
          <n-tag size="small" :bordered="false" :type="overview.exists ? 'success' : 'default'">
            {{ overview.exists ? '已建档' : '未建档' }}
          </n-tag>
        </div>
        <div class="replay-card__stat-row">
          <span>已录制分段</span>
          <span>{{ takeCount }} 段</span>
        </div>
        <div class="replay-card__stat-row">
          <span>正在录制频道</span>
          <n-tag size="small" :bordered="false" :type="recordingCount > 0 ? 'error' : 'default'">
            {{ recordingCount > 0 ? `${recordingCount} 个频道录制中` : '无' }}
          </n-tag>
        </div>
      </div>

      <div class="replay-card__actions">
        <n-button type="primary" :disabled="!overview || takeCount === 0" @click="openReplay">
          进入小剧场回访
        </n-button>
        <n-button
          v-if="canManage && overview?.exists"
          type="error"
          secondary
          :loading="deleting"
          @click="confirmDeleteArchive"
        >
          删除回访档案
        </n-button>
      </div>
    </n-spin>
  </div>
</template>

<style scoped>
.replay-card {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.replay-card__desc {
  margin: 0;
  font-size: 13px;
  line-height: 1.6;
  color: var(--sc-text-secondary);
}

.replay-card__err {
  margin-bottom: 10px;
}

.replay-card__status {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 12px 14px;
  border-radius: 10px;
  border: 1px solid var(--sc-border-mute);
  background: color-mix(in srgb, var(--sc-text-primary) 3%, transparent);
}

.replay-card__stat-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: 13px;
}

.replay-card__actions {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
  margin-top: 12px;
}
</style>
