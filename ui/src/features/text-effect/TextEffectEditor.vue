<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, provide, ref, shallowRef, useTemplateRef, watch } from 'vue'
import { NButton, NIcon, NInput, NModal, NTab, NTabs, useDialog, useMessage, useThemeVars } from 'naive-ui'
import { useMediaQuery } from '@vueuse/core'
import { ArrowBackUp, DeviceFloppy, Marquee, Moon, PlayerPlay, PlayerStop, ScreenShare, Sun, X } from '@vicons/tabler'
import RichTextEditor from '@/components/rich-text/RichTextEditor.vue'
import { textEffectWorldKey } from '@/features/text-effect-template'
import { deleteWorldPresentationMedia } from '@/features/presentation/world-presentation-media'
import { useWorldPresentationPlayback } from '@/features/presentation/useWorldPresentationPlayback'
import WorldPresentationOverlay from '@/features/presentation/WorldPresentationOverlay.vue'
import { createSceneOverlayBinding } from '@/views/theater/overlays/scene-overlay-registry'
import { setTheaterEffectConfig, theaterEffectConfigFromObject } from '@/views/theater/effects/theater-effect-types'
import type { StageObject, StageObjectTransform } from '@/views/theater/shared/stage-types'
import { cloneStageData } from '@/views/theater/stage/stage-editing'
import {
  createDefaultTextEffectConfig, isTextEffectImageUrl, normalizeTextEffectConfig, TEXT_EFFECT_DOC_MAX_BYTES, TEXT_EFFECT_MAX_IMAGES,
  textEffectDocBytes, textEffectImageSources, textEffectResourceIds, type TextEffectConfig,
} from './text-effect-config'
import type { TextEffectEditorRequest } from './text-effect-editor'
import { textEffectTool, useReducedTextMotion } from './text-effect-layer'
import { createTextImageResolver, uploadTextEffectImage } from './text-effect-media'
import { applyTextEffectPreset, type TextEffectPreset } from './text-effect-presets'
import { buildTextEffectTimeline, suggestTextEffectDuration, type TextEffectToken } from './text-effect-timing'
import TextEffectFrame from './TextEffectFrame.vue'
import TextEffectScreenTool from './TextEffectScreenTool.vue'
import TextEffectSettings from './TextEffectSettings.vue'
import TextEffectView from './TextEffectView.vue'

const props = defineProps<{ request: TextEffectEditorRequest }>()
const emit = defineEmits<{ close: [] }>()
const message = useMessage()
const dialog = useDialog()
const themeVars = useThemeVars()
const wide = useMediaQuery('(min-width: 960px)')
const reduced = useReducedTextMotion()
const resolveImage = createTextImageResolver(props.request.worldId)
provide(textEffectWorldKey, computed(() => props.request.worldId))

// ---- draft -----------------------------------------------------------------
const source = cloneStageData(props.request.object)
// Converted effects may carry a stage scale; the frame itself is what gets resized here.
const { scaleX, scaleY } = source.transform
Object.assign(source.transform, {
  width: Math.round(source.transform.width * Math.abs(scaleX || 1)), height: Math.round(source.transform.height * Math.abs(scaleY || 1)), scaleX: 1, scaleY: 1,
})
const effect = theaterEffectConfigFromObject(source)
const name = ref(source.name)
const transform = ref<StageObjectTransform>(source.transform)
const durationMs = ref(effect.durationMs)
const config = shallowRef<TextEffectConfig>(effect.text ?? createDefaultTextEffectConfig())
const docText = ref(JSON.stringify(config.value.doc))

const compose = (): StageObject => {
  const object = cloneStageData(source)
  object.name = name.value.trim() || source.name || '特效文字'
  object.transform = { ...transform.value }
  setTheaterEffectConfig(object, { ...theaterEffectConfigFromObject(source), kind: 'text', durationMs: durationMs.value, text: normalizeTextEffectConfig(config.value) })
  return object
}
const snapshot = computed(() => JSON.stringify([name.value, transform.value, durationMs.value, config.value]))
const saved = ref(snapshot.value)
const dirty = computed(() => snapshot.value !== saved.value)

const isEmptyDoc = (doc: TextEffectConfig['doc']) => !doc.content?.length
  || doc.content.every(node => node.type === 'paragraph' && !node.content?.length)
