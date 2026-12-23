import type { ChannelIFormPresentation, WebPresentation } from '@/features/web-presentation/webPresentation';

export interface ChannelIFormMediaOptions {
  autoPlay?: boolean;
  autoUnmute?: boolean;
  autoExpand?: boolean;
  allowAudio?: boolean;
  allowVideo?: boolean;
}

export interface ChannelIForm {
  id: string;
  channelId: string;
  sourceChannelId?: string;
  name: string;
  url?: string;
  embedCode?: string;
  defaultWidth: number;
  defaultHeight: number;
  defaultCollapsed: boolean;
  defaultFloating: boolean;
  allowPopout: boolean;
  orderIndex: number;
  createdBy?: string;
  updatedBy?: string;
  createdAt?: number;
  updatedAt?: number;
  worldShared?: boolean;
  sharedRef?: boolean;
  sharedWorldId?: string;
  readonly?: boolean;
  templateRef?: string;
  templateOverrides?: ChannelIFormTemplateOverrides;
  /** 模板自身的推荐值，不含频道覆盖。presentation 仍是合并后的生效值。 */
  templatePresentation?: ChannelIFormPresentation;
  templateOrigin?: 'builtin' | 'platform' | string;
  templateName?: string;
  templateMissing?: boolean;
  templateArchived?: boolean;
  mediaOptions?: ChannelIFormMediaOptions;
  bridgePolicy?: ChannelIFormBridgePolicy;
  /** 频道共享的网页呈现；未设置的字段沿用作者推荐与内置默认。 */
  presentation?: ChannelIFormPresentation;
  /** Set for managed Channel App instances; code/capabilities come from the world app. */
  app?: ChannelIFormApp;
}

export interface ChannelIFormApp {
  worldAppId: string;
  instanceId: string;
  appId: string;
  name: string;
  version?: string;
  scope: 'world' | 'channel';
  worldId: string;
  ownerChannelId?: string;
  publicHash?: string;
  entryUrl?: string;
  enabled: boolean;
  available: boolean;
  readiness?: 'unavailable' | 'pending' | 'needs_config' | 'limited' | 'ready';
  capabilities: string[];
  missingCapabilities?: string[];
  backendStatus: 'none' | 'enabled' | 'config-required' | string;
  generation?: string;
  /** Author recommendation from the app manifest; channel and personal settings win. */
  presentation?: WebPresentation;
  /** The world approved at least one interop import; enables apps.* in the SDK. */
  interop?: boolean;
}

export interface ChannelIFormTemplateOverrides {
  name?: string;
  defaultWidth?: number;
  defaultHeight?: number;
  defaultCollapsed?: boolean;
  defaultFloating?: boolean;
  allowPopout?: boolean;
  mediaOptions?: ChannelIFormMediaOptions;
  bridgePolicy?: ChannelIFormBridgePolicy;
  presentation?: ChannelIFormPresentation;
}

export interface ChannelIFormTemplateCatalogItem {
  ref: string;
  origin: 'builtin' | 'platform' | string;
  name: string;
  description?: string;
  installable: boolean;
  archived?: boolean;
  enabled?: boolean;
  editable?: boolean;
  readOnly?: boolean;
  appPackage?: boolean;
  appId?: string;
  version?: string;
  sourceType?: 'upload' | 'template' | 'url' | 'market' | string;
  manifestUrl?: string;
  autoCheck?: boolean;
  canRollback?: boolean;
  update?: {
    hasUpdate: boolean;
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
  };
}

export interface ChannelIFormBridgePolicy {
  enabled: boolean;
  allowedOrigins?: string[];
  capabilities?: string[];
}

export interface ChannelIFormStatePayload {
  formId: string;
  windowId?: string;
  floating?: boolean;
  collapsed?: boolean;
  width?: number;
  height?: number;
  x?: number;
  y?: number;
  minimized?: boolean;
  force?: boolean;
  autoPlay?: boolean;
  autoUnmute?: boolean;
}

export interface ChannelIFormEventPayload {
  forms?: ChannelIForm[];
  form?: ChannelIForm;
  states?: ChannelIFormStatePayload[];
  state?: ChannelIFormStatePayload;
  action?: 'snapshot' | 'push' | string;
  targetUserIds?: string[];
}
