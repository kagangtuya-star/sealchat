package api

import (
	"errors"
	"log"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/samber/lo"

	"sealchat/model"
	"sealchat/service"
	"sealchat/utils"
)

func channelDiscussionErrorResponse(c *fiber.Ctx, err error) error {
	status := fiber.StatusInternalServerError
	code := "internal_error"
	message := "讨论区操作失败"
	switch {
	case errors.Is(err, service.ErrChannelDiscussionNotFound):
		status, code, message = fiber.StatusNotFound, "not_found", err.Error()
		// 普通 404 也可能是父频道失效。只有已删除的内部频道可作为清理草稿的依据。
		if id := strings.TrimSpace(c.Params("id")); id != "" {
			if ch, lookupErr := model.ChannelGet(id); lookupErr == nil && isDeletedDiscussionChannel(ch) {
				return c.Status(status).JSON(fiber.Map{"error": message, "code": code, "deletedId": ch.ID})
			}
		}
	case errors.Is(err, service.ErrChannelDiscussionForbidden):
		status, code, message = fiber.StatusForbidden, "forbidden", err.Error()
	case errors.Is(err, service.ErrChannelDiscussionManageDenied):
		status, code, message = fiber.StatusForbidden, "manage_denied", err.Error()
	case errors.Is(err, service.ErrChannelDiscussionDeleteDenied):
		status, code, message = fiber.StatusForbidden, "delete_denied", err.Error()
	case errors.Is(err, service.ErrChannelDiscussionConflict):
		status, code, message = fiber.StatusConflict, "conflict", err.Error()
	case errors.Is(err, service.ErrChannelDiscussionInvalidSource),
		errors.Is(err, service.ErrChannelDiscussionNested):
		status, code, message = fiber.StatusUnprocessableEntity, "invalid_source", err.Error()
	case errors.Is(err, service.ErrChannelDiscussionParentClosed),
		errors.Is(err, service.ErrChannelDiscussionArchived),
		errors.Is(err, service.ErrChannelDiscussionLocked):
		status, code, message = fiber.StatusConflict, "closed", err.Error()
	case errors.Is(err, service.ErrChannelDiscussionInvalidInput):
		status, code, message = fiber.StatusBadRequest, "invalid_input", err.Error()
	default:
		// 配置校验类错误（骰子表达式、机器人绑定）直接向用户说明原因。
		if err != nil && isChannelDiscussionValidationError(err) {
			status, code, message = fiber.StatusBadRequest, "invalid_input", err.Error()
		}
	}
	return c.Status(status).JSON(fiber.Map{"error": message, "code": code})
}

func isChannelDiscussionValidationError(err error) bool {
	msg := err.Error()
	for _, hint := range []string{"骰", "机器人", "表达式"} {
		if strings.Contains(msg, hint) {
			return true
		}
	}
	return false
}

func channelDiscussionCurUser(c *fiber.Ctx) (*model.UserModel, error) {
	user := getCurUser(c)
	if user == nil {
		return nil, c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "未登录"})
	}
	return user, nil
}

// ChannelDiscussionCreate POST /channel-discussions {sourceMessageId, title}
// 同一来源消息的重复/并发请求返回已有讨论区（created=false）。
func ChannelDiscussionCreate(c *fiber.Ctx) error {
	user, resp := channelDiscussionCurUser(c)
	if user == nil {
		return resp
	}
	var body struct {
		SourceMessageID string `json:"sourceMessageId"`
		Title           string `json:"title"`
	}
	if err := c.BodyParser(&body); err != nil || strings.TrimSpace(body.SourceMessageID) == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "缺少来源消息"})
	}
	result, err := service.ChannelDiscussionCreate(user.ID, body.SourceMessageID, body.Title)
	if err != nil {
		return channelDiscussionErrorResponse(c, err)
	}
	if result.Created {
		broadcastChannelDiscussionUpdated(result.Discussion.ID, "created")
	}
	return c.JSON(fiber.Map{"item": result.Discussion, "created": result.Created})
}

// ChannelDiscussionGet GET /channel-discussions/:id
func ChannelDiscussionGet(c *fiber.Ctx) error {
	user, resp := channelDiscussionCurUser(c)
	if user == nil {
		return resp
	}
	view, err := service.ChannelDiscussionDetail(user.ID, strings.TrimSpace(c.Params("id")))
	if err != nil {
		return channelDiscussionErrorResponse(c, err)
	}
	return c.JSON(fiber.Map{"item": view})
}

