<script setup lang="ts">
import dayjs from 'dayjs'
import { computed, h, onMounted, reactive, ref } from 'vue'
import { NButton, NSpace, NTag, useMessage, useDialog } from 'naive-ui'
import { api } from '@/stores/_config'
import { triggerBlobDownload } from '@/utils/download'
import { readHtmlFile } from '@/utils/htmlFile'
import WebPresentationFields from '@/features/web-presentation/WebPresentationFields.vue'
import { normalizeChannelIFormPresentation, type ChannelIFormPresentation, type WebPresentation } from '@/features/web-presentation/webPresentation'
import ChannelAppRemoteInstall from '@/features/channel-app/ChannelAppRemoteInstall.vue'
import ChannelAppUpdates from '@/features/channel-app/ChannelAppUpdates.vue'
import { batchHint, releaseLabel } from '@/features/channel-app/appUpdates'
import { channelAppErrorMessage, platformAppTemplateApi, type ChannelAppUpdateInfo } from '@/features/channel-app/channelAppApi'
import TemplateBackendDialog from './TemplateBackendDialog.vue'

interface TemplateItem {
  ref: string
  origin: string
  name: string
  description?: string
  installable: boolean
  archived?: boolean
  enabled?: boolean
  editable?: boolean
  readOnly?: boolean
  references?: number
  updatedAt?: string
  appPackage?: boolean
  appId?: string
  version?: string
  sourceType?: string
  manifestUrl?: string
  autoCheck?: boolean
  canRollback?: boolean
  update?: ChannelAppUpdateInfo
}

const message = useMessage()
const dialog = useDialog()
const loading = ref(false)
const settingsSaving = ref(false)
const settingsVisible = ref(false)
const maxEmbedCodeSizeKB = ref(128)
const embedCodeSizeDraftKB = ref<number | null>(128)
const modalVisible = ref(false)
const editingId = ref('')
const editingAppPackage = ref(false)
const items = ref<TemplateItem[]>([])
const backendTemplate = ref<TemplateItem | null>(null)
const remoteModalVisible = ref(false)
const checkingUpdates = ref(false)
const searchText = ref('')
const importFileInputRef = ref<HTMLInputElement | null>(null)
const templateHtmlFileInputRef = ref<HTMLInputElement | null>(null)
const updateTargets = computed(() => items.value
  .filter(item => item.origin === 'platform' && item.appPackage && item.manifestUrl && !item.archived && !item.readOnly)
  .map(item => ({ ...item, id: item.ref.replace(/^platform:/, '') })))
