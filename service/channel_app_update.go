package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"sealchat/model"
	"sealchat/utils"
)

const (
	channelAppUpdateCheckCooldown    = 20 * time.Second
	channelAppUpdateWorkerConc       = 3
	channelAppUpdateDefaultIntervalS = 6 * 60 * 60
)

// ChannelAppUpdateInfoDTO summarizes the latest known remote release status
// for a world app or platform app template.
type ChannelAppUpdateInfoDTO struct {
	HasUpdate           bool   `json:"hasUpdate"`
	BatchEligible       bool   `json:"batchEligible"`
	LatestZipSHA256     string `json:"latestZipSha256,omitempty"`
	CurrentVersion      string `json:"currentVersion,omitempty"`
	LatestVersion       string `json:"latestVersion,omitempty"`
	LatestReleaseURL    string `json:"latestReleaseUrl,omitempty"`
	LatestDownloadURL   string `json:"latestDownloadUrl,omitempty"`
	LatestChangelog     string `json:"latestChangelog,omitempty"`
	LatestPublishedAt   int64  `json:"latestPublishedAt,omitempty"`
	Prerelease          bool   `json:"prerelease,omitempty"`
	Compatible          bool   `json:"compatible"`
	CompatibilityReason string `json:"compatibilityReason,omitempty"`
	LastCheckedAt       int64  `json:"lastCheckedAt,omitempty"`
	LastError           string `json:"lastError,omitempty"`
}

func buildChannelAppUpdateInfoDTO(currentVersion string, meta ChannelAppSourceMeta, state *model.ChannelAppUpdateStateModel) *ChannelAppUpdateInfoDTO {
	if state == nil {
		return nil
	}
	compatible := true
	compatReason := ""
	prerelease := false
	if strings.TrimSpace(state.LatestManifestJSON) != "" {
		var manifest ChannelAppReleaseManifest
		if err := json.Unmarshal([]byte(state.LatestManifestJSON), &manifest); err == nil {
			prerelease = manifest.Prerelease
			compatible, compatReason = CheckSealChatCompatibility(manifest.Compatibility, utils.BuildVersion)
		}
	}
	installedVer := strings.TrimSpace(currentVersion)
	if installedVer == "" {
		installedVer = strings.TrimSpace(meta.InstalledVersion)
	}
	hasUpdate := state.LatestVersion != "" && IsAppUpdateAvailable(installedVer, state.LatestVersion, meta.InstalledZipSHA256, state.LatestZipSHA256)
	return &ChannelAppUpdateInfoDTO{
		HasUpdate:           hasUpdate,
		BatchEligible:       hasUpdate && compatible && !prerelease && state.LastError == "",
		LatestZipSHA256:     state.LatestZipSHA256,
		CurrentVersion:      installedVer,
		LatestVersion:       state.LatestVersion,
		LatestReleaseURL:    state.LatestReleaseURL,
		LatestDownloadURL:   state.LatestDownloadURL,
		LatestChangelog:     state.LatestChangelog,
		LatestPublishedAt:   state.LatestPublishedAt,
		Prerelease:          prerelease,
		Compatible:          compatible,
		CompatibilityReason: compatReason,
		LastCheckedAt:       state.LastCheckedAt,
		LastError:           state.LastError,
	}
}

func validateBatchRelease(source ChannelAppImportSource, url, appID, version, metaJSON string) error {
	if !source.BatchUpdate {
		return nil
	}
	if url == "" || source.RemoteURL != url || source.TemplateRef != "" || source.ZipPath != "" || source.Expected == nil {
		return channelAppInvalid("批量更新仅支持已绑定的发布清单")
	}
	state, err := model.ChannelAppUpdateStateGetByURL(url)
	if err != nil {
		return err
	}
	info := buildChannelAppUpdateInfoDTO(version, parseChannelAppSourceMeta(metaJSON), state)
	if info == nil || !info.BatchEligible || state.AppID != appID || source.Expected.ID != appID ||
		source.Expected.Version != info.LatestVersion || source.Expected.SHA256 != info.LatestZipSHA256 {
		return channelAppInvalid("更新信息已变化，请重新检查更新")
	}
	return nil
}

