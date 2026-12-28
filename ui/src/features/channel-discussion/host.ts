// 讨论区面板只挂载在主界面（HomeView）。页内分屏 iframe 中的入口通过 postMessage 请求主界面打开；
// 其它嵌入场景（分屏页、小剧场、浮窗）没有宿主，入口只展示摘要，不提供打开操作。

export const DISCUSSION_OPEN_MESSAGE = 'sealchat.discussion.open'

export type DiscussionHostMode = 'self' | 'parent' | 'none'

const readHashQuery = (): URLSearchParams => {
  if (typeof window === 'undefined') return new URLSearchParams()
  const hash = window.location.hash || ''
  const index = hash.indexOf('?')
  return new URLSearchParams(index >= 0 ? hash.slice(index + 1) : '')
}

export const resolveDiscussionHostMode = (): DiscussionHostMode => {
  if (typeof window === 'undefined') return 'none'
  if (window.parent === window) {
    return readHashQuery().get('discussion') === '1' ? 'none' : 'self'
  }
  const query = readHashQuery()
  if (query.get('inlineSplit') === '1' && query.get('discussion') !== '1') {
    return 'parent'
  }
  return 'none'
}

// 主界面在「继续讨论」成功后请求讨论区窗格聚焦输入框；只聚焦，不发送任何内容。
export const DISCUSSION_FOCUS_MESSAGE = 'sealchat.discussion.focus-input'

export const isDiscussionFocusMessage = (event: MessageEvent, discussionId?: string): boolean => (
  event.origin === window.location.origin && event.source === window.parent && window.parent !== window
  && event.data?.type === DISCUSSION_FOCUS_MESSAGE && !!discussionId && event.data.discussionId === discussionId
)

export interface DiscussionOpenMessage {
  type: typeof DISCUSSION_OPEN_MESSAGE
  discussionId: string
}

export const postDiscussionOpenToParent = (discussionId: string) => {
  try {
    window.parent.postMessage({ type: DISCUSSION_OPEN_MESSAGE, discussionId } satisfies DiscussionOpenMessage, window.location.origin)
    return true
  } catch {
    return false
  }
}

export const parseDiscussionOpenMessage = (event: MessageEvent): string => {
  if (typeof window === 'undefined' || event.origin !== window.location.origin || event.source === window) return ''
  const data = event.data as Partial<DiscussionOpenMessage> | null
  if (!data || data.type !== DISCUSSION_OPEN_MESSAGE || typeof data.discussionId !== 'string') return ''
  return data.discussionId.trim()
}
