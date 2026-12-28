package api

import (
	"encoding/hex"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/gofiber/fiber/v2"
	"golang.org/x/image/draw"
	"golang.org/x/image/webp"
	"golang.org/x/sync/singleflight"

	"sealchat/model"
	"sealchat/service"
	"sealchat/utils"
)

const (
	// Threshold for generating thumbnails (30KB)
	thumbnailSizeThreshold = 30 * 1024
	// Default thumbnail cache directory
	defaultThumbDir = "./data/thumbs"
	// WebP quality for thumbnails
	thumbWebpQuality = 65
)

var thumbGeneration singleflight.Group

// AttachmentThumb returns a thumbnail version of an image attachment
// GET /api/v1/attachment/:id/thumb?size=150
func AttachmentThumb(c *fiber.Ctx) error {
	attachmentID := c.Params("id")
	if attachmentID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "无效的附件ID",
		})
	}

	size := thumbnailSizeFromQuery(c)

	// Get attachment metadata
	var att model.AttachmentModel
	if err := model.GetDB().Where("id = ?", attachmentID).Limit(1).Find(&att).Error; err != nil {
		return wrapError(c, err, "读取附件失败")
	}
	if att.ID == "" {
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
	managed := att.IsChannelManaged()
	if managed && !strings.HasPrefix(strings.ToLower(strings.TrimSpace(att.MimeType)), "image/") {
		return AttachmentGet(c)
	}

	// If original is small enough, just serve it directly
	if att.Size < thumbnailSizeThreshold {
		return AttachmentGet(c)
	}

	// For animated images (GIF/animated WebP), serve original to preserve animation
	if att.IsAnimated {
		return AttachmentGet(c)
	}

	cacheKey := attachmentID
	if managed {
		cacheKey = channelManagedThumbCacheKey(&att)
	}

	thumbPath := getThumbCachePath(cacheKey, size)
	_, err, _ := thumbGeneration.Do(thumbPath, func() (any, error) {
		if info, err := os.Stat(thumbPath); err == nil && info.Size() > 0 {
			return nil, nil
		}
		originalPath, cleanup, err := resolveAttachmentThumbSource(c, &att)
		if err != nil {
			return nil, err
		}
		defer cleanup()
		// Older managed PNGs were stored without an animation flag.
		if managed && att.MimeType == "image/png" {
			f, err := os.Open(originalPath)
			if err != nil {
				return nil, err
			}
			animated := hasAPNGControl(f)
			f.Close()
			if animated {
				return nil, fmt.Errorf("preserve animated PNG")
			}
		}
		return nil, generateThumbnail(originalPath, thumbPath, size)
	})
	if err != nil || sendThumbFile(c, thumbPath, managed || scoped) != nil {
		return AttachmentGet(c)
	}
	return nil
}

func sendThumbFile(c *fiber.Ctx, thumbPath string, managed bool) error {
	data, err := os.ReadFile(thumbPath)
	if err != nil {
		return err
	}
	setAttachmentThumbHeaders(c, managed)
	return c.Send(data)
}

func channelManagedThumbCacheKey(att *model.AttachmentModel) string {
	if len(att.Hash) > 0 {
		return fmt.Sprintf("cm_%s_%s", att.ID, hex.EncodeToString(att.Hash))
	}
	return fmt.Sprintf("cm_%s_%d", att.ID, att.UpdatedAt.UnixNano())
}

func resolveAttachmentThumbSource(c *fiber.Ctx, att *model.AttachmentModel) (string, func(), error) {
	if path, err := getAttachmentPath(att); err == nil {
		return path, func() {}, nil
	} else if !att.IsChannelManaged() || att.StorageType != model.StorageS3 {
		return "", func() {}, err
	}

	reader, err := service.OpenAttachmentRead(c.Context(), att)
	if err != nil {
		return "", func() {}, err
	}
	defer reader.Close()

	temp, err := os.CreateTemp("", "sealchat-thumb-src-*")
	if err != nil {
		return "", func() {}, err
	}
	tempPath := temp.Name()
	cleanup := func() { _ = os.Remove(tempPath) }
	if _, err := io.Copy(temp, reader); err != nil {
		_ = temp.Close()
		cleanup()
		return "", func() {}, err
	}
	if err := temp.Close(); err != nil {
		cleanup()
		return "", func() {}, err
	}
	return tempPath, cleanup, nil
}

// thumbnailSizeFromQuery parses the size parameter (default 150, clamped to 50..400).
func thumbnailSizeFromQuery(c *fiber.Ctx) int {
	size := c.QueryInt("size", 150)
	if size < 50 {
		size = 50
	}
	if size > 400 {
		size = 400
	}
	return size
}

