# 频道、嵌入和应用

## “把应用放到聊天旁边”

1. 用 `channel_app_read` 的 `instance_list` 查目标频道。已有控件直接取实例 `id`。需要安装才查 `catalog`、`world_list`，用 `channel_app_manage` 按需导入或安装，再创建实例。不要顺带重置令牌。
2. 若用户要的是频道嵌入，先用 `embed_read`、`embed_catalog` 核对已有配置和模板。变更用 `embed_save`，需要独立的 `embed:write` 和频道管理权限。
3. 用 `workbench_read` 的 `get` 查现有布局、`canManage` 和 `layoutRevision`，用 `catalog` 查支持的操作。已有布局优先用 `workbench_edit` 的 `patch_layout`，将当前布局版本传给 `expectedRevision`。应用面板的来源为 `{"type":"surface","surface":"iform","resourceId":"实例ID"}`。
4. 套用文档用 `apply_document`，先 `dryRun:true` 检查绑定，再按授权正式保存。只有明确要启用时才用 `set_mode` 切换到 `workbench`。临时聚焦面板用 `presentation`。

## “建一个地图频道，先预览再启用”

- `workbench_edit` 的 `create_channel` 传 `worldId` 和 `name`。可指定顶级父频道 `parentId` 和 `permType`（`public` 或 `non-public`）。建频道会实际写入，若只要预览就先给方案。改名用 `rename_channel` 加 `channelId`、`name`。
- `workbench_read` 的 `export` 用 `exportType=template` 复用布局，`design` 额外保留资源描述和来源频道。分享前检查 URL 和资源信息。
- 全量替换用 `save_layout`，局部更新用 `patch_layout` 的 1–64 个 `steps`。`apply_document` 传 `document` 或 `presetId` 二选一，如 `map-chat`，按需补 `bindings`。三者均支持 `dryRun`，正式提交前核对版本。
- `presentation` 的 `action` 支持 `visibility`、`spotlight`、`clear-spotlight`、`reset`。显示、隐藏、恢复默认用 `shown`、`hidden`、`default`。聚焦时 `reveal:true` 会把隐藏面板揭示给玩家。

## “给频道加个网页”

`embed_read` 带 `worldId`、`channelId`，可用 `search` 过滤。带 `resourceId` 才查详情。`embed_catalog` 用 `search`、`origin` 找模板。`embed_save` 新建时选 `url`、`embedCode`、`sourceUploadId` 或 `templateRef`，修改时带 ID 并只交变更。模板覆盖用 `templateOverrides`，单键设 null 恢复默认。不要扩大 Bridge 权限。

`embed_delete` 会永久删除源频道的控件、存储和世界共享绑定，舞台引用会失效。共享引用只能在源频道删除。仅取消共享用下方 `widget_world_share`。

## “安装或维护应用”

`channel_app_read` 需 `channel_app:read`。查模板详情用 `template_get` 加 `templateRef`，查世界安装状态用 `world_get`。区分模板、世界应用 `worldAppId` 和实例 `instanceId`。

`channel_app_manage` 需要 `channel_app:write` 和对应管理权限。按用户目标选择一项操作。

- `world_install` 可从模板或已上传 ZIP 一次安装、配置并创建实例。只授权明确需要的能力。中途失败不回滚，先看 `details.stage` 和 `details.worldAppId` 再续做。
- 分步安装用 `world_import`，升级用 `world_update_source`，来源选 `templateRef` 或 `packageUploadId`。`world_configure` 管理启用、配置和能力，区分 `merge` 与 `replace`。卸载用 `world_uninstall`。
- `instance_create`、`instance_update`、`instance_delete` 仅管理实例。网页控件用 `widget_save`、`widget_delete`。`widget_world_share` 带 `formIds` 和 `enabled` 切换世界共享。
- `platform_template_create`、`platform_template_update`、`platform_template_archive`、`platform_template_delete` 需要平台管理员和 `channel_app:admin`。`platform_template_backend_set` 还需 `channel_app:token`。`world_token_reset` 同样需要令牌授权。只在用户明确要求并有安全交付方式时执行，不在聊天中展示一次性密钥。

## “读应用数据，或让两个应用联动”

1. `channel_app_interop_read` 需 `channel_app:invoke:read`。同一世界用 `list` 找实例，`resolve` 确定目标，`describe` 查看导出方法、schema 和存储前缀。`APP_AMBIGUOUS` 时让用户选实例。`call` 传 `method` 和对应 `params`，只调只读方法。
2. `channel_app_interop_write` 需 `channel_app:invoke:write`。写方法用 `call`，可带 `requestId`。遇到 `RESULT_UNKNOWN` 先核对业务结果，不重放。
3. 读取导出存储用 `storage_list` 加 `prefix` 或 `storage_get` 加 `key`，另需 `channel_app:storage:read`。`storage_set`、`storage_delete` 仅限可写前缀，另需 `channel_app:storage:write` 和真实 `ifRevision`，0 只用于新建。
4. `binding_list` 按 `sourceInstanceId` 查绑定。`binding_set`、`binding_delete` 还需 `alias`。区分个人和实例级作用范围，实例级需要管理权限。
