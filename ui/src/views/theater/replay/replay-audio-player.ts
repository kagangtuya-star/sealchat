import { Howl, Howler } from 'howler'
import { api } from '@/stores/_config'
import { getHowlerAudioFormat, isS3AudioRef, useAudioStudioStore } from '@/stores/audioStudio'
import type { AudioPlayableStreamResponse } from '@/types/audio'
import type { ReplayAudioDirective, ReplayAudioTrack } from './replay-engine'
import { fetchPublicAudioSource } from './public-audio-source'

export interface ReplayAudioResolvedStream {
  src: string
  format?: string
}

export interface ReplayAudioResolver {
  resolve(assetId: string, formatHint: string | undefined, signal: AbortSignal): Promise<ReplayAudioResolvedStream | null>
}

export interface ReplayHowlLike {
  play(id?: number): number | void
  pause(id?: number): void
  stop(id?: number): void
  unload(): void
  seek(pos?: number): number | ReplayHowlLike
  volume(vol?: number, id?: number): number | ReplayHowlLike
  fade(from: number, to: number, durationMs: number, id?: number): ReplayHowlLike
  loop(loop?: boolean, id?: number): boolean | ReplayHowlLike
  rate(rate?: number, id?: number): number | ReplayHowlLike
  playing(id?: number): boolean
  state(): 'unloaded' | 'loading' | 'loaded' | string
  duration(id?: number): number
}

export interface ReplayHowlFactoryOptions {
  src: string[]
  format?: string[]
  html5: boolean
  preload: boolean
  volume: number
  loop: boolean
  rate: number
  onload: () => void
  onplay: (id?: number) => void
  onpause: (id?: number) => void
  onend: (id?: number) => void
  onloaderror: (id?: number, err?: unknown) => void
  onplayerror: (id?: number, err?: unknown) => void
}

export type ReplayHowlFactory = (options: ReplayHowlFactoryOptions) => ReplayHowlLike

interface ReplayAudioScheduler {
  setTimeout(fn: () => void, delayMs: number): unknown
  clearTimeout(handle: unknown): void
}

const defaultScheduler: ReplayAudioScheduler = {
  setTimeout: (fn, delayMs) => globalThis.setTimeout(fn, delayMs),
  clearTimeout: (handle) => globalThis.clearTimeout(handle as ReturnType<typeof setTimeout>),
}

const defaultHowlFactory: ReplayHowlFactory = (options) => (
  new Howl(options as never) as unknown as ReplayHowlLike
)

const clamp01 = (v: number): number => (
  Number.isFinite(v) ? Math.max(0, Math.min(1, v)) : 1
)

interface TrackSlot {
  controller: AbortController
  type: string
  assetId: string
  format?: string
  howl: ReplayHowlLike | null
  soundId: number | null
  loadSeq: number
  volume: number
  muted: boolean
  solo: boolean
  fadeIn: number
  fadeOut: number
  loopEnabled: boolean
  playbackRate: number
  recordedPlaying: boolean
  effectiveMuted: boolean
  pendingSeek: number | null
  pendingFadeInMs: number
  autoplayBlocked: boolean
  disposed: boolean
}

interface FadingPlayer {
  controller: AbortController
  howl: ReplayHowlLike
  timer: unknown
}

export function createAudioStudioReplayResolver(
  audioStudio = useAudioStudioStore(),
  getWorldId?: () => string,
): ReplayAudioResolver {
  return {
    async resolve(assetId: string, formatHint?: string): Promise<ReplayAudioResolvedStream | null> {
      const normalized = String(assetId || '').trim()
      if (!normalized) return null
      try {
        if (isS3AudioRef(normalized)) {
          const wid = getWorldId?.()?.trim() || audioStudio.currentWorldId || undefined
          const resp = await api.post('/api/v1/audio/library/play-token', { worldId: wid, ref: normalized })
          const data = resp.data as AudioPlayableStreamResponse
          const src = String(data?.streamUrl || '').trim()
          return src ? { src, format: formatHint?.trim() || undefined } : null
        }
        const src = await audioStudio.fetchPlayableStreamUrl(normalized)
        if (!src) return null
        let format: string | undefined = formatHint?.trim() || undefined
        if (!format) {
          try {
            const asset = await audioStudio.fetchSingleAsset(normalized)
            format = getHowlerAudioFormat(asset)
          } catch {
            // Format lookup is best-effort; stream URL can still play without explicit format.
          }
        }
        return { src, format }
      } catch {
        // Missing asset (404) or network error degrades silently per contract §7.
        return null
      }
    },
  }
}

