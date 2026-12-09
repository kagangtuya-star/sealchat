# Channel App / 频道应用运行框架工程设计

版本：设计稿 v1。调查日期：2026-12-08。源码基线：`stable-dev`，`2ec25ced88155237db825ef4c8593133b6c99446`。

本文是基于当前工作区真实源码的增量设计，不代表功能已经实现。文中标为“现有”的类型、方法和路径来自本轮读取；标为“新增”“拟定”的名称是开发合同。行号均对应上述基线，实施前应重新定位函数，不按行号机械修改。

本轮只调查和编写本文，没有升级 Go、安装 Goja、修改业务代码、运行数据库迁移或执行功能测试。调查开始时已有未跟踪文件 `doc/theater-replay.md`，不属于本任务。不能将该文件或后续其他工作区改动混入实现提交。

已读取根目录以及 `api/`、`service/`、`model/`、`service/storage/`、`ui/`、`ui/src/views/chat/`、`ui/src/views/theater/`、`ui/src/views/theater/stage/` 的适用 `AGENTS.md`。本设计遵循 API/业务/持久化职责划分、现有权限和协议兼容、SQLite/MySQL/PostgreSQL 兼容及最小变更要求。新增前端测试可能受到忽略规则约束，实施时不得擅自 `git add -f`。

## 结论与决策摘要

现有系统已经提供可复用的窗口管理、模板引用、MessageChannel SDK、能力检查、频道内 WebSocket 分发，以及带 revision、seq 和过期清理的扩展存储。需要新增的是资源包和世界级应用授权记录、服务端 JS 执行环境及其受控入口，而不是再建一个聊天系统。

推荐保留 `ChannelIFormModel.ID` 作为实际安装实例标识，增量扩展其世界/频道所有权；增加两类持久记录：不可变 `EmbedPackageModel` 和 `WorldChannelAppModel`。平台模板、世界配置、运行实例、代码版本及物理 VM 分别有明确身份，不使用一个 `appId` 同时承担所有角色。扩展存储继续使用现有两张表，新增显式世界所有权，不将世界伪装成频道。

前端继续经过现有 Embed Host；生产后端新增 Goja Actor，通过共享 Channel Extension 操作服务调用 storage/events。消息代发不重写现有约 800 行消息创建流程，而由 API 层提供一个进程内、强类型、绑定真实前台会话的动作适配器。外部 REST/WS 仅是同一执行器的另一个无用户身份入口。

资源层采用 SealChat 管理的入口文档、包内资源树和 Local/S3 Provider。入口 URL 由 SealChat 提供，不跳转到 CDN；不可信应用仍使用隔离 iframe，不能因为“同源入口”获得主站 DOM、登录令牌或任意 API 权限。CDN 直读能力不足时，使用平台管理的资源网关，不能承诺任意 S3 配置都天然满足浏览器 CORS。

## A. 当前实现调查

### A.1 嵌入的创建、读取和呈现

现有调用链是 `IFormDrawer.vue` 调用 `useIFormStore.createForm/updateForm`，经 `/api/v1/channels/:channelId/iforms` 到 `ChannelIFormCreate/Update`，保存 `ChannelIFormModel`，再通过有效表单解析和频道快照送回客户端。窗口、折叠、悬浮、弹出及广播逻辑都应继续使用 `ui/src/components/iform/` 和 `ui/src/stores/iform.ts`，不新增平行的“应用窗口系统”。

源码依据：`ui/src/stores/iform.ts:699–789`；`api/api_bind.go:932–940`；`api/channel_iform.go:78–160,505–621`；`model/iform.go:189–300`。

`IFormEmbedFrame.vue` 区分 URL 和 HTML。托管 HTML 当前通过 `srcdoc` 执行，并注入 Embed 引导；URL iframe 采用另一套 sandbox 配置。HTML 分支不带 `allow-same-origin`，而 URL 分支允许该标志。因此新托管包不能简单生成一个主站 URL，然后无条件复用旧 URL 分支，否则会改变现有 HTML 的隔离边界。源码依据：`ui/src/components/iform/IFormEmbedFrame.vue:1–262`。

当前“上传 HTML”只是读取文本填入 `embedCode`，不是静态站点上传。导入/导出是 `schemaVersion:1`、`type:"sealchat-channel-iforms"` 的 JSON，包含模板引用及覆盖项或独立 URL/HTML 配置，没有 ZIP、多文件资源、服务端脚本或包身份。源码依据：`IFormDrawer.vue:465–475,781–830`。

### A.2 平台模板和世界共享不是后端实例模型

`ChannelIFormTemplateModel` 保存平台模板；`ChannelIFormModel.TemplateRef` 接受 `builtin:<key>` 和 `platform:<id>`。`ResolveChannelIFormTemplate` 与 `ResolveChannelIForm` 在读取时使用最新模板，并应用实例覆盖项。因此自动跟随模板不是新概念，但当前平台模板保存后没有完整的运行实例停机、前端换代和缓存失效机制。源码依据：`model/iform.go:80–187`；`service/channel_iform_template.go:184–448`；`api/channel_iform_template.go:253–332`。

内置模板确实是多文件资源目录。服务端优先读取配置目录/随程序目录中的资源，缺失时回退 `builtin/embed.go` 的 `embed.FS`；入口由 manifest 的 `entry` 决定，资源路由是 `/api/v1/channel-embed-tools/builtin/:key/assets/*`。资源服务已有路径及 symlink 越界检查、MIME、`nosniff`，但缓存只有 300 秒，没有对象存储发布。源码依据：`service/channel_iform_template.go:92–181,206–253`；`api/channel_iform_template.go:416–468`；`builtin/embed.go:1–17`。

`WorldIFormBindingModel` 只有世界与既有 form 的绑定。`ListEffectiveChannelIForms` 将源频道中的表单投射到同世界其他频道，并标注共享/只读来源。它没有世界级 storage、独立世界配置或 backend。特别是 storage 的键仍是“请求频道 + form”，因此同一世界共享面板在不同频道访问时，现有业务数据不是自动共享的。不能把“世界共享显示”直接当成“世界级运行实例”。源码依据：`model/world_iform_binding.go:1–23`；`service/channel_iform.go:56–165,197–337`；`api/channel_iform_embed.go:131–174`。

现有迁移控件操作会克隆出新 ID，move 再删除旧表单，并不是保留身份的应用作用域迁移，也没有完整迁移其 storage。新应用的绑定、卸载和作用域管理不能直接复用该操作的语义。源码依据：`api/channel_iform.go:418–503`；`model/iform.go:317–342`。

### A.3 Embed SDK、Context 与两份客户端实现

iframe SDK 先发送带 nonce 的握手，Host 核验 frame source、来源和上下文，再创建 MessageChannel。后续请求携带 sessionId、requestId 和 contextVersion；Context 控制 capability、参数校验、过时上下文和清理。`channelExtensionClient.ts` 已通过 transport 适配让世界界面脚本调用同一个 Context，但这个 Context 仍依赖 Vue watch、Pinia store、chatEvent、角色卡及小剧场 provider，不适合原封不动搬进 Node 模拟服务器。

源码依据：`ui/src/bridge/channelEmbedProtocol.ts:1–84`；`channelEmbedHost.ts:1–57`；`channelExtensionClient.ts:1–32`；`channelExtensionContext.ts:163–623`。

可提取的是协议、DTO、客户端 transport 和请求/错误处理；不能把整个 UI Context 当作通用 Runtime。`channelEmbedSdk.ts` 和对外发布的 `api/embed/channel-embed-sdk.js` 目前分别维护 TS 客户端和 IIFE 客户端，已有回归测试同时运行两者。新 SDK 应形成单一源码并生成两种产物，同时保留旧 URL 和全局 `SealChatEmbed`。源码依据：`api/channel_embed_sdk.go:1–20`；`ui/scripts/channel-extension-context.test.cjs:75–109`。

### A.4 Channel Extension、storage 和事件

前端 `storage.set` 的完整链路是 SDK、MessagePort、`channelExtensionContext.handleRequest`、`chat.sendAPI('channel.extension.storage.set', ...)`、已鉴权聊天 WS、`apiChannelExtensionStorageSet`、`ResolveChannelExtensionScope`、`model.ChannelExtensionStorageSet`。`iform.storage.*` 等旧命令是兼容入口，不应删除。

当前 `ChannelExtensionScope` 只有 `iform` 与 `ui-customization`。iframe 使用 form ID；界面脚本使用 `uic_` 加哈希的物理命名空间，已有碰撞和授权测试。能力检查读取已保存的配置，而不是相信客户端声明。源码依据：`model/channel_extension.go:1–36`；`service/channel_extension.go:17–190`；`api/chat_websocket.go:1675–1715`。

持久化复用价值很高。namespace 按 `(channel_id, form_id)` 唯一，document 按 `(namespace_id, key)` 唯一；每次有效写入更新 namespace seq，单文档使用 revision 和可选 ifRevision。限制是 key 128、单值 64 KiB、namespace 2 MiB、256 文档。支持 TTL，并有启动及周期清理。源码依据：`model/channel_iform_embed.go:14–51,76–319,417–493`；`service/channel_iform_storage_gc.go:1–90`。

`channel-iform-embed` 的 storage 通知刻意只广播 key/revision/seq 等元数据，值由有权限的 Host 再拉取。自定义 events 则按订阅和当前权限筛选连接。前端已处理重复事件、seq 缺口、snapshot 重同步和重连后的重新订阅。这些行为应成为 Dev Runtime 的一致性合同，而不是模拟器中另写一种简化语义。自定义 events 不是持久事件日志，不能承诺离线重放或 exactly-once。源码依据：`api/channel_iform_embed.go:261–420`；`channelExtensionContext.ts:306–429`；`channelEmbedSdk.ts:135–185`；`ui/scripts/channel-extension-context.test.cjs:132–164`。

### A.5 用户身份和消息发送的真实边界

现有 iframe `messages.send` 最终调用 `chat.messageCreate`。它携带已选角色、变体、IC/OOC 和 `iform_embed:` 或 `channel_extension:` 格式的 client_id，再走普通 `message.create`。浏览器并没有替应用开一条拥有更高权限的聊天连接。源码依据：`channelExtensionContext.ts:565–575`；`ui/src/stores/chat.ts:5148–5214`。

服务端身份来自 `clientEnter` 后的真实 WS 用户和 ConnInfo。普通 API 的只读拒绝在 WS dispatch 外层；`apiWrap` 负责解析和响应，不是授权服务。`ResolveChannelExtensionScope` 还要求真实 actor、当前频道、读取权限、能力批准和相关发送权限。绕过 dispatch 直接调用业务 handler，必须补齐这层真实会话及只读检查，不能只看 handler 内部。源码依据：`api/chat_websocket.go:1420–1443,1530–1590`；`api/chat_api.go:1–206`；`api/chat_context.go:137–139`；`api/channel_iform_embed.go:131–143`。

最重要的结构性缺口是：正常消息创建仍主要在 `api/chat_api_message.go:2057–2841`，不是一个可直接从 service 调用的完整 CreateMessage。该流程包括扩展授权、频道发送权限、讨论区状态、角色和变体、幂等 client_id、骰子、悄悄话、引用、排序、附件处理、TTS、持久化、不同可见性广播、bot、通知和日志副作用。直接 `model.MessageCreate` 或 `db.Create` 会绕开其中大量行为。

因此本设计选择进程内强类型动作适配器，而不在本项目中顺手重构整个消息业务。V1 backend 只开放与现有 Embed `messages.send` 相当的字段，不开放任意普通 WS 命令代理。授权复用 `pm.CanWithChannelRole`、`CanReadChannelByUserId`、`ChannelDiscussionCheckSend`、`ChannelIdentityValidateMessageIdentity` 和 `ChannelIdentityVariantValidateForMessage`。源码依据另见 `pm/perm.go:135–210`、`service/channel.go:145–200`、`service/world.go:1046–1055`、`service/channel_identity.go:1127–1157`、`service/channel_identity_variant.go:891–911`。

### A.6 S3 与附件层可以复用，但不能直接把包当附件

`service/storage.Manager` 已统一 Local/S3、用途开关、上传回退、读流、公开 URL 和签名 URL。S3 已有 Endpoint、Bucket、Region、凭据、ForcePathStyle 和 PublicBaseURL。平台 UI 已提供附件、音频、TTS、小剧场、字体用途开关，新增一个“托管嵌入静态资源”用途即可，不应再造凭据表或第二套 minio client。源码依据：`service/storage/types.go:1–105`、`manager.go:84–460`、`s3.go:55–148`；`utils/config.go:189–228`；`ui/src/views/admin/admin-settings-storage-optimization.vue:86–116`。

存在四个实际限制。第一，当前 UploadInput 没有 Cache-Control，S3 上传只设置 ContentType。第二，上传可能回退本地，调用者必须使用实际返回的 backend，不能假定所有文件都已在远端。第三，`PublicURL` 是地址计算，不是匿名读取和 CORS 已就绪的证明。第四，本地上传会移动输入文件或删除重复输入，包导入不能把唯一的私有原始文件直接交给它。源码依据：`storage/manager.go` 的 `uploadWithFallback`；`storage/local.go:65–113`；`storage/s3.go:120–148`。

普通附件还绑定用户、频道、配额、引用和附件生命周期，URL 导入默认有图片场景的大小约束。应用 JS/CSS/GLB 不应全部伪装成聊天附件。应复用字节存储 Manager，单独保存包及其公共文件索引，不复用附件业务模型。现有附件下载/导出 URL 解析继续保持原行为。源码依据：`service/attachment_storage.go:390–444`；`api/attachment.go:259–385`。

`service/attachment_remote_import.go:165–181` 只做 HTTP(S)/host 格式校验，不是完整的 SSRF 安全网络客户端。不能因为已有 URL 下载函数，就把它直接作为 Goja 通用 fetch 的安全实现。应在新 Runtime 的网络适配器内完成目标、DNS、实际拨号和重定向检查，不借此扩大重构现有附件业务。

### A.7 构建与 Three.js

当前 `go.mod` 是 `go 1.25.0`；本地实际执行 `go version` 得到 `go1.25.3 windows/amd64`。Docker builder 是 `golang:1.25-bookworm`，生产 Docker 构建使用 CGO=0。两个二进制发布 workflow 从 go.mod 取版本，另有 Zig 0.11.0 的 Linux musl/Windows GNU CGO=1 构建，以及 Android arm64 CGO=0 检查。不能用“改 go.mod 就完全升级完成”代替多平台验证。具体见 O 节。

UI 已依赖 `three:^0.185.1`，npm 和 Yarn 锁文件都解析为 0.185.1；`@types/three` 当前仍为 0.180.0。`DiceArena.ts` 直接导入 Three，同时包含骰子渲染和 Rapier 业务，不是可向插件暴露的公共库入口。复用依赖和其 ESM 资源，不复用骰子场景实例、Pinia 或父窗口 THREE 对象。源码依据：`ui/package.json`、`ui/package-lock.json:3126–3140,8240–8274`、`ui/yarn.lock:4102–4105`、`ui/src/features/dice3d/engine/DiceArena.ts:1–110`。

## B. 产品语义与非目标

Channel App 的分发单元是 ZIP；前端可以使用现代多文件工程，后端可选。平台模板只是代码来源，世界管理员批准后，世界内所有频道继承同一应用配置、secret、能力批准和外部 token。频道管理员可以在已有世界授权下安排频道实例，但不能扩大能力或建立另一份密钥配置。

应用更新自动覆盖代码；保留实例 ID、世界配置、secret、token 和业务存储。更新不是重新安装。代码更新不会自动批准新增敏感能力。对新增能力的拒绝是既有授权的延续，不是引入手动版本升级制度。

“当前用户”只指真实前台会话发起本次调用所绑定的用户。消息事件的作者、安装者和世界管理员都不因其身份出现在数据中就获得执行授权。无人触发的任务及 External Gateway 默认没有可代发用户。

资源存储是平台部署策略，manifest 不出现 Bucket、CDN、Origin/CORS 配置。第三方业务服务地址可以作为应用配置或 network 申请目标，但不是静态资源部署配置。

第一版不做应用商店、签名发行体系、OAuth、多 token、频道配置覆盖、独立应用机器人、通用 Node 环境、任意数据库访问、跨服务器分布式 Actor、CRDT、持久任务队列、旧版本选择 UI、自动任意网站镜像，以及把多个逻辑应用的 JS 全局对象合并到一个 VM。普通 URL iframe 保持原有含义。

## C. 总体架构与职责

