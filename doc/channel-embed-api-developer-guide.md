# SealChat Channel Embed API 开发指南

> Embed API v1，协议命名空间：`sealchat.embed.*`
> 适用：频道 iForm、第三方 iframe
> 本文按 Embed API 对外契约整理。原文档保留不变。

## 1. 快速理解

嵌入页通过 `SealChatEmbed.connect()` 连接父级 SealChat。初次握手使用 `window.postMessage`，后续调用和事件走独立 `MessagePort`。

```js
const config = window.__SEALCHAT_EMBED_CONFIG__ || {}
const sealchat = await SealChatEmbed.connect({
  targetOrigin: config.hostOrigin
})

const context = await sealchat.context.get()
console.log(context.currentCharacter)
```

关键边界：

- iframe 不接触 SealChat token、cookie、原始 WebSocket 或内部 Store。
- SDK 复用宿主已有 WebSocket；嵌入页不要创建第二条 SealChat WebSocket。
- Session 固定绑定当前用户、频道和 iForm。调用方不能指定其他 `channelId`、`formId`。
- Storage 和 Event 作用域固定为 `(currentChannelId, formId)`。
- 切换频道、退出登录、关闭 iForm、策略变化等会使旧 Session 失效。
- `SealChatEmbed` 和旧 `sealchat.bridge.*` 相互独立。

## 2. 接入

### 小剧场透明角色对话订阅

`theater.dialogue.subscribe` 是非默认、只读的 Host 本地 capability。普通模板及旧 iForm 不会自动获得它；需要在实例策略中显式授予。内置模板 `builtin:theater-dialogue-overlay` 可在同一频道重复安装，每个实例通过自身 Storage 绑定一个 identity。

```js
const offCreated = sealchat.theater.dialogue.onCreated(message => { /* 入队播放 */ })
const offUpdated = sealchat.theater.dialogue.onUpdated(message => { /* 更新或移除失效消息 */ })
const offRemoved = sealchat.theater.dialogue.onRemoved(({ messageId }) => { /* 移除 */ })
await sealchat.theater.dialogue.subscribe({ identityId: '频道角色 ID' })
// 同一会话改为订阅多个角色，返回去重后的 { identityIds }。
await sealchat.theater.dialogue.subscribeMany({ identityIds: ['角色 A', '角色 B'] })
// 切换角色前清空本地播放队列；重复 subscribe 会替换旧订阅。
await sealchat.theater.dialogue.unsubscribe()
offCreated(); offUpdated(); offRemoved()
```

事件为 `theater.dialogue.created`、`theater.dialogue.updated`、`theater.dialogue.removed`。前两者复用 `TheaterDialogueMessagePayload`，仅向匹配频道和 `actor.identityId` 的订阅发送公开、未归档、未删除且有正文的 IC 角色消息。编辑后不再符合条件时只发送 removed，不发送新正文。撤回在频道内分发，removed 仅含 `{ messageId }`，请忽略不在本地队列的 ID。

`subscribe` 和 `subscribeMany` 共用一个订阅，校验成功后整体替换。`identityIds` 最多 256 项，每项为不超过 100 字符的非空字符串，去除首尾空白后去重。空数组等同于取消订阅；非法参数返回 `INVALID_PARAMS` 并保留原订阅。重新握手后需重新订阅。Dev Runtime 支持通过模拟发言触发 created，不模拟编辑、撤回。

此能力复用宿主已经存在的聊天连接，不建立额外 WebSocket、不轮询、不读取消息历史。仅在实际订阅后监听宿主聊天事件，多实例共享一次消息序列化；最后一个订阅释放后解绑监听。

### 小剧场角色快照

`theater.character.read` 仅在“小剧场幕布中的直接 iForm”运行上下文中可用。普通频道 iForm 即使策略中写入该 capability，宿主没有提供小剧场角色数据源时也不会在握手结果中宣告它；调用方必须检查 handshake 返回的 `capabilities`，不能假定该能力存在。裸第三方舞台 iframe 不会获得 Channel Embed Session。

| API / 事件 | Capability | 说明 |
| --- | --- | --- |
| `theater.character.get({ identityId })` | `theater.character.read` | 读取指定 identity 的当前 Theater character snapshot |
| `theater.character.subscribe({ identityId })` | `theater.character.read` | 订阅指定 identity，并返回当前 snapshot；当前用户角色列表中没有该身份时 `character` 为 `null` |
| `theater.character.unsubscribe()` | `theater.character.read` | 清除当前 Session 的角色订阅 |
| `theater.character.onChanged(handler)` / `theater.character.changed` | `theater.character.read` | 订阅角色快照变化；返回取消事件监听的函数 |

```ts
interface EmbedTheaterCharacterSnapshot {
  revision: number
  updatedAt: number
  activeIdentityId: string | null
  identityId: string
  character: ChatCharacterSnapshot | null
}
```

返回值直接复用小剧场的 `ChatCharacterSnapshot`。其中 `character.resolvedAppearance.theaterPresentation` 是指定角色已应用当前差分后的演出外观；角色在订阅后被删除时，`theater.character.changed` 仍会定向发送，且 `character` 为 `null`。每个 Session 同时只订阅一个 identity，重复 `subscribe` 会替换旧订阅，Session 关闭或宿主卸载时订阅会释放。

外部组件可以用 `theater.character` 获取角色立绘、装饰与播放配置，但不能假定自己拥有舞台 `StageObject` 的坐标、尺寸、旋转或 `z-index`；这些由宿主舞台管理。此能力复用 `TheaterView` 已有角色快照，不建立新的 Store、WebSocket 或角色事件通道。

内置 `builtin:theater-character-portrait` 的共享展示与上述个人角色接口分离。`theater-character-portrait.settings.v1` 仍保存 `{version: 1, identityId, variantId?}`。仅该模板的 `storage.get` 在具备 `theater.character.read` 和世界小剧场查看权时附加 `sharedPortrait`，只含绑定写入者在该频道拥有的角色已启用的立绘与装饰；无效绑定返回 `null`。旧配置未指定差分时使用基础外观。存储变更、重连和宿主的 `theater.portrait.invalidated` 通知均以重新读取为准，不从频道人物卡或当前发言角色推断绑定。

### 2.1 内部接入

SealChat 后端提供无需登录的 SDK 地址。频道 `srcdoc` 嵌入会自动注入 `window.__SEALCHAT_EMBED_CONFIG__`；频道 iForm 使用单独 `<iframe src>` 时，宿主会自动追加 `hostOrigin` 与 `sdkUrl` 查询参数；脱离 SealChat 宿主的外部 URL iframe 则需自行提供实际地址：

```js
window.__SEALCHAT_EMBED_CONFIG__ = {
  hostOrigin: 'https://chat.example.com',
  sdkUrl: 'https://chat.example.com/api/v1/channel-embed-sdk.js'
}
```

脚本加载后提供全局对象：

