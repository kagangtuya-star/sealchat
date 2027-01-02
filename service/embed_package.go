package service

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"sealchat/model"
	"sealchat/pkg/channelapp"
	"sealchat/utils"
)

// Platform limits for channel app ZIPs; manifests cannot raise them.
const (
	EmbedPackageZipMaxBytes      int64 = 32 << 20
	EmbedPackageExpandedMaxBytes int64 = 256 << 20
	EmbedPackagePublicFileMax    int64 = 128 << 20
	// Default only; deployment validation/reads use ChannelAppRuntimeLimits.
	EmbedPackageWorkerMaxBytes   int64 = channelapp.DefaultMaxSourceBytes
	EmbedPackageManifestMaxBytes int64 = 256 << 10
	EmbedPackageMaxEntries             = 4096
	// Persisted file index stays a bounded JSON column.
	embedPackageFilesJSONMax = 4 << 20

	ChannelAppManifestKind      = "sealchat-channel-app"
	ChannelAppBackendEntry      = "backend/worker.js"
	ChannelAppThreeBuiltinKey   = "three"
	ChannelAppThreeVersion      = "0.185.1"
	channelAppManifestPath      = "manifest.json"
	channelAppFrontendDirPrefix = "frontend/"
)

var (
	ErrEmbedPackageInvalid  = errors.New("应用包无效")
	channelAppIDPattern     = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
	channelAppConfigKeyExpr = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,63}$`)
	windowsDrivePattern     = regexp.MustCompile(`^[A-Za-z]:`)
)

// Capabilities a manifest may request. Frontend ones map onto the existing
// Channel Extension Context; backend ones are stored for round two only.
var ChannelAppFrontendCapabilities = append(append([]string(nil), ChannelExtensionCapabilities...), "backend.call")
var ChannelAppBackendCapabilities = []string{"realtime", "state", "permissions.read", "members.read", "storage.read", "storage.write", "events.subscribe", "events.publish", "messages.send", "secrets.read", "net.fetch", "net.websocket", "external.rest", "external.ws", "platform.reverse"}

type EmbedPackageError struct{ Message string }

func (e *EmbedPackageError) Error() string { return e.Message }
func (e *EmbedPackageError) Unwrap() error { return ErrEmbedPackageInvalid }

func embedPackageErr(format string, args ...any) error {
	return &EmbedPackageError{Message: fmt.Sprintf(format, args...)}
}

type ChannelAppManifestFrontend struct {
	Entry        string   `json:"entry"`
	Capabilities []string `json:"capabilities,omitempty"`
	// Presentation is the author recommendation; channel and personal settings
	// override single fields.
	Presentation *model.WebPresentation `json:"presentation,omitempty"`
}

type ChannelAppManifestBackend struct {
	Entry         string   `json:"entry"`
	DefaultScope  string   `json:"defaultScope,omitempty"`
	Activation    string   `json:"activation,omitempty"`
	Subscriptions []string `json:"subscriptions,omitempty"`
	Capabilities  []string `json:"capabilities,omitempty"`
}

type ChannelAppConfigField struct {
	Type     string `json:"type"`
	Default  any    `json:"default,omitempty"`
	Required bool   `json:"required,omitempty"`
	Secret   bool   `json:"secret,omitempty"`
}

type ChannelAppManifestNetwork struct {
	Origins []string `json:"origins,omitempty"`
}

// ChannelAppManifest is schema v1 (ui/channel-sdk/schema/manifest-v1.schema.json).
type ChannelAppManifest struct {
	SchemaVersion int                              `json:"schemaVersion"`
	Kind          string                           `json:"kind"`
	ID            string                           `json:"id"`
	Name          string                           `json:"name"`
	Version       string                           `json:"version,omitempty"`
	Frontend      *ChannelAppManifestFrontend      `json:"frontend"`
	Backend       *ChannelAppManifestBackend       `json:"backend,omitempty"`
	ConfigSchema  map[string]ChannelAppConfigField `json:"configSchema,omitempty"`
	Network       *ChannelAppManifestNetwork       `json:"network,omitempty"`
	Builtins      map[string]string                `json:"builtins,omitempty"`
	Interop       *ChannelAppInterop               `json:"interop,omitempty"`
}

// EmbedPackageFile is one verified archive entry. Digests are computed while
// reading the entry, never taken from ZIP headers.
type EmbedPackageFile struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	MIME   string `json:"mime,omitempty"`
}

// ValidatedEmbedPackage holds a verified package; frontend bytes are staged
// in StagingDir/<path> for publication and deleted by Cleanup.
type ValidatedEmbedPackage struct {
	Manifest      ChannelAppManifest
	ManifestJSON  []byte
	Hash          string
	PublicHash    string
	Files         []EmbedPackageFile
	FrontendFiles []EmbedPackageFile
	HasBackend    bool
	ExpandedSize  int64
	StagingDir    string
}

func (p *ValidatedEmbedPackage) Cleanup() {
	if p != nil && p.StagingDir != "" {
		_ = os.RemoveAll(p.StagingDir)
	}
}

var embedAssetMIMETypes = map[string]string{
	".html": "text/html; charset=utf-8", ".htm": "text/html; charset=utf-8",
	".js": "text/javascript; charset=utf-8", ".mjs": "text/javascript; charset=utf-8", ".cjs": "text/javascript; charset=utf-8",
	".css": "text/css; charset=utf-8", ".json": "application/json", ".map": "application/json",
	".webmanifest": "application/manifest+json", ".txt": "text/plain; charset=utf-8", ".md": "text/plain; charset=utf-8",
	".xml": "application/xml", ".csv": "text/csv; charset=utf-8",
	".wasm": "application/wasm", ".svg": "image/svg+xml",
	".png": "image/png", ".apng": "image/apng", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif",
	".webp": "image/webp", ".avif": "image/avif", ".ico": "image/x-icon", ".bmp": "image/bmp", ".ktx2": "image/ktx2",
	".woff": "font/woff", ".woff2": "font/woff2", ".ttf": "font/ttf", ".otf": "font/otf",
	".glb": "model/gltf-binary", ".gltf": "model/gltf+json", ".bin": "application/octet-stream",
	".hdr": "image/vnd.radiance", ".exr": "image/x-exr",
	".glsl": "text/plain; charset=utf-8", ".vert": "text/plain; charset=utf-8", ".frag": "text/plain; charset=utf-8", ".wgsl": "text/plain; charset=utf-8",
	".mp3": "audio/mpeg", ".ogg": "audio/ogg", ".oga": "audio/ogg", ".wav": "audio/wav", ".m4a": "audio/mp4", ".flac": "audio/flac", ".opus": "audio/ogg",
	".mp4": "video/mp4", ".webm": "video/webm", ".ogv": "video/ogg",
}

// EmbedAssetMIMEType is an explicit table so results never depend on the host
// OS MIME registry. Unknown types are served as opaque bytes.
func EmbedAssetMIMEType(name string) string {
	if value, ok := embedAssetMIMETypes[strings.ToLower(path.Ext(name))]; ok {
		return value
	}
	return "application/octet-stream"
}

// normalizeEmbedPackagePath rejects every path form that could escape or alias
// another entry on Linux or Windows. It returns the canonical relative path.
func normalizeEmbedPackagePath(name string) (string, error) {
	if name == "" || len(name) > 512 || !utf8.ValidString(name) || strings.ContainsRune(name, '\x00') {
		return "", embedPackageErr("包内路径无效")
	}
	if strings.Contains(name, `\`) || strings.HasPrefix(name, "/") || windowsDrivePattern.MatchString(name) || strings.Contains(name, ":") {
		return "", embedPackageErr("包内路径不能是绝对路径或包含反斜杠：%s", name)
	}
	for _, segment := range strings.Split(strings.TrimSuffix(name, "/"), "/") {
		if segment == "" || segment == "." || segment == ".." {
			return "", embedPackageErr("包内路径不规范：%s", name)
		}
		if strings.HasPrefix(segment, ".") || segment == "node_modules" {
			return "", embedPackageErr("包内不能包含隐藏文件或 node_modules：%s", name)
		}
		for _, r := range segment {
			if r < 0x20 || r == 0x7f || strings.ContainsRune(`<>"|?*%#`, r) {
				return "", embedPackageErr("包内路径包含不允许的字符：%s", name)
			}
		}
	}
	if path.Clean(name) != strings.TrimSuffix(name, "/") {
		return "", embedPackageErr("包内路径不规范：%s", name)
	}
	return strings.TrimSuffix(name, "/"), nil
}

