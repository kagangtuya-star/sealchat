<script lang="ts">
import type { StageAtomicAction } from '../shared/stage-types'

export const stageSequenceActionTypeOptions: Array<{ label: string, value: StageAtomicAction['type'] }> = [
  { label: '发送消息', value: 'chat.send' },
  { label: '随机表', value: 'chat.random-table' },
  { label: '插入输入框', value: 'chat.insert' },
  { label: '切换场景', value: 'scene.apply' },
  { label: '播放特效', value: 'effect.play' },
  { label: '线索', value: 'clue.execute' },
  { label: '切换组件显隐', value: 'object.toggle' },
]
</script>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { NButton, NIcon, NInput, NInputNumber, NSwitch, useMessage } from 'naive-ui'
import { Copy, GripVertical, PlayerPlay, PlayerTrackNext, PlayerStop, Trash } from '@vicons/tabler'
import NSelect from '@/components/NSelect.vue'
import {
  createStageAtomicActionDescriptor,
  createStageSequenceStep,
  STAGE_SEQUENCE_MAX_STEPS,
} from '../shared/stage-actions'
import {
  isStageActionTarget,
  type StageAtomicActionDescriptor,
  type StageObject,
  type StageScene,
  type StageSequenceStep,
} from '../shared/stage-types'
import { stageActionSchema, type ChatClueOptionsReadResult } from '../bridge/theater-bridge-protocol'
import { isTheaterEffectObject, theaterEffectConfigFromObject } from '../effects/theater-effect-types'
import { TheaterEffectRuntime, type TheaterEffectPlayback } from '../effects/theater-effect-runtime'
import { createTextImageResolver } from '@/features/text-effect/text-effect-media'
import { useTextEffectSource } from '@/features/text-effect/text-effect-layer'
import { cloneStageData } from './stage-editing'
import { runStageActionSequence, STAGE_ACTION_CANCELLED } from './theater-action-sequence-runtime'

// Steps are edited in place, matching the existing auto-saving action editor contract.
const props = withDefaults(defineProps<{
  steps: StageSequenceStep[]
  draftMode?: boolean
  worldId?: string
  loops?: number
  scenes: StageScene[]
  persistentObjects: Record<string, StageObject>
  activeSceneId: string
  worldEffects?: StageObject[]
  readClueOptions?: () => Promise<ChatClueOptionsReadResult>
  emptyText?: string
}>(), {
  emptyText: '暂无动作。添加后按顺序触发。',
})

const emit = defineEmits<{
  editRandomTable: [stepId: string]
  editClue: [stepId: string]
}>()

const actionTypeLabel = (type: StageAtomicAction['type']) => (
  type === 'object.trigger' ? '触发组件点击动作' : stageSequenceActionTypeOptions.find((option) => option.value === type)?.label || type
)
const isObjectTargetAction = (action: StageAtomicActionDescriptor): action is Extract<StageAtomicActionDescriptor, { type: 'object.toggle' | 'object.trigger' }> => (
  action.type === 'object.toggle' || action.type === 'object.trigger'
)
const timingOptions = [
  { label: '依次', value: 'after' },
  { label: '固定时延', value: 'delay' },
  { label: '同步', value: 'sync' },
]
const openSelectKey = ref('')
let openingSelectKey = ''
const sequenceSelectKey = (kind: string, stepId: string) => `${stepId}:${kind}`
const isSequenceSelectOpen = (kind: string, stepId: string) => openSelectKey.value === sequenceSelectKey(kind, stepId)
const updateSelectShow = (kind: string, step: StageSequenceStep, show: boolean) => {
  const key = sequenceSelectKey(kind, step.id)
  if (!show) {
    if (openingSelectKey !== key && openSelectKey.value === key) openSelectKey.value = ''
    return
  }
  openSelectKey.value = key
  openingSelectKey = key
  queueMicrotask(() => {
    if (openingSelectKey === key) openingSelectKey = ''
  })
}
const sequenceSelectMenuProps = {
  class: 'theater-sequence-select-menu',
}
const sceneOptions = computed(() => props.scenes.map((scene) => ({ label: scene.name, value: scene.id })))
const objectOptions = (sceneId: string | null) => {
  if (!sceneId) {
    return Object.values(props.persistentObjects)
      .filter((object) => object.type !== 'group')
      .map((object) => ({ label: `${object.name} · 跨场景`, value: object.id }))
  }
  const scene = props.scenes.find((item) => item.id === sceneId)
  return scene
    ? Object.values(scene.state.sceneObjects)
      .filter((object) => object.type !== 'group')
      .map((object) => ({ label: object.name, value: object.id }))
    : []
}

