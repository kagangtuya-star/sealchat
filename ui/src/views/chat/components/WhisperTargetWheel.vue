<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue';
import { useMediaQuery } from '@vueuse/core';
import AvatarVue from '@/components/avatar.vue';
import type { WhisperWheelTriggerInfo } from '../composables/useWhisperWheelTrigger';
import {
  WHISPER_WHEEL_COMMIT_MIN_SLOTS,
  WHISPER_WHEEL_LABEL_GAP,
  WHISPER_WHEEL_TAP_SLOP_PX,
  computeWhisperWheelItemVisual,
  computeWhisperWheelLayout,
  isOutsideWheelRing,
  nearestEquivalentPosition,
  nearestWheelIndex,
  normalizeWheelPosition,
  projectWheelDragSlots,
  wrapWheelOffset,
  type WhisperWheelMode,
} from '../whisperTargetWheelModel';

type WhisperWheelIdentityType = 'ic' | 'ooc' | 'user';

export interface WhisperWheelCandidateView {
  id: string;
  avatar: string;
  displayName: string;
  color: string;
  identityTypes: WhisperWheelIdentityType[];
  userDisplayName: string;
  icDisplayName: string;
  oocDisplayName: string;
  userColor: string;
  icColor: string;
  oocColor: string;
}

export interface WhisperWheelConfirmPayload {
  mode: WhisperWheelMode;
  ids: string[];
}

export type WhisperWheelCancelReason = 'escape' | 'mask' | 'close' | 'outside' | 'interrupted';

const props = defineProps<{
  candidates: WhisperWheelCandidateView[];
  status: 'loading' | 'ready' | 'error';
  appliedIds: string[];
  initialPress?: WhisperWheelTriggerInfo;
  icMode: 'ic' | 'ooc';
  /** 轮盘覆盖的可见区域（消息滚动区或空状态区）。 */
  anchorEl: HTMLElement | null;
  /** 定位参照（聊天面板根节点，position: relative）。 */
  boundaryEl: HTMLElement | null;
}>();

const emit = defineEmits<{
  (event: 'confirm', payload: WhisperWheelConfirmPayload): void;
  (event: 'cancel', reason: WhisperWheelCancelReason): void;
  (event: 'retry'): void;
  (event: 'fallback'): void;
}>();

const uid = `ww-${Math.random().toString(36).slice(2, 9)}`;
const rootRef = ref<HTMLElement | null>(null);
const canvasRef = ref<HTMLElement | null>(null);
const listboxRef = ref<HTMLElement | null>(null);

const reducedMotion = useMediaQuery('(prefers-reduced-motion: reduce)');
const coarsePointer = typeof window !== 'undefined' && typeof window.matchMedia === 'function'
  ? window.matchMedia('(pointer: coarse)').matches
  : false;

const hostBox = ref({ top: 0, left: 0, width: 0, height: 0 });
const canvasSize = ref({ width: 0, height: 0 });
const measured = ref(false);

// 每次从单选开始；模式与确认操作同样沿轮盘经过固定焦点。
const mode = ref<WhisperWheelMode>('single');
const position = ref(0);
const pendingIds = ref<string[]>(props.appliedIds.slice());
const dragging = ref(false);
const committing = ref(false);
// 仅在键盘操作后显示焦点框，指针操作时由固定焦点标记表达焦点。
const keyboardActive = ref(false);
const openedAt = typeof performance !== 'undefined' ? performance.now() : Date.now();

type WheelAction = 'multi' | 'single' | 'apply';
type WheelEntry =
  | { key: string; kind: 'candidate'; candidate: WhisperWheelCandidateView }
  | { key: string; kind: 'action'; action: WheelAction; displayName: string };

const wheelEntries = computed<WheelEntry[]>(() => {
  if (!props.candidates.length) return [];
  const entries: WheelEntry[] = props.candidates.map(candidate => ({
    key: `user:${candidate.id}`, kind: 'candidate', candidate,
  }));
  if (mode.value === 'single') {
    entries.push({ key: 'action:multi', kind: 'action', action: 'multi', displayName: '多选' });
  } else {
    entries.push(
      { key: 'action:apply', kind: 'action', action: 'apply', displayName: `完成 ${pendingIds.value.length} 人` },
      { key: 'action:single', kind: 'action', action: 'single', displayName: '返回单选' },
    );
  }
  return entries;
});
const candidateCount = computed(() => props.candidates.length);
const count = computed(() => wheelEntries.value.length);
const layout = computed(() => computeWhisperWheelLayout({
  width: canvasSize.value.width,
  height: canvasSize.value.height,
  count: count.value,
  coarsePointer,
}));