// Only text nobody has edited may be replaced by a preset's sample.
let untouchedDoc = props.request.isNew ? docText.value : ''
const parseDoc = (text: string) => {
  try {
    const doc = JSON.parse(text)
    return doc?.type === 'doc' ? doc : null
  } catch { return null }
}
watch(docText, (text) => {
  if (!text.trim()) { config.value = { ...config.value, doc: normalizeTextEffectConfig(null).doc, images: [] }; return }
  const doc = parseDoc(text)
  if (doc && text !== JSON.stringify(config.value.doc)) config.value = normalizeTextEffectConfig({ ...config.value, doc })
}, { flush: 'sync' })

const undo = shallowRef<{
  config: TextEffectConfig, transform: StageObjectTransform, durationMs: number, name: string,
  previousName: string, previousUntouched: string, sample?: string,
} | null>(null)
const applyPreset = (preset: TextEffectPreset) => {
  const before = {
    config: config.value, transform: transform.value, durationMs: durationMs.value, name: preset.name,
    previousName: name.value, previousUntouched: untouchedDoc,
  }
  undo.value = before
  let next = applyTextEffectPreset(config.value, preset, createSceneOverlayBinding)
  if (isEmptyDoc(config.value.doc) || docText.value === untouchedDoc) {
    next = normalizeTextEffectConfig({ ...next, doc: preset.sample })
    if (name.value === source.name && props.request.isNew) name.value = preset.name
  }
  const replaced = next.doc !== config.value.doc
  config.value = next
  if (replaced) docText.value = JSON.stringify(next.doc)
  transform.value = { ...transform.value, ...preset.frame, rotation: 0 }
  durationMs.value = preset.durationMs
  void nextTick(() => {
    if (!alive || undo.value !== before) return
    // The rich text editor may normalize the sample once; that is not a user edit.
    if (replaced) {
      untouchedDoc = docText.value
      undo.value.sample = untouchedDoc
    }
    playCanvas()
  })
}
const undoPreset = () => {
  const before = undo.value
  if (!before) return
  // Undo may replace only the sample it installed, never text authored afterwards.
  const doc = before.sample === docText.value ? before.config.doc : config.value.doc
  config.value = normalizeTextEffectConfig({ ...before.config, doc })
  transform.value = before.transform
  durationMs.value = before.durationMs
  docText.value = JSON.stringify(doc)
  if (name.value === before.name) name.value = before.previousName
  untouchedDoc = before.previousUntouched
  undo.value = null
}

// ---- timing ----------------------------------------------------------------
const tokens = shallowRef<TextEffectToken[]>([])
const fitScale = ref(1)
const prepared = (list: TextEffectToken[], scale: number) => { tokens.value = list; fitScale.value = scale }
const timeline = computed(() => tokens.value.length ? buildTextEffectTimeline(tokens.value, config.value.timing, durationMs.value) : undefined)
const suggestion = computed(() => tokens.value.length ? suggestTextEffectDuration(tokens.value, config.value.timing) : undefined)
const shrunk = computed(() => config.value.layout.fit === 'shrink' && fitScale.value < config.value.layout.scale * 0.6
  ? Math.round(fitScale.value / config.value.layout.scale * 100) : 0)

const docBytes = computed(() => textEffectDocBytes(config.value.doc))
const problem = computed(() => docBytes.value > TEXT_EFFECT_DOC_MAX_BYTES
  ? `正文 ${Math.ceil(docBytes.value / 1024)} KB，超过 ${TEXT_EFFECT_DOC_MAX_BYTES / 1024} KB 上限，请精简后再保存`
  : textEffectImageSources(config.value.doc).length > TEXT_EFFECT_MAX_IMAGES ? `图片超过 ${TEXT_EFFECT_MAX_IMAGES} 张，请删减后再保存`
    : textEffectImageSources(config.value.doc).some((src) => !isTextEffectImageUrl(src)) ? '有图片没有上传到平台，请删除后重新插入' : '')

// ---- preview ---------------------------------------------------------------
const playing = shallowRef<{ key: string, durationMs: number, expiresAt: number } | null>(null)
let playTimer: ReturnType<typeof setTimeout> | undefined
let playId = 0
const stopCanvas = () => {
  clearTimeout(playTimer)
  playing.value = null
}
const playCanvas = () => {
  stopCanvas()
  playing.value = { key: `editor:${++playId}`, durationMs: durationMs.value, expiresAt: Date.now() + durationMs.value }
  playTimer = setTimeout(stopCanvas, durationMs.value)
}
watch([config, transform, durationMs], stopCanvas)

