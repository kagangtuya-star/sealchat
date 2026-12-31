package api

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"

	"sealchat/model"
	"sealchat/service"
	"sealchat/service/storage"
)

const publicReplayS3PresignTTL = 60 * time.Second

func BindWorldTheaterReplayRoutes(router fiber.Router) {
	base := "/worlds/:worldId/theater-replay"
	router.Get(base, TheaterReplayOverviewGet)
	router.Post(base+"/channels/:channelId/record", TheaterReplayRecordPost)
	router.Patch(base+"/share", TheaterReplaySharePatch)
	router.Delete(base, TheaterReplayArchiveDelete)
	router.Get(base+"/takes/:takeId/beats", TheaterReplayTakeBeatsGet)
	router.Get(base+"/takes/:takeId/locate", TheaterReplayTakeLocateGet)
	router.Get(base+"/takes/:takeId/assets/board/:id", func(c *fiber.Ctx) error {
		user := getCurUser(c)
		if user == nil {
			return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
		}
		att, err := service.ResolveReplayBoardImage(user.ID, c.Params("worldId"), c.Params("takeId"), c.Params("id"))
		if err != nil {
			return theaterReplayErrorResponse(c, err)
		}
		return servePublicReplayAttachment(c, att)
	})
}

func BindPublicTheaterReplayRoutes(router fiber.Router) {
	pub := router.Group("/public/theater-replay", func(c *fiber.Ctx) error {
		c.Set("X-Content-Type-Options", "nosniff")
		c.Set("Referrer-Policy", "no-referrer")
		return c.Next()
	})
	pub.Get("/:slug", TheaterReplayPublicManifestGet)
	pub.Get("/:slug/takes/:takeId/beats", TheaterReplayPublicTakeBeatsGet)
	pub.Get("/:slug/takes/:takeId/locate", TheaterReplayPublicTakeLocateGet)
	pub.Get("/:slug/assets/:kind/:id", TheaterReplayPublicAssetGet)
}

func theaterReplayErrorResponse(c *fiber.Ctx, err error) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	switch {
	case errors.Is(err, service.ErrWorldPermission),
		errors.Is(err, service.ErrTheaterReplayAssetForbidden):
		return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": "forbidden", "message": "无权执行此操作"})
	case errors.Is(err, service.ErrTheaterReplayNotFound):
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "not_found", "message": "回访档案或分段不存在"})
	case errors.Is(err, service.ErrTheaterReplayInvalidAction),
		errors.Is(err, service.ErrTheaterReplayInvalidChannel),
		errors.Is(err, service.ErrTheaterReplayInvalidCursor),
		errors.Is(err, service.ErrTheaterReplayInvalidSlug),
		errors.Is(err, service.ErrTheaterReplayInvalidAssetKind):
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "bad_request", "message": err.Error()})
	case errors.Is(err, service.ErrTheaterReplaySlugConflict):
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "slug_conflict", "message": err.Error()})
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
		Enabled   *bool   `json:"enabled"`
		ResetSlug bool    `json:"resetSlug"`
		Slug      *string `json:"slug"`
	}
	if err := c.BodyParser(&body); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "bad_request", "message": "请求体无效"})
	}
	status, err := service.UpdateTheaterReplayShare(user.ID, strings.TrimSpace(c.Params("worldId")), body.Enabled, body.ResetSlug, body.Slug)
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

func TheaterReplayPublicManifestGet(c *fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	manifest, err := service.GetPublicTheaterReplayManifest(strings.TrimSpace(c.Params("slug")))
	if err != nil {
		return theaterReplayErrorResponse(c, err)
	}
	return c.JSON(manifest)
}

func TheaterReplayPublicTakeBeatsGet(c *fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	slug := strings.TrimSpace(c.Params("slug"))
	if err := service.ValidatePublicTheaterReplaySlug(slug); err != nil {
		return theaterReplayErrorResponse(c, err)
	}
	limit := 0
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "bad_request", "message": "limit 参数无效"})
		}
		limit = n
	}
	page, err := service.GetPublicTheaterReplayBeats(
		slug,
		strings.TrimSpace(c.Params("takeId")),
		strings.TrimSpace(c.Query("cursor")),
		limit,
	)
	if err != nil {
		return theaterReplayErrorResponse(c, err)
	}
	return c.JSON(page)
}

