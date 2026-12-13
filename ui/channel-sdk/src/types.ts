// Public SDK data shapes. Theater payloads stay structural (`any`) here so the
// SDK does not depend on SealChat's internal frontend schemas.

export type EmbedMemberListScope = 'online' | 'guild' | 'world-admins'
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
export interface ChannelAppManifestV1 {
  schemaVersion: 1
  kind: 'sealchat-channel-app'
  id: string
  name: string
  version?: string
  frontend: { entry: string; capabilities?: string[] }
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
}