```js
window.SealChatEmbed
window.SealChatEmbedError
```

不要自行打包或加载其他版本 SDK。若实例配置了 `WebUrl`，`sdkUrl` 必须包含对应前缀，例如 `/sealchat/api/v1/channel-embed-sdk.js`。不要依赖 `document.referrer`：频道 `srcdoc` 使用 `no-referrer`，无法从 referrer 推断宿主 origin。

接口：

```text
GET /api/v1/channel-embed-sdk.js
鉴权：无
Content-Type: application/javascript; charset=utf-8
```

连接：

```js
const sealchat = await SealChatEmbed.connect({
  timeoutMs: 10_000,
  targetOrigin: 'https://chat.example.com'
})
```

参数：

- `timeoutMs`：握手超时，默认 `10000`。
- `targetOrigin`：父级 SealChat origin。生产环境应传明确 origin；默认 `*` 只适合无法提前确定 origin 的场景。

`SealChatEmbed.connect()` resolve 表示 Embed Session 握手成功，返回的 Client 通过只读 `capabilities` 数组暴露本次 handshake 的有效能力。不要把“握手成功”等同于“已经收到一次连接状态事件”。新建 Session 时，宿主不保证主动补发 `connection.changed`；`connection.onChanged()` 用于监听后续变化，客户端应在握手成功后主动调用一次 `connection.getState()` 初始化 UI 和本地状态。推荐先注册监听，再读取初始状态，以避免只依赖事件导致状态栏长期停留在“连接中”。

iForm 管理员必须启用 Embed API、允许嵌入页 origin，并授予所需 Capability。`world.admins.read`、`characterCard.read`、`characterCard.write` 和 `attachments.upload` 已加入新建 iForm 默认能力。

普通独立 iForm 已保存的 BridgePolicy 不会因为版本升级自动追加新 capability，需要管理员显式修改后保存。通过内置模板安装的 iForm，如果没有对 BridgePolicy 设置 TemplateOverrides，则有效权限会继续跟随对应 builtin manifest；如果已经保存了 BridgePolicy override，则继续以 override 为准。

常用 Channel Embed capability 包括：`context.read`、`user.read`、`members.read`、`world.admins.read`、`characters.read`、`characterCard.read`、`characterCard.write`、`permissions.read`、`storage.read`、`storage.write`、`events.subscribe`、`events.publish`、`messages.send`、`attachments.upload`。

另外，SealChat 内置小剧场工具还使用专用 capability：`theater.dialogue.subscribe` 和 `theater.character.read`。后者还要求宿主处于小剧场幕布直接 iForm 上下文。

连接断开分两类：

- SealChat WebSocket 暂时离线：保留 SDK Client，监听 `connection.onChanged()`；宿主负责 WebSocket 重连。
- Embed Session 失效：监听 `client.session.onClosed()`，丢弃旧 Client，再调用 `SealChatEmbed.connect()` 建立新 Session。重连必须重新握手，不能复用旧 `sessionId`。

### 2.2 外部接入SDK

Channel Embed API 不要求工具源码托管在 SealChat 内。部署在其他域名的第三方网页同样可以作为频道 iForm 的 iframe 工具接入 SealChat API。

外部工具需要加载当前 SealChat 实例提供的 SDK：

```html
<script src="https://chat.example.com/api/v1/channel-embed-sdk.js"></script>
```

如果 SealChat 配置了 `WebUrl` 前缀，应使用包含该前缀的实际 SDK 地址。

随后通过父级 SealChat 的 origin 建立 Embed Session：

```js
const sealchat = await SealChatEmbed.connect({
  targetOrigin: 'https://chat.example.com'
})

const context = await sealchat.context.get()
const currentCard = await sealchat.characterCard.getCurrent()
```

外部网址工具需要同时满足以下条件：

- 该网页通过 SealChat 的频道 iForm / iframe 打开；
- iForm 已启用 Embed API；
- iForm 的 `allowedOrigins` 允许外部网页所在的 origin；
- iForm 已授予工具实际需要的 Capability，例如 `context.read`、`characterCard.read`、`characterCard.write`、`storage.read` 等。

例如，工具部署在：

```text
https://tool.example.com
```

则应在对应 iForm 的 Embed API 策略中允许：

```text
https://tool.example.com
```

外部工具与内置工具使用完全相同的 SDK 和 Capability 模型。它不会获得 SealChat 的 Cookie、Token、原始 WebSocket 或内部 Store，只能调用宿主明确授予的 Embed API。

因此可以使用外部网页实现角色卡面板、战斗面板、地图、骰点工具、音乐控制器等功能，而无需为每个工具单独实现 SealChat 通讯桥接。

需要注意：SDK 不是独立的远程 SealChat 客户端。Embed Session 依赖父级 SealChat iframe 宿主完成握手，因此单独在普通浏览器标签页打开第三方网页，即使加载了 SDK，也无法直接建立 Embed Session。

如果外部工具需要同时兼容“SealChat 内嵌模式”和“普通网页独立模式”，可以检测是否存在宿主配置后再初始化 SDK：

```js
const config = window.__SEALCHAT_EMBED_CONFIG__

if (window.parent !== window && config?.hostOrigin) {
  const sealchat = await SealChatEmbed.connect({
    targetOrigin: config.hostOrigin
  })

  // SealChat 内嵌模式
} else {
  // 普通独立网页模式
}
```

对于通过 SealChat 创建的外部 URL iForm，宿主会提供 `hostOrigin` 与 `sdkUrl` 等接入信息；第三方工具应优先使用宿主提供的实际配置，不要硬编码某个固定 SealChat 实例地址。

独立网页模式需要识别 SealChat 用户时，使用 [SealChat Connect](sealchat-connect.md) 登录或绑定网站账号；它只提供身份，不提供 Embed API 的频道能力。

