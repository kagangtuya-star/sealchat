import { defineStore } from 'pinia'
import { useChatStore } from './chat'
import { DEFAULT_MONO_FONT_STACK, buildGlobalFontFamilyStack, sanitizeFontFamilyName } from '@/services/font/fontUtils'
import type { FontSourceType } from '@/services/font/types'
import { restoreCachedFontById } from '@/services/font/fontLoader'
import { ensurePlatformFontLoaded } from '@/services/font/platformFontRegistry'
import {
  normalizeAvatarVisibilityScope,
  normalizeMessageVisibilityScope,
  type AvatarVisibilityScope,
  type MessageVisibilityScope,
} from './displayAvatarVisibility'
import {
  normalizeCharacterCardBadgeSettingsExpanded,
  normalizeOnlineCharacterCardsEnabled,
} from './displayCharacterCardSettings'
import {
  migrateLegacyPaletteThemeBindings,
  migrateLegacyThemeSelection,
  normalizePaletteThemeBinding,
  resolvePaletteDefaultPlatformThemeId,
  resolvePaletteThemeSelection,
} from '@/services/theme/themeSelection'
import type {
  CustomTheme,
  CustomThemeColors,
  PaletteThemeBinding,
  PlatformTheme,
  ThemeSelectionMode,
} from '@/services/theme/themeTypes'
import { MESSAGE_SOUND_MODE_VALUES, type MessageSoundMode } from '@/utils/messageSoundMode'
import { DEFAULT_WORLD_KEYWORD_TOOLTIP_INTERACTION } from '@/utils/worldKeywordTooltipInteraction'
import { isMobileBrowserRuntime } from '@/utils/windowFocusState'

export type DisplayLayout = 'bubble' | 'compact'
export type DisplayPalette = 'day' | 'night'
export type SystemThemeSource = 'base' | 'platform' | 'personal'
export interface SystemThemeBinding {
  source: SystemThemeSource
  themeId: string | null
}
export type BotBadgeStyle = 'solidBlue' | 'solidTone' | 'outline' | 'dice'
export type EditingSelfActionsPlacement = 'left' | 'right'
/** 实时预览位置：standalone 为消息流下方的独立区域，timeline 为按预计发送顺序融入消息流。 */
export type TypingPreviewPlacement = 'standalone' | 'timeline'
export type InterjectSwitchRule = 'invert' | 'preserve' | 'forceOoc' | 'forceIc'
export type ComposerHintsPosition = 'left' | 'center' | 'right'
export type {
  CustomTheme,
  CustomThemeColors,
  PaletteThemeBinding,
  PaletteThemeSource,
  PlatformTheme,
  ThemeSelectionMode,
} from '@/services/theme/themeTypes'

export interface FavoriteHotkey {
  combo: string
  key: string
  ctrl?: boolean
  meta?: boolean
  alt?: boolean
  shift?: boolean
}

export interface ToolbarHotkeyConfig {
  enabled: boolean
  hotkey: FavoriteHotkey | null
}

export type ToolbarHotkeyKey =
  | 'send'
  | 'icToggle'
  | 'interject'
  | 'whisper'
  | 'upload'
  | 'richMode'
  | 'broadcast'
  | 'emoji'
  | 'wideInput'
  | 'history'
  | 'diceTray'
  | 'identityWheel'

export type TimestampFormat = 'relative' | 'time' | 'datetime' | 'datetimeSeconds'

export interface DisplaySettings {
  layout: DisplayLayout
  palette: DisplayPalette
  followSystemTheme: boolean
  // 旧版“跟随系统”的日夜主题绑定，仅用于迁移与回退兼容；实际生效以 day/nightThemeBinding 为准
  systemDayTheme: SystemThemeBinding
  systemNightTheme: SystemThemeBinding
  dayThemeBinding: PaletteThemeBinding
  nightThemeBinding: PaletteThemeBinding
  sidebarWidth: number         // 左侧频道栏宽度 (px)
  channelNameWrapEnabled: boolean // 侧栏频道名自动换行
  showAvatar: boolean
  avatarVisibilityScope: AvatarVisibilityScope
  preferStaticAvatarDecoration: boolean
  chatSkinEnabled: boolean // 本地显示频道角色聊天装扮；关闭只影响本机渲染
  backgroundMessageToneEnabled: boolean
  actionRibbonExpandMoreEnabled: boolean // 顶部“更多”开启时展开为多行工具区；关闭时使用传统下拉
  avatarSize: number            // 头像大小 (px)
  avatarBorderRadius: number    // 头像圆角 (0-50, 50为圆形)
  showInputPreview: boolean
  typingPreviewPlacement: TypingPreviewPlacement
  pdfPasteOptimizationEnabled: boolean
  editingSelfActionsPlacement: EditingSelfActionsPlacement
  centerMessageOnEdit: boolean
  autoScrollTypingPreview: boolean
  mergeNeighbors: boolean
  battleReportCardExpandedByDefault: boolean
  showPinnedMessages: boolean
  historyNavigationOpacity: number
  alwaysShowTimestamp: boolean
  timestampFormat: TimestampFormat
  maxExportMessages: number
  maxExportConcurrency: number
  messageImageSnapshotWidth: number
  fontSize: number
  lineHeight: number
  letterSpacing: number
  globalFontFamily: string
  globalFontSourceType: FontSourceType
  globalFontAssetId: string | null
  fontEnhancedCoverageEnabled: boolean
  bubbleGap: number
  compactBubbleGap: number
  localizedBubbleVisualOffset: number
  localizedAvatarSideOffset: number
  paragraphSpacing: number
  messagePaddingX: number
  messagePaddingY: number
  sendShortcut: 'enter' | 'ctrlEnter'
  mobileSendShortcutEnabled: boolean
  autoCorrectPunctuation: boolean
  autoOocOnParenStart: boolean
  autoOocRoleOnParenStart: boolean
  inputToolbarImageEditorEnabled: boolean
  mobileMinimalInputEnabled: boolean
  mobileSwipeToReplyEnabled: boolean
  mobileTheaterHideWhileTyping: boolean
  mobileTheaterPipEnabled: boolean
  channelAggregateBadgeEnabled: boolean
  enableIcToggleHotkey: boolean
  favoriteChannelBarEnabled: boolean
  favoriteChannelIdsByWorld: Record<string, string[]>
  favoriteChannelHotkeysByWorld: Record<string, Record<string, FavoriteHotkey>>
  worldKeywordHighlightEnabled: boolean
  worldKeywordUnderlineOnly: boolean
  worldKeywordTooltipEnabled: boolean
  worldKeywordTooltipHoverEnabled: boolean
  worldKeywordTooltipClickEnabled: boolean
  worldKeywordDeduplicateEnabled: boolean
  worldKeywordTooltipTextIndent: number  // 术语气泡多段首行缩进（em），0 为关闭
  worldKeywordQuickInputEnabled: boolean  // 术语快捷输入
  worldKeywordQuickInputTrigger: string   // 术语快捷输入触发字符，默认 /
  identityQuickSwitchTrigger: string      // 角色快捷切换触发字符，默认 /
  identityVariantQuickSwitchTrigger: string // 身份差分快捷切换触发字符，默认 =
  identityQuickBarEnabled: boolean        // 输入框旁快速角色栏，默认开启
  identityQuickBarLimit: number           // 快速角色栏最多显示角色数
  emojiInputHintEnabled: boolean          // 输入内容命中表情备注时在输入框上方提示，默认开启
  identityVariantInputHintEnabled: boolean // 输入内容命中当前角色差分关键词时提示，默认开启
  composerHintsPosition: ComposerHintsPosition // 快捷候选横向位置，默认居中
  composerHintsScalePercent: number       // 快捷候选尺寸百分比
  interjectSwitchRule: InterjectSwitchRule // 插话后第二条消息的模式切换规则
  toolbarHotkeys: Record<ToolbarHotkeyKey, ToolbarHotkeyConfig>
  autoSwitchRoleOnIcOocToggle: boolean
  // 拖拽排序
  showDragIndicator: boolean  // 拖拽时显示蓝色指示线
  mobileMessageDragLongPressEnabled: boolean  // 移动端长按左侧拖动控件后才开始拖动消息
  highlightNewlySentMessage: boolean  // 新到达消息短暂弱高亮（兼容旧键名）
  themeSelectionMode: ThemeSelectionMode
  activePlatformThemeId: string | null
  // 自定义主题
  customThemeEnabled: boolean
  customThemes: CustomTheme[]
  activeCustomThemeId: string | null
  // 右键菜单
  disableContextMenu: boolean
  quickGalleryLinkedEmojiSendDirectly: boolean
  quickGalleryPageSize: number
  messageSoundMode: MessageSoundMode
  worldMessageToastEnabled: boolean
  // 输入区域自定义高度
  inputAreaHeight: number  // 0 means auto
  // 人物卡
  characterCardBadgeSettingsExpanded: boolean
  characterCardBadgeEnabled: boolean
  botBadgeStyle: BotBadgeStyle
  characterCardBadgeVisibilityScope: MessageVisibilityScope
  characterCardBadgeAutoContrastEnabled: boolean
  characterCardAutoSyncBotNickname: boolean
  onlineCharacterCardsEnabled: boolean
  characterCardSnapshotUploadEnabled: boolean
  characterCardBadgeTemplateByWorld: Record<string, string>
  identityRemarkAutoContrastEnabled: boolean
  showOwnIdentityRemark: boolean
  showOthersIdentityRemark: boolean
  dice3dEnabled: boolean
}

export const FAVORITE_CHANNEL_LIMIT = 4

const STORAGE_KEY = 'sealchat_display_settings'
const DISPLAY_SETTINGS_DEFAULT_MIGRATION_KEY = 'sealchat_display_settings_defaults_v2_done'
const MOBILE_MINIMAL_INPUT_MIGRATION_KEY = 'sealchat_mobile_minimal_input_default_v1_done'

const SLICE_LIMIT_DEFAULT = 5000
const SLICE_LIMIT_MIN = 1000
const SLICE_LIMIT_MAX = 20000
const CONCURRENCY_DEFAULT = 2
const CONCURRENCY_MIN = 1
const CONCURRENCY_MAX = 8
const MESSAGE_IMAGE_SNAPSHOT_WIDTH_DEFAULT = 380
const MESSAGE_IMAGE_SNAPSHOT_WIDTH_MIN = 280
const MESSAGE_IMAGE_SNAPSHOT_WIDTH_MAX = 800
export const MESSAGE_IMAGE_SNAPSHOT_WIDTH_LIMITS = {
  DEFAULT: MESSAGE_IMAGE_SNAPSHOT_WIDTH_DEFAULT,
  MIN: MESSAGE_IMAGE_SNAPSHOT_WIDTH_MIN,
  MAX: MESSAGE_IMAGE_SNAPSHOT_WIDTH_MAX,
}
const IDENTITY_QUICK_BAR_LIMIT_DEFAULT = 5
const IDENTITY_QUICK_BAR_LIMIT_MIN = 2
const IDENTITY_QUICK_BAR_LIMIT_MAX = 10
export const IDENTITY_QUICK_BAR_LIMITS = {
  DEFAULT: IDENTITY_QUICK_BAR_LIMIT_DEFAULT,
  MIN: IDENTITY_QUICK_BAR_LIMIT_MIN,
  MAX: IDENTITY_QUICK_BAR_LIMIT_MAX,
}
const HISTORY_NAVIGATION_OPACITY_DEFAULT = 65
const HISTORY_NAVIGATION_OPACITY_MIN = 20
const HISTORY_NAVIGATION_OPACITY_MAX = 100

const FONT_SIZE_DEFAULT = 15
const FONT_SIZE_MIN = 12
const FONT_SIZE_MAX = 22
const LINE_HEIGHT_DEFAULT = 1.6
const LINE_HEIGHT_MIN = 1.2
const LINE_HEIGHT_MAX = 2
const LETTER_SPACING_DEFAULT = 0
const LETTER_SPACING_MIN = -1
const LETTER_SPACING_MAX = 2
const BUBBLE_GAP_DEFAULT = 12
const BUBBLE_GAP_MIN = 0.5
const BUBBLE_GAP_MAX = 48
const COMPACT_BUBBLE_GAP_DEFAULT = 4
const COMPACT_BUBBLE_GAP_MIN = 0
const COMPACT_BUBBLE_GAP_MAX = 24
const LOCALIZED_BUBBLE_VISUAL_OFFSET_DEFAULT = 0
const LOCALIZED_BUBBLE_VISUAL_OFFSET_MIN = 0
const LOCALIZED_BUBBLE_VISUAL_OFFSET_MAX = 24
const LOCALIZED_AVATAR_SIDE_OFFSET_DEFAULT = 0
const LOCALIZED_AVATAR_SIDE_OFFSET_MIN = -16
const LOCALIZED_AVATAR_SIDE_OFFSET_MAX = 16
const PARAGRAPH_SPACING_DEFAULT = 8
const PARAGRAPH_SPACING_MIN = 0
const PARAGRAPH_SPACING_MAX = 24
const MESSAGE_PADDING_X_DEFAULT = 18
const MESSAGE_PADDING_X_MIN = 8
const MESSAGE_PADDING_X_MAX = 48
const MESSAGE_PADDING_Y_DEFAULT = 14
const MESSAGE_PADDING_Y_MIN = 4
const MESSAGE_PADDING_Y_MAX = 32
const SIDEBAR_WIDTH_DEFAULT = 272
const SIDEBAR_WIDTH_MIN = 220
const SIDEBAR_WIDTH_MAX = 520
export const SIDEBAR_WIDTH_LIMITS = {
  DEFAULT: SIDEBAR_WIDTH_DEFAULT,
  MIN: SIDEBAR_WIDTH_MIN,
  MAX: SIDEBAR_WIDTH_MAX,
}
const QUICK_GALLERY_PAGE_SIZE_DEFAULT = 15
const QUICK_GALLERY_PAGE_SIZE_MIN = 5
const QUICK_GALLERY_PAGE_SIZE_MAX = 60
export const QUICK_GALLERY_PAGE_SIZE_LIMITS = {
  DEFAULT: QUICK_GALLERY_PAGE_SIZE_DEFAULT,
  MIN: QUICK_GALLERY_PAGE_SIZE_MIN,
  MAX: QUICK_GALLERY_PAGE_SIZE_MAX,
}
const INPUT_AREA_HEIGHT_DEFAULT = 0  // 0 means auto (use default autosize)
const INPUT_AREA_HEIGHT_MIN = 80
const INPUT_AREA_HEIGHT_MAX = 600
export const INPUT_AREA_HEIGHT_LIMITS = {
  MIN: INPUT_AREA_HEIGHT_MIN,
  MAX: INPUT_AREA_HEIGHT_MAX,
}

