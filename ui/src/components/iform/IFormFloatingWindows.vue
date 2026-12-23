<template>
  <teleport to="body">
    <div
      v-for="window in floatingWindows"
      :key="window.windowId"
      class="iform-floating"
      data-sc-font-surface="true"
      :class="windowClass(window)"
      :style="floatingStyle(window)"
    >
      <header
        v-if="!window.minimized && lookOf(window).chrome === 'default'"
        class="iform-floating__header"
        @pointerdown.prevent="startDragging(window, $event)"
      >
        <div class="iform-floating__title" @dblclick="toggleMinimize(window.windowId)">
          <strong>{{ resolveForm(window.formId)?.name || '嵌入窗口' }}</strong>
          <n-tag v-if="window.fromPush" size="small" type="success">同步</n-tag>
        </div>
        <div class="iform-floating__actions" @pointerdown.stop>
          <n-tooltip trigger="hover">
            <template #trigger>
              <n-button
                quaternary
                size="tiny"
                :disabled="resolveForm(window.formId)?.allowPopout === false"
                @click.stop="popoutInternalLink(window)"
              >
                <template #icon>
                  <n-icon :component="OpenOutline" />
                </template>
              </n-button>
            </template>
            <span>弹出</span>
          </n-tooltip>
          <n-tooltip trigger="hover">
            <template #trigger>
              <n-button quaternary size="tiny" @click.stop="copyInternalLink(window.formId)">
                <template #icon>
                  <n-icon :component="CopyOutline" />
                </template>
              </n-button>
            </template>
            <span>复制外部链接</span>
          </n-tooltip>
          <n-tooltip trigger="hover">
            <template #trigger>
              <n-button quaternary size="tiny" @click.stop="dockToPanel(window.windowId, window.formId)">
                <template #icon>
                  <n-icon :component="ReturnUpBackOutline" />
                </template>
              </n-button>
            </template>
            <span>固定到面板</span>
          </n-tooltip>
          <n-tooltip trigger="hover">
            <template #trigger>
              <n-button quaternary size="tiny" @click.stop="fitToViewport(window.windowId)">
                <template #icon>
                  <n-icon :component="ExpandOutline" />
                </template>
              </n-button>
            </template>
            <span>适配屏幕</span>
          </n-tooltip>
          <n-tooltip trigger="hover">
            <template #trigger>
              <n-button quaternary size="tiny" aria-label="呈现设置" @click.stop="manage.edit(window.windowId, true)">
                <template #icon>
                  <n-icon :component="OptionsOutline" />
                </template>
              </n-button>
            </template>
            <span>呈现设置</span>
          </n-tooltip>
          <n-tooltip trigger="hover">
            <template #trigger>
              <n-button quaternary size="tiny" @click.stop="toggleMinimize(window.windowId)">
                <template #icon>
                  <n-icon :component="ContractOutline" />
                </template>
              </n-button>
            </template>
            <span>最小化</span>
          </n-tooltip>
          <n-button quaternary size="tiny" @click.stop="closeFloating(window.windowId)">
            <template #icon>
              <n-icon :component="CloseOutline" />
            </template>
          </n-button>
        </div>
      </header>
      <template v-else-if="!window.minimized && lookOf(window).chrome === 'minimal' && !isEditing('iform', window.windowId)">
        <!-- 操作栏浮在窗口上沿之外，不占用网页的布局高度。 -->
        <div class="iform-floating__bar" role="toolbar" :aria-label="`${formTitle(window.formId)} 窗口操作`" @pointerdown.prevent="startDragging(window, $event)">
          <n-icon class="iform-floating__bar-grip" size="16" :component="ReorderTwoOutline" />
          <span class="iform-floating__bar-title">{{ formTitle(window.formId) }}</span>
          <span class="iform-floating__bar-actions" @pointerdown.stop>
            <button type="button" title="最小化" aria-label="最小化" @click.stop="toggleMinimize(window.windowId)"><n-icon :component="ContractOutline" /></button>
            <n-dropdown trigger="click" placement="bottom-end" :options="moreOptions(window)" @select="handleMore(window, $event)" @update:show="menuWindowId = $event ? window.windowId : null">
              <button type="button" title="更多" aria-label="更多窗口操作" @click.stop><n-icon :component="EllipsisHorizontal" /></button>
            </n-dropdown>
            <button type="button" title="关闭" aria-label="关闭" @click.stop="closeFloating(window.windowId)"><n-icon :component="CloseOutline" /></button>
          </span>
        </div>
        <button type="button" class="iform-floating__touch-grip" aria-label="显示窗口操作" @click.stop="touchWindowId = touchWindowId === window.windowId ? null : window.windowId">
          <n-icon size="18" :component="EllipsisHorizontal" />
        </button>
      </template>
      <div class="iform-floating__body" :class="{ 'is-hidden': window.minimized }">
        <div v-if="window.autoPlayHint || window.autoUnmuteHint" class="iform-floating__banner">
          <n-icon size="14" :component="VolumeHighOutline" />
          <span>需要手动激活音/视频。</span>
        </div>
        <IFormEmbedPortal v-if="!window.minimized" :window-id="window.windowId" :form-id="window.formId" surface="floating" />
        <div v-if="lookOf(window).chrome === 'default' && lookOf(window).interaction === 'interactive'" class="iform-floating__resize" @pointerdown.stop.prevent="startResizing(window, 'se', $event)">
          <n-icon size="16" :component="ResizeOutline" />
        </div>
      </div>
      <div
        v-if="hasEdgeHandles(window)"
        class="iform-floating__resize-handle is-top"
        @pointerdown.stop.prevent="startResizing(window, 'n', $event)"
      />
      <div
        v-if="hasEdgeHandles(window)"
        class="iform-floating__resize-handle is-right"
        @pointerdown.stop.prevent="startResizing(window, 'e', $event)"
      />
      <div
        v-if="hasEdgeHandles(window)"
        class="iform-floating__resize-handle is-bottom"
        @pointerdown.stop.prevent="startResizing(window, 's', $event)"
      />
      <div
        v-if="hasEdgeHandles(window)"
        class="iform-floating__resize-handle is-left"
        @pointerdown.stop.prevent="startResizing(window, 'w', $event)"
      />
      <div
        v-if="hasEdgeHandles(window)"
        class="iform-floating__resize-handle is-top-left"
        @pointerdown.stop.prevent="startResizing(window, 'nw', $event)"
      />
      <div
        v-if="hasEdgeHandles(window)"
        class="iform-floating__resize-handle is-top-right"
        @pointerdown.stop.prevent="startResizing(window, 'ne', $event)"
      />
      <div
        v-if="hasEdgeHandles(window)"
        class="iform-floating__resize-handle is-bottom-left"
        @pointerdown.stop.prevent="startResizing(window, 'sw', $event)"
      />
      <div
        v-if="hasEdgeHandles(window)"
        class="iform-floating__resize-handle is-bottom-right"
        @pointerdown.stop.prevent="startResizing(window, 'se', $event)"
      />
      <WebPresentationEditOverlay
        v-if="!window.minimized && isEditing('iform', window.windowId)"
        :title="formTitle(window.formId)"
        :width="window.width"
        :height="window.height"
        :open-settings="editing?.settings"
        @move="startDragging(window, $event)"
        @resize="(direction, event) => startResizing(window, direction, event)"
        @nudge="nudgeWindow(window, $event)"
        @restore="manage.restoreStandard(window.windowId)"
        @reset-position="manage.resetPosition(window.windowId)"
        @close="closeFloating(window.windowId)"
        @done="stopEdit('iform', window.windowId)"
      >
        <template #settings>
          <WebPresentationFields
            :model-value="presentation.personal(window.formId, 'floating')"
            :inherited="presentation.shared(resolveForm(window.formId), 'floating')"
            scope-hint="仅自己生效"
            @update:model-value="presentation.setPersonal(window.formId, 'floating', $event)"
          />
        </template>
      </WebPresentationEditOverlay>
      <button
        v-if="window.minimized"
        type="button"
        class="iform-floating__badge"
        @click.stop="onFloatingBadgeClick"
        @pointerdown.prevent="startFloatingBadgeGesture(window, $event)"
      >
        <span class="iform-floating__badge-title">{{ formTitle(window.formId) }}</span>
      </button>
    </div>
    <div class="iform-floating-dock">
      <WebPresentationDock
        :windows="unframedWindows"
        @edit="manage.edit"
        @restore="manage.restoreStandard"
        @reset-position="manage.resetPosition"
        @close="closeFloating"
      />
    </div>
  </teleport>
