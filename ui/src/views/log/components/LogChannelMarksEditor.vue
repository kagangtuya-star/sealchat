<script setup lang="ts">
// 频道标识编辑：每个频道一行（取色器 + 显示名 + 重置），写入 draft.channelMarks。
// 检查器的「频道」区与样式面板的「频道标识」组共用本组件；保存与冲突处理走草稿的既有 update 路径。
import { computed } from 'vue';
import type { LogChannelMark, LogDraft } from '@/types/log';
import { CHANNEL_COLOR_RE, CHANNEL_PRESET_COLORS, LOG_MAX_CHANNEL_MARK_LABEL, channelDefaultColor, resolveChannelMark } from '../logChannels';

const props = defineProps<{
  channels: string[];
  marks: LogDraft['channelMarks'];
  channelName: (id: string) => string;
  disabled?: boolean;
}>();
const emit = defineEmits<{
  /** mark 为 null 表示恢复默认（删除该频道的标识）；mergeKey 供连续输入合并为一步历史。 */
  (e: 'set', channelId: string, mark: LogChannelMark | null, mergeKey?: string): void;
}>();

const rows = computed(() => props.channels.map((id) => ({
  ...resolveChannelMark({ channelMarks: props.marks }, id, props.channelName),
  name: props.channelName(id),
  swatches: [channelDefaultColor(id), ...CHANNEL_PRESET_COLORS],
})));

const current = (id: string): LogChannelMark => ({ ...(props.marks?.[id] || {}) });
const setColor = (id: string, value: string | null) => {
  const color = String(value || '').slice(0, 7).toLowerCase();
  if (!CHANNEL_COLOR_RE.test(color)) return;
  // 选回默认色时不保存覆盖，频道仍随默认色走。
  emit('set', id, { ...current(id), color: color === channelDefaultColor(id) ? undefined : color }, `channelMark:${id}:color`);
};
const setLabel = (id: string, value: string) => {
  const label = value.replace(/[\u0000-\u001f\u007f-\u009f]/g, '').slice(0, LOG_MAX_CHANNEL_MARK_LABEL);
  emit('set', id, { ...current(id), label }, `channelMark:${id}:label`);
};
</script>

<template>
  <ul class="log-chmarks" aria-label="频道标识">
    <li v-for="row in rows" :key="row.id" class="log-chmarks__row">
      <n-color-picker
        class="log-chmarks__color"
        :value="row.color"
        :swatches="row.swatches"
        :show-alpha="false"
        :modes="['hex']"
        :disabled="disabled"
        size="small"
        :aria-label="`${row.name} 的标识颜色：${row.color}`"
        @update:value="(v: string) => setColor(row.id, v)"
      >
        <template #label>
          <span class="log-chmarks__swatch" :style="{ background: row.color }" :aria-label="`${row.name} 的标识颜色 ${row.color}`" role="img" />
        </template>
      </n-color-picker>
      <n-input
        class="log-chmarks__label"
        size="small"
        :value="row.customLabel ? row.label : ''"
        :placeholder="row.name"
        :maxlength="LOG_MAX_CHANNEL_MARK_LABEL"
        :disabled="disabled"
        :aria-label="`${row.name} 的显示名`"
        @update:value="(v: string) => setLabel(row.id, v)"
      />
      <n-button
        size="tiny"
        quaternary
        :disabled="disabled || (!row.customLabel && !row.customColor)"
        :aria-label="`恢复 ${row.name} 的默认标识`"
        title="恢复默认名称与颜色"
        @click="emit('set', row.id, null)"
      >
        重置
      </n-button>
    </li>
  </ul>
</template>

<style scoped>
.log-chmarks {
  display: flex;
  flex-direction: column;
  gap: 6px;
  margin: 0;
  padding: 0;
  list-style: none;
}

.log-chmarks__row {
  display: grid;
  grid-template-columns: 32px minmax(0, 1fr) auto;
  align-items: center;
  gap: 6px;
}

.log-chmarks__color {
  width: 32px;
}

.log-chmarks__swatch {
  display: inline-block;
  width: 14px;
  height: 14px;
  border-radius: 50%;
  box-shadow: 0 0 0 1px rgba(0, 0, 0, 0.18);
  vertical-align: middle;
}
</style>
