<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { NCheckbox, NIcon, NInput, NSpin, useMessage } from 'naive-ui'
import { Headphones, PlayerStop, Search, Upload, X } from '@vicons/tabler'
import { useAudioStudioStore } from '@/stores/audioStudio'
import { matchText } from '@/utils/pinyinMatch'
import type { AudioAsset } from '@/types/audio'
import { SOUNDBOARD_BEHAVIORS, formatDuration, guessBehavior, newVoiceKey, type SoundboardBehaviorPreset } from './soundboard-config'
import { useSoundboardStore } from './store'

// 音源选择：从现有音频素材库（数据库或 S3 外部库）选取，可多选批量生成 Pad，
// 也可直接上传本地文件（复用工作台上传、配额与转码流程）。
// replace 模式只替换选中 Pad 的音源。

const props = defineProps<{ mode: 'add' | 'replace' }>()
const emit = defineEmits<{ (event: 'close'): void }>()

const RENDER_LIMIT = 200
const audio = useAudioStudioStore()
const board = useSoundboardStore()
const message = useMessage()
const query = ref('')
const picked = ref<string[]>([])
const behaviorKey = ref<'auto' | SoundboardBehaviorPreset['key']>('auto')
const uploading = ref(false)
const dragOver = ref(false)
const previewKey = ref('')
const previewAssetId = ref('')
const fileInput = ref<HTMLInputElement | null>(null)

const pool = computed(() => {
  const seen = new Set<string>()
  return [...audio.trackSelectableAssets, ...audio.assets].filter((asset) => {
    if (!asset?.id || seen.has(asset.id)) return false
    seen.add(asset.id)
    return true
  })
})
const folderOf = (asset: AudioAsset) => (asset.folderId ? audio.folderPathLookup[asset.folderId] || '' : '')
const filtered = computed(() => {
  const keyword = query.value.trim()
  if (!keyword) return pool.value
  return pool.value.filter((asset) => [asset.name, folderOf(asset), ...(asset.tags || [])].some((text) => text && matchText(keyword, text)))
})
const visible = computed(() => filtered.value.slice(0, RENDER_LIMIT))
const usedIds = computed(() => new Set(board.activeBoard.pads.map((pad) => pad.assetId)))
const chosenBehavior = computed(() => SOUNDBOARD_BEHAVIORS.find((item) => item.key === behaviorKey.value))
const canUpload = computed(() => audio.canManage && audio.ffmpegAvailable !== false)

watch(() => props.mode, () => { picked.value = [] })

function isPicked(id: string) {
  return picked.value.includes(id)
}

function togglePick(asset: AudioAsset) {
  if (props.mode === 'replace') {
    replaceWith(asset)
    return
  }
  picked.value = isPicked(asset.id) ? picked.value.filter((id) => id !== asset.id) : [...picked.value, asset.id]
}

function replaceWith(asset: AudioAsset) {
  const pad = board.selectedPad
  if (!pad) return
  board.stopPad(pad.id)
  pad.assetId = asset.id
  pad.assetName = asset.name
  pad.duration = asset.duration || 0
  stopPreview()
  emit('close')
}

function addPicked() {
  const assets = picked.value.map((id) => pool.value.find((asset) => asset.id === id)).filter((asset): asset is AudioAsset => !!asset)
  if (!assets.length) return
  try {
    const { created, skipped } = board.addPadsFromAssets(assets, chosenBehavior.value)
    message.success(`已添加 ${created.length} 个 Pad${skipped ? `，${skipped} 个超出上限未添加` : ''}`)
    picked.value = []
    if (created.length === 1) board.selectedPadId = created[0].id
  } catch (error) {
    message.error((error as Error).message)
  }
}

async function upload(files: File[]) {
  const audioFiles = files.filter((file) => !file.type || file.type.startsWith('audio/') || /\.(mp3|ogg|oga|opus|wav|flac|m4a|aac|webm)$/i.test(file.name))
  if (!audioFiles.length || uploading.value) return
  uploading.value = true
  try {
    const result = await board.uploadAndAdd(audioFiles, chosenBehavior.value)
    if (result.created.length) message.success(`已上传并添加 ${result.created.length} 个 Pad`)
    if (result.failed.length) message.warning(`${result.failed.length} 个文件上传失败：${result.failed[0].error || '未知原因'}`)
  } catch (error) {
    message.error((error as Error).message || '上传失败')
  } finally {
    uploading.value = false
  }
}

