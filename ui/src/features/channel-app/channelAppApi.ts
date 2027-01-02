import { api, urlBase } from '@/stores/_config';
import type { ChannelIFormApp } from '@/types/iform';
import type { ChannelIFormPresentation } from '@/features/web-presentation/webPresentation';

export interface ChannelAppConfigField {
  type: 'string' | 'number' | 'boolean';
  default?: string | number | boolean;
  required?: boolean;
  secret?: boolean;
}

/** Server-derived, visible to every world member; see service.channelAppReadiness. */
export type ChannelAppReadiness = 'unavailable' | 'pending' | 'needs_config' | 'limited' | 'ready';

export interface ChannelAppUpdateInfo {
  hasUpdate: boolean;
  batchEligible: boolean;
  latestZipSha256?: string;
  currentVersion?: string;
  latestVersion?: string;
  latestReleaseUrl?: string;
  latestDownloadUrl?: string;
  latestChangelog?: string;
  latestPublishedAt?: number;
  prerelease?: boolean;
  compatible: boolean;
  compatibilityReason?: string;
  lastCheckedAt?: number;
  lastError?: string;
}

export interface ChannelAppReleaseAuthor {
  name: string;
  url?: string;
  email?: string;
}

export interface ChannelAppReleaseRuntimeSummary {
  hasBackend?: boolean;
  defaultScope?: string;
  frontendCapabilities?: string[];
  backendCapabilities?: string[];
  interop?: {
    apiVersion?: string;
    dependencies?: { appId: string; required?: boolean; apiVersion?: string }[];
  };
}

export interface ChannelAppReleaseMarketplaceMeta {
  authors?: ChannelAppReleaseAuthor[];
  homepage?: string;
  repository?: string;
  bugs?: string;
  license?: string;
  icon?: string;
  screenshots?: string[];
  category?: string;
  tags?: string[];
}

export interface ChannelAppRemotePreview {
  inputUrl: string;
  resolvedKind: 'manifest' | 'direct-zip';
  manifestUrl?: string;
  downloadUrl: string;
  id?: string;
  name?: string;
  version?: string;
  summary?: string;
  description?: string;
  releaseUrl?: string;
  changelog?: string;
  publishedAt?: number;
  prerelease?: boolean;
  sha256?: string;
  size?: number;
  usedMirror: boolean;
  mirrorAvailable: boolean;
  compatible: boolean;
  compatibilityReason?: string;
  runtime?: ChannelAppReleaseRuntimeSummary;
  marketplace?: ChannelAppReleaseMarketplaceMeta;
  existingId?: string;
  existingName?: string;
  existingVersion?: string;
  hasUpdate?: boolean;
  warnings?: string[];
}

export interface ChannelAppRemoteSourceInput {
  batchUpdate?: boolean;
  remoteUrl?: string;
  expected?: { id: string; version: string; sha256?: string };
  manifestUrl?: string;
  url?: string;
  useMirror?: boolean;
  sourceType?: 'url' | 'market';
  registryId?: string;
  listingId?: string;
}

export interface WorldChannelApp {
  id: string;
  worldId: string;
  appId: string;
  name: string;
  version?: string;
  source: 'upload' | 'template';
  sourceType?: 'upload' | 'template' | 'url' | 'market' | string;
  manifestUrl?: string;
  autoCheck?: boolean;
  autoCheckDue?: boolean;
  canRollback?: boolean;
  previousVersion?: string;
  releaseUrl?: string;
  update?: ChannelAppUpdateInfo;
  templateRef?: string;
  packageHash?: string;
  publicHash?: string;
  available: boolean;
  enabled: boolean;
  readiness: ChannelAppReadiness;
  policyRevision: number;
  requestedFrontendCapabilities: string[];
  requestedBackendCapabilities: string[];
  /** import:/export: capabilities derived from manifest.interop; approved like any other. */
  requestedInteropCapabilities?: string[];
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
  /** Managers only. Missing on lookup failure; empty arrays mean no handlers. */
  externalEndpoints?: { rest: { method: string; path: string }[]; ws: string[] };
  /** World admins only: whether an external gateway token exists. */
  externalTokenConfigured?: boolean;
  tokenRevision?: number;
  canManage: boolean;
  interop?: ChannelAppInteropView;
}

export type ChannelAppInteropAccess = 'read' | 'write';
export interface ChannelAppInteropStorageRule { prefix: string; access: 'read' | 'write' | 'readwrite'; description?: string }
export interface ChannelAppInteropImport {
  required?: boolean;
  apiVersion?: string;
  rpc?: string[];
  storage?: ChannelAppInteropStorageRule[];
  events?: string[];
}
/** Server-derived status of one imported app in this world. */
export type ChannelAppInteropDependencyStatus =
  'not_installed' | 'disabled' | 'not_ready' | 'version_incompatible' | 'unauthorized' | 'no_instance' | 'ready';
