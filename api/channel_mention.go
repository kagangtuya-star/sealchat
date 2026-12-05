package api

import (
	"errors"
	"sort"
	"strings"

	"github.com/gofiber/fiber/v2"

	"sealchat/model"
	"sealchat/pm"
	"sealchat/service"
)

// MentionableMemberItem 可 @ 成员项
type MentionableMemberItem struct {
	UserID       string `json:"userId"`
	DisplayName  string `json:"displayName"`
	Color        string `json:"color"`
	Avatar       string `json:"avatar"`
	IdentityID   string `json:"identityId,omitempty"`
	IdentityType string `json:"identityType"` // "ic" | "ooc" | "user"
}

type WhisperCandidateUserItem struct {
	UserID          string `json:"userId"`
	UserDisplayName string `json:"userDisplayName"`
	UserColor       string `json:"userColor,omitempty"`
	Avatar          string `json:"avatar"`
	ICIdentityID    string `json:"icIdentityId,omitempty"`
	ICDisplayName   string `json:"icDisplayName,omitempty"`
	ICColor         string `json:"icColor,omitempty"`
	ICAvatar        string `json:"icAvatar,omitempty"`
	OOCIdentityID   string `json:"oocIdentityId,omitempty"`
	OOCDisplayName  string `json:"oocDisplayName,omitempty"`
	OOCColor        string `json:"oocColor,omitempty"`
	OOCAvatar       string `json:"oocAvatar,omitempty"`
}

// ChannelMentionableMembers 获取可 @ 的成员列表
// GET /api/v1/channels/:channelId/mentionable-members?icMode=ic|ooc
func ChannelMentionableMembers(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"error":   "unauthorized",
			"message": "未登录",
		})
	}

	channelID := strings.TrimSpace(c.Params("channelId"))
	if channelID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error":   "bad_request",
			"message": "缺少频道ID",
		})
	}

	// 私聊频道不支持 @
	if len(channelID) > 30 {
		return c.JSON(fiber.Map{
			"items": []MentionableMemberItem{},
			"total": 0,
		})
	}

	// 校验频道访问权限
	_, err := resolveChannelAccess(user.ID, channelID)
	if err != nil {
		switch {
		case errors.Is(err, fiber.ErrForbidden):
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
				"error":   "forbidden",
				"message": "没有访问该频道的权限",
			})
		case errors.Is(err, fiber.ErrNotFound):
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
				"error":   "not_found",
				"message": "频道不存在",
			})
		default:
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error":   "internal_error",
				"message": "校验频道权限失败",
			})
		}
	}

	icMode := strings.ToLower(strings.TrimSpace(c.Query("icMode")))
	if icMode != "" && icMode != "ic" && icMode != "ooc" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error":   "bad_request",
			"message": "invalid icMode, must be 'ic' or 'ooc'",
		})
	}

	// 获取当前在线用户集合
	onlineUserIDs := getOnlineUserIDsInChannel(channelID)

	// 获取频道内所有身份卡（讨论区取父频道身份，并按讨论区受众过滤）
	resourceChannelID, mentionAllowed := resolveDiscussionMentionScope(channelID)
	identities, err := model.ChannelIdentityListAll(resourceChannelID)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error":   "internal_error",
			"message": "获取频道身份失败",
		})
	}

	// 按用户分组身份卡
	userIdentities := make(map[string][]*model.ChannelIdentityModel)
	for _, identity := range identities {
		if identity.UserID == user.ID {
			continue // 排除自己
		}
		if !mentionAllowed(identity.UserID) {
			continue
		}
		userIdentities[identity.UserID] = append(userIdentities[identity.UserID], identity)
	}

	// 获取各用户的 IC/OOC 配置
	// 暂时简化处理：第一个身份视为 IC，后续身份视为 OOC
	items := make([]MentionableMemberItem, 0)

	for userID, userIdents := range userIdentities {
		// 只包含在线用户
		if !onlineUserIDs[userID] {
			continue
		}

		for idx, identity := range userIdents {
			identityType := "ic"
			if idx > 0 {
				identityType = "ooc"
			}

			// 根据 icMode 过滤
			if icMode != "" && icMode != identityType {
				continue
			}

			items = append(items, MentionableMemberItem{
				UserID:       userID,
				DisplayName:  identity.DisplayName,
				Color:        identity.Color,
				Avatar:       identity.AvatarAttachmentID,
				IdentityID:   identity.ID,
				IdentityType: identityType,
			})
		}
	}

	// 添加没有身份卡但在线的成员（使用用户名）
	for userID := range onlineUserIDs {
		if userID == user.ID {
			continue // 排除自己
		}
		if _, hasIdentity := userIdentities[userID]; hasIdentity {
			continue // 已有身份卡的跳过
		}

		// 获取用户信息
		userInfo := model.UserGet(userID)
		if userInfo == nil {
			continue
		}

		items = append(items, MentionableMemberItem{
			UserID:       userID,
			DisplayName:  getUserDisplayName(userInfo),
			Color:        userInfo.NickColor,
			Avatar:       userInfo.Avatar,
			IdentityType: "user",
		})
	}

	// 检查是否可以 @all（管理员权限）
	canAtAll := pm.CanWithChannelRole(user.ID, channelID, pm.PermFuncChannelManageInfo)

	return c.JSON(fiber.Map{
		"items":    items,
		"total":    len(items),
		"canAtAll": canAtAll,
	})
}

