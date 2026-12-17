<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { NButton, NCheckbox, NDropdown, NIcon, NInput, NProgress, NTooltip, type DropdownOption } from 'naive-ui'
import { AlertTriangle, ArrowUp, ChevronLeft, ChevronRight, CloudOff, File as FileIcon, Folder, FolderPlus, Movie, Refresh, Search, Upload, X } from '@vicons/tabler'
import { api, urlBase } from '@/stores/_config'
import { useTheaterS3Uploads } from './useTheaterS3Uploads'
import {
  THEATER_S3_OBJECT_DRAG_TYPE,
  encodeTheaterS3DragPayload,
  formatTheaterS3Bytes,
  isTheaterS3StageCompatible,
  theaterS3EntryKey,
  theaterS3ErrorMessage,
  theaterS3LibraryPath,
  theaterS3ParentPath,
  theaterS3PathSegments,
  theaterS3ScopeKey,
  type TheaterS3ImportRequest,
  type TheaterS3ImportTarget,
  type TheaterS3LibraryEntry,
  type TheaterS3LibraryFolder,
  type TheaterS3LibraryItemRef,
  type TheaterS3LibraryListResult,
  type TheaterS3LibraryScope,
  type TheaterS3LibrarySettings,
} from './theater-s3-library'

const props = withDefaults(defineProps<{
  scope: TheaterS3LibraryScope
  settings: TheaterS3LibrarySettings
  canImportToStage?: boolean
  canImportToLibrary?: boolean
  canReplaceSelected?: boolean
  importingKeys?: string[]
  confirmAction?: (title: string, content: string, onPositiveClick: () => void) => void
  /** 选择器模式（如角色外观）：只选取单个舞台兼容文件，不提供导入入口。 */
  pickLabel?: string
  menuClass?: string
}>(), {
  canImportToStage: false,
  canImportToLibrary: false,
  canReplaceSelected: false,
  importingKeys: () => [],
  confirmAction: undefined,
  pickLabel: '',
  menuClass: 'theater-secondary-surface theater-s3-library-menu',
})

const emit = defineEmits<{
  import: [request: TheaterS3ImportRequest]
  pick: [entry: TheaterS3LibraryEntry]
}>()

type Density = 'small' | 'medium' | 'large'
type Tile =
  | { type: 'folder', key: string, folder: TheaterS3LibraryFolder }
  | { type: 'file', key: string, entry: TheaterS3LibraryEntry }

const MOVE_DRAG_TYPE = 'application/x-sealchat-theater-s3-move'
const densityStorageKey = 'sealchat:theater-s3-library-density:v1'
const pageSize = 200
const thumbnailSize = 240
const previewUrlTTL = 50_000
const maxCoverLoads = 3

const readDensity = (): Density => {
  try {
    const value = localStorage.getItem(densityStorageKey)
    return value === 'small' || value === 'large' ? value : 'medium'
  } catch {
    return 'medium'
  }
}

const prefix = ref('')
const folders = ref<TheaterS3LibraryFolder[]>([])
const items = ref<TheaterS3LibraryEntry[]>([])
const nextCursor = ref('')
const loading = ref(false)
const loadingMore = ref(false)
const error = ref('')
const notice = ref('')
const filter = ref('')
const density = ref<Density>(readDensity())
const selected = ref<Set<string>>(new Set())
let selectionAnchor = ''
const editingKey = ref('')
const nameDraft = ref('')
const creatingFolder = ref(false)
const folderDraft = ref('')
const busy = ref(false)
const dropTargetKey = ref<string | null>(null)
const contextMenu = ref<{ x: number, y: number, key: string } | null>(null)
const previewIndex = ref(-1)
const previewUrl = ref('')
const previewError = ref('')
const moveDialog = ref<{ items: TheaterS3LibraryItemRef[], prefix: string, folders: TheaterS3LibraryFolder[], loading: boolean, error: string } | null>(null)
const coverUrls = ref<Record<string, string>>({})
const rootRef = ref<HTMLElement | null>(null)
const viewportRef = ref<HTMLElement | null>(null)
const fileInputRef = ref<HTMLInputElement | null>(null)

let listGeneration = 0
let listController: AbortController | null = null
let moveGeneration = 0
let previewGeneration = 0
const previewUrlCache = new Map<string, { url: string, at: number }>()
const coverQueue: TheaterS3LibraryEntry[] = []
const coverPending = new Set<string>()
let coverLoads = 0
let coverObserver: IntersectionObserver | null = null
let disposed = false

const scopeKey = computed(() => theaterS3ScopeKey(props.scope))
const canWrite = computed(() => props.settings.canWrite)
const canDelete = computed(() => props.settings.canDelete && Boolean(props.confirmAction))
const segments = computed(() => theaterS3PathSegments(prefix.value))
const crumbsRef = ref<HTMLElement | null>(null)
// 路径过长时保持当前目录（末尾）可见。
watch(segments, () => {
  void nextTick(() => {
    const element = crumbsRef.value
    if (element) element.scrollLeft = element.scrollWidth
  })
}, { flush: 'post' })
const importingSet = computed(() => new Set(props.importingKeys))
const resourceBase = (() => {
  const base = urlBase.startsWith('//') ? `${window.location.protocol}${urlBase}` : urlBase
  return base.replace(/\/$/, '')
})()

const matchesFilter = (name: string) => {
  const query = filter.value.trim().toLowerCase()
  return !query || name.toLowerCase().includes(query)
}
const tiles = computed<Tile[]>(() => [
  ...folders.value.filter((folder) => matchesFilter(folder.name)).map((folder): Tile => ({ type: 'folder', key: `d:${folder.path}`, folder })),
  ...items.value.filter((entry) => matchesFilter(entry.name)).map((entry): Tile => ({ type: 'file', key: `f:${entry.path}`, entry })),
])
const tileMap = computed(() => new Map(tiles.value.map((tile) => [tile.key, tile])))
const previewableEntries = computed(() => items.value.filter((entry) => matchesFilter(entry.name) && entry.kind !== 'other'))
const previewEntry = computed(() => previewableEntries.value[previewIndex.value] || null)
const selectedTiles = computed(() => tiles.value.filter((tile) => selected.value.has(tile.key)))
const selectedEntries = computed(() => selectedTiles.value.flatMap((tile) => (tile.type === 'file' ? [tile.entry] : [])))
const selectedRefs = computed<TheaterS3LibraryItemRef[]>(() => selectedTiles.value.map((tile) => (
  tile.type === 'folder' ? { path: tile.folder.path, folder: true } : { path: tile.entry.path, folder: false }
)))
const stageEntries = (entries: TheaterS3LibraryEntry[]) => entries.filter(isTheaterS3StageCompatible)
const summary = computed(() => {
  const count = `${folders.value.length} 个文件夹 · ${items.value.length} 个文件`
  return nextCursor.value ? `${count}（未加载完）` : count
})

const thumbnailUrl = (entry: TheaterS3LibraryEntry) => {
  const query = new URLSearchParams({ path: entry.path, size: String(thumbnailSize), v: entry.etag || String(entry.size) })
  return `${resourceBase}/${theaterS3LibraryPath(props.scope, 'thumbnail')}?${query.toString()}`
}
// 缩略图生成失败（损坏或伪装扩展名的文件）时退回文件图标，避免显示破图和 alt 文本。
const failedThumbnails = ref(new Set<string>())
const markThumbnailFailed = (entry: TheaterS3LibraryEntry) => {
  failedThumbnails.value = new Set(failedThumbnails.value).add(theaterS3EntryKey(entry))
}

