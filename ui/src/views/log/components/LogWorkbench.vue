<script setup lang="ts">
// 设计工作台：页面级编排。草稿控制器、章节消息窗口、样式包、预览与选择在此组合；
// 具体面板各自负责一块交互。认证与写入只发生在外层，iframe 只接收安全渲染模型。
import { computed, defineAsyncComponent, h, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, toRaw, watch, type Component } from 'vue';
import { useDialog, useMessage, type DropdownOption } from 'naive-ui';
import { useMediaQuery } from '@vueuse/core';
import { useRouter } from 'vue-router';
import UserAvatar from '@/components/avatar.vue';
import { chatEvent, useChatStore } from '@/stores/chat';
import { useUserStore } from '@/stores/user';
import { useUtilsStore } from '@/stores/utils';
import { generateMessageLink } from '@/utils/messageLink';
import { resolvePublicLinkBase } from '@/utils/publicLinkBase';
import {
  AlertTriangle,
  ArrowLeft,
  ArrowBackUp,
  ArrowForwardUp,
  Book2,
  Bookmark,
  Components,
  Download,
  Eye,
  LayoutSidebarRight,
  ListCheck,
  Minus,
  PageBreak,
  Palette,
  Pencil,
  Photo,
  Plus,
  Printer,
  Rocket,
  Users,
  Writing,
  X,
} from '@vicons/tabler';
import {
  checkLogSourceRange,
  describeLogError,
  fetchLogStylePackage,
  resolveLogLayout,
  isLogError,
  saveLogDraft,
  updateLogExclusions,
} from '@/services/log/logApi';
import {
  listWorldChannels,
  newClientOpId,
  logIcMode,
  updateMessageMode,
  type LogIcMode,
  relocateMessagesBatch,
  removeMessage,
  removeMessagesBatch,
  reorderMessage,
  reorderLogMessage,
  restoreLogMessageOrder,
  type LogMessageReorderDraft,
} from '@/services/log/logMessageCommands';
import {
  buildFrameDocument,
  composeDesignSection,
  designBackgroundToken,
  designStyleFromPackage,
  logPageTypography,
  type DesignNodeCacheEntry,
} from '@/services/log/logRenderer';
import type { FrameAnchor, FrameCollabMark, FrameDocument, FrameEvent, FrameLayoutResult, FramePrintRange, FrameProofNode, FrameProofView } from '@/services/log/pagination/logFrameHost';
import { updateDraftImageWidth } from '@/services/log/logImageLayout';
import { buildTemplateLibrary, messageTemplateIds } from '@/services/log/logTemplateCompiler';
import type { LogAnchor, LogBookmark, LogBookmarkVisibility, LogDesignMessage, LogElement, LogElementPlacement, LogElementType, LogExclusionRestore, LogExclusionResult, LogPresence, LogProjectContext, LogProtocolMessage, LogReorderHistoryReceipt, LogSection, LogStylePackage } from '@/types/log';
import { LOG_ELEMENT_TYPES } from '@/types/log';
import { useLogDraft, type LogHistoryDirection } from '../composables/useLogDraft';
import { logHistoryShortcut } from '@/services/log/pagination/logHistoryShortcut';
import { useLogMessageWindow } from '../composables/useLogMessageWindow';
import { useLogAssets } from '../composables/useLogAssets';
import { logPlatformFontId, logSystemFontCandidates } from '@/services/log/logFontPlan';
import { ensureEditorPlatformFont } from '@/services/font/platformFontRegistry';
import { uuid } from '@/utils/uuid';
import { useLogAssetLibrary } from '../composables/useLogAssetLibrary';
import { useLogSelection } from '../composables/useLogSelection';
import { presenceColor, useLogCollab } from '../composables/useLogCollab';
import { useLogBookmarks } from '../composables/useLogBookmarks';
import { setLogContentOverride } from '@/services/log/logMessageEdits';
import { readResumePosition, writeResumePosition } from '../logResumePosition';
import { createElement, downloadJson, elementAvailability, insertElement, nextOrderAt, packageFontAssets, rebindStyle, sameAnchor, setMessageTemplateOverrides } from '../logDraftOps';
import type { StyleStudioPreview, StyleStudioRequest } from '../logStyleWorkingCopy';
import { useLogStyleLibrary } from '../composables/useLogStyleLibrary';
import { planBatchStep } from '../logBatchOps';
import { planElementDrop, planMessageDrop, type DraftPlacement, type FailedElementMove, type LogDropPlan } from '../logDropOps';
import type { LogImageRef } from '../logAssetRefs';
import { chapterTitle, chapterViews, sectionLabel } from '../logChapterOps';
import { CROSS_CHANNEL_TIP, channelLegend, draftUsesMultiChannel, isMultiChannel, resolveChannelMark, sectionChannels, sectionHasChannel, singleChannelOf } from '../logChannels';
import LogPreviewFrame from './LogPreviewFrame.vue';
import LogSelectionBar from './LogSelectionBar.vue';
import LogMultiSelectBar from './LogMultiSelectBar.vue';
import LogMessageEditor from './LogMessageEditor.vue';
import LogSectionsDialog from './LogSectionsDialog.vue';
import LogBulkPanel from './LogBulkPanel.vue';
import LogElementsPanel from './LogElementsPanel.vue';
import LogPagePanel from './LogPagePanel.vue';
import LogStylePanel from './LogStylePanel.vue';
import LogStyleStudio from './LogStyleStudio.vue';
import LogPublishPanel from './LogPublishPanel.vue';
import LogAssetsPanel from './LogAssetsPanel.vue';
import LogBookmarksPanel from './LogBookmarksPanel.vue';
import LogBookmarkDialog from './LogBookmarkDialog.vue';
import LogInsertElementDialog from './LogInsertElementDialog.vue';
import LogStandardExportDialog from './LogStandardExportDialog.vue';
import LogPdfExportDialog from './LogPdfExportDialog.vue';
import LogPrintDialog from './LogPrintDialog.vue';
import LogFindReplace from './LogFindReplace.vue';
// 批量校对与 zhlint 都按需加载，不进入排版器的首屏同步依赖。
const LogProofreadPanel = defineAsyncComponent(() => import('./LogProofreadPanel.vue'));

const props = defineProps<{ context: LogProjectContext; slug: string }>();
const emit = defineEmits<{ (e: 'reload'): void }>();
const failedMove = defineModel<FailedElementMove | null>('failedMove');

const toast = useMessage();
const dialog = useDialog();
const router = useRouter();
const narrow = useMediaQuery('(max-width: 900px)');

const projectId = computed(() => props.context.projectId);
const caps = computed(() => props.context.capabilities);
const draftCtl = useLogDraft(projectId, { draftVersion: props.context.draftVersion, draft: props.context.draft }, {
  fetchLatest: () => resolveLogLayout(props.slug),
  // 冲突后合并时不知道对方改了什么（可能包括排除集），保守地重载消息窗口。
  onRebased: () => {
    commitQuerySection();
    reloadMessagesThroughCurrentVersion();
  },
});
const draft = draftCtl.draft;

const checkSourceRange = (id: string) => {
  const pid = projectId.value;
  return draftCtl.runVersioned(async (version) => ({
    value: await checkLogSourceRange(pid, id, version),
    draftVersion: null,
  }));
};

// ---- 章节：查询用的章节只采用已保存版本（服务端按已保存草稿解析来源） ----
const sections = computed(() => draft.value.sections.slice().sort((a, b) => a.order - b.order));
const sectionId = ref(sections.value[0]?.id || '');
const currentSection = computed(() => sections.value.find((s) => s.id === sectionId.value) || null);
// 视觉章节：工作台仍按来源片段加载与编辑，预览与页眉使用片段所属章节的标题。
const chapters = computed(() => chapterViews(draft.value));
const currentChapterIndex = computed(() => chapters.value.findIndex((c) => c.sections.some((s) => s.id === sectionId.value)));
const currentChapter = computed(() => chapters.value[currentChapterIndex.value] || null);
const findChapterEpoch = ref(0);
let findingInAnotherSection = false;
watch(() => currentChapter.value?.key, () => {
  // 工程级查找可以跨章跳转；手动换章才清除其结果。
  if (!findingInAnotherSection) findChapterEpoch.value++;
}, { flush: 'sync' });
const currentIsFragment = computed(() => (currentChapter.value?.sections.length || 0) > 1);
const visualTitle = computed(() => currentChapter.value?.title || '');
// 只有出现多来源章节时才需要频道名来区分片段；读取失败时退回频道 id。
const channelNames = shallowRef<Map<string, string>>(new Map());
let channelNamesRequested = false;
watch(() => chapters.value.some((c) => c.sections.length > 1) || draftUsesMultiChannel(draft.value), async (needed) => {
  if (!needed || channelNamesRequested) return;
  channelNamesRequested = true;
  try {
    const list = await listWorldChannels(props.context.worldId);
    channelNames.value = new Map(list.map((c) => [c.id, c.name]));
  } catch {
    channelNamesRequested = false;
  }
}, { immediate: true });
const sourceChannelName = (id: string) => channelNames.value.get(id) || id;
/** 多来源章节中当前片段的位置说明，例如“大厅 · 汇合（2/4）”。 */
const fragmentHint = computed(() => {
  const c = currentChapter.value;
  const s = currentSection.value;
  if (!c || !s || c.sections.length < 2) return '';
  return `${sectionLabel(s, sourceChannelName)}（${c.sections.indexOf(s) + 1}/${c.sections.length}）`;
});
const querySection = shallowRef<LogSection | null>(null);

const commitQuerySection = () => {
  const sec = currentSection.value;
  if (!sec) {
    querySection.value = null;
    return;
  }
  const prev = querySection.value;
  if (!prev || prev.id !== sec.id || JSON.stringify(prev.source) !== JSON.stringify(sec.source) || prev.title !== sec.title) {
    querySection.value = structuredClone(toRaw(sec));
  }
};

watch(sectionId, async () => {
  if (draftCtl.status.value !== 'saved') await draftCtl.flush();
  commitQuerySection();
}, { immediate: true });
watch(() => draftCtl.status.value, (s) => {
  if (s === 'saved') commitQuerySection();
});
watch(sections, (list) => {
  if (!list.some((s) => s.id === sectionId.value)) sectionId.value = list[0]?.id || '';
});

const win = useLogMessageWindow(projectId, querySection, {
  checkRange: (pid, id) => checkLogSourceRange(pid, id, draftCtl.draftVersion.value),
});
// 采纳草稿版本不代表已刷新消息窗口：排除集通知可能比更新的纯草稿通知晚到。
let messageReloadedThrough = draftCtl.draftVersion.value;
let pendingMessageReloadVersion = 0;
let receivingDraftChanges = true;
const reloadMessagesThroughCurrentVersion = () => {
  messageReloadedThrough = draftCtl.draftVersion.value;
  if (pendingMessageReloadVersion <= messageReloadedThrough) pendingMessageReloadVersion = 0;
  win.scheduleReload(0, true);
};
const onDraftChanged = async (event: { projectId: string; draftVersion: number; reason?: string }, known?: LogProjectContext) => {
  if (!receivingDraftChanges || event.projectId !== projectId.value || !Number.isSafeInteger(event.draftVersion)) return;
  if (event.reason !== 'draft' && event.draftVersion > messageReloadedThrough) {
    pendingMessageReloadVersion = Math.max(pendingMessageReloadVersion, event.draftVersion);
  }
  const adopted = await draftCtl.invalidate(event.draftVersion, () => known ? Promise.resolve(known) : resolveLogLayout(props.slug), event.reason === 'exclusions');
  if (!receivingDraftChanges || event.projectId !== projectId.value) return;
  if (adopted) commitQuerySection();
  if (pendingMessageReloadVersion && draftCtl.draftVersion.value >= pendingMessageReloadVersion) {
    reloadMessagesThroughCurrentVersion();
  }
};
const probeDraft = async () => {
  try {
    const latest = await resolveLogLayout(props.slug);
    await onDraftChanged(latest, latest);
  } catch {
    // Reconnect is best effort; a missed notice cannot bypass the next write's CAS.
  }
};
chatEvent.on('log-project-draft-changed', onDraftChanged);
chatEvent.on('connected', probeDraft);
onMounted(() => {
  const chat = useChatStore();
  if (chat.connectState === 'connected') void probeDraft();
  else void chat.ensureConnectionReady({ timeoutMs: 10000 }).catch(() => toast.warning('实时连接不可用，重新连接后将核对工程版本'));
});
onBeforeUnmount(() => {
  receivingDraftChanges = false;
  chatEvent.off('connected', probeDraft);
  chatEvent.off('log-project-draft-changed', onDraftChanged);
});
const onNearEnd = () => {
  if (!querySection.value || querySection.value.id !== currentSection.value?.id
    || !win.nextCursor.value || win.loading.value || win.error.value) return;
  void win.loadMore();
};

const canExtendSourceRange = computed(() => caps.value.manageSources && !draftCtl.paused.value
  && draftCtl.status.value !== 'conflict' && !!querySection.value
  && querySection.value.id === currentSection.value?.id
  && JSON.stringify(querySection.value.source) === JSON.stringify(currentSection.value.source));
const extendSourceRange = () => {
  const sec = querySection.value;
  const latest = win.outsideRange.value?.latestTime;
  if (!canExtendSourceRange.value || !sec || !latest || !Number.isFinite(Date.parse(latest))
    || Date.parse(latest) <= Date.parse(sec.source.toTime)) return;
  draftCtl.update((next) => {
    const target = next.sections.find((s) => s.id === sec.id);
    if (target) target.source.toTime = latest;
  });
};

// ---- 样式包 ----
// stylePkg 是草稿正式绑定的版本；预览覆盖（样式面板的库预览、Style Studio 的工作副本）只替换 activePkg，
// 从不修改草稿的 stylePackageId / stylePackageVersion，关闭或取消即恢复。
const stylePkg = shallowRef<LogStylePackage | null>(null);
const libraryPreview = shallowRef<LogStylePackage | null>(null);
const studioPreview = shallowRef<StyleStudioPreview | null>(null);
const styleOverride = computed(() => studioPreview.value?.pkg || libraryPreview.value);
const styleError = ref('');
const activePkg = computed(() => styleOverride.value || stylePkg.value);
const messageTemplates = computed(() => activePkg.value
  ? messageTemplateIds(buildTemplateLibrary(activePkg.value.templates, activePkg.value.settingsSchema)) : []);
const assets = useLogAssets({
  projectId: () => projectId.value,
  stylePackage: () => (activePkg.value ? { id: activePkg.value.id, version: activePkg.value.version } : null),
});
const assetLibrary = useLogAssetLibrary({
  draft,
  update: draftCtl.update,
  stylePackage: () => activePkg.value,
  canEdit: () => caps.value.editDraft,
  assets,
});
let styleSeq = 0;
watch(() => `${draft.value.stylePackageId}@${draft.value.stylePackageVersion}`, async () => {
  const id = ++styleSeq;
  const { stylePackageId, stylePackageVersion } = draft.value;
  styleError.value = '';
  try {
    const pkg = await fetchLogStylePackage(stylePackageId, stylePackageVersion);
    if (id !== styleSeq) return;
    stylePkg.value = pkg;
  } catch (error) {
    if (id !== styleSeq) return;
    styleError.value = describeLogError(error, '样式包加载失败');
  }
}, { immediate: true });
/** Studio 工作副本中尚未保存的资源只有本地字节：预置到资源缓存，预览无需向服务端读取。 */
const seedStudioAssets = () => {
  for (const [id, a] of Object.entries(studioPreview.value?.assets || {})) assets.seed(`style:${id}`, a.data, a.mime);
};
const styleSourceKey = () => (studioPreview.value ? `studio${studioPreview.value.session}` : libraryPreview.value ? 'library' : 'bound');
watch(() => (activePkg.value ? `${activePkg.value.id}@${activePkg.value.version}:${styleSourceKey()}` : ''), () => {
  assets.invalidate('style:');
  seedStudioAssets();
});
watch(studioPreview, seedStudioAssets);

const styleLibrary = useLogStyleLibrary();
onMounted(() => void styleLibrary.reload());

/**
 * 让当前 LOG 使用某个样式版本：这是唯一写入草稿样式绑定的地方。
 * 先做兼容检查；需要调整草稿时请用户确认，存在无法自动修复的问题时拒绝切换。
 */
const bindStyle = (pkg: LogStylePackage): Promise<boolean> => new Promise((resolve) => {
  if (!caps.value.editDraft) {
    toast.warning('没有编辑当前 LOG 的权限');
    resolve(false);
    return;
  }
  const commit = () => {
    const { next, problems } = rebindStyle(draft.value, pkg);
    if (problems.some((p) => !p.fixable)) return false;
    const ok = draftCtl.update((d) => {
      Object.assign(d, next);
    });
    if (!ok) {
      toast.error('草稿存在冲突，未切换样式');
      return false;
    }
    if (libraryPreview.value) libraryPreview.value = null;
    toast.success(`当前 LOG 已切换到 ${pkg.name} ${pkg.version}（草稿保存后生效）`);
    return true;
  };
  const { problems } = rebindStyle(draft.value, pkg);
  if (!problems.length) {
    resolve(commit());
    return;
  }
  const blocked = problems.some((p) => !p.fixable);
  let settled = false;
  const done = (v: boolean) => {
    if (!settled) resolve(v);
    settled = true;
  };
  dialog[blocked ? 'error' : 'warning']({
    title: blocked ? '暂时无法切换到这个样式' : '切换样式需要调整草稿',
    content: () => h('ul', { style: 'margin: 0; padding-left: 18px' }, problems.map((p) => h('li', p.message))),
    positiveText: blocked ? '知道了' : '按上述调整并切换',
    negativeText: blocked ? undefined : '取消',
    onPositiveClick: () => done(blocked ? false : commit()),
    onNegativeClick: () => done(false),
    onClose: () => done(false),
    onMaskClick: () => done(false),
  });
});

// ---- Style Studio ----
// 宽屏时占据设计面板位置、与预览画布并排；窄屏时覆盖全屏，可临时切到预览查看效果。
const studioOpen = ref(false);
const studioPeek = ref(false);
const studioRequest = shallowRef<(StyleStudioRequest & { nonce: number }) | null>(null);
const studioRef = ref<InstanceType<typeof LogStyleStudio> | null>(null);
let studioNonce = 0;
const openStudio = (request: StyleStudioRequest) => {
  libraryPreview.value = null;
  studioRequest.value = { ...request, nonce: ++studioNonce };
  studioOpen.value = true;
  studioPeek.value = false;
};
const onStudioClosed = () => {
  studioOpen.value = false;
  studioPeek.value = false;
  studioPreview.value = null;
  studioRequest.value = null;
};
/** 从 Studio 切到其他设计面板：先经过 Studio 的未保存保护。 */
const leaveStudio = async () => {
  if (!studioOpen.value) return true;
  if (!studioRef.value) {
    onStudioClosed();
    return true;
  }
  return studioRef.value.requestClose();
};

