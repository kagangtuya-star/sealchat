package service

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/samber/lo"
	"gorm.io/gorm"

	"sealchat/model"
	"sealchat/pm"
	"sealchat/utils"
)

// 讨论区服务：从消息创建的独立会话。
//
// 访问规则（所有入口共用）：
//   - 讨论区访问范围 = 父频道可读 ∧ 世界成员 ∧ 讨论区受众（悄悄话来源只对参与者开放）；
//     pm 层把讨论区上的查看/发送/消息管理权限委托给父频道判定，其余频道管理权限一律拒绝。
//   - 关注只影响通知与列表，不授予访问权限；创建者不会因此获得父频道管理权限。
//   - 来源引用、标题、回复数与最近活动均按查看者当前可见性动态计算，不保存来源内容快照。
var (
	ErrChannelDiscussionNotFound      = errors.New("讨论区不存在")
	ErrChannelDiscussionForbidden     = errors.New("无权访问该讨论区")
	ErrChannelDiscussionInvalidSource = errors.New("该消息不能发起讨论区")
	ErrChannelDiscussionNested        = errors.New("讨论区内的消息不能再发起讨论区")
	ErrChannelDiscussionArchived      = errors.New("讨论区已归档，无法发送消息")
	ErrChannelDiscussionLocked        = errors.New("讨论区已锁定，仅管理员可以发言")
	ErrChannelDiscussionParentClosed  = errors.New("父频道已归档或解散，讨论区只读")
	ErrChannelDiscussionInvalidInput  = errors.New("讨论区参数无效")
	ErrChannelDiscussionManageDenied  = errors.New("没有管理该讨论区的权限")
)

const (
	channelDiscussionTitleMaxRunes   = 80
	channelDiscussionPreviewMaxRunes = 280
	channelDiscussionListLimit       = 100
)

const (
	ChannelDiscussionSourceAvailable   = "available"
	ChannelDiscussionSourceUnavailable = "unavailable"
	ChannelDiscussionSourceDeleted     = "deleted"
	ChannelDiscussionSourceRevoked     = "revoked"
)

type ChannelDiscussionSourceRef struct {
	MessageID  string `json:"messageId"`
	Status     string `json:"status"`
	SenderID   string `json:"senderId,omitempty"`
	SenderName string `json:"senderName,omitempty"`
	Color      string `json:"color,omitempty"`
	AvatarID   string `json:"avatarId,omitempty"`
	Preview    string `json:"preview,omitempty"`
	ICMode     string `json:"icMode,omitempty"`
	IsWhisper  bool   `json:"isWhisper,omitempty"`
	IsEdited   bool   `json:"isEdited,omitempty"`
	CreatedAt  int64  `json:"createdAt,omitempty"`
}

type ChannelDiscussionPermissions struct {
	CanSend      bool `json:"canSend"`
	CanManage    bool `json:"canManage"`
	CanModerate  bool `json:"canModerate"`
	CanConfigure bool `json:"canConfigure"`
}

type ChannelDiscussionDiceConfig struct {
	DefaultDiceExpr    string   `json:"defaultDiceExpr"`
	BuiltInDiceEnabled bool     `json:"builtInDiceEnabled"`
	BotFeatureEnabled  bool     `json:"botFeatureEnabled"`
	PrimaryBotID       string   `json:"primaryBotId"`
	EventBotIDs        []string `json:"eventBotIds"`
}

type ChannelDiscussionConfigView struct {
	Effective ChannelDiscussionDiceConfig `json:"effective"`
	Parent    ChannelDiscussionDiceConfig `json:"parent"`
	// Sources 标明每组配置当前来自 "parent"（跟随父频道）还是 "override"（讨论区自定义）。
	Sources   map[string]string                      `json:"sources"`
	Overrides model.ChannelDiscussionConfigOverrides `json:"overrides"`
	BoundBots []string                               `json:"boundBotIds"`
}

type ChannelDiscussionView struct {
	ID                string                        `json:"id"`
	WorldID           string                        `json:"worldId"`
	ParentChannelID   string                        `json:"parentChannelId"`
	ParentChannelName string                        `json:"parentChannelName,omitempty"`
	SourceMessageID   string                        `json:"sourceMessageId"`
	CreatorID         string                        `json:"creatorId"`
	Title             string                        `json:"title"`
	TitleCustom       bool                          `json:"titleCustom"`
	AudienceMode      string                        `json:"audienceMode"`
	IsArchived        bool                          `json:"isArchived"`
	IsLocked          bool                          `json:"isLocked"`
	ReplyCount        int64                         `json:"replyCount"`
	LastMessageAt     int64                         `json:"lastMessageAt,omitempty"`
	LastSpeakerName   string                        `json:"lastSpeakerName,omitempty"`
	Following         bool                          `json:"following"`
	UnreadCount       int64                         `json:"unreadCount"`
	CreatedAt         int64                         `json:"createdAt"`
	Source            *ChannelDiscussionSourceRef   `json:"source,omitempty"`
	Config            *ChannelDiscussionConfigView  `json:"config,omitempty"`
	Permissions       *ChannelDiscussionPermissions `json:"permissions,omitempty"`
}

// ChannelDiscussionParentID 返回讨论区的父频道 ID；普通频道返回空串。
func ChannelDiscussionParentID(channelID string) string {
	channelID = strings.TrimSpace(channelID)
	if channelID == "" || len(channelID) >= 30 {
		return ""
	}
	var row model.ChannelModel
	if err := model.GetDB().Select("id", "discussion_parent_id").Limit(1).Find(&row, "id = ?", channelID).Error; err != nil {
		return ""
	}
	return strings.TrimSpace(row.DiscussionParentID)
}