```mermaid
flowchart TD
  Template[平台模板或世界上传 ZIP] --> Package[不可变包与公共资源索引]
  Package --> Assets[Embed Asset Provider]
  Assets --> Local[Local]
  Assets --> S3[S3 / CDN]
  Package --> World[WorldChannelApp：配置、授权、secret、token]
  World --> Instance[ChannelIForm：世界或频道逻辑实例]
  Instance --> Frame[SealChat 入口文档与隔离 iframe]
  Frame --> Embed[现有 Embed Host / SDK / MessageChannel]
  Embed --> WS[已鉴权聊天 WebSocket]
  WS --> Operations[Channel Extension 操作服务]
  WS --> RPC[前台 RPC 会话适配器]
  RPC --> Runtime[Goja Runtime Manager]
  Gateway[External REST / WS Adapter] --> Runtime
  Runtime --> Host[受控 Host API]
  Host --> Operations
  Host --> Action[绑定真实用户的进程内动作接口]
  Action --> Message[现有消息创建完整流程]
  Operations --> DB[现有 Extension Storage]
  Operations --> Events[现有 WS 分发与应用订阅]
```

SDK 只定义合同和客户端，不负责鉴权真值。Embed Host 负责 iframe 通信与浏览器会话，服务器仍独立验证权限。Channel Extension 操作服务拥有 storage/events 的业务语义，不依赖 Fiber。Goja 核心只识别受控 Host 接口，不导入 API、GORM 或全局配置。

API 层负责真实连接、HTTP/WS、消息创建适配和外部凭证校验。Asset Provider 负责公共文件发布及读取，不拥有应用业务状态。Dev Runtime 按同一协议实现模拟服务端，不复制 SealChat 的完整业务数据库和聊天界面。

## D. 最小数据模型与身份

### D.1 身份必须分开

| 标识 | 含义与稳定性 |
| --- | --- |
| manifest `id` | 作者声明的应用名称键，例如 `example.plotboard`。不是授权凭据。 |
| `templateRef` | 平台来源身份，仍采用现有 `builtin:` / `platform:`；更新只有该来源的管理者可发布。 |
| `packageHash` | 完整规范化 manifest 与前后端文件内容的 SHA-256，代表一份不可变代码包。 |
| `publicHash` | 仅 frontend 公共文件树的内容哈希；不同 backend 版本可复用同一公共资源。 |
| `worldAppId` | 某世界批准的应用配置记录。唯一配置、secret、能力和 token 都归它。 |
| `instanceId` | 一次实际安装，复用 `ChannelIFormModel.ID`；多个窗口不等于多个安装。 |
| `generation` | 由当前包、授权修订和实例修订产生的运行代次，决定会话/VM 是否过期。 |
| `executionId` | 一次 RPC、事件、timer 或外部处理的执行标识，不能作为用户 ID。 |

世界内以 `(world_id, app_id)` 唯一保存 WorldChannelApp。首次安装后固定其来源；再次导入相同 manifest.id 不得仅凭名称覆盖另一来源。替换来源必须是世界管理员针对该 worldAppId 的显式更新操作。不同世界互不影响。平台模板更新只影响引用该 templateRef 的世界记录，不影响同名世界自上传包。

### D.2 新增两类记录，扩展现有安装模型

新增 `model/embed_package.go` 中的 `EmbedPackageModel`，表名拟为 `embed_packages`。核心字段为 `Hash`、`PublicHash`、私有 `ManifestJSON`、`FrontendEntry`、可选 `BackendEntry`、`FilesJSON`、`PrivateArchivePath`、`PublicationJSON`、创建时间。FilesJSON 保存经验证的相对路径、大小、摘要和 MIME，不接受压缩包自报摘要作为真值。PublicationJSON 记录实际发布位置与状态，不包含云凭据。大量文件的索引先用有大小上限的 JSON，暂不新增逐文件数据库表。

新增 `model/channel_app.go` 中的 `WorldChannelAppModel`，表名拟为 `world_channel_apps`。字段包括 `ID`、`WorldID`、`AppID`、可选 `TemplateRef`、自上传来源的 `PackageHash`、`ConfigJSON`、私有 `SecretsJSON`、`ApprovedCapabilitiesJSON`、`PolicyRevision`、`TokenHash`、`TokenRevision`、`Enabled`、审计时间/操作者。跟随平台模板时读取模板当前包，不把每个频道复制成一份版本指针。secret 和 tokenHash 不得出现在通用 JSON DTO。

扩展 `ChannelIFormTemplateModel` 增加可空 `PackageHash`；旧 URL/EmbedCode 模板继续原逻辑。扩展 `ChannelIFormModel` 增加可空 `WorldAppID`、`WorldID`、`AppScope`、`AssetPackageHash`、`AppRevision`。有 WorldAppID 时，它就是应用安装实例；无 WorldAppID 且有 AssetPackageHash 时，是传统托管 HTML/静态包；两者都没有时是旧表单。应用代码由 WorldApp/模板解析，实例不另存 backend 或配置副本。

频道实例保存实际 ChannelID；世界实例的 AppScope 为 world、WorldID 有值、ChannelID 为空字符串。空字符串是显式世界所有权，不是伪造频道 ID。旧查询和旧创建函数继续拒绝空频道；新 app resolver 才能创建/读取世界实例。有效表单列表在原有本地表单和旧共享绑定之外，投射当前世界的 app 世界实例。新 DTO 用 `app.scope`、`app.worldId`、`app.ownerChannelId` 与当前访问频道区分所有权和显示上下文，不能把 DTO 的访问频道当持久所有者。

旧 `WorldIFormBindingModel` 不改变含义。新世界实例不依赖某个源频道，因此删除一个频道不会删除世界应用。窗口尺寸、标题等展示配置仍在 iform，不属于世界级应用业务配置；这不构成频道 secret/config 覆盖。

### D.3 扩展存储的最小调整

保留 `channel_iform_storage_namespaces` 和 `channel_iform_storage_documents`。namespace 增加 WorldID，用明确的服务端 `StorageOwner` 表达 legacy-channel、app-channel、app-world。旧命名空间及旧 API 函数签名由兼容 wrapper 保留。

app 的物理 FormID 使用保留前缀 `app_` 加 instanceId。频道实例使用真实 ChannelID；世界实例使用空 ChannelID 和真实 WorldID。instanceId 全局唯一，因此现有 `(channel_id, form_id)` 唯一约束可以继续使用。存储核心必须同时验证 owner 与 instance 的持久关联，不能允许客户端提交任意空频道创建 namespace。旧 iform ID 校验增加保留前缀碰撞防护；已有历史值先检测，不能静默重解释。

`scope:{type:"app",id:instanceId}` 是新增公开逻辑 scope；物理 namespace key 不作为公开授权标识。`ChannelExtensionScopeForNamespace` 和 TTL 通知必须识别 app 前缀及真实 WorldID，不能把它误当旧 iform。

显式卸载 app 实例时清理其 app namespace。现有 `service/world.go:907–972` 的 WorldDelete 实际上归档世界和频道，因此必须停止运行、撤销执行租约并拒绝 token 访问，但保留 WorldApp、实例、配置与业务数据，不额外实施物理删除。只有显式卸载或既有永久清理流程才删除对应记录。`service/channel.go:782–856` 永久删除频道时只清理该频道实例，不能触及世界实例。引用计数通过实际引用查询完成，第一版不维护容易漂移的独立计数列。

### D.4 迁移要求

在 `model/db.go:237–240` 附近注册新增模型/字段，保持三数据库兼容。不批量把旧世界共享表单转成世界 app，不迁移旧 namespace 的归属。需要修正历史保留前缀或填补字段时，使用 `model/schema_migration.go` 的一次性 ledger；没有历史修复就只做增量 schema，不虚构一次数据重写。

包发布、远端上传不在数据库事务中进行。文件验证和 staging 完成后，短事务插入包记录或切换来源指针；失败不把半包设为当前版本。原始私有包保留在不被 HTTP 公开的目录，前端发布使用 staging 副本，避免 Local backend 移动文件造成私有源丢失。

## E. Package / Manifest v1

### E.1 产物与源码边界

```text
example-app.zip
├── manifest.json
├── frontend/
│   ├── index.html
│   └── assets/
│       ├── main-a1b2.js
│       ├── editor-c3d4.js
│       ├── main-e5f6.css
│       ├── scene.glb
│       ├── environment.hdr
│       └── font.woff2
└── backend/
    └── worker.js
```

frontend 可有子目录、多 HTML 页面和构建 chunk。入口必须在 frontend 内。backend 源码可以多文件、TypeScript 和纯 JS npm 依赖，但最终 V1 worker.js 是一个经构建的脚本产物，不包含未解析的 ESM import、require、Node builtin 或外部 backend chunk。`node_modules`、开发配置、真实 secret、`.env` 和源工程不进入发布 ZIP。源码映射可作为本地诊断产物；公开前端 sourcemap 是否随包由作者决定，不能含密钥。

### E.2 最小 manifest 示例

```json
{
  "schemaVersion": 1,
  "kind": "sealchat-channel-app",
  "id": "example.plotboard",
  "name": "多人共享面板",
  "version": "1.0.0",
  "frontend": {
    "entry": "frontend/index.html",
    "capabilities": ["context.read", "storage.read", "events.subscribe", "backend.call"]
  },
  "backend": {
    "entry": "backend/worker.js",
    "defaultScope": "channel",
    "activation": "on-demand",
    "subscriptions": [],
    "capabilities": ["storage.read", "storage.write", "events.publish", "messages.send", "secrets.read", "net.fetch", "external.rest"]
  },
  "configSchema": {
    "apiBase": {"type": "string", "default": "https://api.example.com"},
    "apiKey": {"type": "string", "secret": true}
  },
  "network": {"origins": ["https://api.example.com"]},
  "builtins": {"three": "0.185.1"}
}
```

`version` 用于展示和诊断，真正资源身份是哈希；相同展示版本的不同内容不能覆盖同一 immutable 对象。`defaultScope` 是安装建议，不是物理 VM 调度策略。前后端所申请能力分别保存，最终能力是所申请集合与世界批准集合的交集。`backend.call` 不能赋予 messages.send 等其他能力。

`activation:on-demand` 可以由前台 RPC、外部请求或声明订阅的事件唤醒；需要启动时建立 timer/外连 WS 的应用声明 `startup`。subscriptions 使用有文档的业务事件名称，由宿主预注册唤醒路由，不能靠一个尚未启动的 VM 才知道监听什么。

configSchema V1 只支持 string/number/boolean、default、required、secret；secret 只能是 string 且禁止明文 default。配置只在世界管理界面填写一次。第一版不实现任意 JSON Schema 表单引擎。network 是业务网络权限申请；管理员可批准范围或配置明确的内网服务例外，它不是 CDN 配置。

### E.3 Schema 合同

拟在 SDK 中发布 `schema/manifest-v1.schema.json`，根对象 additionalProperties=false，必填 schemaVersion、kind、id、name、frontend；schemaVersion 固定 1，kind 固定上述值。id 采用长度 1–100 的 ASCII 字母数字及点、下划线、连字符；version 为可选的非空展示字符串。frontend.entry 必填并在运行时验证路径；capabilities 是无重复的已知字符串数组。backend 可省略，存在时 entry 必须为 `backend/worker.js`，defaultScope 仅 world/channel，activation 仅 on-demand/startup。configSchema、network、builtins 的结构以 E.2 为准，各子对象也拒绝未知字段。

JSON Schema 验证不能替代包文件验证。服务端还必须检查入口实际存在、backend 内容可由锁定 Goja 编译、声明能力是否受支持、Three 内置版本是否可用、所有路径是否规范且无重复碰撞。前端 CLI 与服务端共享 schema 和测试向量，但服务端独立复验。未知协议版本返回明确错误，不默默降级。

## F. 多文件前端、Three.js 与运行入口

官方模板采用 Vite `base:'./'`，普通模块、CSS 和资源由构建器处理；动态 import 继续按正常 ESM 图加载。运行时拼接的资源使用 SDK 的 `assets.url(relativePath)`，其路径以 frontend 根为基准，返回当前 Provider 的公开 URL。生产环境不运行 npm install/build，不解释 Vue/React 源码。Vite 的 relative base 能调整构建产物，但不会替作者修复任意写死的根路径或第三方运行时 URL；见外部依据 E4。

前端入口仍保留 index.html，不强迫所有框架改成单 JS mount。SealChat 从已验证的 HTML 创建入口响应，保留应用 DOM、样式和脚本顺序，并在执行应用代码前加入自身 bootstrap、SDK 映射及资源基址。新应用默认不允许自定义会改变宿主安全策略的 CSP/meta refresh/base；必要的资源基址由平台生成。旧 HTML 的既有 base/外链行为走兼容适配，不以正则批量重写任意 JS 源码。

默认采用 hash router，或者包内实际存在的多 HTML 页面；任意 history 路由的服务器兜底不是 V1 自动提供的能力。前端 Service Worker、依赖主站 cookie/localStorage 的库、要求同源父 DOM 的代码，不属于“任意 npm 包必然兼容”的承诺。开发器应给出明确诊断，不通过放宽 iframe 权限来兼容。

### F.1 入口 URL 与安全 origin 分离

托管入口拟为 `/api/v1/embed-runtime/:publicHash/frontend/*`，静态资源拟为 `/api/v1/embed-assets/:publicHash/frontend/*`。入口 URL 属于 SealChat，不 302 到 S3。新应用 iframe 使用允许脚本但不允许 same-origin 的 sandbox；入口 HTML 的 HTTP CSP 也应设置 sandbox，防止将入口单独打开后失去隔离。所谓“同源 shell”指由主站管理 URL 和引导，不代表让不可信 JS 取得主站同源权限。

opaque origin 下握手可表现为 null，Host 必须同时验证确切 iframe.contentWindow、nonce、登记实例和活动父会话，不能简单接受所有 origin=null 的 message。仍复用现有 Host 的 source/nonce/MessagePort 机制，不把主登录 token 注入 iframe。MDN 对同源 allow-scripts+allow-same-origin 的逃逸风险有明确说明；见 E5。

### F.2 Three.js 最小复用

从当前锁定的 0.185.1 依赖生成独立的核心 ESM 资源闭包和版本索引，使用 Embed Asset Provider 发布。`sealchat:three` 是官方构建插件识别的逻辑导入，生产入口用 import map 映射到该版本；不是浏览器天然识别的协议。不要把普通聊天主 bundle 或 DiceArena 暴露给应用。

应用自行 `import ... from 'three'` 时可以完整 bundle，不依赖平台版本。启用宿主 Three 的模板会同时将其 addons 中对 three 的引用统一到同一核心模块，addons 自己随应用构建；不能一边使用宿主核心，一边悄悄打入第二个 three。GLTFLoader、纹理及 HDR 测试覆盖此规则。

V1 只承诺明确发布的 Three 版本，不使用浮动 latest，也不宣称一个虚构的兼容代可以覆盖所有未来 Three 变更。宿主不支持所需版本时，pack/安装提示改为自带 bundle。当前 @types/three 与运行库版本不一致是既有事实，发布模板时需验证所用 API 的类型兼容；不得顺手升级骰子业务与 Rapier。

## G. Goja Runtime 与 Host API

### G.1 执行器结构

新增 `pkg/channelapp/` 作为不依赖业务层的 Goja 核心。Runtime Manager 的业务装配位于 service，按 instanceId 查找逻辑实例；world/channel 所有权与物理执行器分离。同一 backend 的编译结果可以缓存复用，JS heap、注册 handler 和可变全局变量不跨实例共享。

每个活跃 VM 的所有 Goja 调用，包括创建值、调用 handler、Promise resolve/reject、timer callback，都由同一 actor goroutine 顺序执行。I/O 在宿主 goroutine 内完成，只返回可复制的数据和 completion 标识，再由 actor 转成 JS 值。不得把 goja.Value、Promise 或 Runtime 交给网络 goroutine 并在那里使用。Goja 官方契约见 E1/E2。

### G.2 串行 JS 执行与异步身份传播

V1 每个 VM 只在一个 actor goroutine 上执行 JS，但允许多个有上限的 invocation 在等待 I/O 时挂起。串行的是每次 JS 执行片段，不是锁住整个 await 生命周期；否则等待 timer 或应用事件的 Promise 可能阻塞自己的完成条件。状态读取后跨 await 写入仍须使用 revision，不把事件循环当作业务事务锁。

锁定 Goja 已提供 `Runtime.SetAsyncContextTracker`，其 Grab/Resumed/Exited 可跟踪 async/Promise reaction 上下文。采用这个内置接口携带不可伪造的 executionHandle，不另建完整 Node AsyncHooks 框架，也不依赖一个随用户请求覆盖的全局 currentUser。进入 handler 或 Host completion 时设置对应执行记录，Promise continuation 恢复注册时的执行身份；退出清空当前上下文。Node adapter 在宿主内部使用 AsyncLocalStorage 达到相同语义，该 Node API 不暴露给应用。依据 E2。

