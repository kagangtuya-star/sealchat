package service

import (
	"sort"
	"strings"
	"time"

	"github.com/samber/lo"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"sealchat/model"
	"sealchat/pm"
)

// 讨论区生命周期：发言、归档、锁定与删除都以 channel_discussions 行为互斥点。
// 锁定后从同一事务读取受众、父频道和角色；不能调用使用全局连接的权限查询。
func lockDiscussion(tx *gorm.DB, id string) (*model.ChannelDiscussionModel, error) {
	id = strings.TrimSpace(id)
	if model.IsSQLite() {
		// SQLite 忽略 FOR UPDATE，先取得写锁，避免读快照升级时与另一个写入竞争。
		if err := tx.Model(&model.ChannelDiscussionModel{}).Where("id = ?", id).
			UpdateColumn("activity_anchor_at", gorm.Expr("activity_anchor_at")).Error; err != nil {
			return nil, err
		}
	}
	var d model.ChannelDiscussionModel
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).Limit(1).Find(&d).Error; err != nil {
		return nil, err
	}
	if d.ID == "" {
		return nil, ErrChannelDiscussionNotFound
	}
	return &d, nil
}

func discussionActorTx(tx *gorm.DB, d *model.ChannelDiscussionModel, userID string) (channelDiscussionActor, error) {
	actor := channelDiscussionActor{userID: userID}
	read := func() *gorm.DB { return tx.Clauses(clause.Locking{Strength: "SHARE"}) }
	var parent model.ChannelModel
	if err := read().Where("id = ?", d.ParentChannelID).Limit(1).Find(&parent).Error; err != nil {
		return actor, err
	}
	if parent.ID == "" || parent.DiscussionParentID != "" || IsChannelDeletedForAccess(&parent) || parent.WorldID != d.WorldID {
		return actor, ErrChannelDiscussionNotFound
	}
	var member model.WorldMemberModel
	if err := read().Where("world_id = ? AND user_id = ?", d.WorldID, userID).Limit(1).Find(&member).Error; err != nil {
		return actor, err
	}
	system, err := model.UserRoleMappingListByUserIDTx(read(), userID, "", "system")
	if err != nil {
		return actor, err
	}
	admin := pm.RolesGrant(system, pm.PermModAdmin)
	channelRoles := func(channel *model.ChannelModel) ([]string, error) {
		roles, err := model.UserRoleMappingListByUserIDTx(read(), userID, channel.ID, "channel")
		if channel.PermType == "public" {
			roles = append(roles, "ch-"+channel.ID+"-visitor")
		}
		return roles, err
	}
	roles, err := channelRoles(&parent)
	if err != nil {
		return actor, err
	}
	var inherited []string
	if parent.RootId != "" {
		var root model.ChannelModel
		if err := read().Where("id = ?", parent.RootId).Limit(1).Find(&root).Error; err != nil {
			return actor, err
		}
		if root.ID != "" && root.DiscussionParentID == "" {
			inherited, err = channelRoles(&root)
			if err != nil {
				return actor, err
			}
		}
	}
	if (member.ID == "" && !admin) || (d.AudienceMode == model.ChannelDiscussionAudienceWhisper && !lo.Contains(d.AudienceUserIDs(), userID)) {
		var user model.UserModel
		if err := read().Select("id", "is_bot").Where("id = ?", userID).Limit(1).Find(&user).Error; err != nil {
			return actor, err
		}
		if !user.IsBot || len(lo.Intersect(parent.BotBindingRoleIDs(), append(roles, inherited...))) == 0 {
			return actor, ErrChannelDiscussionForbidden
		}
	}
	if !discussionParentReadable(roles, inherited) {
		return actor, ErrChannelDiscussionForbidden
	}
	return discussionActorFromRoles(userID, &parent, member.Role, admin, roles, inherited), nil
}

func discussionParentReadable(roles, inherited []string) bool {
	return pm.RolesGrant(roles, pm.PermFuncChannelRead, pm.PermFuncChannelReadAll) || pm.RolesGrant(inherited, pm.PermFuncChannelReadAll)
}

