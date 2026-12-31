import { normalizeTheaterSequence, type TheaterSequence } from '@/views/theater/sequences/theater-sequence-types'
import { normalizeStageSequenceSteps, STAGE_SEQUENCE_MAX_STEPS } from '@/views/theater/shared/stage-actions'
import type { StageSequenceStep } from '@/views/theater/shared/stage-types'
import type { WorldGlassPreset } from '@/composables/useWorldGlassBackground'
import type { ParticlePreset } from '@/features/scene-overlay/particles'
import type { ScreenDraft } from '@/features/screen-drawing/types'
import type { WorldPresentationConfig } from './world-presentation-config'
import { theaterEffectConfigFromObject } from '@/views/theater/effects/theater-effect-types'

export function effectTargets(effects: WorldPresentationConfig['effects']) {
  return effects.map(e => ({
    label: e.name, value: e.id, disabled: !e.visible,
    text: theaterEffectConfigFromObject(e).kind === 'text',
  }))
}

export const layers = ['background', 'foreground', 'particles', 'board'] as const
export type Layer = typeof layers[number]
export const labels = {
  template: '演出模板', background: '玻璃背景', foreground: '玻璃前景', particles: '粒子特效',
  board: '屏幕画板', effect: '特效', sequence: '序列', wait: '等待',
}
export type ResourceKind = Exclude<keyof typeof labels, 'wait'>
export type StepKind = Exclude<keyof typeof labels, 'sequence'>
export type Mode = 'keep' | 'set' | 'off' | 'default'
export interface Selection { mode: Mode; presetId?: string }
export interface Composition {
  id: string
  name: string
  enabled: boolean
  layers: Record<Layer, Selection>
  transitionMs: number
  entryEffects: { effectId: string; delayMs: number }[]
}
export interface Catalog {
  background: WorldGlassPreset[]
  foreground: WorldGlassPreset[]
  particles: ParticlePreset[]
  board: ScreenDraft[]
}
export interface Choice {
  kind: StepKind
  mode: Exclude<Mode, 'keep'> | 'wait' | 'stop'
  targetId: string
  transitionMs: number
}
export type WorldStep = Omit<StageSequenceStep, 'action'> & {
  disabled?: boolean
  action: StageSequenceStep['action'] | { type: 'presentation.apply'; payload: Choice }
}
export type WorldSequence = Omit<TheaterSequence, 'steps'> & { steps: WorldStep[]; allowLiveChanges?: boolean }
export type SceneLayers = { [K in Layer]?: Selection & { source: string; execution: string; preset?: Catalog[K][number] } }
export interface Progress { id: string; step: number; total: number; paused: boolean }
export interface Scene {
  worldId: string
  channelId: string
  revision: number
  templateId?: string
  adjusted?: boolean
  transitionMs: number
  layers: SceneLayers
  progress?: Progress
}

const record = (v: unknown): Record<string, unknown> =>
  v && typeof v === 'object' && !Array.isArray(v) ? v as Record<string, unknown> : {}
const text = (v: unknown) => typeof v === 'string' ? Array.from(v.trim()).slice(0, 128).join('') : ''
const ms = (v: unknown, max = 60000) => typeof v === 'number' && Number.isFinite(v) ? Math.max(0, Math.min(max, Math.round(v))) : 0
export const isLayer = (v: unknown): v is Layer => layers.some(k => k === v)
export const layerRecord = <T>(make: (key: Layer) => T): Record<Layer, T> => ({
  background: make('background'), foreground: make('foreground'), particles: make('particles'), board: make('board'),
})
export function composition(input: unknown): Composition {
  const raw = record(input)
  return {
    id: text(raw.id), name: text(raw.name) || '未命名模板', enabled: raw.enabled !== false,
    transitionMs: ms(raw.transitionMs, 5000),
    layers: layerRecord<Selection>(key => {
      const { mode, presetId } = record(record(raw.layers)[key])
      return mode === 'set' ? { mode, presetId: text(presetId) } : { mode: mode === 'off' || mode === 'default' ? mode : 'keep' }
    }),
    entryEffects: (Array.isArray(raw.entryEffects) ? raw.entryEffects : []).slice(0, 16).map(item => ({
      effectId: text(record(item).effectId), delayMs: ms(record(item).delayMs),
    })),
  }
}

