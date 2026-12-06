import {
  createDefaultTheaterPresentation,
  normalizeTheaterPresentation,
  resolveTheaterPresentation,
  type ResolvedTheaterPresentation,
} from '../../../types/theaterPresentation'
import type { ChatCharactersSnapshotPayload } from '../bridge/theater-bridge-protocol'
import { hasPerformanceContent } from '../../../utils/tiptap-performance-parser'
import { resolvePunctuationPauseExtra } from '../../../components/chat/twinLayerPlayback'
import {
  createTheaterDialogueQueueState,
  getTheaterDialogueTextLength,
  isTheaterDialogueTyping,
  reduceTheaterDialogueQueue,
  type TheaterDialogueMessage,
  type TheaterDialogueQueueState,
} from '../bridge/theater-dialogue-queue'
import { logTheaterDialogueDebug } from '../bridge/theater-bridge-debug'

export const THEATER_DIALOGUE_DEFAULT_CHARACTERS_PER_SECOND = 10
export const THEATER_DIALOGUE_HOLD_MS = 1_500

export type TheaterDialoguePlaybackPhase = 'idle' | 'typing' | 'hold'

export interface TheaterDialogueRuntimeSnapshot {
  queue: TheaterDialogueQueueState
  phase: TheaterDialoguePlaybackPhase
  reducedMotion: boolean
}

export interface TheaterDialogueRuntimeController {
  getSnapshot(): TheaterDialogueRuntimeSnapshot
  subscribe(listener: (snapshot: TheaterDialogueRuntimeSnapshot) => void): () => void
  completeCurrent(messageId?: string): void
  skip(): void
  close(): void
  setReducedMotion(value: boolean): void
  setCharactersPerSecond(value: number): void
  setPlaybackPaused(paused: boolean, settledPortraitKey?: string, messageId?: string): void
}
interface TheaterDialogueScheduler {
  setTimeout(callback: () => void, delayMs: number): ReturnType<typeof setTimeout>
  clearTimeout(timer: ReturnType<typeof setTimeout>): void
}

interface TheaterDialogueRuntimeOptions {
  reducedMotion?: boolean
  scheduler?: TheaterDialogueScheduler
  shouldPauseBeforeCurrent?: (
    message: TheaterDialogueMessage,
    reducedMotion: boolean,
  ) => boolean
}

const defaultScheduler: TheaterDialogueScheduler = {
  setTimeout: (callback, delayMs) => globalThis.setTimeout(callback, delayMs),
  clearTimeout: (timer) => globalThis.clearTimeout(timer),
}

const snapshotDialogueQueue = (queue: TheaterDialogueQueueState): TheaterDialogueQueueState => ({
  current: queue.current ? { ...queue.current } : null,
  waiting: queue.waiting.map((item) => ({ ...item })),
  recentMessageIds: [...queue.recentMessageIds],
  lastSequence: queue.lastSequence,
  dismissedThroughSequence: queue.dismissedThroughSequence,
})

export const getTheaterDialogueTypingDuration = (
  characterCount: number,
  charactersPerSecond = THEATER_DIALOGUE_DEFAULT_CHARACTERS_PER_SECOND,
) => {
  if (characterCount <= 0) return 0
  const speed = Number.isFinite(charactersPerSecond)
    ? Math.min(60, Math.max(1, charactersPerSecond))
    : THEATER_DIALOGUE_DEFAULT_CHARACTERS_PER_SECOND
  return characterCount / speed * 1_000
}

const getTheaterDialogueCharactersPerSecond = (message: TheaterDialogueMessage) => (
  message.actor.appearance.theaterPresentation?.dialogue.charactersPerSecond
  || THEATER_DIALOGUE_DEFAULT_CHARACTERS_PER_SECOND
)

export const hasTheaterDialoguePerformanceContent = (
  message: TheaterDialogueMessage | null | undefined,
) => Boolean(
  message?.hasPerformanceContent
  || (message?.contentRichText && hasPerformanceContent(message.contentRichText)),
)

