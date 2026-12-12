import { onBeforeUnmount, watch, type Ref } from 'vue';
import { useEventListener } from '@vueuse/core';

// 选择弹窗打开或已有悄悄话接收人时，长按聊天面板唤起轮盘；短按保持原有交互。

export const WHISPER_WHEEL_TRIGGER_SLOP_PX = 6;
export const WHISPER_WHEEL_TRIGGER_TOUCH_SLOP_PX = 10;
export const WHISPER_WHEEL_TRIGGER_LONG_PRESS_MS = 450;
const CLICK_AFTER_UP_MS = 600;

export interface WhisperWheelTriggerInfo {
  pointerId: number;
  pointerType: string;
  clientX: number;
  clientY: number;
  composerWasFocused: boolean;
}

interface UseWhisperWheelTriggerOptions {
  /** 聊天面板宿主，包含消息、输入区及原有对象选择弹窗。 */
  hosts: Array<Ref<HTMLElement | null>>;
  /** 频道或接收人变化时，中止尚未完成的长按。 */
  context: () => string;
  /** 是否允许唤起（正在选择或准备发送悄悄话、有发送资格、无冲突操作）。 */
  canTrigger: () => boolean;
  isComposerFocused: () => boolean;
  onTrigger: (info: WhisperWheelTriggerInfo) => void;
}

interface TrackedPress {
  pointerId: number;
  pointerType: string;
  host: HTMLElement;
  startX: number;
  startY: number;
  context: string;
  scrollTop: number;
  scrollLeft: number;
  composerWasFocused: boolean;
  fired: boolean;
}

const hasTextSelection = () => {
  if (typeof window === 'undefined') {
    return false;
  }
  const selection = window.getSelection?.();
  return Boolean(selection && !selection.isCollapsed && selection.toString().length > 0);
};

/** 点击是否落在元素自身的滚动条上（滚动条区域不属于内容区）。 */
export const isPointOnScrollbar = (element: HTMLElement, clientX: number, clientY: number) => {
  const rect = element.getBoundingClientRect();
  const contentRight = rect.left + element.clientLeft + element.clientWidth;
  const contentBottom = rect.top + element.clientTop + element.clientHeight;
  return clientX >= contentRight || clientY >= contentBottom;
};

