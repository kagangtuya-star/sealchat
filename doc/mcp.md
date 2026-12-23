# 平台 MCP 接入

平台管理员在“平台管理 → MCP 接入”开启服务并配置模块上限，使用标题栏的保存按钮。默认关闭。用户在共用的“个人信息 → Personal API Keys / MCP”自行创建 Key，无审批、世界或频道绑定。默认授权只读、有效期 90 天，可明确选择不过期；每用户最多 10 个未撤销 Key。

地址为公开站点基础路径加 `/mcp`，例如 `https://chat.example/mcp`、`http://chat.example:3212/mcp` 或子路径部署的 `https://chat.example/sealchat/mcp`。它与旧 `agt_` 世界访问链接无关。`config.yaml` 的 `domain` 可用 `;` 分隔多个公开域名，例如 `https://chat.example;https://chat-tunnel.example`；第一个域名仍作为需要单一公开地址的默认主域名，MCP Host/Origin 校验接受配置中的任意域名。反向代理应保留站点基础路径，并在既有 `proxy.trustedProxies` 中配置可信代理，由可信代理提供真实 Host 与协议头；默认仅信任本机回环代理 `127.0.0.1` 与 `::1`，Docker/远程代理仍需显式配置实际地址或网段。HTTP 与 HTTPS 请求均放行（Origin 仍须匹配当前请求协议与已配置域名，无 Origin 的非浏览器请求可以访问）。

这是 Go SDK v1.8.0 的 MCP Streamable HTTP，使用无会话状态及 JSON 响应。握手、协议版本协商与 JSON-RPC 格式由 SDK 处理。只声明 Tools；没有 Resources、Prompts、Sampling 或通用 Tasks。

## 个人 Key

每次 HTTP 请求带 `Authorization: Bearer sc_mcp_<publicId>.<secret>`。仅创建或轮换响应显示完整 Key；关闭界面后不可读取。数据库只保存 SHA-256 摘要和显示尾号，不接受 URL 参数、Cookie、网页登录 Token、BOT Token 或 `agt_` Token。

Key 只用于 `/mcp` 和专用上传端点，不能认证账号或平台管理 API。后续调用实时检查平台开关、Key 撤销及到期状态、用户存在及禁用状态。实际授权始终是 **平台允许 scopes ∩ Key scopes ∩ 当前业务权限**，不会沿用创建 Key 时的角色。

关闭平台后可以在个人信息查看和撤销已有 Key，但不能新建、编辑或轮换。停用模块只使对应授权暂时无效，保留 Key 保存的 scopes；编辑时允许保留或删除已有授权，但不能新增当前平台未开放的 scope。撤销、降权或关闭平台阻止后续调用，不能回滚已提交写入或取消已接受的原生 AI 任务。轮换使旧 secret 立即失效，不延长到期时间。

SealChat MCP 同时支持 **Personal API Key / PAT** 和 **OAuth 2.1 Authorization Code + PKCE**。PAT 适合 Claude、Codex 和支持自定义 Bearer 的普通 MCP Client；OAuth 主要用于 ChatGPT 等标准 OAuth MCP Client。两种凭证最终解析成同一个 `MCPActor`，复用相同工具、34 个 scopes、实时业务 ACL、限流和审计日志。OAuth access/refresh token 不能认证普通 SealChat REST API，也不会转换成网页登录 token。

## ChatGPT OAuth

