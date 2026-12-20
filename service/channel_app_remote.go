package service

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"sealchat/model"
	"sealchat/utils"
)

const (
	ChannelAppReleaseManifestKind     = "sealchat-channel-app-release"
	ChannelAppDefaultReleaseAssetName = "sealchat-app.json"
	ChannelAppRegistryIndexKind       = "sealchat-app-registry"

	channelAppRemoteManifestMaxBytes = EmbedPackageManifestMaxBytes // 256 KiB
	channelAppRemoteManifestTimeout  = 25 * time.Second
	channelAppRemoteZipTimeout       = 3 * time.Minute
	channelAppRemoteRedirectMax      = 5
)

// Test-only hooks; never set in production.
var (
	channelAppRemoteTestTransport    http.RoundTripper
	channelAppRemoteAllowHTTPForTest bool
)

// ChannelAppReleaseAuthor describes an author in release / marketplace metadata.
type ChannelAppReleaseAuthor struct {
	Name  string `json:"name"`
	URL   string `json:"url,omitempty"`
	Email string `json:"email,omitempty"`
}

// ChannelAppReleaseCompatibility records host compatibility constraints.
type ChannelAppReleaseCompatibility struct {
	ManifestSchemaVersion int    `json:"manifestSchemaVersion,omitempty"`
	MinSealChatVersion    string `json:"minSealChatVersion,omitempty"`
	MaxSealChatVersion    string `json:"maxSealChatVersion,omitempty"`
}

// ChannelAppReleaseInteropDep is a preview-only summary of interop imports.
type ChannelAppReleaseInteropDep struct {
	AppID      string `json:"appId"`
	Required   bool   `json:"required,omitempty"`
	APIVersion string `json:"apiVersion,omitempty"`
}

// ChannelAppReleaseInterop is a preview-only summary of interop metadata.
type ChannelAppReleaseInterop struct {
	APIVersion   string                        `json:"apiVersion,omitempty"`
	Dependencies []ChannelAppReleaseInteropDep `json:"dependencies,omitempty"`
}

// ChannelAppReleaseRuntime summarizes package runtime traits for preview/market.
// The authoritative runtime permissions always come from manifest.json inside the ZIP.
type ChannelAppReleaseRuntime struct {
	HasBackend           bool                      `json:"hasBackend,omitempty"`
	DefaultScope         string                    `json:"defaultScope,omitempty"`
	FrontendCapabilities []string                  `json:"frontendCapabilities,omitempty"`
	BackendCapabilities  []string                  `json:"backendCapabilities,omitempty"`
	Interop              *ChannelAppReleaseInterop `json:"interop,omitempty"`
}

// ChannelAppReleaseMarketplace holds optional metadata reserved for future
// marketplace presentation and discovery.
type ChannelAppReleaseMarketplace struct {
	Authors     []ChannelAppReleaseAuthor `json:"authors,omitempty"`
	Homepage    string                    `json:"homepage,omitempty"`
	Repository  string                    `json:"repository,omitempty"`
	Bugs        string                    `json:"bugs,omitempty"`
	License     string                    `json:"license,omitempty"`
	Icon        string                    `json:"icon,omitempty"`
	Screenshots []string                  `json:"screenshots,omitempty"`
	Category    string                    `json:"category,omitempty"`
	Tags        []string                  `json:"tags,omitempty"`
}

// ChannelAppReleaseManifest is the FVTT-style external release manifest
// (default asset name: sealchat-app.json) hosted alongside the app ZIP.
type ChannelAppReleaseManifest struct {
	SchemaVersion int                             `json:"schemaVersion"`
	Kind          string                          `json:"kind"`
	ID            string                          `json:"id"`
	Name          string                          `json:"name"`
	Version       string                          `json:"version"`
	Summary       string                          `json:"summary,omitempty"`
	Description   string                          `json:"description,omitempty"`
	ManifestURL   string                          `json:"manifestUrl,omitempty"`
	DownloadURL   string                          `json:"downloadUrl"`
	SHA256        string                          `json:"sha256,omitempty"`
	Size          int64                           `json:"size,omitempty"`
	PackageHash   string                          `json:"packageHash,omitempty"`
	ReleaseURL    string                          `json:"releaseUrl,omitempty"`
	Changelog     string                          `json:"changelog,omitempty"`
	PublishedAt   string                          `json:"publishedAt,omitempty"`
	Prerelease    bool                            `json:"prerelease,omitempty"`
	Compatibility *ChannelAppReleaseCompatibility `json:"compatibility,omitempty"`
	Runtime       *ChannelAppReleaseRuntime       `json:"runtime,omitempty"`
	Marketplace   *ChannelAppReleaseMarketplace   `json:"marketplace,omitempty"`
}

// ChannelAppRegistryEntry and ChannelAppRegistryIndex reserve the federated
// marketplace index contract (Registry Index -> ManifestURL -> ZIP) for future use.
type ChannelAppRegistryEntry struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Summary       string   `json:"summary,omitempty"`
	Icon          string   `json:"icon,omitempty"`
	Category      string   `json:"category,omitempty"`
	Tags          []string `json:"tags,omitempty"`
	Author        string   `json:"author,omitempty"`
	Verified      bool     `json:"verified,omitempty"`
	LatestVersion string   `json:"latestVersion,omitempty"`
	ManifestURL   string   `json:"manifestUrl"`
}

