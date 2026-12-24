<script setup lang="ts">
import { computed, defineAsyncComponent, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { NModal, useDialog, useMessage } from 'naive-ui'
import { textEffectEditorRequest } from '@/features/text-effect/text-effect-editor'
import { useDocumentVisibility } from '@vueuse/core'
import { nanoid } from 'nanoid'
import { chatEvent, useChatStore } from '@/stores/chat'
import { resolveTheaterChatEventChannelId, serializeTheaterDialogueMessage } from '@/bridge/sealchatBridgeSerializer'
import type { TheaterDialogueMessage } from '@/views/theater/bridge/theater-dialogue-queue'
import { theaterEffectConfigFromObject } from '@/views/theater/effects/theater-effect-types'
import { normalizeWorldPresentationConfig } from './world-presentation-config'
import { readViewerEffect, readWorldPresentation, type PresentationScope } from './world-presentation-api'
import { usePresentationScenes } from './usePresentationScenes'
import { usePresentationLayout } from './usePresentationLayout'
import { effective, temporarilyHidden } from '@/features/scene-overlay/foreground'
import { visibleParticles } from '@/features/scene-overlay/particles'
import { rememberPresentationId } from '@/views/theater/shared/presentation-message-source'
import { liveScene } from './scene'
import { isLayer, labels, layers, type Layer, type Progress } from './composition'
import { canPlayWorldSequence, createWorldPresentationAuthority, type WorldPresentationLiveControl, type WorldPresentationTarget } from './world-presentation-runtime'
import { useWorldPresentationPlayback } from './useWorldPresentationPlayback'
import WorldPresentationOverlay from './WorldPresentationOverlay.vue'
import WorldPresentationConsoleModal from './WorldPresentationConsoleModal.vue'
import { bodyTextLayer, isTextPlayback, textEffectTool, visibleTextEffects } from '@/features/text-effect/text-effect-layer'
import { TEXT_EFFECT_COMMAND, TEXT_EFFECT_PLAYBACKS, TEXT_EFFECT_RESULT, textEffectControl, type TextEffectControl } from '@/features/text-effect/text-effect-control'

// Split's shared host survives channel changes inside the same world.
const props = defineProps<{ worldId: string, channelId: string, canManage: boolean, shared?: boolean, embed?: boolean, observer?: boolean }>()
const chat = useChatStore()
const message = useMessage()
const dialog = useDialog()
const scope = { worldId: props.worldId, get channelId() { return props.channelId } }
const viewer = props.observer ? { channelId: scope.channelId, slug: chat.observerSlug } : undefined
const viewerMedia = viewer ? new Map<string, string>() : undefined
const { shared: inheritedWorld, owns, sharedEffects, hideParticles, hideForeground, forwardsText } = usePresentationLayout(scope.worldId)
const { scenes, reload: refreshScene, errors, update, confirmWrite } = usePresentationScenes(scope.worldId, () => props.channelId, viewer, !!props.shared)
const target = ref<PresentationScope>('world')
const lifetime = new AbortController()
const settings = shallowRef<Awaited<ReturnType<typeof readWorldPresentation>>>()
const config = computed(() => settings.value?.config ?? normalizeWorldPresentationConfig(null))
const players = {
  world: useWorldPresentationPlayback(() => config.value),
  channel: useWorldPresentationPlayback(() => config.value),
}
const worldEffects = computed(() => players.world.playbacks.value.map(p => p.effectId))
if (viewerMedia) {
  watch([players.world.playbacks, players.channel.playbacks], ([world, channel]) => {
    const used = new Set([...world, ...channel].flatMap(p => p.config.kind === 'text'
      ? [p.config.text?.backdrop.image?.url, ...(p.config.text?.images ?? []).map(image => image.url)]
      : [(p.config.media || p.object.image)?.url]))
    for (const [key, url] of viewerMedia) {
      if (used.has(key)) continue
      URL.revokeObjectURL(url)
      viewerMedia.delete(key)
    }
  }, { flush: 'post' })
}
const visibility = useDocumentVisibility()
const ParticleHost = defineAsyncComponent(() => import('@/features/scene-overlay/ParticleHost.vue'))
const ForegroundMedia = defineAsyncComponent(() => import('@/features/scene-overlay/ForegroundMedia.vue'))
const TextEffectLayer = defineAsyncComponent(() => import('@/features/text-effect/TextEffectLayer.vue'))
const PresentationBoard = defineAsyncComponent(() => import('./PresentationBoard.vue'))
const board = computed(() => owns('board') ? liveScene.value?.layers.board?.preset : undefined)
const boardSource = computed(() => `${scenes.channel.value?.layers.board ? 'presentation' : 'presentation-world'}:${scope.channelId}`)
const showConsole = ref(false)
const TextEffectPanel = defineAsyncComponent(() => import('@/features/text-effect/TextEffectPanel.vue'))
const showText = ref(false)
const openText = () => {
  if (!props.observer && !props.shared && !props.embed && !showConsole.value) showText.value = true
}
watch(() => props.canManage, allowed => {
  if (!allowed) showConsole.value = false
})
const failed = ref(false)
const effects = computed(() => config.value.effects.filter((effect) => effect.visible))
const sequences = computed(() => config.value.sequences.filter((sequence) => canPlayWorldSequence(sequence, config.value)))
const hasAutomaticTriggers = computed(() => effects.value.some((effect) => theaterEffectConfigFromObject(effect).keywords.length)
  || sequences.value.some((sequence) => sequence.triggers.some((trigger) => trigger.type === 'message' && trigger.keywords.length)))
const readyToControl = computed(() => props.canManage && hasAutomaticTriggers.value)

let loading: Promise<void> | undefined
let notifiedRevision = ''
let authority: ReturnType<typeof createWorldPresentationAuthority> | undefined
let authorityScope = ''
const pendingAutomaticMessages: Array<{ controller: string, source: TheaterDialogueMessage }> = []
const stopAuthority = () => {
  authority?.dispose()
  authority = undefined
  authorityScope = ''
}

// Embeds and viewers have no screen overlay host, so their text is drawn in the page itself.
const drawsText = props.embed || props.observer
if (drawsText) {
  bodyTextLayer.value += 1
  onBeforeUnmount(() => { bodyTextLayer.value -= 1 })
}
const forwardText = (playbacks: unknown[]) => window.parent.postMessage(
  { type: TEXT_EFFECT_PLAYBACKS, worldId: scope.worldId, channelId: scope.channelId, playbacks }, location.origin)
watch([forwardsText, players.channel.playbacks], ([forward, list], [wasForwarding]) => {
  if (forward || wasForwarding) forwardText(forward ? list.filter(isTextPlayback) : [])
}, { immediate: true })
const clearForwardedText = () => { if (forwardsText.value) forwardText([]) }
if (props.embed) window.addEventListener('pagehide', clearForwardedText)

const refresh = () => {
  if (viewer) return
  if (loading) return loading
  loading = (async () => {
    do {
      const requestedRevision = notifiedRevision
      try {
        const result = await readWorldPresentation(scope.worldId, lifetime.signal)
        if (lifetime.signal.aborted) return
        if (requestedRevision !== notifiedRevision && result.revision !== notifiedRevision) continue
        notifiedRevision = ''
        settings.value = result
        failed.value = false
        flushPendingAutomaticMessages()
        if (readyToControl.value) registerControl(true)
      } catch {
        if (!lifetime.signal.aborted) {
          failed.value = true
          pendingAutomaticMessages.length = 0
          stopAuthority()
          registerControl(false)
        }
      }
      return
    } while (!lifetime.signal.aborted)
  })().finally(() => { loading = undefined })
  return loading
}

const registerControl = (enabled: boolean) => {
  if (viewer || props.shared || chat.connectState !== 'connected') return
  void chat.sendAPI('world.presentation.control', { ...scope, enabled }).catch(() => {})
}
watch(readyToControl, (enabled) => {
  if (!enabled) stopAuthority()
  registerControl(enabled)
})
watch(() => chat.connectState, (state) => {
  if (state !== 'connected') {
    stopAuthority()
    pendingAutomaticMessages.length = 0
    for (const key of ['world', 'channel'] as const) {
      pending[key].forEach(request => request.abort())
      players[key].stop()
    }
  }
})

const onChannelEnter = async (event?: { argv?: { channelId?: string } }) => {
  if (event?.argv?.channelId !== scope.channelId) return
  if (inheritedWorld.value) window.parent.postMessage({ type: 'sealchat.embed.presentationReload', ...scope }, location.origin)
  void refreshScene()
  // Reconnect can miss a settings update while the socket was offline.
  await refresh()
  if (!lifetime.signal.aborted && !failed.value && readyToControl.value) registerControl(true)
}

const sendPlay = (kind: WorldPresentationTarget, targetId: string, source: { messageId: string, controller: string } | { requestId: string }, revision: string, mode?: string, destination: PresentationScope = 'channel') => (
  chat.sendAPI('world.presentation.play', { ...scope, scope: destination, kind, targetId, revision, mode, ...source })
)

const receiveAutomaticMessage = (controller: string, source: TheaterDialogueMessage) => {
  const revision = settings.value?.revision
  if (!revision) return
  const scopeKey = `${controller}:${revision}`
  if (authorityScope !== scopeKey) {
    stopAuthority()
    authorityScope = scopeKey
    authority = createWorldPresentationAuthority(() => config.value, (kind, targetId, messageId) => {
      void sendPlay(kind, targetId, { messageId, controller }, revision).catch(() => {})
    })
  }
  authority?.receive(source)
}

function flushPendingAutomaticMessages() {
  const pending = pendingAutomaticMessages.splice(0)
  pending.forEach(({ controller, source }) => receiveAutomaticMessage(controller, source))
}

const onMessage = (event: { worldPresentationController?: string, message?: unknown }) => {
  const controller = event.worldPresentationController
  if (!controller || !readyToControl.value || resolveTheaterChatEventChannelId(event) !== scope.channelId) return
  const revision = settings.value?.revision
  if (!revision) return
  const source = serializeTheaterDialogueMessage(event.message)
  if (!source || source.isWhisper || source.isArchived || source.isDeleted) return
  if (notifiedRevision && notifiedRevision !== revision) {
    pendingAutomaticMessages.push({ controller, source })
    if (pendingAutomaticMessages.length > 64) pendingAutomaticMessages.shift()
    return
  }
  receiveAutomaticMessage(controller, source)
}

const onConfigChanged = (event: { argv?: { Options?: { worldId?: string, revision?: string } } }) => {
  const change = event.argv?.Options
  if (change?.worldId !== scope.worldId || !change.revision || change.revision === settings.value?.revision) return
  notifiedRevision = change.revision
  void refresh()
}

type PlaybackEvent = {
  worldPresentationPlayback?: {
    scope?: PresentationScope
    worldId: string
    channelId: string
    kind: WorldPresentationTarget | 'scene' | 'stop' | 'cancelled'
    sceneRevision?: number
    progress?: Progress
    targetId: string
    executionId: string
    revision: string
  }
}

const received = new Set<string>()
const pending = { world: new Map<string, AbortController>(), channel: new Map<string, AbortController>() }
watch(inheritedWorld, shared => {
  if (!shared) return
  pending.world.forEach(request => request.abort())
  players.world.stop()
})
const onPlayback = async ({ worldPresentationPlayback: payload }: PlaybackEvent) => {
  if (payload?.worldId !== scope.worldId || !payload.executionId || lifetime.signal.aborted) return
  const key = payload.scope === 'world' ? 'world' : 'channel'
  if (key === 'channel' && (props.shared || payload.channelId !== scope.channelId)) return
  if (!rememberPresentationId(received, payload.executionId, 1024)) return
  const player = players[key]
  const requests = pending[key]
  if (key === 'world' && inheritedWorld.value) {
    window.parent.postMessage({ type: 'sealchat.embed.presentationPlayback', ...scope, payload }, location.origin)
  }
  if (payload.kind === 'stop') {
    if (payload.targetId) {
      requests.get(payload.targetId)?.abort()
      player.stopEffect(payload.targetId)
      return
    }
    requests.forEach(request => request.abort())
    player.stop()
  }
  if (payload.kind === 'scene' || payload.kind === 'stop' || payload.kind === 'cancelled') {
    if (payload.kind === 'cancelled' && props.canManage) message.warning('演出中止，请检查资源、权限或配置版本')
    update(key, payload.sceneRevision ?? 0, payload.progress)
    return
  }
  if (payload.kind !== 'sequence' && payload.kind !== 'effect') return
  if (key === 'world' && inheritedWorld.value) return
  requests.get(payload.targetId)?.abort()
  const request = new AbortController()
  requests.set(payload.targetId, request)
  try {
    if (viewer && viewerMedia) {
      if (payload.kind !== 'effect') return
      const effect = await readViewerEffect(viewer, payload.executionId, request.signal, viewerMedia)
      if (!effect || request.signal.aborted || effect.id !== payload.targetId) return
      settings.value = { revision: payload.revision, config: { version: 1, effects: [effect], sequences: [] } }
    } else if (payload.revision !== settings.value?.revision) await refresh()
    if (!request.signal.aborted && !lifetime.signal.aborted && payload.revision === settings.value?.revision) {
      void player.play(payload.kind, payload.targetId, payload.executionId)
    }
  } catch {
    // Expired viewer grants are transient and must not be replayed.
  } finally {
    if (requests.get(payload.targetId) === request) requests.delete(payload.targetId)
  }
}

const sendManual = async (kind: WorldPresentationTarget, id: string, mode?: string, destination = target.value) => {
  if (!props.canManage || !settings.value || lifetime.signal.aborted) return false
  const before = scenes[destination].value?.revision
  if (before === undefined || errors.value[destination]) {
    message.error(errors.value[destination] || '现场尚未加载，请稍后重试')
    refreshScene()
    return false
  }
  try {
    await sendPlay(kind, id, { requestId: nanoid() }, settings.value.revision, mode, destination)
    if (lifetime.signal.aborted) return false
    if (isLayer(kind) || kind === 'template' || (kind === 'control' && (id === 'clear' || id === 'reset'))) {
      if (!await confirmWrite(destination, before)) {
        if (!lifetime.signal.aborted) message.error(errors.value[destination])
        return false
      }
    }
    return true
  } catch (err) {
    if (!lifetime.signal.aborted) {
      message.error(chat.connectState !== 'connected' ? '聊天连接已断开，请重连后重试'
        : err instanceof Error && err.message === 'PERMISSION_DENIED' ? '没有演出权限或当前频道已切换'
          : '演出操作失败，请检查资源、权限与配置版本')
      void refreshScene()
      void refresh()
    }
    return false
  }
}

// The scene overlay panel plays saved world text through this host, with its own explicit scope.
const commandText = async (destination: PresentationScope, id: string, revision: string, mode?: 'stop') => {
  if (!props.canManage || lifetime.signal.aborted || !revision) return false
  const channelId = scope.channelId
  if (failed.value || revision !== settings.value?.revision) {
    notifiedRevision = revision
    await refresh()
  }
  if (channelId !== scope.channelId || failed.value || settings.value?.revision !== revision) return false
  if (!config.value.effects.some(effect => effect.id === id && theaterEffectConfigFromObject(effect).kind === 'text')) return false
  return sendManual('effect', id, mode, destination)
}
let control: TextEffectControl | null = null
if (!viewer && !props.shared && !props.embed) {
  watch([() => props.canManage, () => chat.currentWorld?.name, () => chat.curChannel?.name], ([allowed, worldName, channelName]) => {
    if (textEffectControl.value === control) textEffectControl.value = control = null
    if (!allowed) return
    textEffectControl.value = control = {
      worldId: scope.worldId, channelId: scope.channelId, worldName: worldName || scope.worldId, channelName: channelName || scope.channelId,
      play: (destination, id, revision) => commandText(destination, id, revision),
      stop: (destination, id, revision) => commandText(destination, id, revision, 'stop'),
    }
  }, { immediate: true })
}
const onTextCommand = async (event: MessageEvent) => {
  const data = event.data
  if (event.origin !== location.origin || event.source !== window.parent || data?.type !== TEXT_EFFECT_COMMAND
    || data.worldId !== scope.worldId || data.channelId !== scope.channelId) return
  const ok = (data.scope === 'world' || data.scope === 'channel') && typeof data.effectId === 'string'
    && await commandText(data.scope, data.effectId, String(data.revision || ''), data.mode === 'stop' ? 'stop' : undefined)
  window.parent.postMessage({ type: TEXT_EFFECT_RESULT, requestId: data.requestId, ok }, location.origin)
}
if (props.embed && window !== window.parent) window.addEventListener('message', onTextCommand)

const manualPlay = (kind: WorldPresentationTarget, id: string, mode?: string) => {
  const action = kind === 'control' && ({ clear: '清空演出', reset: '恢复默认', stop: '停止播放', restore: '停止并还原' } as Record<string, string>)[id]
  if (!action || (target.value === 'channel' && id !== 'clear')) return sendManual(kind, id, mode)
  const selected = target.value
  const label = selected === 'world' ? `世界「${chat.currentWorld?.name || scope.worldId}」` : `频道「${chat.curChannel?.name || scope.channelId}」`
  return new Promise<boolean>(resolve => {
    dialog.warning({ title: `${action} · ${label}`, content: `此操作将影响${label}的现场。${id === 'clear' ? '所有持续图层将关闭。' : ''}`,
      positiveText: action, negativeText: '取消', onAfterLeave: () => resolve(false),
      onPositiveClick: async () => { resolve(selected === target.value && await sendManual(kind, id, mode)) } })
  })
}

const overrideScene = computed(() => target.value === 'world' && scenes.world.value &&
  !errors.value.world && !errors.value.channel ? scenes.channel.value : undefined)
const followWorld = async (layer?: Layer) => {
  const channel = overrideScene.value
  if (!channel || !props.canManage) return false
  const selected = layers.filter(k => channel.layers[k] && (!layer || k === layer))
  if (!selected.length) return false
  if (selected.length === 1) return sendManual(selected[0], '-', 'default', 'channel')
  return new Promise<boolean>(resolve => {
    dialog.warning({
      title: `让频道「${chat.curChannel?.name || scope.channelId}」跟随世界`,
      content: `将解除${selected.map(k => labels[k]).join('、')}的频道覆盖，并停止本频道的序列和特效。其他频道不受影响。`,
      positiveText: '全部跟随世界', negativeText: '取消', onAfterLeave: () => resolve(false),
      onPositiveClick: async () => {
        if (overrideScene.value?.revision !== channel.revision) {
          message.warning('现场已变化，请重新确认')
          resolve(false)
          return
        }
        resolve(await sendManual('control', 'reset', undefined, 'channel'))
      },
    })
  })
}

const liveControl = computed<WorldPresentationLiveControl>(() => ({
  config: settings.value?.config ?? null,
  error: failed.value ? '演出配置加载失败' : errors.value[target.value],
  scene: scenes[target.value].value,
  inherited: target.value === 'channel' ? scenes.world.value : undefined,
  overrides: overrideScene.value?.layers,
  followWorld,
  scope: target.value,
  selectScope: value => { target.value = value },
  worldName: chat.currentWorld?.name || scope.worldId,
  channelId: scope.channelId,
  channelName: chat.curChannel?.name || scope.channelId,
  activeEffects: target.value === 'channel' ? players.channel.playbacks.value.map(p => p.effectId)
    : inheritedWorld.value ? sharedEffects.value : worldEffects.value,
  play: manualPlay,
  retry: () => { void refresh(); void refreshScene() },
}))

// The console's own save is broadcast too; refresh now so live control never lags behind it.
const onConsoleSaved = (revision: string) => {
  if (revision === settings.value?.revision) return
  notifiedRevision = revision
  void refresh()
}

const open = () => {
  if (!props.canManage || showText.value || textEffectEditorRequest.value) return
  showConsole.value = true
  if (!settings.value || failed.value) void refresh()
}
defineExpose({ open, openText, isOpen: showConsole, isTextOpen: showText, onPlayback, refreshScene, worldEffects })
if (!viewer && !props.shared) chatEvent.on('message-created', onMessage)
if (!viewer) chatEvent.on('world-presentation-updated', onConfigChanged)
chatEvent.on('world-presentation-play', onPlayback)
chatEvent.on('channel-switch-to', onChannelEnter)
void refresh()

onBeforeUnmount(() => {
  clearForwardedText()
  window.removeEventListener('pagehide', clearForwardedText)
  window.removeEventListener('message', onTextCommand)
  if (control && textEffectControl.value === control) textEffectControl.value = null
  if (readyToControl.value) registerControl(false)
  lifetime.abort()
  for (const requests of Object.values(pending)) requests.forEach(request => request.abort())
  viewerMedia?.forEach(url => URL.revokeObjectURL(url))
  stopAuthority()
  pendingAutomaticMessages.length = 0
  chatEvent.off('message-created', onMessage)
  chatEvent.off('world-presentation-updated', onConfigChanged)
  chatEvent.off('world-presentation-play', onPlayback)
  chatEvent.off('channel-switch-to', onChannelEnter)
})
</script>

<template>
  <!-- Keep the focus trap mounted: toggling it remounts the panel and cancels its editor request. -->
  <NModal v-model:show="showText" preset="card" title="特效文字"
    :close-on-esc="!textEffectEditorRequest" style="width:min(640px, 96vw); max-width:96vw; max-height:92dvh; overflow:auto">
    <TextEffectPanel v-if="showText" />
  </NModal>
  <Teleport to="body">
    <div v-if="(embed || observer) && visibility === 'visible'" style="position: fixed; inset: 0; z-index: 880; pointer-events: none" inert>
      <ParticleHost v-if="owns('particles') && !hideParticles && visibleParticles.length" :viewer="viewer" :key="liveScene?.layers.particles?.execution" />
      <ForegroundMedia v-if="owns('foreground') && !hideForeground && !temporarilyHidden && effective.enabled && effective.attachmentId" :settings="effective" :viewer="observer" />
    </div>
    <!-- Above the foreground and below the board, like the screen overlay in a chat window. -->
    <div v-if="drawsText && (visibleTextEffects.length || textEffectTool)" :style="{ position: 'fixed', inset: 0, zIndex: showConsole || textEffectTool ? 4000 : 885, pointerEvents: 'none' }">
      <TextEffectLayer />
    </div>
    <div v-if="board?.document" style="position: fixed; inset: 0; z-index: 890; pointer-events: none; clip-path: var(--presentation-board-clip, none)" inert>
      <PresentationBoard :key="`${boardSource}:${board.id}:${board.revision}:${liveScene?.layers.board?.execution}`" :world-id="worldId" :board="boardSource" :viewer="viewer"
        :document="board.document" :style="{ animationDuration: `${liveScene?.transitionMs || 0}ms` }" />
    </div>
  </Teleport>
  <!-- Above the open console so the admin sees what they play live. -->
  <WorldPresentationOverlay v-if="!inheritedWorld" :world-id="worldId" :playbacks="players.world.playbacks.value" text-scope="world" :viewer-media="viewerMedia" :elevated="showConsole" />
  <WorldPresentationOverlay :world-id="worldId" :playbacks="players.channel.playbacks.value" text-scope="channel" :text-forwarded="forwardsText" :viewer-media="viewerMedia" :elevated="showConsole" />
  <WorldPresentationConsoleModal
    v-if="canManage"
    v-model:show="showConsole"
    :world-id="worldId"
    :live="liveControl"
    @saved="onConsoleSaved"
  />
</template>
