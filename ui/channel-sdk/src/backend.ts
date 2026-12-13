// Backend (backend/worker.js) contract for manifest schema v1. The worker is
// a plain script run by SealChat's Goja executor (and the Dev Runtime's Node
// adapter); it registers handlers on the global `sealchat` object during
// module initialization. These types describe that global for authors.
import type {
  ChannelAppInteropAppView, ChannelAppInteropBinding, ChannelAppInteropCaller, ChannelAppInteropDescription,
  ChannelAppInteropEvent, ChannelAppInteropHandleInfo, ChannelAppInteropStorageItem, ChannelAppInteropStorageList,
  ChannelAppInteropTarget, EmbedWorldRole,
} from './types'

export type ChannelAppBackendStatus = 'none' | 'enabled' | 'config-required'
export const BACKEND_STATUS_NONE = 'none' as const
export const BACKEND_STATUS_ENABLED = 'enabled' as const
export const BACKEND_STATUS_CONFIG_REQUIRED = 'config-required' as const

// 0 delegates the wait to the host, which knows the server's configured budget.
// Callers may opt into a shorter local wait; it does not cancel server effects.
export const BACKEND_CALL_TIMEOUT_MS = 0

export interface ChannelAppUserPermissions {
  readonly worldRole: EmbedWorldRole | ''
  readonly canManageWorld: boolean
  readonly canManageChannel: boolean
  readonly canSendMessage: boolean
}

// Read-only execution projection. It is data, not a credential: the host
// authorizes with its own execution record.
export interface ChannelAppBackendContext {
  readonly executionId: string
  // delegated: called by another app (or MCP) as the real user of that call.
  readonly kind: 'foreground' | 'background' | 'external' | 'delegated'
  readonly source: string
  // Present only for delegated executions.
  readonly caller?: ChannelAppInteropCaller
  // A delegated call to an access=read export: every mutating host op fails
  // with READ_ONLY.
  readonly readOnly?: boolean
  readonly requestId?: string
  readonly channelId: string | null
  // Only foreground executions (backend.call from a real session) have a user.
  // Permission fields are present only with backend permissions.read.
  readonly executionUser: ({ readonly id: string } & Partial<ChannelAppUserPermissions>) | null
  readonly instance: {
    readonly id: string
    readonly appId: string
    readonly scope: 'world' | 'channel'
    readonly worldId: string
    readonly ownerChannelId: string | null
    readonly generation: string
  }
  readonly deadline: number
  readonly connection?: ChannelAppExternalConnection
}

export interface ChannelAppExternalConnection {
  readonly id: string
  send(data: string): Promise<null>
  close(code?: number, reason?: string): Promise<null>
}

export interface ChannelAppStorageItem<T = unknown> { key: string; value: T; revision: number; seq?: number; updatedBy?: string; expiresAt?: number }

export interface ChannelAppBackendSocket {
  readonly id: number
  send(data: string): Promise<null>
  close(code?: number, reason?: string): void
}

export type ChannelAppBackendHandler<I = any, O = unknown> = (ctx: ChannelAppBackendContext, input: I) => O | Promise<O>

export interface ChannelAppState<T = Record<string, unknown>> { revision: number; value: T }

