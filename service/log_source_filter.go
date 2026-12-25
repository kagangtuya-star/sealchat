package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"

	htmlnode "golang.org/x/net/html"
	"gorm.io/gorm"
	"sealchat/model"
)

// Per-section content filters. SQL still owns visibility, ranges and manual
// exclusions; these filters depend on parsed content, so every LOG output reads
// sections through logSourceFilter instead of re-implementing them. Nothing here
// is written back: the stored message stays the only editable source.

// logFilterScanBatch bounds each read once a filtered run needs more than one page.
const logFilterScanBatch = 500

// logFilterColumns are the message columns the filter decides on.
const logFilterColumns = "id, channel_id, display_order, created_at, version, content, user_id, is_whisper"

// logSourceFilter applies one section's content filters. A nil filter means both
// options are off and callers keep their original path.
type logSourceFilter struct {
	dropDice   bool
	dropImages bool
	overrides  map[string]string
	display    *messageDisplayResolver
}

func logSourceFilterEnabled(s LogSection) bool {
	return s.Source.RemoveDiceCommands || s.Source.RemoveImages
}

func newLogSourceFilter(s LogSection, overrides map[string]string, viewerID string) *logSourceFilter {
	if !logSourceFilterEnabled(s) {
		return nil
	}
	return &logSourceFilter{
		dropDice: s.Source.RemoveDiceCommands, dropImages: s.Source.RemoveImages, overrides: overrides,
		display: newMessageDisplayResolver("", viewerID, messageDisplayLogArchive),
	}
}

// apply returns the message as this section shows it, or false when the section
// drops it. The draft's content override is part of the result, so callers must
// not apply it again. m must carry User so bot messages are recognized, and it is
// never modified: other sections may show the same message differently.
func (f *logSourceFilter) apply(m *model.MessageModel) (*model.MessageModel, bool) {
	if f == nil {
		return m, true
	}
	if override := f.overrides[m.ID]; override != "" {
		f.display = f.display.forChannel(m.ChannelID)
		m = logApplyContentOverride(f.display, m, override)
	}
	if f.dropDice && isExportDiceCommandMessage(m, buildFilteredPlainContent(m.Content, !f.dropImages)) {
		return nil, false
	}
	if f.dropImages {
		next := *m
		next.OmitImages = true
		content, removed, empty := stripMessageImages(m.Content)
		if removed {
			// Only a message that lost its images may disappear; one that was
			// already blank is not this option's concern.
			if empty {
				return nil, false
			}
			next.Content = content
			next.SuppressEmbed = true
		}
		m = &next
	}
	return m, true
}

// LogFilteredAnchor locates a dropped message that LOG elements are anchored to.
// PrevID is the closest preceding message the section still shows ("" at its start).
type LogFilteredAnchor struct {
	MessageID string `json:"messageId"`
	PrevID    string `json:"prevId"`
}

// logSectionAnchorIDs are the message IDs the draft's elements use in one section.
func logSectionAnchorIDs(elements []LogElement, sectionID string) map[string]bool {
	out := map[string]bool{}
	for _, e := range elements {
		if e.Anchor.SectionID == sectionID && e.Anchor.Kind == "message" {
			out[e.Anchor.MessageID] = true
		}
	}
	return out
}

// logRelocateFilteredAnchors returns elements as the filtered timeline orders
// them: anchors on dropped messages follow the preceding visible message. It is a
// planning copy; the draft keeps the original anchors.
func logRelocateFilteredAnchors(elements []LogElement, anchors map[string][]LogFilteredAnchor) []LogElement {
	if len(anchors) == 0 {
		return elements
	}
	out := append([]LogElement(nil), elements...)
	for i := range out {
		anchor := out[i].Anchor
		if anchor.Kind != "message" {
			continue
		}
		for _, a := range anchors[anchor.SectionID] {
			if a.MessageID != anchor.MessageID {
				continue
			}
			if a.PrevID == "" {
				out[i].Anchor = LogAnchor{Kind: "sectionStart", SectionID: anchor.SectionID}
			} else {
				out[i].Anchor.MessageID, out[i].Anchor.Side = a.PrevID, "after"
			}
			break
		}
	}
	return out
}

// logFilteredPage is one page of a filtered section.
type logFilteredPage struct {
	// Raw holds the stored messages, Shown the same messages as the section shows them.
	Raw, Shown []*model.MessageModel
	Anchors    []LogFilteredAnchor
	// Next is the resume position when more visible messages exist, else nil.
	Next map[string]logCursorKey
	last *model.MessageModel
}

