# 网页呈现：透明、极简 / 无框、越界与仅展示

网页呈现是频道应用、HTML 嵌入、URL 页面、频道内部链接、浮窗、固定面板、布局频道面板和小剧场网页组件共用的一组展示设置。它只决定宿主怎样承载网页，不改变网页的 sandbox、来源校验、Capability 或登录态。

## 1. 三个范围

| 范围 | 含义 |
| --- | --- |
| 逻辑窗口 | 保存的位置和大小。拖动、缩放、吸附、最小化、舞台选中和布局网格都以它为准 |
| 渲染范围 | iframe 的实际视口。越界时比逻辑窗口大 |
| 交互范围 | 能接收指针的区域。始终不超过逻辑窗口；仅展示时为空 |

## 2. 设置

```ts
interface WebPresentation {
  background?: 'default' | 'transparent'
  chrome?: 'default' | 'minimal' | 'frameless'
  bleedPercent?: number            // 0–100，每一侧额外渲染的比例
  interaction?: 'interactive' | 'display'
}
```

- 各项互相独立。字段缺省表示“未配置”，由上一层决定。网页浮窗没有指定样式时默认**无框**，背景、越界和交互仍为默认背景、0% 和可交互。显式的 `chrome: 'default'` 表示带标题栏的标准外观。
- **越界**：`p = bleedPercent / 100`，渲染宽高为 `W(1+2p) × H(1+2p)`，左上偏移 `-Wp, -Hp`。400×300 配 25% 时实际视口是 600×450，左右各多 100px，上下各多 75px。这是真实扩大 iframe 视口，不是 `transform` 放大。
- 渲染单边不超过 4096px，面积不超过 3840×2160。超出时按比例降低越界，逻辑窗口不变。
- **悬浮组件**预设一次性写入“透明 + 无框 + 越界 15% + 仅展示”，之后可逐项调整。
- 网页缩放沿用原有设置。页面缩放为 `s` 时，安全区仍以页面自身的 CSS px 表示。

各宿主只显示有意义的设置：

| 宿主 | 背景 | 窗口样式 | 越界 | 交互 | 越界裁剪边界 |
| --- | --- | --- | --- | --- | --- |
| 频道控件浮窗、小剧场 / 布局频道网页浮窗 | ✓ | ✓ | ✓ | ✓ | 浏览器视口或舞台浮窗层 |
| 频道固定面板 | ✓ | 不适用 | ✓ | ✓ | 面板卡片边缘 |
| 布局频道面板 | ✓ | ✓（面板的 `chrome`） | ✓ | ✓ | 标准外观为面板边缘；极简 / 无框为布局区域边缘 |
| 小剧场网页组件 | ✓ | 不适用 | ✓ | 沿用组件的「可交互」 | 舞台视口 |
| 小剧场前景 / 背景网页（`surfaceEmbeds`） | — | — | — | 沿用原设置 | 本身铺满舞台，仍只有 `url` 与 `scale` |

## 3. 归属与优先级

频道控件从低到高依次覆盖：

1. 内置默认
2. 作者推荐：应用 `manifest.json` 的 `frontend.presentation`，或平台模板的 `presentation`
3. 频道共享：控件的 `presentation`，其中 `presentation.panel` 只覆盖固定面板
4. 个人覆盖：浮窗或面板上的「呈现设置」，保存在本机浏览器

个人覆盖按账号、频道、控件和宿主（浮窗 / 面板）分开保存，不上传，不影响其他成员。同一控件的多个浮窗共用一份个人覆盖。「恢复默认」清除个人覆盖并跟随频道共享；浮窗管理中的「恢复标准」切回带标题栏的标准外观、默认背景、0% 越界和可交互。

小剧场网页组件保存在对象的 `content.iframe`，布局面板保存在面板的 `presentation` / `chrome`，都随场景或布局共享、导入和导出，不读取也不改写频道控件的设置。小剧场与布局频道的浮窗把外观保存在各自的窗口记录中，按账号隔离。旧版未标明账号的窗口可沿用位置和尺寸，不继承无主网页的外观。

共享的频道控件示例：

```json
{
  "presentation": {
    "background": "transparent",
    "chrome": "frameless",
    "bleedPercent": 15,
    "interaction": "display",
    "panel": { "bleedPercent": 0, "interaction": "interactive" }
  }
}
```

更新接口提交 `presentation` 时整体替换原值，省略则保持不变，`{}` 清除共享设置。不合法的枚举或范围会被拒绝。

模板引用控件的列表和快照中，`templatePresentation` 是模板原值，`templateOverrides.presentation` 是频道明确设置的字段，`presentation` 是合并后的结果。编辑时只提交频道覆盖，不要将合并结果写回。创建和更新模板引用时，顶层 `presentation` 优先于 `templateOverrides.presentation`。

## 4. 管理无框和仅展示的浮窗

