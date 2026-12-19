<script setup lang="ts">
import { computed, ref } from 'vue'
import { NButton, NEmpty, NIcon, NInput, NSpin } from 'naive-ui'
import { Check, Edit, EyeOff, PlayerPause, PlayerPlay, PlayerSkipForward, PlayerStop, Refresh, Star, X } from '@vicons/tabler'
import { useUserStore } from '@/stores/user'
import { resolveAttachmentUrl } from '@/composables/useAttachmentResolver'
import { theaterEffectConfigFromObject } from '@/views/theater/effects/theater-effect-types'
import { isLayer, labels, layers, sequenceIssue, templateIssue, type Catalog, type Layer, type ResourceKind } from './composition'
import type { WorldPresentationLiveControl } from './world-presentation-runtime'

const props = defineProps<{
  worldId: string
  live: WorldPresentationLiveControl
  catalog: Catalog
  defaults: Record<Layer, { id: string; name: string; source: string }>
  compact: boolean
}>()
const emit = defineEmits<{ edit: [kind: ResourceKind, id: string]; capture: []; reload: [] }>()
const search = ref('')
const filter = ref<'all' | 'favorites' | ResourceKind>('all')
const kinds: ResourceKind[] = ['template', ...layers, 'effect', 'sequence']
const pending = ref(new Set<string>())
const favoriteKey = `sealchat.presentation.favorites.v1:${useUserStore().info.id}:${props.worldId}`
const favorites = ref(new Set<string>())
const failedImages = ref(new Set<string>())
try {
  const stored: unknown = JSON.parse(localStorage.getItem(favoriteKey) || '[]')
  if (Array.isArray(stored)) favorites.value = new Set(stored.filter(item => typeof item === 'string'))
} catch { /* Browser storage is optional. */ }
function star(key: string) {
  if (favorites.value.has(key)) favorites.value.delete(key)
  else favorites.value.add(key)
  try { localStorage.setItem(favoriteKey, JSON.stringify([...favorites.value])) } catch { /* Keep the session selection. */ }
}
const scene = computed(() => props.live.scene)
const progress = computed(() => scene.value?.progress)
const template = computed(() => props.live.config?.templates?.find(t => t.id === scene.value?.templateId))
const sequence = computed(() => props.live.config?.sequences.find(s => s.id === progress.value?.id))
const sourceLabels: Record<string, string> = { template: '模板', manual: '手动', sequence: '序列', 'sequence-template': '序列模板' }
function current(k: Layer) {
  const l = scene.value?.layers[k]
  return l ? { id: l.presetId || '', name: l.preset?.name || '已关闭', source: sourceLabels[l.source] } : props.defaults[k]
}
interface Row { id: string; name: string; meta?: string; issue?: string; image?: string; active: boolean }
function rows(kind: ResourceKind): Row[] {
  const c = props.live.config
  if (!c) return []
  if (kind === 'template') return (c.templates || []).map(t => ({
    id: t.id, name: t.name, issue: templateIssue(t, c, props.catalog),
    meta: [...layers.filter(k => t.layers[k].mode !== 'keep').map(k => labels[k]), ...(t.entryEffects.length ? [`${t.entryEffects.length} 个入场特效`] : [])].join(' · '),
    active: t.id === template.value?.id && !scene.value?.adjusted,
  }))
  if (kind === 'sequence') return c.sequences.map(s => ({
    id: s.id, name: s.name, issue: sequenceIssue(s, c, props.catalog), active: s.id === progress.value?.id,
    meta: [`${s.steps.length} 步 × ${s.loopCount}`, ...s.triggers.flatMap(t => t.type === 'message' ? t.keywords : [])].join(' · '),
  }))
  if (kind === 'effect') return c.effects.map(e => {
    const effect = theaterEffectConfigFromObject(e)
    return { id: e.id, name: e.name || '未命名特效', active: props.live.activeEffects.includes(e.id),
      issue: e.visible ? '' : '已停用', meta: [`${effect.durationMs / 1000} 秒`, ...effect.keywords].join(' · ') }
  })
  return props.catalog[kind].map(p => ({
    id: p.id, name: p.name, active: current(kind).id === p.id,
    image: 'attachmentId' in p ? p.settings.mimeType === 'video/webm' ? p.settings.fallbackAttachmentId : p.attachmentId : undefined,
    meta: 'settings' in p && 'overlays' in p.settings ? `${p.settings.overlays.length} 个效果` : '',
  }))
}
const groups = computed(() => {
  const q = search.value.trim().toLowerCase()
  return kinds.filter(k => filter.value === 'all' || filter.value === 'favorites' || filter.value === k).map(kind => ({
    kind, items: rows(kind).filter(row => (filter.value !== 'favorites' || favorites.value.has(`${kind}:${row.id}`)) &&
      (!q || `${row.name} ${row.meta || ''}`.toLowerCase().includes(q))),
  })).filter(group => group.items.length || (!q && filter.value !== 'favorites' && !props.compact))
})
async function trigger(kind: ResourceKind, row: Row) {
  const key = `${kind}:${row.id}`
  if (pending.value.has(key) || row.issue) return
  pending.value.add(key)
  try {
    if (kind === 'sequence' && row.active) await props.live.play('control', 'stop')
    else await props.live.play(kind, row.id, isLayer(kind) && row.active ? 'off' : 'set')
  } finally { pending.value.delete(key) }
}
</script>

