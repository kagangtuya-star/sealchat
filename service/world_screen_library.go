package service

import (
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"gorm.io/gorm"
	"sealchat/model"
	"sealchat/protocol"
	"sealchat/utils"
)

type ScreenDraft struct {
	ID        string                             `json:"id"`
	Name      string                             `json:"name"`
	Scope     string                             `json:"scope"`
	Revision  int64                              `json:"revision"`
	UpdatedAt int64                              `json:"updatedAt"`
	Document  *protocol.WorldScreenBoardDocument `json:"document,omitempty"`
}

type screenMeta struct {
	Frame        protocol.WorldScreenBoardFrame        `json:"frame"`
	Presentation protocol.WorldScreenBoardPresentation `json:"presentation"`
	Images       []string                              `json:"images,omitempty"`
}

func screenDraftInfo(row model.WorldClueBoardModel) ScreenDraft {
	return ScreenDraft{ID: row.BoardKey, Name: row.ScreenName, Scope: row.Scope, Revision: row.Revision, UpdatedAt: row.UpdatedAt.UnixMilli()}
}

func screenDraftQuery(db *gorm.DB, world string, actor worldScreenBoardActor) *gorm.DB {
	q := db.Model(&model.WorldClueBoardModel{}).Where("world_id = ? AND board_key LIKE ?", world, "screen:%")
	if actor.manage {
		return q.Where("(scope = ? AND owner_user_id = ?) OR (scope = ? AND owner_user_id = ?)", "personal", actor.id, "shared", "")
	}
	return q.Where("scope = ? AND owner_user_id = ?", "personal", actor.id)
}

func ScreenDraftList(world, user string) ([]ScreenDraft, error) {
	db := model.GetDB()
	actor, err := worldScreenBoardAccess(db, world, user)
	if err != nil {
		return nil, err
	}
	if !actor.contribute {
		return nil, ErrWorldClueBoardDenied
	}
	var rows []model.WorldClueBoardModel
	if err = screenDraftQuery(db, world, actor).Select("board_key, screen_name, scope, revision, updated_at").Order("updated_at DESC, board_key").Find(&rows).Error; err != nil {
		return nil, err
	}
	items := make([]ScreenDraft, 0, len(rows))
	for _, row := range rows {
		items = append(items, screenDraftInfo(row))
	}
	return items, nil
}

func loadScreenDraft(db *gorm.DB, world string, actor worldScreenBoardActor, id string) (ScreenDraft, error) {
	if !actor.contribute || !strings.HasPrefix(id, "screen:") {
		return ScreenDraft{}, ErrWorldClueBoardDenied
	}
	var row model.WorldClueBoardModel
	if err := screenDraftQuery(db, world, actor).Where("board_key = ?", id).Limit(1).Find(&row).Error; err != nil {
		return ScreenDraft{}, err
	}
	if row.ID == "" {
		return ScreenDraft{}, ErrWorldClueBoardDenied
	}
	doc, _, err := validateWorldScreenBoardDocument([]byte(row.DocumentJSON))
	if err != nil {
		return ScreenDraft{}, err
	}
	item := screenDraftInfo(row)
	item.Document = &doc
	return item, nil
}

func ScreenDraftGet(world, user, id string) (ScreenDraft, error) {
	db := model.GetDB()
	actor, err := worldScreenBoardAccess(db, world, user)
	if err != nil {
		return ScreenDraft{}, err
	}
	return loadScreenDraft(db, world, actor, id)
}

