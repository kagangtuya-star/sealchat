<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { NDropdown, NIcon, NInput, NSelect, NSlider, useDialog, useMessage, useThemeVars } from 'naive-ui'
import {
  Check,
  Dots,
  Headphones,
  LayoutGrid,
  Minus,
  Pencil,
  PlayerStop,
  Plus,
  X,
} from '@vicons/tabler'
import { useAudioStudioStore } from '@/stores/audioStudio'
import { useUserStore } from '@/stores/user'
import { useFavoriteWindowLayout, type FavoriteResizeDirection } from '@/features/message-favorites/useFavoriteWindowLayout'
import { SOUNDBOARD_LIMITS, exportBoard, parseBoardFile, type SoundboardPad, type SoundboardScene } from './soundboard-config'
import { useSoundboardStore } from './store'
import { useLayerProgress } from './useLayerProgress'
import SoundboardPadView from './SoundboardPad.vue'
import SoundboardPadInspector from './SoundboardPadInspector.vue'
import SoundboardAssetBrowser from './SoundboardAssetBrowser.vue'
import SoundboardVoiceStrip from './SoundboardVoiceStrip.vue'
import SoundboardCopy from './SoundboardCopy.vue'
import './soundboard.css'

// 音效板悬浮窗。只负责呈现与交互：所有发声都经由 soundboard store → audioStudio 叠加层，
// 关闭或最小化窗口不会停止任何声音；窗口几何复用收藏窗口的本地布局逻辑。

const audio = useAudioStudioStore()
const board = useSoundboardStore()
const user = useUserStore()
const message = useMessage()
const dialog = useDialog()
const themeVars = useThemeVars()

const windowScope = computed(() => `${user.info?.id || ''}:${audio.currentWorldId || ''}`)
const minimizedSize = { width: 248, height: 40 }
const win = useFavoriteWindowLayout(windowScope, {
  storagePrefix: 'sealchat:soundboard:window:v2',
  restoreModeOnScopeChange: true,
  minimizedSize,
  minWidth: 340,
  minHeight: 260,
  defaultWidth: 760,
  defaultHeight: 560,
})

const panel = ref<'' | 'add' | 'replace'>('')
const showVoices = ref(true)
const dragPadId = ref('')
const dropIndex = ref(-1)
const importInput = ref<HTMLInputElement | null>(null)
const copyDialog = ref<InstanceType<typeof SoundboardCopy> | null>(null)

const shown = computed(() => board.available && win.layout.mode !== 'hidden')
const shade = computed(() => win.layout.mode === 'minimized')
const narrow = computed(() => win.compact.value || win.rect.value.width < 620)
const sideView = computed<'' | 'inspector' | 'browser'>(() => {
  if (panel.value) return 'browser'
  if (board.editMode && board.selectedPad) return 'inspector'
  return ''
})
const bus = computed(() => (board.cueMode || !board.canBroadcast ? 'cue' : 'sb'))
const isActiveVoice = (voice: { track: { playRequested: boolean; status: string } }) => voice.track.playRequested || voice.track.status === 'loading'
const activeVoices = computed(() => board.voices.filter(isActiveVoice))
const liveBroadcast = computed(() => activeVoices.value.filter((voice) => voice.bus === 'sb').length)
const liveTotal = computed(() => audio.allTrackRuntimes().filter((track) => track.playRequested || track.status === 'loading').length)
const progress = useLayerProgress(computed(() => activeVoices.value.map((voice) => voice.key)))

const boardOptions = computed(() => board.boards.map((item) => ({ label: item.name, value: item.id })))
const boardMenu = computed(() => [
  { label: '新建音效板', key: 'new', disabled: board.boards.length >= SOUNDBOARD_LIMITS.boards },
  { label: '复制当前板', key: 'duplicate', disabled: board.boards.length >= SOUNDBOARD_LIMITS.boards },
  { type: 'divider', key: 'd1' },
  { label: '导出为 JSON', key: 'export' },
  { label: '从 JSON 导入', key: 'import', disabled: board.boards.length >= SOUNDBOARD_LIMITS.boards },
  { label: '复制到其他世界…', key: 'copy-world' },
  { type: 'divider', key: 'd2' },
  { label: '停止本板全部声音', key: 'stop-board' },
  { label: '删除当前板', key: 'delete' },
])