const entryIcon = (entry: TheaterS3LibraryEntry) => (entry.kind === 'video' ? Movie : FileIcon)
const entryTitle = (entry: TheaterS3LibraryEntry) => {
  const size = formatTheaterS3Bytes(entry.size)
  const note = entry.kind === 'other'
    ? '，不支持导入'
    : isTheaterS3StageCompatible(entry) ? '' : '，仅支持预览（舞台只接受图片与 WebM）'
  return `${entry.name}\n${size}${note}`
}
const isImporting = (entry: TheaterS3LibraryEntry) => importingSet.value.has(theaterS3EntryKey(entry))

// ---------- 列表 ----------

const resetListing = () => {
  folders.value = []
  items.value = []
  nextCursor.value = ''
  selected.value = new Set()
  selectionAnchor = ''
  editingKey.value = ''
  previewIndex.value = -1
  coverQueue.length = 0
  coverPending.clear()
  coverUrls.value = {}
}

const fetchPage = async (path: string, cursor: string, signal?: AbortSignal) => {
  const response = await api.get<{ result?: TheaterS3LibraryListResult }>(theaterS3LibraryPath(props.scope, 'list'), {
    params: { prefix: path, cursor: cursor || undefined, limit: pageSize },
    signal,
  })
  const result = response.data?.result
  if (!result) throw new Error('列表响应无效')
  return result
}

const load = async (path = prefix.value, options: { keepSelection?: boolean } = {}) => {
  listController?.abort()
  const controller = new AbortController()
  listController = controller
  const generation = ++listGeneration
  const previousSelection = options.keepSelection ? new Set(selected.value) : null
  if (path !== prefix.value) {
    prefix.value = path
    filter.value = ''
  }
  resetListing()
  loading.value = true
  error.value = ''
  try {
    const result = await fetchPage(path, '', controller.signal)
    if (generation !== listGeneration) return
    folders.value = result.folders || []
    items.value = result.items || []
    nextCursor.value = result.isTruncated ? result.nextCursor || '' : ''
    if (previousSelection) selected.value = new Set([...previousSelection].filter((key) => tileMap.value.has(key)))
    await nextTick()
    observeCovers()
  } catch (reason) {
    if (generation !== listGeneration) return
    const message = theaterS3ErrorMessage(reason, '读取 S3 目录失败')
    if (message) error.value = message
  } finally {
    if (generation === listGeneration) loading.value = false
  }
}

const loadMore = async () => {
  if (!nextCursor.value || loadingMore.value || loading.value) return
  const generation = listGeneration
  const cursor = nextCursor.value
  loadingMore.value = true
  try {
    const result = await fetchPage(prefix.value, cursor, listController?.signal)
    if (generation !== listGeneration) return
    const knownFolders = new Set(folders.value.map((folder) => folder.path))
    const knownItems = new Set(items.value.map((entry) => entry.path))
    folders.value = [...folders.value, ...(result.folders || []).filter((folder) => !knownFolders.has(folder.path))]
    items.value = [...items.value, ...(result.items || []).filter((entry) => !knownItems.has(entry.path))]
    nextCursor.value = result.isTruncated ? result.nextCursor || '' : ''
    await nextTick()
    observeCovers()
  } catch (reason) {
    if (generation !== listGeneration) return
    const message = theaterS3ErrorMessage(reason, '加载更多失败')
    if (message) error.value = message
  } finally {
    if (generation === listGeneration) loadingMore.value = false
  }
}

const handleViewportScroll = () => {
  const element = viewportRef.value
  if (!element || !nextCursor.value) return
  if (element.scrollTop + element.clientHeight >= element.scrollHeight - 160) void loadMore()
}

const openFolder = (path: string) => {
  contextMenu.value = null
  void load(path)
}
const goUp = () => {
  if (prefix.value) openFolder(theaterS3ParentPath(prefix.value))
}
const refresh = () => void load(prefix.value, { keepSelection: true })

// ---------- 选择 ----------

const setSelection = (keys: Iterable<string>) => {
  selected.value = new Set(keys)
}
const toggleSelection = (key: string) => {
  const next = new Set(selected.value)
  if (next.has(key)) next.delete(key)
  else next.add(key)
  selected.value = next
  selectionAnchor = key
}
const selectRange = (key: string) => {
  const keys = tiles.value.map((tile) => tile.key)
  const from = keys.indexOf(selectionAnchor)
  const to = keys.indexOf(key)
  if (from < 0 || to < 0) {
    setSelection([key])
    selectionAnchor = key
    return
  }
  const [start, end] = from < to ? [from, to] : [to, from]
  setSelection([...selected.value, ...keys.slice(start, end + 1)])
}
const clearSelection = () => {
  selected.value = new Set()
  selectionAnchor = ''
}

const handleTileClick = (tile: Tile, event: MouseEvent) => {
  if (editingKey.value === tile.key) return
  if (event.shiftKey) {
    selectRange(tile.key)
    return
  }
  if (event.ctrlKey || event.metaKey) {
    toggleSelection(tile.key)
    return
  }
  if (tile.type === 'folder') {
    openFolder(tile.folder.path)
    return
  }
  // 触屏无 hover：单击切换选择，由选择栏提供导入入口（拖拽的替代方案）。
  if (window.matchMedia?.('(hover: none)').matches) {
    toggleSelection(tile.key)
    return
  }
  setSelection([tile.key])
  selectionAnchor = tile.key
}
const pickEntry = (entry: TheaterS3LibraryEntry) => {
  if (props.pickLabel && isTheaterS3StageCompatible(entry)) emit('pick', entry)
}
const handleTileDoubleClick = (tile: Tile) => {
  if (tile.type !== 'file') return
  if (props.pickLabel && isTheaterS3StageCompatible(tile.entry)) pickEntry(tile.entry)
  else if (tile.entry.kind !== 'other') openPreview(tile.entry)
}

// ---------- 导入 ----------

const requestImport = (entries: TheaterS3LibraryEntry[], target: TheaterS3ImportTarget) => {
  const accepted = target === 'image-asset' ? entries.filter((entry) => entry.kind === 'image') : stageEntries(entries)
  if (!accepted.length) {
    notice.value = target === 'image-asset' ? '素材库只接受图片文件' : '舞台只接受图片和 WebM 视频'
    return
  }
  const skipped = entries.length - accepted.length
  notice.value = skipped > 0 ? `已跳过 ${skipped} 个不支持的文件` : ''
  emit('import', { entries: accepted, target })
}

// ---------- 拖拽 ----------

const dragEntriesFor = (tile: Tile) => {
  if (tile.type !== 'file') return []
  if (selected.value.has(tile.key)) return stageEntries(selectedEntries.value)
  return stageEntries([tile.entry])
}
const dragRefsFor = (tile: Tile): TheaterS3LibraryItemRef[] => {
  if (selected.value.has(tile.key)) return selectedRefs.value
  return [tile.type === 'folder' ? { path: tile.folder.path, folder: true } : { path: tile.entry.path, folder: false }]
}

const handleTileDragStart = (tile: Tile, event: DragEvent) => {
  const transfer = event.dataTransfer
  if (!transfer || editingKey.value) {
    event.preventDefault()
    return
  }
  contextMenu.value = null
  const entries = props.canImportToStage ? dragEntriesFor(tile) : []
  if (entries.length) transfer.setData(THEATER_S3_OBJECT_DRAG_TYPE, encodeTheaterS3DragPayload(props.scope, entries))
  if (canWrite.value) transfer.setData(MOVE_DRAG_TYPE, JSON.stringify({ scope: scopeKey.value, items: dragRefsFor(tile) }))
  if (!entries.length && !canWrite.value) {
    event.preventDefault()
    return
  }
  transfer.effectAllowed = 'copyMove'
}

