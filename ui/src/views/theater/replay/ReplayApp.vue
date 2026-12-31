<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, provide, ref, shallowRef, watch } from 'vue'
import { TheaterEffectRuntime, type TheaterEffectPlayback } from '../effects/theater-effect-runtime'
import { isTheaterEffectObject, theaterEffectConfigFromObject } from '../effects/theater-effect-types'
import { createReplaySequences } from './replay-sequences'
import { normalizeWorldPresentationConfig } from '@/features/presentation/world-presentation-config'
import WorldPresentationOverlay from '@/features/presentation/WorldPresentationOverlay.vue'
import TextEffectLayer from '@/features/text-effect/TextEffectLayer.vue'
import { textEffectWorldKey } from '@/features/text-effect-template'
import { bodyTextLayer } from '@/features/text-effect/text-effect-layer'
import ReplayPresentation from './ReplayPresentation.vue'
import { useRoute, useRouter } from 'vue-router'
import { NButton, NEmpty, NResult, NSpin } from 'naive-ui'
import StageApp from '../stage/StageApp.vue'
import { createTheaterStageStore } from '../stage/StageStore'
import { workspaceStateFromTheaterSnapshot } from '../sync/TheaterSyncClient'
import { TheaterDialogueRuntime } from '../dialogue/theater-dialogue-runtime'
import { theaterDialogueMessageSource } from '../dialogue/theater-presentation-message-source'
import {
  defaultDialogueController,
  type DialogueController,
  type DialogueControllerTemplate,
} from '../dialogue/theater-dialogue-controller'
import type { ChatCharactersSnapshotPayload } from '../bridge/theater-bridge-protocol'
import { speechAPI } from '@/features/tts/api'
import { useAudioStudioStore } from '@/stores/audioStudio'
import {
  ReplayEngine,
  hydrateReplayResourceUrls,
  hydrateReplaySnapshotResourceUrls,
  type ReplayArchiveOverview,
  type ReplayBeatEvent,
  type ReplayEngineState,
  type ReplayPresentationCue,
  type ReplayMessageData,
  type ReplayPublicManifest,
} from './replay-engine'
import {
  buildPublicReplayAssetUrl,
  createPrivateReplayDataSource,
  createPublicReplayAttachmentResolver,
  createPublicReplayDataSource,
  getPublicTheaterReplayManifest,
  getTheaterReplayOverview,
} from './replay-api'
import {
  createAudioStudioReplayResolver,
  createPublicReplayAudioResolver,
  ReplayAudioPlayer,
} from './replay-audio-player'
import {
  hasReplayVoice,
  matchReplayKeywordEffects,
  replayMessageToDialogueMessage,
} from './replay-dialogue-adapter'
import ReplayControls from './ReplayControls.vue'
import ReplayBacklog from './ReplayBacklog.vue'
import ReplayChannelPicker from './ReplayChannelPicker.vue'
import NetworkMusicReceiver from '@/components/audio/NetworkMusicReceiver.vue'
import { useReplayMusic } from './replay-music'

const route = useRoute()
const router = useRouter()

const worldId = computed(() => String(route.params.worldId || '').trim())
provide(textEffectWorldKey, worldId)
const publicSlug = computed(() => String(route.params.slug || '').trim())
const isPublicMode = computed(() => route.name === 'theater-replay-public' || (Boolean(publicSlug.value) && !worldId.value))
const initialTakeId = computed(() => (typeof route.query.takeId === 'string' ? route.query.takeId.trim() : ''))

const stageAppRef = ref<InstanceType<typeof StageApp> | null>(null)
const stageStore = createTheaterStageStore()
const dialogueRuntime = new TheaterDialogueRuntime()
const dialogueMessageSource = theaterDialogueMessageSource(dialogueRuntime, { includeCurrent: true })

let privateAudioStudio: ReturnType<typeof useAudioStudioStore> | null = null
const getPrivateAudioStudio = () => {
  if (!privateAudioStudio) {
    privateAudioStudio = useAudioStudioStore()
  }
  return privateAudioStudio
}

