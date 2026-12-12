// Virtual clients and per-app host sessions. A HostSession plays the role of
// SealChat's Embed Host (ui/src/bridge/channelExtensionContext.ts) for one
// opened app: it answers the real SDK protocol, tracks storage seq, resyncs
// on gaps and closes on channel switch. All state lives in the DevServer.
import {
  CHANNEL_EMBED_EVENT,
  CHANNEL_EMBED_HANDSHAKE_ACK,
  CHANNEL_EMBED_RESPONSE,
  type EmbedEvent,
  type EmbedHandshakeAck,
  type EmbedRequest,
  type EmbedResponse,
  isEmbedHandshakeRequest,
  isEmbedRequest,
  randomEmbedId,
} from '../../sdk/src/protocol'
import { ChannelEmbedClient, type ChannelClientTransport } from '../../sdk/src/frontend'
import { type ClientFaults, defaultFaults } from './scheduler'
import { DevRuntimeError, type StorageMutation } from './storage'
import { type DevChannel, type DevInstance, type DevServer, type DevUser, type DevWorld, RESERVED_TOPICS } from './server'
import { BackendError } from './backend'

export type HostMessage = EmbedResponse | EmbedEvent
export type HostSink = (message: HostMessage) => void

export interface GatewayNotification {
  eventId: string
  op: 'set' | 'delete' | 'event'
  seq?: number
  key?: string
  revision?: number
  topic?: string
  payload?: unknown
}

const EVENT_TOPIC = /^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,63}$/
const CONTEXT_SENSITIVE = (method: string) => method.startsWith('storage.') || method === 'members.list' || method === 'member.getCurrent'
  || method.startsWith('characters.') || method.startsWith('characterCard.') || method.startsWith('theater.character.')
  || method === 'permissions.getCurrent' || method === 'events.publish' || method === 'events.subscribe' || method === 'messages.send' || method === 'attachments.uploadImage'
  || method === 'backend.call' || method === 'realtime.send' || method === 'state.get'
// Production methods the Dev Runtime does not emulate answer NOT_SUPPORTED,
// never a fake success.
const NOT_EMULATED = (method: string) => method.startsWith('characterCard.') || method.startsWith('theater.') || method === 'attachments.uploadImage'

const jsonSize = (value: unknown) => {
  const json = JSON.stringify(value)
  return json === undefined ? 0 : new TextEncoder().encode(json).length
}

const errorPayload = (error: unknown) => {
  if (error instanceof BackendError) return { code: error.code, message: error.message, ...(error.details !== undefined ? { details: error.details } : {}) }
  if (error instanceof DevRuntimeError) return { code: error.code, message: error.message }
  const message = error instanceof Error ? error.message : String(error)
  const code = /^[A-Z_]+/.exec(message)?.[0] || 'INTERNAL_ERROR'
  return { code, message }
}

export class HostSession {
  readonly id = randomEmbedId('devsess')
  readonly client: VirtualClient
  readonly instance: DevInstance
  readonly channelId: string
  contextVersion = 1
  storageSeq = 0
  closed = false
  readonly topics = new Set<string>()
  private readonly seenEvents = new Set<string>()
  private readonly sink: HostSink
  // In-flight backend.call executions, cancelled when the session closes.
  private readonly backendCalls = new Set<AbortController>()
  private streaming = false
  private nextFrame = 0

  constructor(client: VirtualClient, instance: DevInstance, sink: HostSink) {
    this.client = client
    this.instance = instance
    this.channelId = client.channelId
    this.sink = sink
  }

  get server() { return this.client.server }
  capabilities() { return this.instance.app.enabled ? this.instance.app.effectiveCapabilities() : [] }
  has(capability: string) { return this.capabilities().includes(capability) }

  handshake(message: unknown): EmbedHandshakeAck {
    if (!isEmbedHandshakeRequest(message)) return { type: CHANNEL_EMBED_HANDSHAKE_ACK, version: 1, nonce: String((message as any)?.nonce || ''), ok: false, error: { code: 'HANDSHAKE_FAILED', message: 'invalid handshake' } }
    return { type: CHANNEL_EMBED_HANDSHAKE_ACK, version: 1, nonce: message.nonce, ok: true, sessionId: this.id, contextVersion: this.contextVersion, capabilities: this.capabilities() }
  }

