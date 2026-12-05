# SealChat Connect：独立网站登录与账号绑定

SealChat Connect 让平台管理员认可的**独立网站**复用用户的 SealChat 登录态：

- **登录外站**：用 SealChat 身份登录网站（网站自建会话与账号）。
- **绑定已有外站账号**：已登录网站的用户，把自己的 SealChat 账号关联到网站账号。

它面向“脱离 SealChat iframe 也能独立运行”的网站。需要在频道内读写频道数据时，仍使用 [Channel Embed API](channel-embed-api-developer-guide.md)；两者互不影响，可同时使用。

## 1. 方案概览

采用简化的授权码流程（形似 OAuth 2.0 Authorization Code，但只交换身份，不签发任何 SealChat 访问令牌）：

```text
浏览器 ──① 跳转──▶ SealChat /api/v1/connect/authorize?client_id&redirect_uri&state&intent
                    │ 已登录 + 登录意图 + 站点“登录免确认”：立即 302 回网站（带 code）
                    │ 否则：SealChat 确认页（未登录先登录）→ 用户确认 → 302 回网站
浏览器 ◀─② 302──── redirect_uri?code=…&state=…
网站后端 ──③ POST /api/v1/connect/token (client_id, client_secret, code, redirect_uri)
         ◀──────── { sub, username, nickname, avatar, intent, clientId, authTime }
网站 ──④ 按 sub 查找/创建/绑定本站账号，建立本站会话
```

边界：

- 网站拿不到 SealChat 密码、登录 Token 或 Cookie；`code` 一次性、60 秒有效，且必须配合只在网站后端保存的 `client_secret` 兑换。
- 用户身份由 SealChat 服务端依据真实登录态（登录 Cookie 或前端登录会话）确定，网站无法指定用户。
- 只有管理员登记且启用的网站能发起；`redirect_uri` 必须与登记值**完全一致**，否则 SealChat 不会跳转。
- 身份信息只含用户 ID、用户名、昵称、头像；不含邮箱，不授予任何世界、频道、消息或 MCP 权限。
- “登录免确认”只作用于登录意图；**绑定意图总是需要用户在 SealChat 页面确认**。确认页展示服务端返回的账号快照，提交时核对账号；其他标签页切换账号后会刷新页面信息并要求重新确认。
- 待处理请求在读取确认页及自动提交时都会重新检查站点当前策略。管理员关闭“登录免确认”后，旧请求也会转为手动确认。

## 2. 管理员配置

「平台管理 → 外站登录」中添加网站：

| 字段 | 说明 |
| --- | --- |
| 网站名称 | 展示在确认页和“外部网站”菜单中 |
| 回调地址 | 每行一个，最多 10 个；支持 `http://` 和 `https://` 绝对地址，包括普通域名、局域网 IP 和本机地址；不能含 `#` |
| 入口地址 | 可选；支持 HTTP / HTTPS；填写后出现在 SealChat 顶部用户菜单「外部网站」中，用户点击即在新标签页打开 |
| 登录免确认 | 开启后，已登录 SealChat 的用户访问网站时直接完成登录 |
| 启用 | 停用后立即不能发起授权，也不能兑换 code |

保存后会显示一次 `client_id` 与 `client_secret`。密钥只保存哈希，丢失后只能「轮换密钥」（旧密钥立即失效）。删除或停用网站不会影响网站中已有的账号与会话。

### 多域名与多网站配置

在「外站登录」顶部设置 **SealChat Connect 对外地址**，填写浏览器和外站后端均可访问的完整 SealChat 地址，包含协议、端口和部署前缀，例如 `https://chat-b.example.com/sealchat`。对应配置键为 `connectPublicUrl`；保存后即时生效并持久化，重启仍保留。管理页的授权、兑换地址及身份响应中的 SealChat 头像地址使用此配置。

