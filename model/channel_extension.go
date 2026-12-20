package model

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"

	"gorm.io/gorm"
)

const (
	ChannelExtensionScopeApp = "app"
	// Physical namespace key prefix of channel app instances; reserved so a
	// legacy iForm ID can never alias an app namespace.
	ChannelAppNamespacePrefix = "app_"
	// app_ + instance ID must fit the 100-character form_id column.
	channelAppInstanceIDMax = 96
)

// ChannelExtensionScope is the logical owner of channel-local extension data.
// Physical table/column names stay unchanged so existing iForm data needs no migration.
type ChannelExtensionScope struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

func (s ChannelExtensionScope) StorageNamespaceKey() string {
	switch s.Type {
	case "iform":
		return s.ID
	case ChannelExtensionScopeApp:
		return ChannelAppNamespacePrefix + s.ID
	}
	sum := sha256.Sum256([]byte(s.ID))
	return "uic_" + hex.EncodeToString(sum[:])
}

func (s ChannelExtensionScope) Valid() bool {
	if s.ID == "" || len(s.ID) > 100 || strings.TrimSpace(s.ID) != s.ID || strings.ContainsRune(s.ID, '\x00') {
		return false
	}
	switch s.Type {
	case "iform":
		return !strings.HasPrefix(s.ID, "uic_") && !strings.HasPrefix(s.ID, ChannelAppNamespacePrefix)
	case "ui-customization":
		return true
	case ChannelExtensionScopeApp:
		return len(s.ID) <= channelAppInstanceIDMax
	}
	return false
}

const (
	StorageOwnerLegacyChannel = "legacy-channel"
	StorageOwnerAppChannel    = "app-channel"
	StorageOwnerAppWorld      = "app-world"
)

// ChannelExtensionStorageOwner is the server-resolved owner of one namespace.
// Legacy iForm/UI customization data and channel app instances are keyed by a
// real channel; world app instances use an empty ChannelID plus WorldID. It is
// only built from persisted instance data, never from client input.
type ChannelExtensionStorageOwner struct {
	Kind         string
	ChannelID    string
	WorldID      string
	NamespaceKey string
}

func LegacyChannelStorageOwner(channelID, namespaceKey string) ChannelExtensionStorageOwner {
	return ChannelExtensionStorageOwner{Kind: StorageOwnerLegacyChannel, ChannelID: strings.TrimSpace(channelID), NamespaceKey: strings.TrimSpace(namespaceKey)}
}

func (o ChannelExtensionStorageOwner) validate() error {
	appKey := strings.HasPrefix(o.NamespaceKey, ChannelAppNamespacePrefix)
	if o.NamespaceKey == "" || len(o.NamespaceKey) > 100 {
		return errors.New("INVALID_PARAMS: missing storage scope")
	}
	switch o.Kind {
	case StorageOwnerLegacyChannel:
		if o.ChannelID == "" || appKey {
			return errors.New("INVALID_PARAMS: missing storage scope")
		}
	case StorageOwnerAppChannel:
		if o.ChannelID == "" || !appKey {
			return errors.New("INVALID_PARAMS: missing storage scope")
		}
	case StorageOwnerAppWorld:
		if o.ChannelID != "" || o.WorldID == "" || !appKey {
			return errors.New("INVALID_PARAMS: missing storage scope")
		}
	default:
		return errors.New("INVALID_PARAMS: missing storage scope")
	}
	return nil
}

// Empty channelID removes this scope across channels, within the caller transaction.
func ChannelExtensionStorageCleanupTx(tx *gorm.DB, channelID string, scope ChannelExtensionScope) error {
	if channelID == "" {
		return ChannelExtensionStorageDeleteByNamespaceKeyTx(tx, scope.StorageNamespaceKey())
	}
	return ChannelExtensionStorageDeleteByNamespaceScopeTx(tx, channelID, scope.StorageNamespaceKey())
}
