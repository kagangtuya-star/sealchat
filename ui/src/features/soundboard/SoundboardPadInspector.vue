<script setup lang="ts">
import { computed } from 'vue'
import { NAutoComplete, NIcon, NInput, NInputNumber, NSlider } from 'naive-ui'
import { ArrowLeft, ArrowRight, Copy, Headphones, PlayerStop, Replace, Trash, X } from '@vicons/tabler'
import {
  SOUNDBOARD_BEHAVIORS,
  SOUNDBOARD_COLORS,
  SOUNDBOARD_LIMITS,
  applyBehavior,
  behaviorOf,
  formatDuration,
  type SoundboardRetrigger,
} from './soundboard-config'
import { useSoundboardStore } from './store'

// 选中 Pad 的属性编辑。编辑直接写入音效板配置（本地自动保存）；
// 音量修改会同步到该 Pad 正在播放的声部。

const emit = defineEmits<{
  (event: 'replace-source'): void
  (event: 'close'): void
}>()

const board = useSoundboardStore()
const pad = computed(() => board.selectedPad)
const index = computed(() => (pad.value ? board.activeBoard.pads.findIndex((item) => item.id === pad.value!.id) : -1))
const behavior = computed(() => (pad.value ? behaviorOf(pad.value) : null))
const asset = computed(() => (pad.value ? board.assetFor(pad.value) : null))
const cueActive = computed(() => !!pad.value && board.padState(pad.value.id, 'cue') !== 'idle')
const groupOptions = computed(() => {
  const input = pad.value?.group.trim() || ''
  return board.groupNames.filter((name) => !input || name.includes(input)).map((name) => ({ label: name, value: name }))
})
const retriggerOptions: Array<{ value: SoundboardRetrigger; label: string }> = [
  { value: 'restart', label: '重新开始' },
  { value: 'overlap', label: '叠加声部' },
  { value: 'toggle', label: '再按停止' },
]

function setVolume(value: number) {
  if (!pad.value) return
  pad.value.volume = value
  board.applyPadVolume(pad.value)
}

function setMode(mode: 'oneshot' | 'loop') {
  if (!pad.value) return
  pad.value.mode = mode
  if (mode === 'loop') pad.value.retrigger = 'toggle'
  else if (pad.value.retrigger === 'toggle') pad.value.retrigger = 'restart'
}

function setGroup(value: string) {
  if (pad.value) pad.value.group = Array.from(value.replace(/\s+/g, ' ')).slice(0, SOUNDBOARD_LIMITS.group).join('')
}

function setName(value: string) {
  if (pad.value) pad.value.name = Array.from(value).slice(0, SOUNDBOARD_LIMITS.name).join('')
}

function toggleCue() {
  if (!pad.value) return
  if (cueActive.value) board.stopPad(pad.value.id, 'cue')
  else void board.triggerPad(pad.value.id, { bus: 'cue' })
}

function move(delta: number) {
  if (pad.value) board.movePad(pad.value.id, index.value + delta)
}

function duplicate() {
  const copy = pad.value ? board.duplicatePad(pad.value.id) : null
  if (copy) board.selectedPadId = copy.id
}
</script>

