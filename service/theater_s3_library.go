package service

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"sealchat/pm"
	audiolibrarybackend "sealchat/service/audio_library_backend"
	"sealchat/utils"
)

// The theater S3 library is a remote file picker: objects are browsed in an
// authorized prefix and imported by streaming them into the ordinary theater
// resource pipeline. Imported resources keep no reference to their source.

const (
	TheaterS3LibraryScopeWorld  = "world"
	TheaterS3LibraryScopeShared = "shared"

	TheaterErrorS3LibraryDisabled    = "S3_LIBRARY_DISABLED"
	TheaterErrorS3LibraryUnavailable = "S3_LIBRARY_UNAVAILABLE"
	TheaterErrorS3LibraryPath        = "S3_LIBRARY_PATH_INVALID"
	TheaterErrorS3LibraryNotFound    = "S3_LIBRARY_NOT_FOUND"
	TheaterErrorS3LibraryConflict    = "S3_LIBRARY_CONFLICT"
	TheaterErrorS3LibraryTooMany     = "S3_LIBRARY_TOO_MANY_OBJECTS"

	defaultTheaterS3LibraryPrefix = "theater-library/"
	theaterS3LibraryFolderMarker  = ".sealchat-folder"
	theaterS3LibraryMaxNameBytes  = 255
	theaterS3LibraryMaxBatch      = 200
	// Folder rename/move copies every object; keep it bounded.
	theaterS3LibraryMaxFolderObjects = 2000
	theaterS3LibraryEmptyPageRetries = 5
	theaterS3LibraryImportTimeout    = 15 * time.Minute
)

type TheaterS3LibrarySettings struct {
	Enabled       bool   `json:"enabled"`
	Available     bool   `json:"available"`
	Scope         string `json:"scope"`
	CanBrowse     bool   `json:"canBrowse"`
	CanWrite      bool   `json:"canWrite"`
	CanDelete     bool   `json:"canDelete"`
	ImageMaxBytes int64  `json:"imageMaxBytes"`
	VideoMaxBytes int64  `json:"videoMaxBytes"`
}

type TheaterS3LibraryFolder struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

type TheaterS3LibraryEntry struct {
	Path         string    `json:"path"`
	Name         string    `json:"name"`
	Kind         string    `json:"kind"`
	Size         int64     `json:"size"`
	LastModified time.Time `json:"lastModified"`
	ETag         string    `json:"etag"`
}

type TheaterS3LibraryListResult struct {
	Prefix      string                   `json:"prefix"`
	Folders     []TheaterS3LibraryFolder `json:"folders"`
	Items       []TheaterS3LibraryEntry  `json:"items"`
	NextCursor  string                   `json:"nextCursor,omitempty"`
	IsTruncated bool                     `json:"isTruncated"`
}

// TheaterS3LibraryObject is a validated object in the caller's authorized
// root. Key never leaves the server.
type TheaterS3LibraryObject struct {
	SourceID string
	Key      string
	Path     string
	Name     string
	Kind     string
	Size     int64
	ETag     string
	store    theaterS3LibraryStore
}

type TheaterS3LibraryImportInput struct {
	Path              string
	ClientResourceID  string
	MediaKind         string
	ProcessingProfile string
	TargetObjectID    string
}

type TheaterS3LibraryAppearanceImportInput struct {
	Path         string
	Purpose      string
	IdentityID   string
	VariantID    string
	TargetUserID string
}

type theaterS3LibraryStore interface {
	audiolibrarybackend.Backend
	audiolibrarybackend.ObjectReader
}

type theaterS3LibraryRuntime struct {
	root     string
	scope    string
	sourceID string
	store    theaterS3LibraryStore
	access   theaterS3LibraryAccess
}

type theaterS3LibraryAccess struct {
	browse bool
	write  bool
	delete bool
}

