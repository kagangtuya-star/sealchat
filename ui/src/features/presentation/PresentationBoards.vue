<script setup lang="ts">
import { computed, ref } from 'vue'
import { NButton, NEmpty, NIcon, NInput, useDialog, useMessage } from 'naive-ui'
import { Pencil, Plus, Trash } from '@vicons/tabler'
import { useScreenDrawingStore } from '@/features/screen-drawing/store'
import { writeDraft } from '@/features/screen-drawing/api'
import type { ScreenDraft } from '@/features/screen-drawing/types'
import type { WorldPresentationLiveControl } from './world-presentation-runtime'
import type { Catalog } from './composition'
import PresentationPreview from './PresentationPreview.vue'

const props = defineProps<{ catalog: Catalog; worldId: string; live?: WorldPresentationLiveControl; dirty: boolean; initial: string; references: (id: string) => string[] }>()
const emit = defineEmits<{ close: []; reload: [] }>()
const store = useScreenDrawingStore()
const dialog = useDialog()
const message = useMessage()
const selected = ref(props.initial)
const current = computed(() => props.catalog.board.find(b => b.id === selected.value) || props.catalog.board[0])
const editing = ref(false)
const name = ref('')
const pending = ref(false)
const canDraw = computed(() => store.worldId === props.worldId && store.canManage && !store.busy && !props.dirty)
async function draw(item?: ScreenDraft) {
  if (!canDraw.value) return
  await store.switchBoard(item || 'shared')
  if (store.worldId !== props.worldId || !store.draft || store.draft.scope !== 'shared' || (item && store.draft.id !== item.id)) {
    message.error(store.notice || '无法打开原稿')
    return
  }
  emit('close')
}
async function write(item: ScreenDraft, remove = false) {
  if (pending.value || item.id === store.draft?.id) return
  pending.value = true
  try {
    await writeDraft(props.worldId, item, remove)
    editing.value = false
    emit('reload')
  } catch { message.error('原稿操作失败，请刷新后重试') }
  finally { pending.value = false }
}
function remove(item: ScreenDraft) {
  const refs = props.references(item.id)
  if (refs.length) { message.warning(`仍被引用：${refs.join('、')}`); return }
  dialog.warning({ title: '删除世界原稿', content: `删除「${item.name}」？`, positiveText: '删除', negativeText: '取消', onPositiveClick: () => write(item, true) })
}
</script>

<template>
  <div class="boards">
    <aside>
      <NButton size="small" :disabled="!canDraw" :title="dirty ? '请先保存演出配置' : '在聊天页打开画板编辑'" @click="draw()">
        <template #icon><NIcon :component="Plus" /></template>新建世界原稿
      </NButton>
      <button v-for="item in catalog.board" :key="item.id" class="board" :aria-pressed="item.id === current?.id" @click="selected = item.id; editing = false">{{ item.name }}</button>
    </aside>
    <section v-if="current">
      <header v-if="editing">
        <NInput v-model:value="name" maxlength="80" />
        <NButton :disabled="!name.trim() || pending" @click="write({ ...current, name: name.trim() })">保存</NButton>
        <NButton @click="editing = false">取消</NButton>
      </header>
      <header v-else>
        <strong>{{ current.name }}</strong>
        <NButton size="small" quaternary title="重命名" :disabled="current.id === store.draft?.id" @click="name = current.name; editing = true"><NIcon :component="Pencil" /></NButton>
        <NButton size="small" quaternary title="删除" :disabled="current.id === store.draft?.id" @click="remove(current)"><NIcon :component="Trash" /></NButton>
        <NButton size="small" :disabled="!canDraw" :title="dirty ? '请先保存演出配置' : '在聊天页打开画板编辑'" @click="draw(current)">编辑原稿</NButton>
        <NButton v-if="live" size="small" type="primary" @click="live.play('board', current.id)">{{ live.scope === 'world' ? '在世界展示' : '在频道展示' }}</NButton>
      </header>
      <PresentationPreview :key="`${current.id}:${current.revision}`" :world-id="worldId" :catalog="catalog"
        :selections="{ board: { mode: 'set', presetId: current.id }, background: { mode:'off' }, foreground: { mode:'off' }, particles: { mode:'off' } }" />
    </section>
    <NEmpty v-else description="暂无世界原稿" />
  </div>
</template>

<style scoped>
.boards { display:grid; grid-template-columns:220px minmax(0,1fr); gap:18px; padding:16px; overflow:auto; }
aside,section { min-width:0; display:flex; flex-direction:column; gap:10px; }
header { display:flex; align-items:center; gap:6px; flex-wrap:wrap; }
strong { margin-right:auto; overflow-wrap:anywhere; }
.board { cursor:pointer; text-align:left; border:none; color:inherit; font:inherit; background:none; padding:8px; overflow-wrap:anywhere; }
.board[aria-pressed=true] { color:var(--wp-accent); background:var(--sc-bg-hover); }
@media(max-width:720px) { .boards { grid-template-columns:1fr; } aside { max-height:170px; overflow:auto; } }
</style>
