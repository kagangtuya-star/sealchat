package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gofiber/fiber/v2"

	"sealchat/model"
	"sealchat/pm"
	"sealchat/pm/perm_tree"
	"sealchat/protocol"
	"sealchat/service"
	"sealchat/utils"
)

func ChannelRoles(c *fiber.Ctx) error {
	channelID := c.Query("id")
	if channelID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "缺少频道ID",
		})
	}

	return utils.APIPaginatedList(c, func(page, pageSize int) ([]*model.ChannelRoleModel, int64, error) {
		roles, total, err := model.ChannelRoleList(channelID, page, pageSize)
		return roles, total, err
	})
}

func ChannelMembers(c *fiber.Ctx) error {
	channelID := c.Query("id")
	if channelID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "缺少频道ID",
		})
	}

	return utils.APIPaginatedList(c, func(page, pageSize int) ([]*model.UserRoleMappingModel, int64, error) {
		items, total, err := model.UserRoleMappingListByChannelID(channelID, page, pageSize)
		utils.QueryOneToManyMap(model.GetDB(), items, func(i *model.UserRoleMappingModel) []string {
			return []string{i.UserID}
		}, func(i *model.UserRoleMappingModel, x []*model.UserModel) {
			i.User = x[0]
		}, "")
		return items, total, err
	})
}

func ChannelMemberCandidates(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "未登录",
		})
	}

	channelID := strings.TrimSpace(c.Params("channelId"))
	if channelID == "" {
		channelID = strings.TrimSpace(c.Query("id"))
	}
	if channelID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "缺少频道ID",
		})
	}

	result, err := service.ListChannelMemberCandidates(service.ChannelMemberCandidateQuery{
		ChannelID:        channelID,
		ActorID:          user.ID,
		Page:             parseQueryIntDefault(c, "page", 1),
		PageSize:         parseQueryIntDefault(c, "pageSize", 20),
		Keyword:          strings.TrimSpace(c.Query("keyword")),
		RoleKey:          strings.TrimSpace(c.Query("roleKey", "member")),
		IncludeSpectator: c.QueryBool("includeSpectator"),
		ExcludeExisting:  c.QueryBool("excludeExisting"),
	})
	if err != nil {
		switch {
		case errors.Is(err, service.ErrChannelNotFound):
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"message": "频道不存在"})
		case errors.Is(err, service.ErrChannelPermissionDenied):
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"message": "无权管理频道成员"})
		case errors.Is(err, service.ErrChannelWorldRequired),
			errors.Is(err, service.ErrChannelTargetRoleNotFound),
			errors.Is(err, service.ErrChannelMemberRoleMissing),
			errors.Is(err, service.ErrChannelMemberCandidateRoleInvalid):
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "频道成员候选查询参数无效"})
		default:
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"message": "获取频道成员候选失败"})
		}
	}
	return c.JSON(result)
}

func ChannelAddWorldMembers(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "未登录",
		})
	}

	channelID := strings.TrimSpace(c.Params("channelId"))
	if channelID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "缺少频道ID",
		})
	}

	var body struct {
		IncludeSpectator bool `json:"includeSpectator"`
	}
	if err := c.BodyParser(&body); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "参数错误"})
	}

	result, err := service.AddWorldMembersToChannel(service.ChannelAddWorldMembersParams{
		ChannelID:        channelID,
		ActorID:          user.ID,
		IncludeSpectator: body.IncludeSpectator,
	})
	if err != nil {
		switch {
		case errors.Is(err, service.ErrChannelNotFound):
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"message": "频道不存在"})
		case errors.Is(err, service.ErrChannelPermissionDenied):
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"message": "无权管理频道成员"})
		case errors.Is(err, service.ErrChannelWorldRequired),
			errors.Is(err, service.ErrChannelTargetRoleNotFound),
			errors.Is(err, service.ErrChannelMemberRoleMissing):
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "频道成员角色不存在或配置无效"})
		default:
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"message": "批量添加频道成员失败"})
		}
	}
	if result != nil && result.AddedCount > 0 {
		broadcastChannelTreeInvalidatedByChannelID(user, channelID, "add-world-members")
	}
	return c.JSON(result)
}

