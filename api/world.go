package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/samber/lo"

	"sealchat/model"
	"sealchat/pm"
	"sealchat/protocol"
	"sealchat/service"
)

func parseQueryIntDefault(c *fiber.Ctx, key string, def int) int {
	value := strings.TrimSpace(c.Query(key, ""))
	if value == "" {
		return def
	}
	num, err := strconv.Atoi(value)
	if err != nil {
		return def
	}
	if num <= 0 {
		return def
	}
	return num
}

func WorldList(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "未登录"})
	}
	db := model.GetDB()
	joinedOnly := c.QueryBool("joined")
	archivedOnly := c.QueryBool("archived")
	includeArchived := c.QueryBool("includeArchived")
	keyword := strings.TrimSpace(c.Query("keyword"))
	visibility := strings.TrimSpace(c.Query("visibility"))
	page := parseQueryIntDefault(c, "page", 1)
	pageSize := parseQueryIntDefault(c, "pageSize", 20)
	if pageSize > 50 {
		pageSize = 50
	}
	offset := (page - 1) * pageSize

	q := service.UserWorldListQuery(user.ID, service.UserWorldListOptions{JoinedOnly: joinedOnly, ArchivedOnly: archivedOnly, IncludeArchived: includeArchived, Keyword: keyword, Visibility: visibility})

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"message": "获取世界列表失败"})
	}

	var worlds []*model.WorldModel
	if err := service.OrderUserWorldListQuery(q, user.ID).
		Select("worlds.*").
		Offset(offset).Limit(pageSize).
		Find(&worlds).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"message": "获取世界列表失败"})
	}
	favoriteIDs, _ := service.ListWorldFavorites(user.ID)
	archiveIDs, _ := service.ListWorldArchives(user.ID)
	if len(worlds) == 0 {
		return c.JSON(fiber.Map{
			"items":            []any{},
			"total":            total,
			"page":             page,
			"pageSize":         pageSize,
			"favoriteWorldIds": favoriteIDs,
			"archivedWorldIds": archiveIDs,
		})
	}

	worldIDs := lo.Map(worlds, func(w *model.WorldModel, _ int) string { return w.ID })
	membership := map[string]string{}
	var memberRows []*model.WorldMemberModel
	if err := db.Where("world_id IN ? AND user_id = ?", worldIDs, user.ID).Find(&memberRows).Error; err == nil {
		for _, row := range memberRows {
			membership[row.WorldID] = row.Role
		}
	}
	countMap := map[string]int64{}
	var countRows []struct {
		WorldID string
		Count   int64
	}
	if err := db.Table("world_members").Select("world_id, COUNT(*) as count").Where("world_id IN ?", worldIDs).Group("world_id").Scan(&countRows).Error; err == nil {
		for _, row := range countRows {
			countMap[row.WorldID] = row.Count
		}
	}

	favoriteSet := map[string]struct{}{}
	for _, id := range favoriteIDs {
		favoriteSet[id] = struct{}{}
	}
	archiveSet := map[string]struct{}{}
	for _, id := range archiveIDs {
		archiveSet[id] = struct{}{}
	}

	items := make([]fiber.Map, 0, len(worlds))
	for _, w := range worlds {
		_, isFavorite := favoriteSet[w.ID]
		_, isArchived := archiveSet[w.ID]
		items = append(items, fiber.Map{
			"world":       w,
			"isMember":    membership[w.ID] != "",
			"memberRole":  membership[w.ID],
			"memberCount": countMap[w.ID],
			"isFavorite":  isFavorite,
			"isArchived":  isArchived,
		})
	}

	return c.JSON(fiber.Map{
		"items":            items,
		"total":            total,
		"page":             page,
		"pageSize":         pageSize,
		"favoriteWorldIds": favoriteIDs,
		"archivedWorldIds": archiveIDs,
	})
}

func WorldArchiveSetHandler(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "未登录"})
	}

	worldID := c.Params("worldId")
	archived := c.Method() != fiber.MethodDelete
	if err := service.WorldArchiveSet(worldID, user.ID, archived); err != nil {
		switch {
		case errors.Is(err, service.ErrWorldNotFound):
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"message": "世界不存在"})
		case errors.Is(err, service.ErrWorldArchiveForbidden):
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"message": "无权归档该世界"})
		default:
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"message": "更新归档状态失败"})
		}
	}

	return c.JSON(fiber.Map{
		"worldId":  worldID,
		"archived": archived,
	})
}

