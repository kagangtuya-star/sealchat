# 小剧场回访（Theater Replay）契约

状态：P1、P2、P3 代码已实现（2026-12-07，当前工作区），真实浏览器端到端音频/视效与匿名访问验收待补。本文是存储、事件、编译和接口的契约；实现进度与验证范围见第 9 节。实现与本文冲突时先改本文再改代码。

## 0. 背景与原则

旧"回访 V3"已废弃（见 `docs/[no  use]小剧场回访交接-2026-11-26.md`）。废弃原因：过重、实现复杂、与 LOG 发布严重耦合（装饰级媒体时钟、网页变体在线观测、公开 key 改写、必须有对白才能回放）。本设计的原则：

1. **录像机模型**：管理员按频道开录或停录，只录必要的变化。
2. **消息不复制，按区间投影**：编辑、换立绘、重排、插入、TTS 重新生成都自动跟随。
3. **舞台录结果，不录命令**：按实体存快照差量，和 mutation 类型解耦。
4. **能推导的就不录**：关键词特效、打字效果、转场动画都在播放端推导。
5. **以对白为节拍，不以墙钟为时间轴**：AVG 风格的点击推进；真实时间只用于节拍内的相对偏移和音频定位。
6. **录制失败不影响业务**：日志写入失败只记指标，不回滚 mutation、消息或音频操作。

### 明确不做

编辑 UI；拖拽轨迹；施工或编辑态；打字预览和光标；网页 iframe 的内部状态；随机效果逐帧录制（用 `triggerId` 作种子）；录制提示；旧数据补录；与 LOG 发布耦合。

### 依赖的现有事实

| 事实 | 位置 |
|---|---|
| 前端只使用世界级小剧场房间（`scopeType: 'world'`, `channelId: ''`） | `ui/src/views/theater/host/TheaterView.vue:350`、`model.TheaterRoomCreateWorldIfMissing` |
| 现场客户端收到 `theater.mutation.applied` 后按 revision 重新拉取整份快照，前端没有 mutation reducer | `ui/src/views/theater/sync/TheaterSyncClient.ts:858` |
| 所有舞台写入提交后都会调用 `EnqueueTheaterMutation`（普通 mutation、快照恢复、各类导入） | `service/theater_outbox.go:42` |
| 观察者视角快照会排除施工场景 | `service/theater_snapshot.go:24` |
| 消息发送时冻结外观，编辑时同步更新 | `MessageModel.SenderTheaterPresentation` |
| TTS 按 `EditCount` 判定有效性 | `model/message_tts.go` `ValidTTS` |
| 消息 `DeletedAt`、`IsDeleted` 是普通字段，删除后行仍在 | `model/db.go:38`、`model/message.go` |
| 频道消息排序键是 `display_order, created_at, id`，并且存在重新平衡 | `model.RebalanceChannelDisplayOrder` |
| 资源保留：回收时跳过 `expires_at IS NULL` 的保留标记 | `service/theater_resource_gc.go:243` |
| 音频批量清理按 `usage.Referenced` 计算 `SafeToDelete` | `service/audio_domain.go:2902` |

## 1. 术语

- **档案（Archive）**：一个世界一档，永久保存，只有主动删除才会消失。
- **分段（Take）**：一个频道的一次开录到停录。同一频道再次开录时追加新分段。多个频道可以同时录制。
- **日志（Journal）**：世界级的只追加事件流，只在至少有一个分段正在录制时写入。
- **锚点（Anchor）**：事件发生时某个在录分段所在频道的最后一条消息 ID，任何消息类型都可以作锚点。
- **节拍（Beat）**：播放的最小推进单位，分为消息节拍和纯舞台节拍。
- **BeatSource**：产出有序节拍的来源。P1 到 P3 只有"分段区间"一种实现；以后的 LOG 跨频道编排作为第二种实现，本期不做，但接口按此留出。

## 2. 存储

表名统一使用 `theater_replay_` 前缀，避免与 V3 遗留名（`replay_v3_events`、`log_replay_windows`）冲突。新模型在 `model` 的 AutoMigrate 列表中注册（参照 `model/theater.go:344` 附近）。

