# 世界术语

“雾港是什么地方”查术语。“谁说过雾港”查消息。“把雾港记进设定集”才写术语。以下工具只传世界范围，**不要带 `channelId`**。读取需 `glossary:read`，写入需 `glossary:write` 以及当前世界的编辑权限。

## “列出全部术语，按分类整理”

1. `glossary_read({"worldId":"W","page":1,"limit":50})`。读取 `items` 和 `categories`，按 `hasMore` 逐页读完。限定分类加 `category`。按分类、主词、别名、简述、来源汇总，未分类单列。
2. 服务端只列有效词条，同名主词按优先级去重。报告“当前可见的有效术语”，不能把结果称为包含停用项和同名底层条目的完整备份。
3. 查一个词用 `glossary_read({"worldId":"W","query":"雾港"})`。主词、描述和别名都可能命中。核对主词和别名后用 `glossary_read({"worldId":"W","resourceId":"R"})` 读取 `item`。跨聊天和术语查证时才用综合搜索。
4. 核对 `sourceType`、`sourceName`、`canQuickEdit`。`external_library` 来自外挂术语库，只读。`world` 是世界自建项，仍受成员编辑开关约束。不要用同名新条目绕过只读限制。

## “把刚才提到的城镇和人物做成术语”

先从指定记录提取候选，区分已确认设定和角色猜测。按主词及别名查重，列出新增、更新、冲突和只读项。只要求整理时交付表格。明确要求写入时逐条执行，记录成功 ID，失败后从未完成项继续。

- 新建用 `glossary_save({"worldId":"W","keyword":"雾港","category":"地点","aliases":["旧港"],"description":"北岸的渡口。","descriptionFormat":"plain"})`。主词不能为空，主词和分类分别限制在 120、100 个字符内，避免服务端截断。
- “再加一个别名”先读详情。原来只有“旧港”时，调用 `glossary_save({"worldId":"W","resourceId":"R","aliases":["旧港","北渡口"]})`。数组整体替换，先合并去重；只改描述就省略别名。
- 匹配方式 `matchMode` 选 `plain` 或 `regex`，普通名称用前者。描述格式 `descriptionFormat` 选 `plain` 或 `rich`。展示 `display` 支持 `inherit`、`standard`、`minimal`。调整顺序用 `sortOrder`。没有要求的字段保持原值。
- 暂停匹配用 `isEnabled:false`，保留返回的 ID。停用后可能无法通过读取工具找回，恢复时用已核实的原 ID 提交 `isEnabled:true`。永久删除才用 `glossary_delete({"worldId":"W","resourceId":"R"})`。

修改后按 ID 复查可读项。没有独立的分类管理、外挂库维护或批量导入工具。修改某条的 `category` 只改变该条归类。
