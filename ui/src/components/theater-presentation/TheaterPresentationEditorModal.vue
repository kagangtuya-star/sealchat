<script setup lang="ts">
import { computed, defineAsyncComponent, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ArrowBackUp, ArrowForwardUp, Cloud, Photo, Plus, Template, User, Users, X } from '@vicons/tabler'
import { compressImage } from '@/composables/useImageCompressor'
import { compactMediaFxSpec, mediaFxSpecsEqual } from '@/features/media-fx/media-fx'
import { useTheaterPresentationEditor } from '@/composables/useTheaterPresentationEditor'
import {
  getTheaterAssetErrorCode,
  getTheaterAppearanceS3Settings,
  importTheaterAppearanceAssetFromS3,
  uploadTheaterAppearanceAsset,
  waitForTheaterAppearanceAsset,
  type TheaterAppearanceAsset,
} from '@/composables/useTheaterAppearanceAssets'
import {
  MAX_THEATER_PORTRAIT_DECORATIONS,
  normalizeTheaterTransform,
  theaterPresentationPatchSchema,
  theaterPresentationSchema,
  type TheaterPresentation,
  type TheaterPresentationPatch,
  type TheaterTransform,
  type WorldTheaterPresentationTemplate,
  type WorldTheaterPresentationTemplateSection,
} from '@/types/theaterPresentation'
import {
  createTheaterPresentationEditorState,
  createMultiplayerTheaterPresentationDraft,
  buildMultiplayerTheaterPresentationApply,
  createTheaterVisualLayer,
  type MultiplayerTheaterPresentationApply,
  type TheaterEditorCommand,
} from './theaterPresentationEditorState'
import TheaterPresentationInspector from './TheaterPresentationInspector.vue'
import TheaterPresentationPreview from './TheaterPresentationPreview.vue'
import { canUploadTheaterAppearancePurpose } from './theaterAppearanceAssetState'
import { resolveMultiplayerPortraitMediaFx } from './theaterPresentationMedia'
import type { DialogueControllerTemplate } from '@/views/theater/dialogue/theater-dialogue-controller'
import type { TheaterS3LibraryEntry, TheaterS3LibrarySettings } from '@/views/theater/stage/theater-s3-library'

const TheaterS3LibraryPanel = defineAsyncComponent(() => import('@/views/theater/stage/TheaterS3LibraryPanel.vue'))

const props = withDefaults(defineProps<{
  show: boolean
  mode: 'base' | 'variant' | 'controller' | 'multiplayer'
  controllerTemplate?: DialogueControllerTemplate | null
  presentation?: TheaterPresentation | null
  base?: TheaterPresentation | null
  patch?: TheaterPresentationPatch | null
  worldId?: string
  channelId: string
  identityId: string
  variantId?: string
  targetUserId?: string
  previewName?: string
  worldTemplate?: WorldTheaterPresentationTemplate | null
  canSetWorldTemplate?: boolean
  worldTemplateSaving?: boolean
  applying?: boolean
}>(), {
  presentation: null,
  base: null,
  patch: null,
  variantId: '',
  targetUserId: '',
  previewName: '角色名',
  worldTemplate: null,
  canSetWorldTemplate: false,
  worldTemplateSaving: false,
  applying: false,
})
const emit = defineEmits<{
  'update:show': [show: boolean]
  apply: [value: TheaterPresentation | TheaterPresentationPatch]
  applyMultiplayer: [value: MultiplayerTheaterPresentationApply]
  setWorldTemplate: [sections: WorldTheaterPresentationTemplateSection[], presentation: TheaterPresentation]
  applyController: [template: DialogueControllerTemplate]
  toggleEditorMode: []
}>()

const clone = <T,>(value: T): T => JSON.parse(JSON.stringify(value)) as T
const editorPresentation = () => {
  if (props.mode !== 'multiplayer' || !props.controllerTemplate) return props.presentation
  return createMultiplayerTheaterPresentationDraft({
    presentation: props.presentation,
    worldTemplate: props.worldTemplate,
    fallbackTransform: props.controllerTemplate.portraitStyle.transform,
  })
}
const editablePortraitStyle = () => {
  if (!props.controllerTemplate || props.mode !== 'controller') return null
  return clone(props.controllerTemplate.portraitStyle)
}