留空时，管理页按当前前端 API 的访问地址展示联调地址，**不会选择 `domain` 列表的第一项**。为兼容已有部署，未配置时身份响应中的头像仍使用平台主域名。多域名部署建议明确指定一个稳定的登录域名；不同域名的浏览器登录态不共享，换到另一个域名可能需要重新登录。此设置不会强制改写外站已发出的授权请求，也不会修改外站进程的环境变量。

每个独立网站以及测试/生产环境分别登记客户端，不要复用其他网站的 ID 和密钥：

| 配置 | 网站 A | 网站 B |
| --- | --- | --- |
| 外站后端 `SEALCHAT_URL` | `https://chat-b.example.com/sealchat` | `https://chat-b.example.com/sealchat` |
| 客户端 | A 的 `client_id` / 密钥 | B 的 `client_id` / 密钥 |
| 菜单入口 | `https://a.example.com/auth/sealchat/start` | `https://b.example.com/auth/sealchat/start` |
| 回调白名单与实际 `redirect_uri` | `https://a.example.com/auth/sealchat/callback` | `https://b.example.com/auth/sealchat/callback` |

`launchUrl` 只决定菜单入口，`redirectUris` 只决定允许哪些回调；真正的回调由外站在授权请求中明确选择，兑换时必须提交同一个值。多个回调没有“默认第一项”的语义。外站同时支持多个域名时，应从预配置的域名映射中选择回调，并绑定到本次 `state`，不要直接拼接未经校验的 `Host` / 转发头。使用示例服务时，`PUBLIC_URL` 是该外站自身的公开地址，修改后需重启**外站服务**。

菜单点击使用当前 SealChat 的 `GET /api/v1/connect/sites/{siteId}/launch`（包含部署前缀），携带现有登录 Cookie，由服务端实时检查站点并以不缓存的 `302` 跳转到当前入口。停用、删除或清空入口后返回 `404`，不再跳往旧地址；请求参数不能覆盖登记地址。菜单在管理员保存、展开和窗口恢复焦点时刷新。首次部署此修复时，需要刷新旧版本页面以加载新的菜单逻辑。

联调时可使用每个网站的「打开入口联调」。如果仍进入错误网站，核对首次入口，以及外站返回的授权 URL 中的 `client_id`、`redirect_uri` 和授权接口所在域名；不要分享密钥、完整 code 或登录 Cookie。

整个流程支持纯 HTTP 部署：SealChat、网站入口、授权跳转、回调及服务端身份兑换均不要求 HTTPS，也不需要额外开关。HTTP 会明文传输密钥、授权码和身份信息，这是为方便接入而接受的取舍。页面嵌入仍受浏览器混合内容规则约束：HTTPS 页面通常不能嵌入 HTTP iframe；纯 HTTP 场景可将宿主与示例也部署为 HTTP，或直接打开示例。

## 3. 使用流程

| 场景 | 体验 |
| --- | --- |
| 在 SealChat 内点「外部网站 → 某网站」 | 打开入口地址 → 网站发起授权 → SealChat 识别登录态 → 自动回到网站并登录（免确认站点无需任何点击） |
| 直接访问网站，SealChat 已登录 | 网站跳转或弹窗到 SealChat，免确认站点瞬间返回；否则显示一次确认页 |
| 直接访问网站，SealChat 未登录 | SealChat 显示登录页，登录后回到确认流程，再返回网站 |
| 网站首页静默检测 | 网站用 `prompt=none` 跳转，SealChat 不显示任何页面：能登录则返回 code，否则返回 `login_required` / `interaction_required` |
| 已登录网站账号，绑定 SealChat | 网站以 `intent=bind` 发起；SealChat 显示“确认绑定”页面，用户确认后返回 |

## 4. 协议

下文 `{SEALCHAT}` 为 SealChat 访问地址，**包含** `webUrl` 前缀（例如 `http://chat.example.com:5230/sealchat`），支持 HTTP / HTTPS。

### 4.1 发起授权（浏览器跳转）

```text
GET {SEALCHAT}/api/v1/connect/authorize
```