// ResolveChannelResourceID 返回频道资源（身份、身份变体、文件夹、IC/OOC 配置等）的归属频道。
// 讨论区与父频道共享这些资源；修改仍沿用资源原有授权，讨论区本身不扩大权限。
func ResolveChannelResourceID(channelID string) string {
	if parentID := ChannelDiscussionParentID(channelID); parentID != "" {
		return parentID
	}
	return strings.TrimSpace(channelID)
}

func isSystemAdmin(userID string) bool {
	return userID != "" && pm.CanWithSystemRole(userID, pm.PermModAdmin)
}

func channelDiscussionLoad(discussionID string) (*model.ChannelDiscussionModel, *model.ChannelModel, error) {
	discussion, err := model.ChannelDiscussionGet(discussionID)
	if err != nil {
		return nil, nil, err
	}
	if discussion == nil || discussion.ID == "" {
		return nil, nil, ErrChannelDiscussionNotFound
	}
	parent, err := model.ChannelGet(discussion.ParentChannelID)
	if err != nil {
		return nil, nil, err
	}
	if parent == nil || parent.ID == "" || IsChannelDeletedForAccess(parent) {
		return nil, nil, ErrChannelDiscussionNotFound
	}
	return discussion, parent, nil
}

func channelDiscussionUserCanRead(userID string, discussion *model.ChannelDiscussionModel, parent *model.ChannelModel) bool {
	if userID == "" || discussion == nil || parent == nil {
		return false
	}
	// pm 同时执行世界准入、父频道读取与讨论区受众检查，REST 与底层 WS 共用。
	return pm.CanWithChannelRole(userID, discussion.ID, pm.PermFuncChannelRead, pm.PermFuncChannelReadAll)
}

// ChannelDiscussionCanRead 是讨论区读取权限的唯一判定入口（REST、WS、搜索、附件、通知共用）。
func ChannelDiscussionCanRead(userID, discussionID string) bool {
	discussion, parent, err := channelDiscussionLoad(discussionID)
	if err != nil {
		return false
	}
	return channelDiscussionUserCanRead(userID, discussion, parent)
}

func channelDiscussionCanModerate(userID string, parent *model.ChannelModel) bool {
	if userID == "" || parent == nil {
		return false
	}
	if isSystemAdmin(userID) {
		return true
	}
	return ChannelMemberRoleRank(parent, parent.ID, userID) >= 3 ||
		pm.CanWithChannelRole(userID, parent.ID, pm.PermFuncChannelManageInfo, pm.PermFuncChannelManageRole, pm.PermFuncChannelManageRoleRoot)
}

func channelDiscussionCanConfigure(userID string, parent *model.ChannelModel) bool {
	if userID == "" || parent == nil {
		return false
	}
	return pm.CanWithChannelRole(userID, parent.ID, pm.PermFuncChannelManageInfo, pm.PermFuncChannelRoleLink)
}

func channelDiscussionPermissions(userID string, discussion *model.ChannelDiscussionModel, parent *model.ChannelModel) *ChannelDiscussionPermissions {
	moderate := channelDiscussionCanModerate(userID, parent)
	perms := &ChannelDiscussionPermissions{
		CanModerate:  moderate,
		CanManage:    moderate || (discussion != nil && discussion.CreatorID == userID),
		CanConfigure: channelDiscussionCanConfigure(userID, parent),
	}
	perms.CanSend = channelDiscussionSendError(userID, discussion, parent, moderate) == nil
	return perms
}

func channelDiscussionSendError(userID string, discussion *model.ChannelDiscussionModel, parent *model.ChannelModel, moderate bool) error {
	if discussion == nil || parent == nil {
		return ErrChannelDiscussionNotFound
	}
	if !strings.EqualFold(strings.TrimSpace(parent.Status), model.ChannelStatusActive) && strings.TrimSpace(parent.Status) != "" {
		return ErrChannelDiscussionParentClosed
	}
	if !pm.CanWithChannelRole(userID, discussion.ID, pm.PermFuncChannelTextSend, pm.PermFuncChannelTextSendAll) {
		return ErrChannelDiscussionForbidden
	}
	if discussion.IsArchived {
		return ErrChannelDiscussionArchived
	}
	if discussion.IsLocked && !moderate {
		return ErrChannelDiscussionLocked
	}
	return nil
}

// ChannelDiscussionCheckSend 在消息写入前校验讨论区状态；普通频道直接返回 nil。
// 机器人回复同样受归档约束，但锁定只限制普通成员，机器人视为系统参与者。
func ChannelDiscussionCheckSend(userID, channelID string, isBot bool) error {
	if ChannelDiscussionParentID(channelID) == "" {
		return nil
	}
	discussion, parent, err := channelDiscussionLoad(channelID)
	if err != nil {
		return err
	}
	moderate := isBot || channelDiscussionCanModerate(userID, parent)
	return channelDiscussionSendError(userID, discussion, parent, moderate)
}

func channelDiscussionCanViewMessage(userID string, msg *model.MessageModel) bool {
	if msg == nil || msg.ID == "" {
		return false
	}
	if !msg.IsWhisper {
		return true
	}
	if msg.UserID == userID || msg.WhisperTo == userID {
		return true
	}
	if model.HasWhisperRecipient(msg.ID, userID) {
		return true
	}
	return CanUserReadAllWhispersInChannel(userID, msg.ChannelID)
}

func channelDiscussionMessageParticipants(msg *model.MessageModel) []string {
	ids := []string{msg.UserID}
	if strings.TrimSpace(msg.WhisperTo) != "" {
		ids = append(ids, strings.TrimSpace(msg.WhisperTo))
	}
	ids = append(ids, model.GetWhisperRecipientIDs(msg.ID)...)
	return lo.Uniq(lo.Filter(ids, func(id string, _ int) bool { return strings.TrimSpace(id) != "" }))
}

