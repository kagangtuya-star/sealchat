<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { COLOR_IDS, newId, type ColorId, type Diff, type DiffSource, type GeoId, type SizeId, type ShapeRecord, type Snapshot, type ToolId } from '@quickdrawjs/core'
import '@quickdrawjs/core/quickdraw.css'
import { QuickdrawAdapter, QUICKDRAW_ENGINE_VERSION } from '@/components/quickdraw/quickdraw-adapter'
import { QuickdrawDiffBatcher } from '@/components/quickdraw/quickdrawDiffBatcher'
import { SCREEN_OVERLAY_MIN_OPACITY } from '@/features/screen-overlay/store'
import type { ScreenOverlayAppContext } from '@/features/screen-overlay/types'
import { useUserStore } from '@/stores/user'
import ScreenDrawingToolbar, { type ScreenDrawingToolKey } from './ScreenDrawingToolbar.vue'
import { SCREEN_DRAWING_PALETTE } from './palette'
import { draftSave } from './draftSave'
import { screenImages } from './screenImages'
import ScreenInspector from './ScreenInspector.vue'
import { screenSurface, sameCamera } from './screenFrame'
import type { ScreenBoardSync } from './screenBoardSync'
import { useScreenDrawingStore, type ScreenDrawingToolbarDock } from './store'
import type { ScreenBoardDiff, ScreenBoardRecord, ScreenBoardDocument } from './types'

const props = defineProps<{ overlay: ScreenOverlayAppContext }>()

const store = useScreenDrawingStore()
const draft = store.draft
const session = store.sessionKey
const world = store.worldId
const user = useUserStore()
const account = user.info.id
const current = () => user.info.id === account && store.sessionKey === session && store.worldId === world && !!adapter
const draftFrame = ref(draft?.document?.frame)
const frame = computed(() => draftFrame.value ?? store.frame)
const imageInput = ref<HTMLInputElement>()
const uploading = ref(false)
const imageError = ref(false)
const lockImages = ref(true)
const editable = (id: string) => (sync?.canEdit(id) ?? !!draft) &&
  !(lockImages.value && adapter?.store.get(id)?.typeName === 'shape' && (adapter.store.get(id) as ShapeRecord).type === 'image')
const images = screenImages(world, draft?.id ?? 'screen', () => adapter?.editor.requestRender(), msg => {
  if (current()) {
    imageError.value = true
    store.notice = msg
  }
})
const editorRef = shallowRef<QuickdrawAdapter['editor']>()
const rootRef = ref<HTMLElement | null>(null)
const canvasRef = ref<HTMLElement | null>(null)
const viewport = ref({ width: window.innerWidth, height: window.innerHeight })
const history = ref({ undo: 0, redo: 0 })

const TOOL_KEYS: ScreenDrawingToolKey[] = ['select', 'draw', 'highlight', 'arrow', 'line', 'rectangle', 'ellipse', 'text', 'eraser', 'note', 'laser']
const SIZE_IDS: SizeId[] = ['s', 'm', 'l', 'xl']
const initialTool = TOOL_KEYS.includes(store.prefs.tool as ScreenDrawingToolKey) ? store.prefs.tool as ScreenDrawingToolKey : 'draw'
const tool = ref<ScreenDrawingToolKey>(initialTool)
const color = ref<ColorId>(COLOR_IDS.includes(store.prefs.color as ColorId) ? store.prefs.color as ColorId : 'red')
const size = ref<SizeId>(SIZE_IDS.includes(store.prefs.size as SizeId) ? store.prefs.size as SizeId : 'm')

const state = computed(() => props.overlay.state)
const interactive = computed(() => state.value?.input === 'interactive')
const drawing = computed(() => interactive.value && store.canDraw && !store.busy && store.syncStatus !== 'loading')
const fit = computed(() => screenSurface(frame.value, viewport.value.width, viewport.value.height))

