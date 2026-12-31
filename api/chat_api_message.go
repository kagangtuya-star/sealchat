package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"sealchat/pkg/contentstats"
	"sealchat/service"
	"sealchat/service/metrics"
	"sealchat/service/perfprofiler"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/samber/lo"
	ds "github.com/sealdice/dicescript"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"sealchat/model"
	"sealchat/pm"
	"sealchat/protocol"
	"sealchat/utils"
)

const (
	displayOrderGap     = 1024.0
	displayOrderEpsilon = 1e-6
	messageListBefore   = "before"
	messageListAfter    = "after"
)

type messageOrderPlacement struct {
	BeforeID string
	AfterID  string
}

type messageListCursor struct {
	DisplayOrder float64
	CreatedAt    time.Time
	MessageID    string
}

func normalizeMessageListDirection(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), messageListAfter) {
		return messageListAfter
	}
	return messageListBefore
}

func buildMessageListCursor(msg *model.MessageModel) string {
	if msg == nil || msg.ID == "" {
		return ""
	}
	orderStr := strconv.FormatFloat(msg.DisplayOrder, 'f', 8, 64)
	timeStr := strconv.FormatInt(msg.CreatedAt.UnixMilli(), 10)
	return fmt.Sprintf("%s|%s|%s", orderStr, timeStr, msg.ID)
}

func parseMessageListCursor(raw string) (messageListCursor, bool, error) {
	cursor := messageListCursor{}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return cursor, false, nil
	}
	if strings.Contains(trimmed, "|") {
		parts := strings.SplitN(trimmed, "|", 3)
		if len(parts) == 3 {
			order, err := strconv.ParseFloat(parts[0], 64)
			if err != nil {
				return cursor, false, err
			}
			ts, err := strconv.ParseInt(parts[1], 10, 64)
			if err != nil {
				return cursor, false, err
			}
			cursor.DisplayOrder = order
			cursor.CreatedAt = time.UnixMilli(ts)
			cursor.MessageID = parts[2]
			return cursor, true, nil
		}
	}

	legacyTs, err := strconv.ParseInt(trimmed, 36, 64)
	if err != nil {
		return cursor, false, err
	}
	cursor.DisplayOrder = float64(legacyTs)
	cursor.CreatedAt = time.UnixMilli(legacyTs)
	return cursor, true, nil
}

func buildWhisperVisibilityDiff(authorID string, oldRecipientIDs []string, newRecipientIDs []string) ([]string, []string) {
	updateTargets := normalizeWhisperTargetIDs(append([]string{authorID}, newRecipientIDs...))
	oldVisible := normalizeWhisperTargetIDs(append([]string{authorID}, oldRecipientIDs...))
	updateSet := make(map[string]struct{}, len(updateTargets))
	for _, id := range updateTargets {
		updateSet[id] = struct{}{}
	}
	removeTargets := make([]string, 0, len(oldVisible))
	for _, id := range oldVisible {
		if _, ok := updateSet[id]; ok {
			continue
		}
		removeTargets = append(removeTargets, id)
	}
	return updateTargets, removeTargets
}

func sameWhisperRecipientIDs(left []string, right []string) bool {
	left = normalizeWhisperTargetIDs(left)
	right = normalizeWhisperTargetIDs(right)
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

var hiddenDiceForwardPattern = regexp.MustCompile(`SEALCHAT-Group:([A-Za-z0-9_-]+)`)
var atTagIDPattern = regexp.MustCompile(`<at\b[^>]*\bid\s*=\s*(?:"([^"]+)"|'([^']+)')[^>]*/?>`)

func fillBotMentionNames(channelID, content string) string {
	channelID = strings.TrimSpace(channelID)
	if channelID == "" || strings.TrimSpace(content) == "" {
		return content
	}
	cache := make(map[string]string)
	return service.FillSatoriAtName(content, func(id string) string {
		id = strings.TrimSpace(id)
		if id == "" {
			return ""
		}
		if strings.EqualFold(id, "all") {
			return "全体成员"
		}
		if name, ok := cache[id]; ok {
			return name
		}
		name := resolveMentionDisplayNameForChannel(channelID, id)
		cache[id] = name
		return name
	})
}

func resolveMentionDisplayNameForChannel(channelID, targetUserID string) string {
	channelID = strings.TrimSpace(channelID)
	targetUserID = strings.TrimSpace(targetUserID)
	if channelID == "" || targetUserID == "" {
		return ""
	}

	db := model.GetDB()
	var snapshot struct {
		SenderIdentityName string
	}
	if err := db.Model(&model.MessageModel{}).
		Select("sender_identity_name").
		Where("channel_id = ? AND user_id = ? AND sender_identity_name <> ''", channelID, targetUserID).
		Order("created_at DESC").
		Limit(1).
		Scan(&snapshot).Error; err == nil {
		if name := strings.TrimSpace(snapshot.SenderIdentityName); name != "" {
			return name
		}
	}

	if identities, err := model.ChannelIdentityListVisible(channelID, targetUserID); err == nil && len(identities) > 0 {
		for _, identity := range identities {
			if identity == nil || !identity.IsDefault {
				continue
			}
			if name := strings.TrimSpace(identity.DisplayName); name != "" {
				return name
			}
		}
		for _, identity := range identities {
			if identity == nil {
				continue
			}
			if name := strings.TrimSpace(identity.DisplayName); name != "" {
				return name
			}
		}
	}

	if member, err := model.MemberGetByUserIDAndChannelIDBase(targetUserID, channelID, "", false); err == nil && member != nil {
		if name := strings.TrimSpace(member.Nickname); name != "" {
			return name
		}
	}

	if user := model.UserGet(targetUserID); user != nil {
		if name := strings.TrimSpace(user.Nickname); name != "" {
			return name
		}
		if name := strings.TrimSpace(user.Username); name != "" {
			return name
		}
	}

	return ""
}

func isUniqueConstraintError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	msg := err.Error()
	if strings.Contains(msg, "UNIQUE constraint failed") {
		return true
	}
	if strings.Contains(msg, "Error 1062") || strings.Contains(msg, "Duplicate entry") {
		return true
	}
	if strings.Contains(msg, "SQLSTATE 23505") || strings.Contains(msg, "duplicate key value") {
		return true
	}
	return false
}

func resolveMessageDisplayOrderForPlacement(db *gorm.DB, channelID string, placement messageOrderPlacement, currentMessageID string, fallback float64, reset *bool, allowRebalance bool) (float64, error) {
	beforeID := strings.TrimSpace(placement.BeforeID)
	afterID := strings.TrimSpace(placement.AfterID)
	currentMessageID = strings.TrimSpace(currentMessageID)
	if beforeID == "" && afterID == "" {
		return fallback, nil
	}

	var beforeMsg, afterMsg model.MessageModel
	loadNeighbor := func(messageID string, target *model.MessageModel) error {
		if messageID == "" {
			return nil
		}
		if messageID == currentMessageID {
			return fmt.Errorf("目标位置不能指向正在移动的消息")
		}
		if err := db.Where("id = ? AND channel_id = ? AND is_deleted = ?", messageID, channelID, false).Limit(1).Find(target).Error; err != nil {
			return err
		}
		if target.ID == "" {
			if messageID == beforeID {
				return fmt.Errorf("before_id 指定的消息不存在")
			}
			return fmt.Errorf("after_id 指定的消息不存在")
		}
		return nil
	}

	if err := loadNeighbor(beforeID, &beforeMsg); err != nil {
		return 0, err
	}
	if err := loadNeighbor(afterID, &afterMsg); err != nil {
		return 0, err
	}

	if beforeMsg.ID != "" && afterMsg.ID != "" && beforeMsg.ID == afterMsg.ID {
		return 0, fmt.Errorf("before_id 与 after_id 不应指向同一条消息")
	}
	// Resolve the real gap, including messages outside the client's loaded window.
	if afterMsg.ID != "" || beforeMsg.ID != "" {
		anchor, op, direction := afterMsg, ">", "asc"
		if anchor.ID == "" {
			anchor, op, direction = beforeMsg, "<", "desc"
		}
		var adjacent model.MessageModel
		err := db.Where("channel_id = ? AND is_deleted = ? AND id <> ?", channelID, false, currentMessageID).
			Where("(display_order, created_at, id) "+op+" (?, ?, ?)", anchor.DisplayOrder, anchor.CreatedAt, anchor.ID).
			Order("display_order " + direction + ", created_at " + direction + ", id " + direction).Limit(1).Find(&adjacent).Error
		if err != nil {
			return 0, err
		}
		if afterMsg.ID == "" {
			afterMsg, afterID = adjacent, adjacent.ID
		} else if beforeMsg.ID == "" {
			beforeMsg, beforeID = adjacent, adjacent.ID
		} else if adjacent.ID != beforeID {
			return 0, fmt.Errorf("目标位置已变化，请重试")
		}
	}

	newOrder := fallback
	switch {
	case beforeMsg.ID != "" && afterMsg.ID != "":
		if !hasDisplayOrderSpace(afterMsg.DisplayOrder, beforeMsg.DisplayOrder, 1) {
			if !allowRebalance {
				return 0, service.ErrLogReorderNeedsRebalance
			}
			if err := model.RebalanceChannelDisplayOrderTx(db, channelID); err != nil {
				return 0, err
			}
			*reset = true
			if err := loadNeighbor(beforeID, &beforeMsg); err != nil {
				return 0, err
			}
			if err := loadNeighbor(afterID, &afterMsg); err != nil {
				return 0, err
			}
		}
		if beforeMsg.ID == "" || afterMsg.ID == "" {
			return 0, fmt.Errorf("无法获取目标位置的邻居消息")
		}
		newOrder = afterMsg.DisplayOrder + (beforeMsg.DisplayOrder-afterMsg.DisplayOrder)/2
		if !(newOrder > afterMsg.DisplayOrder && newOrder < beforeMsg.DisplayOrder) {
			return 0, fmt.Errorf("目标位置已变化，请重试")
		}
	case beforeMsg.ID != "":
		newOrder = beforeMsg.DisplayOrder - displayOrderGap/2
	case afterMsg.ID != "":
		newOrder = afterMsg.DisplayOrder + displayOrderGap/2
	}

	return newOrder, nil
}

type typingOrderCandidate struct {
	userId    string
	orderKey  float64
	updatedAt int64
}

func buildTypingOrderSnapshot(
	channelId string,
	userConnInfo *utils.SyncMap[string, *utils.SyncMap[*WsSyncConn, *ConnInfo]],
) []typingOrderCandidate {
	if channelId == "" || userConnInfo == nil {
		return nil
	}
	candidates := map[string]typingOrderCandidate{}
	userConnInfo.Range(func(userId string, connMap *utils.SyncMap[*WsSyncConn, *ConnInfo]) bool {
		if connMap == nil {
			return true
		}
		connMap.Range(func(_ *WsSyncConn, info *ConnInfo) bool {
			if info == nil || info.ChannelId != channelId {
				return true
			}
			if !info.TypingEnabled || info.TypingState == protocol.TypingStateSilent {
				return true
			}
			if info.TypingWhisperTo != "" {
				return true
			}
			if info.TypingOrderKey <= 0 {
				return true
			}
			updated := info.TypingUpdatedAt
			existing, ok := candidates[userId]
			if !ok || updated > existing.updatedAt {
				candidates[userId] = typingOrderCandidate{
					userId:    userId,
					orderKey:  info.TypingOrderKey,
					updatedAt: updated,
				}
			}
			return true
		})
		return true
	})
	if len(candidates) == 0 {
		return nil
	}
	snapshot := make([]typingOrderCandidate, 0, len(candidates))
	for _, candidate := range candidates {
		snapshot = append(snapshot, candidate)
	}
	sort.Slice(snapshot, func(i, j int) bool {
		if snapshot[i].orderKey != snapshot[j].orderKey {
			return snapshot[i].orderKey < snapshot[j].orderKey
		}
		if snapshot[i].updatedAt != snapshot[j].updatedAt {
			return snapshot[i].updatedAt > snapshot[j].updatedAt
		}
		return snapshot[i].userId < snapshot[j].userId
	})
	return snapshot
}

func resolveTypingPreviewDisplayOrder(
	snapshot []typingOrderCandidate,
	senderId string,
	nowMs int64,
	windowMs int64,
) (float64, bool) {
	if len(snapshot) == 0 || windowMs <= 0 {
		return 0, false
	}
	rank := -1
	for i, item := range snapshot {
		if item.userId == senderId {
			rank = i
			break
		}
	}
	count := len(snapshot)
	if rank < 0 {
		rank = count
		count += 1
	}
	base := (nowMs / windowMs) * windowMs
	step := float64(windowMs) / float64(count+1)
	return float64(base) + step*float64(rank+1), true
}

func canReorderAllMessages(userID string, channel *model.ChannelModel) bool {
	if channel == nil {
		return false
	}
	if channel.UserID == userID {
		return true
	}
	if pm.CanWithSystemRole(userID, pm.PermModAdmin) {
		return true
	}
	if pm.CanWithChannelRole(userID, channel.ID,
		pm.PermFuncChannelManageInfo,
		pm.PermFuncChannelManageRole,
		pm.PermFuncChannelRoleLinkRoot,
		pm.PermFuncChannelRoleUnlinkRoot,
		pm.PermFuncChannelMemberRemove,
	) {
		return true
	}
	return false
}

func apiMessageGet(ctx *ChatContext, data *struct {
	ChannelID string `json:"channel_id"`
	MessageID string `json:"message_id"`
}) (any, error) {
	db := model.GetDB()

	// 权限检查
	channelId := data.ChannelID
	if ctx.IsReadOnly() {
		if _, err := checkReadOnlyChannelAccess(ctx, channelId); err != nil {
			return nil, err
		}
	} else if len(channelId) < 30 {
		if !pm.CanWithChannelRole(ctx.User.ID, channelId, pm.PermFuncChannelRead, pm.PermFuncChannelReadAll) {
			return nil, nil
		}
	} else {
		fr, _ := model.FriendRelationGetByID(channelId)
		if fr.ID == "" {
			return nil, nil
		}
	}

	var item model.MessageModel
	canReadAllWhispers := canUserReadAllWhispersInChannel(ctx.User.ID, data.ChannelID)
	q := db.Where("channel_id = ? AND id = ?", data.ChannelID, data.MessageID)
	q = q.Where("is_deleted = ?", false)
	q = applyWhisperVisibilityFilterWithReadAll(q, ctx.User.ID, canReadAllWhispers)
	q.Limit(1).Find(&item)

	if item.ID == "" {
		return nil, nil
	}

	return map[string]any{
		"id":            item.ID,
		"channel_id":    item.ChannelID,
		"created_at":    item.CreatedAt.UnixMilli(),
		"display_order": item.DisplayOrder,
	}, nil
}

func apiMessageFirst(ctx *ChatContext, data *struct {
	ChannelID string `json:"channel_id"`
}) (any, error) {
	db := model.GetDB()
	channelID := strings.TrimSpace(data.ChannelID)
	if channelID == "" {
		return nil, fmt.Errorf("channel_id 不能为空")
	}

	if ctx.IsReadOnly() {
		if _, err := checkReadOnlyChannelAccess(ctx, channelID); err != nil {
			return nil, err
		}
	} else if len(channelID) < 30 {
		channel, err := model.ChannelGet(channelID)
		if err != nil {
			return nil, err
		}
		if channel == nil || strings.TrimSpace(channel.ID) == "" {
			return nil, fmt.Errorf("频道不存在")
		}
		if service.IsChannelDeletedForAccess(channel) {
			return nil, fmt.Errorf("频道已被解散")
		}
		if !pm.CanWithChannelRole(ctx.User.ID, channelID, pm.PermFuncChannelRead, pm.PermFuncChannelReadAll) {
			return nil, nil
		}
	} else {
		fr, _ := model.FriendRelationGetByID(channelID)
		if fr.ID == "" {
			return nil, nil
		}
	}

	canReadAllWhispers := canUserReadAllWhispersInChannel(ctx.User.ID, channelID)
	var item struct {
		ID           string    `gorm:"column:id"`
		ChannelID    string    `gorm:"column:channel_id"`
		CreatedAt    time.Time `gorm:"column:created_at"`
		DisplayOrder float64   `gorm:"column:display_order"`
	}
	q := db.Model(&model.MessageModel{}).
		Where("channel_id = ?", channelID).
		Where("is_deleted = ?", false)
	q = applyWhisperVisibilityFilterWithReadAll(q, ctx.User.ID, canReadAllWhispers)
	if err := q.Select("id, channel_id, created_at, display_order").
		Order("display_order ASC").
		Order("created_at ASC").
		Order("id ASC").
		Limit(1).
		Find(&item).Error; err != nil {
		return nil, err
	}
	if item.ID == "" {
		return nil, nil
	}

	return map[string]any{
		"id":            item.ID,
		"channel_id":    item.ChannelID,
		"created_at":    item.CreatedAt.UnixMilli(),
		"display_order": item.DisplayOrder,
	}, nil
}

func apiMessageRevokedDraft(ctx *ChatContext, data *struct {
	ChannelID string `json:"channel_id"`
	MessageID string `json:"message_id"`
}) (any, error) {
	db := model.GetDB()
	channelID := strings.TrimSpace(data.ChannelID)
	messageID := strings.TrimSpace(data.MessageID)
	if channelID == "" || messageID == "" {
		return nil, fmt.Errorf("channel_id 和 message_id 不能为空")
	}

	// 权限检查（与 message.get 一致）
	if ctx.IsReadOnly() {
		if _, err := checkReadOnlyChannelAccess(ctx, channelID); err != nil {
			return nil, err
		}
	} else if len(channelID) < 30 {
		if !pm.CanWithChannelRole(ctx.User.ID, channelID, pm.PermFuncChannelRead, pm.PermFuncChannelReadAll) {
			return nil, nil
		}
	} else {
		fr, _ := model.FriendRelationGetByID(channelID)
		if fr.ID == "" {
			return nil, nil
		}
	}

	var item model.MessageModel
	q := db.Where("channel_id = ? AND id = ?", channelID, messageID)
	q = q.Where("is_deleted = ?", false)
	q = applyWhisperVisibilityFilter(q, ctx.User.ID, channelID)
	q.Limit(1).Find(&item)
	if item.ID == "" {
		return nil, nil
	}

	// 仅消息作者可恢复撤回文案
	if item.UserID != ctx.User.ID {
		return nil, nil
	}
	if !item.IsRevoked {
		return nil, nil
	}
	if strings.TrimSpace(item.Content) == "" {
		return nil, nil
	}

	icMode := strings.ToLower(strings.TrimSpace(item.ICMode))
	if icMode != "ooc" {
		icMode = "ic"
	}

	return map[string]any{
		"message_id":          item.ID,
		"channel_id":          item.ChannelID,
		"content":             item.Content,
		"is_whisper":          item.IsWhisper,
		"whisper_to":          item.WhisperTo,
		"ic_mode":             icMode,
		"identity_id":         item.SenderIdentityID,
		"identity_variant_id": item.SenderIdentityVariantID,
	}, nil
}

func clampMessageContextWindow(value int, defaultValue int) int {
	if value <= 0 {
		return defaultValue
	}
	if value > 50 {
		return 50
	}
	return value
}

func apiMessageContext(ctx *ChatContext, data *struct {
	ChannelID       string `json:"channel_id"`
	MessageID       string `json:"message_id"`
	Before          int    `json:"before"`
	After           int    `json:"after"`
	IncludeArchived *bool  `json:"include_archived"`
	IncludeOOC      *bool  `json:"include_ooc"`
	ICOnly          bool   `json:"ic_only"`
}) (any, error) {
	db := model.GetDB()
	channelID := strings.TrimSpace(data.ChannelID)
	messageID := strings.TrimSpace(data.MessageID)
	if channelID == "" || messageID == "" {
		return nil, fmt.Errorf("channel_id 和 message_id 不能为空")
	}

	// 权限检查（与 message.get 保持一致）
	if ctx.IsReadOnly() {
		if _, err := checkReadOnlyChannelAccess(ctx, channelID); err != nil {
			return nil, err
		}
	} else if len(channelID) < 30 {
		if !pm.CanWithChannelRole(ctx.User.ID, channelID, pm.PermFuncChannelRead, pm.PermFuncChannelReadAll) {
			return nil, nil
		}
	} else {
		fr, _ := model.FriendRelationGetByID(channelID)
		if fr.ID == "" {
			return nil, nil
		}
	}

	includeArchived := true
	if data.IncludeArchived != nil {
		includeArchived = *data.IncludeArchived
	}
	includeOOC := true
	if data.IncludeOOC != nil {
		includeOOC = *data.IncludeOOC
	}
	beforeLimit := clampMessageContextWindow(data.Before, 12)
	afterLimit := clampMessageContextWindow(data.After, 12)
	canReadAllWhispers := canUserReadAllWhispersInChannel(ctx.User.ID, channelID)
	baseQuery := func() *gorm.DB {
		q := db.Model(&model.MessageModel{}).
			Where("channel_id = ?", channelID).
			Where("is_deleted = ?", false)
		q = applyWhisperVisibilityFilterWithReadAll(q, ctx.User.ID, canReadAllWhispers)
		if !includeArchived {
			q = q.Where("is_archived = ?", false)
		}
		if data.ICOnly {
			q = q.Where("ic_mode = ?", "ic")
		} else if !includeOOC {
			q = q.Where("ic_mode <> ?", "ooc")
		}
		return q
	}

	var raw model.MessageModel
	db.Model(&model.MessageModel{}).
		Where("channel_id = ? AND id = ?", channelID, messageID).
		Limit(1).
		Find(&raw)
	if raw.ID == "" {
		return &struct {
			Data           []*model.MessageModel `json:"data"`
			TargetID       string                `json:"target_id"`
			BeforeCursor   string                `json:"before_cursor"`
			AfterCursor    string                `json:"after_cursor"`
			HasMoreBefore  bool                  `json:"has_more_before"`
			HasMoreAfter   bool                  `json:"has_more_after"`
			NotFoundReason string                `json:"not_found_reason,omitempty"`
		}{
			Data:           []*model.MessageModel{},
			TargetID:       messageID,
			NotFoundReason: "not_exists",
		}, nil
	}
	if raw.IsDeleted {
		return &struct {
			Data           []*model.MessageModel `json:"data"`
			TargetID       string                `json:"target_id"`
			BeforeCursor   string                `json:"before_cursor"`
			AfterCursor    string                `json:"after_cursor"`
			HasMoreBefore  bool                  `json:"has_more_before"`
			HasMoreAfter   bool                  `json:"has_more_after"`
			NotFoundReason string                `json:"not_found_reason,omitempty"`
		}{
			Data:           []*model.MessageModel{},
			TargetID:       messageID,
			NotFoundReason: "deleted",
		}, nil
	}

	var target model.MessageModel
	targetQuery := baseQuery().
		Where("id = ?", messageID).
		Preload("User", func(db *gorm.DB) *gorm.DB {
			return db.Select("id, username, nickname, avatar, is_bot")
		}).
		Preload("Member", func(db *gorm.DB) *gorm.DB {
			return db.Select("id, nickname, channel_id")
		}).
		Limit(1)
	targetQuery.Find(&target)
	if target.ID == "" {
		return &struct {
			Data           []*model.MessageModel `json:"data"`
			TargetID       string                `json:"target_id"`
			BeforeCursor   string                `json:"before_cursor"`
			AfterCursor    string                `json:"after_cursor"`
			HasMoreBefore  bool                  `json:"has_more_before"`
			HasMoreAfter   bool                  `json:"has_more_after"`
			NotFoundReason string                `json:"not_found_reason,omitempty"`
		}{
			Data:           []*model.MessageModel{},
			TargetID:       messageID,
			NotFoundReason: "no_permission",
		}, nil
	}

	beforeItems := make([]*model.MessageModel, 0, beforeLimit)
	hasMoreBefore := false
	if beforeLimit > 0 {
		baseQuery().
			Where("(display_order < ?) OR (display_order = ? AND created_at < ?) OR (display_order = ? AND created_at = ? AND id < ?)",
				target.DisplayOrder,
				target.DisplayOrder,
				target.CreatedAt,
				target.DisplayOrder,
				target.CreatedAt,
				target.ID,
			).
			Order("display_order desc").
			Order("created_at desc").
			Order("id desc").
			Preload("User", func(db *gorm.DB) *gorm.DB {
				return db.Select("id, username, nickname, avatar, is_bot")
			}).
			Preload("Member", func(db *gorm.DB) *gorm.DB {
				return db.Select("id, nickname, channel_id")
			}).
			Limit(beforeLimit + 1).
			Find(&beforeItems)
		if len(beforeItems) > beforeLimit {
			hasMoreBefore = true
			beforeItems = beforeItems[:beforeLimit]
		}
		beforeItems = lo.Reverse(beforeItems)
	}

	afterItems := make([]*model.MessageModel, 0, afterLimit)
	hasMoreAfter := false
	if afterLimit > 0 {
		baseQuery().
			Where("(display_order > ?) OR (display_order = ? AND created_at > ?) OR (display_order = ? AND created_at = ? AND id > ?)",
				target.DisplayOrder,
				target.DisplayOrder,
				target.CreatedAt,
				target.DisplayOrder,
				target.CreatedAt,
				target.ID,
			).
			Order("display_order asc").
			Order("created_at asc").
			Order("id asc").
			Preload("User", func(db *gorm.DB) *gorm.DB {
				return db.Select("id, username, nickname, avatar, is_bot")
			}).
			Preload("Member", func(db *gorm.DB) *gorm.DB {
				return db.Select("id, nickname, channel_id")
			}).
			Limit(afterLimit + 1).
			Find(&afterItems)
		if len(afterItems) > afterLimit {
			hasMoreAfter = true
			afterItems = afterItems[:afterLimit]
		}
	}

	items := make([]*model.MessageModel, 0, len(beforeItems)+1+len(afterItems))
	items = append(items, beforeItems...)
	items = append(items, &target)
	items = append(items, afterItems...)

	for _, item := range items {
		if item.IsRevoked || item.IsDeleted {
			item.Content = ""
		}
		item.EnsureWhisperMeta()
	}

	if ctx.User != nil && len(items) > 0 {
		ids := make([]string, 0, len(items))
		for _, item := range items {
			if item.ID != "" {
				ids = append(ids, item.ID)
			}
		}
		if len(ids) > 0 {
			reactionMap, err := service.ListMessageReactionsForMessages(ids, ctx.User.ID)
			if err != nil {
				log.Printf("加载消息上下文反应摘要失败: %v", err)
			} else {
				for _, item := range items {
					if list, ok := reactionMap[item.ID]; ok {
						item.Reactions = list
					} else {
						item.Reactions = []model.MessageReactionListItem{}
					}
				}
			}
		}
	}

	beforeCursor := ""
	afterCursor := ""
	if len(items) > 0 {
		beforeCursor = buildMessageListCursor(items[0])
		afterCursor = buildMessageListCursor(items[len(items)-1])
	}

	return &struct {
		Data           []*model.MessageModel `json:"data"`
		TargetID       string                `json:"target_id"`
		BeforeCursor   string                `json:"before_cursor"`
		AfterCursor    string                `json:"after_cursor"`
		HasMoreBefore  bool                  `json:"has_more_before"`
		HasMoreAfter   bool                  `json:"has_more_after"`
		NotFoundReason string                `json:"not_found_reason,omitempty"`
	}{
		Data:          items,
		TargetID:      target.ID,
		BeforeCursor:  beforeCursor,
		AfterCursor:   afterCursor,
		HasMoreBefore: hasMoreBefore,
		HasMoreAfter:  hasMoreAfter,
	}, nil
}

type messageDeletePayload struct {
	ChannelID       string `json:"channel_id"`
	MessageID       string `json:"message_id"`
	ExpectedVersion *int64 `json:"expected_version"`
	ClientOpID      string `json:"client_op_id"`
}

type messageRemovePayload struct {
	ChannelID        string           `json:"channel_id"`
	MessageID        string           `json:"message_id"`
	MessageIDs       []string         `json:"message_ids"`
	ExpectedVersion  *int64           `json:"expected_version"`
	ExpectedVersions map[string]int64 `json:"expected_versions"`
	ClientOpID       string           `json:"client_op_id"`
}

