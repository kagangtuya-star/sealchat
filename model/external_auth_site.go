package model

import "time"

// ExternalAuthSiteModel 是平台管理员认可的外部网站（SealChat Connect 客户端）。
// 只保存客户端密钥的哈希；ID 即对外公开的 client_id。
type ExternalAuthSiteModel struct {
	ID           string    `gorm:"primaryKey;size:32" json:"id"`
	Name         string    `gorm:"size:64;not null" json:"name"`
	RedirectURIs []string  `gorm:"serializer:json;type:text;not null" json:"redirectUris"`
	LaunchURL    string    `gorm:"type:text" json:"launchUrl"`
	AutoApprove  bool      `json:"autoApprove"`
	Enabled      bool      `json:"enabled"`
	SecretHash   string    `gorm:"size:64;not null" json:"-"`
	SecretHint   string    `gorm:"size:8" json:"secretHint"`
	CreatedBy    string    `gorm:"size:64" json:"-"`
	CreatedAt    time.Time `json:"createdAt"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

func (*ExternalAuthSiteModel) TableName() string { return "external_auth_sites" }