let adapter: QuickdrawAdapter | null = null
let sync: ScreenBoardSync | null = null
let batcher: QuickdrawDiffBatcher | null = null
const cleanups: Array<() => void> = []
function snapshot(): ScreenBoardDocument {
  const records = adapter!.getSnapshot().document.store
  const used = new Set(Object.values(records).flatMap(r => r.typeName === 'shape' && r.type === 'image' ? [r.props.assetId] : []))
  for (const [id, record] of Object.entries(records)) if (record.typeName === 'asset' && !used.has(id)) delete records[id]
  return { version: 1, frame: { ...frame.value }, owners: {}, presentation: { active: false, membersCanDraw: true },
    quickdraw: { engineVersion: QUICKDRAW_ENGINE_VERSION, snapshot: { document: { store: records as unknown as Record<string, ScreenBoardRecord> } } } }
}
const save = draft && draftSave(world, draft, snapshot, (status, message) => {
  if (!current()) return
  store.syncStatus = status
  store.syncMessage = message || ''
  if (message) store.notice = message
}, () => account === user.info.id && !!adapter)
function toggleFit() {
  if (!draftFrame.value) return
  draftFrame.value.contain = !draftFrame.value.contain
  save?.change()
}

// ---- engine <-> sync ------------------------------------------------------
const invert = (diff: ScreenBoardDiff): ScreenBoardDiff => {
  const out: ScreenBoardDiff = { added: {}, updated: {}, removed: {} }
  for (const [id, record] of Object.entries(diff.added)) out.removed[id] = record
  for (const [id, [from, to]] of Object.entries(diff.updated)) out.updated[id] = [to, from]
  for (const [id, record] of Object.entries(diff.removed)) out.added[id] = record
  return out
}

/** Split a local diff into the part this user may change and the rest. */
const partitionByPermission = (diff: ScreenBoardDiff) => {
  const allowed: ScreenBoardDiff = { added: {}, updated: {}, removed: {} }
  const denied: ScreenBoardDiff = { added: {}, updated: {}, removed: {} }
  const permit = (id: string) => !!sync && sync.canEdit(id)
  for (const [id, record] of Object.entries(diff.added)) (permit(id) ? allowed : denied).added[id] = record
  for (const [id, pair] of Object.entries(diff.updated)) (permit(id) ? allowed : denied).updated[id] = pair
  for (const [id, record] of Object.entries(diff.removed)) (permit(id) ? allowed : denied).removed[id] = record
  return { allowed, denied }
}

const isEmpty = (diff: ScreenBoardDiff) => !Object.keys(diff.added).length && !Object.keys(diff.updated).length && !Object.keys(diff.removed).length

const handleUserDiff = (raw: Diff, source: DiffSource) => {
  if (source !== 'user' || !adapter) return
  const diff = raw as unknown as ScreenBoardDiff
  if (!store.canDraw) {
    adapter.applyDiff(invert(diff) as unknown as Diff)
    return
  }
  if (save) return save.change()
  const { allowed, denied } = partitionByPermission(diff)
  // Engine-level shortcuts (select all, ...) can reach records owned by others;
  // the server would refuse them, so they are restored right away.
  if (!isEmpty(denied)) adapter.applyDiff(invert(denied) as unknown as Diff)
  if (!isEmpty(allowed)) batcher?.push(allowed as unknown as Diff)
}

// ---- camera lock ------------------------------------------------------------
const applyCamera = () => {
  const editor = adapter?.editor
  if (!editor) return
  const target = fit.value.camera
  if (!sameCamera(editor.camera, target)) editor.setCamera(target)
}

watch(fit, applyCamera)

// ---- tools --------------------------------------------------------------------
const applyTool = (key: ScreenDrawingToolKey) => {
  const editor = adapter?.editor
  if (!editor) return
  if (key === 'rectangle' || key === 'ellipse') {
    editor.setGeoKind(key as GeoId)
    editor.setTool('geo')
  } else {
    editor.setTool(key as ToolId)
  }
}

const setTool = (key: ScreenDrawingToolKey) => {
  tool.value = key
  store.setPrefs({ tool: key })
  applyTool(key)
}

