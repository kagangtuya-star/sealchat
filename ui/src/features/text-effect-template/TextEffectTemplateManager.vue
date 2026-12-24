<script setup lang="ts">
import { computed, ref, shallowRef, useTemplateRef, watch } from 'vue'
import { NAlert, NButton, NCheckbox, NDropdown, NEmpty, NIcon, NSpin, NSwitch, NTag, useDialog, useMessage } from 'naive-ui'
import { DotsVertical, Download, Plus, Upload } from '@vicons/tabler'
import type { UICustomizationManageScope } from '@/services/ui-customization/api'
import { requestUICustomizationRefresh } from '@/services/ui-customization/runtime'
import { downloadJSON } from '@/services/ui-customization/transfer'
import { normalizeUICustomizationPolicy } from '@/services/ui-customization/types'
import {
  createTextEffectTemplate, deleteTextEffectTemplate, importTextEffectTemplates, listTextEffectTemplates, reorderTextEffectTemplates, updateTextEffectTemplate,
} from './api'
import { mayRunTextEffectScript, TEXT_EFFECT_TEMPLATE_MAX, textEffectErrorText } from './manage'
import TextEffectTemplateEditor from './TextEffectTemplateEditor.vue'
import TextEffectTemplatePrompt from './TextEffectTemplatePrompt.vue'
import TextEffectTemplatePreview from './TextEffectTemplatePreview.vue'
import { buildTextEffectTemplateDocument, parseTextEffectTemplateFile, textEffectTemplateFileName } from './transfer'
import type { TextEffectTemplate, TextEffectTemplateKind } from './types'

const props = defineProps<{
  scope: UICustomizationManageScope
  /** Used in export file names, e.g. the world name. */
  exportName?: string
}>()
const message = useMessage()
const dialog = useDialog()

const templates = shallowRef<TextEffectTemplate[]>([])
const policy = shallowRef(normalizeUICustomizationPolicy())
const loading = ref(false)
const loadError = ref('')
const busy = ref('')
const selected = ref(new Set<string>())
const fileInput = useTemplateRef<HTMLInputElement>('fileInput')

const isWorld = computed(() => props.scope.type === 'world')
const scopeKey = computed(() => props.scope.type === 'world' ? props.scope.worldId : 'platform')
const owned = computed(() => templates.value.filter(({ scopeType }) => scopeType === props.scope.type))
const full = computed(() => owned.value.length >= TEXT_EFFECT_TEMPLATE_MAX)
const groups = computed(() => [
  { key: 'inline', label: '富文本文字', items: owned.value.filter(({ kind }) => kind === 'inline') },
  { key: 'stage', label: '演出特效文字', items: owned.value.filter(({ kind }) => kind === 'stage') },
  { key: 'platform', label: '平台提供', items: templates.value.filter(({ scopeType }) => scopeType !== props.scope.type) },
].filter(({ items }) => items.length))
const isOwned = (template: TextEffectTemplate) => template.scopeType === props.scope.type
const shown = (template: TextEffectTemplate) => {
  const runnable = mayRunTextEffectScript(template, props.scope, policy.value)
  return { ...template, js: runnable ? template.js : '', jsHash: runnable ? template.jsHash : '' }
}
// Stable objects keep running previews untouched while other rows change.
const previews = computed(() => new Map(templates.value.map((template) => [template.id, shown(template)])))

let sequence = 0
const load = async () => {
  const current = ++sequence
  loading.value = true
  loadError.value = ''
  try {
    const result = await listTextEffectTemplates(props.scope)
    if (current !== sequence) return
    templates.value = result.templates
    policy.value = result.policy
    selected.value = new Set([...selected.value].filter((id) => owned.value.some((template) => template.id === id)))
  } catch (cause) {
    if (current === sequence) loadError.value = textEffectErrorText(cause, '加载失败')
  } finally {
    if (current === sequence) loading.value = false
  }
}
watch(scopeKey, () => {
  templates.value = []
  selected.value = new Set()
  editorShow.value = false
  promptShow.value = false
  void load()
})
void load()

/** Runs one change at a time and drops the result when the scope changed meanwhile. */
const change = async (key: string, action: (scope: UICustomizationManageScope) => Promise<void>, fallback: string) => {
  if (busy.value) return
  const scope = scopeKey.value
  busy.value = key
  try {
    await action(props.scope)
    if (scope !== scopeKey.value) return
    requestUICustomizationRefresh()
    await load()
  } catch (cause) {
    if (scope === scopeKey.value) message.error(textEffectErrorText(cause, fallback))
  } finally {
    busy.value = ''
  }
}