const editor = useTheaterPresentationEditor({
  mode: props.mode === 'variant' ? 'variant' : 'base',
  presentation: editorPresentation(),
  base: props.mode === 'multiplayer' ? editorPresentation() : props.base,
  patch: props.patch,
  worldTemplate: props.worldTemplate,
})
const activeTab = ref<'portrait' | 'speaker' | 'content' | 'decorations' | 'dialogue'>('portrait')
type ControllerStyle = DialogueControllerTemplate['portraitStyle']
const controllerStyle = ref<ControllerStyle | null>(editablePortraitStyle())
const multiplayerTransform = computed(() => editor.draft.value.multiplayerPortraitTransform)
// Public dialogue/decorations provide preview context only; they never enter the save draft.
const previewDraft = computed(() => {
  const draft = editor.draft.value
  if (props.mode !== 'multiplayer' || !props.controllerTemplate) return draft
  const portrait = draft.portrait
  const mediaFx = resolveMultiplayerPortraitMediaFx(portrait?.mediaFx, props.controllerTemplate.portraitStyle.mediaFx)
  return {
    ...draft,
    dialogue: props.controllerTemplate.presentation.dialogue,
    portraitDecorations: props.controllerTemplate.presentation.portraitDecorations,
    portrait: portrait && mediaFx ? { ...portrait, mediaFx } : portrait,
  }
})
// One history for the whole controller portrait style (transform and Media FX), so
// both kinds of edits undo in order instead of competing in separate stacks.
type ControllerStyleHistory = {
  past: ControllerStyle[]
  future: ControllerStyle[]
  transactionStart: ControllerStyle | null
}
const controllerStyleHistory = ref<ControllerStyleHistory>({ past: [], future: [], transactionStart: null })
const transformKeys: (keyof TheaterTransform)[] = ['x', 'y', 'width', 'height', 'rotation', 'opacity', 'zIndex']
const sameTransform = (left: TheaterTransform, right: TheaterTransform) => transformKeys.every(key => left[key] === right[key])
const sameMediaFx = (left: unknown, right: unknown) => {
  const leftSpec = compactMediaFxSpec(left)
  const rightSpec = compactMediaFxSpec(right)
  return leftSpec && rightSpec ? mediaFxSpecsEqual(leftSpec, rightSpec) : leftSpec === rightSpec
}
const sameControllerStyle = (left: ControllerStyle, right: ControllerStyle) => (
  sameTransform(left.transform, right.transform)
  && left.enabled === right.enabled
  && left.fit === right.fit
  && left.playbackRate === right.playbackRate
  && left.blendMode === right.blendMode
  && left.fadeDurationMs === right.fadeDurationMs
  && sameMediaFx(left.mediaFx, right.mediaFx)
)
const normalizeControllerTransform = (input: Partial<TheaterTransform>, fallback: TheaterTransform) => {
  const transform = normalizeTheaterTransform(input, fallback)
  transform.x = fallback.x
  transform.width = fallback.width
  transform.height = Math.max(0.01, Math.min(1, transform.height))
  transform.y = Math.max(0, Math.min(1 - transform.height, transform.y))
  return transform
}
const resetControllerStyleHistory = () => {
  controllerStyleHistory.value = { past: [], future: [], transactionStart: null }
}
const recordControllerStyle = (previous: ControllerStyle, next: ControllerStyle) => {
  if (sameControllerStyle(previous, next) || controllerStyleHistory.value.transactionStart) return
  controllerStyleHistory.value = {
    ...controllerStyleHistory.value,
    past: [...controllerStyleHistory.value.past, clone(previous)],
    future: [],
  }
}
const setControllerTransform = (input: Partial<TheaterTransform>) => {
  if (!controllerStyle.value) return
  const previous = controllerStyle.value
  const next = { ...previous, transform: normalizeControllerTransform(input, previous.transform) }
  recordControllerStyle(previous, next)
  controllerStyle.value = next
}
const restoreControllerStyle = (snapshot: ControllerStyle, current: ControllerStyle): ControllerStyle => ({
  ...clone(snapshot),
  transform: normalizeControllerTransform(snapshot.transform, current.transform),
})
const controllerStyleHistoryActive = computed(() => (
  props.mode === 'controller' && activeTab.value === 'portrait'
))
const beginEditTransaction = () => {
  if (!controllerStyleHistoryActive.value) {
    editor.beginTransaction()
    return
  }
  if (!controllerStyle.value || controllerStyleHistory.value.transactionStart) return
  controllerStyleHistory.value = {
    ...controllerStyleHistory.value,
    transactionStart: clone(controllerStyle.value),
  }
}
const commitEditTransaction = () => {
  const start = controllerStyleHistory.value.transactionStart
  if (!start) {
    editor.commitTransaction()
    return
  }
  const current = controllerStyle.value
  const changed = Boolean(current && !sameControllerStyle(start, current))
  controllerStyleHistory.value = {
    past: changed ? [...controllerStyleHistory.value.past, clone(start)] : controllerStyleHistory.value.past,
    future: changed ? [] : controllerStyleHistory.value.future,
    transactionStart: null,
  }
}
const canUndo = computed(() => controllerStyleHistoryActive.value
  ? controllerStyleHistory.value.past.length > 0
  : editor.history.value.past.length > 0)
const canRedo = computed(() => controllerStyleHistoryActive.value
  ? controllerStyleHistory.value.future.length > 0
  : editor.history.value.future.length > 0)