// ---- 组装与预览文档 ----
const nodeCache = new Map<string, DesignNodeCacheEntry>();
const composition = computed(() => {
  const sec = querySection.value;
  if (!sec) return null;
  return composeDesignSection(sec.id, visualTitle.value, win.items.value, draft.value.elements, win.complete.value, nodeCache, draft.value.messageContentOverrides, isMultiChannel(sec.source), win.filteredAnchors.value);
});
// 过滤片段的正文与被移除消息的锚点由服务端按已保存草稿计算：草稿保存后相关部分有变化时重新读取。
const filteredAnchorGap = computed(() => {
  const source = querySection.value?.source;
  if (!win.complete.value || !(source?.removeDiceCommands || source?.removeImages)) return '';
  return Array.from(composition.value?.anchorStates || []).filter(([, state]) => state === 'orphaned').map(([id]) => {
    const anchor = draft.value.elements.find((e) => e.id === id)?.anchor;
    return anchor?.kind === 'message' ? anchor.messageId : '';
  }).filter(Boolean).sort().join(' ');
});
let savedOverrides = JSON.stringify(draft.value.messageContentOverrides || {});
let requestedAnchorGap = '';
watch([() => draftCtl.status.value, () => draft.value.messageContentOverrides, filteredAnchorGap], ([status, overrides, gap]) => {
  if (status !== 'saved') return;
  const next = JSON.stringify(overrides || {});
  const source = querySection.value?.source;
  const contentChanged = next !== savedOverrides && !!(source?.removeDiceCommands || source?.removeImages);
  savedOverrides = next;
  // 同一组锚点只补读一次；仍缺失的是真正失效的锚点。
  const anchorsMissing = !!gap && gap !== requestedAnchorGap;
  if (gap) requestedAnchorGap = gap;
  if (contentChanged || anchorsMissing) win.scheduleReload(0, true);
});
/** 当前片段的频道显示名与颜色（channelMarks 覆盖，否则频道原名与默认色），交给渲染器输出频道标识。 */
const frameChannels = computed(() => {
  const sec = querySection.value;
  const out: Record<string, { label: string; color: string }> = {};
  for (const id of sec ? sectionChannels(sec.source) : []) {
    const mark = resolveChannelMark(draft.value, id, sourceChannelName);
    out[id] = { label: mark.label, color: mark.color };
  }
  return out;
});
const orderedIds = computed(() => composition.value?.nodes.map((n) => n.id) || []);

const previewPublish = ref(false);
const viewMode = ref<'single' | 'spread' | 'flow'>('single');
const viewModes = [
  { value: 'single', label: '单页' },
  { value: 'spread', label: '双页' },
  { value: 'flow', label: '流式' },
] as const;
const zoom = ref(1);
const frame = shallowRef<{ doc: FrameDocument; assetTokens: string[]; issues: string[]; revision: number } | null>(null);
let frameRevision = 0;
let frameComposition: typeof composition.value = null;
let laidOutRevision = 0;
let lastDocJson = '';
let buildTimer: ReturnType<typeof setTimeout> | null = null;

const rebuild = (force = false) => {
  const comp = composition.value;
  frameComposition = comp;
  if (!comp) {
    frame.value = null;
    lastDocJson = '';
    return;
  }
  const pkg = activePkg.value;
  const d = draft.value;
  const result = buildFrameDocument({
    style: pkg ? designStyleFromPackage(pkg, d.themeTokens) : null,
    page: d.page,
    title: d.title,
    sectionTitle: visualTitle.value,
    nodes: comp.nodes,
    toc: comp.toc,
    backgroundToken: designBackgroundToken(d.page),
    imageWidths: d.imageWidths,
    messageImageLayout: d.messageImageLayout,
    templateSelection: d,
    channels: frameChannels.value,
  });
  result.doc.sectionComplete = win.complete.value;
  const json = JSON.stringify(result.doc);
  if (!force && json === lastDocJson && frame.value) {
    finishProofReveal();
    return;
  }
  lastDocJson = json;
  frame.value = { doc: result.doc, assetTokens: result.assetTokens, issues: result.issues, revision: ++frameRevision };
};
watch([composition, activePkg, () => draft.value.page, () => draft.value.themeTokens, () => draft.value.title, () => draft.value.imageWidths, () => draft.value.messageImageLayout, () => draft.value.displayRules, () => draft.value.messageTemplateOverrides, frameChannels], () => {
  if (buildTimer) clearTimeout(buildTimer);
  buildTimer = setTimeout(() => {
    buildTimer = null;
    rebuild();
  }, 120);
}, { immediate: true });

const layoutInfo = shallowRef<FrameLayoutResult | null>(null);
const pdfPreviewFonts = computed(() => {
  const layout = layoutInfo.value;
  if (!frame.value || laidOutRevision !== frame.value.revision) return [];
  return Array.from(new Set(layout?.systemFontStacks?.flatMap(logSystemFontCandidates))).slice(0, 8);
});
const layoutError = ref('');
const layoutBusy = ref(false);
const previewRef = ref<InstanceType<typeof LogPreviewFrame> | null>(null);
let printLayoutWaiter: { targetRevision: number; resolve: (r: FrameLayoutResult) => void; reject: (e: Error) => void } | null = null;
const onLayout = (r: FrameLayoutResult, revision: number) => {
  if (revision < frameRevision) return;
  laidOutRevision = revision;
  layoutInfo.value = r;
  layoutError.value = '';
  if (printLayoutWaiter && revision >= printLayoutWaiter.targetRevision) {
    const waiter = printLayoutWaiter;
    printLayoutWaiter = null;
    waiter.resolve(r);
  }
  if (relocateScrollId && r.map[relocateScrollId]) {
    previewRef.value?.scrollTo(relocateScrollId, true);
    relocateScrollId = null;
  }
  finishProofReveal();
};

// ---- 选择 ----
const selection = useLogSelection(orderedIds);
watch(orderedIds, (ids) => selection.prune(new Set(ids)));
/** 当前来源片段已加载消息的可见顺序（批量移动按此计算）。 */
const windowOrder = computed(() => win.items.value.map((it) => it.message.id));
const selectedMessages = computed(() => {
  const picked = new Set(selection.messageIds.value);
  return win.items.value.filter((it) => picked.has(it.message.id));
});
const selectedElement = computed(() => {
  const id = selection.elementId.value;
  return id ? draft.value.elements.find((e) => e.id === id) || null : null;
});
const applyMessageTemplate = (templateId: string) => {
  const ids = selectedMessages.value.map((m) => m.message.id);
  if (!caps.value.editDraft || selectedElement.value || !ids.length || ids.length > 200 || (templateId && !messageTemplates.value.includes(templateId))) return;
  draftCtl.update((next) => setMessageTemplateOverrides(next, ids, templateId));
};

// ---- 面板 ----
type PanelTab = 'bulk' | 'elements' | 'page' | 'style' | 'assets' | 'bookmarks' | 'publish' | 'proofread';
const panelItems: Array<{ key: PanelTab; label: string; hint: string; icon: Component }> = [
  { key: 'elements', label: '元素', hint: '插入与编辑 LOG 元素', icon: Components },
  { key: 'page', label: '页面', hint: '纸张、边距、字体与页眉页脚', icon: PageBreak },
  { key: 'style', label: '样式', hint: '样式包、设计变量与模板', icon: Palette },
  { key: 'bulk', label: '批量', hint: '批量修改历史消息外观', icon: Users },
  { key: 'assets', label: '素材', hint: '当前 LOG 的图片素材与样式资源', icon: Photo },
  { key: 'bookmarks', label: '书签', hint: '书签与正在协作的设计者', icon: Bookmark },
  { key: 'publish', label: '发布', hint: '发布前检查与发布管理', icon: Rocket },
  { key: 'proofread', label: '校对', hint: '批量标点与 AI 综合校对，保存到聊天原消息', icon: Writing },
];
const panelTab = ref<PanelTab>('elements');
// 校对审阅中心按需挂载，首次打开后保持挂载；它驱动画布上的审阅层（批注与审阅状态经 iframe 协议传入）。
const proofreadMounted = ref(false);
const proofreadPanelRef = ref<{
  onFrameEvent: (event: FrameEvent) => void;
  handleKey: (key: string) => boolean;
  escape: () => boolean;
} | null>(null);
const proofMarks = shallowRef<FrameProofNode[] | null>(null);
const proofView = shallowRef<FrameProofView | null>(null);
/**
 * 跨片段定位请求。messageId 决定需要加载到哪条消息（空表示无需按消息加载）；nodeId 是最终滚动目标（缺省同 messageId）。
 * select：定位后选中；resumeAnchor：静默恢复视口位置；untilComplete：目标只在片段完整加载后出现。
 */
const pendingProofReveal = shallowRef<{
  key: string | null; messageId: string; sectionId: string; signal?: AbortSignal;
  nodeId?: string; select?: boolean; resumeAnchor?: FrameAnchor; untilComplete?: boolean;
} | null>(null);
/** 专注审阅：收起设计面板，为页边批注留出空间；退出时恢复原来的面板状态。 */
const proofFocus = ref(false);
let proofFocusRestore: boolean | null = null;
const setProofFocus = (on: boolean) => {
  if (on === proofFocus.value) return;
  proofFocus.value = on;
  if (on) {
    proofFocusRestore = panelCollapsed.value;
    panelCollapsed.value = true;
    panelOpen.value = false;
  } else if (proofFocusRestore !== null) {
    panelCollapsed.value = proofFocusRestore;
    proofFocusRestore = null;
  }
};
watch(projectId, () => { proofMarks.value = null; proofView.value = null; pendingProofReveal.value = null; setProofFocus(false); });
watch(panelTab, (tab) => {
  if (tab === 'proofread') proofreadMounted.value = true;
});
const panelMeta = computed(() => panelItems.find((p) => p.key === panelTab.value) || panelItems[0]);
/** 窄屏：设计面板以覆盖层打开。 */
const panelOpen = ref(false);
/** 宽屏：设计面板可收起为仅保留导航栏，状态按浏览器记忆。 */
const panelCollapsed = ref(false);
const panelWidth = ref(360);
try {
  const saved = Number(localStorage.getItem('sealchat.log.panelWidth'));
  if (saved >= 300 && saved <= 560) panelWidth.value = saved;
  panelCollapsed.value = localStorage.getItem('sealchat.log.panelCollapsed') === '1';
} catch {
  // 存储不可用时使用默认宽度
}
watch(panelCollapsed, (v) => {
  try {
    localStorage.setItem('sealchat.log.panelCollapsed', v ? '1' : '0');
  } catch {
    // 忽略
  }
});
const panelVisible = computed(() => (narrow.value ? panelOpen.value : !panelCollapsed.value));
// 在专注审阅中手动打开设计面板即视为退出专注。
watch(() => panelVisible.value, (visible) => {
  if (visible && proofFocus.value) {
    proofFocus.value = false;
    proofFocusRestore = null;
  }
});
const focusElementId = ref<string | null>(null);
const openPanel = async (tab: PanelTab) => {
  if (!(await leaveStudio())) return;
  panelTab.value = tab;
  panelOpen.value = true;
  panelCollapsed.value = false;
};
const openElementFromPublish = (id: string) => {
  const element = draft.value.elements.find((e) => e.id === id);
  if (element?.anchor.sectionId) sectionId.value = element.anchor.sectionId;
  focusElementId.value = id;
  openPanel('elements');
};
const hidePanel = () => {
  if (narrow.value) panelOpen.value = false;
  else panelCollapsed.value = true;
};
/** 导航栏：点击当前项收起面板，点击其他项切换并展开。 */
const onRailClick = (tab: PanelTab) => {
  if (!studioOpen.value && panelVisible.value && panelTab.value === tab) hidePanel();
  else void openPanel(tab);
};

let resizeStart: { x: number; w: number } | null = null;
const onResizeMove = (e: PointerEvent) => {
  if (!resizeStart) return;
  panelWidth.value = Math.min(560, Math.max(300, resizeStart.w + (resizeStart.x - e.clientX)));
};
const onResizeEnd = () => {
  resizeStart = null;
  window.removeEventListener('pointermove', onResizeMove);
  window.removeEventListener('pointerup', onResizeEnd);
  try {
    localStorage.setItem('sealchat.log.panelWidth', String(panelWidth.value));
  } catch {
    // 忽略
  }
};
const onResizeStart = (e: PointerEvent) => {
  resizeStart = { x: e.clientX, w: panelWidth.value };
  window.addEventListener('pointermove', onResizeMove);
  window.addEventListener('pointerup', onResizeEnd);
};
const onResizeKey = (e: KeyboardEvent) => {
  if (e.key === 'ArrowLeft') panelWidth.value = Math.min(560, panelWidth.value + 16);
  if (e.key === 'ArrowRight') panelWidth.value = Math.max(300, panelWidth.value - 16);
};

// ---- 消息编辑 ----
const editorShow = ref(false);
const editorTab = ref<'content' | 'identity' | 'appearance'>('content');
const editorFamily = ref('');
const editorTypography = computed(() => logPageTypography(draft.value.page, editorFamily.value));
watch([editorShow, () => draft.value.page.fontFamily, activePkg], async ([open, family, pkg], _, onCleanup) => {
  editorFamily.value = '';
  if (!open) return;
  let stale = false;
  let face: FontFace | undefined;
  onCleanup(() => {
    stale = true;
    if (face) document.fonts.delete(face);
  });
  try {
    const id = logPlatformFontId(family);
    if (id) {
      const loaded = await ensureEditorPlatformFont(id);
      if (!stale) editorFamily.value = loaded;
    } else if (packageFontAssets(pkg).some(asset => asset.id === family)) {
      // 仅注册选中的样式包字体，不把包里的 CSS 注入主页面。
      const [asset] = await assets.ensure([`style:${family}`]);
      if (stale || !asset?.data) return;
      face = await new FontFace(`sc-log-editor-${uuid()}`, asset.data).load();
      if (stale) return;
      document.fonts.add(face);
      editorFamily.value = face.family;
    }
  } catch {
    // 与预览一样，字体不可用时使用页面的系统回退栈。
  }
});
const editorMessageId = ref('');
const editorItem = computed(() => (editorMessageId.value ? win.byId(editorMessageId.value) : null));
const editorPosition = computed(() => {
  const ids = windowOrder.value;
  const index = ids.indexOf(editorMessageId.value);
  return index < 0 ? '' : `${fragmentHint.value ? '当前片段 · ' : ''}第 ${index + 1} 条 / ${win.complete.value ? '共' : '当前已加载'} ${ids.length} 条`;
});
const openEditor = async (messageId: string, tab: 'content' | 'identity' | 'appearance') => {
  if (editorShow.value && editorMessageId.value === messageId) {
    editorTab.value = tab;
    return;
  }
  // 编辑锁：同一条消息同时只允许一位设计者打开编辑器（服务端仲裁）。
  if (collabSupported.value) {
    try {
      const lock = await collab.acquire(messageId);
      if (!lock.granted) {
        if (lock.cancelled) return;
        toast.warning(`${lock.holderName} 正在编辑这条消息，请稍后再试`);
        return;
      }
    } catch {
      toast.error('无法取得编辑锁：实时连接不可用，请稍后重试');
      return;
    }
    if (!win.byId(messageId)) {
      collab.release(messageId);
      return;
    }
  }
  editorMessageId.value = messageId;
  editorTab.value = tab;
  editorShow.value = true;
};
const onEditorSaved = (message: LogProtocolMessage, version: number, expectedOverride?: string) => {
  draftCtl.clearHistory();
  win.applyServerMessage({ ...message, version });
  if (expectedOverride !== undefined && caps.value.editDraft) {
    let synchronized = false;
    if (!draftCtl.update((next) => { synchronized = setLogContentOverride(next, message.id, expectedOverride); }) || !synchronized) {
      toast.error('原消息已保存，但旧工程正文未清除，请检查草稿冲突或并发修改');
    }
  }
};
const editorContentOverride = computed(() => draft.value.messageContentOverrides?.[editorMessageId.value]);
const clearEditorOverride = () => {
  const id = editorMessageId.value;
  if (!id || !caps.value.editDraft) return;
  draftCtl.update((next) => {
    const overrides = { ...next.messageContentOverrides };
    delete overrides[id];
    if (Object.keys(overrides).length) next.messageContentOverrides = overrides;
    else delete next.messageContentOverrides;
  });
};
watch(editorItem, (item) => {
  if (editorShow.value && !item && !win.loading.value) {
    editorShow.value = false;
    toast.warning('该消息已不在当前范围内');
  }
});

// ---- 协作：在线状态、编辑锁与画布标记 ----
const userStore = useUserStore();
const collabSupported = computed(() => caps.value.supportsCollaboration === true);
const collab = useLogCollab({
  projectId,
  enabled: () => collabSupported.value,
  cursor: () => {
    const picked = selection.messageIds.value;
    const messageId = editorShow.value ? editorMessageId.value : !selection.multi.value && picked.length === 1 ? picked[0] : '';
    return { sectionId: querySection.value?.id || '', messageId };
  },
  onLockLost: (messageId, holderName) => {
    if (!editorShow.value || editorMessageId.value !== messageId) return;
    editorShow.value = false;
    toast.warning(`编辑锁已超时，${holderName} 已开始编辑这条消息；编辑器已关闭`);
  },
});
watch(editorShow, (open) => {
  if (!open) collab.release();
});
const presenceName = (p: LogPresence) => (p.userId === userStore.info.id ? `你（其他窗口）` : p.name || '设计者');
const collabMarks = computed<FrameCollabMark[]>(() => {
  const sec = querySection.value?.id;
  if (!sec || previewPublish.value) return [];
  return collab.others.value
    .filter((p) => p.sectionId === sec && (p.editingMessageId || p.messageId))
    .map((p) => ({
      nodeId: (p.editingMessageId || p.messageId)!,
      label: p.editingMessageId ? `${presenceName(p)} 正在编辑` : presenceName(p),
      color: presenceColor(p.userId),
      editing: !!p.editingMessageId,
    }));
});
/** 工具栏头像：每位用户只显示一次。 */
const collabPeers = computed(() => {
  const seen = new Map<string, LogPresence>();
  for (const p of collab.others.value) if (!seen.has(p.userId)) seen.set(p.userId, p);
  return [...seen.values()];
});
const editingPeers = computed(() => {
  const seen = new Map<string, LogPresence>();
  for (const p of collab.others.value) if (p.editingMessageId && !seen.has(p.userId)) seen.set(p.userId, p);
  return [...seen.values()];
});
const sectionLocation = (id: string | undefined): string | null => {
  if (!id) return null;
  const index = chapters.value.findIndex((c) => c.sections.some((s) => s.id === id));
  if (index < 0) return null;
  const chapter = chapters.value[index];
  const section = chapter.sections.find((s) => s.id === id)!;
  return chapter.sections.length > 1 ? `${chapterTitle(chapter, index)} · ${sectionLabel(section, sourceChannelName)}` : chapterTitle(chapter, index);
};
const describePresence = (p: LogPresence) => {
  const where = sectionLocation(p.sectionId) || '未选择章节';
  const what = p.activity === 'editing' ? '正在编辑消息' : p.activity === 'selecting' ? '选中了消息' : '浏览中';
  return `${where} · ${what}`;
};
const collabTitle = computed(() => collab.others.value.map((p) => `${presenceName(p)}：${describePresence(p)}`).join('\n'));