// ChannelDiscussionList GET /channel-discussions?channelId=&messageIds=a,b | &archived=1 | ?followed=1&worldId=
func ChannelDiscussionList(c *fiber.Ctx) error {
	user, resp := channelDiscussionCurUser(c)
	if user == nil {
		return resp
	}
	channelID := strings.TrimSpace(c.Query("channelId"))
	var (
		items []*service.ChannelDiscussionView
		list  *service.ChannelDiscussionListResult
		err   error
	)
	switch {
	case c.Query("followed") == "1":
		list, err = service.ChannelDiscussionListFollowed(user.ID, c.Query("worldId"))
	case channelID == "":
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "缺少频道ID"})
	case strings.TrimSpace(c.Query("messageIds")) != "":
		ids := lo.Map(strings.Split(c.Query("messageIds"), ","), func(id string, _ int) string { return strings.TrimSpace(id) })
		items, err = service.ChannelDiscussionSummariesForMessages(user.ID, channelID, ids)
	default:
		list, err = service.ChannelDiscussionListByChannel(user.ID, channelID, c.Query("archived") == "1")
	}
	if err != nil {
		return channelDiscussionErrorResponse(c, err)
	}
	truncated := false
	if list != nil {
		items, truncated = list.Items, list.Truncated
	}
	if items == nil {
		items = []*service.ChannelDiscussionView{}
	}
	return c.JSON(fiber.Map{"items": items, "truncated": truncated})
}

// ChannelDiscussionUpdate PATCH /channel-discussions/:id {title?, archived?, locked?, autoArchiveMinutes?}
func ChannelDiscussionUpdate(c *fiber.Ctx) error {
	user, resp := channelDiscussionCurUser(c)
	if user == nil {
		return resp
	}
	var patch service.ChannelDiscussionPatch
	if err := c.BodyParser(&patch); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "请求参数无效"})
	}
	view, err := service.ChannelDiscussionUpdate(user.ID, strings.TrimSpace(c.Params("id")), patch)
	if err != nil {
		return channelDiscussionErrorResponse(c, err)
	}
	broadcastChannelDiscussionUpdated(view.ID, "state")
	return c.JSON(fiber.Map{"item": view})
}

// ChannelDiscussionDelete DELETE /channel-discussions/:id
func ChannelDiscussionDelete(c *fiber.Ctx) error {
	user, resp := channelDiscussionCurUser(c)
	if user == nil {
		return resp
	}
	deleted, err := service.ChannelDiscussionDelete(user.ID, strings.TrimSpace(c.Params("id")))
	if err != nil {
		return channelDiscussionErrorResponse(c, err)
	}
	broadcastChannelDiscussionDeleted(deleted)
	return c.SendStatus(fiber.StatusNoContent)
}

// ChannelDiscussionFollow PUT /channel-discussions/:id/follow {following}
func ChannelDiscussionFollow(c *fiber.Ctx) error {
	user, resp := channelDiscussionCurUser(c)
	if user == nil {
		return resp
	}
	var body struct {
		Following bool `json:"following"`
	}
	if err := c.BodyParser(&body); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "请求参数无效"})
	}
	id := strings.TrimSpace(c.Params("id"))
	if err := service.ChannelDiscussionSetFollow(user.ID, id, body.Following); err != nil {
		return channelDiscussionErrorResponse(c, err)
	}
	return c.JSON(fiber.Map{"item": service.ChannelDiscussionSummary(user.ID, id)})
}

// ChannelDiscussionMarkRead 由实际显示该讨论区消息的客户端确认已读。
func ChannelDiscussionMarkRead(c *fiber.Ctx) error {
	user, resp := channelDiscussionCurUser(c)
	if user == nil {
		return resp
	}
	id := c.Params("id")
	if !service.ChannelDiscussionCanRead(user.ID, id) {
		return channelDiscussionErrorResponse(c, service.ErrChannelDiscussionForbidden)
	}
	if err := model.ChannelReadSet(id, user.ID); err != nil {
		return channelDiscussionErrorResponse(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// ChannelDiscussionConfigUpdate PUT /channel-discussions/:id/config
func ChannelDiscussionConfigUpdate(c *fiber.Ctx) error {
	user, resp := channelDiscussionCurUser(c)
	if user == nil {
		return resp
	}
	var patch service.ChannelDiscussionConfigPatch
	if err := c.BodyParser(&patch); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "请求参数无效"})
	}
	view, err := service.ChannelDiscussionUpdateConfig(user.ID, strings.TrimSpace(c.Params("id")), patch)
	if err != nil {
		return channelDiscussionErrorResponse(c, err)
	}
	broadcastChannelDiscussionUpdated(view.ID, "config")
	return c.JSON(fiber.Map{"item": view})
}

