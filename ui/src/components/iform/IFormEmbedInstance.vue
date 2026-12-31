<template>
  <teleport v-if="host && form" :to="host">
    <IFormEmbedFrame :form="form" :enable-channel-embed="true" :channel-id="iform.visibleChannelId" :presentation="look" />
  </teleport>
</template>

<script setup lang="ts">
import { computed } from 'vue';
import { useIFormStore } from '@/stores/iform';
import IFormEmbedFrame from './IFormEmbedFrame.vue';
import type { ChannelIForm } from '@/types/iform';
import { useIFormPresentation } from './useIFormPresentation';

const props = defineProps<{
  windowId: string;
}>();

const iform = useIFormStore();
iform.bootstrap();

const formId = computed(() => iform.getWindowFormId(props.windowId));
const host = computed<HTMLElement | null>(() => iform.resolveEmbedHost(props.windowId));
const form = computed<ChannelIForm | undefined>(() => {
  if (!formId.value) {
    return undefined;
  }
  return iform.getForm(iform.visibleChannelId, formId.value);
});
const presentation = useIFormPresentation();
const look = computed(() => presentation.resolve(form.value, iform.getFloatingState(props.windowId) ? 'floating' : 'panel'));
</script>
