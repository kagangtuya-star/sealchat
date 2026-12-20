import { hostDomain, type HostDomain, type HostEvent, type HostTopic } from '@channel-sdk/hostEvents'
import { randomEmbedId } from './channelEmbedProtocol'

interface Host {
  worldId: string
  channelId: string
  allowed: (capability: string) => boolean
  request: (method: string, params: object) => Promise<any>
  listen: (name: string, handler: (event: any) => void) => () => void
  emit: (topic: string, event: HostEvent) => void
}
interface Entry { id: string; revision?: number; publishSeq?: number; status?: string }
type Subscription = { dispose: () => void; ready: Promise<void> }

// A native invalidation is not proof of visibility. Compare only the server's
// actor-filtered metadata, never forward the native event or its audience.
export function createHostSubscriptions(host: Host) {
  const active = new Map<HostDomain, Subscription>()
  function subscribe(pattern: unknown) {
    const domain = hostDomain(pattern)
    if (domain !== 'system' && !host.allowed(`${domain}.read`)) throw new Error('CAPABILITY_DENIED')
    const existing = active.get(domain)
    if (existing) return existing.ready
    const disposers: Array<() => void> = []
    const sub: Subscription = { dispose: () => disposers.forEach(fn => fn()), ready: Promise.resolve() }
    active.set(domain, sub)
    const current = () => active.get(domain) === sub && (domain === 'system' || host.allowed(`${domain}.read`))
    const listen = (name: string, fn: (event: any) => void) => disposers.push(host.listen(name, fn))
    const channel = domain === 'notes'
    const emit = (type: HostTopic, entry?: Entry, data: unknown = {}, id = randomEmbedId('host')) => {
      if (!current()) return
      host.emit(`host:${domain}`, { id, type, timestamp: Date.now(), resourceId: entry?.id, revision: entry?.revision,
        scope: channel ? { type: 'channel', id: host.channelId } : { type: 'world', id: host.worldId }, data })
    }
    if (domain === 'system') {
      listen('connected', () => emit('system.resync'))
    } else if (domain === 'notifications') {
      sub.ready = host.request('notifications.check', {}).then(() => undefined)
      listen('host-notification', e => {
        if (!current() || e.worldId !== host.worldId) return
        void host.request('notifications.check', {}).then(() => {
          emit('notifications.received', undefined, { title: e.title, content: e.content, source: e.source }, e.id)
        }).catch(() => undefined)
      })
    } else {
      const known = new Map<string, Entry>()
      const refresh = async (id = '', hint = '') => {
        if (!current()) throw new Error('CAPABILITY_DENIED')
        const rows: Entry[] = await host.request(`${domain}.index`, { id })
        if (!current()) return
        if (!id) {
          known.clear()
          rows.forEach(row => known.set(row.id, row))
          return
        }
        const prev = known.get(id)
        const next = rows.find(row => row.id === id)
        if (!next) {
          if (known.delete(id)) emit(`${domain}.deleted`, { id })
          return
        }
        known.set(id, next)
        if (channel) {
          emit(hint === 'pushed' ? 'notes.pushed' : prev ? 'notes.updated' : 'notes.created', next)
        } else if (next.status === 'published' && next.publishSeq !== prev?.publishSeq) {
          emit(hint === 'revealed' ? 'clues.revealed' : 'clues.published', next, { publishSeq: next.publishSeq })
        } else if (prev?.status === 'published' && next.status !== 'published') {
          emit('clues.unpublished', next)
        } else emit(prev ? 'clues.updated' : 'clues.created', next)
      }
      sub.ready = refresh()
      let queue = sub.ready
      const enqueue = (id?: string, hint?: string) => {
        queue = queue.then(() => refresh(id, hint)).catch(() => undefined)
      }
      listen('connected', () => enqueue())
      if (channel) {
        for (const action of ['created', 'updated', 'deleted', 'pushed']) listen(`sticky-note-${action}`, e => {
          const n = e.stickyNote?.note
          if (n?.channelId === host.channelId && n.id) enqueue(n.id, action)
        })
      } else listen('world-clue-changed', e => {
        const c = e.worldClue
        if (c?.worldId === host.worldId && c.clueId && c.action !== 'edit-lock') enqueue(c.clueId, e.hostChange)
      })
    }
    void sub.ready.catch(() => { if (active.get(domain) === sub) unsubscribe(pattern) })
    return sub.ready
  }
  function unsubscribe(pattern: unknown) {
    const domain = hostDomain(pattern)
    active.get(domain)?.dispose()
    active.delete(domain)
  }
  return { subscribe, unsubscribe, dispose() { active.forEach(sub => sub.dispose()); active.clear() } }
}