// 头像样式常量
const AVATAR_SIZE_DEFAULT = 48
const AVATAR_SIZE_MIN = 32
const AVATAR_SIZE_MAX = 72
export const AVATAR_SIZE_LIMITS = {
  DEFAULT: AVATAR_SIZE_DEFAULT,
  MIN: AVATAR_SIZE_MIN,
  MAX: AVATAR_SIZE_MAX,
}
const AVATAR_BORDER_RADIUS_DEFAULT = 14 // 约等于 0.85rem
const AVATAR_BORDER_RADIUS_MIN = 0
const AVATAR_BORDER_RADIUS_MAX = 50 // 50% = 圆形
export const AVATAR_BORDER_RADIUS_LIMITS = {
  DEFAULT: AVATAR_BORDER_RADIUS_DEFAULT,
  MIN: AVATAR_BORDER_RADIUS_MIN,
  MAX: AVATAR_BORDER_RADIUS_MAX,
}
const normalizeInputAreaHeight = (value: unknown) => {
  const raw = coerceNumberInRange(
    value,
    INPUT_AREA_HEIGHT_DEFAULT,
    INPUT_AREA_HEIGHT_DEFAULT,
    INPUT_AREA_HEIGHT_MAX,
  )
  if (raw <= 0) return 0
  return Math.max(raw, INPUT_AREA_HEIGHT_MIN)
}
const normalizeQuickGalleryPageSize = (value: unknown) =>
  coerceNumberInRange(
    value,
    QUICK_GALLERY_PAGE_SIZE_DEFAULT,
    QUICK_GALLERY_PAGE_SIZE_MIN,
    QUICK_GALLERY_PAGE_SIZE_MAX,
  )
const KEYWORD_TOOLTIP_TEXT_INDENT_DEFAULT = 1  // 1em - 中文标准首行缩进
const KEYWORD_TOOLTIP_TEXT_INDENT_MIN = 0
const KEYWORD_TOOLTIP_TEXT_INDENT_MAX = 4
const SEND_SHORTCUT_DEFAULT: 'enter' | 'ctrlEnter' = 'enter'
const coerceSendShortcut = (value?: string): 'enter' | 'ctrlEnter' => (value === 'ctrlEnter' ? 'ctrlEnter' : 'enter')
const QUICK_INPUT_TRIGGER_DEFAULT = '/'
const coerceQuickInputTrigger = (value?: string): string => {
  if (typeof value === 'string' && value.length === 1) return value
  return QUICK_INPUT_TRIGGER_DEFAULT
}
const COMPOSER_HINTS_POSITION_DEFAULT: ComposerHintsPosition = 'center'
const COMPOSER_HINTS_SCALE_DEFAULT = 115
const COMPOSER_HINTS_SCALE_MIN = 85
const COMPOSER_HINTS_SCALE_MAX = 150
export const COMPOSER_HINTS_SCALE_LIMITS = {
  DEFAULT: COMPOSER_HINTS_SCALE_DEFAULT,
  MIN: COMPOSER_HINTS_SCALE_MIN,
  MAX: COMPOSER_HINTS_SCALE_MAX,
}
const coerceComposerHintsPosition = (value: unknown): ComposerHintsPosition => (
  value === 'left' || value === 'right' ? value : COMPOSER_HINTS_POSITION_DEFAULT
)
const coerceInterjectSwitchRule = (value: unknown): InterjectSwitchRule => {
  if (value === 'preserve' || value === 'forceOoc' || value === 'forceIc') {
    return value
  }
  return 'invert'
}
const coerceMessageSoundMode = (value: unknown): MessageSoundMode => {
  if (typeof value === 'string' && (MESSAGE_SOUND_MODE_VALUES as readonly string[]).includes(value)) {
    return value as MessageSoundMode
  }
  return 'away'
}
const TIMESTAMP_FORMAT_VALUES: TimestampFormat[] = ['relative', 'time', 'datetime', 'datetimeSeconds']
const TIMESTAMP_FORMAT_DEFAULT: TimestampFormat = 'time'
const LEGACY_TIMESTAMP_FORMAT_DEFAULT: TimestampFormat = 'datetimeSeconds'
const FONT_SOURCE_TYPES: FontSourceType[] = ['default', 'system', 'manual', 'upload', 'url', 'platform']
const coerceTimestampFormat = (value?: string): TimestampFormat => {
  if (typeof value === 'string') {
    const normalized = value.trim() as TimestampFormat
    if (TIMESTAMP_FORMAT_VALUES.includes(normalized)) {
      return normalized
    }
  }
  return TIMESTAMP_FORMAT_DEFAULT
}
const coerceFontSourceType = (value: unknown): FontSourceType => {
  if (typeof value === 'string') {
    const normalized = value.trim() as FontSourceType
    if (FONT_SOURCE_TYPES.includes(normalized)) {
      return normalized
    }
  }
  return 'default'
}
const normalizeFontAssetId = (value: unknown): string | null => {
  if (typeof value !== 'string') return null
  const normalized = value.trim()
  return normalized || null
}

const coerceLayout = (value?: string): DisplayLayout => (value === 'compact' ? 'compact' : 'bubble')
const coercePalette = (value?: string): DisplayPalette => (value === 'day' ? 'day' : 'night')
const normalizeSystemThemeBinding = (value: unknown): SystemThemeBinding => {
  if (!value || typeof value !== 'object') return { source: 'base', themeId: null }
  const source = (value as any).source
  const themeId = typeof (value as any).themeId === 'string' ? (value as any).themeId.trim() || null : null
  if ((source === 'platform' || source === 'personal') && themeId) {
    return { source, themeId }
  }
  return { source: 'base', themeId: null }
}
const coerceEditingSelfActionsPlacement = (value: unknown): EditingSelfActionsPlacement => (value === 'left' ? 'left' : 'right')
const coerceTypingPreviewPlacement = (value: unknown): TypingPreviewPlacement => (value === 'timeline' ? 'timeline' : 'standalone')
const BOT_BADGE_STYLE_VALUES: BotBadgeStyle[] = ['solidBlue', 'solidTone', 'outline', 'dice']
const BOT_BADGE_STYLE_DEFAULT: BotBadgeStyle = 'solidBlue'
const coerceBotBadgeStyle = (value: unknown): BotBadgeStyle => (
  value === 'solidMuted'
    ? 'solidTone'
    : typeof value === 'string' && BOT_BADGE_STYLE_VALUES.includes(value as BotBadgeStyle)
      ? value as BotBadgeStyle
    : BOT_BADGE_STYLE_DEFAULT
)
const CHARACTER_CARD_BADGE_VISIBILITY_SCOPE_DEFAULT: MessageVisibilityScope = 'ic'
const LEGACY_CHARACTER_CARD_BADGE_VISIBILITY_SCOPE_DEFAULT: MessageVisibilityScope = 'all'
const coerceCharacterCardBadgeVisibilityScope = (value: unknown): MessageVisibilityScope => (
  normalizeMessageVisibilityScope(value, CHARACTER_CARD_BADGE_VISIBILITY_SCOPE_DEFAULT)
)
const coerceBoolean = (value: any): boolean => value !== false
const coerceNumberInRange = (value: any, fallback: number, min: number, max: number): number => {
  const num = Number(value)
  if (!Number.isFinite(num)) return fallback
  if (num < min) return min
  if (num > max) return max
  return Math.round(num)
}
const coerceFloatInRange = (value: any, fallback: number, min: number, max: number): number => {
  const num = Number(value)
  if (!Number.isFinite(num)) return fallback
  if (num < min) return min
  if (num > max) return max
  return num
}
const normalizeFavoriteIds = (value: any): string[] => {
  if (!Array.isArray(value)) return []
  const normalized: string[] = []
  const seen = new Set<string>()
  for (const entry of value) {
    let id = ''
    if (typeof entry === 'string') {
      id = entry.trim()
    } else if (entry != null && typeof entry.toString === 'function') {
      id = String(entry).trim()
    }
    if (!id || seen.has(id)) {
      continue
    }
    normalized.push(id)
    seen.add(id)
    if (normalized.length >= FAVORITE_CHANNEL_LIMIT) break
  }
  return normalized
}

const normalizeFavoriteMap = (value: any): Record<string, string[]> => {
  if (!value || typeof value !== 'object') return {}
  const result: Record<string, string[]> = {}
  Object.entries(value as Record<string, unknown>).forEach(([key, ids]) => {
    const normalized = normalizeFavoriteIds(ids)
    if (normalized.length) {
      result[key] = normalized.slice(0, FAVORITE_CHANNEL_LIMIT)
    }
  })
  return result
}

const isPlainObject = (value: unknown): value is Record<string, any> =>
  !!value && typeof value === 'object' && !Array.isArray(value)

const composeHotkeyComboLabel = (key: string, flags: { ctrl?: boolean; meta?: boolean; alt?: boolean; shift?: boolean }) => {
  const parts: string[] = []
  const modifierOnly = key === 'Control' || key === 'Meta' || key === 'Alt' || key === 'Shift'
  if (modifierOnly) {
    if (flags.ctrl) parts.push('Ctrl')
    if (flags.meta) parts.push('Cmd')
    if (flags.alt) parts.push('Alt')
    if (flags.shift) parts.push('Shift')
    if (!parts.length) parts.push(key === 'Control' ? 'Ctrl' : key === 'Meta' ? 'Cmd' : key)
    return parts.join('+')
  }
  if (flags.ctrl && key !== 'Control') parts.push('Ctrl')
  if (flags.meta && key !== 'Meta') parts.push('Cmd')
  if (flags.alt && key !== 'Alt') parts.push('Alt')
  if (flags.shift && key !== 'Shift') parts.push('Shift')
  const keyLabel = key === 'Control' ? 'Ctrl' : key === 'Meta' ? 'Cmd' : key
  parts.push(keyLabel.length === 1 ? keyLabel.toUpperCase() : keyLabel)
  return parts.join('+')
}

const normalizeFavoriteHotkeyEntry = (value: any): FavoriteHotkey | null => {
  if (!isPlainObject(value)) return null
  const key = typeof value.key === 'string' ? value.key.trim() : ''
  if (!key) return null
  const flags = {
    ctrl: value.ctrl ? true : undefined,
    meta: value.meta ? true : undefined,
    alt: value.alt ? true : undefined,
    shift: value.shift ? true : undefined,
  }
  const combo =
    typeof value.combo === 'string' && value.combo.trim()
      ? value.combo.trim()
      : composeHotkeyComboLabel(key, flags)
  return {
    combo,
    key,
    ctrl: flags.ctrl,
    meta: flags.meta,
    alt: flags.alt,
    shift: flags.shift,
  }
}

const normalizeFavoriteHotkeyMap = (value: any): Record<string, Record<string, FavoriteHotkey>> => {
  if (!isPlainObject(value)) return {}
  const result: Record<string, Record<string, FavoriteHotkey>> = {}
  Object.entries(value).forEach(([worldId, entries]) => {
    if (!isPlainObject(entries)) {
      return
    }
    const normalizedWorld: Record<string, FavoriteHotkey> = {}
    Object.entries(entries as Record<string, unknown>).forEach(([channelId, hotkey]) => {
      const normalized = normalizeFavoriteHotkeyEntry(hotkey)
      if (normalized) {
        normalizedWorld[channelId] = normalized
      }
    })
    if (Object.keys(normalizedWorld).length) {
      result[worldId] = normalizedWorld
    }
  })
  return result
}

const cloneDeepHotkeys = (value: Record<string, Record<string, FavoriteHotkey>>): Record<string, Record<string, FavoriteHotkey>> => {
  const clone: Record<string, Record<string, FavoriteHotkey>> = {}
  Object.entries(value || {}).forEach(([worldId, entries]) => {
    clone[worldId] = { ...entries }
  })
  return clone
}

const WORLD_FALLBACK_KEY = '__global__'

const createDefaultToolbarHotkeys = (): Record<ToolbarHotkeyKey, ToolbarHotkeyConfig> => ({
  send: {
    enabled: false,
    hotkey: null,
  },
  icToggle: {
    enabled: true,
    hotkey: { combo: 'Esc', key: 'Escape' },
  },
  interject: {
    enabled: true,
    hotkey: { combo: 'Alt+I', key: 'I', alt: true },
  },
  whisper: {
    enabled: true,
    hotkey: { combo: 'Ctrl+W', key: 'W', ctrl: true },
  },
  upload: {
    enabled: true,
    hotkey: { combo: 'Ctrl+U', key: 'U', ctrl: true },
  },
  richMode: {
    enabled: true,
    hotkey: { combo: 'Ctrl+Shift+R', key: 'R', ctrl: true, shift: true },
  },
  broadcast: {
    enabled: true,
    hotkey: { combo: 'Ctrl+B', key: 'B', ctrl: true },
  },
  emoji: {
    enabled: true,
    hotkey: { combo: 'Ctrl+E', key: 'E', ctrl: true },
  },
  wideInput: {
    enabled: true,
    hotkey: { combo: 'Ctrl+L', key: 'L', ctrl: true },
  },
  history: {
    enabled: true,
    hotkey: { combo: 'Ctrl+H', key: 'H', ctrl: true },
  },
  diceTray: {
    enabled: true,
    hotkey: { combo: 'Ctrl+D', key: 'D', ctrl: true },
  },
  identityWheel: {
    enabled: true,
    hotkey: { combo: 'Shift', key: 'Shift', shift: true },
  },
})


