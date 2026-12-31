<script setup lang="ts">
import { reactive, watch, computed, ref } from 'vue'
import { useMessage } from 'naive-ui'
import {
  COMPOSER_HINTS_SCALE_LIMITS,
  IDENTITY_QUICK_BAR_LIMITS,
  MESSAGE_IMAGE_SNAPSHOT_WIDTH_LIMITS,
  QUICK_GALLERY_PAGE_SIZE_LIMITS,
  createDefaultDisplaySettings,
  useDisplayStore,
  type DisplaySettings,
} from '@/stores/display'
import { describePaletteThemeSelection } from '@/services/theme/themeSelection'
import { useOnboardingStore } from '@/stores/onboarding'
import {
  downloadDisplaySettingsTransfer,
  exportDisplaySettingsPackage,
  importDisplaySettingsPackage,
} from '@/services/displaySettingsTransfer'
import ShortcutSettingsPanel from './ShortcutSettingsPanel.vue'
import IcOocRoleConfigPanel from './IcOocRoleConfigPanel.vue'
import CustomThemePanel from './CustomThemePanel.vue'
import AvatarStylePanel from './AvatarStylePanel.vue'
import FontSettingsPanel from './FontSettingsPanel.vue'
import MessageNotificationSettingsPanel from './MessageNotificationSettingsPanel.vue'
import {
  buildDisplaySettingsDraftSavePayload,
  syncDisplaySettingsDraft,
} from './displaySettingsDraft'
import type { AvatarVisibilityScope } from '@/stores/displayAvatarVisibility'
import { isUICustomizationSafeSession, setUICustomizationSafeSession } from '@/services/ui-customization/runtime'

interface Props {
  visible: boolean
  settings: DisplaySettings
  initialCategory?: DisplaySettingsCategory
}

const props = defineProps<Props>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'save', value: Partial<DisplaySettings>): void
}>()

const draft = reactive<DisplaySettings>(createDefaultDisplaySettings())
const shortcutPanelVisible = ref(false)
const roleConfigPanelVisible = ref(false)
const customThemePanelVisible = ref(false)
const avatarStylePanelVisible = ref(false)
const fontSettingsPanelVisible = ref(false)
const keywordQuickInputTriggerDraft = ref('/')
const identityQuickSwitchTriggerDraft = ref('/')
const identityVariantQuickSwitchTriggerDraft = ref('=')
const transferProcessing = ref(false)
const importFileInputRef = ref<HTMLInputElement | null>(null)
const display = useDisplayStore()
const onboarding = useOnboardingStore()
const message = useMessage()
const uiCustomizationSafeSession = ref(isUICustomizationSafeSession())
const toggleUICustomizationSafeSession = (disabled: boolean) => {
  uiCustomizationSafeSession.value = disabled
  setUICustomizationSafeSession(disabled)
  message.info(disabled ? '本次会话已停用全部界面自定义' : '本次会话已恢复界面自定义')
}
const timestampFormatOptions = [
  { label: '相对时间（2 分钟前）', value: 'relative' },
  { label: '仅时间（14:35）', value: 'time' },
  { label: '日期 + 时间（2024-05-30 14:35）', value: 'datetime' },
  { label: '日期 + 时间（含秒）', value: 'datetimeSeconds' },
]
const transferMenuOptions = [
  { label: '导出当前配置', key: 'export' },
  { label: '导入 JSON / ZIP', key: 'import' },
]
type DisplaySettingsCategory = 'appearance' | 'reading' | 'input' | 'role' | 'terms' | 'notifications' | 'other'
const displaySettingsCategoryOptions: Array<{ label: string; value: DisplaySettingsCategory }> = [
  { label: '外观', value: 'appearance' },
  { label: '阅读', value: 'reading' },
  { label: '输入', value: 'input' },
  { label: '角色', value: 'role' },
  { label: '术语', value: 'terms' },
  { label: '消息提示', value: 'notifications' },
  { label: '其他', value: 'other' },
]
const activeSettingsCategory = ref<DisplaySettingsCategory>('appearance')
const layoutModeOptions: Array<{ label: string; value: DisplaySettings['layout'] }> = [
  { label: '气泡模式', value: 'bubble' },
  { label: '紧凑模式', value: 'compact' },
]
type PaletteMode = DisplaySettings['palette'] | 'system'
const paletteModeOptions: Array<{ label: string; value: PaletteMode }> = [
  { label: '跟随系统', value: 'system' },
  { label: '日间模式', value: 'day' },
  { label: '夜间模式', value: 'night' },
]
const activePaletteMode = computed<PaletteMode>(() => draft.followSystemTheme ? 'system' : draft.palette)
const setPaletteMode = (mode: PaletteMode) => {
  if (mode === 'system') {
    draft.followSystemTheme = true
    return
  }
  draft.followSystemTheme = false
  draft.palette = mode
}
const avatarVisibilityScopeOptions: Array<{ label: string; value: AvatarVisibilityScope }> = [
  { label: '全部', value: 'all' },
  { label: '场内', value: 'ic' },
  { label: '场外', value: 'ooc' },
]
const botBadgeStyleOptions: Array<{ label: string; value: DisplaySettings['botBadgeStyle'] }> = [
  { label: '蓝底', value: 'solidBlue' },
  { label: '昵称底', value: 'solidTone' },
  { label: '描边', value: 'outline' },
  { label: '骰子', value: 'dice' },
]
const sendShortcutOptions: Array<{ label: string; value: DisplaySettings['sendShortcut'] }> = [
  { label: 'Enter 直接发送', value: 'enter' },
  { label: 'Ctrl / Cmd + Enter 发送', value: 'ctrlEnter' },
]
const interjectSwitchRuleOptions: Array<{ label: string; value: DisplaySettings['interjectSwitchRule'] }> = [
  { label: '反转场内外', value: 'invert' },
  { label: '不反转', value: 'preserve' },
  { label: '固定场外', value: 'forceOoc' },
  { label: '固定场内', value: 'forceIc' },
]
const composerHintsPositionOptions: Array<{ label: string; value: DisplaySettings['composerHintsPosition'] }> = [
  { label: '左', value: 'left' },
  { label: '中', value: 'center' },
  { label: '右', value: 'right' },
]
const typingPreviewPlacementOptions: Array<{ label: string; value: DisplaySettings['typingPreviewPlacement'] }> = [
  { label: '独立区域', value: 'standalone' },
  { label: '融入消息流', value: 'timeline' },
]
const editingSelfActionsPlacementOptions: Array<{ label: string; value: DisplaySettings['editingSelfActionsPlacement'] }> = [
  { label: '左置', value: 'left' },
  { label: '右置', value: 'right' },
]

const syncFavoriteBar = (source?: DisplaySettings) => {
  if (!source) return
  draft.favoriteChannelBarEnabled = source.favoriteChannelBarEnabled
}

const extractSingleTriggerChar = (value: string | null | undefined) => {
  const [firstChar = ''] = Array.from(value ?? '')
  return firstChar
}

const syncTriggerDrafts = (source?: DisplaySettings) => {
  keywordQuickInputTriggerDraft.value = source?.worldKeywordQuickInputTrigger || '/'
  identityQuickSwitchTriggerDraft.value = source?.identityQuickSwitchTrigger || '/'
  identityVariantQuickSwitchTriggerDraft.value = source?.identityVariantQuickSwitchTrigger || '='
}

const updateTriggerDraft = (
  key: 'worldKeywordQuickInputTrigger' | 'identityQuickSwitchTrigger' | 'identityVariantQuickSwitchTrigger',
  value: string,
) => {
  const normalized = extractSingleTriggerChar(value)
  if (key === 'worldKeywordQuickInputTrigger') {
    keywordQuickInputTriggerDraft.value = normalized
  } else if (key === 'identityQuickSwitchTrigger') {
    identityQuickSwitchTriggerDraft.value = normalized
  } else {
    identityVariantQuickSwitchTriggerDraft.value = normalized
  }
  if (!normalized) {
    return
  }
  draft[key] = normalized
}

const finalizeTriggerDraft = (key: 'worldKeywordQuickInputTrigger' | 'identityQuickSwitchTrigger' | 'identityVariantQuickSwitchTrigger') => {
  const current = key === 'worldKeywordQuickInputTrigger'
    ? keywordQuickInputTriggerDraft.value
    : key === 'identityQuickSwitchTrigger'
      ? identityQuickSwitchTriggerDraft.value
      : identityVariantQuickSwitchTriggerDraft.value
  const fallback = key === 'identityVariantQuickSwitchTrigger' ? '=' : '/'
  const normalized = extractSingleTriggerChar(current) || fallback
  if (key === 'worldKeywordQuickInputTrigger') {
    keywordQuickInputTriggerDraft.value = normalized
  } else if (key === 'identityQuickSwitchTrigger') {
    identityQuickSwitchTriggerDraft.value = normalized
  } else {
    identityVariantQuickSwitchTriggerDraft.value = normalized
  }
  draft[key] = normalized
}

const handleIdentityQuickSwitchTriggerUpdate = (value: string) => {
  updateTriggerDraft('identityQuickSwitchTrigger', value)
}

const handleIdentityQuickSwitchTriggerBlur = () => {
  finalizeTriggerDraft('identityQuickSwitchTrigger')
}

const handleIdentityVariantQuickSwitchTriggerUpdate = (value: string) => {
  updateTriggerDraft('identityVariantQuickSwitchTrigger', value)
}

const handleIdentityVariantQuickSwitchTriggerBlur = () => {
  finalizeTriggerDraft('identityVariantQuickSwitchTrigger')
}

const handleKeywordQuickInputTriggerUpdate = (value: string) => {
  updateTriggerDraft('worldKeywordQuickInputTrigger', value)
}

const handleKeywordQuickInputTriggerBlur = () => {
  finalizeTriggerDraft('worldKeywordQuickInputTrigger')
}

// Sync avatar settings when AvatarStylePanel closes (it saves directly to store)
watch(avatarStylePanelVisible, (visible) => {
  if (!visible) {
    draft.avatarSize = display.settings.avatarSize
    draft.avatarBorderRadius = display.settings.avatarBorderRadius
  }
})

