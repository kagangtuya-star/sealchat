<script setup lang="ts">
import { computed, h, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useDocumentVisibility } from '@vueuse/core'
import { useDialog, useMessage, useThemeVars, type DropdownOption } from 'naive-ui'
import {
  ArchiveOutline,
  ArrowBackOutline,
  ChatbubblesOutline,
  CloseOutline,
  ContractOutline,
  EllipsisHorizontal,
  ExpandOutline,
  EyeOffOutline,
  LockClosedOutline,
  NotificationsOffOutline,
  NotificationsOutline,
  RefreshOutline,
  SearchOutline,
  SettingsOutline,
} from '@vicons/ionicons5'
import { useChatStore } from '@/stores/chat'
import { useUtilsStore } from '@/stores/utils'
import { copyTextWithFallback } from '@/utils/clipboard'
import { navigateToMessageTarget } from '@/utils/messageJump'
import { generateDiscussionLink } from '@/utils/messageLink'
import { resolvePublicLinkBase } from '@/utils/publicLinkBase'
import type { DiscussionView } from './api'
import { useChannelDiscussionStore, type DiscussionListTab } from './store'
import { discussionPaneId as paneIdOf } from './drafts'
import { DISCUSSION_FOCUS_MESSAGE } from './host'
import { buildDiscussionMenu, type DiscussionMenuKey } from './menu'
import { describeDiscussionStatus, describeSourceState, formatDiscussionActivity, formatRelativeTime } from './presentation'
import DiscussionSettings from './DiscussionSettings.vue'

const props = defineProps<{
  isMobile: boolean
}>()

const chat = useChatStore()
const discussion = useChannelDiscussionStore()
const utils = useUtilsStore()
const message = useMessage()
const dialog = useDialog()
const themeVars = useThemeVars()

const WIDTH_STORAGE_KEY = 'sealchat.discussion-panel.width'
const MIN_WIDTH = 320
const MAX_WIDTH = 760
// 保留最近打开的讨论区 iframe（隐藏而非卸载），关闭或切换面板不会丢失输入框草稿、回复/编辑目标与身份选择。
const KEEP_ALIVE_LIMIT = 3

const readWidth = () => {
  try {
    const value = Number(window.localStorage.getItem(WIDTH_STORAGE_KEY))
    if (Number.isFinite(value) && value >= MIN_WIDTH) return Math.min(MAX_WIDTH, value)
  } catch {
    // ignore
  }
  return 420
}
const width = ref(readWidth())
const resizing = ref(false)

const panelStyle = computed(() => {
  if (props.isMobile || discussion.expanded) return {}
  return { width: `${width.value}px` }
})

let resizePointerId: number | null = null
let resizeStartX = 0
let resizeStartWidth = 0
const startResize = (event: PointerEvent) => {
  if (event.pointerType === 'mouse' && event.button !== 0) return
  resizePointerId = event.pointerId
  resizeStartX = event.clientX
  resizeStartWidth = width.value
  resizing.value = true
  ;(event.currentTarget as HTMLElement).setPointerCapture?.(event.pointerId)
}
const moveResize = (event: PointerEvent) => {
  if (resizePointerId !== event.pointerId) return
  const maxByViewport = Math.max(MIN_WIDTH, window.innerWidth - 360)
  width.value = Math.round(Math.min(MAX_WIDTH, maxByViewport, Math.max(MIN_WIDTH, resizeStartWidth + resizeStartX - event.clientX)))
}
const endResize = (event: PointerEvent) => {
  if (resizePointerId !== event.pointerId) return
  resizePointerId = null
  resizing.value = false
  try {
    window.localStorage.setItem(WIDTH_STORAGE_KEY, String(width.value))
  } catch {
    // ignore
  }
}

// ---- iframe 生命周期 ----
const mountedIds = ref<string[]>([])
// mountedIds 按最近访问淘汰；渲染保持相对顺序，避免移动 iframe 导致浏览器重载。
const renderedIds = computed(() => [...mountedIds.value].sort())
const readyIds = ref<Record<string, boolean>>({})
const visibility = useDocumentVisibility()
watch(() => discussion.panelOpen && discussion.panelView === 'detail' && !discussion.detailError && discussion.detailReadyId === discussion.activeId
  && readyIds.value[discussion.activeId] && visibility.value === 'visible' ? discussion.activeId : '', discussion.setViewing)
const iframeRefs = new Map<string, HTMLIFrameElement>()

// 世界切换后卸载旧世界的讨论区会话。
watch(() => [chat.currentWorldId, discussion.summaryRevision], () => {
  mountedIds.value = []
})

watch(() => mountedIds.value.filter(id => !discussion.byId[id]), (stale) => {
  if (stale.length) mountedIds.value = mountedIds.value.filter(id => !stale.includes(id))
})