var (
	theaterS3LibraryRegistry = audiolibrarybackend.NewRegistryWithFactory(func(cfg utils.StorageConfig) (audiolibrarybackend.Backend, error) {
		backend, err := audiolibrarybackend.NewDirectS3Backend(cfg)
		if err != nil {
			return nil, err
		}
		return backend, nil
	})
	// Replaced by tests; production reads the live configuration and resolves
	// the shared S3 connection.
	theaterS3LibraryConfigSource  = utils.GetConfig
	theaterS3LibraryStoreResolver = func(cfg utils.StorageConfig) (theaterS3LibraryStore, error) {
		backend, err := theaterS3LibraryRegistry.Get(cfg)
		if err != nil || backend == nil {
			return nil, err
		}
		store, ok := backend.(theaterS3LibraryStore)
		if !ok {
			return nil, audiolibrarybackend.ErrUnavailable
		}
		return store, nil
	}
)

// NormalizeTheaterS3LibraryConfig validates the authorized prefix. An enabled
// library must use a dedicated non-root prefix that cannot overlap SealChat's
// managed object namespaces.
func NormalizeTheaterS3LibraryConfig(cfg utils.TheaterS3LibraryConfig, storage utils.StorageConfig, backup utils.BackupConfig) (utils.TheaterS3LibraryConfig, error) {
	scope := strings.ToLower(strings.TrimSpace(cfg.Scope))
	if scope != TheaterS3LibraryScopeShared {
		scope = TheaterS3LibraryScopeWorld
	}
	cfg.Scope = scope
	prefix, err := NormalizeAudioLibraryPrefix(strings.TrimSpace(cfg.Prefix))
	if err != nil {
		if cfg.Enabled {
			return cfg, fmt.Errorf("小剧场 S3 素材源前缀无效: %w", err)
		}
		prefix = defaultTheaterS3LibraryPrefix
	}
	if prefix == "" {
		if cfg.Enabled {
			return cfg, errors.New("小剧场 S3 素材源前缀不能为空，禁止开放整个 Bucket")
		}
		prefix = defaultTheaterS3LibraryPrefix
	}
	cfg.Prefix = prefix
	if cfg.Enabled {
		if reserved := theaterS3LibraryReservedPrefix(prefix, storage, backup); reserved != "" {
			return cfg, fmt.Errorf("小剧场 S3 素材源前缀不能与 SealChat 内部目录 %s 重叠", reserved)
		}
	}
	return cfg, nil
}

func theaterS3LibraryReservedPrefixes(storage utils.StorageConfig, backup utils.BackupConfig) []string {
	reserved := []string{"attachments/", "audio/", "fonts/", "embed-assets/", "sealchat/"}
	backupPrefix := strings.Trim(strings.TrimSpace(backup.S3Prefix), "/")
	if backupPrefix == "" {
		backupPrefix = "backups"
	}
	reserved = append(reserved, backupPrefix+"/")
	// Bucket-qualified physical keys exist for some COS deployments.
	if bucket := strings.Trim(strings.TrimSpace(storage.S3.Bucket), "/"); bucket != "" {
		reserved = append(reserved, bucket+"/")
	}
	return reserved
}

func theaterS3LibraryReservedPrefix(prefix string, storage utils.StorageConfig, backup utils.BackupConfig) string {
	lowerPrefix := strings.ToLower(prefix)
	for _, reserved := range theaterS3LibraryReservedPrefixes(storage, backup) {
		lowerReserved := strings.ToLower(reserved)
		if strings.HasPrefix(lowerPrefix, lowerReserved) || strings.HasPrefix(lowerReserved, lowerPrefix) {
			return reserved
		}
	}
	return ""
}

func theaterS3LibraryAccessFor(actorID, worldID, channelID, scope string) theaterS3LibraryAccess {
	access := theaterS3LibraryAccess{}
	world, _, err := requireTheaterPermission(actorID, worldID, channelID, TheaterPermissionResourceUpload)
	if err != nil {
		return access
	}
	access.browse = true
	// Channel grants only authorize importing; originals are shared across channels.
	manage := pm.CanWithSystemRole(actorID, pm.PermModAdmin) ||
		(scope == TheaterS3LibraryScopeWorld && (world.OwnerID == actorID || IsWorldAdmin(world.ID, actorID)))
	access.write, access.delete = manage, manage
	return access
}