func discussionActorFromRoles(userID string, parent *model.ChannelModel, worldRole string, admin bool, roles, inherited []string) channelDiscussionActor {
	actor := channelDiscussionActor{userID: userID}
	actor.moderate = admin || parent.UserID == userID || worldRole == model.WorldRoleAdmin || worldRole == model.WorldRoleOwner ||
		lo.SomeBy(roles, func(role string) bool { return strings.HasSuffix(role, "-admin") || strings.HasSuffix(role, "-owner") }) ||
		pm.RolesGrant(roles, pm.PermFuncChannelManageInfo, pm.PermFuncChannelManageRole, pm.PermFuncChannelManageRoleRoot)
	actor.configure = pm.RolesGrant(roles, pm.PermFuncChannelManageInfo, pm.PermFuncChannelRoleLink)
	actor.speak = channelDiscussionParentActive(parent) && (pm.RolesGrant(roles, pm.PermFuncChannelTextSend, pm.PermFuncChannelTextSendAll) ||
		pm.RolesGrant(inherited, pm.PermFuncChannelTextSendAll))
	return actor
}

func withDiscussionWrite(userID, id string, fn func(*gorm.DB, *model.ChannelDiscussionModel, channelDiscussionActor) error) error {
	return model.GetDB().Transaction(func(tx *gorm.DB) error {
		d, err := lockDiscussion(tx, id)
		if err != nil {
			return err
		}
		actor, err := discussionActorTx(tx, d, userID)
		if err != nil {
			return err
		}
		return fn(tx, d, actor)
	})
}

// CheckDiscussionMessageWriteTx 与删除互斥，但历史消息操作不重置发言计时。
func CheckDiscussionMessageWriteTx(tx *gorm.DB, userID, id string) error {
	d, err := lockDiscussion(tx, id)
	if err != nil {
		return err
	}
	_, err = discussionActorTx(tx, d, userID)
	return err
}

// ChannelDiscussionSendGuard 记录发言主体，不能缓存权限结论；nil 表示目标不是讨论区。
type ChannelDiscussionSendGuard struct {
	discussionID string
	userID       string
	isBot        bool
}

// NewChannelDiscussionSendGuard 校验发言权限与讨论区状态，普通频道返回 nil。
// 机器人回复同样受归档约束，但锁定只限制普通成员，机器人视为系统参与者。
func NewChannelDiscussionSendGuard(userID, channelID string, isBot bool) (*ChannelDiscussionSendGuard, error) {
	channelID = strings.TrimSpace(channelID)
	if channelID == "" || len(channelID) >= 30 {
		return nil, nil
	}
	var channel model.ChannelModel
	if err := model.GetDB().Select("id", "discussion_parent_id").Limit(1).Find(&channel, "id = ?", channelID).Error; err != nil {
		return nil, err
	}
	if strings.TrimSpace(channel.DiscussionParentID) == "" {
		return nil, nil
	}
	discussion, parent, err := channelDiscussionLoad(channelID)
	if err != nil {
		return nil, err
	}
	moderate := isBot || channelDiscussionCanModerate(userID, parent)
	if err := channelDiscussionSendError(userID, discussion, parent, moderate); err != nil {
		return nil, err
	}
	return &ChannelDiscussionSendGuard{discussionID: discussion.ID, userID: userID, isBot: isBot}, nil
}

// ChannelDiscussionCheckSend 只做校验；实际写入消息须使用 ChannelDiscussionSendGuard。
func ChannelDiscussionCheckSend(userID, channelID string, isBot bool) error {
	_, err := NewChannelDiscussionSendGuard(userID, channelID, isBot)
	return err
}

// Claim 在消息所在事务内重新确认状态并更新自动归档计时起点，应是事务的首条语句。
// 计时起点严格递增，使并发的自动归档任务能识别出新发言。
func (g *ChannelDiscussionSendGuard) Claim(tx *gorm.DB) error {
	if g == nil {
		return nil
	}
	current, err := lockDiscussion(tx, g.discussionID)
	if err != nil {
		return err
	}
	actor, err := discussionActorTx(tx, current, g.userID)
	if err != nil {
		return err
	}
	if !actor.speak {
		return ErrChannelDiscussionForbidden
	}
	if err := channelDiscussionStateSendError(current, actor.moderate || g.isBot); err != nil {
		return err
	}
	return tx.Model(current).UpdateColumn("activity_anchor_at", max(current.ActivityAnchorAt+1, time.Now().UnixMilli())).Error
}