const layoutName = computed(() => (shade.value ? 'shade' : narrow.value ? 'compact' : 'regular'))
const rootStyle = computed(() => {
  const vars = themeVars.value
  return {
    '--sb-accent': `var(--sc-soundboard-accent, var(--primary-color, ${vars.primaryColor}))`,
    '--sb-accent-text': `var(--sc-soundboard-accent-text, ${vars.baseColor})`,
    '--sb-live': `var(--sc-soundboard-live, ${vars.successColor})`,
    '--sb-cue': `var(--sc-soundboard-cue, ${vars.warningColor})`,
    '--sb-danger': `var(--sc-soundboard-danger, ${vars.errorColor})`,
    '--sb-radius': 'var(--sc-soundboard-radius, 3px)',
    '--sb-well': 'var(--sc-soundboard-well, color-mix(in srgb, var(--sc-text-primary) 4%, var(--sc-bg-surface, var(--sc-bg-elevated))))',
    '--sb-pad-surface': 'var(--sc-soundboard-pad-surface, var(--sc-bg-elevated))',
    '--sb-pad-height': 'var(--sc-soundboard-pad-height, 84px)',
  }
})
const frameStyle = computed(() => ({
  ...rootStyle.value,
  left: `${win.rect.value.x}px`,
  top: `${win.rect.value.y}px`,
  width: `${shade.value ? Math.min(win.rect.value.width, minimizedSize.width) : win.rect.value.width}px`,
  height: shade.value ? 'auto' : `${win.rect.value.height}px`,
}))
const resizeDirections: FavoriteResizeDirection[] = ['n', 's', 'e', 'w', 'ne', 'nw', 'se', 'sw']

// ===== 打开 / 关闭 =====

watch(() => board.openSeq, () => {
  if (win.layout.mode === 'hidden' || win.layout.mode === 'minimized') win.setMode('expanded')
})
watch(shown, (value) => {
  board.windowOpen = value
  if (value) void board.ensureSources()
}, { immediate: true })
watch(() => board.lastError, (text) => { if (text) message.error(text) })
watch(() => board.editMode, (editing) => {
  if (!editing) {
    panel.value = ''
    board.selectedPadId = ''
  }
})
watch(() => board.activeBoard.id, () => { panel.value = '' })

function close() {
  panel.value = ''
  win.setMode('hidden')
}

function toggleShade() {
  win.setMode(shade.value ? 'expanded' : 'minimized')
}

function onBarDoubleClick(event: MouseEvent) {
  if ((event.target as HTMLElement | null)?.closest('button, input, [data-no-window-drag]')) return
  toggleShade()
}

function run(action: () => unknown) {
  try {
    return action()
  } catch (error) {
    message.error(error instanceof Error ? error.message : String(error))
    return undefined
  }
}

// ===== Pad =====

function padProgress(pad: SoundboardPad) {
  const list = board.padVoices(pad.id, board.padState(pad.id, 'sb') !== 'idle' ? 'sb' : 'cue').filter(isActiveVoice)
  const latest = list[list.length - 1]
  return latest ? progress.value[latest.key] || 0 : 0
}

function onTrigger(pad: SoundboardPad) {
  if (!pad.assetId) return
  void board.triggerPad(pad.id)
}

function onSelect(pad: SoundboardPad) {
  panel.value = ''
  board.selectedPadId = board.selectedPadId === pad.id ? '' : pad.id
}

function openAdd() {
  if (!board.editMode) board.editMode = true
  board.selectedPadId = ''
  panel.value = 'add'
}

function onDragStart(event: DragEvent, pad: SoundboardPad) {
  if (!board.editMode) return
  dragPadId.value = pad.id
  event.dataTransfer?.setData('text/plain', pad.id)
  if (event.dataTransfer) event.dataTransfer.effectAllowed = 'move'
}