  // post hands a message to the SDK after the client's latency.
  private post(message: HostMessage, extraDelay = 0) {
    this.server.scheduler.schedule(this.server.scheduler.delay(this.client.faults) + extraDelay, () => {
      if (this.closed && !(message.type === CHANNEL_EMBED_EVENT && message.topic === 'session.closed')) return
      this.sink(message)
    })
  }

  emit(topic: string, payload: unknown, seq?: number) {
    const event: EmbedEvent = { type: CHANNEL_EMBED_EVENT, version: 1, sessionId: this.id, eventId: randomEmbedId('ev'), topic, payload, at: this.server.scheduler.now(), contextVersion: this.contextVersion, ...(seq !== undefined ? { seq } : {}) }
    this.server.record({ dir: 'event', clientId: this.client.id, sessionId: this.id, instanceId: this.instance.id, topic, seq, contextVersion: this.contextVersion })
    this.post(event)
  }

  // receive takes one SDK message (already structured-cloned by the transport).
  receive(message: unknown) {
    if (!isEmbedRequest(message) || message.sessionId !== this.id) return
    if (message.method === 'session.close') { this.close(false); return }
    const started = this.server.scheduler.now()
    this.server.record({ dir: 'request', clientId: this.client.id, sessionId: this.id, instanceId: this.instance.id, requestId: message.requestId, method: message.method, contextVersion: message.contextVersion })
    this.server.scheduler.schedule(this.server.scheduler.delay(this.client.faults), () => {
      const respond = (response: EmbedResponse) => this.respond(message, response, started)
      if (message.method === 'backend.call' || message.method === 'realtime.send' || message.method === 'state.get') {
        this.backendCall(message).then(
          (result) => respond({ type: CHANNEL_EMBED_RESPONSE, version: 1, sessionId: this.id, requestId: message.requestId, ok: true, result: result === undefined ? null : result }),
          (error) => respond({ type: CHANNEL_EMBED_RESPONSE, version: 1, sessionId: this.id, requestId: message.requestId, ok: false, error: errorPayload(error) }),
        )
        return
      }
      let response: EmbedResponse
      try {
        const result = this.execute(message)
        response = { type: CHANNEL_EMBED_RESPONSE, version: 1, sessionId: this.id, requestId: message.requestId, ok: true, result: result === undefined ? null : result }
      } catch (error) {
        response = { type: CHANNEL_EMBED_RESPONSE, version: 1, sessionId: this.id, requestId: message.requestId, ok: false, error: errorPayload(error) }
      }
      respond(response)
    })
  }

  private respond(message: EmbedRequest, initial: EmbedResponse, started: number) {
    let response = initial
    const delay = this.server.scheduler.delay(this.client.faults) + (this.client.faults.responseDelayMs[message.method] || 0)
    this.server.scheduler.schedule(delay, () => {
      if (this.closed) return
      // A context-sensitive result computed for an older context is not
      // delivered as a success after the context moved on.
      if (response.ok && CONTEXT_SENSITIVE(message.method) && message.contextVersion !== this.contextVersion) {
        response = { ...response, ok: false, result: undefined, error: { code: 'CONTEXT_CHANGED', message: 'context changed before response' } }
      }
      this.server.record({ dir: 'response', clientId: this.client.id, sessionId: this.id, instanceId: this.instance.id, requestId: message.requestId, method: message.method, error: response.error?.code, durationMs: this.server.scheduler.now() - started, seq: (response.result as any)?.seq, revision: (response.result as any)?.revision })
      this.sink(response)
    })
  }

