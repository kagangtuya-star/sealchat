<script setup lang="ts">
import { cloneDeep } from 'lodash-es'
import { computed, onMounted, ref } from 'vue'
import { Photo as ImageIcon, X } from '@vicons/tabler'
import { NIcon, useMessage } from 'naive-ui'
import type { Dice3DStylePreset, LoginBackgroundConfig, ServerConfig, ThemeManagementConfig, UITextReplaceConfig, UITextReplaceRule } from '@/types'
import { resolveAttachmentUrl } from '@/composables/useAttachmentResolver'
import { useImageCompressor } from '@/composables/useImageCompressor'
import { useLoginGlass } from '@/composables/useLoginGlass'
import type { CustomThemeColors, PlatformTheme } from '@/services/theme/themeTypes'
import AdminPlatformFontManager from './components/AdminPlatformFontManager.vue'
import { useDisplayStore } from '@/stores/display'
import { useUtilsStore } from '@/stores/utils'
import { normalizeUITextReplaceConfig } from '@/utils/uiTextReplace'
import { uploadImageAttachment } from '@/views/chat/composables/useAttachmentUploader'
import CursorThemeEditorModal from '@/components/cursor/CursorThemeEditorModal.vue'
import { normalizeCursorTheme } from '@/services/cursor/cursorRuntime'
import type { CursorThemeConfig } from '@/services/cursor/cursorTypes'
import DicePlatformStyleEditor from '@/features/dice3d/components/DicePlatformStyleEditor.vue'
import { downloadDiceSkinTemplate, importDiceSkinPackage } from '@/features/dice3d/diceSkinTransfer'
import { createDefaultDice3DWorldConfig } from '@/features/dice3d/defaults'
import UICustomizationManager from '@/components/ui-customization/UICustomizationManager.vue'
import TextEffectTemplateManager from '@/features/text-effect-template/TextEffectTemplateManager.vue'
import ActionRibbonPlatformLayoutModal from '@/features/action-ribbon-layout/components/ActionRibbonPlatformLayoutModal.vue'
import { normalizeActionRibbonLayoutConfig, type ActionRibbonLayoutConfig } from '@/features/action-ribbon-layout/actionRibbonLayout'
import { normalizeUICustomizationPolicy } from '@/services/ui-customization/types'
import { api } from '@/stores/_config'

type AdminThemeStyleExpose = {
  save: () => Promise<void>
  isModified: () => boolean
}

type ThemeImportPayload = {
  name: string
  colors: CustomThemeColors
}

const message = useMessage()
const display = useDisplayStore()
const utils = useUtilsStore()

type PlatformThemeDefaultKey = 'defaultPlatformThemeId' | 'defaultPlatformDayThemeId' | 'defaultPlatformNightThemeId'
const platformThemeDefaultSlots: Array<{ key: PlatformThemeDefaultKey; label: string; tag: string; placeholder: string }> = [
  { key: 'defaultPlatformThemeId', label: '通用默认主题', tag: '默认', placeholder: '未设置（使用基础配色）' },
  { key: 'defaultPlatformDayThemeId', label: '日间默认主题', tag: '日间默认', placeholder: '未设置（使用通用默认主题）' },
  { key: 'defaultPlatformNightThemeId', label: '夜间默认主题', tag: '夜间默认', placeholder: '未设置（使用通用默认主题）' },
]

const model = ref<ThemeManagementConfig>({
  platformThemes: [],
  defaultPlatformThemeId: '',
  defaultPlatformDayThemeId: '',
  defaultPlatformNightThemeId: '',
  platformDice3DStyles: [],
  defaultPlatformDice3DStyleId: '',
})
const originalSnapshot = ref('')
const saving = ref(false)
const importFileInputRef = ref<HTMLInputElement | null>(null)
const selectedPersonalThemeId = ref<string | null>(null)
const loginBgFileInputRef = ref<HTMLInputElement | null>(null)
const diceSkinFileInputRef = ref<HTMLInputElement | null>(null)
const diceSkinUploading = ref(false)
const expandedNames = ref<string[]>([])
const loginBackground = ref<LoginBackgroundConfig>({})
const uiTextReplace = ref<UITextReplaceConfig>(normalizeUITextReplaceConfig())
const cursorTheme = ref<CursorThemeConfig>(normalizeCursorTheme(null, 'platform'))
const cursorThemeVisible = ref(false)
const actionRibbonLayout = ref<ActionRibbonLayoutConfig>(normalizeActionRibbonLayoutConfig(null))
const actionRibbonLayoutVisible = ref(false)
const actionRibbonDefaultName = computed(() =>
  actionRibbonLayout.value.presets.find((item) => item.id === actionRibbonLayout.value.defaultPresetId)?.name || '系统默认',
)

// Platform UI customization policy is saved on its own (like packages), so
// toggling it never mixes with this page's unsaved theme edits.
type UICustomizationPolicyKey = 'allowWorldCss' | 'allowWorldJs' | 'allowPublicWorldCss'
const uiCustomizationPolicySaving = ref<UICustomizationPolicyKey | ''>('')
const uiCustomizationPolicy = computed(() => normalizeUICustomizationPolicy(utils.config?.uiCustomization))
const updateUICustomizationPolicy = async (key: UICustomizationPolicyKey, value: boolean) => {
  const next = { ...uiCustomizationPolicy.value, [key]: value }
  uiCustomizationPolicySaving.value = key
  try {
    await api.put('api/v1/config', { uiCustomization: next })
    if (utils.config) utils.config = { ...utils.config, uiCustomization: next }
    message.success('界面自定义策略已保存')
  } catch (error: any) {
    message.error(error?.response?.data?.message || error?.message || '保存策略失败')
  } finally {
    uiCustomizationPolicySaving.value = ''
  }
}

const { compress: compressImage } = useImageCompressor()
const loginBgUploading = ref(false)

const platformThemes = computed(() => model.value.platformThemes || [])
const platformDice3DStyles = computed(() => model.value.platformDice3DStyles || [])
const personalThemeOptions = computed(() =>
  display.settings.customThemes.map((theme) => ({
    label: theme.name,
    value: theme.id,
  })),
)
const platformThemeSelectOptions = computed(() =>
  platformThemes.value.map((theme) => ({
    label: theme.name,
    value: theme.id,
  })),
)
const getPlatformThemeDefaultTags = (themeId: string) =>
  platformThemeDefaultSlots.filter((slot) => model.value[slot.key] === themeId).map((slot) => slot.tag)
