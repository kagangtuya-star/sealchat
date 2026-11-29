<script setup lang="ts">
import { computed, defineAsyncComponent, ref, shallowRef, watch } from 'vue';
import dayjs from 'dayjs';
import { ChevronDown, Refresh } from '@vicons/tabler';
import { useChatStore } from '@/stores/chat';
import { useUserStore } from '@/stores/user';
import type {
  WorldMessageStatsByChannel,
  WorldMessageStatsCharQuality,
  WorldMessageStatsOverview,
  WorldMessageStatsTimeline,
} from '@/types/worldMessageStats';
import WorldStatsMetrics from './WorldStatsMetrics.vue';
import { formatStatsCompact, formatStatsFull, statsShare } from './worldStatsFormat';

const WorldStatsTimeline = defineAsyncComponent(() => import('./WorldStatsTimeline.vue'));

const props = defineProps<{
  worldId: string;
  worldName?: string;
}>();

const show = defineModel<boolean>('show', { default: false });

const chat = useChatStore();
const user = useUserStore();

type LoadStatus = 'idle' | 'loading' | 'ready' | 'error';

const includeImported = ref(false);
const overviewStatus = ref<LoadStatus>('idle');
const overview = shallowRef<WorldMessageStatsOverview | null>(null);
const overviewError = ref('');
const channelsOpen = ref(false);
const channelsStatus = ref<LoadStatus>('idle');
const channels = shallowRef<WorldMessageStatsByChannel | null>(null);
const channelsError = ref('');
const expandedChannelIds = ref<string[]>([]);
const timelineOpen = ref(false);
const timelineStatus = ref<LoadStatus>('idle');
const timeline = shallowRef<WorldMessageStatsTimeline | null>(null);
const timelineError = ref('');

// 每个在途请求持有唯一 token；上下文变化时清空 token，旧响应一律丢弃。
let overviewToken: object | null = null;
let channelsToken: object | null = null;
let timelineToken: object | null = null;

const errorText = (error: any) => {
  const status = error?.response?.status;
  if (status === 403) return '无权查看该世界的统计';
  if (status === 404) return '世界不存在或已删除';
  return error?.response?.data?.message || '统计加载失败，请稍后重试';
};

const resetData = () => {
  overviewToken = null;
  channelsToken = null;
  timelineToken = null;
  overviewStatus.value = 'idle';
  overview.value = null;
  overviewError.value = '';
  channelsStatus.value = 'idle';
  channels.value = null;
  channelsError.value = '';
  expandedChannelIds.value = [];
  timelineStatus.value = 'idle';
  timeline.value = null;
  timelineError.value = '';
};

const loadOverview = async (force = false) => {
  const worldId = props.worldId;
  if (!show.value || !worldId) return;
  if (overviewStatus.value === 'loading' || (!force && overviewStatus.value === 'ready')) return;
  const token = {};
  overviewToken = token;
  overviewStatus.value = 'loading';
  overviewError.value = '';
  try {
    const data = await chat.worldMessageStatsOverview(worldId, { includeImported: includeImported.value });
    if (token !== overviewToken) return;
    overview.value = data;
    overviewStatus.value = 'ready';
  } catch (error) {
    if (token !== overviewToken) return;
    overview.value = null;
    overviewError.value = errorText(error);
    overviewStatus.value = 'error';
  }
};

const loadChannels = async (force = false) => {
  const worldId = props.worldId;
  if (!show.value || !channelsOpen.value || !worldId) return;
  if (channelsStatus.value === 'loading' || (!force && channelsStatus.value === 'ready')) return;
  const token = {};
  channelsToken = token;
  channelsStatus.value = 'loading';
  channelsError.value = '';
  try {
    const data = await chat.worldMessageStatsByChannel(worldId, { includeImported: includeImported.value });
    if (token !== channelsToken) return;
    channels.value = data;
    channelsStatus.value = 'ready';
    const ids = new Set(data.items.map((item) => item.channelId));
    expandedChannelIds.value = expandedChannelIds.value.filter((id) => ids.has(id));
  } catch (error) {
    if (token !== channelsToken) return;
    channels.value = null;
    channelsError.value = errorText(error);
    channelsStatus.value = 'error';
  }
};

const loadTimeline = async (force = false) => {
  const worldId = props.worldId;
  if (!show.value || !timelineOpen.value || !worldId) return;
  if (timelineStatus.value === 'loading' || (!force && timelineStatus.value === 'ready')) return;
  const token = {};
  timelineToken = token;
  timelineStatus.value = 'loading';
  timelineError.value = '';
  try {
    const data = await chat.worldMessageStatsTimeline(worldId, { includeImported: includeImported.value });
    if (token !== timelineToken) return;
    timeline.value = data;
    timelineStatus.value = 'ready';
  } catch (error) {
    if (token !== timelineToken) return;
    timeline.value = null;
    timelineError.value = errorText(error);
    timelineStatus.value = 'error';
  }
};

