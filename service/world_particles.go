package service

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"sealchat/model"
)

type ParticleSettings struct {
	Version  int               `json:"version"`
	Overlays []ParticleBinding `json:"overlays"`
}

type ParticleBinding struct {
	Version int    `json:"version"`
	ID      string `json:"id"`
	TheaterSceneOverlayPresetItem
	Media *model.ForegroundMedia `json:"media,omitempty"`
}

var particleEffectID = regexp.MustCompile(`^(weather|environment|lighting|magic|special)\.[a-z0-9.-]{1,100}$`)

func (p WorldGlassPreset) MarshalJSON() ([]byte, error) {
	if p.Particles == nil {
		type glass WorldGlassPreset
		return json.Marshal(glass(p))
	}
	return json.Marshal(struct {
		ID        string            `json:"id"`
		WorldID   string            `json:"worldId"`
		Name      string            `json:"name"`
		SortOrder int               `json:"sortOrder"`
		Settings  *ParticleSettings `json:"settings"`
	}{p.ID, p.WorldID, p.Name, p.SortOrder, p.Particles})
}

func saveParticlePreset(tx *gorm.DB, p model.WorldGlassPresetModel, user string, in WorldGlassPresetInput) (WorldGlassPreset, error) {
	var settings ParticleSettings
	invalid := WorldGlassPreset{}
	if len(in.Settings) > 65535 || json.Unmarshal(in.Settings, &settings) != nil || settings.Version != 1 ||
		settings.Overlays == nil || (p.ID != "" && len(settings.Overlays) == 0) || len(settings.Overlays) > 12 {
		return invalid, ErrWorldGlassInvalid
	}
	seen := map[string]bool{}
	var ids []string
	for i := range settings.Overlays {
		b := &settings.Overlays[i]
		if b.Version != 1 || strings.TrimSpace(b.ID) == "" || len(b.ID) > 128 || seen[b.ID] || b.Layer != "" || normalizeTheaterSceneOverlayPresetItem(&b.TheaterSceneOverlayPresetItem, i) != nil {
			return invalid, ErrWorldGlassInvalid
		}
		seen[b.ID] = true
		for key, v := range b.Params {
			s, _ := v.(string)
			if key == "__proto__" || key == "constructor" || key == "prototype" || utf8.RuneCountInString(s) > 512 {
				return invalid, ErrWorldGlassInvalid
			}
		}
		if b.EffectID == "custom.media" {
			if b.Media == nil || len(b.Media.AttachmentID) != 16 || len(ids) >= 3 {
				return invalid, ErrWorldGlassInvalid
			}
			ids = append(ids, b.Media.AttachmentID)
		} else if b.Media != nil || !particleEffectID.MatchString(b.EffectID) {
			return invalid, ErrWorldGlassInvalid
		}
	}
	if p.ID != "" {
		if err := releaseParticleAssets(tx, p); err != nil {
			return invalid, err
		}
	}
	if len(ids) > 0 {
		var assets []model.ParticleAsset
		if err := tx.Where("world_id = ? AND is_fallback = ? AND id IN ?", p.WorldID, false, ids).Find(&assets).Error; err != nil {
			return invalid, err
		}
		for _, b := range settings.Overlays {
			if b.Media == nil {
				continue
			}
			b.Media.MimeType = ""
			for _, a := range assets {
				if a.ID == b.Media.AttachmentID {
					b.Media.MimeType = a.MimeType
					b.Media.FallbackAttachmentID = a.FallbackID
					if a.FallbackID != "" {
						ids = append(ids, a.FallbackID)
					}
				}
			}
			if b.Media.MimeType == "" {
				return invalid, ErrWorldGlassInvalid
			}
		}
		// Count once per preset, even when several layers use the same file.
		unique := make(map[string]bool)
		for _, id := range ids {
			unique[id] = true
		}
		result := tx.Model(&model.ParticleAsset{}).Where("world_id = ? AND deleting = ? AND id IN ?", p.WorldID, false, ids).
			Updates(map[string]any{"references_count": gorm.Expr("references_count + 1"), "expires_at": nil})
		if result.Error != nil {
			return invalid, result.Error
		}
		if result.RowsAffected != int64(len(unique)) {
			return invalid, ErrWorldGlassInvalid
		}
	}
	encoded, err := json.Marshal(settings)
	if err != nil || len(encoded) > 65535 {
		return invalid, ErrWorldGlassInvalid
	}
	if in.SortOrder != nil {
		p.SortOrder = *in.SortOrder
	}
	p.SettingsJSON = string(encoded)
	p.UpdatedBy = user
	if p.ID == "" {
		err = Particles.presets(tx).Omit("AttachmentID").Create(&p).Error
	} else {
		err = Particles.presets(tx).Model(&p).Updates(map[string]any{"name": p.Name, "settings_json": p.SettingsJSON, "sort_order": p.SortOrder, "updated_by": user}).Error
	}
	return WorldGlassPreset{WorldGlassPresetModel: p, Particles: &settings}, err
}

const particleAssetGrace = 24 * time.Hour

func releaseParticleAssets(tx *gorm.DB, p model.WorldGlassPresetModel) error {
	var settings ParticleSettings
	if err := json.Unmarshal([]byte(p.SettingsJSON), &settings); err != nil {
		return err
	}
	var ids []string
	for _, b := range settings.Overlays {
		if b.Media != nil {
			ids = append(ids, b.Media.AttachmentID, b.Media.FallbackAttachmentID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	return tx.Model(&model.ParticleAsset{}).Where("world_id = ? AND references_count > 0 AND id IN ?", p.WorldID, ids).
		Updates(map[string]any{
			"expires_at":       gorm.Expr("CASE WHEN references_count = 1 THEN ? ELSE NULL END", time.Now().Add(particleAssetGrace)),
			"references_count": gorm.Expr("references_count - 1"),
		}).Error
}

func cleanupParticleAssets(now time.Time) (int64, error) {
	db := model.GetDB()
	var batch []model.ParticleAsset
	const expired = "world_id <> '' AND references_count = 0 AND expires_at <= ? AND id NOT IN (SELECT resource_id FROM theater_replay_resource_refs WHERE kind = 'particle')"
	if err := db.Where(expired, now).Order("expires_at").Limit(100).Find(&batch).Error; err != nil {
		return 0, err
	}
	var count int64
	for _, a := range batch {
		// Claim before doing storage I/O. A failed delete stays eligible for retry.
		if !a.Deleting {
			claim := db.Model(&a).Where(expired, now).Where("deleting = ?", false).Update("deleting", true)
			if claim.Error != nil {
				return count, claim.Error
			}
			if claim.RowsAffected == 0 {
				continue
			}
		}
		if err := GetStorageManager().Delete(context.Background(), convertModelToBackend(a.StorageType), a.ObjectKey); err != nil {
			return count, err
		}
		if err := db.Delete(&a).Error; err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

func ParticleAssetForUser(id, user string) (*model.AttachmentModel, error) {
	var asset model.ParticleAsset
	if err := model.GetDB().Where("id = ? AND deleting = ?", id, false).Take(&asset).Error; err != nil {
		return nil, err
	}
	if asset.WorldID != "" {
		if _, err := WorldGlassAccess(asset.WorldID, user, false); err != nil {
			return nil, err
		}
	} else if user == "" || asset.UserID != user {
		return nil, ErrWorldGlassDenied
	}
	return &model.AttachmentModel{Size: asset.Size, MimeType: asset.MimeType, StorageType: asset.StorageType, ObjectKey: asset.ObjectKey}, nil
}
