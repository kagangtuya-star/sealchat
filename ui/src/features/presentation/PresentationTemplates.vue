<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { NButton, NIcon, NInput, NInputNumber, NSelect, NSwitch, useDialog, useMessage } from 'naive-ui'
import { Copy, Plus, Trash, X } from '@vicons/tabler'
import { nanoid } from 'nanoid'
import { choiceOf, composition, effectTargets, labels, layerRecord, layers, templateIssue, type Catalog, type Composition, type Layer, type Selection } from './composition'
import type { WorldPresentationConfig } from './world-presentation-config'
import type { WorldPresentationLiveControl } from './world-presentation-runtime'
import PresentationPreview from './PresentationPreview.vue'
import { compositionPicker as picker } from './composition-picker'

const props = defineProps<{
  worldId: string; config: WorldPresentationConfig; catalog: Catalog; live?: WorldPresentationLiveControl
  defaults: Record<Layer, { id: string }>
  capture: () => Record<Layer, Selection>; canEdit: boolean; dirty: boolean; visible: boolean
}>()
const emit = defineEmits<{ change: [templates: Composition[]]; preview: [template: Composition] }>()
const dialog = useDialog()
const message = useMessage()
const items = computed(() => props.config.templates ?? [])
const search = ref('')
const selected = ref('')
const current = computed(() => items.value.find(t => t.id === selected.value) ?? items.value[0])
const issue = computed(() => current.value && templateIssue(current.value, props.config, props.catalog))
const sample = computed(() => {
  const initial = props.capture()
  return layerRecord(key => current.value.layers[key].mode === 'keep' ? initial[key] : current.value.layers[key])
})
const options = [
  { label: '保持不变', value: 'keep' }, { label: '指定资源', value: 'set' },
  { label: '关闭', value: 'off' }, { label: '恢复默认', value: 'default' },
]
const effects = computed(() => effectTargets(props.config.effects).map(e =>
  e.text ? { ...e, label: `特效文字 · ${e.label}` } : e))
function open(id: string) { search.value = ''; selected.value = id }
function create(mode: 'new' | 'copy' | 'capture') {
  if (!props.canEdit || items.value.length >= 64) { message.warning('最多保存 64 个演出模板'); return }
  const source = mode === 'copy' ? current.value : undefined
  const next = composition({ ...source, id: nanoid(), name: source ? `${source.name} 副本` : `新模板 ${items.value.length + 1}`,
    layers: mode === 'capture' ? props.capture() : source?.layers })
  emit('change', [...items.value, next])
  open(next.id)
}
function patch(changes: Partial<Composition>) {
  if (props.canEdit) emit('change', items.value.map(t => t === current.value ? { ...t, ...changes } : t))
}
function changeLayer(key: Layer, value: Selection) {
  patch({ layers: { ...current.value.layers, [key]: value } })
}
function editEffect(index: number, change?: Partial<Composition['entryEffects'][number]>) {
  const entryEffects = current.value.entryEffects.slice()
  if (change) entryEffects[index] = { ...entryEffects[index], ...change }
  else entryEffects.splice(index, 1)
  patch({ entryEffects })
}
function remove() {
  const item = current.value
  const refs = props.config.sequences.filter(s => s.steps.some(step => {
    const c = choiceOf(step)
    return c?.kind === 'template' && c.mode === 'set' && c.targetId === item.id
  }))
  if (refs.length) { message.warning(`序列「${refs.map(s => s.name).join('、')}」仍在引用此模板`); return }
  dialog.warning({ title: '删除演出模板', content: `删除「${item.name}」？`, positiveText: '删除', negativeText: '取消',
    onPositiveClick: () => emit('change', items.value.filter(t => t.id !== item.id)) })
}
watch(items, () => { if (!current.value) selected.value = '' })
defineExpose({ open, create })
</script>

