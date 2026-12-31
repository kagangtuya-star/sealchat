# 布局频道（工作台）

布局频道是普通频道的一种展示形态：`channels.display_mode = 'workbench'`。世界、成员、角色权限、公开 / 非公开语义与普通频道完全相同。工作台始终是频道主视图，不存在“切回普通消息流”的入口；聊天应通过添加 Chat Panel 放入工作台。加载失败只提供工作台重试；空布局中管理者可选择预设或开始设计，普通成员看到尚未配置的提示。观察者模式、分屏与 Embed 链接继续显示消息流。

代码入口：

| 位置 | 内容 |
| --- | --- |
| `model/channel_workbench.go` | 频道当前设计、设计表、旧布局回填与 CAS 写入 |
| `service/channel_workbench_design.go` | 设计可见性、管理与全员切换 |
| `service/channel_workbench.go` | 布局 schema、校验 / 迁移、权限、展示状态、复制频道 |
| `api/channel_workbench.go` | REST 与 WS 失效通知 |
| `ui/src/features/channel-workbench/` | 前端协议、网格操作、导入导出、宿主组件 |

## 1. 频道与设计状态

| 状态 | 存储 | 版本 | 谁能改 |
| --- | --- | --- | --- |
| 当前设计 | `channel_workbenches.active_design_id` | `switchRevision` | 管理者（世界管理员、拥有频道“管理信息”权限者、平台管理员） |
| 布局定义 | `channel_workbench_designs.layout_json` | `layoutRevision` | 同上 |
| GM 展示状态 | `channel_workbench_designs.presentation_json` | `presentationRevision` | 同上 |
| 本地显示状态 | 浏览器 localStorage | — | 每个用户自己 |

本地状态：`sealchat:workbench-view:v1:<userId>:<channelId>`（折叠、展开、移动端标签、已退出的聚焦）、`sealchat:workbench-draft:v1:<userId>:<channelId>`（未保存的设计草稿）、`sealchat:workbench-device:v1:<userId>`（浏览布局手动选择 `desktop` / `mobile`；缺省为自动，对该用户在本浏览器的所有布局频道生效）、`sealchat:workbench-floating-windows:v2:<userId>:<worldId>:<channelId>`（固定弹出的个人浮窗，由 Floating Host 持久化；临时弹出不持久化）。固定浮窗属于用户本地状态，账号之间隔离；无用户 ID 时不恢复或保存，不迁移缺少 owner 信息的旧 v1 浮窗。

首次升级通过 `channel_workbench_designs_v1` 回填「默认」，保留旧字段但不再写入。初始设计 ID 等于频道 ID，沿用原本地键；其他设计把上述键中的频道段换成整体 URL 编码的 `channelId:designId`。个人临时选择只在当前频道会话内有效，不持久化。设备偏好仍按用户共享。

## 2. 布局 schema（version 1）

```jsonc
{
  "version": 1,
  "grid": { "columns": 24, "rows": 12, "gap": 8 },          // columns ∈ {12, 24}，rows 4–60，gap 0–32
  "settings": { "mobileMode": "tabs", "panelStyle": "glass", "minimalActionsPlacement": "outside", "accent": "#3b82f6" },
  "panels": [
    {
      "id": "pc-1",                                          // ^[A-Za-z0-9_-]{1,40}$，唯一
      "title": "艾拉",                                       // ≤ 80 字
      "rect": { "x": 0, "y": 0, "w": 6, "h": 8 },            // 必须完全落在网格内
      "source": { "type": "surface", "surface": "character", "resourceId": "snapshot:<channelId>:<identityId>" },
      "hiddenByDefault": false,
      "chrome": "minimal",                                   // 省略为标准外观；minimal 极简；frameless 无框
      "presentation": { "background": "transparent", "bleedPercent": 15, "interaction": "display" }, // 可选，仅嵌入控件与网页
      "devices": "desktop",                                  // 省略 = 两端；desktop / mobile = 仅该端编排
      "mobileSize": "compact"                                // 手机纵向堆叠高度：省略 = 中，compact / tall / fill
    }
  ]
}
```

