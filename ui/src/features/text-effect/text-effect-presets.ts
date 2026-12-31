import type { MediaFxMotionPreset } from '../media-fx/media-fx'
import type { TheaterEffectFrameBox } from '../../views/theater/effects/theater-effect-position'
import type { StageSceneOverlayBinding } from '../../views/theater/shared/stage-types'
import { createDefaultTextEffectConfig, normalizeTextEffectConfig, type TextEffectConfig, type TextEffectNode } from './text-effect-config'

// Starting points, not templates: applying one copies plain values into the draft and
// nothing remembers where they came from. The sample text only fills an untouched draft.

type Marks = NonNullable<TextEffectNode['marks']>
type Run = string | [text: string, look: { size?: number, color?: string, font?: string, bold?: boolean, perf?: Record<string, unknown> }] | { pause: true } | { delay: number }

const serif = '"Noto Serif CJK SC", "Source Han Serif SC", "Songti SC", STSong, SimSun, serif'
const kai = '"LXGW WenKai", "Kaiti SC", STKaiti, KaiTi, serif'
const mono = '"JetBrains Mono", "Cascadia Mono", Consolas, "Noto Sans Mono CJK SC", monospace'

const line = (...runs: Run[]): TextEffectNode => ({
  type: 'paragraph',
  content: runs.map((run) => {
    if (typeof run === 'string') return { type: 'text', text: run }
    if ('pause' in run) return { type: 'performanceCommand', attrs: { command: 'pause', value: null } }
    if ('delay' in run) return { type: 'performanceCommand', attrs: { command: 'delay', value: run.delay } }
    const [text, { size, color, font, bold, perf }] = run
    const marks: Marks = []
    if (size || color || font) marks.push({ type: 'textStyle', attrs: { ...(size ? { fontSize: `${size}px` } : {}), ...(color ? { color } : {}), ...(font ? { fontFamily: font } : {}) } })
    if (bold) marks.push({ type: 'bold' })
    if (perf) marks.push({ type: 'performance', attrs: perf })
    return { type: 'text', text, ...(marks.length ? { marks } : {}) }
  }),
})
const doc = (...content: TextEffectNode[]): TextEffectNode => ({ type: 'doc', content })

type Patch<T> = { [K in keyof T]?: T[K] extends (string | number | boolean | null) ? T[K] : Partial<T[K]> }

export interface TextEffectPreset {
  id: string
  name: string
  hint: string
  durationMs: number
  frame: TheaterEffectFrameBox
  sample: TextEffectNode
  layout?: Partial<TextEffectConfig['layout']>
  timing: Partial<TextEffectConfig['timing']>
  motion?: { preset: MediaFxMotionPreset, intensity: number, durationMs: number }
  style?: Patch<TextEffectConfig['style']>
  backdrop?: Partial<TextEffectConfig['backdrop']>
  companion?: { effectId: string, opacity?: number, params?: StageSceneOverlayBinding['params'], area: 'frame' | 'screen', depth: 'back' | 'front' }
}

