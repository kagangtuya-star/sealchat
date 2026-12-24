import type { TheaterStageStore } from '../stage/StageStore'
import { canStageObjectRunSavedAction, isStageActionTarget, normalizeStageActionSchedule, resolveStageEmbedEventActions } from '../shared/stage-types'
import { sequenceStepAction } from '../shared/stage-actions'
import { runStageActionSequence, STAGE_ACTION_CANCELLED } from '../stage/theater-action-sequence-runtime'
import { theaterSequencesFromServerState } from '../sequences/theater-sequence-types'
import { TheaterBridgeClient, TheaterBridgeRequestError } from './TheaterBridgeClient'
import {
  negotiateTheaterBridgeVersion,
  THEATER_CHAT_MESSAGE_EVENT_NAMES,
  THEATER_STAGE_CAPABILITIES,
  createTheaterBridgeMessage,
  isNewerCharacterSnapshot,
  stageActionSchema,
  type ApplyScenePayload,
  type AudioPlaybackSnapshotApplyPayload,
  type AudioPlaybackSnapshotApplyResult,
  type AudioPlaybackSnapshotReadResult,
  type BridgeErrorResult,
  type ChatCharacterReadResult,
  type ChatCharactersSnapshotPayload,
  type ChatComposerInsertPayload,
  type ChatComposerInsertResult,
  type ChatClueAccessReadResult,
  type ChatClueOptionsReadResult,
  type ChatMessageSendPayload,
  type ChatMessageSendResult,
  type InitializePayload,
  type InitializedPayload,
  type OpenCharacterCardPayload,
  type OpenCharacterCardResult,
  type ReadyPayload,
  type SelectCharacterPayload,
  type SelectCharacterResult,
  type SelectCharacterVariantPayload,
  type StageAction,
  type StageActionTriggeredPayload,
  type StageSequenceTriggeredPayload,
  type TheaterBridgeContext,
  type TheaterDialogueMessagePayload,
  type TheaterDialogueMessageRemovedPayload,
  type TheaterBridgeMessage,
  type TheaterBridgeVersion,
} from './theater-bridge-protocol'
import { MemoryTransport, PostMessageTransport } from './theater-bridge-transport'

interface TheaterHostBridgeOptions {
  context: TheaterBridgeContext
  stageStore: TheaterStageStore
  getChatWindow: () => Window | null
  origin: string
  userId: string
  permissions: readonly string[]
  stageCapabilities?: readonly string[]
  now?: () => number
  chatQueueLimit?: number
  chatQueueTtlMs?: number
  debug?: boolean | (() => boolean)
  onChatOnlineChange?: (online: boolean) => void
  onChatBridgeStatusChange?: (status: TheaterChatBridgeStatus) => void
  onCharacterSnapshotChange?: (snapshot: ChatCharactersSnapshotPayload) => void
  onChatMessageCreated?: (payload: TheaterDialogueMessagePayload) => void
  onChatMessageUpdated?: (payload: TheaterDialogueMessagePayload) => void
  onChatMessageRemoved?: (payload: TheaterDialogueMessageRemovedPayload) => void
  triggerStageAction?: (payload: StageActionTriggeredPayload) => Promise<boolean | StageAction | typeof STAGE_ACTION_CANCELLED>
  triggerStageActionBatch?: (payloads: readonly StageActionTriggeredPayload[]) => Promise<boolean>
  triggerSequenceScene?: (payload: StageSequenceTriggeredPayload, sceneId: string, stepId: string, loop: number) => Promise<void>
  playStageEffect?: (effectId: string, triggerId?: string, stop?: boolean) => boolean
  playAutomaticText?: (effectId: string, execution: string, stop: boolean) => boolean
  onSceneApplied?: (sceneId: string) => void
}

export type TheaterChatBridgeStatus =
  | 'connecting'
  | 'connected'
  | 'reconnecting'
  | 'disconnected'
  | 'manual-disconnected'
  | 'error'

const CHAT_BRIDGE_PERMISSIONS = [
  'chat.message.send',
  'chat.composer.insert',
  'chat.character.read',
  'chat.character.select',
  'chat.character.variant.select',
  'chat.character.card.open',
] as const

const CHAT_COMMAND_PERMISSIONS: Record<string, string> = {
  'chat.message.send': 'chat.message.send',
  'chat.composer.insert': 'chat.composer.insert',
  'chat.character.read': 'chat.character.read',
  'chat.character.select': 'chat.character.select',
  'chat.character.variant.select': 'chat.character.variant.select',
  'chat.character.card.open': 'chat.character.card.open',
  'chat.audio.playback.snapshot.read': 'chat.audio.playback.snapshot.read',
  'chat.audio.playback.snapshot.apply': 'chat.audio.playback.snapshot.apply',
  'chat.clue.options.read': 'chat.clue.options.read',
  'chat.clue.access.read': 'chat.clue.access.read',
}

