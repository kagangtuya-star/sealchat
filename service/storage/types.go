package storage

import (
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type BackendType string

const (
	BackendLocal BackendType = "local"
	BackendS3    BackendType = "s3"
)

type UploadInput struct {
	ObjectKey   string
	LocalPath   string
	ContentType string
	// CacheControl is optional; only content-addressed embed assets set it, so
	// existing uploads keep the previous object headers.
	CacheControl string
}

type UploadResult struct {
	Backend   BackendType
	ObjectKey string
	Size      int64
	PublicURL string
}

type ObjectInfo struct {
	ObjectKey  string
	Size       int64
	ModifiedAt time.Time
}

var unsafeNamePattern = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

func BuildAttachmentObjectKey(hashHex string, size int64, now time.Time) string {
	cleanHash := sanitizeName(hashHex)
	if cleanHash == "" {
		cleanHash = fmt.Sprintf("%d", now.UnixNano())
	}
	if size <= 0 {
		size = 0
	}
	return path.Clean(path.Join("attachments",
		now.UTC().Format("2006"),
		now.UTC().Format("01"),
		fmt.Sprintf("%s_%d", cleanHash, size),
	))
}

func BuildAttachmentReissueObjectKey(hashHex string, size int64, originalName string, now time.Time) string {
	cleanHash := sanitizeName(hashHex)
	if cleanHash == "" {
		cleanHash = fmt.Sprintf("%d", now.UnixNano())
	}
	if size <= 0 {
		size = 0
	}
	cleanName := sanitizeName(filepath.Base(originalName))
	if cleanName == "" {
		cleanName = "attachment.bin"
	}
	return path.Clean(path.Join("attachments",
		now.UTC().Format("2006"),
		now.UTC().Format("01"),
		fmt.Sprintf("%s_%d_%d_%s", cleanHash, size, now.UTC().UnixNano(), cleanName),
	))
}

func BuildAudioObjectKey(assetID string, originalName string) string {
	name := sanitizeName(filepath.Base(originalName))
	if name == "" {
		name = "audio"
	}
	return path.Clean(path.Join("audio", sanitizeName(assetID), name))
}

func BuildPlatformFontObjectKey(fontID string, originalName string) string {
	name := sanitizeName(filepath.Base(originalName))
	if name == "" {
		name = "font"
	}
	return path.Clean(path.Join("fonts", "original", sanitizeName(fontID), name))
}

func BuildPlatformFontSubsetObjectKey(fontID string, relativePath string) string {
	cleanFontID := sanitizeName(fontID)
	cleanRelative := strings.TrimLeft(path.Clean(strings.ReplaceAll(relativePath, "\\", "/")), "/")
	if cleanRelative == "." || cleanRelative == "" {
		return path.Clean(path.Join("fonts", "subset", cleanFontID))
	}
	return path.Clean(path.Join("fonts", "subset", cleanFontID, cleanRelative))
}

// BuildEmbedAssetObjectKey keeps the frontend tree layout so relative ESM, CSS
// and asset URLs resolve inside one immutable public tree.
func BuildEmbedAssetObjectKey(publicHash, relativePath string) string {
	return path.Join("embed-assets", "v1", sanitizeName(publicHash), "frontend", strings.TrimLeft(relativePath, "/"))
}

func sanitizeName(value string) string {
	trimmed := strings.TrimSpace(strings.ToLower(value))
	if trimmed == "" {
		return ""
	}
	return unsafeNamePattern.ReplaceAllString(trimmed, "_")
}
