package api

import (
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"sealchat/model"
	"sealchat/protocol"
	"sealchat/service"
	"sealchat/utils"
)

type hostRequest struct {
	embedScopeRequest
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

var hostCapabilities = map[string]string{
	"notes.index": "notes.read", "clues.index": "clues.read",
	"notes.list": "notes.read", "notes.get": "notes.read", "notes.create": "notes.write", "notes.update": "notes.write", "notes.delete": "notes.write", "notes.push": "notes.push",
	"clues.list": "clues.read", "clues.get": "clues.read", "clues.create": "clues.write", "clues.update": "clues.write", "clues.delete": "clues.write",
	"clues.publish": "clues.publish", "clues.reveal": "clues.publish", "clues.unpublish": "clues.publish",
	"notifications.show": "notifications.show", "notifications.push": "notifications.push", "notifications.check": "notifications.read",
}

func apiChannelExtensionHost(ctx *ChatContext, req *hostRequest) (any, error) {
	if req == nil || hostCapabilities[req.Method] == "" || len(req.Params) > 1<<20 {
		return nil, errors.New("INVALID_PARAMS")
	}
	capability := hostCapabilities[req.Method]
	scope, channel, err := resolveChannelExtensionScope(ctx, req.embedScopeRequest, capability)
	if err != nil {
		return nil, err
	}
	actor := ctx.User.ID
	if ctx.IsReadOnly() || scope.WorldID == "" || !service.IsWorldMember(scope.WorldID, actor) || service.EnsureStickyNoteChannelMembership(actor, channel) != nil {
		return nil, errors.New("PERMISSION_DENIED")
	}
	// Mutations return details. Never grant implicit read access via a write.
	domain, _, _ := strings.Cut(req.Method, ".")
	if domain != "notifications" && !service.HasChannelExtensionCapability(scope.Capabilities, domain+".read") {
		return nil, errors.New("CAPABILITY_DENIED")
	}
	var result any
	switch {
	case strings.HasSuffix(req.Method, ".index"):
		result, err = req.index(scope, actor)
	case domain == "notes":
		result, err = req.note(scope, actor)
	case domain == "clues":
		result, err = req.clue(scope.WorldID, actor)
	case domain == "notifications":
		result, err = req.notify(scope, actor)
	}
	switch {
	case err == nil:
		return result, nil
	case errors.Is(err, service.ErrWorldClueDenied), errors.Is(err, service.ErrWorldPermission):
		return nil, errors.New("PERMISSION_DENIED")
	case errors.Is(err, service.ErrWorldClueConflict), errors.Is(err, service.ErrStickyNoteConflict):
		return nil, errors.New("REVISION_CONFLICT")
	case errors.Is(err, service.ErrWorldClueNotFound), errors.Is(err, gorm.ErrRecordNotFound):
		return nil, errors.New("NOT_FOUND")
	case errors.Is(err, service.ErrWorldClueInvalid):
		return nil, errors.New("INVALID_PARAMS")
	default:
		return nil, embedPublicError(err)
	}
}

// Seed a subscription once, then recheck only the invalidated resource.
func (r *hostRequest) index(s *service.ResolvedChannelExtensionScope, actor string) (any, error) {
	var p struct{ ID string }
	if json.Unmarshal(r.Params, &p) != nil {
		return nil, errors.New("INVALID_PARAMS")
	}
	items := []map[string]any{}
	if r.Method == "notes.index" {
		var rows []model.StickyNoteModel
		query := model.GetDB().Select("id", "creator_id", "visibility", "viewer_ids", "editor_ids", "updated_at").
			Where("world_id = ? AND channel_id = ? AND is_deleted = ?", s.WorldID, s.ChannelID, false)
		if p.ID != "" {
			query = query.Where("id = ?", p.ID)
		}
		if err := query.Find(&rows).Error; err != nil {
			return nil, err
		}
		for i := range rows {
			if service.CanViewStickyNote(&rows[i], actor) {
				items = append(items, map[string]any{"id": rows[i].ID, "revision": rows[i].UpdatedAt.UnixMilli()})
			}
		}
		return items, nil
	}
	var rows []protocol.WorldClueSummary
	if p.ID == "" {
		var err error
		rows, err = service.WorldClueList(s.WorldID, actor, "")
		if err != nil {
			return nil, err
		}
	} else {
		item, err := service.WorldClueGet(s.WorldID, p.ID, actor)
		if errors.Is(err, service.ErrWorldClueNotFound) {
			return items, nil
		}
		if err != nil {
			return nil, err
		}
		rows = append(rows, item.WorldClueSummary)
	}
	for _, row := range rows {
		items = append(items, map[string]any{"id": row.ID, "revision": row.Revision, "status": row.Status, "publishSeq": row.PublishSeq})
	}
	return items, nil
}

func (r *hostRequest) note(s *service.ResolvedChannelExtensionScope, actor string) (any, error) {
	var p struct {
		NoteID                string `json:"noteId"`
		Title, Content, Color *string
		IsPinned              *bool
		Visibility            model.StickyNoteVisibility
		TargetUserIDs         []string
	}
	if json.Unmarshal(r.Params, &p) != nil {
		return nil, errors.New("INVALID_PARAMS")
	}
	if r.Method == "notes.list" {
		rows, err := model.StickyNoteListByChannel(s.ChannelID, false)
		if err != nil {
			return nil, err
		}
		items := []mcpNoteDTO{}
		for _, n := range rows {
			if n.WorldID == s.WorldID && service.CanViewStickyNote(n, actor) {
				items = append(items, mcpNoteDTOFrom(n))
			}
		}
		return items, nil
	}
	updates, err := mcpNoteUpdates(mcpNoteWriteInput{Title: p.Title, Content: p.Content, ContentText: p.Content, Color: p.Color, IsPinned: p.IsPinned})
	if err != nil {
		return nil, errors.New("INVALID_PARAMS")
	}
	if r.Method == "notes.create" {
		if p.Visibility == "" {
			p.Visibility = model.StickyNoteVisibilityOwner
		}
		if p.Visibility != model.StickyNoteVisibilityOwner && p.Visibility != model.StickyNoteVisibilityAll {
			return nil, errors.New("INVALID_PARAMS")
		}
		n := &model.StickyNoteModel{ChannelID: s.ChannelID, WorldID: s.WorldID, CreatorID: actor, Visibility: p.Visibility, IsPublic: true, Color: "yellow", NoteType: model.StickyNoteTypeText, DefaultW: 300, DefaultH: 250, Title: mcpValue(p.Title), Content: mcpValue(p.Content), ContentText: mcpValue(p.Content), IsPinned: mcpValue(p.IsPinned)}
		if color, ok := updates["color"].(string); ok {
			n.Color = color
		}
		world, err := service.GetWorldByID(s.WorldID)
		if err != nil {
			return nil, err
		}
		n.AppearanceJSON = world.StickyNoteDefaultAppearanceJSON
		if err = model.StickyNoteCreate(n); err != nil {
			return nil, err
		}
		n.LoadCreator()
		broadcastStickyNoteToVisibleUsers(s.ChannelID, protocol.EventStickyNoteCreated, "create", n)
		return mcpNoteDTOFrom(n), nil
	}
	if p.NoteID == "" {
		return nil, errors.New("INVALID_PARAMS")
	}
	n, err := model.StickyNoteGet(p.NoteID)
	if err != nil {
		return nil, err
	}
	if n.ChannelID != s.ChannelID || n.WorldID != s.WorldID || !service.CanViewStickyNote(n, actor) {
		return nil, gorm.ErrRecordNotFound
	}
	switch r.Method {
	case "notes.get":
		return mcpNoteDTOFrom(n), nil
	case "notes.delete":
		if !service.MCPCanDeleteStickyNote(n, actor) {
			return nil, service.ErrWorldPermission
		}
		if err = model.StickyNoteDelete(n.ID, actor); err != nil {
			return nil, err
		}
		broadcastStickyNoteDeleteToVisibleUsers(s.ChannelID, n)
	case "notes.update":
		if len(updates) == 0 {
			return nil, errors.New("INVALID_PARAMS")
		}
		now := time.Now()
		updates["updated_at"] = now
		result := model.GetDB().Model(&model.StickyNoteModel{}).Where("id = ? AND is_deleted = ? AND updated_at = ?", n.ID, false, n.UpdatedAt).
			Where("(editing_lock_user_id = '' OR editing_lock_user_id IS NULL OR editing_lock_expire_at IS NULL OR editing_lock_expire_at <= ? OR editing_lock_user_id = ?)", now, actor).Updates(updates)
		if result.Error != nil {
			return nil, result.Error
		}
		if result.RowsAffected != 1 {
			return nil, service.ErrStickyNoteConflict
		}
		current, err := loadStickyNoteForResponse(n.ID)
		if err != nil {
			return nil, err
		}
		broadcastStickyNoteUpdateTransition(s.ChannelID, n, current)
		if !service.CanViewStickyNote(current, actor) {
			return nil, service.ErrWorldPermission
		}
		return mcpNoteDTOFrom(current), nil
	case "notes.push":
		targets, err := service.PrepareStickyNotePush(n, actor, p.TargetUserIDs, true)
		if err != nil {
			return nil, err
		}
		n.LoadCreator()
		BroadcastStickyNoteToUsers(targets, protocol.EventStickyNotePushed, &protocol.StickyNoteEventPayload{Note: n.ToProtocolType(), Action: "push", TargetUserIDs: targets})
	}
	return nil, nil
}

func (r *hostRequest) clue(world, actor string) (any, error) {
	var p struct {
		worldClueWriteBody
		ClueID             string
		ExpectedPublishSeq *int64
		TargetUserIDs      []string
	}
	if json.Unmarshal(r.Params, &p) != nil {
		return nil, errors.New("INVALID_PARAMS")
	}
	id := p.ClueID
	if id == "" && r.Method != "clues.list" && r.Method != "clues.create" {
		return nil, errors.New("INVALID_PARAMS")
	}
	var item *protocol.WorldClueDetail
	var err error
	switch r.Method {
	case "clues.list":
		return service.WorldClueList(world, actor, "")
	case "clues.get":
		return service.WorldClueGet(world, id, actor)
	case "clues.create":
		created, err := service.WorldClueCreate(world, actor, service.WorldClueCreateInput{Title: mcpValue(p.Title), Kind: mcpValue(p.Kind), ContentFormat: mcpValue(p.ContentFormat), Content: mcpValue(p.Content), ImageAttachmentID: mcpValue(p.ImageAttachmentID), ImageURL: mcpValue(p.ImageURL), EmbedURL: mcpValue(p.EmbedURL), DefaultAccess: model.WorldClueAccessNone})
		if err != nil {
			return nil, err
		}
		item = &created.WorldClueDetail
	case "clues.update":
		item, err = service.WorldClueUpdate(world, id, actor, service.WorldClueUpdateInput{Title: p.Title, Kind: p.Kind, ContentFormat: p.ContentFormat, Content: p.Content, ImageAttachmentID: p.ImageAttachmentID, ImageURL: p.ImageURL, EmbedURL: p.EmbedURL, ExpectedRevision: p.ExpectedRevision})
	case "clues.delete":
		if err = service.WorldClueDelete(world, id, actor, p.ExpectedRevision); err != nil {
			return nil, err
		}
		broadcastWorldClueChanged(world, id, "remove", 0)
		return nil, nil
	default:
		if p.ExpectedPublishSeq == nil || *p.ExpectedPublishSeq < 0 {
			return nil, errors.New("INVALID_PARAMS")
		}
		seq := *p.ExpectedPublishSeq
		if r.Method == "clues.unpublish" {
			item, err = service.WorldClueUnpublish(world, id, actor, seq)
		} else {
			var result *service.WorldCluePublishResult
			if r.Method == "clues.reveal" {
				result, err = service.WorldClueReveal(world, id, actor, p.TargetUserIDs, seq)
			} else {
				result, err = service.WorldCluePublish(world, id, actor, seq)
			}
			if err != nil {
				return nil, err
			}
			item = result.Clue
			broadcastWorldCluePublished(world, id, item.PublishSeq, result.RecipientIDs)
		}
	}
	if err != nil {
		return nil, err
	}
	hint := ""
	if r.Method == "clues.reveal" {
		hint = "revealed"
	}
	broadcastWorldClueChange(world, item.ID, "upsert", item.Revision, hint)
	return item, nil
}

func (r *hostRequest) notify(s *service.ResolvedChannelExtensionScope, actor string) (any, error) {
	if r.Method == "notifications.check" {
		return true, nil
	}
	var p struct {
		Title, Content string
		Target         struct {
			Type    string
			UserIDs []string
		}
	}
	if json.Unmarshal(r.Params, &p) != nil || strings.TrimSpace(p.Title) == "" || strings.TrimSpace(p.Content) == "" || utf8.RuneCountInString(p.Title) > 64 || utf8.RuneCountInString(p.Content) > 120 {
		return nil, errors.New("INVALID_PARAMS")
	}
	if !allowEmbedRate(actor, r.Method, 3) {
		return nil, errors.New("RATE_LIMITED")
	}
	source := s.Scope.ID
	if s.Form != nil {
		source = s.Form.Name
	} else if s.App != nil {
		source = s.App.Manifest.Name
	}
	event := map[string]any{"op": protocol.OpEvent, "type": "host-notification", "id": utils.NewID(), "worldId": s.WorldID, "channelId": s.ChannelID, "source": source, "title": p.Title, "content": p.Content, "timestamp": time.Now().UnixMilli()}
	if r.Method == "notifications.show" {
		return event, nil
	}
	var recipients []string
	var err error
	switch p.Target.Type {
	case "users":
		recipients, err = service.ChannelPushTargets(s.ChannelID, p.Target.UserIDs)
	case "world", "channel":
		if p.Target.Type == "world" && !service.IsWorldAdmin(s.WorldID, actor) {
			return nil, service.ErrWorldPermission
		}
		recipients, err = buildOnlineWorldMemberRecipients(s.WorldID, userId2ConnInfoGlobal)
	default:
		return nil, errors.New("INVALID_PARAMS")
	}
	if err != nil {
		return nil, err
	}
	for _, id := range recipients {
		if p.Target.Type == "channel" && (service.EnsureStickyNoteChannelMembership(id, s.ChannelID) != nil || !service.CanReadChannelByUserId(id, s.ChannelID)) {
			continue
		}
		conns, ok := userId2ConnInfoGlobal.Load(id)
		if !ok || conns == nil {
			continue
		}
		conns.Range(func(conn *WsSyncConn, info *ConnInfo) bool {
			if info != nil && !info.IsObserver && !info.IsGuest && info.currentWorldID() == s.WorldID {
				writeConnJSONAndPrune(conns, conn, event)
			}
			return true
		})
	}
	return nil, nil
}