const sameStageAction = (left: StageAction, right: StageAction) => {
  if (left.id !== right.id || left.type !== right.type) return false
  const leftSchedule = normalizeStageActionSchedule(left.schedule)
  const rightSchedule = normalizeStageActionSchedule(right.schedule)
  if (leftSchedule.delayMs !== rightSchedule.delayMs) return false
  switch (left.type) {
    case 'chat.send':
      return right.type === 'chat.send'
        && left.payload.content === right.payload.content
        && left.payload.channelId === right.payload.channelId
        && left.payload.characterId === right.payload.characterId
    case 'chat.random-table':
      // Random tables execute on the server using objectId/actionId. The
      // client payload may be normalized or redacted after a snapshot reload.
      return right.type === 'chat.random-table'
    case 'chat.insert':
      return right.type === 'chat.insert' && left.payload.content === right.payload.content
    case 'scene.apply':
      return right.type === 'scene.apply' && left.payload.sceneId === right.payload.sceneId
    case 'effect.play':
      return right.type === 'effect.play' && left.payload.effectId === right.payload.effectId && !!left.payload.stop === !!right.payload.stop
    case 'object.toggle':
      return right.type === 'object.toggle' && left.payload.objectId === right.payload.objectId
    case 'object.trigger':
      return right.type === 'object.trigger' && left.payload.objectId === right.payload.objectId
    case 'clue.execute':
      // Clue action payloads are redacted for ordinary members.
      return right.type === 'clue.execute'
    case 'action.sequence':
      return right.type === 'action.sequence' && JSON.stringify(left.payload) === JSON.stringify(right.payload)
  }
}

export const mergeTheaterBridgePermissions = (
  stagePermissions: readonly string[],
  canControlStage = false,
  canManageClues = false,
): string[] => [...new Set([
  ...(canControlStage ? [
    'stage.control',
    'chat.audio.playback.snapshot.read',
    'chat.audio.playback.snapshot.apply',
  ] : []),
  ...(canManageClues ? ['chat.clue.options.read', 'chat.clue.access.read'] : []),
  ...stagePermissions,
  ...CHAT_BRIDGE_PERMISSIONS,
])]

export class TheaterHostBridge {
  private static readonly CHAT_QUEUE_LIMIT = 32
  private static readonly CHAT_QUEUE_TTL_MS = 6_000
  private static readonly OBJECT_TRIGGER_MAX_DEPTH = 16
  private readonly chatTransport: PostMessageTransport
  private readonly hostStageTransport: MemoryTransport
  private readonly stageTransport: MemoryTransport
  private readonly hostClient: TheaterBridgeClient
  private readonly stageClient: TheaterBridgeClient
  private readonly stageCapabilities: readonly string[]
  private readonly stageCapabilitySet: ReadonlySet<string>
  private routerUnsubscribers: Array<() => void> = []
  private chatOnline = false
  private chatBridgeStatus: TheaterChatBridgeStatus = 'disconnected'
  private chatBridgeManuallyDisconnected = false
  private chatBridgeEpoch = 0
  private readonly chatEventEpochs = new Map<string, number>()
  private started = false
  private pendingChatMessages: Array<{ message: TheaterBridgeMessage, expiresAt: number }> = []
  private readonly runningSequenceActions = new Set<string>()
  private readonly sequentialActionExecutions = new Map<string, Promise<void>>()
  private readonly parallelActionExecutions = new Map<string, StageActionTriggeredPayload[]>()
  private readonly actionScheduleTimers = new Map<number, () => void>()
  private sequenceGeneration = 0
  private sequenceLifetime = new AbortController()
  private chatVersion: TheaterBridgeVersion = '1.0'
  private characterSnapshot: ChatCharactersSnapshotPayload = {
    revision: 0,
    updatedAt: 0,
    activeIdentityId: null,
    characters: [],
  }

  constructor(private readonly options: TheaterHostBridgeOptions) {
    this.stageCapabilities = options.stageCapabilities || THEATER_STAGE_CAPABILITIES
    this.stageCapabilitySet = new Set(this.stageCapabilities)
    ;[this.hostStageTransport, this.stageTransport] = MemoryTransport.createPair()
    this.chatTransport = new PostMessageTransport({
      receiveWindow: window,
      targetWindow: options.getChatWindow,
      expectedSource: options.getChatWindow,
      targetOrigin: options.origin,
      expectedOrigin: options.origin,
      onRejected: (reason, error) => this.debug('postMessage rejected', { reason, error }),
    })
    this.hostClient = new TheaterBridgeClient({
      endpoint: 'host',
      context: options.context,
      transport: this.chatTransport,
      debug: options.debug,
    })
    this.stageClient = new TheaterBridgeClient({
      endpoint: 'stage',
      context: options.context,
      transport: this.stageTransport,
      capabilities: this.stageCapabilities,
      debug: options.debug,
    })
    this.registerHandlers()
  }

  async start() {
    if (this.started) return
    this.started = true
    this.setChatBridgeStatus('connecting')
    await this.hostStageTransport.connect()
    this.routerUnsubscribers = [
      this.chatTransport.subscribe((message) => this.routeFromChat(message)),
      this.hostStageTransport.subscribe((message) => this.routeFromStage(message)),
    ]
    await Promise.all([this.hostClient.connect(), this.stageClient.connect()])
  }

  setPermissions(permissions: readonly string[]) {
    const target = this.options.permissions as string[]
    target.splice(0, target.length, ...new Set(permissions))
    if (this.started && this.chatOnline) this.sendPermissionsUpdate()
  }

  stop() {
    if (!this.started) return
    this.started = false
    this.chatBridgeEpoch += 1
    this.chatEventEpochs.clear()
    this.sequenceGeneration += 1
    this.sequenceLifetime.abort()
    this.sequenceLifetime = new AbortController()
    this.runningSequenceActions.clear()
    this.sequentialActionExecutions.clear()
    this.parallelActionExecutions.clear()
    this.actionScheduleTimers.forEach((finish, timer) => {
      window.clearTimeout(timer)
      finish()
    })
    this.actionScheduleTimers.clear()
    this.setChatOnline(false)
    this.pendingChatMessages = []
    this.routerUnsubscribers.forEach((unsubscribe) => unsubscribe())
    this.routerUnsubscribers = []
    this.hostClient.disconnect()
    this.stageClient.disconnect()
    this.hostStageTransport.disconnect()
    this.chatBridgeManuallyDisconnected = false
    this.setChatBridgeStatus('disconnected')
  }

