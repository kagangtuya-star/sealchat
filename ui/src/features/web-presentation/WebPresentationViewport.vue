<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  bleedBoxStyle, computeBleedGeometry, uniformBleedInsets, viewportFractions,
  type ResolvedWebPresentation,
} from './webPresentation'
import { createWebViewportHost, type WebViewportState } from './viewportHost'
import { passBleedPointerDown } from './bleedPointer'

/**
 * 网页渲染区：外层是逻辑窗口（Layout Bounds），内层按越界比例放大（Render Bounds），
 * 交互命中范围（Hit-test Bounds）始终收在逻辑窗口内。
 * 两层 DOM 常驻，未越界时用 display: contents 退出布局，切换外观不会重建插槽中的 iframe。
 */
const props = withDefaults(defineProps<{
  presentation: ResolvedWebPresentation
  /** 当前没有网页（空状态、加载失败提示）时按默认方式呈现，不穿透也不越界。 */
  disabled?: boolean
  /** 本页自己就在被承载的窗口里：越界由上层完成，只把上层的视口信息转交给网页。 */
  inherited?: WebViewportState | null
  /** 承载 SealChat 内部页面：内部页面会同步父级 color-scheme，不能另行指定。 */
  internal?: boolean
}>(), { disabled: false, inherited: null, internal: false })

const root = ref<HTMLElement | null>(null)
const size = ref({ width: 0, height: 0 })
const armed = ref(false)

const requestedBleed = computed(() => props.disabled || props.inherited ? 0 : props.presentation.bleedPercent)
const geometry = computed(() => computeBleedGeometry(size.value.width, size.value.height, requestedBleed.value))
const bleeding = computed(() => requestedBleed.value > 0)
const insets = computed(() => uniformBleedInsets(geometry.value.ratio))
const display = computed(() => !props.disabled && props.presentation.interaction === 'display')
const transparent = computed(() => !props.disabled && (props.inherited?.transparent || props.presentation.background === 'transparent'))
const guarded = computed(() => bleeding.value && !display.value)

const frameElement = () => root.value?.querySelector('iframe') ?? null
const viewportState = (): WebViewportState => ({
  insets: props.inherited?.insets ?? viewportFractions(insets.value),
  bleed: props.inherited?.bleed ?? geometry.value.ratio,
  transparent: transparent.value,
  interactive: !display.value && props.inherited?.interactive !== false,
})

let host: ReturnType<typeof createWebViewportHost> | null = null
let resizeObserver: ResizeObserver | null = null

// 只在越界时测量逻辑尺寸，用于渲染上限；根元素尺寸不受内层影响，不会形成测量回环。
const syncObserver = () => {
  resizeObserver?.disconnect()
  resizeObserver = null
  if (!bleeding.value || !root.value) return
  resizeObserver = new ResizeObserver(([entry]) => {
    const { width, height } = entry.contentRect
    if (width !== size.value.width || height !== size.value.height) size.value = { width, height }
  })
  resizeObserver.observe(root.value)
}

const arm = (event: PointerEvent) => {
  // 从别处按住拖过来时不接管，避免 iframe 吞掉宿主正在进行的拖拽。
  if (event.type !== 'pointerdown' && event.buttons !== 0) return
  armed.value = true
}
const disarm = () => { armed.value = false }
const leaveFrame = (event: PointerEvent) => {
  if (event.pointerType !== 'touch' && event.buttons === 0) disarm()
}
const pressOutside = (event: PointerEvent) => {
  disarm()
  if (root.value) passBleedPointerDown(root.value, event)
}
const handleDocumentPointerDown = (event: PointerEvent) => {
  if (armed.value && event.target instanceof Node && !root.value?.contains(event.target)) disarm()
}
// inert 已阻止用户聚焦；页面脚本若仍抢到焦点，立即交还给宿主。
const handleWindowBlur = () => {
  if (!display.value) return
  const active = document.activeElement
  if (active instanceof HTMLIFrameElement && root.value?.contains(active)) active.blur()
}

watch(viewportState, () => host?.update(), { flush: 'post' })
watch(bleeding, syncObserver, { flush: 'post' })
watch(guarded, disarm)
watch(display, (value) => { if (value) handleWindowBlur() }, { flush: 'post' })

