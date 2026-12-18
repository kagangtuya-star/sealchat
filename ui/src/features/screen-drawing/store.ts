import { computed, markRaw, ref, shallowRef, triggerRef } from 'vue'
import { defineStore } from 'pinia'
import { useUserStore } from '@/stores/user'
import { useScreenOverlayStore } from '@/features/screen-overlay/store'
import { describeScreenBoardError, fetchScreenBoard, postScreenBoardOperation, getDraft, listDrafts, writeDraft } from './api'
import { frameForViewport } from './screenFrame'
import { ScreenBoardSync, type ScreenBoardSyncStatus, type ScreenBoardTransportError } from './screenBoardSync'
import {
  SCREEN_DRAWING_APP_ID,
  type ScreenBoardEventPayload,
  type ScreenBoardFrame,
  type ScreenBoardOperation,
  type ScreenBoardPresentation,
  type ScreenBoardResponse,
  type ScreenDraft,
  type ScreenBoardDocument,
} from './types'

const DISMISS_KEY = 'sealchat_screen_draw_dismissed_v1'
const PREFS_KEY = 'sealchat_screen_draw_prefs_v1'

export type ScreenDrawingToolbarDock = 'top' | 'bottom'

export interface ScreenDrawingPrefs {
  tool: string
  color: string
  size: string
  geo: string
  dock: ScreenDrawingToolbarDock
  halo: boolean
  collapsed?: boolean
  inspector?: boolean
  folded?: boolean
  barPosition?: { x: number; y: number }
  inspectorPosition?: { x: number; y: number }
}

const DEFAULT_PREFS: ScreenDrawingPrefs = { tool: 'draw', color: 'red', size: 'm', geo: 'rectangle', dock: 'bottom', halo: true }

const readJSON = <T>(storage: Storage | undefined, key: string, fallback: T): T => {
  try {
    const raw = storage?.getItem(key)
    if (!raw) return fallback
    const parsed = JSON.parse(raw)
    return parsed && typeof parsed === 'object' && !Array.isArray(parsed) ? { ...fallback, ...parsed } : fallback
  } catch {
    return fallback
  }
}

const writeJSON = (storage: Storage | undefined, key: string, value: unknown) => {
  try {
    storage?.setItem(key, JSON.stringify(value))
  } catch {
    // Local preferences are best effort.
  }
}

const safeSession = () => (typeof sessionStorage === 'undefined' ? undefined : sessionStorage)
const safeLocal = () => (typeof localStorage === 'undefined' ? undefined : localStorage)

const inactive = (): ScreenBoardPresentation => ({ active: false, membersCanDraw: true })

/**
 * World-level state of the shared screen board: presentation, permissions and
 * local entry state. The realtime document sync (ScreenBoardSync) only exists
 * while the overlay app is mounted.
 */