function onDragOver(event: DragEvent, index: number) {
  if (!dragPadId.value) return
  event.preventDefault()
  dropIndex.value = index
}

function onDrop(event: DragEvent, index: number) {
  if (!dragPadId.value) return
  event.preventDefault()
  board.movePad(dragPadId.value, index)
  onDragEnd()
}

function onDragEnd() {
  dragPadId.value = ''
  dropIndex.value = -1
}

// ===== 场景 =====

function captureScene() {
  const scene = run(() => board.captureScene(''))
  if (scene && !(scene as SoundboardScene).entries.length) message.warning('当前没有正在播放的循环层，已记录为“全部静默”场景')
}

function renameScene(scene: SoundboardScene, name: string) {
  scene.name = name.slice(0, SOUNDBOARD_LIMITS.name)
}

// ===== 板管理 =====

function renameBoard(name: string) {
  board.activeBoard.name = name.slice(0, SOUNDBOARD_LIMITS.name)
}

function onBoardMenu(key: string) {
  const current = board.activeBoard
  if (key === 'new') run(() => board.addBoard())
  else if (key === 'duplicate') run(() => board.duplicateBoard(current))
  else if (key === 'export') downloadBoard()
  else if (key === 'import') importInput.value?.click()
  else if (key === 'copy-world') copyDialog.value?.open()
  else if (key === 'stop-board') board.stopBoard(current)
  else if (key === 'delete') {
    dialog.warning({
      title: '删除音效板',
      content: `删除“${current.name}”及其 ${current.pads.length} 个 Pad 与 ${current.scenes.length} 个场景？音频素材本身不会被删除。`,
      positiveText: '删除',
      negativeText: '取消',
      onPositiveClick: () => board.removeBoard(current.id),
    })
  }
}

function downloadBoard() {
  const current = board.activeBoard
  const blob = new Blob([exportBoard(current)], { type: 'application/json' })
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = `${current.name.replace(/[\\/:*?"<>|]+/g, '_') || 'soundboard'}.soundboard.json`
  link.click()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}

async function onImportFile(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  if (file.size > 512 * 1024) {
    message.error('文件过大，音效板配置不应超过 512KB')
    return
  }
  try {
    const imported = parseBoardFile(await file.text())
    board.importBoard(imported)
    void board.ensureSources(true)
    message.success(`已导入“${imported.name}”（${imported.pads.length} 个 Pad）`)
  } catch (error) {
    message.error(error instanceof Error ? error.message : '导入失败')
  }
}

// ===== 输出 =====

function setGain(value: number) {
  board.setBoardGain(board.activeBoard, value)
}
</script>