const getPlatformThemeDefaultMenuOptions = (themeId: string) =>
  platformThemeDefaultSlots.map((slot) => ({
    label: model.value[slot.key] === themeId ? `取消${slot.label}` : `设为${slot.label}`,
    key: slot.key,
  }))
const isModified = computed(() =>
  JSON.stringify({
    themeManagement: model.value,
    loginBackground: loginBackground.value,
    uiTextReplace: uiTextReplace.value,
    cursorTheme: cursorTheme.value,
    actionRibbonLayout: actionRibbonLayout.value,
  }) !== originalSnapshot.value,
)

const normalizeDicePresetConfig = (item: any) => {
  const defaults = createDefaultDice3DWorldConfig()
  const source = item?.config || {}
  return {
    ...defaults,
    ...source,
    customSurface: { ...defaults.customSurface, ...(source.customSurface || {}) },
    defaultSkin: { ...defaults.defaultSkin, ...(item?.skin || {}), ...(source.defaultSkin || {}), textures: { ...(item?.skin?.textures || {}), ...(source.defaultSkin?.textures || {}) } },
    motion: { ...defaults.motion, ...(source.motion || {}) },
    audio: { ...defaults.audio, ...(source.audio || {}) },
    botRules: Array.isArray(source.botRules) && source.botRules.length ? source.botRules : defaults.botRules,
  }
}

const normalizeThemeManagement = (value?: ThemeManagementConfig | null): ThemeManagementConfig => ({
  platformThemes: Array.isArray(value?.platformThemes) ? cloneDeep(value?.platformThemes || []) : [],
  defaultPlatformThemeId: value?.defaultPlatformThemeId || '',
  defaultPlatformDayThemeId: value?.defaultPlatformDayThemeId || '',
  defaultPlatformNightThemeId: value?.defaultPlatformNightThemeId || '',
  platformDice3DStyles: Array.isArray(value?.platformDice3DStyles)
    ? cloneDeep(value?.platformDice3DStyles || []).map((item: any) => {
      const { skin: _legacySkin, ...rest } = item
      return { ...rest, config: normalizeDicePresetConfig(item) }
    })
    : [],
  defaultPlatformDice3DStyleId: value?.defaultPlatformDice3DStyleId || '',
})

const buildUniqueDiceStyleName = (rawName: string) => {
  const baseName = rawName.trim() || `骰子样式 ${platformDice3DStyles.value.length + 1}`
  const names = new Set(platformDice3DStyles.value.map(item => item.name.trim()))
  if (!names.has(baseName)) return baseName
  let index = 2
  while (names.has(`${baseName} ${index}`)) index += 1
  return `${baseName} ${index}`
}

const appendDiceStyle = (name = '') => {
  if (platformDice3DStyles.value.length >= 50) {
    message.warning('平台 3D 骰子样式不能超过 50 个')
    return null
  }
  const now = Date.now()
  const item: Dice3DStylePreset = {
    id: `platform-dice3d-${now}-${Math.random().toString(36).slice(2, 7)}`,
    name: buildUniqueDiceStyleName(name),
    config: createDefaultDice3DWorldConfig(),
    createdAt: now,
    updatedAt: now,
  }
  model.value = {
    ...model.value,
    platformDice3DStyles: [...platformDice3DStyles.value, item],
    defaultPlatformDice3DStyleId: model.value.defaultPlatformDice3DStyleId || item.id,
  }
  return item
}

const handleDiceSkinImport = async (event: Event) => {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  if (platformDice3DStyles.value.length >= 50) {
    message.warning('平台 3D 骰子样式不能超过 50 个')
    return
  }
  diceSkinUploading.value = true
  try {
    const imported = await importDiceSkinPackage(file, async assetFile => {
      const uploaded = await uploadImageAttachment(assetFile, {
        channelId: null, rootId: 'platform', rootIdType: 'platform_dice3d_skin', confirm: true, skipCompression: true,
      })
      return uploaded.attachmentId
    })
		const item = appendDiceStyle(imported.name)
		if (!item) return
		item.config.defaultSkin = imported.skin
    message.success(`已导入平台骰子样式：${item.name}`)
  } catch (error: any) {
    message.error(error?.message || '导入平台骰子样式失败')
  } finally {
    diceSkinUploading.value = false
  }
}

const deleteDiceStyle = (styleId: string) => {
  model.value = {
    ...model.value,
    platformDice3DStyles: platformDice3DStyles.value.filter(item => item.id !== styleId),
    defaultPlatformDice3DStyleId: model.value.defaultPlatformDice3DStyleId === styleId ? '' : model.value.defaultPlatformDice3DStyleId,
  }
}

