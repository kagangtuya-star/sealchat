package service

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"

	"gorm.io/gorm"
	"sealchat/model"
	"sealchat/protocol"
)

type LogMessageWindow struct {
	Messages []*model.MessageModel
	// Channel is the section's first channel; Channels holds every source channel by ID.
	Channel       *model.ChannelModel
	Channels      map[string]*model.ChannelModel
	World         *model.WorldModel
	NextCursor    *string
	SourceVersion int64
	// Presentations holds the read-only display projection by message ID.
	Presentations map[string]*LogMessagePresentation
	// FilteredAnchors places the elements anchored to messages the section's
	// content filters dropped between Messages. Empty without such filters.
	FilteredAnchors []LogFilteredAnchor
	// shown holds Messages as a filtered section shows them (same order); nil otherwise.
	shown []*model.MessageModel
}
type logMessageCursor struct {
	ProjectID     string    `json:"p"`
	SectionID     string    `json:"s"`
	DraftVersion  int64     `json:"d"`
	SourceVersion int64     `json:"v"`
	Filter        string    `json:"f"`
	Order         float64   `json:"o"`
	CreatedAt     time.Time `json:"t"`
	ID            string    `json:"i"`
	// Channels is the per-channel merge position of a multi-channel section.
	// Single-channel cursors never carry it and keep the legacy shape.
	Channels map[string]logCursorKey `json:"c,omitempty"`
}

func logSourceVersion(channelID string) (int64, error) {
	return logSourceVersionDB(model.GetDB(), channelID)
}

// LogProjectUsesSource rechecks design access before routing a source invalidation.
func LogProjectUsesSource(projectID, userID, channelID string) (bool, error) {
	p, _, err := loadLogProjectForDesign(projectID, userID)
	if err != nil {
		return false, err
	}
	var draft LogDraft
	if err := json.Unmarshal([]byte(p.DraftJSON), &draft); err != nil {
		return false, err
	}
	for _, section := range draft.Sections {
		if logSectionHasChannel(section, channelID) {
			return true, nil
		}
	}
	return false, nil
}

func logSourceQuery(p *model.LogProjectModel, s LogSection, userID string) *gorm.DB {
	return logSourceVisibilityQuery(p, s, userID).Where("created_at <= ?", s.Source.ToTime)
}

// 范围检查和来源读取共享全部可见性及下界条件，只分别应用结束时间。
func logSourceVisibilityQuery(p *model.LogProjectModel, s LogSection, userID string) *gorm.DB {
	return logSourceVisibilityQueryDB(model.GetDB(), p, s, userID, logSectionReadAll(userID, s), false)
}

// Transaction callers resolve whisper permissions before entering the transaction.
// includeExcluded only restores ordering metadata; all other visibility filters remain applied.
// Whisper access is decided per channel: a merged section ORs one
// (channel_id = ? AND that channel's whisper rule) group per channel.
func logSourceVisibilityQueryDB(db *gorm.DB, p *model.LogProjectModel, s LogSection, userID string, readAll map[string]bool, includeExcluded bool) *gorm.DB {
	channels := logSectionChannels(s)
	if len(channels) == 1 {
		return logChannelSourceQueryDB(db, p, s, channels[0], userID, readAll[channels[0]], includeExcluded)
	}
	return logSourceCommonFilters(logSectionChannelScope(db.Model(&model.MessageModel{}), s, userID, readAll), p, s, includeExcluded)
}

// logSectionChannelScope limits q to the section's channels with each channel's whisper rule.
func logSectionChannelScope(q *gorm.DB, s LogSection, userID string, readAll map[string]bool) *gorm.DB {
	channels := logSectionChannels(s)
	if len(channels) == 1 {
		return ApplyWhisperVisibilityFilterWithReadAll(q.Where("channel_id = ?", channels[0]), userID, readAll[channels[0]])
	}
	groups := make([]string, 0, len(channels))
	args := []any{}
	for _, id := range channels {
		if readAll[id] {
			groups = append(groups, "(channel_id = ?)")
			args = append(args, id)
			continue
		}
		groups = append(groups, "(channel_id = ? AND "+whisperVisibilitySQL+")")
		args = append(append(args, id), whisperVisibilityArgs(userID)...)
	}
	return q.Where("("+strings.Join(groups, " OR ")+")", args...)
}