<template>
  <div class="templates">
    <aside>
      <div class="tools">
        <NInput v-model:value="search" size="small" placeholder="搜索模板" clearable />
        <NButton size="small" type="primary" :disabled="!canEdit || items.length >= 64" @click="create('new')">
          <template #icon><NIcon :component="Plus" /></template>新建
        </NButton>
      </div>
      <NButton v-if="live" size="small" block :disabled="!canEdit || !live.scene" @click="create('capture')">按当前画面新建模板</NButton>
      <div class="list">
        <button v-for="item in items.filter(t => t.name.toLowerCase().includes(search.trim().toLowerCase()))" :key="item.id"
          :aria-pressed="item.id === current?.id" @click="selected = item.id">
          {{ item.name || '未命名模板' }}<small>{{ templateIssue(item, config, catalog) }}</small>
        </button>
      </div>
    </aside>
    <section v-if="current" :key="current.id">
      <div class="tools">
        <NInput :value="current.name" :disabled="!canEdit" maxlength="128" placeholder="模板名称" @update:value="patch({ name: $event })" />
        <NSwitch :value="current.enabled" :disabled="!canEdit" aria-label="启用模板" @update:value="patch({ enabled: $event })" />
        <NButton quaternary title="复制模板" :disabled="!canEdit" @click="create('copy')"><NIcon :component="Copy" /></NButton>
        <NButton quaternary title="删除模板" :disabled="!canEdit" @click="remove"><NIcon :component="Trash" /></NButton>
      </div>
      <div class="body">
        <div class="form">
          <div v-for="key in layers" :key="key" class="setting">
            <span>{{ labels[key] }}</span>
            <NSelect v-bind="picker" size="small" :value="current.layers[key].mode" :options="options" :disabled="!canEdit"
              @update:value="changeLayer(key, { mode: $event })" />
            <NSelect v-if="current.layers[key].mode === 'set'" v-bind="picker" size="small" filterable :value="current.layers[key].presetId || null"
              :options="catalog[key].map(p => ({ label: p.name, value: p.id }))" :disabled="!canEdit"
              :placeholder="`选择${labels[key]}`" @update:value="changeLayer(key, { mode: 'set', presetId: $event })" />
          </div>
          <div class="setting">
            <span>淡入时长</span>
            <NInputNumber size="small" :value="current.transitionMs" :disabled="!canEdit" :step="100" :min="0" :max="5000"
              :precision="0" @update:value="patch({ transitionMs: $event ?? 0 })" />
            <small>毫秒</small>
          </div>
          <div class="tools divider">
            <strong>入场特效</strong>
            <NButton size="small" :disabled="!canEdit || !effects.length || current.entryEffects.length >= 16"
              @click="editEffect(current.entryEffects.length, { effectId: effects.find(e => !e.disabled)?.value || '', delayMs: 0 })">
              <template #icon><NIcon :component="Plus" /></template>添加
            </NButton>
          </div>
          <div v-for="(entry, i) in current.entryEffects" :key="i" class="entry">
            <NSelect v-bind="picker" size="small" :disabled="!canEdit" filterable :options="effects" :value="entry.effectId || null"
              @update:value="editEffect(i, { effectId: $event })" />
            <small>延迟</small>
            <NInputNumber size="small" :disabled="!canEdit" :min="0" :max="60000" :step="100" :precision="0" :value="entry.delayMs"
              @update:value="editEffect(i, { delayMs: $event ?? 0 })" />
            <small>毫秒</small>
            <NButton size="tiny" quaternary title="移除特效" :disabled="!canEdit" @click="editEffect(i)"><NIcon :component="X" /></NButton>
          </div>
        </div>
        <div class="sample">
          <PresentationPreview v-if="visible" :world-id="worldId" :catalog="catalog" :defaults="defaults" :selections="sample" :transition-ms="current.transitionMs" />
          <small v-if="issue">{{ issue }}</small>
        </div>
      </div>
      <footer>
        <NButton v-if="live" size="small" :disabled="!canEdit || !live.scene" title="用所选范围的画面替换模板中的四层设置，保留入场特效" @click="patch({ layers: capture() })">导入当前画面</NButton>
        <NButton size="small" :disabled="!!issue" @click="emit('preview', current)">本地预览</NButton>
        <NButton v-if="live" size="small" type="primary" :disabled="dirty || !!issue || !live.config?.templates?.some(t => t.id === current.id)"
          :title="dirty ? '请先保存修改' : issue || `在${live.scope === 'world' ? '整个世界' : '当前频道'}使用此模板`" @click="live.play('template', current.id)">应用模板</NButton>
      </footer>
    </section>
    <div v-else class="blank"><NButton :disabled="!canEdit" @click="create('new')">新建演出模板</NButton></div>
  </div>
</template>

<style scoped>
.templates { display:grid; grid-template-columns:240px minmax(0,1fr); min-height:0; flex:1; font-size:13px; }
aside,section,.form,.list { min-width:0; display:flex; flex-direction:column; gap:12px; }
aside,section { padding:16px; overflow:auto; }
aside { border-right:1px solid var(--sc-border-mute); background:var(--sc-bg-page); }
.list { gap:4px; overflow:auto; }
.list button { padding:9px; font:inherit; color:inherit; border:0; border-radius:4px; background:none; cursor:pointer; text-align:left; overflow-wrap:anywhere; }
.list button:hover { background:var(--sc-bg-hover); }
.list button[aria-pressed=true] { color:var(--wp-accent); background:color-mix(in srgb,var(--wp-accent) 12%,transparent); }
.tools,footer { display:flex; align-items:center; justify-content:space-between; gap:8px; }
.body { display:grid; grid-template-columns:minmax(350px,1.3fr) minmax(200px,1fr); gap:24px; padding-top:12px; }
.setting,.entry { display:grid; grid-template-columns:62px 112px minmax(0,1fr); gap:8px; align-items:center; }
.entry { grid-template-columns:minmax(0,1fr) auto 110px auto auto; }
.divider,footer { padding-top:14px; border-top:1px solid var(--sc-border-mute); }
footer { margin-top:auto; justify-content:flex-end; flex-wrap:wrap; }
small { display:block; color:var(--sc-text-secondary); font-size:12px; }
.blank { margin:auto; padding:24px; }
@media(max-width:960px) { .body { grid-template-columns:1fr; } .sample { max-width:420px; } }
@media(max-width:720px) {
  .templates { grid-template-columns:1fr; grid-template-rows:auto minmax(0,1fr); }
  aside,section { padding:10px; gap:8px; }
  aside { max-height:150px; }
  .list { flex-direction:row; flex-shrink:0; }
  .list button { white-space:nowrap; }
  .setting { grid-template-columns:62px minmax(0,1fr); }
  .setting>:nth-child(3) { grid-column:2; }
  .entry { grid-template-columns:minmax(0,1fr) auto 86px auto auto; gap:4px; }
}
</style>
