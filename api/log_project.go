package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"

	"github.com/gofiber/fiber/v2"
	"sealchat/pm"
	"sealchat/protocol"
	"sealchat/service"
)

// Other sessions of the same user also need the invalidation. Only the
// originating connection adopts the commit directly from its command reply.
func notifyLogDraftChange(ctx *ChatContext, projectID string, version int64) {
	if ctx.UserId2ConnInfo == nil {
		return
	}
	event := fiber.Map{"op": protocol.OpEvent, "type": "log-project-draft-changed", "projectId": projectID, "draftVersion": version}
	for _, userID := range service.LogDraftChangeRecipients(projectID, ctx.UserId2ConnInfo.Exists) {
		if conns, _ := ctx.UserId2ConnInfo.Load(userID); conns != nil {
			conns.Range(func(conn *WsSyncConn, info *ConnInfo) bool {
				if conn != ctx.Conn && info != nil && !info.IsObserver && !info.IsGuest && info.User != nil && !info.User.IsBot {
					writeConnJSONAndPrune(conns, conn, event)
				}
				return true
			})
		}
	}
}

func bindLogProjectRoutes(auth fiber.Router) {
	bindLogStyleRoutes(auth)
	bindLogReleaseRoutes(auth)
	auth.Get("/message-mutation-jobs/:jobId", logAuthentication, logMutationJobGet)
	auth.Get("/message-mutation-jobs/:jobId/items", logAuthentication, logMutationJobGet)
	auth.Get("/worlds/:worldId/log-project", logAuthentication, logProjectGet)
	auth.Put("/worlds/:worldId/log-project", logAuthentication, logProjectPut)
	auth.Get("/log/layout/:slug", logAuthentication, logLayoutGet)
	auth.Put("/log/projects/:id/draft", logAuthentication, logDraftPut)
	auth.Post("/log/projects/:id/export", logAuthentication, logExportCreate)
	auth.Get("/log/pdf-capability", logAuthentication, logPDFCapabilityGet)
	auth.Get("/log/projects/:id/sections/:sectionId/messages", logAuthentication, logMessagesGet)
	auth.Get("/log/projects/:id/sections/:sectionId/range-check", logAuthentication, logSourceRangeCheckGet)
	auth.Get("/log/projects/:id/sections/:sectionId/messages/:messageId/assets/:assetKey", logAuthentication, logBodyAssetGet)
	auth.Get("/log/projects/:id/assets/:assetId", logAuthentication, logProjectAssetGet)
	auth.Get("/log/projects/:id/sections/:sectionId/message-context/:messageId", logAuthentication, logMessagesGet)
	auth.Put("/log/projects/:id/sections/:sectionId/exclusions", logAuthentication, logExclusionsPut)
	auth.Get("/log/projects/:id/bookmarks", logAuthentication, logBookmarksGet)
	auth.Get("/log/projects/:id/bookmarks/:bookmarkId", logAuthentication, logBookmarkGet)
	auth.Post("/log/projects/:id/bookmarks", logAuthentication, logBookmarkCreate)
	auth.Patch("/log/projects/:id/bookmarks/:bookmarkId", logAuthentication, logBookmarkPatch)
	auth.Delete("/log/projects/:id/bookmarks/:bookmarkId", logAuthentication, logBookmarkDelete)
}

func logBodyAssetGet(c *fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	c.Set("X-Content-Type-Options", "nosniff")
	c.Set("Referrer-Policy", "no-referrer")
	u := getCurUser(c)
	if u == nil {
		return logResponse(c, nil, &service.LogError{Code: "UNAUTHENTICATED", Message: "请先登录"})
	}
	asset, err := service.GetLogBodyAsset(c.Context(), c.Params("id"), c.Params("sectionId"), c.Params("messageId"), c.Params("assetKey"), u.ID)
	if err != nil {
		return logResponse(c, nil, err)
	}
	c.Set("Content-Type", asset.MIME)
	return c.Send(asset.Data)
}

