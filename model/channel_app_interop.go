package model

import (
	"errors"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ChannelAppInteropBindingModel maps a logical alias used by one source app
// instance to a concrete target instance (App Interop). UserID "" is the
// instance-level binding managed by the source instance's managers; a
// non-empty UserID is that user's personal binding. A binding stores only a
// target reference, never an authorization: every use resolves and checks
// the target again, and a deleted target makes it stale instead of being
// re-pointed to another instance.
type ChannelAppInteropBindingModel struct {
	StringPKBaseModel
	WorldID          string `json:"worldId" gorm:"size:100;not null;index"`
	SourceInstanceID string `json:"sourceInstanceId" gorm:"size:100;not null;uniqueIndex:idx_channel_app_interop_binding,priority:1"`
	UserID           string `json:"userId" gorm:"size:100;not null;default:'';uniqueIndex:idx_channel_app_interop_binding,priority:2"`
	Alias            string `json:"alias" gorm:"size:64;not null;uniqueIndex:idx_channel_app_interop_binding,priority:3"`
	TargetAppID      string `json:"targetAppId" gorm:"size:100;not null"`
	TargetInstanceID string `json:"targetInstanceId" gorm:"size:100;not null;index"`
	UpdatedBy        string `json:"updatedBy,omitempty" gorm:"size:100"`
}

func (*ChannelAppInteropBindingModel) TableName() string { return "channel_app_interop_bindings" }

const ChannelAppInteropBindingMaxPerSource = 64

var ErrChannelAppInteropBindingQuota = errors.New("too many bindings")

// ChannelAppInteropBindingList returns the instance-level bindings of source
// plus the personal bindings of userID (when non-empty).
func ChannelAppInteropBindingList(sourceInstanceID, userID string) ([]*ChannelAppInteropBindingModel, error) {
	var items []*ChannelAppInteropBindingModel
	query := GetDB().Where("source_instance_id = ?", strings.TrimSpace(sourceInstanceID))
	if userID == "" {
		query = query.Where("user_id = ?", "")
	} else {
		query = query.Where("user_id IN ?", []string{"", userID})
	}
	err := query.Order("alias ASC, user_id ASC").Find(&items).Error
	return items, err
}

func ChannelAppInteropBindingGet(sourceInstanceID, userID, alias string) (*ChannelAppInteropBindingModel, error) {
	var item ChannelAppInteropBindingModel
	err := GetDB().Where("source_instance_id = ? AND user_id = ? AND alias = ?", sourceInstanceID, userID, alias).Limit(1).Find(&item).Error
	if err != nil || item.ID == "" {
		return nil, err
	}
	return &item, nil
}

// ChannelAppInteropBindingUpsert creates or re-points one binding.
func ChannelAppInteropBindingUpsert(item *ChannelAppInteropBindingModel) (*ChannelAppInteropBindingModel, error) {
	var result *ChannelAppInteropBindingModel
	err := GetDB().Transaction(func(tx *gorm.DB) error {
		// Serialize the quota check with other creators and source deletion.
		var source ChannelIFormModel
		if err := tx.Select("id").Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND world_id = ? AND world_app_id <> ?", item.SourceInstanceID, item.WorldID, "").
			Take(&source).Error; err != nil {
			return err
		}
		var existing ChannelAppInteropBindingModel
		if err := tx.Where("source_instance_id = ? AND user_id = ? AND alias = ?", item.SourceInstanceID, item.UserID, item.Alias).Limit(1).Find(&existing).Error; err != nil {
			return err
		}
		if existing.ID != "" {
			updates := map[string]any{"target_app_id": item.TargetAppID, "target_instance_id": item.TargetInstanceID, "updated_by": item.UpdatedBy}
			if err := tx.Model(&existing).Updates(updates).Error; err != nil {
				return err
			}
			result = &existing
			return nil
		}
		var count int64
		if err := tx.Model(&ChannelAppInteropBindingModel{}).Where("source_instance_id = ? AND user_id = ?", item.SourceInstanceID, item.UserID).Count(&count).Error; err != nil {
			return err
		}
		if count >= ChannelAppInteropBindingMaxPerSource {
			return ErrChannelAppInteropBindingQuota
		}
		created := *item
		created.StringPKBaseModel = StringPKBaseModel{}
		created.Init()
		if err := tx.Create(&created).Error; err != nil {
			return err
		}
		result = &created
		return nil
	})
	return result, err
}

func ChannelAppInteropBindingDelete(sourceInstanceID, userID, alias string) (bool, error) {
	result := GetDB().Unscoped().Where("source_instance_id = ? AND user_id = ? AND alias = ?", sourceInstanceID, userID, alias).Delete(&ChannelAppInteropBindingModel{})
	return result.RowsAffected > 0, result.Error
}

// channelAppInteropBindingCleanupTx removes the bindings owned by a deleted
// source instance. Bindings pointing at it from other sources stay and are
// reported stale, so a reinstall never silently re-binds them.
func channelAppInteropBindingCleanupTx(tx *gorm.DB, sourceInstanceID string) error {
	return tx.Unscoped().Where("source_instance_id = ?", sourceInstanceID).Delete(&ChannelAppInteropBindingModel{}).Error
}
