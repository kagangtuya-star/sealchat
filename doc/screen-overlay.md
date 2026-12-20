# 屏幕叠加层与共享屏幕画板

本文说明三部分：

1. **屏幕叠加层（Screen Overlay）**：一个通用的前端宿主，让应用以透明图层覆盖在整个浏览器页面之上。
2. **共享屏幕画板**：第一个叠加层应用。主持人开始共享后，世界成员可以直接在各自屏幕上标注，笔迹实时同步。
3. **场景叠加**：普通聊天与分屏的粒子特效和玻璃前景，位于画板下方，素材本身始终穿透。

画板前端位于 `ui/src/features/screen-overlay/` 与 `ui/src/features/screen-drawing/`，后端位于 `protocol/world_screen_board.go`、`service/world_screen_board.go`、`api/world_screen_board.go`。

## 场景叠加

玻璃背景、玻璃前景、粒子特效均以世界预设为默认，新频道规则默认关闭，旧规则保留。各层接口基址下 `PUT /off-channels` 用 `{channelIds, enabled}` 设置显式关闭的频道，与同层其他规则互斥。关闭规则本身恢复继承；启用关闭规则时有效值返回 `source: "off"`，不回退到个人预设。演出现场优先级及旁观素材权限见[演出管理器](world-presentation.md)。

### 粒子特效

本机动态默认为「完整动态」，即使系统开启减少动态也会播放粒子和动态素材。选择「跟随系统」可遵循系统偏好，选择「减少动态」可始终使用静态效果。此设置与玻璃前景的 WebM 开关独立。

「场景叠加 → 粒子特效」直接使用小剧场效果、内置预设、参数面板、渲染器及 Canvas 调度器，不创建舞台或房间。按列表从底到顶合成，玻璃前景覆盖在粒子之上，两者可独立启停、隐藏。透明宿主内的混合只作用于效果组，不采样聊天页面。光影与闪烁有额外强度限制。

- 个人设置与最多 20 个个人预设按账号保存在当前浏览器；世界所有者和管理员可管理最多 20 个世界预设，每个可绑定最多 100 个频道。编辑世界预设只在本机预览，保存后以频道规则、世界默认、个人设置的顺序生效。世界停用时忽略频道规则。画质、减少动态与临时隐藏不同步给其他成员。
- `GET /api/v1/worlds/:worldId/particle-effects?channelId=...` 取有效值，通常通过玻璃前景 GET 的 `include=particles` 合并读取。管理子路径和方法同玻璃前景，写操作须带 `?expectedRevision=N`；版本冲突返回 409，需重新读取。`world-particle-effects-updated` 的 `worldParticleEffects: {worldId, revision}` 仅通知失效，版本独立，重连重新读取。
- 新建与编辑提交 `{name, settings: {version: 1, overlays: [...]}}`。新建时以「新预设1」起的可用编号自动保存空数组；应用内置预设后以其名称自动保存当前组合。每项包含 `version: 1`、唯一 `id`、`effectId` 和小剧场效果参数（不含舞台 `layer`）。除新建可为空外，每组 1–12 项，最多 3 个 `custom.media`，`settings` 不超过 65535 字节。媒体使用 `media: {attachmentId, mimeType, fallbackAttachmentId?}`，服务端按本世界资源校准类型和回退图。
- `POST /api/v1/scene-overlay/media` 上传 multipart `file`，个人素材仅本人可读；带 `?worldId=...` 时须有管理权，素材可由该世界成员读取。`GET /api/v1/scene-overlay/media/:id` 鉴权返回内容，不复用公开附件地址。世界素材未保存或最后一个预设解除引用后保留 24 小时，再由定时清理回收；个人引用仅在本地，服务器不自动回收。
- 静态素材支持 PNG、JPEG、WebP，动图和无声透明 WebM 复用外观处理器生成 WebM 与静态回退图，动态处理依赖 FFmpeg、FFprobe。桌面/受限设备最多同时播放 2/1 层视频（玻璃前景占一个名额），其余使用回退图。Canvas 总预算分别为 800 万/300 万像素，最多 6/3 个活动画布，节能模式减半像素预算并限制为 2 个活动画布。页面隐藏时卸载粒子渲染器和媒体。

### 玻璃前景

「玻璃背景」后的「场景叠加」打开独立悬浮面板。每个账号在本浏览器可保存 20 个个人预设。世界所有者、管理员可设置 20 个世界预设，每个最多绑定 100 个频道。世界启用时频道规则优先于默认预设，停用后恢复个人设置。本机暂时隐藏不修改预设。同世界双聊天分屏由父窗口渲染共享层，频道例外仅在对应窗格显示。旁观与普通聊天嵌入直接渲染可见层，不创建第二个屏幕宿主。小剧场专用嵌入、回放不渲染聊天演出。

