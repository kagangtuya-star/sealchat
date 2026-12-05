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
