# SealChat 频道应用调试工具

不启动 SealChat，也能在本地用三个用户调试同一个频道应用。调试页为每个用户打开独立 iframe，三个 iframe 通过真实 SDK 协议连接同一个内存运行时。刷新客户端可以测试重连；停止工具后，调试数据不会写入 SealChat。

## 先跑通示例

以下命令在 **SealChat 仓库根目录**执行。工具复用 `ui/node_modules`，不需要在 `tools/channel-app` 单独安装依赖。请使用与 UI 依赖相同的系统环境：例如在 Windows 安装的依赖，就在 PowerShell 运行；若 PowerShell 拦截 `npm.ps1`，将 `npm` 换成 `npm.cmd`。

```sh
npm --prefix tools/channel-app run dev -- --static
```

打开终端打印的 `Dev Host` 地址，默认是 `http://127.0.0.1:5180/`。`--static` 会先构建示例，再用隔离 iframe 加载产物，适合打包前验收。日常修改代码时去掉 `--static` 即可使用热更新。端口被占用可追加 `--port 5181`，按 `Ctrl+C` 停止。

| 在调试页操作 | 应该看到 |
| --- | --- |
| Alice 点 `+1` | Alice、Bob 和另一频道的 Carol 的计数一起增加。 |
| Bob 点 `ping` | Alice 的“最近 ping”显示 `bob`。 |
| Carol 点 `+1` | 提示 `PERMISSION_DENIED`，所有人的计数不变。 |

示例的角色、频道和实例由 [dev/scenario.json](templates/basic/dev/scenario.json) 定义。三人能看到同一个计数，是因为他们打开的是同一个**世界实例**；单独安装的频道实例不会共享这份数据。

## 开发自己的应用

调试页默认每行一个客户端。拖动应用视口右下角可调整宽高；“缩放”改变应用内容比例，`1:1` 恢复原比例，两者都不会重载 iframe。“弹出窗口”在独立页打开同一个客户端和实例：新页有自己的 iframe 会话，共享运行时和业务数据，不复制尚未保存的界面状态。

自动化可以直接访问 `/?client=alice`，或使用弹出链接中的 `instance` 参数指定实例。Playwright 可用 `page.locator('[data-client="alice"]').frameLocator('iframe')` 定位应用，不必依赖窗口顺序或坐标。

以 [templates/basic](templates/basic/) 为起点。修改 `manifest.json` 中的应用 ID、名称和所需能力，在 `src/` 编写界面。npm 快捷命令固定操作内置示例；调试自己的目录请直接传给 CLI。下面的 `./my-app` 代表你的应用目录：

```sh
node tools/channel-app/scripts/channel-app.mjs validate ./my-app
node tools/channel-app/scripts/channel-app.mjs dev ./my-app
node tools/channel-app/scripts/channel-app.mjs pack ./my-app
```

`validate` 检查 manifest，不等于验证整个 ZIP。`pack` 默认先构建，再把 ZIP 放到应用目录的 `dist/pack/`，终端会打印文件路径和 SHA-256。构建会清空输出目录，不要把源码放进 `dist/`。

## 导入真实 SealChat

1. 要打包内置示例，运行 `npm --prefix tools/channel-app run pack`。
2. 用世界管理员账号打开 **世界详情 → 频道应用 → 导入应用包**，选择 ZIP。也可以从 **频道嵌入窗 → 导入应用包** 上传；“导入控件 JSON”是旧表单入口，不接收 ZIP。
3. 在世界的“频道应用”中批准所需能力并启用。要跨频道共享状态，点 **安装为世界实例**；要给当前频道独立的数据，在频道嵌入窗点 **安装内置工具 → 安装到本频道**。

可选的 `backend/worker.js` 私有保存，在服务器的 Goja 中执行；本地开发使用 Node adapter。`frontend/` 是公开资源，不要把密钥放进前端代码或构建产物。

## 后台预算与部署配置

默认源码上限为 5 MiB，连续 JavaScript 执行预算为 800 ms，初始化 2000 ms，单次调用总超时 30000 ms。完整配置及单位见仓库根目录 `config.yaml.example` 的 `channelApp` 区域。省略、非正数或无效数值独立回退到默认值，修改配置后重启服务器。导入验证、私有源码读取、编译和执行共享有效限制，storage 配额及权限规则不受影响。

离线 CLI 无法获知服务器的配置。部署提高限制时，用一个 JSON 文件将相同数值同步到 `build`、`pack`、`dev` 和 `check-backend`，例如 `limits.json`：

```json
{"channelApp":{"maxSourceBytes":8388608,"sliceBudgetMs":1200,"callTimeoutMs":60000,"maxPayloadBytes":262144}}
```

```sh
node tools/channel-app/scripts/channel-app.mjs pack ./my-app --limits ./limits.json
node tools/channel-app/scripts/channel-app.mjs dev ./my-app --limits ./limits.json
node tools/channel-app/scripts/channel-app.mjs check-backend ./my-app --limits ./limits.json
```

JSON 也可以直接包含数值项而不套 `channelApp`。这些是开发/校验参数，不能通过 manifest 提高服务器限额。Goja checker 支持 `-limits limits.json`；Node 使用 V8 原生调用栈，不能按 VM 配置 Goja 的栈帧深度，因此 `maxCallStackSize` 的兼容性以 Goja 校验和生产执行为准。

新 SDK 的 `backend.call` 默认没有独立的本地倒计时，由宿主处理预算。生产 UI 在 `session.open` 中取得 `runtimeLimits`，按有效 `maxPayloadBytes` 校验，并等待 `callTimeoutMs + initBudgetMs + 8000` 毫秒；旧服务器未提供限制时保留原 128 KiB / 38 秒兼容行为。等待超出 JS timer 可表示范围时交由服务端超时及会话关闭处理。Goja 同步编译不能中断，冷启动编译耗时仍可能超过客户端等待余量。

调用方可传 `backend.call(method, params, { timeoutMs })` 缩短本地等待；这不取消服务端调用或撤销已提交副作用。使用旧 SDK 的应用仍有默认 40 秒本地超时：提高服务器预算后应重新构建，或显式设置足够长的 `timeoutMs`。其他 SDK 请求默认仍为 10 秒。

生产宿主会在 WebSocket 重连或 Worker 前台会话到期后自动取得新会话，控件列表刷新且桥接配置未变时保留 iframe 桥接。只有服务端明确返回顶层 `retryable: true` 的 `SESSION_EXPIRED`（调用尚未进入 Worker）时，宿主才自动重建会话并重试一次；断线、超时和 Worker 执行错误不会自动重放，以免重复推进回合或发送消息。

## 测试与 SDK

| 命令（仓库根目录） | 用途 |
| --- | --- |
| `npm --prefix tools/channel-app test` | 检查 SDK 产物是否与源码一致，并运行协议、多人同步和打包测试。 |
| `npm --prefix tools/channel-app run test:browser` | 用真实 Chrome/Chromium 测试三个 iframe、权限、重连和资源加载。可用 `CHROME_PATH` 指定浏览器；浏览器缺失时会跳过，不算通过。 |
| `npm --prefix tools/channel-app run build:sdk` | 修改 `packages/sdk/src/` 后，重新生成供 SealChat 使用的 IIFE 和 ESM 两份 SDK；仅开发应用时无需运行。 |