type messageRemoveResult struct {
	Success    bool     `json:"success"`
	MessageIDs []string `json:"message_ids,omitempty"`
}

func apiMessageDelete(ctx *ChatContext, data *messageDeletePayload) (any, error) {
	discussion, err := checkDiscussionMessageAccess(ctx.User.ID, data.ChannelID)
	if err != nil {
		return nil, err
	}
	opHash, replay, err := service.MessageOperationReplay(ctx.User.ID, data.ClientOpID, "message.delete", data)
	if err != nil {
		return nil, err
	}
	if replay != nil {
		return replay, nil
	}
	db := model.GetDB()
	item := model.MessageModel{}
	db.Where("channel_id = ? and id = ?", data.ChannelID, data.MessageID).Limit(1).Find(&item)
	if item.ID != "" {
		if item.IsDeleted {
			return nil, fmt.Errorf("消息已删除，无法撤回")
		}
		if item.UserID != ctx.User.ID {
			if data.ExpectedVersion != nil || data.ClientOpID != "" {
				return nil, fmt.Errorf("PERMISSION_DENIED: 无权撤回此消息")
			}
			return nil, nil // 失败了
		}

		item.IsRevoked = true
		if err := db.Transaction(func(tx *gorm.DB) error {
			if discussion {
				if err := service.CheckDiscussionMessageWriteTx(tx, ctx.User.ID, item.ChannelID); err != nil {
					return err
				}
			}
			if err := model.MessageUpdateTx(tx, item.ID, data.ExpectedVersion, map[string]any{"is_revoked": true}); err != nil {
				return err
			}
			if err := tx.Where("id = ?", item.ID).Take(&item).Error; err != nil {
				return err
			}
			return service.RecordMessageOperation(tx, ctx.User.ID, data.ClientOpID, opHash, map[string]any{"success": true, "version": item.Version})
		}); err != nil {
			return nil, err
		}
		service.TTSCancelMessage(item.ID)

		var channel model.ChannelModel
		db.Where("id = ?", data.ChannelID).Limit(1).Find(&channel)
		if channel.ID == "" {
			return nil, nil
		}
		channelData := channel.ToProtocolType()

		event := &protocol.Event{
			// 协议规定: 事件中必须含有 channel，message，user
			Type:    protocol.EventMessageDeleted,
			Message: item.ToProtocolType2(channelData),
			Channel: channelData,
			User:    ctx.User.ToProtocolType(),
		}
		if item.IsWhisper {
			recipients := resolveWhisperRecipients(item.WhisperTo, model.GetWhisperRecipientIDs(item.ID), item.UserID)
			ctx.BroadcastEventInChannelToUsers(data.ChannelID, append(recipients, item.UserID), event)
		} else {
			ctx.BroadcastEventInChannel(data.ChannelID, event)
		}

		_ = model.WebhookEventLogAppendForMessage(data.ChannelID, "message-deleted", item.ID)
		go notifyChannelDiscussionMessagesChanged(data.ChannelID, item.ID)

		return &struct {
			Success bool `json:"success"`
		}{Success: true}, nil
	}

	if data.ExpectedVersion != nil || data.ClientOpID != "" {
		return nil, fmt.Errorf("NOT_FOUND: 消息不存在")
	}
	return nil, nil
}

func apiMessageRemove(ctx *ChatContext, data *messageRemovePayload) (any, error) {
	if _, err := checkDiscussionMessageAccess(ctx.User.ID, data.ChannelID); err != nil {
		return nil, err
	}
	opHash, replay, replayErr := service.MessageOperationReplay(ctx.User.ID, data.ClientOpID, "message.remove", data)
	if replayErr != nil {
		return nil, replayErr
	}
	if replay != nil {
		return replay, nil
	}
	channelID := strings.TrimSpace(data.ChannelID)
	ids := make([]string, 0, len(data.MessageIDs)+1)
	if trimmed := strings.TrimSpace(data.MessageID); trimmed != "" {
		ids = append(ids, trimmed)
	}
	ids = append(ids, collectMessageIDs(data.MessageIDs)...)
	ids = lo.Uniq(ids)
	if len(ids) > 200 {
		return nil, fmt.Errorf("TOO_LARGE: 每次最多删除 200 条消息")
	}
	if data.ExpectedVersion != nil && len(ids) == 1 {
		data.ExpectedVersions = map[string]int64{ids[0]: *data.ExpectedVersion}
	}
	if err := service.ValidateMessageExpectedVersions(ids, data.ExpectedVersions); err != nil {
		return nil, err
	}
	if channelID == "" || len(ids) == 0 {
		return nil, fmt.Errorf("channel_id 和 message_id/message_ids 不能为空")
	}

	channel, messages, err := loadArchiveContext(channelID, ids)
	if err != nil {
		return nil, err
	}
	if channel == nil || channel.ID == "" {
		return nil, fmt.Errorf("频道不存在")
	}
	if len(messages) == 0 {
		return nil, fmt.Errorf("消息不存在或已删除")
	}
	if len(messages) != len(ids) {
		return nil, fmt.Errorf("部分消息不存在或已删除")
	}

	operatorID := ctx.User.ID
	operatorCheckedAdmin := false
	operatorIsSystemAdmin := false
	operatorRank := channelMemberRoleRankNone
	for _, msg := range messages {
		targetUserID := msg.UserID
		if targetUserID == operatorID {
			continue
		}
		if !operatorCheckedAdmin {
			operatorCheckedAdmin = true
			operatorIsSystemAdmin = pm.CanWithSystemRole(operatorID, pm.PermModAdmin)
			operatorRank = getChannelMemberRoleRank(channel, channelID, operatorID)
		}
		if operatorRank < channelMemberRoleRankAdmin && !operatorIsSystemAdmin {
			return nil, fmt.Errorf("无权限删除该消息")
		}
		if !operatorIsSystemAdmin && !canModerateTargetByRank(channel, channelID, operatorID, targetUserID) {
			return nil, fmt.Errorf("无法删除拥有管理员权限的成员消息")
		}
	}

	now := time.Now()
	updateData := map[string]any{
		"is_deleted": true,
		"deleted_at": now,
		"deleted_by": operatorID,
		"content":    "",
	}
	mentionInvalidationPlans, err := loadMessageMentionInvalidationPlans(messages)
	if err != nil {
		return nil, err
	}
	db := model.GetDB()
	var rowsAffected int64
	if err := db.Transaction(func(tx *gorm.DB) error {
		if channel.DiscussionParentID != "" {
			if err := service.CheckDiscussionMessageWriteTx(tx, ctx.User.ID, channel.ID); err != nil {
				return err
			}
		}
		for _, msg := range messages {
			var expected *int64
			if data.ExpectedVersions != nil {
				v := data.ExpectedVersions[msg.ID]
				expected = &v
			}
			if err := model.MessageUpdateTx(tx, msg.ID, expected, updateData); err != nil {
				return err
			}
			rowsAffected++
			if err := tx.Where("id = ?", msg.ID).Take(msg).Error; err != nil {
				return err
			}
		}
		if err := invalidateMessageMentionWatermarksTx(tx, mentionInvalidationPlans); err != nil {
			return err
		}
		return service.RecordMessageOperation(tx, ctx.User.ID, data.ClientOpID, opHash, &messageRemoveResult{Success: true, MessageIDs: ids})
	}); err != nil {
		return nil, err
	}
	if rowsAffected == 0 {
		return nil, fmt.Errorf("消息不存在或已删除")
	}

	for _, msg := range messages {
		msg.IsDeleted = true
		service.TTSCancelMessage(msg.ID)
		msg.DeletedBy = operatorID
		msg.Content = ""
		msg.DeletedAt = &now
	}
	hydrateMessagesForBroadcast(messages)

	channelData := channel.ToProtocolType()
	operator := ctx.User.ToProtocolType()
	for _, msg := range messages {
		messageData := buildProtocolMessage(msg, channelData)
		if msg.User != nil {
			messageData.User = msg.User.ToProtocolType()
		}
		ev := &protocol.Event{
			Type:    protocol.EventMessageRemoved,
			Message: messageData,
			Channel: channelData,
			User:    operator,
		}

		if msg.IsWhisper {
			recipients := []string{ctx.User.ID}
			if msg.UserID != "" {
				recipients = append(recipients, msg.UserID)
			}
			if msg.WhisperTo != "" {
				recipients = append(recipients, msg.WhisperTo)
			}
			recipientIDs := model.GetWhisperRecipientIDs(msg.ID)
			if len(recipientIDs) > 0 {
				recipients = append(recipients, recipientIDs...)
			}
			recipients = lo.Uniq(recipients)
			ctx.BroadcastEventInChannelToUsers(channelID, recipients, ev)
		} else {
			ctx.BroadcastEventInChannel(channelID, ev)
			ctx.BroadcastEventInChannelForBot(channelID, ev)
		}

		_ = model.WebhookEventLogAppendForMessage(channelID, "message-removed", msg.ID)
	}
	go notifyChannelDiscussionMessagesChanged(channelID, ids...)

	return &messageRemoveResult{
		Success:    true,
		MessageIDs: ids,
	}, nil
}

func messageQuoteIDs(m *model.MessageModel) []string {
	if m.QuoteID == "" {
		return nil
	}
	return []string{m.QuoteID}
}

func hydrateMessagesForBroadcast(messages []*model.MessageModel) {
	if len(messages) == 0 {
		return
	}
	// Reload persisted snapshots together with trigger-maintained versions.
	// Pairing a new version with pre-commit content would defeat client CAS.
	for start := 0; start < len(messages); start += 200 {
		end := start + 200
		if end > len(messages) {
			end = len(messages)
		}
		ids := []string{}
		targets := map[string]*model.MessageModel{}
		for _, m := range messages[start:end] {
			ids = append(ids, m.ID)
			targets[m.ID] = m
			m.Version = 0
		}
		var fresh []model.MessageModel
		if model.GetDB().Where("id IN ?", ids).Find(&fresh).Error == nil {
			for _, m := range fresh {
				target := targets[m.ID]
				user, member := target.User, target.Member
				*target = m
				target.User = user
				target.Member = member
			}
		}
	}

	utils.QueryOneToManyMap(model.GetDB(), messages, messageQuoteIDs, func(i *model.MessageModel, x []*model.MessageModel) {
		if len(x) == 0 || x[0] == nil {
			return
		}
		if x[0].IsWhisper || x[0].IsRevoked || x[0].IsDeleted || x[0].ChannelID != i.ChannelID {
			return
		}
		i.Quote = x[0]
	}, "id, version, content, created_at, user_id, is_whisper, is_revoked, is_deleted, whisper_to, channel_id, whisper_sender_member_id, whisper_sender_member_name, whisper_sender_user_name, whisper_sender_user_nick, whisper_target_member_id, whisper_target_member_name, whisper_target_user_name, whisper_target_user_nick")

	var whisperMsgIDs []string
	for _, item := range messages {
		if item.IsWhisper {
			whisperMsgIDs = append(whisperMsgIDs, item.ID)
		}
		if item.Quote != nil && item.Quote.IsWhisper {
			whisperMsgIDs = append(whisperMsgIDs, item.Quote.ID)
		}
	}
	recipientMap := model.GetWhisperRecipientIDsBatch(whisperMsgIDs)

	whisperIDSet := map[string]struct{}{}
	for _, item := range messages {
		if item.WhisperTo != "" {
			whisperIDSet[item.WhisperTo] = struct{}{}
		}
		if ids, ok := recipientMap[item.ID]; ok {
			for _, id := range ids {
				whisperIDSet[id] = struct{}{}
			}
		}
		if item.Quote != nil {
			if item.Quote.WhisperTo != "" {
				whisperIDSet[item.Quote.WhisperTo] = struct{}{}
			}
			if ids, ok := recipientMap[item.Quote.ID]; ok {
				for _, id := range ids {
					whisperIDSet[id] = struct{}{}
				}
			}
		}
	}

	var ids []string
	for id := range whisperIDSet {
		ids = append(ids, id)
	}
	var whisperUsers []*model.UserModel
	if len(ids) > 0 {
		model.GetDB().Where("id IN ?", ids).Find(&whisperUsers)
	}
	id2User := make(map[string]*model.UserModel, len(whisperUsers))
	for _, u := range whisperUsers {
		id2User[u.ID] = u
	}

	channelBuckets := map[string]map[string]*model.UserModel{}
	for _, item := range messages {
		if user, ok := id2User[item.WhisperTo]; ok {
			item.WhisperTarget = user
			ch := item.ChannelID
			if ch != "" {
				if channelBuckets[ch] == nil {
					channelBuckets[ch] = map[string]*model.UserModel{}
				}
				channelBuckets[ch][user.ID] = user
			}
		}
		if ids, ok := recipientMap[item.ID]; ok && len(ids) > 0 {
			targets := make([]*model.UserModel, 0, len(ids))
			for _, id := range ids {
				if user, ok := id2User[id]; ok && user != nil {
					targets = append(targets, user)
					ch := item.ChannelID
					if ch != "" {
						if channelBuckets[ch] == nil {
							channelBuckets[ch] = map[string]*model.UserModel{}
						}
						channelBuckets[ch][user.ID] = user
					}
				}
			}
			item.WhisperTargets = targets
		} else if item.IsWhisper && item.WhisperTarget != nil {
			item.WhisperTargets = []*model.UserModel{item.WhisperTarget}
		}

		if item.Quote != nil {
			if user, ok := id2User[item.Quote.WhisperTo]; ok {
				item.Quote.WhisperTarget = user
				ch := item.Quote.ChannelID
				if ch == "" {
					ch = item.ChannelID
				}
				if ch != "" {
					if channelBuckets[ch] == nil {
						channelBuckets[ch] = map[string]*model.UserModel{}
					}
					channelBuckets[ch][user.ID] = user
				}
			}
			if ids, ok := recipientMap[item.Quote.ID]; ok && len(ids) > 0 {
				targets := make([]*model.UserModel, 0, len(ids))
				for _, id := range ids {
					if user, ok := id2User[id]; ok && user != nil {
						targets = append(targets, user)
						ch := item.Quote.ChannelID
						if ch == "" {
							ch = item.ChannelID
						}
						if ch != "" {
							if channelBuckets[ch] == nil {
								channelBuckets[ch] = map[string]*model.UserModel{}
							}
							channelBuckets[ch][user.ID] = user
						}
					}
				}
				item.Quote.WhisperTargets = targets
			} else if item.Quote.IsWhisper && item.Quote.WhisperTarget != nil {
				item.Quote.WhisperTargets = []*model.UserModel{item.Quote.WhisperTarget}
			}
		}
	}

	for channelID, users := range channelBuckets {
		applyChannelNicknamesForUsers(channelID, users)
	}
	for _, item := range messages {
		item.EnsureWhisperMeta()
		if item.Quote != nil {
			item.Quote.EnsureWhisperMeta()
		}
	}
}

func setUserNickFromMember(user *model.UserModel, member *model.MemberModel) {
	if user == nil || member == nil {
		return
	}
	nick := strings.TrimSpace(member.Nickname)
	if nick == "" {
		return
	}
	user.Nickname = nick
}

func loadWhisperTargetForChannel(channelID, userID string) *model.UserModel {
	if strings.TrimSpace(channelID) == "" || strings.TrimSpace(userID) == "" {
		return nil
	}
	user := model.UserGet(userID)
	if user == nil {
		return nil
	}
	if len(channelID) >= 30 {
		return user
	}
	member, _ := model.MemberGetByUserIDAndChannelIDBase(userID, channelID, "", false)
	setUserNickFromMember(user, member)
	return user
}

func applyChannelNicknamesForUsers(channelID string, userMap map[string]*model.UserModel) {
	if len(userMap) == 0 || strings.TrimSpace(channelID) == "" {
		return
	}
	if len(channelID) >= 30 {
		return
	}
	var userIDs []string
	for id := range userMap {
		if strings.TrimSpace(id) != "" {
			userIDs = append(userIDs, id)
		}
	}
	if len(userIDs) == 0 {
		return
	}
	var members []*model.MemberModel
	model.GetDB().Where("channel_id = ? AND user_id IN ?", channelID, userIDs).Find(&members)
	for _, member := range members {
		if member == nil || strings.TrimSpace(member.UserID) == "" {
			continue
		}
		if user, ok := userMap[member.UserID]; ok {
			setUserNickFromMember(user, member)
		}
	}
}

func loadWhisperTargetsForMessage(channelID, messageID string, fallback *model.UserModel) []*model.UserModel {
	if messageID == "" {
		if fallback != nil {
			return []*model.UserModel{fallback}
		}
		return nil
	}
	ids := model.GetWhisperRecipientIDs(messageID)
	if len(ids) == 0 {
		if fallback != nil {
			return []*model.UserModel{fallback}
		}
		return nil
	}
	var users []*model.UserModel
	model.GetDB().Where("id IN ?", ids).Find(&users)
	id2User := make(map[string]*model.UserModel, len(users))
	for _, user := range users {
		id2User[user.ID] = user
	}
	if fallback != nil && fallback.ID != "" {
		id2User[fallback.ID] = fallback
	}
	if len(channelID) < 30 {
		applyChannelNicknamesForUsers(channelID, id2User)
	}
	targets := make([]*model.UserModel, 0, len(ids))
	for _, id := range ids {
		if user, ok := id2User[id]; ok && user != nil {
			targets = append(targets, user)
		}
	}
	return targets
}

func buildProtocolMessage(msg *model.MessageModel, channelData *protocol.Channel) *protocol.Message {
	messageData := msg.ToProtocolType2(channelData)
	messageData.Content = msg.Content
	if msg.User != nil {
		messageData.User = msg.User.ToProtocolType()
	} else {
		if user := model.UserGet(msg.UserID); user != nil {
			messageData.User = user.ToProtocolType()
		}
	}
	if msg.Member != nil {
		messageData.Member = msg.Member.ToProtocolType()
	}
	if msg.WhisperTarget != nil {
		messageData.WhisperTo = msg.WhisperTarget.ToProtocolType()
	}
	if msg.Quote != nil {
		quoteData := msg.Quote.ToProtocolType2(channelData)
		quoteData.Content = msg.Quote.Content
		if msg.Quote.User != nil {
			quoteData.User = msg.Quote.User.ToProtocolType()
		}
		if msg.Quote.Member != nil {
			quoteData.Member = msg.Quote.Member.ToProtocolType()
		}
		if msg.Quote.WhisperTarget != nil {
			quoteData.WhisperTo = msg.Quote.WhisperTarget.ToProtocolType()
		}
		messageData.Quote = quoteData
	}
	return messageData
}

func messageArchiveMutate(ctx *ChatContext, channel *model.ChannelModel, ids []string, reason string, archived bool) ([]*model.MessageModel, error) {
	if channel == nil || channel.ID == "" {
		return nil, fmt.Errorf("频道不存在")
	}
	if len(ids) == 0 {
		return []*model.MessageModel{}, nil
	}

	db := model.GetDB()
	trimmedReason := strings.TrimSpace(reason)
	updates := map[string]any{
		"is_archived": archived,
	}
	var archivedAt time.Time
	if archived {
		archivedAt = time.Now()
		updates["archived_at"] = archivedAt
		updates["archived_by"] = ctx.User.ID
		updates["archive_reason"] = trimmedReason
	} else {
		updates["archived_at"] = gorm.Expr("NULL")
		updates["archived_by"] = ""
		updates["archive_reason"] = ""
	}

	result := db.Model(&model.MessageModel{}).
		Where("channel_id = ? AND id IN ?", channel.ID, ids).
		Updates(updates)
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		return nil, fmt.Errorf("未找到可归档的消息")
	}

	var messages []*model.MessageModel
	if err := db.Preload("User", func(db *gorm.DB) *gorm.DB {
		return db.Select("id, username, nickname, avatar, is_bot")
	}).Preload("Member", func(db *gorm.DB) *gorm.DB {
		return db.Select("id, nickname, channel_id, user_id")
	}).Where("channel_id = ? AND id IN ?", channel.ID, ids).Find(&messages).Error; err != nil {
		return nil, err
	}

	for _, msg := range messages {
		msg.IsArchived = archived
		if archived {
			msg.ArchivedBy = ctx.User.ID
			msg.ArchiveReason = trimmedReason
			if archivedAt.IsZero() {
				msg.ArchivedAt = nil
			} else {
				copyTime := archivedAt
				msg.ArchivedAt = &copyTime
			}
		} else {
			msg.ArchivedBy = ""
			msg.ArchiveReason = ""
			msg.ArchivedAt = nil
		}
	}

	hydrateMessagesForBroadcast(messages)

	payload := map[string]any{
		"reason":    trimmedReason,
		"archived":  archived,
		"operator":  ctx.User.ID,
		"timestamp": time.Now().UnixMilli(),
	}
	payloadBytes, _ := json.Marshal(payload)
	var logs []*model.MessageArchiveLogModel
	action := "archive"
	if !archived {
		action = "unarchive"
	}
	for _, id := range ids {
		logs = append(logs, &model.MessageArchiveLogModel{
			MessageID:   id,
			ChannelID:   channel.ID,
			OperatorID:  ctx.User.ID,
			Action:      action,
			PayloadJSON: string(payloadBytes),
		})
	}
	_ = model.MessageArchiveLogBatchCreate(logs)

	return messages, nil
}

func collectMessageIDs(messageIDs []string) []string {
	var ids []string
	for _, id := range messageIDs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			ids = append(ids, trimmed)
		}
	}
	return ids
}

// isDeletedDiscussionChannel：讨论区删除后内部频道仅作墓碑，消息不再允许任何读写。
func isDeletedDiscussionChannel(channel *model.ChannelModel) bool {
	return channel != nil && channel.DiscussionParentID != "" && service.IsChannelDeletedForAccess(channel)
}

// 旧客户端可能没有操作 ID；作者身份和操作重放均不能替代当前访问权。
func checkDiscussionMessageAccess(userID, channelID string) (bool, error) {
	var ch model.ChannelModel
	if err := model.GetDB().Select("id", "discussion_parent_id", "status").Where("id = ?", strings.TrimSpace(channelID)).Limit(1).Find(&ch).Error; err != nil {
		return false, err
	}
	if isDeletedDiscussionChannel(&ch) {
		return true, service.ErrChannelDiscussionNotFound
	}
	if ch.DiscussionParentID != "" && !service.ChannelDiscussionCanRead(userID, ch.ID) {
		return true, service.ErrChannelDiscussionForbidden
	}
	return ch.DiscussionParentID != "", nil
}

func loadArchiveContext(channelID string, messageIDs []string) (*model.ChannelModel, []*model.MessageModel, error) {
	channel, err := model.ChannelGet(channelID)
	if err != nil {
		return nil, nil, err
	}
	if channel.ID == "" || isDeletedDiscussionChannel(channel) {
		return nil, nil, fmt.Errorf("频道不存在")
	}

	if len(messageIDs) == 0 {
		return channel, []*model.MessageModel{}, nil
	}

	db := model.GetDB()
	var messages []*model.MessageModel
	err = db.Preload("User", func(db *gorm.DB) *gorm.DB {
		return db.Select("id, username, nickname, avatar, is_bot")
	}).Preload("Member", func(db *gorm.DB) *gorm.DB {
		return db.Select("id, nickname, channel_id, user_id")
	}).Where("channel_id = ? AND id IN ? AND is_deleted = ?", channelID, messageIDs, false).Find(&messages).Error
	if err != nil {
		return nil, nil, err
	}

	return channel, messages, nil
}

func isChannelAdminUser(channel *model.ChannelModel, channelID, userID string) bool {
	if userID == "" {
		return false
	}
	if channel != nil && channel.UserID == userID {
		return true
	}
	return pm.CanWithChannelRole(userID, channelID,
		pm.PermFuncChannelManageInfo,
		pm.PermFuncChannelManageRole,
		pm.PermFuncChannelManageRoleRoot,
		pm.PermFuncChannelMessageArchive,
		pm.PermFuncChannelMessageDelete,
		pm.PermFuncChannelRoleLinkRoot,
		pm.PermFuncChannelRoleUnlinkRoot,
	)
}

const channelMemberRoleRankNone = 0
const channelMemberRoleRankSpectator = 1
const channelMemberRoleRankMember = 2
const channelMemberRoleRankAdmin = 3
const channelMemberRoleRankOwner = 4

func getChannelMemberRoleRank(channel *model.ChannelModel, channelID, userID string) int {
	return service.ChannelMemberRoleRank(channel, channelID, userID)
}

func isChannelMemberOrAbove(channel *model.ChannelModel, channelID, userID string) bool {
	return getChannelMemberRoleRank(channel, channelID, userID) >= channelMemberRoleRankMember
}

func canModerateTargetByRank(channel *model.ChannelModel, channelID, operatorID, targetUserID string) bool {
	if strings.TrimSpace(operatorID) == "" || strings.TrimSpace(targetUserID) == "" {
		return false
	}
	if operatorID == targetUserID {
		return true
	}
	operatorRank := getChannelMemberRoleRank(channel, channelID, operatorID)
	targetRank := getChannelMemberRoleRank(channel, channelID, targetUserID)
	return operatorRank > targetRank
}

func canCancelPinnedMessage(channel *model.ChannelModel, channelID, operatorID, pinnedBy string) bool {
	if strings.TrimSpace(operatorID) == "" {
		return false
	}
	if pinnedBy == "" || pinnedBy == operatorID {
		return true
	}
	operatorRank := getChannelMemberRoleRank(channel, channelID, operatorID)
	pinnerRank := getChannelMemberRoleRank(channel, channelID, pinnedBy)
	return operatorRank > pinnerRank
}

func pinMessageMutate(ctx *ChatContext, channel *model.ChannelModel, ids []string, pinned bool) ([]*model.MessageModel, error) {
	if channel == nil || channel.ID == "" {
		return nil, fmt.Errorf("频道不存在")
	}
	if len(ids) == 0 {
		return []*model.MessageModel{}, nil
	}

	db := model.GetDB()
	updates := map[string]any{
		"is_pinned": pinned,
	}
	var pinnedAt time.Time
	if pinned {
		pinnedAt = time.Now()
		updates["pinned_at"] = pinnedAt
		updates["pinned_by"] = ctx.User.ID
	} else {
		updates["pinned_at"] = gorm.Expr("NULL")
		updates["pinned_by"] = ""
	}

	result := db.Model(&model.MessageModel{}).
		Where("channel_id = ? AND id IN ? AND is_deleted = ?", channel.ID, ids, false).
		Updates(updates)
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected == 0 {
		if pinned {
			return nil, fmt.Errorf("未找到可置顶的消息")
		}
		return nil, fmt.Errorf("未找到可取消置顶的消息")
	}

	var messages []*model.MessageModel
	if err := db.Preload("User", func(db *gorm.DB) *gorm.DB {
		return db.Select("id, username, nickname, avatar, is_bot")
	}).Preload("Member", func(db *gorm.DB) *gorm.DB {
		return db.Select("id, nickname, channel_id, user_id")
	}).Where("channel_id = ? AND id IN ?", channel.ID, ids).Find(&messages).Error; err != nil {
		return nil, err
	}

	for _, msg := range messages {
		msg.IsPinned = pinned
		if pinned {
			msg.PinnedBy = ctx.User.ID
			if pinnedAt.IsZero() {
				msg.PinnedAt = nil
			} else {
				copyTime := pinnedAt
				msg.PinnedAt = &copyTime
			}
		} else {
			msg.PinnedBy = ""
			msg.PinnedAt = nil
		}
	}

	hydrateMessagesForBroadcast(messages)
	return messages, nil
}