// ---- 原消息命令 ----
const busy = ref(false);
const sourceChannelId = computed(() => querySection.value?.source.channelId || '');
/** 当前片段合并了多个频道：命令按消息自身的频道发送，排序只在同频道内进行。 */
const sectionMulti = computed(() => !!querySection.value && isMultiChannel(querySection.value.source));
/** 旧服务端不认识 channelIds：多频道片段只读，不发送排序命令。 */
const multiReadonly = computed(() => sectionMulti.value && !caps.value.supportsMultiChannelSources);
const itemChannel = (item: LogDesignMessage) => item.message.channel?.id || sourceChannelId.value;
// 撤销链：单频道片段按频道串联（与旧行为一致）；合并片段按“片段 + 频道”串联。
// 链头保存服务端回执；版本比较以片段的来源版本为准（合并片段是不透明的散列，只比较相等）。
const sourceHeads = new Map<string, LogReorderHistoryReceipt>();
const sectionVersions = new Map<string, number>();
const historyHeadKey = (sec: LogSection, channel: string) => isMultiChannel(sec.source) ? `${sec.id}\u0001${channel}` : channel;
const historyVersionKey = (sec: LogSection, channel: string) => isMultiChannel(sec.source) ? `section\u0001${sec.id}` : channel;
watch(draftCtl.historyEpoch, () => {
  sourceHeads.clear();
  sectionVersions.clear();
}, { flush: 'sync' });
watch([win.sourceVersion, () => querySection.value, busy, draftCtl.historyBusy], ([version, sec, pending, replaying]) => {
  if (!sec) return;
  const known = sectionVersions.get(historyVersionKey(sec, sec.source.channelId));
  // 失败的消息窗口刷新可能仍显示自己的旧版本，只有更新的来源版本才是外部修改；
  // 合并片段的版本是散列，任何不同都视为外部修改。
  if (known !== undefined && version !== null && !pending && !replaying
    && (isMultiChannel(sec.source) ? version !== known : version > known)) draftCtl.clearHistory();
});
const commitReorderHistory = (
  pid: string, sec: LogSection, placements: DraftPlacement[],
  send: (payload: LogMessageReorderDraft) => Promise<{ draft_version?: number; history?: LogReorderHistoryReceipt }>,
  afterCommit: () => void, visualStep = false, channel = sec.source.channelId,
) => {
  const headKey = historyHeadKey(sec, channel);
  const versionKey = historyVersionKey(sec, channel);
  const remember = (receipt: LogReorderHistoryReceipt) => {
    sourceHeads.set(headKey, receipt);
    sectionVersions.set(versionKey, receipt.source_version);
  };
  return draftCtl.placeElements(placements, async expectedVersion => {
    const messagePlacements = placements.filter((placement): placement is LogElementPlacement => placement.anchor.kind === 'message');
    if (messagePlacements.length !== placements.length) throw new Error('消息移动的元素落点无效');
    const sourceVersion = win.sourceVersion.value;
    const head = sourceHeads.get(headKey);
    const known = sectionVersions.get(versionKey);
    if (!sourceVersion || (known !== undefined && known !== sourceVersion)) {
      throw new Error('来源消息版本已变化，请刷新后重试');
    }
    const result = await send({ projectId: pid, sectionId: sec.id, expectedVersion, placements: messagePlacements, visualStep,
      history: { sourceVersion, sourceHead: head?.token } });
    if (!result.history || (result.draft_version !== expectedVersion && result.draft_version !== expectedVersion + 1)) {
      draftCtl.clearHistory();
      throw new Error('服务端未返回有效的排序历史，请重新加载确认');
    }
    return { draftVersion: result.draft_version, history: result.history };
  }, afterCommit, 'command', (result) => {
    let token = result.history.token;
    remember(result.history);
    if (!result.history.changed) return;
    let attempt: { expectedVersion: number; sourceHead: string; clientOpId: string } | undefined;
    return async () => {
      const epoch = draftCtl.historyEpoch.value;
      await draftCtl.placeElements([], async expectedVersion => {
        const head = sourceHeads.get(headKey);
        if (projectId.value !== pid || !caps.value.editDraft || !head) throw new Error('工程、权限或来源已变化，无法恢复排序');
        if (attempt?.expectedVersion !== expectedVersion || attempt.sourceHead !== head.token) {
          attempt = { expectedVersion, sourceHead: head.token, clientOpId: newClientOpId('reorder-restore') };
        }
        try {
          const restored = await restoreLogMessageOrder({ projectId: pid, sectionId: sec.id, channelId: channel, token, ...attempt });
          return { draftVersion: restored.draft_version, placements: restored.placements, history: restored.history };
        } catch (error) {
          if (isLogError(error, 'SOURCE_CHANGED') && receivingDraftChanges
            && projectId.value === pid && epoch === draftCtl.historyEpoch.value) {
            draftCtl.clearHistory();
            // Other sources are loaded afresh when selected.
            if (querySection.value && sectionHasChannel(querySection.value.source, channel)) win.scheduleReload(0, true);
          }
          throw error;
        }
      }, undefined, 'replay').then(restored => {
        if (projectId.value !== pid || epoch !== draftCtl.historyEpoch.value) return;
        token = restored.history.token;
        remember(restored.history);
        attempt = undefined;
      });
      await win.load({ preserveWindow: true });
    };
  });
};
const target = (item: LogDesignMessage) => ({ channelId: itemChannel(item), messageId: item.message.id, expectedVersion: item.version });
const utils = useUtilsStore();
const jumpToSource = (messageId: string) => {
  if (busy.value) return;
  const worldId = props.context.worldId;
  const source = win.byId(messageId);
  const channelId = source ? itemChannel(source) : '';
  if (!worldId || !channelId || !messageId || !source) {
    toast.warning('无法生成源消息链接：消息或来源信息缺失');
    return;
  }
  try {
    const current = new URL(window.location.href);
    const base = resolvePublicLinkBase(utils.config) || `${current.origin}${current.pathname}`;
    const link = new URL(generateMessageLink({ worldId, channelId, messageId }, { base }), current.href);
    window.open(link.href, '_blank', 'noopener,noreferrer');
  } catch (error) {
    toast.error(describeLogError(error, '跳转到源消息失败'));
  }
};

const runCommand = async (label: string, fn: () => Promise<unknown>, after: () => void | Promise<void>) => {
  if (busy.value || draftCtl.historyBusy?.value) return;
  busy.value = true;
  try {
    await fn();
    await after();
  } catch (error) {
    if (isLogError(error, 'VERSION_CONFLICT') && draftCtl.status.value === 'conflict') {
      toast.warning(draftCtl.lastError.value);
    } else if (isLogError(error, 'CROSS_CHANNEL_REORDER')) {
      toast.warning(CROSS_CHANNEL_TIP);
    } else if (isLogError(error, 'VERSION_CONFLICT') || isLogError(error, 'SOURCE_CHANGED')) {
      toast.warning('消息已在别处被修改，已重新加载最新内容');
      win.scheduleReload(0, true);
    } else {
      toast.error(`${label}失败：${describeLogError(error)}`);
    }
  } finally {
    busy.value = false;
  }
};

const moveSelected = (dir: -1 | 1) => {
  if (selectedMessages.value.length === 1) return moveMulti(dir);
};

type VisualTarget = { id: string; kind: 'message' | 'element'; side: 'before' | 'after' };
const visualDestination = (ids: string[], target: VisualTarget) => {
  const sec = querySection.value;
  const nodes = composition.value?.nodes;
  if (!sec || !nodes || draftCtl.paused.value) return;
  if (!nodes.some(n => n.id === target.id && n.kind === target.kind)) return;
  const plan = planMessageDrop(nodes, draft.value.elements, sec.id, ids, target.id, target.side);
  if (!plan || (plan.placements.length && (!caps.value.editDraft || draftCtl.status.value === 'conflict'))) return;
  const channel = isMultiChannel(sec.source) ? sameChannelOfIds(ids) : undefined;
  if (channel === null || multiReadonly.value) return;
  // Visible neighbors may straddle filtered-out messages. Name the target side;
  // the database resolves its real opposite neighbor.
  const anchor = target.kind === 'element' ? draft.value.elements.find(e => `el-${e.id}` === target.id)?.anchor : null;
  const after = anchor ? anchor.kind === 'sectionEnd' || (anchor.kind === 'message' && anchor.side === 'after') : target.side === 'after';
  if (after && plan.afterId) delete plan.beforeId;
  else if (plan.beforeId) delete plan.afterId;
  if (channel) {
    // 多频道片段只能放到同频道消息旁；服务端按片段排列方式重新合并，元素不随之改锚。
    const neighbor = plan.afterId || plan.beforeId;
    const neighborItem = neighbor ? win.byId(neighbor) : undefined;
    if (!neighborItem || itemChannel(neighborItem) !== channel) return;
    plan.placements = [];
  }
  return plan;
};
/** 一组消息共同的频道；混合频道返回 null。 */
const sameChannelOfIds = (ids: string[]) => singleChannelOf(ids.map((id) => {
  const it = win.byId(id);
  return it ? itemChannel(it) : null;
}));
/** 合并片段中移动后的落位由服务端合并决定：重载后滚动到被移动的消息并闪烁提示。 */
const revealMovedInMergedSection = (ids: string[]) => {
  if (sectionMulti.value && ids[0]) relocateScrollId = ids[0];
};
const executeVisualMove = (items: LogDesignMessage[], plan: LogDropPlan, destination: VisualTarget, done?: () => void) => {
  const sec = querySection.value!;
  const pid = projectId.value;
  const single = items.length === 1;
  const batch = { placement: plan.afterId ? 'after' as const : 'before' as const,
    groups: [{ messageIds: items.map(it => it.message.id), targetMessageId: plan.afterId || plan.beforeId || '' }] };
  const commandTarget = target(items[0]);
  const batchInput = batchTarget(items);
  const ids = items.map(it => it.message.id);
  const merged = isMultiChannel(sec.source);
  const source = JSON.stringify(sec.source);
  const current = () => projectId.value === pid && querySection.value?.id === sec.id && JSON.stringify(currentSection.value?.source) === source;
  if (caps.value.supportsReorderHistory) {
    return runCommand('移动', () => commitReorderHistory(pid, sec, plan.placements, async payload => {
      if (!current() || previewPublish.value || !caps.value.editDraft || items.some(it => !win.byId(it.message.id)?.capabilities.reorder)
        || JSON.stringify(visualDestination(ids, destination)) !== JSON.stringify(plan)) throw new Error('来源、权限或落点已变化，请重新选择');
      return single ? reorderLogMessage(commandTarget, plan, payload) : relocateMessagesBatch(batchInput, batch, payload);
    }, () => {
      if (current() && !merged && (plan.beforeId || plan.afterId)) win.placeLocal(ids, plan);
    }, false, commandTarget.channelId), async () => {
      if (!current()) return;
      revealMovedInMergedSection(ids);
      await afterBatchMove(items, !!(plan.beforeId || plan.afterId));
      done?.();
    });
  }
  const send = () => plan.placements.length ? draftCtl.placeElements(plan.placements, async expectedVersion => {
    if (!current() || previewPublish.value || items.some(it => !win.byId(it.message.id)?.capabilities.reorder)
      || JSON.stringify(visualDestination(ids, destination)) !== JSON.stringify(plan)) throw new Error('来源、权限或落点已变化，请重新选择');
    const payload = { projectId: pid, sectionId: sec.id, expectedVersion, placements: plan.placements };
    return single ? (await reorderLogMessage(commandTarget, plan, payload)).draft_version
      : (await relocateMessagesBatch(batchInput, batch, payload)).draft_version!;
  }, () => {
    if (current() && !merged && (plan.beforeId || plan.afterId)) win.placeLocal(ids, plan);
  }) : single ? reorderMessage(commandTarget, plan) : relocateMessagesBatch(batchInput, batch);
  return runCommand('移动', send, () => {
    if (projectId.value !== pid || querySection.value?.id !== sec.id) return;
    revealMovedInMergedSection(ids);
    afterBatchMove(items, !!(plan.beforeId || plan.afterId));
    done?.();
  });
};

const saveElementMove = async (plan: () => DraftPlacement[]) => {
  const sec = querySection.value;
  const pid = projectId.value;
  const validate = () => {
    if (!sec || querySection.value !== sec || currentSection.value?.id !== sec.id || projectId.value !== pid
      || !caps.value.editDraft || draftCtl.paused.value || draftCtl.historyBusy.value || previewPublish.value) throw new Error('来源或权限已变化，请重新选择');
    if (draftCtl.status.value === 'conflict') throw new Error(draftCtl.lastError.value || '草稿版本冲突，请重新加载');
  };
  validate();
  const placements = plan();
  if (!placements.length) return;
  await draftCtl.placeElements(placements, async expected => {
    validate();
    if (JSON.stringify(plan()) !== JSON.stringify(placements)) throw new Error('落点已变化，请重新选择');
    const byId = new Map(placements.map(p => [p.elementId, p]));
    const elements = draft.value.elements.map(e => {
      const p = byId.get(e.id);
      return p ? { ...e, anchor: p.anchor, order: p.order } : e;
    });
    return (await saveLogDraft(pid, expected, { ...draft.value, elements })).draftVersion;
  }, undefined, 'draft');
};
const relocateElement = (original: LogElement, anchor: LogAnchor) => saveElementMove(() => {
  const e = draft.value.elements.find(el => el.id === original.id);
  if (!e || !sameAnchor(original.anchor, e.anchor) || original.order !== e.order || anchor.sectionId !== querySection.value?.id
    || (anchor.kind === 'message' && !win.byId(anchor.messageId))) throw new Error('锚点已变化，请重新选择');
  return sameAnchor(e.anchor, anchor) ? [] : [{ elementId: e.id, anchor, order: nextOrderAt(draft.value, anchor) }];
});
const onDrop = (nodeId: string, targetId: string, side: 'before' | 'after') => {
  if (nodeId.startsWith('el-') && !busy.value) {
    return runCommand('移动元素', () => saveElementMove(() => planElementDrop(composition.value?.nodes || [],
      draft.value.elements, querySection.value!.id, nodeId, targetId, side, win.complete.value)), () => {});
  }
  const item = win.byId(nodeId);
  if (!item || !item.capabilities.reorder || busy.value) return;
  const node = composition.value?.nodes.find(n => n.id === targetId);
  if (!node) return;
  const destination = { id: targetId, kind: node.kind, side };
  const plan = visualDestination([nodeId], destination);
  if (plan) return executeVisualMove([item], plan, destination);
  if (sectionMulti.value) toast.info(CROSS_CHANNEL_TIP);
};

interface LogRelocateState {
  active: boolean;
  sourceMessageIds: string[];
  target: VisualTarget | null;
}
const relocation = ref<LogRelocateState>({ active: false, sourceMessageIds: [], target: null });
const frameRelocation = computed(() => relocation.value.active ? {
  sourceMessageIds: relocation.value.sourceMessageIds.slice(),
  channel: sectionMulti.value ? sameChannelOfIds(relocation.value.sourceMessageIds) : null,
} : null);
let relocateDialog: ReturnType<typeof dialog.warning> | null = null;
let relocateScrollId: string | null = null;
const cancelRelocate = () => {
  relocation.value = { active: false, sourceMessageIds: [], target: null };
  relocateDialog?.destroy();
  relocateDialog = null;
};
/** 单选模式只重定位一条；多选模式重定位整个选中集合（按显示顺序）。 */
const startRelocate = (ids: string[]) => {
  const multi = selection.multi.value;
  if (busy.value || previewPublish.value || !ids.length || (!multi && ids.length !== 1) || ids.length > 200) return;
  if (ids.some((id) => !win.byId(id)?.capabilities.reorder) || multiReadonly.value) return;
  if (sectionMulti.value && !sameChannelOfIds(ids)) {
    toast.info(CROSS_CHANNEL_TIP);
    return;
  }
  cancelRelocate();
  if (!multi) selection.select(ids[0]);
  const picked = new Set(ids);
  relocation.value = { active: true, sourceMessageIds: windowOrder.value.filter((id) => picked.has(id)), target: null };
};
const relocateDestination = (target: VisualTarget) => {
  const state = relocation.value;
  if (!state.active || previewPublish.value) return null;
  const picked = new Set(state.sourceMessageIds);
  const items = win.items.value.filter(it => picked.has(it.message.id));
  if (items.length !== picked.size || items.some(it => !it.capabilities.reorder)) return null;
  const plan = visualDestination(state.sourceMessageIds, target);
  return plan && { items, plan };
};
const confirmRelocate = (expectedPlan: string) => {
  if (busy.value || !relocation.value.target) return false;
  const destination = relocateDestination(relocation.value.target);
  if (!destination || JSON.stringify(destination.plan) !== expectedPlan) {
    toast.info('落点已变化，请重新选择');
    return cancelRelocate();
  }
  const state = relocation.value;
  const finish = () => {
    if (relocation.value !== state) return;
    const id = destination.items[0].message.id;
    // 单选模式保持源消息选中；多选模式保留整个选中集合，便于继续调整。
    if (!selection.multi.value) selection.select(id);
    relocateScrollId = id;
    cancelRelocate();
  };
  return executeVisualMove(destination.items, destination.plan, relocation.value.target, finish);
};
const relocateSummary = (id: string) => {
  const node = nodeCache.get(id)?.node;
  if (node?.kind !== 'message') return '原消息';
  const text = node.plainText.replace(/\s+/g, ' ').trim();
  return `${node.speakerName.slice(0, 24) || '未命名角色'}：${text.slice(0, 40) || '（无文字内容）'}${text.length > 40 ? '…' : ''}`;
};
const pickRelocateTarget = (targetId: string | null, side: 'before' | 'after' = 'after') => {
  if (!targetId || busy.value || relocateDialog || relocation.value.sourceMessageIds.includes(targetId)) return;
  const node = composition.value?.nodes.find(n => n.id === targetId);
  if (!node) return;
  const target: VisualTarget = { id: targetId, kind: node.kind, side: node.kind === 'message' ? 'after' : side };
  const destination = relocateDestination(target);
  if (!destination) { toast.info(sectionMulti.value ? CROSS_CHANNEL_TIP : '无法移到此位置，请选择其他落点'); return; }
  const expectedPlan = JSON.stringify(destination.plan);
  relocation.value.target = target;
  const sources = relocation.value.sourceMessageIds;
  const label = node.kind === 'element' ? `元素「${node.fields.text?.slice(0, 40) || node.type}」${side === 'before' ? '上方' : '下方'}`
    : `消息「${relocateSummary(targetId)}」之后`;
  const confirmation = dialog.warning({
    title: sources.length > 1 ? '确认批量重定位' : '确认重定位',
    content: sources.length > 1
      ? `将选中的 ${sources.length} 条消息按原有顺序移动到${label}？`
      : `将「${relocateSummary(sources[0])}」移动到${label}？`,
    positiveText: '确认重定位',
    negativeText: '取消',
    onPositiveClick: () => confirmRelocate(expectedPlan),
    onEsc: cancelRelocate,
    onAfterLeave: () => {
      if (relocateDialog !== confirmation) return;
      relocateDialog = null;
      relocation.value.target = null;
    },
  });
  relocateDialog = confirmation;
};
watch([sectionId, projectId, () => JSON.stringify(currentSection.value?.source), previewPublish], () => {
  cancelRelocate();
  relocateScrollId = null;
  // 多选属于当前片段的瞬时状态：切换片段、来源、项目或进入发布预览时整体退出。
  closeBatchDialog();
  selection.exitMulti();
}, { flush: 'sync' });
watch([win.items, orderedIds, () => caps.value.editDraft], () => {
  if (!relocation.value.active) return;
  if (relocation.value.sourceMessageIds.some((id) => !win.byId(id)?.capabilities.reorder)) cancelRelocate();
  else if (relocation.value.target && !relocateDestination(relocation.value.target) && !busy.value) cancelRelocate();
});