const appliedSet = computed(() => new Set(props.appliedIds));
const pendingSet = computed(() => new Set(pendingIds.value));
const focusIndex = computed(() => nearestWheelIndex(position.value, count.value));
const focusedEntry = computed(() => wheelEntries.value[focusIndex.value] || null);
const focused = computed(() => focusedEntry.value?.kind === 'candidate' ? focusedEntry.value.candidate : null);
const focusedAction = computed(() => focusedEntry.value?.kind === 'action' ? focusedEntry.value : null);
const candidatesReady = computed(() => props.status === 'ready' && candidateCount.value > 0);

const identityBadge = (candidate: WhisperWheelCandidateView): WhisperWheelIdentityType | null => {
  const hasIc = Boolean(candidate.icDisplayName);
  const hasOoc = Boolean(candidate.oocDisplayName);
  if (props.icMode === 'ooc') {
    return hasOoc ? 'ooc' : (hasIc ? 'ic' : null);
  }
  return hasIc ? 'ic' : (hasOoc ? 'ooc' : null);
};

const identityLabel = (type: WhisperWheelIdentityType) => {
  if (type === 'ic') return '场内';
  if (type === 'ooc') return '场外';
  return '用户';
};

const visibleItems = computed(() => {
  const currentLayout = layout.value;
  if (!currentLayout.usable || props.status === 'error') {
    return [];
  }
  const total = count.value;
  const items: Array<{
    entry: WheelEntry;
    index: number;
    isFocus: boolean;
    visual: ReturnType<typeof computeWhisperWheelItemVisual>;
  }> = [];
  wheelEntries.value.forEach((entry, index) => {
    const offset = wrapWheelOffset(index, position.value, total);
    const visual = computeWhisperWheelItemVisual(currentLayout, offset);
    if (!visual.visible) {
      return;
    }
    items.push({ entry, index, isFocus: index === focusIndex.value, visual });
  });
  return items;
});

const itemStyle = (visual: { x: number; y: number; opacity: number; zIndex: number }) => ({
  transform: `translate3d(${visual.x.toFixed(2)}px, ${visual.y.toFixed(2)}px, 0)`,
  opacity: visual.opacity.toFixed(3),
  zIndex: String(visual.zIndex),
});

const avatarStyle = (scale: number) => ({
  width: `${layout.value.avatarSize}px`,
  height: `${layout.value.avatarSize}px`,
  transform: `translate(-50%, -50%) scale(${scale.toFixed(3)})`,
});

// 名称宽度统一按相邻间距限定，焦点不加宽，避免与邻居重叠；完整名称在中心详情展示。
const labelStyle = (scale: number, emphasis: number, color: string) => {
  const width = layout.value.labelWidth;
  return {
    top: `${((layout.value.avatarSize * scale) / 2 + WHISPER_WHEEL_LABEL_GAP).toFixed(2)}px`,
    width: `${width.toFixed(0)}px`,
    marginLeft: `${(-width / 2).toFixed(0)}px`,
    opacity: (0.55 + 0.45 * emphasis).toFixed(3),
    color: color || undefined,
  };
};

const ringStyle = computed(() => {
  const current = layout.value;
  const size = current.radius * 2;
  return {
    width: `${size}px`,
    height: `${size}px`,
    transform: `translate(${(current.centerX - current.radius).toFixed(2)}px, ${(current.centerY - current.radius).toFixed(2)}px)`,
  };
});

const markerStyle = computed(() => {
  const current = layout.value;
  const top = current.centerY - current.radius - (current.avatarSize * current.focusScale) / 2 - 9;
  return { transform: `translate(${current.centerX.toFixed(2)}px, ${top.toFixed(2)}px)` };
});

const detailStyle = computed(() => {
  const current = layout.value;
  const top = current.centerY - current.detailHeight / 2;
  return {
    width: `${current.detailWidth}px`,
    height: `${current.detailHeight}px`,
    transform: `translate(${(current.centerX - current.detailWidth / 2).toFixed(2)}px, ${top.toFixed(2)}px)`,
  };
});