每个 Host 方法再次验证 executionHandle 的存活、租约、generation 和权限；给 JS 的 ctx 只是只读数据投影。RPC 完成、取消或超时后撤销该执行记录，未等待的 Host 异步任务取消或丢弃结果。即使 A 保存的 Promise 在 B 的请求中才被 resolve，A 的 continuation 也不能继承 B 的身份；若 A 已结束则拒绝有副作用的 Host 调用。此用例是必须通过的验收门槛。

timer、后台事件和外部 socket 回调总是由宿主显式建立新的 background execution，而不是复制注册者身份。已经在前台调用中等待某个 Promise 的 continuation 可以恢复原前台执行，但仍受原租约期限限制；这与 timer 回调本身无代发身份并不矛盾。已提交数据库或消息副作用不能因客户端断开被假装回滚，使用现有幂等键和 revision 表达结果。

### G.3 注册与运行 API

以下均是拟定 API，不是当前已实现的入口：

```js
sealchat.rpc.handle('submitChoice', async (ctx, input) => {
  const current = await sealchat.storage.get('round');
  const round = current ? current.value : { choices: {} };
  round.choices[ctx.executionUser.id] = input.choice;
  await sealchat.storage.set('round', round, {
    ifRevision: current ? current.revision : 0
  });
  await sealchat.messages.send({ text: '已提交本轮选择。' });
  return { accepted: true };
});

sealchat.events.on('message.created', async (ctx, event) => {
  // event.actor 只是事件作者；此 handler 的 executionUser 为 null。
  await sealchat.storage.set('lastMessageId', event.message.id);
});

sealchat.external.rest('POST', '/sync', async (ctx, request) => {
  await sealchat.storage.set('remote', request.body);
  return { status: 200, body: { ok: true } };
});
```

注册阶段冻结 handler 表，网络/DB 副作用不允许在顶层模块初始化时偷偷执行。onStart 在正常执行预算内运行。`sealchat.messages.send` 在 foreground handler 内可用，在 background handler 内明确拒绝；这是宿主识别执行来源，不是 JS 自己设置 ctx.user。

Host API V1 包含 scope/context、config/secrets、storage、应用事件、RPC 注册、messages.send、受控 net.fetch/net.connectWebSocket、timer 和 external handler 注册。角色卡、附件上传、小剧场 API 在前端继续保留现有能力；backend 不能仅因为名称相同就宣称已支持所有浏览器专有 provider。尚无服务端等价实现的后台方法返回 NOT_SUPPORTED，并不伪装成成功。

### G.4 Promise、网络和 timer

普通 Host 操作返回 Promise。调用点在 actor 上创建 Promise，将不可变参数提交给宿主任务，完成后将 executionId/generation/result 投回 completion queue。resolve/reject 自身返回不可捕获错误时应进入统一失败处理。completion 通道为在途任务预留容量，不能被外部业务事件塞满导致 await 永不完成。

net.fetch 提供小而明确的合同：URL、method、受限 headers、文本或 JSON body，返回 status、过滤后的 headers、受限大小的 text/json 数据。不承诺完整浏览器 Response/流式 fetch 实现。net.connectWebSocket 由已有 Go WebSocket 库承担网络连接，JS 只得到受控 handle 和消息 callback；callback 每次都是新的 background execution。

timer 由宿主调度，不是 JS busy loop。setTimeout/setInterval 的回调总是 background，即使它在 foreground RPC 内注册也不继承发起用户。interval 上次任务未完成时合并一次待执行 tick，不无限堆积。timer 和 socket 都归实例 generation，禁用、卸载、升级及停机必须关闭。

### G.5 生命周期

状态为 stopped、starting、running、draining、faulted。on-demand 实例由 RPC、Gateway 或 manifest 订阅事件唤醒；启用 startup 的实例在服务启动和安装启用后激活。订阅路由由 Manager 根据持久 manifest 建立，不能要求浏览器在线才收到事件。

默认空闲 5 分钟且没有在途调用、活动 timer/socket 时可释放 VM。正常内存变量不是持久状态；重启通过 storage 恢复。活动 socket/timer 的实例占用运行额度，数量达到上限时返回 RUNTIME_BUSY，不通过无界创建 VM 保活。

升级先验证新包和脚本，再切换持久来源指针；旧 generation 停止接收请求，有限排空后取消、释放资源。新 VM 从 storage 恢复。服务 shutdown 接入现有 main context，在数据库关闭前等待受控退出。没有持久 timer 日志、断电补偿或 missed-event 重放承诺。

### G.6 预算与错误隔离

当前默认每次 JS 连续执行预算 800 ms、模块初始化预算 2000 ms、一次含排队/I/O 的调用墙钟预算 30 秒、每实例业务队列 512 项、挂起 invocation 16、在途宿主 I/O 16、timer 32、socket 8、每 socket 消息队列 128 项、调用数据 128 KiB、调用栈 2048 帧、每条日志 4096 字节。这些部署预算集中在 `config.yaml.example` 的 `channelApp`，可独立覆盖，缺省或无效时回退到安全默认值，重启后生效；不是性能保证。入队时开始计算 deadline，连续片段同时受剩余总调用时间约束，过期任务不能稍后继续执行。编译限源码大小、并发和缓存数量；Goja 的同步编译不能用 Runtime.Interrupt 强杀，不能通过无限启动 goroutine 再超时返回来伪装编译取消。

JS 超预算使用 Runtime.Interrupt，超时后淘汰该 VM 比带着残余 Promise 状态继续复用更简单。Interrupt 不能强杀正在执行的 Go/native 函数，Host I/O 必须另有 context deadline、响应大小和拨号限制；不能把 Interrupt 宣传成硬内存限额。日志按 instance/execution/generation 记录摘要，不输出 secret、token 或完整请求 headers。

## H. 用户身份、权限与代执行

### H.1 授权矩阵

| 执行来源 | 有效身份 | 可以代用户发消息 | 数据/网络授权来源 |
| --- | --- | --- | --- |
| 活跃 iframe 经已鉴权父会话发起 RPC | 真实 WS 用户与本次执行租约 | 可以，仍受当时用户权限限制 | 世界批准、包声明、用户权限交集 |
| 后台业务事件 | background；event.actor 只读 | 不可以 | 世界批准与逻辑实例作用域 |
| timer / onStart /外连 WS callback | background | 不可以 | 世界批准与逻辑实例作用域 |
| 世界-app 单 token 的 REST/WS | external，executionUser=null | 不可以 | token 对应世界应用及批准能力 |
| 未鉴权、观察者或已关闭会话 | 无可写前台身份 | 不可以 | 沿用既有只读与访问边界 |

后台存储操作使用应用授权，不通过伪造安装者来满足旧 `actorID != ""` 检查。旧 iform/ui-customization 的授权行为不改变；新增 app authority resolver 明确区分前台用户与后台应用权限。

### H.2 前台调用的完整链路

```mermaid
sequenceDiagram
  participant F as iframe
  participant H as Embed Host
  participant W as 已鉴权 WS API
  participant R as Runtime
  participant A as 前台动作适配器
  participant M as 既有 apiMessageCreate
  F->>H: backend.call(method, params)
  H->>W: session + instance + contextVersion + requestId
  W->>W: 从真实连接确定 user/channel，只读与实例授权检查
  W->>R: 不可伪造 execution lease
  R->>A: messages.send(lease, bounded input)
  A->>A: 再验证连接、频道、代次、用户及发送权限
  A->>M: 同进程调用，真实用户上下文
  M-->>A: 原有持久化/角色/骰子/广播等结果
  A-->>R: 结果
  R-->>W: RPC 结果
  W-->>H: 原有 echo 响应
  H-->>F: MessagePort 响应
```

现有 MessageChannel sessionId 是浏览器 Host 生成的，服务器当前并不据此建立 foreground lease。新增 `channel.extension.session.open/close`，将会话绑定到真实 WS 连接、worldAppId、instanceId、当前访问频道、包 generation 和有效能力。前端的 userId、worldId、role 都不是身份真值。服务器返回的会话句柄只用于这条连接，不能拿到另一连接或外部 token 入口重用。

`backend.call` 通过同一聊天 WS 新增 `channel.extension.backend.call`，使用已有 request/echo/响应队列。此命令需要异步完成响应，不能阻塞 WS 读循环直到 JS/HTTP 完成，否则后续关闭、切频道、心跳无法及时处理。只为新 RPC 增加 enqueue/完成响应适配，不改其他普通命令的执行方式。

租约只覆盖当前 RPC，deadline 到期、窗口关闭、登出、WS 断开、切频道、应用禁用、授权变更或 generation 更新都会失效。浏览器关闭事件可能丢失，因此还必须有连接绑定和有限租约。发送时重新核验当时的角色/变体和频道权限。不能把“窗口还开着”视作永久授权。

foreground 的可验证含义是活跃已鉴权前端会话发起调用，不是浏览器能密码学证明每次真的点击了鼠标。已获准的应用脚本可以程序化调用获准 API；产品文案不能承诺不存在这种行为。

### H.3 最小消息接入方式

新增 service 定义的窄接口 `ForegroundActionPort.SendMessage(executionHandle, input)`；API 初始化时注入实现。接口只接收不透明执行句柄和明确字段，不暴露 ChatContext、Fiber、socket 或数据库给 service/JS。

在 `api/chat_api_message.go` 将现有匿名请求结构提取为命名类型，保持 JSON 字段及原消息创建函数主体。API 适配器从服务端登记的真实会话恢复该次调用所需的 API 上下文，检查 IsReadOnly、CanReadChannel、发送权限及租约，构造受限请求并调用现有 handler。这里不是伪造用户：使用的用户与连接均来自实际登录会话，脚本无权指定。禁止用 installer/owner 替代。

backend 消息字段限制为 text、replyTo、identityId、identityVariantId、icMode；channel 从已验证 execution 取得。角色默认值由前台调用时的选择快照提供并由服务端验证；不能读取另一个用户的“最后活动角色”。client_id 由宿主按 app scope、executionId 和动作序号生成，复用既有消息幂等路径，不能让脚本自选内部授权前缀。

普通 `apiMessageCreate` 有部分拒绝分支返回 nil 而非结构化错误，新适配器应在进入前用现有权限服务明确拒绝，不修改普通消息的历史返回语义。第一版不将整条消息链下沉重写；若后续独立整理 service，可替换 Port 实现而不改 Runtime 合同。

### H.4 批准和自动升级

世界管理员使用现有 IsWorldAdmin/世界归属判断批准应用；平台不再逐个审核世界安装。频道管理员只能在已批准世界应用内管理频道实例，不能在提交参数中增加 capabilities 或配置。有效能力按 frontend/backend 各自声明与世界批准交集计算；后台授权不代表前台用户获得管理员权限。

自动更新中的同权限代码直接生效；新版本申请额外能力时仍自动更换代码，但缺失能力必须可查询，相关操作返回 CAPABILITY_DENIED，管理界面提示世界管理员批准增量。不自动开启新网络目标、secret 读取权限或外部入口。更新不提供旧版本选择 UI。

## I. 世界/频道作用域与自适应调度

平台模板没有业务 storage、timer 或常驻 VM。WorldChannelApp 是授权配置根，不必等于一个 VM。世界实例拥有一份世界逻辑状态，可由多个频道窗口访问；频道实例拥有自己的一份状态，即使其配置和代码相同也不会与其他频道共享可变全局变量。

世界 runtime 收到前台 RPC 时，ctx.channelId 表示本次调用来自哪个频道，不改变 storage 所有权。世界 onStart/timer 没有自然频道，ctx.channelId 为 null；需要频道的 API 必须从明确事件或已验证路由取得频道，否则返回 CHANNEL_CONTEXT_REQUIRED。不能选“最后打开应用的频道”。

自适应提升/降级仅作用于编译缓存、懒激活、空闲回收、运行槽和调度资源。V1 保持一个活跃逻辑实例一个独立 Goja heap，不把多个频道装进同一 Runtime 再通过全局 currentChannel 切换。共享一个 VM 的 JS 全局、handler 和 timer 会破坏隔离，不能仅靠 storage key 解决。

显式改变业务 world/channel scope 不是自动负载优化。第一版允许在两种 scope 创建实例，但有数据的既有实例不默默合并或分裂。需要转换时由管理员明确新建目标实例及选择是否复制一份状态；不做自动多源数据合并。这是对业务所有权的保护，不限制物理调度优化。

## J. Storage / Events / RPC 合同

把 `api/channel_iform_embed.go` 内涉及授权后存取、quota 和事件发布的操作抽成 `service/channel_extension_operations.go` 的强类型函数，WS handler 和 Goja Host 都调用它们。保留已有 model 算法、限制及旧 wire 字段；不让 Goja 模拟一个 HTTP/WS 客户端调用自己。

前台 app 请求使用 `scope.type=app` 和 instanceId；当前访问频道仍须与真实连接一致。业务 owner 由 resolver 从实例计算。世界 storage 的 seq 在该世界实例内单调变化，不能按每个观看频道分别增加。世界变更向有权访问该实例的活动订阅连接投递；同一连接重复订阅或多个频道视图不得导致同一事件多次应用。

storage.get 仍返回带 value/revision 的 item 或 null；set/delete 保留 ifRevision。无 ifRevision 的写入是最后一次成功提交生效，不是冲突自动合并。单 VM 串行也不能消除前端直接写入或其他连接的并发，因此 CAS 测试仍是必需项。SQLite/MySQL/PostgreSQL 均须验证实际并发结果；不能将进程内锁称作跨节点保证。

storage 通知保持元数据优先、授权后取值和 seq 缺口 snapshot 的模式。新 world owner 元数据使用可选 worldId/ownerScope 字段扩充 `ChannelIFormEmbedEventPayload`；旧 channel 字段与 iform 别名照常。snapshot 读取和事件交错时，不能让一个较旧快照把已经应用的较新 seq 覆盖掉；此规则同时写进 SDK、Go 测试和 Dev Runtime。

应用事件与聊天业务事件区分命名域。用户 `events.publish('round.changed')` 是应用自定义事件，不能伪造 `message.created`、permissions.changed 或 session.closed。聊天消息订阅从服务器消息完成路径发布经过裁剪的事件，不把 whisper、隐藏骰子结果或其他用户不可见字段广播给普通应用前端。V1 后台消息订阅只提供已安装作用域内可公开给对应频道成员的消息；不开放全站原始事件流。

事件在成功持久化之后发布。断线可能丢失的自定义 events 是瞬时通知；持久状态以 storage 为准。应用应在 reconnect 后重新读取 snapshot，而不是要求宿主重放所有历史事件。事件自身不创造前台 executionUser。

RPC 新增 `backend.call(method, params)`，只允许注册名称、JSON 可序列化参数与有限大小结果，不远程 eval、不按对象路径调用任意函数。错误统一为 code/message/details，包含 INVALID_PARAMS、CAPABILITY_DENIED、USER_CONTEXT_REQUIRED、CONTEXT_CHANGED、SESSION_EXPIRED、REVISION_CONFLICT、RUNTIME_BUSY、TIMEOUT、NOT_SUPPORTED。对外不泄露 Go stack、SQL 或 secret。

超时必须在各层一致：普通 SDK 请求默认 10 秒不变。新 SDK 的 backend.call 默认交由宿主管理等待；UI 从 session.open 的 runtimeLimits 取得有效限制，等待 callTimeoutMs + initBudgetMs + 8000 ms，服务器默认总调用预算仍为 30 秒，过期取消 execution。旧服务器未提供限制时，UI 使用原 128 KiB/38 秒兼容值；旧 SDK 的 40 秒本地超时需由应用显式调大或重新构建。调用方显式 timeoutMs 仅改变本地等待，不撤销已提交副作用。关闭经同一 session adapter 传递，不改变普通 message.create 的现有 5 秒调用配置。离线 CLI/Dev Runtime 通过 --limits limits.json 同步部署数值，具体示例见 tools/channel-app/README.md。

RPC requestId 在当前服务端会话内用于重复请求识别和短时结果缓存；服务器重启不承诺通用 exactly-once。消息动作沿用数据库 client_id 幂等，业务 storage 用 revision。不能为了这个框架引入通用工作流事务/outbox 系统。

## K. External REST / WebSocket Gateway

### K.1 单 token 与路由

每个 worldAppId 最多一个有效 token，不按频道、实例、用户另发 token。token 使用现有 personal API key 中的安全随机和 SHA-256 存储方式，但不复用 MCP/OAuth 数据模型。生成或重置时仅返回一次明文；普通查询只返回是否配置及修订号。若管理者遗失 token，重新生成，不恢复旧明文。源码参考：`service/personal_api_key.go:101–110`。

拟定入口是 `/api/v1/channel-apps/:worldAppId/instances/:instanceId/external/*`。REST 使用 `Authorization: Bearer ...`。worldAppId 是定位信息，不是秘密；instanceId 必须属于该 worldAppId，目标频道必须属于其 WorldID。频道实例的目标频道固定为 ownerChannelId，世界实例可接受显式 channel_id，也可以没有频道。缺少频道的调用只能使用不需要频道的 API。

