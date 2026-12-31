<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import {
  NAlert,
  NButton,
  NColorPicker,
  NForm,
  NFormItem,
  NIcon,
  NInput,
  NInputNumber,
  NRadioButton,
  NRadioGroup,
  NSelect,
  NSpace,
  NSwitch,
  type SelectOption,
} from 'naive-ui'
import { ArrowDown, ArrowUp, Copy, DeviceDesktop, DeviceMobile, Refresh, SortAscendingNumbers, Trash } from '@vicons/tabler'
import {
  changeWorkbenchColumns,
  changeWorkbenchRows,
  minimumWorkbenchRows,
  setWorkbenchPanelDevices,
  setWorkbenchPanelRect,
  sortWorkbenchPanelsByDesktopOrder,
  updateWorkbenchPanel,
  WORKBENCH_LIMITS,
  cloneWorkbenchLayout,
  reorderWorkbenchPanel,
  workbenchPanelOccupiesGrid,
  workbenchPanelPresentable,
} from './layout'
import WebPresentationFields from '@/features/web-presentation/WebPresentationFields.vue'
import ChannelAppAddDialog from '@/features/channel-app/ChannelAppAddDialog.vue'
import { useIFormStore } from '@/stores/iform'
import { loadWorkbenchResources, type WorkbenchCharacterSource, type WorkbenchResourceOption } from './resources'
import { resolveWorkbenchWebUrl, WORKBENCH_SURFACE_LABELS, workbenchPanelTitle, workbenchSourceChannelId } from './sources'
import type { WorkbenchDevice, WorkbenchLayout, WorkbenchMobileSize, WorkbenchPanelDevices, WorkbenchRect, WorkbenchSource, WorkbenchSurfaceType } from './types'

// 属性面板按编辑目标分区：标题、内容、外观、玩家显隐、展示设备两端共用；
// 桌面目标编辑网格与位置尺寸，手机目标编辑顺序、堆叠高度与移动端展示方式。

const props = defineProps<{
  layout: WorkbenchLayout
  panelId: string
  device: WorkbenchDevice
  worldId: string
  channelId: string
  channelOptions: SelectOption[]
}>()

const emit = defineEmits<{
  change: [layout: WorkbenchLayout]
  rejected: [message: string]
  duplicate: [id: string]
  remove: [id: string]
  select: [id: string]
}>()

const panel = computed(() => props.layout.panels.find(item => item.id === props.panelId) || null)
const panelIndex = computed(() => props.layout.panels.findIndex(item => item.id === props.panelId))

const DEVICE_LABELS: Record<string, string> = { '': '两端', desktop: '仅桌面', mobile: '仅手机' }
const changeDevices = (value: WorkbenchPanelDevices) => {
  if (!panel.value) return
  const next = setWorkbenchPanelDevices(props.layout, panel.value.id, value)
  if (next) emit('change', next)
  else emit('rejected', '桌面网格放不下该面板，请先腾出空间')
}
const changeMobileSize = (value: WorkbenchMobileSize) => patchPanel({ mobileSize: value })
const reorder = (id: string, delta: number) => emit('change', reorderWorkbenchPanel(props.layout, id, delta))
const sortByDesktop = () => {
  const next = sortWorkbenchPanelsByDesktopOrder(props.layout)
  if (next === props.layout) emit('rejected', '手机顺序已与桌面阅读顺序一致')
  else emit('change', next)
}

const kindOptions: SelectOption[] = [
  ...Object.entries(WORKBENCH_SURFACE_LABELS).map(([surface, label]) => ({ label, value: `surface:${surface}` })),
  { label: '聊天（Embed Chat）', value: 'chat' },
  { label: '小剧场', value: 'theater' },
  { label: '外部网页', value: 'web' },
]
const sourceKind = computed(() => {
  const source = panel.value?.source
  if (!source) return ''
  return source.type === 'surface' ? `surface:${source.surface}` : source.type
})