func upsertChannelAppUpdateStateFromManifest(manifestURL string, manifest *ChannelAppReleaseManifest, raw []byte, etag, lastMod, errText string) error {
	manifestURL = strings.TrimSpace(manifestURL)
	if manifestURL == "" {
		return nil
	}
	existing, _ := model.ChannelAppUpdateStateGetByURL(manifestURL)
	now := time.Now().UnixMilli()
	state := existing
	if state == nil {
		state = &model.ChannelAppUpdateStateModel{ManifestURL: manifestURL}
	}
	state.LastCheckedAt = now
	if errText != "" {
		state.LastError = errText
		state.ConsecutiveFailures++
		return model.ChannelAppUpdateStateUpsert(state)
	}
	state.LastError = ""
	state.ConsecutiveFailures = 0
	if manifest != nil {
		state.AppID = manifest.ID
		state.Name = manifest.Name
		state.LatestVersion = manifest.Version
		state.LatestPackageHash = manifest.PackageHash
		state.LatestZipSHA256 = manifest.SHA256
		state.LatestDownloadURL = manifest.DownloadURL
		state.LatestReleaseURL = manifest.ReleaseURL
		state.LatestChangelog = manifest.Changelog
		state.LatestPublishedAt = parseReleasePublishedAt(manifest.PublishedAt)
		if len(raw) > 0 {
			state.LatestManifestJSON = string(raw)
		} else if encoded, err := json.Marshal(manifest); err == nil {
			state.LatestManifestJSON = string(encoded)
		}
	}
	if etag != "" {
		state.ETag = etag
	}
	if lastMod != "" {
		state.LastModified = lastMod
	}
	return model.ChannelAppUpdateStateUpsert(state)
}

// CheckChannelAppManifestUpdate fetches and caches the latest release metadata
// for one manifestURL using ETag / If-Modified-Since conditional requests.
func CheckChannelAppManifestUpdate(ctx context.Context, manifestURL string, force bool, useMirror *bool) (*model.ChannelAppUpdateStateModel, error) {
	manifestURL = strings.TrimSpace(manifestURL)
	if _, err := validateChannelAppRemoteURL(manifestURL); err != nil {
		return nil, err
	}
	existing, err := model.ChannelAppUpdateStateGetByURL(manifestURL)
	if err != nil {
		return nil, err
	}
	now := time.Now().UnixMilli()
	if !force && existing != nil && existing.LastCheckedAt > 0 && now-existing.LastCheckedAt < channelAppUpdateCheckCooldown.Milliseconds() {
		if existing.LastError != "" {
			return existing, channelAppInvalid("%s", existing.LastError)
		}
		return existing, nil
	}

	etag, lastMod := "", ""
	if existing != nil {
		etag, lastMod = existing.ETag, existing.LastModified
	}
	fetched, fetchErr := fetchRemoteSmallPayload(ctx, manifestURL, resolveUseMirror(useMirror), etag, lastMod)
	if fetchErr != nil {
		_ = upsertChannelAppUpdateStateFromManifest(manifestURL, nil, nil, "", "", fetchErr.Error())
		updated, _ := model.ChannelAppUpdateStateGetByURL(manifestURL)
		return updated, fetchErr
	}
	if fetched.NotModified {
		if existing == nil {
			existing = &model.ChannelAppUpdateStateModel{ManifestURL: manifestURL}
		}
		existing.LastCheckedAt = now
		existing.LastError = ""
		existing.ConsecutiveFailures = 0
		if fetched.ETag != "" {
			existing.ETag = fetched.ETag
		}
		if fetched.LastModified != "" {
			existing.LastModified = fetched.LastModified
		}
		_ = model.ChannelAppUpdateStateUpsert(existing)
		return existing, nil
	}
	if strings.Contains(fetched.ContentType, "application/zip") {
		err := channelAppInvalid("更新链接指向 ZIP 而非发布清单 JSON")
		_ = upsertChannelAppUpdateStateFromManifest(manifestURL, nil, nil, "", "", err.Error())
		updated, _ := model.ChannelAppUpdateStateGetByURL(manifestURL)
		return updated, err
	}

	manifest, parseErr := ParseChannelAppReleaseManifest(fetched.Body, manifestURL)
	if parseErr != nil {
		_ = upsertChannelAppUpdateStateFromManifest(manifestURL, nil, nil, "", "", parseErr.Error())
		updated, _ := model.ChannelAppUpdateStateGetByURL(manifestURL)
		return updated, parseErr
	}
	if err := upsertChannelAppUpdateStateFromManifest(manifestURL, manifest, fetched.Body, fetched.ETag, fetched.LastModified, ""); err != nil {
		return nil, err
	}
	return model.ChannelAppUpdateStateGetByURL(manifestURL)
}