export const textEffectPresets: TextEffectPreset[] = [
  {
    id: 'chapter', name: '章节标题', hint: '缓慢放大 · 光尘', durationMs: 5000,
    frame: { x: 960, y: 500, width: 1500, height: 460 },
    sample: doc(line(['第一幕', { size: 52, color: '#d6c49a', font: kai }]), line(['雨夜', { size: 180, color: '#ffffff', font: serif, bold: true }])),
    layout: { letterSpacing: 0.18, lineHeight: 1.25 },
    timing: { enter: { effect: 'zoom', durationMs: 1400 }, exit: { effect: 'blur', durationMs: 1100 } },
    style: { glow: { size: 26, color: 'rgba(214, 196, 154, 0.45)' }, shadow: { x: 0, y: 6, blur: 26, color: 'rgba(0, 0, 0, 0.85)' } },
    backdrop: { vignette: 0.6, dim: 0.22 },
    companion: { effectId: 'environment.dust', area: 'screen', depth: 'back' },
  },
  {
    id: 'subtitle', name: '电影字幕', hint: '黑边 · 逐字', durationMs: 6000,
    frame: { x: 960, y: 880, width: 1560, height: 150 },
    sample: doc(line(['「那一晚，没有人听见钟声。」', { perf: { enterMode: 'fade', enterSpeed: 6 } }])),
    layout: { fontSize: 50, padding: 12, letterSpacing: 0.06, valign: 'middle' },
    timing: { enter: { effect: 'fade', durationMs: 500 }, exit: { effect: 'fade', durationMs: 600 } },
    style: { color: '#f8fafc', stroke: { width: 3, color: 'rgba(0, 0, 0, 0.7)' }, shadow: { x: 0, y: 2, blur: 6, color: '#000000' } },
    backdrop: { letterbox: 0.115 },
  },
  {
    id: 'whisper', name: '恐怖低语', hint: '停顿 · 颤抖红光', durationMs: 9000,
    frame: { x: 960, y: 560, width: 1300, height: 420 },
    sample: doc(
      line(['你听见了……', { size: 66, color: '#c7ced8', font: kai, perf: { enterMode: 'blur', enterSpeed: 4, toneIntensity: -1 } }]),
      line({ pause: true }, ['有什么东西', { size: 66, color: '#c7ced8', font: kai, perf: { enterMode: 'fade', enterSpeed: 4 } }],
        ['正在呼唤你的名字', { size: 78, color: '#ef2b2b', font: kai, perf: { enterMode: 'blur', enterSpeed: 3, effect: 'shake' } }]),
    ),
    layout: { letterSpacing: 0.08, lineHeight: 1.6 },
    timing: { enter: { effect: 'blur', durationMs: 1500 }, exit: { effect: 'blur', durationMs: 1500 } },
    motion: { preset: 'drift', intensity: 0.4, durationMs: 9000 },
    style: { glow: { size: 22, color: 'rgba(150, 12, 12, 0.6)' }, shadow: { x: 0, y: 0, blur: 22, color: '#000000' } },
    backdrop: { dim: 0.45, vignette: 0.95 },
    companion: { effectId: 'environment.smoke', opacity: 0.55, area: 'screen', depth: 'back' },
  },
  {
    id: 'divine', name: '神明降临', hint: '圣光 · 自上而下', durationMs: 7000,
    frame: { x: 960, y: 430, width: 1500, height: 520 },
    sample: doc(line(['圣  光  昭  临', { size: 150, color: '#fff3c4', font: serif, bold: true }]), line(['凡人，抬起你的头。', { size: 50, color: '#f5e6b8', font: kai, perf: { enterMode: 'rise', enterSpeed: 4 } }])),
    timing: { enter: { effect: 'sink', durationMs: 1800 }, exit: { effect: 'rise', durationMs: 1300 } },
    motion: { preset: 'float', intensity: 0.3, durationMs: 6500 },
    style: {
      glow: { size: 60, color: 'rgba(255, 214, 110, 0.85)' }, shadow: { x: 0, y: 4, blur: 14, color: 'rgba(92, 52, 0, 0.8)' },
      sweep: { strength: 0.75, color: '#ffffff', durationMs: 3600 },
    },
    backdrop: { dim: 0.3, vignette: 0.45 },
    companion: { effectId: 'magic.holy', area: 'screen', depth: 'back' },
  },
  {
    id: 'battle', name: '战斗开始', hint: '砸落 · 横幅火花', durationMs: 3600,
    frame: { x: 960, y: 540, width: 1920, height: 330 },
    sample: doc(line(['战斗开始', { size: 190, color: '#fff7ed', bold: true }])),
    layout: { letterSpacing: 0.12, padding: 30 },
    timing: { enter: { effect: 'slam', durationMs: 620 }, exit: { effect: 'push', durationMs: 420 } },
    style: { stroke: { width: 8, color: '#7f1d1d' }, shadow: { x: 0, y: 10, blur: 0, color: '#450a0a' }, sweep: { strength: 0.8, color: '#fde68a', durationMs: 1800 } },
    backdrop: { surface: 'banner', color: '#5f0f0f', opacity: 0.9, ornament: 'lines', accent: '#f59e0b' },
    companion: { effectId: 'environment.sparks', area: 'screen', depth: 'front' },
  },
  {
    id: 'critical', name: '暴击', hint: '冲击 · 震动', durationMs: 1800,
    frame: { x: 1010, y: 500, width: 1200, height: 520 },
    sample: doc(line(['暴击！', { size: 200, color: '#fde047', bold: true, perf: { effect: 'pulse' } }])),
    layout: { scale: 1.5, padding: 20 },
    timing: { enter: { effect: 'impact', durationMs: 420 }, exit: { effect: 'zoom', durationMs: 260 } },
    motion: { preset: 'shake', intensity: 0.35, durationMs: 420 },
    style: { stroke: { width: 12, color: '#b91c1c' }, shadow: { x: 10, y: 12, blur: 0, color: '#1c0505' }, glow: { size: 40, color: 'rgba(251, 146, 60, 0.9)' } },
    companion: { effectId: 'special.flash', opacity: 0.35, area: 'screen', depth: 'back' },
  },
  {
    id: 'sanity', name: '理智丧失', hint: '色差 · 错位', durationMs: 6500,
    frame: { x: 960, y: 540, width: 1500, height: 620 },
    sample: doc(
      line(['理智', { size: 130, color: '#e9d5ff', bold: true, perf: { effect: 'wobble' } }], ['  −7', { size: 180, color: '#f43f5e', bold: true, perf: { effect: 'glitch', enterMode: 'glitch', enterSpeed: 3 } }]),
      line(['墙壁正在呼吸，而你数不清自己有几只手。', { size: 48, color: '#d8b4fe', font: kai, perf: { effect: 'wave', enterMode: 'tracking', enterSpeed: 7 } }]),
    ),
    timing: { enter: { effect: 'glitch', durationMs: 900 }, exit: { effect: 'glitch', durationMs: 700 } },
    motion: { preset: 'breathe', intensity: 0.7, durationMs: 2600 },
    style: { chroma: 7, shadow: { x: 0, y: 0, blur: 30, color: 'rgba(59, 7, 100, 0.9)' } },
    backdrop: { dim: 0.35, vignette: 0.9 },
    companion: { effectId: 'magic.psychic', opacity: 0.7, area: 'screen', depth: 'back' },
  },
  {
    id: 'alert', name: '系统警告', hint: '面板 · 打字', durationMs: 5000,
    frame: { x: 960, y: 230, width: 1100, height: 260 },
    sample: doc(
      line(['WARNING', { size: 74, color: '#f87171', font: mono, bold: true, perf: { effect: 'blink' } }]),
      line(['> 检测到未授权的入侵行为_', { size: 40, color: '#fecaca', font: mono, perf: { enterMode: 'typewriter', enterSpeed: 8 } }]),
    ),
    layout: { align: 'left', padding: 44, lineHeight: 1.4 },
    timing: { enter: { effect: 'wipe-x', durationMs: 450 }, exit: { effect: 'wipe-y', durationMs: 320 } },
    style: { glow: { size: 16, color: 'rgba(248, 113, 113, 0.6)' }, shadow: { x: 0, y: 0, blur: 0, color: '#000000' } },
    backdrop: { surface: 'panel', color: '#1a0707', opacity: 0.88, radius: 4, ornament: 'corners', accent: '#ef4444' },
  },
  {
    id: 'spell', name: '魔法咏唱', hint: '霓虹 · 奥术', durationMs: 7500,
    frame: { x: 960, y: 600, width: 1400, height: 520 },
    sample: doc(
      line(['星辰为证，以吾之名——', { size: 56, color: '#ddd6fe', font: kai, perf: { enterMode: 'rise', enterSpeed: 5, effect: 'float' } }]),
      line({ delay: 500 }, ['群星坠落', { size: 150, color: '#ffffff', font: serif, bold: true, perf: { enterMode: 'zoom', enterSpeed: 3 } }]),
    ),
    timing: { enter: { effect: 'fade', durationMs: 700 }, exit: { effect: 'zoom', durationMs: 700 } },
    style: { neon: { size: 18, color: '#7c3aed' }, shadow: { x: 0, y: 0, blur: 0, color: '#000000' } },
    backdrop: { dim: 0.28 },
    companion: { effectId: 'magic.arcane', area: 'screen', depth: 'back' },
  },
  {
    id: 'memory', name: '记忆浮现', hint: '朦胧 · 飘花', durationMs: 9000,
    frame: { x: 700, y: 560, width: 1080, height: 460 },
    sample: doc(
      line(['那年的樱花，', { size: 64, color: '#ffe4ec', font: kai, perf: { enterMode: 'blur', enterSpeed: 5 } }]),
      line({ delay: 400 }, ['开得比往年都早。', { size: 64, color: '#ffe4ec', font: kai, perf: { enterMode: 'blur', enterSpeed: 5 } }]),
    ),
    layout: { align: 'left', lineHeight: 1.8, letterSpacing: 0.1 },
    timing: { enter: { effect: 'blur', durationMs: 2000 }, exit: { effect: 'afterimage', durationMs: 1800 } },
    motion: { preset: 'drift', intensity: 0.25, durationMs: 11000 },
    style: { glow: { size: 30, color: 'rgba(251, 207, 232, 0.6)' }, shadow: { x: 0, y: 2, blur: 14, color: 'rgba(80, 30, 50, 0.75)' } },
    backdrop: { surface: 'gradient', color: '#3b1f2e', opacity: 0.6 },
    companion: { effectId: 'environment.petals', area: 'screen', depth: 'front' },
  },
  {
    id: 'location', name: '地点揭示', hint: '左下 · 横向揭幕', durationMs: 5500,
    frame: { x: 520, y: 850, width: 880, height: 250 },
    sample: doc(line(['灰港 · 旧码头', { size: 92, color: '#f8fafc', font: serif, bold: true }]), line(['十月十七日  23:40', { size: 38, color: '#94d2e6', perf: { enterMode: 'typewriter', enterSpeed: 7 } }])),
    layout: { align: 'left', padding: 36, letterSpacing: 0.04 },
    timing: { enter: { effect: 'wipe-x', durationMs: 1100 }, exit: { effect: 'slide-left', durationMs: 700 } },
    backdrop: { surface: 'gradient', color: '#031018', opacity: 0.75, ornament: 'lines', accent: '#94d2e6' },
    companion: { effectId: 'weather.mist', opacity: 0.6, area: 'screen', depth: 'back' },
  },
  {
    id: 'finale', name: '终幕', hint: '压黑 · 纵向展开', durationMs: 10000,
    frame: { x: 960, y: 540, width: 1500, height: 620 },
    sample: doc(line(['终', { size: 200, color: '#e8d9b0', font: serif, bold: true }]), line({ delay: 900 }, ['感谢各位调查员的陪伴', { size: 46, color: '#a8a29e', font: serif, perf: { enterMode: 'fade', enterSpeed: 4 } }])),
    layout: { lineHeight: 1.7, letterSpacing: 0.14 },
    timing: { enter: { effect: 'wipe-y', durationMs: 2200 }, exit: { effect: 'fade', durationMs: 2000 } },
    motion: { preset: 'zoom', intensity: 0.2, durationMs: 12000 },
    style: { shadow: { x: 0, y: 0, blur: 30, color: '#000000' }, sweep: { strength: 0.45, color: '#fff7dc', durationMs: 5000 } },
    backdrop: { dim: 0.88, letterbox: 0.1 },
  },
]

/** Everything but the document comes from the preset; the backdrop image and custom template are kept as well. */
export const applyTextEffectPreset = (
  current: TextEffectConfig, preset: TextEffectPreset, createBinding: (effectId: string) => StageSceneOverlayBinding,
): TextEffectConfig => {
  const base = createDefaultTextEffectConfig()
  const { companion, motion } = preset
  return normalizeTextEffectConfig({
    ...base,
    doc: current.doc,
    customTemplateId: current.customTemplateId,
    layout: { ...base.layout, ...preset.layout },
    timing: { ...base.timing, ...preset.timing },
    motion: motion ? { ...motion, loop: true } : base.motion,
    style: {
      ...base.style, ...preset.style,
      sweep: { ...base.style.sweep, ...preset.style?.sweep },
    },
    backdrop: { ...base.backdrop, ...preset.backdrop, image: current.backdrop.image, imageOpacity: current.backdrop.imageOpacity },
    companion: companion ? {
      area: companion.area,
      depth: companion.depth,
      effect: (() => {
        const binding = createBinding(companion.effectId)
        return { ...binding, opacity: companion.opacity ?? binding.opacity, params: { ...binding.params, ...companion.params } }
      })(),
    } : null,
  })
}
