<script setup lang="tsx">
import { normalizeAvatarTextStyle } from '@/utils/channelIdentityAvatar';
import MessageSpeechButton from '@/features/tts/MessageSpeechButton.vue'
import { speechPlayer } from '@/features/tts/player'
import dayjs from 'dayjs';
import Element from '@satorijs/element'
import { onMounted, onUpdated, ref, h, Fragment, computed, watch, onBeforeUnmount, nextTick, defineAsyncComponent, withDirectives } from 'vue';
import type { PropType } from 'vue';
import { urlBase } from '@/stores/_config';
import DOMPurify from 'dompurify';
import { useUserStore } from '@/stores/user';
import { useChatStore } from '@/stores/chat';
import { useStickyNoteStore, type StickyNote, type StickyNoteType, type StickyNoteEmbedLayoutState } from '@/stores/stickyNote';
import { useIFormStore } from '@/stores/iform';
import { useUtilsStore } from '@/stores/utils';
import { Howl, Howler } from 'howler';
import { useMessage } from 'naive-ui';
import UserAvatarDecoration from '@/components/user-avatar-decoration.vue'
import { ArrowBackUp, Lock, Edit, Check, X } from '@vicons/tabler';
import { useI18n } from 'vue-i18n';
import { isTipTapJson, tiptapJsonToHtml, tiptapJsonToPlainText } from '@/utils/tiptap-render';
import { hasPerformanceContent } from '@/utils/tiptap-performance-parser';
import { renderQuickFormatHtmlFromEscaped, restoreQuickFormatTextFromHtml } from '@/utils/plainQuickFormat';
import { isBotCommandLikeContent, renderBotCommandTextAsHtml } from '@/utils/botCommand';
import { contentEscape, contentUnescape } from '@/utils/tools';
import { normalizeAttachmentId, resolveAttachmentUrl } from '@/composables/useAttachmentResolver';
import { preloadPlatformFontsFromDom } from '@/services/font/platformFontRegistry';
import { onLongPress } from '@vueuse/core';
import Viewer from 'viewerjs';
import 'viewerjs/dist/viewer.css';
import { useWorldGlossaryStore } from '@/stores/worldGlossary'
import { useDisplayStore, type BotBadgeStyle, type TimestampFormat } from '@/stores/display'
import { useChannelImageLayoutStore } from '@/stores/channelImageLayout';
import { clearExistingHighlights, refreshWorldKeywordHighlights } from '@/utils/worldKeywordHighlighter'
import { getEffectiveShortcutRules } from '@/features/shortcut-command/ruleCache'
import { refreshShortcutMessageActions } from '@/features/shortcut-command/messageActionEnhancer'
import { createKeywordTooltip } from '@/utils/keywordTooltip'
import type { KeywordTooltipSessionState } from '@/utils/worldKeywordTooltipCandidates'
import { formatWorldKeywordSourceLabel } from '@/utils/worldKeywordSourceLabel'
import { resolveWorldKeywordTooltipInteractionPolicy } from '@/utils/worldKeywordTooltipInteraction'
import { resolveMessageLinkInfo, renderMessageLinkHtml } from '@/utils/messageLinkRenderer'
import { MESSAGE_LINK_REGEX, TITLED_MESSAGE_LINK_REGEX, parseChatLink } from '@/utils/messageLink'
import type { SChannel } from '@/types'
import { parseSingleIFormEmbedLinkText, updateIFormEmbedLinkSize } from '@/utils/iformEmbedLink'
import { parseSingleStickyNoteEmbedLinkText, type StickyNoteEmbedLinkParams } from '@/utils/stickyNoteEmbedLink'
import { parseSingleWorldClueEmbedLinkText, type ParsedSingleWorldClueEmbedLink } from '@/utils/worldClueEmbedLink'
import { normalizeStickyNoteHexColor } from '@/utils/stickyNoteColor'
import { parseSingleBattleReportEmbedLinkText } from '@/utils/battleReportEmbedLink'
import { copyTextWithFallback } from '@/utils/clipboard'
import { chatEvent } from '@/stores/chat'
import { navigateToMessageTarget } from '@/utils/messageJump'
import { useChannelDiscussionStore } from '@/features/channel-discussion/store'
import { normalizeAvatarDecorations } from '@/utils/avatarDecorations'
import ChatSkinLayers from '@/features/chat-skin/ChatSkinLayers.vue'
import { buildChatSkinRenderWithAssets } from '@/features/chat-skin/chatSkinRuntime'
import { resolvePreviewChatSkin } from '@/features/chat-skin/chatSkinSchema'
import { vTextEffects } from '@/features/text-effect-template'
import {
  SMART_LINK_DATA_ATTR,
  SMART_LINK_IMAGE_ROLE_ATTR,
  SMART_LINK_TEXT_IMAGE_ROLE,
  normalizeSmartLinkAttrs,
  type SmartLinkTextType,
  type SmartLinkUrlType,
} from '@/utils/tiptapSmartLink'
import { shouldRenderWhisperLabel } from '../messageMerge'
import IdentityMetaInlineRow from './IdentityMetaInlineRow.vue'
import MessageReactions from './MessageReactions.vue'
import DiscussionChip from '@/features/channel-discussion/DiscussionChip.vue'
import TwinLayerMessage from '@/components/chat/TwinLayerMessage.vue'
import IFormEmbedFrame from '@/components/iform/IFormEmbedFrame.vue'
import BattleReportEmbedCard from './BattleReportEmbedCard.vue'
import ClueMessageEmbedCard from './clue-box/ClueMessageEmbedCard.vue'
import type { ChannelIForm } from '@/types/iform';
import {
  resolveIdentityMetaHostBackground,
  resolveIdentityMetaOutlineStyle,
  resolveIdentityMetaStyle,
} from '@/utils/identityMetaContrast'
import { shouldAutoplayPerformanceMessage } from '@/components/chat/performanceAutoplay';
import { useMessageSwipeReply } from '../composables/useMessageSwipeReply';

type EditingPreviewInfo = {
  userId: string;
  displayName: string;
  color?: string;
  avatar?: string;
  avatarDecorations?: import('@/types').AvatarDecoration[] | null;
  /** 预览应展示的聊天装扮；undefined 表示沿用消息自身快照。 */
  chatSkin?: Record<string, any> | null;
  content: string;
  indicatorOnly: boolean;
  isSelf: boolean;
  isTemporary?: boolean;
  avatarTextStyle?: '' | 'a' | 'b' | 'c';
  summary: string;
  previewHtml: string;
  tone: 'ic' | 'ooc';
};

type InlineImageEditPayload = {
  attachmentId: string;
  messageId: string;
  src?: string;
};

const user = useUserStore();
const chat = useChatStore();
const stickyNoteStore = useStickyNoteStore();
const iFormStore = useIFormStore();
const utils = useUtilsStore();
const { t } = useI18n();
const messageLinkChannelInfoCache = ref<Record<string, SChannel>>({});

const shouldDisableInlineCodeForBotCommand = (content: string) => (
  isBotCommandLikeContent(content, chat.curChannel?.botCommandPrefixes)
);
const worldGlossary = useWorldGlossaryStore();
const displayStore = useDisplayStore();
const channelImageLayout = useChannelImageLayoutStore();

const isMobileUa = typeof navigator !== 'undefined'
  ? /Android|webOS|iPhone|iPad|iPod|BlackBerry|IEMobile|Opera Mini/i.test(navigator.userAgent)
  : false;

function timeFormat2(time?: string) {
  if (!time) return '未知';
  // console.log('???', time, typeof time)
  return dayjs(time).format('YYYY-MM-DD HH:mm:ss');
}

const timestampFormatPatterns: Record<Exclude<TimestampFormat, 'relative'>, string> = {
  time: 'HH:mm',
  datetime: 'YYYY-MM-DD HH:mm',
  datetimeSeconds: 'YYYY-MM-DD HH:mm:ss',
};

const formatTimestampByPreference = (time?: string, format: TimestampFormat = 'datetimeSeconds') => {
  if (!time) return '未知';
  if (format === 'relative') {
    return dayjs(time).fromNow();
  }
  const pattern = timestampFormatPatterns[format] || timestampFormatPatterns.datetimeSeconds;
  return dayjs(time).format(pattern);
};

const TIMESTAMP_HOVER_DELAY = 2000;

let hasImage = ref(false);
const messageContentRef = ref<HTMLElement | null>(null);
const botBadgeRef = ref<HTMLElement | null>(null);
const botBadgeHostBackgroundColor = ref('');
let stopMessageLongPress: (() => void) | null = null;

type InlineImageViewerInstance = Viewer & {
  images?: HTMLImageElement[];
  index?: number;
};

let inlineImageViewer: InlineImageViewerInstance | null = null;
let detachedSmartLinkViewer: Viewer | null = null;

const IMAGE_LAYOUT_MIN_SIZE = 48;
const IMAGE_LAYOUT_MAX_SIZE = 4096;

const imageResizeMode = ref(false);
const imageResizeSelectedAttachmentId = ref('');
const imageResizeDraftLayouts = ref<Record<string, { width: number; height: number }>>({});
const imageResizeFreeScaling = ref(false);
let imageResizePointerState: {
  pointerId: number;
  pointerType: string;
  moveThreshold: number;
  movementScale: number;
  attachmentId: string;
  startX: number;
  startY: number;
  startWidth: number;
  startHeight: number;
  aspectRatio: number;
  moved: boolean;
} | null = null;

const diceChipHtmlPattern = /<span[^>]*class="[^"]*dice-chip[^"]*"/i;
const BOT_STATE_WIDGET_PREFIX = '[[STATE_WIDGET]]';
const BOT_USER_ID_PREFIX = 'BOT:';

const MESSAGE_IFORM_MIN_WIDTH = 120;
const MESSAGE_IFORM_MIN_HEIGHT = 72;
const MESSAGE_IFORM_RESIZE_SYNC_DEBOUNCE = 480;

const isCoarsePointer = () => {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') {
    return false;
  }
  return window.matchMedia('(hover: none), (pointer: coarse)').matches;
};
const StickyNoteCounterEmbed = defineAsyncComponent(() => import('./sticky-notes/StickyNoteCounter.vue'));
const StickyNoteListEmbed = defineAsyncComponent(() => import('./sticky-notes/StickyNoteList.vue'));
const StickyNoteSliderEmbed = defineAsyncComponent(() => import('./sticky-notes/StickyNoteSlider.vue'));
const StickyNoteTimerEmbed = defineAsyncComponent(() => import('./sticky-notes/StickyNoteTimer.vue'));
const StickyNoteClockEmbed = defineAsyncComponent(() => import('./sticky-notes/StickyNoteClock.vue'));
const StickyNoteRoundCounterEmbed = defineAsyncComponent(() => import('./sticky-notes/StickyNoteRoundCounter.vue'));

const resolveStickyNoteAccent = (color: string): string => {
  const colorMap: Record<string, string> = {
    yellow: '#ffc107',
    pink: '#e91e63',
    green: '#4caf50',
    blue: '#2196f3',
    purple: '#9c27b0',
    orange: '#ff9800',
  };
  const presetColor = colorMap[color];
  if (presetColor) return presetColor;
  const customColor = normalizeStickyNoteHexColor(color);
  return customColor
    ? `color-mix(in srgb, ${customColor} 50%, var(--chat-text-primary, currentColor))`
    : '#64748b';
};

const resolveStickyNoteContentText = (note: any): string => {
  const contentText = String(note?.contentText || '').trim();
  if (contentText) {
    return contentText;
  }
  const rawContent = String(note?.content || '').trim();
  if (!rawContent) {
    return '';
  }
  if (isTipTapJson(rawContent)) {
    try {
      return tiptapJsonToPlainText(rawContent).trim();
    } catch {
      return rawContent;
    }
  }
  return rawContent;
};

const renderLegacyStickyNoteEmbedHtml = (content: string): string => {
  const imgPlaceholders: string[] = [];
  let processed = content.replace(/<img\s+[^>]*src=(['"]?)([^'">\s]+)\1[^>]*>/gi, (match, _quote, src) => {
    const resolvedSrc = resolveAttachmentUrl(src || '');
    imgPlaceholders.push(match.replace(src, resolvedSrc));
    return `__STICKY_NOTE_IMG_PLACEHOLDER_${imgPlaceholders.length - 1}__`;
  });

  processed = processed
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/\n/g, '<br>');

  imgPlaceholders.forEach((img, index) => {
    processed = processed.replace(`__STICKY_NOTE_IMG_PLACEHOLDER_${index}__`, img);
  });

  return processed;
};

const resolveStickyNoteEmbedHtml = (note: StickyNote | null | undefined): string => {
  const rawContent = String(note?.content || '');
  if (!rawContent.trim()) {
    return '';
  }

  if (isTipTapJson(rawContent)) {
    return tiptapJsonToHtml(rawContent, {
      baseUrl: urlBase,
      imageClass: 'message-sticky-note-embed__image',
      linkClass: 'message-sticky-note-embed__link',
      attachmentResolver: resolveAttachmentUrl,
    });
  }

  return renderLegacyStickyNoteEmbedHtml(rawContent);
};

const resolveStickyNoteEmbedComponent = (type: StickyNoteType) => {
  switch (type) {
    case 'counter':
      return StickyNoteCounterEmbed;
    case 'list':
      return StickyNoteListEmbed;
    case 'slider':
      return StickyNoteSliderEmbed;
    case 'timer':
      return StickyNoteTimerEmbed;
    case 'clock':
      return StickyNoteClockEmbed;
    case 'roundCounter':
      return StickyNoteRoundCounterEmbed;
    default:
      return null;
  }
};

const STICKY_NOTE_EMBED_RESIZE_MIN_WIDTH = 150;
const STICKY_NOTE_EMBED_RESIZE_MIN_HEIGHT = 60;
const STICKY_NOTE_EMBED_RESIZE_MAX_WIDTH = 760;
const STICKY_NOTE_EMBED_RESIZE_MAX_HEIGHT = 680;

const clampStickyNoteEmbedSize = (value: number, min: number, max: number): number => {
  if (!Number.isFinite(value)) {
    return min;
  }
  return Math.max(min, Math.min(max, Math.round(value)));
};

const handleStickyNoteEmbedResizePersist = (noteId: string, event: Event) => {
  const target = event.currentTarget as HTMLElement | null;
  if (!target) {
    return;
  }
  const width = clampStickyNoteEmbedSize(target.clientWidth, STICKY_NOTE_EMBED_RESIZE_MIN_WIDTH, STICKY_NOTE_EMBED_RESIZE_MAX_WIDTH);
  const height = clampStickyNoteEmbedSize(target.clientHeight, STICKY_NOTE_EMBED_RESIZE_MIN_HEIGHT, STICKY_NOTE_EMBED_RESIZE_MAX_HEIGHT);
  const current = stickyNoteStore.getEmbedLayoutState(noteId);
  if (current.width === width && current.height === height) {
    return;
  }
  const patch: StickyNoteEmbedLayoutState = { width, height };
  void stickyNoteStore.updateEmbedLayoutState(noteId, patch);
};

const resolveSingleIFormLinkFromContent = (content: string) => {
  const context = { worldId: chat.currentWorldId || '', channelId: chat.curChannel?.id || '' };
  let singleIFormLink = parseSingleIFormEmbedLinkText(content, context);
  if (!singleIFormLink && isTipTapJson(content)) {
    const plainText = tiptapJsonToPlainText(content);
    singleIFormLink = parseSingleIFormEmbedLinkText(plainText, context);
  }
  return singleIFormLink;
};

const resolveMatchedIFormFromLink = (singleIFormLink: ReturnType<typeof resolveSingleIFormLinkFromContent>) => {
  if (!singleIFormLink) {
    return undefined;
  }
  const directMatch = singleIFormLink.channelId
    ? (iFormStore.formsByChannel[singleIFormLink.channelId] || [])
      .find((item) => item.id === singleIFormLink.formId)
    : undefined;
  if (directMatch) {
    return directMatch;
  }
  const currentChannelId = String(chat.curChannel?.id || '').trim();
  if (!currentChannelId) {
    return undefined;
  }
  return (iFormStore.formsByChannel[currentChannelId] || []).find((item) => (
    item.id === singleIFormLink.formId
    && ((item.sourceChannelId || item.channelId) === singleIFormLink.channelId
      || (item.app?.scope === 'world'
        && item.app.worldId === singleIFormLink.worldId
        && chat.currentWorldId === singleIFormLink.worldId))
  ));
};

const resolveSingleStickyNoteLinkFromContent = (content: string) => {
  let singleStickyNoteLink = parseSingleStickyNoteEmbedLinkText(content);
  if (!singleStickyNoteLink && isTipTapJson(content)) {
    const plainText = tiptapJsonToPlainText(content);
    singleStickyNoteLink = parseSingleStickyNoteEmbedLinkText(plainText);
  }
  return singleStickyNoteLink;
};

const resolveSingleWorldClueLinkFromContent = (content: string) => {
  let link = parseSingleWorldClueEmbedLinkText(content);
  if (!link && isTipTapJson(content)) link = parseSingleWorldClueEmbedLinkText(tiptapJsonToPlainText(content));
  return link;
};

const resolveWorldClueLinksFromContent = (content: string): ParsedSingleWorldClueEmbedLink[] => {
  const source = (isTipTapJson(content) ? tiptapJsonToPlainText(content) : content)
    .replace(/\u00a0/g, ' ')
    .trim();
  if (!source) return [];

  MESSAGE_LINK_REGEX.lastIndex = 0;
  const links: ParsedSingleWorldClueEmbedLink[] = [];
  let cursor = 0;
  let match: RegExpExecArray | null;
  while ((match = MESSAGE_LINK_REGEX.exec(source)) !== null) {
    if (source.slice(cursor, match.index).trim()) return [];
    const link = parseSingleWorldClueEmbedLinkText(match[0] || '');
    if (!link) return [];
    links.push(link);
    cursor = match.index + match[0].length;
  }
  if (!links.length || source.slice(cursor).trim()) return [];
  return links;
};

const resolveSingleBattleReportLinkFromContent = (content: string) => {
  let singleBattleReportLink = parseSingleBattleReportEmbedLinkText(content);
  if (!singleBattleReportLink && isTipTapJson(content)) {
    const plainText = tiptapJsonToPlainText(content);
    singleBattleReportLink = parseSingleBattleReportEmbedLinkText(plainText);
  }
  return singleBattleReportLink;
};

const isBotMessageItem = (item: any): boolean => {
  if (!item) {
    return false;
  }
  if (item?.user?.is_bot) {
    return true;
  }
  const candidateIds = [item?.user?.id, item?.user_id, item?.userId];
  return candidateIds.some((id) => String(id || '').startsWith(BOT_USER_ID_PREFIX));
};

const resolveStateWidgetTextPolicy = (
  item: any,
  rawContent: unknown,
): { content: string; allowParsing: boolean } => {
  const content = String(rawContent || '');
  if (!isBotMessageItem(item)) {
    return { content, allowParsing: true };
  }

  const trimmedStart = content.trimStart();
  if (!trimmedStart.startsWith(BOT_STATE_WIDGET_PREFIX)) {
    return { content, allowParsing: false };
  }

  const leadingWhitespaceLength = content.length - trimmedStart.length;
  const stripped = trimmedStart.slice(BOT_STATE_WIDGET_PREFIX.length).replace(/^\s*/, '');
  return {
    content: `${content.slice(0, leadingWhitespaceLength)}${stripped}`,
    allowParsing: true,
  };
};

const parseContent = (payload: any, overrideContent?: string) => {
  const content = overrideContent ?? payload?.content ?? '';

  const singleBattleReportLink = resolveSingleBattleReportLinkFromContent(content);
  if (singleBattleReportLink) {
    return h(BattleReportEmbedCard, {
      reportId: singleBattleReportLink.reportId,
      rawLink: singleBattleReportLink.rawLink,
    });
  }

  const singleStickyNoteLink = resolveSingleStickyNoteLinkFromContent(content);

  const worldClueLinks = resolveWorldClueLinksFromContent(content);
  if (
    worldClueLinks.length > 1
    && worldClueLinks.every((link) => link.worldId === String(chat.currentWorldId || ''))
  ) {
    return h(
      Fragment,
      null,
      worldClueLinks.map((link) => h(ClueMessageEmbedCard, {
        worldId: link.worldId,
        clueId: link.clueId,
        rawLink: link.rawLink,
      })),
    );
  }

  const singleWorldClueLink = resolveSingleWorldClueLinkFromContent(content);
  if (singleWorldClueLink && singleWorldClueLink.worldId === String(chat.currentWorldId || '')) {
    return h(ClueMessageEmbedCard, {
      worldId: singleWorldClueLink.worldId,
      clueId: singleWorldClueLink.clueId,
      rawLink: singleWorldClueLink.rawLink,
    });
  }

  if (singleStickyNoteLink) {
    const isCurrentChannel = chat.curChannel?.id === singleStickyNoteLink.channelId;
    if (isCurrentChannel) {
      const liveNote = stickyNoteStore.notes[singleStickyNoteLink.noteId];
      const noteType = (liveNote?.noteType || 'text') as StickyNoteType;
      const embedComponent = resolveStickyNoteEmbedComponent(noteType);
      const isInteractiveType = Boolean(embedComponent && liveNote);
      const title = String(liveNote?.title || '').trim() || '未命名便签';
      const fullText = resolveStickyNoteContentText(liveNote);
      const richContentHtml = liveNote ? resolveStickyNoteEmbedHtml(liveNote) : '';
      const sanitizedRichContentHtml = richContentHtml ? String(DOMPurify.sanitize(richContentHtml)) : '';
      const accentColor = resolveStickyNoteAccent(liveNote?.color || 'blue');
      const previewTitle = fullText || '点击打开便签';
      const noteId = singleStickyNoteLink.noteId;
      const embedState = stickyNoteStore.getEmbedLayoutState(noteId);
      const isCollapsed = embedState.collapsed === true;
      const widgetWidth = Number.isFinite(embedState.width)
        ? clampStickyNoteEmbedSize(embedState.width as number, STICKY_NOTE_EMBED_RESIZE_MIN_WIDTH, STICKY_NOTE_EMBED_RESIZE_MAX_WIDTH)
        : undefined;
      const widgetHeight = Number.isFinite(embedState.height)
        ? clampStickyNoteEmbedSize(embedState.height as number, STICKY_NOTE_EMBED_RESIZE_MIN_HEIGHT, STICKY_NOTE_EMBED_RESIZE_MAX_HEIGHT)
        : undefined;
      const widgetAspectRatio = widgetWidth && widgetHeight
        ? `${widgetWidth} / ${widgetHeight}`
        : undefined;
      const openStickyNote = (event?: MouseEvent | KeyboardEvent) => {
        event?.preventDefault();
        event?.stopPropagation();
        void handleStickyNoteEmbedClick(singleStickyNoteLink);
      };
      return h(
        'details',
        {
          class: ['message-sticky-note-embed', isInteractiveType ? 'message-sticky-note-embed--interactive' : ''],
          open: !isCollapsed,
          title: previewTitle,
          'data-sticky-note-link': singleStickyNoteLink.rawLink,
          style: {
            '--sticky-note-accent': accentColor,
          } as Record<string, string>,
          onToggle: (event: Event) => {
            const target = event.currentTarget as HTMLDetailsElement | null;
            const collapsed = !(target?.open ?? true);
            const patch: StickyNoteEmbedLayoutState = { collapsed };
            void stickyNoteStore.updateEmbedLayoutState(noteId, patch);
          },
          onClick: (event: MouseEvent) => {
            event.stopPropagation();
          },
        },
        [
          h('summary', { class: 'message-sticky-note-embed__summary-row' }, [
            h('span', { class: 'message-sticky-note-embed__fold-icon' }, '▾'),
            h('span', { class: 'message-sticky-note-embed__body' }, [
              isInteractiveType
                ? h(
                  'button',
                  {
                    type: 'button',
                    class: 'message-sticky-note-embed__title-btn',
                    onClick: openStickyNote,
                  },
                  title,
                )
                : h('span', { class: 'message-sticky-note-embed__title' }, title),
            ]),
            h('span', { class: 'message-sticky-note-embed__side' }, [
              h(
                'button',
                {
                  type: 'button',
                  class: 'message-sticky-note-embed__copy-btn',
                  title: '打开便签',
                  onClick: openStickyNote,
                },
                '↗',
              ),
              h(
                'button',
                {
                  type: 'button',
                  class: 'message-sticky-note-embed__copy-btn',
                  title: '复制便签链接',
                  onClick: (event: MouseEvent) => {
                    event.preventDefault();
                    event.stopPropagation();
                    void copyStickyNoteEmbedLinkFromCard(singleStickyNoteLink.rawLink);
                  },
                },
                '⧉',
              ),
            ]),
          ]),
          h('div', { class: 'message-sticky-note-embed__panel' }, [
            h(
              'div',
              {
                class: 'message-sticky-note-embed__widget',
                style: {
                  '--sticky-note-embed-width': widgetWidth ? `${widgetWidth}px` : undefined,
                  '--sticky-note-embed-height': widgetHeight ? `${widgetHeight}px` : undefined,
                  '--sticky-note-embed-aspect-ratio': widgetAspectRatio,
                } as Record<string, string | undefined>,
                onClick: (event: MouseEvent) => event.stopPropagation(),
                onPointerdown: (event: PointerEvent) => event.stopPropagation(),
                onMouseup: (event: MouseEvent) => handleStickyNoteEmbedResizePersist(noteId, event),
                onPointerup: (event: PointerEvent) => handleStickyNoteEmbedResizePersist(noteId, event),
              },
              [
                isInteractiveType && liveNote && embedComponent
                  ? h(embedComponent, { note: liveNote as StickyNote, isEditing: false })
                  : sanitizedRichContentHtml
                    ? withDirectives(h('div', {
                      class: 'message-sticky-note-embed__rich-content',
                      innerHTML: sanitizedRichContentHtml,
                    }), [[vTextEffects, sanitizedRichContentHtml]])
                    : h('span', { class: 'message-sticky-note-embed__content' }, fullText || '（空便签）'),
              ],
            ),
          ]),
        ],
      );
    }
  }

  const singleIFormLink = resolveSingleIFormLinkFromContent(content);
  if (singleIFormLink) {
    const matchedForm = resolveMatchedIFormFromLink(singleIFormLink);
    const width = Math.max(
      MESSAGE_IFORM_MIN_WIDTH,
      Math.round(singleIFormLink.width || matchedForm?.defaultWidth || 640),
    );
    const height = Math.max(
      MESSAGE_IFORM_MIN_HEIGHT,
      Math.round(singleIFormLink.height || matchedForm?.defaultHeight || 360),
    );
    const runtimeForm: ChannelIForm = {
      id: singleIFormLink.formId,
      channelId: matchedForm?.channelId || singleIFormLink.channelId,
      sourceChannelId: matchedForm?.sourceChannelId,
      name: matchedForm?.name || '消息嵌入窗',
      url: matchedForm?.url,
      embedCode: matchedForm?.embedCode,
      defaultWidth: width,
      defaultHeight: height,
      defaultCollapsed: false,
      defaultFloating: false,
      allowPopout: false,
      orderIndex: 0,
      worldShared: matchedForm?.worldShared,
      sharedRef: matchedForm?.sharedRef,
      sharedWorldId: matchedForm?.sharedWorldId,
      readonly: matchedForm?.readonly,
      mediaOptions: matchedForm?.mediaOptions,
      bridgePolicy: matchedForm?.bridgePolicy,
      app: matchedForm?.app,
    };
    return h(
      'div',
      {
        class: 'message-iform-embed',
        'data-iform-link': singleIFormLink.rawLink,
        'data-message-id': payload?.id || '',
        'data-iform-width': String(width),
        'data-iform-height': String(height),
        style: {
          '--message-iform-width': `${width}px`,
          '--message-iform-height': `${height}px`,
          '--message-iform-min-width': `${MESSAGE_IFORM_MIN_WIDTH}px`,
          '--message-iform-min-height': `${MESSAGE_IFORM_MIN_HEIGHT}px`,
        },
      },
      [
        h(
          'div',
          { class: 'message-iform-embed__scale' },
          [h(IFormEmbedFrame, {
            form: runtimeForm,
            enableChannelEmbed: true,
            channelId: chat.curChannel?.id || runtimeForm.channelId,
          })],
        ),
      ],
    );
  }

  // 检测是否为 TipTap JSON 格式
  if (isTipTapJson(content)) {
    try {
      if (shouldDisableInlineCodeForBotCommand(content)) {
        const sanitizedHtml = DOMPurify.sanitize(renderBotCommandTextAsHtml(content));
        hasImage.value = false;
        return <span v-html={sanitizedHtml}></span>;
      }
      if (hasPerformanceContent(JSON.parse(content))) {
        hasImage.value = content.includes('"type":"image"');
        return (
          <TwinLayerMessage
            content={content}
            autoplay={shouldAutoplayPerformance.value}
            baseUrl={urlBase}
            imageClass="inline-image"
            linkClass="text-blue-500"
            attachmentResolver={resolveAttachmentUrl}
          />
        );
      }
      const html = tiptapJsonToHtml(content, {
        baseUrl: urlBase,
        imageClass: 'inline-image',
        linkClass: 'text-blue-500',
        attachmentResolver: resolveAttachmentUrl,
      });
      const sanitizedHtml = DOMPurify.sanitize(html);
      hasImage.value = html.includes('<img');
      return <div class="message-rich-content" v-html={sanitizedHtml}></div>;
    } catch (error) {
      console.error('TipTap JSON 渲染失败:', error);
      // 降级处理：显示错误消息
      return <span class="text-red-500">内容格式错误</span>;
    }
  }

  // 使用原有的 Element.parse 逻辑
  const items = Element.parse(content);
  let textItems = []
  hasImage.value = false;

  for (const item of items) {
    switch (item.type) {
      case 'img':
        if (item.attrs.src) {
          const attachmentId = normalizeAttachmentId(item.attrs.src || '');
          if (attachmentId) {
            item.attrs['data-attachment-id'] = attachmentId;
          }
          item.attrs.src = resolveAttachmentUrl(item.attrs.src);
        }
        // 添加 lazy loading 优化性能
        item.attrs.loading = 'lazy';
        textItems.push(DOMPurify.sanitize(item.toString()));
        hasImage.value = true;
        break;
      case 'audio':
        let src = ''
        if (!item.attrs.src) break;

        src = item.attrs.src;
        src = resolveAttachmentUrl(item.attrs.src);

        let info = utils.sounds.get(src);

        if (!info) {
          const sound = new Howl({
            src: [src],
            html5: true
          });

          info = {
            sound,
            time: 0,
            playing: false
          }
          utils.sounds.set(src, info);
          utils.soundsTryInit()
        }

        const doPlay = () => {
          if (!info) return;
          if (info.playing) {
            info.sound.pause();
            info.playing = false;
          } else {
            info.sound.play();
            info.playing = true;
          }
        }

        textItems.push(<n-button rounded onClick={doPlay} type="primary">
          {info.playing ? `暂停 ${Math.floor(info.time)}/${Math.floor(info.sound.duration()) || '-'}` : '播放'}
        </n-button>)
        // textItems.push(DOMPurify.sanitize(item.toString()));
        // hasImage.value = true;
        break;
      case "at": {
        const atId = item.attrs.id;
        const atName = item.attrs.name || '';
        const isAll = atId === 'all';
        const isSelf = atId === user.info.id;
        let className = 'mention-capsule';
        if (isAll) {
          className += ' mention-capsule--all';
        } else if (isSelf) {
          className += ' mention-capsule--self';
        }
        // XSS 防护：使用 DOMPurify 转义名称
        const sanitizedName = DOMPurify.sanitize(atName, { ALLOWED_TAGS: [] });
        textItems.push(`<span class="${className}">@${sanitizedName}</span>`);
        break;
      }
      default: {
        const raw = item.toString();
        if (diceChipHtmlPattern.test(raw)) {
          textItems.push(raw);
        } else if (item.type === 'text') {
          const textContent = typeof item.attrs?.content === 'string' ? item.attrs.content : raw;
          const rendered = renderQuickFormatHtmlFromEscaped(contentEscape(String(textContent || '')), {
            disableAllFormatting: shouldDisableInlineCodeForBotCommand(content),
          });
          textItems.push(`<span style="white-space: pre-wrap">${rendered}</span>`);
        } else {
          textItems.push(`<span style="white-space: pre-wrap">${raw}</span>`);
        }
        break;
      }
    }
  }

  return <span>
    {textItems.map((item) => {
      if (typeof item === 'string') {
        return <span v-html={item}></span>
      } else {
        // vnode
        return item;
      }
    })}
  </span>
}