const sourceHint = computed(() => {
  if (updateTargets.value.length) return ''
  const apps = items.value.filter(item => item.origin === 'platform' && item.appPackage)
  if (!apps.length) return '平台尚未安装频道应用'
  if (apps.every(item => item.archived)) return '所有平台应用均已归档，恢复后才能批量更新'
  return '未归档的平台应用尚未绑定更新清单，请在「编辑」中设置远程更新来源'
})
const filteredItems = computed(() => {
  const query = searchText.value.trim().toLowerCase()
  if (!query) return items.value
  return items.value.filter((item) => [item.name, item.description || '', item.appId || ''].some((value) => value.toLowerCase().includes(query)))
})
const columns = [
  { title: '名称', key: 'name' },
  { title: '描述', key: 'description' },
  {
    title: '来源 / 版本',
    key: 'origin',
    render: (row: TemplateItem) => {
      if (row.origin === 'builtin') return '内置'
      if (!row.appPackage) return '平台'
      const children: any[] = [
        h('span', null, `平台应用（${row.appId || '?'}${row.version ? ` v${row.version.replace(/^v/i, '')}` : ''}）`),
      ]
      children.push(h(NTag, { size: 'tiny', bordered: false }, { default: () => row.manifestUrl ? '远程清单' : '未绑定清单' }))
      const label = releaseLabel(row.update)
      if (label) {
        children.push(h(NTag, { size: 'tiny', bordered: false, type: 'warning', title: row.update?.lastError || row.update?.compatibilityReason }, { default: () => label }))
      }
      return h(NSpace, { size: 4, align: 'center' }, { default: () => children })
    },
  },
  { title: '状态', key: 'status', render: (row: TemplateItem) => row.archived ? '已归档' : (row.enabled !== false ? '可用' : '停用') },
  { title: '引用数', key: 'references', render: (row: TemplateItem) => row.origin === 'platform' ? (row.references || 0) : '—' },
  { title: '上次更新时间', key: 'updatedAt', render: (row: TemplateItem) => row.origin === 'platform' && row.updatedAt ? dayjs(row.updatedAt).format('YYYY-MM-DD HH:mm') : '—' },
  { title: '操作', key: 'actions', render: (row: TemplateItem) => row.origin === 'builtin'
    ? '查看（只读）'
    : h(NSpace, { size: 'small' }, { default: () => [
      row.appPackage && row.update?.hasUpdate && !row.update.lastError && row.update.compatible && h(NButton, {
        size: 'small',
        type: 'primary',
        onClick: () => applyRemoteTemplateUpdate(row),
      }, { default: () => `更新到 v${(row.update?.latestVersion || '').replace(/^v/i, '')}` }),
      row.appPackage && row.manifestUrl && (!row.update?.hasUpdate || row.update.lastError || !row.update.compatible) && h(NButton, {
        size: 'small',
        tertiary: true,
        onClick: () => checkTemplateUpdates(row),
      }, { default: () => '检查更新' }),
      row.appPackage && row.canRollback && h(NButton, {
        size: 'small',
        tertiary: true,
        type: 'warning',
        onClick: () => rollbackTemplate(row),
      }, { default: () => '回滚' }),
      h(NButton, { size: 'small', tertiary: true, onClick: () => exportTemplate(row) }, { default: () => '导出' }),
      h(NButton, { size: 'small', tertiary: true, onClick: () => openEdit(row) }, { default: () => '编辑' }),
      h(NButton, { size: 'small', tertiary: true, onClick: () => triggerPackageUpload(row) }, { default: () => row.appPackage ? '上传 ZIP 更新' : '上传应用包' }),
      row.appPackage && h(NButton, { size: 'small', tertiary: true, onClick: () => { backendTemplate.value = row } }, { default: () => '共享后端' }),
      h(NButton, { size: 'small', tertiary: true, onClick: () => setArchived(row, !row.archived) }, { default: () => row.archived ? '恢复' : '归档' }),
      h(NButton, { size: 'small', tertiary: true, type: 'error', onClick: () => deleteTemplate(row) }, { default: () => '删除' }),
    ] }) },
]
const defaultBridgeCapabilities = 'context.read,user.read,members.read,world.admins.read,characters.read,permissions.read,storage.read,storage.write,events.subscribe,events.publish,messages.send,attachments.upload'
const form = reactive({
  name: '', description: '', url: '', embedCode: '', defaultWidth: 640, defaultHeight: 360,
  defaultCollapsed: false, defaultFloating: true, allowPopout: true, enabled: true,
  manifestUrl: '', autoCheck: true, presentation: {} as ChannelIFormPresentation,
  mediaOptions: { autoPlay: false, autoUnmute: false, autoExpand: false, allowAudio: true, allowVideo: true },
  bridgePolicy: { enabled: true, allowedOrigins: '', capabilities: defaultBridgeCapabilities },
})

const hasBridgeCapability = (capability: string) => form.bridgePolicy.capabilities
  .split(',').map((item) => item.trim()).filter(Boolean).includes(capability)

const toggleBridgeCapability = (capability: string, enabled: boolean) => {
  const capabilities = new Set(form.bridgePolicy.capabilities.split(',').map((item) => item.trim()).filter(Boolean))
  if (enabled) capabilities.add(capability)
  else capabilities.delete(capability)
  form.bridgePolicy.capabilities = [...capabilities].join(',')
}