- `POST /api/v1/glass-foreground/media`：登录后以 multipart `file` 上传，沿用附件大小限制与可选 `ChannelId`。PNG、JPEG、WebP、GIF、APNG 走图片路径；透明 WebM 需无音轨、VP8/VP9 及服务端 FFmpeg、FFprobe。返回 `attachmentId`、`mimeType` 及可选 `fallbackAttachmentId`。世界预设大图与列表在可见时播放前景素材，离屏后卸载预览视频。“系统减少动态时仍播放 WebM”默认开启，只影响本机当前账号，不随世界预设同步。关闭后会遵循系统偏好；不支持透明视频或播放失败时使用静态回退图。
- 世界接口基址为 `/api/v1/worlds/:worldId/glass-foreground`。`GET ?channelId=...` 取有效值，`GET/POST /presets` 列表或新建，`PATCH/DELETE /presets/:presetId` 编辑或删除，`PUT /presets/:presetId/channel-triggers` 用 `{channelIds, enabled}` 替换频道规则，`POST /activate` 用 `{presetId}` 切换默认，`POST /disable` 停用。
- 预设沿用背景的 `{name, attachmentId, settings}`，附件必须经过前景上传校验，布局额外支持 `stretch`。`world-glass-foreground-updated` 事件携带 `worldGlass: {worldId, revision}`，版本与背景独立；重连后重新读取有效值。前端实现见 `ui/src/features/scene-overlay/`。

## 1. 使用方式

| 操作 | 谁可以做 | 效果 |
| --- | --- | --- |
| 打开画板 | 可绘制身份的世界成员 | 功能区「屏幕画板」。没有演示时打开最近的个人画板，首次自动创建；已有演示时进入演示，可从画板库切回个人画板。 |
| 准备画板 | 成员、管理者 | 点击工具栏的画板库，可搜索、新建、切换、重命名、另存或删除非当前画板。个人画板只对本人可见；世界原稿只对该世界所有者、管理员可见。两者都保存在服务器，不广播编辑操作。 |
| 开始或切换演示 | 世界所有者、管理员 | 在画板库选择「演示」并确认。服务器复制指定版本，不回写原稿；替换前可另存当前演示。其他成员默认穿透查看，正在编辑个人画板或原稿的成员可主动返回演示。 |
| 进入 / 完成绘制 | 可绘制的成员 | 工具栏「绘制 / 完成」、功能区「屏幕画板」或 `Alt+Shift+D`。绘制中按 `Esc`（无选中对象时）退出绘制。 |
| 临时穿透 | 绘制中的成员 | 按住空格：画板暂时放行鼠标，可以点击、滚动下方页面；松开后继续绘制。 |
| 页面滚动 | 所有人 | 绘制中滚轮会转交给鼠标下方可滚动的页面区域；画板本身不平移、不缩放。 |
| 本地隐藏 | 所有人 | 工具栏「隐藏」。仅本机隐藏，共享继续；页面顶部出现「显示屏幕画板」恢复按钮。 |
| 退出本地画板 | 所有人 | 菜单「退出本地画板」。仅本机关闭，之后可从功能区重新加入；主持人新开一次共享时会自动重新出现。 |
| 清除我的笔迹 | 可绘制的成员 | 删除自己创建的标注，可撤销。 |
| 允许 / 暂停成员绘制 | 所有者、管理员 | 菜单开关。暂停后成员只能查看。 |
| 清空共享画板 | 所有者、管理员 | 删除所有人的标注，需二次确认，不可撤销。 |
| 结束共享 | 所有者、管理员 | 需二次确认。关闭演示视图，保留演示副本，可从画板库继续上次演示；不影响个人画板和世界原稿。 |

主工具栏和绘图属性栏可分别拖动和折叠。画笔、荧光笔、箭头、直线、图形、文本、便签、橡皮和本地激光笔配合线索画板的属性面板使用，可调颜色、粗细、线型、填充和文字样式。位置、折叠和工具偏好不随画板共享。

图片可通过文件选择、拖放或粘贴加入。打开画板时默认锁定图片，插入后解锁方便调整。锁定仅防止本机误选，并非权限控制。画板切换前会尝试保存；并发更新导致版本冲突时，可用「另存当前」保留本机修改。

权限：

- 所有者、管理员：管理共享，可编辑和擦除任何标注。
- 成员：共享开启且「允许成员绘制」时可绘制；只能修改、擦除自己创建的标注。
- 旁观者：只能查看。世界外用户、访客和旁观链接无权访问。
- 所有限制都在服务端校验；前端的命中过滤只是为了避免误操作。

## 2. 坐标与显示