const detailAvatarSize = computed(() => {
  switch (layout.value.detailTier) {
    case 'full':
      return 52;
    case 'standard':
      return 44;
    default:
      return 34;
  }
});

const detailIdentityRows = computed(() => {
  const candidate = focused.value;
  if (!candidate) {
    return [];
  }
  const rows: Array<{ type: WhisperWheelIdentityType; name: string; color: string }> = [];
  if (candidate.icDisplayName) rows.push({ type: 'ic', name: candidate.icDisplayName, color: candidate.icColor });
  if (candidate.oocDisplayName) rows.push({ type: 'ooc', name: candidate.oocDisplayName, color: candidate.oocColor });
  rows.push({ type: 'user', name: candidate.userDisplayName, color: candidate.userColor });
  return rows;
});

const focusedApplied = computed(() => Boolean(focused.value && appliedSet.value.has(focused.value.id)));
const focusedPending = computed(() => Boolean(focused.value && pendingSet.value.has(focused.value.id)));

const detailCaption = computed(() => {
  if (mode.value === 'multi') {
    return `已选 ${pendingIds.value.length} 人`;
  }
  return focusedApplied.value ? '当前接收人' : '预选';
});

const multiApplyDisabled = computed(() => !candidatesReady.value || pendingIds.value.length === 0 || committing.value);

const activeDescendant = computed(() => (focusedEntry.value ? `${uid}-item-${focusedEntry.value.key}` : undefined));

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
  const index = props.candidates.findIndex((candidate) => props.appliedIds.includes(candidate.id));
  focusCandidateIndex(index >= 0 ? index : 0, false);
};

