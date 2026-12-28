<script setup lang="tsx">
import { computed, h, ref, onMounted, onBeforeUnmount, watch } from 'vue';
import Chat from './chat/chat.vue'
import ChatHeader from './components/header.vue'
import ChatSidebar from './components/sidebar.vue'
import { useWindowSize } from '@vueuse/core'
import { useChatStore } from '@/stores/chat';
import { SIDEBAR_WIDTH_LIMITS, useDisplayStore } from '@/stores/display';
import { useRoute, useRouter } from 'vue-router';
import { useMessage } from 'naive-ui';
import { useEmailBindReminder, EmailBindPrompt } from '@/composables/useEmailBindReminder';
import ChannelWorkbench from '@/features/channel-workbench/ChannelWorkbench.vue';
import { WORKBENCH_DISPLAY_MODE } from '@/features/channel-workbench/types';
import DiscussionPanel from '@/features/channel-discussion/DiscussionPanel.vue';
import { useChannelDiscussionStore } from '@/features/channel-discussion/store';
import { parseDiscussionOpenMessage } from '@/features/channel-discussion/host';
import { useIFormStore } from '@/stores/iform';
import { useChannelSearchStore, type ChannelSearchTarget } from '@/stores/channelSearch';

const { width } = useWindowSize()
const chat = useChatStore();
const display = useDisplayStore();
const route = useRoute();
const router = useRouter();
const message = useMessage();
const { showPrompt: showEmailPrompt, dismiss: dismissEmailPrompt } = useEmailBindReminder();

const handleEmailBind = () => {
  router.push({ name: 'profile' });
};

const handleEmailDismiss = async () => {
  await dismissEmailPrompt();
};

const active = ref(false)
const isSidebarCollapsed = ref(false)
const sidebarResizeMode = ref(false)

const isMobileViewport = computed(() => width.value < 700)

// 布局频道：displayMode=workbench 时用工作台替代消息流；Chat 保持挂载（v-show），
// 其 Store、WS 订阅与频道工具保持可用。观察者模式仍显示普通消息流。
const isWorkbenchChannel = computed(() => (
  chat.curChannel?.displayMode === WORKBENCH_DISPLAY_MODE
  && !chat.isObserver
  && !(chat.curChannel as any)?.isPrivate
  && !!chat.currentWorldId
))
const channelSearch = useChannelSearchStore()
watch([() => chat.currentWorldId, () => chat.curChannel?.id, isWorkbenchChannel], () => {
  channelSearch.setContextChannels(isWorkbenchChannel.value ? [] : null)
}, { immediate: true })
const handleWorkbenchSearchChannels = (value: { channelId: string; channels: ChannelSearchTarget[] }) => {
  if (isWorkbenchChannel.value && value.channelId === chat.curChannel?.id) {
    channelSearch.setContextChannels(value.channels)
  }
}
const workbenchImmersive = ref(false)
const workbenchDesigning = ref(false)
const workbenchMessagesVisible = ref(false)
const chatUiVisible = computed(() => !isWorkbenchChannel.value || workbenchMessagesVisible.value)
const showChannelMessages = () => {
  if (isWorkbenchChannel.value) workbenchMessagesVisible.value = true
}
const immersiveActive = computed(() => isWorkbenchChannel.value && !workbenchMessagesVisible.value && workbenchImmersive.value)
const workbenchHeaderHidden = computed(() => immersiveActive.value || (isWorkbenchChannel.value && !workbenchMessagesVisible.value && workbenchDesigning.value))
watch([() => chat.curChannel?.id, () => chat.currentWorldId], () => {
  workbenchImmersive.value = false
  workbenchDesigning.value = false
  workbenchMessagesVisible.value = false
})
watch(isWorkbenchChannel, (value) => {
  if (!value) {
    workbenchImmersive.value = false
    workbenchDesigning.value = false
    workbenchMessagesVisible.value = false
  }
})
// 内嵌应用仍由原消息流承载；打开（包括重新打开）面板时显示该宿主。
const iFormStore = useIFormStore()
watch(
  [() => chat.currentWorldId, () => chat.curChannel?.id, () => iFormStore.currentPanels],
  ([worldId, channelId, panels], [previousWorldId, previousChannelId, previousPanels]) => {
    if (worldId === previousWorldId && channelId === previousChannelId
      && panels.some(panel => !previousPanels.includes(panel))) showChannelMessages()
  },
)