export const createDefaultDisplaySettings = (): DisplaySettings => ({
  layout: 'compact',
  palette: 'night',
  followSystemTheme: false,
  systemDayTheme: { source: 'base', themeId: null },
  systemNightTheme: { source: 'base', themeId: null },
  dayThemeBinding: { source: 'inherit', themeId: null },
  nightThemeBinding: { source: 'inherit', themeId: null },
  sidebarWidth: SIDEBAR_WIDTH_DEFAULT,
  channelNameWrapEnabled: false,
  showAvatar: true,
  avatarVisibilityScope: 'all',
  preferStaticAvatarDecoration: false,
  chatSkinEnabled: true,
  backgroundMessageToneEnabled: true,
  actionRibbonExpandMoreEnabled: false,
  avatarSize: AVATAR_SIZE_DEFAULT,
  avatarBorderRadius: AVATAR_BORDER_RADIUS_DEFAULT,
  showInputPreview: true,
  typingPreviewPlacement: 'standalone',
  pdfPasteOptimizationEnabled: false,
  editingSelfActionsPlacement: 'right',
  centerMessageOnEdit: false,
  autoScrollTypingPreview: false,
  mergeNeighbors: true,
  battleReportCardExpandedByDefault: false,
  showPinnedMessages: true,
  historyNavigationOpacity: HISTORY_NAVIGATION_OPACITY_DEFAULT,
  alwaysShowTimestamp: false,
  timestampFormat: TIMESTAMP_FORMAT_DEFAULT,
  maxExportMessages: SLICE_LIMIT_DEFAULT,
  maxExportConcurrency: CONCURRENCY_DEFAULT,
  messageImageSnapshotWidth: MESSAGE_IMAGE_SNAPSHOT_WIDTH_DEFAULT,
  fontSize: FONT_SIZE_DEFAULT,
  lineHeight: LINE_HEIGHT_DEFAULT,
  letterSpacing: LETTER_SPACING_DEFAULT,
  globalFontFamily: '',
  globalFontSourceType: 'default',
  globalFontAssetId: null,
  fontEnhancedCoverageEnabled: false,
  bubbleGap: BUBBLE_GAP_DEFAULT,
  compactBubbleGap: COMPACT_BUBBLE_GAP_DEFAULT,
  localizedBubbleVisualOffset: LOCALIZED_BUBBLE_VISUAL_OFFSET_DEFAULT,
  localizedAvatarSideOffset: LOCALIZED_AVATAR_SIDE_OFFSET_DEFAULT,
  paragraphSpacing: PARAGRAPH_SPACING_DEFAULT,
  messagePaddingX: MESSAGE_PADDING_X_DEFAULT,
  messagePaddingY: MESSAGE_PADDING_Y_DEFAULT,
  sendShortcut: SEND_SHORTCUT_DEFAULT,
  mobileSendShortcutEnabled: false,
  autoCorrectPunctuation: true,
  autoOocOnParenStart: true,
  autoOocRoleOnParenStart: false,
  inputToolbarImageEditorEnabled: true,
  mobileMinimalInputEnabled: isMobileBrowserRuntime(),
  mobileSwipeToReplyEnabled: true,
  mobileTheaterHideWhileTyping: false,
  mobileTheaterPipEnabled: false,
  channelAggregateBadgeEnabled: true,
  enableIcToggleHotkey: true,
  favoriteChannelBarEnabled: false,
  favoriteChannelIdsByWorld: {},
  favoriteChannelHotkeysByWorld: {},
  worldKeywordHighlightEnabled: true,
  worldKeywordUnderlineOnly: true,
  worldKeywordTooltipEnabled: DEFAULT_WORLD_KEYWORD_TOOLTIP_INTERACTION.tooltipEnabled,
  worldKeywordTooltipHoverEnabled: DEFAULT_WORLD_KEYWORD_TOOLTIP_INTERACTION.hoverEnabled,
  worldKeywordTooltipClickEnabled: DEFAULT_WORLD_KEYWORD_TOOLTIP_INTERACTION.clickEnabled,
  worldKeywordDeduplicateEnabled: true,
  worldKeywordTooltipTextIndent: KEYWORD_TOOLTIP_TEXT_INDENT_DEFAULT,
  worldKeywordQuickInputEnabled: true,
  worldKeywordQuickInputTrigger: '/',
  identityQuickSwitchTrigger: '/',
  identityVariantQuickSwitchTrigger: '=',
  identityQuickBarEnabled: true,
  identityQuickBarLimit: IDENTITY_QUICK_BAR_LIMIT_DEFAULT,
  emojiInputHintEnabled: true,
  identityVariantInputHintEnabled: true,
  composerHintsPosition: COMPOSER_HINTS_POSITION_DEFAULT,
  composerHintsScalePercent: COMPOSER_HINTS_SCALE_DEFAULT,
  interjectSwitchRule: 'invert',
  toolbarHotkeys: createDefaultToolbarHotkeys(),
  autoSwitchRoleOnIcOocToggle: true,
  showDragIndicator: false,  // 默认隐藏拖拽指示线
  mobileMessageDragLongPressEnabled: false,
  highlightNewlySentMessage: true,
  themeSelectionMode: 'inherit',
  activePlatformThemeId: null,
  customThemeEnabled: false,
  customThemes: [],
  activeCustomThemeId: null,
  disableContextMenu: true,  // 默认禁用浏览器右键菜单
  quickGalleryLinkedEmojiSendDirectly: false,
  quickGalleryPageSize: QUICK_GALLERY_PAGE_SIZE_DEFAULT,
  messageSoundMode: 'away',
  worldMessageToastEnabled: true,
  inputAreaHeight: INPUT_AREA_HEIGHT_DEFAULT,
  characterCardBadgeSettingsExpanded: true,
  characterCardBadgeEnabled: true,
  botBadgeStyle: BOT_BADGE_STYLE_DEFAULT,
  characterCardBadgeVisibilityScope: CHARACTER_CARD_BADGE_VISIBILITY_SCOPE_DEFAULT,
  characterCardBadgeAutoContrastEnabled: true,
  characterCardAutoSyncBotNickname: true,
  onlineCharacterCardsEnabled: true,
  characterCardSnapshotUploadEnabled: true,
  characterCardBadgeTemplateByWorld: {},
  identityRemarkAutoContrastEnabled: true,
  showOwnIdentityRemark: true,
  showOthersIdentityRemark: true,
  dice3dEnabled: true,
})
const defaultSettings = (): DisplaySettings => createDefaultDisplaySettings()

const normalizeToolbarHotkeyConfig = (value: any): ToolbarHotkeyConfig => {
  const enabled = typeof value?.enabled === 'boolean' ? value.enabled : true
  const hotkey = value?.hotkey ? normalizeFavoriteHotkeyEntry(value.hotkey) : null
  return { enabled, hotkey }
}

const normalizeToolbarHotkeys = (value: any): Record<ToolbarHotkeyKey, ToolbarHotkeyConfig> => {
  const defaults = createDefaultToolbarHotkeys()
  if (!value || typeof value !== 'object') {
    return defaults
  }
  const result: Record<string, ToolbarHotkeyConfig> = {}
  const keys: ToolbarHotkeyKey[] = [
    'send',
    'icToggle',
    'interject',
    'whisper',
    'upload',
    'richMode',
    'broadcast',
    'emoji',
    'wideInput',
    'history',
    'diceTray',
    'identityWheel',
  ]
  keys.forEach((key) => {
    const normalized = value[key] ? normalizeToolbarHotkeyConfig(value[key]) : defaults[key]
    if (key === 'identityWheel' && normalized.hotkey?.key === 'Wheel') {
      result[key] = defaults[key]
      return
    }
    result[key] = normalized
  })
  return result as Record<ToolbarHotkeyKey, ToolbarHotkeyConfig>
}

const normalizeCustomThemeColors = (value: any): CustomThemeColors => {
  if (!value || typeof value !== 'object') return {}
  const result: CustomThemeColors = {}
  const colorKeys: (keyof CustomThemeColors)[] = [
    'bgSurface', 'bgElevated', 'bgInput', 'bgHeader',
    'textPrimary', 'textSecondary',
    'chatIcBg', 'chatOocBg', 'chatStageBg', 'chatPreviewBg', 'chatPreviewDot',
    'borderMute', 'borderStrong',
    'primaryColor', 'primaryColorHover', 'actionRibbonHoverText',
    'keywordBg', 'keywordBorder',
    'inlineCodeBg', 'inlineCodeFg', 'inlineCodeBorder',
  ]
  colorKeys.forEach(key => {
    if (typeof value[key] === 'string' && value[key].trim()) {
      result[key] = value[key].trim()
    }
  })
  return result
}

const normalizeCustomTheme = (value: any): CustomTheme | null => {
  if (!value || typeof value !== 'object') return null
  const id = typeof value.id === 'string' ? value.id.trim() : ''
  const name = typeof value.name === 'string' ? value.name.trim() : ''
  if (!id || !name) return null
  return {
    id,
    name,
    colors: normalizeCustomThemeColors(value.colors),
    createdAt: typeof value.createdAt === 'number' ? value.createdAt : Date.now(),
    updatedAt: typeof value.updatedAt === 'number' ? value.updatedAt : Date.now(),
  }
}

const normalizeCustomThemes = (value: any): CustomTheme[] => {
  if (!Array.isArray(value)) return []
  const result: CustomTheme[] = []
  const seenIds = new Set<string>()
  for (const item of value) {
    const normalized = normalizeCustomTheme(item)
    if (normalized && !seenIds.has(normalized.id)) {
      result.push(normalized)
      seenIds.add(normalized.id)
    }
  }
  return result
}

const normalizeThemeSelectionMode = (value: unknown): ThemeSelectionMode => {
  if (value === 'platform' || value === 'personal' || value === 'none') {
    return value
  }
  return 'inherit'
}

const normalizePlatformTheme = (value: any): PlatformTheme | null => {
  const normalized = normalizeCustomTheme(value)
  if (!normalized) return null
  return normalized
}

const normalizePlatformThemes = (value: any): PlatformTheme[] => {
  if (!Array.isArray(value)) return []
  const result: PlatformTheme[] = []
  const seenIds = new Set<string>()
  for (const item of value) {
    const normalized = normalizePlatformTheme(item)
    if (normalized && !seenIds.has(normalized.id)) {
      result.push(normalized)
      seenIds.add(normalized.id)
    }
  }
  return result
}

interface ParsedStoredSettingsResult {
  settings: DisplaySettings
  migrated: boolean
}

const hasPaletteThemeBindings = (value: unknown) => (
  !!value
  && typeof value === 'object'
  && (
    Object.prototype.hasOwnProperty.call(value, 'dayThemeBinding')
    || Object.prototype.hasOwnProperty.call(value, 'nightThemeBinding')
  )
)

