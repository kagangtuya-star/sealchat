<script setup lang="ts">
import { computed, ref, shallowRef } from 'vue'
import { NButton, NDropdown, NEmpty, NIcon, NInput, NInputNumber, NSelect, NSwitch, useDialog, useMessage } from 'naive-ui'
import { ArrowDown, ArrowUp, Bolt, Copy, GripVertical, PlayerPlay, Plus, Trash } from '@vicons/tabler'
import { nanoid } from 'nanoid'
import TheaterSequenceEditor from '@/views/theater/sequences/TheaterSequenceEditor.vue'
import { createDefaultTheaterSequence, type TheaterSequence } from '@/views/theater/sequences/theater-sequence-types'
import { cloneStageData } from '@/views/theater/stage/stage-editing'
import { STAGE_SEQUENCE_MAX_STEPS } from '@/views/theater/shared/stage-actions'
import { actionOf, choiceOf, effectTargets, isLayer, labels, layers, sequenceIssue, type Catalog, type Choice, type StepKind, type WorldSequence, type WorldStep } from './composition'
import type { WorldPresentationConfig } from './world-presentation-config'
import { canTriggerSequence, type WorldPresentationLiveControl } from './world-presentation-runtime'

const props = defineProps<{ config: WorldPresentationConfig; catalog: Catalog; canEdit: boolean; live?: WorldPresentationLiveControl }>()
const emit = defineEmits<{ change: [items: WorldSequence[]]; preview: [item: WorldSequence] }>()
const dialog = useDialog()
const message = useMessage()
const search = ref('')
const show = ref(false)
const editing = shallowRef<TheaterSequence | null>(null)
const steps = ref<WorldStep[]>([])
const allow = ref(false)
const drag = ref(-1)
type EditorKind = StepKind | 'textEffect'
const kinds: EditorKind[] = ['template', ...layers, 'effect', 'textEffect', 'wait']
const editorLabels = { ...labels, textEffect: '特效文字' }
const actions = kinds.map(key => ({ key, label: editorLabels[key] }))
const effects = computed(() => effectTargets(props.config.effects))
// Without a target ID the editor cannot infer the category from the saved action.
const pendingText = ref(new Set<string>())
function editorKind(step: WorldStep, c: Choice): EditorKind {
  if (c.kind !== 'effect') return c.kind
  const text = c.targetId ? effects.value.some(e => e.value === c.targetId && e.text) : pendingText.value.has(step.id)
  return text ? 'textEffect' : 'effect'
}
// The editor clips its contents. Anchor popups to the viewport (or fullscreen root).
const picker = { to: true, menuProps: { class: 'wp-composition-picker' } }
const dropdown = {
  to: true, placement: 'bottom-end' as const, trigger: 'click' as const, scrollable: true,
  menuProps: () => picker.menuProps,
}
const timings = [{ value: 'after', label: '立即执行' }, { value: 'delay', label: '延迟执行' }, { value: 'sync', label: '与上步同时' }]
const list = computed(() => props.config.sequences.filter(s => s.name.toLowerCase().includes(search.value.trim().toLowerCase())))
const rows = computed(() => steps.value.map(step => ({ step, c: choiceOf(step) })))
const missing = computed(() => rows.value.findIndex(({ c }) => c && (c.mode === 'set' || c.mode === 'stop') && !c.targetId))
const issue = computed(() => missing.value >= 0 ? `请为第 ${missing.value + 1} 步选择目标` :
  editing.value && steps.value.length ? sequenceIssue({ ...editing.value, enabled: true, steps: steps.value }, props.config, props.catalog) : '')
