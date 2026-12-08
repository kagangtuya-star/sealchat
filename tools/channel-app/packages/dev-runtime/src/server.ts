// Channel App Dev Runtime: a UI-free simulated SealChat server. Worlds,
// channels, roles, approved apps, world/channel instances, shared storage,
// gateway fan-out and virtual clients all live in one DevServer, so any
// number of clients (Node tests or real iframes) observe the same state.
import { randomEmbedId } from '../../sdk/src/protocol'
import type { ChannelAppManifestV1 } from '../../sdk/src/types'
import { effectiveFrontendCapabilities, validateManifest } from '../../sdk/src/manifest'
import { Scheduler, type ClockMode } from './scheduler'
import { DevRuntimeError, DevStorage, type StorageMutation, type StorageOwner } from './storage'
import { type GatewayNotification, type HostSession, VirtualClient } from './session'

export type WorldRole = 'owner' | 'admin' | 'member' | 'spectator'

export interface DevIdentity { id: string; displayName: string; color?: string }
export interface DevUser { id: string; displayName: string; identities: DevIdentity[] }

export interface DevMessage {
  id: string
  channelId: string
  userId: string
  identityId?: string
  text: string
  icMode: 'ic' | 'ooc'
  viaInstanceId?: string
  at: number
}

export interface InspectorRecord {
  id?: number
  at?: number
  dir: 'request' | 'response' | 'event' | 'resync' | 'dropped' | 'gateway' | 'message'
  clientId?: string
  sessionId?: string
  instanceId?: string
  requestId?: string
  method?: string
  topic?: string
  contextVersion?: number
  seq?: number
  revision?: number
  error?: string
  durationMs?: number
}

export class DevApp {
  readonly id: string
  readonly world: DevWorld
  readonly manifest: ChannelAppManifestV1
  approved: string[]
  enabled: boolean
  // Round one stores backend code but never runs it.
  readonly backendStatus: 'none' | 'stored-not-enabled'

  constructor(world: DevWorld, manifest: ChannelAppManifestV1, approved: string[], enabled: boolean) {
    this.id = randomEmbedId('wapp')
    this.world = world
    this.manifest = manifest
    this.approved = [...approved]
    this.enabled = enabled
    this.backendStatus = manifest.backend ? 'stored-not-enabled' : 'none'
  }

  get appId() { return this.manifest.id }
  effectiveCapabilities() { return effectiveFrontendCapabilities(this.manifest, this.approved) }

  // approve changes the world approval; open sessions see a new context.
  approve(capabilities: string[]) {
    const requested = this.manifest.frontend.capabilities || []
    for (const capability of capabilities) if (!requested.includes(capability)) throw new DevRuntimeError('INVALID_PARAMS', `capability ${capability} was not requested`)
    this.approved = [...capabilities]
    this.world.server.sessionsOfApp(this).forEach((session) => session.contextChanged())
    this.world.server.notify()
  }

  setEnabled(enabled: boolean) {
    this.enabled = enabled
    if (!enabled) this.world.server.sessionsOfApp(this).forEach((session) => session.close(true))
    this.world.server.notify()
  }
}

export class DevInstance {
  readonly id: string
  readonly app: DevApp
  readonly scope: 'world' | 'channel'
  readonly worldId: string
  readonly channelId?: string
  name: string

  constructor(app: DevApp, scope: 'world' | 'channel', channelId: string | undefined, name?: string, id?: string) {
    this.id = id || randomEmbedId('inst')
    this.app = app
    this.scope = scope
    this.worldId = app.world.id
    this.channelId = channelId
    this.name = name || app.manifest.name
  }

  owner(): StorageOwner {
    const namespaceKey = `app_${this.id}`
    return this.scope === 'world'
      ? { kind: 'app-world', worldId: this.worldId, namespaceKey }
      : { kind: 'app-channel', worldId: this.worldId, channelId: this.channelId, namespaceKey }
  }

  visibleIn(channel: DevChannel) {
    return channel.world.id === this.worldId && (this.scope === 'world' || channel.id === this.channelId)
  }

  // Channels whose connections receive this instance's notifications.
  targetChannels(): DevChannel[] {
    const world = this.app.world
    return this.scope === 'world' ? [...world.channels.values()] : [world.channels.get(this.channelId!)!].filter(Boolean)
  }
}

export class DevChannel {
  readonly id: string
  readonly name: string
  readonly world: DevWorld

