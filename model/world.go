package model

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"sealchat/protocol"
	"sealchat/utils"
)

const (
	WorldVisibilityPublic   = "public"
	WorldVisibilityPrivate  = "private"
	WorldVisibilityUnlisted = "unlisted"

	WorldChannelDefaultDiceModeBuiltin  = "builtin"
	WorldChannelDefaultDiceModeBot      = "bot"
	WorldChannelDefaultDiceModeDisabled = "disabled"

	WorldRoleOwner     = "owner"
	WorldRoleAdmin     = "admin"
	WorldRoleMember    = "member"
	WorldRoleSpectator = "spectator"
)

// WorldModel 表示"世界"实体，承载频道集合与可见性配置。
type WorldModel struct {
	StringPKBaseModel
	Name                                  string     `json:"name" gorm:"size:100;not null"`
	Description                           string     `json:"description" gorm:"size:500"`
	Avatar                                string     `json:"avatar" gorm:"size:255"`
	CoverAttachmentID                     string     `json:"coverAttachmentId" gorm:"size:100"`                          // 世界封面图片附件引用（id:xxx），空值表示无封面
	Visibility                            string     `json:"visibility" gorm:"size:24;default:public;index"`             // public/private/unlisted
	ObserverSlug                          *string    `json:"-" gorm:"size:64;uniqueIndex"`                               // 专属 OB 旁观 slug，空值使用 NULL 以避免唯一索引冲突
	ObserverEnabled                       bool       `json:"-" gorm:"default:false"`                                     // 专属 OB 旁观链接启用状态
	AgentAccessPublicID                   *string    `json:"-" gorm:"size:32;uniqueIndex"`                               // AI/Agent 访问令牌公开定位段
	AgentAccessSecretHash                 string     `json:"-" gorm:"size:64"`                                           // AI/Agent 访问密钥 SHA-256 摘要
	AgentAccessTokenTail                  string     `json:"-" gorm:"size:12"`                                           // 令牌尾号，仅用于管理界面识别
	AgentAccessEnabled                    bool       `json:"-" gorm:"default:false"`                                     // AI/Agent 访问链接启用状态
	AgentAccessProfileUserID              string     `json:"-" gorm:"size:100;index"`                                    // 导出 BBCode 染色配置所属用户
	AgentAccessRotatedAt                  *time.Time `json:"-"`                                                          // 最近生成/轮换访问令牌时间
	AgentAccessLastAccessAt               *time.Time `json:"-"`                                                          // 最近一次有效访问时间
	EnforceMembership                     bool       `json:"enforceMembership" gorm:"default:false"`                     // 预留未来严格控制
	AllowAdminEditMessages                bool       `json:"allowAdminEditMessages" gorm:"default:false"`                // 允许管理员编辑成员发言
	AllowManageOtherUserChannelIdentities bool       `json:"allowManageOtherUserChannelIdentities" gorm:"default:false"` // 允许管理其他用户频道角色
	AllowMemberEditKeywords               bool       `json:"allowMemberEditKeywords" gorm:"default:false"`               // 允许成员编辑世界术语
	AllowMemberAccessLogLayout            bool       `json:"allowMemberAccessLogLayout" gorm:"not null;default:false"`   // 允许普通成员进入 LOG 排版
	ExportRespectMessageVisibility        bool       `json:"exportRespectMessageVisibility" gorm:"not null;default:true"`
	AllowMemberExportMessages             bool       `json:"allowMemberExportMessages" gorm:"not null;default:true"`
	StrictWhisperPrivacy                  bool       `json:"strictWhisperPrivacy" gorm:"default:true"`            // 悄悄话严格保密：开启后管理员不可旁路查看
	AudioLibraryMode                      string     `json:"audioLibraryMode" gorm:"size:16;default:database"`    // database/s3，按世界配置
	AudioLibraryPrefix                    string     `json:"audioLibraryPrefix" gorm:"size:512"`                  // 世界音频 S3 prefix
	AudioLibrarySelectorDepth             int        `json:"audioLibrarySelectorDepth" gorm:"not null;default:2"` // S3 音乐控制台选择器递归深度
	ChannelDefaultDiceMode                string     `json:"channelDefaultDiceMode" gorm:"size:24;default:builtin"`
	ChannelDefaultBotID                   string     `json:"channelDefaultBotId" gorm:"size:100"`
	ChannelDefaultBotIDsJSON              string     `json:"-" gorm:"type:text"`
	ChannelDefaultEventBotIDsJSON         string     `json:"-" gorm:"type:text"`
	CharacterCardBadgeTemplate            string     `json:"characterCardBadgeTemplate" gorm:"size:512"` // 世界徽章模板
	CursorThemeJSON                       string     `json:"-" gorm:"type:text"`
	TheaterPresentationTemplateJSON       string     `json:"-" gorm:"type:text"`
	WorldPresentationJSON                 string     `json:"-" gorm:"size:2097152"`
	TheaterActivated                      bool       `json:"-" gorm:"default:false"`
	StickyNoteDefaultAppearanceJSON       string     `json:"-" gorm:"type:text"`
	Dice3DConfigJSON                      string     `json:"-" gorm:"column:dice_3d_config_json;type:text"`
	ActionRibbonLayoutJSON                string     `json:"-" gorm:"type:text"`                         // “更多跑团功能”世界布局（引用平台方案 + 差异覆写）
	IsSystemDefault                       bool       `json:"isSystemDefault" gorm:"default:false;index"` // 系统默认世界标识，仅允许一个
	DefaultCreationKey                    *bool      `json:"-" gorm:"uniqueIndex"`                       // 仅系统新建默认世界时置 true，普通世界保持 NULL
	OwnerID                               string     `json:"ownerId" gorm:"size:100;index"`
	DefaultChannelID                      string     `json:"defaultChannelId" gorm:"size:100"`
	InviteSlug                            string     `json:"inviteSlug" gorm:"size:64;uniqueIndex"`
	Status                                string     `json:"status" gorm:"size:24;default:active;index"`

	MessageSortBasis utils.MessageSortBasis `json:"messageSortBasis" gorm:"column:message_sort_basis;size:24"`
}