// broadcastChannelDiscussionDeleted 在删除提交后通知所有可能缓存了该讨论区的在线用户，不限其当前所在频道。
// 沿用 channel-discussion-updated 事件：旧客户端会重新拉取详情并得到 404。载荷只含 ID，不含标题或内容。
func broadcastChannelDiscussionDeleted(deleted *service.ChannelDiscussionDeleted) {
	if userId2ConnInfoGlobal == nil || deleted == nil {
		return
	}
	payload := map[string]any{
		"op":              0,
		"type":            "channel-discussion-updated",
		"discussionId":    deleted.ID,
		"parentChannelId": deleted.ParentChannelID,
		"sourceMessageId": deleted.SourceMessageID,
		"worldId":         deleted.WorldID,
		"reason":          "deleted",
		"timestamp":       time.Now().UnixMilli(),
	}
	recipients, err := deleted.RecipientIDs(userId2ConnInfoGlobal.Exists)
	if err != nil {
		log.Printf("讨论区已删除，查询通知收件人失败: %v", err)
		return
	}
	for _, userID := range recipients {
		connMap, ok := userId2ConnInfoGlobal.Load(userID)
		if !ok || connMap == nil {
			continue
		}
		connMap.Range(func(conn *WsSyncConn, info *ConnInfo) bool {
			if info != nil && !info.IsGuest && !info.IsObserver {
				writeConnJSONAndPrune(connMap, conn, payload)
			}
			return true
		})
	}
}

// BroadcastChannelDiscussionState 供后台任务在提交状态变化后同步在线客户端。
func BroadcastChannelDiscussionState(discussionID string) {
	broadcastChannelDiscussionUpdated(discussionID, "state")
}

// broadcastChannelDiscussionUpdated 通知父频道与讨论区中的在线连接（以及关注者）讨论区摘要已变化。
// 摘要只包含对所有可访问者一致的公开统计；收件人逐个按讨论区访问规则过滤。
func broadcastChannelDiscussionUpdated(discussionID, reason string) {
	if userId2ConnInfoGlobal == nil || strings.TrimSpace(discussionID) == "" {
		return
	}
	discussion, err := model.ChannelDiscussionGet(discussionID)
	if err != nil || discussion.ID == "" {
		return
	}
	summary := service.ChannelDiscussionSummary(discussion.CreatorID, discussion.ID)
	payload := map[string]any{
		"op":              0,
		"type":            "channel-discussion-updated",
		"discussionId":    discussion.ID,
		"parentChannelId": discussion.ParentChannelID,
		"sourceMessageId": discussion.SourceMessageID,
		"worldId":         discussion.WorldID,
		"reason":          reason,
		"timestamp":       time.Now().UnixMilli(),
	}
	if summary != nil {
		payload["summary"] = map[string]any{
			"title":           summary.Title,
			"titleCustom":     summary.TitleCustom,
			"replyCount":      summary.ReplyCount,
			"lastMessageAt":   summary.LastMessageAt,
			"lastSpeakerName": summary.LastSpeakerName,
			"isArchived":      summary.IsArchived,
			"archiveReason":   summary.ArchiveReason,
			"isLocked":        summary.IsLocked,
			"audienceMode":    summary.AudienceMode,
		}
	}
	followers := map[string]bool{}
	var followerIDs []string
	model.GetDB().Model(&model.ChannelDiscussionFollowModel{}).Where("discussion_id = ?", discussion.ID).Pluck("user_id", &followerIDs)
	for _, id := range followerIDs {
		followers[id] = true
	}
	// 来源收紧受众时，仅向已知看过该讨论区的用户发送无内容的失权信号。
	// 同一用户的主面板和讨论区 iframe 可能使用不同的连接。
	if reason == "source" {
		var readers []string
		model.GetDB().Model(&model.ChannelLatestReadModel{}).Where("channel_id = ?", discussion.ID).Pluck("user_id", &readers)
		for _, id := range readers {
			followers[id] = true
		}
	}
	allowed := service.ChannelDiscussionAudienceFilter(discussion.ID)
	userId2ConnInfoGlobal.Range(func(userID string, connMap *utils.SyncMap[*WsSyncConn, *ConnInfo]) bool {
		if connMap == nil {
			return true
		}
		known := followers[userID]
		if reason == "source" && !known {
			connMap.Range(func(_ *WsSyncConn, info *ConnInfo) bool {
				known = info != nil && !info.IsGuest && !info.IsObserver && info.ChannelId == discussion.ID
				return !known
			})
		}
		checked, ok := false, false
		connMap.Range(func(conn *WsSyncConn, info *ConnInfo) bool {
			if info == nil || info.IsGuest || info.IsObserver {
				return true
			}
			if !known && info.ChannelId != discussion.ParentChannelID && info.ChannelId != discussion.ID {
				return true
			}
			if !checked {
				checked, ok = true, allowed(userID)
			}
			if ok {
				writeConnJSONAndPrune(connMap, conn, payload)
			} else if reason == "source" && known {
				writeConnJSONAndPrune(connMap, conn, fiber.Map{
					"op": 0, "type": "channel-discussion-updated", "discussionId": discussion.ID,
					"reason": "access_lost", "timestamp": payload["timestamp"],
				})
			}
			return true
		})
		return true
	})
}