const toggleDefaultDiceStyle = (styleId: string) => {
  model.value = { ...model.value, defaultPlatformDice3DStyleId: model.value.defaultPlatformDice3DStyleId === styleId ? '' : styleId }
}
const ensureLoginBackground = () => {
  if (!loginBackground.value) {
    loginBackground.value = {}
  }
  return loginBackground.value
}
const loginBgAttachmentId = computed({
  get: () => loginBackground.value?.attachmentId || '',
  set: (val: string) => {
    ensureLoginBackground().attachmentId = val
  },
})
const loginBgMode = computed({
  get: () => loginBackground.value?.mode || 'cover',
  set: (val: 'cover' | 'contain' | 'tile' | 'center') => {
    ensureLoginBackground().mode = val
  },
})
const loginBgOpacity = computed({
  get: () => loginBackground.value?.opacity ?? 30,
  set: (val: number) => {
    ensureLoginBackground().opacity = val
  },
})
const loginBgBlur = computed({
  get: () => loginBackground.value?.blur ?? 0,
  set: (val: number) => {
    ensureLoginBackground().blur = val
  },
})
const loginBgBrightness = computed({
  get: () => loginBackground.value?.brightness ?? 100,
  set: (val: number) => {
    ensureLoginBackground().brightness = val
  },
})
const loginBgOverlayColor = computed({
  get: () => loginBackground.value?.overlayColor || '',
  set: (val: string) => {
    ensureLoginBackground().overlayColor = val
  },
})
const loginBgOverlayOpacity = computed({
  get: () => loginBackground.value?.overlayOpacity ?? 0,
  set: (val: number) => {
    ensureLoginBackground().overlayOpacity = val
  },
})
const loginPanelAutoTint = computed({
  get: () => loginBackground.value?.panelAutoTint ?? true,
  set: (val: boolean) => {
    ensureLoginBackground().panelAutoTint = val
  },
})
const loginPanelTintColor = computed({
  get: () => loginBackground.value?.panelTintColor || '',
  set: (val: string) => {
    ensureLoginBackground().panelTintColor = val
  },
})
const loginPanelTintOpacity = computed({
  get: () => loginBackground.value?.panelTintOpacity ?? 72,
  set: (val: number) => {
    ensureLoginBackground().panelTintOpacity = val
  },
})
const loginPanelBlur = computed({
  get: () => loginBackground.value?.panelBlur ?? 14,
  set: (val: number) => {
    ensureLoginBackground().panelBlur = val
  },
})
const loginPanelSaturate = computed({
  get: () => loginBackground.value?.panelSaturate ?? 120,
  set: (val: number) => {
    ensureLoginBackground().panelSaturate = val
  },
})
const loginPanelContrast = computed({
  get: () => loginBackground.value?.panelContrast ?? 105,
  set: (val: number) => {
    ensureLoginBackground().panelContrast = val
  },
})
const loginPanelBorderOpacity = computed({
  get: () => loginBackground.value?.panelBorderOpacity ?? 18,
  set: (val: number) => {
    ensureLoginBackground().panelBorderOpacity = val
  },
})
const loginPanelShadowStrength = computed({
  get: () => loginBackground.value?.panelShadowStrength ?? 22,
  set: (val: number) => {
    ensureLoginBackground().panelShadowStrength = val
  },
})
const loginBgUrl = computed(() => {
  const id = loginBgAttachmentId.value
  if (!id) return ''
  return resolveAttachmentUrl(id.startsWith('id:') ? id : `id:${id}`)
})
const loginBgModeOptions = [
  { label: '铺满 (Cover)', value: 'cover' },
  { label: '适应 (Contain)', value: 'contain' },
  { label: '平铺 (Tile)', value: 'tile' },
  { label: '居中 (Center)', value: 'center' },
]
const loginBgPreviewStyle = computed(() => {
  if (!loginBgUrl.value) return {}
  const mode = loginBgMode.value
  let bgSize = 'cover'
  let bgRepeat = 'no-repeat'
  let bgPosition = 'center'
  switch (mode) {
    case 'contain':
      bgSize = 'contain'
      break
    case 'tile':
      bgSize = 'auto'
      bgRepeat = 'repeat'
      break
    case 'center':
      bgSize = 'auto'
      bgPosition = 'center'
      break
  }
  return {
    backgroundImage: `url(${loginBgUrl.value})`,
    backgroundSize: bgSize,
    backgroundRepeat: bgRepeat,
    backgroundPosition: bgPosition,
    opacity: loginBgOpacity.value / 100,
    filter: `blur(${loginBgBlur.value}px) brightness(${loginBgBrightness.value}%)`,
  }
})
const loginBgOverlayStyle = computed(() => {
  if (!loginBgOverlayColor.value || !loginBgOverlayOpacity.value) return null
  return {
    backgroundColor: loginBgOverlayColor.value,
    opacity: loginBgOverlayOpacity.value / 100,
  }
})
const { glassStyle: loginGlassStyle } = useLoginGlass({
  imageUrl: loginBgUrl,
  config: computed(() => loginBackground.value),
  enabled: computed(() => !!loginBgUrl.value),
  radius: '8px',
})
const loginGlassPreviewStyle = computed(() => ({
  ...loginGlassStyle.value,
  '--sc-glass-radius': '8px',
}))

const buildUniqueThemeName = (rawName: string) => {
  const baseName = rawName.trim() || `平台主题 ${platformThemes.value.length + 1}`
  const existingNames = new Set(platformThemes.value.map((item) => item.name.trim()))
  if (!existingNames.has(baseName)) return baseName
  let index = 2
  let nextName = `${baseName} ${index}`
  while (existingNames.has(nextName)) {
    index += 1
    nextName = `${baseName} ${index}`
  }
  return nextName
}

const triggerLoginBgUpload = () => {
  loginBgFileInputRef.value?.click()
}
const clearLoginBg = () => {
  loginBgAttachmentId.value = ''
}
const handleLoginBgFileChange = async (event: Event) => {
  const input = event.target as HTMLInputElement
  const file = input?.files?.[0]
  if (!file) return
  input.value = ''

  const sizeLimit = utils.fileSizeLimit
  if (file.size > sizeLimit) {
    const limitMB = (sizeLimit / 1024 / 1024).toFixed(1)
    message.error(`文件大小超过限制（最大 ${limitMB} MB）`)
    return
  }

  loginBgUploading.value = true
  try {
    const compressed = await compressImage(file, { maxWidth: 1920, maxHeight: 1080 })
    const result = await uploadImageAttachment(compressed, {
      channelId: null,
      skipCompression: true,
    })
    let attachId = result.attachmentId || ''
    if (attachId.startsWith('id:')) {
      attachId = attachId.slice(3)
    }
    loginBgAttachmentId.value = attachId
    message.success('背景图片上传成功')
    if (!expandedNames.value.includes('login-bg')) {
      expandedNames.value = [...expandedNames.value, 'login-bg']
    }
  } catch (error: any) {
    message.error(error?.message || '上传失败')
  } finally {
    loginBgUploading.value = false
  }
}

const appendPlatformTheme = (payload: ThemeImportPayload) => {
  if (platformThemes.value.length >= 50) {
    message.warning('平台主题数量不能超过 50 个')
    return false
  }
  const now = Date.now()
  const nextTheme: PlatformTheme = {
    id: `platform-theme-${now}`,
    name: buildUniqueThemeName(payload.name),
    colors: { ...payload.colors },
    createdAt: now,
    updatedAt: now,
  }
  model.value = {
    ...model.value,
    platformThemes: [...platformThemes.value, nextTheme],
  }
  return true
}

