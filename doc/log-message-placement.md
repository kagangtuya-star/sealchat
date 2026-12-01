# LOG 排版落点

设计态预览以 `sectionStart → (before 元素、消息、after 元素)* → sectionEnd` 排列节点。未加载完整的片段没有可选的 `sectionEnd`。消息排名仍属于频道；元素没有全局排名。单选和批量上移、下移按当前已加载的可见节点步进，每个选中消息连续段只跨过一个未选节点，未选元素不随消息移动；任一段到达视觉边界时整体不可继续移动。重定位以所点击的视觉间隙为准，消息原有的附属元素仍随行。

`message.reorder` / `message.reorder.log` 的 `after_id` 指左邻，`before_id` 指右邻。客户端可只给用户指向的一侧，服务端排除移动消息，以频道的 `(display_order, created_at, id)` 查出另一侧。两侧都指定时必须是同一真实间隙。

`message.relocate.batch` 保持原有 `message_ids`、`target_message_id`、`placement` 和 `groups` 语义。需要同时调整元素时，使用单组、`expected_versions`、`client_op_id`，并增加与 `message.reorder.log` 相同的可选 `log_draft`：

```text
log_draft: { projectId, sectionId, expectedVersion, placements: [{ elementId, anchor, order }] }
```

新锚点只能指向本次移动集合中的消息。若消息的相对顺序不变、仅需跨越元素，可省去 `target_message_id`。消息版本检查、排名更新、草稿 CAS 和幂等结果同事务提交；成功回包和幂等重放都包含 `draft_version`。无 `log_draft` 的请求不更新工程版本。

视觉步进在需要改锚时增加 `log_draft.visualStep=true`：允许同时提交多个 `groups`，每组的空 `target_message_id` 表示该组只跨元素、不改消息排名，可与真正重排的组混合。所有组仍共享 `placement`，消息集合互不重叠，非空目标互不相同且不在选中集合内。此模式的新锚点可以指向未移动的消息，但必须通过当前用户对同一来源片段的可见性、时间范围及排除规则检查；普通重定位仍只允许挂到移动消息。客户端先保存待写草稿，重新校验来源、权限和落点，再一次提交全部消息版本与草稿 CAS，成功后同步采纳消息顺序和元素锚点。

单条或批量混合移动提交后，服务端另发 `log-project-draft-changed`（`projectId`、`draftVersion`）给有设计访问权的其他普通连接。它不包含草稿、消息或元素信息；发起连接从命令回包采纳版本。频道 `message-reordered` 和 `sourceVersion` 不携带或替代工程草稿版本。

支持排版排序历史的服务端在工程能力中返回 `supportsReorderHistory: true`。工作台使用 `message.reorder.log` 或 `message.relocate.batch`，在 `log_draft` 内附加 `history: { sourceVersion, sourceHead? }`；此时 `placements` 可为空。`sourceVersion` 来自当前消息窗口，`sourceHead` 是本会话上次同工程、同频道排序返回的凭据。服务端在事务中检查来源版本、消息可见性、权限、消息 CAS 和草稿 CAS，记录移动消息在频道完整顺序中的逻辑间隙，以及本次实际改变的元素锚点和顺序。逻辑间隙不会暴露过滤掉的消息、悄悄话或旧浮点排名。

排序成功及幂等重放均返回 `draft_version` 和 `history: { token, source_version, changed }`。无元素改锚时草稿版本不增加；顺序和锚点均无变化时 `changed` 为 `false`。客户端用 `message.reorder.restore` 回放，字段为 `channel_id`、`project_id`、`section_id`、`token`、`source_head`、`expected_version`、`client_op_id`。待回放凭据必须属于同一操作者、工程及来源片段；最近凭据必须属于同一频道和排序链，且仍匹配当前来源版本。事务检查记录中的逻辑顺序和元素落点，按当前排名重新分配原间隙，必要时运行既有重平衡。成功返回 `draft_version`、`placements`、`reordered` 和下一次反向回放的 `history`，排序变化发出既有的频道重排失效通知。版本冲突时不写入任何落点。凭据数据复用消息命令的幂等记录；旧客户端省略 `history` 时保持原协议。工作台用一条最多 50 步的内存历史串接草稿、排除和排序，不随草稿保存。

