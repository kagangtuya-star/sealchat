<template>
  <n-tooltip v-if="!compact || count" :disabled="!!count || disabled || running">
    <template #trigger>
      <span class="update-trigger" :tabindex="count ? undefined : 0" :aria-label="count ? undefined : hint">
        <n-button :size="platform ? 'medium' : 'small'" secondary
          :type="count ? 'warning' : 'default'" :disabled="disabled || !count || running" @click="open()">
          全部更新{{ count ? ` (${count})` : '' }}
        </n-button>
      </span>
    </template>
    {{ hint }}
  </n-tooltip>
  <n-modal v-model:show="visible" preset="card" style="width: min(520px, 94vw)"
    :title="running ? `正在更新 ${completed}/${total}` : finished ? `更新完成，成功 ${completed - failures}，失败 ${failures}` : single ? '更新应用' : `全部更新 (${total})`"
    :closable="!running" :mask-closable="!running" :close-on-esc="!running">
    <p>{{ platform ? '所有引用这些模板的世界将同步更新。' : '本世界所有频道中的对应实例将同步更新。' }}配置和数据保留，新增权限需另行审核。</p>
    <div class="updates">
      <div v-for="row in rows" :key="row.id" class="update-row">
        <span>{{ row.name }} · {{ row.current || '未知版本' }} → {{ row.expected.version || '未知版本' }}</span>
        <n-text :type="row.status === 'failed' ? 'error' : row.status === 'success' ? 'success' : 'default'">
          {{ row.reason ? `跳过：${row.reason}` : row.detail }}
        </n-text>
      </div>
    </div>
    <template #footer>
      <n-space justify="end">
        <n-button :disabled="running" @click="visible = false">{{ finished ? '关闭' : '取消' }}</n-button>
        <n-button v-if="!finished || failures" type="primary" :loading="running" @click="run">
          {{ finished ? `重试失败项 (${failures})` : '确认更新' }}
        </n-button>
      </n-space>
    </template>
  </n-modal>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue';
import { channelAppApi, channelAppErrorMessage, platformAppTemplateApi, type WorldChannelApp } from './channelAppApi';
import { batchHint, updatePlan, type UpdateTarget } from './appUpdates';

const props = defineProps<{
  targets: UpdateTarget[];
  worldId?: string;
  channelId?: string;
  platform?: boolean;
  compact?: boolean;
  disabled?: boolean;
  sourceHint?: string;
}>();
const emit = defineEmits<{ updated: [app: WorldChannelApp]; refresh: []; visibility: [visible: boolean] }>();
const count = computed(() => updatePlan(props.targets).filter(row => !row.reason).length);
const hint = computed(() => props.sourceHint || batchHint(props.targets));
const rows = ref<ReturnType<typeof updatePlan>>([]);
const total = computed(() => rows.value.filter(row => !row.reason).length);
const failures = computed(() => rows.value.filter(row => row.status === 'failed').length);
const completed = computed(() => rows.value.filter(row => row.status === 'success').length + failures.value);
const visible = ref(false);
const single = ref(false);
const running = ref(false);
const finished = ref(false);
let generation = 0;
function reset() {
  generation++;
  visible.value = running.value = false;
}
watch(() => [props.worldId, props.channelId], reset);
watch(visible, value => emit('visibility', value));
onBeforeUnmount(reset);

function open(id?: string) {
  if (running.value || props.disabled) return;
  rows.value = updatePlan(props.targets, id);
  if (!total.value) return;
  single.value = !!id;
  finished.value = false;
  visible.value = true;
}
defineExpose({ open });

async function run() {
  if (running.value || (!props.platform && !props.worldId)) return;
  const token = ++generation;
  running.value = true;
  finished.value = false;
  const queue = rows.value.filter(row => !row.reason && row.status !== 'success');
  for (const row of queue) {
    row.status = 'waiting';
    row.detail = '等待中';
  }
  async function worker() {
    while (token === generation) {
      const row = queue.shift();
      if (!row) return;
      row.status = 'running';
      row.detail = '更新中';
      const payload = { expected: row.expected, batchUpdate: !single.value, useMirror: true };
      try {
        if (props.platform) {
          await platformAppTemplateApi.updateFromUrl(row.id, payload);
        } else {
          const app = await channelAppApi.updateFromUrl(props.worldId!, row.id, payload);
          if (token !== generation) return;
          emit('updated', app);
          if (app.readiness === 'pending' || app.readiness === 'limited') row.detail = '已更新，待审核权限';
        }
        row.status = 'success';
        if (row.detail === '更新中') row.detail = '已更新';
      } catch (error) {
        row.status = 'failed';
        row.detail = channelAppErrorMessage(error, '更新失败');
      }
    }
  }
  await Promise.all([worker(), worker()]);
  if (token !== generation) return;
  running.value = false;
  finished.value = true;
  emit('refresh');
}
</script>

<style scoped>
.update-trigger { display: inline-flex; }
.update-trigger :deep(button:disabled) { pointer-events: none; }
.updates { max-height: 48vh; overflow: auto; }
.update-row { display: flex; flex-wrap: wrap; justify-content: space-between; gap: 4px 12px; padding: 8px 0; overflow-wrap: anywhere; }
</style>