const setColor = (value: ColorId) => {
  color.value = value
  store.setPrefs({ color: value })
  adapter?.editor.setStyle('color', value)
}

const setSize = (value: SizeId) => {
  size.value = value
  store.setPrefs({ size: value })
  adapter?.editor.setStyle('size', value)
}

const syncToolFromEditor = () => {
  const editor = adapter?.editor
  if (!editor) return
  const next: ScreenDrawingToolKey | null = editor.tool === 'geo'
    ? (editor.geoKind === 'ellipse' ? 'ellipse' : 'rectangle')
    : (TOOL_KEYS.includes(editor.tool as ScreenDrawingToolKey) ? editor.tool as ScreenDrawingToolKey : null)
  if (next) tool.value = next
  else applyTool(tool.value)
}

const syncStylesFromEditor = () => {
  const editor = adapter?.editor
  if (!editor) return
  if (COLOR_IDS.includes(editor.styles.color)) color.value = editor.styles.color
  if (SIZE_IDS.includes(editor.styles.size)) size.value = editor.styles.size
}

// ---- modes ----------------------------------------------------------------------
const setDrawing = (next: boolean) => {
  if (next && !store.canDraw) return
  props.overlay.setInput(next ? 'interactive' : 'passthrough')
}

const focusCanvas = () => {
  const editor = adapter?.editor
  if (editor && drawing.value) editor.container.focus({ preventScroll: true })
}

watch(drawing, (now) => {
  const editor = adapter?.editor
  if (!editor) return
  batcher?.flush()
  editor.setReadonly(!now)
  if (now) {
    applyTool(tool.value)
    void nextTick(focusCanvas)
  } else {
    editor.setSelection([])
  }
})

// Losing draw permission (presentation update) drops back to view mode.
watch(() => store.canDraw, (can) => {
  if (!can && interactive.value) props.overlay.setInput('passthrough')
})
watch(() => store.syncStatus, status => {
  if (!draft && status === 'error' && !sync?.isLoaded) setDrawing(false)
})

// ---- input guards (capture phase, before Quickdraw's own listeners) -------------
const isTextTarget = (target: EventTarget | null) => {
  const element = target as HTMLElement | null
  return !!element && (element.tagName === 'TEXTAREA' || element.tagName === 'INPUT' || element.isContentEditable)
}

const scrollableUnder = (x: number, y: number, dx: number, dy: number): Element | null => {
  const overlayRoot = props.overlay.portalTarget()
  const canScroll = (element: Element) => {
    if (!(element instanceof HTMLElement)) return false
    const style = getComputedStyle(element)
    const vertical = dy !== 0 && /(auto|scroll|overlay)/.test(style.overflowY) && element.scrollHeight > element.clientHeight + 1
    const horizontal = dx !== 0 && /(auto|scroll|overlay)/.test(style.overflowX) && element.scrollWidth > element.clientWidth + 1
    return vertical || horizontal
  }
  for (const element of document.elementsFromPoint(x, y)) {
    if (overlayRoot && overlayRoot.contains(element)) continue
    for (let node: Element | null = element; node; node = node.parentElement) {
      if (canScroll(node)) return node
    }
    break
  }
  return document.scrollingElement
}

/** The board never pans or zooms; wheel input scrolls the page underneath. */
const handleWheel = (event: WheelEvent) => {
  event.preventDefault()
  event.stopPropagation()
  if (event.ctrlKey || event.metaKey) return
  const target = scrollableUnder(event.clientX, event.clientY, event.deltaX, event.deltaY)
  if (!target) return
  const unit = event.deltaMode === 1 ? 16 : event.deltaMode === 2 ? target.clientHeight : 1
  target.scrollBy({ left: event.deltaX * unit, top: event.deltaY * unit })
}

const activeTouches = new Set<number>()
const handlePointerDown = (event: PointerEvent) => {
  // Middle-button pan and two-finger pinch would move the shared camera.
  if (event.button === 1) {
    event.preventDefault()
    event.stopPropagation()
    return
  }
  if (event.pointerType === 'touch') {
    if (activeTouches.size > 0) {
      event.stopPropagation()
      return
    }
    activeTouches.add(event.pointerId)
  }
}
const handlePointerEnd = (event: PointerEvent) => {
  activeTouches.delete(event.pointerId)
}

