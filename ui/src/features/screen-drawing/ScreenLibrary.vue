<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { NIcon } from 'naive-ui'
import { X, Plus, Pencil, Trash, Copy, PlayerPlay, Check, Refresh, ArrowBackUp } from '@vicons/tabler'
import { describeScreenBoardError, writeDraft } from './api'
import { useScreenDrawingStore } from './store'
import type { ScreenBoardDocument, ScreenDraft } from './types'

const props = defineProps<{ snapshot: () => ScreenBoardDocument }>()
const emit = defineEmits<{ close: [] }>()
const store = useScreenDrawingStore()
const world = store.worldId
const session = store.sessionKey
const scope = ref<ScreenDraft['scope']>(store.draft?.scope ?? (store.canManage ? 'shared' : 'personal'))
const search = ref('')
const pending = ref(false)
const error = ref('')
const name = ref('')
const mode = ref<'create' | 'rename' | 'remove' | 'copy' | 'show' | 'resume' | ''>('')
const target = ref<ScreenDraft>()
const rows = computed(() => store.library.filter(row => row.scope === scope.value && row.name.toLowerCase().includes(search.value.trim().toLowerCase())))
const panel = ref<HTMLElement>()
const busy = computed(() => pending.value || store.busy)
function start(action: typeof mode.value, row?: ScreenDraft) {
  mode.value = action
  target.value = row
  name.value = action === 'rename' ? row!.name : action === 'copy' ? `${store.draft?.name ?? '演示'} 副本` : ''
  error.value = ''
}
async function run(fn: () => Promise<unknown>) {
  if (busy.value) return
  pending.value = true
  error.value = ''
  try { await fn() } catch (e) { error.value = describeScreenBoardError(e).message }
  finally { pending.value = false }
}
async function confirm() {
  const row = target.value
  const action = mode.value
  if (action === 'show' || action === 'resume') {
    if (!await store.startPresentation(row?.id === store.draft?.id ? store.draft ?? undefined : row)) error.value = store.notice || '演示未切换'
    return
  }
  if (action === 'copy' || action === 'create') {
    if (!name.value.trim()) return
    await store.switchBoard(scope.value, action === 'copy' ? props.snapshot() : undefined, name.value)
    error.value = store.notice
    return
  }
  if (!row) return
  store.busy = true
  try {
    if (!await store.flushCurrent() || world !== store.worldId || session !== store.sessionKey) {
      error.value = store.notice
      return
    }
    const current = store.draft?.id === row.id ? store.draft : null
    const updated = await writeDraft(world, { ...row, revision: current?.revision ?? row.revision,
      name: action === 'rename' ? name.value.trim() : row.name }, action === 'remove')
    if (session !== store.sessionKey || world !== store.worldId) return
    if (current) store.updateDraft(updated)
    start('')
    await store.reloadLibrary()
  } finally {
    if (session === store.sessionKey && world === store.worldId) store.busy = false
  }
}
onMounted(() => {
  panel.value?.focus()
  void run(() => store.reloadLibrary())
})
</script>