// ChannelMentionableMembersAll 获取可 @ 的成员列表（全量成员，排除旁观/游客）
// GET /api/v1/channels/:channelId/mentionable-members-all?icMode=ic|ooc
func ChannelMentionableMembersAll(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"error":   "unauthorized",
			"message": "未登录",
		})
	}

	channelID := strings.TrimSpace(c.Params("channelId"))
	if channelID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error":   "bad_request",
			"message": "缺少频道ID",
		})
	}

	// 私聊频道不支持 @
	if len(channelID) > 30 {
		return c.JSON(fiber.Map{
			"items": []MentionableMemberItem{},
			"total": 0,
		})
	}

	// 校验频道访问权限
	_, err := resolveChannelAccess(user.ID, channelID)
	if err != nil {
		switch {
		case errors.Is(err, fiber.ErrForbidden):
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
				"error":   "forbidden",
				"message": "没有访问该频道的权限",
			})
		case errors.Is(err, fiber.ErrNotFound):
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
				"error":   "not_found",
				"message": "频道不存在",
			})
		default:
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error":   "internal_error",
				"message": "校验频道权限失败",
			})
		}
	}

	icMode := strings.ToLower(strings.TrimSpace(c.Query("icMode")))
	if icMode != "" && icMode != "ic" && icMode != "ooc" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error":   "bad_request",
			"message": "invalid icMode, must be 'ic' or 'ooc'",
		})
	}

	resourceChannelID, mentionAllowed := resolveDiscussionMentionScope(channelID)
	channelID = resourceChannelID
	mappings, err := model.UserRoleMappingListByChannelIDAll(channelID)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error":   "internal_error",
			"message": "获取频道成员失败",
		})
	}

	allowedUserIDs := make(map[string]bool)
	for _, mapping := range mappings {
		if mapping == nil || mapping.UserID == "" {
			continue
		}
		if isExcludedMentionRoleID(mapping.RoleID) {
			continue
		}
		if mapping.UserID == user.ID {
			continue
		}
		if !mentionAllowed(mapping.UserID) {
			continue
		}
		allowedUserIDs[mapping.UserID] = true
	}

	// 获取频道内所有身份卡
	identities, err := model.ChannelIdentityListAll(channelID)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error":   "internal_error",
			"message": "获取频道身份失败",
		})
	}

	// 按用户分组身份卡
	identityMap := make(map[string]*model.ChannelIdentityModel, len(identities))
	userIdentities := make(map[string][]*model.ChannelIdentityModel)
	for _, identity := range identities {
		if identity == nil || identity.UserID == "" {
			continue
		}
		if !allowedUserIDs[identity.UserID] {
			continue
		}
		identityMap[identity.ID] = identity
		userIdentities[identity.UserID] = append(userIdentities[identity.UserID], identity)
	}

	modeConfigs, err := model.ChannelIdentityModeConfigListByChannelTx(model.GetDB(), channelID)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error":   "internal_error",
			"message": "获取身份映射失败",
		})
	}
	configMap := make(map[string]model.ChannelIdentityModeConfigModel, len(modeConfigs))
	for _, config := range modeConfigs {
		if config.UserID == "" || !allowedUserIDs[config.UserID] {
			continue
		}
		configMap[config.UserID] = config
	}

	items := make([]MentionableMemberItem, 0)

	for userID, userIdents := range userIdentities {
		pair := resolveWhisperIdentityPair(userIdents, identityMap, configMap[userID])
		currentICIdentityID := ""
		if pair.IC != nil {
			currentICIdentityID = strings.TrimSpace(pair.IC.ID)
		}
		for _, identity := range userIdents {
			if identity == nil || strings.TrimSpace(identity.ID) == "" {
				continue
			}
			identityType := "ooc"
			if identity.ID == currentICIdentityID {
				identityType = "ic"
			}
			items = appendMentionableIdentityItem(items, userID, identity, identityType, icMode)
		}
	}

	// 添加没有身份卡的成员（使用用户名）
	missingUserIDs := make([]string, 0)
	for userID := range allowedUserIDs {
		if _, hasIdentity := userIdentities[userID]; hasIdentity {
			continue
		}
		missingUserIDs = append(missingUserIDs, userID)
	}

	if len(missingUserIDs) > 0 {
		var users []*model.UserModel
		if err := model.GetDB().Where("id IN ?", missingUserIDs).Find(&users).Error; err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error":   "internal_error",
				"message": "获取用户信息失败",
			})
		}
		userMap := make(map[string]*model.UserModel)
		for _, userInfo := range users {
			if userInfo == nil || userInfo.ID == "" {
				continue
			}
			userMap[userInfo.ID] = userInfo
		}
		for _, userID := range missingUserIDs {
			userInfo := userMap[userID]
			if userInfo == nil {
				continue
			}
			items = append(items, MentionableMemberItem{
				UserID:       userInfo.ID,
				DisplayName:  getUserDisplayName(userInfo),
				Color:        userInfo.NickColor,
				Avatar:       userInfo.Avatar,
				IdentityType: "user",
			})
		}
	}

	// 检查是否可以 @all（管理员权限）
	canAtAll := pm.CanWithChannelRole(user.ID, channelID, pm.PermFuncChannelManageInfo)

	sortMentionableItems(items)

	return c.JSON(fiber.Map{
		"items":    items,
		"total":    len(items),
		"canAtAll": canAtAll,
	})
}

