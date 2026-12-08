// Backend (backend/worker.js) contract placeholder for manifest schema v1.
// Round one stores worker code privately and never executes it; this module
// only gives authors stable types for the future runtime.
export interface ChannelAppBackendContext {
  readonly appId: string
  readonly scope: 'world' | 'channel'
}

export type ChannelAppBackendHandler = (ctx: ChannelAppBackendContext, params: unknown) => unknown | Promise<unknown>

export interface ChannelAppBackendDefinition {
  methods?: Record<string, ChannelAppBackendHandler>
}

export const BACKEND_STATUS_NOT_ENABLED = 'stored-not-enabled' as const

export const defineChannelAppBackend = <T extends ChannelAppBackendDefinition>(definition: T): T => definition