export function worldStep(input: unknown): WorldStep | null {
  const raw = record(input)
  const disabled = raw.disabled === true ? { disabled: true } : {}
  const action = record(raw.action)
  if (action.type !== 'presentation.apply') {
    const step = normalizeStageSequenceSteps([input])[0]
    return step && ['effect.play', 'object.trigger', 'scene.apply'].includes(step.action.type) ? { ...step, ...disabled } : null
  }
  const id = text(raw.id)
  const timing = record(raw.timing)
  const { kind, mode, targetId, transitionMs } = record(action.payload)
  if (!id || !(isLayer(kind) || kind === 'template' || kind === 'wait' || kind === 'effect')) return null
  if (!(mode === 'set' || mode === 'off' || mode === 'default' || mode === 'wait' || mode === 'stop')) return null
  return {
    id, sceneId: text(raw.sceneId) || null, ...disabled,
    timing: timing.mode === 'delay' ? { mode: 'delay', delayMs: ms(timing.delayMs) }
      : { mode: timing.mode === 'sync' ? 'sync' : 'after' },
    action: { type: 'presentation.apply', payload: { kind, mode, targetId: text(targetId), transitionMs: ms(transitionMs, 5000) } },
  }
}

export function worldSequence(input: unknown): WorldSequence | null {
  const raw = record(input)
  const sequence = normalizeTheaterSequence({ ...raw, steps: [] })
  if (!sequence) return null
  const ids = new Set<string>()
  const steps: WorldStep[] = []
  for (const item of Array.isArray(raw.steps) ? raw.steps : []) {
    const step = worldStep(item)
    if (!step || ids.has(step.id)) continue
    steps.push(step)
    ids.add(step.id)
    if (steps.length >= STAGE_SEQUENCE_MAX_STEPS) break
  }
  return { ...sequence, steps, ...(raw.allowLiveChanges === true ? { allowLiveChanges: true } : {}) }
}

export function uniqueItems<T extends { id: string }>(input: unknown, normalize: (item: unknown) => T | null) {
  const items = new Map<string, T>()
  for (const raw of Array.isArray(input) ? input : []) {
    const item = normalize(raw)
    if (item?.id && !items.has(item.id)) items.set(item.id, item)
    if (items.size === 64) break
  }
  return [...items.values()]
}

export function choiceOf(step: WorldStep): Choice | null {
  if (step.sceneId) return null
  if (step.action.type === 'presentation.apply') return step.action.payload
  if (step.action.type === 'effect.play') return { kind: 'effect', mode: 'set', targetId: step.action.payload.effectId, transitionMs: 0 }
  return null
}

export function actionOf(choice: Choice): WorldStep['action'] {
  return choice.kind === 'effect' && choice.mode === 'set'
    ? { type: 'effect.play', payload: { effectId: choice.targetId } }
    : { type: 'presentation.apply', payload: choice }
}

export function templateIssue(t: Composition, config: WorldPresentationConfig, catalog?: Catalog) {
  if (!t.enabled) return '已停用'
  if (!t.entryEffects.length && layers.every(k => t.layers[k].mode === 'keep')) return '未配置效果'
  for (const k of layers) {
    const l = t.layers[k]
    if (l.mode === 'set' && (!l.presetId || (catalog && !catalog[k].some(p => p.id === l.presetId)))) return `${labels[k]}已失效`
  }
  return t.entryEffects.some(e => !config.effects.some(f => f.id === e.effectId && f.visible)) ? '入场特效已失效' : ''
}

export function sequenceIssue(s: WorldSequence, config: WorldPresentationConfig, catalog?: Catalog) {
  if (!s.enabled) return '已停用'
  const writes = new Set<Layer>()
  let playable = false
  for (const step of s.steps) {
    const choice = choiceOf(step)
    if (!choice || step.disabled) continue
    if (step.timing.mode !== 'sync') writes.clear()
    const { kind, targetId, mode } = choice
    if (kind === 'wait') continue
    playable = true
    let keys: readonly Layer[] = []
    if (kind === 'template') {
      const t = config.templates?.find(item => item.id === targetId)
      if (mode === 'set' && (!t || templateIssue(t, config, catalog))) return '模板已失效'
      keys = mode === 'default' ? layers : layers.filter(k => t?.layers[k].mode !== 'keep')
    } else if (kind === 'effect') {
      if (!config.effects.some(e => e.id === targetId && e.visible)) return '特效已失效'
    } else {
      if (mode === 'set' && (!targetId || (catalog && !catalog[kind].some(p => p.id === targetId)))) return `${labels[kind]}已失效`
      keys = [kind]
    }
    for (const key of keys) {
      if (writes.has(key)) return `同时切换了两次${labels[key]}`
      writes.add(key)
    }
  }
  return playable ? '' : '没有可执行的步骤'
}