const screen = useWorldPresentationPlayback(() => ({ version: 1, effects: [], sequences: [] }))
const screenMode = ref<'place' | 'preview' | null>(null)
const leaveScreen = () => {
  textEffectTool.value = null
  screenMode.value = null
  screen.stop()
}
const openScreen = (mode: 'place' | 'preview') => {
  stopCanvas()
  screenMode.value = mode
  textEffectTool.value = {
    component: TextEffectScreenTool,
    props: {
      mode, config: config.value, transform: { ...transform.value }, resolveImage, worldId: props.request.worldId,
      onReplay: () => screen.previewEffect(compose()),
      onDone: (next?: StageObjectTransform) => {
        leaveScreen()
        if (next) transform.value = next
      },
    },
  }
  if (mode === 'preview') screen.previewEffect(compose())
}
watch(screen.playbacks, (list) => { if (!list.length && screenMode.value === 'preview') leaveScreen() })

// ---- images ----------------------------------------------------------------
const rich = useTemplateRef<InstanceType<typeof RichTextEditor>>('rich')
const fileInput = useTemplateRef<HTMLInputElement>('fileInput')
const uploads = ref(0)
const uploaded = new Set<string>()
let imageTarget: 'rich-editor' | 'smart-link-text-image' | 'smart-link-url-image' | 'backdrop' = 'rich-editor'
let alive = true
const pickImage = (target: typeof imageTarget = 'rich-editor') => {
  imageTarget = target
  fileInput.value?.click()
}
const insertImages = async (files: File[], target: typeof imageTarget) => {
  const images = files.filter((file) => file.type.startsWith('image/'))
  if (!images.length) { message.warning('请选择图片文件'); return }
  for (const file of target === 'rich-editor' ? images : images.slice(0, 1)) {
    uploads.value += 1
    try {
      const image = await uploadTextEffectImage(props.request.worldId, file)
      if (image.resourceId) uploaded.add(image.resourceId)
      if (!alive) { discardUploads(); return }
      if (target === 'backdrop') config.value = normalizeTextEffectConfig({ ...config.value, backdrop: { ...config.value.backdrop, image } })
      else if (target === 'rich-editor') rich.value?.getEditor?.()?.chain().focus().setImage({ src: image.url, alt: file.name || '' }).run()
      else rich.value?.applySmartLinkImage(target, { url: image.url, label: file.name })
    } catch (cause) {
      if (alive) message.error(cause instanceof Error ? cause.message : '图片上传失败')
    } finally {
      uploads.value -= 1
    }
  }
}
const onFiles = () => {
  const input = fileInput.value!
  const files = Array.from(input.files ?? [])
  input.value = ''
  if (files.length) void insertImages(files, imageTarget)
}
/** Removes uploads that no stored version refers to. */
const discardUploads = () => {
  for (const id of uploaded) void deleteWorldPresentationMedia(props.request.worldId, id).catch(() => undefined)
  uploaded.clear()
}

// ---- save and close --------------------------------------------------------
const saving = ref(false)
const save = async () => {
  if (saving.value || uploads.value || problem.value) return
  saving.value = true
  try {
    const object = compose()
    const state = snapshot.value
    const retained = textEffectResourceIds(config.value).filter(id => uploaded.has(id))
    if (!await props.request.save(object, retained) || !alive) return
    saved.value = state
    for (const id of retained) uploaded.delete(id)
    if (snapshot.value !== state || uploads.value) return
    emit('close')
  } finally {
    saving.value = false
  }
}
const close = () => {
  if (saving.value) return
  if (!dirty.value && !uploads.value) { emit('close'); return }
  dialog.warning({
    title: '放弃未保存的修改？', content: '这条特效文字的修改还没有保存。', positiveText: '放弃修改', negativeText: '继续编辑',
    onPositiveClick: () => emit('close'),
  })
}
const onKeydown = (event: KeyboardEvent) => {
  if (event.isComposing) return
  if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 's') {
    event.preventDefault()
    event.stopPropagation()
    void save()
  } else if (event.key === 'Escape' && !event.defaultPrevented) {
    // Open menus and pickers take Escape first; only a bare editor closes.
    const popup = Array.from(root.value?.querySelectorAll<HTMLElement>('.v-binder-follower-content') ?? []).some((el) => el.offsetParent && el.childElementCount)
    if (popup || rich.value?.hasOpenOverlay()) return
    event.stopPropagation()
    if (playing.value) stopCanvas()
    else close()
  }
}