</template>

<script setup lang="ts">
import { computed, ref, nextTick, watch, onBeforeUnmount } from 'vue';
import { useEventListener } from '@vueuse/core';
import { useIFormStore } from '@/stores/iform';
import IFormEmbedPortal from './IFormEmbedPortal.vue';
import {
  createFloatingBadgeGesture,
  finishFloatingBadgeGesture,
  updateFloatingBadgeGesture,
  type FloatingBadgeGestureState,
} from './floatingBadgeGesture';
import { CloseOutline, ContractOutline, CopyOutline, EllipsisHorizontal, ExpandOutline, OpenOutline, OptionsOutline, ReorderTwoOutline, ResizeOutline, ReturnUpBackOutline, VolumeHighOutline } from '@vicons/ionicons5';
import type { ChannelIForm } from '@/types/iform';
import { useChatStore } from '@/stores/chat';
import { useUtilsStore } from '@/stores/utils';
import { useMessage } from 'naive-ui';
import { copyTextWithFallback } from '@/utils/clipboard';
import {
  buildInternalSurfaceResourceKey,
  generateInternalSurfaceLink,
  openInternalSurfaceLink,
  resolveInternalSurfaceLinkBase,
} from '@/utils/internalSurfaceLink';
import { requestTheaterFloatingTakeover } from '@/utils/theaterFloatingBridge';
import WebPresentationDock from '@/features/web-presentation/WebPresentationDock.vue';
import WebPresentationEditOverlay from '@/features/web-presentation/WebPresentationEditOverlay.vue';
import WebPresentationFields from '@/features/web-presentation/WebPresentationFields.vue';
import { useWebPresentationEdit } from '@/features/web-presentation/editSession';
import { useFloatingPresentation } from '@/features/web-presentation/useFloatingPresentation';
import { DEFAULT_WEB_PRESENTATION, isDefaultWebPresentation, type ResolvedWebPresentation } from '@/features/web-presentation/webPresentation';
import { useIFormPresentation } from './useIFormPresentation';
import { useFloatingWindowManagement } from './useFloatingWindowManagement';

