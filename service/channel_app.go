package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"

	"sealchat/model"
	"sealchat/pm"
)

var (
	ErrChannelAppNotFound     = errors.New("频道应用不存在")
	ErrChannelAppPermission   = errors.New("没有权限管理频道应用")
	ErrChannelAppConflict     = errors.New("世界中已存在同 id 的应用；替换来源请对该应用执行更新")
	ErrChannelAppInvalid      = errors.New("频道应用参数无效")
	ErrChannelAppDisabled     = errors.New("世界应用尚未启用")
	ErrChannelAppTokenChanged = errors.New("token 已再次重置，本次生成的 token 已失效")
)

// Backend status of an app: no backend, runnable, or waiting for required
// world configuration.
const (
	ChannelAppBackendNone           = "none"
	ChannelAppBackendEnabled        = "enabled"
	ChannelAppBackendConfigRequired = "config-required"
)

// Readiness of a world app, derived on read in this priority order. It lets
// every world member see why an app cannot be installed without exposing
// configuration values.
const (
	ChannelAppReadinessUnavailable = "unavailable"  // code source cannot be resolved
	ChannelAppReadinessPending     = "pending"      // imported but not enabled
	ChannelAppReadinessNeedsConfig = "needs_config" // enabled, required config/secret missing
	ChannelAppReadinessLimited     = "limited"      // enabled, some requested capabilities not approved
	ChannelAppReadinessReady       = "ready"
)

type ChannelAppInvalidError struct{ Message string }

func (e *ChannelAppInvalidError) Error() string { return e.Message }
func (e *ChannelAppInvalidError) Unwrap() error { return ErrChannelAppInvalid }

func channelAppInvalid(format string, args ...any) error {
	return &ChannelAppInvalidError{Message: fmt.Sprintf(format, args...)}
}

// ChannelAppConflictError names the existing world app an import collided
// with, so clients can offer an explicit source update instead.
type ChannelAppConflictError struct{ WorldAppID string }

func (e *ChannelAppConflictError) Error() string { return ErrChannelAppConflict.Error() }
func (e *ChannelAppConflictError) Unwrap() error { return ErrChannelAppConflict }

// ResolvedChannelApp is the authoritative, server-side view of one instance.
type ResolvedChannelApp struct {
	Instance             *model.ChannelIFormModel
	WorldApp             *model.WorldChannelAppModel
	Package              *model.EmbedPackageModel
	Manifest             ChannelAppManifest
	Approved             []string
	FrontendCapabilities []string
	MissingCapabilities  []string
	Generation           string
}

// ChannelAppView is attached to effective iForm DTOs. ChannelID of the DTO is
// the viewing channel; OwnerChannelID/WorldID describe persistent ownership.
type ChannelAppView struct {
	WorldAppID          string   `json:"worldAppId"`
	InstanceID          string   `json:"instanceId"`
	AppID               string   `json:"appId"`
	Name                string   `json:"name"`
	Version             string   `json:"version,omitempty"`
	Scope               string   `json:"scope"`
	WorldID             string   `json:"worldId"`
	OwnerChannelID      string   `json:"ownerChannelId,omitempty"`
	PublicHash          string   `json:"publicHash,omitempty"`
	EntryURL            string   `json:"entryUrl,omitempty"`
	Enabled             bool     `json:"enabled"`
	Available           bool     `json:"available"`
	Readiness           string   `json:"readiness"`
	Capabilities        []string `json:"capabilities"`
	MissingCapabilities []string `json:"missingCapabilities,omitempty"`
	BackendStatus       string   `json:"backendStatus"`
	Generation          string   `json:"generation,omitempty"`
	// Approved imports or event exports allow a frontend interop session.
	Interop bool `json:"interop,omitempty"`
	// Presentation is the author recommendation from the package manifest.
	Presentation *model.WebPresentation `json:"presentation,omitempty"`
}

func stringSetContains(values []string, value string) bool {
	for _, item := range values {
		if item == value {
			return true
		}
	}
	return false
}

func decodeStringList(raw string) []string {
	values := []string{}
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &values)
	}
	if values == nil {
		return []string{}
	}
	return values
}

// channelAppFrontendCapabilities intersects the frontend declaration with the
// world approval. backend.call requires a backend in the same package.
func channelAppFrontendCapabilities(manifest ChannelAppManifest, approved []string) (effective, missing []string) {
	effective, missing = []string{}, []string{}
	if manifest.Frontend == nil {
		return
	}
	for _, capability := range manifest.Frontend.Capabilities {
		if capability == "backend.call" {
			if manifest.Backend == nil {
				continue
			}
		} else if !HasChannelExtensionCapability(ChannelExtensionCapabilities, capability) {
			continue
		}
		if stringSetContains(approved, capability) {
			effective = append(effective, capability)
		} else {
			missing = append(missing, capability)
		}
	}
	return
}

func channelAppRequestedCapabilities(manifest ChannelAppManifest) []string {
	result := []string{}
	if manifest.Frontend != nil {
		result = append(result, manifest.Frontend.Capabilities...)
	}
	if manifest.Backend != nil {
		for _, capability := range manifest.Backend.Capabilities {
			if !stringSetContains(result, capability) {
				result = append(result, capability)
			}
		}
	}
	return append(result, channelAppInteropCapabilities(manifest)...)
}

func channelAppGeneration(packageHash string, policyRevision, appRevision int64) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s:%d:%d", packageHash, policyRevision, appRevision)))
	return hex.EncodeToString(sum[:8])
}

// ChannelAppEntryURL is the SealChat-managed document URL; never a CDN URL.
func ChannelAppEntryURL(pkg *model.EmbedPackageModel) string {
	if pkg == nil {
		return ""
	}
	return "/api/v1/embed-runtime/" + pkg.PublicHash + "/" + pkg.Hash + "/" + pkg.FrontendEntry
}

// resolveWorldAppPackage follows the platform template's current package or
// the world upload; there is no per-channel code pointer.
func resolveWorldAppPackage(app *model.WorldChannelAppModel) (*model.EmbedPackageModel, error) {
	hash := app.PackageHash
	if ref := strings.TrimSpace(app.TemplateRef); ref != "" {
		origin, key, err := ParseChannelIFormTemplateRef(ref)
		if err != nil || origin != "platform" {
			return nil, ErrChannelAppNotFound
		}
		var template model.ChannelIFormTemplateModel
		if err := model.GetDB().Where("id = ?", key).Limit(1).Find(&template).Error; err != nil {
			return nil, err
		}
		if template.ID == "" || template.PackageHash == "" || template.Archived || !template.Enabled {
			return nil, ErrChannelAppNotFound
		}
		hash = template.PackageHash
	}
	pkg, err := model.EmbedPackageGetByHash(hash)
	if err != nil {
		return nil, err
	}
	if pkg == nil {
		return nil, ErrChannelAppNotFound
	}
	return pkg, nil
}

func resolveChannelAppWithRoot(instance *model.ChannelIFormModel, app *model.WorldChannelAppModel) (*ResolvedChannelApp, error) {
	if instance == nil || app == nil || app.WorldID != instance.WorldID || instance.WorldAppID != app.ID {
		return nil, ErrChannelAppNotFound
	}
	pkg, err := resolveWorldAppPackage(app)
	if err != nil {
		return nil, err
	}
	manifest, err := EmbedPackageManifest(pkg)
	if err != nil {
		return nil, err
	}
	approved := decodeStringList(app.ApprovedCapabilitiesJSON)
	effective, missing := channelAppFrontendCapabilities(manifest, approved)
	return &ResolvedChannelApp{
		Instance: instance, WorldApp: app, Package: pkg, Manifest: manifest, Approved: approved,
		FrontendCapabilities: effective, MissingCapabilities: missing,
		Generation: channelAppGeneration(pkg.Hash, app.PolicyRevision, instance.AppRevision),
	}, nil
}

// ResolveChannelAppInstance resolves instance → world app → package.
func ResolveChannelAppInstance(instanceID string) (*ResolvedChannelApp, error) {
	instance, err := model.ChannelAppInstanceGet(instanceID)
	if err != nil {
		return nil, err
	}
	if instance == nil {
		return nil, ErrChannelAppNotFound
	}
	app, err := model.WorldChannelAppGetByID(instance.WorldAppID)
	if err != nil {
		return nil, err
	}
	return resolveChannelAppWithRoot(instance, app)
}

// StorageOwner derives the namespace owner from persisted instance data.
func (r *ResolvedChannelApp) StorageOwner() model.ChannelExtensionStorageOwner {
	key := model.ChannelExtensionScope{Type: model.ChannelExtensionScopeApp, ID: r.Instance.ID}.StorageNamespaceKey()
	if r.Instance.AppScope == model.ChannelAppScopeWorld {
		return model.ChannelExtensionStorageOwner{Kind: model.StorageOwnerAppWorld, WorldID: r.Instance.WorldID, NamespaceKey: key}
	}
	return model.ChannelExtensionStorageOwner{Kind: model.StorageOwnerAppChannel, ChannelID: r.Instance.ChannelID, WorldID: r.Instance.WorldID, NamespaceKey: key}
}

