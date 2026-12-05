// 实时预览融入消息流：纯展示层的落位与草稿生命周期规则。
// 正式消息保持既有 displayOrder 顺序，这里只计算预览插入的位置，不改动消息本身。

/** 与 useTypingPreview 的广播截断长度一致（纯文本按 UTF-16 长度截断）。 */
export const TYPING_PREVIEW_BROADCAST_LIMIT = 3000;

const TYPING_DRAFT_ID_MAX_LENGTH = 64;
const TYPING_DRAFT_ID_PATTERN = /^[A-Za-z0-9_-]+$/;
const ENDED_DRAFT_HISTORY_LIMIT = 8;

export type TypingPreviewTimelineAnchor =
  /** 按服务端时间基准的预计 displayOrder 落位。 */
  | { kind: 'order'; order: number }
  /** 指定位置插话：紧贴目标消息上方。 */
  | { kind: 'before'; messageId: string }
  /** 指定位置插话：紧贴目标消息下方。 */
  | { kind: 'after'; messageId: string }
  /** 无可靠起点（发送时间排序、手动调序、旧客户端）：明确降级到实时末尾。 */
  | { kind: 'tail' };

export type TypingDraftPlacementPosition = 'before' | 'after';

/**
 * 草稿的明确落位（typing 协议 placement 字段）。只以正式消息为锚点，仅存连接内存，不入库。
 * auto 表示新客户端明确恢复自动；字段缺失（undefined）表示旧客户端或锚点对接收者不可见。
 */
export type TypingDraftPlacement =
  | { mode: 'auto' }
  | { mode: TypingDraftPlacementPosition; messageId: string };

const TYPING_PLACEMENT_MESSAGE_ID_MAX_LENGTH = 128;

export const normalizeTypingDraftPlacement = (raw: unknown): TypingDraftPlacement | undefined => {
  if (!raw || typeof raw !== 'object') return undefined;
  const mode = (raw as { mode?: unknown }).mode;
  if (mode === 'auto') return { mode: 'auto' };
  if (mode !== 'before' && mode !== 'after') return undefined;
  const value = (raw as { messageId?: unknown }).messageId;
  const messageId = typeof value === 'string' ? value.trim() : '';
  if (!messageId || messageId.length > TYPING_PLACEMENT_MESSAGE_ID_MAX_LENGTH) return undefined;
  return { mode, messageId };
};

/** 自己草稿的广播位置：与发送、融合预览共用同一份有效锚点解析结果。 */
export const resolveSelfTypingDraftPlacement = (
  placement: { anchorMessageId: string; position: TypingDraftPlacementPosition } | null | undefined,
): TypingDraftPlacement => (
  placement?.anchorMessageId
    ? { mode: placement.position === 'after' ? 'after' : 'before', messageId: placement.anchorMessageId }
    : { mode: 'auto' }
);

export const typingDraftPlacementSignature = (placement: TypingDraftPlacement | null | undefined) => (
  !placement ? '' : placement.mode === 'auto' ? 'auto' : `${placement.mode}:${placement.messageId}`
);

/** message.create 的位置参数：before_id 与 after_id 只提交其一，不同时附带显式 display_order。 */
export const buildMessageCreatePosition = (
  placement: { anchorMessageId: string; position?: TypingDraftPlacementPosition } | null | undefined,
): { beforeId: string } | { afterId: string } | undefined => {
  if (!placement?.anchorMessageId) return undefined;
  return placement.position === 'after'
    ? { afterId: placement.anchorMessageId }
    : { beforeId: placement.anchorMessageId };
};

export interface TypingPreviewTimelinePlacement {
  key: string;
  anchor: TypingPreviewTimelineAnchor;
  /** 同一落点内沿用独立区域的预览顺序（orderKey）。 */
  rank: number;
}

export interface TypingPreviewTimelineItem {
  kind: 'preview';
  entryKey: string;
  previewKey: string;
}

interface TimelineMessageEntryLike {
  mergedWithPrev: boolean;
}

export const isTypingPreviewTimelineItem = (entry: unknown): entry is TypingPreviewTimelineItem => (
  Boolean(entry) && (entry as TypingPreviewTimelineItem).kind === 'preview'
);

const isPositiveFinite = (value: unknown): value is number => (
  typeof value === 'number' && Number.isFinite(value) && value > 0
);

