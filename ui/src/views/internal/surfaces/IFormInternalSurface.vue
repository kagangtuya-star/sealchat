<script setup lang="ts">
import { computed, onBeforeUnmount, watch } from 'vue';
import { useRoute } from 'vue-router';
import type { ChannelIForm } from '@/types/iform';
import { useIFormStore } from '@/stores/iform';
import IFormEmbedFrame from '@/components/iform/IFormEmbedFrame.vue';
import { resolveWebPresentation } from '@/features/web-presentation/webPresentation';
import type { WebViewportState } from '@/features/web-presentation/viewportHost';

const props = defineProps<{
  resourceId: string;
  worldId: string;
  channelId: string;
  /** 上层宿主的视口信息；越界由上层窗口完成，这里只转交给网页。 */
  hostViewport?: WebViewportState | null;
}>();

const emit = defineEmits<{
  ready: [];
  unavailable: [message: string];
  error: [message: string];
}>();

const iformStore = useIFormStore();
// 作为独立页面打开时没有宿主，链接上的 transparent 只影响本页外壳。
const route = useRoute();
const viewport = computed<WebViewportState>(() => props.hostViewport ?? {
  insets: { left: 0, top: 0, right: 0, bottom: 0 }, bleed: 0, transparent: route.query.transparent === '1', interactive: true,
});
const look = resolveWebPresentation();
const form = computed<ChannelIForm | null>(() => (
  (iformStore.formsByChannel[props.channelId] || []).find(item => item.id === props.resourceId) || null
));
let taskEpoch = 0;
let resourceReady = false;

iformStore.bootstrap();

watch(
  () => [props.resourceId, props.channelId] as const,
  async ([resourceId, channelId]) => {
    const epoch = ++taskEpoch;
    resourceReady = false;
    try {
      await iformStore.ensureForms(channelId);
      if (epoch !== taskEpoch) return;
      const matched = form.value;
      if (!matched) {
        emit('unavailable', 'IForm 不存在或当前用户不可见');
        return;
      }
      resourceReady = true;
      emit('ready');
    } catch (error: any) {
      if (epoch !== taskEpoch) return;
      emit('error', error?.response?.data?.error || error?.message || 'IForm 加载失败');
    }
  },
  { immediate: true },
);

watch(form, (nextForm, previousForm) => {
  if (!resourceReady || !previousForm || nextForm) return;
  resourceReady = false;
  emit('unavailable', 'IForm 已删除或当前用户不可见');
});

onBeforeUnmount(() => { taskEpoch += 1; });
</script>

<template>
  <IFormEmbedFrame
    v-if="form"
    class="iform-internal-surface"
    :form="form"
    :channel-id="channelId"
    :enable-channel-embed="true"
    :presentation="look"
    :inherited-viewport="viewport"
  />
</template>

<style scoped>
.iform-internal-surface {
  width: 100%;
  height: 100%;
  border: 0;
  border-radius: 0;
}
</style>
