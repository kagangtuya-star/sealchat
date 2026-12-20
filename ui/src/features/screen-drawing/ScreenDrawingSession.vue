<script setup lang="ts">
import type { ScreenOverlayAppContext } from '@/features/screen-overlay/types'
import ScreenDrawingApp from './ScreenDrawingApp.vue'
import { useScreenDrawingStore } from './store'

defineProps<{ overlay: ScreenOverlayAppContext }>()
const store = useScreenDrawingStore()
</script>

<template>
  <ScreenDrawingApp :key="store.sessionKey" :overlay="overlay" />
</template>
