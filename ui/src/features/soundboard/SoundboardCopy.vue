<script setup lang="ts">
import { computed, nextTick, onScopeDispose, ref, watch } from 'vue'
import { NButton, NInput, NModal, NProgress, NSelect, NText, useMessage } from 'naive-ui'
import { useAudioStudioStore } from '@/stores/audioStudio'
import { useChatStore } from '@/stores/chat'
import { useUserStore } from '@/stores/user'
import { useUtilsStore } from '@/stores/utils'
import { useSoundboardStore } from './store'
import { copyApi, type CopyJob, type CopyPreview, type CopyTarget } from './copy-api'
import { exportBoard, newSoundboardId, SOUNDBOARD_FILE_KIND, SOUNDBOARD_LIMITS, type SoundboardBoard } from './soundboard-config'

const audio = useAudioStudioStore()
const chat = useChatStore()
const user = useUserStore()
const utils = useUtilsStore()
const board = useSoundboardStore()
const message = useMessage()
const uid = computed(() => String(user.info?.id || ''))
const source = computed(() => String(audio.currentWorldId || ''))
const enabled = computed(() => !chat.observerMode && (audio.isSystemAdmin || utils.config?.audio?.allowWorldAudioWorkbench))
const show = ref(false)
const snapshot = ref<SoundboardBoard>()
const targets = ref<CopyTarget[]>([])
const target = ref<string | null>(null)
const name = ref('')
const loading = ref(false)
const submitting = ref(false)
const error = ref('')
const preview = ref<CopyPreview>()
const job = ref<CopyJob>()
const options = computed(() => targets.value.map(w => ({
  value: w.id, label: `${w.name} · ${w.owner ? '所有者' : '管理员'}`,
})))
let form = 0
let requestId = ''
let generation = 0
let timer: ReturnType<typeof setTimeout> | undefined
const blocked = new Set<string>()

function reason(e: unknown) {
  return (e as { response?: { data?: { message?: string } } })?.response?.data?.message
    || (e instanceof Error ? e.message : '复制失败，请重试')
}

function close() {
  show.value = false
  submitting.value = false
  form++
}
watch(source, close)

async function open() {
  if (job.value) {
    show.value = true
    return
  }
  const seq = ++form
  snapshot.value = JSON.parse(exportBoard(board.activeBoard)).board
  name.value = board.activeBoard.name
  targets.value = []
  target.value = null
  preview.value = undefined
  error.value = ''
  loading.value = show.value = true
  submitting.value = false
  try {
    const list = await copyApi.targets(source.value)
    if (seq !== form) return
    targets.value = list
    if (!list.length) error.value = '没有其他可管理的世界'
  } catch (e) {
    if (seq === form) error.value = reason(e)
  } finally {
    if (seq === form) loading.value = false
  }
}
defineExpose({ open })

function input() {
  return {
    sourceWorldId: source.value, targetWorldId: target.value!, requestId,
    payload: { kind: SOUNDBOARD_FILE_KIND, version: 1, board: { ...snapshot.value!, name: name.value.trim() } },
  }
}
async function select(id: string) {
  const seq = ++form
  target.value = id
  requestId = newSoundboardId()
  preview.value = undefined
  error.value = ''
  loading.value = true
  try {
    const data = input()
    data.payload.board.name ||= snapshot.value!.name
    const result = await copyApi.preview(data)
    if (seq === form) preview.value = result
  } catch (e) {
    if (seq === form) error.value = reason(e)
  } finally {
    if (seq === form) loading.value = false
  }
}

async function start() {
  if (!target.value || !preview.value || !name.value.trim() || submitting.value) return
  const seq = form
  const session = generation
  const world = targets.value.find(w => w.id === target.value)!
  submitting.value = true
  error.value = ''
  try {
    const { id } = await copyApi.submit(input())
    if (session !== generation) return
    if (seq === form) job.value = { id, status: 'pending', completed: 0, total: preview.value.total, targetWorldId: world.id, worldName: world.name }
    refresh()
  } catch (e) {
    if (seq === form) error.value = reason(e)
  } finally {
    if (seq === form) submitting.value = false
  }
}

async function visit(item: CopyJob) {
  dismiss()
  const actor = uid.value
  try {
    await chat.switchWorld(item.targetWorldId)
    await nextTick()
    if (actor !== uid.value || source.value !== item.targetWorldId) return
    board.selectBoard(item.id)
    board.requestOpen()
  } catch (e) {
    message.error(reason(e))
  }
}

