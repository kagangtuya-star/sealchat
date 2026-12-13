import { api, urlBase } from '@/stores/_config';
import type { ChannelIFormApp } from '@/types/iform';

export interface ChannelAppConfigField {
  type: 'string' | 'number' | 'boolean';
  default?: string | number | boolean;
  required?: boolean;
  secret?: boolean;
}

/** Server-derived, visible to every world member; see service.channelAppReadiness. */
export type ChannelAppReadiness = 'unavailable' | 'pending' | 'needs_config' | 'limited' | 'ready';

export interface WorldChannelApp {
  id: string;
  worldId: string;
  appId: string;
  name: string;
  version?: string;
  source: 'upload' | 'template';
  templateRef?: string;
  packageHash?: string;
  publicHash?: string;
  available: boolean;
  enabled: boolean;
  readiness: ChannelAppReadiness;
  policyRevision: number;
  requestedFrontendCapabilities: string[];
  requestedBackendCapabilities: string[];
  approvedCapabilities: string[];
  effectiveFrontendCapabilities: string[];
  missingCapabilities: string[];
  hasBackend: boolean;
  backendStatus: string;
  defaultScope?: string;
  builtins?: Record<string, string>;
  networkOrigins?: string[];
  configSchema?: Record<string, ChannelAppConfigField>;
  config?: Record<string, unknown>;
  secretsConfigured?: Record<string, boolean>;
  configMissing?: string[];
  assetBackend?: string;
  cdnReady: boolean;
  cdnReason?: string;
  instanceCount: number;
  /** World admins only: whether an external gateway token exists. */
  externalTokenConfigured?: boolean;
  tokenRevision?: number;
  canManage: boolean;
}

/** Returned once by a token reset; the plaintext is never readable again. */
export interface ChannelAppTokenReset {
  token: string;
  tokenRevision: number;
  item: WorldChannelApp;
}

export interface ChannelAppInstance {
  id: string;
  worldAppId: string;
  scope: 'world' | 'channel';
  worldId: string;
  ownerChannelId?: string;
  name: string;
  defaultWidth: number;
  defaultHeight: number;
  createdAt: number;
}

export interface WorldChannelAppPatch {
  enabled?: boolean;
  approvedCapabilities?: string[];
  config?: Record<string, unknown>;
  secrets?: Record<string, string | null>;
}

const base = (worldId: string) => `api/v1/worlds/${encodeURIComponent(worldId)}/channel-apps`;

export const channelAppApi = {
  async list(worldId: string) {
    const resp = await api.get<{ items: WorldChannelApp[] }>(base(worldId));
    return resp.data.items || [];
  },
  async importZip(worldId: string, file: File) {
    const form = new FormData();
    form.append('file', file);
    const resp = await api.post<{ item: WorldChannelApp }>(base(worldId), form);
    return resp.data.item;
  },
  async importTemplate(worldId: string, templateRef: string) {
    const resp = await api.post<{ item: WorldChannelApp }>(base(worldId), { templateRef });
    return resp.data.item;
  },
  async updateSource(worldId: string, worldAppId: string, source: File | string) {
    let body: FormData | { templateRef: string };
    if (typeof source === 'string') {
      body = { templateRef: source };
    } else {
      body = new FormData();
      body.append('file', source);
    }
    const resp = await api.post<{ item: WorldChannelApp }>(`${base(worldId)}/${worldAppId}/update`, body);
    return resp.data.item;
  },
  async patch(worldId: string, worldAppId: string, patch: WorldChannelAppPatch) {
    const resp = await api.patch<{ item: WorldChannelApp }>(`${base(worldId)}/${worldAppId}`, patch);
    return resp.data.item;
  },
  async remove(worldId: string, worldAppId: string) {
    await api.delete(`${base(worldId)}/${worldAppId}`);
  },
  async exportZip(worldId: string, worldAppId: string) {
    const resp = await api.get<Blob>(`${base(worldId)}/${worldAppId}/export`, { responseType: 'blob' });
    return resp.data;
  },
  async resetToken(worldId: string, worldAppId: string) {
    const resp = await api.post<ChannelAppTokenReset>(`${base(worldId)}/${worldAppId}/token/reset`);
    return resp.data;
  },
  async listInstances(worldId: string, worldAppId: string) {
    const resp = await api.get<{ items: ChannelAppInstance[] }>(`${base(worldId)}/${worldAppId}/instances`);
    return resp.data.items || [];
  },
  async createInstance(worldId: string, worldAppId: string, request: { scope: 'world' | 'channel'; channelId?: string; name?: string; defaultWidth?: number; defaultHeight?: number; defaultFloating?: boolean }) {
    const resp = await api.post<{ item: ChannelAppInstance }>(`${base(worldId)}/${worldAppId}/instances`, request);
    return resp.data.item;
  },
  async deleteInstance(worldId: string, worldAppId: string, instanceId: string) {
    await api.delete(`${base(worldId)}/${worldAppId}/instances/${instanceId}`);
  },
};

