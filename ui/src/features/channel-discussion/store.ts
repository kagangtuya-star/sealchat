import { defineStore } from 'pinia'
import { computed, nextTick, reactive, ref } from 'vue'
import { chatEvent } from '@/stores/chat'
import {
  createDiscussion,
  deleteDiscussion,
  DiscussionRequestError,
  fetchChannelDiscussions,
  fetchDiscussion,
  fetchDiscussionSummaries,
  fetchFollowedDiscussions,
  setDiscussionFollow,
  updateDiscussion,
  updateDiscussionConfig,
  type DiscussionConfigPatch,
  type DiscussionListPage,
  type DiscussionNoticeEvent,
  type DiscussionStatePatch,
  type DiscussionUpdatedEvent,
  type DiscussionView,
} from './api'
import { clearDiscussionDraft } from './drafts'
import { postDiscussionOpenToParent, resolveDiscussionHostMode } from './host'

const SUMMARY_BATCH_DELAY_MS = 60
const SUMMARY_BATCH_LIMIT = 100
const LIST_REFRESH_DELAY_MS = 150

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
  // 已确认删除的讨论区。ID 不会复用，迟到的响应与事件一律忽略，不能写回缓存。
  const deletedIds = new Set<string>()
  const inaccessibleIds = new Set<string>()
  const openedIds = new Set<string>()
  let openEpoch = 0
  const removingIds = new Set<string>()
  const lastDeleted = ref<{ id: string, title: string, wasActive: boolean, byMe: boolean } | null>(null)
  // 重连后递增，已挂载的来源消息摘要据此重新请求。
  const summaryRevision = ref(0)
  let worldEpoch = 0
  let viewingId = ''

  // 面板状态：当前打开的讨论区，或讨论区列表。关闭面板不改变讨论区本身（草稿保存在 iframe 会话中）。
  const panelOpen = ref(false)
  const panelView = ref<'detail' | 'list'>('list')
  const activeId = ref('')
  const expanded = ref(false)
  const detailLoading = ref(false)
  const detailReadyId = ref('')
  const detailError = ref<DiscussionPanelError | null>(null)
  let detailEpoch = 0

  const listTab = ref<DiscussionListTab>('active')
  const listChannelId = ref('')
  const listWorldId = ref('')
  const listItems = ref<DiscussionView[]>([])
  const listTruncated = ref(false)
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
    if (!item.id || deletedIds.has(item.id) || inaccessibleIds.has(item.id)) return item
    const prev = byId[item.id]
    // 列表与摘要接口不返回 source/config/creatorName，摘要也不返回 permissions，避免覆盖详情中已有的值。
    const merged: DiscussionView = {
      ...item,
      unreadCount: item.id === viewingId ? 0 : item.unreadCount,
      creatorName: item.creatorName || prev?.creatorName || '',
      source: item.source ?? prev?.source ?? null,
      config: item.config ?? prev?.config ?? null,
      permissions: item.permissions ?? prev?.permissions ?? null,
    }
    byId[item.id] = merged
    if (merged.sourceMessageId) {
      summaryByMessage[merged.sourceMessageId] = merged
    }
    return merged
  }

  const rememberAll = (items: DiscussionView[]) => items.filter((entry) => !deletedIds.has(entry.id) && !inaccessibleIds.has(entry.id)).map(remember)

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
        const before = chunk.map((id) => summaryByMessage[id])
        try {
          const items = await fetchDiscussionSummaries(channelId, chunk)
          if (epoch !== worldEpoch) return
          const found = new Set<string>()
          for (const item of items) {
            remember(item)
            found.add(item.sourceMessageId)
          }
          // 请求期间摘要已被更新（例如刚重新创建）时，以更新后的值为准。
          chunk.forEach((id, index) => {
            if (!found.has(id) && summaryByMessage[id] === before[index]) summaryByMessage[id] = null
          })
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
      if (epoch !== detailEpoch || activeId.value !== id || deletedIds.has(id) || item.id !== id) return
      inaccessibleIds.delete(id)
      openedIds.add(id)
      remember(item)
      detailReadyId.value = id
    } catch (error) {
      if (epoch !== detailEpoch || activeId.value !== id) return
      const err = error as DiscussionRequestError
      if (handleUnavailable(id, err)) return
      detailError.value = { code: err.code || 'internal_error', message: err.message || '加载讨论区失败' }
    } finally {
      if (epoch === detailEpoch) detailLoading.value = false
    }
  }

  // 失权和删除都清除可见内容，只有确认删除才清除草稿。
  const forget = (id: string) => {
    const prev = byId[id]
    if (detailReadyId.value === id) detailReadyId.value = ''
    if (prev && summaryByMessage[prev.sourceMessageId]?.id === id) summaryByMessage[prev.sourceMessageId] = null
    delete byId[id]
    listItems.value = listItems.value.filter((entry) => entry.id !== id)
    followed.value = followed.value.filter((entry) => entry.id !== id)
    if (lastNotice.value?.discussionId === id) lastNotice.value = null
    if (viewingId === id) viewingId = ''
  }

  const handleDeleted = (id: string) => {
    if (!id || deletedIds.has(id)) return
    deletedIds.add(id)
    openedIds.delete(id)
    inaccessibleIds.delete(id)
    const title = byId[id]?.title || ''
    const wasActive = activeId.value === id && panelOpen.value && panelView.value === 'detail'
    if (wasActive) backToList()
    forget(id)
    if (activeId.value === id) {
      activeId.value = ''
      detailEpoch += 1
      detailLoading.value = false
      detailError.value = null
    }
    lastDeleted.value = { id, title, wasActive, byMe: removingIds.has(id) }
    clearDiscussionDraft(id)
    // Vue 卸载 iframe 后再收尾，避免卸载时保存的草稿残留。
    void nextTick(() => clearDiscussionDraft(id))
  }

  const handleUnavailable = (id: string, err: DiscussionRequestError) => {
    if (id && err.deletedId === id) {
      handleDeleted(id)
      return true
    }
    if (err.code === 'forbidden' || err.code === 'not_found') {
      inaccessibleIds.add(id)
      forget(id)
      if (activeId.value === id) {
        detailEpoch += 1
        detailLoading.value = false
        detailError.value = { code: err.code, message: err.message }
      }
    }
    return false
  }

  // 管理操作被拒保留原界面；确认失权或删除时按访问状态处理。
  const removeDiscussion = async (id: string) => {
    const epoch = worldEpoch
    removingIds.add(id)
    try {
      await deleteDiscussion(id)
      handleDeleted(id)
    } catch (error) {
      if (epoch !== worldEpoch && !(error as DiscussionRequestError).deletedId) return
      if (!handleUnavailable(id, error as DiscussionRequestError)) throw error
    } finally {
      removingIds.delete(id)
    }
  }

  const openDiscussion = (id: string) => {
    const target = String(id || '').trim()
    if (!target || deletedIds.has(target)) return false
    openEpoch += 1
    if (hostMode === 'parent') {
      return postDiscussionOpenToParent(target)
    }
    if (hostMode === 'none') return false
    detailReadyId.value = ''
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
    const intent = ++openEpoch
    const existing = summaryByMessage[messageId]
    if (existing?.id) {
      openDiscussion(existing.id)
      return existing
    }
    const epoch = worldEpoch
    const result = await createDiscussion(messageId)
    if (epoch !== worldEpoch || intent !== openEpoch || deletedIds.has(result.item.id) || inaccessibleIds.has(result.item.id)) return
    const item = remember(result.item)
    openDiscussion(item.id)
    return item
  }

  const openList = (channelId: string, worldId: string, tab: DiscussionListTab = 'active') => {
    if (hostMode !== 'self') return
    openEpoch += 1
    listChannelId.value = channelId
    listWorldId.value = worldId
    listTab.value = tab
    panelView.value = 'list'
    panelOpen.value = true
    void loadList()
  }

  const backToList = (fallbackChannelId = '', fallbackWorldId = '') => {
    openEpoch += 1
    // 从来源消息直接打开时列表尚无上下文：以当前讨论区的父频道为准。
    const current = activeId.value ? byId[activeId.value] : null
    if (current?.parentChannelId && listTab.value !== 'followed') {
      listChannelId.value = current.parentChannelId
      listWorldId.value = current.worldId
    } else if (current?.worldId && !listWorldId.value) {
      listWorldId.value = current.worldId
    }
    // 直接从链接打开且讨论区不可用时没有任何上下文，退回当前频道。
    if (!listChannelId.value) listChannelId.value = fallbackChannelId
    if (!listWorldId.value) listWorldId.value = fallbackWorldId
    panelView.value = 'list'
    void loadList()
  }

  const closePanel = () => {
    openEpoch += 1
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
      let page: DiscussionListPage = { items: [], truncated: false }
      if (tab === 'followed') {
        page = await fetchFollowedDiscussions(listWorldId.value)
      } else if (listChannelId.value) {
        page = await fetchChannelDiscussions(listChannelId.value, tab === 'archived')
      }
      if (epoch !== listEpoch) return
      listItems.value = rememberAll(page.items)
      listTruncated.value = page.truncated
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
      const page = await fetchFollowedDiscussions(worldId)
      if (epoch !== followedEpoch) return
      followed.value = rememberAll(page.items)
      followedWorldId.value = worldId
    } catch {
      // 关注列表只用于未读角标，失败时保留旧值。
    }
  }

  // 归档、锁定与新建会改变列表归属、排序与可用操作：列表可见时合并刷新，不逐项请求。
  let listRefreshTimer: ReturnType<typeof setTimeout> | null = null
  const scheduleListRefresh = () => {
    if (listRefreshTimer || !panelOpen.value || panelView.value !== 'list') return
    listRefreshTimer = setTimeout(() => {
      listRefreshTimer = null
      if (panelOpen.value && panelView.value === 'list') void loadList()
    }, LIST_REFRESH_DELAY_MS)
  }

  // ---- 变更操作：成功后以服务端视图为准 ----
  const rememberInWorld = async (id: string, request: Promise<DiscussionView | null>) => {
    const epoch = worldEpoch
    try {
      const item = await request
      if (epoch === worldEpoch && !deletedIds.has(id) && !inaccessibleIds.has(id)) return item && remember(item)
    } catch (error) {
      if (epoch !== worldEpoch || handleUnavailable(id, error as DiscussionRequestError)) return
      throw error
    }
  }

  const patchState = async (id: string, patch: DiscussionStatePatch) => {
    const item = await rememberInWorld(id, updateDiscussion(id, patch))
    scheduleListRefresh()
    return item
  }

  const refreshItem = async (id: string) => (await rememberInWorld(id, fetchDiscussion(id))) ?? undefined

  const toggleFollow = async (id: string, following: boolean) => {
    const item = await rememberInWorld(id, setDiscussionFollow(id, following))
    if (item === undefined) return
    if (!item && byId[id]) {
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

  const patchConfig = (id: string, patch: DiscussionConfigPatch) => rememberInWorld(id, updateDiscussionConfig(id, patch))

  // ---- 实时事件 ----
  const handleUpdated = (event: DiscussionUpdatedEvent) => {
    const id = String(event?.discussionId || '').trim()
    if (!id || deletedIds.has(id)) return
    if (event.reason === 'access_lost') {
      handleUnavailable(id, new DiscussionRequestError('无权访问该讨论区', 'forbidden', 403))
      return
    }
    if (event.reason === 'deleted') {
      // 尚未加载过该讨论区时没有本地摘要可依据，用事件中的来源消息定位。
      if (event.sourceMessageId && summaryByMessage[event.sourceMessageId]?.id === id) summaryByMessage[event.sourceMessageId] = null
      handleDeleted(id)
      return
    }
    const prev = byId[id]
    if (prev && event.summary) {
      remember({ ...prev, ...event.summary } as DiscussionView)
    } else if (!prev && event.parentChannelId && event.sourceMessageId && summaryByMessage[event.sourceMessageId] !== undefined) {
      // 当前已渲染的来源消息刚创建（或删除后重新创建）了讨论区：按当前用户视角重新拉取摘要。
      requestSummary(event.parentChannelId, event.sourceMessageId, true)
    }
    if (activeId.value === id && panelOpen.value && event.reason !== 'message') {
      // 来源变化、状态与配置变化需要按当前用户重新解析（引用状态、权限、有效配置）。
      void loadDetail(id)
    }
    if (event.reason === 'state' || event.reason === 'created') scheduleListRefresh()
  }

  // 断线期间事件不会补发。先使旧响应和缓存失效，再核验曾打开过的详情（可能有草稿）。
  const handleReconnected = () => {
    const epoch = ++worldEpoch
    detailEpoch += 1
    listEpoch += 1
    followedEpoch += 1
    detailLoading.value = false
    listLoading.value = false
    detailReadyId.value = ''
    viewingId = ''
    inaccessibleIds.clear()
    for (const key of Object.keys(summaryByMessage)) delete summaryByMessage[key]
    for (const key of Object.keys(byId)) delete byId[key]
    listItems.value = []
    followed.value = []
    lastNotice.value = null
    summaryRevision.value += 1
    if (hostMode !== 'self') return
    if (followedWorldId.value) void loadFollowed(followedWorldId.value)
    const visible = panelOpen.value && panelView.value === 'detail' ? activeId.value : ''
    if (panelOpen.value && panelView.value === 'list') void loadList()
    if (visible) void loadDetail(visible)
    const recheck = async () => {
      for (const id of [...openedIds]) {
        if (epoch !== worldEpoch) return
        if (id === visible || deletedIds.has(id)) continue
        try {
          await fetchDiscussion(id)
        } catch (error) {
          if (epoch === worldEpoch && !(panelOpen.value && activeId.value === id && panelView.value === 'detail')) {
            handleUnavailable(id, error as DiscussionRequestError)
          }
        }
      }
    }
    void recheck()
  }

  const handleNotice = (event: DiscussionNoticeEvent) => {
    const id = String(event?.discussionId || '').trim()
    if (!id || deletedIds.has(id) || inaccessibleIds.has(id)) return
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
    openedIds.clear()
    inaccessibleIds.clear()
    detailReadyId.value = ''
    followedEpoch += 1
    viewingId = ''
    for (const key of Object.keys(summaryByMessage)) delete summaryByMessage[key]
    for (const key of Object.keys(byId)) delete byId[key]
    pendingSummary.clear()
    closePanel()
    activeId.value = ''
    listItems.value = []
    listTruncated.value = false
    listChannelId.value = ''
    listWorldId.value = ''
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
    detailReadyId,
    detailError,
    listTab,
    listChannelId,
    listWorldId,
    listItems,
    listTruncated,
    listLoading,
    listError,
    followed,
    followedUnreadTotal,
    lastNotice,
    lastDeleted,
    summaryRevision,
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
    refreshItem,
    removeDiscussion,
    toggleFollow,
    patchConfig,
    handleUpdated,
    handleNotice,
    handleReconnected,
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
  let connectedBefore = false
  chatEvent.on('connected' as any, () => {
    if (connectedBefore) useChannelDiscussionStore().handleReconnected()
    connectedBefore = true
  })
}

bindChannelDiscussionEvents()
