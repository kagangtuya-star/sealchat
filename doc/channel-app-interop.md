# 频道应用互操作（App Interop）

同一世界中的应用可以代当前用户调用另一个应用公开的业务方法，或读写其明确共享的 Storage 前缀。没有 SQL、任意表、凭据转交或跨世界入口。涉及业务规则时优先用 RPC，例如扣血动作由角色应用自己检查角色归属，而不是让调用者直接改 HP。

## 声明与审批

角色应用 `demo.character` 的 manifest 片段：

```json
{
  "interop": {
    "apiVersion": "1.0.0",
    "exports": {
      "rpc": {"character.get": {"access": "read"}, "character.damage": {"access": "write"}},
      "storage": [{"prefix": "public/", "access": "read"}, {"prefix": "shared/", "access": "readwrite"}],
      "events": ["character.changed"]
    }
  }
}
```

战斗应用的 manifest 片段：

```json
{
  "interop": {
    "imports": {
      "demo.character": {
        "apiVersion": "^1.0.0", "required": true,
        "rpc": ["character.get", "character.damage"],
        "storage": [{"prefix": "shared/", "access": "readwrite"}],
        "events": ["character.changed"]
      }
    }
  }
}
```

两端分别审批导入、导出。声明不等于批准，批准不代替用户权限。`apiVersion` 是接口版本，不是应用包版本。目标后端还须用 `sealchat.rpc.handle` 注册对应方法，申请其自身使用的后端能力。可在方法中声明 `inputSchema`、`outputSchema`，服务端会校验参数和结果。输出校验失败不撤销已提交的写入。

## 解析与绑定

使用 manifest 的稳定 `appId`，不是名称、包版本或世界安装记录 ID。仅有一个可访问候选时可直接解析；否则 `APP_AMBIGUOUS` 返回 `details.total` 和最多 20 个安全候选。用 `scope`、`channelId` 缩小范围，或明确给出 `instanceId`。频道实例在目标频道执行；世界实例默认沿用来源频道，可显式指定同世界可读频道。

```ts
const apps = client.apps
const ref = { appId: 'demo.character', instanceId: selectedInstanceId }
const party = await apps.resolve(ref)
const contract = await party.describe()
await apps.bind('party', ref, { level: 'personal' })
const saved = await apps.bound('party')
const hp = await saved.call('character.get', { id: 'bob' })
```

主站可在用户操作时调用 `apps.pick('demo.character')`，取消返回 `null`；无选择器环境用 `apps.list()` 自行展示选项。绑定属于来源实例，个人优先于实例级，实例级变更需相应管理权限。绑定只记录实例，不保存凭据或临时执行频道；目标失效需重新选择，不能静默改指另一实例。用 `apps.bindings()` 检查，`apps.unbind('party')` 删除。

## 委托与存储

前端通过当前会话，后端通过前台用户执行中的 `sealchat.apps` 发起调用。目标通过 `ctx.executionUser`、`ctx.channelId`、`ctx.caller`、`ctx.readOnly`、`ctx.requestId` 获取上下文。不要从业务参数采信用户或权限。后台事件、定时器没有可代用的用户；委托不能再调 `apps.*`。只读方法禁止宿主写入、计时器和套接字副作用，不等于隔离 JS 全局变量。

```ts
const key = 'shared/initiative'
const old = await party.storage.get(key)
await party.storage.set(key, 12, { ifRevision: old?.revision ?? 0, requestId })
const page = await party.storage.list({ prefix: 'shared/', limit: 20 })
```

读写仅限双方批准的前缀交集，保留键不可见。写入和删除必须带 `ifRevision`；0 表示要求不存在。`REVISION_CONFLICT` 时重新读取并处理冲突。分页沿用同一调用者、目标、前缀和返回的 `cursor`。

写 RPC 和存储写可附 `requestId`（1 至 128 位字母、数字、点、下划线、冒号或短横线）。同一次动作复用原 ID、目标、上下文和参数；更换参数会得到 `IDEMPOTENCY_CONFLICT`。服务进程在完成后保留约 10 分钟，重启或多进程间不提供持久去重。`RESULT_UNKNOWN` 表示可能已执行，先核对状态，不要自动换 ID 重试。多个操作不构成分布式事务。

## 事件

目标后端调用 `sealchat.interop.publish('character.changed', payload)`，目标前端可用 `client.apps.publish`。来源前端通过 `const off = await party.on('character.changed', handler)` 订阅，离开时调用 `off()`。每会话最多 32 个订阅，每发布实例每秒最多 20 条。事件不是持久队列，重连后重新读取状态。

来源后端初始化时用 `sealchat.interop.on('demo.character', 'character.changed', handler)` 注册后台处理器。后台接收范围按同世界应用导入授权，而非前端的某一用户绑定；只发布可向已批准订阅方共享的通知，不广播私有数据。

## CLI 和 MCP

使用登录用户的 MCP 凭据，不使用 External Token。`channel_app_interop_read`、`channel_app_interop_write` 需要对应 `channel_app:invoke:read`、`channel_app:invoke:write`；存储另需 `channel_app:storage:read` 或 `channel_app:storage:write`。CLI 调用写方法前先读取描述，需同时有读取权限。旧凭据不会自动扩权。

```bash
sealchat app list --interop --world W
sealchat app instances demo.character --world W
sealchat app inspect demo.character --world W --instance I
sealchat app call demo.character character.damage --world W --instance I --params '{"id":"bob","amount":3}' --request-id hit-1 --yes
sealchat app storage set demo.character shared/initiative --world W --instance I --value 12 --if-revision 0 --request-id init-1 --yes
sealchat app binding set party demo.character --world W --source-instance S --instance I --yes
```

存储键是位置参数；`--key` 保留给认证。交互写需确认，非交互写需 `--yes`。普通 `app list` 行为不变。

## 本地工作区

在 CLI 源码仓库构建后执行：

```bash
node dist/cli/bin.mjs app dev examples/interop --workspace
node dist/cli/bin.mjs app test examples/interop --workspace --json
```

`dev/scenario.json` 中 `worlds[].apps[].manifest` 填工作区根目录下各项目的 `manifest.json` 相对路径。多实例客户端在 `dev/test-cases.json` 中用 `client` 和 `instance` 联合指定来源。示例覆盖选择冲突、跨频道扣血、权限拒绝、重复请求和治疗。开发环境不访问生产数据；最终权限和协议以真实服务验证为准。

本地跨应用 RPC 仅校验常用 Schema 子集：类型、必填和对象属性、额外属性、数组元素、枚举、常量、数值上下界及字符串长度。遇到未支持的关键字会在执行前返回 `NOT_SUPPORTED`，复杂契约请在真实服务上验证。
