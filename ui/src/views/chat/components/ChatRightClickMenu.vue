<script setup lang="tsx">
import type { MenuOptions } from '@imengyu/vue3-context-menu';
import type { User } from '@satorijs/protocol';
import { chatEvent, useChatStore } from '@/stores/chat';
import { useUtilsStore } from '@/stores/utils';
import { computed, ref, defineAsyncComponent, watch } from 'vue';
import Element from '@satorijs/element'
import { useDialog, useMessage, useThemeVars } from 'naive-ui';
import { useUserStore } from '@/stores/user';
import { useGalleryStore } from '@/stores/gallery';
import { useI18n } from 'vue-i18n';
import { isTipTapJson, tiptapJsonToPlainText } from '@/utils/tiptap-render';
import { restoreQuickFormatTextFromHtml } from '@/utils/plainQuickFormat';
import { contentUnescape } from '@/utils/tools';
import { useDisplayStore } from '@/stores/display';
import { generateMessageLink } from '@/utils/messageLink';
import { resolvePublicLinkBase } from '@/utils/publicLinkBase';
import { navigateToMessageTarget } from '@/utils/messageJump';
import { copyTextWithFallback } from '@/utils/clipboard';
import { describeMessageFavoriteError, type MessageFavoriteScope } from '@/features/message-favorites/api';
import { summarizeFavoriteBatch } from '@/features/message-favorites/presentation';
import { useMessageFavoriteStore } from '@/features/message-favorites/store';
import { useChannelDiscussionStore } from '@/features/channel-discussion/store';
const ReactionQuickPicker = defineAsyncComponent(() => import('./ReactionQuickPicker.vue'));
const EmojiPickerModal = defineAsyncComponent(() => import('./EmojiPickerModal.vue'));
const MultiNpcRepeatMessageModal = defineAsyncComponent(() => import('./MultiNpcRepeatMessageModal.vue'));

const chat = useChatStore()
const utils = useUtilsStore()
const message = useMessage()
const dialog = useDialog()
const themeVars = useThemeVars()
const display = useDisplayStore()
const { t } = useI18n();
const user = useUserStore()
const gallery = useGalleryStore()

const showEmojiPicker = ref(false);
const jumpingToChannelStart = ref(false);
const showMultiNpcRepeat = ref(false);
const multiNpcRepeatTarget = ref<{
  channelId: string;
  content: string;
  icMode: 'ic' | 'ooc';
} | null>(null);

const contextMenuClass = computed(() => (display.palette === 'night' ? 'chat-menu--night' : 'chat-menu--day'))
const contextMenuTheme = computed(() => (display.palette === 'night' ? 'default dark' : 'default'))
// 消息收藏悬浮窗（z-index 1210）打开时仍需能从右键菜单收藏消息。
const contextMenuZIndex = computed(() => Math.max(Number(chat.messageMenu.optionsComponent.zIndex) || 0, 1220))
const contextMenuOptions = computed<MenuOptions>(() => ({
  ...(chat.messageMenu.optionsComponent as MenuOptions),
  zIndex: contextMenuZIndex.value,
  theme: contextMenuTheme.value,
  mouseScroll: true,
  customClass: `sc-overlay sc-context-menu sc-message-context-menu ${contextMenuClass.value}`,
}))

const menuMessage = computed(() => {
  const raw = chat.messageMenu.item as any;
  if (!raw) {
    return {
      raw: null,
      author: null,
      member: null,
    };
  }

  const memberUser: User | undefined = raw.member?.user || raw.member?.userInfo;
  const author: User | null = raw.user || memberUser || raw.author || null;

  return {
    raw,
    author,
    member: raw.member,
  };
});

const detectContentMode = (content?: string): 'plain' | 'rich' => {
  if (!content) {
    return 'plain';
  }
  if (isTipTapJson(content)) {
    return 'rich';
  }
  return 'plain';
};

const messageContentToPlainText = (content?: string): string => {
  if (!content) return '';
  if (detectContentMode(content) === 'rich') {
    try {
      return tiptapJsonToPlainText(JSON.parse(content));
    } catch (error) {
      console.warn('富文本解析失败，回退为空文本', error);
      return '';
    }
  }
  return restoreQuickFormatTextFromHtml(contentUnescape(content)).trim();
};