```go
// theater_replay_archives：一个世界一档
type TheaterReplayArchiveModel struct {
    StringPKBaseModel
    WorldID      string // 唯一键
    ShareEnabled bool
    ShareSlug    *string // 唯一键（允许为 NULL）；关闭分享时保留，重置时重新生成
    CreatedBy    string
}

// theater_replay_takes
type TheaterReplayTakeModel struct {
    StringPKBaseModel
    WorldID         string // 索引
    ChannelID       string // 索引
    Status          string // recording | stopped
    StartAfterMsgID string // 开录时频道最后一条消息（不包含）；空表示从频道开头
    EndMsgID        string // 停录时频道最后一条消息（包含）；录制中为空表示没有上界
    BaseEventID     int64  // 开录时写入的 keyframe 事件 ID
    StartedAt       time.Time
    StoppedAt       *time.Time
    CreatedBy       string
}

// theater_replay_events：只追加；自增 ID 即为全局顺序
type TheaterReplayEventModel struct {
    ID      int64     // 自增主键；同一世界内按 ID 排序就是事件顺序
    WorldID string    // 索引 (world_id, id)
    At      time.Time // 服务端时间（毫秒精度）
    Kind    string    // keyframe | stage_diff | audio | fx | network_music | presentation
    Anchors string    // JSON 对象 {"<takeId>": "<msgId>"}；msgId 为空表示频道无消息
    Payload []byte    // keyframe 为 gzip 压缩的 JSON，其余为 JSON
}

// theater_replay_resource_refs：(world_id, kind, resource_id) 联合唯一
type TheaterReplayResourceRefModel struct {
    WorldID    string
    Kind       string // theater_resource | audio_asset
    ResourceID string
    CreatedAt  time.Time
}
```

保留标记复用 `TheaterResourceHoldModel{ResourceID, SnapshotID: "replay:"+worldID, ExpiresAt: nil}`，只覆盖 `theater_resource` 类引用。`audio_asset` 类引用通过 `usage.Referenced` 生效，见第 7 节。

## 3. 事件 Payload（v1）

所有 payload 都带 `"v":1`。读取时忽略未知字段，并兼容缺省字段。

### 3.1 舞台实体扁平化

舞台状态用 **扁平实体表** `map[path]json` 表示，由清洗后的 `TheaterSharedSnapshot` 拆分而来：

| path | 内容 |
|---|---|
| `root/activeSceneId` | 当前场景 ID 或 null |
| `root/liveState` | `LiveState` |
| `root/dialogueController` | `DialogueController` |
| `root/dialogueControllerTemplate` | `DialogueControllerTemplate` |
| `root/sceneFolders` | `SceneFolders` |
| `scene/<sceneId>` | 场景快照，**不含** `objects` |
| `object/<sceneId>/<objectId>` | 场景内的对象 |
| `persistent/<objectId>` | 常驻对象 |
| `character/<id>` | 角色对象 |
| `resource/<id>` | 资源公开信息 |

播放端（以及服务端编译时）把扁平表还原成 `TheaterSharedSnapshot`，交给现有渲染器。

### 3.2 各类事件

```jsonc
// keyframe：gzip 压缩，整体替换状态
{"v":1,"entities":{"<path>": <json>, ...}}

// stage_diff：按实体整体替换或删除
{"v":1,"upsert":{"<path>": <json>},"delete":["<path>"]}

// audio：清洗后的 AudioPlaybackStateSnapshot（去掉 UpdatedBy）
{"v":1,"scopeType":"world|channel","scopeId":"","channelId":"","sceneId":null,
 "tracks":[/* model.AudioTrackState */],"isPlaying":true,"position":0,"basePositionSec":0,
 "capturedAtMs":0,"loopEnabled":false,"playbackRate":1,"worldPlaybackEnabled":true,"revision":0}

// network_music：本分段有效的广播；停止时 current 为 null。at 是采样时间，started 是播放时钟基点，单位均为毫秒。
{"v":1,"at":1797700001000,"current":{"id":"broadcast-id","title":"曲名","platform":"网易云音乐",
 "url":"https://music.163.com/song?id=123","started":1797700000000,"position":0,"paused":false}}

// fx：动作触发的特效；配置从当时的舞台状态中取，triggerId 作随机种子
{"v":1,"effectId":"","sceneId":"","triggerId":""}
```

单条 `stage_diff` 压缩前超过 256KB 时，改写为一条 `keyframe`。

`presentation` 只记录演出管理器已经执行的观众可见结果。`patch.layers` 是背景、前景、粒子、幕板的稀疏引用，空字符串清除该层；`transitionMs` 仅在顺播时使用。`initial: true` 的开录基线直接进入起始状态，不占节拍。`play` 包含 `scope`、`target`、`executionId` 和特效 `ref`，`stop` 在同一作用域按目标停止，省略目标则全部停止。模板、序列和管理操作本身不入档。

文字触发的世界演出仅在同步首组与当前消息锚点一致时记 `onMessage: true`。编译时将紧随该可见消息的连续即时演出放到该句前奏末尾，不跨越其他事件；延迟步骤仍按普通事件处理。场景序列的本地普通特效由回访端按存档中的 `theaterSequences` 和顺播对白匹配，仅执行 `effect.play`，文字特效沿用录制的 `fx`，不执行组件动作或切场。跳转、快进、切场清除待播步骤与计数。

每个分段首次引用资源时随事件写入 `definitions`，后续只存引用。编译时按最终节拍顺序折叠图层引用，复用检查点间隔；成员和公开分页可选返回 `presentation: { layers, resources }`，仅含页首状态和本页需要的资源，事件中不再附定义。跳转不补播瞬时特效。公开素材沿用 `assets/:kind/:id`，新增 `glass`、`particle`、`board`，校验分享和世界档案引用；成员幕板图片使用 `worlds/:worldId/theater-replay/takes/:takeId/assets/board/:id`。

