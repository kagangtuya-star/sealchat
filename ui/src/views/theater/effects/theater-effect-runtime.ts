import type { StageObject } from '../shared/stage-types'
import type { TheaterDialogueMessage } from '../bridge/theater-dialogue-queue'
import { rememberPresentationId, type PresentationMessageSource } from '../shared/presentation-message-source'
import { cloneStageData } from '../stage/stage-editing'
import { compareStageLayersBottomToTop } from '../stage/stage-layer-order'
import {
  isTheaterEffectObject,
  theaterEffectConfigFromObject,
  type TheaterEffectConfig,
} from './theater-effect-types'

export interface TheaterEffectPlayback {
  instanceId: string
  effectId: string
  triggerId?: string
  seed?: number
  expiresAt: number
  object: StageObject
  config: TheaterEffectConfig
  preview: boolean
}

export const hashTheaterEffectSeed = (triggerId: string): number => {
  let hash = 2166136261
  for (let i = 0; i < triggerId.length; i++) {
    hash ^= triggerId.charCodeAt(i)
    hash = Math.imul(hash, 16777619)
  }
  return hash >>> 0
}

export const stageTextScope = (channel: string, scene: string) =>
  `stage-auto:${hashTheaterEffectSeed(JSON.stringify([channel, scene]))}:`

export const stageTextTrigger = (channel: string, scene: string, ...parts: string[]) =>
  stageTextScope(channel, scene) + hashTheaterEffectSeed(JSON.stringify(parts)) + ':' + hashTheaterEffectSeed(JSON.stringify(parts.reverse()))

interface TheaterEffectScheduler {
  setTimeout(callback: () => void, delayMs: number): ReturnType<typeof setTimeout>
  clearTimeout(timer: ReturnType<typeof setTimeout>): void
  now(): number
}

interface TheaterEffectRuntimeOptions {
  messageSource?: PresentationMessageSource
  getObjects: () => StageObject[]
  scheduler?: TheaterEffectScheduler
  maximumActive?: number
  onStart?: (playback: TheaterEffectPlayback) => void
  // An authority may publish the result instead of starting playback locally.
  onMessageTrigger?: (effectId: string, messageId: string) => void
  // Stage text uses the scene sequence counter and its live-only message source.
  separateTextTriggers?: boolean
}

const defaultScheduler: TheaterEffectScheduler = {
  setTimeout: (callback, delayMs) => globalThis.setTimeout(callback, delayMs),
  clearTimeout: (timer) => globalThis.clearTimeout(timer),
  now: () => Date.now(),
}

const normalizedKeywordText = (value: string) => value.normalize('NFKC').toLocaleLowerCase()
const normalizedActorName = (value: string) => value.normalize('NFKC').trim()

export const theaterEffectMatchesMessage = (
  config: Pick<TheaterEffectConfig, 'keywords' | 'targetActorName'>,
  message: TheaterDialogueMessage,
) => {
  if (!config.keywords.length) return false
  if (config.targetActorName) {
    const targetActorNames = config.targetActorName.split(';').map(normalizedActorName).filter(Boolean)
    if (targetActorNames.length && !targetActorNames.includes(normalizedActorName(message.actor.displayName))) return false
  }
  const content = normalizedKeywordText(message.contentText)
  return config.keywords.some((keyword) => content.includes(normalizedKeywordText(keyword)))
}

export class TheaterEffectRuntime {
  private readonly scheduler: TheaterEffectScheduler
  private readonly maximumActive: number
  private readonly listeners = new Set<(playbacks: TheaterEffectPlayback[]) => void>()
  private readonly timers = new Map<string, ReturnType<typeof setTimeout>>()
  private readonly lastTriggeredAt = new Map<string, number>()
  private readonly lastTriggeredMessageId = new Map<string, string>()
  private readonly playedTriggerIds = new Set<string>()
  private readonly seenMessages = new Set<string>()
  private active: TheaterEffectPlayback[] = []
  private currentMessage: TheaterDialogueMessage | null = null
  private instanceSequence = 0
  private unsubscribeMessages?: () => void
  private disposed = false

  constructor(private readonly options: TheaterEffectRuntimeOptions) {
    this.scheduler = options.scheduler || defaultScheduler
    this.maximumActive = Math.max(1, Math.min(8, options.maximumActive || 4))
    this.unsubscribeMessages = options.messageSource?.subscribe(this.handleMessage)
    if (typeof document !== 'undefined') document.addEventListener('visibilitychange', this.handleVisibilityChange)
  }

  subscribe = (listener: (playbacks: TheaterEffectPlayback[]) => void) => {
    this.listeners.add(listener)
    listener(this.getActive())
    return () => { this.listeners.delete(listener) }
  }

  getActive = () => this.active.map((item) => cloneStageData(item))

  preview = (object: StageObject) => {
    if (!isTheaterEffectObject(object)) return
    this.start(object, true)
  }

