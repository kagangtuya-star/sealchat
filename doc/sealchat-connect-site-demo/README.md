# SealChat Connect 示例网站

零依赖的 Node.js 18+ 示例。`/demo` 演示不依赖第三方 Cookie 的完整跨站应用会话；`/` 保留独立页面的本站注册/登录、SealChat 跳转与弹窗登录、静默检测、绑定冲突拒绝和解除绑定。身份认证协议见 [SealChat Connect](../sealchat-connect.md)。

## 最小测试页

[`demo.html`](demo.html) 包含认证、读取受保护 API 和注销操作，没有框架、构建步骤或外部资源。服务启动后直接访问 **`http://localhost:5173/demo`**。用户信息来自携带应用令牌的 API 请求，弹窗消息不直接返回用户身份或长期凭证。

支持三种打开方式：

- **直接部署**：按下方命令启动服务，打开 `/demo`。
- **HTML / iframe 嵌入**：将下面代码粘贴到 HTML 页面或 SealChat iForm。
- **整页 HTML 嵌入**：将 `demo.html` 全部内容复制到 iForm HTML 中，或直接用浏览器打开该文件；将页面「Demo 服务地址」填写为已启动的服务地址。

```html
<iframe
  src="http://localhost:5173/demo"
  title="SealChat Connect 测试"
  style="width:100%;height:560px;border:0"
  sandbox="allow-scripts allow-forms allow-same-origin allow-popups allow-popups-to-escape-sandbox"
></iframe>
```

任意 HTTP(S) 来源的跨站 iframe、opaque origin 的 `srcdoc` / 本地 HTML 都可使用此流程，不要求应用与 SealChat 同站。所有嵌入 API 请求显式使用 `credentials: 'omit'`；弹窗作为顶层窗口完成认证，只有弹窗中的 `state` 校验使用本站 Cookie。

SealChat 的 IForm URL、HTML `srcdoc`、工作台网页及相关外链窗口默认允许登录弹窗脱离 sandbox，原 iframe 的隔离保持不变。手写 `<iframe>` 或其他宿主也必须允许 `allow-popups allow-popups-to-escape-sandbox`；嵌套 iframe 的祖先限制也会生效。HTML 嵌入不需要额外开启 `allow-same-origin`。弹窗被拦截时页面显示错误，不回退到仍依赖 Cookie 的 iframe 内跳转。

HTML 页**仍需要配套 Node 服务兑换 SealChat code、签发交接码和应用令牌**。`client_secret` 只配置在服务端。页面中的 Demo 服务地址、服务端 `PUBLIC_URL` 和 SealChat 登记的回调地址必须对应同一公开服务；示例会拒绝跳转到与输入服务不同 origin 的认证地址。

## 跨站会话流程与接口

```text
iframe ── POST /api/embed/prepare（随机 requestId、verifier）──▶ 应用后端
       ◀─ startUrl（不含 verifier）─────────────────────────
弹窗 ── startUrl → SealChat 授权 → 应用回调 ────────────────▶ 后端兑换身份
iframe ◀─ postMessage（requestId、一次性交接码）──────────── 弹窗
iframe ── POST /api/embed/exchange（交接码、requestId、verifier）▶ 应用后端
       ◀─ sessionToken、expiresIn ──────────────────────────
iframe ── Authorization: Bearer <应用令牌> ─────────────────▶ 受保护 API
```

1. 用户点击时同步打开空白弹窗，避免异步请求丢失浏览器的用户激活。iframe 用 `crypto.getRandomValues` 生成 16 字节请求 ID 和 32 字节校验凭据 `verifier`，以十六进制编码。凭据保留在本页内存，仅通过请求体发送给应用后端，不放入 URL 或弹窗消息。
2. `POST /api/embed/prepare` 接受 `{ requestId, verifier }`。后端保存凭据的 SHA-256 哈希，绑定浏览器请求的 `Origin`、请求 ID 和 10 分钟有效期，返回 `{ startUrl }`。弹窗导航到此地址；准备记录只允许发起一次。
3. 弹窗发起 SealChat Connect。每次授权使用独立的 `sc_state_<state>` HttpOnly、`SameSite=Lax` Cookie，避免多个嵌入页并发登录互相覆盖。回调核对 Cookie 与服务端记录，兑换身份并校验 `clientId`、`intent`；这些步骤发生在弹窗顶层，不依赖 iframe 的第三方 Cookie。
4. 后端生成 **60 秒、一次性** 的交接码，只保存其哈希，绑定本次请求、凭据哈希、来源和应用用户。回调发送 `{ type: 'sealchat-connect-demo.result', requestId, ok, handoffCode, message }`。普通 origin 使用精确 `targetOrigin`；opaque origin 必须使用 `'*'`，因此接收方还必须核对 `event.origin`、`event.source` 和随机请求 ID，兑换时必须提交原始凭据。
5. `POST /api/embed/exchange` 接受 `{ handoffCode, requestId, verifier }`。后端在核对来源、凭据和有效期后消费交接码，返回 `{ sessionToken, expiresIn: 900 }`。错误凭据或来源不能消费合法交接码，已成功兑换的交接码不能重放。
6. `GET /api/embed/session` 必须携带 `Authorization: Bearer <sessionToken>`，返回 `{ user: { id, username, displayName, sealchatSub }, expiresAt }`。令牌独立于 SealChat 登录凭证，后端只保存令牌哈希，并绑定来源；此接口不会回退到 Cookie 认证。
7. `POST /api/embed/logout` 携带同一请求头，撤销该令牌。点击退出时先清除本页和标签页缓存，即使注销请求失败也不在刷新后恢复；服务端未撤销的令牌仍受原到期时间限制。