const audioPlayer = new ReplayAudioPlayer({
  resolver: {
    resolve: (assetId, formatHint, signal) => {
      if (isPublicMode.value) {
        const slug = publicSlug.value
        if (!slug) return Promise.resolve(null)
        return createPublicReplayAudioResolver(
          (id) => buildPublicReplayAssetUrl(slug, 'audio_asset', id),
          (id) => engineState.value?.audioFormats?.[id],
        ).resolve(assetId, formatHint, signal)
      }
      return createAudioStudioReplayResolver(getPrivateAudioStudio(), () => worldId.value).resolve(assetId, formatHint, signal)
    },
  },
})

const overview = ref<ReplayArchiveOverview | ReplayPublicManifest | null>(null)
const overviewLoading = ref(false)
const overviewError = ref('')

const publicAttachmentResolver = computed<((value?: string) => string) | undefined>(() => (
  isPublicMode.value && publicSlug.value ? createPublicReplayAttachmentResolver(publicSlug.value) : undefined
))

const resolveStageResourceUrl = (resourceId: string): string => {
  const normalized = resourceId.trim()
  if (!normalized) return ''
  if (isPublicMode.value) {
    return buildPublicReplayAssetUrl(publicSlug.value, 'theater_resource', normalized)
  }
  if (!worldId.value) return ''
  return `/api/v1/worlds/${encodeURIComponent(worldId.value)}/theater/resources/${encodeURIComponent(normalized)}/content`
}

const uiHidden = ref(false)
const backlogOpen = ref(false)
const pickerOpen = ref(false)
const ttsMuted = ref(false)
const audioMuted = ref(false)
const audioPaused = ref(false)
const audioVolume = ref(1)

const engineState = ref<ReplayEngineState | null>(null)
const receiverVolume = computed(() => audioMuted.value ? 0 : audioVolume.value)
const music = useReplayMusic(engineState, audioPaused, receiverVolume)
watch(() => Boolean(music.current && music.following && receiverVolume.value > 0 &&
  !engineState.value?.finished && !music.current.paused && ['playing', 'delivered'].includes(music.status)),
  active => audioPlayer.duckForNetworkMusic(active))
const progressKey = computed(() => `sealchat.replay.position:${isPublicMode.value ? 'public' : 'private'}:${publicSlug.value || worldId.value}`)
watch(() => engineState.value?.currentBeatIndex, index => {
  const state = engineState.value
  if (!state || index == null || index < 0) return
  try {
    sessionStorage.setItem(progressKey.value, JSON.stringify({ takeId: state.takeId, index }))
  } catch { /* storage disabled */ }
})
let engine: ReplayEngine | null = null
let unsubscribeEngine: (() => void) | null = null
let unsubscribeFx: (() => void) | null = null
let unsubscribeAudio: (() => void) | null = null
let unsubscribeDialogueSource: (() => void) | null = null

let ttsAudio: HTMLAudioElement | null = null
let ttsObjectUrl = ''
let ttsAbort: AbortController | null = null
let ttsGeneration = 0
let ttsPending = false
let lastAppliedSnapshotRef: ReplayEngineState['currentSnapshot'] | null = null
let lastRenderedMessageId = ''
let lastRenderedBeatIndex = -1
let archiveLoadGen = 0
let isUnmounted = false

const activeChannelId = computed(() => engineState.value?.take?.channelId || '')
const hasAudioTracks = computed(() => Boolean(engineState.value?.currentAudio?.tracks?.some((t) => !t.ended && t.assetId)))

const characterSnapshot = computed<ChatCharactersSnapshotPayload>(() => ({
  revision: 0,
  updatedAt: 0,
  activeIdentityId: null,
  characters: [],
}))

const dialogueController = computed<DialogueController>(() => {
  const raw = engineState.value?.currentSnapshot?.dialogueController
  if (raw && typeof raw === 'object') {
    return { ...defaultDialogueController(), ...(raw as Partial<DialogueController>) }
  }
  return defaultDialogueController()
})

