<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useDocumentVisibility } from '@vueuse/core'
import { useMessage } from 'naive-ui'
import {
  ArchiveOutline,
  ArrowBackOutline,
  ChatbubblesOutline,
  CloseOutline,
  ContractOutline,
  EllipsisHorizontal,
  ExpandOutline,
  LocateOutline,
  LockClosedOutline,
  NotificationsOffOutline,
  NotificationsOutline,
  RefreshOutline,
  SettingsOutline,
} from '@vicons/ionicons5'
import { useChatStore } from '@/stores/chat'
import { navigateToMessageTarget } from '@/utils/messageJump'
import type { DiscussionView } from './api'
import { useChannelDiscussionStore, type DiscussionListTab } from './store'
import { describeSourceState, formatDiscussionActivity, formatRelativeTime } from './presentation'
import DiscussionSettings from './DiscussionSettings.vue'

const props = defineProps<{
  isMobile: boolean
}>()

const chat = useChatStore()
const discussion = useChannelDiscussionStore()
const message = useMessage()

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
watch(() => discussion.panelOpen && discussion.panelView === 'detail' && !discussion.detailError
  && readyIds.value[discussion.activeId] && visibility.value === 'visible' ? discussion.activeId : '', discussion.setViewing)
const iframeRefs = new Map<string, HTMLIFrameElement>()
const paneIdOf = (id: string) => `discussion-${id}`

// 世界切换后卸载旧世界的讨论区会话。
watch(() => chat.currentWorldId, () => {
  mountedIds.value = []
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
  () => [discussion.panelView, discussion.activeId, discussion.detailError?.code] as const,
  ([view, id, errorCode]) => {
    if (view !== 'detail' || !id) return
    if (errorCode === 'forbidden' || errorCode === 'not_found') {
      // 无权访问时立即卸载对应 iframe，不保留可能已失效的会话。
      mountedIds.value = mountedIds.value.filter((item) => item !== id)
      return
    }
    mountedIds.value = [id, ...mountedIds.value.filter((item) => item !== id)].slice(0, KEEP_ALIVE_LIMIT)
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
    mountedIds.value = [id, ...mountedIds.value.filter((item) => item !== id)].slice(0, KEEP_ALIVE_LIMIT)
  }, 0)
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
  window.removeEventListener('message', handleWindowMessage)
  window.removeEventListener('blur', syncFocus)
  window.removeEventListener('focus', syncFocus)
  window.removeEventListener('pointermove', moveResize)
  window.removeEventListener('pointerup', endResize)
  window.removeEventListener('pointercancel', endResize)
  iframeRefs.clear()
})

// ---- 详情 ----
const item = computed(() => discussion.active)
const showSettings = ref(false)
watch(() => discussion.activeId, () => { showSettings.value = false })

const sourceState = computed(() => describeSourceState(item.value?.source || null))
const permissionLost = computed(() => discussion.detailError?.code === 'forbidden')
const notFound = computed(() => discussion.detailError?.code === 'not_found')

const statusBanner = computed(() => {
  const current = item.value
  if (!current) return ''
  if (current.isArchived) return '讨论区已归档，仅可查看历史消息。'
  if (current.isLocked && !current.permissions?.canModerate) return '讨论区已锁定，仅管理员可以发言。'
  if (current.permissions && !current.permissions.canSend && !current.isLocked) return '你在父频道没有发言权限，只能查看。'
  return ''
})

const busy = ref(false)
const withBusy = async (task: () => Promise<unknown>, success?: string) => {
  if (busy.value) return
  busy.value = true
  try {
    await task()
    if (success) message.success(success)
  } catch (error) {
    message.error((error as Error)?.message || '操作失败')
  } finally {
    busy.value = false
  }
}

const toggleFollow = () => {
  const current = item.value
  if (!current) return
  void withBusy(() => discussion.toggleFollow(current.id, !current.following), current.following ? '已取消关注' : '已关注，新回复会提醒你')
}

const moreOptions = computed(() => {
  const current = item.value
  if (!current) return []
  const options: Array<{ key: string; label: string; disabled?: boolean }> = []
  options.push({ key: 'settings', label: showSettings.value ? '收起设置' : '讨论区设置' })
  if (current.permissions?.canManage) {
    options.push({ key: 'archive', label: current.isArchived ? '取消归档' : '归档讨论区' })
  }
  if (current.permissions?.canModerate) {
    options.push({ key: 'lock', label: current.isLocked ? '解除锁定' : '锁定讨论区' })
  }
  options.push({ key: 'reload', label: '重新加载' })
  return options
})

const handleMore = (key: string) => {
  const current = item.value
  if (!current) return
  switch (key) {
    case 'settings':
      showSettings.value = !showSettings.value
      break
    case 'archive':
      void withBusy(() => discussion.patchState(current.id, { archived: !current.isArchived }), current.isArchived ? '已取消归档' : '已归档')
      break
    case 'lock':
      void withBusy(() => discussion.patchState(current.id, { locked: !current.isLocked }), current.isLocked ? '已解除锁定' : '已锁定')
      break
    case 'reload':
      void discussion.loadDetail(current.id)
      reloadIframe(current.id)
      break
  }
}

