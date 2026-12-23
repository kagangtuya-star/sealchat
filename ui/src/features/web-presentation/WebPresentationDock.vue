<script setup lang="ts">
import { NButton, NIcon, NPopover } from 'naive-ui'
import { LayersOutline } from '@vicons/ionicons5'

/** 无框或仅展示的浮窗没有自己的操作栏，这里是始终可见、可键盘访问的管理入口。 */
defineProps<{ windows: Array<{ id: string; title: string; detail: string }>; zIndex?: number }>()
const emit = defineEmits<{ edit: [id: string]; restore: [id: string]; 'reset-position': [id: string]; close: [id: string] }>()
</script>

<template>
  <n-popover v-if="windows.length" trigger="click" placement="left" :z-index="zIndex">
    <template #trigger>
      <button type="button" class="web-presentation-dock" :aria-label="`管理浮窗（${windows.length}）`" title="管理无框 / 仅展示浮窗">
        <n-icon size="18" :component="LayersOutline" />
        <span>{{ windows.length }}</span>
      </button>
    </template>
    <div class="web-presentation-dock__list">
      <strong>浮窗管理</strong>
      <div v-for="item in windows" :key="item.id" class="web-presentation-dock__item">
        <div class="web-presentation-dock__name"><span :title="item.title">{{ item.title }}</span><small>{{ item.detail }}</small></div>
        <div class="web-presentation-dock__actions">
          <n-button size="small" type="primary" secondary @click="emit('edit', item.id)">编辑</n-button>
          <n-button size="small" quaternary @click="emit('restore', item.id)">恢复标准</n-button>
          <n-button size="small" quaternary @click="emit('reset-position', item.id)">重置位置</n-button>
          <n-button size="small" quaternary @click="emit('close', item.id)">关闭</n-button>
        </div>
      </div>
    </div>
  </n-popover>
</template>

<style scoped>
.web-presentation-dock { display: inline-flex; flex-direction: column; align-items: center; justify-content: center; width: 32px; min-height: 44px; padding: 4px 0; border: 1px solid var(--sc-border-strong, rgba(15, 23, 42, .2)); border-right: 0; border-radius: 8px 0 0 8px; color: var(--sc-text-primary, #0f172a); background: var(--sc-bg-elevated, #fff); font-size: 11px; line-height: 1.2; cursor: pointer; pointer-events: auto; opacity: .8; }
.web-presentation-dock:hover, .web-presentation-dock:focus-visible { opacity: 1; }
.web-presentation-dock:focus-visible { outline: 2px solid var(--primary-color, #3388de); outline-offset: 2px; }
.web-presentation-dock__list { display: flex; flex-direction: column; gap: 12px; width: min(300px, calc(100vw - 72px)); max-height: 60vh; overflow: auto; }
.web-presentation-dock__item { display: flex; flex-direction: column; gap: 4px; }
.web-presentation-dock__name { display: flex; align-items: baseline; justify-content: space-between; gap: 8px; }
.web-presentation-dock__name span { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.web-presentation-dock__name small { flex: none; color: var(--sc-text-secondary, #64748b); }
.web-presentation-dock__actions { display: flex; flex-wrap: wrap; gap: 2px; }
@media (pointer: coarse) { .web-presentation-dock { width: 40px; } }
</style>