const dialogueControllerTemplate = computed<DialogueControllerTemplate | null>(() => {
  const raw = engineState.value?.currentSnapshot?.dialogueControllerTemplate
  return raw && typeof raw === 'object' ? (raw as unknown as DialogueControllerTemplate) : null
})

const takeTitle = computed(() => engineState.value?.take?.channelName || overview.value?.worldName || '小剧场回访')
const canSwitchTake = computed(() => (overview.value?.takes.length ?? 0) > 1)

const syncMessagePlayback = () => {
  if (!lastRenderedMessageId) return
  engine?.setMessagePlaybackPending(
    lastRenderedMessageId,
    dialogueRuntime.getSnapshot().phase === 'typing' || ttsPending,
  )
}

const stopTts = () => {
  ttsGeneration++
  ttsAbort?.abort()
  ttsAbort = null
  if (ttsAudio) {
    ttsAudio.pause()
    ttsAudio.onended = null
    ttsAudio.onerror = null
    ttsAudio.src = ''
    ttsAudio = null
  }
  if (ttsObjectUrl) {
    URL.revokeObjectURL(ttsObjectUrl)
    ttsObjectUrl = ''
  }
  ttsPending = false
  syncMessagePlayback()
}

const playMessageTts = async (msg: ReplayMessageData | null, speed: number) => {
  stopTts()
  if (!msg || ttsMuted.value || !hasReplayVoice(msg)) return

  const gen = ++ttsGeneration
  ttsPending = true
  syncMessagePlayback()
  const abort = new AbortController()
  ttsAbort = abort
  try {
    let blob: Blob
    if (isPublicMode.value) {
      const ttsUrl = buildPublicReplayAssetUrl(publicSlug.value, 'tts', msg.id)
      if (!ttsUrl) {
        if (gen === ttsGeneration) stopTts()
        return
      }
      const resp = await fetch(ttsUrl, { credentials: 'omit', signal: abort.signal })
      if (!resp.ok) {
        if (gen === ttsGeneration) stopTts()
        return
      }
      blob = await resp.blob()
    } else {
      const ticketUrl = await speechAPI.ticket('messages', msg.id)
      if (gen !== ttsGeneration) return
      blob = await speechAPI.audio(ticketUrl, abort.signal)
    }
    if (gen !== ttsGeneration) return
    const objectUrl = URL.createObjectURL(blob)
    ttsObjectUrl = objectUrl
    const audio = new Audio(objectUrl)
    audio.playbackRate = Math.min(2, Math.max(0.5, speed || 1))
    ttsAudio = audio
    audio.onerror = () => {
      if (gen === ttsGeneration) stopTts()
    }
    audio.onended = () => {
      if (gen === ttsGeneration) stopTts()
    }
    await audio.play().catch(() => {
      // Browser autoplay gate or missing codec: degrade silently.
      if (gen === ttsGeneration) stopTts()
    })
  } catch {
    // Missing TTS file (404) or network error degrades silently per contract §7.
    if (gen === ttsGeneration) stopTts()
  }
}

const triggerKeywordEffects = (msg: ReplayMessageData, animate: boolean, fastForward: boolean) => {
  if (!animate || fastForward || !engineState.value) return
  const matches = matchReplayKeywordEffects(engineState.value.currentSnapshot, msg)
  for (const match of matches) {
    stageAppRef.value?.playEffect(match.effectId, `replay-kw:${msg.id}:${match.effectId}`)
  }
}

const triggerRecordedEffect = (ev: ReplayBeatEvent) => {
  const state = engineState.value
  if (!state || state.fastForward) return
  const payload = ev.payload || {}
  const effectId = typeof payload.effectId === 'string' ? payload.effectId.trim() : ''
  if (!effectId) return
  const sceneId = typeof payload.sceneId === 'string' ? payload.sceneId.trim() : ''
  const activeSceneId = state.currentSnapshot.activeSceneId || ''
  if (sceneId && activeSceneId && sceneId !== activeSceneId) return
  const rawTriggerId = typeof payload.triggerId === 'string' ? payload.triggerId.trim() : ''
  const triggerId = rawTriggerId || `replay-fx:${ev.id}`
  stageAppRef.value?.playEffect(effectId, triggerId, payload.stop === true)
}