onMounted(() => {
  host = createWebViewportHost({ getFrame: frameElement, getState: viewportState })
  syncObserver()
  document.addEventListener('pointerdown', handleDocumentPointerDown, true)
  window.addEventListener('blur', handleWindowBlur)
})
onBeforeUnmount(() => {
  host?.stop()
  host = null
  resizeObserver?.disconnect()
  document.removeEventListener('pointerdown', handleDocumentPointerDown, true)
  window.removeEventListener('blur', handleWindowBlur)
})
</script>

<template>
  <div
    ref="root"
    class="web-presentation-viewport"
    :class="{ 'is-bleeding': bleeding, 'is-display': display, 'is-guarded': guarded && !armed, 'is-transparent': transparent && !internal }"
  >
    <div class="web-presentation-viewport__render" :style="bleeding ? bleedBoxStyle(insets) : undefined" :inert="display || undefined">
      <slot />
      <!-- 以实际渲染区为准，避免把标准浮窗标题栏和边框计入越界尺寸。 -->
      <div v-if="geometry.ratio > 0" class="web-presentation-viewport__outline" aria-hidden="true">
        <span>越界范围 {{ Math.round(geometry.ratio * 1000) / 10 }}%{{ geometry.limited ? '（已限制）' : '' }}</span>
      </div>
    </div>
    <!-- 越界且可交互：指针进入逻辑窗口才启用网页，进入越界区立即放行，不留隐形拦截区。 -->
    <template v-if="guarded">
      <div v-if="!armed" class="web-presentation-viewport__catcher" @pointerenter="arm" @pointermove="arm" @pointerdown="arm" />
      <template v-else>
        <div
          v-for="side in (['left', 'right', 'top', 'bottom'] as const)"
          :key="side"
          class="web-presentation-viewport__ring"
          :class="`is-${side}`"
          :style="{ '--sc-bleed-size': `${geometry.ratio * 100}%` }"
          @pointerenter="leaveFrame"
          @pointerdown="pressOutside"
        />
      </template>
    </template>
  </div>
</template>

<style scoped>
.web-presentation-viewport,
.web-presentation-viewport__render { display: contents; }
.web-presentation-viewport.is-bleeding { position: absolute; inset: 0; display: block; pointer-events: none; }
.is-bleeding > .web-presentation-viewport__render { position: absolute; display: block; pointer-events: auto; }
.web-presentation-viewport__outline { display: var(--sc-web-edit-outline, none); position: absolute; inset: 0; z-index: 6; box-sizing: border-box; border: 1px dashed #f59e0b; pointer-events: none; }
.web-presentation-viewport__outline span { position: absolute; right: 0; bottom: 0; padding: 1px 6px; color: #1f1300; background: #f59e0b; font-size: 11px; line-height: 16px; white-space: nowrap; }
.is-display > .web-presentation-viewport__render,
.is-display > .web-presentation-viewport__render :deep(iframe),
.is-guarded > .web-presentation-viewport__render,
.is-guarded > .web-presentation-viewport__render :deep(iframe) { pointer-events: none; }
/* iframe 与页面的 color-scheme 不一致时浏览器会补一层不透明底色。 */
.is-transparent :deep(iframe) { color-scheme: normal; }
.web-presentation-viewport__catcher { position: absolute; inset: 0; pointer-events: auto; }
.web-presentation-viewport__ring { position: absolute; pointer-events: auto; }
.web-presentation-viewport__ring.is-left { top: 0; bottom: 0; right: 100%; width: var(--sc-bleed-size); }
.web-presentation-viewport__ring.is-right { top: 0; bottom: 0; left: 100%; width: var(--sc-bleed-size); }
.web-presentation-viewport__ring.is-top { bottom: 100%; left: calc(-1 * var(--sc-bleed-size)); right: calc(-1 * var(--sc-bleed-size)); height: var(--sc-bleed-size); }
.web-presentation-viewport__ring.is-bottom { top: 100%; left: calc(-1 * var(--sc-bleed-size)); right: calc(-1 * var(--sc-bleed-size)); height: var(--sc-bleed-size); }
</style>
