<script setup lang="ts">
import { computed, ref } from 'vue';
import { NButton, NInput, NSelect, NSwitch, useDialog } from 'naive-ui';
import { foregroundWorld } from '@/composables/useWorldGlassBackground';
import GlassBackgroundEditor from '@/views/chat/components/GlassBackgroundEditor.vue';
import { personal, saved, updatePersonal, resetPersonal } from './foreground';

defineProps<{ portal: HTMLElement; channelId?: string; worldId?: string }>();
const { worldGlassState } = foregroundWorld;
const dialog = useDialog();
const name = ref('');
const uploading = ref(false);
const options = computed(() => saved.value.map(item => ({ label: item.name, value: item.name })));
const existing = computed(() => saved.value.find(item => item.name === name.value.trim()));
function select(value: string) {
  const item = saved.value.find(p => p.name === value);
  if (!item) return;
  name.value = value;
  updatePersonal({ ...item.settings, enabled: true });
}
function save() {
  const item = { name: name.value.trim(), settings: personal.value };
  if (!item.name || !item.settings.attachmentId || uploading.value) return;
  if (existing.value) saved.value = saved.value.map(p => p.name === item.name ? item : p);
  else if (saved.value.length < 20) saved.value = [...saved.value, item];
}
function remove() {
  const item = existing.value;
  if (!item) return;
  dialog.warning({ title: '删除个人预设', content: `删除“${item.name}”？当前前景将保留。`, positiveText: '删除', negativeText: '取消',
    onPositiveClick: () => { saved.value = saved.value.filter(p => p !== item); name.value = ''; },
  });
}
</script>

<template>
  <div class="preset-row">
    <NInput v-model:value="name" :maxlength="80" placeholder="个人预设名称" />
    <NButton :disabled="uploading || !name.trim() || !personal.attachmentId || (!existing && saved.length >= 20)" @click="save">{{ existing ? '更新预设' : '保存预设' }}</NButton>
  </div>
  <span v-if="worldGlassState?.enabled && worldGlassState.preset">世界预设「{{ worldGlassState.preset.name }}」生效中，个人设置会保留。</span>
  <label>启用玻璃前景<NSwitch :value="personal.enabled" @update:value="updatePersonal({enabled: $event})" /></label>
  <div v-if="options.length" class="preset-row">
    <NSelect :to="portal" :menu-props="{ class: 'sc-glass-popup-menu' }" :value="existing?.name || null" :options="options" :disabled="uploading" placeholder="切换个人预设" @update:value="select" />
    <NButton :disabled="!existing" @click="remove">删除</NButton>
  </div>
  <GlassBackgroundEditor :key="worldId" :settings="personal" :portal="portal" :upload-channel-id="channelId" @update="updatePersonal" @uploading="uploading = $event" />
  <NButton size="small" @click="resetPersonal">恢复默认参数</NButton>
</template>

<style scoped>
label, .preset-row { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
span { overflow-wrap: anywhere; }
</style>