const exportPlatformTheme = (theme: PlatformTheme) => {
  const exportData = {
    name: theme.name,
    colors: theme.colors,
    exportedAt: new Date().toISOString(),
    version: '1.0',
  }
  const blob = new Blob([JSON.stringify(exportData, null, 2)], {
    type: 'application/json;charset=utf-8',
  })
  const url = URL.createObjectURL(blob)
  const anchor = document.createElement('a')
  anchor.href = url
  anchor.download = `sealchat-theme-${theme.name.replace(/[^a-zA-Z0-9\u4e00-\u9fa5]/g, '_')}.json`
  document.body.appendChild(anchor)
  anchor.click()
  document.body.removeChild(anchor)
  URL.revokeObjectURL(url)
}

const formatTimestamp = (value?: number) => {
  if (!value) return '-'
  return new Date(value).toLocaleString()
}

const buildUITextReplaceRule = (seed?: Partial<UITextReplaceRule>): UITextReplaceRule => ({
  id: String(seed?.id || `ui-text-replace-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`).trim(),
  searchText: String(seed?.searchText || ''),
  replaceText: String(seed?.replaceText || ''),
  enabled: seed?.enabled !== false,
})

const uiTextReplaceRules = computed(() => uiTextReplace.value.rules || [])

const addUITextReplaceRule = () => {
  uiTextReplace.value = {
    ...uiTextReplace.value,
    rules: [...uiTextReplaceRules.value, buildUITextReplaceRule()],
  }
  if (!expandedNames.value.includes('ui-text-replace')) {
    expandedNames.value = [...expandedNames.value, 'ui-text-replace']
  }
}

const removeUITextReplaceRule = (ruleId: string) => {
  uiTextReplace.value = {
    ...uiTextReplace.value,
    rules: uiTextReplaceRules.value.filter((item) => item.id !== ruleId),
  }
}

const resetUITextReplaceDefaults = () => {
  uiTextReplace.value = normalizeUITextReplaceConfig({
    enabled: uiTextReplace.value.enabled,
    rules: [],
  })
}

const readImportedTheme = async (file: File): Promise<ThemeImportPayload> => {
  const rawText = await file.text()
  let parsed: any
  try {
    parsed = JSON.parse(rawText)
  } catch {
    throw new Error('主题文件不是有效的 JSON')
  }

  const name = typeof parsed?.name === 'string' ? parsed.name.trim() : ''
  if (!name) {
    throw new Error('主题文件缺少 name 字段')
  }
  if (!parsed?.colors || typeof parsed.colors !== 'object' || Array.isArray(parsed.colors)) {
    throw new Error('主题文件缺少有效的 colors 配置')
  }

  return {
    name,
    colors: cloneDeep(parsed.colors) as CustomThemeColors,
  }
}

const handleTriggerImport = () => {
  importFileInputRef.value?.click()
}

const handleImportFile = async (event: Event) => {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file) return
  try {
    const payload = await readImportedTheme(file)
    if (!appendPlatformTheme(payload)) return
    message.success(`已导入平台主题：${payload.name}`)
  } catch (error: any) {
    message.error(error?.message || '导入主题失败')
  } finally {
    input.value = ''
  }
}

const handleImportPersonalTheme = () => {
  const selected = display.settings.customThemes.find((item) => item.id === selectedPersonalThemeId.value) || null
  if (!selected) {
    message.warning('先选择一个个人主题')
    return
  }
  if (!appendPlatformTheme({
    name: selected.name,
    colors: selected.colors,
  })) return
  message.success(`已导入个人主题：${selected.name}`)
}

const handleDeleteTheme = (themeId: string) => {
  const nextThemes = platformThemes.value.filter((item) => item.id !== themeId)
  const next: ThemeManagementConfig = {
    ...model.value,
    platformThemes: nextThemes,
  }
  platformThemeDefaultSlots.forEach((slot) => {
    if (next[slot.key] === themeId) next[slot.key] = ''
  })
  model.value = next
}

const handleToggleDefault = (themeId: string, key: PlatformThemeDefaultKey) => {
  model.value = {
    ...model.value,
    [key]: model.value[key] === themeId ? '' : themeId,
  }
}

const handleDefaultThemeSelect = (key: PlatformThemeDefaultKey, themeId: string | null) => {
  model.value = {
    ...model.value,
    [key]: themeId || '',
  }
}

const resetFromConfig = async () => {
  if (!utils.config) {
    await utils.configGet()
  }
  model.value = normalizeThemeManagement(utils.config?.themeManagement)
  loginBackground.value = cloneDeep(utils.config?.loginBackground || {})
  uiTextReplace.value = normalizeUITextReplaceConfig(utils.config?.uiTextReplace)
  cursorTheme.value = normalizeCursorTheme(utils.config?.cursorTheme, 'platform')
  actionRibbonLayout.value = normalizeActionRibbonLayoutConfig(utils.config?.actionRibbonLayout)
  originalSnapshot.value = JSON.stringify({
    themeManagement: model.value,
    loginBackground: loginBackground.value,
    uiTextReplace: uiTextReplace.value,
    cursorTheme: cursorTheme.value,
    actionRibbonLayout: actionRibbonLayout.value,
  })
}

const save = async () => {
  saving.value = true
  try {
    if (!utils.config) {
      await utils.configGet()
    }
    const payload: ServerConfig = cloneDeep((utils.config || {}) as ServerConfig)
    payload.themeManagement = cloneDeep(model.value)
    payload.loginBackground = cloneDeep(loginBackground.value)
    payload.uiTextReplace = cloneDeep(uiTextReplace.value)
    payload.cursorTheme = cloneDeep(cursorTheme.value)
    payload.actionRibbonLayout = cloneDeep(actionRibbonLayout.value)
    await utils.configSet(payload)
    model.value = normalizeThemeManagement(payload.themeManagement)
    loginBackground.value = cloneDeep(payload.loginBackground || {})
    uiTextReplace.value = normalizeUITextReplaceConfig(payload.uiTextReplace)
    cursorTheme.value = normalizeCursorTheme(payload.cursorTheme, 'platform')
    actionRibbonLayout.value = normalizeActionRibbonLayoutConfig(payload.actionRibbonLayout)
    originalSnapshot.value = JSON.stringify({
      themeManagement: model.value,
      loginBackground: loginBackground.value,
      uiTextReplace: uiTextReplace.value,
      cursorTheme: cursorTheme.value,
      actionRibbonLayout: actionRibbonLayout.value,
    })
    message.success('主题与样式管理已保存')
  } catch (error: any) {
    message.error(error?.response?.data?.message || error?.message || '保存失败')
  } finally {
    saving.value = false
  }
}

