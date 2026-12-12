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
import { BackendError, type BackendExecution, type BackendHost, type BackendInvocation, type BackendLimits, normalizeBackendLimits, NodeBackendRuntime, validateBackend } from './backend'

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
  dir: 'request' | 'response' | 'event' | 'resync' | 'dropped' | 'gateway' | 'message' | 'backend'
  clientId?: string
  executionId?: string
  message?: string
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

// Topics only the platform may emit; apps cannot publish them.
export const RESERVED_TOPICS = new Set(['message.created', 'message.updated', 'message.deleted', 'permissions.changed', 'session.closed', 'session.opened', 'application.updated'])

export class DevApp {
  templateRef = ''
  readonly id: string
  readonly world: DevWorld
  readonly manifest: ChannelAppManifestV1
  approved: string[]
  enabled: boolean
  // Built backend/worker.js run by the Node adapter; null until loaded.
  backendSource: string | null = null
  config: Record<string, unknown> = {}
  secrets: Record<string, string> = {}
  // Bumped by approval and code changes, like SealChat's generation.
  private revision = 1

  constructor(world: DevWorld, manifest: ChannelAppManifestV1, approved: string[], enabled: boolean) {
    this.id = randomEmbedId('wapp')
    this.world = world
    this.manifest = manifest
    this.approved = [...approved]
    this.enabled = enabled
  }

  get appId() { return this.manifest.id }
  get generation() { return `dev-${this.revision}` }
  effectiveCapabilities() { return effectiveFrontendCapabilities(this.manifest, this.approved) }
  // Backend capabilities are the backend declaration ∩ world approval.
  backendCapabilities() { return (this.manifest.backend?.capabilities || []).filter((capability) => this.approved.includes(capability)) }

  get backendStatus(): 'none' | 'enabled' | 'config-required' {
    if (!this.manifest.backend) return 'none'
    return this.missingConfig().length ? 'config-required' : 'enabled'
  }

  effectiveConfig() {
    const result: Record<string, unknown> = {}
    for (const [key, field] of Object.entries(this.manifest.configSchema || {})) {
      if (field.secret) continue
      if (key in this.config) result[key] = this.config[key]
      else if (field.default !== undefined && field.default !== null) result[key] = field.default
    }
    return result
  }

  missingConfig() {
    const config = this.effectiveConfig()
    return Object.entries(this.manifest.configSchema || {}).filter(([key, field]) => field.required && (field.secret ? !this.secrets[key] : !(key in config))).map(([key]) => key)
  }

  // approve changes the world approval; open sessions see a new context and
  // backends restart in a new generation.
  approve(capabilities: string[]) {
    const requested = [...(this.manifest.frontend.capabilities || []), ...(this.manifest.backend?.capabilities || [])]
    for (const capability of capabilities) if (!requested.includes(capability)) throw new DevRuntimeError('INVALID_PARAMS', `capability ${capability} was not requested`)
    this.approved = [...capabilities]
    this.world.server.sessionsOfApp(this).forEach((session) => session.contextChanged())
    this.refreshBackend()
  }

  setEnabled(enabled: boolean) {
    this.enabled = enabled
    if (!enabled) this.world.server.sessionsOfApp(this).forEach((session) => session.close(true))
    this.refreshBackend()
  }

  // setBackend loads a built worker.js (initial load or backend HMR). The
  // code is validated first; running instances move to the new generation.
  setBackend(source: string) {
    if (!this.manifest.backend) throw new DevRuntimeError('INVALID_PARAMS', 'manifest.backend is not declared')
    validateBackend(source, this.world.server.backendLimits)
    this.backendSource = source
    this.refreshBackend()
  }

  // configure changes config/secrets; running code reads them live.
  configure(input: { config?: Record<string, unknown>; secrets?: Record<string, string> }) {
    if (input.config) this.config = { ...input.config }
    if (input.secrets) this.secrets = { ...input.secrets }
    this.startBackends()
    this.world.server.notify()
  }

  refreshBackend() {
    this.revision++
    for (const instance of this.instances()) instance.stopBackend(new BackendError('CONTEXT_CHANGED', 'app generation changed'))
    this.startBackends()
    this.world.server.notify()
  }

  instances() { return [...this.world.instances.values()].filter((instance) => instance.app === this) }