func (*WorldModel) TableName() string {
	return "worlds"
}

func parseWorldBotIDs(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var ids []string
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return nil
	}
	seen := map[string]struct{}{}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func (m *WorldModel) GetChannelDefaultBotIDs() []string {
	return parseWorldBotIDs(m.ChannelDefaultBotIDsJSON)
}

func (m *WorldModel) GetChannelDefaultEventBotIDs() []string {
	return parseWorldBotIDs(m.ChannelDefaultEventBotIDsJSON)
}

func (m *WorldModel) GetTheaterPresentationTemplate() protocol.WorldTheaterPresentationTemplate {
	var template protocol.WorldTheaterPresentationTemplate
	if strings.TrimSpace(m.TheaterPresentationTemplateJSON) == "" {
		return template
	}
	if err := json.Unmarshal([]byte(m.TheaterPresentationTemplateJSON), &template); err != nil {
		return protocol.WorldTheaterPresentationTemplate{}
	}
	return template
}

func (m *WorldModel) GetStickyNoteDefaultAppearance() *protocol.StickyNoteAppearance {
	if strings.TrimSpace(m.StickyNoteDefaultAppearanceJSON) == "" {
		return nil
	}
	var value protocol.StickyNoteAppearance
	if json.Unmarshal([]byte(m.StickyNoteDefaultAppearanceJSON), &value) != nil {
		return nil
	}
	return &value
}

func (m *WorldModel) GetDice3DConfig() protocol.Dice3DWorldConfig {
	var value protocol.Dice3DWorldConfig
	if strings.TrimSpace(m.Dice3DConfigJSON) != "" {
		_ = json.Unmarshal([]byte(m.Dice3DConfigJSON), &value)
	}
	return value
}

func (m *WorldModel) GetCursorTheme() utils.CursorThemeConfig {
	var value utils.CursorThemeConfig
	if strings.TrimSpace(m.CursorThemeJSON) != "" {
		_ = json.Unmarshal([]byte(m.CursorThemeJSON), &value)
	}
	return utils.NormalizeCursorThemeConfig(value, true)
}

func (m *WorldModel) GetActionRibbonLayout() utils.WorldActionRibbonLayout {
	var value utils.WorldActionRibbonLayout
	if strings.TrimSpace(m.ActionRibbonLayoutJSON) != "" {
		_ = json.Unmarshal([]byte(m.ActionRibbonLayoutJSON), &value)
	}
	return utils.NormalizeWorldActionRibbonLayout(value)
}