func parseChannelAppManifest(data []byte) (ChannelAppManifest, []byte, error) {
	var manifest ChannelAppManifest
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&manifest); err != nil {
		return manifest, nil, embedPackageErr("manifest.json 不符合 schema v1：%s", sanitizeManifestDecodeError(err))
	}
	if decoder.More() {
		return manifest, nil, embedPackageErr("manifest.json 只能包含一个 JSON 对象")
	}
	if manifest.SchemaVersion != 1 {
		return manifest, nil, embedPackageErr("不支持的 manifest schemaVersion：%d", manifest.SchemaVersion)
	}
	if manifest.Kind != ChannelAppManifestKind {
		return manifest, nil, embedPackageErr("manifest kind 必须是 %s", ChannelAppManifestKind)
	}
	if !channelAppIDPattern.MatchString(manifest.ID) {
		return manifest, nil, embedPackageErr("manifest id 只能使用 1-100 位字母、数字、点、下划线和连字符")
	}
	manifest.Name = strings.TrimSpace(manifest.Name)
	if manifest.Name == "" || utf8.RuneCountInString(manifest.Name) > 100 {
		return manifest, nil, embedPackageErr("manifest name 必须是 1-100 个字符")
	}
	if manifest.Version != "" && (strings.TrimSpace(manifest.Version) == "" || len(manifest.Version) > 100) {
		return manifest, nil, embedPackageErr("manifest version 必须是非空展示字符串")
	}
	if manifest.Frontend == nil || strings.TrimSpace(manifest.Frontend.Entry) == "" {
		return manifest, nil, embedPackageErr("manifest 缺少 frontend.entry")
	}
	if err := validateCapabilityList(manifest.Frontend.Capabilities, ChannelAppFrontendCapabilities, "frontend"); err != nil {
		return manifest, nil, err
	}
	if manifest.Frontend.Presentation != nil {
		if err := manifest.Frontend.Presentation.Validate(); err != nil {
			return manifest, nil, embedPackageErr("frontend.presentation 无效：%s", err.Error())
		}
		presentation := manifest.Frontend.Presentation.Normalized()
		manifest.Frontend.Presentation = &presentation
	}
	if manifest.Backend != nil {
		backend := manifest.Backend
		if backend.Entry != ChannelAppBackendEntry {
			return manifest, nil, embedPackageErr("backend.entry 必须是 %s", ChannelAppBackendEntry)
		}
		if backend.DefaultScope != "" && backend.DefaultScope != model.ChannelAppScopeWorld && backend.DefaultScope != model.ChannelAppScopeChannel {
			return manifest, nil, embedPackageErr("backend.defaultScope 只能是 world 或 channel")
		}
		if backend.Activation != "" && backend.Activation != "on-demand" && backend.Activation != "startup" {
			return manifest, nil, embedPackageErr("backend.activation 只能是 on-demand 或 startup")
		}
		if len(backend.Subscriptions) > 64 {
			return manifest, nil, embedPackageErr("backend.subscriptions 过多")
		}
		for _, name := range backend.Subscriptions {
			if !ChannelEmbedTopicPattern.MatchString(name) {
				return manifest, nil, embedPackageErr("backend.subscriptions 包含无效事件名")
			}
		}
		if err := validateCapabilityList(backend.Capabilities, ChannelAppBackendCapabilities, "backend"); err != nil {
			return manifest, nil, err
		}
		if stringSetContains(backend.Capabilities, "state") && (stringSetContains(manifest.Frontend.Capabilities, "storage.read") || stringSetContains(manifest.Frontend.Capabilities, "storage.write")) {
			return manifest, nil, embedPackageErr("backend.state 不能与前端直接存储权限同时使用")
		}
	}
	if err := validateChannelAppInterop(&manifest); err != nil {
		return manifest, nil, err
	}
	if len(manifest.ConfigSchema) > 64 {
		return manifest, nil, embedPackageErr("configSchema 字段过多")
	}
	for key, field := range manifest.ConfigSchema {
		if !channelAppConfigKeyExpr.MatchString(key) {
			return manifest, nil, embedPackageErr("configSchema 字段名无效：%s", key)
		}
		switch field.Type {
		case "string", "number", "boolean":
		default:
			return manifest, nil, embedPackageErr("configSchema.%s.type 只能是 string/number/boolean", key)
		}
		if field.Secret && (field.Type != "string" || field.Default != nil) {
			return manifest, nil, embedPackageErr("secret 配置 %s 必须是无默认值的 string", key)
		}
		if field.Default != nil && !channelAppConfigValueMatches(field.Type, field.Default) {
			return manifest, nil, embedPackageErr("configSchema.%s.default 类型不匹配", key)
		}
	}
	if manifest.Network != nil {
		if len(manifest.Network.Origins) > 32 {
			return manifest, nil, embedPackageErr("network.origins 过多")
		}
		for _, origin := range manifest.Network.Origins {
			if !validNetworkOrigin(origin) {
				return manifest, nil, embedPackageErr("network.origins 只能是 http(s) origin：%s", origin)
			}
		}
	}
	for key, version := range manifest.Builtins {
		if key != ChannelAppThreeBuiltinKey {
			return manifest, nil, embedPackageErr("不支持的内置库：%s", key)
		}
		if version != ChannelAppThreeVersion {
			return manifest, nil, embedPackageErr("宿主只提供 three %s；请改用自带 bundle", ChannelAppThreeVersion)
		}
	}
	canonical, err := json.Marshal(manifest)
	if err != nil {
		return manifest, nil, embedPackageErr("manifest.json 无法规范化")
	}
	return manifest, canonical, nil
}