const patchPanel = (patch: Parameters<typeof updateWorkbenchPanel>[2]) => {
  if (!panel.value) return
  emit('change', updateWorkbenchPanel(props.layout, panel.value.id, patch))
}
const patchSource = (patch: Partial<WorkbenchSource>) => {
  if (!panel.value) return
  const source: WorkbenchSource = { ...panel.value.source, ...patch }
  for (const key of Object.keys(source) as (keyof WorkbenchSource)[]) {
    if (source[key] === '' || source[key] === undefined) delete source[key]
  }
  patchPanel({ source })
}

const changeKind = (value: string) => {
  if (!panel.value || value === sourceKind.value) return
  const source: WorkbenchSource = value.startsWith('surface:')
    ? { type: 'surface', surface: value.slice('surface:'.length) as WorkbenchSurfaceType }
    : { type: value as WorkbenchSource['type'] }
  if (source.surface === 'clue-board') source.resourceId = 'main'
  patchPanel({ source })
}

// ---------------------------------------------------------------------------
// 资源目录（只读）：按 surface + 上下文频道加载，过期响应丢弃。

const isCharacter = computed(() => panel.value?.source.type === 'surface' && panel.value.source.surface === 'character')
const isIForm = computed(() => panel.value?.source.type === 'surface' && panel.value.source.surface === 'iform')
const characterSource = ref<WorkbenchCharacterSource>('snapshot')
const characterSourceOptions: SelectOption[] = [
  { label: '频道角色卡快照（只读）', value: 'snapshot' },
  { label: '我的人物卡（仅自己可见）', value: 'personal' },
]
// 来源由已绑定资源推导，保持旧布局和导入导出格式兼容；未绑定面板默认使用快照。
watch(() => [props.panelId, sourceKind.value, panel.value?.source.resourceId] as const, ([id, kind, resourceId], previous) => {
  if (resourceId) characterSource.value = resourceId.startsWith('snapshot:') ? 'snapshot' : 'personal'
  else if (!previous || previous[0] !== id || previous[1] !== kind) characterSource.value = 'snapshot'
}, { immediate: true })
const changeCharacterSource = (value: WorkbenchCharacterSource) => {
  if (value === characterSource.value) return
  characterSource.value = value
  patchSource({ resourceId: '', label: '' })
}

const resourceOptions = ref<WorkbenchResourceOption[]>([])
const resourceLoading = ref(false)
const resourceError = ref('')
const resourceLoadedKey = ref('')
let resourceEpoch = 0

const resourceContextKey = computed(() => {
  const source = panel.value?.source
  if (!source || source.type !== 'surface' || !source.surface) return ''
  return `${props.worldId}\u0000${source.surface}\u0000${workbenchSourceChannelId(source, { worldId: props.worldId, channelId: props.channelId })}\u0000${isCharacter.value ? characterSource.value : ''}`
})

const loadResources = async () => {
  const key = resourceContextKey.value
  const source = panel.value?.source
  const epoch = ++resourceEpoch
  resourceOptions.value = []
  resourceLoadedKey.value = ''
  resourceError.value = ''
  resourceLoading.value = false
  if (!key || !source?.surface) {
    return
  }
  resourceLoading.value = true
  try {
    const options = await loadWorkbenchResources(source.surface, {
      worldId: props.worldId,
      channelId: workbenchSourceChannelId(source, { worldId: props.worldId, channelId: props.channelId }),
      characterSource: characterSource.value,
    })
    if (epoch !== resourceEpoch) return
    resourceOptions.value = options
    resourceLoadedKey.value = key
  } catch {
    if (epoch !== resourceEpoch) return
    resourceOptions.value = []
    resourceLoadedKey.value = ''
    resourceError.value = isCharacter.value
      ? (characterSource.value === 'snapshot' ? '角色卡快照加载失败，请确认来源频道的访问权限后重试。' : '我的人物卡加载失败，请确认来源频道的人物卡 API 可用后重试。')
      : '资源列表加载失败，可直接输入资源 ID'
  } finally {
    if (epoch === resourceEpoch) resourceLoading.value = false
  }
}