type ChannelAppRegistryIndex struct {
	SchemaVersion int                       `json:"schemaVersion"`
	Kind          string                    `json:"kind"`
	ID            string                    `json:"id"`
	Name          string                    `json:"name"`
	Description   string                    `json:"description,omitempty"`
	UpdatedAt     string                    `json:"updatedAt,omitempty"`
	Apps          []ChannelAppRegistryEntry `json:"apps"`
}

// ChannelAppSourceMeta stores non-indexed remote/marketplace provenance and
// update preferences on WorldChannelAppModel and ChannelIFormTemplateModel.
type ChannelAppSourceMeta struct {
	RegistryID           string `json:"registryId,omitempty"`
	ListingID            string `json:"listingId,omitempty"`
	InstalledReleaseURL  string `json:"installedReleaseUrl,omitempty"`
	InstalledDownloadURL string `json:"installedDownloadUrl,omitempty"`
	InstalledZipSHA256   string `json:"installedZipSha256,omitempty"`
	InstalledVersion     string `json:"installedVersion,omitempty"`
	InstalledPublishedAt int64  `json:"installedPublishedAt,omitempty"`
	AutoCheck            *bool  `json:"autoCheck,omitempty"`
	PinnedVersion        string `json:"pinnedVersion,omitempty"`
	PreviousPackageHash  string `json:"previousPackageHash,omitempty"`
	PreviousVersion      string `json:"previousVersion,omitempty"`
	LastNotifiedVersion  string `json:"lastNotifiedVersion,omitempty"`
}

func parseChannelAppSourceMeta(raw string) ChannelAppSourceMeta {
	var meta ChannelAppSourceMeta
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &meta)
	}
	return meta
}

func encodeChannelAppSourceMeta(meta ChannelAppSourceMeta) string {
	data, err := json.Marshal(meta)
	if err != nil {
		return ""
	}
	return string(data)
}

func (m ChannelAppSourceMeta) autoCheckEnabled(hasManifestURL bool) bool {
	if !hasManifestURL {
		return false
	}
	if m.AutoCheck == nil {
		return true
	}
	return *m.AutoCheck
}

// ChannelAppRemotePreviewDTO is returned by preview endpoints before downloading
// and installing an app from a remote URL.
type ChannelAppRemotePreviewDTO struct {
	InputURL            string                        `json:"inputUrl"`
	ResolvedKind        string                        `json:"resolvedKind"` // "manifest" | "direct-zip"
	ManifestURL         string                        `json:"manifestUrl,omitempty"`
	DownloadURL         string                        `json:"downloadUrl"`
	ID                  string                        `json:"id,omitempty"`
	Name                string                        `json:"name,omitempty"`
	Version             string                        `json:"version,omitempty"`
	Summary             string                        `json:"summary,omitempty"`
	Description         string                        `json:"description,omitempty"`
	ReleaseURL          string                        `json:"releaseUrl,omitempty"`
	Changelog           string                        `json:"changelog,omitempty"`
	PublishedAt         int64                         `json:"publishedAt,omitempty"`
	Prerelease          bool                          `json:"prerelease,omitempty"`
	SHA256              string                        `json:"sha256,omitempty"`
	Size                int64                         `json:"size,omitempty"`
	UsedMirror          bool                          `json:"usedMirror"`
	MirrorAvailable     bool                          `json:"mirrorAvailable"`
	Compatible          bool                          `json:"compatible"`
	CompatibilityReason string                        `json:"compatibilityReason,omitempty"`
	Runtime             *ChannelAppReleaseRuntime     `json:"runtime,omitempty"`
	Marketplace         *ChannelAppReleaseMarketplace `json:"marketplace,omitempty"`
	ExistingID          string                        `json:"existingId,omitempty"`
	ExistingName        string                        `json:"existingName,omitempty"`
	ExistingVersion     string                        `json:"existingVersion,omitempty"`
	HasUpdate           bool                          `json:"hasUpdate,omitempty"`
	Warnings            []string                      `json:"warnings,omitempty"`
}

// ChannelAppResolvedRemoteSource captures metadata from a completed remote download.
type ChannelAppResolvedRemoteSource struct {
	SourceType  string
	ManifestURL string
	Manifest    *ChannelAppReleaseManifest
	ManifestRaw []byte
	DownloadURL string
	ZipSHA256   string
	UsedMirror  bool
	ETag        string
	LastMod     string
	RegistryID  string
	ListingID   string
}

func channelAppDownloadProxy() string {
	cfg := utils.GetConfig()
	if cfg == nil {
		return "https://sealchat-update.aivu.top/"
	}
	if p := strings.TrimSpace(cfg.ChannelApp.DownloadProxy); p != "" {
		return p
	}
	return strings.TrimSpace(cfg.UpdateCheck.DownloadProxy)
}

func isGitHubAcceleratableHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	return h == "github.com" || h == "raw.githubusercontent.com" || h == "gist.githubusercontent.com"
}

