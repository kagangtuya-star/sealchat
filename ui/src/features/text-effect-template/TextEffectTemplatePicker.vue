<script setup lang="ts">
import { computed, onMounted, ref, shallowRef, useTemplateRef } from 'vue'
import { NButton, NModal, useMessage } from 'naive-ui'
import { normalizeUICustomizationPolicy } from '@/services/ui-customization/types'
import { listTextEffectTemplates } from './api'
import { textEffectTemplates } from './index'
import { textEffectErrorText } from './manage'
import TextEffectTemplateEditor from './TextEffectTemplateEditor.vue'
import TextEffectTemplateManager from './TextEffectTemplateManager.vue'
import type { TextEffectStageContext } from './TextEffectTemplatePreview.vue'
import type { TextEffectTemplate } from './types'

const props = defineProps<{ stage: TextEffectStageContext }>()
const emit = defineEmits<{ change: [id: string | undefined] }>()
const message = useMessage()

const worldId = props.stage.worldId
const scope = { type: 'world' as const, worldId }
const ready = ref(false)
void textEffectTemplates.useWorld(worldId).then(() => { ready.value = true })
const templates = computed(() => textEffectTemplates.list('stage', worldId))
const value = computed(() => props.stage.config.customTemplateId)
const missing = computed(() => ready.value && value.value && !templates.value.some(({ id }) => id === value.value))

// Editors of a presentation do not have to manage the world; the list request tells.
const canManage = ref(false)
const policy = shallowRef(normalizeUICustomizationPolicy())
const read = async () => {
  const result = await listTextEffectTemplates(scope)
  policy.value = result.policy
  canManage.value = true
  return result.templates
}
onMounted(() => { read().catch(() => { canManage.value = false }) })

const editorShow = ref(false)
const managerShow = ref(false)
const manager = useTemplateRef<InstanceType<typeof TextEffectTemplateManager>>('manager')
const editing = shallowRef<TextEffectTemplate | null>(null)
const create = () => {
  editing.value = null
  editorShow.value = true
}
const edit = async () => {
  try {
    editing.value = (await read()).find(({ id }) => id === value.value) ?? null
    if (editing.value) editorShow.value = true
    else message.warning('这个模板已经不存在')
  } catch (cause) {
    message.error(textEffectErrorText(cause, '模板读取失败'))
  }
}
</script>

<template>
  <div class="fxt-picker">
    <div class="fxt-picker__list" role="radiogroup" aria-label="自定义特效">
      <button type="button" role="radio" :aria-checked="!value" :class="{ 'is-active': !value }" @click="emit('change', undefined)">不使用</button>
      <button v-for="template in templates" :key="template.id" type="button" role="radio" :title="template.name" :aria-checked="value === template.id"
        :class="{ 'is-active': value === template.id }" @click="emit('change', template.id)">{{ template.name }}</button>
    </div>
    <p v-if="missing" class="fxt-picker__note">当前选择的特效已停用或删除，文字会按普通样式显示。</p>
    <p v-else-if="ready && !templates.length" class="fxt-picker__note">这个世界还没有启用的演出文字特效。</p>
    <div v-if="canManage" class="fxt-picker__actions">
      <NButton size="small" secondary @click="create">新建特效</NButton>
      <NButton v-if="value" size="small" secondary @click="edit">编辑当前</NButton>
      <NButton size="small" quaternary @click="managerShow = true">管理与导入</NButton>
    </div>
    <TextEffectTemplateEditor v-model:show="editorShow" :scope="scope" :policy="policy" kind="stage" :template="editing" :stage="stage" @saved="emit('change', $event.id)" />
    <NModal v-model:show="managerShow" preset="card" class="sc-fluid-modal" size="small" title="文字演出管理器"
      :trap-focus="!manager?.hasOverlay" :close-on-esc="!manager?.hasOverlay">
      <TextEffectTemplateManager ref="manager" :scope="scope" />
    </NModal>
  </div>
</template>

<style scoped>
.fxt-picker { display: flex; flex-direction: column; gap: 10px; }
.fxt-picker__list { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 8px; }
.fxt-picker__list > button { padding: 9px 11px; overflow: hidden; border: 1px solid var(--sc-border-mute); border-radius: 8px; color: var(--sc-text-primary); background: var(--sc-bg-elevated); font: inherit; font-size: 13px; text-align: left; text-overflow: ellipsis; white-space: nowrap; cursor: pointer; }
.fxt-picker__list > button:hover { border-color: var(--tfx-accent); }
.fxt-picker__list > button.is-active { border-color: var(--tfx-accent); color: var(--tfx-accent); background: color-mix(in srgb, var(--tfx-accent) 14%, transparent); }
.fxt-picker__list > button:focus-visible { outline: 2px solid var(--tfx-accent); outline-offset: 1px; }
.fxt-picker__note { margin: 0; color: var(--sc-text-secondary); font-size: 12px; line-height: 1.5; }
.fxt-picker__actions { display: flex; flex-wrap: wrap; gap: 8px; }
</style>
