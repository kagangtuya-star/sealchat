import { onBeforeUnmount, ref, watch } from 'vue'

type Position = { x: number; y: number }

export function useFloatingPanel(initial?: Position, persist?: (point?: Position) => void) {
  const element = ref<HTMLElement>()
  const position = ref(initial)
  const dragged = ref(false)
  let end: (() => void) | undefined
  function clamp(x: number, y: number) {
    if (!element.value) return
    const maxX = window.innerWidth - element.value.offsetWidth - 8
    const maxY = window.innerHeight - element.value.offsetHeight - 8
    const nextX = Math.max(8, Math.min(x, maxX))
    const nextY = Math.max(8, Math.min(y, maxY))
    if (position.value?.x !== nextX || position.value.y !== nextY) position.value = { x: nextX, y: nextY }
  }
  function resize() {
    const p = position.value
    if (p && Number.isFinite(p.x) && Number.isFinite(p.y)) clamp(p.x, p.y)
    else position.value = undefined
  }
  watch(element, (node, _, cleanup) => {
    if (!node) return
    const observer = new ResizeObserver(resize)
    observer.observe(node)
    window.addEventListener('resize', resize)
    cleanup(() => {
      end?.()
      observer.disconnect()
      window.removeEventListener('resize', resize)
    })
  })
  function reset() {
    position.value = undefined
    persist?.()
  }
  function drag(event: PointerEvent) {
    if (!element.value || event.button !== 0 || !event.isPrimary) return
    end?.()
    event.preventDefault()
    event.stopPropagation()
    // Keep hover and move events off the canvas and the page underneath.
    const handle = (event.target as Element).closest('button') ?? event.currentTarget as HTMLElement
    handle.setPointerCapture(event.pointerId)
    dragged.value = false
    const rect = element.value.getBoundingClientRect()
    let frame = 0
    let x = rect.left
    let y = rect.top
    const paint = () => {
      frame = 0
      clamp(x, y)
    }
    const move = (e: PointerEvent) => {
      if (e.pointerId !== event.pointerId) return
      if (!dragged.value && Math.hypot(e.clientX - event.clientX, e.clientY - event.clientY) < 4) return
      dragged.value = true
      x = rect.left + e.clientX - event.clientX
      y = rect.top + e.clientY - event.clientY
      if (!frame) frame = requestAnimationFrame(paint)
    }
    const stop = (e?: Event) => {
      if (e instanceof PointerEvent && e.pointerId !== event.pointerId) return
      if (frame) {
        cancelAnimationFrame(frame)
        paint()
      }
      handle.removeEventListener('lostpointercapture', stop)
      if (handle.hasPointerCapture(event.pointerId)) handle.releasePointerCapture(event.pointerId)
      window.removeEventListener('pointermove', move)
      window.removeEventListener('pointerup', stop)
      window.removeEventListener('pointercancel', stop)
      window.removeEventListener('blur', stop)
      end = undefined
      if (dragged.value) persist?.(position.value)
    }
    end = stop
    handle.addEventListener('lostpointercapture', stop)
    window.addEventListener('pointermove', move)
    window.addEventListener('pointerup', stop)
    window.addEventListener('pointercancel', stop)
    window.addEventListener('blur', stop)
  }
  onBeforeUnmount(() => end?.())
  return { element, position, drag, dragged, reset }
}