const parseStoredSettingsInternal = (
  raw: string | null | undefined,
  migrateLegacyDefaults = true,
): ParsedStoredSettingsResult => {
  if (!raw) {
    return { settings: defaultSettings(), migrated: false }
  }
  try {
    const parsed = JSON.parse(raw) as Partial<DisplaySettings>
    const favoriteChannelIdsByWorld = normalizeFavoriteMap((parsed as any)?.favoriteChannelIdsByWorld)
    const favoriteChannelHotkeysByWorld = normalizeFavoriteHotkeyMap(
      (parsed as any)?.favoriteChannelHotkeysByWorld,
    )
    const toolbarHotkeys = normalizeToolbarHotkeys((parsed as any)?.toolbarHotkeys)
    if ((parsed as any)?.enableIcToggleHotkey === false && toolbarHotkeys.icToggle) {
      toolbarHotkeys.icToggle = {
        ...toolbarHotkeys.icToggle,
        enabled: false,
      }
    }
    if (Object.keys(favoriteChannelIdsByWorld).length === 0 && Array.isArray((parsed as any)?.favoriteChannelIds)) {
      const legacyIds = normalizeFavoriteIds((parsed as any)?.favoriteChannelIds)
      if (legacyIds.length) {
        favoriteChannelIdsByWorld[WORLD_FALLBACK_KEY] = legacyIds.slice(0, FAVORITE_CHANNEL_LIMIT)
      }
    }
    const themeSelectionMode = normalizeThemeSelectionMode((parsed as any)?.themeSelectionMode)
    const activePlatformThemeId = typeof (parsed as any)?.activePlatformThemeId === 'string'
      ? (parsed as any).activePlatformThemeId.trim() || null
      : null
    const migratedSelection = migrateLegacyThemeSelection({
      customThemeEnabled: (parsed as any)?.customThemeEnabled,
      activeCustomThemeId: typeof (parsed as any)?.activeCustomThemeId === 'string'
        ? (parsed as any).activeCustomThemeId
        : null,
    })

    const settings: DisplaySettings = {
      layout: coerceLayout(parsed.layout),
      palette: coercePalette(parsed.palette),
      followSystemTheme: coerceBoolean((parsed as any)?.followSystemTheme ?? false),
      systemDayTheme: normalizeSystemThemeBinding((parsed as any)?.systemDayTheme),
      systemNightTheme: normalizeSystemThemeBinding((parsed as any)?.systemNightTheme),
      dayThemeBinding: normalizePaletteThemeBinding((parsed as any)?.dayThemeBinding),
      nightThemeBinding: normalizePaletteThemeBinding((parsed as any)?.nightThemeBinding),
      sidebarWidth: coerceNumberInRange(
        (parsed as any)?.sidebarWidth,
        SIDEBAR_WIDTH_DEFAULT,
        SIDEBAR_WIDTH_MIN,
        SIDEBAR_WIDTH_MAX,
      ),
      channelNameWrapEnabled: coerceBoolean((parsed as any)?.channelNameWrapEnabled ?? false),
      showAvatar: coerceBoolean(parsed.showAvatar),
      avatarVisibilityScope: normalizeAvatarVisibilityScope((parsed as any)?.avatarVisibilityScope),
      preferStaticAvatarDecoration: coerceBoolean((parsed as any)?.preferStaticAvatarDecoration ?? false),
      chatSkinEnabled: coerceBoolean((parsed as any)?.chatSkinEnabled ?? true),
      backgroundMessageToneEnabled: coerceBoolean((parsed as any)?.backgroundMessageToneEnabled ?? true),
      actionRibbonExpandMoreEnabled: coerceBoolean((parsed as any)?.actionRibbonExpandMoreEnabled ?? false),
      avatarSize: coerceNumberInRange(
        (parsed as any)?.avatarSize,
        AVATAR_SIZE_DEFAULT,
        AVATAR_SIZE_MIN,
        AVATAR_SIZE_MAX,
      ),
      avatarBorderRadius: coerceNumberInRange(
        (parsed as any)?.avatarBorderRadius,
        AVATAR_BORDER_RADIUS_DEFAULT,
        AVATAR_BORDER_RADIUS_MIN,
        AVATAR_BORDER_RADIUS_MAX,
      ),
      showInputPreview: coerceBoolean(parsed.showInputPreview),
      typingPreviewPlacement: coerceTypingPreviewPlacement((parsed as any)?.typingPreviewPlacement),
      pdfPasteOptimizationEnabled: (parsed as any)?.pdfPasteOptimizationEnabled === true,
      editingSelfActionsPlacement: coerceEditingSelfActionsPlacement((parsed as any)?.editingSelfActionsPlacement),
      centerMessageOnEdit: parsed.centerMessageOnEdit === true,
      autoScrollTypingPreview: coerceBoolean((parsed as any)?.autoScrollTypingPreview ?? false),
      mergeNeighbors: coerceBoolean(parsed.mergeNeighbors),
      battleReportCardExpandedByDefault: coerceBoolean((parsed as any)?.battleReportCardExpandedByDefault ?? false),
      showPinnedMessages: coerceBoolean((parsed as any)?.showPinnedMessages ?? true),
      historyNavigationOpacity: coerceNumberInRange(
        (parsed as any)?.historyNavigationOpacity,
        HISTORY_NAVIGATION_OPACITY_DEFAULT,
        HISTORY_NAVIGATION_OPACITY_MIN,
        HISTORY_NAVIGATION_OPACITY_MAX,
      ),
      alwaysShowTimestamp: coerceBoolean((parsed as any)?.alwaysShowTimestamp ?? false),
      timestampFormat: coerceTimestampFormat((parsed as any)?.timestampFormat),
      maxExportMessages: coerceNumberInRange(
        parsed.maxExportMessages,
        SLICE_LIMIT_DEFAULT,
        SLICE_LIMIT_MIN,
        SLICE_LIMIT_MAX,
      ),
      maxExportConcurrency: coerceNumberInRange(
        parsed.maxExportConcurrency,
        CONCURRENCY_DEFAULT,
        CONCURRENCY_MIN,
        CONCURRENCY_MAX,
      ),
      messageImageSnapshotWidth: coerceNumberInRange(
        (parsed as any)?.messageImageSnapshotWidth,
        MESSAGE_IMAGE_SNAPSHOT_WIDTH_DEFAULT,
        MESSAGE_IMAGE_SNAPSHOT_WIDTH_MIN,
        MESSAGE_IMAGE_SNAPSHOT_WIDTH_MAX,
      ),
      fontSize: coerceNumberInRange(parsed.fontSize, FONT_SIZE_DEFAULT, FONT_SIZE_MIN, FONT_SIZE_MAX),
      lineHeight: coerceFloatInRange(parsed.lineHeight, LINE_HEIGHT_DEFAULT, LINE_HEIGHT_MIN, LINE_HEIGHT_MAX),
      letterSpacing: coerceFloatInRange(
        parsed.letterSpacing,
        LETTER_SPACING_DEFAULT,
        LETTER_SPACING_MIN,
        LETTER_SPACING_MAX,
      ),
      globalFontFamily: sanitizeFontFamilyName((parsed as any)?.globalFontFamily),
      globalFontSourceType: coerceFontSourceType((parsed as any)?.globalFontSourceType),
      globalFontAssetId: normalizeFontAssetId((parsed as any)?.globalFontAssetId),
      fontEnhancedCoverageEnabled: coerceBoolean((parsed as any)?.fontEnhancedCoverageEnabled ?? false),
      bubbleGap: coerceNumberInRange(parsed.bubbleGap, BUBBLE_GAP_DEFAULT, BUBBLE_GAP_MIN, BUBBLE_GAP_MAX),
      compactBubbleGap: coerceNumberInRange(
        parsed.compactBubbleGap,
        COMPACT_BUBBLE_GAP_DEFAULT,
        COMPACT_BUBBLE_GAP_MIN,
        COMPACT_BUBBLE_GAP_MAX,
      ),
      localizedBubbleVisualOffset: coerceFloatInRange(
        (parsed as any)?.localizedBubbleVisualOffset,
        LOCALIZED_BUBBLE_VISUAL_OFFSET_DEFAULT,
        LOCALIZED_BUBBLE_VISUAL_OFFSET_MIN,
        LOCALIZED_BUBBLE_VISUAL_OFFSET_MAX,
      ),
      localizedAvatarSideOffset: coerceFloatInRange(
        (parsed as any)?.localizedAvatarSideOffset,
        LOCALIZED_AVATAR_SIDE_OFFSET_DEFAULT,
        LOCALIZED_AVATAR_SIDE_OFFSET_MIN,
        LOCALIZED_AVATAR_SIDE_OFFSET_MAX,
      ),
      paragraphSpacing: coerceNumberInRange(
        parsed.paragraphSpacing,
        PARAGRAPH_SPACING_DEFAULT,
        PARAGRAPH_SPACING_MIN,
        PARAGRAPH_SPACING_MAX,
      ),
      messagePaddingX: coerceNumberInRange(
        parsed.messagePaddingX,
        MESSAGE_PADDING_X_DEFAULT,
        MESSAGE_PADDING_X_MIN,
        MESSAGE_PADDING_X_MAX,
      ),
      messagePaddingY: coerceNumberInRange(
        parsed.messagePaddingY,
        MESSAGE_PADDING_Y_DEFAULT,
        MESSAGE_PADDING_Y_MIN,
        MESSAGE_PADDING_Y_MAX,
      ),
      sendShortcut: coerceSendShortcut((parsed as any)?.sendShortcut),
      mobileSendShortcutEnabled: parsed.mobileSendShortcutEnabled === true,
      autoCorrectPunctuation: coerceBoolean((parsed as any)?.autoCorrectPunctuation ?? true),
      autoOocOnParenStart: coerceBoolean((parsed as any)?.autoOocOnParenStart ?? true),
      autoOocRoleOnParenStart: coerceBoolean((parsed as any)?.autoOocRoleOnParenStart ?? false),
      inputToolbarImageEditorEnabled: coerceBoolean(parsed.inputToolbarImageEditorEnabled ?? true),
      mobileMinimalInputEnabled: coerceBoolean((parsed as any)?.mobileMinimalInputEnabled ?? false),
      mobileSwipeToReplyEnabled: coerceBoolean(parsed.mobileSwipeToReplyEnabled),
      mobileTheaterHideWhileTyping: coerceBoolean((parsed as any)?.mobileTheaterHideWhileTyping ?? false),
      mobileTheaterPipEnabled: coerceBoolean((parsed as any)?.mobileTheaterPipEnabled ?? false),
      channelAggregateBadgeEnabled: coerceBoolean((parsed as any)?.channelAggregateBadgeEnabled ?? true),
      enableIcToggleHotkey: coerceBoolean((parsed as any)?.enableIcToggleHotkey ?? true),
      favoriteChannelBarEnabled: coerceBoolean(parsed.favoriteChannelBarEnabled),
      favoriteChannelIdsByWorld,
      favoriteChannelHotkeysByWorld,
      worldKeywordHighlightEnabled: coerceBoolean((parsed as any)?.worldKeywordHighlightEnabled ?? true),
      worldKeywordUnderlineOnly: coerceBoolean((parsed as any)?.worldKeywordUnderlineOnly ?? true),
      worldKeywordTooltipEnabled: coerceBoolean(
        (parsed as any)?.worldKeywordTooltipEnabled ?? DEFAULT_WORLD_KEYWORD_TOOLTIP_INTERACTION.tooltipEnabled,
      ),
      worldKeywordTooltipHoverEnabled: coerceBoolean(
        (parsed as any)?.worldKeywordTooltipHoverEnabled ?? DEFAULT_WORLD_KEYWORD_TOOLTIP_INTERACTION.hoverEnabled,
      ),
      worldKeywordTooltipClickEnabled: coerceBoolean(
        (parsed as any)?.worldKeywordTooltipClickEnabled ?? DEFAULT_WORLD_KEYWORD_TOOLTIP_INTERACTION.clickEnabled,
      ),
      worldKeywordDeduplicateEnabled: coerceBoolean((parsed as any)?.worldKeywordDeduplicateEnabled ?? true),
      worldKeywordTooltipTextIndent: coerceFloatInRange(
        (parsed as any)?.worldKeywordTooltipTextIndent,
        KEYWORD_TOOLTIP_TEXT_INDENT_DEFAULT,
        KEYWORD_TOOLTIP_TEXT_INDENT_MIN,
        KEYWORD_TOOLTIP_TEXT_INDENT_MAX,
      ),
      worldKeywordQuickInputEnabled: coerceBoolean((parsed as any)?.worldKeywordQuickInputEnabled ?? true),
      worldKeywordQuickInputTrigger: coerceQuickInputTrigger((parsed as any)?.worldKeywordQuickInputTrigger),
      identityQuickSwitchTrigger: coerceQuickInputTrigger((parsed as any)?.identityQuickSwitchTrigger),
      identityVariantQuickSwitchTrigger: coerceQuickInputTrigger((parsed as any)?.identityVariantQuickSwitchTrigger || '='),
      identityQuickBarEnabled: coerceBoolean((parsed as any)?.identityQuickBarEnabled ?? true),
      identityQuickBarLimit: coerceNumberInRange(
        (parsed as any)?.identityQuickBarLimit,
        IDENTITY_QUICK_BAR_LIMIT_DEFAULT,
        IDENTITY_QUICK_BAR_LIMIT_MIN,
        IDENTITY_QUICK_BAR_LIMIT_MAX,
      ),
      emojiInputHintEnabled: coerceBoolean((parsed as any)?.emojiInputHintEnabled ?? true),
      identityVariantInputHintEnabled: coerceBoolean((parsed as any)?.identityVariantInputHintEnabled ?? true),
      composerHintsPosition: coerceComposerHintsPosition((parsed as any)?.composerHintsPosition),
      composerHintsScalePercent: coerceNumberInRange(
        (parsed as any)?.composerHintsScalePercent,
        COMPOSER_HINTS_SCALE_DEFAULT,
        COMPOSER_HINTS_SCALE_MIN,
        COMPOSER_HINTS_SCALE_MAX,
      ),
      interjectSwitchRule: coerceInterjectSwitchRule((parsed as any)?.interjectSwitchRule),
      toolbarHotkeys,
      autoSwitchRoleOnIcOocToggle: coerceBoolean((parsed as any)?.autoSwitchRoleOnIcOocToggle ?? true),
      showDragIndicator: coerceBoolean((parsed as any)?.showDragIndicator ?? false),
      mobileMessageDragLongPressEnabled: coerceBoolean((parsed as any)?.mobileMessageDragLongPressEnabled ?? false),
      highlightNewlySentMessage: coerceBoolean((parsed as any)?.highlightNewlySentMessage ?? true),
      themeSelectionMode:
        Object.prototype.hasOwnProperty.call(parsed as any, 'themeSelectionMode')
          ? themeSelectionMode
          : migratedSelection.themeSelectionMode,
      activePlatformThemeId:
        Object.prototype.hasOwnProperty.call(parsed as any, 'activePlatformThemeId')
          ? activePlatformThemeId
          : migratedSelection.activePlatformThemeId,
      customThemeEnabled: coerceBoolean((parsed as any)?.customThemeEnabled ?? false),
      customThemes: normalizeCustomThemes((parsed as any)?.customThemes),
      activeCustomThemeId: typeof (parsed as any)?.activeCustomThemeId === 'string' ? (parsed as any).activeCustomThemeId : null,
      disableContextMenu: coerceBoolean((parsed as any)?.disableContextMenu ?? true),
      quickGalleryLinkedEmojiSendDirectly: coerceBoolean((parsed as any)?.quickGalleryLinkedEmojiSendDirectly ?? false),
      quickGalleryPageSize: normalizeQuickGalleryPageSize((parsed as any)?.quickGalleryPageSize),
      messageSoundMode: coerceMessageSoundMode((parsed as any)?.messageSoundMode),
      worldMessageToastEnabled: coerceBoolean((parsed as any)?.worldMessageToastEnabled ?? true),
      inputAreaHeight: normalizeInputAreaHeight((parsed as any)?.inputAreaHeight),
      characterCardBadgeSettingsExpanded: normalizeCharacterCardBadgeSettingsExpanded(
        (parsed as any)?.characterCardBadgeSettingsExpanded,
      ),
      characterCardBadgeEnabled: coerceBoolean((parsed as any)?.characterCardBadgeEnabled ?? true),
      botBadgeStyle: coerceBotBadgeStyle((parsed as any)?.botBadgeStyle),
      characterCardBadgeVisibilityScope: coerceCharacterCardBadgeVisibilityScope(
        (parsed as any)?.characterCardBadgeVisibilityScope,
      ),
      characterCardBadgeAutoContrastEnabled: coerceBoolean((parsed as any)?.characterCardBadgeAutoContrastEnabled ?? true),
      characterCardAutoSyncBotNickname: coerceBoolean((parsed as any)?.characterCardAutoSyncBotNickname ?? true),
      onlineCharacterCardsEnabled: normalizeOnlineCharacterCardsEnabled((parsed as any)?.onlineCharacterCardsEnabled),
      characterCardSnapshotUploadEnabled: coerceBoolean((parsed as any)?.characterCardSnapshotUploadEnabled ?? true),
      characterCardBadgeTemplateByWorld: isPlainObject((parsed as any)?.characterCardBadgeTemplateByWorld)
        ? (parsed as any).characterCardBadgeTemplateByWorld
        : {},
      identityRemarkAutoContrastEnabled: coerceBoolean((parsed as any)?.identityRemarkAutoContrastEnabled ?? true),
      showOwnIdentityRemark: coerceBoolean((parsed as any)?.showOwnIdentityRemark ?? true),
      showOthersIdentityRemark: coerceBoolean((parsed as any)?.showOthersIdentityRemark ?? true),
      dice3dEnabled: coerceBoolean((parsed as any)?.dice3dEnabled ?? true),
    }

    if (!hasPaletteThemeBindings(parsed)) {
      Object.assign(settings, migrateLegacyPaletteThemeBindings(settings))
    }

    if (!migrateLegacyDefaults) {
      return { settings, migrated: false }
    }

    let migrated = false
    const hasBadgeVisibilityScope = Object.prototype.hasOwnProperty.call(parsed as any, 'characterCardBadgeVisibilityScope')
    const storedBadgeVisibilityScope = (parsed as any)?.characterCardBadgeVisibilityScope
    if (!hasBadgeVisibilityScope || storedBadgeVisibilityScope === LEGACY_CHARACTER_CARD_BADGE_VISIBILITY_SCOPE_DEFAULT) {
      settings.characterCardBadgeVisibilityScope = CHARACTER_CARD_BADGE_VISIBILITY_SCOPE_DEFAULT
      migrated = true
    }

    const hasTimestampFormat = Object.prototype.hasOwnProperty.call(parsed as any, 'timestampFormat')
    const storedTimestampFormat = typeof (parsed as any)?.timestampFormat === 'string'
      ? (parsed as any).timestampFormat.trim()
      : (parsed as any)?.timestampFormat
    if (!hasTimestampFormat || storedTimestampFormat === LEGACY_TIMESTAMP_FORMAT_DEFAULT) {
      settings.timestampFormat = TIMESTAMP_FORMAT_DEFAULT
      migrated = true
    }

    return { settings, migrated }
  } catch (error) {
    console.warn('加载常规设置设置失败，使用默认值', error)
    return { settings: defaultSettings(), migrated: false }
  }
}

