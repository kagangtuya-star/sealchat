import { onBeforeUnmount, shallowRef, watch, type Ref } from 'vue'
import { useAudioStudioStore } from '@/stores/audioStudio'

// 只在视图挂载且有活动声部时读取播放位置（约 10 fps），不写回 store，
// 避免为进度条在全局进度定时器里增加叠加层逻辑。

const FRAME_MS = 100

export function useLayerProgress(activeKeys: Ref<string[]>) {
  const audio = useAudioStudioStore()
  const progress = shallowRef<Record<string, number>>({})
  let frame: number | undefined
  let last = 0

  const sample = () => {
    const next: Record<string, number> = {}
    for (const key of activeKeys.value) {
      const track = audio.layers[key]
      const duration = track?.howl?.duration?.() || track?.duration || 0
      if (!track || duration <= 0) continue
      const position = audio.getTrackPosition(key)
      next[key] = Math.max(0, Math.min(1, (track.loopEnabled ? position % duration : position) / duration))
    }
    progress.value = next
  }

  const loop = (now: number) => {
    frame = undefined
    if (!activeKeys.value.length) {
      progress.value = {}
      return
    }
    if (now - last >= FRAME_MS) {
      last = now
      sample()
    }
    schedule()
  }

  function schedule() {
    if (frame !== undefined || typeof window === 'undefined') return
    if (typeof window.requestAnimationFrame === 'function') frame = window.requestAnimationFrame(loop)
    else frame = window.setTimeout(() => loop(Date.now()), FRAME_MS) as unknown as number
  }

  function cancel() {
    if (frame === undefined || typeof window === 'undefined') return
    if (typeof window.cancelAnimationFrame === 'function') window.cancelAnimationFrame(frame)
    window.clearTimeout(frame)
    frame = undefined
  }

  watch(() => activeKeys.value.length, (count) => {
    if (count) schedule()
    else {
      cancel()
      progress.value = {}
    }
  }, { immediate: true })

  onBeforeUnmount(cancel)
  return progress
}
