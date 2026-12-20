package service

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"sealchat/model"
	"sealchat/protocol"
)

// The screen board reuses the world board table, Quickdraw record validation
// and optimistic revision protocol of the shared clue board, but owns a
// separate document contract: it has no clue placements or relations, it is
// always world-shared, and edits are bound to a live presentation.
const (
	WorldScreenBoardMaxRecords        = 4000
	screenReceiptWindow               = 256
	worldScreenBoardMinFrameHeight    = 400.0
	worldScreenBoardMaxFrameHeight    = 4000.0
	worldScreenBoardDefaultFrameRatio = 16.0 / 9.0
)

var (
	ErrWorldScreenBoardInactive = errors.New("world screen board presentation is not active")
	ErrWorldScreenBoardStale    = errors.New("screen board operation is obsolete")
)

// Receipts share the document's atomic revision write but are never sent to clients.
type storedScreenBoard struct {
	protocol.WorldScreenBoardDocument
	Receipts []string `json:"receipts,omitempty"`
}

type WorldScreenBoardOperationInput struct {
	ClientID  string                             `json:"clientId"`
	Operation protocol.WorldScreenBoardOperation `json:"operation"`
}

type WorldScreenBoardApplyResult struct {
	protocol.WorldScreenBoardWriteResult
	Presentation protocol.WorldScreenBoardPresentation
	Frame        protocol.WorldScreenBoardFrame
}

func defaultWorldScreenBoardFrame() protocol.WorldScreenBoardFrame {
	return protocol.WorldScreenBoardFrame{
		Width:  protocol.WorldScreenBoardFrameWidth,
		Height: math.Round(protocol.WorldScreenBoardFrameWidth / worldScreenBoardDefaultFrameRatio),
	}
}

func EmptyWorldScreenBoardDocument() protocol.WorldScreenBoardDocument {
	return protocol.WorldScreenBoardDocument{
		Version:      protocol.WorldScreenBoardVersion,
		Frame:        defaultWorldScreenBoardFrame(),
		Presentation: protocol.WorldScreenBoardPresentation{MembersCanDraw: true},
		Quickdraw:    nil,
		Owners:       map[string]string{},
	}
}

func validWorldScreenBoardFrame(frame protocol.WorldScreenBoardFrame) bool {
	return frame.Width == protocol.WorldScreenBoardFrameWidth &&
		!math.IsNaN(frame.Height) && !math.IsInf(frame.Height, 0) &&
		frame.Height >= worldScreenBoardMinFrameHeight && frame.Height <= worldScreenBoardMaxFrameHeight
}

// worldScreenBoardRecords decodes the persisted Quickdraw records. Records are
// kept raw so the server never rewrites engine fields it does not understand.
func worldScreenBoardRecords(document protocol.WorldScreenBoardDocument) (map[string]json.RawMessage, error) {
	if document.Quickdraw == nil {
		return map[string]json.RawMessage{}, nil
	}
	var snapshot struct {
		Document struct {
			Store map[string]json.RawMessage `json:"store"`
		} `json:"document"`
	}
	if json.Unmarshal(document.Quickdraw.Snapshot, &snapshot) != nil || snapshot.Document.Store == nil {
		return nil, ErrWorldClueBoardUnsupported
	}
	return snapshot.Document.Store, nil
}

func setWorldScreenBoardRecords(document *protocol.WorldScreenBoardDocument, records map[string]json.RawMessage) error {
	if len(records) == 0 {
		document.Quickdraw = nil
		return nil
	}
	store, err := json.Marshal(records)
	if err != nil {
		return ErrWorldClueBoardInvalid
	}
	document.Quickdraw = &protocol.WorldClueBoardQuickdraw{
		EngineVersion: protocol.WorldClueBoardQuickdrawV020,
		Snapshot:      json.RawMessage(`{"document":{"store":` + string(store) + `}}`),
	}
	return nil
}

type screenRecord struct {
	ID, TypeName, Type, Src string
	X, Y, Rot, Z            *float64
	W, H                    float64
	Props                   *struct {
		AssetID string `json:"assetId"`
	}
}