// 讨论区面板：首次打开后保持挂载（关闭时仅隐藏），保留其中 iframe 的会话状态。
const channelDiscussion = useChannelDiscussionStore()
const discussionPanelMounted = ref(false)
watch(() => channelDiscussion.panelOpen, (open) => {
  if (open) discussionPanelMounted.value = true
})
watch(() => chat.currentWorldId, (worldId) => {
  channelDiscussion.resetForWorld(String(worldId || ''))
}, { immediate: true })
// 页内分屏 iframe 中的讨论区入口通过 postMessage 请求在主界面打开。
const handleDiscussionOpenMessage = (event: MessageEvent) => {
  const discussionId = parseDiscussionOpenMessage(event)
  if (discussionId) channelDiscussion.openDiscussion(discussionId)
}
// 关注的讨论区有新回复时提示；正在查看该讨论区时不提示（store 已过滤）。
watch(() => channelDiscussion.lastNotice, (notice, _, onCleanup) => {
  if (!notice || notice.worldId !== chat.currentWorldId) return
  const label = `${notice.mentioned ? '有人在讨论区提到你' : '讨论区有新回复'}「${notice.title || '讨论区'}」${notice.speakerName ? ` · ${notice.speakerName}` : ''}${notice.preview ? `：${notice.preview}` : ''}`
  const toast = message.info(() => h('span', {
    style: 'cursor: pointer',
    onClick: () => {
      channelDiscussion.openDiscussion(notice.discussionId)
      toast.destroy()
    },
  }, label), { duration: 5000, closable: true })
  onCleanup(() => toast.destroy())
})

const computedCollapsed = computed(() => isMobileViewport.value || isSidebarCollapsed.value || immersiveActive.value)
const collapsedWidth = computed(() => 0)
const sidebarResizeDragging = ref(false)
const sidebarResizePointerId = ref<number | null>(null)
const sidebarResizeStartX = ref(0)
const sidebarResizeStartWidth = ref(0)
const sidebarWidthPreview = ref<number | null>(null)

const computeSidebarMaxWidth = () => {
  const viewportWidth = Number(width.value) || 0
  if (viewportWidth <= 0) return SIDEBAR_WIDTH_LIMITS.MAX
  const maxByViewport = Math.floor(viewportWidth * 0.6)
  return Math.max(SIDEBAR_WIDTH_LIMITS.MIN, Math.min(SIDEBAR_WIDTH_LIMITS.MAX, maxByViewport))
}

const clampSidebarWidth = (value: number) => {
  const maxWidth = computeSidebarMaxWidth()
  return Math.min(maxWidth, Math.max(SIDEBAR_WIDTH_LIMITS.MIN, Math.round(value)))
}

const effectiveSidebarWidth = computed(() => {
  const base = sidebarWidthPreview.value ?? display.settings.sidebarWidth
  return clampSidebarWidth(base)
})

const toggleSidebar = () => {
  if (isMobileViewport.value) {
    active.value = true
    return
  }
  isSidebarCollapsed.value = !isSidebarCollapsed.value
}

const toggleSidebarResizeMode = () => {
  if (sidebarResizeMode.value) {
    finishSidebarResize()
    sidebarResizeMode.value = false
    return
  }
  if (isMobileViewport.value || isSidebarCollapsed.value) return
  sidebarResizeMode.value = true
}

const applySidebarWidth = (value: number) => {
  const next = clampSidebarWidth(value)
  if (display.settings.sidebarWidth === next) return
  display.updateSettings({ sidebarWidth: next })
}

const clearResizeCursorState = () => {
  if (typeof document === 'undefined') return
  document.body.style.cursor = ''
  document.body.style.userSelect = ''
}