func logSourceCommonFilters(q *gorm.DB, p *model.LogProjectModel, s LogSection, includeExcluded bool) *gorm.DB {
	q = q.Where("is_deleted = ? AND (is_revoked = ? OR is_revoked IS NULL)", false, false)
	if s.Source.FromTime != nil {
		op := ">="
		if s.Source.FromExclusive {
			op = ">"
		}
		q = q.Where("created_at "+op+" ?", *s.Source.FromTime)
	}
	if !s.Source.IncludeOOC {
		q = q.Where("COALESCE(ic_mode, 'ic') <> ?", "ooc")
	}
	if !s.Source.IncludeArchived {
		q = q.Where("is_archived = ?", false)
	}
	if len(s.Source.IdentityIDs) > 0 {
		q = q.Where("sender_identity_id IN ?", s.Source.IdentityIDs)
	}
	if !includeExcluded {
		q = q.Where("NOT EXISTS (SELECT 1 FROM log_message_exclusions e WHERE e.project_id = ? AND e.section_id = ? AND e.message_id = messages.id)", p.ID, s.ID)
	}
	return q
}

type LogSourceRangeCheck struct {
	Count         int64      `json:"count"`
	LatestTime    *time.Time `json:"latestTime"`
	DraftVersion  int64      `json:"draftVersion"`
	SourceVersion int64      `json:"sourceVersion"`
}

// CheckLogSourceRange 按需统计固定截止时间之后的可见消息，不影响普通分页。
func CheckLogSourceRange(projectID, sectionID, userID string, expectedVersion int64) (*LogSourceRangeCheck, error) {
	p, _, err := loadLogProjectForDesign(projectID, userID)
	if err != nil {
		return nil, err
	}
	if expectedVersion < 1 || expectedVersion > LogMaxVersion {
		return nil, logError("INVALID_INPUT", "版本无效")
	}
	if expectedVersion != p.DraftVersion {
		return nil, logError("SOURCE_CHANGED", "来源或排版范围已变化，请重新加载")
	}
	s, _, err := logSection(p, sectionID)
	if err != nil {
		return nil, err
	}
	version, err := logSectionSourceVersion(s)
	if err != nil {
		return nil, err
	}
	result := &LogSourceRangeCheck{DraftVersion: p.DraftVersion, SourceVersion: version}
	if logSourceFilterEnabled(s) {
		if result.Count, result.LatestTime, err = logCountFilteredAfterRange(p, s, userID); err != nil {
			return nil, err
		}
		if err := logVerifyWindow(p, s, version); err != nil {
			return nil, err
		}
		return result, nil
	}
	query := func() *gorm.DB {
		return logSourceVisibilityQuery(p, s, userID).Where("created_at > ?", s.Source.ToTime)
	}
	if err := query().Count(&result.Count).Error; err != nil {
		return nil, err
	}
	if result.Count > 0 {
		var latest model.MessageModel
		if err := query().Select("created_at").Order("created_at DESC").Take(&latest).Error; err != nil {
			return nil, err
		}
		result.LatestTime = &latest.CreatedAt
	}
	if err := logVerifyWindow(p, s, version); err != nil {
		return nil, err
	}
	return result, nil
}
func logWindowPreloads(q *gorm.DB) *gorm.DB {
	return q.Preload("User", func(db *gorm.DB) *gorm.DB { return db.Select("id, username, nickname, avatar, is_bot") }).Preload("Member", func(db *gorm.DB) *gorm.DB { return db.Select("id, nickname, channel_id, user_id") })
}
func logOrderAfter(q *gorm.DB, order float64, created time.Time, id string, after bool) *gorm.DB {
	op := ">"
	if !after {
		op = "<"
	}
	return q.Where("(display_order "+op+" ? OR (display_order = ? AND created_at "+op+" ?) OR (display_order = ? AND created_at = ? AND id "+op+" ?))", order, order, created, order, created, id)
}
func logSection(p *model.LogProjectModel, id string) (LogSection, string, error) {
	var draft LogDraft
	if err := json.Unmarshal([]byte(p.DraftJSON), &draft); err != nil {
		return LogSection{}, "", err
	}
	for _, s := range draft.Sections {
		if s.ID == id {
			raw, _ := json.Marshal(s.Source)
			digest := sha256.Sum256(raw)
			return s, hex.EncodeToString(digest[:]), nil
		}
	}
	return LogSection{}, "", logError("NOT_FOUND", "章节不存在")
}
func logVerifyWindow(p *model.LogProjectModel, s LogSection, version int64) error {
	v, err := logSectionSourceVersion(s)
	if err != nil {
		return err
	}
	var current model.LogProjectModel
	if err := model.GetDB().Select("id, draft_version, enabled").Where("id = ?", p.ID).Take(&current).Error; err != nil {
		return err
	}
	if v != version || current.DraftVersion != p.DraftVersion || !current.Enabled {
		return logError("SOURCE_CHANGED", "来源或排版范围已变化，请重新加载")
	}
	return nil
}