const resolveWhisperTargetId = (msg?: any): string | null => {
  if (!msg) {
    return null;
  }
  const metaIds = msg?.whisperMeta?.targetUserIds;
  if (Array.isArray(metaIds) && metaIds.length > 0) {
    return String(metaIds[0]);
  }
  const metaId = msg?.whisperMeta?.targetUserId;
  if (metaId) {
    return metaId;
  }
  const list = msg?.whisperToIds || msg?.whisper_to_ids || msg?.whisperTargets || msg?.whisper_targets;
  if (Array.isArray(list) && list.length > 0) {
    const first = list[0];
    if (typeof first === 'string') {
      return first;
    }
    if (first && typeof first === 'object' && first.id) {
      return first.id;
    }
  }
  const camel = msg?.whisperTo;
  if (typeof camel === 'string') {
    return camel;
  }
  if (camel && typeof camel === 'object' && camel.id) {
    return camel.id;
  }
  const snake = msg?.whisper_to;
  if (typeof snake === 'string') {
    return snake;
  }
  if (snake && typeof snake === 'object' && snake.id) {
    return snake.id;
  }
  const target = msg?.whisper_target;
  if (target && typeof target === 'object' && target.id) {
    return target.id;
  }
  return null;
};

const buildWhisperTargetUser = (id: string, entry?: any, displayName?: string): User | null => {
  const normalizedId = String(id || entry?.id || '').trim();
  if (!normalizedId) {
    return null;
  }
  return {
    id: normalizedId,
    name: String(entry?.name || entry?.username || displayName || normalizedId).trim(),
    nick: String(entry?.nick || displayName || entry?.name || normalizedId).trim(),
    avatar: String(entry?.avatar || '').trim(),
    discriminator: String(entry?.discriminator || '').trim(),
    is_bot: Boolean(entry?.is_bot),
  };
};

const resolveWhisperTargets = (msg?: any): User[] => {
  if (!msg) {
    return [];
  }
  const metaIds = Array.isArray(msg?.whisperMeta?.targetUserIds) ? msg.whisperMeta.targetUserIds : [];
  const metaNames = Array.isArray(msg?.whisperMeta?.targetDisplayNames) ? msg.whisperMeta.targetDisplayNames : [];
  const list = msg?.whisperToIds || msg?.whisper_to_ids || msg?.whisperTargets || msg?.whisper_targets;
  if (Array.isArray(list) && list.length > 0) {
    return list
      .map((entry: any, index: number) => {
        if (typeof entry === 'string') {
          return buildWhisperTargetUser(entry, null, metaNames[index]);
        }
        return buildWhisperTargetUser(entry?.id, entry, metaNames[index]);
      })
      .filter((target: User | null): target is User => Boolean(target));
  }
  if (metaIds.length > 0) {
    return metaIds
      .map((id: string, index: number) => buildWhisperTargetUser(id, null, metaNames[index]))
      .filter((target: User | null): target is User => Boolean(target));
  }
  const singleId = resolveWhisperTargetId(msg);
  if (!singleId) {
    return [];
  }
  const single = buildWhisperTargetUser(singleId, msg?.whisperTo || msg?.whisper_to || msg?.whisper_target, msg?.whisperMeta?.targetMemberName);
  return single ? [single] : [];
};

const resolveIdentityId = (msg?: any): string | null => {
  if (!msg) {
    return null;
  }
  const direct = msg.identity || msg.identity_info || msg.identityData;
  if (direct && typeof direct === 'object' && direct.id) {
    return direct.id;
  }
  const camelRole = msg?.senderRoleId || msg?.senderRoleID;
  if (typeof camelRole === 'string' && camelRole.trim().length > 0) {
    return camelRole;
  }
  const snakeRole = msg?.sender_role_id;
  if (typeof snakeRole === 'string' && snakeRole.trim().length > 0) {
    return snakeRole;
  }
  const memberIdentity = msg?.member?.identity;
  if (memberIdentity && typeof memberIdentity === 'object' && memberIdentity.id) {
    return memberIdentity.id;
  }
  return null;
};

const isSelfMessage = computed(() => {
  const authorId = menuMessage.value.author?.id;
  if (!authorId) {
    return false;
  }
  return authorId === user.info.id;
});

const canEdit = computed(() => {
  if (isSelfMessage.value) return true;
  if (!targetUserId.value) return false;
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
      if (!canModerateTarget.value) {
        return false;
      }
      return true;
    }
  }
  return false;
});

const clueDraftContent = computed(() => messageContentToPlainText(menuMessage.value.raw?.content || ''));
const canAddToClueBox = computed(() => {
  const worldId = String(chat.currentWorldId || '').trim();
  const role = worldId ? chat.worldDetailMap[worldId]?.memberRole : '';
  return !chat.observerMode
    && Boolean(chat.curChannel?.id)
    && (role === 'owner' || role === 'admin')
    && Boolean(clueDraftContent.value.trim());
});

