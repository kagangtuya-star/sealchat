package protocol

const (
	EventWorldPresentationUpdated EventName = "world-presentation-updated"
	EventWorldPresentationPlay    EventName = "world-presentation-play"
)

type WorldPresentationPlayback struct {
	Scope         string                `json:"scope,omitempty"`
	WorldID       string                `json:"worldId"`
	ChannelID     string                `json:"channelId"`
	Revision      string                `json:"revision"`
	Kind          string                `json:"kind"`
	TargetID      string                `json:"targetId"`
	ExecutionID   string                `json:"executionId"`
	SceneRevision int64                 `json:"sceneRevision,omitempty"`
	Progress      *PresentationProgress `json:"progress,omitempty"`
}

type PresentationProgress struct {
	ID     string `json:"id"`
	Step   int    `json:"step"`
	Total  int    `json:"total"`
	Paused bool   `json:"paused"`
}