## 4. 录制器

### 4.1 生命周期

- **开录** `start(world, channel)`：频道必须属于该世界且处于活动状态。如果该频道已有 `recording` 分段，幂等返回已有分段。否则依次执行：
  1. 不存在档案时创建档案；
  2. 读取频道最后一条消息作为 `StartAfterMsgID`；
  3. 构建当前清洗后的舞台状态，写入一条 `keyframe`（锚点只包含新分段）；
  4. 回填 `BaseEventID`；
  5. 刷新内存中的"在录分段集合"。
- **停录** `stop(world, channel)`：先同步冲刷该世界待合并的舞台差量；再写入 `EndMsgID` = 频道当前最后一条消息、`Status=stopped`、`StoppedAt`。
- 新分段开录或停录时，前置冲刷失败则返回失败，不改变在录集合、分段边界或原锚点；管理员可以重试。现场 mutation 和音频更新不受影响。
- 在录分段集合在内存中按世界缓存，开录、停录、删档时失效；服务启动时从 `status=recording` 的分段恢复。
- **频道被删除或归档**：分段保留，编译时返回空结果，不报错。

### 4.2 舞台差量

- **挂钩**：`EnqueueTheaterMutation(mutationID)` 之后通知录制器。录制器根据 mutation 行找到房间，**只处理世界房间**（`ChannelID == ""`），并且只在该世界有在录分段时继续。
- **防抖**：按世界在最后一次 mutation 后等待 400ms；连续拖拽只录结束后的状态。**锚点在合并窗口打开时（第一条 mutation 到来时）采集**，后续 mutation 只重置计时，不重采锚点，避免窗口期内新发的消息把舞台变化错误地锚定到自己之后。已启动的旧计时回调通过代次检查失效。
- **冲刷**（同一世界的冲刷互斥执行）：
  1. 构建观察者视角快照，带资源，并应用与非管理员相同的施工态过滤。复用 `getTheaterSnapshot` 的投影逻辑，不经过权限检查入口。
  2. 扁平化后逐实体计算哈希，与内存中该世界上一次录制的扁平表比较。
  3. 有变化就写一条 `stage_diff`；内存中没有上一份状态时（服务重启后）写 `keyframe`。
  4. 更新内存状态。
- **清洗**：去掉编辑器状态、管理员后台施工内容（与非管理员一致：开启施工遮罩时锁定为成员可见的施工替身场景）、交互能力（对象与场景 `surfaceEmbeds` 交互位、URL 动作、绑定等）。资源只保留 `resourceId` 和公开元数据，去掉临时签名 URL。

### 4.3 非舞台事件

- **网络音乐**：开录事务在初始关键帧后写入当时有效的广播。之后仅在广播操作成功后，冲刷待写的舞台差量，按分段记录 `network_music`。频道替换世界广播时，其他在录频道收到停止；不恢复先前被替换的广播。详见 [网络音乐](network-music.md)。

- **音频**：在 `AudioUpsertPlaybackState` 成功之后录制。世界作用域的音频锚定到全部在录分段；频道作用域的音频只锚定到该频道的在录分段；没有匹配的分段时不写。
- **音频去噪**：按分段和作用域比较回放状态，忽略 revision、采样时间、世界音频的提交来源频道及无素材轨道；连续空状态不录。按上一状态的时钟推导进度，250ms 内的正常推进不录，保留真实的播放、暂停、清空、切歌、音量、循环、速率和跳转变化。世界停止状态只在此前存在世界音频时记录；切回已配置的另一作用域仍记录。重启时从已有事件恢复比较基线，写入失败不推进基线。
- **特效**：普通动作中的 `effect.play` 通过 `TriggerTheaterAction` 录制；MCP 直接动作在 `TheaterMCPExecution.Execute` 取得成功特效结果后录制，序列沿用对应动作入口。当前 `TriggerTheaterActionBatch` 仅支持 `object.toggle`，不会产生特效结果，其舞台变化经 outbox 录制。
- **特效去重**：同一分段内相同 `(triggerId, effectId, sceneId)` 只记一次；不同触发 ID 的重复演出保留。
- **顺序保证**：写入有效的 `audio`、`fx` 之前，**先同步冲刷该世界待合并的舞台差量**，保证"先切场景再放特效"在日志中的顺序正确。被去噪／去重过滤的事件不提前冲刷舞台，避免打断连续编辑的合并窗口。
- 前置冲刷失败时保留待写舞台及原锚点，跳过本次 `audio` / `fx` 录制，不推进去噪基线；下一次有效通知可重试。
- **播放列表自动切歌**：前端自动切到下一首时补报一次播放状态（走现有的状态更新接口），这样切歌也会被录制。

### 4.4 锚点采集

