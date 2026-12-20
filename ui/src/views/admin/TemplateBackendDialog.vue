<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useMessage } from 'naive-ui'
import { api, urlBase } from '@/stores/_config'
import { channelAppErrorMessage } from '@/features/channel-app/channelAppApi'

const props = defineProps<{ templateId: string; active: boolean }>()
const emit = defineEmits<{ close: [] }>()
const message = useMessage()
type State = { mode: 'outbound' | 'reverse'; connected: boolean; token?: string }
const state = ref<State>()
const busy = ref(false)
const token = ref('')
const id = encodeURIComponent(props.templateId)
const path = `api/v1/admin/channel-embed-tools/templates/${id}/backend`
const address = `${location.protocol === 'https:' ? 'wss:' : 'ws:'}${urlBase}/api/v1/channel-apps/templates/${id}/backend/ws`
async function update(mode?: State['mode']) {
  if (busy.value) return
  busy.value = true
  try {
    const { data } = mode ? await api.post<State>(path, { mode }) : await api.get<State>(path)
    state.value = { mode: data.mode, connected: data.connected }
    if (mode) token.value = data.token || ''
  } catch (error) { message.error(channelAppErrorMessage(error, '读取或更新连接方式失败')) }
  finally { busy.value = false }
}
onMounted(() => update())
</script>

<template>
  <n-modal show preset="card" title="共享后端" style="width: min(520px, 94vw)" :closable="!busy" :mask-closable="!busy" :close-on-esc="!busy" @update:show="(show: boolean) => { if (!show) emit('close') }">
    <n-space vertical>
      <div v-if="state">连接方式：{{ state.mode === 'reverse' ? '后端连接 SealChat' : 'SealChat 调用后端（部署配置）' }}</div>
      <template v-if="state?.mode === 'reverse'">
        <div>后端状态：{{ state.connected ? '在线' : '离线' }}</div>
        <n-input :value="address" readonly aria-label="后端 WebSocket 地址" />
        <template v-if="token"><strong>连接 token（仅本次显示）</strong><n-input :value="token" readonly aria-label="一次性显示的连接 token" /></template>
      </template>
      <n-space>
        <n-button :disabled="busy" @click="update()">刷新状态</n-button>
        <n-button v-if="state?.mode === 'outbound'" type="primary" :disabled="busy || !active" @click="update('reverse')">启用反向连接</n-button>
        <template v-if="state?.mode === 'reverse'">
          <n-popconfirm @positive-click="update('reverse')"><template #trigger><n-button :disabled="busy || !active">轮换 token</n-button></template>旧 token 将失效，当前连接会断开。</n-popconfirm>
          <n-popconfirm @positive-click="update('outbound')"><template #trigger><n-button :disabled="busy">切回出站模式</n-button></template>撤销 token 并断开当前后端？</n-popconfirm>
        </template>
      </n-space>
    </n-space>
  </n-modal>
</template>
