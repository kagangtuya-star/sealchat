import { api } from '@/stores/_config'

export type MCPMode = 'off' | 'read' | 'write'
export interface MCPConfig {
  enabled: boolean
  chatgptFixedClient: boolean
  chat: MCPMode
  search: MCPMode
  battleReport: MCPMode
  clue: MCPMode
  glossary: MCPMode
  identity: MCPMode
  audio: MCPMode
  note: MCPMode
  file: MCPMode
  theater: MCPMode
  embed: MCPMode
  channelApp: MCPMode
  workbench: MCPMode
  theaterControl: boolean
  theaterCapture: boolean
  theaterChat: boolean
  battleReportGenerate: boolean
  cluePublish: boolean
  channelAppAdmin: boolean
  channelAppToken: boolean
  callsPerMinute: number
  writesPerMinute: number
}
export interface PersonalAPIKey {
  id: string
  name: string
  publicId: string
  tail: string
  scopes: string[]
  createdAt: string
  updatedAt: string
  lastUsedAt: string | null
  expiresAt: string | null
  revokedAt: string | null
}
export interface PersonalAPIKeyCatalog {
  items: PersonalAPIKey[]
  enabled: boolean
  catalog: { id: string; description: string; extra: boolean }[]
  allowedScopes: string[]
  path: string
}
export const enableChannelAppDevelopment = (preset: 'development' | 'all') =>
  api.post('api/v1/admin/channel-app/development/enable', { preset })

// Probe the MCP guard without sending a session cookie or a bearer token.
export async function probeMCP(endpoint: string, signal: AbortSignal): Promise<string> {
  const response = await fetch(endpoint, { credentials: 'omit', redirect: 'error', cache: 'no-store', signal })
  const { code } = await response.json()
  if (response.status === 401 && code === 'invalid_key') return ''
  if (code === 'invalid_host' || code === 'invalid_origin') return '请检查站点域名及代理配置'
  if (code === 'mcp_disabled') return 'MCP 未开启'
  return `MCP 响应异常（${response.status}）`
}

export const personalAPIKeys = {
  list: () => api.get<PersonalAPIKeyCatalog>('api/v1/user/api-keys'),
  create: (input: { name: string; scopes: string[]; neverExpires: boolean; expiresAt?: string }) =>
    api.post<{ key: PersonalAPIKey; token: string }>('api/v1/user/api-keys', input),
  update: (id: string, input: { name: string; scopes: string[] }) =>
    api.patch(`api/v1/user/api-keys/${encodeURIComponent(id)}`, input),
  revoke: (id: string) => api.delete(`api/v1/user/api-keys/${encodeURIComponent(id)}`),
  rotate: (id: string) => api.post<{ key: PersonalAPIKey; token: string }>(`api/v1/user/api-keys/${encodeURIComponent(id)}/rotate`),
}

export interface MCPOAuthConsentRequest {
  client: string
  requestedScopes: { id: string; description: string; extra: boolean }[]
  expiresAt: string
}

export interface MCPOAuthGrant {
  id: string
  client: string
  scopes: string[]
  createdAt: string
  lastUsedAt: string | null
  accessExpiresAt: string
  refreshExpiresAt: string
  revokedAt: string | null
}

export const mcpOAuth = {
  grants: () => api.get<{ items: MCPOAuthGrant[] }>('api/v1/user/mcp-oauth-grants'),
  revoke: (id: string) => api.delete(`api/v1/user/mcp-oauth-grants/${encodeURIComponent(id)}`),
  request: (id: string) => api.get<MCPOAuthConsentRequest>(`api/v1/mcp/oauth/requests/${encodeURIComponent(id)}`),
  decide: (id: string, decision: 'allow' | 'deny') =>
    api.post<{ redirectUrl: string }>(`api/v1/mcp/oauth/requests/${encodeURIComponent(id)}`, { decision }),
}
