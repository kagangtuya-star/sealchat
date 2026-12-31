<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { NAlert, NButton, NEmpty, NIcon, NRadioButton, NRadioGroup, NSpin, NTab, NTabs, useDialog, useThemeVars } from 'naive-ui'
import { useMediaQuery } from '@vueuse/core'
import { Bolt, Copy, DeviceFloppy, Maximize, Minimize, PlayerPlay, PlayerStop, Stars } from '@vicons/tabler'
import { urlBase } from '@/stores/_config'
import TheaterEffectPanel from '@/views/theater/effects/TheaterEffectPanel.vue'
import TheaterEffectPositionAdjuster from '@/views/theater/effects/TheaterEffectPositionAdjuster.vue'
import { setTheaterEffectConfig, theaterEffectConfigFromObject } from '@/views/theater/effects/theater-effect-types'
import { backgroundWorld, foregroundWorld } from '@/composables/useWorldGlassBackground'
import WorldGlassPresetManager from '@/views/chat/components/WorldGlassPresetManager.vue'
import ParticleWorld from '@/features/scene-overlay/ParticleWorld.vue'
import { particleWorld } from '@/features/scene-overlay/particles'
import WorldSequences from './WorldSequences.vue'
import PresentationBoards from './PresentationBoards.vue'
import PresentationTemplates from './PresentationTemplates.vue'
import PresentationPreview from './PresentationPreview.vue'
import { useCompositionPreview } from './useCompositionPreview'
import { usePresentationCatalog } from './usePresentationCatalog'
import { choiceOf, isLayer, labels, layerRecord, layers, type Layer, type ResourceKind, type Selection } from './composition'
import { openTextEffectEditor } from '@/features/text-effect/text-effect-editor'
import type { StageImageRef, StageObject, StageObjectTransform } from '@/views/theater/shared/stage-types'
import { resolveTheaterStageMediaLocation } from '@/views/theater/stage/stage-media'
import { useWorldPresentationEditor } from './useWorldPresentationEditor'
import { WORLD_PRESENTATION_MAX_EFFECTS } from './world-presentation-config'
import type { WorldPresentationLiveControl } from './world-presentation-runtime'
import WorldPresentationLiveBoard from './WorldPresentationLiveBoard.vue'
import WorldPresentationOverlay from './WorldPresentationOverlay.vue'

const props = defineProps<{ worldId: string, live?: WorldPresentationLiveControl }>()
const emit = defineEmits<{ saved: [revision: string]; close: [] }>()
const compact = defineModel<boolean>('compact', { default: false })

const editor = useWorldPresentationEditor(props.worldId)
const { draft, selectedId, dirty, loading, saving, error, stale, ready, canEdit, adapter } = editor
const dialog = useDialog()
const themeVars = useThemeVars()
const wide = useMediaQuery('(min-width: 860px)')
const sequencePanel = ref<InstanceType<typeof WorldSequences> | null>(null)
const templatePanel = ref<InstanceType<typeof PresentationTemplates> | null>(null)
const portal = ref<HTMLElement>()
const { catalog, loading: catalogLoading, permissions, error: catalogError, reload: reloadCatalog } = usePresentationCatalog(props.worldId)
const mediaInput = ref<HTMLInputElement | null>(null)
const pendingMediaEffectId = ref('')
type Tab = 'live' | ResourceKind
const tab = ref<Tab>(props.live ? 'live' : 'template')
const target = ref('')
const scopeName = computed(() => props.live?.scope === 'world' ? `世界 · ${props.live.worldName}` : `频道 · ${props.live?.channelName}`)
const overrides = computed(() => layers.filter(k => props.live?.overrides?.[k]))
const following = ref(false)
async function followWorld() {
  if (!props.live || following.value) return
  following.value = true
  try { await props.live.followWorld() } finally { following.value = false }
}
const defaults = computed(() => layerRecord(key => {
  const inherited = props.live?.inherited?.layers[key]
  if (inherited) return { id: inherited.presetId || '', name: inherited.preset?.name || '已关闭', source: '世界现场', off: inherited.mode === 'off' }
  const state = key === 'background' ? backgroundWorld.worldGlassState.value : key === 'foreground' ? foregroundWorld.worldGlassState.value :
    key === 'particles' ? particleWorld.value : null
  const world = props.live?.scope !== 'channel'
  if (!world && state?.source === 'off') return { id: '', name: '已关闭', source: '频道规则', off: true }
  const preset = state?.enabled && state.worldId === props.worldId
    ? world ? catalog.value[key].find(item => item.id === state.activePresetId) : state.preset : null
  return { id: preset?.id || '', name: preset?.name || (key === 'board' ? '未展示' : '个人设置'),
    source: preset ? (!world && state?.source === 'channel' ? '频道规则' : '世界默认') : '默认' }
}))
const capture = () => layerRecord<Selection>(key => {
  const layer = props.live?.scene?.layers[key]
  if (layer?.mode === 'off' || (!layer && defaults.value[key].off)) return { mode: 'off' }
  const presetId = layer?.presetId || defaults.value[key].id
  return presetId ? { mode: 'set', presetId } : { mode: 'default' }
})
const preview = useCompositionPreview(editor, capture, () => props.live?.scene)
watch([() => props.live?.scope, () => props.live?.channelId], preview.stop)
function references(kind: Layer, id: string) {
  return [
    ...(draft.value.templates || []).filter(t => t.layers[kind].presetId === id).map(t => t.name),
    ...draft.value.sequences.filter(s => s.steps.some(step => {
      const c = choiceOf(step)
      return c?.kind === kind && c.mode === 'set' && c.targetId === id
    })).map(s => s.name),
  ]
}
watch(tab, (next, previous) => {
  if (!isLayer(next)) target.value = ''
  if (isLayer(previous)) void reloadCatalog()
})