// ---- 多选模式：工作台局部瞬时状态 ----
const multiMode = computed(() => selection.multi.value);
const selectedSet = computed(() => new Set(selection.messageIds.value));
/**
 * 一步上移/下移的计划。合并片段：选中消息必须同属一个频道，只在该频道的顺序内跨过一条同频道消息
 * （其他频道的消息与元素都被跳过，元素不改锚）；没有同频道邻居时返回 null。
 */
const stepPlan = (dir: -1 | 1) => {
  const sec = querySection.value;
  if (sec && isMultiChannel(sec.source)) {
    const channel = singleChannelOf(selectedMessages.value.map(itemChannel));
    if (!channel || multiReadonly.value) return null;
    const order = win.items.value.filter((it) => itemChannel(it) === channel).map((it) => it.message.id);
    return planBatchStep(order, selectedSet.value, dir);
  }
  return planBatchStep(windowOrder.value, selectedSet.value, dir, {
    nodes: composition.value?.nodes || [], elements: draft.value.elements, sectionId: sec?.id || '',
  });
};
const stepBlocked = (dir: -1 | 1) => {
  const plan = stepPlan(dir);
  return !plan || (!!plan.placements?.length && (!caps.value.editDraft || draftCtl.paused.value || draftCtl.status.value === 'conflict'));
};
const multiAtTop = computed(() => stepBlocked(-1));
/** 合并片段里上移/下移不可用时的统一提示。 */
const stepEdgeTip = computed(() => sectionMulti.value ? CROSS_CHANNEL_TIP : '');

// ---- 合并片段的频道图例：已加载消息数；点击聚焦一个频道（其他频道淡化），Esc 清除 ----
const channelLegendEntries = computed(() => {
  const sec = querySection.value;
  if (!sec || !isMultiChannel(sec.source)) return [];
  return channelLegend(sectionChannels(sec.source), win.items.value.map(itemChannel), (id) => resolveChannelMark(draft.value, id, sourceChannelName));
});
const channelFocus = ref<string | null>(null);
const channelFocusAnnouncement = ref('');
const setChannelFocus = (id: string | null) => {
  channelFocus.value = id;
  const entry = id ? channelLegendEntries.value.find((e) => e.id === id) : null;
  channelFocusAnnouncement.value = entry ? `仅突出显示 ${entry.label} 频道` : '已取消频道突出显示';
};
watch(() => querySection.value?.id + JSON.stringify(querySection.value?.source.channelIds || []), () => {
  channelFocus.value = null;
  channelFocusAnnouncement.value = '';
});
const multiAtBottom = computed(() => stepBlocked(1));
let batchDialog: ReturnType<typeof dialog.warning> | null = null;
const closeBatchDialog = () => {
  batchDialog?.destroy();
  batchDialog = null;
};
const openBatchDialog = (kind: 'warning' | 'error', options: Parameters<typeof dialog.warning>[0]) => {
  closeBatchDialog();
  const instance = dialog[kind]({
    ...options,
    onAfterLeave: () => {
      if (batchDialog === instance) batchDialog = null;
    },
  });
  batchDialog = instance;
};
const enterMulti = (seedId?: string | null) => {
  if (previewPublish.value) return;
  cancelRelocate();
  selection.enterMulti(seedId);
};
const exitMulti = () => {
  cancelRelocate();
  closeBatchDialog();
  selection.exitMulti();
};

const batchTarget = (items: LogDesignMessage[]) => ({
  channelId: items[0] ? itemChannel(items[0]) : sourceChannelId.value,
  items: items.map((it) => ({ messageId: it.message.id, expectedVersion: it.version })),
});
const mixedChannels = computed(() => selectedMessages.value.length > 1 && !singleChannelOf(selectedMessages.value.map(itemChannel)));
const afterBatchMove = (items: LogDesignMessage[], messageOrderChanged = true) => {
  // 纯元素落点以重载结果为准，不从客户端猜测消息版本。
  if (messageOrderChanged) items.forEach((it) => win.markOwnWrite(it.message.id, it.version + 1));
  return win.load({ preserveWindow: true });
};
const canBatch = (items: LogDesignMessage[], key: 'reorder' | 'remove' | 'edit') => items.length > 0 && items.length <= 200 && items.every((it) => it.capabilities[key]);

let modeDisposed = false;
const switchMultiMode = (mode: LogIcMode) => {
  const items = selectedMessages.value;
  if (busy.value || previewPublish.value || multiReadonly.value || !canBatch(items, 'edit')) return;
  const pending = items.filter(it => logIcMode(it.message) !== mode).map(it => ({ input: target(it), message: it.message }));
  const label = mode === 'ic' ? '场内' : '场外';
  if (!pending.length) return toast.info(`所选消息均为${label}`);
  const project = projectId.value;
  const section = querySection.value?.id;
  const active = () => !modeDisposed && project === projectId.value && section === querySection.value?.id;
  openBatchDialog('warning', {
    title: `转为${label}`,
    content: `将逐条修改 ${pending.length} 条聊天原消息。遇到错误时停止，已保存的修改会保留。`,
    positiveText: `转为${label}`,
    negativeText: '取消',
    onPositiveClick: () => runCommand('切换场内外', async () => {
      let saved = 0;
      try {
        for (const { input, message } of pending) {
          if (!active()) return;
          const result = await updateMessageMode(input, message, mode);
          if (!active()) return;
          onEditorSaved(result, result.version);
          saved++;
        }
      } catch (error) {
        if (active()) {
          toast.warning(`已确认保存 ${saved}/${pending.length} 条，操作已停止`);
          win.scheduleReload(0, true);
          throw error;
        }
      }
    }, () => {
      if (active()) toast.success(`已将 ${pending.length} 条消息转为${label}`);
    }),
  });
};

/** 整体上移/下移一个可见节点；消息排名与必要的元素改锚在同一事务中提交。 */
const moveMulti = (dir: -1 | 1) => {
  const items = selectedMessages.value.slice();
  const sec = querySection.value;
  if (busy.value || previewPublish.value || !sec || !canBatch(items, 'reorder')) return;
  const merged = isMultiChannel(sec.source);
  const replan = () => stepPlan(dir);
  const plan = replan();
  if (!plan || (plan.placements?.length && (!caps.value.editDraft || draftCtl.paused.value || draftCtl.status.value === 'conflict'))) return;
  const pid = projectId.value;
  const source = JSON.stringify(sec.source);
  const current = () => projectId.value === pid && querySection.value?.id === sec.id && JSON.stringify(currentSection.value?.source) === source;
  const input = batchTarget(items);
  const placements = plan.placements;
  // 混合移动中，空目标组只改元素锚点，消息版本不会递增。
  const movedIds = new Set(plan.groups.flatMap(group => group.targetMessageId ? group.messageIds : []));
  const movedItems = items.filter(it => movedIds.has(it.message.id));
  const applyLocal = () => {
    if (!current() || merged) return;
    for (const group of plan.groups) {
      if (group.targetMessageId) win.placeLocal(group.messageIds, plan.placement === 'before'
        ? { beforeId: group.targetMessageId } : { afterId: group.targetMessageId });
    }
  };
  if (caps.value.supportsReorderHistory) {
    return runCommand('移动', () => commitReorderHistory(pid, sec, placements || [], async payload => {
      if (!current() || previewPublish.value || !caps.value.editDraft || draftCtl.paused.value
        || items.some(it => !win.byId(it.message.id)?.capabilities.reorder)
        || JSON.stringify(replan()) !== JSON.stringify(plan)) throw new Error('来源、权限或落点已变化，请重新选择');
      return relocateMessagesBatch(input, plan, payload);
    }, applyLocal, true, input.channelId), () => {
      if (!current()) return;
      revealMovedInMergedSection(items.map(it => it.message.id));
      return afterBatchMove(movedItems);
    });
  }
  const send = () => placements?.length ? draftCtl.placeElements(placements, async expectedVersion => {
    if (!current() || previewPublish.value || !caps.value.editDraft || draftCtl.paused.value
      || items.some(it => !win.byId(it.message.id)?.capabilities.reorder)
      || JSON.stringify(replan()) !== JSON.stringify(plan)) throw new Error('来源、权限或落点已变化，请重新选择');
    return (await relocateMessagesBatch(input, plan, { projectId: pid, sectionId: sec.id, expectedVersion, placements, visualStep: true })).draft_version!;
  }, applyLocal) : relocateMessagesBatch(input, plan);
  return runCommand('移动', send, () => {
    if (!current()) return;
    revealMovedInMergedSection(items.map(it => it.message.id));
    return afterBatchMove(movedItems);
  });
};

const excludeMulti = () => {
  const items = selectedMessages.value.slice();
  if (busy.value || !items.length || items.length > 200 || !caps.value.manageSources) return;
  openBatchDialog('warning', {
    title: '从本 LOG 排除',
    content: `将选中的 ${items.length} 条消息从当前 LOG 中排除。只从当前 LOG 排除，不影响聊天原消息；本次会话内可在“发布”面板撤销。`,
    positiveText: `排除 ${items.length} 条`,
    negativeText: '取消',
    onPositiveClick: () => excludeSelected(items),
  });
};

const removeMulti = () => {
  const items = selectedMessages.value.slice();
  if (busy.value || mixedChannels.value || !canBatch(items, 'remove')) return;
  const input = batchTarget(items);
  openBatchDialog('error', {
    title: '删除聊天原消息',
    content: `将从聊天记录中删除选中的 ${items.length} 条原消息。这不只是从 LOG 移除：频道中的这些消息也会被删除，且无法在这里恢复。若只想不在 LOG 中显示，请改用“排除”。`,
    positiveText: `删除 ${items.length} 条原消息`,
    negativeText: '取消',
    onPositiveClick: () => runCommand('删除', () => removeMessagesBatch(input), () => {
      items.forEach((it) => win.removeLocal(it.message.id));
      selection.clear();
      win.scheduleReload(300, true);
      toast.success(`已删除 ${items.length} 条原消息`);
    }),
  });
};

const selectAllMulti = () => {
  selection.selectAll();
  if (!win.complete.value) toast.info(`已选中已加载的 ${selection.messageIds.value.length} 条消息；本片段尚未完整加载`);
};

// ---- 右键菜单：原消息上的轻量入口 ----
const ctxMenu = ref({ show: false, x: 0, y: 0, nodeId: '' });
const ctxOptions = computed<DropdownOption[]>(() => {
  const item = win.byId(ctxMenu.value.nodeId);
  if (!item) return [];
  if (multiMode.value) {
    return [
      { key: 'toggle', label: selection.selected.value.includes(item.message.id) ? '取消选中此消息' : '选中此消息' },
      { type: 'divider', key: 'd1' },
      { key: 'exit', label: '退出多选' },
    ];
  }
  return [
    { key: 'multi', label: '多选（从此消息开始）' },
    { type: 'divider', key: 'd1' },
    { key: 'edit', label: '编辑正文', disabled: !item.capabilities.edit },
    { key: 'relocate', label: '重定位…', disabled: busy.value || !item.capabilities.reorder },
    ...(collabSupported.value ? [{ key: 'bookmark', label: '添加书签', disabled: bookmarks.busy.value }] : []),
  ];
});
const openContextMenu = (nodeId: string, x: number, y: number) => {
  if (previewPublish.value || !win.byId(nodeId)) return;
  ctxMenu.value = { show: true, x, y, nodeId };
};
const onContextSelect = (key: string) => {
  const id = ctxMenu.value.nodeId;
  ctxMenu.value.show = false;
  if (!win.byId(id)) return;
  if (key === 'multi') enterMulti(id);
  else if (key === 'toggle') selection.select(id);
  else if (key === 'exit') exitMulti();
  else if (key === 'edit') {
    selection.select(id);
    openEditor(id, 'content');
  } else if (key === 'relocate') startRelocate([id]);
  else if (key === 'bookmark') void addBookmark(id);
};

const removeSelected = () => {
  const item = selectedMessages.value[0];
  if (!item) return;
  dialog.error({
    title: '删除原消息',
    content: '这会从聊天记录中删除这条原消息（不仅是 LOG），删除后无法在这里恢复。若只想不在 LOG 中显示，请使用“仅从本 LOG 排除”。',
    positiveText: '确认删除原消息',
    negativeText: '取消',
    onPositiveClick: () => runCommand('删除', () => removeMessage(target(item)), () => {
      win.removeLocal(item.message.id);
      selection.clear();
      win.scheduleReload(300, true);
    }),
  });
};

/** 本会话内的排除记录（服务端不提供排除列表读取接口，仅能撤销本会话内的操作）。 */
const sessionExclusions = ref<Array<{ sectionId: string; ids: string[]; label: string; undo?: LogExclusionRestore[] }>>([]);
watch(projectId, () => { sessionExclusions.value = []; }, { flush: 'sync' });
const setExcluded = async (sectionIdValue: string, ids: string[], excluded: boolean, restore?: LogExclusionRestore[]) => {
  if (busy.value || draftCtl.historyBusy.value || !caps.value.manageSources) return;
  const pid = projectId.value;
  busy.value = true;
  try {
    const write = (writeIds: string[], exclude: boolean, anchors?: LogExclusionRestore[], replaying = false) => draftCtl.placeElements([], async expected => {
      if (projectId.value !== pid || !caps.value.manageSources) throw new Error('工程或权限已变化，请重试');
      return updateLogExclusions(pid, sectionIdValue, expected, writeIds, exclude, anchors, replaying || undefined);
    }, undefined, replaying ? 'replay' : 'command', (committed: LogExclusionResult) => {
      let nextExcluded = !excluded;
      let nextRestore = committed.undo;
      const changed = committed.changedMessageIds ?? ids;
      if (!changed.length) {
        if (committed.placements?.length) draftCtl.clearHistory();
        return;
      }
      return async () => {
        const epoch = draftCtl.historyEpoch.value;
        const existing = sessionExclusions.value.find(entry => entry.sectionId === sectionIdValue && changed.every(id => entry.ids.includes(id)));
        const result = await write(changed, nextExcluded, !nextExcluded || caps.value.supportsReorderHistory ? nextRestore : undefined, true);
        if (projectId.value !== pid || epoch !== draftCtl.historyEpoch.value) return;
        nextRestore = result.undo;
        sessionExclusions.value = sessionExclusions.value.flatMap(entry => {
          if (entry.sectionId !== sectionIdValue || !entry.ids.some(id => changed.includes(id))) return [entry];
          const remaining = entry.ids.filter(id => !changed.includes(id));
          // Anchor repairs for a partially restored group no longer form a valid pair.
          return remaining.length ? [{ ...entry, ids: remaining, undo: undefined, label: `${remaining.length} 条` }] : [];
        });
        if (nextExcluded) sessionExclusions.value = [...sessionExclusions.value, {
          sectionId: sectionIdValue, ids: changed, undo: result.undo, label: existing?.label || `${changed.length} 条`,
        }];
        nextExcluded = !nextExcluded;
        await win.load({ preserveWindow: true });
      };
    });
    const result = await write(ids, excluded, restore);
    return projectId.value === pid ? result : undefined;
  } catch (error) {
    toast.error(describeLogError(error, excluded ? '排除失败' : '恢复失败'));
  } finally {
    busy.value = false;
  }
};
const excludeSelected = async (items: LogDesignMessage[] = selectedMessages.value) => {
  const sec = querySection.value;
  if (!items.length || !sec) return;
  const ids = items.map((it) => it.message.id);
  const result = await setExcluded(sec.id, ids, true);
  if (result) {
    const changed = result.changedMessageIds ?? ids;
    if (!changed.length) return;
    const first = nodeCache.get(ids[0])?.node;
    sessionExclusions.value = [...sessionExclusions.value, { sectionId: sec.id, ids: changed, undo: result.undo, label: `${changed.length} 条（${first?.speakerName || ''}：${(first?.plainText || '').slice(0, 16)}…）` }];
    selection.clear();
    void win.load({ preserveWindow: true });
    toast.success('已从本 LOG 排除，聊天原消息不受影响');
  }
};
const undoExclusion = async (index: number) => {
  const entry = sessionExclusions.value[index];
  if (!entry) return;
  if (await setExcluded(entry.sectionId, entry.ids, false, entry.undo)) {
    sessionExclusions.value = sessionExclusions.value.filter(e => e !== entry);
    void win.load({ preserveWindow: true });
  }
};

// ---- 元素插入 ----
const insertShow = ref(false);
const insertAnchor = ref<LogAnchor | null>(null);
const insertOptions = computed(() => LOG_ELEMENT_TYPES.map((type) => {
  const a = elementAvailability(type, activePkg.value);
  return { type, disabled: !a.templateId, reason: a.reason };
}));
const requestInsert = (anchor: LogAnchor) => {
  insertAnchor.value = anchor;
  insertShow.value = true;
};
const insertAtSelection = (side: 'before' | 'after') => {
  const item = selectedMessages.value[0];
  const sec = querySection.value;
  if (!item || !sec) return;
  requestInsert({ kind: 'message', sectionId: sec.id, messageId: item.message.id, side });
};
const insertAtMessage = (messageId: string, side: 'before' | 'after') => {
  const sec = querySection.value;
  if (!sec || !win.byId(messageId)) return;
  selection.select(messageId);
  requestInsert({ kind: 'message', sectionId: sec.id, messageId, side });
};
const doInsert = (type: LogElementType, image: LogImageRef | null) => {
  const anchor = insertAnchor.value;
  if (!anchor) return;
  let createdId = '';
  draftCtl.update((d) => {
    const el = createElement(d, type, anchor, activePkg.value, image);
    if (el) {
      insertElement(d, el);
      createdId = el.id;
    }
  });
  insertShow.value = false;
  if (createdId) {
    focusElementId.value = createdId;
    selection.select(`el-${createdId}`);
    openPanel('elements');
  }
};
const removeElement = (id: string) => {
  draftCtl.update((d) => {
    d.elements = d.elements.filter((e) => e.id !== id);
  });
  selection.clear();
};