watch(mountedIds, (ids) => {
  for (const id of Array.from(iframeSrcMap.keys())) {
    if (!ids.includes(id)) {
      iframeSrcMap.delete(id)
      if (readyIds.value[id]) readyIds.value = { ...readyIds.value, [id]: false }
    }
  }
})

watch(
  () => [discussion.panelView, discussion.activeId, discussion.detailError?.code, discussion.detailReadyId] as const,
  ([view, id, errorCode, readyId]) => {
    if (view !== 'detail' || !id) return
    if (errorCode === 'forbidden' || errorCode === 'not_found') {
      // 无权访问时立即卸载对应 iframe，不保留可能已失效的会话。
      mountedIds.value = mountedIds.value.filter((item) => item !== id)
      return
    }
    if (readyId === id) mountedIds.value = [id, ...mountedIds.value.filter((item) => item !== id)].slice(0, KEEP_ALIVE_LIMIT)
  },
  { immediate: true },
)

const buildIframeSrc = (id: string) => {
  const item = discussion.byId[id]
  const params = new URLSearchParams({
    worldId: item?.worldId || chat.currentWorldId || '',
    channelId: id,
    paneId: paneIdOf(id),
    inlineSplit: '1',
    audioOwner: '0',
    discussion: '1',
  })
  return `${window.location.pathname}${window.location.search}#/embed?${params.toString()}`
}
// src 在首次挂载时固定，后续摘要刷新不会改变 src 而导致 iframe 重新加载。
const iframeSrcMap = new Map<string, string>()
const iframeSrc = (id: string) => {
  let src = iframeSrcMap.get(id)
  if (!src) {
    src = buildIframeSrc(id)
    iframeSrcMap.set(id, src)
  }
  return src
}

const setIframeRef = (id: string) => (el: any) => {
  if (el) iframeRefs.set(id, el as HTMLIFrameElement)
  else iframeRefs.delete(id)
}

const handleWindowMessage = (event: MessageEvent) => {
  if (event.origin !== window.location.origin) return
  const data = event.data as { type?: unknown; paneId?: unknown; channelId?: unknown } | null
  if (!data || data.type !== 'sealchat.embed.ready' || typeof data.paneId !== 'string') return
  for (const [id, frame] of iframeRefs) {
    if (frame.contentWindow === event.source && paneIdOf(id) === data.paneId && id === data.channelId) {
      readyIds.value = { ...readyIds.value, [id]: true }
    }
  }
}

// 焦点归属：iframe 获得焦点时主窗口 blur，以高亮面板提示“当前输入发往讨论区”。
const iframeFocused = ref(false)
const syncFocus = () => {
  window.setTimeout(() => {
    const activeEl = document.activeElement
    iframeFocused.value = activeEl instanceof HTMLIFrameElement && Array.from(iframeRefs.values()).includes(activeEl)
  }, 0)
}

const reloadIframe = (id: string) => {
  readyIds.value = { ...readyIds.value, [id]: false }
  mountedIds.value = mountedIds.value.filter((item) => item !== id)
  window.setTimeout(() => {
    if (!discussion.byId[id] || discussion.detailReadyId !== id) return
    mountedIds.value = [id, ...mountedIds.value.filter((item) => item !== id)].slice(0, KEEP_ALIVE_LIMIT)
  }, 0)
}

// 「重新加载」只在长时间未就绪时出现，不占用日常菜单。
const SLOW_LOAD_MS = 10_000
const loadingSlow = ref(false)
let slowTimer = 0
watch(() => (discussion.activeId && !readyIds.value[discussion.activeId] ? discussion.activeId : ''), (id) => {
  window.clearTimeout(slowTimer)
  loadingSlow.value = false
  if (id) slowTimer = window.setTimeout(() => { loadingSlow.value = true }, SLOW_LOAD_MS)
}, { immediate: true })
const reloadActive = () => {
  const id = discussion.activeId
  loadingSlow.value = false
  window.clearTimeout(slowTimer)
  slowTimer = window.setTimeout(() => { loadingSlow.value = true }, SLOW_LOAD_MS)
  void discussion.loadDetail(id)
  reloadIframe(id)
}

onMounted(() => {
  window.addEventListener('message', handleWindowMessage)
  window.addEventListener('blur', syncFocus)
  window.addEventListener('focus', syncFocus)
  window.addEventListener('pointermove', moveResize)
  window.addEventListener('pointerup', endResize)
  window.addEventListener('pointercancel', endResize)
})

onBeforeUnmount(() => {
  discussion.setViewing('')
  window.clearTimeout(slowTimer)
  window.removeEventListener('message', handleWindowMessage)
  window.removeEventListener('blur', syncFocus)
  window.removeEventListener('focus', syncFocus)
  window.removeEventListener('pointermove', moveResize)
  window.removeEventListener('pointerup', endResize)
  window.removeEventListener('pointercancel', endResize)
  iframeRefs.clear()
})