/** Base URL of an instance's external gateway; handler paths are appended. */
export const channelAppExternalBaseURL = (worldAppId: string, instanceId: string) =>
  `${window.location.protocol}${urlBase}/api/v1/channel-apps/${encodeURIComponent(worldAppId)}/instances/${encodeURIComponent(instanceId)}/external`;

export const channelAppErrorMessage = (error: unknown, fallback: string) => {
  const data = (error as any)?.response?.data;
  return String(data?.message || data?.error || (error as any)?.message || fallback);
};

/** World app id an import collided with (HTTP 409), or '' for other errors. */
export const channelAppConflictId = (error: unknown) => {
  const response = (error as any)?.response;
  return response?.status === 409 ? String(response?.data?.worldAppId || '') : '';
};

export const channelAppRequestedCapabilities = (app: WorldChannelApp) =>
  [...new Set([...app.requestedFrontendCapabilities, ...app.requestedBackendCapabilities])];

export const channelAppCapabilityLabel = (capability: string) => CHANNEL_APP_CAPABILITY_LABELS[capability] || capability;

export interface ChannelAppReadinessMeta {
  label: string;
  /** Naive tag type; the label always carries the meaning, never color alone. */
  type: 'default' | 'success' | 'warning' | 'error' | 'info';
  installable: boolean;
  hint: string;
}

export const CHANNEL_APP_READINESS: Record<ChannelAppReadiness, ChannelAppReadinessMeta> = {
  unavailable: { label: '来源不可用', type: 'error', installable: false, hint: '应用代码来源已停用、归档或删除，需平台或世界管理员处理。' },
  pending: { label: '待启用', type: 'warning', installable: false, hint: '已导入世界，尚未由世界管理员审核权限并启用。' },
  needs_config: { label: '缺少配置', type: 'warning', installable: true, hint: '可以添加，但应用后台要等世界管理员填写必填配置后才会运行。' },
  limited: { label: '部分权限', type: 'info', installable: true, hint: '部分请求的权限未获批准，相关功能不可用。' },
  ready: { label: '可用', type: 'success', installable: true, hint: '' },
};

export const channelAppReadinessMeta = (readiness?: string) =>
  CHANNEL_APP_READINESS[(readiness || '') as ChannelAppReadiness] || CHANNEL_APP_READINESS.pending;

/** Same readiness order for an installed instance, from its iForm app view. */
export const channelAppInstanceReadiness = (app: ChannelIFormApp): ChannelAppReadiness => {
  if (app.readiness) return app.readiness;
  if (!app.available) return 'unavailable';
  if (!app.enabled) return 'pending';
  if (app.backendStatus === 'config-required') return 'needs_config';
  if (app.missingCapabilities?.length) return 'limited';
  return 'ready';
};

/** Data scope wording shared by every install entry. */
export const CHANNEL_APP_SCOPE_HINT: Record<'channel' | 'world', string> = {
  channel: '仅此频道可见，数据只属于这个频道。',
  world: '出现在世界的所有频道，所有频道共用同一份数据。',
};

export const CHANNEL_APP_CAPABILITY_LABELS: Record<string, string> = {
  'context.read': '读取频道上下文',
  'user.read': '读取当前用户',
  'members.read': '读取成员列表',
  'world.admins.read': '读取世界管理员',
  'characters.read': '读取角色',
  'characterCard.read': '读取人物卡',
  'characterCard.write': '修改人物卡',
  'permissions.read': '读取权限摘要',
  'storage.read': '读取应用存储',
  'storage.write': '写入应用存储',
  'events.subscribe': '订阅应用事件',
  'events.publish': '发布应用事件',
  'messages.send': '代为发送消息',
  'attachments.upload': '上传附件',
  'attachments.read': '查询应用附件',
  'attachments.replace': '替换附件',
  'attachments.delete': '删除附件',
  'attachments.manage': '以世界管理员身份管理他人附件',
  'theater.dialogue.subscribe': '订阅小剧场对白',
  'theater.character.read': '读取小剧场角色',
  'backend.call': '调用应用后台',
  'realtime': '处理和推送频道实时帧',
  'state': '管理频道共享状态',
  'secrets.read': '后台读取机密配置',
  'net.fetch': '后台访问外部 HTTP（仅 manifest 声明的来源）',
  'platform.reverse': '向该平台模板的共享后端发送请求和世界上下文',
  'net.websocket': '后台访问外部 WebSocket（仅 manifest 声明的来源）',
  'external.rest': '外部 REST 接入（持世界应用 token 的外部系统，无用户身份）',
  'external.ws': '外部 WebSocket 接入（持世界应用 token 的外部系统，无用户身份）',
};