### 刷新恢复与有效期

| 页面环境 | 刷新后的行为 |
| --- | --- |
| 独立网站首页 `/` | 沿用本站 HttpOnly Cookie。生产应用需要跨重启保持登录时，应将普通会话持久化到数据库并设置有效期；本示例后端只用内存。 |
| HTTP(S) 的 `/demo` 或普通 URL iframe | `sessionStorage` 可用时，保存短期应用令牌、服务地址和 `/api/embed/session` 返回的绝对 `expiresAt`。刷新先向原服务验证，成功后才显示 API 返回的用户。 |
| opaque `srcdoc`、本地文件或浏览器拒绝标签页存储 | 仅使用内存令牌。当前页面仍能登录和调用 API；刷新后需再次点击认证。跨站 URL iframe 也可能被浏览器按此方式限制。 |

缓存键包含应用名、页面 origin 和规范化的服务地址（含端口和部署前缀）。页面使用部署时填入的服务地址恢复，**不从缓存选择请求目标**；手动测试其他服务时，刷新后重新选定同一地址即可验证其会话。验证请求禁用重定向，令牌不会随重定向发送。过期、`401` 和退出会清除对应缓存，网络错误可点击「读取受保护的会话 API」重试；退出或切换地址后，旧请求的响应不会恢复原身份。

刷新不续期。这个示例的令牌由服务端签发，有效期 15 分钟，不保证关闭标签页再打开仍能登录。嵌入弹窗不写独立页面的登录 Cookie，Bearer 失败也不会切换到 Cookie 身份。需要长期静默恢复的应用，优先评估同站 HTTPS、独立子域名、host-only HttpOnly Cookie 和服务端持久会话；Cookie 不按端口隔离，不能用同一主机的不同端口隔离多个站点的同名 Cookie。

调用示例（省略错误处理，完整实现见 `demo.html`）：

```js
const response = await fetch(`${service}/api/embed/session`, {
  credentials: 'omit',
  redirect: 'error',
  headers: { Authorization: `Bearer ${sessionToken}` },
})
const { user } = await response.json()
```

所有 `/api/embed/*` 接口支持无凭据的 CORS 预检，允许 `Content-Type`、`Authorization` 请求头，使用 `Access-Control-Allow-Origin: *`，不启用 `Access-Control-Allow-Credentials`。允许任意来源是本示例的公开嵌入契约；API 的授权依赖应用令牌与交接凭据，不能仅凭 CORS 或 `Origin` 判断用户身份。不要把这个 CORS 配置直接套到依赖 Cookie 的管理、账号绑定或其他私有接口。

相较旧版直接回传 `identity` 的测试页，本版消息改为返回 `handoffCode`；旧的 `demo_request` / `opener_origin` 发起参数由 `/api/embed/prepare` 取代。复制过旧版示例的应用需同时更新页面、服务端和消息处理代码，不能混用两版。SealChat Connect 的授权和兑换接口保持兼容。

## 启动服务

在 SealChat「平台管理 → 外站登录」登记：

- 回调地址：`http://localhost:5173/auth/sealchat/callback`
- 入口地址：`http://localhost:5173/demo`
- 启用「登录免确认」以体验自动登录。

从仓库根目录启动，无需安装依赖：

```bash
SEALCHAT_URL=http://chat.example.com:5230 \
CLIENT_ID=scc_xxx CLIENT_SECRET=scs_xxx \
PUBLIC_URL=http://localhost:5173 \
node doc/sealchat-connect-site-demo/server.mjs
```

PowerShell：

```powershell
$env:SEALCHAT_URL = 'http://chat.example.com:5230'
$env:CLIENT_ID = 'scc_xxx'
$env:CLIENT_SECRET = 'scs_xxx'
$env:PUBLIC_URL = 'http://localhost:5173'
node doc/sealchat-connect-site-demo/server.mjs
```

`SEALCHAT_URL` 应包含实际部署前缀。打开 `http://localhost:5173`，未登录本站时会先尝试一次静默登录；需要绑定已有账号时，先使用示例的本站账号登录，再点击「绑定 SealChat 账号」。