watch(focusedEntry, (entry) => {
  if (entry) {
    focusedKeyMemo = entry.key;
  }
});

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
  if (!state.moved && Math.hypot(event.clientX - state.startX, event.clientY - state.startY) <= WHISPER_WHEEL_TAP_SLOP_PX) {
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
    if (state.maxExcursion < WHISPER_WHEEL_COMMIT_MIN_SLOTS) {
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

const setMode = (next: WhisperWheelMode) => {
  if (committing.value || mode.value === next) {
    return;
  }
  // 切换模式只改变交互方式，不改动本地勾选和真实接收人。
  mode.value = next;
  const index = props.candidates.findIndex(candidate => pendingSet.value.has(candidate.id));
  focusCandidateIndex(index >= 0 ? index : 0, false);
  focusedKeyMemo = focusedEntry.value?.key || null;
  focusWheel();
};

// ---- 尺寸与定位 ----
const measureHost = () => {
  const anchor = props.anchorEl;
  const boundary = props.boundaryEl;
  if (!anchor || !boundary || !anchor.isConnected || !boundary.isConnected) {
    hostBox.value = { top: 0, left: 0, width: 0, height: 0 };
    return;
  }
  const anchorRect = anchor.getBoundingClientRect();
  const boundaryRect = boundary.getBoundingClientRect();
  let top = Math.max(anchorRect.top, boundaryRect.top);
  let bottom = Math.min(anchorRect.bottom, boundaryRect.bottom);
  let left = Math.max(anchorRect.left, boundaryRect.left);
  let right = Math.min(anchorRect.right, boundaryRect.right);
  const viewport = typeof window !== 'undefined' ? window.visualViewport : null;
  if (viewport) {
    // 软键盘弹出时只使用可见视口部分。
    top = Math.max(top, viewport.offsetTop);
    bottom = Math.min(bottom, viewport.offsetTop + viewport.height);
    left = Math.max(left, viewport.offsetLeft);
    right = Math.min(right, viewport.offsetLeft + viewport.width);
  } else if (typeof window !== 'undefined') {
    top = Math.max(top, 0);
    left = Math.max(left, 0);
    bottom = Math.min(bottom, window.innerHeight);
    right = Math.min(right, window.innerWidth);
  }
  hostBox.value = {
    top: Math.round(top - boundaryRect.top - boundary.clientTop),
    left: Math.round(left - boundaryRect.left - boundary.clientLeft),
    width: Math.max(0, Math.round(right - left)),
    height: Math.max(0, Math.round(bottom - top)),
  };
};

const measureCanvas = () => {
  const canvas = canvasRef.value;
  if (!canvas) {
    return;
  }
  const width = canvas.clientWidth;
  const height = canvas.clientHeight;
  if (width !== canvasSize.value.width || height !== canvasSize.value.height) {
    canvasSize.value = { width, height };
  }
};

let fallbackEmitted = false;
const evaluateUsability = () => {
  if (!measured.value || fallbackEmitted || committing.value) {
    return;
  }
  if (!layout.value.usable) {
    // 空间过小：放弃本次预选并降级到原选择器，而不是显示无法操作的轮盘。
    abortDrag();
    fallbackEmitted = true;
    emit('fallback');
  }
};

let remeasureQueued = false;
const remeasure = () => {
  if (remeasureQueued) {
    return;
  }
  remeasureQueued = true;
  void nextTick(() => {
    remeasureQueued = false;
    measureHost();
    void nextTick(() => {
      measureCanvas();
      evaluateUsability();
    });
  });
};

watch(() => layout.value.usable, () => evaluateUsability());
watch(() => [props.anchorEl, props.boundaryEl], () => remeasure());

const hostStyle = computed(() => ({
  top: `${hostBox.value.top}px`,
  left: `${hostBox.value.left}px`,
  width: `${hostBox.value.width}px`,
  height: `${hostBox.value.height}px`,
}));

// ---- 生命周期 ----
const resizeObserver = shallowRef<ResizeObserver | null>(null);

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

const handleWindowResize = () => remeasure();

const focusWheel = () => {
  (listboxRef.value || rootRef.value)?.focus({ preventScroll: true });
};

onMounted(() => {
  measureHost();
  // 根节点先接管焦点，保证键盘操作不会落到背景输入框；环渲染后再移交给列表。
  focusWheel();
  void nextTick(async () => {
    measureCanvas();
    measured.value = true;
    placeInitialFocus();
    evaluateUsability();
    if (props.initialPress && layout.value.usable) {
      activePointers.add(props.initialPress.pointerId);
      beginDrag(props.initialPress, 'ring', null, true);
    }
    await nextTick();
    focusWheel();
  });
  if (typeof ResizeObserver !== 'undefined') {
    const observer = new ResizeObserver(() => remeasure());
    [props.anchorEl, props.boundaryEl, canvasRef.value].forEach((element) => {
      if (element) observer.observe(element);
    });
    resizeObserver.value = observer;
  }
  window.addEventListener('resize', handleWindowResize);
  window.visualViewport?.addEventListener('resize', handleWindowResize);
  window.visualViewport?.addEventListener('scroll', handleWindowResize);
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
  resizeObserver.value?.disconnect();
  resizeObserver.value = null;
  window.removeEventListener('resize', handleWindowResize);
  window.visualViewport?.removeEventListener('resize', handleWindowResize);
  window.visualViewport?.removeEventListener('scroll', handleWindowResize);
  window.removeEventListener('blur', handleInterruption);
  window.removeEventListener('pointerup', handleGlobalPointerRelease, true);
  window.removeEventListener('pointercancel', handleGlobalPointerRelease, true);
  document.removeEventListener('visibilitychange', handleVisibilityChange);
  document.removeEventListener('pointerdown', handleDocumentPointerDown, true);
  rootRef.value?.removeEventListener('wheel', handleWheel);
});
</script>

<template>
  <div
    ref="rootRef"
    class="whisper-wheel sc-overlay"
    data-sc-ui="whisper-wheel"
    :data-sc-whisper-wheel-mode="mode"
    :class="{
      'whisper-wheel--dragging': dragging,
      'whisper-wheel--committing': committing,
      'whisper-wheel--keyboard': keyboardActive,
    }"
    :style="hostStyle"
    role="dialog"
    aria-modal="true"
    tabindex="-1"
    aria-label="切换悄悄话对象"
    @pointerdown="handleRootPointerDown"
    @click.capture="handleRootClickCapture"
    @contextmenu.prevent
    @keydown="handleKeydown"
  >
    <div class="whisper-wheel__stage">
      <div ref="canvasRef" class="whisper-wheel__canvas">
        <div class="whisper-wheel__toolbar whisper-wheel__toolbar--end" @pointerdown.stop>
          <button
            type="button"
            class="whisper-wheel__close"
            aria-label="取消"
            data-wheel-focusable
            @click="emit('cancel', 'close')"
          >
            <svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true" focusable="false">
              <path d="M4 4l8 8M12 4l-8 8" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" fill="none" />
            </svg>
          </button>
        </div>

        <template v-if="layout.usable">
          <div class="whisper-wheel__ring" :style="ringStyle" aria-hidden="true"></div>
          <div class="whisper-wheel__marker" :style="markerStyle" aria-hidden="true"></div>

          <div
            ref="listboxRef"
            class="whisper-wheel__listbox"
            role="listbox"
            tabindex="0"
            data-wheel-focusable
            :aria-label="mode === 'multi' ? '悄悄话对象（多选）' : '悄悄话对象'"
            :aria-multiselectable="mode === 'multi' ? 'true' : undefined"
            :aria-activedescendant="activeDescendant"
          >
            <div
              v-for="item in visibleItems"
              :id="`${uid}-item-${item.entry.key}`"
              :key="item.entry.key"
              class="whisper-wheel__item"
              :class="{
                'is-focus': item.isFocus,
                'is-action': item.entry.kind === 'action',
                'is-applied': item.entry.kind === 'candidate' && appliedSet.has(item.entry.candidate.id),
                'is-pending': item.entry.kind === 'candidate' && mode === 'multi' && pendingSet.has(item.entry.candidate.id),
              }"
              role="option"
              :aria-selected="item.entry.kind === 'candidate' && mode === 'multi' ? pendingSet.has(item.entry.candidate.id) : item.isFocus"
              :aria-label="item.entry.kind === 'candidate' ? item.entry.candidate.displayName : item.entry.displayName"
              :aria-disabled="item.entry.kind === 'action' && item.entry.action === 'apply' ? multiApplyDisabled : undefined"
              :data-wheel-item="item.entry.key"
              :data-wheel-user="item.entry.kind === 'candidate' ? item.entry.candidate.id : undefined"
              :data-wheel-action="item.entry.kind === 'action' ? item.entry.action : undefined"
              :style="itemStyle(item.visual)"
            >
              <div class="whisper-wheel__avatar" :style="avatarStyle(item.visual.scale)">
                <span v-if="item.entry.kind === 'action'" class="whisper-wheel__action-icon" aria-hidden="true">
                  <svg v-if="item.entry.action === 'apply'" viewBox="0 0 24 24" width="24" height="24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
                    <path d="m5 12 4 4L19 6" />
                  </svg>
                  <svg v-else viewBox="0 0 24 24" width="24" height="24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round">
                    <circle cx="9" cy="8" r="3" /><path d="M3 20v-2a6 6 0 0 1 12 0v2" />
                    <path v-if="item.entry.action === 'multi'" d="M16 5a3 3 0 0 1 0 6m2 3a5 5 0 0 1 3 4v2" />
                  </svg>
                </span>
                <AvatarVue
                  v-else
                  :src="item.entry.candidate.avatar"
                  :size="layout.avatarSize"
                  :border="false"
                  use-text-fallback
                  :fallback-text="item.entry.candidate.displayName"
                  :text-fallback-accent-color="item.entry.candidate.color"
                />
                <span
                  v-if="item.entry.kind === 'candidate' && identityBadge(item.entry.candidate)"
                  class="whisper-wheel__badge"
                  :class="`whisper-wheel__badge--${item.entry.kind === 'candidate' ? identityBadge(item.entry.candidate) : ''}`"
                  aria-hidden="true"
                >{{ item.entry.kind === 'candidate' && identityBadge(item.entry.candidate) === 'ic' ? '内' : '外' }}</span>
                <span
                  v-if="item.entry.kind === 'candidate' && mode === 'multi' && pendingSet.has(item.entry.candidate.id)"
                  class="whisper-wheel__check"
                  aria-hidden="true"
                >
                  <svg viewBox="0 0 12 12" width="10" height="10" focusable="false">
                    <path d="M2.5 6.2l2.3 2.3 4.7-4.9" stroke="currentColor" stroke-width="1.8" fill="none" stroke-linecap="round" stroke-linejoin="round" />
                  </svg>
                </span>
              </div>
              <div
                class="whisper-wheel__label"
                :style="labelStyle(item.visual.scale, item.visual.emphasis, item.entry.kind === 'candidate' ? item.entry.candidate.color : '')"
              >{{ item.entry.kind === 'candidate' ? item.entry.candidate.displayName : item.entry.displayName }}</div>
            </div>
          </div>

          <div
            class="whisper-wheel__detail"
            :class="`whisper-wheel__detail--${layout.detailTier}`"
            :style="detailStyle"
            data-wheel-detail
          >
            <template v-if="status === 'error'">
              <div class="whisper-wheel__state">候选加载失败</div>
              <button
                type="button"
                class="whisper-wheel__retry"
                data-wheel-focusable
                @pointerdown.stop
                @click="emit('retry')"
              >重试</button>
            </template>
            <template v-else-if="!candidateCount">
              <div class="whisper-wheel__state">{{ status === 'loading' ? '加载中…' : '没有可选的对象' }}</div>
            </template>
            <template v-else-if="focusedAction">
              <div class="whisper-wheel__caption">{{ mode === 'multi' ? `已选 ${pendingIds.length} 人` : '选择方式' }}</div>
              <div class="whisper-wheel__name">{{ focusedAction.displayName }}</div>
              <div class="whisper-wheel__action-hint">
                {{ focusedAction.action === 'multi' ? '松手进入多选' : focusedAction.action === 'single' ? '松手返回单选' : pendingIds.length ? '松手应用接收人' : '请先选择接收人' }}
              </div>
            </template>
            <template v-else-if="focused">
              <div
                class="whisper-wheel__caption"
                :class="{ 'is-applied': mode === 'single' && focusedApplied }"
              >
                <span>{{ detailCaption }}</span>
                <kbd v-if="!coarsePointer && mode === 'single' && !focusedApplied" class="whisper-wheel__kbd" aria-hidden="true">↵</kbd>
              </div>
              <div
                class="whisper-wheel__detail-avatar"
                :class="{
                  'is-applied': focusedApplied,
                  'is-pending': mode === 'multi' && focusedPending,
                }"
              >
                <AvatarVue
                  :src="focused.avatar"
                  :size="detailAvatarSize"
                  :border="false"
                  use-text-fallback
                  :fallback-text="focused.displayName"
                  :text-fallback-accent-color="focused.color"
                />
                <span v-if="mode === 'multi' && focusedPending" class="whisper-wheel__check whisper-wheel__check--detail" aria-hidden="true">
                  <svg viewBox="0 0 12 12" width="10" height="10" focusable="false">
                    <path d="M2.5 6.2l2.3 2.3 4.7-4.9" stroke="currentColor" stroke-width="1.8" fill="none" stroke-linecap="round" stroke-linejoin="round" />
                  </svg>
                </span>
              </div>
              <div
                class="whisper-wheel__name"
                :title="focused.displayName"
                :style="focused.color ? { color: focused.color } : undefined"
              >{{ focused.displayName }}</div>
              <div v-if="layout.detailTier === 'full'" class="whisper-wheel__identities">
                <div v-for="row in detailIdentityRows" :key="row.type" class="whisper-wheel__identity-row">
                  <span class="whisper-wheel__tag" :class="`whisper-wheel__tag--${row.type}`">{{ identityLabel(row.type) }}</span>
                  <span class="whisper-wheel__identity-name" :title="row.name" :style="row.color ? { color: row.color } : undefined">{{ row.name }}</span>
                </div>
              </div>
              <div v-else-if="layout.detailTier === 'standard'" class="whisper-wheel__tags">
                <span
                  v-for="type in focused.identityTypes"
                  :key="type"
                  class="whisper-wheel__tag"
                  :class="`whisper-wheel__tag--${type}`"
                >{{ identityLabel(type) }}</span>
              </div>
            </template>
          </div>
        </template>
      </div>
    </div>
  </div>
