# 聊天联查

[文件入口](README.md) · [聊天约束](../../ui/src/views/chat/AGENTS.md)

下表从 [chat.vue](../../ui/src/views/chat/chat.vue) 起查。页面持有当前消息窗口，频道、身份及请求方法见 [chat.ts](../../ui/src/stores/chat.ts)。

| 现象 | 先查 | 再查 |
| --- | --- | --- |
| 切频道后残留草稿或编辑状态 | `handleChannelContextCleared`、`persistOwnedSessionDraft` | `tryAutoRestoreSessionDraft` 与 store 的 `channelSwitchTo`，核对草稿归属 |
| 首屏空白、历史断页 | `fetchLatestMessages`、`loadOlderMessages`、`loadNewerMessages` | `latestMessagesFetchEpoch`、`displayOrderRevision` 与 store 的 `messageList` |
| 搜索跳转错位 | `handleSearchJump`、`locateMessageForJump` | 按分支查 `loadJumpContextByMessageId` 或 `loadMessagesByCursor` |
| 拖拽后乱序 | `applyReorderPayload`、`refreshLoadedDisplayOrders` | 重置时核对普通和置顶行、游标、阅读位置。批量读序号走 [apiMessageOrderGet](../../api/message_order.go) |
| 发送、编辑或重试 | `performSend`、`saveEdit`、`retrySendMessage` | 分清 `messageCreate` 和 `messageUpdate`，核对回执与 `clearComposerAfterSendAck` |
| 收到重复消息、撤回或移除 | `chatViewMessageHandlers`、`message-deleted`、`message-removed` | 撤回与移除分开查。联查 `rows`、`pinnedRows`、引用和 `archivedMessagesRaw` |
| 身份、IC/OOC、导入导出 | `inputIcMode`、`switchCurrentIdentity` | [角色卡绑定](workflows.md) 或 `buildIdentityExportSnapshot`、`handleIdentityImportChange` |
| 嵌入或剧场专有问题 | `defineExpose`、`sendMessageForTheater` | [EmbedChatView.vue](../../ui/src/views/embed/EmbedChatView.vue) 中的 `chatViewRef` |

## 输入和显示

- 提及丢失时，在 [富文本输入](../../ui/src/views/chat/components/inputs/ChatInputRich.vue) 对照 `parseIncomingRichContent` 和 `serializeMentionNodesToTokens`。混合输入删错字符时查 [标记与选区](../../ui/src/views/chat/components/inputs/ChatInputHybrid.vue) 的 `findMentionTokenAtPosition`、`syncDomToModel`。
- 模式切换或图片丢失时查页面的 `convertRichContentToPlain`、`buildRichContentFromPlain`、`insertInlineImages`。显示异常再查 [chat-item.vue](../../ui/src/views/chat/components/chat-item.vue) 的 `parseContent`、`DOMPurify` 和 `buildQuoteSummary`。
- 布局先搜 [局部样式](../../ui/src/views/chat/styles/chat.scoped.scss) 中的实际类名。浮层或编辑器内部样式再查 [全局样式](../../ui/src/views/chat/styles/chat.global.scss)。

## 请求与回归

从 store 的 `sendAPI` 取操作名，在 [WebSocket 分发](../../api/chat_websocket.go) 搜同名分支，再读 [消息处理](../../api/chat_api_message.go) 的对应函数。例：`message.create` → `apiMessageCreate`。私聊编辑另查 `buildWhisperVisibilityDiff`。

按任务选 [加载恢复](../../ui/scripts/chat-message-load-recovery.test.mjs)、[重排](../../ui/scripts/chat-message-reorder-regression.test.mjs)、[发送回执](../../ui/scripts/chat-message-create-ack.test.mjs)、[私聊更新](../../api/message_update_whisper_test.go)。部分前端测试直接提取页面源码，移动符号时检查提取逻辑。
