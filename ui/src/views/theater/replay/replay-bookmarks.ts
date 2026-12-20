import type { ReplayBeat } from './replay-engine'

export interface ReplayBookmark {
  index: number
  messageId: string
  speaker: string
  preview: string
}

export function bookmarkId(beat: ReplayBeat) {
  return beat.message?.id ? `message:${beat.message.id}` : `stage:${beat.index}`
}

export function readBookmarks(key: string): Map<string, ReplayBookmark> {
  const result = new Map<string, ReplayBookmark>()
  if (!key) return result
  const raw = localStorage.getItem(key)
  if (!raw) return result
  let items: unknown
  try {
    items = JSON.parse(raw)
  } catch {
    return result
  }
  if (!Array.isArray(items)) return result
  for (const item of items) {
    if (!item || !Number.isSafeInteger(item.index) || item.index < 0 ||
      typeof item.messageId !== 'string' || typeof item.speaker !== 'string' || typeof item.preview !== 'string') continue
    const id = item.messageId ? `message:${item.messageId}` : `stage:${item.index}`
    result.set(id, item)
  }
  return result
}

export function toggleBookmark(key: string, beat: ReplayBeat, speaker: string, text: string) {
  // Read again before writing so a second tab's additions aren't lost.
  const items = readBookmarks(key)
  const id = bookmarkId(beat)
  if (!items.delete(id)) {
    items.set(id, {
      index: beat.index,
      messageId: beat.message?.id || '',
      speaker: speaker.slice(0, 64),
      preview: text.slice(0, 100),
    })
  }
  if (items.size) localStorage.setItem(key, JSON.stringify([...items.values()]))
  else localStorage.removeItem(key)
  return items
}