let messageIFormResizeObserver: ResizeObserver | null = null;
let messageIFormScaleObserver: ResizeObserver | null = null;
let messageIFormResizePersistTimer: ReturnType<typeof setTimeout> | null = null;
let messageIFormPersistInFlight = false;
let messageIFormQueuedSize: { width: number; height: number } | null = null;
let messageIFormLastSyncKey = '';
let messageIFormResizePointerActive = false;

const cleanupMessageIFormResizeSync = () => {
  if (messageIFormResizeObserver) {
    messageIFormResizeObserver.disconnect();
    messageIFormResizeObserver = null;
  }
  if (messageIFormScaleObserver) {
    messageIFormScaleObserver.disconnect();
    messageIFormScaleObserver = null;
  }
  if (messageIFormResizePersistTimer) {
    clearTimeout(messageIFormResizePersistTimer);
    messageIFormResizePersistTimer = null;
  }
  messageIFormQueuedSize = null;
  messageIFormResizePointerActive = false;
};

const resolveMessageUpdateOptions = () => {
  const tone = props.tone;
  if (tone === 'ic' || tone === 'ooc') {
    return { icMode: tone as 'ic' | 'ooc' };
  }
  return undefined;
};

const persistMessageIFormSize = async (width: number, height: number) => {
  const item = props.item as any;
  const messageId = item?.id;
  const channelId = item?.channel?.id || item?.channelId || chat.curChannel?.id;
  if (!messageId || !channelId) {
    return;
  }
  if (!canEdit.value) {
    return;
  }

  const singleIFormLink = resolveSingleIFormLinkFromContent(displayContent.value || '');
  if (!singleIFormLink) {
    return;
  }

  const nextWidth = Math.max(MESSAGE_IFORM_MIN_WIDTH, Math.round(width));
  const nextHeight = Math.max(MESSAGE_IFORM_MIN_HEIGHT, Math.round(height));
  const currentLinkWidth = singleIFormLink.width ? Math.max(MESSAGE_IFORM_MIN_WIDTH, Math.round(singleIFormLink.width)) : undefined;
  const currentLinkHeight = singleIFormLink.height ? Math.max(MESSAGE_IFORM_MIN_HEIGHT, Math.round(singleIFormLink.height)) : undefined;
  if (typeof currentLinkWidth === 'number' && typeof currentLinkHeight === 'number') {
    if (Math.abs(nextWidth - currentLinkWidth) < 2 && Math.abs(nextHeight - currentLinkHeight) < 2) {
      return;
    }
  }

  const nextLink = updateIFormEmbedLinkSize(singleIFormLink.rawLink, nextWidth, nextHeight, singleIFormLink);
  if (!nextLink || nextLink === singleIFormLink.rawLink) {
    return;
  }

  const syncKey = `${messageId}:${nextLink}`;
  if (syncKey === messageIFormLastSyncKey) {
    return;
  }

  if (messageIFormPersistInFlight) {
    messageIFormQueuedSize = { width: nextWidth, height: nextHeight };
    return;
  }

  messageIFormPersistInFlight = true;
  try {
    const options = resolveMessageUpdateOptions();
    await chat.messageUpdate(channelId, messageId, nextLink, options);
    messageIFormLastSyncKey = syncKey;
  } catch (error) {
    console.error('同步消息 iForm 尺寸失败', error);
  } finally {
    messageIFormPersistInFlight = false;
    if (messageIFormQueuedSize) {
      const queuedSize = messageIFormQueuedSize;
      messageIFormQueuedSize = null;
      if (queuedSize.width !== nextWidth || queuedSize.height !== nextHeight) {
        void persistMessageIFormSize(queuedSize.width, queuedSize.height);
      }
    }
  }
};

const schedulePersistMessageIFormSize = (width: number, height: number) => {
  if (messageIFormResizePersistTimer) {
    clearTimeout(messageIFormResizePersistTimer);
  }
  messageIFormResizePersistTimer = setTimeout(() => {
    void persistMessageIFormSize(width, height);
  }, MESSAGE_IFORM_RESIZE_SYNC_DEBOUNCE);
};

const resetMessageIFormSyncBaseline = () => {
  const item = props.item as any;
  const messageId = item?.id || '';
  const singleIFormLink = resolveSingleIFormLinkFromContent(displayContent.value || '');
  messageIFormLastSyncKey = messageId && singleIFormLink
    ? `${messageId}:${singleIFormLink.rawLink}`
    : '';
};

const syncMessageIFormMobileScale = (embedEl: HTMLElement) => {
  if (!isCoarsePointer()) {
    embedEl.style.removeProperty('--message-iform-scale');
    embedEl.style.removeProperty('--message-iform-scaled-height');
    return;
  }

  const originalWidth = Number.parseFloat(embedEl.dataset.iformWidth || '');
  const originalHeight = Number.parseFloat(embedEl.dataset.iformHeight || '');
  if (!Number.isFinite(originalWidth) || originalWidth <= 0 || !Number.isFinite(originalHeight) || originalHeight <= 0) {
    return;
  }

  const parentWidth = embedEl.parentElement?.clientWidth || embedEl.clientWidth || originalWidth;
  const availableWidth = Math.max(1, parentWidth);
  const scale = Math.min(1, availableWidth / originalWidth);
  embedEl.style.setProperty('--message-iform-scale', String(scale));
  embedEl.style.setProperty('--message-iform-scaled-height', `${Math.round(originalHeight * scale)}px`);
};

const setupMessageIFormResizeSync = () => {
  cleanupMessageIFormResizeSync();
  const host = messageContentRef.value;
  if (!host || typeof ResizeObserver === 'undefined') {
    return;
  }
  const embedEl = host.querySelector<HTMLElement>('.message-iform-embed');
  if (!embedEl) {
    return;
  }
  syncMessageIFormMobileScale(embedEl);
  if (isCoarsePointer()) {
    messageIFormScaleObserver = new ResizeObserver(() => {
      syncMessageIFormMobileScale(embedEl);
    });
    messageIFormScaleObserver.observe(embedEl.parentElement || embedEl);
    return;
  }
  messageIFormResizeObserver = new ResizeObserver((entries) => {
    if (!messageIFormResizePointerActive) {
      return;
    }
    const entry = entries[0];
    if (!entry) {
      return;
    }
    const nextWidth = Math.max(MESSAGE_IFORM_MIN_WIDTH, Math.round(entry.contentRect.width));
    const nextHeight = Math.max(MESSAGE_IFORM_MIN_HEIGHT, Math.round(entry.contentRect.height));
    schedulePersistMessageIFormSize(nextWidth, nextHeight);
  });
  messageIFormResizeObserver.observe(embedEl);
};


const handleMessageIFormPointerDown = (event: MouseEvent | PointerEvent) => {
  const target = event.target as HTMLElement | null;
  if (imageResizeMode.value) {
    const host = messageContentRef.value;
    const image = target?.closest<HTMLImageElement>('img');
    if (host && image && host.contains(image)) {
      if ('button' in event && typeof event.button === 'number' && event.button !== 0) {
        return;
      }
      const attachmentId = normalizeAttachmentId(image.dataset.attachmentId || image.getAttribute('data-attachment-id') || image.getAttribute('src') || '');
      if (attachmentId) {
        imageResizeSelectedAttachmentId.value = attachmentId;
        if ('pointerId' in event) {
          startImageResizePointer(event as PointerEvent, image, attachmentId);
        }
        if (event.cancelable) {
          event.preventDefault();
        }
        event.stopPropagation();
        return;
      }
    }
  }
  if (!canEdit.value) {
    return;
  }
  if (isCoarsePointer()) {
    return;
  }
  if (!target?.closest('.message-iform-embed')) {
    return;
  }
  messageIFormResizePointerActive = true;
};

const flushMessageIFormSizeFromDom = () => {
  if (isCoarsePointer()) {
    return;
  }
  const host = messageContentRef.value;
  if (!host) {
    return;
  }
  const embedEl = host.querySelector<HTMLElement>('.message-iform-embed');
  if (!embedEl) {
    return;
  }
  const nextWidth = Math.max(MESSAGE_IFORM_MIN_WIDTH, Math.round(embedEl.getBoundingClientRect().width));
  const nextHeight = Math.max(MESSAGE_IFORM_MIN_HEIGHT, Math.round(embedEl.getBoundingClientRect().height));
  schedulePersistMessageIFormSize(nextWidth, nextHeight);
};

const handleMessageIFormPointerUp = () => {
  handleImageResizePointerUp();
  if (!messageIFormResizePointerActive) {
    return;
  }
  flushMessageIFormSizeFromDom();
  messageIFormResizePointerActive = false;
};

const resetMessageIFormPointerState = () => {
  messageIFormResizePointerActive = false;
  clearImageResizePointerState();
};

const destroyImageViewer = () => {
  if (inlineImageViewer) {
    inlineImageViewer.destroy();
    inlineImageViewer = null;
  }
};

const getCurrentViewerImage = () => {
  if (!inlineImageViewer) {
    return null;
  }
  const images = inlineImageViewer.images || [];
  if (!images.length) {
    return null;
  }
  const currentIndex = Math.max(0, Math.min(Number(inlineImageViewer.index || 0), images.length - 1));
  return images[currentIndex] || images[0] || null;
};

const handleViewerImageEdit = () => {
  if (props.readonly) {
    return;
  }
  const image = getCurrentViewerImage();
  if (!image) {
    return;
  }
  const attachmentId = normalizeAttachmentId(image.dataset.attachmentId || image.getAttribute('data-attachment-id') || image.getAttribute('src') || '');
  if (!attachmentId) {
    return;
  }

  const activeElement = document.activeElement as HTMLElement | null;
  activeElement?.blur?.();
  inlineImageViewer?.hide();
  emit('edit-inline-image', {
    attachmentId,
    messageId: String((props.item as any)?.id || ''),
    src: image.currentSrc || image.src || '',
  } satisfies InlineImageEditPayload);
};

const destroyDetachedSmartLinkViewer = () => {
  if (detachedSmartLinkViewer) {
    detachedSmartLinkViewer.destroy();
    detachedSmartLinkViewer = null;
  }
};

const openDetachedSmartLinkViewer = (src: string) => {
  const resolvedUrl = resolveAttachmentUrl(src) || src;
  if (!resolvedUrl) {
    return;
  }

  const tempImg = document.createElement('img');
  tempImg.src = resolvedUrl;
  tempImg.style.display = 'none';
  document.body.appendChild(tempImg);

  destroyDetachedSmartLinkViewer();

  detachedSmartLinkViewer = new Viewer(tempImg, {
    className: 'chat-inline-image-viewer',
    navbar: false,
    title: false,
    toolbar: {
      zoomIn: true,
      zoomOut: true,
      oneToOne: true,
      reset: true,
      prev: false,
      play: false,
      next: false,
      rotateLeft: true,
      rotateRight: true,
      flipHorizontal: false,
      flipVertical: false,
    },
    tooltip: true,
    movable: true,
    zoomable: true,
    scalable: true,
    rotatable: true,
    transition: true,
    fullscreen: true,
    keyboard: true,
    zIndex: 2600,
    viewed() {
      try {
        const viewer = detachedSmartLinkViewer as any;
        const containerData = viewer?.containerData;
        const imageData = viewer?.imageData;
        if (!containerData || !imageData?.naturalWidth || !imageData?.naturalHeight) {
          return;
        }
        const ratio = Math.min(
          (containerData.width * 0.75) / imageData.naturalWidth,
          (containerData.height * 0.75) / imageData.naturalHeight,
          1,
        );
        if (Number.isFinite(ratio) && ratio > 0 && ratio < 1) {
          viewer.zoomTo(ratio);
        }
      } catch (error) {
        console.warn('初始化 smart link 图片查看器尺寸失败', error);
      }
    },
    hidden: () => {
      tempImg.remove();
      const viewer = detachedSmartLinkViewer;
      detachedSmartLinkViewer = null;
      viewer?.destroy();
    },
  });

  detachedSmartLinkViewer.show();
};

const handleSmartLinkClick = (event: MouseEvent, host: HTMLElement, target: HTMLElement) => {
  const smartLink = target.closest<HTMLElement>(`[${SMART_LINK_DATA_ATTR}="true"]`);
  if (!smartLink || !host.contains(smartLink)) {
    return false;
  }

  const attrs = normalizeSmartLinkAttrs({
    textType: smartLink.dataset.textType as SmartLinkTextType | undefined,
    textValue: smartLink.dataset.textValue,
    urlType: smartLink.dataset.urlType as SmartLinkUrlType | undefined,
    urlValue: smartLink.dataset.urlValue,
    target: smartLink.dataset.target as '_self' | '_blank' | undefined,
  });
  if (!attrs) {
    return true;
  }

  event.preventDefault();
  event.stopPropagation();

  if (attrs.urlType === 'image') {
    openDetachedSmartLinkViewer(attrs.urlValue);
    return true;
  }

  const parsedChatLink = parseChatLink(attrs.urlValue);
  if (attrs.target === '_self' && parsedChatLink) {
    void handleMessageLinkClick({
      ...parsedChatLink,
      isCurrentWorld: parsedChatLink.worldId === chat.currentWorldId,
    });
  } else if (attrs.target === '_self') {
    window.location.href = attrs.urlValue;
  } else {
    window.open(attrs.urlValue, attrs.target, 'noopener,noreferrer');
  }
  return true;
};

const setupImageViewer = async () => {
  await nextTick();
  if (imageResizeMode.value) {
    destroyImageViewer();
    return;
  }
  const host = messageContentRef.value;
  if (!host) {
    destroyImageViewer();
    return;
  }

  const inlineImages = host.querySelectorAll<HTMLImageElement>(`img:not(.message-quote__image):not([${SMART_LINK_IMAGE_ROLE_ATTR}="${SMART_LINK_TEXT_IMAGE_ROLE}"])`);
  if (!inlineImages.length) {
    destroyImageViewer();
    return;
  }

  // 总是重新创建viewer以确保选项正确（因为图片数量可能变化）
  destroyImageViewer();

  const hasMultiple = inlineImages.length > 1;
  inlineImageViewer = new Viewer(host, {
    className: 'chat-inline-image-viewer',
    filter: (image: HTMLImageElement) => !image.closest(`.message-quote, [${SMART_LINK_DATA_ATTR}="true"]`),
    navbar: hasMultiple,  // 多图时显示缩略图导航
    title: false,
    toolbar: {
      zoomIn: true,
      zoomOut: true,
      oneToOne: true,
      reset: true,
      prev: hasMultiple,  // 多图时显示上一张
      play: false,
      next: hasMultiple,  // 多图时显示下一张
      rotateLeft: true,
      rotateRight: true,
      flipHorizontal: false,
      flipVertical: false,
      editMessageImage: {
        show: !props.readonly,
        size: 'medium',
        click: handleViewerImageEdit,
      },
    },
    tooltip: true,
    movable: true,
    zoomable: true,
    scalable: true,
    rotatable: true,
    transition: true,
    fullscreen: true,
    keyboard: true,  // 启用键盘导航 (←/→)
    zIndex: 2500,
  });
};

const ensureImageViewer = () => {
  void setupImageViewer();
};

const handleContentDblclick = async (event: MouseEvent) => {
  if (imageResizeMode.value) {
    event.preventDefault();
    return;
  }
  const host = messageContentRef.value;
  if (!host) return;
  const target = event.target as HTMLElement | null;
  if (!target) return;
  if (target.closest('.message-quote')) return;
  if (target.closest(`[${SMART_LINK_DATA_ATTR}="true"]`)) {
    event.preventDefault();
    event.stopPropagation();
    return;
  }
  const image = target.closest<HTMLImageElement>('img');
  if (!image || !host.contains(image)) {
    return;
  }

  event.preventDefault();
  await setupImageViewer();
  if (!inlineImageViewer) {
    return;
  }
  const imageList = Array.from(host.querySelectorAll<HTMLImageElement>(`img:not(.message-quote__image):not([${SMART_LINK_IMAGE_ROLE_ATTR}="${SMART_LINK_TEXT_IMAGE_ROLE}"])`));
  const imageIndex = imageList.indexOf(image);
  inlineImageViewer.view(imageIndex >= 0 ? imageIndex : 0);
};

const handleContentClick = (event: MouseEvent) => {
  if (props.readonly) {
    return;
  }
  const target = event.target as HTMLElement | null;
  if (!target) return;
  const host = messageContentRef.value;
  if (host && handleSmartLinkClick(event, host, target)) {
    return;
  }
  if (imageResizeMode.value && host) {
    const image = target.closest<HTMLImageElement>('img');
    if (image && host.contains(image)) {
      const attachmentId = normalizeAttachmentId(image.dataset.attachmentId || image.getAttribute('data-attachment-id') || image.getAttribute('src') || '');
      if (attachmentId) {
        imageResizeSelectedAttachmentId.value = attachmentId;
        event.preventDefault();
        event.stopPropagation();
        void applyImageLayoutToDom();
      }
      return;
    }
  }
  if (target.closest('a')) return;
  const spoiler = target.closest('.tiptap-spoiler') as HTMLElement | null;
  if (!spoiler) return;
  const lifecycle = spoilerVisibilityState.value;
  if (lifecycle === 'none') {
    spoiler.classList.toggle('is-revealed');
    return;
  }

  event.preventDefault();
  event.stopPropagation();

  if (lifecycle === SPOILER_VISIBILITY_LOCKED) {
    if (!isMessageSender.value) {
      message.info('等待发送者揭示');
      return;
    }
    const messageId = (props.item as any)?.id;
    const widgetIndex = spoilerVisibilityWidgetRawIndex.value;
    if (!messageId || widgetIndex < 0) {
      message.warning('无法解锁该消息');
      return;
    }
    void chat.interactWithWidget(messageId, widgetIndex, 'reveal').catch(() => {
      message.error('解锁失败');
    });
    return;
  }

  localSpoilerExpanded.value = !(localSpoilerExpanded.value !== false);
  applySpoilerVisibilityToDom();
};

const props = defineProps({
  username: String,
  content: String,
  avatar: String,
  isRtl: Boolean,
  item: Object,
  identityColor: String,
  editingPreview: Object as PropType<EditingPreviewInfo | undefined>,
  editSaving: {
    type: Boolean,
    default: false,
  },
  tone: {
    type: String as PropType<'ic' | 'ooc' | 'archived'>,
    default: 'ic'
  },
  showAvatar: {
    type: Boolean,
    default: true,
  },
  hideAvatar: {
    type: Boolean,
    default: false,
  },
  showHeader: {
    type: Boolean,
    default: true,
  },
  layout: {
    type: String as PropType<'bubble' | 'compact'>,
    default: 'bubble',
  },
  isSelf: {
    type: Boolean,
    default: false,
  },
  isMerged: {
    type: Boolean,
    default: false,
  },
  bodyOnly: {
    type: Boolean,
    default: false,
  },
  readonly: {
    type: Boolean,
    default: false,
  },
  swipeReplyDisabled: Boolean,
  worldKeywordEditable: {
    type: Boolean,
    default: false,
  },
  isMultiSelectMode: {
    type: Boolean,
    default: false,
  },
  isSelected: {
    type: Boolean,
    default: false,
  },
  allMessageIds: {
    type: Array as () => string[],
    default: () => [],
  },
})

const emit = defineEmits(['avatar-longpress', 'avatar-click', 'edit', 'edit-save', 'edit-cancel', 'toggle-select', 'range-click', 'relocate-target-pick', 'image-layout-edit-state-change', 'retry-send', 'reedit-revoked', 'edit-inline-image']);

const timestampTicker = ref(Date.now());
const editingSelfActionsPlacementClass = computed(() => (
  displayStore.settings.editingSelfActionsPlacement === 'left'
    ? 'editing-self-actions--left'
    : 'editing-self-actions--right'
));
const inlineTimestampText = computed(() => {
  timestampTicker.value;
  return formatTimestampByPreference(props.item?.createdAt, displayStore.settings.timestampFormat);
});
const tooltipTimestampText = computed(() => {
  timestampTicker.value;
  return timeFormat2(props.item?.createdAt);
});
const editedTimeText2 = computed(() => (props.item?.isEdited ? timeFormat2(props.item?.updatedAt) : ''));

const getMemberDisplayName = (item: any) => item?.whisperMeta?.senderMemberName
  || item?.identity?.displayName
  || item?.sender_identity_name
  || item?.sender_member_name
  || resolveChannelIdentityDisplayName(item?.sender_identity_id || item?.senderIdentityId)
  || item?.member?.nick
  || item?.user?.nick
  || item?.user?.name
  || resolveChannelUserDisplayName(item?.user?.id || item?.user_id || item?.userId)
  || item?.whisperMeta?.senderUserNick
  || item?.whisperMeta?.senderUserName
  || '未知成员';
const getWhisperMetaTargetDisplayNames = (item: any) => {
  const names = item?.whisperMeta?.targetDisplayNames;
  if (!Array.isArray(names)) return [];
  return names.map((name: any) => String(name || '').trim()).filter(Boolean);
};

const getTargetDisplayName = (item: any) => getWhisperMetaTargetDisplayNames(item)[0]
  || item?.whisperMeta?.targetMemberName
  || item?.whisperTo?.nick
  || item?.whisperTo?.name
  || item?.whisperMeta?.targetUserNick
  || item?.whisperMeta?.targetUserName
  || '未知成员';

const channelUserNameMap = computed(() => {
  const map = new Map<string, string>();
  (chat.curChannelUsers || []).forEach((user: any) => {
    const name = user?.nick || user?.nickname || user?.name || user?.username || '';
    if (user?.id && name) {
      map.set(String(user.id), name);
    }
  });
  return map;
});

const resolveChannelUserDisplayName = (userId?: string) => {
  if (!userId) return '';
  return channelUserNameMap.value.get(String(userId)) || '';
};

const channelIdentityMap = computed(() => {
  const map = new Map<string, { name: string; color: string }>();
  const list = chat.channelIdentities[chat.curChannel?.id || ''] || [];
  list.forEach((identity) => {
    if (!identity?.id) return;
    map.set(identity.id, {
      name: identity.displayName || '',
      color: identity.color || '',
    });
  });
  return map;
});

const resolveChannelIdentityDisplayName = (identityId?: string) => {
  if (!identityId) return '';
  return channelIdentityMap.value.get(String(identityId))?.name || '';
};

