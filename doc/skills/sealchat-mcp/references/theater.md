# 小剧场

## “准备酒馆场景，等我说再切”

1. 主小剧场用 `theater_read({"operation":"summary","worldId":"W","scopeType":"world"})`。频道小剧场改用 `scopeType=channel` 并传 `channelId`。`inputChannelId` 仅指聊天上下文。
2. 用 `theater_catalog` 查房间资源和支持的对象类型。按需用 `theater_read` 的 `scene` 或 `object` 取详情，记录 revision 和 checksum。普通对象坐标以中心为锚点，不直接使用截图像素。
3. 多对象布景先用 `theater_design` 的 `validate` 校验方案。只要方案就到此为止。获准保存布景后才用设计的 `apply`，按 schema 携带最新并发字段。单项修改可用 `theater_scene` 或 `theater_object`。
4. 等用户要求切场时才执行 `theater_scene` 的 `apply`，需要写入和控制权限。执行已有动作前检查聊天等副作用。`theater_control` 的执行状态用 `execution_status` 查，截图用 `theater_capture` 的 `status` 查。需要协作端时先查 `theater_read` 的 `renderers`，核对同账号在线端及授权。

## 按任务选择 operation

下列操作均使用上面确定的房间。读取需 `theater:read`，修改布景需 `theater:write`。持久化变更先核对 `expectedRevision`，冲突后重读并为重拟的修改使用新 `mutationId`。

- **查变化**。`theater_read` 的 `events` 带 `afterRevision`。`summary` 中场景目录和对象分别分页。`theater_catalog` 的 `object_types`、`effects`、`overlays`、`limits` 提供可用类型和限制。普通对象每世界单位 24 像素，特效使用独立的 1920×1080 坐标系。
- **准备素材**。`theater_asset` 的 `media_import`、`audio_import`、`appearance_import` 分别导入图像或视频、专用音频、立绘或装饰及对话框。对应查 `theater_catalog` 的 `resources`、`audio_resources`、`appearance_resources`，等状态为 `ready` 再引用。世界小剧场的音频与演出资源需 `inputChannelId`。本地文件先看[上传步骤](stage.md)。
- **整套布景**。`theater_design` 的计划内为新场景和对象指定稳定的 `sceneId`、`objectId`，可对齐、分布、排列网格。计划上限 128 KiB，整次应用原子提交，只增加一次修订。
- **单个场景**。`theater_scene` 支持 `create`、`update`、`duplicate`、`reorder`、`delete` 和 `folders_update`。改基础字段用 `field_update`，改表面用 `surface_update`，绑定或清除已有嵌入用 `surface_embed_set`、`surface_embed_clear`。叠层、音乐、转场、序列分别用 `overlay_update`、`music_update`、`transition_update`、`sequence_update`。
- **角色和物件**。`theater_object` 支持 `create`、`bind_character`、`update`、`batch_update`、`toggle`、`duplicate`、`delete`。复制包含子树。`content`、`actions`、`embedEventBindings` 各自整体替换，先读旧值。iframe 引用已有嵌入，用精确事件主题绑定已保存动作。
- **现场执行**。`theater_control` 需 `theater:control`。`apply_scene` 直接切场，`trigger_action`、`trigger_sequence` 执行已保存动作或序列。聊天副作用另需 `theater:chat`。按 `executionId` 查询或用 `cancel_execution` 取消，已完成步骤可能仍生效。
- **查看与截图**。同账号同房间有多个协作端时，按 `rendererId` 选择。`theater_view` 用 `get` 读取本地视图，`camera_set`、`fit_scene`、`focus_object`、`select_objects`、`clear_selection` 另需控制权限，不修改共享布景。`theater_capture` 需 `theater:capture`，用 `capture` 发起、`status` 查询、`cancel` 取消。返回 `partial` 时注明缺失图层，不能据此判定 iframe 为空。
