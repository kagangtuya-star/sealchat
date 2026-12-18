# SealChat UI 自定义包开发指南

## 1. 适用范围

本文面向想为 SealChat 制作界面主题、世界皮肤和高级 CSS 包的开发者。

SealChat 目前有两套外观机制。传统“颜色主题”只负责一组预定义颜色字段。UI 自定义包可以继续覆盖 CSS 语义变量，也可以按页面和稳定 DOM hook 调整布局、边框、阴影、动画和组件外观。

如果你只想修改主色、聊天气泡颜色和输入框颜色，优先使用传统颜色主题。如果你需要修改登录页、聊天主界面、世界控制台、LOG、OB、Embed 或小剧场的整体视觉，应使用 UI 自定义包。

本文以 V2 脚本运行时为准，继续兼容 V1 包及旧导入文件。运行时能力、Surface、CSS/JavaScript 约束和包格式均以本文及当前源码为准。

## 2. 快速开始

仓库提供三套完整视觉主题，以及一套频道能力 API 测试主题：

- NEON//RUNNER 霓虹夜行：可直接导入 `doc/ui-customization-package/sealchat-ui-package-neon-runner.json`，源码为 `theme-neon-runner.css` / `theme-neon-runner.js`。
- R'LYEH ARCHIVE 拉莱耶档案馆：可直接导入 `doc/ui-customization-package/sealchat-ui-package-rlyeh-archive.json`，源码为 `theme-rlyeh-archive.css` / `theme-rlyeh-archive.js`。
- TRIANGLE AGENCY 三角机构：可直接导入 `doc/ui-customization-package/sealchat-ui-package-triangle-agency.json`，源码为 `theme-triangle-agency.css` / `theme-triangle-agency.js`。
- CHANNEL API LAB · Windows 97：可直接导入 `doc/ui-customization-package/sealchat-ui-package-channel-api-lab-win97.json`，源码为 `theme-channel-api-lab-win97.css` / `theme-channel-api-lab-win97.js`。它只用于聊天 Surface，并申请全部频道能力来测试 effective capabilities 和 API 行为。

导入后，SealChat 会创建一个新的停用包。先检查 CSS 和 JavaScript，再手动启用。

其中 R'LYEH ARCHIVE 与 TRIANGLE AGENCY 也由服务端作为 `builtin:<key>` 引用随版本发布，首次安装会出现在平台和世界界面自定义列表中但保持停用。启用状态和排序保存在服务端；本目录中的正式包文件会编译进服务端二进制，并在升级时按资源版本刷新，浏览器不内置主题源码。内置包是轻量引用，不占用每个作用域的 50 个自定义包配额。

如果 CSS 导致页面无法操作，在当前地址增加 `safe-ui=1` 并重新加载。例如：

~~~text
/?safe-ui=1#/worlds
/#/WORLD/CHANNEL?safe-ui=1
~~~

也可以在“显示设置 → 外观 → 界面自定义安全模式”中临时停用当前标签页的全部 UI 自定义。

## 3. UI Package 文件格式

单包使用 `sealchat.ui-package` 格式。

~~~json
{
  "format": "sealchat.ui-package",
  "formatVersion": 1,
  "runtimeApiVersion": 2,
  "manifest": {
    "name": "示例主题",
    "description": "主题说明"
  },
  "targets": ["chat"],
  "channelCapabilities": [],
  "css": "...",
  "js": ""
}
~~~

字段含义如下：

| 字段 | 说明 |
| --- | --- |
| `format` | 固定为 `sealchat.ui-package`。 |
| `formatVersion` | 当前为 `1`。 |
| `runtimeApiVersion` | 当前为 `2`，继续接受 `1` 和旧文件中省略该字段的格式。纯 CSS 包也保留这个字段。 |
| `manifest.name` | 导入后的包名称。最长 100 字符。 |
| `manifest.description` | 包说明。最长 500 字符。 |
| `targets` | 包生效的 Surface。至少 1 项。 |
| `css` | CSS 源码。与 `js` 共享单包代码容量上限。 |
| `js` | JavaScript 源码。纯主题包应留空。 |
| `channelCapabilities` | 可选频道能力数组，默认 `[]`；旧包不会自动获得频道能力。能力名复用 [频道嵌入 API](../channel-embed-api-developer-guide.md)。 |

CSS 和 JavaScript 合计默认最多 1024 KiB；服务器管理员可以在 `config.yaml` 的 `uiCustomization.maxCodeSizeKB` 中调整（有效范围 64～16384 KiB）。一个平台或世界最多保存 50 个自定义包；内置引用不计入该配额。

导入文件不携带数据库 ID、worldId、scope、审计字段、脚本 hash 和用户信任状态。导入目标由当前管理入口决定。平台管理中导入会创建平台包，世界管理中导入会创建当前世界的包。

### 世界脚本访问当前频道

`sc.apiVersion` 为 `2`，V1 的 `context`、`cleanup`、`on`、`navigate`、`notify`、监听和定时器 API 继续可用。`sc.channel()` 在无有效登录频道时返回 `null`，有频道时返回 Channel Extension Context 的 client。它与真实 iForm 共用 dispatcher、权限过滤、storage 同步及 SDK 方法；不会创建隐藏 iframe 或 iForm。

client 提供 `context`、`user/member/members`、`characters`、`characterCard`、`permissions`、`channel`、`connection`、`storage`、`events`、`attachments`、`messages`，方法参数与频道嵌入 API 相同。只有注入相应 Theater provider 的 Context 才提供 Theater 能力；普通世界脚本不隐式获得 provider。

包声明、Context 实际提供的能力及当前用户真实权限共同决定 effective capabilities。`messages.send`、`characterCard.write`、`storage.write`、`events.publish` 和 `attachments.upload` 都属于写能力，observer/read-only 不可用。只有 `messages.send` 和 `events.publish` 额外要求频道文本发送权限；界面包的 `storage.write`、`characterCard.write` 与 `attachments.upload` 不依赖频道发言权限，但仍要求有效频道成员身份和对应业务条件。iForm 的存储写入继续要求发言权限。管理编辑器和信任提示会标明写能力。`allowWorldJs` 继续作为世界脚本总闸门；服务端每次 storage、events 及扩展消息操作都读取实际包，校验启用、JS、世界归属、策略和能力声明。

