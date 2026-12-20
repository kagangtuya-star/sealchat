<script setup lang="ts">
import { computed, ref } from 'vue'
import { NButton, NCheckbox, NDropdown, NIcon, NInput, NModal, NPopover, NSelect, useDialog, useMessage } from 'naive-ui'
import { Check, ChevronDown, DotsVertical, Plus, Refresh, Stack, Users, Pencil } from '@vicons/tabler'
import { changeWorkbenchDesign, workbenchErrorMessage, type DesignChange } from './api'
import type { WorkbenchDesign, WorkbenchView } from './types'

const props = defineProps<{ view: WorkbenchView; editing?: boolean; mobile?: boolean; busy?: boolean; dirty?: boolean }>()
const emit = defineEmits<{ select: [id: string]; manage: []; refresh: [] }>()
const dialog = useDialog()
const message = useMessage()
const open = ref(false)
const pending = ref(false)
const form = ref<{ id: string; name: string; copyFrom: string; userSelectable: boolean } | null>(null)
const current = computed(() => props.view.designs.find(d => d.id === props.view.designId))
const active = computed(() => props.view.designs.find(d => d.id === props.view.activeDesignId))
const personal = computed(() => !props.editing && props.view.designId !== props.view.activeDesignId)
const rows = computed(() => props.view.designs.filter(d => props.view.canManage || d.id !== props.view.activeDesignId))
const title = computed(() => props.editing ? '编辑设计' : props.view.canManage ? '切换全员布局' : '切换布局')
const sources = computed(() => [
  { label: '空白布局', value: '' },
  ...props.view.designs.map(d => ({ label: `复制 · ${d.name}`, value: d.id })),
])

const change = async (input: DesignChange) => {
  if (pending.value || props.busy) return
  pending.value = true
  const channel = props.view.channelId
  const resync = input.action === 'switch' && input.id === props.view.activeDesignId
  try {
    const id = await changeWorkbenchDesign(channel, input)
    if (props.view.channelId !== channel) return
    form.value = null
    if (input.action !== 'update' || input.name) open.value = false
    if (resync && props.editing) message.success('已同步全员')
    if (input.action === 'create' && !props.dirty) emit('select', id)
    else {
      emit('refresh')
      if (input.action === 'create') message.success('已创建，可从设计列表中打开')
    }
  } catch (err) {
    message.error(workbenchErrorMessage(err, '设计操作失败'))
  } finally {
    pending.value = false
  }
}
const choose = (id: string) => {
  open.value = false
  if (props.editing || !props.view.canManage) emit('select', id)
  else if (id !== props.view.activeDesignId) void change({ action: 'switch', id })
}
const create = (source = props.view.designId) => {
  open.value = false
  form.value = { id: '', name: '', copyFrom: source, userSelectable: false }
}
const submit = () => {
  const data = form.value
  if (!data?.name.trim()) return
  const name = data.name.trim()
  void change(data.id ? { action: 'update', id: data.id, name }
    : { action: 'create', name, copyFrom: data.copyFrom, userSelectable: data.userSelectable })
}
const options = (d: WorkbenchDesign, index: number) => [
  { key: 'switch', label: d.id === props.view.activeDesignId ? '重新同步全员' : '切换全员至此', disabled: props.dirty && d.id === props.view.designId },
  { key: 'rename', label: '重命名' },
  { key: 'copy', label: '复制设计' },
  { key: 'up', label: '上移', disabled: index === 0 },
  { key: 'down', label: '下移', disabled: index === rows.value.length - 1 },
  { key: 'delete', label: '删除设计', disabled: d.id === props.view.activeDesignId || (props.dirty && d.id === props.view.designId) },
]
const operate = (key: string, d: WorkbenchDesign) => {
  const id = d.id
  if (key === 'up' || key === 'down') return void change({ action: 'update', id, move: key })
  open.value = false
  if (key === 'switch') void change({ action: 'switch', id })
  if (key === 'copy') create(id)
  if (key === 'rename') form.value = { id, name: d.name, copyFrom: '', userSelectable: d.userSelectable }
  if (key === 'delete') dialog.warning({
    title: `删除设计「${d.name}」？`, content: '该设计的布局和演示状态将被删除。', positiveText: '删除', negativeText: '取消',
    onPositiveClick: () => change({ action: 'delete', id }),
  })
}
</script>

