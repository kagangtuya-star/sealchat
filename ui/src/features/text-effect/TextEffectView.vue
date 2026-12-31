<script setup lang="ts">
import { computed, defineAsyncComponent, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useDocumentVisibility } from '@vueuse/core'
import { MEDIA_FX_VERSION } from '@/features/media-fx/media-fx'
import { vMediaFx } from '@/features/media-fx/media-fx-dom'
import { textEffectTemplates } from '@/features/text-effect-template'
import { markTextEffect } from '@/features/text-effect-template/dom'
import { preloadPlatformFontsFromDom } from '@/services/font/platformFontRegistry'
import type { StageObjectTransform } from '@/views/theater/shared/stage-types'
import { THEATER_EFFECT_DESIGN_HEIGHT, THEATER_EFFECT_DESIGN_WIDTH } from '@/views/theater/effects/theater-effect-types'
import { textEffectAssetWaitMs, type TextEffectConfig } from './text-effect-config'
import { mountTextEffectDoc, prepareTextEffectDom, type PreparedTextEffect } from './text-effect-document'
import { animateTextEffectPhase } from './text-effect-motion'
import { buildTextEffectTimeline, textEffectCharDuration, TEXT_EFFECT_APPEAR_MS, type TextEffectToken } from './text-effect-timing'
import '@/assets/performance-keyframes.css'
import './text-effect.css'

// The one renderer for text effects: editor canvas, screen preview and live playback.
// It fills its host and scales the shared 1920×1080 design stage into it. It never ends
// a playback; the runtime that owns the instance unmounts it.
const props = defineProps<{
  config: TextEffectConfig
  transform: StageObjectTransform
  resolveImage: (url: string, resourceId?: string) => string
  /** Omit for the finished, motionless composition. */
  playback?: { durationMs: number, expiresAt: number }
  reduced?: boolean
  /** World of the effect when it is not the world of this page. */
  worldId?: string
}>()
const emit = defineEmits<{ prepared: [tokens: TextEffectToken[], scale: number] }>()

const ParticleHost = defineAsyncComponent(() => import('@/features/scene-overlay/ParticleHost.vue'))
const visibility = useDocumentVisibility()
const hostRef = ref<HTMLElement>()
const boxRef = ref<HTMLElement>()
const fitRef = ref<HTMLElement>()
const rootRef = ref<HTMLElement>()
const docRef = ref<HTMLElement>()
const sweepRef = ref<HTMLElement>()
const enterRef = ref<HTMLElement>()
const exitRef = ref<HTMLElement>()
const stageScale = ref(0)
const ready = ref(false)
const moving = ref(false)
const lifetime = new AbortController()
let generation = 0
let prepared: PreparedTextEffect | undefined
let animations: Animation[] = []
let templates: Array<ReturnType<typeof textEffectTemplates.attach>> = []

const layout = computed(() => props.config.layout)
const style = computed(() => props.config.style)
const backdrop = computed(() => props.config.backdrop)
const image = computed(() => {
  const source = backdrop.value.image
  return source ? props.resolveImage(source.url, source.resourceId) : ''
})
const companion = computed(() => props.config.companion && [{ ...props.config.companion.effect, enabled: true }])
const showCompanion = (depth: 'back' | 'front', area: 'frame' | 'screen') => Boolean(ready.value && companion.value
  && visibility.value === 'visible' && props.config.companion?.depth === depth && props.config.companion.area === area)

