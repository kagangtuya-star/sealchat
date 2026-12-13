# 音频与文件

先区分用户想找素材、准备场景，还是立刻改变玩家看到或听到的内容。只执行对应的一段。

## “暂停这间房的音乐”

1. `audio_state({"worldId":"W","channelId":"C"})` 读取实际播放范围。若当前是全世界播放，告诉用户暂停会影响其他频道，先明确范围。已经暂停就直接报告。
2. 用 `audio_update` 提交同一世界和频道，将返回的 `scopeType`、`scopeId`、`revision` 分别填入 `expectedScopeType`、`expectedScopeId`、`expectedRevision`，再加 `"isPlaying":false`。不要重置其他音轨或位置。
3. 换曲前用 `audio_assets({"worldId":"W","query":"雨声"})` 核实可用资源，按工具 schema 组装音轨。仅当明确切换播放范围时传 `worldPlaybackEnabled`。报告实际影响范围和新修订。

播放、定位、循环、倍速分别用 `isPlaying`、`position`、`loopEnabled`、`playbackRate`。选场景用 `sceneId`，解除用 `clearScene`。修改 `tracks` 时先保留现有音轨的音量、静音、独奏、渐变和播放参数，再按 schema 提交完整列表。

## “把本地文件传上去”

先查目标是否已有可用资源。新上传需要 `file:write` 和可安全携带凭证的 multipart HTTP 客户端。只有 MCP 工具时，引导用户通过站点相应模块上传，再查业务资源。不要要求在对话里提供 Key。

| 文件 | `file_upload_info` 的 `profile` | 上传后使用响应的 `id` |
| --- | --- | --- |
| 线索图、头像 | `attachment` | `clue_save.imageAttachmentId` 或 `identity_save.avatarAttachmentId` |
| 音频 | `audio` | `audio_asset_import` 或 `theater_asset` 的 `audio_import` |
| 舞台图片、视频 | `theater_media` | `theater_asset` 的 `media_import` |
| 嵌入源码 | `text` | `embed_save.sourceUploadId` |
| 频道应用 ZIP | `channel_app` | `channel_app_manage` 的 `packageUploadId` |

例如先调 `file_upload_info({"profile":"theater_media"})`。核对 `maxBytes` 和所需模块写权限，只向当前可信站点按返回的 `method`、`path`、`field` 上传单个文件，保留路径中的查询参数。不能用 Base64、本地路径字符串或远程 URL 代替文件。

HTTP 201 只表示暂存。导入类工具用该 `id` 作 `uploadId`，绑定类按表填字段。成功后使用业务资源 ID，不能重复消费临时 ID。中断后先查目标状态。只在用户明确要丢弃未绑定文件时用 `file_discard`。

世界音频用 `audio_asset_import` 传 `worldId` 和 `uploadId`，可指定 `name`、`folderId`、`tags`、`description`、`visibility`。用返回的 `assetId` 在 `audio_assets` 中核对转码状态。清理本人未绑定上传用 `file_discard` 的 `uploadId`。