Go/Node/Python 等服务端 WS 客户端可以在握手携带 Authorization。浏览器原生 WebSocket 不能由应用任意设置 Authorization header，因此同时提供受限的首帧认证：建立连接后 5 秒内只允许 `{type:"auth", token:"..."}`，认证完成前不能定位实例业务、订阅或投递 handler；限制未鉴权连接数量。token 不放 URL/query，避免代理日志泄漏。这仍是同一个 token，不是新凭证体系。

### K.2 请求进入同一个 Runtime

REST path 只能命中脚本初始化时通过 external.rest 注册的精确方法/路径；WS 只能命中 external.ws 注册的入口。不向脚本暴露 Fiber Ctx、任意 header 写入和路由注册器。入口注册发生在应用范围内，不能覆盖 SealChat 主站路由。

Gateway 完成 token、实例、世界/频道归属和已批准 external 能力检查后，构造 executionUser=null 的 execution，进入与前台 RPC 相同的队列、deadline、错误映射和 Host API。REST 请求转成有限 JSON/text DTO；响应只允许状态码、JSON/text body 和少量安全 headers，不允许设置主站 cookie、任意重定向或跨越平台响应策略。WS frame 使用有限 JSON envelope；脚本获得发送/关闭受控 handle，不获得原始 socket。

External token 仅能操作该世界应用实例的已批准能力，不等价于 SealChat 用户登录。请求中写 userId、actorId、identityId，或者转发一个聊天事件作者，都不能使 messages.send 获得用户身份。第一版不提供外部用户委托授权。

### K.3 重置、关闭与限额

重置在事务内替换 TokenHash 并递增 TokenRevision。已建立的外部 socket、排队请求及后续 Host 副作用都校验该 revision；重置后主动关闭旧 socket，不能让“已握手连接”无限沿用旧 token。已在重置前提交的操作不能撤销，不宣称具有跨副作用的回滚。

建议外部请求 body/result 上限 64 KiB、每个 worldApp 默认 30 次/秒、外部活动 socket 总数 16、每 socket 待发送队列 64 帧。应用事件继续遵守现有 16 KiB 限制，大资源不走此通道。超限返回 413/429 或稳定的 WS 错误；满队列拒绝新工作，不无界堆积。访问日志只记 worldApp/instance、方法、耗时和错误码，不能记录 Authorization 或认证首帧。

框架的主动 net.fetch/ws 与外部系统调用 Gateway 是两个方向。两者共享 Runtime 与世界授权，但不能把 Gateway 做成任意 URL 代理，也不能让外部 token 调用任意 Go 服务。

## L. Embed Asset Provider 与 S3

### L.1 发布和读取

新增的 Embed Asset Provider 是现有 storage.Manager 的用途适配层，不是新的 Local/S3 实现。输入是已验证的公共文件索引，输出是完整、可使用的公开资源版本。对象 key 拟定为 `embed-assets/v1/<publicHash>/frontend/<relative-path>`。路径保留层级，ESM、CSS、字体、模型纹理能按正常相对路径查找。

PublicHash 由排序后的规范路径、文件大小和各文件摘要计算，不依赖 ZIP 内部时间戳或压缩算法。不能信任用户指定 hash，也不能在相同 key 原地替换内容。多个世界/频道引用同一公共树时只发布一次。后台代码变化但 frontend 不变时复用原 publicHash。

完整流程是解包到私有 staging、检查 manifest 和全部条目、计算内容身份、保留私有原包、发布公共树、确认选定 Provider 完整可读、短事务切换引用。失败包不作为当前版本。后台 worker.js、完整 manifest、配置和 token 永远不进入公共文件索引；静态服务只从索引查找，不将整个私有包目录 mount 给 HTTP。

Local 默认存放在独立 `data/embed-assets/`，由 Manager 对新用途前缀显式解析；私有原包位于 `data/embed-packages/`，二者不可重叠。S3 发布使用现有 client 和 PublicBaseURL；只对公共资源传入明确 ContentType 与新增可选 CacheControl，不改附件/TTS 的默认 header 和读策略。

### L.2 不能忽略上传回退和半包

Manager 目前可能逐文件回退 Local。V1 不允许一个 HTML 的所有资源盲目使用 CDN base，而其中几个文件实际只存在本地。为了保持普通模块解析，发布器应以“完整公共树”作为可选择 CDN 的单位：使用严格指定 backend 的上传，任一文件失败则该版本先整体选择 Local Gateway；私有源保留以便重试远端。已有附件的逐文件回退语义不改。

同一 publicHash 的已有可用发布记录可以直接复用。S3 配置切换只改变发布位置选择，不改变 appId、instanceId 或业务 storage。配置切换后新入口使用新的已就绪 Provider，旧入口所指资源需保留有限宽限期。不要每次打开 iframe 都遍历/上传整个包，也不要让无人使用的资源不断扫库。

### L.3 浏览器资源解析

入口文档始终由 SealChat 返回。平台 bootstrap 选择该公共树的 resourceBase，但文档导航基址保持 SealChat 的受管理目录，不能简单把整个 `<base>` 设为 CDN 后让多页链接跳去 S3。HTML 解析器只将可识别的公共脚本、样式、图片等资源属性解析到选定 resourceBase；普通包内页面链接仍指向 managed shell。受管理目录收到非 HTML 资源请求时委托同一 Asset Provider，HTML 请求则生成带 bootstrap 的页面；不重写任意 JS 字符串。

ESM 的相对 import 根据模块 URL 解析，CSS url 根据样式表 URL 解析，文档相对 fetch 根据 document.baseURI 解析。前两者在 CDN 直读模式自然使用 CDN；后一类经受管理目录读取或在确认 CORS 就绪后重定向到同一内容树。SDK assets.url 为运行时拼接资源提供直接地址。查询串和 hash 不参与包内文件路径判定，多页导航不会更换成 CDN 业务 Origin。外部 URL 导航按既有 embed 策略处理，离开登记文档后撤销旧会话。

不要把每个 JS 文件先 fetch 成 Blob 再执行，这会破坏模块相对 URL、import.meta.url 和 chunk 图。不要靠正则替换所有字符串。普通构建产物采用 relative base，特殊运行时 URL 通过 assets.url；不兼容写法在 build/浏览器测试中明确失败。

当 CDN 整树可用时，浏览器直接从 CDN 取 JS/CSS/图像/字体/GLB/HDR，SealChat 只承载入口及业务 API。CORS、MIME 或资源可用性检查失败时，平台选用同一逻辑树的 Asset Gateway；Gateway 从 Local 或 S3 OpenRead 取数据并流式响应，必要时使用有大小上限的本地缓存。Gateway 只接受已登记 publicHash 与包内路径，不接受任意远程 URL。

不要在已经执行部分业务代码后透明重放整页并伪装无副作用。入口阶段可先做公开资源探测；初始化后失败提示重载 Gateway 模式，前台 RPC/消息依赖已有幂等约定。Provider 选择对同一文档保持稳定，避免每个 chunk 独立切换造成混版。

### L.4 CORS 由平台承担，不是凭空消失

公共对象直读需要 GET/HEAD、正确 MIME 和允许匿名跨域读取的响应；opaque sandbox 发起的资源读取也必须成功。公开资源请求不携带 SealChat cookie/token。平台资源路由明确设置公开 CORS，不继承普通业务 API 的 credential 策略；不要为此放宽用户数据 API。

S3 的读写自检不能证明 CDN CORS 正确。增加用途级只读探测，至少检查实际 PublicBaseURL 对测试 JS/字体/JSON 的响应、CORS 和 Content-Type；最终通过真实浏览器 smoke 验证。S3 CORS 与对象 ACL/策略是不同概念，见 E6。

为了使应用作者无感，平台可以在获得管理权限时提供一次性 CORS 辅助配置，但不能无提示覆盖整个 bucket 的既有 CORS、公开策略，尤其不能公开同桶 TTS 私有结果。没有足够 bucket/CDN 权限时自动 Gateway 回退，并在平台状态页显示“对象已存储，浏览器直读未启用”。这满足无需作者配置的目标，但该回退仍占 SealChat 带宽，不应宣传成 CDN 直连加速。

### L.5 缓存、MIME、资源大小与清理

公共内容寻址资源设置 `Cache-Control: public, max-age=31536000, immutable` 和内容 ETag。动态入口/bootstrap 使用 no-store 或短缓存，避免部署 Provider 配置、SDK 代次变化后仍拿到旧引导。更换 packageHash/publicHash 不需要 purge；旧文件延迟清理是资源回收，不是提供多版本产品功能。

明确映射 JS/MJS、CSS、JSON、WASM、SVG、字体、GLB、HDR、shader、音视频的 MIME，不依赖 Windows 注册表偶然结果。静态资源不能带强制下载 disposition。支持 HEAD/ETag/304；音视频及大资源按需要支持 Range/206，网关必须流式读取，不能把整文件作为 JSON/base64 发送。HTML、SVG 等可能成为活动文档的同主站资源响应同样加 sandbox/CSP，防止绕过 iframe 直接打开。

默认压缩 ZIP 32 MiB、解压总量 256 MiB、单公共文件 128 MiB、4096 条目、worker.js 5 MiB，均是平台上限而不是 app manifest 自报限制。worker 源码上限可通过 channelApp.maxSourceBytes 调整，导入验证、私有归档读取及 Goja 编译使用同一有效值；包级上限仍生效。需要更大包时同时检查 `api/api_bind.go:435–443` 的全局 BodyLimit 和新上传 handler 上限；调高全局上限不能取消旧图片/音频接口自身限额。应先报告当前部署可接受上限，不能让 CLI 生成的包只在 HTTP 层无解释地失败。

从资源层看，卸载只解除包引用，不立即删除共享文件。包清理查询模板、世界应用、传统 HTML 引用及活跃 generation；无引用并超过宽限期才删除相应公共/私有对象。禁止直接按“频道删除”清理共享 publicHash，禁止按 bucket 全量扫描猜测哪些是垃圾。不把所有原包塞进普通附件清理流程。

### L.6 传统嵌入的兼容路径

普通外部 URL iframe 保持直接外链，不抓取、不镜像、不改写其登录态。新上传 HTML 和编辑保存的 inline HTML 可以归一化成仅 frontend 的托管包，同时保留旧配置的导出语义。原有 inline HTML 中指向主站的相对 URL 没有对应包文件，不能直接改 base 后声称兼容；适配器保留原解析基址或将已知 HTML 属性按旧基址解析，不抓取外链，也不正则重写 JS。

旧记录默认继续现有 srcdoc 路径；首次保存或显式转换时才发布托管资源，不启动时全量回填。平台内置模板可以从 filesystem/embed.FS 构成同样的公共文件索引，再由 Provider 发布；仍保留原路径和内置 fallback。切换到 S3 不改变 legacy form ID、BridgePolicy 或 namespace。

只上传一个很小的 HTML、其余内容本来都来自外站时，S3 仅能加速这个 HTML 自身；不会自动加速外站 JS、动态接口或远端图片。这是托管资源范围，不是实现缺陷。

## M. 本地多人开发环境

### M.1 共享模拟服务端

Dev Runtime 是一个独立 TypeScript 模块，不导入 Vue、Pinia 或 SealChat chat.vue。它拥有 world/channel、成员与权限、消息、角色与变体、应用实例、namespace、事件订阅、token、连接和虚拟时钟。多个虚拟客户端连接同一服务端状态，不为每个 iframe 复制 storage。

Virtual Client 至少独立保存 userId、世界角色、频道成员资格、当前频道、当前身份/变体、只读状态、连接状态、sessionId、contextVersion、订阅和待响应请求。默认显示 3 个实际 iframe，用户可增加客户端或聚焦单个视图；未显示不等于断开。不同 world/channel 的场景也应可建立。

所有客户端使用真实 SDK 和与生产相同的握手/MessagePort 协议。模拟身份由 Dev Host 管理的会话登记决定，不能接受应用 iframe 发来的 userId 作为身份。调试器自己的管理控制台可以修改 fixture，但该接口不能被应用调用。

### M.2 必须模拟的语义

storage 行为覆盖 get/null、set/delete、ifRevision=0 创建、revision conflict、namespace seq、大小配额、metadata 通知、snapshot、过期删除、重连重同步和迟到快照。并发测试通过显式 barrier 让两客户端读取同一 revision，再同时提交，验证一个成功、一个冲突，而不是 UI 点击顺序碰巧串行。

消息输入是可操作聊天 UI，选择虚拟用户与角色后由模拟服务器接收、校验并产生消息事件。普通场内、场外、只读用户、无发送权限、角色不属于用户等负例都要有。无需复制完整 TipTap、骰子引擎和全部小剧场；模拟器不支持的生产能力必须标记 NOT_SUPPORTED，不能返回假成功。

网络故障层提供按客户端设置的延迟、断开、恢复、丢失通知、重复通知及可重放的固定随机种子。真实单 WebSocket 正常保持帧序，不应将“随机乱序”宣传为日常协议行为；乱序模式是用于压力测试旧请求完成与新上下文交错的故障注入。

Protocol/Event Inspector 展示 requestId、sessionId、contextVersion、instanceId、executionId、scope、revision/seq、请求耗时和错误，不显示真实凭据。模拟数据可以保存为场景 JSON；文件不包含真实登录 token 或生产消息。

### M.3 本地 backend 与 Goja 一致性

本地 backend 运行构建后的同一 worker.js，而不是使用另一份 Node 专用业务入口。Node adapter 提供相同注册、Host API、串行 JS 执行、受限的异步 invocation、执行身份传播、Promise completion、timer、错误码和权限模型。禁止应用 import node:*、require/process/fs；打包检查还需排除未解析的 Node 隐式依赖。

Node vm/Worker 用于开发隔离和终止卡死任务，不应宣称是恶意代码安全沙箱；Node 官方明确 vm 不是安全边界，见 E7。默认只监听 loopback，运行开发者信任的本地源码，不开放为公网在线执行平台。

“Node 能执行”不等于“Goja 能执行”。为 pack/CI 提供使用锁定 Goja 的小型兼容校验命令及共享合同用例：解析产物、初始化、调用 RPC、Promise/异常、timeout。可以分发独立的开发校验二进制；它不是生产 sidecar。开发者没有校验器时可预览前端，但不能把未验证的 backend 包标成“Goja 兼容”。服务端安装始终再次验证。

### M.4 自动化接口示例

```ts
const server = createDevServer({ seed: 42, clock: 'manual' });
const world = server.createWorld({ id: 'W' });
const channel = world.createChannel({ id: 'C' });
const alice = channel.connect({ userId: 'A', role: 'admin' });
const bob = channel.connect({ userId: 'B', role: 'member' });
const app = await world.installApp(fixturePackage);
const instance = await channel.installInstance(app);
const a = await alice.openApp(instance);
const b = await bob.openApp(instance);
await a.client.storage.set('round', 1, { ifRevision: 0 });
await server.flush();
assert.equal((await b.client.storage.get('round')).value, 1);
```

这是一套拟定测试 API。相同 fixture 应可以由无 UI 测试运行，也能在 Dev Host 中打开重现。时间推进与 flush 必须有清楚边界，不能测试代码任意 sleep 后假定广播完成。

## N. SDK、工具链和 Starter Repository

### N.1 最小物理组织

第一轮将工具放在主仓库的独立 `tools/channel-app/` workspace，便于使用当前真实协议做联调和 CI；不要立刻建立跨仓库互相引用的开发依赖。包边界从第一天分开，后续发布 npm 后可迁出工具仓库，不影响生产合同。

拟定包名为 `@sealchat/channel-app-sdk`、`@sealchat/channel-app-dev-runtime`、`@sealchat/channel-app-dev-host` 和 `@sealchat/channel-app-cli`；这些是规划名称，尚未发布，也未确认 npm 命名空间所有权。SDK 是纯协议/类型/客户端；Dev Runtime 是纯模拟核心；Dev Host 是界面和 Vite 集成；CLI 负责 build/validate/pack。生产 Go 二进制不需要 Node。

SDK 中拆分 frontend、backend、protocol/types、manifest schema。现有 `ui/src/bridge/channelEmbedSdk.ts` 与 protocol 文件保留兼容导出，内部改为引用规范源码。公共 IIFE SDK 由同源生成；生成步骤纳入构建，不在 runtime 中转译 TS。Go DTO 不靠手写第二份任意字段，至少使用共同 JSON fixture 验证字段和错误码。

### N.2 Starter 仓库

官方模板拟命名 `sealchat-channel-app-template`。起步可在 `tools/channel-app/templates/basic/` 维护并由发布流程导出，最终仓库只依赖已发布的工具包，不复制一套模拟服务器。不要自动创建线上仓库、发布 npm 或上传用户源码；这些是后续独立发布授权。