<template>
  <div class="live" :class="{ compact }">
    <div v-if="live.error" role="alert">{{ live.error }} <NButton text @click="live.retry()">重试</NButton></div>
    <NSpin v-else-if="!live.config || !scene" style="margin: auto" />
    <template v-else>
      <div class="line current">
        <strong>{{ live.scope === 'world' ? '世界现场' : '频道现场' }}</strong>
        <span v-if="template" class="name">{{ template.name }}{{ scene.adjusted ? ' · 已调整' : '' }}</span>
        <NButton v-if="!compact" size="small" @click="emit('capture')">存为模板</NButton>
        <NButton size="small" quaternary @click="live.play('control', 'reset')">恢复默认</NButton>
        <NButton v-if="!compact" size="small" quaternary @click="live.play('control', 'clear')">清空演出</NButton>
        <NButton size="small" secondary type="error" @click="live.play('control', 'stop')">
          <template #icon><NIcon :component="PlayerStop" /></template>停止播放
        </NButton>
      </div>
      <div v-if="progress" class="line progress">
        <span class="name">{{ sequence?.name || '序列' }} · {{ progress.paused ? '已暂停' : '执行中' }} {{ progress.step }}/{{ progress.total }}</span>
        <progress :max="progress.total" :value="progress.step" />
        <NButton quaternary size="small" :title="progress.paused ? '继续' : '暂停'" @click="live.play('control', progress.paused ? 'resume' : 'pause')">
          <NIcon :component="progress.paused ? PlayerPlay : PlayerPause" />
        </NButton>
        <NButton quaternary size="small" title="跳过等待" @click="live.play('control', 'skip')"><NIcon :component="PlayerSkipForward" /></NButton>
        <NButton size="small" text @click="live.play('control', 'restore')">停止并还原</NButton>
      </div>
      <div class="layers">
        <div v-for="k in layers" :key="k" class="layer">
          <button class="name" :title="`更换${labels[k]}`" @click="filter = k; search = ''">
            <small>{{ labels[k] }} · {{ current(k).source }}</small>
            <strong>{{ current(k).name }}</strong>
          </button>
          <button v-if="scene.layers[k]" :title="`恢复${labels[k]}默认`" @click="live.play(k, '-', 'default')"><NIcon :component="Refresh" /></button>
          <button v-if="scene.layers[k]?.mode !== 'off'" :title="`关闭${labels[k]}`" @click="live.play(k, '-', 'off')"><NIcon :component="EyeOff" /></button>
          <div v-if="live.overrides?.[k]" class="override">
            <small class="name">本频道：{{ live.overrides[k]?.preset?.name || '已关闭' }}</small>
            <NButton v-if="Object.keys(live.overrides).length > 1" text size="tiny" type="primary"
              :title="`让本频道的${labels[k]}跟随世界`" @click="live.followWorld(k)">跟随世界</NButton>
          </div>
        </div>
      </div>
      <div class="line toolbar">
        <NInput v-model:value="search" clearable size="small" placeholder="搜索名称或关键词" />
        <button title="刷新资源" @click="emit('reload')"><NIcon :component="Refresh" /></button>
        <nav>
          <button v-for="k in (['all', 'favorites', ...kinds] as const)" :key="k" :aria-pressed="filter === k" @click="filter = k">
            {{ k === 'all' ? '全部' : k === 'favorites' ? '收藏' : labels[k] }}
          </button>
        </nav>
      </div>
      <div class="resources">
        <NEmpty v-if="!groups.length" :description="filter === 'favorites' ? '暂无收藏' : '没有匹配的资源'" />
        <details v-for="{ kind, items } in groups" :key="kind" open>
          <summary>{{ labels[kind] }} <small>{{ items.length }}</small></summary>
          <button v-if="!items.length" class="empty" @click="emit('edit', kind, '')">管理{{ labels[kind] }}</button>
          <div class="rows">
            <div v-for="row in items" :key="row.id" class="row" :class="{ active: row.active }">
              <button :title="favorites.has(`${kind}:${row.id}`) ? '取消收藏' : '收藏'" @click="star(`${kind}:${row.id}`)">
                <NIcon :component="Star" :class="{ starred: favorites.has(`${kind}:${row.id}`) }" />
              </button>
              <button class="main" :title="row.issue || [row.name, row.meta].filter(Boolean).join(' · ')"
                :disabled="!!row.issue || pending.has(`${kind}:${row.id}`)" @click="trigger(kind, row)">
                <img v-if="row.image && !compact && !failedImages.has(row.image)" loading="lazy" :src="resolveAttachmentUrl(row.image)" alt="" @error="failedImages.add(row.image)">
                <span class="name"><strong>{{ row.name }}</strong><small v-if="row.issue || row.meta">{{ row.issue || row.meta }}</small></span>
                <NIcon v-if="row.active" :component="Check" />
                <span v-if="!row.issue">{{ kind === 'template' ? row.active ? '重新应用' : '应用' : kind === 'effect' ? '播放' :
                  kind === 'sequence' ? row.active ? '停止' : '执行' : row.active ? '关闭' : kind === 'board' ? '展示' : '切换' }}</span>
              </button>
              <button v-if="kind === 'effect' && row.active" title="停止特效" @click="live.play('effect', row.id, 'stop')"><NIcon :component="X" /></button>
              <button v-if="!compact" :title="`编辑${labels[kind]} ${row.name}`" @click="emit('edit', kind, row.id)"><NIcon :component="Edit" /></button>
            </div>
          </div>
        </details>
      </div>
    </template>
  </div>
