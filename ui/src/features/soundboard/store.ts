import { defineStore } from 'pinia'
import { computed, onScopeDispose, reactive, ref, watch } from 'vue'
import { useAudioStudioStore, type TrackRuntime } from '@/stores/audioStudio'
import { normalizeTrackStatus } from '@/stores/audioPlaybackState'
import { useUserStore } from '@/stores/user'
import type { AudioAsset } from '@/types/audio'
import {
  SOUNDBOARD_LIMITS,
  createBoard,
  createDocument,
  createPad,
  newSoundboardId,
  newVoiceKey,
  padCategory,
  parseVoiceKey,
  readDocument,
  receiveBoardCopy,
  soundboardStorageKey,
  stripExtension,
  writeDocument,
  type SoundboardBoard,
  type SoundboardBehaviorPreset,
  type SoundboardDocument,
  type SoundboardPad,
  type SoundboardScene,
  type SoundboardVoiceBus,
} from './soundboard-config'

// 音效板是音频工作台的快捷演出模式：这里只保存触发配置并把 Pad 动作翻译成
// audioStudio 的叠加层调用。播放、同步、重连与频道切换全部由 audioStudio 负责，
// Pad 状态始终从 audioStudio.layers 派生，关闭窗口不会影响正在进行的演出。
// triggerPad / stopPad / applyScene 是稳定入口，后续的快捷键、消息触发器或脚本应复用它们。

export type PadState = 'idle' | 'loading' | 'playing' | 'blocked' | 'error'

export interface SoundboardVoice {
  key: string
  bus: SoundboardVoiceBus
  padId: string
  track: TrackRuntime
}

const SAVE_DEBOUNCE_MS = 250

