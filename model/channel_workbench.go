package model

import (
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const ChannelDisplayModeWorkbench = "workbench"

// 旧的布局与演示字段仅用于升级回填；新写入只更新设计表。
type ChannelWorkbenchModel struct {
	ActiveDesignID       string    `gorm:"size:100;not null;default:''"`
	SwitchRevision       uint64    `gorm:"not null;default:0"`
	ChannelID            string    `json:"channelId" gorm:"primaryKey;size:100"`
	WorldID              string    `json:"worldId" gorm:"size:100;index"`
	SchemaVersion        int       `json:"schemaVersion" gorm:"not null;default:1"`
	LayoutJSON           string    `json:"-" gorm:"type:text"`
	LayoutRevision       uint64    `json:"layoutRevision" gorm:"not null;default:0"`
	PresentationJSON     string    `json:"-" gorm:"type:text"`
	PresentationRevision uint64    `json:"presentationRevision" gorm:"not null;default:0"`
	UpdatedBy            string    `json:"updatedBy" gorm:"size:100"`
	CreatedAt            time.Time `json:"createdAt"`
	UpdatedAt            time.Time `json:"updatedAt"`
}

func (*ChannelWorkbenchModel) TableName() string {
	return "channel_workbenches"
}

type ChannelWorkbenchDesign struct {
	ID                   string `gorm:"primaryKey;size:100"`
	ChannelID            string `gorm:"size:100;not null;index"`
	Name                 string `gorm:"size:100;not null"`
	SortOrder            int
	UserSelectable       bool   `gorm:"not null;default:false"`
	SchemaVersion        int    `gorm:"not null;default:1"`
	LayoutJSON           string `gorm:"type:text"`
	LayoutRevision       uint64 `gorm:"not null;default:0"`
	PresentationJSON     string `gorm:"type:text"`
	PresentationRevision uint64 `gorm:"not null;default:0"`
	UpdatedBy            string `gorm:"size:100"`
	CreatedAt            time.Time
	UpdatedAt            time.Time
}

func (*ChannelWorkbenchDesign) TableName() string { return "channel_workbench_designs" }

// A stable initial ID also identifies the legacy browser storage namespace.
func BackfillWorkbenchDesigns(conn *gorm.DB) error {
	for {
		var batch []ChannelWorkbenchModel
		if err := conn.Where("active_design_id = ?", "").Order("channel_id").Limit(100).Find(&batch).Error; err != nil || len(batch) == 0 {
			return err
		}
		if err := conn.Transaction(func(tx *gorm.DB) error {
			for _, old := range batch {
				d := ChannelWorkbenchDesign{ID: old.ChannelID, ChannelID: old.ChannelID, Name: "默认",
					SchemaVersion: old.SchemaVersion, LayoutJSON: old.LayoutJSON, LayoutRevision: old.LayoutRevision,
					PresentationJSON: old.PresentationJSON, PresentationRevision: old.PresentationRevision,
					UpdatedBy: old.UpdatedBy, CreatedAt: old.CreatedAt, UpdatedAt: old.UpdatedAt}
				if err := tx.Create(&d).Error; err != nil {
					return err
				}
				if err := tx.Model(&old).UpdateColumn("active_design_id", d.ID).Error; err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}
}

// Serialize design membership, switching and initial creation on the channel row.
func LockWorkbench(tx *gorm.DB, channelID, worldID, userID string) (*ChannelWorkbenchModel, error) {
	seed := ChannelWorkbenchModel{ChannelID: channelID, WorldID: worldID, ActiveDesignID: channelID, UpdatedBy: userID}
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&seed).Error; err != nil {
		return nil, err
	}
	var state ChannelWorkbenchModel
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("channel_id", "active_design_id", "switch_revision").Where("channel_id = ?", channelID).Take(&state).Error; err != nil {
		return nil, err
	}
	if state.ActiveDesignID == channelID && state.SwitchRevision == 0 {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&ChannelWorkbenchDesign{ID: channelID, ChannelID: channelID, Name: "默认", UpdatedBy: userID}).Error; err != nil {
			return nil, err
		}
	}
	return &state, nil
}

func ChannelWorkbenchGet(conn *gorm.DB, channelID string, designIDs ...string) (*ChannelWorkbenchDesign, error) {
	if conn == nil {
		conn = db
	}
	channelID = strings.TrimSpace(channelID)
	if channelID == "" {
		return nil, nil
	}
	var record ChannelWorkbenchDesign
	q := conn.Where("channel_id = ?", channelID)
	if len(designIDs) > 0 && designIDs[0] != "" {
		q = q.Where("id = ?", designIDs[0])
	} else {
		q = q.Where("id = (?)", conn.Model(&ChannelWorkbenchModel{}).Select("active_design_id").Where("channel_id = ?", channelID))
	}
	if err := q.Limit(1).Find(&record).Error; err != nil {
		return nil, err
	}
	if record.ChannelID == "" {
		return nil, nil
	}
	return &record, nil
}

// ChannelWorkbenchLayoutCompareAndSet writes a new layout only when the stored
// layout revision still equals expectedRevision. A missing row is created only
// for expectedRevision 0; a concurrent create surfaces as applied=false.
func ChannelWorkbenchLayoutCompareAndSet(conn *gorm.DB, channelID, worldID string, schemaVersion int, layoutJSON string, expectedRevision uint64, updatedBy, designID string) (applied bool, err error) {
	if conn == nil {
		conn = db
	}
	err = conn.Transaction(func(tx *gorm.DB) error {
		state, err := LockWorkbench(tx, channelID, worldID, updatedBy)
		if err != nil {
			return err
		}
		if designID == "" {
			if state.SwitchRevision != 0 {
				return nil
			}
			designID = state.ActiveDesignID
		}
		result := tx.Model(&ChannelWorkbenchDesign{}).
			Where("channel_id = ? AND id = ? AND layout_revision = ?", channelID, designID, expectedRevision).
			Updates(map[string]any{
				"schema_version":  schemaVersion,
				"layout_json":     layoutJSON,
				"layout_revision": gorm.Expr("layout_revision + 1"),
				"updated_by":      updatedBy,
				"updated_at":      time.Now(),
			})
		applied = result.RowsAffected == 1
		return result.Error
	})
	return applied, err
}

// ChannelWorkbenchPresentationCompareAndSet updates only the shared presentation state.
func ChannelWorkbenchPresentationCompareAndSet(conn *gorm.DB, channelID, designID, presentationJSON string, expectedRevision, layoutRevision uint64, updatedBy string) (bool, error) {
	if conn == nil {
		conn = db
	}
	result := conn.Model(&ChannelWorkbenchDesign{}).
		Where("channel_id = ? AND id = ? AND presentation_revision = ? AND layout_revision = ?", channelID, designID, expectedRevision, layoutRevision).
		Updates(map[string]any{
			"presentation_json":     presentationJSON,
			"presentation_revision": gorm.Expr("presentation_revision + 1"),
			"updated_by":            updatedBy,
			"updated_at":            time.Now(),
		})
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected == 1, nil
}

func ChannelDisplayModeSet(channelID, displayMode string) error {
	return db.Model(&ChannelModel{}).
		Where("id = ?", channelID).
		Updates(map[string]any{"display_mode": displayMode}).Error
}