const hasDragType = (event: DragEvent, type: string) => Array.from(event.dataTransfer?.types || []).includes(type)

const handleDropTargetOver = (event: DragEvent, key: string) => {
  if (!canWrite.value) return
  const internal = hasDragType(event, MOVE_DRAG_TYPE)
  if (!internal && !hasDragType(event, 'Files')) return
  event.preventDefault()
  event.stopPropagation()
  if (event.dataTransfer) event.dataTransfer.dropEffect = internal ? 'move' : 'copy'
  dropTargetKey.value = key
}
const handleDropTargetLeave = (key: string) => {
  if (dropTargetKey.value === key) dropTargetKey.value = null
}

const readMoveRefs = (event: DragEvent): TheaterS3LibraryItemRef[] => {
  try {
    const value = JSON.parse(event.dataTransfer?.getData(MOVE_DRAG_TYPE) || '{}') as { scope?: string, items?: TheaterS3LibraryItemRef[] }
    if (value.scope !== scopeKey.value || !Array.isArray(value.items)) return []
    return value.items.filter((item) => item && typeof item.path === 'string' && typeof item.folder === 'boolean')
  } catch {
    return []
  }
}

const handleDropOnFolder = (event: DragEvent, folderPath: string) => {
  dropTargetKey.value = null
  if (!canWrite.value) return
  if (hasDragType(event, MOVE_DRAG_TYPE)) {
    event.preventDefault()
    event.stopPropagation()
    const refs = readMoveRefs(event).filter((item) => !(item.folder && (folderPath === item.path || folderPath.startsWith(`${item.path}/`))))
    if (refs.length && refs.some((item) => theaterS3ParentPath(item.path) !== folderPath)) void moveItems(refs, folderPath)
    return
  }
  const files = Array.from(event.dataTransfer?.files || [])
  if (!files.length) return
  event.preventDefault()
  event.stopPropagation()
  enqueueUploads(files, folderPath)
}

const handleRootDragOver = (event: DragEvent) => {
  if (!canWrite.value || !hasDragType(event, 'Files')) return
  event.preventDefault()
  event.stopPropagation()
  if (event.dataTransfer) event.dataTransfer.dropEffect = 'copy'
  dropTargetKey.value = 'root'
}
const handleRootDrop = (event: DragEvent) => {
  dropTargetKey.value = null
  if (!canWrite.value || !hasDragType(event, 'Files')) return
  event.preventDefault()
  event.stopPropagation()
  enqueueUploads(Array.from(event.dataTransfer?.files || []), prefix.value)
}

// ---------- 上传 ----------

const { activeUploads, enqueueUploads, dismissUpload } = useTheaterS3Uploads(props, refresh)

const pickFiles = () => fileInputRef.value?.click()
const handleFileInput = (event: Event) => {
  const input = event.target as HTMLInputElement
  const files = Array.from(input.files || [])
  input.value = ''
  enqueueUploads(files, prefix.value)
}

// ---------- 文件管理 ----------

const runMutation = async (task: () => Promise<unknown>, fallback: string) => {
  if (busy.value) return false
  busy.value = true
  error.value = ''
  const generation = listGeneration
  try {
    await task()
    return generation === listGeneration
  } catch (reason) {
    if (generation === listGeneration) error.value = theaterS3ErrorMessage(reason, fallback) || fallback
    return false
  } finally {
    busy.value = false
  }
}

const startCreateFolder = async () => {
  if (!canWrite.value) return
  creatingFolder.value = true
  folderDraft.value = ''
  await nextTick()
  rootRef.value?.querySelector<HTMLInputElement>('.theater-s3-library__folder-input input')?.focus()
}
// n-input 的 onKeydown 只接受单个函数，多个带修饰符的 @keydown 会被合并成数组。
const handleFolderDraftKeydown = (event: KeyboardEvent) => {
  if (event.key === 'Enter') {
    event.preventDefault()
    void finishCreateFolder()
  } else if (event.key === 'Escape') {
    event.preventDefault()
    creatingFolder.value = false
  }
}
const finishCreateFolder = async () => {
  // Enter/Esc 之后输入框卸载还会触发 blur，只处理第一次。
  if (!creatingFolder.value) return
  const name = folderDraft.value.trim()
  creatingFolder.value = false
  if (!name) return
  const parent = prefix.value
  if (await runMutation(() => api.post(theaterS3LibraryPath(props.scope, 'folders'), { parent, name }), '新建文件夹失败')) {
    if (parent === prefix.value) refresh()
  }
}

const startRename = async (tile: Tile) => {
  if (!canWrite.value) return
  contextMenu.value = null
  editingKey.value = tile.key
  nameDraft.value = tile.type === 'folder' ? tile.folder.name : tile.entry.name
  await nextTick()
  const input = rootRef.value?.querySelector<HTMLInputElement>('.theater-s3-library__name-input')
  input?.focus()
  const dot = nameDraft.value.lastIndexOf('.')
  input?.setSelectionRange(0, tile.type === 'file' && dot > 0 ? dot : nameDraft.value.length)
}
const finishRename = async (tile: Tile) => {
  if (editingKey.value !== tile.key) return
  editingKey.value = ''
  const name = nameDraft.value.trim()
  const current = tile.type === 'folder' ? tile.folder.name : tile.entry.name
  if (!name || name === current) return
  const path = tile.type === 'folder' ? tile.folder.path : tile.entry.path
  if (await runMutation(() => api.post(theaterS3LibraryPath(props.scope, 'rename'), { path, folder: tile.type === 'folder', name }), '重命名失败')) refresh()
}

const moveItems = async (refs: TheaterS3LibraryItemRef[], targetPrefix: string) => {
  if (!refs.length) return
  if (await runMutation(() => api.post(theaterS3LibraryPath(props.scope, 'move'), { items: refs, targetPrefix }), '移动失败')) {
    clearSelection()
    refresh()
  }
}

const deleteItems = (refs: TheaterS3LibraryItemRef[]) => {
  if (!canDelete.value || !refs.length) return
  const generation = listGeneration
  const scope = scopeKey.value
  contextMenu.value = null
  const folderCount = refs.filter((item) => item.folder).length
  const fileCount = refs.length - folderCount
  const parts = [fileCount ? `${fileCount} 个文件` : '', folderCount ? `${folderCount} 个文件夹（含其中全部内容）` : ''].filter(Boolean).join('和')
  props.confirmAction?.(
    '删除 S3 素材',
    `将从 S3 素材源永久删除 ${parts}，无法撤销。已导入小剧场的资源不受影响。`,
    () => {
      if (disposed || !canDelete.value || generation !== listGeneration || scope !== scopeKey.value) return
      void runMutation(() => api.post(theaterS3LibraryPath(props.scope, 'delete'), { items: refs }), '删除失败').then((ok) => {
        if (!ok) return
        clearSelection()
        refresh()
      })
    },
  )
}

// ---------- 移动目标选择 ----------