// ---- editing ---------------------------------------------------------------
const editorShow = ref(false)
const promptShow = ref(false)
defineExpose({ hasOverlay: computed(() => editorShow.value || promptShow.value) })
const editing = shallowRef<TextEffectTemplate | null>(null)
const newKind = ref<TextEffectTemplateKind>('inline')
const openCreate = (kind: TextEffectTemplateKind) => {
  editing.value = null
  newKind.value = kind
  editorShow.value = true
}
const openEdit = (template: TextEffectTemplate) => {
  editing.value = template
  editorShow.value = true
}
const kindOptions = [{ key: 'inline', label: '富文本文字特效' }, { key: 'stage', label: '演出特效文字' }]

const toggle = (template: TextEffectTemplate, enabled: boolean) => change(template.id, async (scope) => {
  await updateTextEffectTemplate(scope, template.id, { enabled })
}, enabled ? '启用失败' : '停用失败')
const duplicate = (template: TextEffectTemplate) => change(template.id, async (scope) => {
  // A closed world policy rejects new scripts, so the copy keeps the styles only.
  const dropped = Boolean(template.js) && isWorld.value && !policy.value.allowWorldJs
  if (dropped && !template.css.trim()) throw new Error('平台未开放世界脚本，这个模板只有脚本，无法复制')
  await createTextEffectTemplate(scope, {
    kind: template.kind, name: isOwned(template) ? `${template.name.slice(0, 96)} 副本` : template.name, css: template.css, js: dropped ? '' : template.js, enabled: false,
  })
  message.success(dropped ? '已复制，默认停用；平台未开放世界脚本，副本不含 JavaScript' : '已复制，默认停用')
}, '复制失败')
const move = (template: TextEffectTemplate, delta: number) => change(template.id, async (scope) => {
  const siblings = owned.value.filter(({ kind }) => kind === template.kind)
  const other = siblings[siblings.indexOf(template) + delta]
  if (!other) return
  const ids = owned.value.map(({ id }) => id === template.id ? other.id : id === other.id ? template.id : id)
  await reorderTextEffectTemplates(scope, ids)
}, '调整顺序失败')
const remove = (template: TextEffectTemplate) => {
  dialog.warning({
    title: `删除「${template.name}」？`, content: '使用它的消息和演出会恢复为普通文字，正文不受影响。删除后无法恢复。', positiveText: '删除', negativeText: '取消',
    onPositiveClick: () => { void change(template.id, (scope) => deleteTextEffectTemplate(scope, template.id), '删除失败') },
  })
}

// ---- transfer --------------------------------------------------------------
const select = (id: string, checked: boolean) => {
  const next = new Set(selected.value)
  if (checked) next.add(id)
  else next.delete(id)
  selected.value = next
}
const exportTemplates = (list: TextEffectTemplate[], name: string) => {
  if (list.length) downloadJSON(buildTextEffectTemplateDocument(list), textEffectTemplateFileName(name))
}
const scopeName = computed(() => props.exportName || (isWorld.value ? 'world' : 'platform'))
const exportAll = () => {
  const list = selected.value.size ? owned.value.filter(({ id }) => selected.value.has(id)) : owned.value
  exportTemplates(list, list.length === 1 ? list[0].name : scopeName.value)
}
const importFile = async (event: Event) => {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  await change('import', async (scope) => {
    const created = await importTextEffectTemplates(scope, parseTextEffectTemplateFile(await file.text()))
    message.success(`已导入 ${created.length} 个模板，默认停用，检查后再启用`)
  }, '导入失败')
}

const moreOptions = (template: TextEffectTemplate, index: number, count: number) => isOwned(template) ? [
  { key: 'export', label: '导出' },
  { key: 'duplicate', label: '复制', disabled: full.value },
  { key: 'up', label: '上移', disabled: index === 0 },
  { key: 'down', label: '下移', disabled: index === count - 1 },
  { type: 'divider', key: 'divider' },
  { key: 'delete', label: '删除', props: { style: 'color: #dc2626' } },
] : [{ key: 'export', label: '导出' }]
const handleMore = (key: string, template: TextEffectTemplate) => {
  if (key === 'export') exportTemplates([template], template.name)
  else if (key === 'duplicate') void duplicate(template)
  else if (key === 'up') void move(template, -1)
  else if (key === 'down') void move(template, 1)
  else if (key === 'delete') remove(template)
}
</script>