func apiMessagePin(ctx *ChatContext, data *struct {
	ChannelID  string   `json:"channel_id"`
	MessageIDs []string `json:"message_ids"`
}) (any, error) {
	if strings.TrimSpace(data.ChannelID) == "" {
		return nil, fmt.Errorf("channel_id 不能为空")
	}
	ids := collectMessageIDs(data.MessageIDs)
	if len(ids) == 0 {
		return nil, fmt.Errorf("message_ids 不能为空")
	}
	channel, messages, err := loadArchiveContext(data.ChannelID, ids)
	if err != nil {
		return nil, err
	}
	if len(messages) == 0 {
		return nil, fmt.Errorf("未找到可置顶的消息或无权限执行该操作")
	}
	if !isChannelMemberOrAbove(channel, data.ChannelID, ctx.User.ID) {
		return nil, fmt.Errorf("仅频道成员可置顶消息")
	}

	updatedMessages, err := pinMessageMutate(ctx, channel, ids, true)
	if err != nil {
		return nil, err
	}

	channelData := channel.ToProtocolType()
	operator := ctx.User.ToProtocolType()
	for _, msg := range updatedMessages {
		messageData := buildProtocolMessage(msg, channelData)
		ev := &protocol.Event{
			Type:    protocol.EventMessagePinned,
			Message: messageData,
			Channel: channelData,
			User:    operator,
		}
		if msg.IsWhisper {
			recipients := []string{ctx.User.ID}
			if msg.WhisperTo != "" {
				recipients = append(recipients, msg.WhisperTo)
			}
			recipientIDs := model.GetWhisperRecipientIDs(msg.ID)
			if len(recipientIDs) > 0 {
				recipients = append(recipients, recipientIDs...)
			}
			recipients = lo.Uniq(recipients)
			ctx.BroadcastEventInChannelToUsers(data.ChannelID, recipients, ev)
		} else {
			ctx.BroadcastEventInChannel(data.ChannelID, ev)
			ctx.BroadcastEventInChannelForBot(data.ChannelID, ev)
		}
	}

	return &struct {
		MessageIDs []string `json:"message_ids"`
		Pinned     bool     `json:"pinned"`
	}{MessageIDs: lo.Uniq(ids), Pinned: true}, nil
}

func apiMessageUnpin(ctx *ChatContext, data *struct {
	ChannelID  string   `json:"channel_id"`
	MessageIDs []string `json:"message_ids"`
}) (any, error) {
	if strings.TrimSpace(data.ChannelID) == "" {
		return nil, fmt.Errorf("channel_id 不能为空")
	}
	ids := collectMessageIDs(data.MessageIDs)
	if len(ids) == 0 {
		return nil, fmt.Errorf("message_ids 不能为空")
	}
	channel, messages, err := loadArchiveContext(data.ChannelID, ids)
	if err != nil {
		return nil, err
	}
	if len(messages) == 0 {
		return nil, fmt.Errorf("未找到可取消置顶的消息或无权限执行该操作")
	}
	if !isChannelMemberOrAbove(channel, data.ChannelID, ctx.User.ID) {
		return nil, fmt.Errorf("仅频道成员可取消置顶")
	}
	for _, msg := range messages {
		if !canCancelPinnedMessage(channel, data.ChannelID, ctx.User.ID, msg.PinnedBy) {
			return nil, fmt.Errorf("无权限取消该置顶消息")
		}
	}

	updatedMessages, err := pinMessageMutate(ctx, channel, ids, false)
	if err != nil {
		return nil, err
	}

	channelData := channel.ToProtocolType()
	operator := ctx.User.ToProtocolType()
	for _, msg := range updatedMessages {
		messageData := buildProtocolMessage(msg, channelData)
		ev := &protocol.Event{
			Type:    protocol.EventMessageUnpinned,
			Message: messageData,
			Channel: channelData,
			User:    operator,
		}
		if msg.IsWhisper {
			recipients := []string{ctx.User.ID}
			if msg.WhisperTo != "" {
				recipients = append(recipients, msg.WhisperTo)
			}
			recipientIDs := model.GetWhisperRecipientIDs(msg.ID)
			if len(recipientIDs) > 0 {
				recipients = append(recipients, recipientIDs...)
			}
			recipients = lo.Uniq(recipients)
			ctx.BroadcastEventInChannelToUsers(data.ChannelID, recipients, ev)
		} else {
			ctx.BroadcastEventInChannel(data.ChannelID, ev)
			ctx.BroadcastEventInChannelForBot(data.ChannelID, ev)
		}
	}

	return &struct {
		MessageIDs []string `json:"message_ids"`
		Pinned     bool     `json:"pinned"`
	}{MessageIDs: lo.Uniq(ids), Pinned: false}, nil
}

func apiMessagePinList(ctx *ChatContext, data *struct {
	ChannelID string `json:"channel_id"`
	Limit     int    `json:"limit"`
}) (any, error) {
	channelID := strings.TrimSpace(data.ChannelID)
	if channelID == "" {
		return nil, fmt.Errorf("channel_id 不能为空")
	}
	if len(channelID) < 30 {
		if !pm.CanWithChannelRole(ctx.User.ID, channelID, pm.PermFuncChannelRead, pm.PermFuncChannelReadAll) {
			return nil, fmt.Errorf("无权限查看频道消息")
		}
	} else {
		fr, _ := model.FriendRelationGetByID(channelID)
		if fr.ID == "" {
			return nil, fmt.Errorf("频道不存在")
		}
	}

	limit := data.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}

	db := model.GetDB()
	var items []*model.MessageModel
	q := db.Where("channel_id = ? AND is_deleted = ? AND is_pinned = ?", channelID, false, true)
	q = applyWhisperVisibilityFilter(q, ctx.User.ID, channelID)
	err := q.Order("pinned_at desc").
		Order("display_order asc").
		Order("created_at asc").
		Preload("User", func(db *gorm.DB) *gorm.DB {
			return db.Select("id, username, nickname, avatar, is_bot")
		}).
		Preload("Member", func(db *gorm.DB) *gorm.DB {
			return db.Select("id, nickname, channel_id")
		}).
		Limit(limit).
		Find(&items).Error
	if err != nil {
		return nil, err
	}

	hydrateMessagesForBroadcast(items)

	return &struct {
		Data []*model.MessageModel `json:"data"`
	}{
		Data: items,
	}, nil
}

type messageArchivePayload struct {
	ChannelID  string   `json:"channel_id"`
	MessageIDs []string `json:"message_ids"`
	Reason     string   `json:"reason"`
}

func apiMessageArchive(ctx *ChatContext, data *messageArchivePayload) (any, error) {
	if strings.TrimSpace(data.ChannelID) == "" {
		return nil, fmt.Errorf("channel_id 不能为空")
	}
	ids := collectMessageIDs(data.MessageIDs)
	if len(ids) == 0 {
		return nil, fmt.Errorf("message_ids 不能为空")
	}
	channel, messages, err := loadArchiveContext(data.ChannelID, ids)
	if err != nil {
		return nil, err
	}
	if len(messages) == 0 {
		return nil, fmt.Errorf("未找到可归档的消息或无权限执行该操作")
	}

	hasArchivePerm := pm.CanWithChannelRole(ctx.User.ID, data.ChannelID, pm.PermFuncChannelMessageArchive, pm.PermFuncChannelManageInfo)
	operatorID := ctx.User.ID
	if !hasArchivePerm {
		for _, msg := range messages {
			if msg.UserID != operatorID {
				return nil, fmt.Errorf("无权限归档目标消息")
			}
		}
	} else {
		operatorRank := getChannelMemberRoleRank(channel, data.ChannelID, operatorID)
		for _, msg := range messages {
			if msg.UserID == operatorID {
				continue
			}
			if operatorRank < channelMemberRoleRankAdmin {
				return nil, fmt.Errorf("无权限归档目标消息")
			}
			if !canModerateTargetByRank(channel, data.ChannelID, operatorID, msg.UserID) {
				return nil, fmt.Errorf("无法归档同样具有管理员权限的成员消息")
			}
		}
	}

	updatedMessages, err := messageArchiveMutate(ctx, channel, ids, data.Reason, true)
	if err != nil {
		return nil, err
	}

	channelData := channel.ToProtocolType()
	operator := ctx.User.ToProtocolType()

	for _, msg := range updatedMessages {
		messageData := buildProtocolMessage(msg, channelData)
		ev := &protocol.Event{
			Type:    protocol.EventMessageArchived,
			Message: messageData,
			Channel: channelData,
			User:    operator,
		}
		if msg.IsWhisper {
			recipients := []string{ctx.User.ID}
			if msg.WhisperTo != "" {
				recipients = append(recipients, msg.WhisperTo)
			}
			recipientIDs := model.GetWhisperRecipientIDs(msg.ID)
			if len(recipientIDs) > 0 {
				recipients = append(recipients, recipientIDs...)
			}
			recipients = lo.Uniq(recipients)
			ctx.BroadcastEventInChannelToUsers(data.ChannelID, recipients, ev)
		} else {
			ctx.BroadcastEventInChannel(data.ChannelID, ev)
			ctx.BroadcastEventInChannelForBot(data.ChannelID, ev)
		}
	}

	return &struct {
		MessageIDs []string `json:"message_ids"`
		Archived   bool     `json:"archived"`
	}{MessageIDs: lo.Uniq(ids), Archived: true}, nil
}

type messageArchiveBeforePayload struct {
	ChannelID string `json:"channel_id"`
	MessageID string `json:"message_id"`
}

func apiMessageArchiveBefore(ctx *ChatContext, data *messageArchiveBeforePayload) (any, error) {
	channelID := strings.TrimSpace(data.ChannelID)
	messageID := strings.TrimSpace(data.MessageID)
	if channelID == "" || messageID == "" {
		return nil, fmt.Errorf("channel_id 和 message_id 不能为空")
	}

	channel, targets, err := loadArchiveContext(channelID, []string{messageID})
	if err != nil {
		return nil, err
	}
	if len(targets) == 0 {
		return nil, fmt.Errorf("目标消息不存在或已删除")
	}
	target := targets[0]

	operatorID := ctx.User.ID
	hasArchivePerm := pm.CanWithChannelRole(operatorID, channelID,
		pm.PermFuncChannelMessageArchive,
		pm.PermFuncChannelManageInfo,
	)
	operatorRank := getChannelMemberRoleRank(channel, channelID, operatorID)
	if !hasArchivePerm || operatorRank < channelMemberRoleRankAdmin {
		return nil, fmt.Errorf("无权限批量归档更早消息")
	}

	var ids []string
	err = model.GetDB().
		Model(&model.MessageModel{}).
		Where("channel_id = ? AND is_deleted = ? AND is_archived = ?", channelID, false, false).
		Where(
			"(display_order < ?) OR (display_order = ? AND created_at < ?) OR (display_order = ? AND created_at = ? AND id < ?)",
			target.DisplayOrder,
			target.DisplayOrder,
			target.CreatedAt,
			target.DisplayOrder,
			target.CreatedAt,
			target.ID,
		).
		Pluck("id", &ids).Error
	if err != nil {
		return nil, err
	}
	if len(ids) > 0 {
		_, err = apiMessageArchive(ctx, &messageArchivePayload{
			ChannelID:  channelID,
			MessageIDs: ids,
			Reason:     "归档目标消息之前的所有消息",
		})
		if err != nil {
			return nil, err
		}
	}

	return &struct {
		ArchivedCount int `json:"archived_count"`
	}{ArchivedCount: len(ids)}, nil
}

func apiMessageUnarchive(ctx *ChatContext, data *struct {
	ChannelID  string   `json:"channel_id"`
	MessageIDs []string `json:"message_ids"`
}) (any, error) {
	if strings.TrimSpace(data.ChannelID) == "" {
		return nil, fmt.Errorf("channel_id 不能为空")
	}
	ids := collectMessageIDs(data.MessageIDs)
	if len(ids) == 0 {
		return nil, fmt.Errorf("message_ids 不能为空")
	}
	channel, messages, err := loadArchiveContext(data.ChannelID, ids)
	if err != nil {
		return nil, err
	}
	if len(messages) == 0 {
		return nil, fmt.Errorf("未找到可取消归档的消息或无权限执行该操作")
	}

	hasArchivePerm := pm.CanWithChannelRole(ctx.User.ID, data.ChannelID, pm.PermFuncChannelMessageArchive, pm.PermFuncChannelManageInfo)
	operatorID := ctx.User.ID
	if !hasArchivePerm {
		for _, msg := range messages {
			if msg.UserID != operatorID {
				return nil, fmt.Errorf("无权限取消归档目标消息")
			}
		}
	} else {
		operatorRank := getChannelMemberRoleRank(channel, data.ChannelID, operatorID)
		for _, msg := range messages {
			if msg.UserID == operatorID {
				continue
			}
			if operatorRank < channelMemberRoleRankAdmin {
				return nil, fmt.Errorf("无权限取消归档目标消息")
			}
			if !canModerateTargetByRank(channel, data.ChannelID, operatorID, msg.UserID) {
				return nil, fmt.Errorf("无法操作同样具有管理员权限的成员消息")
			}
		}
	}

	updatedMessages, err := messageArchiveMutate(ctx, channel, ids, "", false)
	if err != nil {
		return nil, err
	}

	channelData := channel.ToProtocolType()
	operator := ctx.User.ToProtocolType()

	for _, msg := range updatedMessages {
		messageData := buildProtocolMessage(msg, channelData)
		ev := &protocol.Event{
			Type:    protocol.EventMessageUnarchived,
			Message: messageData,
			Channel: channelData,
			User:    operator,
		}
		if msg.IsWhisper {
			recipients := []string{ctx.User.ID}
			if msg.WhisperTo != "" {
				recipients = append(recipients, msg.WhisperTo)
			}
			recipientIDs := model.GetWhisperRecipientIDs(msg.ID)
			if len(recipientIDs) > 0 {
				recipients = append(recipients, recipientIDs...)
			}
			recipients = lo.Uniq(recipients)
			ctx.BroadcastEventInChannelToUsers(data.ChannelID, recipients, ev)
		} else {
			ctx.BroadcastEventInChannel(data.ChannelID, ev)
			ctx.BroadcastEventInChannelForBot(data.ChannelID, ev)
		}
	}

	return &struct {
		MessageIDs []string `json:"message_ids"`
		Archived   bool     `json:"archived"`
	}{MessageIDs: lo.Uniq(ids), Archived: false}, nil
}

// apiMessageCreateRequest is the message.create request body.
type apiMessageCreateRequest struct {
	TTSAuto           bool                      `json:"tts_auto"`
	TTSOverride       *service.TTSQuickOverride `json:"tts_override,omitempty"`
	ChannelID         string                    `json:"channel_id"`
	QuoteID           string                    `json:"quote_id"`
	Content           string                    `json:"content"`
	WhisperTo         string                    `json:"whisper_to"`
	WhisperToIds      []string                  `json:"whisper_to_ids"`
	ClientID          string                    `json:"client_id"`
	IdentityID        string                    `json:"identity_id"`
	IdentityVariantID string                    `json:"identity_variant_id"`
	ICMode            string                    `json:"ic_mode"`
	BeforeID          string                    `json:"before_id"`
	AfterID           string                    `json:"after_id"`
	DisplayOrder      *float64                  `json:"display_order"`
	TypingDurationMs  *int64                    `json:"typing_duration_ms"`
}

// 引用不得跨频道。悄悄话只允许在原受众范围内再次引用。
func loadMessageQuote(db *gorm.DB, channelID, quoteID, userID string, recipients []string) (*model.MessageModel, error) {
	var quote model.MessageModel
	err := db.Preload("User", func(db *gorm.DB) *gorm.DB {
		return db.Select("id, nickname, username, avatar, is_bot")
	}).Preload("Member", func(db *gorm.DB) *gorm.DB {
		return db.Select("id, nickname, channel_id, user_id")
	}).Where("id = ? AND channel_id = ? AND is_deleted = ? AND (is_revoked = ? OR is_revoked IS NULL)",
		quoteID, channelID, false, false).Limit(1).Find(&quote).Error
	if err != nil || quote.ID == "" {
		return nil, err
	}
	if quote.IsWhisper {
		if len(recipients) == 0 {
			return nil, nil
		}
		allowed := append(model.GetWhisperRecipientIDs(quote.ID), quote.UserID, quote.WhisperTo)
		for _, id := range append([]string{userID}, recipients...) {
			if id == "" || !lo.Contains(allowed, id) {
				return nil, nil
			}
		}
		quote.WhisperTarget = loadWhisperTargetForChannel(channelID, quote.WhisperTo)
		quote.WhisperTargets = loadWhisperTargetsForMessage(channelID, quote.ID, quote.WhisperTarget)
	}
	return &quote, nil
}

