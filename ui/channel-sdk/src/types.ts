// Public SDK data shapes. Theater payloads stay structural (`any`) here so the
// SDK does not depend on SealChat's internal frontend schemas.

export type EmbedMemberListScope = 'online' | 'guild' | 'world-admins' | 'world-members'
export type EmbedWorldRole = 'owner' | 'admin' | 'member' | 'spectator'
export interface EmbedSafeMember {
  userId: string
  displayName: string
  avatar?: string
}
export interface EmbedWorldAdmin {
  userId: string
  displayName: string
  avatar?: string
  role: 'owner' | 'admin'
}
export interface EmbedCharacterCardApiStatus {
  available: boolean
  reason?: string
}
export interface EmbedCharacterCard {
  name: string
  sheetType: string
  attrs: Record<string, any>
  avatar?: string
}
export interface EmbedCharacterCardSnapshot {
  identityId: string
  userId: string
  identity: {
    id: string
    userId: string
    displayName?: string
    color?: string
    avatar?: string
  }
  card: EmbedCharacterCard | null
  revision: number
  updatedAt?: number
}
export interface EmbedCharacterCardCurrentResult {
  status: EmbedCharacterCardApiStatus
  card: EmbedCharacterCard | null
}
export interface EmbedCharacterCardUpdateResult {
  updated: boolean
  status: EmbedCharacterCardApiStatus
  message?: string
}
export interface EmbedPermissionSummary {
  canSendMessage: boolean
  canReadMembers: boolean
  canReadCharacters: boolean
  canReadCharacterCard: boolean
  canWriteCharacterCard: boolean
  canReadStorage: boolean
  canWriteStorage: boolean
  canPublishEvents: boolean
  worldRole: EmbedWorldRole | null
  isWorldOwner: boolean
  isWorldAdmin: boolean
  isSystemAdmin: boolean
  canManageWorld: boolean
}
export interface EmbedUploadedImage {
  attachmentId: string
  url: string
  filename: string
  mimeType: string
  size: number
}
export interface EmbedAttachment extends EmbedUploadedImage {
  revision: number
  createdAt: number
  updatedAt: number
  cleanupPending?: boolean
}
export interface EmbedCharacterRosterItem {
  identityId: string
  displayName: string
  color?: string
  avatar?: string
  isMine: boolean
}

export type EmbedTheaterDialogueMessage = any
export type EmbedTheaterDialogueMessageRemoved = any
export interface EmbedTheaterCharacterSnapshot {
  revision: number
  updatedAt: number
  activeIdentityId: string | null
  identityId: string
  character: any | null
}

export interface EmbedStorageItem<T = unknown> {
  key: string
  value: T
  revision: number
  seq?: number
  updatedBy?: string
  updatedAt?: number
  expiresAt?: number | null
}
export interface EmbedStorageSnapshot<T = unknown> {
  seq: number
  documents: EmbedStorageItem<T>[]
}
export type EmbedStorageChange =
  | { kind: 'set' | 'delete'; seq: number; key?: string; revision?: number; value?: unknown; [key: string]: unknown }
  | { kind: 'resynced'; seq: number; snapshot: EmbedStorageSnapshot }

// Values SealChat injects into managed Channel App documents. Not present for
// legacy URL/srcdoc iForms.
export interface ChannelAppRuntimeInfo {
  publicHash: string
  appId: string
  version?: string
  resourceBase: string
  runtimeBase: string
  cdn: boolean
  sdkUrl: string
  builtins?: Record<string, string>
}

// Manifest v1 (see schema/manifest-v1.schema.json); the server decodes it
// strictly, so unknown fields are rejected.
export interface ChannelAppConfigField {
  type: 'string' | 'number' | 'boolean'
  required?: boolean
  secret?: boolean
  default?: string | number | boolean
}
/** Author recommendation; channel and personal settings override single fields. */
export interface ChannelAppPresentation {
  background?: 'default' | 'transparent'
  chrome?: 'default' | 'minimal' | 'frameless'
  /** Extra size per side in percent of the logical window, 0-100. */
  bleedPercent?: number
  interaction?: 'interactive' | 'display'
}