func WorldCreateHandler(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "未登录"})
	}
	var body struct {
		Name                      string   `json:"name"`
		Description               string   `json:"description"`
		Visibility                string   `json:"visibility"`
		Avatar                    string   `json:"avatar"`
		CoverAttachmentID         string   `json:"coverAttachmentId"`
		ChannelDefaultDiceMode    string   `json:"channelDefaultDiceMode"`
		ChannelDefaultBotID       string   `json:"channelDefaultBotId"`
		ChannelDefaultBotIDs      []string `json:"channelDefaultBotIds"`
		ChannelDefaultEventBotIDs []string `json:"channelDefaultEventBotIds"`
	}
	if err := c.BodyParser(&body); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "参数错误"})
	}
	world, channel, err := service.WorldCreate(user.ID, service.WorldCreateParams{
		Name:                      body.Name,
		Description:               body.Description,
		Visibility:                body.Visibility,
		Avatar:                    body.Avatar,
		CoverAttachmentID:         body.CoverAttachmentID,
		ChannelDefaultDiceMode:    body.ChannelDefaultDiceMode,
		ChannelDefaultBotID:       body.ChannelDefaultBotID,
		ChannelDefaultBotIDs:      body.ChannelDefaultBotIDs,
		ChannelDefaultEventBotIDs: body.ChannelDefaultEventBotIDs,
	})
	if err != nil {
		switch {
		case errors.Is(err, service.ErrWorldCreateForbidden):
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"message": err.Error()})
		case errors.Is(err, service.ErrWorldDefaultDiceMode):
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"message": "默认掷骰方式无效"})
		case errors.Is(err, service.ErrWorldDefaultDiceBotEmpty):
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"message": "选择 BOT 掷骰时必须指定默认 BOT"})
		case errors.Is(err, service.ErrWorldDefaultDiceBotInvalid):
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"message": "默认 BOT 不存在或不是机器人"})
		case errors.Is(err, service.ErrWorldStickyNoteAppearance):
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"message": err.Error()})
		default:
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"message": err.Error()})
		}
	}
	return c.JSON(fiber.Map{
		"world":          world,
		"defaultChannel": channel,
	})
}

func WorldDetail(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "未登录"})
	}
	worldID := c.Params("worldId")
	world, err := service.GetWorldByID(worldID)
	if err != nil {
		if errors.Is(err, service.ErrWorldNotFound) {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"message": "世界不存在"})
		}
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"message": "获取世界失败"})
	}
	db := model.GetDB()
	var member model.WorldMemberModel
	if err := db.Where("world_id = ? AND user_id = ?", worldID, user.ID).Limit(1).Find(&member).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"message": "校验成员失败"})
	}
	if world.Visibility == model.WorldVisibilityPrivate && member.ID == "" && !pm.CanWithSystemRole(user.ID, pm.PermModAdmin) {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"message": "私有世界需通过邀请访问"})
	}
	var memberCount int64
	_ = db.Model(&model.WorldMemberModel{}).Where("world_id = ?", worldID).Count(&memberCount).Error
	admins, err := service.ListWorldAdminSummaries(worldID)
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"message": "获取世界管理员失败"})
	}

	// 获取世界拥有者昵称
	var ownerNickname string
	if world.OwnerID != "" {
		var owner model.UserModel
		if err := db.Where("id = ?", world.OwnerID).Select("id, nickname, username").Limit(1).Find(&owner).Error; err == nil && owner.ID != "" {
			ownerNickname = owner.Nickname
			if ownerNickname == "" {
				ownerNickname = owner.Username
			}
		}
	}

	// 判断编辑通知是否已确认
	editNoticeAcked := member.EditNoticeAckedAt != nil
	manageIdentityNoticeAcked := member.ManageIdentityNoticeAckedAt != nil

	return c.JSON(fiber.Map{
		"world":                                 world,
		"isMember":                              member.ID != "",
		"memberRole":                            member.Role,
		"memberCount":                           memberCount,
		"admins":                                admins,
		"allowAdminEditMessages":                world.AllowAdminEditMessages,
		"allowManageOtherUserChannelIdentities": world.AllowManageOtherUserChannelIdentities,
		"allowMemberEditKeywords":               world.AllowMemberEditKeywords,
		"allowMemberAccessLogLayout":            world.AllowMemberAccessLogLayout,
		"exportRespectMessageVisibility":        world.ExportRespectMessageVisibility,
		"allowMemberExportMessages":             world.AllowMemberExportMessages,
		"strictWhisperPrivacy":                  world.StrictWhisperPrivacy,
		"ownerNickname":                         ownerNickname,
		"editNoticeAcked":                       editNoticeAcked,
		"manageIdentityNoticeAcked":             manageIdentityNoticeAcked,
	})
}