onMounted(async () => {
  await resetFromConfig()
})

defineExpose<AdminThemeStyleExpose>({
  save,
  isModified: () => isModified.value,
})
</script>

<template>
  <div class="admin-settings-scroll overflow-y-auto pr-2">
    <input
      ref="importFileInputRef"
      type="file"
      accept=".json,application/json"
      class="admin-theme-style__hidden-input"
      @change="handleImportFile"
    >
    <input
      ref="loginBgFileInputRef"
      type="file"
      accept="image/*"
      class="admin-theme-style__hidden-input"
      @change="handleLoginBgFileChange"
    >
    <input ref="diceSkinFileInputRef" type="file" accept=".zip,application/zip" class="admin-theme-style__hidden-input" @change="handleDiceSkinImport">

    <n-form label-placement="left" label-width="120">
      <n-collapse v-model:expanded-names="expandedNames" class="settings-collapse">
        <n-collapse-item title="平台主题列表" name="platform-theme-list">
          <n-form-item v-for="defaultSlot in platformThemeDefaultSlots" :key="defaultSlot.key" :label="defaultSlot.label">
            <n-select
              :value="model[defaultSlot.key] || null"
              :options="platformThemeSelectOptions"
              :placeholder="defaultSlot.placeholder"
              clearable
              class="admin-theme-style__toolbar-select"
              @update:value="(value: string | null) => handleDefaultThemeSelect(defaultSlot.key, value)"
            />
          </n-form-item>
          <n-form-item label=" ">
            <span class="text-sm text-gray-600 dark:text-gray-400">
              用户将日间/夜间主题设为“平台默认”时，分别使用对应的日间/夜间默认主题；未单独设置时使用通用默认主题。
            </span>
          </n-form-item>
          <n-form-item label="平台主题数">
            <span class="text-sm text-gray-600 dark:text-gray-400">{{ platformThemes.length }}/50</span>
          </n-form-item>
          <n-form-item label="导入列表">
            <div class="flex flex-wrap items-center gap-2 w-full">
              <n-button secondary :loading="saving" @click="handleTriggerImport">导入 JSON</n-button>
              <n-select
                v-model:value="selectedPersonalThemeId"
                :options="personalThemeOptions"
                clearable
                placeholder="从个人主题导入"
                class="admin-theme-style__toolbar-select"
              />
              <n-button secondary :disabled="!selectedPersonalThemeId" @click="handleImportPersonalTheme">导入个人主题</n-button>
            </div>
          </n-form-item>
          <n-form-item label="主题列表">
            <div class="theme-list-wrap">
              <n-empty v-if="platformThemes.length === 0" description="暂无平台主题，可通过 JSON 或个人主题导入" />
              <div v-else class="theme-list">
                <div v-for="theme in platformThemes" :key="theme.id" class="theme-list-item">
                  <div class="theme-list-item__main">
                    <div class="theme-list-item__title">
                      <span>{{ theme.name }}</span>
                      <n-tag
                        v-for="tag in getPlatformThemeDefaultTags(theme.id)"
                        :key="tag"
                        size="small"
                        type="success"
                        round
                      >
                        {{ tag }}
                      </n-tag>
                    </div>
                    <div class="theme-list-item__meta">
                      <span>更新时间：{{ formatTimestamp(theme.updatedAt) }}</span>
                    </div>
                  </div>
                  <div class="theme-list-item__actions">
                    <n-dropdown
                      trigger="click"
                      :options="getPlatformThemeDefaultMenuOptions(theme.id)"
                      @select="(key: PlatformThemeDefaultKey) => handleToggleDefault(theme.id, key)"
                    >
                      <n-button size="small" secondary>默认设置</n-button>
                    </n-dropdown>
                    <n-button size="small" secondary @click="exportPlatformTheme(theme)">导出</n-button>
                    <n-popconfirm @positive-click="handleDeleteTheme(theme.id)">
                      <template #trigger>
                        <n-button size="small" secondary type="error">删除</n-button>
                      </template>
                      删除后若该主题被设为通用/日间/夜间默认主题，将自动清空对应设置。
                    </n-popconfirm>
                  </div>
                </div>
              </div>
            </div>
          </n-form-item>
        </n-collapse-item>

        <n-collapse-item title="平台字体管理" name="platform-font-manager">
          <AdminPlatformFontManager />
        </n-collapse-item>

        <n-collapse-item title="网页鼠标样式" name="cursor-theme">
          <n-form-item label="自定义鼠标">
            <div class="flex flex-wrap items-center gap-2 w-full">
              <n-button secondary @click="cursorThemeVisible = true">管理鼠标样式</n-button>
              <span class="text-sm text-gray-600 dark:text-gray-400">最多六种；未配置时使用浏览器默认样式</span>
            </div>
          </n-form-item>
        </n-collapse-item>

        <n-collapse-item title="更多跑团功能显示排序" name="action-ribbon-layout">
          <n-form-item label="布局方案">
            <div class="flex flex-wrap items-center gap-2 w-full">
              <n-button secondary @click="actionRibbonLayoutVisible = true">管理布局方案</n-button>
              <span class="text-sm text-gray-600 dark:text-gray-400">
                共 {{ actionRibbonLayout.presets.length }} 个方案，平台默认：{{ actionRibbonDefaultName }}
              </span>
            </div>
          </n-form-item>
          <n-form-item label=" ">
            <span class="text-sm text-gray-600 dark:text-gray-400">
              调整聊天顶部“更多跑团功能”中入口的顺序与显隐；世界管理员可跟随平台默认、引用某个方案或在其基础上自定义。仅影响入口展示，不改变功能权限。
            </span>
          </n-form-item>
        </n-collapse-item>

        <n-collapse-item title="3D 骰子样式" name="dice3d-style">
          <n-form-item label="样式包">
            <div class="flex flex-wrap items-center gap-2 w-full">
              <n-button secondary :loading="diceSkinUploading" @click="diceSkinFileInputRef?.click()">上传骰面 ZIP</n-button>
              <n-button secondary @click="appendDiceStyle()">新增配置</n-button>
              <n-button quaternary @click="downloadDiceSkinTemplate">下载模板 ZIP</n-button>
              <span class="text-sm text-gray-600 dark:text-gray-400">管理员预设将出现在个人与世界骰子设置下拉框</span>
            </div>
          </n-form-item>
          <n-form-item label="预设列表">
            <div class="dice-style-list">
              <n-empty v-if="platformDice3DStyles.length === 0" description="暂无平台骰子样式" />
              <n-collapse v-else class="dice-style-collapse">
                <n-collapse-item v-for="item in platformDice3DStyles" :key="item.id" :name="item.id">
                  <template #header><div class="dice-style-title"><strong>{{ item.name }}</strong><n-tag v-if="model.defaultPlatformDice3DStyleId === item.id" type="success" size="small">平台默认</n-tag></div></template>
                  <template #header-extra><div class="dice-style-item__actions" @click.stop>
                    <n-button size="tiny" secondary @click="toggleDefaultDiceStyle(item.id)">{{ model.defaultPlatformDice3DStyleId === item.id ? '取消默认' : '设为默认' }}</n-button>
                    <n-popconfirm @positive-click="deleteDiceStyle(item.id)"><template #trigger><n-button size="tiny" quaternary type="error">删除</n-button></template>删除此平台骰子样式？</n-popconfirm>
                  </div></template>
                  <n-form-item label="配置名称"><n-input v-model:value="item.name" maxlength="32" /></n-form-item>
                  <DicePlatformStyleEditor :config="item.config" :label="item.name" />
                </n-collapse-item>
              </n-collapse>
            </div>
          </n-form-item>
        </n-collapse-item>

        <n-collapse-item title="登录页背景" name="login-bg">
          <n-form-item label="背景图片">
            <div class="flex flex-wrap items-center gap-3 w-full">
              <div
                class="login-bg-no-option"
                :class="{ active: !loginBgAttachmentId }"
                @click="clearLoginBg"
              >
                <NIcon :component="X" :size="16" />
                <span>无</span>
              </div>
              <div v-if="loginBgUrl" class="login-bg-thumb-wrapper">
                <img :src="loginBgUrl" alt="登录背景" class="login-bg-thumb">
              </div>
              <n-button size="small" :loading="loginBgUploading" @click="triggerLoginBgUpload">
                <template #icon><NIcon :component="ImageIcon" /></template>
                {{ loginBgUrl ? '更换' : '上传' }}
              </n-button>
            </div>
          </n-form-item>

          <template v-if="loginBgAttachmentId">
            <n-form-item label="常规设置">
              <n-select v-model:value="loginBgMode" :options="loginBgModeOptions" class="settings-input-inline" />
            </n-form-item>
            <n-form-item label="透明度">
              <div class="login-bg-control-row">
                <n-slider class="login-bg-slider" v-model:value="loginBgOpacity" :min="0" :max="100" :step="1" :tooltip="false" />
                <span class="login-bg-value">{{ loginBgOpacity }}%</span>
              </div>
            </n-form-item>
            <n-form-item label="模糊度">
              <div class="login-bg-control-row">
                <n-slider class="login-bg-slider" v-model:value="loginBgBlur" :min="0" :max="20" :step="1" :tooltip="false" />
                <span class="login-bg-value">{{ loginBgBlur }}px</span>
              </div>
            </n-form-item>
            <n-form-item label="亮度">
              <div class="login-bg-control-row">
                <n-slider class="login-bg-slider" v-model:value="loginBgBrightness" :min="50" :max="150" :step="1" :tooltip="false" />
                <span class="login-bg-value">{{ loginBgBrightness }}%</span>
              </div>
            </n-form-item>
            <n-form-item label="叠加层颜色">
              <div class="flex flex-wrap items-center gap-2 w-full">
                <n-color-picker v-model:value="loginBgOverlayColor" :show-alpha="false" style="width: 100px;" />
                <n-button v-if="loginBgOverlayColor" size="tiny" quaternary @click="loginBgOverlayColor = ''">清除</n-button>
              </div>
            </n-form-item>
            <n-form-item v-if="loginBgOverlayColor" label="叠加层透明度">
              <div class="login-bg-control-row">
                <n-slider class="login-bg-slider" v-model:value="loginBgOverlayOpacity" :min="0" :max="100" :step="1" :tooltip="false" />
                <span class="login-bg-value">{{ loginBgOverlayOpacity }}%</span>
              </div>
            </n-form-item>
          </template>
        </n-collapse-item>

        <n-collapse-item v-if="loginBgAttachmentId" title="玻璃卡片" name="login-glass">
          <n-form-item label="自动色调">
            <n-switch v-model:value="loginPanelAutoTint" />
          </n-form-item>
          <n-form-item label="玻璃色">
            <div class="flex flex-wrap items-center gap-2 w-full">
              <n-color-picker v-model:value="loginPanelTintColor" :show-alpha="false" style="width: 100px;" />
              <n-button v-if="loginPanelTintColor" size="tiny" quaternary @click="loginPanelTintColor = ''">清除</n-button>
            </div>
          </n-form-item>
          <n-form-item label="玻璃透明度">
            <div class="login-bg-control-row">
              <n-slider class="login-bg-slider" v-model:value="loginPanelTintOpacity" :min="30" :max="95" :step="1" :tooltip="false" />
              <span class="login-bg-value">{{ loginPanelTintOpacity }}%</span>
            </div>
          </n-form-item>
          <n-form-item label="玻璃模糊">
            <div class="login-bg-control-row">
              <n-slider class="login-bg-slider" v-model:value="loginPanelBlur" :min="0" :max="30" :step="1" :tooltip="false" />
              <span class="login-bg-value">{{ loginPanelBlur }}px</span>
            </div>
          </n-form-item>
          <n-form-item label="饱和度">
            <div class="login-bg-control-row">
              <n-slider class="login-bg-slider" v-model:value="loginPanelSaturate" :min="80" :max="180" :step="1" :tooltip="false" />
              <span class="login-bg-value">{{ loginPanelSaturate }}%</span>
            </div>
          </n-form-item>
          <n-form-item label="对比度">
            <div class="login-bg-control-row">
              <n-slider class="login-bg-slider" v-model:value="loginPanelContrast" :min="90" :max="140" :step="1" :tooltip="false" />
              <span class="login-bg-value">{{ loginPanelContrast }}%</span>
            </div>
          </n-form-item>
          <n-form-item label="边框强度">
            <div class="login-bg-control-row">
              <n-slider class="login-bg-slider" v-model:value="loginPanelBorderOpacity" :min="0" :max="60" :step="1" :tooltip="false" />
              <span class="login-bg-value">{{ loginPanelBorderOpacity }}%</span>
            </div>
          </n-form-item>
          <n-form-item label="阴影强度">
            <div class="login-bg-control-row">
              <n-slider class="login-bg-slider" v-model:value="loginPanelShadowStrength" :min="0" :max="60" :step="1" :tooltip="false" />
              <span class="login-bg-value">{{ loginPanelShadowStrength }}%</span>
            </div>
          </n-form-item>
          <n-form-item label="预览">
            <div class="login-bg-preview">
              <div class="login-bg-preview-layer" :style="loginBgPreviewStyle"></div>
              <div v-if="loginBgOverlayStyle" class="login-bg-preview-overlay" :style="loginBgOverlayStyle"></div>
              <div class="login-bg-preview-card sc-glass-panel" :style="loginGlassPreviewStyle">
                <div class="login-bg-preview-input"></div>
                <div class="login-bg-preview-input"></div>
                <div class="login-bg-preview-btn"></div>
              </div>
            </div>
          </n-form-item>
        </n-collapse-item>

        <n-collapse-item title="高级界面自定义" name="ui-customization">
          <div class="ui-customization-section">
            <div class="ui-customization-policy">
              <div class="ui-customization-policy__row">
                <n-switch
                  :value="uiCustomizationPolicy.allowWorldCss"
                  :loading="uiCustomizationPolicySaving === 'allowWorldCss'"
                  @update:value="(v: boolean) => updateUICustomizationPolicy('allowWorldCss', v)"
                />
                <span>允许世界 CSS</span>
              </div>
              <div class="ui-customization-policy__row">
                <n-switch
                  :value="uiCustomizationPolicy.allowPublicWorldCss"
                  :disabled="!uiCustomizationPolicy.allowWorldCss"
                  :loading="uiCustomizationPolicySaving === 'allowPublicWorldCss'"
                  @update:value="(v: boolean) => updateUICustomizationPolicy('allowPublicWorldCss', v)"
                />
                <span>世界 CSS 可进入 OB / 嵌入 / LOG 公开页</span>
              </div>
              <div class="ui-customization-policy__row">
                <n-switch
                  :value="uiCustomizationPolicy.allowWorldJs"
                  :loading="uiCustomizationPolicySaving === 'allowWorldJs'"
                  @update:value="(v: boolean) => updateUICustomizationPolicy('allowWorldJs', v)"
                />
                <span>允许世界脚本</span>
                <span class="ui-customization-policy__hint">开启后世界管理员可保存 JavaScript，成员需逐个信任后才执行；匿名公共页面始终不执行世界脚本。关闭不会删除已保存的脚本。</span>
              </div>
            </div>
            <div class="ui-text-replace-note">
              平台包对所有用户生效，按列表顺序加载在主题之上、世界包之下。平台脚本会在匹配页面执行，请只保存你信任的代码。以下修改即时保存，不需要点击页面底部的保存按钮。
            </div>
            <UICustomizationManager :scope="{ type: 'platform' }" export-name="platform" />
          </div>
        </n-collapse-item>

        <n-collapse-item title="文字演出管理" name="text-effect-templates">
          <TextEffectTemplateManager :scope="{ type: 'platform' }" export-name="platform" />
        </n-collapse-item>

        <n-collapse-item title="界面文本自定义" name="ui-text-replace">
          <n-form-item label="启用替换">
            <div class="ui-text-replace-toggle-row">
              <n-switch v-model:value="uiTextReplace.enabled" />
              <span class="ui-text-replace-hint">这个功能允许自定义界面设置的任意文本</span>
            </div>
          </n-form-item>
          <n-form-item label="作用范围">
            <div class="ui-text-replace-note">
              仅替换固定界面文字；不会处理聊天消息、输入框、富文本正文，以及标记为忽略的区域。
            </div>
          </n-form-item>
          <n-form-item label="规则操作">
            <div class="flex flex-wrap items-center gap-2 w-full">
              <n-button size="small" secondary @click="addUITextReplaceRule">新增规则</n-button>
              <n-button size="small" quaternary @click="resetUITextReplaceDefaults">恢复默认四条</n-button>
              <span class="ui-text-replace-count">共 {{ uiTextReplaceRules.length }} 条；原文本留空时保存会自动忽略</span>
            </div>
          </n-form-item>
          <n-form-item label="规则列表">
            <div class="ui-text-replace-rule-list">
              <n-empty v-if="uiTextReplaceRules.length === 0" description="暂无规则，点击上方按钮添加" />
              <div v-for="rule in uiTextReplaceRules" :key="rule.id" class="ui-text-replace-rule">
                <div class="ui-text-replace-rule__fields">
                  <n-input
                    v-model:value="rule.searchText"
                    placeholder="原文本，例如：世界大厅"
                    maxlength="64"
                    show-count
                  />
                  <span class="ui-text-replace-rule__arrow">→</span>
                  <n-input
                    v-model:value="rule.replaceText"
                    placeholder="替换文本，例如：超级大厅"
                    maxlength="64"
                    show-count
                  />
                </div>
                <div class="ui-text-replace-rule__actions">
                  <n-switch v-model:value="rule.enabled" />
                  <n-button size="small" quaternary type="error" @click="removeUITextReplaceRule(rule.id)">删除</n-button>
                </div>
              </div>
            </div>
          </n-form-item>
        </n-collapse-item>
      </n-collapse>
    </n-form>
  </div>
  <CursorThemeEditorModal v-model:show="cursorThemeVisible" v-model="cursorTheme" scope="platform" />
  <ActionRibbonPlatformLayoutModal v-model:show="actionRibbonLayoutVisible" v-model="actionRibbonLayout" />