const iform = useIFormStore();
const chat = useChatStore();
const utils = useUtilsStore();
const message = useMessage();
iform.bootstrap();

const floatingWindows = computed(() => iform.currentFloatingWindows);
const formMap = computed<Map<string, ChannelIForm>>(() => {
  const map = new Map<string, ChannelIForm>();
  iform.currentForms.forEach((form) => {
    if (form) {
      map.set(form.id, form);
    }
  });
  return map;
});

const resolveForm = (formId: string) => formMap.value.get(formId);

const formTitle = (formId: string) => resolveForm(formId)?.name?.trim() || '嵌入窗口';

const presentation = useIFormPresentation();
const manage = useFloatingWindowManagement();
const { editing, isEditing, stopEdit } = useWebPresentationEdit();

type FloatingWindow = (typeof floatingWindows.value)[number];

const looks = computed(() => new Map<string, ResolvedWebPresentation>(
  floatingWindows.value.map((item) => [item.windowId, presentation.resolve(resolveForm(item.formId), 'floating')]),
));
const lookOf = (windowState: FloatingWindow) => looks.value.get(windowState.windowId) || DEFAULT_WEB_PRESENTATION;

const { touchWindowId, menuWindowId, isBarOpen, resetBar, unframedWindows } = useFloatingPresentation(() =>
  floatingWindows.value.filter(item => !item.minimized).map(item => ({
    id: item.windowId, title: formTitle(item.formId), look: lookOf(item), rect: item,
  })),
);
watch(() => iform.visibleChannelId, resetBar);

const windowClass = (windowState: FloatingWindow) => {
  const look = lookOf(windowState);
  const id = windowState.windowId;
  const expanded = !windowState.minimized;
  return {
    'is-minimized': windowState.minimized,
    'is-minimal': expanded && look.chrome === 'minimal',
    'is-frameless': expanded && look.chrome === 'frameless',
    'is-transparent': expanded && look.background === 'transparent',
    'is-bleeding': expanded && look.bleedPercent > 0,
    'is-display': expanded && look.interaction === 'display',
    'is-editing': expanded && isEditing('iform', id),
    'is-bar-open': isBarOpen(id),
  };
};

const moreOptions = (windowState: FloatingWindow) => [
  { key: 'settings', label: '呈现设置' },
  { key: 'edit', label: '编辑位置和大小' },
  { key: 'fit', label: '适配屏幕' },
  { key: 'dock', label: '固定到面板' },
  { key: 'popout', label: '弹出', disabled: resolveForm(windowState.formId)?.allowPopout === false },
  { key: 'copy', label: '复制外部链接' },
];

