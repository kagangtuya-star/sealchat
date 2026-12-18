package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"sealchat/model"
)

const logReorderHistoryPrivateKey = "_log_reorder_history"

var ErrLogReorderNeedsRebalance = errors.New("LOG reorder needs channel rebalance")

type LogReorderHistoryRequest struct {
	SourceVersion int64  `json:"sourceVersion"`
	SourceHead    string `json:"sourceHead,omitempty"`
}

type LogReorderHistoryReceipt struct {
	Token         string `json:"token"`
	SourceVersion int64  `json:"source_version"`
	Changed       bool   `json:"changed"`
}

type LogReorderRestoreRequest struct {
	ChannelID       string `json:"channel_id"`
	ProjectID       string `json:"project_id"`
	SectionID       string `json:"section_id"`
	Token           string `json:"token"`
	SourceHead      string `json:"source_head"`
	ClientOpID      string `json:"client_op_id"`
	ExpectedVersion int64  `json:"expected_version"`
}

// A gap is the number of stationary rows to its left, in a specific ordered
// channel snapshot. Only the server sees that snapshot (including hidden rows).
type logReorderGap struct {
	Index int      `json:"gap"`
	IDs   []string `json:"ids"`
}

type LogReorderHistory struct {
	ProjectID   string                `json:"project"`
	SectionID   string                `json:"section"`
	ChannelID   string                `json:"channel"`
	Chain       string                `json:"chain"`
	Version     int64                 `json:"source_version"`
	Source      LogSourceSpec         `json:"source"`
	OrderHash   string                `json:"order"`
	Gaps        []logReorderGap       `json:"gaps"`
	MessageIDs  []string              `json:"messages"`
	Placements  []LogExclusionRestore `json:"placements,omitempty"`
	BeforeOrder string                `json:"before_order"`
}

type logOrderedMessage struct {
	ID, UserID   string
	DisplayOrder float64
	Version      int64
}

// RunLogReorderTransaction takes message locks before the source lock that
// message update triggers also take. A dense gap needs a fresh transaction
// with the whole rebalance write set locked in the same order.
func RunLogReorderTransaction(db *gorm.DB, channel string, ids []string, history bool, op func(*gorm.DB, bool) error) error {
	// SQLite serializes writers. Let the source-row write take the writer lock
	// before the first read snapshot, so it never has to upgrade a stale snapshot.
	if !history || db.Dialector.Name() == "sqlite" {
		return db.Transaction(func(tx *gorm.DB) error { return op(tx, true) })
	}
	run := func(rebalance bool) error {
		return db.Transaction(func(tx *gorm.DB) error {
			var locked []string
			q := tx.Model(&model.MessageModel{}).Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("channel_id = ?", channel).Order("id")
			if rebalance {
				// Rebalance also writes soft-deleted messages.
				q = q.Limit(1000001)
			} else {
				q = q.Where("id IN ?", ids)
			}
			if err := q.Pluck("id", &locked).Error; err != nil {
				return err
			}
			if rebalance && len(locked) > 1000000 {
				return logError("TOO_LARGE", "频道消息过多，无法重新分配排序")
			}
			return op(tx, rebalance)
		})
	}
	err := run(false)
	if errors.Is(err, ErrLogReorderNeedsRebalance) {
		return run(true)
	}
	return err
}

func lockLogReorderSource(tx *gorm.DB, channel string) (int64, error) {
	row := model.LogChannelVersionModel{ChannelID: channel}
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
		return 0, err
	}
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("channel_id = ?", channel).Take(&row).Error; err != nil {
		return 0, err
	}
	return row.Version, nil
}

func checkLogReorderDraftVersion(tx *gorm.DB, projectID string, expected int64) error {
	var version model.LogProjectModel
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("draft_version").
		Where("id = ? AND enabled = ?", projectID, true).Take(&version).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && version.DraftVersion != expected) {
		return logConflict(version.DraftVersion)
	}
	return err
}

func loadLogReorderHistory(db *gorm.DB, actor, token, project, channel string) (*LogReorderHistory, error) {
	if token == "" || len(token) > 100 {
		return nil, logError("INVALID_INPUT", "排序历史凭据无效")
	}
	var row model.MessageOperationModel
	err := db.Select("result_json").Where("actor_id = ? AND client_op_id = ?", actor, token).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, logError("NOT_FOUND", "排序历史不可用")
	}
	if err != nil {
		return nil, err
	}
	var record struct {
		History *LogReorderHistory `json:"_log_reorder_history"`
	}
	if err := json.Unmarshal([]byte(row.ResultJSON), &record); err != nil || record.History == nil ||
		record.History.ProjectID != project || record.History.ChannelID != channel {
		return nil, logError("NOT_FOUND", "排序历史不可用")
	}
	return record.History, nil
}