const finishSidebarResize = (event?: PointerEvent) => {
  if (!sidebarResizeDragging.value) return
  if (
    event
    && sidebarResizePointerId.value !== null
    && event.pointerId !== sidebarResizePointerId.value
  ) {
    return
  }
  sidebarResizeDragging.value = false
  if (event) {
    try {
      (event.currentTarget as HTMLElement | null)?.releasePointerCapture?.(event.pointerId)
    } catch {
      // ignore capture failure
    }
  }
  const finalWidth = clampSidebarWidth(sidebarWidthPreview.value ?? display.settings.sidebarWidth)
  sidebarWidthPreview.value = null
  sidebarResizePointerId.value = null
  clearResizeCursorState()
  applySidebarWidth(finalWidth)
}

const handleSidebarResizePointerDown = (event: PointerEvent) => {
  if (event.pointerType === 'mouse' && event.button !== 0) return
  if (!sidebarResizeMode.value) return
  if (isMobileViewport.value || isSidebarCollapsed.value) return
  sidebarResizeDragging.value = true
  sidebarResizePointerId.value = event.pointerId
  sidebarResizeStartX.value = event.clientX
  sidebarResizeStartWidth.value = effectiveSidebarWidth.value
  sidebarWidthPreview.value = effectiveSidebarWidth.value
  try {
    (event.currentTarget as HTMLElement | null)?.setPointerCapture?.(event.pointerId)
  } catch {
    // ignore capture failure
  }
  if (typeof document !== 'undefined') {
    document.body.style.cursor = 'col-resize'
    document.body.style.userSelect = 'none'
  }
}

const handleSidebarResizePointerMove = (event: PointerEvent) => {
  if (!sidebarResizeDragging.value) return
  if (sidebarResizePointerId.value !== event.pointerId) return
  const deltaX = event.clientX - sidebarResizeStartX.value
  sidebarWidthPreview.value = clampSidebarWidth(sidebarResizeStartWidth.value + deltaX)
}

const handleSidebarResizePointerUp = (event: PointerEvent) => {
  finishSidebarResize(event)
}

const handleSidebarResizePointerCancel = (event: PointerEvent) => {
  finishSidebarResize(event)
}

onMounted(() => {
  window.addEventListener('message', handleDiscussionOpenMessage)
  const worldId = typeof route.params.worldId === 'string' ? route.params.worldId.trim() : '';
  if (!worldId) {
    chat.ensureWorldReady();
  }
});

let deepLinkTaskEpoch = 0;
let urlSyncTaskEpoch = 0;
let pendingInternalRouteSyncKey = '';
const deepLinkPending = ref(false);
const deepLinkError = ref('');

const buildRouteSyncKey = (worldId: string, channelId: string) => `${worldId}::${channelId}`;

const handleDeepLink = async () => {
  const taskEpoch = ++deepLinkTaskEpoch;
  const retrying = !!deepLinkError.value;
  const worldId = typeof route.params.worldId === 'string' ? route.params.worldId.trim() : '';
  const channelId = typeof route.params.channelId === 'string' ? route.params.channelId.trim() : '';
  deepLinkPending.value = false;
  deepLinkError.value = '';
  if (!worldId) return;
  const routeKey = buildRouteSyncKey(worldId, channelId);
  if (pendingInternalRouteSyncKey && pendingInternalRouteSyncKey === routeKey) {
    pendingInternalRouteSyncKey = '';
    return;
  }
  deepLinkPending.value = true;
  try {
    if (chat.isObserver) {
      chat.enableObserverMode(worldId, channelId);
      if (chat.connectState === 'connected') {
        await chat.initObserverSession();
        if (taskEpoch !== deepLinkTaskEpoch) {
          return;
        }
      }
      return;
    }
    await chat.ensureWorldReady();
    if (taskEpoch !== deepLinkTaskEpoch) {
      return;
    }
    const currentWorldId = chat.currentWorldId ? String(chat.currentWorldId).trim() : '';
    const currentChannelId = chat.curChannel?.id ? String(chat.curChannel.id).trim() : '';
    if (!retrying && worldId === currentWorldId && currentChannelId
      && chat.channelTreeReady[worldId] && chat.channelTree === chat.channelTreeByWorld[worldId]
      && chat.connectState === 'connected') {
      if (channelId && channelId !== currentChannelId) {
        await chat.channelSwitchTo(channelId);
        if (taskEpoch !== deepLinkTaskEpoch) {
          return;
        }
      }
      return;
    }
    await chat.switchWorld(worldId, { force: true, connectionTimeoutMs: 10000 });
    if (taskEpoch !== deepLinkTaskEpoch) {
      return;
    }
    if (chat.currentWorldId !== worldId) {
      throw new Error('world selection changed during initialization');
    }
    if (channelId) {
      await chat.channelSwitchTo(channelId);
      if (taskEpoch !== deepLinkTaskEpoch) {
        return;
      }
    }
  } catch (error) {
    if (taskEpoch !== deepLinkTaskEpoch) return;
    deepLinkError.value = '世界连接或初始化失败，请重试进入世界';
    console.warn('[deep-link] switch failed', error);
  } finally {
    if (taskEpoch === deepLinkTaskEpoch) {
      deepLinkPending.value = false;
    }
  }
};