const canWhisper = computed(() => {
  const authorId = menuMessage.value.author?.id;
  if (!authorId) {
    return false;
  }
  return authorId !== user.info.id;
});

const resolveUserId = (raw: any): string => {
  return (
    raw?.id ||
    raw?.user?.id ||
    raw?.member?.user?.id ||
    raw?.member?.user_id ||
    raw?.member?.userId ||
    raw?.user_id ||
    ''
  );
};

const channelId = computed(() => chat.curChannel?.id || '');
const currentUserId = computed(() => user.info.id);
const targetUserId = computed(() => {
  if (!menuMessage.value.raw) {
    return '';
  }
  return menuMessage.value.author?.id || resolveUserId(menuMessage.value.raw);
});

const isArchivedMessage = computed(() => {
  const raw: any = menuMessage.value.raw;
  if (!raw) {
    return false;
  }
  return Boolean(raw.isArchived ?? raw.is_archived ?? false);
});

const viewerIsAdmin = computed(() => {
  if (!channelId.value) {
    return false;
  }
  return chat.getChannelRoleRank(channelId.value, currentUserId.value) >= 3;
});

const canModerateTarget = computed(() => (
  !!channelId.value
  && !!currentUserId.value
  && !!targetUserId.value
  && chat.canModerateTargetByRole(channelId.value, currentUserId.value, targetUserId.value)
));

const canArchiveByRule = computed(() => {
  if (!menuMessage.value.raw || !channelId.value || !targetUserId.value) {
    return false;
  }
  if (targetUserId.value === currentUserId.value) {
    return true;
  }
  if (!viewerIsAdmin.value) {
    return false;
  }
  if (!canModerateTarget.value) {
    return false;
  }
  return true;
});

const showArchiveAction = computed(() => !isArchivedMessage.value && canArchiveByRule.value);
const showUnarchiveAction = computed(() => isArchivedMessage.value && canArchiveByRule.value);
const insertTargetMessageId = computed(() => String(menuMessage.value.raw?.id || '').trim());
const isCurrentInsertTarget = computed(() => chat.isMessageInsertTarget(channelId.value, insertTargetMessageId.value));
const hasActiveInsertTarget = computed(() => (
  chat.messageInsertTarget.enabled
  && chat.messageInsertTarget.channelId === channelId.value
  && !!chat.messageInsertTarget.messageId
));
const insertTargetMenuLabel = computed(() => {
  if (isCurrentInsertTarget.value) {
    return '取消插入';
  }
  if (hasActiveInsertTarget.value) {
    return '改为插到其上';
  }
  return '新消息插到其上';
});
const canSetMessageInsertTarget = computed(() => (
  !!channelId.value
  && !!insertTargetMessageId.value
  && !isArchivedMessage.value
));
const canArchiveMessagesBefore = computed(() => (
  !!insertTargetMessageId.value
  && viewerIsAdmin.value
));
const isPinnedMessage = computed(() => {
  const raw: any = menuMessage.value.raw;
  if (!raw) {
    return false;
  }
  return Boolean(raw.isPinned ?? raw.is_pinned ?? false);
});
const viewerRoleRank = computed(() => {
  if (!channelId.value || !currentUserId.value) {
    return 0;
  }
  return chat.getChannelRoleRank(channelId.value, currentUserId.value);
});
const pinnerUserId = computed(() => {
  const raw: any = menuMessage.value.raw;
  return String(raw?.pinnedBy ?? raw?.pinned_by ?? '').trim();
});
const pinnerRoleRank = computed(() => {
  if (!channelId.value || !pinnerUserId.value) {
    return 0;
  }
  return chat.getChannelRoleRank(channelId.value, pinnerUserId.value);
});
const canPinByRule = computed(() => {
  if (!menuMessage.value.raw || !channelId.value) {
    return false;
  }
  if (isPinnedMessage.value) {
    return false;
  }
  return viewerRoleRank.value >= 2;
});
const canUnpinByRule = computed(() => {
  if (!menuMessage.value.raw || !channelId.value) {
    return false;
  }
  if (viewerRoleRank.value < 2) {
    return false;
  }
  if (!isPinnedMessage.value) {
    return false;
  }
  if (pinnerUserId.value && pinnerUserId.value === currentUserId.value) {
    return true;
  }
  return viewerRoleRank.value > pinnerRoleRank.value;
});
const canRemoveMessage = computed(() => {
  if (!menuMessage.value.raw || !channelId.value || !targetUserId.value) {
    return false;
  }
  if (isSelfMessage.value) {
    return true;
  }
  const worldId = chat.currentWorldId;
  const worldDetail = chat.worldDetailMap[worldId];
  const ownerId = worldDetail?.world?.ownerId || chat.worldMap[worldId]?.ownerId;
  const isWorldAdmin = worldDetail?.memberRole === 'owner' || worldDetail?.memberRole === 'admin' || ownerId === user.info.id;
  if (!viewerIsAdmin.value && !isWorldAdmin) {
    return false;
  }
  if (!canModerateTarget.value) {
    return false;
  }
  return true;
});