同一工具在跨站 iframe 中访问自己的后端时，不能假设弹窗登录后第三方 Cookie 可用。使用 [跨站会话示例](sealchat-connect-site-demo/README.md#跨站会话流程与接口) 的“一次性交接码 + 发起页随机校验凭据 + 应用 Bearer 令牌”流程，API 请求设置 `credentials: 'omit'`。默认 IForm sandbox 允许登录弹窗脱离沙箱，HTML `srcdoc` 可保留 opaque origin；手写 iframe 还需配置相应弹窗权限。Embed API 的用户摘要用于前端上下文，不能作为工具后端的身份凭证，应用令牌也不授予 Embed API capability。

## 3. API 一览

### 上下文与账号

| API | Capability | 结果 / 用途 |
| --- | --- | --- |
| `context.get()` | `context.read` | 聚合上下文：世界、频道、当前用户、成员、角色、连接、权限、Capability |
| `context.onChanged(handler)` | `context.read` | 上下文变化；返回取消订阅函数 |
| `user.getCurrent()` | `user.read` | 当前账号安全摘要，可能为 `null` |
| `member.getCurrent()` | `context.read` | 当前世界 / Guild 成员摘要，可能为 `null` |
| `channel.getState()` | `context.read` | 当前绑定的 `id`、`worldId`；iForm 返回 `formId`，界面包返回 `scopeType` / `scopeId` |

常用结构：

```ts
interface SafeUser {
  id: string
  displayName: string
  avatar?: string
}

interface SafeMember {
  userId: string
  displayName: string
  avatar?: string
}

interface EmbedContext {
  world: { id: string; name?: string }
  guild?: { id: string; name?: string }
  channel: { id: string; name?: string; type?: string | number }
  currentUser: SafeUser | null
  currentMember: SafeMember | null
  currentCharacter: SafeCharacter | null
  connection: EmbedConnectionState
  permissions: EmbedPermissionSummary
  capabilities: string[]
  contextVersion: number
}
```

### 成员与角色

| API | Capability | 结果 / 用途 |
| --- | --- | --- |
| `members.list({ scope: 'online' })` | `members.read` | 当前频道在线成员数组 |
| `members.list({ scope: 'guild', cursor? })` | `members.read` | 当前 Guild 可见成员数组 |
| `members.list({ scope: 'world-admins' })` | `members.read` + `world.admins.read` | 当前 World 的 Owner/Admin 安全摘要 |
| `members.list({ scope: 'world-members' })` | `members.read` + 调用者具备 `canManageWorld` | 当前世界的拥有者、管理员和普通成员（含离线，不含观察者），仅返回 `{ userId, displayName }[]` |
| `members.onChanged(handler)` | `members.read` | 在线成员变化；返回取消订阅函数 |
| `characters.list()` | `characters.read` | 当前频道可用角色数组 |
| `characters.listRoster()` | `characters.read` + `members.read` | 本人可用角色与当前频道可见角色快照，按 `identityId` 去重，本人列表优先。仅含 `identityId, displayName, isMine, color?, avatar?`，不含角色卡或其他成员未共享的角色。按需重新获取；`isMine` 不可作为授权依据。Dev Runtime 用同频道在线成员的首个角色模拟共享快照。 |
| `characters.getCurrent()` | `characters.read` | 当前激活角色；无法确定时返回 `null` |
| `characters.onChanged(handler)` | `characters.read` | 角色列表、激活角色或变体变化 |

```ts
interface SafeCharacter {
  id: string
  displayName: string
  name: string
  avatar?: string
  color?: string
  isActive: boolean
  activeVariant: {
    id: string
    displayName?: string
  } | null
  variants: Array<{
    id: string
    displayName?: string
  }>
}
```

`character` 是频道 identity，不是 Guild 权限 Role。不要在业务代码中把它命名为 `role`。

### 人物卡属性与人物卡快照

`characters.*` 是频道 identity API；`characterCard.*` 才是人物卡属性 API。两者命名空间和权限独立。

| API | Capability | 说明 |
| --- | --- | --- |
| `characterCard.getStatus()` | `characterCard.read` | 读取当前频道 BOT 人物卡 API 可用状态及禁用原因 |
| `characterCard.getCurrent()` | `characterCard.read` | 读取当前用户在当前频道的实时活动人物卡 |
| `characterCard.listSnapshots()` | `characterCard.read` | 读取当前频道已授权的人物卡快照 |
| `characterCard.getSnapshot({ identityId })` | `characterCard.read` | 按 `identityId` 读取当前频道单个快照 |
| `characterCard.updateAttrs(attrsPatch)` | `characterCard.write` | 更新当前登录用户自己的当前活动人物卡 |

当前用户实时活动人物卡的数据链路：

```text
Embed API
→ characterCard Store
→ character.get / character.set
→ 当前频道主控 BOT / SealDice
```

当前频道其他用户人物卡的数据链路：

```text
Embed API
→ ChannelCharacterSnapshot Store
→ character.snapshot.list
→ SealChat 服务端快照
```

`getCurrent()` 返回当前用户的实时 BOT 人物卡。BOT 人物卡 API 未开启、不支持或不可用时，`status.available` 为 `false`，`status.reason` 保留 SealChat 现有提示文本，`card` 为 `null`。这与 API 可用但没有活动人物卡是两种状态。

`listSnapshots()` 和 `getSnapshot()` 返回当前频道经服务端授权的快照。用户没有发布人物卡时，快照仍可能包含 identity 和用户信息，但 `card` 为 `null`。快照不会向 BOT 查询其他用户的实时人物卡。BOT 人物卡 API 未开启时，快照读取仍可工作；只有实时当前人物卡读取和写入受 availability 影响。

Embed API 不允许指定任意 `user_id`、`channelId` 或人物卡名称。`updateAttrs()` 只能修改当前登录用户自己的当前活动人物卡。无频道成员身份或处于 observer mode 时，`characterCard.write` 不会出现在 effective capabilities 中。Capability 不会跳过现有人物卡或频道权限检查。

`attrsPatch` 使用根级浅合并。`{ hp: 8 }` 只覆盖根属性 `hp`，不删除其他根属性。嵌套对象不做 deep merge；修改 `$忍神` 一类根节点时，调用方必须提交该根节点的完整对象。

```js
const client = await SealChatEmbed.connect({
  targetOrigin: HOST_ORIGIN
})

const status = await client.characterCard.getStatus()
const current = await client.characterCard.getCurrent()
const snapshots = await client.characterCard.listSnapshots()
const another = await client.characterCard.getSnapshot({
  identityId: 'identity-id'
})

await client.characterCard.updateAttrs({
  hp: 8,
  san: 42
})
```

不可用状态处理：

```js
const current = await client.characterCard.getCurrent()

if (!current.status.available) {
  console.log(current.status.reason)
}
```

旧 iForm 不会自动获得 `characterCard.read` / `characterCard.write`；管理员需在能力字段手工追加后保存。

### 权限与连接

| API | Capability | 结果 / 用途 |
| --- | --- | --- |
| `permissions.getCurrent()` | `permissions.read` | 当前 Embed 权限摘要 |
| `permissions.onChanged(handler)` | `permissions.read` | 权限变化 |
| `connection.getState()` | `context.read` | 读取当前连接状态；新建 Session 后应主动调用一次 |
| `connection.onChanged(handler)` | `context.read` | 监听后续连接状态变化；不保证订阅时补发当前状态 |
| `session.onClosed(handler)` | 无 | Session 失效或 Host 关闭时通知，需重新 `connect()` |

```ts
interface EmbedConnectionState {
  state: 'connected' | 'reconnecting' | 'offline'
  latencyMs?: number
}

interface EmbedPermissionSummary {
  canSendMessage: boolean
  canReadMembers: boolean
  canReadCharacters: boolean
  canReadCharacterCard: boolean
  canWriteCharacterCard: boolean
  canReadStorage: boolean
  canWriteStorage: boolean
  canPublishEvents: boolean
  worldRole: 'owner' | 'admin' | 'member' | 'spectator' | null
  isWorldOwner: boolean
  isWorldAdmin: boolean
  isSystemAdmin: boolean
  canManageWorld: boolean
}
```

连接状态初始化建议采用“先订阅、再主动读取”的模式：

```js
const offConnection = sealchat.connection.onChanged(state => {
  renderConnection(state)
})

// 新 Session 建立后不会保证收到一条初始 connection.changed。
// 必须主动读取当前状态，不能只等 onChanged。
const initialState = await sealchat.connection.getState()
renderConnection(initialState)
```

`connect()` 成功后如果 UI 仍显示“连接中”，而其他 API 已可调用，首先检查是否漏掉了这次初始 `getState()`；不要通过等待下一次 `connection.onChanged()` 来初始化状态。

```ts
interface EmbedWorldAdmin {
  userId: string
  displayName: string
  avatar?: string
  role: 'owner' | 'admin'
}
```

Capability 表示接口是否开放；Permission 摘要表示当前上下文中是否可执行。`isWorldAdmin` 只表示 World `owner/admin`，`isSystemAdmin` 表示系统 `mod_admin`，`canManageWorld` 为两者任一为真。不要用 `storage.write`、`messages.send` 反推管理员身份。权限可能运行时撤销，每次写操作仍由宿主和服务端校验；权限变化通过 `permissions.onChanged()` 或 `context.onChanged()` 更新。缺少 `world.admins.read` 时，管理员列表返回 `CAPABILITY_DENIED`。

写能力并不都要求频道文本发送权限。`messages.send` 和 `events.publish` 要求当前用户拥有频道文本发送权限；iForm 的 `storage.write` 也要求该权限。界面自定义包的 `storage.write` 不依赖发言权限，允许有频道访问权的成员操作已授权脚本的存储。`characterCard.write` 与 `attachments.upload` 同样不依赖发言权限。所有写能力仍要求有效成员身份、非 observer/read-only，并通过各自业务校验。

### JSON Storage

Storage 是频道 + extension scope 隔离的轻量 JSON KV。真实 iForm 的 scope 为 `{ type: 'iform', id: formId }`，原有频道 + formId 隔离及 SDK 方法保持不变。界面自定义包通过 `sc.channel()` 使用同一个无 UI 的 Channel Extension Context，scope 为 `{ type: 'ui-customization', id: packageId }`。适合计分板、轮次、投票、共享面板状态；不适合文件、日志、聊天归档或高频事件流。

新版 Context 统一使用 `channel.extension.storage.get/set/delete/list/snapshot` 和 `channel.extension.events.publish/subscribe` WebSocket actions，请求带 `channel_id` 和 `scope: { type, id }`。旧 `iform.storage.*`、`iform.event.publish/subscribe` 仅将 `form_id` 规范化为 iForm scope 后调用同一 handler；旧 iframe handshake、协议版本和公开 SDK API 不变。

两类 scope 共用 `channel_iform_storage_namespaces/documents` 物理表。iForm 的物理 namespace key 仍为原 formId；界面包为固定 68 字符的 `uic_ + SHA-256(packageId)`，无需迁移旧数据。删除 iForm/界面包清理各自 scope，停用和更新界面包不清数据。JSON、revision、seq、TTL、配额与文档数行为保持一致。

| API | Capability | 说明 |
| --- | --- | --- |
| `storage.get(key)` | `storage.read` | 读取；不存在返回 `null` |
| `storage.set(key, value, options?)` | `storage.write` | 新增或覆盖；更新已有文档时可用 `ifRevision` 做乐观锁 |
| `storage.delete(key, options?)` | `storage.write` | 删除；支持 `ifRevision` |
| `storage.list({ prefix?, cursor? })` | `storage.read` | 按前缀列出 |
| `storage.snapshot()` | `storage.read` | 获取当前 namespace 权威快照 |
| `storage.onChanged(handler)` | `storage.read` | 监听 `set`、`delete`、`resynced` |

```ts
interface StorageDocument<T = unknown> {
  key: string
  value: T
  revision: number
  seq: number
}

interface StorageMutationOptions {
  ifRevision?: number
}
```

普通写入：

```js
await sealchat.storage.set('board', { round: 1 })
const document = await sealchat.storage.get('board')
await sealchat.storage.delete('board')
```

`ifRevision` 只用于“基于一个已经存在的 Storage 文档版本进行更新或删除”。其类型是可选 `number`，不是 `number | null`。`storage.get(key)` 在 key 不存在时返回 `null`；这种首次创建场景应直接调用 `storage.set(key, value)`，省略 `options`。不要把 `null` 作为 `ifRevision` 传入，也不要依赖把 `undefined` 放进 options 后由传输层自动忽略。需要乐观锁时，应传入 `storage.get()` 返回文档中的实际 `revision`。同样地，调用 `storage.delete()` 并使用乐观锁时，也只应传入已存在文档的有效 `revision`。

```js
const current = await sealchat.storage.get('board')

if (current === null) {
  // 首次创建：省略 options，不要传 { ifRevision: null }
  await sealchat.storage.set('board', { round: 1 })
} else {
  // 更新已有文档：使用实际 revision 做乐观锁
  await sealchat.storage.set(
    'board',
    { ...current.value, round: current.value.round + 1 },
    { ifRevision: current.revision }
  )
}
```

不要写成下面这样：

```js
const current = await sealchat.storage.get('board')
const revision = current ? current.revision : null

// 错误：key 不存在时会显式发送 ifRevision: null，可能返回 INVALID_PARAMS。
await sealchat.storage.set('board', nextValue, { ifRevision: revision })
```

Embed API v1 没有在本契约中定义用 `null` 表示“仅当 key 不存在时创建”的语义。如果多个客户端可能并发首次创建同一 key，不要自行发明 revision 哨兵值；首次创建完成后应通过 Storage 变更事件或重新 `get()` / `snapshot()` 同步权威状态。

其他客户端先写入时，调用抛出 `REVISION_CONFLICT`。重新 `get()` 或 `snapshot()`，基于最新值决定是否重试。SDK 遇到 Storage `seq` 缺口会自动读取快照，并触发 `kind: 'resynced'`。

当前限制：key 最长 128 字符，单个 JSON 值最大 64 KiB；具体 namespace 配额和限流由服务端决定。

### 宿主事件、便签、线索箱与在线通知

适用于 iForm 和 Channel App 前端。通过已保存的 BridgePolicy 或 manifest 及世界审批显式授权；旧授权不自动扩展。宿主使用当前登录用户、当前频道及所属世界，不能传入操作者、频道或世界覆盖。只对有效成员开放，旁观连接不可用。所有写入仍需通过业务权限检查。

| 方法 | 所需能力 | 行为 |
|---|---|---|
| `notes.list()`、`notes.get({noteId})` | `notes.read` | 当前频道可见便签数组、详情 |
| `notes.create({title,content,visibility})`、`notes.update({noteId,...patch})`、`notes.delete({noteId})` | `notes.read` + `notes.write` | 创建文本便签；可修改 `title/content/color/isPinned`，尊重编辑锁；删除限创建者或频道管理员 |
| `notes.push({noteId,targetUserIds})` | `notes.read` + `notes.push` | 向频道成员推送；扩展可见范围限创建者或频道管理员 |
| `clues.list()`、`clues.get({clueId})` | `clues.read` | 当前世界可见线索摘要数组、详情 |
| `clues.create({title,content})`、`clues.update({clueId,expectedRevision,...patch})`、`clues.delete({clueId,expectedRevision})` | `clues.read` + `clues.write` | 创建和删除限世界管理员；修改要求编辑权限。可传 `title/content/contentFormat/kind/imageAttachmentId/imageUrl/embedUrl` |
| `clues.publish({clueId,expectedPublishSeq})`、`clues.reveal({clueId,expectedPublishSeq,targetUserIds})`、`clues.unpublish({clueId,expectedPublishSeq})` | `clues.read` + `clues.publish` | 世界管理员向有权成员展示、向指定世界成员授权并展示、撤回发布 |
| `notifications.show({title,content})` | `notifications.show` | 只在当前客户端提示 |
| `notifications.push({title,content,target})` | `notifications.push` | 需要频道发言权限；世界广播还需世界管理员权限 |

新便签 `visibility` 默认 `owner`，可选 `all`。新线索为草稿，默认不授予其他人访问权，首次定向展示请用 `reveal`。创建、更新、线索发布操作返回资源详情；版本冲突返回 `REVISION_CONFLICT`，请重新读取并核对后再操作。便签推送和线索揭示会改变可见性，不等价于临时通知。

通知 `target` 可为 `{type:'users',userIds:[...]}`（当前频道成员）、`{type:'channel'}` 或 `{type:'world'}`。仅发往当前世界的在线连接，不要求接收端打开应用。不记聊天、不增加未读、不走浏览器通知、不离线补发。原生弹窗遵守世界内提醒开关。标题、正文为非空纯文本，最多 64、120 个字符，每用户每种通知操作每秒最多 3 次。

`client.hostEvents.on(pattern, [filter], handler)` 返回取消函数；`await off.ready` 等待订阅建立或处理授权失败。支持精确名称、域通配符和可选 `{resourceId}` 过滤。没有宿主事件发布接口，`events.publish` 不能伪造这些事件。

```ts
const off = client.hostEvents.on('clues.*', async event => {
  if (event.type === 'clues.deleted') return removeFromView(event.resourceId)
  refreshClue(await client.clues.get({ clueId: event.resourceId! }))
})
await off.ready
const resync = client.hostEvents.on('system.resync', async () => refreshList(await client.clues.list()))
// 页面卸载时调用 off() 和 resync()
```

| 事件域 | 事件后缀 | 权限 |
|---|---|---|
| `notes.*` | `created`、`updated`、`deleted`、`pushed` | `notes.read` |
| `clues.*` | `created`、`updated`、`deleted`、`published`、`revealed`、`unpublished` | `clues.read` |
| `notifications.received` | 收到的应用通知，`data` 为 `{title,content,source}` | `notifications.read`，可读取其他应用发送给当前用户的通知 |
| `system.resync` | 重连后重新拉取资源 | 无 |

事件含 `id/type/timestamp/scope/data` 及可选 `resourceId/revision`。便签 revision 为更新时间（毫秒），线索为正文版本。资源事件是当前可见状态的失效提示，不是操作日志；短时间连续操作可能合并。失去可见性时只对已知资源发送 `deleted`。断线不回放，重新连接后按 `system.resync` 刷新。底层 `channel.extension.host` 使用当前连接及 `{channel_id,scope,method,params}`，与原有应用自定义事件隔离。

### 瞬时事件

| API | Capability | 说明 |
| --- | --- | --- |
| `events.publish(topic, payload)` | `events.publish` | 向当前频道 + 当前 iForm 发布瞬时事件 |
| `events.on(topic, handler)` | `events.subscribe` | 订阅 topic；返回取消订阅函数 |
| `events.off(topic, handler)` | `events.subscribe` | 使用原 handler 取消订阅 |

```js
const off = sealchat.events.on('dice.result', payload => {
  console.log(payload)
})

await sealchat.events.publish('dice.result', { value: 18 })
off()
```

Event 不持久化，刷新后不重放。topic 最长 64 字符，payload 最大 16 KiB。需要刷新后保留的数据用 Storage。

订阅隔离键为频道 + scopeType + scopeId + topic。gateway 继续使用 `channel-iform-embed` / `channelIFormEmbed`，新增可选 `scopeType`、`scopeId`；iForm 仍携带 `formId`，缺省 scope 的旧事件按 iForm 解释。storage 事件继续只广播元数据；授权取值、去重、seq 缺口重同步和重连订阅由共享 Context 负责。Context dispose 会移除监听和所有本地 session 资源。

世界脚本的能力默认空数组，须在包的 `channelCapabilities` 中显式声明，并经过绑定 JS 与能力指纹的浏览器信任确认。effective capabilities 同时受实际 provider 与用户真实权限限制，observer/read-only 无写能力。详见 [UI 自定义包开发指南](ui-customization-package/ui-customization-package-development-guide.md)。

仓库提供 `sealchat-ui-package-channel-api-lab-win97.json` 作为人工测试包。它使用 Windows 97 风格面板显示 effective capabilities，并提供只读批量检测以及 Storage、Events、消息、人物卡和图片上传测试。源码和使用说明位于 [UI 自定义包开发指南](ui-customization-package/ui-customization-package-development-guide.md#22-channel-api-lab--windows-97-测试包)。

topic 规则：`^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,63}$`。服务端对每个用户的 publish 限流为每秒 60 次；只读/observer、无发言权限或 BridgePolicy 未授予 `events.publish` 时 publish 被拒绝。

#### 小剧场普通 iframe 中的事件联动

当该 iForm 作为小剧场**普通 iframe 对象**（`content.iframe.url` 为内部 iForm 链接）运行时，舞台编辑者可以在对象上保存 StageAction，并配置“嵌入事件绑定”：精确 topic → 该对象已保存的动作。此时 `events.publish` 的外部语义不变，额外效果只有：

- 只有**发起这次 publish 的那个 Host 实例**在服务端成功返回 `eventId` 后，把 `{eventId, formId, channelId, topic}` 交回它所在的舞台对象，同一 eventId 只触发一次；被拒绝、超时或上下文已变化的 publish 不会触发；
- `events.subscribe` 收到的 Gateway 广播不会触发小剧场动作，所以其他客户端、同一 iForm 的其他舞台实例都不会跟着执行；
- 动作只由对象上保存的绑定选择。payload 继续只服务 Embed Event 本身，不能指定 actionId/sequenceId/objectId 或动作内容；
- 动作随后走小剧场原有执行链（`stage.action.trigger` 权限、对象需开启可交互、revision、广播和副作用），多客户端通过原生同步看到结果；
- 绑定是舞台配置数据，事件仍是瞬时的：刷新不重放，未绑定的 topic 什么也不触发；
- 普通频道嵌入、抽屉、浮窗以及小剧场前景/背景 `surfaceEmbeds` 不参与此联动；嵌入页不会获得小剧场登录态、MCP Key 或额外 capability。

最小示例（iForm 需启用 Embed API 并授予 `events.publish`）：

```html
<button id="door-button">开门</button>
<script>
  const config = window.__SEALCHAT_EMBED_CONFIG__ || {}
  const script = document.createElement('script')
  script.src = config.sdkUrl
  script.onload = async () => {
    const sealchat = await SealChatEmbed.connect({ targetOrigin: config.hostOrigin })
    document.getElementById('door-button').onclick = () => sealchat.events.publish('door.open', { by: 'button' })
  }
  document.head.append(script)
</script>
```

在小剧场中把该 iForm 放成普通 iframe 对象，在“组件编辑 → 嵌入事件动作”添加动作，并在“嵌入事件绑定”中把 `door.open` 绑定到这些动作。AI 通过 MCP 完成同样流程见 [Theater MCP 第二期](theater-mcp.md#第二期频道嵌入-mcp-与嵌入事件联动)。

### 发送频道消息

| API | Capability | 说明 |
| --- | --- | --- |
| `messages.send(options)` | `messages.send` | 复用 SealChat 正常消息链路向当前频道发送消息 |

```ts
interface SendMessageOptions {
  text: string
  replyTo?: string
  identityId?: string
  identityVariantId?: string
  icMode?: 'ic' | 'ooc'
}
```

```js
await sealchat.messages.send({
  text: '本轮行动结束',
  icMode: 'ooc'
})
```

未指定 `identityId` 时使用当前激活角色。指定角色或变体时，必须属于当前频道且当前用户有权使用。

### 受管附件

| API | Capability | 说明 |
| --- | --- | --- |
| `attachments.uploadImage(file, options?)` | `attachments.upload` | 通过 Host 代理上传当前 Embed Session 用户的图片附件 |
| `attachments.uploadFile(file, options?)` | `attachments.upload` | 原样上传图片、UTF-8 纯文本或 JSON |
| `attachments.get(attachmentId)` | `attachments.read` | 查询本实例的附件和最新 URL |
| `attachments.list({ cursor?, limit? }?)` | `attachments.read` | 按 ID 升序分页，默认 50，最多 100；返回 `{ items, nextCursor }`，游标为空时结束 |
| `attachments.replace(attachmentId, file, options?)` | `attachments.replace` | 保留附件 ID，原样写入新文件，返回新版本 |
| `attachments.delete(attachmentId, options?)` | `attachments.delete` | 返回 `{ attachmentId, cleanupPending }` |

```ts
interface EmbedAttachment {
  attachmentId: string
  url: string
  filename: string
  mimeType: string
  size: number
  revision: number
  createdAt: number // Unix 毫秒
  updatedAt: number
  cleanupPending?: boolean
}

const input = document.querySelector('input[type=file]')!
const image = await sealchat.attachments.uploadImage(input.files![0])
console.log(image.url)

const canvas = document.querySelector('canvas')!
const blob = await new Promise<Blob | null>(resolve =>
  canvas.toBlob(resolve, 'image/png')
)
const mapImage = await sealchat.attachments.uploadImage(blob!, {
  filename: 'battle-map.png',
})
const latest = await sealchat.attachments.replace(mapImage.attachmentId, blob!, {
  ifRevision: mapImage.revision, filename: 'battle-map-v2.png',
})
// 确认不再使用后再删除；删除不会改写聊天记录或应用文档。
await sealchat.attachments.delete(latest.attachmentId, { ifRevision: latest.revision })
```

文件为非空 `File | Blob`，可指定 `filename`。存储格式为 PNG、JPEG、WebP、GIF、`text/plain`、`application/json`，上限 16 MiB，实例配置可能更低。正式 Host 的 `uploadImage` 复用 `compressImage()`（GIF 除外），`uploadFile` 和 `replace` 不重新压缩。写入超时 60 秒。`ifRevision` 是可选正整数；版本过期返回 `REVISION_CONFLICT`，请重新查询后处理冲突。替换应切换到返回的 `url`，不要自行拼接路径。

正式 Host 和 CLI DevRuntime 的频道附件首版 URL 为 `/api/v1/attachment/:id`，替换后附加 `?v=版本号`。不带版本参数时读取最新内容；旧链接中的 `?v=1` 仍可用。`v` 只用于刷新缓存，不提供历史版本读取。CLI 也继续支持原有 `/__attachments/:id` 地址。

Host 使用已登录会话代理 `POST /api/v1/channel-extension/attachments/:action`；不把凭据交给 iframe。作用域与共享存储一致。默认仅创建者可改删，操作他人资源还需 `attachments.manage` 和世界管理员身份。只读会话禁止写入。普通附件及旧版上传不会自动获得受管归属。附件内容 URL 仍为公开读取，不要存放秘密数据。权限不足返回 `CAPABILITY_DENIED` 或 `PERMISSION_DENIED`；无效文件返回 `INVALID_PARAMS`，超限返回 `PAYLOAD_TOO_LARGE`。

替换和删除在数据库提交后同步清理旧存储对象。`cleanupPending: true` 表示操作已提交但物理清理待重试，不应重发写请求。正式服务器定期重试，本地可使用 `assets verify` 和 `assets gc`。

### 视口与安全区

宿主开启“越界展示”时，iframe 的实际视口大于逻辑窗口。主界面应放在 `safeArea` 内，动画和装饰可以画到外面。该能力不需要握手、Session 或 Capability，`connect()` 之前即可使用：

```js
const stop = SealChatEmbed.viewport?.onChanged(({ width, height, safeArea, bleed, transparent, interactive, hosted }) => {
  // 400×300 的窗口越界 25%：width 600、height 450、safeArea { x: 100, y: 75, width: 400, height: 300 }
})
```

`SealChatEmbed.viewport.get()` 读取当前值；SDK 同时写入 `--sc-safe-left/top/width/height`。旧版 SDK 没有 `viewport`，请保留可选链和 CSS 回退值。设置项、协议、透明背景限制和完整示例见 [网页呈现](web-presentation.md)。

### Client 通用方法

命名空间 API 足够覆盖常规开发。底层方法用于封装或调试：

```ts
sealchat.request(method, params?, timeoutMs?)
sealchat.on(topic, handler)
sealchat.off(topic, handler)
sealchat.close()
```

`close()` 关闭当前 MessagePort，之后该 Client 的请求返回 `SESSION_EXPIRED`。

## 4. 错误处理

```js
try {
  const current = await sealchat.storage.get('board')
  if (current === null) {
    await sealchat.storage.set('board', nextValue)
  } else {
    await sealchat.storage.set('board', nextValue, {
      ifRevision: current.revision
    })
  }
} catch (error) {
  if (error instanceof SealChatEmbedError) {
    console.error(error.code, error.message, error.details)
  }
}
```

常见错误：

- `HANDSHAKE_FAILED`、`ORIGIN_DENIED`：连接或 origin 配置错误。
- `SESSION_EXPIRED`：旧 Session 不可用，重新连接。
- `CONTEXT_CHANGED`：上下文已变化；重新读取 Context，再重试当前操作。
- `CAPABILITY_DENIED`、`PERMISSION_DENIED`：iForm 未授权或当前用户无权限。
- `REVISION_CONFLICT`：Storage 乐观锁冲突。
- `WS_OFFLINE`、`TIMEOUT`：宿主连接不可用或调用超时。
- `INVALID_PARAMS`、`NOT_FOUND`：参数或方法错误。遇到 `INVALID_PARAMS` 应同时检查 `error.message` 和 `error.details`；Storage 常见误用之一是在 key 不存在时发送 `{ ifRevision: null }`。
- `PAYLOAD_TOO_LARGE`、`QUOTA_EXCEEDED`、`RATE_LIMITED`：超过服务端限制。

只对瞬时连接错误做退避重试。权限、参数、配额错误必须由配置或业务逻辑处理。`INVALID_PARAMS` 不应通过重复提交解决；应修正请求结构，并在调试阶段保留 `error.code`、`error.message`、`error.details`。

## 5. 最小 HTML 示例

白色背景，无框架。包含连接、Session 自动重连、连接巡检、当前角色、在线列表、当前权限、World 管理员列表、Storage 写入/读取/删除。

SDK 由 SealChat 后端提供，无需开发者维护。把下面 `script` 的域名和 `HOST_ORIGIN` 改为 SealChat 页面地址。

```html
<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width,initial-scale=1">
  <title>SealChat Embed</title>
  <style>
    :root { color-scheme: light; font: 14px/1.5 system-ui, sans-serif; }
    body { margin: 0; padding: 20px; color: #222; background: #fff; }
    main { max-width: 720px; margin: auto; }
    section { margin: 0 0 20px; }
    input, button { box-sizing: border-box; padding: 8px 10px; }
    input { width: 220px; border: 1px solid #bbb; background: #fff; color: #222; }
    button { border: 1px solid #999; border-radius: 4px; background: #f5f5f5; color: #222; cursor: pointer; }
    pre { min-height: 60px; padding: 12px; overflow: auto; background: #f6f6f6; white-space: pre-wrap; }
    .row { display: flex; flex-wrap: wrap; gap: 8px; margin-bottom: 8px; }
    #status[data-state="connected"] { color: #087a2f; }
    #status[data-state="offline"] { color: #b42318; }
  </style>
</head>
<body>
  <main>
    <h1>SealChat Embed</h1>

    <section>
      <b>连接：</b><span id="status" data-state="offline">未连接</span>
    </section>

    <section>
      <h2>当前角色</h2>
      <pre id="character">-</pre>
      <h2>在线成员</h2>
      <pre id="members">-</pre>
      <h2>当前权限</h2>
      <pre id="permissions">-</pre>
      <h2>World 管理员</h2>
      <pre id="admins">-</pre>
    </section>

    <section>
      <h2>Storage</h2>
      <div class="row">
        <input id="key" value="demo:key" placeholder="key">
        <input id="value" value='{"count":1}' placeholder="JSON value">
      </div>
      <div class="row">
        <button id="set">写入</button>
        <button id="get">读取</button>
        <button id="delete">删除</button>
      </div>
      <pre id="output">-</pre>
    </section>
  </main>

  <script>
    const embedConfig = window.__SEALCHAT_EMBED_CONFIG__ || {}
    const query = new URLSearchParams(location.search)
    const HOST_ORIGIN = query.get('hostOrigin') || embedConfig.hostOrigin || ''
    const SDK_URL = query.get('sdkUrl') || embedConfig.sdkUrl || ''
    const status = document.querySelector('#status')
    const character = document.querySelector('#character')
    const members = document.querySelector('#members')
    const permissions = document.querySelector('#permissions')
    const admins = document.querySelector('#admins')
    const output = document.querySelector('#output')
    const key = document.querySelector('#key')
    const value = document.querySelector('#value')

    let client = null
    let connecting = null
    let retryTimer = 0
    let retryDelay = 1000
    let connectionGeneration = 0
    let subscriptions = []
    let manuallyClosed = false

    const retryableCodes = new Set(['HANDSHAKE_FAILED', 'SESSION_EXPIRED', 'CONTEXT_CHANGED', 'TIMEOUT', 'WS_OFFLINE', 'INTERNAL_ERROR'])

    function cleanupSubscriptions() {
      subscriptions.splice(0).forEach(off => { try { off?.() } catch {} })
    }

    function ensureSdk() {
      if (window.SealChatEmbed) return Promise.resolve()
      if (!SDK_URL) {
        const error = new Error('缺少 sdkUrl；请由宿主注入 Embed 配置或填写实际 SDK 地址')
        error.code = 'CONFIG_ERROR'
        return Promise.reject(error)
      }
      return new Promise((resolve, reject) => {
        const script = document.createElement('script')
        script.src = SDK_URL
        script.async = true
        script.onload = () => window.SealChatEmbed ? resolve() : reject(new Error('SealChatEmbed 未加载'))
        script.onerror = () => reject(new Error(`无法加载 Embed SDK：${SDK_URL}`))
        document.head.appendChild(script)
      })
    }

    function showStatus(state, detail = '') {
      status.dataset.state = state
      status.textContent = detail ? `${state}：${detail}` : state
    }

    function scheduleReconnect(error) {
      if (manuallyClosed || retryTimer) return
      cleanupSubscriptions()
      client = null
      if (error?.code && !retryableCodes.has(error.code)) {
        showStatus('offline', `${error.code}：${error.message || ''}`)
        return
      }
      showStatus('offline', `等待重连；${error?.code || error?.message || error}`)
      retryTimer = window.setTimeout(() => {
        retryTimer = 0
        void connect().catch(() => {})
      }, retryDelay)
      retryDelay = Math.min(retryDelay * 2, 30_000)
    }

    async function connect() {
      if (client) return client
      if (connecting) return connecting

      manuallyClosed = false
      showStatus('reconnecting')
      connecting = ensureSdk().then(() => window.SealChatEmbed.connect({
        targetOrigin: HOST_ORIGIN || undefined,
        timeoutMs: 10_000
      })).then(async next => {
        client = next
        retryDelay = 1000
        const generation = ++connectionGeneration
        cleanupSubscriptions()

        subscriptions.push(next.connection.onChanged(state => {
          if (generation !== connectionGeneration) return
          showStatus(state.state, state.latencyMs == null ? '' : `${state.latencyMs} ms`)
        }))
        subscriptions.push(next.characters.onChanged(items => {
          if (generation !== connectionGeneration) return
          renderCharacter(items.find(item => item.isActive) || null)
        }))
        subscriptions.push(next.members.onChanged(items => {
          if (generation !== connectionGeneration) return
          renderMembers(items)
        }))
        subscriptions.push(next.permissions.onChanged(summary => {
          if (generation !== connectionGeneration) return
          renderPermissions(summary)
        }))
        subscriptions.push(next.session?.onClosed?.(() => {
          if (generation !== connectionGeneration || manuallyClosed) return
          scheduleReconnect({ code: 'SESSION_EXPIRED', message: 'Embed session closed' })
        }))

        // onChanged 不保证为新 Session 补发当前状态。握手成功后主动读取一次。
        const initialState = await next.connection.getState()
        if (generation === connectionGeneration) {
          showStatus(
            initialState.state,
            initialState.latencyMs == null ? '' : `${initialState.latencyMs} ms`
          )
        }

        await refresh(next).catch(error => {
          output.textContent = `${error.code || 'ERROR'}: ${error.message}`
          throw error
        })
        return next
      }).catch(error => {
        scheduleReconnect(error)
        throw error
      }).finally(() => {
        connecting = null
      })

      return connecting
    }

    function renderCharacter(item) {
      character.textContent = item
        ? `${item.displayName} (${item.id})`
        : '未选择角色'
    }

    function renderMembers(items) {
      members.textContent = items.length
        ? items.map(item => `${item.displayName} (${item.userId})`).join('\n')
        : '无人在线'
    }

    function renderPermissions(summary) {
      permissions.textContent = JSON.stringify({
        worldRole: summary.worldRole,
        isWorldOwner: summary.isWorldOwner,
        isWorldAdmin: summary.isWorldAdmin,
        isSystemAdmin: summary.isSystemAdmin,
        canManageWorld: summary.canManageWorld
      }, null, 2)
    }

    function renderAdmins(itemsOrError) {
      admins.textContent = Array.isArray(itemsOrError)
        ? (itemsOrError.length
          ? itemsOrError.map(item => `${item.displayName} [${item.role}] (${item.userId})`).join('\n')
          : '暂无 World 管理员')
        : String(itemsOrError)
    }

    async function refresh(activeClient) {
      const [currentCharacter, onlineMembers, context, permissionSummary] = await Promise.all([
        activeClient.characters.getCurrent(),
        activeClient.members.list({ scope: 'online' }),
        activeClient.context.get(),
        activeClient.permissions.getCurrent()
      ])
      renderCharacter(currentCharacter)
      renderMembers(onlineMembers)
      renderPermissions(permissionSummary)

      if (!context.capabilities.includes('world.admins.read')) {
        renderAdmins('未授予 world.admins.read')
      } else {
        try {
          renderAdmins(await activeClient.members.list({ scope: 'world-admins' }))
        } catch (error) {
          renderAdmins(`${error.code || 'ERROR'}: ${error.message}`)
        }
      }
    }

    async function useClient(operation) {
      try {
        return await operation(await connect())
      } catch (error) {
        if (error?.code && retryableCodes.has(error.code)) {
          scheduleReconnect(error)
        }
        throw error
      }
    }

    document.querySelector('#set').onclick = async () => {
      try {
        const saved = await useClient(api =>
          api.storage.set(key.value, JSON.parse(value.value))
        )
        output.textContent = JSON.stringify(saved, null, 2)
      } catch (error) {
        output.textContent = `${error.code || 'ERROR'}: ${error.message}`
      }
    }

    document.querySelector('#get').onclick = async () => {
      try {
        const document = await useClient(api => api.storage.get(key.value))
        output.textContent = JSON.stringify(document, null, 2)
      } catch (error) {
        output.textContent = `${error.code || 'ERROR'}: ${error.message}`
      }
    }

    document.querySelector('#delete').onclick = async () => {
      try {
        const result = await useClient(api => api.storage.delete(key.value))
        output.textContent = JSON.stringify(result, null, 2)
      } catch (error) {
        output.textContent = `${error.code || 'ERROR'}: ${error.message}`
      }
    }

    // MessagePort 巡检。宿主 WebSocket 离线时保留 Client，等待宿主自动恢复。
    window.setInterval(() => {
      void useClient(api => api.connection.getState())
        .then(state => showStatus(state.state))
        .catch(() => {})
    }, 15_000)

    window.addEventListener('online', () => void connect().catch(() => {}))
    window.addEventListener('beforeunload', () => {
      manuallyClosed = true
      cleanupSubscriptions()
      try { client?.close?.() } catch {}
    })
    void connect().catch(() => {})
  </script>
</body>
</html>
```

重连规则：`HANDSHAKE_FAILED`、`SESSION_EXPIRED`、`CONTEXT_CHANGED`、`TIMEOUT`、`WS_OFFLINE`、`INTERNAL_ERROR` 属于瞬时连接错误，使用指数退避重新调用 `SealChatEmbed.connect()`；每次新连接都要重新订阅事件，并主动调用一次 `connection.getState()` 初始化当前连接态。`ORIGIN_DENIED`、`CAPABILITY_DENIED`、`PERMISSION_DENIED`、`CONFIG_ERROR` 等配置/权限错误不应无限重试，应先修正 iForm 或 URL 配置。宿主 WebSocket 短暂离线时，SDK Client 可保留，按 `connection.onChanged()` 更新状态并等待宿主恢复；`session.onClosed()` 则表示旧 Session 已失效，必须丢弃旧 Client 后重连。

## 6. 开发约定

- 页面卸载前执行各订阅返回的取消函数；需要主动终止时调用 `sealchat.close()`。
- 所有 UI 都要允许 `currentUser`、`currentMember`、`currentCharacter` 为 `null`。
- 收到 `context.onChanged()` 后，用新 Context 更新权限与当前角色。
- 新 Session 握手成功后，先注册 `connection.onChanged()`，再主动 `connection.getState()` 初始化一次；不要假设宿主会自动推送初始 `connection.changed`。
- 更新已经存在的共享对象时优先传有效的 `ifRevision`，避免多人修改静默覆盖；首次创建 key 时省略该选项，不传 `null` 占位值。
- 不用 Storage 模拟高频消息流；不用 Event 保存必须恢复的数据。
- 不缓存或猜测 `channelId`、`formId`；以当前 Session 返回值为准。
- 不向 iframe 暴露 token、内部错误栈、任意 HTTP API 或原始 WebSocket。
- 频道 iframe 可能处于 sandbox；不要使用 `window.alert()`、`window.confirm()`、`window.prompt()`，确认交互改用页面内 HTML `<dialog>` 或其他 DOM UI。
