<script setup lang="ts">
import { computed, onMounted, watch } from 'vue'
import { useMessage } from 'naive-ui'
import { useChannelDiscussionStore } from './store'
import { formatDiscussionActivity } from './presentation'

const props = defineProps<{
  channelId: string
  messageId: string
}>()

const discussion = useChannelDiscussionStore()
const message = useMessage()

const summary = computed(() => discussion.summaryByMessage[props.messageId] || null)

const request = () => discussion.requestSummary(props.channelId, props.messageId)
onMounted(request)
watch(() => [props.channelId, props.messageId], request)
watch(() => discussion.summaryRevision, () => discussion.requestSummary(props.channelId, props.messageId, true))

const activity = computed(() => (summary.value ? formatDiscussionActivity(summary.value) : ''))

const handleClick = () => {
  const item = summary.value
  if (!item) return
  if (!discussion.openDiscussion(item.id)) {
    message.info('请在主界面中打开讨论区')
  }
}
</script>

<template>
  <button
    v-if="summary"
    type="button"
    class="discussion-chip"
    :class="{ 'is-archived': summary.isArchived, 'has-unread': summary.unreadCount > 0 }"
    :title="`打开讨论区：${summary.title}`"
    @click.stop="handleClick"
  >
    <span class="discussion-chip__icon" aria-hidden="true">💬</span>
    <span class="discussion-chip__title">{{ summary.title || '讨论区' }}</span>
    <span class="discussion-chip__meta">{{ activity }}</span>
    <span v-if="summary.isLocked" class="discussion-chip__tag">已锁定</span>
    <span v-if="summary.isArchived" class="discussion-chip__tag">已归档</span>
    <span v-if="summary.unreadCount > 0" class="discussion-chip__unread">{{ summary.unreadCount > 99 ? '99+' : summary.unreadCount }}</span>
  </button>
</template>

<style scoped lang="scss">
.discussion-chip {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  max-width: 100%;
  margin-top: 4px;
  padding: 3px 10px;
  border-radius: 999px;
  border: 1px solid var(--sc-border-mute, rgba(148, 163, 184, 0.35));
  background: var(--sc-bg-elevated, rgba(148, 163, 184, 0.08));
  color: var(--sc-text-secondary, inherit);
  font-size: 12px;
  line-height: 18px;
  cursor: pointer;
  text-align: left;
  transition: border-color 0.15s ease, background-color 0.15s ease;

  &:hover,
  &:focus-visible {
    border-color: rgba(14, 165, 233, 0.6);
    background: rgba(14, 165, 233, 0.08);
    outline: none;
  }

  &.is-archived {
    opacity: 0.7;
  }
}

.discussion-chip__icon {
  flex: none;
}

.discussion-chip__title {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-weight: 600;
  color: var(--sc-text-primary, inherit);
  max-width: 16em;
}

.discussion-chip__meta {
  flex: none;
  opacity: 0.8;
  white-space: nowrap;
}

.discussion-chip__tag {
  flex: none;
  padding: 0 6px;
  border-radius: 6px;
  background: rgba(148, 163, 184, 0.2);
  font-size: 11px;
}

.discussion-chip__unread {
  flex: none;
  min-width: 18px;
  padding: 0 5px;
  border-radius: 9px;
  background: #ef4444;
  color: #fff;
  font-size: 11px;
  text-align: center;
}
</style>
