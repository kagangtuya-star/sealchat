<script setup lang="ts">
import { computed, defineAsyncComponent, onBeforeUnmount, ref } from 'vue';
import { NButton, NIcon, NInput, NSwitch, useMessage } from 'naive-ui';
import { ArrowDown, ArrowUp, Copy, Photo, Plus, Stack2, Trash } from '@vicons/tabler';
import { api } from '@/stores/_config';
import { getUploadTimeoutMs } from '@/utils/uploadTimeout';
import { prepareTheaterMediaUpload } from '@/views/theater/stage/theater-media-upload';
import { createSceneOverlayBinding, getSceneOverlayEffect } from '@/views/theater/overlays/scene-overlay-registry';
import { registerBuiltInSceneOverlayEffects } from '@/views/theater/overlays/effects';
import { getSceneOverlayPreset, instantiateSceneOverlayPreset } from '@/views/theater/overlays/presets/scene-overlay-preset-registry';
import type { StageSceneOverlayBinding } from '@/views/theater/shared/stage-types';
import EffectCatalog from '@/views/theater/overlays/SceneOverlayEffectCatalog.vue';
import Inspector from '@/views/theater/overlays/SceneOverlayInspector.vue';
import { maxEffects, normalizeParticles, type Particle, type ParticleMedia } from './particles';

registerBuiltInSceneOverlayEffects();
const PresetCatalog = defineAsyncComponent(() => import('@/views/theater/overlays/SceneOverlayPresetCatalog.vue'));
const props = defineProps<{ portal: HTMLElement; items: Particle[]; worldId?: string }>();
const emit = defineEmits<{ change: [items: Particle[], presetName?: string]; uploading: [busy: boolean] }>();
const message = useMessage();
const selected = ref('');
const catalog = ref<'effects' | 'presets' | ''>('');
const query = ref('');
const file = ref<HTMLInputElement>();
const busy = ref(false);
const full = computed(() => props.items.length >= maxEffects);
const mediaFull = computed(() => props.items.filter(item => item.media).length >= 3);
const current = computed(() => props.items.find(item => item.id === selected.value));
const inspector = computed<StageSceneOverlayBinding | undefined>(() => {
  const b = current.value;
  return b && { ...b, layer: 'aboveCharacters', media: b.media && {
    resourceId: b.media.attachmentId, mimeType: b.media.mimeType,
  } };
});

function append(items: Particle[], replace = false, presetName?: string) {
  const next = replace ? items : [...props.items, ...items];
  if (next.length > maxEffects || next.filter(item => item.media).length > 3) return;
  emit('change', next, presetName);
  selected.value = items[0]?.id ?? '';
  catalog.value = query.value = '';
}
function edit(item: Particle) {
  emit('change', props.items.map(b => b.id === item.id ? item : b));
}
function update({ layer: _, media: _media, ...item }: StageSceneOverlayBinding) {
  if (current.value?.id === item.id) edit({ ...item, media: current.value.media });
}
function move(index: number, delta: number) {
  const next = props.items.slice();
  next.splice(index + delta, 0, ...next.splice(index, 1));
  emit('change', next);
}
function duplicate(item: Particle) {
  append([{ ...item, id: createSceneOverlayBinding(item.effectId).id }]);
}
function remove(id: string) {
  emit('change', props.items.filter(item => item.id !== id));
}
let replaceId = '';
const controller = new AbortController();
onBeforeUnmount(() => controller.abort());
function choose(id = '') {
  replaceId = id;
  file.value?.click();
}
async function upload() {
  const input = file.value;
  const source = input?.files?.[0];
  if (!source || !input || busy.value) return;
  input.value = '';
  const target = replaceId;
  busy.value = true;
  emit('uploading', true);
  try {
    const body = new FormData();
    body.append('file', await prepareTheaterMediaUpload(source));
    const { data } = await api.post<ParticleMedia>('api/v1/scene-overlay/media', body, {
      params: { worldId: props.worldId }, timeout: getUploadTimeoutMs(), signal: controller.signal,
    });
    if (controller.signal.aborted) return;
    if (target) {
      const item = props.items.find(b => b.id === target);
      if (item) edit({ ...item, media: data });
    } else {
      const { layer: _, ...binding } = createSceneOverlayBinding('custom.media');
      append([{ ...binding, name: source.name.slice(0, 128), media: data }]);
    }
  } catch (err) {
    if (!controller.signal.aborted) message.error((err as { response?: { data?: { message?: string } } }).response?.data?.message ||
      (err instanceof Error ? err.message : '素材上传失败'));
  } finally {
    busy.value = false;
    if (!controller.signal.aborted) emit('uploading', false);
  }
}
</script>

