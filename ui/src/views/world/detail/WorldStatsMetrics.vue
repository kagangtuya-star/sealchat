<script setup lang="ts">
import { computed } from 'vue';
import type { WorldMessageStatsTotals } from '@/types/worldMessageStats';
import { formatStatsCompact, formatStatsFull, statsShare } from './worldStatsFormat';

const props = defineProps<{
  stats: WorldMessageStatsTotals;
  /** 频道展开内使用：总字数不再用大号标题。 */
  compact?: boolean;
}>();

const totalMessages = computed(() => props.stats.icMessages + props.stats.oocMessages);

const secondary = computed(() => [
  { key: 'icChars', label: '场内字数', value: props.stats.icChars, tone: 'ic' },
  { key: 'oocChars', label: '场外字数', value: props.stats.oocChars, tone: 'ooc' },
  { key: 'icMessages', label: '场内条数', value: props.stats.icMessages, tone: 'ic' },
  { key: 'oocMessages', label: '场外条数', value: props.stats.oocMessages, tone: 'ooc' },
]);

const bars = computed(() => [
  {
    key: 'chars',
    label: '字数',
    ic: statsShare(props.stats.icChars, props.stats.totalChars),
    ooc: statsShare(props.stats.oocChars, props.stats.totalChars),
    icValue: props.stats.icChars,
    oocValue: props.stats.oocChars,
    unit: '字',
  },
  {
    key: 'messages',
    label: '条数',
    ic: statsShare(props.stats.icMessages, totalMessages.value),
    ooc: statsShare(props.stats.oocMessages, totalMessages.value),
    icValue: props.stats.icMessages,
    oocValue: props.stats.oocMessages,
    unit: '条',
  },
]);

const formatPercent = (share: number | null) => (share === null ? '—' : `${Math.round(share * 1000) / 10}%`);
const showCompactHint = computed(() => !props.compact && props.stats.totalChars >= 10000);
</script>

<template>
  <div class="world-stats-metrics" :class="{ 'world-stats-metrics--compact': compact }">
    <div class="world-stats-metrics__total">
      <span class="world-stats-metrics__total-label">总字数</span>
      <span class="world-stats-metrics__total-value">{{ formatStatsFull(stats.totalChars) }}</span>
      <span v-if="showCompactHint" class="world-stats-metrics__total-hint">约 {{ formatStatsCompact(stats.totalChars) }} 字</span>
    </div>

    <dl class="world-stats-metrics__grid">
      <div v-for="item in secondary" :key="item.key" class="world-stats-metrics__item">
        <dt>
          <span class="world-stats-metrics__swatch" :class="`world-stats-metrics__swatch--${item.tone}`" aria-hidden="true" />
          {{ item.label }}
        </dt>
        <dd>{{ formatStatsFull(item.value) }}</dd>
      </div>
    </dl>

    <figure class="world-stats-metrics__split">
      <figcaption class="world-stats-metrics__split-caption">场内 / 场外占比</figcaption>
      <div v-for="bar in bars" :key="bar.key" class="world-stats-metrics__bar-row">
        <span class="world-stats-metrics__bar-label">{{ bar.label }}</span>
        <div
          class="world-stats-metrics__bar"
          role="img"
          :aria-label="`${bar.label}：场内 ${formatPercent(bar.ic)}，场外 ${formatPercent(bar.ooc)}`"
        >
          <template v-if="bar.ic !== null">
            <span
              v-if="bar.ic > 0"
              class="world-stats-metrics__seg world-stats-metrics__seg--ic"
              :style="{ flexGrow: bar.ic }"
              :title="`场内 ${formatStatsFull(bar.icValue)} ${bar.unit}（${formatPercent(bar.ic)}）`"
            />
            <span
              v-if="bar.ooc && bar.ooc > 0"
              class="world-stats-metrics__seg world-stats-metrics__seg--ooc"
              :style="{ flexGrow: bar.ooc }"
              :title="`场外 ${formatStatsFull(bar.oocValue)} ${bar.unit}（${formatPercent(bar.ooc)}）`"
            />
          </template>
        </div>
        <span class="world-stats-metrics__bar-values">
          <span>场内 {{ formatPercent(bar.ic) }}</span>
          <span>场外 {{ formatPercent(bar.ooc) }}</span>
        </span>
      </div>
    </figure>
  </div>