const frameStyle = computed(() => {
  const t = props.transform
  return {
    left: `${t.x - t.width / 2}px`,
    top: `${t.y - t.height / 2}px`,
    width: `${t.width}px`,
    height: `${t.height}px`,
    transform: `rotate(${t.rotation}deg) scale(${t.scaleX}, ${t.scaleY})`,
  }
})
const docStyle = computed(() => {
  const { shadow, glow, neon, chroma, stroke, sweep } = style.value
  const shadows = [
    ...(chroma ? [`${-chroma}px 0 rgba(255, 0, 72, .75)`, `${chroma}px 0 rgba(0, 229, 255, .75)`] : []),
    ...(neon.size ? [`0 0 ${neon.size * 0.18}px #fff`, `0 0 ${neon.size * 0.6}px ${neon.color}`, `0 0 ${neon.size * 1.4}px ${neon.color}`, `0 0 ${neon.size * 2.6}px ${neon.color}`] : []),
    ...(glow.size ? [`0 0 ${glow.size * 0.4}px ${glow.color}`, `0 0 ${glow.size}px ${glow.color}`] : []),
    ...(shadow.x || shadow.y || shadow.blur ? [`${shadow.x}px ${shadow.y}px ${shadow.blur}px ${shadow.color}`] : []),
  ]
  const align = layout.value.align
  return {
    '--tfx-color': style.value.color,
    '--tfx-font-size': `${layout.value.fontSize}px`,
    '--tfx-line-height': String(layout.value.lineHeight),
    '--tfx-letter-spacing': `${layout.value.letterSpacing}em`,
    '--tfx-align': align,
    '--tfx-margin': align === 'center' ? 'auto' : align === 'right' ? 'auto 0' : '0 auto',
    '--tfx-shadow': shadows.join(', ') || '0 0 transparent',
    '--tfx-stroke': stroke.width ? `${stroke.width}px ${stroke.color}` : '0 transparent',
    '--tfx-sweep-color': sweep.color,
    '--tfx-sweep-strength': String(sweep.strength),
    '--tfx-sweep-duration': `${sweep.durationMs}ms`,
  }
})
const motionBinding = computed(() => ({
  spec: { version: MEDIA_FX_VERSION, motion: props.config.motion },
  filters: false,
  paused: !moving.value,
  reducedMotion: props.reduced === true,
}))

const resolveSource = (src: string) => props.resolveImage(src)

/** Largest uniform scale that keeps the whole document inside the box; text re-wraps while searching. */
const fit = () => {
  const box = boxRef.value
  const holder = fitRef.value
  const doc = docRef.value
  if (!box || !holder || !doc) return 1
  const padding = Math.min(layout.value.padding, box.clientWidth * 0.45, box.clientHeight * 0.45)
  const width = Math.max(1, box.clientWidth - padding * 2)
  const height = Math.max(1, box.clientHeight - padding * 2)
  const apply = (scale: number) => {
    holder.style.width = `${width / scale}px`
    const needed = Math.max(doc.offsetHeight, 1)
    return { needed, fits: needed * scale <= height + 0.5 && doc.scrollWidth <= width / scale + 1 }
  }
  let scale = layout.value.scale
  let result = apply(scale)
  if (layout.value.fit === 'shrink' && !result.fits) {
    let low = scale * 0.02
    let high = scale
    for (let step = 0; step < 12; step += 1) {
      const middle = (low + high) / 2
      if (apply(middle).fits) low = middle
      else high = middle
    }
    scale = low
    result = apply(scale)
  }
  holder.style.transform = `scale(${scale})`
  // Transforms do not affect layout, so the visual height is what vertical alignment sees.
  holder.style.marginBottom = `${result.needed * (scale - 1)}px`
  box.style.padding = `${padding}px`
  return scale
}

const settleAssets = async (root: HTMLElement, limit: number, extra: Array<Promise<void>> = []) => {
  let timer: ReturnType<typeof setTimeout> | undefined
  const work = Promise.allSettled([
    preloadPlatformFontsFromDom(root).then(() => document.fonts?.ready),
    ...Array.from(root.querySelectorAll('img'), (img) => img.decode()),
    ...extra,
  ])
  const late = await Promise.race([
    work.then(() => false),
    new Promise<boolean>((resolve) => { timer = setTimeout(() => resolve(true), limit) }),
  ])
  clearTimeout(timer)
  // Returning the promise itself would make the async function wait past the deadline.
  return { pending: late ? work : undefined }
}

const stopAnimations = () => {
  animations.forEach((animation) => animation.cancel())
  animations = []
}