  // startBackends starts startup-activated instances that can run.
  startBackends() {
    if (this.manifest.backend?.activation !== 'startup' || !this.enabled || !this.backendSource || this.backendStatus !== 'enabled') return
    for (const instance of this.instances()) {
      try { instance.backend() } catch (error) { this.world.server.record({ dir: 'backend', instanceId: instance.id, error: (error as BackendError).code || 'INTERNAL_ERROR' }) }
    }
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

  private runtime: NodeBackendRuntime | null = null

  // backend returns the running Node runtime of the current generation,
  // starting it on demand like SealChat's runtime manager.
  backend(): NodeBackendRuntime {
    const app = this.app
    if (!app.manifest.backend) throw new BackendError('NOT_SUPPORTED', 'this app has no backend')
    if (!app.enabled || !app.world.instances.has(this.id)) throw new BackendError('CONTEXT_CHANGED', 'app is disabled')
    if (!app.backendSource) throw new BackendError('NOT_SUPPORTED', 'backend/worker.js is not loaded in the Dev Runtime')
    const missing = app.missingConfig()
    if (missing.length) throw new BackendError('CONFIG_REQUIRED', 'required configuration is missing', { missing })
    if (this.runtime && this.runtime.state === 'running' && this.runtime.instance.generation === app.generation) return this.runtime
    this.stopBackend(new BackendError('CONTEXT_CHANGED', 'app generation changed'))
    const runtime = new NodeBackendRuntime(app.backendSource, new DevBackendHost(this, app.generation), {
      id: this.id, appId: app.appId, scope: this.scope, worldId: this.worldId, ownerChannelId: this.channelId, generation: app.generation,
    }, { limits: app.world.server.backendLimits })
    runtime.onClose((error) => {
      if (this.runtime === runtime) this.runtime = null
      app.world.server.record({ dir: 'backend', instanceId: this.id, error: error.code, message: error.message })
    })
    this.runtime = runtime
    return runtime
  }

  backendState() { return this.runtime?.state || 'stopped' }

  stopBackend(cause?: BackendError) {
    const runtime = this.runtime
    this.runtime = null
    runtime?.close(cause)
  }

  invokeBackend(invocation: BackendInvocation, signal?: AbortSignal) {
    const type = invocation.target.type
    if ((type === 'realtime' || type === 'state') && (invocation.kind !== 'foreground' || !this.app.backendCapabilities().includes(type))) {
      throw new BackendError('CAPABILITY_DENIED')
    }
    const permissions = invocation.kind === 'foreground' && this.app.backendCapabilities().includes('permissions.read')
      ? this.app.world.permissions(invocation.userId || '', invocation.channelId || '') : undefined
    return this.backend().invoke({ ...invocation, permissions }, { signal })
  }
}

const DEV_OP_CAPABILITY: Record<string, string> = {
  'events.publishChannel': 'events.publish', 'events.publishTo': 'events.publish',
  'permissions.getCurrent': 'permissions.read', 'members.listOnline': 'members.read',
  'storage.get': 'storage.read', 'storage.list': 'storage.read', 'storage.snapshot': 'storage.read',
  'storage.set': 'storage.write', 'storage.delete': 'storage.write',
  'events.publish': 'events.publish', 'secrets.get': 'secrets.read', 'messages.send': 'messages.send', 'net.fetch': 'net.fetch',
}

// DevBackendHost binds one Node runtime generation to the shared Dev
// Runtime state, mirroring service/channel_app_host.go: every call
// re-reads the app, so disabling and approval changes apply immediately.
class DevBackendHost implements BackendHost {
  constructor(private readonly instance: DevInstance, private readonly generation: string) {}

  private get server() { return this.instance.app.world.server }

  log(exec: BackendExecution | null, level: string, message: string) {
    this.server.record({ dir: 'backend', instanceId: this.instance.id, executionId: exec?.info.id, method: level, message: message.replace(/[\r\n]+/g, ' ') })
  }

