<script setup lang="ts">
import { computed, nextTick, reactive, ref, watch } from 'vue'
import { NIcon } from 'naive-ui'
import { AlertTriangle, DeviceMobile, DeviceMobileRotated } from '@vicons/tabler'
import WorkbenchPanelView from './WorkbenchPanel.vue'
import { workbenchPanelOnDevice } from './layout'
import { resolveWorkbenchSource, workbenchPanelTitle, type WorkbenchResolvedSource, type WorkbenchSourceContext } from './sources'
import type { WorkbenchLayout } from './types'

// 设计模式“手机”目标的预览：在真实像素宽度的机身框内渲染真实面板（含 iframe），
// 嵌入内容按该宽度响应式布局。编排规则与浏览时相同：数组顺序、devices、mobileSize、settings.mobileMode。
// 预览只读：面板操作按钮不可用；点击标签选中面板，在属性面板中编辑。

const props = defineProps<{
  layout: WorkbenchLayout
  selectedId: string
  issues: Record<string, string>
  context: WorkbenchSourceContext
  hiddenIds: string[]
}>()

const emit = defineEmits<{ select: [id: string] }>()

const FRAMES = [
  { key: '360', label: '360', width: 360, height: 740, landscape: false },
  { key: '390', label: '390', width: 390, height: 844, landscape: false },
  { key: '430', label: '430', width: 430, height: 932, landscape: false },
  { key: 'landscape', label: '横屏', width: 844, height: 390, landscape: true },
] as const
const frameKey = ref<(typeof FRAMES)[number]['key']>('390')
const frame = computed(() => FRAMES.find(item => item.key === frameKey.value) || FRAMES[1])

const mode = computed(() => (props.layout.settings.mobileMode === 'stack' ? 'stack' : 'tabs'))
const mobilePanels = computed(() => props.layout.panels.filter(panel => workbenchPanelOnDevice(panel, 'mobile')))
const activeId = computed(() => (
  mobilePanels.value.some(panel => panel.id === props.selectedId) ? props.selectedId : mobilePanels.value[0]?.id || ''
))
const resolved = computed(() => {
  const map: Record<string, WorkbenchResolvedSource> = {}
  for (const panel of mobilePanels.value) map[panel.id] = resolveWorkbenchSource(panel, props.context)
  return map
})

// 与浏览相同：首次显示后保持挂载，切换标签不重载 iframe。
const activated = reactive(new Set<string>())
watch([mode, activeId, mobilePanels], () => {
  if (mode.value === 'tabs') {
    if (activeId.value) activated.add(activeId.value)
  } else {
    mobilePanels.value.forEach(panel => activated.add(panel.id))
  }
}, { immediate: true })

const scrollRef = ref<HTMLElement | null>(null)
watch(() => props.selectedId, async (id) => {
  if (mode.value !== 'stack' || !id) return
  await nextTick()
  scrollRef.value?.querySelector(`[data-sc-panel-id="${CSS.escape(id)}"]`)?.scrollIntoView({ block: 'nearest', behavior: 'smooth' })
})
</script>

<template>
  <div class="wb-mobile-preview">
    <div class="wb-mobile-preview__bar" role="radiogroup" aria-label="预览尺寸">
      <button
        v-for="item in FRAMES"
        :key="item.key"
        type="button"
        role="radio"
        class="wb-mobile-preview__size"
        :class="{ 'is-active': item.key === frameKey }"
        :aria-checked="item.key === frameKey"
        :title="`${item.width}×${item.height}`"
        @click="frameKey = item.key"
      >
        <NIcon aria-hidden="true"><DeviceMobileRotated v-if="item.landscape" /><DeviceMobile v-else /></NIcon>
        {{ item.label }}
      </button>
      <span class="wb-mobile-preview__meta">{{ frame.width }}×{{ frame.height }} · {{ mode === 'tabs' ? '标签页' : '纵向堆叠' }}</span>
    </div>

    <div
      class="wb-mobile-preview__device"
      :style="{ width: `${frame.width}px`, height: `min(${frame.height}px, 100%)` }"
      data-sc-workbench-layout-preview="mobile"
    >
      <div v-if="!mobilePanels.length" class="wb-mobile-preview__empty">
        手机布局中没有面板。可在右侧把面板设为“两端”或“仅手机”。
      </div>
      <template v-else>
        <div ref="scrollRef" class="wb-mobile-preview__scroll" :class="`is-${mode}`">
          <div
            v-for="panel in mobilePanels"
            v-show="mode === 'stack' || panel.id === activeId"
            :key="panel.id"
            class="wb-mobile-preview__item"
            :class="{ 'is-selected': panel.id === selectedId, 'has-issue': !!issues[panel.id] }"
            :data-sc-mobile-size="panel.mobileSize || 'medium'"
            @pointerdown="emit('select', panel.id)"
          >
            <WorkbenchPanelView
              :panel="panel"
              minimal-actions-placement="inside"
              :title="workbenchPanelTitle(panel)"
              :resolved="resolved[panel.id]"
              :collapsed="false"
              :focused="false"
              :spotlighted="false"
              :popped-out="null"
              :can-manage="false"
              :hidden-for-players="hiddenIds.includes(panel.id)"
              :missing-channel="false"
              :mounted="activated.has(panel.id)"
            />
            <span v-if="issues[panel.id]" class="wb-mobile-preview__issue"><NIcon><AlertTriangle /></NIcon>{{ issues[panel.id] }}</span>
          </div>
        </div>
        <nav v-if="mode === 'tabs'" class="wb-mobile-preview__tabs" aria-label="手机标签预览">
          <button
            v-for="panel in mobilePanels"
            :key="panel.id"
            type="button"
            class="wb-mobile-preview__tab"
            :class="{ 'is-active': panel.id === activeId }"
            :aria-current="panel.id === activeId ? 'page' : undefined"
            @click="emit('select', panel.id)"
          >
            {{ workbenchPanelTitle(panel) }}
          </button>
        </nav>
      </template>
    </div>
  </div>
