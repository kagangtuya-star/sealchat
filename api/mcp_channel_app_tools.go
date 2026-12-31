package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/google/jsonschema-go/jsonschema"
	"gorm.io/gorm"

	"sealchat/model"
	"sealchat/pm"
	"sealchat/service"
)

// Channel App MCP tools are a façade over the native world app, instance,
// iForm and platform template rules: every write calls the same service or
// shared api helper as the REST handlers, including permission checks and
// iForm snapshot broadcasts. Secrets and one-time tokens are never logged;
// tokens only appear in the response of the operation that issues them.

type mcpChannelAppReadInput struct {
	Operation        string `json:"operation" jsonschema:"catalog | template_get | world_list | world_get | instance_list"`
	WorldID          string `json:"worldId,omitempty"`
	ChannelID        string `json:"channelId,omitempty"`
	WorldAppID       string `json:"worldAppId,omitempty"`
	AppID            string `json:"appId,omitempty"`
	TemplateRef      string `json:"templateRef,omitempty" jsonschema:"builtin:<key> 或 platform:<templateId>"`
	Origin           string `json:"origin,omitempty" jsonschema:"空 | builtin | platform"`
	AppPackageOnly   bool   `json:"appPackageOnly,omitempty"`
	Readiness        string `json:"readiness,omitempty"`
	Enabled          *bool  `json:"enabled,omitempty"`
	IncludeInstances bool   `json:"includeInstances,omitempty"`
	Kind             string `json:"kind,omitempty" jsonschema:"空 | app_instance | template_embed | web_widget"`
	Search           string `json:"search,omitempty"`
	mcpPageInput
}

type mcpChannelAppManageInput struct {
	Operation             string                          `json:"operation"`
	WorldID               string                          `json:"worldId,omitempty"`
	ChannelID             string                          `json:"channelId,omitempty"`
	WorldAppID            string                          `json:"worldAppId,omitempty"`
	InstanceID            string                          `json:"instanceId,omitempty"`
	TemplateID            string                          `json:"templateId,omitempty"`
	ResourceID            string                          `json:"resourceId,omitempty"`
	TemplateRef           *string                         `json:"templateRef,omitempty"`
	PackageUploadID       string                          `json:"packageUploadId,omitempty" jsonschema:"以 profile=channel_app 上传得到的 uploadId（一次性消费）"`
	SourceUploadID        *string                         `json:"sourceUploadId,omitempty" jsonschema:"以 profile=text 上传的源码，替代 embedCode"`
	UpdateExisting        bool                            `json:"updateExisting,omitempty"`
	UpdateExistingByAppID bool                            `json:"updateExistingByAppId,omitempty"`
	Enabled               *bool                           `json:"enabled,omitempty"`
	Archived              *bool                           `json:"archived,omitempty"`
	ApprovedCapabilities  *[]string                       `json:"approvedCapabilities,omitempty"`
	CapabilityMode        string                          `json:"capabilityMode,omitempty" jsonschema:"replace（默认） | merge"`
	ApproveRequested      bool                            `json:"approveRequested,omitempty"`
	Config                map[string]any                  `json:"config,omitempty"`
	Secrets               map[string]*string              `json:"secrets,omitempty" jsonschema:"机密配置；null 或空字符串清除，省略的键保持不变；永不回显"`
	InstallScope          string                          `json:"installScope,omitempty" jsonschema:"空 | world | channel"`
	InstanceStrategy      string                          `json:"instanceStrategy,omitempty" jsonschema:"ensure（默认） | create | none"`
	Scope                 string                          `json:"scope,omitempty" jsonschema:"world | channel"`
	Name                  *string                         `json:"name,omitempty"`
	Description           *string                         `json:"description,omitempty"`
	URL                   *string                         `json:"url,omitempty"`
	EmbedCode             *string                         `json:"embedCode,omitempty"`
	DefaultWidth          *int                            `json:"defaultWidth,omitempty"`
	DefaultHeight         *int                            `json:"defaultHeight,omitempty"`
	DefaultCollapsed      *bool                           `json:"defaultCollapsed,omitempty"`
	DefaultFloating       *bool                           `json:"defaultFloating,omitempty"`
	AllowPopout           *bool                           `json:"allowPopout,omitempty"`
	OrderIndex            *int                            `json:"orderIndex,omitempty"`
	MediaOptions          *model.ChannelIFormMediaOptions `json:"mediaOptions,omitempty"`
	BridgePolicy          *model.ChannelIFormBridgePolicy `json:"bridgePolicy,omitempty"`
	Presentation          *model.ChannelIFormPresentation `json:"presentation,omitempty" jsonschema:"网页呈现（实例、widget 或 URL/HTML 模板）：background=default|transparent、chrome=default|minimal|frameless、bleedPercent=0..100、interaction=interactive|display、panel=固定面板的单独覆盖；整体替换，{} 恢复默认"`
	TemplateOverrides     map[string]any                  `json:"templateOverrides,omitempty"`
	FormIDs               []string                        `json:"formIds,omitempty"`
	Mode                  string                          `json:"mode,omitempty" jsonschema:"reverse | outbound"`
}

// mcpOperationBranch lists the fields one operation accepts; the generated
// oneOf rejects fields that belong to other operations.
type mcpOperationBranch struct {
	operation string
	fields    string
	required  string
}

func mcpOperationSchema(branches []mcpOperationBranch) func(*jsonschema.Schema) {
	return func(s *jsonschema.Schema) {
		operations := []any{}
		for _, b := range branches {
			required := append([]string{"operation"}, strings.Fields(b.required)...)
			branch := &jsonschema.Schema{Type: "object", Properties: map[string]*jsonschema.Schema{}, Required: required, AdditionalProperties: &jsonschema.Schema{Not: &jsonschema.Schema{}}}
			for _, name := range strings.Fields(b.fields + " " + b.required) {
				property, ok := s.Properties[name]
				if !ok {
					panic("unknown MCP schema field " + name)
				}
				// jsonschema.Resolve requires a tree; branches cannot share pointers.
				raw, _ := json.Marshal(property)
				var copy jsonschema.Schema
				_ = json.Unmarshal(raw, &copy)
				branch.Properties[name] = &copy
			}
			branch.Properties["operation"] = &jsonschema.Schema{Const: jsonschema.Ptr(any(b.operation))}
			s.OneOf = append(s.OneOf, branch)
			operations = append(operations, b.operation)
		}
		s.Required = []string{"operation"}
		if property := s.Properties["operation"]; property != nil {
			property.Enum = operations
		}
	}
}

const mcpChannelAppPage = "page limit"

var mcpChannelAppReadBranches = []mcpOperationBranch{
	{"catalog", "origin appPackageOnly appId search " + mcpChannelAppPage, ""},
	{"template_get", "", "templateRef"},
	{"world_list", "appId readiness enabled search " + mcpChannelAppPage, "worldId"},
	{"world_get", "worldAppId appId includeInstances", "worldId"},
	{"instance_list", "worldAppId channelId kind search " + mcpChannelAppPage, "worldId"},
}

const (
	mcpChannelAppDisplayFields  = "name defaultWidth defaultHeight defaultFloating presentation"
	mcpChannelAppTemplateFields = mcpChannelAppDisplayFields + " description url embedCode sourceUploadId defaultCollapsed allowPopout mediaOptions bridgePolicy enabled"
)

var mcpChannelAppManageBranches = []mcpOperationBranch{
	{"world_import", "templateRef packageUploadId", "worldId"},
	{"world_update_source", "templateRef packageUploadId", "worldId worldAppId"},
	{"world_configure", "enabled approvedCapabilities capabilityMode config secrets", "worldId worldAppId"},
	{"world_install", "worldAppId templateRef packageUploadId updateExisting enabled approvedCapabilities capabilityMode approveRequested config secrets installScope channelId instanceStrategy instanceId " + mcpChannelAppDisplayFields, "worldId"},
	{"world_uninstall", "", "worldId worldAppId"},
	{"world_token_reset", "", "worldId worldAppId"},
	{"instance_create", "channelId " + mcpChannelAppDisplayFields, "worldId worldAppId scope"},
	{"instance_update", mcpChannelAppDisplayFields + " defaultCollapsed allowPopout orderIndex mediaOptions", "worldId instanceId"},
	{"instance_delete", "", "worldId worldAppId instanceId"},
	{"widget_save", mcpChannelAppDisplayFields + " resourceId url embedCode sourceUploadId defaultCollapsed allowPopout orderIndex mediaOptions bridgePolicy templateRef templateOverrides", "worldId channelId"},
	{"widget_delete", "", "worldId channelId resourceId"},
	{"widget_world_share", "", "worldId channelId formIds enabled"},
	{"platform_template_create", "packageUploadId updateExistingByAppId " + mcpChannelAppTemplateFields, ""},
	{"platform_template_update", "packageUploadId " + mcpChannelAppTemplateFields, "templateId"},
	{"platform_template_archive", "", "templateId archived"},
	{"platform_template_delete", "", "templateId"},
	{"platform_template_backend_set", "", "templateId mode"},
}