func apiMessageCreate(ctx *ChatContext, data *apiMessageCreateRequest) (any, error) {
	trace := perfprofiler.BeginMessageCreateTrace()
	defer trace.Finish()
	prepareStarted := trace.StageStart()
	echo := ctx.Echo
	db := model.GetDB()
	channelId := data.ChannelID
	botMsgContext := resolveBotMessageContext(ctx, channelId)
	if ack, captured := tryCaptureBotInteractionMessageCreate(ctx, channelId, data.QuoteID, data.Content, botMsgContext); captured {
		return ack, nil
	}
	trimmedClientID := strings.TrimSpace(data.ClientID)
	if err := authorizeChannelExtensionMessage(ctx, channelId, trimmedClientID); err != nil {
		return nil, err
	}

	var privateOtherUser string
	botContextICMode := ""
	if botMsgContext != nil {
		botContextICMode = strings.TrimSpace(strings.ToLower(botMsgContext.ICMode))
	}

	requestedICMode := strings.TrimSpace(strings.ToLower(data.ICMode))
	if isExternalBotIncomingUser(ctx.User) {
		requestedICMode = resolveExternalBotIncomingICMode(requestedICMode, data.Content)
	}
	icMode := requestedICMode
	if icMode == "" && botContextICMode != "" {
		icMode = botContextICMode
	}
	if icMode == "" {
		icMode = "ic"
	}
	if icMode != "ic" && icMode != "ooc" {
		return nil, fmt.Errorf("unsupported ic_mode: %s", icMode)
	}

	// 权限检查
	if len(channelId) < 30 { // 注意，这不是一个好的区分方式
		// 群内
		if !pm.CanWithChannelRole(ctx.User.ID, channelId, pm.PermFuncChannelTextSend, pm.PermFuncChannelTextSendAll) {
			return nil, nil
		}
	} else {
		// 好友/陌生人
		fr, _ := model.FriendRelationGetByID(channelId)
		if fr.ID == "" {
			return nil, nil
		}

		privateOtherUser = fr.UserID1
		if fr.UserID1 == ctx.User.ID {
			privateOtherUser = fr.UserID2
		}
	}

	// 讨论区的归档、锁定与父频道状态在写入前统一校验，失败时明确返回原因（包括机器人回复）；
	// 实际写入时由同一 guard 在事务内再次确认。
	discussionGuard, err := service.NewChannelDiscussionSendGuard(ctx.User.ID, channelId, ctx.User.IsBot)
	if err != nil {
		return nil, err
	}
	isDiscussionChannel := discussionGuard != nil

	identity, err := service.ChannelIdentityValidateMessageIdentity(ctx.User.ID, data.ChannelID, data.IdentityID)
	if err != nil {
		return nil, err
	}
	// 如果未选择身份，使用隐形默认身份（群内频道才需要）
	if identity == nil && len(channelId) < 30 {
		identity, _ = service.EnsureHiddenDefaultIdentity(ctx.User.ID, channelId)
	}
	content := data.Content
	var variant *model.ChannelIdentityVariantModel
	if ctx.User.IsBot && strings.TrimSpace(data.IdentityVariantID) == "" {
		variant, content, err = service.ChannelIdentityVariantMatchMessage(identity, content)
	} else {
		variant, err = service.ChannelIdentityVariantValidateMessageVariant(ctx.User.ID, data.ChannelID, identity, data.IdentityVariantID)
	}
	if err != nil {
		return nil, err
	}
	appearance := service.ResolveChannelIdentityAppearance(identity, variant)
	messageContextICMode := icMode
	if ctx.User.IsBot && requestedICMode == "ooc" && botContextICMode != "" && shouldTreatExternalBotMessageAsOOC(content) {
		messageContextICMode = botContextICMode
	}

	// BOT 消息的 Satori 内容规范化
	if ctx.User.IsBot {
		// 兼容机器人回包中的 CQ/海豹 At 码
		content = service.ConvertCQToSatori(content)
		content = fillBotMentionNames(channelId, content)
		content = protocol.EscapeSatoriText(content)
		if strings.Contains(content, "data:") || strings.Contains(content, "sealchat://asset/") {
			// 将 Base64 图片/文件或 asset 引用转换为附件
			satoriResult, satoriErr := service.NormalizeSatoriContent(content, ctx.User.ID, channelId, service.SatoriAttachmentConfig{
				ImageSizeLimit:       appConfig.ImageSizeLimit * 1024,
				ImageCompress:        appConfig.ImageCompress,
				ImageCompressQuality: appConfig.ImageCompressQuality,
				TempDir:              appConfig.Storage.Local.TempDir,
				MaxImagesPerMessage:  10,
			})
			if satoriErr != nil {
				log.Printf("[BOT] Satori 内容规范化失败: %v", satoriErr)
			} else if satoriResult != nil {
				content = satoriResult.Content
				if len(satoriResult.Errors) > 0 {
					log.Printf("[BOT] Satori 图片处理部分失败 (成功:%d 跳过:%d): %v",
						satoriResult.ProcessedCount, satoriResult.SkippedCount, satoriResult.Errors)
				}
			}
		} else {
			// 纯文本消息：检查是否包含 Satori 标签
			if protocol.ContainsSatoriTags(content) {
				// 包含 Satori 标签，通过 parse -> ToString 确保 XML 转义一致性
				if root := protocol.ElementParse(content); root != nil {
					content = root.ToString()
				}
			}
			// 不包含 Satori 标签的纯文本，保持原样
			// 前端的 @satorijs/element toString() 会进行必要的 HTML 转义
		}
	}

	member, err := model.MemberGetByUserIDAndChannelID(ctx.User.ID, data.ChannelID, ctx.User.Nickname)
	if err != nil {
		return nil, err
	}

	channel, _ := model.ChannelGet(channelId)
	if channel.ID == "" {
		return nil, nil
	}
	channelData := channel.ToProtocolType()
	if !ctx.User.IsBot {
		if defaultDiceExpr, matched := parseConfiguredChannelDefaultDiceSetCommand(content); matched {
			if isDiscussionChannel {
				// 讨论区内设置默认骰只写入讨论区的局部覆盖，不修改父频道。
				if _, err := service.ChannelDiscussionUpdateConfig(ctx.User.ID, channel.ID, service.ChannelDiscussionConfigPatch{
					DefaultDiceExpr: &service.ChannelDiscussionDefaultDicePatch{Value: defaultDiceExpr},
				}); err != nil {
					return nil, err
				}
				if refreshed, refreshErr := model.ChannelGet(channelId); refreshErr == nil && refreshed.ID != "" {
					channel = refreshed
					channelData = channel.ToProtocolType()
				}
				go broadcastChannelDiscussionUpdated(channel.ID, "config")
			} else if _, err := updateChannelDefaultDice(ctx, channel.ID, defaultDiceExpr); err != nil {
				return nil, err
			}
			if !service.IsBotFeatureEffectivelyEnabled(channel) {
				now := time.Now()
				return &protocol.Message{
					ID:        channelDefaultDiceCommandMessageIDPrefix + utils.NewID(),
					Channel:   channelData,
					Content:   defaultDiceExpr,
					User:      ctx.User.ToProtocolType(),
					ClientID:  trimmedClientID,
					Timestamp: now.Unix(),
					CreatedAt: now.UnixMilli(),
					UpdatedAt: now.UnixMilli(),
				}, nil
			}
		}
	}
	effectiveBotFeatureEnabled := service.IsBotFeatureEffectivelyEnabled(channel)
	effectiveBuiltInDiceEnabled := service.IsBuiltInDiceEffectivelyEnabled(channel)
	if effectiveBotFeatureEnabled {
		channelData.BotFeatureEnabled = true
		channelData.BuiltInDiceEnabled = false
	}

	findExistingByClientID := func(clientID string) (*protocol.Message, error) {
		var existing model.MessageModel
		if err := db.Preload("User", func(db *gorm.DB) *gorm.DB {
			return db.Select("id, nickname, username, avatar, is_bot")
		}).Preload("Member", func(db *gorm.DB) *gorm.DB {
			return db.Select("id, nickname, channel_id, user_id")
		}).Where("channel_id = ? AND user_id = ? AND client_id = ?", channelId, ctx.User.ID, clientID).
			Order("created_at desc").Limit(1).Find(&existing).Error; err != nil {
			return nil, err
		}
		if existing.ID == "" {
			return nil, nil
		}
		if existing.WhisperTo != "" {
			existing.WhisperTarget = loadWhisperTargetForChannel(channelId, existing.WhisperTo)
		}
		if existing.IsWhisper {
			existing.WhisperTargets = loadWhisperTargetsForMessage(channelId, existing.ID, existing.WhisperTarget)
		}
		if existing.QuoteID != "" {
			var recipients []string
			if existing.IsWhisper {
				recipients = append(model.GetWhisperRecipientIDs(existing.ID), existing.WhisperTo)
			}
			quote, err := loadMessageQuote(db, channelId, existing.QuoteID, ctx.User.ID, recipients)
			if err != nil {
				return nil, err
			}
			existing.Quote = quote
		}

		messageData := buildProtocolMessage(&existing, channelData)
		if messageData.User == nil {
			messageData.User = ctx.User.ToProtocolType()
		}
		if messageData.Member == nil && member != nil {
			messageData.Member = member.ToProtocolType()
		}
		if messageData.Member != nil {
			messageData.Member.Roles = []string{service.ResolveMemberRoleForProtocol(ctx.User.ID, channelId, channel.WorldID)}
		}
		messageData.ClientID = clientID
		return messageData, nil
	}

	// 幂等重试：同一用户在同一频道重复提交相同 client_id 时直接返回既有消息。
	if trimmedClientID != "" {
		existingMessageData, err := findExistingByClientID(trimmedClientID)
		if err != nil {
			return nil, err
		}
		if existingMessageData != nil {
			log.Printf("[message.create] 幂等命中 channel=%s user=%s client_id=%s message=%s", channelId, ctx.User.ID, trimmedClientID, existingMessageData.ID)
			return existingMessageData, nil
		}
	}
	var renderResult *service.DiceRenderResult
	var isHiddenDice bool
	if effectiveBuiltInDiceEnabled {
		renderResult, err = service.RenderDiceContent(content, channel.DefaultDiceExpr, nil)
		if err != nil {
			return nil, err
		}
		if renderResult != nil {
			content = renderResult.Content
			isHiddenDice = renderResult.IsHidden
		}
	}
	if !isHiddenDice {
		isHiddenDice = service.ContainsHiddenDiceCommand(content)
	}

	hiddenWhisperToSelf := false
	whisperTo := strings.TrimSpace(data.WhisperTo)
	whisperRecipientIDs := resolveWhisperRecipients(whisperTo, data.WhisperToIds, ctx.User.ID)
	if whisperTo == "" && len(whisperRecipientIDs) > 0 {
		whisperTo = whisperRecipientIDs[0]
	}
	if len(whisperRecipientIDs) == 0 && ctx.User.IsBot && data.QuoteID != "" {
		if quoteRecipients := resolveWhisperRecipientsFromQuote(channelId, data.QuoteID, ctx.User.ID); len(quoteRecipients) > 0 {
			whisperRecipientIDs = quoteRecipients
			whisperTo = quoteRecipients[0]
		}
	}
	if len(whisperRecipientIDs) == 0 && botMsgContext != nil && botMsgContext.IsWhisper && !botMsgContext.IsHiddenDice {
		if cachedRecipients := resolveBotWhisperRecipients(ctx, channelId, ctx.User.ID); len(cachedRecipients) > 0 {
			whisperRecipientIDs = cachedRecipients
			whisperTo = cachedRecipients[0]
		} else if botMsgContext.WhisperToUserID != "" {
			whisperRecipientIDs = resolveWhisperRecipients(botMsgContext.WhisperToUserID, nil, ctx.User.ID)
			if len(whisperRecipientIDs) > 0 {
				whisperTo = whisperRecipientIDs[0]
			} else {
				whisperTo = botMsgContext.WhisperToUserID
			}
		}
	}
	if ctx.User.IsBot && effectiveBotFeatureEnabled {
		if pending := resolveBotHiddenDicePending(ctx, channelId); pending != nil && hasBotHiddenDicePendingTargets(pending) {
			if len(whisperRecipientIDs) > 0 || whisperTo != "" {
				if ctx.ConnInfo != nil && ctx.ConnInfo.BotHiddenDicePending != nil {
					ctx.ConnInfo.BotHiddenDicePending.Delete(channelId)
				}
			} else {
				pending.Count++
				if pending.Count >= 2 {
					resolvedPending := resolveWhisperRecipients(pending.TargetUserID, pending.TargetUserIDs, ctx.User.ID)
					if len(resolvedPending) > 0 {
						whisperRecipientIDs = resolvedPending
						preferredTarget := strings.TrimSpace(pending.TargetUserID)
						if preferredTarget != "" {
							whisperTo = preferredTarget
						} else {
							whisperTo = resolvedPending[0]
						}
					} else if pending.TargetUserID != "" {
						whisperTo = pending.TargetUserID
					}
					if ctx.ConnInfo != nil && ctx.ConnInfo.BotHiddenDicePending != nil {
						ctx.ConnInfo.BotHiddenDicePending.Delete(channelId)
					}
				} else if ctx.ConnInfo != nil && ctx.ConnInfo.BotHiddenDicePending != nil {
					ctx.ConnInfo.BotHiddenDicePending.Store(channelId, pending)
				}
			}
		}
	}
	if ctx.User.IsBot && botMsgContext != nil && botMsgContext.IsWhisper {
		senderID := strings.TrimSpace(botMsgContext.SenderUserID)
		if senderID != "" {
			whisperRecipientIDs = resolveWhisperRecipients(whisperTo, append(whisperRecipientIDs, senderID), ctx.User.ID)
			if len(whisperRecipientIDs) > 0 && (whisperTo == "" || whisperTo == ctx.User.ID) {
				whisperTo = senderID
				if whisperTo == "" || whisperTo == ctx.User.ID {
					whisperTo = whisperRecipientIDs[0]
				}
			}
		}
	}
	if isHiddenDice && len(channelId) < 30 && whisperTo == "" && len(whisperRecipientIDs) == 0 && !effectiveBotFeatureEnabled {
		hiddenWhisperToSelf = true
		whisperTo = ctx.User.ID
	}

	if len(whisperRecipientIDs) > 10 {
		return nil, fmt.Errorf("悄悄话收件人数量不能超过10人")
	}
	if isDiscussionChannel {
		for _, id := range append([]string{whisperTo}, whisperRecipientIDs...) {
			if id != "" && id != ctx.User.ID && !service.ChannelDiscussionCanRead(id, channelId) {
				return nil, fmt.Errorf("悄悄话对象无法访问该讨论区")
			}
		}
	}
	if len(whisperRecipientIDs) > 0 && whisperTo == "" {
		whisperTo = whisperRecipientIDs[0]
	}

	var whisperUser *model.UserModel
	var whisperMember *model.MemberModel
	if whisperTo != "" {
		if whisperTo == ctx.User.ID && !hiddenWhisperToSelf {
			return nil, nil
		}
		if len(channelId) < 30 {
			member, _ := model.MemberGetByUserIDAndChannelIDBase(whisperTo, channelId, "", false)
			if member == nil && isDiscussionChannel && service.ChannelDiscussionCanRead(whisperTo, channelId) {
				// 讨论区成员行在首次进入时才创建；可访问讨论区的父频道成员同样可以成为悄悄话对象。
				member, _ = model.MemberGetByUserIDAndChannelIDBase(whisperTo, channelId, "", true)
			}
			if member == nil {
				return nil, nil
			}
			whisperMember = member
		} else {
			if whisperTo != privateOtherUser {
				return nil, nil
			}
		}
		whisperUser = model.UserGet(whisperTo)
		if whisperUser == nil {
			return nil, nil
		}
		setUserNickFromMember(whisperUser, whisperMember)
	}

	var whisperTargets []*model.UserModel
	if len(whisperRecipientIDs) > 0 {
		if len(channelId) >= 30 {
			for _, id := range whisperRecipientIDs {
				if id != privateOtherUser {
					return nil, nil
				}
			}
		}
		whisperTargets = make([]*model.UserModel, 0, len(whisperRecipientIDs))
		for _, id := range whisperRecipientIDs {
			if whisperUser != nil && id == whisperUser.ID {
				whisperTargets = append(whisperTargets, whisperUser)
				continue
			}
			target := loadWhisperTargetForChannel(channelId, id)
			if target == nil {
				return nil, nil
			}
			whisperTargets = append(whisperTargets, target)
		}
	}

	var quote model.MessageModel
	if data.QuoteID != "" {
		var recipients []string
		if whisperUser != nil {
			recipients = append([]string{whisperTo}, whisperRecipientIDs...)
		}
		ref, err := loadMessageQuote(db, channelId, data.QuoteID, ctx.User.ID, recipients)
		if err != nil || ref == nil {
			return nil, err
		}
		quote = *ref
	}

	nowMs := time.Now().UnixMilli()
	displayOrder := float64(nowMs)
	hasExplicitDisplayOrder := data.DisplayOrder != nil && *data.DisplayOrder > 0
	if hasExplicitDisplayOrder {
		displayOrder = *data.DisplayOrder
	}
	messageSortBasis := service.ResolveMessageSortBasisForChannel(channel)
	hasPlacement := strings.TrimSpace(data.BeforeID) != "" || strings.TrimSpace(data.AfterID) != ""
	if !hasExplicitDisplayOrder && hasPlacement {
		reset := false
		resolvedOrder, err := resolveMessageDisplayOrderForPlacement(db, channelId, messageOrderPlacement{
			BeforeID: data.BeforeID,
			AfterID:  data.AfterID,
		}, "", displayOrder, &reset, true)
		if reset {
			broadcastDisplayOrderReset(ctx, channelId)
		}
		if err != nil {
			return nil, err
		}
		displayOrder = resolvedOrder
	}
	hasTypingDuration := data.TypingDurationMs != nil && *data.TypingDurationMs > 0
	useTypingStartOrder := messageSortBasis == utils.MessageSortBasisTypingStart && hasTypingDuration
	if !hasExplicitDisplayOrder && !hasPlacement && useTypingStartOrder {
		durationMs := *data.TypingDurationMs
		maxDurationMs := int64(24 * 60 * 60 * 1000)
		if durationMs > maxDurationMs {
			durationMs = maxDurationMs
		}
		estimatedStart := nowMs - durationMs
		if estimatedStart <= 0 {
			estimatedStart = 1
		}
		displayOrder = float64(estimatedStart)
	}
	if !hasExplicitDisplayOrder && !hasPlacement && !useTypingStartOrder && whisperTo == "" {
		windowMs := int64(0)
		if cfg := utils.GetConfig(); cfg != nil && cfg.TypingOrderWindowMs > 0 {
			windowMs = cfg.TypingOrderWindowMs
		}
		if windowMs > 0 {
			snapshot := buildTypingOrderSnapshot(channelId, ctx.UserId2ConnInfo)
			if order, ok := resolveTypingPreviewDisplayOrder(snapshot, ctx.User.ID, nowMs, windowMs); ok {
				displayOrder = order
			}
		}
	}

	widgetData := service.BuildStateWidgetDataFromContent(content)

	m := model.MessageModel{
		StringPKBaseModel: model.StringPKBaseModel{
			ID: utils.NewID(),
		},
		UserID:           ctx.User.ID,
		ChannelID:        data.ChannelID,
		MemberID:         member.ID,
		QuoteID:          data.QuoteID,
		Content:          content,
		VisibleCharCount: contentstats.CountVisibleTextChars(content),
		WidgetData:       widgetData,
		DisplayOrder:     displayOrder,
		ICMode:           icMode,

		SenderMemberName: member.Nickname,
		IsWhisper:        whisperUser != nil,
		WhisperTo:        whisperTo,
		WhisperTargets:   whisperTargets,
	}
	if trimmedClientID != "" {
		m.ClientID = &trimmedClientID
	}
	if identity != nil {
		m.SenderRoleID = identity.ID
		m.SenderIdentityID = identity.ID
		m.SenderSharedIdentityID = identity.SharedIdentityID
		m.SenderIdentityIsTemporary = identity.IsTemporary
		if appearance != nil {
			m.SenderIdentityVariantID = appearance.VariantID
			m.SenderIdentityName = appearance.DisplayName
			m.SenderIdentityColor = appearance.Color
			m.SenderIdentityAvatarID = appearance.AvatarAttachmentID
			m.SenderIdentityAvatarTextStyle = appearance.AvatarTextStyle
			m.SenderIdentityDecorations = appearance.AvatarDecorations
			m.SenderTheaterPresentation = appearance.TheaterPresentation
			m.SenderChatSkin = appearance.ChatSkin
			m.SenderChatSkinResolved = true
			if appearance.DisplayName != "" {
				m.SenderMemberName = appearance.DisplayName
			}
		}
	}
	if identity == nil && ctx.User.IsBot && ctx.User.NickColor != "" {
		m.SenderIdentityColor = ctx.User.NickColor
	}
	if whisperUser != nil {
		m.WhisperTarget = whisperUser
		m.WhisperSenderUserNick = ctx.User.Nickname
		m.WhisperSenderUserName = ctx.User.Username
		if member != nil {
			m.WhisperSenderMemberID = member.ID
			m.WhisperSenderMemberName = m.SenderMemberName
		}
		m.WhisperTargetUserNick = whisperUser.Nickname
		m.WhisperTargetUserName = whisperUser.Username
		if whisperMember != nil {
			m.WhisperTargetMemberID = whisperMember.ID
			m.WhisperTargetMemberName = whisperMember.Nickname
		}
	}
	ttsErr := service.TTSPrepareMessageIntent(&m, ctx.User, data.TTSAuto && botMsgContext == nil && !strings.HasPrefix(trimmedClientID, "iform_embed:") && (renderResult == nil || len(renderResult.Rolls) == 0), data.TTSOverride)
	if data.TTSOverride != nil && ttsErr != nil && m.TTSStatus != "skipped" {
		return nil, ttsErr
	}
	trace.StageDone(perfprofiler.MessageStagePrepare, prepareStarted)
	persistStarted := trace.StageStart()
	rows, createErr := discussionGuard.Create(db, &m)
	trace.StageDone(perfprofiler.MessageStagePersist, persistStarted)
	if createErr != nil {
		if trimmedClientID != "" && isUniqueConstraintError(createErr) {
			existingMessageData, err := findExistingByClientID(trimmedClientID)
			if err != nil {
				return nil, err
			}
			if existingMessageData != nil {
				log.Printf("[message.create] 唯一键冲突兜底 channel=%s user=%s client_id=%s message=%s", channelId, ctx.User.ID, trimmedClientID, existingMessageData.ID)
				return existingMessageData, nil
			}
		}
		return nil, createErr
	}
	if len(whisperRecipientIDs) > 0 {
		if err := model.CreateWhisperRecipients(m.ID, whisperRecipientIDs); err != nil {
			log.Printf("创建悄悄话收件人记录失败: %v", err)
		}
	}
	if m.TTSIntent != "" {
		service.TTSWake()
	}

	if rows > 0 {
		if renderResult != nil {
			if err := model.MessageDiceRollReplace(m.ID, renderResult.Rolls); err != nil {
				return nil, err
			}
		}
		var diceRolls []*model.MessageDiceRollModel
		if renderResult != nil {
			diceRolls = renderResult.Rolls
		}
		if len(diceRolls) > 0 || ctx.User.IsBot {
			diceActorUserID := resolveDiceVisualActorUserID(ctx.User.ID, ctx.User.IsBot, botMsgContext)
			payload, payloadErr := service.BuildDiceVisualPayload(
				m.ID, channel.WorldID, data.ChannelID, diceActorUserID, content, diceRolls, ctx.User.IsBot, m.CreatedAt,
			)
			if payloadErr != nil {
				log.Printf("构建 3D 骰子事件失败 message=%s err=%v", m.ID, payloadErr)
			} else if payload != nil {
				raw, marshalErr := json.Marshal(payload)
				if marshalErr != nil {
					log.Printf("序列化 3D 骰子事件失败 message=%s err=%v", m.ID, marshalErr)
				} else {
					m.DiceVisualJSON = string(raw)
					if updateErr := db.Model(&m).Update("dice_visual_json", m.DiceVisualJSON).Error; updateErr != nil {
						return nil, updateErr
					}
				}
			}
		}
		if collector := metrics.Get(); collector != nil {
			collector.RecordMessage()
		}
		memberRecentStarted := trace.StageStart()
		member.UpdateRecentSent()
		trace.StageDone(perfprofiler.MessageStageMemberRecent, memberRecentStarted)
		channelRecentStarted := trace.StageStart()
		channel.UpdateRecentSent()
		trace.StageDone(perfprofiler.MessageStageChannelRecent, channelRecentStarted)

		userData := ctx.User.ToProtocolType()

		messageData := m.ToProtocolType2(channelData)
		messageData.Content = content
		messageData.User = userData
		messageData.Member = member.ToProtocolType()
		messageData.Member.Roles = []string{service.ResolveMemberRoleForProtocol(ctx.User.ID, data.ChannelID, channel.WorldID)}
		messageData.ClientID = trimmedClientID
		if quote.ID != "" {
			qData := quote.ToProtocolType2(channelData)
			qData.Content = quote.Content
			if quote.User != nil {
				qData.User = quote.User.ToProtocolType()
			}
			if quote.Member != nil {
				qData.Member = quote.Member.ToProtocolType()
				qData.Member.Roles = []string{service.ResolveMemberRoleForProtocol(quote.Member.UserID, quote.Member.ChannelID, "")}
			}
			if quote.WhisperTarget != nil {
				qData.WhisperTo = quote.WhisperTarget.ToProtocolType()
			}
			messageData.Quote = qData
		} else {
			messageData.Quote = nil
		}
		if whisperUser != nil {
			messageData.WhisperTo = whisperUser.ToProtocolType()
		}

		// 构建消息上下文
		var msgContext *protocol.MessageContext
		if effectiveBotFeatureEnabled || appConfig.BuiltInSealBotEnable {
			msgContext = &protocol.MessageContext{
				ICMode:       messageContextICMode,
				IsWhisper:    whisperUser != nil,
				IsHiddenDice: isHiddenDice,
				SenderUserID: ctx.User.ID,
			}
			if whisperUser != nil {
				msgContext.WhisperToUserID = whisperUser.ID
			}
		}

		// 发出广播事件
		ev := &protocol.Event{
			// 协议规定: 事件中必须含有 channel，message，user
			Type:           protocol.EventMessageCreated,
			Message:        messageData,
			Channel:        channelData,
			User:           userData,
			MessageContext: msgContext,
		}

		if whisperUser != nil {
			recipients := []string{ctx.User.ID}
			if whisperUser.ID != "" {
				recipients = append(recipients, whisperUser.ID)
			}
			if len(whisperRecipientIDs) > 0 {
				recipients = append(recipients, whisperRecipientIDs...)
			}
			recipients = lo.Uniq(recipients)
			channelBroadcastStarted := trace.StageStart()
			ctx.BroadcastEventInChannelToUsers(data.ChannelID, recipients, ev)
			trace.StageDone(perfprofiler.MessageStageChannelBroadcast, channelBroadcastStarted)
			botBroadcastStarted := trace.StageStart()
			ctx.BroadcastEventInChannelForBot(data.ChannelID, ev)
			trace.StageDone(perfprofiler.MessageStageBotBroadcast, botBroadcastStarted)
		} else {
			channelBroadcastStarted := trace.StageStart()
			ctx.BroadcastEventInChannel(data.ChannelID, ev)
			trace.StageDone(perfprofiler.MessageStageChannelBroadcast, channelBroadcastStarted)
			botBroadcastStarted := trace.StageStart()
			ctx.BroadcastEventInChannelForBot(data.ChannelID, ev)
			trace.StageDone(perfprofiler.MessageStageBotBroadcast, botBroadcastStarted)
		}

		webhookStarted := trace.StageStart()
		_ = model.WebhookEventLogAppend(data.ChannelID, "message-created", m.ID, "", "", "", "")
		trace.StageDone(perfprofiler.MessageStageWebhook, webhookStarted)
		notifyAppMessageCreated(m.ID)
		if !isDiscussionChannel {
			go func(channelID string, message model.MessageModel) {
				if err := service.RecordDigestWindowMessage(channelID, &message); err != nil {
					log.Printf("digest-push: 记录消息摘要窗口失败 channel=%s message=%s err=%v", channelID, message.ID, err)
				}
			}(data.ChannelID, m)
		}

		if isHiddenDice && len(channelId) < 30 {
			go sendHiddenDicePrivateCopy(ctx, channelData, messageData)
		}
		if channel.PermType == "private" && ctx.User != nil && ctx.User.IsBot {
			go forwardBotWhisperCopy(ctx, channel, &m, privateOtherUser)
		}

		// 当频道启用了机器人骰点时，不再触发内置小海豹以避免覆盖自定义机器人回复
		if appConfig.BuiltInSealBotEnable && whisperUser == nil && effectiveBuiltInDiceEnabled && !effectiveBotFeatureEnabled {
			botReq := &struct {
				ChannelID string `json:"channel_id"`
				QuoteID   string `json:"quote_id"`
				Content   string `json:"content"`
				WhisperTo string `json:"whisper_to"`
				ClientID  string `json:"client_id"`
				ICMode    string `json:"ic_mode"`
			}{
				ChannelID: data.ChannelID,
				QuoteID:   data.QuoteID,
				Content:   data.Content,
				WhisperTo: whisperTo,
				ClientID:  trimmedClientID,
				ICMode:    icMode,
			}
			builtinSealBotSolve(ctx, botReq, channelData, isHiddenDice)
		}

		if channel.PermType == "private" {
			model.FriendRelationSetVisibleById(channel.ID)
		}

		var noticeTargets []string
		if whisperUser != nil {
			noticeTargets = make([]string, 0, len(whisperRecipientIDs)+1)
			if whisperTo != "" {
				noticeTargets = append(noticeTargets, whisperTo)
			}
			noticeTargets = append(noticeTargets, whisperRecipientIDs...)
			noticeTargets = lo.Uniq(noticeTargets)
			for _, uid := range noticeTargets {
				if uid == "" || uid == ctx.User.ID {
					continue
				}
				_ = model.ChannelReadInit(data.ChannelID, uid)
			}
		} else if channel.PermType == "private" {
			if privateOtherUser != "" {
				noticeTargets = []string{privateOtherUser}
				_ = model.ChannelReadInit(data.ChannelID, privateOtherUser)
			}
		}

		mentionStarted := trace.StageStart()
		mentionTargets := collectMentionTargetIDsFromContent(m.Content)
		hasMention := len(mentionTargets) > 0
		mentionStateReady := !hasMention
		if hasMention {
			if err := ctx.TagCheck(&m, mentionTargets); err != nil {
				log.Printf("持久化消息 mention 状态失败 message=%s err=%v", m.ID, err)
			} else {
				mentionStateReady = true
			}
		}
		noticeSource := worldMessageNoticeSourceFromProtocol(channel.WorldID, channelData, messageData, ctx.User.ID, m.SenderMemberName)
		trace.StageDone(perfprofiler.MessageStageMention, mentionStarted)
		if isDiscussionChannel {
			discussionWhisperRecipients := lo.Uniq(append(append([]string{ctx.User.ID, whisperTo}, whisperRecipientIDs...)))
			go afterChannelDiscussionMessageCreated(ctx, channel.Name, &m, discussionWhisperRecipients, mentionTargets, noticeSource.SpeakerName, buildWorldMessageNoticePreview(noticeSource.Content))
		} else if whisperUser != nil || channel.PermType == "private" {
			if !hasMention || mentionStateReady {
				noticePreview := buildWorldMessageNoticePreview(noticeSource.Content)
				for _, uid := range noticeTargets {
					if uid != "" && uid != ctx.User.ID {
						ctx.BroadcastToUserJSON(uid, buildMessageCreatedNoticePayload(noticeSource, uid, mentionTargets, noticePreview))
					}
				}
			}
		} else {
			worldNoticeStarted := trace.StageStart()
			broadcastWorldMessageCreatedNotice(ctx, noticeSource, mentionTargets, !hasMention || mentionStateReady)
			trace.StageDone(perfprofiler.MessageStageWorldNotice, worldNoticeStarted)
		}

		return messageData, nil
	}

	return &struct {
		ErrStatus int    `json:"errStatus"`
		Echo      string `json:"echo"`
	}{
		ErrStatus: http.StatusInternalServerError,
		Echo:      echo,
	}, nil
}

func apiMessageList(ctx *ChatContext, data *struct {
	ChannelID string `json:"channel_id"`
	Next      string `json:"next"`
	Direction string `json:"direction"`

	// 以下两个字段用于查询某个时间段内的消息，可选
	Type            string   `json:"type"` // 查询类型，不填为默认，若time则用下面两个值
	FromTime        int64    `json:"from_time"`
	ToTime          int64    `json:"to_time"`
	ICOnly          bool     `json:"ic_only"`
	OOCOnly         bool     `json:"ooc_only"`
	WhisperOnly     bool     `json:"whisper_only"`
	IncludeOOC      *bool    `json:"include_ooc"`
	IncludeArchived bool     `json:"include_archived"`
	ArchivedOnly    bool     `json:"archived_only"`
	UserIDs         []string `json:"user_ids"`
	RoleIDs         []string `json:"role_ids"`
	IncludeRoleless bool     `json:"include_roleless"`
	Limit           int      `json:"limit"`
}) (any, error) {
	db := model.GetDB()

	// 权限检查
	channelId := data.ChannelID
	isDiscussion := false
	if ctx.IsReadOnly() {
		if _, err := checkReadOnlyChannelAccess(ctx, channelId); err != nil {
			return nil, err
		}
	} else if len(channelId) < 30 { // 注意，这不是一个好的区分方式
		// 群内
		if ch, err := model.ChannelGet(channelId); err != nil {
			return nil, err
		} else if ch == nil || strings.TrimSpace(ch.ID) == "" {
			return nil, fmt.Errorf("频道不存在")
		} else if service.IsChannelDeletedForAccess(ch) {
			return nil, fmt.Errorf("频道已被解散")
		} else {
			isDiscussion = ch.DiscussionParentID != ""
		}
		if !pm.CanWithChannelRole(ctx.User.ID, channelId, pm.PermFuncChannelRead, pm.PermFuncChannelReadAll) {
			return nil, nil
		}
	} else {
		// 好友/陌生人
		fr, _ := model.FriendRelationGetByID(channelId)
		if fr.ID == "" {
			return nil, nil
		}
	}

	var items []*model.MessageModel
	canReadAllWhispers := canUserReadAllWhispersInChannel(ctx.User.ID, data.ChannelID)
	q := db.Where("channel_id = ?", data.ChannelID)
	q = q.Where("is_deleted = ?", false)
	q = applyWhisperVisibilityFilterWithReadAll(q, ctx.User.ID, canReadAllWhispers)

	if data.ArchivedOnly {
		q = q.Where("is_archived = ?", true)
	} else if !data.IncludeArchived {
		q = q.Where("is_archived = ?", false)
	}
	includeOOC := true
	if data.IncludeOOC != nil {
		includeOOC = *data.IncludeOOC
	}
	if data.ICOnly {
		q = q.Where("ic_mode = ?", "ic")
	} else if data.OOCOnly {
		q = q.Where("ic_mode = ?", "ooc")
	} else if !includeOOC {
		q = q.Where("ic_mode <> ?", "ooc")
	}
	if data.WhisperOnly {
		q = q.Where("is_whisper = ?", true)
	}
	if len(data.UserIDs) > 0 {
		q = q.Where("user_id IN ?", data.UserIDs)
	}
	roleIDs := make([]string, 0, len(data.RoleIDs))
	for _, id := range data.RoleIDs {
		trimmed := strings.TrimSpace(id)
		if trimmed != "" {
			roleIDs = append(roleIDs, trimmed)
		}
	}
	includeRoleless := data.IncludeRoleless
	if len(roleIDs) > 0 || includeRoleless {
		roleCond := "(sender_role_id IN ? OR sender_identity_id IN ?)"
		roleArgs := []any{roleIDs, roleIDs}
		if includeRoleless {
			roleCond = "(" + roleCond + " OR ((sender_role_id = '' OR sender_role_id IS NULL) AND (sender_identity_id = '' OR sender_identity_id IS NULL)))"
		}
		if len(roleIDs) == 0 && includeRoleless {
			roleCond = "((sender_role_id = '' OR sender_role_id IS NULL) AND (sender_identity_id = '' OR sender_identity_id IS NULL))"
			roleArgs = nil
		}
		if roleArgs != nil {
			q = q.Where(roleCond, roleArgs...)
		} else {
			q = q.Where(roleCond)
		}
	}

	if data.Type == "time" {
		// 如果有这俩，附加一个条件
		if data.FromTime > 0 {
			q = q.Where("created_at >= ?", time.UnixMilli(data.FromTime))
		}
		if data.ToTime > 0 {
			q = q.Where("created_at <= ?", time.UnixMilli(data.ToTime))
		}
	}

	cursor := messageListCursor{}
	hasCursor := false
	var channel *model.ChannelModel
	canReorderAll := false
	direction := normalizeMessageListDirection(data.Direction)
	if !ctx.IsReadOnly() {
		channel, _ = model.ChannelGet(data.ChannelID)
		canReorderAll = canReorderAllMessages(ctx.User.ID, channel)
	}
	if data.Next != "" {
		var err error
		cursor, hasCursor, err = parseMessageListCursor(data.Next)
		if err != nil {
			return nil, err
		}

		if hasCursor {
			cond := "(display_order < ?) OR (display_order = ? AND created_at < ?)"
			args := []interface{}{cursor.DisplayOrder, cursor.DisplayOrder, cursor.CreatedAt}
			if direction == messageListAfter {
				cond = "(display_order > ?) OR (display_order = ? AND created_at > ?)"
			}
			if cursor.MessageID != "" {
				if direction == messageListAfter {
					cond += " OR (display_order = ? AND created_at = ? AND id > ?)"
				} else {
					cond += " OR (display_order = ? AND created_at = ? AND id < ?)"
				}
				args = append(args, cursor.DisplayOrder, cursor.CreatedAt, cursor.MessageID)
			}
			q = q.Where(cond, args...)
		}
	}

	limit := data.Limit
	if limit <= 0 {
		limit = 30
	}
	if limit > 50 {
		limit = 50
	}

	if direction == messageListAfter {
		q.Order("display_order asc").
			Order("created_at asc").
			Order("id asc")
	} else {
		q.Order("display_order desc").
			Order("created_at desc").
			Order("id desc")
	}
	q.Preload("User", func(db *gorm.DB) *gorm.DB {
		return db.Select("id, username, nickname, avatar, is_bot")
	}).
		Preload("Member", func(db *gorm.DB) *gorm.DB {
			return db.Select("id, nickname, channel_id")
		}).Limit(limit + 1).Find(&items)

	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}

	utils.QueryOneToManyMap(model.GetDB(), items, messageQuoteIDs, func(i *model.MessageModel, x []*model.MessageModel) {
		if len(x) == 0 || x[0] == nil || x[0].ChannelID != i.ChannelID || x[0].IsDeleted || x[0].IsRevoked {
			return
		}
		i.Quote = x[0]
	}, "id, content, created_at, user_id, is_whisper, is_revoked, is_deleted, whisper_to, channel_id, sender_member_name, sender_identity_id, sender_identity_variant_id, sender_identity_name, sender_identity_color, sender_identity_avatar_id, sender_identity_avatar_text_style, sender_identity_is_temporary, sender_theater_presentation, whisper_sender_member_id, whisper_sender_member_name, whisper_sender_user_name, whisper_sender_user_nick, whisper_target_member_id, whisper_target_member_name, whisper_target_user_name, whisper_target_user_nick")

	if !ctx.IsReadOnly() && !isDiscussion && !hasCursor && data.Type != "time" {
		_ = model.ChannelReadSet(data.ChannelID, ctx.User.ID)
	}

	var next string

	if direction == messageListBefore {
		items = lo.Reverse(items)
	}
	if hasMore && len(items) > 0 {
		boundary := items[0]
		if direction == messageListAfter {
			boundary = items[len(items)-1]
		}
		next = buildMessageListCursor(boundary)
	}

	var whisperMsgIDs []string
	for _, i := range items {
		if i.IsWhisper {
			whisperMsgIDs = append(whisperMsgIDs, i.ID)
		}
		if i.Quote != nil && i.Quote.IsWhisper {
			whisperMsgIDs = append(whisperMsgIDs, i.Quote.ID)
		}
	}
	recipientMap := model.GetWhisperRecipientIDsBatch(whisperMsgIDs)

	whisperIdSet := map[string]struct{}{}
	for _, i := range items {
		if i.IsRevoked || i.IsDeleted {
			i.Content = ""
		}
		if i.WhisperTo != "" {
			whisperIdSet[i.WhisperTo] = struct{}{}
		}
		if ids, ok := recipientMap[i.ID]; ok {
			for _, id := range ids {
				whisperIdSet[id] = struct{}{}
			}
		}
		if i.Quote != nil {
			if i.Quote.IsRevoked || i.Quote.IsDeleted {
				i.Quote.Content = ""
			}
			if i.Quote.WhisperTo != "" {
				whisperIdSet[i.Quote.WhisperTo] = struct{}{}
			}
			if ids, ok := recipientMap[i.Quote.ID]; ok {
				for _, id := range ids {
					whisperIdSet[id] = struct{}{}
				}
			}
		}
	}

	var ids []string
	for id := range whisperIdSet {
		ids = append(ids, id)
	}
	id2User := map[string]*model.UserModel{}
	if len(ids) > 0 {
		var whisperUsers []*model.UserModel
		model.GetDB().Where("id in ?", ids).Find(&whisperUsers)
		for _, u := range whisperUsers {
			id2User[u.ID] = u
		}
		applyChannelNicknamesForUsers(data.ChannelID, id2User)
	}

	for _, i := range items {
		if user, ok := id2User[i.WhisperTo]; ok {
			i.WhisperTarget = user
		}
		if ids, ok := recipientMap[i.ID]; ok && len(ids) > 0 {
			targets := make([]*model.UserModel, 0, len(ids))
			for _, id := range ids {
				if user, ok := id2User[id]; ok && user != nil {
					targets = append(targets, user)
				}
			}
			i.WhisperTargets = targets
		} else if i.IsWhisper && i.WhisperTarget != nil {
			i.WhisperTargets = []*model.UserModel{i.WhisperTarget}
		}
		if i.Quote != nil {
			if user, ok := id2User[i.Quote.WhisperTo]; ok {
				i.Quote.WhisperTarget = user
			}
			if ids, ok := recipientMap[i.Quote.ID]; ok && len(ids) > 0 {
				targets := make([]*model.UserModel, 0, len(ids))
				for _, id := range ids {
					if user, ok := id2User[id]; ok && user != nil {
						targets = append(targets, user)
					}
				}
				i.Quote.WhisperTargets = targets
			} else if i.Quote.IsWhisper && i.Quote.WhisperTarget != nil {
				i.Quote.WhisperTargets = []*model.UserModel{i.Quote.WhisperTarget}
			}
		}
	}

	isRecipient := func(ids []string, userID string) bool {
		for _, id := range ids {
			if id == userID {
				return true
			}
		}
		return false
	}

	for _, i := range items {
		if !canReadAllWhispers && i.IsWhisper && i.UserID != ctx.User.ID && i.WhisperTo != ctx.User.ID && !isRecipient(recipientMap[i.ID], ctx.User.ID) {
			// 理论上不会出现，因为已经过滤，但保险起见
			i.Content = ""
		}
		if !canReadAllWhispers && i.Quote != nil && i.Quote.IsWhisper &&
			i.Quote.UserID != ctx.User.ID &&
			i.Quote.WhisperTo != ctx.User.ID &&
			!isRecipient(recipientMap[i.Quote.ID], ctx.User.ID) {
			i.Quote = nil
		}
		i.EnsureWhisperMeta()
		if i.Quote != nil {
			i.Quote.EnsureWhisperMeta()
		}
	}

	if ctx.User != nil && len(items) > 0 {
		ids := make([]string, 0, len(items))
		for _, item := range items {
			if item.ID != "" {
				ids = append(ids, item.ID)
			}
		}
		if len(ids) > 0 {
			reactionMap, err := service.ListMessageReactionsForMessages(ids, ctx.User.ID)
			if err != nil {
				log.Printf("加载消息反应摘要失败: %v", err)
			} else {
				for _, item := range items {
					if list, ok := reactionMap[item.ID]; ok {
						item.Reactions = list
					} else {
						item.Reactions = []model.MessageReactionListItem{}
					}
				}
			}
		}
	}

	return &struct {
		Data          []*model.MessageModel `json:"data"`
		Next          string                `json:"next"`
		CanReorderAll bool                  `json:"can_reorder_all"`
	}{
		Data:          items,
		Next:          next,
		CanReorderAll: canReorderAll,
	}, nil
}

