package api

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/gofiber/fiber/v2"

	"sealchat/model"
	"sealchat/protocol"
	"sealchat/service"
)

func viewerPresentation(c *fiber.Ctx) error {
	c.Set("Cache-Control", "private, no-store")
	c.Set("X-Content-Type-Options", "nosniff")
	var channel *model.ChannelModel
	var err error
	if c.Get("X-Observer-Slug") != "" || c.Query("ob_slug") != "" {
		var status int
		_, channel, status, _ = resolveObserverEmbedChannel(c)
		if status != 0 {
			return c.SendStatus(status)
		}
	} else {
		channel, err = service.CanGuestAccessChannel(c.Params("channelId"))
		if err != nil || channel.WorldID == "" || channel.Status != model.ChannelStatusActive {
			return c.SendStatus(fiber.StatusForbidden)
		}
	}
	var asset *model.AttachmentModel
	if execution := c.Params("execution"); execution != "" {
		effect, err := service.ViewerPresentationEffect(channel, execution)
		if err != nil {
			return c.SendStatus(fiber.StatusNotFound)
		}
		if c.Params("id") == "" {
			return c.JSON(effect)
		}
		asset, _ = effect.Media(c.Context(), channel.WorldID, c.Params("id"))
	} else if kind := c.Params("kind"); kind != "" {
		asset, _ = service.ViewerPresentationAsset(channel, kind, c.Params("id"))
	} else {
		scene, err := service.ViewerPresentation(channel)
		if err != nil {
			return c.SendStatus(fiber.StatusInternalServerError)
		}
		return c.JSON(scene)
	}
	if asset == nil || (!strings.HasPrefix(asset.MimeType, "image/") && !strings.HasPrefix(asset.MimeType, "video/")) {
		return c.SendStatus(fiber.StatusNotFound)
	}
	reader, err := service.OpenAttachmentRead(c.Context(), asset)
	if err != nil {
		return c.SendStatus(fiber.StatusNotFound)
	}
	c.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	c.Set("Content-Type", asset.MimeType)
	return c.SendStream(reader, int(asset.Size))
}

func worldPresentationGet(c *fiber.Ctx) error {
	worldID := c.Params("worldId")
	user := getCurUser(c)
	if user == nil || !service.IsWorldMember(worldID, user.ID) {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"message": "无权访问世界演出"})
	}
	settings, err := service.ReadWorldPresentation(worldID)
	if err != nil {
		return wrapError(c, err, "获取世界演出配置失败")
	}
	c.Set("Cache-Control", "no-store")
	return c.JSON(settings)
}

func worldPresentationSceneGet(c *fiber.Ctx) error {
	user := getCurUser(c)
	if user == nil {
		return c.SendStatus(fiber.StatusForbidden)
	}
	read := service.ReadPresentationScene
	switch c.Query("scope") {
	case "", "channel":
	case "world":
		read = service.ReadWorldScene
	default:
		return c.SendStatus(fiber.StatusBadRequest)
	}
	scene, err := read(c.Params("worldId"), c.Params("channelId"), user.ID)
	if errors.Is(err, service.ErrWorldPermission) {
		return c.SendStatus(fiber.StatusForbidden)
	}
	if err != nil {
		return wrapError(c, err, "读取频道演出失败")
	}
	c.Set("Cache-Control", "no-store")
	return c.JSON(scene)
}

func worldPresentationPut(c *fiber.Ctx) error {
	worldID := c.Params("worldId")
	user := getCurUser(c)
	if user == nil {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"message": "无权编辑世界演出"})
	}
	var input struct {
		Config   json.RawMessage `json:"config"`
		Revision string          `json:"revision"`
	}
	if len(c.Body()) > service.WorldPresentationMaxBytes+1024 || c.BodyParser(&input) != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": service.ErrWorldPresentationInvalid.Error()})
	}
	settings, err := service.SaveWorldPresentation(worldID, user.ID, input.Revision, input.Config)
	switch {
	case errors.Is(err, service.ErrWorldPermission):
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"message": "无权编辑世界演出"})
	case errors.Is(err, service.ErrWorldPresentationInvalid):
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": err.Error()})
	case errors.Is(err, service.ErrWorldPresentationConflict), errors.Is(err, service.ErrWorldPresentationOutdated):
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"message": err.Error()})
	case err != nil:
		return wrapError(c, err, "保存世界演出配置失败")
	}
	broadcastEventToWorld(worldID, &protocol.Event{
		Type: protocol.EventWorldPresentationUpdated,
		Argv: &protocol.Argv{Options: map[string]any{"worldId": worldID, "revision": settings.Revision}},
	})
	return c.JSON(settings)
}