</template>

<style scoped>
.world-stats-metrics {
  --world-stats-ic: var(--primary-color, #3388de);
  --world-stats-ooc: color-mix(in srgb, var(--sc-text-secondary) 45%, transparent);
  display: flex;
  flex-direction: column;
  gap: 16px;
  min-width: 0;
}

.world-stats-metrics__total {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 4px 12px;
  min-width: 0;
}

.world-stats-metrics__total-label {
  flex: 1 0 100%;
  color: var(--sc-text-secondary);
  font-size: 13px;
}

.world-stats-metrics__total-value {
  min-width: 0;
  color: var(--sc-text-primary);
  font-size: 34px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  line-height: 1.15;
  overflow-wrap: anywhere;
}

.world-stats-metrics__total-hint {
  color: var(--sc-text-secondary);
  font-size: 13px;
}

.world-stats-metrics__grid {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 0;
  margin: 0;
  border: 1px solid var(--sc-border-mute);
  border-radius: 10px;
}

.world-stats-metrics__item {
  min-width: 0;
  padding: 10px 14px;
}

.world-stats-metrics__item + .world-stats-metrics__item {
  border-left: 1px solid var(--sc-border-mute);
}

.world-stats-metrics__item dt {
  display: flex;
  align-items: center;
  gap: 6px;
  color: var(--sc-text-secondary);
  font-size: 12px;
  line-height: 1.5;
}

.world-stats-metrics__item dd {
  margin: 2px 0 0;
  color: var(--sc-text-primary);
  font-size: 17px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  overflow-wrap: anywhere;
}

.world-stats-metrics__swatch {
  flex: none;
  width: 8px;
  height: 8px;
  border-radius: 2px;
}

.world-stats-metrics__swatch--ic,
.world-stats-metrics__seg--ic {
  background: var(--world-stats-ic);
}

.world-stats-metrics__swatch--ooc,
.world-stats-metrics__seg--ooc {
  background: var(--world-stats-ooc);
}

.world-stats-metrics__split {
  display: flex;
  flex-direction: column;
  gap: 8px;
  margin: 0;
}

.world-stats-metrics__split-caption {
  color: var(--sc-text-secondary);
  font-size: 12px;
}

.world-stats-metrics__bar-row {
  display: grid;
  grid-template-columns: 32px minmax(0, 1fr) auto;
  align-items: center;
  gap: 10px;
}

.world-stats-metrics__bar-label,
.world-stats-metrics__bar-values {
  color: var(--sc-text-secondary);
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}

.world-stats-metrics__bar-values {
  display: flex;
  gap: 10px;
  justify-content: flex-end;
  min-width: 150px;
}

.world-stats-metrics__bar {
  display: flex;
  gap: 2px;
  height: 10px;
  overflow: hidden;
  border-radius: 4px;
  background: color-mix(in srgb, var(--sc-text-primary) 6%, transparent);
}

.world-stats-metrics__seg {
  flex-basis: 0;
  min-width: 2px;
  transition: flex-grow 0.3s ease;
}

.world-stats-metrics--compact {
  gap: 12px;
}

.world-stats-metrics--compact .world-stats-metrics__total-value {
  font-size: 22px;
}

.world-stats-metrics--compact .world-stats-metrics__item dd {
  font-size: 15px;
}

@media (prefers-reduced-motion: reduce) {
  .world-stats-metrics__seg {
    transition: none;
  }
}

@media (max-width: 640px) {
  .world-stats-metrics__total-value {
    font-size: 28px;
  }

  .world-stats-metrics__grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }

  .world-stats-metrics__item + .world-stats-metrics__item {
    border-left: 0;
  }

  .world-stats-metrics__item:nth-child(even) {
    border-left: 1px solid var(--sc-border-mute);
  }

  .world-stats-metrics__item:nth-child(n + 3) {
    border-top: 1px solid var(--sc-border-mute);
  }

  .world-stats-metrics__bar-row {
    grid-template-columns: 32px minmax(0, 1fr);
  }

  .world-stats-metrics__bar-values {
    grid-column: 2;
    justify-content: flex-start;
    min-width: 0;
  }
}
</style>
