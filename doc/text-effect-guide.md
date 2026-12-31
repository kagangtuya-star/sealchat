# SealChat 文字特效模板开发指南

你要做的是：根据用户描述写一段 CSS（需要时加一段 JavaScript），并输出一个可直接导入 SealChat 的 JSON 文件。只依据本文即可完成，不需要了解 SealChat 的内部实现。

## 1. 选择类型

| `kind` | 作用对象 | 用在哪里 | 可导入到 |
| --- | --- | --- | --- |
| `inline` | 富文本中被选中的一段文字 | 聊天消息、便签、线索等正文里的强调效果 | 平台、世界 |
| `stage` | 一条完整的演出特效文字，含背景框 | 标题、旁白、技能名等短时全屏演出 | 仅世界 |

用户想让“消息里的某几个字”动起来，用 `inline`；想做“屏幕上出现的一条大字”，用 `stage`。

## 2. JSON 格式

```json
{
  "format": "sealchat-text-effect",
  "version": 1,
  "templates": [
    {
      "kind": "inline",
      "name": "青绿色",
      "css": ".text { color: #2fae94; }",
      "js": ""
    }
  ]
}
```

| 字段 | 约束 |
| --- | --- |
| `format` | 固定为 `"sealchat-text-effect"` |
| `version` | 固定为数字 `1` |
| `templates` | 1～100 个模板；一个文件可以混放两种 `kind`，但平台只接受 `inline` |
| `kind` | `"inline"` 或 `"stage"` |
| `name` | 1～100 个字符 |
| `css`、`js` | 字符串，至少一个非空；不用的写 `""`。两者合计默认不超过 1024 KiB |

- 必须是严格 JSON：没有注释和尾逗号；代码里的换行写成 `\n`，双引号写成 `\"`，反斜杠写成 `\\`。
- 任何一个模板不合格，整个文件都会被拒绝，并提示是第几个模板的问题。
- 导入后总是生成新模板并默认停用，由用户检查后启用；同名不会覆盖。不需要写 ID、作者、启用状态等字段。

## 3. CSS 规则

只使用下面三个类名和两个变量，不要依赖其他类名或标签结构：

| 名称 | 含义 |
| --- | --- |
| `.root` | 特效根元素。`stage` 中它铺满整个文字框，包含背景与装饰 |
| `.text` | 文字内容区域 |
| `.char` | 单个文字，默认 `display: inline-block`，可以直接使用 `transform` |
| `--i` | 写在 `.char` 上的序号，从 0 开始，空白不计入 |
| `--count` | 写在 `.root` 上的文字总数，子元素可直接用 `var(--count)` |

- 样式只对当前特效内的元素生效。`body`、`:root` 等外部选择器不会命中。
- `@keyframes` 名称自动隔离，不同模板可以重名。请把名称直接写在 `animation` 或 `animation-name` 里，不要通过 `var()` 传递。
- 支持 `::before`、`::after`、嵌套规则、`@media`、`@supports`、`@container`。
- 不支持 `@import`、`@font-face`、`@property`、`@layer`，也不支持 `position: fixed` 和 `sticky`，写了会被忽略。
- 尺寸用 `em`，这样会跟随用户的字号。`url()` 的地址要加引号，尽量不要引用外部资源。
- 通常不要设置 `.root` 的 `display`、`position`，也不要改 `font-size`、`line-height`、`white-space`，以免影响原有排版。
- 个别文字（如阿拉伯文、泰文）会按整词作为一个 `.char`，以保持正确字形。

## 4. JavaScript 规则

CSS 能做到就不要写脚本。需要时只定义一个 `mount` 函数，不需要 `export`：

```js
function mount({ root, chars, duration, signal }) {
  const animations = chars.map((char, i) => char.animate(
    [{ opacity: 1 }, { opacity: 0.4 }, { opacity: 1 }],
    { duration: 1600, delay: i * 80, iterations: Infinity },
  ));
  return () => animations.forEach((animation) => animation.cancel());
}
```

| 参数 | 含义 |
| --- | --- |
| `root` | 当前实例的 `.root` 元素 |
| `chars` | 当前实例全部 `.char` 元素组成的数组，顺序与 `--i` 一致 |
| `duration` | `stage` 中为本次演出的剩余毫秒数；`inline` 中通常为 `null`，只有放在演出正文里才是数字 |
| `signal` | `AbortSignal`，实例结束时触发 |

- 每次播放都会对每个实例调用一次 `mount`；同一页面可能同时存在多个实例，不要用全局变量保存状态。
- 返回一个清理函数，停止动画、定时器、`requestAnimationFrame` 和事件监听，并移除自己添加的元素。也可以用 `{ signal }` 注册监听。重播、切换模板、演出结束时都会清理。
- 只操作 `root` 和 `chars` 内的元素，不要改写文字内容，不要替换或移动 `.char`。
- 优先用 `element.animate()`；需要改样式时改 `transform`、`opacity`、`filter`、`color`。
- 没有任何 SealChat 业务接口可用，也不要访问网络、存储、Cookie 或页面其他部分。