// CheckWorldChannelAppUpdates checks one or all remote apps installed in a world.
func CheckWorldChannelAppUpdates(ctx context.Context, actorID, worldID, worldAppID string, useMirror *bool) ([]*WorldChannelAppDTO, int, int, error) {
	if err := requireActiveWorld(worldID); err != nil {
		return nil, 0, 0, err
	}
	if !canManageWorldChannelApps(actorID, worldID) {
		return nil, 0, 0, ErrChannelAppPermission
	}
	var apps []*model.WorldChannelAppModel
	if strings.TrimSpace(worldAppID) != "" {
		app, err := model.WorldChannelAppGet(worldID, worldAppID)
		if err != nil {
			return nil, 0, 0, err
		}
		if app == nil {
			return nil, 0, 0, ErrChannelAppNotFound
		}
		apps = []*model.WorldChannelAppModel{app}
	} else {
		var err error
		apps, err = model.WorldChannelAppList(worldID)
		if err != nil {
			return nil, 0, 0, err
		}
	}

	urls := map[string]struct{}{}
	for _, app := range apps {
		if app.TemplateRef == "" && strings.TrimSpace(app.ManifestURL) != "" {
			urls[strings.TrimSpace(app.ManifestURL)] = struct{}{}
		}
	}
	checked, failed := 0, 0
	for manifestURL := range urls {
		checked++
		if _, err := CheckChannelAppManifestUpdate(ctx, manifestURL, false, useMirror); err != nil {
			failed++
		}
	}
	items, err := ListWorldChannelApps(actorID, worldID)
	return items, checked, failed, err
}

// CheckPlatformTemplateAppUpdates checks one or all remote platform app templates.
func CheckPlatformTemplateAppUpdates(ctx context.Context, templateID string, useMirror *bool) (int, int, error) {
	var templates []model.ChannelIFormTemplateModel
	query := model.GetDB().Where("package_hash <> '' AND manifest_url <> ''")
	if strings.TrimSpace(templateID) != "" {
		query = query.Where("id = ?", strings.TrimSpace(templateID))
	} else {
		query = query.Where("archived = ?", false)
	}
	if err := query.Find(&templates).Error; err != nil {
		return 0, 0, err
	}
	seen := map[string]struct{}{}
	checked, failed := 0, 0
	for _, tpl := range templates {
		u := strings.TrimSpace(tpl.ManifestURL)
		if u == "" {
			continue
		}
		if _, ok := seen[u]; ok {
			continue
		}
		seen[u] = struct{}{}
		checked++
		state, err := CheckChannelAppManifestUpdate(ctx, u, false, useMirror)
		if err != nil {
			failed++
			continue
		}
		maybeNotifyPlatformTemplateUpdate(&tpl, state)
	}
	return checked, failed, nil
}

// ---- Background Update Check Worker ----

var channelAppUpdateWorkerOnce sync.Once

func channelAppCheckDue(info *ChannelAppUpdateInfoDTO) bool {
	interval := channelAppUpdateDefaultIntervalS
	if config := utils.GetConfig(); config != nil {
		cfg := config.ChannelApp
		if cfg.UpdateCheckEnabled != nil && !*cfg.UpdateCheckEnabled {
			return false
		}
		if cfg.UpdateCheckIntervalSec > 0 {
			interval = cfg.UpdateCheckIntervalSec
		}
	}
	return info == nil || time.Since(time.UnixMilli(info.LastCheckedAt)) >= time.Duration(interval)*time.Second
}

