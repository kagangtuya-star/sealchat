import type { Component } from 'vue'

/**
 * How a screen overlay layer treats pointer input.
 * - `passthrough`: the page underneath receives every pointer event; only the
 *   app's own hit regions (`[data-overlay-hit]`) stay clickable.
 * - `interactive`: the whole layer captures pointer input. At most one layer
 *   owns input at a time.
 */
export type ScreenOverlayInputMode = 'passthrough' | 'interactive'

export type ScreenOverlayCloseReason =
  | 'user'
  | 'app'
  | 'world-change'
  | 'logout'
  | 'unmount'

export type ScreenOverlayInterruptReason = 'blur' | 'hidden' | 'pagehide'

export interface ScreenOverlayAppDefinition {
  /** Stable id, also used as `data-sc-screen-overlay-app`. */
  id: string
  /** Human readable name, shown by the restore tray. */
  title: string
  /** Relative stacking order between overlay apps (higher is on top). */
  layer: number
  /** Lazily loaded root component; it receives `overlay: ScreenOverlayAppContext`. */
  load: () => Promise<Component | { default: Component }>
  /** Close the layer when the current world changes. Defaults to true. */
  closeOnWorldChange?: boolean
  /**
   * Optional always-on controller (for example a realtime listener that decides
   * when the app should open). Runs while the host is mounted; returns a disposer.
   * Must stay cheap while the app is closed.
   */
  install?: () => () => void
}

export interface ScreenOverlayInstance {
  appId: string
  visible: boolean
  input: ScreenOverlayInputMode
  /** Content opacity (0.15–1). Chrome registered as hit regions is not dimmed. */
  opacity: number
  openedAt: number
}

export interface ScreenOverlayOpenOptions {
  input?: ScreenOverlayInputMode
  visible?: boolean
}

export type ScreenOverlayBeforeClose = (reason: ScreenOverlayCloseReason) => void | Promise<void>
export type ScreenOverlayInterruptHandler = (reason: ScreenOverlayInterruptReason) => void

/** The API handed to an overlay app's root component as the `overlay` prop. */
export interface ScreenOverlayAppContext {
  readonly appId: string
  /** Reactive instance state (visible / input / opacity). */
  readonly state: ScreenOverlayInstance
  /** The overlay root element; use it as `to` for tooltips and popovers. */
  readonly portalTarget: () => HTMLElement | undefined
  setInput: (mode: ScreenOverlayInputMode) => void
  setVisible: (visible: boolean) => void
  setOpacity: (opacity: number) => void
  close: (reason?: ScreenOverlayCloseReason) => Promise<void>
  /** Runs before the layer is closed (flush pending work here). Returns a disposer. */
  onBeforeClose: (handler: ScreenOverlayBeforeClose) => () => void
  /** Window blur / tab hidden / page hide. Returns a disposer. */
  onInterrupt: (handler: ScreenOverlayInterruptHandler) => () => void
}
