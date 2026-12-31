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

同一完成态响应可包含 `log_pdf_missing_fonts`（字符串数组，最多 32 项），列出后台 Chromium 按名称未能加载的系统字体。仅检查有限数量的具体字体栈，不代表逐字验证或客户端与服务器完全一致。平台字体或实际使用的样式包字体加载失败时，后台任务失败，不发布回退排版的 PDF。

新发布快照的消息锚定元素包含可选 `anchorNodeId`，只引用本次发布生成的公开消息节点 ID，不包含聊天消息 ID。章节端点不带该字段；旧快照没有可靠的锚点信息，保留原分页，重新发布后可使用同页规则。

## 来源内容过滤

服务端在工程能力中返回 `supportsSourceContentFilters: true` 时，世界管理者可以在「章节与来源」中为单个片段开启 `LogSourceSpec.removeDiceCommands`（移除掷骰指令）和 `removeImages`（移除图片）。两者默认关闭，关闭时省略字段，旧草稿与旧游标不变；旧服务端会拒绝含未知字段的草稿，因此缺少该能力时前端不显示选项。

过滤只发生在读取片段时（`service/log_source_filter.go`），不修改消息、附件、排除集合或草稿元素。顺序为：来源范围与手动排除 → 工程正文覆盖 → 掷骰指令判定 → 移除图片。指令判定与标准导出共用同一规则和 `export.diceCommandPrefixes`，机器人消息和多行消息保留。移除图片后没有内容的消息整条移除；图文消息保留文字和富文本结构；消息内展开的便签、线索按同样规则去掉图片。工作台、发布、PDF 和标准导出使用同一过滤器，标准导出自身的选项只能在此基础上继续收窄。

消息窗口按过滤后的可见消息分页，`nextCursor` 只在后面确有可见消息时返回，并记录最后读取（而非最后显示）的位置。`message.content` 仍是可编辑的原文；展示正文不同时由 `presentation.content` 给出。被移除的消息若仍有元素锚定，响应的 `filteredAnchors: [{messageId, prevId}]` 给出它之前最近的可见消息（空串表示片段开头），客户端据此按原顺序输出元素，不改写锚点；发布快照中这类元素不带 `anchorNodeId`。引用的消息在本片段中被移除时不显示引用块。

移除图片后剩下的便签或线索链接仍按普通正文显示，不会因此展开分享内容。批量步进只在消息实际跨过过滤锚点上的元素时调整该元素，书签和视口恢复可直接定位到已排版的元素。发布进度按处理的来源消息（含被过滤的消息）和排版元素计算，公开节点仍连续编号；PDF 节点上限只计算可见消息和排版元素。

## 多频道来源

一个片段可以把最多 8 个频道合并为一条时间线。`LogSourceSpec.channelIds` 是可选数组：去重，1～8 项，`channelIds[0]` 必须等于 `channelId`；每个频道都要通过原有的公开、可读和同世界检查。省略时视为 `[channelId]`；只剩一个频道时，前端和服务端都回到只有 `channelId` 的旧格式，所以单频道草稿的字节内容不变。服务端只通过 `logSectionChannels` 读取频道列表，前端只通过 `sectionChannels` 读取。支持该能力的服务端在工程能力中返回 `supportsMultiChannelSources: true`；缺少该能力时，前端把多频道片段视为只读，不发送排序、重定位或来源修改。

服务端返回 `supportsChannelSequence: true` 时，世界管理者可以在「章节与来源」中为多频道片段设置 `LogSourceSpec.mergeMode`：

- 省略或 `time`（默认）：按发送时间合并，比较各频道当前首条消息的 `created_at`、频道在 `channelIds` 中的位置、`id`。
- `channel`：按 `channelIds` 顺序逐个读完频道，跳过没有可见消息的频道。拖动频道或用上下方向键调整先后，首项同步写入 `channelId`。只调整当前片段，不改聊天记录、元素锚点或其他片段。

两种方式均保留频道内部的 `(display_order, created_at, id)` 顺序。默认模式及单频道保存时省略 `mergeMode`。改变模式或频道顺序后从首页重载，不复用旧游标。

悄悄话可见性按频道分别判定后合并。分页时服务端按需从各频道取 `limit+1` 条，游标记录每个频道已消费的位置（`channels`）；单频道片段的游标格式不变，也不接受带 `channels` 的游标。合并片段的 `sourceVersion` 是全部频道版本的散列，只能比较是否相等，不能比较大小。定位到某条消息的目标窗口按合并顺序取前后各 20 条。截止时间后的计数与“延长至最新消息”对所有频道求和；任一来源频道变化都会发出 `log-project-source-changed`。发布、公开页、PDF、校对和标准导出共用同一个归并迭代器，顺序与工作台一致。

排序只在同一频道内进行。`message.reorder.log` / `message.relocate.batch` 的目标若落到另一个频道，返回 `CROSS_CHANNEL_REORDER`（“只能在同一频道的消息之间调整”）。工作台的上移、下移跳过其他频道，按同频道的相邻消息计算；没有同频道邻居时按钮禁用，提示同一文案。合并片段的最终位置由服务端归并决定，工作台提交后重新加载窗口，再滚动到被移动的消息并闪烁 1.2 秒；不会为此改写元素锚点。排除消息时，元素锚点的上下邻居按合并顺序查找。涉及多个频道的写操作按频道 ID 顺序锁定 `log_channel_versions` 行。

排序历史：`sourceHead` 链按“片段 + 频道”分别维护，链头记录本频道的版本；请求里的 `history.sourceVersion` 和回执中的 `source_version` 仍是片段版本（合并片段为散列）。因此在同一合并片段里交替移动两个频道的消息，各自的撤销链都不会失效；外部修改改变片段版本后，历史照旧清空。单频道片段的片段版本就是频道版本，行为不变。

`LogDraft.channelMarks` 是按来源频道 ID 存放的显示覆盖：`{ label?, color? }`，`label` 去掉首尾空白后最多 40 个字符且不含控制字符，`color` 为 `#RRGGBB`。最多 64 项，键必须是草稿某个片段正在使用的频道；空标识和不再使用的频道在前端每次修改与三方合并后自动清理。前后端的校验规则和错误文案一致，标识计入 2MB 草稿上限。未设置时，名称使用频道原名，颜色由频道 ID 计算（`hsl(hue 62% 52%)`，前后端同一公式）。显示规则 `match.channelId` 可按来源频道匹配。

发布快照新增频道表 `channels: [{label, color}]`，消息节点用 `channelIndex` 引用表中的下标；快照不含频道 ID 或消息 ID。只有合并片段的节点带 `channelIndex`，对应片段带 `multiChannel: true`。旧快照没有频道表，公开页不显示频道标识，重新发布后可用。

标准导出新增 `channelLabels`（布尔，默认开启，只对含合并片段的草稿生效）：txt 在每条消息前加 `[频道名]`，docx 和 html 在消息左侧显示频道色条和名称；json 始终包含 `channel_id`、`channel_name`。开启“合并相邻消息”时，频道切换处重新开始合并。

当前不支持跨频道手动微调合并顺序，也没有 `mergeTimeOverrides` 一类字段。
