<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue';
import AvatarVue from '@/components/avatar.vue';
import { WHEEL_LABEL_GAP, computeWheelItemVisual, wrapWheelOffset } from './wheelModel';
import { useWheelInteraction } from './useWheelInteraction';
import type {
  ChannelMemberIdentityType, ChannelMemberWheelItem, ChannelMemberWheelProps, WheelConfirmPayload, WheelCancelReason,
} from './types';

const props = withDefaults(defineProps<ChannelMemberWheelProps>(), {
  status: 'ready',
  selectionMode: 'single',
});
const emit = defineEmits<{
  (event: 'confirm', payload: WheelConfirmPayload): void;
  (event: 'cancel', reason: WheelCancelReason): void;
  (event: 'retry'): void;
  (event: 'fallback'): void;
}>();

const uid = `ww-${Math.random().toString(36).slice(2, 9)}`;
const hostBox = ref({ top: 0, left: 0, width: 0, height: 0 });
const canvasSize = ref({ width: 0, height: 0 });
const measured = ref(false);
const {
  rootRef, canvasRef, listboxRef, layout, coarsePointer, mode, pendingIds, dragging, committing,
  keyboardActive, appliedSet, pendingSet, focusedEntry, focused, focusedAction, multiApplyDisabled,
  wheelEntries, focusIndex, position, count, handleRootPointerDown, handleRootClickCapture, handleKeydown,
  abortDrag, startInteraction, focusWheel,
} = useWheelInteraction(props, canvasSize, emit);
const text = computed(() => ({
  title: '选择频道成员',
  list: '频道成员',
  selected: '当前成员',
  apply: '松手应用选择',
  emptySelection: '请先选择成员',
  ...props.labels,
}));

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

watch(() => layout.value.usable, evaluateUsability);
watch(() => [props.anchorEl, props.boundaryEl], () => remeasure());

const hostStyle = computed(() => ({
  top: `${hostBox.value.top}px`,
  left: `${hostBox.value.left}px`,
  width: `${hostBox.value.width}px`,
  height: `${hostBox.value.height}px`,
}));

// ---- 生命周期 ----
const resizeObserver = shallowRef<ResizeObserver | null>(null);

onMounted(() => {
  measureHost();
  void nextTick(() => {
    if (!canvasRef.value) return;
    measureCanvas();
    measured.value = true;
    evaluateUsability();
    if (fallbackEmitted) return;
    startInteraction();
    void nextTick(focusWheel);
  });
  if (typeof ResizeObserver !== 'undefined') {
    const observer = new ResizeObserver(() => remeasure());
    [props.anchorEl, props.boundaryEl, canvasRef.value].forEach((element) => {
      if (element) observer.observe(element);
    });
    resizeObserver.value = observer;
  }
  window.addEventListener('resize', remeasure);
  window.visualViewport?.addEventListener('resize', remeasure);
  window.visualViewport?.addEventListener('scroll', remeasure);
});

onBeforeUnmount(() => {
  resizeObserver.value?.disconnect();
  resizeObserver.value = null;
  window.removeEventListener('resize', remeasure);
  window.visualViewport?.removeEventListener('resize', remeasure);
  window.visualViewport?.removeEventListener('scroll', remeasure);
});

const identityBadge = (candidate: ChannelMemberWheelItem): ChannelMemberIdentityType | null => {
  const hasIc = Boolean(candidate.icDisplayName);
  const hasOoc = Boolean(candidate.oocDisplayName);
  if (props.icMode === 'ooc') {
    return hasOoc ? 'ooc' : (hasIc ? 'ic' : null);
  }
  return hasIc ? 'ic' : (hasOoc ? 'ooc' : null);
};

const identityLabel = (type: ChannelMemberIdentityType) => {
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
    entry: (typeof wheelEntries.value)[number];
    index: number;
    isFocus: boolean;
    visual: ReturnType<typeof computeWheelItemVisual>;
  }> = [];
  wheelEntries.value.forEach((entry, index) => {
    const offset = wrapWheelOffset(index, position.value, total);
    const visual = computeWheelItemVisual(currentLayout, offset);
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
    top: `${((layout.value.avatarSize * scale) / 2 + WHEEL_LABEL_GAP).toFixed(2)}px`,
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
  const rows: Array<{ type: ChannelMemberIdentityType; name: string; color: string }> = [];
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
  return focusedApplied.value ? text.value.selected : '预选';
});

