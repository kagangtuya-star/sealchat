<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useElementSize } from '@vueuse/core'
import type { Snapshot } from '@quickdrawjs/core'
import '@quickdrawjs/core/quickdraw.css'
import { QuickdrawAdapter } from '@/components/quickdraw/quickdraw-adapter'
import { SCREEN_DRAWING_PALETTE } from '@/features/screen-drawing/palette'
import { screenImages } from '@/features/screen-drawing/screenImages'
import { screenSurface } from '@/features/screen-drawing/screenFrame'
import type { ScreenBoardDocument } from '@/features/screen-drawing/types'
import type { Viewer } from './world-presentation-api'

const props = defineProps<{ worldId: string; board: string; document: ScreenBoardDocument; viewer?: Viewer
  loadImage?: (id: string, signal: AbortSignal) => Promise<Blob>
}>()
const root = ref<HTMLElement>()
const canvas = ref<HTMLElement>()
const { width, height } = useElementSize(root)
const fit = computed(() => screenSurface(props.document.frame, width.value, height.value))
let adapter: QuickdrawAdapter | undefined
const error = ref('')
const images = screenImages(props.worldId, props.board, () => adapter?.editor.requestRender(), msg => { error.value = msg }, props.viewer, props.loadImage)
onMounted(() => {
  if (!canvas.value) return
  adapter = new QuickdrawAdapter(canvas.value, {
    transparent: true, scaledSurface: true, grid: 'none', palette: SCREEN_DRAWING_PALETTE, resolveImage: images.resolve,
  })
  adapter.editor.setReadonly(true)
  if (props.document.quickdraw) adapter.loadSnapshot(props.document.quickdraw.snapshot as unknown as Snapshot)
  adapter.editor.setCamera(fit.value.camera)
})
watch(fit, value => adapter?.editor.setCamera(value.camera), { flush: 'post' })
onBeforeUnmount(() => { images.dispose(); adapter?.destroy() })
</script>

<template>
  <div ref="root" class="wp-board" inert aria-hidden="true">
    <div ref="canvas" class="wp-board-canvas" :style="fit.style" />
    <small v-if="error">{{ error }}</small>
  </div>
</template>

<style scoped>
.wp-board { position: absolute; inset: 0; overflow: hidden; pointer-events: none; }
.wp-board .wp-board-canvas { position: absolute; top: 0; left: 0; background: transparent; pointer-events: none; }
@media (prefers-reduced-motion: no-preference) { .wp-board { animation-name: enter; } }
@keyframes enter { from { opacity: 0; } }
</style>