export function createPublicReplayAudioResolver(
  resolveAssetUrl: (assetId: string) => string,
  resolveFormat?: (assetId: string) => string | undefined,
): ReplayAudioResolver {
  return {
    async resolve(assetId, formatHint, signal): Promise<ReplayAudioResolvedStream | null> {
      const normalized = String(assetId || '').trim()
      if (!normalized) return null
      const src = resolveAssetUrl(normalized).trim()
      if (!src) return null
      const format = (formatHint || resolveFormat?.(normalized) || '').trim().toLowerCase() || undefined
      try {
        return { src: await fetchPublicAudioSource(src, signal), format }
      } catch {
        return null
      }
    },
  }
}

export class ReplayAudioPlayer {
  private readonly resolver: ReplayAudioResolver
  private readonly howlFactory: ReplayHowlFactory
  private readonly scheduler: ReplayAudioScheduler
  private readonly onUnlockAudioContext: () => void

  private slots = new Map<string, TrackSlot>()
  private fadingOut = new Set<FadingPlayer>()
  private masterVolume = 1
  private musicDucked = false
  private masterMuted = false
  private userPaused = false
  private disposed = false

  constructor(options: {
    resolver: ReplayAudioResolver
    howlFactory?: ReplayHowlFactory
    scheduler?: ReplayAudioScheduler
    unlockAudioContext?: () => void
  }) {
    this.resolver = options.resolver
    this.howlFactory = options.howlFactory ?? defaultHowlFactory
    this.scheduler = options.scheduler ?? defaultScheduler
    this.onUnlockAudioContext = options.unlockAudioContext ?? (() => {
      if (typeof Howler !== 'undefined' && Howler.ctx?.state === 'suspended') {
        void Howler.ctx.resume().catch(() => undefined)
      }
    })
  }

  getMasterVolume(): number {
    return this.masterVolume
  }

  isMuted(): boolean {
    return this.masterMuted
  }

  isPaused(): boolean {
    return this.userPaused
  }

  setMasterVolume(volume: number): void {
    this.masterVolume = clamp01(volume)
    this.syncAllSlotVolumes()
    if (this.masterVolume === 0) {
      this.flushFadingPlayers()
    } else {
      for (const entry of this.fadingOut) {
        const current = entry.howl.volume()
        if (typeof current === 'number' && current > this.masterVolume) {
          entry.howl.volume(this.masterVolume)
        }
      }
    }
  }

  setMuted(muted: boolean): void {
    if (this.masterMuted === muted) return
    this.masterMuted = muted
    if (muted) {
      this.flushFadingPlayers()
    }
    this.syncAllSlotVolumes()
  }

  setPaused(paused: boolean): void {
    if (this.userPaused === paused) return
    this.userPaused = paused
    if (paused) {
      this.flushFadingPlayers()
    }
    for (const slot of this.slots.values()) {
      if (!slot.howl) continue
      if (paused) {
        slot.autoplayBlocked = false
        if (slot.howl.playing()) {
          slot.howl.pause(slot.soundId ?? undefined)
        }
      } else if (this.shouldSlotPlay(slot)) {
        this.startSlot(slot, 0)
      }
    }
  }

  unlock(): void {
    if (this.disposed) return
    this.onUnlockAudioContext()
    if (this.userPaused) return
    for (const slot of this.slots.values()) {
      if (slot.autoplayBlocked && slot.howl && this.shouldSlotPlay(slot)) {
        slot.autoplayBlocked = false
        this.startSlot(slot, 0)
      }
    }
  }