type mcpChannelAppCapability struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	Mutating    bool   `json:"mutating,omitempty"`
	Sensitive   bool   `json:"sensitive,omitempty"`
}

var mcpChannelAppBackendCapabilityInfo = map[string]mcpChannelAppCapability{
	"storage.read":     {Description: "后台读取本应用实例的 JSON Storage"},
	"storage.write":    {Description: "后台写入本应用实例的 JSON Storage", Mutating: true},
	"events.subscribe": {Description: "后台订阅频道瞬时事件"},
	"events.publish":   {Description: "后台发布频道瞬时事件", Mutating: true},
	"messages.send":    {Description: "后台经正常消息链路发送频道消息", Mutating: true},
	"secrets.read":     {Description: "后台读取世界管理员配置的机密配置项（前端永不可见）", Sensitive: true},
	"net.fetch":        {Description: "后台向 manifest network.origins 声明的外部地址发起 HTTP 请求", Sensitive: true},
	"net.websocket":    {Description: "后台连接 manifest network.origins 声明的外部 WebSocket", Sensitive: true},
	"external.rest":    {Description: "注册外部 REST 网关入口；外部调用需 world_token_reset 签发的 scapp_ Token", Mutating: true, Sensitive: true},
	"external.ws":      {Description: "注册外部 WebSocket 网关入口；外部连接需 world_token_reset 签发的 scapp_ Token", Mutating: true, Sensitive: true},
	"platform.reverse": {Description: "调用平台共享后端（平台模板 backend reverse 连接，需 platform_template_backend_set 签发 scrb_ Token）", Sensitive: true},
}

func mcpChannelAppCapabilityCatalog() map[string][]mcpChannelAppCapability {
	embed := map[string]mcpEmbedCapability{}
	for _, item := range mcpEmbedCapabilities {
		embed[item.ID] = item
	}
	frontend := []mcpChannelAppCapability{}
	for _, id := range service.ChannelAppFrontendCapabilities {
		item := mcpChannelAppCapability{ID: id, Description: embed[id].Description, Mutating: embed[id].Mutating}
		if id == "backend.call" {
			item.Description = "调用本应用后台 Worker 注册的 RPC 方法"
		}
		frontend = append(frontend, item)
	}
	backend := []mcpChannelAppCapability{}
	for _, id := range service.ChannelAppBackendCapabilities {
		item := mcpChannelAppBackendCapabilityInfo[id]
		item.ID = id
		backend = append(backend, item)
	}
	return map[string][]mcpChannelAppCapability{"frontend": frontend, "backend": backend}
}

// mcpChannelAppRuntimeLimits matches the `sealchat app pack --limits` JSON so
// a CLI can validate locally against the deployment budgets.
func mcpChannelAppRuntimeLimits() map[string]any {
	l := service.ChannelAppRuntimeLimits()
	return map[string]any{
		"maxSourceBytes": l.MaxSourceBytes, "sliceBudgetMs": l.SliceBudget.Milliseconds(), "initBudgetMs": l.InitBudget.Milliseconds(),
		"sliceBurstMs":  l.SliceBurst.Milliseconds(),
		"callTimeoutMs": l.CallTimeout.Milliseconds(), "queueSize": l.QueueSize, "maxPending": l.MaxPending, "maxHostIO": l.MaxHostIO,
		"maxTimers": l.MaxTimers, "maxSockets": l.MaxSockets, "socketQueue": l.SocketQueue, "maxPayloadBytes": l.MaxPayloadBytes,
		"maxCallStackSize": l.MaxCallStackSize, "maxLogBytes": l.MaxLogBytes,
	}
}

func mcpChannelAppPackageLimits() map[string]any {
	return map[string]any{
		"zipMaxBytes": service.EmbedPackageZipMaxBytes, "expandedMaxBytes": service.EmbedPackageExpandedMaxBytes,
		"publicFileMaxBytes": service.EmbedPackagePublicFileMax, "manifestMaxBytes": service.EmbedPackageManifestMaxBytes,
		"maxEntries": service.EmbedPackageMaxEntries, "embedCodeMaxKB": channelEmbedMaxCodeSizeKB(),
		"supportedBuiltins": map[string]string{"three": service.ChannelAppThreeVersion},
	}
}

// mcpChannelAppError maps service and shared helper errors to MCP errors.
func mcpChannelAppError(err error) error {
	if err == nil {
		return nil
	}
	var explicit *mcpError
	var scopeErr *mcpScopeRequiredError
	var conflict *service.ChannelAppConflictError
	var invalid *service.ChannelAppInvalidError
	var pkgErr *service.EmbedPackageError
	var mutationErr *iformMutationError
	switch {
	case errors.As(err, &explicit), errors.As(err, &scopeErr):
		return err
	case errors.As(err, &conflict):
		return mcpFailureWithDetails("conflict", conflict.Error(), map[string]any{"worldAppId": conflict.WorldAppID})
	case errors.As(err, &invalid):
		return mcpFailure("invalid_argument", invalid.Message)
	case errors.As(err, &pkgErr):
		return mcpFailure("invalid_argument", pkgErr.Message)
	case errors.Is(err, service.ErrChannelAppInvalid):
		return mcpFailure("invalid_argument", err.Error())
	case errors.Is(err, service.ErrChannelAppConflict), errors.Is(err, service.ErrChannelAppTokenChanged), errors.Is(err, service.ErrChannelAppDisabled):
		return mcpFailure("conflict", err.Error())
	case errors.Is(err, service.ErrChannelAppPermission):
		return mcpFailure("forbidden", err.Error())
	case errors.Is(err, service.ErrChannelAppNotFound), errors.Is(err, service.ErrChannelIFormTemplateMissing):
		return mcpFailure("not_found", err.Error())
	case errors.As(err, &mutationErr):
		if mutationErr.Status == fiber.StatusConflict {
			return mcpFailure("conflict", mutationErr.Message)
		}
		return mcpEmbedMutationError(err)
	case errors.Is(err, gorm.ErrRecordNotFound):
		return mcpFailure("not_found", "资源不存在")
	case errors.Is(err, service.ErrWorldClueConflict):
		return mcpFailure("conflict", "上传已被使用、正在处理或资源状态已改变")
	case errors.Is(err, service.ErrWorldClueInvalid):
		return mcpFailure("invalid_argument", "uploadId 无效或文件不符合要求")
	case errors.Is(err, service.ErrMCPScopeDenied), errors.Is(err, service.ErrWorldPermission):
		return mcpFailure("forbidden", "权限不足")
	}
	return err
}

// mcpChannelAppStageError keeps the mapped code and attaches recovery details
// (never secrets) so a CLI can resume a partially completed deployment.
func mcpChannelAppStageError(err error, details map[string]any) error {
	mapped := mcpChannelAppError(err)
	var scopeErr *mcpScopeRequiredError
	if errors.As(mapped, &scopeErr) {
		return mapped
	}
	merged := map[string]any{}
	code, message := "operation_failed", "操作失败，请检查参数、业务权限和当前资源状态"
	var explicit *mcpError
	if errors.As(mapped, &explicit) {
		code, message = explicit.Code, explicit.Message
		for key, value := range explicit.Details {
			merged[key] = value
		}
	}
	for key, value := range details {
		if text, ok := value.(string); ok && text == "" {
			continue
		}
		merged[key] = value
	}
	return mcpFailureWithDetails(code, message, merged)
}

func mcpChannelAppCheckIDs(values ...string) error {
	for _, value := range values {
		if len(value) > 100 {
			return mcpFailure("invalid_argument", "资源标识过长")
		}
	}
	return nil
}

func mcpCanManageWorldApps(userID, worldID string) bool {
	return service.IsWorldAdmin(worldID, userID) || pm.CanWithSystemRole(userID, pm.PermModAdmin)
}

func mcpChannelAppRequireWorldManager(a *service.MCPActor, worldID string) error {
	if strings.TrimSpace(worldID) == "" {
		return mcpFailure("invalid_argument", "worldId 必填")
	}
	if !mcpCanManageWorldApps(a.User.ID, worldID) {
		return mcpFailure("forbidden", "只有世界管理员可以管理世界应用")
	}
	return nil
}