func discussionTruncateRunes(text string, limit int) string {
	text = strings.TrimSpace(text)
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	runes := []rune(text)
	return strings.TrimSpace(string(runes[:limit])) + "…"
}

func channelDiscussionMessageSpeaker(msg *model.MessageModel) string {
	for _, candidate := range []string{msg.SenderIdentityName, msg.SenderMemberName} {
		if name := strings.TrimSpace(candidate); name != "" {
			return name
		}
	}
	if user := model.UserGet(msg.UserID); user != nil {
		if name := strings.TrimSpace(user.Nickname); name != "" {
			return name
		}
		return strings.TrimSpace(user.Username)
	}
	return ""
}

func channelDiscussionLoadMessage(messageID string) (*model.MessageModel, error) {
	var msg model.MessageModel
	err := model.GetDB().Limit(1).Find(&msg, "id = ?", strings.TrimSpace(messageID)).Error
	return &msg, err
}

// buildChannelDiscussionSourceRef 依据查看者当前可见性生成来源引用；不可见或已删除时不返回任何内容。
func buildChannelDiscussionSourceRef(userID string, discussion *model.ChannelDiscussionModel) *ChannelDiscussionSourceRef {
	ref := &ChannelDiscussionSourceRef{MessageID: discussion.SourceMessageID, Status: ChannelDiscussionSourceUnavailable}
	msg, err := channelDiscussionLoadMessage(discussion.SourceMessageID)
	if err != nil || msg.ID == "" || msg.ChannelID != discussion.ParentChannelID {
		ref.Status = ChannelDiscussionSourceDeleted
		return ref
	}
	if msg.IsDeleted {
		ref.Status = ChannelDiscussionSourceDeleted
		return ref
	}
	if !channelDiscussionCanViewMessage(userID, msg) {
		return ref
	}
	if msg.IsRevoked {
		ref.Status = ChannelDiscussionSourceRevoked
		return ref
	}
	ref.Status = ChannelDiscussionSourceAvailable
	ref.SenderID = msg.UserID
	ref.SenderName = channelDiscussionMessageSpeaker(msg)
	ref.Color = msg.SenderIdentityColor
	ref.AvatarID = msg.SenderIdentityAvatarID
	ref.Preview = discussionTruncateRunes(NormalizeMessageContentToPlainText(msg.Content), channelDiscussionPreviewMaxRunes)
	ref.ICMode = msg.ICMode
	ref.IsWhisper = msg.IsWhisper
	ref.IsEdited = msg.IsEdited
	ref.CreatedAt = msg.CreatedAt.UnixMilli()
	return ref
}

func channelDiscussionTitle(discussion *model.ChannelDiscussionModel, source *ChannelDiscussionSourceRef) string {
	if title := strings.TrimSpace(discussion.CustomTitle); title != "" {
		return title
	}
	if source != nil && source.Status == ChannelDiscussionSourceAvailable {
		if preview := discussionTruncateRunes(strings.ReplaceAll(source.Preview, "\n", " "), 32); preview != "" {
			return preview
		}
	}
	return "讨论区"
}

type channelDiscussionStats struct {
	ReplyCount      int64
	LastMessageAt   int64
	LastSpeakerName string
}

// loadChannelDiscussionStats 只统计讨论区内的公开消息（非悄悄话、未删除、未撤回），
// 保证回复数与最近活动对所有可访问者一致，不泄露讨论区内的悄悄话。
func loadChannelDiscussionStats(ids []string) map[string]channelDiscussionStats {
	out := make(map[string]channelDiscussionStats, len(ids))
	if len(ids) == 0 {
		return out
	}
	db := model.GetDB()
	visible := func(q *gorm.DB) *gorm.DB {
		return q.Where("is_deleted = ? AND (is_revoked = ? OR is_revoked IS NULL) AND is_whisper = ?", false, false, false)
	}
	var counts []struct {
		ChannelID string
		Total     int64
	}
	visible(db.Model(&model.MessageModel{}).Select("channel_id, COUNT(*) AS total").Where("channel_id IN ?", ids)).
		Group("channel_id").Scan(&counts)
	for _, row := range counts {
		out[row.ChannelID] = channelDiscussionStats{ReplyCount: row.Total}
	}
	for _, id := range ids {
		stats, ok := out[id]
		if !ok || stats.ReplyCount == 0 {
			continue
		}
		var last model.MessageModel
		if err := visible(db.Select("id, user_id, sender_identity_name, sender_member_name, created_at").Where("channel_id = ?", id)).
			Order("created_at DESC").Order("id DESC").Limit(1).Find(&last).Error; err == nil && last.ID != "" {
			stats.LastMessageAt = last.CreatedAt.UnixMilli()
			stats.LastSpeakerName = channelDiscussionMessageSpeaker(&last)
		}
		out[id] = stats
	}
	return out
}

func loadChannelDiscussionFollowSet(userID string, ids []string) map[string]bool {
	out := map[string]bool{}
	if userID == "" || len(ids) == 0 {
		return out
	}
	var rows []model.ChannelDiscussionFollowModel
	model.GetDB().Select("discussion_id").Where("user_id = ? AND discussion_id IN ?", userID, ids).Find(&rows)
	for _, row := range rows {
		out[row.DiscussionID] = true
	}
	return out
}