</template>

<style scoped>
.admin-settings-scroll {
  flex: 1;
  height: 100%;
  min-height: 0;
  box-sizing: border-box;
  overflow-x: hidden;
  overflow-y: auto;
  padding-bottom: 20px;
  scrollbar-gutter: stable;
}

.settings-collapse {
  width: 100%;
}

.admin-theme-style__toolbar-select {
  min-width: 240px;
  flex: 1 1 260px;
}

.admin-theme-style__hidden-input {
  display: none;
}

.settings-input-inline {
  max-width: 220px;
}

.theme-list-wrap,
.theme-list {
  width: 100%;
}

.theme-list {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.theme-list-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  padding: 12px;
  border: 1px solid var(--sc-border-mute);
  border-radius: 10px;
  background: var(--sc-bg-surface, rgba(255, 255, 255, 0.02));
}

.theme-list-item__main {
  display: flex;
  flex-direction: column;
  gap: 6px;
  min-width: 0;
}

.theme-list-item__title {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  font-weight: 600;
}

.theme-list-item__meta {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
  font-size: 13px;
  color: var(--sc-text-secondary);
}

.theme-list-item__actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  justify-content: flex-end;
}

.login-bg-no-option {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  width: 48px;
  height: 48px;
  border: 2px dashed #d1d5db;
  border-radius: 6px;
  cursor: pointer;
  transition: all 0.2s;
  font-size: 12px;
  color: #9ca3af;
}

