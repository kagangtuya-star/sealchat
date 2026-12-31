import type { EmbedSafeMember } from '@channel-sdk/types'

interface MemberPage {
  items: { userId: string; nickname: string; role: string }[]
  total: number
}

export async function listWorldMembers(load: (page: number, pageSize: number) => Promise<MemberPage>, check: () => void) {
  const members = new Map<string, EmbedSafeMember>()
  const pageSize = 100
  check()
  for (let page = 1; ; page++) {
    const { items, total } = await load(page, pageSize)
    check()
    for (const { userId, nickname, role } of items) {
      if (!userId || !['owner', 'admin', 'member'].includes(role)) continue
      members.set(userId, { userId, displayName: nickname?.trim().slice(0, 512) || userId })
    }
    if (items.length < pageSize || page * pageSize >= total) break
  }
  return [...members.values()]
}
