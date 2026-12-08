<script setup lang="ts">
// One virtual client: a real sandboxed iframe running the app, bridged with
// the same handshake + MessagePort protocol SealChat's Embed Host uses.
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { isEmbedHandshakeRequest } from '../../sdk/src/protocol'
import { appEntryUrl, bindSession, call, link, send, type RuntimeState } from './devLink'

const props = defineProps<{ client: RuntimeState['clients'][number]; standalone: boolean; initialInstance: string }>()
const frame = ref<HTMLIFrameElement | null>(null)
const generation = ref(0)
const chatText = ref('')
const chatMode = ref<'ic' | 'ooc'>('ic')
const error = ref('')
const world = computed(() => link.state?.worlds.find((item) => item.id === props.client.worldId))
const instances = computed(() => (world.value?.instances || []).filter((item) => item.scope === 'world' || item.channelId === props.client.channelId))
const instanceId = ref(props.initialInstance)
const zoom = ref(100)
const localSessionId = ref('')
const session = computed(() => props.client.sessions.find((item) => item.id === localSessionId.value))
const popupHref = computed(() => `?${new URLSearchParams({ client: props.client.id, instance: instanceId.value })}`)
let unbind: (() => void) | null = null
let handledNonce = ''

watch(instances, (list) => {
  if (!list.some((item) => item.id === instanceId.value)) instanceId.value = list[0]?.id || ''
}, { immediate: true })
// A channel switch closes app sessions; a fresh iframe reconnects.
watch([() => props.client.channelId, instanceId], () => reload())

function reload() {
  localSessionId.value = ''
  unbind?.()
  unbind = null
  handledNonce = ''
  generation.value++
}

async function onMessage(event: MessageEvent) {
  if (!frame.value || event.source !== frame.value.contentWindow || event.origin !== 'null') return
  if (!isEmbedHandshakeRequest(event.data) || event.data.nonce === handledNonce || !instanceId.value) return
  handledNonce = event.data.nonce
  const source = frame.value.contentWindow
  const current = generation.value
  try {
    const { ack } = await call({ op: 'open', clientId: props.client.id, instanceId: instanceId.value, handshake: event.data })
    if (current !== generation.value || source !== frame.value?.contentWindow || handledNonce !== event.data.nonce) {
      if (ack.sessionId) send({ op: 'detach', sessionId: ack.sessionId })
      return
    }
    if (!ack.ok || !ack.sessionId) { frame.value?.contentWindow?.postMessage(ack, '*'); return }
    const channel = new MessageChannel()
    unbind?.()
    unbind = bindSession(ack.sessionId, channel.port1)
    localSessionId.value = ack.sessionId
    // The sandboxed document has an opaque origin, so '*' is the only target.
    frame.value?.contentWindow?.postMessage(ack, '*', [channel.port2])
  } catch (err) {
    error.value = String(err)
  }
}

const faults = (patch: Record<string, unknown>) => send({ op: 'faults', clientId: props.client.id, faults: patch })
const setFault = (name: string, event: Event) => faults({ [name]: Number((event.target as HTMLInputElement).value) || 0 })

async function sendChat() {
  error.value = ''
  try {
    await call({ op: 'sendMessage', clientId: props.client.id, text: chatText.value, icMode: chatMode.value })
    chatText.value = ''
  } catch (err) {
    error.value = String((err as Error).message)
  }
}

onMounted(() => window.addEventListener('message', onMessage))
onBeforeUnmount(() => { window.removeEventListener('message', onMessage); unbind?.() })
</script>

<template>
  <section class="pane" :data-client="client.id" :aria-label="`${client.displayName} 客户端`">
    <header>
      <strong>{{ client.displayName }}</strong>
      <span class="tag">{{ client.role || '非成员' }}</span>
      <span class="tag" :class="{ bad: !client.connected }">{{ client.connected ? '在线' : '断开' }}</span>
      <span v-if="!client.canSend" class="tag muted">只读</span>
      <span class="muted">{{ client.id }}</span>
      <div class="viewport-tools">
        <label>缩放 <input v-model.number="zoom" type="range" min="50" max="200" step="5" aria-label="应用缩放"></label>
        <output>{{ zoom }}%</output>
        <button type="button" title="恢复 100%" aria-label="重置缩放" @click="zoom = 100">1:1</button>
        <a v-if="!standalone" :href="popupHref" target="_blank" rel="noopener" :aria-label="`弹出 ${client.displayName}`">弹出窗口 ↗</a>
      </div>
    </header>
    <div class="row">
      <label>频道
        <select :value="client.channelId" @change="send({ op: 'switchChannel', clientId: client.id, channelId: ($event.target as HTMLSelectElement).value })">
          <option v-for="channel in world?.channels || []" :key="channel.id" :value="channel.id">{{ channel.name }}</option>
        </select>
      </label>
      <label>实例
        <select v-model="instanceId">
          <option v-for="item in instances" :key="item.id" :value="item.id">{{ item.name }}（{{ item.scope === 'world' ? '世界' : '频道' }}）</option>
        </select>
      </label>
      <button type="button" @click="send({ op: client.connected ? 'disconnect' : 'reconnect', clientId: client.id })">{{ client.connected ? '断开' : '重连' }}</button>
      <button type="button" @click="reload">刷新 iframe</button>
      <button type="button" @click="send({ op: 'closeClient', clientId: client.id })">移除</button>
    </div>
    <div class="row muted">
      <label>延迟 <input type="number" min="0" :value="client.faults.latencyMs" @change="setFault('latencyMs', $event)"> ms</label>
      <label>丢通知 <input type="number" min="0" :value="client.faults.dropNotifications" @change="setFault('dropNotifications', $event)"></label>
      <label>重复通知 <input type="number" min="0" :value="client.faults.duplicateNotifications" @change="setFault('duplicateNotifications', $event)"></label>
    </div>
    <div class="row muted">
      session {{ session?.id?.slice(-8) || '—' }} · contextVersion {{ session?.contextVersion ?? '—' }} · seq {{ session?.storageSeq ?? '—' }}
    </div>
    <div v-if="instanceId" class="frame-viewport" :style="{ '--scale': zoom / 100 }">
      <iframe
      :key="`${client.id}:${client.channelId}:${instanceId}:${generation}`"
      ref="frame"
      :src="appEntryUrl"
      sandbox="allow-scripts allow-forms allow-popups allow-modals allow-downloads allow-pointer-lock"
      referrerpolicy="no-referrer"
      :title="`${client.displayName} app`"
      />
    </div>
    <p v-else class="muted">此频道没有可用实例</p>
    <form class="row" @submit.prevent="sendChat">
      <select v-model="chatMode"><option value="ic">场内</option><option value="ooc">场外</option></select>
      <input v-model="chatText" placeholder="以该用户发言" style="flex: 1">
      <button type="submit" :disabled="!chatText.trim()">发送</button>
    </form>
    <p v-if="error" class="bad">{{ error }}</p>
  </section>
</template>