<template>
  <SoundboardCopy ref="copyDialog" />
  <Teleport to="body">
    <section
      v-if="shown"
      class="sbw sc-overlay"
      :class="{ 'is-shade': shade, 'is-narrow': narrow, 'is-editing': board.editMode, 'is-cue': bus === 'cue', 'is-gesture': !!win.gesture.value }"
      data-sc-ui="soundboard"
      data-sc-font-surface="true"
      :data-sc-soundboard-mode="board.editMode ? 'edit' : 'perform'"
      :data-sc-soundboard-bus="bus"
      :data-sc-layout="layoutName"
      role="dialog"
      aria-label="音效板"
      :style="frameStyle"
    >
      <header
        class="sbw__bar"
        @pointerdown="win.startMove"
        @pointermove="win.onPointerMove"
        @pointerup="win.onPointerEnd"
        @pointercancel="win.onPointerEnd"
        @dblclick="onBarDoubleClick"
      >
        <span class="sbw__brand" :class="{ 'is-live': liveBroadcast > 0 }" :title="liveBroadcast ? `${liveBroadcast} 个广播声部正在播放` : '音效板'">
          <NIcon :size="15"><LayoutGrid /></NIcon>
          <span class="sbw__led" aria-hidden="true" />
        </span>

        <template v-if="shade">
          <span class="sbw__shade-title" :title="board.activeBoard.name">{{ board.activeBoard.name }}</span>
          <span v-if="liveTotal" class="sb-mono" title="活动声部">{{ liveTotal }}</span>
          <button type="button" class="sb-icon sbw__panic-mini" :disabled="!liveTotal" aria-label="停止全部声音" title="停止全部声音（工作台与音效板）" @click="board.panic()">
            <NIcon :size="15"><PlayerStop /></NIcon>
          </button>
        </template>

        <template v-else>
          <div class="sbw__board" data-no-window-drag>
            <NInput
              v-if="board.editMode"
              size="small"
              :value="board.activeBoard.name"
              :maxlength="SOUNDBOARD_LIMITS.name"
              aria-label="音效板名称"
              @update:value="renameBoard"
            />
            <NSelect
              v-else
              size="small"
              :value="board.activeBoard.id"
              :options="boardOptions"
              :consistent-menu-width="false"
              aria-label="切换音效板"
              @update:value="(id: string) => board.selectBoard(id)"
            />
          </div>
          <NDropdown trigger="click" :options="boardMenu" placement="bottom-start" @select="onBoardMenu">
            <button type="button" class="sb-icon" title="音效板管理"><NIcon :size="15"><Dots /></NIcon></button>
          </NDropdown>
          <span class="sb-flex" />
          <div class="sb-seg sbw__bus" role="radiogroup" aria-label="输出目标">
            <button
              type="button"
              class="sb-seg__item is-air"
              :class="{ 'is-on': bus === 'sb' }"
              role="radio"
              :aria-checked="bus === 'sb'"
              :disabled="!board.canBroadcast"
              :title="board.canBroadcast ? '广播：频道内所有成员都会听到' : '需要先进入一个频道才能广播'"
              @click="board.cueMode = false"
            >ON AIR</button>
            <button
              type="button"
              class="sb-seg__item is-cue"
              :class="{ 'is-on': bus === 'cue' }"
              role="radio"
              :aria-checked="bus === 'cue'"
              title="试听：只在本机播放，不同步给任何人"
              @click="board.cueMode = true"
            ><NIcon :size="12"><Headphones /></NIcon> CUE</button>
          </div>
          <button
            type="button"
            class="sb-icon"
            :class="{ 'is-on': board.editMode }"
            :title="board.editMode ? '完成编辑' : '编辑音效板'"
            :aria-pressed="board.editMode"
            @click="board.editMode = !board.editMode"
          >
            <NIcon :size="15"><Check v-if="board.editMode" /><Pencil v-else /></NIcon>
          </button>
        </template>

        <button type="button" class="sb-icon" :title="shade ? '展开' : '收起为标题栏（声音继续播放）'" @click="toggleShade">
          <NIcon :size="15"><Plus v-if="shade" /><Minus v-else /></NIcon>
        </button>
        <button type="button" class="sb-icon" title="关闭窗口（声音继续播放）" @click="close"><NIcon :size="15"><X /></NIcon></button>
      </header>

      <template v-if="!shade">
        <nav class="sbw__scenes" aria-label="混音场景">
          <span class="sbw__scenes-label">SCENE</span>
          <div class="sbw__scene-list">
            <template v-for="scene in board.activeBoard.scenes" :key="scene.id">
              <span v-if="board.editMode" class="sbw__scene is-editing">
                <input
                  class="sbw__scene-input"
                  :value="scene.name"
                  :maxlength="SOUNDBOARD_LIMITS.name"
                  aria-label="场景名称"
                  @input="renameScene(scene, ($event.target as HTMLInputElement).value)"
                />
                <button type="button" class="sbw__scene-x" :aria-label="`删除场景 ${scene.name}`" @click="board.removeScene(scene.id)">
                  <NIcon :size="12"><X /></NIcon>
                </button>
              </span>
              <button
                v-else
                type="button"
                class="sbw__scene"
                :class="{ 'is-on': board.sceneIsLive(scene) }"
                :title="`${scene.name}：${scene.entries.length ? `${scene.entries.length} 个循环层` : '静默全部循环层'}`"
                @click="board.applyScene(scene)"
              >{{ scene.name }}</button>
            </template>
            <span v-if="!board.activeBoard.scenes.length" class="sbw__scenes-hint">记录当前循环层组合，一键切换</span>
          </div>
          <button
            type="button"
            class="sb-btn"
            :disabled="board.activeBoard.scenes.length >= SOUNDBOARD_LIMITS.scenes"
            title="把当前正在播放的循环层及其音量记录为场景"
            @click="captureScene"
          ><NIcon :size="13"><Plus /></NIcon>记录</button>
        </nav>

        <div class="sbw__body" :class="{ 'has-side': !!sideView }">
          <div class="sbw__grid-wrap">
            <div v-if="!board.activeBoard.pads.length && !board.editMode" class="sbw__blank">
              <p>这张音效板还没有 Pad。</p>
              <button type="button" class="sb-btn is-primary" @click="openAdd"><NIcon :size="14"><Plus /></NIcon>添加音源</button>
            </div>
            <div v-else class="sbw__grid" :class="{ 'is-dragging': !!dragPadId }">
              <div
                v-for="(pad, index) in board.activeBoard.pads"
                :key="pad.id"
                class="sbw__cell"
                :class="{ 'is-drop': dropIndex === index && dragPadId && dragPadId !== pad.id, 'is-dragged': dragPadId === pad.id }"
                :draggable="board.editMode"
                @dragstart="onDragStart($event, pad)"
                @dragover="onDragOver($event, index)"
                @drop="onDrop($event, index)"
                @dragend="onDragEnd"
              >
                <SoundboardPadView
                  :pad="pad"
                  :index="index"
                  :state="board.padState(pad.id, 'sb')"
                  :cue-state="board.padState(pad.id, 'cue')"
                  :progress="padProgress(pad)"
                  :voices="board.padVoices(pad.id).filter(isActiveVoice).length"
                  :editing="board.editMode"
                  :selected="board.editMode && board.selectedPadId === pad.id"
                  :missing="board.isAssetMissing(pad)"
                  @trigger="onTrigger"
                  @select="onSelect"
                  @stop="(target: SoundboardPad) => board.stopPad(target.id, bus)"
                />
              </div>
              <button
                v-if="board.editMode && board.activeBoard.pads.length < SOUNDBOARD_LIMITS.pads"
                type="button"
                class="sbw__add"
                :class="{ 'is-on': panel === 'add' }"
                @click="openAdd"
              >
                <NIcon :size="18"><Plus /></NIcon>
                <span>添加音源</span>
              </button>
            </div>
          </div>

          <aside v-if="sideView" class="sbw__side" data-no-window-drag>
            <SoundboardAssetBrowser v-if="sideView === 'browser'" :mode="panel === 'replace' ? 'replace' : 'add'" @close="panel = ''" />
            <SoundboardPadInspector v-else @close="board.selectedPadId = ''" @replace-source="panel = 'replace'" />
          </aside>
        </div>

        <footer class="sbw__deck">
          <div class="sbw__deck-row">
            <button
              type="button"
              class="sbw__deck-toggle"
              :aria-expanded="showVoices"
              :title="showVoices ? '收起声部列表' : '展开声部列表'"
              @click="showVoices = !showVoices"
            >
              <span class="sbw__deck-label">VOICES</span>
              <span class="sb-mono">{{ liveTotal }}</span>
            </button>
            <label class="sbw__fader" title="本板输出电平：作用于本板所有 Pad，并同步给听众">
              <span class="sbw__deck-label">BUS</span>
              <NSlider :value="board.activeBoard.gain" :min="0" :max="1" :step="0.01" :tooltip="false" @update:value="setGain" />
              <span class="sb-mono">{{ Math.round(board.activeBoard.gain * 100) }}</span>
            </label>
            <label class="sbw__fader" title="本机监听音量：只影响你自己听到的音量">
              <span class="sbw__deck-label">MON</span>
              <NSlider :value="audio.masterVolume" :min="0" :max="1" :step="0.01" :tooltip="false" @update:value="(v: number) => audio.setMasterVolume(v)" />
              <span class="sb-mono">{{ Math.round(audio.masterVolume * 100) }}</span>
            </label>
            <button type="button" class="sbw__panic" :disabled="!liveTotal" title="停止全部声音：工作台三轨、所有音效板声部与试听" @click="board.panic()">
              <NIcon :size="14"><PlayerStop /></NIcon>STOP ALL
            </button>
          </div>
          <SoundboardVoiceStrip v-if="showVoices" class="sbw__voices" dense show-base />
        </footer>

        <span
          v-for="direction in resizeDirections"
          :key="direction"
          class="sbw__resize"
          :class="`is-${direction}`"
          aria-hidden="true"
          @pointerdown="win.startResize(direction, $event)"
          @pointermove="win.onPointerMove"
          @pointerup="win.onPointerEnd"
          @pointercancel="win.onPointerEnd"
        />
      </template>

      <input ref="importInput" type="file" accept="application/json,.json" hidden @change="onImportFile" />
    </section>
  </Teleport>
