export const hostTopics = {
  notes: ['created', 'updated', 'deleted', 'pushed'],
  clues: ['created', 'updated', 'deleted', 'published', 'revealed', 'unpublished'],
  notifications: ['received'],
  system: ['resync'],
} as const
export type HostDomain = keyof typeof hostTopics
export type HostTopic = { [D in HostDomain]: `${D}.${typeof hostTopics[D][number]}` }[HostDomain]
export type HostPattern = HostTopic | `${HostDomain}.*`
export interface HostEvent<T = unknown> {
  id: string
  type: HostTopic
  timestamp: number
  scope: { type: 'world' | 'channel' | 'user'; id: string }
  resourceId?: string
  revision?: number
  data: T
}
export function hostDomain(pattern: unknown): HostDomain {
  if (typeof pattern === 'string') {
    for (const domain of Object.keys(hostTopics) as HostDomain[]) {
      if (pattern === `${domain}.*` || hostTopics[domain].some(action => pattern === `${domain}.${action}`)) return domain
    }
  }
  throw new Error('INVALID_PARAMS')
}
export const hostMethods = new Map<string, string>([
  ['notes.list', 'notes.read'], ['notes.get', 'notes.read'], ['notes.create', 'notes.write'],
  ['notes.update', 'notes.write'], ['notes.delete', 'notes.write'], ['notes.push', 'notes.push'],
  ['clues.list', 'clues.read'], ['clues.get', 'clues.read'], ['clues.create', 'clues.write'],
  ['clues.update', 'clues.write'], ['clues.delete', 'clues.write'], ['clues.publish', 'clues.publish'],
  ['clues.reveal', 'clues.publish'], ['clues.unpublish', 'clues.publish'],
  ['notifications.show', 'notifications.show'], ['notifications.push', 'notifications.push'],
])
export interface NoteInput { title?: string; content?: string; color?: string; isPinned?: boolean }
export interface HostNote extends Required<NoteInput> {
  id: string; channelId: string; creatorId: string; updatedAt: number; visibility: string
}
export interface ClueInput {
  title?: string; content?: string; contentFormat?: 'plain' | 'tiptap'; kind?: string
  imageAttachmentId?: string; imageUrl?: string; embedUrl?: string
}
export interface HostClueSummary {
  id: string; worldId: string; title: string; revision: number; publishSeq: number
  effectiveAccess: string; status: string; kind: string
}
export interface HostClue extends HostClueSummary { content: string; contentFormat: string }
export interface PresentationInput { clueId: string; expectedPublishSeq: number }
export interface HostNotification { title: string; content: string }
export type NotificationTarget = { type: 'channel' | 'world' } | { type: 'users'; userIds: string[] }