export interface SealChatBackendApi {
  realtime: {
    handle(topic: string, handler: ChannelAppBackendHandler): void
    broadcast(topic: string, payload: unknown, options?: { audience: 'channel' | 'managers' }): Promise<{ eventId: string }>
    sendTo(userId: string, topic: string, payload: unknown): Promise<{ eventId: string }>
  }
  state: {
    get<T = Record<string, unknown>>(key: string): Promise<ChannelAppState<T>>
    patch(key: string, changes: Record<string, unknown>, options?: { ifRevision?: number }): Promise<ChannelAppState>
    flush(key: string): Promise<ChannelAppState>
  }
  rpc: { handle(name: string, handler: ChannelAppBackendHandler): void }
  events: {
    on(topic: string, handler: ChannelAppBackendHandler): void
    publish(topic: string, payload?: unknown): Promise<{ eventId: string }>
    publishChannel(topic: string, payload?: unknown): Promise<{ eventId: string }>
    publishTo(userId: string, topic: string, payload?: unknown): Promise<{ eventId: string }>
  }
  permissions: { getCurrent(): Promise<ChannelAppUserPermissions> }
  members: { listOnline(): Promise<{ items: Array<{ userId: string; displayName: string }>; truncated: boolean }> }
  capabilities: { list(): Promise<string[]> }
  storage: {
    get<T = unknown>(key: string): Promise<ChannelAppStorageItem<T> | null>
    set<T = unknown>(key: string, value: T, options?: { ifRevision?: number; expiresAt?: number }): Promise<ChannelAppStorageItem<T>>
    delete(key: string, options?: { ifRevision?: number }): Promise<{ key: string; deleted: boolean; revision?: number; seq?: number }>
    list(options?: { prefix?: string; cursor?: string; limit?: number }): Promise<{ items: ChannelAppStorageItem[]; cursor?: string; seq?: number }>
    snapshot(): Promise<{ documents: ChannelAppStorageItem[]; seq?: number }>
  }
  config: { get<T = unknown>(key?: string): Promise<T> }
  secrets: { get(key: string): Promise<string | null> }
  // Foreground only; sends as the calling user through the normal chat path.
  messages: { send(input: { text: string; replyTo?: string; identityId?: string; identityVariantId?: string; icMode?: 'ic' | 'ooc' }): Promise<{ id: string; channelId: string; userId: string; clientId: string }> }
  net: {
    fetch(url: string, options?: { method?: string; headers?: Record<string, string>; body?: string; json?: unknown; timeoutMs?: number }): Promise<{ status: number; ok: boolean; headers: Record<string, string>; text: string; json?: unknown }>
    connectWebSocket(url: string, options?: { protocols?: string[]; headers?: Record<string, string>; onMessage?: (ctx: ChannelAppBackendContext, data: string) => unknown; onClose?: (ctx: ChannelAppBackendContext, info: { code: number; reason: string }) => unknown }): Promise<ChannelAppBackendSocket>
  }
  channel: { get(): Promise<{ id: string; name?: string; worldId?: string }> }
  external: {
    rest(method: 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE', path: string, handler: ChannelAppBackendHandler): void
    ws(path: string, handlers: { onOpen?: ChannelAppBackendHandler; onMessage: ChannelAppBackendHandler; onClose?: ChannelAppBackendHandler }): void
  }
  // App Interop. Only foreground executions with a user can call other apps;
  // delegated executions cannot call further (CALL_DEPTH_EXCEEDED).
  apps: ChannelAppInteropApps
  interop: {
    // Background handler for an event exported by appId; runs without a user.
    on(appId: string, topic: string, handler: (ctx: ChannelAppBackendContext, event: ChannelAppInteropEvent) => unknown): void
    // Publishes an event this app exports (interop.exports.events).
    publish(topic: string, payload?: unknown): Promise<{ eventId: string }>
  }
  onStart(handler: (ctx: ChannelAppBackendContext) => unknown): void
  currentContext(): ChannelAppBackendContext | null
}

export interface ChannelAppInteropCallOptions { requestId?: string }
export interface ChannelAppInteropHandle extends Readonly<ChannelAppInteropHandleInfo> {
  describe(): Promise<ChannelAppInteropDescription>
  call<T = unknown>(method: string, params?: unknown, options?: ChannelAppInteropCallOptions): Promise<T>
  readonly storage: {
    get<T = unknown>(key: string): Promise<ChannelAppInteropStorageItem<T> | null>
    list<T = unknown>(options?: { prefix?: string; cursor?: string; limit?: number }): Promise<ChannelAppInteropStorageList<T>>
    // ifRevision is required: 0 creates only when the key is absent.
    set<T = unknown>(key: string, value: T, options: { ifRevision: number; requestId?: string }): Promise<ChannelAppInteropStorageItem<T>>
    delete(key: string, options: { ifRevision: number; requestId?: string }): Promise<{ key: string; deleted: boolean; revision?: number; seq?: number }>
  }
}
export interface ChannelAppInteropApps {
  list(filter?: string | { appId?: string }): Promise<ChannelAppInteropAppView[]>
  resolve(target: ChannelAppInteropTarget): Promise<ChannelAppInteropHandle>
  describe(target: ChannelAppInteropTarget): Promise<ChannelAppInteropDescription>
  call<T = unknown>(target: ChannelAppInteropTarget, method: string, params?: unknown, options?: ChannelAppInteropCallOptions): Promise<T>
  bind(alias: string, target: ChannelAppInteropTarget, options?: { level?: 'personal' | 'instance' }): Promise<ChannelAppInteropBinding>
  bound(alias: string): Promise<ChannelAppInteropHandle>
  unbind(alias: string, options?: { level?: 'personal' | 'instance' }): Promise<{ deleted: boolean }>
  bindings(): Promise<ChannelAppInteropBinding[]>
}
