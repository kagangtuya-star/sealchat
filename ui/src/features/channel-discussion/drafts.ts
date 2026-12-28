import { HISTORY_SESSION_DRAFT_PREFIX, HISTORY_SESSION_DRAFT_WINDOW_PREFIX } from '@/utils/sessionDraftKeys'

export const discussionPaneId = (id: string) => `discussion-${id}`

// 只在确认讨论区已删除后调用；关闭面板、取消关注与归档都保留草稿。
export const clearDiscussionDraft = (id: string) => {
  try {
    sessionStorage.removeItem(`${HISTORY_SESSION_DRAFT_WINDOW_PREFIX}${discussionPaneId(id)}`)
    const raw = sessionStorage.getItem(HISTORY_SESSION_DRAFT_PREFIX)
    const store = raw ? JSON.parse(raw) : null
    if (store && typeof store === 'object' && id in store) {
      delete store[id]
      sessionStorage.setItem(HISTORY_SESSION_DRAFT_PREFIX, JSON.stringify(store))
    }
  } catch {
    // 草稿有独立的过期清理，存储不可用时无需处理。
  }
}