func (r *ResolvedChannelApp) View() *ChannelAppView {
	backend := ChannelAppBackendStatus(r)
	return &ChannelAppView{
		WorldAppID: r.WorldApp.ID, InstanceID: r.Instance.ID, AppID: r.WorldApp.AppID,
		Name: r.Manifest.Name, Version: r.Manifest.Version, Scope: r.Instance.AppScope,
		WorldID: r.Instance.WorldID, OwnerChannelID: r.Instance.ChannelID,
		PublicHash: r.Package.PublicHash, EntryURL: ChannelAppEntryURL(r.Package),
		Enabled: r.WorldApp.Enabled, Available: true,
		Readiness:    channelAppReadiness(r.WorldApp.Enabled, len(channelAppMissingConfig(r)) > 0, channelAppRequestedCapabilities(r.Manifest), r.Approved),
		Capabilities: r.FrontendCapabilities, MissingCapabilities: r.MissingCapabilities,
		BackendStatus: backend, Generation: r.Generation, Interop: r.WorldApp.Enabled && channelAppHasFrontendInterop(r),
		Presentation: channelAppRecommendedPresentation(r.Manifest),
	}
}

// channelAppRecommendedPresentation returns nil while the author declares
// nothing, so existing apps keep their previous payload.
func channelAppRecommendedPresentation(manifest ChannelAppManifest) *model.WebPresentation {
	if manifest.Frontend == nil || manifest.Frontend.Presentation == nil {
		return nil
	}
	presentation := manifest.Frontend.Presentation.Normalized()
	if presentation.IsZero() {
		return nil
	}
	return &presentation
}

// applyChannelAppViews replaces code/capability fields of app instance rows
// with values resolved from their world app. Unavailable apps get no URL.
func applyChannelAppViews(items []*ChannelIFormView) {
	roots := map[string]*model.WorldChannelAppModel{}
	for _, item := range items {
		if item == nil || item.ChannelIFormModel == nil || item.WorldAppID == "" {
			continue
		}
		root, ok := roots[item.WorldAppID]
		if !ok {
			root, _ = model.WorldChannelAppGetByID(item.WorldAppID)
			roots[item.WorldAppID] = root
		}
		form := *item.ChannelIFormModel
		form.Url, form.EmbedCode = "", ""
		form.BridgePolicy = model.ChannelIFormBridgePolicy{}
		resolved, err := resolveChannelAppWithRoot(item.ChannelIFormModel, root)
		if err != nil {
			item.App = &ChannelAppView{WorldAppID: item.WorldAppID, InstanceID: item.ID, Scope: item.AppScope, WorldID: item.WorldID, OwnerChannelID: item.ChannelIFormModel.ChannelID, Capabilities: []string{}, BackendStatus: ChannelAppBackendNone, Readiness: ChannelAppReadinessUnavailable}
			if root != nil {
				item.App.AppID, item.App.Enabled = root.AppID, root.Enabled
			}
			item.ChannelIFormModel = &form
			continue
		}
		view := resolved.View()
		item.App = view
		if view.Enabled {
			form.Url = view.EntryURL
			// Managed apps only ever handshake from an opaque origin.
			form.BridgePolicy = model.ChannelIFormBridgePolicy{Enabled: true, Capabilities: append([]string(nil), view.Capabilities...)}
		}
		item.ChannelIFormModel = &form
	}
}

func canManageWorldChannelApps(actorID, worldID string) bool {
	return actorID != "" && (IsWorldAdmin(worldID, actorID) || pm.CanWithSystemRole(actorID, pm.PermModAdmin))
}

// CanManageChannelAppInstances mirrors the iForm management rule.
func CanManageChannelAppInstances(actorID, channelID string) bool {
	if actorID == "" || channelID == "" {
		return false
	}
	if pm.CanWithChannelRole(actorID, channelID, pm.PermFuncChannelIFormManage) {
		return true
	}
	channel, err := model.ChannelGet(channelID)
	return err == nil && channel != nil && channel.UserID == actorID
}

func requireActiveWorld(worldID string) error {
	world, err := GetWorldByID(worldID)
	if err != nil || world == nil || world.Status != "active" {
		return ErrChannelAppNotFound
	}
	return nil
}

// WorldChannelAppDTO is the management view. Config, schema and secret state
// are only filled for world managers; secret values are never returned.
type WorldChannelAppDTO struct {
	ID                            string                           `json:"id"`
	WorldID                       string                           `json:"worldId"`
	AppID                         string                           `json:"appId"`
	Name                          string                           `json:"name"`
	Version                       string                           `json:"version,omitempty"`
	Source                        string                           `json:"source"`
	TemplateRef                   string                           `json:"templateRef,omitempty"`
	PackageHash                   string                           `json:"packageHash,omitempty"`
	PublicHash                    string                           `json:"publicHash,omitempty"`
	Available                     bool                             `json:"available"`
	Enabled                       bool                             `json:"enabled"`
	Readiness                     string                           `json:"readiness"`
	PolicyRevision                int64                            `json:"policyRevision"`
	RequestedFrontendCapabilities []string                         `json:"requestedFrontendCapabilities"`
	RequestedBackendCapabilities  []string                         `json:"requestedBackendCapabilities"`
	ApprovedCapabilities          []string                         `json:"approvedCapabilities"`
	EffectiveFrontendCapabilities []string                         `json:"effectiveFrontendCapabilities"`
	MissingCapabilities           []string                         `json:"missingCapabilities"`
	RequestedInteropCapabilities  []string                         `json:"requestedInteropCapabilities"`
	Interop                       *ChannelAppInteropDTO            `json:"interop,omitempty"`
	HasBackend                    bool                             `json:"hasBackend"`
	BackendStatus                 string                           `json:"backendStatus"`
	DefaultScope                  string                           `json:"defaultScope,omitempty"`
	Builtins                      map[string]string                `json:"builtins,omitempty"`
	NetworkOrigins                []string                         `json:"networkOrigins,omitempty"`
	ConfigSchema                  map[string]ChannelAppConfigField `json:"configSchema,omitempty"`
	Config                        map[string]any                   `json:"config,omitempty"`
	SecretsConfigured             map[string]bool                  `json:"secretsConfigured,omitempty"`
	ConfigMissing                 []string                         `json:"configMissing,omitempty"`
	AssetBackend                  string                           `json:"assetBackend,omitempty"`
	CDNReady                      bool                             `json:"cdnReady"`
	CDNReason                     string                           `json:"cdnReason,omitempty"`
	InstanceCount                 int64                            `json:"instanceCount"`
	ExternalEndpoints             *ChannelAppExternalEndpoints     `json:"externalEndpoints,omitempty"`
	ExternalTokenConfigured       bool                             `json:"externalTokenConfigured,omitempty"`
	TokenRevision                 int64                            `json:"tokenRevision,omitempty"`
	SourceType                    string                           `json:"sourceType,omitempty"`
	ManifestURL                   string                           `json:"manifestUrl,omitempty"`
	AutoCheck                     bool                             `json:"autoCheck,omitempty"`
	AutoCheckDue                  bool                             `json:"autoCheckDue,omitempty"`
	CanRollback                   bool                             `json:"canRollback,omitempty"`
	PreviousVersion               string                           `json:"previousVersion,omitempty"`
	ReleaseURL                    string                           `json:"releaseUrl,omitempty"`
	Update                        *ChannelAppUpdateInfoDTO         `json:"update,omitempty"`
	CanManage                     bool                             `json:"canManage"`
	CreatedAt                     int64                            `json:"createdAt"`
	UpdatedAt                     int64                            `json:"updatedAt"`
}

func buildWorldChannelAppDTO(app *model.WorldChannelAppModel, canManage bool) *WorldChannelAppDTO {
	return buildWorldChannelAppDTOWithStates(app, canManage, nil)
}