func buildChannelDiscussionViews(userID string, items []*model.ChannelDiscussionModel, parentNames map[string]string) []*ChannelDiscussionView {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ID)
	}
	stats := loadChannelDiscussionStats(ids)
	follows := loadChannelDiscussionFollowSet(userID, ids)
	followedIDs := make([]string, 0, len(follows))
	for id := range follows {
		followedIDs = append(followedIDs, id)
	}
	unread := map[string]int64{}
	if len(followedIDs) > 0 {
		if counts, err := model.ChannelUnreadFetch(followedIDs, userID); err == nil {
			unread = counts
		}
	}
	views := make([]*ChannelDiscussionView, 0, len(items))
	for _, item := range items {
		source := buildChannelDiscussionSourceRef(userID, item)
		st := stats[item.ID]
		views = append(views, &ChannelDiscussionView{
			ID:                item.ID,
			WorldID:           item.WorldID,
			ParentChannelID:   item.ParentChannelID,
			ParentChannelName: parentNames[item.ParentChannelID],
			SourceMessageID:   item.SourceMessageID,
			CreatorID:         item.CreatorID,
			Title:             channelDiscussionTitle(item, source),
			TitleCustom:       strings.TrimSpace(item.CustomTitle) != "",
			AudienceMode:      item.AudienceMode,
			IsArchived:        item.IsArchived,
			IsLocked:          item.IsLocked,
			ReplyCount:        st.ReplyCount,
			LastMessageAt:     st.LastMessageAt,
			LastSpeakerName:   st.LastSpeakerName,
			Following:         follows[item.ID],
			UnreadCount:       unread[item.ID],
			CreatedAt:         item.CreatedAt.UnixMilli(),
		})
	}
	return views
}

func channelDiscussionDiceConfigOf(ch *model.ChannelModel) ChannelDiscussionDiceConfig {
	ids := ch.GetEventBotIDs()
	if ids == nil {
		ids = []string{}
	}
	return ChannelDiscussionDiceConfig{
		DefaultDiceExpr:    ch.DefaultDiceExpr,
		BuiltInDiceEnabled: ch.BuiltInDiceEnabled,
		BotFeatureEnabled:  ch.BotFeatureEnabled,
		PrimaryBotID:       ch.PrimaryBotID,
		EventBotIDs:        ids,
	}
}

func buildChannelDiscussionConfigView(discussion *model.ChannelDiscussionModel, parent *model.ChannelModel) *ChannelDiscussionConfigView {
	overrides := discussion.ConfigOverrides()
	effective := *parent
	model.ApplyChannelDiscussionOverrides(&effective, overrides)
	sources := map[string]string{"defaultDiceExpr": "parent", "diceMode": "parent"}
	if overrides.DefaultDiceExpr != nil {
		sources["defaultDiceExpr"] = "override"
	}
	if overrides.DiceMode != nil {
		sources["diceMode"] = "override"
	}
	bound, _ := BoundBotIDsByChannelId(parent.ID)
	if bound == nil {
		bound = []string{}
	}
	return &ChannelDiscussionConfigView{
		Effective: channelDiscussionDiceConfigOf(&effective),
		Parent:    channelDiscussionDiceConfigOf(parent),
		Sources:   sources,
		Overrides: overrides,
		BoundBots: bound,
	}
}

// ChannelDiscussionDetail 返回讨论区详情（含来源引用、有效配置与当前用户权限）。
func ChannelDiscussionDetail(userID, discussionID string) (*ChannelDiscussionView, error) {
	discussion, parent, err := channelDiscussionLoad(discussionID)
	if err != nil {
		return nil, err
	}
	if !channelDiscussionUserCanRead(userID, discussion, parent) {
		return nil, ErrChannelDiscussionForbidden
	}
	views := buildChannelDiscussionViews(userID, []*model.ChannelDiscussionModel{discussion}, map[string]string{parent.ID: parent.Name})
	view := views[0]
	view.Source = buildChannelDiscussionSourceRef(userID, discussion)
	view.Config = buildChannelDiscussionConfigView(discussion, parent)
	view.Permissions = channelDiscussionPermissions(userID, discussion, parent)
	return view, nil
}

func channelDiscussionGetBySource(tx *gorm.DB, sourceMessageID string) (*model.ChannelDiscussionModel, error) {
	var item model.ChannelDiscussionModel
	err := tx.Limit(1).Find(&item, "source_message_id = ?", sourceMessageID).Error
	return &item, err
}

type ChannelDiscussionCreateResult struct {
	Discussion *ChannelDiscussionView
	Created    bool
}

