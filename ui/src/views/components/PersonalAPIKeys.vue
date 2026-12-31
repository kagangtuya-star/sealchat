<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { NIcon, NPopconfirm, NTag, useMessage } from 'naive-ui'
import {
  AlertTriangle,
  ArrowLeft,
  ChevronDown,
  ChevronRight,
  Copy,
  Edit,
  Link,
  Plus,
  Refresh,
  Search,
  Trash,
} from '@vicons/tabler'
import { useUserStore } from '@/stores/user'
import { mcpOAuth, personalAPIKeys, type MCPOAuthGrant, type PersonalAPIKey, type PersonalAPIKeyCatalog } from '@/api/mcp'
import { copyTextWithFallback } from '@/utils/clipboard'
import { filterAndGroupScopes, type ScopeFilterMode } from './personalAPIKeyScopes'

const props = withDefaults(defineProps<{
  embedded?: boolean
}>(), {
  embedded: false,
})

const emit = defineEmits<{ close: [] }>()
const user = useUserStore()
const message = useMessage()

const catalog = ref<PersonalAPIKeyCatalog | null>(null)
const grants = ref<MCPOAuthGrant[]>([])
const grantLoadFailed = ref(false)
const busy = ref(false)

const activeSection = ref<'keys' | 'oauth'>('keys')
const editorOpen = ref(false)
const name = ref('')
const scopes = ref<string[]>([])
const neverExpires = ref(false)
const editingID = ref('')
const plainKey = ref('')
const secretAlertRef = ref<HTMLElement | null>(null)

const scopeQuery = ref('')
const scopeFilter = ref<ScopeFilterMode>('available')
const expandedGroups = ref<Record<string, boolean>>({})
const expandedKeyScopes = ref<Record<string, boolean>>({})
const expandedGrantScopes = ref<Record<string, boolean>>({})

const MAX_COLLAPSED_SCOPE_CHIPS = 4
let epoch = 0

const endpoint = computed(() => catalog.value ? new URL(catalog.value.path, window.location.origin).href : '')
const allowedScopeSet = computed(() => new Set(catalog.value?.allowedScopes || []))
const allScopes = computed(() => catalog.value?.catalog || [])
const keyItems = computed(() => catalog.value?.items || [])
const activeKeyCount = computed(() => keyItems.value.filter(item => !item.revokedAt).length)
const activeGrantCount = computed(() => grants.value.filter(item => !item.revokedAt).length)

const availableFilterCount = computed(() => {
  const selectedSet = new Set(scopes.value)
  return allScopes.value.filter(scope => allowedScopeSet.value.has(scope.id) || selectedSet.has(scope.id)).length
})

const groupedScopes = computed(() => filterAndGroupScopes({
  catalog: allScopes.value,
  allowedScopes: catalog.value?.allowedScopes || [],
  selectedScopes: scopes.value,
  filter: scopeFilter.value,
  query: scopeQuery.value,
}))

const selectedExtraScopes = computed(() => {
  const selectedSet = new Set(scopes.value)
  return allScopes.value.filter(scope => scope.extra && selectedSet.has(scope.id))
})

const isSearchingScopes = computed(() => scopeQuery.value.trim().length > 0)

const isGroupExpanded = (groupKey: string) => isSearchingScopes.value || Boolean(expandedGroups.value[groupKey])

const toggleGroup = (groupKey: string) => {
  if (isSearchingScopes.value) return
  expandedGroups.value = {
    ...expandedGroups.value,
    [groupKey]: !expandedGroups.value[groupKey],
  }
}

const setAllGroupsExpanded = (expanded: boolean) => {
  const next: Record<string, boolean> = {}
  for (const group of groupedScopes.value) {
    next[group.key] = expanded
  }
  expandedGroups.value = next
}

const initGroupExpansion = () => {
  const groups = groupedScopes.value
  const totalItems = groups.reduce((sum, group) => sum + group.items.length, 0)
  const next: Record<string, boolean> = {}
  if (totalItems <= 10) {
    for (const group of groups) next[group.key] = true
  } else {
    const firstWithSelected = groups.find(group => group.selectedCount > 0)
    const targetKey = (editingID.value && firstWithSelected ? firstWithSelected.key : groups[0]?.key) || ''
    for (const group of groups) next[group.key] = group.key === targetKey
  }
  expandedGroups.value = next
}

const resetSecret = () => { plainKey.value = '' }

const resetDraft = () => {
  name.value = ''
  editingID.value = ''
  neverExpires.value = false
  scopes.value = (catalog.value?.allowedScopes || []).filter(scope => scope.endsWith(':read'))
}

const selectReadOnlyScopes = () => {
  const preservedDisabled = editingID.value
    ? scopes.value.filter(scope => !allowedScopeSet.value.has(scope))
    : []
  const readAllowed = (catalog.value?.allowedScopes || []).filter(scope => scope.endsWith(':read'))
  scopes.value = Array.from(new Set([...preservedDisabled, ...readAllowed]))
}

const clearSelectableScopes = () => {
  scopes.value = []
}

const isScopeDisabled = (scopeId: string) =>
  busy.value || (!allowedScopeSet.value.has(scopeId) && (!editingID.value || !scopes.value.includes(scopeId)))

const focusSecretBanner = async () => {
  await nextTick()
  secretAlertRef.value?.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
}

const reportError = (error: unknown) => {
  const text = (error as { response?: { data?: { message?: string } } })?.response?.data?.message
  message.error(text || '个人 Key 操作失败')
}