const clickArchive = async () => {
  if (!canArchiveByRule.value) {
    return;
  }
  const targetId = menuMessage.value.raw?.id;
  if (!channelId.value || !targetId) {
    return;
  }
  try {
    await chat.archiveMessages([targetId]);
    const raw: any = menuMessage.value.raw;
    if (raw) {
      raw.isArchived = true;
      raw.is_archived = true;
    }
    message.success('消息已归档');
  } catch (error) {
    const errMsg = (error as Error)?.message || '归档失败';
    message.error(errMsg);
  } finally {
    chat.messageMenu.show = false;
  }
};

const clickUnarchive = async () => {
  if (!canArchiveByRule.value) {
    return;
  }
  const targetId = menuMessage.value.raw?.id;
  if (!channelId.value || !targetId) {
    return;
  }
  try {
    await chat.unarchiveMessages([targetId]);
    const raw: any = menuMessage.value.raw;
    if (raw) {
      raw.isArchived = false;
      raw.is_archived = false;
    }
    message.success('消息已取消归档');
  } catch (error) {
    const errMsg = (error as Error)?.message || '取消归档失败';
    message.error(errMsg);
  } finally {
    chat.messageMenu.show = false;
  }
};

const clickPin = async () => {
  if (!canPinByRule.value) {
    return;
  }
  const targetId = menuMessage.value.raw?.id;
  if (!channelId.value || !targetId) {
    return;
  }
  try {
    await chat.pinMessages([targetId]);
    const raw: any = menuMessage.value.raw;
    if (raw) {
      raw.isPinned = true;
      raw.is_pinned = true;
      raw.pinnedBy = currentUserId.value;
      raw.pinned_by = currentUserId.value;
      raw.pinnedAt = Date.now();
      raw.pinned_at = raw.pinnedAt;
    }
    message.success('消息已置顶');
  } catch (error) {
    const errMsg = (error as Error)?.message || '置顶失败';
    message.error(errMsg);
  } finally {
    chat.messageMenu.show = false;
  }
};

const clickUnpin = async () => {
  if (!canUnpinByRule.value) {
    return;
  }
  const targetId = menuMessage.value.raw?.id;
  if (!channelId.value || !targetId) {
    return;
  }
  try {
    await chat.unpinMessages([targetId]);
    const raw: any = menuMessage.value.raw;
    if (raw) {
      raw.isPinned = false;
      raw.is_pinned = false;
      raw.pinnedBy = '';
      raw.pinned_by = '';
      raw.pinnedAt = undefined;
      raw.pinned_at = undefined;
    }
    message.success('消息已取消置顶');
  } catch (error) {
    const errMsg = (error as Error)?.message || '取消置顶失败';
    message.error(errMsg);
  } finally {
    chat.messageMenu.show = false;
  }
};

const clickReplyTo = () => {
  if (!menuMessage.value.raw) {
    return;
  }
  chat.setReplayTo(menuMessage.value.raw);
}

const handleQuickReaction = async (emoji: string) => {
  const messageId = menuMessage.value.raw?.id;
  if (!messageId) {
    return;
  }
  chat.messageMenu.show = false;
  try {
    await chat.addReaction(messageId, emoji);
  } catch (error) {
    const errMsg = (error as Error)?.message || '添加反应失败';
    message.error(errMsg);
  }
};

const openFullEmojiPicker = () => {
  chat.messageMenu.show = false;
  showEmojiPicker.value = true;
};

const handleFullEmojiSelect = async (emoji: string) => {
  const messageId = menuMessage.value.raw?.id;
  if (!messageId) {
    return;
  }
  showEmojiPicker.value = false;
  try {
    await chat.addReaction(messageId, emoji);
  } catch (error) {
    const errMsg = (error as Error)?.message || '添加反应失败';
    message.error(errMsg);
  }
};