// mcpChannelAppRequirePlatformAdmin checks the extra scopes first so OAuth
// clients receive insufficient_scope, then live platform admin rights.
func mcpChannelAppRequirePlatformAdmin(a *service.MCPActor, scopes ...string) error {
	missing := []string{}
	for _, scope := range scopes {
		if !a.Allows(scope) {
			missing = append(missing, scope)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return &mcpScopeRequiredError{scopes: missing}
	}
	if !pm.CanWithSystemRole(a.User.ID, pm.PermModAdmin) {
		return mcpFailure("forbidden", "没有平台管理权限")
	}
	return nil
}

func mcpChannelAppGatewayPath(worldAppID, instanceID string) string {
	return joinWebPath(mcpConfigSnapshot().WebUrl, "api/v1/channel-apps", url.PathEscape(worldAppID), "instances", instanceID, "external")
}

func mcpChannelAppPublicURL(ctx context.Context, sitePath string) string {
	if urls := mcpBuildPublicURLs(ctx, sitePath); len(urls) > 0 {
		return urls[0]
	}
	return ""
}

func mcpChannelAppHasExternal(app *service.WorldChannelAppDTO) bool {
	return app != nil && (stringInSlice(app.RequestedBackendCapabilities, "external.rest") || stringInSlice(app.RequestedBackendCapabilities, "external.ws"))
}

func stringInSlice(values []string, value string) bool {
	for _, item := range values {
		if item == value {
			return true
		}
	}
	return false
}

// ---- channel_app_read ----

type mcpChannelAppInstanceDTO struct {
	*service.ChannelAppInstanceDTO
	ExternalGatewayURL string `json:"externalGatewayUrl,omitempty"`
}

type mcpChannelAppChannelItem struct {
	mcpEmbedSummaryDTO
	Kind string `json:"kind"`
}

func mcpChannelAppKind(item *service.ChannelIFormView) string {
	switch {
	case item.App != nil:
		return "app_instance"
	case strings.TrimSpace(item.TemplateRef) != "":
		return "template_embed"
	default:
		return "web_widget"
	}
}

func mcpChannelAppRead(ctx context.Context, a *service.MCPActor, in mcpChannelAppReadInput) (any, error) {
	if err := mcpChannelAppCheckIDs(in.WorldAppID, in.AppID); err != nil {
		return nil, err
	}
	var result any
	var err error
	switch in.Operation {
	case "catalog":
		result, err = mcpChannelAppCatalog(a, in)
	case "template_get":
		result, err = mcpChannelAppTemplateGet(a, in.TemplateRef)
	case "world_list":
		result, err = mcpChannelAppWorldList(a, in)
	case "world_get":
		result, err = mcpChannelAppWorldGet(ctx, a, in)
	case "instance_list":
		result, err = mcpChannelAppInstanceList(ctx, a, in)
	default:
		return nil, mcpFailure("invalid_argument", "未知 operation")
	}
	return result, mcpChannelAppError(err)
}

func mcpChannelAppCatalog(a *service.MCPActor, in mcpChannelAppReadInput) (any, error) {
	origin := strings.TrimSpace(in.Origin)
	if origin != "" && origin != "builtin" && origin != "platform" {
		return nil, mcpFailure("invalid_argument", "origin 仅允许 builtin/platform")
	}
	isAdmin := pm.CanWithSystemRole(a.User.ID, pm.PermModAdmin)
	templates, err := listChannelIFormTemplateCatalog(strings.ToLower(strings.TrimSpace(in.Search)), origin, isAdmin)
	if err != nil {
		return nil, err
	}
	appID := strings.TrimSpace(in.AppID)
	filtered := []channelIFormTemplateCatalogItem{}
	for _, item := range templates {
		if (in.AppPackageOnly && !item.AppPackage) || (appID != "" && item.AppID != appID) {
			continue
		}
		filtered = append(filtered, item)
	}
	page, err := mcpSlicePage(filtered, in.mcpPageInput)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"templates": page, "capabilities": mcpChannelAppCapabilityCatalog(),
		"runtimeLimits": mcpChannelAppRuntimeLimits(), "packageLimits": mcpChannelAppPackageLimits(),
		"permissions": map[string]any{"isPlatformAdmin": isAdmin}, "contentTrust": "untrusted_user_generated",
	}, nil
}

