<script setup lang="ts">
import { computed } from 'vue'
import { NButton, NInputNumber, NRadioButton, NRadioGroup, NSlider } from 'naive-ui'
import {
  DEFAULT_WEB_PRESENTATION, FLOATING_WIDGET_PRESET, WEB_PRESENTATION_MAX_BLEED, WEB_PRESENTATION_SLIDER_MAX_BLEED,
  normalizeWebPresentation, resolveWebPresentation,
  type ResolvedWebPresentation, type WebPresentation, type WebPresentationField,
} from './webPresentation'

const props = withDefaults(defineProps<{
  /** 当前作用域的稀疏配置；未设置的字段显示 inherited 的值。 */
  modelValue?: WebPresentation | null
  inherited?: ResolvedWebPresentation
  /** 宿主只列出对它有意义的设置。 */
  fields?: readonly WebPresentationField[]
  scopeHint?: string
  bleedHint?: string
  preset?: boolean
  disabled?: boolean
}>(), {
  modelValue: null,
  inherited: () => ({ ...DEFAULT_WEB_PRESENTATION }),
  fields: () => ['background', 'chrome', 'bleedPercent', 'interaction'],
  scopeHint: '',
  bleedHint: '',
  preset: true,
  disabled: false,
})
const emit = defineEmits<{ 'update:modelValue': [value: WebPresentation] }>()

const own = computed(() => normalizeWebPresentation(props.modelValue))
const resolved = computed(() => resolveWebPresentation(props.inherited, own.value))
const customized = computed(() => props.fields.some(field => own.value[field] !== undefined))
const has = (field: WebPresentationField) => props.fields.includes(field)

const patch = (value: WebPresentation) => {
  const next: WebPresentation = { ...own.value }
  for (const field of props.fields) {
    if (value[field] !== undefined) Object.assign(next, { [field]: value[field] })
  }
  emit('update:modelValue', normalizeWebPresentation(next))
}
const updateBleed = (value: number | null) => { if (value !== null) patch({ bleedPercent: value }) }
const restore = () => {
  const next: WebPresentation = { ...own.value }
  for (const field of props.fields) delete next[field]
  emit('update:modelValue', next)
}
</script>

<template>
  <section class="web-presentation-fields" aria-label="网页呈现">
    <header class="web-presentation-fields__header">
      <div>
        <strong>网页呈现</strong>
        <span v-if="scopeHint">{{ scopeHint }}</span>
      </div>
      <div class="web-presentation-fields__quick">
        <n-button v-if="preset" size="tiny" secondary :disabled="disabled" title="透明、无框、越界 15%、仅展示；之后仍可逐项调整" @click="patch(FLOATING_WIDGET_PRESET)">悬浮组件</n-button>
        <n-button size="tiny" quaternary :disabled="disabled || !customized" @click="restore">恢复默认</n-button>
      </div>
    </header>

    <div v-if="has('background')" class="web-presentation-fields__row">
      <span>背景</span>
      <n-radio-group size="small" :value="resolved.background" :disabled="disabled" aria-label="背景" @update:value="patch({ background: $event })">
        <n-radio-button value="default">默认</n-radio-button>
        <n-radio-button value="transparent">透明</n-radio-button>
      </n-radio-group>
    </div>
    <div v-if="has('chrome')" class="web-presentation-fields__row">
      <span>窗口样式</span>
      <n-radio-group size="small" :value="resolved.chrome" :disabled="disabled" aria-label="窗口样式" @update:value="patch({ chrome: $event })">
        <n-radio-button value="default">标准</n-radio-button>
        <n-radio-button value="minimal">极简</n-radio-button>
        <n-radio-button value="frameless">无框</n-radio-button>
      </n-radio-group>
    </div>
    <slot />
    <div v-if="has('bleedPercent')" class="web-presentation-fields__row">
      <span>越界展示</span>
      <div class="web-presentation-fields__bleed">
        <n-slider
          :value="Math.min(resolved.bleedPercent, WEB_PRESENTATION_SLIDER_MAX_BLEED)"
          :min="0" :max="WEB_PRESENTATION_SLIDER_MAX_BLEED" :step="1" :tooltip="false" :disabled="disabled"
          aria-label="越界展示滑块"
          @update:value="updateBleed($event as number)"
        />
        <n-input-number
          :value="resolved.bleedPercent" size="small" :min="0" :max="WEB_PRESENTATION_MAX_BLEED" :precision="0"
          :show-button="false" :disabled="disabled" :input-props="{ 'aria-label': '越界展示百分比' }"
          @update:value="updateBleed"
        >
          <template #suffix>%</template>
        </n-input-number>
      </div>
    </div>
    <div v-if="has('interaction')" class="web-presentation-fields__row">
      <span>交互模式</span>
      <n-radio-group size="small" :value="resolved.interaction" :disabled="disabled" aria-label="交互模式" @update:value="patch({ interaction: $event })">
        <n-radio-button value="interactive">可交互</n-radio-button>
        <n-radio-button value="display">仅展示</n-radio-button>
      </n-radio-group>
    </div>

    <p v-if="has('background') && resolved.background === 'transparent'" class="web-presentation-fields__hint">网页自己绘制的背景会保留；第三方网页若有底色，透明设置无法去除。</p>
    <p v-if="has('bleedPercent') && resolved.bleedPercent > 0" class="web-presentation-fields__hint">
      每侧额外渲染 {{ resolved.bleedPercent }}%，窗口位置和大小不变。{{ bleedHint }}
      <template v-if="resolved.interaction === 'interactive'">只有窗口原本的范围响应点击。</template>
    </p>
    <p v-if="has('interaction') && resolved.interaction === 'display'" class="web-presentation-fields__hint">鼠标、触控和滚轮会穿过整个网页，作用于下方内容。</p>
  </section>
</template>

<style scoped>
.web-presentation-fields { display: flex; flex-direction: column; gap: 10px; min-width: 0; color: var(--sc-text-primary, inherit); }
.web-presentation-fields__header { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 6px; font-size: 13px; }
.web-presentation-fields__header span { margin-left: 6px; color: var(--sc-text-secondary, #64748b); font-size: 12px; }
.web-presentation-fields__quick { display: inline-flex; gap: 4px; }
.web-presentation-fields__row { display: grid; grid-template-columns: 64px minmax(0, 1fr); align-items: center; gap: 10px; font-size: 13px; }
.web-presentation-fields__row > span { color: var(--sc-text-secondary, #64748b); }
.web-presentation-fields__bleed { display: grid; grid-template-columns: minmax(0, 1fr) 72px; align-items: center; gap: 12px; }
.web-presentation-fields__hint { margin: 0; color: var(--sc-text-secondary, #64748b); font-size: 12px; line-height: 1.5; }
@media (pointer: coarse) {
  .web-presentation-fields :deep(.n-radio-button) { min-height: 36px; line-height: 36px; }
}
</style>