watch(
  () => [route.params.worldId, route.params.channelId],
  () => {
    void handleDeepLink();
  },
  { immediate: true },
);

const isHomeRoute = computed(() => route.name === 'home' || route.name === 'world-channel');

const isChannelInCurrentWorld = (channelId: string) => {
  if (!channelId) return false;
  if (chat.temporaryArchivedChannel?.id === channelId) return true;
  const stack = [...(chat.channelTree || [])];
  while (stack.length) {
    const node = stack.pop();
    if (!node) continue;
    if (node.id === channelId) return true;
    if (node.children?.length) {
      stack.push(...node.children);
    }
  }
  return false;
};

const syncUrlWithSelection = async () => {
  const taskEpoch = ++urlSyncTaskEpoch;
  if (!isHomeRoute.value) return;
  if (deepLinkPending.value || deepLinkError.value) return;
  const worldId = chat.currentWorldId ? String(chat.currentWorldId).trim() : '';
  if (!worldId) return;
  const rawChannelId = chat.curChannel?.id ? String(chat.curChannel.id).trim() : '';
  const channelId = isChannelInCurrentWorld(rawChannelId) ? rawChannelId : '';
  const routeWorldId = typeof route.params.worldId === 'string' ? route.params.worldId.trim() : '';
  const routeChannelId = typeof route.params.channelId === 'string' ? route.params.channelId.trim() : '';
  if (routeWorldId === worldId && routeChannelId === channelId) return;
  const routeKey = buildRouteSyncKey(worldId, channelId);
  const params: { worldId: string; channelId?: string } = { worldId };
  if (channelId) {
    params.channelId = channelId;
  }
  try {
    pendingInternalRouteSyncKey = routeKey;
    await router.replace({ name: 'world-channel', params });
    if (taskEpoch !== urlSyncTaskEpoch) {
      return;
    }
  } catch (error) {
    if (pendingInternalRouteSyncKey === routeKey) {
      pendingInternalRouteSyncKey = '';
    }
    console.warn('[deep-link] url sync failed', error);
  }
};

watch(
  () => [chat.currentWorldId, chat.curChannel?.id, chat.channelTree.length, route.name, deepLinkPending.value, deepLinkError.value],
  () => {
    void syncUrlWithSelection();
  },
  { immediate: true },
);

// 讨论区链接：等父频道就绪后打开；每个链接只处理一次，之后关闭面板不会被重新打开。
let handledDiscussionLink = '';
watch(
  () => {
    const id = typeof route.query.discussionId === 'string' ? route.query.discussionId.trim() : '';
    if (!id) return '';
    if (!isHomeRoute.value || chat.isObserver || deepLinkPending.value || deepLinkError.value) return 'pending';
    const ready = chat.currentWorldId === route.params.worldId && chat.curChannel?.id === route.params.channelId;
    return `${ready ? 'ready' : 'denied'}:${id}`;
  },
  (state) => {
    if (!state) {
      handledDiscussionLink = '';
      return;
    }
    const id = state.slice(state.indexOf(':') + 1);
    if (state === 'pending' || handledDiscussionLink === id) return;
    handledDiscussionLink = id;
    if (state.startsWith('ready:')) channelDiscussion.openDiscussion(id);
    else message.warning('无法打开该讨论区：它不存在，或你没有访问权限');
  },
  { immediate: true, flush: 'post' },
);