// logProjectAssetGet serves images registered in the LOG draft to its designers only.
func logProjectAssetGet(c *fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	c.Set("X-Content-Type-Options", "nosniff")
	c.Set("Referrer-Policy", "no-referrer")
	u := getCurUser(c)
	if u == nil {
		return logResponse(c, nil, &service.LogError{Code: "UNAUTHENTICATED", Message: "请先登录"})
	}
	asset, err := service.GetLogProjectAsset(c.Context(), c.Params("id"), c.Params("assetId"), u.ID)
	if err != nil {
		return logResponse(c, nil, err)
	}
	c.Set("Content-Type", asset.MIME)
	return c.Send(asset.Data)
}

func logAuthentication(c *fiber.Ctx) error {
	err := SignCheckMiddleware(c)
	if c.Response().StatusCode() == fiber.StatusUnauthorized {
		return logResponse(c, nil, &service.LogError{Code: "UNAUTHENTICATED", Message: "请先登录"})
	}
	return err
}

func logResponse(c *fiber.Ctx, data any, err error) error {
	c.Set("Cache-Control", "no-store")
	if err == nil {
		return c.JSON(fiber.Map{"data": data})
	}
	var domain *service.LogError
	if !errors.As(err, &domain) {
		domain = &service.LogError{Code: "INTERNAL_ERROR", Message: "LOG 操作失败"}
	}
	status := map[string]int{"INVALID_INPUT": 400, "INVALID_PATCH": 400, "INVALID_IDENTITY": 400, "PREVIEW_EXPIRED": 409, "UNAUTHENTICATED": 401, "PERMISSION_DENIED": 403, "NOT_FOUND": 404, "VERSION_CONFLICT": 409, "SOURCE_CHANGED": 409, "SLUG_TAKEN": 409, "TOO_LARGE": 413, "INVALID_TEMPLATE": 422, "RATE_LIMITED": 429, "PDF_UNAVAILABLE": 503}[domain.Code]
	if status == 0 {
		status = 500
	}
	return c.Status(status).JSON(fiber.Map{"error": domain})
}

func logDecodeBody(c *fiber.Ctx, target any) error {
	return logDecodeBodyLimit(c, target, 2<<20)
}

func logDecodeBodyLimit(c *fiber.Ctx, target any, limit int) error {
	if len(c.Body()) > limit {
		return &service.LogError{Code: "TOO_LARGE", Message: "请求超过 " + strconv.Itoa(limit>>20) + "MB"}
	}
	d := json.NewDecoder(bytes.NewReader(c.Body()))
	d.DisallowUnknownFields()
	if err := d.Decode(target); err != nil {
		return &service.LogError{Code: "INVALID_INPUT", Message: "请求格式无效"}
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return &service.LogError{Code: "INVALID_INPUT", Message: "请求格式无效"}
	}
	return nil
}

func logProjectGet(c *fiber.Ctx) error {
	u := getCurUser(c)
	if u == nil {
		return logResponse(c, nil, &service.LogError{Code: "UNAUTHENTICATED", Message: "请先登录"})
	}
	data, err := service.GetLogProject(c.Params("worldId"), u.ID)
	return logResponse(c, data, err)
}
func logProjectPut(c *fiber.Ctx) error {
	u := getCurUser(c)
	if u == nil {
		return logResponse(c, nil, &service.LogError{Code: "UNAUTHENTICATED", Message: "请先登录"})
	}
	var input service.LogProjectUpdate
	if err := logDecodeBody(c, &input); err != nil {
		return logResponse(c, nil, err)
	}
	data, err := service.UpdateLogProject(c.Params("worldId"), u.ID, input)
	return logResponse(c, data, err)
}
func logLayoutGet(c *fiber.Ctx) error {
	u := getCurUser(c)
	if u == nil {
		return logResponse(c, nil, &service.LogError{Code: "UNAUTHENTICATED", Message: "请先登录"})
	}
	data, err := service.ResolveLogLayout(c.Params("slug"), u.ID)
	return logResponse(c, data, err)
}