func ChannelMemberOptions(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "未登录",
		})
	}

	channelID := strings.TrimSpace(c.Params("channelId"))
	if channelID == "" {
		channelID = strings.TrimSpace(c.Query("id"))
	}
	if channelID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "缺少频道ID",
		})
	}

	channelRef, err := resolveChannelAccess(user.ID, channelID)
	if err != nil {
		switch {
		case errors.Is(err, fiber.ErrForbidden):
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"message": "没有访问该频道的权限"})
		case errors.Is(err, fiber.ErrNotFound):
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"message": "频道不存在"})
		default:
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"message": "校验频道权限失败"})
		}
	}

	options, err := model.ChannelIdentityOptionListForFilters(channelID)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "获取频道身份失败",
			"error":   err.Error(),
		})
	}

	return c.JSON(fiber.Map{
		"items":   options,
		"total":   len(options),
		"channel": channelRef,
	})
}

func ChannelSpeakerOptions(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "未登录",
		})
	}

	channelID := strings.TrimSpace(c.Params("channelId"))
	if channelID == "" {
		channelID = strings.TrimSpace(c.Query("id"))
	}
	if channelID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "缺少频道ID",
		})
	}

	channelRef, err := resolveChannelAccess(user.ID, channelID)
	if err != nil {
		switch {
		case errors.Is(err, fiber.ErrForbidden):
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"message": "没有访问该频道的权限"})
		case errors.Is(err, fiber.ErrNotFound):
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"message": "频道不存在"})
		default:
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"message": "校验频道权限失败"})
		}
	}

	options, err := model.ChannelIdentityOptionListActive(channelID)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "获取频道身份失败",
			"error":   err.Error(),
		})
	}

	return c.JSON(fiber.Map{
		"items":   options,
		"total":   len(options),
		"channel": channelRef,
	})
}

func ChannelSpeakerRoleOptions(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "未登录",
		})
	}

	channelID := strings.TrimSpace(c.Params("channelId"))
	if channelID == "" {
		channelID = strings.TrimSpace(c.Query("id"))
	}
	if channelID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "缺少频道ID",
		})
	}

	channelRef, err := resolveChannelAccess(user.ID, channelID)
	if err != nil {
		switch {
		case errors.Is(err, fiber.ErrForbidden):
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"message": "没有访问该频道的权限"})
		case errors.Is(err, fiber.ErrNotFound):
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"message": "频道不存在"})
		default:
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"message": "校验频道权限失败"})
		}
	}

	options, err := model.ChannelRoleOptionListActive(channelID)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "获取频道角色失败",
			"error":   err.Error(),
		})
	}

	return c.JSON(fiber.Map{
		"items":   options,
		"total":   len(options),
		"channel": channelRef,
	})
}

// ChannelInfoEdit 处理频道信息编辑请求
func ChannelInfoEdit(c *fiber.Ctx) error {
	// 获取频道ID
	channelId := c.Query("id")
	if channelId == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "频道ID不能为空",
		})
	}

	// TODO: 这里借一下 PermFuncChannelRoleLink 权限，以处理老频道
	if !CanWithChannelRole(c, channelId, pm.PermFuncChannelManageInfo, pm.PermFuncChannelRoleLink) {
		return nil
	}

	user := getCurUser(c)

	// 解析请求体
	var updates model.ChannelModel
	if err := c.BodyParser(&updates); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "请求参数解析失败",
		})
	}

	// 校验频道名称非空
	if strings.TrimSpace(updates.Name) == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "频道名称不能为空",
		})
	}

	// 调用编辑方法
	if err := model.ChannelInfoEdit(channelId, &updates); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "频道信息更新失败",
		})
	}
	if channel, err := model.ChannelGet(channelId); err == nil {
		broadcastChannelTreeInvalidated(user, channel, "info-edit")
	}

	return c.JSON(fiber.Map{
		"message": "频道信息更新成功",
	})
}

// ChannelMove moves a channel between the world root and a top-level channel.
func ChannelMove(c *fiber.Ctx) error {
	channelID := strings.TrimSpace(c.Params("channelId"))
	if channelID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "缺少频道ID"})
	}

	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "未登录"})
	}

	var body struct {
		ParentID string `json:"parentId"`
	}
	if err := c.BodyParser(&body); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "参数错误"})
	}

	if err := service.ChannelMove(channelID, body.ParentID, user.ID); err != nil {
		switch {
		case errors.Is(err, service.ErrChannelMoveNotFound),
			errors.Is(err, service.ErrChannelMoveParentNotFound):
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"message": "频道不存在"})
		case errors.Is(err, service.ErrChannelMoveHasChildren):
			return c.Status(fiber.StatusConflict).JSON(fiber.Map{"message": "含有子频道的频道不能移动为子频道"})
		case errors.Is(err, service.ErrChannelMoveForbidden):
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"message": "仅世界管理员可移动频道"})
		case errors.Is(err, service.ErrChannelMoveCrossWorld),
			errors.Is(err, service.ErrChannelMoveParentNotTopLevel),
			errors.Is(err, service.ErrChannelMoveSelfParent):
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "频道层级关系无效"})
		default:
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"message": "移动频道失败"})
		}
	}

	if channel, err := model.ChannelGet(channelID); err == nil {
		broadcastChannelTreeInvalidated(user, channel, "move")
	}
	return c.JSON(fiber.Map{"message": "频道移动成功"})
}