  async applyDirective(directive: ReplayAudioDirective): Promise<void> {
    if (this.disposed) return
    const state = directive.state

    const allowFade = directive.reason === 'event'
    if (!allowFade) {
      this.flushFadingPlayers()
    }
    if (!state || !state.tracks.length) {
      this.clearAllSlots(allowFade)
      return
    }

    const activeTracks = state.tracks.filter(
      (t): t is ReplayAudioTrack & { assetId: string } => typeof t.assetId === 'string' && t.assetId.trim() !== '',
    )
    const anySolo = activeTracks.some((t) => t.solo && !t.muted && !t.ended)
    const incomingByType = new Map<string, ReplayAudioTrack & { assetId: string }>()
    for (const track of activeTracks) {
      incomingByType.set(track.type, track)
    }

    for (const [type, slot] of Array.from(this.slots.entries())) {
      const incoming = incomingByType.get(type)
      if (!incoming || incoming.ended) {
        this.slots.delete(type)
        this.teardownSlot(slot, allowFade)
      }
    }

    await Promise.all(Array.from(incomingByType.entries()).map(async ([type, track]) => {
      if (track.ended) return
      const effectiveMuted = track.muted || (anySolo && !track.solo)
      const existing = this.slots.get(type)

      if (existing && existing.assetId === track.assetId) {
        const wasPlaying = existing.howl ? existing.howl.playing() : false
        existing.volume = clamp01(track.volume)
        existing.muted = track.muted
        existing.solo = track.solo
        existing.fadeIn = Math.max(0, track.fadeIn || 0)
        existing.fadeOut = Math.max(0, track.fadeOut || 0)
        existing.loopEnabled = track.loopEnabled
        existing.playbackRate = track.playbackRate > 0 ? track.playbackRate : 1
        existing.recordedPlaying = state.isPlaying && track.isPlaying
        existing.effectiveMuted = effectiveMuted

        if (existing.howl) {
          existing.howl.loop(existing.loopEnabled)
          existing.howl.rate(existing.playbackRate)
          if (directive.mode === 'seek') {
            this.seekHowl(existing, track.position)
          }
          if (this.shouldSlotPlay(existing)) {
            if (!wasPlaying) {
              this.startSlot(existing, allowFade ? existing.fadeIn : 0)
            } else {
              existing.howl.volume(this.effectiveSlotVolume(existing))
            }
          } else {
            existing.autoplayBlocked = false
            if (existing.howl.playing()) {
              existing.howl.pause(existing.soundId ?? undefined)
            }
            existing.howl.volume(this.effectiveSlotVolume(existing))
          }
        } else if (directive.mode === 'seek') {
          existing.pendingSeek = Math.max(0, track.position || 0)
        }
        return
      }

      if (existing) {
        this.slots.delete(type)
        this.teardownSlot(existing, allowFade)
      }

      const slot: TrackSlot = {
        controller: new AbortController(),
        type,
        assetId: track.assetId,
        format: track.format?.trim() || undefined,
        howl: null,
        soundId: null,
        loadSeq: 1,
        volume: clamp01(track.volume),
        muted: track.muted,
        solo: track.solo,
        fadeIn: Math.max(0, track.fadeIn || 0),
        fadeOut: Math.max(0, track.fadeOut || 0),
        loopEnabled: track.loopEnabled,
        playbackRate: track.playbackRate > 0 ? track.playbackRate : 1,
        recordedPlaying: state.isPlaying && track.isPlaying,
        effectiveMuted,
        pendingSeek: Math.max(0, track.position || 0),
        pendingFadeInMs: allowFade ? Math.max(0, track.fadeIn || 0) : 0,
        autoplayBlocked: false,
        disposed: false,
      }
      this.slots.set(type, slot)
      await this.loadSlot(slot)
    }))
  }

  stopAll(): void {
    this.clearAllSlots(false)
    this.flushFadingPlayers()
  }

  dispose(): void {
    this.disposed = true
    this.stopAll()
  }

  private shouldSlotPlay(slot: TrackSlot): boolean {
    // Muting only zeroes gain so multi-track clocks stay synchronized while muted.
    return !this.disposed && !this.userPaused && slot.recordedPlaying
  }

  duckForNetworkMusic(active: boolean): void {
    if (this.musicDucked === active) return
    this.musicDucked = active
    this.syncAllSlotVolumes()
  }

  private effectiveSlotVolume(slot: TrackSlot): number {
    if (this.musicDucked && slot.type === 'music') return 0
    if (this.masterMuted || slot.effectiveMuted) return 0
    return clamp01(slot.volume) * clamp01(this.masterVolume)
  }

  private syncAllSlotVolumes(): void {
    for (const slot of this.slots.values()) {
      if (!slot.howl) continue
      slot.howl.volume(this.effectiveSlotVolume(slot))
    }
  }

  private seekHowl(slot: TrackSlot, rawPositionSec: number): void {
    const target = Math.max(0, Number.isFinite(rawPositionSec) ? rawPositionSec : 0)
    if (!slot.howl || slot.howl.state() !== 'loaded') {
      slot.pendingSeek = target
      return
    }
    const dur = slot.howl.duration()
    const clamped = dur > 0 && Number.isFinite(dur) ? Math.min(target, Math.max(0, dur - 0.05)) : target
    slot.howl.seek(clamped)
    slot.pendingSeek = null
  }

  private startSlot(slot: TrackSlot, fadeInMs: number): void {
    const howl = slot.howl
    if (!howl || slot.disposed || this.disposed) return
    if (howl.state() !== 'loaded') return
    howl.loop(slot.loopEnabled)
    howl.rate(slot.playbackRate)
    const targetVol = this.effectiveSlotVolume(slot)
    if (fadeInMs > 0 && targetVol > 0) {
      howl.volume(0)
    } else {
      howl.volume(targetVol)
    }
    this.onUnlockAudioContext()
    try {
      const id = howl.play(slot.soundId ?? undefined)
      if (typeof id === 'number') {
        slot.soundId = id
      }
      if (fadeInMs > 0 && targetVol > 0) {
        howl.fade(0, targetVol, fadeInMs, slot.soundId ?? undefined)
      }
    } catch {
      slot.autoplayBlocked = true
    }
  }

