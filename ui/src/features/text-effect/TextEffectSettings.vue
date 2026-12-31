<script setup lang="ts">
import { computed, ref } from 'vue'
import { NButton, NColorPicker, NIcon, NInput, NSelect, NTab, NTabs } from 'naive-ui'
import { Crosshair, Photo, Trash } from '@vicons/tabler'
import {
  mediaFxDurationForSpeed, mediaFxMotionSpeed, type MediaFxMotionPreset,
} from '@/features/media-fx/media-fx'
import EffectCatalog from '@/views/theater/overlays/SceneOverlayEffectCatalog.vue'
import Inspector from '@/views/theater/overlays/SceneOverlayInspector.vue'
import { registerBuiltInSceneOverlayEffects } from '@/views/theater/overlays/effects'
import { getSceneOverlayEffect } from '@/views/theater/overlays/scene-overlay-registry'
import type { TheaterEffectFrameBox } from '@/views/theater/effects/theater-effect-position'
import type { StageObjectTransform, StageSceneOverlayBinding } from '@/views/theater/shared/stage-types'
import { textEffectEnterEffects, textEffectExitEffects, type TextEffectConfig } from './text-effect-config'
import { textEffectEnterLabels, textEffectExitLabels } from './text-effect-motion'
import { textEffectPresets, type TextEffectPreset } from './text-effect-presets'
import { resolveTextEffectPhases, type TextEffectTimeline } from './text-effect-timing'
import TextEffectSlider from './TextEffectSlider.vue'
import TextEffectTemplatePicker from '@/features/text-effect-template/TextEffectTemplatePicker.vue'

const props = defineProps<{
  config: TextEffectConfig
  transform: StageObjectTransform
  durationMs: number
  timeline?: TextEffectTimeline
  suggestion?: { durationMs: number, exceedsLimit: boolean }
  portal?: HTMLElement
  uploading?: boolean
  /** Empty for personal effects, which cannot use templates of a world. */
  worldId: string
  resolveImage: (url: string, resourceId?: string) => string
}>()
const emit = defineEmits<{
  change: [config: TextEffectConfig]
  transform: [transform: StageObjectTransform]
  duration: [durationMs: number]
  preset: [preset: TextEffectPreset]
  screen: []
  image: []
}>()

registerBuiltInSceneOverlayEffects()
const tab = ref('preset')

const edit = (mutate: (config: TextEffectConfig) => void) => {
  const { doc, images, ...rest } = props.config
  const next = { ...JSON.parse(JSON.stringify(rest)), doc, images } as TextEffectConfig
  mutate(next)
  emit('change', next)
}
const place = (patch: Partial<StageObjectTransform>) => emit('transform', { ...props.transform, ...patch })

