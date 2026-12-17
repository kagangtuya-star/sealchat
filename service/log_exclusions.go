package service

import (
	"encoding/json"
	"errors"
	"sort"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"sealchat/model"
)

// Undo is conditional: an element moved again after exclusion must not be overwritten.
type LogExclusionRestore struct {
	Before LogElementPlacement `json:"before"`
	After  LogElementPlacement `json:"after"`
}

type LogExclusionUpdate struct {
	ExpectedVersion  int64                 `json:"expectedVersion"`
	MessageIDs       []string              `json:"messageIds"`
	Excluded         *bool                 `json:"excluded"`
	Restore          []LogExclusionRestore `json:"restore,omitempty"`
	RestoreOnExclude bool                  `json:"restoreOnExclude,omitempty"`
	RequireChange    bool                  `json:"requireChange,omitempty"`
}

type LogExclusionResult struct {
	DraftVersion      int64                 `json:"draftVersion"`
	Placements        []LogElementPlacement `json:"placements"`
	Undo              []LogExclusionRestore `json:"undo"`
	ChangedMessageIDs []string              `json:"changedMessageIds"`
}

// UpdateLogExclusions preserves the version-only service contract for existing callers.
func UpdateLogExclusions(projectID, sectionID, userID string, input LogExclusionUpdate) (int64, error) {
	result, err := UpdateLogExclusionsWithPlacements(projectID, sectionID, userID, input)
	if err != nil {
		return 0, err
	}
	return result.DraftVersion, nil
}