对每个在录分段 `t` 执行：`SELECT id FROM messages WHERE channel_id = t.ChannelID ORDER BY display_order DESC, created_at DESC, id DESC LIMIT 1`。不过滤消息类型，被删除、OOC 的消息同样可以作锚点。

### 4.5 资源引用

每条事件写入后，扫描 payload 里的 `resourceId`（舞台）和 `assetId`、`playlistAssetIds`（音频），增量 upsert 到 `theater_replay_resource_refs`；`theater_resource` 类引用同时 upsert 保留标记。TTS 和消息附件**不进入**引用表。

### 4.6 失败隔离

录制器内部的任何错误（构建快照、写库、gzip）只记日志和 `RecordTheaterMetric`，不向调用方返回错误，不影响原事务。

## 5. 节拍编译（服务端，`BeatSource = 分段区间`）

### 5.1 消息区间

1. 把 `StartAfterMsgID` 和 `EndMsgID` 解析为当前排序键 `(display_order, created_at, id)`。边界消息即使已删除也能解析；如果边界行已不存在（硬删除），退化为按分段的 `StartedAt`、`StoppedAt` 与 `created_at` 比较。
2. 查询该频道排序键在 `(start, end]` 内的消息，过滤条件：`is_deleted = false`、`is_revoked = false`、`is_whisper = false`、`ic_mode <> 'ooc'`、`is_archived = false`。BOT、骰子、导入消息都保留。
3. 消息内容、外观、TTS、内嵌组件全部取当前值，形成投影。

### 5.2 事件落位

1. 读取 `world_id = 分段.WorldID` 且 `id >= 分段.BaseEventID`、并且 `Anchors` 包含本分段的事件。
2. 把每个事件的锚点消息解析为当前排序键 `k`。锚点为空时 `k` 等于区间起点；锚点行不存在时，用事件的 `At` 在区间消息的 `created_at` 中定位。
3. 事件按 `(k, id)` 排序，落进它后面第一个消息节拍之前的"间隙"。`k` 早于第一条消息的事件进入开场间隙；`k` 晚于最后一条消息的事件进入收尾间隙。
   分簇前按落位顺序过滤无效音频、重复特效和未改变折叠状态的舞台差量／关键帧。旧档案也执行相同过滤，不删除原始日志。舞台录制及旧日志读取均清除位置锁定、场景锁定和网格吸附等编辑配置；保留影响图片适配的比例锁定。
4. **间隙内分簇**：相邻两个事件的 `At` 相差超过 **2000ms** 时切开成新簇。最后一簇作为下一个消息节拍的**前奏**（玩家点击推进时先播前奏，再显示对白）；前面的各簇各自成为独立的**纯舞台节拍**；收尾间隙的所有簇都成为纯舞台节拍。
5. 簇内每个事件的偏移按落位顺序取单调非递减值：`offset = clamp(At − 簇首 At, prevOffset, 3000ms)`（重排导致录制时间倒退时，不得反转落位顺序；播放端亦按数组顺序串行推进）。

### 5.3 状态折叠

- 从分段的 `BaseEventID` keyframe 开始，**按落位后的顺序**折叠：`keyframe` 整体替换，`stage_diff` 逐实体替换或删除。消息重排后舞台变化跟随锚点消息移动，这就是"跟随新顺序"的语义；接受被移动的实体在局部偏离录制时的状态。
- 音频状态同样按落位顺序取"最近一条作用域覆盖本频道的 `audio` 事件"（世界作用域 `scopeId == worldId` 或频道作用域 `scopeId/channelId == channelId`）。P2 起编译按 5.4 节填充 `pageStartAudio` 与每拍的 `audio`。

### 5.4 音频定位（P2）

网络音乐独立于 `audio`。私有和公开分页均可携带 `pageStartMusic`（首拍前）和 `beats[].networkMusic`（本拍事件全部执行后），结构同 `network_music.current`，缺省表示无广播。按落位顺序取最近一次状态，未暂停时在 `position` 上加 `max(0, t_ref_ms - started)`。顺播按 `prelude` / `events` 的 `offsetMs` 应用；跳转使用目标拍最终状态，不依赖实时接口。旧档案没有此字段，不需要迁移。

节拍 `b` 的参考时间 `t_ref`：纯舞台节拍取簇首 `At`；消息节拍取消息的 `created_at`，按直接相邻节拍夹逼——以前一拍 `t_ref` 为下界 `lo`、下一拍原始时间为上界 `hi`：当 `lo ≤ hi` 时夹在 `[lo, hi]` 之间；当下一拍本身时间倒序（`hi < lo`）时仅保留下界 `≥ lo`，不被远处非相邻节拍拉偏。

```
S       = 截至 b（含本拍前奏/事件）最近的、作用域覆盖本频道的 audio 事件（落位顺序）
elapsed = max(0, t_ref − S.capturedAt) × rate   // 轨道 playbackRate ≤ 0 时先继承有效 S.playbackRate，再兜底 1
pos     = basePos + elapsed
          开启循环且 duration > 0 时：pos mod duration
          未循环且 duration > 0 且 pos ≥ duration 时：该轨视为已结束（ended=true, isPlaying=false, position=duration）
          duration 缺失（≤ 0）时不取模
```