// ChannelDiscussionCreate 从消息创建讨论区；同一来源消息重复或并发创建时返回已有讨论区。
func ChannelDiscussionCreate(userID, sourceMessageID, title string) (*ChannelDiscussionCreateResult, error) {
	userID = strings.TrimSpace(userID)
	sourceMessageID = strings.TrimSpace(sourceMessageID)
	title = discussionTruncateRunes(title, channelDiscussionTitleMaxRunes)
	if userID == "" || sourceMessageID == "" {
		return nil, ErrChannelDiscussionInvalidInput
	}
	msg, err := channelDiscussionLoadMessage(sourceMessageID)
	if err != nil {
		return nil, err
	}
	if msg.ID == "" || msg.IsDeleted {
		return nil, ErrChannelDiscussionInvalidSource
	}
	if len(msg.ChannelID) >= 30 {
		return nil, ErrChannelDiscussionInvalidSource
	}
	parent, err := model.ChannelGet(msg.ChannelID)
	if err != nil {
		return nil, err
	}
	if parent == nil || parent.ID == "" || IsChannelDeletedForAccess(parent) || parent.IsPrivate || strings.TrimSpace(parent.WorldID) == "" {
		return nil, ErrChannelDiscussionInvalidSource
	}
	if parent.DiscussionParentID != "" {
		return nil, ErrChannelDiscussionNested
	}
	if !IsWorldMember(parent.WorldID, userID) && !isSystemAdmin(userID) {
		return nil, ErrChannelDiscussionForbidden
	}
	if !pm.CanWithChannelRole(userID, parent.ID, pm.PermFuncChannelRead, pm.PermFuncChannelReadAll) || !channelDiscussionCanViewMessage(userID, msg) {
		return nil, ErrChannelDiscussionForbidden
	}

	if existing, err := channelDiscussionGetBySource(model.GetDB(), msg.ID); err != nil {
		return nil, err
	} else if existing.ID != "" {
		view, err := ChannelDiscussionDetail(userID, existing.ID)
		if err != nil {
			return nil, err
		}
		return &ChannelDiscussionCreateResult{Discussion: view}, nil
	}

	if msg.IsRevoked {
		return nil, ErrChannelDiscussionInvalidSource
	}
	if !strings.EqualFold(strings.TrimSpace(parent.Status), model.ChannelStatusActive) && strings.TrimSpace(parent.Status) != "" {
		return nil, ErrChannelDiscussionParentClosed
	}
	if !pm.CanWithChannelRole(userID, parent.ID, pm.PermFuncChannelTextSend, pm.PermFuncChannelTextSendAll) {
		return nil, ErrChannelDiscussionForbidden
	}

	audienceMode := model.ChannelDiscussionAudienceChannel
	audienceJSON := ""
	followers := []string{userID}
	if msg.IsWhisper {
		participants := channelDiscussionMessageParticipants(msg)
		if !lo.Contains(participants, userID) {
			// 仅凭“查看全部悄悄话”权限看到的悄悄话不能扩散为讨论区。
			return nil, ErrChannelDiscussionForbidden
		}
		audienceMode = model.ChannelDiscussionAudienceWhisper
		data, _ := json.Marshal(participants)
		audienceJSON = string(data)
	}
	if author := model.UserGet(msg.UserID); author != nil && !author.IsBot && author.ID != userID {
		followers = append(followers, author.ID)
	}

	discussionID := utils.NewID()
	now := time.Now()
	err = model.GetDB().Transaction(func(tx *gorm.DB) error {
		channelName := title
		if channelName == "" {
			channelName = "讨论区"
		}
		channel := &model.ChannelModel{
			StringPKBaseModel:  model.StringPKBaseModel{ID: discussionID, CreatedAt: now, UpdatedAt: now},
			WorldID:            parent.WorldID,
			Name:               channelName,
			Note:               "discussion:" + msg.ID,
			UserID:             parent.UserID,
			PermType:           "non-public",
			DefaultDiceExpr:    parent.DefaultDiceExpr,
			BuiltInDiceEnabled: parent.BuiltInDiceEnabled,
			Status:             model.ChannelStatusActive,
			DiscussionParentID: parent.ID,
		}
		if strings.TrimSpace(channel.DefaultDiceExpr) == "" {
			channel.DefaultDiceExpr = "d20"
		}
		if err := tx.Create(channel).Error; err != nil {
			return err
		}
		discussion := &model.ChannelDiscussionModel{
			StringPKBaseModel:   model.StringPKBaseModel{ID: discussionID, CreatedAt: now, UpdatedAt: now},
			WorldID:             parent.WorldID,
			ParentChannelID:     parent.ID,
			SourceMessageID:     msg.ID,
			CreatorID:           userID,
			CustomTitle:         title,
			AudienceMode:        audienceMode,
			AudienceUserIDsJSON: audienceJSON,
		}
		if err := tx.Create(discussion).Error; err != nil {
			return err
		}
		for _, follower := range lo.Uniq(followers) {
			if err := tx.Create(&model.ChannelDiscussionFollowModel{
				StringPKBaseModel: model.StringPKBaseModel{ID: utils.NewID(), CreatedAt: now, UpdatedAt: now},
				DiscussionID:      discussionID,
				UserID:            follower,
			}).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		if existing, lookupErr := channelDiscussionGetBySource(model.GetDB(), msg.ID); lookupErr == nil && existing.ID != "" {
			view, detailErr := ChannelDiscussionDetail(userID, existing.ID)
			if detailErr != nil {
				return nil, detailErr
			}
			return &ChannelDiscussionCreateResult{Discussion: view}, nil
		}
		return nil, err
	}
	for _, follower := range lo.Uniq(followers) {
		_ = model.ChannelReadInit(discussionID, follower)
	}
	view, err := ChannelDiscussionDetail(userID, discussionID)
	if err != nil {
		return nil, err
	}
	return &ChannelDiscussionCreateResult{Discussion: view, Created: true}, nil
}

// ChannelDiscussionSummariesForMessages 返回父频道中若干消息对应的讨论区摘要（仅限当前用户可访问的）。
func ChannelDiscussionSummariesForMessages(userID, parentChannelID string, messageIDs []string) ([]*ChannelDiscussionView, error) {
	parentChannelID = strings.TrimSpace(parentChannelID)
	messageIDs = lo.Uniq(lo.Filter(messageIDs, func(id string, _ int) bool { return strings.TrimSpace(id) != "" }))
	if parentChannelID == "" || len(messageIDs) == 0 {
		return []*ChannelDiscussionView{}, nil
	}
	if len(messageIDs) > 200 {
		messageIDs = messageIDs[:200]
	}
	parent, err := model.ChannelGet(parentChannelID)
	if err != nil {
		return nil, err
	}
	if parent == nil || parent.ID == "" || parent.DiscussionParentID != "" {
		return []*ChannelDiscussionView{}, nil
	}
	if !pm.CanWithChannelRole(userID, parent.ID, pm.PermFuncChannelRead, pm.PermFuncChannelReadAll) {
		return nil, ErrChannelDiscussionForbidden
	}
	var items []*model.ChannelDiscussionModel
	if err := model.GetDB().Where("parent_channel_id = ? AND source_message_id IN ?", parent.ID, messageIDs).
		Order("created_at ASC").Find(&items).Error; err != nil {
		return nil, err
	}
	return buildChannelDiscussionViews(userID, channelDiscussionFilterReadable(userID, items, parent), map[string]string{parent.ID: parent.Name}), nil
}

func channelDiscussionFilterReadable(userID string, items []*model.ChannelDiscussionModel, parent *model.ChannelModel) []*model.ChannelDiscussionModel {
	out := make([]*model.ChannelDiscussionModel, 0, len(items))
	for _, item := range items {
		if parent == nil {
			if !ChannelDiscussionCanRead(userID, item.ID) {
				continue
			}
		} else if item.AudienceMode == model.ChannelDiscussionAudienceWhisper && !model.ChannelDiscussionAudienceAllows(item.ID, userID) {
			continue
		}
		out = append(out, item)
	}
	return out
}

func listReadableDiscussions(q *gorm.DB, userID string, parent *model.ChannelModel) ([]*model.ChannelDiscussionModel, error) {
	q = q.Order("d.id ASC").Limit(channelDiscussionListLimit)
	var readable []*model.ChannelDiscussionModel
	for offset := 0; ; offset += channelDiscussionListLimit {
		var batch []*model.ChannelDiscussionModel
		if err := q.Offset(offset).Find(&batch).Error; err != nil {
			return nil, err
		}
		readable = append(readable, channelDiscussionFilterReadable(userID, batch, parent)...)
		if len(readable) >= channelDiscussionListLimit {
			return readable[:channelDiscussionListLimit], nil
		}
		if len(batch) < channelDiscussionListLimit {
			return readable, nil
		}
	}
}

// ChannelDiscussionListByChannel 列出父频道下当前用户可访问的讨论区，按最近活动倒序。
func ChannelDiscussionListByChannel(userID, parentChannelID string, archived bool) ([]*ChannelDiscussionView, error) {
	parent, err := model.ChannelGet(strings.TrimSpace(parentChannelID))
	if err != nil {
		return nil, err
	}
	if parent == nil || parent.ID == "" || parent.DiscussionParentID != "" || IsChannelDeletedForAccess(parent) {
		return nil, ErrChannelDiscussionNotFound
	}
	if (parent.WorldID != "" && !IsWorldMember(parent.WorldID, userID) && !isSystemAdmin(userID)) ||
		!pm.CanWithChannelRole(userID, parent.ID, pm.PermFuncChannelRead, pm.PermFuncChannelReadAll) {
		return nil, ErrChannelDiscussionForbidden
	}
	q := model.GetDB().Table("channel_discussions AS d").Select("d.*").
		Joins("JOIN channels c ON c.id = d.id").
		Where("d.parent_channel_id = ? AND d.is_archived = ?", parent.ID, archived).
		Order("c.recent_sent_at DESC").Order("d.created_at DESC")
	items, err := listReadableDiscussions(q, userID, parent)
	if err != nil {
		return nil, err
	}
	return buildChannelDiscussionViews(userID, items, map[string]string{parent.ID: parent.Name}), nil
}

// ChannelDiscussionListFollowed 列出用户关注且仍可访问的讨论区（可限定世界），附带未读数。
func ChannelDiscussionListFollowed(userID, worldID string) ([]*ChannelDiscussionView, error) {
	q := model.GetDB().Table("channel_discussions AS d").Select("d.*").
		Joins("JOIN channel_discussion_follows f ON f.discussion_id = d.id AND f.user_id = ?", userID).
		Joins("JOIN channels c ON c.id = d.id")
	if worldID = strings.TrimSpace(worldID); worldID != "" {
		q = q.Where("d.world_id = ?", worldID)
	}
	items, err := listReadableDiscussions(q.Order("d.is_archived ASC").Order("c.recent_sent_at DESC"), userID, nil)
	if err != nil {
		return nil, err
	}
	parentNames := map[string]string{}
	for _, item := range items {
		if _, ok := parentNames[item.ParentChannelID]; !ok {
			if parent, err := model.ChannelGet(item.ParentChannelID); err == nil && parent != nil {
				parentNames[item.ParentChannelID] = parent.Name
			}
		}
	}
	return buildChannelDiscussionViews(userID, items, parentNames), nil
}

// ChannelDiscussionSetFollow 关注或取消关注；只有可访问者能关注，关注本身不授予访问权限。
func ChannelDiscussionSetFollow(userID, discussionID string, follow bool) error {
	if !ChannelDiscussionCanRead(userID, discussionID) {
		return ErrChannelDiscussionForbidden
	}
	db := model.GetDB()
	if !follow {
		return db.Where("discussion_id = ? AND user_id = ?", discussionID, userID).Delete(&model.ChannelDiscussionFollowModel{}).Error
	}
	var count int64
	if err := db.Model(&model.ChannelDiscussionFollowModel{}).Where("discussion_id = ? AND user_id = ?", discussionID, userID).Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	now := time.Now()
	err := db.Create(&model.ChannelDiscussionFollowModel{
		StringPKBaseModel: model.StringPKBaseModel{ID: utils.NewID(), CreatedAt: now, UpdatedAt: now},
		DiscussionID:      discussionID,
		UserID:            userID,
	}).Error
	if err != nil && !isUniqueConstraintErr(err) {
		return err
	}
	_ = model.ChannelReadInit(discussionID, userID)
	return nil
}

func isUniqueConstraintErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "UNIQUE constraint failed") || strings.Contains(msg, "Duplicate entry") ||
		strings.Contains(msg, "Error 1062") || strings.Contains(msg, "SQLSTATE 23505") || strings.Contains(msg, "duplicate key value")
}

