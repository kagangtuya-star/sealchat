package model

import (
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const (
	ChannelAppScopeWorld   = "world"
	ChannelAppScopeChannel = "channel"
)

// WorldChannelAppModel is the per-world configuration root of an approved
// channel app. Code comes from TemplateRef (platform template's current
// package) or PackageHash (world upload); instances are ChannelIFormModel rows
// pointing back here. Secrets and the token hash are never serialized.
type WorldChannelAppModel struct {
	StringPKBaseModel
	WorldID                  string `json:"worldId" gorm:"size:100;not null;uniqueIndex:idx_world_channel_app,priority:1"`
	AppID                    string `json:"appId" gorm:"size:100;not null;uniqueIndex:idx_world_channel_app,priority:2"`
	TemplateRef              string `json:"templateRef,omitempty" gorm:"size:160;index"`
	PackageHash              string `json:"packageHash,omitempty" gorm:"size:64;index"`
	SourceType               string `json:"sourceType,omitempty" gorm:"size:32;default:''"`
	ManifestURL              string `json:"manifestUrl,omitempty" gorm:"size:1024;index"`
	SourceMetaJSON           string `json:"-" gorm:"type:text"`
	ConfigJSON               string `json:"-" gorm:"type:text"`
	SecretsJSON              string `json:"-" gorm:"type:text"`
	ApprovedCapabilitiesJSON string `json:"-" gorm:"type:text"`
	PolicyRevision           int64  `json:"policyRevision" gorm:"not null;default:0"`
	TokenHash                string `json:"-" gorm:"size:128"`
	TokenRevision            int64  `json:"tokenRevision" gorm:"not null;default:0"`
	Enabled                  bool   `json:"enabled" gorm:"not null;default:false"`
	CreatedBy                string `json:"createdBy,omitempty" gorm:"size:100"`
	UpdatedBy                string `json:"updatedBy,omitempty" gorm:"size:100"`
}

func (*WorldChannelAppModel) TableName() string { return "world_channel_apps" }

func WorldChannelAppGet(worldID, worldAppID string) (*WorldChannelAppModel, error) {
	var item WorldChannelAppModel
	err := GetDB().Where("world_id = ? AND id = ?", strings.TrimSpace(worldID), strings.TrimSpace(worldAppID)).Limit(1).Find(&item).Error
	if err != nil || item.ID == "" {
		return nil, err
	}
	return &item, nil
}

func WorldChannelAppGetByID(worldAppID string) (*WorldChannelAppModel, error) {
	var item WorldChannelAppModel
	err := GetDB().Where("id = ?", strings.TrimSpace(worldAppID)).Limit(1).Find(&item).Error
	if err != nil || item.ID == "" {
		return nil, err
	}
	return &item, nil
}

func WorldChannelAppGetByAppID(worldID, appID string) (*WorldChannelAppModel, error) {
	var item WorldChannelAppModel
	err := GetDB().Where("world_id = ? AND app_id = ?", strings.TrimSpace(worldID), strings.TrimSpace(appID)).Limit(1).Find(&item).Error
	if err != nil || item.ID == "" {
		return nil, err
	}
	return &item, nil
}

func WorldChannelAppList(worldID string) ([]*WorldChannelAppModel, error) {
	var items []*WorldChannelAppModel
	err := GetDB().Where("world_id = ?", strings.TrimSpace(worldID)).Order("created_at ASC").Order("id ASC").Find(&items).Error
	return items, err
}

// WorldChannelAppUpdate writes only the given columns of one world-owned app.
func WorldChannelAppUpdate(worldID, worldAppID string, updates map[string]any) error {
	if len(updates) == 0 {
		return nil
	}
	updates["updated_at"] = time.Now()
	db := GetDB()
	if _, sensitive := updates["secrets_json"]; sensitive {
		db = db.Session(&gorm.Session{Logger: logger.Discard})
	}
	return db.Model(&WorldChannelAppModel{}).Where("world_id = ? AND id = ?", worldID, worldAppID).Updates(updates).Error
}

// ChannelAppInstanceList returns every instance of one world app, world
// instances first, in stable order.
func ChannelAppInstanceList(worldAppID string) ([]*ChannelIFormModel, error) {
	var items []*ChannelIFormModel
	err := GetDB().Where("world_app_id = ?", strings.TrimSpace(worldAppID)).
		Order("app_scope DESC").Order("order_index DESC").Order("created_at ASC").Order("id ASC").Find(&items).Error
	return items, err
}

// ChannelAppWorldInstances returns world-owned instances projected into every
// channel of worldID.
func ChannelAppWorldInstances(worldID string) ([]*ChannelIFormModel, error) {
	worldID = strings.TrimSpace(worldID)
	if worldID == "" {
		return []*ChannelIFormModel{}, nil
	}
	var items []*ChannelIFormModel
	err := GetDB().Where("world_id = ? AND app_scope = ? AND channel_id = ? AND world_app_id <> ?", worldID, ChannelAppScopeWorld, "", "").
		Order("order_index DESC").Order("created_at ASC").Order("id ASC").Find(&items).Error
	return items, err
}

func ChannelAppInstanceGet(instanceID string) (*ChannelIFormModel, error) {
	var item ChannelIFormModel
	err := GetDB().Where("id = ? AND world_app_id <> ?", strings.TrimSpace(instanceID), "").Limit(1).Find(&item).Error
	if err != nil || item.ID == "" {
		return nil, err
	}
	return &item, nil
}

// ChannelAppInstanceCreate stores an app instance. World instances use an
// explicit empty ChannelID together with WorldID; legacy iForm helpers keep
// rejecting empty channels because they always filter by a real channel ID.
func ChannelAppInstanceCreate(form *ChannelIFormModel) error {
	if form == nil || strings.TrimSpace(form.WorldAppID) == "" || strings.TrimSpace(form.WorldID) == "" {
		return errors.New("app instance requires world app and world")
	}
	switch form.AppScope {
	case ChannelAppScopeWorld:
		if form.ChannelID != "" {
			return errors.New("world app instance cannot have an owner channel")
		}
	case ChannelAppScopeChannel:
		if strings.TrimSpace(form.ChannelID) == "" {
			return errors.New("channel app instance requires an owner channel")
		}
	default:
		return errors.New("invalid app scope")
	}
	form.Url, form.EmbedCode, form.TemplateRef = "", "", ""
	form.TemplateOverrides = ChannelIFormTemplateOverrides{}
	form.BridgePolicy = ChannelIFormBridgePolicy{}
	form.Normalize()
	return GetDB().Create(form).Error
}

// ChannelAppInstanceDeleteTx deletes one instance and its app namespace.
func ChannelAppInstanceDeleteTx(tx *gorm.DB, instanceID string) error {
	if tx == nil {
		return errors.New("db transaction is nil")
	}
	if err := tx.Unscoped().Where("id = ? AND world_app_id <> ?", instanceID, "").Delete(&ChannelIFormModel{}).Error; err != nil {
		return err
	}
	if err := channelAppInteropBindingCleanupTx(tx, instanceID); err != nil {
		return err
	}
	return ChannelExtensionStorageCleanupTx(tx, "", ChannelExtensionScope{Type: ChannelExtensionScopeApp, ID: instanceID})
}

// WorldChannelAppDeleteTx uninstalls a world app: every instance, its app
// storage and the configuration root. Shared package files are not touched.
func WorldChannelAppDeleteTx(tx *gorm.DB, worldID, worldAppID string) error {
	if tx == nil {
		return errors.New("db transaction is nil")
	}
	var instances []ChannelIFormModel
	if err := tx.Select("id").Where("world_app_id = ? AND world_id = ?", worldAppID, worldID).Find(&instances).Error; err != nil {
		return err
	}
	for _, instance := range instances {
		if err := ChannelAppInstanceDeleteTx(tx, instance.ID); err != nil {
			return err
		}
	}
	return tx.Unscoped().Where("world_id = ? AND id = ?", worldID, worldAppID).Delete(&WorldChannelAppModel{}).Error
}