// logReadFilteredPage collects up to limit visible messages and looks ahead to the
// next visible one, so a page is never empty while later messages remain and the
// last page never carries a cursor. Dropped messages passed on the way belong to
// this page. Memory stays bounded by the page and one read batch per channel.
func logReadFilteredPage(stream *logMergeStream, filter *logSourceFilter, limit int, anchorIDs map[string]bool) (*logFilteredPage, error) {
	// The previous page consumed everything up to this page's first visible
	// message, so only the section start can have dropped messages before it.
	prevID := ""
	page := &logFilteredPage{Raw: []*model.MessageModel{}, Shown: []*model.MessageModel{}}
	for {
		m, err := stream.Next()
		if err != nil {
			return nil, err
		}
		if m == nil {
			return page, nil
		}
		shown, keep := filter.apply(m)
		if !keep {
			if anchorIDs[m.ID] {
				page.Anchors = append(page.Anchors, LogFilteredAnchor{MessageID: m.ID, PrevID: prevID})
			}
			page.last = m
			// A run of dropped messages is scanned in larger steps.
			stream.batch = logFilterScanBatch
			continue
		}
		if len(page.Shown) == limit {
			page.Next = stream.PositionsBeforeLast()
			return page, nil
		}
		page.Raw, page.Shown = append(page.Raw, m), append(page.Shown, shown)
		page.last, prevID = m, m.ID
	}
}

// logFilteredTargetWindow returns the target with up to around visible messages on
// each side. stream starts at the section start for merged sections; for a single
// channel, behind reads backwards from the target instead. A dropped target does
// not exist in the section, like an excluded one.
func logFilteredTargetWindow(stream func(positions map[string]logCursorKey) *logMergeStream, behind func() *gorm.DB, filter *logSourceFilter, target *model.MessageModel, around int) (*logFilteredPage, error) {
	page := &logFilteredPage{}
	notFound := logError("NOT_FOUND", "消息不存在")
	shownTarget, keep := filter.apply(target)
	if !keep {
		return nil, notFound
	}
	var positions map[string]logCursorKey
	found := behind != nil
	if found {
		key := target
		for len(page.Raw) < around {
			var rows []*model.MessageModel
			if err := logOrderAfter(behind(), key.DisplayOrder, key.CreatedAt, key.ID, false).Order("display_order DESC, created_at DESC, id DESC").Limit(logFilterScanBatch).Find(&rows).Error; err != nil {
				return nil, err
			}
			for _, m := range rows {
				if shown, keep := filter.apply(m); keep && len(page.Raw) < around {
					page.Raw, page.Shown = append(page.Raw, m), append(page.Shown, shown)
				}
			}
			if len(rows) < logFilterScanBatch {
				break
			}
			key = rows[len(rows)-1]
		}
		slices.Reverse(page.Raw)
		slices.Reverse(page.Shown)
		page.Raw, page.Shown = append(page.Raw, target), append(page.Shown, shownTarget)
		positions = map[string]logCursorKey{target.ChannelID: {Order: target.DisplayOrder, CreatedAt: target.CreatedAt, ID: target.ID}}
	}
	rest := stream(positions)
	for after := 0; !found || after < around; {
		m, err := rest.Next()
		if err != nil {
			return nil, err
		}
		if m == nil {
			break
		}
		shown, keep := filter.apply(m)
		if !keep {
			continue
		}
		page.Raw, page.Shown = append(page.Raw, m), append(page.Shown, shown)
		switch {
		case found:
			after++
		case m.ID == target.ID:
			found = true
		case len(page.Raw) > around:
			page.Raw, page.Shown = page.Raw[1:], page.Shown[1:]
		}
	}
	if !found {
		return nil, notFound
	}
	return page, nil
}

// logFilteredQuotes resolves the messages quoted by shown inside the same section
// and through the same filter, so a summary never reveals what the section drops.
func logFilteredQuotes(base *gorm.DB, filter *logSourceFilter, shown []*model.MessageModel) (map[string]*model.MessageModel, error) {
	quotes := map[string]*model.MessageModel{}
	ids := []string{}
	for _, m := range shown {
		if m.QuoteID != "" {
			ids = append(ids, m.QuoteID)
		}
	}
	if len(ids) == 0 {
		return quotes, nil
	}
	var rows []*model.MessageModel
	if err := base.Where("id IN ? AND is_revoked = ?", ids, false).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		if q, keep := filter.apply(row); keep {
			quotes[row.ID] = q
		}
	}
	return quotes, nil
}

