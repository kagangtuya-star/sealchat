package service

import (
	"encoding/json"
	"errors"
	"strings"

	"gorm.io/gorm"

	"sealchat/model"
	"sealchat/pm"
	"sealchat/utils"
)

type ChannelExtensionScope = model.ChannelExtensionScope

var ChannelExtensionCapabilities = []string{"context.read", "user.read", "members.read", "world.admins.read", "characters.read", "characterCard.read", "characterCard.write", "permissions.read", "storage.read", "storage.write", "events.subscribe", "events.publish", "messages.send", "attachments.upload", "attachments.read", "attachments.replace", "attachments.delete", "attachments.manage", "theater.dialogue.subscribe", "theater.character.read",
	"notes.read", "notes.write", "notes.push", "clues.read", "clues.write", "clues.publish", "notifications.read", "notifications.show", "notifications.push"}

func HasChannelExtensionCapability(capabilities []string, expected string) bool {
	for _, capability := range capabilities {
		if strings.TrimSpace(capability) == expected {
			return true
		}
	}
	return false
}

func ChannelExtensionWriteCapability(capability string) bool {
	switch capability {
	case "notes.write", "notes.push", "clues.write", "clues.publish", "notifications.show", "notifications.push":
		return true
	}
	return capability == "storage.write" || capability == "events.publish" || capability == "messages.send" || capability == "characterCard.write" || capability == "attachments.upload" || capability == "attachments.replace" || capability == "attachments.delete" || capability == "attachments.manage"
}

func ChannelExtensionRequiresTextSendPermission(capability, scopeType string) bool {
	// UI script storage is independent of posting messages; iForms retain their
	// existing text-send requirement. Observer/read-only checks apply separately.
	return (capability == "storage.write" && scopeType != "ui-customization") || capability == "events.publish" || capability == "messages.send" || capability == "notifications.push"
}

func uiCustomizationChannelCapabilities(m *model.UICustomizationPackageModel) []string {
	capabilities := []string{}
	if m.ChannelCapabilitiesJSON != "" {
		_ = json.Unmarshal([]byte(m.ChannelCapabilitiesJSON), &capabilities)
	}
	if capabilities == nil {
		return []string{}
	}
	return capabilities
}

type ResolvedChannelExtensionScope struct {
	Scope        ChannelExtensionScope
	ChannelID    string
	WorldID      string
	Capabilities []string
	Form         *model.ChannelIFormModel
	// App is set for "app" scopes; StorageOwner is always derived server-side.
	App          *ResolvedChannelApp
	StorageOwner model.ChannelExtensionStorageOwner
}

// GC notifications start with a physical key; only package IDs with a matching
// hash may recover a customization scope. The key itself is never a public ID.
func ChannelExtensionScopeForNamespace(key string) (ChannelExtensionScope, bool) {
	if strings.HasPrefix(key, model.ChannelAppNamespacePrefix) {
		return ChannelExtensionScope{Type: model.ChannelExtensionScopeApp, ID: strings.TrimPrefix(key, model.ChannelAppNamespacePrefix)}, true
	}
	if !strings.HasPrefix(key, "uic_") {
		return ChannelExtensionScope{Type: "iform", ID: key}, true
	}
	var packages []model.UICustomizationPackageModel
	if err := model.GetDB().Select("id").Find(&packages).Error; err != nil {
		return ChannelExtensionScope{}, false
	}
	for _, pkg := range packages {
		scope := ChannelExtensionScope{Type: "ui-customization", ID: pkg.ID}
		if scope.StorageNamespaceKey() == key {
			return scope, true
		}
	}
	return ChannelExtensionScope{}, false
}