const resolveChannelIdentityColor = (identityId?: string) => {
  if (!identityId) return '';
  return channelIdentityMap.value.get(String(identityId))?.color || '';
};

const resolveWhisperTargets = (item: any) => {
  const metaNames = getWhisperMetaTargetDisplayNames(item);
  const metaIds = Array.isArray(item?.whisperMeta?.targetUserIds) ? item.whisperMeta.targetUserIds : [];
  if (metaNames.length > 0) {
    return metaNames.map((name: string, index: number) => ({
      id: metaIds[index] || '',
      name,
    }));
  }
  const list = item?.whisperToIds || item?.whisper_to_ids || item?.whisperTargets || item?.whisper_targets;
  if (Array.isArray(list) && list.length > 0) {
    return list.map((entry: any) => {
      if (typeof entry === 'string') {
        const name = resolveChannelUserDisplayName(entry) || entry;
        return { id: entry, name };
      }
      const id = entry?.id || '';
      const name = entry?.nick || entry?.name || resolveChannelUserDisplayName(id) || entry?.username || id || '未知成员';
      return { id, name };
    });
  }
  if (Array.isArray(metaIds) && metaIds.length > 0) {
    return metaIds.map((id: string) => ({
      id,
      name: resolveChannelUserDisplayName(id) || id || '未知成员',
    }));
  }
  return [];
};

const quoteInlineImageTokenPattern = /\[\[(?:图片:[^\]]+|img:[^\]]+)\]\]/gi;

const buildQuoteSummary = (quote?: any, imageSummary?: (src: string) => string) => {
  if (!quote) return '';
  const meta = quote as any;
  if (meta?.is_deleted || meta?.isDeleted) {
    return '此消息已删除';
  }
  if (meta?.is_revoked || meta?.isRevoked) {
    return '此消息已撤回';
  }
  const content = quote?.content ?? '';
  if (typeof content !== 'string' || content.trim() === '') {
    return '[图片]';
  }
  if (isTipTapJson(content)) {
    try {
      const json = JSON.parse(content, (_key, node) => (
        imageSummary && node?.type === 'image'
          ? { type: 'text', text: imageSummary(String(node.attrs?.src || '')) }
          : node
      ));
      const text = tiptapJsonToPlainText(json).trim();
      return text || '[图片]';
    } catch (error) {
      console.warn('TipTap JSON 文本解析失败', error);
      return '[图片]';
    }
  }
  let decodedContent = contentUnescape(content);
  if (imageSummary) {
    decodedContent = decodedContent.replace(quoteInlineImageTokenPattern, (token) => (
      /^\[\[img:/i.test(token) ? `<img src="${contentEscape(token.slice(6, -2))}" />` : '[图片]'
    ));
  }
  if (imageSummary && /<img\b/i.test(decodedContent)) {
    const template = document.createElement('template');
    template.innerHTML = decodedContent;
    template.content.querySelectorAll('img').forEach((image) => {
      image.replaceWith(imageSummary(image.getAttribute('src') || ''));
    });
    decodedContent = template.innerHTML;
  }
  const restored = restoreQuickFormatTextFromHtml(decodedContent).replace(quoteInlineImageTokenPattern, '[图片]').trim();
  if (restored) {
    return restored;
  }
  const items = Element.parse(content);
  let text = '';
  let fallback = '';
  items.forEach((item) => {
    if (item.type === 'text') {
      text += item.toString();
      return;
    }
    if (item.type === 'at') {
      const name = item.attrs?.name;
      text += name ? `@${name}` : item.toString();
      return;
    }
    if (!fallback) {
      if (item.type === 'img') fallback = '[图片]';
      if (item.type === 'audio') fallback = '[语音]';
      if (item.type === 'file') fallback = '[附件]';
    }
  });
  const normalized = text.replace(quoteInlineImageTokenPattern, '[图片]').trim();
  if (normalized) return normalized;
  const replaced = content.replace(quoteInlineImageTokenPattern, '[图片]').trim();
  if (replaced && replaced !== content) return replaced;
  return fallback || '[图片]';
};

const buildWhisperLabel = (item?: any) => {
  if (!item?.isWhisper) return '';
  const senderName = getMemberDisplayName(item);
  const senderUserId = item?.user?.id || item?.whisperMeta?.senderUserId;
  const senderLabel = `@${senderName}`;
  const targets = resolveWhisperTargets(item);
  const targetNames = targets.map((target: any) => target?.name).filter(Boolean);
  if (targetNames.length > 0) {
    if (senderUserId === user.info.id) {
      return t('whisper.sentTo', { targets: targetNames.join('、') });
    }
    const otherRecipients = targets.filter((target: any) => {
      const targetId = target?.id;
      if (!targetId) return false;
      return targetId !== user.info.id && targetId !== senderUserId;
    });
    if (otherRecipients.length > 0) {
      const otherNames = otherRecipients.map((target: any) => target?.name).filter(Boolean).join('、');
      return t('whisper.fromMultiple', { sender: senderLabel, otherUsers: otherNames });
    }
    return t('whisper.from', { sender: senderLabel });
  }

  const targetName = getTargetDisplayName(item);
  const targetLabel = `@${targetName}`;
  const targetUserId = item?.whisperTo?.id || item?.whisperMeta?.targetUserId;
  if (senderUserId === user.info.id) {
    return t('whisper.sentTo', { targets: targetLabel });
  }
  if (targetUserId === user.info.id) {
    return t('whisper.from', { sender: senderLabel });
  }
  if (targetName && targetName !== '未知成员') {
    return t('whisper.sentTo', { targets: targetLabel });
  }
  return t('whisper.generic');
};

const whisperLabel = computed(() => (
  shouldRenderWhisperLabel(props.item, props.isMerged) ? buildWhisperLabel(props.item) : ''
));
const quoteItem = computed(() => props.item?.quote ?? null);
const quoteDisplayName = computed(() => (quoteItem.value ? getMemberDisplayName(quoteItem.value) : ''));
const quoteNameColor = computed(() => quoteItem.value?.identity?.color
  || (quoteItem.value as any)?.sender_identity_color
  || resolveChannelIdentityColor((quoteItem.value as any)?.sender_identity_id || (quoteItem.value as any)?.senderIdentityId)
  || '');
const quoteIsDeleted = computed(() => Boolean((quoteItem.value as any)?.is_deleted || (quoteItem.value as any)?.isDeleted));
const quoteIsRevoked = computed(() => Boolean((quoteItem.value as any)?.is_revoked || (quoteItem.value as any)?.isRevoked));
const quoteSummaryHtml = computed(() => {
  const content = String(quoteItem.value?.content || '');
  if (!quoteIsDeleted.value && !quoteIsRevoked.value && shouldDisableInlineCodeForBotCommand(content)) {
    return DOMPurify.sanitize(renderBotCommandTextAsHtml(content));
  }
  const images: string[] = [];
  let marker = '\uE000';
  while (content.includes(marker)) marker += '\uE000';
  const summary = buildQuoteSummary(quoteItem.value, (src) => {
    if (!src) return '[图片]';
    const index = images.push(src) - 1;
    return index < 4 ? `${marker}${index}\uE001` : '';
  });
  let html = renderQuickFormatHtmlFromEscaped(contentEscape(summary));
  images.slice(0, 4).forEach((src, index) => {
    const imageHtml = index < 3
      ? `<img class="message-quote__image" src="${contentEscape(resolveAttachmentUrl(src))}" alt="图片" loading="lazy" decoding="async" />`
      : `<span class="message-quote__image-count">+${images.length - 3}</span>`;
    html = html.split(`${marker}${index}\uE001`).join(imageHtml);
  });
  return DOMPurify.sanitize(html);
});
const handleQuoteImageError = (event: Event) => {
  if (event.target instanceof HTMLImageElement) {
    event.target.replaceWith('[图片]');
  }
};
const quoteJumpEnabled = computed(() => Boolean(quoteItem.value?.id));

const selfEditingPreview = computed(() => (
  props.editingPreview && props.editingPreview.isSelf ? props.editingPreview : null
));
const otherEditingPreview = computed(() => (
  props.editingPreview && !props.editingPreview.isSelf ? props.editingPreview : null
));
const shouldUseSelfPreviewIdentity = computed(() => (
  Boolean(selfEditingPreview.value && targetUserId.value && targetUserId.value === user.info.id)
));

const isEditing = computed(() => chat.isEditingMessage(props.item?.id));
const resolveMessageUserId = (item: any) => (
  item?.user?.id
  || item?.user_id
  || item?.member?.user?.id
  || item?.member?.userId
  || item?.member?.user_id
  || ''
);
const targetUserId = computed(() => resolveMessageUserId(props.item));
const canEdit = computed(() => {
  // 自己的消息可编辑
  if (targetUserId.value && targetUserId.value === user.info.id) return true;
  if (!targetUserId.value) return false;
  // 检查世界管理员编辑权限
  const worldId = chat.currentWorldId;
  const worldDetail = chat.worldDetailMap[worldId];
  const allowAdminEdit = worldDetail?.allowAdminEditMessages
    || worldDetail?.world?.allowAdminEditMessages
    || chat.worldMap[worldId]?.allowAdminEditMessages;
  if (allowAdminEdit) {
    const memberRole = worldDetail?.memberRole;
    const ownerId = worldDetail?.world?.ownerId || chat.worldMap[worldId]?.ownerId;
    const isWorldAdmin = memberRole === 'owner' || memberRole === 'admin' || ownerId === user.info.id;
    if (isWorldAdmin) {
      const channelId = chat.curChannel?.id;
      if (channelId && targetUserId.value && !chat.canModerateTargetByRole(channelId, user.info.id, targetUserId.value)) {
        return false;
      }
      return true; // 后端会进一步验证目标消息作者是否为非管理员
    }
  }
  return false;
});
const hasEditAction = computed(() => !props.readonly && !selfEditingPreview.value);
const canShowEditAction = computed(() => canEdit.value && hasEditAction.value);

const contentClassList = computed(() => {
  const classes: Record<string, boolean> = {
    'whisper-content': Boolean(props.item?.isWhisper),
    'whisper-content--merged': Boolean(props.item?.isWhisper && props.isMerged && props.layout === 'bubble'),
    'content--editing-preview': Boolean(otherEditingPreview.value),
    'content--has-edit-action': hasEditAction.value,
    'content--image-resize-mode': imageResizeMode.value,
  };
  if (otherEditingPreview.value && props.layout === 'bubble') {
    classes['content--editing-preview--bubble'] = true;
  }
  return classes;
});

const canReeditRevoked = computed(() => {
  return Boolean(!props.readonly && props.item?.is_revoked && props.isSelf);
});

const revokedReeditLabel = computed(() => '重新编辑');
const revokedReeditExpanded = ref(false);

// Multi-select computed properties (merged from props and store)
const effectiveMultiSelectMode = computed(() => props.isMultiSelectMode || chat.multiSelect?.active || false);
const effectiveIsSelected = computed(() => {
  if (props.isMultiSelectMode) return props.isSelected;
  if (chat.multiSelect?.active && props.item?.id) {
    return chat.multiSelect.selectedIds.has(props.item.id);
  }
  return false;
});
const relocateModeActive = computed(() => chat.multiSelect?.relocate?.active ?? false);
const effectiveIsRelocateTarget = computed(() => {
  if (!relocateModeActive.value || !props.item?.id) {
    return false;
  }
  return chat.multiSelect?.relocate?.targetMessageId === props.item.id;
});

const hoverTimestampVisible = ref(false);
const mobileActionBarVisible = ref(false);
let hoverTimer: ReturnType<typeof setTimeout> | null = null;
let timestampInterval: ReturnType<typeof setInterval> | null = null;

const shouldForceTimestampVisible = computed(() => displayStore.settings.alwaysShowTimestamp);
const isActionBarVisible = computed(() => (
  isEditing.value || (isMobileUa && mobileActionBarVisible.value)
));
const timestampShouldRender = computed(() => {
  if (!props.showHeader || props.bodyOnly) {
    return false;
  }
  if (!props.item?.createdAt) {
    return false;
  }
  return shouldForceTimestampVisible.value || hoverTimestampVisible.value;
});

const clearHoverTimer = () => {
  if (hoverTimer) {
    clearTimeout(hoverTimer);
    hoverTimer = null;
  }
};

const handleTimestampHoverStart = () => {
  if (shouldForceTimestampVisible.value || isMobileUa) {
    return;
  }
  clearHoverTimer();
  hoverTimer = setTimeout(() => {
    hoverTimestampVisible.value = true;
  }, TIMESTAMP_HOVER_DELAY);
};

const handleTimestampHoverEnd = () => {
  if (shouldForceTimestampVisible.value || isMobileUa) {
    return;
  }
  clearHoverTimer();
  hoverTimestampVisible.value = false;
};

const handleMobileTimestampTap = (e: MouseEvent) => {
  // In multi-select mode, clicking anywhere on the message toggles selection
  if (effectiveMultiSelectMode.value) {
    handleMessageClick(e);
    return;
  }
  
  if (!isMobileUa) {
    return;
  }
  // Ignore if target is an interactive element
  const target = e.target as HTMLElement;
  if (target.closest('a, button, img, .message-action-bar')) {
    return;
  }
  e.stopPropagation(); // Prevent global click handler from immediately hiding
  const nextVisible = !mobileActionBarVisible.value;
  mobileActionBarVisible.value = nextVisible;
  if (!shouldForceTimestampVisible.value) {
    hoverTimestampVisible.value = nextVisible;
  }
};

const chatItemRef = ref<HTMLElement | null>(null);
const revokedTriggerRef = ref<HTMLElement | null>(null);

const handleGlobalClickForTimestamp = (e: MouseEvent) => {
  if (!isMobileUa) {
    return;
  }
  const target = e.target as HTMLElement;
  if (!shouldForceTimestampVisible.value && hoverTimestampVisible.value) {
    // If click is outside this chat item, hide timestamp
    if (chatItemRef.value && !chatItemRef.value.contains(target)) {
      hoverTimestampVisible.value = false;
    }
  }
  if (mobileActionBarVisible.value) {
    if (chatItemRef.value && !chatItemRef.value.contains(target)) {
      mobileActionBarVisible.value = false;
    }
  }
  if (revokedReeditExpanded.value) {
    if (revokedTriggerRef.value && !revokedTriggerRef.value.contains(target)) {
      revokedReeditExpanded.value = false;
    }
  }
};

watch(shouldForceTimestampVisible, (value) => {
  if (value) {
    clearHoverTimer();
  }
  hoverTimestampVisible.value = false;
  mobileActionBarVisible.value = false;
});
watch(() => props.item?.id, () => {
  revokedReeditExpanded.value = false;
  hoverTimestampVisible.value = false;
  mobileActionBarVisible.value = false;
});
watch(() => props.item?.is_revoked, (value) => {
  if (!value) {
    revokedReeditExpanded.value = false;
  }
});

const inlineImageTokenPattern = /\[\[(?:图片:[^\]]+|img:[^\]]+)\]\]/gi;

const displayContent = computed(() => {
  if (isEditing.value && chat.editing) {
    const draft = chat.editing.draft || '';
    if (isTipTapJson(draft)) {
      return resolveStateWidgetTextPolicy(props.item as any, draft).content;
    }
    const replacedDraft = draft.replace(inlineImageTokenPattern, '[图片]');
    return resolveStateWidgetTextPolicy(props.item as any, replacedDraft).content;
  }
  const rawContent = props.item?.content ?? props.content ?? '';
  return resolveStateWidgetTextPolicy(props.item as any, rawContent).content;
});

const resolveMessageChannelId = () => {
  const raw = props.item as any;
  return String(raw?.channel?.id || raw?.channelId || chat.curChannel?.id || '').trim();
};

const currentMessageId = computed(() => String((props.item as any)?.id || '').trim());
const currentMessageChannelId = computed(() => resolveMessageChannelId());

const imageAttachmentIDPattern = /id:([a-zA-Z0-9_-]+)/g;
const imageTagIDPattern = /<(?:img|image)[^>]+src=["']id:([a-zA-Z0-9_-]+)["'][^>]*>/gi;

const extractImageAttachmentIds = (content: string): string[] => {
  if (!content) {
    return [];
  }
  imageTagIDPattern.lastIndex = 0;
  imageAttachmentIDPattern.lastIndex = 0;
  const ids: string[] = [];
  const seen = new Set<string>();
  let match: RegExpExecArray | null;
  while ((match = imageTagIDPattern.exec(content)) !== null) {
    const id = normalizeAttachmentId(match[1] || '');
    if (!id || seen.has(id)) {
      continue;
    }
    seen.add(id);
    ids.push(id);
  }
  if (ids.length > 0) {
    return ids;
  }
  while ((match = imageAttachmentIDPattern.exec(content)) !== null) {
    const id = normalizeAttachmentId(match[1] || '');
    if (!id || seen.has(id)) {
      continue;
    }
    seen.add(id);
    ids.push(id);
  }
  return ids;
};

const messageImageAttachmentIds = computed(() => extractImageAttachmentIds(displayContent.value || ''));
const imageResizeHasChanges = computed(() => Object.keys(imageResizeDraftLayouts.value).length > 0);

const clampImageLayoutSize = (value: number) => {
  if (!Number.isFinite(value)) {
    return IMAGE_LAYOUT_MIN_SIZE;
  }
  return Math.max(IMAGE_LAYOUT_MIN_SIZE, Math.min(IMAGE_LAYOUT_MAX_SIZE, Math.round(value)));
};

const resolveStoredImageLayout = (attachmentId: string) => {
  const channelId = currentMessageChannelId.value;
  if (!channelId || !attachmentId) {
    return null;
  }
  return channelImageLayout.getLayout(channelId, attachmentId);
};

const resolveImageLayoutByAttachmentId = (attachmentId: string) => {
  if (!attachmentId) {
    return null;
  }
  const draft = imageResizeDraftLayouts.value[attachmentId];
  if (draft) {
    return {
      width: clampImageLayoutSize(draft.width),
      height: clampImageLayoutSize(draft.height),
    };
  }
  const stored = resolveStoredImageLayout(attachmentId);
  if (stored) {
    return {
      width: clampImageLayoutSize(stored.width),
      height: clampImageLayoutSize(stored.height),
    };
  }
  return null;
};

const resolveImageAttachmentIdFromElement = (
  image: HTMLImageElement,
  fallbackIds: string[],
  index: number,
): string => {
  const datasetId = normalizeAttachmentId(image.dataset.attachmentId || '');
  if (datasetId) {
    return datasetId;
  }
  const attrId = normalizeAttachmentId(image.getAttribute('data-attachment-id') || '');
  if (attrId) {
    image.dataset.attachmentId = attrId;
    return attrId;
  }
  const srcId = normalizeAttachmentId(image.getAttribute('src') || '');
  if (srcId) {
    image.dataset.attachmentId = srcId;
    return srcId;
  }
  if (index < fallbackIds.length) {
    const fallback = normalizeAttachmentId(fallbackIds[index]);
    if (fallback) {
      image.dataset.attachmentId = fallback;
      return fallback;
    }
  }
  return '';
};

const applyImageLayoutToDom = async () => {
  await nextTick();
  const host = messageContentRef.value;
  if (!host) {
    return;
  }
  const images = Array.from(host.querySelectorAll<HTMLImageElement>('img:not(.message-quote__image)'));
  const fallbackIds = messageImageAttachmentIds.value;
  images.forEach((image, index) => {
    const attachmentId = resolveImageAttachmentIdFromElement(image, fallbackIds, index);
    const layout = resolveImageLayoutByAttachmentId(attachmentId);
    const unlock = Boolean(layout);

    image.classList.toggle('message-image-adjustable', imageResizeMode.value && !!attachmentId);
    image.classList.toggle('message-image-selected', imageResizeMode.value && !!attachmentId && attachmentId === imageResizeSelectedAttachmentId.value);
    image.classList.toggle('message-image-unlocked', unlock && !!attachmentId);
    image.draggable = false;

    if (layout && attachmentId) {
      image.style.width = String(layout.width) + 'px';
      image.style.height = String(layout.height) + 'px';
      image.style.maxWidth = 'none';
      image.style.maxHeight = 'none';
      image.style.touchAction = imageResizeMode.value && attachmentId === imageResizeSelectedAttachmentId.value ? 'none' : '';
      return;
    }

    image.style.width = '';
    image.style.height = '';
    image.style.maxWidth = '';
    image.style.maxHeight = '';
    image.style.touchAction = '';
  });
};

const ensureMessageImageLayoutsLoaded = async () => {
  const channelId = currentMessageChannelId.value;
  if (!channelId) {
    return;
  }
  const attachmentIds = messageImageAttachmentIds.value;
  if (!attachmentIds.length) {
    return;
  }
  await channelImageLayout.ensureLayouts(channelId, attachmentIds);
};

const clearImageResizePointerState = () => {
  imageResizePointerState = null;
};

const emitImageResizeState = (active: boolean) => {
  const messageId = currentMessageId.value;
  if (!messageId) {
    return;
  }
  emit('image-layout-edit-state-change', { messageId, active });
};

const stopImageResizeMode = async (emitState = true, restoreViewer = true) => {
  imageResizeMode.value = false;
  imageResizeFreeScaling.value = false;
  imageResizeSelectedAttachmentId.value = '';
  imageResizeDraftLayouts.value = {};
  clearImageResizePointerState();
  if (emitState) {
    emitImageResizeState(false);
  }
  await applyImageLayoutToDom();
  if (restoreViewer) {
    ensureImageViewer();
  }
};

const enterImageResizeMode = async () => {
  if (props.readonly || !canEdit.value || !hasImage.value) {
    return;
  }
  const attachmentIds = messageImageAttachmentIds.value;
  if (!attachmentIds.length) {
    return;
  }
  if (!imageResizeSelectedAttachmentId.value || !attachmentIds.includes(imageResizeSelectedAttachmentId.value)) {
    imageResizeSelectedAttachmentId.value = attachmentIds[0] || '';
  }
  imageResizeMode.value = true;
  imageResizeFreeScaling.value = false;
  destroyImageViewer();
  emitImageResizeState(true);
  await ensureMessageImageLayoutsLoaded();
  await applyImageLayoutToDom();
};

const toggleImageResizeScaleMode = () => {
  imageResizeFreeScaling.value = !imageResizeFreeScaling.value;
};

const cancelImageResize = () => {
  void stopImageResizeMode(true, true);
};

const saveImageResizedLayout = async () => {
  if (!imageResizeMode.value) {
    return;
  }
  const channelId = currentMessageChannelId.value;
  const messageId = currentMessageId.value;
  if (!channelId || !messageId) {
    return;
  }
  const attachmentSet = new Set(messageImageAttachmentIds.value);
  const payload = Object.entries(imageResizeDraftLayouts.value)
    .filter(([attachmentId]) => attachmentSet.has(attachmentId))
    .map(([attachmentId, layout]) => ({
      attachmentId,
      width: clampImageLayoutSize(layout.width),
      height: clampImageLayoutSize(layout.height),
    }));

  if (payload.length === 0) {
    await stopImageResizeMode(true, true);
    return;
  }

  try {
    await channelImageLayout.saveMessageLayouts(channelId, messageId, payload);
    message.success('图片尺寸已保存');
    await stopImageResizeMode(true, true);
  } catch (error: any) {
    const errMsg = error?.response?.data?.message || error?.message || '保存图片尺寸失败';
    message.error(errMsg);
  }
};

const handleImageResizeEnterRequest = (payload?: any) => {
  const targetMessageId = String(payload?.messageId || payload?.message_id || '').trim();
  if (!targetMessageId) {
    return;
  }
  if (targetMessageId !== currentMessageId.value) {
    if (imageResizeMode.value) {
      void stopImageResizeMode(true, true);
    }
    return;
  }
  void enterImageResizeMode();
};

const startImageResizePointer = (event: PointerEvent, image: HTMLImageElement, attachmentId: string) => {
  const rect = image.getBoundingClientRect();
  const pointerType = event.pointerType || 'mouse';
  const isTouchPointer = pointerType === 'touch';
  imageResizePointerState = {
    pointerId: event.pointerId,
    pointerType,
    moveThreshold: isTouchPointer ? 4 : 1.5,
    movementScale: isTouchPointer ? 0.82 : 1,
    attachmentId,
    startX: event.clientX,
    startY: event.clientY,
    startWidth: rect.width,
    startHeight: rect.height,
    aspectRatio: rect.height > 0 ? rect.width / rect.height : 1,
    moved: false,
  };
};

const handleImageResizePointerMove = (event: PointerEvent) => {
  if (!imageResizeMode.value || !imageResizePointerState) {
    return;
  }
  if (event.pointerId !== imageResizePointerState.pointerId) {
    return;
  }
  const rawDx = event.clientX - imageResizePointerState.startX;
  const rawDy = event.clientY - imageResizePointerState.startY;
  const threshold = imageResizePointerState.moveThreshold;
  if (!imageResizePointerState.moved && Math.abs(rawDx) < threshold && Math.abs(rawDy) < threshold) {
    return;
  }
  imageResizePointerState.moved = true;

  const scale = imageResizePointerState.movementScale;
  const dx = rawDx * scale;
  const dy = rawDy * scale;

  const nextWidthByPointer = clampImageLayoutSize(imageResizePointerState.startWidth + dx);
  const nextHeightByPointer = clampImageLayoutSize(imageResizePointerState.startHeight + dy);
  let nextWidth = nextWidthByPointer;
  let nextHeight = nextHeightByPointer;

  if (!imageResizeFreeScaling.value) {
    const aspectRatio = imageResizePointerState.aspectRatio > 0 ? imageResizePointerState.aspectRatio : 1;
    if (Math.abs(dx) >= Math.abs(dy)) {
      nextWidth = nextWidthByPointer;
      nextHeight = clampImageLayoutSize(nextWidth / aspectRatio);
    } else {
      nextHeight = nextHeightByPointer;
      nextWidth = clampImageLayoutSize(nextHeight * aspectRatio);
    }
  }

  const attachmentId = imageResizePointerState.attachmentId;
  imageResizeDraftLayouts.value = {
    ...imageResizeDraftLayouts.value,
    [attachmentId]: {
      width: nextWidth,
      height: nextHeight,
    },
  };
  if (event.cancelable) {
    event.preventDefault();
  }
  void applyImageLayoutToDom();
};

const handleImageResizePointerUp = () => {
  clearImageResizePointerState();
};

const imageResizeLayoutSignature = computed(() => {
  const channelId = currentMessageChannelId.value;
  const parts = messageImageAttachmentIds.value.map((attachmentId) => {
    const draft = imageResizeDraftLayouts.value[attachmentId];
    if (draft) {
      return attachmentId + ':' + draft.width + 'x' + draft.height + ':d';
    }
    const stored = channelImageLayout.getLayout(channelId, attachmentId);
    if (!stored) {
      return attachmentId + ':none';
    }
    return attachmentId + ':' + stored.width + 'x' + stored.height + ':' + String(stored.updatedAt || 0);
  });
  return [
    imageResizeMode.value ? '1' : '0',
    imageResizeSelectedAttachmentId.value,
    parts.join('|'),
  ].join('||');
});

watch([currentMessageChannelId, messageImageAttachmentIds], () => {
  void ensureMessageImageLayoutsLoaded();
}, { immediate: true });

watch(imageResizeLayoutSignature, () => {
  void applyImageLayoutToDom();
}, { immediate: true });

watch(messageImageAttachmentIds, (ids) => {
  if (!ids.length && imageResizeMode.value) {
    void stopImageResizeMode(true, true);
    return;
  }
  if (imageResizeSelectedAttachmentId.value && !ids.includes(imageResizeSelectedAttachmentId.value)) {
    imageResizeSelectedAttachmentId.value = ids[0] || '';
  }
});

const compiledKeywords = computed(() => {
  const worldId = chat.currentWorldId
  if (!worldId) {
    return []
  }
  return worldGlossary.effectiveCompiledMap[worldId] || []
})

const keywordHighlightEnabled = computed(() => displayStore.settings.worldKeywordHighlightEnabled !== false)
// 快捷消息按钮（显示时增强，只读当前用户在当前世界生效的 message_action 规则）
const shortcutMessageActionRules = computed(() => getEffectiveShortcutRules(String(chat.currentWorldId || '')).messageAction)
const keywordUnderlineOnly = computed(() => !!displayStore.settings.worldKeywordUnderlineOnly)
const keywordTooltipEnabled = computed(() => displayStore.settings.worldKeywordTooltipEnabled !== false)
const keywordTooltipHoverEnabled = computed(() => displayStore.settings.worldKeywordTooltipHoverEnabled !== false)
const keywordTooltipClickEnabled = computed(() => displayStore.settings.worldKeywordTooltipClickEnabled !== false)
const keywordDeduplicateEnabled = computed(() => !!displayStore.settings.worldKeywordDeduplicateEnabled)
const isFinePointerDevice = computed(() => {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') {
    return true
  }
  return window.matchMedia('(hover: hover) and (pointer: fine)').matches
})
const keywordTooltipInteractionPolicy = computed(() => resolveWorldKeywordTooltipInteractionPolicy({
  tooltipEnabled: keywordTooltipEnabled.value,
  hoverEnabled: keywordTooltipHoverEnabled.value,
  clickEnabled: keywordTooltipClickEnabled.value,
  finePointer: isFinePointerDevice.value,
}))
const hasExternalKeywordSource = computed(() => {
  const worldId = chat.currentWorldId
  if (!worldId) {
    return false
  }
  return (worldGlossary.effectivePages[worldId]?.items || []).some((item) => item.sourceType === 'external_library')
})