const handleMore = (windowState: FloatingWindow, key: string) => {
  switch (key) {
    case 'settings': manage.edit(windowState.windowId, true); break;
    case 'edit': manage.edit(windowState.windowId); break;
    case 'fit': fitToViewport(windowState.windowId); break;
    case 'dock': void dockToPanel(windowState.windowId, windowState.formId); break;
    case 'popout': popoutInternalLink(windowState); break;
    case 'copy': void copyInternalLink(windowState.formId); break;
  }
};

const hasEdgeHandles = (windowState: FloatingWindow) => {
  const look = lookOf(windowState);
  return !windowState.minimized && look.chrome !== 'frameless' && look.interaction === 'interactive';
};

const nudgeWindow = (windowState: FloatingWindow, delta: { x: number; y: number; width: number; height: number }) => {
  iform.updateFloatingRect(windowState.windowId, {
    x: windowState.x + delta.x,
    y: windowState.y + delta.y,
    width: windowState.width + delta.width,
    height: windowState.height + delta.height,
  });
};

/** 转移到小剧场时带上当前外观，之后由目标窗口自行保存。 */
const takeoverPresentation = (formId: string) => {
  const look = presentation.resolve(resolveForm(formId), 'floating');
  return isDefaultWebPresentation(look) ? {} : look;
};

const getInternalResource = (formId: string) => {
  const worldId = String(chat.currentWorldId || '').trim();
  const channelId = String(iform.visibleChannelId || chat.curChannel?.id || '').trim();
  if (!worldId || !channelId || !formId) {
    message.warning('无法生成外部链接');
    return null;
  }
  const params = {
    type: 'iform',
    id: formId,
    worldId,
    channelId,
  } as const;
  return {
    key: buildInternalSurfaceResourceKey(params),
    url: generateInternalSurfaceLink(params, { base: resolveInternalSurfaceLinkBase(utils.config) }),
    title: formTitle(formId),
  };
};

const getInternalLink = (formId: string) => getInternalResource(formId)?.url || null;

const popoutInternalLink = (windowState: (typeof floatingWindows.value)[number]) => {
  const link = getInternalLink(windowState.formId);
  if (!link) return;
  const opened = openInternalSurfaceLink(link, {
    width: windowState.width,
    height: windowState.height,
  });
  if (!opened) {
    message.error('弹出失败，请允许浏览器弹窗');
  }
};

const copyInternalLink = async (formId: string) => {
  const link = getInternalLink(formId);
  if (!link) return;
  const copied = await copyTextWithFallback(link);
  copied ? message.success('外部链接已复制') : message.error('复制失败');
};

const floatingStyle = (windowState: (typeof floatingWindows.value)[number]) => ({
  left: `${windowState.x}px`,
  top: `${windowState.y}px`,
  width: windowState.minimized ? 'auto' : `${windowState.width}px`,
  height: windowState.minimized ? 'auto' : `${windowState.height}px`,
  zIndex: windowState.zIndex,
});

type ResizeDirection = 'n' | 's' | 'e' | 'w' | 'ne' | 'nw' | 'se' | 'sw';

const dragging = ref<{ windowId: string; offsetX: number; offsetY: number; pointerId: number; captureTarget?: HTMLElement | null } | null>(
  null,
);
const badgeGesture = ref<{ windowId: string; captureTarget?: HTMLElement | null; gesture: FloatingBadgeGestureState; suppressClick: boolean } | null>(null);
const resizing = ref<{
  windowId: string;
  startWidth: number;
  startHeight: number;
  startX: number;
  startY: number;
  startLeft: number;
  startTop: number;
  pointerId: number;
  direction: ResizeDirection;
  captureTarget?: HTMLElement | null;
} | null>(null);

const startDragging = (windowState: (typeof floatingWindows.value)[number], event: PointerEvent) => {
  if (event.pointerType === 'mouse' && event.button !== 0) {
    return;
  }
  iform.bringFloatingToFront(windowState.windowId);
  const target = event.currentTarget as HTMLElement | null;
  target?.setPointerCapture?.(event.pointerId);
  dragging.value = {
    windowId: windowState.windowId,
    offsetX: event.clientX - windowState.x,
    offsetY: event.clientY - windowState.y,
    pointerId: event.pointerId,
    captureTarget: target,
  };
};