func validateChannelAppRemoteURL(raw string) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 1024 {
		return nil, channelAppInvalid("应用链接不能为空且长度不能超过 1024 字符")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Hostname() == "" || parsed.User != nil {
		return nil, channelAppInvalid("应用链接格式无效")
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "https" && !(channelAppRemoteAllowHTTPForTest && scheme == "http") {
		return nil, channelAppInvalid("应用链接必须使用 HTTPS 协议")
	}
	return parsed, nil
}

func buildChannelAppMirrorURL(proxy, source string) (string, bool) {
	proxy = strings.TrimSpace(proxy)
	if proxy == "" {
		return "", false
	}
	srcURL, err := url.Parse(source)
	if err != nil || !isGitHubAcceleratableHost(srcURL.Hostname()) {
		return "", false
	}
	proxyURL, err := url.Parse(proxy)
	if err != nil || proxyURL.Host == "" {
		return "", false
	}
	if proxyURL.Scheme != "https" {
		return "", false
	}
	return strings.TrimRight(proxy, "/") + "/" + source, true
}

func channelAppRemoteTransport() http.RoundTripper {
	if channelAppRemoteTestTransport != nil {
		return channelAppRemoteTestTransport
	}
	return channelAppHTTPTransport
}

func newChannelAppRemoteClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:   timeout,
		Transport: channelAppRemoteTransport(),
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= channelAppRemoteRedirectMax {
				return errors.New("远程链接重定向次数过多")
			}
			scheme := strings.ToLower(req.URL.Scheme)
			if scheme != "https" && !(channelAppRemoteAllowHTTPForTest && scheme == "http") {
				return errors.New("远程链接不能重定向到非 HTTPS 地址")
			}
			if req.URL.User != nil {
				return errors.New("远程链接重定向目标无效")
			}
			return nil
		},
	}
}

// normalizeRemoteAppInputURL turns common GitHub repository / release URLs into
// their canonical sealchat-app.json URL while preserving explicit JSON or ZIP URLs.
func normalizeRemoteAppInputURL(raw string) (normalizedURL string, isDirectZipHint bool, normalizedFromRepo bool, err error) {
	parsed, err := validateChannelAppRemoteURL(raw)
	if err != nil {
		return "", false, false, err
	}
	cleanURL := parsed.String()
	lowerPath := strings.ToLower(parsed.Path)
	if strings.HasSuffix(lowerPath, ".zip") {
		return cleanURL, true, false, nil
	}
	if strings.EqualFold(parsed.Hostname(), "github.com") {
		segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
		if len(segments) >= 2 && segments[0] != "" && segments[1] != "" {
			owner := segments[0]
			repo := strings.TrimSuffix(segments[1], ".git")
			if len(segments) == 2 {
				return fmt.Sprintf("https://github.com/%s/%s/releases/latest/download/%s", owner, repo, ChannelAppDefaultReleaseAssetName), false, true, nil
			}
			if len(segments) == 3 && strings.EqualFold(segments[2], "releases") {
				return fmt.Sprintf("https://github.com/%s/%s/releases/latest/download/%s", owner, repo, ChannelAppDefaultReleaseAssetName), false, true, nil
			}
			if len(segments) == 4 && strings.EqualFold(segments[2], "releases") && strings.EqualFold(segments[3], "latest") {
				return fmt.Sprintf("https://github.com/%s/%s/releases/latest/download/%s", owner, repo, ChannelAppDefaultReleaseAssetName), false, true, nil
			}
			if len(segments) == 5 && strings.EqualFold(segments[2], "releases") && strings.EqualFold(segments[3], "tag") && segments[4] != "" {
				return fmt.Sprintf("https://github.com/%s/%s/releases/download/%s/%s", owner, repo, url.PathEscape(segments[4]), ChannelAppDefaultReleaseAssetName), false, true, nil
			}
		}
	}
	return cleanURL, false, false, nil
}

type remoteFetchResult struct {
	Body         []byte
	ContentType  string
	StatusCode   int
	ETag         string
	LastModified string
	NotModified  bool
	UsedMirror   bool
	FromPreview  bool
}

type remotePreviewKey struct {
	url    string
	mirror bool
}

type remotePreviewEntry struct {
	release ChannelAppExpectedRelease
	payload remoteFetchResult
	expires time.Time
}

var remotePreviews = struct {
	sync.Mutex
	entries map[remotePreviewKey]remotePreviewEntry
}{entries: make(map[remotePreviewKey]remotePreviewEntry)}

func rememberRemotePreview(key remotePreviewKey, manifest *ChannelAppReleaseManifest, fetched *remoteFetchResult) {
	remotePreviews.Lock()
	defer remotePreviews.Unlock()
	delete(remotePreviews.entries, key)
	if manifest.SHA256 == "" {
		return
	}
	// Bound retained manifest bodies to 32 x 256 KiB.
	if len(remotePreviews.entries) >= 32 {
		var oldest remotePreviewKey
		for k, entry := range remotePreviews.entries {
			if oldest.url == "" || entry.expires.Before(remotePreviews.entries[oldest].expires) {
				oldest = k
			}
		}
		delete(remotePreviews.entries, oldest)
	}
	remotePreviews.entries[key] = remotePreviewEntry{
		release: ChannelAppExpectedRelease{ID: manifest.ID, Version: manifest.Version, SHA256: manifest.SHA256},
		payload: remoteFetchResult{Body: bytes.Clone(fetched.Body), UsedMirror: fetched.UsedMirror, FromPreview: true},
		expires: time.Now().Add(2 * time.Minute),
	}
}

func cachedRemotePreview(key remotePreviewKey, expected *ChannelAppExpectedRelease) *remoteFetchResult {
	remotePreviews.Lock()
	defer remotePreviews.Unlock()
	entry, ok := remotePreviews.entries[key]
	if !ok || expected == nil || entry.release != *expected || !time.Now().Before(entry.expires) {
		return nil
	}
	entry.payload.Body = bytes.Clone(entry.payload.Body)
	return &entry.payload
}

type remoteMirrorFailure struct {
	mirror string
	direct error
}

