<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import {
  NButton,
  NButtonGroup,
  NCheckbox,
  NColorPicker,
  NIcon,
  NInput,
  NInputNumber,
  NRadioButton,
  NRadioGroup,
  NSelect,
  NSlider,
  NDropdown,
  useDialog,
} from 'naive-ui'
import { ArrowDown, ArrowUp, ChevronDown, ChevronRight, Code, Edit, Eye, EyeOff, Filter, Folder, GripVertical, LetterT, Photo, Pin, Pinned, PlayerPlay, Search, Stars, Trash, Upload, X } from '@vicons/tabler'

import { setStageObjectMediaFx, stageObjectMediaFx, type StageObject } from '../shared/stage-types'
import { mediaFxHasContent, resolveMediaFxCapabilities, type MediaFxSpec } from '@/features/media-fx/media-fx'
import { mediaFxGpuSupported, subscribeMediaFxGpuAvailability } from '@/features/media-fx/media-fx-gpu'
import MediaFxPanel from '@/features/media-fx/MediaFxPanel.vue'
import type { AudioAsset } from '@/types/audio'
import { compareStageLayersTopToBottom } from '../stage/stage-layer-order'
import type { TheaterEffectPanelAdapter } from './theater-effect-panel-adapter'
import type { TheaterPanelFolder, TheaterPanelItem } from './theater-panel-organizer'
import { useTheaterPointerSort, type TheaterPointerDrag, type TheaterPointerTarget } from './useTheaterPointerSort'
import TheaterEffectWebCodeEditor from './TheaterEffectWebCodeEditor.vue'
import {
  isTheaterEffectObject,
  setTheaterEffectConfig,
  theaterBuiltinEffectThemes,
  theaterEffectConfigFromObject,
  type TheaterEffectConfig,
  type TheaterEffectKind,
} from './theater-effect-types'

const props = withDefaults(defineProps<{
  objects: StageObject[]
  selectedId: string | null
  adapter: TheaterEffectPanelAdapter
  canEdit: boolean
  canAdd?: boolean
  canUpload: boolean
  editingTarget?: 'frame' | 'media'
  audioAssets: AudioAsset[]
  audioLoading: boolean
  audioUploading: boolean
  audioError: string
  organizerFolders: TheaterPanelFolder[]
  organizerItems: TheaterPanelItem[]
  // 'split' puts the list beside the editor for wide hosts outside the stage.
  layout?: 'stack' | 'split'
  // Offers text effects, which the host edits in its own editor.
  textEffects?: boolean
}>(), { canAdd: true, layout: 'stack' })

const emit = defineEmits<{
  upload: [objectId: string]
  addText: []
  editText: [object: StageObject]
  uploadAudio: [objectId: string, file: File]
  mediaUrl: [objectId: string, value: string, video: boolean]
  createFolder: [done: (folder: TheaterPanelFolder | null) => void]
  renameFolder: [folderId: string, name: string]
  deleteFolder: [folderId: string]
  collapseFolder: [folderId: string, collapsed: boolean]
  reorderFolders: [folderIds: string[]]
  reorderItems: [folderId: string, targetIds: string[]]
  'update:editingTarget': [value: 'frame' | 'media']
}>()

const effects = computed(() => props.objects
  .filter(isTheaterEffectObject)
  .sort(compareStageLayersTopToBottom))
const filteredEffects = computed(() => effects.value.filter(matchesEffectFilter))
const checkedEffectIds = ref<string[]>([])
const editingFolderId = ref('')
const folderNameDraft = ref('')
const folderNameInputRef = ref<HTMLInputElement | null>(null)
const effectFolders = computed(() => props.organizerFolders
  .filter((folder) => folder.domain === 'effect')
  .sort((left, right) => left.sortOrder - right.sortOrder || left.id.localeCompare(right.id)))
const effectItemMap = computed(() => new Map(props.organizerItems
  .filter((item) => item.domain === 'effect')
  .map((item) => [item.targetId, item])))
const orderedFolderEffects = (folderId: string) => effects.value
  .filter((object) => (effectItemMap.value.get(object.id)?.folderId || '') === folderId)
  .sort((left, right) => {
    const leftOrder = effectItemMap.value.get(left.id)?.sortOrder ?? Number.MAX_SAFE_INTEGER
    const rightOrder = effectItemMap.value.get(right.id)?.sortOrder ?? Number.MAX_SAFE_INTEGER
    return leftOrder - rightOrder || left.name.localeCompare(right.name)
  })
const folderEffects = (folderId: string) => orderedFolderEffects(folderId).filter(matchesEffectFilter)
const moveOptions = computed(() => [
  { label: '未分类', key: '' },
  ...effectFolders.value.map((folder) => ({ label: folder.name, key: folder.id })),
])
const selectedEffect = computed(() => {
  const object = effects.value.find((item) => item.id === props.selectedId)
  return isTheaterEffectObject(object) ? object : null
})
const config = computed(() => selectedEffect.value ? theaterEffectConfigFromObject(selectedEffect.value) : null)
const hasMedia = computed(() => Boolean(config.value?.media || selectedEffect.value?.image))
const hasMediaField = computed(() => config.value?.kind === 'builtin' || config.value?.kind === 'media')
const hasAnimatedMedia = computed(() => (config.value?.media || selectedEffect.value?.image)?.animated === true)
// Media effects share StageObject.metadata.mediaFx with image objects; the effect
// config itself carries no Media FX fields.
const mediaFx = computed(() => selectedEffect.value ? stageObjectMediaFx(selectedEffect.value) : null)
const mediaFxActive = computed(() => mediaFxHasContent(mediaFx.value))
const mediaFxGpuAvailable = ref(mediaFxGpuSupported())
const unsubscribeMediaFxGpuAvailability = subscribeMediaFxGpuAvailability((available) => {
  mediaFxGpuAvailable.value = available
})
// Media-only video assets are processed live by TheaterEffectMediaVideo, so they get
// advanced / temporal; other effect media keeps its current DOM capabilities.
const mediaFxCapabilities = computed(() => {
  const media = config.value?.media || selectedEffect.value?.image
  const video = media?.mimeType?.startsWith('video/') === true && config.value?.kind === 'media'
  return resolveMediaFxCapabilities(
    'dom',
    media?.animated === true || media?.mimeType?.startsWith('video/') === true,
    video && mediaFxGpuAvailable.value,
    video && mediaFxGpuAvailable.value,
    video,
  )
})
const keywordDraft = ref('')
const targetActorNameDraft = ref('')
const audioInputRef = ref<HTMLInputElement | null>(null)
const pendingAudioEffectId = ref('')
const dialog = useDialog()
const effectSearch = ref('')
const effectKindFilter = ref<'all' | TheaterEffectKind>('all')
const effectVisibilityFilter = ref<'all' | 'visible' | 'hidden'>('all')
const effectListHeight = ref(190)
let effectListResizeStartY = 0
let effectListResizeStartHeight = 0