func logOrderedChannel(tx *gorm.DB, channel string) ([]logOrderedMessage, error) {
	// The source lock pins the committed snapshot; locking the rows here would
	// wait on unrelated edits whose triggers are already waiting for that lock.
	var rows []logOrderedMessage
	err := tx.Model(&model.MessageModel{}).Select("id", "user_id", "display_order", "version").
		Where("channel_id = ? AND is_deleted = ?", channel, false).
		Order("display_order, created_at, id").Limit(1000001).Find(&rows).Error
	if err == nil && len(rows) > 1000000 {
		err = logError("TOO_LARGE", "频道消息过多，无法记录排序历史")
	}
	return rows, err
}

func logOrderHash(rows []logOrderedMessage) string {
	hash := sha256.New()
	e := json.NewEncoder(hash)
	for _, row := range rows {
		_ = e.Encode(row.ID)
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func logReorderGaps(rows []logOrderedMessage, ids []string) []logReorderGap {
	selected := make(map[string]bool, len(ids))
	for _, id := range ids {
		selected[id] = true
	}
	var gaps []logReorderGap
	index := 0
	for _, row := range rows {
		if !selected[row.ID] {
			index++
			continue
		}
		if len(gaps) == 0 || gaps[len(gaps)-1].Index != index {
			gaps = append(gaps, logReorderGap{Index: index})
		}
		gaps[len(gaps)-1].IDs = append(gaps[len(gaps)-1].IDs, row.ID)
	}
	return gaps
}

func checkLogReorderVisibility(tx *gorm.DB, p *model.LogProjectModel, section LogSection, actor string, readAll map[string]bool, ids []string) error {
	seen := make(map[string]bool, len(ids))
	unique := make([]string, 0, len(ids))
	for _, id := range ids {
		if id != "" && !seen[id] {
			unique = append(unique, id)
			seen[id] = true
		}
	}
	for start := 0; start < len(unique); start += 200 {
		batch := unique[start:min(start+200, len(unique))]
		var count int64
		if err := logSourceVisibilityQueryDB(tx, p, section, actor, readAll, false).
			Where("created_at <= ? AND id IN ?", section.Source.ToTime, batch).Count(&count).Error; err != nil {
			return err
		}
		if count != int64(len(batch)) {
			return logError("NOT_FOUND", "消息不在当前来源范围内")
		}
	}
	return nil
}

// Prepare the access context outside the write transaction; source visibility
// and both CAS checks are repeated against transaction state.
func PrepareLogReorderHistory(actor, channel, project, sectionID string) (func(*gorm.DB, []string) (LogSection, error), error) {
	p, _, err := loadLogProjectForDesign(project, actor)
	if err != nil {
		return nil, err
	}
	section, _, err := logSection(p, sectionID)
	if err != nil {
		return nil, err
	}
	if !logSectionHasChannel(section, channel) {
		return nil, logError("PERMISSION_DENIED", "消息不属于当前来源片段")
	}
	readAll := logSectionReadAll(actor, section)
	return func(tx *gorm.DB, ids []string) (LogSection, error) {
		return section, checkLogReorderVisibility(tx, p, section, actor, readAll, ids)
	}, nil
}

func CaptureLogReorderHistory(tx *gorm.DB, actor, clientOp, channel string, draft LogMessageReorderDraft,
	commit *LogMessageReorderCommit, ids, targets []string, check func(*gorm.DB, []string) (LogSection, error),
) (*LogReorderHistory, error) {
	if draft.History == nil {
		return nil, nil
	}
	if clientOp == "" || draft.History.SourceVersion < 1 || draft.History.SourceVersion > LogMaxVersion {
		return nil, logError("INVALID_INPUT", "缺少排序历史版本或操作标识")
	}
	channelVersion, err := lockLogReorderSource(tx, channel)
	if err != nil {
		return nil, err
	}
	// The section version is the window token: the channel version, or the merged hash.
	current, err := check(tx, nil)
	if err != nil {
		return nil, err
	}
	version, err := logSectionSourceVersionDB(tx, current)
	if err != nil {
		return nil, err
	}
	if version != draft.History.SourceVersion {
		return nil, logError("SOURCE_CHANGED", "来源消息已变化，请重新加载")
	}
	if err := checkLogReorderDraftVersion(tx, draft.ProjectID, draft.ExpectedVersion); err != nil {
		return nil, err
	}
	checkIDs := append(append([]string{}, ids...), targets...)
	for _, placement := range draft.Placements {
		if placement.Anchor.Kind == "message" {
			checkIDs = append(checkIDs, placement.Anchor.MessageID)
		}
	}
	section, err := check(tx, checkIDs)
	if err != nil {
		return nil, err
	}
	chain := clientOp
	if draft.History.SourceHead != "" {
		head, err := loadLogReorderHistory(tx, actor, draft.History.SourceHead, draft.ProjectID, channel)
		if err != nil {
			return nil, err
		}
		// Merged sections chain undo per section and channel.
		if logSectionIsMultiChannel(current) && head.SectionID != draft.SectionID {
			return nil, logError("NOT_FOUND", "排序历史不可用")
		}
		// Heads record their own channel's version, so moves in the other channels of a
		// merged section do not break this channel's chain. Single channel: same value.
		if head.Version != channelVersion {
			return nil, logError("SOURCE_CHANGED", "排序历史的来源版本已变化")
		}
		chain = head.Chain
	}
	rows, err := logOrderedChannel(tx, channel)
	if err != nil {
		return nil, err
	}
	return &LogReorderHistory{
		ProjectID: draft.ProjectID, SectionID: draft.SectionID, ChannelID: channel, Chain: chain,
		Source: section.Source, MessageIDs: ids, Gaps: logReorderGaps(rows, ids), Placements: commit.changes, BeforeOrder: logOrderHash(rows),
	}, nil
}

func (h *LogReorderHistory) Finish(tx *gorm.DB, clientOp string, record map[string]any) error {
	if h == nil {
		return nil
	}
	rows, err := logOrderedChannel(tx, h.ChannelID)
	if err != nil {
		return err
	}
	channelVersion, err := logSourceVersionDB(tx, h.ChannelID)
	if err != nil {
		return err
	}
	// The receipt carries the window token (section version); the head keeps the channel version.
	sectionVersion, err := logSectionSourceVersionDB(tx, LogSection{Source: h.Source})
	if err != nil {
		return err
	}
	h.Version = channelVersion
	h.OrderHash = logOrderHash(rows)
	record["history"] = LogReorderHistoryReceipt{Token: clientOp, SourceVersion: sectionVersion, Changed: h.OrderHash != h.BeforeOrder || len(h.Placements) != 0}
	return nil
}

func (h *LogReorderHistory) Record(tx *gorm.DB, actor, clientOp, hash string, result map[string]any) error {
	if h != nil {
		result[logReorderHistoryPrivateKey] = h
		defer delete(result, logReorderHistoryPrivateKey)
	}
	return RecordMessageOperation(tx, actor, clientOp, hash, result)
}

// Restore positions commit only against the recorded logical after state. The
// latest source receipt proves intervening source revisions came from this chain.
func RestoreLogMessageReorder(actor string, input LogReorderRestoreRequest, canReorderAll bool,
	space func(float64, float64, int) bool, gap float64,
) (any, error) {
	if input.ClientOpID == "" || input.ExpectedVersion < 1 || input.ExpectedVersion >= LogMaxVersion {
		return nil, logError("INVALID_INPUT", "缺少排序历史操作标识或草稿版本")
	}
	p, _, err := loadLogProjectForDesign(input.ProjectID, actor)
	if err != nil {
		return nil, err
	}
	check, err := PrepareLogReorderHistory(actor, input.ChannelID, input.ProjectID, input.SectionID)
	if err != nil {
		return nil, err
	}
	hash, replay, err := MessageOperationReplay(actor, input.ClientOpID, "message.reorder.restore", input)
	if err != nil || replay != nil {
		return replay, err
	}
	db := model.GetDB()
	h, err := loadLogReorderHistory(db, actor, input.Token, input.ProjectID, input.ChannelID)
	if err != nil {
		return nil, err
	}
	if h.SectionID != input.SectionID {
		return nil, logError("NOT_FOUND", "排序历史不可用")
	}
	var result map[string]any
	err = RunLogReorderTransaction(db, input.ChannelID, h.MessageIDs, true, func(tx *gorm.DB, allowRebalance bool) error {
		v, err := lockLogReorderSource(tx, input.ChannelID)
		if err != nil {
			return err
		}
		if err := checkLogReorderDraftVersion(tx, input.ProjectID, input.ExpectedVersion); err != nil {
			return err
		}
		head, err := loadLogReorderHistory(tx, actor, input.SourceHead, input.ProjectID, input.ChannelID)
		if err != nil {
			return err
		}
		if head.Chain != h.Chain || head.Version != v {
			return logError("SOURCE_CHANGED", "来源消息已变化，无法恢复排序")
		}
		visible := append([]string{}, h.MessageIDs...)
		for _, pair := range h.Placements {
			for _, place := range []LogElementPlacement{pair.Before, pair.After} {
				if place.Anchor.Kind == "message" {
					visible = append(visible, place.Anchor.MessageID)
				}
			}
		}
		section, err := check(tx, visible)
		if err != nil {
			return err
		}
		if !sameLogReorderSource(h.Source, section.Source) || p.DraftVersion != input.ExpectedVersion {
			return logError("VERSION_CONFLICT", "来源片段已变化，无法恢复排序")
		}
		rows, err := logOrderedChannel(tx, h.ChannelID)
		if err != nil {
			return err
		}
		byID := make(map[string]logOrderedMessage, len(h.MessageIDs))
		for _, id := range h.MessageIDs {
			byID[id] = logOrderedMessage{}
		}
		for _, row := range rows {
			if _, selected := byID[row.ID]; selected {
				byID[row.ID] = row
			}
		}
		for _, id := range h.MessageIDs {
			row := byID[id]
			if row.ID == "" || (!canReorderAll && row.UserID != actor) {
				return logError("PERMISSION_DENIED", "没有权限恢复消息排序")
			}
		}
		before := logOrderHash(rows)
		if before != h.OrderHash {
			return logError("SOURCE_CHANGED", "消息顺序已变化，无法恢复排序")
		}
		commit, placements, err := prepareLogReorderRestoreDraft(p, h.Placements)
		if err != nil {
			return err
		}
		inverse := &LogReorderHistory{ProjectID: p.ID, SectionID: section.ID, ChannelID: h.ChannelID, Source: section.Source,
			Chain: h.Chain, MessageIDs: h.MessageIDs, Gaps: logReorderGaps(rows, h.MessageIDs), Placements: commit.changes, BeforeOrder: before}
		moved := !sameLogGaps(h.Gaps, inverse.Gaps)
		for _, id := range h.MessageIDs {
			v := byID[id].Version
			if err := model.MessageUpdateTx(tx, id, &v, map[string]any{"updated_at": time.Now()}); err != nil {
				return err
			}
		}
		if moved {
			if err := restoreLogReorderGaps(tx, h, rows, space, gap, allowRebalance); err != nil {
				return err
			}
		}
		if err := commit.Apply(tx); err != nil {
			return err
		}
		result = map[string]any{"draft_version": commit.DraftVersion(), "placements": placements, "reordered": moved}
		if err := inverse.Finish(tx, input.ClientOpID, result); err != nil {
			return err
		}
		if inverse.OrderHash != h.BeforeOrder {
			return logError("VERSION_CONFLICT", "无法恢复原排序")
		}
		return inverse.Record(tx, actor, input.ClientOpID, hash, result)
	})
	if err != nil {
		if replay := ReplayCommittedMessageOperation(actor, input.ClientOpID, hash); replay != nil {
			return replay, nil
		}
	}
	return result, err
}

func sameLogReorderSource(a, b LogSourceSpec) bool {
	fromEqual := a.FromTime == nil && b.FromTime == nil || a.FromTime != nil && b.FromTime != nil && a.FromTime.Equal(*b.FromTime)
	return a.ChannelID == b.ChannelID && slices.Equal(a.ChannelIDs, b.ChannelIDs) && a.MergeMode == b.MergeMode && fromEqual && a.FromExclusive == b.FromExclusive && a.ToTime.Equal(b.ToTime) &&
		a.IncludeOOC == b.IncludeOOC && a.IncludeArchived == b.IncludeArchived &&
		slices.Equal(slices.Sorted(slices.Values(a.IdentityIDs)), slices.Sorted(slices.Values(b.IdentityIDs)))
}

func sameLogGaps(a, b []logReorderGap) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

func restoreLogReorderGaps(tx *gorm.DB, h *LogReorderHistory, rows []logOrderedMessage,
	space func(float64, float64, int) bool, gap float64, allowRebalance bool,
) error {
	selected := make(map[string]bool, len(h.MessageIDs))
	for _, id := range h.MessageIDs {
		selected[id] = true
	}
	for attempt := 0; attempt < 2; attempt++ {
		stationary := make([]float64, 0, len(rows)-len(selected))
		for _, row := range rows {
			if !selected[row.ID] {
				stationary = append(stationary, row.DisplayOrder)
			}
		}
		next := make(map[string]float64, len(selected))
	slots:
		for _, slot := range h.Gaps {
			i := slot.Index
			if i < 0 || i > len(stationary) {
				return logError("SOURCE_CHANGED", "原排序落点不可用")
			}
			start, step := 0.0, gap
			switch {
			case i > 0 && i < len(stationary):
				start = stationary[i-1]
				if !space(start, stationary[i], len(slot.IDs)) {
					break slots
				}
				step = (stationary[i] - start) / float64(len(slot.IDs)+1)
			case i == 0 && len(stationary) > 0:
				start, step = stationary[0]-gap, gap/float64(len(slot.IDs)+1)
			case i > 0:
				start = stationary[i-1]
			}
			for _, id := range slot.IDs {
				prev := start
				start += step
				if !(start > prev) || (i < len(stationary) && !(start < stationary[i])) {
					break slots
				}
				next[id] = start
			}
		}
		if len(next) == len(selected) {
			for _, slot := range h.Gaps {
				for _, id := range slot.IDs {
					if err := model.MessageUpdateTx(tx, id, nil, map[string]any{"display_order": next[id]}); err != nil {
						return err
					}
				}
			}
			return nil
		}
		if attempt == 0 {
			if !allowRebalance {
				return ErrLogReorderNeedsRebalance
			}
			if err := model.RebalanceChannelDisplayOrderTx(tx, h.ChannelID); err != nil {
				return err
			}
			var err error
			rows, err = logOrderedChannel(tx, h.ChannelID)
			if err != nil {
				return err
			}
		}
	}
	return logError("VERSION_CONFLICT", "无法分配原排序落点")
}

func prepareLogReorderRestoreDraft(p *model.LogProjectModel, changes []LogExclusionRestore) (*LogMessageReorderCommit, []LogElementPlacement, error) {
	commit := &LogMessageReorderCommit{projectID: p.ID, version: p.DraftVersion}
	placements := []LogElementPlacement{}
	if len(changes) == 0 {
		return commit, placements, nil
	}
	var draft map[string]json.RawMessage
	if err := json.Unmarshal([]byte(p.DraftJSON), &draft); err != nil {
		return nil, nil, err
	}
	var elements []map[string]json.RawMessage
	if err := json.Unmarshal(draft["elements"], &elements); err != nil {
		return nil, nil, err
	}
	byID := make(map[string]map[string]json.RawMessage, len(elements))
	for _, e := range elements {
		var id string
		_ = json.Unmarshal(e["id"], &id)
		byID[id] = e
	}
	for _, pair := range changes {
		element := byID[pair.After.ElementID]
		var anchor LogAnchor
		var order int64
		if element == nil || json.Unmarshal(element["anchor"], &anchor) != nil || json.Unmarshal(element["order"], &order) != nil ||
			anchor != pair.After.Anchor || order != pair.After.Order {
			return nil, nil, logError("VERSION_CONFLICT", "元素落点已变化，无法恢复排序")
		}
		element["anchor"], _ = json.Marshal(pair.Before.Anchor)
		element["order"], _ = json.Marshal(pair.Before.Order)
		placements = append(placements, pair.Before)
		commit.changes = append(commit.changes, LogExclusionRestore{Before: pair.After, After: pair.Before})
	}
	draft["elements"], _ = json.Marshal(elements)
	raw, err := json.Marshal(draft)
	if err != nil {
		return nil, nil, err
	}
	if len(raw) > 2<<20 {
		return nil, nil, logError("TOO_LARGE", "草稿超过 2MB")
	}
	commit.draftJSON = string(raw)
	return commit, placements, nil
}