const undo = () => {
  if (!controllerStyleHistoryActive.value) {
    editor.undo()
    return
  }
  commitEditTransaction()
  const previous = controllerStyleHistory.value.past.at(-1)
  if (!previous || !controllerStyle.value) return
  const current = clone(controllerStyle.value)
  controllerStyle.value = restoreControllerStyle(previous, current)
  controllerStyleHistory.value = {
    past: controllerStyleHistory.value.past.slice(0, -1),
    future: [current, ...controllerStyleHistory.value.future],
    transactionStart: null,
  }
}
const redo = () => {
  if (!controllerStyleHistoryActive.value) {
    editor.redo()
    return
  }
  commitEditTransaction()
  const next = controllerStyleHistory.value.future[0]
  if (!next || !controllerStyle.value) return
  const current = clone(controllerStyle.value)
  controllerStyle.value = restoreControllerStyle(next, current)
  controllerStyleHistory.value = {
    past: [...controllerStyleHistory.value.past, current],
    future: controllerStyleHistory.value.future.slice(1),
    transactionStart: null,
  }
}
const previewEnabled = ref(true)
const templatePopoverVisible = ref(false)
const templateSections = ref<WorldTheaterPresentationTemplateSection[]>(['portrait', 'speaker', 'content', 'dialogue'])
const externalPreview = typeof window !== 'undefined'
  && window.parent !== window
  && new URLSearchParams(window.location.hash.split('?')[1] || '').get('mode') === 'theater'
const fileInput = ref<HTMLInputElement | null>(null)
const s3Settings = ref<TheaterS3LibrarySettings | null>(null)
const s3PickerOpen = ref(false)
let s3SettingsGeneration = 0
const uploadPurpose = ref<TheaterAppearanceAsset['purpose']>('portrait')
const uploadAsset = ref<TheaterAppearanceAsset | null>(null)
const uploadPending = ref(false)
const uploadErrorCode = ref('')
let uploadGeneration = 0
let previewId = ''
let previewStarted = false

const postPreviewMessage = (type: 'start' | 'update' | 'stop') => {
  if (!externalPreview || !previewId) return
  // Vue props/computed values may contain readonly/reactive Proxy arrays. postMessage uses
  // structured clone, which cannot clone those Proxies, so normalize the whole bridge
  // payload to the same plain JSON shape used by persisted theater presentation data.
  const payload = clone({
    type: `sealchat.theater.appearance-preview.${type}`,
    previewId,
    draft: type === 'stop' ? undefined : previewDraft.value,
    selection: type === 'stop' ? undefined : editor.selection.value,
    activeSection: type === 'stop' ? undefined : activeTab.value === 'decorations' ? 'decorations' : activeTab.value,
    controllerArea: type === 'stop'
      ? undefined
      : props.mode === 'controller' && controllerStyle.value
        ? controllerStyle.value.transform
        : undefined,
    controllerPortraitStyle: type === 'stop' || props.mode !== 'controller' || !controllerStyle.value
      ? undefined
      : controllerStyle.value,
    multiplayerPortraitTransform: type === 'stop' || props.mode !== 'multiplayer' || !multiplayerTransform.value
      ? undefined
      : multiplayerTransform.value,
    previewName: props.previewName || '角色名',
    previewText: '夜色正好，我们该出发了。',
  })
  window.parent.postMessage(payload, window.location.origin)
}

const stopExternalPreview = () => {
  if (!previewStarted) return
  postPreviewMessage('stop')
  previewStarted = false
}

watch(() => [props.show, props.mode] as const, ([show, mode], previous) => {
  commitEditTransaction()
  uploadGeneration += 1
  resetControllerStyleHistory()
  if (!show) return
  // Switching character layouts keeps the same visual draft, including unapplied FX.
  if (previous?.[0] && (previous[1] === 'base' || previous[1] === 'multiplayer')
    && (mode === 'base' || mode === 'multiplayer')) {
    if (mode === 'multiplayer' && !multiplayerTransform.value && props.controllerTemplate) {
      editor.dispatch({ type: 'set-multiplayer-transform', transform: clone(props.controllerTemplate.portraitStyle.transform) })
    }
    activeTab.value = 'portrait'
    editor.dispatch({ type: 'select', target: { kind: 'portrait' } })
    return
  }
  previewId = `appearance-preview-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`
  previewStarted = false
  editor.state.value = createTheaterPresentationEditorState({
    mode: props.mode === 'variant' ? 'variant' : 'base',
    presentation: editorPresentation(),
    base: props.mode === 'multiplayer' ? editorPresentation() : props.base,
    patch: props.patch,
    worldTemplate: props.worldTemplate,
  })
  activeTab.value = props.mode === 'controller' ? 'dialogue' : 'portrait'
  controllerStyle.value = editablePortraitStyle()
  previewEnabled.value = true
  uploadAsset.value = null
  uploadPending.value = false
  uploadErrorCode.value = ''
}, { immediate: true })

watch(() => props.worldTemplate, (template) => {
  editor.state.value = {
    ...editor.state.value,
    worldTemplate: JSON.parse(JSON.stringify(template || {})) as WorldTheaterPresentationTemplate,
  }
}, { deep: true })

watch(
  () => [props.show, previewEnabled.value, editor.revision.value, props.previewName, controllerStyle.value] as const,
  ([show, enabled]) => {
    if (!externalPreview) return
    if (!show || !enabled) {
      stopExternalPreview()
      return
    }
    postPreviewMessage(previewStarted ? 'update' : 'start')
    previewStarted = true
  },
  { flush: 'post' },
)

