<script setup lang="ts">
import { computed, defineAsyncComponent, markRaw, nextTick, onBeforeUnmount, onMounted, ref, watch, type Component } from 'vue'
import { useChatStore } from '@/stores/chat'
import { useUserStore } from '@/stores/user'
import { getScreenOverlayApp, listScreenOverlayApps } from './registry'
import { readTrayPosition, saveTrayPosition, useScreenOverlayStore } from './store'
import { useFloatingPanel } from './useFloatingPanel'
import type { ScreenOverlayAppContext, ScreenOverlayInstance } from './types'
import './apps'

/**
 * Hosts every screen overlay app in one transparent, viewport-sized layer.
 * The layer is promoted to the browser top layer (popover="manual"), so page
 * scrolling, clipping and stacking contexts never affect it. Nothing renders
 * and no global listener is attached while no overlay app is open.
 */
const overlay = useScreenOverlayStore()
const chat = useChatStore()
const user = useUserStore()
const rootRef = ref<HTMLElement | null>(null)
const popoverSupported = typeof HTMLElement !== 'undefined' && 'showPopover' in HTMLElement.prototype

const components = new Map<string, Component>()
const contexts = new Map<string, ScreenOverlayAppContext>()

const componentFor = (appId: string): Component | null => {
  const definition = getScreenOverlayApp(appId)
  if (!definition) return null
  let component = components.get(appId)
  if (!component) {
    component = markRaw(defineAsyncComponent(async () => {
      const loaded = await definition.load()
      return ('default' in loaded ? loaded.default : loaded) as Component
    }))
    components.set(appId, component)
  }
  return component
}

const contextFor = (appId: string): ScreenOverlayAppContext => {
  let context = contexts.get(appId)
  if (!context) {
    context = markRaw({
      appId,
      get state() {
        return overlay.instances[appId] as ScreenOverlayInstance
      },
      portalTarget: () => rootRef.value || undefined,
      setInput: mode => overlay.setInput(appId, mode),
      setVisible: visible => overlay.setVisible(appId, visible),
      setOpacity: opacity => overlay.setOpacity(appId, opacity),
      close: reason => overlay.close(appId, reason || 'app'),
      onBeforeClose: handler => overlay.onBeforeClose(appId, handler),
      onInterrupt: handler => overlay.onInterrupt(appId, handler),
    } satisfies ScreenOverlayAppContext)
    contexts.set(appId, context)
  }
  return context
}

const layers = computed(() => overlay.list
  .map(item => ({ item, definition: getScreenOverlayApp(item.appId) }))
  .filter(entry => !!entry.definition)
  .sort((a, b) => a.definition!.layer - b.definition!.layer || a.item.openedAt - b.item.openedAt))

const hiddenLayers = computed(() => layers.value.filter(entry => !entry.item.visible && overlay.isOpen(entry.item.appId)))
const { element: tray, position: trayPosition, drag, dragged } = useFloatingPanel(readTrayPosition(), saveTrayPosition)

const layerStyle = (item: ScreenOverlayInstance, layer: number) => ({
  zIndex: String(layer),
  '--sc-screen-overlay-content-opacity': String(item.opacity),
})

// ---- top layer ------------------------------------------------------------
const promote = () => {
  const root = rootRef.value
  if (!root || !popoverSupported || !root.isConnected) return
  try {
    if (root.matches(':popover-open')) root.hidePopover()
    root.showPopover()
  } catch (error) {
    console.warn('screen overlay could not enter the top layer', error)
  }
}

watch(() => overlay.hasInstances, async (open) => {
  if (!open) return
  await nextTick()
  promote()
}, { flush: 'post', immediate: true })

// ---- global listeners (only while an overlay is open) ----------------------
const handleKeydown = (event: KeyboardEvent) => {
  if (event.key !== 'Escape' || event.defaultPrevented || event.isComposing) return
  const owner = overlay.inputOwner
  if (!owner) return
  overlay.releaseInput(owner)
  event.preventDefault()
}
const handleBlur = () => overlay.interrupt('blur')
const handleVisibility = () => {
  if (document.visibilityState === 'hidden') overlay.interrupt('hidden')
}
const handlePageHide = () => overlay.interrupt('pagehide')
// A fullscreen element enters the top layer above us; re-promote to stay on top.
const handleFullscreen = () => promote()

let listening = false
const setListening = (next: boolean) => {
  if (next === listening) return
  listening = next
  if (next) {
    window.addEventListener('keydown', handleKeydown)
    window.addEventListener('blur', handleBlur)
    window.addEventListener('pagehide', handlePageHide)
    document.addEventListener('visibilitychange', handleVisibility)
    document.addEventListener('fullscreenchange', handleFullscreen)
  } else {
    window.removeEventListener('keydown', handleKeydown)
    window.removeEventListener('blur', handleBlur)
    window.removeEventListener('pagehide', handlePageHide)
    document.removeEventListener('visibilitychange', handleVisibility)
    document.removeEventListener('fullscreenchange', handleFullscreen)
  }
}
watch(() => overlay.hasInstances, setListening, { immediate: true })

// Release keyboard focus back to the page when input is released.
watch(() => overlay.inputOwner, (owner, previous) => {
  if (owner || !previous) return
  const active = document.activeElement as HTMLElement | null
  if (active && rootRef.value?.contains(active)) active.blur()
})