// Create 写入一条消息并返回影响行数；讨论区消息与状态校验在同一事务内完成，普通频道保持直接写入。
func (g *ChannelDiscussionSendGuard) Create(db *gorm.DB, msg *model.MessageModel) (int64, error) {
	if g == nil {
		result := db.Create(msg)
		return result.RowsAffected, result.Error
	}
	var rows int64
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := g.Claim(tx); err != nil {
			return err
		}
		result := tx.Create(msg)
		rows = result.RowsAffected
		return result.Error
	})
	return rows, err
}

// ClaimChannelDiscussionSends 占用多个目标；按 ID 排序以避免并发多目标写入互相死锁。
func ClaimChannelDiscussionSends(tx *gorm.DB, guards []*ChannelDiscussionSendGuard) error {
	active := lo.Filter(guards, func(g *ChannelDiscussionSendGuard, _ int) bool { return g != nil })
	sort.Slice(active, func(i, j int) bool { return active[i].discussionID < active[j].discussionID })
	for _, guard := range active {
		if err := guard.Claim(tx); err != nil {
			return err
		}
	}
	return nil
}

// channelDiscussionOthersParticipated 返回 ids 中有创建者以外成员参与过的讨论区。
// 消息只做软删除，因此撤回或删除的回复、悄悄话与掷骰消息都算参与；改写过发送者的消息以编辑历史为证。
// 机器人（含内置小海豹）的回复是系统输出，不算成员参与；发送者账号已无法查到时保守地视为参与。
func channelDiscussionOthersParticipated(tx *gorm.DB, creatorID string, ids []string) (map[string]bool, error) {
	out := make(map[string]bool, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	const query = `(EXISTS (SELECT 1 FROM messages m WHERE m.channel_id = c.id
		AND COALESCE(m.user_id, '') NOT IN ?
		AND NOT EXISTS (SELECT 1 FROM users u WHERE u.id = m.user_id AND u.is_bot = ?))
	OR EXISTS (SELECT 1 FROM message_edit_histories h WHERE h.channel_id = c.id
		AND COALESCE(h.edited_user_id, '') NOT IN ?
		AND NOT EXISTS (SELECT 1 FROM users u WHERE u.id = h.edited_user_id AND u.is_bot = ?)))`
	const builtinBot = "BOT:1000"
	var found []string
	err := tx.Table("channels AS c").Where("c.id IN ?", ids).
		Where(query, []string{creatorID, builtinBot}, true, []string{creatorID, builtinBot, ""}, true).
		Pluck("c.id", &found).Error
	for _, id := range found {
		out[id] = true
	}
	return out, err
}

type ChannelDiscussionPatch struct {
	Title    *string `json:"title"`
	Archived *bool   `json:"archived"`
	Locked   *bool   `json:"locked"`
	// AutoArchiveMinutes：0 表示永不，其余取值见 model.ChannelDiscussionAutoArchiveOptions。
	AutoArchiveMinutes *int `json:"autoArchiveMinutes"`
}

// ChannelDiscussionUpdate 修改标题、归档、锁定与自动归档时间。
func ChannelDiscussionUpdate(userID, discussionID string, patch ChannelDiscussionPatch) (*ChannelDiscussionView, error) {
	if m := patch.AutoArchiveMinutes; m != nil && *m != 0 && !lo.Contains(model.ChannelDiscussionAutoArchiveOptions, *m) {
		return nil, ErrChannelDiscussionInvalidInput
	}
	err := withDiscussionWrite(userID, discussionID, func(tx *gorm.DB, d *model.ChannelDiscussionModel, actor channelDiscussionActor) error {
		updates, err := channelDiscussionStateUpdates(actor, d, patch, time.Now())
		if err != nil || len(updates) == 0 {
			return err
		}
		if err := tx.Model(d).Updates(updates).Error; err != nil {
			return err
		}
		if name, ok := updates["custom_title"].(string); ok {
			if name == "" {
				name = "讨论区"
			}
			return tx.Model(&model.ChannelModel{}).Where("id = ?", d.ID).Update("name", name).Error
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return ChannelDiscussionDetail(userID, discussionID)
}

func channelDiscussionStateUpdates(actor channelDiscussionActor, discussion *model.ChannelDiscussionModel, patch ChannelDiscussionPatch, now time.Time) (map[string]any, error) {
	perms := actor.permissions(discussion, true)
	updates := map[string]any{}
	if patch.Title != nil {
		if !perms.CanManage {
			return nil, ErrChannelDiscussionManageDenied
		}
		updates["custom_title"] = discussionTruncateRunes(*patch.Title, channelDiscussionTitleMaxRunes)
	}
	if patch.AutoArchiveMinutes != nil && *patch.AutoArchiveMinutes != discussion.AutoArchiveMinutes {
		if !perms.CanManage {
			return nil, ErrChannelDiscussionManageDenied
		}
		updates["auto_archive_minutes"] = *patch.AutoArchiveMinutes
		if discussion.ActivityAnchorAt == 0 {
			// 升级前的讨论区没有计时起点，从启用时开始计时，避免立即被归档。
			updates["activity_anchor_at"] = now.UnixMilli()
		}
	}
	if patch.Archived != nil && *patch.Archived != discussion.IsArchived {
		if *patch.Archived {
			if !perms.CanManage {
				return nil, ErrChannelDiscussionManageDenied
			}
			updates["archived_at"] = now
			updates["archived_by"] = actor.userID
			updates["archive_reason"] = model.ChannelDiscussionArchivedByCreator
			if actor.moderate {
				updates["archive_reason"] = model.ChannelDiscussionArchivedByAdmin
			}
		} else {
			if !perms.CanUnarchive {
				return nil, ErrChannelDiscussionManageDenied
			}
			updates["archived_at"] = nil
			updates["archived_by"] = ""
			updates["archive_reason"] = ""
			updates["activity_anchor_at"] = now.UnixMilli()
		}
		updates["is_archived"] = *patch.Archived
	}
	if patch.Locked != nil && *patch.Locked != discussion.IsLocked {
		if !perms.CanModerate {
			return nil, ErrChannelDiscussionManageDenied
		}
		updates["is_locked"] = *patch.Locked
		if *patch.Locked {
			updates["locked_at"] = now
			updates["locked_by"] = actor.userID
		} else {
			updates["locked_at"] = nil
			updates["locked_by"] = ""
			updates["activity_anchor_at"] = now.UnixMilli()
		}
	}
	if len(updates) > 0 {
		updates["updated_at"] = now
	}
	return updates, nil
}

// ChannelDiscussionDeleted 是删除前的快照，仅用于向仍有权访问父频道的在线客户端同步。
type ChannelDiscussionDeleted struct {
	ID              string
	WorldID         string
	ParentChannelID string
	SourceMessageID string
	audienceMode    string
	audienceIDs     []string
}

// RecipientIDs 从世界成员和系统管理员中筛选在线收件人，不遍历全站连接。
// 讨论区行已删除，受众用删除前快照，父频道读取权限仍按当前角色判断。
func (d *ChannelDiscussionDeleted) RecipientIDs(online func(string) bool) ([]string, error) {
	parent, err := model.ChannelGet(d.ParentChannelID)
	if err != nil || parent.ID == "" || parent.WorldID != d.WorldID || parent.DiscussionParentID != "" || IsChannelDeletedForAccess(parent) {
		return nil, err
	}
	var root model.ChannelModel
	db := model.GetDB()
	if parent.RootId != "" {
		if err := db.Select("id, perm_type").Where("id = ? AND COALESCE(discussion_parent_id, '') = ''", parent.RootId).Limit(1).Find(&root).Error; err != nil {
			return nil, err
		}
	}

	var members, systemRoles, admins []string
	if err := db.Model(&model.WorldMemberModel{}).Where("world_id = ?", d.WorldID).Pluck("user_id", &members).Error; err != nil {
		return nil, err
	}
	if err := db.Model(&model.SystemRoleModel{}).Pluck("id", &systemRoles).Error; err != nil {
		return nil, err
	}
	// 未配置系统角色时，pm.Init 使用内置角色。
	adminRoles := lo.Filter(append(systemRoles, "sys-admin"), func(role string, _ int) bool {
		return pm.RolesGrant([]string{role}, pm.PermModAdmin)
	})
	if err := db.Model(&model.UserRoleMappingModel{}).Where("role_type = ? AND role_id IN ?", "system", adminRoles).Pluck("user_id", &admins).Error; err != nil {
		return nil, err
	}
	candidates := lo.Uniq(append(members, admins...))
	if d.audienceMode == model.ChannelDiscussionAudienceWhisper {
		candidates = lo.Intersect(candidates, d.audienceIDs)
	}
	candidates = lo.Filter(candidates, func(id string, _ int) bool { return id != "" && online(id) })
	var recipients []string
	for _, batch := range lo.Chunk(candidates, 500) {
		var mappings []model.UserRoleMappingModel
		q := db.Where("role_id LIKE ?", "ch-"+parent.ID+"-%")
		if root.ID != "" {
			q = q.Or("role_id LIKE ?", "ch-"+root.ID+"-%")
		}
		if err := db.Select("user_id, role_id").Where("role_type = ? AND user_id IN ?", "channel", batch).Where(q).Find(&mappings).Error; err != nil {
			return nil, err
		}
		byUser := make(map[string][]string)
		for _, m := range mappings {
			byUser[m.UserID] = append(byUser[m.UserID], m.RoleID)
		}
		for _, id := range batch {
			roles := discussionChannelRoles(byUser[id], parent.ID, parent.PermType)
			inherited := discussionChannelRoles(byUser[id], root.ID, root.PermType)
			if discussionParentReadable(roles, inherited) {
				recipients = append(recipients, id)
			}
		}
	}
	return recipients, nil
}

// ChannelDiscussionDelete 删除讨论区，对用户不可恢复：
//   - 讨论区行被移除，来源消息的唯一关联随之释放，可以重新创建全新的讨论区；
//   - 内部频道保留为 deleted 墓碑，以旧频道 ID 发起的访问都会被拒绝；
//   - 关注、已读与频道成员行一并清理；消息与附件沿用频道解散的软删约定保留在库中。
//
// 父频道、来源消息与其他讨论区不受影响。
func ChannelDiscussionDelete(userID, discussionID string) (*ChannelDiscussionDeleted, error) {
	var deleted *ChannelDiscussionDeleted
	err := withDiscussionWrite(userID, discussionID, func(tx *gorm.DB, discussion *model.ChannelDiscussionModel, actor channelDiscussionActor) error {
		if !actor.permissions(discussion, false).CanDelete {
			return ErrChannelDiscussionManageDenied
		}
		if !actor.moderate {
			others, err := channelDiscussionOthersParticipated(tx, userID, []string{discussion.ID})
			if err != nil {
				return err
			}
			if others[discussion.ID] {
				return ErrChannelDiscussionDeleteDenied
			}
		}
		if err := tx.Delete(discussion).Error; err != nil {
			return err
		}
		result := tx.Model(&model.ChannelModel{}).Where("id = ? AND discussion_parent_id = ?", discussion.ID, discussion.ParentChannelID).
			Updates(map[string]any{"status": model.ChannelStatusDeleted, "updated_at": time.Now()})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrChannelDiscussionConflict
		}
		if err := channelDiscussionDeleteUserState(tx, discussion.ID); err != nil {
			return err
		}
		deleted = &ChannelDiscussionDeleted{
			ID: discussion.ID, WorldID: discussion.WorldID, ParentChannelID: discussion.ParentChannelID,
			SourceMessageID: discussion.SourceMessageID, audienceMode: discussion.AudienceMode, audienceIDs: discussion.AudienceUserIDs(),
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return deleted, nil
}

func channelDiscussionDeleteUserState(tx *gorm.DB, discussionID string) error {
	if err := tx.Where("discussion_id = ?", discussionID).Delete(&model.ChannelDiscussionFollowModel{}).Error; err != nil {
		return err
	}
	if err := tx.Where("channel_id = ?", discussionID).Delete(&model.ChannelLatestReadModel{}).Error; err != nil {
		return err
	}
	return tx.Where("channel_id = ?", discussionID).Delete(&model.MemberModel{}).Error
}