const stopTemplates = () => {
  templates.forEach((template) => template.stop())
  templates = []
}
/** Styles apply to every composition, scripts only while a playback runs. */
const attachTemplates = (doc: HTMLElement) => {
  stopTemplates()
  if (!prepared || !rootRef.value) return
  const id = props.config.customTemplateId
  const duration = () => (props.playback ? props.playback.expiresAt - Date.now() : 0)
  templates = [
    ...(id ? [markTextEffect({ kind: 'stage', id }, rootRef.value, doc)] : []),
    ...prepared.inline,
  ].map((instance) => textEffectTemplates.attach({ ...instance, duration, worldId: props.worldId, still: true }))
}

const play = (root: HTMLElement) => {
  const playback = props.playback
  if (!playback || !prepared) return
  const { durationMs, expiresAt } = playback
  const elapsed = Math.max(0, Date.now() - (expiresAt - durationMs))
  const timeline = buildTextEffectTimeline(prepared.tokens, props.config.timing, durationMs)
  const { enter, exit } = props.config.timing
  const decor = Math.min(Math.max(timeline.enterMs, 260), durationMs * 0.25)
  const run = (el: Element | null | undefined, phase: 'enter' | 'exit', effect: typeof enter.effect | typeof exit.effect, duration: number, delay: number) => {
    const animation = el && animateTextEffectPhase(el as HTMLElement, phase, effect, duration, delay - elapsed, props.reduced)
    if (animation) animations.push(animation)
  }
  run(enterRef.value, 'enter', enter.effect, timeline.enterMs, 0)
  run(exitRef.value, 'exit', exit.effect, timeline.exitMs, timeline.exitAt)
  // Surroundings follow quietly; the text carries the expressive transition.
  hostRef.value?.querySelectorAll('[data-tfx-decor]').forEach((el) => {
    run(el, 'enter', 'fade', decor, 0)
    const fade = Math.max(timeline.exitMs, Math.min(200, durationMs * 0.1))
    run(el, 'exit', 'fade', fade, durationMs - fade)
  })
  if (!props.reduced) {
    const copies = new Map(Array.from(sweepRef.value?.querySelectorAll<HTMLElement>('[data-tfx-part]') ?? [], (el) => [el.dataset.tfxPart, el]))
    for (const [index, part] of prepared.parts.entries()) {
      const duration = part.mode === 'appear' ? TEXT_EFFECT_APPEAR_MS : textEffectCharDuration(part.mode, part.speed)
      for (const el of [part.el, copies.get(String(index))]) {
        if (!el) continue
        el.style.setProperty('--tfx-at', `${timeline.at[part.token] - elapsed}ms`)
        el.style.setProperty('--tfx-for', `${duration * timeline.rate}ms`)
        if (part.mode === 'appear') continue
        el.style.setProperty('--performance-enter-speed', String(part.speed))
        el.classList.add(`tfx-in-${part.mode}`)
      }
    }
    root.classList.add('is-playing')
    sweepRef.value?.classList.add('is-playing')
    rootRef.value?.classList.remove('sc-fx-still')
    templates.forEach((template) => template.play(true))
    moving.value = true
  }
}

const resetTemplateRoot = (doc: HTMLElement) => {
  stopTemplates()
  rootRef.value!.className = 'tfx-layer sc-fx-still'
  rootRef.value!.removeAttribute('style')
  doc.className = 'tfx-doc'
  doc.removeAttribute('style')
}