  handleChatFrameLoad() {
    this.chatBridgeEpoch += 1
    this.chatEventEpochs.clear()
    this.setChatOnline(false)
    if (!this.chatBridgeManuallyDisconnected) this.setChatBridgeStatus('connecting')
  }

  disconnectChatBridge() {
    if (this.chatBridgeManuallyDisconnected) return
    this.chatBridgeManuallyDisconnected = true
    this.chatBridgeEpoch += 1
    this.chatEventEpochs.clear()
    this.setChatOnline(false)
    this.clearChatQueue('BRIDGE_DISABLED', 'Theater chat bridge is disabled')
    this.setChatBridgeStatus('manual-disconnected')
    try {
      this.hostClient.sendSystem('chat', 'system.suspend', {})
    } catch (error) {
      this.debug('chat bridge suspend failed', error)
    }
  }

  reconnectChatBridge() {
    if (!this.started) {
      throw new TheaterBridgeRequestError('BRIDGE_NOT_READY', 'Theater bridge is not ready')
    }
    if (!this.chatBridgeManuallyDisconnected && this.chatOnline) return
    this.chatBridgeManuallyDisconnected = false
    this.chatBridgeEpoch += 1
    this.chatEventEpochs.clear()
    this.setChatOnline(false)
    this.setChatBridgeStatus('reconnecting')
    try {
      this.hostClient.sendSystem('chat', 'system.initialize', this.buildInitializePayload())
    } catch (error) {
      this.setChatBridgeStatus('error')
      throw error
    }
  }

  triggerStageAction(payload: StageActionTriggeredPayload) {
    if (!this.started) return
    try {
      this.stageClient.emit('host', 'stage.action.triggered', payload)
    } catch (error) {
      this.debug('invalid stage action rejected', error)
    }
  }

  triggerStageSequence(payload: StageSequenceTriggeredPayload) {
    if (!this.started) return
    try {
      this.stageClient.emit('host', 'stage.sequence.triggered', payload)
    } catch (error) {
      this.debug('invalid stage sequence rejected', error)
    }
  }

  async sendChatMessage(payload: ChatMessageSendPayload) {
    if (!this.started) {
      throw new TheaterBridgeRequestError('BRIDGE_NOT_READY', 'Theater bridge is not ready')
    }
    this.assertChatBridgeEnabled()
    return this.stageClient.request<ChatMessageSendPayload, ChatMessageSendResult>(
      'chat',
      'chat.message.send',
      payload,
    )
  }

  readChatAudioPlaybackSnapshot() {
    this.assertChatBridgeEnabled()
    return this.stageClient.request<Record<string, never>, AudioPlaybackSnapshotReadResult>(
      'chat',
      'chat.audio.playback.snapshot.read',
      {},
    )
  }

  // Only a server-authorized local chat.insert descriptor enters this path.
  insertRendererChat(payload: ChatComposerInsertPayload) {
    this.assertChatBridgeEnabled()
    return this.stageClient.request<ChatComposerInsertPayload, ChatComposerInsertResult>('chat', 'chat.composer.insert', payload)
  }

  applyChatAudioPlaybackSnapshot(payload: AudioPlaybackSnapshotApplyPayload) {
    this.assertChatBridgeEnabled()
    const capability = 'chat.audio.playback.snapshot.apply'
    if (!this.options.permissions.includes(capability)) {
      throw new TheaterBridgeRequestError('PERMISSION_DENIED', '当前账号没有音乐控制权限')
    }
    if (!this.chatOnline) {
      throw new TheaterBridgeRequestError('BRIDGE_NOT_READY', '聊天桥接尚未连接')
    }
    if (!this.stageClient.supports('chat', capability)) {
      throw new TheaterBridgeRequestError('CAPABILITY_UNAVAILABLE', '当前聊天端不支持应用场景音乐')
    }
    return this.stageClient.request<AudioPlaybackSnapshotApplyPayload, AudioPlaybackSnapshotApplyResult>(
      'chat',
      capability,
      payload,
    )
  }

  selectChatCharacter(identityId: string) {
    this.assertChatBridgeEnabled()
    return this.stageClient.request<SelectCharacterPayload, SelectCharacterResult>(
      'chat',
      'chat.character.select',
      { identityId },
    ).then((result) => {
      if (result.ok) this.applyCharacterSnapshot(result.snapshot)
      return result
    })
  }

  selectChatCharacterVariant(identityId: string, variantId: string | null) {
    this.assertChatBridgeEnabled()
    return this.stageClient.request<SelectCharacterVariantPayload, SelectCharacterResult>(
      'chat',
      'chat.character.variant.select',
      { identityId, variantId },
    ).then((result) => {
      if (result.ok) this.applyCharacterSnapshot(result.snapshot)
      return result
    })
  }

  openCharacterCard(identityId: string) {
    this.assertChatBridgeEnabled()
    return this.stageClient.request<OpenCharacterCardPayload, OpenCharacterCardResult>(
      'chat',
      'chat.character.card.open',
      { identityId },
    )
  }

  readClueOptions() {
    this.assertChatBridgeEnabled()
    return this.stageClient.request<Record<string, never>, ChatClueOptionsReadResult>('chat', 'chat.clue.options.read', {})
  }

  readClueAccess(clueId: string) {
    this.assertChatBridgeEnabled()
    return this.stageClient.request<{ clueId: string }, ChatClueAccessReadResult>('chat', 'chat.clue.access.read', { clueId })
  }