// 回到来源：主聊天切换到父频道并定位来源消息；分屏保持打开。
const backToSource = async () => {
  const current = item.value
  if (!current) return
  if (current.source?.status !== 'available') {
    message.warning(sourceState.value || '来源消息不可用')
  }
  try {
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
const openFromList = (entry: DiscussionView) => {
  discussion.openDiscussion(entry.id)
}
const activityOf = (entry: DiscussionView) => formatDiscussionActivity(entry)
const createdAtOf = (entry: DiscussionView) => formatRelativeTime(entry.createdAt)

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
        <button
          v-for="entry in discussion.listItems"
          :key="entry.id"
          type="button"
          class="discussion-panel__entry"
          :class="{ 'is-active': entry.id === discussion.activeId }"
          @click="openFromList(entry)"
        >
          <div class="discussion-panel__entry-head">
            <strong class="discussion-panel__entry-title">{{ entry.title || '讨论区' }}</strong>
            <span v-if="(discussion.byId[entry.id]?.unreadCount ?? entry.unreadCount) > 0" class="discussion-panel__badge">
              {{ discussion.byId[entry.id]?.unreadCount ?? entry.unreadCount }}
            </span>
          </div>
          <div class="discussion-panel__entry-meta">
            <span v-if="discussion.listTab === 'followed' && entry.parentChannelName"># {{ entry.parentChannelName }} · </span>
            <span>{{ activityOf(entry) }}</span>
          </div>
          <div class="discussion-panel__entry-tags">
            <span v-if="entry.audienceMode === 'whisper'" class="discussion-panel__tag">悄悄话</span>
            <span v-if="entry.isLocked" class="discussion-panel__tag">已锁定</span>
            <span v-if="entry.isArchived" class="discussion-panel__tag">已归档</span>
            <span v-if="entry.following" class="discussion-panel__tag">已关注</span>
            <span class="discussion-panel__entry-time">创建于 {{ createdAtOf(entry) }}</span>
          </div>
        </button>
      </div>
    </template>

    <!-- 详情 -->
    <template v-else>
      <header class="discussion-panel__header">
        <button type="button" class="discussion-panel__action" title="全部讨论区" aria-label="返回讨论区列表" @click="discussion.backToList()">
          <n-icon :component="ArrowBackOutline" />
        </button>
        <div class="discussion-panel__title-wrap">
          <strong class="discussion-panel__title" :title="item?.title">{{ item?.title || (discussion.detailLoading ? '加载中…' : '讨论区') }}</strong>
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
            :aria-pressed="item.following"
            :disabled="busy"
            @click="toggleFollow"
          >
            <n-icon :component="item.following ? NotificationsOutline : NotificationsOffOutline" />
          </button>
          <button v-if="item" type="button" class="discussion-panel__action" title="回到来源消息" aria-label="回到来源消息" @click="backToSource">
            <n-icon :component="LocateOutline" />
          </button>
          <button
            v-if="!isMobile"
            type="button"
            class="discussion-panel__action"
            :title="discussion.expanded ? '还原为分屏' : '展开为完整聊天'"
            @click="discussion.expanded = !discussion.expanded"
          >
            <n-icon :component="discussion.expanded ? ContractOutline : ExpandOutline" />
          </button>
          <n-dropdown v-if="item" trigger="click" :options="moreOptions" @select="handleMore">
            <button type="button" class="discussion-panel__action" title="更多" aria-label="更多讨论区操作">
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
            <button type="button" class="discussion-panel__link" @click="backToSource">查看原文</button>
          </div>
          <div class="discussion-panel__source-body">{{ item.source.preview || '[非文本消息]' }}</div>
        </template>
        <div v-else class="discussion-panel__source-missing">{{ sourceState }}</div>
      </div>

      <div v-if="statusBanner && !permissionLost && !notFound" class="discussion-panel__banner">{{ statusBanner }}</div>

      <div v-if="showSettings && item" class="discussion-panel__settings">
        <div class="discussion-panel__settings-head">
          <n-icon :component="SettingsOutline" />
          <span>讨论区设置</span>
        </div>
        <DiscussionSettings :key="item.id" :item="item" />
      </div>

    </template>

    <!-- iframe 容器放在分支之外：切换到列表或关闭面板时保留讨论区会话 -->
      <div v-show="discussion.panelView === 'detail'" class="discussion-panel__body">
        <div v-if="permissionLost || notFound" class="discussion-panel__state">
          <strong>{{ permissionLost ? '你已无法访问该讨论区' : '讨论区不存在或已删除' }}</strong>
          <span>{{ permissionLost ? '可能是父频道权限被移除，或来源消息对你不可见。' : '它可能随父频道一同被删除。' }}</span>
          <div class="discussion-panel__state-actions">
            <n-button size="small" @click="discussion.backToList()">返回列表</n-button>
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
            v-show="id === discussion.activeId && !discussion.detailError"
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
          <span>正在打开讨论区…</span>
        </div>
      </div>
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

.discussion-panel__entry {
  display: flex;
  flex-direction: column;
  gap: 3px;
  width: 100%;
  padding: 8px 10px;
  border: 1px solid transparent;
  border-radius: 8px;
  background: transparent;
  color: inherit;
  text-align: left;
  cursor: pointer;

  &:hover,
  &:focus-visible {
    background: rgba(148, 163, 184, 0.12);
    outline: none;
  }

  &.is-active {
    border-color: rgba(14, 165, 233, 0.45);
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

.discussion-panel__entry-meta,
.discussion-panel__entry-tags {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px;
  font-size: 12px;
  opacity: 0.75;
}

.discussion-panel__entry-time {
  margin-left: auto;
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
  padding: 6px 12px;
  background: rgba(245, 158, 11, 0.12);
  color: #b45309;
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