func (e *remoteMirrorFailure) Error() string {
	return e.mirror + "；" + formatRemoteFetchError("源站请求失败", e.direct).Error()
}

func (e *remoteMirrorFailure) Unwrap() error { return e.direct }

func doRemoteRequestWithMirror(ctx context.Context, rawURL string, useMirror bool, timeout time.Duration, etag, lastModified string) (*http.Response, bool, error) {
	client := newChannelAppRemoteClient(timeout)
	doOne := func(targetURL string, sendConditional bool) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "SealChat-ChannelApp-Installer/1")
		req.Header.Set("Accept", "application/json, application/zip, application/octet-stream;q=0.9, */*;q=0.8")
		if sendConditional {
			if strings.TrimSpace(etag) != "" {
				req.Header.Set("If-None-Match", strings.TrimSpace(etag))
			}
			if strings.TrimSpace(lastModified) != "" {
				req.Header.Set("If-Modified-Since", strings.TrimSpace(lastModified))
			}
		}
		return client.Do(req)
	}

	var mirrorFailure string
	if useMirror {
		if mirrorURL, ok := buildChannelAppMirrorURL(channelAppDownloadProxy(), rawURL); ok {
			resp, err := doOne(mirrorURL, true)
			if err == nil && (resp.StatusCode == http.StatusNotModified || (resp.StatusCode >= 200 && resp.StatusCode < 300)) {
				return resp, true, nil
			}
			if err != nil {
				mirrorFailure = formatRemoteFetchError("镜像请求失败", err).Error()
			} else {
				mirrorFailure = fmt.Sprintf("镜像返回 HTTP %d", resp.StatusCode)
			}
			if resp != nil && resp.Body != nil {
				_ = resp.Body.Close()
			}
			// Mirror failed or rejected the target: fall back to direct source URL.
		}
	}

	resp, err := doOne(rawURL, true)
	if err != nil {
		if mirrorFailure != "" {
			return nil, false, &remoteMirrorFailure{mirrorFailure, err}
		}
		return nil, false, err
	}
	if mirrorFailure != "" && resp.StatusCode >= 400 {
		resp.Body.Close()
		return nil, false, fmt.Errorf("%s；源站返回 HTTP %d", mirrorFailure, resp.StatusCode)
	}
	return resp, false, nil
}

func fetchRemoteSmallPayload(ctx context.Context, rawURL string, useMirror bool, etag, lastModified string) (*remoteFetchResult, error) {
	return fetchRemoteManifest(ctx, rawURL, useMirror, etag, lastModified, nil)
}

func fetchRemoteManifest(ctx context.Context, rawURL string, useMirror bool, etag, lastModified string, expected *ChannelAppExpectedRelease) (*remoteFetchResult, error) {
	if _, err := validateChannelAppRemoteURL(rawURL); err != nil {
		return nil, err
	}
	resp, usedMirror, err := doRemoteRequestWithMirror(ctx, rawURL, useMirror, channelAppRemoteManifestTimeout, etag, lastModified)
	if expected != nil && ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
		// A failed mirror followed by a direct request already made two attempts.
		var both *remoteMirrorFailure
		if !errors.As(err, &both) {
			resp, usedMirror, err = doRemoteRequestWithMirror(ctx, rawURL, useMirror, channelAppRemoteManifestTimeout, etag, lastModified)
		}
		if ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
			if cached := cachedRemotePreview(remotePreviewKey{rawURL, useMirror}, expected); cached != nil {
				return cached, nil
			}
		}
	}
	if err != nil {
		return nil, formatRemoteFetchError("拉取远程应用清单失败", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified {
		return &remoteFetchResult{
			StatusCode:   resp.StatusCode,
			ETag:         resp.Header.Get("ETag"),
			LastModified: resp.Header.Get("Last-Modified"),
			NotModified:  true,
			UsedMirror:   usedMirror,
		}, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, channelAppInvalid("远程链接返回状态码 HTTP %d", resp.StatusCode)
	}
	ct := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type")))
	if strings.Contains(ct, "application/zip") || strings.Contains(ct, "application/x-zip") {
		return &remoteFetchResult{
			ContentType: ct,
			StatusCode:  resp.StatusCode,
			UsedMirror:  usedMirror,
		}, nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, channelAppRemoteManifestMaxBytes+1))
	if err != nil {
		return nil, formatRemoteFetchError("读取远程清单内容失败", err)
	}
	if len(data) >= 4 && data[0] == 'P' && data[1] == 'K' && data[2] == 0x03 && data[3] == 0x04 {
		return &remoteFetchResult{
			ContentType: "application/zip",
			StatusCode:  resp.StatusCode,
			UsedMirror:  usedMirror,
		}, nil
	}
	if int64(len(data)) > channelAppRemoteManifestMaxBytes {
		return nil, channelAppInvalid("远程清单文件超过 %d KiB 上限", channelAppRemoteManifestMaxBytes>>10)
	}
	return &remoteFetchResult{
		Body:         data,
		ContentType:  ct,
		StatusCode:   resp.StatusCode,
		ETag:         resp.Header.Get("ETag"),
		LastModified: resp.Header.Get("Last-Modified"),
		UsedMirror:   usedMirror,
	}, nil
}

