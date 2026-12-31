package api

import (
	"errors"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"

	"sealchat/service"
)

func parseWorldMessageStatsQuery(c *fiber.Ctx, userID string) (service.WorldMessageStatsQuery, error) {
	query := service.WorldMessageStatsQuery{
		WorldID: strings.TrimSpace(c.Params("worldId")),
		UserID:  userID,
	}
	if raw := strings.TrimSpace(c.Query("includeImported")); raw != "" {
		parsed, err := strconv.ParseBool(raw)
		if err != nil {
			return query, err
		}
		query.IncludeImported = parsed
	}
	return query, nil
}

func respondWorldMessageStatsError(c *fiber.Ctx, err error) error {
	switch {
	case statsBusy(err):
		return respondStatsError(c, err)
	case errors.Is(err, service.ErrWorldPermission):
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"message": "无权查看世界统计"})
	case errors.Is(err, service.ErrWorldNotFound):
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"message": "世界不存在"})
	default:
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"message": "获取世界统计失败"})
	}
}

// WorldMessageStatsOverviewHandler 返回世界所有人的聚合字数与条数（仅世界 owner/admin）。
func WorldMessageStatsOverviewHandler(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "未登录"})
	}
	query, err := parseWorldMessageStatsQuery(c, user.ID)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "includeImported 参数无效"})
	}
	result, err := service.GetWorldMessageStatsOverview(query)
	if err != nil {
		return respondWorldMessageStatsError(c, err)
	}
	return c.JSON(result)
}

// WorldMessageStatsByChannelHandler 返回世界内各频道的聚合字数与条数（仅世界 owner/admin）。
func WorldMessageStatsByChannelHandler(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "未登录"})
	}
	query, err := parseWorldMessageStatsQuery(c, user.ID)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "includeImported 参数无效"})
	}
	result, err := service.ListWorldMessageStatsByChannel(query)
	if err != nil {
		return respondWorldMessageStatsError(c, err)
	}
	return c.JSON(result)
}

// WorldMessageStatsTimelineHandler 返回世界每日聚合（仅世界 owner/admin）。
func WorldMessageStatsTimelineHandler(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "未登录"})
	}
	query, err := parseWorldMessageStatsQuery(c, user.ID)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "includeImported 参数无效"})
	}
	result, err := service.ListWorldMessageStatsByDay(query)
	if err != nil {
		return respondWorldMessageStatsError(c, err)
	}
	return c.JSON(result)
}
