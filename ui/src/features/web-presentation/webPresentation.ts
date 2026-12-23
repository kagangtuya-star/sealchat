// 网页呈现配置：频道控件、布局面板、浮窗和小剧场网页组件共用的类型、归一化与越界几何。
// 字段语义与 model/web_presentation.go 保持一致；字段缺省表示“未配置”，由上一层决定。

export type WebPresentationBackground = 'default' | 'transparent'
export type WebPresentationChrome = 'default' | 'minimal' | 'frameless'
export type WebPresentationInteraction = 'interactive' | 'display'

export interface WebPresentation {
  background?: WebPresentationBackground
  chrome?: WebPresentationChrome
  /** 每一侧相对逻辑尺寸额外增加的百分比，0–100。 */
  bleedPercent?: number
  interaction?: WebPresentationInteraction
}

export type ResolvedWebPresentation = Required<WebPresentation>

/** 频道控件的共享呈现；panel 只覆盖固定面板，其它宿主使用基础字段。 */
export interface ChannelIFormPresentation extends WebPresentation {
  panel?: WebPresentation
}

export type WebPresentationField = keyof WebPresentation

export const WEB_PRESENTATION_MAX_BLEED = 100
export const WEB_PRESENTATION_SLIDER_MAX_BLEED = 50

export const DEFAULT_WEB_PRESENTATION: Readonly<ResolvedWebPresentation> = Object.freeze({
  background: 'default', chrome: 'frameless', bleedPercent: 0, interaction: 'interactive',
})

/** 协议中的 default 指带标题栏的标准样式，与未配置时的无框外观不同。 */
export const STANDARD_WEB_PRESENTATION: Readonly<ResolvedWebPresentation> = Object.freeze({
  ...DEFAULT_WEB_PRESENTATION, chrome: 'default',
})

/** 「悬浮组件」预设只是一次性赋值，各项之后仍可单独修改。 */
export const FLOATING_WIDGET_PRESET: Readonly<ResolvedWebPresentation> = Object.freeze({
  background: 'transparent', chrome: 'frameless', bleedPercent: 15, interaction: 'display',
})

const BACKGROUNDS: readonly unknown[] = ['default', 'transparent']
const CHROMES: readonly unknown[] = ['default', 'minimal', 'frameless']
const INTERACTIONS: readonly unknown[] = ['interactive', 'display']

const isRecord = (value: unknown): value is Record<string, unknown> => (
  !!value && typeof value === 'object' && !Array.isArray(value)
)

export const normalizeBleedPercent = (value: unknown): number | undefined => {
  if (typeof value !== 'number' || !Number.isFinite(value)) return undefined
  return Math.round(Math.min(WEB_PRESENTATION_MAX_BLEED, Math.max(0, value)) * 100) / 100
}

/** 丢弃无法识别的值，返回只含有效字段的稀疏配置。 */
export const normalizeWebPresentation = (input: unknown): WebPresentation => {
  if (!isRecord(input)) return {}
  const result: WebPresentation = {}
  if (BACKGROUNDS.includes(input.background)) result.background = input.background as WebPresentationBackground
  if (CHROMES.includes(input.chrome)) result.chrome = input.chrome as WebPresentationChrome
  const bleed = normalizeBleedPercent(input.bleedPercent)
  if (bleed !== undefined) result.bleedPercent = bleed
  if (INTERACTIONS.includes(input.interaction)) result.interaction = input.interaction as WebPresentationInteraction
  return result
}

export const normalizeChannelIFormPresentation = (input: unknown): ChannelIFormPresentation => {
  const result: ChannelIFormPresentation = normalizeWebPresentation(input)
  if (isRecord(input)) {
    const panel = normalizeWebPresentation(input.panel)
    if (Object.keys(panel).length) result.panel = panel
  }
  return result
}

export const isWebPresentationEmpty = (value: ChannelIFormPresentation | null | undefined) => (
  Object.keys(normalizeChannelIFormPresentation(value)).length === 0
)