// LogDesignMessageData shapes one window message the way design reads expose it:
// the protocol message plus its author user and member. The design API and the
// background PDF render payload share it so both feed the renderer the same data.
func LogDesignMessageData(m *model.MessageModel, channelData *protocol.Channel) *protocol.Message {
	messageData := m.ToProtocolType2(channelData)
	if m.User != nil {
		messageData.User = m.User.ToProtocolType()
	} else if m.UserID != "" {
		messageData.User = &protocol.User{ID: m.UserID}
	}
	if m.Member != nil {
		messageData.Member = m.Member.ToProtocolType()
		if messageData.User != nil {
			messageData.Member.User = messageData.User
		}
	}
	return messageData
}

func QueryLogMessages(projectID, sectionID, userID, cursor, targetID string, limit int) (*LogMessageWindow, error) {
	if limit < 1 || limit > 200 {
		return nil, logError("INVALID_INPUT", "limit 须为 1～200")
	}
	p, _, err := loadLogProjectForDesign(projectID, userID)
	if err != nil {
		return nil, err
	}
	s, filter, err := logSection(p, sectionID)
	if err != nil {
		return nil, err
	}
	version, err := logSectionSourceVersion(s)
	if err != nil {
		return nil, err
	}
	channels := logSectionChannels(s)
	multi := len(channels) > 1
	var key logMessageCursor
	if cursor != "" {
		maxCursor := 2048
		if multi {
			maxCursor = 4096
		}
		if len(cursor) > maxCursor {
			return nil, logError("INVALID_INPUT", "游标无效")
		}
		raw, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil || json.Unmarshal(raw, &key) != nil || key.ProjectID != projectID || key.SectionID != sectionID || key.Filter != filter || key.ID == "" || len(key.ID) > 100 || key.CreatedAt.IsZero() || math.IsNaN(key.Order) || math.IsInf(key.Order, 0) || !logValidCursorChannels(key.Channels, channels, multi) {
			return nil, logError("INVALID_INPUT", "游标无效")
		}
		if key.SourceVersion != version || key.DraftVersion != p.DraftVersion {
			return nil, logError("SOURCE_CHANGED", "来源或排版范围已变化，请重新加载")
		}
	}
	window := &LogMessageWindow{Messages: []*model.MessageModel{}, SourceVersion: version, Channels: map[string]*model.ChannelModel{}}
	for _, id := range channels {
		channel, err := model.ChannelGet(id)
		if err != nil {
			return nil, err
		}
		window.Channels[id] = channel
	}
	window.Channel = window.Channels[channels[0]]
	window.World, err = GetWorldByID(p.WorldID)
	if err != nil {
		return nil, err
	}
	readAll := logSectionReadAll(userID, s)
	base := func() *gorm.DB {
		return logWindowPreloads(logSourceVisibilityQueryDB(model.GetDB(), p, s, userID, readAll, false).Where("created_at <= ?", s.Source.ToTime))
	}
	merged := func(positions map[string]logCursorKey, batch int, prepare func(*gorm.DB) *gorm.DB) *logMergeStream {
		return newLogMergeStream(s, func(channel string) *gorm.DB {
			return prepare(logChannelSourceQueryDB(model.GetDB(), p, s, channel, userID, readAll[channel], false).Where("created_at <= ?", s.Source.ToTime))
		}, batch, positions)
	}
	var draft LogDraft
	if logSourceFilterEnabled(s) {
		if err := json.Unmarshal([]byte(p.DraftJSON), &draft); err != nil {
			return nil, err
		}
	}
	contentFilter := newLogSourceFilter(s, draft.MessageContentOverrides, userID)
	switch {
	case contentFilter != nil && targetID != "":
		var target model.MessageModel
		if err := base().Where("id = ?", targetID).Take(&target).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, logError("NOT_FOUND", "消息不存在")
			}
			return nil, err
		}
		var behind func() *gorm.DB
		if !multi {
			behind = base
		}
		page, err := logFilteredTargetWindow(func(positions map[string]logCursorKey) *logMergeStream {
			return merged(positions, logFilterScanBatch, logWindowPreloads)
		}, behind, contentFilter, &target, 20)
		if err != nil {
			return nil, err
		}
		window.Messages, window.shown = page.Raw, page.Shown
	case contentFilter != nil:
		elements, err := logDraftElements(&draft)
		if err != nil {
			return nil, err
		}
		positions := key.Channels
		if cursor != "" && !multi {
			positions = map[string]logCursorKey{channels[0]: {Order: key.Order, CreatedAt: key.CreatedAt, ID: key.ID}}
		}
		page, err := logReadFilteredPage(merged(positions, limit+1, logWindowPreloads), contentFilter, limit, logSectionAnchorIDs(elements, sectionID))
		if err != nil {
			return nil, err
		}
		window.Messages, window.shown, window.FilteredAnchors = page.Raw, page.Shown, page.Anchors
		if page.Next != nil {
			// The cursor marks the last message read, shown or dropped.
			last := page.last
			next := logMessageCursor{ProjectID: projectID, SectionID: sectionID, DraftVersion: p.DraftVersion, SourceVersion: version, Filter: filter, Order: last.DisplayOrder, CreatedAt: last.CreatedAt, ID: last.ID}
			if multi {
				next.Channels = page.Next
			}
			raw, _ := json.Marshal(next)
			encoded := base64.RawURLEncoding.EncodeToString(raw)
			window.NextCursor = &encoded
		}
	case targetID != "" && multi:
		if window.Messages, err = logMergedTargetWindow(base, merged, targetID, 20); err != nil {
			return nil, err
		}
	case targetID != "":
		var target model.MessageModel
		if err := base().Where("id = ?", targetID).Take(&target).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, logError("NOT_FOUND", "消息不存在")
			}
			return nil, err
		}
		var before, after []*model.MessageModel
		if err := logOrderAfter(base(), target.DisplayOrder, target.CreatedAt, target.ID, false).Order("display_order DESC, created_at DESC, id DESC").Limit(20).Find(&before).Error; err != nil {
			return nil, err
		}
		if err := logOrderAfter(base(), target.DisplayOrder, target.CreatedAt, target.ID, true).Order("display_order ASC, created_at ASC, id ASC").Limit(20).Find(&after).Error; err != nil {
			return nil, err
		}
		for i := len(before) - 1; i >= 0; i-- {
			window.Messages = append(window.Messages, before[i])
		}
		window.Messages = append(window.Messages, &target)
		window.Messages = append(window.Messages, after...)
	case multi:
		// Each channel reads limit+1 rows once; at most limit are merged out, so
		// every channel head stays known and More() never needs another query.
		stream := merged(key.Channels, limit+1, logWindowPreloads)
		for len(window.Messages) < limit {
			m, err := stream.Next()
			if err != nil {
				return nil, err
			}
			if m == nil {
				break
			}
			window.Messages = append(window.Messages, m)
		}
		more, err := stream.More()
		if err != nil {
			return nil, err
		}
		if more && len(window.Messages) > 0 {
			last := window.Messages[len(window.Messages)-1]
			raw, _ := json.Marshal(logMessageCursor{ProjectID: projectID, SectionID: sectionID, DraftVersion: p.DraftVersion, SourceVersion: version, Filter: filter, Order: last.DisplayOrder, CreatedAt: last.CreatedAt, ID: last.ID, Channels: stream.Positions()})
			next := base64.RawURLEncoding.EncodeToString(raw)
			window.NextCursor = &next
		}
	default:
		q := base()
		if cursor != "" {
			q = logOrderAfter(q, key.Order, key.CreatedAt, key.ID, true)
		}
		if err := q.Order("display_order ASC, created_at ASC, id ASC").Limit(limit + 1).Find(&window.Messages).Error; err != nil {
			return nil, err
		}
		if len(window.Messages) > limit {
			window.Messages = window.Messages[:limit]
			last := window.Messages[limit-1]
			raw, _ := json.Marshal(logMessageCursor{ProjectID: projectID, SectionID: sectionID, DraftVersion: p.DraftVersion, SourceVersion: version, Filter: filter, Order: last.DisplayOrder, CreatedAt: last.CreatedAt, ID: last.ID})
			next := base64.RawURLEncoding.EncodeToString(raw)
			window.NextCursor = &next
		}
	}
	if s.Source.ShowQuoteContent && contentFilter != nil {
		quotes, err := logFilteredQuotes(base(), contentFilter, window.Messages)
		if err != nil {
			return nil, err
		}
		for i, m := range window.Messages {
			m.Quote = quotes[m.QuoteID]
			window.shown[i].Quote = m.Quote
		}
	} else if s.Source.ShowQuoteContent {
		// Quotes are independently filtered; never expand an inaccessible source.
		quoteIDs := []string{}
		for _, m := range window.Messages {
			if m.QuoteID != "" {
				quoteIDs = append(quoteIDs, m.QuoteID)
			}
		}
		quotes := map[string]*model.MessageModel{}
		if len(quoteIDs) > 0 {
			var rows []*model.MessageModel
			if err := base().Where("id IN ? AND is_revoked = ?", quoteIDs, false).Find(&rows).Error; err != nil {
				return nil, err
			}
			for _, m := range rows {
				quotes[m.ID] = m
			}
		}
		for _, m := range window.Messages {
			m.Quote = quotes[m.QuoteID]
		}
	}
	projected := window.Messages
	if contentFilter != nil {
		projected = window.shown
		// The projection hydrates whisper recipients on what it is given; the raw copies need them too.
		if err := hydrateWhisperTargetsForExport(window.Messages); err != nil {
			return nil, err
		}
	}
	if window.Presentations, err = logDesignPresentations(userID, sectionID, projected); err != nil {
		return nil, err
	}
	if contentFilter != nil {
		for i, m := range window.Messages {
			// Messages keep the stored content for editing; only the display differs.
			// An overridden body is always sent: the server decides which overrides apply.
			if shown := window.shown[i]; shown.Content != m.Content || draft.MessageContentOverrides[m.ID] != "" {
				if window.Presentations[m.ID] == nil {
					window.Presentations[m.ID] = &LogMessagePresentation{}
				}
				window.Presentations[m.ID].Content = &shown.Content
			}
		}
	}
	if err := logVerifyWindow(p, s, version); err != nil {
		return nil, err
	}
	return window, nil
}