| 参数 | 必填 | 说明 |
| --- | --- | --- |
| `client_id` | 是 | 管理员页面提供的 `scc_…` |
| `redirect_uri` | 是 | 与登记值完全一致 |
| `state` | 强烈建议 | 随机值，≤1024 字符；原样带回。网站必须校验，并绑定到发起请求的浏览器 |
| `intent` | 否 | `login`（默认）或 `bind` |
| `prompt` | 否 | `none`：不显示任何 SealChat 页面；`consent`：即使免确认也显示确认页 |

只能用浏览器顶层导航（地址跳转或弹窗），不能用 fetch/XHR。

### 4.2 回调

成功：`{redirect_uri}?code=…&state=…`（保留回调地址原有 query）。

失败：`{redirect_uri}?error=…&state=…`：

| error | 含义 |
| --- | --- |
| `access_denied` | 用户在确认页点了取消 |
| `login_required` | `prompt=none` 且用户未登录 SealChat |
| `interaction_required` | `prompt=none` 但需要用户确认（绑定，或站点未开启免确认） |
| `invalid_request` | `intent` / `prompt` 取值无效 |

`client_id` 未登记 / 已停用、`redirect_uri` 未登记时，SealChat **不会**跳回网站，而是停在 SealChat 错误页。

### 4.3 兑换身份（网站后端）

```text
POST {SEALCHAT}/api/v1/connect/token
Content-Type: application/json 或 application/x-www-form-urlencoded

client_id=…&client_secret=…&code=…&redirect_uri=…
```

成功 `200`：

```json
{
  "sub": "SealChat 用户 ID（稳定，用作绑定键）",
  "username": "alice",
  "nickname": "Alice",
  "avatar": "https://chat.example.com/api/v1/attachment/xxx?v=xxx",
  "intent": "login",
  "clientId": "scc_…",
  "authTime": 1764460800
}
```

失败：`{"error": "…"}`。`401 invalid_client`（client 不存在、停用或密钥错误）、`400 invalid_grant`（code 无效、过期、已使用或 `redirect_uri` 不一致）、`400 invalid_request`。code 只能兑换一次；客户端认证通过并找到属于自己的 code 后即消费，后续回调地址或用户状态校验失败也会作废。缺少参数、客户端认证失败或提交其他客户端的 code 不会消费该 code。

授权入口与兑换接口共用按 IP 的限流（每分钟 30 / 60 次），超限返回 `429`。

## 5. 网站实现要点

1. **state**：发起前生成随机 `state`，保存在网站服务端并写入本浏览器的 HttpOnly Cookie；回调时两者一致才继续。这同时防止登录 CSRF 和“把攻击者的 SealChat 账号绑定到受害者”。
2. **校验 intent**：兑换结果中的 `intent` 应与网站发起时记录的一致。
3. **登录（intent=login）**：
   - 已有账号绑定了该 `sub` → 登录该账号；
   - 没有 → 创建新的本站账号，或提示“已有账号请先登录再绑定”。**不要**按用户名、昵称自动合并到已有账号。
4. **绑定（intent=bind）**：只能在网站已登录状态下发起，并且回调时仍是同一个网站账号。
   - 该 `sub` 已绑定网站的其他账号 → 拒绝；
   - 当前账号已绑定另一个 `sub` → 拒绝，要求先解除绑定；
   - 不得静默覆盖任何已有绑定。