// 普通频道保持既有投递行为；讨论区每次广播都重新鉴权，不信任此前的进入记录。
func channelDiscussionRecipientFilter(channelID string) func(string) bool {
	if service.ChannelDiscussionParentID(channelID) == "" {
		return func(string) bool { return true }
	}
	return service.ChannelDiscussionAudienceFilter(channelID)
}

// afterChannelDiscussionMessageCreated 在讨论区消息持久化并广播后执行：自动关注发言者、
// 刷新来源消息下的活动摘要、按关注关系向不在讨论区内的用户发送提醒。
// 悄悄话只提醒其收件人，且提醒内容不会出现在摘要中。
func afterChannelDiscussionMessageCreated(ctx *ChatContext, channelName string, msg *model.MessageModel, whisperRecipients []string, mentionTargets map[string]struct{}, speakerName, preview string) {
	if ctx == nil || ctx.User == nil || msg == nil {
		return
	}
	discussionID := msg.ChannelID
	if !ctx.User.IsBot {
		service.ChannelDiscussionAutoFollow(ctx.User.ID, discussionID)
	}
	broadcastChannelDiscussionUpdated(discussionID, "message")

	discussion, err := model.ChannelDiscussionGet(discussionID)
	if err != nil || discussion.ID == "" {
		return
	}
	targets := service.ChannelDiscussionFollowerIDs(discussionID)
	for id := range mentionTargets {
		if id != "all" && service.ChannelDiscussionCanRead(id, discussionID) {
			targets = append(targets, id)
		}
	}
	if msg.IsWhisper {
		targets = lo.Intersect(targets, whisperRecipients)
	}
	title := discussion.CustomTitle
	if summary := service.ChannelDiscussionSummary(discussion.CreatorID, discussionID); summary != nil {
		title = summary.Title
	}
	for _, uid := range lo.Uniq(targets) {
		if uid == "" || uid == ctx.User.ID {
			continue
		}
		_, mentioned := mentionTargets[uid]
		ctx.BroadcastToUserJSON(uid, map[string]any{
			"op":              0,
			"type":            "channel-discussion-notice",
			"discussionId":    discussionID,
			"parentChannelId": discussion.ParentChannelID,
			"sourceMessageId": discussion.SourceMessageID,
			"worldId":         discussion.WorldID,
			"title":           title,
			"channelName":     channelName,
			"messageId":       msg.ID,
			"senderUserId":    ctx.User.ID,
			"speakerName":     speakerName,
			"preview":         preview,
			"mentioned":       mentioned,
			"createdAt":       msg.CreatedAt.UnixMilli(),
		})
	}
}

// notifyChannelDiscussionMessagesChanged 在消息被编辑、撤回或删除后调用：
// 讨论区内的消息变化刷新回复数与最近活动；父频道中的来源消息变化刷新讨论区引用并收紧受众。
func notifyChannelDiscussionMessagesChanged(channelID string, messageIDs ...string) {
	if service.ChannelDiscussionParentID(channelID) != "" {
		broadcastChannelDiscussionUpdated(channelID, "message")
		return
	}
	notifyChannelDiscussionSourceChanged(messageIDs...)
}

// notifyChannelDiscussionSourceChanged 在来源消息被编辑、撤回、删除或调整悄悄话受众后刷新讨论区引用。
func notifyChannelDiscussionSourceChanged(messageIDs ...string) {
	for _, id := range lo.Uniq(messageIDs) {
		if discussion := service.ChannelDiscussionBySourceMessage(id); discussion != nil {
			service.ChannelDiscussionSyncSourceAudience(id)
			broadcastChannelDiscussionUpdated(discussion.ID, "source")
		}
	}
}
