// Canonical SealChat Channel Embed / Channel App frontend SDK v1.
// The public IIFE (`/api/v1/channel-embed-sdk.js`), the ESM module
// (`/api/v1/channel-app-sdk.mjs`), SealChat's own frontend and the Dev Runtime
// all use this file; generated copies must not be edited by hand.
import {
  CHANNEL_EMBED_EVENT,
  CHANNEL_EMBED_HANDSHAKE,
  CHANNEL_EMBED_HANDSHAKE_ACK,
  CHANNEL_EMBED_REQUEST,
  CHANNEL_EMBED_RESPONSE,
  type EmbedErrorCode,
  type EmbedEvent,
  type EmbedHandshakeAck,
  randomEmbedId,
} from './protocol'
import type {
  ChannelAppRuntimeInfo,
  EmbedCharacterCardApiStatus,
  EmbedCharacterCardCurrentResult,
  EmbedCharacterCardSnapshot,
  EmbedCharacterCardUpdateResult,
  EmbedCharacterRosterItem,
  EmbedMemberListScope,
  EmbedPermissionSummary,
  EmbedSafeMember,
  EmbedTheaterCharacterSnapshot,
  EmbedTheaterDialogueMessage,
  EmbedTheaterDialogueMessageRemoved,
  EmbedAttachment,
  EmbedWorldAdmin,
  ChannelAppInteropAppView,
  ChannelAppInteropBinding,
  ChannelAppInteropCandidate,
  ChannelAppInteropDescription,
  ChannelAppInteropEvent,
  ChannelAppInteropHandleInfo,
  ChannelAppInteropStorageItem,
  ChannelAppInteropStorageList,
  ChannelAppInteropTarget,
  ChannelAppInteropTargetRef,
} from './types'
import { BACKEND_CALL_TIMEOUT_MS, type ChannelAppState } from './backend'
import { hostDomain, type HostPattern, type HostEvent, type HostNote, type NoteInput, type HostClue,
  type HostClueSummary, type ClueInput, type PresentationInput, type HostNotification, type NotificationTarget } from './hostEvents'
import { embedViewport } from './viewport'
export type * from './hostEvents'

export class SealChatEmbedError extends Error {
  code: EmbedErrorCode | string
  details?: unknown
  constructor(error: { code: EmbedErrorCode | string; message: string; details?: unknown }) {
    super(error.message)
    this.name = 'SealChatEmbedError'
    this.code = error.code
    this.details = error.details
  }
}

type EventHandler = (payload: any, event?: EmbedEvent) => void
type ClosedHandler = (event?: EmbedEvent) => void

// The local customization adapter implements this without a DOM or MessageChannel.
export interface ChannelClientTransport {
  onmessage: ((message: MessageEvent) => void) | null
  postMessage(value: unknown): void
  start?(): void
  close(): void
}

const readAppRuntime = (): ChannelAppRuntimeInfo | null => {
  if (typeof window === 'undefined') return null
  const value = (window as any).__SEALCHAT_APP__
  if (!value || typeof value !== 'object' || typeof value.resourceBase !== 'string') return null
  return value as ChannelAppRuntimeInfo
}

