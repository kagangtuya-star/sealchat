<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { NPopconfirm, useMessage } from 'naive-ui'
import { CopyOutline, EyeOutline, EyeOffOutline, RefreshOutline } from '@vicons/ionicons5'
import { useChatStore } from '@/stores/chat'
import { useIFormStore } from '@/stores/iform'
import { useUserStore } from '@/stores/user'
import { copyTextWithFallback } from '@/utils/clipboard'
import { enableChannelAppDevelopment, personalAPIKeys, probeMCP, type PersonalAPIKey, type PersonalAPIKeyCatalog } from '@/api/mcp'
import { agentPrompt, developmentEndpoint, developmentScopes, initCommand, layoutScopes } from './channelAppAgentPrompt'
import { channelAppErrorMessage } from './channelAppApi'

const chat = useChatStore()
const iform = useIFormStore()
const user = useUserStore()
const message = useMessage()
const admin = computed(() => user.checkPerm('mod_admin'))
const worldId = computed(() => String(chat.currentWorldId || ''))
const channelId = computed(() => iform.visibleChannelId || '')
const channelName = computed(() => (chat.curChannel?.id === channelId.value && chat.curChannel?.name) || channelId.value)
const worldManager = computed(() => !!worldId.value && iform.canManageWorldShared)
const catalog = ref<PersonalAPIKeyCatalog>()
const endpoint = ref('')
const connectionError = ref('')
const busy = ref(false)
const days = ref(7)
const durations = [1, 7, 30, 90, 0].map(value => ({ value, label: value ? `${value} 天` : '永久' }))
const revealed = ref(false)
const issued = ref<{ key: PersonalAPIKey; token: string }>()
const prefix = '应用开发 · '
const keys = computed(() => catalog.value?.items.filter(key => key.name.startsWith(prefix)) ?? [])
const allowed = computed(() => catalog.value?.allowedScopes ?? [])
const has = (scopes: string[]) => scopes.every(scope => allowed.value.includes(scope))
const checks = computed(() => [
  { label: 'MCP 服务', ok: !!catalog.value?.enabled },
  { label: '频道应用读写', ok: has(developmentScopes.slice(0, 2)) },
  { label: '应用包上传', ok: has(['file:write']) },
  { label: '布局频道读写（可选）', ok: has(layoutScopes) },
])
const missing = computed(() => checks.value.filter(item => !item.ok).map(item => item.label))
const request = computed(() => `请平台管理员协助开放 SealChat 频道应用开发环境。${missing.value.length ? '需要开启：' + missing.value.join('、') + '。' : ''}${connectionError.value}`)
const target = computed(() => {
  if (!endpoint.value || !channelId.value || !worldId.value) return
  const value = {
    endpoint: endpoint.value, worldId: worldId.value, channelId: channelId.value,
    profile: `sealchat-${issued.value?.key.publicId || channelId.value}`,
  }
  try { initCommand(value); return value } catch { return undefined }
})
const ready = computed(() => !!target.value && !connectionError.value && !!catalog.value?.enabled && has(developmentScopes))
const expired = (key: PersonalAPIKey) => !!key.expiresAt && Date.parse(key.expiresAt) <= Date.now()
const usable = (key: PersonalAPIKey) => !expired(key) && developmentScopes.every(scope => key.scopes.includes(scope))
const canCopy = computed(() => ready.value && !!issued.value && usable(issued.value.key))
const preview = computed(() => agentPrompt(target.value, canCopy.value ? '********' : undefined))
let session = new AbortController()

function resetSecret() {
  issued.value = undefined
  revealed.value = false
}

async function run(action: (signal: AbortSignal) => Promise<void>) {
  if (busy.value) return
  const { signal } = session
  busy.value = true
  try { await action(signal) }
  catch (error) {
    if (!signal.aborted) message.error(channelAppErrorMessage(error, '操作失败，请重试'))
  } finally {
    if (!signal.aborted) busy.value = false
  }
}

async function load(signal: AbortSignal) {
  catalog.value = undefined
  endpoint.value = ''
  connectionError.value = ''
  const { data } = await personalAPIKeys.list()
  if (signal.aborted) return
  catalog.value = data
  if (issued.value) {
    const previous = issued.value.key
    const current = data.items.find(key => key.id === previous.id && key.tail === previous.tail)
    if (current) issued.value.key = current
    else resetSecret()
  }
  const probe = new AbortController()
  const abort = () => probe.abort()
  const timer = window.setTimeout(abort, 6000)
  signal.addEventListener('abort', abort)
  try {
    endpoint.value = developmentEndpoint(window.location.origin, data.path)
    if (data.enabled) {
      const result = await probeMCP(endpoint.value, probe.signal)
      if (!signal.aborted) connectionError.value = result
    }
  } catch {
    if (!signal.aborted) connectionError.value = 'MCP 地址无法访问，请检查域名与反向代理。'
  } finally {
    window.clearTimeout(timer)
    signal.removeEventListener('abort', abort)
  }
}