.login-bg-no-option:hover {
  border-color: #9ca3af;
  color: #6b7280;
}

.login-bg-no-option.active {
  border-color: #3b82f6;
  background-color: #eff6ff;
  color: #3b82f6;
}

.dark .login-bg-no-option {
  border-color: #4b5563;
  color: #6b7280;
}

.dark .login-bg-no-option:hover {
  border-color: #6b7280;
  color: #9ca3af;
}

.dark .login-bg-no-option.active {
  border-color: #3b82f6;
  background-color: #1e3a5f;
  color: #60a5fa;
}

.login-bg-thumb-wrapper {
  width: 48px;
  height: 48px;
  border-radius: 6px;
  overflow: hidden;
  border: 2px solid #3b82f6;
}

.login-bg-thumb {
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.login-bg-preview {
  position: relative;
  width: 240px;
  max-width: 100%;
  height: 160px;
  border-radius: 8px;
  overflow: hidden;
  background-color: #f3f4f6;
}

.dark .login-bg-preview {
  background-color: #1f2937;
}

.login-bg-preview-layer {
  position: absolute;
  inset: 0;
  z-index: 0;
}

.login-bg-preview-overlay {
  position: absolute;
  inset: 0;
  z-index: 1;
}

.login-bg-preview-card {
  position: absolute;
  inset: 18px 24px;
  z-index: 2;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 8px;
  padding: 12px;
}

.login-bg-preview-input {
  width: 100%;
  height: 18px;
  background: rgba(255, 255, 255, 0.65);
  border-radius: 4px;
}

.dark .login-bg-preview-input {
  background: rgba(15, 23, 42, 0.6);
}

.login-bg-preview-btn {
  width: 60%;
  height: 20px;
  background: rgba(59, 130, 246, 0.9);
  border-radius: 4px;
  margin-top: 4px;
}

.login-bg-control-row {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  width: 100%;
}

.login-bg-slider {
  flex: 1;
  min-width: 200px;
}

.login-bg-value {
  display: inline-block;
  width: 56px;
  margin-left: 8px;
  font-size: 12px;
  color: #6b7280;
  text-align: right;
  font-variant-numeric: tabular-nums;
}

.dark .login-bg-value {
  color: #9ca3af;
}

.ui-text-replace-toggle-row {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}

.ui-text-replace-hint,
.ui-text-replace-count {
  font-size: 12px;
  color: var(--sc-text-secondary, #6b7280);
}

.ui-text-replace-note {
  width: 100%;
  padding: 10px 12px;
  border-radius: 8px;
  border: 1px solid var(--sc-border-mute, rgba(148, 163, 184, 0.2));
  background: color-mix(in srgb, var(--sc-bg-elevated, #ffffff) 92%, transparent);
  color: var(--sc-text-secondary, #475569);
  font-size: 12px;
  line-height: 1.6;
}

.ui-text-replace-rule-list {
  width: 100%;
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.ui-text-replace-rule {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  padding: 12px;
  border-radius: 10px;
  border: 1px solid var(--sc-border-mute, rgba(148, 163, 184, 0.2));
  background: linear-gradient(
    135deg,
    color-mix(in srgb, var(--sc-bg-surface, #f8fafc) 96%, transparent),
    color-mix(in srgb, var(--sc-bg-elevated, #ffffff) 92%, transparent)
  );
  box-shadow: inset 0 1px 0 color-mix(in srgb, var(--sc-border-strong, rgba(255, 255, 255, 0.16)) 20%, transparent);
}

.ui-text-replace-rule__fields {
  flex: 1;
  min-width: 0;
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto minmax(0, 1fr);
  gap: 10px;
  align-items: center;
}

.ui-text-replace-rule__arrow {
  color: var(--sc-text-secondary, #64748b);
  font-size: 13px;
}

.ui-text-replace-rule__actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.ui-text-replace-rule :deep(.n-input) {
  --n-color: var(--sc-bg-input, #f3f4f6);
  --n-color-focus: var(--sc-bg-input, #f3f4f6);
  --n-text-color: var(--sc-text-primary, #0f172a);
  --n-placeholder-color: var(--sc-text-secondary, #64748b);
}

.ui-text-replace-rule :deep(.n-input-wrapper) {
  background-color: var(--sc-bg-input, #f3f4f6);
}

.dice-style-list, .dice-style-collapse { width: 100%; }
.ui-customization-section { display: flex; flex-direction: column; gap: 12px; padding: 0 4px 8px; }
.ui-customization-policy { display: flex; flex-direction: column; gap: 8px; }
.ui-customization-policy__row { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; font-size: 13px; }
.ui-customization-policy__hint { flex-basis: 100%; padding-left: 48px; font-size: 12px; line-height: 1.6; color: var(--sc-text-secondary, #6b7280); }
.dice-style-title { display: flex; align-items: center; gap: 8px; }
.dice-style-item__actions { display: flex; align-items: center; justify-content: flex-end; gap: 8px; }

@media (max-width: 720px) {
  .theme-list-item {
    flex-direction: column;
    align-items: stretch;
  }

  .theme-list-item__actions {
    justify-content: flex-start;
  }

  .ui-text-replace-rule {
    flex-direction: column;
  }

  .ui-text-replace-rule__fields {
    grid-template-columns: 1fr;
  }

  .ui-text-replace-rule__arrow {
    display: none;
  }

  .ui-text-replace-rule__actions {
    justify-content: flex-start;
  }
}
</style>