watch(
  () => props.settings,
  (value) => {
    if (!value) return
    syncTriggerDrafts(value)
    syncDisplaySettingsDraft(draft, value)
  },
  { deep: true, immediate: true },
)

watch(
  () => [props.visible, props.initialCategory] as const,
  ([visible, category]) => {
    if (!visible || !category) return
    activeSettingsCategory.value = category
  },
  { immediate: true },
)

const previewClasses = computed(() => [
  'display-preview',
  `display-preview--${draft.followSystemTheme ? display.palette : draft.palette}`,
  `display-preview--${draft.layout}`,
])

const previewStyleVars = computed(() => ({
  '--chat-font-size': `${draft.fontSize / 16}rem`,
  '--chat-line-height': `${draft.lineHeight}`,
  '--chat-letter-spacing': `${draft.letterSpacing}px`,
  '--chat-bubble-gap': `${draft.bubbleGap}px`,
  '--chat-compact-gap': `${draft.compactBubbleGap}px`,
  '--chat-localized-bubble-offset': `${draft.localizedBubbleVisualOffset}px`,
  '--chat-localized-avatar-side-offset': `${draft.localizedAvatarSideOffset}px`,
  '--chat-paragraph-spacing': `${draft.paragraphSpacing}px`,
  '--chat-message-padding-x': `${draft.messagePaddingX}px`,
  '--chat-message-padding-y': `${draft.messagePaddingY}px`,
  '--chat-avatar-size': `${draft.avatarSize}px`,
  '--chat-avatar-radius': draft.avatarBorderRadius >= 50 ? '50%' : `${draft.avatarBorderRadius}%`,
}))

const formatPxTooltip = (value: number) => `${Math.round(value)}px`
const formatPercentTooltip = (value: number) => `${Math.round(value)}%`
const formatLetterSpacingTooltip = (value: number) => `${value.toFixed(1)}px`
const formatLineHeightTooltip = (value: number) => value.toFixed(2)
type NumericSettingKey =
  | 'fontSize'
  | 'lineHeight'
  | 'letterSpacing'
  | 'bubbleGap'
  | 'compactBubbleGap'
  | 'localizedBubbleVisualOffset'
  | 'localizedAvatarSideOffset'
  | 'paragraphSpacing'
  | 'messagePaddingX'
  | 'messagePaddingY'
  | 'historyNavigationOpacity'
  | 'quickGalleryPageSize'
  | 'messageImageSnapshotWidth'
  | 'identityQuickBarLimit'
const handleNumericInput = (key: NumericSettingKey, value: number | null) => {
  if (value === null) return
  draft[key] = value as DisplaySettings[NumericSettingKey]
}
const handleQuickGalleryPageSizeUpdate = (value: number | null) => handleNumericInput('quickGalleryPageSize', value)
const handleMessageImageSnapshotWidthUpdate = (value: number | null) => handleNumericInput('messageImageSnapshotWidth', value)
const handleIdentityQuickBarLimitUpdate = (value: number | null) => handleNumericInput('identityQuickBarLimit', value)
const handleFontSizeUpdate = (value: number | null) => handleNumericInput('fontSize', value)
const handleLineHeightUpdate = (value: number | null) => handleNumericInput('lineHeight', value)
const handleLetterSpacingUpdate = (value: number | null) => handleNumericInput('letterSpacing', value)
const handleBubbleGapUpdate = (value: number | null) => handleNumericInput('bubbleGap', value)
const handleCompactBubbleGapUpdate = (value: number | null) => handleNumericInput('compactBubbleGap', value)
const handleLocalizedBubbleVisualOffsetUpdate = (value: number | null) => handleNumericInput('localizedBubbleVisualOffset', value)
const handleLocalizedAvatarSideOffsetUpdate = (value: number | null) => handleNumericInput('localizedAvatarSideOffset', value)
const handleParagraphSpacingUpdate = (value: number | null) => handleNumericInput('paragraphSpacing', value)
const handleMessagePaddingXUpdate = (value: number | null) => handleNumericInput('messagePaddingX', value)
const handleMessagePaddingYUpdate = (value: number | null) => handleNumericInput('messagePaddingY', value)
const handleHistoryNavigationOpacityUpdate = (value: number | null) => handleNumericInput('historyNavigationOpacity', value)

const handleRestoreDefaults = () => {
  const defaults = createDefaultDisplaySettings()
  Object.assign(draft, defaults)
  syncTriggerDrafts(defaults)
  syncFavoriteBar(props.settings)
  display.resetPaletteThemeBindings()
}

const handleNotificationSettingsUpdate = (patch: Partial<DisplaySettings>) => {
  Object.assign(draft, patch)
}

const handleClose = () => emit('update:visible', false)

const deepEqual = (a: any, b: any): boolean => {
  if (a === b) return true
  if (a === null || b === null) return a === b
  if (typeof a !== typeof b) return false
  if (typeof a !== 'object') return false

  if (Array.isArray(a) || Array.isArray(b)) {
    if (!Array.isArray(a) || !Array.isArray(b)) return false
    if (a.length !== b.length) return false
    for (let i = 0; i < a.length; i += 1) {
      if (!deepEqual(a[i], b[i])) return false
    }
    return true
  }

  const aKeys = Object.keys(a).sort()
  const bKeys = Object.keys(b).sort()
  if (aKeys.length !== bKeys.length) return false
  for (let i = 0; i < aKeys.length; i += 1) {
    const k = aKeys[i]
    if (k !== bKeys[i]) return false
    if (!deepEqual(a[k], b[k])) return false
  }
  return true
}

const AUTO_SAVE_DEBOUNCE_MS = 150
let autoSaveTimer: number | undefined
const clearAutoSaveTimer = () => {
  if (typeof window === 'undefined') return
  if (autoSaveTimer === undefined) return
  window.clearTimeout(autoSaveTimer)
  autoSaveTimer = undefined
}
const scheduleAutoSave = () => {
  if (typeof window === 'undefined') return
  if (!props.visible) return

  clearAutoSaveTimer()

  autoSaveTimer = window.setTimeout(() => {
    const next = buildDisplaySettingsDraftSavePayload(draft)
    const cur = buildDisplaySettingsDraftSavePayload(props.settings)
    if (deepEqual(next, cur)) return
    emit('save', next)
  }, AUTO_SAVE_DEBOUNCE_MS)
}

const flushAutoSave = () => {
  const next = buildDisplaySettingsDraftSavePayload(draft)
  const cur = buildDisplaySettingsDraftSavePayload(props.settings)
  if (deepEqual(next, cur)) return
  emit('save', next)
}

const handleSaveSettings = () => {
  clearAutoSaveTimer()
  flushAutoSave()
  message.success('设置已保存')
}

const handleExportSettings = async () => {
  if (transferProcessing.value) return
  transferProcessing.value = true
  try {
    clearAutoSaveTimer()
    flushAutoSave()
    const result = await exportDisplaySettingsPackage(display.settings)
    downloadDisplaySettingsTransfer(result.blob, result.filename)
    if (result.warnings.length > 0) {
      message.warning(result.warnings.join('\n'))
    }
    message.success(result.format === 'zip' ? '配置已导出为 ZIP（含字体文件）' : '配置已导出为 JSON')
  } catch (error: any) {
    message.error(error?.message || '导出配置失败')
  } finally {
    transferProcessing.value = false
  }
}

const handleTriggerImport = () => {
  if (transferProcessing.value) return
  clearAutoSaveTimer()
  importFileInputRef.value?.click()
}

const handleImportFile = async (event: Event) => {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file) return
  transferProcessing.value = true
  try {
    const result = await importDisplaySettingsPackage(file)
    await display.replaceSettings(result.settings, { restoreFontAsset: result.importedFont })
    if (result.warnings.length > 0) {
      message.warning(result.warnings.join('\n'))
    }
    message.success(result.importedFont ? '配置导入成功，字体文件已恢复' : '配置导入成功')
  } catch (error: any) {
    message.error(error?.message || '导入配置失败')
  } finally {
    input.value = ''
    transferProcessing.value = false
  }
}

const handleTransferAction = async (key: string | number) => {
  if (key === 'export') {
    await handleExportSettings()
    return
  }
  if (key === 'import') {
    handleTriggerImport()
  }
}

watch(
  draft,
  () => {
    scheduleAutoSave()
  },
  { deep: true },
)

watch(
  () => props.visible,
  (visible, prevVisible) => {
    // If user closes the modal right after editing, flush pending changes once.
    if (!visible && prevVisible) {
      clearAutoSaveTimer()
      flushAutoSave()
      return
    }
    if (visible) return
    clearAutoSaveTimer()
  },
)

const handleOpenTutorialHub = () => {
  onboarding.restart()
  emit('update:visible', false)
}

const paletteThemeSummaries = computed(() => (['day', 'night'] as const).map((palette) => ({
  palette,
  label: palette === 'day' ? '日间主题' : '夜间主题',
  active: display.palette === palette,
  themeLabel: describePaletteThemeSelection(
    display.getPaletteThemeBinding(palette),
    display.getResolvedThemeSelection(undefined, palette),
  ),
})))
const themeManagerMetaLabel = computed(() => `平台主题 ${display.platformThemes.length} · 个人主题 ${display.settings.customThemes.length}`)
</script>

