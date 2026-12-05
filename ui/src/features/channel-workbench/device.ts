import { isMobileBrowserRuntime } from '@/utils/windowFocusState'
import type { WorkbenchDevice } from './types'

// 浏览时采用哪一端编排。规则按优先级：
//   1. 用户在本浏览器手动固定（desktop / mobile）；
//   2. 手机设备（移动 UA 或粗指针，且屏幕短边 < 500px）始终用手机编排，横屏也一样；
//      屏幕尺寸不随软键盘、分屏变化，避免输入时布局跳变；
//   3. 其余按工作台容器的实际可用宽度：< 600px 手机，≥ 640px 桌面，中间区间保持上一次结果（滞后，防抖动）。
// 平板、桌面分屏、侧栏 / 讨论区挤压都由第 3 条处理。

export type WorkbenchDevicePreference = 'auto' | WorkbenchDevice

export const WORKBENCH_MOBILE_BELOW = 600
export const WORKBENCH_DESKTOP_FROM = 640
export const WORKBENCH_PHONE_SHORT_EDGE = 500

export interface WorkbenchDeviceSignals {
  /** 工作台容器宽度（px）；0 表示尚未测量。 */
  width: number
  /** 是否为手机设备（见 detectWorkbenchPhone）。 */
  phone: boolean
  previous?: WorkbenchDevice | null
}

export const resolveWorkbenchDevice = (preference: WorkbenchDevicePreference, signals: WorkbenchDeviceSignals): WorkbenchDevice => {
  if (preference === 'desktop' || preference === 'mobile') return preference
  if (signals.phone) return 'mobile'
  const width = Number.isFinite(signals.width) ? signals.width : 0
  if (width <= 0) return signals.previous || 'desktop'
  if (width < WORKBENCH_MOBILE_BELOW) return 'mobile'
  if (width >= WORKBENCH_DESKTOP_FROM) return 'desktop'
  return signals.previous || 'desktop'
}

export const detectWorkbenchPhone = (): boolean => {
  if (typeof window === 'undefined') return false
  let coarse = false
  try {
    coarse = !!window.matchMedia?.('(pointer: coarse)').matches
  } catch {
    coarse = false
  }
  if (!coarse && !isMobileBrowserRuntime()) return false
  const screen = window.screen
  const shortEdge = Math.min(screen?.width || 0, screen?.height || 0)
  return shortEdge > 0 && shortEdge < WORKBENCH_PHONE_SHORT_EDGE
}

export const normalizeWorkbenchDevicePreference = (value: unknown): WorkbenchDevicePreference => (
  value === 'desktop' || value === 'mobile' ? value : 'auto'
)
