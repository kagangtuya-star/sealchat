import type { DiscussionSourceRef, DiscussionView } from './api'

export const formatRelativeTime = (ms: number, now = Date.now()): string => {
  if (!ms) return ''
  const diff = Math.max(0, now - ms)
  const minute = 60_000
  if (diff < minute) return '刚刚'
  if (diff < 60 * minute) return `${Math.floor(diff / minute)} 分钟前`
  if (diff < 24 * 60 * minute) return `${Math.floor(diff / (60 * minute))} 小时前`
  if (diff < 7 * 24 * 60 * minute) return `${Math.floor(diff / (24 * 60 * minute))} 天前`
  const date = new Date(ms)
  return `${date.getMonth() + 1}月${date.getDate()}日`
}

// 来源消息下方的活动摘要：回复数、最近发言者与时间。只使用公开统计，不含悄悄话内容。
export const formatDiscussionActivity = (item: Pick<DiscussionView, 'replyCount' | 'lastSpeakerName' | 'lastMessageAt'>, now = Date.now()): string => {
  if (!item.replyCount) return '暂无回复'
  const parts = [`${item.replyCount} 条回复`]
  const when = formatRelativeTime(item.lastMessageAt, now)
  if (item.lastSpeakerName && when) {
    parts.push(`${item.lastSpeakerName} · ${when}`)
  } else if (when) {
    parts.push(when)
  }
  return parts.join(' · ')
}

export const DISCUSSION_AUTO_ARCHIVE_OPTIONS = [
  { label: '1 小时', value: 60 },
  { label: '24 小时', value: 24 * 60 },
  { label: '3 天', value: 3 * 24 * 60 },
  { label: '7 天', value: 7 * 24 * 60 },
  { label: '永不', value: 0 },
]

export interface DiscussionStatusNotice {
  text: string
  // 点击后取消归档；空串表示当前用户不能恢复。
  action: string
  // 恢复后聚焦输入框（「继续讨论」）。
  resume: boolean
}

// 输入区域上的状态提示：归档优先于锁定，恢复入口以服务端能力为准。
export const describeDiscussionStatus = (item: DiscussionView | null): DiscussionStatusNotice | null => {
  const can = item?.permissions
  if (!item || !can) return null
  if (item.isArchived) {
    const auto = item.archiveReason === 'auto'
    const resume = auto && (!item.isLocked || can.canModerate)
    return {
      text: auto ? '此讨论区因长期无人发言已自动归档' : '此讨论区已归档',
      action: can.canUnarchive ? (resume ? '继续讨论' : '取消归档') : '',
      resume,
    }
  }
  if (can.canSend) return null
  if (item.isLocked && !can.canModerate) return { text: '此讨论区已锁定，仅管理员可以发言。', action: '', resume: false }
  return { text: '你在父频道没有发言权限，或父频道已归档，只能查看。', action: '', resume: false }
}

export const describeSourceState = (source: DiscussionSourceRef | null): string => {
  switch (source?.status) {
    case 'available':
      return ''
    case 'deleted':
      return '来源消息已被删除'
    case 'revoked':
      return '来源消息已被撤回'
    default:
      return '来源消息当前不可见'
  }
}
