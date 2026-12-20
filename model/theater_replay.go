package model

import (
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	TheaterReplayTakeStatusRecording = "recording"
	TheaterReplayTakeStatusStopped   = "stopped"

	TheaterReplayEventKindKeyframe  = "keyframe"
	TheaterReplayEventKindStageDiff = "stage_diff"
	TheaterReplayEventKindAudio     = "audio"
	TheaterReplayEventKindMusic     = "network_music"
	TheaterReplayEventKindFX        = "fx"

	TheaterReplayResourceKindTheater = "theater_resource"
	TheaterReplayResourceKindAudio   = "audio_asset"
)

type TheaterReplayArchiveModel struct {
	StringPKBaseModel
	WorldID      string  `json:"worldId" gorm:"size:100;not null;uniqueIndex:udx_theater_replay_archive_world"`
	ShareEnabled bool    `json:"shareEnabled" gorm:"not null;default:false"`
	ShareSlug    *string `json:"-" gorm:"size:64;uniqueIndex:udx_theater_replay_archive_slug"`
	CreatedBy    string  `json:"createdBy" gorm:"size:100;not null;default:''"`
}

func (*TheaterReplayArchiveModel) TableName() string { return "theater_replay_archives" }

type TheaterReplayTakeModel struct {
	StringPKBaseModel
	WorldID         string     `json:"worldId" gorm:"size:100;not null;index:idx_theater_replay_take_world_status,priority:1;index:idx_theater_replay_take_world_channel,priority:1"`
	ChannelID       string     `json:"channelId" gorm:"size:100;not null;index:idx_theater_replay_take_world_channel,priority:2;index"`
	Status          string     `json:"status" gorm:"size:16;not null;index:idx_theater_replay_take_world_status,priority:2"`
	StartAfterMsgID string     `json:"startAfterMsgId" gorm:"size:100;not null;default:''"`
	EndMsgID        string     `json:"endMsgId" gorm:"size:100;not null;default:''"`
	BaseEventID     int64      `json:"baseEventId" gorm:"not null;default:0"`
	StartedAt       time.Time  `json:"startedAt" gorm:"not null"`
	StoppedAt       *time.Time `json:"stoppedAt,omitempty"`
	CreatedBy       string     `json:"createdBy" gorm:"size:100;not null;default:''"`
}

func (*TheaterReplayTakeModel) TableName() string { return "theater_replay_takes" }

type TheaterReplayEventModel struct {
	ID      int64     `json:"id" gorm:"primaryKey;autoIncrement;index:idx_theater_replay_event_world_id,priority:2"`
	WorldID string    `json:"worldId" gorm:"size:100;not null;index:idx_theater_replay_event_world_id,priority:1"`
	At      time.Time `json:"at" gorm:"not null"`
	Kind    string    `json:"kind" gorm:"size:32;not null"`
	Anchors string    `json:"anchors" gorm:"not null"`
	Payload []byte    `json:"payload" gorm:"not null"`
}

func (*TheaterReplayEventModel) TableName() string { return "theater_replay_events" }

type TheaterReplayResourceRefModel struct {
	WorldID    string    `json:"worldId" gorm:"primaryKey;size:100"`
	Kind       string    `json:"kind" gorm:"primaryKey;size:32;index:idx_theater_replay_ref_kind_res,priority:1"`
	ResourceID string    `json:"resourceId" gorm:"primaryKey;size:128;index:idx_theater_replay_ref_kind_res,priority:2"`
	CreatedAt  time.Time `json:"createdAt"`
}

func (*TheaterReplayResourceRefModel) TableName() string { return "theater_replay_resource_refs" }

func TheaterReplayHoldSnapshotID(worldID string) string {
	return "replay:" + strings.TrimSpace(worldID)
}

func TheaterReplayUpsertResourceRefs(conn *gorm.DB, refs []TheaterReplayResourceRefModel) error {
	if conn == nil || len(refs) == 0 {
		return nil
	}
	return conn.Clauses(clause.OnConflict{DoNothing: true}).Create(&refs).Error
}

func TheaterReplayUpsertResourceHolds(conn *gorm.DB, holds []TheaterResourceHoldModel) error {
	if conn == nil || len(holds) == 0 {
		return nil
	}
	return conn.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "resource_id"}, {Name: "snapshot_id"}},
		DoNothing: true,
	}).Create(&holds).Error
}
