package service

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"sealchat/model"
)

// A section may merge up to this many channels into one timeline.
const logMaxSectionChannels = 8

// channelMarks is a small per-project label/color table keyed by source channel.
const logMaxChannelMarks = 64

const logMaxChannelMarkLabel = 40

var logChannelMarkColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// LogChannelMark overrides how one source channel is labelled in the workbench and finished output.
type LogChannelMark struct {
	Label string `json:"label,omitempty"`
	Color string `json:"color,omitempty"`
}

// logSectionChannels is the only reader of a section's channels. Merge priority
// for equal timestamps follows this order; legacy sections yield [channelId].
func logSectionChannels(s LogSection) []string {
	if len(s.Source.ChannelIDs) > 0 {
		return s.Source.ChannelIDs
	}
	if s.Source.ChannelID == "" {
		return nil
	}
	return []string{s.Source.ChannelID}
}

func logSectionHasChannel(s LogSection, channelID string) bool {
	for _, id := range logSectionChannels(s) {
		if id == channelID {
			return true
		}
	}
	return false
}

func logSectionIsMultiChannel(s LogSection) bool { return len(logSectionChannels(s)) > 1 }

func logDraftHasMultiChannelSection(d *LogDraft) bool {
	for _, s := range d.Sections {
		if logSectionIsMultiChannel(s) {
			return true
		}
	}
	return false
}

// normalizeLogSourceChannels validates channelIds and folds a single channel back
// to the legacy channelId-only form, so single-channel drafts stay byte-compatible.
func normalizeLogSourceChannels(s *LogSourceSpec) error {
	if s.MergeMode != "" && s.MergeMode != "time" && s.MergeMode != "channel" {
		return logError("INVALID_INPUT", "频道排列方式无效")
	}
	if len(s.ChannelIDs) < 2 || s.MergeMode == "time" {
		s.MergeMode = ""
	}
	if len(s.ChannelIDs) == 0 {
		s.ChannelIDs = nil
		return nil
	}
	if len(s.ChannelIDs) > logMaxSectionChannels || s.ChannelIDs[0] != s.ChannelID {
		return logError("INVALID_INPUT", "来源频道无效")
	}
	seen := map[string]bool{}
	for _, id := range s.ChannelIDs {
		if id == "" || len(id) > 100 || strings.TrimSpace(id) != id || seen[id] {
			return logError("INVALID_INPUT", "来源频道无效")
		}
		seen[id] = true
	}
	if len(s.ChannelIDs) == 1 {
		s.ChannelIDs = nil
	}
	return nil
}

func validateLogChannelMarks(d *LogDraft) error {
	if len(d.ChannelMarks) == 0 {
		d.ChannelMarks = nil
		return nil
	}
	if len(d.ChannelMarks) > logMaxChannelMarks {
		return logError("INVALID_INPUT", "频道标识数量超出上限")
	}
	used := map[string]bool{}
	for _, s := range d.Sections {
		for _, id := range logSectionChannels(s) {
			used[id] = true
		}
	}
	for id, mark := range d.ChannelMarks {
		if !used[id] {
			return logError("INVALID_INPUT", "频道标识引用了未使用的频道")
		}
		if mark.Label == "" && mark.Color == "" {
			return logError("INVALID_INPUT", "频道标识为空")
		}
		if mark.Color != "" && !logChannelMarkColor.MatchString(mark.Color) {
			return logError("INVALID_INPUT", "频道颜色须为 #RRGGBB")
		}
		if mark.Label != "" {
			if strings.TrimSpace(mark.Label) != mark.Label || len([]rune(mark.Label)) > logMaxChannelMarkLabel || strings.IndexFunc(mark.Label, unicode.IsControl) >= 0 {
				return logError("INVALID_INPUT", "频道显示名无效")
			}
		}
	}
	return nil
}