多网站接入时，每个示例服务使用各自独立的 `CLIENT_ID`、`CLIENT_SECRET` 和 `PUBLIC_URL`，`SEALCHAT_URL` 则与平台「外站登录」配置的 Connect 对外地址一致。平台入口和回调白名单不会修改本服务的环境变量；修改这些变量后需重启对应外站服务。完整的多网站对应关系及测试命令见 [多域名与多网站配置](../sealchat-connect.md#多域名与多网站配置)。

可用 `PORT=8080` 修改监听端口；未配置 `PUBLIC_URL` 时默认生成 `http://localhost:8080`。可用 `HOST=0.0.0.0` 指定监听地址。部署在反向代理后时，`PUBLIC_URL` 填浏览器访问的公开地址，`PORT` 填实际监听端口，并在 SealChat 登记对应的完整回调地址。SealChat 和示例网站都可直接使用 HTTP，域名、局域网 IP 和本机地址均可，无需证书或额外开关。示例在 HTTP 下不会设置 Secure Cookie。

例如局域网部署可设置 `SEALCHAT_URL=http://192.168.1.10:5230`、`PUBLIC_URL=http://192.168.1.20:8080`、`PORT=8080`、`HOST=0.0.0.0`，登记回调 `http://192.168.1.20:8080/auth/sealchat/callback`，再打开 `http://192.168.1.20:8080/demo`。HTTP 会明文传输认证信息；HTTPS 宿主嵌入 HTTP iframe 仍可能被浏览器拦截，可使用 HTTP 宿主或直接打开示例。

`/` 的账号绑定演示仍使用本站 Cookie，仅面向独立页面；需要嵌入时请使用 `/demo` 和上述请求头会话接口。绑定时会检查当前本站账号与发起时一致，并拒绝覆盖已有绑定。跨站登录不会授予频道、世界或 Embed Bridge 权限，也不会转发 SealChat 登录凭证。

示例服务端的账号、会话、绑定关系和待处理请求均只保存在内存，重启即清空；浏览器即使还有缓存也无法通过验证。生产实现应使用持久化账号、共享会话存储、原子消费交接码、限流和 HTTPS。仅短期应用 Bearer 可按上述方式保存到 `sessionStorage`，同源脚本可读取它。不要持久化 SealChat 登录凭证、`client_secret`、授权 code、交接码或 verifier，也不要把令牌写入 URL、日志、HTML 或 `localStorage`。应用的交接凭据机制不改变 SealChat Connect 协议。

本方案解决第三方 Cookie 被禁用时的应用认证与 API 会话。宿主仍须允许脚本和弹窗；CSP `frame-ancestors`、`X-Frame-Options`、HTTPS 混合内容、浏览器本地网络访问策略，以及切断 `window.opener` 的 COOP 配置仍可能阻止接入。生产环境应使用公网 HTTPS 服务，并保持认证弹窗的 opener 通信可用。

相关回归测试：

```bash
go test ./service ./api -run TestExternalAuth -count=1
node ui/scripts/sealchat-connect-regression.cjs
node --check doc/sealchat-connect-site-demo/server.mjs
node --test doc/sealchat-connect-site-demo/demo-regression.mjs
```

回归使用本机模拟 SealChat，无需配置真实站点或密钥；覆盖后端兑换、交接码凭据 / 来源绑定与重放拒绝、无 Cookie 的受保护 API、注销、opaque origin、CORS 预检、并发 state Cookie、取消授权、伪造消息拒绝和异步取消。实际接入时还应在启用第三方 Cookie 限制的浏览器中验证 URL iframe 和 HTML `srcdoc` 两种方式。

浏览器回归可使用本机测试夹具（仅生成模拟身份，不连接真实 SealChat）：

```bash
node doc/sealchat-connect-site-demo/browser-fixture.mjs
```

打开 `http://localhost:19080/url` 测试跨站 URL iframe，打开 `http://localhost:19080/html` 测试不带 `allow-same-origin` 的 opaque `srcdoc`。夹具从实际 IForm 组件读取 sandbox 权限，应用服务位于 `http://127.0.0.1:19081`，使用 19082 端口模拟 SealChat。点击认证、读取 API、退出会话；开发者工具中应看到 iframe 的 `/api/embed/*` 请求没有 Cookie，会话 API 携带 Bearer 请求头，HTML 模式请求的 `Origin` 为 `null`。用 Ctrl+C 停止夹具，不要将模拟认证服务用于部署。

验证刷新时，可先打开 `http://127.0.0.1:19080/url` 作为同站不同端口的对照：认证后刷新宿主页，应直接显示服务端验证后的用户；退出再刷新，应保持未登录。然后分别验证跨站 URL 和 opaque 页面，按上表判断结果。服务重启后刷新，旧令牌应被拒绝。