const render = async () => {
  const id = ++generation
  const root = docRef.value
  if (!root) return
  stopAnimations()
  moving.value = false
  root.classList.remove('is-playing')
  resetTemplateRoot(root)
  mountTextEffectDoc(root, props.config.doc, resolveSource)
  prepared = prepareTextEffectDom(root, props.config.customTemplateId)
  attachTemplates(root)
  const refresh = () => {
    const scale = fit()
    const sweep = sweepRef.value
    if (sweep && prepared) {
      prepared.parts.forEach((part, index) => { part.el.dataset.tfxPart = String(index) })
      const copy = Array.from(root.childNodes, (node) => node.cloneNode(true))
      if (props.config.customTemplateId) {
        const text = document.createElement('div')
        text.className = root.className.replace(/\btfx-doc\b/, '')
        text.append(...copy)
        sweep.replaceChildren(text)
      } else sweep.replaceChildren(...copy)
    }
    emit('prepared', prepared!.tokens, scale)
  }
  if (!props.playback) {
    refresh()
    ready.value = true
  }
  const { pending } = await settleAssets(root, props.playback ? textEffectAssetWaitMs(props.playback.durationMs) : 8000,
    templates.length ? [textEffectTemplates.ensure(props.worldId)] : [])
  if (id !== generation || lifetime.signal.aborted) return
  refresh()
  ready.value = true
  if (props.playback) {
    // Vue has to reveal the stage and mount decorations before their animations can start.
    await nextTick()
    if (id !== generation || lifetime.signal.aborted) return
    play(root)
  }
  // Refit without replacing the animated nodes or restarting playback.
  void pending?.then(() => {
    if (id === generation && !lifetime.signal.aborted && prepared) emit('prepared', prepared.tokens, fit())
  })
}

let observer: ResizeObserver | undefined
onMounted(() => {
  const host = hostRef.value!
  const measure = () => {
    stageScale.value = Math.min(host.clientWidth / THEATER_EFFECT_DESIGN_WIDTH, host.clientHeight / THEATER_EFFECT_DESIGN_HEIGHT)
  }
  observer = new ResizeObserver(measure)
  observer.observe(host)
  measure()
  void render()
})
onBeforeUnmount(() => {
  lifetime.abort()
  observer?.disconnect()
  stopAnimations()
  stopTemplates()
})

// Edits rebuild or refit the still composition. A running playback is immutable: the runtime
// hands out fresh clones on every change, which must never restart what is on screen.
watch(() => props.playback ? '' : JSON.stringify([props.config.customTemplateId, props.config.doc]), () => { void render() }, { flush: 'post' })
watch(() => props.playback ? '' : JSON.stringify([layout.value, props.transform.width, props.transform.height]), () => {
  if (prepared && !props.playback) emit('prepared', prepared.tokens, fit())
}, { flush: 'post' })
</script>

<template>
  <div ref="hostRef" class="tfx-view" :class="{ 'is-ready': ready }" aria-hidden="true">
    <div v-if="backdrop.dim" class="tfx-fill" data-tfx-decor :style="{ background: `rgba(0, 0, 0, ${backdrop.dim})` }" />
    <div v-if="backdrop.vignette" class="tfx-fill" data-tfx-decor
      :style="{ background: `radial-gradient(ellipse at center, transparent 38%, rgba(0, 0, 0, ${backdrop.vignette}) 105%)` }" />
    <div v-if="showCompanion('back', 'screen')" class="tfx-fill" data-tfx-decor><ParticleHost :preview="companion!" /></div>
    <template v-if="backdrop.letterbox">
      <div class="tfx-bar" data-tfx-decor :style="{ top: 0, height: `${backdrop.letterbox * 100}%` }" />
      <div class="tfx-bar" data-tfx-decor :style="{ bottom: 0, height: `${backdrop.letterbox * 100}%` }" />
    </template>
    <div class="tfx-stage" :style="{ transform: `translate(-50%, -50%) scale(${stageScale})` }">
      <div class="tfx-frame" :style="frameStyle">
        <!-- A custom template owns the classes and inline styles of this element. -->
        <div ref="rootRef" class="tfx-layer sc-fx-still">
          <div v-if="backdrop.surface !== 'none' || image" class="tfx-surface" :class="`is-${backdrop.surface}`" data-tfx-decor
            :style="{ '--tfx-surface': backdrop.color, '--tfx-surface-opacity': backdrop.opacity, borderRadius: `${backdrop.radius}px` }">
            <img v-if="image" class="tfx-surface__image" :src="image" alt="" draggable="false" :style="{ opacity: backdrop.imageOpacity }">
          </div>
          <div v-if="backdrop.ornament !== 'none'" class="tfx-ornament" :class="`is-${backdrop.ornament}`" data-tfx-decor
            :style="{ color: backdrop.accent, borderRadius: `${backdrop.radius}px` }"><i /><i /></div>
          <div v-if="showCompanion('back', 'frame')" class="tfx-fill" data-tfx-decor><ParticleHost :preview="companion!" /></div>
          <div ref="exitRef" class="tfx-layer">
            <div ref="enterRef" class="tfx-layer">
              <div v-media-fx="motionBinding" class="tfx-layer">
                <div ref="boxRef" class="tfx-box" :class="[`is-${layout.valign}`, { 'is-clip': layout.fit === 'clip' }]">
                  <div ref="fitRef" class="tfx-fit" :style="docStyle">
                    <div ref="docRef" class="tfx-doc" />
                    <div v-if="playback && !reduced && style.sweep.strength" ref="sweepRef" class="tfx-doc tfx-sweep" />
                  </div>
                </div>
              </div>
            </div>
          </div>
          <div v-if="showCompanion('front', 'frame')" class="tfx-fill" data-tfx-decor><ParticleHost :preview="companion!" /></div>
        </div>
      </div>
    </div>
    <div v-if="showCompanion('front', 'screen')" class="tfx-fill" data-tfx-decor><ParticleHost :preview="companion!" /></div>
  </div>