  call(exec: BackendExecution, op: string, args: unknown): unknown {
    if (!exec.alive()) throw new BackendError('SESSION_EXPIRED', 'execution has ended')
    const app = this.instance.app
    if (!app.enabled || app.generation !== this.generation || !app.world.instances.has(this.instance.id)) throw new BackendError('CONTEXT_CHANGED', 'app changed')
    const capability = DEV_OP_CAPABILITY[op]
    if (capability && !app.backendCapabilities().includes(capability)) throw new BackendError('CAPABILITY_DENIED', `${capability} is not approved for this app`)
    if (args === null || typeof args !== 'object' || Array.isArray(args)) throw new BackendError('INVALID_PARAMS', 'arguments must be an object')
    const input = args as Record<string, any>
    const text = (name: string) => (typeof input[name] === 'string' ? input[name].trim() : '')
    const info = exec.info
    const server = this.server
    const owner = this.instance.owner()
    const actor = info.kind === 'foreground' && info.userId ? info.userId : `channel_app:${this.instance.id}`
    switch (op) {
      case 'capabilities.list': return app.backendCapabilities()
      case 'permissions.getCurrent':
      case 'members.listOnline': {
        if (info.kind !== 'foreground' || !info.userId || !info.lease) throw new BackendError('USER_CONTEXT_REQUIRED')
        const session = server.backendLeases.get(info.lease)
        if (!session || session.closed || !session.client.connected || session.client.user.id !== info.userId
          || session.channelId !== info.channelId || session.client.channelId !== session.channelId || session.instance !== this.instance) {
          throw new BackendError('SESSION_EXPIRED')
        }
        if (op === 'permissions.getCurrent') return app.world.permissions(info.userId, session.channelId)
        const online = server.onlineMembers(app.world, session.channelId).sort((a, b) => a.userId.localeCompare(b.userId))
        return { items: online.slice(0, 100), truncated: online.length > 100 }
      }
      case 'storage.get': return server.storage.get(owner, text('key'))
      case 'storage.list': return server.storage.list(owner, text('prefix'), text('cursor'), Number(input.limit) || 256)
      case 'storage.snapshot': return server.storage.snapshot(owner)
      case 'storage.set': {
        let ttl: number | undefined
        if (input.expiresAt !== undefined && input.expiresAt !== null) {
          ttl = Number(input.expiresAt) - server.scheduler.now()
          if (!Number.isFinite(ttl) || ttl <= 0) throw new BackendError('INVALID_PARAMS', 'expiresAt must be in the future')
        }
        const mutation = server.storage.set(owner, text('key'), input.value, input.ifRevision ?? undefined, actor, ttl)
        server.broadcastStorage(this.instance, mutation)
        return mutation.item
      }
      case 'storage.delete': {
        const mutation = server.storage.delete(owner, text('key'), input.ifRevision ?? undefined, actor)
        if (mutation.changed) server.broadcastStorage(this.instance, mutation)
        return { key: mutation.item.key, seq: mutation.seq, deleted: mutation.changed, revision: mutation.item.revision }
      }
      case 'events.publishChannel':
      case 'events.publishTo':
      case 'events.publish': {
        const topic = text('topic')
        if (!/^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,63}$/.test(topic) || RESERVED_TOPICS.has(topic)) throw new BackendError('INVALID_PARAMS', 'invalid or reserved topic')
        const payload = input.payload === undefined ? null : input.payload
        if (Buffer.byteLength(JSON.stringify(payload)) > 16 * 1024) throw new BackendError('PAYLOAD_TOO_LARGE', 'event payload is too large')
        const scoped = op !== 'events.publish'
        const stream = topic.startsWith('sc.state.') ? 'state' : /^sc\.(rt|gm)\./.test(topic) ? 'realtime' : ''
        if (stream && (!scoped || !app.backendCapabilities().includes(stream))) throw new BackendError('CAPABILITY_DENIED')
        if (scoped && !info.channelId) throw new BackendError('CHANNEL_CONTEXT_REQUIRED')
        const channel = app.world.channels.get(info.channelId || '')
        if (scoped && (!channel || !this.instance.visibleIn(channel))) throw new BackendError('CONTEXT_CHANGED')
        const userId = op === 'events.publishTo' ? text('userId') : undefined
        if (userId !== undefined && (!userId || Buffer.byteLength(userId) > 100)) throw new BackendError('INVALID_PARAMS')
        return { eventId: server.broadcastEvent(this.instance, info.channelId || '', topic, payload, scoped, userId) }
      }
      case 'config.get': {
        const config = app.effectiveConfig()
        const key = text('key')
        return key ? (key in config ? config[key] : null) : config
      }
      case 'secrets.get': {
        const key = text('key')
        if (!app.manifest.configSchema?.[key]?.secret) throw new BackendError('INVALID_PARAMS', `unknown secret "${key}"`)
        return app.secrets[key] || null
      }
      case 'channel.get': {
        if (!info.channelId) throw new BackendError('CHANNEL_CONTEXT_REQUIRED', 'this execution has no channel')
        const channel = app.world.channels.get(info.channelId)
        if (!channel) throw new BackendError('CONTEXT_CHANGED', 'channel is not available')
        return { id: channel.id, name: channel.name, worldId: app.world.id }
      }
      case 'messages.send': {
        if (info.kind !== 'foreground' || !info.userId || !info.lease) throw new BackendError('USER_CONTEXT_REQUIRED', 'messages.send requires a foreground execution')
        // The lease must still name a live session of the same user, channel,
        // instance and generation; the message is sent as that real user.
        const session = server.backendLeases.get(info.lease)
        if (!session || session.closed || !session.client.connected || session.client.user.id !== info.userId
          || session.channelId !== info.channelId || session.client.channelId !== session.channelId || session.instance !== this.instance) {
          throw new BackendError('SESSION_EXPIRED', 'foreground session is no longer valid')
        }
        const clientId = `channel_app:${this.instance.id}:${info.id}:${exec.nextActionSeq()}`
        const result = server.sendMessage(session.client, { text: input.text, icMode: input.icMode || undefined, identityId: input.identityId || undefined, viaInstanceId: this.instance.id })
        return { id: result.messageId, channelId: session.channelId, userId: info.userId, clientId, createdAt: server.scheduler.now() }
      }
      case 'net.fetch':
        if (input.url === 'sealchat:platform-backend' && server.reverseBackend) return server.reverseBackend.call(this.instance, exec, input, server.backendLimits)
        throw new BackendError('NOT_SUPPORTED', 'net.fetch is not emulated by the Dev Runtime')
    }
    throw new BackendError('NOT_SUPPORTED', `${op} is not available`)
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
    app.startBackends()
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
  private readonly channelManagers = new Map<string, Set<string>>()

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