const clickDelete = async () => {
  if (!chat.curChannel?.id || !menuMessage.value.raw?.id) {
    return;
  }
  const target = menuMessage.value.raw as any;
  if (isSelfMessage.value) {
    const sourceContent = typeof target?.content === 'string'
      ? target.content
      : (typeof target?.originalContent === 'string' ? target.originalContent : '');
    if (sourceContent) {
      const mode = detectContentMode(sourceContent);
      const whisperTargetId = resolveWhisperTargetId(target);
      const identityId = resolveIdentityId(target);
      const icMode = String(target.icMode ?? target.ic_mode ?? 'ic').toLowerCase() === 'ooc' ? 'ooc' : 'ic';
      chat.cacheRevokedDraft({
        messageId: String(target.id),
        channelId: chat.curChannel.id,
        content: sourceContent,
        mode,
        isWhisper: Boolean(target.isWhisper ?? target.is_whisper),
        whisperTargetId,
        icMode,
        identityId: identityId || null,
      });
    }
  }
  await chat.messageDelete(chat.curChannel.id, menuMessage.value.raw.id)
  message.success('撤回成功')
  chat.messageMenu.show = false;
}

const performRemove = async () => {
  if (!chat.curChannel?.id || !menuMessage.value.raw?.id) {
    return;
  }
  try {
    await chat.messageRemove(chat.curChannel.id, menuMessage.value.raw.id);
    message.success('删除成功');
  } catch (error) {
    const errMsg = (error as Error)?.message || '删除失败';
    message.error(errMsg);
  } finally {
    chat.messageMenu.show = false;
  }
};

const clickRemove = () => {
  if (!canRemoveMessage.value) {
    return;
  }
  dialog.warning({
    title: '删除消息',
    content: '删除后所有成员将无法再看到该消息，并且无法恢复，确定继续？',
    positiveText: '删除',
    negativeText: '取消',
    iconPlacement: 'top',
    contentStyle: {
      color: themeVars.value.textColor2,
    },
    maskClosable: false,
    onPositiveClick: async () => {
      await performRemove();
    },
  });
};

const clickEdit = () => {
  if (!chat.curChannel?.id || !menuMessage.value.raw?.id) {
    return;
  }
  const target = menuMessage.value.raw;
  const mode = detectContentMode(target.content || target.originalContent || '');
  const whisperTargetId = resolveWhisperTargetId(target);
  const whisperTargets = resolveWhisperTargets(target);
  const identityId = resolveIdentityId(target);
  const icMode = String(target.icMode ?? target.ic_mode ?? 'ic').toLowerCase() === 'ooc' ? 'ooc' : 'ic';
  chat.startEditingMessage({
    messageId: target.id,
    channelId: chat.curChannel.id,
    originalContent: target.content || '',
    draft: target.content || '',
    mode,
    isWhisper: Boolean(target.isWhisper ?? target.is_whisper),
    whisperTargetId,
    whisperTargets,
    icMode,
    identityId: identityId || null,
  });
  chat.messageMenu.show = false;
}

const clickResizeImage = () => {
  if (!chat.curChannel?.id || !menuMessage.value.raw?.id) {
    return;
  }
  const target = menuMessage.value.raw;
  chatEvent.emit('message-image-resize-enter' as any, {
    messageId: target.id,
    channelId: chat.curChannel.id,
  } as any);
  chat.messageMenu.show = false;
};

const clickCopy = async () => {
  const copyText = messageContentToPlainText(menuMessage.value.raw?.content || '');
  const copied = await copyTextWithFallback(copyText);
  if (copied) {
    message.success("已复制");
  } else {
    message.error('复制失败');
  }
}

const clickAddToClueBox = () => {
  if (!canAddToClueBox.value) return;
  const worldId = String(chat.currentWorldId || '').trim();
  const channelId = String(chat.curChannel?.id || '').trim();
  const content = clueDraftContent.value;
  chat.messageMenu.show = false;
  chatEvent.emit('world-clue-create' as any, {
    worldId,
    channelId,
    title: '',
    content,
    contentFormat: 'plain',
  } as any);
}

const addToMyEmoji = async () => {
  const items = Element.parse(menuMessage.value.raw?.content || '');
  for (let item of items) {
    if (item.type == "img") {
      const id = item.attrs.src.replace('id:', '');
      try {
        await gallery.addEmoji(id, user.info.id);
        message.success('收藏成功');
      } catch (e: any) {
        const errMsg = e?.response?.data?.message || e?.message || '收藏失败';
        if (errMsg.includes('已存在') || e.name === "ConstraintError") {
          message.error('该表情已经存在于收藏了');
        } else {
          message.error(errMsg);
        }
      }
    }
  }
}