新添加的频道嵌入窗和嵌入式网页默认使用 `chrome: 'frameless'`，其他面板默认使用 `chrome: 'minimal'`。复制和弹出网页面板时沿用面板外观；旧布局或导入模板省略 `chrome` 时仍为标准外观，不做迁移。

极简 Panel 无边框、背景、阴影或占高的标题栏，内容铺满 Panel；标题和状态保留无障碍语义。右上悬浮操作区在 hover / 键盘焦点时显示，触屏常驻可操作。布局级 `settings.minimalActionsPlacement` 缺失、空值或 `inside` 表示内部覆盖；`outside` 表示右上角轻微外展，不改变 Grid rect。移动端退化为内部覆盖。服务端可将 `inside` 规范化为空值；该可选字段保持 layout version 1。布局面板风格和全局玻璃主题不为极简 Panel 添加卡片材质。

`chrome: 'frameless'` 不会因悬停显示操作区。所有成员都可用「更多布局操作 → 显示无框面板操作栏」临时显示操作区，也可用键盘聚焦。该开关不修改共享布局。非网页面板兼容已有的无框配置，按极简模式显示。`presentation` 可设置背景、越界和交互，仅对嵌入控件与嵌入式网页生效；默认值不写入布局。标准外观在面板边缘裁剪越界画面，极简与无框可延伸到布局区域边缘。面板外观只由 `chrome` 决定，`presentation` 中不接受 `chrome`。两个字段都保持 layout version 1，详见 [网页呈现](web-presentation.md)。

### 2.1 两端编排（桌面 / 手机）

同一份布局同时描述两端，面板内容只维护一份：

| 内容 | 归属 |
| --- | --- |
| 标题、`source` 资源绑定、`chrome`、`presentation`、`hiddenByDefault`、`devices`、布局级 `panelStyle` / `accent` / `minimalActionsPlacement` | 两端共享 |
| `grid`、`rect` | 桌面编排 |
| `panels` 数组顺序、`mobileSize`、`settings.mobileMode`（`tabs` 底部标签页 / `stack` 纵向堆叠） | 手机编排 |

- 数组顺序在旧版本里就是移动端标签 / 堆叠顺序，桌面编排只看 `rect`，因此旧布局无需迁移：未设置过的手机编排即“两端都显示、按添加顺序、默认高度、标签页”。
- `devices: "mobile"` 的面板不占用桌面网格：`rect` 仍须落在网格内（便于切回两端时复用），但不参与重叠校验；改回两端 / 仅桌面时原位置冲突会自动找空位，放不下则拒绝。`devices` 是可选字段，layout 仍为 version 1；更旧的 SealChat 导入时会忽略它并按两端处理。
- 新增面板时先选择内容类型，再选择“两端显示 / 仅桌面 / 仅手机”。包含桌面时自动找网格空位；仅手机面板不占用桌面网格，桌面网格满载时仍可添加；新面板追加到数组末尾。删除、复制同时作用于两端；手机“前移 / 后移”只改数组顺序，不改桌面 `rect`。“按桌面阅读顺序排列”只在管理者点击时执行（可撤销），不会自动覆盖已调整的顺序。
- 设备编排只是展示，不是权限：服务端对玩家的过滤只看玩家显隐，`devices` 不影响下发内容；玩家切换浏览布局即可看到另一端的面板。

**浏览时选择哪一端**（`ui/src/features/channel-workbench/device.ts`）：

1. 用户在“更多 → 浏览布局”中手动固定桌面 / 手机时直接采用；工具栏显示“X 布局 · 手动”，点击恢复自动。
2. 手机设备（移动 UA 或粗指针，且屏幕短边 < 500px）始终用手机编排，横屏也一样；屏幕尺寸不随软键盘、分屏变化。
3. 其余按工作台容器实际宽度：< 600px 手机，≥ 640px 桌面，中间保持上一次结果（滞后防抖）。平板竖屏（≈768px）、桌面分屏、侧栏挤压都由此处理。

当前端没有任何面板时显示“改用另一端布局”。GM 聚焦越过设备编排，在两端都以整屏展示被聚焦面板；个人展开只对当前端可见的面板生效。