func buildWorldChannelAppDTOWithStates(app *model.WorldChannelAppModel, canManage bool, stateMap map[string]*model.ChannelAppUpdateStateModel) *WorldChannelAppDTO {
	meta := parseChannelAppSourceMeta(app.SourceMetaJSON)
	manifestURL := strings.TrimSpace(app.ManifestURL)
	sourceType := strings.TrimSpace(app.SourceType)
	if sourceType == "" {
		switch {
		case app.TemplateRef != "":
			sourceType = model.ChannelAppSourceTemplate
		case manifestURL != "":
			sourceType = model.ChannelAppSourceURL
		default:
			sourceType = model.ChannelAppSourceUpload
		}
	}
	dto := &WorldChannelAppDTO{
		ID: app.ID, WorldID: app.WorldID, AppID: app.AppID, TemplateRef: app.TemplateRef, PackageHash: app.PackageHash,
		Enabled: app.Enabled, PolicyRevision: app.PolicyRevision, Source: "upload",
		SourceType:                    sourceType,
		AutoCheck:                     meta.autoCheckEnabled(manifestURL != "" && app.TemplateRef == ""),
		PreviousVersion:               meta.PreviousVersion,
		RequestedFrontendCapabilities: []string{}, RequestedBackendCapabilities: []string{},
		ApprovedCapabilities: decodeStringList(app.ApprovedCapabilitiesJSON), EffectiveFrontendCapabilities: []string{},
		MissingCapabilities: []string{}, RequestedInteropCapabilities: []string{}, BackendStatus: ChannelAppBackendNone, CanManage: canManage,
		CreatedAt: app.CreatedAt.UnixMilli(), UpdatedAt: app.UpdatedAt.UnixMilli(),
	}
	if canManage {
		dto.ManifestURL = manifestURL
		dto.ReleaseURL = meta.InstalledReleaseURL
	}
	if app.TemplateRef != "" {
		dto.Source = "template"
	} else {
		dto.CanRollback = canRollbackToPackageHash(meta.PreviousPackageHash, app.PackageHash)
	}
	_ = model.GetDB().Model(&model.ChannelIFormModel{}).Where("world_app_id = ?", app.ID).Count(&dto.InstanceCount).Error
	pkg, err := resolveWorldAppPackage(app)
	if err != nil {
		dto.Name, dto.Readiness = app.AppID, ChannelAppReadinessUnavailable
		if canManage && app.TemplateRef == "" && manifestURL != "" {
			var state *model.ChannelAppUpdateStateModel
			if stateMap != nil {
				state = stateMap[manifestURL]
			} else {
				state, _ = model.ChannelAppUpdateStateGetByURL(manifestURL)
			}
			dto.Update = buildChannelAppUpdateInfoDTO(meta.InstalledVersion, meta, state)
		}
		return dto
	}
	manifest, _ := EmbedPackageManifest(pkg)
	dto.Available, dto.Name, dto.Version, dto.PublicHash = true, manifest.Name, manifest.Version, pkg.PublicHash
	if app.TemplateRef != "" {
		dto.PackageHash = pkg.Hash
	} else if canManage && manifestURL != "" {
		var state *model.ChannelAppUpdateStateModel
		if stateMap != nil {
			state = stateMap[manifestURL]
		} else {
			state, _ = model.ChannelAppUpdateStateGetByURL(manifestURL)
		}
		dto.Update = buildChannelAppUpdateInfoDTO(dto.Version, meta, state)
	}
	if manifest.Frontend != nil {
		dto.RequestedFrontendCapabilities = append(dto.RequestedFrontendCapabilities, manifest.Frontend.Capabilities...)
	}
	if manifest.Backend != nil {
		dto.HasBackend, dto.BackendStatus, dto.DefaultScope = true, ChannelAppBackendEnabled, manifest.Backend.DefaultScope
		dto.RequestedBackendCapabilities = append(dto.RequestedBackendCapabilities, manifest.Backend.Capabilities...)
	}
	dto.EffectiveFrontendCapabilities, dto.MissingCapabilities = channelAppFrontendCapabilities(manifest, dto.ApprovedCapabilities)
	if interop := channelAppInteropCapabilities(manifest); len(interop) > 0 {
		dto.RequestedInteropCapabilities = interop
	}
	dto.Interop = buildChannelAppInteropDTO(app, manifest, dto.ApprovedCapabilities)
	dto.Builtins = manifest.Builtins
	if manifest.Network != nil {
		dto.NetworkOrigins = manifest.Network.Origins
	}
	if dto.HasBackend {
		dto.BackendStatus = ChannelAppBackendStatus(&ResolvedChannelApp{WorldApp: app, Package: pkg, Manifest: manifest})
	}
	publication := parseEmbedPublication(pkg)
	dto.AssetBackend, dto.CDNReady, dto.CDNReason = string(publication.Backend), publication.CDN.Ready, publication.CDN.Reason
	config := map[string]any{}
	if app.ConfigJSON != "" {
		_ = json.Unmarshal([]byte(app.ConfigJSON), &config)
	}
	secrets := map[string]string{}
	if app.SecretsJSON != "" {
		_ = json.Unmarshal([]byte(app.SecretsJSON), &secrets)
	}
	effectiveConfig, secretsConfigured, configMissing := map[string]any{}, map[string]bool{}, []string{}
	keys := make([]string, 0, len(manifest.ConfigSchema))
	for key := range manifest.ConfigSchema {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		field := manifest.ConfigSchema[key]
		if field.Secret {
			secretsConfigured[key] = secrets[key] != ""
			if field.Required && secrets[key] == "" {
				configMissing = append(configMissing, key)
			}
			continue
		}
		if value, ok := config[key]; ok {
			effectiveConfig[key] = value
		} else if field.Default != nil {
			effectiveConfig[key] = field.Default
		} else if field.Required {
			configMissing = append(configMissing, key)
		}
	}
	dto.Readiness = channelAppReadiness(app.Enabled, len(configMissing) > 0, channelAppRequestedCapabilities(manifest), dto.ApprovedCapabilities)
	if !canManage {
		return dto
	}
	dto.ExternalTokenConfigured, dto.TokenRevision = app.TokenHash != "", app.TokenRevision
	if requestsExternalEndpoints(manifest) {
		dto.ExternalEndpoints = packageExternalEndpoints(pkg, manifest)
	}
	dto.ConfigSchema = manifest.ConfigSchema
	dto.Config, dto.SecretsConfigured, dto.ConfigMissing = effectiveConfig, secretsConfigured, configMissing
	return dto
}

// channelAppReadiness derives the readiness of an available world app.
func channelAppReadiness(enabled, configMissing bool, requested, approved []string) string {
	if !enabled {
		return ChannelAppReadinessPending
	}
	if configMissing {
		return ChannelAppReadinessNeedsConfig
	}
	for _, capability := range requested {
		if !stringSetContains(approved, capability) {
			return ChannelAppReadinessLimited
		}
	}
	return ChannelAppReadinessReady
}

// ListWorldChannelApps is readable by world members so channel managers can
// install approved apps; only world managers receive configuration.
func ListWorldChannelApps(actorID, worldID string) ([]*WorldChannelAppDTO, error) {
	if err := requireActiveWorld(worldID); err != nil {
		return nil, err
	}
	canManage := canManageWorldChannelApps(actorID, worldID)
	if !canManage && !IsWorldMember(worldID, actorID) {
		return nil, ErrChannelAppPermission
	}
	apps, err := model.WorldChannelAppList(worldID)
	if err != nil {
		return nil, err
	}
	manifestURLs := make([]string, 0, len(apps))
	for _, app := range apps {
		if canManage && app.TemplateRef == "" && strings.TrimSpace(app.ManifestURL) != "" {
			manifestURLs = append(manifestURLs, strings.TrimSpace(app.ManifestURL))
		}
	}
	stateMap, _ := model.ChannelAppUpdateStateListByURLs(manifestURLs)
	result := make([]*WorldChannelAppDTO, 0, len(apps))
	for _, app := range apps {
		dto := buildWorldChannelAppDTOWithStates(app, canManage, stateMap)
		dto.AutoCheckDue = canManage && dto.AutoCheck && channelAppCheckDue(dto.Update)
		result = append(result, dto)
	}
	return result, nil
}

func GetWorldChannelApp(actorID, worldID, worldAppID string) (*WorldChannelAppDTO, error) {
	if err := requireActiveWorld(worldID); err != nil {
		return nil, err
	}
	canManage := canManageWorldChannelApps(actorID, worldID)
	if !canManage && !IsWorldMember(worldID, actorID) {
		return nil, ErrChannelAppPermission
	}
	app, err := model.WorldChannelAppGet(worldID, worldAppID)
	if err != nil {
		return nil, err
	}
	if app == nil {
		return nil, ErrChannelAppNotFound
	}
	return buildWorldChannelAppDTO(app, canManage), nil
}

// ChannelAppImportSource is an uploaded ZIP path, a platform template, or a remote URL.
type ChannelAppImportSource struct {
	ZipPath     string
	TemplateRef string
	RemoteURL   string
	Expected    *ChannelAppExpectedRelease
	BatchUpdate bool
	UseMirror   *bool
	SourceType  string
	RegistryID  string
	ListingID   string
}