const BLOCKED_KEYS = new Set(['h'])
const handleKeydown = (event: KeyboardEvent) => {
  if (isTextTarget(event.target) || event.isComposing) return
  const key = event.key.toLowerCase()
  const meta = event.ctrlKey || event.metaKey
  if (key === 'escape') {
    if (adapter?.editor.selection.size) return // Quickdraw clears the selection first
    event.preventDefault()
    event.stopPropagation()
    setDrawing(false)
    return
  }
  if (key === ' ') {
    event.preventDefault()
    event.stopPropagation()
    if (!event.repeat) startPeek()
    return
  }
  // Handle native paste ourselves to keep embedded data URLs out of the document.
  if (meta && ['=', '+', '-', '0', 'v'].includes(key)) {
    event.stopPropagation()
    return
  }
  if (meta && event.shiftKey && (key === 'delete' || key === 'backspace')) {
    event.preventDefault()
    event.stopPropagation()
    return
  }
  if (!meta && (BLOCKED_KEYS.has(key) || (event.shiftKey && ['!', '1', '0', ')'].includes(key)))) {
    event.stopPropagation()
  }
}

const handlePaste = (event: ClipboardEvent) => {
  if (isTextTarget(event.target)) return
  event.preventDefault()
  event.stopPropagation()
  const files = Array.from(event.clipboardData?.files ?? [])
  if (files.length) void addImages(files)
  else pasteShapes(event.clipboardData?.getData('text/plain') || '')
}

const handleDrag = (event: DragEvent) => {
  event.preventDefault()
  event.stopPropagation()
  if (event.type !== 'drop' || !adapter) return
  const rect = adapter.editor.container.getBoundingClientRect()
  void addImages(Array.from(event.dataTransfer?.files ?? []), {
    x: (event.clientX - rect.left) * frame.value.width / rect.width,
    y: (event.clientY - rect.top) * frame.value.height / rect.height,
  })
}

async function addImages(files: File[], point?: { x: number; y: number }) {
  if (!adapter || !current() || uploading.value || !store.canDraw || !state.value.visible || store.busy || store.syncStatus === 'loading') return
  if (!drawing.value) setDrawing(true)
  lockImages.value = false
  const epoch = store.presentation.epoch
  const valid = () => current() && store.canDraw && (!!draft || epoch === store.presentation.epoch && store.syncStatus !== 'loading')
  uploading.value = true
  try {
    for (const file of files) {
      if (!valid()) break
      await images.insert(adapter.editor, file, valid, point)
    }
  } catch (error) {
    if (valid()) store.notice = error instanceof Error ? error.message : '图片上传失败'
  } finally {
    uploading.value = false
    if (imageInput.value) imageInput.value.value = ''
    if (valid()) focusCanvas()
  }
}

function pasteShapes(text: string) {
  if (!drawing.value || !adapter) return
  const editor = adapter.editor
  try {
    const data = JSON.parse(text)
    if (data?.quickdraw !== 1 || !Array.isArray(data.shapes)) return
    const shapes: ShapeRecord[] = data.shapes
    if (!shapes.every(s => s?.typeName === 'shape' && s.props && Number.isFinite(s.x) && Number.isFinite(s.y)
      && (s.type !== 'image' || editor.store.asset(s.props.assetId)))) throw new Error()
    const ids: string[] = []
    let z = editor.store.maxZ()
    editor.store.transact(() => {
      for (const s of shapes) {
        const id = newId()
        ids.push(id)
        editor.store.put({ ...s, id, x: s.x + 16, y: s.y + 16, z: ++z })
      }
    })
    editor.setTool('select')
    editor.setSelection(ids)
  } catch { store.notice = '请粘贴当前画板的对象或图片文件' }
}