const setImageUploadCapability = (enabled: boolean) => toggleBridgeCapability('attachments.upload', enabled)

const reset = () => {
  editingId.value = ''
  editingAppPackage.value = false
  Object.assign(form, { name: '', description: '', url: '', embedCode: '', defaultWidth: 640, defaultHeight: 360, defaultCollapsed: false, defaultFloating: true, allowPopout: true, enabled: true, manifestUrl: '', autoCheck: true, presentation: {}, mediaOptions: { autoPlay: false, autoUnmute: false, autoExpand: false, allowAudio: true, allowVideo: true }, bridgePolicy: { enabled: true, allowedOrigins: '', capabilities: defaultBridgeCapabilities } })
}

const toStringArray = (value: unknown) => {
  if (Array.isArray(value)) return value.map((item) => String(item).trim()).filter(Boolean)
  return String(value ?? '').split(',').map((item) => item.trim()).filter(Boolean)
}

const buildPayload = (source: any) => {
  const width = Number(source?.defaultWidth)
  const height = Number(source?.defaultHeight)
  const bridgeEnabled = source?.bridgePolicy?.enabled
  return {
    name: String(source?.name || '').trim(),
    description: String(source?.description || '').trim(),
    url: String(source?.url || '').trim(),
    embedCode: String(source?.embedCode || '').trim(),
    defaultWidth: Number.isFinite(width) && width > 0 ? width : 640,
    defaultHeight: Number.isFinite(height) && height > 0 ? height : 360,
    defaultCollapsed: !!source?.defaultCollapsed,
    defaultFloating: source?.defaultFloating ?? true,
    allowPopout: source?.allowPopout !== false,
    mediaOptions: {
      autoPlay: !!source?.mediaOptions?.autoPlay,
      autoUnmute: !!source?.mediaOptions?.autoUnmute,
      autoExpand: !!source?.mediaOptions?.autoExpand,
      allowAudio: source?.mediaOptions?.allowAudio !== false,
      allowVideo: source?.mediaOptions?.allowVideo !== false,
    },
    bridgePolicy: {
      enabled: bridgeEnabled === undefined ? true : !!bridgeEnabled,
      allowedOrigins: toStringArray(source?.bridgePolicy?.allowedOrigins),
      capabilities: toStringArray(source?.bridgePolicy?.capabilities),
    },
    presentation: normalizeChannelIFormPresentation(source?.presentation),
    enabled: source?.enabled !== false,
  }
}

const updatePresentation = (value: WebPresentation) => {
  const { panel } = form.presentation
  form.presentation = panel ? { ...value, panel } : value
}

const listTemplates = async () => {
  const templates: TemplateItem[] = []
  for (let page = 1; ; page++) {
    const { data } = await api.get<{ items: TemplateItem[]; total: number }>('api/v1/admin/channel-embed-tools/templates', { params: { page, pageSize: 100 } })
    templates.push(...data.items)
    if (!data.items.length || templates.length >= data.total) return templates
  }
}

const load = async () => {
  loading.value = true
  try {
    const [templatesResponse, settingsResponse] = await Promise.all([
      listTemplates(),
      api.get<{ maxCodeSizeKB: number }>('api/v1/admin/channel-embed-tools/settings'),
    ])
    items.value = templatesResponse
    maxEmbedCodeSizeKB.value = Number(settingsResponse.data?.maxCodeSizeKB) || 128
  } catch (error: any) {
    message.error(error?.response?.data?.message || '读取频道嵌入工具失败')
  } finally { loading.value = false }
}

const openEmbedSettings = () => {
  embedCodeSizeDraftKB.value = maxEmbedCodeSizeKB.value
  settingsVisible.value = true
}