// ---- 详情 ----
const item = computed(() => discussion.detailReadyId === discussion.activeId ? discussion.active : null)
const showSettings = ref(false)
watch(() => discussion.activeId, () => { showSettings.value = false })

const sourceState = computed(() => describeSourceState(item.value?.source || null))
const permissionLost = computed(() => discussion.detailError?.code === 'forbidden')
const notFound = computed(() => discussion.detailError?.code === 'not_found')

const statusNotice = computed(() => (discussion.detailError ? null : describeDiscussionStatus(item.value)))

const busy = ref(false)
const withBusy = async (task: () => Promise<unknown>, success?: string): Promise<boolean> => {
  if (busy.value) return false
  busy.value = true
  try {
    await task()
    if (success) message.success(success)
    return true
  } catch (error) {
    message.error((error as Error)?.message || '操作失败')
    return false
  } finally {
    busy.value = false
  }
}

const toggleFollow = () => {
  const current = item.value
  if (!current) return
  void withBusy(() => discussion.toggleFollow(current.id, !current.following), current.following ? '已取消关注' : '已关注，新回复会提醒你')
}

// ---- 菜单：列表与详情共用同一套定义与处理 ----
const menuOptions = (entry: DiscussionView): DropdownOption[] => buildDiscussionMenu(entry).flatMap((group, index) => [
  ...(index > 0 ? [{ type: 'divider', key: `divider-${index}` }] : []),
  ...group.map((option) => ({
    key: option.key,
    label: option.danger ? () => h('span', { style: { color: themeVars.value.errorColor } }, option.label) : option.label,
  })),
])

const setArchived = (entry: DiscussionView, archived: boolean) => withBusy(
  () => discussion.patchState(entry.id, { archived }), archived ? '已归档' : '已取消归档')

const handleMenu = (key: string, entry: DiscussionView) => {
  switch (key as DiscussionMenuKey) {
    case 'rename':
      startRename(entry)
      break
    case 'copy-link':
      void copyLink(entry)
      break
    case 'source':
      void backToSource(entry)
      break
    case 'settings':
      void openSettings(entry)
      break
    case 'archive':
    case 'unarchive':
      void setArchived(entry, key === 'archive')
      break
    case 'lock':
    case 'unlock':
      void withBusy(() => discussion.patchState(entry.id, { locked: key === 'lock' }), key === 'lock' ? '已锁定' : '已解除锁定')
      break
    case 'delete':
      void confirmDelete(entry)
      break
  }
}

const openSettings = async (entry: DiscussionView) => {
  if (discussion.panelView === 'detail' && discussion.activeId === entry.id) {
    showSettings.value = !showSettings.value
    return
  }
  discussion.openDiscussion(entry.id)
  // 切换讨论区会先收起设置，等该变化生效后再展开。
  await nextTick()
  showSettings.value = true
}

const copyLink = async (entry: DiscussionView) => {
  // 未配置公开域名时以当前部署路径为准，兼容子路径部署。
  const base = resolvePublicLinkBase(utils.config) || `${window.location.origin}${window.location.pathname.replace(/\/(?:index\.html)?$/, '')}`
  const link = generateDiscussionLink({ worldId: entry.worldId, channelId: entry.parentChannelId, discussionId: entry.id }, { base })
  if (await copyTextWithFallback(link)) message.success('讨论区链接已复制')
  else message.error('复制失败，请检查浏览器的剪贴板权限')
}

// 重命名：标题留空即恢复为来源消息摘要。
const renameTarget = ref<DiscussionView | null>(null)
const renameDraft = ref('')
const renameVisible = ref(false)
watch(() => renameTarget.value && discussion.byId[renameTarget.value.id], (current) => {
  if (!current) {
    renameVisible.value = false
    renameTarget.value = null
    renameDraft.value = ''
  }
})
const startRename = (entry: DiscussionView) => {
  renameTarget.value = entry
  renameDraft.value = entry.titleCustom ? entry.title : ''
  renameVisible.value = true
}
const submitRename = async () => {
  const target = renameTarget.value
  if (!target || busy.value) return
  const title = renameDraft.value.trim()
  const saved = await withBusy(() => discussion.patchState(target.id, { title }), title ? '标题已更新' : '已恢复默认标题')
  if (saved) renameVisible.value = false
}

// 归档后恢复；「继续讨论」额外聚焦输入框，不会代为发送消息。
const resumeDiscussion = async () => {
  const current = item.value
  const notice = statusNotice.value
  if (!current || !notice) return
  if (!await setArchived(current, false) || !notice.resume) return
  const frame = iframeRefs.get(current.id)
  frame?.focus()
  frame?.contentWindow?.postMessage({ type: DISCUSSION_FOCUS_MESSAGE, discussionId: current.id }, window.location.origin)
}