  // backendCall runs one foreground execution for this session's real user.
  // The lease lives only while the call runs and is checked again by the
  // host before any user action.
  private async backendCall(request: EmbedRequest) {
    if (this.closed) throw new DevRuntimeError('SESSION_EXPIRED')
    if (!this.client.connected) throw new DevRuntimeError('WS_OFFLINE')
    const params = (request.params || {}) as Record<string, unknown>
    const type = request.method === 'realtime.send' ? 'realtime' : request.method === 'state.get' ? 'state' : 'rpc'
    if (typeof params !== 'object' || Array.isArray(params) || (type === 'rpc' && (typeof params.method !== 'string' || !params.method || params.method.startsWith('$')))) throw new DevRuntimeError('INVALID_PARAMS', 'method is required')
    if (!this.instance.app.manifest.backend) throw new DevRuntimeError('NOT_SUPPORTED', 'this app has no backend')
    this.need('backend.call')
    if (request.contextVersion !== this.contextVersion) throw new DevRuntimeError('CONTEXT_CHANGED')
    if (type === 'realtime') {
      if (jsonSize(params.frames) > 16384) throw new DevRuntimeError('PAYLOAD_TOO_LARGE')
      const now = this.server.scheduler.now()
      if (this.streaming || now < this.nextFrame) return { dropped: true }
      this.streaming = true
      this.nextFrame = now + 25
    }
    const lease = randomEmbedId('lease')
    const controller = new AbortController()
    this.backendCalls.add(controller)
    this.server.backendLeases.set(lease, this)
    try {
      return await this.instance.invokeBackend({
        kind: 'foreground', target: { type, name: type === 'rpc' ? String(params.method) : undefined },
        userId: this.client.user.id, channelId: this.channelId, lease,
        input: type === 'realtime' ? params.frames : type === 'state' ? params : params.params,
      }, controller.signal)
    } finally {
      if (type === 'realtime') this.streaming = false
      this.server.backendLeases.delete(lease)
      this.backendCalls.delete(controller)
    }
  }

