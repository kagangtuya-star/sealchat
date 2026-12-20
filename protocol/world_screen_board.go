package protocol

import "encoding/json"

// The world screen board is the shared, screen-space annotation layer drawn
// over the SealChat page. It is persisted in the world board table under its
// own key and is never readable through the clue board routes.
const (
	WorldScreenBoardKey        = "screen"
	WorldScreenBoardVersion    = 1
	WorldScreenBoardFrameWidth = 1600
)

// WorldScreenBoardFrame is the logical drawing frame. Every client maps
// this frame into its own viewport, so the document never stores device pixels.
type WorldScreenBoardFrame struct {
	Contain bool    `json:"contain,omitempty"`
	Width   float64 `json:"width"`
	Height  float64 `json:"height"`
}

type WorldScreenBoardPresentation struct {
	Epoch          int64  `json:"epoch"` // Revision of the last start, end or clear.
	Active         bool   `json:"active"`
	PresenterID    string `json:"presenterId,omitempty"`
	StartedAt      int64  `json:"startedAt,omitempty"`
	MembersCanDraw bool   `json:"membersCanDraw"`
}

type WorldScreenBoardDocument struct {
	Version      int                          `json:"version"`
	Frame        WorldScreenBoardFrame        `json:"frame"`
	Presentation WorldScreenBoardPresentation `json:"presentation"`
	Quickdraw    *WorldClueBoardQuickdraw     `json:"quickdraw"`
	// Owners maps Quickdraw record IDs to the member that created them.
	Owners map[string]string `json:"owners"`
}

type WorldScreenBoardOperationType string

const (
	WorldScreenBoardQuickdrawDiff      WorldScreenBoardOperationType = "quickdraw.diff"
	WorldScreenBoardClear              WorldScreenBoardOperationType = "board.clear"
	WorldScreenBoardPresentationStart  WorldScreenBoardOperationType = "presentation.start"
	WorldScreenBoardPresentationEnd    WorldScreenBoardOperationType = "presentation.end"
	WorldScreenBoardPresentationUpdate WorldScreenBoardOperationType = "presentation.update"
)

type WorldScreenBoardOperation struct {
	SourceID       string                        `json:"sourceId,omitempty"`
	SourceRevision int64                         `json:"sourceRevision,omitempty"`
	BaseRevision   *int64                        `json:"baseRevision,omitempty"`
	ID             string                        `json:"id"`
	Type           WorldScreenBoardOperationType `json:"type"`
	QuickdrawDiff  json.RawMessage               `json:"quickdrawDiff,omitempty"`
	Frame          *WorldScreenBoardFrame        `json:"frame,omitempty"`
	MembersCanDraw *bool                         `json:"membersCanDraw,omitempty"`
}

// WorldScreenBoardEventPayload is broadcast after every changed revision.
// Presentation always reflects the state after Revision; Operation is omitted
// when it exceeds the realtime size budget, and clients then reload.
type WorldScreenBoardEventPayload struct {
	WorldID      string                       `json:"worldId"`
	Revision     int64                        `json:"revision"`
	UpdatedBy    string                       `json:"updatedBy,omitempty"`
	ClientID     string                       `json:"clientId,omitempty"`
	Operation    *WorldScreenBoardOperation   `json:"operation,omitempty"`
	Presentation WorldScreenBoardPresentation `json:"presentation"`
	Frame        WorldScreenBoardFrame        `json:"frame"`
}

type WorldScreenBoardResponse struct {
	WorldID   string `json:"worldId"`
	Revision  int64  `json:"revision"`
	UpdatedAt int64  `json:"updatedAt"`
	// Document is omitted by summary reads, which only carry presentation state.
	Document      *WorldScreenBoardDocument    `json:"document,omitempty"`
	Presentation  WorldScreenBoardPresentation `json:"presentation"`
	Frame         WorldScreenBoardFrame        `json:"frame"`
	CanManage     bool                         `json:"canManage"`
	CanContribute bool                         `json:"canContribute"`
}

type WorldScreenBoardWriteResult struct {
	WorldID   string `json:"worldId"`
	Revision  int64  `json:"revision"`
	UpdatedAt int64  `json:"updatedAt"`
	Changed   bool   `json:"changed"`
}