const loadVisible = () => {
  void loadOverview();
  void loadChannels();
  void loadTimeline();
};

// 关闭即结束本次会话：丢弃在途响应与缓存，重开时重新拉取。
watch(show, (visible) => {
  if (visible) {
    loadVisible();
    return;
  }
  resetData();
  channelsOpen.value = false;
  timelineOpen.value = false;
  includeImported.value = false;
}, { immediate: true });

// 世界或登录身份变化：数据与频道展开状态都不再属于当前上下文。
watch(
  () => [props.worldId, user.info?.id] as const,
  () => {
    resetData();
    channelsOpen.value = false;
    timelineOpen.value = false;
    loadVisible();
  },
);

watch(includeImported, () => {
  resetData();
  loadVisible();
});

const toggleChannels = () => {
  channelsOpen.value = !channelsOpen.value;
  if (channelsOpen.value) {
    void loadChannels();
  }
};

const refreshing = computed(() => overviewStatus.value === 'loading' || channelsStatus.value === 'loading' || timelineStatus.value === 'loading');
const refresh = () => {
  if (refreshing.value) return;
  if (!channelsOpen.value) {
    channelsToken = null;
    channelsStatus.value = 'idle';
    channels.value = null;
    channelsError.value = '';
  }
  if (!timelineOpen.value) {
    timelineToken = null;
    timelineStatus.value = 'idle';
    timeline.value = null;
    timelineError.value = '';
  }
  void loadOverview(true);
  void loadChannels(true);
  void loadTimeline(true);
};

const toggleTimeline = () => {
  timelineOpen.value = !timelineOpen.value;
  if (timelineOpen.value) void loadTimeline();
};

const isExpanded = (channelId: string) => expandedChannelIds.value.includes(channelId);
const toggleChannel = (channelId: string) => {
  expandedChannelIds.value = isExpanded(channelId)
    ? expandedChannelIds.value.filter((id) => id !== channelId)
    : [...expandedChannelIds.value, channelId];
};

const displayWorldName = computed(() => overview.value?.worldName || props.worldName || '当前世界');
const generatedAtText = computed(() => {
  const at = overview.value?.generatedAt;
  return at ? dayjs(at).format('HH:mm:ss') : '';
});

const charQuality = computed<WorldMessageStatsCharQuality>(
  () => overview.value?.dataQuality?.messageChars || channels.value?.dataQuality?.messageChars || 'ready',
);
const charQualityText = computed(() => {
  switch (charQuality.value) {
    case 'rebuilding':
      return '历史消息字数正在回填，当前字数可能偏低；条数不受影响。';
    case 'failed':
      return '历史消息字数回填失败，当前字数可能不完整；条数不受影响。';
    case 'incomplete':
      return '历史消息字数尚未回填完整，当前字数可能偏低；条数不受影响。';
    default:
      return '';
  }
});

const channelItems = computed(() => channels.value?.items || []);
const channelIcShare = (stats: { icChars: number; totalChars: number }) => statsShare(stats.icChars, stats.totalChars);
const channelPanelId = (channelId: string) => `world-stats-channel-${channelId}`;
</script>