func sanitizeManifestDecodeError(err error) string {
	message := err.Error()
	if len(message) > 160 {
		message = message[:160]
	}
	return strings.TrimPrefix(message, "json: ")
}

func validateCapabilityList(values []string, known []string, side string) error {
	if len(values) > 64 {
		return embedPackageErr("%s.capabilities 过多", side)
	}
	seen := map[string]struct{}{}
	for _, value := range values {
		if !HasChannelExtensionCapability(known, value) {
			return embedPackageErr("%s.capabilities 包含未知能力：%s", side, value)
		}
		if _, ok := seen[value]; ok {
			return embedPackageErr("%s.capabilities 重复：%s", side, value)
		}
		seen[value] = struct{}{}
	}
	return nil
}

func channelAppConfigValueMatches(kind string, value any) bool {
	switch kind {
	case "string":
		_, ok := value.(string)
		return ok
	case "number":
		_, ok := value.(float64)
		return ok
	case "boolean":
		_, ok := value.(bool)
		return ok
	}
	return false
}

func validNetworkOrigin(origin string) bool {
	if len(origin) > 200 || (!strings.HasPrefix(origin, "https://") && !strings.HasPrefix(origin, "http://")) {
		return false
	}
	rest := origin[strings.Index(origin, "://")+3:]
	return rest != "" && !strings.ContainsAny(rest, "/?#@ \\")
}