let sequences: ReturnType<typeof createReplaySequences> | undefined
const resetSequences = () => {
  sequences?.dispose()
  sequences = undefined
}

const syncEngineStateToViews = (state: ReplayEngineState) => {
  engineState.value = state

  if (!state.animateTransition && state.currentBeatIndex !== lastRenderedBeatIndex) {
    stageAppRef.value?.stopEffects(true)
  }

  if (state.currentSnapshot !== lastAppliedSnapshotRef) {
    if (lastAppliedSnapshotRef?.activeSceneId !== state.currentSnapshot.activeSceneId) resetSequences()
    lastAppliedSnapshotRef = state.currentSnapshot
    const hydrated = hydrateReplaySnapshotResourceUrls(state.currentSnapshot, resolveStageResourceUrl)
    const workspace = workspaceStateFromTheaterSnapshot(
      hydrated as unknown as Parameters<typeof workspaceStateFromTheaterSnapshot>[0],
    )
    stageStore.replaceState(workspace, state.animateTransition)
    sequences?.update(workspace.activeSceneId, workspace.liveState.serverState)
  }

  const msg = state.currentMessage
  const msgId = msg?.id || ''
  if (msgId !== lastRenderedMessageId || state.currentBeatIndex !== lastRenderedBeatIndex) {
    lastRenderedMessageId = msgId
    lastRenderedBeatIndex = state.currentBeatIndex

    if (!msg) {
      dialogueRuntime.close()
      stopTts()
      return
    }

    const dialogueMsg = replayMessageToDialogueMessage(msg, state.take?.channelId || '')
    if (dialogueMsg) {
      dialogueRuntime.replaceCurrent(dialogueMsg, !state.animateTransition)
      if (state.animateTransition && !state.fastForward) {
        if (!sequences) {
          sequences = createReplaySequences((id, trigger, stop) => {
            const object = stageStore.activeObjects.value[id]
            if (isTheaterEffectObject(object) && theaterEffectConfigFromObject(object).kind !== 'text') {
              stageAppRef.value?.playEffect(id, trigger, stop)
            }
          })
          sequences.update(stageStore.state.activeSceneId, stageStore.state.liveState.serverState)
        }
        sequences.receive(dialogueMsg, state.speed)
      }
    } else dialogueRuntime.close()
    triggerKeywordEffects(msg, state.animateTransition, state.fastForward)
    void playMessageTts(msg, state.speed)
    syncMessagePlayback()
  }
}

const makePlayer = () => {
  let config = normalizeWorldPresentationConfig(null)
  const runtime = new TheaterEffectRuntime({ getObjects: () => config.effects })
  const playbacks = shallowRef<TheaterEffectPlayback[]>([])
  runtime.subscribe(list => { playbacks.value = list })
  onBeforeUnmount(() => runtime.dispose())
  return {
    playbacks,
    reset: () => runtime.stopAll({ clearHistory: true }),
    apply(cue: ReplayPresentationCue) {
      if (!cue.effect) return cue.target ? runtime.stop(cue.target) : runtime.stopAll()
      const hydrated = hydrateReplayResourceUrls(cue.effect, resolveStageResourceUrl)
      config = normalizeWorldPresentationConfig({ effects: [hydrated] })
      runtime.play(cue.target, cue.executionId)
    },
  }
}
const players = { world: makePlayer(), channel: makePlayer() }
bodyTextLayer.value += 1
onBeforeUnmount(() => { bodyTextLayer.value -= 1 })
const present = (cue: ReplayPresentationCue | null) => {
  if (cue) players[cue.scope].apply(cue)
  else {
    resetSequences()
    players.world.reset()
    players.channel.reset()
  }
}