// ChannelBackgroundEdit 处理频道背景编辑请求
func ChannelBackgroundEdit(c *fiber.Ctx) error {
	channelId := c.Query("id")
	if channelId == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "频道ID不能为空",
		})
	}

	// TODO: 这里借一下 PermFuncChannelRoleLink 权限，以处理老频道
	if !CanWithChannelRole(c, channelId, pm.PermFuncChannelManageInfo, pm.PermFuncChannelRoleLink) {
		return nil
	}

	user := getCurUser(c)

	var updates model.ChannelBackgroundUpdate
	if err := c.BodyParser(&updates); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "请求参数解析失败",
		})
	}

	if err := model.ChannelBackgroundEdit(channelId, &updates); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "频道背景更新失败",
		})
	}
	if channel, err := model.ChannelGet(channelId); err == nil {
		broadcastChannelUpdated(user, channel, false)
	}

	return c.JSON(fiber.Map{
		"message": "频道背景更新成功",
	})
}

func broadcastChannelUpdated(operator *model.UserModel, channel *model.ChannelModel, treeChanged bool) {
	if channel == nil || channel.ID == "" {
		return
	}
	if userId2ConnInfoGlobal == nil {
		return
	}
	event := &protocol.Event{
		Type:    protocol.EventChannelUpdated,
		Channel: channel.ToProtocolType(),
	}
	if treeChanged {
		event.Argv = &protocol.Argv{
			Options: map[string]interface{}{
				"treeChanged": true,
				"worldId":     channel.WorldID,
			},
		}
	}
	if operator != nil {
		event.User = operator.ToProtocolType()
	}
	if treeChanged && strings.TrimSpace(channel.WorldID) != "" {
		broadcastChannelTreeInvalidated(operator, channel, "")
		return
	}
	ctx := &ChatContext{
		User:            operator,
		UserId2ConnInfo: userId2ConnInfoGlobal,
	}
	ctx.BroadcastEventInChannel(channel.ID, event)
	if operator != nil {
		ctx.BroadcastEventInChannelForBot(channel.ID, event)
	}
}

func buildOnlineWorldMemberRecipients(worldID string, userConnMap *utils.SyncMap[string, *utils.SyncMap[*WsSyncConn, *ConnInfo]]) ([]string, error) {
	if strings.TrimSpace(worldID) == "" || userConnMap == nil {
		return nil, nil
	}
	var memberUserIDs []string
	if err := model.GetDB().Table("world_members").
		Where("world_id = ?", worldID).
		Pluck("user_id", &memberUserIDs).Error; err != nil {
		return nil, err
	}
	recipients := make([]string, 0, len(memberUserIDs))
	seen := make(map[string]struct{}, len(memberUserIDs))
	for _, userID := range memberUserIDs {
		normalizedUserID := strings.TrimSpace(userID)
		if normalizedUserID == "" {
			continue
		}
		if _, exists := seen[normalizedUserID]; exists {
			continue
		}
		connInfoMap, ok := userConnMap.Load(normalizedUserID)
		if !ok || connInfoMap == nil {
			continue
		}
		hasActiveConn := false
		connInfoMap.Range(func(_ *WsSyncConn, info *ConnInfo) bool {
			if info != nil && info.Conn != nil {
				hasActiveConn = true
				return false
			}
			return true
		})
		if !hasActiveConn {
			continue
		}
		seen[normalizedUserID] = struct{}{}
		recipients = append(recipients, normalizedUserID)
	}
	return recipients, nil
}