const clickWhisper = () => {
  const targetAuthor = menuMessage.value.author;
  if (!targetAuthor?.id) {
    message.warning(t('whisper.userUnknown'));
    return;
  }
  if (targetAuthor.id === user.info.id) {
    message.warning(t('whisper.selfNotAllowed'));
    return;
  }
  const memberInfo = menuMessage.value.member;
  const targetUser: User = {
    id: targetAuthor.id,
    name: targetAuthor.name || (targetAuthor as any).username || '',
    nick: memberInfo?.nick || targetAuthor.nick || targetAuthor.name || '未知成员',
    avatar: memberInfo?.avatar || targetAuthor.avatar || '',
    discriminator: targetAuthor.discriminator || '',
    is_bot: !!targetAuthor.is_bot,
  };
  chat.addWhisperTarget(targetUser);
  chat.confirmWhisperTargets();
  chat.messageMenu.show = false;
};

const clickMultiSelect = () => {
  const targetId = menuMessage.value.raw?.id;
  if (targetId) {
    chat.enterMultiSelectMode(targetId);
  }
  chat.messageMenu.show = false;
};

const clickForward = () => {
  const target = menuMessage.value.raw;
  const messageId = String(target?.id || '').trim();
  const channelId = String(chat.curChannel?.id || '').trim();
  if (!messageId || !channelId) {
    message.warning('当前消息不可转发');
    return;
  }
  chat.messageMenu.show = false;
  chatEvent.emit('message-forward-open' as any, {
    sourceChannelId: channelId,
    sourceWorldId: chat.currentWorldId,
    messageIds: [messageId],
    messages: [target],
  } as any);
};

// 讨论区：只能从普通群聊频道的消息发起；讨论区内不嵌套。没有宿主面板的嵌入场景不提供入口。
const discussionStore = useChannelDiscussionStore();
const discussionMenu = computed(() => {
  const raw = menuMessage.value.raw;
  const messageId = String(raw?.id || '').trim();
  const channel = chat.curChannel as any;
  const channelId = String(channel?.id || '');
  const sendStatus = String(raw?.sendStatus || 'sent').toLowerCase();
  const available = Boolean(messageId)
    && discussionStore.hostMode !== 'none'
    && Boolean(channelId) && channelId.length < 30 && !channel?.discussionParentId
    && !chat.observerMode && Boolean(user.info.id)
    && sendStatus === 'sent' && raw?.failed !== true;
  const existing = messageId ? discussionStore.summaryByMessage[messageId] : null;
  return {
    available,
    label: existing ? '打开讨论区' : '从此消息创建讨论区',
  };
});

const discussionOpening = ref(false);
const clickDiscussion = async () => {
  const messageId = String(menuMessage.value.raw?.id || '').trim();
  chat.messageMenu.show = false;
  if (!messageId || discussionOpening.value) return;
  discussionOpening.value = true;
  try {
    await discussionStore.openForMessage(messageId);
  } catch (error) {
    message.error((error as Error)?.message || '打开讨论区失败');
  } finally {
    discussionOpening.value = false;
  }
};

// 收藏：普通消息的主入口直接操作世界收藏；个人收藏保留为独立入口。
const favoriteStore = useMessageFavoriteStore();
const favoriteMenu = computed(() => {
  const raw = menuMessage.value.raw;
  const messageId = String(raw?.id || '').trim();
  const worldId = String(chat.currentWorldId || '').trim();
  const isWhisper = Boolean(raw?.isWhisper ?? raw?.is_whisper);
  const personalId = messageId ? favoriteStore.knownFavoriteId('personal', '', messageId) : '';
  const worldIdKnown = messageId && worldId ? favoriteStore.knownFavoriteId('world', worldId, messageId) : '';
  const worldVisible = Boolean(worldId) && favoriteStore.worldManageHint(worldId, chat.worldDetailMap[worldId]?.memberRole);
  return {
    available: Boolean(messageId) && !chat.observerMode && Boolean(user.info.id),
    personalLabel: personalId ? '取消个人收藏' : '收藏到个人',
    worldVisible: worldVisible && (!isWhisper || Boolean(worldIdKnown)),
    worldLabel: worldIdKnown ? '取消世界收藏' : '收藏消息',
  };
});

watch(() => chat.messageMenu.show, (show) => {
  if (show) favoriteStore.probeWorldPermission(String(chat.currentWorldId || '').trim());
});