const startFloatingBadgeGesture = (windowState: (typeof floatingWindows.value)[number], event: PointerEvent) => {
  if (event.pointerType === 'mouse' && event.button !== 0) {
    return;
  }
  iform.bringFloatingToFront(windowState.windowId);
  const target = event.currentTarget as HTMLElement | null;
  target?.setPointerCapture?.(event.pointerId);
  badgeGesture.value = {
    windowId: windowState.windowId,
    captureTarget: target,
    suppressClick: false,
    gesture: createFloatingBadgeGesture({
      pointerId: event.pointerId,
      startX: event.clientX,
      startY: event.clientY,
      windowX: windowState.x,
      windowY: windowState.y,
    }),
  };
};

const startResizing = (
  windowState: (typeof floatingWindows.value)[number],
  direction: ResizeDirection,
  event: PointerEvent,
) => {
  if (event.pointerType === 'mouse' && event.button !== 0) {
    return;
  }
  iform.bringFloatingToFront(windowState.windowId);
  const target = event.currentTarget as HTMLElement | null;
  target?.setPointerCapture?.(event.pointerId);
  resizing.value = {
    windowId: windowState.windowId,
    startWidth: windowState.width,
    startHeight: windowState.height,
    startX: event.clientX,
    startY: event.clientY,
    startLeft: windowState.x,
    startTop: windowState.y,
    pointerId: event.pointerId,
    direction,
    captureTarget: target,
  };
};

useEventListener(window, 'pointermove', (event: PointerEvent) => {
  if (badgeGesture.value) {
    if (event.pointerId !== badgeGesture.value.gesture.pointerId) {
      return;
    }
    if (event.pointerType === 'mouse' && event.buttons === 0) {
      resetPointerStateFor(badgeGesture.value.windowId);
      return;
    }
    event.preventDefault();
    const result = updateFloatingBadgeGesture(badgeGesture.value.gesture, event.clientX, event.clientY);
    if (result.dragActivated) {
      badgeGesture.value.suppressClick = true;
      const badgeRect = badgeGesture.value.captureTarget?.getBoundingClientRect();
      iform.updateFloatingPosition(
        badgeGesture.value.windowId,
        result.position.x,
        result.position.y,
        badgeRect ? { width: badgeRect.width, height: badgeRect.height } : undefined,
      );
    }
  } else if (dragging.value) {
    if (event.pointerId !== dragging.value.pointerId) {
      return;
    }
    if (event.pointerType === 'mouse' && event.buttons === 0) {
      resetPointerStateFor(dragging.value.windowId);
      return;
    }
    event.preventDefault();
    const x = event.clientX - dragging.value.offsetX;
    const y = event.clientY - dragging.value.offsetY;
    iform.updateFloatingPosition(dragging.value.windowId, x, y);
  } else if (resizing.value) {
    if (event.pointerId !== resizing.value.pointerId) {
      return;
    }
    if (event.pointerType === 'mouse' && event.buttons === 0) {
      resetPointerStateFor(resizing.value.windowId);
      return;
    }
    event.preventDefault();
    const deltaX = event.clientX - resizing.value.startX;
    const deltaY = event.clientY - resizing.value.startY;
    let width = resizing.value.startWidth;
    let height = resizing.value.startHeight;
    let x = resizing.value.startLeft;
    let y = resizing.value.startTop;
    const direction = resizing.value.direction;
    if (direction.includes('e')) {
      width = resizing.value.startWidth + deltaX;
    }
    if (direction.includes('s')) {
      height = resizing.value.startHeight + deltaY;
    }
    if (direction.includes('w')) {
      width = resizing.value.startWidth - deltaX;
      x = resizing.value.startLeft + deltaX;
    }
    if (direction.includes('n')) {
      height = resizing.value.startHeight - deltaY;
      y = resizing.value.startTop + deltaY;
    }
    iform.updateFloatingRect(resizing.value.windowId, { x, y, width, height });
  }
});

