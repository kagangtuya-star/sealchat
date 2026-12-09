<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import ClientPane from './ClientPane.vue'
import ProtocolInspector from './ProtocolInspector.vue'
import { call, connectLink, link, send } from './devLink'

const world = computed(() => link.state?.worlds[0])
const newUser = ref('dave')
const newChannel = ref('')
const newRole = ref('member')
const error = ref('')
const query = new URLSearchParams(location.search)
const singleClient = query.get('client')
const clients = computed(() => (link.state?.clients || []).filter(client => singleClient === null || client.id === singleClient))
if (singleClient !== null) document.title = `${singleClient} · Channel App Dev Host`

async function addClient() {
  error.value = ''
  try {
    await call({ op: 'connect', worldId: world.value?.id, channelId: newChannel.value || world.value?.channels[0]?.id, userId: newUser.value, role: newRole.value })
  } catch (err) {
    error.value = String((err as Error).message)
  }
}

const userName = (userId: string) => link.state?.clients.find((client) => client.userId === userId)?.displayName || userId

onMounted(connectLink)
</script>

<template>
  <header>
    <h1>Channel App Dev Host</h1>
    <span class="tag" :class="{ bad: !link.connected }">{{ link.connected ? 'runtime 已连接' : 'runtime 未连接' }}</span>
    <template v-if="world">
      <span>世界 {{ world.name }}</span>
      <span v-for="app in world.apps" :key="app.id" class="tag">
        {{ app.name }} · {{ app.enabled ? '已启用' : '停用' }} · 后台 {{ app.backendStatus === 'none' ? '无' : app.backendStatus === 'config-required' ? '缺少必填配置' : app.backendLoaded ? `已加载（${app.generation}）` : '未加载 worker.js' }}
      </span>
    </template>
  </header>
  <main>
    <section v-if="singleClient === null" class="card">
      <div class="row">
        <strong>添加客户端</strong>
        <input v-model="newUser" placeholder="userId">
        <select v-model="newChannel">
          <option v-for="channel in world?.channels || []" :key="channel.id" :value="channel.id">{{ channel.name }}</option>
        </select>
        <select v-model="newRole">
          <option value="owner">owner</option><option value="admin">admin</option><option value="member">member</option><option value="spectator">spectator</option>
        </select>
        <button type="button" @click="addClient">添加</button>
        <span v-if="error" class="bad">{{ error }}</span>
      </div>
      <div v-if="world" class="row muted">
        <span>角色：</span>
        <label v-for="(role, userId) in world.roles" :key="userId">{{ userName(String(userId)) }}
          <select :value="role" @change="send({ op: 'setRole', worldId: world.id, userId, role: ($event.target as HTMLSelectElement).value })">
            <option value="owner">owner</option><option value="admin">admin</option><option value="member">member</option><option value="spectator">spectator</option>
          </select>
        </label>
      </div>
    </section>
    <div class="panes">
      <ClientPane v-for="client in clients" :key="client.id" :client="client" :standalone="singleClient !== null" :initial-instance="query.get('instance') || ''" />
      <p v-if="link.state && singleClient !== null && !clients.length">客户端不存在或已移除。</p>
    </div>
    <section v-if="singleClient === null" class="card">
      <strong>模拟聊天</strong>
      <div class="chat">
        <div v-for="message in link.state?.messages || []" :key="message.id">
          <span class="muted">[{{ message.channelId }}] {{ message.icMode === 'ooc' ? '(场外)' : '' }}</span>
          <strong>{{ userName(message.userId) }}</strong>：{{ message.text }}
          <span v-if="message.viaInstanceId" class="muted">（经应用）</span>
        </div>
      </div>
    </section>
    <section v-if="singleClient === null" class="card">
      <strong>共享存储</strong>
      <table>
        <thead><tr><th>namespace</th><th>seq</th><th>key</th><th>revision</th><th>value</th></tr></thead>
        <tbody>
          <template v-for="ns in link.state?.storage || []" :key="ns.id">
            <tr v-for="doc in ns.documents" :key="ns.id + doc.key">
              <td>{{ ns.id }}</td><td>{{ ns.seq }}</td><td>{{ doc.key }}</td><td>{{ doc.revision }}</td><td>{{ JSON.stringify(doc.value) }}</td>
            </tr>
          </template>
        </tbody>
      </table>
    </section>
    <ProtocolInspector v-if="singleClient === null" />
  </main>
</template>
