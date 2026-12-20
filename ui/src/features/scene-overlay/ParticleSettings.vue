<script setup lang="ts">
import { computed, ref } from 'vue';
import { NButton, NInput, NSelect, NSwitch, NTabPane, NTabs, useDialog } from 'naive-ui';
import type { GlassBackgroundChannelNode } from '@/views/chat/components/glassBackgroundTypes';
import { appliedPreset, hiddenParticles, motion, particleError, particlePresets, particlesEnabled,
  particleWorld, personalParticles, playbackNote, quality, refreshParticles, type Particle } from './particles';
import ParticleEditor from './ParticleEditor.vue';
import ParticleWorld from './ParticleWorld.vue';

defineProps<{ portal: HTMLElement; channelTree?: GlassBackgroundChannelNode[] }>();
const dialog = useDialog();
const tab = ref('world');
const name = ref('');
const savedId = ref('');
const uploading = ref(false);
const saved = computed(() => particlePresets.value.find(p => p.id === savedId.value));
const matching = computed(() => particlePresets.value.find(p => p.name === name.value.trim()));
const options = computed(() => particlePresets.value.map(p => ({ label: p.name, value: p.id })));
const qualityOptions = [{ label: '自动画质', value: 'auto' }, { label: '高画质', value: 'high' }, { label: '节能', value: 'low' }];
const motionOptions = [{ label: '跟随系统', value: 'system' }, { label: '减少动态', value: 'reduced' }, { label: '完整动态', value: 'full' }];
const menu = { class: 'sc-particle-menu' };
function change(items: Particle[]) {
  if (!personalParticles.value.length && items.length) particlesEnabled.value = true;
  personalParticles.value = items;
}
function select(id: string | null) {
  savedId.value = id ?? '';
  name.value = saved.value?.name ?? '';
  if (saved.value) {
    personalParticles.value = saved.value.settings.overlays;
    particlesEnabled.value = true;
  }
}
function save() {
  const id = savedId.value || `local-${Date.now()}`;
  const preset = { id, name: name.value.trim(), settings: { version: 1 as const, overlays: personalParticles.value } };
  particlePresets.value = saved.value ? particlePresets.value.map(p => p.id === id ? preset : p) : [...particlePresets.value, preset];
  savedId.value = id;
}
function remove() {
  const item = saved.value;
  if (!item) return;
  dialog.warning({ title: '删除个人预设', content: `删除「${item.name}」？当前组合会保留。`, positiveText: '删除', negativeText: '取消',
    onPositiveClick: () => { particlePresets.value = particlePresets.value.filter(p => p !== item); select(null); },
  });
}
</script>

<template>
  <div class="fx-settings">
    <label>本机暂时隐藏粒子<NSwitch v-model:value="hiddenParticles" /></label>
    <div class="fx-row">
      <NSelect v-model:value="quality" aria-label="本机画质" size="small" :to="portal" :menu-props="menu" :options="qualityOptions" />
      <NSelect v-model:value="motion" aria-label="本机动态" size="small" :to="portal" :menu-props="menu" :options="motionOptions" />
    </div>
    <small v-if="appliedPreset">{{ particleWorld?.source === 'channel' ? '频道自动应用' : '世界默认' }} · {{ appliedPreset.name }}</small>
    <small v-else>个人设置 · {{ particlesEnabled && personalParticles.length ? '已启用' : '未启用' }}</small>
    <small v-if="playbackNote" role="status">{{ playbackNote }}</small>
    <span v-if="particleError" role="alert">{{ particleError }} <NButton text @click="refreshParticles">重试</NButton></span>
    <NTabs v-model:value="tab" type="segment">
      <NTabPane name="world" tab="世界预设" :disabled="uploading">
        <ParticleWorld v-if="tab === 'world' && particleWorld" :key="`${particleWorld.worldId}:${particleWorld.channelId}`"
          :state="particleWorld" :portal="portal" :channel-tree="channelTree" />
        <small v-else>进入世界后可查看世界预设。</small>
      </NTabPane>
      <NTabPane name="personal" tab="个人特效">
        <div class="fx-row">
          <NInput v-model:value="name" placeholder="个人预设名称" :maxlength="80" />
          <NButton :disabled="!name.trim() || uploading || !personalParticles.length || (!saved && options.length >= 20) || (!!matching && matching.id !== savedId)"
            @click="save">{{ saved ? '更新预设' : '保存预设' }}</NButton>
        </div>
        <label>启用个人特效<NSwitch v-model:value="particlesEnabled" /></label>
        <small v-if="appliedPreset">世界预设优先，个人组合会保留。</small>
        <div v-if="options.length" class="fx-row">
          <NSelect clearable :to="portal" :menu-props="menu" :options="options" :value="saved?.id ?? null"
            placeholder="切换个人预设" :disabled="uploading" @update:value="select" />
          <NButton :disabled="!saved" @click="select(null)">另存</NButton>
          <NButton :disabled="!saved" @click="remove">删除</NButton>
        </div>
        <ParticleEditor :portal="portal" :items="personalParticles" @change="change" @uploading="uploading = $event" />
      </NTabPane>
    </NTabs>
  </div>
</template>

<style scoped>
.fx-settings { display: flex; flex-direction: column; gap: 10px; min-width: 0; }
.fx-settings label, .fx-row { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
.fx-settings small { color: var(--sc-text-secondary); overflow-wrap: anywhere; }
.fx-settings :deep(.n-select), .fx-settings :deep(.n-input) { min-width: 0; }
:global(.v-binder-follower-container:has(.sc-particle-menu)) { z-index: 3300 !important; pointer-events: auto; }
</style>
