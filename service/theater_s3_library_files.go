package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	audiolibrarybackend "sealchat/service/audio_library_backend"
)

func (runtime *theaterS3LibraryRuntime) requireWrite() error {
	if !runtime.access.write {
		return newTheaterError(TheaterErrorPermissionDenied, "没有 S3 素材源写入权限", http.StatusForbidden, nil)
	}
	return nil
}

func (runtime *theaterS3LibraryRuntime) requireDelete() error {
	if !runtime.access.delete {
		return newTheaterError(TheaterErrorPermissionDenied, "没有 S3 素材源删除权限", http.StatusForbidden, nil)
	}
	return nil
}

func (runtime *theaterS3LibraryRuntime) exists(key string) (bool, error) {
	if _, err := runtime.store.Stat(context.Background(), key); err != nil {
		if errors.Is(err, audiolibrarybackend.ErrNotFound) {
			return false, nil
		}
		return false, theaterS3LibraryStoreError(err)
	}
	return true, nil
}

func (runtime *theaterS3LibraryRuntime) prefixHasObjects(prefix string) (bool, error) {
	listed, err := runtime.store.List(context.Background(), prefix, "", 2)
	if err != nil {
		if errors.Is(err, audiolibrarybackend.ErrNotFound) {
			return false, nil
		}
		return false, theaterS3LibraryStoreError(err)
	}
	return len(listed.Objects) > 0 || len(listed.Prefixes) > 0, nil
}