const isTriggerableObject = (object: StageObject) => (
  object.visible
  && object.interactive
  && isStageActionTarget(object.type)
  && object.actions.some((action) => stageActionSchema.safeParse(action).success)
)

const triggerObjectOptions = (sceneId: string | null) => {
  if (!sceneId) {
    return Object.values(props.persistentObjects)
      .filter(isTriggerableObject)
      .map((object) => ({ label: `${object.name} · 跨场景`, value: object.id }))
  }
  const scene = props.scenes.find((item) => item.id === sceneId)
  return scene
    ? Object.values(scene.state.sceneObjects)
      .filter(isTriggerableObject)
      .map((object) => ({ label: object.name, value: object.id }))
    : []
}

const objectTargetOptions = (type: StageAtomicAction['type'], sceneId: string | null) => (
  type === 'object.trigger' ? triggerObjectOptions(sceneId) : objectOptions(sceneId)
)

const message = useMessage()
const textSteps = ref(new Set<string>())
const targets = (sceneId: string | null) => props.worldEffects ?? Object.values(sceneId
  ? props.scenes.find(scene => scene.id === sceneId)?.state.sceneObjects ?? {}
  : props.persistentObjects)
const targetOf = (step: StageSequenceStep) => {
  const action = step.action
  return action.type === 'effect.play' ? targets(step.sceneId).find(o => isTheaterEffectObject(o) && o.id === action.payload.effectId) : undefined
}
const isText = (step: StageSequenceStep) => {
  const target = targetOf(step)
  return target ? theaterEffectConfigFromObject(target).kind === 'text' : textSteps.value.has(step.id)
}
const effectOptions = (sceneId: string | null, text = false) => targets(sceneId)
  .filter(isTheaterEffectObject)
  .filter(o => (theaterEffectConfigFromObject(o).kind === 'text') === text)
  .map(o => ({ label: `${o.name}${!sceneId && !props.worldEffects ? ' · 跨场景' : ''}${o.visible ? '' : ' · 已停用'}`, value: o.id, disabled: !o.visible }))
const invalid = computed(() => props.steps.some(step => step.action.type === 'effect.play' &&
  (!step.action.payload.effectId || (!step.disabled && !targetOf(step)?.visible))))
const copyStep = (step: StageSequenceStep, index: number) => {
  if (props.steps.length >= STAGE_SEQUENCE_MAX_STEPS) return
  const copy = cloneStageData(step)
  copy.id = createStageSequenceStep('').id
  if (isText(step)) textSteps.value.add(copy.id)
  props.steps.splice(index + 1, 0, copy)
}
const preview = new TheaterEffectRuntime({ getObjects: () => [] })
const previews = ref<TheaterEffectPlayback[]>([])
preview.subscribe(list => { previews.value = list })
useTextEffectSource(previews, () => ({ scope: 'local', worldId: props.worldId, resolveImage: createTextImageResolver(props.worldId ?? '') }))
const running = ref(false)
let task: AbortController | undefined
const cancel = () => { task?.abort(); running.value = false; preview.stopAll() }
const previewSteps = async (index: number, rest: boolean) => {
  cancel()
  const current = task = new AbortController()
  running.value = true
  const steps = cloneStageData(props.steps.slice(index, rest ? undefined : index + 1))
  try {
    for (let i = 0; i < (rest ? props.loops || 1 : 1); i++) {
      const result = await runStageActionSequence(steps, async step => {
        if (current.signal.aborted) return STAGE_ACTION_CANCELLED
        if (step.action.type !== 'effect.play' || !isText(step)) return
        const target = targetOf(step)
        if (!target?.visible) { message.warning('特效目标不可用'); return STAGE_ACTION_CANCELLED }
        if (step.action.payload.stop) preview.stop(target.id)
        else preview.preview(target)
      }, current.signal)
      if (result === STAGE_ACTION_CANCELLED) break
    }
  } finally {
    if (current === task) running.value = false
  }
}

