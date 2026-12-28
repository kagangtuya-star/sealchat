package model

import (
	"encoding/json"
	"strings"
	"time"
)

// 讨论区（从消息创建的独立会话）。
//
// 讨论区在 channels 表中拥有一行真实频道记录（ID 与本表 ID 相同），以便复用消息、
// 附件、掷骰、实时同步与已读等频道机制；但它不参与频道层级（ParentID/RootId 为空），
// 不创建频道角色，PermType 固定为 non-public，因此不会出现在频道树、公开频道、
// 未读汇总与世界级统计中。归属关系只通过 ChannelModel.DiscussionParentID 与本表表达。
const (
	ChannelDiscussionAudienceChannel = "channel" // 父频道可读成员均可访问
	ChannelDiscussionAudienceWhisper = "whisper" // 仅来源悄悄话的参与者可访问
)

// 归档原因决定谁能恢复归档。archived_by 无法单独区分“自动归档”与“创建者以管理员身份归档”。
const (
	ChannelDiscussionArchivedAuto      = "auto"    // 到期自动归档：有正常发言权的成员可恢复
	ChannelDiscussionArchivedByCreator = "creator" // 创建者手动归档：创建者与管理员可恢复
	ChannelDiscussionArchivedByAdmin   = "admin"   // 管理员手动归档：仅管理员可恢复
)

// ChannelDiscussionAutoArchiveDefaultMinutes 只用于新建讨论区（7 天）；存量行保持 0（永不）。
const ChannelDiscussionAutoArchiveDefaultMinutes = 7 * 24 * 60

// ChannelDiscussionAutoArchiveOptions 是允许的非零自动归档时长（分钟）：1 小时、24 小时、3 天、7 天。
var ChannelDiscussionAutoArchiveOptions = []int{60, 24 * 60, 3 * 24 * 60, ChannelDiscussionAutoArchiveDefaultMinutes}

type ChannelDiscussionModel struct {
	StringPKBaseModel
	WorldID         string `json:"worldId" gorm:"size:100;index"`
	ParentChannelID string `json:"parentChannelId" gorm:"size:100;index:idx_channel_discussion_parent,priority:1"`
	// SourceMessageID 唯一：同一条来源消息只对应一个主讨论区，并发创建由该约束保证幂等。
	SourceMessageID string `json:"sourceMessageId" gorm:"size:100;uniqueIndex:idx_channel_discussion_source"`
	CreatorID       string `json:"creatorId" gorm:"size:100"`
	// CustomTitle 仅保存用户显式设置的标题；为空时标题按来源消息当前可见内容动态生成，避免快照泄露。
	CustomTitle         string     `json:"customTitle" gorm:"size:120;not null;default:''"`
	AudienceMode        string     `json:"audienceMode" gorm:"size:16;not null;default:'channel'"`
	AudienceUserIDsJSON string     `json:"-" gorm:"type:text"`
	IsArchived          bool       `json:"isArchived" gorm:"not null;default:false;index:idx_channel_discussion_parent,priority:2;index:idx_channel_discussion_auto_archive,priority:1"`
	ArchivedAt          *time.Time `json:"archivedAt,omitempty"`
	ArchivedBy          string     `json:"archivedBy,omitempty" gorm:"size:100"`
	// ArchiveReason 见 ChannelDiscussionArchived*；旧数据为空，读取一律经 EffectiveArchiveReason。
	ArchiveReason string     `json:"archiveReason,omitempty" gorm:"size:16;not null;default:''"`
	IsLocked      bool       `json:"isLocked" gorm:"not null;default:false;index:idx_channel_discussion_auto_archive,priority:2"`
	LockedAt      *time.Time `json:"lockedAt,omitempty"`
	LockedBy      string     `json:"lockedBy,omitempty" gorm:"size:100"`
	// AutoArchiveMinutes 为 0 表示永不自动归档。
	AutoArchiveMinutes int `json:"autoArchiveMinutes" gorm:"not null;default:0;index:idx_channel_discussion_auto_archive,priority:3"`
	// ActivityAnchorAt 是自动归档的计时起点（毫秒）：最近一次发言，或创建、取消归档、解锁的时间。
	// 它与消息写入同事务更新，同时充当讨论区行的写入互斥点；channels.recent_sent_at 两者都做不到。
	ActivityAnchorAt int64 `json:"-" gorm:"not null;default:0;index:idx_channel_discussion_auto_archive,priority:4"`
	// ConfigOverridesJSON 保存相对父频道的显式局部覆盖；缺省字段表示跟随父频道。
	ConfigOverridesJSON string `json:"-" gorm:"type:text"`
}