// A draft is never an event source. Only presentation.start can publish a copy.
func ScreenDraftWrite(world, user string, item ScreenDraft, remove bool) (ScreenDraft, error) {
	db := model.GetDB()
	actor, err := worldScreenBoardAccess(db, world, user)
	if err != nil {
		return ScreenDraft{}, err
	}
	if !actor.contribute || (item.Scope == "shared" && !actor.manage) {
		return ScreenDraft{}, ErrWorldClueBoardDenied
	}
	if item.Scope != "personal" && item.Scope != "shared" {
		return ScreenDraft{}, ErrWorldClueBoardInvalid
	}
	owner := user
	if item.Scope == "shared" {
		owner = ""
	}
	item.Name = strings.TrimSpace(item.Name)
	if err := validateBoardText(item.Name, "name", 80, true); err != nil {
		return ScreenDraft{}, err
	}
	now := time.Now()
	err = db.Transaction(func(tx *gorm.DB) error {
		q := screenDraftQuery(tx, world, actor).Where("board_key = ? AND scope = ? AND revision = ?", item.ID, item.Scope, item.Revision)
		if remove {
			if item.ID == "" || item.Revision <= 0 {
				return ErrWorldClueBoardInvalid
			}
			r := q.Unscoped().Delete(&model.WorldClueBoardModel{})
			if r.Error != nil {
				return r.Error
			}
			if r.RowsAffected != 1 {
				return ErrWorldClueBoardConflict
			}
			return nil
		}
		fields := map[string]any{"screen_name": item.Name, "updated_by": user, "updated_at": now, "revision": item.Revision + 1}
		if item.Document != nil {
			doc := *item.Document
			doc.Presentation = protocol.WorldScreenBoardPresentation{}
			doc.Owners = map[string]string{}
			if !validWorldScreenBoardFrame(doc.Frame) || doc.Version != protocol.WorldScreenBoardVersion {
				return ErrWorldClueBoardInvalid
			}
			records, err := worldScreenBoardRecords(doc)
			if err != nil {
				return err
			}
			if err = setWorldScreenBoardRecords(&doc, records); err != nil {
				return err
			}
			meta, err := screenDocumentMeta(tx, world, actor, doc, records, nil)
			if err != nil {
				return err
			}
			raw, err := json.Marshal(doc)
			if err != nil {
				return ErrWorldClueBoardInvalid
			}
			if len(raw) > WorldClueBoardMaxDocumentBytes {
				return ErrWorldClueBoardTooLarge
			}
			fields["document_json"], fields["screen_meta"] = string(raw), meta
		}
		if item.ID == "" {
			if item.Revision != 0 || item.Document == nil {
				return ErrWorldClueBoardInvalid
			}
			row := model.WorldClueBoardModel{WorldID: world, BoardKey: "screen:" + utils.NewID(), OwnerUserID: owner, Scope: item.Scope, ScreenName: item.Name, Revision: 1, UpdatedBy: user, DocumentJSON: fields["document_json"].(string), ScreenMeta: fields["screen_meta"].(string)}
			row.Init()
			item.ID = row.BoardKey
			return tx.Create(&row).Error
		}
		r := q.Updates(fields)
		if r.Error != nil {
			return r.Error
		}
		if r.RowsAffected != 1 {
			return ErrWorldClueBoardConflict
		}
		return nil
	})
	item.Document = nil
	item.Revision++
	item.UpdatedAt = now.UnixMilli()
	return item, err
}

var screenSource = regexp.MustCompile(`^id:[a-zA-Z0-9_-]{1,100}$`)

func CheckScreenUpload(world, user string) error {
	actor, err := worldScreenBoardAccess(model.GetDB(), world, user)
	if err != nil {
		return err
	}
	if !actor.contribute {
		return ErrWorldClueBoardDenied
	}
	return nil
}

func authorizeScreenImages(db *gorm.DB, world string, actor worldScreenBoardActor, ids map[string]bool) error {
	keys := make([]string, 0, len(ids))
	for id := range ids {
		keys = append(keys, id)
	}
	var rows []model.AttachmentModel
	if err := db.Select("id,user_id,mime_type").Where("id IN ? AND root_id = ? AND root_id_type = ?", keys, world, model.ScreenAttachmentRoot).Find(&rows).Error; err != nil {
		return err
	}
	if len(rows) != len(ids) {
		return ErrWorldClueBoardDenied
	}
	for _, row := range rows {
		if !model.IsScreenImageType(row.MimeType) {
			return ErrWorldClueBoardInvalid
		}
		if row.UserID == actor.id {
			delete(ids, row.ID)
		}
	}
	if len(ids) > 0 {
		var indexes []string
		if err := db.Model(&model.WorldClueBoardModel{}).Where("world_id = ? AND board_key = ?", world, protocol.WorldScreenBoardKey).Pluck("screen_meta", &indexes).Error; err != nil {
			return err
		}
		if actor.contribute {
			var drafts []string
			if err := screenDraftQuery(db, world, actor).Pluck("screen_meta", &drafts).Error; err != nil {
				return err
			}
			indexes = append(indexes, drafts...)
		}
		for _, index := range indexes {
			var meta screenMeta
			if json.Unmarshal([]byte(index), &meta) != nil {
				continue
			}
			for _, id := range meta.Images {
				delete(ids, id)
			}
		}
		if len(ids) > 0 {
			return ErrWorldClueBoardDenied
		}
	}
	return db.Model(&model.AttachmentModel{}).Where("id IN ? AND is_temp = ? AND root_id_type = ? AND user_id = ?", keys, true, model.ScreenAttachmentRoot, actor.id).Update("is_temp", false).Error
}