export const parseStoredSettings = (raw: string | null | undefined): DisplaySettings => (
  parseStoredSettingsInternal(raw).settings
)

const resolveStoredSettings = (raw: string | null | undefined): DisplaySettings => {
  if (typeof window === 'undefined') {
    return parseStoredSettingsInternal(raw).settings
  }
  // 旧默认值只迁移一次，避免用户之后主动选择旧选项时被覆盖。
  const migrationDone = window.localStorage.getItem(DISPLAY_SETTINGS_DEFAULT_MIGRATION_KEY) === '1'
  const parsed = parseStoredSettingsInternal(raw, !migrationDone)
  if (!migrationDone) {
    try {
      if (parsed.migrated) {
        window.localStorage.setItem(STORAGE_KEY, JSON.stringify(parsed.settings))
      }
      window.localStorage.setItem(DISPLAY_SETTINGS_DEFAULT_MIGRATION_KEY, '1')
    } catch (error) {
      console.warn('常规设置默认值迁移失败，继续使用当前设置', error)
    }
  }
  return parsed.settings
}

const loadSettings = (): DisplaySettings => {
  if (typeof window === 'undefined') {
    return defaultSettings()
  }
  const settings = resolveStoredSettings(window.localStorage.getItem(STORAGE_KEY))
  if (
    isMobileBrowserRuntime()
    && window.localStorage.getItem(MOBILE_MINIMAL_INPUT_MIGRATION_KEY) !== '1'
  ) {
    const migrated = !settings.mobileMinimalInputEnabled
    settings.mobileMinimalInputEnabled = true
    try {
      if (migrated) {
        window.localStorage.setItem(STORAGE_KEY, JSON.stringify(settings))
      }
      window.localStorage.setItem(MOBILE_MINIMAL_INPUT_MIGRATION_KEY, '1')
    } catch (error) {
      console.warn('移动端简洁输入框默认值迁移失败，继续使用当前设置', error)
    }
  }
  return settings
}

let storageSyncBound = false
let systemThemeSyncBound = false
let systemThemeMediaQuery: MediaQueryList | null = null

