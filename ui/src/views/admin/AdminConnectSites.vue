<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useMessage } from 'naive-ui'
import { useUtilsStore } from '@/stores/utils'
import { connectAdminApi, connectLaunchUrl, connectPublicBase, type ConnectSite } from '@/api/connect'

const emit = defineEmits<{ (event: 'changed'): void }>()
const utils = useUtilsStore()
const message = useMessage()
const items = ref<ConnectSite[]>([])
const loading = ref(false)
const editorVisible = ref(false)
const editingId = ref('')
const secret = ref<{ siteName: string, clientId: string, value: string } | null>(null)
const form = reactive({ name: '', redirectUris: '', launchUrl: '', autoApprove: true, enabled: true })

const publicUrl = ref('')
const savedPublicUrl = ref('')
const publicUrlReady = ref(false)
const publicUrlSaving = ref(false)
const apiBase = computed(() => `${connectPublicBase(savedPublicUrl.value)}/api/v1/connect`)

const loadPublicUrl = async () => {
  await utils.configGet()
  publicUrl.value = savedPublicUrl.value = utils.config?.connectPublicUrl || ''
  publicUrlReady.value = true
}

const savePublicUrl = async () => {
  publicUrlSaving.value = true
  try {
    await connectAdminApi.updatePublicUrl(publicUrl.value.trim())
    await loadPublicUrl()
    message.success('Connect 对外地址已保存；请同步更新各外站后端的 SEALCHAT_URL')
  } catch (error) {
    reportError(error, '保存 Connect 对外地址失败')
  } finally {
    publicUrlSaving.value = false
  }
}

const reportError = (error: unknown, fallback: string) => {
  const text = (error as { response?: { data?: { message?: string } } })?.response?.data?.message
  message.error(text || fallback)
}

const load = async () => {
  loading.value = true
  try {
    items.value = (await connectAdminApi.list()).data.items
  } catch (error) {
    reportError(error, '读取外站列表失败')
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  void loadPublicUrl().catch(error => reportError(error, '读取 Connect 对外地址失败'))
  void load()
})

const openCreate = () => {
  editingId.value = ''
  Object.assign(form, { name: '', redirectUris: '', launchUrl: '', autoApprove: true, enabled: true })
  editorVisible.value = true
}

const openEdit = (site: ConnectSite) => {
  editingId.value = site.id
  Object.assign(form, { name: site.name, redirectUris: site.redirectUris.join('\n'), launchUrl: site.launchUrl, autoApprove: site.autoApprove, enabled: site.enabled })
  editorVisible.value = true
}

const save = async () => {
  const input = {
    name: form.name,
    redirectUris: form.redirectUris.split('\n').map(value => value.trim()).filter(Boolean),
    launchUrl: form.launchUrl.trim(),
    autoApprove: form.autoApprove,
    enabled: form.enabled,
  }
  loading.value = true
  try {
    if (editingId.value) {
      await connectAdminApi.update(editingId.value, input)
      message.success('已保存')
    } else {
      const { item, clientSecret } = (await connectAdminApi.create(input)).data
      secret.value = { siteName: item.name, clientId: item.id, value: clientSecret }
    }
    editorVisible.value = false
    emit('changed')
    await load()
  } catch (error) {
    reportError(error, '保存失败')
  } finally {
    loading.value = false
  }
}

const rotate = async (site: ConnectSite) => {
  loading.value = true
  try {
    const { clientSecret } = (await connectAdminApi.rotateSecret(site.id)).data
    secret.value = { siteName: site.name, clientId: site.id, value: clientSecret }
    await load()
  } catch (error) {
    reportError(error, '轮换失败')
  } finally {
    loading.value = false
  }
}

const remove = async (site: ConnectSite) => {
  loading.value = true
  try {
    await connectAdminApi.remove(site.id)
    emit('changed')
    if (secret.value?.clientId === site.id) secret.value = null
    await load()
  } catch (error) {
    reportError(error, '删除失败')
  } finally {
    loading.value = false
  }
}

const copy = async (text: string) => {
  try {
    await navigator.clipboard.writeText(text)
    message.success('已复制')
  } catch {
    message.error('无法访问剪贴板，请手动复制')
  }
}
</script>