// Legacy in-process callers keep their payload shape; both transports use the
// same implementation and transaction below.
func apiMessageUpdate(ctx *ChatContext, data *struct {
	ChannelID         string   `json:"channel_id"`
	MessageID         string   `json:"message_id"`
	Content           string   `json:"content"`
	WhisperToIds      []string `json:"whisper_to_ids"`
	ICMode            string   `json:"ic_mode"`
	IdentityID        *string  `json:"identity_id"`
	IdentityVariantID *string  `json:"identity_variant_id"`
}) (any, error) {
	return apiMessageUpdateVersioned(ctx, &messageUpdatePayload{ChannelID: data.ChannelID, MessageID: data.MessageID, Content: data.Content, WhisperToIds: data.WhisperToIds, ICMode: data.ICMode, IdentityID: data.IdentityID, IdentityVariantID: data.IdentityVariantID})
}

type messageUpdatePayload struct {
	ChannelID           string                          `json:"channel_id"`
	MessageID           string                          `json:"message_id"`
	Content             string                          `json:"content"`
	WhisperToIds        []string                        `json:"whisper_to_ids"`
	ICMode              string                          `json:"ic_mode"`
	IdentityID          *string                         `json:"identity_id"`
	IdentityVariantID   *string                         `json:"identity_variant_id"`
	IdentityOwnerUserID string                          `json:"identity_owner_user_id,omitempty"`
	ExpectedVersion     *int64                          `json:"expected_version"`
	ClientOpID          string                          `json:"client_op_id"`
	AppearancePatch     *service.MessageAppearancePatch `json:"appearance_patch"`
}

func apiMessageUpdateVersioned(ctx *ChatContext, data *messageUpdatePayload) (any, error) {
	if _, err := checkDiscussionMessageAccess(ctx.User.ID, data.ChannelID); err != nil {
		return nil, err
	}
	identityOwnerUserID := strings.TrimSpace(data.IdentityOwnerUserID)
	versioned := data.ExpectedVersion != nil || data.ClientOpID != "" || data.AppearancePatch != nil || identityOwnerUserID != ""
	opHash, replay, replayErr := service.MessageOperationReplay(ctx.User.ID, data.ClientOpID, "message.update", data)
	if replayErr != nil {
		return nil, replayErr
	}
	if replay != nil {
		return replay, nil
	}
	if strings.TrimSpace(data.Content) == "" && data.AppearancePatch == nil {
		return nil, fmt.Errorf("消息内容不能为空")
	}
	if data.AppearancePatch != nil && (data.IdentityID != nil || data.IdentityVariantID != nil || identityOwnerUserID != "") {
		return nil, fmt.Errorf("INVALID_PATCH: 身份和外观不可同时修改")
	}
	if data.ExpectedVersion != nil && (*data.ExpectedVersion < 1 || *data.ExpectedVersion >= service.LogMaxVersion) {
		return nil, fmt.Errorf("INVALID_INPUT: 消息版本无效")
	}

	icMode := strings.ToLower(strings.TrimSpace(data.ICMode))
	if icMode != "" && icMode != "ic" && icMode != "ooc" {
		return nil, fmt.Errorf("ic_mode 仅支持 ic/ooc")
	}

	db := model.GetDB()

	var msg model.MessageModel
	if err := db.Where("id = ? AND channel_id = ?", data.MessageID, data.ChannelID).Limit(1).Find(&msg).Error; err != nil {
		return nil, err
	}
	if msg.ID == "" {
		if versioned {
			return nil, fmt.Errorf("NOT_FOUND: 消息不存在")
		}
		return nil, nil
	}
	if msg.IsRevoked || msg.IsDeleted {
		if versioned {
			return nil, fmt.Errorf("NOT_FOUND: 消息已撤回或删除")
		}
		return nil, nil
	}
	beforeSnapshot := service.MessageAppearanceSnapshot(&msg)
	originalUserID := msg.UserID
	ownerChanged := identityOwnerUserID != "" && identityOwnerUserID != originalUserID
	if data.ExpectedVersion != nil && msg.Version != *data.ExpectedVersion {
		return nil, model.ErrMessageVersionConflict
	}
	if data.AppearancePatch != nil && strings.TrimSpace(data.Content) == "" {
		data.Content = msg.Content
	}

	channel, _ := model.ChannelGet(data.ChannelID)
	if channel.ID == "" {
		return nil, nil
	}
	if isDeletedDiscussionChannel(channel) {
		return nil, service.ErrChannelDiscussionNotFound
	}
	oldRecipientIDs := resolveWhisperRecipients(msg.WhisperTo, model.GetWhisperRecipientIDs(msg.ID), msg.UserID)

	// 权限检查：是否为消息作者，或世界管理员代编辑
	isAuthor := msg.UserID == ctx.User.ID
	isAdminEdit := false
	editorUserName := strings.TrimSpace(ctx.User.Nickname)
	if editorUserName == "" {
		editorUserName = ctx.User.Username
	}
	if (!isAuthor || ownerChanged) && channel.WorldID != "" {
		world, err := service.GetWorldByID(channel.WorldID)
		if err == nil && world != nil && world.AllowAdminEditMessages {
			operatorRank := getChannelMemberRoleRank(channel, data.ChannelID, ctx.User.ID)
			if operatorRank >= channelMemberRoleRankAdmin &&
				canModerateTargetByRank(channel, data.ChannelID, ctx.User.ID, msg.UserID) {
				isAdminEdit = true
			}
		}
	}
	if !isAuthor && !isAdminEdit {
		return nil, fmt.Errorf("PERMISSION_DENIED: 无权编辑此消息")
	}
	if (versioned || !isAuthor) && !service.CanEditHistoricalMessage(channel, &msg, ctx.User.ID) {
		return nil, fmt.Errorf("PERMISSION_DENIED: 消息不可见或不可编辑")
	}
	var identityActor *service.ChannelIdentityActorContext
	if ownerChanged {
		if !isAdminEdit {
			return nil, fmt.Errorf("PERMISSION_DENIED: 无权重新归属消息发送者，需开启管理员编辑历史消息")
		}
		if msg.IsWhisper {
			return nil, fmt.Errorf("INVALID_IDENTITY: 悄悄话不支持跨用户重新归属发送者")
		}
		var err error
		identityActor, err = service.ResolveChannelIdentityActor(data.ChannelID, ctx.User.ID, identityOwnerUserID)
		if err != nil {
			return nil, fmt.Errorf("PERMISSION_DENIED: 无权代管目标用户的频道角色")
		}
		if identityActor.IsBotTarget {
			return nil, fmt.Errorf("INVALID_IDENTITY: 暂不支持将消息重新归属到 BOT")
		}
		if data.IdentityID == nil || strings.TrimSpace(*data.IdentityID) == "" {
			return nil, fmt.Errorf("INVALID_IDENTITY: 请明确选择目标用户的频道角色")
		}
	}
	channelData := channel.ToProtocolType()
	effectiveBotFeatureEnabled := service.IsBotFeatureEffectivelyEnabled(channel)
	effectiveBuiltInDiceEnabled := service.IsBuiltInDiceEffectivelyEnabled(channel)
	if effectiveBotFeatureEnabled {
		channelData.BotFeatureEnabled = true
		channelData.BuiltInDiceEnabled = false
	}

	var authorUser *model.UserModel
	if msg.UserID != "" && msg.UserID != ctx.User.ID {
		authorUser = model.UserGet(msg.UserID)
	} else {
		authorUser = ctx.User
	}

	var authorMember *model.MemberModel
	if ownerChanged {
		authorUser = model.UserGet(identityActor.TargetUserID)
		if authorUser == nil || authorUser.IsBot {
			return nil, fmt.Errorf("INVALID_IDENTITY: 目标用户不存在或不是人类用户")
		}
		var err error
		authorMember, err = model.MemberGetByUserIDAndChannelIDBase(authorUser.ID, data.ChannelID, "", false)
		if err != nil {
			return nil, err
		}
		if authorMember == nil {
			name := authorUser.Nickname
			if name == "" {
				name = authorUser.Username
			}
			authorMember = &model.MemberModel{UserID: authorUser.ID, ChannelID: data.ChannelID, Nickname: name}
		}
		msg.UserID = authorUser.ID
		msg.MemberID = authorMember.ID
		msg.SenderMemberName = authorMember.Nickname
	} else {
		authorMember, _ = model.MemberGetByUserIDAndChannelID(msg.UserID, data.ChannelID, msg.SenderMemberName)
	}

	identityChanged := false
	var resolvedIdentityProto *protocol.ChannelIdentity
	if data.IdentityID != nil || data.IdentityVariantID != nil {
		rawIdentityID := strings.TrimSpace(msg.SenderIdentityID)
		if data.IdentityID != nil {
			rawIdentityID = strings.TrimSpace(*data.IdentityID)
		}
		var identity *model.ChannelIdentityModel
		var err error
		if ownerChanged {
			identity, err = service.ValidateChannelIdentityActorIdentity(identityActor, data.ChannelID, rawIdentityID)
		} else {
			identity, err = service.ChannelIdentityValidateMessageIdentity(msg.UserID, data.ChannelID, rawIdentityID)
		}
		if err != nil {
			return nil, fmt.Errorf("INVALID_IDENTITY: %w", err)
		}
		rawVariantID := strings.TrimSpace(msg.SenderIdentityVariantID)
		if ownerChanged {
			rawVariantID = ""
		}
		if data.IdentityID != nil && rawIdentityID == "" {
			rawVariantID = ""
		}
		if data.IdentityVariantID != nil {
			rawVariantID = strings.TrimSpace(*data.IdentityVariantID)
		}
		variant, err := service.ChannelIdentityVariantValidateMessageVariant(msg.UserID, data.ChannelID, identity, rawVariantID)
		if err != nil {
			return nil, fmt.Errorf("INVALID_IDENTITY: %w", err)
		}
		appearance := service.ResolveChannelIdentityAppearance(identity, variant)
		if identity != nil {
			nextVariantID := ""
			if appearance != nil {
				nextVariantID = appearance.VariantID
			}
			identityChanged = ownerChanged || identity.ID != msg.SenderIdentityID || nextVariantID != msg.SenderIdentityVariantID
			if identityChanged {
				msg.SenderIdentityID = identity.ID
				msg.SenderSharedIdentityID = identity.SharedIdentityID
				msg.SenderRoleID = identity.ID
				msg.SenderIdentityIsTemporary = identity.IsTemporary
				msg.SenderIdentityVariantID = nextVariantID
				if appearance != nil {
					msg.SenderIdentityName = appearance.DisplayName
					msg.SenderIdentityColor = appearance.Color
					msg.SenderIdentityAvatarID = appearance.AvatarAttachmentID
					msg.SenderIdentityAvatarTextStyle = appearance.AvatarTextStyle
					msg.SenderIdentityDecorations = appearance.AvatarDecorations
					msg.SenderTheaterPresentation = appearance.TheaterPresentation
					msg.SenderChatSkin = appearance.ChatSkin
				}
				resolvedIdentityProto = identity.ToProtocolType()
				if resolvedIdentityProto != nil && appearance != nil {
					resolvedIdentityProto.DisplayName = appearance.DisplayName
					resolvedIdentityProto.Color = appearance.Color
					resolvedIdentityProto.AvatarAttachmentID = appearance.AvatarAttachmentID
					resolvedIdentityProto.AvatarTextStyle = appearance.AvatarTextStyle
					resolvedIdentityProto.AvatarDecorations = appearance.AvatarDecorations
					resolvedIdentityProto.TheaterPresentation = appearance.TheaterPresentation
					resolvedIdentityProto.ChatSkin = appearance.ChatSkin
					if len(appearance.AvatarDecorations) > 0 {
						first := appearance.AvatarDecorations[0]
						resolvedIdentityProto.AvatarDecoration = &first
					} else {
						resolvedIdentityProto.AvatarDecoration = nil
					}
				}
				if appearance != nil && appearance.DisplayName != "" {
					msg.SenderMemberName = appearance.DisplayName
				}
			}
		} else {
			identityChanged = msg.SenderIdentityID != "" || msg.SenderIdentityVariantID != ""
			if identityChanged {
				msg.SenderIdentityID = ""
				msg.SenderSharedIdentityID = ""
				msg.SenderIdentityVariantID = ""
				msg.SenderIdentityName = ""
				msg.SenderIdentityColor = ""
				msg.SenderIdentityAvatarID = ""
				msg.SenderIdentityAvatarTextStyle = ""
				msg.SenderIdentityDecorations = nil
				msg.SenderTheaterPresentation = nil
				msg.SenderChatSkin = nil
				msg.SenderIdentityIsTemporary = false
				msg.SenderRoleID = ""
				resolvedIdentityProto = nil
				if authorMember != nil && authorMember.Nickname != "" {
					msg.SenderMemberName = authorMember.Nickname
				} else if authorUser != nil && authorUser.Nickname != "" {
					msg.SenderMemberName = authorUser.Nickname
				} else if authorUser != nil {
					msg.SenderMemberName = authorUser.Username
				}
			}
		}
	}

	var quote model.MessageModel
	if msg.QuoteID != "" {
		db.Preload("User", func(db *gorm.DB) *gorm.DB {
			return db.Select("id, nickname, username, avatar, is_bot")
		}).Preload("Member", func(db *gorm.DB) *gorm.DB {
			return db.Select("id, nickname, channel_id, user_id")
		}).Where("id = ? AND channel_id = ? AND is_deleted = ? AND is_revoked = ? AND is_whisper = ?", msg.QuoteID, data.ChannelID, false, false, false).Limit(1).Find(&quote)
		if quote.WhisperTo != "" {
			quote.WhisperTarget = loadWhisperTargetForChannel(data.ChannelID, quote.WhisperTo)
		}
		if quote.IsWhisper {
			quote.WhisperTargets = loadWhisperTargetsForMessage(data.ChannelID, quote.ID, quote.WhisperTarget)
		}
	}

	if msg.WhisperTo != "" {
		msg.WhisperTarget = loadWhisperTargetForChannel(data.ChannelID, msg.WhisperTo)
	}
	if msg.IsWhisper {
		msg.WhisperTargets = loadWhisperTargetsForMessage(data.ChannelID, msg.ID, msg.WhisperTarget)
	}
	whisperRecipientsChanged := false
	var pendingRecipientIDs []string
	if msg.IsWhisper && data.WhisperToIds != nil {
		nextRecipientIDs := resolveWhisperRecipients("", data.WhisperToIds, msg.UserID)
		if len(nextRecipientIDs) == 0 {
			return nil, fmt.Errorf("悄悄话至少需要一个可见对象")
		}
		if len(nextRecipientIDs) > 10 {
			return nil, fmt.Errorf("悄悄话收件人数量不能超过10人")
		}
		var whisperTargets []*model.UserModel
		if len(data.ChannelID) < 30 {
			whisperTargets = make([]*model.UserModel, 0, len(nextRecipientIDs))
			for _, id := range nextRecipientIDs {
				target := loadWhisperTargetForChannel(data.ChannelID, id)
				if target == nil {
					return nil, fmt.Errorf("悄悄话目标不存在或不可见")
				}
				whisperTargets = append(whisperTargets, target)
			}
		} else {
			fr, _ := model.FriendRelationGetByID(data.ChannelID)
			if fr.ID == "" {
				return nil, fmt.Errorf("私聊频道不存在")
			}
			privateOtherUser := fr.UserID1
			if fr.UserID1 == ctx.User.ID {
				privateOtherUser = fr.UserID2
			}
			for _, id := range nextRecipientIDs {
				if id != privateOtherUser {
					return nil, fmt.Errorf("私聊消息只能发送给当前会话对象")
				}
			}
			target := loadWhisperTargetForChannel(data.ChannelID, privateOtherUser)
			if target == nil {
				return nil, fmt.Errorf("私聊对象不存在")
			}
			whisperTargets = []*model.UserModel{target}
		}
		whisperRecipientsChanged = !sameWhisperRecipientIDs(oldRecipientIDs, nextRecipientIDs)
		msg.WhisperTo = nextRecipientIDs[0]
		if len(whisperTargets) > 0 {
			msg.WhisperTarget = whisperTargets[0]
		} else {
			msg.WhisperTarget = nil
		}
		msg.WhisperTargets = whisperTargets
		msg.WhisperTargetMemberID = ""
		msg.WhisperTargetMemberName = ""
		msg.WhisperTargetUserName = ""
		msg.WhisperTargetUserNick = ""
		if msg.WhisperTarget != nil {
			msg.WhisperTargetUserNick = msg.WhisperTarget.Nickname
			msg.WhisperTargetUserName = msg.WhisperTarget.Username
			if member, _ := model.MemberGetByUserIDAndChannelIDBase(msg.WhisperTarget.ID, data.ChannelID, "", false); member != nil {
				msg.WhisperTargetMemberID = member.ID
				msg.WhisperTargetMemberName = member.Nickname
			}
		}
		if whisperRecipientsChanged {
			pendingRecipientIDs = nextRecipientIDs
		}
	}

	newContent := data.Content
	if ctx.User.IsBot {
		newContent = service.ConvertCQToSatori(newContent)
		newContent = fillBotMentionNames(data.ChannelID, newContent)
		newContent = protocol.EscapeSatoriText(newContent)
	}
	existingDiceRolls, err := model.MessageDiceRollListByMessageID(msg.ID)
	if err != nil {
		return nil, err
	}
	var updatedDiceRolls []*model.MessageDiceRollModel
	var renderResult *service.DiceRenderResult
	if effectiveBuiltInDiceEnabled {
		replayCacheKey := ""
		if msg.ID != "" {
			replayCacheKey = fmt.Sprintf("%s:%d", msg.ID, msg.UpdatedAt.UnixMilli())
		}
		renderResult, err = service.RenderDiceContentWithExisting(newContent, channel.DefaultDiceExpr, existingDiceRolls, msg.Content, replayCacheKey, nil)
		if err != nil {
			return nil, err
		}
		if renderResult != nil {
			newContent = renderResult.Content
			updatedDiceRolls = renderResult.Rolls
		}
	}

	buildMessage := func() *protocol.Message {
		messageData := msg.ToProtocolType2(channelData)
		messageData.Content = msg.Content
		if authorUser != nil {
			messageData.User = authorUser.ToProtocolType()
		} else if msg.UserID != "" {
			messageData.User = &protocol.User{ID: msg.UserID}
		}
		if authorMember != nil {
			messageData.Member = authorMember.ToProtocolType()
		}
		if identityChanged {
			if messageData.Member == nil {
				messageData.Member = &protocol.GuildMember{ID: msg.MemberID}
			}
			messageData.Member.User = messageData.User
			if msg.SenderMemberName != "" {
				messageData.Member.Nick = msg.SenderMemberName
			}
			messageData.Member.Identity = resolvedIdentityProto
		}
		if msg.WhisperTarget != nil {
			messageData.WhisperTo = msg.WhisperTarget.ToProtocolType()
		}
		if quote.ID != "" {
			qData := quote.ToProtocolType2(channelData)
			qData.Content = quote.Content
			if quote.User != nil {
				qData.User = quote.User.ToProtocolType()
			}
			if quote.Member != nil {
				qData.Member = quote.Member.ToProtocolType()
			}
			if quote.WhisperTarget != nil {
				qData.WhisperTo = quote.WhisperTarget.ToProtocolType()
			}
			messageData.Quote = qData
		}
		return messageData
	}

	prevContent := msg.Content
	icModeChanged := false
	if icMode != "" && icMode != msg.ICMode {
		icModeChanged = true
	}
	if prevContent == newContent && !icModeChanged && !identityChanged && !whisperRecipientsChanged && data.AppearancePatch == nil {
		msg.ResolveWhisperTargetDisplayNames()
		if err := db.Transaction(func(tx *gorm.DB) error {
			if err := model.MessageUpdateTx(tx, msg.ID, data.ExpectedVersion, map[string]any{"updated_at": msg.UpdatedAt}); err != nil {
				return err
			}
			return service.RecordMessageOperation(tx, ctx.User.ID, data.ClientOpID, opHash, map[string]any{"message": buildMessage()})
		}); err != nil {
			return nil, err
		}
		return &struct {
			Message *protocol.Message `json:"message"`
		}{Message: buildMessage()}, nil
	}

	if prevContent != newContent {
		msg.Content = newContent
	}
	if icModeChanged {
		msg.ICMode = icMode
	}
	msg.IsEdited = true
	msg.EditCount = msg.EditCount + 1
	msg.UpdatedAt = time.Now()
	updates := map[string]any{
		"is_edited":  msg.IsEdited,
		"edit_count": msg.EditCount,
		"updated_at": msg.UpdatedAt,
	}
	updates["tts_intent"] = ""
	updates["tts_status"] = "invalidated"
	updates["tts_data"] = nil
	msg.TTSIntent = ""
	msg.TTSStatus = "invalidated"
	msg.TTSData = nil
	if prevContent != newContent {
		updates["content"] = msg.Content
		updates["visible_char_count"] = contentstats.CountVisibleTextChars(msg.Content)
		rebuiltWidgetData := service.BuildStateWidgetDataFromContentWithPrevious(msg.Content, msg.WidgetData)
		updates["widget_data"] = rebuiltWidgetData
		msg.WidgetData = rebuiltWidgetData
		msg.VisibleCharCount = updates["visible_char_count"].(int)
	}
	if icModeChanged {
		updates["ic_mode"] = msg.ICMode
	}
	if identityChanged {
		updates["sender_identity_id"] = msg.SenderIdentityID
		updates["sender_shared_identity_id"] = msg.SenderSharedIdentityID
		updates["sender_identity_variant_id"] = msg.SenderIdentityVariantID
		updates["sender_identity_name"] = msg.SenderIdentityName
		updates["sender_identity_color"] = msg.SenderIdentityColor
		updates["sender_identity_avatar_id"] = msg.SenderIdentityAvatarID
		updates["sender_identity_avatar_text_style"] = msg.SenderIdentityAvatarTextStyle
		updates["sender_identity_decoration"] = msg.SenderIdentityDecorations
		updates["sender_theater_presentation"] = msg.SenderTheaterPresentation
		updates["sender_chat_skin"] = msg.SenderChatSkin
		updates["sender_identity_is_temporary"] = msg.SenderIdentityIsTemporary
		updates["sender_member_name"] = msg.SenderMemberName
		updates["sender_role_id"] = msg.SenderRoleID
	}
	if msg.IsWhisper && data.WhisperToIds != nil {
		updates["whisper_to"] = msg.WhisperTo
		updates["whisper_target_member_id"] = msg.WhisperTargetMemberID
		updates["whisper_target_member_name"] = msg.WhisperTargetMemberName
		updates["whisper_target_user_name"] = msg.WhisperTargetUserName
		updates["whisper_target_user_nick"] = msg.WhisperTargetUserNick
	}
	updates["edited_by_user_id"] = ctx.User.ID
	updates["edited_by_user_name"] = editorUserName
	msg.EditedByUserID = ctx.User.ID
	msg.EditedByUserName = editorUserName
	if data.AppearancePatch != nil {
		patch, patchErr := service.PrepareMessageAppearance(&msg, ctx.User.ID, *data.AppearancePatch)
		if patchErr != nil {
			return nil, patchErr
		}
		for key, value := range patch {
			updates[key] = value
		}
	}
	// Resolve recipient names after recipient/IC changes, before taking the writer.
	msg.ResolveWhisperTargetDisplayNames()
	err = db.Transaction(func(tx *gorm.DB) error {
		if channel.DiscussionParentID != "" {
			if err := service.CheckDiscussionMessageWriteTx(tx, ctx.User.ID, channel.ID); err != nil {
				return err
			}
		}
		if ownerChanged {
			if authorMember.ID == "" {
				if err := tx.Create(authorMember).Error; err != nil {
					return err
				}
			}
			msg.MemberID = authorMember.ID
			msg.ClientID = nil
			updates["user_id"] = msg.UserID
			updates["member_id"] = msg.MemberID
			// client_id 是原发送用户的消息创建幂等键，不能随发送者重归属。
			updates["client_id"] = nil
		}
		if err := model.MessageUpdateTx(tx, msg.ID, data.ExpectedVersion, updates); err != nil {
			return err
		}
		if effectiveBuiltInDiceEnabled {
			if err := model.MessageDiceRollReplaceTx(tx, msg.ID, updatedDiceRolls); err != nil {
				return err
			}
		}
		if whisperRecipientsChanged {
			if err := model.ReplaceWhisperRecipientsTx(tx, msg.ID, pendingRecipientIDs); err != nil {
				return err
			}
			if err := service.ChannelDiscussionSyncSourceAudienceTx(tx, msg.ID); err != nil {
				return err
			}
		}
		if err := tx.Where("id = ?", msg.ID).Take(&msg).Error; err != nil {
			return err
		}
		history := model.MessageEditHistoryModel{MessageID: msg.ID, EditorID: ctx.User.ID, PrevContent: prevContent, ChannelID: msg.ChannelID, EditedUserID: originalUserID, BeforeSnapshot: beforeSnapshot, AfterSnapshot: service.MessageAppearanceSnapshot(&msg)}
		if err := tx.Create(&history).Error; err != nil {
			return err
		}
		return service.RecordMessageOperation(tx, ctx.User.ID, data.ClientOpID, opHash, map[string]any{"message": buildMessage()})
	})
	if err != nil {
		if replay := service.ReplayCommittedMessageOperation(ctx.User.ID, data.ClientOpID, opHash); replay != nil {
			return replay, nil
		}
		return nil, err
	}
	service.TTSCancelMessage(msg.ID)
	ttsBroadcastMessageState(msg.ID)

	messageData := buildMessage()

	ev := &protocol.Event{
		Type:    protocol.EventMessageUpdated,
		Message: messageData,
		Channel: channelData,
		User:    ctx.User.ToProtocolType(),
	}

	if msg.IsWhisper {
		currentRecipientIDs := resolveWhisperRecipients(msg.WhisperTo, model.GetWhisperRecipientIDs(msg.ID), msg.UserID)
		updateTargets, removeTargets := buildWhisperVisibilityDiff(msg.UserID, oldRecipientIDs, currentRecipientIDs)
		if len(updateTargets) > 0 {
			ctx.BroadcastEventInChannelToUsers(data.ChannelID, updateTargets, ev)
		}
		if len(removeTargets) > 0 {
			removeEvent := &protocol.Event{
				Type:    protocol.EventMessageRemoved,
				Message: messageData,
				Channel: channelData,
				User:    ctx.User.ToProtocolType(),
			}
			ctx.BroadcastEventInChannelToUsers(data.ChannelID, removeTargets, removeEvent)
		}
	} else {
		ctx.BroadcastEventInChannel(data.ChannelID, ev)
		ctx.BroadcastEventInChannelForBot(data.ChannelID, ev)
	}

	_ = model.WebhookEventLogAppendForMessage(data.ChannelID, "message-updated", msg.ID)
	go notifyChannelDiscussionMessagesChanged(data.ChannelID, msg.ID)

	return &struct {
		Message *protocol.Message `json:"message"`
	}{Message: messageData}, nil
}