<template>
  <section v-if="pad" class="sb-insp" data-sc-soundboard-part="inspector" aria-label="Pad 设置">
    <header class="sb-insp__head">
      <span class="sb-insp__swatch" :style="{ background: pad.color }" />
      <span class="sb-insp__title">PAD {{ String(index + 1).padStart(2, '0') }}</span>
      <span class="sb-flex" />
      <button type="button" class="sb-icon" title="前移" :disabled="index <= 0" @click="move(-1)"><NIcon :size="15"><ArrowLeft /></NIcon></button>
      <button type="button" class="sb-icon" title="后移" :disabled="index >= board.activeBoard.pads.length - 1" @click="move(1)"><NIcon :size="15"><ArrowRight /></NIcon></button>
      <button type="button" class="sb-icon" title="关闭" @click="emit('close')"><NIcon :size="15"><X /></NIcon></button>
    </header>

    <div class="sb-insp__body">
      <label class="sb-field">
        <span class="sb-label">名称</span>
        <NInput size="small" :value="pad.name" :maxlength="SOUNDBOARD_LIMITS.name" @update:value="setName" />
      </label>

      <div class="sb-field">
        <span class="sb-label">音源</span>
        <div class="sb-insp__source">
          <span class="sb-insp__source-name" :class="{ 'is-missing': board.isAssetMissing(pad) }" :title="asset?.name || pad.assetName">
            {{ asset?.name || pad.assetName || pad.assetId }}
          </span>
          <span class="sb-mono">{{ formatDuration(asset?.duration || pad.duration) }}</span>
          <button type="button" class="sb-icon" :class="{ 'is-on': cueActive }" :title="cueActive ? '停止试听' : '本机试听'" @click="toggleCue">
            <NIcon :size="15"><PlayerStop v-if="cueActive" /><Headphones v-else /></NIcon>
          </button>
          <button type="button" class="sb-icon" title="更换音源" @click="emit('replace-source')"><NIcon :size="15"><Replace /></NIcon></button>
        </div>
        <span v-if="board.isAssetMissing(pad)" class="sb-hint is-warn">当前素材库中找不到该音源，可能已被删除或无权访问。</span>
      </div>

      <div class="sb-field">
        <span class="sb-label">演出行为</span>
        <div class="sb-seg sb-seg--grid">
          <button
            v-for="item in SOUNDBOARD_BEHAVIORS"
            :key="item.key"
            type="button"
            class="sb-seg__item"
            :class="{ 'is-on': behavior === item.key }"
            :title="item.hint"
            @click="applyBehavior(pad, item)"
          >{{ item.label }}</button>
        </div>
      </div>

      <div class="sb-insp__grid">
        <div class="sb-field">
          <span class="sb-label">播放</span>
          <div class="sb-seg">
            <button type="button" class="sb-seg__item" :class="{ 'is-on': pad.mode === 'oneshot' }" @click="setMode('oneshot')">单次</button>
            <button type="button" class="sb-seg__item" :class="{ 'is-on': pad.mode === 'loop' }" @click="setMode('loop')">循环</button>
          </div>
        </div>
        <div class="sb-field">
          <span class="sb-label">互斥组</span>
          <NAutoComplete
            size="small"
            :value="pad.group"
            :options="groupOptions"
            placeholder="无"
            clearable
            @update:value="(value: string | null) => setGroup(value || '')"
          />
        </div>
      </div>

      <div v-if="pad.mode === 'oneshot'" class="sb-field">
        <span class="sb-label">再次触发</span>
        <div class="sb-seg">
          <button
            v-for="item in retriggerOptions"
            :key="item.value"
            type="button"
            class="sb-seg__item"
            :class="{ 'is-on': pad.retrigger === item.value }"
            @click="pad.retrigger = item.value"
          >{{ item.label }}</button>
        </div>
      </div>

      <div class="sb-field">
        <span class="sb-label">音量 <b class="sb-mono">{{ Math.round(pad.volume * 100) }}</b></span>
        <NSlider :value="pad.volume" :min="0" :max="1" :step="0.01" :tooltip="false" @update:value="setVolume" />
      </div>

      <div class="sb-insp__grid">
        <label class="sb-field">
          <span class="sb-label">淡入 ms</span>
          <NInputNumber :value="pad.fadeIn" size="small" :min="0" :max="10000" :step="100" :show-button="false" @update:value="(v: number | null) => (pad!.fadeIn = v ?? 0)" />
        </label>
        <label class="sb-field">
          <span class="sb-label">淡出 ms</span>
          <NInputNumber :value="pad.fadeOut" size="small" :min="0" :max="10000" :step="100" :show-button="false" @update:value="(v: number | null) => (pad!.fadeOut = v ?? 0)" />
        </label>
      </div>

      <div class="sb-field">
        <span class="sb-label">颜色</span>
        <div class="sb-insp__colors">
          <button
            v-for="color in SOUNDBOARD_COLORS"
            :key="color"
            type="button"
            class="sb-insp__color"
            :class="{ 'is-on': pad.color === color }"
            :style="{ background: color }"
            :aria-label="`颜色 ${color}`"
            @click="pad.color = color"
          />
          <label class="sb-insp__color sb-insp__color--custom" title="自定义颜色" :style="{ background: pad.color }">
            <input type="color" :value="pad.color" @input="pad.color = ($event.target as HTMLInputElement).value" />
          </label>
        </div>
      </div>
    </div>

    <footer class="sb-insp__foot">
      <button type="button" class="sb-btn" @click="duplicate"><NIcon :size="14"><Copy /></NIcon>复制</button>
      <span class="sb-flex" />
      <button type="button" class="sb-btn is-danger" @click="board.removePad(pad.id)"><NIcon :size="14"><Trash /></NIcon>删除</button>
    </footer>
  </section>
</template>

<style scoped>
.sb-insp {
  display: flex;
  flex-direction: column;
  min-height: 0;
  height: 100%;
}

.sb-insp__head {
  display: flex;
  align-items: center;
  gap: 6px;
  height: 34px;
  padding: 0 6px 0 10px;
  border-bottom: 1px solid var(--sc-border-mute);
}

.sb-insp__swatch {
  width: 10px;
  height: 10px;
  border-radius: 1px;
}

.sb-insp__title {
  font-family: var(--sc-code-font, ui-monospace, monospace);
  font-size: 11px;
  letter-spacing: 0.08em;
  color: var(--sc-text-secondary);
}

.sb-insp__body {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: 12px;
  min-height: 0;
  padding: 10px;
  overflow-y: auto;
}

.sb-insp__grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 8px;
}

.sb-insp__source {
  display: flex;
  align-items: center;
  gap: 4px;
  min-width: 0;
  height: 30px;
  padding: 0 2px 0 8px;
  border: 1px solid var(--sc-border-mute);
  border-radius: var(--sb-radius);
  background: var(--sc-bg-input, var(--sb-well));
}

.sb-insp__source-name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  -webkit-line-clamp: 1;
  display: -webkit-box;
  -webkit-box-orient: vertical;
  font-size: 12px;
}

.sb-insp__source-name.is-missing {
  color: var(--sb-danger);
}

.sb-insp__colors {
  display: flex;
  flex-wrap: wrap;
  gap: 5px;
}

.sb-insp__color {
  position: relative;
  width: 20px;
  height: 20px;
  padding: 0;
  border: 1px solid var(--sc-border-mute);
  border-radius: 2px;
  cursor: pointer;
}

.sb-insp__color.is-on {
  outline: 2px solid var(--sc-text-primary);
  outline-offset: 1px;
}

.sb-insp__color--custom {
  display: inline-block;
  overflow: hidden;
  background-image: linear-gradient(45deg, transparent 45%, var(--sc-bg-elevated) 45% 55%, transparent 55%);
}

.sb-insp__color--custom input {
  position: absolute;
  inset: 0;
  opacity: 0;
  cursor: pointer;
}

.sb-insp__foot {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 8px 10px;
  border-top: 1px solid var(--sc-border-mute);
}
</style>