<template>
  <n-modal
    class="display-settings-modal sc-fluid-modal sc-fluid-modal--display-settings"
    preset="card"
    :show="props.visible"
    title="常规设置"
    :style="{ width: 'min(1120px, calc(100vw - 32px))' }"
    @update:show="emit('update:visible', $event)"
  >
    <div class="display-settings">
      <p class="display-settings__autosave-hint">更改会自动保存并立即生效。</p>
      <div class="display-settings__category-switch" role="tablist" aria-label="常规设置分类">
        <button
          v-for="option in displaySettingsCategoryOptions"
          :key="option.value"
          type="button"
          class="display-settings__category-tab"
          :class="{ 'display-settings__category-tab--active': activeSettingsCategory === option.value }"
          :aria-selected="activeSettingsCategory === option.value"
          role="tab"
          @click="activeSettingsCategory = option.value"
        >
          {{ option.label }}
        </button>
      </div>

      <div class="display-settings__content">
      <section v-if="activeSettingsCategory === 'appearance'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">版式</p>
            <p class="section-desc">气泡模式强调对话气泡，紧凑模式更接近论坛流</p>
          </div>
        </header>
        <div class="setting-mode-grid layout-mode-grid">
          <n-button
            v-for="option in layoutModeOptions"
            :key="option.value"
            size="small"
            block
            class="setting-mode-button"
            :type="draft.layout === option.value ? 'primary' : 'default'"
            :secondary="draft.layout !== option.value"
            :aria-pressed="draft.layout === option.value"
            @click="draft.layout = option.value"
          >
            <span class="setting-mode-button__label">{{ option.label }}</span>
          </n-button>
        </div>
      </section>

      <section v-if="activeSettingsCategory === 'appearance'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">主题</p>
            <p class="section-desc">在日间/夜间模式切换，或跟随系统自动切换</p>
          </div>
        </header>
        <div class="setting-mode-grid palette-mode-grid">
          <n-button
            v-for="option in paletteModeOptions"
            :key="option.value"
            size="small"
            block
            class="setting-mode-button"
            :type="activePaletteMode === option.value ? 'primary' : 'default'"
            :secondary="activePaletteMode !== option.value"
            :aria-pressed="activePaletteMode === option.value"
            @click="setPaletteMode(option.value)"
          >
            <span class="setting-mode-button__label">{{ option.label }}</span>
          </n-button>
        </div>
      </section>

      <section v-if="activeSettingsCategory === 'appearance'" class="display-settings__section display-settings__section--wide">
        <header>
          <div>
            <p class="section-title">主题管理</p>
            <p class="section-desc">分别为日间与夜间指定平台主题或个人主题，并管理个人主题库</p>
          </div>
        </header>
        <div class="theme-management-row">
          <div class="theme-management-summary">
            <div class="palette-theme-summary">
              <div
                v-for="item in paletteThemeSummaries"
                :key="item.palette"
                class="palette-theme-summary__item"
                :class="{ 'palette-theme-summary__item--active': item.active }"
              >
                <span class="palette-theme-summary__label">
                  {{ item.label }}
                  <span v-if="item.active" class="palette-theme-summary__current">当前</span>
                </span>
                <span class="active-theme-name">{{ item.themeLabel }}</span>
              </div>
            </div>
            <span class="theme-management-meta">{{ themeManagerMetaLabel }}</span>
          </div>
          <n-button secondary size="small" @click="customThemePanelVisible = true">
            打开主题管理
          </n-button>
          <n-tooltip trigger="hover">
            <template #trigger>
              <n-button
                circle
                size="tiny"
                quaternary
                @click="customThemePanelVisible = true"
              >
                <template #icon>
                  <n-icon size="16">
                    <svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                      <path d="M12 20a8 8 0 1 0 0-16 8 8 0 0 0 0 16Z"></path>
                      <path d="M12 14a2 2 0 1 0 0-4 2 2 0 0 0 0 4Z"></path>
                      <path d="M12 2v2"></path>
                      <path d="M12 22v-2"></path>
                      <path d="m17 20.66-1-1.73"></path>
                      <path d="M11 10.27 7 3.34"></path>
                      <path d="m20.66 17-1.73-1"></path>
                      <path d="m3.34 7 1.73 1"></path>
                      <path d="M14 12h8"></path>
                      <path d="M2 12h2"></path>
                      <path d="m20.66 7-1.73 1"></path>
                      <path d="m3.34 17 1.73-1"></path>
                      <path d="m17 3.34-1 1.73"></path>
                      <path d="m11 13.73-4 6.93"></path>
                    </svg>
                  </n-icon>
                </template>
              </n-button>
            </template>
            打开主题管理抽屉
          </n-tooltip>
        </div>
      </section>

      <section v-if="activeSettingsCategory === 'appearance'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">全局字体</p>
            <p class="section-desc">设置聊天与界面正文所使用的全局字体</p>
          </div>
        </header>
        <div class="font-settings-row">
          <n-button secondary size="small" @click="fontSettingsPanelVisible = true">
            打开字体设置
          </n-button>
          <span class="active-theme-name">
            当前：{{ display.settings.globalFontFamily || '系统默认字体链' }}
          </span>
        </div>
      </section>

      <section v-if="activeSettingsCategory === 'appearance'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">头像显示</p>
            <p class="section-desc">隐藏头像可获得更紧凑的布局</p>
          </div>
        </header>
        <div class="avatar-display-row">
          <n-switch v-model:value="draft.showAvatar">
            <template #checked>显示头像</template>
            <template #unchecked>隐藏头像</template>
          </n-switch>
          <n-tooltip trigger="hover">
            <template #trigger>
              <n-button
                circle
                size="tiny"
                quaternary
                :disabled="!draft.showAvatar"
                @click="avatarStylePanelVisible = true"
              >
                <template #icon>
                  <n-icon size="16">
                    <svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                      <path d="M12 20a8 8 0 1 0 0-16 8 8 0 0 0 0 16Z"></path>
                      <path d="M12 14a2 2 0 1 0 0-4 2 2 0 0 0 0 4Z"></path>
                      <path d="M12 2v2"></path>
                      <path d="M12 22v-2"></path>
                      <path d="m17 20.66-1-1.73"></path>
                      <path d="M11 10.27 7 3.34"></path>
                      <path d="m20.66 17-1.73-1"></path>
                      <path d="m3.34 7 1.73 1"></path>
                      <path d="M14 12h8"></path>
                      <path d="M2 12h2"></path>
                      <path d="m20.66 7-1.73 1"></path>
                      <path d="m3.34 17 1.73-1"></path>
                      <path d="m17 3.34-1 1.73"></path>
                      <path d="m11 13.73-4 6.93"></path>
                    </svg>
                  </n-icon>
                </template>
              </n-button>
            </template>
            样式设定
          </n-tooltip>
          <n-radio-group
            v-model:value="draft.avatarVisibilityScope"
            size="small"
            :disabled="!draft.showAvatar"
          >
            <n-radio-button
              v-for="option in avatarVisibilityScopeOptions"
              :key="option.value"
              :value="option.value"
            >
              {{ option.label }}
            </n-radio-button>
          </n-radio-group>
        </div>
      </section>

      <section v-if="activeSettingsCategory === 'appearance'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">简洁输入框</p>
            <p class="section-desc">开启后底部只保留精简主栏，完整按钮通过加号显示到顶部工具栏区域</p>
          </div>
        </header>
        <n-switch v-model:value="draft.mobileMinimalInputEnabled">
          <template #checked>已启用</template>
          <template #unchecked>已关闭</template>
        </n-switch>
      </section>

      <section v-if="activeSettingsCategory === 'appearance'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">输入时自动隐藏小剧场</p>
            <p class="section-desc">移动端竖屏输入消息时收起小剧场，为聊天与键盘腾出空间</p>
          </div>
        </header>
        <n-switch v-model:value="draft.mobileTheaterHideWhileTyping">
          <template #checked>已启用</template>
          <template #unchecked>已关闭</template>
        </n-switch>
      </section>

      <section v-if="activeSettingsCategory === 'appearance'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">移动端自动启用小剧场画中画模式</p>
            <p class="section-desc">移动端竖屏进入小剧场时，将舞台显示为右上角悬浮小窗</p>
          </div>
        </header>
        <n-switch v-model:value="draft.mobileTheaterPipEnabled">
          <template #checked>已启用</template>
          <template #unchecked>已关闭</template>
        </n-switch>
      </section>

      <section v-if="activeSettingsCategory === 'other'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">频道未读小蓝点</p>
            <p class="section-desc">在顶部当前频道名右侧显示其他频道未读提醒</p>
          </div>
        </header>
        <n-switch v-model:value="draft.channelAggregateBadgeEnabled">
          <template #checked>显示徽标</template>
          <template #unchecked>隐藏徽标</template>
        </n-switch>
      </section>

      <section v-if="activeSettingsCategory === 'notifications'" class="display-settings__section display-settings__section--wide">
        <header>
          <div>
            <p class="section-title">消息提示</p>
            <p class="section-desc">集中管理聊天区域提醒、提示音与浏览器通知。</p>
          </div>
        </header>
        <MessageNotificationSettingsPanel
          :settings="draft"
          @update="handleNotificationSettingsUpdate"
        />
      </section>

      <section v-if="activeSettingsCategory === 'appearance'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">BOT 徽标样式</p>
            <p class="section-desc">控制机器人消息昵称旁的识别标记</p>
          </div>
        </header>
        <div class="bot-badge-style-grid">
          <n-button
            v-for="option in botBadgeStyleOptions"
            :key="option.value"
            size="small"
            block
            class="bot-badge-style-button"
            :type="draft.botBadgeStyle === option.value ? 'primary' : 'default'"
            :secondary="draft.botBadgeStyle !== option.value"
            :aria-pressed="draft.botBadgeStyle === option.value"
            @click="draft.botBadgeStyle = option.value"
          >
            <span class="bot-badge-style-button__inner">
              <span
                class="bot-badge-preview"
                :class="`bot-badge-preview--${option.value}`"
              >
                {{ option.value === 'dice' ? '🎲' : 'BOT' }}
              </span>
              <span class="bot-badge-style-button__label">{{ option.label }}</span>
            </span>
          </n-button>
        </div>
      </section>

      <section v-if="activeSettingsCategory === 'appearance'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">头像装饰性能</p>
            <p class="section-desc">低性能模式下优先使用静态兜底资源；若动效装饰未配置兜底图，则直接隐藏动效层</p>
          </div>
        </header>
        <n-switch v-model:value="draft.preferStaticAvatarDecoration">
          <template #checked>低性能模式</template>
          <template #unchecked>默认模式</template>
        </n-switch>
      </section>

      <section v-if="activeSettingsCategory === 'appearance'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">显示聊天装扮</p>
            <p class="section-desc">展示频道角色设置的气泡 / 行装扮与装饰图层；关闭后所有消息按当前主题原样显示，只影响本机，不会修改任何角色或消息</p>
          </div>
        </header>
        <n-switch v-model:value="draft.chatSkinEnabled">
          <template #checked>显示</template>
          <template #unchecked>隐藏</template>
        </n-switch>
      </section>

      <section v-if="activeSettingsCategory === 'appearance'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">背景消息场内外区分</p>
            <p class="section-desc">频道背景或玻璃背景开启时，使用半透明色调区分场内与场外消息；关闭后恢复全透明显示</p>
          </div>
        </header>
        <n-switch v-model:value="draft.backgroundMessageToneEnabled">
          <template #checked>增强区分</template>
          <template #unchecked>全透明</template>
        </n-switch>
      </section>

      <section v-if="activeSettingsCategory === 'appearance'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">界面自定义安全模式</p>
            <p class="section-desc">仅当前标签页会话生效，临时停用平台与世界的全部自定义 CSS / JavaScript；刷新后仍保持，关闭标签页后自动失效</p>
          </div>
        </header>
        <n-switch :value="uiCustomizationSafeSession" @update:value="toggleUICustomizationSafeSession">
          <template #checked>本次会话已停用</template>
          <template #unchecked>正常加载</template>
        </n-switch>
      </section>

      <section v-if="activeSettingsCategory === 'appearance'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">“更多”功能展示</p>
            <p class="section-desc">控制顶部功能栏点击“更多”后的展示方式</p>
          </div>
        </header>
        <n-switch v-model:value="draft.actionRibbonExpandMoreEnabled">
          <template #checked>多行展开</template>
          <template #unchecked>下拉菜单</template>
        </n-switch>
      </section>

      <section v-if="activeSettingsCategory === 'reading'" class="display-settings__section display-settings__section--wide">
        <header>
          <div>
            <p class="section-title">合并连续消息</p>
            <p class="section-desc">相邻同角色消息视作一段，拖动可拆分</p>
          </div>
        </header>
        <n-switch v-model:value="draft.mergeNeighbors">
          <template #checked>已启用</template>
          <template #unchecked>已关闭</template>
        </n-switch>
      </section>

      <section v-if="activeSettingsCategory === 'reading'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">拖拽指示线</p>
            <p class="section-desc">拖动消息排序时显示蓝色指示线</p>
          </div>
        </header>
        <n-switch v-model:value="draft.showDragIndicator">
          <template #checked>显示指示线</template>
          <template #unchecked>隐藏指示线</template>
        </n-switch>
      </section>

      <section v-if="activeSettingsCategory === 'reading'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">移动端拖动需长按</p>
            <p class="section-desc">仅移动端生效，长按左侧拖动控件后才会开始拖动消息，减少误触发</p>
          </div>
        </header>
        <n-switch v-model:value="draft.mobileMessageDragLongPressEnabled">
          <template #checked>已启用</template>
          <template #unchecked>已关闭</template>
        </n-switch>
      </section>

      <section v-if="activeSettingsCategory === 'reading'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">新消息弱高亮</p>
            <p class="section-desc">新到达消息会短暂显示轻微高亮，包括自己发出和别人发来的消息</p>
          </div>
        </header>
        <n-switch v-model:value="draft.highlightNewlySentMessage">
          <template #checked>已启用</template>
          <template #unchecked>已关闭</template>
        </n-switch>
      </section>

      <section v-if="activeSettingsCategory === 'reading'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">战报总结卡片展示</p>
            <p class="section-desc">控制战报总结卡片显示时默认展开或折叠</p>
          </div>
        </header>
        <n-switch v-model:value="draft.battleReportCardExpandedByDefault">
          <template #checked>默认展开</template>
          <template #unchecked>默认折叠</template>
        </n-switch>
      </section>

      <section v-if="activeSettingsCategory === 'input'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">实时预览</p>
            <p class="section-desc">开启后，输入内容会在聊天框上方即时渲染成消息预览</p>
          </div>
        </header>
        <n-switch v-model:value="draft.showInputPreview">
          <template #checked>预览开启</template>
          <template #unchecked>预览关闭</template>
        </n-switch>
      </section>

      <section v-if="activeSettingsCategory === 'input'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">实时预览位置</p>
            <p class="section-desc">独立区域显示在消息流下方；融入消息流时，自己和他人的输入预览按预计发送后的顺序与已发送消息交错显示。只影响本机显示，不改变广播与消息排序</p>
          </div>
        </header>
        <div class="setting-mode-grid editing-actions-placement-grid">
          <n-button
            v-for="option in typingPreviewPlacementOptions"
            :key="option.value"
            size="small"
            block
            class="setting-mode-button"
            :type="draft.typingPreviewPlacement === option.value ? 'primary' : 'default'"
            :secondary="draft.typingPreviewPlacement !== option.value"
            :aria-pressed="draft.typingPreviewPlacement === option.value"
            @click="draft.typingPreviewPlacement = option.value"
          >
            <span class="setting-mode-button__label">{{ option.label }}</span>
          </n-button>
        </div>
      </section>

      <section v-if="activeSettingsCategory === 'input'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">PDF 复制粘贴优化</p>
            <p class="section-desc">粘贴普通文本时按中文模式去除空格与换行，并将全角字母、数字转为半角；英文单词间空格和段落换行也会被移除。命令、代码及消息标记保持原样</p>
          </div>
        </header>
        <n-switch v-model:value="draft.pdfPasteOptimizationEnabled">
          <template #checked>已开启</template>
          <template #unchecked>已关闭</template>
        </n-switch>
      </section>

      <section v-if="activeSettingsCategory === 'input'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">左滑引用消息</p>
            <p class="section-desc">移动端向左拉动消息，右侧圆环填满即引用，无需长按或松手，保留已有草稿</p>
          </div>
        </header>
        <n-switch v-model:value="draft.mobileSwipeToReplyEnabled">
          <template #checked>已开启</template>
          <template #unchecked>已关闭</template>
        </n-switch>
      </section>

      <section v-if="activeSettingsCategory === 'input'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">上传图片时打开编辑器</p>
            <p class="section-desc">通过输入工具区选择图片后打开编辑器；关闭后直接插入输入框，与拖入或粘贴图片一致</p>
          </div>
        </header>
        <n-switch v-model:value="draft.inputToolbarImageEditorEnabled">
          <template #checked>已开启</template>
          <template #unchecked>已关闭</template>
        </n-switch>
      </section>

      <section v-if="activeSettingsCategory === 'input'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">编辑时自动居中消息</p>
            <p class="section-desc">开始编辑时，将正在编辑的消息平滑滚动到聊天区中央</p>
          </div>
        </header>
        <n-switch v-model:value="draft.centerMessageOnEdit">
          <template #checked>已开启</template>
          <template #unchecked>已关闭</template>
        </n-switch>
      </section>

      <section v-if="activeSettingsCategory === 'input'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">编辑消息按钮位置</p>
            <p class="section-desc">控制编辑自己消息时“保存 / 取消”按钮显示在预览下方左侧或右侧</p>
          </div>
        </header>
        <div class="setting-mode-grid editing-actions-placement-grid">
          <n-button
            v-for="option in editingSelfActionsPlacementOptions"
            :key="option.value"
            size="small"
            block
            class="setting-mode-button"
            :type="draft.editingSelfActionsPlacement === option.value ? 'primary' : 'default'"
            :secondary="draft.editingSelfActionsPlacement !== option.value"
            :aria-pressed="draft.editingSelfActionsPlacement === option.value"
            @click="draft.editingSelfActionsPlacement = option.value"
          >
            <span class="setting-mode-button__label">{{ option.label }}</span>
          </n-button>
        </div>
      </section>

      <section v-if="activeSettingsCategory === 'reading'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">置顶消息显示</p>
            <p class="section-desc">控制聊天顶部置顶消息区域是否显示</p>
          </div>
        </header>
        <n-switch v-model:value="draft.showPinnedMessages">
          <template #checked>显示置顶消息</template>
          <template #unchecked>隐藏置顶消息</template>
        </n-switch>
      </section>

      <section v-if="activeSettingsCategory === 'reading'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">历史浏览控件不透明度</p>
            <p class="section-desc">控制历史提示与回到底部按钮，旁观模式同样生效</p>
          </div>
        </header>
        <div class="control-input">
          <n-slider
            v-model:value="draft.historyNavigationOpacity"
            :min="20"
            :max="100"
            :step="5"
            :format-tooltip="formatPercentTooltip"
          />
          <n-input-number
            v-model:value="draft.historyNavigationOpacity"
            size="small"
            :min="20"
            :max="100"
            :step="5"
            @update:value="handleHistoryNavigationOpacityUpdate"
          >
            <template #suffix>%</template>
          </n-input-number>
        </div>
      </section>

      <section v-if="activeSettingsCategory === 'input'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">输入时自动滚动</p>
            <p class="section-desc">关闭时仅在非历史模式且已在底部时保持可见，开启后输入时总是滚到底部</p>
          </div>
        </header>
        <n-switch v-model:value="draft.autoScrollTypingPreview">
          <template #checked>输入时滚动到底部</template>
          <template #unchecked>输入时不滚动到底部</template>
        </n-switch>
      </section>

      <section v-if="activeSettingsCategory === 'reading'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">时间戳显示</p>
            <p class="section-desc">默认悬停延迟显示，可切换为始终展示并选择格式</p>
          </div>
        </header>
        <div class="timestamp-settings">
          <n-switch v-model:value="draft.alwaysShowTimestamp">
            <template #checked>始终显示时间</template>
            <template #unchecked>悬停后显示</template>
          </n-switch>
          <n-select
            v-model:value="draft.timestampFormat"
            :options="timestampFormatOptions"
            size="small"
            :consistent-menu-width="false"
            style="min-width: 220px"
          />
        </div>
        <p class="control-desc control-desc--hint">鼠标移入消息约 2 秒后会临时显示时间戳。</p>
      </section>

      <section v-if="activeSettingsCategory === 'input'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">快捷键管理</p>
            <p class="section-desc">自定义工具栏各功能的快捷键绑定，包括场内/场外切换、插话、悄悄话、上传等</p>
          </div>
        </header>
        <n-button secondary size="small" @click="shortcutPanelVisible = true">
          配置快捷键
        </n-button>
      </section>

      <section v-if="activeSettingsCategory === 'role'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">角色快捷切换</p>
            <p class="section-desc">在文本框中输入“触发字符 + 频道角色名 + 空格 + 正文”时，发送前会先切换到对应频道角色</p>
          </div>
        </header>
        <div class="keyword-quick-input-row">
          <span class="quick-input-hint">触发字符</span>
          <n-input
            :value="identityQuickSwitchTriggerDraft"
            size="small"
            :maxlength="1"
            style="width: 50px; text-align: center"
            placeholder="/"
            @update:value="handleIdentityQuickSwitchTriggerUpdate"
            @blur="handleIdentityQuickSwitchTriggerBlur"
          />
          <span class="quick-input-hint">示例：{{ identityQuickSwitchTriggerDraft || '/' }}角色名 正文</span>
        </div>
      </section>

      <section v-if="activeSettingsCategory === 'role'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">身份差分快捷切换</p>
            <p class="section-desc">在普通输入中使用“触发字符 + 差分关键词 + 空格 + 正文”时，发送前会先切换当前身份差分；仅输入关键词时只切换不发送</p>
          </div>
        </header>
        <div class="keyword-quick-input-row">
          <span class="quick-input-hint">触发字符</span>
          <n-input
            :value="identityVariantQuickSwitchTriggerDraft"
            size="small"
            :maxlength="1"
            style="width: 50px; text-align: center"
            placeholder="="
            @update:value="handleIdentityVariantQuickSwitchTriggerUpdate"
            @blur="handleIdentityVariantQuickSwitchTriggerBlur"
          />
          <span class="quick-input-hint">示例：{{ identityVariantQuickSwitchTriggerDraft || '=' }}差分 正文</span>
        </div>
      </section>

      <section v-if="activeSettingsCategory === 'role'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">快速角色栏</p>
            <p class="section-desc">在聊天输入框旁显示最近发言的频道角色头像，点击即可快速切换</p>
          </div>
        </header>
        <div class="keyword-quick-input-row">
          <n-switch v-model:value="draft.identityQuickBarEnabled">
            <template #checked>已开启</template>
            <template #unchecked>已关闭</template>
          </n-switch>
          <template v-if="draft.identityQuickBarEnabled">
            <span class="quick-input-hint">最多显示角色数</span>
            <n-input-number
              :value="draft.identityQuickBarLimit"
              size="small"
              :min="IDENTITY_QUICK_BAR_LIMITS.MIN"
              :max="IDENTITY_QUICK_BAR_LIMITS.MAX"
              :step="1"
              :precision="0"
              style="width: 110px"
              @update:value="handleIdentityQuickBarLimitUpdate"
            />
          </template>
        </div>
      </section>

      <section v-if="activeSettingsCategory === 'role'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">输入智能提示</p>
            <p class="section-desc">输入内容命中表情备注或当前角色的差分关键词时，在输入框上方显示快捷候选；点击后插入表情或切换差分。</p>
          </div>
        </header>
        <div class="input-hint-settings">
          <div class="input-hint-settings__row">
            <p class="indent-label">表情关键词提示</p>
            <n-switch v-model:value="draft.emojiInputHintEnabled" size="small" />
          </div>
          <div class="input-hint-settings__row">
            <p class="indent-label">差分关键词提示</p>
            <n-switch v-model:value="draft.identityVariantInputHintEnabled" size="small" />
          </div>
          <div class="input-hint-settings__row">
            <p class="indent-label">快捷候选位置</p>
            <div class="input-hint-position-group" role="group" aria-label="快捷候选位置">
              <n-button
                v-for="option in composerHintsPositionOptions"
                :key="option.value"
                size="tiny"
                :type="draft.composerHintsPosition === option.value ? 'primary' : 'default'"
                :secondary="draft.composerHintsPosition !== option.value"
                :aria-pressed="draft.composerHintsPosition === option.value"
                @click="draft.composerHintsPosition = option.value"
              >
                {{ option.label }}
              </n-button>
            </div>
          </div>
          <div class="input-hint-settings__row">
            <p class="indent-label">快捷候选大小</p>
            <div class="input-hint-size-control">
              <n-slider
                v-model:value="draft.composerHintsScalePercent"
                :min="COMPOSER_HINTS_SCALE_LIMITS.MIN"
                :max="COMPOSER_HINTS_SCALE_LIMITS.MAX"
                :step="5"
                :tooltip="false"
              />
              <span>{{ draft.composerHintsScalePercent }}%</span>
            </div>
          </div>
        </div>
      </section>

      <section v-if="activeSettingsCategory === 'other'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">禁用浏览器右键菜单</p>
            <p class="section-desc">避免应用内右键功能菜单与浏览器默认右键菜单冲突</p>
          </div>
        </header>
        <n-switch v-model:value="draft.disableContextMenu">
          <template #checked>已禁用</template>
          <template #unchecked>允许</template>
        </n-switch>
      </section>

      <section v-if="activeSettingsCategory === 'other'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">复制消息图片宽度</p>
            <p class="section-desc">设置复制为图片时的逻辑版式宽度，输出图片使用 2 倍分辨率</p>
          </div>
        </header>
        <n-input-number
          :value="draft.messageImageSnapshotWidth"
          size="small"
          :min="MESSAGE_IMAGE_SNAPSHOT_WIDTH_LIMITS.MIN"
          :max="MESSAGE_IMAGE_SNAPSHOT_WIDTH_LIMITS.MAX"
          :step="10"
          style="width: 140px"
          @update:value="handleMessageImageSnapshotWidthUpdate"
        >
          <template #suffix>px</template>
        </n-input-number>
      </section>

      <section v-if="activeSettingsCategory === 'other'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">启用 3D 骰子</p>
            <p class="section-desc">关闭后本机不播放 3D 掷骰动画，不影响掷骰指令与结果消息</p>
          </div>
        </header>
        <n-switch v-model:value="draft.dice3dEnabled">
          <template #checked>已启用</template>
          <template #unchecked>已关闭</template>
        </n-switch>
      </section>

      <section v-if="activeSettingsCategory === 'input'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">输入与发送</p>
            <p class="section-desc">选择回车发送方式，另一组合则换行</p>
          </div>
        </header>
        <div class="setting-mode-grid sendShortcut-mode-grid">
          <n-button
            v-for="option in sendShortcutOptions"
            :key="option.value"
            size="small"
            block
            class="setting-mode-button"
            :type="draft.sendShortcut === option.value ? 'primary' : 'default'"
            :secondary="draft.sendShortcut !== option.value"
            :aria-pressed="draft.sendShortcut === option.value"
            @click="draft.sendShortcut = option.value"
          >
            <span class="setting-mode-button__label">{{ option.label }}</span>
          </n-button>
        </div>
        <p class="control-desc control-desc--hint">Shift + Enter 始终换行</p>
        <div class="input-sub-setting">
          <div class="input-sub-setting__copy">
            <p class="input-sub-setting__title">移动端遵循发送快捷键设置</p>
            <p class="control-desc control-desc--hint">仅在本机浏览器保存。关闭时移动端回车保持换行；开启后支持发送快捷键（含自定义），软键盘回车也可能触发发送。</p>
          </div>
          <n-switch v-model:value="draft.mobileSendShortcutEnabled" />
        </div>
      </section>

      <section v-if="activeSettingsCategory === 'input'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">自动纠正标点符号</p>
            <p class="section-desc">发送普通文本时按中文语境纠正标点；富文本不受影响</p>
          </div>
        </header>
        <n-switch v-model:value="draft.autoCorrectPunctuation">
          <template #checked>已开启</template>
          <template #unchecked>已关闭</template>
        </n-switch>
      </section>

      <section v-if="activeSettingsCategory === 'input'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">括号消息自动转场外</p>
            <p class="section-desc">发送普通文本时忽略前导空白；若正文以 ( 或 （ 开始，仅本条消息按场外发送，不改变后续输入状态</p>
          </div>
        </header>
        <n-switch v-model:value="draft.autoOocOnParenStart">
          <template #checked>已开启</template>
          <template #unchecked>已关闭</template>
        </n-switch>
        <div
          class="input-sub-setting"
          :class="{ 'input-sub-setting--disabled': !draft.autoOocOnParenStart }"
        >
          <div class="input-sub-setting__copy">
            <p class="input-sub-setting__title">同时改为场外角色</p>
            <p class="control-desc control-desc--hint">命中时使用本频道已配置的场外角色；未配置或已显式指定角色/差分时保留当前角色</p>
          </div>
          <n-switch
            v-model:value="draft.autoOocRoleOnParenStart"
            :disabled="!draft.autoOocOnParenStart"
          />
        </div>
      </section>

      <section v-if="activeSettingsCategory === 'input'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">插话切换规则</p>
            <p class="section-desc">点击“插话”后，第一条消息发送成功时，第二条消息将按此规则进入场内/场外模式</p>
          </div>
        </header>
        <div class="setting-mode-grid sendShortcut-mode-grid">
          <n-button
            v-for="option in interjectSwitchRuleOptions"
            :key="option.value"
            size="small"
            block
            class="setting-mode-button"
            :type="draft.interjectSwitchRule === option.value ? 'primary' : 'default'"
            :secondary="draft.interjectSwitchRule !== option.value"
            :aria-pressed="draft.interjectSwitchRule === option.value"
            @click="draft.interjectSwitchRule = option.value"
          >
            <span class="setting-mode-button__label">{{ option.label }}</span>
          </n-button>
        </div>
      </section>

      <section v-if="activeSettingsCategory === 'input'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">快捷画廊点击动作</p>
            <p class="section-desc">仅影响快捷画廊里非“表情收藏”文件夹的图片；表情收藏仍保持点击直接发送</p>
          </div>
        </header>
        <n-switch v-model:value="draft.quickGalleryLinkedEmojiSendDirectly">
          <template #checked>点击直接发送原图</template>
          <template #unchecked>点击插入到当前光标</template>
        </n-switch>
      </section>

      <section v-if="activeSettingsCategory === 'input'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">快捷画廊分页</p>
            <p class="section-desc">控制快捷画廊每次下拉加载的缩略图数量，弱网建议适当调小</p>
          </div>
        </header>
        <div class="gallery-page-size-settings">
          <span class="gallery-page-size-settings__label">每次拉取</span>
          <n-input-number
            :value="draft.quickGalleryPageSize"
            size="small"
            :min="QUICK_GALLERY_PAGE_SIZE_LIMITS.MIN"
            :max="QUICK_GALLERY_PAGE_SIZE_LIMITS.MAX"
            :step="1"
            @update:value="handleQuickGalleryPageSizeUpdate"
          >
            <template #suffix>张</template>
          </n-input-number>
          <span class="quick-input-hint">默认 {{ QUICK_GALLERY_PAGE_SIZE_LIMITS.DEFAULT }} 张</span>
        </div>
      </section>

      <section v-if="activeSettingsCategory === 'role'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">场内场外自动切换</p>
            <p class="section-desc">在频道角色与场内/场外模式之间自动联动</p>
          </div>
        </header>
        <div style="display: flex; align-items: center; gap: 0.75rem;">
          <n-switch v-model:value="draft.autoSwitchRoleOnIcOocToggle">
            <template #checked>已启用</template>
            <template #unchecked>已关闭</template>
          </n-switch>
          <n-tooltip trigger="hover">
            <template #trigger>
              <n-button
                circle
                size="tiny"
                quaternary
                @click="roleConfigPanelVisible = true"
              >
                <template #icon>
                  <n-icon size="16">
                    <svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                      <path d="M12 20a8 8 0 1 0 0-16 8 8 0 0 0 0 16Z"></path>
                      <path d="M12 14a2 2 0 1 0 0-4 2 2 0 0 0 0 4Z"></path>
                      <path d="M12 2v2"></path>
                      <path d="M12 22v-2"></path>
                      <path d="m17 20.66-1-1.73"></path>
                      <path d="M11 10.27 7 3.34"></path>
                      <path d="m20.66 17-1.73-1"></path>
                      <path d="m3.34 7 1.73 1"></path>
                      <path d="M14 12h8"></path>
                      <path d="M2 12h2"></path>
                      <path d="m20.66 7-1.73 1"></path>
                      <path d="m3.34 17 1.73-1"></path>
                      <path d="m17 3.34-1 1.73"></path>
                      <path d="m11 13.73-4 6.93"></path>
                    </svg>
                  </n-icon>
                </template>
              </n-button>
            </template>
            配置默认场内/场外角色
          </n-tooltip>
        </div>
        <p class="control-desc control-desc--hint">频道角色配置独立保存，切换频道时自动加载对应配置</p>
      </section>

      <section v-if="activeSettingsCategory === 'terms'" class="display-settings__section display-settings__section--wide">
        <header>
          <div>
            <p class="section-title">术语高亮</p>
            <p class="section-desc">控制世界术语的高亮样式与释义气泡</p>
          </div>
        </header>
        <div class="keyword-settings">
          <n-switch v-model:value="draft.worldKeywordHighlightEnabled">
            <template #checked>已启用</template>
            <template #unchecked>已关闭</template>
          </n-switch>
          <n-switch v-model:value="draft.worldKeywordUnderlineOnly" :disabled="!draft.worldKeywordHighlightEnabled">
            <template #checked>仅下划线</template>
            <template #unchecked>背景 + 下划线</template>
          </n-switch>
          <n-switch v-model:value="draft.worldKeywordTooltipEnabled" :disabled="!draft.worldKeywordHighlightEnabled">
            <template #checked>启用释义气泡</template>
            <template #unchecked>禁用释义气泡</template>
          </n-switch>
          <n-switch
            v-model:value="draft.worldKeywordTooltipHoverEnabled"
            :disabled="!draft.worldKeywordHighlightEnabled || !draft.worldKeywordTooltipEnabled"
          >
            <template #checked>自动展开术语解释</template>
            <template #unchecked>关闭自动展开</template>
          </n-switch>
          <n-switch
            v-model:value="draft.worldKeywordTooltipClickEnabled"
            :disabled="!draft.worldKeywordHighlightEnabled || !draft.worldKeywordTooltipEnabled"
          >
            <template #checked>点击关键词展开</template>
            <template #unchecked>关闭点击展开</template>
          </n-switch>
          <n-switch v-model:value="draft.worldKeywordDeduplicateEnabled" :disabled="!draft.worldKeywordHighlightEnabled">
            <template #checked>术语去重</template>
            <template #unchecked>允许重复</template>
          </n-switch>
        </div>
        <p class="control-desc control-desc--hint">“自动展开术语解释”仅在桌面鼠标悬浮环境下生效</p>
        <div class="keyword-quick-input-row">
          <n-switch v-model:value="draft.worldKeywordQuickInputEnabled">
            <template #checked>术语快捷输入已开启</template>
            <template #unchecked>术语快捷输入已关闭</template>
          </n-switch>
          <span class="quick-input-hint">触发字符</span>
          <n-input
            :value="keywordQuickInputTriggerDraft"
            size="small"
            :maxlength="1"
            :disabled="!draft.worldKeywordQuickInputEnabled"
            style="width: 50px; text-align: center"
            placeholder="/"
            @update:value="handleKeywordQuickInputTriggerUpdate"
            @blur="handleKeywordQuickInputTriggerBlur"
          />
          <span class="quick-input-hint">输入该字符后可快速搜索并插入世界术语</span>
        </div>
        <div class="keyword-indent-settings">
          <span class="indent-label">多段首行缩进</span>
          <n-input-number
            v-model:value="draft.worldKeywordTooltipTextIndent"
            size="small"
            :min="0"
            :max="4"
            :step="0.5"
            :disabled="!draft.worldKeywordHighlightEnabled || !draft.worldKeywordTooltipEnabled"
            style="width: 90px"
          />
          <span class="indent-unit">em</span>
          <span class="indent-hint">（0 为关闭）</span>
        </div>
        <div class="keyword-preview">
          <span
            class="keyword-preview__text"
            :class="{
              'keyword-preview__text--underline': draft.worldKeywordUnderlineOnly,
              'keyword-preview__text--disabled': !draft.worldKeywordHighlightEnabled,
            }"
          >
            阿瓦隆勇者
          </span>
          <span> 穿越黑森林。</span>
        </div>
      </section>

      <section v-if="activeSettingsCategory === 'reading'" class="display-settings__section display-settings__section--wide">
        <header>
          <div>
            <p class="section-title">排版（字号 / 行距 / 字距）</p>
            <p class="section-desc">控制阅读密度，满足不同屏幕与视力偏好</p>
          </div>
        </header>
        <div class="display-settings__controls">
          <div class="control-field">
            <div>
              <p class="control-title">字号</p>
              <p class="control-desc">影响聊天内容与预览文本大小</p>
            </div>
            <div class="control-input">
              <n-slider v-model:value="draft.fontSize" :min="12" :max="22" :step="1" :format-tooltip="formatPxTooltip" />
              <n-input-number
                v-model:value="draft.fontSize"
                size="small"
                :min="12"
                :max="22"
                @update:value="handleFontSizeUpdate"
              />
            </div>
          </div>
          <div class="control-field">
            <div>
              <p class="control-title">行距</p>
              <p class="control-desc">控制段落纵向密度</p>
            </div>
            <div class="control-input">
              <n-slider
                v-model:value="draft.lineHeight"
                :min="1.2"
                :max="2"
                :step="0.05"
                :format-tooltip="formatLineHeightTooltip"
              />
              <n-input-number
                v-model:value="draft.lineHeight"
                size="small"
                :min="1.2"
                :max="2"
                :step="0.05"
                @update:value="handleLineHeightUpdate"
              />
            </div>
          </div>
          <div class="control-field">
            <div>
              <p class="control-title">字距</p>
              <p class="control-desc">微调字符间隔，提升可读性</p>
            </div>
            <div class="control-input">
              <n-slider
                v-model:value="draft.letterSpacing"
                :min="-1"
                :max="2"
                :step="0.1"
                :format-tooltip="formatLetterSpacingTooltip"
              />
              <n-input-number
                v-model:value="draft.letterSpacing"
                size="small"
                :min="-1"
                :max="2"
                :step="0.1"
                @update:value="handleLetterSpacingUpdate"
              />
            </div>
          </div>
        </div>
      </section>

      <section v-if="activeSettingsCategory === 'reading'" class="display-settings__section display-settings__section--wide">
        <header>
          <div>
            <p class="section-title">气泡与段落间距</p>
            <p class="section-desc">调节消息块之间、段落之间的空白</p>
          </div>
        </header>
        <div class="display-settings__controls">
          <div class="control-field">
            <div>
              <p class="control-title">气泡间距</p>
              <p class="control-desc">作用于消息行之间的上下内间距</p>
            </div>
            <div class="control-input">
              <n-slider v-model:value="draft.bubbleGap" :min="0.5" :max="48" :step="0.5" :format-tooltip="formatPxTooltip" />
              <n-input-number
                v-model:value="draft.bubbleGap"
                size="small"
                :min="0.5"
                :max="48"
                :step="0.5"
                @update:value="handleBubbleGapUpdate"
              />
            </div>
          </div>
          <div class="control-field">
            <div>
              <p class="control-title">紧凑间距</p>
              <p class="control-desc">仅作用于紧凑模式消息块之间的上下内间距</p>
            </div>
            <div class="control-input">
              <n-slider
                v-model:value="draft.compactBubbleGap"
                :min="0"
                :max="24"
                :step="1"
                :format-tooltip="formatPxTooltip"
              />
              <n-input-number
                v-model:value="draft.compactBubbleGap"
                size="small"
                :min="0"
                :max="24"
                :step="1"
                @update:value="handleCompactBubbleGapUpdate"
              />
            </div>
          </div>
          <div class="control-field">
            <div>
              <p class="control-title">段落间距</p>
              <p class="control-desc">连续段落之间的外边距</p>
            </div>
            <div class="control-input">
              <n-slider
                v-model:value="draft.paragraphSpacing"
                :min="0"
                :max="24"
                :step="1"
                :format-tooltip="formatPxTooltip"
              />
              <n-input-number
                v-model:value="draft.paragraphSpacing"
                size="small"
                :min="0"
                :max="24"
                @update:value="handleParagraphSpacingUpdate"
              />
            </div>
          </div>
        </div>
      </section>

      <section v-if="activeSettingsCategory === 'reading'" class="display-settings__section display-settings__section--wide">
        <header>
          <div>
            <p class="section-title">定位气泡布局微调</p>
            <p class="section-desc">仅在气泡模式生效，用于微调消息整体位置与头像贴合度</p>
          </div>
        </header>
        <div class="display-settings__controls">
          <div class="control-field">
            <div>
              <p class="control-title">气泡整体左移</p>
              <p class="control-desc">左侧与右侧气泡都会向屏幕左边平移</p>
            </div>
            <div class="control-input">
              <n-slider
                v-model:value="draft.localizedBubbleVisualOffset"
                :min="0"
                :max="24"
                :step="0.5"
                :format-tooltip="formatPxTooltip"
              />
              <n-input-number
                v-model:value="draft.localizedBubbleVisualOffset"
                size="small"
                :min="0"
                :max="24"
                :step="0.5"
                @update:value="handleLocalizedBubbleVisualOffsetUpdate"
              />
            </div>
          </div>
          <div class="control-field">
            <div>
              <p class="control-title">头像侧微调</p>
              <p class="control-desc">按头像所在侧解释方向，左右消息会自动适配</p>
            </div>
            <div class="control-input">
              <n-slider
                v-model:value="draft.localizedAvatarSideOffset"
                :min="-16"
                :max="16"
                :step="0.5"
                :format-tooltip="formatPxTooltip"
              />
              <n-input-number
                v-model:value="draft.localizedAvatarSideOffset"
                size="small"
                :min="-16"
                :max="16"
                :step="0.5"
                @update:value="handleLocalizedAvatarSideOffsetUpdate"
              />
            </div>
          </div>
        </div>
      </section>

      <section v-if="activeSettingsCategory === 'reading'" class="display-settings__section display-settings__section--wide">
        <header>
          <div>
            <p class="section-title">气泡内边距</p>
            <p class="section-desc">对齐不同设备的左右/上下空白</p>
          </div>
        </header>
        <div class="display-settings__controls">
          <div class="control-field">
            <div>
              <p class="control-title">左右内边距</p>
              <p class="control-desc">默认 18px，可适配窄屏</p>
            </div>
            <div class="control-input">
              <n-slider
                v-model:value="draft.messagePaddingX"
                :min="8"
                :max="48"
                :step="1"
                :format-tooltip="formatPxTooltip"
              />
              <n-input-number
                v-model:value="draft.messagePaddingX"
                size="small"
                :min="8"
                :max="48"
                @update:value="handleMessagePaddingXUpdate"
              />
            </div>
          </div>
          <div class="control-field">
            <div>
              <p class="control-title">上下内边距</p>
              <p class="control-desc">默认 14px，影响气泡高度</p>
            </div>
            <div class="control-input">
              <n-slider
                v-model:value="draft.messagePaddingY"
                :min="4"
                :max="32"
                :step="1"
                :format-tooltip="formatPxTooltip"
              />
              <n-input-number
                v-model:value="draft.messagePaddingY"
                size="small"
                :min="4"
                :max="32"
                @update:value="handleMessagePaddingYUpdate"
              />
            </div>
          </div>
        </div>
      </section>

      <section v-if="activeSettingsCategory === 'other'" class="display-settings__section">
        <header>
          <div>
            <p class="section-title">功能教程</p>
            <p class="section-desc">重新学习平台核心功能，选择性查看各功能模块</p>
          </div>
        </header>
        <n-button secondary size="small" @click="handleOpenTutorialHub">
          📚 打开教程中心
        </n-button>
      </section>



      <section v-if="activeSettingsCategory === 'appearance'" class="display-settings__section display-settings__section--wide">
        <header class="preview-header">
          <div>
            <p class="section-title">实时预览</p>
            <p class="section-desc">排版参数实时映射至聊天气泡</p>
          </div>
        </header>
        <div :class="previewClasses" :style="previewStyleVars">
          <div class="preview-card">
            <div class="preview-card__bubble-row">
              <div class="preview-avatar" />
              <div>
                <p class="preview-name">晨星角色 · 场内</p>
                <p class="preview-body">采用 {{ draft.layout === 'bubble' ? '气泡' : '紧凑' }} 模式展示。</p>
              </div>
            </div>
          </div>
          <div class="preview-card preview-card--ooc preview-card--self">
            <div class="preview-card__bubble-row">
              <div>
                <p class="preview-name">旁白 · 场外</p>
                <p class="preview-body">右侧消息会自动反向适配头像侧微调。</p>
              </div>
              <div class="preview-avatar" />
            </div>
          </div>
          <div class="preview-card preview-card--preview">
            <div>
              <p class="preview-name">实时预览</p>
              <p class="preview-body">无气泡，使用密排圆点背景。</p>
            </div>
          </div>
        </div>
      </section>

      </div>

      <input
        ref="importFileInputRef"
        class="display-settings__hidden-file-input"
        type="file"
        accept=".json,.zip,application/json,application/zip"
        @change="handleImportFile"
      >

      <n-space justify="space-between" align="center" class="display-settings__footer">
        <n-dropdown trigger="click" :options="transferMenuOptions" @select="handleTransferAction">
          <n-button
            quaternary
            size="small"
            text-color="#fff"
            :disabled="transferProcessing"
            :loading="transferProcessing"
          >
            导入 / 导出
          </n-button>
        </n-dropdown>
        <n-space size="small">
          <n-button quaternary size="small" text-color="#fff" @click="handleClose">关闭</n-button>
          <n-button tertiary size="small" text-color="#fff" @click="handleRestoreDefaults">恢复默认</n-button>
          <n-button type="primary" size="small" @click="handleSaveSettings">保存</n-button>
        </n-space>
      </n-space>
    </div>
  </n-modal>
  <ShortcutSettingsPanel v-model:show="shortcutPanelVisible" />
  <IcOocRoleConfigPanel v-model:show="roleConfigPanelVisible" />
  <CustomThemePanel v-model:show="customThemePanelVisible" />
  <AvatarStylePanel v-model:show="avatarStylePanelVisible" />
  <FontSettingsPanel v-model:show="fontSettingsPanelVisible" />
