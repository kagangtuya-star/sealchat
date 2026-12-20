package api

import (
	"errors"
	"strconv"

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
	group.Post("/scene-overlay/media", func(c *fiber.Ctx) error { return uploadSceneMedia(c, true) })
	group.Get("/scene-overlay/media/:id", particleMediaContent)
	particles := glassHandlers{service.Particles, protocol.EventWorldParticleEffectsUpdated}
	particles.bind(group, "/worlds/:worldId/particle-effects", "/worlds/:worldId/particle-effects/presets")
	bg := glassHandlers{service.GlassBackground, protocol.EventWorldGlassBackgroundUpdated}
	fg := glassHandlers{service.GlassForeground, protocol.EventWorldGlassForegroundUpdated}
	bg.bind(group, "/worlds/:worldId/glass-background", "/worlds/:worldId/glass-presets")
	fg.bind(group, "/worlds/:worldId/glass-foreground", "/worlds/:worldId/glass-foreground/presets")
	group.Post("/worlds/:worldId/glass-triggers", bg.mutation("trigger-save"))
	group.Patch("/worlds/:worldId/glass-triggers/:triggerId", bg.mutation("trigger-save"))
	group.Delete("/worlds/:worldId/glass-triggers/:triggerId", bg.mutation("trigger-delete"))
}

func uploadGlassForeground(c *fiber.Ctx) error {
	return uploadSceneMedia(c, false)
}

func particleMediaContent(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.SendStatus(401)
	}
	c.Set("Cache-Control", "private, no-store")
	att, err := service.ParticleAssetForUser(c.Params("id"), user.ID)
	if err != nil {
		return worldGlassError(c, err)
	}
	reader, err := service.OpenAttachmentRead(c.Context(), att)
	if err != nil {
		return c.SendStatus(404)
	}
	c.Set("X-Content-Type-Options", "nosniff")
	c.Set("Content-Type", att.MimeType)
	return c.SendStream(reader, int(att.Size))
}