func buildSourceMetaFromRemote(existing ChannelAppSourceMeta, resolved ChannelAppResolvedRemoteSource, pkg *model.EmbedPackageModel, prevHash, prevVersion string) ChannelAppSourceMeta {
	meta := existing
	if resolved.RegistryID != "" {
		meta.RegistryID = resolved.RegistryID
	}
	if resolved.ListingID != "" {
		meta.ListingID = resolved.ListingID
	}
	meta.InstalledDownloadURL = resolved.DownloadURL
	meta.InstalledZipSHA256 = resolved.ZipSHA256
	if pkg != nil {
		meta.InstalledVersion = pkg.Version
	}
	if resolved.Manifest != nil {
		meta.InstalledReleaseURL = resolved.Manifest.ReleaseURL
		meta.InstalledPublishedAt = parseReleasePublishedAt(resolved.Manifest.PublishedAt)
		if meta.InstalledVersion == "" {
			meta.InstalledVersion = resolved.Manifest.Version
		}
	}
	if prevHash != "" && (pkg == nil || prevHash != pkg.Hash) {
		meta.PreviousPackageHash = prevHash
		meta.PreviousVersion = prevVersion
	}
	return meta
}

func channelAppPackageFromSource(ctx context.Context, actorID string, source ChannelAppImportSource, expectedAppID string) (*model.EmbedPackageModel, string, *ChannelAppResolvedRemoteSource, error) {
	if ref := strings.TrimSpace(source.TemplateRef); ref != "" {
		origin, key, err := ParseChannelIFormTemplateRef(ref)
		if err != nil || origin != "platform" {
			return nil, "", nil, channelAppInvalid("只能从平台应用模板导入")
		}
		app := &model.WorldChannelAppModel{TemplateRef: "platform:" + key}
		pkg, err := resolveWorldAppPackage(app)
		if err != nil {
			return nil, "", nil, channelAppInvalid("平台模板不可用或不是应用包模板")
		}
		return pkg, app.TemplateRef, nil, nil
	}
	if strings.TrimSpace(source.RemoteURL) != "" {
		pkg, resolved, err := DownloadRemoteChannelAppPackage(ctx, actorID, source, expectedAppID)
		if err != nil {
			return nil, "", nil, err
		}
		return pkg, "", &resolved, nil
	}
	if strings.TrimSpace(source.ZipPath) == "" {
		return nil, "", nil, channelAppInvalid("缺少应用包或远程链接")
	}
	validated, err := ValidateEmbedPackageZip(source.ZipPath)
	if err != nil {
		return nil, "", nil, err
	}
	defer validated.Cleanup()
	pkg, err := StoreEmbedPackage(ctx, validated, source.ZipPath, actorID)
	return pkg, "", nil, err
}

// ImportWorldChannelApp creates a disabled world app. Importing an id that
// already exists never silently replaces its source.
func ImportWorldChannelApp(ctx context.Context, actorID, worldID string, source ChannelAppImportSource) (*WorldChannelAppDTO, error) {
	embedReferenceGate.RLock()
	defer embedReferenceGate.RUnlock()
	if err := requireActiveWorld(worldID); err != nil {
		return nil, err
	}
	if !canManageWorldChannelApps(actorID, worldID) {
		return nil, ErrChannelAppPermission
	}
	pkg, templateRef, resolvedRemote, err := channelAppPackageFromSource(ctx, actorID, source, "")
	if err != nil {
		return nil, err
	}
	if existing, err := model.WorldChannelAppGetByAppID(worldID, pkg.AppID); err != nil {
		return nil, err
	} else if existing != nil {
		return nil, &ChannelAppConflictError{WorldAppID: existing.ID}
	}
	app := &model.WorldChannelAppModel{WorldID: worldID, AppID: pkg.AppID, TemplateRef: templateRef, ApprovedCapabilitiesJSON: "[]", CreatedBy: actorID, UpdatedBy: actorID}
	if templateRef != "" {
		app.SourceType = model.ChannelAppSourceTemplate
	} else {
		app.PackageHash = pkg.Hash
		if resolvedRemote != nil {
			app.SourceType = resolvedRemote.SourceType
			app.ManifestURL = resolvedRemote.ManifestURL
			app.SourceMetaJSON = encodeChannelAppSourceMeta(buildSourceMetaFromRemote(ChannelAppSourceMeta{}, *resolvedRemote, pkg, "", ""))
		} else {
			app.SourceType = model.ChannelAppSourceUpload
			app.SourceMetaJSON = encodeChannelAppSourceMeta(ChannelAppSourceMeta{InstalledVersion: pkg.Version})
		}
	}
	if err := model.GetDB().Create(app).Error; err != nil {
		if existing, _ := model.WorldChannelAppGetByAppID(worldID, pkg.AppID); existing != nil {
			return nil, &ChannelAppConflictError{WorldAppID: existing.ID}
		}
		return nil, err
	}
	return buildWorldChannelAppDTO(app, true), nil
}

// UpdateWorldChannelAppSource is the explicit source replacement: code changes
// automatically, while id, instances, config, secrets, approvals and storage
// stay. New capabilities are never auto-approved.
func UpdateWorldChannelAppSource(ctx context.Context, actorID, worldID, worldAppID string, source ChannelAppImportSource) (*WorldChannelAppDTO, error) {
	embedReferenceGate.RLock()
	defer embedReferenceGate.RUnlock()
	if err := requireActiveWorld(worldID); err != nil {
		return nil, err
	}
	if !canManageWorldChannelApps(actorID, worldID) {
		return nil, ErrChannelAppPermission
	}
	app, err := model.WorldChannelAppGet(worldID, worldAppID)
	if err != nil {
		return nil, err
	}
	if app == nil {
		return nil, ErrChannelAppNotFound
	}
	// One-click update: when no new source is passed, reuse the tracked manifestUrl.
	if strings.TrimSpace(source.TemplateRef) == "" && strings.TrimSpace(source.ZipPath) == "" && strings.TrimSpace(source.RemoteURL) == "" {
		if app.TemplateRef == "" && strings.TrimSpace(app.ManifestURL) != "" {
			source.RemoteURL = strings.TrimSpace(app.ManifestURL)
		}
	}
	prevHash := ""
	prevVersion := ""
	if app.TemplateRef == "" && app.PackageHash != "" {
		prevHash = app.PackageHash
		if prevPkg, err := model.EmbedPackageGetByHash(app.PackageHash); err == nil && prevPkg != nil {
			prevVersion = prevPkg.Version
		}
	}
	if source.BatchUpdate && app.TemplateRef != "" {
		return nil, channelAppInvalid("平台模板由平台管理员更新")
	}
	if err := validateBatchRelease(source, app.ManifestURL, app.AppID, prevVersion, app.SourceMetaJSON); err != nil {
		return nil, err
	}
	pkg, templateRef, resolvedRemote, err := channelAppPackageFromSource(ctx, actorID, source, app.AppID)
	if err != nil {
		return nil, err
	}
	if pkg.AppID != app.AppID {
		return nil, channelAppInvalid("新包的 manifest id（%s）与当前应用（%s）不一致", pkg.AppID, app.AppID)
	}
	meta := parseChannelAppSourceMeta(app.SourceMetaJSON)
	updates := map[string]any{
		"template_ref": templateRef,
		"updated_by":   actorID,
	}
	if templateRef != "" {
		updates["package_hash"] = ""
		updates["source_type"] = model.ChannelAppSourceTemplate
		updates["manifest_url"] = ""
		meta.PreviousPackageHash = ""
		meta.PreviousVersion = ""
		updates["source_meta_json"] = encodeChannelAppSourceMeta(meta)
	} else if resolvedRemote != nil {
		updates["package_hash"] = pkg.Hash
		updates["source_type"] = resolvedRemote.SourceType
		if resolvedRemote.ManifestURL != "" {
			updates["manifest_url"] = resolvedRemote.ManifestURL
		}
		nextMeta := buildSourceMetaFromRemote(meta, *resolvedRemote, pkg, prevHash, prevVersion)
		updates["source_meta_json"] = encodeChannelAppSourceMeta(nextMeta)
	} else {
		updates["package_hash"] = pkg.Hash
		if strings.TrimSpace(app.ManifestURL) == "" {
			updates["source_type"] = model.ChannelAppSourceUpload
		}
		if prevHash != "" && prevHash != pkg.Hash {
			meta.PreviousPackageHash = prevHash
			meta.PreviousVersion = prevVersion
		}
		meta.InstalledVersion = pkg.Version
		meta.InstalledZipSHA256 = ""
		updates["source_meta_json"] = encodeChannelAppSourceMeta(meta)
	}
	if source.BatchUpdate {
		updates["updated_at"] = time.Now()
		result := model.GetDB().Model(&model.WorldChannelAppModel{}).
			Where("world_id = ? AND id = ? AND package_hash = ? AND manifest_url = ? AND updated_at = ?", worldID, worldAppID, app.PackageHash, app.ManifestURL, app.UpdatedAt).
			Updates(updates)
		if result.Error != nil {
			return nil, result.Error
		}
		if result.RowsAffected != 1 {
			return nil, channelAppInvalid("应用已变更，请重新检查更新")
		}
	} else if err := model.WorldChannelAppUpdate(worldID, worldAppID, updates); err != nil {
		return nil, err
	}
	// Old generation stops; config, secrets, token and storage stay.
	RefreshChannelAppWorldApp(worldAppID)
	app, err = model.WorldChannelAppGet(worldID, worldAppID)
	if err != nil || app == nil {
		return nil, ErrChannelAppNotFound
	}
	return buildWorldChannelAppDTO(app, true), nil
}