const keywordTooltipResolver = (keywordId: string) => {
  const keyword = worldGlossary.effectiveKeywordById[keywordId]
  if (!keyword) {
    return null
  }
  return {
    title: keyword.keyword,
    description: keyword.description,
    descriptionFormat: keyword.descriptionFormat,
    sourceName: formatWorldKeywordSourceLabel(keyword.sourceName, keyword.category, hasExternalKeywordSource.value),
  }
}

const loadKeywordConflictCandidates = async (
  target: HTMLElement,
  session: KeywordTooltipSessionState,
) => {
  const worldId = chat.currentWorldId
  const matchedText = String(target.textContent || '').trim()
  if (!worldId || !matchedText || session.candidates.length > 1) {
    return session.candidates
  }
  const items = await worldGlossary.ensureEffectiveKeywordConflictCandidates(worldId, matchedText)
  if (!items.length) {
    return session.candidates
  }
  return items.map((item) => ({
    keywordId: item.id,
    matchedVia: matchedText,
  }))
}

const handleKeywordQuickEdit = (keywordId: string) => {
  if (!props.worldKeywordEditable) {
    return
  }
  const worldId = chat.currentWorldId
  if (!worldId) {
    return
  }
  const keyword = worldGlossary.effectiveKeywordById[keywordId]
  if (!keyword || !keyword.canQuickEdit) {
    return
  }
  worldGlossary.openEditor(worldId, keyword)
}

let keywordTooltipInstance = createKeywordTooltip(keywordTooltipResolver, {
  level: 0,
  compiledKeywords: compiledKeywords.value,
  onKeywordDoubleInvoke: props.worldKeywordEditable ? handleKeywordQuickEdit : undefined,
  underlineOnly: keywordUnderlineOnly.value,
  textIndent: displayStore.settings.worldKeywordTooltipTextIndent,
  interaction: keywordTooltipInteractionPolicy.value,
  candidateLoader: loadKeywordConflictCandidates,
})

// Lazy rendering state
let isVisible = false
let keywordObserver: IntersectionObserver | null = null
let pendingHighlights = false

const applyKeywordHighlights = async () => {
  await nextTick()
  const host = messageContentRef.value
  if (!host) {
    return
  }
  
  // If not visible yet, mark as pending and skip
  if (!isVisible) {
    pendingHighlights = true
    return
  }
  
  pendingHighlights = false
  // 先清理术语高亮再增强快捷按钮，避免触发词被高亮 span 拆开；术语高亮随后重新应用并跳过按钮
  clearExistingHighlights(host)
  refreshShortcutMessageActions(host, shortcutMessageActionRules.value)
  const compiled = compiledKeywords.value
  if (!keywordHighlightEnabled.value || !compiled.length) {
    refreshWorldKeywordHighlights(host, [], { underlineOnly: false })
    return
  }
  refreshWorldKeywordHighlights(
    host,
    compiled,
    {
      underlineOnly: keywordUnderlineOnly.value,
      deduplicate: keywordDeduplicateEnabled.value,
      allowHoverOpen: keywordTooltipInteractionPolicy.value.allowHoverOpen,
      allowClickOpen: keywordTooltipInteractionPolicy.value.allowClickOpen,
      onKeywordDoubleInvoke: props.worldKeywordEditable ? handleKeywordQuickEdit : undefined,
    },
    keywordTooltipEnabled.value ? keywordTooltipInstance : undefined,
  )
}

// Setup IntersectionObserver for lazy rendering
const setupVisibilityObserver = () => {
  const host = messageContentRef.value
  if (!host || keywordObserver) return
  
  keywordObserver = new IntersectionObserver((entries) => {
    entries.forEach(entry => {
      const wasVisible = isVisible
      isVisible = entry.isIntersecting
      
      // Apply highlights when becoming visible with pending updates
      if (isVisible && !wasVisible && pendingHighlights) {
        void applyKeywordHighlights()
      }
    })
  }, {
    rootMargin: '100px', // Pre-load 100px before visible
    threshold: 0
  })
  
  keywordObserver.observe(host)
}

const applyDiceTone = () => {
  nextTick(() => {
    const host = messageContentRef.value;
    if (!host) return;
    const tone = (props.tone || 'ic') as 'ic' | 'ooc' | 'archived';
    host.querySelectorAll<HTMLElement>('span.dice-chip').forEach((chip) => {
      chip.setAttribute('data-dice-tone', tone);
      chip.classList.remove('dice-chip--tone-ic', 'dice-chip--tone-ooc', 'dice-chip--tone-archived');
      chip.classList.add(`dice-chip--tone-${tone}`);
    });
  });
};

const findChannelInTree = (list: Array<SChannel | any>, channelId: string): SChannel | null => {
  for (const item of list || []) {
    if (item?.id === channelId) {
      return item as SChannel;
    }
    const nested = findChannelInTree((item?.children || []) as Array<SChannel | any>, channelId);
    if (nested) {
      return nested;
    }
  }
  return null;
};

const getChannelTreeForWorld = (worldId: string): SChannel[] => {
  if (!worldId) {
    return [];
  }
  if (worldId === chat.currentWorldId) {
    return (chat.channelTree || []) as SChannel[];
  }
  return (chat.channelTreeByWorld?.[worldId] || []) as SChannel[];
};

const getMessageLinkChannelCacheKey = (worldId: string, channelId: string) => `${worldId}:${channelId}`;

const findChannelByIdInWorld = (channelId: string, worldId?: string): SChannel | null => {
  if (!channelId) {
    return null;
  }
  const normalizedWorldId = String(worldId || '').trim();
  if (!normalizedWorldId || normalizedWorldId === chat.currentWorldId) {
    return chat.findChannelById(channelId) as SChannel | null;
  }
  const tree = getChannelTreeForWorld(normalizedWorldId);
  return findChannelInTree(tree, channelId)
    || messageLinkChannelInfoCache.value[getMessageLinkChannelCacheKey(normalizedWorldId, channelId)]
    || null;
};

const getChannelPathForWorld = (channelId: string, worldId: string): string[] => {
  const target = findChannelByIdInWorld(channelId, worldId);
  if (!target) {
    return [];
  }
  const segments: string[] = [];
  const visited = new Set<string>();
  let current: SChannel | null = target;
  while (current?.id && !visited.has(current.id)) {
    visited.add(current.id);
    const name = String(current.name || '').trim();
    if (name) {
      segments.unshift(name);
    }
    const parentId = String(current.parentId || '').trim();
    if (!parentId) {
      break;
    }
    current = findChannelByIdInWorld(parentId, worldId);
  }
  return segments;
};

const getCurrentChannelPath = (): string[] => {
  const worldId = chat.currentWorldId;
  return chat.curChannel?.id ? getChannelPathForWorld(chat.curChannel.id, worldId) : [];
};

const buildMessageLinkContext = () => ({
  currentWorldId: chat.currentWorldId,
  worldMap: chat.worldMap,
  findChannelById: (id: string, worldId?: string) => findChannelByIdInWorld(id, worldId),
  getChannelPath: (channelId: string, worldId: string) => getChannelPathForWorld(channelId, worldId),
  getCurrentChannelPath: () => getCurrentChannelPath(),
});

const pendingMessageLinkChannelPrefetches = new Set<string>();

const collectMessageLinkChannelsNeedingPrefetch = (content: string): Array<{ worldId: string; channelId: string }> => {
  const source = String(content || '');
  if (!source) {
    return [];
  }
  const channelKeys = new Set<string>();
  const channels: Array<{ worldId: string; channelId: string }> = [];
  const collect = (url: string) => {
    const parsed = parseChatLink(url);
    if (!parsed?.worldId || !parsed.channelId || parsed.worldId === chat.currentWorldId) {
      return;
    }
    if (findChannelByIdInWorld(parsed.channelId, parsed.worldId)) {
      return;
    }
    const key = getMessageLinkChannelCacheKey(parsed.worldId, parsed.channelId);
    if (channelKeys.has(key)) {
      return;
    }
    channelKeys.add(key);
    channels.push({ worldId: parsed.worldId, channelId: parsed.channelId });
  };

  TITLED_MESSAGE_LINK_REGEX.lastIndex = 0;
  let titledMatch: RegExpExecArray | null;
  while ((titledMatch = TITLED_MESSAGE_LINK_REGEX.exec(source)) !== null) {
    collect(titledMatch[2] || '');
  }

  MESSAGE_LINK_REGEX.lastIndex = 0;
  let plainMatch: RegExpExecArray | null;
  while ((plainMatch = MESSAGE_LINK_REGEX.exec(source)) !== null) {
    collect(plainMatch[0] || '');
  }

  return channels;
};

const ensureMessageLinkChannelsLoaded = (content: string) => {
  const channels = collectMessageLinkChannelsNeedingPrefetch(content);
  channels.forEach(({ worldId, channelId }) => {
    const key = getMessageLinkChannelCacheKey(worldId, channelId);
    if (pendingMessageLinkChannelPrefetches.has(key)) {
      return;
    }
    pendingMessageLinkChannelPrefetches.add(key);
    void chat.channelInfoGet(channelId)
      .then((resp) => {
        if (resp?.item?.id === channelId) {
          messageLinkChannelInfoCache.value = {
            ...messageLinkChannelInfoCache.value,
            [key]: resp.item,
          };
          processMessageLinks();
        }
      })
      .catch((error) => {
        console.warn('消息链接预取频道信息失败', worldId, channelId, error);
      })
      .finally(() => {
        pendingMessageLinkChannelPrefetches.delete(key);
      });
  });
};

// 处理消息链接渲染
const processMessageLinks = () => {
  nextTick(() => {
    const host = messageContentRef.value;
    if (!host) return;

    const createMessageLinkElement = (info: ReturnType<typeof resolveMessageLinkInfo>): HTMLAnchorElement | null => {
      if (!info) {
        return null;
      }
      const wrapper = document.createElement('span');
      wrapper.innerHTML = renderMessageLinkHtml(info);
      const linkEl = wrapper.firstElementChild as HTMLAnchorElement | null;
      if (!linkEl) {
        return null;
      }
      linkEl.addEventListener('click', (e) => {
        e.preventDefault();
        e.stopPropagation();
        handleMessageLinkClick(info);
      });
      return linkEl;
    };

    // 异步频道信息返回后，已渲染过的链接也需要刷新标题。
    host.querySelectorAll<HTMLAnchorElement>('a.message-jump-link:not(.message-jump-link-pending)').forEach((link) => {
      const url = link.getAttribute('href') || link.href;
      const info = resolveMessageLinkInfo(url, buildMessageLinkContext());
      const newLink = createMessageLinkElement(info);
      if (!newLink) {
        return;
      }
      if (
        newLink.innerHTML !== link.innerHTML
        || newLink.dataset.worldId !== link.dataset.worldId
        || newLink.dataset.channelId !== link.dataset.channelId
      ) {
        link.replaceWith(newLink);
      }
    });

    // 1. 处理已标记的 pending 链接（来自 tiptap-render）
    const pendingLinks = host.querySelectorAll<HTMLAnchorElement>('.message-jump-link-pending');
    pendingLinks.forEach((link) => {
      let worldId = link.dataset.worldId || '';
      let channelId = link.dataset.channelId || '';
      let messageId = link.dataset.messageId || '';
      const url = link.href;

      if (!worldId || !channelId) {
        const parsed = parseChatLink(url);
        if (parsed) {
          worldId = parsed.worldId;
          channelId = parsed.channelId;
          messageId = parsed.messageId || '';
        }
      }

      if (!worldId || !channelId) return;

      const info = resolveMessageLinkInfo(url, buildMessageLinkContext());

      if (!info) {
        link.classList.remove('message-jump-link-pending');
        return;
      }

      // 创建新的链接元素
      const newLink = createMessageLinkElement(info);
      if (!newLink) return;

      link.replaceWith(newLink);
    });

    // 2. 处理纯文本中的消息链接 URL
    processPlainTextMessageLinks(host);
  });
};

// 处理纯文本中的消息链接
// 支持两种格式:
// 1. [自定义标题](http://.../#/worldId/channelId?msg=messageId)
// 2. http://.../#/worldId/channelId?msg=messageId
// 3. http(s)://example.com（普通网页链接，自动新标签页打开）
const PLAIN_WEB_URL_REGEX = /https?:\/\/[^\s<>"'`]+/g;
const PLAIN_WEB_URL_TRAILING_PUNCTUATION_REGEX = /[),.;!?，。；：！？、）】》」]+$/;

type PlainTextLinkSegment = {
  type: 'titled' | 'plain' | 'external';
  content: string;
  title?: string;
  url?: string;
  index: number;
  length: number;
};

const createExternalLinkElement = (url: string): HTMLAnchorElement | null => {
  try {
    const parsed = new URL(url);
    if (!/^https?:$/i.test(parsed.protocol)) {
      return null;
    }
  } catch {
    return null;
  }

  const link = document.createElement('a');
  link.href = url;
  link.target = '_blank';
  link.rel = 'noopener noreferrer';
  link.className = 'message-external-link';
  link.textContent = url;
  link.addEventListener('click', (event) => {
    event.stopPropagation();
  });
  return link;
};

const processPlainTextMessageLinks = (host: HTMLElement) => {
  const walker = document.createTreeWalker(host, NodeFilter.SHOW_TEXT, null);
  const nodesToProcess: { node: Text; segments: PlainTextLinkSegment[] }[] = [];

  // 收集需要处理的文本节点
  let textNode: Text | null;
  while ((textNode = walker.nextNode() as Text | null)) {
    // 跳过已处理的链接内部的文本
    const parent = textNode.parentElement;
    if (parent?.closest('.message-jump-link, a')) continue;

    const text = textNode.textContent || '';

    // 先匹配带标题的链接 [title](url)
    TITLED_MESSAGE_LINK_REGEX.lastIndex = 0;
    let titledMatch: RegExpExecArray | null;
    const titledMatches: { index: number; length: number; title: string; url: string }[] = [];
    while ((titledMatch = TITLED_MESSAGE_LINK_REGEX.exec(text)) !== null) {
      titledMatches.push({
        index: titledMatch.index,
        length: titledMatch[0].length,
        title: titledMatch[1],
        url: titledMatch[2],
      });
    }

    // 再匹配普通链接，但排除已被带标题链接覆盖的部分
    MESSAGE_LINK_REGEX.lastIndex = 0;
    let plainMatch: RegExpExecArray | null;
    const plainMatches: { index: number; length: number; url: string }[] = [];
    while ((plainMatch = MESSAGE_LINK_REGEX.exec(text)) !== null) {
      const matchStart = plainMatch.index;
      const matchEnd = matchStart + plainMatch[0].length;
      // 检查是否被带标题的链接覆盖
      const isCovered = titledMatches.some(t => matchStart >= t.index && matchEnd <= t.index + t.length);
      if (!isCovered) {
        plainMatches.push({
          index: plainMatch.index,
          length: plainMatch[0].length,
          url: plainMatch[0],
        });
      }
    }

    // 继续匹配普通网页 URL，排除已经覆盖的消息链接区间
    PLAIN_WEB_URL_REGEX.lastIndex = 0;
    let externalMatch: RegExpExecArray | null;
    const externalMatches: { index: number; length: number; url: string }[] = [];
    while ((externalMatch = PLAIN_WEB_URL_REGEX.exec(text)) !== null) {
      const rawUrl = externalMatch[0] || '';
      const normalizedUrl = rawUrl.replace(PLAIN_WEB_URL_TRAILING_PUNCTUATION_REGEX, '');
      if (!normalizedUrl) {
        continue;
      }

      const matchStart = externalMatch.index;
      const matchEnd = matchStart + normalizedUrl.length;
      const isCoveredByMessageLink = titledMatches.some(t => matchStart >= t.index && matchEnd <= t.index + t.length)
        || plainMatches.some(p => matchStart >= p.index && matchEnd <= p.index + p.length);
      if (isCoveredByMessageLink) {
        continue;
      }

      externalMatches.push({
        index: matchStart,
        length: normalizedUrl.length,
        url: normalizedUrl,
      });
    }

    if (titledMatches.length === 0 && plainMatches.length === 0 && externalMatches.length === 0) continue;

    // 合并并排序所有匹配
    const allMatches = [
      ...titledMatches.map(m => ({ ...m, type: 'titled' as const })),
      ...plainMatches.map(m => ({ ...m, type: 'plain' as const, title: undefined })),
      ...externalMatches.map(m => ({ ...m, type: 'external' as const, title: undefined })),
    ].sort((a, b) => a.index - b.index);

    nodesToProcess.push({ node: textNode, segments: allMatches.map(m => ({
      type: m.type,
      content: text.slice(m.index, m.index + m.length),
      title: m.title,
      url: m.url,
      index: m.index,
      length: m.length,
    })) });
  }

  // 处理收集到的节点（倒序处理避免索引变化）
  for (const { node, segments } of nodesToProcess.reverse()) {
    const text = node.textContent || '';
    const fragment = document.createDocumentFragment();
    let lastIndex = 0;

    for (const seg of segments) {
      // 添加链接前的文本
      if (seg.index > lastIndex) {
        fragment.appendChild(document.createTextNode(text.slice(lastIndex, seg.index)));
      }

      // 解析链接参数
      const url = seg.url!;
      const params = parseChatLink(url);
      if (params) {
        const info = resolveMessageLinkInfo(url, buildMessageLinkContext(), seg.title);

        if (info) {
          const wrapper = document.createElement('span');
          wrapper.innerHTML = renderMessageLinkHtml(info);
          const linkEl = wrapper.firstElementChild as HTMLAnchorElement;
          if (linkEl) {
            linkEl.addEventListener('click', (e) => {
              e.preventDefault();
              e.stopPropagation();
              handleMessageLinkClick(info);
            });
            fragment.appendChild(linkEl);
          } else {
            fragment.appendChild(document.createTextNode(seg.content));
          }
        } else {
          const externalLink = createExternalLinkElement(url);
          if (externalLink) {
            fragment.appendChild(externalLink);
          } else {
            fragment.appendChild(document.createTextNode(seg.content));
          }
        }
      } else if (seg.type === 'external' && url) {
        const externalLink = createExternalLinkElement(url);
        if (externalLink) {
          fragment.appendChild(externalLink);
        } else {
          fragment.appendChild(document.createTextNode(seg.content));
        }
      } else {
        const externalLink = url ? createExternalLinkElement(url) : null;
        if (externalLink) {
          fragment.appendChild(externalLink);
        } else {
          fragment.appendChild(document.createTextNode(seg.content));
        }
      }

      lastIndex = seg.index + seg.length;
    }

    // 添加剩余文本
    if (lastIndex < text.length) {
      fragment.appendChild(document.createTextNode(text.slice(lastIndex)));
    }

    node.replaceWith(fragment);
  }
};

const STATE_WIDGET_REGEX = /\[([^\]\|]+(?:\|[^\]\|]+)+)\]/g;
const STATE_WIDGET_TYPE = 'state';
const SPOILER_VISIBILITY_WIDGET_TYPE = 'spoiler_visibility';
const SPOILER_VISIBILITY_LOCKED = 'locked';
const SPOILER_VISIBILITY_PUBLIC = 'public';

type StateWidgetTextSegment = {
  node: Text;
  start: number;
  end: number;
  text: string;
};

type StateWidgetRange = {
  start: number;
  end: number;
  isMarkdownLink: boolean;
};

type StateWidgetRenderItem = {
  node: Text;
  from: number;
  to: number;
  keepText?: string;
  widgetRawIndex?: number;
};

type MessageWidgetEntry = {
  type: string;
  options: string[];
  index: number;
};

const parseMessageWidgetEntries = (raw: unknown): MessageWidgetEntry[] => {
  if (!raw) {
    return [];
  }
  let parsed: unknown = raw;
  if (typeof raw === 'string') {
    try {
      parsed = JSON.parse(raw);
    } catch {
      return [];
    }
  }
  if (!Array.isArray(parsed)) {
    return [];
  }
  return parsed
    .filter((entry) => entry && typeof entry === 'object')
    .map((entry: any) => ({
      type: String(entry.type || '').trim(),
      options: Array.isArray(entry.options) ? entry.options.map((opt: unknown) => String(opt ?? '')) : [],
      index: Number.isInteger(entry.index) ? entry.index : 0,
    }));
};

const collectStateWidgetTextSegments = (host: HTMLElement): StateWidgetTextSegment[] => {
  const walker = document.createTreeWalker(host, NodeFilter.SHOW_TEXT, null);
  const segments: StateWidgetTextSegment[] = [];
  let cursor = 0;
  let textNode: Text | null;

  while ((textNode = walker.nextNode() as Text | null)) {
    const parent = textNode.parentElement;
    if (parent?.closest('.state-text-widget, a')) {
      continue;
    }
    const text = textNode.textContent || '';
    if (!text) {
      continue;
    }
    const start = cursor;
    const end = start + text.length;
    segments.push({ node: textNode, start, end, text });
    cursor = end;
  }

  return segments;
};

const collectStateWidgetRanges = (fullText: string): StateWidgetRange[] => {
  const ranges: StateWidgetRange[] = [];
  STATE_WIDGET_REGEX.lastIndex = 0;
  let match: RegExpExecArray | null;
  while ((match = STATE_WIDGET_REGEX.exec(fullText)) !== null) {
    const start = match.index;
    const end = start + match[0].length;
    const isMarkdownLink = end < fullText.length && fullText[end] === '(';
    ranges.push({ start, end, isMarkdownLink });
  }
  return ranges;
};

const buildStateWidgetRenderMap = (
  segments: StateWidgetTextSegment[],
  ranges: StateWidgetRange[],
  stateWidgetRawIndexes: number[],
): Map<Text, StateWidgetRenderItem[]> => {
  const renderMap = new Map<Text, StateWidgetRenderItem[]>();
  const pushItem = (node: Text, item: StateWidgetRenderItem) => {
    const list = renderMap.get(node) || [];
    list.push(item);
    renderMap.set(node, list);
  };

  let widgetCounter = 0;
  for (const range of ranges) {
    const targetWidgetRawIndex = !range.isMarkdownLink && widgetCounter < stateWidgetRawIndexes.length
      ? stateWidgetRawIndexes[widgetCounter]
      : undefined;
    let widgetInserted = false;

    for (const seg of segments) {
      if (seg.end <= range.start || seg.start >= range.end) {
        continue;
      }
      const from = Math.max(seg.start, range.start) - seg.start;
      const to = Math.min(seg.end, range.end) - seg.start;
      if (from >= to) {
        continue;
      }
      if (range.isMarkdownLink) {
        const keepText = seg.text.slice(from, to);
        pushItem(seg.node, { node: seg.node, from, to, keepText });
        continue;
      }
      if (targetWidgetRawIndex === undefined) {
        const keepText = seg.text.slice(from, to);
        pushItem(seg.node, { node: seg.node, from, to, keepText });
        continue;
      }

      if (!widgetInserted && targetWidgetRawIndex !== undefined) {
        pushItem(seg.node, { node: seg.node, from, to, widgetRawIndex: targetWidgetRawIndex });
        widgetInserted = true;
      } else {
        // 非首段：删除匹配区间，避免跨节点重复插入 widget
        pushItem(seg.node, { node: seg.node, from, to, keepText: '' });
      }
    }

    if (!range.isMarkdownLink && targetWidgetRawIndex !== undefined) {
      widgetCounter++;
    }
  }

  return renderMap;
};

const atTokenRegexForPermission = /<at\s+id=(?:\\?"|')([^"'>]+)(?:\\?"|')(?:\s+name=(?:\\?"|')([^"']*)(?:\\?"|'))?\s*\/?\s*>/g;

const collectMentionIdsFromText = (content: string, output: Set<string>) => {
  atTokenRegexForPermission.lastIndex = 0;
  let match: RegExpExecArray | null;
  while ((match = atTokenRegexForPermission.exec(content)) !== null) {
    const id = String(match[1] || '').trim();
    if (id) {
      output.add(id);
    }
  }
};

const collectMentionIdsFromTipTapNode = (node: any, output: Set<string>) => {
  if (!node) {
    return;
  }

  if (typeof node.text === 'string' && node.text) {
    collectMentionIdsFromText(node.text, output);
  }

  if (node.type === 'mention' || node.type === 'satoriMention') {
    const id = String(node.attrs?.id || '').trim();
    if (id) {
      output.add(id);
    }
  }

  if (Array.isArray(node.content)) {
    node.content.forEach((child: any) => collectMentionIdsFromTipTapNode(child, output));
  }
};

const collectMentionIdsFromContent = (content: string) => {
  const output = new Set<string>();
  if (!content) {
    return output;
  }

  collectMentionIdsFromText(content, output);

  if (isTipTapJson(content)) {
    try {
      const json = JSON.parse(content);
      collectMentionIdsFromTipTapNode(json, output);
    } catch {
      // ignore
    }
  }

  return output;
};

const messageWidgetEntries = computed(() => parseMessageWidgetEntries((props.item as any)?.widgetData));
const spoilerVisibilityWidgetRawIndex = computed(() => (
  messageWidgetEntries.value.findIndex((entry) => entry.type === SPOILER_VISIBILITY_WIDGET_TYPE)
));
const spoilerVisibilityState = computed<'none' | 'locked' | 'public'>(() => {
  const widgetRawIndex = spoilerVisibilityWidgetRawIndex.value;
  if (widgetRawIndex < 0) {
    return 'none';
  }
  const entry = messageWidgetEntries.value[widgetRawIndex];
  if (!entry || entry.options.length === 0) {
    return 'locked';
  }
  const rawIndex = Number.isInteger(entry.index) ? entry.index : 0;
  const normalizedIndex = rawIndex < 0 || rawIndex >= entry.options.length ? 0 : rawIndex;
  const value = String(entry.options[normalizedIndex] || '').trim().toLowerCase();
  return value === SPOILER_VISIBILITY_PUBLIC ? 'public' : 'locked';
});
const isMessageSender = computed(() => Boolean(targetUserId.value) && targetUserId.value === user.info.id);
const localSpoilerExpanded = ref<boolean | null>(null);