<template>
  <n-modal
    :show="show"
    preset="card"
    title="世界统计"
    class="sc-fluid-modal sc-manage-modal world-stats-modal"
    :bordered="false"
    @update:show="(val: boolean) => (show = val)"
  >
    <div class="sc-manage-modal__body">
      <div class="world-stats__scope">
        <div class="world-stats__scope-text">
          <span class="world-stats__world" :title="displayWorldName">{{ displayWorldName }}</span>
          <span class="world-stats__scope-desc">全体成员合计 · 非私聊频道（含归档）· 不含已删除与撤回消息</span>
        </div>
        <div class="world-stats__toolbar">
          <label class="world-stats__switch">
            <n-switch v-model:value="includeImported" size="small" />
            <span>包含导入消息</span>
          </label>
          <n-button size="small" quaternary :loading="refreshing" :disabled="refreshing" @click="refresh">
            <template #icon>
              <n-icon><Refresh /></n-icon>
            </template>
            刷新
          </n-button>
        </div>
      </div>

      <n-alert v-if="charQualityText" type="warning" :bordered="false" class="world-stats__quality">
        {{ charQualityText }}
      </n-alert>

      <section class="sc-manage-section world-stats__overview" aria-live="polite" :aria-busy="overviewStatus === 'loading'">
        <div v-if="overviewStatus === 'ready' && overview" class="world-stats__fade">
          <WorldStatsMetrics :stats="overview.stats" />
          <p class="sc-manage-hint world-stats__updated">统计于 {{ generatedAtText }}</p>
        </div>
        <div v-else-if="overviewStatus === 'error'" class="world-stats__state">
          <p class="world-stats__state-text">{{ overviewError }}</p>
          <n-button size="small" secondary @click="loadOverview(true)">重试</n-button>
        </div>
        <div v-else class="world-stats__state world-stats__state--loading">
          <n-spin size="small" />
          <span>正在统计…</span>
        </div>
      </section>

      <section class="sc-manage-section">
        <button type="button" class="world-stats__channels-toggle" :aria-expanded="timelineOpen"
          aria-controls="world-stats-timeline" @click="toggleTimeline">
          <span class="sc-manage-section__title">每日统计</span>
          <n-icon class="world-stats__chevron" :class="{ 'is-open': timelineOpen }" size="16"><ChevronDown /></n-icon>
        </button>
        <div v-if="timelineOpen" id="world-stats-timeline" class="world-stats__channel-body" aria-live="polite">
          <div v-if="timelineStatus === 'error'" class="world-stats__state">
            <p class="world-stats__state-text">{{ timelineError }}</p>
            <n-button size="small" secondary @click="loadTimeline(true)">重试</n-button>
          </div>
          <div v-else-if="timelineStatus !== 'ready'" class="world-stats__state world-stats__state--loading">
            <n-spin size="small" /><span>正在加载每日统计…</span>
          </div>
          <n-empty v-else-if="!timeline?.items.length" size="small" description="暂无每日统计数据" class="world-stats__state" />
          <WorldStatsTimeline v-else :items="timeline.items" />
        </div>
      </section>

      <section class="sc-manage-section world-stats__channels">
        <button
          type="button"
          class="world-stats__channels-toggle"
          :aria-expanded="channelsOpen"
          aria-controls="world-stats-channel-list"
          @click="toggleChannels"
        >
          <span class="sc-manage-section__title">频道统计</span>
          <span v-if="channelsStatus === 'ready'" class="world-stats__channels-count">{{ channelItems.length }} 个频道</span>
          <n-icon class="world-stats__chevron" :class="{ 'is-open': channelsOpen }" size="16"><ChevronDown /></n-icon>
        </button>

        <div v-if="channelsOpen" id="world-stats-channel-list" class="world-stats__channel-body">
          <div v-if="channelsStatus === 'error'" class="world-stats__state">
            <p class="world-stats__state-text">{{ channelsError }}</p>
            <n-button size="small" secondary @click="loadChannels(true)">重试</n-button>
          </div>
          <div v-else-if="channelsStatus !== 'ready'" class="world-stats__state world-stats__state--loading">
            <n-spin size="small" />
            <span>正在加载频道统计…</span>
          </div>
          <n-empty v-else-if="!channelItems.length" size="small" description="该世界暂无可统计的频道" class="world-stats__state" />
          <ul v-else class="world-stats__channel-list">
            <li v-for="item in channelItems" :key="item.channelId" class="world-stats__channel">
              <button
                type="button"
                class="world-stats__channel-head"
                :aria-expanded="isExpanded(item.channelId)"
                :aria-controls="channelPanelId(item.channelId)"
                @click="toggleChannel(item.channelId)"
              >
                <span class="world-stats__channel-name" :title="item.channelName || '未命名频道'">
                  {{ item.channelName || '未命名频道' }}
                </span>
                <n-tag v-if="item.archived" size="tiny" :bordered="false" class="world-stats__channel-tag">已归档</n-tag>
                <span
                  class="world-stats__channel-bar"
                  :class="{ 'is-empty': channelIcShare(item.stats) === null }"
                  aria-hidden="true"
                >
                  <span
                    v-if="channelIcShare(item.stats) !== null"
                    class="world-stats__channel-bar-ic"
                    :style="{ width: `${(channelIcShare(item.stats) ?? 0) * 100}%` }"
                  />
                </span>
                <span class="world-stats__channel-total" :title="`${formatStatsFull(item.stats.totalChars)} 字`">
                  {{ formatStatsCompact(item.stats.totalChars) }} 字
                </span>
                <n-icon class="world-stats__chevron" :class="{ 'is-open': isExpanded(item.channelId) }" size="14">
                  <ChevronDown />
                </n-icon>
              </button>
              <div v-if="isExpanded(item.channelId)" :id="channelPanelId(item.channelId)" class="world-stats__channel-detail">
                <WorldStatsMetrics :stats="item.stats" compact />
              </div>
            </li>
          </ul>
        </div>
      </section>
    </div>
  </n-modal>