const targetSceneOptions = (type: StageAtomicAction['type'], text: boolean) => {
  const persistentOptions = type === 'effect.play' ? effectOptions(null, text) : objectTargetOptions(type, null)
  return persistentOptions.length
    ? [...sceneOptions.value, { label: '跨场景', value: '' }]
    : sceneOptions.value
}

const objectSceneId = (objectId: string) => {
  if (props.worldEffects) return null
  if (props.persistentObjects[objectId]) return null
  return props.scenes.find((scene) => Boolean(scene.state.sceneObjects[objectId]))?.id || null
}

const addStep = async (type: StageAtomicAction['type'], text = false) => {
  if (props.worldEffects && type !== 'effect.play') return
  const steps = props.steps
  if (steps.length >= STAGE_SEQUENCE_MAX_STEPS) return
  const sceneId = props.activeSceneId || props.scenes[0]?.id || ''
  const localTargetId = type === 'effect.play' ? effectOptions(sceneId, text).find(o => !o.disabled)?.value || '' : objectTargetOptions(type, sceneId)[0]?.value || ''
  const persistentTargetId = type === 'effect.play' ? effectOptions(null, text).find(o => !o.disabled)?.value || '' : objectTargetOptions(type, null)[0]?.value || ''
  const targetId = localTargetId || persistentTargetId
  const action = createStageAtomicActionDescriptor(type, sceneId, targetId)
  if (isObjectTargetAction(action) && !targetId) return
  if (type === 'effect.play' && !targetId && !props.draftMode) {
    message.warning(text ? '当前场景没有可用的特效文字' : '当前场景没有可用的普通特效')
    return
  }
  if (type === 'clue.execute' && !props.readClueOptions) return
  const step = createStageSequenceStep(sceneId, targetId)
  step.action = action
  if (text) textSteps.value.add(step.id)
  if (type === 'scene.apply') step.sceneId = sceneId || null
  else if (type === 'effect.play' || isObjectTargetAction(action)) step.sceneId = targetId ? objectSceneId(targetId) : sceneId || null
  else step.sceneId = null
  if (type === 'clue.execute' && props.readClueOptions) {
    let result: ChatClueOptionsReadResult
    try {
      result = await props.readClueOptions()
    } catch {
      return
    }
    if (props.steps !== steps) return
    if (steps.length >= STAGE_SEQUENCE_MAX_STEPS) return
    if (!result.ok || !result.clues.length) return
    step.action = createStageAtomicActionDescriptor(type, sceneId, result.clues[0].id)
  }
  steps.push(step)
  if (type === 'chat.random-table') emit('editRandomTable', step.id)
}

const removeStep = (stepId: string) => {
  const index = props.steps.findIndex((step) => step.id === stepId)
  if (index >= 0) props.steps.splice(index, 1)
}

const updateStepScene = (step: StageSequenceStep, sceneId: string) => {
  if (step.action.type === 'scene.apply') {
    step.sceneId = sceneId || null
    step.action.payload.sceneId = sceneId
    openSelectKey.value = ''
    return
  }
  if (!isObjectTargetAction(step.action) && step.action.type !== 'effect.play') {
    step.sceneId = null
    openSelectKey.value = ''
    return
  }
  const targetSceneId = sceneId || null
  const options = step.action.type === 'effect.play' ? effectOptions(targetSceneId, isText(step)).filter(o => !o.disabled) : objectTargetOptions(step.action.type, targetSceneId)
  if (!options.length) {
    message.warning('该范围没有可用目标')
    openSelectKey.value = ''
    return
  }
  step.sceneId = targetSceneId
  if (isObjectTargetAction(step.action)) {
    const objectId = step.action.payload.objectId
    if (!options.some((option) => option.value === objectId)) {
      step.action.payload.objectId = options[0].value
    }
  } else {
    const effectId = step.action.payload.effectId
    if (!options.some((option) => option.value === effectId)) step.action.payload.effectId = options[0].value
  }
  openSelectKey.value = ''
}