  private registerHandlers() {
    this.hostClient.onSystem<ReadyPayload>('system.ready', (payload, message) => {
      if (message.source !== 'chat' || payload.endpoint !== 'chat') return
      const version = negotiateTheaterBridgeVersion(payload.supportedVersions)
      if (!version) {
        this.debug('chat version rejected', payload.supportedVersions)
        return
      }
      this.chatVersion = version
      this.chatTransport.setVersion(version)
      this.hostClient.setRemoteVersion('chat', version)
      this.stageClient.setRemoteVersion('chat', version)
      if (this.chatBridgeManuallyDisconnected) {
        this.setChatOnline(false)
        this.setChatBridgeStatus('manual-disconnected')
        return
      }
      this.chatBridgeEpoch += 1
      this.chatEventEpochs.clear()
      this.setChatBridgeStatus('connecting')
      this.setChatOnline(false)
      this.hostClient.setRemoteCapabilities('chat', payload.capabilities)
      this.stageClient.setRemoteCapabilities('chat', payload.capabilities)
      try {
        this.hostClient.sendSystem('chat', 'system.initialize', this.buildInitializePayload())
      } catch (error) {
        this.setChatBridgeStatus('error')
        this.debug('chat initialize failed', error)
      }
    })

    this.hostClient.onSystem<InitializedPayload>('system.initialized', (payload, message) => {
      if (
        message.source !== 'chat'
        || payload.endpoint !== 'chat'
        || payload.selectedVersion !== this.chatVersion
      ) return
      if (this.chatBridgeManuallyDisconnected) {
        this.setChatOnline(false)
        this.setChatBridgeStatus('manual-disconnected')
        return
      }
      this.hostClient.setRemoteCapabilities('chat', payload.capabilities)
      this.stageClient.setRemoteCapabilities('chat', payload.capabilities)
      this.setChatOnline(true)
      this.setChatBridgeStatus('connected')
    })

    this.stageClient.onCommand('stage.scene.read', () => ({
      ok: true as const,
      state: this.options.stageStore.getSnapshot(),
    }))

    this.stageClient.onCommand<ApplyScenePayload>('stage.scene.apply', (payload) => this.applyScene(payload))

    const applyCharacterEvent = (payload: ChatCharactersSnapshotPayload, message: TheaterBridgeMessage) => {
      if (!this.acceptChatEvent(message)) return
      this.applyCharacterSnapshot(payload)
    }
    this.stageClient.onEvent<ChatCharactersSnapshotPayload>('chat.character.updated', applyCharacterEvent)
    this.stageClient.onEvent<ChatCharactersSnapshotPayload>('chat.character.selected', applyCharacterEvent)
    this.stageClient.onEvent<ChatCharactersSnapshotPayload>('chat.character.appearance.updated', applyCharacterEvent)
    this.stageClient.onEvent<ChatCharactersSnapshotPayload>('chat.character.variant.selected', applyCharacterEvent)
    this.stageClient.onEvent<TheaterDialogueMessagePayload>('chat.message.created', (payload, message) => {
      if (!this.acceptChatEvent(message)) return
      this.options.onChatMessageCreated?.(structuredClone(payload))
    })
    this.stageClient.onEvent<TheaterDialogueMessagePayload>('chat.message.updated', (payload, message) => {
      if (!this.acceptChatEvent(message)) return
      this.options.onChatMessageUpdated?.(structuredClone(payload))
    })
    this.stageClient.onEvent<TheaterDialogueMessageRemovedPayload>('chat.message.removed', (payload, message) => {
      if (!this.acceptChatEvent(message)) return
      this.options.onChatMessageRemoved?.(structuredClone(payload))
    })
  }

  private routeFromChat(message: TheaterBridgeMessage) {
    if (message.source !== 'chat' || message.target !== 'stage') return
    if (!this.matchesContext(message)) return
    if (this.chatBridgeManuallyDisconnected) {
      this.rejectCommand(message, 'BRIDGE_DISABLED', 'Theater chat bridge is disabled')
      return
    }
    if (!this.chatOnline) {
      this.rejectCommand(message, 'ENDPOINT_OFFLINE', 'Theater chat endpoint is not initialized')
      return
    }
    if (
      message.kind === 'event'
      && THEATER_CHAT_MESSAGE_EVENT_NAMES.includes(message.name as typeof THEATER_CHAT_MESSAGE_EVENT_NAMES[number])
    ) {
      if (!this.hostClient.supports('chat', message.name)) {
        this.debug('chat message source capability unavailable', message.name)
        return
      }
      if (!this.stageCapabilitySet.has(message.name)) {
        this.debug('stage message capability unavailable', message.name)
        return
      }
    }
    if (message.kind === 'command'
      && !this.stageCapabilitySet.has(message.name)) {
      this.rejectCommand(message, 'CAPABILITY_UNAVAILABLE', `Stage capability unavailable: ${message.name}`)
      return
    }
    if (message.kind === 'command'
      && message.name === 'stage.scene.apply'
      && !this.options.permissions.includes('stage.scene.switch')) {
      this.rejectCommand(message, 'PERMISSION_DENIED', 'Missing permission: stage.scene.switch')
      return
    }
    try {
      if (message.kind === 'event') this.chatEventEpochs.set(message.id, this.chatBridgeEpoch)
      this.hostStageTransport.send(message)
    } catch (error) {
      this.chatEventEpochs.delete(message.id)
      this.rejectCommand(message, 'ROUTE_FAILED', error instanceof Error ? error.message : String(error))
    }
  }