const loadMoveFolders = async (path: string) => {
  const dialog = moveDialog.value
  if (!dialog) return
  const generation = ++moveGeneration
  moveDialog.value = { ...dialog, prefix: path, folders: [], loading: true, error: '' }
  try {
    const collected: TheaterS3LibraryFolder[] = []
    let cursor = ''
    // 目标选择只需要文件夹；最多翻 5 页，避免超大目录拖慢交互。
    for (let page = 0; page < 5; page += 1) {
      const result = await fetchPage(path, cursor)
      collected.push(...(result.folders || []))
      if (!result.isTruncated || !result.nextCursor) break
      cursor = result.nextCursor
    }
    if (generation !== moveGeneration || !moveDialog.value) return
    moveDialog.value = { ...moveDialog.value, folders: collected, loading: false }
  } catch (reason) {
    if (generation !== moveGeneration || !moveDialog.value) return
    moveDialog.value = { ...moveDialog.value, loading: false, error: theaterS3ErrorMessage(reason, '读取文件夹失败') }
  }
}
const openMoveDialog = (refs: TheaterS3LibraryItemRef[]) => {
  if (!canWrite.value || !refs.length) return
  contextMenu.value = null
  moveDialog.value = { items: refs, prefix: prefix.value, folders: [], loading: true, error: '' }
  void loadMoveFolders(prefix.value)
}
const moveDialogUp = () => {
  if (moveDialog.value?.prefix) void loadMoveFolders(theaterS3ParentPath(moveDialog.value.prefix))
}
const moveDialogBlocked = (path: string) => Boolean(moveDialog.value?.items.some((item) => item.folder && (path === item.path || path.startsWith(`${item.path}/`))))
const confirmMove = () => {
  const dialog = moveDialog.value
  if (!dialog || moveDialogBlocked(dialog.prefix)) return
  moveDialog.value = null
  moveGeneration += 1
  void moveItems(dialog.items, dialog.prefix)
}
const closeMoveDialog = () => {
  moveDialog.value = null
  moveGeneration += 1
}

// ---------- 预览与视频封面 ----------

const resolvePreviewUrl = async (entry: TheaterS3LibraryEntry) => {
  const key = theaterS3EntryKey(entry)
  const cached = previewUrlCache.get(key)
  if (cached && Date.now() - cached.at < previewUrlTTL) return cached.url
  const response = await api.post<{ url?: string }>(theaterS3LibraryPath(props.scope, 'preview-url'), { path: entry.path })
  const url = response.data?.url || ''
  if (!url) throw new Error('预览地址无效')
  previewUrlCache.set(key, { url, at: Date.now() })
  if (previewUrlCache.size > 300) previewUrlCache.delete(previewUrlCache.keys().next().value as string)
  return url
}

const loadPreview = async () => {
  const entry = previewEntry.value
  const generation = ++previewGeneration
  previewUrl.value = ''
  previewError.value = ''
  if (!entry) return
  try {
    const url = await resolvePreviewUrl(entry)
    if (generation === previewGeneration) previewUrl.value = url
  } catch (reason) {
    if (generation === previewGeneration) previewError.value = theaterS3ErrorMessage(reason, '读取预览失败')
  }
}
const openPreview = (entry: TheaterS3LibraryEntry) => {
  contextMenu.value = null
  const index = previewableEntries.value.findIndex((item) => item.path === entry.path)
  if (index < 0) return
  previewIndex.value = index
  void loadPreview()
}
const stepPreview = (delta: number) => {
  const count = previewableEntries.value.length
  if (!count || previewIndex.value < 0) return
  previewIndex.value = (previewIndex.value + delta + count) % count
  void loadPreview()
}
const closePreview = () => {
  previewIndex.value = -1
  previewGeneration += 1
  previewUrl.value = ''
  nextTick(() => viewportRef.value?.focus())
}

const pumpCovers = () => {
  while (!disposed && coverLoads < maxCoverLoads && coverQueue.length) {
    const entry = coverQueue.shift()!
    const generation = listGeneration
    coverLoads += 1
    void resolvePreviewUrl(entry)
      .then((url) => {
        if (generation === listGeneration) coverUrls.value = { ...coverUrls.value, [entry.path]: `${url}#t=0.1` }
      })
      .catch(() => { /* 封面失败时保留图标占位 */ })
      .finally(() => {
        coverLoads -= 1
        pumpCovers()
      })
  }
}

const observeCovers = () => {
  if (!coverObserver || !viewportRef.value) return
  coverObserver.disconnect()
  viewportRef.value.querySelectorAll<HTMLElement>('[data-s3-cover]').forEach((element) => coverObserver?.observe(element))
}

const handleCoverIntersection = (records: IntersectionObserverEntry[]) => {
  records.forEach((record) => {
    if (!record.isIntersecting) return
    const path = (record.target as HTMLElement).dataset.s3Cover || ''
    coverObserver?.unobserve(record.target)
    if (!path || coverUrls.value[path] || coverPending.has(path)) return
    const entry = items.value.find((item) => item.path === path)
    if (!entry) return
    coverPending.add(path)
    coverQueue.push(entry)
  })
  pumpCovers()
}

// ---------- 右键菜单 ----------

const contextTile = computed(() => (contextMenu.value ? tileMap.value.get(contextMenu.value.key) || null : null))
const contextTargets = computed(() => {
  const tile = contextTile.value
  if (!tile) return [] as Tile[]
  return selected.value.has(tile.key) ? selectedTiles.value : [tile]
})
const contextOptions = computed<DropdownOption[]>(() => {
  const targets = contextTargets.value
  const tile = contextTile.value
  if (!tile) return []
  const entries = targets.flatMap((target) => (target.type === 'file' ? [target.entry] : []))
  const stageable = stageEntries(entries)
  const images = entries.filter((entry) => entry.kind === 'image')
  const single = targets.length === 1
  const options: DropdownOption[] = []
  if (single && tile.type === 'folder') options.push({ key: 'open', label: '打开' })
  if (props.pickLabel && single && stageable.length === 1) options.push({ key: 'pick', label: props.pickLabel })
  if (props.canImportToStage && stageable.length) {
    options.push({ key: 'stage', label: stageable.length > 1 ? `添加到舞台（${stageable.length}）` : '添加到舞台' })
    if (stageable.length === 1) {
      options.push({ key: 'background', label: '设为背景' })
      options.push({ key: 'foreground', label: '设为前景' })
    }
  }
  if (props.canReplaceSelected && stageable.length === 1 && single) options.push({ key: 'replace-selected', label: '替换选中图片' })
  if (props.canImportToLibrary && images.length) options.push({ key: 'image-asset', label: images.length > 1 ? `导入图片素材库（${images.length}）` : '导入图片素材库' })
  if (props.canImportToLibrary && stageable.length) options.push({ key: 'overlay', label: stageable.length > 1 ? `导入场景叠加素材（${stageable.length}）` : '导入场景叠加素材' })
  if (single && tile.type === 'file' && tile.entry.kind !== 'other') options.push({ key: 'preview', label: '预览' })
  const manage: DropdownOption[] = []
  if (canWrite.value && single) manage.push({ key: 'rename', label: '重命名' })
  if (canWrite.value) manage.push({ key: 'move', label: '移动到…' })
  if (canDelete.value) manage.push({ key: 'delete', label: targets.length > 1 ? `删除（${targets.length}）` : '删除' })
  if (options.length && manage.length) options.push({ key: 'divider', type: 'divider' })
  return [...options, ...manage]
})
const menuProps = () => ({ class: props.menuClass })

