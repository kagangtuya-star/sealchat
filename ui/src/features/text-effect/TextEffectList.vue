<script setup lang="ts">
import { computed, ref } from 'vue'
import { NButton, NIcon, NInput, useDialog } from 'naive-ui'
import { Copy, Edit, Eye, PlayerPlay, PlayerStop, Plus, Search, Trash, WorldUpload } from '@vicons/tabler'
import type { StageObject } from '@/views/theater/shared/stage-types'
import { theaterEffectConfigFromObject } from '@/views/theater/effects/theater-effect-types'
import { walkTextEffectDoc } from './text-effect-config'

const props = defineProps<{
  items: StageObject[]
  busy?: boolean
  full?: boolean
  playTitle: string
  canPlay?: boolean
  /** Only while something can be stopped from here. */
  activeIds?: string[]
  previewIds?: string[]
  stopTitle?: string
  promote?: boolean
  empty: string
}>()
const emit = defineEmits<{
  create: [], play: [id: string], stop: [id: string], preview: [object: StageObject], edit: [object: StageObject]
  stopPreview: [id: string]
  copy: [object: StageObject], remove: [object: StageObject], promote: [object: StageObject]
}>()
const dialog = useDialog()
const query = ref('')

const rows = computed(() => props.items.map((object) => {
  const { text, durationMs, keywords } = theaterEffectConfigFromObject(object)
  let excerpt = ''
  if (text) walkTextEffectDoc(text.doc, (node) => { if (node.text && excerpt.length < 60) excerpt += node.text })
  return { object, excerpt: excerpt.trim(), seconds: `${durationMs / 1000} 秒`, search: [object.name, excerpt, ...keywords].join('\n').toLocaleLowerCase() }
}))
const visible = computed(() => {
  const needle = query.value.trim().toLocaleLowerCase()
  return needle ? rows.value.filter((row) => row.search.includes(needle)) : rows.value
})
const confirmRemove = (object: StageObject) => {
  dialog.warning({ title: '删除特效文字', content: `删除「${object.name}」？`, positiveText: '删除', negativeText: '取消', onPositiveClick: () => emit('remove', object) })
}
</script>

<template>
  <div class="tfx-list">
    <div class="tfx-list__bar">
      <NInput v-model:value="query" size="small" clearable placeholder="搜索名称、正文或关键词"><template #prefix><NIcon :component="Search" /></template></NInput>
      <NButton size="small" type="primary" secondary :disabled="busy || full" @click="emit('create')"><template #icon><NIcon :component="Plus" /></template>新建</NButton>
    </div>
    <p v-if="!visible.length">{{ items.length ? '没有匹配的特效文字' : empty }}</p>
    <ul v-else>
      <li v-for="{ object, excerpt, seconds } in visible" :key="object.id">
        <button type="button" class="tfx-list__main" :disabled="busy" :title="`编辑「${object.name}」`" @click="emit('edit', object)">
          <strong>{{ object.name }}</strong><small>{{ seconds }}<template v-if="excerpt"> · {{ excerpt }}</template></small>
        </button>
        <div class="tfx-list__actions">
          <NButton size="tiny" type="primary" secondary :disabled="busy || !canPlay || !object.visible" :title="object.visible ? playTitle : '此特效已停用'" @click="emit('play', object.id)"><template #icon><NIcon :component="PlayerPlay" /></template>播放</NButton>
          <NButton v-if="stopTitle || activeIds?.includes(object.id)" size="tiny" quaternary :title="stopTitle || '停止本机播放'" :disabled="!canPlay" @click="emit('stop', object.id)">
            <template #icon><NIcon :component="PlayerStop" /></template>{{ stopTitle ? '停播' : '停止' }}
          </NButton>
          <span />
          <NButton v-if="previewIds?.includes(object.id)" size="tiny" secondary @click="emit('stopPreview', object.id)">停止预览</NButton>
          <NButton v-else size="tiny" quaternary circle title="预览，仅自己可见" aria-label="预览，仅自己可见" @click="emit('preview', object)"><NIcon :component="Eye" /></NButton>
          <NButton size="tiny" quaternary circle title="编辑" aria-label="编辑" :disabled="busy" @click="emit('edit', object)"><NIcon :component="Edit" /></NButton>
          <NButton size="tiny" quaternary circle title="复制" aria-label="复制" :disabled="busy || full" @click="emit('copy', object)"><NIcon :component="Copy" /></NButton>
          <NButton v-if="promote" size="tiny" quaternary circle title="另存为世界特效" aria-label="另存为世界特效" :disabled="busy" @click="emit('promote', object)"><NIcon :component="WorldUpload" /></NButton>
          <NButton size="tiny" quaternary circle title="删除" aria-label="删除" :disabled="busy" @click="confirmRemove(object)"><NIcon :component="Trash" /></NButton>
        </div>
      </li>
    </ul>
  </div>
</template>

<style scoped>
.tfx-list { display: grid; gap: 10px; }
.tfx-list__bar { display: flex; gap: 8px; }
.tfx-list p { margin: 12px 0; color: var(--sc-text-secondary); text-align: center; }
.tfx-list ul { margin: 0; padding: 0; list-style: none; }
.tfx-list li { padding: 8px 0; border-top: 1px solid var(--sc-border-mute); }
.tfx-list__main { width: 100%; display: grid; gap: 1px; padding: 0 0 6px; border: 0; color: inherit; background: none; font: inherit; text-align: left; cursor: pointer; }
.tfx-list__main:disabled { cursor: default; }
.tfx-list__main > * { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.tfx-list__main strong { font-size: 13px; }
.tfx-list__main small { color: var(--sc-text-secondary); font-size: 12px; }
.tfx-list__actions { display: flex; flex-wrap: wrap; align-items: center; gap: 2px; }
.tfx-list__actions > span { flex: 1; }
</style>