const themeStyle = computed(() => ({
  '--wp-accent': themeVars.value.primaryColor,
  '--wp-accent-alt': themeVars.value.infoColor,
  '--theater-accent': themeVars.value.primaryColor,
  '--theater-border': 'var(--sc-border-strong)',
  '--theater-panel-bg': 'var(--sc-bg-surface)',
}))

const status = computed(() => {
  if (!ready.value) return loading.value ? { tone: 'muted', text: '读取中…' } : { tone: 'error', text: '读取失败' }
  if (saving.value) return { tone: 'muted', text: '保存中…' }
  if (stale.value) return { tone: 'warning', text: '版本已过期' }
  if (dirty.value) return { tone: 'warning', text: '有未保存的修改' }
  return { tone: 'success', text: '已保存' }
})

// Live playback resolves targets in the saved revision, never in this draft.
const savedEffect = (id: string) => props.live?.config?.effects.find((effect) => effect.id === id && effect.visible)
const livePlayTitle = (available: boolean) => (!available
  ? '请先保存并启用此特效'
  : `在${scopeName.value}播放${dirty.value ? '已保存的版本' : '此特效'}`)

const save = async () => {
  if (await editor.save()) emit('saved', editor.revision.value)
}

const confirmDiscard = (title: string, content: string, positiveText: string, onConfirm: () => void) => {
  dialog.warning({ title, content, positiveText, negativeText: '取消', onPositiveClick: onConfirm })
}

const reload = () => {
  if (!dirty.value) {
    void editor.load()
    return
  }
  confirmDiscard('重新加载演出配置', '本地未保存的修改将被丢弃，并载入服务器上的最新版本。', '放弃修改并重新加载', () => { void editor.load() })
}

const jumpToEdit = (kind: ResourceKind, id: string) => {
  compact.value = false
  tab.value = kind
  target.value = id
  if (kind === 'effect' && id) selectedId.value = id
  if (kind === 'template') templatePanel.value?.open(id)
  if (kind === 'sequence') sequencePanel.value?.openSequence(id)
}

const requestMediaUpload = (effectId: string) => {
  if (!canEdit.value || editor.mediaUploading.value) return
  pendingMediaEffectId.value = effectId
  mediaInput.value?.click()
}

const handleMediaInput = (event: Event) => {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  const effectId = pendingMediaEffectId.value
  input.value = ''
  pendingMediaEffectId.value = ''
  if (file && effectId) void editor.uploadMedia(effectId, file)
}

