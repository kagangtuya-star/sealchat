package service

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"sealchat/model"
	"sealchat/service/storage"
	"sealchat/utils"
)

// Content-addressed public files never change under one key.
const EmbedAssetCacheControl = "public, max-age=31536000, immutable"

const (
	EmbedCDNReasonNotS3       = "NOT_S3"
	EmbedCDNReasonStatus      = "CDN_HTTP_STATUS"
	EmbedCDNReasonCORS        = "CDN_CORS_MISSING"
	EmbedCDNReasonMIME        = "CDN_MIME_MISMATCH"
	EmbedCDNReasonContent     = "CDN_CONTENT_MISMATCH"
	EmbedCDNReasonRedirect    = "CDN_REDIRECT"
	EmbedCDNReasonNoURL       = "CDN_NO_PUBLIC_URL"
	EmbedCDNReasonUnreachable = "CDN_UNREACHABLE"
	embedCDNProbeTimeout      = 5 * time.Second
)

var ErrEmbedAssetNotFound = errors.New("NOT_FOUND: asset")

// EmbedCDNStatus records whether browsers can read the remote tree directly.
// A successful S3 upload alone never sets Ready.
type EmbedCDNStatus struct {
	Checked   bool   `json:"checked"`
	Ready     bool   `json:"ready"`
	Reason    string `json:"reason,omitempty"`
	CheckedAt int64  `json:"checkedAt,omitempty"`
}

// EmbedPublication is the state of one complete public tree. Backend is the
// single location that holds every file; there is no per-file mix.
type EmbedPublication struct {
	// Server-only provider identity, including for a partial S3 upload.
	RemoteStore  string              `json:"remoteStore,omitempty"`
	Backend      storage.BackendType `json:"backend"`
	Ready        bool                `json:"ready"`
	PublishedAt  int64               `json:"publishedAt"`
	RemoteFailed bool                `json:"remoteFailed,omitempty"`
	CDN          EmbedCDNStatus      `json:"cdn"`
}

func parseEmbedPublication(pkg *model.EmbedPackageModel) EmbedPublication {
	var publication EmbedPublication
	if pkg != nil && pkg.PublicationJSON != "" {
		_ = json.Unmarshal([]byte(pkg.PublicationJSON), &publication)
	}
	return publication
}

// EmbedPackagePublication exposes the parsed state for status displays.
func EmbedPackagePublication(pkg *model.EmbedPackageModel) EmbedPublication {
	return parseEmbedPublication(pkg)
}

var embedPublishLocks sync.Map

func embedPublishLock(publicHash string) *sync.Mutex {
	value, _ := embedPublishLocks.LoadOrStore(publicHash, &sync.Mutex{})
	return value.(*sync.Mutex)
}

// ensureEmbedPublicTree publishes a tree once. With S3 selected for embed
// assets, every file is uploaded strictly to S3 (no per-file local fallback)
// and verified; any failure publishes the whole tree locally instead so a page
// never references a mixed, partially remote tree.
func ensureEmbedPublicTree(ctx context.Context, publicHash string, files []EmbedPackageFile, stagingDir string) (EmbedPublication, error) {
	lock := embedPublishLock(publicHash)
	lock.Lock()
	defer lock.Unlock()
	if existing, err := model.EmbedPackageGetByPublicHash(publicHash); err != nil {
		return EmbedPublication{}, err
	} else if existing != nil {
		if publication := parseEmbedPublication(existing); publication.Ready {
			return publication, nil
		}
	}
	mgr := GetStorageManager()
	if mgr == nil {
		return EmbedPublication{}, errors.New("存储尚未初始化")
	}
	publication := EmbedPublication{PublishedAt: time.Now().UnixMilli()}
	if mgr.ActiveBackendForEmbedAssets() == storage.BackendS3 {
		publication.RemoteStore = mgr.RemoteObjectStore()
		if err := uploadEmbedTree(ctx, mgr, storage.BackendS3, publicHash, files, stagingDir); err == nil {
			publication.Backend, publication.Ready = storage.BackendS3, true
			publication.CDN = probeEmbedCDN(ctx, mgr, publicHash, files)
			return publication, nil
		} else {
			log.Printf("[embed-assets] 远端发布失败，整树回退本地网关: %s", sanitizeStorageError(err))
			publication.RemoteFailed = true
		}
	}
	if err := uploadEmbedTree(ctx, mgr, storage.BackendLocal, publicHash, files, stagingDir); err != nil {
		return EmbedPublication{}, err
	}
	publication.Backend, publication.Ready = storage.BackendLocal, true
	publication.CDN = EmbedCDNStatus{Checked: true, Reason: EmbedCDNReasonNotS3, CheckedAt: time.Now().UnixMilli()}
	return publication, nil
}