const teardownEngine = () => {
  present(null)
  stopTts()
  audioPlayer.stopAll()
  stageAppRef.value?.stopEffects(true)
  unsubscribeEngine?.()
  unsubscribeEngine = null
  unsubscribeFx?.()
  unsubscribeFx = null
  unsubscribeAudio?.()
  unsubscribeAudio = null
  engine?.dispose()
  engine = null
  engineState.value = null
  lastAppliedSnapshotRef = null
  lastRenderedMessageId = ''
  lastRenderedBeatIndex = -1
  dialogueRuntime.reset()
}

const initEngine = (dataSource: ReturnType<typeof createPrivateReplayDataSource>) => {
  teardownEngine()

  engine = new ReplayEngine({
    present,
    dataSource,
    pageLimit: 100,
    waitForMessageCompletion: true,
  })
  unsubscribeEngine = engine.subscribe((state) => {
    syncEngineStateToViews(state)
  })
  unsubscribeFx = engine.onFx((ev) => {
    triggerRecordedEffect(ev)
  })
  unsubscribeAudio = engine.onAudio((directive) => {
    void audioPlayer.applyDirective(directive)
  })
}

const unsubscribeDialoguePlayback = dialogueRuntime.subscribe(syncMessagePlayback)

const selectTake = async (takeId: string, index = 0) => {
  if (!engine || !takeId) return
  stopTts()
  audioPlayer.stopAll()
  stageAppRef.value?.stopEffects(true)
  dialogueRuntime.reset()
  lastAppliedSnapshotRef = null
  lastRenderedMessageId = ''
  lastRenderedBeatIndex = -1
  await engine.loadTake(takeId, index)
}

const loadArchive = async () => {
  music.following = false
  pickerOpen.value = false
  backlogOpen.value = false
  const gen = ++archiveLoadGen
  teardownEngine()
  overview.value = null
  const pubMode = isPublicMode.value
  const wid = worldId.value
  const slug = publicSlug.value

  if (pubMode) {
    if (!slug) {
      overviewLoading.value = false
      overviewError.value = '缺少分享链接标识'
      return
    }
  } else if (!wid) {
    overviewLoading.value = false
    overviewError.value = '缺少世界 ID'
    return
  }

  overviewLoading.value = true
  overviewError.value = ''
  try {
    const data = pubMode
      ? await getPublicTheaterReplayManifest(slug)
      : await getTheaterReplayOverview(wid)
    if (isUnmounted || gen !== archiveLoadGen) return
    overview.value = data
    overviewLoading.value = false
    initEngine(pubMode ? createPublicReplayDataSource(slug) : createPrivateReplayDataSource(wid))

    let saved: { takeId?: string; index?: number } | null = null
    try { saved = JSON.parse(sessionStorage.getItem(progressKey.value) || 'null') } catch { /* no progress */ }
    const preferred = initialTakeId.value || saved?.takeId
    const targetTake = preferred && data.takes.some((t) => t.id === preferred)
      ? preferred
      : data.takes[0]?.id || ''
    if (targetTake) {
      // Wait for StageApp to mount before loading beat 0 so offset-0 FX and keyword effects are never dropped.
      await nextTick()
      if (isUnmounted || gen !== archiveLoadGen) return
      await selectTake(targetTake, saved?.takeId === targetTake && Number.isSafeInteger(saved.index) ? saved.index : 0)
    }
  } catch (err: unknown) {
    if (isUnmounted || gen !== archiveLoadGen) return
    const resp = (err as { response?: { status?: number; data?: { message?: string } } })?.response
    if (pubMode) {
      if (resp?.status === 404) {
        overviewError.value = '该小剧场回访分享不存在或已关闭。'
      } else {
        overviewError.value = resp?.data?.message || '加载公开回访失败'
      }
    } else if (resp?.status === 403) {
      overviewError.value = '您不是该世界成员，无权查看小剧场回访。'
    } else if (resp?.status === 404) {
      overviewError.value = '未找到该世界或回访档案。'
    } else {
      overviewError.value = resp?.data?.message || '加载回访档案失败'
    }
  } finally {
    if (!isUnmounted && gen === archiveLoadGen) {
      overviewLoading.value = false
    }
  }
}