</template>

<style scoped>
.sbw {
  position: fixed;
  z-index: 1210;
  display: flex;
  flex-direction: column;
  box-sizing: border-box;
  min-width: 0;
  overflow: hidden;
  border: 1px solid var(--sc-border-strong, var(--sc-border-mute));
  border-radius: var(--sc-soundboard-window-radius, 4px);
  background: var(--sc-overlay-background, var(--sc-bg-elevated));
  box-shadow: var(--sc-overlay-shadow, 0 10px 30px rgba(0, 0, 0, 0.22));
  color: var(--sc-text-primary);
  font-family: var(--sc-font-family, inherit);
  font-size: 12px;
}

.sbw.is-gesture {
  user-select: none;
}

/* ===== 标题栏 ===== */

.sbw__bar {
  display: flex;
  align-items: center;
  gap: 4px;
  min-height: 38px;
  padding: 0 4px 0 6px;
  border-bottom: 1px solid var(--sc-border-mute);
  background: var(--sc-bg-surface, var(--sc-bg-elevated));
  cursor: grab;
  touch-action: none;
  flex: none;
}

.sbw.is-shade .sbw__bar {
  border-bottom: 0;
}

.sbw.is-gesture .sbw__bar {
  cursor: grabbing;
}

.sbw__brand {
  position: relative;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 26px;
  height: 26px;
  flex: none;
  color: var(--sc-text-secondary);
}

