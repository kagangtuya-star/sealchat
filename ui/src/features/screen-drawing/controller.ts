import { watch } from 'vue'
import { chatEvent, useChatStore } from '@/stores/chat'
import { useUserStore } from '@/stores/user'
import { useScreenDrawingStore } from './store'
import type { ScreenBoardEventPayload } from './types'

/**
 * Always-on part of the screen board: follows the current world, listens for
 * presentation changes and (re)opens the overlay when a presentation starts.
 * While idle it costs one summary request per world entry / reconnect.
 */
export function installScreenDrawingController(): () => void {
  const chat = useChatStore()
  const user = useUserStore()
  const store = useScreenDrawingStore()

  const stopWorld = watch(
    () => [user.info.id, chat.isObserver ? '' : chat.currentWorldId] as const,
    ([userId, worldId], previous) => {
      const eligible = userId && worldId ? String(worldId) : ''
      store.setWorld(eligible, !!previous && previous[0] !== userId)
    },
    { immediate: true },
  )

  const handleConnected = () => {
    void store.refreshSummary()
    store.sync?.retryNow()
  }
  const handleChanged = (event: { worldScreenBoard?: ScreenBoardEventPayload } | undefined) => {
    store.handleEvent(event?.worldScreenBoard)
  }

  chatEvent.on('connected', handleConnected)
  chatEvent.on('world-screen-board-changed', handleChanged)

  return () => {
    stopWorld()
    store.setWorld('')
    chatEvent.off('connected', handleConnected)
    chatEvent.off('world-screen-board-changed', handleChanged)
  }
}