func WorldPublicDetail(c *fiber.Ctx) error {
	worldID := c.Params("worldId")
	world, err := service.GetWorldByID(worldID)
	if err != nil {
		if errors.Is(err, service.ErrWorldNotFound) {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"message": "世界不存在"})
		}
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"message": "获取世界失败"})
	}
	if world.Visibility != model.WorldVisibilityPublic {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"message": "世界未开放公开访问"})
	}
	var memberCount int64
	_ = model.GetDB().Model(&model.WorldMemberModel{}).Where("world_id = ?", worldID).Count(&memberCount).Error
	return c.JSON(fiber.Map{
		"world":       world,
		"isMember":    false,
		"memberRole":  "",
		"memberCount": memberCount,
	})
}

func WorldPublicObserverResolveHandler(c *fiber.Ctx) error {
	slug := c.Params("slug")
	world, channelID, err := service.ResolveWorldObserverLink(slug)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrWorldObserverLinkInvalid):
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"message": "旁观链接无效或已关闭"})
		default:
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"message": "解析旁观链接失败"})
		}
	}
	return c.JSON(fiber.Map{
		"worldId":   world.ID,
		"channelId": channelID,
		"world": fiber.Map{
			"id":                world.ID,
			"name":              world.Name,
			"coverAttachmentId": world.CoverAttachmentID,
			"actionRibbonLayout": world.GetActionRibbonLayout(),
		},
	})
}

func WorldObserverLinkGetHandler(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "未登录"})
	}
	worldID := c.Params("worldId")
	slug, enabled, err := service.WorldObserverLinkGet(worldID, user.ID)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrWorldNotFound):
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"message": "世界不存在"})
		case errors.Is(err, service.ErrWorldPermission):
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"message": "无权查看 OB 旁观链接"})
		default:
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"message": "获取 OB 旁观链接失败"})
		}
	}
	return c.JSON(fiber.Map{
		"worldId": worldID,
		"slug":    slug,
		"enabled": enabled,
	})
}

func WorldObserverLinkUpdateHandler(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "未登录"})
	}
	worldID := c.Params("worldId")
	var body struct {
		Slug    string `json:"slug"`
		Enabled bool   `json:"enabled"`
	}
	if err := c.BodyParser(&body); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "参数错误"})
	}
	world, err := service.WorldObserverLinkUpdate(worldID, user.ID, body.Slug, body.Enabled)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrWorldNotFound):
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"message": "世界不存在"})
		case errors.Is(err, service.ErrWorldPermission):
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"message": "无权编辑 OB 旁观链接"})
		case errors.Is(err, service.ErrWorldObserverSlugInvalid):
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "OB 链接仅允许小写字母、数字、-、_，长度 4-32"})
		case errors.Is(err, service.ErrWorldObserverSlugConflict):
			return c.Status(fiber.StatusConflict).JSON(fiber.Map{"message": "OB 链接已被占用"})
		case errors.Is(err, service.ErrWorldObserverLinkInvalid):
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "OB 旁观链接配置无效"})
		default:
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"message": "更新 OB 旁观链接失败"})
		}
	}
	slug := ""
	if world.ObserverSlug != nil {
		slug = strings.TrimSpace(*world.ObserverSlug)
	}
	return c.JSON(fiber.Map{
		"world": world,
		"observerLink": fiber.Map{
			"slug":    slug,
			"enabled": world.ObserverEnabled,
		},
	})
}

