// 草稿控制器：整文档 CAS 保存，一次一个在途 PUT；后续编辑排队合并。
// 保存成功但本地已有新编辑时只推进基版本并继续保存，不用旧响应覆盖新输入。
// 多人协作：版本冲突或收到他人保存的通知时，先把本地修改三方合并到服务端最新版本上；
// 只有同一处被双方改成不同的值才进入冲突状态。
import { computed, onBeforeUnmount, ref, shallowRef, watch, type Ref } from 'vue';
import { isLogError, saveLogDraft, describeLogError, LogDomainError } from '@/services/log/logApi';
import type { LogDraft } from '@/types/log';
import type { DraftPlacement } from '../logDropOps';
import { cloneJson } from '../logDraftOps';
import { mergeLogDrafts, sameJson } from '../logDraftMerge';
import { pruneChannelMarks, validateChannelMarks } from '../logChannels';

export type DraftSaveStatus = 'saved' | 'dirty' | 'saving' | 'error' | 'conflict';

const DEBOUNCE_MS = 800;
const MAX_DRAFT_BYTES = 2 * 1024 * 1024;
/** 连续合并后仍保存冲突的上限，防止与他人的高频保存无限追赶。 */
const MAX_REBASE_STREAK = 5;
const HISTORY_LIMIT = 50;
const HISTORY_MERGE_MS = 500;

export interface LogDraftEditOptions { mergeKey?: string; history?: false }
export type UpdateLogDraft = (mutate: (next: LogDraft) => void, options?: LogDraftEditOptions) => boolean;
export type LogHistoryDirection = 'undo' | 'redo';
type HistoryEntry = { id: number } & (
  | { kind: 'draft'; before: LogDraft; after: LogDraft }
  | { kind: 'command'; replay: () => Promise<void> }
);

export type LatestLogDraft = { projectId: string; draftVersion: number; draft: LogDraft };

export interface LogDraftOptions {
  /** 读取服务端最新草稿；提供后，保存或版本操作冲突时先尝试合并本地修改。 */
  fetchLatest?: () => Promise<LatestLogDraft>;
  /** 冲突后合并了服务端版本（不经过 invalidate）时调用，调用方据此刷新依赖已保存版本的状态。 */
  onRebased?: () => void;
}