// getThumbCachePath returns the cache path for a thumbnail (.webp)
func getThumbCachePath(attachmentID string, size int) string {
	thumbDir := defaultThumbDir
	_ = os.MkdirAll(thumbDir, 0755)
	return filepath.Join(thumbDir, fmt.Sprintf("%s_%d.webp", attachmentID, size))
}

// getAttachmentPath resolves the local file path for an attachment
func getAttachmentPath(att *model.AttachmentModel) (string, error) {
	// S3 storage not supported for thumbnails
	if att.StorageType == model.StorageS3 {
		return "", fmt.Errorf("S3 attachments don't support local thumbnail generation")
	}

	// Try ObjectKey first
	if strings.TrimSpace(att.ObjectKey) != "" {
		if path, err := service.ResolveLocalAttachmentPath(att.ObjectKey); err == nil {
			if _, err := os.Stat(path); err == nil {
				return path, nil
			}
		}
	}

	// Fallback to hash-based path
	uploadRoot := "./data/upload"
	if appConfig != nil && appConfig.Storage.Local.UploadDir != "" {
		uploadRoot = appConfig.Storage.Local.UploadDir
	}
	filename := fmt.Sprintf("%s_%d", hex.EncodeToString([]byte(att.Hash)), att.Size)
	fullPath := filepath.Join(uploadRoot, filename)
	if _, err := os.Stat(fullPath); err == nil {
		return fullPath, nil
	}

	return "", fmt.Errorf("attachment file not found")
}

// generateThumbnail creates a WebP thumbnail from the original image
func generateThumbnail(srcPath, dstPath string, maxSize int) error {
	// Open source file
	srcFile, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer srcFile.Close()

	// Detect and decode image format
	var srcImg image.Image

	// Try to detect format first
	_, format, err := image.DecodeConfig(srcFile)
	if err != nil {
		return fmt.Errorf("unable to decode image config: %w", err)
	}

	// Seek back to start
	if _, err := srcFile.Seek(0, 0); err != nil {
		return err
	}

	// Decode based on format
	switch strings.ToLower(format) {
	case "jpeg", "jpg":
		srcImg, err = jpeg.Decode(srcFile)
	case "png":
		srcImg, err = png.Decode(srcFile)
	case "gif":
		srcImg, err = gif.Decode(srcFile)
	case "webp":
		srcImg, err = webp.Decode(srcFile)
	default:
		// Try generic decode
		if _, err := srcFile.Seek(0, 0); err != nil {
			return err
		}
		srcImg, _, err = image.Decode(srcFile)
	}
	if err != nil {
		return fmt.Errorf("unable to decode image: %w", err)
	}

	// Calculate new dimensions maintaining aspect ratio
	bounds := srcImg.Bounds()
	srcWidth := bounds.Dx()
	srcHeight := bounds.Dy()

	var dstWidth, dstHeight int
	if srcWidth > srcHeight {
		dstWidth = maxSize
		dstHeight = int(float64(srcHeight) * float64(maxSize) / float64(srcWidth))
	} else {
		dstHeight = maxSize
		dstWidth = int(float64(srcWidth) * float64(maxSize) / float64(srcHeight))
	}

	// Ensure minimum size
	if dstWidth < 1 {
		dstWidth = 1
	}
	if dstHeight < 1 {
		dstHeight = 1
	}

	// Create destination image
	dstImg := image.NewRGBA(image.Rect(0, 0, dstWidth, dstHeight))

	// Resize using high-quality interpolation
	draw.CatmullRom.Scale(dstImg, dstImg.Bounds(), srcImg, bounds, draw.Over, nil)

	// Ensure parent directory exists
	if err := os.MkdirAll(filepath.Dir(dstPath), 0755); err != nil {
		return err
	}

	// Encode as WebP using existing utility
	webpData, encodeErr := utils.EncodeImageToWebPWithCWebP(dstImg, thumbWebpQuality)
	if encodeErr != nil {
		return fmt.Errorf("unable to encode WebP: %w", encodeErr)
	}

	// Publish only complete files, including to readers in other processes.
	tmp, err := os.CreateTemp(filepath.Dir(dstPath), ".thumb-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(webpData)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dstPath)
}

// setThumbCacheHeaders sets appropriate cache headers for thumbnails
func setThumbCacheHeaders(c *fiber.Ctx) {
	setAttachmentThumbHeaders(c, false)
}

func setAttachmentThumbHeaders(c *fiber.Ctx, managed bool) {
	if managed {
		c.Set("Cache-Control", "no-store")
	} else {
		c.Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	c.Set("Content-Type", "image/webp")
	c.Set("X-Content-Type-Options", "nosniff")
}