func WorldUpdateHandler(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "未登录"})
	}
	worldID := c.Params("worldId")
	var body service.WorldUpdateParams
	if err := c.BodyParser(&body); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "参数错误"})
	}
	world, err := service.WorldUpdate(worldID, user.ID, body)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrWorldNotFound):
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"message": "世界不存在"})
		case errors.Is(err, service.ErrWorldPermission):
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"message": "无权编辑世界"})
		case errors.Is(err, service.ErrWorldDescriptionTooLong):
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"message": err.Error()})
		case errors.Is(err, service.ErrWorldMessageSortBasisInvalid):
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"message": err.Error()})
		case errors.Is(err, service.ErrWorldDefaultDiceMode):
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"message": "默认掷骰方式无效"})
		case errors.Is(err, service.ErrWorldDefaultDiceBotEmpty):
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"message": "选择 BOT 掷骰时必须指定默认 BOT"})
		case errors.Is(err, service.ErrWorldDefaultDiceBotInvalid):
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"message": "默认 BOT 不存在或不是机器人"})
		case errors.Is(err, service.ErrWorldCursorThemeInvalid):
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"message": err.Error()})
		case errors.Is(err, service.ErrWorldCoverInvalid):
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"message": err.Error()})
		default:
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"message": "更新世界失败"})
		}
	}
	if world != nil && world.ID != "" {
		service.ConfirmCursorThemeAttachments(world.GetCursorTheme())
		broadcastWorldUpdated(world)
	}
	return c.JSON(fiber.Map{"world": world})
}

func broadcastWorldUpdated(world *model.WorldModel) {
	if world == nil || strings.TrimSpace(world.ID) == "" {
		return
	}
	event := &protocol.Event{
		Type: protocol.EventWorldUpdated,
		Argv: &protocol.Argv{
			Options: map[string]interface{}{
				"world": world,
			},
		},
	}
	broadcastEventToWorld(world.ID, event)
}

func WorldDeleteHandler(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "未登录"})
	}
	worldID := c.Params("worldId")
	if err := service.WorldDelete(worldID, user.ID); err != nil {
		switch {
		case errors.Is(err, service.ErrWorldSystemDefaultProtect):
			return c.Status(http.StatusForbidden).JSON(fiber.Map{"message": "系统默认世界不可删除"})
		case errors.Is(err, service.ErrWorldPermission):
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"message": "无权删除世界"})
		case errors.Is(err, service.ErrWorldNotFound):
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"message": "世界不存在"})
		default:
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"message": "删除世界失败"})
		}
	}
	return c.JSON(fiber.Map{"message": "世界已删除"})
}

func WorldJoinHandler(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "未登录"})
	}
	worldID := c.Params("worldId")
	world, err := service.GetWorldByID(worldID)
	if err != nil {
		if errors.Is(err, service.ErrWorldNotFound) {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"message": "世界不存在"})
		}
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"message": "获取世界失败"})
	}
	if world.Visibility == model.WorldVisibilityPrivate && !service.IsWorldAdmin(worldID, user.ID) {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"message": "该世界仅通过邀请加入"})
	}
	member, err := service.WorldJoin(worldID, user.ID, model.WorldRoleMember)
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"message": "加入失败"})
	}
	return c.JSON(fiber.Map{"member": member})
}

var (
	worldLeaveForHandler            = service.WorldLeave
	worldRemoveMemberForHandler     = service.WorldRemoveMember
	worldUpdateMemberRoleForHandler = service.WorldUpdateMemberRole
	worldTransferOwnerForHandler    = service.WorldTransferOwner
)

func WorldLeaveHandler(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "未登录"})
	}
	worldID := c.Params("worldId")
	if err := worldLeaveForHandler(worldID, user.ID); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"message": err.Error()})
	}
	invalidateWorldNoticeVisibilityForUser(user.ID, worldID)
	return c.JSON(fiber.Map{"message": "已退出"})
}