```text
sealchat-channel-app-template/
├── manifest.json
├── package.json
├── vite.config.ts
├── src/
│   ├── main.ts
│   ├── App.vue
│   ├── components/
│   └── assets/
├── backend/
│   └── worker.ts
├── dev/
│   └── scenario.json
└── tests/
    ├── multiplayer.test.ts
    └── backend-contract.test.ts
```

模板源码允许 worker.ts，构建输出仍是 backend/worker.js。默认模板前端框架采用仓库已有 Vue/Vite 经验，但 SDK 不依赖 Vue；提供 React/原生 HTML 的接入说明即可，不第一版维护多个平行 Dev Host。

### N.3 三个作者命令

`npm run dev` 启动 Vite、多人 Dev Host、模拟聊天及协议检查器；有 backend 时启动本地受控适配器。前端使用正常 HMR；backend 文件变化时重启该逻辑实例的本地执行器，保留共享 storage/config，并取消旧代次请求，不能把旧 callback 留在新 VM 上。

`npm run build` 生成 relative-base frontend、单脚本 backend、校验 manifest/静态引用/Node 禁用依赖，并调用 Goja 兼容校验。`npm run pack` 只收集允许的构建输出，生成 ZIP 和内容摘要，不含开发 fixture、真实配置、secret、node_modules 或工具源码。

最低示例集为无 backend 的 Hello World、多人 CAS 共享状态、Three 核心加 GLTF/HDR、foreground RPC 用户代发及 background 拒绝、单 token REST/WS 同步。示例应是实际可执行合同测试，不仅是 README 截图。

## O. Go 1.26 与 Goja 接入

### O.1 已核实的外部版本

本轮官方发布历史显示 Go 1.26 系列最新可见补丁为 **1.26.11，2026-11-10**。这不是整个 Go 的最新大版本；本文按产品约束选择 1.26 系列。Docker 官方镜像清单也包含 `1.26.11-bookworm` 的 amd64/arm64 等平台。实施时再次核对补丁更新，但不自动跳到 1.27。依据 E8/E9/E10。

Goja 本轮读取的 master commit 为 **`2444fb574d842247213fd3fa3a5025360dfb6b64`**，对应 **`v0.0.0-20261203221755-2444fb574d84`**。已读取该精确 commit 的 go.mod，最低要求 `go 1.26.0`，包括 x/text 0.43.0。SealChat 当前 x/text 为 0.34.0，因此接入可能更新必要的传递依赖，不能承诺只有 go.mod 第一行变化。依据 E1/E11。

Goja 的 go.mod 自身列出 goja_nodejs 依赖不等于 SealChat 获得 Node runtime。本项目不在生产代码导入 goja_nodejs/eventloop/require，也不接入其 filesystem/process。用 `go list -deps` 检查实际编译依赖，不通过随意删除上游模块声明制造“零依赖”假象。

### O.2 实际修改点

| 现有位置 | 当前情况 | 拟定最小变更 |
| --- | --- | --- |
| `go.mod:3` | go 1.25.0 | 统一采用 go 1.26.11；锁定上述 Goja pseudo-version。 |
| `go.sum` | 无本轮 Goja 依赖 | 由精确 go get/tidy 产生，仅接受必要图变化。 |
| `Dockerfile:11` | golang:1.25-bookworm | 改为 golang:1.26.11-bookworm，保留现有 Node/Alpine/编码器阶段。 |
| `.github/workflows/auto-build.yml:77–92` | setup-go@v5 + go-version-file；Zig 0.11.0 | 保留读取 go.mod，验证生成器/资源步骤；不无故升级 action/Zig。 |
| `.github/workflows/test-build-prerelease.yml:193–208` | 同上 | 同步新增资源生成和验证步骤，不触发真实预发布。 |
| `.github/workflows/docker-image.yml` | Linux amd64/arm64 Buildx | 验证镜像构建；调查/验收阶段不得自动 push。 |
| `main.go` / 应用文档 | 旧启动生命周期、最低版本说明 | 接入 Runtime 关闭并更新与实际一致的最低 Go 要求。 |

Go 的兼容承诺支持“预期多数代码不需迁移”，但不等于已证明本仓库所有依赖、CGO 和各架构通过。版本提升不运行 `go fix` 全库、不 `go get -u ./...`，不顺手换 SQLite 驱动、Fiber、TLS 或 JSON 实现。

### O.3 必须验证的构建矩阵

Docker 路径是 CGO=0 的 Linux amd64/arm64；发布二进制路径是 Zig 0.11.0 配合 CGO=1 的 Linux amd64-musl、Linux arm64-musl、Windows amd64-gnu；另有 Android arm64 CGO=0。两条 Linux 构建路径都要验证，不能因为 Docker 成功就认为 CGO 发布包成功。当前 workflow 没有 macOS 构建目标，不把未存在的平台写成已覆盖。

重点验证 modernc SQLite/libc、reflect/unsafe 相关依赖、GORM 三数据库行为、WebSocket 收发、HTTP/TLS 和字体/媒体处理。Goja 本身纯 Go 不新增 cgo，但也不能消除 SealChat 既有 CGO 路径。先单独确认 Go 升级基线，再接 Runtime；发现既有测试编译失败应记录准确基线，不在这个任务里扫库修无关测试。

开发机需要安装/选择对应 toolchain。CI 和 Docker 使用同一补丁，避免一端 1.26.0、一端浮动到未知 patch。建议实施命令如下，均只在后续开发任务执行：

```sh
GOTOOLCHAIN=go1.26.11 go get github.com/dop251/goja@v0.0.0-20261203221755-2444fb574d84
```

```sh
GOTOOLCHAIN=go1.26.11 go mod tidy
```

```sh
GOTOOLCHAIN=go1.26.11 go test ./...
```

这些命令尚未在本轮执行。最终是否需要某个旧依赖的最小兼容更新，以实际编译失败为依据，不预先扩大升级范围。

## P. 必要安全边界与资源限制

### P.1 信任范围

本框架接受“世界管理员批准应用即可运行”的产品规则，不额外建立平台逐包审批。它仍意味着服务器运营者信任世界管理员的应用选择，世界管理员信任模板发布者的后续自动更新。权限限制可以缩小宿主暴露面，但不能把同进程 JS 引擎包装成可抵御任意恶意代码的硬多租户沙箱。

Goja 的中断、队列上限和 Host API 白名单可以处理常见死循环、错误和滥用；不提供每 VM 的可靠硬内存限额，也不能保证所有解释器缺陷或巨量内存分配不会影响主进程。不要用 recover 宣称能恢复进程 OOM。公开允许敌对用户上传无限制代码的托管平台需要更强的进程级隔离，那超出本轮“服务进程内置 Goja”的边界，不能悄悄改成 sidecar。生产运营文档必须明确这项残余风险。

### P.2 包与资源

在解压前后都限制条目数、单文件大小和累计解压大小，不只检查 ZIP 文件本身大小。拒绝绝对路径、盘符、UNC、反斜杠混淆、`..`、空字节、symlink、重复规范路径和大小写碰撞。Windows 与 Linux 都应得到同一验证结果。摘要在实际受限读取时计算，不能只依赖 ZIP header 声明。

公共索引仅接受 `frontend/**` 及平台自建库资源。`frontend/../backend/worker.js`、编码后的 traversal、猜测 packageHash 路径、HTTP Range 等都不能绕过该索引。完整 manifest 与 private archive 不提供匿名下载；导出包需要世界管理或平台模板管理权限，导出不包含真实 config/secrets/token。静态公开并不意味着业务数据公开。

托管 HTML 允许执行应用脚本，因此不能依赖一个名为 sanitize 的函数作为安全证明。当前 `api/channel_iform.go:931–940` 的 `sanitizeEmbedCode` 只做 trim 和大小检查；真正隔离来自 iframe、CSP、MessagePort 和服务端权限。新包入口及可单独导航的 HTML/SVG 都必须保持活动内容隔离。

### P.3 Host API、secret 与可见性

所有暴露给 JS 的对象都为有限 DTO 或显式函数，不直接绑定 `*gorm.DB`、模型实例的方法集、`*http.Client`、原始 socket、文件句柄、`*ChatContext`、Fiber Ctx 或 utils 全局配置。只读 ctx 不是授权凭证；授权使用宿主内部 execution record。backend 不提供 require、process、filesystem、任意 TCP、exec 或 Go reflection。

Goja 的 parser 还存在容易遗漏的隐式读取面：sourceMappingURL。安装编译使用带 `parser.WithDisableSourceMaps` 的 `goja.Parse` 后再 `CompileAST`；Runtime 同时设置该 parser option，覆盖运行中的动态解析。生产诊断不得让脚本指定任意本机文件或 URL 作为 sourcemap loader。仅关闭显式 fs Host API 不足以覆盖这一点。官方 API 和 parser 文档见 E2/E12。增加本机路径、HTTP 地址及无限输入伪 sourcemap 的负例。

前端的有效能力为 frontend 声明与世界批准的交集；后台为 backend 声明与世界批准的交集。不能把两端能力取并集再返回给浏览器。`secrets.read` 只允许 backend，配置界面只回传“已配置”状态；已有 secret 可更新或清除，不能通过普通 GET 恢复明文。secret V1 存在私有数据库字段，依赖现有数据库和备份访问控制；除非接入明确的服务器密钥管理，不宣称已加密存储。

获准读取 secret 的 backend 可以主动发送它，因此安全依赖批准的代码和网络目标；框架不能保证恶意应用绝不将自己的 secret 放进日志或响应。平台内置日志必须脱敏，应用日志做基本 secret 值遮蔽，但不将其当成完善的数据防泄漏系统。

storage 是实例共享命名空间，不是“每个用户私有变量”。若前端获得 storage.read，意味着可以读取其被授权的该实例文档。秘密谋位、私牌和第三方 API Key 不能放进所有客户端可读的共享状态；应由 backend 保留并通过按用户过滤的 RPC 返回，前端不获整个 namespace 的 storage.read。world scope 与 channel scope 都遵守这一规则。应用事件 payload 同样不能默认包含所有后台状态。

### P.4 网络访问与本地高性能服务

Goja 网络调用使用单独的受限 transport。验证 scheme、规范 host/port 和已批准目标后，解析地址并在实际 DialContext 对连接目标再次检查；重定向每跳重新验证。默认拒绝回环、私网、link-local、云 metadata、组播和非预期端口，限制 DNS/连接/TLS/响应总时长及 body 大小。不能只检查 URL 字符串而允许 DNS rebinding，不能无条件继承服务器代理环境变量绕过目标校验。

本地 LLM、Python/Java 服务的需求保留：平台部署配置可以为应用出站网络声明精确的 host/port 或受控网段例外，世界应用仍只能访问自己获准的目标。这是服务器网络边界配置，不是平台逐个批准应用的第二条审批链。世界管理员不能单凭安装 manifest 把整个内网开放给自己。现有 S3/MinIO 存储连接有自己的管理员配置，不受这个 JS egress 策略随意干扰。

第二轮实现的部署键为 `channelApp.networkAllow`（见 `config.yaml.example`），每项是 `host:port` 或 `CIDR:port`，只对完全匹配的目标地址与端口放行私网；未配置时所有私网目标都被拒绝。`channelApp.maxActiveRuntimes`、`channelApp.maxRuntimesPerWorld` 分别覆盖全局与每世界运行数上限，缺省 128/32。出站 HTTP 不读取 `HTTP(S)_PROXY` 环境变量。

Host 不转发 SealChat 用户 cookie、主登录 Authorization 或 External Gateway token 给业务外站。外站自己的 API key 由世界配置提供，headers 在服务器端构造。网络适配器同时限制并发、结果大小、socket 数和缓冲；不能仅有 JS 执行时间限制。

### P.5 资源上限与失败行为

全局 VM 活跃数、每世界运行数和任务在途数由管理员配置，有明确默认上限。达到上限时按需调用返回 RUNTIME_BUSY，不能淘汰一个仍在提交业务数据的实例以腾空间。队列满、执行超时、脚本异常、外网失败分别返回稳定错误；仅故障实例退避/停止，不清空其他实例或全局事件总线。

V1 是单 SealChat 进程内的运行时与订阅管理。现有 WS 分发本身也依赖进程内连接表；多个 SealChat 进程共享数据库并不自动构成单实例 Actor 集群。部署文档明确该限制，不在本任务中引入 Redis、leader election 或跨节点队列。

## Q. 向后兼容、自动更新与生命周期

### Q.1 兼容矩阵

| 既有能力 | 第一版处理 |
| --- | --- |
| 外部 URL iframe | 保留 URL 和原来源策略，不镜像，不自动归一化为托管包。 |
| 旧 inline HTML/srcdoc | 继续原路径；保存或显式转换时才发布托管包，保持旧资源解析语义。 |
| 上传单 HTML | 仍支持；新资源 Provider 负责可选托管，不要求作者改成 Vite 工程。 |
| builtin template filesystem/embed.FS | 保留现有 ref、资源路由及 fallback；通过新 Provider 增加缓存发布。 |
| platform template URL/HTML 与 overrides | 保留原解析；只有新增 PackageHash 的模板走包逻辑。 |
| WorldIFormBinding 旧共享显示 | 保留源频道引用、共享只读展示和旧频道 storage，不自动升级为 world app。 |
| `/channel-embed-sdk.js` 与 `SealChatEmbed.connect()` | 保留地址、全局入口和协议 v1；新 SDK 通过增量方法扩展。 |
| `iform.storage.*` / `iform.event.*` | 保留兼容 wrapper，旧 namespace key 不重写。 |
| ui-customization Channel Extension | 继续当前 scope、授权、TTL 和 Context，不吸收到 Channel App 管理体系。 |
| 附件/TTS/字体/音频存储 | 保留用途、配额、公共/私有读取和回退方式；新嵌入用途独立选择。 |
| 观察者/只读访问 | 不因为应用使用 Goja 就变成可写用户；前台写能力始终二次检查。 |

旧客户端可以忽略新增字段，但不能误把 app 实例作为空 URL 表单。新服务器输出新应用项时明确提供受管理的入口和 capability 状态；不支持 app 类型的旧客户端应隐藏或显示不支持，而不是发起旧 iform 写入到错误 namespace。常规浏览器随 UI 升级；公开旧 SDK 的现有方法仍需要回归。

### Q.2 自动更新的最小机制

模板/世界自上传包更新采用“验证完整包、发布完整公共树、短事务切换代码指针、通知实例换代”。模板 packageHash 是所有引用世界的代码来源；世界自上传使用自己的 packageHash。没有每个频道一份代码副本，配置、secret、token 和 namespace 不随更新复制或重置。

Manager 和前端 Host 接收 application.updated/现有 iform 快照扩展中的 generation 变化，取消旧租约并重建 runtime/iframe。漏掉通知的客户端在下次 RPC/上下文确认时因 generation 不符得到 CONTEXT_CHANGED，重新取得当前入口和 snapshot。不能仅更改模板数据库后指望所有常驻客户端自然刷新。

短暂保留旧公共 hash 是为了已加载页面的未完成 chunk 请求及清理宽限，不提供可选运行旧版本的产品能力。后端只接收当前 generation 请求，旧代码不能继续提交长期任务。新增 required config 未填写时，UI 自动更新，但 backend 标记 CONFIG_REQUIRED，管理员只补配置，不手动选择版本。未知 runtime/schema 或无法编译的包在发布前拒绝，不把坏包设为当前来源。

业务数据结构迁移 V1 由应用使用自己的 stateVersion 和幂等初始化完成，宿主不做任意 schema 自动转换。初始化只能在正常权限和预算内运行；复杂的跨世界批量迁移不属于本轮功能。

### Q.3 停用、归档与卸载

停用 worldApp 立即关闭其 Runtime、前台执行租约、外部 socket 和出站连接，拒绝 token，但保留配置和数据。世界归档及频道归档也应按持久状态拒绝新操作并取消相关运行。现有 WorldDelete 是归档行为，不追加不可恢复的数据删除。

显式卸载一个频道实例可以删除它自己的 namespace，不能删除共享 WorldApp 配置或其他实例。卸载世界应用是明确的世界管理操作，先停止全部引用，再清理其实例、存储和 token；公共资源仍按引用查询及宽限清理。永久删除某频道在现有 `ChannelPermanentDelete` 事务中清理频道 app 元数据与 storage，世界实例不受影响。卸载/删除后迟到的 I/O completion 通过 generation/execution 状态丢弃，不能重建已卸载实例。

## R. 推荐实施阶段

本方案分三轮，不拆成十几个相互依赖的小功能。第二、三轮在架构上属于同一个 Backend Runtime，第三轮仅补传输入口和完整验收，不建立另一套后端。各轮内部可按模型/服务、UI/工具、测试分别提交，但只在本轮验收成立后进入下一轮。

### R.1 第一轮：包、统一资源、SDK 与多人开发基础