export const useSoundboardStore = defineStore('soundboard', () => {
  const audio = useAudioStudioStore()
  const user = useUserStore()

  const doc = ref<SoundboardDocument>(createDocument())
  const storageKey = ref('')
  const cueMode = ref(false)
  const editMode = ref(false)
  const selectedPadId = ref('')
  const windowOpen = ref(false)
  const openSeq = ref(0)
  const sourcesLoading = ref(false)
  const lastError = ref('')
  // 已为哪个世界加载过素材来源；切换世界后需要重新拉取。
  const sourcesWorldId = ref<string | null>(null)
  let saveTimer: ReturnType<typeof setTimeout> | undefined
  let dirty = false
  let savedRaw: string | null = null

  const worldId = computed(() => String(audio.currentWorldId || ''))
  const userId = computed(() => String(user.info?.id || ''))
  const available = computed(() => !!worldId.value && audio.canManage && audio.hasPlaybackAuthority)
  const canBroadcast = computed(() => available.value && !!audio.currentChannelId)

  const boards = computed(() => doc.value.boards)
  const activeBoard = computed<SoundboardBoard>(() => (
    doc.value.boards.find((board) => board.id === doc.value.activeBoardId) || doc.value.boards[0]
  ))
  const padIndex = computed(() => {
    const map = new Map<string, { pad: SoundboardPad; board: SoundboardBoard }>()
    doc.value.boards.forEach((board) => board.pads.forEach((pad) => map.set(pad.id, { pad, board })))
    return map
  })
  const selectedPad = computed(() => activeBoard.value.pads.find((pad) => pad.id === selectedPadId.value) || null)

  // ===== 持久化（用户 × 世界）=====

  const flushSave = () => {
    if (saveTimer !== undefined) clearTimeout(saveTimer)
    saveTimer = undefined
    if (!dirty || !storageKey.value) return
    try {
      savedRaw = writeDocument(storageKey.value, doc.value, savedRaw)
      dirty = false
    } catch (error) {
      lastError.value = error instanceof Error ? error.message : '音效板保存失败'
    }
  }
  const scheduleSave = () => {
    dirty = true
    if (saveTimer !== undefined) clearTimeout(saveTimer)
    saveTimer = setTimeout(flushSave, SAVE_DEBOUNCE_MS)
  }

  function loadDocument() {
    const saved = storageKey.value ? readDocument(storageKey.value) : null
    savedRaw = saved?.raw ?? null
    dirty = false
    doc.value = saved?.document ?? createDocument()
    selectedPadId.value = ''
  }
  function receiveCopy(uid: string, wid: string, jobId: string, payload: unknown) {
    if (!uid || uid !== userId.value) throw new Error('用户已切换')
    const key = soundboardStorageKey(uid, wid)
    const current = key === storageKey.value
    if (current) {
      flushSave()
      if (dirty) throw new Error('当前音效板有未保存的更改')
    }
    const received = receiveBoardCopy(key, jobId, payload)
    if (current) {
      loadDocument()
      void ensureSources(true)
    }
    return received
  }
  watch([userId, worldId], ([uid, wid]) => {
    flushSave()
    storageKey.value = uid && wid ? soundboardStorageKey(uid, wid) : ''
    loadDocument()
  }, { immediate: true })
  watch(doc, (current, previous) => {
    if (current === previous) scheduleSave()
  }, { deep: true, flush: 'sync' })
  if (typeof window !== 'undefined') {
    const onStorage = (event: StorageEvent) => {
      if (!dirty && event.key === storageKey.value) loadDocument()
    }
    window.addEventListener('storage', onStorage)
    window.addEventListener('pagehide', flushSave)
    onScopeDispose(() => {
      window.removeEventListener('storage', onStorage)
      window.removeEventListener('pagehide', flushSave)
      flushSave()
    })
  }

  // ===== 素材来源 =====

  const assetMap = computed(() => {
    const map = new Map<string, AudioAsset>()
    for (const list of [audio.trackSelectableAssets, audio.assets, Object.values(audio.audioLibraryResolveCache)]) {
      list.forEach((asset) => { if (asset?.id && !map.has(asset.id)) map.set(asset.id, asset) })
    }
    return map
  })
  const sourcesReady = computed(() => sourcesWorldId.value === worldId.value && !sourcesLoading.value)

  // 不调用 audio.ensureInitialized()：它首次会自动套用工作台场景，打开音效板不应改变现有演出。
  async function ensureSources(force = false) {
    const target = worldId.value
    if (!target || !audio.canManage) return
    if (!force && (sourcesLoading.value || (sourcesWorldId.value === target && audio.trackSelectableAssets.length))) return
    sourcesLoading.value = true
    try {
      if (!audio.initialized) {
        try { await audio.fetchAudioLibrarySettings() } catch (error) { console.warn('soundboard: fetch audio library settings failed', error) }
      }
      if (target !== worldId.value) return
      await Promise.allSettled([audio.fetchTrackSelectableAssets(), audio.fetchFolders()])
      if (target !== worldId.value) return
      sourcesWorldId.value = target
    } finally {
      sourcesLoading.value = false
    }
  }
  watch(worldId, () => {
    sourcesWorldId.value = null
    if (windowOpen.value) void ensureSources()
  })

  const assetFor = (pad: SoundboardPad) => assetMap.value.get(pad.assetId) || null
  const isAssetMissing = (pad: SoundboardPad) => sourcesReady.value && audio.audioLibrary.mode !== 's3' && !assetMap.value.has(pad.assetId)

  // ===== 运行时声部（全部派生自 audioStudio.layers）=====

  const voices = computed<SoundboardVoice[]>(() => audio.layerList
    .map((track): SoundboardVoice | null => {
      const parsed = parseVoiceKey(track.key)
      return parsed ? { key: track.key, bus: parsed.bus, padId: parsed.padId, track } : null
    })
    .filter((voice): voice is SoundboardVoice => !!voice))

  const voicesByPad = computed(() => {
    const map = new Map<string, SoundboardVoice[]>()
    voices.value.forEach((voice) => {
      const list = map.get(voice.padId) || []
      list.push(voice)
      map.set(voice.padId, list)
    })
    return map
  })

  const isVoiceActive = (voice: SoundboardVoice) => voice.track.playRequested || voice.track.status === 'loading'

  function padVoices(padId: string, bus?: SoundboardVoiceBus) {
    const list = voicesByPad.value.get(padId) || []
    return bus ? list.filter((voice) => voice.bus === bus) : list
  }

  function padState(padId: string, bus: SoundboardVoiceBus): PadState {
    const list = padVoices(padId, bus)
    const active = list.filter(isVoiceActive)
    if (!active.length) return list.some((voice) => voice.track.status === 'error') ? 'error' : 'idle'
    if (active.some((voice) => voice.track.autoplayBlocked)) return 'blocked'
    if (active.some((voice) => normalizeTrackStatus(voice.track) === 'playing' && voice.track.howl)) return 'playing'
    return 'loading'
  }

  // ===== 触发 =====

  const currentBus = (): SoundboardVoiceBus => (cueMode.value || !canBroadcast.value ? 'cue' : 'sb')
  // 总线静音时无法从输出反推声部原始电平。
  const mutedLevels = reactive(new WeakMap<TrackRuntime, number>())
  function voiceLevel(track: TrackRuntime, board: SoundboardBoard, pad: SoundboardPad) {
    return board.gain > 0 ? track.volume / board.gain : mutedLevels.get(track) ?? pad.volume
  }
  function applyLevel(track: TrackRuntime, level: number, gain: number) {
    if (!gain) mutedLevels.set(track, level)
    audio.setLayerVolume(track.key, level * gain)
  }

  function stopVoices(list: SoundboardVoice[], options?: { immediate?: boolean; fadeOut?: number }) {
    let broadcastChanged = false
    list.forEach((voice) => {
      if (audio.stopLayer(voice.key, { ...options, sync: false }) && voice.bus === 'sb') broadcastChanged = true
    })
    return broadcastChanged
  }

  function setError(message: string) {
    lastError.value = message
  }

  /**
   * 触发一个 Pad。bus 缺省时跟随试听开关；没有广播条件（无频道或无权限）时自动降级为本机试听。
   * 返回 'started' | 'stopped' | null。
   */
  async function triggerPad(padId: string, options?: { bus?: SoundboardVoiceBus; volume?: number }) {
    const entry = padIndex.value.get(padId)
    if (!entry || !available.value) return null
    const { pad, board } = entry
    if (!pad.assetId) return null
    const bus = options?.bus === 'sb' && canBroadcast.value ? 'sb' : options?.bus === 'cue' ? 'cue' : currentBus()
    const active = padVoices(pad.id, bus).filter(isVoiceActive)
    let pendingStops = false

    if (active.length) {
      if (pad.mode === 'loop' || pad.retrigger === 'toggle') {
        if (stopVoices(active)) void audio.commitPlaybackSync({ syncReason: 'layer-stop' })
        return 'stopped'
      }
      if (pad.retrigger === 'restart') {
        pendingStops = stopVoices(active, { fadeOut: 40 }) || pendingStops
      } else if (active.length >= SOUNDBOARD_LIMITS.voicesPerPad) {
        pendingStops = stopVoices(active.slice(0, active.length - SOUNDBOARD_LIMITS.voicesPerPad + 1), { fadeOut: 80 }) || pendingStops
      }
    }

    // 互斥组跨所有音效板生效（同一总线内），被替换的层按各自的渐出时间交叉渐变。
    if (pad.group) {
      const siblings = voices.value.filter((voice) => {
        if (voice.bus !== bus || voice.padId === pad.id || !isVoiceActive(voice)) return false
        return padIndex.value.get(voice.padId)?.pad.group === pad.group
      })
      siblings.forEach((voice) => {
        const sibling = padIndex.value.get(voice.padId)?.pad
        pendingStops = stopVoices([voice], { fadeOut: sibling?.fadeOut }) || pendingStops
      })
    }

    const asset = assetFor(pad)
    const volume = Math.max(0, Math.min(1, (options?.volume ?? pad.volume) * board.gain))
    lastError.value = ''
    const key = newVoiceKey(bus, pad.id)
    const loading = audio.playLayer(key, {
      assetId: pad.assetId,
      asset,
      volume,
      fadeIn: pad.fadeIn,
      fadeOut: pad.fadeOut,
      loop: pad.mode === 'loop',
      category: padCategory(pad),
      label: pad.name,
      localOnly: bus === 'cue',
    })
    if (!board.gain && audio.layers[key]) mutedLevels.set(audio.layers[key], options?.volume ?? pad.volume)
    const track = await loading
    if (!track) {
      if (pendingStops) void audio.commitPlaybackSync({ syncReason: 'layer-stop' })
      setError(`无法播放「${pad.name}」`)
      return null
    }
    if (track.status === 'error') setError(`「${pad.name}」加载失败${track.error ? `：${track.error}` : ''}`)
    if (track.asset && (!pad.duration || pad.assetName !== track.asset.name)) {
      if (track.asset.duration > 0) pad.duration = track.asset.duration
      if (track.asset.name) pad.assetName = track.asset.name
    }
    return 'started'
  }

  function stopPad(padId: string, bus?: SoundboardVoiceBus) {
    const list = padVoices(padId, bus).filter(isVoiceActive)
    if (stopVoices(list)) void audio.commitPlaybackSync({ syncReason: 'layer-stop' })
  }

  function stopBoard(board: SoundboardBoard = activeBoard.value, options?: { immediate?: boolean }) {
    const ids = new Set(board.pads.map((pad) => pad.id))
    const list = voices.value.filter((voice) => ids.has(voice.padId) && isVoiceActive(voice))
    if (stopVoices(list, options)) void audio.commitPlaybackSync({ syncReason: 'layer-stop' })
  }

  /** 快捷停止：工作台基础轨与所有叠加层（含其他 GM 的音效板层和本机试听）。 */
  function panic() {
    audio.stopAllPlayback()
  }

  function setVoiceVolume(key: string, volume: number) {
    audio.setLayerVolume(key, volume)
  }

  function applyPadVolume(pad: SoundboardPad) {
    const board = padIndex.value.get(pad.id)?.board
    if (!board) return
    padVoices(pad.id).filter(isVoiceActive).forEach((voice) => applyLevel(voice.track, pad.volume, board.gain))
  }

  function setBoardGain(board: SoundboardBoard, gain: number) {
    const next = Math.max(0, Math.min(1, gain))
    board.pads.forEach((pad) => padVoices(pad.id).filter(isVoiceActive).forEach(({ track }) => {
      applyLevel(track, voiceLevel(track, board, pad), next)
    }))
    board.gain = next
  }

  // ===== 混音场景 =====

  async function applyScene(scene: SoundboardScene, board: SoundboardBoard = activeBoard.value) {
    if (!available.value) return
    const bus = currentBus()
    const wanted = new Map(scene.entries.map((entry) => [entry.padId, entry.volume]))
    let stopped = false
    board.pads.forEach((pad) => {
      if (pad.mode !== 'loop' || wanted.has(pad.id)) return
      stopped = stopVoices(padVoices(pad.id, bus).filter(isVoiceActive)) || stopped
    })
    const starts: Promise<unknown>[] = []
    scene.entries.forEach((entry) => {
      const pad = board.pads.find((item) => item.id === entry.padId)
      if (!pad) return
      const active = padVoices(pad.id, bus).filter(isVoiceActive)
      if (pad.mode === 'loop' && active.length) {
        active.forEach((voice) => applyLevel(voice.track, entry.volume, board.gain))
        return
      }
      starts.push(triggerPad(pad.id, { bus, volume: entry.volume }))
    })
    if (!starts.length && stopped && bus === 'sb') void audio.commitPlaybackSync({ syncReason: 'layer-scene' })
    await Promise.allSettled(starts)
  }

  /** 记录当前正在播放的循环层及其实时音量。 */
  function captureScene(name: string, board: SoundboardBoard = activeBoard.value) {
    if (board.scenes.length >= SOUNDBOARD_LIMITS.scenes) throw new Error(`每张音效板最多 ${SOUNDBOARD_LIMITS.scenes} 个场景`)
    const bus = currentBus()
    const entries = board.pads
      .filter((pad) => pad.mode === 'loop')
      .map((pad) => {
        const voice = padVoices(pad.id, bus).find(isVoiceActive)
        return voice ? { padId: pad.id, volume: Math.max(0, Math.min(1, voiceLevel(voice.track, board, pad))) } : null
      })
      .filter((entry): entry is { padId: string; volume: number } => !!entry)
    const scene: SoundboardScene = { id: newSoundboardId(), name: name.trim().slice(0, SOUNDBOARD_LIMITS.name) || `场景 ${board.scenes.length + 1}`, entries }
    board.scenes.push(scene)
    return scene
  }

  function sceneIsLive(scene: SoundboardScene, board: SoundboardBoard = activeBoard.value) {
    const loops = board.pads.filter((pad) => pad.mode === 'loop')
    const bus = currentBus()
    const wanted = new Map(scene.entries.map((entry) => [entry.padId, entry.volume]))
    if (scene.entries.some((entry) => !loops.some((pad) => pad.id === entry.padId))) return false
    return loops.every((pad) => {
      const active = padVoices(pad.id, bus).filter(isVoiceActive)
      const level = wanted.get(pad.id)
      return level === undefined ? !active.length : active.length > 0 &&
        active.every(({ track }) => Math.abs(voiceLevel(track, board, pad) - level) < 0.0001)
    })
  }

  // ===== 配置编辑 =====

  function selectBoard(boardId: string) {
    if (doc.value.boards.some((board) => board.id === boardId)) {
      doc.value.activeBoardId = boardId
      selectedPadId.value = ''
    }
  }

  function addBoard(name?: string) {
    if (doc.value.boards.length >= SOUNDBOARD_LIMITS.boards) throw new Error(`最多 ${SOUNDBOARD_LIMITS.boards} 张音效板`)
    const board = createBoard(name || `音效板 ${doc.value.boards.length + 1}`)
    doc.value.boards.push(board)
    doc.value.activeBoardId = board.id
    return board
  }

  function importBoard(board: SoundboardBoard) {
    if (doc.value.boards.length >= SOUNDBOARD_LIMITS.boards) throw new Error(`最多 ${SOUNDBOARD_LIMITS.boards} 张音效板`)
    doc.value.boards.push(board)
    doc.value.activeBoardId = board.id
  }

  function duplicateBoard(board: SoundboardBoard) {
    const copy = addBoard(`${board.name} 副本`)
    const idMap = new Map<string, string>()
    copy.gain = board.gain
    copy.pads = board.pads.map((pad) => {
      const id = newSoundboardId()
      idMap.set(pad.id, id)
      return { ...pad, id }
    })
    copy.scenes = board.scenes.map((scene) => ({
      id: newSoundboardId(),
      name: scene.name,
      entries: scene.entries.map((entry) => ({ ...entry, padId: idMap.get(entry.padId) || entry.padId })),
    }))
    return copy
  }

  function removeBoard(boardId: string) {
    const board = doc.value.boards.find((item) => item.id === boardId)
    if (!board) return
    stopBoard(board)
    doc.value.boards = doc.value.boards.filter((item) => item.id !== boardId)
    if (!doc.value.boards.length) doc.value.boards.push(createBoard())
    if (!doc.value.boards.some((item) => item.id === doc.value.activeBoardId)) doc.value.activeBoardId = doc.value.boards[0].id
  }

  function addPadsFromAssets(assets: Array<Pick<AudioAsset, 'id' | 'name' | 'duration'>>, behavior?: SoundboardBehaviorPreset) {
    const board = activeBoard.value
    const room = SOUNDBOARD_LIMITS.pads - board.pads.length
    if (room <= 0) throw new Error(`每张音效板最多 ${SOUNDBOARD_LIMITS.pads} 个 Pad`)
    const created = assets.slice(0, room).map((asset) => createPad(asset, behavior))
    board.pads.push(...created)
    return { created, skipped: Math.max(0, assets.length - room) }
  }

  async function uploadAndAdd(files: File[], behavior?: SoundboardBehaviorPreset) {
    const target = activeBoard.value
    const uid = userId.value
    const wid = worldId.value
    const tasks = await audio.handleUpload(files)
    if (uid !== userId.value || wid !== worldId.value || target !== activeBoard.value || !available.value) {
      throw new Error('用户、世界或音效板已切换，未自动添加 Pad。请从原素材库选择。')
    }
    const done = (tasks || []).filter((task) => task.assetId && task.status !== 'error')
    const result = addPadsFromAssets(done.map((task) => {
      const asset = task.assetId ? assetMap.value.get(task.assetId) : undefined
      return { id: task.assetId!, name: asset?.name || stripExtension(task.filename), duration: asset?.duration || 0 }
    }), behavior)
    const failed = (tasks || []).filter((task) => !task.assetId || task.status === 'error')
    return { ...result, failed }
  }

  function removePad(padId: string) {
    const board = activeBoard.value
    stopPad(padId)
    board.pads = board.pads.filter((pad) => pad.id !== padId)
    board.scenes.forEach((scene) => { scene.entries = scene.entries.filter((entry) => entry.padId !== padId) })
    if (selectedPadId.value === padId) selectedPadId.value = ''
  }

  function duplicatePad(padId: string) {
    const board = activeBoard.value
    const index = board.pads.findIndex((pad) => pad.id === padId)
    if (index < 0 || board.pads.length >= SOUNDBOARD_LIMITS.pads) return null
    const copy = { ...board.pads[index], id: newSoundboardId(), name: `${board.pads[index].name} 2`.slice(0, SOUNDBOARD_LIMITS.name) }
    board.pads.splice(index + 1, 0, copy)
    return copy
  }

  function movePad(padId: string, toIndex: number) {
    const pads = activeBoard.value.pads
    const from = pads.findIndex((pad) => pad.id === padId)
    if (from < 0) return
    const target = Math.max(0, Math.min(pads.length - 1, toIndex))
    if (target === from) return
    const [pad] = pads.splice(from, 1)
    pads.splice(target, 0, pad)
  }

  function removeScene(sceneId: string) {
    const board = activeBoard.value
    board.scenes = board.scenes.filter((scene) => scene.id !== sceneId)
  }

  // 工作台只发出打开请求，窗口几何由 SoundboardWindow 管理。
  function requestOpen() {
    openSeq.value += 1
  }

  // 组内名称供编辑器提示。
  const groupNames = computed(() => [...new Set(doc.value.boards.flatMap((board) => board.pads.map((pad) => pad.group)).filter(Boolean))])

  /** 工作台等外部视图显示叠加层名称：优先 Pad 名，其次运行时标签与素材名。 */
  function describeLayer(track: TrackRuntime) {
    const parsed = parseVoiceKey(track.key)
    const pad = parsed ? padIndex.value.get(parsed.padId)?.pad : null
    return {
      name: pad?.name || track.label || track.asset?.name || track.assetId || track.key,
      color: pad?.color || '',
      cue: parsed?.bus === 'cue' || track.localOnly,
      pad: pad || null,
    }
  }

  return {
    doc,
    boards,
    activeBoard,
    selectedPad,
    selectedPadId,
    cueMode,
    editMode,
    windowOpen,
    openSeq,
    available,
    canBroadcast,
    sourcesLoading,
    sourcesReady,
    lastError,
    voices,
    groupNames,
    assetMap,
    ensureSources,
    assetFor,
    isAssetMissing,
    padVoices,
    padState,
    triggerPad,
    stopPad,
    stopBoard,
    panic,
    setVoiceVolume,
    applyPadVolume,
    setBoardGain,
    applyScene,
    captureScene,
    sceneIsLive,
    selectBoard,
    addBoard,
    importBoard,
    receiveCopy,
    duplicateBoard,
    removeBoard,
    addPadsFromAssets,
    uploadAndAdd,
    removePad,
    duplicatePad,
    movePad,
    removeScene,
    requestOpen,
    describeLayer,
    flushSave,
  }
})
