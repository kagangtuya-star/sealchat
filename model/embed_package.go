package model

import (
	"errors"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// EmbedPackageModel is one immutable, validated channel app ZIP. Hash covers
// the canonical manifest and every file; PublicHash covers frontend files only,
// so packages that differ only in backend code share one public asset tree.
// Manifest, file index, private archive path and publication state are server
// internals and never serialized to clients.
type EmbedPackageModel struct {
	StringPKBaseModel
	Hash               string `json:"hash" gorm:"size:64;not null;uniqueIndex:idx_embed_package_hash"`
	PublicHash         string `json:"publicHash" gorm:"size:64;not null;index"`
	AppID              string `json:"appId" gorm:"size:100;not null"`
	Name               string `json:"name" gorm:"size:200"`
	Version            string `json:"version" gorm:"size:100"`
	FrontendEntry      string `json:"frontendEntry" gorm:"size:512"`
	BackendEntry       string `json:"backendEntry,omitempty" gorm:"size:512"`
	ManifestJSON       string `json:"-" gorm:"type:text"`
	FilesJSON          string `json:"-" gorm:"type:text"`
	PrivateArchivePath string `json:"-" gorm:"size:1024"`
	PublicationJSON    string `json:"-" gorm:"type:text"`
	Size               int64  `json:"size"`
	// 0: live/unmarked; positive: first eligible Unix millisecond; -1: retry incomplete reclamation.
	GCNotBefore int64  `json:"-" gorm:"not null;default:0"`
	CreatedBy   string `json:"createdBy,omitempty" gorm:"size:100"`
}

func (*EmbedPackageModel) TableName() string { return "embed_packages" }

func normalizeEmbedPackageHash(hash string) string {
	hash = strings.ToLower(strings.TrimSpace(hash))
	if len(hash) != 64 {
		return ""
	}
	for _, r := range hash {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return ""
		}
	}
	return hash
}

// ValidEmbedPackageHash accepts only lowercase SHA-256 hex digests.
func ValidEmbedPackageHash(hash string) bool {
	return normalizeEmbedPackageHash(hash) != "" && hash == strings.ToLower(hash)
}

func EmbedPackageGetByHash(hash string) (*EmbedPackageModel, error) {
	hash = normalizeEmbedPackageHash(hash)
	if hash == "" {
		return nil, nil
	}
	var item EmbedPackageModel
	err := GetDB().Where("hash = ?", hash).Limit(1).Find(&item).Error
	if err != nil || item.ID == "" {
		return nil, err
	}
	return &item, nil
}

// EmbedPackageGetByPublicHash returns the oldest package of a public tree; all
// rows sharing a public hash carry the same publication state.
func EmbedPackageGetByPublicHash(publicHash string) (*EmbedPackageModel, error) {
	publicHash = normalizeEmbedPackageHash(publicHash)
	if publicHash == "" {
		return nil, nil
	}
	var item EmbedPackageModel
	err := GetDB().Where("public_hash = ? AND gc_not_before >= 0", publicHash).Order("created_at ASC").Order("id ASC").Limit(1).Find(&item).Error
	if err != nil || item.ID == "" {
		return nil, err
	}
	return &item, nil
}

// EmbedPackageCreate inserts an immutable package once; an existing row with
// the same content hash is returned unchanged.
func EmbedPackageCreate(item *EmbedPackageModel) (*EmbedPackageModel, error) {
	if item == nil || !ValidEmbedPackageHash(item.Hash) || !ValidEmbedPackageHash(item.PublicHash) {
		return nil, errors.New("invalid embed package hash")
	}
	if err := GetDB().Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "hash"}}, DoNothing: true}).Create(item).Error; err != nil {
		return nil, err
	}
	return EmbedPackageGetByHash(item.Hash)
}

// EmbedPackageSetPublication records one publication for every package that
// shares the public tree.
func EmbedPackageSetPublication(publicHash, publicationJSON string) error {
	publicHash = normalizeEmbedPackageHash(publicHash)
	if publicHash == "" {
		return errors.New("invalid public hash")
	}
	return GetDB().Model(&EmbedPackageModel{}).Where("public_hash = ?", publicHash).
		Updates(map[string]any{"publication_json": publicationJSON}).Error
}

// EmbedPackageReferenced reports whether a package hash is still referenced by
// a platform template or a world app source.
func EmbedPackageReferenced(tx *gorm.DB, hash string) (bool, error) {
	if tx == nil {
		tx = GetDB()
	}
	var count int64
	if err := tx.Model(&ChannelIFormTemplateModel{}).Where("package_hash = ?", hash).Count(&count).Error; err != nil || count > 0 {
		return count > 0, err
	}
	if err := tx.Model(&WorldChannelAppModel{}).Where("package_hash = ?", hash).Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}