// UploadTheaterS3LibraryFile stores an image/video in the library. Content is
// detected from bytes; a name collision gets a numbered suffix instead of
// overwriting another object.
func UploadTheaterS3LibraryFile(actorID, worldID, channelID, rawPrefix string, file *multipart.FileHeader) (*TheaterS3LibraryEntry, error) {
	if file == nil {
		return nil, theaterPayloadError("file 必填")
	}
	runtime, err := resolveTheaterS3Library(actorID, worldID, channelID)
	if err != nil {
		return nil, err
	}
	if err := runtime.requireWrite(); err != nil {
		return nil, err
	}
	prefix, err := runtime.dirKey(rawPrefix)
	if err != nil {
		return nil, err
	}
	name, err := theaterS3LibraryName(path.Base(strings.ReplaceAll(file.Filename, "\\", "/")))
	if err != nil {
		return nil, err
	}
	media := normalizeTheaterMediaConfig(theaterMedia.config)
	maxBytes := media.VideoMaxSizeMB << 20
	if image := media.ImageMaxSizeMB << 20; image > maxBytes {
		maxBytes = image
	}
	source, err := file.Open()
	if err != nil {
		return nil, err
	}
	defer source.Close()
	temp, err := os.CreateTemp("", "sealchat-theater-s3-library-*")
	if err != nil {
		return nil, err
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	written, copyErr := io.Copy(temp, io.LimitReader(source, maxBytes+1))
	closeErr := temp.Close()
	if copyErr != nil {
		return nil, copyErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if written == 0 || written > maxBytes {
		return nil, newTheaterError(TheaterErrorResourceLimitExceeded, "文件大小超限", http.StatusRequestEntityTooLarge, map[string]any{"limitBytes": maxBytes})
	}
	head, err := readFilePrefix(tempPath, 4096)
	if err != nil {
		return nil, err
	}
	mimeType, kind := detectTheaterMediaType(head)
	if mimeType == "" {
		return nil, newTheaterError(TheaterMediaErrorUnsupported, "仅支持 PNG、APNG、JPEG、WebP、GIF、WebM、MP4", http.StatusUnsupportedMediaType, nil)
	}
	limit := media.ImageMaxSizeMB << 20
	if kind == "video" {
		limit = media.VideoMaxSizeMB << 20
	}
	if written > limit {
		return nil, newTheaterError(TheaterErrorResourceLimitExceeded, "文件大小超限", http.StatusRequestEntityTooLarge, map[string]any{"limitBytes": limit})
	}
	if TheaterS3LibraryMediaKind(name) == "other" {
		name = strings.TrimSuffix(name, path.Ext(name)) + theaterS3LibraryExtension(mimeType)
		if name, err = theaterS3LibraryName(name); err != nil {
			return nil, err
		}
	}
	key, err := runtime.availableKey(prefix, name)
	if err != nil {
		return nil, err
	}
	if _, err := runtime.store.Put(context.Background(), audiolibrarybackend.UploadInput{ObjectKey: key, LocalPath: tempPath, ContentType: mimeType}); err != nil {
		return nil, theaterS3LibraryStoreError(err)
	}
	object, err := runtime.object(runtime.relative(key))
	if err != nil {
		return nil, err
	}
	return &TheaterS3LibraryEntry{Path: object.Path, Name: object.Name, Kind: object.Kind, Size: object.Size, ETag: object.ETag, LastModified: time.Now()}, nil
}

func theaterS3LibraryExtension(mimeType string) string {
	switch mimeType {
	case "image/png", "image/apng":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	case "video/webm":
		return ".webm"
	default:
		return ".mp4"
	}
}

func (runtime *theaterS3LibraryRuntime) availableKey(prefix, name string) (string, error) {
	ext := path.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for attempt := 1; attempt <= 50; attempt++ {
		candidate := name
		if attempt > 1 {
			candidate = fmt.Sprintf("%s (%d)%s", stem, attempt, ext)
		}
		if _, err := theaterS3LibraryName(candidate); err != nil {
			return "", err
		}
		key := prefix + candidate
		exists, err := runtime.exists(key)
		if err != nil {
			return "", err
		}
		if !exists {
			return key, nil
		}
	}
	return "", newTheaterError(TheaterErrorS3LibraryConflict, "同名文件过多", http.StatusConflict, nil)
}

func CreateTheaterS3LibraryFolder(actorID, worldID, channelID, parent, rawName string) (*TheaterS3LibraryFolder, error) {
	runtime, err := resolveTheaterS3Library(actorID, worldID, channelID)
	if err != nil {
		return nil, err
	}
	if err := runtime.requireWrite(); err != nil {
		return nil, err
	}
	prefix, err := runtime.dirKey(parent)
	if err != nil {
		return nil, err
	}
	name, err := theaterS3LibraryName(rawName)
	if err != nil {
		return nil, err
	}
	folder := prefix + name + "/"
	used, err := runtime.prefixHasObjects(folder)
	if err != nil {
		return nil, err
	}
	if used {
		return nil, newTheaterError(TheaterErrorS3LibraryConflict, "同名文件夹已存在", http.StatusConflict, nil)
	}
	if _, err := runtime.store.PutBytes(context.Background(), folder+theaterS3LibraryFolderMarker, "application/octet-stream", nil); err != nil {
		return nil, theaterS3LibraryStoreError(err)
	}
	return &TheaterS3LibraryFolder{Path: strings.TrimSuffix(runtime.relative(folder), "/"), Name: name}, nil
}

// theaterS3LibraryItem is a file or (when folder) a directory below the root.
type theaterS3LibraryItem struct {
	key    string
	folder bool
}

func (runtime *theaterS3LibraryRuntime) item(relative string, folder bool) (theaterS3LibraryItem, error) {
	if folder {
		key, err := runtime.dirKey(relative)
		if err != nil {
			return theaterS3LibraryItem{}, err
		}
		if key == runtime.root {
			return theaterS3LibraryItem{}, newTheaterError(TheaterErrorS3LibraryPath, "不能操作素材源根目录", http.StatusBadRequest, nil)
		}
		return theaterS3LibraryItem{key: key, folder: true}, nil
	}
	key, err := runtime.fileKey(relative)
	return theaterS3LibraryItem{key: key}, err
}

func (runtime *theaterS3LibraryRuntime) folderKeys(prefix string) ([]string, error) {
	keys := make([]string, 0, 16)
	queue := []string{prefix}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		cursor := ""
		for {
			listed, err := runtime.store.List(context.Background(), current, cursor, 1000)
			if err != nil {
				if errors.Is(err, audiolibrarybackend.ErrNotFound) {
					break
				}
				return nil, theaterS3LibraryStoreError(err)
			}
			for _, child := range listed.Prefixes {
				if strings.HasPrefix(child, current) && child != current {
					queue = append(queue, child)
				}
			}
			for _, object := range listed.Objects {
				if !strings.HasPrefix(object.Key, prefix) {
					continue
				}
				remainder := strings.TrimPrefix(object.Key, current)
				if separator := strings.IndexByte(remainder, '/'); separator >= 0 && separator < len(remainder)-1 {
					child := current + remainder[:separator+1]
					queued := false
					for _, item := range queue {
						queued = queued || item == child
					}
					if !queued {
						queue = append(queue, child)
					}
					continue
				}
				keys = append(keys, object.Key)
				if len(keys) > theaterS3LibraryMaxFolderObjects {
					return nil, newTheaterError(TheaterErrorS3LibraryTooMany, "文件夹内对象过多，请使用 S3 管理工具处理", http.StatusUnprocessableEntity, map[string]any{"limit": theaterS3LibraryMaxFolderObjects})
				}
			}
			if !listed.IsTruncated || strings.TrimSpace(listed.NextCursor) == "" {
				break
			}
			cursor = listed.NextCursor
		}
	}
	return uniqueTheaterS3LibraryKeys(keys), nil
}

func uniqueTheaterS3LibraryKeys(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	result := values[:0]
	for _, value := range values {
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

// A failed delete may already have committed. Never compensate by deleting
// the destination: it could be the only copy left or have a new owner.
func (runtime *theaterS3LibraryRuntime) relocate(source theaterS3LibraryItem, destination string) error {
	if source.key == destination {
		return nil
	}
	if !source.folder {
		exists, err := runtime.exists(destination)
		if err != nil {
			return err
		}
		if exists {
			return newTheaterError(TheaterErrorS3LibraryConflict, "目标位置已有同名文件", http.StatusConflict, map[string]any{"path": runtime.relative(destination)})
		}
		if _, err := runtime.store.Copy(context.Background(), source.key, destination, ""); err != nil {
			return theaterS3LibraryStoreError(err)
		}
		return runtime.finishMove([]string{source.key})
	}
	if strings.HasPrefix(destination, source.key) {
		return newTheaterError(TheaterErrorS3LibraryPath, "不能把文件夹移动到自身内部", http.StatusBadRequest, nil)
	}
	used, err := runtime.prefixHasObjects(destination)
	if err != nil {
		return err
	}
	if used {
		return newTheaterError(TheaterErrorS3LibraryConflict, "目标位置已有同名文件夹", http.StatusConflict, map[string]any{"path": strings.TrimSuffix(runtime.relative(destination), "/")})
	}
	keys, err := runtime.folderKeys(source.key)
	if err != nil {
		return err
	}
	for _, key := range keys {
		target := destination + strings.TrimPrefix(key, source.key)
		if _, err := runtime.store.Copy(context.Background(), key, target, ""); err != nil {
			return theaterS3LibraryStoreError(err)
		}
	}
	if len(keys) == 0 {
		if _, err := runtime.store.PutBytes(context.Background(), destination+theaterS3LibraryFolderMarker, "application/octet-stream", nil); err != nil {
			return theaterS3LibraryStoreError(err)
		}
	}
	return runtime.finishMove(keys)
}

func (runtime *theaterS3LibraryRuntime) finishMove(keys []string) error {
	if err := runtime.store.DeleteObjects(context.Background(), keys); err != nil {
		return newTheaterError(TheaterErrorS3LibraryConflict, "已保留目标副本，原件删除结果不确定，请刷新并核对两处文件", http.StatusConflict, nil)
	}
	return nil
}

func RenameTheaterS3LibraryItem(actorID, worldID, channelID, relative string, folder bool, rawName string) error {
	runtime, err := resolveTheaterS3Library(actorID, worldID, channelID)
	if err != nil {
		return err
	}
	if err := runtime.requireWrite(); err != nil {
		return err
	}
	source, err := runtime.item(relative, folder)
	if err != nil {
		return err
	}
	name, err := theaterS3LibraryName(rawName)
	if err != nil {
		return err
	}
	parent := path.Dir(strings.TrimSuffix(source.key, "/")) + "/"
	destination := parent + name
	if folder {
		destination += "/"
	}
	if !strings.HasPrefix(destination, runtime.root) {
		return theaterS3LibraryPathError()
	}
	return runtime.relocate(source, destination)
}

type TheaterS3LibraryItemRef struct {
	Path   string `json:"path"`
	Folder bool   `json:"folder"`
}

func MoveTheaterS3LibraryItems(actorID, worldID, channelID string, items []TheaterS3LibraryItemRef, targetPrefix string) error {
	runtime, err := resolveTheaterS3Library(actorID, worldID, channelID)
	if err != nil {
		return err
	}
	if err := runtime.requireWrite(); err != nil {
		return err
	}
	if len(items) == 0 || len(items) > theaterS3LibraryMaxBatch {
		return theaterPayloadError("items 数量无效")
	}
	target, err := runtime.dirKey(targetPrefix)
	if err != nil {
		return err
	}
	for _, ref := range items {
		source, err := runtime.item(ref.Path, ref.Folder)
		if err != nil {
			return err
		}
		destination := target + path.Base(strings.TrimSuffix(source.key, "/"))
		if source.folder {
			destination += "/"
		}
		if err := runtime.relocate(source, destination); err != nil {
			return err
		}
	}
	return nil
}

func DeleteTheaterS3LibraryItems(actorID, worldID, channelID string, items []TheaterS3LibraryItemRef) error {
	runtime, err := resolveTheaterS3Library(actorID, worldID, channelID)
	if err != nil {
		return err
	}
	if err := runtime.requireDelete(); err != nil {
		return err
	}
	if len(items) == 0 || len(items) > theaterS3LibraryMaxBatch {
		return theaterPayloadError("items 数量无效")
	}
	files := make([]string, 0, len(items))
	folders := make([]string, 0)
	for _, ref := range items {
		item, err := runtime.item(ref.Path, ref.Folder)
		if err != nil {
			return err
		}
		if item.folder {
			folders = append(folders, item.key)
		} else {
			files = append(files, item.key)
		}
	}
	if len(files) > 0 {
		if err := runtime.store.DeleteObjects(context.Background(), files); err != nil {
			return theaterS3LibraryStoreError(err)
		}
	}
	for _, folder := range folders {
		if !strings.HasPrefix(folder, runtime.root) || folder == runtime.root {
			return theaterS3LibraryPathError()
		}
		if err := runtime.store.DeletePrefix(context.Background(), folder); err != nil {
			return theaterS3LibraryStoreError(err)
		}
	}
	return nil
}