func logDraftPut(c *fiber.Ctx) error {
	u := getCurUser(c)
	if u == nil {
		return logResponse(c, nil, &service.LogError{Code: "UNAUTHENTICATED", Message: "请先登录"})
	}
	var input service.LogDraftUpdate
	if err := logDecodeBody(c, &input); err != nil {
		return logResponse(c, nil, err)
	}
	data, err := service.SaveLogDraft(c.Params("id"), u.ID, input)
	if err == nil {
		notifyLogDraftViewers(c.Params("id"), data.DraftVersion, "draft")
	}
	return logResponse(c, data, err)
}
func logExclusionsPut(c *fiber.Ctx) error {
	u := getCurUser(c)
	if u == nil {
		return logResponse(c, nil, &service.LogError{Code: "UNAUTHENTICATED", Message: "请先登录"})
	}
	var input service.LogExclusionUpdate
	// Conditional undo contains both old and new placements; it can exceed the
	// draft's 2MB cap. Keep the larger allowance local to this bounded operation.
	if err := logDecodeBodyLimit(c, &input, 8<<20); err != nil {
		return logResponse(c, nil, err)
	}
	result, err := service.UpdateLogExclusionsWithPlacements(c.Params("id"), c.Params("sectionId"), u.ID, input)
	if err == nil {
		reason := "exclusions"
		if len(result.ChangedMessageIDs) == 0 && len(result.Placements) == 0 {
			reason = "draft"
		}
		notifyLogDraftViewers(c.Params("id"), result.DraftVersion, reason)
	}
	return logResponse(c, result, err)
}

func logBookmarksGet(c *fiber.Ctx) error {
	u := getCurUser(c)
	if u == nil {
		return logResponse(c, nil, &service.LogError{Code: "UNAUTHENTICATED", Message: "请先登录"})
	}
	items, err := service.ListLogBookmarks(c.Params("id"), u.ID)
	return logResponse(c, fiber.Map{"items": items}, err)
}

func logBookmarkCreate(c *fiber.Ctx) error {
	u := getCurUser(c)
	if u == nil {
		return logResponse(c, nil, &service.LogError{Code: "UNAUTHENTICATED", Message: "请先登录"})
	}
	var input service.LogBookmarkCreate
	if err := logDecodeBody(c, &input); err != nil {
		return logResponse(c, nil, err)
	}
	item, err := service.CreateLogBookmark(c.Params("id"), u.ID, input)
	if err == nil {
		notifyLogBookmarkViewers(c.Params("id"), item)
	}
	return logResponse(c, item, err)
}

func logBookmarkGet(c *fiber.Ctx) error {
	u := getCurUser(c)
	if u == nil {
		return logResponse(c, nil, &service.LogError{Code: "UNAUTHENTICATED", Message: "请先登录"})
	}
	item, err := service.GetLogBookmark(c.Params("id"), u.ID, c.Params("bookmarkId"))
	return logResponse(c, item, err)
}

func logBookmarkPatch(c *fiber.Ctx) error {
	u := getCurUser(c)
	if u == nil {
		return logResponse(c, nil, &service.LogError{Code: "UNAUTHENTICATED", Message: "请先登录"})
	}
	var input service.LogBookmarkUpdate
	if err := logDecodeBody(c, &input); err != nil {
		return logResponse(c, nil, err)
	}
	item, err := service.UpdateLogBookmark(c.Params("id"), u.ID, c.Params("bookmarkId"), input)
	if err == nil {
		notifyLogBookmarkViewers(c.Params("id"), item)
	}
	return logResponse(c, item, err)
}