type messageReorderRequest = struct {
	ChannelID       string `json:"channel_id"`
	MessageID       string `json:"message_id"`
	BeforeID        string `json:"before_id"`
	AfterID         string `json:"after_id"`
	ClientOpID      string `json:"client_op_id"`
	ExpectedVersion *int64 `json:"expected_version"`
}

func apiMessageReorder(ctx *ChatContext, data *messageReorderRequest) (any, error) {
	return messageReorder(ctx, data, nil)
}

func apiLogMessageReorder(ctx *ChatContext, data *struct {
	messageReorderRequest
	LogDraft service.LogMessageReorderDraft `json:"log_draft"`
}) (any, error) {
	return messageReorder(ctx, &data.messageReorderRequest, &data.LogDraft)
}

func messageReorder(ctx *ChatContext, data *messageReorderRequest, logDraft *service.LogMessageReorderDraft) (any, error) {
	operation := "message.reorder"
	var payload any = data
	if logDraft != nil {
		operation = "message.reorder.log"
		payload = struct {
			*messageReorderRequest
			LogDraft *service.LogMessageReorderDraft `json:"log_draft"`
		}{data, logDraft}
	}
	opHash, replay, replayErr := service.MessageOperationReplay(ctx.User.ID, data.ClientOpID, operation, payload)
	if replayErr != nil {
		return nil, replayErr
	}
	if replay != nil {
		return replay, nil
	}
	if strings.TrimSpace(data.ChannelID) == "" || strings.TrimSpace(data.MessageID) == "" {
		return nil, fmt.Errorf("缺少必要参数")
	}

	db := model.GetDB()

	var msg model.MessageModel
	err := db.Preload("User", func(db *gorm.DB) *gorm.DB {
		return db.Select("id, username, nickname, avatar, is_bot")
	}).Preload("Member", func(db *gorm.DB) *gorm.DB {
		return db.Select("id, nickname, channel_id, user_id")
	}).Where("id = ? AND channel_id = ?", data.MessageID, data.ChannelID).Limit(1).Find(&msg).Error
	if err != nil {
		return nil, err
	}
	if msg.ID == "" {
		if data.ExpectedVersion != nil || data.ClientOpID != "" {
			return nil, fmt.Errorf("NOT_FOUND: 消息不存在")
		}
		return nil, nil
	}
	if msg.IsDeleted {
		return nil, fmt.Errorf("该消息已删除，无法调整顺序")
	}

	channel, _ := model.ChannelGet(data.ChannelID)
	if channel.ID == "" {
		return nil, nil
	}
	if isDeletedDiscussionChannel(channel) {
		return nil, service.ErrChannelDiscussionNotFound
	}

	if !canReorderAllMessages(ctx.User.ID, channel) && msg.UserID != ctx.User.ID {
		return nil, fmt.Errorf("您没有权限调整该消息的位置")
	}

	if strings.TrimSpace(data.BeforeID) == "" && strings.TrimSpace(data.AfterID) == "" && logDraft == nil {
		return nil, fmt.Errorf("缺少目标位置参数")
	}
	var draftCommit *service.LogMessageReorderCommit
	var draftVersion int64
	var historyCheck func(*gorm.DB, []string) (service.LogSection, error)
	if logDraft != nil {
		if data.ExpectedVersion == nil {
			return nil, fmt.Errorf("INVALID_INPUT: 缺少消息版本")
		}
		if err := service.CheckLogReorderTargetsSameChannel(data.ChannelID, data.BeforeID, data.AfterID); err != nil {
			return nil, err
		}
		draftCommit, err = service.PrepareLogMessageReorder(ctx.User.ID, data.ChannelID, data.MessageID, *logDraft)
		if err != nil {
			return nil, err
		}
		draftVersion = draftCommit.DraftVersion()
		if logDraft.History != nil {
			historyCheck, err = service.PrepareLogReorderHistory(ctx.User.ID, data.ChannelID, logDraft.ProjectID, logDraft.SectionID)
			if err != nil {
				return nil, err
			}
		}
	}

	reset := false
	var historyResponse map[string]any
	err = service.RunLogReorderTransaction(db, data.ChannelID, []string{data.MessageID}, historyCheck != nil, func(tx *gorm.DB, allowRebalance bool) error {
		var history *service.LogReorderHistory
		if historyCheck != nil {
			var err error
			history, err = service.CaptureLogReorderHistory(tx, ctx.User.ID, data.ClientOpID, data.ChannelID, *logDraft, draftCommit,
				[]string{data.MessageID}, []string{data.BeforeID, data.AfterID}, historyCheck)
			if err != nil {
				return err
			}
		}
		if err := model.MessageUpdateTx(tx, msg.ID, data.ExpectedVersion, map[string]any{"updated_at": time.Now()}); err != nil {
			return err
		}
		if data.BeforeID != "" || data.AfterID != "" {
			newOrder, err := resolveMessageDisplayOrderForPlacement(tx, data.ChannelID, messageOrderPlacement{BeforeID: data.BeforeID, AfterID: data.AfterID}, data.MessageID, msg.DisplayOrder, &reset, allowRebalance)
			if err != nil {
				return err
			}
			if err := model.MessageUpdateTx(tx, msg.ID, nil, map[string]any{"display_order": newOrder}); err != nil {
				return err
			}
		}
		if draftCommit != nil {
			if err := draftCommit.Apply(tx); err != nil {
				return err
			}
		}
		if err := tx.Where("id = ?", msg.ID).Take(&msg).Error; err != nil {
			return err
		}
		result := map[string]any{"message_id": msg.ID, "channel_id": data.ChannelID, "display_order": msg.DisplayOrder, "version": msg.Version, "reset": reset}
		if draftCommit != nil {
			result["draft_version"] = draftVersion
		}
		if history != nil {
			if err := history.Finish(tx, data.ClientOpID, result); err != nil {
				return err
			}
			historyResponse = result
		}
		return history.Record(tx, ctx.User.ID, data.ClientOpID, opHash, result)
	})
	if err != nil {
		if historyCheck != nil {
			if replay := service.ReplayCommittedMessageOperation(ctx.User.ID, data.ClientOpID, opHash); replay != nil {
				return replay, nil
			}
		}
		return nil, err
	}
	_ = service.SyncBattleReportOrderFromDisplayMessage(data.ChannelID)
	if draftCommit != nil && draftVersion != logDraft.ExpectedVersion {
		notifyLogDraftChange(ctx, logDraft.ProjectID, draftVersion)
	}
	if reset && msg.IsWhisper {
		broadcastDisplayOrderReset(ctx, data.ChannelID)
	}

	if msg.WhisperTo != "" && msg.WhisperTarget == nil {
		msg.WhisperTarget = loadWhisperTargetForChannel(data.ChannelID, msg.WhisperTo)
	}
	if msg.IsWhisper {
		msg.WhisperTargets = loadWhisperTargetsForMessage(data.ChannelID, msg.ID, msg.WhisperTarget)
	}

	channelData := channel.ToProtocolType()
	messageData := msg.ToProtocolType2(channelData)
	messageData.Content = msg.Content
	if msg.User != nil {
		messageData.User = msg.User.ToProtocolType()
	}
	if msg.Member != nil {
		messageData.Member = msg.Member.ToProtocolType()
	}
	if msg.WhisperTarget != nil {
		messageData.WhisperTo = msg.WhisperTarget.ToProtocolType()
	}

	operatorData := ctx.User.ToProtocolType()
	ev := &protocol.Event{
		Type:     protocol.EventMessageReordered,
		Message:  messageData,
		Channel:  channelData,
		User:     operatorData,
		Operator: operatorData,
		Reorder: &protocol.MessageReorder{
			Reset:        reset,
			MessageID:    msg.ID,
			ChannelID:    data.ChannelID,
			DisplayOrder: msg.DisplayOrder,
			BeforeID:     data.BeforeID,
			AfterID:      data.AfterID,
			ClientOpID:   data.ClientOpID,
		},
	}

	if msg.IsWhisper {
		recipients := []string{ctx.User.ID}
		if msg.WhisperTo != "" {
			recipients = append(recipients, msg.WhisperTo)
		}
		recipientIDs := model.GetWhisperRecipientIDs(msg.ID)
		if len(recipientIDs) > 0 {
			recipients = append(recipients, recipientIDs...)
		}
		recipients = lo.Uniq(recipients)
		ctx.BroadcastEventInChannelToUsers(data.ChannelID, recipients, ev)
	} else {
		ctx.BroadcastEventInChannel(data.ChannelID, ev)
		ctx.BroadcastEventInChannelForBot(data.ChannelID, ev)
	}

	if historyResponse != nil {
		return historyResponse, nil
	}
	return &struct {
		MessageID    string  `json:"message_id"`
		ChannelID    string  `json:"channel_id"`
		DisplayOrder float64 `json:"display_order"`
		Reset        bool    `json:"reset,omitempty"`
		DraftVersion int64   `json:"draft_version,omitempty"`
	}{
		MessageID:    msg.ID,
		ChannelID:    data.ChannelID,
		DisplayOrder: msg.DisplayOrder,
		Reset:        reset,
		DraftVersion: draftVersion,
	}, nil
}

func apiMessageReorderBatch(ctx *ChatContext, data *struct {
	ChannelID        string           `json:"channel_id"`
	MessageIDs       []string         `json:"message_ids"`
	ClientOpID       string           `json:"client_op_id"`
	ExpectedVersions map[string]int64 `json:"expected_versions"`
}) (any, error) {
	opHash, replay, replayErr := service.MessageOperationReplay(ctx.User.ID, data.ClientOpID, "message.reorder.batch", data)
	if replayErr != nil {
		return nil, replayErr
	}
	if replay != nil {
		return replay, nil
	}
	channelID := strings.TrimSpace(data.ChannelID)
	if channelID == "" {
		return nil, fmt.Errorf("channel_id 不能为空")
	}
	ids := lo.Uniq(collectMessageIDs(data.MessageIDs))
	if len(ids) > 200 {
		return nil, fmt.Errorf("TOO_LARGE: 每次最多排序 200 条消息")
	}
	if err := service.ValidateMessageExpectedVersions(ids, data.ExpectedVersions); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("message_ids 不能为空")
	}

	channel, err := model.ChannelGet(channelID)
	if err != nil {
		return nil, err
	}
	if channel.ID == "" || isDeletedDiscussionChannel(channel) {
		return nil, fmt.Errorf("频道不存在")
	}
	db := model.GetDB()

	var permissionMessages []model.MessageModel
	if err := db.Where("channel_id = ? AND id IN ? AND is_deleted = ?", channelID, ids, false).
		Select("id, user_id").
		Order("display_order asc").
		Order("created_at asc").
		Order("id asc").
		Find(&permissionMessages).Error; err != nil {
		return nil, err
	}
	if len(permissionMessages) != len(ids) {
		return nil, fmt.Errorf("未找到可调整顺序的消息或无权限操作")
	}
	allSelfOwned := true
	for _, msg := range permissionMessages {
		if msg.UserID != ctx.User.ID {
			allSelfOwned = false
			break
		}
	}
	if !allSelfOwned && !canReorderAllMessages(ctx.User.ID, channel) {
		return nil, fmt.Errorf("您没有权限调整选中消息的位置")
	}

	type reorderResult struct {
		message model.MessageModel
	}
	results := make([]reorderResult, 0, len(ids))
	err = db.Transaction(func(tx *gorm.DB) error {
		var messages []model.MessageModel
		q := tx.Preload("User", func(db *gorm.DB) *gorm.DB {
			return db.Select("id, username, nickname, avatar, is_bot")
		}).Preload("Member", func(db *gorm.DB) *gorm.DB {
			return db.Select("id, nickname, channel_id, user_id")
		}).Where("channel_id = ? AND id IN ? AND is_deleted = ?", channelID, ids, false)
		if err := q.Order("display_order asc").Order("created_at asc").Order("id asc").Find(&messages).Error; err != nil {
			return err
		}
		if len(messages) != len(ids) {
			return fmt.Errorf("未找到可调整顺序的消息或无权限操作")
		}
		if allSelfOwned {
			for _, msg := range messages {
				if msg.UserID != ctx.User.ID {
					return fmt.Errorf("未找到可调整顺序的消息或无权限操作")
				}
			}
		}

		var maxOrder float64
		if err := tx.Model(&model.MessageModel{}).
			Where("channel_id = ? AND is_deleted = ?", channelID, false).
			Select("COALESCE(MAX(display_order), 0)").
			Scan(&maxOrder).Error; err != nil {
			return err
		}

		nextOrder := maxOrder
		for _, msg := range messages {
			nextOrder += displayOrderGap
			var expected *int64
			if data.ExpectedVersions != nil {
				v := data.ExpectedVersions[msg.ID]
				expected = &v
			}
			if err := model.MessageUpdateTx(tx, msg.ID, expected, map[string]any{"display_order": nextOrder}); err != nil {
				return err
			}
			if err := tx.Where("id = ?", msg.ID).Take(&msg).Error; err != nil {
				return err
			}
			results = append(results, reorderResult{message: msg})
		}
		return service.RecordMessageOperation(tx, ctx.User.ID, data.ClientOpID, opHash, map[string]any{"message_ids": ids})
	})
	if err != nil {
		return nil, err
	}

	channelData := channel.ToProtocolType()
	operatorData := ctx.User.ToProtocolType()
	for _, result := range results {
		msg := result.message
		if msg.WhisperTo != "" && msg.WhisperTarget == nil {
			msg.WhisperTarget = loadWhisperTargetForChannel(channelID, msg.WhisperTo)
		}
		if msg.IsWhisper {
			msg.WhisperTargets = loadWhisperTargetsForMessage(channelID, msg.ID, msg.WhisperTarget)
		}
		messageData := buildProtocolMessage(&msg, channelData)
		ev := &protocol.Event{
			Type:     protocol.EventMessageReordered,
			Message:  messageData,
			Channel:  channelData,
			User:     operatorData,
			Operator: operatorData,
			Reorder: &protocol.MessageReorder{
				MessageID:    msg.ID,
				ChannelID:    channelID,
				DisplayOrder: msg.DisplayOrder,
				ClientOpID:   data.ClientOpID,
			},
		}
		if msg.IsWhisper {
			recipients := []string{ctx.User.ID}
			if msg.WhisperTo != "" {
				recipients = append(recipients, msg.WhisperTo)
			}
			recipientIDs := model.GetWhisperRecipientIDs(msg.ID)
			if len(recipientIDs) > 0 {
				recipients = append(recipients, recipientIDs...)
			}
			recipients = lo.Uniq(recipients)
			ctx.BroadcastEventInChannelToUsers(channelID, recipients, ev)
		} else {
			ctx.BroadcastEventInChannel(channelID, ev)
			ctx.BroadcastEventInChannelForBot(channelID, ev)
		}
	}

	return &struct {
		MessageIDs []string `json:"message_ids"`
	}{MessageIDs: ids}, nil
}

type messageRelocateGroup struct {
	MessageIDs      []string `json:"message_ids"`
	TargetMessageID string   `json:"target_message_id"`
}

// normalizeMessageRelocateGroups 把单组参数与 groups 统一成分组列表：
// 各组消息互不重叠、非空目标互不相同且不在任何组内；空目标仅用于 LOG 元素落点。
// 组内顺序在执行时按当前显示顺序确定。
func normalizeMessageRelocateGroups(messageIDs []string, targetMessageID string, groups []messageRelocateGroup, allowAnchorOnly bool) ([]messageRelocateGroup, []string, error) {
	if len(groups) > 0 {
		if len(collectMessageIDs(messageIDs)) > 0 || strings.TrimSpace(targetMessageID) != "" {
			return nil, nil, fmt.Errorf("groups 不能与 message_ids/target_message_id 同时使用")
		}
	} else {
		groups = []messageRelocateGroup{{MessageIDs: messageIDs, TargetMessageID: targetMessageID}}
	}
	normalized := make([]messageRelocateGroup, 0, len(groups))
	ids := []string{}
	seen := map[string]struct{}{}
	targets := map[string]struct{}{}
	for _, group := range groups {
		groupIDs := lo.Uniq(collectMessageIDs(group.MessageIDs))
		if len(groupIDs) == 0 {
			return nil, nil, fmt.Errorf("message_ids 不能为空")
		}
		target := strings.TrimSpace(group.TargetMessageID)
		if target == "" && !allowAnchorOnly {
			return nil, nil, fmt.Errorf("target_message_id 不能为空")
		}
		if target != "" {
			if _, ok := targets[target]; ok {
				return nil, nil, fmt.Errorf("多个分组不能使用同一目标消息")
			}
			targets[target] = struct{}{}
		}
		for _, id := range groupIDs {
			if _, ok := seen[id]; ok {
				return nil, nil, fmt.Errorf("同一消息不能出现在多个分组中")
			}
			seen[id] = struct{}{}
			ids = append(ids, id)
		}
		normalized = append(normalized, messageRelocateGroup{MessageIDs: groupIDs, TargetMessageID: target})
	}
	for target := range targets {
		if _, ok := seen[target]; ok {
			return nil, nil, fmt.Errorf("不能定位到已选消息内部")
		}
	}
	return normalized, ids, nil
}

// apiMessageRelocateBatch 在一个事务中把一组或多组消息移动到各自目标消息之后（placement=after，默认）
// 或之前（placement=before），每组保持原有相对顺序；任一校验失败则整体不生效。
type messageRelocateBatchRequest struct {
	ChannelID        string                          `json:"channel_id"`
	MessageIDs       []string                        `json:"message_ids"`
	TargetMessageID  string                          `json:"target_message_id"`
	Placement        string                          `json:"placement"`
	Groups           []messageRelocateGroup          `json:"groups"`
	ClientOpID       string                          `json:"client_op_id"`
	ExpectedVersions map[string]int64                `json:"expected_versions"`
	LogDraft         *service.LogMessageReorderDraft `json:"log_draft,omitempty"`
}

func apiMessageRelocateBatch(ctx *ChatContext, data *messageRelocateBatchRequest) (any, error) {
	opHash, replay, replayErr := service.MessageOperationReplay(ctx.User.ID, data.ClientOpID, "message.relocate.batch", data)
	if replayErr != nil {
		return nil, replayErr
	}
	if replay != nil {
		return replay, nil
	}
	channelID := strings.TrimSpace(data.ChannelID)
	if channelID == "" {
		return nil, fmt.Errorf("channel_id 不能为空")
	}
	groups, ids, err := normalizeMessageRelocateGroups(data.MessageIDs, data.TargetMessageID, data.Groups, data.LogDraft != nil)
	if err != nil {
		return nil, err
	}
	anchorOnly := lo.EveryBy(groups, func(group messageRelocateGroup) bool { return group.TargetMessageID == "" })
	if len(ids) > 200 {
		return nil, fmt.Errorf("TOO_LARGE: 每次最多移动 200 条消息")
	}
	if data.LogDraft != nil {
		// Merged LOG sections only reorder inside one channel; say so before generic lookups fail.
		targets := lo.Map(groups, func(group messageRelocateGroup, _ int) string { return group.TargetMessageID })
		if err := service.CheckLogReorderTargetsSameChannel(channelID, append(targets, ids...)...); err != nil {
			return nil, err
		}
	}
	if err := service.ValidateMessageExpectedVersions(ids, data.ExpectedVersions); err != nil {
		return nil, err
	}
	targetMessageID := groups[0].TargetMessageID
	placement := strings.TrimSpace(data.Placement)
	if placement == "" {
		placement = "after"
	}
	if placement != "after" && placement != "before" {
		return nil, fmt.Errorf("placement 仅支持 after 或 before")
	}

	channel, err := model.ChannelGet(channelID)
	if err != nil {
		return nil, err
	}
	if channel.ID == "" || isDeletedDiscussionChannel(channel) {
		return nil, fmt.Errorf("频道不存在")
	}
	db := model.GetDB()

	var permissionMessages []model.MessageModel
	if err := db.Where("channel_id = ? AND id IN ? AND is_deleted = ?", channelID, ids, false).
		Select("id, user_id").
		Order("display_order asc").
		Order("created_at asc").
		Order("id asc").
		Find(&permissionMessages).Error; err != nil {
		return nil, err
	}
	if len(permissionMessages) != len(ids) {
		return nil, fmt.Errorf("未找到可调整顺序的消息或无权限操作")
	}
	allSelfOwned := true
	for _, msg := range permissionMessages {
		if msg.UserID != ctx.User.ID {
			allSelfOwned = false
			break
		}
	}
	if !allSelfOwned && !canReorderAllMessages(ctx.User.ID, channel) {
		return nil, fmt.Errorf("您没有权限调整选中消息的位置")
	}

	type reorderResult struct {
		message  model.MessageModel
		targetID string
	}
	targetIDs := lo.Map(groups, func(group messageRelocateGroup, _ int) string { return group.TargetMessageID })
	var commit *service.LogMessageReorderCommit
	var historyCheck func(*gorm.DB, []string) (service.LogSection, error)
	if data.LogDraft != nil {
		if (len(groups) != 1 && !data.LogDraft.VisualStep) || data.ExpectedVersions == nil || data.ClientOpID == "" {
			return nil, fmt.Errorf("INVALID_INPUT: 批量元素落点需要消息版本和操作 ID")
		}
		commit, err = service.PrepareLogMessagesReorder(ctx.User.ID, channelID, ids, *data.LogDraft)
		if err != nil {
			return nil, err
		}
		if data.LogDraft.History != nil {
			historyCheck, err = service.PrepareLogReorderHistory(ctx.User.ID, channelID, data.LogDraft.ProjectID, data.LogDraft.SectionID)
			if err != nil {
				return nil, err
			}
		}
	}
	results := make([]reorderResult, 0, len(ids))
	reset := false
	var historyResponse map[string]any
	err = service.RunLogReorderTransaction(db, channelID, ids, historyCheck != nil, func(tx *gorm.DB, allowRebalance bool) error {
		var history *service.LogReorderHistory
		if historyCheck != nil {
			var err error
			history, err = service.CaptureLogReorderHistory(tx, ctx.User.ID, data.ClientOpID, channelID, *data.LogDraft, commit, ids, targetIDs, historyCheck)
			if err != nil {
				return err
			}
		}
		loadMessages := func() ([]model.MessageModel, error) {
			var messages []model.MessageModel
			q := tx.Preload("User", func(db *gorm.DB) *gorm.DB {
				return db.Select("id, username, nickname, avatar, is_bot")
			}).Preload("Member", func(db *gorm.DB) *gorm.DB {
				return db.Select("id, nickname, channel_id, user_id")
			}).Where("channel_id = ? AND is_deleted = ?", channelID, false)
			if anchorOnly {
				q = q.Where("id IN ?", ids)
			}
			if err := q.Order("display_order asc").Order("created_at asc").Order("id asc").Find(&messages).Error; err != nil {
				return nil, err
			}
			return messages, nil
		}

		assignOrders := func(messages []model.MessageModel) error {
			groupOf := map[string]int{}
			for gi, group := range groups {
				for _, id := range group.MessageIDs {
					groupOf[id] = gi
				}
			}
			selected := make([][]model.MessageModel, len(groups))
			remaining := make([]model.MessageModel, 0, len(messages))
			count := 0
			for _, msg := range messages {
				if gi, ok := groupOf[msg.ID]; ok {
					selected[gi] = append(selected[gi], msg)
					count++
					if groups[gi].TargetMessageID == "" {
						remaining = append(remaining, msg)
					}
				} else {
					remaining = append(remaining, msg)
				}
			}
			if count != len(ids) {
				return fmt.Errorf("未找到可调整顺序的消息或无权限操作")
			}
			remainingIndex := make(map[string]int, len(remaining))
			for i, msg := range remaining {
				remainingIndex[msg.ID] = i
			}

			// 每组插入到 remaining 中的一个空隙：after 为目标与其后一条之间，before 为目标与其前一条之间；
			// 各组目标互不相同且放置方向一致，因此空隙互不重叠。
			type slot struct {
				lower, upper       float64
				hasLower, hasUpper bool
			}
			slots := make([]slot, len(groups))
			for gi, group := range groups {
				if group.TargetMessageID == "" {
					continue
				}
				targetIndex, ok := remainingIndex[group.TargetMessageID]
				if !ok {
					return fmt.Errorf("目标消息已不可用，请重新选择")
				}
				gap := targetIndex
				if placement == "before" {
					gap = targetIndex - 1
				}
				var s slot
				if gap >= 0 {
					s.lower, s.hasLower = remaining[gap].DisplayOrder, true
				}
				if gap+1 < len(remaining) {
					s.upper, s.hasUpper = remaining[gap+1].DisplayOrder, true
				}
				if s.hasLower && s.hasUpper && !hasDisplayOrderSpace(s.lower, s.upper, len(selected[gi])) {
					if !allowRebalance {
						return service.ErrLogReorderNeedsRebalance
					}
					if err := model.RebalanceChannelDisplayOrderTx(tx, channelID); err != nil {
						return err
					}
					reset = true
					return fmt.Errorf("__sealchat_retry_relocate__")
				}
				slots[gi] = s
			}

			updated := make([]reorderResult, 0, len(ids))
			for gi, group := range groups {
				if group.TargetMessageID == "" {
					for _, msg := range selected[gi] {
						updated = append(updated, reorderResult{message: msg})
					}
					continue
				}
				s := slots[gi]
				n := float64(len(selected[gi]) + 1)
				lower := s.lower
				step := displayOrderGap
				switch {
				case s.hasLower && s.hasUpper:
					step = (s.upper - s.lower) / n
				case s.hasUpper:
					lower = s.upper - displayOrderGap
					step = displayOrderGap / n
				}
				nextOrder := lower
				for _, msg := range selected[gi] {
					nextOrder += step
					if err := tx.Model(&model.MessageModel{}).
						Where("id = ?", msg.ID).
						UpdateColumn("display_order", nextOrder).Error; err != nil {
						return err
					}
					msg.DisplayOrder = nextOrder
					if err := tx.Select("version").Where("id = ?", msg.ID).Take(&msg).Error; err != nil {
						return err
					}
					updated = append(updated, reorderResult{message: msg, targetID: group.TargetMessageID})
				}
			}
			results = updated
			return nil
		}

		for _, id := range ids {
			var expected *int64
			if data.ExpectedVersions != nil {
				v := data.ExpectedVersions[id]
				expected = &v
			}
			if err := model.MessageUpdateTx(tx, id, expected, map[string]any{"updated_at": time.Now()}); err != nil {
				return err
			}
		}
		messages, loadErr := loadMessages()
		if loadErr != nil {
			return loadErr
		}
		assignErr := assignOrders(messages)
		if assignErr != nil && assignErr.Error() == "__sealchat_retry_relocate__" {
			messages, loadErr = loadMessages()
			if loadErr != nil {
				return loadErr
			}
			assignErr = assignOrders(messages)
		}
		if assignErr != nil {
			return assignErr
		}
		record := map[string]any{"message_ids": ids, "target_message_id": targetMessageID}
		if commit != nil {
			if err := commit.Apply(tx); err != nil {
				return err
			}
			record["draft_version"] = commit.DraftVersion()
		}
		if len(data.Groups) > 0 {
			record["target_message_ids"] = targetIDs
		}
		if placement != "after" {
			record["placement"] = placement
		}
		if history != nil {
			if err := history.Finish(tx, data.ClientOpID, record); err != nil {
				return err
			}
			historyResponse = record
		}
		return history.Record(tx, ctx.User.ID, data.ClientOpID, opHash, record)
	})
	if err != nil {
		if historyCheck != nil {
			if replay := service.ReplayCommittedMessageOperation(ctx.User.ID, data.ClientOpID, opHash); replay != nil {
				return replay, nil
			}
		}
		return nil, err
	}

	if reset {
		broadcastDisplayOrderReset(ctx, channelID)
	}
	if commit != nil && commit.DraftVersion() != data.LogDraft.ExpectedVersion {
		notifyLogDraftChange(ctx, data.LogDraft.ProjectID, commit.DraftVersion())
	}
	channelData := channel.ToProtocolType()
	operatorData := ctx.User.ToProtocolType()
	for _, result := range results {
		msg := result.message
		if msg.WhisperTo != "" && msg.WhisperTarget == nil {
			msg.WhisperTarget = loadWhisperTargetForChannel(channelID, msg.WhisperTo)
		}
		if msg.IsWhisper {
			msg.WhisperTargets = loadWhisperTargetsForMessage(channelID, msg.ID, msg.WhisperTarget)
		}
		messageData := buildProtocolMessage(&msg, channelData)
		reorder := &protocol.MessageReorder{
			MessageID:    msg.ID,
			ChannelID:    channelID,
			DisplayOrder: msg.DisplayOrder,
			ClientOpID:   data.ClientOpID,
		}
		if placement == "before" {
			reorder.BeforeID = result.targetID
		} else {
			reorder.AfterID = result.targetID
		}
		ev := &protocol.Event{
			Type:     protocol.EventMessageReordered,
			Message:  messageData,
			Channel:  channelData,
			User:     operatorData,
			Operator: operatorData,
			Reorder:  reorder,
		}
		if msg.IsWhisper {
			recipients := []string{ctx.User.ID}
			if msg.WhisperTo != "" {
				recipients = append(recipients, msg.WhisperTo)
			}
			recipientIDs := model.GetWhisperRecipientIDs(msg.ID)
			if len(recipientIDs) > 0 {
				recipients = append(recipients, recipientIDs...)
			}
			recipients = lo.Uniq(recipients)
			ctx.BroadcastEventInChannelToUsers(channelID, recipients, ev)
		} else {
			ctx.BroadcastEventInChannel(channelID, ev)
			ctx.BroadcastEventInChannelForBot(channelID, ev)
		}
	}

	if historyResponse != nil {
		return historyResponse, nil
	}
	response := struct {
		MessageIDs       []string `json:"message_ids"`
		TargetMessageID  string   `json:"target_message_id"`
		TargetMessageIDs []string `json:"target_message_ids,omitempty"`
		Placement        string   `json:"placement,omitempty"`
		DraftVersion     int64    `json:"draft_version,omitempty"`
	}{
		MessageIDs:      ids,
		TargetMessageID: targetMessageID,
	}
	if len(data.Groups) > 0 {
		response.TargetMessageIDs = targetIDs
	}
	if commit != nil {
		response.DraftVersion = commit.DraftVersion()
	}
	if placement != "after" {
		response.Placement = placement
	}
	return &response, nil
}