const openContextMenu = (tile: Tile, event: MouseEvent) => {
  if (!selected.value.has(tile.key)) {
    setSelection([tile.key])
    selectionAnchor = tile.key
  }
  contextMenu.value = { x: event.clientX, y: event.clientY, key: tile.key }
}

const selectContextOption = (key: string | number) => {
  const tile = contextTile.value
  const targets = contextTargets.value
  contextMenu.value = null
  if (!tile) return
  const entries = targets.flatMap((target) => (target.type === 'file' ? [target.entry] : []))
  const refs = targets.map((target): TheaterS3LibraryItemRef => (target.type === 'folder' ? { path: target.folder.path, folder: true } : { path: target.entry.path, folder: false }))
  if (key === 'open' && tile.type === 'folder') openFolder(tile.folder.path)
  else if (key === 'pick' && tile.type === 'file') pickEntry(tile.entry)
  else if (key === 'stage' || key === 'background' || key === 'foreground' || key === 'replace-selected' || key === 'image-asset' || key === 'overlay') requestImport(entries, key)
  else if (key === 'preview' && tile.type === 'file') openPreview(tile.entry)
  else if (key === 'rename') void startRename(tile)
  else if (key === 'move') openMoveDialog(refs)
  else if (key === 'delete') deleteItems(refs)
}

// ---------- 键盘 ----------

const handleKeydown = (event: KeyboardEvent) => {
  if (event.isComposing || (event.target as HTMLElement | null)?.closest('input, textarea')) return
  const key = event.key
  let handled = true
  if (previewIndex.value >= 0) {
    if (key === 'Escape') closePreview()
    else if (key === 'ArrowLeft') stepPreview(-1)
    else if (key === 'ArrowRight') stepPreview(1)
    else handled = false
  } else if (moveDialog.value && key === 'Escape') {
    closeMoveDialog()
  } else if ((key === 'Delete' || key === 'Backspace') && selectedRefs.value.length) {
    if (canDelete.value) deleteItems(selectedRefs.value)
  } else if (key === 'Backspace' && prefix.value) {
    goUp()
  } else if (key === 'F2' && selectedTiles.value.length === 1) {
    void startRename(selectedTiles.value[0])
  } else if (key === 'Enter' && selectedTiles.value.length === 1) {
    const tile = selectedTiles.value[0]
    if (tile.type === 'folder') openFolder(tile.folder.path)
    else handleTileDoubleClick(tile)
  } else if ((event.ctrlKey || event.metaKey) && key.toLowerCase() === 'a') {
    setSelection(tiles.value.map((tile) => tile.key))
  } else if (key === 'Escape' && selected.value.size) {
    clearSelection()
  } else {
    handled = false
  }
  if (!handled) return
  // 面板内的快捷键不能落到舞台（Delete 会删除舞台对象）。
  event.preventDefault()
  event.stopPropagation()
}

const setDensity = (value: Density) => {
  density.value = value
  try {
    localStorage.setItem(densityStorageKey, value)
  } catch {
    // 浏览器禁用存储时仅本次生效。
  }
}

watch(() => scopeKey.value, () => {
  closeMoveDialog()
  previewUrlCache.clear()
  void load('')
})
watch(filter, () => nextTick(observeCovers))
watch(previewableEntries, (entries) => {
  if (previewIndex.value >= entries.length) closePreview()
})
watch(notice, (value) => {
  if (!value) return
  window.setTimeout(() => {
    if (notice.value === value) notice.value = ''
  }, 4000)
})

onMounted(() => {
  if (typeof IntersectionObserver !== 'undefined') {
    coverObserver = new IntersectionObserver(handleCoverIntersection, { root: viewportRef.value, rootMargin: '120px' })
  }
  void load('')
})
onBeforeUnmount(() => {
  disposed = true
  listController?.abort()
  coverObserver?.disconnect()
  coverObserver = null
  coverQueue.length = 0
  listGeneration += 1
  moveGeneration += 1
  previewGeneration += 1
})
</script>