func (*ChannelDiscussionModel) TableName() string {
	return "channel_discussions"
}

// EffectiveArchiveReason 返回归档原因。升级前的归档没有记录原因：归档人是创建者本人时视为创建者归档，
// 其余保守地视为管理员归档。
func (m *ChannelDiscussionModel) EffectiveArchiveReason() string {
	if m == nil || !m.IsArchived {
		return ""
	}
	if m.ArchiveReason != "" {
		return m.ArchiveReason
	}
	if m.ArchivedBy != "" && m.ArchivedBy == m.CreatorID {
		return ChannelDiscussionArchivedByCreator
	}
	return ChannelDiscussionArchivedByAdmin
}

// ChannelDiscussionFollowModel 记录用户对讨论区的关注；关注不授予任何访问权限。
type ChannelDiscussionFollowModel struct {
	StringPKBaseModel
	DiscussionID string `json:"discussionId" gorm:"size:100;uniqueIndex:idx_channel_discussion_follow,priority:1"`
	UserID       string `json:"userId" gorm:"size:100;uniqueIndex:idx_channel_discussion_follow,priority:2;index"`
}

func (*ChannelDiscussionFollowModel) TableName() string {
	return "channel_discussion_follows"
}

// ChannelDiscussionDiceModeOverride 是一组相互关联的骰子/机器人设置，只能整体覆盖，
// 以保证“内置骰 / 机器人 / 主控机器人 / 事件机器人”的组合始终有效。
type ChannelDiscussionDiceModeOverride struct {
	BuiltInDiceEnabled bool   `json:"builtInDiceEnabled"`
	BotFeatureEnabled  bool   `json:"botFeatureEnabled"`
	PrimaryBotID       string `json:"primaryBotId"`
	// EventBotIDs: nil 表示沿用父频道的事件机器人列表；空列表表示显式清空（回落为全部已绑定机器人）。
	EventBotIDs *[]string `json:"eventBotIds,omitempty"`
}

type ChannelDiscussionConfigOverrides struct {
	DefaultDiceExpr *string                            `json:"defaultDiceExpr,omitempty"`
	DiceMode        *ChannelDiscussionDiceModeOverride `json:"diceMode,omitempty"`
}

func (o ChannelDiscussionConfigOverrides) IsEmpty() bool {
	return o.DefaultDiceExpr == nil && o.DiceMode == nil
}

func (m *ChannelDiscussionModel) ConfigOverrides() ChannelDiscussionConfigOverrides {
	var out ChannelDiscussionConfigOverrides
	if m == nil || strings.TrimSpace(m.ConfigOverridesJSON) == "" {
		return out
	}
	if err := json.Unmarshal([]byte(m.ConfigOverridesJSON), &out); err != nil {
		return ChannelDiscussionConfigOverrides{}
	}
	return out
}

func (m *ChannelDiscussionModel) AudienceUserIDs() []string {
	if m == nil || strings.TrimSpace(m.AudienceUserIDsJSON) == "" {
		return nil
	}
	var ids []string
	if err := json.Unmarshal([]byte(m.AudienceUserIDsJSON), &ids); err != nil {
		return nil
	}
	return ids
}

func ChannelDiscussionGet(id string) (*ChannelDiscussionModel, error) {
	var item ChannelDiscussionModel
	id = strings.TrimSpace(id)
	if id == "" {
		return &item, nil
	}
	err := db.Limit(1).Find(&item, "id = ?", id).Error
	return &item, err
}