.sbw__brand.is-live {
  color: var(--sc-text-primary);
}

.sbw__led {
  position: absolute;
  right: 2px;
  bottom: 3px;
  width: 6px;
  height: 6px;
  border-radius: 1px;
  background: var(--sc-border-mute);
}

.sbw__brand.is-live .sbw__led {
  background: var(--sb-live);
  box-shadow: 0 0 5px var(--sb-live);
}

.sbw__shade-title {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  font-weight: 700;
  white-space: nowrap;
  text-overflow: ellipsis;
}

.sbw__board {
  flex: 0 1 168px;
  min-width: 64px;
}

.sbw__bus {
  flex: none;
}

.sbw__bus .sb-seg__item {
  flex: none;
  display: inline-flex;
  align-items: center;
  gap: 3px;
  height: 24px;
  padding: 0 7px;
  font-family: var(--sc-code-font, ui-monospace, monospace);
  font-size: 10.5px;
  font-weight: 700;
  letter-spacing: 0.06em;
}

.sbw__bus .sb-seg__item.is-air.is-on {
  border-color: var(--sb-danger);
  background: var(--sb-danger);
  color: var(--sb-accent-text);
}

.sbw__bus .sb-seg__item.is-cue.is-on {
  border-color: var(--sb-cue);
  background: color-mix(in srgb, var(--sb-cue) 18%, var(--sc-bg-elevated));
}

