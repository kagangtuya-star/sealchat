# 查记录与回顾

## “上次跑到哪了？”

1. 已知场次就用对应时间段。否则先查 `battle_report_read({"worldId":"W","channelId":"C","limit":5})`，按日期和来源核对最近一场，带 `resourceId` 取详情。没有战报或该工具时直接查聊天。
2. `chat_history({"worldId":"W","channelId":"C","scope":"ic","order":"desc","limit":30})` 从最新剧情往前找。默认排序为升序，找最近消息必须指定降序。场外约定用 `ooc`，混合记录用 `all`。若频道没有区分场内外，改用 `all`。
3. 找到场次边界后按时间正序整理。战报后的内容单独标出。只看到片段就称“最近可见记录”，不要把最后一页当完整一场。
4. 先说队伍停在哪里，再列已确认的进展、悬而未决的问题和下一步约定。注明频道与时间，区分角色推测和已发生事实。

## “那把铜钥匙是谁拿的？”

先找证据，再给结论。查消息需要 `search:read` 和 `chat:read`。

```json
{"query":"铜钥匙","worldId":"W","channelIds":["C"],"sources":["messages"],"page":1,"limit":10}
```

- 将上面的参数交给 `search`。先用原词，再试“钥匙”等短词或人物别名。查设定时可选 `glossary`、`clues`、`battle_reports`、`notes`、`identities`。显式指定未授权来源会报错。来源不明时省略 `sources`，检查 `searchedSources` 和 `skippedSources`。
- 搜内容必须给 `worldId`。限定频道用复数 `channelIds`。搜索按时间倒序，摘要只用于定位。用 `chat_history` 读命中前后的对话，或用对应读取工具查详情。查持有人时继续核对后续转交、失窃或消耗记录。
- 没有搜索工具时，在用户指定的频道和时段读聊天。证据不足就报告“最后一次确认由谁持有”，注明查到的范围。

## “还可以搜什么？”

`search` 的 `sources` 还支持 `worlds`、`channels` 和 `audio_assets`。只有 `worlds` 可省略 `worldId`。查公开世界可加 `includePublic:true`。消息按需选 `match` 的 `exact` 或 `fuzzy`，查归档加 `includeArchived:true`。用 `scope` 区分场内外。仅在明确要跨频道检索时省略消息、便签或身份的 `channelIds`。世界术语要看分类、来源或编辑别名时，转到[世界术语](glossary.md)。

## “统计昨晚的发言”“把整场整理成战报”

- 先确定时区和起止时间。聊天和搜索的 `from`、`to` 用带时区的 RFC3339。统计用 `chat_history` 加 `"mode":"count"`，不带游标。
- 聊天续页把 `nextCursor` 放入下一次的 `cursor`，保持原账号、频道和筛选不变。按页提炼人物、事件、时间和待核实项，保留 `snapshotTo` 作为覆盖边界。不要反复加载全文。
- 搜索和普通列表按 `hasMore` 递增 `page`。搜索最多 100 页，每页最多 100 条，页码乘每页数量不超过 1000。遇到 `resultLimitReached` 缩小时段或细化关键词。
- 明确场次后可用 `battle_report_context` 获取原生总结材料，需要 `battle_report:read` 和 `chat:read`。传 `worldId`、`channelId`、`title`、`periodStart`、`periodEnd`。后两项是 **Unix 毫秒整数**，结束晚于开始。多频道按需传 `sourceChannelIds`。
- 自行归纳材料，先在对话中交付战报。该上下文调用不会创建战报或启动平台 AI。用户明确要保存或启动原生生成时再按入口的「保存与分享」操作。