  private execute(request: EmbedRequest): unknown {
    if (this.closed) throw new DevRuntimeError('SESSION_EXPIRED')
    if (!this.client.connected) throw new DevRuntimeError('WS_OFFLINE')
    const params = request.params === undefined ? {} : request.params
    if (!params || typeof params !== 'object' || Array.isArray(params)) throw new DevRuntimeError('INVALID_PARAMS')
    const p = params as Record<string, any>
    const method = request.method
    if (method.startsWith('storage.') && !this.has(method === 'storage.get' || method === 'storage.list' || method === 'storage.snapshot' ? 'storage.read' : 'storage.write')) throw new DevRuntimeError('CAPABILITY_DENIED')
    for (const [name, capability] of [['events.publish', 'events.publish'], ['events.subscribe', 'events.subscribe'], ['messages.send', 'messages.send'], ['attachments.uploadImage', 'attachments.upload']] as const) {
      if (method === name && !this.has(capability)) throw new DevRuntimeError('CAPABILITY_DENIED')
    }
    if (method.startsWith('characterCard.') && !this.has(method === 'characterCard.updateAttrs' ? 'characterCard.write' : 'characterCard.read')) throw new DevRuntimeError('CAPABILITY_DENIED')
    if (CONTEXT_SENSITIVE(method) && request.contextVersion !== this.contextVersion) throw new DevRuntimeError('CONTEXT_CHANGED')
    const server = this.server
    const owner = this.instance.owner()
    const user = this.client.user.id
    switch (method) {
      case 'context.get': this.need('context.read'); return this.context()
      case 'user.getCurrent': this.need('user.read'); return { id: user, displayName: this.client.user.displayName }
      case 'member.getCurrent': this.need('context.read'); return this.client.member()
      case 'channel.getState': this.need('context.read'); return { id: this.channelId, worldId: this.client.world.id, scopeType: 'app', scopeId: this.instance.id }
      case 'connection.getState': this.need('context.read'); return this.client.connectionState()
      case 'permissions.getCurrent': this.need('permissions.read'); return this.context().permissions
      case 'members.list': {
        this.need('members.read')
        if (p.scope === 'world-admins') { this.need('world.admins.read'); return this.client.world.admins() }
        if (p.scope === 'online') return server.onlineMembers(this.client.world, this.channelId)
        if (p.scope === 'guild') return this.client.world.members()
        throw new DevRuntimeError('INVALID_PARAMS', 'scope')
      }
      case 'characters.list': this.need('characters.read'); return this.client.identities()
      case 'characters.getCurrent': this.need('characters.read'); return this.client.identities()[0] || null
      case 'storage.get': return server.storage.get(owner, p.key)
      case 'storage.list': return server.storage.list(owner, p.prefix ?? '', p.cursor ?? '', p.limit ?? 256)
      case 'storage.snapshot': {
        const snapshot = server.storage.snapshot(owner)
        this.storageSeq = Math.max(this.storageSeq, snapshot.seq)
        return snapshot
      }
      case 'storage.set': {
        this.requireSend()
        const ttl = p.ttlMs === undefined ? undefined : Number(p.ttlMs)
        const mutation = server.storage.set(owner, p.key, p.value, p.ifRevision, user, ttl)
        this.storageSeq = Math.max(this.storageSeq, mutation.seq)
        server.broadcastStorage(this.instance, mutation)
        return mutation.item
      }
      case 'storage.delete': {
        this.requireSend()
        const mutation = server.storage.delete(owner, p.key, p.ifRevision, user)
        if (mutation.changed) {
          this.storageSeq = Math.max(this.storageSeq, mutation.seq)
          server.broadcastStorage(this.instance, mutation)
        }
        return { key: mutation.item.key, revision: mutation.item.revision, seq: mutation.seq }
      }
      case 'events.publish': {
        this.requireSend()
        if (/^sc\.(rt|gm|state)\./.test(p.topic)) throw new DevRuntimeError('INVALID_PARAMS')
        if (typeof p.topic !== 'string' || !EVENT_TOPIC.test(p.topic) || RESERVED_TOPICS.has(p.topic) || p.payload === undefined) throw new DevRuntimeError('INVALID_PARAMS')
        if (jsonSize(p.payload) > 16 * 1024) throw new DevRuntimeError('PAYLOAD_TOO_LARGE')
        const eventId = server.broadcastEvent(this.instance, this.channelId, p.topic, p.payload)
        server.dispatchBackendEvent(this.client.world, this.channelId, p.topic, p.payload)
        return { eventId }
      }
      case 'events.subscribe': {
        if (typeof p.topic !== 'string' || !EVENT_TOPIC.test(p.topic)) throw new DevRuntimeError('INVALID_PARAMS')
        this.topics.add(p.topic)
        return { topic: p.topic }
      }
      case 'messages.send': {
        this.requireSend()
        return server.sendMessage(this.client, { text: p.text, icMode: p.icMode, identityId: p.identityId, viaInstanceId: this.instance.id })
      }
      default:
        if (NOT_EMULATED(method)) throw new DevRuntimeError('NOT_SUPPORTED', `${method} is not emulated by the Dev Runtime`)
        throw new DevRuntimeError('INVALID_PARAMS', `unknown method ${method}`)
    }
  }

  private need(capability: string) {
    if (!this.has(capability)) throw new DevRuntimeError('CAPABILITY_DENIED')
  }

  private requireSend() {
    if (!this.client.canSend()) throw new DevRuntimeError('PERMISSION_DENIED', 'user cannot write in this channel')
  }

  context() {
    const has = (capability: string) => this.has(capability)
    const role = this.client.role()
    return {
      world: { id: this.client.world.id, name: this.client.world.name },
      channel: { id: this.channelId, name: this.client.channel.name },
      currentUser: { id: this.client.user.id, displayName: this.client.user.displayName },
      currentMember: this.client.member(),
      currentCharacter: has('characters.read') ? this.client.identities()[0] || null : null,
      connection: this.client.connectionState(),
      permissions: {
        canSendMessage: has('messages.send') && this.client.connected && this.client.canSend(),
        canReadMembers: has('members.read'), canReadCharacters: has('characters.read'),
        canReadCharacterCard: has('characterCard.read'), canWriteCharacterCard: has('characterCard.write'),
        canReadStorage: has('storage.read'), canWriteStorage: has('storage.write') && this.client.canSend(), canPublishEvents: has('events.publish'),
        worldRole: role, isWorldOwner: role === 'owner', isWorldAdmin: role === 'owner' || role === 'admin', isSystemAdmin: false, canManageWorld: role === 'owner' || role === 'admin',
      },
      capabilities: this.capabilities(),
      contextVersion: this.contextVersion,
      app: { instanceId: this.instance.id, appId: this.instance.app.appId, scope: this.instance.scope },
    }
  }