</template>

<style scoped>
.live { display:flex; flex-direction:column; flex:1; min-height:0; padding:12px 18px; gap:10px; font-size:13px; overflow:auto; }
.line,.row,.main,.layer,nav,button { display:flex; align-items:center; gap:6px; min-width:0; }
.line { flex-wrap:wrap; }
.current>strong { max-width:40%; margin-right:auto; overflow:hidden; white-space:nowrap; text-overflow:ellipsis; }
.name { flex:1; min-width:0; text-align:left; }
.name,.name>* { display:block; overflow:hidden; white-space:nowrap; text-overflow:ellipsis; }
.progress { color:var(--wp-accent); }
progress { height:6px; accent-color:var(--wp-accent); max-width:28%; }
.layers { display:grid; grid-template-columns:repeat(4,minmax(0,1fr)); background:var(--sc-bg-page); border-block:1px solid var(--sc-border-mute); }
.layer { padding:5px 8px; gap:0; flex-wrap:wrap; align-content:start; }
.override { display:flex; align-items:center; gap:4px; flex:0 0 100%; min-width:0; padding:0 5px 4px; box-sizing:border-box; }
.layer+.layer { border-left:1px solid var(--sc-border-mute); }
button:not(.n-button) { background:none; padding:5px; border:0; border-radius:4px; cursor:pointer; color:var(--sc-text-secondary); font:inherit; }
button:not(.n-button):hover:not(:disabled),.row:hover { background:var(--sc-bg-hover); }
button:disabled { cursor:default; opacity:.6; }
button .n-icon { font-size:16px; }
.starred :deep(svg) { fill:var(--wp-accent); color:var(--wp-accent); }
.name strong { color:var(--sc-text-primary); font-weight:500; }
small { font-size:12px; color:var(--sc-text-secondary); }
.toolbar .n-input { flex:1 1 180px; max-width:300px; }
nav { overflow:auto; flex:1 1 auto; gap:4px; }
nav button:not(.n-button) { padding:5px 8px; flex:none; }
nav button[aria-pressed=true]:not(.n-button),.row.active { background:color-mix(in srgb,var(--wp-accent) 10%,transparent); color:var(--wp-accent); }
.resources { flex:1; min-height:105px; overflow:auto; scrollbar-gutter:stable; display:grid; grid-template-columns:repeat(auto-fit,minmax(min(100%,420px),1fr)); gap:0 24px; align-content:start; }
.resources:has(>details:only-child) .rows { grid-template-columns:repeat(auto-fill,minmax(min(100%,300px),1fr)); }
summary { cursor:pointer; font-weight:600; padding:8px 0; }
details { border-top:1px solid var(--sc-border-mute); padding-bottom:6px; }
.rows { display:grid; grid-template-columns:minmax(0,1fr); gap:4px 12px; }
.row { min-height:46px; padding-inline:3px; gap:1px; border-radius:5px; }
.row .main { flex:1; align-self:stretch; color:var(--wp-accent); font-size:12px; }
.main strong { font-size:13px; }
img { width:48px; height:32px; object-fit:cover; border-radius:4px; }
.compact { padding:8px; }
.compact .layers { grid-template-columns:repeat(2,minmax(0,1fr)); }
.compact .row { min-height:36px; }
@media (max-width:760px) {
  .live { padding:8px; gap:7px; }
  .layers { grid-template-columns:repeat(2,minmax(0,1fr)); }
  .layer { padding:2px; }
  .toolbar .n-input { max-width:none; }
  nav { flex-basis:100%; }
  .current .name { flex-basis:45%; }
}
</style>
