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
	"gorm.io/gorm/clause"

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
	ErrChannelDiscussionDeleteDenied  = errors.New("已有其他成员参与，仅管理员可以删除该讨论区")
	ErrChannelDiscussionConflict      = errors.New("讨论区状态刚刚发生变化，请重试")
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

// ChannelDiscussionPermissions 是服务端对当前用户与当前状态给出的操作能力。
//   - CanManage：重命名、归档（活跃时）、调整自动归档时间；创建者在锁定或管理员归档期间不具备。
//   - CanModerate：锁定与解锁。
//   - CanUnarchive：当前归档可由该用户恢复；活跃讨论区恒为 false。
type ChannelDiscussionPermissions struct {
	CanSend      bool `json:"canSend"`
	CanManage    bool `json:"canManage"`
	CanModerate  bool `json:"canModerate"`
	CanConfigure bool `json:"canConfigure"`
	CanUnarchive bool `json:"canUnarchive"`
	CanDelete    bool `json:"canDelete"`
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
	CreatorName       string                        `json:"creatorName,omitempty"` // 仅详情返回
	Title             string                        `json:"title"`
	TitleCustom       bool                          `json:"titleCustom"`
	AudienceMode      string                        `json:"audienceMode"`
	IsArchived        bool                          `json:"isArchived"`
	ArchiveReason     string                        `json:"archiveReason,omitempty"` // auto / creator / admin
	ArchivedAt        int64                         `json:"archivedAt,omitempty"`
	AutoArchiveMins   int                           `json:"autoArchiveMinutes"` // 0 表示永不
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

// channelDiscussionActor 汇总用户在父频道上的能力；同一父频道下的讨论区可以共用，避免列表逐项查询。
type channelDiscussionActor struct {
	userID    string
	moderate  bool
	configure bool
	speak     bool // 父频道活跃且具备基础发言权（不含讨论区自身的归档与锁定）
}

func newChannelDiscussionActor(userID string, parent *model.ChannelModel) channelDiscussionActor {
	return channelDiscussionActor{
		userID:    userID,
		moderate:  channelDiscussionCanModerate(userID, parent),
		configure: channelDiscussionCanConfigure(userID, parent),
		speak: channelDiscussionParentActive(parent) &&
			pm.CanWithChannelRole(userID, parent.ID, pm.PermFuncChannelTextSend, pm.PermFuncChannelTextSendAll),
	}
}

func channelDiscussionParentActive(parent *model.ChannelModel) bool {
	status := strings.TrimSpace(parent.Status)
	return status == "" || strings.EqualFold(status, model.ChannelStatusActive)
}

// permissions 是状态与权限矩阵的唯一实现，调用方须已确认用户可读该讨论区。
func (a channelDiscussionActor) permissions(d *model.ChannelDiscussionModel, othersParticipated bool) *ChannelDiscussionPermissions {
	reason := d.EffectiveArchiveReason()
	manage := a.moderate || a.managesOwn(d)
	perms := &ChannelDiscussionPermissions{
		CanSend:      a.speak && !d.IsArchived && (!d.IsLocked || a.moderate),
		CanManage:    manage,
		CanModerate:  a.moderate,
		CanConfigure: a.configure && (a.moderate || reason != model.ChannelDiscussionArchivedByAdmin),
		CanDelete:    a.moderate || (a.managesOwn(d) && !othersParticipated),
	}
	switch reason {
	case model.ChannelDiscussionArchivedAuto:
		perms.CanUnarchive = a.moderate || (a.speak && !d.IsLocked)
	case model.ChannelDiscussionArchivedByCreator:
		perms.CanUnarchive = manage
	case model.ChannelDiscussionArchivedByAdmin:
		perms.CanUnarchive = a.moderate
	}
	return perms
}

// managesOwn：普通创建者只在讨论区未锁定、且未被管理员归档时管理自己的讨论区。
func (a channelDiscussionActor) managesOwn(d *model.ChannelDiscussionModel) bool {
	return a.userID != "" && d.CreatorID == a.userID && !d.IsLocked &&
		d.EffectiveArchiveReason() != model.ChannelDiscussionArchivedByAdmin
}

// attachChannelDiscussionPermissions 批量填充操作能力：每个父频道只判定一次权限，参与情况一次查询。
func attachChannelDiscussionPermissions(userID string, items []*model.ChannelDiscussionModel, views []*ChannelDiscussionView, parents map[string]discussionListParent) error {
	var ownIDs []string
	for _, item := range items {
		if actor := parents[item.ParentChannelID].actor; !actor.moderate && actor.managesOwn(item) {
			ownIDs = append(ownIDs, item.ID)
		}
	}
	others, err := channelDiscussionOthersParticipated(model.GetDB(), userID, ownIDs)
	if err != nil {
		return err
	}
	for i, item := range items {
		views[i].Permissions = parents[item.ParentChannelID].actor.permissions(item, others[item.ID])
	}
	return nil
}

func channelDiscussionSendError(userID string, discussion *model.ChannelDiscussionModel, parent *model.ChannelModel, moderate bool) error {
	if !channelDiscussionParentActive(parent) {
		return ErrChannelDiscussionParentClosed
	}
	if !pm.CanWithChannelRole(userID, discussion.ID, pm.PermFuncChannelTextSend, pm.PermFuncChannelTextSendAll) {
		return ErrChannelDiscussionForbidden
	}
	return channelDiscussionStateSendError(discussion, moderate)
}

// channelDiscussionStateSendError 只判断讨论区自身状态；归档优先于锁定。
func channelDiscussionStateSendError(discussion *model.ChannelDiscussionModel, moderate bool) error {
	if discussion.IsArchived {
		return ErrChannelDiscussionArchived
	}
	if discussion.IsLocked && !moderate {
		return ErrChannelDiscussionLocked
	}
	return nil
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

func channelDiscussionMessageParticipants(tx *gorm.DB, msg *model.MessageModel) ([]string, error) {
	ids := []string{msg.UserID}
	if strings.TrimSpace(msg.WhisperTo) != "" {
		ids = append(ids, strings.TrimSpace(msg.WhisperTo))
	}
	var recipients []string
	if err := tx.Model(&model.MessageWhisperRecipientModel{}).Where("message_id = ?", msg.ID).Pluck("user_id", &recipients).Error; err != nil {
		return nil, err
	}
	return lo.Uniq(lo.Filter(append(ids, recipients...), func(id string, _ int) bool { return strings.TrimSpace(id) != "" })), nil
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

func channelDiscussionTitle(discussion *model.ChannelDiscussionModel, sourcePreview string) string {
	if title := strings.TrimSpace(discussion.CustomTitle); title != "" {
		return title
	}
	if preview := discussionTruncateRunes(strings.ReplaceAll(sourcePreview, "\n", " "), 32); preview != "" {
		return preview
	}
	return "讨论区"
}

// 列表只需要默认标题，不加载完整来源引用。受众快照不能替代来源消息当前的可见性。
func discussionTitlePreviews(userID string, items []*model.ChannelDiscussionModel, parents map[string]discussionListParent) (map[string]string, error) {
	wanted := make(map[string]string)
	for _, d := range items {
		if strings.TrimSpace(d.CustomTitle) == "" {
			wanted[d.SourceMessageID] = d.ParentChannelID
		}
	}
	if len(wanted) == 0 {
		return nil, nil
	}
	var readAll []string
	for id, parent := range parents {
		if parent.readWhispers {
			readAll = append(readAll, id)
		}
	}
	db := model.GetDB()
	visible := db.Where(whisperVisibilitySQL, whisperVisibilityArgs(userID)...)
	if len(readAll) > 0 {
		visible = visible.Or("channel_id IN ?", readAll)
	}
	var rows []model.MessageModel
	if err := db.Select("id, channel_id, content").Where("id IN ?", lo.Keys(wanted)).
		Where("is_deleted = ? AND (is_revoked = ? OR is_revoked IS NULL)", false, false).
		Where(visible).Find(&rows).Error; err != nil {
		return nil, err
	}
	previews := make(map[string]string, len(rows))
	for _, row := range rows {
		if row.ChannelID == wanted[row.ID] {
			previews[row.ID] = discussionTruncateRunes(NormalizeMessageContentToPlainText(row.Content), channelDiscussionPreviewMaxRunes)
		}
	}
	return previews, nil
}

type channelDiscussionStats struct {
	ReplyCount      int64
	LastMessageAt   int64
	LastSpeakerName string
}

// loadChannelDiscussionStats 只统计讨论区内的公开消息（非悄悄话、未删除、未撤回），
// 保证回复数与最近活动对所有可访问者一致，不泄露讨论区内的悄悄话。
func loadChannelDiscussionStats(ids []string) (map[string]channelDiscussionStats, error) {
	out := make(map[string]channelDiscussionStats, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	db := model.GetDB()
	visible := func(q *gorm.DB) *gorm.DB {
		return q.Where("is_deleted = ? AND (is_revoked = ? OR is_revoked IS NULL) AND is_whisper = ?", false, false, false)
	}
	// 先按频道聚合，再为每个分组取唯一的最新公开消息，时间相同时沿用 ID 倒序。
	counts := visible(db.Model(&model.MessageModel{}).Select("channel_id, COUNT(*) AS total").
		Where("channel_id IN ?", ids)).Group("channel_id")
	last := visible(db.Model(&model.MessageModel{}).Select("id").Where("channel_id = totals.channel_id")).
		Order("created_at DESC, id DESC").Limit(1)
	var rows []struct {
		ChannelID                                                string
		Total                                                    int64
		CreatedAt                                                time.Time
		SenderIdentityName, SenderMemberName, Nickname, Username string
	}
	if err := db.Table("(?) AS totals", counts).
		Select("totals.channel_id, totals.total, m.created_at, m.sender_identity_name, m.sender_member_name, u.nickname, u.username").
		Joins("JOIN messages m ON m.id = (?)", last).
		Joins("LEFT JOIN users u ON u.id = m.user_id AND u.deleted_at IS NULL").Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.ChannelID] = channelDiscussionStats{
			ReplyCount: row.Total, LastMessageAt: row.CreatedAt.UnixMilli(),
			LastSpeakerName: strings.TrimSpace(firstNonEmpty(row.SenderIdentityName, row.SenderMemberName, row.Nickname, row.Username)),
		}
	}
	return out, nil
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

func buildChannelDiscussionViews(userID string, items []*model.ChannelDiscussionModel, parents map[string]discussionListParent, previews map[string]string) ([]*ChannelDiscussionView, error) {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ID)
	}
	stats, err := loadChannelDiscussionStats(ids)
	if err != nil {
		return nil, err
	}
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
		st := stats[item.ID]
		archivedAt := int64(0)
		if item.IsArchived && item.ArchivedAt != nil {
			archivedAt = item.ArchivedAt.UnixMilli()
		}
		views = append(views, &ChannelDiscussionView{
			ID:                item.ID,
			WorldID:           item.WorldID,
			ParentChannelID:   item.ParentChannelID,
			ParentChannelName: parents[item.ParentChannelID].name,
			SourceMessageID:   item.SourceMessageID,
			CreatorID:         item.CreatorID,
			Title:             channelDiscussionTitle(item, previews[item.SourceMessageID]),
			TitleCustom:       strings.TrimSpace(item.CustomTitle) != "",
			AudienceMode:      item.AudienceMode,
			IsArchived:        item.IsArchived,
			ArchiveReason:     item.EffectiveArchiveReason(),
			ArchivedAt:        archivedAt,
			AutoArchiveMins:   item.AutoArchiveMinutes,
			IsLocked:          item.IsLocked,
			ReplyCount:        st.ReplyCount,
			LastMessageAt:     st.LastMessageAt,
			LastSpeakerName:   st.LastSpeakerName,
			Following:         follows[item.ID],
			UnreadCount:       unread[item.ID],
			CreatedAt:         item.CreatedAt.UnixMilli(),
		})
	}
	return views, nil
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
	source := buildChannelDiscussionSourceRef(userID, discussion)
	items := []*model.ChannelDiscussionModel{discussion}
	parents := map[string]discussionListParent{parent.ID: {name: parent.Name, actor: newChannelDiscussionActor(userID, parent)}}
	views, err := buildChannelDiscussionViews(userID, items, parents, map[string]string{source.MessageID: source.Preview})
	if err != nil {
		return nil, err
	}
	view := views[0]
	view.Source = source
	view.Config = buildChannelDiscussionConfigView(discussion, parent)
	if creator := model.UserGet(discussion.CreatorID); creator != nil {
		if view.CreatorName = strings.TrimSpace(creator.Nickname); view.CreatorName == "" {
			view.CreatorName = strings.TrimSpace(creator.Username)
		}
	}
	if err := attachChannelDiscussionPermissions(userID, items, views, parents); err != nil {
		return nil, err
	}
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

// channelDiscussionExistingResult 返回来源消息已有的讨论区；没有，或在查询期间刚被删除时返回 nil。
func channelDiscussionExistingResult(userID, sourceMessageID string) (*ChannelDiscussionCreateResult, error) {
	existing, err := channelDiscussionGetBySource(model.GetDB(), sourceMessageID)
	if err != nil || existing.ID == "" {
		return nil, err
	}
	view, err := ChannelDiscussionDetail(userID, existing.ID)
	if err != nil {
		if current, lookupErr := model.ChannelDiscussionGet(existing.ID); lookupErr == nil && current.ID == "" {
			return nil, nil
		}
		return nil, err
	}
	return &ChannelDiscussionCreateResult{Discussion: view}, nil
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

	if result, err := channelDiscussionExistingResult(userID, msg.ID); err != nil || result != nil {
		return result, err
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

	followers := []string{userID}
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
		// 与来源编辑串行化，不能把预检时的公开状态或旧收件人写进新讨论区。
		var current model.MessageModel
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", msg.ID).Limit(1).Find(&current).Error; err != nil {
			return err
		}
		if current.ID == "" || current.IsDeleted || current.IsRevoked || current.ChannelID != parent.ID || current.UserID != msg.UserID {
			return ErrChannelDiscussionInvalidSource
		}
		discussion := &model.ChannelDiscussionModel{
			StringPKBaseModel:  model.StringPKBaseModel{ID: discussionID, CreatedAt: now, UpdatedAt: now},
			WorldID:            parent.WorldID,
			ParentChannelID:    parent.ID,
			SourceMessageID:    msg.ID,
			CreatorID:          userID,
			CustomTitle:        title,
			AudienceMode:       model.ChannelDiscussionAudienceChannel,
			AutoArchiveMinutes: model.ChannelDiscussionAutoArchiveDefaultMinutes,
			ActivityAnchorAt:   now.UnixMilli(),
		}
		if current.IsWhisper {
			participants, err := channelDiscussionMessageParticipants(tx, &current)
			if err != nil {
				return err
			}
			// 仅凭“查看全部悄悄话”权限不能把悄悄话扩散为讨论区。
			if !lo.Contains(participants, userID) {
				return ErrChannelDiscussionForbidden
			}
			data, _ := json.Marshal(participants)
			discussion.AudienceMode = model.ChannelDiscussionAudienceWhisper
			discussion.AudienceUserIDsJSON = string(data)
		}
		actor, err := discussionActorTx(tx, discussion, userID)
		if err != nil {
			return err
		}
		if !actor.speak {
			return ErrChannelDiscussionForbidden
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
			if err := model.ChannelReadInitTx(tx, discussionID, follower); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		if result, lookupErr := channelDiscussionExistingResult(userID, msg.ID); lookupErr != nil || result != nil {
			return result, lookupErr
		}
		if isUniqueConstraintErr(err) {
			// 占用来源消息的讨论区刚被删除，重试即可创建新的讨论区。
			return nil, ErrChannelDiscussionConflict
		}
		return nil, err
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
	parents, err := loadDiscussionListParents(userID, []string{parentChannelID}, false)
	if err != nil {
		return nil, err
	}
	var items []*model.ChannelDiscussionModel
	if err := model.GetDB().Where("parent_channel_id = ? AND source_message_id IN ?", parentChannelID, messageIDs).
		Order("created_at ASC").Find(&items).Error; err != nil {
		return nil, err
	}
	items = channelDiscussionFilterReadable(userID, items, parents)
	previews, err := discussionTitlePreviews(userID, items, parents)
	if err != nil {
		return nil, err
	}
	return buildChannelDiscussionViews(userID, items, parents, previews)
}

type discussionListParent struct {
	name, worldID          string
	actor                  channelDiscussionActor
	boundBot, readWhispers bool
}

// 角色只在本次请求内复用。和 pm.CanWithChannelRole 一样，公开频道附加 visitor，
// 根频道仅继承 ReadAll / TextSendAll，不继承管理权限。
func discussionChannelRoles(mapped []string, channelID, permType string) []string {
	if channelID == "" {
		return nil
	}
	prefix := "ch-" + channelID + "-"
	var roles []string
	for _, role := range mapped {
		if strings.HasPrefix(role, prefix) {
			roles = append(roles, role)
		}
	}
	if permType == "public" {
		roles = append(roles, prefix+"visitor")
	}
	return roles
}

// 关注列表可能跨频道、跨世界。单频道请求明确返回 403/404，关注列表跳过失权项。
func loadDiscussionListParents(userID string, ids []string, followed bool) (map[string]discussionListParent, error) {
	if strings.TrimSpace(userID) == "" {
		return nil, ErrChannelDiscussionForbidden
	}
	var rows []struct {
		model.ChannelModel
		RootPerm, MemberID, WorldRole string
		IsBot, AllowWhisperOverride   bool
	}
	db := model.GetDB()
	err := db.Table("channels AS c").
		Select(`c.id, c.name, c.world_id, c.status, c.perm_type, c.user_id,
			r.id AS root_id, r.perm_type AS root_perm, m.id AS member_id, m.role AS world_role,
			u.is_bot, w.id IS NOT NULL AS allow_whisper_override`).
		Joins("LEFT JOIN channels r ON r.id = c.root_id AND COALESCE(r.discussion_parent_id, '') = ''").
		Joins("LEFT JOIN world_members m ON m.world_id = c.world_id AND m.user_id = ?", userID).
		Joins("LEFT JOIN users u ON u.id = ? AND u.deleted_at IS NULL", userID).
		Joins("LEFT JOIN worlds w ON w.id = c.world_id AND w.status = ? AND w.strict_whisper_privacy = ?", "active", false).
		Where("c.id IN ? AND COALESCE(c.discussion_parent_id, '') = ''", ids).Find(&rows).Error
	if err != nil {
		return nil, err
	}
	if !followed && (len(rows) == 0 || IsChannelDeletedForAccess(&rows[0].ChannelModel)) {
		return nil, ErrChannelDiscussionNotFound
	}
	mapped, err := model.UserRoleMappingListByUserID(userID, "", "channel")
	if err != nil {
		return nil, err
	}
	admin := isSystemAdmin(userID)
	parents := make(map[string]discussionListParent, len(rows))
	for _, row := range rows {
		parent := &row.ChannelModel
		if IsChannelDeletedForAccess(parent) {
			continue
		}
		roles := discussionChannelRoles(mapped, parent.ID, parent.PermType)
		inherited := discussionChannelRoles(mapped, parent.RootId, row.RootPerm)
		boundBot := row.IsBot && len(lo.Intersect(parent.BotBindingRoleIDs(), mapped)) != 0
		if parent.WorldID != "" && row.MemberID == "" && !admin && !(followed && boundBot) {
			continue
		}
		if !discussionParentReadable(roles, inherited) {
			continue
		}
		parents[parent.ID] = discussionListParent{
			name: parent.Name, worldID: parent.WorldID, boundBot: boundBot,
			actor:        discussionActorFromRoles(userID, parent, row.WorldRole, admin, roles, inherited),
			readWhispers: row.AllowWhisperOverride && len(parent.ID) < 30 && (admin || pm.RolesGrant(roles, pm.PermFuncChannelMessageReadWhisperAll)),
		}
	}
	if !followed && len(parents) == 0 {
		return nil, ErrChannelDiscussionForbidden
	}
	return parents, nil
}

func channelDiscussionFilterReadable(userID string, items []*model.ChannelDiscussionModel, parents map[string]discussionListParent) []*model.ChannelDiscussionModel {
	out := make([]*model.ChannelDiscussionModel, 0, len(items))
	for _, item := range items {
		parent, ok := parents[item.ParentChannelID]
		if !ok || parent.worldID != item.WorldID {
			continue
		}
		if item.AudienceMode == model.ChannelDiscussionAudienceWhisper && !parent.boundBot && !lo.Contains(item.AudienceUserIDs(), userID) {
			continue
		}
		out = append(out, item)
	}
	return out
}

// ChannelDiscussionListResult 的 Truncated 表示还有更多讨论区未返回，客户端据此说明标题搜索的范围。
type ChannelDiscussionListResult struct {
	Items     []*ChannelDiscussionView
	Truncated bool
}

func listReadableDiscussions(q *gorm.DB, userID string, parents map[string]discussionListParent) (*ChannelDiscussionListResult, error) {
	q = q.Order("d.id ASC").Limit(channelDiscussionListLimit)
	followed := parents == nil
	if followed {
		parents = make(map[string]discussionListParent)
	}
	var readable []*model.ChannelDiscussionModel
	for offset := 0; ; offset += channelDiscussionListLimit {
		var batch []*model.ChannelDiscussionModel
		if err := q.Offset(offset).Find(&batch).Error; err != nil {
			return nil, err
		}
		page := parents
		if followed && len(batch) > 0 {
			ids := lo.Uniq(lo.Map(batch, func(d *model.ChannelDiscussionModel, _ int) string { return d.ParentChannelID }))
			var err error
			page, err = loadDiscussionListParents(userID, ids, true)
			if err != nil {
				return nil, err
			}
		}
		for _, item := range channelDiscussionFilterReadable(userID, batch, page) {
			parents[item.ParentChannelID] = page[item.ParentChannelID]
			readable = append(readable, item)
			if len(readable) > channelDiscussionListLimit {
				break
			}
		}
		if len(readable) > channelDiscussionListLimit || len(batch) < channelDiscussionListLimit {
			break
		}
	}
	truncated := len(readable) > channelDiscussionListLimit
	if truncated {
		readable = readable[:channelDiscussionListLimit]
	}
	previews, err := discussionTitlePreviews(userID, readable, parents)
	if err != nil {
		return nil, err
	}
	views, err := buildChannelDiscussionViews(userID, readable, parents, previews)
	if err != nil {
		return nil, err
	}
	if err := attachChannelDiscussionPermissions(userID, readable, views, parents); err != nil {
		return nil, err
	}
	return &ChannelDiscussionListResult{Items: views, Truncated: truncated}, nil
}

// ChannelDiscussionListByChannel 列出父频道下当前用户可访问的讨论区：活跃按最近发言倒序，归档按归档时间倒序。
func ChannelDiscussionListByChannel(userID, parentChannelID string, archived bool) (*ChannelDiscussionListResult, error) {
	parentChannelID = strings.TrimSpace(parentChannelID)
	parents, err := loadDiscussionListParents(userID, []string{parentChannelID}, false)
	if err != nil {
		return nil, err
	}
	q := model.GetDB().Table("channel_discussions AS d").Select("d.*").
		Joins("JOIN channels c ON c.id = d.id").
		Where("d.parent_channel_id = ? AND d.is_archived = ?", parentChannelID, archived)
	if archived {
		q = q.Order("d.archived_at DESC")
	}
	q = q.Order("c.recent_sent_at DESC").Order("d.created_at DESC")
	return listReadableDiscussions(q, userID, parents)
}

// ChannelDiscussionListFollowed 列出用户关注且仍可访问的讨论区（可限定世界），附带未读数。
func ChannelDiscussionListFollowed(userID, worldID string) (*ChannelDiscussionListResult, error) {
	q := model.GetDB().Table("channel_discussions AS d").Select("d.*").
		Joins("JOIN channel_discussion_follows f ON f.discussion_id = d.id AND f.user_id = ?", userID).
		Joins("JOIN channels c ON c.id = d.id")
	if worldID = strings.TrimSpace(worldID); worldID != "" {
		q = q.Where("d.world_id = ?", worldID)
	}
	return listReadableDiscussions(q.Order("d.is_archived ASC").Order("c.recent_sent_at DESC"), userID, nil)
}

// ChannelDiscussionSetFollow 关注或取消关注；只有可访问者能关注，关注本身不授予访问权限。
func ChannelDiscussionSetFollow(userID, discussionID string, follow bool) error {
	return withDiscussionWrite(userID, discussionID, func(tx *gorm.DB, d *model.ChannelDiscussionModel, _ channelDiscussionActor) error {
		if !follow {
			return tx.Where("discussion_id = ? AND user_id = ?", d.ID, userID).Delete(&model.ChannelDiscussionFollowModel{}).Error
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&model.ChannelDiscussionFollowModel{
			DiscussionID: d.ID, UserID: userID,
		}).Error; err != nil {
			return err
		}
		return model.ChannelReadInitTx(tx, d.ID, userID)
	})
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
	if !newChannelDiscussionActor(userID, parent).permissions(discussion, true).CanConfigure {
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
	err = withDiscussionWrite(userID, discussion.ID, func(tx *gorm.DB, current *model.ChannelDiscussionModel, actor channelDiscussionActor) error {
		if !actor.permissions(current, true).CanConfigure {
			return ErrChannelDiscussionManageDenied
		}
		if current.ConfigOverridesJSON != discussion.ConfigOverridesJSON {
			return ErrChannelDiscussionConflict
		}
		return tx.Model(current).Updates(map[string]any{"config_overrides_json": raw, "updated_at": time.Now()}).Error
	})
	if err != nil {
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
	_ = model.GetDB().Transaction(func(tx *gorm.DB) error {
		return ChannelDiscussionSyncSourceAudienceTx(tx, messageID)
	})
}

// ChannelDiscussionSyncSourceAudienceTx 与来源消息收件人的修改一起提交，避免异步通知前仍可读取或接收讨论消息。
func ChannelDiscussionSyncSourceAudienceTx(tx *gorm.DB, messageID string) error {
	discussion, err := channelDiscussionGetBySource(tx.Clauses(clause.Locking{Strength: "UPDATE"}), messageID)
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
	participants, err := channelDiscussionMessageParticipants(tx, &msg)
	if err != nil {
		return err
	}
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
	source := buildChannelDiscussionSourceRef(userID, discussion)
	parents := map[string]discussionListParent{parent.ID: {name: parent.Name}}
	views, err := buildChannelDiscussionViews(userID, []*model.ChannelDiscussionModel{discussion}, parents, map[string]string{source.MessageID: source.Preview})
	if err != nil {
		return nil
	}
	return views[0]
}