export const resolveTheaterDialoguePresentation = (
  message: TheaterDialogueMessage | null | undefined,
  snapshot?: ChatCharactersSnapshotPayload | null,
): ResolvedTheaterPresentation => {
  if (message?.actor.appearance.theaterPresentation) {
    return normalizeTheaterPresentation(message.actor.appearance.theaterPresentation)
  }
  const character = snapshot?.characters.find((item) => item.identityId === message?.actor.identityId)
  if (!character) return createDefaultTheaterPresentation()

  let presentation = character.baseAppearance.theaterPresentation || null
  if (character.activeVariantId === message?.actor.variantId) {
    presentation = character.resolvedAppearance.theaterPresentation || presentation
  } else if (message?.actor.variantId) {
    const variant = character.variants.find((item) => item.variantId === message.actor.variantId)
    const patch = variant?.appearancePatch.theaterPresentation
    if (patch !== undefined) presentation = resolveTheaterPresentation(presentation, patch)
  }
  return presentation ? normalizeTheaterPresentation(presentation) : createDefaultTheaterPresentation()
}

export class TheaterDialogueRuntime {
  private queue = createTheaterDialogueQueueState()
  private phase: TheaterDialoguePlaybackPhase = 'idle'
  private reducedMotion: boolean
  private readonly scheduler: TheaterDialogueScheduler
  private timer: ReturnType<typeof setTimeout> | null = null
  private timerGeneration = 0
  private disposed = false
  private charactersPerSecond: number | null = null
  private playbackPaused = false
  private readonly shouldPauseBeforeCurrent: TheaterDialogueRuntimeOptions['shouldPauseBeforeCurrent']
  private readonly listeners = new Set<(snapshot: TheaterDialogueRuntimeSnapshot) => void>()

  constructor(options: TheaterDialogueRuntimeOptions = {}) {
    this.reducedMotion = options.reducedMotion === true
    this.scheduler = options.scheduler || defaultScheduler
    this.shouldPauseBeforeCurrent = options.shouldPauseBeforeCurrent
  }

  getSnapshot = (): TheaterDialogueRuntimeSnapshot => ({
    queue: snapshotDialogueQueue(this.queue),
    phase: this.phase,
    reducedMotion: this.reducedMotion,
  })

  /** Transfer playback ownership without replaying completed IDs or timers. */
  takeSnapshot = (): TheaterDialogueRuntimeSnapshot => {
    const snapshot = this.getSnapshot()
    this.close()
    return snapshot
  }

  restoreSnapshot = (snapshot: TheaterDialogueRuntimeSnapshot) => {
    if (this.disposed) return
    this.clearTimer()
    this.playbackPaused = false
    this.queue = snapshotDialogueQueue(snapshot.queue)
    this.phase = snapshot.phase
    this.armCurrent()
  }

  subscribe = (listener: (snapshot: TheaterDialogueRuntimeSnapshot) => void) => {
    this.listeners.add(listener)
    listener(this.getSnapshot())
    return () => { this.listeners.delete(listener) }
  }

  created = (message: TheaterDialogueMessage) => {
    if (this.disposed) return
    const previousCurrentId = this.queue.current?.message.messageId
    const next = reduceTheaterDialogueQueue(this.queue, { type: 'created', message: structuredClone(message) })
    if (next === this.queue) return
    this.queue = next
    this.debug('created', {
      messageId: message.messageId,
      textLength: getTheaterDialogueTextLength(message),
      hasPerformanceContent: hasTheaterDialoguePerformanceContent(message),
    })
    if (this.queue.current?.message.messageId !== previousCurrentId) this.startCurrent()
    else {
      this.emit()
      if (this.phase === 'hold') this.scheduleAfterHold()
    }
  }

  /** Replace a replay line without publishing an intermediate empty queue. */
  replaceCurrent = (message: TheaterDialogueMessage, completed = false) => {
    if (this.disposed) return
    this.clearTimer()
    this.playbackPaused = false
    const sequence = this.queue.lastSequence + 1
    const frozenMessage = structuredClone(message)
    this.queue = {
      ...createTheaterDialogueQueueState(),
      current: {
        sequence,
        message: frozenMessage,
        revealedCharacters: completed ? getTheaterDialogueTextLength(frozenMessage) : 0,
      },
      lastSequence: sequence,
      recentMessageIds: [message.messageId],
    }
    if (completed) this.armCurrent()
    else this.startCurrent()
  }