// PreviewWorldChannelAppRemote fetches and validates a remote release manifest
// (or direct ZIP link) for preview before importing into a world.
func PreviewWorldChannelAppRemote(ctx context.Context, actorID, worldID, rawURL string, useMirror *bool) (*ChannelAppRemotePreviewDTO, error) {
	if err := requireActiveWorld(worldID); err != nil {
		return nil, err
	}
	if !canManageWorldChannelApps(actorID, worldID) {
		return nil, ErrChannelAppPermission
	}
	return PreviewRemoteChannelApp(ctx, rawURL, useMirror, func(appID string) (string, string, string, string) {
		existing, err := model.WorldChannelAppGetByAppID(worldID, appID)
		if err != nil || existing == nil {
			return "", "", "", ""
		}
		meta := parseChannelAppSourceMeta(existing.SourceMetaJSON)
		name := existing.AppID
		version := meta.InstalledVersion
		if pkg, err := resolveWorldAppPackage(existing); err == nil && pkg != nil {
			if pkg.Name != "" {
				name = pkg.Name
			}
			if pkg.Version != "" {
				version = pkg.Version
			}
		}
		return existing.ID, name, version, meta.InstalledZipSHA256
	})
}

// RollbackWorldChannelApp restores the immediately preceding package hash
// recorded before the last update.
func RollbackWorldChannelApp(actorID, worldID, worldAppID string) (*WorldChannelAppDTO, error) {
	embedReferenceGate.RLock()
	defer embedReferenceGate.RUnlock()
	if err := requireActiveWorld(worldID); err != nil {
		return nil, err
	}
	if !canManageWorldChannelApps(actorID, worldID) {
		return nil, ErrChannelAppPermission
	}
	app, err := model.WorldChannelAppGet(worldID, worldAppID)
	if err != nil {
		return nil, err
	}
	if app == nil {
		return nil, ErrChannelAppNotFound
	}
	if app.TemplateRef != "" {
		return nil, channelAppInvalid("跟随平台模板的应用不支持单独回滚")
	}
	meta := parseChannelAppSourceMeta(app.SourceMetaJSON)
	if !canRollbackToPackageHash(meta.PreviousPackageHash, app.PackageHash) {
		return nil, channelAppInvalid("没有可回滚的历史版本（旧版本可能已被清理）")
	}
	targetPkg, err := model.EmbedPackageGetByHash(meta.PreviousPackageHash)
	if err != nil || targetPkg == nil {
		return nil, channelAppInvalid("历史版本包已不可用")
	}
	if targetPkg.AppID != app.AppID {
		return nil, channelAppInvalid("历史版本包与应用 ID 不匹配")
	}
	currentVersion := meta.InstalledVersion
	if curPkg, err := model.EmbedPackageGetByHash(app.PackageHash); err == nil && curPkg != nil && curPkg.Version != "" {
		currentVersion = curPkg.Version
	}
	oldHash := app.PackageHash
	meta.PreviousPackageHash = oldHash
	meta.PreviousVersion = currentVersion
	meta.InstalledVersion = targetPkg.Version
	meta.InstalledZipSHA256 = ""
	if err := model.WorldChannelAppUpdate(worldID, worldAppID, map[string]any{
		"package_hash":     targetPkg.Hash,
		"source_meta_json": encodeChannelAppSourceMeta(meta),
		"updated_by":       actorID,
	}); err != nil {
		return nil, err
	}
	RefreshChannelAppWorldApp(worldAppID)
	app, err = model.WorldChannelAppGet(worldID, worldAppID)
	if err != nil || app == nil {
		return nil, ErrChannelAppNotFound
	}
	return buildWorldChannelAppDTO(app, true), nil
}

// WorldChannelAppPatch changes only world-level policy. Secrets map nil to
// "clear"; omitted keys stay unchanged.
type WorldChannelAppPatch struct {
	Enabled              *bool              `json:"enabled"`
	ApprovedCapabilities *[]string          `json:"approvedCapabilities"`
	Config               map[string]any     `json:"config"`
	Secrets              map[string]*string `json:"secrets"`
	ManifestURL          *string            `json:"manifestUrl"`
	AutoCheck            *bool              `json:"autoCheck"`
}

func PatchWorldChannelApp(actorID, worldID, worldAppID string, patch WorldChannelAppPatch) (*WorldChannelAppDTO, error) {
	if err := requireActiveWorld(worldID); err != nil {
		return nil, err
	}
	if !canManageWorldChannelApps(actorID, worldID) {
		return nil, ErrChannelAppPermission
	}
	app, err := model.WorldChannelAppGet(worldID, worldAppID)
	if err != nil {
		return nil, err
	}
	if app == nil {
		return nil, ErrChannelAppNotFound
	}
	pkg, err := resolveWorldAppPackage(app)
	if err != nil {
		return nil, channelAppInvalid("应用代码来源不可用")
	}
	manifest, err := EmbedPackageManifest(pkg)
	if err != nil {
		return nil, err
	}
	updates := map[string]any{"updated_by": actorID}
	if patch.Enabled != nil {
		updates["enabled"] = *patch.Enabled
	}
	if patch.ApprovedCapabilities != nil {
		requested := channelAppRequestedCapabilities(manifest)
		approved := []string{}
		for _, capability := range *patch.ApprovedCapabilities {
			capability = strings.TrimSpace(capability)
			if !stringSetContains(requested, capability) {
				return nil, channelAppInvalid("只能批准应用声明的能力：%s", capability)
			}
			if !stringSetContains(approved, capability) {
				approved = append(approved, capability)
			}
		}
		sort.Strings(approved)
		current := decodeStringList(app.ApprovedCapabilitiesJSON)
		sort.Strings(current)
		if strings.Join(current, "\x00") != strings.Join(approved, "\x00") {
			data, _ := json.Marshal(approved)
			updates["approved_capabilities_json"] = string(data)
			updates["policy_revision"] = gorm.Expr("policy_revision + 1")
		}
	}
	if patch.Config != nil {
		config := map[string]any{}
		if app.ConfigJSON != "" {
			_ = json.Unmarshal([]byte(app.ConfigJSON), &config)
		}
		for key, value := range patch.Config {
			field, ok := manifest.ConfigSchema[key]
			if !ok || field.Secret {
				return nil, channelAppInvalid("未知或机密配置项：%s", key)
			}
			if value == nil {
				delete(config, key)
				continue
			}
			if !channelAppConfigValueMatches(field.Type, value) {
				return nil, channelAppInvalid("配置项 %s 类型应为 %s", key, field.Type)
			}
			if text, ok := value.(string); ok && len(text) > 4096 {
				return nil, channelAppInvalid("配置项 %s 过长", key)
			}
			config[key] = value
		}
		data, _ := json.Marshal(config)
		updates["config_json"] = string(data)
	}
	if patch.Secrets != nil {
		secrets := map[string]string{}
		if app.SecretsJSON != "" {
			_ = json.Unmarshal([]byte(app.SecretsJSON), &secrets)
		}
		for key, value := range patch.Secrets {
			field, ok := manifest.ConfigSchema[key]
			if !ok || !field.Secret {
				return nil, channelAppInvalid("未知机密配置项：%s", key)
			}
			if value == nil || *value == "" {
				delete(secrets, key)
				continue
			}
			if len(*value) > 4096 {
				return nil, channelAppInvalid("机密配置 %s 过长", key)
			}
			secrets[key] = *value
		}
		data, _ := json.Marshal(secrets)
		updates["secrets_json"] = string(data)
	}
	if patch.ManifestURL != nil {
		if app.TemplateRef != "" {
			return nil, channelAppInvalid("跟随平台模板的应用不能单独设置更新链接")
		}
		trimmed := strings.TrimSpace(*patch.ManifestURL)
		if trimmed == "" {
			updates["manifest_url"] = ""
			if app.SourceType == model.ChannelAppSourceURL {
				updates["source_type"] = model.ChannelAppSourceUpload
			}
		} else {
			normalized, isZipHint, _, err := normalizeRemoteAppInputURL(trimmed)
			if err != nil {
				return nil, err
			}
			if isZipHint {
				return nil, channelAppInvalid("更新链接不能是直接 ZIP，请填写发布清单 sealchat-app.json 链接或 GitHub 仓库链接")
			}
			updates["manifest_url"] = normalized
			if app.SourceType == "" || app.SourceType == model.ChannelAppSourceUpload {
				updates["source_type"] = model.ChannelAppSourceURL
			}
		}
	}
	if patch.AutoCheck != nil {
		meta := parseChannelAppSourceMeta(app.SourceMetaJSON)
		v := *patch.AutoCheck
		meta.AutoCheck = &v
		updates["source_meta_json"] = encodeChannelAppSourceMeta(meta)
	}
	if err := model.WorldChannelAppUpdate(worldID, worldAppID, updates); err != nil {
		return nil, err
	}
	if patch.Enabled != nil || patch.ApprovedCapabilities != nil {
		RefreshChannelAppWorldApp(worldAppID)
	} else if patch.Config != nil || patch.Secrets != nil {
		// Runtimes read config live; only startup instances waiting for
		// required config need activation.
		ActivateChannelAppStartup(worldAppID)
	}
	app, err = model.WorldChannelAppGet(worldID, worldAppID)
	if err != nil || app == nil {
		return nil, ErrChannelAppNotFound
	}
	return buildWorldChannelAppDTO(app, true), nil
}