func sanitizeStorageError(err error) string {
	if err == nil {
		return ""
	}
	// SDK errors may embed signed URLs; keep only the leading description.
	message := err.Error()
	if index := strings.IndexAny(message, "?\n"); index >= 0 {
		message = message[:index]
	}
	if len(message) > 120 {
		message = message[:120]
	}
	return message
}

func uploadEmbedTree(ctx context.Context, mgr *storage.Manager, backend storage.BackendType, publicHash string, files []EmbedPackageFile, stagingDir string) error {
	for _, file := range files {
		relative := strings.TrimPrefix(file.Path, channelAppFrontendDirPrefix)
		source := filepath.Join(stagingDir, filepath.FromSlash(file.Path))
		input := storage.UploadInput{
			ObjectKey: storage.BuildEmbedAssetObjectKey(publicHash, relative), LocalPath: source,
			ContentType: file.MIME, CacheControl: EmbedAssetCacheControl,
		}
		if backend == storage.BackendLocal {
			// Local upload moves its input; publish a copy so staging stays intact.
			copyPath := source + ".publish-" + utils.NewID()
			if err := copyFileIfAbsent(source, copyPath); err != nil {
				return err
			}
			input.LocalPath = copyPath
			_, err := mgr.UploadWithBackend(ctx, backend, input)
			_ = os.Remove(copyPath)
			if err != nil {
				return err
			}
			continue
		}
		if _, err := mgr.UploadWithBackend(ctx, backend, input); err != nil {
			return err
		}
	}
	// An upload response is not proof of a manageable object; stat every key.
	for _, file := range files {
		key := storage.BuildEmbedAssetObjectKey(publicHash, strings.TrimPrefix(file.Path, channelAppFrontendDirPrefix))
		exists, err := mgr.Exists(ctx, backend, key)
		if err != nil {
			return err
		}
		if !exists {
			return fmt.Errorf("embed asset missing after upload")
		}
	}
	return nil
}

// probeEmbedCDN checks the real public URL the way an opaque-origin iframe
// would read it: anonymous GET with Origin: null, CORS, MIME and bytes.
func probeEmbedCDN(ctx context.Context, mgr *storage.Manager, publicHash string, files []EmbedPackageFile) EmbedCDNStatus {
	status := EmbedCDNStatus{Checked: true, CheckedAt: time.Now().UnixMilli()}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for _, file := range files {
		target := mgr.PublicURL(storage.BackendS3, storage.BuildEmbedAssetObjectKey(publicHash, strings.TrimPrefix(file.Path, channelAppFrontendDirPrefix)))
		if reason := probeEmbedCDNFile(ctx, target, file.MIME, file.SHA256, file.Size); reason != "" {
			status.Reason = reason
			return status
		}
	}
	status.Ready = true
	return status
}

func mediaTypeOf(value string) string {
	media, _, err := mime.ParseMediaType(value)
	if err != nil {
		return strings.ToLower(strings.TrimSpace(strings.SplitN(value, ";", 2)[0]))
	}
	return strings.ToLower(media)
}

func embedMIMECompatible(expected, actual string) bool {
	expected, actual = mediaTypeOf(expected), mediaTypeOf(actual)
	if expected == actual {
		return true
	}
	javascript := map[string]bool{"text/javascript": true, "application/javascript": true, "application/x-javascript": true}
	return javascript[expected] && javascript[actual]
}

func probeEmbedCDNFile(ctx context.Context, target, expectedMIME, expectedSHA string, size int64) string {
	if target == "" || (!strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://")) {
		return EmbedCDNReasonNoURL
	}
	probeCtx, cancel := context.WithTimeout(ctx, embedCDNProbeTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(probeCtx, http.MethodGet, target, nil)
	if err != nil {
		return EmbedCDNReasonNoURL
	}
	request.Header.Set("Origin", "null")
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		return EmbedCDNReasonUnreachable
	}
	defer response.Body.Close()
	if response.StatusCode >= 300 && response.StatusCode < 400 {
		return EmbedCDNReasonRedirect
	}
	if response.StatusCode != http.StatusOK {
		return EmbedCDNReasonStatus
	}
	allow := strings.TrimSpace(response.Header.Get("Access-Control-Allow-Origin"))
	if allow != "*" && allow != "null" {
		return EmbedCDNReasonCORS
	}
	if !embedMIMECompatible(expectedMIME, response.Header.Get("Content-Type")) {
		return EmbedCDNReasonMIME
	}
	if expectedSHA != "" {
		hash := sha256.New()
		read, err := io.Copy(hash, io.LimitReader(response.Body, size+1))
		if err != nil || read != size || hex.EncodeToString(hash.Sum(nil)) != expectedSHA {
			return EmbedCDNReasonContent
		}
	}
	return ""
}