<template>
  <div class="fxt-manager">
    <input ref="fileInput" type="file" accept=".json,application/json" hidden @change="importFile">
    <div class="fxt-manager__bar">
      <NDropdown v-if="isWorld" trigger="click" :options="kindOptions" :disabled="full" @select="openCreate">
        <NButton size="small" type="primary" :disabled="full"><template #icon><NIcon :component="Plus" /></template>新建</NButton>
      </NDropdown>
      <NButton v-else size="small" type="primary" :disabled="full" @click="openCreate('inline')"><template #icon><NIcon :component="Plus" /></template>新建</NButton>
      <NButton size="small" secondary :disabled="full" :loading="busy === 'import'" @click="fileInput?.click()"><template #icon><NIcon :component="Upload" /></template>导入</NButton>
      <NButton size="small" secondary :disabled="!owned.length" @click="exportAll"><template #icon><NIcon :component="Download" /></template>{{ selected.size ? `导出所选（${selected.size}）` : '导出全部' }}</NButton>
      <TextEffectTemplatePrompt :key="scopeKey" v-model:show="promptShow" :kind="isWorld ? undefined : 'inline'" :script-locked="isWorld && !policy.allowWorldJs" />
    </div>

    <NAlert v-if="isWorld && !policy.allowWorldCss" type="warning" :show-icon="false">平台已关闭世界样式，世界模板目前不会生效。</NAlert>
    <div v-if="loading && !templates.length" class="fxt-manager__state"><NSpin size="small" /></div>
    <NAlert v-else-if="loadError" type="error" :show-icon="false">{{ loadError }} <NButton size="tiny" secondary @click="load">重试</NButton></NAlert>
    <NEmpty v-else-if="!templates.length" size="small" class="fxt-manager__state" description="还没有文字特效，可以新建或导入" />

    <section v-for="group in groups" :key="group.key" class="fxt-manager__group" :aria-label="group.label">
      <h4 v-if="isWorld">{{ group.label }}</h4>
      <ul>
        <li v-for="(template, index) in group.items" :key="template.id" :class="{ 'is-off': !template.enabled }">
          <NCheckbox v-if="isOwned(template)" :checked="selected.has(template.id)" :aria-label="`选择 ${template.name}`" @update:checked="(checked: boolean) => select(template.id, checked)" />
          <TextEffectTemplatePreview class="fxt-manager__preview" :template="previews.get(template.id)!" />
          <div class="fxt-manager__name">
            <span :title="template.name">{{ template.name }}</span>
            <NTag v-if="template.js" size="tiny" :bordered="false" :title="previews.get(template.id)!.js ? '包含脚本' : '包含脚本，此处仅预览样式'">JS</NTag>
          </div>
          <div class="fxt-manager__actions">
            <template v-if="isOwned(template)">
              <NSwitch size="small" :value="template.enabled" :loading="busy === template.id" :aria-label="`启用 ${template.name}`" @update:value="(enabled: boolean) => toggle(template, enabled)" />
              <NButton size="small" quaternary @click="openEdit(template)">编辑</NButton>
            </template>
            <NButton v-else size="small" quaternary :disabled="full" :loading="busy === template.id" @click="duplicate(template)">复制到世界</NButton>
            <NDropdown trigger="click" :options="moreOptions(template, index, group.items.length)" @select="(key: string) => handleMore(key, template)">
              <NButton size="small" quaternary :aria-label="`${template.name} 的更多操作`"><template #icon><NIcon :component="DotsVertical" /></template></NButton>
            </NDropdown>
          </div>
        </li>
      </ul>
    </section>

    <TextEffectTemplateEditor v-model:show="editorShow" :scope="scope" :policy="policy" :kind="newKind" :template="editing" @saved="load" />
  </div>
</template>

<style scoped>
.fxt-manager { display: flex; flex-direction: column; gap: 12px; width: 100%; min-width: 0; }
.fxt-manager__bar { display: flex; flex-wrap: wrap; gap: 8px; }
.fxt-manager__state { display: flex; justify-content: center; padding: 24px 0; }
.fxt-manager__group h4 { margin: 0 0 4px; color: var(--sc-text-secondary, #64748b); font-size: 12px; font-weight: 500; }
.fxt-manager__group ul { margin: 0; padding: 0; list-style: none; }
.fxt-manager__group li { display: flex; align-items: center; gap: 12px; padding: 8px 2px; border-bottom: 1px solid var(--sc-border-mute, #8883); }
.fxt-manager__group li:last-child { border-bottom: 0; }
.fxt-manager__preview { flex: none; width: 144px; height: 48px; border-radius: 6px; font-size: 18px; }
.fxt-manager__preview:first-child { margin-left: 28px; }
.fxt-manager__preview.is-inline { background: var(--sc-bg-elevated, #8881); }
.fxt-manager__preview :deep(.performance-effect-preview__message) { font-size: inherit; }
.fxt-manager__name { flex: 1; display: flex; align-items: center; gap: 6px; min-width: 0; }
.fxt-manager__name > span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.fxt-manager__actions { flex: none; display: flex; align-items: center; gap: 4px; }
.is-off :is(.fxt-manager__preview, .fxt-manager__name) { opacity: .55; }
@media (max-width: 560px) {
  .fxt-manager__group li { flex-wrap: wrap; gap: 6px 10px; }
  .fxt-manager__preview:first-child { margin-left: 0; }
  .fxt-manager__preview { width: 104px; height: 40px; font-size: 15px; }
  .fxt-manager__name { flex-basis: calc(100% - 150px); }
  .fxt-manager__actions { margin-left: auto; }
}
</style>