平台包的有效启用状态为“平台全局启用，或当前世界引用启用且 `allowWorldCss` 允许”。脚本加载和频道 API 使用同一规则；平台全局停用不妨碍某个世界单独启用。撤销引用后，未全局启用的包立即失去该世界的 API 访问权，已有存储数据保留。拒绝原因会通过原有 `CAPABILITY_DENIED` 错误码的 message 返回，例如包未启用或未声明所需能力。

浏览器信任绑定 package ID 与稳定的 `runtimeFingerprint`（规范化 JS hash + 排序后的能力列表）。新增、删除或更改能力都需要重新确认；仅调整能力顺序不改变指纹。空能力旧包沿用 `jsHash` 身份，兼容已有浏览器信任。信任并非权限授予，且同源脚本仍不是安全沙箱。

最小世界脚本包声明 `channelCapabilities: ["context.read", "storage.read"]`，JavaScript 可写为：

```js
const channel = sc.channel()
if (channel) {
  const context = await channel.context.get()
  const board = await channel.storage.get('board')
  sc.notify('info', context.channel.name + ': ' + JSON.stringify(board?.value ?? null))
  channel.storage.onChanged(change => console.log(change))
}
```

Context 会在频道、世界、用户/登录状态切换、安全模式和脚本卸载时立即 dispose；旧 client 不可继续使用。切换期间运行时尚未确认新频道时返回 `null`；确认后，保留运行的脚本可重新调用 `sc.channel()` 获取新 client。额外 DOM 资源仍用 `sc.cleanup(fn)` 清理。

Storage 按 `channel + scopeType + scopeId` 隔离。界面包使用稳定的 `uic_ + SHA-256(packageId)` 内部 namespace key，同一包在不同频道间隔离，不同包与 iForm 互相隔离。数据继续存放原有 `channel_iform_storage_namespaces/documents`，无需迁移 iForm 数据。更新、停用包保留数据；删除包在同一数据库事务中清理其所有频道的 extension storage。revision、seq、TTL、2 MiB namespace 配额、256 文档及 64 KiB 单值上限沿用原实现。

Events 按 `channel + scopeType + scopeId + topic` 隔离，同一包可在不同用户之间通信；不能借 topic 访问另一包或 iForm。storage gateway 事件只包含元数据，值由共享 Context 授权读取，seq 缺口自动获取快照并产生 `resynced`。

频道能力可以按权限要求分成几组。`context.read`、`user.read`、`members.read`、`world.admins.read`、`characters.read`、`characterCard.read`、`permissions.read`、`storage.read` 和 `events.subscribe` 是读取或订阅能力。界面包的 `storage.write`、`characterCard.write` 与 `attachments.upload` 是写能力，但不要求频道文本发送权限。`events.publish` 和 `messages.send` 同时要求频道文本发送权限。`theater.dialogue.subscribe` 与 `theater.character.read` 还要求宿主注入对应 Theater provider；普通世界脚本不会注入，所以即使包声明这两项，它们通常也不会出现在 effective capabilities 中。

## 4. Surface

Surface 是 UI 包选择页面的稳定接口。不要根据 URL 文本自己猜页面类型。

当前 Surface 如下：

| Surface | 页面 |
| --- | --- |
| `auth` | 登录、注册、找回密码和重置密码。 |
| `lobby` | 世界大厅、关于页等无世界上下文页面。 |
| `world-detail` | 世界详情和世界控制台。 |
| `chat` | 根 `/`、世界频道聊天主界面，以及同源内置聊天分屏、聊天栏和聊天浮窗。 |
| `split` | 分屏界面。 |
| `embed` | 频道嵌入页。公共 Surface。 |
| `theater` | World Theater。 |
| `observer` | OB 旁观页。公共 Surface。 |
| `invite` | 邀请入口。 |
| `log-layout` | LOG 排版编辑页。 |
| `log-public` | LOG 公开发布页。公共 Surface。 |
| `status` | 状态页。 |
| `internal` | Internal Surface。V1 永远不加载 UI Package。 |
| `global` | 匹配所有普通 Surface 的目标，不是一个真实页面。 |

`global` 当前覆盖 `auth`、`lobby`、`world-detail`、`chat`、`split`、`theater`、`invite`、`log-layout` 和 `status`。

公共 Surface 不会被 `global` 命中。要覆盖 OB、Embed 或公开 LOG，必须把 `observer`、`embed` 和 `log-public` 明确写入 `targets`。

`EmbedChatView` 默认属于 `embed`；实际运行在同源内置聊天宿主中时，UI Customization Runtime 会自动按 `chat` 加载 CSS 和 JavaScript。覆盖范围包括页内分屏、独立分屏的聊天窗格、小剧场聊天栏、Workbench Chat Panel，以及 stage、viewport、Workbench 宿主内的 Chat 浮窗。识别只依据真实 Window / DOM 关系，不读取 query 或 postMessage 来提升 Surface，也不需要修改 URL 或向创建浮窗的调用方传参。直接访问、跨源嵌入及其他普通 Embed 仍为 `embed`。

完整参考包建议使用：

~~~json
"targets": ["global", "observer", "embed", "log-public"]
~~~

这样可以覆盖全部可公开定制的 V1 Surface，同时不会进入 `internal`。

## 5. CSS 层叠顺序

SealChat 的外观大致按下面的顺序生效：

~~~text
SealChat 基础样式
< 日间 / 夜间基础配色
< 平台或个人颜色主题
< Platform UI Package
< World UI Package
~~~

同一作用域内，包按管理界面中的顺序加载。靠后的包更容易覆盖前面的包。

世界包只在当前世界生效。平台包可以覆盖登录页和无世界页面。

如果多个包同时修改相同变量，优先调整包顺序。不要为了抢优先级大量使用 `!important`。

SealChat 会保护一部分功能样式。富文本演出使用 `.tiptap-performance`、`.twin-layer-message__char` 和 `.twin-layer-message__char-glyph` 等运行时类。主题可以修改这些节点的字体、颜色、字号和背景，但不要强制覆盖它们的 `animation`、`animation-delay`、`display`、`transform`、`transform-origin`、`filter` 或 `opacity`。

