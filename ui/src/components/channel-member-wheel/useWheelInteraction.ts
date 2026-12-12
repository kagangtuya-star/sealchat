import { computed, onBeforeUnmount, onMounted, ref, watch, type Ref } from 'vue';
import { useMediaQuery } from '@vueuse/core';
import type { ChannelMemberWheelItem, ChannelMemberWheelProps, WheelCancelReason, WheelConfirmPayload, WheelMode } from './types';
import {
  WHEEL_COMMIT_MIN_SLOTS,
  WHEEL_TAP_SLOP_PX,
  computeWheelLayout,
  isOutsideWheelRing,
  nearestEquivalentPosition,
  nearestWheelIndex,
  normalizeWheelPosition,
  projectWheelDragSlots,
} from './wheelModel';

export function useWheelInteraction(
  props: Readonly<ChannelMemberWheelProps>,
  canvasSize: Ref<{ width: number; height: number }>,
  emit: {
    (event: 'confirm', payload: WheelConfirmPayload): void;
    (event: 'cancel', reason: WheelCancelReason): void;
  },
) {
  const rootRef = ref<HTMLElement | null>(null);
  const canvasRef = ref<HTMLElement | null>(null);
  const listboxRef = ref<HTMLElement | null>(null);

  const reducedMotion = useMediaQuery('(prefers-reduced-motion: reduce)');
  const coarsePointer = typeof window !== 'undefined' && typeof window.matchMedia === 'function'
    ? window.matchMedia('(pointer: coarse)').matches
    : false;

  const mode = ref<WheelMode>(props.selectionMode === 'multiple' ? 'multi' : 'single');
  const position = ref(0);
  const pendingIds = ref<string[]>(props.selectedIds.slice());
  const dragging = ref(false);
  const committing = ref(false);
  // 仅在键盘操作后显示焦点框，指针操作时由固定焦点标记表达焦点。
  const keyboardActive = ref(false);
  const openedAt = typeof performance !== 'undefined' ? performance.now() : Date.now();

  type WheelAction = 'multi' | 'single' | 'apply';
  type WheelEntry =
    | { key: string; kind: 'candidate'; candidate: ChannelMemberWheelItem }
    | { key: string; kind: 'action'; action: WheelAction; displayName: string };

  const wheelEntries = computed<WheelEntry[]>(() => {
    if (!props.candidates.length) return [];
    const entries: WheelEntry[] = props.candidates.map(candidate => ({
      key: `user:${candidate.id}`, kind: 'candidate', candidate,
    }));
    if (mode.value === 'multi') {
      entries.push({ key: 'action:apply', kind: 'action', action: 'apply', displayName: `完成 ${pendingIds.value.length} 人` });
    }
    if (props.selectionMode !== 'switchable') return entries;
    if (mode.value === 'single') {
      entries.push({ key: 'action:multi', kind: 'action', action: 'multi', displayName: '多选' });
    } else {
      entries.push({ key: 'action:single', kind: 'action', action: 'single', displayName: '返回单选' });
    }
    return entries;
  });
  const candidateCount = computed(() => props.candidates.length);
  const count = computed(() => wheelEntries.value.length);
  const layout = computed(() => computeWheelLayout({
    width: canvasSize.value.width,
    height: canvasSize.value.height,
    count: count.value,
    coarsePointer,
  }));

  const appliedSet = computed(() => new Set(props.selectedIds));
  const pendingSet = computed(() => new Set(pendingIds.value));
  const focusIndex = computed(() => nearestWheelIndex(position.value, count.value));
  const focusedEntry = computed(() => wheelEntries.value[focusIndex.value] || null);
  const focused = computed(() => focusedEntry.value?.kind === 'candidate' ? focusedEntry.value.candidate : null);
  const focusedAction = computed(() => focusedEntry.value?.kind === 'action' ? focusedEntry.value : null);
  const candidatesReady = computed(() => props.status === 'ready' && candidateCount.value > 0);

  const multiApplyDisabled = computed(() => !candidatesReady.value || pendingIds.value.length === 0 || committing.value);

  // ---- 动画 ----
  let animationFrame = 0;
  let animationTarget = 0;
  let lastFrameAt = 0;

  const stopAnimation = () => {
    if (animationFrame && typeof cancelAnimationFrame === 'function') {
      cancelAnimationFrame(animationFrame);
    }
    animationFrame = 0;
  };

  const settlePosition = () => {
    const total = count.value;
    if (total > 0) {
      position.value = normalizeWheelPosition(position.value, total);
    }
    animationTarget = position.value;
  };

  const animationStep = (timestamp: number) => {
    const elapsed = Math.min(64, Math.max(0, timestamp - lastFrameAt));
    lastFrameAt = timestamp;
    const factor = 1 - Math.exp(-elapsed / 70);
    const next = position.value + (animationTarget - position.value) * factor;
    if (Math.abs(animationTarget - next) < 0.002) {
      position.value = animationTarget;
      animationFrame = 0;
      settlePosition();
      return;
    }
    position.value = next;
    animationFrame = requestAnimationFrame(animationStep);
  };

  const animateTo = (target: number) => {
    animationTarget = target;
    if (reducedMotion.value || typeof requestAnimationFrame !== 'function') {
      stopAnimation();
      position.value = target;
      settlePosition();
      return;
    }
    if (!animationFrame) {
      lastFrameAt = typeof performance !== 'undefined' ? performance.now() : Date.now();
      animationFrame = requestAnimationFrame(animationStep);
    }
  };

  const stepBy = (delta: number) => {
    if (count.value <= 0 || committing.value) {
      return;
    }
    const base = animationFrame ? Math.round(animationTarget) : Math.round(position.value);
    animateTo(base + delta);
  };

  const focusCandidateIndex = (index: number, animate: boolean) => {
    if (index < 0 || index >= count.value) {
      return;
    }
    const target = nearestEquivalentPosition(index, animationFrame ? animationTarget : position.value, count.value);
    if (animate) {
      animateTo(target);
    } else {
      stopAnimation();
      position.value = target;
      settlePosition();
    }
  };

  // ---- 焦点与候选同步（按稳定用户 ID） ----
  let focusedKeyMemo: string | null = null;
  let initialFocusPlaced = false;

  const placeInitialFocus = () => {
    if (initialFocusPlaced || count.value === 0) {
      return;
    }
    initialFocusPlaced = true;
    const index = props.candidates.findIndex((candidate) => props.selectedIds.includes(candidate.id));
    focusCandidateIndex(index >= 0 ? index : 0, false);
  };

  // 候选重排时，先用上一帧的成员 ID 恢复位置，再记录渲染后的焦点。
  watch(focusedEntry, (entry) => {
    if (entry) {
      focusedKeyMemo = entry.key;
    }
  }, { immediate: true, flush: 'post' });

  watch(
    () => wheelEntries.value.map(entry => entry.key).join('\u0001'),
    (ids, previousIds) => {
      if (ids === previousIds) {
        return;
      }
      if (!initialFocusPlaced) {
        placeInitialFocus();
        return;
      }
      const total = count.value;
      if (total === 0) {
        abortDrag();
        stopAnimation();
        position.value = 0;
        animationTarget = 0;
        return;
      }
      const memoIndex = focusedKeyMemo
        ? wheelEntries.value.findIndex(entry => entry.key === focusedKeyMemo)
        : -1;
      if (memoIndex < 0) {
        // 焦点成员已失效：中止拖动，就近落到仍存在的位置，不产生确认。
        abortDrag();
      }
      stopAnimation();
      const fallbackIndex = Math.min(total - 1, Math.max(0, Math.round(normalizeWheelPosition(position.value, total))));
      position.value = memoIndex >= 0 ? memoIndex : fallbackIndex;
      settlePosition();
      if (dragState) {
        dragState.startPosition = position.value;
        dragState.maxExcursion = 0;
      }
    },
  );

  // ---- 拖动与点按 ----
  interface DragState {
    pointerId: number;
    pointerType: string;
    startX: number;
    startY: number;
    lastX: number;
    lastY: number;
    path: number;
    startPosition: number;
    maxExcursion: number;
    moved: boolean;
    targetKind: 'item' | 'detail' | 'mask' | 'ring';
    itemId: string | null;
    canvasLeft: number;
    canvasTop: number;
    fromTrigger: boolean;
  }

  let dragState: DragState | null = null;
  let multiPointerBlocked = false;
  const activePointers = new Set<number>();
  let detachDragListeners: (() => void) | null = null;

  const removeDragListeners = () => {
    detachDragListeners?.();
    detachDragListeners = null;
  };

  const abortDrag = () => {
    if (!dragState) {
      return;
    }
    const startPosition = dragState.startPosition;
    dragState = null;
    dragging.value = false;
    removeDragListeners();
    // 放弃本次预选：回到拖动前的位置。
    if (count.value > 0) {
      animateTo(nearestEquivalentPosition(nearestWheelIndex(startPosition, count.value), position.value, count.value));
    }
  };

  const toggleMultiCandidate = (id: string) => {
    const next = pendingIds.value.slice();
    const index = next.indexOf(id);
    if (index >= 0) {
      next.splice(index, 1);
    } else {
      next.push(id);
    }
    pendingIds.value = next;
  };

  const confirmSingle = (id: string) => {
    if (committing.value || !candidatesReady.value) {
      return;
    }
    const index = props.candidates.findIndex((candidate) => candidate.id === id);
    if (index < 0) {
      return;
    }
    committing.value = true;
    focusCandidateIndex(index, true);
    emit('confirm', { mode: 'single', ids: [id] });
  };

  const confirmMulti = () => {
    if (multiApplyDisabled.value) {
      return;
    }
    committing.value = true;
    emit('confirm', { mode: 'multi', ids: pendingIds.value.slice() });
  };

  const actOnEntry = (entry: WheelEntry | null) => {
    if (!entry || committing.value) {
      return;
    }
    if (entry.kind === 'action') {
      if (entry.action === 'apply') confirmMulti();
      else setMode(entry.action);
      return;
    }
    if (mode.value === 'single') {
      confirmSingle(entry.candidate.id);
      return;
    }
    if (candidatesReady.value) {
      toggleMultiCandidate(entry.candidate.id);
    }
  };

  const actOnFocused = () => actOnEntry(focusedEntry.value);

  const resolveTargetKind = (event: PointerEvent, canvasLeft: number, canvasTop: number) => {
    const element = event.target instanceof Element ? event.target : null;
    const itemEl = element?.closest('[data-wheel-item]') as HTMLElement | null;
    if (itemEl) {
      return { kind: 'item' as const, itemId: itemEl.dataset.wheelItem || null };
    }
    if (element?.closest('[data-wheel-detail]')) {
      return { kind: 'detail' as const, itemId: null };
    }
    const x = event.clientX - canvasLeft;
    const y = event.clientY - canvasTop;
    if (isOutsideWheelRing(layout.value, x, y)) {
      return { kind: 'mask' as const, itemId: null };
    }
    return { kind: 'ring' as const, itemId: null };
  };

  const handleDragMove = (event: PointerEvent) => {
    const state = dragState;
    if (!state || event.pointerId !== state.pointerId || committing.value) {
      return;
    }
    const dx = event.clientX - state.lastX;
    const dy = event.clientY - state.lastY;
    state.lastX = event.clientX;
    state.lastY = event.clientY;
    state.path += Math.hypot(dx, dy);
    if (!state.moved && Math.hypot(event.clientX - state.startX, event.clientY - state.startY) <= WHEEL_TAP_SLOP_PX) {
      return;
    }
    if (!state.moved) {
      state.moved = true;
      dragging.value = true;
      stopAnimation();
    }
    if (count.value <= 1) {
      return;
    }
    const slots = projectWheelDragSlots(
      layout.value,
      event.clientX - state.canvasLeft,
      event.clientY - state.canvasTop,
      dx,
      dy,
    );
    position.value += slots;
    animationTarget = position.value;
    state.maxExcursion = Math.max(state.maxExcursion, Math.abs(position.value - state.startPosition));
    if (event.cancelable) {
      event.preventDefault();
    }
  };

  const handleDragEnd = (event: PointerEvent) => {
    const state = dragState;
    if (!state || event.pointerId !== state.pointerId) {
      return;
    }
    dragState = null;
    dragging.value = false;
    removeDragListeners();
    if (committing.value) {
      return;
    }
    const total = count.value;
    if (state.moved) {
      if (total <= 0) {
        return;
      }
      const nearest = nearestWheelIndex(position.value, total);
      if (state.maxExcursion < WHEEL_COMMIT_MIN_SLOTS) {
        // 短距离抖动：回到原位，不确认。
        animateTo(nearestEquivalentPosition(nearestWheelIndex(state.startPosition, total), position.value, total));
        return;
      }
      // 松手瞬间确定吸附目标；之后的吸附动画不再影响已确定的对象。
      const decided = wheelEntries.value[nearest];
      animateTo(nearestEquivalentPosition(nearest, position.value, total));
      if (decided) {
        actOnEntry(decided);
      }
      return;
    }
    // 唤起长按直接松手只保留轮盘，不点选遮罩、中心或指针下方的成员。
    if (state.fromTrigger) {
      return;
    }
    // 点按
    switch (state.targetKind) {
      case 'item': {
        const index = wheelEntries.value.findIndex(entry => entry.key === state.itemId);
        if (index < 0) {
          return;
        }
        focusCandidateIndex(index, true);
        actOnEntry(wheelEntries.value[index]);
        return;
      }
      case 'detail':
        actOnFocused();
        return;
      case 'mask': {
        const now = typeof performance !== 'undefined' ? performance.now() : Date.now();
        // 双击唤起时的第二次点按不应立即关闭。
        if (now - openedAt > 320) {
          emit('cancel', 'mask');
        }
        return;
      }
      default:
    }
  };

  const handleDragCancel = (event: PointerEvent) => {
    if (dragState && event.pointerId === dragState.pointerId) {
      abortDrag();
    }
  };

  const handleGlobalPointerRelease = (event: PointerEvent) => {
    activePointers.delete(event.pointerId);
    if (activePointers.size === 0) {
      multiPointerBlocked = false;
    }
  };

  const beginDrag = (
    pointer: Pick<PointerEvent, 'pointerId' | 'pointerType' | 'clientX' | 'clientY'>,
    targetKind: DragState['targetKind'],
    itemId: string | null,
    fromTrigger: boolean,
  ) => {
    const canvas = canvasRef.value;
    if (!canvas) {
      return;
    }
    const rect = canvas.getBoundingClientRect();
    dragState = {
      pointerId: pointer.pointerId,
      pointerType: pointer.pointerType || 'mouse',
      startX: pointer.clientX,
      startY: pointer.clientY,
      lastX: pointer.clientX,
      lastY: pointer.clientY,
      path: 0,
      startPosition: animationFrame ? animationTarget : position.value,
      maxExcursion: 0,
      moved: false,
      targetKind,
      itemId,
      canvasLeft: rect.left,
      canvasTop: rect.top,
      fromTrigger,
    };
    focusWheel();
    window.addEventListener('pointermove', handleDragMove, { passive: false });
    window.addEventListener('pointerup', handleDragEnd, true);
    window.addEventListener('pointercancel', handleDragCancel, true);
    detachDragListeners = () => {
      window.removeEventListener('pointermove', handleDragMove);
      window.removeEventListener('pointerup', handleDragEnd, true);
      window.removeEventListener('pointercancel', handleDragCancel, true);
    };
  };

  const handleRootPointerDown = (event: PointerEvent) => {
    activePointers.add(event.pointerId);
    keyboardActive.value = false;
    if (committing.value) {
      return;
    }
    if (dragState && dragState.pointerId !== event.pointerId) {
      // 多指：放弃本次预选，直到所有手指抬起。
      abortDrag();
      multiPointerBlocked = true;
      return;
    }
    if (multiPointerBlocked || !event.isPrimary || (event.pointerType === 'mouse' && event.button !== 0)) {
      return;
    }
    const canvas = canvasRef.value;
    if (!canvas) {
      return;
    }
    const rect = canvas.getBoundingClientRect();
    const { kind, itemId } = resolveTargetKind(event, rect.left, rect.top);
    if (event.pointerType === 'mouse') {
      // 防止拖动产生文本选择；触屏由 touch-action 控制。
      event.preventDefault();
    }
    beginDrag(event, kind, itemId, false);
  };

  // 拖动/点按全部由指针序列处理，吞掉随后的合成 click，防止二次确认或穿透。
  const handleRootClickCapture = (event: MouseEvent) => {
    const element = event.target instanceof Element ? event.target : null;
    if (element?.closest('button')) {
      return;
    }
    event.preventDefault();
    event.stopPropagation();
  };

  // ---- 滚轮：只浏览，从不自动确认 ----
  let wheelAccumulator = 0;
  let wheelLastAt = 0;
  // 鼠标滚轮一格（通常 ≥ 50px）只移动一位；触控板的小增量累积到阈值再移动。
  const WHEEL_NOTCH_PX = 50;
  const WHEEL_SMOOTH_STEP_PX = 80;

  const handleWheel = (event: WheelEvent) => {
    if (event.ctrlKey) {
      return;
    }
    if (event.defaultPrevented) {
      // 已被其他全局滚轮功能（发言身份滚轮）消费。
      return;
    }
    event.preventDefault();
    if (committing.value || dragState || count.value <= 1) {
      return;
    }
    const now = Date.now();
    if (now - wheelLastAt > 220) {
      wheelAccumulator = 0;
    }
    wheelLastAt = now;
    const unit = event.deltaMode === 1 ? 40 : (event.deltaMode === 2 ? 400 : 1);
    const raw = Math.abs(event.deltaX) > Math.abs(event.deltaY) ? event.deltaX : event.deltaY;
    const delta = raw * unit;
    if (!delta) {
      return;
    }
    if (Math.abs(delta) >= WHEEL_NOTCH_PX) {
      wheelAccumulator = 0;
      stepBy(Math.sign(delta));
      return;
    }
    if (Math.sign(delta) !== Math.sign(wheelAccumulator)) {
      wheelAccumulator = 0;
    }
    wheelAccumulator += delta;
    if (Math.abs(wheelAccumulator) >= WHEEL_SMOOTH_STEP_PX) {
      const direction = Math.sign(wheelAccumulator);
      wheelAccumulator = 0;
      stepBy(direction);
    }
  };

  // ---- 键盘 ----
  const focusableElements = () => {
    const root = rootRef.value;
    if (!root) {
      return [] as HTMLElement[];
    }
    return Array.from(root.querySelectorAll<HTMLElement>('[data-wheel-focusable]'))
      .filter((element) => !(element as HTMLButtonElement).disabled);
  };

  const handleKeydown = (event: KeyboardEvent) => {
    if (event.isComposing) {
      return;
    }
    const targetIsButton = event.target instanceof HTMLElement && event.target.tagName === 'BUTTON';
    let handled = true;
    switch (event.key) {
      case 'Escape':
        emit('cancel', 'escape');
        break;
      case 'Tab': {
        const elements = focusableElements();
        if (elements.length) {
          const current = elements.indexOf(document.activeElement as HTMLElement);
          const next = event.shiftKey
            ? (current <= 0 ? elements.length - 1 : current - 1)
            : (current < 0 || current >= elements.length - 1 ? 0 : current + 1);
          elements[next]?.focus({ preventScroll: true });
        }
        break;
      }
      case 'ArrowLeft':
      case 'ArrowUp':
        if (targetIsButton) { handled = false; break; }
        stepBy(-1);
        break;
      case 'ArrowRight':
      case 'ArrowDown':
        if (targetIsButton) { handled = false; break; }
        stepBy(1);
        break;
      case 'Enter':
        if (targetIsButton) { handled = false; break; }
        if (event.repeat) { break; }
        actOnFocused();
        break;
      case ' ':
        if (targetIsButton) { handled = false; break; }
        actOnFocused();
        break;
      default:
        handled = false;
    }
    if (handled) {
      keyboardActive.value = true;
      event.preventDefault();
      event.stopPropagation();
    }
  };

  const setMode = (next: WheelMode) => {
    if (committing.value || mode.value === next) {
      return;
    }
    // 切换模式只改变交互方式，不改动本地勾选。
    mode.value = next;
    const index = props.candidates.findIndex(candidate => pendingSet.value.has(candidate.id));
    focusCandidateIndex(index >= 0 ? index : 0, false);
    focusedKeyMemo = focusedEntry.value?.key || null;
    focusWheel();
  };

  const handleInterruption = () => {
    abortDrag();
    emit('cancel', 'interrupted');
  };

  const handleVisibilityChange = () => {
    if (document.hidden) {
      handleInterruption();
    }
  };

  const handleDocumentPointerDown = (event: PointerEvent) => {
    const root = rootRef.value;
    if (root && event.target instanceof Node && root.contains(event.target)) {
      return;
    }
    // 轮盘外（输入区、侧栏等）的操作：取消本次预选，不拦截该操作本身。
    abortDrag();
    emit('cancel', 'outside');
  };

  const focusWheel = () => {
    (listboxRef.value || rootRef.value)?.focus({ preventScroll: true });
  };

  const startInteraction = () => {
    placeInitialFocus();
    if (props.initialPress && layout.value.usable) {
      activePointers.add(props.initialPress.pointerId);
      beginDrag(props.initialPress, 'ring', null, true);
    }
  };

  onMounted(() => {
    focusWheel();
    window.addEventListener('blur', handleInterruption);
    window.addEventListener('pointerup', handleGlobalPointerRelease, true);
    window.addEventListener('pointercancel', handleGlobalPointerRelease, true);
    document.addEventListener('visibilitychange', handleVisibilityChange);
    document.addEventListener('pointerdown', handleDocumentPointerDown, true);
    rootRef.value?.addEventListener('wheel', handleWheel, { passive: false });
  });
  onBeforeUnmount(() => {
    stopAnimation();
    removeDragListeners();
    dragState = null;
    window.removeEventListener('blur', handleInterruption);
    window.removeEventListener('pointerup', handleGlobalPointerRelease, true);
    window.removeEventListener('pointercancel', handleGlobalPointerRelease, true);
    document.removeEventListener('visibilitychange', handleVisibilityChange);
    document.removeEventListener('pointerdown', handleDocumentPointerDown, true);
    rootRef.value?.removeEventListener('wheel', handleWheel);
  });

  return {
    rootRef, canvasRef, listboxRef, layout, coarsePointer, mode, pendingIds, dragging, committing,
    keyboardActive, appliedSet, pendingSet, focusedEntry, focused, focusedAction, multiApplyDisabled,
    wheelEntries, focusIndex, position, count, handleRootPointerDown, handleRootClickCapture, handleKeydown,
    abortDrag, startInteraction, focusWheel,
  };
}