  // contextChanged mirrors publishContextChanges(): one version bump, then
  // the events the app may read.
  contextChanged() {
    if (this.closed) return
    this.contextVersion++
    if (this.has('context.read')) {
      this.emit('context.changed', this.context())
      this.emit('connection.changed', this.client.connectionState())
    } else this.emit('capabilities.changed', this.capabilities())
    if (this.has('permissions.read')) this.emit('permissions.changed', this.context().permissions)
  }

  // gateway receives one server notification; faults were applied upstream.
  gateway(note: GatewayNotification) {
    if (this.closed || !this.client.connected || this.client.channelId !== this.channelId) return
    if (this.seenEvents.has(note.eventId)) return
    this.seenEvents.add(note.eventId)
    if (this.seenEvents.size > 2048) this.seenEvents.delete(this.seenEvents.values().next().value!)
    if (note.op === 'event') {
      if (note.topic?.startsWith('sc.gm.') && !this.server.isManager(this)) return
      if (note.topic && /^sc\.(rt|gm|state)\./.test(note.topic)) {
        const caps = this.instance.app.backendCapabilities()
        if (!caps.includes(note.topic.startsWith('sc.state.') ? 'state' : 'realtime') || !caps.includes('events.publish')) return
      }
      if (this.has('events.subscribe')) this.emit(`event:${note.topic}`, note.payload)
      return
    }
    if (!this.has('storage.read')) return
    const seq = Number(note.seq || 0)
    if (seq <= this.storageSeq) return
    if (seq > this.storageSeq + 1) { this.requestSnapshot(); return }
    this.storageSeq = seq
    // Like the production host, the value is read at delivery time.
    const value = note.op === 'set' ? this.server.storage.get(this.instance.owner(), note.key)?.value : undefined
    this.emit('storage.changed', { key: note.key, op: note.op, revision: note.revision, value }, seq)
  }

  requestSnapshot() {
    const scheduler = this.server.scheduler
    scheduler.schedule(scheduler.delay(this.client.faults), () => {
      if (this.closed || !this.client.connected) return
      const snapshot = this.server.storage.snapshot(this.instance.owner())
      this.server.record({ dir: 'resync', clientId: this.client.id, sessionId: this.id, instanceId: this.instance.id, seq: snapshot.seq })
      scheduler.schedule(scheduler.delay(this.client.faults) + (this.client.faults.responseDelayMs['storage.snapshot'] || 0), () => {
        // A late snapshot never moves the host backwards.
        if (this.closed || snapshot.seq < this.storageSeq) return
        this.storageSeq = snapshot.seq
        this.emit('storage.changed', { snapshot }, snapshot.seq)
      })
    })
  }

  close(notify = true) {
    if (this.closed) return
    if (notify) this.emit('session.closed', null)
    this.closed = true
    this.topics.clear()
    this.backendCalls.forEach((controller) => controller.abort())
    this.client.sessions.delete(this)
  }
}

let clientCounter = 0

// VirtualClient is one simulated SealChat tab: a user connected to one
// channel. Identity comes from the Dev Runtime, never from app messages.
export class VirtualClient {
  readonly id: string
  readonly server: DevServer
  readonly user: DevUser
  readonly world: DevWorld
  channel: DevChannel
  connected = true
  faults: ClientFaults = defaultFaults()
  readonly sessions = new Set<HostSession>()