<template>
  <NPopover v-if="view.canManage || rows.length" v-model:show="open" trigger="click" :show-arrow="false"
    :placement="editing ? 'bottom-start' : 'bottom-end'" :style="{ padding: '5px' }">
    <template #trigger>
      <button type="button" class="design-trigger" :class="{ editing, personal }" :disabled="pending || busy"
        :title="`${title} · ${current?.name || ''}${personal ? ' · 个人选择' : ''}`" :aria-label="title" :aria-expanded="open"
        @keydown.esc.stop="open = false">
        <NIcon :size="16"><Stack /></NIcon>
        <template v-if="editing"><span>{{ current?.name }}</span><NIcon :size="13"><ChevronDown /></NIcon></template>
      </button>
    </template>
    <div class="design-menu" @keydown.esc.stop="open = false">
      <div v-if="view.canManage" class="caption">{{ title }}</div>
      <button v-else class="row" :class="{ chosen: !personal }" @click="choose('')">
        <NIcon><Check v-if="!personal" /></NIcon><span>跟随频道 · {{ active?.name }}</span>
      </button>
      <div class="list">
        <div v-for="(d, i) in rows" :key="d.id" class="line">
          <button class="row" :class="{ chosen: d.id === view.designId }" :title="d.name" @click="choose(d.id)">
            <NIcon><Check v-if="d.id === view.designId" /></NIcon>
            <span>{{ d.name }}</span><small v-if="d.id === view.activeDesignId">使用中</small>
          </button>
          <template v-if="editing">
            <button class="tool" :class="{ chosen: d.userSelectable }" :aria-pressed="d.userSelectable"
              :aria-label="`${d.name}允许玩家自行切换`" :title="d.userSelectable ? '玩家可选，点击关闭' : '仅管理员可切换，点击开放'"
              :disabled="pending" @click="change({ action: 'update', id: d.id, userSelectable: !d.userSelectable })">
              <NIcon><Users /></NIcon>
            </button>
            <NDropdown trigger="click" :to="false" :options="options(d, i)" @select="key => operate(key, d)">
              <button class="tool" :aria-label="`管理${d.name}`" title="管理设计"><NIcon><DotsVertical /></NIcon></button>
            </NDropdown>
          </template>
        </div>
      </div>
      <div v-if="view.canManage" class="commands">
        <button v-if="editing" class="row" @click="create()"><NIcon><Plus /></NIcon>新建设计</button>
        <template v-else>
          <button class="row" @click="change({ action: 'switch', id: view.activeDesignId })"><NIcon><Refresh /></NIcon>重新同步全员</button>
          <button v-if="!mobile" class="row" @click="open = false; emit('manage')"><NIcon><Pencil /></NIcon>管理设计</button>
        </template>
      </div>
    </div>
  </NPopover>
  <NModal :show="!!form" preset="card" :title="form?.id ? '重命名设计' : '新建设计'" style="width: min(360px, 92vw)"
    @update:show="show => { if (!show) form = null }">
    <form v-if="form" class="design-form" @submit.prevent="submit">
      <NInput v-model:value="form.name" placeholder="设计名称" :maxlength="24" show-count autofocus />
      <template v-if="!form.id">
        <NSelect v-model:value="form.copyFrom" :options="sources" :to="false" />
        <small v-if="dirty && form.copyFrom === view.designId">复制上次保存的布局，不含未保存修改。</small>
        <NCheckbox v-model:checked="form.userSelectable">允许玩家自行切换</NCheckbox>
      </template>
      <div class="actions">
        <NButton @click="form = null">取消</NButton>
        <NButton type="primary" attr-type="submit" :disabled="!form.name.trim()" :loading="pending">{{ form.id ? '保存' : '创建' }}</NButton>
      </div>
    </form>
  </NModal>
</template>

<style scoped>
.design-trigger, .row, .tool {
  display: inline-flex; align-items: center; justify-content: center; gap: 5px; padding: 0;
  border: 0; border-radius: 4px; color: inherit; background: transparent; font: inherit; cursor: pointer;
}
.design-trigger { width: 30px; height: 30px; border-radius: 50%; color: var(--sc-text-secondary, inherit); }
.editing { width: auto; max-width: 140px; height: 28px; padding: 0 7px; border-radius: 5px; font-size: 13px; background: rgba(127,127,127,.12); }
button:hover, button:focus-visible, .personal, .design-trigger[aria-expanded=true] { background: rgba(127,127,127,.14); }
.chosen, .personal { color: var(--sc-workbench-accent, var(--primary-color, #2080f0)); }
.design-menu { width: min(232px, 85vw); font-size: 13px; }
.caption { padding: 4px 8px; opacity: .68; font-size: 12px; }
.list { max-height: min(48vh, 352px); overflow-y: auto; }
.line, .actions { display: flex; align-items: center; }
.row { width: 100%; min-width: 0; min-height: 32px; padding: 0 8px; justify-content: flex-start; gap: 8px; }
.row span, .editing span { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.row small { margin-left: auto; white-space: nowrap; opacity: .8; }
.n-icon { flex: none; font-size: 15px; }
.tool { flex: none; width: 28px; height: 28px; }
.tool[aria-pressed=false] { opacity: .5; }
.tool[aria-pressed=true] { background: color-mix(in srgb, currentColor 10%, transparent); }
.commands { border-top: 1px solid var(--sc-border-mute, rgba(127,127,127,.22)); padding-top: 4px; margin-top: 4px; }
.design-form { display: grid; gap: 14px; }
.actions { justify-content: flex-end; gap: 8px; }
@media (pointer: coarse) { .row, .tool { min-height: 40px; } .tool { width: 36px; } }
</style>