const handleAdvance = () => {
  audioPlayer.unlock()
  if (!engine || pickerOpen.value || backlogOpen.value) return
  const snap = dialogueRuntime.getSnapshot()
  if (snap.phase === 'typing' && snap.queue.current) {
    dialogueRuntime.completeCurrent(snap.queue.current.message.messageId)
    return
  }
  void engine.next()
}

const handlePrev = () => {
  audioPlayer.unlock()
  if (!engine) return
  void engine.prev()
}

const handleJumpBeat = async (beatIndex: number, messageId?: string) => {
  audioPlayer.unlock()
  const player = engine
  const takeId = engineState.value?.takeId
  if (!player || engineState.value?.loading) return
  if (messageId) {
    if (!await player.jumpToMessage(messageId)) return
  } else {
    await player.jumpToBeat(beatIndex)
  }
  if (engine !== player || engineState.value?.takeId !== takeId) return
  const state = player.getState()
  if (messageId ? state.currentMessage?.id === messageId : state.currentBeatIndex === beatIndex) {
    backlogOpen.value = false
  }
}

const handleLoadMoreBeats = () => {
  void engine?.loadMoreBeats()
}

const handleToggleAutoplay = () => {
  audioPlayer.unlock()
  if (!engine || !engineState.value) return
  if (engineState.value.fastForward) {
    engine.setFastForward(false)
    engine.setAutoplay(true)
    return
  }
  engine.setAutoplay(!engineState.value.autoplay)
}

const handleToggleFastForward = () => {
  audioPlayer.unlock()
  if (!engine || !engineState.value) return
  engine.setFastForward(!engineState.value.fastForward)
}

const handleChangeSpeed = (speed: number) => {
  if (!engine) return
  engine.setSpeed(speed)
  if (ttsAudio) {
    ttsAudio.playbackRate = Math.min(2, Math.max(0.5, speed))
  }
}

const handleToggleTtsMute = () => {
  ttsMuted.value = !ttsMuted.value
  if (ttsMuted.value) {
    stopTts()
  }
}

const handleToggleAudioMute = () => {
  audioMuted.value = !audioMuted.value
  audioPlayer.setMuted(audioMuted.value)
}

const handleToggleAudioPause = () => {
  audioPlayer.unlock()
  audioPaused.value = !audioPaused.value
  audioPlayer.setPaused(audioPaused.value)
}

const handleChangeAudioVolume = (volume: number) => {
  const clamped = Math.max(0, Math.min(1, Number.isFinite(volume) ? volume : 1))
  audioVolume.value = clamped
  if (clamped > 0 && audioMuted.value) {
    audioMuted.value = false
    audioPlayer.setMuted(false)
  }
  audioPlayer.setMasterVolume(clamped)
}

const handleExit = () => {
  if (isPublicMode.value) return
  if (window.history.length > 1) {
    router.back()
  } else {
    void router.push({ name: 'world-detail', params: { worldId: worldId.value } })
  }
}

const handleKeydown = (ev: KeyboardEvent) => {
  if (ev.defaultPrevented || ev.isComposing || ev.ctrlKey || ev.metaKey || ev.altKey) return
  const target = ev.target as HTMLElement | null
  if (pickerOpen.value || backlogOpen.value) {
    if (backlogOpen.value && ev.key.toLowerCase() === 'b' && !target?.closest('input, textarea, [contenteditable]')) {
      backlogOpen.value = false
    }
    return
  }
  if (target && (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.isContentEditable)) {
    return
  }
  if (ev.key === ' ' || ev.key === 'Enter' || ev.key === 'ArrowRight') {
    if (ev.key !== 'ArrowRight' && target?.closest('button, [role="button"]')) return
    ev.preventDefault()
    handleAdvance()
  } else if (ev.key === 'ArrowLeft') {
    ev.preventDefault()
    handlePrev()
  } else if (ev.key === 'h' || ev.key === 'H') {
    uiHidden.value = !uiHidden.value
  } else if (ev.key === 'b' || ev.key === 'B') {
    backlogOpen.value = !backlogOpen.value
  } else if (ev.key === 'Escape') {
    uiHidden.value = false
  }
}