</template>

<style scoped>
.tfx-view { position: absolute; inset: 0; overflow: hidden; pointer-events: none; user-select: none; contain: strict; visibility: hidden; }
.tfx-view.is-ready { visibility: visible; }
.tfx-fill, .tfx-layer { position: absolute; inset: 0; }
.tfx-layer.sc-fx-root { position: absolute !important; inset: 0 !important; display: block !important; }
.tfx-bar { position: absolute; right: 0; left: 0; background: #000; }
.tfx-stage { position: absolute; top: 50%; left: 50%; width: 1920px; height: 1080px; }
.tfx-frame { position: absolute; }
.tfx-box { position: absolute; inset: 0; box-sizing: border-box; display: flex; flex-direction: column; justify-content: center; }
.tfx-box.is-top { justify-content: flex-start; }
.tfx-box.is-bottom { justify-content: flex-end; }
.tfx-box.is-clip { overflow: hidden; }
.tfx-fit { position: relative; flex: none; transform-origin: 0 0; }
.tfx-surface { position: absolute; inset: 0; overflow: hidden; }
.tfx-surface::before { position: absolute; inset: 0; opacity: var(--tfx-surface-opacity); content: ''; }
.tfx-surface.is-panel::before { background: var(--tfx-surface); }
.tfx-surface.is-gradient::before { background: radial-gradient(ellipse closest-side, var(--tfx-surface), transparent); }
.tfx-surface.is-banner::before { background: linear-gradient(90deg, transparent, var(--tfx-surface) 22% 78%, transparent); }
.tfx-surface__image { position: absolute; inset: 0; width: 100%; height: 100%; object-fit: cover; }
.tfx-ornament { position: absolute; inset: 0; box-sizing: border-box; }
.tfx-ornament.is-frame { border: 3px solid currentColor; box-shadow: inset 0 0 0 9px transparent, inset 0 0 0 10px currentColor; }
.tfx-ornament.is-lines i { position: absolute; right: 0; left: 0; top: 0; height: 2px; background: linear-gradient(90deg, transparent, currentColor 25% 75%, transparent); }
.tfx-ornament.is-lines i + i { top: auto; bottom: 0; }
.tfx-ornament.is-corners i { position: absolute; top: 0; left: 0; width: 64px; height: 64px; border: solid currentColor; border-width: 4px 0 0 4px; }
.tfx-ornament.is-corners i + i { inset: auto 0 0 auto; border-width: 0 4px 4px 0; }
</style>