export const useLogDraft = (projectId: Ref<string>, initial: { draftVersion: number; draft: LogDraft }, options: LogDraftOptions = {}) => {
  const draft = shallowRef<LogDraft>(cloneJson(initial.draft));
  const draftVersion = ref(initial.draftVersion);
  const status = ref<DraftSaveStatus>('saved');
  const lastError = ref('');
  const conflictVersion = ref<number | null>(null);
  let savedSnapshot = JSON.stringify(initial.draft);
  let timer: ReturnType<typeof setTimeout> | null = null;
  let inFlight: Promise<void> | null = null;
  let elementWrite: Promise<void> | null = null;
  let disposed = false;
  const paused = ref(false);
  /** 同一工程版本链上的其他 CAS 操作（排除集、发布、下架）与草稿保存串行执行。 */
  let chain: Promise<unknown> = Promise.resolve();
  let rebaseStreak = 0;
  let adoptionSerial = 0;
  let generation = 0;
  let sequence = 0;
  let editSerial = 0;
  let newestNotice = 0;
  let externalDataNotice = 0;
  const historyEpoch = ref(0);
  const past = shallowRef<HistoryEntry[]>([]);
  const future = shallowRef<HistoryEntry[]>([]);
  const historyBusy = ref(false);
  const versionedBusy = ref(0);
  let mergeGroup: { id: number; key: string; time: number } | null = null;
  const breakHistoryGroup = () => { mergeGroup = null; };
  const clearHistory = () => {
    breakHistoryGroup();
    historyEpoch.value++;
    past.value = [];
    future.value = [];
  };
  const undoCount = computed(() => past.value.length);
  const redoCount = computed(() => future.value.length);
  const canReplay = computed(() => !historyBusy.value && !versionedBusy.value && !paused.value && status.value !== 'conflict');
  const canUndo = computed(() => canReplay.value && undoCount.value > 0);
  const canRedo = computed(() => canReplay.value && redoCount.value > 0);
  const appendPast = (entry: HistoryEntry) => {
    past.value = [...past.value, entry].sort((a, b) => a.id - b.id).slice(-HISTORY_LIMIT);
  };
  const record = (entry: HistoryEntry) => {
    editSerial++;
    future.value = [];
    appendPast(entry);
  };
  const recordDraft = (before: LogDraft, after: LogDraft, id: number, key?: string) => {
    if (sameJson(before, after)) return;
    const previous = past.value.at(-1);
    const now = Date.now();
    if (key && mergeGroup?.key === key && previous?.kind === 'draft' && previous.id === mergeGroup.id
      && now >= mergeGroup.time && now - mergeGroup.time <= HISTORY_MERGE_MS) {
      id = previous.id;
      past.value = past.value.slice(0, -1);
      if (!sameJson(previous.before, after)) record({ kind: 'draft', id, before: previous.before, after });
    } else {
      record({ kind: 'draft', id, before, after });
    }
    mergeGroup = key && past.value.at(-1)?.id === id ? { id, key, time: now } : null;
  };

  /** 状态会被其他异步流程改写；await 之后用函数读取，避免沿用 await 之前的类型收窄。 */
  const inConflict = () => status.value === 'conflict';

  const dirty = computed(() => status.value === 'dirty' || status.value === 'saving' || status.value === 'error');
  const matchesSaved = (next = draft.value) => JSON.stringify(next) === savedSnapshot
    || sameJson(next, JSON.parse(savedSnapshot));

  const schedule = () => {
    if (timer) clearTimeout(timer);
    timer = setTimeout(() => {
      timer = null;
      if (!paused.value && !elementWrite) void save();
    }, DEBOUNCE_MS);
  };

  const applyDraft = (next: LogDraft) => {
    draft.value = next;
    if (inFlight || elementWrite || !matchesSaved(next)) {
      if (status.value !== 'saving') status.value = 'dirty';
      if (!paused.value) schedule();
    } else {
      if (timer) clearTimeout(timer);
      timer = null;
      status.value = 'saved';
      lastError.value = '';
    }
  };

  /** 以不可变方式修改草稿；无变化仍返回 true，表示调用未被拒绝。 */
  const update: UpdateLogDraft = (mutate, edit) => {
    if (status.value === 'conflict') return false;
    const before = draft.value;
    const working = cloneJson(before);
    mutate(working);
    // 删除片段或减少频道后，失效的频道标识随同一次修改清理，否则服务端会拒绝整份草稿。
    pruneChannelMarks(working);
    const next = cloneJson(working);
    if (sameJson(before, next)) return true;
    // 旧版正文覆盖清理属于正文流程；此边界也保护回放中的旧快照。
    if (edit?.history === false || !sameJson(before.messageContentOverrides, next.messageContentOverrides)) clearHistory();
    else recordDraft(before, next, ++sequence, edit?.mergeKey);
    applyDraft(next);
    return true;
  };

  const replay = async (direction: LogHistoryDirection) => {
    if (!(direction === 'undo' ? canUndo : canRedo).value) return false;
    breakHistoryGroup();
    const from = direction === 'undo' ? past : future;
    const entry = from.value.at(-1)!;
    const epoch = historyEpoch.value;
    const serial = editSerial;
    historyBusy.value = true;
    try {
      if (entry.kind === 'draft') {
        const [base, target] = direction === 'undo' ? [entry.after, entry.before] : [entry.before, entry.after];
        const result = sameJson(base, draft.value)
          ? { ok: true as const, draft: cloneJson(target) }
          : mergeLogDrafts(base, target, draft.value);
        if (!result.ok) throw new Error(`排版历史与当前草稿冲突：${result.conflicts.slice(0, 3).join('、')}`);
        if (!sameJson(result.draft, draft.value)) applyDraft(result.draft);
      } else {
        await entry.replay();
      }
      if (epoch !== historyEpoch.value) return true;
      from.value = from.value.filter(item => item !== entry);
      if (direction === 'redo') appendPast(entry);
      else if (serial === editSerial) future.value = [...future.value, entry];
      return true;
    } finally {
      historyBusy.value = false;
      breakHistoryGroup();
    }
  };

  /**
   * 把本地修改合并到服务端最新版本：基版本为最近一次保存成功的快照。
   * 合并成功后采纳最新版本号，剩余的本地差异继续按普通保存流程写入；无法合并时进入冲突状态。
   */
  const adoptLatest = (latest: LatestLogDraft) => {
    adoptionSerial++;
    breakHistoryGroup();
    const base = JSON.parse(savedSnapshot) as LogDraft;
    const documentChanged = !sameJson(base, latest.draft);
    const externalDataChanged = externalDataNotice > draftVersion.value && externalDataNotice <= latest.draftVersion;
    const result = documentChanged ? mergeLogDrafts(base, draft.value, latest.draft) : { ok: true as const, draft: draft.value };
    if (!result.ok) {
      clearHistory();
      status.value = 'conflict';
      conflictVersion.value = latest.draftVersion;
      const shown = result.conflicts.slice(0, 3).join('、');
      lastError.value = `你和其他设计者同时修改了${shown}${result.conflicts.length > 3 ? '等' : ''}，本地修改未保存`;
      return false;
    }
    if (documentChanged || externalDataChanged) clearHistory();
    if (externalDataNotice <= latest.draftVersion) externalDataNotice = 0;
    savedSnapshot = JSON.stringify(latest.draft);
    draftVersion.value = latest.draftVersion;
    const json = JSON.stringify(result.draft);
    draft.value = JSON.parse(json) as LogDraft;
    lastError.value = '';
    status.value = matchesSaved() ? 'saved' : 'dirty';
    return true;
  };

  /** 冲突后读取最新版本并合并；已与最新版本同步也视为成功。 */
  const rebaseFromServer = async () => {
    const fetchLatest = options.fetchLatest;
    if (!fetchLatest || rebaseStreak >= MAX_REBASE_STREAK) return false;
    rebaseStreak += 1;
    const pid = projectId.value;
    const started = generation;
    try {
      const latest = await fetchLatest();
      if (disposed || started !== generation || status.value === 'conflict' || projectId.value !== pid || latest.projectId !== pid) return false;
      if (latest.draftVersion <= draftVersion.value) return true;
      return adoptLatest(latest);
    } catch {
      return false;
    }
  };

  const save = (): Promise<void> => {
    if (disposed || status.value === 'conflict') return Promise.resolve();
    if (elementWrite) return elementWrite.then(() => save());
    if (inFlight) return inFlight.then(() => (!matchesSaved() ? save() : undefined));
    const snapshot = JSON.stringify(draft.value);
    if (matchesSaved()) {
      status.value = 'saved';
      lastError.value = '';
      return Promise.resolve();
    }
    if (new Blob([snapshot]).size > MAX_DRAFT_BYTES) {
      status.value = 'error';
      lastError.value = '草稿超过 2MB，无法保存；请减少元素或长文本';
      return Promise.resolve();
    }
    const marksError = validateChannelMarks(draft.value);
    if (marksError) {
      status.value = 'error';
      lastError.value = marksError;
      return Promise.resolve();
    }
    const expected = draftVersion.value;
    const pid = projectId.value;
    const started = generation;
    const payload = JSON.parse(snapshot) as LogDraft;
    status.value = 'saving';
    const run = async () => {
      try {
        const result = await saveLogDraft(pid, expected, payload);
        if (disposed || generation !== started || pid !== projectId.value || status.value === 'conflict') return;
        draftVersion.value = result.draftVersion;
        savedSnapshot = snapshot;
        rebaseStreak = 0;
        lastError.value = '';
        status.value = matchesSaved() ? 'saved' : 'dirty';
      } catch (error) {
        if (disposed || generation !== started || pid !== projectId.value || status.value === 'conflict') return;
        if (isLogError(error, 'VERSION_CONFLICT')) {
          if (await rebaseFromServer()) {
            if (status.value === 'saving') status.value = matchesSaved() ? 'saved' : 'dirty';
            options.onRebased?.();
            return;
          }
          if (disposed || generation !== started || pid !== projectId.value || inConflict()) return;
          clearHistory();
          status.value = 'conflict';
          const v = Number((error as any).details?.draftVersion);
          conflictVersion.value = Number.isFinite(v) ? v : null;
          lastError.value = '工程已在别处被修改（其他设计者、管理设置或发布），本地修改未保存';
        } else {
          status.value = matchesSaved() ? 'saved' : 'error';
          lastError.value = status.value === 'saved' ? '' : describeLogError(error, '保存失败');
        }
      }
    };
    inFlight = run().finally(() => {
      inFlight = null;
    });
    return inFlight.then(() => {
      if (!disposed && status.value === 'dirty') schedule();
    });
  };

  /** 立即保存待写入的修改并等待结果（发布、排除等操作前调用）。 */
  const flush = async () => {
    if (timer) {
      clearTimeout(timer);
      timer = null;
    }
    await save();
    if (inFlight) await inFlight;
    return status.value === 'saved';
  };

  /**
   * 串行执行会推进工程版本的其他 CAS 操作：先落盘草稿，再以当前版本执行，成功后采纳新版本。
   */
  const runVersioned = <T>(op: (expectedVersion: number) => Promise<{ value: T; draftVersion: number | null }>, replaying = false): Promise<T> => {
    const started = generation;
    const pid = projectId.value;
    const epoch = historyEpoch.value;
    const adopted = adoptionSerial;
    const ensureCurrent = () => {
      if (disposed || generation !== started || pid !== projectId.value || (replaying && (epoch !== historyEpoch.value || adopted !== adoptionSerial))) {
        throw new Error('工程或排版历史已变化，请重试');
      }
    };
    versionedBusy.value++;
    breakHistoryGroup();
    const task = chain.then(async () => {
      ensureCurrent();
      const ok = await flush();
      if (!ok) throw new Error(lastError.value || (status.value === 'conflict' ? '草稿存在冲突，请先处理' : '草稿尚未保存成功，请稍后重试'));
      ensureCurrent();
      try {
        const { value, draftVersion: next } = await op(draftVersion.value);
        if (disposed || generation !== started || pid !== projectId.value) return value;
        if (next !== null && next > draftVersion.value) draftVersion.value = next;
        return value;
      } catch (error) {
        if (!replaying && isLogError(error, 'VERSION_CONFLICT') && status.value !== 'conflict') {
          // 期间可能有本地自动保存在途：等它落定，避免两次合并互相覆盖。
          if (inFlight) await inFlight;
          if (!inConflict() && await rebaseFromServer()) {
            if (status.value === 'dirty' && !paused.value && !timer) schedule();
            options.onRebased?.();
            throw new LogDomainError('VERSION_CONFLICT', '工程刚被其他设计者更新，已同步最新版本，请重试');
          }
          if (!inConflict()) {
            clearHistory();
            status.value = 'conflict';
            lastError.value = '工程版本已变化，请重新加载';
          }
        }
        throw error;
      }
    }).finally(() => { versionedBusy.value--; });
    chain = task.catch(() => undefined);
    return task;
  };

  /** 采纳排序或排除事务已保存的锚点；期间的新编辑仍保留为待保存。 */
  const placeElements = <T extends number | { draftVersion: number; placements?: DraftPlacement[] }>(
    placements: DraftPlacement[], op: (expectedVersion: number) => Promise<T>, afterCommit?: () => void,
    mode: 'draft' | 'command' | 'replay' = 'command', makeReplay?: (result: T) => (() => Promise<void>) | undefined,
  ) => runVersioned(async (expected) => {
    const id = ++sequence;
    const epoch = historyEpoch.value;
    const started = generation;
    const pid = projectId.value;
    let finishWrite!: () => void;
    elementWrite = new Promise<void>((resolve) => { finishWrite = resolve; });
    try {
      const baseline = JSON.parse(savedSnapshot) as LogDraft;
      const before = mode === 'draft' ? cloneJson(baseline) : null;
      const committed = await op(expected);
      if (disposed || started !== generation || projectId.value !== pid) return { value: committed, draftVersion: null };
      const nextVersion = typeof committed === 'number' ? committed : committed.draftVersion;
      const changes = typeof committed === 'number' ? placements : committed.placements || placements;
      if (status.value === 'conflict') throw new Error(lastError.value);
      const next = cloneJson(draft.value);
      const savedElements = new Map(baseline.elements.map((e) => [e.id, e]));
      const currentElements = new Map(next.elements.map((e) => [e.id, e]));
      const applyPlacement = (target: LogDraft['elements'][number], placement: DraftPlacement) => {
        target.anchor = cloneJson(placement.anchor);
        target.order = placement.order;
      };
      const atPlacement = (a: LogDraft['elements'][number] | undefined, b: LogDraft['elements'][number]) =>
        !!a && a.order === b.order && sameJson(a.anchor, b.anchor);
      // Edits made while a request was pending follow the committed placement in
      // the timeline. Rewrite their preimages only until they change that placement.
      const rebasedEntries = new Map<number, HistoryEntry>();
      for (const placement of changes) {
        const old = savedElements.get(placement.elementId);
        const current = currentElements.get(placement.elementId);
        if (!old) continue;
        let changedWhilePending = false;
        if (epoch === historyEpoch.value) {
          for (const original of past.value) {
            if (original.id <= id || original.kind !== 'draft') continue;
            const entry = rebasedEntries.get(original.id) ?? { ...original, before: cloneJson(original.before), after: cloneJson(original.after) };
            if (entry.kind !== 'draft') continue;
            const prior = entry.before.elements.find(el => el.id === placement.elementId);
            if (!prior || !atPlacement(prior, old)) {
              changedWhilePending = true;
              break;
            }
            applyPlacement(prior, placement);
            rebasedEntries.set(entry.id, entry);
            const latest = entry.after.elements.find(el => el.id === placement.elementId);
            if (!latest || !atPlacement(latest, old)) {
              changedWhilePending = true;
              break;
            }
            applyPlacement(latest, placement);
          }
        }
        if (!changedWhilePending && current && atPlacement(current, old)) applyPlacement(current, placement);
        applyPlacement(old, placement);
      }
      if (rebasedEntries.size) past.value = past.value.map(entry => rebasedEntries.get(entry.id) ?? entry);
      savedSnapshot = JSON.stringify(baseline);
      if (externalDataNotice === nextVersion) externalDataNotice = 0;
      draftVersion.value = nextVersion;
      draft.value = next;
      afterCommit?.();
      lastError.value = '';
      status.value = matchesSaved(next) ? 'saved' : 'dirty';
      if (epoch === historyEpoch.value) {
        if (before) recordDraft(before, baseline, id);
        else if (mode === 'command') {
          const action = makeReplay?.(committed);
          if (action) record({ kind: 'command', id, replay: action });
        }
      }
      return { value: committed, draftVersion: nextVersion };
    } finally {
      elementWrite = null;
      finishWrite();
      if (!paused.value && status.value === 'dirty') schedule();
    }
  }, mode === 'replay');

  /** 冲突后由用户选择重新加载：丢弃本地未保存修改，采用服务端版本。 */
  const reset = (next: { draftVersion: number; draft: LogDraft }) => {
    generation++;
    newestNotice = 0;
    externalDataNotice = 0;
    clearHistory();
    if (timer) clearTimeout(timer);
    timer = null;
    draft.value = cloneJson(next.draft);
    draftVersion.value = next.draftVersion;
    savedSnapshot = JSON.stringify(next.draft);
    rebaseStreak = 0;
    conflictVersion.value = null;
    lastError.value = '';
    status.value = 'saved';
  };

  /**
   * 收到版本推进通知：本地无修改时直接采用最新版本；有修改时合并到最新版本上。
   * 在途写入可能就是这条通知的来源（HTTP 保存的回声会先于响应到达），先等它落定再比较版本。
   * 返回 true 表示已采纳新版本。
   */
  const invalidate = async (version: number, fetch: () => Promise<LatestLogDraft>, changesExternalData = false) => {
    if (disposed || !Number.isSafeInteger(version) || version <= draftVersion.value) return false;
    newestNotice = Math.max(version, newestNotice);
    if (changesExternalData) externalDataNotice = Math.max(version, externalDataNotice);
    const started = generation;
    while (inFlight || elementWrite) {
      await (elementWrite || inFlight);
      if (disposed || started !== generation) return false;
    }
    if (version < newestNotice || version <= draftVersion.value || status.value === 'conflict') return false;
    const pid = projectId.value;
    const conflict = (message: string) => {
      clearHistory();
      status.value = 'conflict';
      conflictVersion.value = newestNotice;
      lastError.value = message;
      return false;
    };
    try {
      const next = await fetch();
      if (disposed || started !== generation || projectId.value !== pid || version < newestNotice || draftVersion.value >= newestNotice) return false;
      if (next.projectId !== pid || next.draftVersion < newestNotice) return conflict('工程草稿已变化，未能取得对应版本，请重新加载');
      // 读取期间开始的新写入会由自己的 CAS 检出冲突并合并。
      if (inFlight || elementWrite || inConflict()) return false;
      if (!adoptLatest(next)) return false;
      if (status.value === 'dirty' && !paused.value) schedule();
      return true;
    } catch {
      if (disposed || started !== generation || projectId.value !== pid || draftVersion.value >= version || version < newestNotice) return false;
      // 本地有修改时保留：下一次保存的 CAS 冲突会再次尝试合并。
      if (status.value !== 'saved') return false;
      return conflict('工程草稿已在别处变化，读取最新版本失败，请重新加载');
    }
  };

  /** 发布任务运行期间暂停自动保存，避免草稿 CAS 打断发布的版本检查。 */
  const pause = () => {
    paused.value = true;
  };
  const resume = () => {
    paused.value = false;
    if (status.value === 'dirty') schedule();
  };
  /**
   * 已确认的服务端操作把版本从 from 推进到 to 且未改变草稿内容（例如发布完成只做版本 +1）。
   * 只有本地基版本仍是 from 时才采纳；本地未保存的修改保留，随后以新版本继续保存。
   */
  const adoptVersion = (from: number, to: number) => {
    if (draftVersion.value === from && to > from && status.value !== 'conflict') {
      draftVersion.value = to;
      return true;
    }
    return false;
  };

  const localSnapshotJson = () => JSON.stringify(draft.value, null, 2);

  const onBeforeUnload = (e: BeforeUnloadEvent) => {
    if (status.value === 'dirty' || status.value === 'saving' || status.value === 'conflict') {
      e.preventDefault();
      e.returnValue = '';
    }
  };
  window.addEventListener('beforeunload', onBeforeUnload);
  watch(projectId, () => {
    generation++;
    newestNotice = 0;
    externalDataNotice = 0;
    clearHistory();
  }, { flush: 'sync' });

  onBeforeUnmount(() => {
    window.removeEventListener('beforeunload', onBeforeUnload);
    if (timer) {
      clearTimeout(timer);
      timer = null;
      // 路由离开时尽力保存一次；不等待结果。
      if (status.value === 'dirty') void save();
    }
    disposed = true;
  });

  return {
    draft,
    draftVersion,
    status,
    lastError,
    conflictVersion,
    dirty,
    update,
    save,
    flush,
    runVersioned,
    placeElements,
    reset,
    invalidate,
    pause,
    resume,
    paused,
    adoptVersion,
    undo: () => replay('undo'),
    redo: () => replay('redo'),
    undoCount,
    redoCount,
    canUndo,
    canRedo,
    historyBusy,
    versionedBusy,
    historyEpoch,
    clearHistory,
    localSnapshotJson,
  };
};

export type LogDraftController = ReturnType<typeof useLogDraft>;
