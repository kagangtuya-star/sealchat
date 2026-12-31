package api

import (
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/spf13/afero"
	"modernc.org/libc/limits"

	"sealchat/model"
	"sealchat/service"
)

// 仅有哈希不应让讨论区文件脱离其生命周期。持有原始文件时仍可正常上传。
func quickUploadSource(hash []byte, size int64) (model.AttachmentModel, error) {
	var item model.AttachmentModel
	err := model.OrdinaryAttachments(model.GetDB()).Where("hash = ? AND size = ?", hash, size).
		Where("NOT EXISTS (SELECT 1 FROM channels c WHERE c.id = attachments.channel_id AND c.discussion_parent_id <> '')").
		Limit(1).Find(&item).Error
	return item, err
}

func hideDiscussionStorageLocation(c *fiber.Ctx, item *model.AttachmentModel) {
	if scoped, allowed := checkAttachmentLifecycle(c, item); scoped || !allowed {
		item.ObjectKey, item.ExternalURL = "", ""
	}
}

// UploadQuick 上传前检查哈希，如果文件已存在，则使用快速上传
func UploadQuick(c *fiber.Ctx) error {
	var body struct {
		Hash      string `json:"hash"`
		Size      int64  `json:"size"`
		ChannelID string `json:"channelId"`
	}
	if err := c.BodyParser(&body); err != nil {
		return wrapError(c, err, "提交的数据存在问题")
	}

	hashBytes, err := hex.DecodeString(body.Hash)
	if err != nil {
		return wrapError(c, err, "提交的数据存在问题")
	}

	item, err := quickUploadSource(hashBytes, body.Size)
	if err != nil {
		return wrapError(c, err, "检查附件失败")
	}
	if item.ID == "" {
		return wrapError(c, nil, "此项数据无法进行快速上传")
	}

	tx, newItem := model.AttachmentCreate(&model.AttachmentModel{
		Filename:    item.Filename,
		Size:        item.Size,
		Hash:        hashBytes,
		MimeType:    item.MimeType,
		IsAnimated:  item.IsAnimated,
		ChannelID:   body.ChannelID,
		UserID:      getCurUser(c).ID,
		StorageType: item.StorageType,
		ObjectKey:   item.ObjectKey,
		ExternalURL: item.ExternalURL,
	})
	if tx.Error != nil {
		return wrapError(c, tx.Error, "上传失败，请重试")
	}

	// 特殊值处理
	if body.ChannelID == "user-avatar" {
		user := getCurUser(c)
		user.Avatar = "id:" + newItem.ID
		if err := user.SaveAvatar(); err != nil {
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"message": "头像保存失败，请重试"})
		}
	}

	hideDiscussionStorageLocation(c, newItem)
	return c.JSON(fiber.Map{
		"message": "上传成功",
		"file":    newItem,
		"id":      newItem.ID,
	})
}

