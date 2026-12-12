import { onBeforeUnmount, shallowRef, watch, type Ref } from 'vue';
import { useMessage } from 'naive-ui';
import type { User } from '@satorijs/protocol';
import { chatEvent, useChatStore } from '@/stores/chat';
import type { DiscussionUpdatedEvent } from '@/features/channel-discussion/api';
import { useWheelLongPress, type WheelPointerInfo, type WheelCancelReason, type WheelConfirmPayload } from '@/components/channel-member-wheel';
import { resolveWhisperWheelCommit } from '../whisperWheelCommit';

// 悄悄话对象轮盘的一次打开会话；预选状态全部留在轮盘组件内部。
interface WhisperWheelSession {
  key: number;
  channelId: string;
  appliedIds: string[];
  composerWasFocused: boolean;
  anchorEl: HTMLElement;
  initialPress: WheelPointerInfo;
  committed: boolean;
}

interface WhisperWheelOptions<T extends { id: string }> {
  chatRootContainerRef: Ref<HTMLElement | null>;
  whisperWheelAvailable: Readonly<Ref<boolean>>;
  whisperWheelConflict: Readonly<Ref<boolean>>;
  whisperCandidates: Readonly<Ref<readonly T[]>>;
  whisperWheelCandidatesStatus: Readonly<Ref<'loading' | 'ready' | 'error'>>;
  isMobileInteractionMode: Readonly<Ref<boolean>>;
  loadWhisperCandidates: () => Promise<void>;
  buildWhisperTargetFromCandidate: (candidate: T) => User;
  resolveWhisperWheelAnchor: () => HTMLElement | null;
  ensureInputFocus: () => void;
  closeWhisperPanel: () => void;
  showFallback: () => void;
}