  constructor(world: DevWorld, id: string, name: string) {
    this.world = world
    this.id = id
    this.name = name
  }

  connect(options: { userId: string; displayName?: string; role?: WorldRole; clientId?: string }) {
    const server = this.world.server
    const user = server.user(options.userId, options.displayName)
    if (options.role) this.world.setRole(user.id, options.role)
    if (!this.world.roles.has(user.id)) throw new DevRuntimeError('PERMISSION_DENIED', `${user.id} is not a member of ${this.world.id}`)
    const client = new VirtualClient(server, user, this, options.clientId)
    server.clients.add(client)
    server.notify()
    return client
  }

  installInstance(app: DevApp, options: { scope?: 'world' | 'channel'; name?: string; id?: string } = {}) {
    if (app.world !== this.world) throw new DevRuntimeError('INVALID_PARAMS', 'app belongs to another world')
    if (!app.enabled) throw new DevRuntimeError('CAPABILITY_DENIED', 'app is disabled')
    const scope = options.scope || 'channel'
    const instance = new DevInstance(app, scope, scope === 'channel' ? this.id : undefined, options.name, options.id)
    this.world.instances.set(instance.id, instance)
    this.world.server.notify()
    return instance
  }
}

export class DevWorld {
  readonly id: string
  readonly name: string
  readonly server: DevServer
  readonly channels = new Map<string, DevChannel>()
  readonly roles = new Map<string, WorldRole>()
  readonly apps = new Map<string, DevApp>()
  readonly instances = new Map<string, DevInstance>()
  // Per-channel write bans (no text-send permission), independent of role.
  readonly mutedIn = new Map<string, Set<string>>()

  constructor(server: DevServer, id: string, name: string) {
    this.server = server
    this.id = id
    this.name = name
  }

  createChannel(options: { id: string; name?: string }) {
    if (this.channels.has(options.id)) throw new DevRuntimeError('INVALID_PARAMS', `channel ${options.id} exists`)
    const channel = new DevChannel(this, options.id, options.name || options.id)
    this.channels.set(channel.id, channel)
    this.server.notify()
    return channel
  }

  role(userId: string): WorldRole | null { return this.roles.get(userId) || null }

  setRole(userId: string, role: WorldRole) {
    this.server.user(userId)
    this.roles.set(userId, role)
    this.server.clientsOf(userId, this).forEach((client) => client.sessions.forEach((session) => session.contextChanged()))
    this.server.notify()
  }

  setCanSend(userId: string, channelId: string, allowed: boolean) {
    const muted = this.mutedIn.get(channelId) || new Set<string>()
    if (allowed) muted.delete(userId)
    else muted.add(userId)
    this.mutedIn.set(channelId, muted)
    this.server.clientsOf(userId, this).forEach((client) => client.sessions.forEach((session) => session.contextChanged()))
    this.server.notify()
  }

  // Spectators and muted users cannot write, like users without the
  // channel text-send permission in SealChat.
  canSend(userId: string, channelId: string) {
    const role = this.role(userId)
    return !!role && role !== 'spectator' && !this.mutedIn.get(channelId)?.has(userId)
  }

  // installApp is the world approval step. A fresh import is disabled and
  // unapproved unless the caller opts in, as in SealChat.
  installApp(input: ChannelAppManifestV1 | { manifest: unknown }, options: { approve?: string[] | 'all'; enabled?: boolean } = {}) {
    const manifest = validateManifest('manifest' in input && !('schemaVersion' in input) ? input.manifest : input)
    for (const app of this.apps.values()) if (app.appId === manifest.id) throw new DevRuntimeError('INVALID_PARAMS', `app ${manifest.id} is already installed`)
    const requested = manifest.frontend.capabilities || []
    const approved = options.approve === 'all' ? requested.filter((capability) => capability !== 'backend.call') : options.approve || []
    const app = new DevApp(this, manifest, [], options.enabled ?? approved.length > 0)
    app.approved = approved.filter((capability) => requested.includes(capability))
    this.apps.set(app.id, app)
    this.server.notify()
    return app
  }

  uninstallApp(app: DevApp) {
    app.setEnabled(false)
    for (const instance of [...this.instances.values()]) {
      if (instance.app !== app) continue
      this.instances.delete(instance.id)
      this.server.storage.dropOwner(instance.owner())
    }
    this.apps.delete(app.id)
    this.server.notify()
  }

  members() {
    return [...this.roles.entries()].map(([userId]) => {
      const user = this.server.users.get(userId)!
      return { userId, displayName: user.displayName }
    })
  }