func embedTreeHash(prefix string, files []EmbedPackageFile) string {
	hash := sha256.New()
	_, _ = io.WriteString(hash, prefix)
	for _, file := range files {
		_, _ = fmt.Fprintf(hash, "%s\x00%d\x00%s\n", file.Path, file.Size, file.SHA256)
	}
	return hex.EncodeToString(hash.Sum(nil))
}

// ValidateEmbedPackageZip verifies a channel app ZIP. Limits are enforced on
// the bytes actually read, not on header sizes. The caller must Cleanup.
func ValidateEmbedPackageZip(zipPath string) (*ValidatedEmbedPackage, error) {
	limits := ChannelAppRuntimeLimits()
	info, err := os.Stat(zipPath)
	if err != nil {
		return nil, embedPackageErr("无法读取应用包")
	}
	if info.Size() <= 0 || info.Size() > EmbedPackageZipMaxBytes {
		return nil, embedPackageErr("应用包大小必须在 %d MiB 以内", EmbedPackageZipMaxBytes>>20)
	}
	reader, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, embedPackageErr("不是有效的 ZIP 文件")
	}
	defer reader.Close()
	if len(reader.File) > EmbedPackageMaxEntries {
		return nil, embedPackageErr("应用包条目超过 %d 个", EmbedPackageMaxEntries)
	}
	staging, err := os.MkdirTemp("", "sealchat-embed-package-*")
	if err != nil {
		return nil, err
	}
	result := &ValidatedEmbedPackage{StagingDir: staging}
	fail := func(err error) (*ValidatedEmbedPackage, error) {
		result.Cleanup()
		return nil, err
	}
	seen := map[string]struct{}{}
	folded := map[string]string{}
	var manifestData, workerSource []byte
	for _, entry := range reader.File {
		mode := entry.Mode()
		if mode&os.ModeSymlink != 0 || (!mode.IsRegular() && !mode.IsDir()) {
			return fail(embedPackageErr("应用包不能包含符号链接或特殊文件：%s", entry.Name))
		}
		name, err := normalizeEmbedPackagePath(entry.Name)
		if err != nil {
			return fail(err)
		}
		lower := strings.ToLower(name)
		if previous, ok := folded[lower]; ok && previous != name {
			return fail(embedPackageErr("应用包包含仅大小写不同的路径：%s", name))
		}
		if _, dup := seen[name]; dup {
			return fail(embedPackageErr("应用包包含重复路径：%s", name))
		}
		folded[lower] = name
		if mode.IsDir() || strings.HasSuffix(entry.Name, "/") {
			continue
		}
		seen[name] = struct{}{}
		var limit int64
		switch {
		case name == channelAppManifestPath:
			limit = EmbedPackageManifestMaxBytes
		case name == ChannelAppBackendEntry:
			limit = int64(limits.MaxSourceBytes)
		case strings.HasPrefix(name, channelAppFrontendDirPrefix):
			limit = EmbedPackagePublicFileMax
		default:
			return fail(embedPackageErr("应用包只能包含 manifest.json、frontend/** 与 %s：%s", ChannelAppBackendEntry, name))
		}
		file, err := readEmbedPackageEntry(entry, name, limit, EmbedPackageExpandedMaxBytes-result.ExpandedSize, staging)
		if err != nil {
			return fail(err)
		}
		result.ExpandedSize += file.Size
		switch {
		case name == channelAppManifestPath:
			manifestData, err = os.ReadFile(filepath.Join(staging, filepath.FromSlash(name)))
			if err != nil {
				return fail(err)
			}
			_ = os.Remove(filepath.Join(staging, filepath.FromSlash(name)))
		case name == ChannelAppBackendEntry:
			result.HasBackend = true
			// Backend code is private: it stays only in the private archive.
			workerPath := filepath.Join(staging, filepath.FromSlash(name))
			workerSource, err = os.ReadFile(workerPath)
			_ = os.Remove(workerPath)
			if err != nil {
				return fail(err)
			}
			result.Files = append(result.Files, file)
		default:
			file.MIME = EmbedAssetMIMEType(name)
			result.Files = append(result.Files, file)
			result.FrontendFiles = append(result.FrontendFiles, file)
		}
	}
	if manifestData == nil {
		return fail(embedPackageErr("应用包缺少 manifest.json"))
	}
	manifest, canonical, err := parseChannelAppManifest(manifestData)
	if err != nil {
		return fail(err)
	}
	entry, err := normalizeEmbedPackagePath(manifest.Frontend.Entry)
	if err != nil || !strings.HasPrefix(entry, channelAppFrontendDirPrefix) || !strings.HasSuffix(strings.ToLower(entry), ".html") {
		return fail(embedPackageErr("frontend.entry 必须是 frontend/ 下的 HTML 文件"))
	}
	if _, ok := seen[entry]; !ok {
		return fail(embedPackageErr("frontend.entry 指向的文件不存在：%s", entry))
	}
	manifest.Frontend.Entry = entry
	if (manifest.Backend != nil) != result.HasBackend {
		return fail(embedPackageErr("manifest.backend 与 %s 必须同时存在", ChannelAppBackendEntry))
	}
	var registrations channelapp.Registrations
	if manifest.Backend != nil {
		registrations, err = validateChannelAppWorkerWithLimits(workerSource, limits)
		if err != nil {
			return fail(err)
		}
		if err := checkChannelAppWorkerRegistrations(manifest, registrations); err != nil {
			return fail(err)
		}
	}
	sort.Slice(result.Files, func(i, j int) bool { return result.Files[i].Path < result.Files[j].Path })
	sort.Slice(result.FrontendFiles, func(i, j int) bool { return result.FrontendFiles[i].Path < result.FrontendFiles[j].Path })
	if len(result.FrontendFiles) == 0 {
		return fail(embedPackageErr("应用包没有 frontend 文件"))
	}
	if canonical, err = json.Marshal(manifest); err != nil {
		return fail(err)
	}
	result.Manifest, result.ManifestJSON = manifest, canonical
	manifestSum := sha256.Sum256(canonical)
	result.Hash = embedTreeHash("sealchat-embed-package-v1\n"+hex.EncodeToString(manifestSum[:])+"\n", result.Files)
	result.PublicHash = embedTreeHash("sealchat-embed-public-v1\n", result.FrontendFiles)
	if requestsExternalEndpoints(manifest) {
		cacheExternalEndpoints(result.Hash, registrations)
	}
	return result, nil
}