func buildChannelUpdatedTreeChangeEventForWorld(operator *model.UserModel, worldID, reason string, channel *protocol.Channel) *protocol.Event {
	normalizedWorldID := strings.TrimSpace(worldID)
	if normalizedWorldID == "" {
		return nil
	}
	channelPayload := channel
	if channelPayload == nil {
		channelPayload = &protocol.Channel{}
	}
	if strings.TrimSpace(channelPayload.WorldID) == "" {
		channelPayload.WorldID = normalizedWorldID
	}
	options := map[string]interface{}{
		"treeChanged": true,
		"worldId":     normalizedWorldID,
	}
	if normalizedReason := strings.TrimSpace(reason); normalizedReason != "" {
		options["reason"] = normalizedReason
	}
	event := &protocol.Event{
		Type:    protocol.EventChannelUpdated,
		Channel: channelPayload,
		Argv: &protocol.Argv{
			Options: options,
		},
	}
	if operator != nil {
		event.User = operator.ToProtocolType()
	}
	return event
}

func buildChannelUpdatedTreeChangeEvent(operator *model.UserModel, channel *model.ChannelModel, reason string) *protocol.Event {
	if channel == nil || channel.ID == "" || strings.TrimSpace(channel.WorldID) == "" {
		return nil
	}
	return buildChannelUpdatedTreeChangeEventForWorld(operator, channel.WorldID, reason, channel.ToProtocolType())
}

func broadcastChannelTreeInvalidatedEvent(operator *model.UserModel, worldID string, event *protocol.Event) {
	worldID = strings.TrimSpace(worldID)
	if worldID == "" || event == nil || userId2ConnInfoGlobal == nil {
		return
	}
	invalidateWorldNoticeVisibilityForConnections(worldID)
	recipients, err := buildOnlineWorldMemberRecipients(worldID, userId2ConnInfoGlobal)
	if err != nil || len(recipients) == 0 {
		return
	}
	ctx := &ChatContext{
		User:            operator,
		UserId2ConnInfo: userId2ConnInfoGlobal,
	}
	payload := struct {
		protocol.Event
		Op protocol.Opcode `json:"op"`
	}{
		Event: *event,
		Op:    protocol.OpEvent,
	}
	for _, userID := range recipients {
		ctx.BroadcastToUserJSON(userID, payload)
	}
}

func broadcastChannelTreeInvalidated(operator *model.UserModel, channel *model.ChannelModel, reason string) {
	if channel == nil || channel.ID == "" || strings.TrimSpace(channel.WorldID) == "" {
		return
	}
	event := buildChannelUpdatedTreeChangeEvent(operator, channel, reason)
	broadcastChannelTreeInvalidatedEvent(operator, channel.WorldID, event)
}

func broadcastChannelTreeInvalidatedByWorldID(operator *model.UserModel, worldID, reason string) {
	event := buildChannelUpdatedTreeChangeEventForWorld(operator, worldID, reason, nil)
	broadcastChannelTreeInvalidatedEvent(operator, worldID, event)
}

func broadcastChannelTreeInvalidatedByChannelID(operator *model.UserModel, channelID, reason string) {
	channelID = strings.TrimSpace(channelID)
	if channelID == "" {
		return
	}
	channel, err := model.ChannelGet(channelID)
	if err != nil || channel == nil || channel.ID == "" {
		return
	}
	broadcastChannelTreeInvalidated(operator, channel, reason)
}

// ChannelInfoGet 处理获取频道信息请求
func ChannelInfoGet(c *fiber.Ctx) error {
	// 获取频道ID
	channelId := c.Query("id")
	if channelId == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "频道ID不能为空",
		})
	}

	// 获取频道信息
	channel, err := model.ChannelGet(channelId)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "获取频道信息失败",
		})
	}

	// 检查频道是否存在
	if channel.ID == "" {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"error": "频道不存在",
		})
	}
	if service.IsChannelDeletedForAccess(channel) {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"error": "频道已被解散",
		})
	}
	if channel.DiscussionParentID != "" {
		// 讨论区名称可能来自受限消息，只对可访问者返回；返回的配置已是父频道 + 覆盖的有效值。
		user := getCurUser(c)
		if user == nil || !service.ChannelDiscussionCanRead(user.ID, channel.ID) {
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
				"error": "无权访问该讨论区",
			})
		}
	}

	return c.JSON(fiber.Map{
		"item": channel,
	})
}

type channelCopyRequest struct {
	Name     string                     `json:"name"`
	WorldID  string                     `json:"worldId"`
	ParentID string                     `json:"parentId"`
	Options  service.ChannelCopyOptions `json:"options"`
}

