package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"gorm.io/gorm"

	"sealchat/model"
	"sealchat/service/storage"
	"sealchat/utils"
)

var (
	ErrAssetDenied   = errors.New("PERMISSION_DENIED")
	ErrAssetConflict = errors.New("REVISION_CONFLICT")
	ErrAssetMissing  = errors.New("NOT_FOUND")
)

type ChannelAssetInfo struct {
	AttachmentID   string `json:"attachmentId"`
	Filename       string `json:"filename"`
	MimeType       string `json:"mimeType"`
	Size           int64  `json:"size"`
	Revision       uint64 `json:"revision"`
	CreatedAt      int64  `json:"createdAt"`
	UpdatedAt      int64  `json:"updatedAt"`
	CleanupPending bool   `json:"cleanupPending"`
}

type ChannelAssets struct {
	owner, user string
	manage      bool
}

func NewChannelAssets(scope *ResolvedChannelExtensionScope, user string, write bool) (*ChannelAssets, error) {
	if write && scope.WorldID != "" && worldRoleEquals(scope.WorldID, user, model.WorldRoleSpectator) {
		return nil, ErrAssetDenied
	}
	data, err := json.Marshal(scope.StorageOwner)
	if err != nil {
		return nil, err
	}
	return &ChannelAssets{owner: fmt.Sprintf("%x", sha256.Sum256(data)), user: user,
		manage: HasChannelExtensionCapability(scope.Capabilities, "attachments.manage") && IsWorldAdmin(scope.WorldID, user)}, nil
}

type assetRow struct {
	model.AttachmentModel
	Revision uint64
}

func (r assetRow) info() ChannelAssetInfo {
	return ChannelAssetInfo{AttachmentID: r.ID, Filename: r.Filename, MimeType: r.MimeType, Size: r.Size, Revision: r.Revision,
		CreatedAt: r.CreatedAt.UnixMilli(), UpdatedAt: r.UpdatedAt.UnixMilli()}
}

func (a *ChannelAssets) query() *gorm.DB {
	return model.GetDB().Table("attachments").Select("attachments.*, ca.revision").
		Joins("JOIN channel_attachments ca ON ca.attachment_id = attachments.id").
		Where("ca.owner_key = ? AND attachments.object_key LIKE ?", a.owner, model.ChannelAttachmentPrefix+"%")
}

func (a *ChannelAssets) List(cursor string, limit int) ([]ChannelAssetInfo, string, error) {
	if limit < 1 || limit > 100 {
		limit = 50
	}
	var rows []assetRow
	err := a.query().Where("attachments.id > ?", cursor).Order("attachments.id ASC").Limit(limit + 1).Find(&rows).Error
	if err != nil {
		return nil, "", err
	}
	next := ""
	if len(rows) > limit {
		next = rows[limit-1].ID
		rows = rows[:limit]
	}
	items := make([]ChannelAssetInfo, 0, len(rows))
	for _, r := range rows {
		items = append(items, r.info())
	}
	return items, next, nil
}

func (a *ChannelAssets) find(id string) (assetRow, error) {
	var row assetRow
	err := a.query().Where("attachments.id = ?", id).Limit(1).Find(&row).Error
	if err == nil && (row.ID != id || !row.IsChannelManaged() || row.IsTTSManaged()) {
		err = ErrAssetMissing
	}
	return row, err
}

func (a *ChannelAssets) Get(id string) (ChannelAssetInfo, error) {
	row, err := a.find(id)
	return row.info(), err
}