watch(
  [
    () => selectedEffect.value?.id,
    () => config.value?.keywords.join('\n') || '',
    () => config.value?.targetActorName || '',
  ],
  ([, keywords, targetActorName]) => {
    keywordDraft.value = keywords
    targetActorNameDraft.value = targetActorName
  },
  { immediate: true },
)

const themeOptions = theaterBuiltinEffectThemes.map((theme) => ({ label: theme, value: theme }))
const kindOptions = [
  { label: '内置特效', value: 'builtin' },
  { label: '媒体', value: 'media' },
  { label: '网页代码', value: 'web' },
]
const textSummaries = computed(() => {
  const summaries = new Map<string, string>()
  if (props.textEffects) for (const object of effects.value) {
    const effect = theaterEffectConfigFromObject(object)
    if (effect.kind === 'text') summaries.set(object.id,
      `${object.visible ? '已启用' : '已停用'} · ${effect.durationMs / 1000} 秒 · ${effect.keywords.join('、') || '无关键词'}`)
  }
  return summaries
})
const effectKindLabels: Record<TheaterEffectKind, string> = { builtin: '内置特效', media: '媒体特效', web: '网页代码特效', text: '特效文字' }
const effectKindIcons = { builtin: Stars, media: Photo, web: Code, text: LetterT }
const effectKindIcon = (object: StageObject) => effectKindIcons[theaterEffectConfigFromObject(object).kind]
const audioOptions = computed(() => {
  const options = props.audioAssets
  .filter((asset) => !asset.transcodeStatus || asset.transcodeStatus === 'ready')
    .map((asset) => ({ label: asset.name, value: asset.id }))
  const selected = config.value?.audio
  if (selected && !options.some((option) => option.value === selected.assetId)) {
    options.unshift({ label: selected.name || selected.assetId, value: selected.assetId })
  }
  return options
})

const matchesEffectFilter = (object: StageObject) => {
  const normalizedSearch = effectSearch.value.trim().toLocaleLowerCase()
  const effectConfig = theaterEffectConfigFromObject(object)
  if (normalizedSearch && ![object.name, ...effectConfig.keywords].some((value) => value.toLocaleLowerCase().includes(normalizedSearch))) return false
  if (effectKindFilter.value !== 'all' && effectConfig.kind !== effectKindFilter.value) return false
  if (effectVisibilityFilter.value === 'visible' && !object.visible) return false
  if (effectVisibilityFilter.value === 'hidden' && object.visible) return false
  return true
}

const effectFilterCount = computed(() => Number(Boolean(effectSearch.value.trim()))
  + Number(effectKindFilter.value !== 'all')
  + Number(effectVisibilityFilter.value !== 'all'))
const filteredEffectFolders = computed(() => effectFolders.value.filter((folder) => (
  effectFilterCount.value === 0 || folderEffects(folder.id).length > 0
)))
const showUncategorizedEffects = computed(() => (
  effectFilterCount.value === 0 || folderEffects('').length > 0
))
const cycleEffectKindFilter = () => {
  effectKindFilter.value = effectKindFilter.value === 'all'
    ? 'builtin'
    : effectKindFilter.value === 'builtin'
      ? 'media'
      : effectKindFilter.value === 'media'
        ? 'web'
        : effectKindFilter.value === 'web' && props.textEffects
          ? 'text'
          : 'all'
}
const cycleEffectVisibilityFilter = () => {
  effectVisibilityFilter.value = effectVisibilityFilter.value === 'all'
    ? 'visible'
    : effectVisibilityFilter.value === 'visible'
      ? 'hidden'
      : 'all'
}
const resetEffectFilters = () => {
  effectSearch.value = ''
  effectKindFilter.value = 'all'
  effectVisibilityFilter.value = 'all'
}

const startEffectListResize = (event: PointerEvent) => {
  const handle = event.currentTarget as HTMLElement
  handle.setPointerCapture(event.pointerId)
  effectListResizeStartY = event.clientY
  effectListResizeStartHeight = effectListHeight.value
  event.preventDefault()
}

const resizeEffectList = (event: PointerEvent) => {
  const target = event.currentTarget
  if (!(target instanceof HTMLElement) || !target.hasPointerCapture(event.pointerId)) return
  const panel = target.closest<HTMLElement>('.theater-effect-panel-content')
  const maxHeight = Math.max(120, (panel?.clientHeight || 420) - 180)
  effectListHeight.value = Math.min(maxHeight, Math.max(120, effectListResizeStartHeight + event.clientY - effectListResizeStartY))
}

const finishEffectListResize = (event: PointerEvent) => {
  const handle = event.currentTarget as HTMLElement
  if (handle.hasPointerCapture(event.pointerId)) handle.releasePointerCapture(event.pointerId)
}

const editConfig = (label: string, mutate: (value: TheaterEffectConfig) => void) => {
  const object = selectedEffect.value
  if (!object || !props.canEdit) return
  props.adapter.edit(label, [object.id], (target) => {
    const next = theaterEffectConfigFromObject(target)
    mutate(next)
    setTheaterEffectConfig(target, next)
  })
}

let mediaFxEditing = false
const beginMediaFxEdit = () => {
  if (mediaFxEditing || !selectedEffect.value || !props.canEdit || !props.adapter.scene) return
  props.adapter.scene.beginEdit('修改特效图像效果')
  mediaFxEditing = true
}
const endMediaFxEdit = () => {
  if (!mediaFxEditing) return
  mediaFxEditing = false
  props.adapter.scene?.commitEdit()
}
const updateMediaFx = (spec: MediaFxSpec) => {
  const object = selectedEffect.value
  if (!object || !props.canEdit) return
  if (mediaFxEditing) setStageObjectMediaFx(object, spec)
  else props.adapter.edit('修改特效图像效果', [object.id], (target) => setStageObjectMediaFx(target, spec))
}