// ChannelDiscussionAutoFollow 在用户于讨论区发言后自动关注（忽略机器人与失败）。
func ChannelDiscussionAutoFollow(userID, discussionID string) {
	if user := model.UserGet(userID); user == nil || user.IsBot {
		return
	}
	_ = ChannelDiscussionSetFollow(userID, discussionID, true)
}

// ChannelDiscussionFollowerIDs 返回关注者中当前仍可访问讨论区的用户。
func ChannelDiscussionFollowerIDs(discussionID string) []string {
	var ids []string
	model.GetDB().Model(&model.ChannelDiscussionFollowModel{}).Where("discussion_id = ?", discussionID).Pluck("user_id", &ids)
	discussion, parent, err := channelDiscussionLoad(discussionID)
	if err != nil {
		return nil
	}
	return lo.Filter(ids, func(id string, _ int) bool { return channelDiscussionUserCanRead(id, discussion, parent) })
}

type ChannelDiscussionPatch struct {
	Title    *string `json:"title"`
	Archived *bool   `json:"archived"`
	Locked   *bool   `json:"locked"`
}

// ChannelDiscussionUpdate 修改标题、归档与锁定状态。
// 创建者与父频道管理员可改标题、归档/取消归档；锁定只允许父频道管理员。
func ChannelDiscussionUpdate(userID, discussionID string, patch ChannelDiscussionPatch) (*ChannelDiscussionView, error) {
	discussion, parent, err := channelDiscussionLoad(discussionID)
	if err != nil {
		return nil, err
	}
	if !channelDiscussionUserCanRead(userID, discussion, parent) {
		return nil, ErrChannelDiscussionForbidden
	}
	perms := channelDiscussionPermissions(userID, discussion, parent)
	updates := map[string]any{}
	now := time.Now()
	if patch.Title != nil {
		if !perms.CanManage {
			return nil, ErrChannelDiscussionManageDenied
		}
		title := discussionTruncateRunes(*patch.Title, channelDiscussionTitleMaxRunes)
		updates["custom_title"] = title
	}
	if patch.Archived != nil && *patch.Archived != discussion.IsArchived {
		if !perms.CanManage {
			return nil, ErrChannelDiscussionManageDenied
		}
		updates["is_archived"] = *patch.Archived
		if *patch.Archived {
			updates["archived_at"] = now
			updates["archived_by"] = userID
		} else {
			updates["archived_at"] = nil
			updates["archived_by"] = ""
		}
	}
	if patch.Locked != nil && *patch.Locked != discussion.IsLocked {
		if !perms.CanModerate {
			return nil, ErrChannelDiscussionManageDenied
		}
		updates["is_locked"] = *patch.Locked
		if *patch.Locked {
			updates["locked_at"] = now
			updates["locked_by"] = userID
		} else {
			updates["locked_at"] = nil
			updates["locked_by"] = ""
		}
	}
	if len(updates) > 0 {
		updates["updated_at"] = now
		if err := model.GetDB().Model(&model.ChannelDiscussionModel{}).Where("id = ?", discussion.ID).Updates(updates).Error; err != nil {
			return nil, err
		}
		if title, ok := updates["custom_title"].(string); ok {
			name := title
			if name == "" {
				name = "讨论区"
			}
			_ = model.GetDB().Model(&model.ChannelModel{}).Where("id = ?", discussion.ID).Update("name", name).Error
		}
	}
	return ChannelDiscussionDetail(userID, discussion.ID)
}