const clearPointerState = (event: PointerEvent) => {
  if (badgeGesture.value?.gesture.pointerId === event.pointerId) {
    const current = badgeGesture.value;
    current.captureTarget?.releasePointerCapture?.(event.pointerId);
    const result = finishFloatingBadgeGesture(current.gesture);
    badgeGesture.value = result.action === 'none'
      ? { ...current, captureTarget: null, suppressClick: true }
      : null;
    if (result.action === 'toggle') {
      iform.toggleFloatingMinimize(current.windowId);
    } else if (event.type === 'pointerup') {
      const state = iform.getFloatingState(current.windowId);
      const resource = getInternalResource(state?.formId || '');
      if (resource) {
        void requestTheaterFloatingTakeover({
          ...resource,
          presentation: {
            ...takeoverPresentation(state?.formId || ''),
            minimized: true,
            width: state?.width,
            height: state?.height,
          },
        }, event).then((accepted) => {
          if (accepted) closeFloating(current.windowId);
        });
      }
    }
  }
  if (dragging.value?.pointerId === event.pointerId) {
    const completed = event.type === 'pointerup' ? dragging.value : null;
    dragging.value.captureTarget?.releasePointerCapture?.(event.pointerId);
    dragging.value = null;
    if (completed) {
      const state = iform.getFloatingState(completed.windowId);
      const resource = getInternalResource(state?.formId || '');
      if (resource) {
        void requestTheaterFloatingTakeover({
          ...resource,
          presentation: {
            ...takeoverPresentation(state?.formId || ''),
            width: state?.width,
            height: state?.height,
          },
        }, event).then((accepted) => {
          if (accepted) closeFloating(completed.windowId);
        });
      }
    }
  }
  if (resizing.value?.pointerId === event.pointerId) {
    resizing.value?.captureTarget?.releasePointerCapture?.(event.pointerId);
    resizing.value = null;
  }
};

const resetPointerStateFor = (windowId?: string) => {
  if (badgeGesture.value && (!windowId || badgeGesture.value.windowId === windowId)) {
    badgeGesture.value.captureTarget?.releasePointerCapture?.(badgeGesture.value.gesture.pointerId);
    badgeGesture.value = null;
  }
  if (dragging.value && (!windowId || dragging.value.windowId === windowId)) {
    dragging.value.captureTarget?.releasePointerCapture?.(dragging.value.pointerId);
    dragging.value = null;
  }
  if (resizing.value && (!windowId || resizing.value.windowId === windowId)) {
    resizing.value.captureTarget?.releasePointerCapture?.(resizing.value.pointerId);
    resizing.value = null;
  }
};

useEventListener(window, 'pointerup', clearPointerState);
useEventListener(window, 'pointercancel', clearPointerState);
useEventListener(window, 'blur', () => resetPointerStateFor());
if (typeof document !== 'undefined') {
  useEventListener(document, 'lostpointercapture', (event: PointerEvent) => {
    if (dragging.value?.pointerId === event.pointerId) {
      resetPointerStateFor(dragging.value.windowId);
    }
    if (resizing.value?.pointerId === event.pointerId) {
      resetPointerStateFor(resizing.value.windowId);
    }
  }, { capture: true });
}

watch(floatingWindows, (windows) => {
  const activeIds = new Set(windows.map((item) => item.windowId));
  if (editing.value?.scope === 'iform') {
    const id = editing.value.id;
    if (!windows.some((item) => item.windowId === id && !item.minimized)) stopEdit('iform', id);
  }
  if (dragging.value && !activeIds.has(dragging.value.windowId)) {
    resetPointerStateFor(dragging.value.windowId);
  }
  if (resizing.value && !activeIds.has(resizing.value.windowId)) {
    resetPointerStateFor(resizing.value.windowId);
  }
});

onBeforeUnmount(() => {
  resetPointerStateFor();
  stopEdit('iform');
});

const toggleMinimize = (windowId: string) => {
  iform.toggleFloatingMinimize(windowId);
};

const onFloatingBadgeClick = (event: MouseEvent) => {
  if (badgeGesture.value?.suppressClick) {
    event.preventDefault();
    badgeGesture.value = null;
  }
};

const closeFloating = (windowId: string) => {
  resetPointerStateFor(windowId);
  manage.close(windowId);
};

const fitToViewport = (windowId: string) => {
  iform.fitFloatingToViewport(windowId);
};

const dockToPanel = async (windowId: string, formId: string) => {
  const form = resolveForm(formId);
  resetPointerStateFor(windowId);
  iform.openPanel(formId, {
    windowId,
    height: form?.defaultHeight,
    collapsed: form?.defaultCollapsed,
  });
  await nextTick();
  iform.closeFloating(windowId);
};
</script>

<style scoped>
.iform-floating {
  position: fixed;
  border-radius: 14px;
  border: none;
  box-shadow: none;
  overflow: hidden;
  display: flex;
  flex-direction: column;
  background: transparent;
  backdrop-filter: none;
}