const root = useTemplateRef<HTMLElement>('root')
const lightBackdrop = ref(false)
const pane = ref<'text' | 'settings'>('text')
const show = computed(() => !screenMode.value)
// While the editor covers the page the overlay in the browser top layer would shine through it;
// for on-screen work it is the other way around and every dialog steps aside.
watch(screenMode, (mode) => {
  document.documentElement.toggleAttribute('data-text-effect-editing', !mode)
  document.documentElement.toggleAttribute('data-text-effect-screen', !!mode)
}, { immediate: true })
const warnUnload = (event: BeforeUnloadEvent) => { if (dirty.value) event.preventDefault() }
onMounted(() => window.addEventListener('beforeunload', warnUnload))
onBeforeUnmount(() => {
  alive = false
  window.removeEventListener('beforeunload', warnUnload)
  stopCanvas()
  if (screenMode.value) leaveScreen()
  discardUploads()
  document.documentElement.removeAttribute('data-text-effect-editing')
  document.documentElement.removeAttribute('data-text-effect-screen')
})
</script>

<template>
  <NModal :show="show" display-directive="show" :mask-closable="false" :close-on-esc="false">
    <div ref="root" class="tfx-editor" :inert="saving" :aria-busy="saving" :class="{ 'is-narrow': !wide }" :style="{ '--tfx-accent': themeVars.primaryColor }" role="dialog" aria-modal="true" aria-label="特效文字编辑器" @keydown="onKeydown">
      <input ref="fileInput" type="file" accept="image/png,image/apng,image/jpeg,image/webp,image/gif" hidden @change="onFiles">
      <header class="tfx-editor__top">
        <NInput v-model:value="name" class="tfx-editor__name" :maxlength="80" placeholder="名称" aria-label="名称" />
        <small>{{ request.scopeLabel }}</small>
        <span class="tfx-editor__gap" />
        <NButton v-if="playing" size="small" secondary @click="stopCanvas"><template #icon><NIcon :component="PlayerStop" /></template>停止</NButton>
        <NButton v-else size="small" secondary @click="playCanvas"><template #icon><NIcon :component="PlayerPlay" /></template>预览</NButton>
        <NButton size="small" type="primary" :loading="saving" :disabled="!!uploads || !!problem || (!dirty && !request.isNew)" title="保存（Ctrl+S）" @click="save">
          <template #icon><NIcon :component="DeviceFloppy" /></template>保存
        </NButton>
        <NButton size="small" quaternary circle aria-label="关闭" @click="close"><NIcon :component="X" size="18" /></NButton>
      </header>

      <section class="tfx-editor__preview" aria-label="演出预览">
        <div class="tfx-canvas" :class="{ 'is-light': lightBackdrop }">
          <TextEffectView :key="playing?.key ?? 'still'" :config="config" :transform="transform" :resolve-image="resolveImage" :reduced="reduced" :world-id="request.worldId" :playback="playing ?? undefined" @prepared="prepared" />
          <TextEffectFrame v-if="!playing" :transform="transform" @update="transform = $event" />
        </div>
        <div class="tfx-editor__tools">
          <NButton size="tiny" quaternary @click="openScreen('preview')"><template #icon><NIcon :component="ScreenShare" /></template>在屏幕上预览</NButton>
          <NButton size="tiny" quaternary @click="openScreen('place')"><template #icon><NIcon :component="Marquee" /></template>在屏幕上框选</NButton>
          <NButton v-if="undo" size="tiny" quaternary @click="undoPreset"><template #icon><NIcon :component="ArrowBackUp" /></template>撤销「{{ undo.name }}」</NButton>
          <span class="tfx-editor__gap" />
          <small v-if="problem" class="is-error" role="alert">{{ problem }}</small>
          <small v-else-if="uploads">正在上传图片…</small>
          <small v-else-if="shrunk">内容较多，已缩小到 {{ shrunk }}%</small>
          <NButton size="tiny" quaternary circle :title="lightBackdrop ? '换成深色底' : '换成浅色底'" :aria-label="lightBackdrop ? '换成深色底' : '换成浅色底'" @click="lightBackdrop = !lightBackdrop"><NIcon :component="lightBackdrop ? Moon : Sun" /></NButton>
        </div>
      </section>

      <NTabs v-if="!wide" v-model:value="pane" type="segment" size="small" class="tfx-editor__switch"><NTab name="text">正文</NTab><NTab name="settings">演出设置</NTab></NTabs>
      <section v-show="wide || pane === 'text'" class="tfx-editor__text" aria-label="正文">
        <RichTextEditor ref="rich" v-model="docText" placeholder="输入要演出的文字" image-upload-mode="delegate" min-height="120px"
          @paste-image="insertImages($event.files, 'rich-editor')" @drop-files="insertImages($event.files, 'rich-editor')" @upload-button-click="pickImage($event)" />
      </section>
      <TextEffectSettings v-show="wide || pane === 'settings'" class="tfx-editor__settings" :config="config" :transform="transform" :duration-ms="durationMs"
        :timeline="timeline" :suggestion="suggestion" :portal="root ?? undefined" :uploading="uploads > 0" :world-id="request.worldId" :resolve-image="resolveImage"
        @change="config = $event" @transform="transform = $event" @duration="durationMs = $event" @preset="applyPreset" @screen="openScreen('place')" @image="pickImage('backdrop')" />
    </div>
  </NModal>
  <WorldPresentationOverlay :world-id="request.worldId" :playbacks="screen.playbacks.value" text-scope="local" />