func readEmbedPackageEntry(entry *zip.File, name string, limit, remaining int64, staging string) (EmbedPackageFile, error) {
	if remaining <= 0 {
		return EmbedPackageFile{}, embedPackageErr("应用包解压后超过 %d MiB", EmbedPackageExpandedMaxBytes>>20)
	}
	source, err := entry.Open()
	if err != nil {
		return EmbedPackageFile{}, embedPackageErr("无法读取包内文件：%s", name)
	}
	defer source.Close()
	target := filepath.Join(staging, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return EmbedPackageFile{}, embedPackageErr("包内路径冲突：%s", name)
	}
	output, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return EmbedPackageFile{}, embedPackageErr("包内路径冲突：%s", name)
	}
	hash := sha256.New()
	max := limit
	if remaining < max {
		max = remaining
	}
	written, copyErr := io.Copy(io.MultiWriter(output, hash), io.LimitReader(source, max+1))
	closeErr := output.Close()
	if copyErr != nil {
		return EmbedPackageFile{}, embedPackageErr("包内文件损坏：%s", name)
	}
	if closeErr != nil {
		return EmbedPackageFile{}, closeErr
	}
	if written > max {
		if max < limit {
			return EmbedPackageFile{}, embedPackageErr("应用包解压后超过 %d MiB", EmbedPackageExpandedMaxBytes>>20)
		}
		return EmbedPackageFile{}, embedPackageErr("包内文件过大：%s", name)
	}
	return EmbedPackageFile{Path: name, Size: written, SHA256: hex.EncodeToString(hash.Sum(nil))}, nil
}

