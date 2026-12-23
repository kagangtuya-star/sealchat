import type { InternalSurfaceType } from '@/utils/internalSurfaceLink'
import type { WebPresentation } from '../web-presentation/webPresentation'

// 布局频道（工作台）协议类型，与 service/channel_workbench.go 保持一致。
// 布局只保存资源描述（resource descriptor），不保存生成后的 URL。

export const WORKBENCH_LAYOUT_VERSION = 1 as const
export const WORKBENCH_DISPLAY_MODE = 'workbench' as const

export type WorkbenchSurfaceType = InternalSurfaceType
export type WorkbenchSourceType = 'surface' | 'chat' | 'theater' | 'web'
export type WorkbenchMobileMode = '' | 'tabs' | 'stack'
export type WorkbenchPanelStyle = '' | 'flat' | 'outlined' | 'glass'
export type WorkbenchPanelChrome = '' | 'minimal' | 'frameless'
export type WorkbenchMinimalActionsPlacement = '' | 'inside' | 'outside'
export type WorkbenchWebDisplay = '' | 'embed' | 'link'
/** 浏览 / 编辑时的设备编排目标。 */
export type WorkbenchDevice = 'desktop' | 'mobile'
/** 面板在哪些设备编排中出现；空表示两端。只是展示编排，不是权限。 */
export type WorkbenchPanelDevices = '' | WorkbenchDevice
/** 移动端纵向堆叠时的面板高度；空表示默认（中）。 */
export type WorkbenchMobileSize = '' | 'compact' | 'tall' | 'fill'

export interface WorkbenchGrid {
  columns: 12 | 24
  rows: number
  gap: number
}

export interface WorkbenchSettings {
  mobileMode?: WorkbenchMobileMode
  panelStyle?: WorkbenchPanelStyle
  minimalActionsPlacement?: WorkbenchMinimalActionsPlacement
  accent?: string
}

export interface WorkbenchRect {
  x: number
  y: number
  w: number
  h: number
}

/** channelId 为空表示布局频道自身。 */
export interface WorkbenchSource {
  type: WorkbenchSourceType
  surface?: WorkbenchSurfaceType
  resourceId?: string
  channelId?: string
  label?: string
  url?: string
  display?: WorkbenchWebDisplay
}

export interface WorkbenchPanel {
  id: string
  title?: string
  rect: WorkbenchRect
  source: WorkbenchSource
  hiddenByDefault?: boolean
  chrome?: WorkbenchPanelChrome
  /** 网页呈现的其余设置；外观仍由 chrome 表示。只对频道应用和网页面板生效。 */
  presentation?: Omit<WebPresentation, 'chrome'>
  /** 'mobile' 的面板不占用桌面网格（rect 仍保留在网格内，切回两端时优先复用）。 */
  devices?: WorkbenchPanelDevices
  mobileSize?: WorkbenchMobileSize
}

/**
 * 两端编排：面板内容（标题、资源、外观、玩家显隐）共享；
 * 桌面编排 = grid + panel.rect；移动编排 = panels 数组顺序 + devices + mobileSize + settings.mobileMode。
 */
export interface WorkbenchLayout {
  version: typeof WORKBENCH_LAYOUT_VERSION
  grid: WorkbenchGrid
  settings: WorkbenchSettings
  panels: WorkbenchPanel[]
}

export interface WorkbenchSpotlight {
  panelId: string
  by?: string
  at: number
}

export interface WorkbenchPresentation {
  version: number
  /** 只有管理者能拿到；玩家收到的布局已在服务端过滤掉隐藏面板。 */
  visibility?: Record<string, 'shown' | 'hidden'>
  spotlight?: WorkbenchSpotlight | null
}

export interface WorkbenchDesign {
  id: string
  name: string
  userSelectable: boolean
}

export interface WorkbenchView {
  designId: string
  activeDesignId: string
  switchRevision: number
  designs: WorkbenchDesign[]
  channelId: string
  worldId: string
  displayMode: string
  canManage: boolean
  layout: WorkbenchLayout
  layoutRevision: number
  presentation: WorkbenchPresentation
  presentationRevision: number
  updatedAt?: string
}

export type WorkbenchPresentationInput =
  | { action: 'visibility'; panelId: string; visibility: 'shown' | 'hidden' | 'default' }
  | { action: 'spotlight'; panelId: string; reveal?: boolean }
  | { action: 'clear-spotlight' }
  | { action: 'reset' }

export interface WorkbenchUpdatedEventPayload {
  switchRevision?: number
  activeDesignId?: string
  channelId: string
  layoutRevision?: number
  presentationRevision?: number
  reason?: 'layout' | 'presentation' | string
  operatorId?: string
}