const updateTiming = (step: StageSequenceStep, mode: 'after' | 'delay' | 'sync') => {
  step.timing = mode === 'delay' ? { mode, delayMs: 500 } : { mode }
  openSelectKey.value = ''
}

const updateStepObject = (step: StageSequenceStep, objectId: string) => {
  if (!isObjectTargetAction(step.action)) return
  step.action.payload.objectId = objectId
  step.sceneId = objectSceneId(objectId)
  openSelectKey.value = ''
}

const updateStepEffect = (step: StageSequenceStep, effectId: string) => {
  if (step.action.type !== 'effect.play') return
  step.action.payload.effectId = effectId
  step.sceneId = objectSceneId(effectId)
  openSelectKey.value = ''
}

const rowElements = new Map<string, HTMLElement>()
const draggingId = ref('')
const dropIndex = ref(-1)
let dragFrame = 0
let pendingY = 0

const setRowElement = (stepId: string, element: Element | null) => {
  if (element instanceof HTMLElement) rowElements.set(stepId, element)
  else rowElements.delete(stepId)
}

const updateDropIndex = () => {
  dragFrame = 0
  const rows = props.steps
    .map((step) => rowElements.get(step.id))
    .filter((element): element is HTMLElement => Boolean(element))
  let index = rows.length
  for (let current = 0; current < rows.length; current += 1) {
    const rect = rows[current].getBoundingClientRect()
    if (pendingY < rect.top + rect.height / 2) {
      index = current
      break
    }
  }
  dropIndex.value = index
}

const handlePointerMove = (event: PointerEvent) => {
  pendingY = event.clientY
  if (!dragFrame) dragFrame = requestAnimationFrame(updateDropIndex)
}

const stopDragging = () => {
  window.removeEventListener('pointermove', handlePointerMove)
  window.removeEventListener('pointerup', stopDragging)
  window.removeEventListener('pointercancel', stopDragging)
  if (dragFrame) cancelAnimationFrame(dragFrame)
  dragFrame = 0
  const steps = props.steps
  const sourceId = draggingId.value
  const targetIndex = dropIndex.value
  draggingId.value = ''
  dropIndex.value = -1
  if (!sourceId || targetIndex < 0) return
  const sourceIndex = steps.findIndex((step) => step.id === sourceId)
  if (sourceIndex < 0) return
  const [step] = steps.splice(sourceIndex, 1)
  const adjusted = targetIndex > sourceIndex ? targetIndex - 1 : targetIndex
  steps.splice(Math.max(0, Math.min(adjusted, steps.length)), 0, step)
}

const startDragging = (stepId: string, event: PointerEvent) => {
  if (event.button !== 0) return
  event.preventDefault()
  draggingId.value = stepId
  pendingY = event.clientY
  updateDropIndex()
  window.addEventListener('pointermove', handlePointerMove)
  window.addEventListener('pointerup', stopDragging, { once: true })
  window.addEventListener('pointercancel', stopDragging, { once: true })
}

const moveStep = (stepId: string, offset: number) => {
  const index = props.steps.findIndex((step) => step.id === stepId)
  const target = index + offset
  if (index < 0 || target < 0 || target >= props.steps.length) return
  const [step] = props.steps.splice(index, 1)
  props.steps.splice(target, 0, step)
}

onBeforeUnmount(() => {
  cancel()
  preview.dispose()
  window.removeEventListener('pointermove', handlePointerMove)
  window.removeEventListener('pointerup', stopDragging)
  window.removeEventListener('pointercancel', stopDragging)
  if (dragFrame) cancelAnimationFrame(dragFrame)
})