const applySpoilerVisibilityToDom = () => {
  const host = messageContentRef.value;
  if (!host) {
    return;
  }
  const lifecycle = spoilerVisibilityState.value;
  if (lifecycle === 'none') {
    return;
  }
  const shouldReveal = lifecycle === 'public' && localSpoilerExpanded.value !== false;
  const spoilers = host.querySelectorAll<HTMLElement>('.tiptap-spoiler');
  spoilers.forEach((el) => {
    el.classList.toggle('is-revealed', shouldReveal);
  });
};

const processStateTextWidgets = () => {
  nextTick(() => {
    const host = messageContentRef.value;
    if (!host) return;
    const item = props.item as any;
    if (!item?.widgetData) return;
    const policy = resolveStateWidgetTextPolicy(item, item.content || '');
    if (!policy.allowParsing) {
      return;
    }

    const entries = parseMessageWidgetEntries(item.widgetData);
    if (!entries?.length) return;
    const stateWidgetRawIndexes = entries
      .map((entry, index) => (entry.type === STATE_WIDGET_TYPE ? index : -1))
      .filter((index) => index >= 0);
    if (!stateWidgetRawIndexes.length) {
      return;
    }

    // Permission pre-check
    const userId = user.info.id;
    const isSender = item.user?.id === userId || item.userId === userId || item.user_id === userId;
    const content = item.content || '';
    const mentionIds = collectMentionIdsFromContent(content);
    const hasMention = mentionIds.size > 0;
    const isMentioned = mentionIds.has(userId) || mentionIds.has('all');

    const worldId = chat.currentWorldId;
    const detail = worldId ? chat.worldDetailMap[worldId] : null;
    const memberRole = detail?.memberRole;
    const ownerId = detail?.world?.ownerId || (worldId ? chat.worldMap[worldId]?.ownerId : undefined);
    const isAdmin = memberRole === 'owner' || memberRole === 'admin' || ownerId === userId;

    const canDefaultInteract = !chat.observerMode;
    const canInteract = hasMention
      ? (isSender || isMentioned || isAdmin)
      : canDefaultInteract;

    const segments = collectStateWidgetTextSegments(host);
    if (!segments.length) {
      return;
    }

    const fullText = segments.map(seg => seg.text).join('');
    const ranges = collectStateWidgetRanges(fullText);
    if (!ranges.length) {
      return;
    }

    const renderMap = buildStateWidgetRenderMap(segments, ranges, stateWidgetRawIndexes);
    renderMap.forEach((items, node) => {
      const text = node.textContent || '';
      const fragment = document.createDocumentFragment();
      let lastIndex = 0;

      const sorted = items.slice().sort((a, b) => a.from - b.from || a.to - b.to);
      for (const renderItem of sorted) {
        if (renderItem.from > lastIndex) {
          fragment.appendChild(document.createTextNode(text.slice(lastIndex, renderItem.from)));
        }

        if (renderItem.keepText !== undefined) {
          if (renderItem.keepText) {
            fragment.appendChild(document.createTextNode(renderItem.keepText));
          }
          lastIndex = renderItem.to;
          continue;
        }

        const widgetIdx = renderItem.widgetRawIndex;
        if (widgetIdx === undefined || widgetIdx >= entries.length) {
          fragment.appendChild(document.createTextNode(text.slice(renderItem.from, renderItem.to)));
          lastIndex = renderItem.to;
          continue;
        }

        const entry = entries[widgetIdx];
        if (entry.type !== STATE_WIDGET_TYPE) {
          fragment.appendChild(document.createTextNode(text.slice(renderItem.from, renderItem.to)));
          lastIndex = renderItem.to;
          continue;
        }

        const span = document.createElement('span');
        span.className = 'state-text-widget' + (canInteract ? ' state-text-widget--active' : '');
        span.dataset.widgetIndex = String(widgetIdx);
        const currentIndex = entry.index ?? 0;
        span.textContent = entry.options[currentIndex] || entry.options[0] || '';

        if (canInteract) {
          const msgId = item.id;
          const wIdx = widgetIdx;
          span.addEventListener('click', (e) => {
            e.preventDefault();
            e.stopPropagation();
            chat.interactWithWidget(msgId, wIdx);
          });
        }

        fragment.appendChild(span);
        lastIndex = renderItem.to;
      }

      if (lastIndex < text.length) {
        fragment.appendChild(document.createTextNode(text.slice(lastIndex)));
      }
      node.replaceWith(fragment);
    });
  });
};

const handleMessageLinkClick = async (info: { worldId: string; channelId: string; messageId?: string; discussionId?: string; isCurrentWorld: boolean }) => {
  const discussionStore = info.discussionId ? useChannelDiscussionStore() : null;
  // 讨论区只在主界面打开：分屏窗格交给主界面处理，不切换窗格自身的频道。
  if (discussionStore && info.discussionId && discussionStore.hostMode !== 'self') {
    if (!discussionStore.openDiscussion(info.discussionId)) message.info('请在主界面中打开讨论区');
    return;
  }
  try {
    await navigateToMessageTarget(chat, {
      worldId: info.worldId,
      channelId: info.channelId,
      messageId: info.messageId,
    });
    if (discussionStore && info.discussionId) {
      await nextTick();
      discussionStore.openDiscussion(info.discussionId);
    }
  } catch (error: any) {
    message.error(error?.message || '跳转失败');
  }
};

const handleStickyNoteEmbedClick = async (info: StickyNoteEmbedLinkParams) => {
  if (!info.worldId || !info.channelId || !info.noteId) {
    return;
  }

  if (chat.currentWorldId !== info.worldId || chat.curChannel?.id !== info.channelId) {
    message.warning('仅支持当前频道便签链接');
    return;
  }

  await nextTick();
  if (stickyNoteStore.currentChannelId !== info.channelId || !stickyNoteStore.notes[info.noteId]) {
    await stickyNoteStore.loadChannelNotes(info.channelId);
  }

  const targetNote = stickyNoteStore.notes[info.noteId];
  if (!targetNote) {
    message.warning('便签不存在或无权限访问');
    return;
  }

  stickyNoteStore.setVisible(true);
  stickyNoteStore.openNote(info.noteId);
  chatEvent.emit('sticky-note-highlight' as any, { noteId: info.noteId, ttlMs: 3000 } as any);
};

const copyStickyNoteEmbedLinkFromCard = async (rawLink: string) => {
  if (!rawLink) {
    return;
  }
  const copied = await copyTextWithFallback(rawLink);
  if (copied) {
    message.success('便签链接已复制');
    return;
  }
  message.error('复制失败');
};

const openContextMenu = (point: { x: number, y: number }, item: any) => {
  if (imageResizeMode.value) {
    return;
  }
  chat.avatarMenu.show = false;
  chat.messageMenu.optionsComponent.x = point.x;
  chat.messageMenu.optionsComponent.y = point.y;
  chat.messageMenu.item = item;
  chat.messageMenu.hasImage = hasImage.value;
  chat.messageMenu.show = true;
};

const onContextMenu = (e: MouseEvent, item: any) => {
  if (isMobileUa && swipeReply.blocksLongPress()) {
    e.preventDefault();
    return;
  }
  if (props.readonly) {
    return;
  }
  e.preventDefault();
  if (imageResizeMode.value) {
    e.stopPropagation();
    return;
  }
  openContextMenu({ x: e.clientX, y: e.clientY }, item);
};

const onMessageLongPress = (event: PointerEvent | MouseEvent | TouchEvent, item: any) => {
  if (imageResizeMode.value) {
    event.preventDefault?.();
    return;
  }
  const resolvePoint = (): { x: number, y: number } => {
    if ('clientX' in event && typeof event.clientX === 'number') {
      return { x: event.clientX, y: event.clientY };
    }
    if ('touches' in event && event.touches?.length) {
      const touch = event.touches[0];
      return { x: touch.clientX, y: touch.clientY };
    }
    const rect = messageContentRef.value?.getBoundingClientRect();
    if (rect) {
      return {
        x: rect.left + rect.width / 2,
        y: rect.top + rect.height / 2,
      };
    }
    return { x: 0, y: 0 };
  };

  openContextMenu(resolvePoint(), item);
};

const message = useMessage()
let avatarClickTimer: ReturnType<typeof setTimeout> | null = null;

const handleQuoteClick = () => {
  if (props.readonly) {
    return;
  }
  const quote = quoteItem.value as any;
  if (!quote?.id) {
    message.warning('未找到要跳转的消息');
    return;
  }
  const createdAt = quote.createdAt ?? quote.created_at;
  const displayOrder = quote.displayOrder ?? quote.display_order;
  chatEvent.emit('search-jump', {
    messageId: quote.id,
    createdAt,
    displayOrder,
  });
};

const getAvatarMenuPoint = (event: MouseEvent) => {
  const target = event.currentTarget as HTMLElement | null;
  if (target) {
    const rect = target.getBoundingClientRect();
    return {
      x: rect.right + 4,
      y: rect.top,
    };
  }
  return { x: event.clientX, y: event.clientY };
};

const doAvatarClick = (e: MouseEvent) => {
  if (isMobileUa) {
    return;
  }
  if (avatarClickTimer) {
    clearTimeout(avatarClickTimer);
    avatarClickTimer = null;
  }
  const point = getAvatarMenuPoint(e);
  avatarClickTimer = setTimeout(() => {
    chat.avatarMenu.optionsComponent.x = point.x;
    chat.avatarMenu.optionsComponent.y = point.y;
    chat.avatarMenu.item = props.item as any;
    chat.avatarMenu.show = true;
    emit('avatar-click')
  }, 320);
}

const preventAvatarNativeMenu = (event: Event) => {
  if (!isMobileUa) {
    return;
  }
  event.preventDefault();
  event.stopPropagation();
};

const handleEditClick = (e: MouseEvent) => {
  e.stopPropagation();
  if (!canEdit.value) {
    return;
  }
  emit('edit', props.item);
}

const handleRevokedReedit = (e: MouseEvent | KeyboardEvent) => {
  e.stopPropagation();
  if (!canReeditRevoked.value || !props.item) {
    return;
  }
  if (isMobileUa && !revokedReeditExpanded.value) {
    revokedReeditExpanded.value = true;
    return;
  }
  emit('reedit-revoked', props.item);
}

const handleEditSave = (e: MouseEvent) => {
  e.stopPropagation();
  if (props.editSaving) {
    return;
  }
  emit('edit-save', props.item);
}

const handleEditCancel = (e: MouseEvent) => {
  e.stopPropagation();
  emit('edit-cancel', props.item);
}

const handleSelectToggle = (e: MouseEvent) => {
  e.stopPropagation();
  handleMessageClick(e);
};

// Handle click on message block in multi-select mode
const handleMessageClick = (e: MouseEvent) => {
  if (!effectiveMultiSelectMode.value || !props.item?.id) return;

  if (relocateModeActive.value) {
    if (chat.isRelocateSourceMessage(props.item.id)) {
      return;
    }
    emit('relocate-target-pick', props.item.id);
    return;
  }
  
  // If in range mode, use range selection
  if (chat.multiSelect?.rangeModeEnabled) {
    // Use allMessageIds prop if available, otherwise emit for parent handling
    if (props.allMessageIds.length > 0) {
      chat.handleRangeClick(props.item.id, props.allMessageIds);
    } else {
      emit('range-click', props.item.id);
    }
    return;
  }
  
  // Otherwise toggle selection
  chat.toggleMessageSelection(props.item.id);
  emit('toggle-select', props.item?.id);
};

const handleAvatarLongpress = () => {
  if (isMobileUa) {
    return;
  }
  emit('avatar-longpress');
};

let avatarViewer: Viewer | null = null;
const doAvatarDblClick = (e: MouseEvent) => {
  if (isMobileUa) return;
  if (avatarClickTimer) {
    clearTimeout(avatarClickTimer);
    avatarClickTimer = null;
  }
  e.preventDefault();
  e.stopPropagation();
  chat.avatarMenu.show = false;
  const avatarUrl = displayAvatar.value || (useTextAvatarFallback.value ? '' : (props.item?.member?.avatar || props.item?.user?.avatar));
  if (!avatarUrl) return;

  const resolvedUrl = resolveAttachmentUrl(avatarUrl) || avatarUrl;

  const tempImg = document.createElement('img');
  tempImg.src = resolvedUrl;
  tempImg.style.display = 'none';
  document.body.appendChild(tempImg);

  if (avatarViewer) {
    avatarViewer.destroy();
    avatarViewer = null;
  }

  avatarViewer = new Viewer(tempImg, {
    navbar: false,
    title: false,
    toolbar: {
      zoomIn: true,
      zoomOut: true,
      oneToOne: true,
      reset: true,
      prev: false,
      play: false,
      next: false,
      rotateLeft: true,
      rotateRight: true,
      flipHorizontal: false,
      flipVertical: false,
    },
    tooltip: true,
    movable: true,
    zoomable: true,
    rotatable: true,
    transition: true,
    fullscreen: true,
    keyboard: true,
    zIndex: 3000,
    hidden: () => {
      tempImg.remove();
      if (avatarViewer) {
        avatarViewer.destroy();
        avatarViewer = null;
      }
    },
  });

  avatarViewer.show();
};

watch(
  () => ({
    messageId: String((props.item as any)?.id || ''),
    lifecycle: spoilerVisibilityState.value,
  }),
  (next, prev) => {
    if (!prev || next.messageId !== prev.messageId) {
      if (next.lifecycle === 'public') {
        localSpoilerExpanded.value = true;
      } else if (next.lifecycle === 'locked') {
        localSpoilerExpanded.value = false;
      } else {
        localSpoilerExpanded.value = null;
      }
    } else if (next.lifecycle === 'locked') {
      localSpoilerExpanded.value = false;
    } else if (next.lifecycle === 'public' && prev.lifecycle !== 'public') {
      localSpoilerExpanded.value = true;
    } else if (next.lifecycle === 'none') {
      localSpoilerExpanded.value = null;
    }
    nextTick(() => {
      applySpoilerVisibilityToDom();
    });
  },
  { immediate: true },
);

watch(() => localSpoilerExpanded.value, () => {
  nextTick(() => {
    applySpoilerVisibilityToDom();
  });
});

onMounted(() => {
  stopMessageLongPress = onLongPress(
    messageContentRef,
    (event) => {
      if (!isMobileUa) {
        return;
      }
      if (props.readonly || !swipeReply.claimLongPress()) {
        return;
      }
      const isTouchEvent =
        ('touches' in event) ||
        ('pointerType' in event && event.pointerType === 'touch');
      if (isTouchEvent) {
        event.preventDefault?.();
      }
      onMessageLongPress(event, props.item);
    }
  );

  applyDiceTone();
  ensureImageViewer();
  syncBotBadgeHostBackgroundColor();
  void ensureMessageImageLayoutsLoaded();
  void applyImageLayoutToDom();
  processMessageLinks();
  processStateTextWidgets();
  applySpoilerVisibilityToDom();

  timestampInterval = setInterval(() => {
    timestampTicker.value = Date.now();
  }, 10000);

  // Setup lazy rendering observer
  setupVisibilityObserver()
  void applyKeywordHighlights()

  // Mobile: listen for global clicks to hide timestamp
  if (isMobileUa) {
    document.addEventListener('click', handleGlobalClickForTimestamp, true);
  }
  chatEvent.on('message-image-resize-enter' as any, handleImageResizeEnterRequest as any);
  window.addEventListener('pointermove', handleImageResizePointerMove, true);
  window.addEventListener('pointerup', handleMessageIFormPointerUp, true);
  window.addEventListener('mouseup', handleMessageIFormPointerUp, true);
  window.addEventListener('pointercancel', resetMessageIFormPointerState, true);
  window.addEventListener('blur', resetMessageIFormPointerState);
})

onUpdated(syncBotBadgeHostBackgroundColor);

watch([displayContent, () => props.tone], () => {
  ensureMessageLinkChannelsLoaded(displayContent.value);
  applyDiceTone();
  ensureImageViewer();
  void ensureMessageImageLayoutsLoaded();
  void applyImageLayoutToDom();
  processMessageLinks();
  processStateTextWidgets();
  applySpoilerVisibilityToDom();
  resetMessageIFormSyncBaseline();
  nextTick(() => {
    setupMessageIFormResizeSync();
  });
}, { immediate: true });

watch(
  () => JSON.stringify({
    currentWorldId: chat.currentWorldId,
    worldNames: Object.fromEntries(Object.entries(chat.worldMap || {}).map(([id, item]) => [id, item?.name || ''])),
    channelTreeReady: chat.channelTreeReady,
  }),
  () => {
    processMessageLinks();
  },
);

watch(() => (props.item as any)?.widgetData, (newData) => {
  nextTick(() => {
    const host = messageContentRef.value;
    if (!host || !newData) {
      applySpoilerVisibilityToDom();
      return;
    }
    const entries = parseMessageWidgetEntries(newData);
    if (!entries?.length) return;
    const spans = host.querySelectorAll<HTMLSpanElement>('.state-text-widget');
    spans.forEach((span) => {
      const idx = parseInt(span.dataset.widgetIndex || '', 10);
      if (isNaN(idx) || idx >= entries.length) return;
      const entry = entries[idx];
      if (entry.type !== STATE_WIDGET_TYPE) return;
      const currentIndex = entry.index ?? 0;
      span.textContent = entry.options[currentIndex] || entry.options[0] || '';
    });
    applySpoilerVisibilityToDom();
  });
});

watch(() => otherEditingPreview.value?.previewHtml, () => {
  applyDiceTone();
  ensureImageViewer();
  void applyImageLayoutToDom();
});

watch(() => props.item?.content, async () => {
  await nextTick();
  void preloadPlatformFontsFromDom(messageContentRef.value).catch((error) => {
    console.warn('消息平台字体预加载失败', error);
  });
});

onMounted(() => {
  void nextTick(() => preloadPlatformFontsFromDom(messageContentRef.value));
});

watch(
  [
    () => compiledKeywords.value,
    () => displayStore.settings.worldKeywordHighlightEnabled,
    () => displayStore.settings.worldKeywordUnderlineOnly,
    () => displayStore.settings.worldKeywordTooltipEnabled,
    () => displayStore.settings.worldKeywordTooltipHoverEnabled,
    () => displayStore.settings.worldKeywordTooltipClickEnabled,
    () => displayStore.settings.worldKeywordDeduplicateEnabled,
    () => displayStore.settings.worldKeywordTooltipTextIndent,
    () => displayContent.value,
    () => shortcutMessageActionRules.value,
  ],
  () => {
    // Recreate tooltip instance when settings change
    keywordTooltipInstance.destroy()
    keywordTooltipInstance = createKeywordTooltip(keywordTooltipResolver, {
      level: 0,
      compiledKeywords: compiledKeywords.value,
      onKeywordDoubleInvoke: props.worldKeywordEditable ? handleKeywordQuickEdit : undefined,
      underlineOnly: keywordUnderlineOnly.value,
      textIndent: displayStore.settings.worldKeywordTooltipTextIndent,
      interaction: keywordTooltipInteractionPolicy.value,
      candidateLoader: loadKeywordConflictCandidates,
    })
    void applyKeywordHighlights()
  },
  { flush: 'post' },
)

onBeforeUnmount(() => {
  if (imageResizeMode.value) emitImageResizeState(false);
  if (stopMessageLongPress) {
    stopMessageLongPress();
    stopMessageLongPress = null;
  }
  clearHoverTimer();
  if (timestampInterval) {
    clearInterval(timestampInterval);
    timestampInterval = null;
  }
  // Cleanup visibility observer
  if (keywordObserver) {
    keywordObserver.disconnect();
    keywordObserver = null;
  }
  // Mobile: remove global click listener
  if (isMobileUa) {
    document.removeEventListener('click', handleGlobalClickForTimestamp, true);
  }
  chatEvent.off('message-image-resize-enter' as any, handleImageResizeEnterRequest as any);
  window.removeEventListener('pointermove', handleImageResizePointerMove, true);
  window.removeEventListener('pointerup', handleMessageIFormPointerUp, true);
  window.removeEventListener('mouseup', handleMessageIFormPointerUp, true);
  window.removeEventListener('pointercancel', resetMessageIFormPointerState, true);
  window.removeEventListener('blur', resetMessageIFormPointerState);
  cleanupMessageIFormResizeSync();
  clearImageResizePointerState();
  destroyImageViewer();
  destroyDetachedSmartLinkViewer();
  keywordTooltipInstance.hideAll()
  keywordTooltipInstance.destroy()
});

const nick = computed(() => {
  // 仅编辑自己的消息时，才使用本地编辑预览覆盖角色名称
  if (shouldUseSelfPreviewIdentity.value && selfEditingPreview.value?.displayName) {
    return selfEditingPreview.value.displayName;
  }
  if (otherEditingPreview.value?.displayName) {
    return otherEditingPreview.value.displayName;
  }
  if (props.item?.identity?.displayName) {
    return props.item.identity.displayName;
  }
  // 检查后端直接设置的 sender_identity_name（导入的消息）
  if (props.item?.sender_identity_name) {
    return props.item.sender_identity_name;
  }
  if (props.item?.sender_member_name) {
    return props.item.sender_member_name;
  }
  return props.item?.member?.nick || props.item?.user?.name || '未知';
});

// 仅编辑自己的消息时，才使用本地编辑预览覆盖头像
const displayAvatar = computed(() => {
  if (shouldUseSelfPreviewIdentity.value) {
    return selfEditingPreview.value?.avatar || '';
  }
  if (otherEditingPreview.value && (otherEditingPreview.value.avatar || otherEditingPreview.value.avatarTextStyle)) {
    return otherEditingPreview.value.avatar;
  }
  if (avatarTextStyle.value) return '';
  return props.avatar;
});

const displayAvatarDecorations = computed(() => {
  if (shouldUseSelfPreviewIdentity.value) {
    return normalizeAvatarDecorations(selfEditingPreview.value?.avatarDecorations);
  }
  if (otherEditingPreview.value) {
    return normalizeAvatarDecorations(otherEditingPreview.value.avatarDecorations);
  }
  const raw = props.item as any;
  const snapshotDecorations = normalizeAvatarDecorations(
    raw?.identity?.avatarDecorations || raw?.sender_identity_decoration,
    raw?.identity?.avatarDecoration || null,
  );
  if (snapshotDecorations.length > 0) {
    return snapshotDecorations;
  }
  const channelId = String(raw?.channel?.id || chat.curChannel?.id || '').trim();
  const identityId = String(
    raw?.identity?.id
    || raw?.sender_identity_id
    || raw?.senderRoleId
    || raw?.sender_role_id
    || '',
  ).trim();
  if (!channelId || !identityId) {
    return snapshotDecorations;
  }
  const liveIdentity = (chat.channelIdentities[channelId] || []).find((item) => item.id === identityId);
  return normalizeAvatarDecorations(liveIdentity?.avatarDecorations, liveIdentity?.avatarDecoration || null);
});

const avatarTextStyle = computed(() => {
  if (shouldUseSelfPreviewIdentity.value) return normalizeAvatarTextStyle(selfEditingPreview.value?.avatarTextStyle);
  if (otherEditingPreview.value) return normalizeAvatarTextStyle(otherEditingPreview.value.avatarTextStyle);
  const item = props.item as any;
  return normalizeAvatarTextStyle(item?.identity?.avatarTextStyle ?? item?.sender_identity_avatar_text_style ?? item?.senderIdentityAvatarTextStyle);
});

const avatarTextAccentColor = computed(() => {
  if (!avatarTextStyle.value) return undefined;
  if (shouldUseSelfPreviewIdentity.value) return selfEditingPreview.value?.color || '';
  if (otherEditingPreview.value) return otherEditingPreview.value.color || '';
  return props.item?.identity?.color || props.item?.sender_identity_color || '';
});

const useTextAvatarFallback = computed(() => {
  if (avatarTextStyle.value) return true;
  if (shouldUseSelfPreviewIdentity.value) {
    return Boolean(selfEditingPreview.value?.isTemporary);
  }
  if (otherEditingPreview.value) {
    return Boolean(otherEditingPreview.value.isTemporary);
  }
  return Boolean(
    (props.item as any)?.identity?.isTemporary
    ?? (props.item as any)?.sender_identity_is_temporary,
  );
});

const avatarFallbackText = computed(() => (
  (shouldUseSelfPreviewIdentity.value ? selfEditingPreview.value?.displayName : otherEditingPreview.value?.displayName)
  || (!avatarTextStyle.value ? props.username : '')
  || (props.item as any)?.identity?.displayName
  || (props.item as any)?.sender_identity_name
  || props.username
  || props.item?.sender_member_name
  || props.item?.member?.nick
  || props.item?.user?.nick
  || props.item?.user?.name
  || '匿'
));

const messageReactions = computed(() => {
  if (!props.item?.id) {
    return [];
  }
  return chat.getMessageReactions(props.item.id);
});

const handleReactionToggle = async (emoji: string) => {
  if (props.readonly || !props.item?.id) return;
  const reaction = messageReactions.value.find((item) => item.emoji === emoji);
  if (reaction?.meReacted) {
    await chat.removeReaction(props.item.id, emoji);
  } else {
    await chat.addReaction(props.item.id, emoji);
  }
};

const nameColor = computed(() => {
  if (shouldUseSelfPreviewIdentity.value && selfEditingPreview.value?.color) {
    return selfEditingPreview.value.color;
  }
  if (otherEditingPreview.value?.color) return otherEditingPreview.value.color;
  return props.item?.identity?.color || props.item?.sender_identity_color || props.identityColor || '';
});

// 聊天装扮只读取消息快照（或编辑 / 输入预览携带的装扮），不回退到角色的实时配置，
// 保证历史消息始终按发送时的样子显示；本地关闭装扮只影响渲染。
const chatSkinSnapshot = computed(() => {
  const preview = shouldUseSelfPreviewIdentity.value ? selfEditingPreview.value : otherEditingPreview.value;
  return resolvePreviewChatSkin(props.item, preview?.chatSkin, displayStore.settings.chatSkinEnabled);
});

const chatSkinRender = computed(() => buildChatSkinRenderWithAssets(chatSkinSnapshot.value, {
  layout: props.layout,
  tone: props.tone,
  isSelf: props.isSelf,
  palette: displayStore.palette,
  whisper: Boolean(props.item?.isWhisper),
}));

const chatItemSkinClass = computed(() => chatSkinRender.value?.rootClass || []);
const chatItemSkinStyle = computed(() => chatSkinRender.value?.rootStyle);
const chatItemSkinAttrs = computed(() => chatSkinRender.value?.rootAttrs || {});
const contentSkinStyle = computed(() => chatSkinRender.value?.contentStyle);
const nameInlineStyle = computed(() => {
  const skinName = chatSkinRender.value?.nameStyle;
  if (skinName && Object.keys(skinName).length) {
    return nameColor.value && !skinName.color ? { color: nameColor.value, ...skinName } : skinName;
  }
  return nameColor.value ? { color: nameColor.value } : undefined;
});
const chatSkinLayers = computed(() => chatSkinRender.value?.layers || []);