const areas: Array<{ label: string } & TheaterEffectFrameBox> = [
  { label: '全屏', x: 960, y: 540, width: 1920, height: 1080 },
  { label: '中央标题', x: 960, y: 520, width: 1600, height: 460 },
  { label: '顶部横幅', x: 960, y: 160, width: 1760, height: 240 },
  { label: '底部字幕', x: 960, y: 920, width: 1600, height: 200 },
  { label: '左侧', x: 500, y: 540, width: 860, height: 860 },
  { label: '右侧', x: 1420, y: 540, width: 860, height: 860 },
]
const areaActive = (area: TheaterEffectFrameBox) => (['x', 'y', 'width', 'height'] as const).every((key) => Math.abs(props.transform[key] - area[key]) < 1)
const alignOptions = [{ value: 'left', label: '左' }, { value: 'center', label: '中' }, { value: 'right', label: '右' }] as const
const valignOptions = [{ value: 'top', label: '上' }, { value: 'middle', label: '中' }, { value: 'bottom', label: '下' }] as const
const fitOptions = [
  { value: 'shrink', label: '自动缩小' }, { value: 'none', label: '原始尺寸' }, { value: 'clip', label: '裁剪溢出' },
] as const
const surfaceOptions = [
  { value: 'none', label: '透明' }, { value: 'panel', label: '底板' }, { value: 'gradient', label: '柔边' }, { value: 'banner', label: '横幅' },
] as const
const ornamentOptions = [
  { value: 'none', label: '无' }, { value: 'lines', label: '线条' }, { value: 'frame', label: '边框' }, { value: 'corners', label: '四角' },
] as const
const motionOptions: Array<{ value: MediaFxMotionPreset, label: string }> = [
  { value: 'none', label: '静止' }, { value: 'breathe', label: '呼吸' }, { value: 'float', label: '漂浮' }, { value: 'drift', label: '漂移' },
  { value: 'zoom', label: '缩放' }, { value: 'shake', label: '震动' }, { value: 'shake-x', label: '横震' }, { value: 'shake-y', label: '纵震' },
]
const setMotion = (preset: MediaFxMotionPreset) => edit(({ motion }) => {
  const speed = motion.preset === 'none' ? 1 : mediaFxMotionSpeed(motion)
  motion.preset = preset
  if (preset !== 'none') motion.durationMs = mediaFxDurationForSpeed(preset, speed)
})
const motionSpeed = computed(() => Math.min(3, Math.max(0.25, mediaFxMotionSpeed(props.config.motion))))

const phases = computed(() => resolveTextEffectPhases(props.config.timing, props.durationMs))
const seconds = (ms: number) => `${(ms / 1000).toFixed(ms % 1000 ? 1 : 0)} 秒`
const timingNote = computed(() => {
  const { timeline, suggestion, config } = props
  if (!timeline || !suggestion) return null
  if (config.timing.mode === 'original' && timeline.overflow) {
    return { tone: 'warning', text: suggestion.exceedsLimit ? '按原始节奏超过 30 秒上限，结尾不会完整出现。请改用自动适配或拆成两条。' : '按原始节奏时间不够，结尾不会完整出现。' }
  }
  if (timeline.rate < 0.98) return { tone: timeline.rate < 0.4 ? 'warning' : 'info', text: `逐字节奏加快到 ${(1 / Math.max(0.01, timeline.rate)).toFixed(1)} 倍，在 ${seconds(timeline.revealEnd)}时全部出现。` }
  return { tone: 'info', text: timeline.revealEnd ? `文字在 ${seconds(timeline.revealEnd)}时全部出现。` : '文字随入场一起出现。' }
})
const phaseShort = computed(() => {
  const { enter, exit } = props.config.timing
  return phases.value.enterMs < (enter.effect === 'none' ? 0 : enter.durationMs) || phases.value.exitMs < (exit.effect === 'none' ? 0 : exit.durationMs)
})

const query = ref('')
const picking = ref(false)
const companion = computed<StageSceneOverlayBinding | undefined>(() => props.config.companion
  ? { ...props.config.companion.effect, layer: 'aboveCharacters' } : undefined)
const pickCompanion = (binding: StageSceneOverlayBinding) => {
  const { layer: _, media: _media, ...effect } = binding
  edit((next) => { next.companion = { area: 'screen', depth: 'back', ...next.companion, effect } })
  picking.value = false
  query.value = ''
}
const updateCompanion = ({ layer: _, media: _media, ...effect }: StageSceneOverlayBinding) => edit((next) => {
  if (next.companion) next.companion.effect = effect
})
</script>