watch(() => [isPublicMode.value, worldId.value, publicSlug.value] as const, () => {
  void loadArchive()
}, { immediate: true })

watch([backlogOpen, pickerOpen], ([backlog, picker]) => {
  if (backlog || picker) engine?.setAutoplay(false)
})

onMounted(() => {
  if (!isPublicMode.value) {
    getPrivateAudioStudio().deactivatePlaybackRuntime()
  }
  unsubscribeDialogueSource = dialogueMessageSource.subscribe(() => {
    // Keep presentation source subscription active for downstream consumers.
  })
  window.addEventListener('keydown', handleKeydown)
})

onBeforeUnmount(() => {
  isUnmounted = true
  archiveLoadGen++
  window.removeEventListener('keydown', handleKeydown)
  teardownEngine()
  audioPlayer.dispose()
  unsubscribeDialogueSource?.()
  unsubscribeDialoguePlayback()
  dialogueRuntime.dispose()
})
</script>

<template>
  <main class="theater-replay-app" @click="handleAdvance">
    <div v-if="overviewLoading" class="replay-center-state" @click.stop>
      <n-spin size="large" description="正在加载小剧场回访…" />
    </div>

    <div v-else-if="overviewError" class="replay-center-state" @click.stop>
      <n-result status="warning" title="无法打开回访" :description="overviewError">
        <template v-if="!isPublicMode" #footer>
          <n-button type="primary" @click="handleExit">返回</n-button>
        </template>
      </n-result>
    </div>

    <div v-else-if="overview && overview.takes.length === 0" class="replay-center-state" @click.stop>
      <n-empty description="该世界尚未录制任何小剧场分段">
        <template v-if="!isPublicMode" #extra>
          <n-button @click="handleExit">返回</n-button>
        </template>
      </n-empty>
    </div>

    <template v-else-if="overview">
      <NetworkMusicReceiver v-if="music.current && !engineState?.finished" replay
        :music="music" :skipping="engineState?.fastForward" :volume="receiverVolume" @volume="handleChangeAudioVolume" />
      <section class="replay-stage-layer" :class="{ 'has-backdrop': engineState?.presentation.background }">
        <ReplayPresentation v-if="engineState" :key="engineState.takeId" :take="engineState.takeId" :layers="engineState.presentation"
          :transition-ms="engineState.transitionMs" :slug="isPublicMode ? publicSlug : ''" :world-id="worldId" />
        <WorldPresentationOverlay v-for="scope in (['world', 'channel'] as const)" :key="`${worldId}:${publicSlug}:${scope}`"
          :world-id="isPublicMode ? '' : worldId" :public-replay-slug="isPublicMode ? publicSlug : undefined"
          :playbacks="players[scope].playbacks.value" :text-scope="scope" />
        <div v-if="!isPublicMode" style="position:absolute; inset:0; pointer-events:none; z-index:885"><TextEffectLayer /></div>
        <StageApp
          ref="stageAppRef"
          :store="stageStore"
          :presentation-only="true"
          :replay-mode="true"
          :replay-audio-muted="audioMuted"
          :replay-audio-volume="audioVolume"
          :public-replay-slug="isPublicMode ? publicSlug : undefined"
          :replay-attachment-resolver="publicAttachmentResolver"
          :replay-audio-formats="isPublicMode ? engineState?.audioFormats : undefined"
          :fit-to-viewport="true"
          :world-id="isPublicMode ? '' : worldId"
          :channel-id="isPublicMode ? '' : activeChannelId"
          scope-type="world"
          :character-snapshot="characterSnapshot"
          :chat-bridge-online="false"
          chat-bridge-status="disconnected"
          :chat-visible="false"
          :sync-ready="true"
          :syncing="false"
          :renderer-authorized="false"
          :renderer-authorizing="false"
          :permissions="['stage.view']"
          :construction-scene-id="null"
          :dialogue-runtime="dialogueRuntime"
          :dialogue-controller="dialogueController"
          :dialogue-controller-template="dialogueControllerTemplate"
          :can-manage-dialogue="false"
          :can-drag-portraits="false"
          :appearance-preview="null"
          :scene-dialogue-enabled="true"
          :scene-audio-enabled="false"
          :sync-before-organizer-write="async () => {}"
        />
      </section>

      <ReplayControls
        :zoom="stageStore.state.camera.zoom"
        @zoom="stageAppRef?.zoomView($event)"
        @fit="stageAppRef?.fitSceneView()"
        :can-switch-take="canSwitchTake"
        :take-title="takeTitle"
        :current-index="engineState?.currentBeatIndex ?? -1"
        :total-beats="engineState?.totalBeats ?? 0"
        :autoplay="engineState?.autoplay ?? false"
        :fast-forward="engineState?.fastForward ?? false"
        :speed="engineState?.speed ?? 1"
        :tts-muted="ttsMuted"
        :audio-muted="audioMuted"
        :audio-paused="audioPaused"
        :audio-volume="audioVolume"
        :has-audio="hasAudioTracks || !!music.current"
        @seek="handleJumpBeat"
        @scrubbing="engine?.setScrubbing($event)"
        :ui-hidden="uiHidden"
        :loading="engineState?.loading ?? false"
        :show-exit="!isPublicMode"
        @exit="handleExit"
        @prev="handlePrev"
        @next="handleAdvance"
        @toggle-autoplay="handleToggleAutoplay"
        @toggle-fast-forward="handleToggleFastForward"
        @change-speed="handleChangeSpeed"
        @toggle-tts-mute="handleToggleTtsMute"
        @toggle-audio-mute="handleToggleAudioMute"
        @toggle-audio-pause="handleToggleAudioPause"
        @change-audio-volume="handleChangeAudioVolume"
        @toggle-hide-ui="uiHidden = !uiHidden"
        @open-backlog="backlogOpen = true"
        @open-picker="pickerOpen = true"
      />

      <div v-if="engineState?.finished && !uiHidden" class="replay-end-banner" @click.stop>
        <span>播放结束</span>
        <n-button size="small" text color="#f3d99d" @click="selectTake(engineState.takeId)">重新播放</n-button>
      </div>

      <ReplayBacklog
        v-model:show="backlogOpen"
        :take-id="engineState?.takeId ?? ''"
        :world-id="isPublicMode ? '' : worldId"
        :take-title="takeTitle"
        :beats="engineState?.loadedBeats ?? []"
        :current-beat-index="engineState?.currentBeatIndex ?? -1"
        :total-beats="engineState?.totalBeats ?? 0"
        :loading="engineState?.loading ?? false"
        :error="engineState?.error"
        :attachment-resolver="publicAttachmentResolver"
        @jump="handleJumpBeat"
        @load-more="handleLoadMoreBeats"
      />

      <ReplayChannelPicker
        v-if="canSwitchTake"
        v-model:show="pickerOpen"
        :world-name="overview.worldName"
        :takes="overview.takes"
        :active-take-id="engineState?.takeId ?? ''"
        @select-take="selectTake"
      />
    </template>
  </main>
</template>

<style scoped>
.theater-replay-app {
  position: fixed;
  inset: 0;
  width: 100vw;
  height: 100vh;
  background: #121114;
  color: #f8fafc;
  overflow: hidden;
  user-select: none;
  cursor: pointer;
}

.replay-stage-layer {
  position: relative;
  width: 100%;
  height: 100%;
}
.has-backdrop :deep(.theater-stage-app), .has-backdrop :deep(.theater-stage-viewport) { background: transparent; }

.replay-center-state {
  width: 100%;
  height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  cursor: default;
}

.replay-end-banner {
  white-space: nowrap;
  position: fixed;
  bottom: 18px;
  left: 50%;
  transform: translateX(-50%);
  z-index: 55;
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 8px 14px;
  background: #171418ed;
  border: 1px solid #b39b69;
  outline: 1px solid #b39b6966;
  outline-offset: -4px;
  font-size: 13px;
  cursor: default;
}
</style>