func mcpChannelAppManifestSummary(pkg *model.EmbedPackageModel) map[string]any {
	summary := map[string]any{"hash": pkg.Hash, "publicHash": pkg.PublicHash, "appId": pkg.AppID, "version": pkg.Version}
	manifest, err := service.EmbedPackageManifest(pkg)
	if err != nil {
		return summary
	}
	info := map[string]any{"name": manifest.Name, "hasBackend": manifest.Backend != nil, "builtins": manifest.Builtins}
	if manifest.Frontend != nil {
		info["frontendCapabilities"] = manifest.Frontend.Capabilities
	}
	if manifest.Backend != nil {
		info["backendCapabilities"] = manifest.Backend.Capabilities
	}
	if manifest.Network != nil {
		info["networkOrigins"] = manifest.Network.Origins
	}
	keys := []string{}
	for key := range manifest.ConfigSchema {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	info["configKeys"] = keys
	summary["manifestSummary"] = info
	return summary
}

func mcpChannelAppTemplateGet(a *service.MCPActor, ref string) (any, error) {
	origin, key, err := service.ParseChannelIFormTemplateRef(ref)
	if err != nil {
		return nil, mcpFailure("invalid_argument", "templateRef 必须为 builtin:<key> 或 platform:<id>")
	}
	if origin == "builtin" {
		if _, ok := service.BuiltinChannelIFormTool(key); !ok {
			return nil, mcpFailure("not_found", "内置工具不存在")
		}
		manifest, err := service.LoadBuiltinChannelIFormManifest(key)
		if err != nil {
			return nil, err
		}
		return mcpDetail(map[string]any{
			"ref": "builtin:" + key, "origin": "builtin", "name": manifest.Name, "description": manifest.Description,
			"entry": manifest.Entry, "defaultWidth": manifest.DefaultWidth, "defaultHeight": manifest.DefaultHeight,
			"defaultCollapsed": manifest.DefaultCollapsed, "defaultFloating": manifest.DefaultFloating, "allowPopout": manifest.AllowPopout,
			"mediaOptions": manifest.MediaOptions, "bridgePolicy": manifest.BridgePolicy, "presentation": manifest.Presentation.Normalized(), "installable": true, "readOnly": true,
		}), nil
	}
	if !pm.CanWithSystemRole(a.User.ID, pm.PermModAdmin) {
		template, err := loadPlatformIFormTemplate(key)
		if err != nil {
			return nil, err
		}
		if !template.Enabled || template.Archived {
			return nil, mcpFailure("not_found", "模板不存在")
		}
		item := map[string]any{
			"ref": "platform:" + template.ID, "origin": "platform", "id": template.ID, "name": template.Name, "description": template.Description,
			"defaultWidth": template.DefaultWidth, "defaultHeight": template.DefaultHeight, "defaultCollapsed": template.DefaultCollapsed,
			"defaultFloating": template.DefaultFloating, "allowPopout": template.AllowPopout, "mediaOptions": template.MediaOptions,
			"bridgePolicy": template.BridgePolicy, "presentation": template.Presentation, "appPackage": template.PackageHash != "", "installable": template.PackageHash == "",
		}
		if template.PackageHash != "" {
			if pkg, _ := model.EmbedPackageGetByHash(template.PackageHash); pkg != nil {
				item["appId"], item["version"] = pkg.AppID, pkg.Version
			}
		}
		return mcpDetail(item), nil
	}
	template, references, appReferences, err := getPlatformIFormTemplateDetail(key)
	if err != nil {
		return nil, err
	}
	result := map[string]any{
		"item": template, "templateRef": "platform:" + template.ID, "channelReferences": references, "worldAppReferences": appReferences,
		"contentTrust": "untrusted_user_generated",
	}
	if template.PackageHash != "" {
		if pkg, _ := model.EmbedPackageGetByHash(template.PackageHash); pkg != nil {
			result["package"] = mcpChannelAppManifestSummary(pkg)
		}
		if state, err := service.GetTemplateBackendState(template.ID); err == nil {
			result["backendState"] = map[string]any{"mode": state.Mode, "connected": state.Connected}
		}
	}
	return result, nil
}

func mcpChannelAppWorldList(a *service.MCPActor, in mcpChannelAppReadInput) (any, error) {
	items, err := service.ListWorldChannelApps(a.User.ID, in.WorldID)
	if err != nil {
		return nil, err
	}
	search := strings.ToLower(strings.TrimSpace(in.Search))
	filtered := []*service.WorldChannelAppDTO{}
	for _, item := range items {
		if (in.AppID != "" && item.AppID != in.AppID) || (in.Readiness != "" && item.Readiness != in.Readiness) ||
			(in.Enabled != nil && item.Enabled != *in.Enabled) || !catalogSearchMatch(search, item.Name, item.AppID) {
			continue
		}
		filtered = append(filtered, item)
	}
	return mcpSlicePage(filtered, in.mcpPageInput)
}

func mcpChannelAppWorldGet(ctx context.Context, a *service.MCPActor, in mcpChannelAppReadInput) (any, error) {
	if (in.WorldAppID == "") == (in.AppID == "") {
		return nil, mcpFailure("invalid_argument", "worldAppId 与 appId 必须且只能提供一个")
	}
	worldAppID := in.WorldAppID
	if in.AppID != "" {
		// Membership first, so unknown members cannot probe installed app IDs.
		if !mcpCanManageWorldApps(a.User.ID, in.WorldID) && !service.IsWorldMember(in.WorldID, a.User.ID) {
			return nil, service.ErrChannelAppPermission
		}
		app, err := model.WorldChannelAppGetByAppID(in.WorldID, in.AppID)
		if err != nil {
			return nil, err
		}
		if app == nil {
			return nil, service.ErrChannelAppNotFound
		}
		worldAppID = app.ID
	}
	item, err := service.GetWorldChannelApp(a.User.ID, in.WorldID, worldAppID)
	if err != nil {
		return nil, err
	}
	result := map[string]any{"item": item, "contentTrust": "untrusted_user_generated"}
	if in.IncludeInstances {
		instances, err := service.ListChannelAppInstances(a.User.ID, in.WorldID, worldAppID)
		if err != nil {
			return nil, err
		}
		result["instances"] = mcpChannelAppInstanceDTOs(ctx, item, instances)
	}
	return result, nil
}

func mcpChannelAppInstanceDTOs(ctx context.Context, app *service.WorldChannelAppDTO, instances []*service.ChannelAppInstanceDTO) []mcpChannelAppInstanceDTO {
	external := mcpChannelAppHasExternal(app)
	result := make([]mcpChannelAppInstanceDTO, 0, len(instances))
	for _, instance := range instances {
		item := mcpChannelAppInstanceDTO{ChannelAppInstanceDTO: instance}
		if external {
			item.ExternalGatewayURL = mcpChannelAppPublicURL(ctx, mcpChannelAppGatewayPath(instance.WorldAppID, url.PathEscape(instance.ID)))
		}
		result = append(result, item)
	}
	return result
}

func mcpChannelAppInstanceList(ctx context.Context, a *service.MCPActor, in mcpChannelAppReadInput) (any, error) {
	if in.WorldAppID == "" && in.ChannelID == "" {
		return nil, mcpFailure("invalid_argument", "worldAppId 与 channelId 至少提供一个")
	}
	search := strings.ToLower(strings.TrimSpace(in.Search))
	if in.ChannelID == "" {
		if in.Kind != "" && in.Kind != "app_instance" {
			return nil, mcpFailure("invalid_argument", "仅按 worldAppId 列出时 kind 只能为 app_instance")
		}
		app, err := service.GetWorldChannelApp(a.User.ID, in.WorldID, in.WorldAppID)
		if err != nil {
			return nil, err
		}
		instances, err := service.ListChannelAppInstances(a.User.ID, in.WorldID, in.WorldAppID)
		if err != nil {
			return nil, err
		}
		items := []mcpChannelAppInstanceDTO{}
		for _, item := range mcpChannelAppInstanceDTOs(ctx, app, instances) {
			if catalogSearchMatch(search, item.Name) {
				items = append(items, item)
			}
		}
		return mcpSlicePage(items, in.mcpPageInput)
	}
	switch in.Kind {
	case "", "app_instance", "template_embed", "web_widget":
	default:
		return nil, mcpFailure("invalid_argument", "kind 仅允许 app_instance/template_embed/web_widget")
	}
	ch, err := mcpEmbedChannel(a, in.WorldID, in.ChannelID)
	if err != nil {
		return nil, err
	}
	forms, err := service.ListEffectiveChannelIForms(ch.ID)
	if err != nil {
		return nil, err
	}
	items := []mcpChannelAppChannelItem{}
	for _, item := range forms {
		if item == nil || item.ChannelIFormModel == nil {
			continue
		}
		kind := mcpChannelAppKind(item)
		if (in.Kind != "" && kind != in.Kind) || (in.WorldAppID != "" && item.WorldAppID != in.WorldAppID) || !catalogSearchMatch(search, item.Name, item.TemplateName) {
			continue
		}
		items = append(items, mcpChannelAppChannelItem{mcpEmbedSummary(ctx, ch.WorldID, ch.ID, item), kind})
	}
	return mcpSlicePage(items, in.mcpPageInput)
}

// ---- channel_app_manage ----

func mcpChannelAppManage(ctx context.Context, a *service.MCPActor, in mcpChannelAppManageInput) (any, error) {
	if err := mcpChannelAppCheckIDs(in.WorldAppID, in.InstanceID, in.TemplateID, in.PackageUploadID); err != nil {
		return nil, err
	}
	var result any
	var err error
	switch in.Operation {
	case "world_import":
		result, err = mcpChannelAppWorldImport(ctx, a, in)
	case "world_update_source":
		result, err = mcpChannelAppWorldUpdateSource(ctx, a, in)
	case "world_configure":
		result, err = mcpChannelAppWorldConfigure(a, in)
	case "world_install":
		result, err = mcpChannelAppWorldInstall(ctx, a, in)
	case "world_uninstall":
		result, err = mcpChannelAppWorldUninstall(a, in)
	case "world_token_reset":
		result, err = mcpChannelAppWorldTokenReset(ctx, a, in)
	case "instance_create":
		result, err = mcpChannelAppInstanceCreate(a, in)
	case "instance_update":
		result, err = mcpChannelAppInstanceUpdate(a, in)
	case "instance_delete":
		result, err = mcpChannelAppInstanceDelete(a, in)
	case "widget_save":
		result, err = mcpEmbedSaveProjected(ctx, a, mcpEmbedSaveInput{
			mcpChannelInput: mcpChannelInput{WorldID: in.WorldID, ChannelID: in.ChannelID}, ResourceID: in.ResourceID,
			Name: in.Name, URL: in.URL, EmbedCode: in.EmbedCode, SourceUploadID: in.SourceUploadID,
			DefaultWidth: in.DefaultWidth, DefaultHeight: in.DefaultHeight, DefaultCollapsed: in.DefaultCollapsed,
			DefaultFloating: in.DefaultFloating, AllowPopout: in.AllowPopout, OrderIndex: in.OrderIndex,
			MediaOptions: in.MediaOptions, BridgePolicy: in.BridgePolicy, Presentation: in.Presentation, TemplateRef: in.TemplateRef, TemplateOverrides: in.TemplateOverrides,
		}, "channel_app:read")
	case "widget_delete":
		result, err = mcpChannelAppWidgetDelete(a, in)
	case "widget_world_share":
		result, err = mcpChannelAppWidgetWorldShare(a, in)
	case "platform_template_create":
		result, err = mcpChannelAppTemplateCreate(ctx, a, in)
	case "platform_template_update":
		result, err = mcpChannelAppTemplateUpdate(ctx, a, in)
	case "platform_template_archive":
		result, err = mcpChannelAppTemplateArchive(a, in)
	case "platform_template_delete":
		result, err = mcpChannelAppTemplateDelete(a, in)
	case "platform_template_backend_set":
		result, err = mcpChannelAppTemplateBackendSet(ctx, a, in)
	default:
		return nil, mcpFailure("invalid_argument", "未知 operation")
	}
	return result, mcpChannelAppError(err)
}

// mcpChannelAppWithSource runs fn with exactly one code source. A staged ZIP
// is consumed once fn succeeds; when fn fails the claim is released so the
// same uploadId may be retried (for example with updateExisting) or discarded.
func mcpChannelAppWithSource(ctx context.Context, a *service.MCPActor, templateRef *string, uploadID string, fn func(service.ChannelAppImportSource) error) error {
	ref := ""
	if templateRef != nil {
		ref = strings.TrimSpace(*templateRef)
	}
	if (ref == "") == (strings.TrimSpace(uploadID) == "") {
		return mcpFailure("invalid_argument", "templateRef 与 packageUploadId 必须且只能提供一个")
	}
	if ref != "" {
		return fn(service.ChannelAppImportSource{TemplateRef: ref})
	}
	return service.ConsumeMCPChannelAppPackageUpload(ctx, a.User.ID, uploadID, func(zipPath string) error {
		return fn(service.ChannelAppImportSource{ZipPath: zipPath})
	})
}

func mcpChannelAppWorldResult(a *service.MCPActor, item *service.WorldChannelAppDTO, extra map[string]any) any {
	result := map[string]any{"worldId": item.WorldID, "worldAppId": item.ID, "appId": item.AppID, "readiness": item.Readiness}
	if a.Allows("channel_app:read") {
		result["item"] = item
	}
	for key, value := range extra {
		result[key] = value
	}
	return result
}

func mcpChannelAppWorldImport(ctx context.Context, a *service.MCPActor, in mcpChannelAppManageInput) (any, error) {
	if err := mcpChannelAppRequireWorldManager(a, in.WorldID); err != nil {
		return nil, err
	}
	var item *service.WorldChannelAppDTO
	err := mcpChannelAppWithSource(ctx, a, in.TemplateRef, in.PackageUploadID, func(source service.ChannelAppImportSource) error {
		var err error
		item, err = service.ImportWorldChannelApp(ctx, a.User.ID, in.WorldID, source)
		return err
	})
	if err != nil {
		return nil, err
	}
	return mcpChannelAppWorldResult(a, item, nil), nil
}

func mcpChannelAppWorldUpdateSource(ctx context.Context, a *service.MCPActor, in mcpChannelAppManageInput) (any, error) {
	if err := mcpChannelAppRequireWorldManager(a, in.WorldID); err != nil {
		return nil, err
	}
	var item *service.WorldChannelAppDTO
	err := mcpChannelAppWithSource(ctx, a, in.TemplateRef, in.PackageUploadID, func(source service.ChannelAppImportSource) error {
		var err error
		item, err = service.UpdateWorldChannelAppSource(ctx, a.User.ID, in.WorldID, in.WorldAppID, source)
		return err
	})
	if err != nil {
		return nil, err
	}
	broadcastWorldChannelAppChangeByUser(a.User, in.WorldID, in.WorldAppID)
	return mcpChannelAppWorldResult(a, item, nil), nil
}

// mcpChannelAppApproved resolves approvedCapabilities for replace/merge. The
// service still rejects capabilities the manifest does not declare.
func mcpChannelAppApproved(current []string, submitted *[]string, mode string) (*[]string, error) {
	switch mode {
	case "", "replace":
		return submitted, nil
	case "merge":
	default:
		return nil, mcpFailure("invalid_argument", "capabilityMode 仅允许 replace/merge")
	}
	if submitted == nil {
		return nil, nil
	}
	merged := append([]string{}, current...)
	for _, capability := range *submitted {
		if !stringInSlice(merged, capability) {
			merged = append(merged, capability)
		}
	}
	return &merged, nil
}

func mcpChannelAppWorldConfigure(a *service.MCPActor, in mcpChannelAppManageInput) (any, error) {
	if err := mcpChannelAppRequireWorldManager(a, in.WorldID); err != nil {
		return nil, err
	}
	current, err := service.GetWorldChannelApp(a.User.ID, in.WorldID, in.WorldAppID)
	if err != nil {
		return nil, err
	}
	approved, err := mcpChannelAppApproved(current.ApprovedCapabilities, in.ApprovedCapabilities, in.CapabilityMode)
	if err != nil {
		return nil, err
	}
	item, err := service.PatchWorldChannelApp(a.User.ID, in.WorldID, in.WorldAppID, service.WorldChannelAppPatch{
		Enabled: in.Enabled, ApprovedCapabilities: approved, Config: in.Config, Secrets: in.Secrets,
	})
	if err != nil {
		return nil, err
	}
	broadcastWorldChannelAppChangeByUser(a.User, in.WorldID, in.WorldAppID)
	return mcpChannelAppWorldResult(a, item, nil), nil
}

func mcpChannelAppDisplayPresent(in mcpChannelAppManageInput) bool {
	return in.Name != nil || in.DefaultWidth != nil || in.DefaultHeight != nil || in.DefaultCollapsed != nil ||
		in.DefaultFloating != nil || in.AllowPopout != nil || in.OrderIndex != nil || in.MediaOptions != nil || in.Presentation != nil
}

// mcpChannelAppDisplayUpdate rebuilds the REST body of an instance display
// update so the native field-presence rules apply.
func mcpChannelAppDisplayUpdate(a *service.MCPActor, instanceID string, in mcpChannelAppManageInput, broadcast bool) (*model.ChannelIFormModel, bool, error) {
	body := map[string]any{}
	set := func(key string, present bool, value any) {
		if present {
			body[key] = value
		}
	}
	set("name", in.Name != nil, in.Name)
	set("defaultWidth", in.DefaultWidth != nil, in.DefaultWidth)
	set("defaultHeight", in.DefaultHeight != nil, in.DefaultHeight)
	set("defaultCollapsed", in.DefaultCollapsed != nil, in.DefaultCollapsed)
	set("defaultFloating", in.DefaultFloating != nil, in.DefaultFloating)
	set("allowPopout", in.AllowPopout != nil, in.AllowPopout)
	set("orderIndex", in.OrderIndex != nil, in.OrderIndex)
	set("mediaOptions", in.MediaOptions != nil, in.MediaOptions)
	set("presentation", in.Presentation != nil, in.Presentation)
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, false, err
	}
	var payload channelIFormUpdateRequest
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, false, mcpFailure("invalid_argument", "请求体解析失败")
	}
	return updateChannelAppInstanceDisplay(a.User, instanceID, &payload, raw, broadcast)
}