<template>
  <div class="tfx-settings">
    <NTabs v-model:value="tab" type="line" size="small" class="tfx-settings__tabs">
      <NTab name="preset">预设</NTab><NTab name="layout">布局</NTab><NTab name="timing">时间</NTab>
      <NTab name="motion">动画</NTab><NTab name="style">外观</NTab><NTab name="companion">伴随</NTab><NTab v-if="worldId" name="custom">自定义</NTab>
    </NTabs>

    <div class="tfx-settings__body">
      <template v-if="tab === 'preset'">
        <div class="tfx-presets">
          <button v-for="preset in textEffectPresets" :key="preset.id" type="button" @click="emit('preset', preset)">
            <strong>{{ preset.name }}</strong><small>{{ preset.hint }}</small>
          </button>
        </div>
        <p class="tfx-note">套用预设会替换布局、动画和外观；你写过的正文不会改动。</p>
      </template>

      <template v-else-if="tab === 'layout'">
        <h4>范围</h4>
        <div class="tfx-chips">
          <button v-for="area in areas" :key="area.label" type="button" :class="{ 'is-active': areaActive(area) }"
            @click="place({ x: area.x, y: area.y, width: area.width, height: area.height, rotation: 0 })">{{ area.label }}</button>
        </div>
        <TextEffectSlider label="水平位置" :value="Math.round(transform.x)" :min="0" :max="1920" @change="place({ x: $event })" />
        <TextEffectSlider label="垂直位置" :value="Math.round(transform.y)" :min="0" :max="1080" @change="place({ y: $event })" />
        <TextEffectSlider label="宽度" :value="Math.round(transform.width)" :min="80" :max="1920" @change="place({ width: $event })" />
        <TextEffectSlider label="高度" :value="Math.round(transform.height)" :min="40" :max="1080" @change="place({ height: $event })" />
        <TextEffectSlider label="旋转" :value="Math.round(transform.rotation)" :min="-180" :max="180" unit="°" @change="place({ rotation: $event })" />
        <NButton size="small" secondary @click="emit('screen')"><template #icon><NIcon :component="Crosshair" /></template>在实际屏幕上框选</NButton>

        <h4>排版</h4>
        <div class="tfx-line"><span>水平对齐</span><div class="tfx-chips">
          <button v-for="item in alignOptions" :key="item.value" type="button" :class="{ 'is-active': config.layout.align === item.value }" @click="edit(next => { next.layout.align = item.value })">{{ item.label }}</button>
        </div></div>
        <div class="tfx-line"><span>垂直对齐</span><div class="tfx-chips">
          <button v-for="item in valignOptions" :key="item.value" type="button" :class="{ 'is-active': config.layout.valign === item.value }" @click="edit(next => { next.layout.valign = item.value })">{{ item.label }}</button>
        </div></div>
        <div class="tfx-line"><span>超出范围</span><div class="tfx-chips">
          <button v-for="item in fitOptions" :key="item.value" type="button" :class="{ 'is-active': config.layout.fit === item.value }" @click="edit(next => { next.layout.fit = item.value })">{{ item.label }}</button>
        </div></div>
        <p class="tfx-note">段落在正文里单独设置过对齐的，以正文为准。</p>
        <TextEffectSlider label="整体缩放" :value="Math.round(config.layout.scale * 100)" :min="25" :max="600" unit="%" @change="value => edit(next => { next.layout.scale = value / 100 })" />
        <TextEffectSlider label="默认字号" :value="config.layout.fontSize" :min="8" :max="400" @change="value => edit(next => { next.layout.fontSize = value })" />
        <TextEffectSlider label="行高" :value="config.layout.lineHeight" :min="0.8" :max="3" :step="0.05" @change="value => edit(next => { next.layout.lineHeight = value })" />
        <TextEffectSlider label="字距" :value="config.layout.letterSpacing" :min="-0.1" :max="2" :step="0.01" @change="value => edit(next => { next.layout.letterSpacing = value })" />
        <TextEffectSlider label="内边距" :value="config.layout.padding" :min="0" :max="300" @change="value => edit(next => { next.layout.padding = value })" />
      </template>

      <template v-else-if="tab === 'timing'">
        <TextEffectSlider label="总时长" :value="durationMs / 1000" :min="0.3" :max="30" :step="0.1" unit="秒" @change="emit('duration', Math.round($event * 1000))" />
        <div class="tfx-timeline" aria-hidden="true">
          <i :style="{ width: `${phases.enterMs / durationMs * 100}%` }" /><i :style="{ width: `${phases.exitMs / durationMs * 100}%` }" />
          <b v-if="timeline?.revealEnd" :style="{ left: `${timeline.revealAt / durationMs * 100}%`, width: `${Math.max(0, Math.min(timeline.revealEnd, durationMs) - timeline.revealAt) / durationMs * 100}%` }" />
        </div>
        <div class="tfx-timeline__legend"><span>入场</span><span>展示</span><span>出场</span></div>
        <TextEffectSlider label="入场" :value="config.timing.enter.durationMs / 1000" :min="0" :max="10" :step="0.1" unit="秒" :disabled="config.timing.enter.effect === 'none'"
          @change="value => edit(next => { next.timing.enter.durationMs = Math.round(value * 1000) })" />
        <TextEffectSlider label="出场" :value="config.timing.exit.durationMs / 1000" :min="0" :max="10" :step="0.1" unit="秒" :disabled="config.timing.exit.effect === 'none'"
          @change="value => edit(next => { next.timing.exit.durationMs = Math.round(value * 1000) })" />
        <p v-if="phaseShort" class="tfx-note is-warning">入场与出场超过总时长，播放时会按比例缩短。</p>
        <div class="tfx-line"><span>逐字节奏</span><div class="tfx-chips">
          <button type="button" :class="{ 'is-active': config.timing.mode === 'auto' }" @click="edit(next => { next.timing.mode = 'auto' })">自动适配</button>
          <button type="button" :class="{ 'is-active': config.timing.mode === 'original' }" @click="edit(next => { next.timing.mode = 'original' })">原始节奏</button>
        </div></div>
        <p v-if="timingNote" class="tfx-note" :class="`is-${timingNote.tone}`" role="status">{{ timingNote.text }}</p>
        <NButton v-if="suggestion && suggestion.durationMs !== durationMs" size="small" secondary @click="emit('duration', suggestion.durationMs)">
          使用建议时长（{{ seconds(suggestion.durationMs) }}）
        </NButton>
        <p class="tfx-note">正文中的「等待点击」会变成 0.9 秒停顿，观看者无需操作。</p>
      </template>

      <template v-else-if="tab === 'motion'">
        <h4>入场</h4>
        <div class="tfx-chips">
          <button v-for="item in textEffectEnterEffects" :key="item" type="button" :class="{ 'is-active': config.timing.enter.effect === item }" @click="edit(next => { next.timing.enter.effect = item })">{{ textEffectEnterLabels[item] }}</button>
        </div>
        <h4>出场</h4>
        <div class="tfx-chips">
          <button v-for="item in textEffectExitEffects" :key="item" type="button" :class="{ 'is-active': config.timing.exit.effect === item }" @click="edit(next => { next.timing.exit.effect = item })">{{ textEffectExitLabels[item] }}</button>
        </div>
        <h4>展示期间的整体运动</h4>
        <div class="tfx-chips">
          <button v-for="item in motionOptions" :key="item.value" type="button" :class="{ 'is-active': config.motion.preset === item.value }" @click="setMotion(item.value)">{{ item.label }}</button>
        </div>
        <template v-if="config.motion.preset !== 'none'">
          <TextEffectSlider label="强度" :value="Math.round(config.motion.intensity * 100)" :min="0" :max="100" unit="%" @change="value => edit(next => { next.motion.intensity = value / 100 })" />
          <TextEffectSlider label="速度" :value="motionSpeed" :min="0.25" :max="3" :step="0.05" unit="×" @change="value => edit(next => { next.motion.durationMs = mediaFxDurationForSpeed(next.motion.preset, value) })" />
        </template>
        <p class="tfx-note">逐字出现、抖动、波浪等局部效果，在正文中选中文字后用工具栏的演出按钮设置。</p>
      </template>

      <template v-else-if="tab === 'style'">
        <h4>文字</h4>
        <div class="tfx-line"><span>默认颜色</span><NColorPicker size="small" :value="config.style.color" :modes="['hex']" @update:value="value => edit(next => { next.style.color = value })" /></div>
        <TextEffectSlider label="描边" :value="config.style.stroke.width" :min="0" :max="24" @change="value => edit(next => { next.style.stroke.width = value })" />
        <div v-if="config.style.stroke.width" class="tfx-line"><span>描边颜色</span><NColorPicker size="small" :value="config.style.stroke.color" :modes="['hex']" @update:value="value => edit(next => { next.style.stroke.color = value })" /></div>
        <TextEffectSlider label="投影模糊" :value="config.style.shadow.blur" :min="0" :max="120" @change="value => edit(next => { next.style.shadow.blur = value })" />
        <TextEffectSlider label="投影水平" :value="config.style.shadow.x" :min="-60" :max="60" @change="value => edit(next => { next.style.shadow.x = value })" />
        <TextEffectSlider label="投影垂直" :value="config.style.shadow.y" :min="-60" :max="60" @change="value => edit(next => { next.style.shadow.y = value })" />
        <div class="tfx-line"><span>投影颜色</span><NColorPicker size="small" :value="config.style.shadow.color" :modes="['hex']" @update:value="value => edit(next => { next.style.shadow.color = value })" /></div>
        <TextEffectSlider label="外发光" :value="config.style.glow.size" :min="0" :max="120" @change="value => edit(next => { next.style.glow.size = value })" />
        <div v-if="config.style.glow.size" class="tfx-line"><span>发光颜色</span><NColorPicker size="small" :value="config.style.glow.color" :modes="['hex']" @update:value="value => edit(next => { next.style.glow.color = value })" /></div>
        <TextEffectSlider label="霓虹" :value="config.style.neon.size" :min="0" :max="60" @change="value => edit(next => { next.style.neon.size = value })" />
        <div v-if="config.style.neon.size" class="tfx-line"><span>霓虹颜色</span><NColorPicker size="small" :value="config.style.neon.color" :modes="['hex']" @update:value="value => edit(next => { next.style.neon.color = value })" /></div>
        <TextEffectSlider label="色差" :value="config.style.chroma" :min="0" :max="24" @change="value => edit(next => { next.style.chroma = value })" />
        <TextEffectSlider label="扫光" :value="Math.round(config.style.sweep.strength * 100)" :min="0" :max="100" unit="%" @change="value => edit(next => { next.style.sweep.strength = value / 100 })" />
        <template v-if="config.style.sweep.strength">
          <TextEffectSlider label="扫光周期" :value="config.style.sweep.durationMs / 1000" :min="0.6" :max="10" :step="0.1" unit="秒" @change="value => edit(next => { next.style.sweep.durationMs = Math.round(value * 1000) })" />
          <div class="tfx-line"><span>扫光颜色</span><NColorPicker size="small" :value="config.style.sweep.color" :modes="['hex']" @update:value="value => edit(next => { next.style.sweep.color = value })" /></div>
        </template>

        <h4>背景</h4>
        <div class="tfx-chips">
          <button v-for="item in surfaceOptions" :key="item.value" type="button" :class="{ 'is-active': config.backdrop.surface === item.value }" @click="edit(next => { next.backdrop.surface = item.value })">{{ item.label }}</button>
        </div>
        <template v-if="config.backdrop.surface !== 'none'">
          <div class="tfx-line"><span>背景颜色</span><NColorPicker size="small" :value="config.backdrop.color" :modes="['hex']" :show-alpha="false" @update:value="value => edit(next => { next.backdrop.color = value })" /></div>
          <TextEffectSlider label="不透明度" :value="Math.round(config.backdrop.opacity * 100)" :min="0" :max="100" unit="%" @change="value => edit(next => { next.backdrop.opacity = value / 100 })" />
        </template>
        <div class="tfx-line"><span>背景图片</span><div class="tfx-chips">
          <NButton size="tiny" secondary :loading="uploading" @click="emit('image')"><template #icon><NIcon :component="Photo" /></template>{{ config.backdrop.image ? '更换' : '上传' }}</NButton>
          <NButton v-if="config.backdrop.image" size="tiny" quaternary aria-label="移除背景图片" @click="edit(next => { next.backdrop.image = null })"><NIcon :component="Trash" /></NButton>
        </div></div>
        <TextEffectSlider v-if="config.backdrop.image" label="图片透明度" :value="Math.round(config.backdrop.imageOpacity * 100)" :min="0" :max="100" unit="%" @change="value => edit(next => { next.backdrop.imageOpacity = value / 100 })" />
        <TextEffectSlider v-if="config.backdrop.surface !== 'none' || config.backdrop.image || config.backdrop.ornament === 'frame'" label="圆角" :value="config.backdrop.radius" :min="0" :max="200" @change="value => edit(next => { next.backdrop.radius = value })" />
        <div class="tfx-line"><span>装饰</span><div class="tfx-chips">
          <button v-for="item in ornamentOptions" :key="item.value" type="button" :class="{ 'is-active': config.backdrop.ornament === item.value }" @click="edit(next => { next.backdrop.ornament = item.value })">{{ item.label }}</button>
        </div></div>
        <div v-if="config.backdrop.ornament !== 'none'" class="tfx-line"><span>装饰颜色</span><NColorPicker size="small" :value="config.backdrop.accent" :modes="['hex']" @update:value="value => edit(next => { next.backdrop.accent = value })" /></div>

        <h4>屏幕</h4>
        <TextEffectSlider label="压暗" :value="Math.round(config.backdrop.dim * 100)" :min="0" :max="100" unit="%" @change="value => edit(next => { next.backdrop.dim = value / 100 })" />
        <TextEffectSlider label="暗角" :value="Math.round(config.backdrop.vignette * 100)" :min="0" :max="100" unit="%" @change="value => edit(next => { next.backdrop.vignette = value / 100 })" />
        <TextEffectSlider label="电影黑边" :value="Math.round(config.backdrop.letterbox * 100)" :min="0" :max="30" unit="%" @change="value => edit(next => { next.backdrop.letterbox = value / 100 })" />
      </template>

      <TextEffectTemplatePicker v-else-if="tab === 'custom'" :stage="{ config, transform, durationMs, worldId, resolveImage }"
        @change="id => edit(next => { next.customTemplateId = id })" />

      <template v-else>
        <template v-if="config.companion && companion && !picking">
          <div class="tfx-line"><strong>{{ companion.name || getSceneOverlayEffect(companion.effectId)?.name }}</strong><NButton size="tiny" secondary @click="picking = true">更换</NButton></div>
          <div class="tfx-line"><span>作用范围</span><div class="tfx-chips">
            <button type="button" :class="{ 'is-active': config.companion.area === 'frame' }" @click="edit(next => { next.companion!.area = 'frame' })">文字框</button>
            <button type="button" :class="{ 'is-active': config.companion.area === 'screen' }" @click="edit(next => { next.companion!.area = 'screen' })">全屏</button>
          </div></div>
          <div class="tfx-line"><span>层次</span><div class="tfx-chips">
            <button type="button" :class="{ 'is-active': config.companion.depth === 'back' }" @click="edit(next => { next.companion!.depth = 'back' })">文字后方</button>
            <button type="button" :class="{ 'is-active': config.companion.depth === 'front' }" @click="edit(next => { next.companion!.depth = 'front' })">文字前方</button>
          </div></div>
          <Inspector :key="companion.id" class="tfx-inspector" :portal="portal" :binding="companion" can-edit :definition="getSceneOverlayEffect(companion.effectId)"
            @update="updateCompanion" @remove="edit(next => { next.companion = null })" />
        </template>
        <template v-else>
          <div class="tfx-line">
            <NInput v-model:value="query" size="small" clearable placeholder="搜索效果或分类" />
            <NButton v-if="config.companion" size="small" quaternary @click="picking = false">返回</NButton>
          </div>
          <p class="tfx-note">伴随特效随这条文字出现和消失，不影响正在使用的场景粒子。</p>
          <EffectCatalog class="tfx-catalog" :search="query.trim()" @add="pickCompanion" />
        </template>
      </template>
    </div>
  </div>