function onFiles(event: Event) {
  const input = event.target as HTMLInputElement
  void upload(Array.from(input.files || []))
  input.value = ''
}

function onDrop(event: DragEvent) {
  dragOver.value = false
  if (!event.dataTransfer?.files?.length) return
  event.preventDefault()
  if (props.mode === 'add' && canUpload.value) void upload(Array.from(event.dataTransfer.files))
}

function stopPreview() {
  if (previewKey.value) audio.stopLayer(previewKey.value, { fadeOut: 120 })
  previewKey.value = ''
  previewAssetId.value = ''
}

async function togglePreview(asset: AudioAsset) {
  const same = previewAssetId.value === asset.id
  stopPreview()
  if (same) return
  const key = newVoiceKey('cue', 'browser')
  previewKey.value = key
  previewAssetId.value = asset.id
  const track = await audio.playLayer(key, { assetId: asset.id, asset, volume: 0.9, fadeIn: 0, fadeOut: 120, loop: false, localOnly: true, label: asset.name })
  if (!track || track.status === 'error') message.error('试听加载失败')
}

const previewPlaying = computed(() => {
  const track = previewKey.value ? audio.layers[previewKey.value] : null
  return !!track && (track.playRequested || track.status === 'loading')
})

onBeforeUnmount(stopPreview)
</script>

<template>
  <section
    class="sb-browser"
    :class="{ 'is-drag': dragOver }"
    data-sc-soundboard-part="browser"
    :aria-label="mode === 'add' ? '添加音源' : '更换音源'"
    @dragover.prevent="dragOver = mode === 'add'"
    @dragleave="dragOver = false"
    @drop="onDrop"
  >
    <header class="sb-insp-head">
      <span class="sb-head-title">{{ mode === 'add' ? '添加音源' : '更换音源' }}</span>
      <span class="sb-flex" />
      <button type="button" class="sb-icon" title="关闭" @click="emit('close')"><NIcon :size="15"><X /></NIcon></button>
    </header>

    <div class="sb-browser__tools">
      <NInput v-model:value="query" size="small" clearable placeholder="搜索名称、目录或标签（支持拼音）">
        <template #prefix><NIcon :size="14"><Search /></NIcon></template>
      </NInput>
      <div v-if="mode === 'add'" class="sb-seg sb-seg--wrap" role="radiogroup" aria-label="新 Pad 的演出行为">
        <button type="button" class="sb-seg__item" :class="{ 'is-on': behaviorKey === 'auto' }" title="按时长推断：长曲为背景音乐，中等为环境循环，短音为即时音效" @click="behaviorKey = 'auto'">自动</button>
        <button
          v-for="item in SOUNDBOARD_BEHAVIORS"
          :key="item.key"
          type="button"
          class="sb-seg__item"
          :class="{ 'is-on': behaviorKey === item.key }"
          :title="item.hint"
          @click="behaviorKey = item.key"
        >{{ item.label }}</button>
      </div>
    </div>

    <div class="sb-browser__list" role="listbox" :aria-multiselectable="mode === 'add'">
      <div v-if="board.sourcesLoading && !pool.length" class="sb-empty"><NSpin size="small" /></div>
      <div v-else-if="!visible.length" class="sb-empty">
        {{ pool.length ? '没有匹配的音频' : '素材库中还没有音频，可直接上传' }}
      </div>
      <div
        v-for="asset in visible"
        :key="asset.id"
        class="sb-browser__row"
        :class="{ 'is-picked': isPicked(asset.id), 'is-used': usedIds.has(asset.id) }"
        role="option"
        :aria-selected="isPicked(asset.id)"
        tabindex="0"
        @click="togglePick(asset)"
        @keydown.enter.prevent="togglePick(asset)"
        @keydown.space.prevent="togglePick(asset)"
      >
        <NCheckbox v-if="mode === 'add'" :checked="isPicked(asset.id)" tabindex="-1" @click.stop="togglePick(asset)" />
        <span class="sb-browser__kind" :style="{ background: guessBehavior(asset).color }" :title="guessBehavior(asset).label" />
        <span class="sb-browser__text">
          <span class="sb-browser__name">{{ asset.name }}</span>
          <span v-if="folderOf(asset) || usedIds.has(asset.id)" class="sb-browser__sub">
            {{ folderOf(asset) }}<template v-if="usedIds.has(asset.id)">{{ folderOf(asset) ? ' · ' : '' }}已在本板</template>
          </span>
        </span>
        <span class="sb-mono sb-browser__dur">{{ formatDuration(asset.duration) }}</span>
        <button
          type="button"
          class="sb-icon"
          :class="{ 'is-on': previewAssetId === asset.id && previewPlaying }"
          :title="previewAssetId === asset.id && previewPlaying ? '停止试听' : '本机试听'"
          @click.stop="togglePreview(asset)"
        >
          <NIcon :size="15"><PlayerStop v-if="previewAssetId === asset.id && previewPlaying" /><Headphones v-else /></NIcon>
        </button>
      </div>
      <div v-if="filtered.length > RENDER_LIMIT" class="sb-hint sb-browser__more">仅显示前 {{ RENDER_LIMIT }} 项，请输入关键词缩小范围</div>
    </div>

    <footer v-if="mode === 'add'" class="sb-browser__foot">
      <button type="button" class="sb-btn" :disabled="!canUpload || uploading" title="上传本地音频（可多选，或直接拖入此面板）" @click="fileInput?.click()">
        <NSpin v-if="uploading" :size="12" />
        <NIcon v-else :size="14"><Upload /></NIcon>
        {{ uploading ? '上传中' : '上传' }}
      </button>
      <input ref="fileInput" type="file" accept="audio/*,.mp3,.ogg,.opus,.wav,.flac,.m4a,.aac,.webm" multiple hidden @change="onFiles" />
      <span class="sb-flex" />
      <button type="button" class="sb-btn is-primary" :disabled="!picked.length" @click="addPicked">
        添加{{ picked.length ? ` ${picked.length} 个` : '' }}
      </button>
    </footer>
    <div v-if="dragOver" class="sb-browser__drop">松开以上传并添加为 Pad</div>
  </section>