func TheaterReplayPublicTakeLocateGet(c *fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	slug := strings.TrimSpace(c.Params("slug"))
	if err := service.ValidatePublicTheaterReplaySlug(slug); err != nil {
		return theaterReplayErrorResponse(c, err)
	}
	messageID := strings.TrimSpace(c.Query("messageId"))
	if messageID == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "bad_request", "message": "messageId 必填"})
	}
	result, err := service.LocatePublicTheaterReplayMessage(
		slug,
		strings.TrimSpace(c.Params("takeId")),
		messageID,
	)
	if err != nil {
		return theaterReplayErrorResponse(c, err)
	}
	return c.JSON(result)
}

func TheaterReplayPublicAssetGet(c *fiber.Ctx) error {
	slug := strings.TrimSpace(c.Params("slug"))
	if err := service.ValidatePublicTheaterReplaySlug(slug); err != nil {
		return theaterReplayErrorResponse(c, err)
	}
	kind := strings.ToLower(strings.TrimSpace(c.Params("kind")))
	assetID := strings.TrimSpace(c.Params("id"))

	switch kind {
	case "glass", "board", "particle":
		att, err := service.ResolvePublicReplayPresentationAsset(slug, kind, assetID)
		if err != nil {
			return theaterReplayErrorResponse(c, err)
		}
		return servePublicReplayAttachment(c, att)
	case "theater_resource":
		content, err := service.ResolvePublicTheaterReplayTheaterResource(c.Context(), slug, assetID, strings.TrimSpace(c.Query("variant")))
		if err != nil {
			return theaterReplayErrorResponse(c, err)
		}
		if content.Attachment != nil && content.Attachment.StorageType == model.StorageS3 {
			if manager := service.GetStorageManager(); manager != nil && strings.TrimSpace(content.Attachment.ObjectKey) != "" {
				if target := manager.ResolveReadURLWithTTL(c.Context(), storage.BackendS3, content.Attachment.ObjectKey, publicReplayS3PresignTTL); target != "" {
					c.Set(fiber.HeaderCacheControl, "no-store")
					return c.Redirect(target, fiber.StatusFound)
				}
			}
			return theaterReplayErrorResponse(c, service.ErrTheaterReplayNotFound)
		}
		contentHash := content.Resource.ContentHash
		if content.Variant != nil && content.Variant.ContentHash != "" {
			contentHash = content.Variant.ContentHash
		}
		etag := `"` + contentHash + `"`
		c.Set(fiber.HeaderCacheControl, "private, no-cache")
		if contentHash != "" && matchETag(c.Get(fiber.HeaderIfNoneMatch), etag) {
			c.Set(fiber.HeaderETag, etag)
			return c.SendStatus(fiber.StatusNotModified)
		}
		return serveTheaterResourceContent(c, theaterRequestID(c), content)

	case "audio_asset":
		asset, err := service.ResolvePublicTheaterReplayAudioAsset(slug, assetID)
		if err != nil {
			return theaterReplayErrorResponse(c, err)
		}
		return servePublicReplayAudioAsset(c, asset)

	case "attachment":
		att, err := service.ResolvePublicTheaterReplayAttachment(slug, assetID)
		if err != nil {
			return theaterReplayErrorResponse(c, err)
		}
		return servePublicReplayAttachment(c, att)

	case "tts":
		att, err := service.ResolvePublicTheaterReplayTTSAttachment(slug, assetID)
		if err != nil {
			return theaterReplayErrorResponse(c, err)
		}
		return servePublicReplayTTS(c, att)

	default:
		return theaterReplayErrorResponse(c, service.ErrTheaterReplayInvalidAssetKind)
	}
}