系统富文本演出的关键帧使用 `sc-performance-*` 前缀。这个前缀属于 SealChat 保留命名空间。第三方包不要声明同名 `@keyframes`，也不要用全局 `!important` 规则重置这些演出节点。

如果主题需要响应 `prefers-reduced-motion`，应把富文本演出节点排除在全局动画降级规则之外。例如：

~~~css
@media (prefers-reduced-motion: reduce) {
  :root[data-sc-surface] *:not(.tiptap-performance):not(.twin-layer-message__char):not(.twin-layer-message__char-glyph) {
    animation-duration: 0.001ms !important;
    animation-iteration-count: 1 !important;
    transition-duration: 0.001ms !important;
  }
}
~~~

## 6. 根节点属性

运行时会在 `html` 上提供稳定属性。它们适合控制页面范围、日夜配色和布局差异。

~~~css
html[data-sc-surface='chat'] {
  /* 仅聊天界面 */
}

html[data-sc-palette='night'] {
  /* 夜间配色 */
}

html[data-sc-layout='compact'] {
  /* 紧凑布局 */
}

html[data-sc-observer='true'] {
  /* 旁观上下文 */
}
~~~

当前公开属性：

| 属性 | 用途 |
| --- | --- |
| `data-sc-surface` | 当前 UI Surface。 |
| `data-sc-palette` | 当前日间或夜间配色。 |
| `data-sc-layout` | 当前显示布局，例如 `compact`。 |
| `data-sc-observer` | 当前是否处于旁观上下文。 |

SealChat 仍保留 `data-display-palette`、`data-display-layout` 和 `data-custom-theme` 等内部主题属性。第三方 UI Package 优先使用 `data-sc-*`。

## 7. 稳定 UI hook

重要区域提供 `data-sc-ui`。这些 hook 比 Vue class、Naive UI 内部 class 和 DOM 层级稳定。

当前可用 hook：

| Hook | 区域 |
| --- | --- |
| `app` | 应用主体。 |
| `header` | 顶部栏。 |
| `sidebar` | 侧边栏。 |
| `channel-list` | 频道列表。 |
| `message-list` | 消息列表。 |
| `message` | 单条消息行，包括置顶消息行。 |
| `typing-preview` | 单条实时输入预览行（草稿，不是正式消息，不带 `data-message-id`）。`data-sc-typing-preview-placement` 为 `standalone`（消息流下方的独立区域）或 `timeline`（融入消息流）；融合行另带 `data-sc-typing-preview-self`（`true`/`false`）、`data-sc-typing-preview-state`（`content`/`indicator`）和 `data-sc-tone`。行内部件用 `data-sc-typing-preview-part`：`name`、`status`（“正在输入…”）、`content`、`body`、`truncated`，自己的可拖动草稿另有 `handle`（拖动手柄）。融合行的 `data-sc-typing-preview-position` 为 `manual`（按明确锚点落位）或 `auto`（自动落位）；被拖动的草稿行带 `data-sc-typing-preview-drag="source"`。消息列表 `message-list` 也带 `data-sc-typing-preview-placement` 表示当前模式，草稿拖动期间另带 `data-sc-typing-preview-drag="active"`。 |
| `composer` | 聊天输入区域。 |
| `world-console` | 新版世界控制台。 |
| `admin-settings` | 平台管理浮层。 |
| `user-profile` | 用户资料浮层。 |
| `ui-customization-trust` | 世界脚本信任提示。 |
| `selection-toolbar` | 消息多选与文本选择浮动工具栏。 |
| `keyword-tooltip` | 世界术语浮层，包括固定和嵌套气泡。 |
| `mention-popup` | 输入区成员提及候选的 surface。 |
| `candidate-popup` | 世界术语与快速备选候选的 surface。 |
| `image-popup` | 输入区图片候选的 surface。 |
| `identity-popup` | 频道身份菜单。 |
| `font-popup` | 富文本字体选择菜单。 |
| `color-popup` | 富文本颜色候选内容。 |
| `floating-panel` | 聊天搜索等独立工具面板。 |
| `message-favorite-inspector` | 消息收藏窗口内的收藏详情栏；`data-sc-layout` 为 `split`（并排）或 `overlay`（覆盖列表）。 |
| `soundboard` | 音效板悬浮窗（Teleport 到 `body`，同时带 `.sc-overlay`）。`data-sc-soundboard-mode` 为 `perform` 或 `edit`，`data-sc-soundboard-bus` 为 `sb`（广播）或 `cue`（本机试听），`data-sc-layout` 为 `regular`、`compact` 或 `shade`（收起为标题栏）。单个 Pad 带 `data-sc-soundboard-pad-state`（`idle`、`loading`、`playing`、`blocked`、`error`，仅试听时为 `cue-<state>`）；声部列表带 `data-sc-soundboard-part="voices"`。颜色默认取 `--primary-color` 与 Naive 成功、警示、错误色，可在 `[data-sc-ui="soundboard"]` 或 `:root` 上用 `--sc-soundboard-accent`、`--sc-soundboard-accent-text`、`--sc-soundboard-live`、`--sc-soundboard-cue`、`--sc-soundboard-danger`、`--sc-soundboard-radius`、`--sc-soundboard-window-radius`、`--sc-soundboard-well`、`--sc-soundboard-pad-surface`、`--sc-soundboard-pad-height` 覆盖。Pad 自身颜色由用户设置，只用于色条、状态底色和进度条，文字始终使用 `--sc-text-*`。 |
| `typing-heroes` | 输入统计中的打字英雄榜子视图；`data-sc-typing-heroes-period` 为 `day`、`week` 或 `month`，`data-sc-typing-heroes-scope` 为 `all` 或 `ic`。“我的成绩”卡片带 `data-sc-typing-heroes-status`（`ranked`、`no_data`、`not_eligible`），排名行带 `data-sc-typing-heroes-kind`（`self`、`anonymous`、`public`），前三名带 `data-sc-typing-heroes-podium`（`1`–`3`）。颜色默认取 `--primary-color` 与 Naive 警示色，可用 `--sc-typing-heroes-accent`、`--sc-typing-heroes-podium`、`--sc-typing-heroes-card`、`--sc-typing-heroes-row`、`--sc-typing-heroes-self` 覆盖。 |
| `typing-heroes-calendar` | 打字英雄榜的日/周/月选择面板，随 Naive UI 主题，可用 `[data-sc-ui="typing-heroes-calendar"]` 单独定制。浮层不在榜单 DOM 内，统一强调色需在共同祖先（如 `:root`）设置 `--sc-typing-heroes-accent`。日榜有效输入日期使用公共 `.sc-calendar-active-day` / `data-sc-calendar-active-day="true"` hook。默认叠层跟随强调色，也可覆盖 `--sc-typing-heroes-active-day-accent`，或在面板上设置公共 `--sc-calendar-active-day-background`、`--sc-calendar-active-day-border`、`--sc-calendar-active-day-dot`、`--sc-calendar-active-day-dot-shadow`。 |
| `workbench` | 布局频道工作台根元素。 |
| `workbench-toolbar` | 布局频道顶部工具栏。 |
| `workbench-spotlight` | GM 共享聚焦提示条。 |
| `workbench-design-canvas` | 布局设计画布。 |
| `workbench-inspector` | 布局设计属性面板。 |
| `workbench-panel` | 单个工作台面板。 |
| `screen-overlay` | 屏幕叠加层根元素，位于浏览器顶层（top layer）、覆盖整个视口，本身透明且不接收输入。`data-sc-screen-overlay-input` 为 `interactive`（有应用接收输入）或 `passthrough`。 |
| `screen-overlay-layer` | 单个叠加层应用的图层；`data-sc-screen-overlay-app` 为应用 id（如 `screen-draw`），`data-sc-screen-overlay-input` 为该层的输入模式。 |
| `screen-overlay-tray` | 叠加层被本地隐藏时页面顶部的恢复按钮条（同时带 `.sc-overlay`）。 |
| `screen-draw` | 共享屏幕画板根元素；`data-sc-screen-draw-mode` 为 `draw` 或 `view`。画布永远透明，笔迹颜色固定、不随主题变化，请勿给画布设置背景。 |
| `screen-draw-toolbar` | 屏幕画板工具栏（工具栏条带 `.sc-overlay`）；`data-sc-screen-draw-dock` 为 `top` 或 `bottom`。工具按钮带 `data-sc-screen-draw-tool`，主要操作带 `data-sc-screen-draw-action`。强调色默认取 `--primary-color`，可在 `:root` 或 `[data-sc-ui="screen-draw"]` 上用 `--sc-screen-draw-accent`、`--sc-screen-draw-accent-text`、`--sc-screen-draw-radius`、`--sc-screen-draw-shadow`、`--sc-screen-draw-live`、`--sc-screen-draw-warning`、`--sc-screen-draw-danger` 覆盖。 |
| `screen-draw-menu` | 屏幕画板“更多选项”菜单（带 `.sc-overlay`）；管理区带 `data-sc-screen-draw-part="manage"`。 |
| `screen-draw-notice` | 屏幕画板的短暂提示气泡。 |
| `screen-draw-frame` | 绘制中的全视口边界提示。 |