// logCountFilteredAfterRange counts the messages after the section's end time that
// its filters would show, reading them in batches.
func logCountFilteredAfterRange(p *model.LogProjectModel, s LogSection, userID string) (count int64, latest *time.Time, err error) {
	var draft LogDraft
	if err := json.Unmarshal([]byte(p.DraftJSON), &draft); err != nil {
		return 0, nil, err
	}
	filter := newLogSourceFilter(s, draft.MessageContentOverrides, userID)
	readAll := logSectionReadAll(userID, s)
	stream := newLogMergeStream(s, func(channel string) *gorm.DB {
		q := logChannelSourceQueryDB(model.GetDB(), p, s, channel, userID, readAll[channel], false).Where("created_at > ?", s.Source.ToTime)
		return logPreloadSender(q.Select(logFilterColumns))
	}, logFilterScanBatch, nil)
	for {
		m, err := stream.Next()
		if err != nil || m == nil {
			return count, latest, err
		}
		if _, keep := filter.apply(m); !keep {
			continue
		}
		count++
		if latest == nil || m.CreatedAt.After(*latest) {
			created := m.CreatedAt
			latest = &created
		}
	}
}

// logPreloadSender loads just enough of the author to recognize bots.
func logPreloadSender(q *gorm.DB) *gorm.DB {
	return q.Preload("User", func(db *gorm.DB) *gorm.DB { return db.Select("id, is_bot") })
}

// logSectionRow is what PDF planning needs to know about one message.
type logSectionRow struct {
	ID               string
	UserID           string
	SenderIdentityID string
}

// logFilteredSectionRows lists a filtered section's visible messages without their
// content, plus the dropped messages elements are anchored to (PDF planning).
func logFilteredSectionRows(ctx context.Context, p *model.LogProjectModel, s LogSection, userID string, overrides map[string]string, anchorIDs map[string]bool, remaining int) ([]logSectionRow, []LogFilteredAnchor, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	filter := newLogSourceFilter(s, overrides, userID)
	stream := logSectionMergeStream(model.GetDB().WithContext(ctx), p, s, userID, logSectionReadAll(userID, s), false, logFilterScanBatch, func(q *gorm.DB) *gorm.DB {
		return logPreloadSender(q.Select(logFilterColumns + ", sender_identity_id"))
	})
	rows, anchors, prevID := []logSectionRow{}, []LogFilteredAnchor{}, ""
	for {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		m, err := stream.Next()
		if err != nil || m == nil {
			return rows, anchors, err
		}
		if _, keep := filter.apply(m); !keep {
			if anchorIDs[m.ID] {
				anchors = append(anchors, LogFilteredAnchor{MessageID: m.ID, PrevID: prevID})
			}
			continue
		}
		if len(rows) >= remaining {
			return nil, nil, logPDFNodeLimitError()
		}
		prevID = m.ID
		rows = append(rows, logSectionRow{ID: m.ID, UserID: m.UserID, SenderIdentityID: m.SenderIdentityID})
	}
}

// ---- image removal ----

// stripMessageImages removes every image from raw message content (TipTap JSON,
// legacy markup or a mix of both) and tidies only the blocks and line breaks the
// images leave behind. Content without images is returned unchanged; empty reports
// that nothing readable remains.
func stripMessageImages(content string) (stripped string, removed, empty bool) {
	if next, changed, blank, ok := stripTipTapDocImages([]byte(content)); ok {
		if !changed {
			return content, false, blank
		}
		return string(next), true, blank
	}
	var out strings.Builder
	empty = true
	plain := func(segment string) {
		next, changed := stripMarkupImages(segment)
		removed = removed || changed
		// The parentheses wrapped around OOC text are not content by themselves.
		if strings.Trim(stripRichText(next), "（）() \t\r\n\u00a0\u200b") != "" || strings.Contains(strings.ToLower(next), "<audio") {
			empty = false
		}
		out.WriteString(next)
	}
	remaining := content
	for {
		start := findTipTapJSONStart(remaining)
		end := -1
		if start >= 0 {
			end = findJSONEnd(remaining[start:])
		}
		if end < 0 {
			plain(remaining)
			break
		}
		plain(remaining[:start])
		segment := remaining[start : start+end]
		if next, changed, blank, ok := stripTipTapDocImages([]byte(segment)); ok {
			removed, empty = removed || changed, empty && blank
			if changed && blank {
				// An empty rich segment in mixed text would otherwise render as literal JSON.
				head, pos := trimAroundRemovedImage(out.String(), remaining, start+end)
				if len(head) != out.Len() {
					out.Reset()
					out.WriteString(head)
				}
				remaining = remaining[pos:]
				continue
			}
			if changed {
				segment = string(next)
			}
			out.WriteString(segment)
		} else {
			empty = false
			out.WriteString(segment)
		}
		remaining = remaining[start+end:]
	}
	if !removed {
		return content, false, empty
	}
	return out.String(), true, empty
}