// StoreEmbedPackage keeps the original ZIP privately, publishes the public
// tree once per publicHash, then inserts the immutable package row. Remote I/O
// happens before the short insert; a failed publication never becomes a row.
func StoreEmbedPackage(ctx context.Context, validated *ValidatedEmbedPackage, zipPath, actorID string) (*model.EmbedPackageModel, error) {
	if validated == nil {
		return nil, ErrEmbedPackageInvalid
	}
	existing, err := model.EmbedPackageGetByHash(validated.Hash)
	if err != nil {
		return nil, err
	}
	if existing != nil && existing.GCNotBefore >= 0 {
		if existing.GCNotBefore > 0 {
			err = model.GetDB().Model(existing).UpdateColumn("gc_not_before", 0).Error
			existing.GCNotBefore = 0
		}
		return existing, err
	}
	mgr := GetStorageManager()
	if mgr == nil {
		return nil, errors.New("存储尚未初始化")
	}
	root, err := mgr.EmbedPackagePrivateRoot()
	if err != nil {
		return nil, err
	}
	privatePath := filepath.Join(root, validated.Hash+".zip")
	if err := copyFileIfAbsent(zipPath, privatePath); err != nil {
		return nil, err
	}
	publication, err := ensureEmbedPublicTree(ctx, validated.PublicHash, validated.FrontendFiles, validated.StagingDir)
	if err != nil {
		return nil, err
	}
	filesJSON, err := json.Marshal(validated.Files)
	if err != nil || len(filesJSON) > embedPackageFilesJSONMax {
		return nil, embedPackageErr("应用包文件索引过大")
	}
	publicationJSON, _ := json.Marshal(publication)
	if existing != nil {
		// A failed sweep may already have removed files. Only revive the row
		// after the archive and a complete public tree are available again.
		if err := model.GetDB().Model(existing).Updates(map[string]any{"gc_not_before": 0, "private_archive_path": privatePath, "publication_json": string(publicationJSON)}).Error; err != nil {
			return nil, err
		}
		return model.EmbedPackageGetByHash(validated.Hash)
	}
	var size int64
	if info, statErr := os.Stat(privatePath); statErr == nil {
		size = info.Size()
	}
	backendEntry := ""
	if validated.Manifest.Backend != nil {
		backendEntry = validated.Manifest.Backend.Entry
	}
	return model.EmbedPackageCreate(&model.EmbedPackageModel{
		Hash: validated.Hash, PublicHash: validated.PublicHash, AppID: validated.Manifest.ID,
		Name: validated.Manifest.Name, Version: validated.Manifest.Version,
		FrontendEntry: validated.Manifest.Frontend.Entry, BackendEntry: backendEntry,
		ManifestJSON: string(validated.ManifestJSON), FilesJSON: string(filesJSON),
		PrivateArchivePath: privatePath, PublicationJSON: string(publicationJSON), Size: size,
		CreatedBy: actorID,
	})
}