watch(resourceContextKey, () => { void loadResources() }, { immediate: true })
onBeforeUnmount(() => { resourceEpoch += 1 })

const resourceSelectOptions = computed<SelectOption[]>(() => resourceOptions.value.map(option => ({
  label: option.hint ? `${option.label}（${option.hint}）` : option.label,
  value: option.value,
})))
const resourceMissing = computed(() => {
  const source = panel.value?.source
  if (!source?.resourceId || resourceLoadedKey.value !== resourceContextKey.value || resourceLoading.value) return false
  return !resourceOptions.value.some(option => option.value === source.resourceId)
})
const changeResource = (value: string | null) => {
  const option = resourceOptions.value.find(item => item.value === value)
  patchSource({ resourceId: (value || '').trim(), label: option?.label || '' })
}

// 布局内就地添加应用：安装到来源频道（或整个世界）后刷新目录并绑定到当前面板。
const iform = useIFormStore()
const addAppVisible = ref(false)
const iformChannelId = computed(() => {
  const source = panel.value?.source
  return source ? workbenchSourceChannelId(source, { worldId: props.worldId, channelId: props.channelId }) : ''
})
// Capabilities are only known for loaded channels; the server enforces the rest.
const canManageIFormChannel = computed(() => iform.capabilities[iformChannelId.value]?.manage !== false)
const bindInstalledApp = async ({ formId }: { formId: string }) => {
  const panelId = props.panelId
  const key = resourceContextKey.value
  const refresh = loadResources()
  const epoch = resourceEpoch
  await refresh
  if (epoch !== resourceEpoch || props.panelId !== panelId || resourceContextKey.value !== key || !isIForm.value) return
  changeResource(formId)
}

const channelMissing = computed(() => {
  const id = panel.value?.source.channelId
  return !!id && id !== props.channelId && !props.channelOptions.some(option => option.value === id)
})
const channelSelectOptions = computed<SelectOption[]>(() => [{ label: '当前布局频道', value: '' }, ...props.channelOptions])

// ---------------------------------------------------------------------------
// 网页

const webDraft = ref('')
watch(() => [props.panelId, panel.value?.source.url] as const, () => { webDraft.value = panel.value?.source.url || '' }, { immediate: true })
const webError = computed(() => {
  if (!webDraft.value.trim()) return ''
  return resolveWorkbenchWebUrl(webDraft.value, window.location.origin).reason
})
const commitWebUrl = () => {
  const value = webDraft.value.trim()
  if (value && webError.value) return
  patchSource({ url: value })
}

// ---------------------------------------------------------------------------
// 位置尺寸

const changeRect = (field: keyof WorkbenchRect, value: number | null) => {
  if (!panel.value || value === null) return
  const rect = { ...panel.value.rect, [field]: field === 'x' || field === 'y' ? value - 1 : value }
  const next = setWorkbenchPanelRect(props.layout, panel.value.id, rect)
  if (next) emit('change', next)
  else emit('rejected', '超出网格或与其他面板重叠')
}

// ---------------------------------------------------------------------------
// 网格与主题