  constructor(server: DevServer, user: DevUser, channel: DevChannel, id?: string) {
    this.id = id || `client-${++clientCounter}`
    this.server = server
    this.user = user
    this.world = channel.world
    this.channel = channel
  }

  get channelId() { return this.channel.id }
  role() { return this.world.role(this.user.id) }
  canSend() { return this.world.canSend(this.user.id, this.channel.id) }
  member() { return { userId: this.user.id, displayName: this.user.displayName, role: this.role() } }
  identities() { return this.user.identities.map((identity) => ({ ...identity, userId: this.user.id })) }
  connectionState() { return { state: this.connected ? 'connected' : 'disconnected' } }

  // openSession is the host side of an app iframe in this client.
  openSession(instance: DevInstance, sink: HostSink) {
    if (!instance.visibleIn(this.channel)) throw new DevRuntimeError('NOT_FOUND', 'app instance is not available in this channel')
    if (!instance.app.enabled) throw new DevRuntimeError('CAPABILITY_DENIED', 'app is disabled')
    const session = new HostSession(this, instance, sink)
    this.sessions.add(session)
    this.server.notify()
    return session
  }

  // openApp connects the real SDK client over an in-memory MessagePort-like
  // transport, using the same handshake/request/event protocol as an iframe.
  openApp(instance: DevInstance) {
    let sdkSide: ChannelClientTransport | null = null
    const session = this.openSession(instance, (message) => sdkSide?.onmessage?.({ data: structuredClone(message) } as MessageEvent))
    const transport: ChannelClientTransport = {
      onmessage: null,
      postMessage: (value) => {
        const cloned = structuredClone(value)
        queueMicrotask(() => session.receive(cloned))
      },
      close: () => { sdkSide = null },
    }
    sdkSide = transport
    const ack = session.handshake({ type: 'sealchat.embed.handshake', version: 1, nonce: randomEmbedId('nonce-dev') })
    if (!ack.ok || !ack.sessionId) throw new DevRuntimeError('HANDSHAKE_FAILED')
    const client = new ChannelEmbedClient(transport, ack.sessionId, ack.contextVersion || 0, ack.capabilities || [])
    return { client, session }
  }

  disconnect() {
    if (!this.connected) return
    this.connected = false
    this.sessions.forEach((session) => session.emit('connection.changed', this.connectionState()))
    this.server.notify()
  }

  reconnect() {
    if (this.connected) return
    this.connected = true
    this.sessions.forEach((session) => {
      session.emit('connection.changed', this.connectionState())
      if (session.has('storage.read')) session.requestSnapshot()
    })
    this.server.notify()
  }

  // switchChannel closes every app session, as leaving the active channel
  // stops SealChat's Embed Host; apps must be reopened in the new channel.
  switchChannel(channel: DevChannel) {
    if (channel.world !== this.world) throw new DevRuntimeError('INVALID_PARAMS', 'channel belongs to another world')
    ;[...this.sessions].forEach((session) => session.close(true))
    this.channel = channel
    this.server.notify()
  }

  setFaults(faults: Partial<ClientFaults>) {
    this.faults = { ...this.faults, ...faults, responseDelayMs: { ...this.faults.responseDelayMs, ...(faults.responseDelayMs || {}) } }
    this.server.notify()
  }

  close() {
    ;[...this.sessions].forEach((session) => session.close(false))
    this.server.removeClient(this)
  }

  applyNotification(session: HostSession, note: GatewayNotification) {
    if (!this.connected) return
    if (this.faults.dropNotifications > 0) {
      this.faults.dropNotifications--
      this.server.record({ dir: 'dropped', clientId: this.id, sessionId: session.id, seq: note.seq, topic: note.topic })
      return
    }
    const copies = this.faults.duplicateNotifications > 0 ? 2 : 1
    if (copies === 2) this.faults.duplicateNotifications--
    for (let i = 0; i < copies; i++) {
      this.server.scheduler.schedule(this.server.scheduler.delay(this.faults), () => session.gateway(note))
    }
  }
}

export type { StorageMutation }