const handlePreviewCommand = (event: MessageEvent) => {
  if (!externalPreview || event.origin !== window.location.origin || event.source !== window.parent) return
  const data = event.data as Record<string, unknown> | null
  if (!data || data.type !== 'sealchat.theater.appearance-preview.command' || data.previewId !== previewId) return
  if (data.phase === 'start') beginEditTransaction()
  if (data.phase === 'end') commitEditTransaction()
  if (data.command && typeof data.command === 'object') dispatch(data.command as TheaterEditorCommand, { transient: data.transient === true })
}

onMounted(() => window.addEventListener('message', handlePreviewCommand))
onBeforeUnmount(() => {
  s3SettingsGeneration++
  commitEditTransaction()
  stopExternalPreview()
  window.removeEventListener('message', handlePreviewCommand)
})

const uploading = computed(() => uploadPending.value || uploadAsset.value?.status === 'pending' || uploadAsset.value?.status === 'processing')
const canApply = computed(() => !uploading.value)
const canUpload = computed(() => Boolean(props.channelId && props.identityId))

const selectTab = (tab: 'portrait' | 'speaker' | 'content' | 'decorations' | 'dialogue') => {
  commitEditTransaction()
  activeTab.value = tab
  if (tab === 'portrait') editor.dispatch({ type: 'select', target: { kind: 'portrait' } })
  if (tab === 'speaker') editor.dispatch({ type: 'select', target: { kind: 'speaker' } })
  if (tab === 'content') editor.dispatch({ type: 'select', target: { kind: 'content' } })
  if (tab === 'decorations') {
    const first = editor.draft.value.portraitDecorations[0]
    editor.dispatch({ type: 'select', target: first ? { kind: 'decoration', id: first.id } : { kind: 'portrait' } })
  }
  if (tab === 'dialogue') editor.dispatch({ type: 'select', target: { kind: 'dialogue' } })
}

const triggerUpload = (purpose: TheaterAppearanceAsset['purpose']) => {
  if (!canUploadTheaterAppearancePurpose(props.mode, purpose)) return
  if (!canUpload.value || uploading.value || props.applying) return
  uploadPurpose.value = purpose
  fileInput.value?.click()
}

const isAnimatedPNG = async (file: File) => {
  let offset = 8
  while (offset + 12 <= file.size) {
    const header = new Uint8Array(await file.slice(offset, offset + 8).arrayBuffer())
    if (header.length < 8) return false
    const length = new DataView(header.buffer, header.byteOffset, header.byteLength).getUint32(0)
    const type = String.fromCharCode(...header.slice(4, 8))
    if (type === 'acTL') return true
    if (type === 'IDAT' || type === 'IEND') return false
    offset += 12 + length
  }
  return false
}

const isAnimatedWebP = async (file: File) => {
  const data = new Uint8Array(await file.slice(0, 21).arrayBuffer())
  if (data.length < 21) return false
  const chunk = String.fromCharCode(...data.slice(12, 16))
  return chunk === 'VP8X' && (data[20] & 0x02) !== 0
}

const appearanceFileType = (file: File) => {
  const declared = file.type.trim().toLowerCase()
  if (declared) return declared
  const extension = file.name.toLowerCase().match(/\.([a-z0-9]+)$/)?.[1]
  if (extension === 'jpg' || extension === 'jpeg') return 'image/jpeg'
  if (extension === 'png') return 'image/png'
  if (extension === 'webp') return 'image/webp'
  if (extension === 'gif') return 'image/gif'
  if (extension === 'webm') return 'video/webm'
  return ''
}

const prepareAppearanceFile = async (file: File) => {
  const mimeType = appearanceFileType(file)
  if (mimeType === 'video/webm' || mimeType === 'image/gif') return file
  if (mimeType !== 'image/png' && mimeType !== 'image/jpeg' && mimeType !== 'image/webp') return file
  if (mimeType === 'image/png' && await isAnimatedPNG(file)) return file
  if (mimeType === 'image/webp' && await isAnimatedWebP(file)) return file
  return compressImage(file, { maxWidth: 1920, maxHeight: 1920, mimeType: 'image/webp' })
}

const applyReadyMedia = (asset: TheaterAppearanceAsset) => {
  if (!asset.media) return
  if (asset.purpose === 'portrait') {
    editor.dispatch({ type: 'set-media', target: { kind: 'portrait' }, media: asset.media })
    return
  }
  if (asset.purpose === 'dialogue-frame') {
    editor.dispatch({ type: 'set-media', target: { kind: 'dialogue-frame' }, media: asset.media })
    editor.dispatch({ type: 'select', target: { kind: 'dialogue' } })
    return
  }
  const layer = createTheaterVisualLayer(asset.media, 'portrait')
  editor.dispatch({ type: 'add-decoration', layer })
}