  private routeFromStage(message: TheaterBridgeMessage) {
    if (message.source !== 'stage') return
    if (!this.matchesContext(message)) return
    if (message.target === 'host') {
      if (message.kind === 'event' && message.name === 'stage.action.triggered') {
        void this.handleStageActionTriggered(message.payload as StageActionTriggeredPayload)
      } else if (message.kind === 'event' && message.name === 'stage.sequence.triggered') {
        void this.executeTheaterSequence(message.payload as StageSequenceTriggeredPayload)
      }
      return
    }
    if (message.target !== 'chat') return
    if (this.chatBridgeManuallyDisconnected) {
      if (message.kind === 'command') {
        this.rejectStageCommand(message, 'BRIDGE_DISABLED', 'Theater chat bridge is disabled')
      }
      return
    }
    if (message.kind === 'command') {
      if (!this.hostClient.supports('chat', message.name)) {
        this.rejectStageCommand(message, 'CAPABILITY_UNAVAILABLE', `Chat capability unavailable: ${message.name}`)
        return
      }
      const requiredPermission = CHAT_COMMAND_PERMISSIONS[message.name] || ''
      if (!requiredPermission || !this.options.permissions.includes(requiredPermission)) {
        this.rejectStageCommand(message, 'PERMISSION_DENIED', `Missing permission: ${requiredPermission || message.name}`)
        return
      }
    }
    if (!this.chatOnline) {
      this.queueChatMessage(message)
      return
    }
    if (
      message.kind === 'event'
      && !this.hostClient.supports('chat', message.name)
    ) {
      this.debug('chat capability unavailable', message.name)
      return
    }
    try {
      this.chatTransport.send(message)
    } catch (error) {
      this.debug('stage route failed', error)
    }
  }

  private async handleStageActionTriggered(payload: StageActionTriggeredPayload) {
    if (payload.execution?.mode === 'parallel') {
      const key = payload.execution.id
      const batch = this.parallelActionExecutions.get(key) || []
      batch.push(payload)
      if (batch.length < payload.execution.total) {
        this.parallelActionExecutions.set(key, batch)
        return
      }
      this.parallelActionExecutions.delete(key)
      await this.executeParallelStageActions(batch)
      return
    }
    if (payload.execution?.mode !== 'sequential') {
      await this.executeStageActionTriggered(payload)
      return
    }
    const key = payload.execution.id
    const previous = this.sequentialActionExecutions.get(key) || Promise.resolve()
    const generation = this.sequenceGeneration
    const current = previous.catch(() => undefined).then(async () => {
      if (!this.started || generation !== this.sequenceGeneration) return
      await this.executeSequentialStageAction(payload, generation)
    })
    this.sequentialActionExecutions.set(key, current)
    try {
      await current
    } finally {
      if (payload.execution.index === payload.execution.total - 1 && this.sequentialActionExecutions.get(key) === current) {
        this.sequentialActionExecutions.delete(key)
      }
    }
  }

  private async executeParallelStageActions(
    payloads: readonly StageActionTriggeredPayload[],
    execute: (payload: StageActionTriggeredPayload) => Promise<void | typeof STAGE_ACTION_CANCELLED> = (payload) => this.executeStageActionTriggered(payload),
  ) {
    const ordered = [...payloads].sort((left, right) => (left.execution?.index || 0) - (right.execution?.index || 0))
    if (
      ordered.length > 1
      && ordered.every((payload) => payload.action.type === 'object.toggle')
      && this.options.triggerStageActionBatch
    ) {
      try {
        await this.options.triggerStageActionBatch(ordered)
      } catch (error) {
        this.debug('stage action batch failed', error)
      }
      return
    }
    const results = await Promise.all(ordered.map(execute))
    if (results.some((result) => result === STAGE_ACTION_CANCELLED)) return STAGE_ACTION_CANCELLED
  }

  private async executeSequentialStageAction(
    payload: StageActionTriggeredPayload,
    generation: number,
  ) {
    const schedule = normalizeStageActionSchedule(payload.action.schedule)
    await this.executeStageActionTriggered(payload)
    if (
      payload.execution
      && payload.execution.index < payload.execution.total - 1
    ) await this.waitForActionSchedule(schedule.delayMs, generation)
  }

  private waitForActionSchedule(delayMs: number, generation: number) {
    if (delayMs <= 0 || !this.started || generation !== this.sequenceGeneration) return Promise.resolve()
    return new Promise<void>((resolve) => {
      let timer = 0
      const finish = () => {
        this.actionScheduleTimers.delete(timer)
        resolve()
      }
      timer = window.setTimeout(finish, delayMs)
      this.actionScheduleTimers.set(timer, finish)
    })
  }

  private async executeStageActionTriggered(payload: StageActionTriggeredPayload) {
    return this.executeValidatedSavedObjectAction(payload)
  }

  private async executeValidatedSavedObjectAction(
    payload: StageActionTriggeredPayload,
    objectTriggerChain: ReadonlySet<string> = new Set(),
  ): Promise<void | typeof STAGE_ACTION_CANCELLED> {
    if (!this.options.permissions.includes('stage.action.trigger')) {
      this.debug('stage action permission denied', payload.actionId)
      return
    }
    const object = this.options.stageStore.activeObjects.value[payload.objectId]
    // Click targets run any saved action; an iframe only runs actions bound to
    // its embed events. object.trigger below keeps the click-target rule.
    if (!object || !object.interactive || !canStageObjectRunSavedAction(object, payload.actionId)) {
      this.debug('stage action object rejected', payload.objectId)
      return
    }
    if (object.type === 'iframe' && (!payload.embedEvent || !resolveStageEmbedEventActions(object, payload.embedEvent.topic).some(action => action.id === payload.actionId))) {
      this.debug('stage embed event context rejected', payload.actionId)
      return
    }
    const action = object.actions.find((item) => item.id === payload.actionId)
    if (!action || !sameStageAction(action, payload.action)) {
      this.debug('stage action payload rejected', payload.actionId)
      return
    }
    try {
      return await this.executeSavedObjectAction({ ...payload, action }, objectTriggerChain)
    } catch (error) {
      this.debug('stage action failed', error)
    }
  }