func UpdateLogExclusionsWithPlacements(projectID, sectionID, userID string, input LogExclusionUpdate) (*LogExclusionResult, error) {
	p, admin, err := loadLogProjectForDesign(projectID, userID)
	if err != nil {
		return nil, err
	}
	if !admin {
		return nil, logError("PERMISSION_DENIED", "仅管理者可以修改排除集合")
	}
	if input.ExpectedVersion < 1 || input.ExpectedVersion >= LogMaxVersion || input.Excluded == nil || len(input.MessageIDs) < 1 || len(input.MessageIDs) > 200 || len(input.Restore) > 10000 || (*input.Excluded && len(input.Restore) > 0 && !input.RestoreOnExclude) {
		return nil, logError("INVALID_INPUT", "排除参数无效")
	}
	if p.DraftVersion != input.ExpectedVersion {
		return nil, logConflict(p.DraftVersion)
	}
	s, _, err := logSection(p, sectionID)
	if err != nil {
		return nil, err
	}
	selected := map[string]bool{}
	for _, id := range input.MessageIDs {
		if id == "" || len(id) > 100 || selected[id] {
			return nil, logError("INVALID_INPUT", "消息标识无效")
		}
		selected[id] = true
	}
	readAll := logSectionReadAll(userID, s)
	result := &LogExclusionResult{DraftVersion: p.DraftVersion + 1, Placements: []LogElementPlacement{}, Undo: []LogExclusionRestore{}, ChangedMessageIDs: []string{}}
	err = model.GetDB().Transaction(func(tx *gorm.DB) error {
		// Serialize with source writers (whose DB triggers advance these rows), then
		// take the project CAS. All neighbor reads use the same transaction.
		if err := lockLogSectionSources(tx, s); err != nil {
			return err
		}
		r := tx.Model(&model.LogProjectModel{}).Where("id = ? AND enabled = ? AND draft_version = ?", p.ID, true, input.ExpectedVersion).UpdateColumn("draft_version", gorm.Expr("draft_version + 1"))
		if r.Error != nil {
			return r.Error
		}
		if r.RowsAffected != 1 {
			return logConflict(p.DraftVersion)
		}
		var count int64
		q := logSectionChannelScope(tx.Model(&model.MessageModel{}).Where("id IN ?", input.MessageIDs), s, userID, readAll)
		if err := q.Count(&count).Error; err != nil {
			return err
		}
		if count != int64(len(input.MessageIDs)) {
			return logError("NOT_FOUND", "消息不存在")
		}
		var previous []string
		if err := tx.Model(&model.LogMessageExclusionModel{}).Where("project_id = ? AND section_id = ? AND message_id IN ?", p.ID, sectionID, input.MessageIDs).Pluck("message_id", &previous).Error; err != nil {
			return err
		}
		wasExcluded := make(map[string]bool, len(previous))
		for _, id := range previous {
			wasExcluded[id] = true
		}
		for _, id := range input.MessageIDs {
			if wasExcluded[id] != *input.Excluded {
				result.ChangedMessageIDs = append(result.ChangedMessageIDs, id)
			}
		}
		if input.RequireChange && len(result.ChangedMessageIDs) != len(input.MessageIDs) {
			return logError("VERSION_CONFLICT", "消息的排除状态已变化，无法回放")
		}
		if *input.Excluded {
			rows := make([]model.LogMessageExclusionModel, 0, len(input.MessageIDs))
			for _, id := range input.MessageIDs {
				rows = append(rows, model.LogMessageExclusionModel{ProjectID: p.ID, SectionID: sectionID, MessageID: id})
			}
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&rows).Error; err != nil {
				return err
			}
		} else if err := tx.Where("project_id = ? AND section_id = ? AND message_id IN ?", p.ID, sectionID, input.MessageIDs).Delete(&model.LogMessageExclusionModel{}).Error; err != nil {
			return err
		}
		var draft LogDraft
		if err := json.Unmarshal([]byte(p.DraftJSON), &draft); err != nil {
			return err
		}
		elements, err := logDraftElements(&draft)
		if err != nil {
			return err
		}
		source := func(includeExcluded bool) *gorm.DB {
			return logSourceVisibilityQueryDB(tx, p, s, userID, readAll, includeExcluded).Where("created_at <= ?", s.Source.ToTime)
		}
		if *input.Excluded {
			neighbors := logChannelExclusionNeighbors(source)
			if logSectionIsMultiChannel(s) {
				neighbors = logMergedExclusionNeighbors(tx, p, s, userID, readAll, input.MessageIDs)
			}
			result.Placements, err = logExcludedElementPlacements(sectionID, elements, selected, neighbors)
			if err == nil && len(input.Restore) != 0 {
				var restored []LogElementPlacement
				restored, err = logRestoredElementPlacements(sectionID, elements, input.Restore, source(false))
				if err == nil && len(restored) > 0 {
					byID := make(map[string]bool, len(restored))
					for _, placement := range restored {
						byID[placement.ElementID] = true
					}
					for _, placement := range result.Placements {
						if !byID[placement.ElementID] {
							restored = append(restored, placement)
						}
					}
					result.Placements = restored
				}
			}
		} else {
			result.Placements, err = logRestoredElementPlacements(sectionID, elements, input.Restore, source(false))
		}
		if err != nil {
			return err
		}
		if len(result.Placements) == 0 {
			return nil
		}
		byID := map[string]LogElementPlacement{}
		for _, placement := range result.Placements {
			byID[placement.ElementID] = placement
		}
		// Preserve extension fields at both draft and element level.
		for i, e := range elements {
			placement, ok := byID[e.ID]
			if !ok {
				continue
			}
			result.Undo = append(result.Undo, LogExclusionRestore{Before: LogElementPlacement{ElementID: e.ID, Anchor: e.Anchor, Order: e.Order}, After: placement})
			var raw map[string]json.RawMessage
			if err := json.Unmarshal(draft.Elements[i], &raw); err != nil {
				return err
			}
			raw["anchor"], _ = json.Marshal(placement.Anchor)
			raw["order"], _ = json.Marshal(placement.Order)
			draft.Elements[i], err = json.Marshal(raw)
			if err != nil {
				return err
			}
		}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal([]byte(p.DraftJSON), &raw); err != nil {
			return err
		}
		raw["elements"], err = json.Marshal(draft.Elements)
		if err != nil {
			return err
		}
		encoded, err := json.Marshal(raw)
		if err != nil {
			return err
		}
		if len(encoded) > 2<<20 {
			return logError("TOO_LARGE", "草稿超过 2MB")
		}
		return tx.Model(&model.LogProjectModel{}).Where("id = ?", p.ID).UpdateColumn("draft_json", string(encoded)).Error
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// logExclusionNeighbors resolves, for each excluded anchor message, the anchor its
// elements move to, plus a comparator over every involved message's visual order.
type logExclusionNeighbors func(sectionID string, ids []string) (map[string]LogAnchor, func(a, b string) bool, error)

// Only query ordering keys for affected anchors and their nearest surviving
// neighbors in one channel. The result is independent of the client's pagination window.
func logChannelExclusionNeighbors(source func(bool) *gorm.DB) logExclusionNeighbors {
	return func(sectionID string, ids []string) (map[string]LogAnchor, func(a, b string) bool, error) {
		var anchors []model.MessageModel
		if err := source(true).Select("id, display_order, created_at").Where("id IN ?", ids).Find(&anchors).Error; err != nil {
			return nil, nil, err
		}
		positions := map[string]model.MessageModel{}
		targets := map[string]LogAnchor{}
		for _, m := range anchors {
			positions[m.ID] = m
			destination := LogAnchor{SectionID: sectionID, Kind: "sectionStart"}
			var neighbor model.MessageModel
			q := logOrderAfter(source(false), m.DisplayOrder, m.CreatedAt, m.ID, true)
			err := q.Select("id, display_order, created_at").Order("display_order, created_at, id").Take(&neighbor).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				err = logOrderAfter(source(false), m.DisplayOrder, m.CreatedAt, m.ID, false).Select("id, display_order, created_at").Order("display_order DESC, created_at DESC, id DESC").Take(&neighbor).Error
				destination.Side = "after"
			} else {
				destination.Side = "before"
			}
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, nil, err
			}
			if err == nil {
				positions[neighbor.ID] = neighbor
				destination.Kind, destination.MessageID = "message", neighbor.ID
			} else {
				destination.Side = ""
			}
			targets[m.ID] = destination
		}
		less := func(a, b string) bool {
			x, y := positions[a], positions[b]
			if x.DisplayOrder != y.DisplayOrder {
				return x.DisplayOrder < y.DisplayOrder
			}
			if !x.CreatedAt.Equal(y.CreatedAt) {
				return x.CreatedAt.Before(y.CreatedAt)
			}
			return x.ID < y.ID
		}
		return targets, less, nil
	}
}