const runAppearanceAssetUpload = async (start: () => Promise<TheaterAppearanceAsset>) => {
  uploadErrorCode.value = ''
  const generation = uploadGeneration
  uploadPending.value = true
  try {
    const initial = await start()
    const ready = await waitForTheaterAppearanceAsset(props.channelId, initial, (asset) => {
      if (generation === uploadGeneration && props.show) uploadAsset.value = asset
    })
    if (generation !== uploadGeneration || !props.show) return
    if (ready.status === 'ready') applyReadyMedia(ready)
    if (ready.status === 'failed') uploadErrorCode.value = ready.failureCode || 'ASSET_PROCESSING_FAILED'
  } catch (error) {
    if (generation !== uploadGeneration || !props.show) return
    uploadErrorCode.value = getTheaterAssetErrorCode(error)
    uploadAsset.value = null
  } finally {
    if (generation === uploadGeneration) uploadPending.value = false
  }
}

const handleFile = async (event: Event) => {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file || !canUpload.value || uploading.value || props.applying) return
  await runAppearanceAssetUpload(async () => uploadTheaterAppearanceAsset({
    channelId: props.channelId,
    identityId: props.identityId,
    variantId: props.variantId || undefined,
    targetUserId: props.targetUserId || undefined,
    purpose: uploadPurpose.value,
    file: await prepareAppearanceFile(file),
  }))
}

// S3 素材源与本地文件一样只是来源：服务端读取对象流，再走外观资源的权限与归属校验。
const s3Scope = computed(() => ({ worldId: props.worldId || '', channelId: props.channelId }))
const s3PickerSettings = computed(() => (s3Settings.value ? { ...s3Settings.value, canWrite: false, canDelete: false } : null))
const canPickFromS3 = computed(() => Boolean(canUpload.value && s3Settings.value?.enabled && s3Settings.value.canBrowse))
const s3PickPurpose = computed<TheaterAppearanceAsset['purpose'] | null>(() => {
  if (activeTab.value === 'portrait') return canUploadTheaterAppearancePurpose(props.mode, 'portrait') ? 'portrait' : null
  if (activeTab.value === 'decorations') return editor.draft.value.portraitDecorations.length < MAX_THEATER_PORTRAIT_DECORATIONS ? 'portrait-decoration' : null
  if (activeTab.value === 'dialogue') return 'dialogue-frame'
  return null
})

const fetchS3Settings = async () => {
  const generation = ++s3SettingsGeneration
  const scope = s3Scope.value
  s3Settings.value = null
  if (!props.show || !canUpload.value || !scope.worldId || !scope.channelId) return
  try {
    const settings = await getTheaterAppearanceS3Settings(scope)
    if (generation === s3SettingsGeneration) s3Settings.value = settings
  } catch {
    if (generation === s3SettingsGeneration) s3Settings.value = null
  }
}

const openS3Picker = () => {
  const purpose = s3PickPurpose.value
  if (!purpose || !canPickFromS3.value || uploading.value || props.applying) return
  uploadPurpose.value = purpose
  s3PickerOpen.value = true
}

const handleS3Pick = async (entry: TheaterS3LibraryEntry) => {
  s3PickerOpen.value = false
  if (!canUpload.value || uploading.value || props.applying) return
  await runAppearanceAssetUpload(() => importTheaterAppearanceAssetFromS3({
    channelId: props.channelId,
    identityId: props.identityId,
    variantId: props.variantId || undefined,
    targetUserId: props.targetUserId || undefined,
    purpose: uploadPurpose.value,
    path: entry.path,
  }))
}

watch(() => [props.show, props.channelId, props.identityId, props.worldId, props.variantId, props.targetUserId] as const, () => {
  s3PickerOpen.value = false
  void fetchS3Settings()
}, { immediate: true })
watch(activeTab, () => { s3PickerOpen.value = false })

const dispatch = (command: TheaterEditorCommand, options?: { transient?: boolean }) => {
  if (command.type === 'select') {
    commitEditTransaction()
    if (command.target.kind === 'portrait') activeTab.value = 'portrait'
    if (command.target.kind === 'decoration') activeTab.value = 'decorations'
    if (command.target.kind === 'speaker') activeTab.value = 'speaker'
    if (command.target.kind === 'content') activeTab.value = 'content'
    if (command.target.kind === 'dialogue' || command.target.kind === 'dialogue-frame') activeTab.value = 'dialogue'
  }
  if (command.type === 'set-transform' && command.target.kind === 'portrait') {
    if (props.mode === 'controller' && controllerStyle.value) {
      setControllerTransform(command.transform)
      return
    }
    if (props.mode === 'multiplayer' && multiplayerTransform.value) {
      editor.dispatch({
        type: 'set-multiplayer-transform',
        transform: normalizeControllerTransform(command.transform, multiplayerTransform.value),
      }, options)
      return
    }
  }
  editor.dispatch(command, options)
}
const updateControllerStyle = (style: ControllerStyle) => {
  if (!controllerStyle.value) return
  const current = controllerStyle.value
  const next = { ...clone(style), transform: normalizeControllerTransform(style.transform, current.transform) }
  recordControllerStyle(current, next)
  controllerStyle.value = next
}
const close = () => {
  if (props.applying) return
  commitEditTransaction()
  stopExternalPreview()
  emit('update:show', false)
}
const apply = () => {
  if (!canApply.value || props.applying) return
  commitEditTransaction()
  if (props.mode === 'controller' && controllerStyle.value) {
    emit('applyController', { presentation: { ...theaterPresentationSchema.parse(editor.result.value), portrait: null }, portraitStyle: JSON.parse(JSON.stringify(controllerStyle.value)) })
    return
  }
  if (props.mode === 'multiplayer') {
    emit('applyMultiplayer', buildMultiplayerTheaterPresentationApply(editor.draft.value))
    return
  }
  const result = props.mode === 'variant'
    ? theaterPresentationPatchSchema.parse(editor.result.value)
    : theaterPresentationSchema.parse(editor.result.value)
  emit('apply', result)
}
const setWorldTemplate = () => {
  if (!templateSections.value.length || props.worldTemplateSaving) return
  emit('setWorldTemplate', [...templateSections.value], theaterPresentationSchema.parse(editor.draft.value))
  templatePopoverVisible.value = false
}
</script>