- 文档使用逻辑画框：宽度固定为 1600，高度按发起者开始共享时的视口比例计算（400–4000）。已有标注时再次开始共享不会改变画框，避免移动已有笔迹。
- 个人画板和旧文档默认铺满视口，宽高比不同时会拉伸。新建世界原稿默认等比居中（`frame.contain=true`），适合地图和图片。可在原稿菜单切换。视口变化不修改文档；标注不跟随底层 UI 滚动。
- 笔迹颜色使用固定调色板（Quickdraw 浅色调色板，其中 `grey` 渲染为近白色并显示为「白色」），不随任何人的主题变化；画布永远透明。可选的浅/深双层描边保证在亮暗页面上都可读。

## 3. 协议

演示复用 `world_clue_boards` 表中 `board_key = "screen"`、`scope = "shared"`、`owner_user_id = ""` 的一行。原稿使用 `screen:<id>`，个人稿按 `personal` 和本人 ID 隔离，世界稿使用 `shared` 和空所有者。`screen_name` 保存名称，`screen_meta` 保存画框、演示信息和附件引用索引；旧记录没有索引时回退读取文档。线索画板仍使用 `main`。

### 3.1 REST

```http
GET  /api/v1/worlds/:worldId/screen-board[?summary=1]
POST /api/v1/worlds/:worldId/screen-board/ops
GET  /api/v1/worlds/:worldId/screen-board/library
GET  /api/v1/worlds/:worldId/screen-board/library/:id
POST /api/v1/worlds/:worldId/screen-board/library[?remove=1]
GET  /api/v1/worlds/:worldId/screen-board/images/:id?board=<boardKey>
```

画板库列表仅返回 `id/name/scope/revision/updatedAt`，详情附带 `document`。创建时传空 ID、版本 0 和文档；更新、改名（省略文档）和删除均检查原版本，冲突返回 409。原稿变更后空闲 750 ms 自动提交，持续编辑时最长 4 秒触发一次，同一画板串行保存。

图片走标准 `POST /api/v1/attachment-upload`，`rootId` 为世界 ID，`rootIdType=screen_board`。仅保存 `id:<附件ID>` 引用，不嵌入图片数据或外链。使用上述图片路由鉴权读取，不通过通用附件或缩略图链接公开。

`GET` 返回 `WorldScreenBoardResponse`：`worldId`、`revision`、`updatedAt`、`presentation`、`frame`、`canManage`、`canContribute`，非 `summary` 时附带 `document`：

```jsonc
{
  "version": 1,
  "frame": { "width": 1600, "height": 900 },
  "presentation": { "epoch": 1, "active": true, "presenterId": "u1", "startedAt": 1766000000000, "membersCanDraw": true },
  "quickdraw": { "engineVersion": "@quickdrawjs/core@0.2.0", "snapshot": { "document": { "store": { "<id>": { /* shape */ } } } } },
  "owners": { "<shape id>": "<user id>" }
}
```

`POST` 请求体：

```jsonc
{ "clientId": "screen-…", "operation": { "id": "screen-…:12", "baseRevision": 11, "type": "quickdraw.diff", "quickdrawDiff": { "added": {}, "updated": {}, "removed": {} } } }
```

| `type` | 字段 | 权限 |
| --- | --- | --- |
| `quickdraw.diff` | `quickdrawDiff` | 共享中且可绘制；成员只能更新/删除自己的记录 |
| `board.clear` | — | 管理 |
| `presentation.start` | `frame`，可选 `membersCanDraw`；指定 `sourceId` 和 `sourceRevision` 则复制原稿，否则继续上次演示 | 管理 |
| `presentation.end` | — | 管理 |
| `presentation.update` | `membersCanDraw` | 管理 |

响应为 `{ worldId, revision, updatedAt, changed }`。错误：`403 code=inactive`（未在共享）、`403 code=denied`、`400 code=invalid`、`409 code=conflict`、`409 code=stale`、`413 code=too-large`。记录接受 `shape` 和受限图片 `asset`，最多 4000 条、128 个图片资源，文档上限为 8 MiB。

所有写请求必须携带首次发送时已知的 `baseRevision`。重试保持操作 ID、版本和内容不变。服务端随文档原子保存最近 256 次写入的用户、客户端和操作 ID 组合摘要；重复请求返回当前版本且 `changed=false`，不重复广播。开始、结束和清空将 `presentation.epoch` 更新为本次版本，即便画板已经为空也会建立清空边界。旧文档缺少该字段时按 0 读取。

缺失版本、跨越上述边界、超出重放窗口、版本超前或更新已删除对象时返回 `stale`。客户端应重取快照，不得给旧请求换版本重发。前后端需配套部署，旧页面需刷新；原线索画板协议不变。