func Upload(c *fiber.Ctx) error {
	// 解析表单中的文件
	form, err := c.MultipartForm()
	if err != nil {
		return wrapError(c, err, "上传失败，请重试")
	}
	channelId := getHeader(c, "Channelid") // header中只能首字大写

	// 获取上传的文件切片
	files := form.File["file"]
	filenames := []string{}
	ids := []string{}

	tmpDir := appConfig.Storage.Local.TempDir
	if strings.TrimSpace(tmpDir) == "" {
		tmpDir = "./data/temp/"
	}

	// 遍历每个文件
	for _, file := range files {
		_ = appFs.MkdirAll(tmpDir, 0755)

		tempFile, err := afero.TempFile(appFs, tmpDir, "*.upload")
		if err != nil {
			return wrapError(c, err, "上传失败，请重试")
		}

		limit := appConfig.ImageSizeLimit * 1024
		if limit == 0 {
			limit = limits.INT_MAX
		}
		saveResult, err := SaveMultipartFile(file, tempFile, limit)
		if err != nil {
			return err
		}
		hexString := hex.EncodeToString(saveResult.Hash)
		fn := fmt.Sprintf("%s_%d", hexString, saveResult.Size)
		_ = tempFile.Close()

		location, err := service.PersistAttachmentFile(saveResult.Hash, saveResult.Size, tempFile.Name(), saveResult.MimeType)
		if err != nil {
			return wrapError(c, err, "上传失败，请重试")
		}

		tx, newItem := model.AttachmentCreate(&model.AttachmentModel{
			Filename:    file.Filename,
			Size:        saveResult.Size,
			Hash:        saveResult.Hash,
			MimeType:    saveResult.MimeType,
			IsAnimated:  saveResult.IsAnimated,
			ChannelID:   channelId,
			UserID:      getCurUser(c).ID,
			StorageType: location.StorageType,
			ObjectKey:   location.ObjectKey,
			ExternalURL: location.ExternalURL,
		})
		if tx.Error != nil {
			return wrapError(c, tx.Error, "上传失败，请重试")
		}

		filenames = append(filenames, fn)
		ids = append(ids, newItem.ID)

		// 特殊值处理
		if channelId == "user-avatar" {
			user := getCurUser(c)
			user.Avatar = "id:" + newItem.ID
			if err := user.SaveAvatar(); err != nil {
				return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"message": "头像保存失败，请重试"})
			}
		}
	}

	return c.JSON(fiber.Map{
		"message": "上传成功",
		"files":   filenames,
		"ids":     ids,
	})
}

func AttachmentList(c *fiber.Ctx) error {
	var items []*model.AttachmentModel
	user := getCurUser(c)
	model.ExcludeTTSAttachments(model.GetDB()).Where("user_id = ?", user.ID).Select("id, created_at, hash").Find(&items)

	return c.JSON(fiber.Map{
		"message": "ok",
		"data":    items,
	})
}

func checkAttachmentLifecycle(c *fiber.Ctx, att *model.AttachmentModel) (scoped, allowed bool) {
	scoped, allowed, err := service.DiscussionAttachmentAccess(att)
	if scoped || err != nil {
		c.Set(fiber.HeaderCacheControl, "no-store")
		c.Locals("discussionAttachment", true)
	}
	return scoped, err == nil && allowed
}

// 同一个旧文件名可能由多个附件记录共用，只要仍有有效引用就保留该文件。
func legacyAttachmentAllowed(c *fiber.Ctx, token string) bool {
	q := model.GetDB().Where("object_key = ?", token)
	if attachmentFileTokenPattern.MatchString(token) {
		hash, rawSize, _ := strings.Cut(token, "_")
		b, err := hex.DecodeString(hash)
		size, sizeErr := strconv.ParseInt(rawSize, 10, 64)
		if err != nil || sizeErr != nil {
			return false
		}
		q = q.Or("hash = ? AND size = ?", b, size)
	}
	var matches []model.AttachmentModel
	if err := q.Find(&matches).Error; err != nil {
		return false
	}
	for i := range matches {
		a := &matches[i]
		if !a.IsTTSManaged() && !a.IsScreenManaged() {
			if _, ok := checkAttachmentLifecycle(c, a); ok {
				return true
			}
		}
	}
	return len(matches) == 0
}