const saveEmbedSettings = async () => {
  settingsSaving.value = true
  try {
    const { data } = await api.patch<{ maxCodeSizeKB: number }>('api/v1/admin/channel-embed-tools/settings', {
      maxCodeSizeKB: embedCodeSizeDraftKB.value,
    })
    maxEmbedCodeSizeKB.value = Number(data?.maxCodeSizeKB) || 128
    settingsVisible.value = false
    message.success('嵌入代码大小限制已保存')
  } catch (error: any) {
    message.error(error?.response?.data?.message || '保存嵌入设置失败')
  } finally {
    settingsSaving.value = false
  }
}

const openCreate = () => { reset(); modalVisible.value = true }

const triggerTemplateHtmlUpload = () => {
  if (!templateHtmlFileInputRef.value) return
  templateHtmlFileInputRef.value.value = ''
  templateHtmlFileInputRef.value.click()
}

const handleTemplateHtmlUpload = async (event: Event) => {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  try {
    form.embedCode = await readHtmlFile(file)
    message.success('HTML 文件已读取')
  } catch (error: any) {
    message.error(error?.message || '读取 HTML 文件失败')
  }
}

const openEdit = async (item: TemplateItem) => {
  if (item.origin !== 'platform') return
  reset()
  editingAppPackage.value = !!item.appPackage
  const id = item.ref.replace(/^platform:/, '')
  try {
    const { data } = await api.get(`api/v1/admin/channel-embed-tools/templates/${id}`)
    const detail = data?.item || {}
    Object.assign(form, {
      ...detail,
      manifestUrl: detail.manifestUrl || item.manifestUrl || '',
      autoCheck: item.autoCheck !== false,
      presentation: normalizeChannelIFormPresentation(detail.presentation),
      mediaOptions: {
        autoPlay: !!detail.mediaOptions?.autoPlay,
        autoUnmute: !!detail.mediaOptions?.autoUnmute,
        autoExpand: !!detail.mediaOptions?.autoExpand,
        allowAudio: detail.mediaOptions?.allowAudio !== false,
        allowVideo: detail.mediaOptions?.allowVideo !== false,
      },
      bridgePolicy: {
        enabled: !!detail.bridgePolicy?.enabled,
        allowedOrigins: Array.isArray(detail.bridgePolicy?.allowedOrigins) ? detail.bridgePolicy.allowedOrigins.join(',') : '',
        capabilities: Array.isArray(detail.bridgePolicy?.capabilities) ? detail.bridgePolicy.capabilities.join(',') : '',
      },
    })
    editingId.value = id
    modalVisible.value = true
  } catch {
    // list endpoint intentionally metadata-only; edit uses local fields when detail unavailable.
    editingId.value = id
    Object.assign(form, { name: item.name, description: item.description || '' })
    modalVisible.value = true
  }
}

const save = async () => {
  if (!form.name.trim()) return message.warning('模板名称不能为空')
  try {
    const payload: Record<string, any> = buildPayload(form)
    if (editingAppPackage.value) {
      payload.manifestUrl = String(form.manifestUrl || '').trim()
      payload.autoCheck = !!form.autoCheck
    }
    if (editingId.value) await api.patch(`api/v1/admin/channel-embed-tools/templates/${editingId.value}`, payload)
    else await api.post('api/v1/admin/channel-embed-tools/templates', payload)
    modalVisible.value = false
    await load()
    message.success('模板已保存')
  } catch (error: any) { message.error(error?.response?.data?.message || '保存失败') }
}