const full = computed(() => steps.value.length >= STAGE_SEQUENCE_MAX_STEPS)
const changesScene = computed(() => editing.value && !canTriggerSequence({ ...editing.value, steps: steps.value, allowLiveChanges: false }))
function open(item: WorldSequence = createDefaultTheaterSequence()) {
  if (!props.canEdit) return
  editing.value = { ...item, steps: [] }
  pendingText.value.clear()
  steps.value = cloneStageData(item.steps)
  allow.value = !!item.allowLiveChanges
  show.value = true
}
function commit(item: WorldSequence) {
  const all = props.config.sequences
  emit('change', all.some(s => s.id === item.id) ? all.map(s => s.id === item.id ? item : s) : [...all, item])
}
function assembled(sequence: TheaterSequence, chosen = steps.value): WorldSequence {
  return { ...sequence, steps: cloneStageData(chosen), allowLiveChanges: allow.value }
}
function remove(s: WorldSequence) {
  dialog.warning({ title: '删除序列', content: `删除「${s.name}」？`, positiveText: '删除', negativeText: '取消',
    onPositiveClick: () => emit('change', props.config.sequences.filter(item => item.id !== s.id)) })
}
function targets(k: EditorKind) {
  if (k === 'template') return (props.config.templates || []).map(t => ({ label: t.name, value: t.id, disabled: !t.enabled }))
  if (k === 'effect' || k === 'textEffect') return effects.value.filter(e => e.text === (k === 'textEffect'))
  return isLayer(k) ? props.catalog[k].map(p => ({ label: p.name, value: p.id, disabled: false })) : []
}
function modes(k: StepKind) {
  if (k === 'template') return [{ label: '应用', value: 'set' }, { label: '移除模板', value: 'default' }]
  if (k === 'effect') return [{ label: '播放', value: 'set' }, { label: '停止', value: 'stop' }]
  return [{ label: k === 'board' ? '展示' : '切换', value: 'set' }, { label: k === 'board' ? '收起' : '关闭', value: 'off' }, { label: '恢复默认', value: 'default' }]
}
function make(kind: EditorKind, id = nanoid()): WorldStep {
  const choice: Choice = { kind: kind === 'textEffect' ? 'effect' : kind, mode: kind === 'wait' ? 'wait' : 'set',
    targetId: targets(kind).find(p => !p.disabled)?.value || '', transitionMs: 0 }
  if (kind === 'textEffect' && !choice.targetId) pendingText.value.add(id)
  else pendingText.value.delete(id)
  return { id, sceneId: null, action: actionOf(choice), timing: kind === 'wait' ? { mode: 'delay', delayMs: 1000 } : { mode: 'after' } }
}
function duplicate(step: WorldStep, i: number) {
  const id = nanoid()
  if (pendingText.value.has(step.id)) pendingText.value.add(id)
  steps.value.splice(i + 1, 0, { ...cloneStageData(step), id })
}
function add(key: string | number, at = steps.value.length) {
  const kind = kinds.find(k => k === key)
  if (kind && !full.value) steps.value.splice(at, 0, make(kind))
}
function move(from: number, to: number) {
  if (from < 0 || to < 0 || from >= steps.value.length || to >= steps.value.length) return
  steps.value.splice(to, 0, ...steps.value.splice(from, 1))
  drag.value = -1
}
function change(step: WorldStep, patch: Partial<Choice>) {
  const prev = choiceOf(step)
  if (!prev) return
  const next = { ...prev, ...patch }
  if (next.mode !== 'set' && next.mode !== 'stop') next.targetId = ''
  else if (!next.targetId) next.targetId = targets(editorKind(step, next)).find(p => !p.disabled)?.value || ''
  step.action = actionOf(next)
}
function extra(key: string | number, sequence: TheaterSequence, step: WorldStep, i: number) {
  if (key === 'test') test(sequence, i)
  else if (key === 'fade') change(step, { transitionMs: choiceOf(step)?.transitionMs ? 0 : 300 })
  else add(key, i + 1)
}
function test(sequence: TheaterSequence, i = 0, single = false) {
  const item = assembled(sequence, steps.value.slice(i, single ? i + 1 : undefined))
  const problem = sequenceIssue({ ...item, enabled: true }, props.config, props.catalog)
  if (problem) { message.warning(problem); return }
  if (single) { item.loopCount = 1; item.steps[0].timing = { mode: 'after' } }
  emit('preview', item)
}
function playSaved(id: string) {
  const config = props.live?.config
  const saved = config?.sequences.find(s => s.id === id)
  return !!config && !!saved && !sequenceIssue(saved, config, props.catalog)
}
defineExpose({ openSequence(id: string) { const item = props.config.sequences.find(s => s.id === id); if (item) open(item) } })
</script>

