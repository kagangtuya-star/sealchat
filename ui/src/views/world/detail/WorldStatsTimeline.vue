<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue';
import * as echarts from 'echarts/core';
import { LineChart } from 'echarts/charts';
import { DataZoomComponent, GridComponent, TitleComponent, TooltipComponent } from 'echarts/components';
import { CanvasRenderer } from 'echarts/renderers';
import { useECharts } from '@/composables/useECharts';
import { useDisplayStore } from '@/stores/display';
import type { WorldMessageStatsDay } from '@/types/worldMessageStats';

echarts.use([LineChart, DataZoomComponent, GridComponent, TitleComponent, TooltipComponent, CanvasRenderer]);

const props = defineProps<{ items: WorldMessageStatsDay[] }>();
const metric = ref<'chars' | 'messages'>('chars');
const chartRef = ref<HTMLDivElement | null>(null);
const display = useDisplayStore();
const isDark = computed(() => display.palette === 'night');
const chart = useECharts(chartRef, isDark, echarts);
let resizeObserver: ResizeObserver | null = null;
let themeObserver: MutationObserver | null = null;

const points = computed(() => props.items.filter((item) => item.icMessages > 0));

function renderChart() {
  const instance = chart.ensureInstance();
  if (!instance || !chartRef.value) return;
  const styles = getComputedStyle(chartRef.value);
  const text = styles.getPropertyValue('--sc-text-secondary').trim() || (isDark.value ? '#aaa' : '#666');
  const heading = styles.getPropertyValue('--sc-text-primary').trim() || text;
  const primary = styles.getPropertyValue('--primary-color').trim() || '#3388de';
  const secondary = isDark.value ? '#f5ad62' : '#bd651f';
  const keys = metric.value === 'chars' ? ['icChars', 'oocChars'] as const : ['icMessages', 'oocMessages'] as const;
  const dates = points.value.map((item) => item.date);
  const splitLine = { lineStyle: { color: isDark.value ? 'rgba(255,255,255,0.08)' : 'rgba(0,0,0,0.06)' } };
  instance.setOption({
    backgroundColor: 'transparent',
    color: [primary, secondary],
    tooltip: { trigger: 'axis' },
    title: [
      { text: '场内', left: '3%', top: 0, textStyle: { color: heading, fontSize: 13 } },
      { text: '场外', left: '3%', top: 205, textStyle: { color: heading, fontSize: 13 } },
    ],
    grid: [
      { left: '3%', right: '4%', top: 28, height: 155, containLabel: true },
      { left: '3%', right: '4%', top: 233, height: 155, containLabel: true },
    ],
    dataZoom: [
      { type: 'inside', xAxisIndex: [0, 1] },
      { type: 'slider', xAxisIndex: [0, 1], height: 18, bottom: 8, brushSelect: false },
    ],
    xAxis: [0, 1].map((gridIndex) => ({
      type: 'category', gridIndex, data: dates, boundaryGap: false,
      axisLabel: { color: text, hideOverlap: true },
    })),
    yAxis: [0, 1].map((gridIndex) => ({
      type: 'value', gridIndex, minInterval: 1, axisLabel: { color: text }, splitLine,
    })),
    series: keys.map((key, index) => ({
      name: index === 0 ? '场内' : '场外',
      type: 'line',
      xAxisIndex: index,
      yAxisIndex: index,
      showSymbol: points.value.length === 1,
      data: points.value.map((item) => item[key]),
    })),
  }, true);
}

const renderAfterUpdate = () => void nextTick(renderChart);
watch([points, metric, isDark], renderAfterUpdate);

onMounted(() => {
  renderAfterUpdate();
  if (typeof ResizeObserver !== 'undefined' && chartRef.value) {
    resizeObserver = new ResizeObserver(() => chart.resize());
    resizeObserver.observe(chartRef.value);
  }
  if (typeof MutationObserver !== 'undefined') {
    themeObserver = new MutationObserver(renderAfterUpdate);
    themeObserver.observe(document.documentElement, { attributes: true, attributeFilter: ['style', 'class', 'data-theme', 'data-custom-theme'] });
  }
});
onBeforeUnmount(() => {
  resizeObserver?.disconnect();
  themeObserver?.disconnect();
});
</script>

<template>
  <div class="world-stats-timeline">
    <div class="world-stats-timeline__toolbar">
      <span class="sc-manage-hint">按输入统计的日期口径分组，仅显示有场内消息的日期</span>
      <n-radio-group v-model:value="metric" size="small" aria-label="每日统计指标">
        <n-radio-button value="chars">字数</n-radio-button>
        <n-radio-button value="messages">条数</n-radio-button>
      </n-radio-group>
    </div>
    <n-empty v-if="!points.length" size="small" description="暂无有场内消息的日期" class="world-stats-timeline__empty" />
    <div v-else ref="chartRef" class="world-stats-timeline__chart" role="img"
      :aria-label="`每日${metric === 'chars' ? '字数' : '条数'}曲线，场内与场外使用独立纵轴，仅显示有场内消息的日期`" />
  </div>
</template>

<style scoped>
.world-stats-timeline__toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.world-stats-timeline__chart {
  width: 100%;
  height: 430px;
  margin-top: 12px;
}
.world-stats-timeline__empty {
  padding: 40px 0;
}
</style>