// ChannelAppAffectedChannels lists channels whose effective iForm list shows
// instances of this world app.
func ChannelAppAffectedChannels(worldID, worldAppID string) ([]string, error) {
	instances, err := model.ChannelAppInstanceList(worldAppID)
	if err != nil {
		return nil, err
	}
	seen := map[string]struct{}{}
	result := []string{}
	add := func(id string) {
		if _, ok := seen[id]; !ok && id != "" {
			seen[id] = struct{}{}
			result = append(result, id)
		}
	}
	worldWide := false
	for _, instance := range instances {
		if instance.AppScope == model.ChannelAppScopeWorld {
			worldWide = true
		}
		add(instance.ChannelID)
	}
	if worldWide {
		channels, err := ChannelAppWorldChannelIDs(worldID)
		if err != nil {
			return nil, err
		}
		for _, id := range channels {
			add(id)
		}
	}
	return result, nil
}

// ChannelAppWorldChannelIDs lists active channels of a world in stable order.
func ChannelAppWorldChannelIDs(worldID string) ([]string, error) {
	var ids []string
	err := model.GetDB().Model(&model.ChannelModel{}).Where("world_id = ? AND status = ?", worldID, model.ChannelStatusActive).
		Order("created_at ASC").Order("id ASC").Pluck("id", &ids).Error
	return ids, err
}

// DeleteWorldChannelApp is the explicit uninstall; world archive never calls it.
func DeleteWorldChannelApp(actorID, worldID, worldAppID string) ([]string, error) {
	if !canManageWorldChannelApps(actorID, worldID) {
		return nil, ErrChannelAppPermission
	}
	app, err := model.WorldChannelAppGet(worldID, worldAppID)
	if err != nil {
		return nil, err
	}
	if app == nil {
		return nil, ErrChannelAppNotFound
	}
	affected, err := ChannelAppAffectedChannels(worldID, worldAppID)
	if err != nil {
		return nil, err
	}
	err = model.GetDB().Transaction(func(tx *gorm.DB) error {
		return model.WorldChannelAppDeleteTx(tx, worldID, worldAppID)
	})
	if err == nil {
		StopChannelAppWorldApp(worldAppID)
	}
	return affected, err
}

// ChannelAppExternalTokenPrefix marks world-app gateway tokens.
const ChannelAppExternalTokenPrefix = "scapp_"

// ChannelAppTokenReset carries the only copy of a new gateway token.
type ChannelAppTokenReset struct {
	Token         string              `json:"token"`
	TokenRevision int64               `json:"tokenRevision"`
	Item          *WorldChannelAppDTO `json:"item"`
}

// ResetWorldChannelAppToken issues the single external gateway token of a
// world app, replacing any previous one. Only its SHA-256 and revision are
// stored; requests, sockets and executions of older revisions stop at once.
// Effects they already committed stay committed.
func ResetWorldChannelAppToken(actorID, worldID, worldAppID string) (*ChannelAppTokenReset, error) {
	if err := requireActiveWorld(worldID); err != nil {
		return nil, err
	}
	if !canManageWorldChannelApps(actorID, worldID) {
		return nil, ErrChannelAppPermission
	}
	secret, err := randomPersonalKey(32)
	if err != nil {
		return nil, err
	}
	token := ChannelAppExternalTokenPrefix + secret
	var revision int64
	err = model.GetDB().Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&model.WorldChannelAppModel{}).Where("world_id = ? AND id = ?", worldID, worldAppID).Updates(map[string]any{
			"token_hash": personalKeyHash(token), "token_revision": gorm.Expr("token_revision + 1"), "updated_by": actorID, "updated_at": time.Now(),
		})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return ErrChannelAppNotFound
		}
		var revisions []int64
		if err := tx.Model(&model.WorldChannelAppModel{}).Where("id = ?", worldAppID).Pluck("token_revision", &revisions).Error; err != nil {
			return err
		}
		if len(revisions) != 1 {
			return ErrChannelAppNotFound
		}
		revision = revisions[0]
		return nil
	})
	if err != nil {
		return nil, err
	}
	revokeChannelAppExternalToken(worldAppID, revision)
	app, err := model.WorldChannelAppGet(worldID, worldAppID)
	if err != nil {
		return nil, err
	}
	if app == nil {
		return nil, ErrChannelAppNotFound
	}
	if app.TokenRevision != revision {
		return nil, ErrChannelAppTokenChanged
	}
	return &ChannelAppTokenReset{Token: token, TokenRevision: revision, Item: buildWorldChannelAppDTO(app, true)}, nil
}

// ChannelAppInstanceRequest describes a new instance. Display fields only;
// capabilities and configuration are inherited from the world app.
type ChannelAppInstanceRequest struct {
	Scope           string                          `json:"scope"`
	ChannelID       string                          `json:"channelId"`
	Name            string                          `json:"name"`
	DefaultWidth    int                             `json:"defaultWidth"`
	DefaultHeight   int                             `json:"defaultHeight"`
	DefaultFloating *bool                           `json:"defaultFloating,omitempty"`
	Presentation    *model.ChannelIFormPresentation `json:"presentation,omitempty"`
}

type ChannelAppInstanceDTO struct {
	ID             string                          `json:"id"`
	WorldAppID     string                          `json:"worldAppId"`
	Scope          string                          `json:"scope"`
	WorldID        string                          `json:"worldId"`
	OwnerChannelID string                          `json:"ownerChannelId,omitempty"`
	Name           string                          `json:"name"`
	DefaultWidth   int                             `json:"defaultWidth"`
	DefaultHeight  int                             `json:"defaultHeight"`
	Presentation   *model.ChannelIFormPresentation `json:"presentation,omitempty"`
	CreatedAt      int64                           `json:"createdAt"`
}

func channelAppInstanceDTO(instance *model.ChannelIFormModel) *ChannelAppInstanceDTO {
	dto := &ChannelAppInstanceDTO{
		ID: instance.ID, WorldAppID: instance.WorldAppID, Scope: instance.AppScope,
		WorldID: instance.WorldID, OwnerChannelID: instance.ChannelID, Name: instance.Name,
		DefaultWidth: instance.DefaultWidth, DefaultHeight: instance.DefaultHeight, CreatedAt: instance.CreatedAt.UnixMilli(),
	}
	if !instance.Presentation.IsZero() {
		dto.Presentation = &instance.Presentation
	}
	return dto
}

func ListChannelAppInstances(actorID, worldID, worldAppID string) ([]*ChannelAppInstanceDTO, error) {
	manager := canManageWorldChannelApps(actorID, worldID)
	if !manager && !IsWorldMember(worldID, actorID) {
		return nil, ErrChannelAppPermission
	}
	app, err := model.WorldChannelAppGet(worldID, worldAppID)
	if err != nil {
		return nil, err
	}
	if app == nil {
		return nil, ErrChannelAppNotFound
	}
	instances, err := model.ChannelAppInstanceList(worldAppID)
	if err != nil {
		return nil, err
	}
	result := make([]*ChannelAppInstanceDTO, 0, len(instances))
	readable := map[string]bool{}
	for _, instance := range instances {
		if !manager && instance.AppScope != model.ChannelAppScopeWorld {
			if _, checked := readable[instance.ChannelID]; !checked {
				readable[instance.ChannelID] = CanReadChannelByUserId(actorID, instance.ChannelID)
			}
			if !readable[instance.ChannelID] {
				continue
			}
		}
		result = append(result, channelAppInstanceDTO(instance))
	}
	return result, nil
}