const normalizeWith = (base: DisplaySettings, patch?: Partial<DisplaySettings>): DisplaySettings => ({
  layout: patch && patch.layout ? coerceLayout(patch.layout) : base.layout,
  palette: patch && patch.palette ? coercePalette(patch.palette) : base.palette,
  followSystemTheme:
    patch && Object.prototype.hasOwnProperty.call(patch, 'followSystemTheme')
      ? coerceBoolean((patch as any).followSystemTheme)
      : base.followSystemTheme,
  systemDayTheme:
    patch && Object.prototype.hasOwnProperty.call(patch, 'systemDayTheme')
      ? normalizeSystemThemeBinding((patch as any).systemDayTheme)
      : { ...base.systemDayTheme },
  systemNightTheme:
    patch && Object.prototype.hasOwnProperty.call(patch, 'systemNightTheme')
      ? normalizeSystemThemeBinding((patch as any).systemNightTheme)
      : { ...base.systemNightTheme },
  dayThemeBinding:
    patch && Object.prototype.hasOwnProperty.call(patch, 'dayThemeBinding')
      ? normalizePaletteThemeBinding((patch as any).dayThemeBinding)
      : { ...base.dayThemeBinding },
  nightThemeBinding:
    patch && Object.prototype.hasOwnProperty.call(patch, 'nightThemeBinding')
      ? normalizePaletteThemeBinding((patch as any).nightThemeBinding)
      : { ...base.nightThemeBinding },
  sidebarWidth:
    patch && Object.prototype.hasOwnProperty.call(patch, 'sidebarWidth')
      ? coerceNumberInRange((patch as any).sidebarWidth, SIDEBAR_WIDTH_DEFAULT, SIDEBAR_WIDTH_MIN, SIDEBAR_WIDTH_MAX)
      : base.sidebarWidth,
  channelNameWrapEnabled:
    patch && Object.prototype.hasOwnProperty.call(patch, 'channelNameWrapEnabled')
      ? coerceBoolean((patch as any).channelNameWrapEnabled)
      : base.channelNameWrapEnabled,
  showAvatar:
    patch && Object.prototype.hasOwnProperty.call(patch, 'showAvatar')
      ? coerceBoolean(patch.showAvatar)
      : base.showAvatar,
  avatarVisibilityScope:
    patch && Object.prototype.hasOwnProperty.call(patch, 'avatarVisibilityScope')
      ? normalizeAvatarVisibilityScope((patch as any).avatarVisibilityScope)
      : base.avatarVisibilityScope,
  preferStaticAvatarDecoration:
    patch && Object.prototype.hasOwnProperty.call(patch, 'preferStaticAvatarDecoration')
      ? coerceBoolean((patch as any).preferStaticAvatarDecoration)
      : base.preferStaticAvatarDecoration,
  chatSkinEnabled:
    patch && Object.prototype.hasOwnProperty.call(patch, 'chatSkinEnabled')
      ? coerceBoolean((patch as any).chatSkinEnabled)
      : base.chatSkinEnabled,
  backgroundMessageToneEnabled:
    patch && Object.prototype.hasOwnProperty.call(patch, 'backgroundMessageToneEnabled')
      ? coerceBoolean((patch as any).backgroundMessageToneEnabled)
      : base.backgroundMessageToneEnabled,
  actionRibbonExpandMoreEnabled:
    patch && Object.prototype.hasOwnProperty.call(patch, 'actionRibbonExpandMoreEnabled')
      ? coerceBoolean((patch as any).actionRibbonExpandMoreEnabled)
      : base.actionRibbonExpandMoreEnabled,
  avatarSize:
    patch && Object.prototype.hasOwnProperty.call(patch, 'avatarSize')
      ? coerceNumberInRange((patch as any).avatarSize, AVATAR_SIZE_DEFAULT, AVATAR_SIZE_MIN, AVATAR_SIZE_MAX)
      : base.avatarSize,
  avatarBorderRadius:
    patch && Object.prototype.hasOwnProperty.call(patch, 'avatarBorderRadius')
      ? coerceNumberInRange((patch as any).avatarBorderRadius, AVATAR_BORDER_RADIUS_DEFAULT, AVATAR_BORDER_RADIUS_MIN, AVATAR_BORDER_RADIUS_MAX)
      : base.avatarBorderRadius,
  showInputPreview:
    patch && Object.prototype.hasOwnProperty.call(patch, 'showInputPreview')
      ? coerceBoolean(patch.showInputPreview)
      : base.showInputPreview,
  typingPreviewPlacement:
    patch && Object.prototype.hasOwnProperty.call(patch, 'typingPreviewPlacement')
      ? coerceTypingPreviewPlacement((patch as any).typingPreviewPlacement)
      : base.typingPreviewPlacement,
  pdfPasteOptimizationEnabled:
    patch && Object.prototype.hasOwnProperty.call(patch, 'pdfPasteOptimizationEnabled')
      ? patch.pdfPasteOptimizationEnabled === true
      : base.pdfPasteOptimizationEnabled,
  editingSelfActionsPlacement:
    patch && Object.prototype.hasOwnProperty.call(patch, 'editingSelfActionsPlacement')
      ? coerceEditingSelfActionsPlacement((patch as any).editingSelfActionsPlacement)
      : base.editingSelfActionsPlacement,
  centerMessageOnEdit:
    patch && Object.prototype.hasOwnProperty.call(patch, 'centerMessageOnEdit')
      ? patch.centerMessageOnEdit === true
      : base.centerMessageOnEdit,
  autoScrollTypingPreview:
    patch && Object.prototype.hasOwnProperty.call(patch, 'autoScrollTypingPreview')
      ? coerceBoolean((patch as any).autoScrollTypingPreview)
      : base.autoScrollTypingPreview,
  mergeNeighbors:
    patch && Object.prototype.hasOwnProperty.call(patch, 'mergeNeighbors')
      ? coerceBoolean(patch.mergeNeighbors)
      : base.mergeNeighbors,
  battleReportCardExpandedByDefault:
    patch && Object.prototype.hasOwnProperty.call(patch, 'battleReportCardExpandedByDefault')
      ? coerceBoolean((patch as any).battleReportCardExpandedByDefault)
      : base.battleReportCardExpandedByDefault,
  showPinnedMessages:
    patch && Object.prototype.hasOwnProperty.call(patch, 'showPinnedMessages')
      ? coerceBoolean((patch as any)?.showPinnedMessages)
      : base.showPinnedMessages,
  historyNavigationOpacity:
    patch && Object.prototype.hasOwnProperty.call(patch, 'historyNavigationOpacity')
      ? coerceNumberInRange(
        (patch as any)?.historyNavigationOpacity,
        HISTORY_NAVIGATION_OPACITY_DEFAULT,
        HISTORY_NAVIGATION_OPACITY_MIN,
        HISTORY_NAVIGATION_OPACITY_MAX,
      )
      : base.historyNavigationOpacity,
  alwaysShowTimestamp:
    patch && Object.prototype.hasOwnProperty.call(patch, 'alwaysShowTimestamp')
      ? coerceBoolean((patch as any)?.alwaysShowTimestamp)
      : base.alwaysShowTimestamp,
  timestampFormat:
    patch && Object.prototype.hasOwnProperty.call(patch, 'timestampFormat')
      ? coerceTimestampFormat((patch as any)?.timestampFormat)
      : base.timestampFormat,
  maxExportMessages:
    patch && Object.prototype.hasOwnProperty.call(patch, 'maxExportMessages')
      ? coerceNumberInRange(patch.maxExportMessages, SLICE_LIMIT_DEFAULT, SLICE_LIMIT_MIN, SLICE_LIMIT_MAX)
      : base.maxExportMessages,
  maxExportConcurrency:
    patch && Object.prototype.hasOwnProperty.call(patch, 'maxExportConcurrency')
      ? coerceNumberInRange(
        patch.maxExportConcurrency,
        CONCURRENCY_DEFAULT,
        CONCURRENCY_MIN,
        CONCURRENCY_MAX,
      )
      : base.maxExportConcurrency,
  messageImageSnapshotWidth:
    patch && Object.prototype.hasOwnProperty.call(patch, 'messageImageSnapshotWidth')
      ? coerceNumberInRange(
        patch.messageImageSnapshotWidth,
        MESSAGE_IMAGE_SNAPSHOT_WIDTH_DEFAULT,
        MESSAGE_IMAGE_SNAPSHOT_WIDTH_MIN,
        MESSAGE_IMAGE_SNAPSHOT_WIDTH_MAX,
      )
      : base.messageImageSnapshotWidth,
  fontSize:
    patch && Object.prototype.hasOwnProperty.call(patch, 'fontSize')
      ? coerceNumberInRange(patch.fontSize, FONT_SIZE_DEFAULT, FONT_SIZE_MIN, FONT_SIZE_MAX)
      : base.fontSize,
  lineHeight:
    patch && Object.prototype.hasOwnProperty.call(patch, 'lineHeight')
      ? coerceFloatInRange(patch.lineHeight, LINE_HEIGHT_DEFAULT, LINE_HEIGHT_MIN, LINE_HEIGHT_MAX)
      : base.lineHeight,
  letterSpacing:
    patch && Object.prototype.hasOwnProperty.call(patch, 'letterSpacing')
      ? coerceFloatInRange(
        patch.letterSpacing,
        LETTER_SPACING_DEFAULT,
        LETTER_SPACING_MIN,
        LETTER_SPACING_MAX,
      )
      : base.letterSpacing,
  globalFontFamily:
    patch && Object.prototype.hasOwnProperty.call(patch, 'globalFontFamily')
      ? sanitizeFontFamilyName((patch as any).globalFontFamily)
      : base.globalFontFamily,
  globalFontSourceType:
    patch && Object.prototype.hasOwnProperty.call(patch, 'globalFontSourceType')
      ? coerceFontSourceType((patch as any).globalFontSourceType)
      : base.globalFontSourceType,
  globalFontAssetId:
    patch && Object.prototype.hasOwnProperty.call(patch, 'globalFontAssetId')
      ? normalizeFontAssetId((patch as any).globalFontAssetId)
      : base.globalFontAssetId,
  fontEnhancedCoverageEnabled:
    patch && Object.prototype.hasOwnProperty.call(patch, 'fontEnhancedCoverageEnabled')
      ? coerceBoolean((patch as any).fontEnhancedCoverageEnabled)
      : base.fontEnhancedCoverageEnabled,
  bubbleGap:
    patch && Object.prototype.hasOwnProperty.call(patch, 'bubbleGap')
      ? coerceNumberInRange(patch.bubbleGap, BUBBLE_GAP_DEFAULT, BUBBLE_GAP_MIN, BUBBLE_GAP_MAX)
      : base.bubbleGap,
  compactBubbleGap:
    patch && Object.prototype.hasOwnProperty.call(patch, 'compactBubbleGap')
      ? coerceNumberInRange(patch.compactBubbleGap, COMPACT_BUBBLE_GAP_DEFAULT, COMPACT_BUBBLE_GAP_MIN, COMPACT_BUBBLE_GAP_MAX)
      : base.compactBubbleGap,
  localizedBubbleVisualOffset:
    patch && Object.prototype.hasOwnProperty.call(patch, 'localizedBubbleVisualOffset')
      ? coerceFloatInRange(
        (patch as any).localizedBubbleVisualOffset,
        LOCALIZED_BUBBLE_VISUAL_OFFSET_DEFAULT,
        LOCALIZED_BUBBLE_VISUAL_OFFSET_MIN,
        LOCALIZED_BUBBLE_VISUAL_OFFSET_MAX,
      )
      : base.localizedBubbleVisualOffset,
  localizedAvatarSideOffset:
    patch && Object.prototype.hasOwnProperty.call(patch, 'localizedAvatarSideOffset')
      ? coerceFloatInRange(
        (patch as any).localizedAvatarSideOffset,
        LOCALIZED_AVATAR_SIDE_OFFSET_DEFAULT,
        LOCALIZED_AVATAR_SIDE_OFFSET_MIN,
        LOCALIZED_AVATAR_SIDE_OFFSET_MAX,
      )
      : base.localizedAvatarSideOffset,
  paragraphSpacing:
    patch && Object.prototype.hasOwnProperty.call(patch, 'paragraphSpacing')
      ? coerceNumberInRange(
        patch.paragraphSpacing,
        PARAGRAPH_SPACING_DEFAULT,
        PARAGRAPH_SPACING_MIN,
        PARAGRAPH_SPACING_MAX,
      )
      : base.paragraphSpacing,
  messagePaddingX:
    patch && Object.prototype.hasOwnProperty.call(patch, 'messagePaddingX')
      ? coerceNumberInRange(
        patch.messagePaddingX,
        MESSAGE_PADDING_X_DEFAULT,
        MESSAGE_PADDING_X_MIN,
        MESSAGE_PADDING_X_MAX,
      )
      : base.messagePaddingX,
  messagePaddingY:
    patch && Object.prototype.hasOwnProperty.call(patch, 'messagePaddingY')
      ? coerceNumberInRange(
        patch.messagePaddingY,
        MESSAGE_PADDING_Y_DEFAULT,
        MESSAGE_PADDING_Y_MIN,
        MESSAGE_PADDING_Y_MAX,
      )
      : base.messagePaddingY,
  sendShortcut:
    patch && Object.prototype.hasOwnProperty.call(patch, 'sendShortcut')
      ? coerceSendShortcut((patch as any).sendShortcut)
      : base.sendShortcut,
  mobileSendShortcutEnabled:
    patch && Object.prototype.hasOwnProperty.call(patch, 'mobileSendShortcutEnabled')
      ? patch.mobileSendShortcutEnabled === true
      : base.mobileSendShortcutEnabled,
  autoCorrectPunctuation:
    patch && Object.prototype.hasOwnProperty.call(patch, 'autoCorrectPunctuation')
      ? coerceBoolean((patch as any).autoCorrectPunctuation)
      : base.autoCorrectPunctuation,
  autoOocOnParenStart:
    patch && Object.prototype.hasOwnProperty.call(patch, 'autoOocOnParenStart')
      ? coerceBoolean((patch as any).autoOocOnParenStart)
      : base.autoOocOnParenStart,
  autoOocRoleOnParenStart:
    patch && Object.prototype.hasOwnProperty.call(patch, 'autoOocRoleOnParenStart')
      ? coerceBoolean((patch as any).autoOocRoleOnParenStart)
      : base.autoOocRoleOnParenStart,
  inputToolbarImageEditorEnabled:
    patch && Object.prototype.hasOwnProperty.call(patch, 'inputToolbarImageEditorEnabled')
      ? coerceBoolean(patch.inputToolbarImageEditorEnabled ?? true)
      : base.inputToolbarImageEditorEnabled,
  mobileMinimalInputEnabled:
    patch && Object.prototype.hasOwnProperty.call(patch, 'mobileMinimalInputEnabled')
      ? coerceBoolean((patch as any).mobileMinimalInputEnabled ?? false)
      : base.mobileMinimalInputEnabled,
  mobileSwipeToReplyEnabled:
    patch && Object.prototype.hasOwnProperty.call(patch, 'mobileSwipeToReplyEnabled')
      ? coerceBoolean(patch.mobileSwipeToReplyEnabled)
      : base.mobileSwipeToReplyEnabled,
  mobileTheaterHideWhileTyping:
    patch && Object.prototype.hasOwnProperty.call(patch, 'mobileTheaterHideWhileTyping')
      ? coerceBoolean((patch as any).mobileTheaterHideWhileTyping ?? false)
      : base.mobileTheaterHideWhileTyping,
  mobileTheaterPipEnabled:
    patch && Object.prototype.hasOwnProperty.call(patch, 'mobileTheaterPipEnabled')
      ? coerceBoolean((patch as any).mobileTheaterPipEnabled ?? false)
      : base.mobileTheaterPipEnabled,
  channelAggregateBadgeEnabled:
    patch && Object.prototype.hasOwnProperty.call(patch, 'channelAggregateBadgeEnabled')
      ? coerceBoolean((patch as any).channelAggregateBadgeEnabled ?? true)
      : base.channelAggregateBadgeEnabled,
  enableIcToggleHotkey:
    patch && Object.prototype.hasOwnProperty.call(patch, 'enableIcToggleHotkey')
      ? coerceBoolean((patch as any).enableIcToggleHotkey)
      : base.enableIcToggleHotkey,
  favoriteChannelBarEnabled:
    patch && Object.prototype.hasOwnProperty.call(patch, 'favoriteChannelBarEnabled')
      ? coerceBoolean(patch.favoriteChannelBarEnabled)
      : base.favoriteChannelBarEnabled,
  favoriteChannelIdsByWorld:
    patch && Object.prototype.hasOwnProperty.call(patch, 'favoriteChannelIdsByWorld')
      ? normalizeFavoriteMap((patch as any).favoriteChannelIdsByWorld)
      : { ...base.favoriteChannelIdsByWorld },
  favoriteChannelHotkeysByWorld:
    patch && Object.prototype.hasOwnProperty.call(patch, 'favoriteChannelHotkeysByWorld')
      ? normalizeFavoriteHotkeyMap((patch as any).favoriteChannelHotkeysByWorld)
      : cloneDeepHotkeys(base.favoriteChannelHotkeysByWorld),
  worldKeywordHighlightEnabled:
    patch && Object.prototype.hasOwnProperty.call(patch, 'worldKeywordHighlightEnabled')
      ? coerceBoolean((patch as any).worldKeywordHighlightEnabled)
      : base.worldKeywordHighlightEnabled,
  worldKeywordUnderlineOnly:
    patch && Object.prototype.hasOwnProperty.call(patch, 'worldKeywordUnderlineOnly')
      ? coerceBoolean((patch as any).worldKeywordUnderlineOnly)
      : base.worldKeywordUnderlineOnly,
  worldKeywordTooltipEnabled:
    patch && Object.prototype.hasOwnProperty.call(patch, 'worldKeywordTooltipEnabled')
      ? coerceBoolean((patch as any).worldKeywordTooltipEnabled)
      : base.worldKeywordTooltipEnabled,
  worldKeywordTooltipHoverEnabled:
    patch && Object.prototype.hasOwnProperty.call(patch, 'worldKeywordTooltipHoverEnabled')
      ? coerceBoolean((patch as any).worldKeywordTooltipHoverEnabled)
      : base.worldKeywordTooltipHoverEnabled,
  worldKeywordTooltipClickEnabled:
    patch && Object.prototype.hasOwnProperty.call(patch, 'worldKeywordTooltipClickEnabled')
      ? coerceBoolean((patch as any).worldKeywordTooltipClickEnabled)
      : base.worldKeywordTooltipClickEnabled,
  worldKeywordDeduplicateEnabled:
    patch && Object.prototype.hasOwnProperty.call(patch, 'worldKeywordDeduplicateEnabled')
      ? coerceBoolean((patch as any).worldKeywordDeduplicateEnabled)
      : base.worldKeywordDeduplicateEnabled,
  worldKeywordTooltipTextIndent:
    patch && Object.prototype.hasOwnProperty.call(patch, 'worldKeywordTooltipTextIndent')
      ? coerceFloatInRange(
        (patch as any).worldKeywordTooltipTextIndent,
        KEYWORD_TOOLTIP_TEXT_INDENT_DEFAULT,
        KEYWORD_TOOLTIP_TEXT_INDENT_MIN,
        KEYWORD_TOOLTIP_TEXT_INDENT_MAX,
      )
      : base.worldKeywordTooltipTextIndent,
  worldKeywordQuickInputEnabled:
    patch && Object.prototype.hasOwnProperty.call(patch, 'worldKeywordQuickInputEnabled')
      ? coerceBoolean((patch as any).worldKeywordQuickInputEnabled)
      : base.worldKeywordQuickInputEnabled,
  worldKeywordQuickInputTrigger:
    patch && Object.prototype.hasOwnProperty.call(patch, 'worldKeywordQuickInputTrigger')
      ? coerceQuickInputTrigger((patch as any).worldKeywordQuickInputTrigger)
      : base.worldKeywordQuickInputTrigger,
  identityQuickSwitchTrigger:
    patch && Object.prototype.hasOwnProperty.call(patch, 'identityQuickSwitchTrigger')
      ? coerceQuickInputTrigger((patch as any).identityQuickSwitchTrigger)
      : base.identityQuickSwitchTrigger,
  identityVariantQuickSwitchTrigger:
    patch && Object.prototype.hasOwnProperty.call(patch, 'identityVariantQuickSwitchTrigger')
      ? coerceQuickInputTrigger((patch as any).identityVariantQuickSwitchTrigger || '=')
      : base.identityVariantQuickSwitchTrigger,
  identityQuickBarEnabled:
    patch && Object.prototype.hasOwnProperty.call(patch, 'identityQuickBarEnabled')
      ? coerceBoolean((patch as any).identityQuickBarEnabled)
      : base.identityQuickBarEnabled,
  identityQuickBarLimit:
    patch && Object.prototype.hasOwnProperty.call(patch, 'identityQuickBarLimit')
      ? coerceNumberInRange(
        (patch as any).identityQuickBarLimit,
        IDENTITY_QUICK_BAR_LIMIT_DEFAULT,
        IDENTITY_QUICK_BAR_LIMIT_MIN,
        IDENTITY_QUICK_BAR_LIMIT_MAX,
      )
      : base.identityQuickBarLimit,
  emojiInputHintEnabled:
    patch && Object.prototype.hasOwnProperty.call(patch, 'emojiInputHintEnabled')
      ? coerceBoolean((patch as any).emojiInputHintEnabled)
      : base.emojiInputHintEnabled,
  identityVariantInputHintEnabled:
    patch && Object.prototype.hasOwnProperty.call(patch, 'identityVariantInputHintEnabled')
      ? coerceBoolean((patch as any).identityVariantInputHintEnabled)
      : base.identityVariantInputHintEnabled,
  composerHintsPosition:
    patch && Object.prototype.hasOwnProperty.call(patch, 'composerHintsPosition')
      ? coerceComposerHintsPosition((patch as any).composerHintsPosition)
      : base.composerHintsPosition,
  composerHintsScalePercent:
    patch && Object.prototype.hasOwnProperty.call(patch, 'composerHintsScalePercent')
      ? coerceNumberInRange(
        (patch as any).composerHintsScalePercent,
        COMPOSER_HINTS_SCALE_DEFAULT,
        COMPOSER_HINTS_SCALE_MIN,
        COMPOSER_HINTS_SCALE_MAX,
      )
      : base.composerHintsScalePercent,
  interjectSwitchRule:
    patch && Object.prototype.hasOwnProperty.call(patch, 'interjectSwitchRule')
      ? coerceInterjectSwitchRule((patch as any).interjectSwitchRule)
      : base.interjectSwitchRule,
  toolbarHotkeys:
    patch && Object.prototype.hasOwnProperty.call(patch, 'toolbarHotkeys')
      ? normalizeToolbarHotkeys((patch as any).toolbarHotkeys)
      : base.toolbarHotkeys,
  autoSwitchRoleOnIcOocToggle:
    patch && Object.prototype.hasOwnProperty.call(patch, 'autoSwitchRoleOnIcOocToggle')
      ? coerceBoolean((patch as any).autoSwitchRoleOnIcOocToggle)
      : base.autoSwitchRoleOnIcOocToggle,
  showDragIndicator:
    patch && Object.prototype.hasOwnProperty.call(patch, 'showDragIndicator')
      ? coerceBoolean((patch as any).showDragIndicator)
      : base.showDragIndicator,
  mobileMessageDragLongPressEnabled:
    patch && Object.prototype.hasOwnProperty.call(patch, 'mobileMessageDragLongPressEnabled')
      ? coerceBoolean((patch as any).mobileMessageDragLongPressEnabled)
      : base.mobileMessageDragLongPressEnabled,
  highlightNewlySentMessage:
    patch && Object.prototype.hasOwnProperty.call(patch, 'highlightNewlySentMessage')
      ? coerceBoolean((patch as any).highlightNewlySentMessage)
      : base.highlightNewlySentMessage,
  themeSelectionMode:
    patch && Object.prototype.hasOwnProperty.call(patch, 'themeSelectionMode')
      ? normalizeThemeSelectionMode((patch as any).themeSelectionMode)
      : base.themeSelectionMode,
  activePlatformThemeId:
    patch && Object.prototype.hasOwnProperty.call(patch, 'activePlatformThemeId')
      ? (typeof (patch as any).activePlatformThemeId === 'string'
          ? ((patch as any).activePlatformThemeId.trim() || null)
          : null)
      : base.activePlatformThemeId,
  customThemeEnabled:
    patch && Object.prototype.hasOwnProperty.call(patch, 'customThemeEnabled')
      ? coerceBoolean((patch as any).customThemeEnabled)
      : base.customThemeEnabled,
  customThemes:
    patch && Object.prototype.hasOwnProperty.call(patch, 'customThemes')
      ? normalizeCustomThemes((patch as any).customThemes)
      : base.customThemes,
  activeCustomThemeId:
    patch && Object.prototype.hasOwnProperty.call(patch, 'activeCustomThemeId')
      ? (typeof (patch as any).activeCustomThemeId === 'string' ? (patch as any).activeCustomThemeId : null)
      : base.activeCustomThemeId,
  disableContextMenu:
    patch && Object.prototype.hasOwnProperty.call(patch, 'disableContextMenu')
      ? coerceBoolean((patch as any).disableContextMenu)
      : base.disableContextMenu,
  quickGalleryLinkedEmojiSendDirectly:
    patch && Object.prototype.hasOwnProperty.call(patch, 'quickGalleryLinkedEmojiSendDirectly')
      ? coerceBoolean((patch as any).quickGalleryLinkedEmojiSendDirectly)
      : base.quickGalleryLinkedEmojiSendDirectly,
  quickGalleryPageSize:
    patch && Object.prototype.hasOwnProperty.call(patch, 'quickGalleryPageSize')
      ? normalizeQuickGalleryPageSize((patch as any).quickGalleryPageSize)
      : base.quickGalleryPageSize,
  messageSoundMode:
    patch && Object.prototype.hasOwnProperty.call(patch, 'messageSoundMode')
      ? coerceMessageSoundMode((patch as any).messageSoundMode)
      : base.messageSoundMode,
  worldMessageToastEnabled:
    patch && Object.prototype.hasOwnProperty.call(patch, 'worldMessageToastEnabled')
      ? coerceBoolean((patch as any).worldMessageToastEnabled)
      : base.worldMessageToastEnabled,
  inputAreaHeight:
    patch && Object.prototype.hasOwnProperty.call(patch, 'inputAreaHeight')
      ? normalizeInputAreaHeight((patch as any).inputAreaHeight)
      : base.inputAreaHeight,
  characterCardBadgeSettingsExpanded:
    patch && Object.prototype.hasOwnProperty.call(patch, 'characterCardBadgeSettingsExpanded')
      ? normalizeCharacterCardBadgeSettingsExpanded((patch as any).characterCardBadgeSettingsExpanded)
      : base.characterCardBadgeSettingsExpanded,
  characterCardBadgeEnabled:
    patch && Object.prototype.hasOwnProperty.call(patch, 'characterCardBadgeEnabled')
      ? coerceBoolean((patch as any).characterCardBadgeEnabled)
      : base.characterCardBadgeEnabled,
  botBadgeStyle:
    patch && Object.prototype.hasOwnProperty.call(patch, 'botBadgeStyle')
      ? coerceBotBadgeStyle((patch as any).botBadgeStyle)
      : base.botBadgeStyle,
  characterCardBadgeVisibilityScope:
    patch && Object.prototype.hasOwnProperty.call(patch, 'characterCardBadgeVisibilityScope')
      ? coerceCharacterCardBadgeVisibilityScope((patch as any).characterCardBadgeVisibilityScope)
      : base.characterCardBadgeVisibilityScope,
  characterCardBadgeAutoContrastEnabled:
    patch && Object.prototype.hasOwnProperty.call(patch, 'characterCardBadgeAutoContrastEnabled')
      ? coerceBoolean((patch as any).characterCardBadgeAutoContrastEnabled)
      : base.characterCardBadgeAutoContrastEnabled,
  characterCardAutoSyncBotNickname:
    patch && Object.prototype.hasOwnProperty.call(patch, 'characterCardAutoSyncBotNickname')
      ? coerceBoolean((patch as any).characterCardAutoSyncBotNickname)
      : base.characterCardAutoSyncBotNickname,
  onlineCharacterCardsEnabled:
    patch && Object.prototype.hasOwnProperty.call(patch, 'onlineCharacterCardsEnabled')
      ? normalizeOnlineCharacterCardsEnabled((patch as any).onlineCharacterCardsEnabled)
      : base.onlineCharacterCardsEnabled,
  characterCardSnapshotUploadEnabled:
    patch && Object.prototype.hasOwnProperty.call(patch, 'characterCardSnapshotUploadEnabled')
      ? coerceBoolean((patch as any).characterCardSnapshotUploadEnabled)
      : base.characterCardSnapshotUploadEnabled,
  characterCardBadgeTemplateByWorld:
    patch && Object.prototype.hasOwnProperty.call(patch, 'characterCardBadgeTemplateByWorld')
      ? (isPlainObject((patch as any).characterCardBadgeTemplateByWorld)
          ? (patch as any).characterCardBadgeTemplateByWorld
          : {})
      : { ...base.characterCardBadgeTemplateByWorld },
  identityRemarkAutoContrastEnabled:
    patch && Object.prototype.hasOwnProperty.call(patch, 'identityRemarkAutoContrastEnabled')
      ? coerceBoolean((patch as any).identityRemarkAutoContrastEnabled)
      : base.identityRemarkAutoContrastEnabled,
  showOwnIdentityRemark:
    patch && Object.prototype.hasOwnProperty.call(patch, 'showOwnIdentityRemark')
      ? coerceBoolean((patch as any).showOwnIdentityRemark)
      : base.showOwnIdentityRemark,
  showOthersIdentityRemark:
    patch && Object.prototype.hasOwnProperty.call(patch, 'showOthersIdentityRemark')
      ? coerceBoolean((patch as any).showOthersIdentityRemark)
      : base.showOthersIdentityRemark,
  dice3dEnabled:
    patch && Object.prototype.hasOwnProperty.call(patch, 'dice3dEnabled')
      ? coerceBoolean((patch as any).dice3dEnabled)
      : base.dice3dEnabled,
})

