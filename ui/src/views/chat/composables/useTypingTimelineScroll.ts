import { onBeforeUnmount, watch, type Ref } from 'vue';

export interface TypingTimelineScrollOptions {
  containerRef: Ref<HTMLElement | null>;
  /** 融合模式且处于实时窗口时启用。 */
  enabled: Ref<boolean>;
  /** 预览在消息流中的位置签名；变化表示有预览插入、移除或换位。 */
  layoutSignature: Ref<string>;
  /** 本次变化后是否保持跟随底部（原本跟随底部或显式跟随设置要求）。 */
  shouldFollowBottom: (changedKeys: ReadonlySet<string>) => boolean;
}

interface ReadingAnchor {
  el: HTMLElement;
  top: number;
}

/**
 * 融合模式下按预览行处理高度变化：跟随底部时贴底，否则保持视口内第一条正式消息；
 * 视口全在草稿内时回退到可见草稿。按锚点实际位移修正，避免重复补偿原生滚动锚定。
 */
export const useTypingTimelineScroll = (options: TypingTimelineScrollOptions) => {
  const { containerRef, enabled, layoutSignature, shouldFollowBottom } = options;
  const rowEls = new Map<string, HTMLElement>();
  const rowKeys = new WeakMap<Element, string>();
  let resizeObserver: ResizeObserver | null = null;
  let anchor: ReadingAnchor | null = null;
  let scrollContainer: HTMLElement | null = null;

  const captureAnchor = () => {
    anchor = null;
    const container = containerRef.value;
    if (!container || !enabled.value) {
      return;
    }
    const { top: containerTop, bottom: containerBottom } = container.getBoundingClientRect();
    const rows = container.querySelectorAll<HTMLElement>(':scope > [data-message-id]');
    let low = 0;
    let high = rows.length - 1;
    let found = -1;
    while (low <= high) {
      const mid = (low + high) >> 1;
      if (rows[mid].getBoundingClientRect().bottom > containerTop + 1) {
        found = mid;
        high = mid - 1;
      } else {
        low = mid + 1;
      }
    }
    if (found >= 0) {
      const rect = rows[found].getBoundingClientRect();
      if (rect.top < containerBottom) {
        anchor = { el: rows[found], top: rect.top - containerTop };
        return;
      }
    }
    // 长草稿可能占满视口，此时下方尚不可见的正式消息不能充当阅读锚点。
    rowEls.forEach((el) => {
      if (!el.isConnected || !container.contains(el)) return;
      const rect = el.getBoundingClientRect();
      if (rect.bottom > containerTop + 1 && rect.top < containerBottom
        && (!anchor || rect.top - containerTop < anchor.top)) {
        anchor = { el, top: rect.top - containerTop };
      }
    });
  };

  const applyLayoutChange = (changedKeys: ReadonlySet<string>) => {
    const container = containerRef.value;
    if (!container || !enabled.value) {
      return;
    }
    if (shouldFollowBottom(changedKeys)) {
      container.scrollTop = container.scrollHeight;
    } else if (anchor && anchor.el.isConnected && container.contains(anchor.el)) {
      const delta = anchor.el.getBoundingClientRect().top - container.getBoundingClientRect().top - anchor.top;
      if (Math.abs(delta) >= 1) {
        container.scrollTop += delta;
      }
    }
    captureAnchor();
  };

  const ensureResizeObserver = () => {
    if (resizeObserver || typeof ResizeObserver === 'undefined') {
      return resizeObserver;
    }
    // ResizeObserver 回调位于布局之后、绘制之前，同一帧内所有预览行的高度变化合并处理一次。
    resizeObserver = new ResizeObserver((entries) => {
      const changed = new Set<string>();
      entries.forEach((entry) => {
        const key = rowKeys.get(entry.target);
        if (key) {
          changed.add(key);
        }
      });
      if (changed.size) {
        applyLayoutChange(changed);
      }
    });
    rowEls.forEach((el) => resizeObserver?.observe(el));
    return resizeObserver;
  };

  const registerTypingTimelineRow = (el: HTMLElement | null, key: string) => {
    const previous = rowEls.get(key);
    if (previous && previous !== el) {
      resizeObserver?.unobserve(previous);
      rowEls.delete(key);
    }
    if (!el) {
      return;
    }
    if (previous === el) {
      return;
    }
    rowEls.set(key, el);
    rowKeys.set(el, key);
    if (enabled.value) {
      ensureResizeObserver()?.observe(el);
    }
  };

  const onContainerScroll = () => {
    captureAnchor();
  };

  const detachScrollListener = () => {
    scrollContainer?.removeEventListener('scroll', onContainerScroll);
    scrollContainer = null;
  };

  const teardown = () => {
    detachScrollListener();
    resizeObserver?.disconnect();
    resizeObserver = null;
    anchor = null;
  };

  watch(
    [enabled, containerRef],
    ([isEnabled, container]) => {
      if (!isEnabled || !container) {
        teardown();
        return;
      }
      if (scrollContainer !== container) {
        detachScrollListener();
        container.addEventListener('scroll', onContainerScroll, { passive: true });
        scrollContainer = container;
      }
      ensureResizeObserver();
      captureAnchor();
    },
    { immediate: true, flush: 'post' },
  );

  // 插入或移除预览前记下阅读锚点，DOM 更新后按锚点修正。
  watch(layoutSignature, () => {
    captureAnchor();
  }, { flush: 'pre' });
  watch(layoutSignature, (next, prev) => {
    if (next === prev) {
      return;
    }
    const positions = (signature: string) => new Map(signature.split('|').filter(Boolean).map((item) => {
      const separator = item.indexOf('@');
      return [item.slice(0, separator), item.slice(separator + 1)] as const;
    }));
    const before = positions(prev);
    const after = positions(next);
    const changed = new Set([...before.keys(), ...after.keys()].filter((key) => (
      before.get(key) !== after.get(key)
    )));
    applyLayoutChange(changed);
  }, { flush: 'post' });

  onBeforeUnmount(() => {
    teardown();
    rowEls.clear();
  });

  return {
    registerTypingTimelineRow,
  };
};