/** 后面的层覆盖前面的层；未配置的字段继承。 */
export const resolveWebPresentation = (...layers: Array<WebPresentation | null | undefined>): ResolvedWebPresentation => (
  Object.assign({}, DEFAULT_WEB_PRESENTATION, ...layers.map(normalizeWebPresentation))
)

export const isDefaultWebPresentation = (value: ResolvedWebPresentation) => (
  (Object.keys(DEFAULT_WEB_PRESENTATION) as WebPresentationField[]).every(key => value[key] === DEFAULT_WEB_PRESENTATION[key])
)

export type WebPresentationSurface = 'floating' | 'panel'

/** 模板引用的 presentation 是合并结果，编辑和保存只能使用频道自己的覆盖。 */
export const editableIFormPresentation = (form?: {
  templateRef?: string
  templateOverrides?: { presentation?: ChannelIFormPresentation }
  presentation?: ChannelIFormPresentation
}) => normalizeChannelIFormPresentation(form?.templateRef ? form.templateOverrides?.presentation : form?.presentation)

/** 优先级：内置默认 → 作者推荐 → 频道共享（面板可单独覆盖）→ 个人本地覆盖。 */
export const resolveIFormPresentation = (
  form: { presentation?: ChannelIFormPresentation; app?: { presentation?: WebPresentation } } | null | undefined,
  surface: WebPresentationSurface,
  personal?: WebPresentation | null,
): ResolvedWebPresentation => resolveWebPresentation(
  form?.app?.presentation,
  form?.presentation,
  surface === 'panel' ? form?.presentation?.panel : null,
  personal,
)

// ---- 越界几何 ----

/** 渲染面积与单边上限：防止大窗口配大比例时生成超大图层。 */
export const WEB_PRESENTATION_MAX_RENDER_EDGE = 4096
export const WEB_PRESENTATION_MAX_RENDER_AREA = 3840 * 2160

/** 以逻辑尺寸为分母的四向比例；当前配置只产生四边相同的值。 */
export interface BleedInsets { left: number; top: number; right: number; bottom: number }

export interface BleedGeometry {
  /** 受渲染上限约束后的实际比例。 */
  ratio: number
  limited: boolean
  width: number
  height: number
  offsetX: number
  offsetY: number
}

export const computeBleedGeometry = (width: number, height: number, bleedPercent: number): BleedGeometry => {
  const requested = (normalizeBleedPercent(bleedPercent) ?? 0) / 100
  let ratio = requested
  if (width > 0 && height > 0 && requested > 0) {
    const scale = Math.min(
      WEB_PRESENTATION_MAX_RENDER_EDGE / width,
      WEB_PRESENTATION_MAX_RENDER_EDGE / height,
      Math.sqrt(WEB_PRESENTATION_MAX_RENDER_AREA / (width * height)),
    )
    // 逻辑窗口本身已超过上限时只取消越界，不缩小窗口。
    ratio = Math.max(0, Math.min(requested, Math.floor((scale - 1) / 2 * 1000) / 1000))
  }
  return {
    ratio,
    limited: ratio < requested,
    width: width * (1 + 2 * ratio),
    height: height * (1 + 2 * ratio),
    offsetX: ratio ? -width * ratio : 0,
    offsetY: ratio ? -height * ratio : 0,
  }
}

export const uniformBleedInsets = (ratio: number): BleedInsets => ({ left: ratio, top: ratio, right: ratio, bottom: ratio })

/** 用百分比表达渲染区域，尺寸变化时由布局自动跟随，不需要 JS 逐帧写入像素。 */
export const bleedBoxStyle = (insets: BleedInsets) => ({
  left: `${-insets.left * 100}%`,
  top: `${-insets.top * 100}%`,
  width: `${(1 + insets.left + insets.right) * 100}%`,
  height: `${(1 + insets.top + insets.bottom) * 100}%`,
})

/** 逻辑区域在渲染视口中的四向占比，发送给页面。 */
export const viewportFractions = (insets: BleedInsets): BleedInsets => {
  const horizontal = 1 + insets.left + insets.right
  const vertical = 1 + insets.top + insets.bottom
  return { left: insets.left / horizontal, top: insets.top / vertical, right: insets.right / horizontal, bottom: insets.bottom / vertical }
}
