<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue';
import { NButton, NInput, NSelect, NSwitch, useDialog, useMessage } from 'naive-ui';
import { useChatStore } from '@/stores/chat';
import { api } from '@/stores/_config';
import type { GlassBackgroundChannelNode } from '@/views/chat/components/glassBackgroundTypes';
import { invalidateParticles, normalizeParticles, particleBase, particlePreview, refreshParticles,
  type Particle, type ParticleManagement, type ParticlePreset, type ParticleState } from './particles';
import ParticleEditor from './ParticleEditor.vue';

const props = defineProps<{ portal: HTMLElement; state: ParticleState; channelTree?: GlassBackgroundChannelNode[]; initial?: string; references?: (id: string) => string[] }>();
let initial = props.initial;
const chat = useChatStore();
const dialog = useDialog();
const message = useMessage();
const world = props.state.worldId;
const base = particleBase(world);
const management = shallowRef<ParticleManagement>();
const draftId = ref('');
const name = ref('');
const rules = shallowRef<Pick<ParticlePreset, 'id' | 'name'>>();
const enabled = ref(false);
const channels = ref<string[]>([]);
const busy = ref(false);
const uploading = ref(false);
const error = ref('');
let draftRevision = 0;
let alive = true;
let generation = 0;
const options = computed(() => {
  const result: { label: string; value: string }[] = [];
  function visit(nodes: GlassBackgroundChannelNode[], indent = '') {
    for (const node of nodes) {
      if (node.id && !node.isPrivate && node.permType?.toLowerCase() !== 'private') {
        result.push({ label: indent + (node.name || node.id), value: node.id });
      }
      if (node.children) visit(node.children, indent + '· ');
    }
  }
  visit(props.channelTree ?? chat.channelTreeByWorld[world] ?? []);
  return result;
});
function cancel() {
  particlePreview.value = null;
  rules.value = undefined;
  uploading.value = false;
}
onBeforeUnmount(() => { alive = false; generation++; cancel(); });
async function load() {
  const token = ++generation;
  if (!props.state.canManage) { cancel(); management.value = undefined; return; }
  try {
    const { data } = await api.get<ParticleManagement>(`${base}/presets`);
    if (token !== generation) return;
    management.value = data;
    const selected = initial && data.presets.find(p => p.id === initial);
    if (selected) { initial = ''; edit(selected); }
    error.value = '';
  } catch { if (token === generation) error.value = '预设列表加载失败'; }
}
watch([() => props.state.revision, () => props.state.canManage], load, { immediate: true });
function edit(preset: ParticlePreset) {
  draftRevision = management.value!.state.revision;
  draftId.value = preset.id;
  name.value = preset.name;
  particlePreview.value = normalizeParticles(preset.settings.overlays);
}
function createPreset() {
  if (!management.value || busy.value) return;
  const names = new Set(management.value.presets.map(p => p.name));
  let index = 1;
  while (names.has(`新预设${index}`)) index++;
  draftRevision = management.value.state.revision;
  draftId.value = '';
  name.value = `新预设${index}`;
  particlePreview.value = [];
  save(true);
}
function change(items: Particle[], presetName?: string) {
  particlePreview.value = items;
  if (presetName) {
    name.value = presetName;
    save(true);
  }
}
async function editRules(preset: Pick<ParticlePreset, 'id' | 'name'>) {
  draftRevision = management.value!.state.revision;
  rules.value = preset;
  const existing = management.value!.triggers.filter(t => t.presetId === preset.id);
  enabled.value = existing.some(t => t.enabled);
  channels.value = existing.map(t => t.triggerKey);
  if (!props.channelTree && !chat.channelTreeReady[world]) {
    try { await chat.channelList(world, false, { autoSwitch: false, preserveCurrentChannel: true, refreshUnread: false }); }
    catch { if (alive) message.error('频道列表加载失败'); }
  }
}
async function mutate(method: 'post' | 'patch' | 'delete' | 'put', path: string, body?: object,
  expectedRevision = management.value?.state.revision, keepEditing = false) {
  if (!alive || !props.state.canManage || busy.value || expectedRevision === undefined) return;
  busy.value = true;
  try {
    const { data } = await api.request<{ revision: number; preset?: ParticlePreset }>({ method, url: base + path, data: body, params: { expectedRevision } });
    invalidateParticles(world, data.revision);
    if (!alive) return;
    if (keepEditing && data.preset) {
      draftId.value = data.preset.id;
      draftRevision = data.revision;
      message.success(`已保存「${data.preset.name}」`);
    } else cancel();
    if (props.references) await load();
  } catch (err) {
    if (!alive) return;
    const response = (err as { response?: { status: number; data?: { message?: string } } }).response;
    message.error(response?.data?.message || '世界预设操作失败');
    if (response?.status === 409 || response?.status === 403) void refreshParticles();
  } finally { busy.value = false; }
}
function save(keepEditing = false) {
  const id = draftId.value;
  void mutate(id ? 'patch' : 'post', id ? `/presets/${encodeURIComponent(id)}` : '/presets',
    { name: name.value.trim(), settings: { version: 1, overlays: particlePreview.value } }, draftRevision, keepEditing);
}
function remove(p: ParticlePreset) {
  const refs = props.references?.(p.id);
  if (refs?.length) { message.warning(`仍被引用：${refs.join('、')}`); return; }
  const revision = management.value?.state.revision;
  dialog.warning({ title: '删除世界预设', content: `删除「${p.name}」及其频道规则？`, positiveText: '删除', negativeText: '取消',
    onPositiveClick: () => mutate('delete', `/presets/${encodeURIComponent(p.id)}`, undefined, revision) });
}
</script>