const botBadgeStyleValue = computed<BotBadgeStyle>(() => displayStore.settings.botBadgeStyle || 'solidBlue');

const shouldShowBotBadgeBeforeName = computed(() => (
  isBotMessageItem(props.item) && botBadgeStyleValue.value === 'dice'
));

const shouldShowBotBadgeAfterName = computed(() => (
  isBotMessageItem(props.item) && botBadgeStyleValue.value !== 'dice'
));

const botBadgeText = computed(() => (botBadgeStyleValue.value === 'dice' ? '🎲' : 'BOT'));

const botBadgeClass = computed(() => [
  'chat-item__bot-tag',
  `chat-item__bot-tag--${botBadgeStyleValue.value}`,
]);

const botBadgeInlineStyle = computed<Record<string, string>>(() => {
  const style = botBadgeStyleValue.value;
  if (style === 'solidTone') {
    return resolveIdentityMetaStyle({
      enabled: displayStore.settings.characterCardBadgeAutoContrastEnabled,
      kind: 'badge',
      identityColor: nameColor.value,
      backgroundColor: botBadgeHostBackgroundColor.value,
    }).style;
  }
  if (style === 'outline') {
    return resolveIdentityMetaOutlineStyle({
      enabled: displayStore.settings.characterCardBadgeAutoContrastEnabled,
      identityColor: nameColor.value,
      backgroundColor: botBadgeHostBackgroundColor.value,
    }).style;
  }
  if (style === 'dice' && nameColor.value) {
    return { color: nameColor.value };
  }
  return {};
});

function syncBotBadgeHostBackgroundColor() {
  const nextColor = resolveIdentityMetaHostBackground(botBadgeRef.value);
  if (botBadgeHostBackgroundColor.value !== nextColor) {
    botBadgeHostBackgroundColor.value = nextColor;
  }
}

const senderIdentityId = computed(() => props.item?.identity?.id || props.item?.sender_identity_id || props.item?.senderIdentityId || '');

type MessageSendStatus = 'sending' | 'sent' | 'failed';

const messageSendStatus = computed<MessageSendStatus>(() => {
  const rawStatus = String((props.item as any)?.sendStatus || '').toLowerCase();
  if (rawStatus === 'sending' || rawStatus === 'failed' || rawStatus === 'sent') {
    return rawStatus as MessageSendStatus;
  }
  if ((props.item as any)?.failed === true) {
    return 'failed';
  }
  return 'sent';
});

const messageSendErrorReason = computed(() => {
  const raw = (props.item as any)?.sendErrorReason;
  const normalized = typeof raw === 'string' ? raw.trim() : '';
  return normalized || '发送失败，点击重试';
});

const showSendingIndicator = computed(() => (
  props.isSelf
  && messageSendStatus.value === 'sending'
  && (props.item as any)?.showSendIndicator === true
));
const canRetrySend = computed(() => props.isSelf && messageSendStatus.value === 'failed');

// 讨论区摘要只在普通群聊频道的已发送消息下展示；讨论区内与私聊不再发起讨论区。
const discussionChipChannelId = computed(() => {
  const channel = chat.curChannel as SChannel | null | undefined;
  const channelId = String(channel?.id || '');
  if (!props.item?.id || props.readonly || messageSendStatus.value !== 'sent') return '';
  if (!channelId || channelId.length >= 30 || channel?.discussionParentId) return '';
  if (chat.observerMode || chat.isObserver) return '';
  return channelId;
});
const shouldAutoplayPerformance = computed(() => {
  return shouldAutoplayPerformanceMessage(
    props.item?.createdAt,
    props.isSelf,
    messageSendStatus.value,
  );
});

const handleRetrySend = () => {
  if (!canRetrySend.value || !props.item) {
    return;
  }
  emit('retry-send', props.item);
};

const swipeReplyEnabled = computed(() => Boolean(
  displayStore.settings.mobileSwipeToReplyEnabled
  && !props.readonly && !props.swipeReplyDisabled
  && !chat.observerMode && !chat.isObserver && !chat.observerWorldId
  && !effectiveMultiSelectMode.value && !relocateModeActive.value
  && !chat.editing && !props.editingPreview && !props.editSaving
  && !imageResizeMode.value && !chat.messageMenu.show && !chat.avatarMenu.show
  && chat.curChannel?.id && props.item?.id && messageSendStatus.value === 'sent'
  && !props.item?.is_deleted && !props.item?.isDeleted
  && !props.item?.is_revoked && !props.item?.isRevoked
  && currentMessageChannelId.value === chat.curChannel.id
));
const swipeReplyContext = computed(() => [
  chat.currentWorldId, chat.curChannel?.id, currentMessageChannelId.value, props.item, props.item?.id,
  props.content, props.item?.content, props.item?.updatedAt, props.item?.editCount,
]);
const swipeReply = useMessageSwipeReply(messageContentRef, {
  enabled: () => swipeReplyEnabled.value,
  context: () => swipeReplyContext.value,
  reply: () => { void chat.setReplayTo(props.item); },
});
const { progress: swipeReplyProgress, ready: swipeReplyReady } = swipeReply;

</script>

<template>
  <div v-if="item?.is_deleted" class="py-4 text-center text-gray-400">一条消息已被删除</div>
  <div
    v-else-if="item?.is_revoked"
    class="chat-item-revoked"
    :class="[
      `chat-item-revoked--${props.layout}`,
      { 'chat-item-revoked--body-only': props.bodyOnly },
    ]"
  >
    <div class="chat-item-revoked__line-wrap">
      <button
        ref="revokedTriggerRef"
        type="button"
        class="chat-item-revoked__trigger"
        :class="{
          'chat-item-revoked__trigger--disabled': !canReeditRevoked,
          'chat-item-revoked__trigger--expanded': revokedReeditExpanded,
        }"
        :aria-label="revokedReeditLabel"
        :aria-disabled="!canReeditRevoked"
        :title="revokedReeditLabel"
        @click="handleRevokedReedit"
      >
        <span class="chat-item-revoked__line" aria-hidden="true"></span>
        <span class="chat-item-revoked__label">{{ revokedReeditLabel }}</span>
      </button>
    </div>
  </div>
  <div
    v-else
    ref="chatItemRef"
    :id="item?.id"
    class="chat-item"
    :class="[
      { 'is-rtl': props.isRtl },
      { 'is-editing': isEditing },
      `chat-item--${props.tone}`,
      `chat-item--layout-${props.layout}`,
      { 'chat-item--self': props.isSelf },
      { 'chat-item--merged': props.isMerged },
      { 'chat-item--body-only': props.bodyOnly },
      { 'chat-item--multiselect': effectiveMultiSelectMode },
      { 'chat-item--selected': effectiveIsSelected },
      { 'chat-item--relocate-target': effectiveIsRelocateTarget },
      chatItemSkinClass,
    ]"
    :style="chatItemSkinStyle"
    v-bind="chatItemSkinAttrs"
    @mouseenter="handleTimestampHoverStart"
    @mouseleave="handleTimestampHoverEnd"
    @click="handleMobileTimestampTap"
  >
    <ChatSkinLayers v-if="chatSkinRender?.layout === 'compact' && chatSkinLayers.length" :layers="chatSkinLayers" />
    <!-- Multi-select checkbox -->
    <div
      v-if="effectiveMultiSelectMode"
      class="chat-item__select-checkbox"
      @click.stop="handleSelectToggle"
    >
      <n-checkbox :checked="effectiveIsSelected" />
    </div>
    <div
      v-if="props.showAvatar"
      class="chat-item__avatar"
      :class="{ 'chat-item__avatar--hidden': props.hideAvatar }"
      @contextmenu="preventAvatarNativeMenu"
    >
      <UserAvatarDecoration
        :src="displayAvatar"
        :border="false"
        :decorations="displayAvatarDecorations"
        :use-text-fallback="useTextAvatarFallback"
        :text-fallback-style="avatarTextStyle"
        :text-fallback-accent-color="avatarTextAccentColor"
        :fallback-text="avatarFallbackText"
        @longpress="handleAvatarLongpress"
        @click="doAvatarClick"
        @dblclick="doAvatarDblClick"
      />
    </div>
    <!-- <img class="rounded-md w-12 h-12 border-gray-500 border" :src="props.avatar" /> -->
    <!-- <n-avatar :src="imgAvatar" size="large" bordered>海豹</n-avatar> -->
    <div class="right" :class="{ 'right--hidden-header': !props.showHeader || props.bodyOnly }">
      <span class="title" v-if="props.showHeader && !props.bodyOnly">
        <!-- 右侧 -->
        <n-popover trigger="hover" placement="bottom" v-if="props.isRtl && timestampShouldRender">
          <template #trigger>
            <span class="time">{{ inlineTimestampText }}</span>
          </template>
          <span>{{ tooltipTimestampText }}</span>
        </n-popover>
        <template v-if="props.isRtl">
          <span
            v-if="shouldShowBotBadgeBeforeName"
            ref="botBadgeRef"
            :class="botBadgeClass"
            :style="botBadgeInlineStyle"
          >{{ botBadgeText }}</span>
          <span class="name" :style="nameInlineStyle">{{ nick }}</span>
          <span
            v-if="shouldShowBotBadgeAfterName"
            ref="botBadgeRef"
            :class="botBadgeClass"
            :style="botBadgeInlineStyle"
          >{{ botBadgeText }}</span>
          <span
            v-if="showSendingIndicator"
            class="chat-item__send-status chat-item__send-status--sending"
            aria-label="发送中"
            title="发送中"
          >
            <span class="chat-item__send-spinner"></span>
          </span>
          <n-tooltip v-else-if="canRetrySend" trigger="hover">
            <template #trigger>
              <button
                type="button"
                class="chat-item__send-status chat-item__send-status--failed"
                aria-label="发送失败，点击重试"
                @click.stop="handleRetrySend"
              >!</button>
            </template>
            {{ messageSendErrorReason }}
          </n-tooltip>
          <IdentityMetaInlineRow
            :identity-id="senderIdentityId"
            :identity-color="nameColor"
            :channel-id="chat.curChannel?.id || ''"
            :message-tone="props.tone"
          />
        </template>

        <template v-else>
          <span
            v-if="shouldShowBotBadgeBeforeName"
            ref="botBadgeRef"
            :class="botBadgeClass"
            :style="botBadgeInlineStyle"
          >{{ botBadgeText }}</span>
          <span class="name" :style="nameInlineStyle">{{ nick }}</span>
          <span
            v-if="shouldShowBotBadgeAfterName"
            ref="botBadgeRef"
            :class="botBadgeClass"
            :style="botBadgeInlineStyle"
          >{{ botBadgeText }}</span>
          <span
            v-if="showSendingIndicator"
            class="chat-item__send-status chat-item__send-status--sending"
            aria-label="发送中"
            title="发送中"
          >
            <span class="chat-item__send-spinner"></span>
          </span>
          <n-tooltip v-else-if="canRetrySend" trigger="hover">
            <template #trigger>
              <button
                type="button"
                class="chat-item__send-status chat-item__send-status--failed"
                aria-label="发送失败，点击重试"
                @click.stop="handleRetrySend"
              >!</button>
            </template>
            {{ messageSendErrorReason }}
          </n-tooltip>
          <IdentityMetaInlineRow
            :identity-id="senderIdentityId"
            :identity-color="nameColor"
            :channel-id="chat.curChannel?.id || ''"
            :message-tone="props.tone"
          />
        </template>
        <n-popover trigger="hover" placement="bottom" v-if="!props.isRtl && timestampShouldRender">
          <template #trigger>
            <span class="time">{{ inlineTimestampText }}</span>
          </template>
          <span>{{ tooltipTimestampText }}</span>
        </n-popover>

        <!-- <span v-if="props.isRtl" class="time">{{ inlineTimestampText }}</span> -->
        <n-popover trigger="hover" placement="bottom" v-if="props.item?.isEdited">
          <template #trigger>
            <span class="edited-label">(已编辑)</span>
          </template>
          <div>
            <span v-if="props.item?.editedByUserName">由 {{ props.item.editedByUserName }} 编辑</span>
            <span v-if="editedTimeText2">{{ props.item?.editedByUserName ? '于' : '编辑于' }} {{ editedTimeText2 }}</span>
            <span v-else-if="!props.item?.editedByUserName">编辑时间未知</span>
          </div>
        </n-popover>
      </span>
      <div class="content typo relative" ref="messageContentRef" @contextmenu="onContextMenu($event, item)" @dblclick="handleContentDblclick" @click="handleContentClick" @pointerdown="handleMessageIFormPointerDown" @mousedown="handleMessageIFormPointerDown"
        :class="contentClassList"
        :style="contentSkinStyle">
        <ChatSkinLayers v-if="chatSkinRender?.layout === 'bubble' && chatSkinLayers.length" :layers="chatSkinLayers" />
        <span
          class="message-swipe-reply-indicator"
          :class="{ 'message-swipe-reply-indicator--ready': swipeReplyReady }"
          :style="{ opacity: swipeReplyProgress > 0 ? 1 : 0 }"
          aria-hidden="true"
        >
          <svg class="message-swipe-reply-indicator__ring" viewBox="0 0 36 36" aria-hidden="true">
            <circle class="message-swipe-reply-indicator__track" cx="18" cy="18" r="15" />
            <circle class="message-swipe-reply-indicator__fill" cx="18" cy="18" r="15" pathLength="100"
              :style="{ strokeDashoffset: 100 * (1 - swipeReplyProgress) }" />
          </svg>
          <n-icon :component="ArrowBackUp" size="19" />
        </span>
        <div v-if="hasEditAction || item?.tts" class="message-action-bar"
          :class="{ 'message-action-bar--active': canShowEditAction && isActionBarVisible, 'message-action-bar--speech': !!item?.tts, 'message-action-bar--playing': speechPlayer.state.key === `messages:${item?.id}` }">
          <MessageSpeechButton v-if="item?.id"
            :message="{ id: item.id, tts: item.tts, editCount: item.editCount, icMode: props.tone, widgetData: item.widgetData, isRevoked: item.isRevoked, isDeleted: item.isDeleted }"
            :can-synthesize="canShowEditAction" />
          <n-tooltip v-if="canShowEditAction" trigger="hover">
            <template #trigger>
              <n-button text size="small" class="message-action-bar__btn" @click="handleEditClick">
                <n-icon :component="Edit" size="18" />
              </n-button>
            </template>
            编辑消息
          </n-tooltip>
          <n-button
            v-else
            text
            size="small"
            disabled
            tabindex="-1"
            aria-hidden="true"
            class="message-action-bar__btn message-action-bar__btn--placeholder"
          >
            <n-icon :component="Edit" size="18" />
          </n-button>
        </div>
        <template v-if="!otherEditingPreview">
          <div>
            <div v-if="whisperLabel" class="whisper-label">
              <n-icon :component="Lock" size="16" />
              <span>{{ whisperLabel }}</span>
            </div>
            <div
              v-if="quoteItem"
              class="message-quote"
              :class="{
                'message-quote--disabled': !quoteJumpEnabled,
                'message-quote--muted': quoteIsDeleted || quoteIsRevoked,
              }"
              @click.stop="handleQuoteClick"
              @pointerdown.stop
              @mousedown.stop
            >
              <n-icon class="message-quote__icon" :component="ArrowBackUp" size="14" />
              <div class="message-quote__body">
                <span class="message-quote__name" :style="quoteNameColor ? { color: quoteNameColor } : undefined">
                  {{ quoteDisplayName }}
                </span>
                <span class="message-quote__summary" v-html="quoteSummaryHtml" @error.capture="handleQuoteImageError"></span>
              </div>
            </div>
            <component :is="parseContent(props, displayContent)" />
            <div v-if="imageResizeMode" class="image-resize-actions">
              <n-button size="tiny" type="primary" :disabled="!imageResizeHasChanges" @click.stop="saveImageResizedLayout">
                保存调整后的大小
              </n-button>
              <n-tooltip trigger="hover">
                <template #trigger>
                  <n-button
                    size="tiny"
                    quaternary
                    circle
                    class="image-resize-actions__ratio-toggle"
                    :class="{ 'is-free': imageResizeFreeScaling }"
                    @click.stop="toggleImageResizeScaleMode"
                  >
                    <n-icon :component="Lock" size="14" />
                  </n-button>
                </template>
                {{ imageResizeFreeScaling ? '自由缩放：开（再次点击切回锁定比例）' : '锁定比例：开（点击后可自由缩放）' }}
              </n-tooltip>
              <n-button size="tiny" tertiary @click.stop="cancelImageResize">
                取消
              </n-button>
              <span v-if="messageImageAttachmentIds.length > 1" class="image-resize-actions__tip">单击后拖动已选图片可调整</span>
            </div>
          </div>
          <div v-if="selfEditingPreview" class="editing-self-actions" :class="editingSelfActionsPlacementClass">
            <n-button quaternary size="tiny" class="editing-self-actions__btn editing-self-actions__btn--save" :disabled="props.editSaving" @click.stop="handleEditSave">
              <n-icon :component="Check" size="14" class="editing-self-actions__btn-icon" />
              保存
            </n-button>
            <n-button text size="tiny" class="editing-self-actions__btn editing-self-actions__btn--cancel" @click.stop="handleEditCancel">
              <n-icon :component="X" size="12" class="editing-self-actions__btn-icon" />
              取消
            </n-button>
          </div>
        </template>
        <template v-else>
          <div
            :class="[
              'editing-preview__bubble',
              'editing-preview__bubble--inline',
              otherEditingPreview?.tone ? `editing-preview__bubble--tone-${otherEditingPreview.tone}` : '',
            ]"
            :data-tone="otherEditingPreview?.tone || 'ic'"
          >
            <div class="editing-preview__body" :class="{ 'is-placeholder': otherEditingPreview?.indicatorOnly }">
            <template v-if="otherEditingPreview?.indicatorOnly">
              正在编辑…
            </template>
            <template v-else>
              <div
                v-if="otherEditingPreview?.previewHtml"
                class="editing-preview__rich"
                v-html="otherEditingPreview?.previewHtml"
              ></div>
              <span v-else>{{ otherEditingPreview?.summary || '[图片]' }}</span>
            </template>
            </div>
          </div>
        </template>
      </div>
      <MessageReactions
        v-if="props.item?.id && !props.readonly"
        :reactions="messageReactions"
        :message-id="props.item.id"
        @toggle="handleReactionToggle"
      />
      <DiscussionChip
        v-if="discussionChipChannelId"
        :channel-id="discussionChipChannelId"
        :message-id="props.item!.id"
      />
    </div>
  </div>
</template>