// A merged section has no comparable rank across channels, so the visual order
// before this exclusion (retained messages plus the ones being excluded) is
// rebuilt with the shared merge stream and neighbors are taken from it.
func logMergedExclusionNeighbors(tx *gorm.DB, p *model.LogProjectModel, s LogSection, userID string, readAll map[string]bool, selectedIDs []string) logExclusionNeighbors {
	return func(sectionID string, ids []string) (map[string]LogAnchor, func(a, b string) bool, error) {
		selected := make(map[string]bool, len(selectedIDs))
		for _, id := range selectedIDs {
			selected[id] = true
		}
		stream := newLogMergeStream(logSectionChannels(s), func(channel string) *gorm.DB {
			return logChannelSourceQueryDB(tx, p, s, channel, userID, readAll[channel], true).
				Where("created_at <= ?", s.Source.ToTime).
				Where("(id IN ? OR NOT EXISTS (SELECT 1 FROM log_message_exclusions e WHERE e.project_id = ? AND e.section_id = ? AND e.message_id = messages.id))", selectedIDs, p.ID, s.ID).
				Select("id, channel_id, display_order, created_at")
		}, 1000, nil)
		order := []string{}
		rank := map[string]int{}
		for {
			m, err := stream.Next()
			if err != nil {
				return nil, nil, err
			}
			if m == nil {
				break
			}
			rank[m.ID] = len(order)
			order = append(order, m.ID)
		}
		targets := map[string]LogAnchor{}
		for _, id := range ids {
			i, ok := rank[id]
			if !ok {
				continue
			}
			destination := LogAnchor{SectionID: sectionID, Kind: "sectionStart"}
			for k := i + 1; k < len(order); k++ {
				if !selected[order[k]] {
					destination = LogAnchor{SectionID: sectionID, Kind: "message", MessageID: order[k], Side: "before"}
					break
				}
			}
			if destination.Kind == "sectionStart" {
				for k := i - 1; k >= 0; k-- {
					if !selected[order[k]] {
						destination = LogAnchor{SectionID: sectionID, Kind: "message", MessageID: order[k], Side: "after"}
						break
					}
				}
			}
			targets[id] = destination
		}
		less := func(a, b string) bool {
			x, xok := rank[a]
			y, yok := rank[b]
			if xok != yok {
				return xok
			}
			if x != y {
				return x < y
			}
			return a < b
		}
		return targets, less, nil
	}
}