const webCodeEditorVisible = ref(false)

watch(() => selectedEffect.value?.id, () => {
  endMediaFxEdit()
  webCodeEditorVisible.value = false
})

// Web effects have no media layer to drag, so keep the canvas on the frame target.
watch(() => config.value?.kind, (kind) => {
  if (kind === 'web' && props.editingTarget === 'media') emit('update:editingTarget', 'frame')
}, { immediate: true })

const saveWebCode = (html: string) => {
  editConfig('修改网页特效代码', (next) => { next.web = { html } })
  webCodeEditorVisible.value = false
}

onBeforeUnmount(() => {
  endMediaFxEdit()
  unsubscribeMediaFxGpuAvailability()
})

const addEffect = (kind: TheaterEffectKind) => {
  if (props.canEdit && props.canAdd !== false) props.adapter.add(kind)
}

const createFolder = () => {
  emit('createFolder', (folder) => {
    if (folder) startFolderRename(folder)
  })
}

const startFolderRename = (folder: TheaterPanelFolder) => {
  editingFolderId.value = folder.id
  folderNameDraft.value = folder.name
  void nextTick(() => {
    folderNameInputRef.value?.focus()
    folderNameInputRef.value?.select()
  })
}

const finishFolderRename = (folder: TheaterPanelFolder) => {
  if (editingFolderId.value !== folder.id) return
  const name = folderNameDraft.value.trim()
  editingFolderId.value = ''
  if (name && name !== folder.name) emit('renameFolder', folder.id, name)
}

const deleteFolder = (folder: TheaterPanelFolder) => {
  if (window.confirm(`删除文件夹“${folder.name}”？其中特效将移到未分类。`)) emit('deleteFolder', folder.id)
}

const setEffectsVisible = (ids: string[], visible: boolean) => {
  if (!props.canEdit || !ids.length) return
  props.adapter.edit(visible ? '批量启用特效' : '批量停用特效', ids, (object) => { object.visible = visible })
}

const toggleEffectVisibility = (object: StageObject) => {
  if (props.adapter.scene) props.adapter.scene.setVisible(object.id, !object.visible)
  else setEffectsVisible([object.id], !object.visible)
}

const setEffectCrossScene = (object: StageObject, crossScene: boolean) => {
  if (!props.canEdit || !isTheaterEffectObject(object)) return
  props.adapter.scene?.setFixed(object.id, crossScene)
}

const folderVisibility = (folderId: string) => {
  const values = folderEffects(folderId).map((object) => object.visible)
  if (!values.length) return true
  if (values.every(Boolean)) return true
  if (values.every((value) => !value)) return false
  return null
}

const deleteCheckedEffects = () => {
  if (!checkedEffectIds.value.length || !window.confirm(`删除选中的 ${checkedEffectIds.value.length} 个特效？`)) return
  props.adapter.remove(checkedEffectIds.value)
  checkedEffectIds.value = []
}

const moveTargets = (folderId: string, targetIds: string[]) => {
  const existing = orderedFolderEffects(folderId).map((object) => object.id).filter((id) => !targetIds.includes(id))
  emit('reorderItems', folderId, [...existing, ...targetIds])
}

const moveChecked = (folderId: string | number) => {
  if (!checkedEffectIds.value.length) return
  moveTargets(String(folderId), checkedEffectIds.value)
  checkedEffectIds.value = []
}

const handlePointerDrop = (drag: TheaterPointerDrag, target: TheaterPointerTarget) => {
  if (drag.kind === 'folder') {
    if (target.kind !== 'folder' || drag.ids[0] === target.id) return
    const ids = effectFolders.value.map((folder) => folder.id).filter((id) => id !== drag.ids[0])
    const targetIndex = ids.indexOf(target.id)
    ids.splice(targetIndex < 0 ? ids.length : targetIndex, 0, drag.ids[0])
    emit('reorderFolders', ids)
    return
  }
  const moved = drag.ids
  const folderId = target.folderId
  if (target.kind !== 'item') {
    moveTargets(folderId, moved)
    return
  }
  const ids = orderedFolderEffects(folderId).map((object) => object.id).filter((id) => !moved.includes(id))
  const targetIndex = ids.indexOf(target.id)
  ids.splice(targetIndex < 0 ? ids.length : targetIndex, 0, ...moved)
  emit('reorderItems', folderId, ids)
}

const pointerSort = useTheaterPointerSort(handlePointerDrop)
const beginEffectSort = (event: PointerEvent, effectId: string) => pointerSort.begin(event, {
  kind: 'item',
  ids: checkedEffectIds.value.includes(effectId) ? checkedEffectIds.value : [effectId],
})
const beginFolderSort = (event: PointerEvent, folderId: string) => pointerSort.begin(event, { kind: 'folder', ids: [folderId] })

const selectEffect = (object: StageObject) => props.adapter.select(object.id)

const removeSelectedEffect = () => {
  const object = selectedEffect.value
  if (!object || !props.canEdit) return
  dialog.warning({
    title: '删除特效',
    content: `确定删除特效“${object.name}”？`,
    positiveText: '确认删除',
    negativeText: '取消',
    onPositiveClick: () => props.adapter.remove([object.id]),
  })
}

const changeKind = (kind: TheaterEffectKind) => editConfig('修改特效类型', (next) => {
  next.kind = kind
})

const updateKeywords = (value: string) => editConfig('修改特效关键词', (next) => {
  next.keywords = value.split(/[\n,，]/).map((item) => item.trim()).filter(Boolean)
})

const updateTargetActorName = () => editConfig('修改触发角色', (next) => {
  next.targetActorName = targetActorNameDraft.value.trim() || null
})

const updateAudioAsset = (assetId: string | null) => editConfig('修改特效音效', (next) => {
  const asset = props.audioAssets.find((item) => item.id === assetId)
  next.audio = asset ? { assetId: asset.id, name: asset.name, volume: next.audio?.volume ?? 1 } : null
})

const requestAudioUpload = (objectId: string) => {
  pendingAudioEffectId.value = objectId
  audioInputRef.value?.click()
}