<template>
  <div class="sequences">
    <div class="tools">
      <NInput size="small" v-model:value="search" placeholder="搜索序列" clearable />
      <NButton type="primary" size="small" :disabled="!canEdit || config.sequences.length >= 64" @click="open()">
        <template #icon><NIcon :component="Plus" /></template>新建序列
      </NButton>
    </div>
    <NEmpty v-if="!list.length" description="暂无匹配的序列" />
    <div v-for="s in list" :key="s.id" class="item">
      <NSwitch size="small" :value="s.enabled" :disabled="!canEdit" @update:value="commit({ ...s, enabled: $event })" />
      <button class="name" :disabled="!canEdit" @click="open(s)">
        <strong>{{ s.name }}</strong>
        <small>{{ s.steps.length }} 步 × {{ s.loopCount }} · {{ sequenceIssue(s, config, catalog) || s.triggers.flatMap(t => t.type === 'message' ? t.keywords : []).join(' / ') || '手动执行' }}</small>
      </button>
      <NButton quaternary size="small" title="本地预览" :disabled="!!sequenceIssue(s, config, catalog)" @click="emit('preview', s)"><NIcon :component="PlayerPlay" /></NButton>
      <NButton v-if="live" quaternary size="small" :title="`在${live.scope === 'world' ? '整个世界' : '当前频道'}执行已保存的序列`" :disabled="!playSaved(s.id)" @click="live.play('sequence', s.id)"><NIcon :component="Bolt" /></NButton>
      <NButton quaternary size="small" title="删除序列" :disabled="!canEdit" @click="remove(s)"><NIcon :component="Trash" /></NButton>
    </div>
    <TheaterSequenceEditor v-model:show="show" :sequence="editing" :scenes="[]" :persistent-objects="{}" active-scene-id=""
      :world-effects="config.effects" :click-target-options="[]" :save-disabled="missing >= 0" @save="commit(assembled($event))">
      <template #steps="{ sequence }">
        <div class="timeline">
          <div class="tools">
            <strong>执行步骤 · {{ steps.length }}</strong>
            <label v-if="changesScene"><NSwitch v-model:value="allow" size="small" />允许关键词触发此序列</label>
            <NButton size="small" :disabled="!steps.length || !!issue" @click="test(sequence)">本地预览</NButton>
            <NDropdown v-bind="dropdown" :options="actions" @select="key => add(key)">
              <NButton size="small" type="primary" :disabled="full"><template #icon><NIcon :component="Plus" /></template>添加步骤</NButton>
            </NDropdown>
          </div>
          <small v-if="issue" role="alert">{{ issue }}</small>
          <small v-else-if="sequence.enabled && sequence.triggers.some(t => t.type === 'message' && t.keywords.length) && steps.length">
            {{ changesScene && !allow ? '未授权关键词触发，仅可手动执行。' : '可由消息关键词触发。' }}
          </small>
          <div v-for="({step, c}, i) in rows" :key="step.id" class="step" :class="{ sync: step.timing.mode === 'sync', muted: step.disabled }"
            @dragover.prevent @drop.prevent="move(drag, i)">
            <span draggable="true" class="grip" @dragstart="drag = i" @dragend="drag = -1"><NIcon :component="GripVertical" />{{ i+1 }}</span>
            <template v-if="c">
              <NSelect size="small" v-bind="picker" :options="actions.map(a => ({ label:a.label, value:a.key }))" :value="editorKind(step, c)"
                @update:value="steps[i] = { ...make($event, step.id), disabled: step.disabled, ...($event !== 'wait' ? { timing: step.timing } : {}) }" />
              <NSelect v-if="c.kind !== 'wait'" size="small" v-bind="picker" :value="c.mode" :options="modes(c.kind)" @update:value="change(step, { mode: $event })" />
              <NSelect v-if="c.mode === 'set' || c.mode === 'stop'" class="target" filterable size="small" v-bind="picker" :value="c.targetId || null"
                :options="targets(editorKind(step, c))" :placeholder="`选择${editorLabels[editorKind(step, c)]}`" @update:value="change(step, { targetId: $event })" />
              <span v-else class="target" />
              <NInputNumber v-if="isLayer(c.kind) && c.transitionMs > 0" size="small" :value="c.transitionMs" :min="0" :max="5000" :step="100"
                :precision="0" title="淡入时长（毫秒）" @update:value="change(step, { transitionMs: $event ?? 0 })"><template #suffix>ms</template></NInputNumber>
              <NSelect v-if="c.kind !== 'wait'" size="small" v-bind="picker" :options="timings" :value="step.timing.mode"
                @update:value="step.timing = $event === 'delay' ? { mode: 'delay', delayMs: 1000 } : { mode: $event }" />
              <NInputNumber v-if="step.timing.mode === 'delay'" size="small" :value="step.timing.delayMs / 1000" :min="0" :max="60" :step=".1" :precision="3"
                @update:value="step.timing = { mode: 'delay', delayMs: Math.round(($event ?? 0) * 1000) }"><template #suffix>秒</template></NInputNumber>
            </template>
            <span v-else class="target">小剧场专属 · {{ step.action.type }}</span>
            <div class="actions">
              <NSwitch size="small" :value="!step.disabled" aria-label="启用步骤" @update:value="step.disabled = !$event" />
              <NButton quaternary size="tiny" title="预览此步" :disabled="!c || step.disabled || c.kind === 'wait'" @click="test(sequence, i, true)"><NIcon :component="PlayerPlay" /></NButton>
              <NButton quaternary size="tiny" title="上移" :disabled="!i" @click="move(i,i-1)"><NIcon :component="ArrowUp" /></NButton>
              <NButton quaternary size="tiny" title="下移" :disabled="i === steps.length-1" @click="move(i,i+1)"><NIcon :component="ArrowDown" /></NButton>
              <NButton quaternary size="tiny" title="复制" :disabled="full" @click="duplicate(step, i)"><NIcon :component="Copy" /></NButton>
              <NDropdown v-bind="dropdown" :options="[{ key:'test', label:'从此步开始预览' }, ...(c && isLayer(c.kind) && c.mode !== 'off' ? [{ key:'fade', label:c.transitionMs ? '取消淡入' : '设置淡入' }] : []),
                ...actions.map(a => ({ ...a, label:`插入${a.label}`, disabled: full }))]"
                @select="key => extra(key,sequence,step,i)">
                <NButton quaternary size="tiny" title="插入步骤及更多操作"><NIcon :component="Plus" /></NButton>
              </NDropdown>
              <NButton quaternary size="tiny" title="删除步骤" @click="steps.splice(i,1)"><NIcon :component="Trash" /></NButton>
            </div>
          </div>
        </div>
      </template>
    </TheaterSequenceEditor>
  </div>