func AttachmentGet(c *fiber.Ctx) (responseErr error) {
	proxy := c.Query("proxy") == "1"
	if proxy {
		// Errors must never inherit the immutable attachment cache policy.
		c.Set(fiber.HeaderCacheControl, "no-store")
		defer func() {
			if responseErr != nil || c.Response().StatusCode() >= fiber.StatusBadRequest {
				c.Set(fiber.HeaderCacheControl, "no-store")
				for _, header := range []string{"Expires", "ETag", "Last-Modified"} {
					c.Response().Header.Del(header)
				}
			}
		}()
	}
	attachmentID := c.Params("id")
	if attachmentID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "无效的附件ID",
		})
	}
	var att model.AttachmentModel
	if err := model.GetDB().Where("id = ?", attachmentID).Limit(1).Find(&att).Error; err != nil {
		return wrapError(c, err, "读取附件失败")
	}
	if att.ID == "" {
		if served, err := trySendUploadFile(c, attachmentID); served {
			return err
		}
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"message": "附件不存在",
		})
	}
	if att.IsTTSManaged() || att.IsScreenManaged() {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"message": "附件不存在"})
	}
	scoped, ok := checkAttachmentLifecycle(c, &att)
	if !ok {
		return c.SendStatus(fiber.StatusNotFound)
	}
	if att.IsChannelManaged() {
		c.Set("Cache-Control", "no-store")
		reader, err := service.OpenAttachmentRead(c.Context(), &att)
		if err != nil {
			return c.SendStatus(fiber.StatusNotFound)
		}
		setAttachmentContentType(c, &att)
		return c.SendStream(reader, int(att.Size))
	}
	if (proxy || scoped) && att.StorageType == model.StorageS3 {
		return serveAttachmentProxy(c, &att)
	}
	return serveAttachmentRecord(c, &att)
}

func serveAttachmentProxy(c *fiber.Ctx, att *model.AttachmentModel) error {
	reader, err := service.OpenAttachmentReadCompatible(c.Context(), att)
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"message": "附件文件不存在"})
	}
	setAttachmentCacheHeaders(c, att)
	c.Set(fiber.HeaderContentType, "application/octet-stream")
	setAttachmentContentType(c, att)
	// SendStream transfers ownership to fasthttp, which closes the reader after sending.
	return c.SendStream(reader)
}

func serveAttachmentRecord(c *fiber.Ctx, att *model.AttachmentModel) error {
	if att.IsTTSManaged() || att.IsScreenManaged() {
		return c.SendStatus(fiber.StatusNotFound)
	}
	if att.StorageType == model.StorageS3 {
		if redirected := redirectAttachmentToRemote(c, att); redirected {
			return nil
		}
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"message": "附件文件不存在",
		})
	}

	if strings.TrimSpace(att.ObjectKey) != "" {
		if path, err := service.ResolveLocalAttachmentPath(att.ObjectKey); err == nil {
			if _, err := os.Stat(path); err == nil {
				return serveLocalAttachment(c, path, att)
			}
		}
	}

	filename := fmt.Sprintf("%s_%d", hex.EncodeToString([]byte(att.Hash)), att.Size)
	uploadRoot := appConfig.Storage.Local.UploadDir
	if strings.TrimSpace(uploadRoot) == "" {
		uploadRoot = "./data/upload"
	}
	fullPath := filepath.Join(uploadRoot, filename)
	if _, err := os.Stat(fullPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
				"message": "附件文件不存在",
			})
		}
		return wrapError(c, err, "读取附件失败")
	}
	return serveLocalAttachment(c, fullPath, att)
}

func serveLocalAttachment(c *fiber.Ctx, path string, att *model.AttachmentModel) error {
	setAttachmentCacheHeaders(c, att)
	setAttachmentContentType(c, att)
	mimeType := strings.TrimSpace(att.MimeType)
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	if !strings.HasPrefix(mimeType, "video/") && !strings.HasPrefix(mimeType, "audio/") {
		return c.SendFile(path)
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	stat, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return err
	}
	c.Set("Accept-Ranges", "bytes")
	if c.Get(fiber.HeaderRange) != "" {
		return streamFileWithRange(c, file, stat.Size(), mimeType)
	}
	_ = file.Close()
	return c.SendFile(path)
}