func servePublicReplayAudioAsset(c *fiber.Ctx, asset *model.AudioAsset) error {
	variantLabel := strings.TrimSpace(c.Query("variant"))
	variant := service.AudioVariantFor(asset, variantLabel)
	c.Set(fiber.HeaderCacheControl, "private, no-cache")
	if variant.StorageType == model.StorageS3 {
		target := strings.TrimSpace(variant.ObjectKey)
		if manager := service.GetStorageManager(); manager != nil && target != "" && !strings.HasPrefix(strings.ToLower(target), "http") {
			resolved := manager.ResolveReadURLWithTTL(c.Context(), storage.BackendS3, variant.ObjectKey, publicReplayS3PresignTTL)
			if resolved != "" {
				target = resolved
			}
		}
		if target == "" || !strings.HasPrefix(strings.ToLower(target), "http") {
			return theaterReplayErrorResponse(c, service.ErrTheaterReplayNotFound)
		}
		if err := service.AudioTouchAssetAccess(asset.ID); err != nil {
			log.Printf("[theater-replay] update audio access stats failed for %s: %v", asset.ID, err)
		}
		c.Set(fiber.HeaderCacheControl, "no-store")
		return c.Redirect(target, fiber.StatusTemporaryRedirect)
	}
	file, info, resolved, err := service.AudioOpenLocalVariant(asset, variantLabel)
	if err != nil {
		return theaterReplayErrorResponse(c, service.ErrTheaterReplayNotFound)
	}
	if resolved.ObjectKey != "" {
		variant = resolved
	}
	if err := service.AudioTouchAssetAccess(asset.ID); err != nil {
		log.Printf("[theater-replay] update audio access stats failed for %s: %v", asset.ID, err)
	}
	contentType := guessContentType(variant.ObjectKey)
	c.Set("X-Asset-Bitrate", strconv.Itoa(variant.BitrateKbps))
	c.Set("X-Asset-Duration", fmt.Sprintf("%.3f", variant.Duration))
	c.Set("X-Asset-Size", strconv.FormatInt(variant.Size, 10))
	return streamFileWithRange(c, file, info.Size(), contentType)
}

func servePublicReplayAttachment(c *fiber.Ctx, att *model.AttachmentModel) error {
	if att.StorageType == model.StorageS3 && c.Query("proxy") != "1" {
		if manager := service.GetStorageManager(); manager != nil && strings.TrimSpace(att.ObjectKey) != "" {
			if target := manager.ResolveReadURLWithTTL(c.Context(), storage.BackendS3, att.ObjectKey, publicReplayS3PresignTTL); target != "" {
				c.Set(fiber.HeaderCacheControl, "no-store")
				return c.Redirect(target, fiber.StatusTemporaryRedirect)
			}
		}
		return theaterReplayErrorResponse(c, service.ErrTheaterReplayNotFound)
	}
	var err error
	if c.Query("proxy") == "1" && att.StorageType == model.StorageS3 {
		err = serveAttachmentProxy(c, att)
	} else {
		err = serveAttachmentRecord(c, att)
	}
	// Public replay attachments must revalidate so message revocation/deletion takes effect immediately.
	if err == nil && c.Response().StatusCode() < fiber.StatusBadRequest {
		c.Set(fiber.HeaderCacheControl, "private, no-cache")
		c.Response().Header.Del("Expires")
	} else {
		c.Set(fiber.HeaderCacheControl, "no-store")
		for _, header := range []string{"Expires", "ETag", "Last-Modified"} {
			c.Response().Header.Del(header)
		}
	}
	return err
}

// servePublicReplayTTS streams TTS audio without exposing local filesystem paths on missing files.
func servePublicReplayTTS(c *fiber.Ctx, att *model.AttachmentModel) error {
	if att == nil {
		return theaterReplayErrorResponse(c, service.ErrTheaterReplayNotFound)
	}
	if att.StorageType == model.StorageS3 {
		reader, err := service.TTSOpenResource(c.UserContext(), att)
		if err != nil {
			return theaterReplayErrorResponse(c, service.ErrTheaterReplayNotFound)
		}
		c.Set(fiber.HeaderCacheControl, "private, no-store")
		c.Set("X-Content-Type-Options", "nosniff")
		c.Set(fiber.HeaderContentType, att.MimeType)
		c.Context().SetBodyStreamWriter(func(w *bufio.Writer) {
			defer reader.Close()
			_, _ = io.Copy(w, reader)
		})
		return nil
	}
	path, err := service.TTSResourcePath(att)
	if err != nil {
		return theaterReplayErrorResponse(c, service.ErrTheaterReplayNotFound)
	}
	file, err := os.Open(path)
	if err != nil {
		return theaterReplayErrorResponse(c, service.ErrTheaterReplayNotFound)
	}
	info, err := file.Stat()
	if err != nil || info.IsDir() {
		_ = file.Close()
		return theaterReplayErrorResponse(c, service.ErrTheaterReplayNotFound)
	}
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	c.Set("X-Content-Type-Options", "nosniff")
	c.Set("Accept-Ranges", "bytes")
	if c.Get(fiber.HeaderRange) != "" {
		return streamFileWithRange(c, file, info.Size(), att.MimeType)
	}
	c.Set(fiber.HeaderContentType, att.MimeType)
	c.Set(fiber.HeaderContentLength, strconv.FormatInt(info.Size(), 10))
	c.Context().SetBodyStreamWriter(func(w *bufio.Writer) {
		defer file.Close()
		_, _ = w.ReadFrom(file)
	})
	return nil
}