</template>

<style scoped>
:global(.n-dropdown-menu.wp-composition-picker) { max-height: max(96px, calc(50dvh - 32px)); }
.sequences { padding:14px 18px; overflow:auto; flex:1; }
.tools,.item,.actions,.step,label,.grip { display:flex; align-items:center; gap:8px; }
.tools { margin-bottom:12px; flex-wrap:wrap; }
.tools strong { margin-right:auto; }
.tools .n-input { flex:1; }
.item { padding:12px 0; border-top:1px solid var(--sc-border-mute); }
.name { min-width:0; flex:1; text-align:left; display:grid; border:0; background:none; color:inherit; gap:4px; cursor:pointer; }
.name>* { overflow:hidden; white-space:nowrap; text-overflow:ellipsis; }
.name small { color:var(--sc-text-secondary); font-size:12px; }
.timeline { flex:none; font-size:13px; }
.step { border-top:1px solid var(--sc-border-mute); padding:9px 0; flex-wrap:wrap; gap:6px; }
.grip { cursor:grab; gap:2px; width:38px; }
.step.sync { margin-left:18px; border-left:2px solid var(--primary-color); padding-left:5px; }
.step.muted { opacity:.6; }
.step .n-select,.step .n-input-number { width:116px; }
.step .target { flex:1 1 150px; min-width:0; }
.actions { gap:2px; margin-left:auto; }
.actions .n-button { width:26px; font-size:15px; }
[role=alert] { color:var(--error-color,#d03050); }
@media(max-width:640px) { .step .target { flex-basis:100%; } .sequences { padding:10px; } }
</style>