// ChannelWhisperCandidates 获取悄悄话候选用户（按用户聚合，返回场内/场外身份摘要）
func ChannelWhisperCandidates(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"error":   "unauthorized",
			"message": "未登录",
		})
	}

	channelID := strings.TrimSpace(c.Params("channelId"))
	if channelID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error":   "bad_request",
			"message": "缺少频道ID",
		})
	}
	if len(channelID) > 30 {
		return c.JSON(fiber.Map{
			"items": []WhisperCandidateUserItem{},
			"total": 0,
		})
	}

	if _, err := resolveChannelAccess(user.ID, channelID); err != nil {
		switch {
		case errors.Is(err, fiber.ErrForbidden):
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
				"error":   "forbidden",
				"message": "没有访问该频道的权限",
			})
		case errors.Is(err, fiber.ErrNotFound):
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
				"error":   "not_found",
				"message": "频道不存在",
			})
		default:
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"error":   "internal_error",
				"message": "校验频道权限失败",
			})
		}
	}

	// 讨论区的悄悄话候选来自父频道成员与身份，并按讨论区受众过滤。
	discussionID := ""
	if resourceID := service.ResolveChannelResourceID(channelID); resourceID != channelID {
		discussionID = channelID
		channelID = resourceID
	}
	discussionAllowed := func(string) bool { return true }
	if discussionID != "" {
		discussionAllowed = service.ChannelDiscussionAudienceFilter(discussionID)
	}

	channel, err := model.ChannelGet(channelID)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error":   "internal_error",
			"message": "获取频道信息失败",
		})
	}
	channelIsPublic := channel != nil && strings.EqualFold(strings.TrimSpace(channel.PermType), "public")

	mappings, err := model.UserRoleMappingListByChannelIDAll(channelID)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error":   "internal_error",
			"message": "获取频道成员失败",
		})
	}

	allowedUserIDs := make(map[string]bool)
	for _, mapping := range mappings {
		if mapping == nil || mapping.UserID == "" || mapping.UserID == user.ID {
			continue
		}
		// 公开频道的世界 member 授权提供访问权限，不代表显式参团。
		if channelIsPublic && mapping.RoleID == "ch-"+channelID+"-member" && mapping.GrantSource == model.RoleGrantWorld {
			continue
		}
		if isExcludedMentionRoleID(mapping.RoleID) {
			continue
		}
		if !discussionAllowed(mapping.UserID) {
			continue
		}
		allowedUserIDs[mapping.UserID] = true
	}
	if len(allowedUserIDs) == 0 {
		return c.JSON(fiber.Map{
			"items": []WhisperCandidateUserItem{},
			"total": 0,
		})
	}

	allowedIDs := make([]string, 0, len(allowedUserIDs))
	for userID := range allowedUserIDs {
		allowedIDs = append(allowedIDs, userID)
	}

	var users []*model.UserModel
	if err := model.GetDB().Where("id IN ?", allowedIDs).Find(&users).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error":   "internal_error",
			"message": "获取用户信息失败",
		})
	}
	userMap := make(map[string]*model.UserModel, len(users))
	for _, userInfo := range users {
		if userInfo == nil || userInfo.ID == "" {
			continue
		}
		userMap[userInfo.ID] = userInfo
	}

	identities, err := model.ChannelIdentityListAll(channelID)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error":   "internal_error",
			"message": "获取频道身份失败",
		})
	}
	identityMap := make(map[string]*model.ChannelIdentityModel, len(identities))
	userIdentities := make(map[string][]*model.ChannelIdentityModel)
	for _, identity := range identities {
		if identity == nil || identity.UserID == "" || !allowedUserIDs[identity.UserID] {
			continue
		}
		identityMap[identity.ID] = identity
		userIdentities[identity.UserID] = append(userIdentities[identity.UserID], identity)
	}

	modeConfigs, err := model.ChannelIdentityModeConfigListByChannelTx(model.GetDB(), channelID)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"error":   "internal_error",
			"message": "获取身份映射失败",
		})
	}
	configMap := make(map[string]model.ChannelIdentityModeConfigModel, len(modeConfigs))
	for _, config := range modeConfigs {
		if config.UserID == "" || !allowedUserIDs[config.UserID] {
			continue
		}
		configMap[config.UserID] = config
	}

	items := make([]WhisperCandidateUserItem, 0, len(allowedIDs))
	for _, userID := range allowedIDs {
		userInfo := userMap[userID]
		if userInfo == nil {
			continue
		}
		pair := resolveWhisperIdentityPair(userIdentities[userID], identityMap, configMap[userID])
		item := WhisperCandidateUserItem{
			UserID:          userID,
			UserDisplayName: getUserDisplayName(userInfo),
			UserColor:       userInfo.NickColor,
			Avatar:          userInfo.Avatar,
		}
		if pair.IC != nil {
			item.ICIdentityID = pair.IC.ID
			item.ICDisplayName = pair.IC.DisplayName
			item.ICColor = pair.IC.Color
			item.ICAvatar = pair.IC.AvatarAttachmentID
		}
		if pair.OOC != nil {
			item.OOCIdentityID = pair.OOC.ID
			item.OOCDisplayName = pair.OOC.DisplayName
			item.OOCColor = pair.OOC.Color
			item.OOCAvatar = pair.OOC.AvatarAttachmentID
		}
		items = append(items, item)
	}

	sortWhisperCandidateUsers(items)

	return c.JSON(fiber.Map{
		"items": items,
		"total": len(items),
	})
}