func (r *screenRecord) validate(id string, record json.RawMessage) error {
	if validateBoardText(id, "id", 200, true) != nil || json.Unmarshal(record, r) != nil || r.ID != id {
		return ErrWorldClueBoardInvalid
	}
	if r.TypeName == "asset" {
		if !screenSource.MatchString(r.Src) || r.W <= 0 || r.H <= 0 || r.W > 32768 || r.H > 32768 {
			return ErrWorldClueBoardInvalid
		}
		return nil
	}
	if r.TypeName != "shape" || r.X == nil || r.Y == nil || r.Rot == nil || r.Z == nil || r.Props == nil {
		return ErrWorldClueBoardInvalid
	}
	switch r.Type {
	case "draw", "highlight", "geo", "arrow", "line", "text", "note":
	case "image":
		if r.Props.AssetID == "" {
			return ErrWorldClueBoardInvalid
		}
	default:
		return ErrWorldClueBoardInvalid
	}
	return nil
}

func validateWorldScreenBoardRecord(id string, record json.RawMessage) error {
	return new(screenRecord).validate(id, record)
}

func validateWorldScreenBoardDocument(raw []byte) (protocol.WorldScreenBoardDocument, []string, error) {
	if len(raw) == 0 {
		return protocol.WorldScreenBoardDocument{}, nil, ErrWorldClueBoardInvalid
	}
	if len(raw) > WorldClueBoardMaxDocumentBytes+screenReceiptWindow*(sha256.Size*2+3)+len(`,"receipts":[]`) {
		return protocol.WorldScreenBoardDocument{}, nil, ErrWorldClueBoardTooLarge
	}
	var stored storedScreenBoard
	if err := json.Unmarshal(raw, &stored); err != nil {
		return protocol.WorldScreenBoardDocument{}, nil, fmt.Errorf("%w: screen document is invalid", ErrWorldClueBoardInvalid)
	}
	document := stored.WorldScreenBoardDocument
	if document.Version != protocol.WorldScreenBoardVersion {
		return protocol.WorldScreenBoardDocument{}, nil, fmt.Errorf("%w: unsupported screen document version", ErrWorldClueBoardInvalid)
	}
	if !validWorldScreenBoardFrame(document.Frame) {
		return protocol.WorldScreenBoardDocument{}, nil, fmt.Errorf("%w: screen frame is invalid", ErrWorldClueBoardInvalid)
	}
	if document.Owners == nil {
		document.Owners = map[string]string{}
	}
	records, err := worldScreenBoardRecords(document)
	if err != nil {
		return protocol.WorldScreenBoardDocument{}, nil, err
	}
	if len(records) > WorldScreenBoardMaxRecords {
		return protocol.WorldScreenBoardDocument{}, nil, fmt.Errorf("%w: too many screen annotations", ErrWorldClueBoardInvalid)
	}
	for id, raw := range records {
		if err := validateWorldScreenBoardRecord(id, raw); err != nil {
			return protocol.WorldScreenBoardDocument{}, nil, err
		}
	}
	for id := range document.Owners {
		if _, exists := records[id]; !exists {
			delete(document.Owners, id)
		}
	}
	return document, stored.Receipts, nil
}

type worldScreenBoardActor struct {
	id         string
	manage     bool
	contribute bool
}

// worldScreenBoardAccess reads the actor's current world role. Owners and
// admins manage the presentation; members contribute; spectators only view.
func worldScreenBoardAccess(tx *gorm.DB, worldID, actorID string) (worldScreenBoardActor, error) {
	if err := ensureWorldClueBoardMember(tx, worldID, actorID); err != nil {
		return worldScreenBoardActor{}, err
	}
	role, err := worldClueRole(tx, worldID, actorID)
	if err != nil {
		return worldScreenBoardActor{}, err
	}
	manage := worldClueIsAdminRole(role)
	return worldScreenBoardActor{id: actorID, manage: manage, contribute: manage || role == model.WorldRoleMember}, nil
}

func (actor worldScreenBoardActor) canDraw(presentation protocol.WorldScreenBoardPresentation) bool {
	if !presentation.Active {
		return false
	}
	return actor.manage || (actor.contribute && presentation.MembersCanDraw)
}

func loadWorldScreenBoard(tx *gorm.DB, worldID string) (model.WorldClueBoardModel, protocol.WorldScreenBoardDocument, []string, error) {
	var row model.WorldClueBoardModel
	if err := tx.Where("world_id = ? AND board_key = ? AND scope = ? AND owner_user_id = ?", worldID, protocol.WorldScreenBoardKey, protocol.WorldClueBoardScopeShared, "").Limit(1).Find(&row).Error; err != nil {
		return row, protocol.WorldScreenBoardDocument{}, nil, err
	}
	if row.ID == "" {
		return row, EmptyWorldScreenBoardDocument(), nil, nil
	}
	document, receipts, err := validateWorldScreenBoardDocument([]byte(row.DocumentJSON))
	return row, document, receipts, err
}