const clickFavorite = async (scope: MessageFavoriteScope) => {
  const messageId = String(menuMessage.value.raw?.id || '').trim();
  const worldId = scope === 'world' ? String(chat.currentWorldId || '').trim() : '';
  chat.messageMenu.show = false;
  if (!messageId || (scope === 'world' && !worldId)) return;
  const knownId = favoriteStore.knownFavoriteId(scope, worldId, messageId);
  try {
    if (knownId) {
      await favoriteStore.removeFavorite(knownId);
      message.success(scope === 'world' ? '已取消世界收藏' : '已取消个人收藏');
      return;
    }
    const summary = summarizeFavoriteBatch(scope, await favoriteStore.addMessages(scope, worldId, [messageId]));
    message[summary.type](summary.text);
  } catch (error) {
    message.error(describeMessageFavoriteError(error, knownId ? '取消收藏失败' : '收藏失败'));
  }
};

const clickCopyMessageLink = async () => {
  const msgId = menuMessage.value.raw?.id;
  const curChannelId = chat.curChannel?.id;
  const worldId = chat.currentWorldId;

  if (!msgId || !curChannelId || !worldId) {
    message.warning('无法生成消息链接');
    return;
  }

  const linkBase = resolvePublicLinkBase(utils.config);

  const link = generateMessageLink(
    {
      worldId,
      channelId: curChannelId,
      messageId: msgId,
    },
    linkBase ? { base: linkBase } : undefined,
  );

  const copied = await copyTextWithFallback(link);
  if (copied) {
    message.success('消息链接已复制');
  } else {
    message.error('复制失败');
  }

  chat.messageMenu.show = false;
};

const clickJumpToChannelStart = async () => {
  const targetChannelId = String(chat.curChannel?.id || '').trim();
  const targetWorldId = String(chat.currentWorldId || '').trim();
  if (!targetChannelId || !targetWorldId || jumpingToChannelStart.value) {
    return;
  }

  jumpingToChannelStart.value = true;
  chat.messageMenu.show = false;
  try {
    const target = await chat.messageFirst(targetChannelId);
    if (chat.curChannel?.id !== targetChannelId || chat.currentWorldId !== targetWorldId) {
      return;
    }
    if (!target?.id) {
      message.info('当前频道暂无消息');
      return;
    }
    await navigateToMessageTarget(chat, {
      worldId: targetWorldId,
      channelId: targetChannelId,
      messageId: target.id,
      createdAt: target.created_at,
      displayOrder: target.display_order,
    });
  } catch (error) {
    message.error((error as Error)?.message || '跳转频道首条消息失败');
  } finally {
    jumpingToChannelStart.value = false;
    chat.messageMenu.show = false;
  }
};

const summarizeMessageForInsertTarget = (raw?: any) => {
  const content = String(raw?.content || '').trim();
  if (!content) {
    return '该消息';
  }
  let plain = '';
  if (detectContentMode(content) === 'rich') {
    try {
      plain = tiptapJsonToPlainText(JSON.parse(content));
    } catch {
      plain = '';
    }
  }
  if (!plain) {
    plain = restoreQuickFormatTextFromHtml(contentUnescape(content));
  }
  const normalized = plain.replace(/\s+/g, ' ').trim();
  if (!normalized) {
    return '该消息';
  }
  return normalized.length > 24 ? `${normalized.slice(0, 24)}…` : normalized;
};

const clickToggleMessageInsertTarget = () => {
  if (!canSetMessageInsertTarget.value) {
    return;
  }
  if (isCurrentInsertTarget.value) {
    chat.clearMessageInsertTarget(channelId.value);
    message.success('已取消插到这条上方');
  } else {
    chat.setMessageInsertTarget({
      channelId: channelId.value,
      messageId: insertTargetMessageId.value,
      summary: summarizeMessageForInsertTarget(menuMessage.value.raw),
    });
    message.success('后续新消息将插到这条上方');
  }
  chat.messageMenu.show = false;
};

const canMultiNpcRepeat = computed(() => (
  !chat.isObserver
  && Boolean(chat.curChannel?.id)
  && typeof menuMessage.value.raw?.content === 'string'
  && menuMessage.value.raw.content.length > 0
));

const clickMultiNpcRepeat = () => {
  if (!canMultiNpcRepeat.value) {
    return;
  }
  const raw = menuMessage.value.raw;
  const channelId = String(chat.curChannel?.id || '').trim();
  const rawIcMode = String(raw?.icMode ?? raw?.ic_mode ?? 'ic').toLowerCase();
  multiNpcRepeatTarget.value = {
    channelId,
    content: String(raw.content),
    icMode: rawIcMode === 'ooc' ? 'ooc' : 'ic',
  };
  chat.messageMenu.show = false;
  showMultiNpcRepeat.value = true;
};