func logValidCursorChannels(positions map[string]logCursorKey, channels []string, multi bool) bool {
	if !multi {
		return positions == nil
	}
	if len(positions) == 0 || len(positions) > len(channels) {
		return false
	}
	allowed := map[string]bool{}
	for _, id := range channels {
		allowed[id] = true
	}
	for id, k := range positions {
		if !allowed[id] || !k.valid() {
			return false
		}
	}
	return true
}

// logMergedTargetWindow walks merged keys from the section start up to the target,
// keeping only `around` keys on each side, then loads those messages in full.
func logMergedTargetWindow(base func() *gorm.DB, merged func(map[string]logCursorKey, int, func(*gorm.DB) *gorm.DB) *logMergeStream, targetID string, around int) ([]*model.MessageModel, error) {
	var target model.MessageModel
	if err := base().Select("id").Where("id = ?", targetID).Take(&target).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, logError("NOT_FOUND", "消息不存在")
		}
		return nil, err
	}
	stream := merged(nil, 500, func(q *gorm.DB) *gorm.DB { return q.Select("id, channel_id, display_order, created_at") })
	ids := []string{}
	found := false
	after := 0
	for !found || after < around {
		m, err := stream.Next()
		if err != nil {
			return nil, err
		}
		if m == nil {
			break
		}
		ids = append(ids, m.ID)
		if found {
			after++
			continue
		}
		if m.ID == targetID {
			found = true
			continue
		}
		if len(ids) > around {
			ids = ids[1:]
		}
	}
	if !found {
		return nil, logError("NOT_FOUND", "消息不存在")
	}
	var rows []*model.MessageModel
	if err := base().Where("id IN ?", ids).Find(&rows).Error; err != nil {
		return nil, err
	}
	byID := map[string]*model.MessageModel{}
	for _, m := range rows {
		byID[m.ID] = m
	}
	out := make([]*model.MessageModel, 0, len(ids))
	for _, id := range ids {
		if m := byID[id]; m != nil {
			out = append(out, m)
		}
	}
	return out, nil
}

// logSectionMergedRows reads a merged section's ordering keys plus extra columns
// through the shared merge stream (used by PDF planning).
func logSectionMergedRows(p *model.LogProjectModel, s LogSection, userID, columns string) ([]*model.MessageModel, error) {
	cols := "id, channel_id, display_order, created_at"
	if columns != "" {
		cols += ", " + columns
	}
	stream := logSectionMergeStream(model.GetDB(), p, s, userID, logSectionReadAll(userID, s), false, 1000, func(q *gorm.DB) *gorm.DB { return q.Select(cols) })
	out := []*model.MessageModel{}
	for {
		m, err := stream.Next()
		if err != nil || m == nil {
			return out, err
		}
		out = append(out, m)
	}
}
