# 大文件导航

按任务选一行，在对应文件内搜索符号，先读定义和调用点。涉及跨文件行为时再打开该组的联查页。目录内的 `AGENTS.md` 仍适用。

## [聊天、输入与消息收发](chat.md)

| 任务 | 文件 | 搜索符号 |
| --- | --- | --- |
| 聊天页面、消息窗口 | [chat.vue](../../ui/src/views/chat/chat.vue) | `fetchLatestMessages`、`performSend` |
| 连接、频道与消息请求 | [chat.ts](../../ui/src/stores/chat.ts) | `channelSwitchTo`、`sendAPI` |
| 消息正文、引用与操作 | [chat-item.vue](../../ui/src/views/chat/components/chat-item.vue) | `parseContent`、`openContextMenu` |
| 富文本与提及 | [ChatInputRich.vue](../../ui/src/views/chat/components/inputs/ChatInputRich.vue) | `parseIncomingRichContent`、`onUpdate` |
| 混合输入、光标与标记 | [ChatInputHybrid.vue](../../ui/src/views/chat/components/inputs/ChatInputHybrid.vue) | `syncDomToModel`、`getSelectionRange` |
| 消息行与输入区样式 | [chat.scoped.scss](../../ui/src/views/chat/styles/chat.scoped.scss) | `.message-row__surface--tone-ic`、`.chat-input-editor-row--minimal` |
| WebSocket 分发、出站队列 | [chat_websocket.go](../../api/chat_websocket.go) | `websocketWorks`、`outboundWriter` |
| 消息查询、写入与排序 | [chat_api_message.go](../../api/chat_api_message.go) | `apiMessageList`、`apiMessageCreate` |
| 讨论区权限、归档、删除与发言守卫 | [channel_discussion_lifecycle.go](../../service/channel_discussion_lifecycle.go) | `ChannelDiscussionSendGuard`、`ChannelDiscussionUpdate`、`ChannelDiscussionDelete` |
| 讨论区失效与草稿清理 | [channel_discussion.go](../../api/channel_discussion.go)、[store.ts](../../ui/src/features/channel-discussion/store.ts) | `404 not_found` 仅在确认内部频道已删除时附带 `deletedId`；客户端核对目标 ID 后才清草稿。普通 404 和 `channel-discussion-updated` 的 `access_lost`（仅讨论区 ID）清可见缓存，保留草稿。 |

## [剧场舞台与导入](theater.md)

| 任务 | 文件 | 搜索符号 |
| --- | --- | --- |
| 舞台交互与渲染 | [StageApp.vue](../../ui/src/views/theater/stage/StageApp.vue) | `handleSceneClick`、`syncObjects` |
| 场景、对象和撤销 | [StageStore.ts](../../ui/src/views/theater/stage/StageStore.ts) | `applyScene`、`beginObjectEdit` |
| CCFOLIA 导入 | [theater_ccfolia_import.go](../../service/theater_ccfolia_import.go) | `importCCFOLIATheaterPackage`、`convertCCFOLIABackup` |

## [角色卡、音频、日志与配置](workflows.md)

| 任务 | 文件 | 搜索符号 |
| --- | --- | --- |
| 角色卡面板与模板 | [CharacterCardPanel.vue](../../ui/src/views/chat/components/CharacterCardPanel.vue) | `openCharacterSheetWindow`、`handleSaveTemplate` |
| 角色卡绑定与同步 | [characterCard.ts](../../ui/src/stores/characterCard.ts) | `bindIdentity`、`syncCardForIdentity` |
| 音频资产管理 | [AudioAssetManager.vue](../../ui/src/components/audio/AudioAssetManager.vue) | `handleSaveAsset`、`confirmBatchDelete` |
| 音轨播放与同步 | [audioStudio.ts](../../ui/src/stores/audioStudio.ts) | `playTrack`、`applyRemotePlayback` |
| 音频资源与播放状态 | [audio_domain.go](../../service/audio_domain.go) | `AudioListAssets`、`AudioUpsertPlaybackState` |
| 日志排版、校对与打印 | [LogWorkbench.vue](../../ui/src/views/log/components/LogWorkbench.vue) | `onFrameEvent`、`startBrowserPrint` |
| 导出内容与格式 | [export_formatter.go](../../service/export_formatter.go) | `buildExportPayload`、`getFormatter` |
| 配置读取与写回 | [config.go](../../utils/config.go) | `ReadConfig`、`WriteConfigChecked` |

## 应用、世界与偏好

| 任务 | 文件 | 搜索符号 |
| --- | --- | --- |
| 全局宿主与主题 | [App.vue](../../ui/src/App.vue) | `hideGlobalHosts`、`themeOverrides` |
| 顶栏、频道选择和在线状态 | [header.vue](../../ui/src/views/components/header.vue) | `channelSelect`、`handlePresenceRefresh` |
| 世界列表与切换 | [WorldLobby.vue](../../ui/src/views/world/WorldLobby.vue) | `refreshCurrentMode`、`enterWorld` |
| 关键词导入与分类 | [WorldKeywordManager.vue](../../ui/src/views/world/WorldKeywordManager.vue) | `parseStructuredImport`、`handleSaveCategoryPriority` |
| 线索权限与揭示 | [world_clue.go](../../service/world_clue.go) | `effectiveWorldClueAccess`、`WorldClueReveal` |
| 显示设置编辑与自动保存 | [DisplaySettingsModal.vue](../../ui/src/views/chat/components/DisplaySettingsModal.vue) | `scheduleAutoSave`、`handleSaveSettings` |
| 偏好恢复与持久化 | [display.ts](../../ui/src/stores/display.ts) | `parseStoredSettings`、`persist` |
| 便签编辑、保存与释放 | [StickyNote.vue](../../ui/src/views/chat/components/StickyNote.vue) | `beginEditing`、`saveAndReleaseEditing` |
| 便签分组、打开与迁移 | [StickyNoteManager.vue](../../ui/src/views/chat/components/StickyNoteManager.vue) | `openNote`、`handleMigration` |

## 内置工具、模板与示例

| 任务 | 文件 | 搜索符号 |
| --- | --- | --- |
| 忍神谋位提交与揭晓 | [shinobigami-plotboard/index.html](../../builtin/channel-embed-tools/shinobigami-plotboard/index.html) | `submitPlot`、`revealRound` |
| 忍神角色卡模板 | [sealchat-shinobigami-template-v1.html](../../doc/template/sealchat-shinobigami-template-v1.html) | `buildDerivedPatch`、`confirmXlsxImport` |
| COC7 角色卡模板 | [sealchat-default-template-v3-coc7th.html](../../doc/template/sealchat-default-template-v3-coc7th.html) | `calculateSkillPoint`、`performSkillRoll` |
| 校园管理示例（本地可选） | [magaambya-campus-manager.html](../../doc/examples/magaambya-campus-manager.html) | `connectEmbed`、`renderAll` |

收录 2,000 行以上的源码，排除依赖和构建产物。移动文件或重命名符号时更新对应条目。