const handleMessageLinkJump = async () => {
  const msgParam = route.query.msg;
  const messageId = typeof msgParam === 'string' ? msgParam.trim() : '';
  if (!messageId) return;

  const worldId = typeof route.params.worldId === 'string' ? route.params.worldId.trim() : '';
  const channelId = typeof route.params.channelId === 'string' ? route.params.channelId.trim() : '';
  if (!worldId || !channelId) return;

  const requestKey = chat.queuePendingMessageJump({
    worldId,
    channelId,
    messageId,
    source: 'route',
  });
  if (!requestKey) {
    return;
  }

  try {
    if (chat.currentWorldId !== worldId) {
      await chat.switchWorld(worldId, { force: true });
    }
    if (chat.curChannel?.id !== channelId) {
      const switched = await chat.channelSwitchTo(channelId);
      if (!switched) {
        message.error('无法访问该频道');
        chat.clearPendingMessageJump(requestKey);
        return;
      }
    }
  } catch (error) {
    console.warn('[message-link] jump failed', error);
    chat.clearPendingMessageJump(requestKey);
    message.error('跳转失败');
  }
};

watch(
  () => [route.query.msg, route.params.worldId, route.params.channelId],
  ([msg]) => {
    if (msg) {
      void handleMessageLinkJump();
    }
  },
  { immediate: true },
);

watch(
  () => computedCollapsed.value,
  (collapsed) => {
    if (collapsed) {
      finishSidebarResize()
      sidebarResizeMode.value = false
    }
  },
)

watch(
  () => width.value,
  () => {
    if (sidebarResizeDragging.value && sidebarWidthPreview.value !== null) {
      sidebarWidthPreview.value = clampSidebarWidth(sidebarWidthPreview.value)
    }
  },
)

onBeforeUnmount(() => {
  channelSearch.setContextChannels(null)
  window.removeEventListener('message', handleDiscussionOpenMessage)
  deepLinkTaskEpoch++;
  urlSyncTaskEpoch++;
  clearResizeCursorState()
})

</script>