// resolveDiscussionMentionScope 返回成员/身份数据所在的频道以及讨论区受众过滤器；普通频道不过滤。
func resolveDiscussionMentionScope(channelID string) (string, func(string) bool) {
	resourceID := service.ResolveChannelResourceID(channelID)
	if resourceID == channelID {
		return channelID, func(string) bool { return true }
	}
	return resourceID, service.ChannelDiscussionAudienceFilter(channelID)
}

// getOnlineUserIDsInChannel 获取频道内在线用户 ID 集合
func getOnlineUserIDsInChannel(channelID string) map[string]bool {
	result := make(map[string]bool)

	channelUsersMap := getChannelUsersMap()
	if channelUsersMap == nil {
		return result
	}

	userSet, ok := channelUsersMap.Load(channelID)
	if !ok || userSet == nil {
		return result
	}

	userSet.Range(func(userID string) bool {
		result[userID] = true
		return true
	})

	return result
}

func sortMentionableItems(items []MentionableMemberItem) {
	if len(items) <= 1 {
		return
	}
	userHasIC := make(map[string]bool)
	for _, item := range items {
		if item.UserID == "" {
			continue
		}
		if item.IdentityType == "ic" {
			userHasIC[item.UserID] = true
		} else if _, ok := userHasIC[item.UserID]; !ok {
			userHasIC[item.UserID] = false
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		left := items[i]
		right := items[j]
		leftIC := userHasIC[left.UserID]
		rightIC := userHasIC[right.UserID]
		if leftIC != rightIC {
			return leftIC
		}
		leftWeight := mentionIdentityTypeWeight(left.IdentityType)
		rightWeight := mentionIdentityTypeWeight(right.IdentityType)
		if leftWeight != rightWeight {
			return leftWeight < rightWeight
		}
		return strings.ToLower(left.DisplayName) < strings.ToLower(right.DisplayName)
	})
}