const activeDescendant = computed(() => (focusedEntry.value ? `${uid}-item-${focusedEntry.value.key}` : undefined));

</script>

<template>
  <div
    ref="rootRef"
    class="member-wheel sc-overlay"
    data-sc-ui="member-wheel"
    :data-sc-member-wheel-mode="mode"
    :class="{
      'member-wheel--dragging': dragging,
      'member-wheel--committing': committing,
      'member-wheel--keyboard': keyboardActive,
    }"
    :style="hostStyle"
    role="dialog"
    aria-modal="true"
    tabindex="-1"
    :aria-label="text.title"
    @pointerdown="handleRootPointerDown"
    @click.capture="handleRootClickCapture"
    @contextmenu.prevent
    @keydown="handleKeydown"
  >
    <div class="member-wheel__stage">
      <div ref="canvasRef" class="member-wheel__canvas">
        <div class="member-wheel__toolbar member-wheel__toolbar--end" @pointerdown.stop>
          <button
            type="button"
            class="member-wheel__close"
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
          <div class="member-wheel__ring" :style="ringStyle" aria-hidden="true"></div>
          <div class="member-wheel__marker" :style="markerStyle" aria-hidden="true"></div>

          <div
            ref="listboxRef"
            class="member-wheel__listbox"
            role="listbox"
            tabindex="0"
            data-wheel-focusable
            :aria-label="mode === 'multi' ? `${text.list}（多选）` : text.list"
            :aria-multiselectable="mode === 'multi' ? 'true' : undefined"
            :aria-activedescendant="activeDescendant"
          >
            <div
              v-for="item in visibleItems"
              :id="`${uid}-item-${item.entry.key}`"
              :key="item.entry.key"
              class="member-wheel__item"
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
              <div class="member-wheel__avatar" :style="avatarStyle(item.visual.scale)">
                <span v-if="item.entry.kind === 'action'" class="member-wheel__action-icon" aria-hidden="true">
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
                  class="member-wheel__badge"
                  :class="`member-wheel__badge--${item.entry.kind === 'candidate' ? identityBadge(item.entry.candidate) : ''}`"
                  aria-hidden="true"
                >{{ item.entry.kind === 'candidate' && identityBadge(item.entry.candidate) === 'ic' ? '内' : '外' }}</span>
                <span
                  v-if="item.entry.kind === 'candidate' && mode === 'multi' && pendingSet.has(item.entry.candidate.id)"
                  class="member-wheel__check"
                  aria-hidden="true"
                >
                  <svg viewBox="0 0 12 12" width="10" height="10" focusable="false">
                    <path d="M2.5 6.2l2.3 2.3 4.7-4.9" stroke="currentColor" stroke-width="1.8" fill="none" stroke-linecap="round" stroke-linejoin="round" />
                  </svg>
                </span>
              </div>
              <div
                class="member-wheel__label"
                :style="labelStyle(item.visual.scale, item.visual.emphasis, item.entry.kind === 'candidate' ? item.entry.candidate.color : '')"
              >{{ item.entry.kind === 'candidate' ? item.entry.candidate.displayName : item.entry.displayName }}</div>
            </div>
          </div>

          <div
            class="member-wheel__detail"
            :class="`member-wheel__detail--${layout.detailTier}`"
            :style="detailStyle"
            data-wheel-detail
          >
            <template v-if="status === 'error'">
              <div class="member-wheel__state">候选加载失败</div>
              <button
                type="button"
                class="member-wheel__retry"
                data-wheel-focusable
                @pointerdown.stop
                @click="emit('retry')"
              >重试</button>
            </template>
            <template v-else-if="!candidates.length">
              <div class="member-wheel__state">{{ status === 'loading' ? '加载中…' : '没有可选的对象' }}</div>
            </template>
            <template v-else-if="focusedAction">
              <div class="member-wheel__caption">{{ mode === 'multi' ? `已选 ${pendingIds.length} 人` : '选择方式' }}</div>
              <div class="member-wheel__name">{{ focusedAction.displayName }}</div>
              <div class="member-wheel__action-hint">
                {{ focusedAction.action === 'multi' ? '松手进入多选' : focusedAction.action === 'single' ? '松手返回单选' : pendingIds.length ? text.apply : text.emptySelection }}
              </div>
            </template>
            <template v-else-if="focused">
              <div
                class="member-wheel__caption"
                :class="{ 'is-applied': mode === 'single' && focusedApplied }"
              >
                <span>{{ detailCaption }}</span>
                <kbd v-if="!coarsePointer && mode === 'single' && !focusedApplied" class="member-wheel__kbd" aria-hidden="true">↵</kbd>
              </div>
              <div
                class="member-wheel__detail-avatar"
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
                <span v-if="mode === 'multi' && focusedPending" class="member-wheel__check member-wheel__check--detail" aria-hidden="true">
                  <svg viewBox="0 0 12 12" width="10" height="10" focusable="false">
                    <path d="M2.5 6.2l2.3 2.3 4.7-4.9" stroke="currentColor" stroke-width="1.8" fill="none" stroke-linecap="round" stroke-linejoin="round" />
                  </svg>
                </span>
              </div>
              <div
                class="member-wheel__name"
                :title="focused.displayName"
                :style="focused.color ? { color: focused.color } : undefined"
              >{{ focused.displayName }}</div>
              <div v-if="layout.detailTier === 'full'" class="member-wheel__identities">
                <div v-for="row in detailIdentityRows" :key="row.type" class="member-wheel__identity-row">
                  <span class="member-wheel__tag" :class="`member-wheel__tag--${row.type}`">{{ identityLabel(row.type) }}</span>
                  <span class="member-wheel__identity-name" :title="row.name" :style="row.color ? { color: row.color } : undefined">{{ row.name }}</span>
                </div>
              </div>
              <div v-else-if="layout.detailTier === 'standard'" class="member-wheel__tags">
                <span
                  v-for="type in focused.identityTypes"
                  :key="type"
                  class="member-wheel__tag"
                  :class="`member-wheel__tag--${type}`"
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
.member-wheel {
  --ww-accent: var(--member-wheel-accent, #6366f1);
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

:global(html[data-display-palette='night']) .member-wheel {
  --ww-ic: #34d399;
  --ww-ooc: #38bdf8;
}

.member-wheel__stage {
  position: absolute;
  inset: 0;
  padding: env(safe-area-inset-top, 0px) env(safe-area-inset-right, 0px) 0 env(safe-area-inset-left, 0px);
}

.member-wheel__canvas {
  position: relative;
  width: 100%;
  height: 100%;
  transform-origin: 50% 60%;
  transition: transform 0.18s cubic-bezier(0.2, 0.8, 0.2, 1);
}

.member-wheel--dragging .member-wheel__canvas {
  cursor: grabbing;
}

.member-wheel__toolbar {
  position: absolute;
  top: 8px;
  z-index: 200;
  display: flex;
  align-items: center;
  gap: 6px;
}

.member-wheel__toolbar--end {
  right: 8px;
}

.member-wheel__close,
.member-wheel__retry {
  appearance: none;
  border: none;
  background: transparent;
  color: var(--sc-text-secondary);
  font: inherit;
  font-size: 12px;
  line-height: 1;
  cursor: pointer;
}

.member-wheel__close {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  border-radius: 999px;
}

.member-wheel__close:hover {
  background: var(--sc-bg-hover);
  color: var(--sc-text-primary);
}

.member-wheel__close:focus-visible,
.member-wheel__retry:focus-visible {
  outline: 2px solid var(--ww-accent);
  outline-offset: 1px;
}

.member-wheel__ring {
  position: absolute;
  left: 0;
  top: 0;
  border-radius: 50%;
  border: 1px solid var(--sc-border-mute);
  pointer-events: none;
}

.member-wheel__marker {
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

.member-wheel__listbox {
  position: absolute;
  inset: 0;
  outline: none;
}

.member-wheel--keyboard .member-wheel__listbox:focus + .member-wheel__detail {
  box-shadow: 0 0 0 2px color-mix(in srgb, var(--ww-accent) 55%, transparent);
}

.member-wheel__item {
  position: absolute;
  left: 0;
  top: 0;
  width: 0;
  height: 0;
  will-change: transform, opacity;
  cursor: pointer;
}

.member-wheel__avatar {
  position: absolute;
  left: 0;
  top: 0;
  border-radius: var(--chat-avatar-radius, 0.85rem);
  transform-origin: 50% 50%;
  box-shadow: 0 0 0 2px var(--sc-bg-elevated);
}

.member-wheel__action-icon {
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

.member-wheel__item[aria-disabled='true'] .member-wheel__action-icon {
  color: var(--sc-text-secondary);
}

.member-wheel__action-hint {
  font-size: 11px;
  line-height: 15px;
  color: var(--sc-text-secondary);
}

.member-wheel__item.is-applied .member-wheel__avatar {
  box-shadow: 0 0 0 2px var(--sc-bg-elevated), 0 0 0 4px var(--ww-accent);
}

.member-wheel__badge {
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

.member-wheel__badge--ic {
  background: var(--ww-ic);
}

.member-wheel__badge--ooc {
  background: var(--ww-ooc);
}

.member-wheel__check {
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

.member-wheel__label {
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

.member-wheel__item.is-focus .member-wheel__label {
  font-weight: 600;
}

.member-wheel__detail {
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

.member-wheel__caption {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  max-width: 100%;
  font-size: 11px;
  line-height: 14px;
  color: var(--sc-text-secondary);
}

.member-wheel__caption.is-applied {
  color: var(--ww-accent);
  font-weight: 600;
}

.member-wheel__kbd {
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

.member-wheel__detail-avatar {
  position: relative;
  flex: 0 0 auto;
  border-radius: var(--chat-avatar-radius, 0.85rem);
}

.member-wheel__detail-avatar.is-applied {
  box-shadow: 0 0 0 2px var(--sc-bg-elevated), 0 0 0 4px var(--ww-accent);
}

.member-wheel__check--detail {
  right: -5px;
  top: -5px;
}

.member-wheel__name {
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

.member-wheel__detail--compact .member-wheel__name {
  font-size: 13px;
}

.member-wheel__detail--compact .member-wheel__caption {
  display: none;
}

.member-wheel__identities {
  display: flex;
  flex-direction: column;
  gap: 2px;
  width: 100%;
}

.member-wheel__identity-row {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 4px;
  min-width: 0;
  font-size: 11px;
  line-height: 15px;
  color: var(--sc-text-secondary);
}

.member-wheel__identity-name {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-weight: 600;
}

.member-wheel__tags {
  display: flex;
  gap: 4px;
}

.member-wheel__tag {
  flex: 0 0 auto;
  padding: 0 4px;
  border-radius: 4px;
  font-size: 10px;
  line-height: 15px;
  color: var(--sc-text-secondary);
  background: color-mix(in srgb, var(--sc-text-secondary) 14%, transparent);
}

.member-wheel__tag--ic {
  color: var(--ww-ic);
  background: color-mix(in srgb, var(--ww-ic) 14%, transparent);
}

.member-wheel__tag--ooc {
  color: var(--ww-ooc);
  background: color-mix(in srgb, var(--ww-ooc) 14%, transparent);
}

.member-wheel__state {
  font-size: 12px;
  color: var(--sc-text-secondary);
}

.member-wheel__retry {
  min-height: 24px;
  padding: 0 10px;
  border-radius: 999px;
  color: var(--ww-accent);
  box-shadow: inset 0 0 0 1px currentColor;
}

/* 开关动效（由父级 <Transition name="member-wheel"> 驱动） */
.member-wheel-enter-active,
.member-wheel-leave-active {
  transition: opacity 0.16s ease;
}

.member-wheel-enter-from,
.member-wheel-leave-to {
  opacity: 0;
}

.member-wheel-enter-from .member-wheel__canvas,
.member-wheel-leave-to .member-wheel__canvas {
  transform: scale(0.94);
}

@media (prefers-reduced-motion: reduce) {
  .member-wheel-enter-active,
  .member-wheel-leave-active,
  .member-wheel__canvas,
  .member-wheel__detail {
    transition: none;
  }

  .member-wheel-enter-from .member-wheel__canvas,
  .member-wheel-leave-to .member-wheel__canvas {
    transform: none;
  }
}
</style>
