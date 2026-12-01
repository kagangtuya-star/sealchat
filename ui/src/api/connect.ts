import { api } from '@/stores/_config'

// SealChat Connect：认可网站的外站登录 / 账号绑定。协议见 doc/sealchat-connect.md。

export type ConnectIntent = 'login' | 'bind'

export interface ConnectRequestView {
  siteName: string
  redirectOrigin: string
  intent: ConnectIntent
  autoApprove: boolean
  expiresAt: string
  user: {
    id: string
    username: string
    nickname: string
  }
}

export interface ConnectDecisionInput {
  expectedUserId: string
  decision: 'allow' | 'deny'
  automatic: boolean
}

export interface ConnectLaunchSite {
  id: string
  name: string
  launchUrl: string
}

export interface ConnectSite {
  id: string
  name: string
  redirectUris: string[]
  launchUrl: string
  autoApprove: boolean
  enabled: boolean
  secretHint: string
  createdAt: string
  updatedAt: string
}

export interface ConnectSiteInput {
  name: string
  redirectUris: string[]
  launchUrl: string
  autoApprove: boolean
  enabled: boolean
}

export const CONNECT_REQUEST_ID_PATTERN = /^[A-Za-z0-9_-]{43}$/

export const connectApi = {
  request: (id: string) => api.get<ConnectRequestView>(`api/v1/connect/requests/${encodeURIComponent(id)}`),
  decide: (id: string, input: ConnectDecisionInput) =>
    api.post<{ redirectUrl: string }>(`api/v1/connect/requests/${encodeURIComponent(id)}`, input),
  sites: () => api.get<{ items: ConnectLaunchSite[] }>('api/v1/connect/sites'),
}

export const connectAdminApi = {
  list: () => api.get<{ items: ConnectSite[] }>('api/v1/admin/connect-sites'),
  create: (input: ConnectSiteInput) => api.post<{ item: ConnectSite, clientSecret: string }>('api/v1/admin/connect-sites', input),
  update: (id: string, input: ConnectSiteInput) => api.patch<{ item: ConnectSite }>(`api/v1/admin/connect-sites/${encodeURIComponent(id)}`, input),
  rotateSecret: (id: string) => api.post<{ item: ConnectSite, clientSecret: string }>(`api/v1/admin/connect-sites/${encodeURIComponent(id)}/rotate-secret`),
  remove: (id: string) => api.delete(`api/v1/admin/connect-sites/${encodeURIComponent(id)}`),
}
