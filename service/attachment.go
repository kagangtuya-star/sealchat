package service

import (
	"encoding/hex"
	"errors"
	"strconv"
	"strings"

	"gorm.io/gorm"

	"sealchat/model"
)

// DiscussionAttachmentAccess 保留普通附件的访问约定。讨论区删除后，只保留
// 删除前已经被其他有效频道的消息引用的共享资源，不允许事后添加引用复活附件。
func DiscussionAttachmentAccess(att *model.AttachmentModel) (scoped, available bool, err error) {
	if att.ChannelID == "" {
		return false, true, nil
	}
	db := model.GetDB()
	var ch model.ChannelModel
	if err := db.Select("id", "discussion_parent_id", "status", "updated_at").Where("id = ?", att.ChannelID).Limit(1).Find(&ch).Error; err != nil {
		return false, false, err
	}
	if ch.DiscussionParentID == "" {
		return false, true, nil
	}
	if !IsChannelDeletedForAccess(&ch) {
		var n int64
		err := db.Table("channel_discussions AS d").Joins("JOIN channels p ON p.id = d.parent_channel_id").
			Where("d.id = ? AND p.status <> ?", ch.ID, model.ChannelStatusDeleted).Count(&n).Error
		return true, n > 0, err
	}
	var shared []string
	err = db.Table("message_attachments AS a").
		Joins("JOIN messages m ON m.id = a.message_id").
		Joins("JOIN channels c ON c.id = m.channel_id").
		Where("a.attachment_id = ? AND m.channel_id <> ? AND m.is_deleted = ? AND (m.is_revoked = ? OR m.is_revoked IS NULL)", att.ID, ch.ID, false, false).
		Where("m.created_at <= ? AND m.updated_at <= ? AND c.status <> ?", ch.UpdatedAt, ch.UpdatedAt, model.ChannelStatusDeleted).
		Where(`(COALESCE(c.discussion_parent_id, '') = '' OR EXISTS (
			SELECT 1 FROM channel_discussions d JOIN channels p ON p.id = d.parent_channel_id
			WHERE d.id = c.id AND p.status <> ?))`, model.ChannelStatusDeleted).
		Limit(1).Pluck("m.id", &shared).Error
	return true, len(shared) != 0, err
}

// ResolveAttachment tries to locate an attachment either by its ID or by the
// legacy hash_size filename token returned from the upload handler.
func ResolveAttachment(token string) (*model.AttachmentModel, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, nil
	}
	token = strings.TrimPrefix(token, "id:")

	db := model.GetDB()
	var att model.AttachmentModel

	// First try by attachment id.
	if err := db.Where("id = ?", token).Limit(1).Find(&att).Error; err != nil {
		return nil, err
	}
	if att.ID != "" {
		return &att, nil
	}

	// Try legacy hash_size filename pattern.
	parts := strings.Split(token, "_")
	if len(parts) != 2 {
		return nil, nil
	}
	hashHex := parts[0]
	sizeStr := parts[1]

	hashBytes, err := hex.DecodeString(hashHex)
	if err != nil {
		return nil, nil
	}

	size, err := strconv.ParseInt(sizeStr, 10, 64)
	if err != nil {
		return nil, nil
	}

	if err := db.Where("hash = ? AND size = ?", hashBytes, size).Limit(1).Find(&att).Error; err != nil {
		return nil, err
	}
	if att.ID == "" {
		return nil, nil
	}
	return &att, nil
}

func ResolveAttachmentOwnership(userID string, token string) (*model.AttachmentModel, error) {
	if token == "" {
		return nil, nil
	}
	att, err := ResolveAttachment(token)
	if err != nil {
		return nil, err
	}
	if att == nil {
		return nil, gorm.ErrRecordNotFound
	}
	if att.UserID != userID {
		return nil, errors.New("无法使用他人上传的头像")
	}
	return att, nil
}

// ResolveAttachmentAccessible allows delegated identity editing to keep using
// attachments that belong to either the operator, the managed target user, or
// the current channel scope.
func ResolveAttachmentAccessible(ownerUserID string, operatorUserID string, channelID string, token string) (*model.AttachmentModel, error) {
	if token == "" {
		return nil, nil
	}
	att, err := ResolveAttachment(token)
	if err != nil {
		return nil, err
	}
	if att == nil {
		return nil, gorm.ErrRecordNotFound
	}

	ownerUserID = strings.TrimSpace(ownerUserID)
	operatorUserID = strings.TrimSpace(operatorUserID)
	channelID = strings.TrimSpace(channelID)
	attachmentChannelID := strings.TrimSpace(att.ChannelID)

	if operatorUserID != "" && att.UserID == operatorUserID {
		return att, nil
	}
	if ownerUserID != "" && att.UserID == ownerUserID {
		return att, nil
	}
	if channelID != "" && attachmentChannelID == channelID {
		return att, nil
	}
	return nil, errors.New("无法使用他人上传的头像")
}