</template>

<style scoped lang="scss">
.display-settings-modal :global(.n-card) {
  background-color: var(--sc-bg-elevated);
  border: 1px solid var(--sc-border-strong);
  color: var(--sc-text-primary);
}

.display-settings-modal :global(.n-card__content) {
  max-width: 100%;
  overflow: hidden;
}

.display-settings {
  display: flex;
  flex-direction: column;
  gap: 1rem;
  max-height: min(76vh, 760px);
  color: var(--sc-text-primary);
}

.display-settings__autosave-hint {
  margin: 0 0 0.25rem;
  font-size: 12px;
  line-height: 1.4;
  color: var(--sc-text-secondary);
}

.display-settings__category-switch {
  display: flex;
  gap: 0.35rem;
  max-width: 100%;
  overflow-x: auto;
  padding: 0.2rem;
  min-height: 2.5rem;
  border: 1px solid var(--sc-border-mute);
  border-radius: 8px;
  background: color-mix(in srgb, var(--sc-bg-surface) 82%, transparent);
  scrollbar-width: thin;
}

.display-settings__category-tab {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex: 0 0 auto;
  min-width: 4.5rem;
  height: 2rem;
  padding: 0 0.85rem;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--sc-text-secondary);
  font-size: 0.85rem;
  line-height: 1.2;
  white-space: nowrap;
  cursor: pointer;
  transition: background-color 0.16s ease, color 0.16s ease, box-shadow 0.16s ease;
}