func theaterS3LibraryConfigSnapshot() (*utils.AppConfig, utils.TheaterS3LibraryConfig, error) {
	cfg := theaterS3LibraryConfigSource()
	if cfg == nil {
		return nil, utils.TheaterS3LibraryConfig{}, newTheaterError(TheaterErrorS3LibraryUnavailable, "配置未初始化", http.StatusServiceUnavailable, nil)
	}
	library, err := NormalizeTheaterS3LibraryConfig(cfg.TheaterMedia.S3Library, cfg.Storage, cfg.Backup)
	if err != nil || !library.Enabled {
		return cfg, library, newTheaterError(TheaterErrorS3LibraryDisabled, "小剧场 S3 素材源未启用", http.StatusConflict, nil)
	}
	return cfg, library, nil
}

func theaterS3LibraryWorldRoot(library utils.TheaterS3LibraryConfig, worldID string) (string, error) {
	if library.Scope == TheaterS3LibraryScopeShared {
		return library.Prefix, nil
	}
	worldID = strings.TrimSpace(worldID)
	if worldID == "" || strings.ContainsAny(worldID, "/\\") {
		return "", theaterS3LibraryPathError()
	}
	root, err := JoinS3LibraryPrefix(library.Prefix, worldID+"/")
	if err != nil {
		return "", theaterS3LibraryPathError()
	}
	return root, nil
}

func resolveTheaterS3Library(actorID, worldID, channelID string) (*theaterS3LibraryRuntime, error) {
	if _, _, err := requireTheaterPermission(actorID, worldID, channelID, TheaterPermissionView); err != nil {
		return nil, err
	}
	cfg, library, err := theaterS3LibraryConfigSnapshot()
	if err != nil {
		return nil, err
	}
	access := theaterS3LibraryAccessFor(actorID, worldID, channelID, library.Scope)
	if !access.browse {
		return nil, newTheaterError(TheaterErrorPermissionDenied, "没有 S3 素材源访问权限", http.StatusForbidden, map[string]any{"permission": TheaterPermissionResourceUpload})
	}
	root, err := theaterS3LibraryWorldRoot(library, worldID)
	if err != nil {
		return nil, err
	}
	store, storeErr := theaterS3LibraryStoreResolver(cfg.Storage)
	if storeErr != nil || store == nil {
		return nil, newTheaterError(TheaterErrorS3LibraryUnavailable, "S3 存储不可用", http.StatusServiceUnavailable, nil)
	}
	return &theaterS3LibraryRuntime{root: root, scope: library.Scope, sourceID: audioLibrarySourceID(cfg.Storage), store: store, access: access}, nil
}

func GetTheaterS3LibrarySettings(actorID, worldID, channelID string) (*TheaterS3LibrarySettings, error) {
	if _, _, err := requireTheaterPermission(actorID, worldID, channelID, TheaterPermissionView); err != nil {
		return nil, err
	}
	media := normalizeTheaterMediaConfig(theaterMedia.config)
	settings := &TheaterS3LibrarySettings{ImageMaxBytes: media.ImageMaxSizeMB << 20, VideoMaxBytes: media.VideoMaxSizeMB << 20}
	cfg, library, err := theaterS3LibraryConfigSnapshot()
	settings.Scope = library.Scope
	if err != nil {
		return settings, nil
	}
	settings.Enabled = true
	access := theaterS3LibraryAccessFor(actorID, worldID, channelID, library.Scope)
	settings.CanBrowse, settings.CanWrite, settings.CanDelete = access.browse, access.write, access.delete
	if access.browse {
		store, storeErr := theaterS3LibraryStoreResolver(cfg.Storage)
		settings.Available = storeErr == nil && store != nil
	}
	return settings, nil
}

func theaterS3LibraryPathError() error {
	return newTheaterError(TheaterErrorS3LibraryPath, "S3 素材路径无效", http.StatusBadRequest, nil)
}