function clear() {
  session.abort()
  resetSecret()
  busy.value = false
}
watch(() => [user.info.id, user.token], () => {
  clear()
  session = new AbortController()
  void run(load)
}, { immediate: true, flush: 'sync' })
onBeforeUnmount(clear)

function enable(preset: 'development' | 'all') {
  return run(async signal => {
    await enableChannelAppDevelopment(preset)
    if (!signal.aborted) await load(signal)
  })
}
function issue(key?: PersonalAPIKey) {
  if (!ready.value || (key && !usable(key))) return
  return run(async signal => {
    const { data } = key ? await personalAPIKeys.rotate(key.id) : await personalAPIKeys.create({
      name: `${prefix}${Array.from(channelName.value).slice(0, 65).join('')} · ${new Date().toISOString().slice(0, 10)}`,
      scopes: [...allowed.value], neverExpires: !days.value,
      expiresAt: days.value ? new Date(Date.now() + days.value * 86400000).toISOString() : undefined,
    })
    if (signal.aborted || !catalog.value) return
    revealed.value = false
    issued.value = data
    catalog.value.items = [data.key, ...catalog.value.items.filter(item => item.id !== data.key.id)]
  })
}
function revoke(key: PersonalAPIKey) {
  return run(async signal => {
    await personalAPIKeys.revoke(key.id)
    if (signal.aborted || !catalog.value) return
    if (issued.value?.key.id === key.id) resetSecret()
    catalog.value.items = catalog.value.items.filter(item => item.id !== key.id)
    message.success('已撤销密钥')
  })
}
async function copy(text: string) {
  if (await copyTextWithFallback(text)) message.success('已复制到剪贴板')
  else message.error('复制失败，请检查浏览器剪贴板权限')
}
function copyFull() {
  if (busy.value || !canCopy.value || !issued.value || !usable(issued.value.key)) {
    message.warning('请重新检测密钥状态')
    return
  }
  return copy(agentPrompt(target.value, issued.value.token))
}
</script>