func StartChannelAppUpdateCheckWorker(cfg utils.ChannelAppConfig) {
	if cfg.UpdateCheckEnabled != nil && !*cfg.UpdateCheckEnabled {
		return
	}
	channelAppUpdateWorkerOnce.Do(func() {
		interval := cfg.UpdateCheckIntervalSec
		if interval <= 0 {
			interval = channelAppUpdateDefaultIntervalS
		}
		log.Printf("channel-app-update: Worker 启动 (interval=%ds)", interval)
		go runChannelAppUpdateWorker(time.Duration(interval) * time.Second)
	})
}

func runChannelAppUpdateWorker(interval time.Duration) {
	// Delay the initial sweep slightly so startup I/O completes first.
	timer := time.NewTimer(45 * time.Second)
	defer timer.Stop()
	<-timer.C
	runChannelAppUpdateSweepOnce(context.Background())

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for range ticker.C {
		runChannelAppUpdateSweepOnce(context.Background())
	}
}

func runChannelAppUpdateSweepOnce(ctx context.Context) {
	urls, err := model.ChannelAppTrackedManifestURLs()
	if err != nil || len(urls) == 0 {
		return
	}
	// Filter to URLs that have at least one subscriber with autoCheck enabled.
	activeURLs := filterAutoCheckManifestURLs(urls)
	if len(activeURLs) == 0 {
		return
	}
	sem := make(chan struct{}, channelAppUpdateWorkerConc)
	var wg sync.WaitGroup
	for _, rawURL := range activeURLs {
		manifestURL := rawURL
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			checkCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			state, err := CheckChannelAppManifestUpdate(checkCtx, manifestURL, false, nil)
			if err != nil {
				log.Printf("channel-app-update: 检查失败: %v", err)
				return
			}
			notifyPlatformTemplatesForManifest(manifestURL, state)
		}()
	}
	wg.Wait()
}

func filterAutoCheckManifestURLs(urls []string) []string {
	enabled := map[string]bool{}
	var worlds []model.WorldChannelAppModel
	_ = model.GetDB().Select("manifest_url, source_meta_json").Where("manifest_url IN ?", urls).Find(&worlds).Error
	for _, w := range worlds {
		meta := parseChannelAppSourceMeta(w.SourceMetaJSON)
		if meta.autoCheckEnabled(true) {
			enabled[strings.TrimSpace(w.ManifestURL)] = true
		}
	}
	var templates []model.ChannelIFormTemplateModel
	_ = model.GetDB().Select("manifest_url, source_meta_json").Where("manifest_url IN ? AND archived = ?", urls, false).Find(&templates).Error
	for _, t := range templates {
		meta := parseChannelAppSourceMeta(t.SourceMetaJSON)
		if meta.autoCheckEnabled(true) {
			enabled[strings.TrimSpace(t.ManifestURL)] = true
		}
	}
	result := make([]string, 0, len(enabled))
	for _, u := range urls {
		if enabled[u] {
			result = append(result, u)
		}
	}
	return result
}

func notifyPlatformTemplatesForManifest(manifestURL string, state *model.ChannelAppUpdateStateModel) {
	if state == nil || strings.TrimSpace(state.LatestVersion) == "" {
		return
	}
	var templates []model.ChannelIFormTemplateModel
	if err := model.GetDB().Where("package_hash <> '' AND manifest_url = ? AND archived = ?", manifestURL, false).Find(&templates).Error; err != nil {
		return
	}
	for i := range templates {
		maybeNotifyPlatformTemplateUpdate(&templates[i], state)
	}
}