<template>
  <n-modal :show="show" :mask-closable="false" :auto-focus="false" @update:show="$event ? emit('update:show', true) : close()">
    <div class="theater-editor-modal" :class="{ 'is-external-preview': externalPreview }" data-testid="theater-presentation-editor">
      <header class="theater-editor-modal__header">
        <div>
          <div class="theater-editor-modal__title-row">
            <div class="theater-editor-modal__title">小剧场演出外观</div>
            <n-button v-if="controllerTemplate && (mode === 'base' || mode === 'multiplayer')" size="tiny" :disabled="applying || uploading" :type="mode === 'multiplayer' ? 'primary' : 'default'" secondary @click="emit('toggleEditorMode')">
              <template #icon><n-icon><component :is="mode === 'multiplayer' ? Users : User" /></n-icon></template>
              {{ mode === 'multiplayer' ? '多人' : '单人' }}
            </n-button>
          </div>
          <div class="theater-editor-modal__subtitle">{{ mode === 'controller' ? '全局对话框 · 多人公共演出设定' : mode === 'multiplayer' ? '当前角色 · 多人立绘调整' : mode === 'variant' ? '差分覆盖' : '频道角色基础外观' }}</div>
        </div>
        <div class="theater-editor-modal__header-actions">
          <n-popover v-if="canSetWorldTemplate && mode !== 'controller' && mode !== 'multiplayer'" v-model:show="templatePopoverVisible" trigger="click" placement="bottom-end">
            <template #trigger>
              <n-button size="small" secondary :loading="worldTemplateSaving">
                <template #icon><n-icon><Template /></n-icon></template>
                覆盖世界默认
              </n-button>
            </template>
            <div class="theater-editor-modal__template-popover">
              <div class="theater-editor-modal__template-title">选择覆盖部分</div>
              <n-checkbox-group v-model:value="templateSections">
                <n-space vertical size="small">
                  <n-checkbox value="portrait">立绘配置（不含图片）</n-checkbox>
                  <n-checkbox value="speaker">昵称</n-checkbox>
                  <n-checkbox value="content">聊天内容</n-checkbox>
                  <n-checkbox value="dialogue">对话框设定（含图片）</n-checkbox>
                </n-space>
              </n-checkbox-group>
              <n-button type="primary" size="small" :disabled="!templateSections.length" @click="setWorldTemplate">设为世界默认</n-button>
            </div>
          </n-popover>
          <n-tooltip><template #trigger><n-switch v-model:value="previewEnabled" size="small" /></template>编辑预览</n-tooltip>
          <n-tooltip><template #trigger><n-button circle quaternary :disabled="!canUndo" @click="undo"><template #icon><n-icon><ArrowBackUp /></n-icon></template></n-button></template>撤销</n-tooltip>
          <n-tooltip><template #trigger><n-button circle quaternary :disabled="!canRedo" @click="redo"><template #icon><n-icon><ArrowForwardUp /></n-icon></template></n-button></template>重做</n-tooltip>
          <n-tooltip><template #trigger><n-button circle quaternary :disabled="applying" @click="close"><template #icon><n-icon><X /></n-icon></template></n-button></template>关闭</n-tooltip>
        </div>
      </header>

      <div class="theater-editor-modal__toolbar">
        <n-tabs :value="activeTab" type="segment" size="small" @update:value="selectTab">
          <n-tab name="portrait">{{ mode === 'controller' ? '多人立绘默认状态' : '立绘' }}</n-tab>
          <n-tab v-if="mode !== 'multiplayer'" name="speaker">昵称</n-tab>
          <n-tab v-if="mode !== 'multiplayer'" name="content">聊天内容</n-tab>
          <n-tab v-if="mode !== 'multiplayer'" name="decorations">{{ mode === 'controller' ? '公共装饰' : '立绘装饰' }}</n-tab>
          <n-tab v-if="mode !== 'multiplayer'" name="dialogue">对话框</n-tab>
        </n-tabs>
      </div>

      <div class="theater-editor-modal__workspace">
        <main class="theater-editor-modal__preview">
          <section v-if="s3PickerOpen && s3PickerSettings" class="theater-editor-modal__s3" aria-label="从 S3 素材源选择">
            <header>
              <span>S3 素材源 · 双击选择图片或 WebM</span>
              <n-button text size="tiny" aria-label="关闭 S3 素材源" @click="s3PickerOpen = false"><n-icon><X /></n-icon></n-button>
            </header>
            <TheaterS3LibraryPanel :scope="s3Scope" :settings="s3PickerSettings" pick-label="使用此素材" menu-class="theater-editor-s3-menu" @pick="handleS3Pick" />
          </section>
          <TheaterPresentationPreview
            :draft="previewDraft"
            :selection="editor.selection.value"
            :active-section="activeTab === 'decorations' ? 'decorations' : activeTab"
            :preview-enabled="previewEnabled"
            :preview-name="previewName"
            :controller-area="mode === 'controller' ? controllerStyle?.transform : undefined"
            :controller-portrait-style="mode === 'controller' ? controllerStyle || undefined : undefined"
            :multiplayer-portrait-transform="mode === 'multiplayer' ? multiplayerTransform : undefined"
            @dispatch="dispatch"
            @gesture-start="beginEditTransaction"
            @gesture-end="commitEditTransaction"
          />
          <div class="theater-editor-modal__asset-row">
            <n-button v-if="activeTab === 'portrait' && canUploadTheaterAppearancePurpose(mode, 'portrait')" size="small" :disabled="!canUpload || uploading || applying" @click="triggerUpload('portrait')"><template #icon><n-icon><Photo /></n-icon></template>上传立绘</n-button>
            <span v-if="mode === 'multiplayer'" class="theater-editor-modal__hint">角色视觉效果共用，多人布局独立保存</span>
            <n-button v-if="activeTab === 'decorations'" size="small" :disabled="!canUpload || uploading || editor.draft.value.portraitDecorations.length >= MAX_THEATER_PORTRAIT_DECORATIONS" @click="triggerUpload('portrait-decoration')"><template #icon><n-icon><Plus /></n-icon></template>添加装饰</n-button>
            <n-button v-if="activeTab === 'dialogue'" size="small" :disabled="!canUpload || uploading" @click="triggerUpload('dialogue-frame')"><template #icon><n-icon><Photo /></n-icon></template>上传对话框</n-button>
            <n-button v-if="canPickFromS3 && s3PickPurpose" size="small" :disabled="uploading || applying" :type="s3PickerOpen ? 'primary' : 'default'" secondary @click="s3PickerOpen ? (s3PickerOpen = false) : openS3Picker()"><template #icon><n-icon><Cloud /></n-icon></template>从 S3 选择</n-button>
            <span v-if="!canUpload" class="theater-editor-modal__hint">先保存频道角色，才能上传演出资源</span>
            <span v-else-if="uploading" class="theater-editor-modal__progress">处理中 {{ Math.round((uploadAsset?.progress || 0) * 100) }}%</span>
            <span v-else-if="uploadErrorCode" class="theater-editor-modal__error">{{ uploadErrorCode }}</span>
            <span v-else-if="uploadAsset?.status === 'ready'" class="theater-editor-modal__ready">资源已就绪</span>
          </div>
          <input ref="fileInput" class="theater-editor-modal__file" type="file" accept="image/png,image/jpeg,image/webp,image/gif,video/webm" @change="handleFile">
        </main>

        <aside class="theater-editor-modal__inspector">
          <TheaterPresentationInspector
            :key="previewId"
            :draft="editor.draft.value"
            :selection="editor.selection.value"
            :mode="mode === 'variant' ? 'variant' : 'base'"
            :section-modes="editor.sectionModes.value"
            :portrait-style="mode === 'controller' ? controllerStyle : null"
            :portrait-transform="mode === 'multiplayer' ? multiplayerTransform : undefined"
            :portrait-auto-width="mode === 'controller' || mode === 'multiplayer'"
            :show-narration="mode !== 'multiplayer'"
            @dispatch="dispatch"
            @update:portrait-style="updateControllerStyle"
            @transaction-start="beginEditTransaction"
            @transaction-end="commitEditTransaction"
          />
        </aside>
      </div>

      <footer class="theater-editor-modal__footer">
        <n-button :disabled="applying" @click="close">取消</n-button>
        <n-button type="primary" :loading="applying" :disabled="!canApply" @click="apply">应用</n-button>
      </footer>
    </div>
  </n-modal>