<template>
  <div
    ref="rootRef"
    class="theater-s3-library"
    :class="{ 'is-drop-target': dropTargetKey === 'root' }"
    @dragover="handleRootDragOver"
    @dragleave.self="handleDropTargetLeave('root')"
    @drop="handleRootDrop"
    @keydown="handleKeydown"
  >
    <div class="theater-s3-library__nav">
      <n-tooltip trigger="hover">
        <template #trigger>
          <n-button text size="tiny" :disabled="!prefix || loading" aria-label="上一级" @click="goUp"><n-icon><ArrowUp /></n-icon></n-button>
        </template>
        上一级
      </n-tooltip>
      <nav ref="crumbsRef" class="theater-s3-library__crumbs" aria-label="S3 素材路径">
        <button
          type="button"
          class="theater-s3-library__crumb"
          :class="{ 'is-current': !prefix, 'is-drop-target': dropTargetKey === 'crumb:' }"
          @click="openFolder('')"
          @dragover="handleDropTargetOver($event, 'crumb:')"
          @dragleave="handleDropTargetLeave('crumb:')"
          @drop="handleDropOnFolder($event, '')"
        >根目录</button>
        <template v-for="segment in segments" :key="segment.path">
          <span class="theater-s3-library__crumb-sep">/</span>
          <button
            type="button"
            class="theater-s3-library__crumb"
            :class="{ 'is-current': segment.path === prefix, 'is-drop-target': dropTargetKey === `crumb:${segment.path}` }"
            :title="segment.path"
            @click="openFolder(segment.path)"
            @dragover="handleDropTargetOver($event, `crumb:${segment.path}`)"
            @dragleave="handleDropTargetLeave(`crumb:${segment.path}`)"
            @drop="handleDropOnFolder($event, segment.path)"
          >{{ segment.name }}</button>
        </template>
      </nav>
      <n-tooltip trigger="hover">
        <template #trigger>
          <n-button text size="tiny" :loading="loading" aria-label="刷新" @click="refresh"><n-icon><Refresh /></n-icon></n-button>
        </template>
        刷新
      </n-tooltip>
    </div>

    <div class="theater-s3-library__toolbar">
      <n-input v-model:value="filter" size="tiny" clearable placeholder="筛选当前目录" class="theater-s3-library__filter">
        <template #prefix><n-icon><Search /></n-icon></template>
      </n-input>
      <div class="theater-s3-library__density" role="group" aria-label="缩略图尺寸">
        <button v-for="option in (['small', 'medium', 'large'] as const)" :key="option" type="button" :class="{ 'is-active': density === option }" :aria-pressed="density === option" :title="option === 'small' ? '小' : option === 'medium' ? '中' : '大'" @click="setDensity(option)">{{ option === 'small' ? 'S' : option === 'medium' ? 'M' : 'L' }}</button>
      </div>
      <template v-if="canWrite">
        <n-tooltip trigger="hover">
          <template #trigger>
            <n-button text size="tiny" aria-label="上传到当前目录" @click="pickFiles"><n-icon><Upload /></n-icon></n-button>
          </template>
          上传到当前目录
        </n-tooltip>
        <n-tooltip trigger="hover">
          <template #trigger>
            <n-button text size="tiny" :disabled="busy" aria-label="新建文件夹" @click="startCreateFolder"><n-icon><FolderPlus /></n-icon></n-button>
          </template>
          新建文件夹
        </n-tooltip>
        <input ref="fileInputRef" type="file" multiple accept="image/*,video/webm,video/mp4,.apng,.webm,.mp4,.m4v" hidden @change="handleFileInput">
      </template>
    </div>

    <div v-if="creatingFolder" class="theater-s3-library__folder-input">
      <n-input v-model:value="folderDraft" size="tiny" :maxlength="255" placeholder="文件夹名称" @keydown="handleFolderDraftKeydown" @blur="finishCreateFolder" />
    </div>

    <div v-if="selected.size" class="theater-s3-library__batch">
      <span>已选 {{ selected.size }} 项</span>
      <n-button v-if="pickLabel && selectedEntries.length === 1 && selected.size === 1 && isTheaterS3StageCompatible(selectedEntries[0])" size="tiny" type="primary" secondary @click="pickEntry(selectedEntries[0])">{{ pickLabel }}</n-button>
      <n-button v-if="canImportToStage && stageEntries(selectedEntries).length" size="tiny" quaternary @click="requestImport(selectedEntries, 'stage')">添加到舞台</n-button>
      <n-button v-if="canImportToLibrary && selectedEntries.some((entry) => entry.kind === 'image')" size="tiny" quaternary @click="requestImport(selectedEntries, 'image-asset')">入库</n-button>
      <n-button v-if="canWrite" size="tiny" quaternary :disabled="busy" @click="openMoveDialog(selectedRefs)">移动</n-button>
      <n-button v-if="canDelete" size="tiny" quaternary type="error" :disabled="busy" @click="deleteItems(selectedRefs)">删除</n-button>
      <n-button text size="tiny" aria-label="清除选择" @click="clearSelection"><n-icon><X /></n-icon></n-button>
    </div>

    <p v-if="error" class="theater-s3-library__error" role="alert">
      <n-icon><AlertTriangle /></n-icon><span>{{ error }}</span>
      <n-button text size="tiny" @click="refresh">重试</n-button>
    </p>
    <p v-else-if="notice" class="theater-s3-library__notice" role="status">{{ notice }}</p>

    <div
      ref="viewportRef"
      class="theater-s3-library__viewport"
      tabindex="0"
      aria-label="S3 素材列表"
      @scroll.passive="handleViewportScroll"
      @click.self="clearSelection"
    >
      <div v-if="loading && !tiles.length" class="theater-s3-library__empty">正在读取…</div>
      <div v-else-if="!props.settings.available" class="theater-s3-library__empty">
        <n-icon><CloudOff /></n-icon>
        <span>S3 素材源暂不可用</span>
      </div>
      <div v-else-if="!tiles.length && !error" class="theater-s3-library__empty">
        <n-icon><Folder /></n-icon>
        <span>{{ filter ? '没有匹配的文件' : '此目录为空' }}</span>
        <small v-if="canWrite && !filter">拖入文件即可上传</small>
      </div>
      <div v-else class="theater-s3-library__grid" :class="`is-${density}`" @click.self="clearSelection">
        <div
          v-for="tile in tiles"
          :key="tile.key"
          class="theater-s3-library__tile"
          :class="{
            'is-folder': tile.type === 'folder',
            'is-selected': selected.has(tile.key),
            'is-drop-target': dropTargetKey === tile.key,
            'is-muted': tile.type === 'file' && !isTheaterS3StageCompatible(tile.entry),
            'is-importing': tile.type === 'file' && isImporting(tile.entry),
          }"
          role="button"
          tabindex="-1"
          :draggable="editingKey !== tile.key"
          :title="tile.type === 'folder' ? tile.folder.path : entryTitle(tile.entry)"
          :aria-label="tile.type === 'folder' ? `文件夹 ${tile.folder.name}` : tile.entry.name"
          :aria-pressed="selected.has(tile.key)"
          @click="handleTileClick(tile, $event)"
          @dblclick="handleTileDoubleClick(tile)"
          @contextmenu.prevent="openContextMenu(tile, $event)"
          @dragstart="handleTileDragStart(tile, $event)"
          @dragend="dropTargetKey = null"
          @dragover="tile.type === 'folder' && handleDropTargetOver($event, tile.key)"
          @dragleave="handleDropTargetLeave(tile.key)"
          @drop="tile.type === 'folder' && handleDropOnFolder($event, tile.folder.path)"
        >
          <div class="theater-s3-library__thumb">
            <n-icon v-if="tile.type === 'folder'" class="theater-s3-library__folder-icon"><Folder /></n-icon>
            <img v-else-if="tile.entry.kind === 'image' && !failedThumbnails.has(theaterS3EntryKey(tile.entry))" :src="thumbnailUrl(tile.entry)" alt="" loading="lazy" decoding="async" draggable="false" @error="markThumbnailFailed(tile.entry)">
            <template v-else-if="tile.entry.kind === 'video'">
              <video v-if="coverUrls[tile.entry.path]" :src="coverUrls[tile.entry.path]" muted playsinline preload="metadata" disablepictureinpicture />
              <span v-else class="theater-s3-library__file-icon" :data-s3-cover="tile.entry.path"><n-icon><Movie /></n-icon></span>
              <span class="theater-s3-library__badge">{{ tile.entry.name.split('.').pop()?.toUpperCase() }}</span>
            </template>
            <span v-else class="theater-s3-library__file-icon"><n-icon><component :is="entryIcon(tile.entry)" /></n-icon></span>
          </div>
          <n-checkbox
            class="theater-s3-library__check"
            size="small"
            :checked="selected.has(tile.key)"
            :aria-label="`选择 ${tile.type === 'folder' ? tile.folder.name : tile.entry.name}`"
            @click.stop
            @update:checked="toggleSelection(tile.key)"
          />
          <input
            v-if="editingKey === tile.key"
            v-model="nameDraft"
            class="theater-name-input theater-s3-library__name-input"
            maxlength="255"
            @click.stop
            @keydown.enter.prevent="finishRename(tile)"
            @keydown.esc.prevent="editingKey = ''"
            @blur="finishRename(tile)"
          >
          <strong v-else>{{ tile.type === 'folder' ? tile.folder.name : tile.entry.name }}</strong>
        </div>
      </div>
      <div v-if="nextCursor" class="theater-s3-library__more">
        <n-button size="tiny" quaternary :loading="loadingMore" @click="loadMore">加载更多</n-button>
      </div>
    </div>

    <div v-if="activeUploads.length" class="theater-s3-library__uploads" aria-live="polite">
      <div v-for="task in activeUploads" :key="task.id" class="theater-s3-library__upload" :class="{ 'is-error': task.error }">
        <span :title="task.name">{{ task.name }}</span>
        <small v-if="task.error">{{ task.error }}</small>
        <n-progress v-else type="line" :percentage="task.progress" :show-indicator="false" :height="3" />
        <n-button v-if="task.error" text size="tiny" aria-label="关闭" @click="dismissUpload(task.id)"><n-icon><X /></n-icon></n-button>
      </div>
    </div>

    <footer class="theater-s3-library__footer">
      <span>{{ summary }}</span>
      <span v-if="props.settings.scope === 'shared'">共享素材源</span>
    </footer>

    <div v-if="previewEntry" class="theater-s3-library__overlay theater-s3-library__preview" role="dialog" aria-label="素材预览" @click.self="closePreview">
      <header>
        <strong :title="previewEntry.name">{{ previewEntry.name }}</strong>
        <small>{{ formatTheaterS3Bytes(previewEntry.size) }}</small>
        <n-button text size="tiny" aria-label="关闭预览" @click="closePreview"><n-icon><X /></n-icon></n-button>
      </header>
      <div class="theater-s3-library__preview-media">
        <n-button v-if="previewableEntries.length > 1" class="is-prev" circle size="small" aria-label="上一个" @click="stepPreview(-1)"><n-icon><ChevronLeft /></n-icon></n-button>
        <p v-if="previewError" class="theater-s3-library__error">{{ previewError }}</p>
        <template v-else-if="previewUrl">
          <video v-if="previewEntry.kind === 'video'" :key="previewUrl" :src="previewUrl" controls muted playsinline preload="metadata" />
          <img v-else :key="previewUrl" :src="previewUrl" :alt="previewEntry.name">
        </template>
        <span v-else class="theater-s3-library__empty">正在读取…</span>
        <n-button v-if="previewableEntries.length > 1" class="is-next" circle size="small" aria-label="下一个" @click="stepPreview(1)"><n-icon><ChevronRight /></n-icon></n-button>
      </div>
      <footer v-if="pickLabel && isTheaterS3StageCompatible(previewEntry)">
        <n-button size="tiny" type="primary" secondary @click="pickEntry(previewEntry)">{{ pickLabel }}</n-button>
      </footer>
      <footer v-else-if="canImportToStage && isTheaterS3StageCompatible(previewEntry)">
        <n-button size="tiny" type="primary" secondary :loading="isImporting(previewEntry)" @click="requestImport([previewEntry], 'stage')">添加到舞台</n-button>
        <n-button size="tiny" quaternary @click="requestImport([previewEntry], 'background')">设为背景</n-button>
        <n-button v-if="canImportToLibrary && previewEntry.kind === 'image'" size="tiny" quaternary @click="requestImport([previewEntry], 'image-asset')">入库</n-button>
      </footer>
      <footer v-else-if="!isTheaterS3StageCompatible(previewEntry)"><small>舞台只接受图片与 WebM 视频</small></footer>
    </div>

    <div v-if="moveDialog" class="theater-s3-library__overlay theater-s3-library__move" role="dialog" aria-label="移动到文件夹">
      <header>
        <strong>移动 {{ moveDialog.items.length }} 项到…</strong>
        <n-button text size="tiny" aria-label="取消移动" @click="closeMoveDialog"><n-icon><X /></n-icon></n-button>
      </header>
      <div class="theater-s3-library__move-path">
        <n-button text size="tiny" :disabled="!moveDialog.prefix" aria-label="上一级" @click="moveDialogUp"><n-icon><ArrowUp /></n-icon></n-button>
        <span :title="moveDialog.prefix || '根目录'"><bdi dir="ltr">/{{ moveDialog.prefix }}</bdi></span>
      </div>
      <div class="theater-s3-library__move-list">
        <span v-if="moveDialog.loading" class="theater-s3-library__empty">正在读取…</span>
        <p v-else-if="moveDialog.error" class="theater-s3-library__error">{{ moveDialog.error }}</p>
        <span v-else-if="!moveDialog.folders.length" class="theater-s3-library__empty">没有子文件夹</span>
        <button
          v-for="folder in moveDialog.folders"
          v-else
          :key="folder.path"
          type="button"
          :disabled="moveDialogBlocked(folder.path)"
          @click="loadMoveFolders(folder.path)"
        >
          <n-icon><Folder /></n-icon><span>{{ folder.name }}</span><n-icon><ChevronRight /></n-icon>
        </button>
      </div>
      <footer>
        <n-button size="tiny" quaternary @click="closeMoveDialog">取消</n-button>
        <n-button size="tiny" type="primary" :disabled="moveDialog.loading || moveDialogBlocked(moveDialog.prefix)" @click="confirmMove">移动到此处</n-button>
      </footer>
    </div>

    <n-dropdown
      trigger="manual"
      placement="bottom-start"
      :show="Boolean(contextMenu && contextOptions.length)"
      :x="contextMenu?.x ?? 0"
      :y="contextMenu?.y ?? 0"
      :options="contextOptions"
      :menu-props="menuProps"
      @select="selectContextOption"
      @clickoutside="contextMenu = null"
    />
  </div>