defineExpose({ addStep, invalid })
</script>

<template>
  <div class="theater-sequence-grid theater-sequence-grid--heading">
    <span></span><span>操作内容 / 组件</span><span>动作类型</span><span>{{ worldEffects ? '范围' : '目标场景' }}</span><span>时延</span><span></span>
  </div>
  <div class="theater-sequence-editor__rows">
    <div
      v-for="(step, index) in steps"
      :key="step.id"
      :ref="element => setRowElement(step.id, element as Element | null)"
      class="theater-sequence-grid theater-sequence-row"
      :class="{
        'is-dragging': draggingId === step.id,
        'is-drop-before': draggingId && dropIndex === index,
        'is-drop-after': draggingId && dropIndex === steps.length && index === steps.length - 1,
      }"
    >
      <button
        type="button"
        class="theater-sequence-row__handle"
        aria-label="拖动排序"
        @pointerdown="startDragging(step.id, $event)"
        @keydown.alt.up.prevent="moveStep(step.id, -1)"
        @keydown.alt.down.prevent="moveStep(step.id, 1)"
      ><n-icon><GripVertical /></n-icon></button>

      <span v-if="worldEffects && (step.action.type !== 'effect.play' || step.sceneId)" class="theater-sequence-row__operation">需要小剧场</span>
      <n-input
        v-else-if="step.action.type === 'chat.send' || step.action.type === 'chat.insert'"
        v-model:value="step.action.payload.content"
        :type="step.action.type === 'chat.send' ? 'textarea' : 'text'"
        :autosize="step.action.type === 'chat.send' ? { minRows: 2, maxRows: 6 } : false"
        maxlength="10000"
        placeholder="输入文本"
      />
      <n-button v-else-if="step.action.type === 'chat.random-table'" secondary @click="emit('editRandomTable', step.id)">
        编辑随机表 · {{ step.action.payload.name }} · {{ step.action.payload.formula }} · {{ step.action.payload.entries.length }} 项
      </n-button>
      <n-select
        v-else-if="isObjectTargetAction(step.action)"
        :value="step.action.payload.objectId"
        :show="isSequenceSelectOpen('object', step.id)"
        :options="objectTargetOptions(step.action.type, step.sceneId)"
        filterable
        :menu-props="sequenceSelectMenuProps"
        placeholder="选择已配置点击动作的可交互组件"
        @update:show="updateSelectShow('object', step, $event)"
        @update:value="updateStepObject(step, $event)"
      />
      <n-select
        v-else-if="step.action.type === 'effect.play'"
        :value="step.action.payload.effectId"
        :show="isSequenceSelectOpen('effect', step.id)"
        :options="effectOptions(step.sceneId, isText(step))"
        filterable
        :menu-props="sequenceSelectMenuProps"
        :placeholder="isText(step) ? '选择特效文字' : '选择特效'"
        @update:show="updateSelectShow('effect', step, $event)"
        @update:value="updateStepEffect(step, $event)"
      />
      <n-button v-else-if="step.action.type === 'clue.execute'" secondary @click="emit('editClue', step.id)">
        编辑线索 · {{ step.action.payload.entries.length }} 条
      </n-button>
      <span v-else class="theater-sequence-row__operation">切换至所选场景</span>

      <div class="theater-sequence-row__type">
        {{ isText(step) ? '特效文字' : actionTypeLabel(step.action.type) }}
        <template v-if="step.action.type === 'effect.play'">
          <n-switch v-model:value="step.action.payload.stop" size="small"><template #checked>停止</template><template #unchecked>播放</template></n-switch>
          <small v-if="!targetOf(step)?.visible">目标已删除、停用或不可用</small>
        </template>
        <div class="step-tools">
          <n-switch size="small" :value="!step.disabled" aria-label="启用步骤" @update:value="step.disabled = !$event" />
          <n-button text title="复制步骤" :disabled="steps.length >= STAGE_SEQUENCE_MAX_STEPS" @click="copyStep(step, index)"><n-icon><Copy /></n-icon></n-button>
          <n-button v-if="isText(step)" text title="单步预览" :disabled="step.disabled" @click="previewSteps(index, false)"><n-icon><PlayerPlay /></n-icon></n-button>
          <n-button text title="从此步预览文字" @click="previewSteps(index, true)"><n-icon><PlayerTrackNext /></n-icon></n-button>
          <n-button v-if="running || previews.length" text title="停止预览" @click="cancel"><n-icon><PlayerStop /></n-icon></n-button>
        </div>
      </div>

      <span v-if="worldEffects" class="theater-sequence-row__operation">{{ step.action.type === 'effect.play' && !step.sceneId ? '当前世界' : '场景' }}</span>
      <n-select
        v-else-if="step.action.type === 'scene.apply'"
        :value="step.action.payload.sceneId"
        :show="isSequenceSelectOpen('scene', step.id)"
        :options="sceneOptions"
        filterable
        :menu-props="sequenceSelectMenuProps"
        placeholder="切换到场景"
        @update:show="updateSelectShow('scene', step, $event)"
        @update:value="updateStepScene(step, $event)"
      />
      <n-select
        v-else-if="isObjectTargetAction(step.action) || step.action.type === 'effect.play'"
        :value="step.sceneId || ''"
        :show="isSequenceSelectOpen('scene', step.id)"
        :options="targetSceneOptions(step.action.type, isText(step))"
        filterable
        :menu-props="sequenceSelectMenuProps"
        placeholder="目标所属场景"
        @update:show="updateSelectShow('scene', step, $event)"
        @update:value="updateStepScene(step, $event)"
      />
      <span v-else class="theater-sequence-row__operation">无场景约束</span>

      <div class="theater-sequence-row__timing">
        <n-select
          :value="step.timing.mode"
          :show="isSequenceSelectOpen('timing', step.id)"
          :options="timingOptions"
          :disabled="!!worldEffects && (step.action.type !== 'effect.play' || !!step.sceneId)"
          filterable
          :menu-props="sequenceSelectMenuProps"
          @update:show="updateSelectShow('timing', step, $event)"
          @update:value="updateTiming(step, $event as 'after' | 'delay' | 'sync')"
        />
        <n-input-number
          v-if="step.timing.mode === 'delay'"
          v-model:value="step.timing.delayMs"
          :disabled="!!worldEffects && (step.action.type !== 'effect.play' || !!step.sceneId)"
          :min="0"
          :max="60000"
          :step="100"
          :precision="0"
          placeholder="毫秒"
        />
      </div>

      <n-button text type="error" aria-label="删除动作" @click="removeStep(step.id)"><n-icon><Trash /></n-icon></n-button>
    </div>
    <div v-if="!steps.length" class="theater-sequence-editor__empty">{{ emptyText }}</div>
  </div>