// A new immutable object is uploaded before CAS. The old key only becomes
// eligible for physical cleanup when the replacement transaction commits.
func (a *ChannelAssets) Mutate(ctx context.Context, id string, expected *uint64, file *model.AttachmentModel, tempPath string) (ChannelAssetInfo, error) {
	var old assetRow
	if id != "" {
		var err error
		old, err = a.find(id)
		if err != nil {
			return ChannelAssetInfo{}, err
		}
		if old.UserID != a.user && !a.manage {
			return ChannelAssetInfo{}, ErrAssetDenied
		}
		if expected != nil && *expected != old.Revision {
			return ChannelAssetInfo{}, ErrAssetConflict
		}
	} else if file == nil {
		return ChannelAssetInfo{}, ErrAssetMissing
	}
	manager := GetStorageManager()
	if manager == nil {
		return ChannelAssetInfo{}, errors.New("storage unavailable")
	}
	if file != nil {
		result, err := manager.UploadAttachment(ctx, storage.UploadInput{ObjectKey: model.ChannelAttachmentPrefix + utils.NewID(), LocalPath: tempPath, ContentType: file.MimeType})
		if err != nil {
			return ChannelAssetInfo{}, err
		}
		file.StorageType = convertBackendToModel(result.Backend)
		file.ObjectKey, file.ExternalURL = result.ObjectKey, result.PublicURL
		file.ID, file.UserID, file.CreatedAt = old.ID, old.UserID, old.CreatedAt
		if id == "" {
			file.ID, file.UserID = utils.NewID(), a.user
		}
		file.UpdatedAt = time.Now().UTC()
	}
	job := model.ChannelAttachmentCleanup{ObjectKey: old.ObjectKey, StorageType: old.StorageType}
	err := model.GetDB().Transaction(func(tx *gorm.DB) error {
		if id == "" {
			if err := tx.Create(file).Error; err != nil {
				return err
			}
			return tx.Create(&model.ChannelAttachment{AttachmentID: file.ID, OwnerKey: a.owner, Revision: 1}).Error
		}
		cas := tx.Model(&model.ChannelAttachment{}).Where("attachment_id = ? AND owner_key = ? AND revision = ?", id, a.owner, old.Revision)
		if file == nil {
			cas = cas.Delete(&model.ChannelAttachment{})
		} else {
			cas = cas.Update("revision", old.Revision+1)
		}
		if cas.Error != nil {
			return cas.Error
		}
		if cas.RowsAffected != 1 {
			return ErrAssetConflict
		}
		q := tx.Model(&model.AttachmentModel{}).Where("id = ? AND object_key = ? AND user_id = ?", id, old.ObjectKey, old.UserID)
		if file == nil {
			q = q.Unscoped().Delete(&model.AttachmentModel{})
		} else {
			q = q.UpdateColumns(map[string]any{"filename": file.Filename, "hash": file.Hash, "mime_type": file.MimeType, "size": file.Size,
				"is_animated": file.IsAnimated, "storage_type": file.StorageType, "object_key": file.ObjectKey, "external_url": file.ExternalURL, "updated_at": file.UpdatedAt})
		}
		if q.Error != nil {
			return q.Error
		}
		if q.RowsAffected != 1 {
			return ErrAssetConflict
		}
		return tx.Create(&job).Error
	})
	if err != nil {
		if file != nil {
			orphan := model.ChannelAttachmentCleanup{ObjectKey: file.ObjectKey, StorageType: file.StorageType}
			if e := model.GetDB().Create(&orphan).Error; e != nil {
				log.Print("channel attachment: failed to queue compensation")
			}
			cleanupChannelObject(ctx, orphan)
		}
		return ChannelAssetInfo{}, err
	}
	info := old.info()
	if file != nil {
		info = assetRow{AttachmentModel: *file, Revision: old.Revision + 1}.info()
	}
	info.CleanupPending = id != "" && !cleanupChannelObject(ctx, job)
	return info, nil
}

func cleanupChannelObject(ctx context.Context, job model.ChannelAttachmentCleanup) bool {
	manager := GetStorageManager()
	key, ok := strings.CutPrefix(job.ObjectKey, model.ChannelAttachmentPrefix)
	if !ok || key == "" || strings.ContainsAny(key, "./\\") || manager == nil {
		return false
	}
	db := model.GetDB()
	var refs int64
	if db.Unscoped().Model(&model.AttachmentModel{}).Where("object_key = ?", job.ObjectKey).Count(&refs).Error != nil {
		return false
	}
	if refs == 0 {
		if job.StorageType == model.StorageS3 && !manager.HasRemote() {
			return false
		}
		if err := manager.Delete(ctx, convertModelToBackend(job.StorageType), job.ObjectKey); err != nil {
			return false
		}
	}
	return db.Delete(&job).Error == nil
}

func retryChannelAttachmentCleanup(ctx context.Context) {
	if GetStorageManager() == nil {
		return
	}
	var jobs []model.ChannelAttachmentCleanup
	if model.GetDB().Order("object_key").Limit(128).Find(&jobs).Error != nil {
		log.Print("channel attachment: failed to load cleanup queue")
		return
	}
	for _, job := range jobs {
		if ctx.Err() != nil {
			return
		}
		if !cleanupChannelObject(ctx, job) {
			log.Print("channel attachment: cleanup pending")
		}
	}
}