func WorldSectionsHandler(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "未登录"})
	}
	worldID := c.Params("worldId")
	sectionsParam := strings.TrimSpace(c.Query("sections"))
	if sectionsParam == "" {
		sectionsParam = "channels,members"
	}
	sections := lo.Filter(strings.Split(sectionsParam, ","), func(s string, _ int) bool {
		return strings.TrimSpace(s) != ""
	})
	if len(sections) == 0 {
		sections = []string{"channels"}
	}
	world, err := service.GetWorldByID(worldID)
	if err != nil {
		if errors.Is(err, service.ErrWorldNotFound) {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"message": "世界不存在"})
		}
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"message": "获取世界失败"})
	}
	if world.Visibility == model.WorldVisibilityPrivate && !service.IsWorldAdmin(worldID, user.ID) {
		var member model.WorldMemberModel
		if err := model.GetDB().Where("world_id = ? AND user_id = ?", worldID, user.ID).Limit(1).Find(&member).Error; err != nil || member.ID == "" {
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"message": "私有世界需加入后访问"})
		}
	}
	resp := fiber.Map{"worldId": worldID}
	for _, section := range sections {
		switch strings.TrimSpace(section) {
		case "channels":
			channels, err := service.ChannelList(user.ID, worldID)
			if err == nil {
				resp["channels"] = channels
			}
		case "members":
			members, err := service.ListWorldMembers(worldID, 100)
			if err == nil {
				resp["members"] = members
			}
		case "invites":
			if service.IsWorldAdmin(worldID, user.ID) {
				var invites []*model.WorldInviteModel
				now := time.Now()
				query := model.GetDB().
					Where("world_id = ? AND status = ?", worldID, "active").
					Where("(expire_at IS NULL OR expire_at > ?)", now).
					Where("(max_use = 0 OR used_count < max_use)")
				if err := query.Order("created_at DESC").Limit(20).Find(&invites).Error; err == nil {
					resp["invites"] = invites
				}
			}
		}
	}
	return c.JSON(resp)
}

func WorldInviteCreateHandler(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "未登录"})
	}
	worldID := c.Params("worldId")
	var body struct {
		TTLMinutes int    `json:"ttlMinutes"`
		MaxUse     int    `json:"maxUse"`
		Memo       string `json:"memo"`
		Role       string `json:"role"`
	}
	if err := c.BodyParser(&body); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "参数错误"})
	}
	invite, err := service.WorldInviteCreate(worldID, user.ID, body.TTLMinutes, body.MaxUse, body.Memo, body.Role)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrWorldPermission):
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"message": "无权创建邀请"})
		case errors.Is(err, service.ErrWorldNotFound):
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"message": "世界不存在"})
		default:
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"message": "创建邀请失败"})
		}
	}
	return c.JSON(fiber.Map{"invite": invite})
}

func WorldInviteConsumeHandler(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "未登录"})
	}
	slug := c.Params("slug")
	invite, world, member, alreadyJoined, err := service.WorldInviteConsume(slug, user.ID)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrWorldInviteInvalid):
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "邀请链接无效或已过期"})
		case errors.Is(err, service.ErrWorldNotFound):
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"message": "世界不存在"})
		default:
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"message": "加入失败"})
		}
	}
	return c.JSON(fiber.Map{
		"invite":         invite,
		"world":          world,
		"member":         member,
		"already_joined": alreadyJoined,
	})
}

func WorldMemberListHandler(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "未登录"})
	}
	worldID := c.Params("worldId")
	if !service.IsWorldAdmin(worldID, user.ID) && !pm.CanWithSystemRole(user.ID, pm.PermModAdmin) {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"message": "无权查看成员"})
	}
	page := parseQueryIntDefault(c, "page", 1)
	pageSize := parseQueryIntDefault(c, "pageSize", 20)
	keyword := strings.TrimSpace(c.Query("keyword"))
	items, total, err := service.ListWorldMembersDetail(worldID, page, pageSize, keyword)
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"message": "获取成员失败"})
	}
	return c.JSON(fiber.Map{
		"items":    items,
		"total":    total,
		"page":     page,
		"pageSize": pageSize,
	})
}

func WorldMemberRemoveHandler(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "未登录"})
	}
	worldID := c.Params("worldId")
	targetUserID := c.Params("userId")
	if err := worldRemoveMemberForHandler(worldID, user.ID, targetUserID); err != nil {
		switch {
		case errors.Is(err, service.ErrWorldPermission):
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"message": "无权操作"})
		case errors.Is(err, service.ErrWorldOwnerImmutable):
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "世界拥有者不可移除"})
		case errors.Is(err, service.ErrWorldMemberInvalid):
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "成员不存在"})
		default:
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"message": "操作失败"})
		}
	}
	invalidateWorldNoticeVisibilityForUser(targetUserID, worldID)
	return c.JSON(fiber.Map{"message": "已移除"})
}