func downloadRemoteZipToTempFile(ctx context.Context, rawURL string, useMirror bool, expectedSize int64, expectedSHA256 string) (zipPath, actualSHA256 string, usedMirror bool, err error) {
	if _, err := validateChannelAppRemoteURL(rawURL); err != nil {
		return "", "", false, err
	}
	if expectedSize > EmbedPackageZipMaxBytes {
		return "", "", false, channelAppInvalid("应用包大小超过 %d MiB 上限", EmbedPackageZipMaxBytes>>20)
	}
	expectedSHA256 = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(expectedSHA256)), "sha256:")
	if expectedSHA256 != "" && !model.ValidEmbedPackageHash(expectedSHA256) {
		return "", "", false, channelAppInvalid("发布清单中的 sha256 格式无效")
	}

	resp, mirrorUsed, err := doRemoteRequestWithMirror(ctx, rawURL, useMirror, channelAppRemoteZipTimeout, "", "")
	if err != nil {
		return "", "", false, formatRemoteFetchError("下载远程应用包失败", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", mirrorUsed, channelAppInvalid("下载应用包失败（HTTP %d）", resp.StatusCode)
	}
	if resp.ContentLength > EmbedPackageZipMaxBytes {
		return "", "", mirrorUsed, channelAppInvalid("应用包大小超过 %d MiB 上限", EmbedPackageZipMaxBytes>>20)
	}

	tmp, err := os.CreateTemp("", "sealchat-remote-app-*.zip")
	if err != nil {
		return "", "", mirrorUsed, err
	}
	tmpPath := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpPath) }

	hasher := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(tmp, hasher), io.LimitReader(resp.Body, EmbedPackageZipMaxBytes+1))
	closeErr := tmp.Close()
	if copyErr != nil {
		cleanup()
		return "", "", mirrorUsed, formatRemoteFetchError("下载应用包中断", copyErr)
	}
	if closeErr != nil {
		cleanup()
		return "", "", mirrorUsed, closeErr
	}
	if written <= 0 || written > EmbedPackageZipMaxBytes {
		cleanup()
		return "", "", mirrorUsed, channelAppInvalid("应用包大小必须在 1 字节到 %d MiB 之间", EmbedPackageZipMaxBytes>>20)
	}
	if expectedSize > 0 && written != expectedSize {
		cleanup()
		return "", "", mirrorUsed, channelAppInvalid("下载的应用包大小与清单不一致（实际 %d 字节，预期 %d 字节）", written, expectedSize)
	}
	actual := hex.EncodeToString(hasher.Sum(nil))
	if expectedSHA256 != "" && actual != expectedSHA256 {
		cleanup()
		return "", "", mirrorUsed, channelAppInvalid("应用包 SHA-256 校验失败，可能已损坏或被篡改")
	}
	return tmpPath, actual, mirrorUsed, nil
}

func formatRemoteFetchError(prefix string, err error) error {
	if err == nil {
		return nil
	}
	var both *remoteMirrorFailure
	if errors.As(err, &both) {
		return channelAppInvalid("%s：%s", prefix, both.Error())
	}
	var invalid *ChannelAppInvalidError
	if errors.As(err, &invalid) {
		return invalid
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return channelAppInvalid("%s：请求超时", prefix)
	}
	var requestErr *url.Error
	if errors.As(err, &requestErr) {
		err = requestErr.Err
	}
	text := err.Error()
	if strings.Contains(text, "PERMISSION_DENIED") || strings.Contains(text, "not allowed") {
		return channelAppInvalid("%s：不允许访问内网或受限网络地址", prefix)
	}
	if len(text) > 180 {
		text = text[:180]
	}
	return channelAppInvalid("%s：%s", prefix, text)
}

// ParseChannelAppReleaseManifest validates an external release manifest JSON.
func ParseChannelAppReleaseManifest(data []byte, fetchedURL string) (*ChannelAppReleaseManifest, error) {
	if len(data) == 0 {
		return nil, channelAppInvalid("发布清单为空")
	}
	var m ChannelAppReleaseManifest
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&m); err != nil {
		return nil, channelAppInvalid("发布清单不是有效的 JSON：%s", sanitizeManifestDecodeError(err))
	}
	if m.SchemaVersion != 1 {
		return nil, channelAppInvalid("不支持的发布清单 schemaVersion：%d（仅支持 1）", m.SchemaVersion)
	}
	if strings.TrimSpace(m.Kind) != ChannelAppReleaseManifestKind {
		return nil, channelAppInvalid("发布清单 kind 必须是 %s", ChannelAppReleaseManifestKind)
	}
	m.ID = strings.TrimSpace(m.ID)
	if !channelAppIDPattern.MatchString(m.ID) {
		return nil, channelAppInvalid("发布清单 id 无效")
	}
	m.Name = strings.TrimSpace(m.Name)
	if m.Name == "" || utf8.RuneCountInString(m.Name) > 100 {
		return nil, channelAppInvalid("发布清单 name 必须是 1-100 个字符")
	}
	m.Version = strings.TrimSpace(m.Version)
	if m.Version == "" || len(m.Version) > 100 {
		return nil, channelAppInvalid("发布清单缺少有效 version")
	}
	m.DownloadURL = strings.TrimSpace(m.DownloadURL)
	if _, err := validateChannelAppRemoteURL(m.DownloadURL); err != nil {
		return nil, channelAppInvalid("发布清单 downloadUrl 无效：%s", err.Error())
	}
	m.ManifestURL = strings.TrimSpace(m.ManifestURL)
	if m.ManifestURL == "" {
		m.ManifestURL = strings.TrimSpace(fetchedURL)
	}
	if m.ManifestURL != "" {
		if _, err := validateChannelAppRemoteURL(m.ManifestURL); err != nil {
			return nil, channelAppInvalid("发布清单 manifestUrl 无效：%s", err.Error())
		}
	}
	m.SHA256 = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(m.SHA256)), "sha256:")
	if m.SHA256 != "" && !model.ValidEmbedPackageHash(m.SHA256) {
		return nil, channelAppInvalid("发布清单 sha256 必须是 64 位十六进制 SHA-256")
	}
	if m.Size < 0 || m.Size > EmbedPackageZipMaxBytes {
		return nil, channelAppInvalid("发布清单声明的应用包大小超出 32 MiB 限制")
	}
	if m.ReleaseURL != "" {
		if _, err := validateChannelAppRemoteURL(m.ReleaseURL); err != nil {
			m.ReleaseURL = ""
		}
	}
	if len(m.Changelog) > 64*1024 {
		m.Changelog = m.Changelog[:64*1024]
	}
	return &m, nil
}