</template>

<style scoped>
.theater-s3-library { position: relative; min-height: 0; flex: 1; display: flex; flex-direction: column; padding: 0 8px 6px; font-size: 11px; }
.theater-s3-library.is-drop-target { box-shadow: inset 0 0 0 2px color-mix(in srgb, var(--theater-accent) 60%, transparent); }
.theater-s3-library__nav { min-width: 0; display: flex; align-items: center; gap: 4px; height: 28px; border-bottom: 1px solid var(--theater-border); }
.theater-s3-library__nav .n-button, .theater-s3-library__toolbar .n-button { color: var(--sc-text-secondary); font-size: 14px; }
.theater-s3-library__crumbs { min-width: 0; flex: 1; display: flex; align-items: center; overflow-x: auto; scrollbar-width: none; }
.theater-s3-library__crumbs::-webkit-scrollbar { display: none; }
.theater-s3-library__crumb { flex: 0 0 auto; max-width: 140px; overflow: hidden; border: 0; border-radius: 4px; padding: 2px 4px; color: var(--sc-text-secondary); background: transparent; font: inherit; text-overflow: ellipsis; white-space: nowrap; cursor: pointer; }
.theater-s3-library__crumb:hover, .theater-s3-library__crumb.is-current { color: var(--sc-text-primary); }
.theater-s3-library__crumb.is-drop-target { color: var(--theater-accent); background: color-mix(in srgb, var(--theater-accent) 14%, transparent); }
.theater-s3-library__crumb-sep { flex: 0 0 auto; color: var(--sc-text-secondary); opacity: .6; }
.theater-s3-library__toolbar { display: flex; align-items: center; gap: 5px; padding: 6px 0; }
.theater-s3-library__filter { min-width: 0; flex: 1; }
.theater-s3-library__density { flex: 0 0 auto; display: flex; overflow: hidden; border: 1px solid var(--theater-border); border-radius: 4px; }
.theater-s3-library__density button { width: 21px; height: 20px; border: 0; padding: 0; color: var(--sc-text-secondary); background: transparent; font-size: 9px; cursor: pointer; }
.theater-s3-library__density button:hover, .theater-s3-library__density button.is-active { color: var(--sc-text-primary); background: color-mix(in srgb, var(--theater-accent) 18%, transparent); }
.theater-s3-library__folder-input { padding-bottom: 6px; }
.theater-s3-library__batch { display: flex; flex-wrap: wrap; align-items: center; gap: 2px 4px; padding: 2px 0 5px; color: var(--sc-text-secondary); font-size: 10px; }
.theater-s3-library__batch > span { min-width: 0; flex: 1; }
.theater-s3-library__error, .theater-s3-library__notice { display: flex; align-items: center; gap: 4px; margin: 0 0 6px; font-size: 10px; }
.theater-s3-library__error { color: #f87171; }
.theater-s3-library__error span { min-width: 0; flex: 1; overflow-wrap: anywhere; }
.theater-s3-library__notice { color: var(--sc-text-secondary); }
.theater-s3-library__viewport { min-height: 0; flex: 1; overflow: auto; outline: none; }
.theater-s3-library__viewport:focus-visible { box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--theater-accent) 50%, transparent); border-radius: 4px; }
.theater-s3-library__grid { display: grid; align-content: start; gap: 6px; padding: 2px 1px 8px; }
.theater-s3-library__grid.is-small { grid-template-columns: repeat(auto-fill, minmax(64px, 1fr)); }
.theater-s3-library__grid.is-medium { grid-template-columns: repeat(auto-fill, minmax(92px, 1fr)); }
.theater-s3-library__grid.is-large { grid-template-columns: repeat(auto-fill, minmax(132px, 1fr)); }
.theater-s3-library__tile { position: relative; min-width: 0; overflow: hidden; border: 1px solid transparent; border-radius: 5px; cursor: grab; user-select: none; -webkit-user-select: none; -webkit-touch-callout: none; }
.theater-s3-library__tile:hover, .theater-s3-library__tile.is-selected { border-color: color-mix(in srgb, var(--theater-accent) 64%, var(--theater-border)); }
.theater-s3-library__tile.is-selected { background: color-mix(in srgb, var(--theater-accent) 10%, transparent); }
.theater-s3-library__tile.is-folder { cursor: pointer; }
.theater-s3-library__tile.is-drop-target { border-color: var(--theater-accent); background: color-mix(in srgb, var(--theater-accent) 18%, transparent); }
.theater-s3-library__tile.is-muted .theater-s3-library__thumb { opacity: .55; }
.theater-s3-library__tile.is-importing::after { content: ''; position: absolute; inset: auto 0 0; height: 2px; background: linear-gradient(90deg, transparent, var(--theater-accent), transparent); background-size: 200% 100%; animation: theater-s3-importing 1s linear infinite; }
@keyframes theater-s3-importing { from { background-position: 100% 0; } to { background-position: -100% 0; } }
.theater-s3-library__thumb { position: relative; aspect-ratio: 1; display: grid; place-items: center; overflow: hidden; background: color-mix(in srgb, var(--theater-panel-muted) 60%, transparent); }
.theater-s3-library__thumb img, .theater-s3-library__thumb video { width: 100%; height: 100%; display: block; object-fit: contain; pointer-events: none; }
.theater-s3-library__folder-icon { color: var(--theater-accent); font-size: 34px; opacity: .85; }
.theater-s3-library__file-icon { width: 100%; height: 100%; display: grid; place-items: center; color: var(--sc-text-secondary); font-size: 24px; }
.theater-s3-library__badge { position: absolute; right: 3px; bottom: 3px; border-radius: 3px; padding: 0 3px; color: var(--sc-text-primary); background: color-mix(in srgb, var(--theater-panel) 86%, transparent); font-size: 8px; line-height: 13px; }
.theater-s3-library__tile > strong { display: block; overflow: hidden; padding: 4px 5px 5px; color: var(--sc-text-primary); background: color-mix(in srgb, var(--sc-bg-elevated) 54%, transparent); font-size: 10px; font-weight: 500; text-overflow: ellipsis; white-space: nowrap; }
.theater-s3-library__check { position: absolute; top: 4px; left: 4px; opacity: 0; filter: drop-shadow(0 1px 2px rgba(0, 0, 0, .7)); transition: opacity .12s ease; }
.theater-s3-library__tile:hover .theater-s3-library__check, .theater-s3-library__tile.is-selected .theater-s3-library__check { opacity: 1; }
.theater-name-input { min-width: 0; border: 1px solid var(--theater-accent); border-radius: 4px; padding: 2px 5px; color: var(--sc-text-primary); background: var(--sc-bg-surface); font: inherit; outline: none; }
.theater-s3-library__name-input { box-sizing: border-box; width: calc(100% - 8px); margin: 3px 4px 4px; font-size: 10px; }
.theater-s3-library__empty { min-height: 140px; display: grid; place-content: center; justify-items: center; gap: 6px; color: var(--sc-text-secondary); font-size: 11px; text-align: center; }
.theater-s3-library__empty .n-icon { font-size: 24px; }
.theater-s3-library__empty small { font-size: 10px; opacity: .8; }
.theater-s3-library__more { display: flex; justify-content: center; padding: 4px 0 8px; }
.theater-s3-library__uploads { max-height: 96px; overflow-y: auto; display: grid; gap: 4px; padding: 5px 0; border-top: 1px solid var(--theater-border); }
.theater-s3-library__upload { min-width: 0; display: grid; grid-template-columns: minmax(0, 1fr) minmax(60px, 40%) auto; align-items: center; gap: 6px; color: var(--sc-text-secondary); font-size: 10px; }
.theater-s3-library__upload > span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.theater-s3-library__upload.is-error small { overflow: hidden; color: #f87171; text-overflow: ellipsis; white-space: nowrap; }
.theater-s3-library__footer { display: flex; justify-content: space-between; gap: 6px; padding-top: 4px; color: var(--sc-text-secondary); font-size: 10px; }
.theater-s3-library__footer span { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.theater-s3-library__overlay { position: absolute; inset: 0; z-index: 2; display: flex; flex-direction: column; gap: 6px; padding: 6px 8px 8px; background: color-mix(in srgb, var(--sc-bg-surface, #262626) 97%, transparent); backdrop-filter: blur(6px); -webkit-backdrop-filter: blur(6px); }
.theater-s3-library__overlay > header, .theater-s3-library__overlay > footer { min-width: 0; display: flex; align-items: center; gap: 6px; }
.theater-s3-library__overlay > header strong { min-width: 0; flex: 1; overflow: hidden; color: var(--sc-text-primary); font-size: 11px; text-overflow: ellipsis; white-space: nowrap; }
.theater-s3-library__overlay > header small, .theater-s3-library__overlay > footer small { color: var(--sc-text-secondary); font-size: 10px; }
.theater-s3-library__overlay > footer { flex-wrap: wrap; justify-content: flex-end; }
.theater-s3-library__preview-media { position: relative; min-height: 0; flex: 1; display: grid; place-items: center; overflow: hidden; border-radius: 5px; background: color-mix(in srgb, var(--theater-panel-muted) 70%, transparent); }
.theater-s3-library__preview-media img, .theater-s3-library__preview-media video { max-width: 100%; max-height: 100%; object-fit: contain; }
.theater-s3-library__preview-media .is-prev, .theater-s3-library__preview-media .is-next { position: absolute; top: 50%; z-index: 1; opacity: .85; }
.theater-s3-library__preview-media .is-prev { left: 6px; transform: translateY(-50%); }
.theater-s3-library__preview-media .is-next { right: 6px; transform: translateY(-50%); }
.theater-s3-library__move-path { min-width: 0; display: flex; align-items: center; gap: 4px; color: var(--sc-text-secondary); }
.theater-s3-library__move-path > span { min-width: 0; overflow: hidden; direction: rtl; text-align: left; text-overflow: ellipsis; white-space: nowrap; }
.theater-s3-library__move-list { min-height: 0; flex: 1; overflow-y: auto; display: grid; align-content: start; gap: 2px; border: 1px solid var(--theater-border); border-radius: 5px; padding: 3px; }
.theater-s3-library__move-list button { min-width: 0; display: flex; align-items: center; gap: 6px; border: 0; border-radius: 4px; padding: 5px 6px; color: var(--sc-text-primary); background: transparent; font: inherit; text-align: left; cursor: pointer; }
.theater-s3-library__move-list button span { min-width: 0; flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.theater-s3-library__move-list button:hover:not(:disabled) { background: var(--sc-sidebar-hover, rgba(255, 255, 255, .08)); }
.theater-s3-library__move-list button:disabled { opacity: .45; cursor: not-allowed; }
.theater-s3-library__move-list button .n-icon:first-child { color: var(--theater-accent); }
@media (hover: none) { .theater-s3-library__check { opacity: 1; } }
@media (prefers-reduced-motion: reduce) {
  .theater-s3-library__check { transition: none; }
  .theater-s3-library__tile.is-importing::after { animation: none; }
}
</style>