// CreateChannelAppInstance installs an approved world app as a world instance
// (world managers) or as an instance owned by one channel (channel iForm
// managers). It never copies code, configuration or capabilities.
func CreateChannelAppInstance(actorID, worldID, worldAppID string, request ChannelAppInstanceRequest) (*ChannelAppInstanceDTO, error) {
	if err := requireActiveWorld(worldID); err != nil {
		return nil, err
	}
	app, err := model.WorldChannelAppGet(worldID, worldAppID)
	if err != nil {
		return nil, err
	}
	if app == nil {
		return nil, ErrChannelAppNotFound
	}
	if !app.Enabled {
		return nil, ErrChannelAppDisabled
	}
	pkg, err := resolveWorldAppPackage(app)
	if err != nil {
		return nil, channelAppInvalid("应用代码来源不可用")
	}
	instance := &model.ChannelIFormModel{WorldAppID: app.ID, WorldID: worldID, AppScope: request.Scope, CreatedBy: actorID, UpdatedBy: actorID, AllowPopout: true, DefaultFloating: true}
	if request.DefaultFloating != nil {
		instance.DefaultFloating = *request.DefaultFloating
	}
	switch request.Scope {
	case model.ChannelAppScopeWorld:
		if !canManageWorldChannelApps(actorID, worldID) {
			return nil, ErrChannelAppPermission
		}
	case model.ChannelAppScopeChannel:
		channelID := strings.TrimSpace(request.ChannelID)
		channel, err := model.ChannelGet(channelID)
		if err != nil || channel == nil || channel.ID == "" || channel.WorldID != worldID || channel.Status != model.ChannelStatusActive {
			return nil, ErrChannelAppNotFound
		}
		if !CanManageChannelAppInstances(actorID, channelID) && !canManageWorldChannelApps(actorID, worldID) {
			return nil, ErrChannelAppPermission
		}
		instance.ChannelID = channelID
	default:
		return nil, channelAppInvalid("scope 只能是 world 或 channel")
	}
	if request.Presentation != nil {
		if err := request.Presentation.Validate(); err != nil {
			return nil, channelAppInvalid("%s", err)
		}
		instance.Presentation = request.Presentation.Normalized()
	}
	instance.Name = strings.TrimSpace(request.Name)
	if instance.Name == "" {
		instance.Name = pkg.Name
	}
	if len([]rune(instance.Name)) > 100 {
		return nil, channelAppInvalid("名称过长")
	}
	instance.DefaultWidth, instance.DefaultHeight = request.DefaultWidth, request.DefaultHeight
	if instance.DefaultWidth <= 0 {
		instance.DefaultWidth = 720
	}
	if instance.DefaultHeight <= 0 {
		instance.DefaultHeight = 520
	}
	instance.OrderIndex = int(time.Now().Unix())
	if err := model.ChannelAppInstanceCreate(instance); err != nil {
		return nil, err
	}
	return channelAppInstanceDTO(instance), nil
}

// DeleteChannelAppInstance removes one instance and only its own namespace.
func DeleteChannelAppInstance(actorID, worldID, worldAppID, instanceID string) ([]string, error) {
	instance, err := model.ChannelAppInstanceGet(instanceID)
	if err != nil {
		return nil, err
	}
	if instance == nil || instance.WorldID != worldID || instance.WorldAppID != worldAppID {
		return nil, ErrChannelAppNotFound
	}
	affected := []string{}
	if instance.AppScope == model.ChannelAppScopeWorld {
		if !canManageWorldChannelApps(actorID, worldID) {
			return nil, ErrChannelAppPermission
		}
		if affected, err = ChannelAppWorldChannelIDs(worldID); err != nil {
			return nil, err
		}
	} else {
		if !CanManageChannelAppInstances(actorID, instance.ChannelID) && !canManageWorldChannelApps(actorID, worldID) {
			return nil, ErrChannelAppPermission
		}
		affected = append(affected, instance.ChannelID)
	}
	err = model.GetDB().Transaction(func(tx *gorm.DB) error {
		return model.ChannelAppInstanceDeleteTx(tx, instanceID)
	})
	if err == nil {
		StopChannelAppInstance(instanceID)
	}
	return affected, err
}

// ExportWorldChannelApp returns the private validated archive. It contains the
// manifest and code only; config, secrets and tokens live in the database.
func ExportWorldChannelApp(actorID, worldID, worldAppID string) (string, string, error) {
	if !canManageWorldChannelApps(actorID, worldID) {
		return "", "", ErrChannelAppPermission
	}
	app, err := model.WorldChannelAppGet(worldID, worldAppID)
	if err != nil {
		return "", "", err
	}
	if app == nil {
		return "", "", ErrChannelAppNotFound
	}
	pkg, err := resolveWorldAppPackage(app)
	if err != nil {
		return "", "", err
	}
	name := pkg.AppID
	if pkg.Version != "" {
		name += "-" + pkg.Version
	}
	return pkg.PrivateArchivePath, sanitizeChannelAppFilename(name) + ".zip", nil
}

func sanitizeChannelAppFilename(value string) string {
	var builder strings.Builder
	for _, r := range value {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_' {
			builder.WriteRune(r)
		} else {
			builder.WriteRune('_')
		}
	}
	if builder.Len() == 0 {
		return "channel-app"
	}
	return builder.String()
}

// CreateChannelIFormTemplateFromPackage creates an enabled platform app
// template straight from a ZIP. Name comes from the manifest; the template
// has no URL/HTML of its own.
func CreateChannelIFormTemplateFromPackage(ctx context.Context, actorID, zipPath string) (*model.ChannelIFormTemplateModel, *model.EmbedPackageModel, error) {
	embedReferenceGate.RLock()
	defer embedReferenceGate.RUnlock()
	validated, err := ValidateEmbedPackageZip(zipPath)
	if err != nil {
		return nil, nil, err
	}
	defer validated.Cleanup()
	pkg, err := StoreEmbedPackage(ctx, validated, zipPath, actorID)
	if err != nil {
		return nil, nil, err
	}
	name := strings.TrimSpace(validated.Manifest.Name)
	if name == "" {
		name = pkg.AppID
	}
	template := &model.ChannelIFormTemplateModel{
		Name: name, PackageHash: pkg.Hash, AllowPopout: true, Enabled: true,
		SourceType:     model.ChannelAppSourceUpload,
		SourceMetaJSON: encodeChannelAppSourceMeta(ChannelAppSourceMeta{InstalledVersion: pkg.Version}),
		CreatedBy:      actorID, UpdatedBy: actorID,
	}
	if err := model.GetDB().Create(template).Error; err != nil {
		return nil, nil, err
	}
	return template, pkg, nil
}

// SetChannelIFormTemplatePackage turns a platform template into an app
// template. World apps following it switch code automatically.
func SetChannelIFormTemplatePackage(ctx context.Context, actorID, templateID, zipPath string) (*model.EmbedPackageModel, error) {
	embedReferenceGate.RLock()
	defer embedReferenceGate.RUnlock()
	var template model.ChannelIFormTemplateModel
	if err := model.GetDB().Where("id = ?", templateID).Limit(1).Find(&template).Error; err != nil {
		return nil, err
	}
	if template.ID == "" {
		return nil, ErrChannelIFormTemplateMissing
	}
	validated, err := ValidateEmbedPackageZip(zipPath)
	if err != nil {
		return nil, err
	}
	defer validated.Cleanup()
	pkg, err := StoreEmbedPackage(ctx, validated, zipPath, actorID)
	if err != nil {
		return nil, err
	}
	prevHash := ""
	prevVersion := ""
	if template.PackageHash != "" {
		if previous, _ := model.EmbedPackageGetByHash(template.PackageHash); previous != nil {
			if previous.AppID != pkg.AppID {
				return nil, channelAppInvalid("模板已绑定应用 %s，不能替换为 %s", previous.AppID, pkg.AppID)
			}
			prevHash = template.PackageHash
			prevVersion = previous.Version
		}
	}
	meta := parseChannelAppSourceMeta(template.SourceMetaJSON)
	if prevHash != "" && prevHash != pkg.Hash {
		meta.PreviousPackageHash = prevHash
		meta.PreviousVersion = prevVersion
	}
	meta.InstalledVersion = pkg.Version
	meta.InstalledZipSHA256 = ""
	updates := map[string]any{
		"package_hash":     pkg.Hash,
		"source_meta_json": encodeChannelAppSourceMeta(meta),
		"updated_by":       actorID,
		"updated_at":       time.Now(),
	}
	if strings.TrimSpace(template.SourceType) == "" && strings.TrimSpace(template.ManifestURL) == "" {
		updates["source_type"] = model.ChannelAppSourceUpload
	}
	err = model.GetDB().Model(&model.ChannelIFormTemplateModel{}).Where("id = ?", template.ID).Updates(updates).Error
	if err == nil {
		refreshChannelAppTemplateFollowers(template.ID)
	}
	return pkg, err
}