export const useScreenDrawingStore = defineStore('screenDrawing', () => {
  const worldId = ref('')
  const available = ref(false)
  const canManage = ref(false)
  const canContribute = ref(false)
  const revision = ref(-1)
  const presentation = ref<ScreenBoardPresentation>(inactive())
  const frame = ref<ScreenBoardFrame>({ width: 1600, height: 900 })
  const syncStatus = ref<ScreenBoardSyncStatus>('loading')
  const syncMessage = ref('')
  const notice = ref('')
  const busy = ref(false)
  const prefs = ref<ScreenDrawingPrefs>(readJSON(safeLocal(), PREFS_KEY, DEFAULT_PREFS))
  const sync = shallowRef<ScreenBoardSync | null>(null)
  const draft = shallowRef<ScreenDraft | null>(null)
  const library = shallowRef<ScreenDraft[]>([])
  const sessionKey = ref(0)
  const updateDraft = (saved: ScreenDraft) => {
    if (draft.value?.id !== saved.id) return
    Object.assign(draft.value, saved)
    triggerRef(draft)
  }
  let saveSurface: (() => Promise<boolean>) | undefined
  const bindSave = (fn: () => Promise<boolean>) => {
    saveSurface = fn
    return () => { if (saveSurface === fn) saveSurface = undefined }
  }
  let summaryToken = 0
  let generation = 0

  const active = computed(() => presentation.value.active)
  const canDraw = computed(() => draft.value
    ? (draft.value.scope === 'shared' ? canManage.value : canContribute.value)
    : active.value && (syncStatus.value !== 'error' || !!sync.value?.isLoaded) &&
      (canManage.value || (canContribute.value && presentation.value.membersCanDraw)))
  const isPresenter = computed(() => !!presentation.value.presenterId && presentation.value.presenterId === useUserStore().info.id)
  const overlayOpen = computed(() => useScreenOverlayStore().isOpen(SCREEN_DRAWING_APP_ID))

  const dismissKey = () => `${worldId.value}:${presentation.value.startedAt || 0}`
  const isDismissed = () => {
    const map = readJSON<Record<string, string>>(safeSession(), DISMISS_KEY, {})
    return map[worldId.value] === dismissKey()
  }
  const setDismissed = (dismissed: boolean) => {
    const map = readJSON<Record<string, string>>(safeSession(), DISMISS_KEY, {})
    if (dismissed) map[worldId.value] = dismissKey()
    else delete map[worldId.value]
    writeJSON(safeSession(), DISMISS_KEY, map)
  }

  const setPrefs = (patch: Partial<ScreenDrawingPrefs>) => {
    prefs.value = { ...prefs.value, ...patch }
    writeJSON(safeLocal(), PREFS_KEY, prefs.value)
  }

  const applyMeta = (meta: { revision?: number; presentation?: ScreenBoardPresentation; frame?: ScreenBoardFrame; canManage?: boolean; canContribute?: boolean }) => {
    if (typeof meta.revision === 'number') revision.value = meta.revision
    if (meta.presentation) presentation.value = { ...meta.presentation }
    if (meta.frame) frame.value = { ...meta.frame }
    if (typeof meta.canManage === 'boolean') canManage.value = meta.canManage
    if (typeof meta.canContribute === 'boolean') canContribute.value = meta.canContribute
  }

  const applyResponse = (response: ScreenBoardResponse) => {
    available.value = true
    applyMeta(response)
  }

  /** Open or close the overlay to follow the presentation. Never grabs input. */
  const evaluate = () => {
    if (draft.value && canDraw.value) return
    if (draft.value) {
      draft.value = null
      library.value = []
      sessionKey.value++
    }
    const overlay = useScreenOverlayStore()
    const open = overlay.isOpen(SCREEN_DRAWING_APP_ID)
    if (!active.value) {
      void overlay.close(SCREEN_DRAWING_APP_ID, 'app')
      return
    }
    if (!open && !isDismissed()) overlay.open(SCREEN_DRAWING_APP_ID, { input: 'passthrough' })
  }

  const reset = (nextWorldId: string) => {
    summaryToken += 1
    generation += 1
    sync.value?.detach()
    sync.value = null
    draft.value = null
    library.value = []
    saveSurface = undefined
    busy.value = false
    syncStatus.value = 'loading'
    syncMessage.value = ''
    worldId.value = nextWorldId
    available.value = false
    canManage.value = false
    canContribute.value = false
    revision.value = -1
    presentation.value = inactive()
    notice.value = ''
  }

  const refreshSummary = async () => {
    const id = worldId.value
    if (!id) return
    const token = ++summaryToken
    try {
      const response = await fetchScreenBoard(id, true)
      if (token !== summaryToken || id !== worldId.value || response.worldId !== id) return
      // A mounted sync owns revision and presentation; only take permissions.
      if (sync.value) {
        canManage.value = !!response.canManage
        canContribute.value = !!response.canContribute
        available.value = true
        void sync.value.resync().catch(() => undefined)
        return
      }
      if (response.revision < revision.value) {
        available.value = true
        canManage.value = response.canManage
        canContribute.value = response.canContribute
      } else applyResponse(response)
      evaluate()
    } catch (error) {
      if (token !== summaryToken) return
      const described = describeScreenBoardError(error)
      // 403/404: not a member (observer, guest) — the feature is unavailable here.
      if (described.status === 403 || described.status === 404) {
        reset(id)
        evaluate()
      }
    }
  }

  const setWorld = (nextWorldId: string, force = false) => {
    const id = String(nextWorldId || '').trim()
    if (id === worldId.value && !force) return
    if (force) sync.value?.dispose()
    reset(id)
    evaluate()
    if (id) void refreshSummary()
  }

  const handleEvent = (payload: ScreenBoardEventPayload | undefined) => {
    if (!payload || !payload.worldId || payload.worldId !== worldId.value) return
    const wasActive = active.value
    const previousStart = presentation.value.startedAt
    if (sync.value && sync.value.worldId === payload.worldId) {
      sync.value.handleEvent(payload)
    } else if (payload.revision > revision.value) {
      applyMeta({ revision: payload.revision, presentation: payload.presentation, frame: payload.frame })
    }
    if (!draft.value && payload.operation?.type === 'presentation.update' && payload.updatedBy !== useUserStore().info.id) {
      notice.value = payload.presentation.membersCanDraw ? '主持人已允许成员绘制' : '主持人已暂停成员绘制'
    }
    if (active.value && (!wasActive || previousStart !== presentation.value.startedAt)) setDismissed(false)
    evaluate()
  }

  // ---- sync lifecycle (owned by the mounted overlay app) ----------------------
  const createSync = (beforeRemote?: () => void, onReset?: () => void) => {
    sync.value?.dispose()
    const user = useUserStore()
    syncStatus.value = 'loading'
    const instance = markRaw(new ScreenBoardSync({
      worldId: worldId.value,
      beforeRemote,
      onReset,
      userId: user.info.id,
      transport: {
        get: id => fetchScreenBoard(id, false),
        post: (id, body) => {
          if (user.info.id !== instance.userId) return Promise.reject(new Error('用户已切换'))
          return postScreenBoardOperation(id, body)
        },
      },
      describeError: describeScreenBoardError,
      onMeta: meta => {
        if (sync.value !== instance) return
        const wasActive = active.value
        applyMeta(meta)
        if (wasActive !== active.value) evaluate()
      },
      onStatus: (status, message) => {
        if (sync.value !== instance) return
        syncStatus.value = status
        syncMessage.value = message || ''
      },
      onRejected: (error: ScreenBoardTransportError) => {
        if (sync.value !== instance) return
        notice.value = error.code === 'inactive' ? '屏幕共享已结束，未保存的笔迹已撤回' : `操作未保存：${error.message}`
      },
    }))
    sync.value = instance
    return instance
  }

  const disposeSync = (instance: ScreenBoardSync) => {
    instance.dispose()
    if (sync.value === instance) sync.value = null
  }

  // ---- control operations -----------------------------------------------------
  const flushCurrent = async () => {
    if (saveSurface && !await saveSurface()) return false
    const current = sync.value
    if (!current) return true
    const saved = await current.flush()
    if (current !== sync.value) return false
    if (!saved) notice.value = '笔迹尚未保存，操作已暂停，请检查连接后重试'
    return saved
  }

  const sendControl = async (operation: Omit<ScreenBoardOperation, 'id' | 'baseRevision'>): Promise<boolean> => {
    const id = worldId.value
    const session = generation
    const baseRevision = revision.value
    if (!id || busy.value || baseRevision < 0) return false
    busy.value = true
    try {
      if (!await flushCurrent() || generation !== session) return false
      const result = await postScreenBoardOperation(id, {
        clientId: sync.value?.clientId || 'screen-control',
        operation: { ...operation, baseRevision, id: `control:${Date.now().toString(36)}:${Math.random().toString(36).slice(2, 8)}` },
      })
      if (generation !== session) return false
      if (result.revision > revision.value) await refreshSummary()
      return generation === session
    } catch (error) {
      if (generation !== session) return false
      notice.value = describeScreenBoardError(error).message
      void refreshSummary()
      return false
    } finally {
      if (generation === session) busy.value = false
    }
  }

  const enter = (next: ScreenDraft | null) => {
    sync.value?.dispose()
    sync.value = null
    draft.value = next
    syncStatus.value = next ? 'synced' : 'loading'
    syncMessage.value = ''
    sessionKey.value++
    setDismissed(false)
    useScreenOverlayStore().open(SCREEN_DRAWING_APP_ID, { input: canDraw.value ? 'interactive' : 'passthrough', visible: true })
  }

  const startPresentation = async (source?: ScreenDraft) => {
    if (!canManage.value) return false
    const session = generation
    const viewport = typeof window === 'undefined' ? { w: 16, h: 9 } : { w: window.innerWidth, h: window.innerHeight }
    if (source && (!await flushCurrent() || session !== generation)) return false
    const ok = await sendControl({ type: 'presentation.start', frame: source?.document?.frame ?? frameForViewport(viewport.w, viewport.h),
      sourceId: source?.id, sourceRevision: source?.revision, membersCanDraw: presentation.value.membersCanDraw })
    if (!ok || session !== generation || !active.value || !canManage.value) return false
    enter(null)
    return true
  }

  const endPresentation = () => sendControl({ type: 'presentation.end' })
  const clearAll = () => sendControl({ type: 'board.clear' })
  const setMembersCanDraw = (value: boolean) => sendControl({ type: 'presentation.update', membersCanDraw: value })

  /** Rejoin locally (after a local exit) or bring a hidden board back. */
  const openLocal = (draw = canDraw.value) => {
    if (!active.value) return false
    setDismissed(false)
    useScreenOverlayStore().open(SCREEN_DRAWING_APP_ID, { visible: true, input: draw && canDraw.value ? 'interactive' : 'passthrough' })
    return true
  }

  /** Leave the shared board on this device only; a new presentation reopens it. */
  const exitLocal = async () => {
    const session = generation
    const overlay = useScreenOverlayStore()
    overlay.releaseInput(SCREEN_DRAWING_APP_ID)
    if (!await flushCurrent() || session !== generation) return
    setDismissed(true)
    await overlay.close(SCREEN_DRAWING_APP_ID, 'user')
    if (session === generation) draft.value = null
  }

  const reloadLibrary = async () => {
    const session = generation
    const items = await listDrafts(worldId.value)
    if (generation === session) library.value = items
    return items
  }

  const switchBoard = async (target: 'personal' | 'shared' | 'recent' | 'live' | ScreenDraft, copy?: ScreenBoardDocument, name?: string) => {
    if (busy.value || !worldId.value) return
    const session = generation
    const world = worldId.value
    busy.value = true
    try {
      const recover = copy && draft.value && syncStatus.value === 'error'
      if ((!recover && !await flushCurrent()) || session !== generation) return
      if (target === 'live') {
        if (active.value) enter(null)
        return
      }
      if (target === 'recent') {
        const items = await reloadLibrary()
        if (session !== generation) return
        target = items.find(item => item.scope === 'personal') ?? 'personal'
      }
      let item: ScreenDraft
      if (typeof target === 'object') {
        item = await getDraft(world, target.id)
      } else {
        const document = copy ?? { version: 1, owners: {}, quickdraw: null, presentation: inactive(),
          frame: { ...frameForViewport(window.innerWidth, window.innerHeight), contain: target === 'shared' } }
        const saved = await writeDraft(world, { id: '', name: name || (target === 'personal' ? '个人画板' : '世界原稿'),
          scope: target, revision: 0, updatedAt: 0, document })
        item = { ...saved, document }
      }
      if (session === generation && item.document) enter(item)
    } catch (err) {
      if (session === generation) notice.value = describeScreenBoardError(err).message
    } finally {
      if (session === generation) busy.value = false
    }
  }

  /** The chat action ribbon entry. */
  const toggleFromRibbon = async () => {
    const overlay = useScreenOverlayStore()
    const state = overlay.instances[SCREEN_DRAWING_APP_ID]
    if (!state) {
      if (active.value) openLocal(true)
      else if (canContribute.value) await switchBoard('recent')
      return
    }
    if (!state.visible) {
      overlay.setVisible(SCREEN_DRAWING_APP_ID, true)
      return
    }
    if (state.input === 'interactive') overlay.setInput(SCREEN_DRAWING_APP_ID, 'passthrough')
    else if (canDraw.value) overlay.setInput(SCREEN_DRAWING_APP_ID, 'interactive')
  }

  const ribbonDisabledReason = computed(() => {
    if (!available.value) return '当前身份无法使用屏幕画板'
    if (!active.value && !canContribute.value) return '主持人开始共享后可用'
    return ''
  })

  const ribbonLabel = computed(() => {
    if (busy.value && !overlayOpen.value) return '正在打开画板'
    return '屏幕画板'
  })

  const clearNotice = () => {
    notice.value = ''
  }

  return {
    draft, library, sessionKey, switchBoard, bindSave, reloadLibrary, flushCurrent, updateDraft,
    worldId,
    available,
    canManage,
    canContribute,
    revision,
    presentation,
    frame,
    syncStatus,
    syncMessage,
    notice,
    busy,
    prefs,
    sync,
    active,
    canDraw,
    isPresenter,
    overlayOpen,
    ribbonDisabledReason,
    ribbonLabel,
    setPrefs,
    setWorld,
    refreshSummary,
    handleEvent,
    evaluate,
    createSync,
    disposeSync,
    startPresentation,
    endPresentation,
    clearAll,
    setMembersCanDraw,
    openLocal,
    exitLocal,
    toggleFromRibbon,
    clearNotice,
  }
})