const load = async (generation: number) => {
  const [response, connections] = await Promise.allSettled([personalAPIKeys.list(), mcpOAuth.grants()])
  if (generation !== epoch) return
  if (response.status === 'fulfilled') catalog.value = response.value.data
  grantLoadFailed.value = connections.status === 'rejected'
  if (connections.status === 'fulfilled') grants.value = connections.value.data.items
  else reportError(connections.reason)
  // A failed OAuth list must not disable the existing PAT management area.
  if (response.status === 'rejected') throw response.reason
}

watch(() => [user.info.id, user.token], async () => {
  const generation = ++epoch
  resetSecret()
  catalog.value = null
  grants.value = []
  grantLoadFailed.value = false
  editorOpen.value = false
  scopeQuery.value = ''
  expandedKeyScopes.value = {}
  expandedGrantScopes.value = {}
  resetDraft()
  busy.value = true
  try {
    await load(generation)
    if (generation === epoch) resetDraft()
  } catch (error) {
    if (generation === epoch) reportError(error)
  } finally {
    if (generation === epoch) busy.value = false
  }
}, { immediate: true })

onBeforeUnmount(() => { ++epoch; resetSecret() })

const startCreate = () => {
  if (busy.value || !catalog.value?.enabled) return
  resetSecret()
  resetDraft()
  scopeQuery.value = ''
  scopeFilter.value = (catalog.value.allowedScopes || []).length > 0 ? 'available' : 'all'
  activeSection.value = 'keys'
  editorOpen.value = true
  initGroupExpansion()
}

const edit = (key: PersonalAPIKey) => {
  if (busy.value || !catalog.value?.enabled) return
  resetSecret()
  editingID.value = key.id
  name.value = key.name
  scopes.value = [...key.scopes]
  neverExpires.value = false
  scopeQuery.value = ''
  scopeFilter.value = (catalog.value.allowedScopes || []).length > 0 ? 'available' : 'all'
  activeSection.value = 'keys'
  editorOpen.value = true
  initGroupExpansion()
}

const cancelEdit = () => {
  resetDraft()
  scopeQuery.value = ''
  editorOpen.value = false
}

const save = async () => {
  const generation = epoch
  if (busy.value || !catalog.value?.enabled || !name.value.trim()) return
  const wasEditing = Boolean(editingID.value)
  busy.value = true
  resetSecret()
  try {
    let createdToken = ''
    if (editingID.value) {
      await personalAPIKeys.update(editingID.value, { name: name.value, scopes: [...scopes.value] })
    } else {
      const response = await personalAPIKeys.create({ name: name.value, scopes: [...scopes.value], neverExpires: neverExpires.value })
      createdToken = response.data.token
      if (generation === epoch) plainKey.value = createdToken
    }
    await load(generation)
    if (generation === epoch) {
      resetDraft()
      editorOpen.value = false
      message.success(wasEditing ? 'Key 名称和授权已更新' : 'API Key 已创建')
      if (createdToken) void focusSecretBanner()
    }
  } catch (error) {
    if (generation === epoch) reportError(error)
  } finally {
    if (generation === epoch) busy.value = false
  }
}

const mutate = async (key: PersonalAPIKey, rotate: boolean) => {
  if (busy.value || (rotate && !catalog.value?.enabled)) return
  const generation = epoch
  busy.value = true
  resetSecret()
  try {
    let rotatedToken = ''
    if (rotate) {
      const response = await personalAPIKeys.rotate(key.id)
      rotatedToken = response.data.token
      if (generation === epoch) plainKey.value = rotatedToken
    } else {
      await personalAPIKeys.revoke(key.id)
    }
    await load(generation)
    if (generation === epoch) {
      if (editingID.value === key.id) {
        resetDraft()
        editorOpen.value = false
      }
      message.success(rotate ? 'Key 已轮换，旧 Key 已立即失效' : 'Key 已撤销')
      if (rotatedToken) void focusSecretBanner()
    }
  } catch (error) {
    if (generation === epoch) reportError(error)
  } finally {
    if (generation === epoch) busy.value = false
  }
}

const copy = async () => {
  const copied = await copyTextWithFallback(plainKey.value)
  if (copied) message.success('已复制 Key')
  else message.error('无法访问剪贴板，请选中下方 Key 手动复制')
}

const copyEndpoint = async () => {
  if (!endpoint.value) return
  const copied = await copyTextWithFallback(endpoint.value)
  if (copied) message.success('MCP 地址已复制')
  else message.error('复制失败，请长按地址手动复制')
}

const revokeGrant = async (grant: MCPOAuthGrant) => {
  if (busy.value || grant.revokedAt) return
  const generation = epoch
  busy.value = true
  try {
    await mcpOAuth.revoke(grant.id)
    await load(generation)
    if (generation === epoch) message.success('OAuth 连接已撤销')
  } catch (error) {
    if (generation === epoch) reportError(error)
  } finally {
    if (generation === epoch) busy.value = false
  }
}

const grantStatus = (grant: MCPOAuthGrant) =>
  grant.revokedAt ? '已撤销' : new Date(grant.refreshExpiresAt).getTime() <= Date.now() ? '已到期' : '已连接'

const grantStatusTagType = (grant: MCPOAuthGrant): 'default' | 'warning' | 'success' => {
  if (grant.revokedAt) return 'default'
  if (new Date(grant.refreshExpiresAt).getTime() <= Date.now()) return 'warning'
  return 'success'
}

const visibleScopesFor = (list: string[], expandedMap: Record<string, boolean>, id: string) =>
  expandedMap[id] ? list : list.slice(0, MAX_COLLAPSED_SCOPE_CHIPS)