// cleanTheaterS3LibraryRelative normalizes a client path relative to the
// authorized root. It never accepts traversal, encoded traversal, control
// characters, backslashes or the internal folder marker.
func cleanTheaterS3LibraryRelative(raw string) (string, error) {
	// Spaces are significant in existing S3 keys, including at either end.
	if raw == "" || raw == "/" {
		return "", nil
	}
	if strings.Contains(raw, "\\") {
		return "", theaterS3LibraryPathError()
	}
	lower := strings.ToLower(raw)
	if strings.Contains(lower, "%2e") || strings.Contains(lower, "%2f") || strings.Contains(lower, "%5c") || strings.Contains(lower, "%00") {
		return "", theaterS3LibraryPathError()
	}
	trimmed := strings.Trim(raw, "/")
	if trimmed == "" {
		return "", nil
	}
	parts := strings.Split(trimmed, "/")
	for _, part := range parts {
		if err := validateTheaterS3LibrarySegment(part); err != nil {
			return "", err
		}
	}
	return strings.Join(parts, "/"), nil
}

func validateTheaterS3LibrarySegment(part string) error {
	if part == "" || part == "." || part == ".." || part == theaterS3LibraryFolderMarker || len(part) > theaterS3LibraryMaxNameBytes || !utf8.ValidString(part) {
		return theaterS3LibraryPathError()
	}
	for _, r := range part {
		if unicode.IsControl(r) || r == '/' || r == '\\' {
			return theaterS3LibraryPathError()
		}
	}
	return nil
}

func theaterS3LibraryName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if err := validateTheaterS3LibrarySegment(name); err != nil {
		return "", newTheaterError(TheaterErrorS3LibraryPath, "名称无效", http.StatusBadRequest, nil)
	}
	return name, nil
}

func (runtime *theaterS3LibraryRuntime) dirKey(relative string) (string, error) {
	clean, err := cleanTheaterS3LibraryRelative(relative)
	if err != nil {
		return "", err
	}
	if clean == "" {
		return runtime.root, nil
	}
	key := runtime.root + clean + "/"
	if !strings.HasPrefix(key, runtime.root) {
		return "", theaterS3LibraryPathError()
	}
	return key, nil
}

func (runtime *theaterS3LibraryRuntime) fileKey(relative string) (string, error) {
	clean, err := cleanTheaterS3LibraryRelative(relative)
	if err != nil {
		return "", err
	}
	if clean == "" || strings.HasSuffix(relative, "/") {
		return "", theaterS3LibraryPathError()
	}
	key := runtime.root + clean
	if !strings.HasPrefix(key, runtime.root) || key == runtime.root {
		return "", theaterS3LibraryPathError()
	}
	return key, nil
}

func (runtime *theaterS3LibraryRuntime) relative(key string) string {
	return strings.TrimPrefix(key, runtime.root)
}

func TheaterS3LibraryMediaKind(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".png", ".apng", ".jpg", ".jpeg", ".jfif", ".webp", ".gif":
		return "image"
	case ".webm", ".mp4", ".m4v":
		return "video"
	default:
		return "other"
	}
}

func theaterS3LibraryStoreError(err error) error {
	if err == nil {
		return nil
	}
	var theaterErr *TheaterError
	if errors.As(err, &theaterErr) {
		return theaterErr
	}
	switch {
	case errors.Is(err, audiolibrarybackend.ErrNotFound):
		return newTheaterError(TheaterErrorS3LibraryNotFound, "S3 对象不存在", http.StatusNotFound, nil)
	case errors.Is(err, audiolibrarybackend.ErrETagMismatch):
		return newTheaterError(TheaterErrorS3LibraryConflict, "S3 对象已被外部修改", http.StatusConflict, nil)
	case errors.Is(err, audiolibrarybackend.ErrPermission):
		return newTheaterError(TheaterErrorS3LibraryUnavailable, "S3 拒绝了此操作，请检查存储凭据权限", http.StatusBadGateway, nil)
	case errors.Is(err, audiolibrarybackend.ErrUnavailable):
		return newTheaterError(TheaterErrorS3LibraryUnavailable, "S3 存储不可用", http.StatusServiceUnavailable, nil)
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return newTheaterError(TheaterErrorS3LibraryUnavailable, "S3 请求超时或已取消", http.StatusGatewayTimeout, nil)
	}
	// SDK errors may carry endpoints; never pass them to clients.
	return newTheaterError(TheaterErrorS3LibraryUnavailable, "S3 请求失败", http.StatusBadGateway, nil)
}