func logBookmarkDelete(c *fiber.Ctx) error {
	u := getCurUser(c)
	if u == nil {
		return logResponse(c, nil, &service.LogError{Code: "UNAUTHENTICATED", Message: "请先登录"})
	}
	item, err := service.GetLogBookmark(c.Params("id"), u.ID, c.Params("bookmarkId"))
	if err != nil {
		return logResponse(c, nil, err)
	}
	err = service.DeleteLogBookmark(c.Params("id"), u.ID, c.Params("bookmarkId"))
	if err == nil {
		notifyLogBookmarkViewers(c.Params("id"), item)
	}
	return logResponse(c, fiber.Map{"success": err == nil}, err)
}
func logMessagesGet(c *fiber.Ctx) error {
	u := getCurUser(c)
	if u == nil {
		return logResponse(c, nil, &service.LogError{Code: "UNAUTHENTICATED", Message: "请先登录"})
	}
	limit, err := strconv.Atoi(c.Query("limit", "100"))
	if err != nil {
		return logResponse(c, nil, &service.LogError{Code: "INVALID_INPUT", Message: "limit 无效"})
	}
	window, err := service.QueryLogMessages(c.Params("id"), c.Params("sectionId"), u.ID, c.Query("cursor"), c.Params("messageId"), limit)
	if err != nil {
		return logResponse(c, nil, err)
	}
	items := make([]fiber.Map, 0, len(window.Messages))
	systemAdmin := pm.CanWithSystemRole(u.ID, pm.PermModAdmin)
	// Merged sections carry several channels; role ranks and reorder rights stay per channel.
	type channelAccess struct {
		data        *protocol.Channel
		rank        int
		reorderAll  bool
		targetRanks map[string]int
	}
	authors := map[string][]string{}
	seenAuthors := map[string]bool{}
	for _, m := range window.Messages {
		if key := m.ChannelID + "\x00" + m.UserID; !seenAuthors[key] {
			authors[m.ChannelID] = append(authors[m.ChannelID], m.UserID)
			seenAuthors[key] = true
		}
	}
	access := map[string]*channelAccess{}
	for id, channel := range window.Channels {
		targetRanks, err := service.ChannelMemberRoleRanks(channel, authors[id])
		if err != nil {
			return logResponse(c, nil, err)
		}
		access[id] = &channelAccess{data: channel.ToProtocolType(), rank: getChannelMemberRoleRank(channel, channel.ID, u.ID), reorderAll: canReorderAllMessages(u.ID, channel), targetRanks: targetRanks}
	}
	for _, m := range window.Messages {
		a := access[m.ChannelID]
		if a == nil {
			continue
		}
		own := m.UserID == u.ID
		targetRank := a.targetRanks[m.UserID]
		moderate := a.rank >= channelMemberRoleRankAdmin && a.rank > targetRank
		edit := !m.IsRevoked && !m.IsDeleted && (own || (window.World.AllowAdminEditMessages && moderate))
		messageData := service.LogDesignMessageData(m, a.data)
		item := fiber.Map{"message": messageData, "version": m.Version, "capabilities": fiber.Map{
			"edit": edit, "changeIdentity": edit, "reorder": !m.IsDeleted && (own || a.reorderAll), "revoke": !m.IsDeleted && !m.IsRevoked && own, "remove": !m.IsDeleted && (own || systemAdmin || moderate), "editAppearance": edit,
		}}
		if p := window.Presentations[m.ID]; p != nil {
			item["presentation"] = p
		}
		items = append(items, item)
	}
	data := fiber.Map{"items": items, "sourceVersion": window.SourceVersion}
	if len(window.FilteredAnchors) > 0 {
		data["filteredAnchors"] = window.FilteredAnchors
	}
	if c.Params("messageId") == "" {
		data["nextCursor"] = window.NextCursor
	}
	return logResponse(c, data, nil)
}

func logSourceRangeCheckGet(c *fiber.Ctx) error {
	u := getCurUser(c)
	if u == nil {
		return logResponse(c, nil, &service.LogError{Code: "UNAUTHENTICATED", Message: "请先登录"})
	}
	version, err := strconv.ParseInt(c.Query("expectedVersion"), 10, 64)
	if err != nil {
		return logResponse(c, nil, &service.LogError{Code: "INVALID_INPUT", Message: "版本无效"})
	}
	data, err := service.CheckLogSourceRange(c.Params("id"), c.Params("sectionId"), u.ID, version)
	return logResponse(c, data, err)
}
