<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { NAlert, NButton, NInput, NSpin, NSwitch, NTag, useDialog, useMessage } from 'naive-ui'
import { copyTextWithResult } from '@/utils/clipboard'
import {
  deleteTheaterReplayArchive,
  getTheaterReplayOverview,
  updateTheaterReplayShare,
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
const shareSaving = ref(false)
const error = ref('')
const overview = ref<ReplayArchiveOverview | null>(null)
const slugInput = ref('')

const SHARE_SLUG_PATTERN = /^[A-Za-z0-9][A-Za-z0-9_-]{3,63}$/

const load = async () => {
  if (!props.worldId) return
  loading.value = true
  error.value = ''
  try {
    const data = await getTheaterReplayOverview(props.worldId)
    overview.value = data
    slugInput.value = data.shareSlug || ''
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
const savedSlug = computed(() => (overview.value?.shareSlug || '').trim())
const trimmedSlugInput = computed(() => slugInput.value.trim())
const slugDirty = computed(() => trimmedSlugInput.value !== savedSlug.value)

const baseUrl = computed(() => {
  if (typeof window === 'undefined') return ''
  try {
    const configuredBase = String((window as unknown as { __SEALCHAT_BASE__?: string }).__SEALCHAT_BASE__ ?? import.meta.env.BASE_URL ?? '').trim()
    const normalizedBase = configuredBase && configuredBase !== '/'
      ? `/${configuredBase.replace(/^\/+|\/+$/g, '')}/`
      : '/'
    return new URL(normalizedBase, window.location.origin).toString()
  } catch {
    return `${window.location.origin}/`
  }
})

const shareUrl = computed(() => {
  if (!savedSlug.value) return ''
  return `${baseUrl.value}#/replay/${encodeURIComponent(savedSlug.value)}`
})

const openReplay = () => {
  void router.push({ name: 'theater-replay', params: { worldId: props.worldId } })
}

const applyShareResult = (result: { shareEnabled: boolean; shareSlug: string }) => {
  if (overview.value) {
    overview.value = {
      ...overview.value,
      shareEnabled: result.shareEnabled,
      shareSlug: result.shareSlug,
    }
  }
  slugInput.value = result.shareSlug || ''
}

const handleToggleShare = async (enabled: boolean) => {
  if (!props.worldId || !props.canManage || shareSaving.value) return
  shareSaving.value = true
  try {
    const res = await updateTheaterReplayShare(props.worldId, { enabled })
    applyShareResult(res)
    toast.success(enabled ? '已开启公开分享' : '已关闭公开分享（已保留原链接标识）')
  } catch (err: unknown) {
    const resp = (err as { response?: { data?: { message?: string } } })?.response
    toast.error(resp?.data?.message || '更新分享状态失败')
  } finally {
    shareSaving.value = false
  }
}

const handleSaveCustomSlug = async () => {
  if (!props.worldId || !props.canManage || shareSaving.value) return
  const candidate = trimmedSlugInput.value
  if (!SHARE_SLUG_PATTERN.test(candidate)) {
    toast.warning('链接标识需为 4–64 位字母、数字、- 或 _，且首字符为字母或数字')
    return
  }
  shareSaving.value = true
  try {
    const res = await updateTheaterReplayShare(props.worldId, { slug: candidate })
    applyShareResult(res)
    toast.success('分享链接地址已更新')
  } catch (err: unknown) {
    const resp = (err as { response?: { status?: number; data?: { message?: string } } })?.response
    if (resp?.status === 409) {
      toast.error(resp.data?.message || '该链接标识已被其他世界占用')
    } else {
      toast.error(resp?.data?.message || '保存分享链接失败')
    }
  } finally {
    shareSaving.value = false
  }
}

const confirmResetSlug = () => {
  if (!props.worldId || !props.canManage || shareSaving.value) return
  dialog.warning({
    title: '重置公开分享链接',
    content: '重置后会生成新的随机链接，原有公开链接将立即失效（返回 404）。确认重置？',
    positiveText: '确认重置',
    negativeText: '取消',
    onPositiveClick: async () => {
      shareSaving.value = true
      try {
        const res = await updateTheaterReplayShare(props.worldId, { resetSlug: true })
        applyShareResult(res)
        toast.success('分享链接已重置，旧链接已失效')
      } catch (err: unknown) {
        const resp = (err as { response?: { data?: { message?: string } } })?.response
        toast.error(resp?.data?.message || '重置分享链接失败')
      } finally {
        shareSaving.value = false
      }
    },
  })
}

const handleCopyShareLink = async () => {
  if (!shareUrl.value) return
  await copyTextWithResult(shareUrl.value, {
    onSuccess: () => toast.success('已复制公开回访链接'),
    onFailure: () => toast.error('复制失败，请手动复制'),
  })
}

const handleOpenShareLink = () => {
  if (!shareUrl.value) return
  window.open(shareUrl.value, '_blank', 'noopener,noreferrer')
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

      <div v-if="canManage && overview?.exists" class="replay-card__share">
        <div class="replay-card__stat-row">
          <span>公开分享</span>
          <div class="replay-card__share-switch">
            <n-switch
              :value="overview.shareEnabled"
              :loading="shareSaving"
              :disabled="shareSaving"
              @update:value="handleToggleShare"
            />
            <span class="replay-card__share-state">
              {{ overview.shareEnabled ? '已开启' : '已关闭' }}
            </span>
          </div>
        </div>

        <div class="replay-card__share-row">
          <n-input
            v-model:value="slugInput"
            size="small"
            :disabled="shareSaving"
            placeholder="自定义链接标识（4-64位字母/数字/-/_）"
          />
          <n-button
            size="small"
            type="primary"
            secondary
            :loading="shareSaving"
            :disabled="!trimmedSlugInput || !slugDirty"
            @click="handleSaveCustomSlug"
          >
            保存地址
          </n-button>
        </div>

        <n-input
          v-if="shareUrl"
          :value="shareUrl"
          size="small"
          readonly
          placeholder="开启公开分享后自动生成链接"
        />

        <div class="replay-card__share-actions">
          <n-button size="small" secondary :disabled="!shareUrl" @click="handleCopyShareLink">
            复制分享链接
          </n-button>
          <n-button
            size="small"
            secondary
            :disabled="!shareUrl || !overview.shareEnabled"
            @click="handleOpenShareLink"
          >
            打开公开页
          </n-button>
          <n-button
            size="small"
            tertiary
            type="warning"
            :loading="shareSaving"
            :disabled="!savedSlug"
            @click="confirmResetSlug"
          >
            重置链接
          </n-button>
        </div>

        <p class="replay-card__share-hint">
          外部访客可通过公开链接免登录观看当前回访，不会暴露世界/频道/用户管理标识。关闭分享时保留地址，重置后旧链接立即失效；撤回或删除消息将同步消失。
        </p>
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

.replay-card__status,
.replay-card__share {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 12px 14px;
  border-radius: 10px;
  border: 1px solid var(--sc-border-mute);
  background: color-mix(in srgb, var(--sc-text-primary) 3%, transparent);
}

.replay-card__share {
  margin-top: 10px;
  gap: 10px;
}

.replay-card__stat-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: 13px;
}

.replay-card__share-switch {
  display: flex;
  align-items: center;
  gap: 8px;
}

.replay-card__share-state {
  font-size: 12px;
  color: var(--sc-text-secondary);
}

.replay-card__share-row {
  display: flex;
  align-items: center;
  gap: 8px;
}

.replay-card__share-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.replay-card__share-hint {
  margin: 0;
  font-size: 12px;
  line-height: 1.5;
  color: var(--sc-text-secondary);
}

.replay-card__actions {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
  margin-top: 12px;
}
</style>