func ChannelCopy(c *fiber.Ctx) error {
	channelID := strings.TrimSpace(c.Params("channelId"))
	if channelID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "频道ID不能为空",
		})
	}

	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"error": "未登录",
		})
	}

	if !pm.CanWithChannelRole(user.ID, channelID, pm.PermFuncChannelManageInfo, pm.PermFuncChannelManageRoleRoot) &&
		!pm.CanWithSystemRole(user.ID, pm.PermModAdmin) {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
			"error": "没有复制频道的权限",
		})
	}

	var req channelCopyRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "请求参数解析失败",
		})
	}

	if req.WorldID != "" && !service.IsWorldAdmin(req.WorldID, user.ID) &&
		!pm.CanWithSystemRole(user.ID, pm.PermModAdmin) {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
			"error": "没有目标世界的管理权限",
		})
	}

	result, err := service.ChannelClone(channelID, user, service.ChannelCopyParams{
		Name:     req.Name,
		WorldID:  req.WorldID,
		ParentID: req.ParentID,
		Options:  req.Options,
	})
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": err.Error(),
		})
	}
	if result != nil && strings.TrimSpace(result.ChannelID) != "" {
		broadcastChannelTreeInvalidatedByChannelID(user, result.ChannelID, "clone")
	}

	return c.JSON(fiber.Map{
		"channelId":   result.ChannelID,
		"summary":     result.Summary,
		"identityMap": result.IdentityMap,
	})
}

func ChannelDissolve(c *fiber.Ctx) error {
	channelID := strings.TrimSpace(c.Params("channelId"))
	if channelID == "" {
		channelID = strings.TrimSpace(c.Query("channelId"))
	}
	if channelID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "频道ID不能为空",
		})
	}

	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"error": "未登录",
		})
	}

	if !pm.CanWithChannelRole(user.ID, channelID, pm.PermFuncChannelManageInfo, pm.PermFuncChannelManageRoleRoot) {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
			"error": "只有群主或管理员可以解散频道",
		})
	}

	channelRef, _ := model.ChannelGet(channelID)
	if err := service.ChannelDissolve(channelID, user.ID); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{
			"error": err.Error(),
		})
	}
	if channelRef != nil && channelRef.ID != "" {
		broadcastChannelTreeInvalidated(user, channelRef, "dissolve")
	}

	return c.JSON(fiber.Map{
		"message": "频道已解散",
	})
}

// ChannelPermTree 处理获取频道信息请求
func ChannelPermTree(c *fiber.Ctx) error {
	return c.JSON(fiber.Map{
		"items": perm_tree.PermTreeChannel,
	})
}

// ChannelRolePermGet 获取角色详细权限
func ChannelRolePermGet(c *fiber.Ctx) error {
	// 获取角色ID
	roleId := c.Query("roleId")
	if roleId == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "角色ID不能为空",
		})
	}

	// 获取角色权限
	perms := pm.ChannelRolePermsGet(roleId)

	return c.JSON(fiber.Map{
		"data": perms,
	})
}

// ChannelRolePermBatchGet 批量获取角色权限
func ChannelRolePermBatchGet(c *fiber.Ctx) error {
	var req struct {
		RoleIds []string `json:"roleIds"`
	}
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "无效的请求体",
		})
	}
	if len(req.RoleIds) == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "roleIds不能为空",
		})
	}
	if len(req.RoleIds) > 500 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "roleIds数量过多",
		})
	}

	rolePerms := make(map[string][]string, len(req.RoleIds))
	seen := make(map[string]struct{}, len(req.RoleIds))
	for _, roleId := range req.RoleIds {
		roleId = strings.TrimSpace(roleId)
		if roleId == "" {
			continue
		}
		if _, ok := seen[roleId]; ok {
			continue
		}
		seen[roleId] = struct{}{}
		perms := pm.ChannelRolePermsGet(roleId)
		if perms == nil {
			perms = []string{}
		}
		rolePerms[roleId] = perms
	}

	return c.JSON(fiber.Map{
		"data": rolePerms,
	})
}