</template>

<style scoped>
.world-stats__scope {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px 16px;
  padding: 14px 0 0;
}

.world-stats__scope-text {
  display: flex;
  flex-direction: column;
  gap: 2px;
  flex: 1 1 260px;
  min-width: 0;
}

.world-stats__world {
  overflow: hidden;
  color: var(--sc-text-primary);
  font-size: 14px;
  font-weight: 600;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.world-stats__scope-desc {
  color: var(--sc-text-secondary);
  font-size: 12px;
  line-height: 1.6;
}

.world-stats__toolbar {
  display: flex;
  flex: none;
  align-items: center;
  gap: 8px;
}

.world-stats__switch {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  color: var(--sc-text-secondary);
  font-size: 12px;
  cursor: pointer;
}

.world-stats__quality {
  margin-top: 12px;
}

.world-stats__updated {
  margin-top: 10px;
}

.world-stats__fade {
  animation: world-stats-fade 0.2s ease;
}

@keyframes world-stats-fade {
  from {
    opacity: 0;
  }
  to {
    opacity: 1;
  }
}

.world-stats__state {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 10px;
  min-height: 120px;
  padding: 12px 0;
  color: var(--sc-text-secondary);
  font-size: 13px;
  text-align: center;
}

.world-stats__state--loading {
  flex-direction: row;
}

.world-stats__state-text {
  margin: 0;
  color: var(--sc-text-primary);
}

.world-stats__channels-toggle,
.world-stats__channel-head {
  display: flex;
  align-items: center;
  width: 100%;
  min-width: 0;
  border: 0;
  background: transparent;
  color: inherit;
  font: inherit;
  text-align: left;
  cursor: pointer;
}

.world-stats__channels-toggle {
  gap: 8px;
  padding: 4px 0;
  border-radius: 6px;
}

.world-stats__channels-count {
  color: var(--sc-text-secondary);
  font-size: 12px;
}

.world-stats__chevron {
  flex: none;
  margin-left: auto;
  color: var(--sc-text-secondary);
  transition: transform 0.2s ease;
}

.world-stats__chevron.is-open {
  transform: rotate(180deg);
}

.world-stats__channel-body {
  margin-top: 10px;
}

.world-stats__channel-list {
  margin: 0;
  padding: 0;
  list-style: none;
  border: 1px solid var(--sc-border-mute);
  border-radius: 10px;
}

.world-stats__channel + .world-stats__channel {
  border-top: 1px solid var(--sc-border-mute);
}

.world-stats__channel-head {
  gap: 10px;
  padding: 10px 14px;
  border-radius: 10px;
}

.world-stats__channel-head:hover {
  background: var(--sc-bg-hover);
}

.world-stats__channels-toggle:focus-visible,
.world-stats__channel-head:focus-visible {
  outline: 2px solid var(--primary-color, #3388de);
  outline-offset: -2px;
}

.world-stats__channel-name {
  flex: 1 1 auto;
  min-width: 0;
  overflow: hidden;
  color: var(--sc-text-primary);
  font-size: 13px;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.world-stats__channel-tag {
  flex: none;
}

.world-stats__channel-bar {
  flex: 0 0 72px;
  height: 6px;
  overflow: hidden;
  border-radius: 3px;
  background: color-mix(in srgb, var(--sc-text-secondary) 45%, transparent);
}

.world-stats__channel-bar.is-empty {
  background: color-mix(in srgb, var(--sc-text-primary) 6%, transparent);
}

.world-stats__channel-bar-ic {
  display: block;
  height: 100%;
  background: var(--primary-color, #3388de);
}

.world-stats__channel-total {
  flex: none;
  min-width: 64px;
  color: var(--sc-text-primary);
  font-size: 13px;
  font-variant-numeric: tabular-nums;
  text-align: right;
}

.world-stats__channel-detail {
  padding: 4px 14px 16px;
}

@media (prefers-reduced-motion: reduce) {
  .world-stats__fade {
    animation: none;
  }

  .world-stats__chevron {
    transition: none;
  }
}

@media (max-width: 640px) {
  .world-stats__toolbar {
    width: 100%;
    justify-content: space-between;
  }

  .world-stats__channel-head {
    gap: 8px;
    padding: 10px 12px;
  }

  .world-stats__channel-bar {
    display: none;
  }

  .world-stats__channel-detail {
    padding: 4px 12px 14px;
  }
}
</style>
