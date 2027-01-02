<script setup lang="ts">
import { computed, ref } from 'vue';
import { useMessage } from 'naive-ui';
import { ChevronDownOutline, ChevronForwardOutline, CopyOutline } from '@vicons/ionicons5';
import { copyTextWithFallback } from '@/utils/clipboard';
import { channelAppExternalRoutes, type WorldChannelApp } from './channelAppApi';

const props = defineProps<{ app: WorldChannelApp; instanceId: string; busy: boolean }>();
defineEmits<{ retry: [] }>();
const message = useMessage();
const expanded = ref(true);
const routes = computed(() => channelAppExternalRoutes(props.app, props.instanceId));
const methodTypes: Record<string, 'success' | 'info' | 'warning' | 'error'> = {
  GET: 'success', POST: 'info', PUT: 'warning', PATCH: 'warning', DELETE: 'error',
};

const copy = async (text: string) => {
  if (await copyTextWithFallback(text)) message.success('已复制');
  else message.error('复制失败，请手动选择');
};
const copyAll = () => copy(routes.value.map(({ method, url }) => `${method} ${url}`).join('\n'));
</script>

<template>
  <div class="endpoints">
    <div v-if="!app.externalEndpoints" class="toolbar">
      <n-text type="warning">外部 API 读取失败</n-text>
      <n-button size="tiny" :loading="busy" @click="$emit('retry')">重试</n-button>
    </div>
    <n-text v-else-if="!routes.length" depth="3">未注册外部接口</n-text>
    <template v-else>
      <div class="toolbar">
        <n-button text :aria-expanded="expanded" @click="expanded = !expanded">
          <template #icon><n-icon :component="expanded ? ChevronDownOutline : ChevronForwardOutline" /></template>
          外部 API（{{ routes.length }}）
        </n-button>
        <n-text v-if="!app.externalTokenConfigured" type="warning">未配置 Token</n-text>
        <n-button size="tiny" quaternary class="copy-all" @click="copyAll">
          <template #icon><n-icon :component="CopyOutline" /></template>
          复制全部
        </n-button>
      </div>
      <div v-show="expanded">
        <div v-for="route in routes" :key="`${route.method}:${route.path}`" class="route">
          <div class="toolbar">
            <n-tag size="small" :bordered="false" :type="methodTypes[route.method] || 'default'"
              :color="route.method === 'WS' ? { color: '#7044ac', textColor: '#fff' } : undefined">
              {{ route.method }}
            </n-tag>
            <code>{{ route.path }}</code>
            <n-text v-if="!route.approved" type="warning">未授权</n-text>
          </div>
          <code class="url">{{ route.url }}</code>
          <n-button size="small" quaternary title="复制地址" :aria-label="`复制 ${route.method} ${route.path} 地址`" @click="copy(route.url)">
            <template #icon><n-icon :component="CopyOutline" /></template>
          </n-button>
        </div>
      </div>
    </template>
  </div>
</template>

<style scoped>
.endpoints {
  flex: 0 1 100%;
  min-width: 0;
  font-size: 13px;
}
.toolbar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  grid-column: 1 / -1;
}
.copy-all {
  margin-left: auto;
}
.route {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  align-items: center;
  gap: 4px 8px;
  border-top: 1px solid rgba(128, 128, 128, 0.22);
  padding: 8px 0;
}
code {
  overflow-wrap: anywhere;
  white-space: normal;
}
.url {
  font-size: 12px;
  user-select: all;
}
</style>