完成 Package/Manifest、公共资源索引、Local/S3 发布、入口隔离、旧 HTML/模板适配、Three 库发布和真实多客户端 Dev Runtime。为了不在第二轮重新迁移，第一轮就落下 worldApp、实例逻辑 scope、批准能力和 app storage namespace 的最小模型，提供前端应用的世界批准及频道安装 UI；没有后台功能的前端包已经能完成导入、多人共享状态和导出。

包含 backend 的包可以校验文件结构并私有保存，但此阶段明确显示“服务端执行尚未启用”，不启动脚本，不颁发 backend.call 的有效能力。Goja 编译验收及正式 backend 包启用在第二轮完成。不得把空实现返回成功当作阶段交付。

独立验收是：无 backend 的多文件 ZIP 在 Local 与 S3/Gateway 模式可用，至少三个独立会话能操作同一状态并复现 CAS 冲突；旧 SDK、inline HTML、builtin、URL iframe 不退化。SDK 及 Dev Runtime 可无 UI 测试。

### R.2 第二轮：Go 1.26、Goja、前台 RPC 与统一后端合同

先将 Go 1.26 构建矩阵验证为独立工具链基线，再引入锁定 Goja。实现 Manager、Actor、执行预算、异步 Host API、world config/secrets、foreground lease、普通用户代发，以及同包 Node adapter 与 Goja 校验器。External handler 的注册合同、无用户 execution 类型和 Runtime 调度在这一轮实现，第三轮不再修改应用业务 API。

独立验收是：同一个 worker.js 在 Node 模拟与生产 Goja 中通过合同测试；A/B 两用户调用在异步等待、关闭、换频道、timer 交错后没有身份串线；后台无人触发的发送明确拒绝；自动更新保留数据且正确淘汰旧代次。

### R.3 第三轮：External Gateway 与完整集成

实现世界级单 token、REST 和 WS 入口及重置失效，全部接入第二轮同一个 Runtime。完善世界管理 UI、外部示例、多世界/多频道权限、S3 真浏览器测试、打包导入闭环和 Starter CI。验证自动升级、归档/卸载、私有资源隔离及跨平台产物。

独立验收是：外部 Python/Node 客户端和浏览器首帧认证都能访问对应应用；token 不能越世界/实例，也不能获得 executionUser；重置立即影响已有连接。官方模板从 dev/build/pack 到真实导入通过一套自动化用例。发布 npm、创建 GitHub 模板仓库和推送正式发行包需要单独授权，不属于自动验收命令。

## S. 精确文件、接口与迁移清单

以下新文件均为建议落点，尚不存在。实施者可以在同一职责范围内合并极小文件，但不能把表格中的 service 职责迁回 Fiber handler，或把 dev 工具塞进聊天主组件。凡标为现有的文件已在本轮读取或真实检索定位。

### S.1 第一轮文件

| 文件 | 性质 | 职责与主要调用关系 |
| --- | --- | --- |
| `model/embed_package.go`、`model/channel_app.go` | 新增 | 包记录、worldApp 配置根及受控 CRUD，不直接执行脚本。 |
| `model/iform.go`、`model/db.go` | 修改现有 | 模板 PackageHash、实例 scope/worldApp/asset 字段及增量建表；保留旧字段。 |
| `model/channel_extension.go`、`model/channel_iform_embed.go` | 修改现有 | app scope、typed storage owner、WorldID、现有 CAS/seq/TTL 算法的复用。 |
| `service/embed_package.go` | 新增 | ZIP/schema/路径/摘要校验，私有保存和完整发布事务边界。 |
| `service/embed_assets.go`、`service/embed_runtime_html.go` | 新增 | Manager 用途适配、公共树、入口 HTML/bootstrap/CSP 和 provider 选择。 |
| `service/channel_app.go` | 新增 | 世界批准、实例解析、所有权/来源绑定、有效包与能力、配置 DTO。 |
| `service/channel_extension_operations.go` | 新增 | API 和未来 Goja 共用的存储/事件操作；不依赖 Fiber。 |
| `service/channel_extension.go`、`service/channel_iform.go`、`service/channel_iform_template.go`、`service/channel_iform_storage_gc.go` | 修改现有 | 新 app authority、世界实例投射、模板包解析、TTL 反向 scope 与事件通知。 |
| `service/storage/types.go`、`manager.go`、`local.go`、`s3.go` | 修改现有 | 新 embed 用途、明确本地根、可选 CacheControl 和完整树严格发布；不改旧用途回退。 |
| `utils/config.go`、`api/admin_storage.go` | 修改现有 | 用途开关持久化、CORS/公开资源可用性检测结果；复用现有 S3 凭据。 |
| `api/embed_assets.go`、`api/channel_app.go` | 新增 | 资源/shell 路由、包上传/导出、世界应用和实例管理的 HTTP adapter。 |
| `api/api_bind.go`、`api/channel_iform.go`、`api/channel_iform_template.go`、`api/channel_iform_embed.go` | 修改现有 | 注册路由及鉴权顺序、保存 HTML 适配、共享操作调用和旧路径兼容。 |
| `api/channel_embed_sdk.go`、`api/embed/channel-embed-sdk.js` | 修改现有 | 保留公开 IIFE URL；后者只能由规范 SDK 源码生成，不手工双维护。 |
| `api/embed/channel-app-sdk.mjs` | 新增构建产物 | 新 ESM SDK；由构建脚本生成并按照仓库生成文件策略处理。 |
| `protocol/protocol.go` | 修改现有 | payload 增量 owner/world/generation 字段，保持旧事件名称和字段。 |
| `ui/src/types/iform.ts`、`ui/src/types/channelApp.ts` | 前者修改、后者新增 | 新 app DTO、配置/能力/运行状态，区分访问频道与持久 owner。 |
| `ui/src/bridge/channelEmbedProtocol.ts`、`channelEmbedSdk.ts`、`channelEmbedHost.ts`、`channelExtensionContext.ts`、`channelExtensionCapabilities.ts` | 修改现有 | 规范 SDK 兼容导出、opaque shell 握手、app owner 和 resync；不搬走整个 Context。 |
| `ui/src/components/iform/IFormEmbedFrame.vue`、`IFormDrawer.vue`、`ui/src/stores/iform.ts` | 修改现有 | 包导入、managed frame 分支、自动换代、既有窗口/缓存复用。 |
| `ui/src/features/channel-app/WorldChannelApps.vue`、`ChannelAppPackageImport.vue` | 新增 | 世界批准与配置入口、包信息和权限展示，频道只继承。 |
| `ui/src/views/world/WorldDetail.vue`、`ui/src/views/world/detail/WorldDetailModern.vue` | 修改现有 | 在“界面与扩展”接入管理面板及必要 deep link，不重写世界页面。 |
| `ui/src/views/admin/admin-settings-channel-embed-tools.vue`、`admin-settings-storage-optimization.vue` | 修改现有 | 平台模板包上传、新资源用途与 CDN 就绪状态。 |
| `ui/build/channelAppLibraries.ts`、`ui/vite.config.ts` | 前者新增、后者修改 | 从锁定依赖解析/发布 Three ESM 闭包；不复制 DiceArena 业务。 |
| `ui/package.json`、两份前端 lockfile、`Dockerfile`、两个 UI build workflow | 必要时修改现有 | 规范 SDK/库生成步骤接入现有 npm/Yarn 构建；只新增必要工作区依赖，不升级框架。 |

第一轮工具的精确落点建议如下，各目录单独 package.json，不修改聊天主 bundle 来承载模拟器：

```text
tools/channel-app/package.json
tools/channel-app/packages/sdk/src/protocol.ts
tools/channel-app/packages/sdk/src/types.ts
tools/channel-app/packages/sdk/src/frontend.ts
tools/channel-app/packages/sdk/src/backend.ts
tools/channel-app/packages/sdk/schema/manifest-v1.schema.json
tools/channel-app/packages/dev-runtime/src/server.ts
tools/channel-app/packages/dev-runtime/src/session.ts
tools/channel-app/packages/dev-runtime/src/storage.ts
tools/channel-app/packages/dev-runtime/src/scheduler.ts
tools/channel-app/packages/dev-host/src/App.vue
tools/channel-app/packages/dev-host/src/ClientPane.vue
tools/channel-app/packages/dev-host/src/ProtocolInspector.vue
tools/channel-app/packages/cli/src/build.ts
tools/channel-app/packages/cli/src/pack.ts
tools/channel-app/packages/cli/src/vitePlugin.ts
tools/channel-app/scripts/build-sdk.mjs
tools/channel-app/templates/basic/
```

第一轮数据库新增两个表、现有安装/模板/namespace 的可空兼容字段，不把旧数据转换为 app。包文件发布在事务外完成，只有完整包进入引用。现有 `model/schema_migration.go` 不必为“看起来完整”而修改；只有实际历史数据修复才登记新 key。

### S.2 第二轮文件

| 文件 | 性质 | 职责 |
| --- | --- | --- |
| `pkg/channelapp/contracts.go`、`runtime.go`、`loop.go`、`limits.go` | 新增 | 不依赖业务/数据库的 Goja 执行器、单 goroutine 调度、异步 execution tracker、completion、取消与预算。 |
| `service/channel_app_runtime.go`、`channel_app_host.go`、`channel_app_network.go` | 新增 | 实例生命周期、世界授权与 Host 绑定、SSRF/出站 I/O。 |
| `service/channel_app.go` | 扩展第一轮 | config/secrets 的读写和批准修订、generation、startup/subscription 索引。 |
| `api/channel_app_rpc.go`、`channel_app_foreground.go` | 新增 | 真实 WS 会话租约、异步 RPC 响应和窄消息动作适配器。 |
| `api/chat_websocket.go`、`api/chat_context.go` | 修改现有 | 新命令分派、真实连接关闭时取消租约；不重构其他命令或出站队列。 |
| `api/chat_api_message.go` | 极小修改现有 | 匿名请求提取命名类型、共享既有 handler 入口；保持整个消息行为链。 |
| `api/channel_iform_embed.go`、`api/api_bind.go` | 修改现有 | app scope 的消息来源校验、注册 Host 的进程内动作/通知回调。 |
| `service/world.go`、`service/channel.go`、`main.go` | 修改现有 | 归档/永久删除/退出的 Runtime 停止、租约撤销及精确清理，不改变既有删除语义。 |
| `go.mod`、`go.sum`、`Dockerfile`、`.github/workflows/auto-build.yml`、`.github/workflows/test-build-prerelease.yml` | 修改现有 | Go 1.26 补丁锁定、Goja 及必要传递依赖、真实构建矩阵。 |
| `tools/channel-app/packages/dev-runtime/src/backend.ts` | 新增 | Node 受控后台适配器，与生产同一业务 invocation 合同。 |
| `tools/channel-app/checker/main.go` | 新增 | 开发/CI 使用的 Goja 产物兼容校验入口，复用根 go.mod 与 pkg/channelapp。 |
| 第一轮 SDK、Context、WorldChannelApps、CLI build | 扩展 | backend.call、能力/配置诊断、前台取消、Goja 校验器调用和后端 HMR。 |

不引入 Goja Node 模块宿主，不新增生产进程，不在 service 中导入 api。消息动作接口定义于 service 或纯 contract 包，API 注入实现，保证依赖方向单向。world archive 的数据库变更成功后发布停止通知；不能在事务回滚后留下已错误清理的业务数据。

### S.3 第三轮文件

| 文件 | 性质 | 职责 |
| --- | --- | --- |
| `api/channel_app_external.go` | 新增 | 单 token REST/WS、首帧鉴权、限流、响应映射与关闭。 |
| `service/channel_app.go`、`channel_app_runtime.go` | 扩展 | token hash/revision、连接登记及重置失效；复用第二轮执行器。 |
| `api/channel_app.go`、`api/api_bind.go` | 扩展 | token 生成/重置的世界管理路由、外部路由注册，不使用普通用户登录中间件代替单 token。 |
| `ui/src/features/channel-app/WorldChannelApps.vue` | 扩展 | 一次展示/复制 token、重置、External 地址与状态，频道无副本。 |
| `tools/channel-app/examples/external-sync/`、`templates/basic/` | 新增/完善 | Python/Node 调用示例、浏览器 WS auth 首帧、完整包示例。 |
| `tools/channel-app/scripts/verify-starter.mjs` | 新增 | 从干净 starter 目录执行 dev/test/build/pack 并验证包内容。 |
| `.github/workflows/channel-app-test.yml` | 新增 | SDK 合同、多客户端浏览器、Goja verifier、Local/S3、starter 构建验收；无发布凭据。 |
| 本文及开发者 README | 更新 | 记录实际命令、兼容版本和运行限制，不声称尚未运行的检查通过。 |

### S.4 新接口合同与旧链路关系

| 拟定接口 | 输入/输出要点 | 鉴权与调用方 |
| --- | --- | --- |
| `POST /api/v1/worlds/:worldId/channel-apps/import` | multipart ZIP；返回 worldAppId、packageHash、申请能力与校验结果 | 世界管理员；Package→WorldApp，不自动越权启用。 |
| `GET/PATCH /api/v1/worlds/:worldId/channel-apps/:worldAppId` | 公共配置、批准能力、enabled；secret 只写且读为状态 | 世界管理员，不能修改所属世界/来源为任意实例。 |
| `POST /api/v1/worlds/:worldId/channel-apps/:worldAppId/instances` | scope、可选 channelId、展示配置；返回复用的 iform 实例 | world scope 为世界管理员；channel scope 复用频道管理权限并检查已有世界批准。 |
| `POST /api/v1/worlds/:worldId/channel-apps/:worldAppId/update` | 新 ZIP 或已授权模板来源更新；自动替换代码 | 既有来源管理者/世界管理员，保留配置与实例。 |
| `POST /api/v1/worlds/:worldId/channel-apps/:worldAppId/token/reset` | 无客户端指定 token；返回一次明文与 revision | 世界管理员；旧连接同步失效。 |
| `GET /api/v1/worlds/:worldId/channel-apps/:worldAppId/export` | 返回构建包 ZIP，不含部署配置/secret/token | 世界管理员。 |
| `DELETE /api/v1/worlds/:worldId/channel-apps/:worldAppId` | 明确卸载世界应用及其实例 | 世界管理员；不是归档世界的隐式动作。 |
| `GET /api/v1/embed-runtime/:publicHash/frontend/*` | 受管理 HTML/bootstrap、隔离响应头 | 只提供公共应用代码；业务 handshake 另行授权。 |
| `GET/HEAD /api/v1/embed-assets/:publicHash/frontend/*` | 索引内公开资源、MIME、ETag、Range | 无业务登录凭据；路由必须在普通全局 auth 中间件前注册。 |
| `channel.extension.session.open/close` | instanceId、浏览器会话关联、generation；服务端租约结果 | 现有已鉴权 WS；身份不取请求 userId。 |
| `channel.extension.backend.call` | lease、method、params、requestId、contextVersion | 现有 WS echo/异步响应；返回 result 或稳定错误。 |
| `channel.extension.storage.* / events.*` | 保持命令，新增 app scope/可选 owner 描述 | 旧 adapter 与共享 service；不新增平行 storage 协议。 |
| `/api/v1/channel-apps/:worldAppId/instances/:instanceId/external/*` | 已注册 REST/WS handler 的有限 DTO | 世界-app 单 token；executionUser 始终为空。 |

这些路径是拟定新接口，不是现有已可调用 API。管理接口应使用项目既有 JSON 包装和错误映射，不新发明一套管理层返回 envelope。平台模板上传沿现有 admin channel-embed-tools 模板管理路径扩展，仍使用平台管理员权限；世界安装不依赖平台管理员批准。

### S.5 测试的精确落点

现有 `service/channel_extension_test.go`、`model/channel_extension_test.go` 和 `ui/scripts/channel-extension-context.test.cjs` 保留并扩充回归。新测试建议为 `model/channel_app_test.go`、`model/channel_app_storage_test.go`、`service/embed_package_test.go`、`service/embed_assets_test.go`、`service/channel_app_test.go`、`service/channel_app_runtime_test.go`、`service/channel_app_network_test.go`、`service/storage/embed_assets_test.go`、`api/channel_app_test.go`、`api/channel_app_rpc_test.go`、`api/channel_app_foreground_test.go`、`api/channel_app_external_test.go`，以及 `pkg/channelapp/runtime_test.go`、`loop_test.go`。

前端新增 `ui/scripts/channel-app-frame.test.mjs` 验证真实 iframe/SDK，工具链测试放在 `tools/channel-app/tests/contract.test.ts`、`multiplayer.test.ts`、`backend-parity.test.ts`、`browser.spec.ts`、`pack.test.ts`。测试使用的 ZIP/JSON/脚本 fixture 放在各测试包自己的 testdata 或 tools fixtures；不能把 `.cache`、实际用户附件或本机业务数据库当成可提交 fixture。实际新增前再次检查目录 AGENTS 和 `.gitignore`。

