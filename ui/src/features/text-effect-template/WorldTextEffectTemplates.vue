<script setup lang="ts">
import { computed, ref, useTemplateRef } from 'vue'
import { NButton, NIcon, NModal } from 'naive-ui'
import { Typography } from '@vicons/tabler'
import { textEffectTemplates } from './index'
import TextEffectTemplateManager from './TextEffectTemplateManager.vue'
import TextEffectTemplatePreview from './TextEffectTemplatePreview.vue'

const props = defineProps<{ worldId: string, worldName?: string }>()
const show = ref(false)
const manager = useTemplateRef<InstanceType<typeof TextEffectTemplateManager>>('manager')

void textEffectTemplates.useWorld(props.worldId)
const sample = computed(() => {
  const template = textEffectTemplates.list('inline', props.worldId).find(({ scopeType }) => scopeType === 'world')
  if (!template) return null
  // Decoration never asks for trust; without it only the styles are shown.
  const trusted = !template.requiresTrust || textEffectTemplates.isTrusted(template.id, template.jsHash)
  return trusted ? template : { ...template, js: '', jsHash: '' }
})
</script>

<template>
  <section class="world-text-effects" aria-label="文字演出管理器">
    <span class="world-text-effects__icon"><NIcon :component="Typography" /></span>
    <div class="world-text-effects__text">
      <strong>文字演出管理器</strong>
      <p>富文本自定义文字特效</p>
    </div>
    <TextEffectTemplatePreview v-if="sample && !show" :key="sample.id" class="world-text-effects__sample" :template="sample" :text="sample.name.slice(0, 8)" aria-hidden="true" />
    <NButton size="small" secondary type="primary" @click="show = true">管理特效</NButton>
  </section>
  <NModal v-model:show="show" preset="card" class="sc-fluid-modal" size="small" title="文字演出管理器"
    :trap-focus="!manager?.hasOverlay" :close-on-esc="!manager?.hasOverlay">
    <TextEffectTemplateManager ref="manager" :scope="{ type: 'world', worldId }" :export-name="worldName" />
  </NModal>
</template>

<style scoped>
.world-text-effects { display: flex; align-items: center; gap: 12px; margin-block: 12px; padding: 12px 14px; border: 1px solid var(--sc-border-strong, #8885); border-radius: 10px; }
.world-text-effects__icon { flex: none; width: 34px; height: 34px; display: grid; place-items: center; border-radius: 9px; color: var(--sc-text-primary); background: var(--sc-chip-bg, #8881); font-size: 18px; }
.world-text-effects__text { flex: 1; min-width: 0; display: grid; gap: 2px; }
.world-text-effects__text strong { font-size: 14px; }
.world-text-effects__text p { margin: 0; color: var(--sc-text-secondary); font-size: 12px; line-height: 1.6; }
.world-text-effects__sample { flex: 0 1 auto; max-width: 180px; padding: 6px 8px; font-size: 15px; }
.world-text-effects__sample :deep(.performance-effect-preview__message) { font-size: inherit; }
@media (max-width: 560px) {
  .world-text-effects { flex-wrap: wrap; }
  .world-text-effects__sample { max-width: 40%; }
  .world-text-effects > .n-button { flex-basis: 100%; }
}
</style>
