package api

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"

	"sealchat/model"
	"sealchat/service"
)

var assetID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,100}$`)

func assetError(c *fiber.Ctx, err error) error {
	code, _, _ := strings.Cut(err.Error(), ":")
	status := map[string]int{"PERMISSION_DENIED": 403, "CAPABILITY_DENIED": 403, "INVALID_PARAMS": 400,
		"NOT_FOUND": 404, "REVISION_CONFLICT": 409, "PAYLOAD_TOO_LARGE": 413}[code]
	if status == 0 {
		status, code = 500, "INTERNAL_ERROR"
	}
	return c.Status(status).JSON(fiber.Map{"code": code, "message": code})
}

func ChannelAttachmentAction(c *fiber.Ctx) error {
	user := getCurUser(c)
	// A sandboxed form submission must not be authorized by cookies alone.
	if user == nil || strings.TrimSpace(c.Get("Authorization")) == "" {
		return c.SendStatus(401)
	}
	action := c.Params("action")
	capability := map[string]string{"get": "attachments.read", "list": "attachments.read", "uploadImage": "attachments.upload",
		"uploadFile": "attachments.upload", "replace": "attachments.replace", "delete": "attachments.delete"}[action]
	invalid := errors.New("INVALID_PARAMS")
	var req struct {
		ChannelID  string                      `json:"channelId"`
		Scope      model.ChannelExtensionScope `json:"scope"`
		ID         string                      `json:"attachmentId"`
		IfRevision *uint64                     `json:"ifRevision"`
		Cursor     string                      `json:"cursor"`
		Limit      *int                        `json:"limit"`
	}
	if capability == "" || json.Unmarshal([]byte(c.FormValue("request")), &req) != nil ||
		((action == "get" || action == "replace" || action == "delete") && !assetID.MatchString(req.ID)) ||
		(capability == "attachments.upload" && req.ID != "") ||
		(req.IfRevision != nil && (*req.IfRevision == 0 || (action != "delete" && action != "replace"))) ||
		(req.Cursor != "" && !assetID.MatchString(req.Cursor)) || (req.Limit != nil && (*req.Limit < 1 || *req.Limit > 100)) {
		return assetError(c, invalid)
	}
	// SignCheckMiddleware authenticates a user, not a guest/observer socket.
	scope, err := service.ResolveChannelExtensionScope(user.ID, req.ChannelID, req.Scope, capability, false, uiCustomizationPolicy())
	if err != nil {
		return assetError(c, err)
	}
	assets, err := service.NewChannelAssets(scope, user.ID, capability != "attachments.read")
	if err != nil {
		return assetError(c, err)
	}
	switch action {
	case "list":
		limit := 50
		if req.Limit != nil {
			limit = *req.Limit
		}
		items, next, err := assets.List(req.Cursor, limit)
		if err != nil {
			return assetError(c, err)
		}
		return c.JSON(fiber.Map{"items": items, "nextCursor": next})
	case "get":
		info, err := assets.Get(req.ID)
		if err != nil {
			return assetError(c, err)
		}
		return c.JSON(info)
	}
	var file *model.AttachmentModel
	var temp string
	if action != "delete" {
		fh, err := c.FormFile("file")
		if err != nil {
			return assetError(c, invalid)
		}
		file, temp, err = prepareChannelAsset(fh, action == "uploadImage")
		if err != nil {
			return assetError(c, err)
		}
		defer os.Remove(temp)
	}
	info, err := assets.Mutate(c.Context(), req.ID, req.IfRevision, file, temp)
	if err != nil {
		return assetError(c, err)
	}
	if action == "delete" {
		return c.JSON(fiber.Map{"attachmentId": info.AttachmentID, "cleanupPending": info.CleanupPending})
	}
	return c.JSON(info)
}

func prepareChannelAsset(fh *multipart.FileHeader, imageOnly bool) (*model.AttachmentModel, string, error) {
	invalid := errors.New("INVALID_PARAMS")
	limit := int64(16 << 20)
	if appConfig != nil && appConfig.ImageSizeLimit > 0 && appConfig.ImageSizeLimit < limit/1024 {
		limit = appConfig.ImageSizeLimit * 1024
	}
	if fh.Size > limit {
		return nil, "", errors.New("PAYLOAD_TOO_LARGE")
	}
	if fh.Size < 1 || len(fh.Filename) > 255 || strings.ContainsAny(fh.Filename, "/\\\x00\r\n") {
		return nil, "", invalid
	}
	src, err := fh.Open()
	if err != nil {
		return nil, "", err
	}
	defer src.Close()
	data, err := io.ReadAll(io.LimitReader(src, limit+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(data)) != fh.Size {
		return nil, "", invalid
	}
	mime := fh.Header.Get("Content-Type")
	switch mime {
	case "image/png", "image/jpeg", "image/webp", "image/gif":
		if http.DetectContentType(data) != mime {
			return nil, "", invalid
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || cfg.Width < 1 || cfg.Height < 1 || int64(cfg.Width)*int64(cfg.Height) > 64<<20 {
			return nil, "", invalid
		}
	case "application/json", "text/plain":
		if imageOnly || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 || (mime == "application/json" && !json.Valid(data)) {
			return nil, "", invalid
		}
	default:
		return nil, "", invalid
	}
	tmp, err := os.CreateTemp("", "sealchat-channel-*")
	if err != nil {
		return nil, "", err
	}
	hash, size, err := copyWithHash(tmp, bytes.NewReader(data))
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(tmp.Name())
		return nil, "", err
	}
	animated := mime == "image/gif" || (mime == "image/webp" && bytes.Contains(data, []byte("ANIM"))) ||
		(mime == "image/png" && hasAPNGControl(bytes.NewReader(data)))
	return &model.AttachmentModel{Filename: fh.Filename, Hash: hash, Size: size, MimeType: mime, IsAnimated: animated}, tmp.Name(), nil
}

// APNG requires acTL before the first IDAT. Skip chunk contents and CRCs.
func hasAPNGControl(r io.Reader) bool {
	var header [8]byte
	if _, err := io.ReadFull(r, header[:]); err != nil || string(header[:]) != "\x89PNG\r\n\x1a\n" {
		return false
	}
	for {
		if _, err := io.ReadFull(r, header[:]); err != nil {
			return false
		}
		switch string(header[4:]) {
		case "acTL":
			return true
		case "IDAT", "IEND":
			return false
		}
		if _, err := io.CopyN(io.Discard, r, int64(binary.BigEndian.Uint32(header[:4]))+4); err != nil {
			return false
		}
	}
}