func WorldMemberRoleHandler(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "未登录"})
	}
	worldID := c.Params("worldId")
	targetUserID := c.Params("userId")
	var body struct {
		Role string `json:"role"`
	}
	if err := c.BodyParser(&body); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "参数错误"})
	}
	if err := worldUpdateMemberRoleForHandler(worldID, user.ID, targetUserID, body.Role); err != nil {
		switch {
		case errors.Is(err, service.ErrWorldPermission):
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"message": "无权操作"})
		case errors.Is(err, service.ErrWorldOwnerImmutable):
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "世界拥有者不可变更角色"})
		case errors.Is(err, service.ErrWorldMemberInvalid):
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "成员不存在或角色无效"})
		default:
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"message": "更新失败"})
		}
	}
	invalidateWorldNoticeVisibilityForUser(targetUserID, worldID)
	broadcastChannelTreeInvalidatedByWorldID(user, worldID, "world-member-role")
	return c.JSON(fiber.Map{"message": "已更新"})
}

func WorldTransferOwnerHandler(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "未登录"})
	}
	worldID := strings.TrimSpace(c.Params("worldId"))
	var body struct {
		TargetUserID string `json:"targetUserId"`
	}
	if err := c.BodyParser(&body); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "参数错误"})
	}
	targetUserID := strings.TrimSpace(body.TargetUserID)
	if targetUserID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "请选择新的世界拥有者"})
	}
	world, err := worldTransferOwnerForHandler(worldID, user.ID, targetUserID)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrWorldNotFound):
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"message": "世界不存在"})
		case errors.Is(err, service.ErrWorldPermission):
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"message": "仅世界拥有者可转移所有权"})
		case errors.Is(err, service.ErrWorldOwnerTransferSelf):
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": err.Error()})
		case errors.Is(err, service.ErrWorldOwnerTransferTarget):
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": err.Error()})
		case errors.Is(err, service.ErrWorldMemberInvalid):
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "目标成员不存在或未加入该世界"})
		case errors.Is(err, service.ErrWorldOwnerTransferConflict):
			return c.Status(fiber.StatusConflict).JSON(fiber.Map{"message": err.Error()})
		default:
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"message": "转移所有权失败"})
		}
	}
	invalidateWorldNoticeVisibilityForUser(user.ID, worldID)
	invalidateWorldNoticeVisibilityForUser(targetUserID, worldID)
	if world != nil && world.ID != "" {
		broadcastWorldUpdated(world)
	}
	broadcastChannelTreeInvalidatedByWorldID(user, worldID, "world-owner-transfer")
	return c.JSON(fiber.Map{
		"message":         "已转移世界所有权",
		"world":           world,
		"previousOwnerId": user.ID,
		"newOwnerId":      targetUserID,
	})
}

func WorldFavoriteListHandler(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "未登录"})
	}
	worldIDs, err := service.ListWorldFavorites(user.ID)
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"message": "获取收藏失败"})
	}
	return c.JSON(fiber.Map{"worldIds": worldIDs})
}

func WorldFavoriteToggleHandler(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "未登录"})
	}
	worldID := c.Params("worldId")
	var body struct {
		Favorite bool `json:"favorite"`
	}
	if err := c.BodyParser(&body); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "参数错误"})
	}
	worldIDs, err := service.ToggleWorldFavorite(worldID, user.ID, body.Favorite)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrWorldNotFound):
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"message": "世界不存在"})
		case errors.Is(err, service.ErrWorldPermission):
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"message": "需要先加入该世界"})
		default:
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"message": "更新收藏失败"})
		}
	}
	return c.JSON(fiber.Map{"worldIds": worldIDs})
}

func WorldAckEditNoticeHandler(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "未登录"})
	}
	worldID := c.Params("worldId")
	db := model.GetDB()
	now := time.Now()
	result := db.Model(&model.WorldMemberModel{}).
		Where("world_id = ? AND user_id = ?", worldID, user.ID).
		Update("edit_notice_acked_at", now)
	if result.Error != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"message": "确认失败"})
	}
	if result.RowsAffected == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "未加入该世界"})
	}
	return c.JSON(fiber.Map{"message": "已确认", "ackedAt": now.UnixMilli()})
}

func WorldAckManageIdentityNoticeHandler(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "未登录"})
	}
	worldID := c.Params("worldId")
	db := model.GetDB()
	now := time.Now()
	result := db.Model(&model.WorldMemberModel{}).
		Where("world_id = ? AND user_id = ?", worldID, user.ID).
		Update("manage_identity_notice_acked_at", now)
	if result.Error != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"message": "确认失败"})
	}
	if result.RowsAffected == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "未加入该世界"})
	}
	return c.JSON(fiber.Map{"message": "已确认", "ackedAt": now.UnixMilli()})
}