.sbw__bus .sb-seg__item:disabled {
  opacity: 0.4;
  cursor: not-allowed;
}

.sbw .sbw__panic-mini:enabled {
  color: var(--sb-danger);
}

/* ===== 场景条 ===== */

.sbw__scenes {
  display: flex;
  align-items: center;
  gap: 6px;
  min-height: 34px;
  padding: 3px 6px;
  border-bottom: 1px solid var(--sc-border-mute);
  flex: none;
}

.sbw__scenes-label,
.sbw__deck-label {
  flex: none;
  font-family: var(--sc-code-font, ui-monospace, monospace);
  font-size: 9.5px;
  font-weight: 700;
  letter-spacing: 0.1em;
  color: var(--sc-text-secondary);
}

.sbw__scene-list {
  display: flex;
  flex: 1;
  gap: 4px;
  min-width: 0;
  overflow-x: auto;
  scrollbar-width: thin;
}

.sbw__scenes-hint {
  align-self: center;
  font-size: 11.5px;
  color: var(--sc-text-secondary);
  white-space: nowrap;
}

.sbw__scene {
  flex: none;
  max-width: 160px;
  height: 26px;
  padding: 0 10px;
  overflow: hidden;
  border: 1px solid var(--sc-border-mute);
  border-radius: var(--sb-radius);
  background: var(--sc-bg-elevated);
  font: inherit;
  font-size: 12px;
  color: var(--sc-text-primary);
  white-space: nowrap;
  text-overflow: ellipsis;
  cursor: pointer;
}

.sbw__scene:hover {
  border-color: var(--sb-accent);
}

.sbw__scene.is-on {
  border-color: var(--sb-accent);
  box-shadow: inset 0 -2px 0 var(--sb-accent);
  font-weight: 600;
}

.sbw__scene.is-editing {
  display: inline-flex;
  align-items: center;
  padding: 0 0 0 6px;
  cursor: default;
}

.sbw__scene-input {
  width: 96px;
  min-width: 0;
  border: 0;
  outline: 0;
  background: transparent;
  font: inherit;
  font-size: 12px;
  color: var(--sc-text-primary);
}

.sbw__scene-x {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 22px;
  height: 100%;
  padding: 0;
  border: 0;
  border-left: 1px solid var(--sc-border-mute);
  background: transparent;
  color: var(--sc-text-secondary);
  cursor: pointer;
}

.sbw__scene-x:hover {
  color: var(--sb-danger);
}

/* ===== 主体 ===== */

.sbw__body {
  position: relative;
  display: flex;
  flex: 1;
  min-height: 0;
}

.sbw__grid-wrap {
  flex: 1;
  min-width: 0;
  overflow-y: auto;
  padding: 6px;
  background: var(--sb-well);
  scrollbar-width: thin;
}

.sbw__grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(112px, 1fr));
  grid-auto-rows: var(--sb-pad-height);
  gap: 5px;
}

.sbw.is-narrow .sbw__grid {
  grid-template-columns: repeat(auto-fill, minmax(96px, 1fr));
}

.sbw__cell {
  min-width: 0;
  min-height: 0;
}

.sbw__cell > :deep(.sb-pad) {
  width: 100%;
  height: 100%;
}

.sbw__cell.is-dragged {
  opacity: 0.4;
}

.sbw__cell.is-drop {
  outline: 2px solid var(--sb-accent);
  outline-offset: 1px;
  border-radius: var(--sb-radius);
}

.sbw__add {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 4px;
  min-width: 0;
  border: 1px dashed var(--sc-border-strong, var(--sc-border-mute));
  border-radius: var(--sb-radius);
  background: transparent;
  font: inherit;
  font-size: 12px;
  color: var(--sc-text-secondary);
  cursor: pointer;
}

.sbw__add:hover,
.sbw__add.is-on {
  border-color: var(--sb-accent);
  color: var(--sc-text-primary);
}

.sbw__blank {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 10px;
  height: 100%;
  min-height: 120px;
  font-size: 12.5px;
  color: var(--sc-text-secondary);
}