<template>
  <div class="library-mask" data-overlay-hit @pointerdown.self="emit('close')" @keydown.esc.stop="mode ? start('') : emit('close')">
    <section ref="panel" class="library sc-overlay" tabindex="-1" role="dialog" aria-label="画板库">
      <header><strong>画板库</strong><span class="spacer" />
        <button title="刷新" :disabled="busy" @click="run(store.reloadLibrary)"><NIcon :component="Refresh" /></button>
        <button title="关闭" @click="emit('close')"><NIcon :component="X" /></button>
      </header>
      <div class="tabs">
        <button :class="{ chosen: scope === 'personal' }" :disabled="busy" @click="scope = 'personal'; start('')">个人画板</button>
        <button v-if="store.canManage" :class="{ chosen: scope === 'shared' }" :disabled="busy" @click="scope = 'shared'; start('')">世界原稿</button>
        <span class="spacer" />
        <button v-if="store.active && store.draft" :disabled="busy" @click="store.switchBoard('live')"><NIcon :component="ArrowBackUp" />返回演示</button>
        <button v-else-if="store.canManage && !store.active && store.revision > 0" :disabled="busy" @click="start('resume')">继续上次演示</button>
      </div>
      <form v-if="mode" @submit.prevent="run(confirm)">
        <span v-if="mode === 'show'">将「{{ target?.name }}」{{ store.active || store.revision > 0 ? '替换当前演示副本，未另存的演示改动将丢失' : '共享给世界成员' }}？</span>
        <span v-else-if="mode === 'resume'">向全世界成员继续演示上次的画板？</span>
        <span v-else-if="mode === 'remove'">删除「{{ target?.name }}」？</span>
        <input v-else v-model="name" maxlength="80" required :placeholder="mode === 'copy' ? '副本名称' : '画板名称'" />
        <button type="submit" class="chosen" :disabled="busy"><NIcon :component="Check" />确认</button>
        <button type="button" :disabled="busy" @click="start('')">取消</button>
      </form>
      <div v-else class="actions">
        <input v-model="search" type="search" placeholder="搜索画板" />
        <button :disabled="busy" @click="start('create')"><NIcon :component="Plus" />新建</button>
        <button :disabled="busy || store.syncStatus === 'loading'" @click="start('copy')"><NIcon :component="Copy" />另存当前</button>
      </div>
      <div v-if="error" role="alert">{{ error }}</div>
      <div class="rows">
        <div v-for="row in rows" :key="row.id" class="row" :class="{ selected: row.id === store.draft?.id }">
          <button class="name" :disabled="busy || row.id === store.draft?.id" :title="row.name" @click="store.switchBoard(row)">
            <NIcon v-if="row.id === store.draft?.id" :component="Check" /><span>{{ row.name }}</span>
          </button>
          <button v-if="store.canManage" :disabled="busy" title="演示此画板" @click="start('show', row)"><NIcon :component="PlayerPlay" />演示</button>
          <button :disabled="busy" title="重命名" @click="start('rename', row)"><NIcon :component="Pencil" /></button>
          <button :disabled="busy || row.id === store.draft?.id" title="删除非当前画板" @click="start('remove', row)"><NIcon :component="Trash" /></button>
        </div>
        <p v-if="!rows.length">{{ busy ? '正在载入' : '暂无画板' }}</p>
      </div>
    </section>
  </div>
</template>

<style scoped>
.library-mask { position: absolute; inset: 0; display: grid; place-items: center; z-index: 100; background: #0002; pointer-events: auto; }
.library { display: flex; flex-direction: column; gap: 12px; width: min(430px, calc(100vw - 24px)); padding: 14px; max-height: calc(100dvh - 32px); box-sizing: border-box; overflow: auto; color: var(--sc-text-primary); background: var(--sc-bg-elevated); border: 1px solid var(--sc-border-strong); border-radius: 8px; box-shadow: 0 14px 40px #0003; font-size: 13px; outline: none; }
header, .tabs, form, .actions, .row, button { display: flex; align-items: center; gap: 5px; }
header { font-size: 16px; }
.tabs, form { flex-wrap: wrap; }
.spacer, .name, input { flex: 1; min-width: 0; }
form span { flex-basis: 100%; overflow-wrap: anywhere; }
input { padding: 7px; color: inherit; background: var(--sc-bg-hover); border: 1px solid var(--sc-border-mute); border-radius: 5px; }
button { color: inherit; font: inherit; cursor: pointer; background: transparent; border: 0; border-radius: 5px; padding: 7px; }
button:hover:not(:disabled), .selected { background: var(--sc-bg-hover); }
button:disabled:not(.name) { opacity: .42; cursor: default; }
.chosen, .selected .name { color: var(--primary-color); background: color-mix(in srgb,var(--primary-color) 12%, transparent); }
.rows { overflow: auto; min-height: 55px; }
.row { padding: 5px 0; border-top: 1px solid var(--sc-border-mute); }
.name span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
[role=alert] { color: var(--error-color, #d03050); }
p { text-align: center; color: var(--sc-text-secondary); }
</style>