func logExcludedElementPlacements(sectionID string, elements []LogElement, selected map[string]bool, neighbors logExclusionNeighbors) ([]LogElementPlacement, error) {
	ids := []string{}
	seen := map[string]bool{}
	for _, e := range elements {
		if a := e.Anchor; a.SectionID == sectionID && a.Kind == "message" && selected[a.MessageID] && !seen[a.MessageID] {
			seen[a.MessageID] = true
			ids = append(ids, a.MessageID)
		}
	}
	placements := []LogElementPlacement{}
	if len(ids) == 0 {
		return placements, nil
	}
	targets, less, err := neighbors(sectionID, ids)
	if err != nil {
		return nil, err
	}
	groups := map[LogAnchor][]LogElement{}
	for _, target := range targets {
		groups[target] = nil
	}
	for _, e := range elements {
		if e.Anchor.SectionID != sectionID {
			continue
		}
		target, moving := targets[e.Anchor.MessageID]
		if e.Anchor.Kind != "message" || !moving {
			target = e.Anchor
		}
		if _, ok := groups[target]; ok {
			groups[target] = append(groups[target], e)
		}
	}
	for target, group := range groups {
		sort.SliceStable(group, func(i, j int) bool {
			a, b := group[i], group[j]
			if a.Anchor != b.Anchor {
				if a.Anchor.Kind == "sectionStart" || b.Anchor.Kind == "sectionStart" {
					return a.Anchor.Kind == "sectionStart"
				}
				if a.Anchor.MessageID != b.Anchor.MessageID {
					return less(a.Anchor.MessageID, b.Anchor.MessageID)
				}
				return a.Anchor.Side == "before"
			}
			return a.Order < b.Order
		})
		for i, e := range group {
			if e.Anchor != target || e.Order != int64(i) {
				placements = append(placements, LogElementPlacement{ElementID: e.ID, Anchor: target, Order: int64(i)})
			}
		}
	}
	// Stable wire order also makes retries and frontend regression fixtures deterministic.
	sort.Slice(placements, func(i, j int) bool { return placements[i].ElementID < placements[j].ElementID })
	return placements, nil
}

func logRestoredElementPlacements(sectionID string, elements []LogElement, restores []LogExclusionRestore, source *gorm.DB) ([]LogElementPlacement, error) {
	byID := map[string]LogElement{}
	for _, e := range elements {
		byID[e.ID] = e
	}
	placements := []LogElementPlacement{}
	seen := map[string]bool{}
	messageIDs := []string{}
	candidates := []LogElementPlacement{}
	for _, restore := range restores {
		before, after := restore.Before, restore.After
		a := before.Anchor
		if before.ElementID == "" || len(before.ElementID) > 100 || before.ElementID != after.ElementID || seen[before.ElementID] || a.SectionID != sectionID || after.Anchor.SectionID != sectionID || before.Order < 0 || before.Order > LogMaxVersion {
			return nil, logError("INVALID_INPUT", "恢复锚点无效")
		}
		seen[before.ElementID] = true
		e, ok := byID[before.ElementID]
		if !ok || e.Anchor != after.Anchor || e.Order != after.Order {
			continue
		}
		if a.Kind == "message" {
			if a.MessageID == "" || len(a.MessageID) > 100 || (a.Side != "before" && a.Side != "after") {
				return nil, logError("INVALID_INPUT", "恢复锚点无效")
			}
			messageIDs = append(messageIDs, a.MessageID)
		} else if (a.Kind != "sectionStart" && a.Kind != "sectionEnd") || a.MessageID != "" || a.Side != "" {
			return nil, logError("INVALID_INPUT", "恢复锚点无效")
		}
		candidates = append(candidates, before)
	}
	visible := map[string]bool{}
	for start := 0; start < len(messageIDs); start += 200 {
		end := start + 200
		if end > len(messageIDs) {
			end = len(messageIDs)
		}
		var found []string
		if err := source.Session(&gorm.Session{}).Where("id IN ?", messageIDs[start:end]).Pluck("id", &found).Error; err != nil {
			return nil, err
		}
		for _, id := range found {
			visible[id] = true
		}
	}
	for _, candidate := range candidates {
		if candidate.Anchor.Kind != "message" || visible[candidate.Anchor.MessageID] {
			placements = append(placements, candidate)
		}
	}
	return placements, nil
}