let closeTextEditor: (() => void) | undefined
const copyText = async (object: StageObject) => {
  if (await editor.copyTextEffect(object) && !dirty.value) emit('saved', editor.revision.value)
}
const editText = (object?: StageObject) => {
  if (!canEdit.value) return
  preview.stop()
  const storeText = editor.storeTextEffect(object)
  closeTextEditor = openTextEffectEditor({
    object: object ?? editor.createTextEffect(), isNew: !object, worldId: props.worldId, scopeLabel: '世界特效',
    save: async (next, uploaded) => {
      const ok = await storeText(next, uploaded)
      if (ok && !dirty.value) emit('saved', editor.revision.value)
      return ok
    },
  })
}
onBeforeUnmount(() => closeTextEditor?.())

// Position edits go straight into the draft, so the adjuster previews unsaved changes.
const resolveMedia = (image: StageImageRef) => resolveTheaterStageMediaLocation(image, {
  worldId: props.worldId,
  channelId: '',
  scopeType: 'world',
  urlBase,
})
const updateEffectTransform = (id: string, transform: StageObjectTransform) => {
  if (canEdit.value) adapter.edit('调整特效位置', [id], (object) => { object.transform = transform })
}
const updateEffectMediaPosition = (id: string, position: { x: number, y: number }) => {
  if (!canEdit.value) return
  adapter.edit('移动特效媒体', [id], (object) => {
    const effect = theaterEffectConfigFromObject(object)
    effect.builtin.mediaTransform.x = position.x
    effect.builtin.mediaTransform.y = position.y
    setTheaterEffectConfig(object, effect)
  })
}

const handleKeydown = (event: KeyboardEvent) => {
  if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 's') {
    event.preventDefault()
    void save()
  }
}

defineExpose({
  hasUnsavedChanges: () => dirty.value,
  isSaving: () => saving.value || editor.mediaUploading.value,
})
</script>