func apiLogMessageReorderRestore(ctx *ChatContext, data *service.LogReorderRestoreRequest) (any, error) {
	channel, err := model.ChannelGet(data.ChannelID)
	if err != nil {
		return nil, err
	}
	result, err := service.RestoreLogMessageReorder(ctx.User.ID, *data, canReorderAllMessages(ctx.User.ID, channel), hasDisplayOrderSpace, displayOrderGap)
	if err != nil {
		return nil, err
	}
	if committed, ok := result.(map[string]any); ok {
		if committed["reordered"] == true {
			broadcastDisplayOrderReset(ctx, data.ChannelID)
			_ = service.SyncBattleReportOrderFromDisplayMessage(data.ChannelID)
		}
		if version, ok := committed["draft_version"].(int64); ok && version != data.ExpectedVersion {
			notifyLogDraftChange(ctx, data.ProjectID, version)
		}
	}
	return result, nil
}

func apiMessageEditHistory(ctx *ChatContext, data *struct {
	ChannelID string `json:"channel_id"`
	MessageID string `json:"message_id"`
}) (any, error) {
	channelId := data.ChannelID
	if len(channelId) < 30 {
		if !pm.CanWithChannelRole(ctx.User.ID, channelId, pm.PermFuncChannelRead, pm.PermFuncChannelReadAll) {
			return nil, nil
		}
	} else {
		fr, _ := model.FriendRelationGetByID(channelId)
		if fr.ID == "" {
			return nil, nil
		}
	}

	var histories []model.MessageEditHistoryModel
	var visibleMessage model.MessageModel
	if !service.CanReadChannelByUserId(ctx.User.ID, channelId) {
		return nil, fmt.Errorf("PERMISSION_DENIED")
	}
	if err := service.ApplyWhisperVisibilityFilter(model.GetDB().Where("id = ? AND channel_id = ? AND is_deleted = ?", data.MessageID, channelId, false), ctx.User.ID, channelId).Take(&visibleMessage).Error; err != nil {
		return nil, fmt.Errorf("NOT_FOUND")
	}
	if err := model.GetDB().Where("message_id = ? AND channel_id = ?", data.MessageID, channelId).Order("created_at asc").Limit(1000).Find(&histories).Error; err != nil {
		return nil, err
	}

	userIDs := make([]string, 0, len(histories))
	for _, h := range histories {
		userIDs = append(userIDs, h.EditorID)
	}
	userIDs = lo.Uniq(userIDs)

	id2User := map[string]*model.UserModel{}
	if len(userIDs) > 0 {
		var users []*model.UserModel
		model.GetDB().Where("id in ?", userIDs).Find(&users)
		for _, u := range users {
			id2User[u.ID] = u
		}
	}

	type historyItem struct {
		PrevContent    string         `json:"prev_content"`
		EditedAt       int64          `json:"edited_at"`
		Editor         *protocol.User `json:"editor"`
		BeforeSnapshot string         `json:"before_snapshot,omitempty"`
		AfterSnapshot  string         `json:"after_snapshot,omitempty"`
		MutationJobID  string         `json:"mutation_job_id,omitempty"`
	}

	var resp []historyItem
	for _, h := range histories {
		var editor *protocol.User
		if u, ok := id2User[h.EditorID]; ok {
			editor = u.ToProtocolType()
		}
		resp = append(resp, historyItem{
			PrevContent:    h.PrevContent,
			EditedAt:       h.CreatedAt.UnixMilli(),
			Editor:         editor,
			BeforeSnapshot: h.BeforeSnapshot, AfterSnapshot: h.AfterSnapshot, MutationJobID: h.MutationJobID,
		})
	}

	return &struct {
		History []historyItem `json:"history"`
	}{History: resp}, nil
}

func normalizeTypingState(raw string, enabled *bool) protocol.TypingState {
	state := strings.ToLower(strings.TrimSpace(raw))
	switch state {
	case string(protocol.TypingStateContent), string(protocol.TypingStateOn):
		return protocol.TypingStateContent
	case string(protocol.TypingStateSilent):
		return protocol.TypingStateSilent
	case string(protocol.TypingStateIndicator), string(protocol.TypingStateOff):
		return protocol.TypingStateIndicator
	}
	if enabled != nil {
		if *enabled {
			return protocol.TypingStateContent
		}
		return protocol.TypingStateIndicator
	}
	return protocol.TypingStateIndicator
}

func normalizeIcMode(raw string) string {
	mode := strings.ToLower(strings.TrimSpace(raw))
	if mode == "ooc" {
		return "ooc"
	}
	return "ic"
}

const (
	typingDraftIDMaxLength   = 64
	typingDraftMaxDurationMs = int64(24 * 60 * 60 * 1000)
)

// normalizeTypingDraftID 只接受短的 URL 安全标识；非法值按旧客户端处理（不关联草稿）。
func normalizeTypingDraftID(raw string) string {
	value := strings.TrimSpace(raw)
	if value == "" || len(value) > typingDraftIDMaxLength {
		return ""
	}
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			continue
		}
		return ""
	}
	return value
}

// resolveTypingDraftStartedAt 把客户端声明的草稿时长换算为服务端时间基准的输入起点，
// 与 message.create 的 typing_duration_ms 使用同一换算方式。同一草稿只换算一次，
// 避免网络抖动让预览位置来回跳动；未声明时长或时长越界时返回 0（不提供起点）。
func resolveTypingDraftStartedAt(prevDraftID string, prevStartedAt int64, draftID string, elapsedMs *int64, nowMs int64) int64 {
	if elapsedMs == nil || *elapsedMs < 0 || *elapsedMs > typingDraftMaxDurationMs {
		return 0
	}
	if draftID != "" && draftID == prevDraftID && prevStartedAt > 0 {
		return prevStartedAt
	}
	startedAt := nowMs - *elapsedMs
	if startedAt <= 0 {
		return 1
	}
	return startedAt
}

const (
	typingPlacementModeAuto       = "auto"
	typingPlacementModeBefore     = "before"
	typingPlacementModeAfter      = "after"
	typingPlacementMessageIDLimit = 128
)

type typingPlacementRequest struct {
	Mode      string `json:"mode"`
	MessageID string `json:"message_id"`
}

// typingPlacementState 是校验后的草稿落位。Mode 为空表示旧客户端未提供字段（不广播 placement）；
// anchor 仅在 before/after 时存在，用于按接收者判断锚点可见性。
type typingPlacementState struct {
	Mode      string
	MessageID string
	anchor    *model.MessageModel
}

// resolveTypingPlacement 校验草稿落位的结构、锚点所属频道与发送者的访问权限。
// 结构非法或锚点不可用时降级为明确的 auto，避免接收端残留旧的手动位置。
func resolveTypingPlacement(userID, channelID string, raw *typingPlacementRequest) typingPlacementState {
	if raw == nil {
		return typingPlacementState{}
	}
	mode := strings.ToLower(strings.TrimSpace(raw.Mode))
	messageID := strings.TrimSpace(raw.MessageID)
	if mode != typingPlacementModeBefore && mode != typingPlacementModeAfter {
		return typingPlacementState{Mode: typingPlacementModeAuto}
	}
	if messageID == "" || len(messageID) > typingPlacementMessageIDLimit {
		return typingPlacementState{Mode: typingPlacementModeAuto}
	}
	var anchor model.MessageModel
	err := model.GetDB().
		Select("id, channel_id, user_id, is_whisper, whisper_to, is_deleted").
		Where("id = ? AND channel_id = ? AND is_deleted = ?", messageID, channelID, false).
		Limit(1).
		Find(&anchor).Error
	if err != nil || anchor.ID == "" || !canUserAccessWhisperMessage(userID, channelID, &anchor) {
		return typingPlacementState{Mode: typingPlacementModeAuto}
	}
	return typingPlacementState{Mode: mode, MessageID: anchor.ID, anchor: &anchor}
}

func (p typingPlacementState) toProtocol() *protocol.TypingPlacement {
	if p.Mode == "" {
		return nil
	}
	return &protocol.TypingPlacement{Mode: p.Mode, MessageID: p.MessageID}
}

// visibilityFilter 返回判断接收者能否看到锚点的函数；锚点公开（或无锚点）时返回 nil。
func (p typingPlacementState) visibilityFilter(channelID string) func(userID string) bool {
	if p.anchor == nil || !p.anchor.IsWhisper {
		return nil
	}
	allowed := map[string]bool{}
	for _, id := range append(model.GetWhisperRecipientIDs(p.anchor.ID), p.anchor.UserID, p.anchor.WhisperTo) {
		if id = strings.TrimSpace(id); id != "" {
			allowed[id] = true
		}
	}
	return func(userID string) bool {
		if visible, ok := allowed[userID]; ok {
			return visible
		}
		visible := canUserReadAllWhispersInChannel(userID, channelID)
		allowed[userID] = visible
		return visible
	}
}

// withoutTypingPlacement 复制事件并去掉锚点，看不到锚点的接收者按旧协议降级展示。
func withoutTypingPlacement(event *protocol.Event) *protocol.Event {
	hidden := *event
	if event.Typing != nil {
		typing := *event.Typing
		typing.Placement = nil
		hidden.Typing = &typing
	}
	return &hidden
}

func apiMessageTyping(ctx *ChatContext, data *struct {
	ChannelID         string   `json:"channel_id"`
	State             string   `json:"state"`
	Content           string   `json:"content"`
	MessageID         string   `json:"message_id"`
	Mode              string   `json:"mode"`
	Enabled           *bool    `json:"enabled"`
	IdentityID        string   `json:"identity_id"`
	IdentityVariantID string   `json:"identity_variant_id"`
	WhisperTo         string   `json:"whisper_to"`
	ICModeSnake       string   `json:"ic_mode"`
	ICModeCamel       string   `json:"icMode"`
	OrderKey          *float64 `json:"order_key"`
	DraftID           string   `json:"draft_id"`
	DraftElapsedMs    *int64   `json:"draft_elapsed_ms"`
	// Placement 由新客户端在每次输入更新时携带；缺失按旧客户端处理，不沿用连接上的旧位置。
	Placement *typingPlacementRequest `json:"placement"`
}) (any, error) {
	channelId := data.ChannelID
	var privateOtherUser string
	if len(channelId) < 30 {
		if !pm.CanWithChannelRole(ctx.User.ID, channelId, pm.PermFuncChannelRead, pm.PermFuncChannelReadAll) {
			return nil, nil
		}
	} else {
		fr, _ := model.FriendRelationGetByID(channelId)
		if fr.ID == "" {
			return nil, nil
		}
		privateOtherUser = fr.UserID1
		if fr.UserID1 == ctx.User.ID {
			privateOtherUser = fr.UserID2
		}
	}

	if ctx.ConnInfo == nil || ctx.ConnInfo.ChannelId != channelId {
		return &struct {
			Success bool `json:"success"`
		}{Success: false}, nil
	}

	// 富文本 JSON 不截断，否则会破坏 JSON 结构导致无法渲染
	if !service.LooksLikeTipTapJSON(data.Content) {
		runes := []rune(data.Content)
		if len(runes) > 3000 {
			data.Content = string(runes[:3000])
		}
	}

	now := time.Now().UnixMilli()
	const typingThrottleGap int64 = 250

	state := normalizeTypingState(data.State, data.Enabled)
	rawIcMode := data.ICModeSnake
	if rawIcMode == "" {
		rawIcMode = data.ICModeCamel
	}
	typingTone := normalizeIcMode(rawIcMode)

	isActive := state != protocol.TypingStateSilent

	var broadcastOrderKey float64
	if data.OrderKey != nil && *data.OrderKey > 0 {
		broadcastOrderKey = *data.OrderKey
	}
	draftID := normalizeTypingDraftID(data.DraftID)
	var placement typingPlacementState
	if isActive {
		placement = resolveTypingPlacement(ctx.User.ID, channelId, data.Placement)
		draftStartedAt := resolveTypingDraftStartedAt(
			ctx.ConnInfo.TypingDraftID,
			ctx.ConnInfo.TypingStartedAt,
			draftID,
			data.DraftElapsedMs,
			now,
		)
		if ctx.ConnInfo.TypingEnabled &&
			ctx.ConnInfo.TypingState == state &&
			now-ctx.ConnInfo.TypingUpdatedAt < typingThrottleGap &&
			ctx.ConnInfo.TypingContent == data.Content &&
			ctx.ConnInfo.TypingWhisperTo == data.WhisperTo &&
			ctx.ConnInfo.TypingIcMode == typingTone &&
			ctx.ConnInfo.TypingIdentityID == data.IdentityID &&
			ctx.ConnInfo.TypingIdentityVariantID == data.IdentityVariantID &&
			ctx.ConnInfo.TypingDraftID == draftID &&
			ctx.ConnInfo.TypingStartedAt == draftStartedAt &&
			ctx.ConnInfo.TypingPlacementMode == placement.Mode &&
			ctx.ConnInfo.TypingPlacementMessageID == placement.MessageID &&
			(broadcastOrderKey == 0 || ctx.ConnInfo.TypingOrderKey == broadcastOrderKey) {
			return &struct {
				Success bool `json:"success"`
			}{Success: true}, nil
		}
		ctx.ConnInfo.TypingEnabled = true
		ctx.ConnInfo.TypingState = state
		ctx.ConnInfo.TypingContent = data.Content
		ctx.ConnInfo.TypingWhisperTo = data.WhisperTo
		ctx.ConnInfo.TypingUpdatedAt = now
		ctx.ConnInfo.TypingIcMode = typingTone
		ctx.ConnInfo.TypingIdentityID = data.IdentityID
		ctx.ConnInfo.TypingIdentityVariantID = data.IdentityVariantID
		ctx.ConnInfo.TypingDraftID = draftID
		ctx.ConnInfo.TypingStartedAt = draftStartedAt
		ctx.ConnInfo.TypingPlacementMode = placement.Mode
		ctx.ConnInfo.TypingPlacementMessageID = placement.MessageID
		if broadcastOrderKey > 0 {
			ctx.ConnInfo.TypingOrderKey = broadcastOrderKey
		}
	} else {
		// 停止事件携带被结束的草稿，接收端据此忽略迟到的旧草稿，不误删新草稿。
		if draftID == "" {
			draftID = ctx.ConnInfo.TypingDraftID
		}
		ctx.ConnInfo.TypingEnabled = false
		ctx.ConnInfo.TypingState = protocol.TypingStateSilent
		ctx.ConnInfo.TypingContent = ""
		ctx.ConnInfo.TypingWhisperTo = ""
		ctx.ConnInfo.TypingUpdatedAt = 0
		ctx.ConnInfo.TypingIcMode = "ic"
		ctx.ConnInfo.TypingIdentityID = ""
		ctx.ConnInfo.TypingIdentityVariantID = ""
		ctx.ConnInfo.TypingOrderKey = 0
		ctx.ConnInfo.TypingDraftID = ""
		ctx.ConnInfo.TypingStartedAt = 0
		ctx.ConnInfo.TypingPlacementMode = ""
		ctx.ConnInfo.TypingPlacementMessageID = ""
	}

	channel, _ := model.ChannelGet(channelId)
	if channel.ID == "" {
		return nil, nil
	}
	channelData := channel.ToProtocolType()
	member, _ := model.MemberGetByUserIDAndChannelID(ctx.User.ID, channelId, ctx.User.Nickname)

	var whisperUser *model.UserModel
	if data.WhisperTo != "" {
		if data.WhisperTo == ctx.User.ID {
			return nil, nil
		}
		if len(channelId) < 30 {
			mem, _ := model.MemberGetByUserIDAndChannelIDBase(data.WhisperTo, channelId, "", false)
			if mem == nil {
				return nil, nil
			}
		} else if data.WhisperTo != privateOtherUser {
			return nil, nil
		}
		whisperUser = model.UserGet(data.WhisperTo)
		if whisperUser == nil {
			return nil, nil
		}
	}

	content := data.Content
	if state == protocol.TypingStateIndicator {
		content = ""
	}

	if broadcastOrderKey == 0 {
		broadcastOrderKey = ctx.ConnInfo.TypingOrderKey
	}
	event := &protocol.Event{
		Type:    protocol.EventTypingPreview,
		Channel: channelData,
		User:    ctx.User.ToProtocolType(),
		Typing: &protocol.TypingPreview{
			State:     state,
			Enabled:   state != protocol.TypingStateSilent,
			Content:   content,
			Mode:      data.Mode,
			MessageID: data.MessageID,
		},
	}
	event.Typing.ICMode = typingTone
	event.Typing.Tone = typingTone
	if member != nil {
		event.Member = member.ToProtocolType()
	}
	if broadcastOrderKey > 0 {
		event.Typing.OrderKey = broadcastOrderKey
	}
	event.Typing.DraftID = draftID
	if isActive && ctx.ConnInfo.TypingStartedAt > 0 {
		event.Typing.StartedAt = ctx.ConnInfo.TypingStartedAt
	}
	event.Typing.Placement = placement.toProtocol()
	if data.IdentityID != "" {
		identity, _ := model.ChannelIdentityGetByID(data.IdentityID)
		if identity != nil && identity.ChannelID == channelId && identity.UserID == ctx.User.ID {
			variant, err := service.ChannelIdentityVariantValidateMessageVariant(ctx.User.ID, channelId, identity, data.IdentityVariantID)
			if err != nil {
				return nil, err
			}
			appearance := service.ResolveChannelIdentityAppearance(identity, variant)
			resolvedIdentityProto := identity.ToProtocolType()
			if resolvedIdentityProto != nil && appearance != nil {
				resolvedIdentityProto.DisplayName = appearance.DisplayName
				resolvedIdentityProto.Color = appearance.Color
				resolvedIdentityProto.AvatarAttachmentID = appearance.AvatarAttachmentID
				resolvedIdentityProto.AvatarTextStyle = appearance.AvatarTextStyle
				resolvedIdentityProto.ChatSkin = typingPreviewChatSkin(channelId, ctx.User.ID, data.Mode, data.MessageID, identity.ID, appearance)
			}
			event.Member.Identity = resolvedIdentityProto
		}
	}

	// 沿用公开/悄悄话广播规则；看不到悄悄话锚点的接收者收不到锚点 ID，按旧协议降级展示。
	canSeeAnchor := placement.visibilityFilter(channelId)
	if whisperUser != nil {
		event.Typing.TargetUserID = whisperUser.ID
		if canSeeAnchor != nil && !canSeeAnchor(whisperUser.ID) {
			event = withoutTypingPlacement(event)
		}
		ctx.BroadcastEventInChannelToUsers(channelId, []string{whisperUser.ID}, event)
	} else if canSeeAnchor != nil {
		hidden := withoutTypingPlacement(event)
		ctx.broadcastEventInChannelExcept(channelId, []string{ctx.User.ID}, event, func(userID string) *protocol.Event {
			if canSeeAnchor(userID) {
				return event
			}
			return hidden
		})
	} else {
		ctx.BroadcastEventInChannelExcept(channelId, []string{ctx.User.ID}, event)
	}

	return &struct {
		Success bool `json:"success"`
	}{Success: true}, nil
}

func resolveBotMessageContext(ctx *ChatContext, channelId string) *protocol.MessageContext {
	return resolveBotMessageContextWithBroker(botInteractions, ctx, channelId)
}

func resolveBotMessageContextWithBroker(broker *botInteractionBroker, ctx *ChatContext, channelId string) *protocol.MessageContext {
	if ctx == nil || ctx.User == nil || !ctx.User.IsBot || ctx.ConnInfo == nil {
		return nil
	}
	ctx.ConnInfo.botMessageContextMu.Lock()
	var msgContext *protocol.MessageContext
	var ok bool
	if ctx.ConnInfo.BotLastMessageContext != nil {
		msgContext, ok = ctx.ConnInfo.BotLastMessageContext.Load(channelId)
	}
	ctx.ConnInfo.botMessageContextMu.Unlock()
	if !ok || msgContext == nil {
		return nil
	}
	if msgContext.IsEphemeral && strings.TrimSpace(msgContext.InteractionID) != "" {
		if broker == nil {
			return nil
		}
		pending := broker.pendingForRequest(msgContext.InteractionID, time.Now())
		if pending == nil ||
			pending.BotUserID != ctx.User.ID ||
			pending.BotConn != ctx.Conn ||
			pending.ChannelID != channelId {
			return nil
		}
	}
	return msgContext
}

func resolveDiceVisualActorUserID(messageAuthorID string, isBot bool, messageContext *protocol.MessageContext) string {
	if isBot && messageContext != nil {
		if senderUserID := strings.TrimSpace(messageContext.SenderUserID); senderUserID != "" {
			return senderUserID
		}
	}
	return strings.TrimSpace(messageAuthorID)
}

func resolveBotWhisperRecipients(ctx *ChatContext, channelId, senderID string) []string {
	if ctx == nil || ctx.User == nil || !ctx.User.IsBot || ctx.ConnInfo == nil {
		return nil
	}
	if ctx.ConnInfo.BotLastWhisperTargets == nil {
		return nil
	}
	targetIDs, ok := ctx.ConnInfo.BotLastWhisperTargets.Load(channelId)
	if !ok || len(targetIDs) == 0 {
		return nil
	}
	return resolveWhisperRecipients("", targetIDs, senderID)
}

func resolveWhisperRecipientsFromQuote(channelID, quoteID, senderID string) []string {
	channelID = strings.TrimSpace(channelID)
	quoteID = strings.TrimSpace(quoteID)
	if channelID == "" || quoteID == "" {
		return nil
	}
	var quote model.MessageModel
	model.GetDB().
		Select("id, channel_id, user_id, is_whisper, whisper_to, is_deleted").
		Where("id = ? AND channel_id = ? AND is_deleted = ?", quoteID, channelID, false).
		Limit(1).
		Find(&quote)
	if quote.ID == "" || !quote.IsWhisper {
		return nil
	}
	recipientIDs := model.GetWhisperRecipientIDs(quote.ID)
	if strings.TrimSpace(quote.UserID) != "" {
		recipientIDs = append(recipientIDs, quote.UserID)
	}
	return resolveWhisperRecipients(quote.WhisperTo, recipientIDs, senderID)
}

func hasBotHiddenDicePendingTargets(pending *BotHiddenDicePending) bool {
	if pending == nil {
		return false
	}
	if strings.TrimSpace(pending.TargetUserID) != "" {
		return true
	}
	for _, id := range pending.TargetUserIDs {
		if strings.TrimSpace(id) != "" {
			return true
		}
	}
	return false
}

func botHiddenDicePendingContainsRecipient(pending *BotHiddenDicePending, userID string) bool {
	userID = strings.TrimSpace(userID)
	if pending == nil || userID == "" {
		return false
	}
	if strings.TrimSpace(pending.TargetUserID) == userID {
		return true
	}
	for _, id := range pending.TargetUserIDs {
		if strings.TrimSpace(id) == userID {
			return true
		}
	}
	return false
}