</template>

<style scoped>
.wb-mobile-preview { display: flex; height: 100%; min-height: 0; flex-direction: column; align-items: center; gap: 10px; }
.wb-mobile-preview__bar { display: flex; flex: none; flex-wrap: wrap; align-items: center; justify-content: center; gap: 4px; }
.wb-mobile-preview__size { display: inline-flex; align-items: center; gap: 3px; padding: 3px 10px; border: 1px solid var(--sc-border-mute, rgba(127, 127, 127, .25)); border-radius: 999px; color: var(--sc-text-secondary, inherit); background: var(--sc-bg-surface, transparent); font-size: 12px; cursor: pointer; }
.wb-mobile-preview__size.is-active { border-color: var(--sc-workbench-accent, var(--primary-color, #3b82f6)); color: var(--sc-text-primary, inherit); background: color-mix(in srgb, var(--sc-workbench-accent, var(--primary-color, #3b82f6)) 12%, var(--sc-bg-surface, transparent)); }
.wb-mobile-preview__meta { margin-left: 6px; color: var(--sc-text-secondary, #888); font-size: 12px; }
.wb-mobile-preview__device { position: relative; display: flex; flex: 1 1 auto; min-height: 240px; max-width: none; flex-direction: column; overflow: hidden; border: 6px solid color-mix(in srgb, var(--sc-text-primary, #222) 80%, transparent); border-radius: 26px; background: var(--sc-workbench-canvas-bg, var(--sc-bg-page, var(--sc-bg-surface, #fff))); box-shadow: 0 8px 28px rgba(0, 0, 0, .18); }
.wb-mobile-preview__scroll { position: relative; flex: 1; min-height: 0; padding: 8px; overflow: auto; }
.wb-mobile-preview__scroll.is-stack { display: flex; flex-direction: column; gap: 10px; container-type: size; }
.wb-mobile-preview__scroll.is-tabs > .wb-mobile-preview__item { height: 100%; }
.wb-mobile-preview__item { position: relative; flex: none; border-radius: var(--sc-workbench-panel-radius, 10px); outline: 2px solid transparent; outline-offset: 2px; }
.wb-mobile-preview__item > :deep(.wb-panel) { height: 100%; }
.wb-mobile-preview__item :deep(.wb-panel__actions) { pointer-events: none; opacity: .45; }
.wb-mobile-preview__item.is-selected { outline-color: var(--sc-workbench-accent, var(--primary-color, #3b82f6)); }
.wb-mobile-preview__item.has-issue { outline: 2px dashed var(--sc-color-warning, #f0a020); }
.wb-mobile-preview__scroll.is-stack > .wb-mobile-preview__item { height: max(60vh, 320px); height: max(60cqh, 320px); }
.wb-mobile-preview__scroll.is-stack > [data-sc-mobile-size='compact'] { height: max(36vh, 200px); height: max(36cqh, 200px); }
.wb-mobile-preview__scroll.is-stack > [data-sc-mobile-size='tall'] { height: max(80vh, 420px); height: max(85cqh, 360px); }
.wb-mobile-preview__scroll.is-stack > [data-sc-mobile-size='fill'] { height: 80vh; height: 100cqh; }
.wb-mobile-preview__issue { position: absolute; bottom: 6px; left: 6px; display: inline-flex; align-items: center; gap: 3px; padding: 2px 6px; border-radius: 6px; color: var(--sc-color-warning, #f0a020); background: var(--sc-bg-elevated, #fff); font-size: 12px; pointer-events: none; }
.wb-mobile-preview__tabs { display: flex; flex: none; gap: 4px; padding: 6px 8px 8px; overflow-x: auto; border-top: 1px solid var(--sc-border-mute, rgba(127, 127, 127, .2)); background: var(--sc-workbench-toolbar-bg, var(--sc-bg-header, var(--sc-bg-surface))); scrollbar-width: none; }
.wb-mobile-preview__tab { flex: none; min-height: 40px; max-width: 45%; padding: 0 14px; overflow: hidden; border: 1px solid transparent; border-radius: 12px; color: var(--sc-text-secondary, inherit); background: transparent; font-size: 13px; text-overflow: ellipsis; white-space: nowrap; cursor: pointer; }
.wb-mobile-preview__tab.is-active { border-color: var(--sc-workbench-accent, var(--primary-color, #3b82f6)); color: var(--sc-text-primary, inherit); background: color-mix(in srgb, var(--sc-workbench-accent, var(--primary-color, #3b82f6)) 12%, transparent); }
.wb-mobile-preview__empty { display: flex; flex: 1; align-items: center; justify-content: center; padding: 24px; color: var(--sc-text-secondary, #888); font-size: 13px; text-align: center; }
</style>