export function useWhisperWheelTrigger(options: UseWhisperWheelTriggerOptions) {
  let tracked: TrackedPress | null = null;
  let timer: ReturnType<typeof setTimeout> | null = null;
  let suppressClickUntil = 0;
  let detachSequence: (() => void) | null = null;

  const endSequence = () => {
    if (timer !== null) {
      clearTimeout(timer);
      timer = null;
    }
    tracked?.host.removeAttribute('data-sc-whisper-wheel-press');
    detachSequence?.();
    detachSequence = null;
    tracked = null;
  };

  const handleWindowPointerMove = (event: PointerEvent) => {
    if (!tracked || tracked.fired || event.pointerId !== tracked.pointerId) {
      return;
    }
    const slop = tracked.pointerType === 'mouse' ? WHISPER_WHEEL_TRIGGER_SLOP_PX : WHISPER_WHEEL_TRIGGER_TOUCH_SLOP_PX;
    if (Math.hypot(event.clientX - tracked.startX, event.clientY - tracked.startY) > slop) {
      endSequence();
    }
  };

  const handleWindowPointerDown = (event: PointerEvent) => {
    // 新的有意点击不受上一次长按的合成 click 抑制影响。
    suppressClickUntil = 0;
    // 序列进行中出现另一个指针：多指操作，不算点击。
    if (tracked && event.pointerId !== tracked.pointerId) {
      endSequence();
    }
  };

  const handleWindowPointerUp = (event: PointerEvent) => {
    const press = tracked;
    if (!press || event.pointerId !== press.pointerId) {
      return;
    }
    if (press.fired) {
      suppressClickUntil = Date.now() + CLICK_AFTER_UP_MS;
    }
    endSequence();
  };

  const handleWindowPointerCancel = (event: PointerEvent) => {
    if (tracked && event.pointerId === tracked.pointerId) {
      endSequence();
      suppressClickUntil = 0;
    }
  };

  const handleInterruption = () => {
    endSequence();
    suppressClickUntil = 0;
  };

  const handleVisibilityChange = () => {
    if (typeof document !== 'undefined' && document.hidden) {
      handleInterruption();
    }
  };

  const handleSelectionChange = () => {
    if (tracked && !tracked.fired && hasTextSelection()) {
      endSequence();
    }
  };

  const handleHostScroll = () => {
    if (tracked && !tracked.fired) {
      endSequence();
    }
  };

  const handleTouchMove = (event: TouchEvent) => {
    if (tracked?.fired && event.cancelable) {
      // 原始触点仍可能被消息节点隐式捕获，轮盘接管后阻止滚动和滑动回复。
      event.preventDefault();
      event.stopPropagation();
    }
  };

  const handleContextMenu = (event: Event) => {
    if (tracked) {
      event.preventDefault();
      event.stopImmediatePropagation();
    }
  };

  const handleSelectStart = (event: Event) => {
    if (tracked?.fired) {
      handleContextMenu(event);
    }
  };

  const attachSequence = (host: HTMLElement) => {
    window.addEventListener('pointermove', handleWindowPointerMove, { passive: true });
    window.addEventListener('pointerup', handleWindowPointerUp, true);
    window.addEventListener('pointercancel', handleWindowPointerCancel, true);
    window.addEventListener('blur', handleInterruption);
    window.addEventListener('touchmove', handleTouchMove, { capture: true, passive: false });
    window.addEventListener('contextmenu', handleContextMenu, true);
    window.addEventListener('dragstart', handleContextMenu, true);
    window.addEventListener('selectstart', handleSelectStart, true);
    document.addEventListener('visibilitychange', handleVisibilityChange);
    document.addEventListener('selectionchange', handleSelectionChange);
    host.addEventListener('scroll', handleHostScroll, { capture: true, passive: true });
    return () => {
      window.removeEventListener('pointermove', handleWindowPointerMove);
      window.removeEventListener('pointerup', handleWindowPointerUp, true);
      window.removeEventListener('pointercancel', handleWindowPointerCancel, true);
      window.removeEventListener('blur', handleInterruption);
      window.removeEventListener('touchmove', handleTouchMove, true);
      window.removeEventListener('contextmenu', handleContextMenu, true);
      window.removeEventListener('dragstart', handleContextMenu, true);
      window.removeEventListener('selectstart', handleSelectStart, true);
      document.removeEventListener('visibilitychange', handleVisibilityChange);
      document.removeEventListener('selectionchange', handleSelectionChange);
      host.removeEventListener('scroll', handleHostScroll, true);
    };
  };

  const handleHostPointerDown = (event: PointerEvent) => {
    if (tracked) {
      // 新序列开始而旧序列未结束（异常），直接作废。
      endSequence();
      return;
    }
    const host = event.currentTarget as HTMLElement | null;
    const target = event.target;
    if (
      !host
      || !event.isPrimary
      || event.button !== 0
      || event.ctrlKey || event.shiftKey || event.altKey || event.metaKey
      || !(target instanceof Element)
      || !host.contains(target)
      || isPointOnScrollbar(host, event.clientX, event.clientY)
      || hasTextSelection()
      || !options.canTrigger()
    ) {
      return;
    }
    tracked = {
      pointerId: event.pointerId,
      pointerType: event.pointerType || 'mouse',
      host,
      startX: event.clientX,
      startY: event.clientY,
      context: options.context(),
      scrollTop: host.scrollTop,
      scrollLeft: host.scrollLeft,
      composerWasFocused: options.isComposerFocused(),
      fired: false,
    };
    // 优先于消息正文/头像原有的 pointerdown 长按计时器；短按 click 仍正常冒泡。
    event.stopPropagation();
    if (event.pointerType === 'touch') {
      host.setAttribute('data-sc-whisper-wheel-press', 'touch');
    }
    detachSequence = attachSequence(host);
    const press = tracked;
    timer = setTimeout(() => {
      timer = null;
      if (tracked !== press) {
        return;
      }
      if (
        !options.canTrigger()
        || options.context() !== press.context
        || press.host.scrollTop !== press.scrollTop
        || press.host.scrollLeft !== press.scrollLeft
        || hasTextSelection()
      ) {
        endSequence();
        return;
      }
      press.fired = true;
      press.host.setAttribute('data-sc-whisper-wheel-press', press.pointerType);
      options.onTrigger({
        pointerId: press.pointerId,
        pointerType: press.pointerType,
        clientX: press.startX,
        clientY: press.startY,
        composerWasFocused: press.composerWasFocused,
      });
    }, WHISPER_WHEEL_TRIGGER_LONG_PRESS_MS);
  };

  const handleClick = (event: MouseEvent) => {
    if (!suppressClickUntil || Date.now() > suppressClickUntil || event.detail === 0) {
      return;
    }
    suppressClickUntil = 0;
    event.preventDefault();
    event.stopImmediatePropagation();
  };

  for (const host of options.hosts) {
    useEventListener(host, 'pointerdown', handleHostPointerDown, { capture: true, passive: true });
  }
  useEventListener(window, 'pointerdown', handleWindowPointerDown, { capture: true, passive: true });
  useEventListener(window, 'click', handleClick, { capture: true });
  watch([options.canTrigger, options.context], () => {
    if (tracked && !tracked.fired) {
      endSequence();
    }
  }, { flush: 'sync' });

  const reset = () => {
    endSequence();
    suppressClickUntil = 0;
  };

  onBeforeUnmount(reset);

  return { reset };
}
