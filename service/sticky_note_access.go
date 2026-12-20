package service

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"sealchat/model"
)

var ErrStickyNoteConflict = errors.New("sticky note changed")

func ChannelPushTargets(channelID string, ids []string) ([]string, error) {
	if len(ids) == 0 || len(ids) > 500 {
		return nil, ErrWorldPermission
	}
	seen := make(map[string]bool)
	targets := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if seen[id] {
			continue
		}
		if id == "" || len(id) > 100 || EnsureStickyNoteChannelMembership(id, channelID) != nil || !CanReadChannelByUserId(id, channelID) {
			return nil, ErrWorldPermission
		}
		seen[id] = true
		targets = append(targets, id)
	}
	return targets, nil
}

// Validate the complete audience before granting anyone access.
func PrepareStickyNotePush(note *model.StickyNoteModel, actor string, ids []string, grant bool) ([]string, error) {
	if !CanViewStickyNote(note, actor) || !CanReadChannelByUserId(actor, note.ChannelID) || EnsureStickyNoteChannelMembership(actor, note.ChannelID) != nil {
		return nil, ErrWorldPermission
	}
	targets, err := ChannelPushTargets(note.ChannelID, ids)
	if err != nil {
		return nil, err
	}
	// Owner/editor-only notes can retain a stale, currently inactive viewer list.
	viewers := map[string]struct{}{}
	if note.Visibility == model.StickyNoteVisibilityViewers {
		viewers = ParseStickyNoteUserIDs(note.ViewerIDs)
	}
	changed := false
	for _, id := range targets {
		if !CanViewStickyNote(note, id) {
			if !changed && (!grant || !MCPCanDeleteStickyNote(note, actor)) {
				return nil, ErrWorldPermission
			}
			viewers[id] = struct{}{}
			changed = true
		}
	}
	if changed {
		list := make([]string, 0, len(viewers))
		for id := range viewers {
			list = append(list, id)
		}
		sort.Strings(list)
		raw, _ := json.Marshal(list)
		now := time.Now()
		result := model.GetDB().Model(&model.StickyNoteModel{}).
			Where("id = ? AND updated_at = ? AND is_deleted = ?", note.ID, note.UpdatedAt, false).
			Updates(map[string]any{"visibility": model.StickyNoteVisibilityViewers, "viewer_ids": string(raw), "updated_at": now})
		if result.Error != nil {
			return nil, result.Error
		}
		if result.RowsAffected != 1 {
			return nil, ErrStickyNoteConflict
		}
		note.Visibility, note.ViewerIDs, note.UpdatedAt = model.StickyNoteVisibilityViewers, string(raw), now
	}
	return targets, nil
}

func ParseStickyNoteUserIDs(raw string) map[string]struct{} {
	result := make(map[string]struct{})
	var ids []string
	if json.Unmarshal([]byte(strings.TrimSpace(raw)), &ids) != nil {
		ids = strings.Split(raw, ",")
	}
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" {
			result[id] = struct{}{}
		}
	}
	return result
}

func CanViewStickyNote(note *model.StickyNoteModel, userID string) bool {
	if note == nil {
		return false
	}
	if note.Visibility == "" || note.Visibility == model.StickyNoteVisibilityAll {
		return true
	}
	if userID == "" {
		return false
	}
	if note.CreatorID == userID {
		return true
	}
	if _, ok := ParseStickyNoteUserIDs(note.EditorIDs)[userID]; ok {
		return true
	}
	switch note.Visibility {
	case model.StickyNoteVisibilityOwner, model.StickyNoteVisibilityEditors:
		return false
	case model.StickyNoteVisibilityViewers:
		_, ok := ParseStickyNoteUserIDs(note.ViewerIDs)[userID]
		return ok
	default:
		return true
	}
}

func EnsureStickyNoteChannelMembership(userID, channelID string) error {
	member, err := model.MemberGetByUserIDAndChannelIDBase(userID, channelID, "", false)
	if err != nil {
		return err
	}
	if member == nil {
		return ErrWorldPermission
	}
	return nil
}