// PreviewPlatformTemplateRemote previews a remote app release for platform template import.
func PreviewPlatformTemplateRemote(ctx context.Context, rawURL string, useMirror *bool) (*ChannelAppRemotePreviewDTO, error) {
	return PreviewRemoteChannelApp(ctx, rawURL, useMirror, func(appID string) (string, string, string, string) {
		var templates []model.ChannelIFormTemplateModel
		if err := model.GetDB().Where("package_hash <> '' AND archived = ?", false).Find(&templates).Error; err != nil {
			return "", "", "", ""
		}
		for _, tpl := range templates {
			pkg, err := model.EmbedPackageGetByHash(tpl.PackageHash)
			if err != nil || pkg == nil || pkg.AppID != appID {
				continue
			}
			meta := parseChannelAppSourceMeta(tpl.SourceMetaJSON)
			ver := pkg.Version
			if ver == "" {
				ver = meta.InstalledVersion
			}
			return tpl.ID, tpl.Name, ver, meta.InstalledZipSHA256
		}
		return "", "", "", ""
	})
}

// CreateChannelIFormTemplateFromURL creates an enabled platform app template from a remote URL.
func CreateChannelIFormTemplateFromURL(ctx context.Context, actorID string, source ChannelAppImportSource) (*model.ChannelIFormTemplateModel, *model.EmbedPackageModel, error) {
	embedReferenceGate.RLock()
	defer embedReferenceGate.RUnlock()
	pkg, resolved, err := DownloadRemoteChannelAppPackage(ctx, actorID, source, "")
	if err != nil {
		return nil, nil, err
	}
	name := strings.TrimSpace(pkg.Name)
	if name == "" {
		name = pkg.AppID
	}
	description := ""
	if resolved.Manifest != nil {
		description = strings.TrimSpace(resolved.Manifest.Summary)
		if description == "" {
			description = strings.TrimSpace(resolved.Manifest.Description)
		}
		if len([]rune(description)) > 500 {
			description = string([]rune(description)[:500])
		}
	}
	meta := buildSourceMetaFromRemote(ChannelAppSourceMeta{}, resolved, pkg, "", "")
	template := &model.ChannelIFormTemplateModel{
		Name: name, Description: description, PackageHash: pkg.Hash, AllowPopout: true, Enabled: true,
		SourceType:     resolved.SourceType,
		ManifestURL:    resolved.ManifestURL,
		SourceMetaJSON: encodeChannelAppSourceMeta(meta),
		CreatedBy:      actorID, UpdatedBy: actorID,
	}
	if err := model.GetDB().Create(template).Error; err != nil {
		return nil, nil, err
	}
	return template, pkg, nil
}

// SetChannelIFormTemplatePackageFromURL updates a platform app template from a remote URL
// (or from its tracked manifestUrl when RemoteURL is empty).
func SetChannelIFormTemplatePackageFromURL(ctx context.Context, actorID, templateID string, source ChannelAppImportSource) (*model.EmbedPackageModel, error) {
	embedReferenceGate.RLock()
	defer embedReferenceGate.RUnlock()
	var template model.ChannelIFormTemplateModel
	if err := model.GetDB().Where("id = ?", templateID).Limit(1).Find(&template).Error; err != nil {
		return nil, err
	}
	if template.ID == "" {
		return nil, ErrChannelIFormTemplateMissing
	}
	if strings.TrimSpace(source.RemoteURL) == "" {
		source.RemoteURL = strings.TrimSpace(template.ManifestURL)
	}
	if source.RemoteURL == "" {
		return nil, channelAppInvalid("模板未绑定远程更新链接，请提供应用链接")
	}
	expectedAppID := ""
	prevHash := ""
	prevVersion := ""
	if template.PackageHash != "" {
		if previous, _ := model.EmbedPackageGetByHash(template.PackageHash); previous != nil {
			expectedAppID = previous.AppID
			prevHash = template.PackageHash
			prevVersion = previous.Version
		}
	}
	if source.BatchUpdate && (template.Archived || expectedAppID == "") {
		return nil, channelAppInvalid("该模板不可批量更新")
	}
	if err := validateBatchRelease(source, template.ManifestURL, expectedAppID, prevVersion, template.SourceMetaJSON); err != nil {
		return nil, err
	}
	pkg, resolved, err := DownloadRemoteChannelAppPackage(ctx, actorID, source, expectedAppID)
	if err != nil {
		return nil, err
	}
	if expectedAppID != "" && pkg.AppID != expectedAppID {
		return nil, channelAppInvalid("模板已绑定应用 %s，不能替换为 %s", expectedAppID, pkg.AppID)
	}
	meta := parseChannelAppSourceMeta(template.SourceMetaJSON)
	nextMeta := buildSourceMetaFromRemote(meta, resolved, pkg, prevHash, prevVersion)
	updates := map[string]any{
		"package_hash":     pkg.Hash,
		"source_type":      resolved.SourceType,
		"source_meta_json": encodeChannelAppSourceMeta(nextMeta),
		"updated_by":       actorID,
		"updated_at":       time.Now(),
	}
	if resolved.ManifestURL != "" {
		updates["manifest_url"] = resolved.ManifestURL
	}
	query := model.GetDB().Model(&model.ChannelIFormTemplateModel{}).Where("id = ?", template.ID)
	if source.BatchUpdate {
		query = query.Where("archived = ? AND package_hash = ? AND manifest_url = ? AND updated_at = ?", false, template.PackageHash, template.ManifestURL, template.UpdatedAt)
	}
	result := query.Updates(updates)
	if result.Error != nil {
		return nil, result.Error
	}
	if source.BatchUpdate && result.RowsAffected != 1 {
		return nil, channelAppInvalid("模板已变更，请重新检查更新")
	}
	refreshChannelAppTemplateFollowers(template.ID)
	return pkg, nil
}

// RollbackPlatformTemplatePackage restores a platform app template to its previous package hash.
func RollbackPlatformTemplatePackage(actorID, templateID string) (*model.EmbedPackageModel, error) {
	embedReferenceGate.RLock()
	defer embedReferenceGate.RUnlock()
	var template model.ChannelIFormTemplateModel
	if err := model.GetDB().Where("id = ?", templateID).Limit(1).Find(&template).Error; err != nil {
		return nil, err
	}
	if template.ID == "" {
		return nil, ErrChannelIFormTemplateMissing
	}
	meta := parseChannelAppSourceMeta(template.SourceMetaJSON)
	if !canRollbackToPackageHash(meta.PreviousPackageHash, template.PackageHash) {
		return nil, channelAppInvalid("没有可回滚的历史版本（旧版本可能已被清理）")
	}
	targetPkg, err := model.EmbedPackageGetByHash(meta.PreviousPackageHash)
	if err != nil || targetPkg == nil {
		return nil, channelAppInvalid("历史版本包已不可用")
	}
	curVersion := meta.InstalledVersion
	if curPkg, err := model.EmbedPackageGetByHash(template.PackageHash); err == nil && curPkg != nil {
		if curPkg.AppID != targetPkg.AppID {
			return nil, channelAppInvalid("历史版本包与当前模板应用 ID 不一致")
		}
		if curPkg.Version != "" {
			curVersion = curPkg.Version
		}
	}
	oldHash := template.PackageHash
	meta.PreviousPackageHash = oldHash
	meta.PreviousVersion = curVersion
	meta.InstalledVersion = targetPkg.Version
	meta.InstalledZipSHA256 = ""
	if err := model.GetDB().Model(&model.ChannelIFormTemplateModel{}).Where("id = ?", template.ID).Updates(map[string]any{
		"package_hash":     targetPkg.Hash,
		"source_meta_json": encodeChannelAppSourceMeta(meta),
		"updated_by":       actorID,
		"updated_at":       time.Now(),
	}).Error; err != nil {
		return nil, err
	}
	refreshChannelAppTemplateFollowers(template.ID)
	return targetPkg, nil
}

// ValidateChannelAppManifestURLForPatch validates and normalizes a manifestUrl
// when an admin edits a platform app template's remote update URL.
func ValidateChannelAppManifestURLForPatch(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	normalized, isZipHint, _, err := normalizeRemoteAppInputURL(trimmed)
	if err != nil {
		return "", err
	}
	if isZipHint {
		return "", channelAppInvalid("更新链接不能是直接 ZIP，请填写发布清单 sealchat-app.json 链接或 GitHub 仓库链接")
	}
	return normalized, nil
}

// ApplyChannelAppAutoCheckPatch updates the autoCheck preference inside sourceMetaJSON.
func ApplyChannelAppAutoCheckPatch(rawMeta string, autoCheck bool) string {
	meta := parseChannelAppSourceMeta(rawMeta)
	v := autoCheck
	meta.AutoCheck = &v
	return encodeChannelAppSourceMeta(meta)
}