</template>

<style scoped>
.sb-browser {
  position: relative;
  display: flex;
  flex-direction: column;
  height: 100%;
  min-height: 0;
}

.sb-browser__tools {
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: 8px 10px;
  border-bottom: 1px solid var(--sc-border-mute);
}

.sb-browser__list {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: 4px 0;
}

.sb-browser__row {
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: 38px;
  padding: 3px 6px 3px 10px;
  border-bottom: 1px solid color-mix(in srgb, var(--sc-border-mute) 60%, transparent);
  cursor: pointer;
}

.sb-browser__row:hover,
.sb-browser__row:focus-visible {
  background: var(--sc-bg-hover);
  outline: none;
}

.sb-browser__row.is-picked {
  background: color-mix(in srgb, var(--sb-accent) 12%, transparent);
}

.sb-browser__kind {
  width: 3px;
  align-self: stretch;
  flex: none;
  margin: 3px 0;
  border-radius: 1px;
}

.sb-browser__text {
  display: flex;
  flex: 1;
  flex-direction: column;
  min-width: 0;
}

.sb-browser__name,
.sb-browser__sub {
  display: -webkit-box;
  overflow: hidden;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 1;
  overflow-wrap: anywhere;
}

.sb-browser__name {
  font-size: 12.5px;
}

.sb-browser__sub {
  font-size: 11px;
  color: var(--sc-text-secondary);
}

.sb-browser__dur {
  flex: none;
}

.sb-browser__more {
  padding: 8px 10px;
}

.sb-browser__foot {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 8px 10px;
  border-top: 1px solid var(--sc-border-mute);
}

.sb-browser__drop {
  position: absolute;
  inset: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  border: 2px dashed var(--sb-accent);
  background: color-mix(in srgb, var(--sc-bg-elevated) 88%, transparent);
  color: var(--sc-text-primary);
  font-weight: 600;
  pointer-events: none;
}
</style>