消息收藏备注帖沿用细分 hook：备注区 `[data-sc-favorite-note='panel']`（也带 `data-sc-favorite-part='notes'`）、帖子列表 `list`、单帖 `item`、底部新增输入区 `composer`、帖内编辑器 `editor`、编辑锁提示 `lock`、收藏卡片中的备注数量与最新帖子摘要 `summary`、发布入口 `add`。单帖 `item` 带 `data-sc-state`（`idle`、`acquiring`、`editing`、`saving`、`locked`、`lost`），编辑态与锁只作用于该帖，新增输入区独立。它们位于收藏窗口的 `.sc-overlay` surface 内，默认颜色沿用 `--sc-bg-*`、`--sc-text-*`、`--sc-border-*` 和 `--mf-accent`；错误提示允许通过 `--sc-color-error` 覆盖。

推荐写法：

~~~css
[data-sc-surface='chat'] [data-sc-ui='message'] {
  border-inline-start: 2px solid var(--primary-color);
}

[data-sc-ui='header'],
[data-sc-ui='sidebar'] {
  background: var(--sc-bg-surface);
}
~~~

实时预览融入消息流后，预览行与正式消息行交错出现，不再都位于 `.typing-preview-viewport` 末尾容器中。依赖“全部预览在末尾容器内”的结构选择器（如 `.typing-preview-viewport > .typing-preview-item`、`[data-sc-ui='message']:last-child + ...`）在融合模式下不再匹配。迁移时改用 `[data-sc-ui='typing-preview']`，需要区分两种模式时再加 `[data-sc-typing-preview-placement='timeline']` 或 `'standalone'`；草稿状态样式改用 `[data-sc-typing-preview-part='status']`。融合行沿用正式消息的 `.chat-item` 布局与 `--chat-*` 排版变量，并复用 `--chat-preview-dot` 作为草稿描边色。

融合模式下可以从手柄拖动自己的草稿，调整它发送后的位置（只以正式消息为锚点）。拖动期间草稿不移动、正式消息也不重排：浮动副本挂在 `body` 上，带 `.message-row__ghost-float` 与 `data-sc-typing-preview-drag="ghost"`；落点所在的正式消息行带 `data-sc-typing-preview-drop`（`before` 或 `after`），默认插入线复用正式消息拖动的伪元素，颜色取 `--primary-color`，不受“显示拖动指示线”设置限制。拖动落位不显示输入区提示条，位置在发送或清空草稿后自动解除。右键菜单“新消息插到其上”的持续指定仍显示位置提示条，带 `data-sc-message-insert-source="menu"`。减少动态效果时浮动副本不做淡入与缩放。

~~~css
[data-sc-ui='typing-preview'][data-sc-typing-preview-position='manual'] [data-sc-typing-preview-part='status'] {
  font-style: italic;
}
~~~

不要把第三方包建立在 `.n-card > .n-card__content > ...` 这类层级上。Naive UI 内部结构不是稳定 API。