.display-settings__category-tab:hover {
  color: var(--sc-text-primary);
  background: color-mix(in srgb, var(--sc-bg-elevated) 88%, var(--sc-text-primary) 12%);
}

.display-settings__category-tab--active {
  color: #fff;
  background: #3388de;
  box-shadow: 0 1px 4px rgba(51, 136, 222, 0.28);
}

.display-settings__content {
  flex: 1 1 auto;
  min-height: 0;
  overflow-y: auto;
  padding-right: 4px;
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(320px, 100%), 1fr));
  align-content: start;
  gap: 1rem;
  scrollbar-gutter: stable;
}

.display-settings__controls {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0.85rem;
}

.control-field {
  display: flex;
  flex-direction: column;
  gap: 0.55rem;
  min-width: 0;
}

.control-field > div:first-child {
  min-width: 0;
}

.control-title {
  font-size: 0.85rem;
  font-weight: 600;
}

.control-desc {
  font-size: 0.75rem;
  color: var(--sc-text-secondary);
  margin-top: 0.15rem;
}
.control-desc--hint {
  margin-top: 0.35rem;
}

.control-input {
  display: grid;
  grid-template-columns: 1fr auto;
  gap: 0.6rem;
  align-items: center;
  min-width: 0;
}

.control-input :deep(.n-slider) {
  margin: 0;
}