const exportTemplate = async (item: TemplateItem) => {
  if (item.origin !== 'platform') return
  const id = item.ref.replace(/^platform:/, '')
  try {
    const { data } = await api.get(`api/v1/admin/channel-embed-tools/templates/${id}`)
    const detail = data?.item || {}
    const payload = {
      type: 'sealchat.channel-embed-template',
      version: 1,
      sourceId: detail.id || id,
      template: buildPayload(detail),
    }
    const fileBase = String(detail.name || item.name || id).trim().replace(/[\\/:*?"<>|]+/g, '_') || id
    triggerBlobDownload(
      new Blob([JSON.stringify(payload, null, 2)], { type: 'application/json;charset=utf-8' }),
      `${fileBase}.channel-embed-template.json`,
    )
    message.success('模板已导出')
  } catch (error: any) {
    message.error(error?.response?.data?.message || error?.message || '导出失败')
  }
}

const triggerImport = () => {
  importFileInputRef.value?.click()
}

const findExistingTemplate = (sourceId: string, name: string) => {
  if (sourceId) {
    const byId = items.value.find((item) => item.origin === 'platform' && item.ref === `platform:${sourceId}`)
    if (byId) return byId
  }
  const normalizedName = name.trim().toLowerCase()
  const matches = items.value.filter((item) => item.origin === 'platform' && item.name.trim().toLowerCase() === normalizedName)
  if (matches.length > 1) throw new Error('存在多个同名平台模板，请使用包含 sourceId 的导出文件')
  return matches[0]
}

const handleImportFile = async (event: Event) => {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file) return
  try {
    const raw = JSON.parse(await file.text())
    if (raw?.type && raw.type !== 'sealchat.channel-embed-template') throw new Error('不是频道嵌入模板文件')
    if (raw?.version !== undefined && raw.version !== 1) throw new Error('不支持的模板文件版本')
    const source = raw?.template && typeof raw.template === 'object' ? raw.template : raw
    const payload = buildPayload(source)
    if (!payload.name) throw new Error('模板名称不能为空')
    if (!payload.url && !payload.embedCode) throw new Error('需要提供 URL 或嵌入代码')
    const sourceId = String(raw?.sourceId || raw?.id || source?.id || '').trim()
    const existing = findExistingTemplate(sourceId, payload.name)
    if (existing) {
      const id = existing.ref.replace(/^platform:/, '')
      await api.patch(`api/v1/admin/channel-embed-tools/templates/${id}`, payload)
      await load()
      message.success(`模板「${payload.name}」已覆盖`)
    } else {
      await api.post('api/v1/admin/channel-embed-tools/templates', payload)
      await load()
      message.success(`模板「${payload.name}」已导入`)
    }
  } catch (error: any) {
    message.error(error?.response?.data?.message || error?.message || '导入失败')
  } finally {
    input.value = ''
  }
}

// A Channel App ZIP either creates a new app template directly (no target) or
// is attached to an existing one; worlds import it as a world app and follow
// later package updates.
const packageFileInputRef = ref<HTMLInputElement | null>(null)
let packageTarget: TemplateItem | null = null
const triggerPackageUpload = (item: TemplateItem | null) => {
  packageTarget = item
  if (packageFileInputRef.value) {
    packageFileInputRef.value.value = ''
    packageFileInputRef.value.click()
  }
}
const handlePackageUpload = async (event: Event) => {
  const file = (event.target as HTMLInputElement).files?.[0]
  const target = packageTarget
  if (!file) return
  const body = new FormData()
  body.append('file', file)
  try {
    const url = target
      ? `api/v1/admin/channel-embed-tools/templates/${target.ref.replace(/^platform:/, '')}/package`
      : 'api/v1/admin/channel-embed-tools/templates/package'
    const resp = await api.post(url, body, { timeout: 120000 })
    await load()
    const label = `${resp.data?.appId || ''} ${resp.data?.version || ''}`.trim()
    message.success(target ? `已绑定应用包 ${label}` : `已创建平台应用 ${label}，各世界可在「添加应用」中启用`)
  } catch (error: any) {
    message.error(error?.response?.data?.message || '上传应用包失败')
  }
}

const onPlatformRemoteInstalled = async ({ appId, version, updated }: { appId: string; version?: string; updated: boolean }) => {
  remoteModalVisible.value = false
  await load()
  const label = `${appId || ''} ${version ? `v${version.replace(/^v/i, '')}` : ''}`.trim()
  message.success(updated ? `平台应用已更新：${label}` : `已创建平台应用 ${label}，各世界可在「添加应用」中启用`)
}

const checkTemplateUpdates = async (target?: TemplateItem) => {
  if (checkingUpdates.value) return
  if (!target && sourceHint.value) return message.info(sourceHint.value)
  checkingUpdates.value = true
  try {
    const templateId = target ? target.ref.replace(/^platform:/, '') : undefined
    const res = await platformAppTemplateApi.checkUpdates({ templateId, useMirror: true })
    await load()
    if (res.failed > 0) message.warning(`检查完成（${res.checked} 个，${res.failed} 个失败）`)
    else if (target) message.info(releaseLabel(items.value.find(item => item.ref === target.ref)?.update) || '当前已是最新版本')
    else {
      const count = updateTargets.value.filter(item => item.update?.batchEligible).length
      message.info(count ? `发现 ${count} 个可批量更新的应用` : batchHint(updateTargets.value))
    }
  } catch (error: any) {
    message.error(channelAppErrorMessage(error, '检查更新失败'))
  } finally {
    checkingUpdates.value = false
  }
}

const applyRemoteTemplateUpdate = (item: TemplateItem) => {
  const id = item.ref.replace(/^platform:/, '')
  const nextVer = item.update?.latestVersion ? ` v${item.update.latestVersion.replace(/^v/i, '')}` : ''
  dialog.info({
    title: `更新平台应用${nextVer}`,
    content: `将从远程清单下载最新应用包并更新「${item.name}」。所有跟随该模板的世界会自动切换代码，新增权限仍由各世界管理员审核。`,
    positiveText: '立即更新',
    negativeText: '取消',
    async onPositiveClick() {
      try {
        const res = await platformAppTemplateApi.updateFromUrl(id, { useMirror: true })
        await load()
        message.success(`已更新到 v${(res.version || '').replace(/^v/i, '')}`)
      } catch (error: any) {
        message.error(channelAppErrorMessage(error, '更新平台应用失败'))
      }
    },
  })
}

const rollbackTemplate = (item: TemplateItem) => {
  const id = item.ref.replace(/^platform:/, '')
  dialog.warning({
    title: '回滚平台应用版本',
    content: `确认将「${item.name}」回滚到上一次更新前的版本？所有跟随该模板的世界会同步切换。`,
    positiveText: '确认回滚',
    negativeText: '取消',
    async onPositiveClick() {
      try {
        const res = await platformAppTemplateApi.rollback(id)
        await load()
        message.success(`已回滚到 v${(res.version || '').replace(/^v/i, '')}`)
      } catch (error: any) {
        message.error(channelAppErrorMessage(error, '回滚失败'))
      }
    },
  })
}

const setArchived = (item: TemplateItem, archived: boolean) => {
  const id = item.ref.replace(/^platform:/, '')
  dialog.warning({ title: archived ? '归档模板' : '恢复模板', content: `确认${archived ? '归档' : '恢复'}「${item.name}」？`, positiveText: '确认', negativeText: '取消', async onPositiveClick() {
    try {
      await api.post(`api/v1/admin/channel-embed-tools/templates/${id}/${archived ? 'archive' : 'restore'}`)
      await load()
      message.success(archived ? '模板已归档' : '模板已恢复')
    } catch (error: any) { message.error(error?.response?.data?.message || '操作失败') }
  } })
}

const deleteTemplate = (item: TemplateItem) => {
  if (item.references) {
    message.warning(`模板仍被 ${item.references} 个频道引用，请先解除引用`)
    return
  }
  const id = item.ref.replace(/^platform:/, '')
  dialog.warning({
    title: '删除模板',
    content: `确认删除「${item.name}」？删除后不可恢复。`,
    positiveText: '删除',
    negativeText: '取消',
    async onPositiveClick() {
      try {
        await api.delete(`api/v1/admin/channel-embed-tools/templates/${id}`)
        await load()
        message.success('模板已删除')
      } catch (error: any) {
        message.error(error?.response?.data?.message || '删除失败')
      }
    },
  })
}

onMounted(load)
</script>

<template>
  <div class="admin-channel-embed-tools">
    <TemplateBackendDialog v-if="backendTemplate" :key="backendTemplate.ref" :template-id="backendTemplate.ref.slice(9)" :active="!!backendTemplate.enabled && !backendTemplate.archived" @close="backendTemplate = null" />
    <n-space justify="space-between" align="center" class="mb-3">
      <n-input v-model:value="searchText" clearable placeholder="搜索模板名称或描述" style="width: 280px" />
      <n-space>
        <n-button secondary :disabled="loading" @click="openEmbedSettings">嵌入设置</n-button>
        <n-button secondary :loading="checkingUpdates" :disabled="loading" @click="checkTemplateUpdates()">检查更新</n-button>
        <ChannelAppUpdates platform :targets="updateTargets" :source-hint="sourceHint" :disabled="loading || checkingUpdates" @refresh="load" />
        <n-button secondary @click="triggerImport">导入模板</n-button>
        <n-button secondary @click="openCreate">创建网页模板</n-button>
        <n-button type="primary" secondary @click="remoteModalVisible = true">从链接创建应用</n-button>
        <n-button type="primary" @click="triggerPackageUpload(null)">上传应用包创建</n-button>
      </n-space>
    </n-space>
    <input ref="importFileInputRef" type="file" accept=".json,application/json" class="template-import-input" @change="handleImportFile">
    <input ref="packageFileInputRef" type="file" accept=".zip,application/zip" class="template-import-input" @change="handlePackageUpload">
    <n-spin :show="loading">
      <n-data-table :columns="columns" :data="filteredItems" :bordered="false" />
    </n-spin>
    <n-modal
      v-model:show="settingsVisible"
      preset="card"
      title="嵌入设置"
      size="small"
      :closable="!settingsSaving"
      :mask-closable="!settingsSaving"
      :close-on-esc="!settingsSaving"
      style="width: min(420px, 94vw);"
    >
      <n-space align="center" :wrap="true">
        <span>嵌入代码大小上限</span>
        <n-input-number
          v-model:value="embedCodeSizeDraftKB"
          :min="16"
          :max="4096"
          :step="16"
          :precision="0"
          :disabled="settingsSaving"
          style="width: 150px"
        >
          <template #suffix>KB</template>
        </n-input-number>
      </n-space>
      <n-text tag="div" depth="3" class="embed-settings-hint">默认 128 KB，适用于频道自定义嵌入和平台模板的 HTML 代码，保存后生效。</n-text>
      <template #footer>
        <n-space justify="end">
          <n-button :disabled="settingsSaving" @click="settingsVisible = false">取消</n-button>
          <n-button type="primary" :loading="settingsSaving" :disabled="embedCodeSizeDraftKB == null" @click="saveEmbedSettings">保存设置</n-button>
        </n-space>
      </template>
    </n-modal>
    <n-modal v-model:show="modalVisible" preset="card" :title="editingAppPackage ? '平台应用' : '平台网页模板'" style="width: min(720px, 94vw);">
      <n-form label-placement="left" label-width="110">
        <n-form-item label="名称"><n-input v-model:value="form.name" /></n-form-item>
        <n-form-item label="描述"><n-input v-model:value="form.description" type="textarea" /></n-form-item>
        <n-alert v-if="editingAppPackage" type="info" :bordered="false" class="mb-3">
          应用代码来自应用包，权限由各世界的世界管理员审核；需要换代码请使用「上传 ZIP 更新」或绑定远程更新链接。
        </n-alert>
        <template v-if="editingAppPackage">
          <n-form-item label="远程更新链接">
            <n-input v-model:value="form.manifestUrl" clearable placeholder="https://github.com/owner/repo/releases/latest/download/sealchat-app.json" />
          </n-form-item>
          <n-form-item label="自动检查更新">
            <n-switch v-model:value="form.autoCheck" />
          </n-form-item>
        </template>
        <template v-if="!editingAppPackage">
        <n-form-item label="URL"><n-input v-model:value="form.url" /></n-form-item>
        <n-form-item label="嵌入代码">
          <n-space vertical size="small" style="width: 100%;">
            <input
              ref="templateHtmlFileInputRef"
              type="file"
              accept=".html,.htm,text/html"
              hidden
              @change="handleTemplateHtmlUpload"
            />
            <n-button size="small" secondary @click="triggerTemplateHtmlUpload">上传HTML文件</n-button>
            <n-input v-model:value="form.embedCode" type="textarea" :rows="4" />
          </n-space>
        </n-form-item>
        </template>
        <n-form-item label="宽 × 高"><n-space><n-input-number v-model:value="form.defaultWidth" :min="1" /><n-input-number v-model:value="form.defaultHeight" :min="1" /></n-space></n-form-item>
        <n-form-item label="默认状态">
          <n-space size="small" :wrap="true">
            <n-switch v-model:value="form.defaultCollapsed">
              <template #checked>折叠</template>
              <template #unchecked>展开</template>
            </n-switch>
            <n-switch v-model:value="form.defaultFloating">
              <template #checked>弹出</template>
              <template #unchecked>面板</template>
            </n-switch>
            <n-switch v-model:value="form.allowPopout">
              <template #checked>允许弹出</template>
              <template #unchecked>禁止弹出</template>
            </n-switch>
          </n-space>
        </n-form-item>
        <template v-if="!editingAppPackage">
        <n-form-item label="网页呈现">
          <WebPresentationFields :model-value="form.presentation" scope-hint="模板默认值，频道可覆盖" style="width: 100%" @update:model-value="updatePresentation" />
        </n-form-item>
        <n-form-item label="媒体">
          <n-space size="small" :wrap="true">
            <n-switch v-model:value="form.mediaOptions.allowAudio">
              <template #checked>允许音频</template>
              <template #unchecked>禁用音频</template>
            </n-switch>
            <n-switch v-model:value="form.mediaOptions.allowVideo">
              <template #checked>允许视频</template>
              <template #unchecked>禁用视频</template>
            </n-switch>
            <n-switch v-model:value="form.mediaOptions.autoPlay">
              <template #checked>自动播放</template>
              <template #unchecked>手动播放</template>
            </n-switch>
          </n-space>
        </n-form-item>
        <n-form-item label="Bridge API开关">
          <n-switch v-model:value="form.bridgePolicy.enabled">
            <template #checked>启用</template>
            <template #unchecked>关闭</template>
          </n-switch>
        </n-form-item>
        <n-form-item label="允许来源"><n-input v-model:value="form.bridgePolicy.allowedOrigins" placeholder="以逗号分隔，例如 https://example.com" /></n-form-item>
        <n-form-item label="能力列表">
          <n-space vertical size="small">
            <n-input v-model:value="form.bridgePolicy.capabilities" placeholder="以逗号分隔，例如 resize,fullscreen" />
            <n-checkbox
              :checked="hasBridgeCapability('attachments.upload')"
              @update:checked="setImageUploadCapability"
            >
              上传图片附件（attachments.upload）
            </n-checkbox>
          </n-space>
        </n-form-item>
        </template>
      </n-form>
      <template #footer><n-space justify="end"><n-button @click="modalVisible = false">取消</n-button><n-button type="primary" @click="save">保存</n-button></n-space></template>
    </n-modal>
    <n-modal v-model:show="remoteModalVisible" preset="card" title="从链接创建或更新平台应用" style="width: min(600px, 96vw);">
      <ChannelAppRemoteInstall
        v-if="remoteModalVisible"
        mode="platform"
        cancel-text="取消"
        @cancel="remoteModalVisible = false"
        @installed-platform="onPlatformRemoteInstalled"
      />
    </n-modal>
  </div>
</template>

<style scoped>
.embed-settings-hint {
  margin-top: 8px;
  font-size: 12px;
}

.template-import-input {
  display: none;
}

.admin-channel-embed-tools :deep(.n-switch) {
  flex-shrink: 0;
}
</style>
