# 角色卡、音频、日志与配置联查

[返回文件入口](README.md)

## 角色卡

- 新建、改名或绑定从 [面板](../../ui/src/views/chat/components/CharacterCardPanel.vue) 的 `handleCreateCard`、`handleRenameCard`、`handleBind` 起查。切换身份后卡片不对，查 [store](../../ui/src/stores/characterCard.ts) 的 `getBoundCardId`、`syncCardForIdentity`。
- 区分卡片模板 `handleSaveTemplate` 和快照模板 `saveOverlayTemplateEditor`。回归见 [改名](../../ui/scripts/character-card-rename-regression.cjs)、[快照预设](../../ui/scripts/character-card-snapshot-preset-regression.test.mjs)。

## 音频

- 本地播放从 [audioStudio.ts](../../ui/src/stores/audioStudio.ts) 的 `playTrack` 查起。多人不同步时分开查发送 `commitPlaybackSync` 和接收 `applyRemotePlayback`，核对 `isPayloadInCurrentPlaybackContext` 与 [服务端](../../service/audio_domain.go) 的 `resolvePlaybackScope`。
- 删除被引用资源时，从 [资源管理器](../../ui/src/components/audio/AudioAssetManager.vue) 的 `confirmDeleteAsset` 查冲突提示，服务端查 `AudioGetAssetUsageSummary`、`AudioSafeDeleteAssets`。播放回归见 [自动播放同步](../../ui/scripts/audio-studio-autoplay-sync-regression.cjs)。

## 日志和导出

- [工作台](../../ui/src/views/log/components/LogWorkbench.vue) 定位漂移查 `onFrameEvent`、`onViewportAnchor`，移动消息查 `executeVisualMove`，浏览器打印查 `startBrowserPrint`、`waitForPrintLayout`。见 [锚点回归](../../ui/scripts/log-workbench-anchor-regression.cjs)。
- 聊天导出任务查 [chat.vue](../../ui/src/views/chat/chat.vue) 的 `handleExportMessages`、`pollExportTask`。文件内容异常查 [格式化服务](../../service/export_formatter.go) 的 `buildExportPayload` 和 `getFormatter`，再按格式看 `convertTipTapToHTML`、`buildPlainTextLine` 或 `buildBBCodeTextLine`。见 [格式测试](../../service/export_formatter_test.go)。

## 配置

在 [config.go](../../utils/config.go) 从 `AppConfig` 字段跟到 `ReadConfig` 的默认值和规范化逻辑，再对照 `WriteConfigChecked`。只在写盘失败时追到 `replaceConfigFile`。新增配置项时联查 [读写测试](../../utils/config_test.go) 和 [配置指南](../configuration.md)。