// ---- iframe 事件 ----
const onFrameEvent = (event: FrameEvent) => {
  // iframe 内的点击不会冒泡到外层，菜单在画布有任何交互时关闭。
  if (ctxMenu.value.show && event.type !== 'progress' && event.type !== 'context') ctxMenu.value.show = false;
  if ((relocation.value.active || selection.multi.value) && ['imageResize', 'open', 'drop', 'action'].includes(event.type)) return;
  switch (event.type) {
    case 'historyAction':
      void runHistory(event.action);
      break;
    case 'proofPick':
    case 'proofDecide':
    case 'proofNav':
      proofreadPanelRef.value?.onFrameEvent(event);
      break;
    case 'proofMapped':
      proofreadPanelRef.value?.onFrameEvent(event);
      finishProofReveal();
      break;
    case 'imageResize':
      if (caps.value.editDraft && orderedIds.value.includes(event.nodeId)) {
        draftCtl.update((d) => updateDraftImageWidth(d, event));
      }
      break;
    case 'select':
      if (relocation.value.active) {
        pickRelocateTarget(event.nodeId, event.side);
        break;
      }
      selection.select(event.nodeId, { shift: event.shift, additive: event.additive });
      if (!selection.multi.value && event.nodeId?.startsWith('el-')) focusElementId.value = event.nodeId.slice(3);
      break;
    case 'context':
      if (!relocation.value.active) openContextMenu(event.nodeId, event.x, event.y);
      break;
    case 'open':
      if (event.nodeId.startsWith('el-')) {
        focusElementId.value = event.nodeId.slice(3);
        openPanel('elements');
      } else {
        const item = win.byId(event.nodeId);
        if (item?.capabilities.edit) openEditor(event.nodeId, 'content');
      }
      break;
    case 'dragStart':
      win.cancelLoadMore();
      break;
    case 'drop':
      if (frameComposition !== composition.value || laidOutRevision !== frameRevision || previewPublish.value) {
        toast.info('预览落点已变化，请重新拖动');
        break;
      }
      onDrop(event.nodeId, event.targetId, event.side);
      break;
    case 'action': {
      const item = win.byId(event.nodeId);
      if (!item) break;
      if (event.action === 'edit') {
        selection.select(event.nodeId);
        if (item.capabilities.edit) openEditor(event.nodeId, 'content');
      } else if (event.action === 'insert-before') {
        if (caps.value.editDraft) insertAtMessage(event.nodeId, 'before');
      } else if (event.action === 'insert-after') {
        if (caps.value.editDraft) insertAtMessage(event.nodeId, 'after');
      } else if (event.action === 'jump-source') {
        jumpToSource(event.nodeId);
      }
      break;
    }
    case 'key':
      if (event.key === 'Escape') onEscape();
      else proofreadPanelRef.value?.handleKey(event.key);
      break;
    case 'scrollMiss':
      if (win.nextCursor.value) toast.info('目标位置尚未加载，请先加载更多消息');
      break;
    case 'anchor':
      if (frameComposition === composition.value && laidOutRevision === frameRevision) onViewportAnchor(event.anchor);
      break;
    default:
      break;
  }
};
/** Esc 分层：先关菜单；正在选择重定位目标时只取消重定位（保留多选）；再收起校对批注卡片；多选时退出多选；否则清除选择。 */
const onEscape = () => {
  if (ctxMenu.value.show) ctxMenu.value.show = false;
  else if (relocation.value.active) cancelRelocate();
  else if (batchDialog || editorShow.value || insertShow.value) return;
  else if (proofreadPanelRef.value?.escape()) return;
  else if (channelFocus.value) setChannelFocus(null);
  else if (selection.multi.value) exitMulti();
  else selection.clear();
};
const onGlobalKey = (e: KeyboardEvent) => {
  if (e.key === 'Escape') {
    onEscape();
    return;
  }
  const action = logHistoryShortcut(e, historyAvailability.value);
  if (action && !batchDialog && !relocateDialog && !hasHistoryOverlay()) {
    e.preventDefault();
    void runHistory(action);
  }
};
window.addEventListener('keydown', onGlobalKey);

const locate = (nodeId: string) => {
  // 多选模式下定位只滚动，不改变选中集合。
  if (!selection.multi.value) selection.select(nodeId);
  previewRef.value?.scrollTo(nodeId, true);
};
/** 预览和批注都已准备好时才定位，避免切片段后把请求发送给旧文档。 */
const finishProofReveal = () => {
  const target = pendingProofReveal.value;
  if (!target || target.signal?.aborted || querySection.value?.id !== target.sectionId || !revealTargetLoaded(target)) return;
  if ((target.signal || target.nodeId) && (frameComposition !== composition.value || laidOutRevision !== frameRevision)) return;
  const nodeId = target.nodeId || target.messageId;
  if (!layoutInfo.value?.map[nodeId]?.length) return;
  if (target.key) {
    if (!proofMarks.value?.some((n) => n.nodeId === target.messageId && n.items.some((i) => i.key === target.key))) return;
    previewRef.value?.proofReveal(target.key);
  } else if (target.signal || target.select) locate(nodeId);
  else if (target.resumeAnchor) previewRef.value?.restoreViewport(target.resumeAnchor);
  else previewRef.value?.scrollTo(nodeId, true);
  pendingProofReveal.value = null;
};
const revealTargetLoaded = (target: NonNullable<typeof pendingProofReveal.value>) => {
  if (!target.messageId) return !target.untilComplete || win.complete.value;
  // 过滤消息不会出现在 byId 中，但其元素已经可以定位。
  if (target.nodeId?.startsWith('el-')) return composition.value?.anchorStates.get(target.nodeId.slice(3)) === 'attached';
  return !!win.byId(target.messageId);
};
/** 导航目标未加载时，沿用现有分页接口，且每次只追加一页。 */
const continueProofReveal = () => {
  const target = pendingProofReveal.value;
  if (!target) return;
  if (target.signal?.aborted || sectionId.value !== target.sectionId) { pendingProofReveal.value = null; return; }
  if (querySection.value?.id !== target.sectionId) {
    if (draftCtl.status.value === 'error' || draftCtl.status.value === 'conflict') {
      if (!target.resumeAnchor) toast.error('切换来源片段失败，请先解决草稿保存错误');
      pendingProofReveal.value = null;
    }
    return;
  }
  if (win.error.value) {
    if (!target.resumeAnchor) toast.error(`加载定位目标失败：${win.error.value}`);
    pendingProofReveal.value = null;
    return;
  }
  if (win.loadedSectionId.value !== target.sectionId || win.loading.value) return;
  if (revealTargetLoaded(target)) { finishProofReveal(); return; }
  if (win.nextCursor.value) { void win.loadMore(); return; }
  if (!target.resumeAnchor) toast.warning(target.messageId ? '来源片段中没有找到该消息（可能已删除或排除）' : '没有找到目标位置');
  pendingProofReveal.value = null;
};
watch([sectionId, () => querySection.value?.id, win.items, win.loading, win.nextCursor, win.error, win.loadedSectionId, () => draftCtl.status.value, proofMarks], continueProofReveal, { flush: 'post' });
/** 审阅导航：切换来源后自动逐页加载至目标消息。 */
const revealProof = (key: string, messageId: string, targetSectionId: string) => {
  if (!sections.value.some((s) => s.id === targetSectionId)) {
    toast.warning('校对来源片段已不可用，请重新扫描');
    return;
  }
  pendingProofReveal.value = { key, messageId, sectionId: targetSectionId };
  if (sectionId.value !== targetSectionId) sectionId.value = targetSectionId;
  continueProofReveal();
};
/** 列表标题定位同样按需加载，不要求用户手动加载到目标页。 */
const locateProofMessage = (messageId: string, targetSectionId: string, signal?: AbortSignal) => {
  if (!signal && querySection.value?.id === targetSectionId && win.byId(messageId)) {
    locate(messageId);
    return;
  }
  if (!sections.value.some((s) => s.id === targetSectionId)) {
    toast.warning('来源片段已不可用，请重新查找');
    return;
  }
  pendingProofReveal.value = { key: null, messageId, sectionId: targetSectionId, signal };
  if (sectionId.value !== targetSectionId) sectionId.value = targetSectionId;
  continueProofReveal();
};

/**
 * 定位到任意节点（消息或 `el-<元素 id>`），按需切换来源片段并逐页加载。
 * 书签与协作者跳转使用 select；恢复上次位置保留分页片段和视口偏移。
 */
const revealNode = (targetSectionId: string, nodeId: string, mode: { select?: boolean; resumeAnchor?: FrameAnchor } = {}) => {
  if (!sections.value.some((s) => s.id === targetSectionId)) {
    if (!mode.resumeAnchor) toast.warning('目标来源片段已不可用');
    return;
  }
  let messageId = nodeId;
  let untilComplete = false;
  if (nodeId.startsWith('el-')) {
    const element = draft.value.elements.find((e) => `el-${e.id}` === nodeId);
    if (!element || element.anchor.sectionId !== targetSectionId) {
      if (!mode.resumeAnchor) toast.warning('目标元素已不存在，已切换到所在章节');
      sectionId.value = targetSectionId;
      return;
    }
    messageId = element.anchor.kind === 'message' ? element.anchor.messageId : '';
    untilComplete = element.anchor.kind === 'sectionEnd';
  }
  pendingProofReveal.value = { key: null, messageId, nodeId, sectionId: targetSectionId, untilComplete, ...mode };
  if (sectionId.value !== targetSectionId) sectionId.value = targetSectionId;
  continueProofReveal();
};

const locateFindMessage = (messageId: string, targetSectionId: string, signal: AbortSignal) => {
  findingInAnotherSection = true;
  try {
    locateProofMessage(messageId, targetSectionId, signal);
  } finally {
    findingInAnotherSection = false;
  }
};

// ---- 书签与上次位置 ----
const bookmarks = useLogBookmarks(projectId, () => collabSupported.value);
/** 预览视口顶部的锚点（iframe 排版及滚动时上报）。 */
const viewportAnchor = shallowRef<(FrameAnchor & { sectionId: string }) | null>(null);
const nodeSummary = (nodeId: string) => {
  const node = nodeCache.get(nodeId)?.node;
  if (node?.kind === 'message') {
    const text = node.plainText.replace(/\s+/g, ' ').trim();
    return `${node.speakerName.slice(0, 16) || '未命名角色'}：${text.slice(0, 18) || '（无文字内容）'}${text.length > 18 ? '…' : ''}`;
  }
  const element = nodeId.startsWith('el-') ? draft.value.elements.find((e) => `el-${e.id}` === nodeId) : null;
  if (element) {
    const text = typeof element.content.text === 'string' ? element.content.text.trim() : '';
    return `元素：${text.slice(0, 24) || element.type}`;
  }
  return '';
};
/** 添加书签的目标：单选的节点优先，否则取视口顶部。 */
const bookmarkTarget = computed(() => {
  const sec = querySection.value;
  if (!sec || previewPublish.value) return null;
  const picked = selection.selected.value;
  const ids = new Set(orderedIds.value);
  const anchor = viewportAnchor.value;
  const viewportNodeId = anchor?.sectionId === sec.id && ids.has(anchor.nodeId) ? anchor.nodeId : '';
  const nodeId = !selection.multi.value && picked.length === 1 && ids.has(picked[0]) ? picked[0] : viewportNodeId;
  if (!nodeId) return null;
  return { sectionId: sec.id, nodeId, selected: nodeId === picked[0], summary: nodeSummary(nodeId) };
});
const bookmarkTargetText = computed(() => {
  const t = bookmarkTarget.value;
  return t ? `${t.selected ? '选中的' : '视口顶部的'}${t.nodeId.startsWith('el-') ? '元素' : '消息'}「${t.summary || '…'}」` : '';
});
const bookmarkCreateTarget = ref<{ projectId: string; sectionId: string; nodeId: string; label: string; location: string } | null>(null);
watch(projectId, () => { bookmarkCreateTarget.value = null; });
const addBookmark = (nodeId?: string) => {
  const sec = querySection.value;
  const target = nodeId && sec ? { sectionId: sec.id, nodeId, summary: nodeSummary(nodeId) } : bookmarkTarget.value;
  if (!target || bookmarks.busy.value) return;
  bookmarkCreateTarget.value = {
    projectId: projectId.value,
    sectionId: target.sectionId,
    nodeId: target.nodeId,
    label: Array.from(target.summary || sectionLocation(target.sectionId) || '书签').slice(0, 60).join(''),
    location: sectionLocation(target.sectionId) || '',
  };
};
const createBookmark = async (label: string, visibility: LogBookmarkVisibility) => {
  const target = bookmarkCreateTarget.value;
  if (!target || target.projectId !== projectId.value) return;
  if (await bookmarks.add({ sectionId: target.sectionId, nodeId: target.nodeId, label, visibility })) {
    if (bookmarkCreateTarget.value === target) bookmarkCreateTarget.value = null;
    toast.success('已添加书签');
  } else if (bookmarks.error.value) toast.error(bookmarks.error.value);
};
const bookmarkLocation = (b: LogBookmark) => sectionLocation(b.sectionId);
const jumpToBookmark = (b: LogBookmark) => revealNode(b.sectionId, b.nodeId, { select: true });
const followPresence = (p: LogPresence) => {
  if (!p.sectionId) return;
  const nodeId = p.editingMessageId || p.messageId;
  if (nodeId) revealNode(p.sectionId, nodeId, { select: true });
  else if (sections.value.some((s) => s.id === p.sectionId)) sectionId.value = p.sectionId;
};

// 上次位置：滚动停止后记录视口锚点；进行中的定位（含恢复本身）期间不记录。
let resumeTimer: ReturnType<typeof setTimeout> | null = null;
const saveResume = () => {
  if (resumeTimer) clearTimeout(resumeTimer);
  resumeTimer = null;
  const anchor = viewportAnchor.value;
  if (!anchor || querySection.value?.id !== anchor.sectionId || pendingProofReveal.value || previewPublish.value
    || !orderedIds.value.includes(anchor.nodeId)) return;
  writeResumePosition(userStore.info.id, projectId.value, anchor);
};
const onViewportAnchor = (anchor: FrameAnchor | null) => {
  const sectionId = querySection.value?.id;
  viewportAnchor.value = anchor && sectionId ? { ...anchor, sectionId } : null;
  if (!viewportAnchor.value || pendingProofReveal.value || previewPublish.value) return;
  if (resumeTimer) clearTimeout(resumeTimer);
  resumeTimer = setTimeout(saveResume, 800);
};
onBeforeUnmount(() => {
  if (resumeTimer) saveResume();
});
onMounted(() => {
  const resume = readResumePosition(userStore.info.id, projectId.value);
  if (resume) {
    const { sectionId, nodeId, fragmentIndex = 0, offsetWithinViewport = 0 } = resume;
    revealNode(sectionId, nodeId, { resumeAnchor: { nodeId, fragmentIndex, offsetWithinViewport } });
  }
});

// ---- 草稿字段 ----
const titleModel = computed({
  get: () => draft.value.title,
  set: (v: string) => draftCtl.update((d) => {
    d.title = v.slice(0, 200);
  }, { mergeKey: 'title' }),
});
// 单来源章节直接以章节出现；多来源章节分组列出其片段，选择的仍是来源片段。
const sectionOptions = computed(() => chapters.value.map((c, i) => (c.sections.length === 1
  ? { label: chapterTitle(c, i), value: c.sections[0].id }
  : {
      type: 'group' as const,
      label: chapterTitle(c, i),
      key: c.key,
      children: c.sections.map((s) => ({ label: sectionLabel(s, sourceChannelName), value: s.id })),
    })));
const sectionsShow = ref(false);
const exportShow = ref(false);
const pdfShow = ref(false);

// ---- 浏览器打印（后台 PDF 不可用时的降级路径）：完整加载当前来源片段并切到纸张模式后复用预览打印 ----
const onLayoutError = (message: string, revision: number) => {
  if (revision < frameRevision) return;
  layoutError.value = message;
  if (!printLayoutWaiter) return;
  const waiter = printLayoutWaiter;
  printLayoutWaiter = null;
  waiter.reject(new Error(message || '打印排版失败'));
};
const waitForPrintLayout = (targetRevision: number, timeoutMs = 120000) => new Promise<FrameLayoutResult>((resolve, reject) => {
  const timer = setTimeout(() => {
    printLayoutWaiter = null;
    reject(new Error('等待排版超时，请稍后重试'));
  }, timeoutMs);
  printLayoutWaiter = {
    targetRevision,
    resolve: (r) => { clearTimeout(timer); resolve(r); },
    reject: (e) => { clearTimeout(timer); reject(e); },
  };
});
const printShow = ref(false);
const printBusy = ref(false);
const printError = ref('');
const printPageCount = computed(() => layoutInfo.value?.pageCount || 0);
const loadWholeSectionForPrint = async () => {
  const sectionAtStart = querySection.value?.id;
  while (!win.complete.value) {
    if (querySection.value?.id !== sectionAtStart) throw new Error('打印准备已取消：来源片段已切换');
    if (win.error.value) throw new Error(win.error.value);
    if (win.loading.value) {
      await new Promise<void>((resolve) => {
        const stopWatch = watch(win.loading, (busy) => {
          if (busy) return;
          stopWatch();
          resolve();
        });
      });
      continue;
    }
    if (win.nextCursor.value === null) break;
    await win.loadMore();
  }
  if (win.error.value) throw new Error(win.error.value);
};
const startBrowserPrint = async () => {
  if (printBusy.value || !previewRef.value) return;
  printBusy.value = true;
  printError.value = '';
  try {
    await loadWholeSectionForPrint();
    // 先排空 Vue 的数据监听，再同步刷新 debounce 中的文档。旧 Frame 的结果不能完成此 waiter。
    await nextTick();
    if (buildTimer) clearTimeout(buildTimer);
    buildTimer = null;
    if (viewMode.value === 'flow') viewMode.value = 'single';
    rebuild(true);
    if (!frame.value) throw new Error('当前来源片段没有可打印页面');
    const result = await waitForPrintLayout(frame.value.revision);
    if (!result?.pageCount) throw new Error('当前来源片段没有可打印页面');
  } catch (error) {
    printLayoutWaiter = null;
    printError.value = error instanceof Error ? error.message : String(error);
  } finally {
    printBusy.value = false;
  }
  printShow.value = true;
};
const runPrint = async (range?: FramePrintRange) => {
  if (printBusy.value || !previewRef.value) return;
  printBusy.value = true;
  printError.value = '';
  try {
    await previewRef.value.print(range);
  } catch (error) {
    printError.value = error instanceof Error ? error.message : String(error);
  } finally {
    printBusy.value = false;
  }
};

const saveStatusText = computed(() => ({
  saved: '已保存',
  dirty: '未保存',
  saving: '保存中…',
  error: '保存失败',
  conflict: '冲突',
}[draftCtl.status.value]));

const historyOverlay = ref(false);
const hasHistoryOverlay = () => Array.from(document.querySelectorAll<HTMLElement>('.n-modal, .n-drawer, .n-dialog, .n-popconfirm, .n-base-select-menu, .log-find__options, [aria-modal="true"]'))
  .some(el => el.getClientRects().length > 0);