.control-input :deep(.n-input-number) {
  min-width: 120px;
}

.display-settings__section header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 0.45rem;
}

.display-settings__section--wide {
  grid-column: 1 / -1;
}

.section-title {
  font-size: 0.95rem;
  font-weight: 600;
  color: var(--sc-text-primary);
}

.section-desc {
  font-size: 0.8rem;
  color: var(--sc-text-secondary);
  margin-top: 0.15rem;
}

.display-preview {
  border-radius: 0.9rem;
  padding: 0.9rem;
  display: flex;
  flex-direction: column;
  gap: var(--chat-bubble-gap, 0.65rem);
  border: 1px solid var(--sc-border-mute);
  background: linear-gradient(135deg, var(--sc-bg-surface), var(--sc-bg-elevated));
}

.display-preview--night {
  background: linear-gradient(135deg, var(--sc-bg-header), var(--sc-bg-elevated));
  border-color: var(--sc-border-strong);
}

.display-preview .preview-card {
  display: flex;
  padding: var(--chat-message-padding-y, 0.65rem) var(--chat-message-padding-x, 0.75rem);
  border-radius: var(--preview-radius, 1rem);
  background-color: var(--custom-chat-ic-bg, var(--chat-ic-bg, var(--sc-bg-surface)));
  border: 1px solid var(--sc-border-mute);
}