  permissions(userId: string, channelId: string) {
    const worldRole = this.role(userId)
    if (!this.channels.has(channelId)) throw new BackendError('CONTEXT_CHANGED')
    if (!worldRole) throw new BackendError('PERMISSION_DENIED')
    return Object.freeze({
      worldRole, canManageWorld: worldRole === 'owner' || worldRole === 'admin',
      canManageChannel: !!this.channelManagers.get(channelId)?.has(userId),
      canSendMessage: this.canSend(userId, channelId),
    })
  }

  setChannelManager(userId: string, channelId: string, enabled: boolean) {
    if (!this.channels.has(channelId) || !this.role(userId)) throw new DevRuntimeError('INVALID_PARAMS')
    const managers = this.channelManagers.get(channelId) || new Set<string>()
    if (enabled) managers.add(userId)
    else managers.delete(userId)
    this.channelManagers.set(channelId, managers)
    this.server.clientsOf(userId, this).filter((client) => client.channelId === channelId)
      .forEach((client) => client.sessions.forEach((session) => session.contextChanged()))
    this.server.notify()
  }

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
  installApp(input: ChannelAppManifestV1 | { manifest: unknown }, options: { approve?: string[] | 'all'; enabled?: boolean; backend?: string; config?: Record<string, unknown>; secrets?: Record<string, string> } = {}) {
    const manifest = validateManifest('manifest' in input && !('schemaVersion' in input) ? input.manifest : input)
    for (const app of this.apps.values()) if (app.appId === manifest.id) throw new DevRuntimeError('INVALID_PARAMS', `app ${manifest.id} is already installed`)
    const requested = [...(manifest.frontend.capabilities || []), ...(manifest.backend?.capabilities || [])]
    const approved = options.approve === 'all' ? requested : options.approve || []
    const app = new DevApp(this, manifest, [], options.enabled ?? approved.length > 0)
    app.approved = [...new Set(approved.filter((capability) => requested.includes(capability)))]
    if (options.config) app.config = { ...options.config }
    if (options.secrets) app.secrets = { ...options.secrets }
    if (options.backend !== undefined) {
      if (!manifest.backend) throw new DevRuntimeError('INVALID_PARAMS', 'manifest.backend is not declared')
      validateBackend(options.backend, this.server.backendLimits)
      app.backendSource = options.backend
    }
    this.apps.set(app.id, app)
    this.server.notify()
    return app
  }