func ScreenImage(world, user, id, board string) (*model.AttachmentModel, error) {
	db := model.GetDB()
	actor, err := worldScreenBoardAccess(db, world, user)
	if err != nil {
		return nil, err
	}
	var att model.AttachmentModel
	if err = db.Where("id = ? AND root_id = ? AND root_id_type = ?", id, world, model.ScreenAttachmentRoot).Limit(1).Find(&att).Error; err != nil {
		return nil, err
	}
	if att.ID == "" || !model.IsScreenImageType(att.MimeType) {
		return nil, ErrWorldClueBoardDenied
	}
	if att.UserID != user {
		channel, local := strings.CutPrefix(board, "presentation:")
		sharedChannel, shared := strings.CutPrefix(board, "presentation-world:")
		if local || shared {
			if shared {
				channel = sharedChannel
			}
			if !presentationHasImage(world, channel, user, id, shared) {
				return nil, ErrWorldClueBoardDenied
			}
			return &att, nil
		}
		q := screenDraftQuery(db, world, actor)
		if board == protocol.WorldScreenBoardKey {
			q = db.Model(&model.WorldClueBoardModel{}).Where("world_id = ?", world)
		} else if !actor.contribute {
			return nil, ErrWorldClueBoardDenied
		}
		var row model.WorldClueBoardModel
		if err = q.Select("screen_meta").Where("board_key = ?", board).Limit(1).Find(&row).Error; err != nil {
			return nil, err
		}
		var meta screenMeta
		if json.Unmarshal([]byte(row.ScreenMeta), &meta) != nil {
			return nil, ErrWorldClueBoardDenied
		}
		for _, ref := range meta.Images {
			if ref == att.ID {
				return &att, nil
			}
		}
		return nil, ErrWorldClueBoardDenied
	}
	return &att, nil
}

// The index is written with the snapshot, never accepted from a client.
func screenDocumentMeta(db *gorm.DB, world string, actor worldScreenBoardActor, doc protocol.WorldScreenBoardDocument, records map[string]json.RawMessage, previous []string) (string, error) {
	if len(records) > WorldScreenBoardMaxRecords {
		return "", ErrWorldClueBoardInvalid
	}
	meta := screenMeta{Frame: doc.Frame, Presentation: doc.Presentation}
	assets := map[string]string{}
	used := map[string]bool{}
	for id, raw := range records {
		var r screenRecord
		if err := r.validate(id, raw); err != nil {
			return "", err
		}
		if r.TypeName == "asset" {
			assets[id] = strings.TrimPrefix(r.Src, "id:")
		}
		if r.TypeName == "shape" && r.Type == "image" {
			used[r.Props.AssetID] = true
		}
	}
	for id := range used {
		if assets[id] == "" {
			return "", ErrWorldClueBoardInvalid
		}
	}
	known := map[string]bool{}
	for _, id := range previous {
		known[id] = true
	}
	newIDs := map[string]bool{}
	for _, id := range assets {
		meta.Images = append(meta.Images, id)
		if !known[id] {
			newIDs[id] = true
		}
	}
	if len(meta.Images) > 128 {
		return "", ErrWorldClueBoardInvalid
	}
	if len(newIDs) > 0 {
		if err := authorizeScreenImages(db, world, actor, newIDs); err != nil {
			return "", err
		}
	}
	raw, err := json.Marshal(meta)
	return string(raw), err
}