  updated = (message: TheaterDialogueMessage) => {
    if (this.disposed) return
    const next = reduceTheaterDialogueQueue(this.queue, { type: 'updated', message: structuredClone(message) })
    if (next === this.queue) return
    const currentChanged = next.current?.message.messageId === message.messageId
    this.queue = next
    if (currentChanged) this.armCurrent()
    else this.emit()
  }

  removed = (messageId: string) => {
    if (this.disposed) return
    const previousCurrentId = this.queue.current?.message.messageId
    const next = reduceTheaterDialogueQueue(this.queue, { type: 'removed', messageId })
    if (next === this.queue) return
    this.queue = next
    if (previousCurrentId === messageId) this.startCurrent()
    else this.emit()
  }

  completeCurrent = (messageId?: string) => {
    if (this.disposed || !this.queue.current) return
    if (messageId && this.queue.current.message.messageId !== messageId) {
      this.debug('complete.ignored-stale', { messageId, currentMessageId: this.queue.current.message.messageId })
      return
    }
    this.debug('complete', { messageId: this.queue.current.message.messageId })
    this.queue = reduceTheaterDialogueQueue(this.queue, { type: 'complete-current' })
    this.phase = 'hold'
    this.clearTimer()
    this.emit()
    this.scheduleAfterHold()
  }

  skip = () => {
    if (this.disposed) return
    const previousCurrentId = this.queue.current?.message.messageId
    const wasTyping = isTheaterDialogueTyping(this.queue.current)
    this.debug('skip', { messageId: previousCurrentId, wasTyping, waitingCount: this.queue.waiting.length })
    this.queue = reduceTheaterDialogueQueue(this.queue, { type: 'skip' })
    if (!this.queue.current) {
      this.phase = 'idle'
      this.clearTimer()
      this.emit()
      return
    }
    if (this.queue.current.message.messageId !== previousCurrentId) {
      this.startCurrent()
      return
    }
    if (wasTyping) {
      this.phase = 'hold'
      this.clearTimer()
      this.emit()
      this.scheduleAfterHold()
      return
    }
    this.emit()
  }

  close = () => {
    if (this.disposed) return
    this.playbackPaused = false
    this.queue = reduceTheaterDialogueQueue(this.queue, { type: 'close' })
    this.phase = 'idle'
    this.clearTimer()
    this.emit()
  }

  setReducedMotion = (reducedMotion: boolean) => {
    if (this.disposed || this.reducedMotion === reducedMotion) return
    this.reducedMotion = reducedMotion
    this.emit()
  }

  setCharactersPerSecond = (charactersPerSecond: number) => {
    const normalized = Number.isFinite(charactersPerSecond)
      ? Math.min(60, Math.max(1, charactersPerSecond))
      : THEATER_DIALOGUE_DEFAULT_CHARACTERS_PER_SECOND
    if (this.disposed || this.charactersPerSecond === normalized) return
    this.charactersPerSecond = normalized
    if (this.phase === 'typing') this.armCurrent()
  }

  setPlaybackPaused = (paused: boolean, _settledPortraitKey?: string, messageId?: string) => {
    if (messageId && this.queue.current?.message.messageId !== messageId) return
    if (this.disposed || this.playbackPaused === paused) return
    this.playbackPaused = paused
    if (paused) {
      if (this.phase === 'typing') this.clearTimer()
      return
    }
    if (this.phase === 'typing' && this.queue.current) this.armCurrent()
  }

  reset = () => {
    if (this.disposed) return
    this.playbackPaused = false
    this.queue = reduceTheaterDialogueQueue(this.queue, { type: 'reset' })
    this.phase = 'idle'
    this.clearTimer()
    this.emit()
  }

  dispose = () => {
    if (this.disposed) return
    this.playbackPaused = false
    this.clearTimer()
    this.queue = createTheaterDialogueQueueState()
    this.phase = 'idle'
    this.disposed = true
    this.listeners.clear()
  }