  private async executeSavedObjectAction(
    payload: StageActionTriggeredPayload,
    objectTriggerChain: ReadonlySet<string> = new Set(),
  ): Promise<void | typeof STAGE_ACTION_CANCELLED> {
    const action = payload.action
    if (action.type === 'action.sequence') {
      return this.executeStageActionSequence(payload.objectId, action, objectTriggerChain, payload.embedEvent)
    }
    // object.trigger stays host-local; only the target's saved actions use the callback.
    if ((action.type !== 'object.trigger' || payload.embedEvent) && this.options.triggerStageAction) {
      const handled = await this.options.triggerStageAction(payload)
      if (handled === STAGE_ACTION_CANCELLED) return STAGE_ACTION_CANCELLED
      if (handled === true) return
      if (handled) return this.executeStageAction(handled, objectTriggerChain)
    }
    // Embed event actions must complete the server receipt check before any
    // host-local execution, including object.trigger and local descriptors.
    if (payload.embedEvent) return
    return this.executeStageAction(action, objectTriggerChain)
  }

  private async executeObjectTriggerAction(
    objectId: string,
    objectTriggerChain: ReadonlySet<string>,
  ): Promise<void | typeof STAGE_ACTION_CANCELLED> {
    if (!this.options.permissions.includes('stage.action.trigger')) {
      throw new TheaterBridgeRequestError('PERMISSION_DENIED', 'Missing permission: stage.action.trigger')
    }
    if (objectTriggerChain.has(objectId) || objectTriggerChain.size >= TheaterHostBridge.OBJECT_TRIGGER_MAX_DEPTH) {
      this.debug('object trigger recursion cancelled', objectId)
      return STAGE_ACTION_CANCELLED
    }
    const object = this.options.stageStore.activeObjects.value[objectId]
    if (!object) throw new TheaterBridgeRequestError('OBJECT_NOT_FOUND', `Object not found: ${objectId}`)
    if (!object.visible || !object.interactive || !isStageActionTarget(object.type)) {
      this.debug('object trigger target rejected', objectId)
      return STAGE_ACTION_CANCELLED
    }
    // Copy the ancestry per invocation so parallel siblings never lock one another.
    const chain = new Set(objectTriggerChain).add(objectId)
    const actions = object.actions.flatMap((action) => {
      const parsed = stageActionSchema.safeParse(action)
      return parsed.success ? [parsed.data] : []
    })
    const payloads = actions.map((action) => ({ objectId, actionId: action.id, action }))
    if (object.metadata.actionExecutionMode !== 'sequential') {
      return this.executeParallelStageActions(payloads, (payload) => this.executeValidatedSavedObjectAction(payload, chain))
    }
    const generation = this.sequenceGeneration
    for (const [index, payload] of payloads.entries()) {
      if (!this.started || generation !== this.sequenceGeneration) return STAGE_ACTION_CANCELLED
      const result = await this.executeValidatedSavedObjectAction(payload, chain)
      if (result === STAGE_ACTION_CANCELLED) return result
      if (index < payloads.length - 1) {
        await this.waitForActionSchedule(normalizeStageActionSchedule(payload.action.schedule).delayMs, generation)
      }
    }
  }

  private async executeStageActionSequence(
    objectId: string,
    action: Extract<StageAction, { type: 'action.sequence' }>,
    objectTriggerChain: ReadonlySet<string> = new Set(),
    embedEvent?: StageActionTriggeredPayload['embedEvent'],
  ): Promise<void | typeof STAGE_ACTION_CANCELLED> {
    const key = `${objectId}:${action.id}`
    if (this.runningSequenceActions.has(key)) return
    const generation = this.sequenceGeneration
    this.runningSequenceActions.add(key)
    try {
      return await runStageActionSequence(action.payload.steps, async (step) => {
        if (!this.started || generation !== this.sequenceGeneration) {
          throw new TheaterBridgeRequestError('CANCELLED', 'Stage action sequence cancelled')
        }
        return this.executeSavedObjectAction({
          objectId,
          actionId: action.id,
          stepId: step.id,
          ...(embedEvent ? { embedEvent } : {}),
          action: sequenceStepAction(step),
        }, objectTriggerChain)
      })
    } finally {
      this.runningSequenceActions.delete(key)
    }
  }