<template>
  <small v-if="!state.canManage">{{ state.preset ? `${state.preset.settings.overlays.length} 个效果` : '世界未启用粒子特效' }}</small>
  <template v-else>
    <div v-if="particlePreview" class="actions">
      <NButton :loading="busy" :disabled="uploading || !name.trim() || !particlePreview.length" @click="save()">保存</NButton>
      <NButton :disabled="busy" @click="cancel">取消</NButton>
    </div>
    <div v-else-if="rules" class="actions">
      <NButton :loading="busy" :disabled="channels.length > 100"
        @click="mutate('put', rules.id ? `/presets/${encodeURIComponent(rules.id)}/channel-triggers` : '/off-channels', { channelIds: channels, enabled }, draftRevision)">保存</NButton>
      <NButton :disabled="busy" @click="cancel">取消</NButton>
    </div>
    <span v-if="error" role="alert">{{ error }} <NButton text @click="load">重试</NButton></span>
    <template v-if="particlePreview">
      <strong>仅本机预览</strong>
      <NInput v-model:value="name" :disabled="busy" placeholder="世界预设名称" :maxlength="80" />
      <ParticleEditor :inert="busy" :portal="portal" :items="particlePreview" :world-id="world"
        @change="change" @uploading="uploading = $event" />
    </template>
    <template v-else-if="rules">
      <strong>{{ rules.name }} · 自动应用</strong>
      <label>启用规则 <NSwitch v-model:value="enabled" /></label>
      <NSelect v-if="enabled" v-model:value="channels" multiple filterable :options="options" placeholder="选择频道" :to="portal"
        :menu-props="{ class: 'sc-particle-menu' }" />
      <small v-if="enabled">最多 100 个频道，所选频道已有的粒子规则会被替换。</small>
    </template>
    <template v-else-if="management">
      <div class="actions">
        <NButton size="small" :disabled="busy || management.presets.length >= 20" @click="createPreset">新建预设</NButton>
        <NButton size="small" :disabled="busy" @click="editRules({ id: '', name: '关闭粒子' })">指定频道关闭</NButton>
        <NButton size="small" :disabled="busy || !management.state.enabled" @click="mutate('post', '/disable')">停用世界特效</NButton>
      </div>
      <section v-for="p in management.presets" :key="p.id">
        <strong>{{ p.name }}</strong>
        <small>{{ p.settings.overlays.length }} 个效果 · {{ management.triggers.filter(t => t.presetId === p.id).length }} 个频道</small>
        <div class="actions">
          <NButton size="small" secondary type="primary" :disabled="busy || (state.enabled && state.activePresetId === p.id)"
            @click="mutate('post', '/activate', { presetId: p.id })">{{ state.enabled && state.activePresetId === p.id ? '世界默认' : '设为世界默认' }}</NButton>
          <NButton size="small" :disabled="busy" @click="edit(p)">编辑</NButton>
          <NButton size="small" :disabled="busy" @click="editRules(p)">频道规则</NButton>
          <NButton size="small" text type="error" :disabled="busy" @click="remove(p)">删除</NButton>
        </div>
      </section>
    </template>
  </template>
</template>

<style scoped>
.actions { display: flex; gap: 8px; flex-wrap: wrap; }
section { display: grid; gap: 6px; border-top: 1px solid var(--sc-border-mute); padding-top: 10px; }
strong { overflow-wrap: anywhere; }
small { color: var(--sc-text-secondary); }
</style>
