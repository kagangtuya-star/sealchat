import { defineStore } from 'pinia'
import { computed, reactive, ref } from 'vue'
import { chatEvent } from '@/stores/chat'
import {
  createDiscussion,
  DiscussionRequestError,
  fetchChannelDiscussions,
  fetchDiscussion,
  fetchDiscussionSummaries,
  fetchFollowedDiscussions,
  setDiscussionFollow,
  updateDiscussion,
  updateDiscussionConfig,
  type DiscussionConfigPatch,
  type DiscussionNoticeEvent,
  type DiscussionStatePatch,
  type DiscussionUpdatedEvent,
  type DiscussionView,
} from './api'
import { postDiscussionOpenToParent, resolveDiscussionHostMode } from './host'

const SUMMARY_BATCH_DELAY_MS = 60
const SUMMARY_BATCH_LIMIT = 100

export type DiscussionListTab = 'active' | 'archived' | 'followed'

export interface DiscussionPanelError {
  code: string
  message: string
}

export const useChannelDiscussionStore = defineStore('channelDiscussion', () => {
  const hostMode = resolveDiscussionHostMode()

  // 来源消息 ID → 讨论区摘要；null 表示已确认该消息没有（或当前用户无权看到）讨论区。
  const summaryByMessage = reactive<Record<string, DiscussionView | null>>({})
  const byId = reactive<Record<string, DiscussionView>>({})
  let worldEpoch = 0
  let viewingId = ''

  // 面板状态：当前打开的讨论区，或讨论区列表。关闭面板不改变讨论区本身（草稿保存在 iframe 会话中）。
  const panelOpen = ref(false)
  const panelView = ref<'detail' | 'list'>('list')
  const activeId = ref('')
  const expanded = ref(false)
  const detailLoading = ref(false)
  const detailError = ref<DiscussionPanelError | null>(null)
  let detailEpoch = 0

  const listTab = ref<DiscussionListTab>('active')
  const listChannelId = ref('')
  const listWorldId = ref('')
  const listItems = ref<DiscussionView[]>([])
  const listLoading = ref(false)
  const listError = ref('')
  let listEpoch = 0

  const followed = ref<DiscussionView[]>([])
  const followedWorldId = ref('')
  let followedEpoch = 0

  const lastNotice = ref<DiscussionNoticeEvent | null>(null)

  const active = computed(() => (activeId.value ? byId[activeId.value] || null : null))
  const followedUnreadTotal = computed(() => followed.value.reduce((sum, item) => sum + (byId[item.id]?.unreadCount ?? item.unreadCount), 0))

  const remember = (item: DiscussionView) => {
    if (!item.id) return item
    const prev = byId[item.id]
    // 列表与摘要接口不返回 config/permissions，避免覆盖详情中已有的值。
    const merged: DiscussionView = {
      ...item,
      unreadCount: item.id === viewingId ? 0 : item.unreadCount,
      config: item.config ?? prev?.config ?? null,
      permissions: item.permissions ?? prev?.permissions ?? null,
    }
    byId[item.id] = merged
    if (merged.sourceMessageId) {
      summaryByMessage[merged.sourceMessageId] = merged
    }
    return merged
  }

  // ---- 来源消息下的摘要：按频道合批请求 ----
  const pendingSummary = new Map<string, Set<string>>()
  let summaryTimer: ReturnType<typeof setTimeout> | null = null

  const flushSummaries = async () => {
    const epoch = worldEpoch
    summaryTimer = null
    const batches = Array.from(pendingSummary.entries())
    pendingSummary.clear()
    for (const [channelId, idSet] of batches) {
      const ids = Array.from(idSet)
      for (let i = 0; i < ids.length; i += SUMMARY_BATCH_LIMIT) {
        const chunk = ids.slice(i, i + SUMMARY_BATCH_LIMIT)
        try {
          const items = await fetchDiscussionSummaries(channelId, chunk)
          if (epoch !== worldEpoch) return
          const found = new Set<string>()
          for (const item of items) {
            remember(item)
            found.add(item.sourceMessageId)
          }
          for (const id of chunk) {
            if (!found.has(id)) summaryByMessage[id] = null
          }
        } catch {
          if (epoch !== worldEpoch) return
          // 摘要失败不影响消息本身；条目保持未知，下次重新渲染时再尝试。
        }
      }
    }
  }

  const requestSummary = (channelId: string, messageId: string, force = false) => {
    const ch = String(channelId || '').trim()
    const msg = String(messageId || '').trim()
    if (!ch || !msg) return
    if (!force && summaryByMessage[msg] !== undefined) return
    let set = pendingSummary.get(ch)
    if (!set) {
      set = new Set()
      pendingSummary.set(ch, set)
    }
    set.add(msg)
    if (!summaryTimer) {
      summaryTimer = setTimeout(() => { void flushSummaries() }, SUMMARY_BATCH_DELAY_MS)
    }
  }

  // ---- 面板 ----
  const loadDetail = async (id: string) => {
    const epoch = ++detailEpoch
    detailLoading.value = true
    detailError.value = null
    try {
      const item = await fetchDiscussion(id)
      if (epoch !== detailEpoch || activeId.value !== id) return
      remember(item)
    } catch (error) {
      if (epoch !== detailEpoch || activeId.value !== id) return
      const err = error as DiscussionRequestError
      detailError.value = { code: err.code || 'internal_error', message: err.message || '加载讨论区失败' }
    } finally {
      if (epoch === detailEpoch) detailLoading.value = false
    }
  }

  const openDiscussion = (id: string) => {
    const target = String(id || '').trim()
    if (!target) return false
    if (hostMode === 'parent') {
      return postDiscussionOpenToParent(target)
    }
    if (hostMode === 'none') return false
    activeId.value = target
    panelView.value = 'detail'
    panelOpen.value = true
    void loadDetail(target)
    return true
  }

  const setViewing = (id: string) => {
    viewingId = id
    if (byId[id]) remember(byId[id])
  }

  // 从消息发起：服务端保证同一来源消息只有一个主讨论区，重复点击直接打开已有讨论区。
  const openForMessage = async (messageId: string) => {
    const existing = summaryByMessage[messageId]
    if (existing?.id) {
      openDiscussion(existing.id)
      return existing
    }
    const epoch = worldEpoch
    const result = await createDiscussion(messageId)
    if (epoch !== worldEpoch) return
    const item = remember(result.item)
    openDiscussion(item.id)
    return item
  }

  const openList = (channelId: string, worldId: string, tab: DiscussionListTab = 'active') => {
    if (hostMode !== 'self') return
    listChannelId.value = channelId
    listWorldId.value = worldId
    listTab.value = tab
    panelView.value = 'list'
    panelOpen.value = true
    void loadList()
  }

  const backToList = () => {
    // 从来源消息直接打开时列表尚无上下文：以当前讨论区的父频道为准。
    const current = activeId.value ? byId[activeId.value] : null
    if (current?.parentChannelId && listTab.value !== 'followed') {
      listChannelId.value = current.parentChannelId
      listWorldId.value = current.worldId
    } else if (current?.worldId && !listWorldId.value) {
      listWorldId.value = current.worldId
    }
    panelView.value = 'list'
    void loadList()
  }

  const closePanel = () => {
    panelOpen.value = false
    expanded.value = false
    detailEpoch += 1
    detailLoading.value = false
  }

  const loadList = async () => {
    const epoch = ++listEpoch
    const tab = listTab.value
    listLoading.value = true
    listError.value = ''
    try {
      let items: DiscussionView[]
      if (tab === 'followed') {
        items = await fetchFollowedDiscussions(listWorldId.value)
      } else {
        if (!listChannelId.value) {
          items = []
        } else {
          items = await fetchChannelDiscussions(listChannelId.value, tab === 'archived')
        }
      }
      if (epoch !== listEpoch) return
      listItems.value = items.map(remember)
      if (tab === 'followed') {
        followed.value = listItems.value
        followedWorldId.value = listWorldId.value
      }
    } catch (error) {
      if (epoch !== listEpoch) return
      listError.value = (error as Error).message || '加载失败'
    } finally {
      if (epoch === listEpoch) listLoading.value = false
    }
  }

  const loadFollowed = async (worldId: string) => {
    const epoch = ++followedEpoch
    if (!worldId) {
      followed.value = []
      followedWorldId.value = ''
      return
    }
    try {
      const items = await fetchFollowedDiscussions(worldId)
      if (epoch !== followedEpoch) return
      followed.value = items.map(remember)
      followedWorldId.value = worldId
    } catch {
      // 关注列表只用于未读角标，失败时保留旧值。
    }
  }

  // ---- 变更操作：成功后以服务端视图为准 ----
  const rememberInWorld = async (request: Promise<DiscussionView>) => {
    const epoch = worldEpoch
    const item = await request
    if (epoch === worldEpoch) return remember(item)
  }

  const patchState = (id: string, patch: DiscussionStatePatch) => rememberInWorld(updateDiscussion(id, patch))

  const toggleFollow = async (id: string, following: boolean) => {
    const epoch = worldEpoch
    const item = await setDiscussionFollow(id, following)
    if (epoch !== worldEpoch) return
    if (item) {
      remember(item)
    } else if (byId[id]) {
      byId[id] = { ...byId[id], following }
    }
    const current = byId[id]
    if (following && current && !followed.value.some((f) => f.id === id)) {
      followed.value = [current, ...followed.value]
    } else if (!following) {
      followed.value = followed.value.filter((f) => f.id !== id)
    }
    return byId[id]
  }

  const patchConfig = (id: string, patch: DiscussionConfigPatch) => rememberInWorld(updateDiscussionConfig(id, patch))

  // ---- 实时事件 ----
  const handleUpdated = (event: DiscussionUpdatedEvent) => {
    const id = String(event?.discussionId || '').trim()
    if (!id) return
    const prev = byId[id]
    if (prev && event.summary) {
      remember({ ...prev, ...event.summary } as DiscussionView)
    } else if (!prev && event.sourceMessageId && summaryByMessage[event.sourceMessageId] === null) {
      // 当前已渲染的来源消息刚创建了讨论区：按当前用户视角重新拉取摘要。
      requestSummary(event.parentChannelId, event.sourceMessageId, true)
    }
    if (activeId.value === id && panelOpen.value && event.reason !== 'message') {
      // 来源变化、状态与配置变化需要按当前用户重新解析（引用状态、权限、有效配置）。
      void loadDetail(id)
    }
  }

  const handleNotice = (event: DiscussionNoticeEvent) => {
    const id = String(event?.discussionId || '').trim()
    if (!id) return
    if (id === viewingId) return
    if (byId[id]) {
      byId[id] = { ...byId[id], unreadCount: (byId[id].unreadCount || 0) + 1 }
    }
    if (followed.value.some((f) => f.id === id)) {
      followed.value = followed.value.map((f) => (f.id === id ? { ...f, unreadCount: (f.unreadCount || 0) + 1 } : f))
    } else if (followedWorldId.value && followedWorldId.value === event.worldId) {
      void loadFollowed(followedWorldId.value)
    }
    lastNotice.value = event
  }

  // 世界切换时清理所有缓存，避免旧世界的摘要、面板与异步结果残留。
  const resetForWorld = (worldId: string) => {
    worldEpoch += 1
    followedEpoch += 1
    viewingId = ''
    for (const key of Object.keys(summaryByMessage)) delete summaryByMessage[key]
    for (const key of Object.keys(byId)) delete byId[key]
    pendingSummary.clear()
    closePanel()
    activeId.value = ''
    listItems.value = []
    listEpoch += 1
    followed.value = []
    followedWorldId.value = ''
    lastNotice.value = null
    if (worldId && hostMode === 'self') void loadFollowed(worldId)
  }

  return {
    hostMode,
    summaryByMessage,
    byId,
    panelOpen,
    panelView,
    activeId,
    active,
    expanded,
    detailLoading,
    detailError,
    listTab,
    listChannelId,
    listWorldId,
    listItems,
    listLoading,
    listError,
    followed,
    followedUnreadTotal,
    lastNotice,
    requestSummary,
    openDiscussion,
    setViewing,
    openForMessage,
    openList,
    backToList,
    closePanel,
    loadDetail,
    loadList,
    loadFollowed,
    patchState,
    toggleFollow,
    patchConfig,
    handleUpdated,
    handleNotice,
    resetForWorld,
  }
})

// 与 chat store 一样在模块级订阅网关事件；store 实例在首次使用时创建。
let discussionEventsBound = false
export const bindChannelDiscussionEvents = () => {
  if (discussionEventsBound) return
  discussionEventsBound = true
  chatEvent.on('channel-discussion-updated' as any, (event: any) => {
    useChannelDiscussionStore().handleUpdated(event as DiscussionUpdatedEvent)
  })
  chatEvent.on('channel-discussion-notice' as any, (event: any) => {
    useChannelDiscussionStore().handleNotice(event as DiscussionNoticeEvent)
  })
}

bindChannelDiscussionEvents()
