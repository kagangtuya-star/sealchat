import { computed, ref } from 'vue'
import { useEventListener } from '@vueuse/core'
import type { ResolvedWebPresentation } from './webPresentation'

interface FloatingPresentation {
  id: string
  title: string
  look: ResolvedWebPresentation
  rect: { x: number; y: number; width: number; height: number; zIndex: number }
}

const BAR_HEIGHT = 32

/** 宿主只提供可见且未最小化的窗口，以及相对视口的坐标原点。 */
export const useFloatingPresentation = (
  visibleWindows: () => FloatingPresentation[],
  origin?: () => { left: number; top: number } | undefined,
) => {
  const windows = computed(visibleWindows)
  const hoverWindowId = ref<string | null>(null)
  const touchWindowId = ref<string | null>(null)
  const menuWindowId = ref<string | null>(null)
  const isBarOpen = (id: string) => hoverWindowId.value === id || touchWindowId.value === id || menuWindowId.value === id
  const resetBar = () => {
    hoverWindowId.value = touchWindowId.value = menuWindowId.value = null
  }
  const unframedWindows = computed(() => windows.value.flatMap(({ id, title, look }) => {
    const detail = [look.chrome === 'frameless' ? '无框' : '', look.interaction === 'display' ? '仅展示' : ''].filter(Boolean).join(' · ')
    return detail ? [{ id, title, detail }] : []
  }))
  const passive = computed(() => windows.value.filter(({ look }) => look.chrome === 'minimal' && look.interaction === 'display'))

  // 仅展示窗口本身不接收指针。只在存在这类操作栏时才测量宿主。
  useEventListener(window, 'pointermove', (event: PointerEvent) => {
    if (event.pointerType === 'touch' || !passive.value.length) {
      hoverWindowId.value = null
      return
    }
    const offset = origin?.()
    const x = event.clientX - (offset?.left ?? 0)
    const y = event.clientY - (offset?.top ?? 0)
    let top: FloatingPresentation | undefined
    for (const item of passive.value) {
      const rect = item.rect
      if (x < rect.x || x > rect.x + rect.width || y < rect.y - BAR_HEIGHT || y > rect.y + rect.height) continue
      if (!top || rect.zIndex >= top.rect.zIndex) top = item
    }
    hoverWindowId.value = top?.id ?? null
  }, { passive: true })
  useEventListener(window, 'pointerdown', (event: PointerEvent) => {
    if (touchWindowId.value && !(event.target instanceof Element && event.target.closest('.is-bar-open, .n-dropdown-menu'))) {
      touchWindowId.value = null
    }
  }, { capture: true })

  return { touchWindowId, menuWindowId, isBarOpen, resetBar, unframedWindows }
}