<template>
  <div class="wp-console" :class="{ compact }" :style="themeStyle" @keydown="handleKeydown">
    <div ref="portal" class="wp-portal" />
    <input ref="mediaInput" class="wp-console__media-input" type="file" accept="image/png,image/apng,image/jpeg,image/webp,image/gif,video/webm,.apng,.webm" @change="handleMediaInput">
    <header class="wp-console__header">
      <div class="wp-console__title">
        <span class="wp-console__badge"><n-icon><Stars /></n-icon></span>
        <div>
          <strong>演出管理器</strong>
          <small>{{ live ? live.worldName : '世界资源' }}</small>
        </div>
      </div>

      <n-tabs v-show="!compact" v-model:value="tab" type="line" size="small" class="wp-console__tabs" :animated="false">
        <n-tab v-if="live" name="live">现场</n-tab>
        <n-tab name="template">演出模板</n-tab>
        <n-tab v-for="key in layers" :key="key" :name="key">{{ labels[key] }}</n-tab>
        <n-tab name="effect">特效与文字</n-tab>
        <n-tab name="sequence">自动化序列</n-tab>
      </n-tabs>

      <div class="wp-console__actions">
        <span v-if="!compact" class="wp-console__status" :class="`is-${status.tone}`" role="status" :title="status.text">
          <i aria-hidden="true" /><span>{{ status.text }}</span>
        </span>
        <n-button v-if="dirty && !saving && !compact" size="small" quaternary @click="reload">放弃修改</n-button>
        <n-button
          v-if="!compact"
          size="small"
          type="primary"
          :loading="saving"
          :disabled="!dirty || stale || !ready || editor.mediaUploading.value"
          title="保存（Ctrl+S）"
          @click="save"
        >
          <template #icon><n-icon><DeviceFloppy /></n-icon></template>
          保存
        </n-button>
        <n-button v-if="live && tab === 'live'" size="small" quaternary :title="compact ? '展开' : '紧凑模式'" @click="compact = !compact">
          <n-icon :component="compact ? Maximize : Minimize" />
        </n-button>
        <slot name="header-extra" />
      </div>
    </header>
    <div v-if="live" class="wp-scope">
      <NRadioGroup size="small" aria-label="现场作用范围" :value="live.scope" @update:value="live.selectScope($event === 'world' ? 'world' : 'channel')">
        <NRadioButton value="world">整个世界</NRadioButton>
        <NRadioButton value="channel">当前频道</NRadioButton>
      </NRadioGroup>
      <strong :title="scopeName">{{ scopeName }}</strong>
      <div v-if="overrides.length" class="wp-overrides" role="status">
        <span>「{{ live.channelName }}」未跟随世界：{{ overrides.map(k => labels[k]).join('、') }}</span>
        <NButton size="tiny" secondary type="warning" :loading="following" @click="followWorld">
          {{ overrides.length === 1 ? '跟随世界' : '全部跟随世界' }}
        </NButton>
      </div>
    </div>

    <div v-if="ready && (stale || error)" class="wp-console__banners">
      <n-alert v-if="stale" type="warning" :show-icon="true" title="其他管理员已保存了更新的演出配置">
        <div class="wp-console__banner-body">
          <span>你的修改基于旧版本，无法直接保存。重新加载会载入最新版本并丢弃本地修改。</span>
          <n-button size="small" @click="reload">重新加载</n-button>
        </div>
      </n-alert>
      <n-alert v-else-if="error" type="error" closable @close="error = ''">{{ error }}</n-alert>
    </div>

    <main class="wp-console__body">
      <div v-if="catalogError" class="wp-console__note" role="alert">{{ catalogError }} <n-button text @click="reloadCatalog">重试</n-button></div>
      <div v-if="!ready && loading" class="wp-console__center"><n-spin /></div>
      <n-empty v-else-if="!ready" class="wp-console__center" description="无法读取演出配置">
        <template #extra><n-button size="small" @click="editor.load()">重试</n-button></template>
      </n-empty>
      <template v-else>
        <WorldPresentationLiveBoard
          v-if="live" v-show="tab === 'live'"
          :live="live" :world-id="worldId" :catalog="catalog" :defaults="defaults" :compact="compact"
          @edit="jumpToEdit"
          @capture="compact = false; tab = 'template'; templatePanel?.create('capture')"
          @reload="reloadCatalog(); live.retry()"
        />
        <p v-if="live && tab === 'live' && dirty" class="wp-console__note">
          <n-icon><Bolt /></n-icon>现场仍使用已保存的版本。
        </p>

        <PresentationTemplates v-show="tab === 'template'" ref="templatePanel" :world-id="worldId" :config="draft"
          :catalog="catalog" :defaults="defaults" :live="live" :capture="capture" :can-edit="canEdit" :dirty="dirty" :visible="tab === 'template'"
          @change="editor.update({ templates: $event })" @preview="preview.start" />
        <div v-if="tab === 'background' || tab === 'foreground' || tab === 'particles'" class="wp-library">
          <n-spin v-if="!portal || catalogLoading && !permissions[tab]" size="small" />
          <ParticleWorld v-else-if="tab === 'particles'" :portal="portal"
            :state="particleWorld?.worldId === worldId ? particleWorld : { worldId, channelId: '', canManage:permissions.particles, revision:0, enabled:false, activePresetId:'', effectivePresetId:'', preset:null, matchedTrigger:null, source:'none' }"
            :initial="target" :references="id => references('particles', id)" />
          <WorldGlassPresetManager v-else :key="tab" :world-id="worldId" :channel-id="live?.channelId" :initial="target"
            :catalog-can-manage="permissions[tab]"
            :portal="tab === 'foreground' ? portal : undefined" :references="id => references(tab === 'foreground' ? 'foreground' : 'background', id)" />
        </div>
        <PresentationBoards v-if="tab === 'board'" :catalog="catalog" :world-id="worldId" :live="live" :dirty="dirty"
          :initial="target" :references="id => references('board', id)" @reload="reloadCatalog" @close="emit('close')" />
        <section v-show="tab === 'effect'" class="wp-console__pane" aria-label="特效">
          <TheaterEffectPanel
            :objects="draft.effects"
            :selected-id="selectedId"
            :adapter="adapter"
            :can-edit="canEdit"
            :can-add="draft.effects.length < WORLD_PRESENTATION_MAX_EFFECTS"
            :can-upload="canEdit && !editor.mediaUploading.value"
            :audio-assets="editor.audioAssets.value"
            :audio-loading="editor.audioLoading.value"
            :audio-uploading="false"
            :audio-error="editor.audioError.value"
            :organizer-folders="[]"
            :organizer-items="[]"
            :layout="wide ? 'split' : 'stack'"
            text-effects
            @add-text="editText()"
            @edit-text="editText"
            @upload="requestMediaUpload"
            @media-url="editor.setMedia"
          >
            <template #position="{ object }">
              <TheaterEffectPositionAdjuster
                :object="object"
                :resolve-media="resolveMedia"
                :disabled="!canEdit"
                @update-transform="transform => updateEffectTransform(object.id, transform)"
                @update-media-position="position => updateEffectMediaPosition(object.id, position)"
              />
            </template>
            <template #actions="{ object }">
              <n-button v-if="canEdit && theaterEffectConfigFromObject(object).kind === 'text'" size="small" secondary
                :disabled="draft.effects.length >= WORLD_PRESENTATION_MAX_EFFECTS" @click="copyText(object)">
                <template #icon><n-icon><Copy /></n-icon></template>复制
              </n-button>
              <n-button v-if="live?.activeEffects.includes(object.id)" size="small" secondary
                @click="live.play('effect', object.id, 'stop')">
                <template #icon><n-icon><PlayerStop /></n-icon></template>
                {{ live.scope === 'world' ? '停止世界播放' : '停止频道播放' }}
              </n-button>
              <n-button
                v-if="live"
                size="small"
                type="primary"
                secondary
                :disabled="!savedEffect(object.id)"
                :title="livePlayTitle(!!savedEffect(object.id))"
                @click="live.play('effect', object.id)"
              >
                <template #icon><n-icon><Bolt /></n-icon></template>
                {{ live.scope === 'world' ? '在世界播放' : '在频道播放' }}
              </n-button>
            </template>
          </TheaterEffectPanel>
        </section>

        <section v-show="tab === 'sequence'" class="wp-console__pane wp-console__pane--sequences" aria-label="自动化序列">
          <WorldSequences ref="sequencePanel" :config="draft" :catalog="catalog" :can-edit="canEdit" :live="live"
            @change="editor.update({ sequences: $event })" @preview="preview.start" />
        </section>
      </template>
    </main>

    <WorldPresentationOverlay :world-id="worldId" :playbacks="editor.previewPlaybacks.value" elevated />
    <Teleport to="body">
      <PresentationPreview v-if="preview.selections.value" class="wp-full-preview" inert :world-id="worldId"
        :selections="preview.selections.value" :catalog="catalog" :defaults="defaults" :transition-ms="preview.transitionMs.value" />
      <button
        v-if="preview.active.value || editor.previewPlaybacks.value.length"
        type="button"
        class="wp-preview-stop"
        :style="themeStyle"
        @click="preview.stop()"
      >
        <n-icon><PlayerStop /></n-icon>停止预览
        <small><n-icon><PlayerPlay /></n-icon>仅你可见</small>
      </button>
    </Teleport>
  </div>