const handleAudioInput = (event: Event) => {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  const objectId = pendingAudioEffectId.value
  input.value = ''
  pendingAudioEffectId.value = ''
  if (file && objectId) emit('uploadAudio', objectId, file)
}

</script>

<template>
  <div class="theater-effect-panel-content" :class="{ 'is-split': layout === 'split' }">
    <input ref="audioInputRef" class="theater-effect-audio-input" type="file" accept="audio/ogg,audio/mpeg,audio/wav,.ogg,.mp3,.wav" @change="handleAudioInput">
    <div class="theater-effect-filter">
      <n-input v-model:value="effectSearch" size="small" clearable placeholder="搜索特效名称或关键词">
        <template #prefix><n-icon><Search /></n-icon></template>
      </n-input>
      <n-button
        quaternary
        size="small"
        :type="effectKindFilter !== 'all' ? 'primary' : 'default'"
        :aria-label="effectKindFilter === 'all' ? '筛选全部类型' : `筛选${effectKindLabels[effectKindFilter]}`"
        :title="effectKindFilter === 'all' ? '类型：全部' : `类型：${effectKindLabels[effectKindFilter]}`"
        @click="cycleEffectKindFilter"
      >
        <template #icon><n-icon :component="effectKindFilter === 'all' ? Filter : effectKindIcons[effectKindFilter]" /></template>
      </n-button>
      <n-button
        quaternary
        size="small"
        :type="effectVisibilityFilter !== 'all' ? 'primary' : 'default'"
        :aria-label="effectVisibilityFilter === 'all' ? '筛选全部状态' : effectVisibilityFilter === 'visible' ? '筛选启用特效' : '筛选停用特效'"
        :title="effectVisibilityFilter === 'all' ? '状态：全部' : effectVisibilityFilter === 'visible' ? '状态：启用' : '状态：停用'"
        @click="cycleEffectVisibilityFilter"
      >
        <template #icon><n-icon :component="effectVisibilityFilter === 'hidden' ? EyeOff : Eye" /></template>
      </n-button>
      <n-button v-if="effectFilterCount" quaternary size="small" aria-label="清除筛选" title="清除筛选" @click="resetEffectFilters">
        <template #icon><n-icon><X /></n-icon></template>
      </n-button>
    </div>
    <div v-if="canEdit" class="theater-effect-add-row">
      <n-button size="tiny" secondary :disabled="canAdd === false" @click="addEffect('builtin')"><template #icon><n-icon><Stars /></n-icon></template>内置</n-button>
      <n-button size="tiny" secondary :disabled="canAdd === false" @click="addEffect('media')"><template #icon><n-icon><Photo /></n-icon></template>媒体</n-button>
      <n-button size="tiny" secondary :disabled="canAdd === false" @click="addEffect('web')"><template #icon><n-icon><Code /></n-icon></template>网页代码</n-button>
      <n-button v-if="textEffects" size="tiny" secondary :disabled="canAdd === false" @click="emit('addText')"><template #icon><n-icon><LetterT /></n-icon></template>文字</n-button>
      <n-button v-if="adapter.scene" size="tiny" secondary @click="createFolder"><template #icon><n-icon><Folder /></n-icon></template>文件夹</n-button>
    </div>

    <div v-if="checkedEffectIds.length" class="theater-effect-batch">
      <span>已选 {{ checkedEffectIds.length }}</span>
      <n-button size="tiny" secondary @click="setEffectsVisible(checkedEffectIds, true)"><template #icon><n-icon><Eye /></n-icon></template>启用</n-button>
      <n-button size="tiny" secondary @click="setEffectsVisible(checkedEffectIds, false)"><template #icon><n-icon><EyeOff /></n-icon></template>停用</n-button>
      <n-dropdown v-if="adapter.scene" trigger="click" :options="moveOptions" @select="moveChecked"><n-button size="tiny" secondary>移动</n-button></n-dropdown>
      <n-button size="tiny" type="error" secondary @click="deleteCheckedEffects"><template #icon><n-icon><Trash /></n-icon></template></n-button>
    </div>

    <div class="theater-effect-list" :style="layout === 'split' ? undefined : { height: `${effectListHeight}px` }" data-theater-sort-scroll>
      <section
        v-for="folder in filteredEffectFolders"
        :key="folder.id"
        class="theater-effect-folder"
        data-theater-sort-kind="folder"
        :data-folder-id="folder.id"
      >
        <div class="theater-effect-folder__row">
          <button class="theater-pointer-sort-handle" type="button" aria-label="拖拽文件夹排序" @pointerdown="beginFolderSort($event, folder.id)" @pointermove="pointerSort.move" @pointerup="pointerSort.end" @pointercancel="pointerSort.cancel"><n-icon><GripVertical /></n-icon></button>
          <div class="theater-effect-folder__main">
            <button type="button" class="theater-effect-folder__collapse" :aria-label="folder.collapsed ? '展开文件夹' : '折叠文件夹'" @click="emit('collapseFolder', folder.id, !folder.collapsed)"><n-icon :component="folder.collapsed ? ChevronRight : ChevronDown" /></button>
            <n-icon><Folder /></n-icon>
            <input
              v-if="editingFolderId === folder.id"
              ref="folderNameInputRef"
              v-model="folderNameDraft"
              class="theater-folder-name-input"
              maxlength="128"
              @click.stop
              @blur="finishFolderRename(folder)"
              @keydown.enter.prevent="finishFolderRename(folder)"
              @keydown.esc.prevent="editingFolderId = ''"
            >
            <strong v-else title="双击重命名" @dblclick="startFolderRename(folder)">{{ folder.name }}</strong>
            <small>{{ folderEffects(folder.id).length }}</small>
          </div>
          <button v-if="canEdit" type="button" class="theater-effect-row__icon" :class="{ 'is-mixed': folderVisibility(folder.id) === null }" @click="setEffectsVisible(folderEffects(folder.id).map(object => object.id), folderVisibility(folder.id) !== true)"><n-icon :component="folderVisibility(folder.id) === false ? EyeOff : Eye" /></button>
          <button type="button" class="theater-effect-row__icon" aria-label="重命名文件夹" @click="startFolderRename(folder)"><n-icon><Edit /></n-icon></button>
          <button type="button" class="theater-effect-row__icon is-danger" aria-label="删除文件夹" @click="deleteFolder(folder)"><n-icon><Trash /></n-icon></button>
        </div>
        <div v-if="!folder.collapsed">
          <div
            v-for="object in folderEffects(folder.id)"
            :key="object.id"
            class="theater-effect-row is-nested"
            :class="{ 'is-active': object.id === selectedEffect?.id, 'is-hidden': !object.visible }"
            data-theater-sort-kind="item"
            :data-target-id="object.id"
            :data-folder-id="folder.id"
          >
            <button class="theater-pointer-sort-handle" type="button" aria-label="拖拽特效排序" @pointerdown="beginEffectSort($event, object.id)" @pointermove="pointerSort.move" @pointerup="pointerSort.end" @pointercancel="pointerSort.cancel"><n-icon><GripVertical /></n-icon></button>
            <n-checkbox :checked="checkedEffectIds.includes(object.id)" @update:checked="$event ? checkedEffectIds.push(object.id) : checkedEffectIds = checkedEffectIds.filter(id => id !== object.id)" />
            <button type="button" class="theater-effect-row__select" @click="selectEffect(object)"><n-icon :component="effectKindIcon(object)" /><span>{{ object.name }}<small v-if="textSummaries.has(object.id)" class="text-summary" :title="textSummaries.get(object.id)">{{ textSummaries.get(object.id) }}</small></span><small>{{ theaterEffectConfigFromObject(object).keywords.length }}</small></button>
            <button v-if="canEdit && adapter.scene" type="button" class="theater-effect-row__icon" :aria-label="adapter.scene.isFixed(object.id) ? '改为仅当前场景生效' : '设为跨场景生效'" :title="adapter.scene.isFixed(object.id) ? '跨场景：已启用' : '跨场景：未启用'" @click="setEffectCrossScene(object, !adapter.scene.isFixed(object.id))"><n-icon :component="adapter.scene.isFixed(object.id) ? Pinned : Pin" /></button>
            <button v-if="canEdit" type="button" class="theater-effect-row__icon" @click="toggleEffectVisibility(object)"><n-icon :component="object.visible ? Eye : EyeOff" /></button>
          </div>
        </div>
      </section>

      <section v-if="showUncategorizedEffects" class="theater-effect-folder" data-theater-sort-kind="bucket" data-folder-id="">
        <div class="theater-effect-folder__row is-virtual">
          <div class="theater-effect-folder__main"><n-icon><Folder /></n-icon><strong>未分类</strong><small>{{ folderEffects('').length }}</small></div>
          <button v-if="canEdit" type="button" class="theater-effect-row__icon" :class="{ 'is-mixed': folderVisibility('') === null }" @click="setEffectsVisible(folderEffects('').map(object => object.id), folderVisibility('') !== true)"><n-icon :component="folderVisibility('') === false ? EyeOff : Eye" /></button>
        </div>
        <div
          v-for="object in folderEffects('')"
          :key="object.id"
          class="theater-effect-row is-nested"
          :class="{ 'is-active': object.id === selectedEffect?.id, 'is-hidden': !object.visible }"
          data-theater-sort-kind="item"
          :data-target-id="object.id"
          data-folder-id=""
        >
          <button v-if="adapter.scene" class="theater-pointer-sort-handle" type="button" aria-label="拖拽特效排序" @pointerdown="beginEffectSort($event, object.id)" @pointermove="pointerSort.move" @pointerup="pointerSort.end" @pointercancel="pointerSort.cancel"><n-icon><GripVertical /></n-icon></button>
          <n-checkbox :checked="checkedEffectIds.includes(object.id)" @update:checked="$event ? checkedEffectIds.push(object.id) : checkedEffectIds = checkedEffectIds.filter(id => id !== object.id)" />
          <button type="button" class="theater-effect-row__select" @click="selectEffect(object)">
            <n-icon :component="effectKindIcon(object)" />
            <span>{{ object.name }}<small v-if="textSummaries.has(object.id)" class="text-summary" :title="textSummaries.get(object.id)">{{ textSummaries.get(object.id) }}</small></span>
            <small v-if="!textSummaries.has(object.id)">{{ theaterEffectConfigFromObject(object).keywords.length }}</small>
          </button>
          <button v-if="canEdit && adapter.scene" type="button" class="theater-effect-row__icon" :aria-label="adapter.scene.isFixed(object.id) ? '改为仅当前场景生效' : '设为跨场景生效'" :title="adapter.scene.isFixed(object.id) ? '跨场景：已启用' : '跨场景：未启用'" @click="setEffectCrossScene(object, !adapter.scene.isFixed(object.id))"><n-icon :component="adapter.scene.isFixed(object.id) ? Pinned : Pin" /></button>
          <button v-if="canEdit" type="button" class="theater-effect-row__icon" @click="toggleEffectVisibility(object)"><n-icon :component="object.visible ? Eye : EyeOff" /></button>
        </div>
      </section>
      <div v-if="!effects.length" class="theater-effect-empty">暂无特效</div>
      <div v-else-if="!filteredEffects.length" class="theater-effect-empty">没有匹配的特效</div>
    </div>
    <div
      v-if="layout !== 'split'"
      class="theater-effect-editor-resize"
      role="separator"
      aria-label="拖拽调整特效列表高度"
      aria-orientation="horizontal"
      @pointerdown="startEffectListResize"
      @pointermove="resizeEffectList"
      @pointerup="finishEffectListResize"
      @pointercancel="finishEffectListResize"
    />

    <div v-if="selectedEffect && config" class="theater-effect-editor">
      <template v-if="config.kind === 'text'">
        <label>特效文字</label>
        <n-button size="small" type="primary" secondary :disabled="!canEdit" @click="emit('editText', selectedEffect)">
          <template #icon><n-icon><LetterT /></n-icon></template>编辑文字与演出
        </n-button>
      </template>
      <template v-else>
        <label>名称</label>
        <n-input :value="selectedEffect.name" size="small" maxlength="512" :disabled="!canEdit" @update:value="value => adapter.edit('修改特效名称', [selectedEffect!.id], object => { object.name = value })" />
        <label>类型</label>
        <n-select :value="config.kind" :options="kindOptions" size="small" @update:value="changeKind" />
      </template>

      <label>关键词</label>
      <n-input
        :value="keywordDraft"
        type="textarea"
        :autosize="{ minRows: 2, maxRows: 4 }"
        placeholder="每行一个；命中任意关键词触发"
        @update:value="keywordDraft = $event"
        @change="updateKeywords(keywordDraft)"
      />

      <label>指定频道角色名（可多个）</label>
      <n-input
        :value="targetActorNameDraft"
        size="small"
        clearable
        placeholder="多个角色名用英文 ; 分隔；留空表示全部"
        @update:value="targetActorNameDraft = $event"
        @change="updateTargetActorName"
      />

      <label v-if="config.kind !== 'text'">持续时间</label>
      <n-input-number v-if="config.kind !== 'text'" :value="config.durationMs" :min="300" :max="30000" :step="100" @update:value="value => value !== null && editConfig('修改特效时长', next => { next.durationMs = value })" />
      <n-checkbox v-if="config.kind !== 'text'" class="theater-effect-editor__option" :checked="config.fadeOut" @update:checked="value => editConfig('修改特效渐变', next => { next.fadeOut = value })">结束时渐变不可见</n-checkbox>

      <label>冷却时间</label>
      <n-input-number :value="config.cooldownMs" :min="0" :max="300000" :step="500" @update:value="value => value !== null && editConfig('修改特效冷却', next => { next.cooldownMs = value })" />
      <template v-if="adapter.scene && config.kind === 'text'">
        <template v-for="key in (['threshold', 'every'] as const)" :key="key">
          <label>{{ key === 'threshold' ? '第 N 次开始' : '每 N 次' }}</label>
          <n-input-number :value="config[key] ?? 1" :min="1" :max="65535" :precision="0" :disabled="!canEdit"
            @update:value="value => editConfig('修改特效计数', next => { next[key] = value ?? 1 })" />
        </template>
      </template>

      <template v-if="config.kind === 'web'">
        <label>网页代码</label>
        <div class="theater-effect-media-row">
          <n-button size="small" :type="config.web?.html.trim() ? 'primary' : 'default'" secondary @click="webCodeEditorVisible = true">
            <template #icon><n-icon><Code /></n-icon></template>
            {{ canEdit ? '编辑网页代码' : '查看网页代码' }}
          </n-button>
        </div>
      </template>

      <label v-if="hasMediaField">媒体</label>
      <div v-if="hasMediaField" class="theater-effect-media-row">
        <n-input v-if="!adapter.scene" :key="`${selectedEffect.id}:${config.media?.url || selectedEffect.image?.url || ''}`" :default-value="config.media?.url || selectedEffect.image?.url || ''" size="small" clearable maxlength="8192" placeholder="图片或视频地址" :disabled="!canEdit" @change="value => emit('mediaUrl', selectedEffect!.id, value, config?.media?.mimeType?.startsWith('video/') === true)" />
        <n-button v-if="adapter.scene || canUpload" size="small" :type="hasMedia ? 'primary' : 'default'" secondary :disabled="!canUpload" @click="emit('upload', selectedEffect.id)">
          <template #icon><n-icon><Photo /></n-icon></template>
          {{ hasMedia ? '图片' : '上传' }}
        </n-button>
      </div>
      <n-checkbox v-if="!adapter.scene && hasMediaField && config.media" class="theater-effect-editor__option" :checked="config.media.mimeType?.startsWith('video/')" :disabled="!canEdit" @update:checked="value => emit('mediaUrl', selectedEffect!.id, config!.media!.url, value)">按视频播放</n-checkbox>

      <template v-if="$slots.position && config.kind !== 'text'">
        <label>位置与预览</label>
        <slot name="position" :object="selectedEffect" />
      </template>

      <template v-if="hasAnimatedMedia && hasMediaField">
        <label>触发时循环次数</label>
        <n-input-number
          :value="config.mediaLoopCount ?? null"
          :min="1"
          :max="65535"
          :step="1"
          :precision="0"
          clearable
          placeholder="无限播放"
          @update:value="value => editConfig('修改特效循环次数', next => { if (value === null) delete next.mediaLoopCount; else next.mediaLoopCount = Math.min(65535, Math.max(1, Math.round(value))) })"
        />
      </template>

      <label>音效</label>
      <div class="theater-effect-audio-row">
        <n-select
          :value="config.audio?.assetId || null"
          :options="audioOptions"
          :loading="audioLoading"
          size="small"
          clearable
          filterable
          :placeholder="adapter.scene ? '从频道素材选择' : '从世界素材选择'"
          @update:value="updateAudioAsset"
        />
        <n-button v-if="adapter.scene || canUpload" size="small" secondary :disabled="!canUpload" :loading="audioUploading" @click="requestAudioUpload(selectedEffect.id)">
          <template #icon><n-icon><Upload /></n-icon></template>
          上传
        </n-button>
      </div>

      <template v-if="config.audio">
        <label>声音大小 {{ Math.round(config.audio.volume * 100) }}%</label>
        <n-slider :value="config.audio.volume" :min="0" :max="1" :step="0.05" @update:value="value => editConfig('修改特效音量', next => { if (next.audio) next.audio.volume = value })" />
      </template>

      <p v-if="audioError" class="theater-effect-audio-error">{{ audioError }}</p>

      <template v-if="config.kind === 'builtin'">
        <label>主题</label>
        <n-select :value="config.builtin.theme" :options="themeOptions" size="small" @update:value="value => editConfig('修改特效主题', next => { next.builtin.theme = value })" />

        <label>格式</label>
        <n-radio-group :value="config.builtin.format" size="small" @update:value="value => editConfig('修改特效格式', next => { next.builtin.format = value })">
          <n-radio-button value="popout">弹出</n-radio-button>
          <n-radio-button value="boxed">框内</n-radio-button>
        </n-radio-group>

        <label>主文案</label>
        <n-input :value="config.builtin.text" size="small" maxlength="512" @update:value="value => editConfig('修改特效文案', next => { next.builtin.text = value })" />

        <label>副文案</label>
        <n-input :value="config.builtin.subText" size="small" maxlength="512" @update:value="value => editConfig('修改特效文案', next => { next.builtin.subText = value })" />

        <div class="theater-effect-colors">
          <label><span>强调</span><n-color-picker :value="config.builtin.accentColor" :show-alpha="false" :modes="['hex']" @update:value="value => editConfig('修改特效颜色', next => { next.builtin.accentColor = value })" /></label>
          <label><span>主字</span><n-color-picker :value="config.builtin.mainTextColor" :show-alpha="false" :modes="['hex']" @update:value="value => editConfig('修改特效颜色', next => { next.builtin.mainTextColor = value })" /></label>
          <label><span>副字</span><n-color-picker :value="config.builtin.subTextColor" :show-alpha="false" :modes="['hex']" @update:value="value => editConfig('修改特效颜色', next => { next.builtin.subTextColor = value })" /></label>
        </div>

        <label>背景压暗 {{ config.builtin.dimIntensity }}%</label>
        <n-slider :value="config.builtin.dimIntensity" :min="0" :max="100" :step="1" @update:value="value => editConfig('修改特效背景', next => { next.builtin.dimIntensity = value })" />

        <label>震动 {{ config.builtin.shakeIntensity.toFixed(1) }}</label>
        <n-slider :value="config.builtin.shakeIntensity" :min="0" :max="10" :step="0.5" @update:value="value => editConfig('修改特效震动', next => { next.builtin.shakeIntensity = value })" />

        <label>媒体缩放 {{ config.builtin.mediaTransform.scale.toFixed(2) }}</label>
        <n-slider :value="config.builtin.mediaTransform.scale" :min="0.1" :max="5" :step="0.05" @update:value="value => editConfig('修改特效媒体', next => { next.builtin.mediaTransform.scale = value })" />

        <label>媒体旋转</label>
        <n-input-number :value="config.builtin.mediaTransform.rotation" :min="-360" :max="360" @update:value="value => value !== null && editConfig('修改特效媒体', next => { next.builtin.mediaTransform.rotation = value })" />
        <n-checkbox class="theater-effect-editor__option" :checked="config.builtin.mediaTransform.mirror" @update:checked="value => editConfig('修改特效媒体', next => { next.builtin.mediaTransform.mirror = value })">镜像媒体</n-checkbox>
      </template>

      <template v-if="config.kind === 'media'">
        <label>媒体缩放 {{ config.builtin.mediaTransform.scale.toFixed(2) }}</label>
        <n-slider :value="config.builtin.mediaTransform.scale" :min="0.1" :max="5" :step="0.05" @update:value="value => editConfig('修改特效媒体', next => { next.builtin.mediaTransform.scale = value })" />
        <label>媒体旋转</label>
        <n-input-number :value="config.builtin.mediaTransform.rotation" :min="-360" :max="360" @update:value="value => value !== null && editConfig('修改特效媒体', next => { next.builtin.mediaTransform.rotation = value })" />
        <n-checkbox class="theater-effect-editor__option" :checked="config.builtin.mediaTransform.mirror" @update:checked="value => editConfig('修改特效媒体', next => { next.builtin.mediaTransform.mirror = value })">镜像媒体</n-checkbox>
        <details v-if="hasMedia && mediaFx" class="theater-effect-media-fx">
          <summary>图像效果<small v-if="mediaFxActive">已启用</small></summary>
          <MediaFxPanel
            :model-value="mediaFx"
            mode="live"
            :capabilities="mediaFxCapabilities"
            :disabled="!canEdit"
            @edit-start="beginMediaFxEdit"
            @edit-end="endMediaFxEdit"
            @update:model-value="updateMediaFx"
          />
        </details>
      </template>

      <template v-if="adapter.scene">
        <label>生效范围</label>
        <n-checkbox :checked="adapter.scene.isFixed(selectedEffect.id)" :disabled="!canEdit" @update:checked="value => setEffectCrossScene(selectedEffect!, value)">跨场景</n-checkbox>
      </template>

      <template v-if="adapter.scene && hasMediaField">
        <label>画布控制</label>
        <n-button-group size="small">
          <n-button :type="editingTarget === 'frame' ? 'primary' : 'default'" @click="emit('update:editingTarget', 'frame')">特效框</n-button>
          <n-button :type="editingTarget === 'media' ? 'primary' : 'default'" @click="emit('update:editingTarget', 'media')">媒体</n-button>
        </n-button-group>
      </template>

      <div class="theater-effect-actions">
        <n-button size="small" secondary @click="adapter.preview(selectedEffect)"><template #icon><n-icon><PlayerPlay /></n-icon></template>{{ config.kind === 'text' ? '本地预览' : '测试' }}</n-button>
        <n-button size="small" quaternary :disabled="!canEdit" @click="adapter.move(selectedEffect.id, 1)"><template #icon><n-icon><ArrowUp /></n-icon></template></n-button>
        <n-button size="small" quaternary :disabled="!canEdit" @click="adapter.move(selectedEffect.id, -1)"><template #icon><n-icon><ArrowDown /></n-icon></template></n-button>
        <n-button v-if="canEdit" size="small" type="error" secondary @click="removeSelectedEffect"><template #icon><n-icon><Trash /></n-icon></template>删除</n-button>
        <slot name="actions" :object="selectedEffect" />
      </div>
    </div>
    <div v-else-if="layout === 'split'" class="theater-effect-editor-empty">
      {{ effects.length ? '从左侧选择一个特效进行编辑' : canEdit ? '还没有特效，从左侧新建一个开始' : '暂无特效' }}
    </div>
    <TheaterEffectWebCodeEditor
      v-if="selectedEffect && config?.kind === 'web'"
      :show="webCodeEditorVisible"
      :value="config.web?.html || ''"
      :object-name="selectedEffect.name"
      :readonly="!canEdit"
      @close="webCodeEditorVisible = false"
      @save="saveWebCode"
    />
  </div>