</template>

<style scoped>
.theater-editor-modal { width: min(1180px, calc(100vw - 32px)); max-height: calc(100vh - 32px); display: flex; flex-direction: column; overflow: hidden; color: var(--sc-text-primary, #0f172a); background: var(--sc-bg-elevated, #fff); border: 1px solid var(--sc-border-strong, rgba(15,23,42,.15)); border-radius: 6px; box-shadow: 0 18px 50px rgba(0,0,0,.24); }
.theater-editor-modal__header, .theater-editor-modal__toolbar, .theater-editor-modal__footer { display: flex; align-items: center; justify-content: space-between; gap: 12px; padding: 12px 16px; border-bottom: 1px solid var(--sc-border-mute, rgba(148,163,184,.24)); }
.theater-editor-modal__title { font-size: 16px; font-weight: 700; }
.theater-editor-modal__title-row { display: flex; align-items: center; gap: 8px; }
.theater-editor-modal__subtitle, .theater-editor-modal__hint { color: var(--sc-text-secondary, #64748b); font-size: 12px; }
.theater-editor-modal__header-actions, .theater-editor-modal__asset-row { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; }
.theater-editor-modal__template-popover { display: flex; min-width: 210px; flex-direction: column; gap: 12px; }
.theater-editor-modal__template-title { font-size: 13px; font-weight: 600; }
.theater-editor-modal__toolbar :deep(.n-tabs) { width: 100%; }
.theater-editor-modal__workspace { display: grid; grid-template-columns: minmax(0, 1fr) 290px; min-height: 0; overflow: hidden; }
.theater-editor-modal.is-external-preview { width: min(460px, calc(100vw - 16px)); height: calc(100dvh - 16px); max-height: calc(100dvh - 16px); }
.theater-editor-modal.is-external-preview .theater-editor-modal__workspace { grid-template-columns: 1fr; overflow-y: auto; }
.theater-editor-modal.is-external-preview .theater-editor-modal__preview { min-height: auto; }
.theater-editor-modal.is-external-preview .theater-editor-modal__preview :deep(.theater-preview-wrap) { display: none; }
.theater-editor-modal.is-external-preview .theater-editor-modal__inspector { border-left: 0; border-top: 1px solid var(--sc-border-mute, rgba(148,163,184,.24)); overflow: visible; }
.theater-editor-modal__preview { position: relative; min-width: 0; min-height: 0; overflow: hidden; background: #15171b; display: grid; grid-template-rows: minmax(0, 1fr) auto; }
.theater-editor-modal__s3 {
  --theater-accent: var(--sc-primary-color, #3b82f6);
  --theater-panel: var(--sc-bg-elevated, #fff);
  --theater-panel-muted: color-mix(in srgb, var(--sc-text-primary, #0f172a) 6%, transparent);
  --theater-border: var(--sc-border-mute, rgba(148, 163, 184, .24));
  position: absolute; inset: 8px 8px 56px; z-index: 3; display: flex; flex-direction: column; min-height: 0; overflow: hidden;
  border: 1px solid var(--sc-border-strong, rgba(15, 23, 42, .15)); border-radius: 6px;
  color: var(--sc-text-primary, #0f172a); background: var(--sc-bg-elevated, #fff); box-shadow: 0 12px 32px rgba(0, 0, 0, .28);
}
.theater-editor-modal__s3 > header { flex: 0 0 30px; display: flex; align-items: center; justify-content: space-between; gap: 8px; padding: 0 8px; color: var(--sc-text-secondary, #64748b); font-size: 11px; font-weight: 600; }
.theater-editor-modal__preview :deep(.theater-preview-wrap) { min-height: 0; }
.theater-editor-modal__preview :deep(.theater-preview) { min-height: 0; }
.theater-editor-modal__inspector { min-width: 0; overflow-y: auto; padding: 14px; border-left: 1px solid var(--sc-border-mute, rgba(148,163,184,.24)); }
.theater-editor-modal__asset-row { min-height: 48px; padding: 8px 14px; color: rgba(255,255,255,.78); border-top: 1px solid rgba(255,255,255,.08); }
.theater-editor-modal__progress { color: #93c5fd; }.theater-editor-modal__ready { color: #86efac; }.theater-editor-modal__error { color: #fca5a5; font-family: monospace; }
.theater-editor-modal__file { display: none; }
.theater-editor-modal__footer { justify-content: flex-end; border-top: 1px solid var(--sc-border-mute, rgba(148,163,184,.24)); border-bottom: 0; }
@media (max-width: 760px) {
  .theater-editor-modal { width: 100vw; height: 100dvh; max-height: 100dvh; border-radius: 0; }
  .theater-editor-modal__header, .theater-editor-modal__toolbar, .theater-editor-modal__footer { padding: 10px 12px; }
  .theater-editor-modal__toolbar { align-items: stretch; flex-direction: column; }
  .theater-editor-modal__toolbar :deep(.n-tabs) { width: 100%; }
  .theater-editor-modal__workspace { grid-template-columns: 1fr; overflow-y: auto; }
  .theater-editor-modal__preview { overflow: visible; }
  .theater-editor-modal__s3 { position: fixed; inset: 8px; z-index: 20; }
  .theater-editor-modal__inspector { border-left: 0; border-top: 1px solid var(--sc-border-mute, rgba(148,163,184,.24)); overflow: visible; }
}
</style>