async function pasteClipboard() {
  const epoch = store.presentation.epoch
  try {
    const items = await navigator.clipboard.read()
    for (const item of items) {
      const type = item.types.find(t => t.startsWith('image/')) || 'text/plain'
      const blob = await item.getType(type)
      const text = type === 'text/plain' ? await blob.text() : ''
      if (!current() || (!draft && epoch !== store.presentation.epoch)) return
      if (text) pasteShapes(text)
      else await addImages([new File([blob], '画板图片', { type })])
    }
  } catch { if (current()) store.notice = '无法读取剪贴板，请使用系统粘贴' }
}

// Hold Space: look at and click the page underneath, then continue drawing.
let peeking = false
const handlePeekKeyup = (event: KeyboardEvent) => {
  if (event.key === ' ') endPeek(true)
}
const startPeek = () => {
  if (peeking || !drawing.value) return
  peeking = true
  props.overlay.setInput('passthrough')
  window.addEventListener('keyup', handlePeekKeyup, true)
}
function endPeek(resume = false) {
  if (!peeking) return
  peeking = false
  window.removeEventListener('keyup', handlePeekKeyup, true)
  if (resume && props.overlay.state?.visible && store.canDraw && store.sync === sync) {
    props.overlay.setInput('interactive')
    void nextTick(focusCanvas)
  }
}

// Global toggle: Alt+Shift+D (does not need focus on the board).
const handleGlobalKeydown = (event: KeyboardEvent) => {
  if (!event.altKey || !event.shiftKey || event.code !== 'KeyD' || event.ctrlKey || event.metaKey) return
  event.preventDefault()
  if (!state.value?.visible) {
    props.overlay.setVisible(true)
    return
  }
  setDrawing(!drawing.value)
}

// ---- toolbar actions ------------------------------------------------------------
const undo = () => adapter?.store.undo()
const redo = () => adapter?.store.redo()

const clearMine = () => {
  if (!adapter) return
  if (draft) return adapter.store.remove(adapter.store.ids())
  if (!sync) return
  batcher?.flush()
  const ids = sync.ownRecordIds().filter(id => adapter!.store.has(id))
  if (ids.length) adapter.store.remove(ids)
}

const setOpacity = (value: number) => props.overlay.setOpacity(value)
const setHalo = (value: boolean) => store.setPrefs({ halo: value })
const setDock = (value: ScreenDrawingToolbarDock) => store.setPrefs({ dock: value })
const hide = () => props.overlay.setVisible(false)
const retry = () => {
  if (imageError.value) {
    imageError.value = false
    images.clear()
    adapter?.editor.requestRender()
    if (store.syncStatus !== 'error') return
  }
  if (save) return void save.flush()
  void sync?.resync().catch(() => undefined)
}

const applySelectionColor = () => {
  const root = rootRef.value
  if (!root || !adapter) return
  const value = getComputedStyle(root).getPropertyValue('--primary-color').trim()
  adapter.setSelectionColor(value || '#3388de')
}