<style scoped lang="scss">
.message-swipe-reply-indicator {
  position: absolute;
  right: 0;
  top: 50%;
  transform: translateY(-50%);
  display: flex;
  align-items: center;
  justify-content: center;
  width: 36px;
  height: 36px;
  border-radius: 50%;
  pointer-events: none;
  color: var(--chat-text-secondary, currentColor);
  background: var(--sc-bg-elevated, var(--sc-bg-surface, transparent));
  transition: opacity 100ms ease, color 100ms ease;
}
.message-swipe-reply-indicator__ring {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  fill: none;
  stroke-width: 3;
  transform: rotate(-90deg);
}
.message-swipe-reply-indicator__track {
  stroke: var(--chat-text-secondary, #94a3b8);
  opacity: 0.3;
}
.message-swipe-reply-indicator__fill {
  stroke: var(--chat-accent, var(--primary-color, #3b82f6));
  stroke-linecap: round;
  stroke-dasharray: 100;
  transition: stroke-dashoffset 40ms linear;
}
.message-swipe-reply-indicator--ready {
  color: var(--chat-accent, var(--primary-color, currentColor));
}
@media (pointer: coarse) {
  /* Ordinary message surfaces prefer vertical browser scrolling while leaving horizontal drags to reply. */
  .content {
    touch-action: pan-y;
  }

  /* Embedded interactive surfaces keep ownership of their own gestures. */
  .content :deep(.message-iform-embed),
  .content :deep(.message-sticky-note-embed),
  .content :deep(.battle-report-embed-card),
  .content :deep(.clue-message-card) {
    touch-action: auto;
  }
}
@media (prefers-reduced-motion: reduce) {
  .message-swipe-reply-indicator,
  .message-swipe-reply-indicator__fill { transition: none; }
}
</style>

<style lang="scss">
.chat-item {
  display: flex;
  width: 100%;
  align-items: flex-start;
  gap: 0.4rem;
}

.chat-item-revoked {
  width: 100%;
  display: flex;
  justify-content: center;
  padding: 0.5rem 0;
}

.chat-item-revoked--compact {
  padding: 0.28rem 0;
}

.chat-item-revoked__line-wrap {
  width: min(18rem, 72%);
  min-width: 7.5rem;
  height: 1.4rem;
  display: flex;
  align-items: center;
  justify-content: center;
}

.chat-item-revoked--compact .chat-item-revoked__line-wrap {
  width: min(15rem, 100%);
  min-width: 6.5rem;
  height: 1.25rem;
}

.chat-item-revoked__trigger {
  position: relative;
  width: 100%;
  height: 100%;
  border: none;
  border-radius: 999px;
  background: transparent;
  color: var(--chat-text-secondary, #94a3b8);
  cursor: pointer;
  padding: 0;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  touch-action: manipulation;
  -webkit-tap-highlight-color: transparent;
  transition: background-color 0.2s ease, color 0.2s ease, box-shadow 0.2s ease;
}

.chat-item-revoked__line {
  position: absolute;
  left: 50%;
  top: 50%;
  width: 100%;
  height: 1px;
  transform: translate(-50%, -50%);
  background: color-mix(in srgb, var(--chat-text-secondary, #94a3b8) 62%, transparent);
  opacity: 0.86;
  transition: width 0.2s ease, opacity 0.2s ease;
}

.chat-item-revoked__label {
  position: relative;
  z-index: 1;
  font-size: 0.74rem;
  line-height: 1;
  letter-spacing: 0.01em;
  white-space: nowrap;
  opacity: 0;
  transform: translateY(2px);
  transition: opacity 0.2s ease, transform 0.2s ease;
}

.chat-item-revoked__trigger:focus-visible {
  color: var(--chat-text-primary, #111827);
  background: color-mix(in srgb, var(--chat-ic-bg, #f5f5f5) 52%, transparent);
  box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--chat-text-secondary, #94a3b8) 35%, transparent);
}

.chat-item-revoked__trigger:focus-visible .chat-item-revoked__line {
  width: 0;
  opacity: 0;
}

.chat-item-revoked__trigger:focus-visible .chat-item-revoked__label {
  opacity: 1;
  transform: translateY(0);
}

.chat-item-revoked__trigger--expanded {
  color: var(--chat-text-primary, #111827);
  background: color-mix(in srgb, var(--chat-ic-bg, #f5f5f5) 52%, transparent);
  box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--chat-text-secondary, #94a3b8) 35%, transparent);
}

.chat-item-revoked__trigger--expanded .chat-item-revoked__line {
  width: 0;
  opacity: 0;
}

.chat-item-revoked__trigger--expanded .chat-item-revoked__label {
  opacity: 1;
  transform: translateY(0);
}

@media (hover: hover) and (pointer: fine) {
  .chat-item-revoked__trigger:hover {
    color: var(--chat-text-primary, #111827);
    background: color-mix(in srgb, var(--chat-ic-bg, #f5f5f5) 52%, transparent);
    box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--chat-text-secondary, #94a3b8) 35%, transparent);
  }

  .chat-item-revoked__trigger:hover .chat-item-revoked__line {
    width: 0;
    opacity: 0;
  }

  .chat-item-revoked__trigger:hover .chat-item-revoked__label {
    opacity: 1;
    transform: translateY(0);
  }
}

@media (hover: none), (pointer: coarse) {
  .message-action-bar--speech,
  .message-action-bar:has(.message-speech-button) {
    opacity: 1;
    pointer-events: auto;
  }

  .chat-item--layout-compact .message-action-bar--speech,
  .chat-item--layout-compact .message-action-bar:has(.message-speech-button) {
    width: auto;
    top: -1.8rem;
    bottom: auto;
  }
  .chat-item-revoked__trigger {
    color: var(--chat-text-secondary, #94a3b8);
    background: transparent;
    box-shadow: none;
  }

  .chat-item-revoked__line {
    width: 100%;
    opacity: 0.86;
  }

  .chat-item-revoked__label {
    opacity: 0;
    transform: translateY(2px);
  }

  .chat-item-revoked__trigger:active {
    color: var(--chat-text-primary, #111827);
    background: color-mix(in srgb, var(--chat-ic-bg, #f5f5f5) 52%, transparent);
    box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--chat-text-secondary, #94a3b8) 35%, transparent);
  }

  .chat-item-revoked__trigger:active .chat-item-revoked__line {
    width: 0;
    opacity: 0;
  }

  .chat-item-revoked__trigger:active .chat-item-revoked__label {
    opacity: 1;
    transform: translateY(0);
  }
}

.chat-item-revoked__trigger:focus-visible {
  outline: 2px solid color-mix(in srgb, var(--primary-color, #3b82f6) 68%, transparent);
  outline-offset: 1px;
}

.chat-item-revoked__trigger--disabled {
  cursor: not-allowed;
  opacity: 0.72;
}

.chat-item-revoked__trigger--disabled:hover {
  color: var(--chat-text-secondary, #94a3b8);
}

:root[data-display-palette='night'] .chat-item-revoked__trigger {
  color: #9aa7b8;
}

:root[data-display-palette='night'] .chat-item-revoked__trigger:focus-visible {
  color: #d3dce5;
  background: color-mix(in srgb, var(--chat-ic-bg, rgba(15, 23, 42, 0.35)) 58%, transparent);
}

:root[data-display-palette='night'] .chat-item-revoked__trigger--expanded {
  color: #d3dce5;
  background: color-mix(in srgb, var(--chat-ic-bg, rgba(15, 23, 42, 0.35)) 58%, transparent);
}

@media (hover: hover) and (pointer: fine) {
  :root[data-display-palette='night'] .chat-item-revoked__trigger:hover {
    color: #d3dce5;
    background: color-mix(in srgb, var(--chat-ic-bg, rgba(15, 23, 42, 0.35)) 58%, transparent);
  }
}

@media (hover: none), (pointer: coarse) {
  :root[data-display-palette='night'] .chat-item-revoked__trigger:active {
    color: #d3dce5;
    background: color-mix(in srgb, var(--chat-ic-bg, rgba(15, 23, 42, 0.35)) 58%, transparent);
  }
}

.chat-item__avatar {
  flex-shrink: 0;
  width: var(--chat-avatar-size, 3rem);
  height: var(--chat-avatar-size, 3rem);
}

@media (pointer: coarse) {
  .chat-item__avatar {
    -webkit-touch-callout: none;
    user-select: none;
  }
}

.chat-item__avatar--hidden {
  opacity: 0;
  visibility: hidden;
  pointer-events: none;
  height: 0.25rem;
  min-height: 0;
  margin-top: 0;
  overflow: hidden;
}

/* Multi-select styles */
.chat-item__select-checkbox {
  display: flex;
  align-items: center;
  justify-content: center;
  min-width: 28px;
  flex-shrink: 0;
  cursor: pointer;
  z-index: 1;
}

.chat-item--multiselect {
  cursor: pointer;
}

.chat-item--selected {
  background-color: rgba(59, 130, 246, 0.1);
  border-radius: 8px;
  transition: background-color 0.15s ease;
}

:root[data-display-palette='night'] .chat-item--selected {
  background-color: rgba(59, 130, 246, 0.15);
}

.chat-item--relocate-target {
  background-color: rgba(16, 185, 129, 0.12);
  border-radius: 8px;
  box-shadow: inset 0 0 0 1px rgba(16, 185, 129, 0.35);
}

:root[data-display-palette='night'] .chat-item--relocate-target {
  background-color: rgba(16, 185, 129, 0.16);
  box-shadow: inset 0 0 0 1px rgba(52, 211, 153, 0.45);
}

.chat-item > .right {
  margin-left: 0.4rem;
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 0.3rem;
}

.chat--layout-compact .chat-item {
  gap: 0;
}

.chat--layout-compact .chat-item > .right {
  gap: 0.05rem;
}

.right--hidden-header {
  gap: 0;
}

.chat-item > .right > .title {
  display: flex;
  gap: 0.4rem;
  direction: ltr;
}

.chat-item > .right > .title > .name {
  font-weight: 600;
}

.chat-item > .right > .title > .time {
  color: #94a3b8;
}

.chat-item__bot-tag {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  align-self: center;
  min-width: 1.85rem;
  min-height: 1rem;
  padding: 0.04rem 0.34rem;
  border: 1px solid transparent;
  border-radius: 4px;
  font-size: 0.68rem;
  font-weight: 700;
  line-height: 1;
  letter-spacing: 0;
  text-transform: uppercase;
  flex-shrink: 0;
}

.chat-item__bot-tag--solidBlue {
  background: #5865f2;
  border-color: color-mix(in srgb, #5865f2 82%, #ffffff);
  color: #ffffff;
  box-shadow: inset 0 0 0 1px color-mix(in srgb, #5865f2 70%, #ffffff);
}

.chat-item__bot-tag--solidTone {
  border-color: currentColor;
}

.chat-item__bot-tag--outline {
  background: transparent;
}

.chat-item__bot-tag--dice {
  min-width: 1rem;
  min-height: 1rem;
  padding: 0;
  border: none;
  background: transparent;
  box-shadow: none;
  font-size: 0.95rem;
  line-height: 1;
  text-shadow: none;
}

.chat-item__send-status {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1rem;
  height: 1rem;
  border-radius: 999px;
  flex-shrink: 0;
}

.chat-item__send-status--sending {
  color: #64748b;
}

.chat-item__send-spinner {
  width: 0.7rem;
  height: 0.7rem;
  border: 2px solid currentColor;
  border-top-color: transparent;
  border-radius: 999px;
  animation: chat-item-send-spin 0.85s linear infinite;
}

.chat-item__send-status--failed {
  border: none;
  cursor: pointer;
  color: #dc2626;
  background: transparent;
  font-size: 0.9rem;
  font-weight: 700;
  line-height: 1;
  padding: 0;
}

.chat-item__send-status--failed:hover {
  color: #b91c1c;
}

@keyframes chat-item-send-spin {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}

.chat-item > .right > .content {
  position: relative;
  width: fit-content;
  max-width: 100%;
  padding: var(--chat-message-padding-y, 0.85rem) var(--chat-message-padding-x, 1.1rem);
  border-radius: var(--chat-message-radius, 0.85rem);
  background: var(--chat-message-ic-bg, var(--chat-ic-bg, #f5f5f5));
  color: var(--chat-text-primary, #111827);
  text-align: left;
  border: none;
  box-shadow: var(--chat-message-shadow, none);
  transition: background-color 0.25s ease, border-color 0.25s ease, color 0.25s ease, box-shadow 0.25s ease;
  font-size: var(--chat-font-size, 0.95rem);
  line-height: var(--chat-line-height, 1.6);
  letter-spacing: var(--chat-letter-spacing, 0px);
}

.chat-item > .right > .content.content--has-edit-action {
  --message-edit-slot-width: clamp(0.42rem, 1.1vw, 0.72rem);
  padding-right: calc(var(--chat-message-padding-x, 1.1rem) + var(--message-edit-slot-width));
}

.chat-item > .right > .content.whisper-content {
  background: var(--chat-whisper-surface, var(--chat-whisper-bg, #eef2ff));
  color: var(--chat-text-primary, #1f2937);
  padding-left: calc(var(--chat-message-padding-x, 1.1rem) + 0.34rem);
  box-shadow: inset 4px 0 0 color-mix(in srgb, var(--chat-whisper-accent, #6366f1) 72%, transparent), var(--chat-message-shadow, none);
}

.chat-item--layout-bubble > .right > .content.whisper-content--merged {
  margin-top: -0.5rem;
  border-top-left-radius: 0.3rem;
}

.chat-item--layout-bubble.chat-item--self > .right > .content.whisper-content--merged {
  border-top-left-radius: 0.85rem;
  border-top-right-radius: 0.3rem;
}

.chat-item--layout-bubble > .right {
  margin-left: 0.5rem;
  max-width: calc(100% - 3.5rem);
  transform: translateX(calc(var(--chat-localized-bubble-offset, 0px) * -1));
}

.chat-item--layout-bubble .chat-item__avatar {
  width: var(--chat-avatar-size, 2.75rem);
  height: var(--chat-avatar-size, 2.75rem);
  margin-right: 0.5rem;
  transform: translateX(var(--chat-localized-avatar-side-offset, 0px));
}

.chat-item--layout-bubble .right > .content {
  border-radius: 0.85rem;
  padding: calc(var(--chat-message-padding-y, 0.85rem) * 0.8)
    calc(var(--chat-message-padding-x, 1.1rem) * 0.95);
}

.chat--has-background .chat-item--layout-bubble > .right > .content,
:root[data-sc-glass-background='true']
  .chat
  .chat-item--layout-bubble > .right > .content,
:root[data-sc-glass-background='true']
  .chat-pinned-zone
  .chat-item--layout-bubble > .right > .content {
  --chat-message-ic-bg: var(--chat-bubble-ic-bg, transparent);
  background: var(--chat-message-ic-bg);
  border: 1px solid color-mix(in srgb, var(--chat-bubble-border, rgba(15, 23, 42, 0.08)) 70%, transparent);
}

.chat--has-background
  .chat-item--layout-bubble > .right > .content {
  backdrop-filter: blur(4px);
}

.chat-item--layout-bubble.chat-item--self {
  flex-direction: row-reverse;
  justify-content: flex-end;
}

.chat-item--layout-bubble.chat-item--self .chat-item__avatar {
  margin-left: 0.5rem;
  margin-right: 0;
  transform: translateX(calc(var(--chat-localized-avatar-side-offset, 0px) * -1));
}

.chat-item--layout-bubble.chat-item--self > .right {
  margin-left: 0;
  margin-right: 0.5rem;
  align-items: flex-end;
  text-align: right;
  transform: translateX(calc(var(--chat-localized-bubble-offset, 0px) * -1));
}

.chat-item--layout-bubble.chat-item--self > .right > .title {
  justify-content: flex-end;
}

.chat-item--layout-bubble.chat-item--self > .right > .content {
  margin-left: auto;
  text-align: left;
}

.chat-item--merged > .right {
  margin-left: 0.4rem;
}

.chat-item--merged > .right > .content {
  margin-left: 0;
}

.chat-item--body-only {
  display: block;
}

.chat-item--body-only > .right {
  margin-left: 0;
}

.chat-item--layout-compact {
  width: 100%;
}

.chat-item--layout-compact > .right {
  width: 100%;
  flex: 1;
}

.chat-item--layout-compact > .right > .content {
  display: block;
  width: 100%;
  max-width: none;
  box-sizing: border-box;
  padding: 0.18rem 0;
  background: transparent;
  box-shadow: none;
  border: none;
  border-radius: 0;
}

.chat--layout-compact .chat-item > .right > .content {
  width: 100%;
  max-width: none;
}

.chat--layout-compact .chat-item--merged > .right > .content {
  padding-top: 0.1rem;
}

.message-quote {
  --quote-accent: var(--primary-color, #3b82f6);
  --quote-bg: var(--sc-bg-elevated, rgba(59, 130, 246, 0.05));
  --quote-bg-hover: var(--sc-bg-input, rgba(59, 130, 246, 0.08));
  --quote-border: var(--sc-border-strong, rgba(59, 130, 246, 0.25));
  display: grid;
  grid-template-columns: auto 1fr;
  gap: 0.5rem;
  align-items: center;
  margin-bottom: 0.5rem;
  padding: 0.45rem 0.6rem;
  border: 1px solid var(--quote-border);
  border-left-width: 3px;
  border-left-color: var(--quote-accent);
  border-radius: 0.6rem;
  background: var(--quote-bg);
  cursor: pointer;
  transition: background-color 0.2s ease, border-color 0.2s ease, color 0.2s ease;
}

:root[data-display-palette='night'] .message-quote,
[data-display-palette='night'] .message-quote {
  --quote-bg: var(--sc-bg-input, rgba(15, 23, 42, 0.35));
  --quote-bg-hover: var(--sc-bg-elevated, rgba(15, 23, 42, 0.5));
  --quote-border: var(--sc-border-strong, rgba(148, 163, 184, 0.4));
}

.message-quote__icon {
  color: var(--quote-accent);
}

.message-quote__body {
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 0.15rem;
}

.message-quote__name {
  font-size: 0.78rem;
  font-weight: 600;
  color: var(--chat-text-primary, #1f2937);
  line-height: 1.2;
}

.message-quote__summary {
  font-size: 0.82rem;
  color: var(--chat-text-primary, #1f2937);
  line-height: 1.35;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.content .message-quote__summary img.message-quote__image {
  display: inline-block;
  width: 32px;
  height: 32px;
  max-width: 32px;
  margin: 0 4px;
  border-radius: 3px;
  object-fit: contain;
  vertical-align: middle;
}

.message-quote__image-count {
  margin: 0 4px;
}

.message-quote--muted .message-quote__summary {
  color: var(--chat-text-secondary, #94a3b8);
}

.message-quote--muted .message-quote__name {
  color: var(--chat-text-secondary, #94a3b8);
}

.message-quote--disabled {
  cursor: not-allowed;
  opacity: 0.7;
}

.message-quote:not(.message-quote--disabled):hover {
  background: var(--quote-bg-hover);
}

.chat-item--layout-compact .message-quote {
  background: transparent;
  border-radius: 0;
  padding: 0.1rem 0 0.35rem 0.6rem;
  margin-bottom: 0.35rem;
  border: none;
  border-left: 2px solid var(--quote-accent);
}

.chat-item--layout-compact .message-quote__icon {
  color: var(--quote-accent);
}

.chat-item--layout-compact .message-quote__name {
  font-size: 0.72rem;
}

.chat-item--layout-compact .message-quote__summary {
  font-size: 0.78rem;
}

.chat-item--layout-compact .message-quote:not(.message-quote--disabled):hover {
  background: transparent;
}

.content img {
  max-width: min(36vw, 200px);
  display: block;
  vertical-align: top;
  margin: 0.35rem 0;
}

.content .inline-image {
  max-height: 6rem;
  width: auto;
  border-radius: 0.375rem;
  vertical-align: top;
}

.content .message-image-adjustable {
  user-select: none;
  outline: 2px dashed color-mix(in srgb, var(--chat-accent, #3b82f6) 68%, white 32%);
  outline-offset: 2px;
  transition: box-shadow 0.16s ease, transform 0.16s ease, outline-color 0.16s ease;
}

.content .message-image-adjustable:not(.message-image-selected) {
  cursor: pointer;
}

.content .message-image-selected {
  cursor: nwse-resize;
  outline-style: solid;
  outline-width: 2px;
  outline-color: var(--chat-accent, #3b82f6);
  box-shadow: 0 0 0 3px color-mix(in srgb, var(--chat-accent, #3b82f6) 82%, white 18%);
  touch-action: none;
}

.content .message-image-unlocked {
  max-width: none !important;
  max-height: none !important;
}

.image-resize-actions {
  margin-top: 0.45rem;
  display: flex;
  align-items: center;
  gap: 0.45rem;
  flex-wrap: wrap;
}

.image-resize-actions__tip {
  font-size: 0.72rem;
  color: var(--chat-text-secondary, #64748b);
}

.image-resize-actions__ratio-toggle {
  width: 1.55rem;
  min-width: 1.55rem;
  height: 1.55rem;
  padding: 0;
}

.image-resize-actions__ratio-toggle.is-free {
  color: var(--chat-warning, #f97316);
  border-color: color-mix(in srgb, var(--chat-warning, #f97316) 50%, transparent 50%);
}

.content .rich-inline-image {
  max-width: 100%;
  max-height: 12rem;
  height: auto;
  border-radius: 0.5rem;
  vertical-align: top;
  margin: 0.35rem 0;
  display: block;
  object-fit: contain;
}

.content.content--image-resize-mode,
.content.content--image-resize-mode p,
.content.content--image-resize-mode li,
.content.content--image-resize-mode blockquote {
  text-align: left;
  text-align-last: auto;
  text-justify: auto;
}

.content.content--image-resize-mode img,
.content.content--image-resize-mode .inline-image,
.content.content--image-resize-mode .rich-inline-image {
  display: block;
  margin: 0.35rem 0;
  vertical-align: top;
}

/* 富文本内容样式 */
.content {
  font-size: var(--chat-font-size, 0.95rem);
  line-height: var(--chat-line-height, 1.6);
  letter-spacing: var(--chat-letter-spacing, 0px);
  word-break: break-word;
  overflow-wrap: break-word;
}

.content.typo blockquote {
  border-left-color: color-mix(in srgb, var(--primary-color, #3b82f6) 68%, transparent);
  color: var(--chat-text-secondary, #64748b);
}

.content.typo code {
  background-color: var(--chat-inline-code-bg, #f3f4f6);
  color: var(--chat-inline-code-fg, inherit);
  border: 1px solid var(--chat-inline-code-border, transparent);
  border-radius: 0.25rem;
  padding: 0.125rem 0.375rem;
  font-size: 0.9em;
}

.content.typo pre {
  background-color: #1f2937;
  color: #f9fafb;
  border-color: color-mix(in srgb, #1f2937 78%, white 22%);
  border-radius: 0.5rem;
  overflow-x: auto;
}

.content.typo pre code {
  background-color: transparent;
  color: inherit;
  border: none;
  padding: 0;
}

.content.typo mark {
  background-color: #fef08a;
  border-bottom-color: color-mix(in srgb, #f59e0b 28%, transparent);
  border-radius: 0.125rem;
  display: inline;
  line-height: inherit;
  box-decoration-break: clone;
  -webkit-box-decoration-break: clone;
  padding: 0.08em 0.18em;
  margin: 0;
}

.content.typo strong,
.content.typo b {
  color: inherit;
  font-weight: 600;
}

.content.typo em,
.content.typo i {
  color: inherit;
  font-style: italic;
}

.chat-item > .right > .content {
  --message-link-color: color-mix(in srgb, var(--primary-color, #3b82f6) 52%, var(--chat-text-primary, #1f2937));
  --message-link-hover-color: color-mix(in srgb, var(--primary-color, #3b82f6) 68%, var(--chat-text-primary, #1f2937));
  --message-link-underline-color: color-mix(in srgb, var(--message-link-color) 58%, transparent);
  --message-link-indicator-color: color-mix(in srgb, var(--message-link-color) 76%, var(--chat-text-secondary, #64748b));
}

:root[data-display-palette='night'] .chat-item > .right > .content {
  --message-link-color: color-mix(in srgb, var(--primary-color, #60a5fa) 42%, var(--chat-text-primary, #e2e8f0));
  --message-link-hover-color: color-mix(in srgb, var(--primary-color, #60a5fa) 56%, var(--chat-text-primary, #f8fafc));
  --message-link-underline-color: color-mix(in srgb, var(--message-link-color) 70%, transparent);
  --message-link-indicator-color: color-mix(in srgb, var(--message-link-color) 78%, var(--chat-text-secondary, #94a3b8));
}

:root[data-custom-theme='true'] .chat-item > .right > .content {
  --message-link-color: color-mix(in srgb, var(--primary-color, #3b82f6) 50%, var(--chat-text-primary, #1f2937));
  --message-link-hover-color: color-mix(in srgb, var(--primary-color, #3b82f6) 64%, var(--chat-text-primary, #1f2937));
  --message-link-underline-color: color-mix(in srgb, var(--message-link-color) 66%, transparent);
  --message-link-indicator-color: color-mix(in srgb, var(--message-link-color) 84%, var(--chat-text-secondary, #64748b));
}

.content.typo a {
  color: var(--message-link-color);
  border-bottom-color: var(--message-link-underline-color);
  text-decoration: none;
  transition: color 0.16s ease, border-bottom-color 0.16s ease;
}

.content.typo a:hover {
  color: var(--message-link-hover-color);
  border-bottom-color: color-mix(in srgb, var(--message-link-hover-color) 78%, transparent);
  text-decoration: none;
}

.content.typo .message-smart-link {
  color: var(--message-link-color);
  cursor: pointer;
  text-decoration: underline;
  text-decoration-color: var(--message-link-underline-color);
  text-underline-offset: 0.12em;
}

.content.typo .message-smart-link:hover {
  color: var(--message-link-hover-color);
  text-decoration-color: color-mix(in srgb, var(--message-link-hover-color) 78%, transparent);
}

.content.typo .message-smart-link__image {
  text-decoration: none;
}

.content a.message-external-link {
  display: inline-flex;
  align-items: center;
  gap: 0.2em;
  text-decoration: underline;
  text-underline-offset: 2px;
}

.content a.message-external-link::after {
  content: '↗';
  font-size: 0.72em;
  line-height: 1;
  color: var(--message-link-indicator-color);
  opacity: 0.92;
  transform: translateY(-0.06em);
}

.content.typo hr {
  border: none;
  border-top: 2px solid #e5e7eb;
  margin: 1rem 0;
}

.content.typo h1,
.content.typo h2,
.content.typo h3 {
  margin: 0.75rem 0 0.45rem;
  line-height: 1.3;
  font-weight: 600;
}

.content.typo h1 {
  font-size: 1.75rem;
}

.content.typo h2 {
  font-size: 1.5rem;
}

.content.typo h3 {
  font-size: 1.25rem;
}

.content.typo p {
  margin: 0;
  line-height: inherit;
}

:global(.message-rich-content) {
  display: block;
  white-space: break-spaces;
}

:global(.message-rich-content li),
:global(.message-rich-content blockquote),
:global(.message-rich-content h1),
:global(.message-rich-content h2),
:global(.message-rich-content h3),
:global(.message-rich-content h4),
:global(.message-rich-content h5),
:global(.message-rich-content h6),
:global(.message-rich-content span),
:global(.message-rich-content a),
:global(.message-rich-content strong),
:global(.message-rich-content em),
:global(.message-rich-content u),
:global(.message-rich-content s),
:global(.message-rich-content mark) {
  white-space: break-spaces;
}

:global(.content .keyword-highlight) {
  padding: 0;
  margin: 0;
}

:global(.twin-layer-message) {
  position: relative;
}

:global(.twin-layer-message.is-waiting .twin-layer-message__overlay) {
  cursor: pointer;
}

.edited-label {
  @apply text-xs font-medium;
  margin-left: 0.2rem;
  color: color-mix(in srgb, var(--primary-color, #3b82f6) 26%, var(--chat-text-secondary, #64748b));
}

.message-action-bar {
  position: absolute;
  top: -1.6rem;
  right: clamp(-0.25rem, 0.8vw, 0.25rem);
  display: flex;
  flex-flow: row nowrap;
  align-items: center;
  width: max-content;
  gap: 0.125rem;
  opacity: 0;
  pointer-events: none;
  transition: opacity 0.2s ease, transform 0.2s ease;
}

.message-action-bar__btn {
  flex: 0 0 auto;
  min-width: 18px;
  pointer-events: auto;
  color: rgba(15, 23, 42, 0.75);
  padding: 0;
}

.message-action-bar__btn--placeholder {
  visibility: hidden;
  pointer-events: none;
}

:root[data-display-palette='night'] .message-action-bar__btn {
  color: #c5cfd9;
}

.chat-item .content:hover .message-action-bar,
.chat-item.is-editing .message-action-bar,
.chat-item .message-action-bar--active,
.chat-item .message-action-bar--playing {
  opacity: 1;
  pointer-events: auto;
}

.chat-item--layout-compact .message-action-bar {
  top: 0;
  right: 0;
  bottom: 0;
  width: max-content;
  justify-content: center;
  align-items: center;
  transform: none;
}

.chat-item--layout-compact .message-action-bar__btn {
  width: 18px;
  min-width: 18px;
  height: var(--message-edit-slot-width, clamp(1.4rem, 3.6vw, 1.95rem));
  min-height: var(--message-edit-slot-width, clamp(1.4rem, 3.6vw, 1.95rem));
  display: inline-flex;
  align-items: center;
  justify-content: center;
}

@media (hover: none), (pointer: coarse) {
  .chat-item > .right > .content.content--has-edit-action {
    --message-edit-slot-width: clamp(0.72rem, 2.8vw, 1.05rem);
    padding-right: calc(var(--chat-message-padding-x, 1.1rem) + var(--message-edit-slot-width));
  }

  .message-action-bar {
    right: clamp(0.15rem, 2vw, 0.8rem);
  }

  .message-action-bar__btn {
    min-width: 1.72rem;
    min-height: 1.72rem;
    border-radius: 999px;
  }

  .chat-item--layout-compact .message-action-bar__btn {
    width: 1.72rem;
    min-width: 1.72rem;
    height: var(--message-edit-slot-width, clamp(1.2rem, 4.6vw, 1.65rem));
    min-height: var(--message-edit-slot-width, clamp(1.2rem, 4.6vw, 1.65rem));
  }
}

.chat-item > .right > .content.content--editing-preview {
  background: transparent;
  border: none;
  box-shadow: none;
  padding: 0;
}

.chat-item--ooc .right > .content.content--editing-preview,
.chat-item--layout-bubble .right > .content.content--editing-preview {
  background: transparent;
  border: none;
  box-shadow: none;
}

.content--editing-preview.whisper-content {
  background: transparent;
}


.editing-preview__bubble {
  width: 100%;
  border-radius: var(--chat-message-radius, 0.85rem);
  padding: 0.6rem 0.9rem;
  max-width: 32rem;
  --editing-preview-bg: var(--chat-preview-bg, #f6f7fb);
  --editing-preview-dot: var(--chat-preview-dot, rgba(148, 163, 184, 0.45));
  background-color: var(--editing-preview-bg);
  border: 1px solid transparent;
  box-shadow: none;
  color: var(--chat-text-primary, #1f2937);
  transition: background-color 0.2s ease, border-color 0.2s ease, color 0.2s ease;
}

.editing-preview__bubble[data-tone='ic'] {
  --editing-preview-bg: var(--chat-editing-preview-ic-bg, var(--chat-ic-bg, #fbfdf7));
  --editing-preview-dot: var(--chat-preview-dot-ic, rgba(148, 163, 184, 0.35));
  border-color: var(--chat-editing-preview-ic-border, rgba(15, 23, 42, 0.14));
}

.editing-preview__bubble[data-tone='ooc'] {
  --editing-preview-bg: var(--chat-editing-preview-ooc-bg, var(--chat-ooc-bg, #ffffff));
  --editing-preview-dot: var(--chat-preview-dot-ooc, rgba(148, 163, 184, 0.25));
  border-color: var(--chat-editing-preview-ooc-border, rgba(15, 23, 42, 0.12));
}

:root[data-display-palette='night'] .editing-preview__bubble[data-tone='ic'] {
  --editing-preview-bg: var(--chat-editing-preview-ic-bg, var(--chat-ic-bg, #3f3f45));
  --editing-preview-dot: var(--chat-preview-dot-ic, rgba(148, 163, 184, 0.2));
  border-color: var(--chat-editing-preview-ic-border-night, rgba(255, 255, 255, 0.16));
  color: var(--chat-text-primary, #f4f4f5);
}

:root[data-display-palette='night'] .editing-preview__bubble[data-tone='ooc'] {
  --editing-preview-bg: var(--chat-editing-preview-ooc-bg, var(--chat-ooc-bg, #2D2D31));
  --editing-preview-dot: var(--chat-preview-dot-ooc, rgba(148, 163, 184, 0.2));
  border-color: var(--chat-editing-preview-ooc-border-night, rgba(255, 255, 255, 0.24));
  color: var(--chat-text-primary, #f5f3ff);
}

.chat-item--layout-compact .content--editing-preview .editing-preview__bubble,
.chat-item--layout-compact .editing-preview__bubble--inline {
  background-image: radial-gradient(var(--editing-preview-dot) 1px, transparent 1px);
  background-size: 10px 10px;
  max-width: none;
  width: 100%;
  display: block;
  box-sizing: border-box;
  border-radius: 0.45rem;
}

.editing-preview__body {
  white-space: pre-wrap;
  word-break: break-word;
  font-size: var(--chat-font-size, 0.95rem);
  line-height: var(--chat-line-height, 1.6);
  letter-spacing: var(--chat-letter-spacing, 0px);
  color: inherit;
}

.editing-preview__rich {
  word-break: break-word;
  white-space: pre-wrap;
}

.editing-preview__body.is-placeholder {
  color: #6b7280;
}

.editing-self-actions {
  display: flex;
  gap: 0.5rem;
  align-items: center;
  margin-top: 0.3rem;
}

.editing-self-actions--left {
  justify-content: flex-start;
}

.editing-self-actions--right {
  justify-content: flex-end;
}

.editing-self-actions__btn {
  color: #111827 !important;
  --n-text-color: currentColor;
  --n-text-color-hover: color-mix(in srgb, currentColor 80%, transparent);
  padding: 0 0.2rem;
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
}

:root[data-display-palette='day'] .editing-self-actions__btn {
  color: #111827 !important;
}

:root[data-display-palette='night'] .editing-self-actions__btn {
  color: #C5CFD9 !important;
}

.editing-self-actions__btn-icon {
  color: currentColor;
}

.whisper-label {
  display: flex;
  width: 100%;
  align-items: center;
  gap: 0.38rem;
  font-size: 0.78rem;
  font-weight: 600;
  letter-spacing: 0.01em;
  line-height: 1.35;
  color: var(--chat-whisper-tag-fg, var(--chat-text-secondary, #475569));
  background: transparent;
  border-radius: 0;
  padding: 0;
  margin-bottom: 0.48rem;
  white-space: normal;
  overflow-wrap: anywhere;
  box-shadow: none;
}

.whisper-label svg {
  color: inherit;
  flex: 0 0 auto;
}

.whisper-label > span {
  min-width: 0;
  flex: 1;
}

.whisper-label--quote {
  font-size: 0.72rem;
  color: color-mix(in srgb, var(--chat-whisper-accent, #6366f1) 72%, var(--chat-text-secondary, #475569));
  margin-bottom: 0.25rem;
}

.whisper-content .whisper-label--quote {
  color: color-mix(in srgb, var(--chat-whisper-accent, #6366f1) 72%, var(--chat-text-secondary, #475569));
}

.whisper-content .whisper-label svg {
  color: inherit;
}

.whisper-content .text-gray-400 {
  color: color-mix(in srgb, var(--chat-whisper-accent, #6366f1) 48%, var(--chat-text-secondary, #475569));
}

/* Tone 样式 */
.chat-item--ooc .right .content {
  background: var(--chat-message-ooc-bg, var(--chat-ooc-bg, rgba(156, 163, 175, 0.1)));
  border: none;
  color: var(--chat-ooc-text, var(--chat-text-secondary, #6b7280));
  font-size: calc(var(--chat-font-size, 0.95rem) - 2px);
}

.chat--has-background
  .chat-item--layout-bubble.chat-item--ooc
  .right .content,
:root[data-sc-glass-background='true']
  .chat
  .chat-item--layout-bubble.chat-item--ooc
  .right .content,
:root[data-sc-glass-background='true']
  .chat-pinned-zone
  .chat-item--layout-bubble.chat-item--ooc
  .right .content {
  --chat-message-ooc-bg: var(--chat-bubble-ooc-bg, transparent);
  background: var(--chat-message-ooc-bg);
  border: 1px solid color-mix(in srgb, var(--chat-ooc-border, rgba(148, 163, 184, 0.35)) 72%, transparent);
}

.chat-item--archived {
  opacity: 0.6;
}

.chat-item--archived .right .content {
  background: var(--chat-archived-bg, rgba(248, 250, 252, 0.8));
  border: 1px solid var(--chat-archived-border, rgba(209, 213, 219, 0.5));
  color: var(--chat-text-secondary, #94a3b8);
}

.chat--layout-compact .chat-item--archived .right .content,
.chat--layout-compact .chat-item--ooc .right .content {
  background: transparent;
  border: none;
  border-radius: 0;
  padding: 0;
  box-shadow: none;
}

.chat--layout-compact .chat-item--ooc .right .content {
  color: var(--chat-ooc-text, var(--chat-text-secondary, #6b7280));
  font-size: calc(var(--chat-font-size, 0.95rem) - 2px);
}

.chat--layout-compact .chat-item > .right > .content.whisper-content {
  background: var(--chat-whisper-surface, rgba(99, 102, 241, 0.02));
  border: none;
  border-radius: 0.65rem;
  color: var(--chat-text-primary);
  padding: 0.36rem 0.72rem 0.4rem 0.88rem;
  box-shadow: inset 3px 0 0 color-mix(in srgb, var(--chat-whisper-accent, #6366f1) 68%, transparent);
}

.chat--layout-compact .whisper-label,
.chat--layout-compact .whisper-label--quote {
  margin-bottom: 0.32rem;
}

.chat--layout-compact .chat-item--ooc {
  width: 100%;
  background: transparent;
  border-radius: 0;
  padding: 0;
}

.chat--layout-compact .chat-item--ooc > .right > .content {
  padding: 0;
  background: transparent;
  color: var(--chat-text-secondary);
}

.chat--layout-compact .chat-item > .right > .content.content--has-edit-action,
.chat--layout-compact .chat-item--ooc > .right > .content.content--has-edit-action {
  --message-edit-slot-width: clamp(1.4rem, 3.6vw, 1.95rem);
  padding-right: var(--message-edit-slot-width);
}

.chat--layout-compact .chat-item > .right > .content:has(.message-speech-button) {
  padding-right: max(var(--message-edit-slot-width, 18px), calc(36px + 0.125rem));
}

@media (hover: none), (pointer: coarse) {
  .chat--layout-compact .chat-item > .right > .content.content--has-edit-action,
  .chat--layout-compact .chat-item--ooc > .right > .content.content--has-edit-action {
    --message-edit-slot-width: clamp(1.2rem, 4.6vw, 1.65rem);
    padding-right: var(--message-edit-slot-width);
  }

  .chat--layout-compact .chat-item > .right > .content:has(.message-speech-button) {
    padding-right: max(var(--message-edit-slot-width, 1.72rem), calc(3.44rem + 0.125rem));
  }
}

.chat--has-background .chat-item--ooc .right .content {
  color: color-mix(in srgb, var(--chat-ooc-text, var(--chat-text-secondary, #6b7280)) 80%, transparent);
  font-size: calc(var(--chat-font-size, 0.95rem) - 2.5px);
}

/* @ mention capsule styles */
.mention-capsule {
  display: inline;
  background-color: rgba(59, 130, 246, 0.1);
  color: #3b82f6;
  padding: 0 0.35em;
  border-radius: 4px;
  font-weight: 500;
  cursor: pointer;
  transition: background-color 0.15s ease;
}

.mention-capsule:hover {
  background-color: rgba(59, 130, 246, 0.2);
}

.mention-capsule--self {
  background-color: rgba(59, 130, 246, 0.2);
  font-weight: 600;
}

.mention-capsule--all {
  background-color: rgba(239, 68, 68, 0.1);
  color: #ef4444;
}

.mention-capsule--all:hover {
  background-color: rgba(239, 68, 68, 0.2);
}

/* Night mode */
:root[data-display-palette='night'] .mention-capsule {
  background-color: rgba(59, 130, 246, 0.2);
  color: #60a5fa;
}

:root[data-display-palette='night'] .mention-capsule:hover {
  background-color: rgba(59, 130, 246, 0.3);
}

:root[data-display-palette='night'] .mention-capsule--self {
  background-color: rgba(59, 130, 246, 0.3);
}

:root[data-display-palette='night'] .mention-capsule--all {
  background-color: rgba(239, 68, 68, 0.2);
  color: #f87171;
}

:root[data-display-palette='night'] .mention-capsule--all:hover {
  background-color: rgba(239, 68, 68, 0.3);
}

.state-text-widget {
  display: inline;
  padding: 1px 6px;
  border-radius: 4px;
  border-bottom: 2px dashed var(--primary-color, #4098fc);
  background-color: rgba(64, 152, 252, 0.08);
  font-weight: 500;
  user-select: none;
  transition: background-color 0.15s, border-color 0.15s;
}

.state-text-widget--active {
  cursor: pointer;
}

.state-text-widget--active:hover {
  background-color: rgba(64, 152, 252, 0.18);
  border-bottom-style: solid;
}

.message-sticky-note-embed {
  --sticky-note-accent: #64748b;
  display: block;
  max-width: min(500px, 100%);
  width: auto;
  padding: 0.05rem 0;
  border: none;
  border-radius: 0;
  background: transparent;
  color: inherit;
  cursor: pointer;
  text-align: left;
  transition: opacity 0.15s ease;
}

.message-sticky-note-embed:hover {
  opacity: 0.96;
}

.message-sticky-note-embed--interactive {
  cursor: default;
}

.message-sticky-note-embed:focus-within {
  outline: 2px solid color-mix(in srgb, var(--primary-color, #4098fc) 50%, transparent);
  outline-offset: 2px;
}

.message-sticky-note-embed__summary-row {
  display: flex;
  align-items: flex-start;
  gap: 0.32rem;
  list-style: none;
  cursor: pointer;
}

.message-sticky-note-embed__summary-row::-webkit-details-marker {
  display: none;
}

.message-sticky-note-embed__fold-icon {
  margin-top: 0.1rem;
  font-size: 0.9rem;
  line-height: 1;
  color: var(--chat-text-secondary, #64748b);
  transition: transform 0.16s ease;
}

.message-sticky-note-embed:not([open]) .message-sticky-note-embed__fold-icon {
  transform: rotate(-90deg);
}

.message-sticky-note-embed__body {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 0.1rem;
}

.message-sticky-note-embed__title {
  display: block;
  white-space: normal;
  font-weight: 600;
  font-size: 0.82rem;
  line-height: 1.25;
  color: color-mix(in srgb, var(--sticky-note-accent) 78%, currentColor);
}

.message-sticky-note-embed__title-btn {
  display: block;
  padding: 0;
  border: none;
  background: transparent;
  text-align: left;
  white-space: normal;
  font-size: 0.82rem;
  font-weight: 600;
  line-height: 1.25;
  color: color-mix(in srgb, var(--sticky-note-accent) 78%, currentColor);
  cursor: pointer;
}

.message-sticky-note-embed__title-btn:hover {
  text-decoration: underline;
}

.message-sticky-note-embed__content {
  display: block;
  font-size: 0.71rem;
  color: var(--chat-text-secondary, #64748b);
  line-height: 1.35;
  white-space: pre-wrap;
  word-break: break-word;
}

.message-sticky-note-embed__rich-content {
  display: block;
  font-size: 0.74rem;
  line-height: 1.45;
  color: var(--chat-text-secondary, #64748b);
  word-break: break-word;
}

.message-sticky-note-embed__rich-content :deep(p),
.message-sticky-note-embed__rich-content :deep(ul),
.message-sticky-note-embed__rich-content :deep(ol),
.message-sticky-note-embed__rich-content :deep(blockquote),
.message-sticky-note-embed__rich-content :deep(pre),
.message-sticky-note-embed__rich-content :deep(h1),
.message-sticky-note-embed__rich-content :deep(h2),
.message-sticky-note-embed__rich-content :deep(h3),
.message-sticky-note-embed__rich-content :deep(h4),
.message-sticky-note-embed__rich-content :deep(h5),
.message-sticky-note-embed__rich-content :deep(h6) {
  margin: 0 0 0.42rem;
}

.message-sticky-note-embed__rich-content :deep(p:last-child),
.message-sticky-note-embed__rich-content :deep(ul:last-child),
.message-sticky-note-embed__rich-content :deep(ol:last-child),
.message-sticky-note-embed__rich-content :deep(blockquote:last-child),
.message-sticky-note-embed__rich-content :deep(pre:last-child),
.message-sticky-note-embed__rich-content :deep(h1:last-child),
.message-sticky-note-embed__rich-content :deep(h2:last-child),
.message-sticky-note-embed__rich-content :deep(h3:last-child),
.message-sticky-note-embed__rich-content :deep(h4:last-child),
.message-sticky-note-embed__rich-content :deep(h5:last-child),
.message-sticky-note-embed__rich-content :deep(h6:last-child) {
  margin-bottom: 0;
}

.message-sticky-note-embed__rich-content :deep(ul),
.message-sticky-note-embed__rich-content :deep(ol) {
  padding-left: 1.1rem;
}

.message-sticky-note-embed__rich-content :deep(blockquote) {
  padding-left: 0.7rem;
  border-left: 2px solid color-mix(in srgb, var(--sticky-note-accent) 55%, transparent);
  color: color-mix(in srgb, currentColor 82%, transparent);
}

.message-sticky-note-embed__rich-content :deep(code) {
  padding: 0.08rem 0.28rem;
  border-radius: 4px;
  background: color-mix(in srgb, var(--chat-ic-bg, #f5f5f5) 92%, transparent);
  font-size: 0.68rem;
}

.message-sticky-note-embed__rich-content :deep(pre) {
  padding: 0.45rem 0.55rem;
  border-radius: 8px;
  background: color-mix(in srgb, var(--chat-ic-bg, #f5f5f5) 92%, transparent);
  overflow: auto;
}

.message-sticky-note-embed__rich-content :deep(pre code) {
  padding: 0;
  background: transparent;
}

.message-sticky-note-embed__rich-content :deep(.message-sticky-note-embed__image) {
  display: block;
  max-width: 100%;
  height: auto;
  margin: 0.3rem 0;
  border-radius: 8px;
}

.message-sticky-note-embed__rich-content :deep(.message-sticky-note-embed__link) {
  color: color-mix(in srgb, var(--sticky-note-accent) 72%, #2563eb);
  text-decoration: underline;
  text-underline-offset: 2px;
}

.message-sticky-note-embed__panel {
  margin-left: 0.92rem;
  margin-top: 0.08rem;
}

.message-sticky-note-embed__widget {
  width: min(var(--sticky-note-embed-width, 430px), 100%);
  height: var(--sticky-note-embed-height, auto);
  max-width: 100%;
  min-width: 0;
  min-height: 0;
  max-height: 680px;
  resize: both;
  overflow: auto;
  scrollbar-width: thin;
}

@media (hover: none), (pointer: coarse) {
  .message-sticky-note-embed {
    max-width: 100%;
  }

  .message-sticky-note-embed__panel {
    margin-left: 0;
  }

  .message-sticky-note-embed__widget {
    box-sizing: border-box;
    width: min(var(--sticky-note-embed-width, 430px), 100%);
    height: auto;
    aspect-ratio: var(--sticky-note-embed-aspect-ratio, auto);
    resize: none;
  }
}

.message-sticky-note-embed__widget :deep(.sticky-note-counter),
.message-sticky-note-embed__widget :deep(.sticky-note-slider),
.message-sticky-note-embed__widget :deep(.sticky-note-list),
.message-sticky-note-embed__widget :deep(.sticky-note-timer),
.message-sticky-note-embed__widget :deep(.sticky-note-clock),
.message-sticky-note-embed__widget :deep(.sticky-note-round) {
  padding: 4px 0;
}

.message-sticky-note-embed__widget :deep(.sticky-note-counter__btn) {
  width: 34px;
  height: 34px;
}

.message-sticky-note-embed__widget :deep(.sticky-note-counter__value) {
  width: 80px;
  height: 34px;
  font-size: 18px;
}

.message-sticky-note-embed__widget :deep(.sticky-note-counter__hint) {
  margin-top: 6px;
  font-size: 10px;
}

.message-sticky-note-embed__widget :deep(.sticky-note-slider__value-input) {
  width: 58px;
  padding: 4px;
  font-size: 14px;
}

.message-sticky-note-embed__widget :deep(.sticky-note-slider__settings-trigger) {
  height: 18px;
  margin-top: 4px;
}

.message-sticky-note-embed__widget :deep(.sticky-note-slider__settings-hint) {
  font-size: 10px;
}

.message-sticky-note-embed__widget :deep(.sticky-note-list) {
  max-height: 200px;
}

.message-sticky-note-embed__widget :deep(.sticky-note-list__item) {
  padding: 4px 6px;
  gap: 6px;
}

.message-sticky-note-embed__widget :deep(.sticky-note-list__content),
.message-sticky-note-embed__widget :deep(.sticky-note-list__edit-input) {
  font-size: 12px;
}

.message-sticky-note-embed__widget :deep(.sticky-note-list__footer-btn),
.message-sticky-note-embed__widget :deep(.sticky-note-list__add-btn) {
  font-size: 11px;
}

.message-sticky-note-embed__widget :deep(.sticky-note-timer__display) {
  font-size: 24px;
}

.message-sticky-note-embed__widget :deep(.sticky-note-timer__btn),
.message-sticky-note-embed__widget :deep(.sticky-note-timer__dir-btn),
.message-sticky-note-embed__widget :deep(.sticky-note-timer__adj-btn),
.message-sticky-note-embed__widget :deep(.sticky-note-timer__set-reset) {
  font-size: 11px;
  padding: 4px 8px;
}

.message-sticky-note-embed__widget :deep(.sticky-note-clock__circle) {
  width: 92px;
  height: 92px;
}

.message-sticky-note-embed__widget :deep(.sticky-note-clock__count) {
  font-size: 9px;
}

.message-sticky-note-embed__widget :deep(.sticky-note-clock__btn),
.message-sticky-note-embed__widget :deep(.sticky-note-clock__adj) {
  font-size: 11px;
  padding: 3px 7px;
}

.message-sticky-note-embed__widget :deep(.sticky-note-round__value) {
  font-size: 26px;
  min-width: 62px;
}

.message-sticky-note-embed__widget :deep(.sticky-note-round__nav) {
  width: 30px;
  height: 30px;
}

.message-sticky-note-embed__widget :deep(.sticky-note-round__btn),
.message-sticky-note-embed__widget :deep(.sticky-note-round__limit),
.message-sticky-note-embed__widget :deep(.sticky-note-round__limit-input) {
  font-size: 11px;
}

.message-sticky-note-embed__side {
  margin-top: 0.02rem;
  display: flex;
  flex-direction: row;
  align-items: flex-end;
  gap: 0.2rem;
  flex-shrink: 0;
}

.message-sticky-note-embed__copy-btn {
  width: 1rem;
  height: 1rem;
  border: none;
  border-radius: 3px;
  background: transparent;
  color: color-mix(in srgb, var(--chat-text-secondary, #64748b) 90%, transparent);
  font-size: 0.66rem;
  cursor: pointer;
  line-height: 1;
  opacity: 0.72;
  transition: opacity 0.15s ease, color 0.15s ease;
}

.message-sticky-note-embed__copy-btn:hover {
  opacity: 1;
  color: var(--chat-text-primary, #0f172a);
}

.message-iform-embed {
  position: relative;
  box-sizing: border-box;
  width: var(--message-iform-width);
  height: var(--message-iform-height);
  min-width: var(--message-iform-min-width, 120px);
  min-height: var(--message-iform-min-height, 72px);
  max-width: 100%;
  overflow: auto;
  border-radius: 10px;
  border: 1px solid color-mix(in srgb, var(--chat-border-mute, rgba(15, 23, 42, 0.08)) 88%, transparent);
  background: color-mix(in srgb, var(--chat-ic-bg, #f5f5f5) 88%, transparent);
  resize: both;
  scrollbar-width: thin;
  scrollbar-color: transparent transparent;
}

.message-iform-embed__scale {
  width: 100%;
  height: 100%;
}

@media (hover: none), (pointer: coarse) {
  .message-iform-embed {
    width: min(var(--message-iform-width), 100%);
    height: var(--message-iform-scaled-height, var(--message-iform-height));
    min-width: 0;
    overflow: hidden;
    resize: none;
    scrollbar-width: none;
  }

  .message-iform-embed__scale {
    width: var(--message-iform-width);
    height: var(--message-iform-height);
    transform: scale(var(--message-iform-scale, 1));
    transform-origin: top left;
  }

  .message-iform-embed::-webkit-scrollbar {
    display: none;
  }
}

.message-iform-embed::-webkit-scrollbar {
  width: 4px;
  height: 4px;
}

.message-iform-embed::-webkit-scrollbar-thumb {
  border-radius: 999px;
  background: transparent;
}

.message-iform-embed:hover {
  scrollbar-color: color-mix(in srgb, var(--chat-border-mute, rgba(15, 23, 42, 0.24)) 85%, transparent) transparent;
}

.message-iform-embed:hover::-webkit-scrollbar-thumb {
  background: color-mix(in srgb, var(--chat-border-mute, rgba(15, 23, 42, 0.24)) 85%, transparent);
}

.message-iform-embed :deep(.iform-frame) {
  border: none;
  border-radius: 10px;
  background: transparent;
  box-shadow: none;
}

.message-iform-embed :deep(.iform-frame__iframe),
.message-iform-embed :deep(.iform-frame__html) {
  border-radius: 10px;
}

:root[data-display-palette='night'] .message-iform-embed {
  border-color: color-mix(in srgb, var(--chat-border-mute, rgba(148, 163, 184, 0.35)) 85%, transparent);
  background: color-mix(in srgb, var(--chat-ic-bg, rgba(15, 23, 42, 0.45)) 75%, transparent);
}

:root[data-display-palette='night'] .message-sticky-note-embed {
  background: transparent;
}

:root:is([data-display-palette='night'], [data-custom-theme='true']) .message-sticky-note-embed--interactive .message-sticky-note-embed__widget {
  background: var(--sc-bg-elevated, #26262c);
  color: var(--sc-text-primary, #f4f4f5);
}

:root:is([data-display-palette='night'], [data-custom-theme='true']) .message-sticky-note-embed--interactive .message-sticky-note-embed__widget * {
  color: var(--sc-text-primary, #f4f4f5);
}

:root:is([data-display-palette='night'], [data-custom-theme='true']) .message-sticky-note-embed--interactive .message-sticky-note-embed__widget button {
  background: color-mix(in srgb, var(--sc-text-primary, #f4f4f5) 10%, transparent);
  color: var(--sc-text-primary, #f4f4f5);
}

:root:is([data-display-palette='night'], [data-custom-theme='true']) .message-sticky-note-embed--interactive .message-sticky-note-embed__widget button:hover {
  background: color-mix(in srgb, var(--sc-text-primary, #f4f4f5) 18%, transparent);
}

:root:is([data-display-palette='night'], [data-custom-theme='true']) .message-sticky-note-embed--interactive .message-sticky-note-embed__widget input {
  border-color: var(--sc-border-strong, rgba(255, 255, 255, 0.16));
  background: var(--sc-bg-input, #3f3f46);
  color: var(--sc-text-primary, #f4f4f5);
}

:root:is([data-display-palette='night'], [data-custom-theme='true']) .message-sticky-note-embed--interactive .message-sticky-note-embed__widget .sticky-note-slider__range {
  background: color-mix(in srgb, var(--sc-text-primary, #f4f4f5) 16%, transparent);
}

:root:is([data-display-palette='night'], [data-custom-theme='true']) .message-sticky-note-embed--interactive .message-sticky-note-embed__widget .sticky-note-slider__range::-webkit-slider-thumb,
:root:is([data-display-palette='night'], [data-custom-theme='true']) .message-sticky-note-embed--interactive .message-sticky-note-embed__widget .sticky-note-slider__range::-moz-range-thumb {
  background: var(--sc-text-primary, #f4f4f5);
}

:root:is([data-display-palette='night'], [data-custom-theme='true']) .message-sticky-note-embed--interactive .message-sticky-note-embed__widget .sticky-note-slider__bar {
  background: color-mix(in srgb, var(--sc-text-primary, #f4f4f5) 16%, transparent);
}

:root:is([data-display-palette='night'], [data-custom-theme='true']) .message-sticky-note-embed--interactive .message-sticky-note-embed__widget .sticky-note-slider__fill {
  background: color-mix(in srgb, var(--sc-text-primary, #f4f4f5) 44%, transparent);
}

:root:is([data-display-palette='night'], [data-custom-theme='true']) .message-sticky-note-embed--interactive .message-sticky-note-embed__widget .sticky-note-slider__settings-panel {
  border-color: var(--sc-border-strong, rgba(255, 255, 255, 0.16));
  background: var(--sc-bg-elevated, #26262c);
}

:root:is([data-display-palette='night'], [data-custom-theme='true']) .message-sticky-note-embed--interactive .message-sticky-note-embed__widget .sticky-note-list__item:hover {
  background: color-mix(in srgb, var(--sc-text-primary, #f4f4f5) 8%, transparent);
}

:root:is([data-display-palette='night'], [data-custom-theme='true']) .message-sticky-note-embed--interactive .message-sticky-note-embed__widget .sticky-note-clock__svg > circle:first-child {
  stroke: color-mix(in srgb, var(--sc-text-primary, #f4f4f5) 24%, transparent);
}

:root:is([data-display-palette='night'], [data-custom-theme='true']) .message-sticky-note-embed--interactive .message-sticky-note-embed__widget .sticky-note-clock__svg > circle:last-of-type {
  fill: var(--sc-bg-input, #3f3f46);
  stroke: var(--sc-border-strong, rgba(255, 255, 255, 0.16));
}

:root:is([data-display-palette='night'], [data-custom-theme='true']) .message-sticky-note-embed--interactive .message-sticky-note-embed__widget .sticky-note-clock__segment {
  fill: color-mix(in srgb, var(--sc-text-primary, #f4f4f5) 10%, transparent);
  stroke: color-mix(in srgb, var(--sc-text-primary, #f4f4f5) 24%, transparent);
}

:root:is([data-display-palette='night'], [data-custom-theme='true']) .message-sticky-note-embed--interactive .message-sticky-note-embed__widget .sticky-note-clock__segment:hover {
  fill: color-mix(in srgb, var(--sc-text-primary, #f4f4f5) 18%, transparent);
}

:root:is([data-display-palette='night'], [data-custom-theme='true']) .message-sticky-note-embed--interactive .message-sticky-note-embed__widget .sticky-note-clock__segment--filled {
  fill: color-mix(in srgb, var(--sc-text-primary, #f4f4f5) 44%, transparent);
}

:root:is([data-display-palette='night'], [data-custom-theme='true']) .message-sticky-note-embed--interactive .message-sticky-note-embed__widget .sticky-note-clock__segment--filled:hover {
  fill: color-mix(in srgb, var(--sc-text-primary, #f4f4f5) 36%, transparent);
}

:root:is([data-display-palette='night'], [data-custom-theme='true']) .message-sticky-note-embed--interactive .message-sticky-note-embed__widget .sticky-note-clock__count {
  fill: var(--sc-text-primary, #f4f4f5);
}

:root[data-display-palette='night'] .message-sticky-note-embed__content {
  color: color-mix(in srgb, var(--chat-text-secondary, #94a3b8) 95%, transparent);
}

:root[data-display-palette='night'] .message-sticky-note-embed__rich-content {
  color: color-mix(in srgb, var(--chat-text-secondary, #94a3b8) 95%, transparent);
}

:root[data-display-palette='night'] .message-sticky-note-embed__rich-content :deep(code),
:root[data-display-palette='night'] .message-sticky-note-embed__rich-content :deep(pre) {
  background: color-mix(in srgb, var(--chat-ic-bg, rgba(15, 23, 42, 0.42)) 82%, transparent);
}

:root[data-display-palette='night'] .message-sticky-note-embed__copy-btn {
  color: color-mix(in srgb, var(--chat-text-secondary, #94a3b8) 92%, transparent);
}

:root[data-display-palette='night'] .message-sticky-note-embed__copy-btn:hover {
  color: color-mix(in srgb, var(--chat-text-primary, #e2e8f0) 96%, transparent);
}

.state-text-widget--active:active {
  background-color: rgba(64, 152, 252, 0.28);
}

:root[data-display-palette='night'] .state-text-widget {
  background-color: rgba(64, 152, 252, 0.12);
  border-bottom-color: rgba(64, 152, 252, 0.6);
}

:root[data-display-palette='night'] .state-text-widget--active:hover {
  background-color: rgba(64, 152, 252, 0.25);
}

/*
 * 聊天装扮（Chat Skin）。DOM 契约与扩展点见 doc/chat-skin.md：
 * 装扮以内联样式作用在单条消息的 .chat-item / .content / .name 上，这里只放结构性规则。
 */
.chat-item--chat-skin-compact {
  position: relative;
  isolation: isolate;
}

.chat-item--chat-skin {
  min-width: 0;
  max-width: 100%;
  box-sizing: border-box;
}

.chat-item--chat-skin .content {
  max-width: 100%;
  box-sizing: border-box;
}

.chat-item--chat-skin-compact.chat-item--chat-skin-surface {
  padding: var(--sc-chat-skin-compact-padding, 0.2rem 0.5rem);
  border-radius: var(--sc-chat-skin-compact-radius, 0.4rem);
}

.chat-item--chat-skin-layered .message-action-bar,
.chat-item--chat-skin-layered .editing-self-actions,
.chat-item--chat-skin-layered .message-swipe-reply-indicator,
.chat-item--chat-skin-layered .chat-item__select-checkbox {
  z-index: 2;
}

.chat-item--chat-skin.chat-item--selected,
.chat-item--chat-skin.chat-item--relocate-target {
  outline: 2px solid rgba(59, 130, 246, 0.55);
  outline-offset: -2px;
}

.chat-item--chat-skin.chat-item--relocate-target {
  outline-color: rgba(16, 185, 129, 0.6);
}

.viewer-edit-message-image::before {
  background-image: url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24' fill='none'%3E%3Cpath d='M4 20h4l10.5-10.5a2.121 2.121 0 0 0 0-3l-1-1a2.121 2.121 0 0 0-3 0L4 16v4Z' stroke='%23fff' stroke-width='1.8' stroke-linejoin='round'/%3E%3Cpath d='m13 7 4 4' stroke='%23fff' stroke-width='1.8' stroke-linecap='round'/%3E%3C/svg%3E");
  background-repeat: no-repeat;
  background-position: center;
  background-size: 16px 16px;
  content: '';
  color: transparent;
  display: block;
  font-size: 0;
  width: 20px;
  height: 20px;
  line-height: 0;
}
</style>