func parseReleasePublishedAt(raw string) int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UnixMilli()
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t.UnixMilli()
	}
	return 0
}

// ---- Version & Compatibility Comparison ----

var semverPattern = regexp.MustCompile(`^[vV]?(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?(?:\+[0-9A-Za-z.-]+)?$`)

type parsedSemVer struct {
	major, minor, patch int
	prerelease          []string
}

func parseSemVer(raw string) (parsedSemVer, bool) {
	matches := semverPattern.FindStringSubmatch(strings.TrimSpace(raw))
	if len(matches) < 4 {
		return parsedSemVer{}, false
	}
	major, err1 := strconv.Atoi(matches[1])
	minor, err2 := strconv.Atoi(matches[2])
	patch, err3 := strconv.Atoi(matches[3])
	if err1 != nil || err2 != nil || err3 != nil {
		return parsedSemVer{}, false
	}
	var pre []string
	if len(matches) >= 5 && matches[4] != "" {
		pre = strings.Split(matches[4], ".")
	}
	return parsedSemVer{major: major, minor: minor, patch: patch, prerelease: pre}, true
}

func comparePrerelease(a, b []string) int {
	if len(a) == 0 && len(b) == 0 {
		return 0
	}
	if len(a) == 0 {
		return 1 // release > prerelease
	}
	if len(b) == 0 {
		return -1
	}
	limit := len(a)
	if len(b) < limit {
		limit = len(b)
	}
	for i := 0; i < limit; i++ {
		if a[i] == b[i] {
			continue
		}
		ai, aErr := strconv.Atoi(a[i])
		bi, bErr := strconv.Atoi(b[i])
		switch {
		case aErr == nil && bErr == nil:
			if ai < bi {
				return -1
			}
			return 1
		case aErr == nil:
			return -1 // numeric identifiers have lower precedence than non-numeric
		case bErr == nil:
			return 1
		default:
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	if len(a) < len(b) {
		return -1
	}
	if len(a) > len(b) {
		return 1
	}
	return 0
}

// CompareAppVersions compares two SemVer strings: -1 if a < b, 0 if equal, 1 if a > b.
// The bool reports whether both inputs parsed as SemVer.
func CompareAppVersions(a, b string) (int, bool) {
	pa, okA := parseSemVer(a)
	pb, okB := parseSemVer(b)
	if !okA || !okB {
		return 0, false
	}
	if pa.major != pb.major {
		if pa.major < pb.major {
			return -1, true
		}
		return 1, true
	}
	if pa.minor != pb.minor {
		if pa.minor < pb.minor {
			return -1, true
		}
		return 1, true
	}
	if pa.patch != pb.patch {
		if pa.patch < pb.patch {
			return -1, true
		}
		return 1, true
	}
	return comparePrerelease(pa.prerelease, pb.prerelease), true
}

// IsAppUpdateAvailable determines whether latest represents a newer release than current.
func IsAppUpdateAvailable(currentVersion, latestVersion, installedZipSHA256, latestZipSHA256 string) bool {
	cur := strings.TrimSpace(currentVersion)
	lat := strings.TrimSpace(latestVersion)
	if lat == "" {
		return false
	}
	if cur == "" {
		return true
	}
	if cmp, ok := CompareAppVersions(cur, lat); ok {
		return cmp < 0
	}
	if strings.TrimPrefix(strings.ToLower(cur), "v") == strings.TrimPrefix(strings.ToLower(lat), "v") {
		return false
	}
	// Non-SemVer fallback: avoid false loops if SHA-256 already matches.
	if installedZipSHA256 != "" && latestZipSHA256 != "" && strings.EqualFold(installedZipSHA256, latestZipSHA256) {
		return false
	}
	return true
}

// CheckSealChatCompatibility verifies a release manifest's compatibility constraints
// against the running SealChat host version.
func CheckSealChatCompatibility(compat *ChannelAppReleaseCompatibility, hostVersion string) (bool, string) {
	if compat == nil {
		return true, ""
	}
	if compat.ManifestSchemaVersion != 0 && compat.ManifestSchemaVersion != 1 {
		return false, fmt.Sprintf("需要 manifest schemaVersion %d（当前服务端仅支持 1）", compat.ManifestSchemaVersion)
	}
	host := strings.TrimSpace(hostVersion)
	minVer := strings.TrimSpace(compat.MinSealChatVersion)
	maxVer := strings.TrimSpace(compat.MaxSealChatVersion)
	if minVer != "" && compareSealChatVersions(host, minVer) < 0 {
		return false, fmt.Sprintf("需要 SealChat 版本 >= %s（当前 %s）", minVer, host)
	}
	if maxVer != "" && compareSealChatVersions(host, maxVer) > 0 {
		return false, fmt.Sprintf("需要 SealChat 版本 <= %s（当前 %s）", maxVer, host)
	}
	return true, ""
}

func compareSealChatVersions(host, bound string) int {
	if order, ok := CompareAppVersions(host, bound); ok {
		return order
	}
	// Date builds use YYYYMMDD or YYYYMMDD-sha. Unknown formats do not block installation.
	a, _, _ := strings.Cut(host, "-")
	b, _, _ := strings.Cut(bound, "-")
	da, errA := strconv.Atoi(a)
	db, errB := strconv.Atoi(b)
	if len(a) != 8 || len(b) != 8 || errA != nil || errB != nil {
		return 0
	}
	return cmp.Compare(da, db)
}

// ---- Remote Preview & Download ----

func resolveUseMirror(useMirror *bool) bool {
	if useMirror == nil {
		return true
	}
	return *useMirror
}

func PreviewRemoteChannelApp(ctx context.Context, rawURL string, useMirror *bool, existingLookup func(appID string) (existingID, existingName, existingVersion, installedSHA string)) (*ChannelAppRemotePreviewDTO, error) {
	normalized, isZipHint, fromRepo, err := normalizeRemoteAppInputURL(rawURL)
	if err != nil {
		return nil, err
	}
	mirrorEnabled := resolveUseMirror(useMirror)
	_, mirrorAvailable := buildChannelAppMirrorURL(channelAppDownloadProxy(), normalized)
	preview := &ChannelAppRemotePreviewDTO{
		InputURL:        strings.TrimSpace(rawURL),
		MirrorAvailable: mirrorAvailable,
		Compatible:      true,
		Warnings:        []string{},
	}
	if isZipHint {
		preview.ResolvedKind = "direct-zip"
		preview.DownloadURL = normalized
		preview.Name = strings.TrimSuffix(path.Base(normalized), path.Ext(normalized))
		preview.Warnings = append(preview.Warnings, "直接 ZIP 链接安装后不支持自动检查更新；推荐使用发布清单 sealchat-app.json 链接。")
		return preview, nil
	}

	fetched, err := fetchRemoteSmallPayload(ctx, normalized, mirrorEnabled, "", "")
	if err != nil {
		if fromRepo {
			return nil, channelAppInvalid("未能在该 GitHub 仓库的最新 Release 中找到 %s（%s）", ChannelAppDefaultReleaseAssetName, err.Error())
		}
		return nil, err
	}
	preview.UsedMirror = fetched.UsedMirror
	if strings.Contains(fetched.ContentType, "application/zip") {
		preview.ResolvedKind = "direct-zip"
		preview.DownloadURL = normalized
		preview.Name = strings.TrimSuffix(path.Base(normalized), path.Ext(normalized))
		preview.Warnings = append(preview.Warnings, "该链接指向直接 ZIP 包，安装后不支持自动检查更新。")
		return preview, nil
	}

	manifest, err := ParseChannelAppReleaseManifest(fetched.Body, normalized)
	if err != nil {
		return nil, err
	}
	compatible, compatReason := CheckSealChatCompatibility(manifest.Compatibility, utils.BuildVersion)
	rememberRemotePreview(remotePreviewKey{normalized, mirrorEnabled}, manifest, fetched)
	preview.ResolvedKind = "manifest"
	preview.ManifestURL = manifest.ManifestURL
	preview.DownloadURL = manifest.DownloadURL
	preview.ID = manifest.ID
	preview.Name = manifest.Name
	preview.Version = manifest.Version
	preview.Summary = manifest.Summary
	preview.Description = manifest.Description
	preview.ReleaseURL = manifest.ReleaseURL
	preview.Changelog = manifest.Changelog
	preview.PublishedAt = parseReleasePublishedAt(manifest.PublishedAt)
	preview.Prerelease = manifest.Prerelease
	preview.SHA256 = manifest.SHA256
	preview.Size = manifest.Size
	preview.Compatible = compatible
	preview.CompatibilityReason = compatReason
	preview.Runtime = manifest.Runtime
	preview.Marketplace = manifest.Marketplace
	if _, ok := buildChannelAppMirrorURL(channelAppDownloadProxy(), manifest.DownloadURL); ok {
		preview.MirrorAvailable = true
	}
	if manifest.SHA256 == "" {
		preview.Warnings = append(preview.Warnings, "该发布清单未提供 SHA-256 校验值，建议开发者使用 @sealchat/cli 生成标准发布清单。")
	}
	if existingLookup != nil {
		exID, exName, exVer, exSHA := existingLookup(manifest.ID)
		if exID != "" {
			preview.ExistingID = exID
			preview.ExistingName = exName
			preview.ExistingVersion = exVer
			preview.HasUpdate = IsAppUpdateAvailable(exVer, manifest.Version, exSHA, manifest.SHA256)
		}
	}
	return preview, nil
}

type ChannelAppExpectedRelease struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
}

// DownloadRemoteChannelAppPackage resolves a release manifest or direct ZIP,
// downloads and validates the ZIP, stores it in EmbedPackageModel, and updates the cache.
func DownloadRemoteChannelAppPackage(ctx context.Context, actorID string, source ChannelAppImportSource, expectedAppID string) (*model.EmbedPackageModel, ChannelAppResolvedRemoteSource, error) {
	normalized, isZipHint, fromRepo, err := normalizeRemoteAppInputURL(source.RemoteURL)
	if err != nil {
		return nil, ChannelAppResolvedRemoteSource{}, err
	}
	mirrorEnabled := resolveUseMirror(source.UseMirror)

	var manifest *ChannelAppReleaseManifest
	var manifestRaw []byte
	var etag, lastMod string
	downloadURL := normalized
	expectedSize := int64(0)
	expectedSHA := ""
	manifestURL := ""
	usedMirror := false
	fromPreview := false

	if !isZipHint {
		fetched, err := fetchRemoteManifest(ctx, normalized, mirrorEnabled, "", "", source.Expected)
		if err != nil {
			if fromRepo {
				return nil, ChannelAppResolvedRemoteSource{}, channelAppInvalid("未能在该 GitHub 仓库的最新 Release 中找到 %s（%s）", ChannelAppDefaultReleaseAssetName, err.Error())
			}
			return nil, ChannelAppResolvedRemoteSource{}, err
		}
		usedMirror = fetched.UsedMirror
		fromPreview = fetched.FromPreview
		if !strings.Contains(fetched.ContentType, "application/zip") {
			parsed, err := ParseChannelAppReleaseManifest(fetched.Body, normalized)
			if err != nil {
				return nil, ChannelAppResolvedRemoteSource{}, err
			}
			if ok, reason := CheckSealChatCompatibility(parsed.Compatibility, utils.BuildVersion); !ok {
				return nil, ChannelAppResolvedRemoteSource{}, channelAppInvalid("应用版本不兼容：%s", reason)
			}
			if expectedAppID != "" && parsed.ID != expectedAppID {
				return nil, ChannelAppResolvedRemoteSource{}, channelAppInvalid("发布清单 id（%s）与当前应用（%s）不一致", parsed.ID, expectedAppID)
			}
			manifest = parsed
			manifestRaw = fetched.Body
			etag = fetched.ETag
			lastMod = fetched.LastModified
			downloadURL = parsed.DownloadURL
			expectedSize = parsed.Size
			expectedSHA = parsed.SHA256
			manifestURL = parsed.ManifestURL
		}
	}

	if source.BatchUpdate && (manifest == nil || manifest.Prerelease) {
		return nil, ChannelAppResolvedRemoteSource{}, channelAppInvalid("批量更新仅支持正式发布版本")
	}
	if exp := source.Expected; exp != nil && (manifest == nil || exp.ID != manifest.ID || exp.Version != manifest.Version || exp.SHA256 != manifest.SHA256) {
		remotePreviews.Lock()
		key := remotePreviewKey{normalized, mirrorEnabled}
		if remotePreviews.entries[key].release == *exp {
			delete(remotePreviews.entries, key)
		}
		remotePreviews.Unlock()
		return nil, ChannelAppResolvedRemoteSource{}, channelAppInvalid("发布内容已变化，请重新预览后安装")
	}
	tmpZip, actualSHA, zipMirror, err := downloadRemoteZipToTempFile(ctx, downloadURL, mirrorEnabled, expectedSize, expectedSHA)
	if err != nil {
		return nil, ChannelAppResolvedRemoteSource{}, err
	}
	defer os.Remove(tmpZip)
	if zipMirror {
		usedMirror = true
	}

	validated, err := ValidateEmbedPackageZip(tmpZip)
	if err != nil {
		return nil, ChannelAppResolvedRemoteSource{}, err
	}
	defer validated.Cleanup()

	if manifest != nil && validated.Manifest.ID != manifest.ID {
		return nil, ChannelAppResolvedRemoteSource{}, channelAppInvalid("应用包内 manifest id（%s）与发布清单 id（%s）不一致", validated.Manifest.ID, manifest.ID)
	}
	if manifest != nil && validated.Manifest.Version != manifest.Version {
		return nil, ChannelAppResolvedRemoteSource{}, channelAppInvalid("应用包版本（%s）与发布清单版本（%s）不一致", validated.Manifest.Version, manifest.Version)
	}
	if expectedAppID != "" && validated.Manifest.ID != expectedAppID {
		return nil, ChannelAppResolvedRemoteSource{}, channelAppInvalid("新包的 manifest id（%s）与当前应用（%s）不一致", validated.Manifest.ID, expectedAppID)
	}

	pkg, err := StoreEmbedPackage(ctx, validated, tmpZip, actorID)
	if err != nil {
		return nil, ChannelAppResolvedRemoteSource{}, err
	}

	sourceType := source.SourceType
	if sourceType == "" {
		sourceType = model.ChannelAppSourceURL
	}
	resolved := ChannelAppResolvedRemoteSource{
		SourceType:  sourceType,
		ManifestURL: manifestURL,
		Manifest:    manifest,
		ManifestRaw: manifestRaw,
		DownloadURL: downloadURL,
		ZipSHA256:   actualSHA,
		UsedMirror:  usedMirror,
		ETag:        etag,
		LastMod:     lastMod,
		RegistryID:  strings.TrimSpace(source.RegistryID),
		ListingID:   strings.TrimSpace(source.ListingID),
	}

	// A pinned release is not a response from the latest-version URL.
	if manifest != nil && manifestURL == normalized && !fromPreview {
		_ = upsertChannelAppUpdateStateFromManifest(manifestURL, manifest, manifestRaw, etag, lastMod, "")
	}

	return pkg, resolved, nil
}