let historyOverlayObserver: MutationObserver | undefined;
onMounted(() => {
  const refresh = () => { historyOverlay.value = hasHistoryOverlay(); };
  historyOverlayObserver = new MutationObserver(refresh);
  historyOverlayObserver.observe(document.body, { childList: true, subtree: true, attributes: true, attributeFilter: ['style', 'hidden', 'aria-hidden'] });
  refresh();
});
const historyAllowed = computed(() => caps.value.editDraft && !busy.value && !previewPublish.value
  && !editorShow.value && !insertShow.value && !sectionsShow.value && !studioOpen.value && !proofView.value?.active
  && !exportShow.value && !pdfShow.value && !printShow.value && !bookmarkCreateTarget.value && !historyOverlay.value);
const historyAvailability = computed(() => ({
  undo: historyAllowed.value && draftCtl.canUndo.value,
  redo: historyAllowed.value && draftCtl.canRedo.value,
}));
const historyControls = computed(() => [
  { action: 'undo' as const, icon: ArrowBackUp, label: `撤销（${draftCtl.undoCount.value} 步，Ctrl/Cmd+Z）`, count: draftCtl.undoCount.value },
  { action: 'redo' as const, icon: ArrowForwardUp, label: `重做（${draftCtl.redoCount.value} 步，Ctrl+Y 或 Ctrl/Cmd+Shift+Z）`, count: draftCtl.redoCount.value },
]);
const runHistory = async (action: LogHistoryDirection) => {
  if (!historyAvailability.value[action] || batchDialog || relocateDialog || hasHistoryOverlay()) return;
  try {
    if (!await draftCtl[action]()) return;
    const ids = new Set(draft.value.elements.map(e => e.id));
    if (focusElementId.value && !ids.has(focusElementId.value)) focusElementId.value = null;
    if (failedMove.value && !ids.has(failedMove.value.elementId)) failedMove.value = null;
    selection.prune(new Set(orderedIds.value));
    const moving = relocation.value;
    if (moving.active && (moving.sourceMessageIds.some(id => !win.byId(id)?.capabilities.reorder)
      || (moving.target && !relocateDestination(moving.target)))) cancelRelocate();
  } catch (error) {
    toast.error(describeLogError(error, action === 'undo' ? '撤销失败' : '重做失败'));
  }
};
const downloadLocalDraft = () => downloadJson(`log-draft-${projectId.value}-v${draftCtl.draftVersion.value}.json`, draftCtl.localSnapshotJson());

const zoomSteps = [0.5, 0.75, 1, 1.25, 1.5, 2];
const zoomOptions = zoomSteps.map((z) => ({ label: `${Math.round(z * 100)}%`, value: z }));
const stepZoom = (dir: -1 | 1) => {
  const next = dir > 0 ? zoomSteps.find((z) => z > zoom.value + 1e-6) : [...zoomSteps].reverse().find((z) => z < zoom.value - 1e-6);
  if (next) zoom.value = next;
};

const issueCount = computed(() => (layoutInfo.value?.warnings.length || 0) + (layoutInfo.value?.missingAssets || 0) + (frame.value?.issues.length || 0));

// ---- 工作区底色跟随外层主题（含暗色与自定义主题） ----
const canvasRef = ref<HTMLElement | null>(null);
const canvasTone = shallowRef<{ color: string; dark: boolean; accent: string } | null>(null);
/** 将任意 CSS 颜色（含 color-mix 结果）规范为 rgb()，供 iframe 校验后使用。 */
const readCanvasTone = () => {
  const el = canvasRef.value;
  if (!el) return;
  const css = getComputedStyle(el).backgroundColor;
  const ctx = document.createElement('canvas').getContext('2d', { willReadFrequently: true });
  if (!ctx || !css) return;
  ctx.fillStyle = css;
  ctx.fillRect(0, 0, 1, 1);
  const [r, g, b] = ctx.getImageData(0, 0, 1, 1).data;
  const color = `rgb(${r}, ${g}, ${b})`;
  ctx.fillStyle = getComputedStyle(el).getPropertyValue('--log-wb-accent').trim();
  ctx.fillRect(0, 0, 1, 1);
  const [ar, ag, ab] = ctx.getImageData(0, 0, 1, 1).data;
  const accent = `rgb(${ar}, ${ag}, ${ab})`;
  const dark = (0.2126 * r + 0.7152 * g + 0.0722 * b) / 255 < 0.45;
  if (canvasTone.value?.color !== color || canvasTone.value.dark !== dark || canvasTone.value.accent !== accent) canvasTone.value = { color, dark, accent };
};
let themeObserver: MutationObserver | null = null;
onMounted(() => {
  readCanvasTone();
  themeObserver = new MutationObserver(readCanvasTone);
  themeObserver.observe(document.documentElement, { attributes: true, attributeFilter: ['data-display-palette', 'data-custom-theme', 'style', 'class'] });
});
const goWorld = () => router.push({ name: 'world-detail', params: { worldId: props.context.worldId } });

onBeforeUnmount(() => {
  modeDisposed = true;
  cancelRelocate();
  closeBatchDialog();
  if (buildTimer) clearTimeout(buildTimer);
  themeObserver?.disconnect();
  historyOverlayObserver?.disconnect();
  window.removeEventListener('keydown', onGlobalKey);
  onResizeEnd();
});
</script>