</template>

<style scoped>
.step-tools { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; margin-top: 5px; }
.theater-sequence-row__type small { display: block; color: #ffb498; }
.theater-sequence-grid { display: grid; grid-template-columns: 34px minmax(140px, .8fr) minmax(220px, 1.5fr) minmax(150px, 1fr) minmax(160px, .9fr) 34px; align-items: center; gap: 8px; }
.theater-sequence-grid--heading { padding: 0 8px 7px; color: var(--sc-text-secondary, #a1a1aa); font-size: 10px; }
.theater-sequence-editor__rows { min-height: 80px; overflow: auto; padding: 2px; }
.theater-sequence-row { position: relative; min-height: 58px; padding: 8px; border-bottom: 1px solid rgba(148, 163, 184, .12); background: rgba(15, 23, 42, .35); contain: layout paint; }
.theater-sequence-row.is-dragging { opacity: .42; }
.theater-sequence-row.is-drop-before::before, .theater-sequence-row.is-drop-after::after { position: absolute; right: 4px; left: 4px; height: 2px; content: ''; background: var(--theater-accent, #60a5fa); box-shadow: 0 0 8px color-mix(in srgb, var(--theater-accent, #60a5fa) 70%, transparent); }
.theater-sequence-row.is-drop-before::before { top: -1px; }
.theater-sequence-row.is-drop-after::after { bottom: -1px; }
.theater-sequence-row__handle { width: 30px; height: 36px; display: grid; place-items: center; border: 0; color: var(--sc-text-secondary, #a1a1aa); background: transparent; cursor: grab; touch-action: none; }
.theater-sequence-row__handle:active { cursor: grabbing; }
.theater-sequence-row__operation { color: var(--sc-text-secondary, #a1a1aa); font-size: 11px; }
.theater-sequence-row__type { color: var(--sc-text-primary, #f8fafc); font-size: 12px; }
.theater-sequence-row__timing { min-width: 0; display: grid; grid-template-columns: minmax(92px, 1fr) minmax(80px, .7fr); gap: 6px; }
.theater-sequence-editor__empty { min-height: 120px; display: grid; place-items: center; color: var(--sc-text-secondary, #a1a1aa); font-size: 12px; }
:global(.v-binder-follower-container:has(.n-select-menu.n-base-select-menu.theater-sequence-select-menu)),
:global(.v-binder-follower-container:has(.n-dropdown-menu.theater-sequence-select-menu)) {
  z-index: 10020 !important;
}
:global(.n-select-menu.n-base-select-menu.theater-sequence-select-menu),
:global(.n-dropdown-menu.theater-sequence-select-menu),
:global(:root[data-custom-theme='true'] .n-select-menu.n-base-select-menu.theater-sequence-select-menu) {
  --n-color: rgba(15, 23, 42, .76) !important;
  --n-option-text-color: #f8fafc !important;
  --n-option-text-color-active: #f8fafc !important;
  --n-option-text-color-pressed: #f8fafc !important;
  --n-option-check-color: var(--theater-accent, #60a5fa) !important;
  --n-option-color-active: rgba(96, 165, 250, .22) !important;
  --n-option-color-pending: rgba(96, 165, 250, .16) !important;
  --n-option-color-active-pending: rgba(96, 165, 250, .28) !important;
  border: 1px solid rgba(148, 163, 184, .24) !important;
  color: #f8fafc !important;
  background: rgba(15, 23, 42, .76) !important;
  box-shadow: 0 16px 42px rgba(0, 0, 0, .48) !important;
  backdrop-filter: blur(14px) saturate(120%);
  -webkit-backdrop-filter: blur(14px) saturate(120%);
}
:global(:root[data-custom-theme='true'] .n-select-menu.n-base-select-menu.theater-sequence-select-menu .n-base-select-option),
:global(.n-dropdown-menu.theater-sequence-select-menu .n-dropdown-option-body),
:global(.n-select-menu.n-base-select-menu.theater-sequence-select-menu .n-base-select-option) {
  color: #f8fafc !important;
  background-color: transparent !important;
}
:global(:root[data-custom-theme='true'] .n-select-menu.n-base-select-menu.theater-sequence-select-menu .n-base-select-option--pending),
:global(:root[data-custom-theme='true'] .n-select-menu.n-base-select-menu.theater-sequence-select-menu .n-base-select-option:hover),
:global(.n-dropdown-menu.theater-sequence-select-menu .n-dropdown-option-body:hover),
:global(.n-select-menu.n-base-select-menu.theater-sequence-select-menu .n-base-select-option--pending),
:global(.n-select-menu.n-base-select-menu.theater-sequence-select-menu .n-base-select-option:hover) {
  background-color: rgba(96, 165, 250, .16) !important;
}
@media (max-width: 820px) {
  .theater-sequence-grid--heading { display: none; }
  .theater-sequence-grid { grid-template-columns: 30px minmax(0, 1fr) 34px; }
  .theater-sequence-row > :not(.theater-sequence-row__handle):not(button:last-child) { grid-column: 2; }
  .theater-sequence-row > button:last-child { grid-column: 3; grid-row: 1; }
  .theater-sequence-row__timing { grid-template-columns: 1fr 1fr; }
}
</style>