`duration` 批量取自 `AudioAsset.duration`。`pageStartAudio` 取本页首拍（含其前奏/事件）之前的音频状态在首拍 `t_ref` 处的定位结果。

规则是"跳转或进入时精确定位，连续播放时让音乐自然往下走"：首次进入分段首拍与跳转到该拍一致采用服务端定位后的 `beat.audio`；后续顺序播放时只有轨道集合或资源变化才重新定位，同轨道集合下仅音量／静音／暂停变化时平滑更新而不重新定位。

### 5.5 分页、缓存与游标

- 每页默认 100 个节拍，最多 200 个。每页携带 `pageStartState`：本页第一个节拍（包括其前奏）之前的折叠结果，是 `TheaterSharedSnapshot` 的扁平表；以及 `pageStartAudio`：本页第一个节拍（包括其前奏）之前的音频定位结果。
- **编译版本** `version`：当前使用 `v5` 算法标识，哈希覆盖分段边界与状态、世界日志最大事件 ID，以及区间消息的 ID、`display_order`、更新时间、编辑次数、版本、TTS 状态和锚点排序键。重排或重新平衡即使不更新 `updated_at`，也会使版本变化；去噪与编译规则升级同样使旧游标失效。
- 编译结果（节拍骨架 + 每 100 拍一个折叠检查点）放进内存 LRU，键为 `(takeId, version)`。
- 游标是不透明字符串 `{version, beatIndex}`。版本不匹配时返回 409，错误码 `theater_replay_stale`；客户端用当前所在消息调用 `locate` 重新定位。

### 5.6 页结构

```jsonc
{
  "take": {"id":"", "channelName":"", "startedAt":"", "stoppedAt":null, "status":""},
  "version": "",
  "cursor": "", "next": "",            // next 为空表示已到末页
  "totalBeats": 0, "pageStartIndex": 0,
  "pageStartState": {"<path>": <json>},
  "pageStartAudio": null,              // P2：TheaterReplayAudioState | null
  "beats": [
    {
      "kind": "message" | "stage",
      "index": 0,
      "prelude": [ /* 事件，见下 */ ],   // 仅 message 节拍有前奏；stage 节拍的事件放在 events
      "events": [ /* {id, kind, offsetMs, payload(stage_diff/fx/audio 已解压)} */ ],
      "message": { /* 消息投影：与频道消息接口相同的序列化，含发送者、角色、头像、presentation、tts、widget、附件 */ },
      "audio": {                       // P2：进入或跳转用；无音频事件时为 null
        "scopeType": "world|channel", "scopeId": "",
        "tracks": [ /* AudioTrackState 字段 + 已定位 position + ended? */ ],
        "positionSec": 0, "isPlaying": true, "loopEnabled": false, "playbackRate": 1
      }
    }
  ]
}
```

私有接口和公开接口返回同一结构。编译结果在内部分为"内容层"和"内部 ID 层"，公开接口只输出投影后的内容（见第 6 节）。

## 6. API

### 6.1 私有（`/api/v1`，需要登录）

| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| GET | `/worlds/:worldId/theater-replay` | 世界成员 ∩ 频道可读 | 档案状态、当前用户可读频道的分段列表与在录频道、分享状态（slug 只返回给管理员） |
| POST | `/worlds/:worldId/theater-replay/channels/:channelId/record` | 世界管理员 | `{"action":"start"\|"stop"}`，幂等 |
| PATCH | `/worlds/:worldId/theater-replay/share` | 世界管理员 | `{"enabled":bool,"resetSlug":bool,"slug":string}`：开关分享、重置随机 slug 或自定义 slug（4–64 位 `[A-Za-z0-9_-]`，首字符为字母或数字，全局唯一）；关闭时保留已有 slug，重置时生成新随机串并使旧链接立即失效 |
| DELETE | `/worlds/:worldId/theater-replay` | 世界管理员 | 删除档案、分段、日志、引用和保留标记 |
| GET | `/worlds/:worldId/theater-replay/takes/:takeId/beats?cursor=&limit=` | 世界成员 ∩ 频道可读 | 节拍分页 |
| GET | `/worlds/:worldId/theater-replay/takes/:takeId/locate?messageId=` | 世界成员 ∩ 频道可读 | 返回包含该消息的页游标和节拍下标 |

权限判定使用 `IsWorldAdmin`、`IsWorldMember`（`service/world.go:1046`）以及频道读取权限 `CanReadChannelByUserId` / `readableChannelIDsByUserID`（`service/channel.go:145`），确保受限（非公开）频道的回访不会对无频道读取权限的世界成员越权暴露。

