package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"

	"sealchat/service"
)

func BindWorldTheaterReplayRoutes(router fiber.Router) {
	base := "/worlds/:worldId/theater-replay"
	router.Get(base, TheaterReplayOverviewGet)
	router.Post(base+"/channels/:channelId/record", TheaterReplayRecordPost)
	router.Patch(base+"/share", TheaterReplaySharePatch)
	router.Delete(base, TheaterReplayArchiveDelete)
	router.Get(base+"/takes/:takeId/beats", TheaterReplayTakeBeatsGet)
	router.Get(base+"/takes/:takeId/locate", TheaterReplayTakeLocateGet)
}

func theaterReplayErrorResponse(c *fiber.Ctx, err error) error {
	switch {
	case errors.Is(err, service.ErrWorldPermission):
		return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": "forbidden", "message": "无权执行此操作"})
	case errors.Is(err, service.ErrTheaterReplayNotFound):
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "not_found", "message": "回访档案或分段不存在"})
	case errors.Is(err, service.ErrTheaterReplayInvalidAction),
		errors.Is(err, service.ErrTheaterReplayInvalidChannel),
		errors.Is(err, service.ErrTheaterReplayInvalidCursor):
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "bad_request", "message": err.Error()})
	case errors.Is(err, service.ErrTheaterReplayStale):
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "theater_replay_stale", "code": "theater_replay_stale", "message": "回访版本已变化，请重新定位"})
	default:
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "internal_error", "message": "回访服务处理失败"})
	}
}

func TheaterReplayOverviewGet(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	overview, err := service.GetTheaterReplayOverview(user.ID, strings.TrimSpace(c.Params("worldId")))
	if err != nil {
		return theaterReplayErrorResponse(c, err)
	}
	return c.JSON(overview)
}

func TheaterReplayRecordPost(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	var body struct {
		Action string `json:"action"`
	}
	if err := c.BodyParser(&body); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "bad_request", "message": "请求体无效"})
	}
	worldID := strings.TrimSpace(c.Params("worldId"))
	channelID := strings.TrimSpace(c.Params("channelId"))
	switch strings.ToLower(strings.TrimSpace(body.Action)) {
	case "start":
		take, err := service.StartTheaterReplayRecording(user.ID, worldID, channelID)
		if err != nil {
			return theaterReplayErrorResponse(c, err)
		}
		return c.JSON(fiber.Map{"ok": true, "recording": true, "take": take})
	case "stop":
		take, err := service.StopTheaterReplayRecording(user.ID, worldID, channelID)
		if err != nil {
			return theaterReplayErrorResponse(c, err)
		}
		return c.JSON(fiber.Map{"ok": true, "recording": false, "take": take})
	default:
		return theaterReplayErrorResponse(c, service.ErrTheaterReplayInvalidAction)
	}
}

func TheaterReplaySharePatch(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	var body struct {
		Enabled   *bool `json:"enabled"`
		ResetSlug bool  `json:"resetSlug"`
	}
	if err := c.BodyParser(&body); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "bad_request", "message": "请求体无效"})
	}
	status, err := service.UpdateTheaterReplayShare(user.ID, strings.TrimSpace(c.Params("worldId")), body.Enabled, body.ResetSlug)
	if err != nil {
		return theaterReplayErrorResponse(c, err)
	}
	return c.JSON(status)
}

func TheaterReplayArchiveDelete(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	if err := service.DeleteTheaterReplayArchive(user.ID, strings.TrimSpace(c.Params("worldId"))); err != nil {
		return theaterReplayErrorResponse(c, err)
	}
	return c.JSON(fiber.Map{"ok": true})
}

func TheaterReplayTakeBeatsGet(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	limit := 0
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "bad_request", "message": "limit 参数无效"})
		}
		limit = n
	}
	page, err := service.GetTheaterReplayBeats(
		user.ID,
		strings.TrimSpace(c.Params("worldId")),
		strings.TrimSpace(c.Params("takeId")),
		strings.TrimSpace(c.Query("cursor")),
		limit,
	)
	if err != nil {
		return theaterReplayErrorResponse(c, err)
	}
	return c.JSON(page)
}

func TheaterReplayTakeLocateGet(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	messageID := strings.TrimSpace(c.Query("messageId"))
	if messageID == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "bad_request", "message": "messageId 必填"})
	}
	result, err := service.LocateTheaterReplayMessage(
		user.ID,
		strings.TrimSpace(c.Params("worldId")),
		strings.TrimSpace(c.Params("takeId")),
		messageID,
	)
	if err != nil {
		return theaterReplayErrorResponse(c, err)
	}
	return c.JSON(result)
}