export interface ChannelAppInteropDependency {
  appId: string;
  required: boolean;
  apiVersion?: string;
  availableApiVersion: string | null;
  status: ChannelAppInteropDependencyStatus;
  instanceCount: number;
}
export interface ChannelAppInteropView {
  apiVersion?: string;
  exports?: {
    rpc?: Record<string, { access: ChannelAppInteropAccess; description?: string }>;
    storage?: ChannelAppInteropStorageRule[];
    events?: string[];
  };
  imports?: Record<string, ChannelAppInteropImport>;
  dependencies: ChannelAppInteropDependency[];
}

export const CHANNEL_APP_INTEROP_DEPENDENCY_STATUS: Record<ChannelAppInteropDependencyStatus, { label: string; type: 'default' | 'success' | 'warning' | 'error' | 'info'; hint: string }> = {
  not_installed: { label: '未安装', type: 'error', hint: '本世界没有导入该应用，相关功能不可用。' },
  disabled: { label: '已停用', type: 'warning', hint: '依赖的应用已停用。' },
  not_ready: { label: '不可用', type: 'error', hint: '依赖的应用代码来源不可用。' },
  version_incompatible: { label: '版本不兼容', type: 'error', hint: '依赖应用导出的接口版本不满足要求。' },
  unauthorized: { label: '未授权', type: 'warning', hint: '本应用或依赖应用的互操作权限未全部批准。' },
  no_instance: { label: '无实例', type: 'warning', hint: '依赖应用还没有添加到任何频道或世界。' },
  ready: { label: '可用', type: 'success', hint: '' },
};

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
  presentation?: ChannelIFormPresentation;
  createdAt: number;
}

export interface WorldChannelAppPatch {
  enabled?: boolean;
  approvedCapabilities?: string[];
  config?: Record<string, unknown>;
  secrets?: Record<string, string | null>;
  manifestUrl?: string;
  autoCheck?: boolean;
}

const base = (worldId: string) => `api/v1/worlds/${encodeURIComponent(worldId)}/channel-apps`;