### 6.2 公开（P3，免登录）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/public/theater-replay/:slug` | 清单：世界名、频道名、分段列表（不含 `worldId`、`channelId`、`userId`） |
| GET | `/public/theater-replay/:slug/takes/:takeId/beats` | 同私有接口分页结构，但只输出内容层投影（不输出 `worldId`、`channelId`、`userId` 等管理用标识；舞台受管资源地址改写为公开代理路径） |
| GET | `/public/theater-replay/:slug/takes/:takeId/locate` | 同私有接口 |
| GET | `/public/theater-replay/:slug/assets/:kind/:id` | 资源代理（`kind`: `theater_resource`、`audio_asset`、`attachment`、`tts`；`theater_resource` 与 `audio_asset` 支持可选 `?variant=`，`tts` 的 `:id` 支持 `messageId` 或有效 `audioResourceId`），授权规则见下 |

公开规则：

- 分享关闭或 slug 不存在时，全部公开接口一律返回 404（先核验分享状态，再校验查询参数或资源类型）。
- **显示内容与私有页一致**：用户名、用户头像、角色名、角色头像都显示。不额外输出 `worldId`、`channelId`、`userId` 等管理用标识（包括骰子视觉载荷 `diceVisual`、Satori/TipTap 提及节点中的用户 ID、舞台对象中的内部表面链接与敏感查询凭据）；分段 ID 和消息 ID 可以出现。引用消息（`quote`）仅限当前分段区间内可见消息，越界引用不输出正文、身份或 TTS。
- 公开音轨与页响应附带本页使用的音频格式标识（含页首状态、音频事件、舞台特效和切场音效，不暴露存储 key）。公开播放器以 `credentials: 'omit'` 取得音频 Blob 后播放；代理仍支持 Range，但当前播放器需下载完整音频后起播。使用跨域 S3/CDN 重定向时，媒体端须允许回访站点的 CORS 读取。
- 资源授权：
  - `theater_resource`：必须在本世界的引用表中且归属本世界舞台房间；
  - `audio_asset`：必须在本世界的引用表中且当前属于公共音频库（`common`）或本世界（`worldId` 匹配）；
  - `attachment`（正文结构化富文本图片/文件节点、头像、装饰、外观素材）：必须属于某个活跃分段区间内**当前可见**的消息的结构化附件或明确头像／外观字段，不接受纯文本字符串匹配；
  - `tts`：必须属于某个活跃分段区间内**当前可见**的消息且 `ValidTTS` 有效，由服务端流式输出，缺文件统一返回固定 404。
- 实现时优先复用现有的 observer 和公开资源读取逻辑。
- **失效边界**：消息撤回／删除、关闭分享、重置 slug 或删档后，公开回访接口与资源代理立即返回 403/404，不再签发新访问；本地存储与服务端流式 `tts` 即时阻断。为避免公开大媒体流量压垮自托管服务器，`theater_resource`、`audio_asset`、`attachment` 在 S3 模式下仍走重定向，但私有 S3 桶对公开回访签发短时预签名（60s）；显式配置公开 CDN 域名（`publicExplicit`）及全站既有 `/api/v1/attachment/:id` 兼容入口遵循站点原有存储与公开策略。不提供"冻结定稿"。

## 7. 删除与资源生命周期

- **删除档案**：在同一事务中删除分段、日志、引用表行，以及 `SnapshotID = "replay:"+worldID` 的保留标记。正在录制的分段随之结束，内存缓存失效。
- **音频素材**：在 `usage.Referenced` 的计算中加入"存在于任意回访引用表"。批量清理默认跳过这些素材；管理员显式选择"解除引用后删除"或者单个删除时照常删除，回访随之静音降级。
- **小剧场资源**：受保留标记保护，回收时跳过；只在删除档案时释放。
- **TTS**：不保留文件，播放时通过消息读取当前的 `TTSData`。文件被清理时静默降级为无语音；重新生成后自动重新关联。
- **素材缺失（404）**：播放端一律静默降级，不报错中断。

## 8. 播放端

- **路由**：
  - 私有：`/theater/replay/:worldId`；
  - 公开（P3）：`/replay/:slug`；
  - 两者都是全屏页，共用同一个 `ReplayApp`。
- **目录**：`ui/src/views/theater/replay/`
  - `replay-engine.ts`：游标、分页、扁平表折叠、节拍推进、前奏和簇内偏移调度、音轨与特效调度、跳转（同页内重新折叠，跨页用 `pageStartState`）；纯 TS，可以用 node 测试；
  - `replay-audio-player.ts`：复用 `useAudioStudioStore` 的流解析／格式识别与 Howler 引擎，提供多轨定位、音量、静音、淡入淡出、暂停与 404 静默降级；
  - `ReplayApp.vue`：选择频道和分段，组装舞台、对话框、音轨与特效运行时和控制条；
  - `ReplayControls.vue`：前进（点击、空格、回车）、自动播放、快进、倍速、音轨音量／静音／暂停、语音静音、隐藏 UI；
  - `ReplayBacklog.vue`：回看列表，按节拍展示对白与舞台变化；对白复用消息渲染器只读展示，点击后跳转，按需加载后续页。控制栏与列表都明确使用“拍”计数；打开列表或分段选择器时暂停自动播放；
  - `ReplayChannelPicker.vue`。
