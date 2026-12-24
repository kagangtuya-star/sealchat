---
name: sealchat-text-effect
description: 为 SealChat 制作、修改或检查可导入的文字特效模板 JSON，适用于聊天正文的局部动效（inline）和演出大字（stage）。
---

# SealChat 文字特效模板

按需用 `sealchat docs read text-effect --section "CSS 规则"` 查询规范，或查阅 SealChat 源码仓库的 `doc/text-effect-guide.md`。第 7、8 节分别提供两类完整示例。

## 选择效果

- `inline`：聊天、便签或线索中选中的文字，平台和世界都可导入。保留内置逐字显示，初始文字可见。脚本等选段显示完才启动，可能重播，适合持续循环。
- `stage`：标题、旁白等整条演出大字，含背景框，仅世界可导入。按 `duration`（剩余毫秒数）安排入场，结束前完整展示文字。自带入场时建议关闭内置入场。

## 实现与交付

1. 优先用 CSS。只依赖 `.root`、`.text`、`.char`、`--i`（从 0 起，不计空白）和 `--count`。关键帧名称直接写入动画属性，不通过 `var()` 传递。
2. 需要脚本时只定义 `function mount({ root, chars, duration, signal })`，返回清理函数停止动画、计时器和监听。仅操作当前实例，不改写文字或移动 `.char`，不访问网络、存储或业务接口。
3. 检查无脚本、减少动态效果和动画结束时文字仍可读；`inline` 兼顾深浅背景。
4. 交付严格 JSON，顶层为 `{"format":"sealchat-text-effect","version":1,"templates":[...]}`。用 JSON 序列化器生成并回读，逐项检查 1～100 个模板：`kind`、`name`（1～100 字符）、`css` 和 `js` 均为字符串，后两者至少一个非空，未用的填 `""`，两者合计默认不超过 1024 KiB。任一项不合格会导致整包拒绝。
