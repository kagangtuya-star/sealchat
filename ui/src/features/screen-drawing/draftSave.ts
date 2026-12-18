import type { ScreenBoardDocument, ScreenDraft } from './types'
import { describeScreenBoardError, writeDraft } from './api'
import type { ScreenBoardSyncStatus } from './screenBoardSync'

export function draftSave(world: string, draft: ScreenDraft, snapshot: () => ScreenBoardDocument,
  status: (state: ScreenBoardSyncStatus, message?: string) => void,
  authorized: () => boolean) {
  let dirty = false
  let saving: Promise<boolean> | undefined
  let idle: ReturnType<typeof setTimeout> | undefined
  let deadline: ReturnType<typeof setTimeout> | undefined
  function cancel() {
    clearTimeout(idle)
    clearTimeout(deadline)
    deadline = idle = undefined
  }
  async function flush(): Promise<boolean> {
    cancel()
    if (!authorized()) return false
    if (saving) return await saving && flush()
    if (!dirty) return true
    dirty = false
    status('saving')
    saving = writeDraft(world, { ...draft, document: snapshot() }).then(saved => {
      if (!authorized()) return false
      Object.assign(draft, saved)
      if (!dirty) status('synced')
      return true
    }).catch(error => {
      dirty = true
      cancel()
      const detail = describeScreenBoardError(error)
      status('error', detail.status === 409 ? '原稿已被更新，请另存副本' : detail.message)
      return false
    }).finally(() => { saving = undefined })
    return await saving && (!dirty || flush())
  }
  function change() {
    dirty = true
    status('saving')
    clearTimeout(idle)
    idle = setTimeout(flush, 750)
    deadline ??= setTimeout(flush, 4000)
  }
  return { change, flush, cancel }
}