// resolveAppAssetURL maps a package-relative frontend path to the URL the
// platform selected (SealChat gateway or verified CDN). Outside a managed app
// document it resolves against the current document.
export const resolveAppAssetURL = (relative: string, runtime: ChannelAppRuntimeInfo | null = readAppRuntime()): string => {
  const value = String(relative || '').replace(/^\.\//, '')
  if (!value || value.startsWith('/') || value.includes('\\') || /^[a-z][a-z0-9+.-]*:/i.test(value)
    || value.split(/[?#]/, 1)[0].split('/').some((part) => part === '..' || part === '.' || part === '')) {
    throw new SealChatEmbedError({ code: 'INVALID_PARAMS', message: 'Asset path must be package-relative' })
  }
  if (runtime) return runtime.resourceBase + value
  if (typeof document !== 'undefined' && document.baseURI) return new URL(value, document.baseURI).toString()
  return value
}

export class ChannelEmbedClient {
  private readonly port: ChannelClientTransport
  private readonly sessionId: string
  private contextVersion: number
  private requestCounter = 0
  private pending = new Map<string, { resolve: (value: any) => void; reject: (reason: unknown) => void; timer: ReturnType<typeof setTimeout> | undefined }>()
  private handlers = new Map<string, Set<EventHandler>>()
  private closedHandlers = new Set<ClosedHandler>()
  private storageSeq = 0
  private storageResyncing = false
  private closed = false
  private currentCapabilities: string[]
  get capabilities(): readonly string[] { return this.currentCapabilities }

  constructor(port: ChannelClientTransport, sessionId: string, contextVersion: number, capabilities: string[] = []) {
    this.port = port
    this.sessionId = sessionId
    this.contextVersion = contextVersion
    this.currentCapabilities = [...capabilities]
    port.onmessage = (message) => this.handleMessage(message.data)
    port.start?.()
  }

  private handleMessage(value: unknown) {
    if (!value || typeof value !== 'object') return
    const data = value as Record<string, any>
    if (data.version !== 1) return
    if (data.type === CHANNEL_EMBED_RESPONSE && data.sessionId === this.sessionId && typeof data.requestId === 'string') {
      const pending = this.pending.get(data.requestId)
      if (!pending) return
      this.pending.delete(data.requestId)
      clearTimeout(pending.timer)
      if (data.ok) pending.resolve(data.result)
      else pending.reject(new SealChatEmbedError(data.error || { code: 'INTERNAL_ERROR', message: 'Embed request failed' }))
      return
    }
    if (data.type === CHANNEL_EMBED_EVENT && data.sessionId === this.sessionId && typeof data.topic === 'string') {
      if (['context.changed', 'connection.changed', 'capabilities.changed'].includes(data.topic)) this.clearFrames()
      if (data.topic === 'context.changed' && Array.isArray(data.payload?.capabilities)) this.currentCapabilities = [...data.payload.capabilities]
      if (data.topic === 'capabilities.changed' && Array.isArray(data.payload)) this.currentCapabilities = [...data.payload]
      if (typeof (data as any).contextVersion === 'number') this.contextVersion = (data as any).contextVersion
      if (data.topic === 'session.closed') {
        this.close(data as EmbedEvent)
        return
      }
      if (data.topic === 'storage.changed' && Number.isInteger(data.seq)) {
        const seq = Number(data.seq)
        const payload = data.payload as Record<string, any> | undefined
        if (seq <= this.storageSeq) return
        if (payload?.snapshot) {
          this.storageSeq = seq
          this.emit('storage.changed', { kind: 'resynced', seq, snapshot: payload.snapshot }, data as EmbedEvent)
          return
        }
        if (seq > this.storageSeq + 1) {
          if (!this.storageResyncing) {
            this.storageResyncing = true
            void this.request('storage.snapshot').then((snapshot: any) => {
              const snapshotSeq = Number(snapshot?.seq || seq)
              const nextSeq = Number.isFinite(snapshotSeq) ? snapshotSeq : seq
              // Contiguous events may have moved past a slow snapshot.
              if (nextSeq < this.storageSeq) return
              this.storageSeq = nextSeq
              this.emit('storage.changed', { kind: 'resynced', seq: this.storageSeq, snapshot }, data as EmbedEvent)
            }).catch(() => {
              // Host may also deliver an authoritative snapshot event.
            }).finally(() => { this.storageResyncing = false })
          }
          return
        }
        this.storageSeq = seq
        const kind = payload?.op === 'delete' ? 'delete' : 'set'
        this.emit('storage.changed', { kind, seq, ...payload }, data as EmbedEvent)
        return
      }
      if (typeof window !== 'undefined' && typeof CustomEvent !== 'undefined') window.dispatchEvent(new CustomEvent('sealchat:embed:event', { detail: data }))
      this.emit(data.topic, (data as EmbedEvent).payload, data as EmbedEvent)
    }
  }

  private emit(topic: string, payload: any, event?: EmbedEvent) {
    this.handlers.get(topic)?.forEach((handler) => handler(payload, event))
    this.handlers.get('*')?.forEach((handler) => handler(payload, event))
  }

  request<T = unknown>(method: string, params?: unknown, timeoutMs = 10_000): Promise<T> {
    if (this.closed) return Promise.reject(new SealChatEmbedError({ code: 'SESSION_EXPIRED', message: 'Embed session closed' }))
    const requestId = randomEmbedId(`r${++this.requestCounter}`)
    return new Promise<T>((resolve, reject) => {
      const timer = timeoutMs > 0 && timeoutMs <= 0x7fffffff ? setTimeout(() => {
        this.pending.delete(requestId)
        reject(new SealChatEmbedError({ code: 'TIMEOUT', message: `${method} timeout` }))
      }, timeoutMs) : undefined
      this.pending.set(requestId, { resolve, reject, timer })
      try {
        this.port.postMessage({ type: CHANNEL_EMBED_REQUEST, version: 1, sessionId: this.sessionId, requestId, method, contextVersion: this.contextVersion, params })
      } catch {
        clearTimeout(timer)
        this.pending.delete(requestId)
        reject(new SealChatEmbedError({ code: 'INVALID_PARAMS', message: 'Request cannot be cloned' }))
      }
    })
  }

  on(topic: string, handler: EventHandler) { const set = this.handlers.get(topic) || new Set<EventHandler>(); set.add(handler); this.handlers.set(topic, set); return () => this.off(topic, handler) }
  off(topic: string, handler: EventHandler) { this.handlers.get(topic)?.delete(handler) }
  onClosed(handler: ClosedHandler) {
    if (this.closed) {
      queueMicrotask(() => handler())
      return () => undefined
    }
    this.closedHandlers.add(handler)
    return () => this.closedHandlers.delete(handler)
  }
  close(event?: EmbedEvent) {
    if (this.closed) return
    if (!event) {
      try { this.port.postMessage({ type: CHANNEL_EMBED_REQUEST, version: 1, sessionId: this.sessionId, requestId: randomEmbedId('close'), method: 'session.close', contextVersion: this.contextVersion }) } catch { /* already detached */ }
    }
    this.closed = true
    this.clearFrames()
    this.pending.forEach((pending) => { clearTimeout(pending.timer); pending.reject(new SealChatEmbedError({ code: 'SESSION_EXPIRED', message: 'Embed session closed' })) })
    this.pending.clear()
    this.closedHandlers.forEach((handler) => {
      try { handler(event) } catch { /* subscriber errors must not break cleanup */ }
    })
    this.closedHandlers.clear()
    this.handlers.clear()
    this.port.close()
  }

  readonly context = { get: () => this.request('context.get'), onChanged: (handler: EventHandler) => this.on('context.changed', handler) }
  readonly theater = {
    dialogue: {
      subscribe: (params: { identityId: string }) => this.request<{ identityId: string }>('theater.dialogue.subscribe', params),
      subscribeMany: (params: { identityIds: readonly string[] }) => this.request<{ identityIds: string[] }>('theater.dialogue.subscribeMany', params),
      unsubscribe: () => this.request('theater.dialogue.unsubscribe'),
      onCreated: (handler: (payload: EmbedTheaterDialogueMessage) => void) => this.on('theater.dialogue.created', handler),
      onUpdated: (handler: (payload: EmbedTheaterDialogueMessage) => void) => this.on('theater.dialogue.updated', handler),
      onRemoved: (handler: (payload: EmbedTheaterDialogueMessageRemoved) => void) => this.on('theater.dialogue.removed', handler),
    },
    character: {
      get: (params: { identityId: string }) => this.request<EmbedTheaterCharacterSnapshot>('theater.character.get', params),
      subscribe: (params: { identityId: string }) => this.request<EmbedTheaterCharacterSnapshot>('theater.character.subscribe', params),
      unsubscribe: () => this.request('theater.character.unsubscribe'),
      onChanged: (handler: (payload: EmbedTheaterCharacterSnapshot) => void) => this.on('theater.character.changed', handler),
    },
  }
  readonly user = { getCurrent: () => this.request('user.getCurrent') }
  readonly member = { getCurrent: () => this.request('member.getCurrent') }
  readonly members = { list: (params: { scope: EmbedMemberListScope; cursor?: string }) => this.request<EmbedSafeMember[] | EmbedWorldAdmin[]>('members.list', params), onChanged: (handler: EventHandler) => this.on('members.changed', handler) }
  readonly characters = {
    list: () => this.request('characters.list'),
    listRoster: () => this.request<EmbedCharacterRosterItem[]>('characters.listRoster'),
    getCurrent: () => this.request('characters.getCurrent'),
    onChanged: (handler: EventHandler) => this.on('characters.changed', handler),
  }
  readonly characterCard = {
    getStatus: () => this.request<EmbedCharacterCardApiStatus>('characterCard.getStatus'),
    getCurrent: () => this.request<EmbedCharacterCardCurrentResult>('characterCard.getCurrent'),
    listSnapshots: () => this.request<EmbedCharacterCardSnapshot[]>('characterCard.listSnapshots'),
    getSnapshot: (params: { identityId: string }) => this.request<EmbedCharacterCardSnapshot | null>('characterCard.getSnapshot', params),
    updateAttrs: (attrsPatch: Record<string, any>) => this.request<EmbedCharacterCardUpdateResult>('characterCard.updateAttrs', { attrs: attrsPatch }),
  }
  readonly permissions = { getCurrent: () => this.request<EmbedPermissionSummary>('permissions.getCurrent'), onChanged: (handler: EventHandler) => this.on('permissions.changed', handler) }
  readonly channel = { getState: () => this.request('channel.getState') }
  readonly connection = { getState: () => this.request('connection.getState'), onChanged: (handler: EventHandler) => this.on('connection.changed', handler) }
  readonly session = { onClosed: (handler: ClosedHandler) => this.onClosed(handler) }
  readonly storage = {
    get: (key: string) => this.request('storage.get', { key }),
    set: (key: string, value: unknown, options?: { ifRevision?: number }) => this.request('storage.set', { key, value, ifRevision: options?.ifRevision }),
    delete: (key: string, options?: { ifRevision?: number }) => this.request('storage.delete', { key, ifRevision: options?.ifRevision }),
    list: (options?: { prefix?: string; cursor?: string }) => this.request('storage.list', options || {}),
    snapshot: () => this.request('storage.snapshot'),
    onChanged: (handler: EventHandler) => this.on('storage.changed', handler),
  }
  readonly hostEvents = {
    on: (pattern: HostPattern, filter: { resourceId: string } | ((event: HostEvent) => void), handler?: (event: HostEvent) => void) => {
      const domain = hostDomain(pattern)
      const fn = typeof filter === 'function' ? filter : handler
      if (!fn) throw new SealChatEmbedError({ code: 'INVALID_PARAMS', message: 'Missing event handler' })
      const topic = `host:${domain}`
      const off = this.on(topic, (event: HostEvent) => {
        if ((pattern === event.type || pattern === `${domain}.*`) && (typeof filter === 'function' || filter.resourceId === event.resourceId)) fn(event)
      })
      const ready = this.request('hostEvents.subscribe', { pattern })
      void ready.catch(() => off())
      return Object.assign(() => {
        off()
        if (!this.handlers.get(topic)?.size) void this.request('hostEvents.unsubscribe', { pattern }).catch(() => undefined)
      }, { ready })
    },
  }
  readonly notes = {
    list: () => this.request<HostNote[]>('notes.list'),
    get: (params: { noteId: string }) => this.request<HostNote>('notes.get', params),
    create: (params: NoteInput & { visibility?: 'owner' | 'all' }) => this.request<HostNote>('notes.create', params),
    update: (params: NoteInput & { noteId: string }) => this.request<HostNote>('notes.update', params),
    delete: (params: { noteId: string }) => this.request<void>('notes.delete', params),
    push: (params: { noteId: string; targetUserIds: string[] }) => this.request<void>('notes.push', params),
  }
  readonly clues = {
    list: () => this.request<HostClueSummary[]>('clues.list'),
    get: (params: { clueId: string }) => this.request<HostClue>('clues.get', params),
    create: (params: ClueInput & { title: string }) => this.request<HostClue>('clues.create', params),
    update: (params: ClueInput & { clueId: string; expectedRevision: number }) => this.request<HostClue>('clues.update', params),
    delete: (params: { clueId: string; expectedRevision: number }) => this.request<void>('clues.delete', params),
    publish: (params: PresentationInput) => this.request<HostClue>('clues.publish', params),
    reveal: (params: PresentationInput & { targetUserIds: string[] }) => this.request<HostClue>('clues.reveal', params),
    unpublish: (params: PresentationInput) => this.request<HostClue>('clues.unpublish', params),
  }
  readonly notifications = {
    show: (params: HostNotification) => this.request<void>('notifications.show', params),
    push: (params: HostNotification & { target: NotificationTarget }) => this.request<void>('notifications.push', params),
  }
  readonly events = {
    publish: (topic: string, payload: unknown) => this.request('events.publish', { topic, payload }),
    on: (topic: string, handler: EventHandler) => {
      void this.request('events.subscribe', { topic }).catch(() => undefined)
      return this.on(`event:${topic}`, handler)
    },
    off: (topic: string, handler: EventHandler) => this.off(`event:${topic}`, handler),
  }
  private frames = new Map<string, { topic: string; payload: unknown; resolve: (ok: boolean) => void; reject: (err: unknown) => void }>()
  private frameTimer?: ReturnType<typeof setTimeout>
  private sending = false
  private nextFrame = 0

  private clearFrames() {
    clearTimeout(this.frameTimer)
    this.frameTimer = undefined
    this.frames.forEach(frame => frame.resolve(false))
    this.frames.clear()
  }

  private scheduleFrames() {
    if (this.closed || this.sending || this.frameTimer !== undefined || !this.frames.size) return
    this.frameTimer = setTimeout(async () => {
      this.frameTimer = undefined
      const batch = [...this.frames.values()]
      this.frames.clear()
      this.nextFrame = Date.now() + 50
      this.sending = true
      try {
        const frames = batch.map(({ topic, payload }) => ({ topic, payload }))
        const result = await this.request<{ dropped?: boolean } | null>('realtime.send', { frames }, 3500)
        batch.forEach(frame => frame.resolve(!result?.dropped))
      } catch (err) {
        for (const frame of batch) {
          if ((err as SealChatEmbedError).code === 'RUNTIME_BUSY') frame.resolve(false)
          else frame.reject(err)
        }
      } finally {
        this.sending = false
        this.scheduleFrames()
      }
    }, Math.max(0, this.nextFrame - Date.now()))
  }

  readonly realtime = {
    send: (topic: string, payload: unknown, key = ''): Promise<boolean> => {
      if (this.closed) return Promise.resolve(false)
      const id = `${topic}\0${key}`
      if (typeof topic !== 'string' || !/^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,47}$/.test(topic) || typeof key !== 'string' || key.length > 128)
        return Promise.reject(new SealChatEmbedError({ code: 'INVALID_PARAMS', message: 'Invalid realtime topic or key' }))
      if (!this.frames.has(id) && this.frames.size >= 16) return Promise.resolve(false)
      return new Promise<boolean>((resolve, reject) => {
        const data = structuredClone(payload)
        this.frames.get(id)?.resolve(false)
        this.frames.set(id, { topic, payload: data, resolve, reject })
        this.scheduleFrames()
      })
    },
    on: (topic: string, handler: EventHandler, options?: { audience: 'channel' | 'managers' }) =>
      this.events.on(`${options?.audience === 'managers' ? 'sc.gm.' : 'sc.rt.'}${topic}`, handler),
    cancel: (topic: string, key = '') => {
      const id = `${topic}\0${key}`
      this.frames.get(id)?.resolve(false)
      this.frames.delete(id)
      if (!this.frames.size) this.clearFrames()
    },
  }

  readonly state = {
    get: <T = Record<string, unknown>>(key: string) => this.request<ChannelAppState<T>>('state.get', { key }),
    watch: (key: string, listener: (doc: ChannelAppState) => void, onError?: (error: unknown) => void) => {
      let current: ChannelAppState | undefined
      let active = true, generation = 0, offline = false, syncing = false, dirty = false
      const sync = async () => {
        if (!active || offline) return
        if (syncing) { dirty = true; return }
        syncing = true
        const version = generation
        try {
          const doc = await this.state.get(key)
          if (!active || version !== generation) return
          current = doc
          listener(structuredClone(doc))
        } catch (error) { if (active && version === generation) onError?.(error) }
        finally {
          syncing = false
          if (dirty) { dirty = false; void sync() }
        }
      }
      const topic = `sc.state.${key}`
      const off = this.on(`event:${topic}`, (delta) => {
        if (offline) return
        if (current && delta.revision <= current.revision) return
        if (syncing || !current || delta.revision !== current.revision + 1) { void sync(); return }
        current = { revision: delta.revision, value: { ...current.value, ...delta.patch } }
        listener(structuredClone(current))
      })
      const subscribe = () => {
        const version = ++generation
        current = undefined
        if (offline) return
        void this.request('events.subscribe', { topic }).then(() => {
          if (version === generation) void sync()
        }, err => { if (active && version === generation) onError?.(err) })
      }
      const reconnect = this.connection.onChanged(status => { offline = status?.state !== 'connected'; subscribe() })
      const context = this.context.onChanged(subscribe)
      subscribe()
      return () => { active = false; off(); reconnect(); context() }
    },
  }
  readonly attachments = {
    uploadImage: (file: File | Blob, options?: { filename?: string }) => this.request<EmbedAttachment>('attachments.uploadImage', {
      file,
      filename: options?.filename,
    }, 60_000),
    uploadFile: (file: Blob, options?: { filename?: string }) =>
      this.request<EmbedAttachment>('attachments.uploadFile', { file, filename: options?.filename }, 60_000),
    replace: (attachmentId: string, file: Blob, options?: { filename?: string; ifRevision?: number }) =>
      this.request<EmbedAttachment>('attachments.replace', { attachmentId, file, filename: options?.filename, ifRevision: options?.ifRevision }, 60_000),
    delete: (attachmentId: string, options?: { ifRevision?: number }) =>
      this.request<{ attachmentId: string; cleanupPending: boolean }>('attachments.delete', { attachmentId, ifRevision: options?.ifRevision }, 60_000),
    get: (attachmentId: string) => this.request<EmbedAttachment>('attachments.get', { attachmentId }),
    list: (options?: { cursor?: string; limit?: number }) =>
      this.request<{ items: EmbedAttachment[]; nextCursor?: string }>('attachments.list', options),
  }
  readonly messages = { send: (params: { text: string; replyTo?: string; identityId?: string; identityVariantId?: string; icMode?: 'ic' | 'ooc' }) => this.request('messages.send', params) }
  // Managed Channel App helpers. `app` is null in legacy iForms.
  readonly app: ChannelAppRuntimeInfo | null = readAppRuntime()
  readonly assets = { url: (relative: string) => resolveAppAssetURL(relative, this.app) }
  // The host negotiates server budgets. No independent default timer can cut a
  // raised deployment budget short; other requests retain their 10 s default.
  // Same-world App Interop (manifest interop.imports); see ChannelAppInteropClient.
  readonly apps: ChannelAppInteropClient = new ChannelAppInteropClient(this)
  readonly backend = {
    call: <T = unknown>(method: string, params?: unknown, options?: { timeoutMs?: number }) => {
      const timeout = options?.timeoutMs
      return this.request<T>('backend.call', { method, params }, typeof timeout === 'number' && Number.isFinite(timeout) && timeout > 0 ? timeout : BACKEND_CALL_TIMEOUT_MS)
    },
  }
}

// ---- App Interop ----

const INTEROP_TARGET_KEYS = ['appId', 'instanceId', 'channelId', 'scope', 'binding'] as const
export const interopTarget = (value: ChannelAppInteropTarget): ChannelAppInteropTargetRef => {
  if (typeof value === 'string') return { appId: value }
  if (!value || typeof value !== 'object') throw new SealChatEmbedError({ code: 'INVALID_PARAMS', message: 'target must be an appId or { appId, instanceId?, channelId?, scope?, binding? }' })
  const out: Record<string, string> = {}
  for (const key of INTEROP_TARGET_KEYS) if (typeof value[key] === 'string' && value[key]) out[key] = value[key] as string
  return out
}
const defined = (value: Record<string, unknown>) => {
  const out: Record<string, unknown> = {}
  for (const [key, item] of Object.entries(value)) if (item !== undefined) out[key] = item
  return out
}

export interface ChannelAppInteropClientHandle extends Readonly<ChannelAppInteropHandleInfo> {
  describe(): Promise<ChannelAppInteropDescription>
  call<T = unknown>(method: string, params?: unknown, options?: { requestId?: string; timeoutMs?: number }): Promise<T>
  on<T = unknown>(topic: string, handler: (event: ChannelAppInteropEvent<T>) => void): Promise<() => void>
  readonly storage: {
    get<T = unknown>(key: string): Promise<ChannelAppInteropStorageItem<T> | null>
    list<T = unknown>(options?: { prefix?: string; cursor?: string; limit?: number }): Promise<ChannelAppInteropStorageList<T>>
    set<T = unknown>(key: string, value: T, options: { ifRevision: number; requestId?: string }): Promise<ChannelAppInteropStorageItem<T>>
    delete(key: string, options: { ifRevision: number; requestId?: string }): Promise<{ key: string; deleted: boolean; revision?: number; seq?: number }>
  }
}

// Frontend interop client. All calls run as the current user through the
// host's app session; the host never picks an instance silently: an
// ambiguous appId rejects with APP_AMBIGUOUS and details.candidates. Use
// pick() to let the user choose explicitly.
export class ChannelAppInteropClient {
  private readonly listeners = new Map<string, number>()
  constructor(private readonly client: ChannelEmbedClient) {}
  private request<T>(op: string, args: Record<string, unknown>, timeoutMs?: number) {
    return this.client.request<T>(op, defined(args), timeoutMs ?? BACKEND_CALL_TIMEOUT_MS)
  }
  private handle(info: ChannelAppInteropHandleInfo, channelId?: string): ChannelAppInteropClientHandle {
    if (!info || typeof info !== 'object' || !info.instanceId) throw new SealChatEmbedError({ code: 'INTERNAL_ERROR', message: 'invalid resolve result' })
    const target = Object.freeze({ appId: info.appId, instanceId: info.instanceId, channelId })
    const storage = Object.freeze({
      get: <T = unknown>(key: string) => this.request<ChannelAppInteropStorageItem<T> | null>('apps.storage.get', { target, key }),
      list: <T = unknown>(options?: { prefix?: string; cursor?: string; limit?: number }) => this.request<ChannelAppInteropStorageList<T>>('apps.storage.list', { target, prefix: options?.prefix, cursor: options?.cursor, limit: options?.limit }),
      set: <T = unknown>(key: string, value: T, options: { ifRevision: number; requestId?: string }) => this.request<ChannelAppInteropStorageItem<T>>('apps.storage.set', { target, key, value, ifRevision: options?.ifRevision, requestId: options?.requestId }),
      delete: (key: string, options: { ifRevision: number; requestId?: string }) => this.request<{ key: string; deleted: boolean; revision?: number; seq?: number }>('apps.storage.delete', { target, key, ifRevision: options?.ifRevision, requestId: options?.requestId }),
    })
    return Object.freeze({
      ...info,
      channelId: info.channelId ?? null,
      apiVersion: info.apiVersion ?? null,
      describe: () => this.describe(target),
      call: <T = unknown>(method: string, params?: unknown, options?: { requestId?: string; timeoutMs?: number }) => this.call<T>(target, method, params, options),
      on: <T = unknown>(topic: string, handler: (event: ChannelAppInteropEvent<T>) => void) => this.on<T>(target, topic, handler),
      storage,
    })
  }
  list(filter?: string | { appId?: string }) {
    return this.request<ChannelAppInteropAppView[]>('apps.list', { appId: typeof filter === 'string' ? filter : filter?.appId })
  }
  async resolve(target: ChannelAppInteropTarget) {
    const ref = interopTarget(target)
    return this.handle(await this.request<ChannelAppInteropHandleInfo>('apps.resolve', { target: ref }), ref.channelId)
  }
  describe(target: ChannelAppInteropTarget) {
    return this.request<ChannelAppInteropDescription>('apps.describe', { target: interopTarget(target) })
  }
  call<T = unknown>(target: ChannelAppInteropTarget, method: string, params?: unknown, options?: { requestId?: string; timeoutMs?: number }) {
    const timeout = options?.timeoutMs
    return this.request<T>('apps.call', { target: interopTarget(target), method, params, requestId: options?.requestId },
      typeof timeout === 'number' && Number.isFinite(timeout) && timeout > 0 ? timeout : BACKEND_CALL_TIMEOUT_MS)
  }
  bind(alias: string, target: ChannelAppInteropTarget, options?: { level?: 'personal' | 'instance' }) {
    return this.request<ChannelAppInteropBinding>('apps.binding.set', { alias, target: interopTarget(target), level: options?.level })
  }
  async bound(alias: string) {
    return this.handle(await this.request<ChannelAppInteropHandleInfo>('apps.resolve', { target: { binding: alias } }))
  }
  unbind(alias: string, options?: { level?: 'personal' | 'instance' }) {
    return this.request<{ deleted: boolean }>('apps.binding.delete', { alias, level: options?.level })
  }
  bindings() { return this.request<ChannelAppInteropBinding[]>('apps.binding.list', {}) }
  // Opens the host's instance picker. Only call this from a user gesture:
  // the host shows accessible candidates and may save the choice as a
  // binding (`save`). Rejects with NOT_SUPPORTED where the host has no UI.
  async pick(appId: string, options?: { save?: { alias: string; level?: 'personal' | 'instance' } }) {
    const result = await this.client.request<ChannelAppInteropHandleInfo | null>('apps.pick', defined({ appId, save: options?.save }), 0)
    return result ? this.handle(result) : null
  }
  // Subscribes to an event the target exports. Resolves once the server
  // accepted the subscription; the returned function unsubscribes.
  async on<T = unknown>(target: ChannelAppInteropTarget, topic: string, handler: (event: ChannelAppInteropEvent<T>) => void) {
    const sub = await this.request<{ appId: string; instanceId: string; topic: string }>('interop.subscribe', { target: interopTarget(target), topic })
    const key = JSON.stringify([sub.instanceId, sub.topic])
    this.listeners.set(key, (this.listeners.get(key) ?? 0) + 1)
    let active = true
    const off = this.client.on(`interop:${sub.appId}:${sub.topic}`, (payload: ChannelAppInteropEvent<T>) => {
      if (payload?.instanceId === sub.instanceId) handler(payload)
    })
    return () => {
      if (!active) return
      active = false
      off()
      const remaining = (this.listeners.get(key) ?? 1) - 1
      if (remaining) {
        this.listeners.set(key, remaining)
        return
      }
      this.listeners.delete(key)
      void this.request('interop.unsubscribe', { target: { appId: sub.appId, instanceId: sub.instanceId }, topic: sub.topic }).catch(() => undefined)
    }
  }
  // Publishes an event this app exports (interop.exports.events).
  publish(topic: string, payload?: unknown) { return this.request<{ eventId: string }>('interop.publish', { topic, payload }) }
}

export const interopAmbiguousCandidates = (error: unknown): ChannelAppInteropCandidate[] => {
  const details = (error as SealChatEmbedError | undefined)?.details as { candidates?: ChannelAppInteropCandidate[] } | undefined
  return (error as SealChatEmbedError | undefined)?.code === 'APP_AMBIGUOUS' && Array.isArray(details?.candidates) ? details!.candidates! : []
}

export const SealChatEmbed = {
  /** Rendered size, safe area and transparency of this page; needs no session. */
  viewport: embedViewport,
  connect(options?: { timeoutMs?: number; targetOrigin?: string }): Promise<ChannelEmbedClient> {
    if (typeof window === 'undefined' || window.parent === window) return Promise.reject(new SealChatEmbedError({ code: 'HANDSHAKE_FAILED', message: 'Embed must run inside iframe' }))
    // Keeps the --sc-safe-* variables current for every connected page.
    embedViewport.get()
    const nonce = randomEmbedId('nonce')
    const targetOrigin = options?.targetOrigin || '*'
    const timeoutMs = Math.max(1, options?.timeoutMs || 10_000)
    return new Promise((resolve, reject) => {
      let settled = false
      const cleanup = () => { window.removeEventListener('message', onMessage); clearTimeout(timer); clearInterval(retryTimer) }
      const timer = setTimeout(() => { if (settled) return; settled = true; cleanup(); reject(new SealChatEmbedError({ code: 'HANDSHAKE_FAILED', message: 'Embed handshake timeout' })) }, timeoutMs)
      const retryTimer = setInterval(() => {
        if (!settled) window.parent.postMessage({ type: CHANNEL_EMBED_HANDSHAKE, version: 1, nonce }, targetOrigin)
      }, 500)
      const onMessage = (event: MessageEvent) => {
        if (event.source !== window.parent || (targetOrigin !== '*' && event.origin !== targetOrigin) || !event.data || event.data.type !== CHANNEL_EMBED_HANDSHAKE_ACK || event.data.version !== 1 || event.data.nonce !== nonce) return
        const ack = event.data as EmbedHandshakeAck
        if (settled) return
        settled = true
        cleanup()
        if (!ack.ok || !event.ports[0] || !ack.sessionId) { reject(new SealChatEmbedError(ack.error || { code: 'HANDSHAKE_FAILED', message: 'Embed handshake rejected' })); return }
        resolve(new ChannelEmbedClient(event.ports[0], ack.sessionId, ack.contextVersion || 0, ack.capabilities || []))
      }
      window.addEventListener('message', onMessage)
      window.parent.postMessage({ type: CHANNEL_EMBED_HANDSHAKE, version: 1, nonce }, targetOrigin)
    })
  },
}