在 ChatGPT 自定义 MCP 中选择 **OAuth** Authentication 模式，再选择 **CIMD**（public client token endpoint authentication 为 `none`），填写本站公开 HTTPS MCP URL，不提供静态 client credentials。此版本只预认可 ChatGPT stable public client：`client_id=https://chatgpt.com/oauth/client.json`，回调精确为 `https://chatgpt.com/connector_platform_oauth_redirect`。不填写 client secret；若客户端要求任意 client ID、secret 或动态注册，本版不支持该连接方式。不支持 DCR、OIDC、ID Token、JWT/JWKS、client_credentials、password 或 implicit flow，默认不需要额外 OAuth 平台配置。选择纯 OAuth，因为 MCP 握手和 tools/list 同样要求认证；官方接入说明见 [Add custom MCP server](https://developers.openai.com/api/docs/guides/custom-mcp-server) 和 [Authentication](https://developers.openai.com/plugins/build/auth)。

默认执行在线 CIMD 获取与校验：只 GET 上述固定 HTTPS URL，不接受任意 client URL，也不跟随 HTTP redirect。专用 HTTP Client 总超时 5 秒，JSON body 上限 64 KiB，要求 2xx 与 JSON Content-Type。文档须声明精确 client_id、固定 redirect，以及 `code`、`authorization_code`、`none` 能力；可以同时列出其他认证方法，但 SealChat 只接受 public client `none`。成功验证的必要 metadata 在进程内缓存 1 小时，TTL 内不重复请求；冷启动或缓存过期后获取失败时返回 `temporarily_unavailable`，不使用过期缓存放行。参数校验先于远程请求，非法 client_id 不触发网络访问。两种模式均保留 `client_id_metadata_document_supported=true`，使 ChatGPT 继续选择同一个 CIMD client identity；兼容模式仅改变 SealChat 是否在线获取 metadata。

标准公开 discovery 路径（不需要 Bearer，响应 `application/json`、`Cache-Control: no-store`）：

- `GET /.well-known/oauth-protected-resource`
- `GET /.well-known/oauth-authorization-server`

这些路径始终注册在站点根目录。子路径部署同时兼容 `<webUrl>/.well-known/...`，以及 `/.well-known/oauth-protected-resource<webUrl>/mcp` 的 resource 路径形式。MCP 401 响应的 `WWW-Authenticate` 指向当前域名的根 protected-resource metadata。

完整流程：

1. ChatGPT 发现 metadata，使用 `response_type=code`、固定 client/redirect、空格分隔 scope、opaque state、PKCE `S256` challenge 和精确 resource 访问 `<webUrl>/oauth/authorize`。
2. 服务端验证平台开关、固定 client/redirect、PKCE S256、精确 resource、每个已知且开放的 scope 和当前可信 Host，默认完成上述在线 CIMD 校验；显式开启兼容模式时使用内置固定身份。随后创建 5 分钟有效的随机 authorization request，跳转到 `/#/oauth/mcp/authorize?request=...`（保留部署子路径）。
3. 前端复用现有登录页和 API Authorization header。登录后显示当前账号、中文权限描述和写入、AI 额度、线索发布风险，用户明确允许或拒绝。`GET/POST <webUrl>/api/v1/mcp/oauth/requests/:requestId` 仅供普通网页登录用户使用。
4. 允许将当前登录 userId 绑定请求，返回 ChatGPT 回调 URL；一次性 code 有效 2 分钟。拒绝返回 `error=access_denied`。授权成功及安全错误跳转都携带原样 state 和 `iss`；非法 client/redirect 在本站直接拒绝。
5. ChatGPT 以 `application/x-www-form-urlencoded` POST 到 `<webUrl>/oauth/token`，携带 `grant_type=authorization_code`、code、client_id、redirect_uri、resource、code_verifier。服务端校验 S256 和 issuer/resource 后返回 opaque access/refresh token，无 ID Token。
6. access token 格式 `sc_oauth_<publicId>.<secret>`，有效 **1 小时**；refresh token 格式 `sc_oauth_r_<publicId>.<secret>`，有效 **30 天**。数据库 `mcp_oauth_grants` 只保存 SHA-256 secret 摘要。`grant_type=refresh_token` 必须携带固定 client_id、原 resource 和 refresh_token；每次刷新轮换两个 secret，旧 access/refresh 立即失效，refresh 原始到期点不延长。每个连接独立创建 grant。

每次调用仍取 **平台 AllowedScopes ∩ OAuth 原授权 scopes ∩ 当前实时业务权限**。平台关闭某 scope 不改写原 grant，但立即影响 `tools/list`、`tools/call` 与上传；刷新不自动扩大授权。用户禁用、删除、BOT 状态、凭证撤销或到期均拒绝后续调用。MCP 关闭时 discovery 仍可读取，authorize/token 不签发权限，MCP 返回既有 `503 mcp_disabled`。

多 domain 的 OAuth issuer 是**当前已匹配 config.domain 的请求 origin**（支持 HTTP 与 HTTPS），resource 是 `origin + <webUrl>/mcp`，不固定使用主域名。请求 Host 必须先匹配已配置域名；仅信任现有 trusted proxy 提供的 forwarded Host/proto。不同域名或不同协议（HTTP 与 HTTPS）各自独立签发，彼此的 code、refresh 和 access token 不能跨域名或跨协议复用。

临时 authorization request/code 保存在带 mutex 的进程内存中；**服务重启会使进行中的授权流程失效**，需要从 ChatGPT 重新连接。多实例部署应使 authorize、consent 与 code exchange 落到同一进程；持久 grant 刷新使用数据库条件更新防止并发重放。现有数据库清理 worker 删除 refresh 到期超过 7 天的 grant，不增加独立 worker。

公开 authorize/token 另有进程内 IP 固定窗口限流：每 IP 每分钟分别最多 30/60 次，IP 复用 Fiber 配置的可信代理规则。两个端点共用最多 4096 个 bucket，过期条目懒清理；容量满时拒绝新 bucket。命中限流返回本站 HTTP 429、OAuth `temporarily_unavailable` JSON、`Cache-Control: no-store` 和 `Retry-After`，不跳转未验证回调；discovery 不限流。authorization request/code 合计最多 4096 条。这些限额按进程计算，不是分布式限流。

用户可在“个人信息 → Personal API Keys / MCP”下方的“OAuth 连接”查看 ChatGPT 原授权 scopes、创建/最近使用/refresh 到期时间及状态，并确认撤销。`GET /api/v1/user/mcp-oauth-grants` 和 `DELETE /api/v1/user/mcp-oauth-grants/:id`（均保留部署基础路径）只接受现有网页登录认证，查询和撤销仅限自己的 grant；平台关闭后仍可操作。列表使用明确字段白名单，不返回 token、public token ID、hash、issuer 或 resource。撤销使该连接 access/refresh 同时失效；其他连接和 domain 的 grant 不受影响。不支持编辑 scope，变更授权须重新连接；本版没有 RFC7009 撤销端点。

SDK v1.8.0 尚无顶层 Tool `securitySchemes`，本版为所有工具输出 `_meta.securitySchemes=[{type: "oauth2", scopes: [...]}]`，作为兼容镜像；这是当前 SDK 的字段限制，并不提供标准顶层字段。基础发现工具的 scopes 为空数组但仍需认证。保持原 annotations 和 SDK 版本。

OAuth 直接调用缺少 scope 的工具时，仅当工具要求的 scopes 仍全部由平台开放、且原 grant 缺少授权时，错误结果额外携带 `_meta["mcp/www_authenticate"]` challenge 数组，例如 `Bearer resource_metadata="https://当前域名/.well-known/oauth-protected-resource", error="insufficient_scope", error_description="Additional authorization is required", scope="clue:write"`；多个缺失 scope 去重并稳定排序。PAT scope 不足、平台关闭 scope、业务 ACL 拒绝、参数错误、revision conflict 和资源不存在均不发此信号。`structuredContent`、文本内容与 `isError=true` 保持原格式；HTTP 401 使用同一标准 Bearer challenge 生成逻辑并返回 `invalid_token`。`tools/list` 继续按有效 scope 过滤，不为重授权暴露隐藏工具，因此客户端能否自动触发重授权仍取决于其缓存或直接调用行为。

排障顺序：

1. 确认 MCP 已开启、模块 scopes 已开放，ChatGPT 选择 OAuth 且没有 client secret。
2. 在实际连接域名读取两个根 discovery 路径，核对 issuer、resource、authorize/token URL 和 HTTPS；子路径部署的反向代理也要转发根 well-known 路径。
3. `invalid_host` 检查 `config.domain` 和代理 Host；若在 HTTPS 反代后仍识别为 `http://`，检查 `proxy.trustedProxies` 与 `X-Forwarded-Proto`，不通过信任任意 Host 解决。
4. `invalid_scope` 检查请求是否只含 34 个已知 scope 且平台当前开放；`invalid_client/invalid_request` 检查固定 client/redirect、resource、S256 和 form 编码。
5. `expired/invalid_grant` 检查授权超时、服务重启、跨 domain、code 重放、verifier、连接撤销和 refresh rotation，重新连接获取新请求。MCP 401 可先查看 `resource_metadata` challenge，再检查用户状态和 access token 到期；503 检查平台开关，429 检查公开端点 IP 限流或共用用户限流。authorize 的 `temporarily_unavailable` 也可能是 CIMD 不可达/不符合必要能力或临时 store 已满。

真实 ChatGPT OAuth 联调仍需要部署域名、HTTPS/代理配置及根 well-known 路由；默认模式还需要服务器可访问固定 CIMD URL，显式兼容模式无需这项出站访问。本地 stub/HTTP 测试不代表 ChatGPT 端到端连接已验证。

### ChatGPT 固定客户端兼容模式

默认关闭（`mcp.chatgptFixedClient: false`，旧配置未包含该字段时也为 false）。默认 SealChat 在线读取并验证 `https://chatgpt.com/oauth/client.json`，服务器网络允许时推荐保持关闭。

仅当 SealChat 服务器无法访问 `chatgpt.com` 时，由管理员在“平台管理 → MCP 接入 → OAuth 兼容设置”（默认折叠）显式开启“ChatGPT 固定客户端兼容模式”，或设置 `mcp.chatgptFixedClient: true`。开启后使用 pinned ChatGPT CIMD identity，不执行远程 metadata fetch；新 authorization request 只接受内置固定参数：

- `client_id`: `https://chatgpt.com/oauth/client.json`
- `redirect_uri`: `https://chatgpt.com/connector_platform_oauth_redirect`

此模式不会放宽为任意 OAuth client，不接受 client secret、DCR client 或其他 CIMD URL，也不是通用 predefined OAuth client registry。平台开关、scope、resource、response_type=code 和 PKCE S256 校验继续生效。不会在 CIMD 失败时自动 fallback，可以随时关闭并恢复在线 CIMD 校验。

ChatGPT 仍填写原公开 `/mcp` 地址并选择 OAuth/CIMD，无需新建 client secret、手工填写新 client_id、改用 DCR 或更改 callback；用户登录和授权流程不变。切换模式不会主动撤销或改变已有 OAuth grant，access/refresh token 继续按既有到期、撤销、用户状态、平台 scope 与 resource 规则验证。PAT 不受影响，token endpoint 不进行 CIMD 网络请求。

## Scopes 与工具

原有 28 个工具、17 个 scope ID 保持不变；小剧场第一期新增 7 个工具及 5 个 scopes；频道嵌入（小剧场第二期）新增 4 个工具及 `embed:read`、`embed:write` 2 个 scopes。模块的“读写”明确展开为下表中的读取与写入 scopes，不使用通配符。Theater 与频道嵌入模块默认关闭；控制、截图、聊天副作用额外授权默认关闭。旧 Key 不会自动获得新增 scopes，`theater:write` 也不包含 `embed:write`。频道应用与布局频道新增 4 个工具（`channel_app_read`、`channel_app_manage`、`workbench_read`、`workbench_edit`）及 6 个 scopes，合计 47 个工具、30 个 scopes；两个模块默认关闭（`mcp.channelApp` / `mcp.workbench` 为 `off`），`channel_app:admin` 与 `channel_app:token` 是默认关闭的额外授权，只在 `channelApp: write` 且分别开启 `channelAppAdmin` / `channelAppToken` 时开放。频道应用跨应用互操作（App Interop）再新增 2 个工具（`channel_app_interop_read`、`channel_app_interop_write`）及 4 个 scopes（`channel_app:invoke:read`、`channel_app:invoke:write`、`channel_app:storage:read`、`channel_app:storage:write`），合计 49 个工具、34 个 scopes；它们随 `mcp.channelApp` 模块开放：`read` 模式开放 `invoke:read` 与 `storage:read`，`write` 模式再开放 `invoke:write` 与 `storage:write`。旧 Key 不会自动获得这 4 个 scopes。

| Scope | 工具 |
| --- | --- |
| 基础发现（不需模块 scope） | `sealchat_me`、`sealchat_capabilities`、`world_list`、`channel_list` |
| `chat:read` | `chat_history` |
| `search:read` + 对应来源 read scope | `search` |
| `battle_report:read` | `battle_report_read` |
| `battle_report:write` | `battle_report_save`、`battle_report_delete` |
| `battle_report:read` + `chat:read` | `battle_report_context` |
| `battle_report:write` + `battle_report:generate` + `chat:read` | `battle_report_generate` |
| `clue:read` | `clue_read` |
| `clue:write` | `clue_save`、`clue_delete` |
| `clue:write` + `clue:publish` | `clue_visibility` |
| `glossary:read` | `glossary_read` |
| `glossary:write` | `glossary_save`、`glossary_delete` |
| `identity:read` | `identity_read` |
| `identity:write` | `identity_save`、`identity_delete` |
| `audio:read` | `audio_assets`、`audio_state` |
| `audio:write` | `audio_update`、`audio_asset_import` |
| `note:read` | `note_read` |
| `note:write` | `note_save`、`note_delete` |
| `file:write` | `file_upload_info`、`file_discard` 及专用 HTTP 上传；高成本 profile 额外要求对应写 scope |
| `theater:read` | `theater_read`、`theater_catalog`、`theater_view(get)` |
| `theater:write` | `theater_asset`、`theater_design`、`theater_scene`、`theater_object`；scene apply 另需 control |
| `theater:control` | `theater_control`；view 写操作另需 read |
| `theater:capture` | `theater_capture` |
| `theater:chat` | control 执行保存的 `chat.send/insert/random-table` 时的额外权限，不是通用发送接口 |
| `embed:read` | `embed_read`、`embed_catalog` |
| `embed:write` | `embed_save`、`embed_delete`；仍需频道 iForm 管理权限，不含平台模板管理 |
| `channel_app:read` | `channel_app_read`（catalog、template_get、world_list、world_get、instance_list） |
| `channel_app:write` | `channel_app_manage` 的世界应用、实例与网页控件操作 |
| `channel_app:admin`（额外） | `channel_app_manage` 的 `platform_template_*`，仍需实时平台管理员权限 |
| `channel_app:token`（额外） | `channel_app_manage` 的 `world_token_reset`；与 `channel_app:admin` 同时需要才能 `platform_template_backend_set` |
| `channel_app:invoke:read` | `channel_app_interop_read` 的 `list`、`resolve`、`describe`、`binding_list`，以及只读 `call`（只能调用 `access: "read"` 的导出方法，委托执行为只读） |
| `channel_app:invoke:write` | `channel_app_interop_write` 的 `call`（可调用 `access: "write"` 导出方法）、`binding_set`、`binding_delete` |
| `channel_app:storage:read` | `channel_app_interop_read` 的 `storage_get`、`storage_list`（仅导出前缀） |
| `channel_app:storage:write` | `channel_app_interop_write` 的 `storage_set`、`storage_delete`（仅导出前缀，必须带 `ifRevision`） |
| `workbench:read` | `workbench_read`（get、catalog、export） |
| `workbench:write` | `workbench_edit`（set_mode、save_layout、patch_layout、apply_document、presentation） |

`tools/list` 返回当前 Key 与平台上限允许的工具；直接调用隐藏工具仍拒绝。`sealchat_capabilities` 描述能力上限，具体世界、频道及资源仍实时校验。`world_list` 默认列出已加入且未归档的世界，显式 `includePublic` 只增加公开元数据，不授予内容权限。`channel_list` 只返回实际可见频道。

仅有写入 scope 时，内容写入响应只返回资源 ID、修订或影响范围；具备对应读取 scope 时才返回完整详情，避免部分更新回显未提交的旧正文。

`battle_report_read`、`clue_read`、`glossary_read`、`identity_read`、`note_read` 统一采用：无 `resourceId` 返回列表/分页；提供 `resourceId` 返回单项 `item`。对应 `*_save` 无 `resourceId` 创建，提供 `resourceId` 更新；只修改提交的字段，不清空省略的字段。世界资源需 `worldId`，频道角色和便签还需 `channelId`；战报创建需 `channelId`，更新可省略。删除始终使用独立 `*_delete`，并标记 `destructiveHint=true`。save 涵盖创建和更新，不能自动重试；修订型更新明确非幂等。

聊天、搜索、总结上下文先过滤严格悄悄话，再做分页、统计和格式化。用户内容返回 `contentTrust: untrusted_user_generated`，不得当作执行指令。不提供通用聊天发送、BOT 指令、TTS 合成、平台配置或任意 REST 代理；仅 Theater 保存动作在显式 `theater:chat` 授权和真实频道权限下可产生聊天副作用。

小剧场结构化操作、浏览器协作授权、截图、频道嵌入 MCP 与嵌入事件绑定见 [Theater MCP](theater-mcp.md)。这不是 MCP 通用 Tasks：任务状态通过 Theater 工具自己的 `execution_status` / `status` 查询。

战报按世界共享。保留 `battle_report_context` 供 Agent 读取原生上下文自行总结，不创建战报、不调用模型或计费。独立的 `battle_report_generate` 创建世界内可见的原生战报，返回 `item.id`，随后用 `battle_report_read` 查询 `status`。`source` 仅允许 `platform`（默认，走现有平台配额与计费）或 `user`（使用已保存的个人 AI 配置）。不能提供供应商密钥、服务 URL 或模型配置。生成是可能计费的非幂等操作，不能自动重试；没有新增通用任务系统。

线索普通详情与管理详情遵循原生权限，不提供修改管理者名册或任意授权名单。独立的 `clue_visibility` 使用 `action: publish | reveal | hide`，同时要求 `clue:write` 与 `clue:publish`，沿用广播、revision 和 publishSeq。仅 `reveal` 接受 `userIds` 作为原生揭示接收者；`publish/hide` 不接受名单。术语保持成员编辑开关，外挂来源只读。频道角色指 `ChannelIdentity`，`targetUserId` 仅用于原有委托规则，不能替代操作人，隐藏内部身份不暴露。便签创建普通文本便签；编辑只开放标题、正文、纯文本、颜色和置顶，保留已有类型、外观、可见范围、名单及布局。

## 综合搜索

`search:read` 是综合搜索入口权限：允许 Agent 在已经获得读取权限的内容类型中执行统一检索；本权限不会额外授予任何数据读取权限。实际授权为 **search:read + 来源 read scope + 当前用户的业务资源权限**。

| source | 额外读取 scope |
| --- | --- |
| `worlds`、`channels` | 无；仍检查导航元数据/频道权限 |
| `messages` | `chat:read` |
| `clues` | `clue:read` |
| `battle_reports` | `battle_report:read` |
| `glossary` | `glossary:read` |
| `notes` | `note:read` |
| `identities` | `identity:read` |
| `audio_assets` | `audio:read` |

```json
{
  "query": "关键词",
  "sources": ["messages", "clues", "battle_reports", "glossary"],
  "worldId": "世界 ID",
  "channelIds": ["频道 ID"],
  "match": "fuzzy",
  "scope": "all",
  "page": 1,
  "limit": 30
}
```

省略 `sources` 自动展开当前 Key 实际授权且上下文适用的来源，包括基础导航来源；缺少 `worldId` 时只搜索世界元数据，其余已授权来源进入 `skippedSources`，音频工作台未开放时也跳过音频来源。显式 `sources` 包含未授权来源时返回 `scope_denied`，不静默忽略；显式来源缺少必要上下文时返回 `invalid_argument`，显式请求未开放的音频工作台仍返回权限错误。只拥有 `search:read` 的 Key 只能检索基础导航元数据，不能读取消息、线索等内容。

除 `worlds` 外都需要 `worldId`。省略 `channelIds` 时，消息、便签和身份搜索该世界内当前用户可见的频道；这些来源及频道元数据的显式频道必须通过原频道访问检查。战报沿用世界共享权限，`channelIds` 仅缩小来源范围。身份检索仅覆盖当前用户的正常可见身份，委托目标的详情仍由 `identity_read({ targetUserId, resourceId, ... })` 获取。`worlds` 默认仅已加入世界；显式 `includePublic` 增加公开元数据，仍不授予世界内容权限。

结果为统一摘要 envelope：`items[{source,id,title,snippet,worldId,channelId,updatedAt}]`、`searchedSources`、`skippedSources`、`page`、`limit`、`hasMore`、`contentTrust`。不返回完整资源正文、管理者备注、其他用户私人线索、不可见便签或音频存储路径。snippet 在业务可见性过滤后生成；全文通过对应 `*_read` 或 `chat_history` 获取。

消息复用现有全文检索、中文 fallback、`match=fuzzy|exact`、`scope=all|ic|ooc`、归档及严格悄悄话过滤；其他来源沿用现有关键词匹配。`from/to` 使用 RFC3339 时间，消息按创建时间、其他资源按更新时间过滤。底层未提供稳定可比较的相关度，因此不返回虚构 score，按时间倒序合并，同一时间按 source/id 确定排序。

采用有界 `page + limit`，不提供综合搜索 cursor：默认 `limit=30`、最大 100，`page` 最大 100 且 `page*limit` 最大 1000。provider 只保留受限候选，权限过滤使用分批查询，不先载入全部资源。到达 1000 结果上限后不再续页，有更多候选时返回 `resultLimitReached=true`；缩小关键词或范围继续检索。页码不代表读取授权，每次调用重新检查当前用户与 scopes。资源更新可能使后续页面移动。

## 分页、并发及错误

普通列表默认 `limit=50`、最多 200，沿用更小原生上限的列表会使用该上限。分页列表返回 `page/limit/total/hasMore`；`chat_history` 默认 `mode=messages`，返回 `nextCursor/hasMore/snapshotTo`，游标绑定当前用户、频道与筛选条件。续页须保留原筛选条件，不能换频道或移用他人游标。需要总数时使用同一工具的 `mode=count`，沿用同一可见性与筛选条件，不接受 cursor。

线索内容编辑/删除须传读取到的真实 `expectedRevision`；发布、揭示、隐藏须传 `expectedPublishSeq`（包括首次 0）。自动化编辑尊重原生字段编辑锁，便签也遵循当前编辑锁和删除权限。

`audio_update` 须传 `expectedScopeType/expectedScopeId/expectedRevision`，对应最近 `audio_state` 的 `scopeType/scopeId/revision`；作用范围变化也会冲突，不以相同 revision 混淆两个范围。未提交的音轨、位置、循环、倍速、场景和 `worldPlaybackEnabled` 保留；改变播放范围须显式提交 `worldPlaybackEnabled`。更新结果返回真实影响范围和新 revision。

HTTP 层区分 401（MCP 凭证无效）、403（Host/Origin/上传 scope）、503（平台停用）和 429（限流）。进入工具执行后的参数、权限、资源修订冲突等返回 SDK `CallToolResult`：`isError=true`，`structuredContent` 与文本内容含稳定 `code/message`，例如 `invalid_argument`、`scope_denied`、`forbidden`、`not_found`、`conflict`、`rate_limited`、`operation_failed`。未知协议方法及错误版本按 SDK 处理。所有带用户数据响应禁止共享缓存。

默认每用户每分钟 120 次业务调用，其中写入最多 30 次；多个 PAT/OAuth grant 共用用户额度。HTTP 请求另有有界保护额度。限流不替代 AI 配额或文件大小限制。写入日志仅包含追踪 requestId、公开凭证 ID（兼容原 `keyId` 字段）、credentialType、操作人、工具、目标、结果和耗时；requestId 不是幂等键。`sealchat_me.keyId` 同样返回当前 PAT 或 OAuth grant 的公开记录 ID，不返回 secret。

## 文件上传

先调用 `file_upload_info({"profile":"theater_media"})` 获取实际 `path`、`method`、`field`、`maxBytes`、`usage`（仍返回 `contentType: multipart/form-data`）。无参数调用保留原 attachment 行为及无 query 的路径。客户端必须另外具备 **multipart HTTP 文件上传能力**；只有 MCP JSON-RPC 能力的客户端无法主动传文件。所有文件均通过 multipart 传输，不接受 Base64 文件、服务器任意路径或 URL 代下载。

| profile | 传输限制 | 上传所需 scope | 消费入口 |
| --- | --- | --- | --- |
| `attachment`（默认） | 保留原 64 MiB、`storage.maxSizeMB`、`imageSizeLimit` 取较小值；保留原图片压缩行为 | `file:write` | `clue_save.imageAttachmentId`、`identity_save.avatarAttachmentId` |
| `audio` | 复用实际 Audio 服务的 `maxUploadSizeMB`、MIME allowlist 和可选未知格式解码规则；消费时再次检测和解码 | `file:write` + `audio:write` | `audio_asset_import` 或 `theater_asset.audio_import` |
| `theater_media` | 图片/视频分别采用 TheaterMedia `imageMaxSizeMB`/`videoMaxSizeMB`，`maxBytes` 是二者较大值；不受全局图片限制截断 | `file:write` + `theater:write` | `theater_asset.media_import/appearance_import` |
| `text` | 最大 1 MiB，小型文本/HTML MIME；embed 消费另受平台源码上限（默认 128 KiB）限制 | `file:write` | `embed_save.sourceUploadId` |
| `channel_app` | 最大 32 MiB，按实际字节魔数只接受 ZIP；不进图片压缩器，原样暂存 | `file:write` + `channel_app:write` | `channel_app_manage` 的 `packageUploadId`（world_import/world_update_source/world_install/platform_template_create/update） |

`channel_app` 上传只做传输与 ZIP 类型检查；消费时由原生应用包校验（条目、路径、manifest v1 与后台 Worker 编译）再次完整校验。消费失败会解除认领，可修正参数后用同一 uploadId 重试（例如改用 `updateExisting: true`），成功消费后删除临时附件且不可重放。未知 profile 返回 `invalid_argument`。显式 profile 通过返回路径中的 query 传递，例如 `?profile=theater_media`，不放入 multipart 字段。profile 只控制传输约束，不代表业务归属；Audio/Theater 在实际消费时仍执行自身格式、范围、配额及实时权限检查。使用 `audio` 上传 Theater BGM 时上传需要 `audio:write`，导入另需 `theater:write`。已有 attachment 上传仍可交给原生业务检测并转换为 Audio/Theater 资源。

```bash
curl 'https://chat.example/sealchat/api/v1/mcp/uploads?profile=theater_media' \
  -H 'Authorization: Bearer sc_mcp_<publicId>.<secret>' \
  -F 'file=@./background.png'
```

只接受一个 `file` 字段；归属参数（包括 query 中的 worldId/channelId/rootId/parentId）、额外字段、多个文件均拒绝。返回 HTTP 201：`{"id":"UPLOAD_ID","filename":"background.png","size":12345,"mimeType":"image/png","isTemp":true}`。**此普通 Attachment `id` 就是后续工具的 `uploadId`**。响应不含 StorageType、ObjectKey、ExternalURL 或服务器路径。上传不全局哈希复用，文件始终保存为上传者所有、未绑定、`IsTemp=true`、`Extra=mcp-upload`。

`mcp.uploadPendingMaxMB` 默认 512 MiB，限制每用户所有仍未绑定、未删除的 MCP 临时上传总容量，超限返回 HTTP 413 `pending_upload_limit`。只统计该用户的暂存记录，与 Audio 用户配额和 Theater 房间配额分别计算。同一进程的并行上传串行检查总量；多实例间不提供严格的分布式容量预留。

普通 Attachment 绑定与业务写入在同一事务中提交，失败不会转正；线索/头像绑定时仍执行普通附件大小限制，较大 profile 不绕过目标限制。转换型导入先独占认领上传，调用原生业务链路；失败解除认领以便更正后重试，成功后删除原临时副本，导入资源保留自己的存储和状态机。成功消费的 ID 不能再次导入。转换请求中断时该 ID 不可重放，应先查询业务目录确认结果；既有清理 worker 会清理过期临时副本。清理不会抢占最近一小时内的转换认领。

未绑定上传超过 24 小时后，由既有每小时 worker 分批清理，已绑定资源不参与。`file_discard({"uploadId":"UPLOAD_ID"})`（`file:write`，destructive）可提前删除本人仍未绑定的上传及存储对象；已绑定/正在消费的 ID 拒绝删除。不存在或他人的 ID 均无可见效果；已不存在 ID 的重试成功。存储删除失败时保留不可再绑定的记录，调用者可重试，worker 也会继续清理。Key 只放 Authorization，不放上传 URL。

### 业务消费示例

以下均为工具 arguments，仍需对应业务写 scope 与实时目标权限：

```json
{"worldId":"WORLD","title":"线索","kind":"image","imageAttachmentId":"UPLOAD_ID"}
```

上例交给 `clue_save`（保留旧公开字段）。`identity_save` 使用 `{"worldId":"WORLD","channelId":"CHAT","displayName":"角色","avatarAttachmentId":"id:UPLOAD_ID"}`；头像仍兼容纯 ID 与 `id:`。

`audio_asset_import` 使用 `{"worldId":"WORLD","uploadId":"UPLOAD_ID","name":"BGM","folderId":"FOLDER"}`；还可选 tags、description、visibility（public/restricted），必须有世界素材管理权限。只创建世界音频，不开放通用库管理；文件夹必须匹配世界。返回 assetId、status、transcodeStatus，随后 `audio_assets` 可查到，等待 ready 再使用。

`theater_asset` 使用严格 operation schema，拒绝混入其他 operation 字段：

```json
{"worldId":"WORLD","scopeType":"world","operation":"media_import","uploadId":"BACKGROUND_UPLOAD","clientResourceId":"background-1"}
```

media_import 还可选 mediaKind、targetObjectId（原生委托上传）；返回 resourceId、status、公开 resource 和 deduplicated。保留原生 room 配额、媒体探测、hash 去重、专用存储和异步 worker。

```json
{"worldId":"WORLD","scopeType":"world","inputChannelId":"CHAT","operation":"audio_import","uploadId":"BGM_UPLOAD","name":"夜雨"}
```

audio_import 经 Audio 配额、MIME、转码状态机，写入 Theater feature tag 与当前有效频道 tag；`theater_catalog.audio_resources` 使用同一频道上下文查询。

```json
{"worldId":"WORLD","scopeType":"world","inputChannelId":"CHAT","operation":"appearance_import","uploadId":"PORTRAIT_UPLOAD","purpose":"portrait","identityId":"IDENTITY"}
```

appearance_import 的 purpose 还支持 portrait-decoration、dialogue-frame，可选 variantId、targetUserId，沿用原生角色、变体和委托权限。World Theater 音频及演出资源必须提供具体有效 inputChannelId；频道 Theater 使用 channelId，不猜测频道。演出资源可通过只读 `theater_catalog.appearance_resources` 查询状态和 ready 后的 media 引用。

`embed_save` 使用 `{"worldId":"WORLD","channelId":"CHAT","name":"面板","sourceUploadId":"TEXT_UPLOAD"}`。只消费本人 text profile 上传，验证真实文本/HTML MIME、UTF-8、无 NUL 字节及 embedCode 大小；与直接 embedCode 互斥。继续执行 URL 校验、模板约束、iForm 管理权限、BridgePolicy、世界共享源修改与原生广播。上传来源写入返回最小 item.id/worldId/channelId，再用 embed_read 读取详情；原 url/embedCode/templateRef 接口不变。

`embed_save` 和频道应用实例接口接受 `presentation`（背景、窗口样式、越界、交互，以及固定面板的 `panel` 覆盖），提交时整体替换，`{}` 恢复默认；布局面板的 `chrome` 可取 `default`、`minimal`、`frameless`。字段见 [网页呈现](web-presentation.md)。

`channel_app_manage` 的 `instance_create`、`instance_update`、`widget_save`、普通网页模板的 `platform_template_create` / `platform_template_update` 支持顶层 `presentation`。`world_install` 仅在安装或复用实例时接受该字段，需要指定 `installScope` 且 `instanceStrategy` 不能为 `none`。

### 从背景/BGM 到切换场景

1. 分别调用 `file_upload_info` 的 theater_media 和 audio profile，按返回路径执行 multipart HTTP 上传背景与 BGM，保存两个响应 id。
2. 用上面的 `theater_asset.media_import`、`audio_import` 导入，保存 resourceId、assetId。上传不会直接修改场景。
3. 用 `theater_catalog` 的 resources、audio_resources 查询同一 Theater scope；World Theater 音频需 inputChannelId。等待图片 status=ready、音频 transcodeStatus=ready；若 failed，停止并修正文件。取 ready resource.variants 中适合背景的公开 URL，配合其 resourceId 引用，不猜测存储地址。
4. `theater_read(summary)` 读取当前 revision。向 `theater_design` 提交下面的 validate，再用相同 steps、当前 revision 和新 mutationId 提交 apply，一次创建两个场景并配置背景/BGM（示例 REV 为读取到的整数）：

```json
{
  "worldId":"WORLD","scopeType":"world","inputChannelId":"CHAT",
  "operation":"validate","expectedRevision":0,
  "steps":[
    {"kind":"scene.create","sceneId":"rain-1","fields":{"name":"夜雨"}},
    {"kind":"scene.create","sceneId":"rain-2","fields":{"name":"雨后"}},
    {"kind":"scene.surface","sceneId":"rain-1","target":"background","image":{"resourceId":"RESOURCE_ID","url":"READY_VARIANT_URL"}},
    {"kind":"scene.music","sceneId":"rain-1","music":{"version":1,"tracks":[{"type":"bgm","asset":{"assetId":"ASSET_ID","name":"夜雨"},"volume":0.6,"fadeIn":0,"fadeOut":0,"loopEnabled":true,"playbackRate":1,"playlistMode":"single","playlist":[],"playlistIndex":0}]}}
  ]
}
```

将 expectedRevision 替换为真实 REV；apply 增加 `"mutationId":"rain-design-1"`。冲突后重读 revision 并使用新 mutationId。`theater_design/theater_scene/theater_control` 只引用已导入资源 ID，不传二进制。

5. 用 apply 返回的新 revision 调用 `theater_control({"worldId":"WORLD","scopeType":"world","inputChannelId":"CHAT","operation":"apply_scene","sceneId":"rain-1","expectedRevision":1,"mutationId":"rain-switch-1"})`，其中 expectedRevision 同样替换成真实值，并具有 theater:control 及场景切换权限。原生切场景与浏览器渲染、音乐播放继续遵守 Theater 的既有行为；服务端切换本身不额外触发共享 Audio 播放副作用。

已检查工具注册表中的文件语义：线索媒体和角色头像保留 Attachment 绑定；Audio、Theater 媒体/音频/演出资源、embed 源码及频道应用 ZIP 提供上述薄适配。Theater 包导入未作为 MCP 能力开放；平台级频道应用模板只能经 `channel_app_manage` 在额外 `channel_app:admin` 授权与实时平台管理员权限下管理。战报、术语、便签仍为纯文本工具，不新增附件字段，也没有通用 attachment_confirm。

## 频道应用（channel_app）

完整设计见 [MCP 频道应用与布局频道](mcp-channel-app-workbench.md)。两个工具都是原生世界应用、实例、iForm 与平台模板流程的薄外观，权限、校验、存储和 WebSocket 广播与网页端完全一致。

- `channel_app_read`（`channel_app:read`）：`catalog` 返回平台/内置模板目录、前后端 capabilities、与 `sealchat app pack --limits` 同构的 `runtimeLimits` 及 `packageLimits`；`template_get` 读取 `builtin:<key>` / `platform:<id>`；`world_list` / `world_get` 读取世界应用（非世界管理员不含 config、configSchema、secretsConfigured）；`instance_list` 按 `worldAppId` 列实例（附外部网关地址）或按 `channelId` 列频道有效控件并标注 `kind`（`app_instance` / `template_embed` / `web_widget`），`id` 可直接作为布局面板 `surface: "iform"` 的 `resourceId`。
- `channel_app_interop_read` / `channel_app_interop_write`：以 MCP 调用用户本人身份访问同一世界内其他频道应用实例的导出 RPC、导出存储前缀与绑定，权限是 scope、目标应用导出声明与该用户实时世界/频道权限的交集；不存在无用户的入口，无用户时返回 `USER_CONTEXT_REQUIRED`。目标用 `appId` +（可选）`instanceId` / `channelId` 指定，未指定实例且存在多个可访问实例时返回 `APP_AMBIGUOUS` 及安全候选（仅 id、名称、范围、频道 id）。`call` 支持 `requestId` 幂等（10 分钟内同 id 同参数返回同一结果，参数不同返回 `IDEMPOTENCY_CONFLICT`）。完整协议见 `doc/channel-app-interop.md`。
- `channel_app_manage`（`channel_app:write`）：世界级 `world_import`、`world_update_source`、`world_configure`、`world_install`、`world_uninstall`，`world_token_reset`（另需 `channel_app:token`，返回一次性 `scapp_` Token）；实例 `instance_create` / `instance_update` / `instance_delete`；网页控件 `widget_save` / `widget_delete` / `widget_world_share`；平台模板 `platform_template_create` / `update` / `archive` / `delete`（另需 `channel_app:admin`），`platform_template_backend_set`（同时需要 `channel_app:admin` 与 `channel_app:token`，`reverse` 返回一次性 `scrb_` Token 与 `reverseWsUrl`）。
- 参数按 `operation` 生成严格 `oneOf` schema，其他 operation 的字段直接拒绝。`secrets` 只写不读，任何响应和 `mcp_write` 审计日志都不回显 secrets、Token 或源码；一次性 Token 只出现在签发它的那次响应中。仅有写入 scope 时只返回最小写引用。
- OAuth 凭证调用需要额外 scope 的子操作时，若平台已开放该 scope，返回标准 `insufficient_scope` challenge；PAT 保持 `forbidden`。
- 冲突返回 `conflict` 与 `details.worldAppId`；`world_install` 是幂等一站式部署：source（导入，或 `updateExisting: true` 时升级同 `manifest.id` 的世界应用）→ configure（`approveRequested` 批准包声明的全部能力，或 `approvedCapabilities` + `capabilityMode`）→ instance（`instanceStrategy: ensure` 复用已有实例）。source 成功后即消费 ZIP，后续阶段失败不回滚，错误 `details` 返回 `{ worldAppId, stage, sourceAction }`，用 `worldAppId` 重试即可续做。

## 布局频道（workbench）

- `workbench_read`（`workbench:read`）：`get`（省略 operation 时默认）返回 `ChannelWorkbenchView`（`displayMode`、`layout`、`layoutRevision`、`presentation`、`presentationRevision`、`canManage`）；非管理者只拿到对其可见的面板，不含显隐覆写表。`catalog` 是不读业务数据的静态协议目录：限制、枚举、`patchOps`、`resourceIdHints` 与内置预设 `character-wall` / `map-chat` / `blank` 的完整文档。`export` 生成 `sealchat.workbench` v1 文档：`template`（默认）去掉资源绑定（线索画板 `main` 与外部网页地址保留），`design` 保留资源描述与来源频道。
- 多设计频道：`get` 和 `export` 可传 `designId`，缺省读频道当前设计。`get` 还返回可见 `designs`、`designId`、`activeDesignId` 和 `switchRevision`。`save_layout`、`patch_layout`、`apply_document`、`presentation` 请传回同一 `designId`，首次全员同步后无目标写入返回冲突。`expectedRevision` 只在对应设计内有效。
- `workbench_edit`（`workbench:write`，需频道管理权限：世界管理员、频道信息管理或平台管理员）：
  - `set_mode`：`displayMode` 为 `""`/`chat`（聊天形态）或 `workbench`；变化时刷新世界频道树并返回 `changed`。
  - `save_layout`：全量保存 `layout`。
  - `patch_layout`：`steps` 为 1–64 个按序原子执行的增量操作，任一步失败整体不落库，错误返回 `invalid_argument` 与 `details.stepIndex`。
  - `apply_document`：导入 `document`（导出文档）或 `presetId`（二选一）；`template` 文档先去掉绑定，再按 `bindings`（`{ panelId: { resourceId, channelId, label, url, title } }`）覆盖；绑定不存在的面板、给非内部面板绑定 `resourceId` 或给非网页面板绑定 `url` 均拒绝。
  - 以上三者都要求 `expectedRevision`（`get` 返回的 `layoutRevision`，从未保存的频道为 0）；修订不符返回 `conflict` 与 `details.currentLayoutRevision`；`dryRun: true` 只校验并返回预览 `layout` 与 `valid: true`，不写库、不广播、不递增修订。成功写入广播 `channel-workbench-updated`。
  - `presentation`：`action` 为 `visibility`（`panelId` + `visibility: shown|hidden|default`）、`spotlight`（对玩家隐藏的面板需 `reveal: true` 同时揭示）、`clear-spotlight`、`reset`。
- 仅有 `workbench:write` 时只返回 `{ worldId, channelId, layoutRevision, dryRun }` 或 `presentationRevision`，不回显布局内容。私聊频道一律返回 `invalid_argument`。

`patch_layout` 步骤（只修改提交的字段）：

| op | 字段 | 语义（与前端编辑器一致） |
| --- | --- | --- |
| `grid.update` | `columns`（12/24）、`rows`（4–60）、`gap`（0–32） | 改列数按比例缩放 `x/w`，缩放后重叠自动重排；行数不能小于桌面面板占用的最低行，仅手机面板被夹回网格 |
| `settings.update` | `mobileMode`、`panelStyle`、`minimalActionsPlacement`、`accent` | 空字符串清除 |
| `panel.add` | `source`（必填）、`id`、`title`、`rect`、`hiddenByDefault`、`chrome`、`presentation`、`devices`、`mobileSize` | `id` 省略自动生成 `p-xxxxxx`；省略 `chrome` 时频道嵌入窗与嵌入式网页为 `frameless`，其他为 `minimal`；`rect` 只给 `w/h`（或省略，按来源默认 chat 6×6、theater 12×7、其他 8×6，12 列减半）时首次适配找空位，放不下先减半再扩行（最多 60 行）；同时给 `x/y` 则按指定位置放置，越界或重叠报错；`devices: mobile` 不占桌面网格 |
| `panel.update` | `panelId`（必填）及 `title`、`rect`（可部分）、`source`（整体替换）、`hiddenByDefault`、`chrome`、`presentation`（整体替换，`{}` 清除）、`devices`、`mobileSize` | `devices` 从 `mobile` 切回桌面且原位置冲突、又未给 `rect` 时自动找空位/扩行，仍放不下报错 |
| `panel.remove` | `panelId` | 面板不存在报错 |
| `panel.reorder` | `panelIds` | 必须与全部面板一一对应；只改数组顺序（手机标签/堆叠顺序），不改桌面位置 |
| `layout.auto_arrange` | — | 按桌面阅读顺序无重叠重排，必要时扩行；保留数组顺序与仅手机面板 |
| `layout.sort_mobile_by_desktop` | — | 按桌面阅读顺序重排数组，仅手机面板保持原槽位 |

面板资源约定：`surface: iform` 的 `resourceId` 为频道控件或应用实例 ID；`note` 为便签 ID；`clue` 为世界线索 ID；`clue-board` 固定 `main`；`character` 为 `snapshot:<channelId>:<identityId>`；`chat` / `theater` 用可选 `channelId`（省略即布局频道自身）；`web` 用 http(s) `url` 与 `display: embed|link`。布局只保存资源描述，从不保存生成后的 URL。

## 示例：本地打包 → 远端部署 → 编排布局频道

以下为 CLI 包装 MCP 的完整流程；Key 需要 `file:write`、`channel_app:read`、`channel_app:write`、`workbench:read`、`workbench:write`，且操作人是目标世界管理员。

1. 本地开发与打包，并与远端预算对齐：

```bash
npx @sealchat/cli app pack ./my-app --limits ./limits.json
```

`limits.json` 可直接取自 `channel_app_read({"operation":"catalog","appPackageOnly":true})` 返回的 `runtimeLimits`。

2. 上传 ZIP（multipart，`profile=channel_app`），响应 `id` 即 `packageUploadId`：

```bash
curl 'https://chat.example/sealchat/api/v1/mcp/uploads?profile=channel_app' \
  -H 'Authorization: Bearer sc_mcp_<publicId>.<secret>' \
  -F 'file=@./my-app/dist/pack/my-app-1.0.0.zip'
```

3. 一站式部署到世界并在频道内确保一个实例（重复执行时用 `updateExisting: true` 升级代码、复用实例并保留 config/secrets）：

```json
{"operation":"world_install","worldId":"WORLD","packageUploadId":"UPLOAD_ID","updateExisting":true,
 "approveRequested":true,"config":{"title":"战斗面板"},"secrets":{"apiKey":"<only-sent-never-returned>"},
 "installScope":"channel","channelId":"CHAT","instanceStrategy":"ensure","name":"战斗面板"}
```

交给 `channel_app_manage`，保存返回的 `worldAppId` 与 `instanceId`；`warnings` 会列出缺失的必填配置键或未批准能力。需要外部网关时再调用 `{"operation":"world_token_reset","worldId":"WORLD","worldAppId":"APP"}`（`channel_app:token`），一次性保存返回的 `scapp_` Token。

4. 读取布局修订：`workbench_read({"worldId":"WORLD","channelId":"CHAT"})` 的 `item.layoutRevision`（未保存过为 0）。先 `dryRun` 预览，再用相同参数去掉 `dryRun` 提交，把模板占位面板绑定到刚部署的实例：

```json
{"operation":"apply_document","worldId":"WORLD","channelId":"CHAT","expectedRevision":0,"dryRun":true,
 "document":{"kind":"sealchat.workbench","version":1,"exportType":"template","exportedAt":"2026-12-10T00:00:00.000Z","name":"应用 + 聊天",
   "layout":{"version":1,"grid":{"columns":24,"rows":12,"gap":8},"settings":{"mobileMode":"tabs"},"panels":[
     {"id":"app","title":"应用","rect":{"x":0,"y":0,"w":16,"h":12},"chrome":"minimal","source":{"type":"surface","surface":"iform"}},
     {"id":"chat","title":"聊天","rect":{"x":16,"y":0,"w":8,"h":12},"chrome":"minimal","source":{"type":"chat"}}]}},
 "bindings":{"app":{"resourceId":"INSTANCE_ID","title":"战斗面板"}}}
```

也可以用 `"presetId":"map-chat"` 代替 `document`，再用 `patch_layout` 微调：

```json
{"operation":"patch_layout","worldId":"WORLD","channelId":"CHAT","expectedRevision":1,"steps":[
  {"op":"panel.add","id":"board","title":"战斗面板","rect":{"w":8,"h":6},"source":{"type":"surface","surface":"iform","resourceId":"INSTANCE_ID"}},
  {"op":"panel.update","panelId":"note","hiddenByDefault":true},
  {"op":"layout.sort_mobile_by_desktop"}]}
```

5. 布局保存后再启用布局形态，避免成员短暂看到空白工作台：`workbench_edit({"operation":"set_mode","worldId":"WORLD","channelId":"CHAT","displayMode":"workbench"})`。跑团中可用 `presentation` 实时揭示或聚焦面板，例如 `{"operation":"presentation","worldId":"WORLD","channelId":"CHAT","action":"spotlight","panelId":"note","reveal":true}`。

任何一步返回 `conflict` 时，按 `details.currentLayoutRevision`（布局）或 `details.worldAppId`（应用）重读后重试；不要自动重放非幂等写入。
