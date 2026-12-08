<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { SealChatEmbed, SealChatEmbedError, type ChannelEmbedClient } from '@sealchat/channel-app-sdk'

const status = ref('connecting')
const user = ref('')
const channel = ref('')
const counter = ref<number | null>(null)
const revision = ref(0)
const conflicts = ref(0)
const lastPing = ref('')
const threeRevision = ref('')
const origin = ref('')
const error = ref('')
let client: ChannelEmbedClient | null = null

// Opaque-origin check: a managed app must not share SealChat's origin.
const describeOrigin = () => {
  let storage = 'blocked'
  try { void window.localStorage.length; storage = 'available' } catch { /* expected in an opaque sandbox */ }
  return `${window.origin}/${storage}`
}

const readCounter = async () => {
  const item = await client!.storage.get('counter') as { value: number; revision: number } | null
  counter.value = item ? item.value : 0
  revision.value = item ? item.revision : 0
  return item
}

// increment is a read-modify-write guarded by the document revision.
const increment = async () => {
  error.value = ''
  try {
    const current = await readCounter()
    const saved = await client!.storage.set('counter', (current?.value || 0) + 1, { ifRevision: current?.revision || 0 }) as { value: number; revision: number }
    counter.value = saved.value
    revision.value = saved.revision
  } catch (err) {
    if (err instanceof SealChatEmbedError && err.code === 'REVISION_CONFLICT') {
      conflicts.value++
      await readCounter()
      return
    }
    error.value = err instanceof SealChatEmbedError ? err.code : String(err)
  }
}

const ping = async () => {
  try { await client!.events.publish('ping', { from: user.value, at: Date.now() }) } catch (err) { error.value = (err as SealChatEmbedError).code || String(err) }
}

onMounted(async () => {
  origin.value = describeOrigin()
  try {
    // Provided by the host import map when manifest builtins.three is set.
    const THREE = await import('three')
    threeRevision.value = THREE.REVISION
  } catch {
    threeRevision.value = 'unavailable'
  }
  try {
    client = await SealChatEmbed.connect()
    const context = await client.context.get() as any
    user.value = context.currentUser?.id || ''
    channel.value = context.channel?.id || ''
    await readCounter()
    client.storage.onChanged((change: any) => {
      if (change.kind === 'resynced') {
        const doc = change.snapshot.documents.find((item: any) => item.key === 'counter')
        counter.value = doc ? doc.value : 0
        revision.value = doc ? doc.revision : 0
      } else if (change.key === 'counter') {
        counter.value = change.kind === 'delete' ? 0 : change.value
        revision.value = change.revision || 0
      }
    })
    client.events.on('ping', (payload: any) => { lastPing.value = String(payload?.from || '') })
    client.connection.onChanged((state: any) => { status.value = state.state })
    client.session.onClosed(() => { status.value = 'closed' })
    status.value = 'connected'
  } catch (err) {
    status.value = 'failed'
    error.value = err instanceof SealChatEmbedError ? err.code : String(err)
  }
})

onBeforeUnmount(() => client?.close())
</script>

<template>
  <main>
    <dl>
      <dt>状态</dt><dd id="status">{{ status }}</dd>
      <dt>用户</dt><dd id="user">{{ user }}</dd>
      <dt>频道</dt><dd id="channel">{{ channel }}</dd>
      <dt>计数</dt><dd id="counter">{{ counter ?? '…' }}</dd>
      <dt>revision</dt><dd id="revision">{{ revision }}</dd>
      <dt>冲突</dt><dd id="conflicts">{{ conflicts }}</dd>
      <dt>最近 ping</dt><dd id="last-ping">{{ lastPing }}</dd>
      <dt>three</dt><dd id="three">{{ threeRevision }}</dd>
      <dt>origin</dt><dd id="origin">{{ origin }}</dd>
    </dl>
    <button id="inc" type="button" :disabled="status !== 'connected'" @click="increment">+1</button>
    <button id="ping" type="button" :disabled="status !== 'connected'" @click="ping">ping</button>
    <p v-if="error" id="error" class="error">{{ error }}</p>
  </main>
</template>
