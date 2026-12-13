# 保存与分享

## 选择对象

以下五类资源都传 `worldId`。读列表省略 `resourceId`，读详情传它并查看 `item`。保存时省略它会新建，带上它才是更新。更新只传需要改动的字段，空值可能清除内容。

| 用户想做什么 | 读取 → 保存 | 关键字段与边界 |
| --- | --- | --- |
| 存档这场跑团 | `battle_report_read` → `battle_report_save` | 新建需 `channelId`，`title`、`content` 和真实场次时间。战报在世界内共享 |
| 管理道具或秘密 | `clue_read` → `clue_save` | `title`、`content`。修改需最新 `expectedRevision`，分发另做 |
| 记录 NPC 别名 | `glossary_read` → `glossary_save` | 用 `query` 查重，写 `keyword`、`aliases`、`description`。外挂来源只读 |
| 改频道角色名 | `identity_read` → `identity_save` | 需 `channelId`，改 `displayName`。仅在已有委托权限下传 `targetUserId` |
| 记待办或置顶 | `note_read` → `note_save` | 需 `channelId`，可改 `title`、`content`、`contentText`、`color`、`isPinned`，不能改可见名单 |

例如“把《下次准备》置顶”，先在目标频道查到唯一便签并核对详情，再调用 `note_save({"worldId":"W","channelId":"C","resourceId":"R","isPinned":true})`。不要回传整篇正文。没找到时不要创建同名空便签。

## “把调查材料做成线索”

用 `clue_read` 的 `keyword` 查重，不传 `channelId`。`clue_save` 新建的是未发布线索。按素材选择正文 `content`、图片 `imageAttachmentId` 或嵌入地址 `embedUrl`，依照当前 schema 设置 `kind` 和 `contentFormat`。主持人备注只放 `managerNote`，不要拼入玩家正文。编辑时将最新 `revision` 传给 `expectedRevision`。没有任意修改管理者或授权名单的工具。

## “把线索只给小林”

1. 用 `clue_read` 核对线索、现有可见性和 `publishSeq`。确认接收者的真实用户 ID，角色 ID 不能代替。无法唯一对应时问用户，不猜。已公开时说明当前范围，定向揭示不能保证收回其他人的访问权。
2. `clue_visibility` 需要 `clue:write` 和 `clue:publish`。将最新 `publishSeq` 原样填入 `expectedPublishSeq`。下例仅适用于实际读到 0 的情况，U 为核实后的用户 ID。

   ```json
   {"worldId":"W","resourceId":"R","action":"reveal","userIds":["U"],"expectedPublishSeq":0}
   ```

3. 公开用 `publish`，隐藏用 `hide`，两者都省略 `userIds`。不要把定向揭示降级成公开。内容编辑和删除使用 `revision`，不能和 `publishSeq` 互换。

## “保存这份”和“用站内 AI 生成”

- 已有稿件用 `battle_report_save`，不启动 AI。核对世界共享范围，避免写入主持人私密信息。时间字段 `periodStart`、`periodEnd` 用 Unix 毫秒。
- 用户明确要启动站内生成时，用 `battle_report_generate`，需 `battle_report:write`、`battle_report:generate`、`chat:read`。说明会创建共享战报且可能计费。确认使用平台额度（`source=platform`）还是已保存的个人配置（`source=user`）。
- 传世界、频道、标题、起止毫秒和选定来源。保留返回的 `item.id`，用它作为 `battle_report_read` 的 `resourceId` 查询 `status`。仍在处理就报告已提交和 ID，不能再次生成或另存副本。

## 删除与结果核对

传真实 `resourceId` 和所属范围。只想隐藏或取消置顶时不删除。

- `battle_report_delete` 影响世界共享战报。`clue_delete` 还要 `expectedRevision`。`glossary_delete` 仅限[世界自建术语](glossary.md)。
- `identity_delete` 核对目标角色和共享影响。`note_delete` 仅限创建者或频道管理员。两者都要频道 ID。

遇到锁或冲突先重读，保留他人修改。只有写权限时可能只返回 ID、修订或影响范围，按实际回执报告，不宣称已读回正文。