const changeColumns = (value: 12 | 24) => emit('change', changeWorkbenchColumns(props.layout, value))
const changeRows = (value: number | null) => {
  if (value === null) return
  const next = changeWorkbenchRows(props.layout, value)
  if (next) emit('change', next)
  else emit('rejected', `行数不能小于面板占用的 ${minimumWorkbenchRows(props.layout)} 行`)
}
const changeGap = (value: number | null) => {
  if (value === null) return
  const next = cloneWorkbenchLayout(props.layout)
  next.grid.gap = Math.min(WORKBENCH_LIMITS.maxGap, Math.max(0, Math.round(value)))
  emit('change', next)
}
const changeSetting = (key: keyof WorkbenchLayout['settings'], value: string) => {
  const next = cloneWorkbenchLayout(props.layout)
  if (value) (next.settings as Record<string, string>)[key] = value
  else delete next.settings[key]
  emit('change', next)
}
const accentValue = computed(() => props.layout.settings.accent || null)
const changeAccent = (value: string | null) => {
  const normalized = (value || '').slice(0, 7)
  changeSetting('accent', /^#[0-9a-fA-F]{6}$/.test(normalized) ? normalized.toLowerCase() : '')
}
</script>

<template>
  <aside class="wb-inspector" data-sc-ui="workbench-inspector" aria-label="布局属性">
    <template v-if="panel">
      <header class="wb-inspector__header">
        <strong>面板属性</strong>
        <small>{{ panel.id }}</small>
        <NButton size="tiny" quaternary @click="emit('select', '')">布局设置</NButton>
      </header>
      <NForm label-placement="top" size="small" :show-feedback="false" class="wb-inspector__form">
        <NFormItem label="标题">
          <NInput
            :value="panel.title || ''"
            :maxlength="WORKBENCH_LIMITS.maxTitle"
            placeholder="留空时使用资源名称"
            clearable
            @update:value="value => patchPanel({ title: value.trim() })"
          />
        </NFormItem>
        <NFormItem label="内容类型">
          <NSelect :value="sourceKind" :options="kindOptions" @update:value="changeKind" />
        </NFormItem>

        <NFormItem v-if="isCharacter" label="来源">
          <NSelect :value="characterSource" :options="characterSourceOptions" @update:value="changeCharacterSource" />
        </NFormItem>
        <NFormItem v-if="panel.source.type !== 'web'" :label="isCharacter ? '来源频道' : '频道'">
          <NSelect
            :value="panel.source.channelId || ''"
            :options="channelSelectOptions"
            filterable
            @update:value="(value: string) => patchSource({ channelId: value, ...(panel?.source.type === 'surface' && panel.source.surface !== 'clue-board' ? { resourceId: '', label: '' } : {}) })"
          />
        </NFormItem>
        <NAlert v-if="channelMissing" type="warning" :bordered="false" class="wb-inspector__alert">
          引用的频道不在当前世界或你无权访问，请重新选择。
        </NAlert>

        <template v-if="panel.source.type === 'surface' && panel.source.surface !== 'clue-board'">
          <NFormItem :label="isCharacter ? (characterSource === 'snapshot' ? '角色卡快照' : '我的人物卡') : isIForm ? '嵌入控件' : '资源'">
            <div class="wb-inspector__row">
              <NSelect
                :value="panel.source.resourceId || null"
                :options="resourceSelectOptions"
                :loading="resourceLoading"
                filterable
                tag
                clearable
                :placeholder="isCharacter && characterSource === 'snapshot' ? '选择来源频道的角色卡快照' : isIForm ? '选择频道嵌入控件' : '选择或输入资源 ID'"
                @update:value="changeResource"
              />
              <NButton quaternary circle size="small" aria-label="刷新资源列表" :loading="resourceLoading" @click="loadResources">
                <template #icon><NIcon><Refresh /></NIcon></template>
              </NButton>
            </div>
          </NFormItem>
          <NButton v-if="isIForm" size="small" secondary class="wb-inspector__add-app" @click="addAppVisible = true">添加应用并绑定</NButton>
          <p v-if="isCharacter && !resourceLoading && !resourceError && resourceLoadedKey === resourceContextKey && !resourceOptions.length" class="wb-inspector__hint">
            {{ characterSource === 'snapshot' ? '此频道没有可用的角色卡快照，请选择其他来源频道，或由角色拥有者在该频道同步人物卡。' : '此频道没有可用的个人人物卡。' }}
          </p>
          <p v-else-if="isIForm && !resourceLoading && !resourceError && resourceLoadedKey === resourceContextKey && !resourceOptions.length" class="wb-inspector__hint">
            所选频道还没有应用或控件，可点击“添加应用并绑定”直接添加。
          </p>
          <NAlert v-if="resourceError" type="info" :bordered="false" class="wb-inspector__alert">{{ resourceError }}</NAlert>
          <NAlert v-else-if="!panel.source.resourceId" type="warning" :bordered="false" class="wb-inspector__alert">尚未绑定资源，玩家将看到“未绑定”提示。</NAlert>
          <NAlert v-else-if="resourceMissing" type="warning" :bordered="false" class="wb-inspector__alert">
            当前绑定“{{ panel.source.label || panel.source.resourceId }}”不在你可访问的资源列表中，可能已删除或来自其他世界，请重新绑定。
          </NAlert>
          <p v-if="isCharacter" class="wb-inspector__hint">
            {{ characterSource === 'snapshot' ? '展示所选身份最近同步的角色卡，只读并随快照更新。玩家也需要来源频道的读取权限；身份切换或撤回共享后，快照可能失效。' : '个人人物卡只有拥有者可见。共享展示请改选“频道角色卡快照”。' }}
          </p>
        </template>

        <template v-if="panel.source.type === 'web'">
          <NFormItem label="网页地址">
            <NInput
              v-model:value="webDraft"
              placeholder="https://example.com"
              :status="webError ? 'error' : undefined"
              @blur="commitWebUrl"
              @keydown.enter.prevent="commitWebUrl"
            />
          </NFormItem>
          <p v-if="webError" class="wb-inspector__error" role="alert">{{ webError }}</p>
          <NFormItem label="展示方式">
            <NRadioGroup :value="panel.source.display || 'embed'" @update:value="(value: string) => patchSource({ display: value === 'link' ? 'link' : '' })">
              <NRadioButton value="embed">嵌入</NRadioButton>
              <NRadioButton value="link">链接卡片</NRadioButton>
            </NRadioGroup>
          </NFormItem>
          <p class="wb-inspector__hint">外部网页在沙箱中运行，不获得 SealChat 登录态或接口权限；拒绝嵌入的网站请使用链接卡片。</p>
        </template>

        <NFormItem label="外观">
          <NRadioGroup :value="panel.chrome === 'frameless' && !workbenchPanelPresentable(panel) ? 'minimal' : panel.chrome || ''" @update:value="(value: string) => patchPanel({ chrome: value === 'minimal' || value === 'frameless' ? value : '' })">
            <NRadioButton value="">标准</NRadioButton>
            <NRadioButton value="minimal">极简</NRadioButton>
            <NRadioButton v-if="workbenchPanelPresentable(panel)" value="frameless">无框</NRadioButton>
          </NRadioGroup>
        </NFormItem>
        <WebPresentationFields
          v-if="workbenchPanelPresentable(panel)"
          class="wb-inspector__presentation"
          :model-value="panel.presentation"
          :fields="['background', 'bleedPercent', 'interaction']"
          :preset="false"
          :bleed-hint="panel.chrome ? '越界画面最多延伸到布局区域边缘。' : '标准外观会在面板边缘裁剪越界画面。'"
          @update:model-value="value => patchPanel({ presentation: value })"
        />
        <NFormItem label="默认对玩家隐藏">
          <NSwitch :value="panel.hiddenByDefault === true" @update:value="(value: boolean) => patchPanel({ hiddenByDefault: value })" />
        </NFormItem>
        <NFormItem label="显示于">
          <NRadioGroup :value="panel.devices || ''" @update:value="changeDevices">
            <NRadioButton value="">两端</NRadioButton>
            <NRadioButton value="desktop">仅桌面</NRadioButton>
            <NRadioButton value="mobile">仅手机</NRadioButton>
          </NRadioGroup>
        </NFormItem>
        <p class="wb-inspector__hint">设备展示只决定该端默认编排中是否出现，不是权限：玩家仍可切换布局看到它，GM 聚焦时两端都会显示。</p>

        <template v-if="device === 'mobile'">
          <NFormItem label="纵向堆叠高度">
            <NRadioGroup :value="panel.mobileSize || ''" :disabled="panel.devices === 'desktop'" @update:value="changeMobileSize">
              <NRadioButton value="compact">矮</NRadioButton>
              <NRadioButton value="">中</NRadioButton>
              <NRadioButton value="tall">高</NRadioButton>
              <NRadioButton value="fill">满屏</NRadioButton>
            </NRadioGroup>
          </NFormItem>
          <p v-if="layout.settings.mobileMode !== 'stack'" class="wb-inspector__hint">当前为标签页模式，面板始终铺满；高度在“纵向堆叠”模式下生效。</p>
        </template>
        <p v-else-if="!workbenchPanelOccupiesGrid(panel)" class="wb-inspector__hint">仅手机面板不占用桌面网格；改为“两端”或“仅桌面”时会放回原位置或自动找空位。</p>
        <NFormItem v-else label="位置与尺寸（列 / 行 / 宽 / 高）">
          <div class="wb-inspector__rect">
            <NInputNumber :value="panel.rect.x + 1" :min="1" :max="layout.grid.columns" size="small" aria-label="起始列" @update:value="value => changeRect('x', value)" />
            <NInputNumber :value="panel.rect.y + 1" :min="1" :max="layout.grid.rows" size="small" aria-label="起始行" @update:value="value => changeRect('y', value)" />
            <NInputNumber :value="panel.rect.w" :min="1" :max="layout.grid.columns" size="small" aria-label="宽度" @update:value="value => changeRect('w', value)" />
            <NInputNumber :value="panel.rect.h" :min="1" :max="layout.grid.rows" size="small" aria-label="高度" @update:value="value => changeRect('h', value)" />
          </div>
        </NFormItem>
      </NForm>
      <NSpace class="wb-inspector__actions" size="small">
        <template v-if="device === 'mobile'">
          <NButton size="small" :disabled="panelIndex <= 0" @click="reorder(panel.id, -1)">
            <template #icon><NIcon><ArrowUp /></NIcon></template>
            前移
          </NButton>
          <NButton size="small" :disabled="panelIndex >= layout.panels.length - 1" @click="reorder(panel.id, 1)">
            <template #icon><NIcon><ArrowDown /></NIcon></template>
            后移
          </NButton>
        </template>
        <NButton size="small" @click="emit('duplicate', panel.id)">
          <template #icon><NIcon><Copy /></NIcon></template>
          复制
        </NButton>
        <NButton size="small" type="error" secondary @click="emit('remove', panel.id)">
          <template #icon><NIcon><Trash /></NIcon></template>
          删除
        </NButton>
      </NSpace>
      <p v-if="device === 'mobile'" class="wb-inspector__hint">顺序决定手机标签与堆叠顺序，只影响手机编排。复制、删除会同时作用于两端。</p>
      <p v-else class="wb-inspector__hint">画布中可用方向键移动、Shift+方向键调整尺寸。复制、删除会同时作用于两端；手机顺序在“手机”目标中调整。</p>
    </template>

    <template v-else>
      <header class="wb-inspector__header"><strong>{{ device === 'mobile' ? '手机布局' : '桌面布局' }}</strong></header>
      <NForm label-placement="top" size="small" :show-feedback="false" class="wb-inspector__form">
        <template v-if="device === 'mobile'">
          <NFormItem label="展示方式">
            <NRadioGroup :value="layout.settings.mobileMode || ''" @update:value="(value: string) => changeSetting('mobileMode', value)">
              <NRadioButton value="">标签页</NRadioButton>
              <NRadioButton value="stack">纵向堆叠</NRadioButton>
            </NRadioGroup>
          </NFormItem>
          <p class="wb-inspector__hint">标签页：底部切换，一次铺满一个面板，适合地图、聊天等大面板。纵向堆叠：上下滑动浏览，每个面板可设高度，适合多张小卡片。</p>
          <NFormItem label="面板顺序">
            <ol class="wb-inspector__order">
              <li
                v-for="(item, index) in layout.panels"
                :key="item.id"
                :class="{ 'is-off': item.devices === 'desktop' }"
              >
                <button type="button" class="wb-inspector__order-title" @click="emit('select', item.id)">
                  <NIcon v-if="item.devices === 'desktop'" aria-hidden="true"><DeviceDesktop /></NIcon>
                  <NIcon v-else-if="item.devices === 'mobile'" aria-hidden="true"><DeviceMobile /></NIcon>
                  <span>{{ workbenchPanelTitle(item) }}</span>
                  <small v-if="item.devices">{{ DEVICE_LABELS[item.devices] }}</small>
                </button>
                <NButton quaternary circle size="tiny" :disabled="index === 0" :aria-label="`前移 ${workbenchPanelTitle(item)}`" @click="reorder(item.id, -1)">
                  <template #icon><NIcon><ArrowUp /></NIcon></template>
                </NButton>
                <NButton quaternary circle size="tiny" :disabled="index === layout.panels.length - 1" :aria-label="`后移 ${workbenchPanelTitle(item)}`" @click="reorder(item.id, 1)">
                  <template #icon><NIcon><ArrowDown /></NIcon></template>
                </NButton>
              </li>
            </ol>
          </NFormItem>
          <NButton size="small" :disabled="layout.panels.length < 2" @click="sortByDesktop">
            <template #icon><NIcon><SortAscendingNumbers /></NIcon></template>
            按桌面阅读顺序排列
          </NButton>
          <p class="wb-inspector__hint">未调整过的布局按添加顺序排列；“按桌面阅读顺序排列”只在点击时执行，可撤销。</p>
        </template>
        <template v-else>
          <NFormItem label="网格列数">
            <NRadioGroup :value="layout.grid.columns" @update:value="changeColumns">
              <NRadioButton :value="12">12 列</NRadioButton>
              <NRadioButton :value="24">24 列</NRadioButton>
            </NRadioGroup>
          </NFormItem>
          <NFormItem label="网格行数">
            <NInputNumber :value="layout.grid.rows" :min="minimumWorkbenchRows(layout)" :max="WORKBENCH_LIMITS.maxRows" @update:value="changeRows" />
          </NFormItem>
          <NFormItem label="面板间距（px）">
            <div class="wb-inspector__gap-control">
              <NInputNumber :value="layout.grid.gap" :min="0" :max="WORKBENCH_LIMITS.maxGap" @update:value="changeGap" />
              <div class="wb-inspector__gap-presets" role="group" aria-label="快捷间距">
                <NButton size="tiny" :type="layout.grid.gap === 0 ? 'primary' : 'default'" :secondary="layout.grid.gap === 0" :quaternary="layout.grid.gap !== 0" @click="changeGap(0)">贴合</NButton>
                <NButton size="tiny" :type="layout.grid.gap === 4 ? 'primary' : 'default'" :secondary="layout.grid.gap === 4" :quaternary="layout.grid.gap !== 4" @click="changeGap(4)">紧凑</NButton>
                <NButton size="tiny" :type="layout.grid.gap === 8 ? 'primary' : 'default'" :secondary="layout.grid.gap === 8" :quaternary="layout.grid.gap !== 8" @click="changeGap(8)">标准</NButton>
              </div>
            </div>
          </NFormItem>
        </template>
        <p class="wb-inspector__section">外观（两端共用）</p>
        <NFormItem label="面板风格">
          <NRadioGroup :value="layout.settings.panelStyle || ''" @update:value="(value: string) => changeSetting('panelStyle', value)">
            <NRadioButton value="">默认</NRadioButton>
            <NRadioButton value="flat">扁平</NRadioButton>
            <NRadioButton value="outlined">描边</NRadioButton>
            <NRadioButton value="glass">玻璃</NRadioButton>
          </NRadioGroup>
        </NFormItem>
        <NFormItem label="极简操作区">
          <NRadioGroup :value="layout.settings.minimalActionsPlacement === 'outside' ? 'outside' : ''" @update:value="(value: string) => changeSetting('minimalActionsPlacement', value)">
            <NRadioButton value="">内部覆盖</NRadioButton>
            <NRadioButton value="outside">右上外展</NRadioButton>
          </NRadioGroup>
        </NFormItem>
        <NFormItem label="强调色">
          <div class="wb-inspector__row">
            <NColorPicker :value="accentValue" :modes="['hex']" :show-alpha="false" @update:value="changeAccent" />
            <NButton size="small" quaternary :disabled="!layout.settings.accent" @click="changeSetting('accent', '')">跟随主题</NButton>
          </div>
        </NFormItem>
      </NForm>
      <p class="wb-inspector__hint">风格与强调色基于 --sc-* 主题变量，自动适配日间 / 夜间；更深度的样式可通过界面自定义包的 data-sc-ui="workbench*" hook 覆盖。</p>
    </template>
    <ChannelAppAddDialog
      v-if="isIForm"
      v-model:show="addAppVisible"
      :world-id="worldId"
      :channel-id="iformChannelId"
      :can-manage-channel="canManageIFormChannel"
      :can-manage-world="iform.canManageWorldShared"
      :open-after-install="false"
      :show-widgets="false"
      @installed="bindInstalledApp"
    />
  </aside>
</template>

<style scoped>
.wb-inspector { display: flex; flex-direction: column; gap: 10px; min-height: 0; padding: 12px; overflow-y: auto; border-left: 1px solid var(--sc-border-mute, rgba(127, 127, 127, .2)); color: var(--sc-text-primary, inherit); background: var(--sc-bg-surface, #fff); }
.wb-inspector__header { display: flex; align-items: baseline; justify-content: space-between; gap: 8px; }
.wb-inspector__header small { color: var(--sc-text-secondary, #888); font-family: monospace; }
.wb-inspector__form { display: flex; flex-direction: column; gap: 10px; }
.wb-inspector__row { display: flex; width: 100%; align-items: center; gap: 6px; }
.wb-inspector__gap-control { display: flex; width: 100%; flex-direction: column; gap: 6px; }
.wb-inspector__gap-presets { display: flex; gap: 4px; }
.wb-inspector__rect { display: grid; width: 100%; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 6px; }
.wb-inspector__alert { font-size: 12px; }
.wb-inspector__presentation { margin-bottom: 14px; }
.wb-inspector__hint { margin: 0; color: var(--sc-text-secondary, #888); font-size: 12px; line-height: 1.5; }
.wb-inspector__error { margin: -4px 0 0; color: var(--sc-color-error, #d03050); font-size: 12px; }
.wb-inspector__actions { flex-wrap: wrap; }
.wb-inspector__add-app { align-self: flex-start; }
.wb-inspector__section { margin: 6px 0 0; padding-top: 8px; border-top: 1px solid var(--sc-border-mute, rgba(127, 127, 127, .2)); color: var(--sc-text-secondary, #888); font-size: 12px; font-weight: 600; }
.wb-inspector__order { display: flex; width: 100%; margin: 0; padding: 0; flex-direction: column; gap: 2px; list-style: none; }
.wb-inspector__order li { display: flex; align-items: center; gap: 2px; }
.wb-inspector__order li.is-off { opacity: .55; }
.wb-inspector__order-title { display: inline-flex; flex: 1; min-width: 0; align-items: center; gap: 4px; padding: 4px 6px; border: 0; border-radius: 6px; color: inherit; background: transparent; font-size: 13px; text-align: left; cursor: pointer; }
.wb-inspector__order-title:hover, .wb-inspector__order-title:focus-visible { background: var(--sc-bg-hover, rgba(127, 127, 127, .12)); }
.wb-inspector__order-title span { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; -webkit-line-clamp: 1; }
.wb-inspector__order-title small { flex: none; color: var(--sc-text-secondary, #888); font-size: 11px; }
</style>
