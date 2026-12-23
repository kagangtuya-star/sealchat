import { ref } from 'vue'

/** 同一时间只编辑一个浮窗；抽屉、窗口菜单和浮窗入口共用此状态。 */
export type WebPresentationEditScope = 'iform' | 'theater'

const editing = ref<{ scope: WebPresentationEditScope; id: string; settings: boolean } | null>(null)

export const useWebPresentationEdit = () => ({
  editing,
  isEditing: (scope: WebPresentationEditScope, id: string) => editing.value?.scope === scope && editing.value.id === id,
  /** settings 为 true 时直接展开呈现设置。 */
  startEdit: (scope: WebPresentationEditScope, id: string, settings = false) => { editing.value = { scope, id, settings } },
  stopEdit: (scope?: WebPresentationEditScope, id?: string) => {
    if (scope && editing.value?.scope !== scope) return
    if (id && editing.value?.id !== id) return
    editing.value = null
  },
})
