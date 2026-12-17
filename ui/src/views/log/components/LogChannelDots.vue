<script setup lang="ts">
// 片段的频道圆点：单频道一个点；合并多频道时最多叠放 3 个点，其余折叠为 +N，悬停显示完整频道列表。
import { computed } from 'vue';
import type { LogDraft } from '@/types/log';
import { resolveChannelMark, stackedChannelDots } from '../logChannels';

const props = defineProps<{
  channels: string[];
  channelName: (id: string) => string;
  marks?: LogDraft['channelMarks'];
}>();

const resolved = computed(() => props.channels.map((id) => resolveChannelMark({ channelMarks: props.marks }, id, props.channelName)));
const stack = computed(() => stackedChannelDots(resolved.value.map((r) => r.id)));
const colorOf = (id: string) => resolved.value.find((r) => r.id === id)?.color || 'transparent';
const title = computed(() => resolved.value.map((r) => r.label).join('、'));
</script>

<template>
  <span class="log-chdots" :class="{ 'is-multi': channels.length > 1 }" :title="title" role="img" :aria-label="channels.length > 1 ? `合并 ${channels.length} 个频道：${title}` : `频道：${title}`">
    <i v-for="id in stack.shown" :key="id" class="log-chdots__dot" :style="{ background: colorOf(id) }" />
    <span v-if="stack.more" class="log-chdots__more">+{{ stack.more }}</span>
  </span>
</template>

<style scoped>
.log-chdots {
  display: inline-flex;
  flex: none;
  align-items: center;
}

.log-chdots__dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
}

.log-chdots.is-multi .log-chdots__dot {
  box-shadow: 0 0 0 1.5px var(--log-chdots-ring, #fff);
}

.log-chdots.is-multi .log-chdots__dot + .log-chdots__dot {
  margin-left: -3px;
}

.log-chdots__more {
  margin-left: 3px;
  font-size: 10px;
  line-height: 1;
  opacity: 0.7;
  font-variant-numeric: tabular-nums;
}
</style>
