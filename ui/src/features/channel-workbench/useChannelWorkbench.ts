import { onBeforeUnmount, ref, shallowRef, watch, type Ref } from 'vue'
import { chatEvent } from '@/stores/chat'
import { applyWorkbenchPresentation, fetchWorkbench, saveWorkbenchLayout, workbenchErrorMessage } from './api'
import type { WorkbenchLayout, WorkbenchPresentationInput, WorkbenchUpdatedEventPayload, WorkbenchView } from './types'

// 布局频道的服务端状态：布局定义（layoutRevision）与 GM 展示状态（presentationRevision）。
// WS 事件只做失效通知，客户端重新拉取，隐藏面板因此不会通过广播泄露给玩家。

const REFRESH_DEBOUNCE = 120

export function useChannelWorkbench(channelId: Ref<string>, enabled: Ref<boolean>, editing: Ref<boolean>) {
  const view = shallowRef<WorkbenchView | null>(null)
  const loading = ref(false)
  const error = ref('')

  let epoch = 0
  let controller: AbortController | null = null
  let refreshTimer: number | null = null
  let refreshAfterLoad = false
  let selected = ''
  let switchRevision = 0

  const cancelPending = () => {
    controller?.abort()
    controller = null
    refreshAfterLoad = false
    if (refreshTimer !== null) {
      window.clearTimeout(refreshTimer)
      refreshTimer = null
    }
  }

  const reload = async (requested = selected): Promise<WorkbenchView | null> => {
    const targetChannelId = channelId.value
    cancelPending()
    const requestEpoch = ++epoch
    if (!enabled.value || !targetChannelId) {
      view.value = null
      loading.value = false
      error.value = ''
      return null
    }
    const request = new AbortController()
    controller = request
    loading.value = !view.value || view.value.channelId !== targetChannelId
    try {
      const next = await fetchWorkbench(targetChannelId, request.signal, requested)
      if (requestEpoch !== epoch || channelId.value !== targetChannelId) return null
      // A missed switch (including a re-sync of the same design) ends a personal choice.
      if (!editing.value && requested && next.switchRevision > switchRevision) return reload('')
      switchRevision = Math.max(switchRevision, next.switchRevision)
      selected = editing.value || next.designId !== next.activeDesignId ? next.designId : ''
      view.value = next
      error.value = ''
      return next
    } catch (err) {
      if (requestEpoch !== epoch || request.signal.aborted) return null
      const status = (err as { response?: { status?: number } }).response?.status
      if (requested && (status === 403 || status === 404)) {
        selected = ''
        view.value = null
        return reload('')
      }
      if (view.value?.channelId !== targetChannelId || status === 403 || status === 404) view.value = null
      error.value = workbenchErrorMessage(err, '布局加载失败')
      return null
    } finally {
      if (requestEpoch === epoch) {
        loading.value = false
        controller = null
        if (refreshAfterLoad) scheduleReload()
      }
    }
  }

  const scheduleReload = () => {
    if (refreshTimer !== null) window.clearTimeout(refreshTimer)
    refreshTimer = window.setTimeout(() => {
      refreshTimer = null
      if (controller) refreshAfterLoad = true
      else void reload()
    }, REFRESH_DEBOUNCE)
  }

  const saveLayout = async (layout: WorkbenchLayout, baseRevision: number) => {
    const targetChannelId = channelId.value
    const designId = view.value?.designId
    if (!designId) throw new Error('设计已失效')
    const saved = await saveWorkbenchLayout(targetChannelId, layout, baseRevision, designId)
    if (channelId.value === targetChannelId && view.value?.designId === designId &&
      saved.switchRevision >= switchRevision && saved.layoutRevision >= view.value.layoutRevision &&
      saved.presentationRevision >= view.value.presentationRevision) {
      view.value = saved
      error.value = ''
    }
    return saved
  }

  const applyPresentation = async (input: WorkbenchPresentationInput) => {
    const targetChannelId = channelId.value
    if (!view.value) return
    await applyWorkbenchPresentation(targetChannelId, input, view.value.designId)
    if (channelId.value === targetChannelId) await reload()
  }

  const handleUpdated = (event?: { channelWorkbench?: WorkbenchUpdatedEventPayload; channel?: { id?: string } }) => {
    const target = event?.channelWorkbench?.channelId || event?.channel?.id || ''
    if (!enabled.value || !target || target !== channelId.value) return
    const payload = event?.channelWorkbench
    if (payload?.switchRevision) {
      if (payload.switchRevision <= switchRevision) return
      switchRevision = payload.switchRevision
      if (!editing.value) selected = ''
      void reload()
      return
    }
    // Other designs have independent revision sequences. Never compare them across designs.
    scheduleReload()
  }

  const handleConnected = () => {
    if (enabled.value && channelId.value) scheduleReload()
  }

  watch([channelId, enabled], () => {
    selected = ''
    switchRevision = 0
    view.value = view.value?.channelId === channelId.value ? view.value : null
    void reload()
  }, { immediate: true })

  watch(editing, (active) => {
    if (active) {
      selected = view.value?.designId || ''
      if (controller) void reload()
    }
    else {
      selected = ''
      if (view.value && enabled.value) {
        if (view.value.designId !== view.value.activeDesignId) view.value = null
        void reload()
      }
    }
  }, { flush: 'sync' })

  chatEvent.on('channel-workbench-updated' as any, handleUpdated as any)
  chatEvent.on('channel-workbench-switched' as any, handleUpdated as any)
  chatEvent.on('connected', handleConnected)

  onBeforeUnmount(() => {
    epoch++
    cancelPending()
    chatEvent.off('channel-workbench-updated' as any, handleUpdated as any)
    chatEvent.off('channel-workbench-switched' as any, handleUpdated as any)
    chatEvent.off('connected', handleConnected)
  })

  return { view, loading, error, reload, saveLayout, applyPresentation }
}