聊天消息新增、编辑、删除、移出可见范围、排序、归档及取消归档时，服务端还向已登记 presence、仍有设计权限且工程使用该来源频道的连接发送 `log-project-source-changed`（`projectId`、`channelId`）。这是失效通知，不包含消息 ID、正文或悄悄话收件人；接收端合并短时间内的通知，通过现有鉴权消息接口重建当前窗口，保留草稿和阅读锚点。该通知与 presence 一样仅在当前服务进程内投递；重连、页面恢复可见和窗口重新获得焦点时以 `sourceVersion` 校验兜底。

来源仍按固定创建时间范围筛选。在旧消息前插入新消息只改变聊天排序，不回填创建时间。工作台提示截止时间后符合筛选的消息数量；用户明确选择“延长至最新消息”后，才通过现有草稿 CAS 保存扩大范围，纳入该时间段内全部符合筛选的消息。

直接移动元素只保存工程草稿的 `anchor` / `order`，不写消息排名。显式落到章节首尾会改为章节端点锚点，即使视觉顺序未变。分页预览、打印与 PDF 按视觉顺序将消息及其前后元素同页排版。整组超出空页容量时回退到逐块分页（`ANCHOR_GROUP_OVERSIZE`），仍放不下且不可继续切分的块按栏宽和可用高度缩小；组内有显式分页时尊重模板（`ANCHOR_GROUP_BREAK`）。流式排版不使用此规则。

排除消息时，服务端在同一事务内更新排除集合、元素 `anchor` / `order` 和草稿版本。元素保留排除前的视觉顺序，统一挂到下一条保留消息之前；没有下一条时挂到上一条之后，片段为空时挂到 `sectionStart`。邻居按完整来源的 `(display_order, created_at, id)` 查找，沿用来源范围、筛选、排除及悄悄话权限，独立于客户端分页。只修复本次明确排除且仍符合来源可见性条件的消息锚点；删除、撤回、范围外或无权读取的锚点仍需人工处理。

`PUT /api/v1/log/projects/:id/sections/:sectionId/exclusions` 保留原请求字段，响应在 `draftVersion` 外增加 `placements: [{elementId, anchor, order}]` 和 `undo: [{before, after}]`；此处 `anchor` 允许片段端点。客户端将 `placements` 同时合并到草稿和已保存基线，保留请求期间的新编辑。会话内撤销发送 `excluded: false` 和可选 `restore: undo`；只有元素仍处于 `after` 的锚点和顺序、且 `before` 锚点仍可见时才恢复，避免覆盖后续移动或恢复到其他排除消息。恢复记录最多 10000 条；此接口请求上限为 8MB，以容纳新旧锚点对，草稿仍限制为 2MB。旧客户端忽略新增响应字段；旧服务端只回版本号时，新客户端继续兼容。

排除与恢复均可被回放。响应中的 `changedMessageIds` 标明实际改变排除状态的消息，录入历史时只使用这些 ID。回放可带 `requireChange: true` 检查每条消息仍处于预期的排除状态；回放为重新排除时，可带 `restoreOnExclude: true` 和最新回包中的 `restore`，按同样的条件恢复锚点。缺少锚点恢复数据时只能恢复已知的排除状态。

后台 PDF（含分段 PDF 压缩包）仍可下载。若成品发生锚定组拆页，完成态的 `GET /api/v1/chat/export/:taskId` 通过可选的 `log_pdf_warnings` 返回按上述原因统计的组数；目录回填后的重新渲染替换首轮统计。导出对话框会在完成态显示这些提示。

新发布快照的消息锚定元素包含可选 `anchorNodeId`，只引用本次发布生成的公开消息节点 ID，不包含聊天消息 ID。章节端点不带该字段；旧快照没有可靠的锚点信息，保留原分页，重新发布后可使用同页规则。
