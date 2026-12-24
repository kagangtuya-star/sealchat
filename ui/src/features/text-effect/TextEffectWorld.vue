<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { NButton, NRadioButton, NRadioGroup, useMessage } from 'naive-ui'
import { nanoid } from 'nanoid'
import { useWorldPresentationEditor } from '@/features/presentation/useWorldPresentationEditor'
import WorldPresentationOverlay from '@/features/presentation/WorldPresentationOverlay.vue'
import { WORLD_PRESENTATION_MAX_EFFECTS } from '@/features/presentation/world-presentation-config'
import { compareStageLayersTopToBottom } from '@/views/theater/stage/stage-layer-order'
import { cloneStageData } from '@/views/theater/stage/stage-editing'
import type { StageObject } from '@/views/theater/shared/stage-types'
import { theaterEffectConfigFromObject } from '@/views/theater/effects/theater-effect-types'
import type { TextEffectControl } from './text-effect-control'
import { openTextEffectEditor } from './text-effect-editor'
import TextEffectList from './TextEffectList.vue'

// The same resources the presentation manager edits; nothing is stored a second time.
const props = defineProps<{ control: TextEffectControl }>()
const message = useMessage()
const editor = useWorldPresentationEditor(props.control.worldId)
const { draft, ready, loading, saving, error, canEdit, previewPlaybacks } = editor
const items = computed(() => draft.value.effects.filter((object) => theaterEffectConfigFromObject(object).kind === 'text').sort(compareStageLayersTopToBottom))
const scope = ref<'world' | 'channel'>('channel')
const scopeName = computed(() => scope.value === 'world' ? `世界「${props.control.worldName}」的所有频道` : `频道「${props.control.channelName}」`)
const sending = ref('')

let closeEditor: (() => void) | undefined
onBeforeUnmount(() => closeEditor?.())
const edit = (original?: StageObject) => {
  if (!canEdit.value) return
  closeEditor = openTextEffectEditor({
    object: original ?? editor.createTextEffect(), isNew: !original, worldId: props.control.worldId, scopeLabel: '世界特效',
    save: editor.storeTextEffect(original),
  })
}
const copy = (object: StageObject) => {
  const next = cloneStageData(object)
  next.id = nanoid()
  next.name = `${object.name} 副本`.slice(0, 80)
  next.transform.order = editor.createTextEffect().transform.order
  void editor.storeTextEffect()(next)
}
const previewIds = computed(() => previewPlaybacks.value.map(item => item.effectId))
const send = async (action: 'play' | 'stop', id: string) => {
  if (sending.value) return
  sending.value = id
  try {
    if (!await props.control[action](scope.value, id, editor.revision.value)) message.error(action === 'play' ? '播放没有成功，请确认聊天已连接且配置为最新' : '停止没有成功，请重试')
    else if (action === 'play') message.success(`已在${scopeName.value}播放`)
  } finally {
    sending.value = ''
  }
}
</script>

<template>
  <div class="tfx-world">
    <div class="tfx-world__scope">
      <NRadioGroup v-model:value="scope" size="small" aria-label="播放范围"><NRadioButton value="channel">当前频道</NRadioButton><NRadioButton value="world">整个世界</NRadioButton></NRadioGroup>
      <small>播放给：{{ scopeName }}</small>
    </div>
    <p v-if="error && !ready" role="alert">{{ error }} <NButton text type="primary" @click="editor.load()">重试</NButton></p>
    <p v-else-if="!ready && loading">读取中…</p>
    <TextEffectList v-else :items="items" :busy="!canEdit || saving" :full="draft.effects.length >= WORLD_PRESENTATION_MAX_EFFECTS" :can-play="!sending"
      :preview-ids="previewIds" :stop-title="`停止${scopeName}的现场播放`" @stop-preview="editor.stopPreviewEffect"
      :play-title="`播放给${scopeName}`" empty="还没有世界特效文字"
      @create="edit()" @edit="edit" @copy="copy" @remove="editor.removeTextEffect" @preview="editor.previewEffect" @play="send('play', $event)" @stop="send('stop', $event)" />
    <WorldPresentationOverlay :world-id="control.worldId" :playbacks="previewPlaybacks" text-scope="local" />
  </div>
</template>

<style scoped>
.tfx-world { display: grid; gap: 10px; }
.tfx-world__scope { display: grid; gap: 4px; }
.tfx-world__scope small, .tfx-world p { margin: 0; color: var(--sc-text-secondary); overflow-wrap: anywhere; }
</style>