// ---- lifecycle ------------------------------------------------------------
watch(() => chat.currentWorldId, (next, previous) => {
  if (next === previous) return
  void overlay.closeWhere(appId => getScreenOverlayApp(appId)?.closeOnWorldChange !== false, 'world-change')
})

watch(() => user.info.id, (next, previous) => {
  if (previous && next !== previous) void overlay.closeWhere(() => true, 'logout')
})

let disposers: Array<() => void> = []
onMounted(() => {
  disposers = listScreenOverlayApps().flatMap(definition => {
    if (!definition.install) return []
    try {
      return [definition.install()]
    } catch (error) {
      console.warn(`screen overlay app ${definition.id} failed to install`, error)
      return []
    }
  })
})

onBeforeUnmount(() => {
  setListening(false)
  void overlay.closeWhere(() => true, 'unmount')
  for (const dispose of disposers) dispose()
  disposers = []
})
</script>

<template>
  <div
    v-if="overlay.hasInstances"
    ref="rootRef"
    class="sc-screen-overlay"
    :class="{ 'sc-screen-overlay--fallback': !popoverSupported }"
    data-sc-ui="screen-overlay"
    :data-sc-screen-overlay-input="overlay.inputOwner ? 'interactive' : 'passthrough'"
    :popover="popoverSupported ? 'manual' : undefined"
  >
    <div
      v-for="{ item, definition } in layers"
      v-show="item.visible"
      :key="item.appId"
      class="sc-screen-overlay__layer"
      data-sc-ui="screen-overlay-layer"
      :data-sc-screen-overlay-app="item.appId"
      :data-sc-screen-overlay-input="item.input"
      :style="layerStyle(item, definition!.layer)"
    >
      <component :is="componentFor(item.appId)" :overlay="contextFor(item.appId)" />
    </div>
    <div
      v-if="hiddenLayers.length"
      ref="tray"
      :style="trayPosition && { left: '0', top: '0', transform: `translate3d(${trayPosition.x}px, ${trayPosition.y}px, 0)` }"
      @pointerdown="drag"
      class="sc-screen-overlay__tray sc-overlay"
      data-sc-ui="screen-overlay-tray"
      data-overlay-hit
    >
      <button
        v-for="{ item, definition } in hiddenLayers"
        :key="item.appId"
        type="button"
        class="sc-screen-overlay__restore"
        :data-sc-screen-overlay-app="item.appId"
        title="单击显示，拖动调整位置"
        @click="($event.detail === 0 || !dragged) && overlay.setVisible(item.appId, true)"
      >
        <span class="sc-screen-overlay__restore-dot" aria-hidden="true" />
        显示{{ definition!.title }}
      </button>
    </div>
  </div>
</template>

<style scoped>
.sc-screen-overlay {
  position: fixed;
  inset: 0;
  width: 100vw;
  height: 100vh;
  height: 100dvh;
  max-width: none;
  max-height: none;
  margin: 0;
  padding: 0;
  border: 0;
  overflow: hidden;
  background: transparent;
  color: var(--sc-text-primary);
  font-family: var(--sc-font-family, inherit);
  pointer-events: none;
}

/* Browsers without the Popover API keep the layer in normal stacking order. */
.sc-screen-overlay--fallback {
  z-index: var(--sc-screen-overlay-z-index, 3000);
}

.sc-screen-overlay::backdrop {
  background: transparent;
}

.sc-screen-overlay__layer {
  position: absolute;
  inset: 0;
  pointer-events: none;
}

.sc-screen-overlay__layer[data-sc-screen-overlay-input='interactive'] {
  pointer-events: auto;
}

.sc-screen-overlay :deep([data-overlay-hit]) {
  pointer-events: auto;
}

.sc-screen-overlay :deep([data-overlay-content]) {
  opacity: var(--sc-screen-overlay-content-opacity, 1);
}

.sc-screen-overlay__tray {
  position: absolute;
  touch-action: none;
  user-select: none;
  width: max-content;
  max-width: calc(100vw - 16px);
  box-sizing: border-box;
  top: calc(env(safe-area-inset-top, 0px) + 8px);
  left: 50%;
  transform: translateX(-50%);
  display: flex;
  gap: 6px;
  padding: 4px;
  border: 1px solid var(--sc-border-mute);
  border-radius: 999px;
  box-shadow: 0 6px 18px rgba(15, 23, 42, 0.16);
  /* Above every app layer (app layers use their small `layer` numbers). */
  z-index: 1000;
}

:root[data-sc-glass-background='true'] .sc-screen-overlay__tray {
  background: var(--sc-glass-elevated, var(--sc-bg-elevated));
  backdrop-filter: blur(var(--sc-glass-effective-blur, 12px));
}

.sc-screen-overlay__restore {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-height: 28px;
  padding: 0 12px;
  border: 0;
  border-radius: 999px;
  background: transparent;
  color: var(--sc-text-primary);
  font-size: 12px;
  cursor: pointer;
}

.sc-screen-overlay__restore:active { cursor: grabbing; }

.sc-screen-overlay__restore:hover,
.sc-screen-overlay__restore:focus-visible {
  background: var(--sc-bg-hover, rgba(127, 127, 127, 0.12));
  outline: none;
}

.sc-screen-overlay__restore-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: var(--primary-color, #3388de);
}
</style>