<template>
  <div class="connect-sites">
    <n-spin :show="loading">
      <p>
        为独立运行的第三方网站开启“使用 SealChat 登录 / 绑定 SealChat 账号”。网站只获得用户 ID、用户名、昵称和头像，
        不获得密码、SealChat 登录凭证或任何世界与频道权限。接入说明见文档 <code>doc/sealchat-connect.md</code>。
      </p>
      <n-form-item label="SealChat Connect 对外地址（包含部署前缀）">
        <n-space vertical style="width: 100%">
          <n-input v-model:value="publicUrl" :disabled="!publicUrlReady || publicUrlSaving" placeholder="https://chat.example.com/sealchat" />
          <small class="connect-hint">留空使用当前访问地址。多域名部署建议明确指定登录域名，各外站后端的 SEALCHAT_URL 应与此一致。</small>
          <n-button size="small" :loading="publicUrlSaving" :disabled="!publicUrlReady || publicUrl.trim() === savedPublicUrl" @click="savePublicUrl">保存对外地址</n-button>
        </n-space>
      </n-form-item>
      <div v-if="publicUrlReady" class="connect-endpoints">
        <span>授权地址</span><code>{{ apiBase }}/authorize</code>
        <span>兑换地址</span><code>{{ apiBase }}/token</code>
      </div>
      <p class="connect-hint">每个网站及测试/生产环境应分别登记客户端和密钥。入口地址只控制菜单跳转；外站实际发起的 redirect_uri 必须与该客户端登记的回调完全一致，修改白名单不会修改外站后端配置。</p>

      <n-alert v-if="secret" type="warning" class="connect-secret" closable @close="secret = null">
        <p><strong>{{ secret.siteName }}</strong> 的 client_secret 仅此次显示，请立即保存到网站后端配置中。</p>
        <p>client_id：<code>{{ secret.clientId }}</code></p>
        <n-input :value="secret.value" readonly aria-label="client_secret" />
        <n-space class="connect-actions">
          <n-button size="small" @click="copy(secret.value)">复制密钥</n-button>
          <n-button size="small" @click="secret = null">清除明文</n-button>
        </n-space>
      </n-alert>

      <n-space justify="space-between" align="center" class="connect-toolbar">
        <strong>已认可的网站</strong>
        <n-button type="primary" size="small" @click="openCreate">添加网站</n-button>
      </n-space>
      <n-empty v-if="!items.length && !loading" description="还没有认可的外部网站" />
      <article v-for="site in items" :key="site.id" class="connect-site">
        <div class="connect-site__head">
          <strong>{{ site.name }}</strong>
          <n-tag size="small" :type="site.enabled ? 'success' : 'default'">{{ site.enabled ? '启用' : '停用' }}</n-tag>
          <n-tag v-if="site.autoApprove" size="small" type="info">登录免确认</n-tag>
        </div>
        <small>client_id：<code>{{ site.id }}</code> <n-button text size="tiny" @click="copy(site.id)">复制</n-button> · 密钥尾号 {{ site.secretHint }}</small>
        <small>回调地址：<code v-for="uri in site.redirectUris" :key="uri" class="connect-uri">{{ uri }}</code></small>
        <small v-if="site.launchUrl">入口地址：<code class="connect-uri">{{ site.launchUrl }}</code></small>
        <n-space class="connect-actions" size="small">
          <n-button v-if="site.enabled && site.launchUrl" size="small" tag="a" :href="connectLaunchUrl(site.id)" target="_blank" rel="noopener noreferrer">打开入口联调</n-button>
          <n-button size="small" @click="openEdit(site)">编辑</n-button>
          <n-popconfirm @positive-click="rotate(site)">
            <template #trigger><n-button size="small">轮换密钥</n-button></template>
            旧密钥会立即失效，网站需更新配置后才能继续登录。
          </n-popconfirm>
          <n-popconfirm @positive-click="remove(site)">
            <template #trigger><n-button size="small" type="error">删除</n-button></template>
            删除后该网站无法再发起登录。网站中已有的账号与会话不受 SealChat 控制。
          </n-popconfirm>
        </n-space>
      </article>
    </n-spin>

    <n-modal v-model:show="editorVisible" preset="card" :title="editingId ? '编辑网站' : '添加网站'" class="sc-fluid-modal" :auto-focus="false" style="max-width: 560px">
      <n-form label-placement="top">
        <n-form-item label="网站名称（展示给用户）">
          <n-input v-model:value="form.name" :maxlength="64" placeholder="例如：团务管理站" />
        </n-form-item>
        <n-form-item label="回调地址（每行一个，需与网站发起请求时完全一致）">
          <n-input v-model:value="form.redirectUris" type="textarea" :autosize="{ minRows: 2, maxRows: 6 }" placeholder="https://tool.example.com/auth/sealchat/callback" />
        </n-form-item>
        <n-form-item label="入口地址（可选，出现在 SealChat 顶部菜单“外部网站”中）">
          <n-input v-model:value="form.launchUrl" placeholder="https://tool.example.com/auth/sealchat/start" />
        </n-form-item>
        <n-form-item label="登录免确认">
          <n-space vertical :size="4">
            <n-switch v-model:value="form.autoApprove" />
            <small class="connect-hint">开启后，已登录 SealChat 的用户访问该网站时会直接完成登录，不再显示确认页。绑定账号始终需要用户确认。</small>
          </n-space>
        </n-form-item>
        <n-form-item label="启用">
          <n-switch v-model:value="form.enabled" />
        </n-form-item>
      </n-form>
      <template #footer>
        <n-space justify="end">
          <n-button @click="editorVisible = false">取消</n-button>
          <n-button type="primary" :loading="loading" :disabled="!form.name.trim() || !form.redirectUris.trim()" @click="save">保存</n-button>
        </n-space>
      </template>
    </n-modal>
  </div>
</template>

<style scoped>
.connect-sites {
  max-height: 61vh;
  overflow-x: hidden;
  overflow-y: auto;
  padding: 12px 8px 24px 4px;
  scrollbar-gutter: stable;
}
.connect-sites :deep(.n-spin-content) { max-width: 760px; }
.connect-sites p { margin: 0 0 12px; color: var(--sc-text-secondary); }
.connect-endpoints { display: grid; grid-template-columns: auto minmax(0, 1fr); gap: 4px 12px; margin-bottom: 16px; font-size: 13px; }
.connect-endpoints code, .connect-uri { overflow-wrap: anywhere; }
.connect-secret { margin-bottom: 16px; }
.connect-secret p { color: inherit; margin-bottom: 8px; }
.connect-toolbar { margin-bottom: 12px; }
.connect-site { display: flex; flex-direction: column; gap: 4px; padding: 12px 0; border-top: 1px solid var(--sc-border-mute, rgba(128, 128, 128, 0.2)); }
.connect-site__head { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
.connect-site small { color: var(--sc-text-secondary); }
.connect-uri { display: block; }
.connect-actions { margin-top: 8px; }
.connect-hint { color: var(--sc-text-secondary); }
</style>