</template>

<style scoped>
.tfx-editor { width: min(1320px, calc(100vw - 32px)); height: min(900px, calc(100dvh - 32px)); box-sizing: border-box; display: grid; grid-template-columns: minmax(0, 1fr) 372px; grid-template-rows: auto auto minmax(0, 1fr); border: 1px solid var(--sc-border-strong); border-radius: 12px; color: var(--sc-text-primary); background: var(--sc-bg-surface); box-shadow: 0 24px 70px rgba(0, 0, 0, .35); }
.tfx-editor__top { grid-column: 1 / -1; display: flex; align-items: center; gap: 8px; padding: 10px 14px; border-bottom: 1px solid var(--sc-border-mute); }
.tfx-editor__name { width: 240px; flex: 0 1 auto; }
.tfx-editor__top small { min-width: 0; overflow: hidden; color: var(--sc-text-secondary); text-overflow: ellipsis; white-space: nowrap; }
.tfx-editor__gap { flex: 1; }
.tfx-editor__preview { min-width: 0; padding: 14px 14px 4px; }
.tfx-canvas { position: relative; width: min(100%, calc((100dvh - 32px) * .78)); max-width: 800px; aspect-ratio: 16 / 9; margin-inline: auto; overflow: hidden; border-radius: 6px; background: linear-gradient(160deg, #2b3440, #171c24); }
.tfx-canvas.is-light { background: linear-gradient(160deg, #f3f4f6, #d8dde4); }
.tfx-editor__tools { display: flex; align-items: center; gap: 4px; max-width: 800px; min-height: 32px; margin-inline: auto; }
.tfx-editor__tools small { color: var(--sc-text-secondary); font-size: 12px; }
.tfx-editor__tools .is-error { color: #ef4444; }
.tfx-editor__text { min-width: 0; min-height: 0; overflow-y: auto; padding: 4px 14px 14px; }
.tfx-editor__settings { grid-area: 2 / 2 / -1 / 3; border-left: 1px solid var(--sc-border-mute); }
.tfx-editor__switch { padding: 6px 12px; box-sizing: border-box; }

.tfx-editor.is-narrow { width: 100vw; height: 100dvh; grid-template-columns: minmax(0, 1fr); grid-template-rows: auto auto auto minmax(0, 1fr); border: 0; border-radius: 0; }
.is-narrow .tfx-editor__top { padding: 8px; gap: 6px; }
.is-narrow .tfx-editor__name { min-width: 72px; }
.is-narrow .tfx-editor__top small { display: none; }
.is-narrow .tfx-editor__preview { padding: 6px 8px 0; }
.is-narrow .tfx-canvas { width: min(100%, 62dvh); }
.is-narrow .tfx-editor__tools { flex-wrap: wrap; }
.is-narrow .tfx-editor__text { grid-row: 4; padding: 4px 8px 12px; }
.is-narrow .tfx-editor__settings { grid-area: 4 / 1; border-left: 0; }
</style>

<style>
html[data-text-effect-editing] .sc-screen-overlay { clip-path: inset(100%); }
html[data-text-effect-screen] :is(.n-modal-container, .sc-glass-settings-panel) { visibility: hidden !important; }
</style>