<template>
  <div class="log-wb" :class="{ 'is-narrow': narrow }">
    <header class="log-wb__bar" role="toolbar" aria-label="LOG 排版工具栏">
      <div class="log-wb__group log-wb__group--doc">
        <button type="button" class="log-wb__icon-btn" title="返回世界" aria-label="返回世界" @click="goWorld">
          <n-icon :component="ArrowLeft" size="18" />
        </button>
        <span class="log-wb__badge" aria-hidden="true">LOG</span>
        <n-input
          v-model:value="titleModel"
          class="log-wb__title"
          :title="draft.title"
          size="small"
          :bordered="false"
          :disabled="!caps.editDraft"
          maxlength="200"
          placeholder="LOG 名称"
          aria-label="LOG 名称"
        />
        <span class="log-wb__crumb" aria-hidden="true">/</span>
        <n-select
          v-model:value="sectionId"
          class="log-wb__section"
          size="small"
          :bordered="false"
          :consistent-menu-width="false"
          :options="sectionOptions"
          placeholder="无章节"
          aria-label="章节"
        />
        <button type="button" class="log-wb__text-btn log-wb__sources" @click="sectionsShow = true">
          {{ caps.manageSources ? '章节与来源' : '章节结构' }}
        </button>
      </div>

      <div class="log-wb__group log-wb__group--view">
        <div class="log-wb__seg" role="radiogroup" aria-label="预览方式">
          <button
            v-for="m in viewModes"
            :key="m.value"
            type="button"
            role="radio"
            :aria-checked="viewMode === m.value"
            :class="{ 'is-on': viewMode === m.value }"
            @click="viewMode = m.value"
          >
            {{ m.label }}
          </button>
        </div>
        <div class="log-wb__seg" role="radiogroup" aria-label="预览发布效果">
          <button type="button" role="radio" aria-label="设计视图" :aria-checked="!previewPublish" :class="{ 'is-on': !previewPublish }" title="设计视图：显示选择与快捷操作" @click="previewPublish = false">
            <n-icon :component="Pencil" size="14" /><span class="log-wb__optional-label">设计</span>
          </button>
          <button
            type="button"
            role="radio"
            :aria-checked="previewPublish"
            aria-label="发布效果"
            :class="{ 'is-on': previewPublish }"
            :title="currentIsFragment ? '当前片段的发布版式；公开章节会按编排串联全部片段' : '发布效果：公开读者看到的版式'"
            @click="previewPublish = true"
          >
            <n-icon :component="Eye" size="14" /><span class="log-wb__optional-label">{{ currentIsFragment ? '片段发布效果' : '发布效果' }}</span>
          </button>
        </div>
        <button
          type="button"
          class="log-wb__text-btn log-wb__multi-btn"
          :class="{ 'is-on': multiMode }"
          :aria-pressed="multiMode"
          aria-label="多选消息"
          :disabled="previewPublish || !sections.length"
          :title="previewPublish ? '在设计视图中使用多选' : multiMode ? '退出多选 (Esc)' : '多选消息：批量移动、重定位、排除与删除（也可右键消息进入）'"
          @click="multiMode ? exitMulti() : enterMulti()"
        >
          <n-icon :component="ListCheck" size="16" /><span class="log-wb__optional-label">多选</span>
        </button>
      </div>

      <div class="log-wb__group log-wb__group--actions">
        <LogFindReplace
          class="log-wb__find"
          :project-id="projectId"
          :draft="draft"
          :chapter-sections="currentChapter?.sections || []"
          :chapter-epoch="findChapterEpoch"
          :sections="sections"
          :window-items="win.items.value"
          :can-replace="caps.editOwnMessages || caps.editOthersMessages"
          :can-edit-draft="caps.editDraft"
          :update="draftCtl.update"
          :flush="draftCtl.flush"
          :save-error="draftCtl.lastError.value"
          @locate="locateFindMessage"
          @saved="onEditorSaved"
        />
        <button
          v-if="collabPeers.length"
          type="button"
          class="log-wb__peers"
          :title="collabTitle"
          :aria-label="`${collabPeers.length} 位设计者正在协作，查看协作者与书签`"
          @click="openPanel('bookmarks')"
        >
          <span
            v-for="p in collabPeers.slice(0, 3)"
            :key="p.userId"
            class="log-wb__peer"
            :title="presenceName(p)"
            :class="{ 'is-editing': collab.others.value.some((o) => o.userId === p.userId && o.editingMessageId) }"
            :style="{ background: presenceColor(p.userId) }"
          >
            <UserAvatar :src="p.avatar" :size="24" :border="false" :fallback-text="presenceName(p)" use-text-fallback :text-fallback-accent-color="presenceColor(p.userId)" />
          </span>
          <span v-if="collabPeers.length > 3" class="log-wb__peer is-more">+{{ collabPeers.length - 3 }}</span>
        </button>
        <div v-if="caps.editDraft" class="log-wb__history" role="group" aria-label="排版历史">
          <n-button v-for="control in historyControls" :key="control.action" size="small" quaternary
            :title="control.label" :aria-label="control.label" :disabled="!historyAvailability[control.action]" @click="runHistory(control.action)">
            <n-icon :component="control.icon" size="16" /><span aria-hidden="true">{{ control.count }}</span>
          </n-button>
        </div>
        <span class="log-wb__save" :class="`is-${draftCtl.status.value}`" :aria-label="saveStatusText" :title="draftCtl.lastError.value || `${saveStatusText} · 草稿 v${draftCtl.draftVersion.value}`">
          <i class="log-wb__save-dot" aria-hidden="true" /><span class="log-wb__optional-label">{{ saveStatusText }}</span>
        </span>
        <n-tooltip trigger="hover">
          <template #trigger>
            <n-button class="log-wb__export" size="small" quaternary :circle="narrow" aria-label="导出" @click="exportShow = true">
              <template #icon><n-icon :component="Download" /></template>
              <span v-if="!narrow" class="log-wb__optional-label">导出</span>
            </n-button>
          </template>
          按当前 LOG 编排顺序导出传统格式
        </n-tooltip>
        <n-tooltip trigger="hover">
          <template #trigger>
            <n-button class="log-wb__export" size="small" quaternary :circle="narrow" aria-label="导出 PDF" :disabled="!sections.length" @click="pdfShow = true">
              <template #icon><n-icon :component="Printer" /></template>
              <span v-if="!narrow" class="log-wb__optional-label">PDF</span>
            </n-button>
          </template>
          后台生成整份 LOG 的 PDF，或使用浏览器打印当前片段
        </n-tooltip>
        <n-button
          size="small"
          type="primary"
          class="log-wb__publish"
          aria-label="发布"
          :disabled="!caps.publish"
          :title="caps.publish ? '发布前检查与发布' : '仅世界管理者可以发布'"
          @click="openPanel('publish')"
        >
          <template #icon><n-icon :component="Rocket" /></template>
          <span class="log-wb__optional-label">发布</span>
        </n-button>
        <button
          type="button"
          class="log-wb__icon-btn"
          :class="{ 'is-on': panelVisible }"
          :title="panelVisible ? '收起设计面板' : '展开设计面板'"
          aria-label="设计面板"
          :aria-expanded="panelVisible"
          @click="panelVisible ? hidePanel() : openPanel(panelTab)"
        >
          <n-icon :component="LayoutSidebarRight" size="18" />
        </button>
      </div>
    </header>

    <div class="log-wb__notices">
      <n-alert v-if="draftCtl.status.value === 'conflict'" type="error" title="草稿冲突">
        {{ draftCtl.lastError.value }}。不会自动覆盖服务器上的版本。
        <n-space size="small" style="margin-top: 6px">
          <n-button size="small" @click="downloadLocalDraft">下载本地草稿 JSON</n-button>
          <n-button size="small" type="primary" @click="emit('reload')">重新加载</n-button>
        </n-space>
      </n-alert>
      <n-alert v-else-if="draftCtl.status.value === 'error'" type="warning" :show-icon="false">
        <span v-if="!caps.supportsContentOverrides && Object.keys(draft.messageContentOverrides || {}).length">当前服务器未声明支持校对正文覆盖，需同步部署后端。可以备份本地草稿，再删除未保存的校对正文。</span>
        {{ draftCtl.lastError.value }}
        <n-button size="tiny" style="margin-left: 8px" @click="draftCtl.save()">重试保存</n-button>
        <n-button v-if="!caps.supportsContentOverrides && Object.keys(draft.messageContentOverrides || {}).length" size="tiny" @click="downloadLocalDraft">备份本地草稿</n-button>
        <n-popconfirm v-if="!caps.supportsContentOverrides && Object.keys(draft.messageContentOverrides || {}).length" @positive-click="draftCtl.update((next) => { delete next.messageContentOverrides; })">
          <template #trigger><n-button size="tiny">清除本地校对正文</n-button></template>
          将删除尚未被服务器支持的工程正文覆盖；请先备份需要保留的校对结果。
        </n-popconfirm>
      </n-alert>
      <n-alert v-if="win.error.value" type="error" :show-icon="false">
        {{ win.error.value }}
        <n-button size="tiny" style="margin-left: 8px" @click="win.load({ preserveWindow: true })">重试</n-button>
      </n-alert>
      <n-alert v-if="styleError" type="error" :show-icon="false">{{ styleError }}</n-alert>
      <n-alert v-if="win.staleHint.value && !win.error.value" type="info" :show-icon="false">来源消息已在别处变化，正在同步…</n-alert>
      <n-alert v-if="win.outsideRange.value && win.outsideRange.value.count > 0" type="info" :show-icon="false">
        当前片段截止时间后还有 {{ win.outsideRange.value.count }} 条符合筛选的消息。插在旧消息前的新消息也可能在此范围外。
        <n-button v-if="caps.manageSources" size="tiny" :disabled="!canExtendSourceRange" @click="extendSourceRange">延长至最新消息</n-button>
        <span v-else>请联系管理者延长来源范围。</span>
        <span>延长后会纳入截止时间之后所有符合筛选的消息。</span>
      </n-alert>
    </div>

    <div class="log-wb__main">
      <section ref="canvasRef" class="log-wb__canvas" :class="{ 'is-multi': multiMode }" aria-label="纸张预览">
        <div v-if="!sections.length" class="log-wb__empty">
          <n-icon :component="Book2" size="40" class="log-wb__empty-icon" />
          <div class="log-wb__empty-title">还没有章节</div>
          <p class="log-wb__empty-text">{{ caps.manageSources ? '添加一个章节并选择来源频道后，消息会在这里排版成页面。' : '请联系世界管理者设置来源频道。' }}</p>
          <n-button v-if="caps.manageSources" size="small" type="primary" @click="sectionsShow = true">添加章节来源</n-button>
        </div>
        <LogPreviewFrame
          v-else
          ref="previewRef"
          :doc="frame?.doc || null"
          :asset-tokens="frame?.assetTokens || []"
          :prepare-assets="assets.prepare"
          :mode="viewMode === 'flow' ? 'flow' : 'paged'"
          :spread="viewMode === 'spread'"
          :design="!previewPublish"
          :can-resize-images="caps.editDraft && !previewPublish"
          :can-move-elements="caps.editDraft && !previewPublish && !draftCtl.paused.value && draftCtl.status.value !== 'conflict'"
          :relocation="frameRelocation"
          :collab-marks="collabMarks"
          :multi="multiMode"
          :channel-focus="channelFocus"
          :selection="selection.selected.value"
          :history="historyAvailability"
          :proof-marks="previewPublish ? null : proofMarks"
          :proof-view="previewPublish ? null : proofView"
          :zoom="zoom"
          :canvas="canvasTone"
          :title="`${draft.title} 排版预览`"
          @frame-event="onFrameEvent"
          @near-end="onNearEnd"
          :frame-revision="frame?.revision || 0"
          @layout="onLayout"
          @layout-error="onLayoutError"
          @busy="(b: boolean) => (layoutBusy = b)"
        />

        <div class="log-wb__float log-wb__float--top">
          <Transition name="log-wb-pop" mode="out-in">
            <LogMultiSelectBar
              v-if="multiMode"
              key="multi"
              :messages="selectedMessages"
              :mixed-channels="mixedChannels"
              :total="win.items.value.length"
              :has-element-target="composition?.nodes.some(n => n.kind === 'element')"
              :complete="win.complete.value"
              :at-top="multiAtTop"
              :at-bottom="multiAtBottom"
              :edge-tip="stepEdgeTip"
              :can-manage-sources="caps.manageSources"
              :can-edit-draft="caps.editDraft"
              :template-ids="messageTemplates"
              :template-overrides="draft.messageTemplateOverrides || {}"
              :busy="busy"
              :range-mode="selection.rangeMode.value"
              :range-anchored="!!selection.rangeAnchor.value"
              :relocating="relocation.active"
              @select-all="selectAllMulti"
              @toggle-range="selection.toggleRangeMode()"
              @move="moveMulti"
              @relocate="startRelocate(selection.messageIds.value)"
              @cancel-relocate="cancelRelocate"
              @exclude="excludeMulti"
              @remove="removeMulti"
              @mode="switchMultiMode"
              @exit="exitMulti"
              @template="applyMessageTemplate"
            />
            <LogSelectionBar
              v-else-if="relocation.active || selection.selected.value.length"
              key="single"
              :messages="selectedMessages"
              :element="selectedElement"
              :can-edit-draft="caps.editDraft"
              :can-manage-sources="caps.manageSources"
              :busy="busy"
              :is-first="multiAtTop"
              :is-last="multiAtBottom"
              :edge-tip="stepEdgeTip"
              :relocating-count="relocation.active ? relocation.sourceMessageIds.length : 0"
              :template-ids="messageTemplates"
              :template-overrides="draft.messageTemplateOverrides || {}"
              @template="applyMessageTemplate"
              @edit="(tab) => selectedMessages[0] && openEditor(selectedMessages[0].message.id, tab)"
              @jump-source="jumpToSource"
              @move="moveSelected"
              @relocate="startRelocate(selection.messageIds.value)"
              @cancel-relocate="cancelRelocate"
              @insert="insertAtSelection"
              @remove="removeSelected"
              @exclude="excludeSelected"
              @edit-element="openPanel('elements')"
              @remove-element="selectedElement && removeElement(selectedElement.id)"
              @multi="enterMulti()"
              @clear="selection.clear()"
            />
          </Transition>
        </div>

        <n-dropdown
          trigger="manual"
          placement="bottom-start"
          size="small"
          :show="ctxMenu.show"
          :x="ctxMenu.x"
          :y="ctxMenu.y"
          :options="ctxOptions"
          @select="onContextSelect"
          @clickoutside="ctxMenu.show = false"
        />

        <div v-if="studioPreview || (studioOpen && narrow && studioPeek)" class="log-wb__float log-wb__float--studio">
          <span v-if="studioPreview" class="log-wb__studio-badge">预览：样式设计器中的工作副本（未保存，不改变当前 LOG）</span>
          <n-button v-if="studioOpen && narrow && studioPeek" size="small" type="primary" @click="studioPeek = false">返回样式设计器</n-button>
        </div>

        <div v-if="!previewPublish && editingPeers.length" class="log-wb__float log-wb__editing" role="status" aria-live="polite">
          <button v-for="p in editingPeers.slice(0, 3)" :key="p.userId" type="button" class="log-wb__editing-person" :title="`${describePresence(p)}，点击定位`" @click="followPresence(p)">
            <i :style="{ background: presenceColor(p.userId) }" aria-hidden="true" />
            <span>{{ presenceName(p) }} 正在编辑<span class="log-wb__editing-location">{{ sectionLocation(p.sectionId) || '未选择章节' }}</span></span>
          </button>
          <button v-if="editingPeers.length > 3" type="button" class="log-wb__editing-person" @click="openPanel('bookmarks')">另有 {{ editingPeers.length - 3 }} 位设计者正在编辑</button>
        </div>

        <div v-if="channelLegendEntries.length && !previewPublish" class="log-wb__float log-wb__legend" role="group" aria-label="频道图例：点击只突出显示该频道">
          <button
            v-for="entry in channelLegendEntries"
            :key="entry.id"
            type="button"
            class="log-wb__legend-item"
            :class="{ 'is-on': channelFocus === entry.id, 'is-dim': !!channelFocus && channelFocus !== entry.id }"
            :aria-pressed="channelFocus === entry.id"
            :title="channelFocus === entry.id ? `取消突出显示（Esc）` : `只突出显示 ${entry.label}`"
            @click="setChannelFocus(channelFocus === entry.id ? null : entry.id)"
          >
            <i class="log-wb__legend-dot" :style="{ background: entry.color }" aria-hidden="true" />
            <span class="log-wb__legend-label">{{ entry.label }}</span>
            <span class="log-wb__legend-count" :aria-label="`已加载 ${entry.count} 条`">{{ entry.count }}</span>
          </button>
          <span class="log-wb__sr-only" aria-live="polite">{{ channelFocusAnnouncement }}</span>
        </div>

        <div v-if="sections.length" class="log-wb__float log-wb__float--zoom" role="group" aria-label="缩放">
          <button type="button" class="log-wb__icon-btn is-sm" :disabled="zoom <= zoomSteps[0]" title="缩小" aria-label="缩小" @click="stepZoom(-1)">
            <n-icon :component="Minus" size="15" />
          </button>
          <n-select v-model:value="zoom" class="log-wb__zoom-select" size="tiny" :bordered="false" :consistent-menu-width="false" :options="zoomOptions" aria-label="缩放比例" />
          <button type="button" class="log-wb__icon-btn is-sm" :disabled="zoom >= zoomSteps[zoomSteps.length - 1]" title="放大" aria-label="放大" @click="stepZoom(1)">
            <n-icon :component="Plus" size="15" />
          </button>
        </div>
      </section>

      <LogStyleStudio
        v-if="studioOpen"
        v-show="!(narrow && studioPeek)"
        ref="studioRef"
        class="log-wb__studio"
        :library="styleLibrary"
        :draft="draft"
        :bound-package="stylePkg"
        :can-bind="caps.editDraft"
        :bind="bindStyle"
        :request="studioRequest"
        :narrow="narrow"
        @close="onStudioClosed"
        @preview="(p: StyleStudioPreview | null) => (studioPreview = p)"
        @peek="studioPeek = true"
      />

      <div v-if="narrow && panelOpen && !studioOpen" class="log-wb__scrim" aria-hidden="true" @click="panelOpen = false" />

      <aside class="log-wb__inspector" :class="{ 'is-collapsed': !panelVisible || (narrow && studioOpen) }" aria-label="设计面板">
        <div v-show="panelVisible && !studioOpen" class="log-wb__dock" :style="narrow ? undefined : { width: `${panelWidth}px` }">
          <div
            v-if="!narrow"
            class="log-wb__resizer"
            role="separator"
            aria-orientation="vertical"
            aria-label="调整面板宽度"
            tabindex="0"
            @pointerdown.prevent="onResizeStart"
            @keydown="onResizeKey"
          />
          <div class="log-wb__dock-head">
            <div class="log-wb__dock-title">
              <strong>{{ panelMeta.label }}</strong>
              <span>{{ panelMeta.hint }}</span>
            </div>
            <button type="button" class="log-wb__icon-btn is-sm" title="收起设计面板" aria-label="收起设计面板" @click="hidePanel">
              <n-icon :component="X" size="16" />
            </button>
          </div>
          <div class="log-wb__dock-body" role="tabpanel" :aria-label="panelMeta.label">
            <LogBulkPanel
              v-if="panelTab === 'bulk'"
              :project-id="projectId"
              :world-id="context.worldId"
              :section="querySection"
              :messages="win.items.value"
              :can-bulk="caps.bulkAppearance"
              :draft="draft"
              :update="draftCtl.update"
              :can-edit-draft="caps.editDraft"
              :template-ids="messageTemplates"
              @applied="win.load({ preserveWindow: true })"
            />
            <LogElementsPanel
              v-else-if="panelTab === 'elements'"
              :draft="draft"
              :update="draftCtl.update"
              :move="relocateElement"
              v-model:failed-move="failedMove"
              :style-package="activePkg"
              :anchor-states="composition?.anchorStates || null"
              :section-id="querySection?.id || ''"
              :messages="win.items.value"
              :complete="win.complete.value"
              :can-edit="caps.editDraft"
              :focus-element-id="focusElementId"
              :scope-label="fragmentHint ? '片段' : '章节'"
              @locate="locate"
              :library="assetLibrary"
              @request-insert="requestInsert"
            />
            <LogPagePanel
              v-else-if="panelTab === 'page'"
              :draft="draft" :update="draftCtl.update" :style-package="activePkg" :can-edit="caps.editDraft" :library="assetLibrary"
              :unified-platform-font-supported="!!caps.supportsUnifiedPlatformFont"
            />
            <LogStylePanel
              v-else-if="panelTab === 'style'"
              :draft="draft"
              :update="draftCtl.update"
              :style-package="stylePkg"
              :can-edit="caps.editDraft"
              :library="styleLibrary"
              :bind="bindStyle"
              :channel-name="sourceChannelName"
              @preview="(p: LogStylePackage | null) => (libraryPreview = p)"
              @open-studio="openStudio"
            />
            <LogAssetsPanel
              v-else-if="panelTab === 'assets'"
              :library="assetLibrary"
              @locate-element="openElementFromPublish"
              @open-page="openPanel('page')"
            />
            <LogBookmarksPanel
              v-else-if="panelTab === 'bookmarks'"
              :supported="collabSupported"
              :items="bookmarks.items.value"
              :loading="bookmarks.loading.value"
              :error="bookmarks.error.value"
              :busy="bookmarks.busy.value"
              :add-target="bookmarkTargetText"
              :location-of="bookmarkLocation"
              :collaborators="collab.others.value"
              :name-of="presenceName"
              :describe-presence="describePresence"
              @add="addBookmark()"
              @jump="jumpToBookmark"
              @rename="(b: LogBookmark, label: string) => bookmarks.rename(b, label)"
              @remove="(b: LogBookmark) => bookmarks.remove(b)"
              @retry="bookmarks.reload()"
              @follow="followPresence"
            />
            <LogPublishPanel
              v-else-if="panelTab === 'publish'"
              :context="context"
              :slug="slug"
              :draft-ctl="draftCtl"
              :sections="sections"
              :loaded-count="win.items.value.length"
              :complete="win.complete.value"
              :current-is-fragment="currentIsFragment"
              :anchor-states="composition?.anchorStates || null"
              :layout="layoutInfo"
              :template-issues="frame?.issues || []"
              :session-exclusions="sessionExclusions"
              @undo-exclusion="undoExclusion"
              @locate-element="openElementFromPublish"
              @reload="emit('reload')"
            />
            <!-- 首次打开后保持挂载：切换到其他面板不丢失扫描结果与撤销记录。 -->
            <LogProofreadPanel
              v-if="proofreadMounted"
              ref="proofreadPanelRef"
              v-show="panelTab === 'proofread'"
              :project-id="projectId"
              :world-id="context.worldId"
              :draft="draft"
              :update="draftCtl.update"
              :flush="draftCtl.flush"
              :save-error="draftCtl.lastError.value"
              :can-edit-draft="caps.editDraft"
              :can-edit-messages="caps.editOwnMessages || caps.editOthersMessages"
              :sections="sections"
              :chapter-section-ids="currentChapter?.sections.map((s) => s.id) || (querySection ? [querySection.id] : [])"
              :window-section-id="querySection?.id || ''"
              :window-items="win.items.value"
              :window-complete="win.complete.value"
              :window-source-version="win.sourceVersion.value"
              :selected-ids="selection.messageIds.value"
              :canvas-el="canvasRef"
              :narrow="narrow"
              :design="!previewPublish"
              :focused="proofFocus"
              @locate="locateProofMessage"
              @marks="(nodes: FrameProofNode[] | null) => (proofMarks = nodes)"
              @view="(v: FrameProofView | null) => (proofView = v)"
              @reveal="revealProof"
              @focus="setProofFocus"
              @saved="onEditorSaved"
            />
          </div>
        </div>

        <nav class="log-wb__rail" role="tablist" aria-label="设计面板导航" aria-orientation="vertical">
          <button
            v-for="item in panelItems"
            :key="item.key"
            type="button"
            role="tab"
            class="log-wb__rail-btn"
            :class="{ 'is-on': panelVisible && !studioOpen && panelTab === item.key, 'is-current': panelTab === item.key }"
            :aria-selected="panelVisible && !studioOpen && panelTab === item.key"
            :title="item.hint"
            @click="onRailClick(item.key)"
          >
            <n-icon :component="item.icon" size="20" />
            <span>{{ item.label }}</span>
            <i v-if="item.key === 'publish' && issueCount" class="log-wb__rail-dot" aria-hidden="true" />
          </button>
        </nav>
      </aside>
    </div>

    <footer class="log-wb__status" role="status" aria-live="polite">
      <span class="log-wb__stat is-strong">{{ currentChapter ? chapterTitle(currentChapter, currentChapterIndex) : '—' }}</span>
      <span v-if="fragmentHint" class="log-wb__stat">片段：{{ fragmentHint }}</span>
      <span class="log-wb__stat">已加载 {{ win.items.value.length }} 条{{ win.loading.value ? '（加载中…）' : win.complete.value ? '（当前范围完整）' : '' }}</span>
      <button v-if="win.nextCursor.value && !win.loading.value" type="button" class="log-wb__link-btn" @click="win.loadMore()">加载更多</button>
      <span v-if="layoutInfo" class="log-wb__stat">{{ viewMode === 'flow' ? '流式' : `共 ${layoutInfo.pageCount} 页${win.complete.value ? '' : '（未完整，页数暂不确定）'}` }}</span>
      <span v-if="layoutBusy" class="log-wb__stat is-busy">排版中…</span>
      <button v-if="layoutInfo?.warnings.length" type="button" class="log-wb__chip is-warn" title="查看发布前检查" @click="openPanel('publish')">
        <n-icon :component="AlertTriangle" size="13" />{{ layoutInfo.warnings.length }} 个排版警告
      </button>
      <button v-if="layoutInfo?.missingAssets" type="button" class="log-wb__chip is-warn" title="查看发布前检查" @click="openPanel('publish')">
        <n-icon :component="AlertTriangle" size="13" />{{ layoutInfo.missingAssets }} 个资源缺失（已用占位）
      </button>
      <button v-if="frame?.issues.length" type="button" class="log-wb__chip is-warn" :title="frame.issues.join('\n')" @click="openPanel('publish')">
        <n-icon :component="AlertTriangle" size="13" />{{ frame.issues.length }} 个模板问题
      </button>
      <span v-if="layoutError" class="log-wb__stat is-error">{{ layoutError }}</span>
      <span class="log-wb__spacer" />
      <span class="log-wb__stat">{{ Math.round(zoom * 100) }}%</span>
      <span class="log-wb__stat">草稿 v{{ draftCtl.draftVersion.value }}</span>
    </footer>

    <LogBookmarkDialog
      :show="!!bookmarkCreateTarget"
      :label="bookmarkCreateTarget?.label || ''"
      :location="bookmarkCreateTarget?.location || ''"
      :busy="bookmarks.busy.value"
      @update:show="(show: boolean) => { if (!show) bookmarkCreateTarget = null; }"
      @create="createBookmark"
    />

    <LogMessageEditor
      v-model:show="editorShow"
      v-model:tab="editorTab"
      :item="editorItem"
      :position="editorPosition"
      :project-id="projectId"
      :section-id="querySection?.id || ''"
      :channel-id="editorItem ? itemChannel(editorItem) : sourceChannelId"
      :can-edit-draft="caps.editDraft"
      :content-override="editorContentOverride"
      :typography="editorTypography"
      @saved="onEditorSaved"
      @clear-override="clearEditorOverride"
    />

    <LogStandardExportDialog
      v-if="exportShow"
      v-model:show="exportShow"
      :project-id="projectId"
      :draft-ctl="draftCtl"
    />

    <LogPdfExportDialog
      v-if="pdfShow"
      :page-font="logPlatformFontId(draft.page.fontFamily) ? '' : draft.page.fontFamily"
      :preview-fonts="pdfPreviewFonts"
      v-model:show="pdfShow"
      :project-id="projectId"
      :draft-ctl="draftCtl"
      :title="draft.title"
      @browser-print="startBrowserPrint"
    />
    <LogPrintDialog
      v-model:show="printShow"
      :page-count="printPageCount"
      :busy="printBusy"
      :error-text="printError"
      @print="runPrint"
    />

    <LogSectionsDialog
      v-model:show="sectionsShow"
      :draft="draft"
      :update="draftCtl.update"
      :check-source-range="checkSourceRange"
      :world-id="context.worldId"
      :can-manage="caps.manageSources"
      :multi-channel-supported="!!caps.supportsMultiChannelSources"
      :channel-sequence-supported="!!caps.supportsChannelSequence"
      :content-filters-supported="!!caps.supportsSourceContentFilters"
      :can-edit-draft="caps.editDraft"
      :current-section-id="sectionId || null"
      @select="(id: string) => (sectionId = id)"
    />

    <LogInsertElementDialog
      v-model:show="insertShow"
      :options="insertOptions"
      :can-edit="caps.editDraft"
      :library="assetLibrary"
      @insert="doInsert"
    />
  </div>
</template>

