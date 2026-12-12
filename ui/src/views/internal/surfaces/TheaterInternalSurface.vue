<script setup lang="ts">
import { computed, onMounted } from 'vue'
import { useRoute } from 'vue-router'
import TheaterView from '@/views/theater/host/TheaterView.vue'
import { theaterSurfaceOptions } from '@/utils/internalSurfaceLink'

const props = defineProps<{
  resourceId: string
  worldId: string
  channelId: string
}>()
const emit = defineEmits<{
  ready: []
  unavailable: [message: string]
  error: [message: string]
}>()
const route = useRoute()
const mode = computed(() => theaterSurfaceOptions({
  transparent: route.query.transparent === '1',
  full: route.query.full === '1',
  dialogueOnly: route.query.dialogueOnly === '1',
}))
const validResource = computed(() => props.resourceId === props.worldId)
const context = computed(() => ({ worldId: props.worldId, channelId: props.channelId }))

onMounted(() => {
  if (!validResource.value) emit('unavailable', '小剧场资源与世界不匹配')
})
</script>

<template>
  <TheaterView
    v-if="validResource"
    :key="mode.dialogueOnly ? 'dialogue' : mode.full ? 'full' : 'presentation'"
    :surface-context="context"
    :transparent-background="mode.transparent"
    :full-mode="mode.full"
    :dialogue-only="mode.dialogueOnly"
    @ready="emit('ready')"
    @error="emit('error', $event)"
  />
</template>