切换编排时所有面板仍是同一组 DOM 元素且顺序不变，只改样式与显示；面板首次显示后保持挂载，切回时 iframe 不重载，聊天输入等运行状态保留。

**设计模式**顶部的桌面 / 手机图标切换编辑目标。桌面目标编辑网格画布（仅手机面板列在画布上方）；手机目标在真实像素宽度的机身框（360 / 390 / 430 / 横屏 844）里渲染真实面板 iframe，嵌入内容按该宽度响应式布局，右侧编辑顺序、显示设备、堆叠高度与展示方式。草稿是整份布局：切换目标不会丢失未保存修改；保存、取消、恢复暂存草稿、导入模板都同时作用于两端；撤销 / 重做共用一条历史，撤销另一端的修改时自动切到那一端。

选中面板后，可通过属性面板顶部的“布局设置”取消选择并返回当前端的整体设置，无需切换编辑目标；此操作不修改草稿。

`source` 是资源描述，不是 URL：

| type | 字段 | 渲染 |
| --- | --- | --- |
| `surface` | `surface`（character / iform / note / clue / clue-board）、`resourceId`、可选 `channelId`、`label` | `generateInternalSurfaceLink` 生成的 Internal Surface iframe |
| `chat` | 可选 `channelId` | Embed Chat（与浮窗聊天相同的 embed 地址，不接管音频） |
| `theater` | 可选 `channelId` | `/theater?pip=0&audioOwner=0` iframe |
| `web` | `url`（http/https 绝对地址，无账号信息）、`display`（`embed` / `link`） | 沙箱 iframe 或链接卡片 |

`channelId` 为空表示布局频道自身。服务端严格校验（未知字段、越界、重叠面板、重复 ID、非法 URL 一律 400），surface / chat / theater 来源上的 `url` 字段会被丢弃，生成地址永远不会入库。高于服务端支持的 `version` 返回 400 并说明版本过新；升级 schema 时在 `migrateChannelWorkbenchLayout` 中按版本迁移。