<style scoped>
.log-wb {
  --log-wb-accent: var(--primary-color, #2f6fde);
  --log-wb-chrome: var(--sc-bg-elevated, #fff);
  --log-wb-line: var(--sc-border-strong, rgba(15, 23, 42, 0.12));
  --log-wb-line-soft: var(--sc-border-mute, rgba(15, 23, 42, 0.06));
  --log-wb-hover: var(--sc-chip-bg, rgba(15, 23, 42, 0.05));
  --log-wb-muted: var(--sc-text-secondary, #475569);
  --log-wb-canvas: color-mix(in srgb, var(--sc-bg-page, #f5f5f7) 84%, #8a8a8f);
  container: log-workbench / inline-size;
  flex: 1;
  min-width: 0;
  min-height: 0;
  display: flex;
  flex-direction: column;
  background: var(--sc-bg-surface, #f5f5f4);
  color: var(--sc-text-primary, #222);
  font-size: 13px;
}

/* ---- 顶部工具栏 ---- */
.log-wb__bar {
  position: relative;
  z-index: 3;
  display: flex;
  flex-wrap: nowrap;
  align-items: center;
  gap: 8px;
  min-height: 48px;
  padding: 6px 10px;
  border-bottom: 1px solid var(--log-wb-line);
  background: var(--log-wb-chrome);
}

.log-wb__group {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.log-wb__group--doc {
  flex: 1 1 0;
  min-width: min-content;
}

.log-wb__group--view {
  flex: none;
  gap: 6px;
}

.log-wb__group--actions {
  flex: 0 1 auto;
  min-width: min-content;
  justify-content: flex-end;
}

.log-wb__history {
  display: inline-flex;
  flex: none;
}

.log-wb__history .n-button {
  width: 35px;
  padding-inline: 2px;
  font-variant-numeric: tabular-nums;
}

.log-wb__history :deep(.n-button__content) {
  gap: 2px;
}

.log-wb__group--actions > .log-wb__find {
  flex: 1 1 200px;
  min-width: 144px;
  max-width: 224px;
}

.log-wb__find :deep(.log-find__input) {
  min-width: 64px;
}

.log-wb__badge {
  flex: none;
  padding: 2px 6px;
  border-radius: 5px;
  font-size: 10px;
  font-weight: 700;
  letter-spacing: 0.08em;
  color: var(--log-wb-accent);
  background: color-mix(in srgb, var(--log-wb-accent) 12%, transparent);
}

/* 文档名与章节以“可编辑文字”呈现，悬停/聚焦时才显示底色。 */
.log-wb__title,
.log-wb__section :deep(.n-base-selection),
.log-wb__zoom-select :deep(.n-base-selection) {
  --n-color: transparent !important;
  --n-color-active: transparent !important;
  --n-color-focus: transparent !important;
  --n-color-disabled: transparent !important;
  background-color: transparent !important;
}

.log-wb__title {
  flex: 1 1 180px;
  min-width: 80px;
  max-width: 220px;
  font-weight: 600;
  border-radius: 6px;
  transition: background-color 0.12s ease;
}

.log-wb__title:hover,
.log-wb__title:focus-within,
.log-wb__section:hover {
  background-color: var(--log-wb-hover) !important;
}

.log-wb__title :deep(.n-input__input-el) {
  font-weight: 600;
}

.log-wb__crumb {
  flex: none;
  color: var(--log-wb-muted);
  opacity: 0.5;
}

.log-wb__section {
  flex: 1 1 150px;
  min-width: 96px;
  max-width: 170px;
  border-radius: 6px;
}

.log-wb__section :deep(.n-base-selection) {
  --n-color: var(--log-wb-hover) !important;
  --n-color-active: var(--log-wb-hover) !important;
  --n-color-focus: var(--log-wb-hover) !important;
  background-color: var(--log-wb-hover) !important;
  box-shadow: inset 0 0 0 1px var(--log-wb-line-soft);
  border-radius: 7px;
}

.log-wb__section:hover :deep(.n-base-selection),
.log-wb__section:focus-within :deep(.n-base-selection) {
  box-shadow: inset 0 0 0 1px var(--log-wb-line);
}

/* 无边框按钮：工具栏、面板与浮动控件共用 */
.log-wb__icon-btn,
.log-wb__text-btn,
.log-wb__link-btn,
.log-wb__chip,
.log-wb__seg > button,
.log-wb__rail-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 5px;
  border: 0;
  background: transparent;
  color: inherit;
  font: inherit;
  white-space: nowrap;
  cursor: pointer;
  transition: background-color 0.12s ease, color 0.12s ease, box-shadow 0.12s ease;
}

.log-wb__icon-btn {
  flex: none;
  width: 32px;
  height: 32px;
  border-radius: 8px;
  color: var(--log-wb-muted);
}

.log-wb__icon-btn.is-sm {
  width: 26px;
  height: 26px;
  border-radius: 6px;
}

.log-wb__icon-btn:hover:not(:disabled),
.log-wb__text-btn:hover {
  background: var(--log-wb-hover);
  color: var(--sc-text-primary, #222);
}

.log-wb__icon-btn.is-on {
  color: var(--log-wb-accent);
  background: color-mix(in srgb, var(--log-wb-accent) 12%, transparent);
}

.log-wb__icon-btn:disabled {
  opacity: 0.35;
  cursor: not-allowed;
}

.log-wb__text-btn {
  flex: none;
  height: 30px;
  padding: 0 9px;
  border-radius: 7px;
  color: var(--sc-text-primary, #222);
  background: var(--log-wb-hover);
  box-shadow: inset 0 0 0 1px var(--log-wb-line-soft);
}

.log-wb__text-btn .n-icon {
  color: var(--log-wb-accent);
}

.log-wb__text-btn:hover,
.log-wb__text-btn:focus-visible {
  background: color-mix(in srgb, var(--log-wb-accent) 9%, var(--log-wb-chrome));
  box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--log-wb-accent) 30%, var(--log-wb-line));
}

.log-wb__text-btn:focus-visible {
  outline: 2px solid color-mix(in srgb, var(--log-wb-accent) 38%, transparent);
  outline-offset: 1px;
}

.log-wb__seg {
  display: inline-flex;
  padding: 2px;
  border-radius: 9px;
  background: var(--log-wb-hover);
  box-shadow: inset 0 0 0 1px var(--log-wb-line-soft);
}

.log-wb__seg > button {
  height: 26px;
  padding: 0 11px;
  border-radius: 7px;
  color: var(--log-wb-muted);
}

.log-wb__seg > button:hover {
  color: var(--sc-text-primary, #222);
}

.log-wb__seg > button.is-on {
  color: var(--sc-text-primary, #222);
  font-weight: 600;
  background: var(--log-wb-chrome);
  box-shadow: 0 1px 2px rgba(15, 23, 42, 0.12), 0 0 0 1px var(--log-wb-line-soft);
}

.log-wb__peers {
  flex: none;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 4px;
  border: 0;
  border-radius: 999px;
  background: transparent;
  cursor: pointer;
}

.log-wb__peers:hover {
  background: var(--log-wb-hover);
}

.log-wb__peers:focus-visible {
  outline: 2px solid var(--log-wb-accent);
  outline-offset: 1px;
}

.log-wb__peer {
  flex: 0 0 24px;
  display: grid;
  place-items: center;
  width: 24px;
  height: 24px;
  border-radius: 50%;
  box-shadow: 0 0 0 2px var(--log-wb-chrome);
  color: #fff;
  font-size: 11px;
  font-weight: 600;
  line-height: 1;
}

.log-wb__peer :deep(.avatar-shell) {
  border-radius: 50%;
}

.log-wb__peer.is-editing {
  box-shadow: 0 0 0 2px var(--log-wb-chrome), 0 0 0 3.5px var(--log-wb-accent);
}

.log-wb__peer.is-more {
  background: var(--log-wb-hover);
  color: var(--log-wb-muted);
}

.log-wb__save {
  flex: none;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 0 4px;
  font-size: 12px;
  color: var(--log-wb-muted);
}

.log-wb__save-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: #18a058;
}

.log-wb__save.is-dirty .log-wb__save-dot {
  background: #d99a1e;
}

.log-wb__save.is-saving .log-wb__save-dot {
  background: var(--log-wb-accent);
  animation: log-wb-pulse 1s ease-in-out infinite;
}

.log-wb__save.is-error,
.log-wb__save.is-conflict {
  color: #d03050;
  font-weight: 600;
}

.log-wb__save.is-error .log-wb__save-dot,
.log-wb__save.is-conflict .log-wb__save-dot {
  background: #d03050;
}

@keyframes log-wb-pulse {
  50% {
    opacity: 0.35;
  }
}

.log-wb__publish {
  flex: none;
}

/* 按工作台实际宽度收起按钮文字，给查找与头像保留空间。 */
@container log-workbench (max-width: 1560px) {
  .log-wb__bar .log-wb__optional-label,
  .log-wb__bar .log-wb__badge,
  .log-wb__bar .log-wb__crumb {
    display: none;
  }

  .log-wb__bar .log-wb__group--doc {
    /* 返回、标题、章节选择、间距和按钮内边距，另留出“章节与来源”的文字宽度。 */
    min-width: calc(196px + 5em);
  }

  .log-wb__bar .log-wb__title {
    min-width: 56px;
  }

  .log-wb__bar .log-wb__section {
    min-width: 72px;
  }

  .log-wb__bar .log-wb__seg > button {
    padding: 0 8px;
  }

  .log-wb__bar .log-wb__export,
  .log-wb__bar .log-wb__publish {
    width: 30px;
    padding: 0;
  }

  .log-wb__export :deep(.n-button__icon),
  .log-wb__publish :deep(.n-button__icon) {
    margin: 0;
  }
}

@container log-workbench (max-width: 1100px) {
  .log-wb__bar {
    gap: 6px;
    padding-inline: 8px;
  }

  .log-wb__bar .log-wb__group {
    gap: 4px;
  }

  .log-wb__bar .log-wb__text-btn {
    padding-inline: 7px;
  }

  .log-wb__bar .log-wb__seg > button {
    padding-inline: 6px;
  }
}

/* ---- 提示条 ---- */
.log-wb__notices {
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: 8px 12px;
  border-bottom: 1px solid var(--log-wb-line-soft);
  background: var(--log-wb-chrome);
}

.log-wb__notices:empty {
  display: none;
}

/* ---- 主区：画布 + Inspector ---- */
.log-wb__main {
  flex: 1;
  min-height: 0;
  display: flex;
  position: relative;
}

.log-wb__canvas {
  flex: 1;
  min-width: 0;
  min-height: 0;
  position: relative;
  background: var(--log-wb-canvas);
}

.log-wb__canvas :deep(.log-preview-frame__busy) {
  top: auto;
  right: auto;
  bottom: 14px;
  left: 14px;
  color: var(--sc-text-primary, #444);
  background: var(--log-wb-chrome);
  box-shadow: 0 2px 10px rgba(15, 23, 42, 0.16), 0 0 0 1px var(--log-wb-line-soft);
}

.log-wb__empty {
  height: 100%;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 8px;
  padding: 24px;
  text-align: center;
}

.log-wb__empty-icon {
  color: var(--log-wb-muted);
  opacity: 0.6;
}

.log-wb__empty-title {
  font-size: 15px;
  font-weight: 600;
}

.log-wb__empty-text {
  max-width: 320px;
  margin: 0 0 6px;
  color: var(--log-wb-muted);
}

.log-wb__float {
  position: absolute;
  z-index: 4;
}

.log-wb__float--top {
  top: 12px;
  left: 12px;
  right: 12px;
  display: flex;
  justify-content: center;
  pointer-events: none;
  container-type: inline-size;
}

/* 多选模式：画布内缘一圈强调色细框，与单条编辑区分且不遮挡内容。 */
.log-wb__canvas.is-multi::after {
  content: '';
  position: absolute;
  inset: 0;
  z-index: 2;
  pointer-events: none;
  box-shadow: inset 0 0 0 2px color-mix(in srgb, var(--log-wb-accent) 55%, transparent);
}

.log-wb__multi-btn.is-on {
  color: var(--log-wb-accent);
  font-weight: 600;
  background: color-mix(in srgb, var(--log-wb-accent) 13%, var(--log-wb-chrome));
  box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--log-wb-accent) 40%, var(--log-wb-line));
}

.log-wb__multi-btn:disabled {
  opacity: 0.4;
  cursor: not-allowed;
}

.log-wb__float--top > * {
  pointer-events: auto;
}

.log-wb__legend {
  left: 12px;
  bottom: 14px;
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
  max-width: calc(100% - 220px);
  padding: 4px;
  border-radius: 10px;
  background: var(--log-wb-chrome);
  box-shadow: 0 2px 10px rgba(15, 23, 42, 0.14), 0 0 0 1px var(--log-wb-line);
}

.log-wb__legend-item {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  max-width: 220px;
  padding: 2px 8px;
  border: 0;
  border-radius: 7px;
  font-size: 12px;
  line-height: 20px;
  color: inherit;
  background: transparent;
  cursor: pointer;
}

.log-wb__legend-item:hover { background: color-mix(in srgb, var(--log-wb-accent) 8%, transparent); }
.log-wb__legend-item:focus-visible { outline: 2px solid var(--log-wb-accent); outline-offset: 1px; }
.log-wb__legend-item.is-on { background: color-mix(in srgb, var(--log-wb-accent) 14%, transparent); font-weight: 600; }
.log-wb__legend-item.is-dim { opacity: 0.55; }
.log-wb__legend-dot { flex: 0 0 auto; width: 9px; height: 9px; border-radius: 50%; }
.log-wb__legend-label { overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
.log-wb__legend-count { font-variant-numeric: tabular-nums; color: var(--log-wb-muted); }

.log-wb__sr-only {
  position: absolute;
  width: 1px;
  height: 1px;
  overflow: hidden;
  clip: rect(0 0 0 0);
  white-space: nowrap;
}

.log-wb__float--studio {
  left: 50%;
  bottom: 14px;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 6px;
  max-width: calc(100% - 200px);
  transform: translateX(-50%);
}

.log-wb__studio-badge {
  padding: 3px 10px;
  border-radius: 999px;
  font-size: 12px;
  text-align: center;
  color: var(--log-wb-accent);
  background: var(--log-wb-chrome);
  box-shadow: 0 2px 10px rgba(15, 23, 42, 0.16), 0 0 0 1px color-mix(in srgb, var(--log-wb-accent) 40%, transparent);
}

/* ---- Style Studio ---- */
.log-wb__studio {
  flex: 0 0 auto;
  width: clamp(520px, 60%, 1120px);
  border-left: 1px solid var(--log-wb-line);
}

.is-narrow .log-wb__studio {
  position: absolute;
  inset: 0;
  z-index: 7;
  width: auto;
  border-left: 0;
}

.is-narrow .log-wb__float--studio {
  max-width: calc(100% - 28px);
  bottom: 60px;
}

.log-wb__float--zoom {
  right: 14px;
  bottom: 14px;
  display: flex;
  align-items: center;
  gap: 2px;
  padding: 3px;
  border-radius: 10px;
  background: var(--log-wb-chrome);
  box-shadow: 0 2px 10px rgba(15, 23, 42, 0.16), 0 0 0 1px var(--log-wb-line-soft);
}

.log-wb__editing {
  right: 14px;
  bottom: 62px;
  max-width: min(320px, calc(100% - 28px));
  padding: 6px;
  border: 1px solid var(--log-wb-line-soft);
  border-radius: 12px;
  background: var(--log-wb-chrome);
  box-shadow: 0 4px 18px rgba(15, 23, 42, 0.16);
}

.log-wb__editing-person {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  width: 100%;
  padding: 7px 10px;
  border: 0;
  border-radius: 7px;
  background: transparent;
  color: var(--sc-text-primary, #222);
  font: inherit;
  font-size: 13px;
  text-align: left;
  overflow-wrap: anywhere;
  cursor: pointer;
}

.log-wb__editing-person > i {
  flex: 0 0 7px;
  height: 7px;
  margin-top: 6px;
  border-radius: 50%;
}

.log-wb__editing-person:hover,
.log-wb__editing-person:focus-visible {
  background: var(--log-wb-hover);
  outline: 2px solid var(--log-wb-accent);
  outline-offset: -2px;
}

.log-wb__editing-location {
  display: block;
  color: var(--log-wb-muted);
  font-size: 12px;
}

.log-wb__zoom-select {
  width: 72px;
}

.log-wb-pop-enter-active,
.log-wb-pop-leave-active {
  transition: opacity 0.14s ease, transform 0.14s ease;
}

.log-wb-pop-enter-from,
.log-wb-pop-leave-to {
  opacity: 0;
  transform: translateY(-6px);
}

/* ---- Inspector ---- */
.log-wb__inspector {
  position: relative;
  flex: none;
  display: flex;
  min-height: 0;
  background: var(--log-wb-chrome);
  border-left: 1px solid var(--log-wb-line);
}

.log-wb__dock {
  position: relative;
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  border-right: 1px solid var(--log-wb-line-soft);
}

.log-wb__resizer {
  position: absolute;
  left: -4px;
  top: 0;
  bottom: 0;
  width: 8px;
  cursor: col-resize;
  z-index: 2;
}

.log-wb__resizer::after {
  content: '';
  position: absolute;
  left: 3px;
  top: 0;
  bottom: 0;
  width: 2px;
  background: transparent;
  transition: background-color 0.12s ease;
}

.log-wb__resizer:hover::after,
.log-wb__resizer:focus-visible::after {
  background: var(--log-wb-accent);
}

.log-wb__resizer:focus-visible {
  outline: none;
}

.log-wb__dock-head {
  flex: none;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 10px 10px 10px 16px;
  border-bottom: 1px solid var(--log-wb-line-soft);
}

.log-wb__dock-title {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.log-wb__dock-title strong {
  font-size: 14px;
}

.log-wb__dock-title span {
  font-size: 12px;
  color: var(--log-wb-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.log-wb__dock-body {
  flex: 1;
  min-height: 0;
  overflow: auto;
  padding: 4px 16px 8px;
  scrollbar-gutter: stable;
}

.log-wb__rail {
  flex: none;
  display: flex;
  flex-direction: column;
  gap: 2px;
  width: 60px;
  padding: 8px 6px;
}

.log-wb__rail-btn {
  position: relative;
  flex-direction: column;
  gap: 3px;
  height: 52px;
  border-radius: 9px;
  font-size: 11px;
  color: var(--log-wb-muted);
}

.log-wb__rail-btn:hover {
  background: var(--log-wb-hover);
  color: var(--sc-text-primary, #222);
}

.log-wb__rail-btn.is-on {
  color: var(--log-wb-accent);
  font-weight: 600;
  background: color-mix(in srgb, var(--log-wb-accent) 12%, transparent);
}

.log-wb__rail-btn:last-child {
  margin-top: auto;
}

.log-wb__rail-dot {
  position: absolute;
  top: 8px;
  right: 12px;
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: #d99a1e;
  box-shadow: 0 0 0 2px var(--log-wb-chrome);
}

.log-wb__icon-btn:focus-visible,
.log-wb__text-btn:focus-visible,
.log-wb__link-btn:focus-visible,
.log-wb__chip:focus-visible,
.log-wb__seg > button:focus-visible,
.log-wb__rail-btn:focus-visible {
  outline: 2px solid var(--log-wb-accent);
  outline-offset: -2px;
}

.log-wb__scrim {
  position: absolute;
  inset: 0;
  z-index: 5;
  background: rgba(15, 23, 42, 0.28);
}

/* ---- 状态栏 ---- */
.log-wb__status {
  display: flex;
  align-items: center;
  gap: 4px;
  min-height: 28px;
  padding: 0 10px;
  font-size: 12px;
  border-top: 1px solid var(--log-wb-line);
  background: var(--log-wb-chrome);
  color: var(--log-wb-muted);
  overflow-x: auto;
  white-space: nowrap;
  scrollbar-width: none;
}

.log-wb__stat {
  padding: 0 6px;
}

.log-wb__stat + .log-wb__stat {
  border-left: 1px solid var(--log-wb-line-soft);
}

.log-wb__stat.is-strong {
  color: var(--sc-text-primary, #222);
  font-weight: 600;
}

.log-wb__stat.is-busy {
  color: var(--log-wb-accent);
}

.log-wb__stat.is-error {
  color: #d03050;
}

.log-wb__link-btn {
  height: 20px;
  padding: 0 6px;
  border-radius: 5px;
  color: var(--log-wb-accent);
}

.log-wb__link-btn:hover {
  background: color-mix(in srgb, var(--log-wb-accent) 12%, transparent);
}

.log-wb__chip {
  height: 20px;
  padding: 0 7px;
  border-radius: 999px;
  gap: 4px;
}

.log-wb__chip.is-warn {
  color: #a86a00;
  background: rgba(217, 154, 30, 0.14);
}

.log-wb__chip.is-warn:hover {
  background: rgba(217, 154, 30, 0.24);
}

.log-wb__spacer {
  flex: 1;
}

/* ---- 窄屏 ---- */
.is-narrow .log-wb__bar {
  flex-wrap: wrap;
  row-gap: 6px;
  padding: 6px 8px;
}

.is-narrow .log-wb__group--doc {
  flex: 1 1 100%;
  min-width: 0;
  order: 1;
}

.is-narrow .log-wb__group--actions {
  flex: 1 1 auto;
  min-width: 0;
  order: 2;
}

.is-narrow .log-wb__group--view {
  order: 3;
  flex: 1 1 100%;
  overflow-x: auto;
  scrollbar-width: none;
}

.is-narrow .log-wb__text-btn > span,
.is-narrow .log-wb__badge,
.is-narrow .log-wb__crumb {
  display: none;
}

@media (max-width: 520px) {
  .is-narrow .log-wb__group--actions {
    flex-wrap: wrap;
  }

  .log-wb__group--actions > .log-wb__find {
    flex-basis: 100%;
    max-width: none;
  }
}

.is-narrow .log-wb__inspector {
  position: absolute;
  top: 0;
  right: 0;
  bottom: 0;
  z-index: 6;
  flex-direction: column;
  width: min(420px, 100%);
  border-left: 0;
  box-shadow: -8px 0 28px rgba(15, 23, 42, 0.22);
}

.is-narrow .log-wb__inspector.is-collapsed {
  display: none;
}

.is-narrow .log-wb__dock {
  flex: 1;
  border-right: 0;
}

.is-narrow .log-wb__rail {
  order: -1;
  flex-direction: row;
  width: auto;
  padding: 6px 8px;
  border-bottom: 1px solid var(--log-wb-line-soft);
  overflow-x: auto;
}

.is-narrow .log-wb__rail-btn {
  flex: 1 0 56px;
  height: 46px;
}

.is-narrow .log-wb__rail-btn:last-child {
  margin-top: 0;
}

.is-narrow .log-wb__dock-body {
  padding: 4px 14px 8px;
}

@media (prefers-reduced-motion: reduce) {
  .log-wb * {
    transition: none !important;
    animation: none !important;
  }
}
</style>