- **舞台**：引擎产出的 `TheaterSharedSnapshot` 喂给现有的 `StageApp.vue`（以 `presentationOnly` + `replayMode` 只读展示模式复用；代码库中无独立的 `TheaterStageRenderer` 组件）。数据形状与 `TheaterSyncClient` 给渲染器的展示快照一致。不建立 WebSocket、Bridge，不订阅表单，不执行业务动作；iframe 不允许交互。
- **转场**：顺序推进时，快照变化由渲染器自然产生动画；跳转时直接设置目标状态，跳过中间的动画和特效。
- **对话框**：复用 `TheaterDialogueOverlay`、驻场组件和 presentation 的消息来源适配（参考 `theater-presentation-message-source.ts`），使用只读模式。切换对白原子替换当前消息，跳转时直接显示完整正文；普通富文本逐字揭示时保留文档结构与格式。打字效果、关键词特效（用当前状态中的特效对象配置重新匹配）、TTS 都在播放端推导。
- **自动播放节奏**：播放器等待对白实际打字／演出完成，并等待已启动的 TTS 播放完成，再停留 400ms；显式演出暂停等待用户继续，TTS 缺失或播放失败不阻塞。快进允许跳过等待；纯舞台节拍按簇内最大偏移 + 800ms。纯引擎未接入播放反馈时仍使用估算：有效 TTS 时长 + 400ms，否则 `1200ms + 可见字数 × 60ms`、上限 8000ms。分簇（`2000ms` / `3000ms`）与自动播放常量均已集中定义，当前无足够密度的真实录制样本需要调参，保持默认值。
- **特效（P2 已接入）**：`fx` 按簇内偏移触发，从当前折叠状态取特效对象配置，`triggerId` 通过确定性哈希作随机种子（并注入到网页特效的沙箱 PRNG），复用 `TheaterEffectRuntime` 与 `TheaterEffectOverlay`；跳转时不补放并清空在播特效；快进时跳过已录制与关键词特效。回访模式下关闭 `StageApp` 内部对 `dialogueRuntime` 的自动特效／序列订阅，由 `ReplayApp` 统一调度避免重复触发和跳转误播。
- **音频（P2 已接入）**：进入或跳转时按 5.4 节 `positionSec` / 轨道 `position` 精确定位；顺序播放时仅轨道集合或资源变化才重新定位，其余保持自然连续播放；支持多轨、音量、静音、淡入淡出、暂停与 404 静默降级；倍速仅影响节拍推进，不改变音轨播放速率。
- **入口**：频道的小剧场工具栏已加入录制开关（仅管理员可见）；世界详情向成员提供回访入口，管理员可查看分段及录制状态、配置公开分享开关／自定义链接／重置链接与删除档案。

## 9. 分期

| 期 | 当前状态 | 内容 |
|---|---|---|
| **P1** | 代码已实现，浏览器验收待补 | 4 张表；**完整录制器**（录制有效的 `keyframe`、`stage_diff`、`audio`、`fx`，接入资源引用表、保留标记及 `usage.Referenced`）；播放列表切歌补报；私有接口 6.1 节；舞台节拍编译、分页与定位；私有播放器（舞台、对话框、TTS、回看列表跳转、自动播放、频道和分段选择） |
| **P2** | 代码已实现，浏览器验收待补 | 编译输出音频状态及定位（5.4 节）、`pageStartAudio`；播放端多轨音频与控制；已录制 `fx` 接线与 `triggerId` 随机种子；跳转／快进跳过特效；分簇参数核对（维持默认） |
| **P3** | 代码已实现，浏览器匿名验收待补 | 分享开关、自定义链接和重置 UI；公开接口（内容层投影）和资源代理；公开播放路由 `/replay/:slug`（无鉴权请求、不触发登录跳转或 WS） |
| **以后** | 未实施 | LOG 跨频道序列作为第二种 `BeatSource`，舞台事件依靠"频道锚点 + `At`"落位 |

P1 的录制器必须一次录全：录制不可逆，后补的能力无法恢复已经错过的数据。

### 9.1 P1 已实现范围

