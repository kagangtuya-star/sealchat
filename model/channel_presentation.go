package model

// The live copy is independent of both the world presets and the collaborative board.
type ChannelPresentation struct {
	ChannelID string `gorm:"primaryKey;size:100"`
	WorldID   string `gorm:"size:100;not null;index"`
	Revision  int64  `gorm:"not null"`
	SceneJSON string `gorm:"not null"`
}
