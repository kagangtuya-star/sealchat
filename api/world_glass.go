package api

import (
	"errors"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"sealchat/protocol"
	"sealchat/service"
)

type glassHandlers struct {
	service.GlassLayer
	event protocol.EventName
}

func BindWorldGlassRoutes(group fiber.Router) {
	group.Post("/glass-foreground/media", uploadGlassForeground)
	bg := glassHandlers{service.GlassBackground, protocol.EventWorldGlassBackgroundUpdated}
	fg := glassHandlers{service.GlassForeground, protocol.EventWorldGlassForegroundUpdated}
	bg.bind(group, "/worlds/:worldId/glass-background", "/worlds/:worldId/glass-presets")
	fg.bind(group, "/worlds/:worldId/glass-foreground", "/worlds/:worldId/glass-foreground/presets")
	group.Post("/worlds/:worldId/glass-triggers", bg.mutation("trigger-save"))
	group.Patch("/worlds/:worldId/glass-triggers/:triggerId", bg.mutation("trigger-save"))
	group.Delete("/worlds/:worldId/glass-triggers/:triggerId", bg.mutation("trigger-delete"))
}

func uploadGlassForeground(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.SendStatus(fiber.StatusUnauthorized)
	}
	channelID := c.Get("ChannelId")
	if channelID != "" {
		if _, err := service.ResolveChannelIdentityActor(channelID, user.ID, ""); err != nil {
			return handleChannelIdentityActorErr(c, err)
		}
	}
	file, err := c.FormFile("file")
	limit := appConfig.ImageSizeLimit * 1024
	if limit <= 0 {
		limit = 20 << 20
	}
	if err != nil || file.Size <= 0 || file.Size > limit {
		return c.Status(400).JSON(fiber.Map{"message": "前景文件为空或超过大小限制"})
	}
	src, err := file.Open()
	if err != nil {
		return c.SendStatus(400)
	}
	defer src.Close()
	media, err := service.UploadGlassForeground(c.Context(), user.ID, channelID, src, limit)
	switch {
	case errors.Is(err, service.ErrForegroundBusy):
		return c.Status(429).JSON(fiber.Map{"message": "前景处理繁忙，请稍后重试"})
	case errors.Is(err, service.ErrForegroundProcessor):
		return c.Status(503).JSON(fiber.Map{"message": "处理 WebM 需要服务器配置 FFmpeg 和 FFprobe"})
	case errors.Is(err, service.ErrWorldGlassInvalid):
		return c.Status(400).JSON(fiber.Map{"message": "素材无效或超限，WebM 需为无音轨、带透明通道的 VP8 或 VP9 视频"})
	case err != nil:
		return c.Status(500).JSON(fiber.Map{"message": "前景素材保存失败"})
	}
	return c.JSON(media)
}

func (h glassHandlers) bind(group fiber.Router, base, presets string) {
	group.Get(base, h.effective)
	group.Get(presets, h.list)
	group.Post(presets, h.save)
	group.Patch(presets+"/:presetId", h.save)
	group.Delete(presets+"/:presetId", h.mutation("preset-delete"))
	group.Put(presets+"/:presetId/channel-triggers", h.mutation("channel-triggers-replace"))
	group.Post(base+"/activate", h.mutation("activate"))
	group.Post(base+"/disable", h.mutation("disable"))
}

func worldGlassError(c *fiber.Ctx, err error) error {
	status, message := fiber.StatusInternalServerError, "世界玻璃背景操作失败"
	switch {
	case errors.Is(err, service.ErrWorldGlassDenied):
		status, message = fiber.StatusForbidden, "需要世界 owner/admin 权限或世界访问权限"
	case errors.Is(err, service.ErrWorldNotFound), errors.Is(err, gorm.ErrRecordNotFound):
		status, message = fiber.StatusNotFound, "世界、预设或规则不存在"
	case errors.Is(err, service.ErrWorldGlassLimit):
		status, message = fiber.StatusConflict, "每个世界最多 20 个玻璃预设"
	case errors.Is(err, service.ErrWorldGlassInvalid):
		status, message = fiber.StatusBadRequest, "预设参数、正式图片附件或频道规则无效"
	}
	return c.Status(status).JSON(fiber.Map{"message": message})
}