<template>
  <div class="fx-editor">
    <div class="fx-tools">
      <NButton size="small" secondary type="primary" :disabled="full || busy" @click="catalog = catalog === 'effects' ? '' : 'effects'">
        <template #icon><NIcon><Plus /></NIcon></template>添加效果
      </NButton>
      <NButton size="small" :disabled="busy" @click="catalog = catalog === 'presets' ? '' : 'presets'">
        <template #icon><NIcon><Stack2 /></NIcon></template>内置预设
      </NButton>
      <NButton size="small" :disabled="full || mediaFull" :loading="busy" @click="choose()">
        <template #icon><NIcon><Photo /></NIcon></template>素材
      </NButton>
      <input ref="file" hidden type="file" accept=".jpg,.jpeg,.png,.apng,.webp,.gif,.webm" @change="upload" />
    </div>
    <template v-if="catalog === 'effects'">
      <NInput v-model:value="query" clearable size="small" placeholder="搜索效果或分类" />
      <EffectCatalog :search="query.trim()" @add="item => append(normalizeParticles([item]))" />
    </template>
    <PresetCatalog v-else-if="catalog === 'presets'" built-in-only :maximum-overlay-count="maxEffects"
      :current-overlay-count="items.length" @close="catalog = ''"
      @apply="(id, mode) => append(normalizeParticles(instantiateSceneOverlayPreset(id)), mode === 'replace', getSceneOverlayPreset(id)?.name)" />
    <template v-else>
      <small>{{ items.length ? `效果组合 · ${items.length}/${maxEffects}` : '当前组合暂无效果' }}</small>
      <div v-for="(item, index) in items" :key="item.id" class="fx-line" :class="{ selected: selected === item.id }">
        <NSwitch size="small" :aria-label="`启用${item.name}`" :value="item.enabled" @update:value="enabled => edit({ ...item, enabled })" />
        <button class="fx-name" :aria-expanded="selected === item.id" :title="item.name" @click="selected = selected === item.id ? '' : item.id">
          {{ item.name || getSceneOverlayEffect(item.effectId)?.name || item.effectId }}
        </button>
        <NButton quaternary circle size="tiny" title="上移" aria-label="上移" :disabled="!index" @click="move(index, -1)"><NIcon><ArrowUp /></NIcon></NButton>
        <NButton quaternary circle size="tiny" title="下移" aria-label="下移" :disabled="index === items.length - 1" @click="move(index, 1)"><NIcon><ArrowDown /></NIcon></NButton>
        <NButton quaternary circle size="tiny" title="复制" aria-label="复制" :disabled="full || (!!item.media && mediaFull) || !getSceneOverlayEffect(item.effectId)" @click="duplicate(item)"><NIcon><Copy /></NIcon></NButton>
        <NButton quaternary circle size="tiny" title="删除" aria-label="删除" @click="remove(item.id)"><NIcon><Trash /></NIcon></NButton>
      </div>
      <Inspector v-if="inspector" :key="inspector.id" :portal="portal" :binding="inspector" :can-edit="!busy"
        :definition="getSceneOverlayEffect(inspector.effectId)" @update="update" @remove="remove(inspector.id)" @replace-media="choose(inspector.id)" />
    </template>
  </div>
</template>

<style scoped>
.fx-editor { --theater-border: var(--sc-border-mute); --theater-panel: var(--sc-bg-elevated); --theater-panel-muted: var(--sc-bg-page); display: grid; grid-template-columns: minmax(0,1fr); gap: 6px; }
.fx-tools, .fx-line { display: flex; align-items: center; gap: 4px; }
.fx-tools { flex-wrap: wrap; gap: 6px; margin-bottom: 6px; }
.fx-line { padding: 4px 6px; border: 1px solid var(--sc-border-mute); border-radius: 6px; }
.fx-line.selected { border-color: var(--sc-primary-color, currentColor); background: var(--sc-bg-page); }
.fx-name { padding: 5px; text-align: left; border: none; color: inherit; background: none; cursor: pointer; min-width: 0; flex: 1; overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
.fx-editor :deep(.scene-overlay-preset-catalog__list) { grid-template-columns: minmax(0,1fr); }
.fx-editor :deep(.scene-overlay-preset-catalog__header) { grid-template-columns: auto minmax(0,1fr) auto; }
.fx-editor :deep(.scene-overlay-inspector__angle-inputs) { grid-template-columns: minmax(0,1fr) 92px; }
.fx-editor :deep(.scene-overlay-inspector__form > label), .fx-editor :deep(.scene-overlay-preset-catalog__copy p) { font-size: 12px; }
.fx-editor :deep(.scene-overlay-inspector__title small) { display: none; }
:global(.sc-screen-overlay:has(.fx-editor) .v-binder-follower-container:has(.n-color-picker-panel)) { pointer-events: auto; }
</style>