</template>

<style scoped>
.whisper-wheel {
  --ww-accent: var(--chat-whisper-accent, #6366f1);
  --ww-ic: #059669;
  --ww-ooc: #0284c7;
  position: absolute;
  /* 高于消息区浮动按钮（50），低于移动端全屏输入（60）与顶部工具栏。 */
  z-index: 55;
  overflow: hidden;
  border: none;
  border-radius: 0;
  background: color-mix(in srgb, var(--sc-bg-elevated) 82%, transparent);
  -webkit-backdrop-filter: blur(2px);
  backdrop-filter: blur(2px);
  touch-action: none;
  user-select: none;
  -webkit-user-select: none;
  -webkit-touch-callout: none;
  outline: none;
  overscroll-behavior: contain;
}

:global(html[data-display-palette='night']) .whisper-wheel {
  --ww-ic: #34d399;
  --ww-ooc: #38bdf8;
}

.whisper-wheel__stage {
  position: absolute;
  inset: 0;
  padding: env(safe-area-inset-top, 0px) env(safe-area-inset-right, 0px) 0 env(safe-area-inset-left, 0px);
}

.whisper-wheel__canvas {
  position: relative;
  width: 100%;
  height: 100%;
  transform-origin: 50% 60%;
  transition: transform 0.18s cubic-bezier(0.2, 0.8, 0.2, 1);
}

.whisper-wheel--dragging .whisper-wheel__canvas {
  cursor: grabbing;
}

.whisper-wheel__toolbar {
  position: absolute;
  top: 8px;
  z-index: 200;
  display: flex;
  align-items: center;
  gap: 6px;
}

.whisper-wheel__toolbar--end {
  right: 8px;
}

.whisper-wheel__close,
.whisper-wheel__retry {
  appearance: none;
  border: none;
  background: transparent;
  color: var(--sc-text-secondary);
  font: inherit;
  font-size: 12px;
  line-height: 1;
  cursor: pointer;
}

.whisper-wheel__close {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  border-radius: 999px;
}

.whisper-wheel__close:hover {
  background: var(--sc-bg-hover);
  color: var(--sc-text-primary);
}

.whisper-wheel__close:focus-visible,
.whisper-wheel__retry:focus-visible {
  outline: 2px solid var(--ww-accent);
  outline-offset: 1px;
}

.whisper-wheel__ring {
  position: absolute;
  left: 0;
  top: 0;
  border-radius: 50%;
  border: 1px solid var(--sc-border-mute);
  pointer-events: none;
}

.whisper-wheel__marker {
  position: absolute;
  left: 0;
  top: 0;
  width: 0;
  height: 0;
  margin-left: -5px;
  border-left: 5px solid transparent;
  border-right: 5px solid transparent;
  border-top: 6px solid var(--ww-accent);
  pointer-events: none;
}

.whisper-wheel__listbox {
  position: absolute;
  inset: 0;
  outline: none;
}

.whisper-wheel--keyboard .whisper-wheel__listbox:focus + .whisper-wheel__detail {
  box-shadow: 0 0 0 2px color-mix(in srgb, var(--ww-accent) 55%, transparent);
}

.whisper-wheel__item {
  position: absolute;
  left: 0;
  top: 0;
  width: 0;
  height: 0;
  will-change: transform, opacity;
  cursor: pointer;
}

.whisper-wheel__avatar {
  position: absolute;
  left: 0;
  top: 0;
  border-radius: var(--chat-avatar-radius, 0.85rem);
  transform-origin: 50% 50%;
  box-shadow: 0 0 0 2px var(--sc-bg-elevated);
}

.whisper-wheel__action-icon {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 100%;
  height: 100%;
  border: 1px solid var(--sc-border-mute);
  border-radius: inherit;
  background: var(--sc-bg-elevated);
  color: var(--ww-accent);
}

.whisper-wheel__item[aria-disabled='true'] .whisper-wheel__action-icon {
  color: var(--sc-text-secondary);
}

.whisper-wheel__action-hint {
  font-size: 11px;
  line-height: 15px;
  color: var(--sc-text-secondary);
}

.whisper-wheel__item.is-applied .whisper-wheel__avatar {
  box-shadow: 0 0 0 2px var(--sc-bg-elevated), 0 0 0 4px var(--ww-accent);
}

.whisper-wheel__badge {
  position: absolute;
  right: -3px;
  bottom: -2px;
  min-width: 16px;
  height: 16px;
  padding: 0 3px;
  border-radius: 999px;
  font-size: 10px;
  font-weight: 600;
  line-height: 16px;
  text-align: center;
  color: var(--sc-bg-elevated);
  box-shadow: 0 0 0 1.5px var(--sc-bg-elevated);
  pointer-events: none;
}

.whisper-wheel__badge--ic {
  background: var(--ww-ic);
}

.whisper-wheel__badge--ooc {
  background: var(--ww-ooc);
}

.whisper-wheel__check {
  position: absolute;
  right: -4px;
  top: -4px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 16px;
  height: 16px;
  border-radius: 999px;
  background: var(--ww-accent);
  color: var(--sc-bg-elevated);
  box-shadow: 0 0 0 1.5px var(--sc-bg-elevated);
  pointer-events: none;
}

.whisper-wheel__label {
  position: absolute;
  left: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  text-align: center;
  font-size: 12px;
  line-height: 16px;
  color: var(--sc-text-primary);
  pointer-events: none;
}

.whisper-wheel__item.is-focus .whisper-wheel__label {
  font-weight: 600;
}

.whisper-wheel__detail {
  position: absolute;
  left: 0;
  top: 0;
  z-index: 150;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 4px;
  min-width: 0;
  padding: 4px;
  border-radius: 14px;
  text-align: center;
  color: var(--sc-text-primary);
  cursor: pointer;
  transition: box-shadow 0.16s ease;
}

.whisper-wheel__caption {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  max-width: 100%;
  font-size: 11px;
  line-height: 14px;
  color: var(--sc-text-secondary);
}

.whisper-wheel__caption.is-applied {
  color: var(--ww-accent);
  font-weight: 600;
}

.whisper-wheel__kbd {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 16px;
  height: 14px;
  padding: 0 3px;
  border-radius: 4px;
  border: 1px solid var(--sc-border-mute);
  font: inherit;
  font-size: 10px;
  line-height: 1;
  color: var(--sc-text-secondary);
}

.whisper-wheel__detail-avatar {
  position: relative;
  flex: 0 0 auto;
  border-radius: var(--chat-avatar-radius, 0.85rem);
}

.whisper-wheel__detail-avatar.is-applied {
  box-shadow: 0 0 0 2px var(--sc-bg-elevated), 0 0 0 4px var(--ww-accent);
}

.whisper-wheel__check--detail {
  right: -5px;
  top: -5px;
}

.whisper-wheel__name {
  max-width: 100%;
  overflow: hidden;
  display: -webkit-box;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
  line-clamp: 2;
  word-break: break-all;
  font-size: 14px;
  font-weight: 600;
  line-height: 18px;
}

.whisper-wheel__detail--compact .whisper-wheel__name {
  font-size: 13px;
}

.whisper-wheel__detail--compact .whisper-wheel__caption {
  display: none;
}

.whisper-wheel__identities {
  display: flex;
  flex-direction: column;
  gap: 2px;
  width: 100%;
}

.whisper-wheel__identity-row {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 4px;
  min-width: 0;
  font-size: 11px;
  line-height: 15px;
  color: var(--sc-text-secondary);
}

.whisper-wheel__identity-name {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-weight: 600;
}

.whisper-wheel__tags {
  display: flex;
  gap: 4px;
}

.whisper-wheel__tag {
  flex: 0 0 auto;
  padding: 0 4px;
  border-radius: 4px;
  font-size: 10px;
  line-height: 15px;
  color: var(--sc-text-secondary);
  background: color-mix(in srgb, var(--sc-text-secondary) 14%, transparent);
}

.whisper-wheel__tag--ic {
  color: var(--ww-ic);
  background: color-mix(in srgb, var(--ww-ic) 14%, transparent);
}

.whisper-wheel__tag--ooc {
  color: var(--ww-ooc);
  background: color-mix(in srgb, var(--ww-ooc) 14%, transparent);
}

.whisper-wheel__state {
  font-size: 12px;
  color: var(--sc-text-secondary);
}

.whisper-wheel__retry {
  min-height: 24px;
  padding: 0 10px;
  border-radius: 999px;
  color: var(--ww-accent);
  box-shadow: inset 0 0 0 1px currentColor;
}

/* 开关动效（由父级 <Transition name="whisper-wheel"> 驱动） */
.whisper-wheel-enter-active,
.whisper-wheel-leave-active {
  transition: opacity 0.16s ease;
}

.whisper-wheel-enter-from,
.whisper-wheel-leave-to {
  opacity: 0;
}

.whisper-wheel-enter-from .whisper-wheel__canvas,
.whisper-wheel-leave-to .whisper-wheel__canvas {
  transform: scale(0.94);
}

@media (prefers-reduced-motion: reduce) {
  .whisper-wheel-enter-active,
  .whisper-wheel-leave-active,
  .whisper-wheel__canvas,
  .whisper-wheel__detail {
    transition: none;
  }

  .whisper-wheel-enter-from .whisper-wheel__canvas,
  .whisper-wheel-leave-to .whisper-wheel__canvas {
    transform: none;
  }
}
</style>