func ListTheaterS3Library(actorID, worldID, channelID, rawPrefix, cursor string, limit int) (*TheaterS3LibraryListResult, error) {
	runtime, err := resolveTheaterS3Library(actorID, worldID, channelID)
	if err != nil {
		return nil, err
	}
	prefix, err := runtime.dirKey(rawPrefix)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	result := &TheaterS3LibraryListResult{Prefix: strings.TrimSuffix(runtime.relative(prefix), "/"), Folders: []TheaterS3LibraryFolder{}, Items: []TheaterS3LibraryEntry{}}
	backendCursor, err := decodeTheaterS3LibraryCursor(cursor, prefix)
	if err != nil {
		return nil, err
	}
	seen := map[string]struct{}{}
	appendFolder := func(child string) {
		if !strings.HasPrefix(child, prefix) || child == prefix {
			return
		}
		name := strings.TrimSuffix(strings.TrimPrefix(child, prefix), "/")
		if name == "" || strings.Contains(name, "/") || validateTheaterS3LibrarySegment(name) != nil {
			return
		}
		if _, ok := seen[name]; ok {
			return
		}
		seen[name] = struct{}{}
		result.Folders = append(result.Folders, TheaterS3LibraryFolder{Path: runtime.relative(prefix) + name, Name: name})
	}
	// 隐藏的占位对象可能占满一页；最多连续读取几页，避免向客户端返回空页。
	var listed audiolibrarybackend.ListResult
	for page := 0; page < theaterS3LibraryEmptyPageRetries; page++ {
		listed, err = runtime.store.List(context.Background(), prefix, backendCursor, limit)
		if err != nil {
			if errors.Is(err, audiolibrarybackend.ErrNotFound) {
				return result, nil
			}
			return nil, theaterS3LibraryStoreError(err)
		}
		runtime.appendListing(result, prefix, listed, appendFolder)
		if len(result.Folders)+len(result.Items) > 0 || !listed.IsTruncated || strings.TrimSpace(listed.NextCursor) == "" {
			break
		}
		backendCursor = listed.NextCursor
	}
	result.IsTruncated = listed.IsTruncated && strings.TrimSpace(listed.NextCursor) != ""
	if result.IsTruncated {
		result.NextCursor = encodeTheaterS3LibraryCursor(listed.NextCursor, prefix)
	}
	return result, nil
}

func (runtime *theaterS3LibraryRuntime) appendListing(result *TheaterS3LibraryListResult, prefix string, listed audiolibrarybackend.ListResult, appendFolder func(string)) {
	for _, child := range listed.Prefixes {
		appendFolder(child)
	}
	for _, object := range listed.Objects {
		if !strings.HasPrefix(object.Key, prefix) || object.Key == prefix {
			continue
		}
		remainder := strings.TrimPrefix(object.Key, prefix)
		if separator := strings.IndexByte(remainder, '/'); separator >= 0 {
			// Flat listings from some gateways: derive the child folder.
			appendFolder(prefix + remainder[:separator+1])
			continue
		}
		if validateTheaterS3LibrarySegment(remainder) != nil {
			continue
		}
		result.Items = append(result.Items, TheaterS3LibraryEntry{
			Path: runtime.relative(object.Key), Name: remainder, Kind: TheaterS3LibraryMediaKind(remainder),
			Size: object.Size, LastModified: object.LastModified, ETag: strings.Trim(object.ETag, "\""),
		})
	}
}

// 分页游标对客户端不透明，且不暴露素材源根前缀：V1 marker 改写为相对路径，
// V2 continuation token 原样封装；解码后的 marker 仍受列举前缀约束。
func encodeTheaterS3LibraryCursor(backendCursor, prefix string) string {
	value := "t:" + backendCursor
	if strings.HasPrefix(backendCursor, prefix) {
		value = "k:" + strings.TrimPrefix(backendCursor, prefix)
	}
	return base64.RawURLEncoding.EncodeToString([]byte(value))
}