## T. 测试、验收与基线记录

### T.1 功能和边界矩阵

| 编号 | 场景 | 必须观察到的结果 |
| --- | --- | --- |
| PKG-01 | Vue/Vite 多文件包，嵌套 CSS、动态 chunk、字体、GLB/HDR | Local、CDN 和 Gateway 中正常加载，模块图没有 Blob/错误 base。 |
| PKG-02 | 两世界和多频道导入相同 frontend，不同 backend | publicHash 去重复用；后端、配置、storage 不混用。 |
| PKG-03 | `../`、绝对路径、symlink、大小写重复、压缩膨胀、伪 hash | 服务端拒绝，无越界文件、半成品引用或不受控内存增长。 |
| PKG-04 | 请求 backend、完整 manifest、private archive、编码 traversal | 公共接口无法取得；经授权导出仍不包含真实配置/secret/token。 |
| AST-01 | S3 上传某个 chunk 故障，Manager 可回退本地 | 该版本整体选择完整可用树，不出现 HTML 指向缺失 CDN 文件。 |
| AST-02 | CDN 缺 CORS、错误 MIME、404 或不同 PublicBaseURL | 平台诊断明确，应用可切 Gateway；不让作者修改 manifest/cors。 |
| AST-03 | JavaScript、字体、纹理与 fetch(JSON) 的 opaque iframe 请求 | 无用户凭据，资源正确读入；不是只测一张 img 标签成功。 |
| AST-04 | HEAD、Range、ETag、304、更新新 hash | 状态/header 正确，旧 immutable 文件不被覆写，无需 purge。 |
| AST-05 | 删除一个引用，仍有其他世界使用相同 hash | 共享资源不被清理；最后引用移除且宽限结束后才回收。 |
| EMB-01 | 旧 URL、inline HTML、上传 HTML、builtin FS/fallback、平台 override | 原窗口行为、媒体、SDK、相对路径和旧 namespace 不回退。 |
| EMB-02 | 主站同源 URL 的不可信 HTML 单独打开及 iframe 打开 | 不能读取主站 storage/parent DOM/token，伪造 null-origin 消息不能握手。 |
| SDK-01 | TS SDK 与原 `/channel-embed-sdk.js` IIFE 连接真实 Host | 旧方法及错误一致，新 backend.call 不破坏旧 10 秒请求行为。 |
| MUL-01 | 3 个真实 iframe，不同用户/角色，共享 channel app | 各自上下文独立，同一份状态实时收敛，刷新一端不清空其他端。 |
| MUL-02 | A/B 读取同 revision 后 barrier 并发写 | 一个成功，一个 REVISION_CONFLICT；三个数据库结果一致。 |
| MUL-03 | 重复通知、丢 seq、迟到 snapshot、切频道后旧响应 | 重复不重放；seq 缺口恢复；状态不倒退；旧上下文结果丢弃。 |
| SCP-01 | world 实例被两频道访问，channel 实例各两份 | 世界状态共享、频道状态隔离；VM 回收或调度不改变业务 owner。 |
| SCP-02 | 无自然频道的 world timer 访问频道 API | CHANNEL_CONTEXT_REQUIRED，不使用“最后活动频道”。 |
| AUT-01 | 非世界管理员批准/改 secret，频道管理员扩大 caps | 被拒绝；频道配置无副本，前台有效 caps 不含后台独有能力。 |
| ID-01 | 用户 A 的 foreground RPC 经 await 后发送 | 消息作者及合法角色是 A，仍走原权限/骰子/广播/附件/幂等链。 |
| ID-02 | A 等待 I/O 时 B 调用、A 关闭/切频道/被禁用权限 | 不发生 A/B 串线；租约失效后不能代发，B 不继承 A 状态。 |
| ID-03 | message actor=A、timer 由 A 注册、External payload userId=A | 都无 executionUser，messages.send 返回 USER_CONTEXT_REQUIRED。 |
| ID-04 | guest/observer、无发言权限、非法角色/变体、过期 generation | 与普通聊天限制一致；不因服务端脚本运行而越权。 |
| RT-01 | JS 死循环、Promise 不完成、队列满、阻塞/超时网络 | 有限时间退出或拒绝；Host I/O 可取消，其他实例与聊天连接存活。 |
| RT-02 | timer/socket、onStart、空闲回收、进程退出 | 正确激活/保活/取消，数据库关闭前停止，不残留旧代次 callback。 |
| RT-03 | 同一 worker.js 在 Node 与 Goja 的合同 fixture | RPC、Promise、异常、权限、timer 和 JSON 边界一致；Node 专有依赖在 pack 拒绝。 |
| RT-04 | A 的已结束 Promise 被 B resolve，或 timer resolve 前台等待 | continuation 不继承 B；过期 A 无代发权；活跃前台等待可恢复原租约。 |
| RT-05 | sourceMappingURL 指向本机文件、HTTP、巨大输入 | 编译/动态解析均不触发宿主 sourcemap 读取；校验器与生产相同。 |
| NET-01 | DNS 变更、重定向私网、metadata、任意 proxy、响应超量 | 受限 transport 拒绝，错误不暴露密钥或内网响应。 |
| NET-02 | 平台明确允许的本地 LLM 地址与未允许旁路 | 指定 host/port 可访问，其余内网仍拒绝；不破坏 S3 MinIO。 |
| EXT-01 | REST Bearer、服务端 WS header、浏览器 WS 首帧 | 同一个 token 生效，未鉴权 frame 不入 Runtime，token 不进 URL。 |
| EXT-02 | token A 访问世界 B、错误 instance/目标 channel | 无论脚本是否声明 handler 均拒绝，不泄漏其他世界配置。 |
| EXT-03 | token 重置时已有 socket/排队 RPC | 旧连接关闭，未开始/后续操作拒绝；不伪称已提交副作用被回滚。 |
| UPD-01 | 模板自动更新，前端持有旧页面/后台正在等待 | 切新 generation，取消或有限排空旧执行；实例/config/secret/token/storage 保留。 |
| UPD-02 | 自动更新新增能力或 required 配置 | 不自动越权；提示缺权限/配置，坏包不发布，无复杂旧版本 UI。 |
| DEL-01 | world 归档、channel 归档、实例卸载、channel 永久删除 | 归档只停用且保留数据；显式删除仅清理正确 owner，不误删世界实例。 |
| DEV-01 | 干净 Starter 执行 dev/test/build/pack/真实导入 | 无生产账号、CORS/S3 手工配置；包中无 node_modules/.env/secret。 |
| BLD-01 | Go/Docker/CGO/Zig/Android 与 npm/Yarn 构建矩阵 | O.3 中实际目标通过，未验证目标明确列出；不以单机编译代替。 |

### T.2 自动化层级与命令

先运行窄范围 model/service/API 单元测试，再运行真实数据库、Local/S3 HTTP 和浏览器集成。所有新增脚本必须在 package.json 中注册或给出实际可运行入口，不能在报告中写一个不存在的 npm test 脚本。下列工具链命令是实施时必须建立的合同；本轮不执行它们。

第一轮 Go 测试建议命令：

```sh
go test ./model ./service ./service/storage ./api -run 'ChannelApp|EmbedPackage|EmbedAsset|ChannelExtension' -count=1
```

现有前端桥回归：

```sh
cd ui && node scripts/channel-extension-context.test.cjs
```

主前端类型和生产构建：

```sh
cd ui && npm run type-check && npm run build
```

工具 workspace 的 headless 与浏览器验收入口：

```sh
npm --prefix tools/channel-app run test
```

```sh
npm --prefix tools/channel-app run test:browser
```

第二轮核心与消息租约检查：

```sh
go test ./pkg/channelapp ./service ./api -run 'ChannelApp|ChannelExtension|Foreground' -count=1
```

第三轮外部入口和网络限制：

```sh
go test ./service ./api -run 'ChannelAppExternal|ChannelAppToken|ChannelAppNetwork' -count=1
```

在支持 race 的环境再执行 `go test -race ./pkg/channelapp`，以及新增 runtime/service 并发测试。跨平台编译遵循现有 workflow 的 GOOS/GOARCH/CGO/Zig 参数，不用本机 Windows 的默认工具链冒充 Linux 镜像验证。Docker 验证执行 build，不 push；没有 Docker/对应编译器时记录缺失环境，不将它计为通过。

S3 测试使用测试专用 bucket/prefix 与受控 HTTP/CDN fixture，覆盖正确和缺失 CORS、MIME、部分上传失败。不得修改生产 bucket 的 CORS 或策略。数据库集成分别连接临时 SQLite、MySQL 和 PostgreSQL，跑相同 CAS/世界 owner/卸载用例；仅 SQLite 通过时必须标注其他两种未验证。

针对所有测试必须报告实际执行的测试数量和失败原因。Go 的 -run 未匹配到测试、脚本直接退出 0、浏览器用例被 skip，都不能计为功能通过。若当前仓库已有无关编译失败，保留日志和基线，不能为达到“全绿”顺手修复本任务外的业务。

### T.3 本轮已执行与未执行

**第一轮工作区复验（2026-12-08，stable-dev，HEAD `2ec25ced8`）**。下段原调查记录指设计阶段，不是实施后的测试结果。接手时模型、API、UI、工具、SDK 产物和测试已在工作区；`go.mod` 的 1.26.11、Docker/CI、`doc/theater-replay.md` 等也已存在。本次不升级工具链、不运行 Goja、不提交或推送。`ui/components.d.ts` 起始为修改状态，生产构建后与 HEAD 一致；没有手工编辑它。

| 实施/复核文件 | 两端核对结果 |
| --- | --- |
| `model/{channel_app,embed_package,channel_iform_embed}.go`、`service/{channel_app,channel_extension}.go`、`api/channel_iform_embed.go` | 安装沿用 iform ID；WS 解析访问频道和持久实例；存储事务核对实际 world/channel owner。世界事件按接收频道投递，保持相同事件 ID 和 seq。app 元数据投递也复核 `storage.read`，旧 scope 与别名保留。 |
| `service/{embed_package,embed_assets,embed_runtime_html}.go`、`api/embed_assets.go`、`service/storage/local.go` | 新 shell 路径含 publicHash 和 packageHash：前者寻址公共树，后者选择确切 manifest；旧入口仍可读。私有 archive 不进公共索引；Windows embed 路径按平台分隔符识别。严格 S3 上传不逐件回退；CDN 逐文件核验匿名 GET、CORS、MIME、摘要，失败整树用 Gateway。 |
| `ui/src/components/iform/{IFormDrawer,IFormEmbedFrame}.vue`、`ui/src/stores/iform.ts`、`api/channel_iform*.go`、`service/channel_iform*.go` | 旧创建/更新继续通过 store、API、模板 resolver；managed iframe 独立于 URL 和 srcdoc 分支。 |
| `tools/channel-app/packages/{sdk,dev-runtime,dev-host,cli}`、`scripts/build-sdk.mjs`（工具目录内）、`api/embed/{channel-embed-sdk.js,channel-app-sdk.mjs}`、`ui/build/channelAppLibraries.ts` | 同一 SDK 源生成 IIFE/ESM，两份均通过新鲜度检查。Dev Runtime 不依赖 UI，三个 iframe 经各自 session 操作同一份状态；Three 锁定 0.185.1，不传递父窗口骰子实例。 |
| `model/channel_app_test.go`、`api/channel_app_test.go`、`service/embed_assets_test.go`、`tools/channel-app/tests/{devhost.browser.test.ts,resource-probe.mjs}` | 增补错误 owner/卸载后写入、同公共树不同 manifest、单个 chunk MIME 错误，以及 Dev Host 和真实 Go Gateway 的浏览器资源测试。 |

T.2 第一轮命令均已执行。Go 计独立顶层测试，不把 `t.Run` 子项重复计数：

- 标准四包 `go test` **失败**。`model` 3、`service/storage` 2 通过；`service` 因 `visualMediaTestRunner`、`worldClueTestUsers` 等现有测试符号重复而未编译，`api` 因小剧场测试缺少 `initTheaterAPITest` 等而未编译。未改这些测试。
- 补充隔离运行：Windows Go 将各包全部生产 `.go` 与专项测试文件一起编译，`service` 22/22、`api` 11/11 通过，含 starter build/pack/真实导入、SQLite owner/CAS、S3 HTTP fixture、Gateway 和 Chrome。连同标准命令中两包共 **38 个顶层通过**。WSL 单独跑 service 时，starter 因共享目录内的 Windows 原生 Node 依赖无法打包；同一用例在 Windows 通过。
- 工具 `test` 12/12；`test:browser` 七个子场景加一个父测试，共 8/8、零跳过。三个真实 opaque iframe 跨频道共享世界状态，测试 CAS、缺口、只读、重连和切频道。生产 Gateway 另用真实 Chrome 加载 ZIP 内 ESM、`FontFace`、`fetch`，上传 WebGL 纹理并读回 `[255,0,0,255]`，父页面确认发送方 origin 为 `null`。不是凭图片可见判定通过。
- 旧桥脚本运行通过一次；主 UI `npm run type-check` 和 `npm run build` 均通过。`git diff --check` 通过。本地测试文件受忽略规则影响，未强制暂存；勿把忽略文件当成已随 Git 分发。
- 未验证 MySQL/PostgreSQL、真实云 bucket/CDN、其他浏览器和 Docker/CGO/Android 发布矩阵。第二轮前应处理或明确接受整包测试基线，补数据库并发/卸载及部署环境端到端证据，明确把忽略的专项测试纳入可复现交付的方法。不能用工作区已存在的 Go 版本变动代替第二轮工具链验收。

本轮执行的是 git 状态/文件/符号检索、指定源码读取、适用 AGENTS 阅读、`go version`、上游官方版本与浏览器规则核查，以及文档编写。未执行 `go test`、`npm run build`、Docker build、Goja 实际运行、S3 实际上传或多数据库迁移。本文给出的是带源码证据的实施设计及验收合同，而非这些功能已经跑通的证明。

## 设计冲突与最小替代方案

| 冲突 | 源码或外部证据 | 影响与本设计决策 |
| --- | --- | --- |
| 世界共享 iform 等于世界 backend | `WorldIFormBindingModel`、`service/channel_iform.go`；storage 仍按请求 channel | 保留旧共享显示，新 app 显式引入 WorldID/owner，绝不自动合并旧数据。 |
| 平台/世界/频道模型完全现成 | 现有 iform 必须有源 ChannelID，配置是表单/模板覆盖 | 增加 WorldApp 配置根和明确世界实例，不为每个频道复制配置；旧 UI 覆盖仅限展示。 |
| 忽略 Origin 就能同时兼容主站和 CDN | iframe sandbox 及 ES Module/fetch 浏览器规则，E4–E6 | 应用作者无感，但平台必须做隔离、source/nonce 和 CORS/Gateway；不关闭这些边界。 |
| 现有 S3 上传即可完整发布前端包 | Manager 逐文件回退、无 CacheControl、PublicURL 不保证 CORS | 使用完整树的发布状态、元数据和 readiness，失败整树走 Gateway，不新建 S3 client。 |
| Goja 可直接调用已有 CreateMessage service | 主要流程仍在 `api/chat_api_message.go:2057–2841` | 强类型前台动作 Port 在 API 层复用真实 handler；不绕过流程或大规模下沉重写。 |
| 串行 goroutine 自动保证异步用户身份 | Goja Promise/async 会跨执行片段，E2 | 使用内置 AsyncContextTracker 与失效租约；单线程本身不是授权上下文。 |
| 不开放 fs 就没有宿主文件读取 | Goja parser 的 sourcemap 加载选项，E12 | 禁用生产 sourcemap 外部加载；编译和运行动态解析都覆盖。 |
| 自动合并 Runtime 可以共享一个 JS heap | VM 全局对象、handler/timer 与可变状态并非 namespace 隔离 | 共享编译缓存和调度资源，不共享业务 heap；逻辑 scope 不随负载改变。 |
| 自动升级意味着自动授予新能力 | 世界批准能力和包声明是不同授权来源 | 自动换代码，新增能力保持拒绝并提示世界管理员；不新增人工版本选择。 |
| 单 token 可以直接当任何用户发消息 | 现有 WS 用户与 channel/readonly 是真实身份来源 | 外部 token 只代表 worldApp；没有 foreground execution，用户行为 API 拒绝。 |
| 所有 WS 客户端都能设置 Authorization | 浏览器 WebSocket 构造器只接受 URL/协议，E3 | 服务端客户端用 header；浏览器用限时首帧认证，仍然同一 token。 |
| “删除世界”意味着物理删除 app/data | `service/world.go:907–972` 实际归档 | 归档只停止/拒绝访问，保留记录；显式卸载和永久清理再删除。 |
| Node 本地成功即可保证 Goja 成功 | 两种引擎/宿主能力并不相同，E1/E7 | 同一构建产物加精确 Goja 校验及合同测试，不让开发机 Node 能力泄漏。 |
| 世界管理员批准即可获得强敌对代码隔离 | 同进程 Goja 无硬 VM 内存配额，Interrupt 不强杀 native Go，E2 | 保留产品批准方式，明确运营信任与残余风险；不偷偷引入 sidecar。 |

