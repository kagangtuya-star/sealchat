import type { WheelMode } from '@/components/channel-member-wheel';

export interface WhisperWheelCommitInput {
  mode: WheelMode;
  /** 单选：焦点成员；多选：忽略。 */
  focusedId: string | null;
  /** 多选：本地勾选集合（有序）。 */
  pendingIds: string[];
  /** 当前有效候选的用户 ID。 */
  candidateIds: string[];
  candidatesReady: boolean;
  /** 打开轮盘时已应用的接收人 ID。 */
  appliedIdsAtOpen: string[];
  /** 确认时真实的接收人 ID。 */
  appliedIdsNow: string[];
  channelIdAtOpen: string;
  channelIdNow: string;
}

export type WhisperWheelCommitResult =
  | { ok: true; targetIds: string[]; changed: boolean }
  | { ok: false; reason: 'channel-changed' | 'targets-changed' | 'candidates-unavailable' | 'invalid-target' | 'empty' };

const sameIdList = (a: string[], b: string[]) => (
  a.length === b.length && a.every((id, index) => id === b[index])
);

/**
 * 确认前的最终核对。返回需要整体应用的接收人 ID 列表；
 * 任何失败都不改动真实目标，也绝不产出空列表（避免悄悄话意外变为公开消息）。
 */
export const resolveWhisperWheelCommit = (input: WhisperWheelCommitInput): WhisperWheelCommitResult => {
  const channelNow = String(input.channelIdNow || '').trim();
  if (!channelNow || channelNow !== String(input.channelIdAtOpen || '').trim()) {
    return { ok: false, reason: 'channel-changed' };
  }
  if (!sameIdList(input.appliedIdsAtOpen, input.appliedIdsNow)) {
    return { ok: false, reason: 'targets-changed' };
  }
  if (!input.candidatesReady) {
    return { ok: false, reason: 'candidates-unavailable' };
  }
  const candidateSet = new Set(input.candidateIds);
  let targetIds: string[];
  if (input.mode === 'single') {
    const focusedId = String(input.focusedId || '').trim();
    if (!focusedId) {
      return { ok: false, reason: 'empty' };
    }
    if (!candidateSet.has(focusedId)) {
      return { ok: false, reason: 'invalid-target' };
    }
    targetIds = [focusedId];
  } else {
    // 多选：候选中的勾选项可用；打开时已存在但暂不在候选中的接收人原样保留，不静默丢弃。
    const appliedSet = new Set(input.appliedIdsAtOpen);
    const seen = new Set<string>();
    targetIds = [];
    for (const raw of input.pendingIds) {
      const id = String(raw || '').trim();
      if (!id || seen.has(id)) {
        continue;
      }
      if (!candidateSet.has(id) && !appliedSet.has(id)) {
        return { ok: false, reason: 'invalid-target' };
      }
      seen.add(id);
      targetIds.push(id);
    }
    if (!targetIds.length) {
      return { ok: false, reason: 'empty' };
    }
  }
  return { ok: true, targetIds, changed: !sameIdList(targetIds, input.appliedIdsNow) };
};