// EmbedDeliveryProbeResult reports whether the configured S3/CDN can serve
// embed assets directly. It never contains credentials or raw SDK errors.
type EmbedDeliveryProbeResult struct {
	Backend      storage.BackendType `json:"backend"`
	RemoteReady  bool                `json:"remoteReady"`
	UploadOK     bool                `json:"uploadOk"`
	CDN          EmbedCDNStatus      `json:"cdn"`
	GatewayInUse bool                `json:"gatewayInUse"`
	Message      string              `json:"message"`
}

// ProbeEmbedAssetDelivery uploads a throwaway script below the embed prefix,
// checks anonymous CORS/MIME reads from PublicBaseURL, then deletes it.
func ProbeEmbedAssetDelivery(ctx context.Context) EmbedDeliveryProbeResult {
	mgr := GetStorageManager()
	result := EmbedDeliveryProbeResult{Backend: storage.BackendLocal, GatewayInUse: true}
	if mgr == nil {
		result.Message = "存储尚未初始化"
		return result
	}
	result.Backend = mgr.ActiveBackendForEmbedAssets()
	result.RemoteReady = mgr.HasRemote()
	if result.Backend != storage.BackendS3 {
		result.CDN = EmbedCDNStatus{Checked: true, Reason: EmbedCDNReasonNotS3, CheckedAt: time.Now().UnixMilli()}
		result.Message = "嵌入应用资源未启用 S3，浏览器经 SealChat 资源网关读取"
		return result
	}
	random := make([]byte, 12)
	_, _ = rand.Read(random)
	probeHash := hex.EncodeToString(random)
	payload := []byte("/* sealchat embed asset probe */export const ok = true\n")
	tmp, err := os.CreateTemp("", "sealchat-embed-probe-*.js")
	if err != nil {
		result.Message = "无法创建探测文件"
		return result
	}
	_, _ = tmp.Write(payload)
	_ = tmp.Close()
	defer os.Remove(tmp.Name())
	key := storage.BuildEmbedAssetObjectKey("probe-"+probeHash, "probe.js")
	if _, err := mgr.UploadWithBackend(ctx, storage.BackendS3, storage.UploadInput{ObjectKey: key, LocalPath: tmp.Name(), ContentType: EmbedAssetMIMEType("probe.js"), CacheControl: "no-store"}); err != nil {
		result.Message = "S3 上传探测失败，应用资源将整树使用 SealChat 网关"
		return result
	}
	result.UploadOK = true
	defer func() { _ = mgr.Delete(context.Background(), storage.BackendS3, key) }()
	sum := sha256.Sum256(payload)
	result.CDN = EmbedCDNStatus{Checked: true, CheckedAt: time.Now().UnixMilli()}
	if reason := probeEmbedCDNFile(ctx, mgr.PublicURL(storage.BackendS3, key), EmbedAssetMIMEType("probe.js"), hex.EncodeToString(sum[:]), int64(len(payload))); reason != "" {
		result.CDN.Reason = reason
		result.Message = "对象已存储，浏览器直读未启用（" + reason + "）；应用资源自动使用 SealChat 网关"
		return result
	}
	result.CDN.Ready = true
	result.GatewayInUse = false
	result.Message = "CDN 直读可用：公开读取、CORS 与 MIME 检查通过"
	return result
}

// OpenEmbedPublicFile opens one indexed frontend file of a public tree. Only
// paths present in the stored public index are accepted.
func OpenEmbedPublicFile(ctx context.Context, publicHash, relative string) (io.ReadCloser, EmbedPackageFile, error) {
	pkg, err := model.EmbedPackageGetByPublicHash(publicHash)
	if err != nil {
		return nil, EmbedPackageFile{}, err
	}
	if pkg == nil {
		return nil, EmbedPackageFile{}, ErrEmbedAssetNotFound
	}
	file, ok := EmbedPackagePublicFiles(pkg)[relative]
	if !ok {
		return nil, EmbedPackageFile{}, ErrEmbedAssetNotFound
	}
	mgr := GetStorageManager()
	if mgr == nil {
		return nil, file, errors.New("存储尚未初始化")
	}
	publication := parseEmbedPublication(pkg)
	key := storage.BuildEmbedAssetObjectKey(pkg.PublicHash, relative)
	if publication.Backend == storage.BackendS3 && mgr.HasRemote() {
		if reader, err := mgr.OpenRead(ctx, storage.BackendS3, key); err == nil {
			return reader, file, nil
		}
	}
	if reader, err := mgr.OpenRead(ctx, storage.BackendLocal, key); err == nil {
		return reader, file, nil
	}
	// The selected remote is gone (configuration changed or object lost):
	// rebuild the complete local tree from the private archive.
	if err := republishEmbedTreeLocally(ctx, pkg); err != nil {
		return nil, file, err
	}
	reader, err := mgr.OpenRead(ctx, storage.BackendLocal, key)
	if err != nil {
		return nil, file, ErrEmbedAssetNotFound
	}
	return reader, file, nil
}