// ---- lifecycle --------------------------------------------------------------------
onMounted(() => {
  const root = rootRef.value
  const container = canvasRef.value
  if (!root || !container) return

  if (!draft) batcher = new QuickdrawDiffBatcher(diff => sync?.pushLocal(diff as unknown as ScreenBoardDiff), 50)
  sync = draft ? null : store.createSync(() => batcher?.flush(), () => {
    if (!adapter) return
    adapter.editor.setReadonly(true)
    batcher?.cancel()
    imageError.value = false
    images.clear()
    adapter.editor.setSelection([])
    adapter.loadSnapshot({ document: { store: {} } })
    adapter.editor.setReadonly(!drawing.value)
  })
  const ownSync = sync
  adapter = new QuickdrawAdapter(container, {
    transparent: true,
    scaledSurface: true,
    grid: 'none',
    palette: SCREEN_DRAWING_PALETTE,
    resolveImage: images.resolve,
    hitFilter: shape => editable(shape.id),
  })
  const editor = adapter.editor
  editorRef.value = editor
  if (draft?.document?.quickdraw) adapter.loadSnapshot(draft.document.quickdraw.snapshot as unknown as Snapshot)
  cleanups.push(store.bindSave(async () => {
    if (uploading.value) { store.notice = '图片尚在上传'; return false }
    batcher?.flush()
    return save ? save.flush() : true
  }))
  editor.setReadonly(!drawing.value)
  editor.setStyle('color', color.value)
  editor.setStyle('size', size.value)
  applyTool(tool.value)
  applyCamera()
  applySelectionColor()

  cleanups.push(adapter.listenChanges(handleUserDiff, 'user'))
  cleanups.push(adapter.listenHistory(() => {
    history.value = adapter ? adapter.historyDepth() : { undo: 0, redo: 0 }
  }))
  cleanups.push(editor.on('camera', applyCamera))
  cleanups.push(editor.on('tool', syncToolFromEditor))
  cleanups.push(editor.on('styles', syncStylesFromEditor))
  cleanups.push(editor.on('selection', () => {
    const selected = [...editor.selection]
    const allowed = selected.filter(editable)
    if (allowed.length !== selected.length) editor.setSelection(allowed)
  }))

  ownSync?.attach({
    getRecord: id => adapter?.store.get(id) as unknown as ScreenBoardRecord | undefined,
    recordIds: () => adapter?.store.ids() || [],
    applyRemote: diff => adapter?.applyDiff(diff as unknown as Diff),
  })
  void ownSync?.load().catch(() => undefined)

  const resize = new ResizeObserver(() => {
    viewport.value = { width: root.clientWidth || window.innerWidth, height: root.clientHeight || window.innerHeight }
  })
  resize.observe(root)
  cleanups.push(() => resize.disconnect())

  const listen = <K extends keyof HTMLElementEventMap>(type: K, handler: (event: HTMLElementEventMap[K]) => void, options: AddEventListenerOptions) => {
    container.addEventListener(type, handler as EventListener, options)
    cleanups.push(() => container.removeEventListener(type, handler as EventListener, options))
  }
  listen('wheel', handleWheel, { capture: true, passive: false })
  listen('pointerdown', handlePointerDown, { capture: true })
  listen('pointerup', handlePointerEnd, { capture: true })
  listen('pointercancel', handlePointerEnd, { capture: true })
  listen('keydown', handleKeydown, { capture: true })
  listen('paste', handlePaste, { capture: true })
  listen('drop', handleDrag, { capture: true })
  listen('dragover', handleDrag, { capture: true })
  window.addEventListener('keydown', handleGlobalKeydown)
  cleanups.push(() => window.removeEventListener('keydown', handleGlobalKeydown))

  // Theme switches change the selection accent only; ink colours are fixed.
  const themeObserver = new MutationObserver(applySelectionColor)
  themeObserver.observe(document.documentElement, { attributes: true, attributeFilter: ['style', 'class', 'data-theme', 'data-custom-theme'] })
  cleanups.push(() => themeObserver.disconnect())

  cleanups.push(props.overlay.onBeforeClose(async reason => {
    endPeek()
    batcher?.flush()
    if (save && reason !== 'logout' && account === user.info.id) await save.flush()
    else save?.cancel()
    if (ownSync?.hasPendingWork) await ownSync.flush()
  }))
  cleanups.push(props.overlay.onInterrupt(() => {
    endPeek()
    if (interactive.value) setDrawing(false)
    activeTouches.clear()
    batcher?.flush()
    if (current()) void save?.flush()
  }))

  if (drawing.value) void nextTick(focusCanvas)
})

onBeforeUnmount(() => {
  endPeek()
  batcher?.flush()
  for (const cleanup of cleanups.splice(0)) cleanup()
  if (sync) {
    // Anything still unsent gets one last chance; the instance is then dropped.
    const closing = sync
    void closing.flush(1500).finally(() => store.disposeSync(closing))
  }
  batcher?.cancel()
  save?.cancel()
  images.dispose()
  adapter?.destroy()
  adapter = null
  sync = null
  batcher = null
})
</script>