  private async loadSlot(slot: TrackSlot): Promise<void> {
    const resolved = await this.resolver.resolve(slot.assetId, slot.format, slot.controller.signal)
    if (this.disposed || slot.disposed || this.slots.get(slot.type) !== slot) return
    if (!resolved || !resolved.src) {
      // Missing asset (404): degrade silently without leaving broken slot state.
      return
    }
    const isCurrent = () => !this.disposed && !slot.disposed && this.slots.get(slot.type) === slot && slot.howl === howl
    const targetVol = this.effectiveSlotVolume(slot)
    const initialVol = slot.pendingFadeInMs > 0 && this.shouldSlotPlay(slot) && targetVol > 0 ? 0 : targetVol

    const howl = this.howlFactory({
      src: [resolved.src],
      format: resolved.format ? [resolved.format] : undefined,
      html5: true,
      preload: true,
      volume: initialVol,
      loop: slot.loopEnabled,
      rate: slot.playbackRate,
      onload: () => {
        if (!isCurrent()) return
        if (slot.pendingSeek !== null) {
          this.seekHowl(slot, slot.pendingSeek)
        }
        if (this.shouldSlotPlay(slot)) {
          const fadeIn = slot.pendingFadeInMs
          slot.pendingFadeInMs = 0
          this.startSlot(slot, fadeIn)
        }
      },
      onplay: (id) => {
        if (!isCurrent()) return
        if (typeof id === 'number') slot.soundId = id
        slot.autoplayBlocked = false
        if (!this.shouldSlotPlay(slot)) {
          howl.pause(slot.soundId ?? undefined)
        }
      },
      onpause: () => {
        // No-op: pause state is tracked explicitly by slot.recordedPlaying & userPaused.
      },
      onend: () => {
        if (!isCurrent() || slot.loopEnabled) return
        slot.soundId = null
      },
      onloaderror: () => {
        if (!isCurrent()) return
        // Degrade silently on 404 or decode error.
        slot.howl = null
        slot.soundId = null
        slot.controller.abort()
        try {
          howl.unload()
        } catch {
          // ignore
        }
      },
      onplayerror: () => {
        if (!isCurrent()) return
        slot.autoplayBlocked = true
      },
    })
    slot.howl = howl
    // Support synchronous mocks whose state() is already 'loaded' immediately after construction.
    if (howl.state() === 'loaded') {
      if (slot.pendingSeek !== null) {
        this.seekHowl(slot, slot.pendingSeek)
      }
      if (this.shouldSlotPlay(slot)) {
        const fadeIn = slot.pendingFadeInMs
        slot.pendingFadeInMs = 0
        this.startSlot(slot, fadeIn)
      }
    }
  }

  private clearAllSlots(allowFade: boolean): void {
    for (const slot of Array.from(this.slots.values())) {
      this.teardownSlot(slot, allowFade)
    }
    this.slots.clear()
  }

  private teardownSlot(slot: TrackSlot, allowFade: boolean): void {
    slot.disposed = true
    const howl = slot.howl
    slot.howl = null
    if (!howl) {
      slot.controller.abort()
      return
    }

    const fadeMs = allowFade ? Math.max(0, slot.fadeOut || 0) : 0
    if (fadeMs > 0 && howl.playing()) {
      const currentVol = typeof howl.volume() === 'number' ? (howl.volume() as number) : this.effectiveSlotVolume(slot)
      if (currentVol > 0) {
        howl.fade(currentVol, 0, fadeMs, slot.soundId ?? undefined)
        const entry: FadingPlayer = { howl, timer: null, controller: slot.controller }
        entry.timer = this.scheduler.setTimeout(() => {
          this.fadingOut.delete(entry)
          try {
            howl.stop()
            howl.unload()
          } catch {
            // ignore
          } finally {
            entry.controller.abort()
          }
        }, fadeMs)
        this.fadingOut.add(entry)
        return
      }
    }
    try {
      howl.stop()
      howl.unload()
    } catch {
      // ignore
    } finally {
      slot.controller.abort()
    }
  }

  private flushFadingPlayers(): void {
    for (const entry of this.fadingOut) {
      this.scheduler.clearTimeout(entry.timer)
      try {
        entry.howl.stop()
        entry.howl.unload()
      } catch {
        // ignore
      } finally {
        entry.controller.abort()
      }
    }
    this.fadingOut.clear()
  }
}