  play = (effectId: string, triggerId = '') => {
    if (triggerId && this.playedTriggerIds.has(triggerId)) return true
    const object = this.options.getObjects().find((item) => item.id === effectId)
    if (!isTheaterEffectObject(object) || !object.visible) return false
    if (triggerId) rememberPresentationId(this.playedTriggerIds, triggerId)
    this.start(object, false, triggerId)
    return true
  }

  stopTriggered = (effectId: string, triggerId: string) => {
    if (triggerId && !rememberPresentationId(this.playedTriggerIds, triggerId)) return
    this.stop(effectId)
  }

  stop = (effectId: string) => {
    const timer = this.timers.get(effectId)
    if (timer) this.scheduler.clearTimeout(timer)
    this.timers.delete(effectId)
    const next = this.active.filter((item) => item.effectId !== effectId)
    if (next.length === this.active.length) return
    this.active = next
    this.emit()
  }

  stopAll = (options?: { clearHistory?: boolean }) => {
    this.timers.forEach((timer) => this.scheduler.clearTimeout(timer))
    this.timers.clear()
    if (options?.clearHistory) {
      this.playedTriggerIds.clear()
      this.seenMessages.clear()
      this.lastTriggeredAt.clear()
      this.lastTriggeredMessageId.clear()
    }
    if (this.active.length === 0) return
    this.active = []
    this.emit()
  }

  invalidateCurrentMessage = () => {
    this.currentMessage = null
  }

  reconcile = () => {
    const validIds = new Set(this.options.getObjects().filter(object => isTheaterEffectObject(object) && object.visible).map((object) => object.id))
    this.active.filter((item) => !validIds.has(item.effectId)).forEach((item) => this.stop(item.effectId))
    for (const effectId of this.lastTriggeredMessageId.keys()) {
      if (!validIds.has(effectId)) this.lastTriggeredMessageId.delete(effectId)
    }
    if (this.currentMessage) this.triggerEffects(this.currentMessage)
  }

  dispose = () => {
    if (this.disposed) return
    this.disposed = true
    if (typeof document !== 'undefined') document.removeEventListener('visibilitychange', this.handleVisibilityChange)
    this.unsubscribeMessages?.()
    this.unsubscribeMessages = undefined
    this.timers.forEach((timer) => this.scheduler.clearTimeout(timer))
    this.timers.clear()
    this.active = []
    this.playedTriggerIds.clear()
    this.seenMessages.clear()
    this.listeners.clear()
  }

  private readonly handleMessage = (message: TheaterDialogueMessage | null) => {
    if (this.disposed) return
    if (!message) {
      this.currentMessage = null
      return
    }
    if (!rememberPresentationId(this.seenMessages, message.messageId)) return
    this.currentMessage = message
    this.triggerEffects(message)
  }

  private triggerEffects(message: TheaterDialogueMessage) {
    const now = this.scheduler.now()
    this.options.getObjects()
      .filter((object) => isTheaterEffectObject(object) && object.visible)
      .sort(compareStageLayersBottomToTop)
      .forEach((object) => {
        const config = theaterEffectConfigFromObject(object)
        if (this.options.separateTextTriggers && config.kind === 'text') return
        const lastTriggeredAt = this.lastTriggeredAt.get(object.id)
        if (
          this.lastTriggeredMessageId.get(object.id) === message.messageId
          ||
          !theaterEffectMatchesMessage(config, message)
          || (lastTriggeredAt !== undefined && now - lastTriggeredAt < config.cooldownMs)
        ) return
        this.lastTriggeredAt.set(object.id, now)
        this.lastTriggeredMessageId.set(object.id, message.messageId)
        if (this.options.onMessageTrigger) this.options.onMessageTrigger(object.id, message.messageId)
        else this.start(object, false)
      })
  }

  private readonly handleVisibilityChange = () => {
    if (document.visibilityState !== 'visible') return
    const now = this.scheduler.now()
    this.active
      .filter((playback) => playback.expiresAt <= now)
      .forEach((playback) => this.stop(playback.effectId))
  }

  private start(object: StageObject, preview: boolean, triggerId = '') {
    this.stop(object.id)
    if (this.active.length >= this.maximumActive) this.stop(this.active[0].effectId)
    const config = theaterEffectConfigFromObject(object)
    const normalizedTriggerId = triggerId.trim()
    const playback: TheaterEffectPlayback = {
      instanceId: `${object.id}:${++this.instanceSequence}`,
      effectId: object.id,
      ...(normalizedTriggerId ? { triggerId: normalizedTriggerId, seed: hashTheaterEffectSeed(normalizedTriggerId) } : {}),
      expiresAt: this.scheduler.now() + config.durationMs,
      object: cloneStageData(object),
      config: cloneStageData(config),
      preview,
    }
    this.active = [...this.active, playback]
    this.timers.set(object.id, this.scheduler.setTimeout(() => this.stop(object.id), config.durationMs))
    this.options.onStart?.(cloneStageData(playback))
    this.emit()
  }

  private emit() {
    if (this.disposed) return
    const active = this.getActive()
    this.listeners.forEach((listener) => listener(active))
  }
}