func decodeTheaterS3LibraryCursor(cursor, prefix string) (string, error) {
	cursor = strings.TrimSpace(cursor)
	if cursor == "" {
		return "", nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	value := string(raw)
	if err != nil || len(raw) > 2048 || !utf8.ValidString(value) || strings.ContainsFunc(value, unicode.IsControl) {
		return "", theaterS3LibraryPathError()
	}
	switch {
	case strings.HasPrefix(value, "k:"):
		return prefix + strings.TrimPrefix(value, "k:"), nil
	case strings.HasPrefix(value, "t:") && len(value) > 2:
		return strings.TrimPrefix(value, "t:"), nil
	default:
		return "", theaterS3LibraryPathError()
	}
}

// ResolveTheaterS3LibraryObject stats one object inside the caller's root.
func ResolveTheaterS3LibraryObject(actorID, worldID, channelID, relative string) (*TheaterS3LibraryObject, error) {
	runtime, err := resolveTheaterS3Library(actorID, worldID, channelID)
	if err != nil {
		return nil, err
	}
	return runtime.object(relative)
}

func (runtime *theaterS3LibraryRuntime) object(relative string) (*TheaterS3LibraryObject, error) {
	key, err := runtime.fileKey(relative)
	if err != nil {
		return nil, err
	}
	info, err := runtime.store.Stat(context.Background(), key)
	if err != nil {
		return nil, theaterS3LibraryStoreError(err)
	}
	name := path.Base(key)
	return &TheaterS3LibraryObject{
		SourceID: runtime.sourceID, Key: key, Path: runtime.relative(key), Name: name,
		Kind: TheaterS3LibraryMediaKind(name), Size: info.Size, ETag: strings.Trim(info.ETag, "\""), store: runtime.store,
	}, nil
}

// Open streams the validated object. The caller closes the reader.
func (object *TheaterS3LibraryObject) Open(ctx context.Context) (io.ReadCloser, error) {
	if object == nil || object.store == nil {
		return nil, newTheaterError(TheaterErrorS3LibraryUnavailable, "S3 存储不可用", http.StatusServiceUnavailable, nil)
	}
	reader, err := object.store.OpenRead(ctx, object.Key)
	if err != nil {
		return nil, theaterS3LibraryStoreError(err)
	}
	return reader, nil
}

// DownloadTo copies at most maxBytes of the object into a local file.
func (object *TheaterS3LibraryObject) DownloadTo(ctx context.Context, target string, maxBytes int64) error {
	if maxBytes > 0 && object.Size > maxBytes {
		return newTheaterError(TheaterErrorResourceLimitExceeded, "S3 对象过大", http.StatusRequestEntityTooLarge, map[string]any{"limitBytes": maxBytes})
	}
	reader, err := object.Open(ctx)
	if err != nil {
		return err
	}
	defer reader.Close()
	file, err := os.Create(target)
	if err != nil {
		return err
	}
	limit := maxBytes
	if limit <= 0 {
		limit = object.Size
	}
	written, copyErr := io.Copy(file, io.LimitReader(reader, limit+1))
	closeErr := file.Close()
	if copyErr != nil {
		return theaterS3LibraryStoreError(copyErr)
	}
	if closeErr != nil {
		return closeErr
	}
	if written > limit {
		return newTheaterError(TheaterErrorResourceLimitExceeded, "S3 对象过大", http.StatusRequestEntityTooLarge, map[string]any{"limitBytes": limit})
	}
	return nil
}

// TheaterS3LibraryPreviewURL signs only existing image/video objects inside
// the authorized root. URLs are for transient previews and must never be
// persisted in scenes, snapshots or replays.
func TheaterS3LibraryPreviewURL(actorID, worldID, channelID, relative string) (string, error) {
	runtime, err := resolveTheaterS3Library(actorID, worldID, channelID)
	if err != nil {
		return "", err
	}
	object, err := runtime.object(relative)
	if err != nil {
		return "", err
	}
	if object.Kind == "other" {
		return "", newTheaterError(TheaterMediaErrorUnsupported, "仅支持预览图片和视频", http.StatusUnsupportedMediaType, nil)
	}
	target, err := runtime.store.PresignedGetURL(context.Background(), object.Key)
	if err != nil {
		return "", theaterS3LibraryStoreError(err)
	}
	return target, nil
}

// TheaterS3LibraryThumbnailSourceLimit caps originals downloaded for previews.
func TheaterS3LibraryThumbnailSourceLimit() int64 {
	return normalizeTheaterMediaConfig(theaterMedia.config).ImageMaxSizeMB << 20
}