</template>

<style scoped>
.wp-console { height: 100%; min-height: 0; display: flex; flex-direction: column; overflow: hidden; border-radius: inherit; color: var(--sc-text-primary); background: var(--sc-bg-surface); }
.wp-console__media-input { display: none; }
.wp-scope { display:flex; align-items:center; gap:10px; padding:8px 16px; flex-wrap:wrap; border-bottom:1px solid var(--sc-border-mute); }
.wp-scope strong { flex:1 1 90px; min-width:0; white-space:nowrap; text-overflow:ellipsis; overflow:hidden; font-size:13px; }
.wp-overrides { display:flex; align-items:center; gap:8px; min-width:0; font-size:12px; color:v-bind('themeVars.warningColor'); }
.wp-overrides span { min-width:0; overflow-wrap:anywhere; }
.wp-overrides .n-button { flex:none; }
.compact .wp-scope { padding:5px 10px; }
.wp-console__header { display: grid; grid-template-columns: auto minmax(0, 1fr) auto; align-items: center; gap: 18px; padding: 10px 16px; border-bottom: 1px solid var(--sc-border-strong); background: var(--sc-bg-header, var(--sc-bg-surface)); }
.wp-console__title { min-width: 0; max-width: 210px; display: flex; align-items: center; gap: 10px; }
.wp-console__title > div { min-width: 0; display: grid; gap: 1px; }
.wp-console__title strong { font-size: 15px; }
.wp-console__title small { overflow: hidden; color: var(--sc-text-secondary); font-size: 12px; text-overflow: ellipsis; white-space: nowrap; }
.wp-console__badge { width: 32px; height: 32px; display: grid; flex: 0 0 auto; place-items: center; border-radius: 9px; color: var(--wp-accent); background: color-mix(in srgb, var(--wp-accent) 15%, transparent); font-size: 18px; }
.wp-console__tabs { min-width:0; }
.wp-library { width:min(100%,800px); margin-inline:auto; padding:16px; box-sizing:border-box; overflow:auto; display:grid; gap:12px; }
.wp-library :deep(.world-glass__grid) { grid-template-columns:repeat(auto-fill,minmax(min(200px,100%),1fr)); }
.wp-library :deep(.world-glass__current) { max-width:240px; }
.wp-full-preview.preview { position:fixed; inset:0; width:100vw; height:100dvh; z-index:3999; background:transparent; pointer-events:none; }
.compact .wp-console__header { grid-template-columns:1fr auto; padding:6px 10px; }
.compact .wp-console__title small { display:none; }
.wp-console__actions { min-width: 0; display: flex; align-items: center; justify-content: flex-end; gap: 8px; }
.wp-console__status { display: inline-flex; align-items: center; gap: 6px; overflow: hidden; color: var(--sc-text-secondary); font-size: 12px; text-overflow: ellipsis; white-space: nowrap; }
.wp-console__status i { width: 7px; height: 7px; flex: 0 0 auto; border-radius: 50%; background: currentColor; }
.wp-console__status.is-success i { background: v-bind('themeVars.successColor'); }
.wp-console__status.is-warning { color: v-bind('themeVars.warningColor'); }
.wp-console__status.is-error { color: v-bind('themeVars.errorColor'); }
.wp-console__banners { display: grid; gap: 8px; padding: 10px 16px 0; }
.wp-console__banner-body { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 8px; }
.wp-console__body { min-height: 0; display: flex; flex: 1; flex-direction: column; overflow: hidden; }
.wp-console__center { margin: auto; padding: 48px 16px; }
.wp-console__note { display: flex; align-items: center; gap: 6px; margin: 0; padding: 8px 20px; border-top: 1px solid var(--sc-border-mute); color: var(--sc-text-secondary); font-size: 12px; }
.wp-console__pane { min-height: 0; display: flex; flex: 1; flex-direction: column; overflow: hidden; }
.wp-console__pane--sequences { width: min(100%, 980px); margin-inline: auto; }