// ChannelDiscussionConfigFieldPatch: Follow=true 表示恢复跟随父频道（删除覆盖）；否则写入自定义值。
type ChannelDiscussionDefaultDicePatch struct {
	Follow bool   `json:"follow"`
	Value  string `json:"value"`
}

type ChannelDiscussionDiceModePatch struct {
	Follow             bool      `json:"follow"`
	BuiltInDiceEnabled bool      `json:"builtInDiceEnabled"`
	BotFeatureEnabled  bool      `json:"botFeatureEnabled"`
	PrimaryBotID       string    `json:"primaryBotId"`
	EventBotIDs        *[]string `json:"eventBotIds"`
}

type ChannelDiscussionConfigPatch struct {
	DefaultDiceExpr *ChannelDiscussionDefaultDicePatch `json:"defaultDiceExpr"`
	DiceMode        *ChannelDiscussionDiceModePatch    `json:"diceMode"`
}

// ChannelDiscussionUpdateConfig 设置或清除讨论区的显式局部覆盖。需要父频道的频道设置权限。
func ChannelDiscussionUpdateConfig(userID, discussionID string, patch ChannelDiscussionConfigPatch) (*ChannelDiscussionView, error) {
	discussion, parent, err := channelDiscussionLoad(discussionID)
	if err != nil {
		return nil, err
	}
	if !channelDiscussionUserCanRead(userID, discussion, parent) {
		return nil, ErrChannelDiscussionForbidden
	}
	if !channelDiscussionCanConfigure(userID, parent) {
		return nil, ErrChannelDiscussionManageDenied
	}
	if patch.DefaultDiceExpr == nil && patch.DiceMode == nil {
		return nil, ErrChannelDiscussionInvalidInput
	}
	overrides := discussion.ConfigOverrides()
	if p := patch.DefaultDiceExpr; p != nil {
		if p.Follow {
			overrides.DefaultDiceExpr = nil
		} else {
			normalized, err := NormalizeDefaultDiceExpr(p.Value)
			if err != nil {
				return nil, err
			}
			overrides.DefaultDiceExpr = &normalized
		}
	}
	if p := patch.DiceMode; p != nil {
		if p.Follow {
			overrides.DiceMode = nil
		} else {
			bound, err := BoundBotIDsByChannelId(parent.ID)
			if err != nil {
				return nil, err
			}
			primary := strings.TrimSpace(p.PrimaryBotID)
			if primary != "" && !lo.Contains(bound, primary) {
				return nil, errors.New("主控机器人未绑定到父频道")
			}
			if p.BotFeatureEnabled && len(bound) == 0 {
				return nil, errors.New("父频道尚未绑定机器人，无法在讨论区启用机器人骰点")
			}
			mode := &model.ChannelDiscussionDiceModeOverride{
				BuiltInDiceEnabled: p.BuiltInDiceEnabled,
				BotFeatureEnabled:  p.BotFeatureEnabled,
				PrimaryBotID:       primary,
			}
			if p.EventBotIDs != nil {
				ids := NormalizeBotIDList(*p.EventBotIDs)
				for _, id := range ids {
					if !lo.Contains(bound, id) {
						return nil, errors.New("事件机器人未绑定到父频道")
					}
				}
				sort.Strings(ids)
				mode.EventBotIDs = &ids
			}
			overrides.DiceMode = mode
		}
	}
	raw := ""
	if !overrides.IsEmpty() {
		data, err := json.Marshal(overrides)
		if err != nil {
			return nil, err
		}
		raw = string(data)
	}
	if err := model.GetDB().Model(&model.ChannelDiscussionModel{}).Where("id = ?", discussion.ID).
		Updates(map[string]any{"config_overrides_json": raw, "updated_at": time.Now()}).Error; err != nil {
		return nil, err
	}
	return ChannelDiscussionDetail(userID, discussion.ID)
}