const toggleExpandedKeyScopes = (id: string) => {
  expandedKeyScopes.value = { ...expandedKeyScopes.value, [id]: !expandedKeyScopes.value[id] }
}

const toggleExpandedGrantScopes = (id: string) => {
  expandedGrantScopes.value = { ...expandedGrantScopes.value, [id]: !expandedGrantScopes.value[id] }
}

const close = () => { ++epoch; resetSecret(); emit('close') }
const formatDate = (value: string | null) => value ? new Date(value).toLocaleDateString() : '不过期'
</script>

<template>
  <section class="personal-keys" :class="{ 'personal-keys--embedded': props.embedded }" aria-label="Personal API Key 与 MCP 管理">
    <div v-if="!props.embedded" class="personal-keys__top-bar">
      <h3>Personal API Keys / MCP</h3>
      <n-button size="small" @click="close">关闭 Key 管理</n-button>
    </div>

    <div v-if="catalog" class="personal-keys__endpoint-card">
      <div class="personal-keys__endpoint-head">
        <span class="personal-keys__endpoint-label">
          <n-icon :component="Link" :size="15" />
          <span>MCP 接入地址</span>
        </span>
        <n-tag size="small" :bordered="false" :type="catalog.enabled ? 'success' : 'default'">
          {{ catalog.enabled ? '平台已开放' : '平台已关闭' }}
        </n-tag>
      </div>
      <div class="personal-keys__endpoint-row">
        <code class="personal-keys__endpoint-url">{{ endpoint }}</code>
        <n-button size="tiny" secondary class="personal-keys__copy-btn" @click="copyEndpoint">
          <template #icon><n-icon :component="Copy" :size="14" /></template>
          复制地址
        </n-button>
      </div>
    </div>

    <n-alert v-if="catalog && !catalog.enabled" type="info" class="personal-keys__banner">
      平台 MCP 已关闭。仍可查看和撤销已有 Key 和 OAuth 连接。
    </n-alert>

    <div v-if="plainKey" ref="secretAlertRef" class="personal-keys__secret-wrap">
      <n-alert type="warning" title="请立即保存完整 API Key" class="personal-keys__secret">
        <p class="personal-keys__secret-desc">完整 Key 仅此次显示，关闭或离开后无法再次读取；请妥善保存在你的凭证管理工具中。</p>
        <n-input
          :value="plainKey"
          readonly
          type="textarea"
          :autosize="{ minRows: 2, maxRows: 4 }"
          aria-label="本次创建或轮换的完整 Key"
        />
        <div class="personal-keys__secret-actions">
          <n-button type="primary" size="small" @click="copy">
            <template #icon><n-icon :component="Copy" :size="14" /></template>
            复制 Key
          </n-button>
          <n-button size="small" @click="resetSecret">清除明文</n-button>
        </div>
      </n-alert>
    </div>

    <n-spin :show="busy">
      <!-- Dedicated Create / Edit Key Sub-view -->
      <div v-if="editorOpen && catalog?.enabled" class="personal-keys__editor">
        <div class="personal-keys__editor-head">
          <n-button size="small" quaternary class="personal-keys__back-btn" @click="cancelEdit">
            <template #icon><n-icon :component="ArrowLeft" :size="16" /></template>
            返回列表
          </n-button>
          <div class="personal-keys__editor-title">
            <strong>{{ editingID ? '编辑 API Key' : '新建 API Key' }}</strong>
            <span class="personal-keys__editor-count">已选 {{ scopes.length }} 项权限</span>
          </div>
        </div>

        <div class="personal-keys__form-section">
          <label class="personal-keys__field">
            <span class="personal-keys__field-label">Key 名称</span>
            <n-input
              v-model:value="name"
              placeholder="例如：我的桌面客户端 / Claude Code"
              :maxlength="100"
              :disabled="busy"
              autocomplete="off"
            />
          </label>

          <div v-if="!editingID" class="personal-keys__expiry-row">
            <n-checkbox v-model:checked="neverExpires" :disabled="busy">
              明确选择不过期（默认有效期 90 天）
            </n-checkbox>
          </div>
        </div>

        <div class="personal-keys__scope-panel">
          <div class="personal-keys__scope-head">
            <div class="personal-keys__scope-title-row">
              <span class="personal-keys__field-label">授权权限（Scopes）</span>
              <div class="personal-keys__scope-quick">
                <n-button size="tiny" quaternary :disabled="busy" @click="selectReadOnlyScopes">默认只读</n-button>
                <n-button size="tiny" quaternary :disabled="busy || scopes.length === 0" @click="clearSelectableScopes">清空</n-button>
              </div>
            </div>
            <p class="personal-keys__hint">
              默认仅选择平台当前开放的只读权限。灰色项表示平台未开放，并非你的账号权限不足；写入与额外授权需主动勾选，实际业务权限仍实时校验。
            </p>
          </div>

          <div class="personal-keys__scope-toolbar">
            <n-input
              v-model:value="scopeQuery"
              size="small"
              clearable
              placeholder="搜索权限名称、说明或 ID…"
            >
              <template #prefix><n-icon :component="Search" :size="14" /></template>
            </n-input>

            <div class="personal-keys__scope-controls">
              <div class="personal-keys__filter-pills" role="group" aria-label="权限筛选">
                <button
                  type="button"
                  class="personal-keys__pill"
                  :class="{ 'is-active': scopeFilter === 'available' }"
                  @click="scopeFilter = 'available'"
                >
                  可用 ({{ availableFilterCount }})
                </button>
                <button
                  type="button"
                  class="personal-keys__pill"
                  :class="{ 'is-active': scopeFilter === 'selected' }"
                  @click="scopeFilter = 'selected'"
                >
                  已选 ({{ scopes.length }})
                </button>
                <button
                  type="button"
                  class="personal-keys__pill"
                  :class="{ 'is-active': scopeFilter === 'all' }"
                  @click="scopeFilter = 'all'"
                >
                  全部 ({{ allScopes.length }})
                </button>
              </div>
              <div v-if="!isSearchingScopes && groupedScopes.length > 1" class="personal-keys__expand-controls">
                <n-button size="tiny" text @click="setAllGroupsExpanded(true)">展开</n-button>
                <span class="personal-keys__dot">·</span>
                <n-button size="tiny" text @click="setAllGroupsExpanded(false)">收起</n-button>
              </div>
            </div>
          </div>

          <n-checkbox-group v-model:value="scopes">
            <div v-if="groupedScopes.length === 0" class="personal-keys__scope-empty">
              没有匹配的权限项{{ scopeFilter === 'available' ? '，可切换到「全部」查看平台未开放项' : '' }}
            </div>
            <div v-else class="personal-keys__scope-groups">
              <div v-for="group in groupedScopes" :key="group.key" class="personal-keys__scope-group">
                <button
                  type="button"
                  class="personal-keys__scope-group-head"
                  :aria-expanded="isGroupExpanded(group.key)"
                  @click="toggleGroup(group.key)"
                >
                  <n-icon :component="isGroupExpanded(group.key) ? ChevronDown : ChevronRight" :size="15" class="personal-keys__group-chevron" />
                  <div class="personal-keys__group-meta">
                    <span class="personal-keys__group-name">{{ group.label }}</span>
                    <span class="personal-keys__group-desc">{{ group.description }}</span>
                  </div>
                  <span class="personal-keys__group-badge" :class="{ 'has-selected': group.selectedCount > 0 }">
                    {{ group.selectedCount }}/{{ group.items.length }}
                  </span>
                </button>

                <div v-if="isGroupExpanded(group.key)" class="personal-keys__scope-grid">
                  <div
                    v-for="scope in group.items"
                    :key="scope.id"
                    class="personal-keys__scope-item"
                    :class="{
                      'is-selected': scopes.includes(scope.id),
                      'is-unavailable': !allowedScopeSet.has(scope.id),
                      'is-extra': scope.extra,
                    }"
                  >
                    <n-checkbox :value="scope.id" :disabled="isScopeDisabled(scope.id)" class="personal-keys__scope-checkbox">
                      <div class="personal-keys__scope-body">
                        <span class="personal-keys__scope-desc">{{ scope.description }}</span>
                        <span class="personal-keys__scope-tags">
                          <code class="personal-keys__scope-id">{{ scope.id }}</code>
                          <span v-if="scope.extra" class="personal-keys__tag personal-keys__tag--extra">额外授权</span>
                          <span v-if="!allowedScopeSet.has(scope.id)" class="personal-keys__tag personal-keys__tag--muted">平台未开放</span>
                        </span>
                      </div>
                    </n-checkbox>
                  </div>
                </div>
              </div>
            </div>
          </n-checkbox-group>

          <n-alert v-if="selectedExtraScopes.length > 0" type="warning" class="personal-keys__risk-alert">
            <template #icon><n-icon :component="AlertTriangle" /></template>
            已选择 {{ selectedExtraScopes.length }} 项额外授权（{{ selectedExtraScopes.map(item => item.id).join('、') }}）。其中 battle_report:generate 会调用原生 AI 且可能计费，clue:publish 会改变其他用户可见的线索。
          </n-alert>
          <p v-else class="personal-keys__hint personal-keys__risk-note">
            提示：battle_report:generate 会调用原生 AI，可能计费并创建世界共享战报；clue:publish 会改变其他用户可见的线索。
          </p>
        </div>

        <div class="personal-keys__editor-footer">
          <n-button :disabled="busy" @click="cancelEdit">取消</n-button>
          <n-button
            type="primary"
            :loading="busy"
            :disabled="busy || !name.trim() || !catalog.enabled"
            @click="save"
          >
            {{ editingID ? '保存名称和授权' : '创建 Key' }}
          </n-button>
        </div>
      </div>

      <!-- List View: API Keys | OAuth Connections -->
      <template v-else>
        <div class="personal-keys__subnav" role="tablist" aria-label="MCP 凭证类型">
          <button
            type="button"
            role="tab"
            class="personal-keys__subtab"
            :aria-selected="activeSection === 'keys'"
            :class="{ 'is-active': activeSection === 'keys' }"
            @click="activeSection = 'keys'"
          >
            <span>API Keys</span>
            <span class="personal-keys__subtab-count">{{ activeKeyCount }}</span>
          </button>
          <button
            type="button"
            role="tab"
            class="personal-keys__subtab"
            :aria-selected="activeSection === 'oauth'"
            :class="{ 'is-active': activeSection === 'oauth' }"
            @click="activeSection = 'oauth'"
          >
            <span>OAuth 连接</span>
            <span class="personal-keys__subtab-count">{{ activeGrantCount }}</span>
          </button>
        </div>

        <!-- Tab 1: Personal API Keys -->
        <div v-if="activeSection === 'keys'" class="personal-keys__list-view">
          <div class="personal-keys__section-bar">
            <div class="personal-keys__section-info">
              <span class="personal-keys__section-title">个人 API 密钥</span>
              <span class="personal-keys__section-sub">用于本地客户端、脚本或支持 Bearer Token 的 MCP 工具</span>
            </div>
            <n-button
              v-if="catalog?.enabled"
              type="primary"
              size="small"
              :disabled="busy"
              class="personal-keys__create-btn"
              @click="startCreate"
            >
              <template #icon><n-icon :component="Plus" :size="15" /></template>
              新建 Key
            </n-button>
          </div>

          <div v-if="catalog && keyItems.length === 0" class="personal-keys__empty">
            <p>暂无 Personal API Key</p>
            <n-button v-if="catalog.enabled" type="primary" size="small" :disabled="busy" @click="startCreate">
              <template #icon><n-icon :component="Plus" :size="15" /></template>
              创建第一个 Key
            </n-button>
          </div>

          <div v-else class="personal-keys__card-list">
            <article
              v-for="key in keyItems"
              :key="key.id"
              class="personal-keys__card"
              :class="{ 'is-revoked': Boolean(key.revokedAt) }"
            >
              <div class="personal-keys__card-head">
                <div class="personal-keys__card-title-wrap">
                  <strong class="personal-keys__card-name">{{ key.name }}</strong>
                  <code class="personal-keys__card-tail">···{{ key.tail }}</code>
                </div>
                <n-tag
                  size="small"
                  :bordered="false"
                  :type="key.revokedAt ? 'default' : 'success'"
                  class="personal-keys__card-status"
                >
                  {{ key.revokedAt ? '已撤销' : `到期：${formatDate(key.expiresAt)}` }}
                </n-tag>
              </div>

              <div class="personal-keys__card-scopes">
                <template v-if="key.scopes.length > 0">
                  <code
                    v-for="scopeId in visibleScopesFor(key.scopes, expandedKeyScopes, key.id)"
                    :key="scopeId"
                    class="personal-keys__scope-chip"
                  >{{ scopeId }}</code>
                  <button
                    v-if="key.scopes.length > MAX_COLLAPSED_SCOPE_CHIPS"
                    type="button"
                    class="personal-keys__chip-toggle"
                    @click="toggleExpandedKeyScopes(key.id)"
                  >
                    {{ expandedKeyScopes[key.id] ? '收起' : `+${key.scopes.length - MAX_COLLAPSED_SCOPE_CHIPS} 项` }}
                  </button>
                </template>
                <span v-else class="personal-keys__card-muted">仅基础发现能力</span>
              </div>

              <div class="personal-keys__card-meta">
                <span>创建：{{ formatDate(key.createdAt) }}</span>
                <span>最近使用：{{ key.lastUsedAt ? formatDate(key.lastUsedAt) : '尚未使用' }}</span>
              </div>

              <div
                v-if="!key.revokedAt"
                class="personal-keys__card-actions"
                :class="{ 'personal-keys__card-actions--single': !catalog?.enabled }"
              >
                <n-button v-if="catalog?.enabled" size="small" secondary :disabled="busy" @click="edit(key)">
                  <template #icon><n-icon :component="Edit" :size="14" /></template>
                  编辑
                </n-button>
                <NPopconfirm v-if="catalog?.enabled" positive-text="确认轮换" negative-text="取消" @positive-click="mutate(key, true)">
                  <template #trigger>
                    <n-button size="small" secondary :disabled="busy">
                      <template #icon><n-icon :component="Refresh" :size="14" /></template>
                      轮换
                    </n-button>
                  </template>
                  轮换后将生成新 Key，旧 Key 会立即失效，确定轮换？
                </NPopconfirm>
                <NPopconfirm positive-text="确认撤销" negative-text="取消" @positive-click="mutate(key, false)">
                  <template #trigger>
                    <n-button size="small" type="error" secondary :disabled="busy">
                      <template #icon><n-icon :component="Trash" :size="14" /></template>
                      撤销
                    </n-button>
                  </template>
                  撤销后此 Key 将立即失效且无法恢复，确定撤销？
                </NPopconfirm>
              </div>
            </article>
          </div>
        </div>

        <!-- Tab 2: OAuth Connections -->
        <div v-else class="personal-keys__oauth-view" aria-label="OAuth 连接管理">
          <div class="personal-keys__section-bar">
            <div class="personal-keys__section-info">
              <span class="personal-keys__section-title">已授权的 OAuth 应用</span>
              <span class="personal-keys__section-sub">通过 OAuth 方式接入 SealChat MCP 的第三方客户端</span>
            </div>
          </div>

          <n-alert v-if="grantLoadFailed" type="warning" class="personal-keys__banner">
            OAuth 连接暂时无法读取，不影响 API Key 的查看与管理。
          </n-alert>

          <div v-else-if="!grants.length" class="personal-keys__empty">
            <p>暂无 OAuth 连接</p>
          </div>

          <div v-else class="personal-keys__card-list">
            <article
              v-for="grant in grants"
              :key="grant.id"
              class="personal-keys__card"
              :class="{ 'is-revoked': Boolean(grant.revokedAt) }"
            >
              <div class="personal-keys__card-head">
                <strong class="personal-keys__card-name">{{ grant.client }}</strong>
                <n-tag size="small" :bordered="false" :type="grantStatusTagType(grant)" class="personal-keys__card-status">
                  {{ grantStatus(grant) }}
                </n-tag>
              </div>

              <div class="personal-keys__card-scopes">
                <template v-if="grant.scopes.length > 0">
                  <code
                    v-for="scopeId in visibleScopesFor(grant.scopes, expandedGrantScopes, grant.id)"
                    :key="scopeId"
                    class="personal-keys__scope-chip"
                  >{{ scopeId }}</code>
                  <button
                    v-if="grant.scopes.length > MAX_COLLAPSED_SCOPE_CHIPS"
                    type="button"
                    class="personal-keys__chip-toggle"
                    @click="toggleExpandedGrantScopes(grant.id)"
                  >
                    {{ expandedGrantScopes[grant.id] ? '收起' : `+${grant.scopes.length - MAX_COLLAPSED_SCOPE_CHIPS} 项` }}
                  </button>
                </template>
                <span v-else class="personal-keys__card-muted">仅基础发现能力</span>
              </div>

              <div class="personal-keys__card-meta">
                <span>创建：{{ formatDate(grant.createdAt) }}</span>
                <span>最近使用：{{ grant.lastUsedAt ? formatDate(grant.lastUsedAt) : '尚未使用' }}</span>
                <span>刷新授权到期：{{ formatDate(grant.refreshExpiresAt) }}</span>
              </div>

              <div v-if="!grant.revokedAt" class="personal-keys__card-actions personal-keys__card-actions--single">
                <NPopconfirm positive-text="确认撤销" negative-text="取消" @positive-click="revokeGrant(grant)">
                  <template #trigger>
                    <n-button size="small" type="error" secondary :disabled="busy">
                      <template #icon><n-icon :component="Trash" :size="14" /></template>
                      撤销连接
                    </n-button>
                  </template>
                  撤销后此连接立即失效，需要在客户端中重新连接并授权。
                </NPopconfirm>
              </div>
            </article>
          </div>
        </div>
      </template>
    </n-spin>
  </section>