这些取舍都保留用户已确认的产品目标：用户只开发业务、世界配置一次、自动升级、可代当前用户、内置 Goja 和 S3 资源加速。必须由实现承担的边界不能因为开发者无感而被省略。

## 外部核查依据

核查日期均为 2026-12-08。源码事实以本文件开头的 SealChat commit 和 A 节具体路径为准；以下来源只用于引擎、浏览器、构建工具和官方版本约束，不替代项目源码。锁定 commit 的内容优先于浮动 README。

| 编号 | 一手来源 | 本文使用范围 |
| --- | --- | --- |
| E1 | [Goja README，锁定 commit](https://github.com/dop251/goja/blob/2444fb574d842247213fd3fa3a5025360dfb6b64/README.md) | 纯 Go、JS 宿主边界、Runtime 单 goroutine。 |
| E2 | [Goja API，锁定 pseudo-version](https://pkg.go.dev/github.com/dop251/goja@v0.0.0-20261203221755-2444fb574d84) | Program、Promise、Interrupt、AsyncContextTracker、parser 选项的实际合同。 |
| E3 | [MDN WebSocket 构造器](https://developer.mozilla.org/en-US/docs/Web/API/WebSocket/WebSocket) | 浏览器 WS 的 URL/protocol 参数边界，不提供任意 header 参数。 |
| E4 | [Vite Production Build](https://vite.dev/guide/build) | relative base、多文件构建与静态资源解析。项目实际 Vite 版本仍以锁文件为准。 |
| E5 | [MDN iframe](https://developer.mozilla.org/en-US/docs/Web/HTML/Reference/Elements/iframe) | sandbox、opaque origin 与同源脚本隔离风险。 |
| E6 | [AWS S3 CORS](https://docs.aws.amazon.com/AmazonS3/latest/userguide/cors.html) | 浏览器跨域读取与 bucket 权限是不同配置。 |
| E7 | [Node vm 官方文档](https://nodejs.org/api/vm.html) | vm 不是恶意代码安全隔离机制。 |
| E8 | [Go Release History](https://go.dev/doc/devel/release) | 本轮可见 1.26.11 及发布日期。 |
| E9 | [Go 1.26 Release Notes](https://go.dev/doc/go1.26) | 兼容承诺与工具链回归依据，不代替本项目验证。 |
| E10 | [Docker 官方 Golang 镜像清单](https://github.com/docker-library/official-images/blob/master/library/golang) | 已核实 1.26.11-bookworm 及支持架构；实施时可进一步固定 digest。 |
| E11 | [Goja go.mod，锁定 commit](https://github.com/dop251/goja/blob/2444fb574d842247213fd3fa3a5025360dfb6b64/go.mod) | go 1.26.0 最低要求和必要传递依赖。 |
| E12 | [Goja parser API](https://pkg.go.dev/github.com/dop251/goja/parser) | WithDisableSourceMaps 和受控解析选项。 |

## U. 后续实施任务命令

以下六段分别面向 Codex 和 GPT Pro，可直接作为后续任务输入。它们是实施指令，不是本轮已经执行的动作。执行前必须重新读取当前源码和全部适用 AGENTS；若新 HEAD 与本文不同，以真实调用链校正落点，保留产品语义并报告差异。

### U.1 Codex：第一轮

```text
在当前 stable-dev 工作区实施 doc/channel-app-framework.md 的第一轮，范围为 R.1、S.1 和相应 T 验收项。先读根目录、api/service/model/service/storage/ui 及涉及子目录 AGENTS.md，记录现有 git status，保留所有既有未提交改动，尤其不要清理或混入 doc/theater-replay.md。不要提交或推送。

目标：将现有 ChannelIForm 演进为多文件 frontend ZIP 的可导入运行环境，统一 Local/S3 公共资源和 managed shell，完成真实多人 Dev Runtime、SDK 规范源码与 dev/build/pack 基础。第一轮就落下 worldApp 配置根、world/channel instance 所有权和 app storage owner，不先做频道副本再等待第二轮迁移。

允许修改 S.1 列出的既有文件并新增该节模型、service/API/UI/tools/test 文件。必须复用 ChannelIFormModel.ID、模板 resolver、ResolveChannelExtensionScope 的旧分支、现有 extension storage 两表、seq/revision/TTL、现有 WS 分发和 service/storage.Manager；只新增 EmbedPackage、WorldChannelApp 两类表。后台 worker.js 只能私有保存并显示尚未启用，不运行脚本、不授予虚假 backend.call 能力。本轮不引入 Goja、不升级 Go，不改消息创建业务。

保护边界：旧 URL iframe 不镜像；旧 srcdoc、builtin fallback、平台 overrides、公开 IIFE SDK 和 iform.* 别名必须继续工作。新应用 iframe 不得取得主站同源权限；S3 不成为应用业务 Origin；CDN 不就绪时平台选择 Gateway，不要求作者配置 CORS。公开索引仅含 frontend，拒绝 backend/manifest/secret 路径。处理 Manager 逐文件回退和完整树发布，不重造 S3 client，不改变附件/TTS 的公共私有策略。Three 使用当前锁定依赖，不改骰子业务。

多人 Dev Runtime 必须独立于 UI，至少 3 个真实 iframe/session 共享服务端状态，有用户角色权限、CAS、seq 缺口、迟到 snapshot、断线/切频道。所有模拟客户端使用真实 SDK 协议，不能分别造假 storage。工具依赖与生成 SDK 在构建中显式接入 npm/Yarn；不得手工维护第二份 SDK。

必须执行并报告实际测试数量：go test ./model ./service ./service/storage ./api -run 'ChannelApp|EmbedPackage|EmbedAsset|ChannelExtension' -count=1；cd ui && node scripts/channel-extension-context.test.cjs；cd ui && npm run type-check && npm run build；建立并执行 npm --prefix tools/channel-app run test 和 test:browser。用隔离 S3/HTTP fixture 验证缺 CORS、错误 MIME、部分上传失败和私有路径拒绝；验证旧 HTML/builtin/URL。MySQL/PostgreSQL 或真实浏览器环境不可用时明确列出，不记作通过。

结束前审阅差异和未跟踪文件，只修本轮引入的问题，更新本文实施状态。禁止顺手重构 chat.vue、整个消息链、附件、安全认证、UI 自定义、小剧场和发布流水线；测试文件被忽略时遵守 AGENTS，不擅自强制加入。
```

### U.2 Codex：第二轮

```text
在第一轮已验收的基础上实施 doc/channel-app-framework.md 的 R.2/S.2，不重新设计 ZIP、worldApp、scope 或资源系统。先读适用 AGENTS、当前第一轮代码和 git status，保留无关变更；不提交、不推送。

先独立验证 Go 工具链基线：按 O 节核实当前 1.26 最新补丁，固定 go.mod、Docker 与 CI 使用同一补丁，精确引入已核验的 Goja commit/pseudo-version；只允许必要传递依赖变化。保留既有 Zig 0.11.0 和 CGO 矩阵，出现实际不兼容再做最小处理，不 go get -u ./...、不全库 go fix、不升级业务框架。

实现 pkg/channelapp 的单 goroutine VM/event loop、有限并发挂起 invocation、Promise completion、Goja AsyncContextTracker、timer/socket、timeout/Interrupt 与 generation 关闭；本地 Node adapter 用同一 worker.js 和对应执行上下文语义。编译及 Runtime 动态解析都禁用不可信 sourceMappingURL 加载。生产不导入完整 goja_nodejs，不启动 Node/sidecar，不通过本机 HTTP/WS 调自己。

Host 的 storage/events 复用第一轮 service 操作及已有 CAS/seq。config/secret/approved caps 只读世界根，前后台能力分别取交集；network 受目标/DNS/实际拨号/重定向限制，提供平台精确内网例外。复用现有 Embed session 和聊天 WS，新增服务端 session.open/close 及 backend.call；不能阻塞 WS 读循环等 JS 完成。

用户代发只接受绑定真实连接的 foreground execution lease。api/channel_app_foreground.go 注入窄 ForegroundActionPort，api/chat_api_message.go 只提取请求命名类型并复用原完整 apiMessageCreate，不复制或绕过角色、发送权限、幂等、骰子、广播、附件和通知链。后台 timer、message actor、External handler 没有 executionUser，直接 USER_CONTEXT_REQUIRED；不得冒用安装者/管理员，不新增 bot。验证 A 的已结束 Promise 被 B resolve、A/B await 交错、关闭/切频道/权限撤销后无法串身份。

本轮同时实现 external.rest/ws 的注册合同、无用户 execution 和调度接口，但公网 token/Gateway adapter 留第三轮，禁止建立平行后端。自动更新保留 identity/config/secret/token/storage，旧 generation 清理。世界删除现为归档，停止访问但不物理清数据；main shutdown 在数据库关闭前停止 Runtime。

允许范围为 S.2 加必要第一轮合同/测试更新。必须执行 go test ./pkg/channelapp ./service ./api -run 'ChannelApp|ChannelExtension|Foreground' -count=1、工具 backend-parity 测试、既有桥测试、前端 type-check/build；支持时执行 go test -race ./pkg/channelapp。按 O.3 验证 Linux Docker CGO=0、Zig Linux/Windows CGO=1、Android CGO=0，并尝试 go test ./...，分别报告基线失败与本轮失败。不得为全绿修无关业务或伪造通过。
```

### U.3 Codex：第三轮

```text
在前两轮已验收的实现上完成 doc/channel-app-framework.md 的 R.3/S.3/K/T。先读 AGENTS、实际 Runtime/权限/资源实现及工作区状态，保留无关变更；不发布 npm、镜像或 GitHub 仓库，不提交/推送。

仅为已有 Backend Runtime 添加 External REST/WS adapter，不另建业务服务。每个 worldApp 一份随机 token，数据库只存 hash/revision，重置时旧 token、已建 socket、未开始请求及后续 Host 操作失效。REST Bearer、服务端 WS header、浏览器限时首帧认证共用一个 token；token 不进 URL，不引入 OAuth 或频道 token。

API 校验 worldApp/instance/目标频道归属及已批准 external 能力，所有外部执行的 executionUser 均为空。只路由到已注册 method/path，脚本只得到有限 DTO，不取得 Fiber、原始 socket 或任意主站响应头。限流、消息大小、deadline、队列及错误使用同一 Runtime 约定。token 不能绕到 messages.send 用户身份。

修改范围为 S.3、世界应用 UI 和必要的既有 Runtime/fixture；不得重新定义 manifest、scope、storage、身份模型，不复制 S3 client/WS dispatcher。完善 starter 示例、模板 CI、Node/Python 外部示例、浏览器测试和 Local/S3 双模式。运行 token 重置、跨世界/频道、后台拒绝、自动更新保留数据、世界归档、频道永久删除、共享资源去重及传统 HTML/embed 回归。

必须执行 go test ./service ./api -run 'ChannelAppExternal|ChannelAppToken|ChannelAppNetwork' -count=1，前两轮回归与 go test ./...，主 UI type-check/build，tools/channel-app 的 test、test:browser、backend-parity 和 starter dev/build/pack/导入闭环；S3 只用隔离测试 bucket，不修改生产配置。报告实际数量、跳过环境、残余风险和最终差异。禁止顺手重构消息、TTS、小剧场、认证或发布流程。
```

### U.4 GPT Pro：第一轮实现与架构核验

```text
读取 doc/channel-app-framework.md，并以当前 stable-dev 真实源码重新核实第一轮依赖，再直接实现 R.1/S.1；不要停留在再次头脑风暴。遵守所有适用 AGENTS，先记录并保留现有未提交改动，不提交、不推送。

先验证三条现有链路：IFormDrawer→iform store→ChannelIForm API/模板 resolver；SDK→Context→channel.extension WS→授权→既有 storage；Manager→Local/S3 的实际上传返回位置。实现最小 EmbedPackage/WorldApp 记录、复用 iform instance、world/channel owner、公共文件树和隔离 managed shell，保留旧协议/模板/URL/srcdoc。S3 只负责公开 frontend，完整树失败走平台 Gateway；不要用关闭 Origin/sandbox 或公开 backend 来解决兼容。

在 tools/channel-app 独立 workspace 实现规范 SDK、无 UI Dev Runtime、真实多 iframe 调试 UI 和 build/pack，验证共享状态而非每用户独立 mock。Three 复用当前锁定 ESM 依赖，允许自带 bundle；不要暴露骰子实例。允许修改范围仅 S.1 及相应新增测试/文档，禁止本轮 Goja、Go 升级、消息业务重构、附件/TTS 策略修改。

实施后从 producer/consumer 两端审阅 app scope、事件 owner、SDK 双产物、包的公开私有索引和生成文件流程。必须运行 T.2 第一轮全部命令，至少覆盖 PKG/AST/EMB/SDK/MUL/SCP/AUT 中的本轮场景；检验真实浏览器 opaque iframe 下 JS/font/fetch/纹理，不以 img 成功替代。记录未验证平台与已有失败，不修无关代码以凑全绿。最后给出文件清单、差异审阅结论、实际测试数和第二轮可进入条件。
```

### U.5 GPT Pro：第二轮实现与身份链核验

```text
基于已完成第一轮，直接实施 doc/channel-app-framework.md 的 R.2/S.2。重读适用 AGENTS、当前实现和 Goja 锁定版本官方合同，保留工作区既有改动，不提交、不推送。先以最小补丁完成并验证 Go 1.26 与 Docker/CI/CGO 基线，再接入 Goja，禁止全依赖升级。

实现同进程 Goja Manager/Actor、受控 Host、Node 本地同合同适配、Goja verifier、世界配置/secret、前台 RPC 和生命周期。所有 Goja 值/Promise 操作回到单 goroutine；使用内置 AsyncContextTracker 与撤销式执行租约，不能把“单线程”当作 await 后身份安全。禁用 sourceMappingURL 宿主读取，不引入完整 Node 或 sidecar。

最重要验收是用户代发：从 iframe/MessagePort 的真实 Host、已登录 WS、服务端 lease 到 Goja，再经 API 层窄 ForegroundActionPort 调原 apiMessageCreate 完整流程。身份必须来自连接，不来自 payload/event actor/安装者。权限、只读、角色/变体、幂等和副作用保留；消息函数只做命名请求提取，不全链重写。A/B Promise 交错、已结束 A 的回调在 B 内触发、timer callback、断线/切频道/撤权/换包，都不能借用其他用户。

允许范围 S.2、第一轮必要合同和测试。External 注册和 execution 类型一起实现，公网 token adapter 留下一轮，不做另一套后端。验证自动升级保留数据、world 归档停用而非删除、出站 SSRF 与精确内网例外。执行 T.2 第二轮测试、Node/Goja parity、既有桥与 UI 构建；按 O.3 真实矩阵检查并报告无法运行的平台。结束时独立审阅异步上下文和调用链，给出实际测试证据与阻塞项，不把未运行命令写成通过。
```

### U.6 GPT Pro：第三轮集成与最终验收

```text
在前两轮源码基础上完成 doc/channel-app-framework.md 的 R.3/S.3，不重新设计已有模型。先读 AGENTS、工作区状态和 Runtime/Asset/权限实际实现，保留无关改动；不提交、不推送，不自动发布 npm、镜像或创建远程模板仓库。

完成单 worldApp token 的 REST/WS Gateway、token hash/revision 与重置失效、世界管理 UI、Node/Python/浏览器示例及 Starter CI。所有 external handler 进入同一个 Runtime，目标实例/频道必须属于该世界应用，executionUser 为空；不引入 OAuth、多凭据、机器人身份或任意服务转发。浏览器 WS 用受限首帧鉴权，不泄露 token 到 URL。

修改范围 S.3 和必要集成修正；沿用前两轮的 storage/seq、SDK、Actor、foreground lease、完整树 S3 Provider，不顺手重构其他业务。重点复审旧 token 的活动 socket、跨世界路由、超量消息/队列、迟到 I/O、自动覆盖更新与旧 generation、世界归档/卸载、多个引用的资源清理和 frontend/backend 私有边界。

执行 T 中全部适用验收及 T.2 命令；必须有至少三独立浏览器客户端、Node/Goja 相同 worker 合同、Local 与测试 S3/CDN/Gateway、旧 HTML/URL/builtin/SDK、自动升级和单 token 闭环。对 SQLite/MySQL/PostgreSQL、Go/Docker/CGO/Android 分别写明实测结果。最后给出范围内最小修复、完整差异审阅、测试数量与剩余环境限制；不得隐藏已知失败或以跳过用例宣称完成。
```
