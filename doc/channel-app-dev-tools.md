# SealChat 频道应用调试工具

不启动 SealChat，也能在本地用三个用户调试同一个频道应用。调试页为每个用户打开独立 iframe，三个 iframe 通过真实 SDK 协议连接同一个运行时。附件保存在项目磁盘，其他模拟状态仍在内存中，不会写入 SealChat。

## 本地资源

`dev` 和 `dev --static` 默认支持 [受管附件 API](channel-embed-api-developer-guide.md#受管附件)。在 `frontend.capabilities` 声明所需的 `attachments.upload`、`attachments.read`、`attachments.replace`、`attachments.delete`。管理别人上传的资源还需要 `attachments.manage` 和世界管理员身份。调试页可选操作会话、预览、复制 URL、替换或删除，并可模拟文件超限、存储失败和冲突；故障开关对该运行时全部会话生效。

本地上传保留原始字节，不模拟正式 Host 的图片压缩。首次写入会创建 `.sealchat-dev/.gitignore`、`attachments/metadata.json` 和 `attachments/objects/`，不进入发布包。重启后用原实例 ID 和 `attachments.get(id)` 获取当前端口的 URL；场景文件应明确填写稳定的 `instances[].id`。已知 URL 可公开读取，请只使用测试文件。

```bash
# 在带有 sealchat.mjs 的应用目录执行
npm run sealchat -- app assets list .
npm run sealchat -- app assets stats .
npm run sealchat -- app assets verify .
npm run sealchat -- app assets gc . --dry-run
npm run sealchat -- app assets gc . --apply
```

`verify` 检查缺失和孤立对象；`gc` 默认只预览，只有 `--apply` 会删除没有元数据引用的对象。写入和清理共享排他锁；异常退出遗留 `attachments/write.lock` 时，请先确认没有 Dev Host 或清理进程仍在写入，再手动移除该锁。

## 后端身份与定向事件

`backend.capabilities` 需单独声明所需能力，由管理员审核。`await sealchat.capabilities.list()` 返回当前后端声明与批准的交集，不含用户权限。SDK 入口导出 `SealChatBackendApi`、`ChannelAppBackendContext` 和 `ChannelAppUserPermissions` 类型。

- `permissions.read`：前台 `ctx.executionUser` 除 `id` 外提供只读的 `worldRole`（无成员角色为空串）、`canManageWorld`（世界所有者、管理员或系统管理员）、`canManageChannel`（本频道应用管理权或频道创建者）、`canSendMessage`（频道文字发送权限，不保证消息一定可发送）。两级管理权独立判断。没有批准时仅有 `id`，后台和外部执行始终为 `null`。每次新调用重算；长任务可用 `await sealchat.permissions.getCurrent()` 复查这四个字段。不要从输入接受身份或权限。
- `members.read`：`await sealchat.members.listOnline()` 返回当前频道的 `{ items: [{ userId, displayName }], truncated }`，按用户去重，最多 100 人，不含访客和观察连接。在线不代表拥有任何操作权限。此方法和权限复查只接受前台调用。
- `events.publish`：原 `publish(topic, payload)` 仍按实例广播；`publishChannel(topic, payload)` 只到当前频道；`publishTo(userId, topic, payload)` 只到该频道指定用户的已授权订阅连接。后二者没有频道时拒绝，不回退到广播。返回的 `eventId` 不表示对方在线或已收到；断线恢复应重新读取持久状态。定向接口不改变共享存储的可见性。

例如，世界实例中的“集合”只应通知发起人所在频道。前端需声明并获准 `backend.call` 和 `events.subscribe`，接收端订阅 `rally`；后端需声明并获准 `permissions.read` 和 `events.publish`。下面的应用允许世界或当前频道管理员发起集合：

```js
sealchat.rpc.handle('rally', async (ctx) => {
  const user = ctx.executionUser
  if (!user || !(user.canManageWorld || user.canManageChannel)) {
    return { ok: false, reason: '管理权限不足' }
  }
  const { eventId } = await sealchat.events.publishChannel('rally', { by: user.id })
  return { ok: true, eventId }
})
```

本地验证时，先在 `dev/scenario.json` 的 `worlds[].roles` 中为 `bob` 设置 `member`，只在频道 `C1` 的 `managers` 中加入 `"bob"`。同一世界实例在 `C1` 和 `C2` 各打开一个客户端：Bob 在 `C1` 可发起集合，`C2` 不应收到通知；Bob 在 `C2` 发起应被拒绝。测试中可用 `world.setChannelManager("bob", "C1", false)` 撤销频道管理权，再用 `world.setRole("bob", "admin")` 验证世界管理权。

本地通过不代表目标服务器支持这些接口或已批准相应能力。权限字段缺失时应拒绝管理操作；定向发送失败时不要改用 `publish`，否则世界实例会把通知发到其他频道。

## 实时协作与频道热状态

前端声明并获准 `backend.call`、`events.subscribe`，需要上下文变化通知时加 `context.read`。后端声明并获准 `realtime`、`events.publish`，按身份裁决还需 `permissions.read`。这些是新增能力，旧服务器、旧 SDK 和已有授权不会自动支持。前端不能发布保留的 `sc.rt.`、`sc.gm.`、`sc.state.` 主题。

```ts
// 前端：同一 topic + key 仅保留最新预览。松手时取消未发帧，再提交最终坐标。
client.realtime.on('cursor', ({ user, x, y }) => paint(user, x, y))
await client.realtime.send('cursor', { x, y }, 'pointer')
client.realtime.cancel('cursor', 'pointer')
await client.backend.call('move', { id, x, y, revision })

// 后端：只使用可信上下文。应用仍需自行校验地图、可见性、占用和坐标。
sealchat.realtime.handle('cursor', (ctx, point) => {
  const actor = ctx.executionUser
  if (!actor?.canSendMessage || !Number.isFinite(point?.x) || !Number.isFinite(point?.y)) return
  return sealchat.realtime.broadcast('cursor', { user: actor.id, x: point.x, y: point.y })
})
```

- `broadcast` 仅当前频道，第三参 `{ audience: 'managers' }` 仅投递给其中仍有世界或频道管理权的订阅者。接收端用相同选项订阅。`sendTo(userId, topic, payload)` 仅定向当前频道。私密数据必须在广播前过滤，不要把权限交给前端。临时帧不重放；客户端应给预览设置过期时间。
- SDK 每 50 ms 最多发一批、一次在途，最多 16 项、整批不超过 16 KiB 且受部署上限约束。主题和状态键为 1–48 位，首位字母或数字，其余允许字母、数字、点、冒号、下划线、连字符。合帧键最多 128 个字符，仅在发送端使用。`send` 返回 `false` 表示被替换、取消、丢弃或繁忙；`true` 不保证接收端已收到。校验或权限错误会拒绝 Promise。批内依次执行，不是事务。
- 复用已认证会话。服务端实时批次间隔至少 25 ms，超时不超过 2 秒，独立在途和挂起计数，不占普通请求去重窗口；仍与 RPC 共用 VM 和宿主资源。生产 WebSocket 慢端按频道、实例、发送人和主题合并实时事件，独立对象需要分别使用主题。普通 RPC 仅在一分钟内保留最近 64 个已完成请求结果；需要长期幂等时用业务版本或操作 ID。
- 小型**频道公开**数据可选后端 `state`、`storage.read`；修改和落盘还需 `events.publish`、`storage.write`。不可同时声明前端 `storage.read` 或 `storage.write`。世界实例也按频道隔离。`scstate:` 是保留的持久化键前缀，后端不得直接改写；不要在公开状态中放隐藏棋子、个人信息或私有权限。
- `client.state.get(key)` 和 `sealchat.state.get(key)` 返回 `{ revision, value }`，初值为 `{ revision: 0, value: {} }`。`client.state.watch(key, listener, onError)` 先订阅再取快照，按版本合并补丁，跳号、重连时重新读取；返回停止监听函数。末条通知丢失没有下一条时，需主动重读。前端无直接修改接口。
- 后端 `await sealchat.state.patch(key, changes, { ifRevision })` 浅合并并通知，版本不符拒绝 `REVISION_CONFLICT`。每实例最多缓存 128 个文档，单个值按保守 UTF-8 估计最多 12,000 字节。脏文档不驱逐；密集更新应合并。**只有 `await sealchat.state.flush(key)` 成功才确认该快照持久化**。并发刷盘可能返回 `RUNTIME_BUSY`，通知和存储不是事务。未刷盘状态在实例回收或重启后可能回退，重要操作必须等刷盘成功并处理失败。大型场景仍应使用后端私有存储、增量读取和可靠 RPC。

## 先跑通示例

普通开发者可直接使用 `npx @sealchat/cli`。联调时将独立 CLI 仓库放到 SealChat 的 `tools/sealchat-cli/`，在其中准备本平台的依赖并运行 `npm run build`。以下命令在 SealChat 根目录执行。

```sh
node tools/sealchat-cli/dist/cli/bin.mjs app dev tools/sealchat-cli/templates/channel-app/basic --static
```

打开终端打印的 `Dev Host` 地址，默认是 `http://127.0.0.1:5180/`。`--static` 会先构建示例，再用隔离 iframe 加载产物，适合打包前验收。日常修改代码时去掉 `--static` 即可使用热更新。端口被占用可追加 `--port 5181`，按 `Ctrl+C` 停止。

| 在调试页操作 | 应该看到 |
| --- | --- |
| Alice 点 `+1` | Alice、Bob 和另一频道的 Carol 的计数一起增加。 |
| Bob 点 `ping` | Alice 的“最近 ping”显示 `bob`。 |
| Carol 点 `+1` | 提示 `PERMISSION_DENIED`，所有人的计数不变。 |

示例的角色、频道和实例由基础模板的 `dev/scenario.json` 定义。三人能看到同一个计数，是因为他们打开的是同一个**世界实例**；单独安装的频道实例不会共享这份数据。

## 开发自己的应用

调试页默认每行一个客户端。拖动应用视口右下角可调整宽高；“缩放”改变应用内容比例，`1:1` 恢复原比例，两者都不会重载 iframe。“弹出窗口”在独立页打开同一个客户端和实例：新页有自己的 iframe 会话，共享运行时和业务数据，不复制尚未保存的界面状态。

自动化可以直接访问 `/?client=alice`，或使用弹出链接中的 `instance` 参数指定实例。Playwright 可用 `page.locator('[data-client="alice"]').frameLocator('iframe')` 定位应用，不必依赖窗口顺序或坐标。

以 `app create ./my-app --template basic` 为起点。修改 `manifest.json` 中的应用 ID、名称和所需能力，在 `src/` 编写界面。新脚手架可在应用目录执行 `npm run dev`。要联调本地源码，设置环境变量 `SEALCHAT_CLI_PATH` 指向 CLI 的绝对路径，或在工作区根目录创建不提交的 `.sealchat.local.json`：

```json
{"cli":{"source":"local","path":"../sealchat/tools/sealchat-cli","watch":true}}
```

相对路径以配置文件为准。使用 `npm run sealchat -- app validate .` 等启动器命令才能读取此配置，直接调用 `npx` 不读取。只在受信任的工作区启用本地执行。应用与调试页支持热更新，Worker 独立重载；运行时、场景或清单修改会重启会话。主仓 UI 的开发服务也可设置 `SEALCHAT_CLI_PATH` 联调 SDK，生产构建始终使用已纳入版本控制的 `ui/channel-sdk` 快照。

```sh
cd my-app
npm run validate
npm run dev
# 停止开发服务后
npm test
npm run pack
```

`validate` 检查 manifest，不等于验证整个 ZIP。`pack` 默认先构建，再把 ZIP 放到应用目录的 `dist/pack/`，终端会打印文件路径和 SHA-256。构建会清空输出目录，不要把源码放进 `dist/`。

## 导入真实 SealChat

1. 要打包内置示例，运行 `node tools/sealchat-cli/dist/cli/bin.mjs app pack tools/sealchat-cli/templates/channel-app/basic`。
2. 用世界管理员账号在频道中打开 **频道应用 → 添加应用 → 上传应用包 ZIP**（也可点击 **从链接安装** 粘贴 `sealchat-app.json` / GitHub 仓库链接，或在 **世界详情 → 应用库 → 从链接安装 / 导入应用包** 操作）。“导入控件 JSON”只接收网页控件，不接收 ZIP。
3. 上传或从链接安装后在同一流程中审核权限、填写必填配置并启用，再选择 **仅此频道**（数据只属于该频道）或 **整个世界**（所有频道共用一份数据）。平台管理员可在 **平台管理 → 频道嵌入工具 → 从链接创建应用 / 上传应用包创建** 直接发布为平台应用。

### GitHub 自动发布与内置更新

如需面向社区分发应用并支持 SealChat 内置一键更新与回滚，可使用 `sealchat app init-release` 生成 GitHub Actions 自动发布工作流，在 GitHub Release 发布时自动打包 ZIP 并生成 `sealchat-app.json`。完整规范见 [频道应用发布与远程更新指南](channel-app-release-guide.md)。

可选的 `backend/worker.js` 私有保存，在服务器的 Goja 中执行；本地开发使用 Node adapter。`frontend/` 是公开资源，不要把密钥放进前端代码或构建产物。

## 后台预算与部署配置

默认源码上限为 5 MiB，连续 JavaScript 执行基础预算为 2000 ms，每个 VM 另有 3000 ms 突发额度，初始化 2000 ms，单次调用总超时 30000 ms。完整配置及单位见仓库根目录 `config.yaml.example` 的 `channelApp` 区域。省略、非正数或无效数值独立回退到默认值，修改配置后重启服务器。导入验证、私有源码读取、编译和执行共享有效限制，storage 配额及权限规则不受影响。

离线 CLI 无法获知服务器的配置。部署提高限制时，用一个 JSON 文件将相同数值同步到 `build`、`pack`、`dev` 和 `check-backend`，例如 `limits.json`：

```json
{"channelApp":{"maxSourceBytes":8388608,"sliceBudgetMs":1200,"callTimeoutMs":60000,"maxPayloadBytes":262144}}
```

```sh
npx @sealchat/cli app pack ./my-app --limits ./limits.json
npx @sealchat/cli app dev ./my-app --limits ./limits.json
npx @sealchat/cli app check-backend ./my-app --limits ./limits.json
```

JSON 也可以直接包含数值项而不套 `channelApp`。这些是开发/校验参数，不能通过 manifest 提高服务器限额。Goja checker 支持 `-limits limits.json`；Node 使用 V8 原生调用栈，不能按 VM 配置 Goja 的栈帧深度，因此 `maxCallStackSize` 的兼容性以 Goja 校验和生产执行为准。

新 SDK 的 `backend.call` 默认没有独立的本地倒计时，由宿主处理预算。生产 UI 在 `session.open` 中取得 `runtimeLimits`，按有效 `maxPayloadBytes` 校验，并等待 `callTimeoutMs + initBudgetMs + 8000` 毫秒；旧服务器未提供限制时保留原 128 KiB / 38 秒兼容行为。等待超出 JS timer 可表示范围时交由服务端超时及会话关闭处理。Goja 同步编译不能中断，冷启动编译耗时仍可能超过客户端等待余量。

调用方可传 `backend.call(method, params, { timeoutMs })` 缩短本地等待；这不取消服务端调用或撤销已提交副作用。使用旧 SDK 的应用仍有默认 40 秒本地超时：提高服务器预算后应重新构建，或显式设置足够长的 `timeoutMs`。其他 SDK 请求默认仍为 10 秒。

生产宿主会在 WebSocket 重连或 Worker 前台会话到期后自动取得新会话，控件列表刷新且桥接配置未变时保留 iframe 桥接。只有服务端明确返回顶层 `retryable: true` 的 `SESSION_EXPIRED`（调用尚未进入 Worker）时，宿主才自动重建会话并重试一次；断线、超时和 Worker 执行错误不会自动重放，以免重复推进回合或发送消息。

## 外部系统接入

后台可用 `sealchat.external.rest(method, path, handler)` 和 `sealchat.external.ws(path, { onOpen, onMessage, onClose })` 注册外部入口，世界批准 `external.rest` / `external.ws` 后生效。世界管理员在“频道应用”里生成 token：每个世界应用只有一个，明文只显示一次，服务器只保存哈希；重置后旧 token、已连接的 WebSocket 和尚未开始的请求立即失效。

入口为 `/api/v1/channel-apps/<worldAppId>/instances/<instanceId>/external/<path>`。服务端客户端用 `Authorization: Bearer <token>`（REST 与 WebSocket 握手均可）；浏览器 WebSocket 连接后 5 秒内发送首帧 `{"type":"auth","token":"…"}`。token 不进 URL。外部执行没有用户：`ctx.executionUser` 为 `null`，`messages.send` 等用户动作一律返回 `USER_CONTEXT_REQUIRED`。完整示例、请求/响应格式、限额和关闭码见 CLI 的 `templates/channel-app/external-sync/README.md`。

世界管理员可在每个实例下复制完整地址。世界应用管理响应的 `externalEndpoints` 仅向管理员返回，`rest` 为 `{method, path}` 数组，`ws` 为路径数组，来自当前应用包实际注册的处理器。空数组表示没有对应入口；已申请外部能力但读取失败时省略该字段，可重试。入口可见不代表已授权，复制内容不含 token。

本地 Dev Host 不模拟外部网关，外部处理器用 `test:parity`（Node/Goja 同一用例）或真实 SealChat 验证。

**平台共享后端反向连接**与上述世界 token 入站网关不同。Dev Host 支持真实的本地后端进程连入，前提是设置独立测试变量 `SEALCHAT_DEV_BACKEND_TOKEN`（至少 32 字节），并将场景应用标记为 `templateRef: "platform:dev"`。默认不开此入口。完整测试命令见 CLI 的 `templates/channel-app/reverse-backend/README.md`。开发工具不模拟平台管理员登录、持久化 token 或出站 HTTPS 签名；正式连接模式和轮换由 Go 网关测试覆盖。

## 测试与 SDK

运行 `node tools/sealchat-cli/scripts/test-go.mjs api -count=1 -v`（或将 `api` 换为 `service`），可用 Go 当前平台的生产源文件编译专项测试。这个入口不编译无关测试，不能替代标准 `go test ./...`。外部客户端验收需要 Node、Python 和 Chrome 全部可用；CDN 浏览器测试需要字体和三个独立的临时 Chrome 配置目录。Starter 的真实导入由 `verify:starter` 提供 ZIP 后单独执行。

| 命令（仓库根目录） | 用途 |
| --- | --- |
| `npm --prefix tools/sealchat-cli test` | 运行 CLI、多人同步和打包测试。 |
| `npm --prefix tools/sealchat-cli run test:browser` | 用真实 Chrome/Chromium 测试三个 iframe、权限、重连和资源加载。可用 `CHROME_PATH` 指定浏览器；浏览器缺失时会跳过，不算通过。 |
| `npm --prefix tools/sealchat-cli run test:parity` | 验证 SDK 快照、浏览器产物、协议、运行限制和 Goja 合同。 |
| `npm --prefix tools/sealchat-cli run verify:starter` | 把 `basic` 和 `external-sync` 模板复制到干净临时目录，执行 dev、validate、build、Goja 校验、pack，检查 ZIP 不含 `node_modules`/`.env`/开发 fixture，再通过 `go test` 导入真实世界应用（Local 与隔离 fake S3）。`--skip-go` 时导入步骤记为未验证；`CHANNEL_APP_GO_TEST_FLAGS` 可给该 `go test` 追加参数。 |
| `npm --prefix ui run sdk:sync` | 从 CLI 导出 SDK 快照与 IIFE、ESM 产物；仅开发应用时无需运行。`sdk:check` 离线验证，无需 CLI。 |
