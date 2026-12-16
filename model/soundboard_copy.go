package model

// SoundboardCopyJob holds the snapshot until the browser confirms local delivery.
type SoundboardCopyJob struct {
	StringPKBaseModel
	ActorID       string `gorm:"size:64;uniqueIndex:idx_board_request;index:idx_board_inbox"`
	RequestID     string `gorm:"size:64;uniqueIndex:idx_board_request"`
	SourceWorldID string
	TargetWorldID string
	TargetName    string
	Status        string `gorm:"size:16;index:idx_board_inbox;index:idx_board_queue"`
	Lease         string `gorm:"size:24"`
	Total         int
	Completed     int
	Payload       string `gorm:"size:1048576"`
	Plan          string `gorm:"size:4194304"`
	Failure       string
}