const confirmDelete = async (entry: DiscussionView) => {
  const latest: { item?: DiscussionView } = {}
  // 确认前取得最新状态：他人可能刚刚参与、锁定或删除。
  await withBusy(async () => { latest.item = await discussion.refreshItem(entry.id) })
  const target = latest.item
  if (!target) return
  if (!target.permissions?.canDelete) {
    message.warning('当前不能删除该讨论区：已有其他成员参与，或管理员已锁定、归档')
    return
  }
  const count = target.replyCount > 0 ? `包括 ${target.replyCount} 条公开回复在内的全部内容` : '其中的全部内容'
  const instance = dialog.error({
    title: '删除讨论区',
    content: `确定删除「${target.title || '讨论区'}」吗？${count}将对所有人不可访问，且无法恢复。父频道和来源消息不会被删除。`,
    positiveText: '删除',
    negativeText: '取消',
    onPositiveClick: async () => {
      if (instance.loading) return false
      instance.loading = true
      instance.closable = false
      instance.maskClosable = false
      instance.negativeButtonProps = { disabled: true }
      try {
        await discussion.removeDiscussion(target.id)
        message.success('讨论区已删除')
        return true
      } catch (error) {
        message.error((error as Error)?.message || '删除失败')
        instance.loading = false
        instance.closable = true
        instance.maskClosable = true
        instance.negativeButtonProps = {}
        return false
      }
    },
  })
}

watch(() => discussion.lastDeleted, (event) => {
  if (!event) return
  mountedIds.value = mountedIds.value.filter((id) => id !== event.id)
  if (renameTarget.value?.id === event.id) renameVisible.value = false
  if (event.wasActive && !event.byMe) message.info(`讨论区「${event.title || '讨论区'}」已被删除`)
})

// 回到来源：主聊天切换到父频道并定位来源消息；分屏保持打开。
const backToSource = async (entry: DiscussionView | null) => {
  if (!entry) return
  let current = entry
  try {
    // 列表条目不含来源状态，先取详情，避免跳转到不可见或已删除的消息。
    if (!current.source) {
      const latest = await discussion.refreshItem(entry.id)
      if (!latest) return
      current = latest
    }
    if (current.source?.status !== 'available') {
      message.warning(describeSourceState(current.source) || '来源消息不可用')
    }
    await navigateToMessageTarget(chat as any, {
      worldId: current.worldId,
      channelId: current.parentChannelId,
      messageId: current.source?.status === 'available' ? current.sourceMessageId : '',
    })
    // 来源在父频道消息流中：移动端收起全屏面板，桌面端退出展开以露出来源消息。
    if (props.isMobile) discussion.closePanel()
    else discussion.expanded = false
  } catch (error) {
    message.error((error as Error)?.message || '无法回到来源频道')
  }
}

// ---- 列表 ----
const listTabs: Array<{ key: DiscussionListTab; label: string }> = [
  { key: 'active', label: '本频道' },
  { key: 'archived', label: '已归档' },
  { key: 'followed', label: '我关注的' },
]
const switchTab = (tab: DiscussionListTab) => {
  discussion.listTab = tab
  void discussion.loadList()
}
const listChannelName = computed(() => {
  const id = discussion.listChannelId
  if (!id) return ''
  return (chat.curChannel?.id === id ? chat.curChannel?.name : '') || ''
})
// 实时事件只更新 byId，列表以其为准；归档状态变化后由 store 重新拉取列表。
const listEntries = computed(() => discussion.listItems.map((entry) => discussion.byId[entry.id] || entry))
const listQuery = ref('')
const filteredEntries = computed(() => {
  const query = listQuery.value.trim().toLocaleLowerCase()
  return query ? listEntries.value.filter((entry) => (entry.title || '讨论区').toLocaleLowerCase().includes(query)) : listEntries.value
})
watch(() => [discussion.listTab, discussion.listChannelId], () => { listQuery.value = '' })
const returnToList = () => {
  const channel = chat.curChannel
  discussion.backToList(channel?.discussionParentId || channel?.id || '', chat.currentWorldId)
}
const entryMeta = (entry: DiscussionView) => [
  discussion.listTab === 'followed' && entry.parentChannelName ? `# ${entry.parentChannelName}` : '',
  entry.replyCount ? formatDiscussionActivity(entry) : `暂无回复 · 创建于 ${formatRelativeTime(entry.createdAt)}`,
].filter(Boolean).join(' · ')

const handleKeydown = (event: KeyboardEvent) => {
  if (event.key === 'Escape' && !event.defaultPrevented) {
    if (discussion.expanded) {
      discussion.expanded = false
    } else {
      discussion.closePanel()
    }
    event.stopPropagation()
  }
}
</script>