.display-preview--bubble .preview-card {
  transform: translateX(calc(var(--chat-localized-bubble-offset, 0px) * -1));
}

.display-preview--night .preview-card {
  background-color: var(--custom-chat-ic-bg, var(--chat-ic-bg, var(--sc-bg-input)));
  color: var(--sc-text-primary);
}

.display-preview--night .preview-card--ooc {
  background-color: var(--custom-chat-ooc-bg, var(--chat-ooc-bg, var(--sc-bg-input)));
}

.display-preview--night .preview-card--preview {
  background-image: radial-gradient(var(--custom-chat-preview-dot, var(--chat-preview-dot, rgba(148, 163, 184, 0.35))) 1px, transparent 1px);
  background-color: var(--custom-chat-preview-bg, var(--chat-preview-bg, var(--sc-bg-surface)));
  background-size: 10px 10px;
}

.display-preview--night .preview-name {
  color: var(--sc-text-primary);
}

.display-preview--night .preview-body {
  color: var(--sc-text-secondary);
}

.preview-card--ooc {
  background-color: var(--custom-chat-ooc-bg, var(--chat-ooc-bg, var(--sc-bg-surface)));
}

.preview-card--preview {
  flex-direction: column;
  background-color: var(--custom-chat-preview-bg, var(--chat-preview-bg, var(--sc-bg-surface)));
  background-image: radial-gradient(var(--custom-chat-preview-dot, var(--chat-preview-dot, rgba(148, 163, 184, 0.35))) 1px, transparent 1px);
  background-size: 10px 10px;
}