</template>

<style scoped>
.personal-keys {
  width: 100%;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 12px;
  color: var(--sc-text-primary);
}

.personal-keys__top-bar {
  position: sticky;
  top: 0;
  z-index: 4;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 8px 0;
  background-color: var(--sc-bg-surface, var(--n-color, #fff));
  border-bottom: 1px solid var(--sc-border-mute, rgba(15, 23, 42, 0.1));
}

.personal-keys__top-bar h3 {
  margin: 0;
  font-size: 15px;
  font-weight: 600;
}

.personal-keys__endpoint-card {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 10px 12px;
  border-radius: 10px;
  border: 1px solid var(--sc-border-mute, rgba(15, 23, 42, 0.12));
  background-color: var(--sc-bg-elevated, var(--sc-bg-layer, rgba(148, 163, 184, 0.08)));
}

.personal-keys__endpoint-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  flex-wrap: wrap;
}

.personal-keys__endpoint-label {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  font-weight: 600;
  color: var(--sc-text-secondary);
}

.personal-keys__endpoint-row {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.personal-keys__endpoint-url {
  flex: 1 1 auto;
  min-width: 0;
  padding: 5px 8px;
  border-radius: 6px;
  font-family: var(--sc-code-font, ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace);
  font-size: 12px;
  line-height: 1.4;
  overflow-wrap: anywhere;
  color: var(--sc-text-primary);
  background-color: var(--sc-bg-input, var(--sc-bg-surface, rgba(15, 23, 42, 0.04)));
  border: 1px solid var(--sc-border-mute, rgba(15, 23, 42, 0.1));
}

.personal-keys__copy-btn {
  flex: 0 0 auto;
}

.personal-keys__banner {
  margin: 0;
}

.personal-keys__secret-wrap {
  scroll-margin-top: 12px;
}

.personal-keys__secret-desc {
  margin: 0 0 8px;
  font-size: 12px;
  line-height: 1.5;
}

.personal-keys__secret-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 10px;
}

/* Sub-tabs: API Keys / OAuth */
.personal-keys__subnav {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 6px;
  padding: 4px;
  border-radius: 10px;
  background-color: var(--sc-bg-elevated, rgba(148, 163, 184, 0.12));
  border: 1px solid var(--sc-border-mute, rgba(15, 23, 42, 0.1));
}

.personal-keys__subtab {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  padding: 7px 10px;
  border: 0;
  border-radius: 7px;
  background: transparent;
  color: var(--sc-text-secondary);
  font-size: 13px;
  font-weight: 500;
  cursor: pointer;
  transition: background-color 0.18s ease, color 0.18s ease, box-shadow 0.18s ease;
}

.personal-keys__subtab.is-active {
  background-color: var(--sc-bg-surface, var(--n-color, #fff));
  color: var(--sc-text-primary);
  font-weight: 600;
  box-shadow: 0 1px 3px rgba(15, 23, 42, 0.1);
}

.personal-keys__subtab-count {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 20px;
  height: 18px;
  padding: 0 6px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 600;
  background-color: var(--sc-chip-bg, rgba(148, 163, 184, 0.18));
  color: var(--sc-text-secondary);
}

.personal-keys__subtab.is-active .personal-keys__subtab-count {
  color: var(--sc-text-primary);
}

/* Section bar */
.personal-keys__list-view,
.personal-keys__oauth-view {
  display: flex;
  flex-direction: column;
  gap: 12px;
  margin-top: 12px;
}

.personal-keys__section-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}

.personal-keys__section-info {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.personal-keys__section-title {
  font-size: 14px;
  font-weight: 600;
  color: var(--sc-text-primary);
}

.personal-keys__section-sub {
  font-size: 12px;
  color: var(--sc-text-secondary);
  line-height: 1.4;
}

.personal-keys__create-btn {
  flex: 0 0 auto;
}

.personal-keys__empty {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 10px;
  padding: 28px 16px;
  border-radius: 10px;
  border: 1px dashed var(--sc-border-strong, rgba(148, 163, 184, 0.35));
  color: var(--sc-text-secondary);
  text-align: center;
}

.personal-keys__empty p {
  margin: 0;
  font-size: 13px;
}

/* Key & OAuth cards */
.personal-keys__card-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.personal-keys__card {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 12px;
  border-radius: 10px;
  border: 1px solid var(--sc-border-mute, rgba(15, 23, 42, 0.12));
  background-color: var(--sc-bg-elevated, transparent);
  min-width: 0;
}

.personal-keys__card.is-revoked {
  opacity: 0.68;
}

.personal-keys__card-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 8px;
  min-width: 0;
}

.personal-keys__card-title-wrap {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  min-width: 0;
  flex: 1 1 auto;
}

.personal-keys__card-name {
  font-size: 14px;
  font-weight: 600;
  line-height: 1.4;
  color: var(--sc-text-primary);
  overflow-wrap: anywhere;
}

.personal-keys__card-tail {
  font-family: var(--sc-code-font, ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace);
  font-size: 11px;
  padding: 1px 6px;
  border-radius: 4px;
  color: var(--sc-text-secondary);
  background-color: var(--sc-chip-bg, rgba(148, 163, 184, 0.16));
}

.personal-keys__card-status {
  flex: 0 0 auto;
}

.personal-keys__card-scopes {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 5px;
  min-width: 0;
}

.personal-keys__scope-chip {
  font-family: var(--sc-code-font, ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace);
  font-size: 11px;
  line-height: 1.3;
  padding: 2px 6px;
  border-radius: 5px;
  color: var(--sc-text-secondary);
  background-color: var(--sc-chip-bg, rgba(148, 163, 184, 0.14));
  overflow-wrap: anywhere;
}

.personal-keys__chip-toggle {
  border: 0;
  padding: 2px 7px;
  border-radius: 5px;
  background: transparent;
  color: var(--primary-color, #0ea5e9);
  font-size: 11px;
  font-weight: 500;
  cursor: pointer;
}

.personal-keys__chip-toggle:hover {
  text-decoration: underline;
}

.personal-keys__card-muted {
  font-size: 12px;
  color: var(--sc-text-secondary);
}

.personal-keys__card-meta {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 12px;
  font-size: 12px;
  color: var(--sc-text-secondary);
  line-height: 1.4;
}

.personal-keys__card-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  padding-top: 8px;
  border-top: 1px solid var(--sc-border-mute, rgba(15, 23, 42, 0.08));
}

.personal-keys__card-actions--single {
  justify-content: flex-end;
}

/* Editor sub-view */
.personal-keys__editor {
  display: flex;
  flex-direction: column;
  gap: 14px;
  min-width: 0;
}

.personal-keys__editor-head {
  position: sticky;
  top: 0;
  z-index: 3;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 8px 0;
  background-color: var(--sc-bg-surface, var(--n-color, #fff));
  border-bottom: 1px solid var(--sc-border-mute, rgba(15, 23, 42, 0.1));
}

.personal-keys__back-btn {
  flex: 0 0 auto;
  padding-left: 6px;
  padding-right: 8px;
}

.personal-keys__editor-title {
  display: flex;
  align-items: baseline;
  justify-content: flex-end;
  flex-wrap: wrap;
  gap: 6px 10px;
  min-width: 0;
  text-align: right;
}

.personal-keys__editor-title strong {
  font-size: 14px;
  font-weight: 600;
}

.personal-keys__editor-count {
  font-size: 12px;
  color: var(--sc-text-secondary);
}

.personal-keys__form-section {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.personal-keys__field {
  display: flex;
  flex-direction: column;
  gap: 6px;
  min-width: 0;
}

.personal-keys__field-label {
  font-size: 13px;
  font-weight: 600;
  color: var(--sc-text-primary);
}

.personal-keys__expiry-row {
  padding: 2px 0;
}

/* Scope picker */
.personal-keys__scope-panel {
  display: flex;
  flex-direction: column;
  gap: 10px;
  min-width: 0;
}

.personal-keys__scope-head {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.personal-keys__scope-title-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  flex-wrap: wrap;
}

.personal-keys__scope-quick {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.personal-keys__hint {
  margin: 0;
  font-size: 12px;
  line-height: 1.5;
  color: var(--sc-text-secondary);
}

.personal-keys__scope-toolbar {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.personal-keys__scope-controls {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  flex-wrap: wrap;
}

.personal-keys__filter-pills {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.personal-keys__pill {
  border: 1px solid var(--sc-border-mute, rgba(15, 23, 42, 0.14));
  border-radius: 999px;
  padding: 3px 10px;
  font-size: 12px;
  line-height: 1.4;
  background-color: transparent;
  color: var(--sc-text-secondary);
  cursor: pointer;
  transition: background-color 0.16s ease, border-color 0.16s ease, color 0.16s ease;
}

.personal-keys__pill.is-active {
  border-color: var(--primary-color, #0ea5e9);
  background-color: var(--sc-bg-active, rgba(14, 165, 233, 0.12));
  color: var(--sc-text-primary);
  font-weight: 600;
}

.personal-keys__expand-controls {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 12px;
  color: var(--sc-text-secondary);
}

.personal-keys__dot {
  opacity: 0.5;
}

.personal-keys__scope-empty {
  padding: 20px 12px;
  text-align: center;
  font-size: 12px;
  color: var(--sc-text-secondary);
  border-radius: 8px;
  border: 1px dashed var(--sc-border-mute, rgba(148, 163, 184, 0.35));
}

.personal-keys__scope-groups {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.personal-keys__scope-group {
  border-radius: 10px;
  border: 1px solid var(--sc-border-mute, rgba(15, 23, 42, 0.12));
  overflow: hidden;
  background-color: var(--sc-bg-elevated, transparent);
}

.personal-keys__scope-group-head {
  width: 100%;
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 10px 12px;
  border: 0;
  background: transparent;
  color: var(--sc-text-primary);
  text-align: left;
  cursor: pointer;
}

.personal-keys__scope-group-head:hover {
  background-color: var(--sc-bg-hover, rgba(148, 163, 184, 0.08));
}

.personal-keys__group-chevron {
  flex: 0 0 auto;
  color: var(--sc-text-secondary);
}

.personal-keys__group-meta {
  display: flex;
  flex-direction: column;
  gap: 1px;
  flex: 1 1 auto;
  min-width: 0;
}

.personal-keys__group-name {
  font-size: 13px;
  font-weight: 600;
  line-height: 1.35;
}

.personal-keys__group-desc {
  font-size: 11px;
  color: var(--sc-text-secondary);
  line-height: 1.35;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.personal-keys__group-badge {
  flex: 0 0 auto;
  padding: 2px 8px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 600;
  color: var(--sc-text-secondary);
  background-color: var(--sc-chip-bg, rgba(148, 163, 184, 0.16));
}

.personal-keys__group-badge.has-selected {
  color: var(--sc-text-primary);
  background-color: var(--sc-bg-active, rgba(14, 165, 233, 0.16));
}

.personal-keys__scope-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
  padding: 8px 10px 10px;
  border-top: 1px solid var(--sc-border-mute, rgba(15, 23, 42, 0.08));
}

.personal-keys__scope-item {
  min-width: 0;
  padding: 8px 10px;
  border-radius: 8px;
  border: 1px solid var(--sc-border-mute, rgba(15, 23, 42, 0.1));
  background-color: var(--sc-bg-surface, transparent);
  transition: border-color 0.15s ease, background-color 0.15s ease;
}

.personal-keys__scope-item.is-selected {
  border-color: var(--primary-color, #0ea5e9);
  background-color: var(--sc-bg-active, rgba(14, 165, 233, 0.08));
}

.personal-keys__scope-item.is-unavailable {
  opacity: 0.65;
}

.personal-keys__scope-checkbox {
  width: 100%;
  align-items: flex-start;
}

.personal-keys__scope-checkbox :deep(.n-checkbox__label) {
  min-width: 0;
  flex: 1 1 auto;
  padding-right: 0;
}

.personal-keys__scope-body {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}

.personal-keys__scope-desc {
  font-size: 12.5px;
  line-height: 1.4;
  color: var(--sc-text-primary);
  overflow-wrap: anywhere;
}

.personal-keys__scope-tags {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px;
}

.personal-keys__scope-id {
  font-family: var(--sc-code-font, ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace);
  font-size: 11px;
  line-height: 1.3;
  color: var(--sc-text-secondary);
  overflow-wrap: anywhere;
}

.personal-keys__tag {
  display: inline-flex;
  align-items: center;
  padding: 1px 5px;
  border-radius: 4px;
  font-size: 10px;
  font-weight: 600;
  line-height: 1.35;
}

.personal-keys__tag--extra {
  color: #b45309;
  background-color: rgba(245, 158, 11, 0.16);
}

:global(html[data-display-palette='night']) .personal-keys__tag--extra {
  color: #fcd34d;
  background-color: rgba(245, 158, 11, 0.22);
}

.personal-keys__tag--muted {
  color: var(--sc-text-secondary);
  background-color: var(--sc-chip-bg, rgba(148, 163, 184, 0.18));
}

.personal-keys__risk-alert {
  margin-top: 2px;
}

.personal-keys__risk-note {
  padding: 8px 10px;
  border-radius: 8px;
  background-color: var(--sc-bg-elevated, rgba(148, 163, 184, 0.08));
}

.personal-keys__editor-footer {
  position: sticky;
  bottom: 0;
  z-index: 3;
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 8px;
  padding: 10px 0 4px;
  background-color: var(--sc-bg-surface, var(--n-color, #fff));
  border-top: 1px solid var(--sc-border-mute, rgba(15, 23, 42, 0.1));
}

@media (max-width: 640px) {
  .personal-keys__endpoint-row {
    flex-direction: column;
    align-items: stretch;
  }

  .personal-keys__copy-btn {
    width: 100%;
  }

  .personal-keys__section-bar {
    align-items: stretch;
  }

  .personal-keys__create-btn {
    width: 100%;
  }

  .personal-keys__scope-grid {
    grid-template-columns: minmax(0, 1fr);
    padding: 8px;
  }

  .personal-keys__group-desc {
    white-space: normal;
  }

  .personal-keys__editor-footer {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(0, 1.4fr);
  }

  .personal-keys__editor-footer > .n-button {
    width: 100%;
  }
}

@media (max-width: 480px) {
  .personal-keys__card-head {
    flex-direction: column;
    align-items: flex-start;
  }

  .personal-keys__card-actions {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: 6px;
  }

  .personal-keys__card-actions--single {
    grid-template-columns: minmax(0, 1fr);
  }

  .personal-keys__card-actions :deep(.n-button) {
    width: 100%;
    padding-left: 6px;
    padding-right: 6px;
  }
}
</style>
