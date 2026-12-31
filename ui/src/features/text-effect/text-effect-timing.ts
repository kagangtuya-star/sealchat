import { resolveEnterDelay, resolvePunctuationPauseExtra } from '../../components/chat/twinLayerPlayback'
import type { PerformanceEnterMode } from '../../utils/tiptap-performance-mark'
import type { TextEffectConfig } from './text-effect-config'

// Pure timing for one text playback. Nothing here schedules anything: the playback
// runtime owns start and stop, and the view turns these offsets into CSS delays.

export type TextEffectToken =
  | { kind: 'char', text: string, mode: PerformanceEnterMode, speed?: number }
  | { kind: 'now', text?: string }
  | { kind: 'delay', ms: number }
  | { kind: 'pause' }

/** Viewers cannot click through a pass-through layer, so "wait for click" becomes a short beat. */
export const TEXT_EFFECT_PAUSE_MS = 900
export const TEXT_EFFECT_APPEAR_MS = 160
export const TEXT_EFFECT_MAX_DELAY_MS = 10_000
export const TEXT_EFFECT_MIN_DURATION_MS = 300
export const TEXT_EFFECT_MAX_DURATION_MS = 30_000

const enterMotion: Partial<Record<PerformanceEnterMode, [base: number, step: number]>> = {
  typewriter: [140, 26], fade: [220, 34], rise: [240, 34], drop: [260, 34], zoom: [240, 30],
  tracking: [280, 36], flash: [260, 30], glitch: [280, 30], slam: [180, 22],
}
/** Same per-character durations as the chat performance styles. */
export const textEffectCharDuration = (mode: PerformanceEnterMode, speed = 5) => {
  const [base, step] = enterMotion[mode] ?? [420, 0]
  return base + (10 - Math.min(9, Math.max(1, speed))) * step
}

export interface TextEffectReveal {
  /** Start offset of every token. */
  at: number[]
  /** Offset at which the last character has finished appearing. */
  end: number
}

export const naturalTextEffectReveal = (tokens: TextEffectToken[]): TextEffectReveal => {
  let cursor = 0
  let end = 0
  const at = tokens.map((token) => {
    const start = cursor
    if (token.kind === 'char') {
      const step = resolveEnterDelay(token.mode, token.speed)
      cursor += step + resolvePunctuationPauseExtra(token.text, step)
      end = Math.max(end, start + textEffectCharDuration(token.mode, token.speed))
    } else if (token.kind === 'delay') {
      cursor += Math.min(TEXT_EFFECT_MAX_DELAY_MS, Math.max(0, token.ms || 0))
    } else if (token.kind === 'pause') {
      cursor += TEXT_EFFECT_PAUSE_MS
    } else {
      end = Math.max(end, start + TEXT_EFFECT_APPEAR_MS)
    }
    return start
  })
  return { at, end }
}

/** How long a finished text should stay up so it can be read. */
const readingTime = (tokens: TextEffectToken[]) => {
  let characters = 0
  for (const token of tokens) if ('text' in token && token.text) characters += Array.from(token.text).length
  return Math.min(6_000, Math.max(800, characters * 60))
}

export interface TextEffectTimeline {
  enterMs: number
  exitMs: number
  exitAt: number
  /** Where the character reveal begins; it overlaps the second half of the entrance. */
  revealAt: number
  /** 1 plays at the authored pace, smaller values compress it. */
  rate: number
  at: number[]
  revealEnd: number
  /** The authored pace does not fit before the exit. */
  overflow: boolean
}

export const resolveTextEffectPhases = (timing: TextEffectConfig['timing'], durationMs: number) => {
  const enter = timing.enter.effect === 'none' ? 0 : timing.enter.durationMs
  const exit = timing.exit.effect === 'none' ? 0 : timing.exit.durationMs
  // Leave at least a fifth of the playback for the text at rest.
  const factor = Math.min(1, (durationMs * 0.8) / Math.max(1, enter + exit))
  return { enterMs: Math.round(enter * factor), exitMs: Math.round(exit * factor) }
}

export const buildTextEffectTimeline = (
  tokens: TextEffectToken[], timing: TextEffectConfig['timing'], durationMs: number,
): TextEffectTimeline => {
  const { enterMs, exitMs } = resolveTextEffectPhases(timing, durationMs)
  const exitAt = durationMs - exitMs
  const natural = naturalTextEffectReveal(tokens)
  const revealAt = natural.end > 0 ? Math.round(enterMs * 0.5) : 0
  const room = Math.max(0, exitAt - revealAt)
  const hold = Math.min(readingTime(tokens), room * 0.35)
  const overflow = natural.end > room
  const rate = timing.mode === 'auto' && natural.end > room - hold ? (room - hold) / natural.end : 1
  return {
    enterMs,
    exitMs,
    exitAt,
    revealAt,
    rate,
    at: natural.at.map((value) => revealAt + value * rate),
    revealEnd: natural.end > 0 ? revealAt + natural.end * rate : 0,
    overflow,
  }
}

/** Duration at which the authored pace, both transitions and a comfortable read all fit. */
export const suggestTextEffectDuration = (tokens: TextEffectToken[], timing: TextEffectConfig['timing']) => {
  const enter = timing.enter.effect === 'none' ? 0 : timing.enter.durationMs
  const exit = timing.exit.effect === 'none' ? 0 : timing.exit.durationMs
  const reveal = naturalTextEffectReveal(tokens).end
  const wanted = Math.ceil((Math.max(enter, enter * 0.5 + reveal) + readingTime(tokens) + exit) / 100) * 100
  return {
    durationMs: Math.min(TEXT_EFFECT_MAX_DURATION_MS, Math.max(TEXT_EFFECT_MIN_DURATION_MS, wanted)),
    exceedsLimit: wanted > TEXT_EFFECT_MAX_DURATION_MS,
  }
}
