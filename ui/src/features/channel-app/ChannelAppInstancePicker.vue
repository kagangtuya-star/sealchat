<template>
  <n-modal
    :show="!!request"
    preset="card"
    title="选择应用实例"
    style="width: min(480px, 96vw)"
    :mask-closable="!busy"
    @update:show="(value: boolean) => !value && finish(null)"
  >
    <div class="channel-app-picker" data-sc-ui="app-instance-picker">
      <p class="channel-app-picker__muted">
        <strong>{{ sourceName }}</strong> 请求使用应用 <code>{{ request?.appId }}</code> 的一个实例。选择后，它会以你的身份、在你的权限范围内访问该实例。
      </p>
      <n-spin :show="loading">
        <n-radio-group v-model:value="selected" class="channel-app-picker__list">
          <n-radio v-for="item in candidates" :key="item.instanceId" :value="item.instanceId" class="channel-app-picker__item">
            <span>{{ item.name || item.instanceId }}</span>
            <n-tag size="tiny" :bordered="false">{{ item.scope === 'world' ? '整个世界' : '单个频道' }}</n-tag>
          </n-radio>
        </n-radio-group>
        <n-empty v-if="!loading && !candidates.length" size="small" description="没有你可以访问的实例" />
      </n-spin>
      <n-checkbox v-if="saveOption" v-model:checked="remember">
        记住选择（别名 <code>{{ saveOption.alias }}</code>{{ saveOption.level === 'instance' ? '，对此应用实例的所有成员生效，需要管理员权限' : '，仅对我生效' }}）
      </n-checkbox>
      <p v-if="error" class="channel-app-picker__warn">{{ error }}</p>
      <div class="channel-app-picker__footer">
        <n-button size="small" :disabled="busy" @click="finish(null)">取消</n-button>
        <n-button size="small" type="primary" :loading="busy" :disabled="!selected" @click="confirm">确定</n-button>
      </div>
    </div>
  </n-modal>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import type { ChannelAppInteropPicker } from '@/bridge/channelExtensionContext';

type PickerRequest = Parameters<ChannelAppInteropPicker>[0];
type PickerResult = Awaited<ReturnType<ChannelAppInteropPicker>>;
type Candidate = { appId: string; instanceId: string; name?: string; scope?: string };

// The picker only lists instances the server returned for this user; the
// app frame never sees the list unless the user confirms one of them.
const props = defineProps<{ sourceName?: string }>();
const request = ref<PickerRequest | null>(null);
const candidates = ref<Candidate[]>([]);
const selected = ref<string | null>(null);
const remember = ref(false);
const loading = ref(false);
const busy = ref(false);
const error = ref('');
let resolveRequest: ((value: PickerResult) => void) | null = null;

const sourceName = computed(() => props.sourceName || '当前应用');
const saveOption = computed(() => request.value?.save || null);

const finish = (value: PickerResult) => {
  const resolve = resolveRequest;
  resolveRequest = null;
  request.value = null;
  resolve?.(value);
};

watch(request, async (current) => {
  candidates.value = [];
  selected.value = null;
  remember.value = false;
  error.value = '';
  if (!current) return;
  loading.value = true;
  try {
    const items = await current.list();
    if (request.value !== current) return;
    const entry = items.find((item: any) => item?.appId === current.appId);
    candidates.value = Array.isArray(entry?.instances) ? entry.instances : [];
    if (candidates.value.length === 1) selected.value = candidates.value[0].instanceId;
  } catch (cause: any) {
    if (request.value === current) error.value = cause?.message || '无法读取实例列表';
  } finally {
    if (request.value === current) loading.value = false;
  }
});

const confirm = async () => {
  const current = request.value;
  const instanceId = selected.value;
  if (!current || !instanceId) return;
  if (remember.value && current.save) {
    busy.value = true;
    try {
      await current.bind(current.save.alias, instanceId, current.save.level);
    } catch (cause: any) {
      error.value = `保存选择失败：${cause?.message || cause}`;
      return;
    } finally {
      busy.value = false;
    }
  }
  finish({ appId: current.appId, instanceId });
};

/** ChannelAppInteropPicker for the embed host; one request at a time. */
const pick: ChannelAppInteropPicker = (next) => {
  if (resolveRequest) finish(null);
  return new Promise<PickerResult>((resolve) => {
    resolveRequest = resolve;
    request.value = next;
  });
};

defineExpose({ pick, cancel: () => finish(null) });
</script>

<style scoped>
.channel-app-picker {
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.channel-app-picker__list {
  display: flex;
  flex-direction: column;
  gap: 6px;
}
.channel-app-picker__item :deep(.n-radio__label) {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}
.channel-app-picker__muted {
  margin: 0;
  font-size: 12px;
  color: var(--sc-text-secondary);
}
.channel-app-picker__warn {
  margin: 0;
  font-size: 12px;
  color: var(--sc-color-warning, #d97706);
}
.channel-app-picker__footer {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}
</style>
