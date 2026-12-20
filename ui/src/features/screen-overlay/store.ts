import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import { getScreenOverlayApp } from './registry'
import type {
  ScreenOverlayBeforeClose,
  ScreenOverlayCloseReason,
  ScreenOverlayInputMode,
  ScreenOverlayInstance,
  ScreenOverlayInterruptHandler,
  ScreenOverlayInterruptReason,
  ScreenOverlayOpenOptions,
} from './types'

const PREFS_KEY = 'sealchat_screen_overlay_prefs_v1'
const TRAY_KEY = 'sealchat_screen_overlay_tray_position_v1'
type TrayPosition = { x: number; y: number }

export function readTrayPosition(): TrayPosition | undefined {
  try {
    const point = JSON.parse(localStorage.getItem(TRAY_KEY) || 'null')
    if (Number.isFinite(point?.x) && Number.isFinite(point?.y)) return { x: point.x, y: point.y }
  } catch {
    // Fall back to the top centre when storage is unavailable or corrupt.
  }
}

export function saveTrayPosition(point?: TrayPosition) {
  try {
    if (point) localStorage.setItem(TRAY_KEY, JSON.stringify(point))
    else localStorage.removeItem(TRAY_KEY)
  } catch {
    // Dragging still works for this session.
  }
}

export const SCREEN_OVERLAY_MIN_OPACITY = 0.15

interface ScreenOverlayPrefs {
  [appId: string]: { opacity?: number } | undefined
}

const clampOpacity = (value: number) => {
  if (!Number.isFinite(value)) return 1
  return Math.min(1, Math.max(SCREEN_OVERLAY_MIN_OPACITY, Math.round(value * 100) / 100))
}

const readPrefs = (): ScreenOverlayPrefs => {
  try {
    const parsed = JSON.parse(localStorage.getItem(PREFS_KEY) || '{}')
    return parsed && typeof parsed === 'object' && !Array.isArray(parsed) ? parsed : {}
  } catch {
    return {}
  }
}

const writePrefs = (prefs: ScreenOverlayPrefs) => {
  try {
    localStorage.setItem(PREFS_KEY, JSON.stringify(prefs))
  } catch {
    // Preferences are optional; storage may be full or disabled.
  }
}

/**
 * Coordinates screen overlay layers: which apps are open, their visibility,
 * content opacity, and which single layer currently owns pointer input.
 */
export const useScreenOverlayStore = defineStore('screenOverlay', () => {
  const instances = ref<Record<string, ScreenOverlayInstance>>({})
  const prefs = ref<ScreenOverlayPrefs>(readPrefs())
  const beforeClose = new Map<string, Set<ScreenOverlayBeforeClose>>()
  const interrupts = new Map<string, Set<ScreenOverlayInterruptHandler>>()
  const closing = new Map<string, Promise<void>>()
  const reopen = new Map<string, ScreenOverlayOpenOptions>()

  const list = computed(() => Object.values(instances.value))
  const hasInstances = computed(() => list.value.length > 0)
  const inputOwner = computed(() => list.value.find(item => item.visible && item.input === 'interactive')?.appId || '')

  const isOpen = (appId: string) => !!instances.value[appId] && !closing.has(appId)

  const releaseOthers = (appId: string) => {
    for (const item of list.value) {
      if (item.appId !== appId && item.input === 'interactive') item.input = 'passthrough'
    }
  }

  const open = (appId: string, options: ScreenOverlayOpenOptions = {}): boolean => {
    if (!getScreenOverlayApp(appId)) return false
    // Reopening while a close is still flushing: open a fresh instance afterwards.
    const pendingClose = closing.get(appId)
    if (pendingClose) {
      reopen.set(appId, options)
      return true
    }
    const input = options.input || 'passthrough'
    const visible = options.visible ?? true
    const existing = instances.value[appId]
    if (existing) {
      if (options.visible !== undefined) existing.visible = visible
      if (options.input) existing.input = existing.visible ? input : 'passthrough'
    } else {
      instances.value[appId] = {
        appId,
        visible,
        input: visible ? input : 'passthrough',
        opacity: clampOpacity(prefs.value[appId]?.opacity ?? 1),
        openedAt: Date.now(),
      }
    }
    if (instances.value[appId].input === 'interactive') releaseOthers(appId)
    return true
  }

  const setInput = (appId: string, mode: ScreenOverlayInputMode) => {
    const item = instances.value[appId]
    if (!item) return
    if (mode === 'interactive') {
      item.visible = true
      releaseOthers(appId)
    }
    item.input = mode
  }

  const releaseInput = (appId?: string) => {
    for (const item of list.value) {
      if ((!appId || item.appId === appId) && item.input === 'interactive') item.input = 'passthrough'
    }
  }

  const setVisible = (appId: string, visible: boolean) => {
    const item = instances.value[appId]
    if (!item) return
    item.visible = visible
    if (!visible) item.input = 'passthrough'
  }

  const setOpacity = (appId: string, opacity: number) => {
    const value = clampOpacity(opacity)
    const item = instances.value[appId]
    if (item) item.opacity = value
    prefs.value = { ...prefs.value, [appId]: { ...(prefs.value[appId] || {}), opacity: value } }
    writePrefs(prefs.value)
  }

  const addHandler = <T>(map: Map<string, Set<T>>, appId: string, handler: T) => {
    let set = map.get(appId)
    if (!set) {
      set = new Set()
      map.set(appId, set)
    }
    set.add(handler)
    return () => {
      set!.delete(handler)
    }
  }

  const onBeforeClose = (appId: string, handler: ScreenOverlayBeforeClose) => addHandler(beforeClose, appId, handler)
  const onInterrupt = (appId: string, handler: ScreenOverlayInterruptHandler) => addHandler(interrupts, appId, handler)

  const interrupt = (reason: ScreenOverlayInterruptReason) => {
    for (const item of list.value) {
      for (const handler of [...(interrupts.get(item.appId) || [])]) {
        try {
          handler(reason)
        } catch (error) {
          console.warn('screen overlay interrupt handler failed', error)
        }
      }
    }
  }

  /** Close one layer; before-close handlers (flushes) run first and cannot veto. */
  const close = (appId: string, reason: ScreenOverlayCloseReason = 'user'): Promise<void> => {
    reopen.delete(appId)
    if (!instances.value[appId]) return Promise.resolve()
    const pending = closing.get(appId)
    if (pending) return pending
    const task = (async () => {
      const item = instances.value[appId]
      if (item) {
        item.input = 'passthrough'
        item.visible = false
      }
      for (const handler of [...(beforeClose.get(appId) || [])]) {
        try {
          await handler(reason)
        } catch (error) {
          console.warn('screen overlay before-close handler failed', error)
        }
      }
      delete instances.value[appId]
    })().finally(() => {
      closing.delete(appId)
      const options = reopen.get(appId)
      reopen.delete(appId)
      if (options) open(appId, options)
    })
    closing.set(appId, task)
    return task
  }

  const closeWhere = async (predicate: (appId: string) => boolean, reason: ScreenOverlayCloseReason) => {
    await Promise.all(list.value.filter(item => predicate(item.appId)).map(item => close(item.appId, reason)))
  }

  return {
    instances,
    list,
    hasInstances,
    inputOwner,
    isOpen,
    open,
    close,
    closeWhere,
    setInput,
    releaseInput,
    setVisible,
    setOpacity,
    onBeforeClose,
    onInterrupt,
    interrupt,
  }
})
