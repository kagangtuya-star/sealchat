import { api, urlBase } from '@/stores/_config'

// 入口始终交由当前 SealChat 实例解析，不将前端缓存中的外站 URL 用作导航目标。
export const connectLaunchUrl = (id: string) => `${urlBase}/api/v1/connect/sites/${encodeURIComponent(id)}/launch`

export const connectPublicBase = (configured: string | undefined) =>
  (configured?.trim() || new URL(`${urlBase}/`, window.location.href).href).replace(/\/+$/, '')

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
  updatePublicUrl: (connectPublicUrl: string) => api.put('api/v1/config', { connectPublicUrl }),
  list: () => api.get<{ items: ConnectSite[] }>('api/v1/admin/connect-sites'),
  create: (input: ConnectSiteInput) => api.post<{ item: ConnectSite, clientSecret: string }>('api/v1/admin/connect-sites', input),
  update: (id: string, input: ConnectSiteInput) => api.patch<{ item: ConnectSite }>(`api/v1/admin/connect-sites/${encodeURIComponent(id)}`, input),
  rotateSecret: (id: string) => api.post<{ item: ConnectSite, clientSecret: string }>(`api/v1/admin/connect-sites/${encodeURIComponent(id)}/rotate-secret`),
  remove: (id: string) => api.delete(`api/v1/admin/connect-sites/${encodeURIComponent(id)}`),
}