.sbw__blank p {
  margin: 0;
}

.sbw__side {
  display: flex;
  flex-direction: column;
  width: 292px;
  flex: none;
  min-height: 0;
  border-left: 1px solid var(--sc-border-mute);
  background: var(--sc-bg-elevated);
}

.sbw.is-narrow .sbw__side {
  position: absolute;
  inset: 0 0 0 auto;
  z-index: 3;
  width: min(100%, 320px);
  box-shadow: -8px 0 20px rgba(0, 0, 0, 0.18);
}

.sbw__side > * {
  flex: 1;
  min-height: 0;
}

/* ===== 输出台 ===== */

.sbw__deck {
  display: flex;
  flex-direction: column;
  gap: 5px;
  padding: 5px 6px 6px;
  border-top: 1px solid var(--sc-border-mute);
  background: var(--sc-bg-surface, var(--sc-bg-elevated));
  flex: none;
}

.sbw__deck-row {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
}

.sbw__deck-toggle {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 26px;
  padding: 0 6px;
  border: 1px solid var(--sc-border-mute);
  border-radius: var(--sb-radius);
  background: transparent;
  cursor: pointer;
  flex: none;
}

.sbw__deck-toggle[aria-expanded='true'] {
  border-color: var(--sc-border-strong, var(--sc-border-mute));
}

.sbw__fader {
  display: flex;
  align-items: center;
  gap: 6px;
  flex: 1;
  min-width: 90px;
  max-width: 220px;
}

.sbw__fader .n-slider {
  flex: 1;
  min-width: 40px;
}

.sbw__fader .sb-mono {
  width: 24px;
  text-align: right;
}

.sbw__panic {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 28px;
  margin-left: auto;
  padding: 0 12px;
  border: 1px solid var(--sb-danger);
  border-radius: var(--sb-radius);
  background: color-mix(in srgb, var(--sb-danger) 12%, transparent);
  font-family: var(--sc-code-font, ui-monospace, monospace);
  font-size: 11px;
  font-weight: 700;
  letter-spacing: 0.06em;
  color: var(--sb-danger);
  cursor: pointer;
  flex: none;
}

.sbw__panic:hover:not(:disabled) {
  background: var(--sb-danger);
  color: var(--sb-accent-text);
}

.sbw__panic:disabled {
  border-color: var(--sc-border-mute);
  background: transparent;
  color: var(--sc-text-secondary);
  opacity: 0.6;
  cursor: default;
}

.sbw__voices {
  max-height: 112px;
  overflow-y: auto;
  scrollbar-width: thin;
}

.sbw.is-narrow .sbw__deck-row {
  flex-wrap: wrap;
  gap: 6px 10px;
}

.sbw.is-narrow .sbw__fader {
  max-width: none;
}


/* ===== 缩放手柄 ===== */

.sbw__resize {
  position: absolute;
  z-index: 4;
  touch-action: none;
}

.sbw__resize.is-n,
.sbw__resize.is-s { left: 14px; right: 14px; height: 6px; cursor: ns-resize; }
.sbw__resize.is-n { top: 0; }
.sbw__resize.is-s { bottom: 0; }
.sbw__resize.is-e,
.sbw__resize.is-w { top: 14px; bottom: 14px; width: 6px; cursor: ew-resize; }
.sbw__resize.is-e { right: 0; }
.sbw__resize.is-w { left: 0; }
.sbw__resize.is-ne,
.sbw__resize.is-nw,
.sbw__resize.is-se,
.sbw__resize.is-sw { width: 14px; height: 14px; }
.sbw__resize.is-ne { top: 0; right: 0; cursor: nesw-resize; }
.sbw__resize.is-nw { top: 0; left: 0; cursor: nwse-resize; }
.sbw__resize.is-se { right: 0; bottom: 0; cursor: nwse-resize; }
.sbw__resize.is-sw { bottom: 0; left: 0; cursor: nesw-resize; }

@media (pointer: coarse) {
  .sbw__resize.is-se { width: 26px; height: 26px; }
}
</style>