// logDefaultChannelColor mirrors the frontend channelHue/channelDefaultColor:
// hsl(hue 62% 52%) over UTF-16 code units, rounded to #RRGGBB.
func logDefaultChannelColor(channelID string) string {
	h := 0
	for _, unit := range utf16.Encode([]rune(channelID)) {
		h = (h*31 + int(unit)) % 360
	}
	s, l := 0.62, 0.52
	c := (1 - math.Abs(2*l-1)) * s
	hp := float64(h) / 60
	x := c * (1 - math.Abs(math.Mod(hp, 2)-1))
	var r, g, b float64
	switch {
	case hp < 1:
		r, g = c, x
	case hp < 2:
		r, g = x, c
	case hp < 3:
		g, b = c, x
	case hp < 4:
		g, b = x, c
	case hp < 5:
		r, b = x, c
	default:
		r, b = c, x
	}
	m := l - c/2
	to := func(v float64) int { return int(math.Round((v + m) * 255)) }
	return fmt.Sprintf("#%02x%02x%02x", to(r), to(g), to(b))
}

func logSectionReadAll(userID string, s LogSection) map[string]bool {
	out := map[string]bool{}
	for _, id := range logSectionChannels(s) {
		out[id] = CanUserReadAllWhispersInChannel(userID, id)
	}
	return out
}

func logSourceVersionDB(db *gorm.DB, channelID string) (int64, error) {
	var v model.LogChannelVersionModel
	err := db.Where("channel_id = ?", channelID).Take(&v).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, nil
	}
	return v.Version, err
}

// logSectionSourceVersionDB keeps the single-channel version unchanged. A merged
// section hashes every channel version (in channelIds order) into a positive
// JS-safe integer, so clients keep treating it as an opaque equality token.
func logSectionSourceVersionDB(db *gorm.DB, s LogSection) (int64, error) {
	channels := logSectionChannels(s)
	if len(channels) == 1 {
		return logSourceVersionDB(db, channels[0])
	}
	var rows []model.LogChannelVersionModel
	if err := db.Where("channel_id IN ?", channels).Find(&rows).Error; err != nil {
		return 0, err
	}
	versions := map[string]int64{}
	for _, r := range rows {
		versions[r.ChannelID] = r.Version
	}
	hash := sha256.New()
	for _, id := range channels {
		hash.Write([]byte(id))
		hash.Write([]byte{0})
		hash.Write([]byte(strconv.FormatInt(versions[id], 10)))
		hash.Write([]byte{0})
	}
	sum := hash.Sum(nil)
	return int64(binary.BigEndian.Uint64(sum[:8])&(1<<52-1)) + 1, nil
}

func logSectionSourceVersion(s LogSection) (int64, error) {
	return logSectionSourceVersionDB(model.GetDB(), s)
}

// lockLogSectionSources creates and locks every channel version row in channel ID
// order, matching the lock order other multi-channel writers use.
func lockLogSectionSources(tx *gorm.DB, s LogSection) error {
	channels := append([]string(nil), logSectionChannels(s)...)
	sort.Strings(channels)
	for _, id := range channels {
		row := model.LogChannelVersionModel{ChannelID: id}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
			return err
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("channel_id = ?", id).Take(&row).Error; err != nil {
			return err
		}
	}
	return nil
}