</template>

<style scoped>
.theater-effect-panel-content { min-height: 0; display: flex; flex: 1; flex-direction: column; overflow: hidden; }
.theater-effect-filter { display: flex; align-items: center; gap: 5px; padding: 8px 8px 0; }
.theater-effect-filter > :first-child { min-width: 0; flex: 1; }
.theater-effect-add-row { display: flex; gap: 6px; padding: 8px; border-bottom: 1px solid var(--theater-border); }
.theater-effect-batch { display: flex; align-items: center; gap: 4px; overflow-x: auto; padding: 6px 8px; border-bottom: 1px solid var(--theater-border); }
.theater-effect-batch span { flex: 1; white-space: nowrap; color: var(--sc-text-secondary); font-size: 10px; }
.theater-effect-list { min-height: 120px; overflow: auto; border-bottom: 1px solid var(--theater-border); }
.theater-effect-editor-resize { height: 8px; flex: 0 0 auto; cursor: row-resize; touch-action: none; }
.theater-effect-editor-resize::after { width: 32px; height: 2px; display: block; margin: 3px auto; border-radius: 99px; background: var(--theater-border); content: ''; }
.theater-effect-editor-resize:hover::after { background: var(--theater-accent); }
.theater-effect-folder { border-bottom: 1px solid var(--sc-border-mute, rgba(255, 255, 255, .08)); }
.theater-effect-folder__row { min-height: 36px; display: flex; align-items: center; background: color-mix(in srgb, var(--sc-bg-elevated) 72%, transparent); }
.theater-effect-folder__row.is-virtual { opacity: .8; }
.theater-effect-folder__main { min-width: 0; flex: 1; display: flex; align-items: center; gap: 6px; border: 0; padding: 6px 8px; color: inherit; background: transparent; text-align: left; }
.theater-effect-folder__collapse { width: 20px; height: 24px; display: grid; place-items: center; border: 0; padding: 0; color: inherit; background: transparent; cursor: pointer; }
.theater-effect-folder__main strong { min-width: 0; flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 11px; }
.theater-effect-folder__main small { color: var(--sc-text-secondary); }
.theater-folder-name-input { min-width: 0; flex: 1; border: 1px solid var(--theater-accent); border-radius: 4px; padding: 2px 5px; color: var(--sc-text-primary); background: var(--sc-bg-surface); font: inherit; outline: none; }
.theater-pointer-sort-handle { width: 25px; height: 32px; display: grid; flex: 0 0 auto; place-items: center; border: 0; padding: 0; color: var(--sc-text-secondary); background: transparent; cursor: grab; touch-action: none; }
.theater-pointer-sort-handle.is-pointer-sorting { cursor: grabbing; color: var(--theater-accent); }
.is-pointer-sort-target > .theater-effect-folder__row, .theater-effect-row.is-pointer-sort-target { box-shadow: inset 0 2px 0 var(--theater-accent); }
.theater-effect-row { min-height: 38px; display: flex; align-items: center; }
.theater-effect-row.is-nested { padding-left: 10px; }
.theater-effect-row:hover, .theater-effect-row.is-active { background: color-mix(in srgb, var(--theater-accent) 16%, transparent); }
.theater-effect-row.is-hidden { opacity: .55; }
.theater-effect-row__select { min-width: 0; flex: 1; display: flex; align-items: center; gap: 7px; padding: 7px 9px; border: 0; color: inherit; background: transparent; text-align: left; cursor: pointer; }
.theater-effect-row__select span { min-width: 0; flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.theater-effect-row__select small { color: var(--sc-text-secondary); }
.text-summary { display: block; overflow: hidden; text-overflow: ellipsis; }
.theater-effect-row__icon { width: 32px; height: 32px; border: 0; color: inherit; background: transparent; cursor: pointer; }
.theater-effect-row__icon.is-mixed { opacity: .55; }
.theater-effect-row__icon.is-danger { color: #f87171; }
.theater-effect-empty { padding: 22px; color: var(--sc-text-secondary); text-align: center; }
.theater-effect-editor { min-height: 0; display: grid; grid-template-columns: 92px minmax(0, 1fr); align-items: center; gap: 8px; overflow: auto; padding: 10px; }
.theater-effect-editor > label { color: var(--sc-text-secondary); font-size: 12px; }
.theater-effect-editor__option { grid-column: 1 / -1; min-width: 0; }
.theater-effect-media-row, .theater-effect-actions { display: flex; gap: 5px; }
.theater-effect-actions { flex-wrap: wrap; }
.theater-effect-media-fx { grid-column: 1 / -1; min-width: 0; padding: 6px 8px; border: 1px solid var(--theater-border); border-radius: 6px; }
.theater-effect-media-fx > summary { color: var(--sc-text-secondary); font-size: 12px; cursor: pointer; }
.theater-effect-media-fx > summary small { margin-left: 6px; color: var(--theater-accent); }
.theater-effect-media-fx[open] > summary { margin-bottom: 8px; }
.theater-effect-audio-row { min-width: 0; display: grid; grid-template-columns: minmax(0, 1fr) auto; gap: 5px; }
.theater-effect-audio-input { display: none; }
.theater-effect-audio-error { grid-column: 1 / -1; margin: 0; color: #f87171; font-size: 11px; }
.theater-effect-colors { grid-column: 1 / -1; display: grid; grid-template-columns: repeat(3, 1fr); gap: 7px; }
.theater-effect-colors label { display: grid; gap: 4px; color: var(--sc-text-secondary); font-size: 11px; }
.theater-effect-actions { grid-column: 1 / -1; justify-content: flex-end; flex-wrap: wrap; padding-top: 4px; }
.theater-effect-panel-content.is-split { display: grid; grid-template-columns: minmax(240px, 320px) minmax(0, 1fr); grid-template-rows: auto auto auto minmax(0, 1fr); }
.is-split > .theater-effect-filter { grid-area: 1 / 1; }
.is-split > .theater-effect-add-row { grid-area: 2 / 1; }
.is-split > .theater-effect-batch { grid-area: 3 / 1; }
.is-split > .theater-effect-list { grid-area: 4 / 1; min-height: 0; border-bottom: 0; }
.is-split > .theater-effect-filter, .is-split > .theater-effect-add-row, .is-split > .theater-effect-batch, .is-split > .theater-effect-list { border-right: 1px solid var(--theater-border); }
.is-split > .theater-effect-filter { padding-bottom: 0; }
.is-split > .theater-effect-editor, .is-split > .theater-effect-editor-empty { grid-area: 1 / 2 / -1 / 3; }
.is-split > .theater-effect-editor { align-content: start; padding: 16px 20px 0; }
.is-split .theater-effect-actions { position: sticky; bottom: 0; z-index: 1; flex-wrap: wrap; margin: 4px -20px 0; padding: 10px 20px; border-top: 1px solid var(--theater-border); background: var(--theater-panel-bg, var(--sc-bg-surface)); }
.theater-effect-editor-empty { display: grid; place-items: center; padding: 32px; color: var(--sc-text-secondary); text-align: center; }
</style>