func resolveBotHiddenDicePending(ctx *ChatContext, channelId string) *BotHiddenDicePending {
	if ctx == nil || ctx.User == nil || !ctx.User.IsBot || ctx.ConnInfo == nil {
		return nil
	}
	if ctx.ConnInfo.BotHiddenDicePending == nil {
		return nil
	}
	pending, ok := ctx.ConnInfo.BotHiddenDicePending.Load(channelId)
	if !ok {
		return nil
	}
	return pending
}

func builtinSealBotSolve(ctx *ChatContext, data *struct {
	ChannelID string `json:"channel_id"`
	QuoteID   string `json:"quote_id"`
	Content   string `json:"content"`
	WhisperTo string `json:"whisper_to"`
	ClientID  string `json:"client_id"`
	ICMode    string `json:"ic_mode"`
}, channelData *protocol.Channel, isHiddenDice bool) {
	content := data.Content
	if len(content) >= 2 && (content[0] == '/' || content[0] == '.') && content[1] == 'x' {
		vm := ds.NewVM()
		var botText string
		var botRollDetail string
		expr := strings.TrimSpace(content[2:])

		if expr == "" {
			expr = "d100"
		}

		err := vm.Run(expr)
		vm.Config.EnableDiceWoD = true
		vm.Config.EnableDiceCoC = true
		vm.Config.EnableDiceFate = true
		vm.Config.EnableDiceDoubleCross = true
		vm.Config.DefaultDiceSideExpr = "面数 ?? 100"
		vm.Config.OpCountLimit = 30000

		if err != nil {
			botText = "出错:" + err.Error()
		} else {
			botRollDetail = vm.GetDetailText()
			sb := strings.Builder{}
			sb.WriteString(fmt.Sprintf("算式: %s\n", expr))
			sb.WriteString(fmt.Sprintf("过程: %s\n", vm.GetDetailText()))
			sb.WriteString(fmt.Sprintf("结果: %s\n", vm.Ret.ToString()))
			sb.WriteString(fmt.Sprintf("栈顶: %d 层数:%d 算力: %d\n", vm.StackTop(), vm.Depth(), vm.NumOpCount))
			sb.WriteString(fmt.Sprintf("注: 这是一只小海豹，只有基本骰点功能，完整功能请接入海豹核心"))
			botText = sb.String()
		}

		msgICMode := strings.TrimSpace(strings.ToLower(data.ICMode))
		if msgICMode == "" {
			msgICMode = "ic"
		}

		m := model.MessageModel{
			StringPKBaseModel: model.StringPKBaseModel{
				ID: utils.NewID(),
			},
			UserID:           "BOT:1000",
			ChannelID:        data.ChannelID,
			MemberID:         "BOT:1000",
			Content:          botText,
			VisibleCharCount: contentstats.CountVisibleTextChars(botText),
			ICMode:           msgICMode,
		}
		if isHiddenDice && len(data.ChannelID) < 30 {
			m.IsWhisper = true
			m.WhisperTo = ctx.User.ID
			m.WhisperTarget = ctx.User
		}
		guard, err := service.NewChannelDiscussionSendGuard(ctx.User.ID, data.ChannelID, true)
		if err == nil {
			_, err = guard.Create(model.GetDB(), &m)
		}
		if err != nil {
			log.Printf("保存内置小海豹消息失败: %v", err)
			return
		}
		if collector := metrics.Get(); collector != nil {
			collector.RecordMessage()
		}
		if botRollDetail != "" && channelData != nil && channelData.WorldID != "" {
			payload, payloadErr := service.BuildDiceVisualPayload(
				m.ID,
				channelData.WorldID,
				data.ChannelID,
				ctx.User.ID,
				botText,
				[]*model.MessageDiceRollModel{{ResultDetail: botRollDetail}},
				false,
				m.CreatedAt,
			)
			if payloadErr != nil {
				log.Printf("构建内置小海豹 3D 骰子事件失败 message=%s err=%v", m.ID, payloadErr)
			} else if payload != nil {
				raw, marshalErr := json.Marshal(payload)
				if marshalErr != nil {
					log.Printf("序列化内置小海豹 3D 骰子事件失败 message=%s err=%v", m.ID, marshalErr)
				} else {
					m.DiceVisualJSON = string(raw)
					if updateErr := model.GetDB().Model(&m).Update("dice_visual_json", m.DiceVisualJSON).Error; updateErr != nil {
						log.Printf("保存内置小海豹 3D 骰子事件失败 message=%s err=%v", m.ID, updateErr)
					}
				}
			}
		}

		userData := &protocol.User{
			ID:     "BOT:1000",
			Nick:   "小海豹",
			Avatar: "",
			IsBot:  true,
		}
		messageData := m.ToProtocolType2(channelData)
		messageData.User = userData
		messageData.Member = &protocol.GuildMember{
			Name: userData.Nick,
			Nick: userData.Nick,
		}

		if m.IsWhisper {
			ctx.BroadcastEventInChannelToUsers(data.ChannelID, []string{ctx.User.ID}, &protocol.Event{
				// 协议规定: 事件中必须含有 channel，message，user
				Type:    protocol.EventMessageCreated,
				Message: messageData,
				Channel: channelData,
				User:    userData,
			})
		} else {
			ctx.BroadcastEventInChannel(data.ChannelID, &protocol.Event{
				// 协议规定: 事件中必须含有 channel，message，user
				Type:    protocol.EventMessageCreated,
				Message: messageData,
				Channel: channelData,
				User:    userData,
			})
			noticeSource := worldMessageNoticeSourceFromProtocol(
				channelData.WorldID,
				channelData,
				messageData,
				m.UserID,
				m.SenderMemberName,
			)
			mentionTargets := collectMentionTargetIDsFromContent(noticeSource.Content)
			broadcastWorldMessageCreatedNotice(ctx, noticeSource, mentionTargets)
		}

		_ = model.WebhookEventLogAppendForMessage(data.ChannelID, "message-created", m.ID)
		notifyAppMessageCreated(m.ID)
		go func(channelID string, message model.MessageModel) {
			if err := service.RecordDigestWindowMessage(channelID, &message); err != nil {
				log.Printf("digest-push: 记录 BOT 消息摘要窗口失败 channel=%s message=%s err=%v", channelID, message.ID, err)
			}
		}(data.ChannelID, m)
	}
}

func sendHiddenDicePrivateCopy(ctx *ChatContext, sourceChannel *protocol.Channel, originalMsg *protocol.Message) {
	if ctx == nil || ctx.User == nil || ctx.User.ID == "" || sourceChannel == nil || originalMsg == nil {
		return
	}
	const botID = "BOT:1000"
	botUser := model.UserGet(botID)
	if botUser == nil {
		return
	}
	ch, _ := model.ChannelPrivateGet(ctx.User.ID, botID)
	if ch == nil || ch.ID == "" {
		var isNew bool
		ch, isNew = model.ChannelPrivateNew(ctx.User.ID, botID)
		if ch == nil || ch.ID == "" {
			return
		}
		if isNew {
			if f := model.FriendRelationGet(ctx.User.ID, botID); f.ID != "" {
				model.FriendRelationSetVisible(ctx.User.ID, botID)
			} else {
				_ = model.FriendRelationCreate(ctx.User.ID, botID, false)
			}
		}
	}
	dmChannel := ch.ToProtocolType()
	content := fmt.Sprintf("暗骰结果 (来自 #%s)\n%s", sourceChannel.Name, originalMsg.Content)
	msgICMode := strings.TrimSpace(strings.ToLower(originalMsg.IcMode))
	if msgICMode == "" {
		msgICMode = "ic"
	}
	m := model.MessageModel{
		StringPKBaseModel: model.StringPKBaseModel{
			ID: utils.NewID(),
		},
		UserID:           botID,
		ChannelID:        ch.ID,
		MemberID:         botID,
		Content:          content,
		VisibleCharCount: contentstats.CountVisibleTextChars(content),
		ICMode:           msgICMode,
	}
	if err := model.GetDB().Create(&m).Error; err != nil {
		log.Printf("保存暗骰私聊副本失败: %v", err)
		return
	}
	if collector := metrics.Get(); collector != nil {
		collector.RecordMessage()
	}
	botNick := strings.TrimSpace(botUser.Nickname)
	if botNick == "" {
		botNick = "小海豹"
	}
	userData := &protocol.User{
		ID:     botID,
		Nick:   botNick,
		Avatar: botUser.Avatar,
		IsBot:  true,
	}
	messageData := m.ToProtocolType2(dmChannel)
	messageData.User = userData
	messageData.Member = &protocol.GuildMember{
		Name: userData.Nick,
		Nick: userData.Nick,
	}
	ctx.BroadcastEventInChannelToUsers(ch.ID, []string{ctx.User.ID}, &protocol.Event{
		Type:    protocol.EventMessageCreated,
		Message: messageData,
		Channel: dmChannel,
		User:    userData,
	})
	_ = model.WebhookEventLogAppendForMessage(ch.ID, "message-created", m.ID)
	notifyAppMessageCreated(m.ID)
	go func(channelID string, message model.MessageModel) {
		if err := service.RecordDigestWindowMessage(channelID, &message); err != nil {
			log.Printf("digest-push: 记录私聊副本摘要窗口失败 channel=%s message=%s err=%v", channelID, message.ID, err)
		}
	}(ch.ID, m)
}

func forwardBotWhisperCopy(ctx *ChatContext, sourceChannel *model.ChannelModel, msg *model.MessageModel, privateOtherUser string) {
	if ctx == nil || ctx.User == nil || !ctx.User.IsBot || sourceChannel == nil || msg == nil {
		return
	}
	if sourceChannel.PermType != "private" {
		return
	}
	privateOtherUser = strings.TrimSpace(privateOtherUser)
	if privateOtherUser == "" {
		return
	}
	targetChannel, targetChannelID := resolveBotWhisperForwardTargetChannel(ctx, msg.Content, privateOtherUser)
	if targetChannel == nil || targetChannelID == "" {
		return
	}
	cfg := parseBotWhisperForwardConfig(targetChannel.BotWhisperForwardConfig)
	if !shouldForwardBotWhisperMessage(cfg, msg.Content) {
		return
	}
	if pending := resolveBotHiddenDicePending(ctx, targetChannelID); botHiddenDicePendingContainsRecipient(pending, privateOtherUser) {
		if ctx.ConnInfo != nil && ctx.ConnInfo.BotHiddenDicePending != nil {
			ctx.ConnInfo.BotHiddenDicePending.Delete(targetChannelID)
		}
	}
	member, err := model.MemberGetByUserIDAndChannelIDBase(ctx.User.ID, targetChannelID, ctx.User.Nickname, true)
	if err != nil || member == nil {
		return
	}

	msgICMode := strings.TrimSpace(strings.ToLower(msg.ICMode))
	if msgICMode == "" {
		if botCtx := resolveBotMessageContext(ctx, targetChannelID); botCtx != nil && botCtx.ICMode != "" {
			msgICMode = strings.TrimSpace(strings.ToLower(botCtx.ICMode))
		}
	}
	if msgICMode == "" {
		msgICMode = "ic"
	}

	now := time.Now()
	dbQuery := model.GetDB().Model(&model.MessageModel{}).
		Where("channel_id = ? AND user_id = ? AND is_whisper = ? AND content = ? AND created_at >= ?",
			targetChannelID, ctx.User.ID, cfg.AsWhisper, msg.Content, now.Add(-5*time.Second))
	if cfg.AsWhisper {
		dbQuery = dbQuery.Where("whisper_to = ?", privateOtherUser)
	} else {
		dbQuery = dbQuery.Where("COALESCE(whisper_to, '') = ''")
	}
	var existingCount int64
	dbQuery.Count(&existingCount)
	if existingCount > 0 {
		return
	}

	m := model.MessageModel{
		StringPKBaseModel: model.StringPKBaseModel{
			ID: utils.NewID(),
		},
		UserID:           ctx.User.ID,
		ChannelID:        targetChannelID,
		MemberID:         member.ID,
		Content:          msg.Content,
		VisibleCharCount: contentstats.CountVisibleTextChars(msg.Content),
		DisplayOrder:     float64(now.UnixMilli()),
		ICMode:           msgICMode,
		SenderMemberName: member.Nickname,
		IsWhisper:        cfg.AsWhisper,
	}

	whisperRecipientIDs := make([]string, 0, 4)
	if cfg.AsWhisper {
		whisperUser := model.UserGet(privateOtherUser)
		if whisperUser == nil {
			return
		}
		var whisperMember *model.MemberModel
		if len(targetChannelID) < 30 {
			whisperMember, _ = model.MemberGetByUserIDAndChannelIDBase(privateOtherUser, targetChannelID, "", false)
		}
		setUserNickFromMember(whisperUser, whisperMember)

		recipientUsers := []*model.UserModel{whisperUser}
		recipientSeen := map[string]struct{}{whisperUser.ID: {}}
		if cfg.AppendAtTargetsWhenWhisper {
			atIDs := extractBotWhisperForwardAtTargetIDs(msg.Content)
			for _, atID := range atIDs {
				atID = strings.TrimSpace(atID)
				if atID == "" || atID == "all" || atID == ctx.User.ID || atID == whisperUser.ID {
					continue
				}
				if _, exists := recipientSeen[atID]; exists {
					continue
				}
				target := loadWhisperTargetForChannel(targetChannelID, atID)
				if target == nil {
					continue
				}
				recipientSeen[atID] = struct{}{}
				recipientUsers = append(recipientUsers, target)
			}
		}
		for _, target := range recipientUsers {
			if target == nil || target.ID == "" || target.ID == ctx.User.ID {
				continue
			}
			whisperRecipientIDs = append(whisperRecipientIDs, target.ID)
		}

		m.WhisperTo = privateOtherUser
		m.WhisperTarget = whisperUser
		m.WhisperTargets = recipientUsers
		m.WhisperSenderUserNick = ctx.User.Nickname
		m.WhisperSenderUserName = ctx.User.Username
		m.WhisperSenderMemberID = member.ID
		m.WhisperSenderMemberName = m.SenderMemberName
		m.WhisperTargetUserNick = whisperUser.Nickname
		m.WhisperTargetUserName = whisperUser.Username
		if whisperMember != nil {
			m.WhisperTargetMemberID = whisperMember.ID
			m.WhisperTargetMemberName = whisperMember.Nickname
		}
	}

	discussionGuard, err := service.NewChannelDiscussionSendGuard(ctx.User.ID, targetChannelID, true)
	if err == nil {
		_, err = discussionGuard.Create(model.GetDB(), &m)
	}
	if err != nil {
		return
	}
	if collector := metrics.Get(); collector != nil {
		collector.RecordMessage()
	}
	if cfg.AsWhisper && len(whisperRecipientIDs) > 0 {
		if err := model.CreateWhisperRecipients(m.ID, whisperRecipientIDs); err != nil {
			log.Printf("创建 BOT 私聊转发收件人失败: %v", err)
		}
	}

	channelData := targetChannel.ToProtocolType()
	userData := ctx.User.ToProtocolType()
	messageData := m.ToProtocolType2(channelData)
	messageData.Content = msg.Content
	messageData.User = userData
	messageData.Member = member.ToProtocolType()

	if cfg.AsWhisper {
		recipients := lo.Uniq(append([]string{ctx.User.ID}, whisperRecipientIDs...))
		ctx.BroadcastEventInChannelToUsers(targetChannelID, recipients, &protocol.Event{
			Type:    protocol.EventMessageCreated,
			Message: messageData,
			Channel: channelData,
			User:    userData,
		})
	} else {
		ctx.BroadcastEventInChannel(targetChannelID, &protocol.Event{
			Type:    protocol.EventMessageCreated,
			Message: messageData,
			Channel: channelData,
			User:    userData,
		})
		noticeSource := worldMessageNoticeSourceFromProtocol(
			channelData.WorldID,
			channelData,
			messageData,
			m.UserID,
			m.SenderMemberName,
		)
		mentionTargets := collectMentionTargetIDsFromContent(noticeSource.Content)
		broadcastWorldMessageCreatedNotice(ctx, noticeSource, mentionTargets)
	}
	_ = model.WebhookEventLogAppendForMessage(targetChannelID, "message-created", m.ID)
	notifyAppMessageCreated(m.ID)
	go func(channelID string, message model.MessageModel) {
		if err := service.RecordDigestWindowMessage(channelID, &message); err != nil {
			log.Printf("digest-push: 记录转发消息摘要窗口失败 channel=%s message=%s err=%v", channelID, message.ID, err)
		}
	}(targetChannelID, m)
}

func resolveBotWhisperForwardTargetChannel(ctx *ChatContext, content, privateOtherUser string) (*model.ChannelModel, string) {
	match := hiddenDiceForwardPattern.FindStringSubmatch(content)
	if len(match) >= 2 {
		if channel := loadBotWhisperForwardTargetChannel(strings.TrimSpace(match[1])); channel != nil {
			return channel, channel.ID
		}
	}
	fallbackChannelID := resolveActiveChannelIDForUser(ctx, privateOtherUser)
	if channel := loadBotWhisperForwardTargetChannel(fallbackChannelID); channel != nil {
		return channel, channel.ID
	}
	return nil, ""
}

func loadBotWhisperForwardTargetChannel(channelID string) *model.ChannelModel {
	channelID = strings.TrimSpace(channelID)
	if channelID == "" {
		return nil
	}
	channel, err := model.ChannelGet(channelID)
	if err != nil || channel == nil || channel.ID == "" {
		return nil
	}
	if channel.IsPrivate || strings.EqualFold(strings.TrimSpace(channel.PermType), "private") {
		return nil
	}
	return channel
}

func resolveActiveChannelIDForUser(ctx *ChatContext, userID string) string {
	userID = strings.TrimSpace(userID)
	if ctx == nil || userID == "" || ctx.UserId2ConnInfo == nil {
		return ""
	}
	connMap, ok := ctx.UserId2ConnInfo.Load(userID)
	if !ok || connMap == nil {
		return ""
	}
	bestChannelID := ""
	bestAliveAt := int64(-1)
	connMap.Range(func(_ *WsSyncConn, info *ConnInfo) bool {
		if info == nil {
			return true
		}
		channelID := strings.TrimSpace(info.ChannelId)
		if channelID == "" {
			return true
		}
		lastAlive := info.LastAliveTime
		if lastAlive == 0 {
			lastAlive = info.LastPingTime
		}
		if lastAlive > bestAliveAt {
			bestAliveAt = lastAlive
			bestChannelID = channelID
		}
		return true
	})
	return bestChannelID
}

func shouldForwardBotWhisperMessage(cfg BotWhisperForwardConfig, content string) bool {
	if !cfg.Enabled {
		return false
	}
	matchedCount := 0
	enabledCount := 0
	for _, rule := range cfg.Rules {
		if !rule.Enabled {
			continue
		}
		enabledCount++
		if matchBotWhisperForwardRule(rule, content) {
			matchedCount++
		}
	}
	if enabledCount == 0 {
		return false
	}
	if cfg.RuleLogic == botWhisperForwardRuleLogicAll {
		return matchedCount == enabledCount
	}
	return matchedCount > 0
}

func matchBotWhisperForwardRule(rule BotWhisperForwardRule, content string) bool {
	switch rule.Type {
	case botWhisperForwardRuleTypeLegacyHiddenDice:
		return strings.Contains(content, "暗骰") || strings.Contains(content, "暗中检定")
	case botWhisperForwardRuleTypeKeyword:
		keyword := strings.TrimSpace(rule.Keyword)
		return keyword != "" && strings.Contains(content, keyword)
	case botWhisperForwardRuleTypeRegex:
		re, err := compileBotWhisperForwardRegex(rule.Pattern, rule.Flags)
		if err != nil {
			return false
		}
		return re.MatchString(content)
	case botWhisperForwardRuleTypeAll:
		return true
	default:
		return false
	}
}

func extractBotWhisperForwardAtTargetIDs(content string) []string {
	if strings.TrimSpace(content) == "" {
		return nil
	}
	matches := atTagIDPattern.FindAllStringSubmatch(content, -1)
	if len(matches) == 0 {
		return nil
	}
	ids := make([]string, 0, len(matches))
	seen := map[string]struct{}{}
	for _, match := range matches {
		if len(match) < 3 {
			continue
		}
		id := strings.TrimSpace(match[1])
		if id == "" {
			id = strings.TrimSpace(match[2])
		}
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	return ids
}

func resolveWhisperRecipients(whisperTo string, whisperToIds []string, senderID string) []string {
	idSet := make(map[string]struct{})
	if whisperTo != "" && whisperTo != senderID {
		idSet[whisperTo] = struct{}{}
	}
	for _, id := range whisperToIds {
		id = strings.TrimSpace(id)
		if id != "" && id != senderID {
			idSet[id] = struct{}{}
		}
	}
	if len(idSet) == 0 {
		return nil
	}
	result := make([]string, 0, len(idSet))
	for id := range idSet {
		result = append(result, id)
	}
	sort.Strings(result)
	return result
}

func apiUnreadCount(ctx *ChatContext, data *struct {
	WorldID        string `json:"world_id"`
	IncludePrivate *bool  `json:"include_private"`
}) (any, error) {
	worldID := strings.TrimSpace(data.WorldID)
	includePrivate := false
	if data.IncludePrivate != nil {
		includePrivate = *data.IncludePrivate
	}
	var chIds []string
	if worldID == "" {
		chIds, _ = service.ChannelIdList(ctx.User.ID)
	} else {
		chIds, _ = service.ChannelIdListByWorld(ctx.User.ID, worldID, includePrivate)
	}
	state, err := model.ChannelUnreadStateFetch(chIds, ctx.User.ID)
	if err != nil {
		return nil, err
	}
	return state, nil
}

func apiWidgetInteract(ctx *ChatContext, data *struct {
	MessageID   string `json:"message_id"`
	WidgetIndex int    `json:"widget_index"`
	Operation   string `json:"operation"`
}) (any, error) {
	if data.Operation != service.WidgetOperationRotate && data.Operation != service.WidgetOperationReveal {
		return nil, fmt.Errorf("unsupported operation: %s", data.Operation)
	}

	db := model.GetDB()
	var msg model.MessageModel
	db.Select("id, user_id, content, channel_id, guild_id, widget_data, is_whisper, whisper_to, is_revoked, is_deleted").
		Where("id = ?", data.MessageID).Limit(1).Find(&msg)
	if msg.ID == "" {
		return nil, fmt.Errorf("message not found")
	}
	if msg.IsRevoked || msg.IsDeleted {
		return nil, fmt.Errorf("message unavailable")
	}
	if msg.WidgetData == "" {
		return nil, fmt.Errorf("message has no widget data")
	}

	// Channel access check
	if !pm.CanWithChannelRole(ctx.User.ID, msg.ChannelID, pm.PermFuncChannelRead) {
		return nil, fmt.Errorf("forbidden")
	}

	// Whisper check
	if msg.IsWhisper {
		recipientIDs := model.GetWhisperRecipientIDs(msg.ID)
		isParticipant := msg.UserID == ctx.User.ID || msg.WhisperTo == ctx.User.ID
		if !isParticipant {
			for _, rid := range recipientIDs {
				if rid == ctx.User.ID {
					isParticipant = true
					break
				}
			}
		}
		if !isParticipant {
			return nil, fmt.Errorf("forbidden")
		}
	}

	if data.Operation == service.WidgetOperationReveal {
		// Reveal is one-way transition for spoiler visibility and only sender can trigger.
		if msg.UserID != ctx.User.ID {
			return nil, fmt.Errorf("forbidden")
		}
	} else {
		// Permission check:
		// - no @ mention: allow channel/world member with read access (already verified above)
		// - has @ mention: only sender, mentioned user, or world admin/owner
		hasMention := false
		isMentioned := false
		root := protocol.ElementParse(msg.Content)
		if root != nil {
			root.Traverse(func(el *protocol.Element) {
				if el.Type != "at" {
					return
				}
				id, ok := el.Attrs["id"].(string)
				if !ok || strings.TrimSpace(id) == "" {
					return
				}
				hasMention = true
				if id == ctx.User.ID {
					isMentioned = true
				}
			})
		}

		allowed := !hasMention || msg.UserID == ctx.User.ID || isMentioned
		if !allowed {
			channel, _ := model.ChannelGet(msg.ChannelID)
			worldID := ""
			if channel != nil {
				worldID = channel.WorldID
			}
			role := service.ResolveMemberRoleForProtocol(ctx.User.ID, msg.ChannelID, worldID)
			if role == model.WorldRoleOwner || role == model.WorldRoleAdmin {
				allowed = true
			}
		}
		if !allowed {
			return nil, fmt.Errorf("forbidden")
		}
	}

	// Apply widget operation in transaction
	var newJSON string
	var changed bool
	var txErr error
	if model.IsSQLite() {
		txErr = db.Transaction(func(tx *gorm.DB) error {
			var fresh model.MessageModel
			if err := tx.Select("widget_data").Where("id = ?", msg.ID).Take(&fresh).Error; err != nil {
				return err
			}
			var err error
			newJSON, changed, err = service.ApplyWidgetOperation(fresh.WidgetData, data.WidgetIndex, data.Operation)
			if err != nil {
				return err
			}
			if !changed {
				newJSON = fresh.WidgetData
				return nil
			}
			return tx.Model(&model.MessageModel{}).Where("id = ?", msg.ID).UpdateColumn("widget_data", newJSON).Error
		})
	} else {
		txErr = db.Transaction(func(tx *gorm.DB) error {
			var fresh model.MessageModel
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				Select("widget_data").Where("id = ?", msg.ID).Take(&fresh).Error; err != nil {
				return err
			}
			var err error
			newJSON, changed, err = service.ApplyWidgetOperation(fresh.WidgetData, data.WidgetIndex, data.Operation)
			if err != nil {
				return err
			}
			if !changed {
				newJSON = fresh.WidgetData
				return nil
			}
			return tx.Model(&model.MessageModel{}).Where("id = ?", msg.ID).UpdateColumn("widget_data", newJSON).Error
		})
	}
	if txErr != nil {
		return nil, txErr
	}

	// Reload full message for broadcast
	var fullMsg model.MessageModel
	db.Preload("User").Preload("Member").Where("id = ?", msg.ID).Limit(1).Find(&fullMsg)
	if fullMsg.IsWhisper {
		fullMsg.WhisperTarget = model.UserGet(fullMsg.WhisperTo)
		fullMsg.WhisperTargets = loadWhisperTargetsForMessage(fullMsg.ChannelID, fullMsg.ID, fullMsg.WhisperTarget)
	}

	channel, _ := model.ChannelGet(fullMsg.ChannelID)
	channelData := channel.ToProtocolType()
	messageData := fullMsg.ToProtocolType2(channelData)
	messageData.Content = fullMsg.Content
	if fullMsg.User != nil {
		messageData.User = fullMsg.User.ToProtocolType()
	}
	if fullMsg.Member != nil {
		messageData.Member = fullMsg.Member.ToProtocolType()
	}
	if fullMsg.WhisperTarget != nil {
		messageData.WhisperTo = fullMsg.WhisperTarget.ToProtocolType()
	}

	ev := &protocol.Event{
		Type:                protocol.EventMessageUpdated,
		Message:             messageData,
		Channel:             channelData,
		User:                ctx.User.ToProtocolType(),
		IsInteractiveUpdate: true,
	}

	if changed {
		if fullMsg.IsWhisper {
			recipients := []string{fullMsg.UserID}
			if fullMsg.WhisperTo != "" {
				recipients = append(recipients, fullMsg.WhisperTo)
			}
			recipientIDs := model.GetWhisperRecipientIDs(fullMsg.ID)
			if len(recipientIDs) > 0 {
				recipients = append(recipients, recipientIDs...)
			}
			recipients = lo.Uniq(recipients)
			ctx.BroadcastEventInChannelToUsers(fullMsg.ChannelID, recipients, ev)
		} else {
			ctx.BroadcastEventInChannel(fullMsg.ChannelID, ev)
			ctx.BroadcastEventInChannelForBot(fullMsg.ChannelID, ev)
		}
	}

	return &struct {
		Message *protocol.Message `json:"message"`
	}{Message: messageData}, nil
}