- **存储和启动恢复**：`model/theater_replay.go` 定义档案、分段、事件与资源引用四张表，已加入迁移；`main.go` 启动时恢复在录分段。
- **录制和去噪**：`service/theater_replay_recorder.go` 接入舞台 outbox、音频状态更新、普通及 MCP 特效动作；支持幂等开停录、多频道独立锚点、400ms 尾沿防抖、快照清洗和录制失败隔离。`service/theater_replay_filter.go` 按分段比较音频语义，过滤空状态与正常进度，去重特效，并在重启后恢复基线；位置锁定和网格吸附不进入演出记录。
- **节拍编译**：`service/theater_replay_compiler.go` 按当前消息内容与顺序投影，过滤不可见消息，处理边界及锚点退化、事件落位、分簇和舞台状态折叠；提供检查点、LRU、版本游标、分页及消息定位。旧日志在分簇前执行相同去噪，不改写原始事件。
- **私有 API 与权限**：`api/theater_replay.go` 已绑定第 6.1 节六个接口；成员读取，管理员录制、删档和配置分享。公开路由尚未绑定。
- **资源生命周期**：录制事件与资源引用保持事务一致；舞台资源写入永久保留标记，音频引用计入使用情况和批量清理保护；删档释放引用和保留标记。仅有回访引用的音频仍允许显式单个删除。
- **播放器和入口**：`ui/src/views/theater/replay/` 提供私有页面、分页引擎、频道／分段选择、按拍回看与跳转、前后推进、自动播放、快进、倍速、隐藏 UI 和 TTS 静音。舞台复用 `StageApp`，对白复用现有运行时及 Overlay，自动播放等待实际对白演出与 TTS 完成；频道工具栏和世界详情已接入录制及档案管理入口。
- **对白与只读适配**：增加当前对白原子替换，处理立绘入场等待及过期回调，普通富文本逐字显示保留结构，链接和剧透点击不误触推进；回访模式贯穿舞台 iframe 组件，禁止交互与事件上报，并跳过实时 IForm 加载和订阅。

### 9.2 尚未交付

- 真实浏览器环境下的音频实际出声、自动播放解锁、淡入淡出听感、特效渲染与匿名无痕浏览器访问端到端验证。

### 9.3 验证记录与限制

- 回访定向 Go 回归使用显式源文件和测试文件集合，覆盖录制生命周期、锚点顺序、资源引用、消息投影、分页定位、历史日志去噪、重启恢复、并发重试和尾沿防抖。
- `go build ./api ./service` 已通过；已修改文件的差异空白检查通过。`go test ./...` 及 `go build ./...` 未通过，阻塞包括 `docs/` 历史合并资料缺失符号、API／service 既有测试重复声明；全量测试另有 `service/textfmt` 用例失败，未在本次回访变更中处理。
- 前端类型检查、构建及真实浏览器端到端验收未在本次工作区核对中执行；P1 的完整验收仍需覆盖这些检查，不能将 Go 定向回归通过视为前端验收完成。

## 10. 测试要点

**Go**

- 差量计算：实体增删改、哈希不变时不写事件、超过 256KB 时转为 keyframe、重启后首次写 keyframe。
- 防抖：锚点在窗口开始时采集；写入 `fx`、`audio` 之前先冲刷舞台差量，保证顺序。
- 只录世界房间；没有在录分段时不写；多个频道同时录制时锚点各自正确。
- 区间投影：编辑、换 presentation、撤回、删除、OOC、密语、归档、重排、重新平衡、插入、边界消息被删除。
- 落位与折叠：重排后事件跟随锚点移动；分簇与偏移上限；开场和收尾间隙。
- 分页：`pageStartState` 与从头折叠的结果一致；版本变化时返回 409；`locate` 正确。
- 权限：非成员 403；非管理员不能开录或删档。
- 失败隔离：日志表写入失败时，mutation、消息、音频照常成功。
- 删档后保留标记释放、引用清空；`usage.Referenced` 生效。
- 音频定位（P2）：循环取模、未循环越界结束、时长缺失不取模、倍速、作用域过滤、重排／后插入后 `t_ref` 夹逼、`pageStartAudio` 跨页一致性。
- 公开分享与代理（P3）：开关保留 slug、自定义 slug（格式校验 400／冲突 409）、重置 slug 立即失效（404）、公开响应不泄露 `worldId`/`channelId`/`userId`、`theater_resource`/`audio_asset`/`attachment`/`tts` 授权边界、消息撤回或删除后附件与 TTS 立即失效、删档后公开链接 404 且保留标记与引用表清空。

**前端（node）**

- `replay-engine`：扁平表折叠与还原、受管资源 URL 补全、跳转、跨页、前奏和簇内调度、自动播放节奏；音频调度（进入、跳转、连续播放不重新定位、参数更新不重新定位、轨道／资源变化重新定位）、`fx` 调度（偏移、同偏移舞台先行刷新、跳转不补放、快进跳过）。
- `ReplayAudioPlayer` / `TheaterEffectRuntime`：多轨精确定位、无 seek 更新、淡入淡出、静音／暂停／音量、404 静默降级、`triggerId` 确定性种子与跳转重置。
- 公开模式（P3）：`/replay/:slug` 下不调用鉴权接口（`api`、`speechAPI`、`useAudioStudioStore`、`appearanceCache`）、资源与 TTS 走公开代理且 `credentials: 'omit'`、路由放行且隐藏全局宿主与 UI 定制请求。