func copyFileIfAbsent(source, target string) error {
	if _, err := os.Stat(target); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	tmp := target + ".tmp-" + utils.NewID()
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	output, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(output, input); err != nil {
		output.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := output.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// EmbedPackageManifest decodes the stored canonical manifest.
func EmbedPackageManifest(pkg *model.EmbedPackageModel) (ChannelAppManifest, error) {
	var manifest ChannelAppManifest
	if pkg == nil {
		return manifest, ErrEmbedPackageInvalid
	}
	err := json.Unmarshal([]byte(pkg.ManifestJSON), &manifest)
	if manifest.Frontend == nil {
		manifest.Frontend = &ChannelAppManifestFrontend{}
	}
	return manifest, err
}

// EmbedPackagePublicFiles returns only the public frontend index.
func EmbedPackagePublicFiles(pkg *model.EmbedPackageModel) map[string]EmbedPackageFile {
	result := map[string]EmbedPackageFile{}
	if pkg == nil {
		return result
	}
	var files []EmbedPackageFile
	if err := json.Unmarshal([]byte(pkg.FilesJSON), &files); err != nil {
		return result
	}
	for _, file := range files {
		if strings.HasPrefix(file.Path, channelAppFrontendDirPrefix) {
			result[strings.TrimPrefix(file.Path, channelAppFrontendDirPrefix)] = file
		}
	}
	return result
}

// validateChannelAppWorker compiles backend/worker.js with source maps
// disabled and runs its module initialization once against a host that
// rejects every call, so a package that cannot start in Goja is refused
// before it becomes a code source.
func validateChannelAppWorker(source []byte) (channelapp.Registrations, error) {
	return validateChannelAppWorkerWithLimits(source, ChannelAppRuntimeLimits())
}

func validateChannelAppWorkerWithLimits(source []byte, limits channelapp.Limits) (channelapp.Registrations, error) {
	program, err := channelapp.Compile(ChannelAppBackendEntry, source, limits)
	if err != nil {
		return channelapp.Registrations{}, embedPackageErr("%s 无法编译：%s", ChannelAppBackendEntry, channelAppWorkerErrorText(err))
	}
	registrations, err := channelapp.Validate(program, limits)
	if err != nil {
		return registrations, embedPackageErr("%s 初始化失败：%s", ChannelAppBackendEntry, channelAppWorkerErrorText(err))
	}
	return registrations, nil
}

func channelAppWorkerErrorText(err error) string {
	message := err.Error()
	if len(message) > 300 {
		message = message[:300]
	}
	return message
}

// checkChannelAppWorkerRegistrations keeps handlers consistent with the
// manifest: events come only from declared subscriptions, external entries
// need their declared capability.
func checkChannelAppWorkerRegistrations(manifest ChannelAppManifest, registrations channelapp.Registrations) error {
	backend := *manifest.Backend
	interopHandlers := map[string]bool{}
	if manifest.Interop != nil {
		for appID, item := range manifest.Interop.Imports {
			for _, topic := range item.Events {
				interopHandlers[channelapp.InteropEventTopic(appID, topic)] = true
			}
		}
		if manifest.Interop.Exports != nil {
			for name := range manifest.Interop.Exports.RPC {
				if !stringSetContains(registrations.RPC, name) {
					return embedPackageErr("interop.exports.rpc 声明了 %s，但 %s 未注册该 RPC", name, ChannelAppBackendEntry)
				}
			}
		}
	}
	for _, topic := range registrations.Events {
		if strings.HasPrefix(topic, "interop:") {
			if !interopHandlers[topic] {
				return embedPackageErr("%s 订阅了未在 interop.imports 声明的应用事件：%s", ChannelAppBackendEntry, strings.TrimPrefix(topic, "interop:"))
			}
			continue
		}
		if !stringSetContains(backend.Subscriptions, topic) {
			return embedPackageErr("%s 订阅了未在 backend.subscriptions 声明的事件：%s", ChannelAppBackendEntry, topic)
		}
	}
	if len(registrations.ExternalREST) > 0 && !stringSetContains(backend.Capabilities, "external.rest") {
		return embedPackageErr("%s 注册了 external.rest，但 backend.capabilities 未声明 external.rest", ChannelAppBackendEntry)
	}
	if len(registrations.ExternalWS) > 0 && !stringSetContains(backend.Capabilities, "external.ws") {
		return embedPackageErr("%s 注册了 external.ws，但 backend.capabilities 未声明 external.ws", ChannelAppBackendEntry)
	}
	return nil
}

// ReadChannelAppWorker reads backend/worker.js from the private archive and
// verifies it against the digest recorded at validation.
func ReadChannelAppWorker(pkg *model.EmbedPackageModel) ([]byte, error) {
	return readChannelAppWorker(pkg, ChannelAppRuntimeLimits())
}

func readChannelAppWorker(pkg *model.EmbedPackageModel, limits channelapp.Limits) ([]byte, error) {
	limit := int64(limits.MaxSourceBytes)
	if pkg == nil || pkg.BackendEntry != ChannelAppBackendEntry || pkg.PrivateArchivePath == "" {
		return nil, ErrChannelAppNotFound
	}
	var files []EmbedPackageFile
	if err := json.Unmarshal([]byte(pkg.FilesJSON), &files); err != nil {
		return nil, err
	}
	expected := ""
	for _, file := range files {
		if file.Path == ChannelAppBackendEntry {
			expected = file.SHA256
		}
	}
	if expected == "" {
		return nil, ErrChannelAppNotFound
	}
	reader, err := zip.OpenReader(pkg.PrivateArchivePath)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	for _, entry := range reader.File {
		name, err := normalizeEmbedPackagePath(entry.Name)
		if err != nil || name != ChannelAppBackendEntry {
			continue
		}
		handle, err := entry.Open()
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(io.LimitReader(handle, limit+1))
		_ = handle.Close()
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(data)
		if int64(len(data)) > limit || hex.EncodeToString(sum[:]) != expected {
			return nil, errors.New("backend worker digest mismatch")
		}
		return data, nil
	}
	return nil, ErrChannelAppNotFound
}