普通二级浮层复用 `--sc-bg-elevated`、`--sc-bg-layer`、`--sc-text-primary`、`--sc-text-secondary`、`--sc-border-mute`、`--sc-bg-hover`、`--sc-bg-active` 和 `--sc-font-family`。只修改这些变量即可让浮层跟随日夜与包配色，不需要逐组件覆盖。

SealChat 自有 surface 可使用公开 class `.sc-overlay` 获得背景、边框颜色、文字和字体基线，定位、尺寸、边框宽度、阴影及交互仍由组件负责。第三方消息和头像菜单分别提供 `.sc-message-context-menu`、`.sc-avatar-context-menu`，主菜单及子菜单均有这些 class。Naive UI 的浮层适配由全局基础样式维护；不要在主题包中依赖 `.mx-context-menu-*`、`.v-binder-follower-*` 或 `.n-dropdown-option-body`。

有包 CSS 实际生效时，根节点提供 `data-sc-ui-customized='true'`。该属性与传统颜色主题的 `data-custom-theme` 独立，在包停用、安全模式、Internal Surface 或运行时卸载时清理。普通 Naive 浮层在任一机制启用时使用语义基线，小剧场 `.theater-secondary-surface` 保持自己的专用 palette。

## 8. 颜色主题字段和 CSS 变量

传统颜色主题有 21 个字段。UI Package 可以直接设置对应 CSS 变量。

| 颜色主题字段 | CSS 变量 |
| --- | --- |
| `bgSurface` | `--sc-bg-surface` |
| `bgElevated` | `--sc-bg-elevated` |
| `bgInput` | `--sc-bg-input` |
| `bgHeader` | `--sc-bg-header` |
| `textPrimary` | `--sc-text-primary`、聊天内容通常也使用 `--chat-text-primary` |
| `textSecondary` | `--sc-text-secondary`、聊天内容通常也使用 `--chat-text-secondary` |
| `chatIcBg` | `--custom-chat-ic-bg`、`--chat-ic-bg` |
| `chatOocBg` | `--custom-chat-ooc-bg`、`--chat-ooc-bg` |
| `chatStageBg` | `--custom-chat-stage-bg`、`--chat-stage-bg` |
| `chatPreviewBg` | `--custom-chat-preview-bg`、`--chat-preview-bg` |
| `chatPreviewDot` | `--custom-chat-preview-dot`、`--chat-preview-dot` |
| `borderMute` | `--sc-border-mute` |
| `borderStrong` | `--sc-border-strong` |
| `primaryColor` | `--primary-color` |
| `primaryColorHover` | `--primary-color-hover` |
| `actionRibbonHoverText` | `--sc-action-ribbon-hover-text` |
| `keywordBg` | `--custom-keyword-bg` |
| `keywordBorder` | `--custom-keyword-border` |
| `inlineCodeBg` | `--chat-inline-code-bg` |
| `inlineCodeFg` | `--chat-inline-code-fg` |
| `inlineCodeBorder` | `--chat-inline-code-border` |

UI Package 可以覆盖更多语义变量。完整示例包已经演示这些变量。

## 9. 推荐使用的语义变量

### 9.1 页面和组件

~~~css
--sc-bg-page
--sc-bg-surface
--sc-bg-header
--sc-bg-sidebar
--sc-bg-input
--sc-bg-elevated
--sc-bg-layer
--sc-bg-layer-strong
--sc-bg-hover
--sc-bg-active

--sc-text-primary
--sc-text-secondary
--sc-fg-primary
--sc-fg-muted

--sc-border-mute
--sc-border-strong

--primary-color
--primary-color-hover
--sc-action-ribbon-hover-text

--sc-badge-bg
--sc-badge-text
--sc-sidebar-hover
--sc-sidebar-active
--sc-chip-bg

--sc-scrollbar-size
--sc-scrollbar-thumb
--sc-scrollbar-thumb-hover

--sc-font-family
--sc-code-font
~~~

`--sc-font-family` 会影响主界面和多数 Teleport 浮层。不要引用用户本机不存在的单一字体。应提供完整 fallback。

### 9.2 聊天区域

~~~css
--chat-stage-bg
--chat-ic-bg
--chat-ooc-bg
--chat-preview-bg
--chat-preview-dot
--chat-preview-dot-ic
--chat-preview-dot-ooc

--chat-text-primary
--chat-text-secondary
--chat-border-mute
--chat-bubble-border
--chat-ooc-border

--chat-message-shadow
--chat-dice-result-shadow

--chat-archived-bg
--chat-archived-border

--chat-whisper-accent
--chat-whisper-surface
--chat-whisper-bg
--chat-whisper-border
--chat-whisper-tag-bg
--chat-whisper-tag-fg

--chat-inline-code-bg
--chat-inline-code-fg
--chat-inline-code-border

--chat-editing-preview-bg
--chat-editing-preview-ic-bg
--chat-editing-preview-ooc-bg
--chat-live-preview-ic-bg
--chat-live-preview-ooc-bg
~~~

用户设置会动态写入字号、行高、气泡间距、头像尺寸和消息 padding。主题包一般不要强行覆盖这些个人偏好。

### 9.3 音频区域

~~~css
--audio-panel-surface
--audio-panel-border
--audio-panel-shadow
--audio-card-surface
--audio-card-border
--audio-progress-track
--audio-progress-buffer
~~~

### 9.4 玻璃效果

登录背景和部分玻璃组件使用这些变量：

~~~css
--sc-glass-bg
--sc-glass-solid
--sc-glass-border
--sc-glass-shadow
--sc-glass-blur
--sc-glass-saturate
--sc-glass-contrast
~~~

系统还会根据 `--sc-bg-*` 推导页面、卡片、输入框和浮层的玻璃颜色。主题包通常先改语义背景色，再按需要调整玻璃变量。

## 10. 日间和夜间

不要假设用户只使用夜间模式。

推荐先提供共同结构，再按 palette 修改颜色：

~~~css
:root[data-sc-surface] {
  --primary-color: #00d9ff;
}

:root[data-sc-palette='day'] {
  --sc-bg-page: #eafaff;
  --sc-text-primary: #071824;
}