type tiptapRawNode map[string]json.RawMessage

func (n tiptapRawNode) kind() string {
	var kind string
	_ = json.Unmarshal(n["type"], &kind)
	return strings.ToLower(strings.TrimSpace(kind))
}

func (n tiptapRawNode) isImage() bool {
	switch n.kind() {
	case "image":
		return true
	case "smartlink":
		// Only a link whose visible side is a picture; text links to images stay.
		var attrs struct {
			TextType string `json:"textType"`
		}
		return json.Unmarshal(n["attrs"], &attrs) == nil && attrs.TextType == "image"
	}
	return false
}

// encode keeps type first (stored documents are recognized by their {"type":"doc"
// prefix) and copies every untouched value byte for byte.
func (n tiptapRawNode) encode() json.RawMessage {
	keys := make([]string, 0, len(n))
	for key := range n {
		if key != "type" {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	var out bytes.Buffer
	out.WriteString(`{"type":`)
	out.Write(n["type"])
	for _, key := range keys {
		name, _ := json.Marshal(key)
		out.WriteByte(',')
		out.Write(name)
		out.WriteByte(':')
		out.Write(n[key])
	}
	out.WriteByte('}')
	return out.Bytes()
}

var tiptapEmptyParagraph = json.RawMessage(`{"type":"paragraph"}`)

// stripTipTapDocImages handles one complete TipTap document; ok is false for
// anything else.
func stripTipTapDocImages(raw []byte) (out json.RawMessage, removed, blank, ok bool) {
	var root tiptapRawNode
	if json.Unmarshal(raw, &root) != nil || root.kind() != "doc" {
		return nil, false, false, false
	}
	removed, blank, err := root.stripImages(0)
	if err != nil {
		return nil, false, false, false
	}
	return root.encode(), removed, blank, true
}

// stripImages edits the node's content in place. blank reports that the node holds
// nothing a reader would see.
func (n tiptapRawNode) stripImages(depth int) (removed, blank bool, err error) {
	if depth > 200 {
		return false, false, errors.New("content nested too deeply")
	}
	kind := n.kind()
	switch kind {
	case "text":
		var text string
		_ = json.Unmarshal(n["text"], &text)
		return false, strings.Trim(text, " \t\r\n\u00a0\u200b\ufeff") == "", nil
	case "hardbreak", "performancecommand":
		return false, true, nil
	}
	var children []json.RawMessage
	if len(n["content"]) > 0 {
		if err := json.Unmarshal(n["content"], &children); err != nil {
			return false, false, err
		}
	}
	if len(children) == 0 {
		// Childless containers are blank; any other leaf (rule, mention, action) is content.
		return false, isTipTapBlockNode(kind) && kind != "horizontalrule" || kind == "doc" || kind == "tableheader", nil
	}
	isBreak := func(raw json.RawMessage) bool {
		var node tiptapRawNode
		return json.Unmarshal(raw, &node) == nil && node.kind() == "hardbreak"
	}
	kept := make([]json.RawMessage, 0, len(children))
	blank = true
	for i := 0; i < len(children); i++ {
		var child tiptapRawNode
		if json.Unmarshal(children[i], &child) != nil || child == nil {
			kept = append(kept, children[i])
			continue
		}
		if child.isImage() {
			removed = true
			// An image on its own line takes that line's break with it.
			if len(kept) == 0 || isBreak(kept[len(kept)-1]) {
				if i+1 < len(children) && isBreak(children[i+1]) {
					i++
				} else if i+1 == len(children) && len(kept) > 0 {
					kept = kept[:len(kept)-1]
				}
			}
			continue
		}
		childRemoved, childBlank, err := child.stripImages(depth + 1)
		if err != nil {
			return false, false, err
		}
		if childRemoved {
			removed = true
			childKind := child.kind()
			cell := childKind == "tablecell" || childKind == "tableheader" || childKind == "tablerow"
			// Cells and rows keep the table's shape; other emptied blocks disappear.
			if childBlank && !cell {
				continue
			}
			kept = append(kept, child.encode())
		} else {
			kept = append(kept, children[i])
		}
		blank = blank && childBlank
	}
	if !removed {
		return false, blank, nil
	}
	switch kind {
	case "listitem", "taskitem":
		// A list item must start with a paragraph; the image may have been its only one.
		var first tiptapRawNode
		if len(kept) > 0 && (json.Unmarshal(kept[0], &first) != nil || first.kind() != "paragraph") {
			kept = append([]json.RawMessage{tiptapEmptyParagraph}, kept...)
		}
	case "tablecell", "tableheader":
		if len(kept) == 0 {
			kept = append(kept, tiptapEmptyParagraph)
		}
	}
	if len(kept) == 0 {
		delete(n, "content")
		return true, true, nil
	}
	var content bytes.Buffer
	content.WriteByte('[')
	for i, child := range kept {
		if i > 0 {
			content.WriteByte(',')
		}
		content.Write(child)
	}
	content.WriteByte(']')
	n["content"] = content.Bytes()
	return true, blank, nil
}

// stripMarkupImages removes <img> elements and [CQ:image] tokens from legacy content.
func stripMarkupImages(content string) (string, bool) {
	spans := cqImageTokenPattern.FindAllStringIndex(content, -1)
	if strings.Contains(strings.ToLower(content), "<img") {
		tokenizer := htmlnode.NewTokenizer(strings.NewReader(content))
		for offset := 0; ; {
			kind := tokenizer.Next()
			end := offset + len(tokenizer.Raw())
			if kind == htmlnode.StartTagToken || kind == htmlnode.SelfClosingTagToken {
				if name, _ := tokenizer.TagName(); string(name) == "img" {
					spans = append(spans, []int{offset, end})
				}
			}
			if kind == htmlnode.ErrorToken {
				break
			}
			offset = end
		}
	}
	if len(spans) == 0 {
		return content, false
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i][0] < spans[j][0] })
	out, position := "", 0
	for _, span := range spans {
		if span[0] < position {
			continue
		}
		out += content[position:span[0]]
		position = span[1]
		out, position = trimAroundRemovedImage(out, content, position)
	}
	return out + content[position:], true
}