.preview-card__bubble-row {
  display: flex;
  align-items: flex-start;
  gap: 0.75rem;
}

.display-preview--bubble .preview-card--self .preview-card__bubble-row {
  justify-content: flex-end;
}

.preview-avatar {
  width: var(--chat-avatar-size, 2.25rem);
  height: var(--chat-avatar-size, 2.25rem);
  border-radius: var(--chat-avatar-radius, 0.75rem);
  background: linear-gradient(135deg, #f87171, #fbbf24);
  border: 1px solid var(--sc-border-mute);
  flex: 0 0 auto;
}

.display-preview--bubble .preview-card .preview-avatar {
  transform: translateX(var(--chat-localized-avatar-side-offset, 0px));
}

.display-preview--bubble .preview-card--self .preview-avatar {
  transform: translateX(calc(var(--chat-localized-avatar-side-offset, 0px) * -1));
}

.preview-card--self {
  align-self: flex-end;
  text-align: right;
}

.preview-card--self .preview-body {
  text-align: left;
}

.preview-name {
  font-size: calc(var(--chat-font-size, 0.95rem) - 0.05rem);
  font-weight: 600;
  color: var(--sc-text-primary);
}

.preview-body {
  font-size: var(--chat-font-size, 0.95rem);
  line-height: var(--chat-line-height, 1.6);
  letter-spacing: var(--chat-letter-spacing, 0px);
  color: var(--sc-text-secondary);
}

.display-preview--compact {
  --preview-radius: 0.75rem;
  gap: var(--chat-compact-gap, calc(var(--chat-bubble-gap, 0.65rem) * 0.35));
}

.keyword-settings {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
  align-items: center;
  margin-bottom: 12px;
}

.keyword-indent-settings {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  align-items: center;
  margin-bottom: 12px;
}

.keyword-quick-input-row {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
  align-items: center;
  margin-bottom: 12px;
}

.gallery-page-size-settings {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
  align-items: center;
}

.gallery-page-size-settings__label {
  font-size: 0.85rem;
  color: var(--sc-text-primary);
}

.quick-input-hint {
  font-size: 0.75rem;
  color: var(--sc-text-secondary);
}

.indent-label {
  font-size: 0.85rem;
  color: var(--sc-text-primary);
}

.input-sub-setting {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-top: 0.75rem;
  padding: 0.65rem 0 0 0.75rem;
  border-left: 2px solid var(--sc-border-mute);
}

.input-sub-setting--disabled {
  opacity: 0.58;
}

.input-sub-setting__copy {
  min-width: 0;
}

.input-sub-setting__title {
  margin: 0 0 0.15rem;
  font-size: 0.85rem;
  color: var(--sc-text-primary);
}

.input-sub-setting .control-desc {
  margin: 0;
}

.input-hint-settings {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.input-hint-settings__row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.input-hint-settings__row .indent-label {
  margin: 0;
}

.input-hint-position-group {
  display: grid;
  grid-template-columns: repeat(3, 38px);
  gap: 4px;
  flex: 0 0 auto;
}

.input-hint-size-control {
  display: grid;
  grid-template-columns: minmax(120px, 170px) 42px;
  align-items: center;
  gap: 8px;
  width: min(220px, 52vw);
}

.input-hint-size-control > span {
  color: var(--sc-text-secondary);
  font-size: 0.75rem;
  font-variant-numeric: tabular-nums;
  text-align: right;
}

.indent-unit {
  font-size: 0.8rem;
  color: var(--sc-text-secondary);
}

.indent-hint {
  font-size: 0.75rem;
  color: var(--sc-text-secondary);
  opacity: 0.85;
}

.timestamp-settings {
  display: flex;
  flex-wrap: wrap;
  gap: 0.75rem;
  align-items: center;
}

.keyword-preview {
  border: 1px dashed rgba(148, 163, 184, 0.4);
  padding: 10px 12px;
  border-radius: 8px;
  font-size: 14px;
  color: var(--sc-text-secondary);
}

.keyword-preview__text {
  display: inline-flex;
  padding: 0 4px;
  margin-right: 2px;
  border-bottom: 1px dashed rgba(168, 108, 0, 0.85);
  background: rgba(255, 230, 150, 0.85);
  border-radius: 2px;
}

.keyword-preview__text--underline {
  background: transparent;
  border-bottom-style: dotted;
}

.keyword-preview__text--disabled {
  opacity: 0.5;
}

.theme-management-row {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  flex-wrap: wrap;
}

.setting-mode-grid {
  margin-bottom: 0.75rem;
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(120px, 180px));
  justify-content: start;
  gap: 0.5rem;
}

.setting-mode-button {
  width: 100%;
  min-height: 32px;
}

.layout-mode-grid {
  grid-template-columns: repeat(2, minmax(120px, 180px));
}

.palette-mode-grid {
  grid-template-columns: repeat(3, minmax(100px, 160px));
}

.palette-theme-summary {
  display: grid;
  grid-template-columns: repeat(2, minmax(180px, 1fr));
  gap: 0.5rem;
}

.palette-theme-summary__item {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 0.35rem;
  padding: 0.5rem 0.6rem;
  border: 1px solid var(--sc-border-mute);
  border-radius: 6px;
}

.palette-theme-summary__item--active {
  border-color: var(--primary-color, #3388de);
}

.palette-theme-summary__label {
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
  font-size: 0.8rem;
  color: var(--sc-text-primary);
}

.palette-theme-summary__current {
  font-size: 0.7rem;
  padding: 0 0.35rem;
  border-radius: 999px;
  color: var(--primary-color, #3388de);
  background: rgba(51, 136, 222, 0.12);
}

.setting-mode-button__label {
  display: inline-flex;
  width: 100%;
  justify-content: center;
  align-items: center;
  text-align: center;
  line-height: 1.35;
  white-space: normal;
}

.bot-badge-style-grid {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 0.5rem;
}

.bot-badge-style-button {
  min-height: 34px;
}

.bot-badge-style-button__inner {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 0.45rem;
  min-width: 0;
}

.bot-badge-style-button__label {
  font-size: 0.78rem;
  line-height: 1;
}

.bot-badge-preview {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 1.85rem;
  height: 1rem;
  padding: 0 0.36rem;
  border-radius: 4px;
  font-size: 0.64rem;
  font-weight: 700;
  line-height: 1;
}

.bot-badge-preview--solidBlue {
  background: #5865f2;
  color: #fff;
}

.bot-badge-preview--solidTone {
  background: #7ea6ff;
  color: #0f172a;
  border: 1px solid color-mix(in srgb, #7ea6ff 74%, #ffffff);
}

.bot-badge-preview--outline {
  border: 1px solid #7ea6ff;
  color: #7ea6ff;
  background: transparent;
}

.bot-badge-preview--dice {
  min-width: 1rem;
  padding: 0;
  font-size: 0.9rem;
  background: transparent;
}

.theme-management-summary {
  display: flex;
  flex: 1 1 320px;
  min-width: min(320px, 100%);
  flex-direction: column;
  gap: 0.45rem;
}

.avatar-display-row {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  flex-wrap: wrap;
}

.font-settings-row {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  flex-wrap: wrap;
}

.active-theme-name {
  font-size: 0.8rem;
  color: var(--sc-text-secondary);
  padding: 0.2rem 0.5rem;
  background: rgba(51, 136, 222, 0.1);
  border-radius: 4px;
}

.theme-management-meta {
  font-size: 0.78rem;
  color: var(--sc-text-secondary);
}

.display-settings__footer {
  position: sticky;
  bottom: 0;
  z-index: 1;
  margin: 0 -2px -2px;
  padding: 0.75rem 2px 0.1rem;
  width: 100%;
  border-top: 1px solid var(--sc-border-mute);
  background:
    linear-gradient(to bottom, transparent, var(--sc-bg-elevated) 22%),
    var(--sc-bg-elevated);
}

.display-settings__hidden-file-input {
  display: none;
}

@media (max-width: 720px) {
  .display-settings {
    max-height: min(82vh, 720px);
  }

  .display-settings__category-switch {
    margin-right: -0.15rem;
  }

  .display-settings__category-tab {
    min-width: 4rem;
    padding: 0 0.7rem;
  }

  .display-settings__content {
    grid-template-columns: 1fr;
  }

  .display-settings__controls {
    grid-template-columns: 1fr;
  }

  .display-settings__footer {
    flex-direction: column;
    align-items: stretch !important;
    gap: 0.6rem !important;
  }

  .display-settings__footer :deep(.n-space) {
    justify-content: flex-end;
  }

  .theme-management-row,
  .avatar-display-row {
    align-items: flex-start;
    flex-direction: column;
  }

  .bot-badge-style-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }

  .setting-mode-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }

  .palette-mode-grid {
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }

  .palette-theme-summary {
    grid-template-columns: 1fr;
  }

  .theme-management-summary {
    flex: none;
    min-width: 0;
    width: 100%;
  }

  .control-input {
    width: 100%;
    min-width: 0;
    grid-template-columns: 1fr;
    gap: 0.4rem;
  }

  .control-input :deep(.n-input-number) {
    width: 100%;
  }
}
</style>