func uploadSceneMedia(c *fiber.Ctx, particles bool) error {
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
	upload, scope := service.UploadGlassForeground, channelID
	if particles {
		upload, scope = service.UploadParticleMedia, c.Query("worldId")
	}
	media, err := upload(c.Context(), user.ID, scope, src, limit)
	switch {
	case errors.Is(err, service.ErrWorldGlassDenied), errors.Is(err, service.ErrWorldNotFound):
		return worldGlassError(c, err)
	case errors.Is(err, service.ErrForegroundBusy):
		return c.Status(429).JSON(fiber.Map{"message": "前景处理繁忙，请稍后重试"})
	case errors.Is(err, service.ErrForegroundProcessor):
		return c.Status(503).JSON(fiber.Map{"message": "处理动态素材需要服务器配置 FFmpeg 和 FFprobe"})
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
	group.Put(base+"/off-channels", h.mutation("off-channels"))
	group.Post(base+"/activate", h.mutation("activate"))
	group.Post(base+"/disable", h.mutation("disable"))
}

func worldGlassError(c *fiber.Ctx, err error) error {
	status, message := fiber.StatusInternalServerError, "世界玻璃背景操作失败"
	switch {
	case errors.Is(err, service.ErrParticleConflict):
		status, message = fiber.StatusConflict, "世界预设已更新，请重新打开后再保存"
	case errors.Is(err, service.ErrWorldGlassDenied):
		status, message = fiber.StatusForbidden, "需要世界 owner/admin 权限或世界访问权限"
	case errors.Is(err, service.ErrWorldNotFound), errors.Is(err, gorm.ErrRecordNotFound):
		status, message = fiber.StatusNotFound, "世界、预设或规则不存在"
	case errors.Is(err, service.ErrWorldGlassLimit):
		status, message = fiber.StatusConflict, "每个世界每类最多 20 个预设"
	case errors.Is(err, service.ErrWorldGlassInvalid):
		status, message = fiber.StatusBadRequest, "预设参数、素材或频道规则无效"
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
	ctx := service.WorldGlassTriggerContext{WorldID: worldID, ChannelID: c.Query("channelId")}
	include := h.event == protocol.EventWorldGlassForegroundUpdated && c.Query("include") == "particles"
	particleAccess := true
	if (include || h.event == protocol.EventWorldParticleEffectsUpdated) && !canManage && ctx.ChannelID != "" {
		particleAccess = service.CanReadChannelByUserId(user.ID, ctx.ChannelID)
	}
	if !particleAccess && !include {
		return worldGlassError(c, service.ErrWorldGlassDenied)
	}
	state, err := h.Resolve(ctx)
	if err != nil {
		return worldGlassError(c, err)
	}
	state.CanManage = canManage
	c.Set("Cache-Control", "no-store")
	if include && particleAccess {
		particles, err := service.Particles.Resolve(ctx)
		if err == nil {
			particles.CanManage = canManage
			return c.JSON(struct {
				*service.WorldGlassEffectiveState
				Particles *service.WorldGlassEffectiveState `json:"particles"`
			}{state, particles})
		}
	}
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
	payload := &protocol.WorldGlassEventPayload{WorldID: worldID, Revision: revision}
	event := &protocol.Event{Type: h.event}
	if h.event == protocol.EventWorldParticleEffectsUpdated {
		event.WorldParticleEffects = payload
	} else {
		event.WorldGlass = payload
	}
	ctx.BroadcastEventInWorld(worldID, event)
}

func (h glassHandlers) writer(c *fiber.Ctx) (service.GlassLayer, error) {
	if h.event != protocol.EventWorldParticleEffectsUpdated {
		return h.GlassLayer, nil
	}
	revision, err := strconv.ParseUint(c.Query("expectedRevision"), 10, 64)
	if err != nil {
		return h.GlassLayer, service.ErrWorldGlassInvalid
	}
	return h.WithRevision(revision), nil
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
	layer, err := h.writer(c)
	if err != nil {
		return worldGlassError(c, err)
	}
	preset, revision, err := layer.Save(c.Params("worldId"), user.ID, c.Params("presetId"), body)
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
		layer, err := h.writer(c)
		if err != nil {
			return worldGlassError(c, err)
		}
		switch action {
		case "preset-delete":
			revision, err = layer.Delete(worldID, user.ID, c.Params("presetId"))
		case "disable":
			revision, err = layer.Disable(worldID, user.ID)
		case "activate":
			var body struct {
				PresetID string `json:"presetId"`
			}
			if err := c.BodyParser(&body); err != nil || body.PresetID == "" {
				return worldGlassError(c, service.ErrWorldGlassInvalid)
			}
			revision, err = layer.Activate(worldID, user.ID, body.PresetID)
		case "trigger-save":
			var body service.WorldGlassTriggerInput
			if err := c.BodyParser(&body); err != nil {
				return worldGlassError(c, service.ErrWorldGlassInvalid)
			}
			revision, err = service.WorldGlassTriggerUpsert(worldID, user.ID, c.Params("triggerId"), body)
		case "trigger-delete":
			revision, err = service.WorldGlassTriggerDelete(worldID, user.ID, c.Params("triggerId"))
		case "channel-triggers-replace", "off-channels":
			var body struct {
				ChannelIDs []string `json:"channelIds"`
				Enabled    *bool    `json:"enabled"`
			}
			if err := c.BodyParser(&body); err != nil || body.ChannelIDs == nil || body.Enabled == nil {
				return worldGlassError(c, service.ErrWorldGlassInvalid)
			}
			if action == "off-channels" {
				revision, err = layer.ReplaceOffChannels(worldID, user.ID, body.ChannelIDs, *body.Enabled)
			} else {
				revision, err = layer.ReplaceChannels(worldID, user.ID, c.Params("presetId"), body.ChannelIDs, *body.Enabled)
			}
		}
		if err != nil {
			return worldGlassError(c, err)
		}
		h.broadcast(worldID, revision)
		return c.JSON(fiber.Map{"revision": revision})
	}
}