### 3.2 WebSocket

事件 `world-screen-board-changed`，载荷在 `event.worldScreenBoard`：

```jsonc
{ "worldId": "w", "revision": 12, "updatedBy": "u1", "clientId": "screen-…", "operation": { /* 同上 */ }, "presentation": { /* … */ }, "frame": { /* … */ } }
```

- 只发给当前位于该世界、非访客、非旁观的在线连接。
- 服务端按世界串行写入，并在锁内入队广播，所以每个连接收到的事件按 `revision` 递增。
- 操作超过 256 KiB 或从原稿发起演示时省略 `operation`，客户端改为完整 `GET`，不向成员广播原稿 ID。

### 3.3 客户端同步

`ScreenBoardSync`（`ui/src/features/screen-drawing/screenBoardSync.ts`）：

- 本地笔迹先进入引擎，50 ms 批量合并后排队；同一时刻只有一个请求在途，排队中的操作合并为一个，鼠标移动不会逐次提交。
- 引擎显示「服务端基线 + 本地未确认操作」。远端操作按 revision 推进基线，只重新协调受影响的记录，本地未确认的笔迹不会被覆盖。
- revision 跳号先缓存 300 ms，补不齐则完整 `GET`；载荷缺失、确认后 4 秒未收到回显、重连（`connected`）时也会重新同步。
- 网络错误按指数退避重试同一操作（保持顺序）；被服务端拒绝的操作会被丢弃并从服务端恢复。
- 主动退出和管理操作最多等待 4 秒提交笔迹，未成功则保留画板并提示。切换世界立即隔离旧会话，旧世界的剩余写入仅尽力提交；账号变化时停止旧会话，禁止使用新身份重试。

## 4. 屏幕叠加层（通用宿主）

`ScreenOverlayHost` 挂在 `App.vue` 的全局宿主中（仅顶层窗口，嵌入 iframe 不挂载；公开 LOG/回访页和 Internal Surface 也不挂载）。没有打开的叠加层应用时不渲染任何 DOM，也不挂全局监听。

- 根元素使用 `popover="manual"` 进入浏览器顶层（top layer），不受页面滚动、裁剪和层叠上下文影响；进入全屏后会重新提升。不支持 Popover API 的浏览器退回 `position: fixed`，层级取 `--sc-screen-overlay-z-index`（默认 3000）。
- 元素按 DOM 位置继承主题变量（未 Teleport），主题切换、UI 包 CSS、玻璃背景实时生效。
- 每个应用一层，层内输入模式二选一：`passthrough`（只有 `[data-overlay-hit]` 区域可点击，其余放行给页面）或 `interactive`（整层接收输入）。同一时刻最多一个应用持有输入；`Esc` 未被应用消费时释放输入；释放时焦点交还页面。
- 内容透明度由 `--sc-screen-overlay-content-opacity` 作用于应用的 `[data-overlay-content]`，工具栏等控件不受影响，始终可以找回。
- 隐藏的应用会在页面顶部出现恢复按钮（`screen-overlay-tray`）。
- 生命周期：切换世界时关闭声明了 `closeOnWorldChange` 的应用；登出时全部关闭；关闭前依次执行应用注册的 `onBeforeClose`（用于提交未保存内容）；窗口失焦、标签页隐藏和页面卸载会通知 `onInterrupt`。

新增应用：在 `ui/src/features/screen-overlay/apps.ts` 调用 `registerScreenOverlayApp`：

```ts
registerScreenOverlayApp({
  id: 'my-app',
  title: '我的叠加层',
  layer: 20,                    // 叠加层之间的相对顺序
  load: () => import('./MyOverlayApp.vue'), // 懒加载，打开时才下载
  closeOnWorldChange: true,
  install: () => () => {},      // 可选：常驻的轻量控制器（例如监听事件决定何时打开）
})
```

应用根组件收到 `overlay: ScreenOverlayAppContext` 属性（`state`、`setInput`、`setVisible`、`setOpacity`、`close`、`onBeforeClose`、`onInterrupt`、`portalTarget`）。浮层组件（Naive Tooltip、Popover 等）请把 `to` 设为 `overlay.portalTarget()`，否则会渲染在顶层之下。打开/关闭由 `useScreenOverlayStore().open(id, { input, visible })` / `close(id)` 控制。

## 5. 界面定制

稳定的 `data-sc-ui` hook 和 CSS 变量见 [UI 自定义包开发指南](ui-customization-package/ui-customization-package-development-guide.md)：`screen-overlay`、`screen-overlay-layer`、`screen-overlay-tray`、`screen-draw`、`screen-draw-toolbar`、`screen-draw-menu`、`screen-draw-notice`、`screen-draw-frame`。