// ChannelDiscussionAudienceAllows 判断用户是否在讨论区的受众范围内（不含父频道权限判断）。
// 悄悄话来源的讨论区只对快照受众开放；父频道绑定的机器人视为系统参与者，
// 与父频道中机器人可接收悄悄话事件的既有行为一致。
func ChannelDiscussionAudienceAllows(discussionID, userID string) bool {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return false
	}
	item, err := ChannelDiscussionGet(discussionID)
	if err != nil || item.ID == "" {
		return false
	}
	if item.AudienceMode != ChannelDiscussionAudienceWhisper {
		return true
	}
	for _, id := range item.AudienceUserIDs() {
		if id == userID {
			return true
		}
	}
	if user := UserGet(userID); user == nil || !user.IsBot {
		return false
	}
	parent, err := ChannelGet(item.ParentChannelID)
	if err != nil || parent.ID == "" {
		return false
	}
	var count int64
	return db.Model(&UserRoleMappingModel{}).
		Where("user_id = ? AND role_type = ? AND role_id IN ?", userID, "channel", parent.BotBindingRoleIDs()).
		Count(&count).Error == nil && count > 0
}

// applyChannelDiscussionEffectiveConfig 把讨论区频道的配置字段解析为“父频道值 + 显式覆盖”。
// 讨论区频道行自身保存的配置列只是创建时的占位，任何读取都以这里的解析结果为准，
// 使所有经 ChannelGet 读取频道的执行路径（掷骰、机器人、频道信息）得到一致的有效配置。
func applyChannelDiscussionEffectiveConfig(ch *ChannelModel) {
	if ch == nil || ch.ID == "" || strings.TrimSpace(ch.DiscussionParentID) == "" {
		return
	}
	var parent ChannelModel
	if err := db.Limit(1).Find(&parent, "id = ?", ch.DiscussionParentID).Error; err != nil || parent.ID == "" {
		ch.Status = ChannelStatusDeleted
		return
	}
	ch.WorldID = parent.WorldID
	ch.UserID = parent.UserID
	ch.PermType = "non-public"
	ch.IsPrivate = false
	ch.ParentID = ""
	ch.RootId = ""
	if strings.EqualFold(strings.TrimSpace(parent.Status), ChannelStatusDeleted) {
		ch.Status = ChannelStatusDeleted
	}
	ch.DefaultDiceExpr = parent.DefaultDiceExpr
	ch.BuiltInDiceEnabled = parent.BuiltInDiceEnabled
	ch.BotFeatureEnabled = parent.BotFeatureEnabled
	ch.PrimaryBotID = parent.PrimaryBotID
	ch.EventBotIDsJSON = parent.EventBotIDsJSON
	ch.BotWhisperForwardConfig = parent.BotWhisperForwardConfig
	ch.BackgroundAttachmentId = parent.BackgroundAttachmentId
	ch.BackgroundSettings = parent.BackgroundSettings

	var discussion ChannelDiscussionModel
	if err := db.Select("id", "config_overrides_json").Limit(1).Find(&discussion, "id = ?", ch.ID).Error; err != nil || discussion.ID == "" {
		return
	}
	ApplyChannelDiscussionOverrides(ch, discussion.ConfigOverrides())
}

// ApplyChannelDiscussionOverrides 在已继承父频道值的频道副本上应用显式覆盖。
func ApplyChannelDiscussionOverrides(ch *ChannelModel, overrides ChannelDiscussionConfigOverrides) {
	if ch == nil {
		return
	}
	if overrides.DefaultDiceExpr != nil {
		ch.DefaultDiceExpr = *overrides.DefaultDiceExpr
	}
	if mode := overrides.DiceMode; mode != nil {
		ch.BuiltInDiceEnabled = mode.BuiltInDiceEnabled
		ch.BotFeatureEnabled = mode.BotFeatureEnabled
		ch.PrimaryBotID = strings.TrimSpace(mode.PrimaryBotID)
		if mode.EventBotIDs != nil {
			ids := *mode.EventBotIDs
			if len(ids) == 0 {
				ch.EventBotIDsJSON = ""
			} else if data, err := json.Marshal(ids); err == nil {
				ch.EventBotIDsJSON = string(data)
			}
		}
	}
}