func WorldScreenBoardGet(worldID, actorID string, summary bool) (*protocol.WorldScreenBoardResponse, error) {
	db := model.GetDB()
	actor, err := worldScreenBoardAccess(db, worldID, actorID)
	if err != nil {
		return nil, err
	}
	if summary {
		var row model.WorldClueBoardModel
		err = db.Select("id,revision,updated_at,screen_meta").Where("world_id = ? AND board_key = ? AND scope = ? AND owner_user_id = ?", worldID, protocol.WorldScreenBoardKey, "shared", "").Limit(1).Find(&row).Error
		if err != nil {
			return nil, err
		}
		var meta screenMeta
		if row.ID == "" {
			doc := EmptyWorldScreenBoardDocument()
			return &protocol.WorldScreenBoardResponse{WorldID: worldID, Presentation: doc.Presentation, Frame: doc.Frame, CanManage: actor.manage, CanContribute: actor.contribute}, nil
		}
		if json.Unmarshal([]byte(row.ScreenMeta), &meta) == nil && validWorldScreenBoardFrame(meta.Frame) {
			return &protocol.WorldScreenBoardResponse{WorldID: worldID, Revision: row.Revision, UpdatedAt: row.UpdatedAt.UnixMilli(), Presentation: meta.Presentation, Frame: meta.Frame, CanManage: actor.manage, CanContribute: actor.contribute}, nil
		}
	}
	row, document, _, err := loadWorldScreenBoard(db, worldID)
	if err != nil {
		// Never present a corrupt screen document as an empty board.
		return nil, err
	}
	response := &protocol.WorldScreenBoardResponse{
		WorldID: worldID, Revision: row.Revision, Presentation: document.Presentation, Frame: document.Frame,
		CanManage: actor.manage, CanContribute: actor.contribute,
	}
	if !row.UpdatedAt.IsZero() {
		response.UpdatedAt = row.UpdatedAt.UnixMilli()
	}
	if !summary {
		response.Document = &document
	}
	return response, nil
}

func applyWorldScreenBoardDiff(document *protocol.WorldScreenBoardDocument, actor worldScreenBoardActor, raw json.RawMessage, images *map[string]json.RawMessage) error {
	var diff worldClueBoardQuickdrawDiff
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, &diff) != nil {
		return ErrWorldClueBoardInvalid
	}
	if diff.Added == nil || diff.Removed == nil || diff.Updated == nil {
		return ErrWorldClueBoardInvalid
	}
	records, err := worldScreenBoardRecords(*document)
	if err != nil {
		return err
	}
	// Only an explicit add can create an annotation. A late update must not
	// recreate a shape already erased by another member.
	checkChange := func(id string, raw json.RawMessage) error {
		var rec screenRecord
		if err := rec.validate(id, raw); err != nil {
			return err
		}
		if rec.TypeName == "asset" || rec.Type == "image" {
			*images = records
		}
		if old, exists := records[id]; exists {
			var before screenRecord
			if err := before.validate(id, old); err != nil {
				return err
			}
			if before.TypeName != rec.TypeName || before.Type != rec.Type || before.Src != rec.Src {
				return ErrWorldClueBoardInvalid
			}
		}
		return nil
	}
	owned := func(id string) bool {
		if actor.manage {
			return true
		}
		if _, exists := records[id]; !exists {
			return true
		}
		return document.Owners[id] == actor.id
	}
	claim := func(id string) {
		if _, exists := records[id]; !exists || document.Owners[id] == "" {
			document.Owners[id] = actor.id
		}
	}
	for id, record := range diff.Removed {
		if _, dup := diff.Added[id]; dup {
			return ErrWorldClueBoardInvalid
		}
		if _, dup := diff.Updated[id]; dup {
			return ErrWorldClueBoardInvalid
		}
		if err := checkChange(id, record); err != nil {
			return err
		}
		if !owned(id) {
			return ErrWorldClueBoardDenied
		}
	}
	for id, pair := range diff.Updated {
		if _, exists := records[id]; !exists {
			return ErrWorldScreenBoardStale
		}
		if _, dup := diff.Added[id]; dup || len(pair) != 2 {
			return ErrWorldClueBoardInvalid
		}
		for _, record := range pair {
			if err := checkChange(id, record); err != nil {
				return err
			}
		}
		if !owned(id) {
			return ErrWorldClueBoardDenied
		}
	}
	for id, record := range diff.Added {
		if err := checkChange(id, record); err != nil {
			return err
		}
		if !owned(id) {
			return ErrWorldClueBoardDenied
		}
	}
	for id := range diff.Removed {
		delete(records, id)
		delete(document.Owners, id)
	}
	for id, pair := range diff.Updated {
		claim(id)
		records[id] = pair[1]
	}
	for id, record := range diff.Added {
		claim(id)
		records[id] = record
	}
	if len(records) > WorldScreenBoardMaxRecords {
		return fmt.Errorf("%w: too many screen annotations", ErrWorldClueBoardInvalid)
	}
	return setWorldScreenBoardRecords(document, records)
}