const clickArchiveMessagesBefore = () => {
  if (!canArchiveMessagesBefore.value) {
    return;
  }
  const targetMessageId = insertTargetMessageId.value;
  if (!targetMessageId) {
    return;
  }
  chat.messageMenu.show = false;
  dialog.warning({
    title: '归档更早消息',
    content: '将归档当前消息之前的所有未归档消息，不包含当前消息。确定继续？',
    positiveText: '归档',
    negativeText: '取消',
    iconPlacement: 'top',
    contentStyle: {
      color: themeVars.value.textColor2,
    },
    maskClosable: false,
    onPositiveClick: async () => {
      try {
        const archivedCount = await chat.archiveMessagesBefore(targetMessageId);
        if (archivedCount === 0) {
          message.info('当前消息之前没有需要归档的消息');
          return;
        }
        message.success(`已归档 ${archivedCount} 条消息`);
      } catch (error) {
        const errMsg = (error as Error)?.message || '归档失败';
        message.error(errMsg);
      }
    },
  });
};

</script>

<template>
  <context-menu
    v-model:show="chat.messageMenu.show"
    :options="contextMenuOptions">
    <div v-if="chat.messageMenu.show" class="reaction-picker-slot">
      <ReactionQuickPicker
        @select="handleQuickReaction"
        @expand="openFullEmojiPicker"
      />
    </div>
    <context-menu-item v-if="chat.messageMenu.hasImage" label="添加到表情收藏" @click="addToMyEmoji" />
    <context-menu-item v-if="!chat.messageMenu.hasImage" label="复制内容" @click="clickCopy" />
    <context-menu-item label="复制消息链接" @click="clickCopyMessageLink" />
    <context-menu-item label="转发" @click="clickForward" />
    <context-menu-item
      v-if="favoriteMenu.available && favoriteMenu.worldVisible"
      :label="favoriteMenu.worldLabel"
      @click="clickFavorite('world')"
    />
    <context-menu-item
      v-if="favoriteMenu.available"
      :label="favoriteMenu.personalLabel"
      @click="clickFavorite('personal')"
    />
    <context-menu-item v-if="canAddToClueBox" label="添加到线索箱" @click="clickAddToClueBox" />
    <context-menu-item v-if="canWhisper" :label="t('whisper.menu')" @click="clickWhisper" />
    <context-menu-item label="回复" @click="clickReplyTo" />
    <context-menu-item v-if="discussionMenu.available" :label="discussionMenu.label" @click="clickDiscussion" />
    <context-menu-item v-if="canSetMessageInsertTarget" :label="insertTargetMenuLabel" @click="clickToggleMessageInsertTarget" />
    <context-menu-item v-if="canPinByRule" label="置顶消息" @click="clickPin" />
    <context-menu-item v-if="canUnpinByRule" label="取消置顶" @click="clickUnpin" />
    <context-menu-item v-if="showArchiveAction" label="归档" @click="clickArchive" />
    <context-menu-item v-if="showUnarchiveAction" label="取消归档" @click="clickUnarchive" />
    <context-menu-item label="编辑消息" @click="clickEdit" v-if="canEdit" />
    <context-menu-item label="调整图片大小" @click="clickResizeImage" v-if="chat.messageMenu.hasImage && canEdit" />
    <context-menu-item label="多选" @click="clickMultiSelect" />
    <context-menu-item label="撤回" @click="clickDelete" v-if="isSelfMessage" />
    <context-menu-item label="删除" @click="clickRemove" v-if="canRemoveMessage" />
    <context-menu-group label="更多">
      <context-menu-item
        v-if="canMultiNpcRepeat"
        label="多NPC复读消息"
        @click="clickMultiNpcRepeat"
      />
      <context-menu-item
        label="跳转到频道首条消息"
        @click="clickJumpToChannelStart"
      />
      <context-menu-item
        label="归档该消息前的所有消息"
        :disabled="!canArchiveMessagesBefore"
        @click="clickArchiveMessagesBefore"
      />
    </context-menu-group>
  </context-menu>

  <MultiNpcRepeatMessageModal
    v-if="multiNpcRepeatTarget"
    v-model:show="showMultiNpcRepeat"
    :channel-id="multiNpcRepeatTarget.channelId"
    :content="multiNpcRepeatTarget.content"
    :ic-mode="multiNpcRepeatTarget.icMode"
  />

  <EmojiPickerModal
    v-if="showEmojiPicker"
    @select="handleFullEmojiSelect"
    @close="showEmojiPicker = false"
  />
</template>

<style scoped>
.reaction-picker-slot {
  /* Keep context-menu's first height measurement stable while picker chunk loads. */
  min-height: 57px;
  box-sizing: border-box;
  padding: 6px 8px;
}

</style>