5. **会话**：拿到身份后建立网站自己的会话（Cookie 等）。SealChat 不提供刷新令牌，也不会通知网站用户已退出 SealChat；网站会话有效期由网站自行决定。
6. **弹窗模式**：用 `window.open` 打开网站自己的发起地址（如 `/auth/sealchat/start?popup=1`），独立页面可在回调建立 Cookie 会话后通知原窗口刷新。消息接收方核对 `event.origin`、`event.source` 和本次请求 ID；跨站嵌入按下一项交接应用会话。弹窗必须由用户点击触发；iframe 中被拦截时应提示重试，不回退到 iframe 内的 Cookie 登录。
7. **静默检测**：未登录访问时可用 `prompt=none` 跳转一次并记录“已尝试”，避免循环；收到 `login_required` / `interaction_required` 时直接显示网站自己的登录页。
8. **跨站 iframe 会话**：弹窗认证成功不代表 iframe 能读取网站会话 Cookie。使用应用后端签发的短时一次性交接码，通过 `postMessage` 回传；iframe 提交自己预先生成并绑定到本次请求的随机校验凭据兑换应用令牌，后续 API 使用 `Authorization: Bearer`、`credentials: 'omit'`。应用后端负责凭据 / 来源绑定、交接码一次性消费、令牌有效期和撤销，不传递 SealChat 登录凭证。实现和接口见 [示例说明](sealchat-connect-site-demo/README.md#跨站会话流程与接口)。
9. **刷新恢复**：普通 URL iframe 可在 `sessionStorage` 中按应用和来源保存短期应用令牌、受校验的服务地址和服务端到期时间。初始化时向部署配置指定的服务验证，再决定是否展示登录界面；过期、`401` 和退出清理缓存。opaque `srcdoc` 或存储被禁用时仅用内存。刷新不延长有效期，关闭重开也不保证恢复。需要长期静默登录时，优先评估同站 HTTPS 独立子域名与本站持久 Cookie；Cookie 不按端口隔离。见[刷新恢复与有效期](sealchat-connect-site-demo/README.md#刷新恢复与有效期)。
9. **sandbox**：SealChat 的 IForm、工作台和相关外链容器允许 `allow-popups allow-popups-to-escape-sandbox`，登录弹窗不继承 iframe sandbox；原 iframe 保留隔离。手写嵌入代码和其他宿主需要配置相同权限，并核对全部祖先 iframe。opaque origin 的 HTML 嵌入无需开启 `allow-same-origin`；接收消息时仍必须验证服务来源、窗口和请求 ID。

## 6. 示例

[`sealchat-connect-site-demo/server.mjs`](sealchat-connect-site-demo/server.mjs) 是零依赖的 Node.js 18+ 示例网站，演示本站账号注册/登录、跳转登录、弹窗登录、`prompt=none` 静默检测、绑定与冲突处理、解除绑定。

服务启动后，访问 `/demo` 可验证跨站弹窗认证、一次性交接码兑换、应用令牌访问受保护 API 和注销，整个 iframe 流程不依赖第三方 Cookie。也可将 [`demo.html`](sealchat-connect-site-demo/demo.html) 直接嵌入 HTML / iframe，包括 opaque origin 的 `srcdoc`。端口配置、接口契约和运行方法见[示例说明](sealchat-connect-site-demo/README.md)。密钥和 SealChat code 兑换始终由配套服务处理；`/` 保留独立页面的账号绑定演示。

```bash
SEALCHAT_URL=http://chat.example.com:5230 \
CLIENT_ID=scc_xxx CLIENT_SECRET=scs_xxx \
PUBLIC_URL=http://localhost:5173 \
node doc/sealchat-connect-site-demo/server.mjs
```

在 SealChat 中登记回调地址 `http://localhost:5173/auth/sealchat/callback`、入口地址 `http://localhost:5173/auth/sealchat/start`。

## 7. 已知限制与取舍

- 面向“认可网站”的轻量方案，不是通用 OAuth/OIDC 平台：没有 scopes、ID Token、Discovery、PKCE、刷新令牌或用户级授权记录。
- 免确认登录依赖 SealChat 登录 Cookie（`SameSite=Lax`，顶层跳转可携带）；Cookie 缺失时会先进入 SealChat 确认页，由前端登录会话自动完成。
- 待确认请求（10 分钟）与 code（60 秒）保存在 SealChat 进程内存中，重启后失效，网站重新发起即可。多实例部署需要会话粘滞。
- `sub` 直接使用 SealChat 用户 ID，便于与 Embed SDK 的 `user.getCurrent().id` 对应；代价是同一用户在不同认可网站间可被关联。
- 用户在 SealChat 退出、被禁用或网站被停用，不会使网站已建立的会话失效；只会阻止新的登录。