export const useDisplayStore = defineStore('display', {
  state: () => ({
    settings: loadSettings(),
    platformThemes: [] as PlatformTheme[],
    defaultPlatformThemeId: '',
    defaultPlatformDayThemeId: '',
    defaultPlatformNightThemeId: '',
    customThemePreviewEnabled: false,
    customThemePreviewColors: {} as CustomThemeColors,
  }),
  getters: {
    layout: (state) => state.settings.layout,
    palette: (state) => state.settings.palette,
    showAvatar: (state) => state.settings.showAvatar,
    favoriteBarEnabled: (state) => state.settings.favoriteChannelBarEnabled,
  },
  actions: {
    getCurrentWorldKey(worldId?: string) {
      const chat = useChatStore();
      const key = worldId || chat.currentWorldId || WORLD_FALLBACK_KEY;
      return key;
    },
    getFavoriteChannelIds(worldId?: string) {
      const key = this.getCurrentWorldKey(worldId);
      return this.settings.favoriteChannelIdsByWorld[key] || [];
    },
    getFavoriteHotkeyMap(worldId?: string) {
      const key = this.getCurrentWorldKey(worldId);
      return this.settings.favoriteChannelHotkeysByWorld[key] || {};
    },
    getFavoriteHotkey(channelId: string, worldId?: string) {
      const map = this.getFavoriteHotkeyMap(worldId);
      return map[channelId];
    },
    setFavoriteHotkey(
      channelId: string,
      hotkey: FavoriteHotkey | null | undefined,
      worldId?: string,
    ): { success: boolean; reason?: 'conflict' | 'invalid'; conflictChannelId?: string } {
      const id = typeof channelId === 'string' ? channelId.trim() : '';
      if (!id) {
        return { success: false, reason: 'invalid' };
      }
      const key = this.getCurrentWorldKey(worldId);
      const normalized = hotkey ? normalizeFavoriteHotkeyEntry(hotkey) : null;
      if (hotkey && !normalized) {
        return { success: false, reason: 'invalid' };
      }
      const existingWorld = this.settings.favoriteChannelHotkeysByWorld[key] || {};
      if (normalized) {
        const conflict = Object.entries(existingWorld).find(
          ([otherId, entry]) => otherId !== id && entry.combo === normalized.combo,
        );
        if (conflict) {
          return { success: false, reason: 'conflict', conflictChannelId: conflict[0] };
        }
      }
      const nextWorld: Record<string, FavoriteHotkey> = { ...existingWorld };
      if (normalized) {
        nextWorld[id] = normalized;
      } else {
        delete nextWorld[id];
      }
      if (Object.keys(nextWorld).length === 0) {
        const { [key]: _removed, ...rest } = this.settings.favoriteChannelHotkeysByWorld;
        this.settings.favoriteChannelHotkeysByWorld = rest;
      } else {
        this.settings.favoriteChannelHotkeysByWorld = {
          ...this.settings.favoriteChannelHotkeysByWorld,
          [key]: nextWorld,
        };
      }
      this.persist();
      return { success: true };
    },
    clearFavoriteHotkey(channelId: string, worldId?: string) {
      this.setFavoriteHotkey(channelId, null, worldId);
    },
    setFavoriteChannelIds(ids: string[], worldId?: string) {
      const key = this.getCurrentWorldKey(worldId);
      const normalized = normalizeFavoriteIds(ids).slice(0, FAVORITE_CHANNEL_LIMIT);
      const current = this.settings.favoriteChannelIdsByWorld[key] || [];
      if (normalized.length === current.length && normalized.every((id, index) => id === current[index])) {
        return;
      }
      this.settings.favoriteChannelIdsByWorld = {
        ...this.settings.favoriteChannelIdsByWorld,
        [key]: normalized,
      };
      this.persist();
    },
    addFavoriteChannel(channelId: string, worldId?: string) {
      const id = typeof channelId === 'string' ? channelId.trim() : '';
      if (!id) return;
      const key = this.getCurrentWorldKey(worldId);
      const current = this.settings.favoriteChannelIdsByWorld[key] || [];
      if (current.includes(id) || current.length >= FAVORITE_CHANNEL_LIMIT) return;
      this.settings.favoriteChannelIdsByWorld = {
        ...this.settings.favoriteChannelIdsByWorld,
        [key]: [...current, id],
      };
      this.persist();
    },
    removeFavoriteChannel(channelId: string, worldId?: string) {
      const id = typeof channelId === 'string' ? channelId.trim() : '';
      if (!id) return;
      const key = this.getCurrentWorldKey(worldId);
      const current = this.settings.favoriteChannelIdsByWorld[key] || [];
      const next = current.filter(existing => existing !== id);
      this.settings.favoriteChannelIdsByWorld = {
        ...this.settings.favoriteChannelIdsByWorld,
        [key]: next,
      };
      this.clearFavoriteHotkey(id, worldId);
      this.persist();
    },
    reorderFavoriteChannels(nextOrder: string[], worldId?: string) {
      this.setFavoriteChannelIds(nextOrder, worldId);
    },
    pruneFavoriteHotkeys(allowedIds: string[], worldId?: string) {
      const key = this.getCurrentWorldKey(worldId);
      const current = this.settings.favoriteChannelHotkeysByWorld[key];
      if (!current) return;
      const allowed = new Set(allowedIds);
      const nextEntries = Object.entries(current).filter(([channelId]) => allowed.has(channelId));
      if (nextEntries.length === Object.keys(current).length) {
        return;
      }
      if (nextEntries.length === 0) {
        const { [key]: _removed, ...rest } = this.settings.favoriteChannelHotkeysByWorld;
        this.settings.favoriteChannelHotkeysByWorld = rest;
      } else {
        this.settings.favoriteChannelHotkeysByWorld = {
          ...this.settings.favoriteChannelHotkeysByWorld,
          [key]: Object.fromEntries(nextEntries),
        };
      }
      this.persist();
    },
    syncFavoritesWithChannels(availableIds: string[], worldId?: string) {
      const key = this.getCurrentWorldKey(worldId);
      const current = this.settings.favoriteChannelIdsByWorld[key] || [];
      if (!current.length) return;
      if (!Array.isArray(availableIds) || !availableIds.length) {
        this.settings.favoriteChannelIdsByWorld = {
          ...this.settings.favoriteChannelIdsByWorld,
          [key]: current,
        };
        return;
      }
      const availableSet = new Set(availableIds);
      const filtered = current.filter(id => availableSet.has(id));
      if (filtered.length === current.length) return;
      this.settings.favoriteChannelIdsByWorld = {
        ...this.settings.favoriteChannelIdsByWorld,
        [key]: filtered,
      };
      this.pruneFavoriteHotkeys(filtered, worldId);
      this.persist();
    },
    setGlobalFont(payload: { family: string; sourceType: FontSourceType; assetId?: string | null }) {
      const normalizedFamily = sanitizeFontFamilyName(payload.family)
      let normalizedSourceType = coerceFontSourceType(payload.sourceType)
      let normalizedAssetId = normalizeFontAssetId(payload.assetId)

      if (normalizedSourceType === 'upload' || normalizedSourceType === 'url' || normalizedSourceType === 'platform') {
        if (!normalizedAssetId) {
          normalizedSourceType = normalizedFamily ? 'manual' : 'default'
        }
      } else {
        normalizedAssetId = null
      }
      if (!normalizedFamily && normalizedSourceType !== 'default') {
        normalizedSourceType = 'default'
      }

      this.settings.globalFontFamily = normalizedFamily
      this.settings.globalFontSourceType = normalizedSourceType
      this.settings.globalFontAssetId = normalizedAssetId
      this.persist()
      this.applyTheme()
    },
    async restoreGlobalFontAsset() {
      const sourceType = this.settings.globalFontSourceType
      if (sourceType !== 'upload' && sourceType !== 'url' && sourceType !== 'platform') return
      const assetId = normalizeFontAssetId(this.settings.globalFontAssetId)
      if (!assetId) return
      try {
        if (sourceType === 'platform') {
          const family = await ensurePlatformFontLoaded(assetId, this.settings.globalFontFamily)
          const normalizedFamily = sanitizeFontFamilyName(family)
          if (normalizedFamily && normalizedFamily !== this.settings.globalFontFamily) {
            this.settings.globalFontFamily = normalizedFamily
            this.persist()
          }
          this.applyTheme()
          return
        }
        const restored = await restoreCachedFontById(assetId)
        if (!restored) {
          this.settings.globalFontAssetId = null
          this.settings.globalFontSourceType = this.settings.globalFontFamily ? 'manual' : 'default'
          this.persist()
          this.applyTheme()
          return
        }
        const normalizedFamily = sanitizeFontFamilyName(restored.family)
        if (normalizedFamily && normalizedFamily !== this.settings.globalFontFamily) {
          this.settings.globalFontFamily = normalizedFamily
          this.persist()
        }
        this.applyTheme()
      } catch (error) {
        console.warn('恢复字体资源失败，继续使用当前字体设置', error)
      }
    },
    syncSystemTheme() {
      if (!this.settings.followSystemTheme || typeof window === 'undefined') return
      const query = systemThemeMediaQuery || window.matchMedia('(prefers-color-scheme: dark)')
      const palette: DisplayPalette = query.matches ? 'night' : 'day'
      if (this.settings.palette !== palette) {
        this.settings.palette = palette
        this.syncLegacyThemeSelectionFields()
        this.persist()
      }
      this.applyTheme()
    },
    bindSystemThemeSync() {
      if (typeof window === 'undefined' || systemThemeSyncBound) return
      systemThemeSyncBound = true
      systemThemeMediaQuery = window.matchMedia('(prefers-color-scheme: dark)')
      systemThemeMediaQuery.addEventListener('change', () => this.syncSystemTheme())
      this.syncSystemTheme()
    },
    updateSettings(patch: Partial<DisplaySettings>) {
      this.settings = normalizeWith(this.settings, patch)
      this.syncLegacyThemeSelectionFields()
      this.persist()
      if (this.settings.followSystemTheme) {
        this.syncSystemTheme()
        return
      }
      this.applyTheme()
    },
    bindStorageSync() {
      if (typeof window === 'undefined' || storageSyncBound) return
      storageSyncBound = true
      window.addEventListener('storage', (event) => {
        if (event.storageArea !== window.localStorage) return
        if (event.key !== STORAGE_KEY) return
        const nextSettings = resolveStoredSettings(event.newValue)
        const currentSnapshot = JSON.stringify(this.settings)
        const nextSnapshot = JSON.stringify(nextSettings)
        if (currentSnapshot === nextSnapshot) return
        this.settings = nextSettings
        if (this.settings.followSystemTheme) {
          this.syncSystemTheme()
        } else {
          this.applyTheme()
        }
        void this.restoreGlobalFontAsset().catch((error) => {
          console.warn('同步外部常规设置字体资源失败，继续使用当前字体设置', error)
        })
      })
    },
    async replaceSettings(snapshot: Partial<DisplaySettings>, options?: { restoreFontAsset?: boolean }) {
      this.settings = normalizeWith(defaultSettings(), snapshot)
      if (!hasPaletteThemeBindings(snapshot)) {
        // 旧版导出的配置没有日夜主题绑定，按旧字段推导
        Object.assign(this.settings, migrateLegacyPaletteThemeBindings(this.settings))
      }
      this.syncLegacyThemeSelectionFields()
      this.persist()
      if (this.settings.followSystemTheme) {
        this.syncSystemTheme()
      } else {
        this.applyTheme()
      }
      if (options?.restoreFontAsset) {
        await this.restoreGlobalFontAsset()
      }
    },
    reset() {
      this.settings = defaultSettings()
      this.persist()
      this.applyTheme()
    },
    setFavoriteBarEnabled(enabled: boolean) {
      const normalized = !!enabled
      if (this.settings.favoriteChannelBarEnabled === normalized) return
      this.settings.favoriteChannelBarEnabled = normalized
      this.persist()
    },
    persist() {
      if (typeof window === 'undefined') return
      try {
        window.localStorage.setItem(STORAGE_KEY, JSON.stringify(this.settings))
      } catch (error) {
        console.warn('常规设置设置写入失败', error)
      }
    },
    syncPlatformThemeManagement(payload?: {
      platformThemes?: PlatformTheme[]
      defaultPlatformThemeId?: string | null
      defaultPlatformDayThemeId?: string | null
      defaultPlatformNightThemeId?: string | null
    } | null) {
      const normalizedThemes = normalizePlatformThemes(payload?.platformThemes)
      const pickExistingId = (value?: string | null) => {
        const id = typeof value === 'string' ? value.trim() : ''
        return normalizedThemes.some((item) => item.id === id) ? id : ''
      }
      this.platformThemes = normalizedThemes
      this.defaultPlatformThemeId = pickExistingId(payload?.defaultPlatformThemeId)
      this.defaultPlatformDayThemeId = pickExistingId(payload?.defaultPlatformDayThemeId)
      this.defaultPlatformNightThemeId = pickExistingId(payload?.defaultPlatformNightThemeId)

      if (
        this.settings.themeSelectionMode === 'platform'
        && this.settings.activePlatformThemeId
        && !this.platformThemes.some((item) => item.id === this.settings.activePlatformThemeId)
      ) {
        this.settings.themeSelectionMode = 'inherit'
        this.settings.activePlatformThemeId = null
        this.persist()
      }
      let bindingsChanged = false
      for (const key of ['dayThemeBinding', 'nightThemeBinding'] as const) {
        const binding = this.settings[key]
        if (binding.source === 'platform' && !this.platformThemes.some((item) => item.id === binding.themeId)) {
          this.settings[key] = { source: 'inherit', themeId: null }
          bindingsChanged = true
        }
      }
      if (bindingsChanged) {
        this.syncLegacyThemeSelectionFields()
        this.persist()
      }

      this.applyTheme()
    },
    getPaletteThemeBinding(palette: DisplayPalette, target?: DisplaySettings): PaletteThemeBinding {
      const source = target || this.settings
      return palette === 'day' ? source.dayThemeBinding : source.nightThemeBinding
    },
    getPaletteDefaultPlatformTheme(palette: DisplayPalette): PlatformTheme | null {
      const id = resolvePaletteDefaultPlatformThemeId({
        palette,
        platformThemes: this.platformThemes,
        defaultPlatformThemeId: this.defaultPlatformThemeId,
        defaultPlatformDayThemeId: this.defaultPlatformDayThemeId,
        defaultPlatformNightThemeId: this.defaultPlatformNightThemeId,
      })
      return id ? this.platformThemes.find((item) => item.id === id) || null : null
    },
    getResolvedThemeSelection(target?: DisplaySettings, palette?: DisplayPalette) {
      const source = target || this.settings
      const resolvedPalette = palette || source.palette
      return resolvePaletteThemeSelection({
        binding: this.getPaletteThemeBinding(resolvedPalette, source),
        palette: resolvedPalette,
        platformThemes: this.platformThemes,
        defaultPlatformThemeId: this.defaultPlatformThemeId,
        defaultPlatformDayThemeId: this.defaultPlatformDayThemeId,
        defaultPlatformNightThemeId: this.defaultPlatformNightThemeId,
        personalThemes: source.customThemes,
      })
    },
    applyTheme(target?: DisplaySettings) {
      if (typeof document === 'undefined') return
      const effective = target || this.settings
      const root = document.documentElement
      root.dataset.displayPalette = effective.palette
      root.dataset.displayLayout = effective.layout
      const setVar = (name: string, value: string) => {
        root.style.setProperty(name, value)
      }
      const removeVar = (name: string) => {
        root.style.removeProperty(name)
      }
      setVar('--chat-font-size', `${effective.fontSize / 16}rem`)
      setVar('--chat-line-height', `${effective.lineHeight}`)
      setVar('--chat-letter-spacing', `${effective.letterSpacing}px`)
      setVar('--chat-bubble-gap', `${effective.bubbleGap}px`)
      setVar('--chat-compact-gap', `${effective.compactBubbleGap}px`)
      setVar('--chat-localized-bubble-offset', `${effective.localizedBubbleVisualOffset}px`)
      setVar('--chat-localized-avatar-side-offset', `${effective.localizedAvatarSideOffset}px`)
      setVar('--chat-paragraph-spacing', `${effective.paragraphSpacing}px`)
      setVar('--chat-message-padding-x', `${effective.messagePaddingX}px`)
      setVar('--chat-message-padding-y', `${effective.messagePaddingY}px`)
      setVar('--sc-font-family', buildGlobalFontFamilyStack(effective.globalFontFamily))
      setVar('--n-font-family', buildGlobalFontFamilyStack(effective.globalFontFamily))
      setVar('--sc-code-font', DEFAULT_MONO_FONT_STACK)
      if (effective.fontEnhancedCoverageEnabled) {
        root.dataset.fontCoverage = 'enhanced'
      } else {
        delete root.dataset.fontCoverage
      }

      // Apply avatar style
      setVar('--chat-avatar-size', `${effective.avatarSize}px`)
      // Calculate border-radius: use percentage for values > 25 (approaching circle)
      const radiusValue = effective.avatarBorderRadius >= 50
        ? '50%'
        : `${effective.avatarBorderRadius}%`
      setVar('--chat-avatar-radius', radiusValue)

      // Apply custom theme colors
      const customColorVars = [
        '--sc-bg-surface', '--sc-bg-elevated', '--sc-bg-input', '--sc-bg-header',
        '--sc-text-primary', '--sc-text-secondary',
        '--chat-text-primary', '--chat-text-secondary',
        '--custom-chat-ic-bg', '--custom-chat-ooc-bg', '--custom-chat-stage-bg', '--custom-chat-preview-bg', '--custom-chat-preview-dot',
        '--sc-border-mute', '--sc-border-strong',
        '--primary-color', '--primary-color-hover', '--sc-action-ribbon-hover-text',
        '--custom-keyword-bg', '--custom-keyword-border',
        '--chat-inline-code-bg', '--chat-inline-code-fg', '--chat-inline-code-border'
      ]
      // Clear previous custom colors first
      customColorVars.forEach(v => removeVar(v))

      const activeThemeColors = this.getResolvedThemeSelection(effective).theme?.colors || null
      const previewColors = this.customThemePreviewEnabled ? this.customThemePreviewColors : null
      const sourceColors = previewColors || activeThemeColors

      if (sourceColors) {
        const c = sourceColors
        if (c.bgSurface) setVar('--sc-bg-surface', c.bgSurface)
        if (c.bgElevated) setVar('--sc-bg-elevated', c.bgElevated)
        if (c.bgInput) setVar('--sc-bg-input', c.bgInput)
        if (c.bgHeader) setVar('--sc-bg-header', c.bgHeader)
        if (c.textPrimary) {
          setVar('--sc-text-primary', c.textPrimary)
          // Also set --chat-text-primary for chat message content area
          setVar('--chat-text-primary', c.textPrimary)
        }
        if (c.textSecondary) {
          setVar('--sc-text-secondary', c.textSecondary)
          // Also set --chat-text-secondary for chat message content area
          setVar('--chat-text-secondary', c.textSecondary)
        }
        // Use --custom-* prefix for chat colors so they can override scoped class variables
        if (c.chatIcBg) setVar('--custom-chat-ic-bg', c.chatIcBg)
        if (c.chatOocBg) setVar('--custom-chat-ooc-bg', c.chatOocBg)
        const stageBg = c.chatStageBg || c.chatIcBg
        if (stageBg) setVar('--custom-chat-stage-bg', stageBg)
        if (c.chatPreviewBg) setVar('--custom-chat-preview-bg', c.chatPreviewBg)
        if (c.chatPreviewDot) setVar('--custom-chat-preview-dot', c.chatPreviewDot)
        if (c.borderMute) setVar('--sc-border-mute', c.borderMute)
        if (c.borderStrong) setVar('--sc-border-strong', c.borderStrong)
        if (c.primaryColor) setVar('--primary-color', c.primaryColor)
        if (c.primaryColorHover) setVar('--primary-color-hover', c.primaryColorHover)
        if (c.actionRibbonHoverText) setVar('--sc-action-ribbon-hover-text', c.actionRibbonHoverText)
        // Keyword highlight colors
        if (c.keywordBg) setVar('--custom-keyword-bg', c.keywordBg)
        if (c.keywordBorder) setVar('--custom-keyword-border', c.keywordBorder)
        if (c.inlineCodeBg) setVar('--chat-inline-code-bg', c.inlineCodeBg)
        if (c.inlineCodeFg) setVar('--chat-inline-code-fg', c.inlineCodeFg)
        if (c.inlineCodeBorder) setVar('--chat-inline-code-border', c.inlineCodeBorder)
        // Mark custom theme active for CSS selectors
        root.dataset.customTheme = 'true'
      } else {
        delete root.dataset.customTheme
      }
    },
    startCustomThemePreview(colors?: CustomThemeColors) {
      this.customThemePreviewEnabled = true
      this.customThemePreviewColors = { ...(colors || {}) }
      if (typeof this.applyTheme === 'function') {
        this.applyTheme()
      }
    },
    updateCustomThemePreview(colors?: CustomThemeColors) {
      if (!this.customThemePreviewEnabled) return
      this.customThemePreviewColors = { ...(colors || {}) }
      if (typeof this.applyTheme === 'function') {
        this.applyTheme()
      }
    },
    stopCustomThemePreview() {
      if (!this.customThemePreviewEnabled && Object.keys(this.customThemePreviewColors).length === 0) return
      this.customThemePreviewEnabled = false
      this.customThemePreviewColors = {}
      if (typeof this.applyTheme === 'function') {
        this.applyTheme()
      }
    },
    // Custom theme management
    setPaletteThemeBinding(palette: DisplayPalette, binding: PaletteThemeBinding) {
      const normalized = normalizePaletteThemeBinding(binding)
      if (palette === 'day') {
        this.settings.dayThemeBinding = normalized
      } else {
        this.settings.nightThemeBinding = normalized
      }
      this.syncLegacyThemeSelectionFields()
      this.persist()
      this.applyTheme()
    },
    resetPaletteThemeBindings() {
      this.settings.dayThemeBinding = { source: 'inherit', themeId: null }
      this.settings.nightThemeBinding = { source: 'inherit', themeId: null }
      this.syncLegacyThemeSelectionFields()
      this.persist()
      this.applyTheme()
    },
    // 将日夜绑定回写到旧版字段，便于回退到旧版本时保持相近的主题
    syncLegacyThemeSelectionFields() {
      const toLegacySystemBinding = (binding: PaletteThemeBinding): SystemThemeBinding => (
        binding.source === 'platform' || binding.source === 'personal'
          ? { source: binding.source, themeId: binding.themeId }
          : { source: 'base', themeId: null }
      )
      this.settings.systemDayTheme = toLegacySystemBinding(this.settings.dayThemeBinding)
      this.settings.systemNightTheme = toLegacySystemBinding(this.settings.nightThemeBinding)
      const current = this.getPaletteThemeBinding(this.settings.palette)
      this.settings.themeSelectionMode = current.source
      this.settings.activePlatformThemeId = current.source === 'platform' ? current.themeId : null
      if (current.source === 'personal') {
        this.settings.activeCustomThemeId = current.themeId
        this.settings.customThemeEnabled = true
      } else if (current.source === 'none') {
        this.settings.customThemeEnabled = false
      }
    },
    saveCustomTheme(theme: CustomTheme) {
      const normalized = normalizeCustomTheme(theme)
      if (!normalized) return
      const existingIndex = this.settings.customThemes.findIndex(t => t.id === normalized.id)
      if (existingIndex >= 0) {
        normalized.updatedAt = Date.now()
        this.settings.customThemes = [
          ...this.settings.customThemes.slice(0, existingIndex),
          normalized,
          ...this.settings.customThemes.slice(existingIndex + 1),
        ]
      } else {
        normalized.createdAt = Date.now()
        normalized.updatedAt = Date.now()
        this.settings.customThemes = [...this.settings.customThemes, normalized]
      }
      this.settings.customThemeEnabled = true
      this.persist()
      this.applyTheme()
    },
    deleteCustomTheme(id: string) {
      const index = this.settings.customThemes.findIndex(t => t.id === id)
      if (index < 0) return
      this.settings.customThemes = [
        ...this.settings.customThemes.slice(0, index),
        ...this.settings.customThemes.slice(index + 1),
      ]
      if (this.settings.activeCustomThemeId === id) {
        this.settings.activeCustomThemeId = this.settings.customThemes[0]?.id || null
      }
      for (const key of ['dayThemeBinding', 'nightThemeBinding'] as const) {
        const binding = this.settings[key]
        if (binding.source === 'personal' && binding.themeId === id) {
          this.settings[key] = { source: 'inherit', themeId: null }
        }
      }
      this.syncLegacyThemeSelectionFields()
      this.persist()
      this.applyTheme()
    },
  },
})