<template>
  <aside
    v-show="discussion.panelOpen"
    class="discussion-panel"
    :class="{
      'is-mobile': isMobile,
      'is-expanded': discussion.expanded && !isMobile,
      'is-focused': iframeFocused,
      'is-resizing': resizing,
    }"
    :style="panelStyle"
    role="complementary"
    aria-label="讨论区"
    @keydown="handleKeydown"
  >
    <div
      v-if="!isMobile && !discussion.expanded"
      class="discussion-panel__resize"
      role="separator"
      aria-orientation="vertical"
      aria-label="调整讨论区宽度"
      @pointerdown="startResize"
    />

    <!-- 列表 -->
    <template v-if="discussion.panelView === 'list'">
      <header class="discussion-panel__header">
        <n-icon :component="ChatbubblesOutline" class="discussion-panel__header-icon" />
        <div class="discussion-panel__title-wrap">
          <strong class="discussion-panel__title">讨论区</strong>
          <span v-if="listChannelName && discussion.listTab !== 'followed'" class="discussion-panel__subtitle"># {{ listChannelName }}</span>
        </div>
        <button type="button" class="discussion-panel__action" title="关闭" aria-label="关闭讨论区面板" @click="discussion.closePanel()">
          <n-icon :component="CloseOutline" />
        </button>
      </header>
      <nav class="discussion-panel__tabs" role="tablist">
        <button
          v-for="tab in listTabs"
          :key="tab.key"
          type="button"
          role="tab"
          :aria-selected="discussion.listTab === tab.key"
          class="discussion-panel__tab"
          :class="{ 'is-active': discussion.listTab === tab.key }"
          @click="switchTab(tab.key)"
        >
          {{ tab.label }}
          <span v-if="tab.key === 'followed' && discussion.followedUnreadTotal > 0" class="discussion-panel__badge">
            {{ discussion.followedUnreadTotal > 99 ? '99+' : discussion.followedUnreadTotal }}
          </span>
        </button>
      </nav>
      <div v-if="discussion.listItems.length > 0" class="discussion-panel__search">
        <n-input v-model:value="listQuery" size="small" clearable placeholder="搜索标题" :input-props="{ 'aria-label': '搜索讨论区标题' }">
          <template #prefix><n-icon :component="SearchOutline" /></template>
        </n-input>
      </div>
      <div class="discussion-panel__list">
        <div v-if="discussion.listLoading && discussion.listItems.length === 0" class="discussion-panel__state">
          <n-spin size="small" />
          <span>正在加载…</span>
        </div>
        <div v-else-if="discussion.listError" class="discussion-panel__state">
          <span>{{ discussion.listError }}</span>
          <n-button size="small" @click="discussion.loadList()">重试</n-button>
        </div>
        <div v-else-if="discussion.listItems.length === 0" class="discussion-panel__state">
          <span v-if="discussion.listTab === 'followed'">还没有关注的讨论区。在讨论区中发言或点击关注后会出现在这里。</span>
          <span v-else-if="discussion.listTab === 'archived'">没有已归档的讨论区。</span>
          <span v-else>本频道还没有讨论区。右键（或长按）任意消息，选择“从此消息创建讨论区”。</span>
        </div>
        <div v-else-if="filteredEntries.length === 0" class="discussion-panel__state">
          <span>没有标题匹配的讨论区。</span>
        </div>
        <template v-if="!discussion.listError">
          <div
            v-for="entry in filteredEntries"
            :key="entry.id"
            class="discussion-panel__entry"
            :class="{ 'is-active': entry.id === discussion.activeId }"
          >
            <button type="button" class="discussion-panel__entry-main" @click="discussion.openDiscussion(entry.id)">
              <span class="discussion-panel__entry-head">
                <strong class="discussion-panel__entry-title" :title="entry.title">{{ entry.title || '讨论区' }}</strong>
                <n-icon v-if="entry.audienceMode === 'whisper'" :component="EyeOffOutline" title="仅悄悄话参与者可见" aria-label="仅悄悄话参与者可见" />
                <n-icon v-if="entry.isLocked" :component="LockClosedOutline" title="已锁定" aria-label="已锁定" />
                <n-icon v-if="entry.isArchived" :component="ArchiveOutline" title="已归档" aria-label="已归档" />
                <n-icon v-if="entry.following && discussion.listTab !== 'followed'" :component="NotificationsOutline" title="已关注" aria-label="已关注" />
                <span v-if="entry.unreadCount > 0" class="discussion-panel__badge">{{ entry.unreadCount > 99 ? '99+' : entry.unreadCount }}</span>
              </span>
              <span class="discussion-panel__entry-meta">{{ entryMeta(entry) }}</span>
            </button>
            <n-dropdown trigger="click" placement="bottom-end" :options="menuOptions(entry)" @select="(key: string) => handleMenu(key, entry)">
              <button type="button" class="discussion-panel__action discussion-panel__entry-more" title="更多" :aria-label="`管理讨论区：${entry.title || '讨论区'}`" aria-haspopup="menu">
                <n-icon :component="EllipsisHorizontal" />
              </button>
            </n-dropdown>
          </div>
          <p v-if="discussion.listTruncated" class="discussion-panel__list-hint">仅加载了前 {{ discussion.listItems.length }} 个讨论区，搜索不包含其余部分。</p>
        </template>
      </div>
    </template>

    <!-- 详情 -->
    <template v-else>
      <header class="discussion-panel__header">
        <button type="button" class="discussion-panel__action" title="全部讨论区" aria-label="返回讨论区列表" @click="returnToList">
          <n-icon :component="ArrowBackOutline" />
        </button>
        <div class="discussion-panel__title-wrap">
          <button v-if="item?.permissions?.canManage" type="button" class="discussion-panel__title discussion-panel__title--editable" :title="`${item.title}（点击重命名）`" @click="startRename(item)">{{ item.title || '讨论区' }}</button>
          <strong v-else class="discussion-panel__title" :title="item?.title">{{ item?.title || (discussion.detailLoading ? '加载中…' : '讨论区') }}</strong>
          <span class="discussion-panel__subtitle">
            <template v-if="item?.parentChannelName">来自 # {{ item.parentChannelName }}</template>
            <n-icon v-if="item?.isLocked" :component="LockClosedOutline" title="已锁定" />
            <n-icon v-if="item?.isArchived" :component="ArchiveOutline" title="已归档" />
          </span>
        </div>
        <div class="discussion-panel__actions">
          <button
            v-if="item"
            type="button"
            class="discussion-panel__action"
            :class="{ 'is-on': item.following }"
            :title="item.following ? '取消关注' : '关注（有新回复时提醒）'"
            :aria-label="item.following ? '取消关注' : '关注'"
            :aria-pressed="item.following"
            :disabled="busy"
            @click="toggleFollow"
          >
            <n-icon :component="item.following ? NotificationsOutline : NotificationsOffOutline" />
          </button>
          <button
            v-if="!isMobile"
            type="button"
            class="discussion-panel__action"
            :title="discussion.expanded ? '还原为分屏' : '展开为完整聊天'"
            :aria-label="discussion.expanded ? '还原为分屏' : '展开为完整聊天'"
            @click="discussion.expanded = !discussion.expanded"
          >
            <n-icon :component="discussion.expanded ? ContractOutline : ExpandOutline" />
          </button>
          <n-dropdown v-if="item && !discussion.detailError" trigger="click" placement="bottom-end" :options="menuOptions(item)" @select="(key: string) => item && handleMenu(key, item)">
            <button type="button" class="discussion-panel__action" title="更多" aria-label="更多讨论区操作" aria-haspopup="menu">
              <n-icon :component="EllipsisHorizontal" />
            </button>
          </n-dropdown>
          <button type="button" class="discussion-panel__action" title="关闭（不会删除讨论区或草稿）" aria-label="关闭讨论区面板" @click="discussion.closePanel()">
            <n-icon :component="CloseOutline" />
          </button>
        </div>
      </header>

      <div v-if="item && !permissionLost && !notFound" class="discussion-panel__source">
        <template v-if="item.source?.status === 'available'">
          <div class="discussion-panel__source-head">
            <span class="discussion-panel__source-name" :style="item.source.color ? { color: item.source.color } : undefined">{{ item.source.senderName || '未知成员' }}</span>
            <span v-if="item.source.isWhisper" class="discussion-panel__tag">悄悄话</span>
            <span v-if="item.source.isEdited" class="discussion-panel__tag">已编辑</span>
            <button type="button" class="discussion-panel__link" @click="backToSource(item)">查看原文</button>
          </div>
          <div class="discussion-panel__source-body">{{ item.source.preview || '[非文本消息]' }}</div>
        </template>
        <div v-else class="discussion-panel__source-missing">{{ sourceState }}</div>
      </div>

      <div v-if="showSettings && item" class="discussion-panel__settings">
        <div class="discussion-panel__settings-head">
          <n-icon :component="SettingsOutline" />
          <span>讨论区设置</span>
          <button type="button" class="discussion-panel__link" @click="showSettings = false">收起</button>
        </div>
        <DiscussionSettings :key="item.id" :item="item" />
      </div>

    </template>

    <!-- iframe 容器放在分支之外：切换到列表或关闭面板时保留讨论区会话 -->
      <div v-show="discussion.panelView === 'detail'" class="discussion-panel__body">
        <div v-if="permissionLost || notFound" class="discussion-panel__state">
          <strong>{{ permissionLost ? '你已无法访问该讨论区' : '讨论区不存在或已删除' }}</strong>
          <span>{{ permissionLost ? '可能是父频道权限被移除，或来源消息对你不可见。' : '它可能已被删除，或父频道已不可用。' }}</span>
          <div class="discussion-panel__state-actions">
            <n-button size="small" @click="returnToList">返回列表</n-button>
            <n-button size="small" @click="discussion.closePanel()">关闭</n-button>
          </div>
        </div>
        <div v-else-if="discussion.detailError" class="discussion-panel__state">
          <strong>加载失败</strong>
          <span>{{ discussion.detailError.message }}</span>
          <n-button size="small" @click="discussion.loadDetail(discussion.activeId)">
            <template #icon><n-icon :component="RefreshOutline" /></template>
            重试
          </n-button>
        </div>
        <template v-for="id in renderedIds" :key="id">
          <iframe
            v-show="id === discussion.activeId && id === discussion.detailReadyId && !discussion.detailError"
            :ref="setIframeRef(id)"
            class="discussion-panel__iframe"
            :src="iframeSrc(id)"
            :title="`讨论区：${discussion.byId[id]?.title || ''}`"
            frameborder="0"
          />
        </template>
        <div
          v-if="!discussion.detailError && discussion.activeId && !readyIds[discussion.activeId]"
          class="discussion-panel__state discussion-panel__state--overlay"
        >
          <n-spin size="small" />
          <span>{{ loadingSlow ? '讨论区加载较慢' : '正在打开讨论区…' }}</span>
          <n-button v-if="loadingSlow" size="small" @click="reloadActive">重新加载</n-button>
        </div>
      </div>
      <!-- 紧贴窗格底部，即输入区域的位置 -->
      <div v-if="discussion.panelView === 'detail' && statusNotice" class="discussion-panel__banner" role="status">
        <span>{{ statusNotice.text }}</span>
        <n-button v-if="statusNotice.action" size="tiny" secondary :loading="busy" @click="resumeDiscussion">{{ statusNotice.action }}</n-button>
      </div>

    <n-modal v-model:show="renameVisible" preset="dialog" :show-icon="false" title="重命名讨论区" positive-text="保存" negative-text="取消" :loading="busy" @positive-click="() => { void submitRename(); return false }">
      <n-input v-model:value="renameDraft" maxlength="80" clearable autofocus placeholder="留空则使用来源消息摘要" @keydown.enter.prevent="submitRename" />
    </n-modal>
  </aside>