  private async executeTheaterSequence(payload: StageSequenceTriggeredPayload) {
    if (!this.options.permissions.includes('stage.action.trigger')) {
      this.debug('stage sequence permission denied', payload.sequenceId)
      return
    }
    // Execute only the saved active-scene configuration, never client-provided steps.
    const sequence = theaterSequencesFromServerState(this.options.stageStore.state.liveState.serverState)
      .find((item) => item.id === payload.sequenceId)
    if (!sequence || !sequence.enabled || !sequence.steps.length) {
      this.debug('stage sequence rejected', payload.sequenceId)
      return
    }
    const key = `theater-sequence:${this.options.stageStore.state.activeSceneId}:${sequence.id}`
    if (this.runningSequenceActions.has(key)) return
    const generation = this.sequenceGeneration
    let expectedSceneId = this.options.stageStore.state.activeSceneId
    const sourceSceneId = expectedSceneId
    const trigger = sequence.triggers.find(item => item.id === payload.triggerId)
    this.runningSequenceActions.add(key)
    try {
      for (let loopIndex = 0; loopIndex < sequence.loopCount; loopIndex += 1) {
        if (
          !this.started || generation !== this.sequenceGeneration
          || this.options.stageStore.state.activeSceneId !== expectedSceneId
        ) return
        const result = await runStageActionSequence(sequence.steps, async (step) => {
          if (
            !this.started || generation !== this.sequenceGeneration
            || !this.options.permissions.includes('stage.action.trigger')
            || this.options.stageStore.state.activeSceneId !== expectedSceneId
          ) return STAGE_ACTION_CANCELLED
          if (sourceSceneId === expectedSceneId && !theaterSequencesFromServerState(this.options.stageStore.state.liveState.serverState)
            .some(item => item.enabled && item.id === sequence.id && item.steps.some(s => s.id === step.id && !s.disabled))) {
            return STAGE_ACTION_CANCELLED
          }
          if (step.action.type === 'object.trigger' && step.sceneId && step.sceneId !== expectedSceneId) {
            return STAGE_ACTION_CANCELLED
          }
          // A click is local to its originator. Only message triggers can rely on
          // another client evaluating the same event and switching the scene.
          if (step.action.type === 'scene.apply' && !this.options.permissions.includes('stage.scene.switch')) {
            if (trigger?.type === 'component.click') {
              if (!sourceSceneId || !this.options.triggerSequenceScene) return STAGE_ACTION_CANCELLED
              await this.options.triggerSequenceScene(payload, sourceSceneId, step.id, loopIndex)
              if (this.options.stageStore.state.activeSceneId !== step.action.payload.sceneId) return STAGE_ACTION_CANCELLED
            }
            expectedSceneId = step.action.payload.sceneId
            return
          }
          if (trigger && step.action.type === 'effect.play' && this.options.playAutomaticText?.(
            step.action.payload.effectId, `${payload.executionId}:${loopIndex}:${step.id}`, !!step.action.payload.stop,
          )) return
          const execution = this.executeStageAction({
            ...sequenceStepAction(step),
            id: `${payload.executionId}:${loopIndex}:${step.id}`,
          })
          if (
            step.action.type === 'scene.apply'
            && this.options.stageStore.state.activeSceneId === step.action.payload.sceneId
          ) {
            expectedSceneId = step.action.payload.sceneId
          }
          return await execution
        }, this.sequenceLifetime.signal)
        if (result === STAGE_ACTION_CANCELLED) return
      }
    } catch (error) {
      this.debug('stage sequence failed', error)
    } finally {
      this.runningSequenceActions.delete(key)
    }
  }

  private async executeStageAction(
    action: StageAction,
    objectTriggerChain: ReadonlySet<string> = new Set(),
  ): Promise<void | typeof STAGE_ACTION_CANCELLED> {
    if (action.type === 'action.sequence') return
    if (action.type === 'object.trigger') {
      return this.executeObjectTriggerAction(action.payload.objectId, objectTriggerChain)
    }
    if (action.type === 'scene.apply') {
      if (!this.options.permissions.includes('stage.scene.switch')) {
        throw new TheaterBridgeRequestError('PERMISSION_DENIED', 'Missing permission: stage.scene.switch')
      }
      this.applyScene({ sceneId: action.payload.sceneId })
      return
    }
    if (action.type === 'effect.play') {
      if (!this.options.playStageEffect?.(action.payload.effectId, action.id, action.payload.stop)) {
        throw new TheaterBridgeRequestError('EFFECT_NOT_FOUND', `Effect not found: ${action.payload.effectId}`)
      }
      return
    }
    if (action.type === 'object.toggle') {
      if (!this.options.permissions.includes('stage.object.edit')) {
        throw new TheaterBridgeRequestError('PERMISSION_DENIED', 'Missing permission: stage.object.edit')
      }
      if (!this.options.stageStore.toggleObject(action.payload.objectId)) {
        throw new TheaterBridgeRequestError('OBJECT_NOT_FOUND', `Object not found: ${action.payload.objectId}`)
      }
      return
    }
    if (action.type === 'chat.send') {
      await this.stageClient.request<ChatMessageSendPayload, ChatMessageSendResult>(
        'chat',
        'chat.message.send',
        action.payload,
      )
      return
    }
    if (action.type === 'chat.random-table') {
      throw new TheaterBridgeRequestError('UNSUPPORTED_ACTION', 'chat.random-table requires server execution')
    }
    if (action.type === 'clue.execute') {
      throw new TheaterBridgeRequestError('UNSUPPORTED_ACTION', 'clue.execute requires server execution')
    }
    await this.stageClient.request<ChatComposerInsertPayload, ChatComposerInsertResult>(
      'chat',
      'chat.composer.insert',
      action.payload,
    )
  }

  private applyScene(payload: ApplyScenePayload) {
    const previousSceneId = this.options.stageStore.state.activeSceneId || null
    if (!this.options.stageStore.applyScene(payload.sceneId)) {
      throw new TheaterBridgeRequestError('SCENE_NOT_FOUND', `Scene not found: ${payload.sceneId}`)
    }
    this.stageClient.emit('chat', 'stage.scene.applied', {
      sceneId: payload.sceneId,
      previousSceneId,
      transition: payload.transition,
    })
    this.options.onSceneApplied?.(payload.sceneId)
    return { ok: true as const, sceneId: payload.sceneId }
  }

  private rejectCommand(request: TheaterBridgeMessage, code: string, message: string) {
    if (request.kind !== 'command') return
    const payload: BridgeErrorResult = { ok: false, error: { code, message } }
    try {
      this.chatTransport.send(createTheaterBridgeMessage(this.options.context, {
        kind: 'result',
        source: 'host',
        target: 'chat',
        correlationId: request.id,
        name: `${request.name}.result`,
        payload,
      }))
    } catch (error) {
      this.debug('command rejection failed', error)
    }
  }