:root[data-sc-palette='night'] {
  --sc-bg-page: #05070d;
  --sc-text-primary: #e8fbff;
}
~~~

如果你的主题只设计了深色版本，可以在说明中写清楚，并同时保证日间模式下文字仍可读。

## 11. 聊天界面

最稳定的修改入口是 `message-list`、`message` 和 `composer`。

~~~css
[data-sc-surface='chat'] [data-sc-ui='message'] {
  border-inline-start: 2px solid color-mix(in srgb, var(--primary-color) 70%, transparent);
}

[data-sc-surface='chat'] [data-sc-ui='composer'] {
  border-top: 1px solid var(--sc-border-strong);
  background: var(--sc-bg-elevated);
}
~~~

需要继续修改消息内部控件时，可以使用现有 class，但要把它视为“兼容性敏感选择器”。例如 `.message-action-bar__btn`、`.typing-preview-bubble`、`.chat-input-actions` 都可能随组件重构变化。

完整参考包把稳定 hook 和兼容性敏感选择器分区书写，便于以后维护。

### 11.1 布局频道（Workbench）

布局频道仍运行在 `chat` Surface。目标包含 `chat` 或 `global` 的 UI Package 会作用于工作台外层。工作台中的 iframe 按各自 Surface 单独加载样式，父页面 CSS 不能穿透 iframe。

进入布局频道后，根 `html` 会增加 `data-sc-workbench="view|design|preview"`。沉浸模式会再增加 `data-sc-immersive="true"`。离开布局频道时，这两个属性会清理。

`data-sc-ui="workbench"` 是工作台根元素。它同时提供以下稳定属性：

| 属性 | 取值与用途 |
| --- | --- |
| `data-sc-workbench-mode` | `view`、`design` 或 `preview`。 |
| `data-sc-workbench-device` | `desktop` 或 `mobile`。浏览时为实际采用的编排，设计模式中为编辑目标。 |
| `data-sc-workbench-layout` | `grid`、`tabs` 或 `stack`。 |
| `data-sc-panel-style` | `default`、`flat`、`outlined` 或 `glass`。 |
| `data-sc-minimal-actions-placement` | `inside` 或 `outside`。控制极简面板操作区放在内容内侧还是右上外展。 |
| `data-sc-immersive` | 沉浸模式时为 `true`。 |

每个 `[data-sc-ui='workbench-panel']` 还提供面板级属性：

| 属性 | 取值与用途 |
| --- | --- |
| `data-sc-panel-id` | 当前布局中的稳定 Panel ID。 |
| `data-sc-panel-type` | `character`、`iform`、`note`、`clue`、`clue-board`、`chat`、`theater` 或 `web`。 |
| `data-sc-panel-state` | `ready`、`collapsed`、`focused`、`popped`、`unbound` 或 `error`。 |
| `data-sc-actions-placement` | `inside` 或 `outside`。表示当前面板操作区位置。 |
| `data-sc-mobile-size` | `compact`、`medium`、`tall` 或 `fill`。手机纵向堆叠时的面板高度。 |

工作台提供以下 CSS 变量：

~~~css
--sc-workbench-accent
--sc-workbench-canvas-bg
--sc-workbench-toolbar-bg
--sc-workbench-panel-bg
--sc-workbench-panel-border
--sc-workbench-panel-radius
--sc-workbench-panel-shadow
--sc-workbench-header-bg
--sc-workbench-row-min
--sc-workbench-padding
~~~

布局设置中的强调色会直接写入工作台根元素的 `--sc-workbench-accent`。显式设置了布局强调色时，它优先于祖先节点上的同名变量。

极简 Panel 默认没有边框、背景、阴影和常驻标题栏。操作区只在 hover、键盘焦点或菜单打开时显示；触摸设备会保持可操作。`inside` 与 `outside` 只改变操作区位置，不改变 Grid rect。`panelStyle` 只给非极简 Panel 增加 flat、outlined 或 glass 材质。

极简状态当前由组件内部 class 表达，没有单独的稳定 `data-sc-*` 属性。第三方包如需覆盖极简标题胶囊等内部结构，可以使用 `.is-minimal`、`.wb-panel__header` 等现有 class，但这些选择器属于兼容性敏感接口。能用 `data-sc-ui`、`data-sc-panel-*` 和 `--sc-workbench-*` 完成的样式，不要依赖内部 class。

例如，只调整布局频道画布和人物卡 Panel，可以写：

~~~css
html[data-sc-surface='chat'][data-sc-workbench] [data-sc-ui='workbench'] {
  --sc-workbench-canvas-bg: transparent;
  --sc-workbench-panel-radius: 12px;
  --sc-workbench-padding: 12px;
}

html[data-sc-surface='chat'][data-sc-workbench]
[data-sc-ui='workbench-panel'][data-sc-panel-type='character'] {
  --sc-workbench-panel-border: color-mix(in srgb, var(--primary-color) 35%, transparent);
}
~~~

面板内容有独立的 Surface 边界。当 `EmbedChatView` 实际嵌在同源父页面的 `[data-sc-ui='workbench-panel'][data-sc-panel-type='chat']` 中，且父页面存在活动 Workbench 时，SealChat 会将其 UI Customization Surface 视为 `chat`；弹出到内置 Chat 浮窗后也使用 `chat`。已有 `chat` 目标的 CSS 和 JavaScript 会通过现有 Runtime 直接生效，主题作者无需额外勾选 `embed`，也不需要 Workbench URL 参数。此时 `sc.context().surface === 'chat'`，`worldId`、`channelId` 和 `sc.channel()` 使用 iframe 自己正在显示的频道，而非父布局频道。Safe UI、世界脚本策略、浏览器信任和频道能力检查保持不变。

普通 Embed（包括直接访问和外部网站嵌入）继续使用 `embed` Surface，已有 `data-sc-surface='embed'` 和 `sc.context().surface === 'embed'` 逻辑保持兼容。Split 宿主页仍为 `split`，小剧场 Panel 及宿主页仍为 `theater`，其中内置的聊天 iframe 则按 `chat` 运行。人物卡、IForm、便签、线索和线索画板属于 `internal` Surface；它们继续只从同源宿主继承白名单语义主题值，包括背景、文字、边框、主色和字体变量，并跟随宿主主题变化，不加载任意 UI Package CSS 或 JavaScript。独立窗口和跨源父页面继续使用自身主题。外部网页完全隔离，不受 SealChat UI Package 影响。