func (m *WorldModel) MarshalJSON() ([]byte, error) {
	type worldModelAlias WorldModel
	return json.Marshal(&struct {
		*worldModelAlias
		ChannelDefaultBotIDs        []string                                  `json:"channelDefaultBotIds,omitempty"`
		ChannelDefaultEventBotIDs   []string                                  `json:"channelDefaultEventBotIds,omitempty"`
		TheaterPresentationTemplate protocol.WorldTheaterPresentationTemplate `json:"theaterPresentationTemplate"`
		StickyNoteDefaultAppearance *protocol.StickyNoteAppearance            `json:"stickyNoteDefaultAppearance,omitempty"`
		CursorTheme                 utils.CursorThemeConfig                   `json:"cursorTheme"`
		Dice3DConfig                protocol.Dice3DWorldConfig                `json:"dice3dConfig"`
		ActionRibbonLayout          utils.WorldActionRibbonLayout             `json:"actionRibbonLayout"`
	}{
		worldModelAlias:             (*worldModelAlias)(m),
		ChannelDefaultBotIDs:        m.GetChannelDefaultBotIDs(),
		ChannelDefaultEventBotIDs:   m.GetChannelDefaultEventBotIDs(),
		TheaterPresentationTemplate: m.GetTheaterPresentationTemplate(),
		StickyNoteDefaultAppearance: m.GetStickyNoteDefaultAppearance(),
		CursorTheme:                 m.GetCursorTheme(),
		Dice3DConfig:                m.GetDice3DConfig(),
		ActionRibbonLayout:          m.GetActionRibbonLayout(),
	})
}

func (m *WorldModel) BeforeCreate(tx *gorm.DB) error {
	if m.ID == "" {
		m.Init()
	}
	if strings.TrimSpace(m.InviteSlug) == "" {
		m.InviteSlug = strings.ToLower(utils.NewIDWithLength(10))
	}
	if strings.TrimSpace(m.Visibility) == "" {
		m.Visibility = "public"
	}
	if strings.TrimSpace(m.Status) == "" {
		m.Status = "active"
	}
	if strings.TrimSpace(string(m.MessageSortBasis)) == "" {
		m.MessageSortBasis = DefaultWorldMessageSortBasis()
	} else {
		m.MessageSortBasis = utils.NormalizeMessageSortBasis(m.MessageSortBasis)
	}
	if strings.TrimSpace(m.ChannelDefaultDiceMode) == "" {
		m.ChannelDefaultDiceMode = WorldChannelDefaultDiceModeBuiltin
	}
	if strings.TrimSpace(m.AudioLibraryMode) == "" {
		m.AudioLibraryMode = "database"
	}
	if m.AudioLibrarySelectorDepth <= 0 || m.AudioLibrarySelectorDepth > 5 {
		m.AudioLibrarySelectorDepth = 2
	}
	return nil
}

// DefaultWorldMessageSortBasis 保留旧平台配置作为新世界和旧数据的兼容默认值。
func DefaultWorldMessageSortBasis() utils.MessageSortBasis {
	if cfg := utils.GetConfig(); cfg != nil {
		return utils.NormalizeMessageSortBasis(cfg.MessageSortBasis)
	}
	return utils.MessageSortBasisTypingStart
}

// WorldMemberModel 记录用户与世界的关系与角色。
type WorldMemberModel struct {
	StringPKBaseModel
	WorldID                     string     `json:"worldId" gorm:"size:100;index:idx_world_member,priority:1"`
	UserID                      string     `json:"userId" gorm:"size:100;index:idx_world_member,priority:2"`
	Role                        string     `json:"role" gorm:"size:24;index"` // owner/admin/member
	JoinedAt                    time.Time  `json:"joinedAt"`
	EditNoticeAckedAt           *time.Time `json:"editNoticeAckedAt"`           // 确认管理员编辑提示的时间
	ManageIdentityNoticeAckedAt *time.Time `json:"manageIdentityNoticeAckedAt"` // 确认频道角色代管提示的时间
}

func (*WorldMemberModel) TableName() string {
	return "world_members"
}

// WorldInviteModel 用于生成邀请链接。
type WorldInviteModel struct {
	StringPKBaseModel
	WorldID   string     `json:"worldId" gorm:"size:100;index"`
	CreatorID string     `json:"creatorId" gorm:"size:100;index"`
	Slug      string     `json:"slug" gorm:"size:64;uniqueIndex"`
	Role      string     `json:"role" gorm:"size:24;default:member"`
	ExpireAt  *time.Time `json:"expireAt"`
	MaxUse    int        `json:"maxUse"`
	UsedCount int        `json:"usedCount"`
	Status    string     `json:"status" gorm:"size:24;default:active;index"`
	Memo      string     `json:"memo" gorm:"size:255"`
}

func (*WorldInviteModel) TableName() string {
	return "world_invites"
}