func AttachmentMeta(c *fiber.Ctx) error {
	attachmentID := c.Params("id")
	if attachmentID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "无效的附件ID",
		})
	}

	var att model.AttachmentModel
	if err := model.GetDB().Where("id = ?", attachmentID).Limit(1).Find(&att).Error; err != nil {
		return wrapError(c, err, "读取附件失败")
	}
	if att.IsTTSManaged() || att.IsScreenManaged() {
		return c.SendStatus(fiber.StatusNotFound)
	}
	if att.ID == "" {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"message": "附件不存在",
		})
	}

	scoped, ok := checkAttachmentLifecycle(c, &att)
	if !ok {
		return c.SendStatus(fiber.StatusNotFound)
	}
	publicURL := ""
	if scoped {
		att.ObjectKey, att.ExternalURL = "", ""
	} else {
		publicURL = service.AttachmentReadURL(c.Context(), &att)
	}
	return c.JSON(fiber.Map{
		"message": "ok",
		"item": fiber.Map{
			"id":          att.ID,
			"filename":    att.Filename,
			"size":        att.Size,
			"hash":        att.Hash,
			"mimeType":    att.MimeType,
			"isAnimated":  att.IsAnimated,
			"storageType": att.StorageType,
			"objectKey":   att.ObjectKey,
			"externalUrl": att.ExternalURL,
			"publicUrl":   publicURL,
		},
	})
}

func AttachmentImportFromURL(c *fiber.Ctx) error {
	var body struct {
		URL          string `json:"url"`
		Filename     string `json:"filename"`
		ContentType  string `json:"contentType"`
		ChannelID    string `json:"channelId"`
		TargetUserID string `json:"targetUserId"`
	}
	if err := c.BodyParser(&body); err != nil {
		return wrapError(c, err, "请求参数错误")
	}
	user := getCurUser(c)
	if user == nil {
		return wrapErrorStatus(c, fiber.StatusUnauthorized, nil, "未登录")
	}

	maxSize := int64(20 * 1024 * 1024)
	if appConfig != nil && appConfig.ImageSizeLimit > 0 {
		maxSize = appConfig.ImageSizeLimit * 1024
	}
	ownerUserID := user.ID
	body.ChannelID = strings.TrimSpace(body.ChannelID)
	body.TargetUserID = strings.TrimSpace(body.TargetUserID)
	if body.TargetUserID != "" && body.ChannelID == "" {
		return wrapError(c, nil, "委托导入缺少频道ID")
	}
	if body.ChannelID != "" {
		actor, actorErr := service.ResolveChannelIdentityActor(body.ChannelID, user.ID, body.TargetUserID)
		if actorErr != nil {
			return handleChannelIdentityActorErr(c, actorErr)
		}
		ownerUserID = actor.TargetUserID
	}
	item, err := service.ImportAttachmentFromURL(service.RemoteAttachmentImportInput{
		URL:          body.URL,
		Filename:     body.Filename,
		ContentType:  body.ContentType,
		UserID:       ownerUserID,
		ChannelID:    body.ChannelID,
		MaxSizeBytes: maxSize,
	})
	if err != nil {
		status := fiber.StatusBadRequest
		if errors.Is(err, service.ErrRemoteAttachmentTooLarge) {
			status = fiber.StatusRequestEntityTooLarge
		}
		return wrapErrorStatus(c, status, err, err.Error())
	}

	hideDiscussionStorageLocation(c, item)
	return c.JSON(fiber.Map{
		"message": "导入成功",
		"file": fiber.Map{
			"id":          item.ID,
			"filename":    item.Filename,
			"size":        item.Size,
			"mimeType":    item.MimeType,
			"storageType": item.StorageType,
			"objectKey":   item.ObjectKey,
			"externalUrl": item.ExternalURL,
		},
	})
}

func wrapErrorStatus(c *fiber.Ctx, status int, err error, s string) error {
	m := fiber.Map{
		"message": s,
	}
	if err != nil {
		m["error"] = err.Error()
	}
	return c.Status(status).JSON(m)
}

func wrapError(c *fiber.Ctx, err error, s string) error {
	return wrapErrorStatus(c, fiber.StatusBadRequest, err, s)
}