func republishEmbedTreeLocally(ctx context.Context, pkg *model.EmbedPackageModel) error {
	lock := embedPublishLock(pkg.PublicHash)
	lock.Lock()
	defer lock.Unlock()
	// A reader can have resolved this row before an orphan sweep.
	current, err := model.EmbedPackageGetByHash(pkg.Hash)
	if err != nil {
		return err
	}
	if current == nil || current.GCNotBefore < 0 {
		return ErrEmbedAssetNotFound
	}
	pkg = current
	mgr := GetStorageManager()
	staging, err := os.MkdirTemp("", "sealchat-embed-republish-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	reader, err := zip.OpenReader(pkg.PrivateArchivePath)
	if err != nil {
		return ErrEmbedAssetNotFound
	}
	defer reader.Close()
	index := EmbedPackagePublicFiles(pkg)
	files := make([]EmbedPackageFile, 0, len(index))
	for _, entry := range reader.File {
		name, err := normalizeEmbedPackagePath(entry.Name)
		if err != nil || !strings.HasPrefix(name, channelAppFrontendDirPrefix) {
			continue
		}
		expected, ok := index[strings.TrimPrefix(name, channelAppFrontendDirPrefix)]
		if !ok {
			continue
		}
		file, err := readEmbedPackageEntry(entry, name, EmbedPackagePublicFileMax, EmbedPackageExpandedMaxBytes, staging)
		if err != nil || file.SHA256 != expected.SHA256 {
			return ErrEmbedAssetNotFound
		}
		file.MIME = expected.MIME
		files = append(files, file)
	}
	if len(files) != len(index) {
		return ErrEmbedAssetNotFound
	}
	if err := uploadEmbedTree(ctx, mgr, storage.BackendLocal, pkg.PublicHash, files, staging); err != nil {
		return err
	}
	previous := parseEmbedPublication(current)
	publication := EmbedPublication{Backend: storage.BackendLocal, RemoteStore: previous.RemoteStore, RemoteFailed: previous.RemoteFailed || previous.Backend == storage.BackendS3, Ready: true, PublishedAt: time.Now().UnixMilli(),
		CDN: EmbedCDNStatus{Checked: true, Reason: EmbedCDNReasonNotS3, CheckedAt: time.Now().UnixMilli()}}
	data, _ := json.Marshal(publication)
	return model.EmbedPackageSetPublication(pkg.PublicHash, string(data))
}

// EmbedResourceBase selects where the browser reads this tree. CDN is used only
// when the complete tree is on S3 and the probe proved anonymous CORS reads;
// otherwise the SealChat gateway serves the same logical tree.
func EmbedResourceBase(pkg *model.EmbedPackageModel, gatewayBase string) (string, bool) {
	publication := parseEmbedPublication(pkg)
	mgr := GetStorageManager()
	if pkg != nil && mgr != nil && publication.Backend == storage.BackendS3 && publication.CDN.Ready && mgr.HasRemote() {
		if base := mgr.PublicURL(storage.BackendS3, storage.BuildEmbedAssetObjectKey(pkg.PublicHash, "x")); base != "" {
			return strings.TrimSuffix(base, "x"), true
		}
	}
	return gatewayBase, false
}

// readEmbedPublicFileBytes reads a bounded indexed file (used for HTML entries).
func readEmbedPublicFileBytes(ctx context.Context, publicHash, relative string, max int64) ([]byte, EmbedPackageFile, error) {
	reader, file, err := OpenEmbedPublicFile(ctx, publicHash, relative)
	if err != nil {
		return nil, file, err
	}
	defer reader.Close()
	var buffer bytes.Buffer
	if _, err := io.Copy(&buffer, io.LimitReader(reader, max+1)); err != nil {
		return nil, file, err
	}
	if int64(buffer.Len()) > max {
		return nil, file, errors.New("PAYLOAD_TOO_LARGE")
	}
	return buffer.Bytes(), file, nil
}
