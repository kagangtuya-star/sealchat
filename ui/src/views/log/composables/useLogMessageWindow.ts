// 章节消息窗口：按章节分页拉取（不拉全世界），游标与 sourceVersion 绑定；
// SOURCE_CHANGED 时丢弃旧游标整体重建，绝不拼接不同版本的页。
import { computed, onBeforeUnmount, ref, shallowRef, watch, type Ref } from 'vue';
import { chatEvent } from '@/stores/chat';
import { fetchLogSectionMessages, isLogError, describeLogError, LogDomainError, type LogSourceRangeCheck } from '@/services/log/logApi';
import type { LogDesignMessage, LogFilteredAnchor, LogProtocolMessage, LogSection } from '@/types/log';
import { sectionChannels, sectionHasChannel } from '../logChannels';

const PAGE_LIMIT = 100;

type ChatMessageEvent = { message?: LogProtocolMessage & { channel?: { id?: string } }; channel?: { id?: string } };

export const useLogMessageWindow = (projectId: Ref<string>, section: Ref<LogSection | null>, options?: {
  checkRange: (projectId: string, sectionId: string) => Promise<LogSourceRangeCheck>;
}) => {
  const items = shallowRef<LogDesignMessage[]>([]);
  /** 被来源过滤移除、但仍有元素锚定的消息；与 items 同步替换或追加。 */
  const filteredAnchors = shallowRef<LogFilteredAnchor[]>([]);
  const loadedSectionId = ref('');
  const nextCursor = ref<string | null>(null);
  const sourceVersion = ref<number | null>(null);
  const loading = ref(false);
  const error = ref('');
  const errorCode = ref('');
  const staleHint = ref(false);
  const outsideRange = shallowRef<LogSourceRangeCheck | null>(null);
  // 延长后按展示顺序重取，新增消息可能把原末条挤到下一页。失败重试沿用同一边界。
  let extension: { tailId: string; limit: number; wasComplete: boolean } | null = null;
  let generation = 0;
  let controller: AbortController | null = null;
  let appending = false;
  let reloadTimer: ReturnType<typeof setTimeout> | null = null;
  let preserveScheduledWindow = false;
  let refreshPending = false;
  let disposed = false;
  let probeTimer: ReturnType<typeof setTimeout> | null = null;
  let probing: { generation: number; promise: Promise<void> } | null = null;
  let checkingRange: { generation: number; promise: Promise<void> } | null = null;
  /** 本页面发出的写入：messageId → 预期的新版本下界，用于识别自己的 WS 回声。 */
  const ownWrites = new Map<string, number>();

  const complete = computed(() => !loading.value && !error.value && nextCursor.value === null && sourceVersion.value !== null);
  const indexOf = (id: string) => items.value.findIndex((it) => it.message.id === id);
  const byId = (id: string) => items.value.find((it) => it.message.id === id) || null;

  const checkRange = (): Promise<void> => {
    const sec = section.value;
    const pid = projectId.value;
    const gen = generation;
    if (disposed || !options || !sec || !pid) return Promise.resolve();
    if (checkingRange?.generation === gen) return checkingRange.promise;
    const request = { generation: gen, promise: Promise.resolve() };
    checkingRange = request;
    request.promise = options.checkRange(pid, sec.id).then((result) => {
      if (!disposed && gen === generation && pid === projectId.value && sec.id === section.value?.id) outsideRange.value = result;
    }).catch(() => {
      // 仅作提示，失败后保留现有范围，下次返回或通知时重试。
    }).finally(() => {
      if (checkingRange === request) checkingRange = null;
    });
    return request.promise;
  };

  const cancel = () => {
    generation += 1;
    controller?.abort();
    controller = null;
    appending = false;
  };

  /** 每次请求一页；保窗刷新暂存各页，完整取得原窗口大小后再整体替换。 */
  const loadPage = async (append = false, retries = 0, preserveCount?: number): Promise<void> => {
    cancel();
    const sec = section.value;
    const pid = projectId.value;
    if (!sec || !pid) {
      loading.value = false;
      return;
    }
    const gen = generation;
    refreshPending = false;
    const ctrl = new AbortController();
    controller = ctrl;
    appending = append;
    loading.value = true;
    error.value = '';
    errorCode.value = '';
    let cursor = append ? nextCursor.value : null;
    let version = append ? sourceVersion.value : null;
    try {
      const incoming: LogDesignMessage[] = [];
      const incomingAnchors: LogFilteredAnchor[] = [];
      const boundary = extension;
      let foundTail = false;
      do {
        const window = await fetchLogSectionMessages(pid, sec.id, cursor, PAGE_LIMIT, ctrl.signal);
        if (gen !== generation) return;
        if (version !== null && window.sourceVersion !== version) {
          throw new LogDomainError('SOURCE_CHANGED', '来源消息已变化，需要重新加载');
        }
        incoming.push(...window.items);
        if (boundary && !foundTail) foundTail = window.items.some(it => it.message.id === boundary.tailId);
        incomingAnchors.push(...(window.filteredAnchors || []));
        version = window.sourceVersion;
        cursor = window.nextCursor;
      } while (cursor !== null && preserveCount !== undefined && (
        incoming.length < preserveCount ||
        (boundary && !foundTail && incoming.length < boundary.limit) ||
        (boundary?.wasComplete && incoming.length === preserveCount)
      ));
      extension = null;
      items.value = append ? items.value.concat(incoming) : incoming;
      filteredAnchors.value = append ? filteredAnchors.value.concat(incomingAnchors) : incomingAnchors;
      sourceVersion.value = version;
      nextCursor.value = cursor;
      loadedSectionId.value = sec.id;
      staleHint.value = false;
    } catch (err) {
      if (gen !== generation || ctrl.signal.aborted) return;
      if (isLogError(err, 'SOURCE_CHANGED')) {
        // 旧游标可能比排序回声更早失效。多页窗口要从新游标重建，期间保留原预览。
        const count = preserveCount ?? (append && (items.value.length > PAGE_LIMIT || preserveScheduledWindow)
          ? items.value.length
          : undefined);
        if (count === undefined) {
          items.value = [];
          filteredAnchors.value = [];
          nextCursor.value = null;
          sourceVersion.value = null;
        }
        if (retries < 3) {
          await loadPage(false, retries + 1, count);
          return;
        }
      }
      error.value = describeLogError(err, '加载消息失败');
      errorCode.value = (err as any)?.code || '';
    } finally {
      if (gen === generation) {
        appending = false;
        loading.value = false;
        if (refreshPending) {
          refreshPending = false;
          scheduleReload(150, true);
        } else if (!append) void checkRange();
      }
    }
  };

  /** 来源切换加载第一页；同来源刷新从新游标重建原窗口。 */
  const load = (options?: { preserveWindow?: boolean }) => {
    if (reloadTimer) clearTimeout(reloadTimer);
    reloadTimer = null;
    preserveScheduledWindow = false;
    return loadPage(false, 0, options?.preserveWindow || extension ? items.value.length : undefined);
  };

  const loadMore = async () => {
    if (loading.value || nextCursor.value === null) return;
    await loadPage(true);
  };

  const cancelLoadMore = () => {
    if (!appending) return;
    cancel();
    loading.value = false;
  };

  const scheduleReload = (delay = 800, preserveWindow = true) => {
    if (reloadTimer) clearTimeout(reloadTimer);
    preserveScheduledWindow ||= preserveWindow;
    reloadTimer = setTimeout(() => {
      reloadTimer = null;
      const preserveWindow = preserveScheduledWindow;
      preserveScheduledWindow = false;
      void load({ preserveWindow });
    }, delay);
  };

  /** 自己的命令成功后，以服务端返回版本就地更新（能力保持不变，下一次重载以服务端为准）。 */
  const applyServerMessage = (message: LogProtocolMessage | null | undefined) => {
    if (!message?.id) return;
    const idx = indexOf(message.id);
    if (idx < 0) return;
    const prev = items.value[idx];
    const version = typeof message.version === 'number' ? message.version : prev.version + 1;
    if (version < prev.version) return;
    if (section.value?.source.includeOoc === false && message.icMode?.toLowerCase() === 'ooc') {
      removeLocal(message.id);
      return;
    }
    const next = items.value.slice();
    // 嵌入展开由服务端按原文投影：原文变化后旧展开作废，可能成为嵌入（站内链接含 #/）时重载取新投影。
    const contentChanged = typeof message.content === 'string' && message.content !== prev.message.content;
    // 是否移除、移除后剩什么由服务端判定：过滤片段在重载前保持原展示，避免闪现应移除的内容。
    const filtered = contentChanged && !!(section.value?.source.removeDiceCommands || section.value?.source.removeImages);
    const presentation = filtered ? { ...prev.presentation, content: prev.presentation?.content ?? prev.message.content }
      : contentChanged && prev.presentation?.embed ? { ...prev.presentation, embed: undefined } : prev.presentation;
    next[idx] = { ...prev, message: { ...prev.message, ...message }, version, presentation };
    items.value = next;
    ownWrites.set(message.id, version);
    if (filtered) scheduleReload(150);
    else if (contentChanged && (prev.presentation?.embed || message.content!.includes('#/'))) scheduleReload();
  };

  const removeLocal = (id: string) => {
    const idx = indexOf(id);
    if (idx < 0) return;
    const next = items.value.slice();
    next.splice(idx, 1);
    items.value = next;
  };

  const markOwnWrite = (id: string, expectedAtLeast: number) => ownWrites.set(id, expectedAtLeast);

  /** 排序已在服务端提交后，与新元素锚点同步更新预览；随后仍从新游标校准窗口。 */
  const placeLocal = (ids: string | string[], placement: { beforeId?: string; afterId?: string }) => {
    const selected = new Set(typeof ids === 'string' ? [ids] : ids);
    const moving = items.value.filter(it => selected.has(it.message.id));
    if (moving.length !== selected.size) return;
    const rest = items.value.filter((it) => !selected.has(it.message.id));
    const index = placement.beforeId ? rest.findIndex((it) => it.message.id === placement.beforeId)
      : placement.afterId ? rest.findIndex((it) => it.message.id === placement.afterId) + 1 : 0;
    if (index < 0 || (placement.afterId && !rest.some((it) => it.message.id === placement.afterId))) return;
    rest.splice(index, 0, ...moving);
    items.value = rest;
  };

  // ---- 既有消息事件同步：只处理本章节来源频道；按引用注册与注销 ----

  const eventChannel = (e: ChatMessageEvent) => e?.channel?.id || e?.message?.channel?.id || '';
  // 合并多频道片段：任一来源频道的消息都相关。
  const relevant = (e: ChatMessageEvent) => !!section.value && sectionHasChannel(section.value.source, eventChannel(e));

  const onUpdated = (e: ChatMessageEvent) => {
    if (!relevant(e) || !e.message?.id) return;
    const current = byId(e.message.id);
    if (!current) return;
    const incoming = typeof e.message.version === 'number' ? e.message.version : null;
    const own = ownWrites.get(e.message.id);
    if (incoming !== null && incoming <= current.version) return; // 回声或旧事件
    if (incoming !== null && own !== undefined && incoming <= own) return;
    if (incoming === null) {
      scheduleReload();
      return;
    }
    applyServerMessage(e.message);
    ownWrites.delete(e.message.id);
  };
  const onRemoved = (e: ChatMessageEvent) => {
    if (!relevant(e) || !e.message?.id) return;
    if (byId(e.message.id)) scheduleReload(300);
  };
  const onStructural = (e: ChatMessageEvent, preserveWindow = true) => {
    if (!relevant(e)) return;
    const created = e.message?.createdAt;
    const toTime = section.value ? Date.parse(section.value.source.toTime) : NaN;
    if (typeof created === 'number' && Number.isFinite(toTime) && created > toTime) {
      void checkRange();
      return;
    }
    staleHint.value = true;
    scheduleReload(1200, preserveWindow);
  };
  const onReordered = (e: ChatMessageEvent) => onStructural(e, true);
  const onConnected = () => {
    // 重连不假设补发全部历史事件：用 sourceVersion 校验后重载。
    void probe();
  };
  const onSourceChanged = (event: { projectId: string; channelId: string }) => {
    if (disposed || event.projectId !== projectId.value || !section.value || !sectionHasChannel(section.value.source, event.channelId)) return;
    staleHint.value = true;
    if (loading.value) refreshPending = true;
    else scheduleReload(150, true);
  };

  chatEvent.on('message-updated' as any, onUpdated as any);
  chatEvent.on('message-deleted' as any, onRemoved as any);
  chatEvent.on('message-removed' as any, onRemoved as any);
  chatEvent.on('message-reordered' as any, onReordered as any);
  chatEvent.on('message-created' as any, onStructural as any);
  chatEvent.on('message-archived' as any, onStructural as any);
  chatEvent.on('message-unarchived' as any, onStructural as any);
  chatEvent.on('connected' as any, onConnected as any);
  chatEvent.on('log-project-source-changed', onSourceChanged);

  /** 轻量探测：比较 sourceVersion，不一致则整体重载。 */
  const probe = (): Promise<void> => {
    const sec = section.value;
    const pid = projectId.value;
    const gen = generation;
    if (disposed || !sec) return Promise.resolve();
    if (loading.value) {
      refreshPending = true;
      return Promise.resolve();
    }
    if (sourceVersion.value === null) return Promise.resolve();
    if (probing?.generation === gen) return probing.promise;
    const request = { generation: gen, promise: Promise.resolve() };
    probing = request;
    request.promise = (async () => {
      try {
        const w = await fetchLogSectionMessages(pid, sec.id, null, 1);
        if (disposed || gen !== generation || projectId.value !== pid || section.value?.id !== sec.id) return;
        if (w.sourceVersion !== sourceVersion.value) {
          staleHint.value = true;
          await load({ preserveWindow: true });
        } else await checkRange();
      } catch {
        // 探测失败不打断编辑；下一次操作会给出明确错误。
      } finally {
        if (probing === request) probing = null;
      }
    })();
    return request.promise;
  };
  const onVisible = () => {
    if (disposed || document.visibilityState !== 'visible') return;
    if (probeTimer) clearTimeout(probeTimer);
    probeTimer = setTimeout(() => {
      probeTimer = null;
      void probe();
    }, 100);
  };
  document.addEventListener('visibilitychange', onVisible);
  document.defaultView?.addEventListener('focus', onVisible);

  watch([() => projectId.value, () => section.value?.id, () => {
    const s = section.value?.source;
    return s && JSON.stringify([sectionChannels(s), s.mergeMode ?? 'time', s.fromTime, !!s.fromExclusive, s.includeOoc, s.includeArchived, [...(s.identityIds || [])].sort(), !!s.removeDiceCommands, !!s.removeImages]);
  }, () => section.value?.source.toTime], ([pid, id, filters, end], [oldPid, oldId, oldFilters, oldEnd]) => {
    if (pid === oldPid && id && id === oldId && filters === oldFilters && end && oldEnd
      && Date.parse(end) > Date.parse(oldEnd) && loadedSectionId.value === id && items.value.length) {
      // 旧游标绑定原草稿，不能追加；末条被并发删除时也只在预计新增量内补页。
      const count = items.value.length;
      extension = {
        tailId: items.value[count - 1].message.id,
        limit: (extension?.limit ?? count) + (outsideRange.value?.count || PAGE_LIMIT),
        wasComplete: extension?.wasComplete ?? nextCursor.value === null,
      };
      outsideRange.value = null;
      nextCursor.value = null;
      void load({ preserveWindow: true });
      return;
    }
    extension = null;
    items.value = [];
    filteredAnchors.value = [];
    loadedSectionId.value = '';
    nextCursor.value = null;
    sourceVersion.value = null;
    error.value = '';
    errorCode.value = '';
    outsideRange.value = null;
    refreshPending = false;
    if (reloadTimer) clearTimeout(reloadTimer);
    reloadTimer = null;
    preserveScheduledWindow = false;
    ownWrites.clear();
    void load();
  }, { immediate: true });
  watch(() => !!section.value?.source.showQuoteContent, () => {
    if (items.value.length) void load({ preserveWindow: true });
  });

  onBeforeUnmount(() => {
    disposed = true;
    cancel();
    if (reloadTimer) clearTimeout(reloadTimer);
    if (probeTimer) clearTimeout(probeTimer);
    chatEvent.off('message-updated' as any, onUpdated as any);
    chatEvent.off('message-deleted' as any, onRemoved as any);
    chatEvent.off('message-removed' as any, onRemoved as any);
    chatEvent.off('message-reordered' as any, onReordered as any);
    chatEvent.off('message-created' as any, onStructural as any);
    chatEvent.off('message-archived' as any, onStructural as any);
    chatEvent.off('message-unarchived' as any, onStructural as any);
    chatEvent.off('connected' as any, onConnected as any);
    chatEvent.off('log-project-source-changed', onSourceChanged);
    document.removeEventListener('visibilitychange', onVisible);
    document.defaultView?.removeEventListener('focus', onVisible);
  });

  return {
    items,
    filteredAnchors,
    loadedSectionId,
    nextCursor,
    sourceVersion,
    loading,
    error,
    errorCode,
    complete,
    staleHint,
    outsideRange,
    byId,
    indexOf,
    load,
    loadMore,
    cancelLoadMore,
    probe,
    applyServerMessage,
    removeLocal,
    markOwnWrite,
    placeLocal,
    scheduleReload,
  };
};

export type LogMessageWindowController = ReturnType<typeof useLogMessageWindow>;