  private rejectStageCommand(request: TheaterBridgeMessage, code: string, message: string) {
    if (request.kind !== 'command') return
    const payload: BridgeErrorResult = { ok: false, error: { code, message } }
    try {
      this.hostStageTransport.send(createTheaterBridgeMessage(this.options.context, {
        kind: 'result',
        source: 'host',
        target: 'stage',
        correlationId: request.id,
        name: `${request.name}.result`,
        payload,
      }))
    } catch (error) {
      this.debug('stage command rejection failed', error)
    }
  }

  private matchesContext(message: TheaterBridgeMessage) {
    return message.worldId === this.options.context.worldId
      && message.channelId === this.options.context.channelId
      && message.sessionId === this.options.context.sessionId
  }

  private acceptChatEvent(message: TheaterBridgeMessage) {
    const eventEpoch = this.chatEventEpochs.get(message.id)
    this.chatEventEpochs.delete(message.id)
    return eventEpoch === this.chatBridgeEpoch
      && this.chatOnline
      && !this.chatBridgeManuallyDisconnected
  }

  private setChatOnline(online: boolean) {
    if (online && this.chatBridgeManuallyDisconnected) return
    if (this.chatOnline === online) return
    this.chatOnline = online
    this.options.onChatOnlineChange?.(online)
    this.debug(online ? 'chat online' : 'chat offline')
    if (online) {
      this.sendPermissionsUpdate()
      this.flushChatQueue()
      void this.refreshCharacterSnapshot()
    }
  }

  private assertChatBridgeEnabled() {
    if (this.chatBridgeManuallyDisconnected) {
      throw new TheaterBridgeRequestError('BRIDGE_DISABLED', 'Theater chat bridge is disabled')
    }
  }

  private setChatBridgeStatus(status: TheaterChatBridgeStatus) {
    if (this.chatBridgeStatus === status) return
    this.chatBridgeStatus = status
    this.options.onChatBridgeStatusChange?.(status)
  }

  private buildInitializePayload(): InitializePayload {
    return {
      selectedVersion: this.chatVersion,
      worldId: this.options.context.worldId,
      channelId: this.options.context.channelId,
      userId: this.options.userId,
      permissions: [...this.options.permissions],
      capabilities: [...this.stageCapabilities],
      initialContext: {
        activeSceneId: this.options.stageStore.state.activeSceneId,
        activeCharacterId: null,
      },
    }
  }

  private sendPermissionsUpdate() {
    try {
      this.hostClient.sendSystem('chat', 'system.permissions.updated', {
        permissions: [...this.options.permissions],
      })
    } catch (error) {
      this.debug('chat permissions update failed', error)
    }
  }

  private queueChatMessage(message: TheaterBridgeMessage) {
    const now = this.now()
    const expired = this.pendingChatMessages.filter((item) => item.expiresAt <= now)
    this.pendingChatMessages = this.pendingChatMessages.filter((item) => item.expiresAt > now)
    expired.forEach((item) => {
      this.rejectStageCommand(item.message, 'ENDPOINT_OFFLINE', 'Theater chat endpoint did not reconnect in time')
    })
    if (this.pendingChatMessages.length >= this.chatQueueLimit()) {
      const dropped = this.pendingChatMessages.shift()
      if (dropped) {
        this.rejectStageCommand(dropped.message, 'QUEUE_OVERFLOW', 'Theater chat queue is full')
      }
    }
    this.pendingChatMessages.push({
      message,
      expiresAt: now + this.chatQueueTtlMs(),
    })
    this.debug('chat message queued', message.name)
  }

  private clearChatQueue(code: string, message: string) {
    const queued = this.pendingChatMessages
    this.pendingChatMessages = []
    queued.forEach(({ message: queuedMessage }) => {
      this.rejectStageCommand(queuedMessage, code, message)
    })
  }

  private flushChatQueue() {
    const now = this.now()
    const queued = this.pendingChatMessages
    this.pendingChatMessages = []
    queued.forEach(({ message, expiresAt }) => {
      if (expiresAt <= now) {
        this.rejectStageCommand(message, 'ENDPOINT_OFFLINE', 'Theater chat endpoint did not reconnect in time')
        return
      }
      this.routeFromStage(message)
    })
  }

  private async refreshCharacterSnapshot() {
    if (!this.stageClient.supports('chat', 'chat.character.read')) return
    try {
      const result = await this.stageClient.request<Record<string, never>, ChatCharacterReadResult>(
        'chat',
        'chat.character.read',
        {},
      )
      if (result.ok && this.chatOnline && !this.chatBridgeManuallyDisconnected) {
        this.applyCharacterSnapshot(result.snapshot)
      }
    } catch (error) {
      this.debug('character snapshot refresh failed', error)
    }
  }

  private applyCharacterSnapshot(snapshot: ChatCharactersSnapshotPayload) {
    if (!isNewerCharacterSnapshot(snapshot, this.characterSnapshot)) return
    this.characterSnapshot = structuredClone(snapshot)
    this.options.onCharacterSnapshotChange?.(structuredClone(snapshot))
  }

  private now() {
    return this.options.now?.() ?? Date.now()
  }

  private chatQueueLimit() {
    return this.options.chatQueueLimit ?? TheaterHostBridge.CHAT_QUEUE_LIMIT
  }

  private chatQueueTtlMs() {
    return this.options.chatQueueTtlMs ?? TheaterHostBridge.CHAT_QUEUE_TTL_MS
  }

  private debug(message: string, detail?: unknown) {
    const enabled = typeof this.options.debug === 'function' ? this.options.debug() : this.options.debug
    if (enabled) console.info(`[theater-bridge:host-router] ${message}`, detail || '')
  }
}