## 5. 与内置效果的关系

- 模板与内置效果作用在不同的元素上，可以叠加。内置的出现动画、速度、语气、停顿照常工作。
- `inline`：文字由内置动画逐字显示，样式随文字出现立即生效，脚本在这段文字全部出现之后才开始，并可能在整条消息播放完后重新开始一次。因此 `inline` 适合做持续循环的效果，不要做“入场”动画，也不要让文字初始不可见。
- `stage`：样式和脚本从演出开始时生效，与内置入场、出场、整体运动、逐字节奏同时进行。脚本应根据 `duration` 安排时间，在结束前把文字完整展示出来。若模板自己负责入场，建议用户把“动画”里的入场设为“无”。
- 演出正文里的部分文字可以再叠加 `inline` 模板，两者互不影响。

## 6. 安全、兼容与性能

- 世界模板的脚本需要平台允许世界脚本，并由每位成员各自确认信任后才运行；脚本改动后需要重新确认。公开页和嵌入页不运行世界脚本。因此只有 CSS 时，文字也必须清晰可读，脚本只做增强。
- 系统要求减少动态效果时，CSS 动画直接停在结束状态，脚本不运行。请保证动画结束状态和没有动画时文字都可见。
- 模板被停用、删除或脚本出错时，正文按普通样式显示。
- 消息可能显示在深色或浅色主题上，`inline` 的颜色要在两种背景上都看得清；`stage` 默认是白色文字。
- 优先使用 `transform` 和 `opacity`；避免给每个字都加大范围 `blur()` 或多层阴影；一段文字可能有上百个 `.char`。
- 避免每秒超过 3 次的强烈闪烁。

## 7. 完整示例：纯 CSS 的 inline

效果：文字泛着青绿色微光，像低语一样依次上浮、明灭。

```json
{
  "format": "sealchat-text-effect",
  "version": 1,
  "templates": [
    {
      "kind": "inline",
      "name": "幽灵低语",
      "css": ".text {\n  color: #2fae94;\n  text-shadow: 0 0 0.35em rgba(47, 200, 165, 0.55);\n}\n.char {\n  animation: ghost 2.4s ease-in-out infinite;\n  animation-delay: calc(var(--i) * 90ms);\n}\n@keyframes ghost {\n  0%, 100% { opacity: 0.55; transform: translateY(0); }\n  50% { opacity: 1; transform: translateY(-0.14em); }\n}\n",
      "js": ""
    }
  ]
}
```

## 8. 完整示例：CSS + JavaScript 的 stage

效果：文字从四周飞入聚拢，随后像余烬一样持续发光。没有脚本时只有发光效果，文字照常可读。

```json
{
  "format": "sealchat-text-effect",
  "version": 1,
  "templates": [
    {
      "kind": "stage",
      "name": "余烬聚字",
      "css": ".text {\n  color: #ffe2b0;\n}\n.char {\n  text-shadow: 0 0 0.12em #ff9d2e, 0 0 0.4em rgba(255, 90, 0, 0.7);\n  animation: ember 1.8s ease-in-out infinite;\n  animation-delay: calc(var(--i) * -170ms);\n}\n@keyframes ember {\n  50% { text-shadow: 0 0 0.2em #ffc46b, 0 0 0.7em rgba(255, 110, 0, 0.95); }\n}\n",
      "js": "function mount({ root, chars, duration, signal }) {\n  const total = duration || 4000;\n  const enter = Math.min(900, total * 0.35);\n  const step = Math.min(60, (total * 0.3) / Math.max(1, chars.length));\n  const animations = chars.map((char, i) => {\n    const x = Math.cos(i * 2.4) * 1.6;\n    const y = Math.sin(i * 2.4) * 1.2;\n    return char.animate(\n      [\n        { opacity: 0, transform: `translate(${x}em, ${y}em) rotate(${x * 20}deg) scale(0.4)` },\n        { opacity: 1, transform: 'translate(0, 0) rotate(0deg) scale(1)' },\n      ],\n      { duration: enter, delay: i * step, easing: 'cubic-bezier(0.2, 0.9, 0.3, 1)', fill: 'backwards' },\n    );\n  });\n  return () => animations.forEach((animation) => animation.cancel());\n}\n"
    }
  ]
}
```

## 9. 可直接使用的提示词

把本文和下面这段话一起交给 AI，并替换最后一行：

```text
请阅读《SealChat 文字特效模板 AI 开发指南》，为我制作一个文字特效模板。
只输出一个严格合法、可直接导入的 JSON，不要省略号、注释或占位内容。
能用纯 CSS 实现就不要写 JavaScript；写了脚本就必须返回清理函数。
只使用 .root、.text、.char、--i、--count，并保证没有动画和脚本时文字仍然清晰可读。
我想要的效果（请说明用于聊天文字还是演出大字）：
```