func (m *WorldInviteModel) BeforeCreate(tx *gorm.DB) error {
	if m.ID == "" {
		m.Init()
	}
	if strings.TrimSpace(m.Slug) == "" {
		m.Slug = strings.ToLower(utils.NewIDWithLength(12))
	}
	if strings.TrimSpace(m.Role) == "" {
		m.Role = WorldRoleMember
	}
	if strings.TrimSpace(m.Status) == "" {
		m.Status = "active"
	}
	return nil
}

// GetOrCreateDefaultWorld 迁移与运行时共用创建路径，不能按名称或时间推断普通世界的用途。
func GetOrCreateDefaultWorld() (*WorldModel, error) {
	db := GetDB()
	find := func() (*WorldModel, error) {
		var world WorldModel
		err := db.Where("is_system_default = ? AND status = ?", true, "active").
			Order("created_at ASC, id ASC").Limit(1).Find(&world).Error
		return &world, err
	}
	world, err := find()
	if err != nil || world.ID != "" {
		return world, err
	}
	key := true
	candidate := WorldModel{
		Name: "公共世界", Description: "系统自动创建的默认世界",
		Visibility: WorldVisibilityPublic, StrictWhisperPrivacy: true,
		IsSystemDefault: true, DefaultCreationKey: &key, Status: "active",
	}
	if err := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&candidate).Error; err != nil {
		return nil, err
	}
	world, err = find()
	if err == nil && world.ID == "" {
		return nil, errors.New("active default world unavailable")
	}
	return world, err
}

// RepairWorldDefaultChannel 只复用同世界的有效频道，不恢复归档内容或改变频道权限。
func RepairWorldDefaultChannel(db *gorm.DB, world *WorldModel) (bool, error) {
	eligible := func() *gorm.DB {
		// 早期频道可能没有记录 perm_type，只在选择入口时兼容，不改变其授权。
		return db.Model(&ChannelModel{}).Where("world_id = ? AND status = ? AND is_private = ? AND COALESCE(discussion_parent_id, '') = ''",
			world.ID, ChannelStatusActive, false).Where("COALESCE(parent_id, '') = '' AND COALESCE(perm_type, '') IN ?", []string{"public", ""})
	}
	if world.DefaultChannelID != "" {
		var count int64
		if err := eligible().Where("id = ?", world.DefaultChannelID).Count(&count).Error; err != nil || count > 0 {
			return count > 0, err
		}
	}
	var channel ChannelModel
	if err := eligible().Order("created_at ASC, id ASC").Limit(1).Find(&channel).Error; err != nil {
		return false, err
	}
	if world.DefaultChannelID != channel.ID {
		result := db.Model(&WorldModel{}).Where("id = ? AND COALESCE(default_channel_id, '') = ?", world.ID, world.DefaultChannelID).
			Update("default_channel_id", channel.ID)
		if result.Error != nil {
			return false, result.Error
		}
		if result.RowsAffected == 0 {
			return false, errors.New("default channel changed concurrently")
		}
		world.DefaultChannelID = channel.ID
	}
	return channel.ID != "", nil
}

// BackfillWorldData 在迁移时保证存在至少一个默认世界，并把无归属的频道归档到默认世界。
func BackfillWorldData() error {
	db := GetDB()
	if db == nil {
		return nil
	}
	if !db.Migrator().HasTable(&WorldModel{}) {
		return errors.New("worlds table missing before world data backfill")
	}
	// 只在首次升级时继承平台设置，后续启动不得覆盖世界已保存的值。
	if err := db.Model(&WorldModel{}).
		Where("message_sort_basis = '' OR message_sort_basis IS NULL").
		Update("message_sort_basis", DefaultWorldMessageSortBasis()).Error; err != nil {
		return err
	}

	world, err := GetOrCreateDefaultWorld()
	if err != nil {
		return err
	}

	// 回填缺少 world_id 的频道
	if err := db.Model(&ChannelModel{}).
		Where("world_id = '' OR world_id IS NULL").
		Update("world_id", world.ID).Error; err != nil {
		return err
	}
	if err := db.Model(&ChannelModel{}).
		Where("status = '' OR status IS NULL").
		Update("status", "active").Error; err != nil {
		return err
	}
	if err := db.Model(&WorldModel{}).
		Where("channel_default_dice_mode = '' OR channel_default_dice_mode IS NULL").
		Update("channel_default_dice_mode", WorldChannelDefaultDiceModeBuiltin).Error; err != nil {
		return err
	}
	if err := db.Model(&WorldModel{}).
		Where("audio_library_mode = '' OR audio_library_mode IS NULL").
		Update("audio_library_mode", "database").Error; err != nil {
		return err
	}

	if _, err := RepairWorldDefaultChannel(db, world); err != nil {
		return err
	}
	return nil
}