  uninstallApp(app: DevApp) {
    app.setEnabled(false)
    for (const instance of [...this.instances.values()]) {
      if (instance.app !== app) continue
      instance.stopBackend()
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

export interface DevServerOptions { seed?: number; clock?: ClockMode; inspectorLimit?: number; backendLimits?: Partial<BackendLimits> }

export class DevServer {
  reverseBackend?: import('./reverse').DevReverseBackend
  readonly backendLimits: BackendLimits
  readonly scheduler: Scheduler
  readonly storage: DevStorage
  readonly worlds = new Map<string, DevWorld>()
  readonly users = new Map<string, DevUser>()
  readonly clients = new Set<VirtualClient>()
  readonly messages: DevMessage[] = []
  readonly inspector: InspectorRecord[] = []
  // Call leases of in-flight backend.call executions -> their real session.
  readonly backendLeases = new Map<string, HostSession>()
  private recordId = 0
  private readonly inspectorLimit: number
  private readonly recordListeners = new Set<(record: InspectorRecord) => void>()
  private readonly changeListeners = new Set<() => void>()
  private ttlTimer: ReturnType<typeof setInterval> | null = null

  constructor(options: DevServerOptions = {}) {
    this.backendLimits = normalizeBackendLimits(options.backendLimits)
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

  broadcastEvent(instance: DevInstance, channelId: string, topic: string, payload: unknown, scoped = false, userId?: string) {
    const note: GatewayNotification = { eventId: randomEmbedId('gw'), op: 'event', topic, payload: structuredClone(payload) }
    this.deliver(instance, note, (session) => session.has('events.subscribe') && session.topics.has(topic)
      && (!topic.startsWith('sc.gm.') || this.isManager(session))
      && (!scoped || (session.channelId === channelId && session.client.channelId === channelId && (!userId || session.client.user.id === userId))))
    return note.eventId
  }

  isManager(session: HostSession) {
    const world = session.client.world
    if (!world.role(session.client.user.id)) return false
    const p = world.permissions(session.client.user.id, session.channelId)
    return p.canManageWorld || p.canManageChannel
  }

  // dispatchBackendEvent delivers a frontend event or platform topic to every
  // backend subscribed to it, as one background execution per instance.
  dispatchBackendEvent(world: DevWorld, channelId: string, topic: string, payload: unknown) {
    for (const instance of world.instances.values()) {
      const app = instance.app
      if (instance.scope === 'channel' && instance.channelId !== channelId) continue
      if (!app.enabled || !app.backendSource || app.backendStatus !== 'enabled') continue
      if (!(app.manifest.backend?.subscriptions || []).includes(topic) || !app.backendCapabilities().includes('events.subscribe')) continue
      let runtime: NodeBackendRuntime
      try { runtime = instance.backend() } catch { continue }
      if (!runtime.registrations.events.includes(topic)) continue
      runtime.invoke({ kind: 'background', target: { type: 'event', name: topic }, channelId, input: payload }).catch((error: BackendError) => {
        this.record({ dir: 'backend', instanceId: instance.id, topic, error: error.code, message: error.message })
      })
    }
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
    this.dispatchBackendEvent(client.world, message.channelId, 'message.created', {
      message: { id: message.id, channelId: message.channelId, content: message.text.slice(0, 8 * 1024), icMode: message.icMode, createdAt: message.at, fromApp: !!input.viaInstanceId },
      actor: { id: client.user.id, name: client.user.displayName },
    })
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
        apps: [...world.apps.values()].map((app) => ({ id: app.id, appId: app.appId, name: app.manifest.name, enabled: app.enabled, approved: app.approved, capabilities: app.effectiveCapabilities(), backendStatus: app.backendStatus, backendLoaded: !!app.backendSource, generation: app.generation })),
        instances: [...world.instances.values()].map((instance) => ({ id: instance.id, appId: instance.app.appId, scope: instance.scope, channelId: instance.channelId, name: instance.name, backend: instance.backendState() })),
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
    for (const world of this.worlds.values()) for (const instance of world.instances.values()) instance.stopBackend()
  }
}

export const createDevServer = (options: DevServerOptions = {}) => new DevServer(options)

export { DevRuntimeError, VirtualClient }