async function poll(session: number) {
  const actor = uid.value
  let retry = false
  try {
    const items = await copyApi.inbox()
    for (const item of items) {
      if (session !== generation) return
      const focused = item.id === job.value?.id
      if (item.status === 'pending' || item.status === 'running') {
        retry = true
        if (focused || (!job.value && !show.value)) job.value = item
        continue
      }
      if (item.status === 'failed') {
        message.error(item.failure || '音效板复制失败')
        if (focused) { job.value = undefined; close() }
      } else if (item.status === 'ready') {
        const receive = () => {
          if (session !== generation) return
          return board.receiveCopy(actor, item.targetWorldId, item.id, item.payload)
        }
        try {
          const received = navigator.locks
            ? await navigator.locks.request(`sealchat:soundboard:${actor}:${item.targetWorldId}`, receive)
            : receive()
          if (!received || session !== generation) return
          blocked.delete(item.id)
          if (focused) job.value = { ...item, status: 'completed' }
          if (!show.value || !focused) message.success(`「${received.name}」已复制到「${item.worldName}」`)
        } catch (e) {
          item.failure = reason(e)
          if (!blocked.has(item.id)) message.warning(`${item.worldName}：${item.failure}`)
          blocked.add(item.id)
          if (focused || (!job.value && !show.value)) job.value = item
          continue
        }
      }
      await copyApi.ack(item.id)
      if (session !== generation) return
      if (!show.value && job.value?.id === item.id) job.value = undefined
    }
    if (session === generation && job.value && job.value.status !== 'completed' && !items.some(i => i.id === job.value?.id)) {
      job.value = undefined
      close()
    }
  } catch {
    retry = true
  } finally {
    if (session === generation && retry) timer = setTimeout(() => void poll(session), 2500)
  }
}

function refresh() {
  clearTimeout(timer)
  generation++
  if (uid.value && enabled.value) void poll(generation)
}
watch([uid, enabled], () => {
  close()
  job.value = undefined
  blocked.clear()
  refresh()
}, { immediate: true })
onScopeDispose(() => { generation++; form++; clearTimeout(timer) })

function dismiss() {
  if (job.value?.status === 'completed') job.value = undefined
  close()
}
</script>

<template>
  <NModal :show="show" preset="card" title="复制到其他世界" :style="{ width: 'min(420px, 94vw)' }"
    :mask-closable="!submitting" :closable="!submitting" :close-on-esc="!submitting" @update:show="dismiss">
    <div v-if="job" class="copy-body">
      <strong>{{ job.status === 'completed' ? '已复制到' : '目标世界：' }}「{{ job.worldName }}」</strong>
      <NProgress type="line" :percentage="job.status === 'completed' || job.status === 'ready' ? 100 : Math.floor(job.completed * 100 / Math.max(1, job.total))" />
      <NText v-if="job.failure" type="warning">{{ job.failure }}</NText>
      <span v-else>{{ job.status === 'pending' ? '等待复制' : job.status === 'completed' ? '已导入音效板' : '正在复制声音' }} · {{ job.completed }} / {{ job.total }} 个素材</span>
    </div>
    <div v-else-if="snapshot" class="copy-body">
      <NText depth="2">{{ snapshot.name }} · {{ snapshot.pads.length }} 个音效 · {{ snapshot.scenes.length }} 个场景</NText>
      <label>目标世界
        <NSelect :value="target" filterable :options="options" :loading="loading" :disabled="submitting"
          placeholder="搜索或选择世界" @update:value="select" />
      </label>
      <label>音效板名称
        <NInput v-model:value="name" :maxlength="SOUNDBOARD_LIMITS.name" :disabled="submitting" />
      </label>
      <NText v-if="preview">新增 {{ preview.total }} 个独立素材 · 约 {{ (preview.bytes / 1048576).toFixed(2) }} MB</NText>
      <NText v-if="error" type="error">{{ error }}</NText>
    </div>
    <template #footer>
      <div class="copy-actions">
        <NButton :disabled="submitting" @click="dismiss">{{ job ? job.status === 'completed' || job.failure ? '关闭' : '后台运行' : '取消' }}</NButton>
        <NButton v-if="!job" type="primary" :disabled="!preview || !name.trim() || loading" :loading="submitting" @click="start">开始复制</NButton>
        <NButton v-else-if="job.failure" type="primary" @click="refresh">重试导入</NButton>
        <NButton v-else-if="job.status === 'completed'" type="primary" @click="visit(job)">前往查看</NButton>
      </div>
    </template>
  </NModal>
</template>

<style scoped>
.copy-body, label { display: grid; gap: 8px; min-width: 0; overflow-wrap: anywhere; }
.copy-body { gap: 16px; grid-template-columns: minmax(0, 1fr); }
.copy-actions { display: flex; justify-content: flex-end; gap: 10px; }
</style>