<template>
  <div
    ref="rootRef"
    class="screen-draw"
    :class="{ 'is-drawing': drawing, 'has-halo': store.prefs.halo }"
    data-sc-ui="screen-draw"
    :data-sc-screen-draw-mode="drawing ? 'draw' : 'view'"
  >
    <div v-if="drawing" class="screen-draw__edge" data-sc-ui="screen-draw-frame" aria-hidden="true" />
    <div
      ref="canvasRef"
      class="screen-draw__canvas"
      :style="fit.style"
      data-overlay-content
      :aria-label="drawing ? '屏幕画板（绘制中）' : '屏幕画板'"
      role="img"
    />
    <input ref="imageInput" hidden type="file" multiple accept="image/jpeg,image/png,image/webp,image/gif" @change="addImages(Array.from(imageInput?.files ?? []))" />
    <ScreenInspector v-if="drawing && editorRef && store.prefs.inspector && !store.prefs.collapsed"
      :editor="editorRef" :viewport="viewport" :history="history" :portal="overlay.portalTarget()"
      @color="setColor" @size="setSize" @paste="pasteClipboard" @clear="clearMine" />
    <ScreenDrawingToolbar
      :lock-images="lockImages" @lock-images="lockImages = !lockImages; editorRef?.setSelection([])"
      :snapshot="snapshot" :uploading="uploading" :contain="!!frame.contain"
      @fit="toggleFit" @image="imageInput?.click()"
      :drawing="drawing"
      :can-draw="store.canDraw"
      :can-manage="store.canManage"
      :active="store.active"
      :is-presenter="store.isPresenter"
      :members-can-draw="store.presentation.membersCanDraw"
      :tool="tool"
      :image-error="imageError"
      :can-undo="history.undo > 0"
      :can-redo="history.redo > 0"
      :opacity="state?.opacity ?? 1"
      :min-opacity="SCREEN_OVERLAY_MIN_OPACITY"
      :halo="store.prefs.halo"
      :dock="store.prefs.dock"
      :sync-status="store.syncStatus"
      :sync-message="store.syncMessage"
      :notice="store.notice"
      :busy="store.busy"
      :portal-target="overlay.portalTarget"
      @toggle-draw="setDrawing(!drawing)"
      @set-tool="setTool"
      @undo="undo"
      @redo="redo"
      @hide="hide"
      @exit-local="store.exitLocal()"
      @clear-mine="clearMine"
      @clear-all="store.clearAll()"
      @end-presentation="store.endPresentation()"
      @members-can-draw="store.setMembersCanDraw"
      @set-opacity="setOpacity"
      @set-halo="setHalo"
      @set-dock="setDock"
      @retry="retry"
      @dismiss-notice="store.clearNotice()"
    />
  </div>
</template>

<style scoped>
.screen-draw {
  position: absolute;
  inset: 0;
  pointer-events: none;
}

/* Input follows the overlay layer: passthrough keeps the canvas inert.
   The extra parent selector outranks Quickdraw's `.qd-root` paper colour. */
.screen-draw .screen-draw__canvas {
  position: absolute;
  inset: 0;
  pointer-events: inherit;
  background: transparent;
  outline: none;
  touch-action: none;
}

.screen-draw.is-drawing .screen-draw__canvas {
  pointer-events: auto;
}

/* Thin light + dark halo keeps ink legible on any page, in any theme. */
.screen-draw.has-halo .screen-draw__canvas :deep(canvas) {
  filter: drop-shadow(0 0 1px rgba(255, 255, 255, 0.85)) drop-shadow(0 0 1.5px rgba(0, 0, 0, 0.35));
}

.screen-draw__edge {
  position: absolute;
  inset: 0;
  border: 2px solid color-mix(in srgb, var(--sc-screen-draw-accent, var(--primary-color, #3388de)) 70%, transparent);
  box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--sc-screen-draw-accent, var(--primary-color, #3388de)) 25%, transparent),
    inset 0 0 24px color-mix(in srgb, var(--sc-screen-draw-accent, var(--primary-color, #3388de)) 18%, transparent);
  pointer-events: none;
}

</style>