func maybeNotifyPlatformTemplateUpdate(tpl *model.ChannelIFormTemplateModel, state *model.ChannelAppUpdateStateModel) {
	if tpl == nil || state == nil || state.LatestVersion == "" {
		return
	}
	meta := parseChannelAppSourceMeta(tpl.SourceMetaJSON)
	if !meta.autoCheckEnabled(tpl.ManifestURL != "") {
		return
	}
	currentVer := meta.InstalledVersion
	if currentVer == "" && tpl.PackageHash != "" {
		if pkg, err := model.EmbedPackageGetByHash(tpl.PackageHash); err == nil && pkg != nil {
			currentVer = pkg.Version
		}
	}
	if !IsAppUpdateAvailable(currentVer, state.LatestVersion, meta.InstalledZipSHA256, state.LatestZipSHA256) {
		return
	}
	if meta.LastNotifiedVersion == state.LatestVersion {
		return
	}
	adminIDs, err := model.UserRoleMappingUserIdListByRoleId("sys-admin")
	if err != nil || len(adminIDs) == 0 {
		return
	}
	title := fmt.Sprintf("平台应用「%s」发现新版本 v%s", tpl.Name, strings.TrimPrefix(state.LatestVersion, "v"))
	items := make([]*model.TimelineModel, 0, len(adminIDs))
	for _, userID := range adminIDs {
		if strings.TrimSpace(userID) == "" {
			continue
		}
		items = append(items, &model.TimelineModel{
			StringPKBaseModel: model.StringPKBaseModel{ID: utils.NewID()},
			Type:              "channel_app.update",
			Title:             title,
			Brief:             fmt.Sprintf("当前版本 %s → 最新版本 %s", currentVer, state.LatestVersion),
			ReceiverId:        userID,
			RelatedType:       "channel_app_template",
			RelatedID:         tpl.ID,
			LocPostType:       "release",
			LocPostID:         state.LatestReleaseURL,
			IsRead:            false,
		})
	}
	if len(items) == 0 {
		return
	}
	if err := model.GetDB().CreateInBatches(items, 50).Error; err != nil {
		log.Printf("channel-app-update: 通知平台管理员失败: %v", err)
		return
	}
	meta.LastNotifiedVersion = state.LatestVersion
	_ = model.GetDB().Model(&model.ChannelIFormTemplateModel{}).Where("id = ?", tpl.ID).
		UpdateColumn("source_meta_json", encodeChannelAppSourceMeta(meta)).Error
}

// GetPlatformTemplateUpdateInfo resolves the cached update status for a platform app template.
func GetPlatformTemplateUpdateInfo(tpl *model.ChannelIFormTemplateModel, stateMap map[string]*model.ChannelAppUpdateStateModel) (version string, sourceType string, autoCheck bool, canRollback bool, update *ChannelAppUpdateInfoDTO) {
	if tpl == nil || tpl.PackageHash == "" {
		return "", "", false, false, nil
	}
	meta := parseChannelAppSourceMeta(tpl.SourceMetaJSON)
	version = meta.InstalledVersion
	if pkg, err := model.EmbedPackageGetByHash(tpl.PackageHash); err == nil && pkg != nil && pkg.Version != "" {
		version = pkg.Version
	}
	sourceType = strings.TrimSpace(tpl.SourceType)
	if sourceType == "" {
		if strings.TrimSpace(tpl.ManifestURL) != "" {
			sourceType = model.ChannelAppSourceURL
		} else {
			sourceType = model.ChannelAppSourceUpload
		}
	}
	autoCheck = meta.autoCheckEnabled(strings.TrimSpace(tpl.ManifestURL) != "")
	canRollback = canRollbackToPackageHash(meta.PreviousPackageHash, tpl.PackageHash)
	if u := strings.TrimSpace(tpl.ManifestURL); u != "" {
		var state *model.ChannelAppUpdateStateModel
		if stateMap != nil {
			state = stateMap[u]
		} else {
			state, _ = model.ChannelAppUpdateStateGetByURL(u)
		}
		update = buildChannelAppUpdateInfoDTO(version, meta, state)
	}
	return version, sourceType, autoCheck, canRollback, update
}

func canRollbackToPackageHash(previousHash, currentHash string) bool {
	prev := strings.TrimSpace(previousHash)
	if prev == "" || prev == strings.TrimSpace(currentHash) || !model.ValidEmbedPackageHash(prev) {
		return false
	}
	pkg, err := model.EmbedPackageGetByHash(prev)
	return err == nil && pkg != nil && pkg.GCNotBefore >= 0
}