/** 融合预览遵守消息流筛选；不改变独立预览区的候选或广播状态。 */
export const isTypingPreviewVisibleInTimeline = (
  preview: { tone: 'ic' | 'ooc'; identityId?: string; isWhisper?: boolean },
  filters: {
    icFilter: string;
    whisperOnly: boolean;
    roleIds: readonly string[];
    includeRoleless: boolean;
    fromTime?: number | null;
    toTime?: number | null;
  },
) => {
  // 草稿没有正式发送时间，不能把 startedAt 当成 createdAt 参与时间筛选。
  if (filters.fromTime != null || filters.toTime != null) return false;
  if (filters.icFilter !== 'all' && preview.tone !== filters.icFilter) return false;
  if (filters.whisperOnly && !preview.isWhisper) return false;
  if (filters.roleIds.length || filters.includeRoleless) {
    // undefined 表示事件缺少身份上下文，不能将其误认为明确无角色。
    if (preview.identityId === undefined) return false;
    return preview.identityId ? filters.roleIds.includes(preview.identityId) : filters.includeRoleless;
  }
  return true;
};

export const normalizeTypingDraftId = (raw: unknown): string => {
  if (typeof raw !== 'string') return '';
  const value = raw.trim();
  if (!value || value.length > TYPING_DRAFT_ID_MAX_LENGTH || !TYPING_DRAFT_ID_PATTERN.test(value)) {
    return '';
  }
  return value;
};

export const normalizeTypingStartedAt = (raw: unknown): number | undefined => (
  isPositiveFinite(raw) ? raw : undefined
);

export const resolveSelfTypingTimelineAnchor = (options: {
  insertTargetMessageId?: string | null;
  /** 指定位置的方向；旧调用不传时沿用“插到上方”。 */
  insertTargetPosition?: TypingDraftPlacementPosition | null;
  manualOrder: boolean;
  sortBasis: string;
  /** 已对齐到服务端时间基准的输入起点。 */
  startedAtServerMs?: number | null;
}): TypingPreviewTimelineAnchor => {
  // 与 resolveSendDisplayOrder 的优先级一致：指定位置插话 > 手动调序 > 发送时间 > 输入起点。
  const insertTarget = String(options.insertTargetMessageId || '').trim();
  if (insertTarget) {
    return { kind: options.insertTargetPosition === 'after' ? 'after' : 'before', messageId: insertTarget };
  }
  if (options.manualOrder || options.sortBasis !== 'typing_start') {
    return { kind: 'tail' };
  }
  return isPositiveFinite(options.startedAtServerMs)
    ? { kind: 'order', order: options.startedAtServerMs }
    : { kind: 'tail' };
};

export const resolveRemoteTypingTimelineAnchor = (options: {
  sortBasis: string;
  startedAt?: number | null;
  /** 远端明确声明的落位；undefined 表示旧客户端或接收者看不到锚点。 */
  placement?: TypingDraftPlacement;
  /** 锚点是否在本端当前可见的消息流中。 */
  isMessageVisible?: (messageId: string) => boolean;
}): TypingPreviewTimelineAnchor => {
  const placement = options.placement;
  if (placement && placement.mode !== 'auto') {
    // 锚点不在已加载窗口或被筛选隐藏时明确降级到实时末尾，不自动拉取历史。
    return options.isMessageVisible?.(placement.messageId)
      ? { kind: placement.mode, messageId: placement.messageId }
      : { kind: 'tail' };
  }
  if (options.sortBasis !== 'typing_start' || !isPositiveFinite(options.startedAt)) {
    return { kind: 'tail' };
  }
  return { kind: 'order', order: options.startedAt };
};

const anchorsEqual = (a: TypingPreviewTimelineAnchor, b: TypingPreviewTimelineAnchor) => {
  if (a.kind !== b.kind) return false;
  if (a.kind === 'order') return a.order === (b as { order: number }).order;
  if (a.kind === 'before' || a.kind === 'after') return a.messageId === (b as { messageId: string }).messageId;
  return true;
};

export const areTypingPreviewPlacementsEqual = (
  a: readonly TypingPreviewTimelinePlacement[] | null | undefined,
  b: readonly TypingPreviewTimelinePlacement[] | null | undefined,
) => {
  if (a === b) return true;
  if (!a || !b || a.length !== b.length) return false;
  return a.every((item, index) => {
    const other = b[index];
    return item.key === other.key && item.rank === other.rank && anchorsEqual(item.anchor, other.anchor);
  });
};

export const resolveTypingPreviewInsertIndex = <E>(
  entries: readonly E[],
  anchor: TypingPreviewTimelineAnchor,
  getOrder: (entry: E) => number | null,
  getMessageId: (entry: E) => string,
) => {
  if (anchor.kind === 'before') {
    const index = entries.findIndex((entry) => getMessageId(entry) === anchor.messageId);
    return index >= 0 ? index : entries.length;
  }
  if (anchor.kind === 'after') {
    const index = entries.findIndex((entry) => getMessageId(entry) === anchor.messageId);
    return index >= 0 ? index + 1 : entries.length;
  }
  if (anchor.kind === 'order') {
    // 从末尾回溯：草稿通常位于最新的若干条消息之间，避免每次输入遍历整个窗口。
    let index = entries.length;
    while (index > 0) {
      const order = getOrder(entries[index - 1]);
      if (order === null || order <= anchor.order) break;
      index -= 1;
    }
    return index;
  }
  return entries.length;
};