## 3. 接口

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/v1/channels/:id/workbench` | 可选 `?designId=...`，默认读取频道当前设计。非管理者只收到可见面板和聚焦（不含操作者与显隐表） |
| POST | `/api/v1/channels/:id/workbench/designs` | `{ name, copyFrom?, userSelectable? }`，默认空白、不可自选。复制只取已保存布局。每频道最多 64 套，名称 1 到 24 字且不重名 |
| PATCH | `/api/v1/channels/:id/workbench/designs/:designId` | `{ name?, userSelectable?, move?: 'up'\|'down' }` |
| DELETE | `/api/v1/channels/:id/workbench/designs/:designId` | 不允许删除当前设计或最后一个设计 |
| POST | `/api/v1/channels/:id/workbench/switch` | `{ designId }`，切换全员；重复选择当前设计为重新同步 |
| PUT | `/api/v1/channels/:id/workbench/layout` | `{ designId, layout, baseRevision }`，CAS；冲突返回 409 `{ message, layoutRevision }` |
| PUT | `/api/v1/channels/:id/workbench/mode` | `{ displayMode: '' \| 'workbench' }`，变化时广播频道树失效 |
| POST | `/api/v1/channels/:id/workbench/presentation` | `{ action: 'visibility', panelId, visibility: 'shown'\|'hidden'\|'default' }`、`{ action: 'spotlight', panelId, reveal? }`、`{ action: 'clear-spotlight' }`、`{ action: 'reset' }` |

GET 返回 `designs: [{id, name, userSelectable}]`、`activeDesignId`、`switchRevision` 和实际读取的 `designId`，只含一套布局。玩家只能列出和读取当前设计或允许自选的设计，其他设计返回 404。写操作仅限管理者，设计管理操作返回 `{designId, switchRevision}`。布局及演示写入均应带 `designId`，首次全员切换或重新同步后省略将返回 409。编辑、保存、单设计导入导出不会改变全员选择。

WS 事件 `channel-workbench-switched` 的 `channelWorkbench` 包含 `{channelId, activeDesignId, switchRevision, operatorId}`。所有浏览者清除临时选择并重新 GET；编辑者保留编辑目标。重连时通过 `switchRevision` 补偿漏掉的切换。实际切换至另一设计时清除目标设计的旧聚焦，保留各自的显隐状态。

`channel-workbench-updated`（`channelWorkbench: { channelId, layoutRevision, presentationRevision, reason, operatorId }`）只是失效通知，`reason=designs` 表示列表变化。不同设计间不可比较布局或演示版本。客户端按自身权限重新 GET；自选目标被删除或撤权时回到频道当前设计。聚焦隐藏面板必须带 `reveal: true`，会同时把它设为对玩家显示；隐藏正在聚焦的面板会结束聚焦。复制频道时复制全部设计、开放设置、顺序及当前选择，不复制演示状态。

隐藏只是展示控制，不是资源权限：被引用的资源仍由各自的 Internal Surface / Embed 权限检查。

## 4. 导入导出

```jsonc
{
  "kind": "sealchat.workbench",
  "version": 1,
  "exportType": "template",          // template：去掉 resourceId / channelId / label；design：完整资源描述
  "exportedAt": "2026-11-15T00:00:00.000Z",
  "name": "角色卡墙",
  "source": { "worldId": "...", "channelId": "...", "channelName": "..." },  // 仅 design
  "layout": { /* §2 */ }
}
```

- 导入只做宽松修复（越界夹回、重复 ID 重新生成、非法来源跳过并给出警告），不会因为资源缺失而失败；结果进入设计草稿，管理者确认后保存。
- 检测到重叠时尝试在最多 60 行内保持面板尺寸自动排列，并提示警告；仍放不下时保留问题布局及全部有效面板，由前端保存校验与服务端校验阻止保存，需手动调整。
- 未绑定或引用了不可见频道 / 资源的面板在设计画布中标记“待绑定”，检查器提供资源目录与手动输入以重新绑定。
- 预设“角色卡墙”“地图 + 聊天”“空白工作台”就是内置的 template 文档，走同一条导入路径。
- 模板与完整设计都包含两端编排（数组顺序、`devices`、`mobileSize`、`mobileMode`）；应用导入会替换整份草稿（两端）。
- 导出不包含生成的内部链接、令牌或任何凭据。

## 5. 外部网页安全边界

外部网页面板使用 `sandbox="allow-same-origin allow-scripts allow-forms allow-pointer-lock allow-popups allow-popups-to-escape-sandbox"`、`referrerpolicy="no-referrer"`，并拒绝与 SealChat 同源的地址，因此网页不会获得 SealChat 登录态、API 或内部权限，也不会接入 Channel Embed Bridge（需要 Bridge 的内容请使用 IForm 面板，沿用 IForm 的授权模型）。用户操作打开的登录弹窗可脱离 sandbox，原 iframe 保持隔离；跨站应用会话接入见 [Connect 示例](sealchat-connect-site-demo/README.md)。拒绝被嵌入（X-Frame-Options / CSP）的网站不做任何绕过：长时间未加载时提示“新窗口打开”，也可以把面板设为链接卡片。

## 6. 界面自定义

布局频道沿用 `chat` Surface。正式的 CSS 与脚本接口说明见 `doc/ui-customization-package/ui-customization-package-development-guide.md` 的“布局频道（Workbench）”小节。

稳定接口包括 `data-sc-ui="workbench"`、`workbench-toolbar`、`workbench-spotlight`、`workbench-design-canvas`、`workbench-inspector` 和 `workbench-panel`。工作台根元素还提供 `data-sc-workbench-mode`、`data-sc-workbench-device`（`desktop` / `mobile`，设计时为编辑目标）、`data-sc-workbench-layout`、`data-sc-panel-style`、`data-sc-minimal-actions-placement` 和 `data-sc-immersive`；浏览中的 Panel 提供 `data-sc-panel-id`、`data-sc-panel-type`、`data-sc-panel-state`、`data-sc-actions-placement` 和 `data-sc-mobile-size`。视觉变量统一使用 `--sc-workbench-*`。

JavaScript 包可通过 `sc.context().workbench` 读取当前工作台状态，并监听 `workbench-change`。聊天、小剧场和 Internal Surface Panel 的样式边界以各自 Surface 为准，父级工作台 CSS 不穿透 iframe。