func (h glassHandlers) effective(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.SendStatus(fiber.StatusUnauthorized)
	}
	worldID := c.Params("worldId")
	canManage, err := service.WorldGlassAccess(worldID, user.ID, false)
	if err != nil {
		return worldGlassError(c, err)
	}
	state, err := h.Resolve(service.WorldGlassTriggerContext{WorldID: worldID, ChannelID: c.Query("channelId")})
	if err != nil {
		return worldGlassError(c, err)
	}
	state.CanManage = canManage
	c.Set("Cache-Control", "no-store")
	return c.JSON(state)
}

func (h glassHandlers) list(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.SendStatus(fiber.StatusUnauthorized)
	}
	result, err := h.List(c.Params("worldId"), user.ID)
	if err != nil {
		return worldGlassError(c, err)
	}
	c.Set("Cache-Control", "no-store")
	return c.JSON(result)
}

func (h glassHandlers) broadcast(worldID string, revision uint64) {
	ctx := &ChatContext{UserId2ConnInfo: userId2ConnInfoGlobal}
	ctx.BroadcastEventInWorld(worldID, &protocol.Event{Type: h.event, WorldGlass: &protocol.WorldGlassEventPayload{WorldID: worldID, Revision: revision}})
}

func (h glassHandlers) save(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.SendStatus(fiber.StatusUnauthorized)
	}
	var body service.WorldGlassPresetInput
	if err := c.BodyParser(&body); err != nil {
		return worldGlassError(c, service.ErrWorldGlassInvalid)
	}
	preset, revision, err := h.Save(c.Params("worldId"), user.ID, c.Params("presetId"), body)
	if err != nil {
		return worldGlassError(c, err)
	}
	h.broadcast(c.Params("worldId"), revision)
	return c.JSON(fiber.Map{"preset": preset, "revision": revision})
}

func (h glassHandlers) mutation(action string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		user := getCurUser(c)
		if user == nil {
			return c.SendStatus(fiber.StatusUnauthorized)
		}
		worldID := c.Params("worldId")
		var revision uint64
		var err error
		switch action {
		case "preset-delete":
			revision, err = h.Delete(worldID, user.ID, c.Params("presetId"))
		case "disable":
			revision, err = h.Disable(worldID, user.ID)
		case "activate":
			var body struct {
				PresetID string `json:"presetId"`
			}
			if err := c.BodyParser(&body); err != nil || body.PresetID == "" {
				return worldGlassError(c, service.ErrWorldGlassInvalid)
			}
			revision, err = h.Activate(worldID, user.ID, body.PresetID)
		case "trigger-save":
			var body service.WorldGlassTriggerInput
			if err := c.BodyParser(&body); err != nil {
				return worldGlassError(c, service.ErrWorldGlassInvalid)
			}
			revision, err = service.WorldGlassTriggerUpsert(worldID, user.ID, c.Params("triggerId"), body)
		case "trigger-delete":
			revision, err = service.WorldGlassTriggerDelete(worldID, user.ID, c.Params("triggerId"))
		case "channel-triggers-replace":
			var body struct {
				ChannelIDs []string `json:"channelIds"`
				Enabled    *bool    `json:"enabled"`
			}
			if err := c.BodyParser(&body); err != nil || body.ChannelIDs == nil || body.Enabled == nil {
				return worldGlassError(c, service.ErrWorldGlassInvalid)
			}
			revision, err = h.ReplaceChannels(worldID, user.ID, c.Params("presetId"), body.ChannelIDs, *body.Enabled)
		}
		if err != nil {
			return worldGlassError(c, err)
		}
		h.broadcast(worldID, revision)
		return c.JSON(fiber.Map{"revision": revision})
	}
}