/* The theater panels are tuned for a compact floating panel; give them console density. */
.wp-console :deep(.theater-effect-row__select),
.wp-console :deep(.theater-effect-folder__main strong) { font-size: 13px; }
.wp-console :deep(.theater-effect-row.is-active) { box-shadow: inset 3px 0 0 var(--wp-accent); }
.wp-console :deep(.theater-effect-editor > label) { font-size: 13px; }
.wp-console :deep(.theater-effect-panel-content.is-split .theater-effect-editor) { grid-template-columns: 110px minmax(0, 640px); }
.wp-console :deep(.theater-effect-panel-content.is-split .theater-effect-media-fx),
.wp-console :deep(.theater-effect-panel-content.is-split .theater-effect-colors) { max-width: 750px; }

.wp-preview-stop { position: fixed; z-index: 4001; top: 16px; right: 0; left: 0; width: fit-content; display: flex; margin-inline: auto; align-items: center; gap: 8px; padding: 9px 16px; border: 1px solid color-mix(in srgb, var(--wp-accent) 60%, transparent); border-radius: 999px; color: #fff; background: rgba(15, 23, 42, .86); box-shadow: 0 10px 30px rgba(0, 0, 0, .35); font: inherit; font-size: 13px; cursor: pointer; }
.wp-preview-stop:hover, .wp-preview-stop:focus-visible { background: rgba(15, 23, 42, .96); outline: 2px solid var(--wp-accent); outline-offset: 2px; }
.wp-preview-stop small { display: inline-flex; align-items: center; gap: 3px; opacity: .7; font-size: 11px; }

@media (max-width: 1120px) {
  .wp-console__header { grid-template-columns: minmax(0, 1fr) auto; gap: 10px; padding: 10px 12px; }
  .wp-console__tabs { width: 100%; grid-column: 1 / -1; grid-row: 2; }
  .wp-console__title small { display: none; }
}
@media (max-width: 480px) {
  .wp-console__status > span { display: none; }
  .wp-console__badge { display:none; }
  .wp-console__actions { flex-wrap:wrap; gap:4px; }
  .wp-console__header { grid-template-columns:minmax(76px, 1fr) minmax(0, auto); }
  .wp-scope { padding:6px 10px; }
}
</style>