func mcpChannelAppInstanceRequest(in mcpChannelAppManageInput, scope string) service.ChannelAppInstanceRequest {
	request := service.ChannelAppInstanceRequest{Scope: scope, ChannelID: strings.TrimSpace(in.ChannelID), DefaultFloating: in.DefaultFloating, Presentation: in.Presentation}
	if in.Name != nil {
		request.Name = *in.Name
	}
	if in.DefaultWidth != nil {
		request.DefaultWidth = *in.DefaultWidth
	}
	if in.DefaultHeight != nil {
		request.DefaultHeight = *in.DefaultHeight
	}
	return request
}

// mcpChannelAppInstallChannel validates the target channel before any upload
// is consumed.
func mcpChannelAppInstallChannel(worldID, channelID string) error {
	if channelID == "" {
		return mcpFailure("invalid_argument", "installScope=channel 时 channelId 必填")
	}
	if strings.Contains(channelID, ":") || len(channelID) > 100 {
		return mcpFailure("invalid_argument", "私聊频道不支持频道应用")
	}
	ch, err := model.ChannelGet(channelID)
	if err != nil || ch == nil || ch.ID == "" || ch.Status != model.ChannelStatusActive {
		return mcpFailure("not_found", "频道不存在")
	}
	if ch.WorldID != worldID {
		return mcpFailure("invalid_argument", "频道与世界不匹配")
	}
	return nil
}

