package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"

	"github.com/gofiber/fiber/v2"

	"sealchat/service"
)

// Bounds concurrent server-side thumbnail downloads from the S3 library.
var theaterS3LibraryThumbSlots = make(chan struct{}, 3)

func setTheaterS3LibraryNoStore(c *fiber.Ctx) {
	c.Set(fiber.HeaderCacheControl, "no-store, no-cache, must-revalidate, max-age=0")
	c.Set(fiber.HeaderPragma, "no-cache")
}

func TheaterS3LibrarySettingsGet(c *fiber.Ctx) error {
	requestID := theaterRequestID(c)
	setTheaterS3LibraryNoStore(c)
	user := getCurUser(c)
	settings, err := service.GetTheaterS3LibrarySettings(user.ID, c.Params("worldId"), c.Params("channelId"))
	if err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	return c.JSON(fiber.Map{"ok": true, "requestId": requestID, "settings": settings})
}

func TheaterS3LibraryList(c *fiber.Ctx) error {
	requestID := theaterRequestID(c)
	setTheaterS3LibraryNoStore(c)
	user := getCurUser(c)
	result, err := service.ListTheaterS3Library(user.ID, c.Params("worldId"), c.Params("channelId"), c.Query("prefix"), c.Query("cursor"), c.QueryInt("limit", 200))
	if err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	return c.JSON(fiber.Map{"ok": true, "requestId": requestID, "result": result})
}

// TheaterS3LibraryThumbnail serves a cached still WebP of an image object.
// Only the server downloads the original; videos have no server thumbnail.
func TheaterS3LibraryThumbnail(c *fiber.Ctx) error {
	requestID := theaterRequestID(c)
	user := getCurUser(c)
	object, err := service.ResolveTheaterS3LibraryObject(user.ID, c.Params("worldId"), c.Params("channelId"), c.Query("path"))
	if err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	unavailable := &service.TheaterError{Code: service.TheaterErrorResourceThumbnailUnavailable, Message: "没有可用缩略图", HTTPStatus: fiber.StatusNotFound}
	limits := service.TheaterS3LibraryThumbnailSourceLimit()
	if object.Kind != "image" || object.Size <= 0 || object.Size > limits {
		return theaterErrorResponse(c, requestID, unavailable)
	}
	size := thumbnailSizeFromQuery(c)
	digest := sha256.Sum256([]byte(object.SourceID + "\x00" + object.Key + "\x00" + object.ETag))
	cacheKey := "s3lib_" + hex.EncodeToString(digest[:16])
	thumbPath := getThumbCachePath(cacheKey, size)
	if _, statErr := os.Stat(thumbPath); statErr != nil {
		_, genErr, _ := thumbGeneration.Do(thumbPath, func() (any, error) {
			if _, err := os.Stat(thumbPath); err == nil {
				return nil, nil
			}
			select {
			case theaterS3LibraryThumbSlots <- struct{}{}:
				defer func() { <-theaterS3LibraryThumbSlots }()
			case <-c.Context().Done():
				return nil, context.Canceled
			}
			temp, err := os.CreateTemp(filepath.Dir(thumbPath), ".s3lib-src-*")
			if err != nil {
				return nil, err
			}
			sourcePath := temp.Name()
			_ = temp.Close()
			defer os.Remove(sourcePath)
			if err := object.DownloadTo(context.Background(), sourcePath, limits); err != nil {
				return nil, err
			}
			return nil, generateThumbnail(sourcePath, thumbPath, size)
		})
		if genErr != nil {
			if theaterErr, ok := genErr.(*service.TheaterError); ok && theaterErr.Code != service.TheaterErrorResourceLimitExceeded {
				return theaterErrorResponse(c, requestID, theaterErr)
			}
			return theaterErrorResponse(c, requestID, unavailable)
		}
	}
	// Keyed by ETag in the URL, so a private cache entry cannot go stale.
	c.Set(fiber.HeaderCacheControl, "private, max-age=86400")
	c.Set(fiber.HeaderContentType, "image/webp")
	c.Set("X-Content-Type-Options", "nosniff")
	return c.SendFile(thumbPath)
}

func TheaterS3LibraryPreviewURL(c *fiber.Ctx) error {
	requestID := theaterRequestID(c)
	setTheaterS3LibraryNoStore(c)
	user := getCurUser(c)
	var body struct {
		Path string `json:"path"`
	}
	if err := decodeTheaterBody(c, &body, 16<<10); err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	target, err := service.TheaterS3LibraryPreviewURL(user.ID, c.Params("worldId"), c.Params("channelId"), body.Path)
	if err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	return c.JSON(fiber.Map{"ok": true, "requestId": requestID, "url": target})
}

func TheaterS3LibraryUpload(c *fiber.Ctx) error {
	requestID := theaterRequestID(c)
	user := getCurUser(c)
	fileHeader, err := c.FormFile("file")
	if err != nil {
		return theaterErrorResponse(c, requestID, service.NewTheaterPayloadErrorForAPI("file 必填"))
	}
	item, err := service.UploadTheaterS3LibraryFile(user.ID, c.Params("worldId"), c.Params("channelId"), c.FormValue("prefix"), fileHeader)
	if err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"ok": true, "requestId": requestID, "item": item})
}