// ResolveChannelExtensionScope uses saved policy/package state, never client package metadata.
func ResolveChannelExtensionScope(actorID, channelID string, scope ChannelExtensionScope, capability string, readOnly bool, policy *utils.UICustomizationPolicyConfig) (*ResolvedChannelExtensionScope, error) {
	channelID = strings.TrimSpace(channelID)
	if channelID == "" || len(channelID) > 100 || !scope.Valid() {
		return nil, errors.New("INVALID_PARAMS: missing channel_id or scope")
	}
	if actorID == "" || !CanReadChannelByUserId(actorID, channelID) {
		return nil, errors.New("PERMISSION_DENIED")
	}
	channel, err := model.ChannelGet(channelID)
	if err != nil || channel == nil {
		return nil, errors.New("NOT_FOUND: channel")
	}
	if ChannelExtensionWriteCapability(capability) && readOnly {
		return nil, errors.New("PERMISSION_DENIED")
	}
	if ChannelExtensionRequiresTextSendPermission(capability, scope.Type) && !pm.CanWithChannelRole(actorID, channelID, pm.PermFuncChannelTextSend, pm.PermFuncChannelTextSendAll) {
		return nil, errors.New("PERMISSION_DENIED")
	}
	result := &ResolvedChannelExtensionScope{Scope: scope, ChannelID: channelID, WorldID: channel.WorldID}
	switch scope.Type {
	case "iform":
		local, err := model.ChannelIFormGet(channelID, scope.ID)
		if err != nil {
			return nil, err
		}
		if local != nil {
			resolved, err := ResolveChannelIForm(local)
			if err != nil {
				return nil, err
			}
			result.Form = local
			if resolved != nil {
				if resolved.Metadata.TemplateMissing {
					return nil, errors.New("NOT_FOUND: form template")
				}
				result.Form = resolved.Form
			}
		}
		if result.Form == nil {
			forms, err := ListEffectiveChannelIForms(channelID)
			if err != nil {
				return nil, err
			}
			for _, item := range forms {
				if item != nil && item.ID == scope.ID {
					if item.TemplateMissing {
						return nil, errors.New("NOT_FOUND: form template")
					}
					result.Form = item.ChannelIFormModel
					break
				}
			}
		}
		// App instances never answer through the legacy iform scope.
		if result.Form == nil || result.Form.WorldAppID != "" {
			return nil, errors.New("NOT_FOUND: form")
		}
		if !result.Form.BridgePolicy.Enabled {
			return nil, errors.New("CAPABILITY_DENIED")
		}
		result.Capabilities = result.Form.BridgePolicy.Capabilities
	case "ui-customization":
		var pkg model.UICustomizationPackageModel
		if err := model.GetDB().Where("id = ?", scope.ID).Take(&pkg).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, errors.New("NOT_FOUND: package")
			}
			return nil, err
		}
		if pkg.JS == "" {
			return nil, errors.New("CAPABILITY_DENIED: package has no script")
		}
		if pkg.BuiltinKey != "" {
			return nil, errors.New("CAPABILITY_DENIED: builtin package does not expose channel APIs")
		}
		if channel.WorldID == "" {
			return nil, errors.New("NOT_FOUND: channel")
		}
		var references int64
		if !pkg.Enabled && pkg.ScopeType == "platform" && pkg.ScopeID == "" && utils.NormalizeUICustomizationPolicy(policy).AllowWorldCSS {
			if err := model.GetDB().Model(&model.WorldUICustomizationPlatformRefModel{}).
				Where("world_id = ? AND platform_package_id = ?", channel.WorldID, pkg.ID).Count(&references).Error; err != nil {
				return nil, err
			}
		}
		if !uiCustomizationPackageEnabled(&pkg, channel.WorldID, references > 0, policy) {
			return nil, errors.New("CAPABILITY_DENIED: package is not enabled in this world")
		}
		if pkg.ScopeType == "world" {
			if pkg.ScopeID != channel.WorldID {
				return nil, errors.New("CAPABILITY_DENIED: package belongs to another world")
			}
			if !utils.NormalizeUICustomizationPolicy(policy).AllowWorldJS || !utils.NormalizeUICustomizationPolicy(policy).AllowWorldCSS {
				return nil, errors.New("CAPABILITY_DENIED: world scripts are disabled")
			}
			if !IsWorldMember(channel.WorldID, actorID) {
				return nil, errors.New("CAPABILITY_DENIED: world membership required")
			}
		} else if pkg.ScopeType != "platform" || pkg.ScopeID != "" {
			return nil, errors.New("CAPABILITY_DENIED: invalid package scope")
		}
		world, err := GetWorldByID(channel.WorldID)
		if err != nil || world.Status != "active" {
			return nil, errors.New("NOT_FOUND: world")
		}
		result.Capabilities = uiCustomizationChannelCapabilities(&pkg)
	case model.ChannelExtensionScopeApp:
		app, err := ResolveChannelAppInstance(scope.ID)
		if err != nil {
			if errors.Is(err, ErrChannelAppNotFound) {
				return nil, errors.New("NOT_FOUND: app")
			}
			return nil, err
		}
		instance := app.Instance
		if channel.WorldID == "" || instance.WorldID != channel.WorldID {
			return nil, errors.New("NOT_FOUND: app")
		}
		if instance.AppScope == model.ChannelAppScopeChannel && instance.ChannelID != channelID {
			return nil, errors.New("NOT_FOUND: app")
		}
		if instance.AppScope == model.ChannelAppScopeWorld && instance.ChannelID != "" {
			return nil, errors.New("NOT_FOUND: app")
		}
		if !app.WorldApp.Enabled {
			return nil, errors.New("CAPABILITY_DENIED: app is not enabled in this world")
		}
		world, err := GetWorldByID(channel.WorldID)
		if err != nil || world.Status != "active" {
			return nil, errors.New("NOT_FOUND: world")
		}
		result.App = app
		result.Capabilities = app.FrontendCapabilities
		if channelAppHasFrontendInterop(app) {
			result.Capabilities = append(append([]string{}, app.FrontendCapabilities...), ChannelAppInteropFrontendCapability)
		}
		result.StorageOwner = app.StorageOwner()
	}
	if result.StorageOwner.Kind == "" {
		result.StorageOwner = model.LegacyChannelStorageOwner(channelID, scope.StorageNamespaceKey())
	}
	if !HasChannelExtensionCapability(result.Capabilities, capability) {
		if scope.Type == "ui-customization" {
			return nil, errors.New("CAPABILITY_DENIED: package does not declare " + capability)
		}
		return nil, errors.New("CAPABILITY_DENIED")
	}
	return result, nil
}