export const channelAppApi = {
  async get(worldId: string, worldAppId: string) {
    const resp = await api.get<{ item: WorldChannelApp }>(`${base(worldId)}/${encodeURIComponent(worldAppId)}`);
    return resp.data.item;
  },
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
  async previewRemote(worldId: string, url: string, useMirror = true) {
    const resp = await api.post<{ preview: ChannelAppRemotePreview }>(`${base(worldId)}/remote/preview`, { url, useMirror });
    return resp.data.preview;
  },
  async importFromUrl(worldId: string, payload: ChannelAppRemoteSourceInput) {
    const resp = await api.post<{ item: WorldChannelApp }>(base(worldId), payload, { timeout: 180000 });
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
  async updateFromUrl(worldId: string, worldAppId: string, payload: ChannelAppRemoteSourceInput = {}) {
    const resp = await api.post<{ item: WorldChannelApp }>(`${base(worldId)}/${worldAppId}/update`, payload, { timeout: 180000 });
    return resp.data.item;
  },
  async checkUpdates(worldId: string, options: { worldAppId?: string; useMirror?: boolean } = {}) {
    const resp = await api.post<{ items: WorldChannelApp[]; checked: number; failed: number }>(`${base(worldId)}/check-updates`, options, { timeout: 60000 });
    return resp.data;
  },
  async rollback(worldId: string, worldAppId: string) {
    const resp = await api.post<{ item: WorldChannelApp }>(`${base(worldId)}/${worldAppId}/rollback`);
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
  async createInstance(worldId: string, worldAppId: string, request: { scope: 'world' | 'channel'; channelId?: string; name?: string; defaultWidth?: number; defaultHeight?: number; defaultFloating?: boolean; presentation?: ChannelIFormPresentation }) {
    const resp = await api.post<{ item: ChannelAppInstance }>(`${base(worldId)}/${worldAppId}/instances`, request);
    return resp.data.item;
  },
  async deleteInstance(worldId: string, worldAppId: string, instanceId: string) {
    await api.delete(`${base(worldId)}/${worldAppId}/instances/${instanceId}`);
  },
};

export const platformAppTemplateApi = {
  async previewRemote(url: string, useMirror = true) {
    const resp = await api.post<{ preview: ChannelAppRemotePreview }>('api/v1/admin/channel-embed-tools/templates/remote/preview', { url, useMirror });
    return resp.data.preview;
  },
  async createFromUrl(payload: ChannelAppRemoteSourceInput) {
    const resp = await api.post<{ item: any; appId: string; version?: string }>('api/v1/admin/channel-embed-tools/templates/package', payload, { timeout: 180000 });
    return resp.data;
  },
  async updateFromUrl(templateId: string, payload: ChannelAppRemoteSourceInput = {}) {
    const resp = await api.post<{ appId: string; version?: string; packageHash: string; publicHash: string }>(
      `api/v1/admin/channel-embed-tools/templates/${encodeURIComponent(templateId)}/package`,
      payload,
      { timeout: 180000 },
    );
    return resp.data;
  },
  async checkUpdates(options: { templateId?: string; useMirror?: boolean } = {}) {
    const resp = await api.post<{ checked: number; failed: number }>('api/v1/admin/channel-embed-tools/templates/check-updates', options, { timeout: 60000 });
    return resp.data;
  },
  async rollback(templateId: string) {
    const resp = await api.post<{ appId: string; version?: string; packageHash: string; publicHash: string }>(
      `api/v1/admin/channel-embed-tools/templates/${encodeURIComponent(templateId)}/rollback`,
    );
    return resp.data;
  },
};

/** Base URL of an instance's external gateway; handler paths are appended. */
export const channelAppExternalBaseURL = (worldAppId: string, instanceId: string) =>
  `${window.location.protocol}${urlBase}/api/v1/channel-apps/${encodeURIComponent(worldAppId)}/instances/${encodeURIComponent(instanceId)}/external`;

export const channelAppExternalRoutes = (app: WorldChannelApp, instanceId: string) => {
  const endpoints = app.externalEndpoints;
  if (!endpoints) return [];
  const baseURL = channelAppExternalBaseURL(app.id, instanceId);
  const wsURL = baseURL.replace(/^http/, 'ws');
  return [
    ...endpoints.rest.map(({ method, path }) => ({
      method, path, url: baseURL + path, approved: app.approvedCapabilities.includes('external.rest'),
    })),
    ...endpoints.ws.map((path) => ({
      method: 'WS', path, url: wsURL + path, approved: app.approvedCapabilities.includes('external.ws'),
    })),
  ];
};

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
  [...new Set([...app.requestedFrontendCapabilities, ...app.requestedBackendCapabilities, ...(app.requestedInteropCapabilities || [])])];

/** Approved capabilities the current package no longer requests (re-approval diff). */
export const channelAppRemovedCapabilities = (app: WorldChannelApp) => {
  const requested = new Set(channelAppRequestedCapabilities(app));
  return app.approvedCapabilities.filter((cap) => !requested.has(cap));
};

const STORAGE_ACCESS_LABEL: Record<string, string> = { 'storage.read': '读取', 'storage.write': '写入' };

// Interop capability strings, see service.channelAppInteropCapabilities:
// import:<appId>/rpc/<method>, import:<appId>/storage.read|storage.write/<prefix>,
// import:<appId>/events/<topic>, export:rpc.read|rpc.write/<method>,
// export:storage.read|storage.write/<prefix>, export:events/<topic>.
export const channelAppInteropCapabilityLabel = (capability: string) => {
  if (capability.startsWith('import:')) {
    const rest = capability.slice('import:'.length);
    const slash = rest.indexOf('/');
    if (slash <= 0) return '';
    const appId = rest.slice(0, slash);
    const [kind, ...tail] = rest.slice(slash + 1).split('/');
    const name = tail.join('/');
    if (kind === 'rpc') return `调用应用 ${appId} 的方法 ${name}`;
    if (kind === 'events') return `接收应用 ${appId} 的事件 ${name}`;
    if (STORAGE_ACCESS_LABEL[kind]) return `${STORAGE_ACCESS_LABEL[kind]}应用 ${appId} 的数据 ${name}*`;
    return '';
  }
  if (capability.startsWith('export:')) {
    const [kind, ...tail] = capability.slice('export:'.length).split('/');
    const name = tail.join('/');
    if (kind === 'rpc.read') return `允许其他应用调用只读方法 ${name}`;
    if (kind === 'rpc.write') return `允许其他应用调用写入方法 ${name}`;
    if (kind === 'events') return `允许其他应用订阅事件 ${name}`;
    if (STORAGE_ACCESS_LABEL[kind]) return `允许其他应用${STORAGE_ACCESS_LABEL[kind]}数据 ${name}*`;
  }
  return '';
};

export const isChannelAppInteropCapability = (capability: string) => capability.startsWith('import:') || capability.startsWith('export:');

export const channelAppCapabilityLabel = (capability: string) =>
  CHANNEL_APP_CAPABILITY_LABELS[capability] || channelAppInteropCapabilityLabel(capability) || capability;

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
  'notes.read': '读取并订阅频道便签',
  'notes.write': '增删改频道便签',
  'notes.push': '推送便签并授权查看',
  'clues.read': '读取并订阅世界线索',
  'clues.write': '增删改世界线索',
  'clues.publish': '发布、揭示或撤回世界线索',
  'notifications.show': '显示本地应用通知',
  'notifications.push': '向在线成员推送应用通知',
  'notifications.read': '订阅收到的应用通知',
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