const anchorSortValue = (anchor: TypingPreviewTimelineAnchor) => {
  if (anchor.kind === 'order') return anchor.order;
  if (anchor.kind === 'tail') return Number.POSITIVE_INFINITY;
  return Number.NEGATIVE_INFINITY;
};
// 同一落点内：紧贴上一条消息的 after 在前，紧贴下一条消息的 before 在后。
const anchorSortGroup = (anchor: TypingPreviewTimelineAnchor) => (anchor.kind === 'after' ? 0 : 1);

/**
 * 把预览插入正式消息条目之间。正式条目对象保持原样复用；只有紧跟预览的条目会
 * 复制一份并取消与上一条的合并，使其恢复名字与头像。没有预览时直接返回原数组。
 */
export const buildTypingPreviewTimeline = <E extends TimelineMessageEntryLike>(
  entries: readonly E[],
  placements: readonly TypingPreviewTimelinePlacement[],
  getOrder: (entry: E) => number | null,
  getMessageId: (entry: E) => string,
): Array<E | TypingPreviewTimelineItem> => {
  if (!placements.length) {
    return entries as Array<E | TypingPreviewTimelineItem>;
  }
  const buckets = new Map<number, TypingPreviewTimelinePlacement[]>();
  placements.forEach((placement) => {
    const index = resolveTypingPreviewInsertIndex(entries, placement.anchor, getOrder, getMessageId);
    const bucket = buckets.get(index);
    if (bucket) {
      bucket.push(placement);
    } else {
      buckets.set(index, [placement]);
    }
  });
  buckets.forEach((bucket) => {
    bucket.sort((a, b) => {
      const groupA = anchorSortGroup(a.anchor);
      const groupB = anchorSortGroup(b.anchor);
      if (groupA !== groupB) return groupA - groupB;
      const orderA = anchorSortValue(a.anchor);
      const orderB = anchorSortValue(b.anchor);
      if (orderA !== orderB) return orderA < orderB ? -1 : 1;
      if (a.rank !== b.rank) return a.rank < b.rank ? -1 : 1;
      return a.key.localeCompare(b.key);
    });
  });
  const result: Array<E | TypingPreviewTimelineItem> = [];
  for (let index = 0; index <= entries.length; index += 1) {
    const bucket = buckets.get(index);
    if (bucket) {
      bucket.forEach((placement) => {
        result.push({ kind: 'preview', entryKey: `typing-preview:${placement.key}`, previewKey: placement.key });
      });
    }
    if (index < entries.length) {
      const entry = entries[index];
      result.push(bucket && entry.mergedWithPrev ? { ...entry, mergedWithPrev: false } : entry);
    }
  }
  return result;
};

export const isTypingPreviewContentTruncated = (content: string, isRich: boolean) => (
  !isRich && typeof content === 'string' && content.length >= TYPING_PREVIEW_BROADCAST_LIMIT
);

/**
 * 远端草稿生命周期：记录已结束的 draftId，忽略迟到的旧预览与旧停止事件。
 * 只保留每个成员最近的少量记录，切换频道或重置时整体清空。
 */
export const createTypingDraftLifecycle = (limit = ENDED_DRAFT_HISTORY_LIMIT) => {
  const ended = new Map<string, string[]>();
  return {
    markEnded(scope: string, draftId: string) {
      if (!scope || !draftId) return;
      const list = ended.get(scope) || [];
      if (list.includes(draftId)) return;
      list.push(draftId);
      if (list.length > limit) list.splice(0, list.length - limit);
      ended.set(scope, list);
    },
    isEnded(scope: string, draftId?: string | null) {
      if (!scope || !draftId) return false;
      return ended.get(scope)?.includes(draftId) ?? false;
    },
    clear() {
      ended.clear();
    },
  };
};

/** 停止事件只结束它所属的草稿；旧客户端不带 draftId 时沿用原有行为。 */
export const shouldApplyTypingStop = (currentDraftId?: string | null, stopDraftId?: string | null) => (
  !(stopDraftId && currentDraftId && currentDraftId !== stopDraftId)
);

/**
 * 正式消息到达时是否清除该成员的预览：带 draftId 的新客户端草稿由停止事件结束，
 * 仍在进行中的草稿（如连续发送时的第二条）不能被前一条消息的回执清除。
 */
export const shouldClearTypingPreviewOnMessageCreated = (
  currentDraftId: string | null | undefined,
  draftEnded: boolean,
) => !currentDraftId || draftEnded;