var attachmentFileTokenPattern = regexp.MustCompile(`^[0-9a-fA-F]{32,}_[0-9]+$`)

func trySendUploadFile(c *fiber.Ctx, token string) (bool, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return false, nil
	}
	if strings.ContainsAny(token, "/\\") {
		return false, nil
	}
	if !attachmentFileTokenPattern.MatchString(token) {
		return false, nil
	}
	if !legacyAttachmentAllowed(c, token) {
		return true, c.SendStatus(fiber.StatusNotFound)
	}
	uploadRoot := appConfig.Storage.Local.UploadDir
	if strings.TrimSpace(uploadRoot) == "" {
		uploadRoot = "./data/upload"
	}
	fullPath := filepath.Join(uploadRoot, token)
	if _, err := os.Stat(fullPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return true, wrapError(c, err, "读取附件失败")
	}
	setAttachmentCacheHeaders(c, nil)
	setAttachmentContentType(c, nil)
	return true, c.SendFile(fullPath)
}

func getHeader(c *fiber.Ctx, name string) string {
	var value string
	if len(name) > 1 {
		newName := strings.ToLower(name)
		name = name[:1] + newName[1:]
	}

	items := c.GetReqHeaders()[name] // header中只能首字大写
	if len(items) > 0 {
		value = items[0]
	}
	return value
}

func redirectAttachmentToRemote(c *fiber.Ctx, att *model.AttachmentModel) bool {
	if att == nil {
		return false
	}
	target := service.AttachmentReadURL(c.Context(), att)
	if target == "" {
		return false
	}
	_ = c.Redirect(target, fiber.StatusTemporaryRedirect)
	return true
}

const attachmentCacheTTL = 365 * 24 * time.Hour

func setAttachmentCacheHeaders(c *fiber.Ctx, att *model.AttachmentModel) {
	if c.Locals("discussionAttachment") == true {
		return
	}
	maxAge := int(attachmentCacheTTL / time.Second)
	c.Set("Cache-Control", fmt.Sprintf("public, max-age=%d, immutable", maxAge))
	c.Set("Expires", time.Now().Add(attachmentCacheTTL).UTC().Format(http.TimeFormat))
	if att == nil {
		return
	}
	lastModified := att.UpdatedAt
	if lastModified.IsZero() && !att.CreatedAt.IsZero() {
		lastModified = att.CreatedAt
	}
	if !lastModified.IsZero() {
		c.Set("Last-Modified", lastModified.UTC().Format(http.TimeFormat))
	}
	etag := fmt.Sprintf(`W/"%s-%d"`, att.ID, att.Size)
	c.Set("ETag", etag)
}

func setAttachmentContentType(c *fiber.Ctx, att *model.AttachmentModel) {
	c.Set("X-Content-Type-Options", "nosniff")
	if att == nil {
		return
	}
	mimeType := strings.ToLower(strings.TrimSpace(att.MimeType))
	if mimeType == "" {
		return
	}
	if isInlineAttachmentMime(mimeType) {
		c.Set("Content-Type", mimeType)
		return
	}
	c.Set("Content-Type", "application/octet-stream")
	filename := sanitizeAttachmentFilename(att.Filename)
	if filename == "" {
		filename = "attachment"
	}
	c.Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"", filename))
}

func isInlineAttachmentMime(mimeType string) bool {
	if mimeType == "" {
		return false
	}
	if strings.HasPrefix(mimeType, "image/") || strings.HasPrefix(mimeType, "video/") || strings.HasPrefix(mimeType, "audio/") {
		return true
	}
	switch mimeType {
	case "application/pdf":
		return true
	default:
		return false
	}
}

func sanitizeAttachmentFilename(value string) string {
	name := strings.TrimSpace(value)
	if name == "" {
		return ""
	}
	return strings.Map(func(r rune) rune {
		switch r {
		case '"', '\\', '\r', '\n':
			return -1
		default:
			return r
		}
	}, name)
}
