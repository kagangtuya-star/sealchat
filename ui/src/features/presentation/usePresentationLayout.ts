import { computed, onBeforeUnmount, onMounted, ref, watchEffect } from 'vue'
import { foregroundWorld, worldGlassState } from '@/composables/useWorldGlassBackground'
import { particlePreview, particleWorld } from '@/features/scene-overlay/particles'
import { hiddenTextEffects } from '@/features/text-effect/text-effect-layer'
import { channelScene, worldScene } from './scene'
import { layers, type Layer } from './composition'

// Only same-origin chat frames explicitly marked by their host participate.
// Private layer contents never cross the frame boundary.
export function usePresentationLayout(world: string) {
  const frame = window.frameElement as HTMLIFrameElement | null
  const shared = ref(false)
  const sharedEffects = ref<string[]>([])
  const hideParticles = ref(false)
  const hideForeground = ref(false)
  const parentLocal = ref<string[]>([])
  const local = computed(() => layers.filter(key => {
    if (key === 'particles' && particlePreview.value) return true
    if (channelScene.value?.layers[key]) return true
    if (worldScene.value?.layers[key]) return false
    const state = key === 'background' ? worldGlassState.value : key === 'foreground' ?
      foregroundWorld.worldGlassState.value : key === 'particles' ? particleWorld.value : null
    return state?.source === 'channel' || state?.source === 'off'
  }))
  // Floating windows have an opaque surface above the chat, unlike tiled panes.
  const floating = frame?.classList.contains('inline-chat-split__iframe')
  const owns = (key: Layer) => !shared.value || floating || local.value.includes(key) || parentLocal.value.includes(key)
  // A tiled pane sits below the parent's particles and foreground, so the parent draws its text above them.
  const forwardsText = computed(() => shared.value && !floating)
  const root = document.documentElement
  if (frame?.hasAttribute('data-presentation-world')) {
    const sync = () => {
      shared.value = frame.dataset.presentationWorld === world
      hideParticles.value = frame.hasAttribute('data-hide-particles')
      hideForeground.value = frame.hasAttribute('data-hide-foreground')
      hiddenTextEffects.value = frame.hasAttribute('data-hide-text')
      try {
        const ids: unknown = JSON.parse(frame.dataset.presentationEffects || '[]')
        sharedEffects.value = shared.value && Array.isArray(ids) ? ids.filter(id => typeof id === 'string') : []
      } catch { sharedEffects.value = [] }
      parentLocal.value = (frame.ownerDocument.documentElement.dataset.presentationLocal || '').split(' ')
    }
    const observer = new MutationObserver(sync)
    observer.observe(frame, { attributes: true, attributeFilter: [
      'data-presentation-world', 'data-presentation-effects', 'data-hide-particles', 'data-hide-foreground', 'data-hide-text',
    ] })
    observer.observe(frame.ownerDocument.documentElement, { attributes: true, attributeFilter: ['data-presentation-local'] })
    sync()
    watchEffect(() => {
      frame.dataset.presentationLayers = [...layers.filter(owns), 'text-channel', ...(shared.value ? [] : ['text-world'])].join(' ')
      root.toggleAttribute('data-inherit-background', !owns('background'))
    })
    onBeforeUnmount(() => {
      observer.disconnect()
      delete frame.dataset.presentationLayers
      root.removeAttribute('data-inherit-background')
    })
  } else if (window === window.parent) {
    watchEffect(() => { root.dataset.presentationLocal = local.value.join(' ') })
    let pending = 0
    const update = () => {
      pending = 0
      const frames = Array.from(document.querySelectorAll<HTMLIFrameElement>('iframe[data-presentation-world]'))
      const viewport = `M0 0H${innerWidth}V${innerHeight}H0Z`
      const regions = frames.map(el => ({ rect: el.getBoundingClientRect(), keys: el.dataset.presentationLayers?.split(' ') }))
      for (const key of [...layers, 'text-channel', 'text-world']) {
        const holes = regions.filter(({ keys }) => keys?.includes(key)).map(({ rect: r }) =>
          `M${r.left} ${r.top}H${r.right}V${r.bottom}H${r.left}Z`).join('')
        root.style.setProperty(`--presentation-${key}-clip`, holes ? `path(evenodd, "${viewport}${holes}")` : 'none')
      }
    }
    const schedule = () => { if (!pending) pending = requestAnimationFrame(update) }
    const resize = new ResizeObserver(schedule)
    const observer = new MutationObserver(schedule)
    const track = () => {
      resize.disconnect()
      observer.disconnect()
      document.querySelectorAll('iframe[data-presentation-world]').forEach(el => {
        resize.observe(el)
        observer.observe(el, { attributes: true, attributeFilter: ['data-presentation-layers'] })
        const container = el.closest('.inline-chat-split')
        if (container) observer.observe(container, { attributes: true, attributeFilter: ['style', 'class'] })
      })
      schedule()
    }
    onMounted(() => {
      window.addEventListener('resize', schedule)
      window.addEventListener('presentation-frames', track)
      track()
    })
    onBeforeUnmount(() => {
      window.removeEventListener('resize', schedule)
      window.removeEventListener('presentation-frames', track)
      observer.disconnect()
      resize.disconnect()
      cancelAnimationFrame(pending)
      delete root.dataset.presentationLocal
      for (const key of [...layers, 'text-channel', 'text-world']) root.style.removeProperty(`--presentation-${key}-clip`)
    })
  }
  return { shared, owns, sharedEffects, hideParticles, hideForeground, forwardsText }
}