- 极简操作栏悬浮在窗口上沿之外，不占布局高度；悬停、键盘聚焦或触屏小手柄可以唤出。复制链接、弹出、固定、适配屏幕和呈现设置在「更多」里。
- 只要存在无框或仅展示的浮窗，屏幕边缘就会出现「浮窗管理」入口，可用键盘和触屏操作，提供编辑、恢复标准、重置位置和关闭。
- 编辑状态显示逻辑边界、越界范围和窗口名称，暂时阻止网页抢占指针。方向键移动，Shift + 方向键调整大小，Esc 或「完成」退出。

## 5. 交互规则

- **仅展示**：鼠标、触控和滚轮穿过整个网页，作用于下方内容；网页不能获得键盘焦点，但动画和数据更新照常。
- **越界 + 可交互**：只有逻辑窗口响应网页操作，触屏第一次点按用于激活网页。激活后直接触按越界区时，宿主向同一文档下的目标转交 `pointerdown`，不合成点击；不能把这次按下转交给另一个 iframe 内的页面。需要完全原生穿透时使用「仅展示」。
- 不支持按像素判断透明区域是否穿透，也不能让同一个 iframe 一部分可点、一部分穿透。

## 6. 网页适配

宿主会把视口信息发给直接承载的网页，不需要 Session 或 Capability。

### CSS 变量

加载 SDK 并读取 `SealChatEmbed.viewport` 后，或在 HTML 嵌入源码中直接引用 `--sc-safe-` 时，页面根元素会得到：

`--sc-safe-left`、`--sc-safe-top`、`--sc-safe-width`、`--sc-safe-height`

```css
.main {
  position: fixed;
  left: var(--sc-safe-left, 0px);
  top: var(--sc-safe-top, 0px);
  width: var(--sc-safe-width, 100%);
  height: var(--sc-safe-height, 100%);
}
```

务必写回退值，旧版 SealChat 和独立打开的页面没有这些变量。

### SDK

```js
const stop = SealChatEmbed.viewport?.onChanged((viewport) => {
  // { width: 600, height: 450,
  //   safeArea: { x: 100, y: 75, width: 400, height: 300 },
  //   bleed: 0.25, transparent: true, interactive: true, hosted: true }
  layout(viewport.safeArea)
})
```

- `get()` 返回当前值；`onChanged()` 立即回调一次，之后仅在值真正变化时回调，返回取消函数。
- 单位是页面自身的 CSS px，与 `innerWidth` / `innerHeight` 一致。宿主缩放、舞台镜头缩放和旋转不改变换算方式。
- `hosted` 为 `false` 表示宿主没有应答，此时安全区等于整个视口。
- 频道应用使用 `import { SealChatEmbed } from '@sealchat/channel-app-sdk'`。

### 协议

不使用 SDK 的页面可以自行实现：

```js
parent.postMessage({ type: 'sealchat.embed.viewport.subscribe', version: 1 }, '*')

addEventListener('message', (event) => {
  if (event.source !== parent) return
  const data = event.data
  if (data?.type !== 'sealchat.embed.viewport.state' || data.version !== 1) return
  // data.insets: { left, top, right, bottom }，逻辑窗口四边占实际视口的比例
  // data.bleed / data.transparent / data.interactive
})
```

四向 `insets` 各自独立；当前宿主只产生左右相同、上下相同的值，页面不要依赖这一点。宿主只应答自己直接承载的 iframe，消息只含布局信息。

### 作者推荐

```json
"frontend": {
  "entry": "frontend/index.html",
  "capabilities": [],
  "presentation": { "background": "transparent", "chrome": "frameless", "bleedPercent": 15, "interaction": "display" }
}
```

不支持该字段的旧版 SealChat 会把它当作未知字段并拒绝导入。需要兼容旧实例时不要写入 manifest，改由频道管理员设置。

## 7. 透明背景的限制

- 透明只移除宿主的底色、玻璃材质和边框，不降低网页内容的不透明度。
- 网页自己绘制的背景会保留。跨域页面的底色无法由 SealChat 去除，需要网页作者设置 `html, body { background: transparent }`。
- 页面声明只含 `dark` 的 `color-scheme` 时，浏览器可能补一层不透明底色。需要透明的页面不要声明它。
- 无权限、应用不可用和加载失败的提示始终使用正常底色并保持可操作。

## 8. 可运行示例

[透明悬浮状态条](template/sealchat-floating-status-bar.html) 是单文件示例：主体位于安全区内，伤害数字和光晕画到逻辑边界之外；在不支持网页呈现的环境中退化为普通嵌入。

## 9. 代码入口

- 类型、归一化、优先级与几何：`ui/src/features/web-presentation/webPresentation.ts`、`model/web_presentation.go`
- 渲染容器与命中范围：`ui/src/features/web-presentation/WebPresentationViewport.vue`
- 宿主协议：`ui/src/features/web-presentation/viewportHost.ts`；页面 SDK：`tools/sealchat-cli/packages/sdk/src/viewport.ts`（由 `node scripts/build-sdk.mjs --sync` 同步到 `ui/channel-sdk` 和 `api/embed`）
- 回归：在 `ui/` 运行 `node scripts/web-presentation-regression.cjs`