func applyWorldScreenBoardOperation(document *protocol.WorldScreenBoardDocument, actor worldScreenBoardActor, operation protocol.WorldScreenBoardOperation, now time.Time, images *map[string]json.RawMessage) error {
	if err := validateBoardText(operation.ID, "operation id", 160, true); err != nil {
		return err
	}
	switch operation.Type {
	case protocol.WorldScreenBoardQuickdrawDiff:
		if operation.Frame != nil || operation.MembersCanDraw != nil {
			return ErrWorldClueBoardInvalid
		}
		if !document.Presentation.Active {
			return ErrWorldScreenBoardInactive
		}
		if !actor.canDraw(document.Presentation) {
			return ErrWorldClueBoardDenied
		}
		return applyWorldScreenBoardDiff(document, actor, operation.QuickdrawDiff, images)
	case protocol.WorldScreenBoardClear:
		if len(operation.QuickdrawDiff) != 0 || operation.Frame != nil || operation.MembersCanDraw != nil {
			return ErrWorldClueBoardInvalid
		}
		if !actor.manage {
			return ErrWorldClueBoardDenied
		}
		document.Quickdraw = nil
		document.Owners = map[string]string{}
	case protocol.WorldScreenBoardPresentationStart:
		if len(operation.QuickdrawDiff) != 0 || operation.Frame == nil {
			return ErrWorldClueBoardInvalid
		}
		if !actor.manage {
			return ErrWorldClueBoardDenied
		}
		if !validWorldScreenBoardFrame(*operation.Frame) {
			return fmt.Errorf("%w: screen frame is invalid", ErrWorldClueBoardInvalid)
		}
		// Keep the frame while annotations exist, so a presenter with another
		// aspect ratio cannot silently move everybody's existing marks.
		if document.Quickdraw == nil {
			document.Frame = *operation.Frame
		}
		membersCanDraw := true
		if operation.MembersCanDraw != nil {
			membersCanDraw = *operation.MembersCanDraw
		}
		document.Presentation = protocol.WorldScreenBoardPresentation{
			Active: true, PresenterID: actor.id, StartedAt: now.UnixMilli(), MembersCanDraw: membersCanDraw,
		}
	case protocol.WorldScreenBoardPresentationEnd:
		if len(operation.QuickdrawDiff) != 0 || operation.Frame != nil || operation.MembersCanDraw != nil {
			return ErrWorldClueBoardInvalid
		}
		if !actor.manage {
			return ErrWorldClueBoardDenied
		}
		document.Presentation = protocol.WorldScreenBoardPresentation{MembersCanDraw: document.Presentation.MembersCanDraw}
	case protocol.WorldScreenBoardPresentationUpdate:
		if len(operation.QuickdrawDiff) != 0 || operation.Frame != nil || operation.MembersCanDraw == nil {
			return ErrWorldClueBoardInvalid
		}
		if !actor.manage {
			return ErrWorldClueBoardDenied
		}
		document.Presentation.MembersCanDraw = *operation.MembersCanDraw
	default:
		return ErrWorldClueBoardInvalid
	}
	return nil
}