export function useWhisperWheel<T extends { id: string }>({
  chatRootContainerRef, whisperWheelAvailable, whisperWheelConflict, whisperCandidates,
  whisperWheelCandidatesStatus, isMobileInteractionMode, loadWhisperCandidates,
  buildWhisperTargetFromCandidate, resolveWhisperWheelAnchor, ensureInputFocus, closeWhisperPanel, showFallback,
}: WhisperWheelOptions<T>) {
  const chat = useChatStore();
  const message = useMessage();
  let composerWasFocused = false;
  const whisperWheelSession = shallowRef<WhisperWheelSession | null>(null);
  let whisperWheelSessionSeq = 0;
  let whisperWheelCloseTimer: ReturnType<typeof setTimeout> | null = null;
  let whisperWheelRefreshTimer: ReturnType<typeof setTimeout> | null = null;
  const WHISPER_WHEEL_COMMIT_CLOSE_DELAY_MS = 150;

  const currentWhisperTargetIds = () => chat.whisperTargets
    .map((target) => String(target?.id || '').trim())
    .filter(Boolean);

  const isComposerFocused = () => {
    if (typeof document === 'undefined') {
      return false;
    }
    const active = document.activeElement;
    return Boolean(active instanceof Element && active.closest('[data-sc-ui="composer"]'));
  };

  const clearWhisperWheelTimers = () => {
    if (whisperWheelCloseTimer) {
      clearTimeout(whisperWheelCloseTimer);
      whisperWheelCloseTimer = null;
    }
    if (whisperWheelRefreshTimer) {
      clearTimeout(whisperWheelRefreshTimer);
      whisperWheelRefreshTimer = null;
    }
  };

  const openWhisperWheel = (info: WheelPointerInfo) => {
    if (whisperWheelSession.value || !whisperWheelAvailable.value || whisperWheelConflict.value) {
      return;
    }
    const channelId = chat.curChannel?.id || '';
    const anchorEl = resolveWhisperWheelAnchor();
    const appliedIds = currentWhisperTargetIds();
    if (!channelId || !anchorEl) {
      return;
    }
    clearWhisperWheelTimers();
    whisperWheelSessionSeq += 1;
    whisperWheelSession.value = {
      key: whisperWheelSessionSeq,
      channelId,
      appliedIds,
      composerWasFocused,
      anchorEl,
      initialPress: info,
      committed: false,
    };
    // 打开即刷新候选；缓存属于当前频道时可先浏览，确认以最新结果为准。
    void loadWhisperCandidates();
  };

  const closeWhisperWheel = (options: { restoreFocus: boolean; delayMs?: number }) => {
    const session = whisperWheelSession.value;
    if (!session) {
      return;
    }
    clearWhisperWheelTimers();
    if (options.restoreFocus) {
      // 在用户手势内同步恢复输入焦点，移动端仅在唤起前输入框已聚焦时恢复，避免意外弹出软键盘。
      if (session.composerWasFocused || !isMobileInteractionMode.value) {
        ensureInputFocus();
      }
    }
    const close = () => {
      whisperWheelCloseTimer = null;
      if (whisperWheelSession.value === session) {
        whisperWheelSession.value = null;
      }
    };
    if (options.delayMs && options.delayMs > 0) {
      whisperWheelCloseTimer = setTimeout(close, options.delayMs);
    } else {
      close();
    }
  };

  const prefersReducedMotion = () => (
    typeof window !== 'undefined'
    && typeof window.matchMedia === 'function'
    && window.matchMedia('(prefers-reduced-motion: reduce)').matches
  );

  const whisperWheelRejectMessage: Record<string, string> = {
    'channel-changed': '频道已切换，接收人保持不变',
    'targets-changed': '接收人已在其他位置更改，本次切换未生效',
    'candidates-unavailable': '候选成员尚未就绪，接收人保持不变',
    'invalid-target': '所选对象已不在候选中，接收人保持不变',
    empty: '至少需要一位接收人',
    context: '当前无法切换悄悄话对象',
  };

  const handleWhisperWheelConfirm = (payload: WheelConfirmPayload) => {
    const session = whisperWheelSession.value;
    if (!session || session.committed) {
      return;
    }
    session.committed = true;
    if (!whisperWheelAvailable.value || whisperWheelConflict.value) {
      message.warning(whisperWheelRejectMessage.context);
      closeWhisperWheel({ restoreFocus: false });
      return;
    }
    const candidates = whisperCandidates.value;
    const result = resolveWhisperWheelCommit({
      mode: payload.mode,
      focusedId: payload.mode === 'single' ? (payload.ids[0] || null) : null,
      pendingIds: payload.ids,
      candidateIds: candidates.map((candidate) => candidate.id),
      candidatesReady: whisperWheelCandidatesStatus.value === 'ready',
      appliedIdsAtOpen: session.appliedIds,
      appliedIdsNow: currentWhisperTargetIds(),
      channelIdAtOpen: session.channelId,
      channelIdNow: chat.curChannel?.id || '',
    });
    if (!result.ok) {
      message.warning(whisperWheelRejectMessage[result.reason] || whisperWheelRejectMessage.context);
      closeWhisperWheel({ restoreFocus: result.reason !== 'channel-changed' && session.composerWasFocused });
      return;
    }
    if (result.changed) {
      const candidateMap = new Map(candidates.map((candidate) => [candidate.id, candidate]));
      const existing = new Map(chat.whisperTargets.map((target) => [String(target?.id || '').trim(), target]));
      const nextTargets = result.targetIds
        .map((id) => {
          const candidate = candidateMap.get(id);
          if (candidate) {
            return buildWhisperTargetFromCandidate(candidate);
          }
          // 打开前已存在、暂不在候选中的接收人原样保留。
          const kept = existing.get(id);
          return kept ? { ...kept } : null;
        })
        .filter((target): target is User => !!target);
      if (nextTargets.length !== result.targetIds.length) {
        message.warning(whisperWheelRejectMessage['invalid-target']);
        closeWhisperWheel({ restoreFocus: session.composerWasFocused });
        return;
      }
      // 整体替换一次：真实目标的既有副作用（草稿快照、输入预览）只在此刻触发一次。
      chat.setWhisperTargets(nextTargets);
    }
    closeWhisperPanel();
    closeWhisperWheel({
      restoreFocus: true,
      delayMs: prefersReducedMotion() ? 0 : WHISPER_WHEEL_COMMIT_CLOSE_DELAY_MS,
    });
  };

  const handleWhisperWheelCancel = (reason: WheelCancelReason) => {
    const session = whisperWheelSession.value;
    if (!session || session.committed) {
      return;
    }
    closeWhisperWheel({
      restoreFocus: session.composerWasFocused && (reason === 'escape' || reason === 'mask' || reason === 'close'),
    });
  };

  const handleWhisperWheelRetry = () => {
    if (whisperWheelSession.value) {
      void loadWhisperCandidates();
    }
  };

  const handleWhisperWheelFallback = () => {
    const session = whisperWheelSession.value;
    if (!session || session.committed) {
      return;
    }
    closeWhisperWheel({ restoreFocus: false });
    // 空间过小：降级到原有选择弹窗（其勾选行为与原入口一致）。
    showFallback();
  };

  // 退出悄悄话选择与发送状态、切频道、失去发送资格或接收人被其他入口修改时，取消轮盘。
  watch(
    () => [
      chat.curChannel?.id || '',
      whisperWheelAvailable.value,
      whisperWheelConflict.value,
      currentWhisperTargetIds().join(','),
    ] as const,
    ([channelId, available, conflict, targetIds]) => {
      const session = whisperWheelSession.value;
      if (!session || session.committed) {
        return;
      }
      if (channelId !== session.channelId || !available || conflict || targetIds !== session.appliedIds.join(',')) {
        closeWhisperWheel({ restoreFocus: false });
      }
    },
  );

  // 打开期间按现有事件补偿刷新候选（身份、成员昵称、讨论区受众、重连）。
  // 角色/成员资格变化没有前端事件，打开时刷新一次，确认时再以最新结果校验。
  const scheduleWhisperWheelCandidateRefresh = () => {
    if (!whisperWheelSession.value || whisperWheelSession.value.committed) {
      return;
    }
    if (whisperWheelRefreshTimer) {
      clearTimeout(whisperWheelRefreshTimer);
    }
    whisperWheelRefreshTimer = setTimeout(() => {
      whisperWheelRefreshTimer = null;
      if (whisperWheelSession.value && !whisperWheelSession.value.committed) {
        void loadWhisperCandidates();
      }
    }, 250);
  };

  const handleWhisperWheelIdentitiesUpdated = (event?: any) => {
    const channelId = String(event?.argv?.options?.channelId || event?.channel?.id || '').trim();
    const current = chat.curChannel;
    if (!channelId || channelId === current?.id || channelId === (current as any)?.discussionParentId) {
      scheduleWhisperWheelCandidateRefresh();
    }
  };

  const handleWhisperWheelDiscussionUpdated = (event?: DiscussionUpdatedEvent) => {
    if (event?.discussionId === chat.curChannel?.id && event?.reason !== 'message') {
      scheduleWhisperWheelCandidateRefresh();
    }
  };

  chatEvent.on('channel-identities-updated', handleWhisperWheelIdentitiesUpdated);
  chatEvent.on('channel-member-updated', scheduleWhisperWheelCandidateRefresh);
  chatEvent.on('channel-discussion-updated', handleWhisperWheelDiscussionUpdated);
  chatEvent.on('connected', scheduleWhisperWheelCandidateRefresh);

  useWheelLongPress({
    hosts: [chatRootContainerRef],
    context: () => `${chat.curChannel?.id || ''}:${currentWhisperTargetIds().join(',')}`,
    canTrigger: () => !whisperWheelSession.value && whisperWheelAvailable.value && !whisperWheelConflict.value,
    onPressStart: () => { composerWasFocused = isComposerFocused(); },
    onTrigger: openWhisperWheel,
  });

  onBeforeUnmount(() => {
    clearWhisperWheelTimers();
    whisperWheelSession.value = null;
    chatEvent.off('channel-identities-updated', handleWhisperWheelIdentitiesUpdated);
    chatEvent.off('channel-member-updated', scheduleWhisperWheelCandidateRefresh);
    chatEvent.off('channel-discussion-updated', handleWhisperWheelDiscussionUpdated);
    chatEvent.off('connected', scheduleWhisperWheelCandidateRefresh);
  });

  return {
    whisperWheelSession, handleWhisperWheelConfirm, handleWhisperWheelCancel,
    handleWhisperWheelRetry, handleWhisperWheelFallback,
  };
}
