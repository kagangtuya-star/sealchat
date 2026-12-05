<script setup lang="ts">
import { computed } from 'vue'
import UserAvatarDecoration from '@/components/user-avatar-decoration.vue'
import ChatSkinLayers from '@/features/chat-skin/ChatSkinLayers.vue'
import { resolvePreviewChatSkin } from '@/features/chat-skin/chatSkinSchema'
import { buildChatSkinRenderWithAssets } from '@/features/chat-skin/chatSkinRuntime'
import type { TypingPreviewItem } from '../composables/useTypingPreview'

// 融合进消息流的输入预览：纯展示，复用正式消息 .chat-item 的布局类与聊天装扮解析，
// 不提供引用、编辑、多选、TTS 等正式消息操作，也不伪造 data-message-id。
const props = defineProps<{
  preview: TypingPreviewItem
  /** 单独传入，草稿内容变化时同一份装扮引用不会触发重新解析。 */
  chatSkin?: Record<string, any> | null
  /** 已经过预览渲染与净化的正文 HTML。 */
  html: string
  layout: 'bubble' | 'compact'
  palette: 'day' | 'night'
  skinEnabled: boolean
  isSelf: boolean
  showAvatar: boolean
  hideAvatar: boolean
  /** 无头像网格布局：名字由外层网格渲染，这里只输出正文。 */
  bodyOnly?: boolean
  truncated?: boolean
}>()

const skinRender = computed(() => buildChatSkinRenderWithAssets(
  resolvePreviewChatSkin(null, props.chatSkin, props.skinEnabled),
  {
    layout: props.layout,
    tone: props.preview.tone,
    isSelf: props.isSelf,
    palette: props.palette,
  },
))
const skinLayers = computed(() => skinRender.value?.layers || [])
const nameStyle = computed(() => {
  const skinName = skinRender.value?.nameStyle
  const color = props.preview.color
  if (skinName && Object.keys(skinName).length) {
    return color && !skinName.color ? { color, ...skinName } : skinName
  }
  return color ? { color } : undefined
})
const statusLabel = computed(() => `${props.preview.displayName} 正在输入`)
</script>

<template>
  <div
    class="chat-item chat-item--typing-preview"
    :class="[
      `chat-item--${preview.tone}`,
      `chat-item--layout-${layout}`,
      { 'chat-item--self': isSelf, 'chat-item--body-only': bodyOnly },
      skinRender?.rootClass || [],
    ]"
    :style="skinRender?.rootStyle"
    v-bind="skinRender?.rootAttrs || {}"
  >
    <ChatSkinLayers v-if="skinRender?.layout === 'compact' && skinLayers.length" :layers="skinLayers" />
    <div
      v-if="showAvatar && !bodyOnly"
      class="chat-item__avatar"
      :class="{ 'chat-item__avatar--hidden': hideAvatar }"
    >
      <UserAvatarDecoration
        :border="false"
        :src="preview.avatar"
        :decorations="preview.avatarDecorations"
        :use-text-fallback="Boolean(preview.isTemporary || preview.avatarTextStyle)"
        :text-fallback-style="preview.avatarTextStyle"
        :text-fallback-accent-color="preview.avatarTextStyle ? preview.color : undefined"
        :fallback-text="preview.displayName"
      />
    </div>
    <div class="right" :class="{ 'right--hidden-header': bodyOnly }">
      <span v-if="!bodyOnly" class="title">
        <span class="name" :style="nameStyle" data-sc-typing-preview-part="name">{{ preview.displayName }}</span>
        <span class="typing-preview-timeline__status" data-sc-typing-preview-part="status" role="img" :aria-label="statusLabel">
          <span aria-hidden="true">正在输入…</span>
        </span>
      </span>
      <div
        class="content typo typing-preview-timeline__content"
        :class="{ 'typing-preview-timeline__content--indicator': preview.indicatorOnly }"
        :style="skinRender?.contentStyle"
        data-sc-typing-preview-part="content"
      >
        <ChatSkinLayers v-if="skinRender?.layout === 'bubble' && skinLayers.length" :layers="skinLayers" />
        <span
          v-if="bodyOnly"
          class="typing-preview-timeline__status typing-preview-timeline__status--inline"
          data-sc-typing-preview-part="status"
          role="img"
          :aria-label="statusLabel"
        >
          <span aria-hidden="true">正在输入…</span>
        </span>
        <span v-if="preview.indicatorOnly" class="typing-preview-timeline__dots" aria-hidden="true">
          <span></span>
          <span></span>
          <span></span>
        </span>
        <div
          v-else
          class="typing-preview-timeline__body preview-content"
          data-sc-typing-preview-part="body"
          v-html="html"
        ></div>
        <span v-if="truncated && !preview.indicatorOnly" class="typing-preview-timeline__truncated" data-sc-typing-preview-part="truncated">
          …（预览已截断，发送后显示全文）
        </span>
      </div>
    </div>
  </div>
</template>

<style scoped lang="scss">
.typing-preview-timeline__status {
  position: relative;
  z-index: 2;
  display: inline-flex;
  align-items: center;
  align-self: center;
  font-size: 0.78em;
  font-weight: 400;
  line-height: 1.2;
  color: var(--chat-text-secondary, #6b7280);
  white-space: nowrap;
}

.typing-preview-timeline__status::after {
  content: '';
  width: 0.32rem;
  height: 0.32rem;
  margin-left: 0.3rem;
  border-radius: 999px;
  background-color: var(--primary-color, var(--sc-accent, #3388de));
  animation: typing-preview-timeline-pulse 1.4s ease-in-out infinite;
}

.typing-preview-timeline__status--inline {
  margin-right: 0.45rem;
  vertical-align: baseline;
}

/* 草稿只用一圈虚线描边与姓名旁状态区分，不改正文透明度。 */
.chat-item--layout-bubble .typing-preview-timeline__content {
  outline: 1px dashed var(--chat-preview-dot, rgba(148, 163, 184, 0.6));
  outline-offset: -1px;
}

.typing-preview-timeline__body {
  white-space: pre-wrap;
  word-break: break-word;
  overflow-wrap: anywhere;
}

.chat-item--body-only .typing-preview-timeline__body {
  display: inline;
}

.typing-preview-timeline__dots {
  display: inline-flex;
  align-items: center;
  gap: 0.22rem;
  min-height: calc(var(--chat-line-height, 1.6) * 1em);
  vertical-align: middle;
}

.typing-preview-timeline__dots span {
  width: 0.35rem;
  height: 0.35rem;
  border-radius: 999px;
  background-color: var(--chat-text-secondary, #6b7280);
  animation: typing-preview-timeline-pulse 1.2s ease-in-out infinite;
}

.typing-preview-timeline__dots span:nth-child(2) {
  animation-delay: 0.2s;
}

.typing-preview-timeline__dots span:nth-child(3) {
  animation-delay: 0.4s;
}

.typing-preview-timeline__truncated {
  display: block;
  margin-top: 0.2rem;
  font-size: 0.85em;
  color: var(--chat-text-secondary, #6b7280);
}

@keyframes typing-preview-timeline-pulse {
  0%,
  80%,
  100% {
    opacity: 0.3;
  }

  40% {
    opacity: 1;
  }
}

@media (prefers-reduced-motion: reduce) {
  .typing-preview-timeline__status::after,
  .typing-preview-timeline__dots span {
    animation: none;
    opacity: 0.7;
  }
}
</style>