  private startCurrent() {
    this.clearTimer()
    const current = this.queue.current
    if (!current) {
      this.phase = 'idle'
      this.emit()
      return
    }
    const startedCurrent = { ...current, revealedCharacters: 0 }
    this.queue = {
      ...this.queue,
      current: startedCurrent,
    }
    if (this.shouldPauseBeforeCurrent) {
      this.playbackPaused = this.shouldPauseBeforeCurrent(
        startedCurrent.message,
        this.reducedMotion,
      )
    }
    this.debug('start', { messageId: startedCurrent.message.messageId })
    this.armCurrent()
  }

  private armCurrent() {
    this.clearTimer()
    const armGeneration = this.timerGeneration
    const current = this.queue.current
    if (!current) {
      this.phase = 'idle'
      this.emit()
      return
    }
    if (!isTheaterDialogueTyping(current)) {
      this.debug('hold', { messageId: current.message.messageId, reason: 'already-complete' })
      this.phase = 'hold'
      this.emit()
      this.scheduleAfterHold()
      return
    }
    this.phase = 'typing'
    this.emit()
    if (this.playbackPaused) {
      this.debug('playback.paused', { messageId: current.message.messageId })
      return
    }
    // A synchronous subscriber may release an existing gate and re-arm playback
    // during emit(); let that nested arm own the next timer.
    if (armGeneration !== this.timerGeneration) return
    if (hasTheaterDialoguePerformanceContent(current.message)) {
      this.debug('playback.delegated', { messageId: current.message.messageId })
      return
    }
    const length = getTheaterDialogueTextLength(current.message)
    const interval = getTheaterDialogueTypingDuration(
      length,
      this.charactersPerSecond ?? getTheaterDialogueCharactersPerSecond(current.message),
    ) / Math.max(1, length)
    const revealedText = Array.from(current.message.contentText)
    const previousCharacter = current.revealedCharacters > 0
      ? revealedText[current.revealedCharacters - 1]
      : ''
    const punctuationPause = resolvePunctuationPauseExtra(previousCharacter, interval)
    this.schedule(() => {
      if (!this.queue.current) return
      this.queue = reduceTheaterDialogueQueue(this.queue, {
        type: 'reveal',
        characterCount: this.queue.current.revealedCharacters + 1,
      })
      if (isTheaterDialogueTyping(this.queue.current)) this.armCurrent()
      else {
        this.phase = 'hold'
        this.emit()
        this.scheduleAfterHold()
      }
    }, interval + punctuationPause)
  }

  private scheduleAfterHold() {
    if (!this.queue.current || this.queue.waiting.length === 0 || this.timer !== null) return
    const messageId = this.queue.current.message.messageId
    this.debug('hold.scheduled', { messageId, delayMs: THEATER_DIALOGUE_HOLD_MS, waitingCount: this.queue.waiting.length })
    this.schedule(() => {
      if (this.queue.current?.message.messageId !== messageId) return
      this.debug('hold.elapsed', { messageId, waitingCount: this.queue.waiting.length })
      this.queue = reduceTheaterDialogueQueue(this.queue, { type: 'advance' })
      this.startCurrent()
    }, THEATER_DIALOGUE_HOLD_MS)
  }

  private schedule(callback: () => void, delayMs: number) {
    const generation = this.timerGeneration
    this.timer = this.scheduler.setTimeout(() => {
      this.timer = null
      if (this.disposed || generation !== this.timerGeneration) return
      callback()
    }, Math.max(0, delayMs))
  }

  private clearTimer() {
    this.timerGeneration += 1
    if (this.timer !== null) this.scheduler.clearTimeout(this.timer)
    this.timer = null
  }

  private emit() {
    if (this.disposed) return
    const snapshot = this.getSnapshot()
    this.listeners.forEach((listener) => listener(snapshot))
  }

  private debug(event: string, detail?: Record<string, unknown>) {
    logTheaterDialogueDebug(event, {
      phase: this.phase,
      currentMessageId: this.queue.current?.message.messageId || null,
      revealedCharacters: this.queue.current?.revealedCharacters ?? null,
      waitingCount: this.queue.waiting.length,
      ...detail,
    })
  }
}
