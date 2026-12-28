import type { DiscussionView } from './api'

// 列表与详情共用的更多菜单：只展示服务端返回的可用操作，空分组与多余分隔线不出现。
export type DiscussionMenuKey = 'rename' | 'copy-link' | 'source' | 'settings' | 'archive' | 'unarchive' | 'lock' | 'unlock' | 'delete'

export interface DiscussionMenuItem {
  key: DiscussionMenuKey
  label: string
  danger?: boolean
}

export const buildDiscussionMenu = (item: DiscussionView): DiscussionMenuItem[][] => {
  const can = item.permissions
  const groups: Array<Array<DiscussionMenuItem | false | undefined>> = [
    [
      can?.canManage && { key: 'rename', label: '重命名讨论区' },
      { key: 'copy-link', label: '复制链接' },
      { key: 'source', label: '回到来源消息' },
    ],
    [{ key: 'settings', label: '讨论区设置' }],
    [
      !item.isArchived && can?.canManage && { key: 'archive', label: '归档讨论区' },
      item.isArchived && can?.canUnarchive && { key: 'unarchive', label: '取消归档' },
      can?.canModerate && (item.isLocked ? { key: 'unlock', label: '解除锁定' } : { key: 'lock', label: '锁定讨论区' }),
    ],
    [can?.canDelete && { key: 'delete', label: '删除讨论区', danger: true }],
  ]
  return groups
    .map((group) => group.filter((entry): entry is DiscussionMenuItem => !!entry))
    .filter((group) => group.length > 0)
}