// trimAroundRemovedImage drops the elements and the single line break that only
// existed for the image removed between before and content[position:].
func trimAroundRemovedImage(before, content string, position int) (string, int) {
	for {
		head := strings.TrimRight(before, " \t\u00a0")
		rest := strings.TrimLeft(content[position:], " \t\u00a0")
		restAt := len(content) - len(rest)
		if tag := trailingOpenTag(head); tag != "" && tag != "td" && tag != "th" {
			if close := leadingTag(rest); close.closing && close.name == tag {
				before = head[:strings.LastIndex(head, "<")]
				position = restAt + close.length
				continue
			}
		}
		lineStart := head == "" || strings.HasSuffix(head, "\n") || trailingBreakTag(head) > 0
		if !lineStart {
			return before, position
		}
		next := 0
		switch {
		case strings.HasPrefix(rest, "\r\n"):
			next = 2
		case strings.HasPrefix(rest, "\n"):
			next = 1
		default:
			if tag := leadingTag(rest); tag.name == "br" {
				next = tag.length
			}
		}
		if next > 0 {
			return head, restAt + next
		}
		if rest == "" && head != "" {
			if n := trailingBreakTag(head); n > 0 {
				return head[:len(head)-n], len(content)
			}
			return strings.TrimSuffix(strings.TrimSuffix(head, "\n"), "\r"), len(content)
		}
		return before, position
	}
}

type markupTag struct {
	name    string
	closing bool
	length  int
}

func leadingTag(s string) markupTag {
	if !strings.HasPrefix(s, "<") {
		return markupTag{}
	}
	end := strings.IndexByte(s, '>')
	if end < 0 {
		return markupTag{}
	}
	body := s[1:end]
	closing := strings.HasPrefix(body, "/")
	fields := strings.Fields(strings.Trim(body, "/"))
	if len(fields) == 0 {
		return markupTag{}
	}
	return markupTag{name: strings.ToLower(fields[0]), closing: closing, length: end + 1}
}

func trailingOpenTag(s string) string {
	if !strings.HasSuffix(s, ">") || strings.HasSuffix(s, "/>") {
		return ""
	}
	start := strings.LastIndex(s, "<")
	if start < 0 {
		return ""
	}
	tag := leadingTag(s[start:])
	if tag.closing || tag.name == "br" || tag.name == "hr" || start+tag.length != len(s) {
		return ""
	}
	return tag.name
}

func trailingBreakTag(s string) int {
	if !strings.HasSuffix(s, ">") {
		return 0
	}
	start := strings.LastIndex(s, "<")
	if start < 0 {
		return 0
	}
	if tag := leadingTag(s[start:]); tag.name == "br" && start+tag.length == len(s) {
		return tag.length
	}
	return 0
}