JavaScript 包可以通过 `sc.context().workbench` 读取当前工作台状态。非布局频道时该字段为 `null`；布局频道中返回 `channelId`、`mode`、`device`（`desktop` / `mobile`）、`immersive`、`focusedPanelId` 和 `spotlightPanelId`。`sc.on('workbench-change', handler)` 会在进入或退出布局频道、切换设计模式、浏览布局或编辑目标、沉浸模式、个人 Focus 或 GM 聚焦时触发，payload 为 `{ workbench, previous }`。

## 12. Naive UI 组件

Naive UI 会把部分样式写成组件 CSS 变量或内联变量。UI Package 可以覆盖常见组件：

~~~css
:root[data-sc-surface] .n-card {
  --n-color: var(--sc-bg-elevated);
}

:root[data-sc-surface] .n-input {
  --n-color: var(--sc-bg-input);
  --n-text-color: var(--sc-text-primary);
}
~~~

这类选择器不是 SealChat 稳定 hook。升级 Naive UI 后需要重新检查。

优先修改 `--sc-*` 和 `--chat-*`。只有语义变量不能满足效果时，再直接覆盖 `.n-*`。

## 13. Teleport 浮层

下拉菜单、Popover、Dialog、Drawer 和 Notification 可能挂在 `body` 下，不在当前组件 DOM 内。

不要只写：

~~~css
[data-sc-ui='world-console'] .n-popover {
  /* 可能匹配不到 Teleport 后的元素 */
}
~~~

需要统一外观时，可以从根 Surface 限定：

~~~css
:root[data-sc-surface] body .n-popover,
:root[data-sc-surface] body .n-dialog,
:root[data-sc-surface] body .n-drawer {
  color: var(--sc-text-primary);
}
~~~

参考包包含一组 Teleport 浮层样式。

## 14. 公共页面

OB、Embed 和公开 LOG 可能由未登录用户访问。

CSS 可以在平台策略允许时进入这些页面。世界 JavaScript 不进入这些公共上下文。

主题包如果只负责视觉，建议保持 `js` 为空。这样公共页面和普通页面的表现最容易预测。

公开页面还应避免：

- 依赖当前用户资料。
- 依赖世界管理员才有的 DOM。
- 用 `display: none` 隐藏访问控制、错误提示和登录提示。
- 用超大固定尺寸破坏嵌入容器。

## 15. 响应式设计

SealChat 同时运行在桌面浏览器、移动浏览器和嵌入容器中。

至少检查 640 px 以下的窄屏：

~~~css
@media (max-width: 640px) {
  [data-sc-ui='sidebar'] {
    box-shadow: none;
  }

  [data-sc-ui='message'] {
    border-radius: 8px;
  }
}
~~~

不要把侧栏、输入区或弹窗写成固定像素宽度。优先使用 `clamp()`、`min()`、`max()`、百分比和视口单位。

## 16. 动画和可访问性

主题动画应保留 `prefers-reduced-motion`。

~~~css
@media (prefers-reduced-motion: reduce) {
  :root[data-sc-surface] *,
  :root[data-sc-surface] *::before,
  :root[data-sc-surface] *::after {
    animation-duration: 0.001ms !important;
    animation-iteration-count: 1 !important;
    transition-duration: 0.001ms !important;
  }
}
~~~

不要取消键盘焦点。需要重做焦点样式时，至少保留明显的 `:focus-visible` 边框。

文字和背景应保持足够对比度。特别检查次要文字、禁用按钮、代码块、术语高亮和 OOC 气泡。

## 17. 包拆分

一个包可以覆盖所有页面，也可以按用途拆包。

适合拆包的情况包括：

- 平台全局基础配色。
- 单个世界的聊天皮肤。
- 只针对 Theater 的舞台皮肤。
- 只针对 LOG 的发布页皮肤。

不建议把同一套颜色变量拆成很多互相依赖的小包。包顺序会成为额外维护成本。

## 18. 开发和调试

推荐开发流程：

1. 新建一个停用包。
2. 只选择需要测试的 Surface。
3. 先写根变量，再写稳定 `data-sc-ui` hook。
4. 需要时再覆盖兼容性敏感 class。
5. 保存后检查日间和夜间。
6. 检查窄屏。
7. 检查公开页面。
8. 导出 JSON，作为分发文件。

浏览器开发者工具中，可以直接检查 `html` 的 `data-sc-*` 属性和计算后的 CSS 变量。

出现“颜色没有生效”时，按这个顺序排查：

1. Package 是否启用。
2. 当前 Surface 是否在 `targets` 中。
3. 是否有后加载的 Package 覆盖。
4. 元素是否使用了另一个语义变量。
5. 是否被组件内联变量覆盖。
6. 是否需要更具体的选择器。
7. 最后再考虑 `!important`。

## 19. 兼容性规则

第三方包应把接口分成两类。

稳定接口：

- UI Package JSON 格式。
- Surface 名称。
- `data-sc-surface`、`data-sc-palette`、`data-sc-layout` 和 `data-sc-observer`。
- 文档列出的 `data-sc-ui`。
- 核心 `--sc-*` 和 `--chat-*` 语义变量。

兼容性敏感接口：

- Vue 组件 class。
- Naive UI 的 `.n-*` class。
- DOM 层级和子节点顺序。
- 未在本文列出的局部 CSS 变量。
- 带 hash 的构建产物 class 和资源名。

完整参考包会使用少量兼容性敏感选择器来展示效果，但每一组都在 CSS 注释中标出。

## 20. NEON//RUNNER 霓虹夜行参考包

`theme-neon-runner.css` / `theme-neon-runner.js` 与 `sealchat-ui-package-neon-runner.json` 是一套可读、可导入的完整参考包。它覆盖：