  admins() {
    return [...this.roles.entries()].filter(([, role]) => role === 'owner' || role === 'admin')
      .map(([userId, role]) => ({ userId, displayName: this.server.users.get(userId)!.displayName, role }))
  }
}

export interface DevServerOptions { seed?: number; clock?: ClockMode; inspectorLimit?: number }

export class DevServer {
  readonly scheduler: Scheduler
  readonly storage: DevStorage
  readonly worlds = new Map<string, DevWorld>()
  readonly users = new Map<string, DevUser>()
  readonly clients = new Set<VirtualClient>()
  readonly messages: DevMessage[] = []
  readonly inspector: InspectorRecord[] = []
  private recordId = 0
  private readonly inspectorLimit: number
  private readonly recordListeners = new Set<(record: InspectorRecord) => void>()
  private readonly changeListeners = new Set<() => void>()
  private ttlTimer: ReturnType<typeof setInterval> | null = null

  constructor(options: DevServerOptions = {}) {
    this.scheduler = new Scheduler({ seed: options.seed, clock: options.clock })
    this.storage = new DevStorage(this.scheduler)
    this.inspectorLimit = options.inspectorLimit ?? 2000
    this.scheduler.onTick = () => this.expireStorage()
    if (this.scheduler.mode === 'real') {
      this.ttlTimer = setInterval(() => this.expireStorage(), 1000)
      this.ttlTimer.unref?.()
    }
  }

  createWorld(options: { id: string; name?: string }) {
    if (this.worlds.has(options.id)) throw new DevRuntimeError('INVALID_PARAMS', `world ${options.id} exists`)
    const world = new DevWorld(this, options.id, options.name || options.id)
    this.worlds.set(world.id, world)
    this.notify()
    return world
  }

  user(id: string, displayName?: string) {
    let user = this.users.get(id)
    if (!user) {
      user = { id, displayName: displayName || id, identities: [] }
      this.users.set(id, user)
    } else if (displayName) user.displayName = displayName
    return user
  }

  addIdentity(userId: string, identity: DevIdentity) {
    this.user(userId).identities.push(identity)
    this.notify()
  }

  clientsOf(userId: string, world: DevWorld) {
    return [...this.clients].filter((client) => client.user.id === userId && client.world === world)
  }

  removeClient(client: VirtualClient) {
    this.clients.delete(client)
    this.notify()
  }

  sessionsOfApp(app: DevApp): HostSession[] {
    return [...this.clients].flatMap((client) => [...client.sessions].filter((session) => session.instance.app === app))
  }

  onlineMembers(world: DevWorld, channelId: string) {
    const seen = new Map<string, { userId: string; displayName: string }>()
    for (const client of this.clients) {
      if (client.world === world && client.channelId === channelId && client.connected) seen.set(client.user.id, { userId: client.user.id, displayName: client.user.displayName })
    }
    return [...seen.values()]
  }

  // Gateway fan-out: world-owned namespaces reach every channel of the
  // world, channel-owned ones only their channel. Values are not sent; hosts
  // read them like SealChat's metadata-only storage broadcast.
  broadcastStorage(instance: DevInstance, mutation: StorageMutation) {
    const note: GatewayNotification = { eventId: randomEmbedId('gw'), op: mutation.op, seq: mutation.seq, key: mutation.item.key, revision: mutation.item.revision }
    this.deliver(instance, note, () => true)
  }

  broadcastEvent(instance: DevInstance, _channelId: string, topic: string, payload: unknown) {
    const note: GatewayNotification = { eventId: randomEmbedId('gw'), op: 'event', topic, payload: structuredClone(payload) }
    this.deliver(instance, note, (session) => session.topics.has(topic))
    return note.eventId
  }

  private deliver(instance: DevInstance, note: GatewayNotification, accept: (session: HostSession) => boolean) {
    const channels = new Set(instance.targetChannels().map((channel) => channel.id))
    this.record({ dir: 'gateway', instanceId: instance.id, seq: note.seq, topic: note.topic })
    for (const client of this.clients) {
      if (client.world.id !== instance.worldId || !channels.has(client.channelId)) continue
      for (const session of client.sessions) {
        if (session.instance === instance && accept(session)) client.applyNotification(session, note)
      }
    }
    this.notify()
  }

  expireStorage() {
    for (const mutation of this.storage.expire()) {
      const instance = this.instanceForOwner(mutation.owner)
      if (instance) this.broadcastStorage(instance, mutation)
    }
  }