// WorldScreenBoardApplyOperation applies one operation with the same
// revision-predicated write as the shared clue board. Callers that broadcast
// should serialize per world so realtime events leave in revision order.
func WorldScreenBoardApplyOperation(worldID, actorID string, input WorldScreenBoardOperationInput) (*WorldScreenBoardApplyResult, error) {
	if err := validateBoardText(input.ClientID, "client id", 160, true); err != nil {
		return nil, err
	}
	db := model.GetDB()
	for attempt := 0; attempt < 5; attempt++ {
		actor, err := worldScreenBoardAccess(db, worldID, actorID)
		if err != nil {
			return nil, err
		}
		row, document, receipts, err := loadWorldScreenBoard(db, worldID)
		if err != nil {
			return nil, err
		}
		result := &WorldScreenBoardApplyResult{
			WorldScreenBoardWriteResult: protocol.WorldScreenBoardWriteResult{WorldID: worldID, Revision: row.Revision},
			Presentation:                document.Presentation,
			Frame:                       document.Frame,
		}
		if !row.UpdatedAt.IsZero() {
			result.UpdatedAt = row.UpdatedAt.UnixMilli()
		}
		op := input.Operation
		key, _ := json.Marshal([3]string{actorID, input.ClientID, op.ID})
		receipt := fmt.Sprintf("%x", sha256.Sum256(key))
		if slices.Contains(receipts, receipt) {
			return result, nil
		}
		// Older retries outside the durable receipt window cannot safely be replayed.
		if op.BaseRevision == nil || *op.BaseRevision < document.Presentation.Epoch ||
			*op.BaseRevision > row.Revision || row.Revision-*op.BaseRevision >= screenReceiptWindow {
			return nil, ErrWorldScreenBoardStale
		}
		if row.Revision == math.MaxInt64 {
			return nil, ErrWorldClueBoardConflict
		}
		now := time.Now()
		var changedImages map[string]json.RawMessage
		if op.SourceID != "" {
			if !actor.manage || op.Type != protocol.WorldScreenBoardPresentationStart {
				return nil, ErrWorldClueBoardDenied
			}
			source, err := loadScreenDraft(db, worldID, actor, op.SourceID)
			if err != nil {
				return nil, err
			}
			if source.Revision != op.SourceRevision {
				return nil, ErrWorldClueBoardConflict
			}
			document = *source.Document
			op.Frame = &document.Frame
			records, err := worldScreenBoardRecords(document)
			if err != nil {
				return nil, err
			}
			for id := range records {
				document.Owners[id] = actor.id
			}
			changedImages = records
		}
		if err := applyWorldScreenBoardOperation(&document, actor, op, now, &changedImages); err != nil {
			return nil, err
		}
		switch op.Type {
		case protocol.WorldScreenBoardClear, protocol.WorldScreenBoardPresentationStart, protocol.WorldScreenBoardPresentationEnd:
			document.Presentation.Epoch = row.Revision + 1
		}
		result.Presentation, result.Frame = document.Presentation, document.Frame
		var meta screenMeta
		if row.ScreenMeta != "" && json.Unmarshal([]byte(row.ScreenMeta), &meta) != nil {
			return nil, ErrWorldClueBoardInvalid
		}
		meta.Frame, meta.Presentation = document.Frame, document.Presentation
		if document.Quickdraw == nil {
			meta.Images = nil
		}
		metaRaw, _ := json.Marshal(meta)
		row.ScreenMeta = string(metaRaw)
		if changedImages != nil {
			row.ScreenMeta, err = screenDocumentMeta(db, worldID, actor, document, changedImages, meta.Images)
			if err != nil {
				return nil, err
			}
		}
		receipts = append(receipts, receipt)
		receipts = receipts[max(0, len(receipts)-screenReceiptWindow):]
		// Existing records were validated at load, and every changed record at
		// the operation boundary. Avoid a second full decode and validation pass.
		canonical, err := json.Marshal(storedScreenBoard{document, receipts})
		if err != nil {
			return nil, ErrWorldClueBoardInvalid
		}
		if len(canonical) > WorldClueBoardMaxDocumentBytes {
			// Internal receipts do not consume the user's document quota.
			public, err := json.Marshal(document)
			if err != nil || len(public) > WorldClueBoardMaxDocumentBytes {
				return nil, ErrWorldClueBoardTooLarge
			}
		}
		var written *gorm.DB
		if row.ID == "" {
			row = model.WorldClueBoardModel{WorldID: worldID, BoardKey: protocol.WorldScreenBoardKey, Scope: protocol.WorldClueBoardScopeShared, OwnerUserID: "", Revision: 1, DocumentJSON: string(canonical), UpdatedBy: actorID, ScreenMeta: row.ScreenMeta}
			row.Init()
			row.CreatedAt, row.UpdatedAt = now, now
			written = db.Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
		} else {
			written = db.Model(&model.WorldClueBoardModel{}).Where("id = ? AND revision = ?", row.ID, row.Revision).Updates(map[string]any{"document_json": string(canonical), "screen_meta": row.ScreenMeta, "revision": row.Revision + 1, "updated_by": actorID, "updated_at": now})
		}
		if written.Error != nil {
			if errors.Is(written.Error, gorm.ErrDuplicatedKey) {
				continue
			}
			return nil, written.Error
		}
		if written.RowsAffected != 1 {
			continue
		}
		result.Revision++
		result.UpdatedAt, result.Changed = now.UnixMilli(), true
		return result, nil
	}
	return nil, ErrWorldClueBoardConflict
}