type whisperIdentityPair struct {
	IC  *model.ChannelIdentityModel
	OOC *model.ChannelIdentityModel
}

func resolveWhisperIdentityPair(
	identities []*model.ChannelIdentityModel,
	identityMap map[string]*model.ChannelIdentityModel,
	config model.ChannelIdentityModeConfigModel,
) whisperIdentityPair {
	var pair whisperIdentityPair
	if identity := identityMap[strings.TrimSpace(config.ICIdentityID)]; identity != nil {
		pair.IC = identity
	}
	if identity := identityMap[strings.TrimSpace(config.OOCIdentityID)]; identity != nil {
		pair.OOC = identity
	}

	var defaultIdentity *model.ChannelIdentityModel
	var firstIdentity *model.ChannelIdentityModel
	for _, identity := range identities {
		if identity == nil {
			continue
		}
		if firstIdentity == nil {
			firstIdentity = identity
		}
		if identity.IsDefault && defaultIdentity == nil {
			defaultIdentity = identity
		}
	}
	if pair.IC == nil {
		if defaultIdentity != nil {
			pair.IC = defaultIdentity
		} else {
			pair.IC = firstIdentity
		}
	}
	if pair.OOC == nil {
		if defaultIdentity != nil && (pair.IC == nil || defaultIdentity.ID != pair.IC.ID) {
			pair.OOC = defaultIdentity
		}
	}
	if pair.OOC == nil {
		for _, identity := range identities {
			if identity == nil || pair.IC == nil || identity.ID == pair.IC.ID {
				continue
			}
			pair.OOC = identity
			break
		}
	}
	return pair
}

func appendMentionableIdentityItem(
	items []MentionableMemberItem,
	userID string,
	identity *model.ChannelIdentityModel,
	identityType string,
	icMode string,
) []MentionableMemberItem {
	if identity == nil {
		return items
	}
	if icMode != "" && icMode != identityType {
		return items
	}
	return append(items, MentionableMemberItem{
		UserID:       userID,
		DisplayName:  identity.DisplayName,
		Color:        identity.Color,
		Avatar:       identity.AvatarAttachmentID,
		IdentityID:   identity.ID,
		IdentityType: identityType,
	})
}

func sortWhisperCandidateUsers(items []WhisperCandidateUserItem) {
	if len(items) <= 1 {
		return
	}
	sort.SliceStable(items, func(i, j int) bool {
		left := items[i]
		right := items[j]
		leftHasIC := strings.TrimSpace(left.ICDisplayName) != ""
		rightHasIC := strings.TrimSpace(right.ICDisplayName) != ""
		if leftHasIC != rightHasIC {
			return leftHasIC
		}
		leftName := strings.ToLower(firstNonEmptyMentionName(left.ICDisplayName, left.OOCDisplayName, left.UserDisplayName))
		rightName := strings.ToLower(firstNonEmptyMentionName(right.ICDisplayName, right.OOCDisplayName, right.UserDisplayName))
		if leftName != rightName {
			return leftName < rightName
		}
		return left.UserID < right.UserID
	})
}

func firstNonEmptyMentionName(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func mentionIdentityTypeWeight(identityType string) int {
	switch identityType {
	case "ic":
		return 0
	case "ooc":
		return 1
	default:
		return 2
	}
}

func isExcludedMentionRoleID(roleID string) bool {
	roleID = strings.TrimSpace(roleID)
	if roleID == "" {
		return false
	}
	if strings.HasSuffix(roleID, "-visitor") {
		return true
	}
	if strings.HasSuffix(roleID, "-spectator") {
		return true
	}
	if strings.HasSuffix(roleID, "-ob") {
		return true
	}
	return false
}

// getUserDisplayName 获取用户显示名
func getUserDisplayName(user *model.UserModel) string {
	if user.Nickname != "" {
		return user.Nickname
	}
	if user.Username != "" {
		return user.Username
	}
	return "用户"
}