.iform-floating__header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.4rem;
  padding: 0.25rem 0.45rem;
  cursor: move;
  touch-action: none;
  background: rgba(15, 23, 42, 0.55);
  color: #e2e8f0;
  border-radius: 12px 12px 0 0;
  min-width: 160px;
}

.iform-floating__title {
  display: inline-flex;
  align-items: center;
  gap: 0.3rem;
  font-size: 0.85rem;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  flex: 1;
  min-width: 0;
}

.iform-floating__title strong {
  font-weight: 600;
  max-width: 10rem;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.iform-floating__actions {
  display: flex;
  gap: 0.2rem;
}

.iform-floating__body {
  position: relative;
  flex: 1;
  padding: 0;
  background: transparent;
  transition: opacity 0.2s ease, height 0.2s ease, padding 0.2s ease;
}

.iform-floating__body.is-hidden {
  position: absolute;
  left: -9999px;
  top: -9999px;
  width: 1px;
  height: 1px;
  padding: 0;
  opacity: 0;
  pointer-events: none;
  overflow: hidden;
}

.iform-floating__banner {
  position: absolute;
  top: 0.6rem;
  left: 0.75rem;
  display: inline-flex;
  gap: 0.35rem;
  align-items: center;
  font-size: 0.78rem;
  padding: 0.2rem 0.6rem;
  border-radius: 9999px;
  background: rgba(248, 189, 71, 0.25);
  color: #fef3c7;
  z-index: 2;
}

.iform-floating__resize {
  position: absolute;
  right: 0.3rem;
  bottom: 0.3rem;
  cursor: nwse-resize;
  color: rgba(255, 255, 255, 0.8);
  touch-action: none;
}

.iform-floating__resize-handle {
  position: absolute;
  z-index: 3;
  touch-action: none;
}

.iform-floating__resize-handle.is-top {
  top: 0;
  left: 12px;
  right: 12px;
  height: 12px;
  cursor: ns-resize;
}

.iform-floating__resize-handle.is-right {
  top: 28px;
  right: 0;
  width: 12px;
  height: calc(100% - 40px);
  cursor: ew-resize;
}

.iform-floating__resize-handle.is-bottom {
  left: 12px;
  right: 12px;
  bottom: 0;
  height: 12px;
  cursor: ns-resize;
}

.iform-floating__resize-handle.is-left {
  top: 28px;
  left: 0;
  width: 12px;
  height: calc(100% - 40px);
  cursor: ew-resize;
}

.iform-floating__resize-handle.is-top-left {
  top: 0;
  left: 0;
  width: 18px;
  height: 18px;
  cursor: nwse-resize;
}

.iform-floating__resize-handle.is-top-right {
  top: 0;
  right: 0;
  width: 18px;
  height: 18px;
  cursor: nesw-resize;
}

.iform-floating__resize-handle.is-bottom-left {
  bottom: 0;
  left: 0;
  width: 18px;
  height: 18px;
  cursor: nesw-resize;
}

.iform-floating__resize-handle.is-bottom-right {
  bottom: 0;
  right: 0;
  width: 18px;
  height: 18px;
  cursor: nwse-resize;
}

.iform-floating.is-minimized {
  padding: 0;
  border: none;
  box-shadow: none;
  background: transparent;
  width: auto !important;
  height: auto !important;
  overflow: visible;
}

.iform-floating :deep(.iform-frame) {
  border: none;
  border-radius: 14px;
  background: transparent;
  box-shadow: none;
}

.iform-floating :deep(.iform-frame__iframe),
.iform-floating :deep(.iform-frame__html) {
  border-radius: 14px;
}

.iform-floating.is-minimal,
.iform-floating.is-frameless,
.iform-floating.is-bleeding,
.iform-floating.is-editing {
  overflow: visible;
}

.iform-floating.is-editing {
  --sc-web-edit-outline: block;
}

.iform-floating.is-minimal .iform-floating__body {
  border-radius: 10px;
}

.iform-floating.is-frameless,
.iform-floating.is-frameless :deep(.iform-frame),
.iform-floating.is-frameless :deep(.iform-frame__iframe),
.iform-floating.is-frameless :deep(.iform-frame__html),
.iform-floating.is-bleeding :deep(.iform-frame),
.iform-floating.is-bleeding :deep(.iform-frame__iframe),
.iform-floating.is-bleeding :deep(.iform-frame__html) {
  border-radius: 0;
}

.iform-floating.is-display {
  pointer-events: none;
}

.iform-floating.is-display .iform-floating__header {
  pointer-events: auto;
}

/* 标题栏和操作栏要高于越界画面，保证始终可操作。 */
.iform-floating.is-bleeding .iform-floating__header {
  position: relative;
  z-index: 4;
  background: rgba(15, 23, 42, 0.85);
}

.iform-floating__bar {
  position: absolute;
  z-index: 5;
  right: 0;
  bottom: 100%;
  box-sizing: border-box;
  display: flex;
  align-items: center;
  gap: 6px;
  max-width: 100%;
  height: 32px;
  padding: 0 4px 0 8px;
  border: 1px solid var(--sc-border-strong, rgba(15, 23, 42, 0.2));
  border-radius: 8px;
  background: var(--sc-bg-elevated, #ffffff);
  color: var(--sc-text-primary, #0f172a);
  cursor: move;
  touch-action: none;
  user-select: none;
  opacity: 0;
  pointer-events: none;
  transition: opacity 0.12s ease;
}

.iform-floating:hover > .iform-floating__bar,
.iform-floating.is-bar-open > .iform-floating__bar,
.iform-floating__bar:focus-within {
  opacity: 1;
  pointer-events: auto;
}

.iform-floating__bar-grip {
  flex: none;
  opacity: 0.6;
}

.iform-floating__bar-title {
  min-width: 0;
  overflow: hidden;
  font-size: 12px;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.iform-floating__bar-actions {
  display: inline-flex;
  flex: none;
}

.iform-floating__bar-actions button {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  padding: 0;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: inherit;
  cursor: pointer;
}

.iform-floating__bar-actions button:hover {
  background: var(--sc-bg-hover, rgba(15, 23, 42, 0.08));
}

.iform-floating__bar-actions button:focus-visible {
  outline: 2px solid var(--primary-color, #3388de);
  outline-offset: -2px;
}

.iform-floating__touch-grip {
  display: none;
}

@media (hover: none) {
  .iform-floating__touch-grip {
    position: absolute;
    z-index: 4;
    right: 0;
    bottom: 100%;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 44px;
    height: 28px;
    padding: 0;
    border: 1px solid var(--sc-border-strong, rgba(15, 23, 42, 0.2));
    border-radius: 8px 8px 0 0;
    background: var(--sc-bg-elevated, #ffffff);
    color: var(--sc-text-primary, #0f172a);
    opacity: 0.75;
    pointer-events: auto;
    touch-action: manipulation;
  }

  .iform-floating.is-bar-open > .iform-floating__touch-grip {
    display: none;
  }

  .iform-floating__bar {
    height: 44px;
  }

  .iform-floating__bar-actions button {
    width: 40px;
    height: 40px;
  }
}

.iform-floating-dock {
  position: fixed;
  z-index: 1900;
  top: 42%;
  right: 0;
}

.iform-floating__badge {
  box-sizing: border-box;
  min-width: 72px;
  max-width: calc(6em + 1.75rem);
  min-height: 48px;
  padding: 0.5rem 0.75rem;
  border-radius: 10px;
  border: 1px solid color-mix(in srgb, var(--primary-color, #3388de) 34%, var(--sc-border-mute, rgba(15, 23, 42, 0.12)) 66%);
  background: color-mix(in srgb, var(--primary-color, #3388de) 14%, var(--sc-bg-elevated, #ffffff) 86%);
  color: var(--sc-text-primary, #0f172a);
  font-weight: 600;
  font-size: 0.95rem;
  line-height: 1.25;
  display: flex;
  align-items: center;
  justify-content: center;
  text-align: center;
  cursor: pointer;
  touch-action: none;
  box-shadow: none;
  transition: background-color 0.15s ease, border-color 0.15s ease;
}

.iform-floating__badge-title {
  display: block;
  max-width: 6em;
  white-space: normal;
  overflow-wrap: anywhere;
  word-break: break-all;
}

.iform-floating__badge:hover {
  border-color: color-mix(in srgb, var(--primary-color, #3388de) 52%, var(--sc-border-strong, rgba(15, 23, 42, 0.2)) 48%);
  background: color-mix(in srgb, var(--primary-color, #3388de) 20%, var(--sc-bg-elevated, #ffffff) 80%);
}
</style>