// ChannelDiscussionBySourceMessage 返回某条来源消息对应的讨论区（无则返回 nil）。
func ChannelDiscussionBySourceMessage(messageID string) *model.ChannelDiscussionModel {
	messageID = strings.TrimSpace(messageID)
	if messageID == "" {
		return nil
	}
	item, err := channelDiscussionGetBySource(model.GetDB(), messageID)
	if err != nil || item.ID == "" {
		return nil
	}
	return item
}

// ChannelDiscussionSyncSourceAudience 在来源消息的悄悄话受众变化后收紧讨论区受众，绝不扩大：
// 仍是悄悄话时取原受众与新参与者的交集；普通消息改为悄悄话时收紧为新参与者；
// 悄悄话改为公开时保持原受众，避免把在私密前提下进行的讨论暴露给全频道。
func ChannelDiscussionSyncSourceAudience(messageID string) {
	_ = ChannelDiscussionSyncSourceAudienceTx(model.GetDB(), messageID)
}

// ChannelDiscussionSyncSourceAudienceTx 与来源消息收件人的修改一起提交，避免异步通知前仍可读取或接收讨论消息。
func ChannelDiscussionSyncSourceAudienceTx(tx *gorm.DB, messageID string) error {
	discussion, err := channelDiscussionGetBySource(tx, messageID)
	if err != nil || discussion.ID == "" {
		return err
	}
	var msg model.MessageModel
	if err := tx.Where("id = ? AND channel_id = ?", messageID, discussion.ParentChannelID).Limit(1).Find(&msg).Error; err != nil {
		return err
	}
	if msg.ID == "" || !msg.IsWhisper {
		return nil
	}
	var recipients []string
	if err := tx.Model(&model.MessageWhisperRecipientModel{}).Where("message_id = ?", messageID).Pluck("user_id", &recipients).Error; err != nil {
		return err
	}
	participants := lo.Uniq(append([]string{msg.UserID, msg.WhisperTo}, recipients...))
	participants = lo.Filter(participants, func(id string, _ int) bool { return strings.TrimSpace(id) != "" })
	next := participants
	if discussion.AudienceMode == model.ChannelDiscussionAudienceWhisper {
		next = lo.Intersect(discussion.AudienceUserIDs(), participants)
	}
	data, _ := json.Marshal(next)
	return tx.Model(&model.ChannelDiscussionModel{}).Where("id = ?", discussion.ID).Updates(map[string]any{
		"audience_mode":          model.ChannelDiscussionAudienceWhisper,
		"audience_user_ids_json": string(data),
		"updated_at":             time.Now(),
	}).Error
}

// ChannelDiscussionAudienceFilter 返回判定某用户能否接收该讨论区（或其摘要）事件的函数。
func ChannelDiscussionAudienceFilter(discussionID string) func(userID string) bool {
	discussion, parent, err := channelDiscussionLoad(discussionID)
	if err != nil {
		return func(string) bool { return false }
	}
	cache := map[string]bool{}
	return func(userID string) bool {
		if v, ok := cache[userID]; ok {
			return v
		}
		v := channelDiscussionUserCanRead(userID, discussion, parent)
		cache[userID] = v
		return v
	}
}

// ChannelDiscussionSummary 返回给定用户视角的单个讨论区摘要（不含来源与配置）。
func ChannelDiscussionSummary(userID, discussionID string) *ChannelDiscussionView {
	discussion, parent, err := channelDiscussionLoad(discussionID)
	if err != nil || !channelDiscussionUserCanRead(userID, discussion, parent) {
		return nil
	}
	views := buildChannelDiscussionViews(userID, []*model.ChannelDiscussionModel{discussion}, map[string]string{parent.ID: parent.Name})
	return views[0]
}