</template>

<style scoped lang="scss">
.discussion-panel {
  position: relative;
  display: flex;
  flex-direction: column;
  flex: none;
  min-width: 0;
  height: 100%;
  border-left: 1px solid var(--sc-border-strong, rgba(148, 163, 184, 0.35));
  background: var(--sc-bg-surface, var(--n-color, #fff));
  color: var(--sc-text-primary, inherit);
  transition: box-shadow 0.15s ease;

  &.is-focused {
    box-shadow: inset 2px 0 0 rgba(14, 165, 233, 0.75);
  }

  &.is-expanded {
    position: absolute;
    inset: 0;
    z-index: 30;
    width: auto;
    border-left: none;
  }

  &.is-mobile {
    position: fixed;
    inset: 0;
    z-index: 1500;
    width: 100%;
    border-left: none;
    padding-top: env(safe-area-inset-top);
    padding-bottom: env(safe-area-inset-bottom);
  }

  &.is-resizing {
    user-select: none;

    .discussion-panel__iframe {
      pointer-events: none;
    }
  }
}

.discussion-panel__resize {
  position: absolute;
  top: 0;
  bottom: 0;
  left: -4px;
  width: 8px;
  cursor: col-resize;
  z-index: 2;
  touch-action: none;

  &:hover {
    background: rgba(14, 165, 233, 0.25);
  }
}

.discussion-panel__header {
  display: flex;
  align-items: center;
  gap: 6px;
  min-height: 44px;
  padding: 6px 8px;
  border-bottom: 1px solid var(--sc-border-mute, rgba(148, 163, 184, 0.25));
}

.discussion-panel__header-icon {
  font-size: 18px;
  margin-left: 4px;
}

.discussion-panel__title-wrap {
  display: flex;
  flex-direction: column;
  flex: 1;
  min-width: 0;
}

.discussion-panel__title {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 14px;
}

.discussion-panel__title--editable {
  max-width: 100%;
  padding: 0;
  border: none;
  background: none;
  color: inherit;
  font-weight: 600;
  text-align: left;
  cursor: pointer;

  &:hover,
  &:focus-visible {
    text-decoration: underline;
    outline: none;
  }
}

.discussion-panel__subtitle {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 12px;
  opacity: 0.7;
  overflow: hidden;
  white-space: nowrap;
}

.discussion-panel__actions {
  display: flex;
  flex: none;
  align-items: center;
  gap: 2px;
}

.discussion-panel__action {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 30px;
  height: 30px;
  border: none;
  border-radius: 6px;
  background: transparent;
  color: inherit;
  font-size: 17px;
  cursor: pointer;

  &:hover:not(:disabled),
  &:focus-visible {
    background: rgba(148, 163, 184, 0.18);
    outline: none;
  }

  &.is-on {
    color: #0ea5e9;
  }

  &:disabled {
    opacity: 0.5;
    cursor: default;
  }
}

.is-mobile .discussion-panel__action {
  width: 38px;
  height: 38px;
  font-size: 20px;
}

.discussion-panel__tabs {
  display: flex;
  gap: 4px;
  padding: 6px 8px;
  border-bottom: 1px solid var(--sc-border-mute, rgba(148, 163, 184, 0.25));
}

.discussion-panel__tab {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 4px 10px;
  border: none;
  border-radius: 999px;
  background: transparent;
  color: inherit;
  font-size: 13px;
  cursor: pointer;

  &.is-active {
    background: rgba(14, 165, 233, 0.15);
    color: #0284c7;
    font-weight: 600;
  }
}

.discussion-panel__badge {
  min-width: 18px;
  padding: 0 5px;
  border-radius: 9px;
  background: #ef4444;
  color: #fff;
  font-size: 11px;
  line-height: 18px;
  text-align: center;
}

.discussion-panel__list {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: 6px;
}

.discussion-panel__search {
  padding: 6px 8px 0;
}

.discussion-panel__list-hint {
  margin: 6px 10px;
  font-size: 12px;
  opacity: 0.7;
}

.discussion-panel__entry {
  display: flex;
  align-items: center;
  border: 1px solid transparent;
  border-radius: 8px;

  &:hover,
  &:focus-within {
    background: rgba(148, 163, 184, 0.12);
  }

  &.is-active {
    border-color: rgba(14, 165, 233, 0.45);
  }
}

.discussion-panel__entry-main {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: 3px;
  min-width: 0;
  padding: 8px 4px 8px 10px;
  border: none;
  border-radius: 8px;
  background: transparent;
  color: inherit;
  text-align: left;
  cursor: pointer;

  &:focus-visible {
    outline: 2px solid rgba(14, 165, 233, 0.6);
    outline-offset: -2px;
  }
}

.discussion-panel__entry-head {
  display: flex;
  align-items: center;
  gap: 6px;
}

.discussion-panel__entry-title {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 13px;
}

.discussion-panel__entry-meta {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 12px;
  opacity: 0.75;
}

// 占位不变，只切换可见性，避免悬停时布局跳动；触屏没有悬停，始终显示。
.discussion-panel__entry-more {
  flex: none;
  margin-right: 4px;
  opacity: 0;

  .discussion-panel__entry:hover &,
  .discussion-panel__entry:focus-within &,
  .is-mobile & {
    opacity: 1;
  }

  @media (hover: none) {
    opacity: 1;
  }
}

.discussion-panel__tag {
  padding: 0 6px;
  border-radius: 6px;
  background: rgba(148, 163, 184, 0.2);
  font-size: 11px;
  line-height: 18px;
}

.discussion-panel__source {
  padding: 8px 12px;
  border-bottom: 1px solid var(--sc-border-mute, rgba(148, 163, 184, 0.25));
  background: rgba(148, 163, 184, 0.06);
  font-size: 13px;
}

.discussion-panel__source-head {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-bottom: 2px;
}

.discussion-panel__source-name {
  font-weight: 600;
}

.discussion-panel__source-body {
  display: -webkit-box;
  -webkit-line-clamp: 3;
  -webkit-box-orient: vertical;
  overflow: hidden;
  white-space: pre-wrap;
  word-break: break-word;
  opacity: 0.85;
  border-left: 3px solid rgba(14, 165, 233, 0.5);
  padding-left: 8px;
}

.discussion-panel__source-missing {
  font-style: italic;
  opacity: 0.7;
}

.discussion-panel__link {
  margin-left: auto;
  border: none;
  background: none;
  color: #0ea5e9;
  font-size: 12px;
  cursor: pointer;
}

.discussion-panel__banner {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 6px 12px;
  background: rgba(245, 158, 11, 0.12);
  font-size: 12px;
}

.discussion-panel__settings {
  max-height: 50%;
  overflow-y: auto;
  border-bottom: 1px solid var(--sc-border-mute, rgba(148, 163, 184, 0.25));
}

.discussion-panel__settings-head {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 8px 12px 0;
  font-weight: 600;
  font-size: 13px;
}

.discussion-panel__body {
  position: relative;
  flex: 1;
  min-height: 0;
}

.discussion-panel__iframe {
  display: block;
  width: 100%;
  height: 100%;
  border: 0;
}

.discussion-panel__state {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 8px;
  padding: 24px 16px;
  text-align: center;
  font-size: 13px;
  opacity: 0.85;

  &--overlay {
    position: absolute;
    inset: 0;
    background: var(--sc-bg-surface, rgba(255, 255, 255, 0.85));
  }
}

.discussion-panel__state-actions {
  display: flex;
  gap: 8px;
}
</style>