<template>
  <div class="developer">
    <n-text depth="3">{{ chat.currentWorld?.name || worldId || '未选择世界' }} / {{ channelName || '未选择频道' }}</n-text>
    <section>
      <div class="row">
        <h3>01　开发环境</h3>
        <n-button text :loading="busy" @click="run(load)">
          <template #icon><n-icon :component="RefreshOutline" /></template>重新检测
        </n-button>
      </div>
      <template v-if="catalog">
        <div v-for="check in checks" :key="check.label" class="row">
          {{ check.label }}<n-text :type="check.ok ? 'success' : 'warning'">{{ check.ok ? '已开启' : '未开放' }}</n-text>
        </div>
        <div class="row">世界应用安装 / 频道实例管理
          <n-text>{{ worldManager ? '可安装' : '不可安装' }} / {{ worldManager || iform.canManage ? '可管理' : '只读' }}</n-text>
        </div>
        <n-text v-if="!worldManager" type="warning">部署新应用需联系世界管理员，本地开发不受影响。</n-text>
        <n-text v-if="!target" type="warning">请检查 MCP 地址并进入有效的世界频道。</n-text>
        <n-text v-if="connectionError" type="error">{{ connectionError }}</n-text>
        <template v-if="admin">
          <n-space>
            <n-popconfirm v-if="missing.length" @positive-click="enable('development')">
              <template #trigger><n-button size="small" :disabled="busy">一键开启开发环境</n-button></template>
              将为全平台启用 MCP、频道应用读写、上传和布局读写。已配置的其他权限也会随 MCP 开启而生效。确认开启？
            </n-popconfirm>
            <n-popconfirm v-if="allowed.length < catalog.catalog.length" @positive-click="enable('all')">
              <template #trigger><n-button size="small" type="warning" ghost :disabled="busy">开放全部 MCP 权限</n-button></template>
              将允许全平台用户申请所有 MCP 权限，包括凭据签发、聊天读取和可能计费的 AI 调用。确认开放？
            </n-popconfirm>
          </n-space>
        </template>
        <n-button v-else-if="missing.length || connectionError" size="small" @click="copy(request)">复制给平台管理员的开放申请</n-button>
      </template>
      <n-text v-else>{{ busy ? '正在检测…' : '检测失败，请重试。仍可复制本地开发指令。' }}</n-text>
    </section>

    <section v-if="catalog">
      <h3>02　个人开发密钥</h3>
      <div class="row" v-if="endpoint">
        <code>{{ endpoint }}</code>
        <n-button text title="复制 MCP 地址" aria-label="复制 MCP 地址" @click="copy(endpoint)"><n-icon :component="CopyOutline" /></n-button>
      </div>
      <details>
        <summary>平台已开放 {{ allowed.length }} / {{ catalog.catalog.length }} 项权限</summary>
        <div v-for="scope in catalog.catalog" :key="scope.id">
          <n-text :depth="allowed.includes(scope.id) ? 1 : 3">{{ allowed.includes(scope.id) ? '已开放' : '未开放' }} · {{ scope.description }}</n-text>
        </div>
      </details>
      <template v-if="issued">
        <div class="row">
          <code>{{ revealed ? issued.token : `sc_mcp_••••••••${issued.key.tail}` }}</code>
          <n-button text :title="revealed ? '隐藏密钥' : '显示密钥'" @click="revealed = !revealed"><n-icon :component="revealed ? EyeOffOutline : EyeOutline" /></n-button>
          <n-button text title="复制密钥" aria-label="复制密钥" @click="copy(issued.token)"><n-icon :component="CopyOutline" /></n-button>
        </div>
        <n-text depth="3">已签发 {{ issued.key.scopes.length }} 项权限。离开后无法再次查看明文。</n-text>
      </template>
      <n-text v-else-if="user.info.disabled || user.info.is_bot" type="warning">当前账户无法签发个人密钥。</n-text>
      <n-text v-else-if="catalog.items.length >= 10" type="warning">已达 10 把个人密钥上限，请轮换开发密钥或在个人设置撤销不用的密钥。</n-text>
      <div v-else class="row">
        <n-select v-model:value="days" size="small" :options="durations" :disabled="busy" aria-label="密钥有效期" />
        <n-popconfirm @positive-click="issue()">
          <template #trigger><n-button :disabled="!ready || busy" type="primary" ghost size="small">签发高权限开发密钥</n-button></template>
          将授予平台已开放的全部 {{ allowed.length }} 项权限，{{ days ? `${days} 天后过期` : '永久有效' }}。可代表本人操作其他频道和世界，确认签发？
        </n-popconfirm>
      </div>
      <details v-if="keys.length">
        <summary>管理开发密钥（{{ keys.length }}）</summary>
        <div v-for="key in keys" :key="key.id" class="key">
          {{ key.name }}
          <div class="row">
            <small>…{{ key.tail }} · {{ expired(key) ? '已过期' : key.expiresAt ? new Date(key.expiresAt).toLocaleDateString() + ' 到期' : '永久' }}</small>
            <n-popconfirm @positive-click="issue(key)">
              <template #trigger><n-button text :disabled="busy || !ready || !usable(key)">轮换</n-button></template>
              旧密钥将立即失效，权限和到期时间不变。确认轮换？
            </n-popconfirm>
            <n-popconfirm @positive-click="revoke(key)">
              <template #trigger><n-button text type="error" :disabled="busy">撤销</n-button></template>
              已连接的客户端将失去访问权限，确认撤销？
            </n-popconfirm>
          </div>
        </div>
      </details>
    </section>

    <section>
      <h3>03　交给 Agent 开发</h3>
      <n-popconfirm @positive-click="copyFull">
        <template #trigger>
          <n-button type="primary" block size="large" :disabled="busy || !canCopy">
            <template #icon><n-icon :component="CopyOutline" /></template>复制给 Agent 的指令
          </n-button>
        </template>
        指令包含高权限密钥，会进入剪贴板和 Agent 会话记录。仅粘贴给可信的编程助手，确认复制？
      </n-popconfirm>
      <n-space>
        <n-button text type="primary" @click="copy(agentPrompt())">仅本地开发</n-button>
        <n-button v-if="target" text @click="copy(agentPrompt(target))">不含密钥</n-button>
        <n-button text @click="copy(initCommand(target))">仅初始化命令</n-button>
      </n-space>
      <details>
        <summary>查看指令（不显示密钥）</summary>
        <pre>{{ preview }}</pre>
      </details>
    </section>
  </div>
</template>

<style scoped>
.developer { overflow-wrap: anywhere; font-size: 14px; }
section { display: grid; grid-template-columns: minmax(0, 1fr); gap: 10px; padding: 18px 0; }
section + section { border-top: 1px solid color-mix(in srgb, currentColor 14%, transparent); }
h3 { margin: 0; font-size: 16px; }
.row { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
.row code, .row small { flex: 1; min-width: 0; }
.row .n-select { min-width: 82px; max-width: 112px; }
summary { cursor: pointer; }
details > div, .key { margin-top: 8px; font-size: 13px; }
pre { white-space: pre-wrap; font-size: 12px; }
</style>