// mcpChannelAppWorldInstall is the one-shot deployment: source, then policy,
// then instance. A finished stage is never rolled back; a later failure
// returns details {worldAppId, stage, sourceAction} so the caller can resume
// with worldAppId instead of uploading again.
func mcpChannelAppWorldInstall(ctx context.Context, a *service.MCPActor, in mcpChannelAppManageInput) (any, error) {
	if err := mcpChannelAppRequireWorldManager(a, in.WorldID); err != nil {
		return nil, err
	}
	sources := 0
	for _, present := range []bool{in.WorldAppID != "", in.TemplateRef != nil, in.PackageUploadID != ""} {
		if present {
			sources++
		}
	}
	if sources != 1 {
		return nil, mcpFailure("invalid_argument", "worldAppId、templateRef、packageUploadId 必须且只能提供一个")
	}
	if in.ApproveRequested && in.ApprovedCapabilities != nil {
		return nil, mcpFailure("invalid_argument", "approveRequested 与 approvedCapabilities 互斥")
	}
	if in.CapabilityMode != "" && in.CapabilityMode != "replace" && in.CapabilityMode != "merge" {
		return nil, mcpFailure("invalid_argument", "capabilityMode 仅允许 replace/merge")
	}
	strategy := in.InstanceStrategy
	switch in.InstallScope {
	case "":
		strategy = "none"
	case model.ChannelAppScopeWorld:
	case model.ChannelAppScopeChannel:
		if err := mcpChannelAppInstallChannel(in.WorldID, strings.TrimSpace(in.ChannelID)); err != nil {
			return nil, err
		}
	default:
		return nil, mcpFailure("invalid_argument", "installScope 仅允许 world/channel")
	}
	switch strategy {
	case "":
		strategy = "ensure"
	case "ensure", "create", "none":
	default:
		return nil, mcpFailure("invalid_argument", "instanceStrategy 仅允许 ensure/create/none")
	}

	// Reject invalid instance settings before consuming an upload or changing the world app.
	if in.Presentation != nil {
		if strategy == "none" {
			return nil, mcpFailure("invalid_argument", "presentation 需要安装或更新实例")
		}
		if err := in.Presentation.Validate(); err != nil {
			return nil, mcpFailure("invalid_argument", err.Error())
		}
	}
	// Stage source.
	var app *service.WorldChannelAppDTO
	sourceAction := "existing"
	if in.WorldAppID != "" {
		var err error
		if app, err = service.GetWorldChannelApp(a.User.ID, in.WorldID, in.WorldAppID); err != nil {
			return nil, mcpChannelAppStageError(err, map[string]any{"stage": "source"})
		}
	} else {
		err := mcpChannelAppWithSource(ctx, a, in.TemplateRef, in.PackageUploadID, func(source service.ChannelAppImportSource) error {
			imported, err := service.ImportWorldChannelApp(ctx, a.User.ID, in.WorldID, source)
			if err == nil {
				app, sourceAction = imported, "imported"
				return nil
			}
			var conflict *service.ChannelAppConflictError
			if !errors.As(err, &conflict) || !in.UpdateExisting {
				return err
			}
			updated, err := service.UpdateWorldChannelAppSource(ctx, a.User.ID, in.WorldID, conflict.WorldAppID, source)
			if err != nil {
				return mcpChannelAppStageError(err, map[string]any{"worldAppId": conflict.WorldAppID})
			}
			app, sourceAction = updated, "updated"
			return nil
		})
		if err != nil {
			return nil, mcpChannelAppStageError(err, map[string]any{"stage": "source"})
		}
	}
	worldAppID := app.ID
	// Source, policy and instance changes are announced once, also after a
	// later stage fails, because finished stages stay committed.
	defer broadcastWorldChannelAppChangeByUser(a.User, in.WorldID, worldAppID)
	stageDetails := func(stage string) map[string]any {
		return map[string]any{"worldAppId": worldAppID, "stage": stage, "sourceAction": sourceAction}
	}

	// Stage configure.
	approved := in.ApprovedCapabilities
	if in.ApproveRequested {
		requested := []string{}
		for _, capability := range mcpChannelAppRequested(app) {
			if !stringInSlice(requested, capability) {
				requested = append(requested, capability)
			}
		}
		approved = &requested
	} else {
		var err error
		if approved, err = mcpChannelAppApproved(app.ApprovedCapabilities, in.ApprovedCapabilities, in.CapabilityMode); err != nil {
			return nil, mcpChannelAppStageError(err, stageDetails("configure"))
		}
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	app, err := service.PatchWorldChannelApp(a.User.ID, in.WorldID, worldAppID, service.WorldChannelAppPatch{
		Enabled: &enabled, ApprovedCapabilities: approved, Config: in.Config, Secrets: in.Secrets,
	})
	if err != nil {
		return nil, mcpChannelAppStageError(err, stageDetails("configure"))
	}

	// Stage instance.
	instanceAction := "none"
	var instance *service.ChannelAppInstanceDTO
	if strategy == "ensure" {
		instances, err := service.ListChannelAppInstances(a.User.ID, in.WorldID, worldAppID)
		if err != nil {
			return nil, mcpChannelAppStageError(err, stageDetails("instance"))
		}
		instance, err = mcpChannelAppMatchInstance(instances, in)
		if err != nil {
			return nil, mcpChannelAppStageError(err, stageDetails("instance"))
		}
		if instance != nil {
			instanceAction = "reused"
			if mcpChannelAppDisplayPresent(in) {
				_, changed, err := mcpChannelAppDisplayUpdate(a, instance.ID, in, false)
				if err != nil {
					return nil, mcpChannelAppStageError(err, stageDetails("instance"))
				}
				if changed {
					instanceAction = "updated"
					if refreshed, err := service.ListChannelAppInstances(a.User.ID, in.WorldID, worldAppID); err == nil {
						for _, item := range refreshed {
							if item.ID == instance.ID {
								instance = item
							}
						}
					}
				}
			}
		}
	}
	if (strategy == "ensure" && instance == nil) || strategy == "create" {
		created, err := service.CreateChannelAppInstance(a.User.ID, in.WorldID, worldAppID, mcpChannelAppInstanceRequest(in, in.InstallScope))
		if err != nil {
			return nil, mcpChannelAppStageError(err, stageDetails("instance"))
		}
		instance, instanceAction = created, "created"
	}

	warnings := []string{}
	switch app.Readiness {
	case service.ChannelAppReadinessNeedsConfig:
		warnings = append(warnings, "缺少必填配置："+strings.Join(app.ConfigMissing, ", "))
	case service.ChannelAppReadinessLimited:
		warnings = append(warnings, "部分声明能力未批准："+strings.Join(mcpChannelAppUnapproved(app), ", "))
	}
	extra := map[string]any{"sourceAction": sourceAction, "instanceAction": instanceAction, "warnings": warnings}
	if instance != nil {
		extra["instanceId"] = instance.ID
		if a.Allows("channel_app:read") {
			extra["instance"] = instance
		}
	}
	return mcpChannelAppWorldResult(a, app, extra), nil
}

func mcpChannelAppRequested(app *service.WorldChannelAppDTO) []string {
	requested := append([]string{}, app.RequestedFrontendCapabilities...)
	requested = append(requested, app.RequestedBackendCapabilities...)
	return append(requested, app.RequestedInteropCapabilities...)
}

func mcpChannelAppUnapproved(app *service.WorldChannelAppDTO) []string {
	missing := []string{}
	for _, capability := range mcpChannelAppRequested(app) {
		if !stringInSlice(app.ApprovedCapabilities, capability) && !stringInSlice(missing, capability) {
			missing = append(missing, capability)
		}
	}
	return missing
}

// mcpChannelAppMatchInstance finds the instance to reuse: an explicit
// instanceId first, otherwise the first one with the same scope (and owner
// channel), preferring the submitted name when several match.
func mcpChannelAppMatchInstance(instances []*service.ChannelAppInstanceDTO, in mcpChannelAppManageInput) (*service.ChannelAppInstanceDTO, error) {
	matches := func(item *service.ChannelAppInstanceDTO) bool {
		return item.Scope == in.InstallScope && (in.InstallScope == model.ChannelAppScopeWorld || item.OwnerChannelID == strings.TrimSpace(in.ChannelID))
	}
	if in.InstanceID != "" {
		for _, item := range instances {
			if item.ID == in.InstanceID {
				if !matches(item) {
					return nil, mcpFailure("invalid_argument", "instanceId 与 installScope/channelId 不一致")
				}
				return item, nil
			}
		}
		return nil, mcpFailure("not_found", "应用实例不存在")
	}
	var first *service.ChannelAppInstanceDTO
	for _, item := range instances {
		if !matches(item) {
			continue
		}
		if in.Name != nil && item.Name == strings.TrimSpace(*in.Name) {
			return item, nil
		}
		if first == nil {
			first = item
		}
	}
	return first, nil
}

func mcpChannelAppWorldUninstall(a *service.MCPActor, in mcpChannelAppManageInput) (any, error) {
	affected, err := service.DeleteWorldChannelApp(a.User.ID, in.WorldID, in.WorldAppID)
	if err != nil {
		return nil, err
	}
	broadcastChannelAppChannelsByUser(a.User, affected)
	return map[string]any{"success": true, "worldId": in.WorldID, "worldAppId": in.WorldAppID}, nil
}

func mcpChannelAppWorldTokenReset(ctx context.Context, a *service.MCPActor, in mcpChannelAppManageInput) (any, error) {
	if !a.Allows("channel_app:token") {
		return nil, &mcpScopeRequiredError{scopes: []string{"channel_app:token"}}
	}
	reset, err := service.ResetWorldChannelAppToken(a.User.ID, in.WorldID, in.WorldAppID)
	if err != nil {
		return nil, err
	}
	gateway := map[string]any{"pathTemplate": mcpChannelAppGatewayPath(in.WorldAppID, "{instanceId}")}
	instances := []map[string]any{}
	if items, err := service.ListChannelAppInstances(a.User.ID, in.WorldID, in.WorldAppID); err == nil {
		for _, item := range items {
			path := mcpChannelAppGatewayPath(in.WorldAppID, url.PathEscape(item.ID))
			instances = append(instances, map[string]any{"instanceId": item.ID, "scope": item.Scope, "ownerChannelId": item.OwnerChannelID, "path": path, "baseUrl": mcpChannelAppPublicURL(ctx, path)})
		}
	}
	gateway["instances"] = instances
	result := map[string]any{"worldId": in.WorldID, "worldAppId": in.WorldAppID, "token": reset.Token, "tokenRevision": reset.TokenRevision, "externalGateway": gateway}
	if a.Allows("channel_app:read") {
		result["item"] = reset.Item
	}
	return result, nil
}

func mcpChannelAppInstanceCreate(a *service.MCPActor, in mcpChannelAppManageInput) (any, error) {
	if in.Scope == model.ChannelAppScopeChannel {
		if err := mcpChannelAppInstallChannel(in.WorldID, strings.TrimSpace(in.ChannelID)); err != nil {
			return nil, err
		}
	}
	item, err := service.CreateChannelAppInstance(a.User.ID, in.WorldID, in.WorldAppID, mcpChannelAppInstanceRequest(in, in.Scope))
	if err != nil {
		return nil, err
	}
	if item.Scope == model.ChannelAppScopeWorld {
		channels, _ := service.ChannelAppWorldChannelIDs(in.WorldID)
		broadcastChannelAppChannelsByUser(a.User, channels)
	} else {
		broadcastChannelAppChannelsByUser(a.User, []string{item.OwnerChannelID})
	}
	if a.Allows("channel_app:read") {
		return mcpDetail(item), nil
	}
	return map[string]any{"instanceId": item.ID, "worldId": item.WorldID, "worldAppId": item.WorldAppID, "scope": item.Scope, "ownerChannelId": item.OwnerChannelID}, nil
}

type mcpChannelAppInstanceDisplayDTO struct {
	ID               string                         `json:"id"`
	WorldAppID       string                         `json:"worldAppId"`
	WorldID          string                         `json:"worldId"`
	Scope            string                         `json:"scope"`
	OwnerChannelID   string                         `json:"ownerChannelId,omitempty"`
	Name             string                         `json:"name"`
	DefaultWidth     int                            `json:"defaultWidth"`
	DefaultHeight    int                            `json:"defaultHeight"`
	DefaultCollapsed bool                           `json:"defaultCollapsed"`
	DefaultFloating  bool                           `json:"defaultFloating"`
	AllowPopout      bool                           `json:"allowPopout"`
	OrderIndex       int                            `json:"orderIndex"`
	MediaOptions     model.ChannelIFormMediaOptions `json:"mediaOptions"`
	Presentation     model.ChannelIFormPresentation `json:"presentation"`
}

func mcpChannelAppInstanceUpdate(a *service.MCPActor, in mcpChannelAppManageInput) (any, error) {
	instance, err := model.ChannelAppInstanceGet(in.InstanceID)
	if err != nil {
		return nil, err
	}
	if instance == nil || instance.WorldID != in.WorldID {
		return nil, mcpFailure("not_found", "应用实例不存在")
	}
	if !mcpChannelAppDisplayPresent(in) {
		return nil, mcpFailure("invalid_argument", "没有需要更新的显示字段")
	}
	form, changed, err := mcpChannelAppDisplayUpdate(a, instance.ID, in, true)
	if err != nil {
		return nil, err
	}
	result := map[string]any{"instanceId": instance.ID, "worldId": instance.WorldID, "worldAppId": instance.WorldAppID, "changed": changed}
	if form != nil && a.Allows("channel_app:read") {
		result["item"] = mcpChannelAppInstanceDisplayDTO{
			ID: form.ID, WorldAppID: form.WorldAppID, WorldID: form.WorldID, Scope: form.AppScope, OwnerChannelID: form.ChannelID,
			Name: form.Name, DefaultWidth: form.DefaultWidth, DefaultHeight: form.DefaultHeight, DefaultCollapsed: form.DefaultCollapsed,
			DefaultFloating: form.DefaultFloating, AllowPopout: form.AllowPopout, OrderIndex: form.OrderIndex, MediaOptions: form.MediaOptions, Presentation: form.Presentation,
		}
	}
	return result, nil
}

func mcpChannelAppInstanceDelete(a *service.MCPActor, in mcpChannelAppManageInput) (any, error) {
	affected, err := service.DeleteChannelAppInstance(a.User.ID, in.WorldID, in.WorldAppID, in.InstanceID)
	if err != nil {
		return nil, err
	}
	broadcastChannelAppChannelsByUser(a.User, affected)
	return map[string]any{"success": true, "worldId": in.WorldID, "worldAppId": in.WorldAppID, "instanceId": in.InstanceID}, nil
}

func mcpChannelAppWidgetDelete(a *service.MCPActor, in mcpChannelAppManageInput) (any, error) {
	ch, err := mcpEmbedChannel(a, in.WorldID, in.ChannelID)
	if err != nil {
		return nil, err
	}
	if !canManageIForm(a.User.ID, ch.ID) {
		return nil, mcpFailure("forbidden", "没有权限管理 iForm 控件")
	}
	if err := deleteChannelIForm(a.User, ch.ID, strings.TrimSpace(in.ResourceID)); err != nil {
		return nil, err
	}
	return mcpOK{true}, nil
}

func mcpChannelAppWidgetWorldShare(a *service.MCPActor, in mcpChannelAppManageInput) (any, error) {
	ch, err := mcpEmbedChannel(a, in.WorldID, in.ChannelID)
	if err != nil {
		return nil, err
	}
	if in.Enabled == nil {
		return nil, mcpFailure("invalid_argument", "enabled 必填")
	}
	if len(in.FormIDs) > 200 {
		return nil, mcpFailure("invalid_argument", "formIds 最多 200 个")
	}
	if err := mcpChannelAppCheckIDs(in.FormIDs...); err != nil {
		return nil, err
	}
	if err := setChannelIFormWorldShare(a.User, ch.ID, in.FormIDs, *in.Enabled); err != nil {
		return nil, err
	}
	return map[string]any{"success": true, "worldId": ch.WorldID, "channelId": ch.ID, "enabled": *in.Enabled, "count": len(in.FormIDs)}, nil
}

// mcpChannelAppTemplateOverlay applies only the submitted template fields on
// top of the stored values, like the REST partial update.
func mcpChannelAppTemplateOverlay(in mcpChannelAppManageInput, embedCode *string) (func(*channelIFormTemplateWriteRequest) error, bool) {
	body := map[string]any{}
	set := func(key string, present bool, value any) {
		if present {
			body[key] = value
		}
	}
	set("name", in.Name != nil, in.Name)
	set("description", in.Description != nil, in.Description)
	set("url", in.URL != nil, in.URL)
	set("embedCode", embedCode != nil, embedCode)
	set("defaultWidth", in.DefaultWidth != nil, in.DefaultWidth)
	set("defaultHeight", in.DefaultHeight != nil, in.DefaultHeight)
	set("defaultCollapsed", in.DefaultCollapsed != nil, in.DefaultCollapsed)
	set("defaultFloating", in.DefaultFloating != nil, in.DefaultFloating)
	set("allowPopout", in.AllowPopout != nil, in.AllowPopout)
	set("mediaOptions", in.MediaOptions != nil, in.MediaOptions)
	set("presentation", in.Presentation != nil, in.Presentation)
	set("bridgePolicy", in.BridgePolicy != nil, in.BridgePolicy)
	set("enabled", in.Enabled != nil, in.Enabled)
	raw, _ := json.Marshal(body)
	return func(payload *channelIFormTemplateWriteRequest) error {
		if err := json.Unmarshal(raw, payload); err != nil {
			return newIFormMutationError(fiber.StatusBadRequest, err, "请求体解析失败")
		}
		return nil
	}, len(body) > 0
}

func mcpChannelAppTemplateResult(a *service.MCPActor, template *model.ChannelIFormTemplateModel, action string) any {
	result := map[string]any{"templateId": template.ID, "templateRef": "platform:" + template.ID, "action": action}
	if template.PackageHash != "" {
		if pkg, _ := model.EmbedPackageGetByHash(template.PackageHash); pkg != nil {
			result["appId"], result["version"], result["packageHash"] = pkg.AppID, pkg.Version, pkg.Hash
		}
	}
	if a.Allows("channel_app:read") {
		result["item"] = template
	}
	return result
}

// mcpPlatformTemplatesByAppID lists unarchived app templates bound to appID.
func mcpPlatformTemplatesByAppID(appID string) ([]string, error) {
	var templates []model.ChannelIFormTemplateModel
	if err := model.GetDB().Where("package_hash <> ? AND archived = ?", "", false).Order("id ASC").Find(&templates).Error; err != nil {
		return nil, err
	}
	ids := []string{}
	for _, template := range templates {
		if pkg, _ := model.EmbedPackageGetByHash(template.PackageHash); pkg != nil && pkg.AppID == appID {
			ids = append(ids, template.ID)
		}
	}
	return ids, nil
}

func mcpChannelAppTemplateCreate(ctx context.Context, a *service.MCPActor, in mcpChannelAppManageInput) (any, error) {
	if err := mcpChannelAppRequirePlatformAdmin(a, "channel_app:admin"); err != nil {
		return nil, err
	}
	if in.PackageUploadID == "" {
		if in.UpdateExistingByAppID {
			return nil, mcpFailure("invalid_argument", "updateExistingByAppId 仅用于 packageUploadId")
		}
		if in.Name == nil {
			return nil, mcpFailure("invalid_argument", "普通模板需要 name")
		}
		if in.SourceUploadID != nil && in.EmbedCode != nil {
			return nil, mcpFailure("invalid_argument", "sourceUploadId 与 embedCode 互斥")
		}
		var template *model.ChannelIFormTemplateModel
		create := func(embedCode *string) error {
			apply, _ := mcpChannelAppTemplateOverlay(in, embedCode)
			payload := channelIFormTemplateWriteRequest{DefaultFloating: true}
			if err := apply(&payload); err != nil {
				return err
			}
			var err error
			template, err = createPlatformIFormTemplate(a.User, &payload)
			return err
		}
		var err error
		if in.SourceUploadID != nil {
			err = service.ConsumeMCPTextUpload(ctx, a.User.ID, *in.SourceUploadID, int64(channelEmbedMaxCodeSizeKB())*1024, func(code string) error { return create(&code) })
		} else {
			err = create(in.EmbedCode)
		}
		if err != nil {
			return nil, err
		}
		return mcpChannelAppTemplateResult(a, template, "created"), nil
	}
	if in.URL != nil || in.EmbedCode != nil || in.SourceUploadID != nil {
		return nil, mcpFailure("invalid_argument", "应用包模板的代码来自应用包，不能写入 url/embedCode/sourceUploadId")
	}
	var templateID string
	action := "created"
	err := service.ConsumeMCPChannelAppPackageUpload(ctx, a.User.ID, in.PackageUploadID, func(zipPath string) error {
		if in.UpdateExistingByAppID {
			validated, err := service.ValidateEmbedPackageZip(zipPath)
			if err != nil {
				return err
			}
			appID := validated.Manifest.ID
			validated.Cleanup()
			ids, err := mcpPlatformTemplatesByAppID(appID)
			if err != nil {
				return err
			}
			if len(ids) > 1 {
				return mcpFailureWithDetails("conflict", "多个平台模板绑定了同一 appId，请用 platform_template_update 指定 templateId", map[string]any{"appId": appID, "templateIds": ids})
			}
			if len(ids) == 1 {
				if _, err := service.SetChannelIFormTemplatePackage(ctx, a.User.ID, ids[0], zipPath); err != nil {
					return err
				}
				templateID, action = ids[0], "updated"
				return nil
			}
		}
		template, _, err := service.CreateChannelIFormTemplateFromPackage(ctx, a.User.ID, zipPath)
		if err != nil {
			return err
		}
		templateID = template.ID
		return nil
	})
	if err != nil {
		return nil, err
	}
	template, err := mcpChannelAppApplyTemplateFields(a, templateID, in, nil)
	if err != nil {
		return nil, mcpChannelAppStageError(err, map[string]any{"templateId": templateID, "stage": "metadata", "action": action})
	}
	return mcpChannelAppTemplateResult(a, template, action), nil
}

// mcpChannelAppApplyTemplateFields applies submitted metadata, or just
// reloads the template when nothing was submitted.
func mcpChannelAppApplyTemplateFields(a *service.MCPActor, templateID string, in mcpChannelAppManageInput, embedCode *string) (*model.ChannelIFormTemplateModel, error) {
	apply, present := mcpChannelAppTemplateOverlay(in, embedCode)
	if !present {
		return loadPlatformIFormTemplate(templateID)
	}
	return updatePlatformIFormTemplate(a.User, templateID, apply)
}

func mcpChannelAppTemplateUpdate(ctx context.Context, a *service.MCPActor, in mcpChannelAppManageInput) (any, error) {
	if err := mcpChannelAppRequirePlatformAdmin(a, "channel_app:admin"); err != nil {
		return nil, err
	}
	if in.SourceUploadID != nil && in.EmbedCode != nil {
		return nil, mcpFailure("invalid_argument", "sourceUploadId 与 embedCode 互斥")
	}
	_, present := mcpChannelAppTemplateOverlay(in, in.EmbedCode)
	if in.PackageUploadID == "" && !present && in.SourceUploadID == nil {
		return nil, mcpFailure("invalid_argument", "没有需要更新的字段")
	}
	current, err := loadPlatformIFormTemplate(in.TemplateID)
	if err != nil {
		return nil, err
	}
	if (current.PackageHash != "" || in.PackageUploadID != "") && (in.URL != nil || in.EmbedCode != nil || in.SourceUploadID != nil) {
		return nil, mcpFailure("invalid_argument", "应用包模板的代码来自应用包，不能写入 url/embedCode/sourceUploadId")
	}
	packageUpdated := false
	if in.PackageUploadID != "" {
		if err := service.ConsumeMCPChannelAppPackageUpload(ctx, a.User.ID, in.PackageUploadID, func(zipPath string) error {
			_, err := service.SetChannelIFormTemplatePackage(ctx, a.User.ID, current.ID, zipPath)
			return err
		}); err != nil {
			return nil, err
		}
		packageUpdated = true
	}
	var template *model.ChannelIFormTemplateModel
	if in.SourceUploadID != nil {
		err = service.ConsumeMCPTextUpload(ctx, a.User.ID, *in.SourceUploadID, int64(channelEmbedMaxCodeSizeKB())*1024, func(code string) error {
			var err error
			template, err = mcpChannelAppApplyTemplateFields(a, current.ID, in, &code)
			return err
		})
	} else {
		template, err = mcpChannelAppApplyTemplateFields(a, current.ID, in, in.EmbedCode)
	}
	if err != nil {
		if packageUpdated {
			return nil, mcpChannelAppStageError(err, map[string]any{"templateId": current.ID, "stage": "metadata", "action": "updated"})
		}
		return nil, err
	}
	return mcpChannelAppTemplateResult(a, template, "updated"), nil
}

func mcpChannelAppTemplateArchive(a *service.MCPActor, in mcpChannelAppManageInput) (any, error) {
	if err := mcpChannelAppRequirePlatformAdmin(a, "channel_app:admin"); err != nil {
		return nil, err
	}
	if in.Archived == nil {
		return nil, mcpFailure("invalid_argument", "archived 必填")
	}
	template, err := setPlatformIFormTemplateArchived(a.User, in.TemplateID, *in.Archived)
	if err != nil {
		return nil, err
	}
	result := map[string]any{"templateId": template.ID, "templateRef": "platform:" + template.ID, "archived": template.Archived}
	if a.Allows("channel_app:read") {
		result["item"] = template
	}
	return result, nil
}

func mcpChannelAppTemplateDelete(a *service.MCPActor, in mcpChannelAppManageInput) (any, error) {
	if err := mcpChannelAppRequirePlatformAdmin(a, "channel_app:admin"); err != nil {
		return nil, err
	}
	if err := deletePlatformIFormTemplate(in.TemplateID); err != nil {
		var mutationErr *iformMutationError
		if errors.As(err, &mutationErr) && mutationErr.Status == fiber.StatusConflict {
			details := map[string]any{"templateId": in.TemplateID}
			if references, appReferences, countErr := platformIFormTemplateReferences(in.TemplateID); countErr == nil {
				details["channelReferences"], details["worldAppReferences"] = references, appReferences
			}
			return nil, mcpFailureWithDetails("conflict", mutationErr.Message, details)
		}
		return nil, err
	}
	return map[string]any{"success": true, "templateId": in.TemplateID}, nil
}

func mcpChannelAppTemplateBackendSet(ctx context.Context, a *service.MCPActor, in mcpChannelAppManageInput) (any, error) {
	if err := mcpChannelAppRequirePlatformAdmin(a, "channel_app:admin", "channel_app:token"); err != nil {
		return nil, err
	}
	if in.Mode != "reverse" && in.Mode != "outbound" {
		return nil, mcpFailure("invalid_argument", "mode 仅允许 reverse/outbound")
	}
	state, err := service.SetTemplateBackendMode(in.TemplateID, a.User.ID, in.Mode)
	if err != nil {
		return nil, err
	}
	result := map[string]any{"templateId": in.TemplateID, "templateRef": "platform:" + in.TemplateID, "mode": state.Mode, "connected": false}
	if current, err := service.GetTemplateBackendState(in.TemplateID); err == nil {
		result["connected"] = current.Connected
	}
	if in.Mode == "reverse" {
		path := joinWebPath(mcpConfigSnapshot().WebUrl, "api/v1/channel-apps/templates", url.PathEscape(in.TemplateID), "backend/ws")
		result["token"], result["reverseWsPath"] = state.Token, path
		if base := mcpChannelAppPublicURL(ctx, path); base != "" {
			if strings.HasPrefix(base, "https://") {
				base = "wss://" + strings.TrimPrefix(base, "https://")
			} else {
				base = "ws://" + strings.TrimPrefix(base, "http://")
			}
			result["reverseWsUrl"] = base
		}
	}
	return result, nil
}

func mcpChannelAppTools() []mcpToolSpec {
	return []mcpToolSpec{
		mcpSpec("channel_app_read", "频道应用只读查询。catalog：平台/内置模板目录（appPackageOnly/appId 过滤）、前后端 capabilities、与 sealchat app pack --limits 同构的 runtimeLimits、应用包 packageLimits；template_get：builtin:<key>/platform:<id> 详情（平台管理员含引用数、包摘要与共享后端状态，不含 Token）；world_list/world_get：世界应用（非世界管理员不含配置）；instance_list：按 worldAppId 列应用实例（含外部网关地址）或按 channelId 列频道有效控件并标注 kind，每项 theater 链接可用于 Theater iframe。不回显 secrets 或 Token。", []string{"channel_app:read"}, false, false, true, mcpChannelAppRead, mcpOperationSchema(mcpChannelAppReadBranches)),
		mcpSpec("channel_app_manage", "频道应用管理，复用原生权限、校验与广播。世界级（世界管理员）：world_import/world_update_source（templateRef 或 profile=channel_app 的 packageUploadId，一次性消费，冲突返回 details.worldAppId）、world_configure（启用、能力 replace/merge、config、secrets）、world_install（幂等一站式：导入或 updateExisting 升级 → 授权配置 → ensure/create 实例；后续阶段失败不回滚，details 返回 worldAppId/stage 供续做）、world_uninstall、world_token_reset（另需 channel_app:token，返回一次性 scapp_ Token 与外部网关地址）。实例：instance_create/update/delete（频道实例可由频道 iForm 管理者操作）。网页控件：widget_save/widget_delete/widget_world_share。平台模板（另需 channel_app:admin 与平台管理员）：platform_template_create/update/archive/delete；platform_template_backend_set 另需 channel_app:token，reverse 返回一次性 scrb_ Token。", []string{"channel_app:write"}, true, true, false, mcpChannelAppManage, mcpOperationSchema(mcpChannelAppManageBranches)),
	}
}