</template>

<style scoped>
.tfx-settings { display: flex; flex-direction: column; min-height: 0; --theater-border: var(--sc-border-mute); --theater-panel: var(--sc-bg-elevated); --theater-panel-muted: var(--sc-bg-page); }
.tfx-settings__tabs { flex: none; padding: 0 14px; }
.tfx-settings__tabs :deep(.n-tabs-tab-pad) { width: 16px; }
.tfx-settings__body { flex: 1; min-height: 0; overflow-y: auto; display: flex; flex-direction: column; gap: 8px; padding: 12px 16px 20px; }
.tfx-settings__body > * { flex: none; }
.tfx-settings h4 { margin: 10px 0 0; font-size: 13px; }
.tfx-settings h4:first-child { margin-top: 0; }
.tfx-line { display: flex; align-items: center; justify-content: space-between; gap: 10px; min-height: 28px; }
.tfx-line > span { flex: 0 0 74px; color: var(--sc-text-secondary); font-size: 12px; }
.tfx-line > .tfx-chips { flex: 1; }
.tfx-line :deep(.n-color-picker) { flex: 1; }
.tfx-chips { display: flex; flex-wrap: wrap; gap: 6px; }
.tfx-chips > button { padding: 4px 10px; border: 1px solid var(--sc-border-mute); border-radius: 6px; color: var(--sc-text-primary); background: transparent; font: inherit; font-size: 12px; cursor: pointer; }
.tfx-chips > button:hover { border-color: var(--tfx-accent); }
.tfx-chips > button.is-active { border-color: var(--tfx-accent); color: var(--tfx-accent); background: color-mix(in srgb, var(--tfx-accent) 14%, transparent); }
.tfx-settings button:focus-visible { outline: 2px solid var(--tfx-accent); outline-offset: 1px; }
.tfx-presets { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 8px; }
.tfx-presets > button { display: grid; gap: 2px; padding: 9px 11px; border: 1px solid var(--sc-border-mute); border-radius: 8px; color: inherit; background: var(--sc-bg-elevated); font: inherit; text-align: left; cursor: pointer; }
.tfx-presets > button:hover { border-color: var(--tfx-accent); }
.tfx-presets strong { font-size: 13px; }
.tfx-presets small, .tfx-note { color: var(--sc-text-secondary); font-size: 12px; }
.tfx-note { margin: 0; line-height: 1.5; }
.tfx-note.is-warning { color: #d97706; }
.tfx-timeline { position: relative; display: flex; justify-content: space-between; height: 14px; overflow: hidden; border-radius: 4px; background: color-mix(in srgb, var(--tfx-accent) 14%, transparent); }
.tfx-timeline i { background: color-mix(in srgb, var(--tfx-accent) 55%, transparent); }
.tfx-timeline b { position: absolute; bottom: 0; height: 4px; background: var(--tfx-accent); }
.tfx-timeline__legend { display: flex; justify-content: space-between; margin-top: -4px; color: var(--sc-text-secondary); font-size: 11px; }
.tfx-inspector { border: 0; padding: 0; background: none; }
.tfx-inspector :deep(.scene-overlay-inspector__title) { display: none; }
.tfx-catalog { padding: 0; }
</style>