func TheaterS3LibraryFolderCreate(c *fiber.Ctx) error {
	requestID := theaterRequestID(c)
	user := getCurUser(c)
	var body struct {
		Parent string `json:"parent"`
		Name   string `json:"name"`
	}
	if err := decodeTheaterBody(c, &body, 16<<10); err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	folder, err := service.CreateTheaterS3LibraryFolder(user.ID, c.Params("worldId"), c.Params("channelId"), body.Parent, body.Name)
	if err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"ok": true, "requestId": requestID, "folder": folder})
}

func TheaterS3LibraryRename(c *fiber.Ctx) error {
	requestID := theaterRequestID(c)
	user := getCurUser(c)
	var body struct {
		Path   string `json:"path"`
		Folder bool   `json:"folder"`
		Name   string `json:"name"`
	}
	if err := decodeTheaterBody(c, &body, 16<<10); err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	if err := service.RenameTheaterS3LibraryItem(user.ID, c.Params("worldId"), c.Params("channelId"), body.Path, body.Folder, body.Name); err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	return c.JSON(fiber.Map{"ok": true, "requestId": requestID})
}

func TheaterS3LibraryMove(c *fiber.Ctx) error {
	requestID := theaterRequestID(c)
	user := getCurUser(c)
	var body struct {
		Items        []service.TheaterS3LibraryItemRef `json:"items"`
		TargetPrefix string                            `json:"targetPrefix"`
	}
	if err := decodeTheaterBody(c, &body, 256<<10); err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	if err := service.MoveTheaterS3LibraryItems(user.ID, c.Params("worldId"), c.Params("channelId"), body.Items, body.TargetPrefix); err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	return c.JSON(fiber.Map{"ok": true, "requestId": requestID})
}

func TheaterS3LibraryDelete(c *fiber.Ctx) error {
	requestID := theaterRequestID(c)
	user := getCurUser(c)
	var body struct {
		Items []service.TheaterS3LibraryItemRef `json:"items"`
	}
	if err := decodeTheaterBody(c, &body, 256<<10); err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	if err := service.DeleteTheaterS3LibraryItems(user.ID, c.Params("worldId"), c.Params("channelId"), body.Items); err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	return c.JSON(fiber.Map{"ok": true, "requestId": requestID})
}

// TheaterS3LibraryImport is the server-side counterpart of a resource upload:
// the object streams from S3 into the existing resource pipeline.
func TheaterS3LibraryImport(c *fiber.Ctx) error {
	requestID := theaterRequestID(c)
	user := getCurUser(c)
	var body struct {
		Path              string `json:"path"`
		ClientResourceID  string `json:"clientResourceId"`
		MediaKind         string `json:"mediaKind"`
		ProcessingProfile string `json:"processingProfile"`
		TargetObjectID    string `json:"targetObjectId"`
	}
	if err := decodeTheaterBody(c, &body, 16<<10); err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	result, err := service.ImportTheaterS3LibraryResource(c.Context(), user.ID, c.Params("worldId"), c.Params("channelId"), service.TheaterS3LibraryImportInput{
		Path: body.Path, ClientResourceID: body.ClientResourceID, MediaKind: body.MediaKind,
		ProcessingProfile: body.ProcessingProfile, TargetObjectID: body.TargetObjectID,
	})
	if err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	status := fiber.StatusAccepted
	if result.Deduplicated && result.Resource.Status == "ready" {
		status = fiber.StatusOK
	}
	return c.Status(status).JSON(fiber.Map{"ok": true, "requestId": requestID, "resource": result.Resource, "deduplicated": result.Deduplicated})
}

func TheaterAppearanceAssetImportS3(c *fiber.Ctx) error {
	requestID := theaterRequestID(c)
	user := getCurUser(c)
	if user == nil {
		return theaterErrorResponse(c, requestID, &service.TheaterError{Code: service.TheaterErrorAuthRequired, Message: "未登录", HTTPStatus: fiber.StatusUnauthorized})
	}
	var body struct {
		Path         string `json:"path"`
		Purpose      string `json:"purpose"`
		IdentityID   string `json:"identityId"`
		VariantID    string `json:"variantId"`
		TargetUserID string `json:"targetUserId"`
	}
	if err := decodeTheaterBody(c, &body, 16<<10); err != nil {
		return theaterErrorResponse(c, requestID, err)
	}
	asset, err := service.ImportTheaterS3LibraryAppearanceAsset(c.Context(), user.ID, strings.TrimSpace(c.Params("channelId")), service.TheaterS3LibraryAppearanceImportInput{
		Path: body.Path, Purpose: body.Purpose, IdentityID: body.IdentityID, VariantID: body.VariantID, TargetUserID: body.TargetUserID,
	})
	if err != nil {
		return theaterAppearanceAssetErrorResponse(c, requestID, err)
	}
	return c.Status(fiber.StatusAccepted).JSON(fiber.Map{"ok": true, "requestId": requestID, "asset": asset})
}