- 页面、卡片、输入框、浮层和边框语义变量。
- 传统 21 个主题颜色字段对应的全部变量。
- 日间和夜间变体。
- Header、Sidebar、频道列表、消息、输入区、世界控制台、平台管理和用户资料 hook。
- 登录、世界大厅、聊天、分屏、Embed、Theater、OB、邀请、LOG 和状态页 Surface。
- Naive UI 常见卡片、按钮、输入框、选择器、Tab、Drawer、Dialog 和 Popover。
- 聊天气泡、预览、代码、悄悄话、消息操作条和工具栏。
- 音频面板和玻璃效果语义变量。
- 滚动条、焦点、窄屏和减少动画设置。

它使用：

~~~json
"targets": ["global", "observer", "embed", "log-public"]
~~~

所以会覆盖全部非 Internal Surface，并演示 CSS 与 JavaScript 配套工作。

这个示例用于展示接口，不代表每个主题都要覆盖这么多内容。实际分发包应只保留自己真正需要维护的选择器。

## 21. 主题示例包（CSS + JavaScript）

本目录保留三个完整视觉主题，并额外提供一个频道能力 API 测试主题。视觉主题演示在稳定 hook 之上做整体换肤，并用脚本添加装饰层和交互效果；消息正文保持默认字号与高对比。

| 主题 | 可导入文件 | 源码 | 夜间 / 日间 |
| --- | --- | --- | --- |
| 赛博朋克 · NEON//RUNNER 霓虹夜行 | `sealchat-ui-package-neon-runner.json` | `theme-neon-runner.css` / `.js` | 霓虹夜行 / 镀铬白昼 |
| 克苏鲁的呼唤 · R'LYEH ARCHIVE 拉莱耶档案馆 | `sealchat-ui-package-rlyeh-archive.json` | `theme-rlyeh-archive.css` / `.js` | 深渊 / 档案 |
| TRIANGLE AGENCY 三角机构 | `sealchat-ui-package-triangle-agency.json` | `theme-triangle-agency.css` / `.js` | 加班时间 / 办公时间 |
| CHANNEL API LAB · Windows 97 | `sealchat-ui-package-channel-api-lab-win97.json` | `theme-channel-api-lab-win97.css` / `.js` | Windows 97 API 测试界面 |

三个视觉主题使用 `"targets": ["global", "observer", "embed", "log-public"]`，并同时支持紧凑布局、气泡布局和 640 px 以下窄屏。CHANNEL API LAB 只使用 `"targets": ["chat"]`，因为 `sc.channel()` 需要有效登录频道上下文。

脚本效果：

- 霓虹夜行：顶栏 HUD（时钟、当前节点、本会话接收消息数），每个标签页会话一次的开机序列，新消息的信号到达动画，频道标题故障切片与随机色散。
- 拉莱耶档案馆：深海雾气，角落触须，会跟随指针的注视之眼，理智值（SAN）氛围仪表，含禁忌词消息的文字蠕动效果，d100 大成功 / 大失败印章。理智值只保存在当前标签页的 `sessionStorage`，与游戏数据无关。
- 三角机构：顶栏工牌 HUD，显示时钟与按频道累计的混沌（`localStorage`，可用 − / + 调整，双击数字编辑）；解析 `6d4` 等 d4 骰池，标出出 3 的成功数、产生的混沌，以及恰好三个 3 的「三重升华」（不增加混沌）；剧透文本显示为涂黑；极低频率的内部备忘与 ▲ 翻转。

脚本约定：

- 只向 `body` 追加 `aria-hidden` 的装饰元素，并给消息行写入 class 和 `data-*` 标记。不移动 SealChat 的 DOM，不改写消息文本，不发网络请求。
- 所有监听、定时器和 MutationObserver 都通过 `sc.listen`、`sc.timeout`、`sc.interval`、`sc.observe` 或 `sc.cleanup` 注册，停用包时会全部释放。
- 遵守 `prefers-reduced-motion`：开启减少动画后不播放开机序列、低语、弹字和备忘。
- `embed`、`log-public`、`theater` 只保留 CSS 外观，不显示装饰层。

CSS 不依赖脚本，可以单独使用。导入为平台包时脚本直接运行。导入为世界包时，脚本还需要平台开启 `allowWorldJs`，并由每个浏览器单独信任；未信任时只生效 CSS。

字体只使用本机字体栈，不加载远程字体。

## 22. CHANNEL API LAB · Windows 97 测试包

`theme-channel-api-lab-win97.css` / `theme-channel-api-lab-win97.js` 与 `sealchat-ui-package-channel-api-lab-win97.json` 用于人工验证 `sc.channel()`。这个包声明当前全部频道能力，并在聊天页右下角创建 Windows 97 风格测试窗。测试窗会显示当前 effective capabilities，并记录 API 返回值和事件。

推荐把它导入到测试世界。平台需要开启世界 JavaScript。启用包后，浏览器会按完整 capability 列表要求重新确认信任。进入普通频道后，先点“检测全部只读 API”。这个操作只读取 Context、账号、成员、角色、人物卡、权限、连接、Storage 和 Event 订阅，不发送消息，也不修改人物卡。

Storage 写入、事件发布、消息发送、人物卡写入和图片上传都放在独立按钮后。消息测试会真实发送一条 OOC 消息；人物卡写入只在输入非空 JSON 对象后执行；图片上传要求手动选择文件。Storage 使用固定测试 key `channel-api-lab.win97`，可以在同一面板删除。

权限测试时可以撤销当前用户的频道文本发送权限。此时 `messages.send` 和 `events.publish` 应变为不可用；界面脚本的 `storage.write`、`characterCard.write` 与 `attachments.upload` 不应因为缺少文本发送权限而消失。iForm 的 `storage.write` 仍要求发言权限。切换 observer/read-only 后，所有写能力都应不可用。

普通世界脚本没有 Theater provider。`theater.dialogue.subscribe` 与 `theater.character.read` 在测试窗中显示 `NO PROVIDER` 属于预期结果，不代表 capability 声明失效。

修改 `theme-*.css` 或 `theme-*.js` 后，运行下面的命令重新生成 JSON：

~~~bash
node doc/ui-customization-package/build-theme-packages.mjs
~~~
