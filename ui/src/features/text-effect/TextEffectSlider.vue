<script setup lang="ts">
import { NInputNumber, NSlider } from 'naive-ui'

defineProps<{ label: string, value: number, min: number, max: number, step?: number, unit?: string, disabled?: boolean }>()
const emit = defineEmits<{ change: [value: number] }>()
</script>

<template>
  <div class="tfx-row">
    <span>{{ label }}</span>
    <NSlider :value="value" :min="min" :max="max" :step="step ?? 1" :tooltip="false" :disabled="disabled" :aria-label="label" @update:value="emit('change', $event as number)" />
    <NInputNumber size="tiny" :value="value" :min="min" :max="max" :step="step ?? 1" :show-button="false" :update-value-on-input="false" :disabled="disabled"
      :aria-label="label" @update:value="$event !== null && emit('change', $event)">
      <template v-if="unit" #suffix>{{ unit }}</template>
    </NInputNumber>
  </div>
</template>

<style scoped>
.tfx-row { display: grid; grid-template-columns: 74px minmax(40px, 1fr) 82px; align-items: center; gap: 10px; min-height: 28px; }
.tfx-row > span { color: var(--sc-text-secondary); font-size: 12px; }
</style>