export interface ChannelAppManifestV1 {
  schemaVersion: 1
  kind: 'sealchat-channel-app'
  id: string
  name: string
  version?: string
  frontend: { entry: string; capabilities?: string[]; presentation?: ChannelAppPresentation }
  backend?: {
    entry: 'backend/worker.js'
    defaultScope?: 'world' | 'channel'
    activation?: 'on-demand' | 'startup'
    subscriptions?: string[]
    capabilities?: string[]
  }
  configSchema?: Record<string, ChannelAppConfigField>
  network?: { origins?: string[] }
  builtins?: { three?: string }
  interop?: ChannelAppInteropManifest
}

// ---- App Interop (same-world app-to-app calls) ----

export type ChannelAppInteropAccess = 'read' | 'write'
export type ChannelAppInteropStorageAccess = 'read' | 'readwrite'
export interface ChannelAppInteropRPCExport {
  access: ChannelAppInteropAccess
  description?: string
  // Self-contained JSON Schema (draft 2020-12, no $ref/$defs, ≤ 8 KiB).
  inputSchema?: Record<string, unknown>
  outputSchema?: Record<string, unknown>
}
export interface ChannelAppInteropStorageRule { prefix: string; access: ChannelAppInteropStorageAccess; description?: string }
export interface ChannelAppInteropImport {
  required?: boolean
  // X.Y.Z, ^X.Y.Z or ~X.Y.Z against the target's interop.apiVersion.
  apiVersion?: string
  rpc?: string[]
  storage?: ChannelAppInteropStorageRule[]
  events?: string[]
}
export interface ChannelAppInteropManifest {
  apiVersion?: string
  exports?: { rpc?: Record<string, ChannelAppInteropRPCExport>; storage?: ChannelAppInteropStorageRule[]; events?: string[] }
  imports?: Record<string, ChannelAppInteropImport>
}

// A target is an appId or an object. worldId always comes from the trusted
// context and cannot be chosen by the app.
export interface ChannelAppInteropTargetRef {
  appId?: string
  instanceId?: string
  // Execution channel for a world-level target (validated by the server).
  channelId?: string
  scope?: 'world' | 'channel'
  binding?: string
}
export type ChannelAppInteropTarget = string | ChannelAppInteropTargetRef
export interface ChannelAppInteropCandidate {
  appId: string
  instanceId: string
  name: string
  scope: 'world' | 'channel'
  channelId: string | null
}
export interface ChannelAppInteropHandleInfo extends ChannelAppInteropCandidate {
  apiVersion: string | null
  version?: string
  resolvedBy: 'instance' | 'binding:personal' | 'binding:instance' | 'unique' | string
}
export type ChannelAppInteropStatus = 'ready' | 'not_installed' | 'disabled' | 'unauthorized' | 'version_incompatible'
  | 'not_ready' | 'no_instance' | 'ambiguous' | 'binding_stale'
export interface ChannelAppInteropAppView {
  appId: string
  name?: string
  version?: string
  apiVersion: string | null
  required?: boolean
  requiredApiVersion?: string
  status: ChannelAppInteropStatus
  instances: ChannelAppInteropCandidate[]
  bindings?: string[]
}
export interface ChannelAppInteropDescription extends ChannelAppInteropHandleInfo {
  exports: {
    rpc: Array<{ name: string; access: ChannelAppInteropAccess; description?: string; inputSchema?: unknown; outputSchema?: unknown; approved: boolean; allowed: boolean }>
    storage: Array<{ prefix: string; access: ChannelAppInteropStorageAccess; description?: string; approved: boolean; canRead: boolean; canWrite: boolean }>
    events: Array<{ topic: string; approved: boolean; allowed: boolean }>
  }
  caller: { type: 'app' | 'mcp'; canWrite: boolean }
}
export interface ChannelAppInteropBinding {
  alias: string
  level: 'personal' | 'instance'
  sourceInstanceId: string
  targetAppId: string
  targetInstanceId: string
  status: 'ok' | 'stale' | 'inaccessible'
  target?: ChannelAppInteropCandidate
  updatedAt: number
}
export interface ChannelAppInteropStorageItem<T = unknown> { key: string; value: T; revision: number; seq?: number; updatedBy?: string }
export interface ChannelAppInteropStorageList<T = unknown> { items: ChannelAppInteropStorageItem<T>[]; cursor: string; seq: number }
export interface ChannelAppInteropEvent<T = unknown> { eventId: string; appId: string; instanceId: string; topic: string; payload: T; at: number }
// Who is calling a delegated execution (ctx.caller in the target backend).
export interface ChannelAppInteropCaller {
  type: 'app' | 'mcp'
  appId: string | null
  instanceId: string | null
  channelId: string | null
}