// CheckLogReorderTargetsSameChannel rejects neighbours from another channel of a
// merged section; ranks only exist inside one channel.
func CheckLogReorderTargetsSameChannel(channelID string, targetIDs ...string) error {
	ids := []string{}
	for _, id := range targetIDs {
		if id = strings.TrimSpace(id); id != "" {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	var count int64
	if err := model.GetDB().Model(&model.MessageModel{}).Where("id IN ? AND channel_id <> ?", ids, channelID).Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return logError("CROSS_CHANNEL_REORDER", "只能在同一频道的消息之间调整")
	}
	return nil
}

// logCursorKey is one channel's merge position, encoded as [order, createdAt, id].
type logCursorKey struct {
	Order     float64
	CreatedAt time.Time
	ID        string
}

func (k logCursorKey) MarshalJSON() ([]byte, error) {
	return json.Marshal([]any{k.Order, k.CreatedAt, k.ID})
}

func (k *logCursorKey) UnmarshalJSON(raw []byte) error {
	var parts []json.RawMessage
	if err := json.Unmarshal(raw, &parts); err != nil || len(parts) != 3 {
		return errors.New("invalid cursor key")
	}
	if err := json.Unmarshal(parts[0], &k.Order); err != nil {
		return err
	}
	if err := json.Unmarshal(parts[1], &k.CreatedAt); err != nil {
		return err
	}
	return json.Unmarshal(parts[2], &k.ID)
}

func (k logCursorKey) valid() bool {
	return k.ID != "" && len(k.ID) <= 100 && !k.CreatedAt.IsZero() && !math.IsNaN(k.Order) && !math.IsInf(k.Order, 0)
}

// logMergeStream preserves each channel's (display_order, created_at, id) order.
// Sequential mode drains the first nonempty channel; otherwise compare heads by time.
// The merge state is fully described by each channel's last consumed key.
type logMergeStream struct {
	chans      []*logMergeChannel
	batch      int
	sequential bool
	// last is the channel of the most recent Next and lastAfter its key before it.
	last      *logMergeChannel
	lastAfter *logCursorKey
}

type logMergeChannel struct {
	index int
	id    string
	query func() *gorm.DB
	after *logCursorKey
	buf   []*model.MessageModel
	done  bool
}

// newLogMergeStream reads channels in priority order. query must return the
// visible rows of one channel (unordered, unlimited) and select at least
// id, display_order, created_at and channel_id.
func newLogMergeStream(s LogSection, query func(channel string) *gorm.DB, batch int, positions map[string]logCursorKey) *logMergeStream {
	m := &logMergeStream{batch: batch, sequential: s.Source.MergeMode == "channel"}
	for i, id := range logSectionChannels(s) {
		channel := id
		c := &logMergeChannel{index: i, id: channel, query: func() *gorm.DB { return query(channel) }}
		if key, ok := positions[channel]; ok {
			k := key
			c.after = &k
		}
		m.chans = append(m.chans, c)
	}
	return m
}

func (c *logMergeChannel) head(batch int) (*model.MessageModel, error) {
	if len(c.buf) == 0 && !c.done {
		q := c.query()
		if c.after != nil {
			q = logOrderAfter(q, c.after.Order, c.after.CreatedAt, c.after.ID, true)
		}
		var rows []*model.MessageModel
		if err := q.Order("display_order ASC, created_at ASC, id ASC").Limit(batch).Find(&rows).Error; err != nil {
			return nil, err
		}
		if len(rows) < batch {
			c.done = true
		}
		c.buf = rows
	}
	if len(c.buf) == 0 {
		return nil, nil
	}
	return c.buf[0], nil
}

func logMergeBefore(a *model.MessageModel, ai int, b *model.MessageModel, bi int) bool {
	if !a.CreatedAt.Equal(b.CreatedAt) {
		return a.CreatedAt.Before(b.CreatedAt)
	}
	if ai != bi {
		return ai < bi
	}
	return a.ID < b.ID
}

// Next returns the next merged message, or nil at the end.
func (m *logMergeStream) Next() (*model.MessageModel, error) {
	var best *logMergeChannel
	var bestRow *model.MessageModel
	for _, c := range m.chans {
		row, err := c.head(m.batch)
		if err != nil {
			return nil, err
		}
		if row != nil && (best == nil || logMergeBefore(row, c.index, bestRow, best.index)) {
			best, bestRow = c, row
			if m.sequential {
				break
			}
		}
	}
	if best == nil {
		return nil, nil
	}
	best.buf = best.buf[1:]
	m.last, m.lastAfter = best, best.after
	best.after = &logCursorKey{Order: bestRow.DisplayOrder, CreatedAt: bestRow.CreatedAt, ID: bestRow.ID}
	return bestRow, nil
}

// More reports whether any channel still has rows.
func (m *logMergeStream) More() (bool, error) {
	for _, c := range m.chans {
		row, err := c.head(m.batch)
		if err != nil {
			return false, err
		}
		if row != nil {
			return true, nil
		}
	}
	return false, nil
}

// Positions is the resumable merge state: the last consumed key per channel.
func (m *logMergeStream) Positions() map[string]logCursorKey {
	out := map[string]logCursorKey{}
	for _, c := range m.chans {
		if c.after != nil {
			out[c.id] = *c.after
		}
	}
	return out
}

// PositionsBeforeLast is Positions without the most recent Next, so a page that
// only looked at that message can resume with it.
func (m *logMergeStream) PositionsBeforeLast() map[string]logCursorKey {
	out := m.Positions()
	if m.last != nil {
		delete(out, m.last.id)
		if m.lastAfter != nil {
			out[m.last.id] = *m.lastAfter
		}
	}
	return out
}

// logChannelSourceQueryDB is the visibility query for one channel of a section.
// It shares every filter with the merged query; only the channel predicate differs.
func logChannelSourceQueryDB(db *gorm.DB, p *model.LogProjectModel, s LogSection, channelID, userID string, readAll, includeExcluded bool) *gorm.DB {
	q := db.Model(&model.MessageModel{}).Where("channel_id = ?", channelID)
	return ApplyWhisperVisibilityFilterWithReadAll(logSourceCommonFilters(q, p, s, includeExcluded), userID, readAll)
}

// logSectionMergeStream streams a whole section (through ToTime) in merged order.
// prepare adds selects, preloads and extra predicates to each channel query.
func logSectionMergeStream(db *gorm.DB, p *model.LogProjectModel, s LogSection, userID string, readAll map[string]bool, includeExcluded bool, batch int, prepare func(*gorm.DB) *gorm.DB) *logMergeStream {
	return newLogMergeStream(s, func(channel string) *gorm.DB {
		q := logChannelSourceQueryDB(db, p, s, channel, userID, readAll[channel], includeExcluded).Where("created_at <= ?", s.Source.ToTime)
		if prepare != nil {
			q = prepare(q)
		}
		return q
	}, batch, nil)
}

// logChannelRuns splits a merged sequence at every channel switch.
func logChannelRuns(messages []*model.MessageModel) [][]*model.MessageModel {
	var runs [][]*model.MessageModel
	for _, m := range messages {
		if n := len(runs); n > 0 && runs[n-1][0].ChannelID == m.ChannelID {
			runs[n-1] = append(runs[n-1], m)
			continue
		}
		runs = append(runs, []*model.MessageModel{m})
	}
	return runs
}

// logChannelLabels resolves the finished-output label and color of each channel
// used by the draft: channelMarks first, then the channel name / default hue.
func logChannelLabels(d *LogDraft) (map[string]LogChannelMark, error) {
	ids := []string{}
	seen := map[string]bool{}
	for _, s := range d.Sections {
		for _, id := range logSectionChannels(s) {
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	out := map[string]LogChannelMark{}
	if len(ids) == 0 {
		return out, nil
	}
	var channels []model.ChannelModel
	if err := model.GetDB().Unscoped().Select("id, name").Where("id IN ?", ids).Find(&channels).Error; err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, c := range channels {
		names[c.ID] = c.Name
	}
	for _, id := range ids {
		mark := d.ChannelMarks[id]
		if mark.Label == "" {
			mark.Label = names[id]
		}
		if mark.Color == "" {
			mark.Color = logDefaultChannelColor(id)
		}
		out[id] = mark
	}
	return out, nil
}

// validLogRendererToken checks design variables the renderer defines for every
// style package: channelMarker (auto|sidebar|tint|tag|none) and channelTint (0–30).
func validLogRendererToken(key string, v any) (valid, known bool) {
	switch key {
	case "channelMarker":
		s, ok := v.(string)
		return ok && (s == "auto" || s == "sidebar" || s == "tint" || s == "tag" || s == "none"), true
	case "channelTint":
		n, ok := v.(float64)
		return ok && !math.IsNaN(n) && n >= 0 && n <= 30, true
	}
	return false, false
}