  private instanceForOwner(owner: StorageOwner) {
    const world = this.worlds.get(owner.worldId)
    return world ? [...world.instances.values()].find((instance) => instance.owner().namespaceKey === owner.namespaceKey) : undefined
  }

  sendMessage(client: VirtualClient, input: { text: unknown; icMode?: unknown; identityId?: unknown; viaInstanceId?: string }) {
    if (!client.connected) throw new DevRuntimeError('WS_OFFLINE')
    if (!client.canSend()) throw new DevRuntimeError('PERMISSION_DENIED', 'user cannot send in this channel')
    const text = typeof input.text === 'string' ? input.text.trim() : ''
    if (!text || text.length > 10_000) throw new DevRuntimeError('INVALID_PARAMS', 'text must be 1-10000 characters')
    if (input.icMode !== undefined && input.icMode !== 'ic' && input.icMode !== 'ooc') throw new DevRuntimeError('INVALID_PARAMS', 'icMode')
    let identityId: string | undefined
    if (input.identityId !== undefined) {
      if (typeof input.identityId !== 'string' || !client.user.identities.some((identity) => identity.id === input.identityId)) {
        throw new DevRuntimeError('PERMISSION_DENIED', 'identity does not belong to the user')
      }
      identityId = input.identityId
    }
    const message: DevMessage = { id: randomEmbedId('msg'), channelId: client.channelId, userId: client.user.id, identityId, text, icMode: (input.icMode as 'ic' | 'ooc') || 'ic', viaInstanceId: input.viaInstanceId, at: this.scheduler.now() }
    this.messages.push(message)
    this.record({ dir: 'message', clientId: client.id, instanceId: input.viaInstanceId })
    this.notify()
    return { messageId: message.id }
  }

  record(record: InspectorRecord) {
    const entry = { ...record, id: ++this.recordId, at: this.scheduler.now() }
    this.inspector.push(entry)
    if (this.inspector.length > this.inspectorLimit) this.inspector.splice(0, this.inspector.length - this.inspectorLimit)
    this.recordListeners.forEach((listener) => listener(entry))
  }

  onRecord(listener: (record: InspectorRecord) => void) { this.recordListeners.add(listener); return () => this.recordListeners.delete(listener) }
  onChange(listener: () => void) { this.changeListeners.add(listener); return () => this.changeListeners.delete(listener) }
  notify() { this.changeListeners.forEach((listener) => listener()) }

  flush() { return this.scheduler.flush() }
  // run flushes deliveries and then settles one SDK call made before it.
  async run<T>(pending: Promise<T>): Promise<T> {
    pending.catch(() => undefined)
    await this.flush()
    return pending
  }
  advance(ms: number) { return this.scheduler.advance(ms) }

  // state is the inspector/scenario view: plain JSON, no credentials.
  state() {
    return {
      now: this.scheduler.now(),
      worlds: [...this.worlds.values()].map((world) => ({
        id: world.id, name: world.name,
        channels: [...world.channels.values()].map((channel) => ({ id: channel.id, name: channel.name })),
        roles: Object.fromEntries(world.roles),
        apps: [...world.apps.values()].map((app) => ({ id: app.id, appId: app.appId, name: app.manifest.name, enabled: app.enabled, approved: app.approved, capabilities: app.effectiveCapabilities(), backendStatus: app.backendStatus })),
        instances: [...world.instances.values()].map((instance) => ({ id: instance.id, appId: instance.app.appId, scope: instance.scope, channelId: instance.channelId, name: instance.name })),
      })),
      clients: [...this.clients].map((client) => ({
        id: client.id, userId: client.user.id, displayName: client.user.displayName, worldId: client.world.id, channelId: client.channelId,
        role: client.role(), canSend: client.canSend(), connected: client.connected, faults: client.faults,
        sessions: [...client.sessions].map((session) => ({ id: session.id, instanceId: session.instance.id, contextVersion: session.contextVersion, storageSeq: session.storageSeq, topics: [...session.topics] })),
      })),
      messages: this.messages.slice(-200),
      storage: this.storage.dump(),
    }
  }

  close() {
    if (this.ttlTimer) clearInterval(this.ttlTimer)
    ;[...this.clients].forEach((client) => client.close())
  }
}

export const createDevServer = (options: DevServerOptions = {}) => new DevServer(options)

export { DevRuntimeError, VirtualClient }