// RolePermApply 更新角色权限
func RolePermApply(c *fiber.Ctx) error {
	// 获取请求体
	var req struct {
		RoleId      string   `json:"roleId"`
		Permissions []string `json:"permissions"`
	}

	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "无效的请求体",
		})
	}

	chId := model.ExtractChIdFromRoleId(req.RoleId)
	if chId != "" {
		isSystemAdmin := pm.CanWithSystemRole(getCurUser(c).ID, pm.PermModAdmin)
		if !isSystemAdmin {
			if !CanWithChannelRole(c, chId, pm.PermFuncChannelManageRole, pm.PermFuncChannelManageRoleRoot) {
				return nil
			}

			// 如果没有root权限，不能操作群主的角色
			if !pm.CanWithChannelRole(getCurUser(c).ID, chId, pm.PermFuncChannelManageRoleRoot) {
				if strings.HasSuffix(req.RoleId, "-owner") {
					return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"message": "无权限访问"})
				}
			}
		}
	} else {
		if !CanWithSystemRole(c, pm.PermModAdmin) {
			return nil
		}
	}

	// 验证参数
	if req.RoleId == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "角色ID不能为空",
		})
	}

	// 更新角色权限
	oldPerms := pm.ChannelRolePermsGet(req.RoleId)
	pm.RolePermApply(req.RoleId, req.Permissions)
	if chId != "" && channelRoleVisibilityPermissionsChanged(oldPerms, req.Permissions) {
		broadcastChannelTreeInvalidatedByChannelID(getCurUser(c), chId, "role-perm-visibility")
	}

	return c.JSON(fiber.Map{
		"message": "更新成功",
	})
}

// ArchivedChannelList 获取归档频道列表
func ArchivedChannelList(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"error": "未登录",
		})
	}

	worldID := strings.TrimSpace(c.Params("worldId"))
	if worldID == "" {
		worldID = strings.TrimSpace(c.Query("worldId"))
	}
	if worldID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "世界ID不能为空",
		})
	}

	keyword := strings.TrimSpace(c.Query("keyword"))
	page := c.QueryInt("page", 1)
	pageSize := c.QueryInt("pageSize", 20)

	result, err := service.ArchivedChannelList(worldID, user.ID, keyword, page, pageSize)
	if err != nil {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
			"error": err.Error(),
		})
	}

	return c.JSON(result)
}

// ChannelArchive 归档频道
func ChannelArchive(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"error": "未登录",
		})
	}

	var req struct {
		ChannelIDs      []string `json:"channelIds"`
		IncludeChildren bool     `json:"includeChildren"`
	}

	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "请求参数解析失败",
		})
	}

	if len(req.ChannelIDs) == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "频道ID列表不能为空",
		})
	}
	worldIDs, err := loadChannelWorldIDs(req.ChannelIDs)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "加载频道世界信息失败",
		})
	}

	if err := service.ChannelArchive(req.ChannelIDs, user.ID, req.IncludeChildren); err != nil {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
			"error": err.Error(),
		})
	}
	for _, worldID := range worldIDs {
		broadcastChannelTreeInvalidatedByWorldID(user, worldID, "archive")
	}

	return c.JSON(fiber.Map{
		"message": "频道已归档",
	})
}

// ChannelUnarchive 恢复归档频道
func ChannelUnarchive(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"error": "未登录",
		})
	}

	var req struct {
		ChannelIDs      []string `json:"channelIds"`
		IncludeChildren bool     `json:"includeChildren"`
	}

	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "请求参数解析失败",
		})
	}

	if len(req.ChannelIDs) == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "频道ID列表不能为空",
		})
	}
	worldIDs, err := loadChannelWorldIDs(req.ChannelIDs)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "加载频道世界信息失败",
		})
	}

	if err := service.ChannelUnarchive(req.ChannelIDs, user.ID, req.IncludeChildren); err != nil {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
			"error": err.Error(),
		})
	}
	for _, worldID := range worldIDs {
		broadcastChannelTreeInvalidatedByWorldID(user, worldID, "unarchive")
	}

	return c.JSON(fiber.Map{
		"message": "频道已恢复",
	})
}

// ChannelPermanentDelete 永久删除归档频道
func ChannelPermanentDelete(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"error": "未登录",
		})
	}

	var req struct {
		ChannelIDs   []string `json:"channelIds"`
		ConfirmToken string   `json:"confirmToken"`
	}

	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "请求参数解析失败",
		})
	}

	if len(req.ChannelIDs) == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "频道ID列表不能为空",
		})
	}

	// 验证confirmToken（简单校验：必须等于 "CONFIRM_DELETE"）
	if req.ConfirmToken != "CONFIRM_DELETE" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "请确认删除操作",
		})
	}
	worldIDs, err := loadChannelWorldIDs(req.ChannelIDs)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error": "加载频道世界信息失败",
		})
	}

	if err := service.ChannelPermanentDelete(req.ChannelIDs, user.ID); err != nil {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
			"error": err.Error(),
		})
	}
	for _, worldID := range worldIDs {
		broadcastChannelTreeInvalidatedByWorldID(user, worldID, "permanent-delete")
	}

	return c.JSON(fiber.Map{
		"message": "频道已永久删除",
	})
}
