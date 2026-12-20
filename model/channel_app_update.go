package model

import (
	"strings"
	"time"

	"gorm.io/gorm/clause"
)

const (
	ChannelAppSourceUpload   = "upload"
	ChannelAppSourceTemplate = "template"
	ChannelAppSourceURL      = "url"
	ChannelAppSourceMarket   = "market"
)

// ChannelAppUpdateStateModel caches the latest remote release manifest check
// per unique ManifestURL so multiple worlds sharing the same remote app make
// only one conditional HTTP request (ETag / If-Modified-Since).
type ChannelAppUpdateStateModel struct {
	StringPKBaseModel
	ManifestURL         string `json:"manifestUrl" gorm:"size:1024;not null;uniqueIndex:idx_channel_app_update_manifest_url"`
	AppID               string `json:"appId" gorm:"size:100;index"`
	Name                string `json:"name" gorm:"size:200"`
	LatestVersion       string `json:"latestVersion" gorm:"size:100"`
	LatestPackageHash   string `json:"latestPackageHash,omitempty" gorm:"size:64"`
	LatestZipSHA256     string `json:"latestZipSha256,omitempty" gorm:"size:64"`
	LatestDownloadURL   string `json:"latestDownloadUrl,omitempty" gorm:"size:1024"`
	LatestReleaseURL    string `json:"latestReleaseUrl,omitempty" gorm:"size:1024"`
	LatestChangelog     string `json:"latestChangelog,omitempty" gorm:"type:text"`
	LatestPublishedAt   int64  `json:"latestPublishedAt"`
	LatestManifestJSON  string `json:"-" gorm:"type:text"`
	ETag                string `json:"-" gorm:"column:etag;size:256"`
	LastModified        string `json:"-" gorm:"size:128"`
	LastCheckedAt       int64  `json:"lastCheckedAt"`
	LastError           string `json:"lastError,omitempty" gorm:"type:text"`
	ConsecutiveFailures int    `json:"consecutiveFailures" gorm:"not null;default:0"`
	LastNotifiedVersion string `json:"-" gorm:"size:100"`
}

func (*ChannelAppUpdateStateModel) TableName() string { return "channel_app_update_states" }

func ChannelAppUpdateStateGetByURL(manifestURL string) (*ChannelAppUpdateStateModel, error) {
	manifestURL = strings.TrimSpace(manifestURL)
	if manifestURL == "" {
		return nil, nil
	}
	var item ChannelAppUpdateStateModel
	err := GetDB().Where("manifest_url = ?", manifestURL).Limit(1).Find(&item).Error
	if err != nil || item.ID == "" {
		return nil, err
	}
	return &item, nil
}

func ChannelAppUpdateStateListByURLs(urls []string) (map[string]*ChannelAppUpdateStateModel, error) {
	result := map[string]*ChannelAppUpdateStateModel{}
	clean := make([]string, 0, len(urls))
	seen := map[string]struct{}{}
	for _, raw := range urls {
		u := strings.TrimSpace(raw)
		if u == "" {
			continue
		}
		if _, ok := seen[u]; ok {
			continue
		}
		seen[u] = struct{}{}
		clean = append(clean, u)
	}
	if len(clean) == 0 {
		return result, nil
	}
	var items []*ChannelAppUpdateStateModel
	if err := GetDB().Where("manifest_url IN ?", clean).Find(&items).Error; err != nil {
		return nil, err
	}
	for _, item := range items {
		result[item.ManifestURL] = item
	}
	return result, nil
}

func ChannelAppUpdateStateUpsert(item *ChannelAppUpdateStateModel) error {
	if item == nil {
		return nil
	}
	item.ManifestURL = strings.TrimSpace(item.ManifestURL)
	if item.ManifestURL == "" {
		return nil
	}
	now := time.Now()
	if item.UpdatedAt.IsZero() {
		item.UpdatedAt = now
	}
	return GetDB().Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "manifest_url"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"app_id", "name", "latest_version", "latest_package_hash",
			"latest_zip_sha256", "latest_download_url", "latest_release_url",
			"latest_changelog", "latest_published_at", "latest_manifest_json",
			"etag", "last_modified", "last_checked_at", "last_error",
			"consecutive_failures", "last_notified_version", "updated_at",
		}),
	}).Create(item).Error
}

// ChannelAppTrackedManifestURLs returns unique non-empty manifest URLs across
// world apps and platform templates.
func ChannelAppTrackedManifestURLs() ([]string, error) {
	seen := map[string]struct{}{}
	result := []string{}
	add := func(list []string) {
		for _, raw := range list {
			u := strings.TrimSpace(raw)
			if u == "" {
				continue
			}
			if _, ok := seen[u]; ok {
				continue
			}
			seen[u] = struct{}{}
			result = append(result, u)
		}
	}
	var worldURLs []string
	if err := GetDB().Model(&WorldChannelAppModel{}).
		Where("manifest_url <> ''").
		Distinct("manifest_url").
		Pluck("manifest_url", &worldURLs).Error; err != nil {
		return nil, err
	}
	add(worldURLs)

	var templateURLs []string
	if err := GetDB().Model(&ChannelIFormTemplateModel{}).
		Where("package_hash <> '' AND manifest_url <> '' AND archived = ?", false).
		Distinct("manifest_url").
		Pluck("manifest_url", &templateURLs).Error; err != nil {
		return nil, err
	}
	add(templateURLs)
	return result, nil
}