<template>
  <main class="h-screen sc-app-shell" :class="{ 'sc-app-shell--immersive': immersiveActive, 'sc-app-shell--workbench-messages': isWorkbenchChannel && workbenchMessagesVisible }">
    <n-layout-header v-show="!workbenchHeaderHidden" class="sc-layout-header">
      <chat-header :sidebar-collapsed="computedCollapsed" :workbench-active="isWorkbenchChannel" @toggle-sidebar="toggleSidebar" />
    </n-layout-header>

    <n-layout
      class="sc-layout-root"
      :class="{ 'sc-layout-root--observer': chat.isObserver }"
      has-sider
      position="absolute"
      :style="{ marginTop: workbenchHeaderHidden ? '0' : '3.5rem' }"
    >
      <n-layout-sider
        class="sc-layout-sider"
        collapse-mode="width"
        :collapsed="computedCollapsed"
        :collapsed-width="collapsedWidth"
        :width="effectiveSidebarWidth"
        :native-scrollbar="false"
      >
        <ChatSidebar
          v-if="!isMobileViewport && !isSidebarCollapsed && !immersiveActive"
          :sidebar-width-resize-available="!isMobileViewport && !isSidebarCollapsed"
          :sidebar-width-resize-mode="sidebarResizeMode"
          @toggle-sidebar-width-resize="toggleSidebarResizeMode"
        />
      </n-layout-sider>

      <div
        v-if="!computedCollapsed && sidebarResizeMode"
        class="sc-layout-sider-resize-handle"
        :class="{ 'is-dragging': sidebarResizeDragging }"
        role="separator"
        aria-orientation="vertical"
        aria-label="调整侧边栏宽度"
        tabindex="-1"
        @pointerdown="handleSidebarResizePointerDown"
        @pointermove="handleSidebarResizePointerMove"
        @pointerup="handleSidebarResizePointerUp"
        @pointercancel="handleSidebarResizePointerCancel"
      />

      <n-layout class="sc-layout-content">
        <n-alert v-if="deepLinkError" type="warning" :title="deepLinkError">
          <n-button @click="handleDeepLink">重试进入世界</n-button>
        </n-alert>
        <n-spin v-if="deepLinkPending" show description="正在连接目标世界..." />
        <n-alert
          v-if="!deepLinkPending && !deepLinkError && !chat.isObserver && !chat.curChannel && chat.channelTreeReady[chat.currentWorldId] && !chat.channelTree.length"
          type="warning"
          title="当前世界没有可访问的频道"
        >
          <n-button size="small" @click="router.push({ name: 'world-lobby' })">返回世界大厅</n-button>
        </n-alert>
        <div class="sc-discussion-host">
          <div class="sc-discussion-host__main">
            <div
              v-show="!deepLinkPending && !deepLinkError"
              class="sc-channel-chat-host"
              :class="{ 'sc-channel-chat-host--tools-only': !chatUiVisible }"
            >
              <div v-if="isWorkbenchChannel && workbenchMessagesVisible" class="sc-channel-chat-host__back">
                <n-button size="small" @click="workbenchMessagesVisible = false">返回布局</n-button>
              </div>
              <div class="sc-channel-chat-host__content">
                <Chat
                  :ui-visible="chatUiVisible"
                  :channel-tools-visible="isWorkbenchChannel"
                  @show-channel-messages="showChannelMessages"
                  @drawer-show="active = true"
                />
              </div>
            </div>
            <ChannelWorkbench
              v-if="isWorkbenchChannel && chat.curChannel"
              v-show="!deepLinkPending && !deepLinkError && !workbenchMessagesVisible"
              v-model:immersive="workbenchImmersive"
              v-model:designing="workbenchDesigning"
              :channel="chat.curChannel"
              :world-id="chat.currentWorldId"
              :is-mobile="isMobileViewport"
              :visible="!deepLinkPending && !deepLinkError && !workbenchMessagesVisible"
              @search-channels-change="handleWorkbenchSearchChannels"
            />
          </div>
          <DiscussionPanel v-if="discussionPanelMounted && !chat.isObserver" :is-mobile="isMobileViewport" />
        </div>

        <n-drawer v-model:show="active" :width="'65%'" placement="left">
          <n-drawer-content closable body-content-style="padding: 0">
            <template #header>频道选择</template>
            <ChatSidebar />
          </n-drawer-content>
        </n-drawer>
      </n-layout>
    </n-layout>

    <EmailBindPrompt
      v-model:show="showEmailPrompt"
      @bind="handleEmailBind"
      @dismiss="handleEmailDismiss"
      @skip="() => {}"
    />
  </main>
</template>

<style lang="scss">
.sc-channel-chat-host {
  display: flex;
  flex-direction: column;
  height: 100%;
  min-height: 0;
}

.sc-channel-chat-host--tools-only {
  height: 0;
}

.sc-channel-chat-host__content {
  flex: 1 1 auto;
  min-height: 0;
}

.sc-channel-chat-host__back {
  padding: 8px;
}

// 工作台的 Teleport 工具栏保持挂载，临时查看消息时仅隐藏。
.sc-app-shell--workbench-messages .sc-workbench-header-actions,
.sc-app-shell--workbench-messages #sc-workbench-header-status {
  display: none;
}

.sc-discussion-host {
  position: relative;
  display: flex;
  width: 100%;
  height: 100%;
  min-height: 0;
}

.sc-discussion-host__main {
  position: relative;
  flex: 1 1 auto;
  min-width: 0;
  height: 100%;
}

@media (max-width: 640px) {
  .sc-layout-root--observer {
    margin-top: 5rem !important;
  }
}

@media (max-width: 400px) {
  .sc-layout-root--observer {
    margin-top: 7.25rem !important;
  }
}

.sc-layout-sider-resize-handle {
  position: relative;
  width: 8px;
  flex: 0 0 8px;
  cursor: col-resize;
  user-select: none;
  touch-action: none;
  background: transparent;
}

.sc-layout-sider-resize-handle::before {
  content: '';
  position: absolute;
  top: 0;
  bottom: 0;
  left: 50%;
  width: 1px;
  transform: translateX(-50%);
  background: var(--sc-border-strong);
}

.sc-layout-sider-resize-handle:hover::before,
.sc-layout-sider-resize-handle.is-dragging::before {
  width: 2px;
  background: rgba(14, 165, 233, 0.65);
}
</style>
