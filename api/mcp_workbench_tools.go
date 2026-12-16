package api

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/google/jsonschema-go/jsonschema"
	"gorm.io/gorm"

	"sealchat/model"
	"sealchat/pm"
	"sealchat/service"
	"sealchat/utils"
)

// Workbench MCP tools reuse the channel workbench service: the same manage
// permission, strict layout validation, CAS revisions, viewer filtering and
// WebSocket broadcasts as the REST handlers in channel_workbench.go.

type mcpWorkbenchReadInput struct {
	DesignID   string `json:"designId,omitempty"`
	Operation  string `json:"operation,omitempty" jsonschema:"get（省略默认） | catalog | export"`
	WorldID    string `json:"worldId,omitempty"`
	ChannelID  string `json:"channelId,omitempty"`
	ExportType string `json:"exportType,omitempty" jsonschema:"template（默认，去掉资源绑定） | design（保留资源描述）"`
	Name       string `json:"name,omitempty" jsonschema:"导出文档名称，最长 80 字"`
}

type mcpWorkbenchEditInput struct {
	DesignID         string                                          `json:"designId,omitempty" jsonschema:"目标设计 ID，频道切换设计后必填"`
	Operation        string                                          `json:"operation" jsonschema:"create_channel | rename_channel | set_mode | save_layout | patch_layout | apply_document | presentation"`
	WorldID          string                                          `json:"worldId"`
	ChannelID        string                                          `json:"channelId,omitempty"`
	Name             string                                          `json:"name,omitempty" jsonschema:"频道名称（1-100 字）"`
	ParentID         string                                          `json:"parentId,omitempty" jsonschema:"父频道 ID（可选，仅支持顶级频道）"`
	PermType         string                                          `json:"permType,omitempty" jsonschema:"public | non-public（create_channel 可选，省略时按系统权限默认）"`
	DisplayMode      string                                          `json:"displayMode,omitempty" jsonschema:"空/chat 为聊天形态，workbench 为布局形态"`
	ExpectedRevision uint64                                          `json:"expectedRevision,omitempty" jsonschema:"workbench_read(get) 返回的 layoutRevision；从未保存过的频道为 0"`
	Layout           json.RawMessage                                 `json:"layout,omitempty" jsonschema:"完整 layout 对象（version/grid/settings/panels）"`
	Steps            []service.ChannelWorkbenchPatchStep             `json:"steps,omitempty" jsonschema:"1-64 个按顺序原子执行的增量操作"`
	Document         json.RawMessage                                 `json:"document,omitempty" jsonschema:"sealchat.workbench v1 导出文档（与 presetId 二选一）"`
	PresetID         string                                          `json:"presetId,omitempty" jsonschema:"内置预设：character-wall | map-chat | blank（与 document 二选一）"`
	Bindings         map[string]service.ChannelWorkbenchPanelBinding `json:"bindings,omitempty" jsonschema:"按面板 ID 覆盖 resourceId / channelId / label / url / title"`
	DryRun           bool                                            `json:"dryRun,omitempty" jsonschema:"只校验并返回预览，不写库、不递增修订"`
	Action           string                                          `json:"action,omitempty" jsonschema:"visibility | spotlight | clear-spotlight | reset"`
	PanelID          string                                          `json:"panelId,omitempty"`
	Visibility       string                                          `json:"visibility,omitempty" jsonschema:"shown | hidden | default"`
	Reveal           bool                                            `json:"reveal,omitempty" jsonschema:"spotlight 一个对玩家隐藏的面板时同时揭示"`
}

var mcpWorkbenchReadBranches = []mcpOperationBranch{
	{"get", "designId", "worldId channelId"},
	{"catalog", "", ""},
	{"export", "exportType name designId", "worldId channelId"},
}

var mcpWorkbenchEditBranches = []mcpOperationBranch{
	{"create_channel", "parentId permType displayMode layout", "worldId name"},
	{"rename_channel", "", "worldId channelId name"},
	{"set_mode", "", "worldId channelId displayMode"},
	{"save_layout", "dryRun designId", "worldId channelId expectedRevision layout"},
	{"patch_layout", "dryRun designId", "worldId channelId expectedRevision steps"},
	{"apply_document", "document presetId bindings dryRun designId", "worldId channelId expectedRevision"},
	{"presentation", "panelId visibility reveal designId", "worldId channelId action"},
}

// mcpWorkbenchReadSchema lets get omit operation; the other branches still require it.
func mcpWorkbenchReadSchema(s *jsonschema.Schema) {
	mcpOperationSchema(mcpWorkbenchReadBranches)(s)
	s.Required = nil
	for _, branch := range s.OneOf {
		if branch.Properties["operation"].Const != nil && *branch.Properties["operation"].Const == "get" {
			branch.Required = []string{"worldId", "channelId"}
		}
	}
}

// Raw JSON fields would otherwise be inferred as byte arrays.
func mcpWorkbenchEditSchema(s *jsonschema.Schema) {
	for _, name := range []string{"layout", "document"} {
		description := s.Properties[name].Description
		s.Properties[name] = &jsonschema.Schema{Type: "object", Description: description}
	}
	if permProp := s.Properties["permType"]; permProp != nil {
		permProp.Enum = []any{"public", "non-public"}
	}
	mcpOperationSchema(mcpWorkbenchEditBranches)(s)
}

func mcpWorkbenchError(err error, channelID string, layoutConflict bool, designIDs ...string) error {
	if err == nil {
		return nil
	}
	var explicit *mcpError
	var step *service.ChannelWorkbenchPatchStepError
	var validation *service.ChannelWorkbenchValidationError
	switch {
	case errors.As(err, &explicit):
		return err
	case errors.As(err, &step):
		message := "布局操作无效"
		if errors.As(step.Err, &validation) {
			message = validation.Reason
		} else if errors.Is(step.Err, service.ErrChannelWorkbenchUnsupportedVersion) {
			message = "布局版本高于当前服务端支持的版本"
		}
		return mcpFailureWithDetails("invalid_argument", message, map[string]any{"stepIndex": step.StepIndex, "op": step.Op})
	case errors.As(err, &validation):
		return mcpFailure("invalid_argument", validation.Reason)
	case errors.Is(err, service.ErrChannelWorkbenchUnsupportedVersion):
		return mcpFailure("invalid_argument", "布局版本高于当前服务端支持的版本")
	case errors.Is(err, service.ErrChannelWorkbenchInvalid):
		return mcpFailure("invalid_argument", "布局参数无效")
	case errors.Is(err, service.ErrChannelWorkbenchDenied):
		return mcpFailure("forbidden", "无权访问或管理该布局频道")
	case errors.Is(err, service.ErrChannelWorkbenchNotFound):
		return mcpFailure("not_found", "频道不存在或不支持布局")
	case errors.Is(err, service.ErrChannelWorkbenchConflict):
		if layoutConflict {
			return mcpFailureWithDetails("conflict", "请重新读取布局并指定 designId 后重试", map[string]any{"currentLayoutRevision": service.ChannelWorkbenchCurrentLayoutRevision(channelID, designIDs...)})
		}
		return mcpFailure("conflict", "展示状态并发更新冲突，请重试")
	}
	return err
}

// mcpWorkbenchChannel checks only the world binding; private channels never carry
// a workbench. Read and manage rights are checked live by the service, exactly
// like the REST handlers (platform admins may manage without world membership).
func mcpWorkbenchChannel(worldID, channelID string) (*model.ChannelModel, error) {
	if worldID == "" || channelID == "" {
		return nil, mcpFailure("invalid_argument", "worldId 和 channelId 必填")
	}
	if strings.Contains(channelID, ":") {
		return nil, mcpFailure("invalid_argument", "私聊频道不支持布局模式")
	}
	ch, err := model.ChannelGet(channelID)
	if err != nil {
		return nil, err
	}
	if ch == nil || ch.ID == "" || ch.Status == "deleted" {
		return nil, mcpFailure("not_found", "频道不存在")
	}
	if ch.IsPrivate {
		return nil, mcpFailure("invalid_argument", "私聊频道不支持布局模式")
	}
	if ch.WorldID != worldID {
		return nil, mcpFailure("invalid_argument", "频道与世界不匹配")
	}
	return ch, nil
}

func mcpWorkbenchRead(_ context.Context, a *service.MCPActor, in mcpWorkbenchReadInput) (any, error) {
	operation := in.Operation
	if operation == "" {
		operation = "get"
	}
	if operation == "catalog" {
		return service.ChannelWorkbenchCatalog(), nil
	}
	ch, err := mcpWorkbenchChannel(in.WorldID, in.ChannelID)
	if err != nil {
		return nil, err
	}
	view, err := service.ChannelWorkbenchGetView(ch.ID, a.User.ID, in.DesignID)
	if err != nil {
		return nil, mcpWorkbenchError(err, ch.ID, false)
	}
	switch operation {
	case "get":
		return mcpDetail(view), nil
	case "export":
		// The view is already filtered for non-managers, so hidden panels never leave.
		doc, err := service.BuildChannelWorkbenchExport(view, in.ExportType, in.Name, ch.Name)
		if err != nil {
			return nil, mcpWorkbenchError(err, ch.ID, false)
		}
		return map[string]any{"document": doc, "layoutRevision": view.LayoutRevision, "contentTrust": "untrusted_user_generated"}, nil
	}
	return nil, mcpFailure("invalid_argument", "未知 operation")
}

func mcpWorkbenchEdit(_ context.Context, a *service.MCPActor, in mcpWorkbenchEditInput) (any, error) {
	if in.Operation == "create_channel" {
		return mcpWorkbenchCreateChannel(a, in)
	}
	ch, err := mcpWorkbenchChannel(in.WorldID, in.ChannelID)
	if err != nil {
		return nil, err
	}
	switch in.Operation {
	case "rename_channel":
		return mcpWorkbenchRenameChannel(a, ch, in.Name)
	case "set_mode":
		return mcpWorkbenchSetMode(a, ch, in.DisplayMode)
	case "save_layout", "patch_layout", "apply_document":
		return mcpWorkbenchLayoutWrite(a, ch, in)
	case "presentation":
		return mcpWorkbenchPresentation(a, ch, in)
	}
	return nil, mcpFailure("invalid_argument", "未知 operation")
}

func mcpWorkbenchCreateChannel(a *service.MCPActor, in mcpWorkbenchEditInput) (any, error) {
	worldID := strings.TrimSpace(in.WorldID)
	if worldID == "" {
		return nil, mcpFailure("invalid_argument", "worldId 必填")
	}
	world, err := service.GetWorldByID(worldID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, mcpFailure("not_found", "世界不存在")
		}
		return nil, err
	}
	if world == nil || world.ID == "" || strings.EqualFold(strings.TrimSpace(world.Status), "deleted") {
		return nil, mcpFailure("not_found", "世界不存在")
	}
	if !service.IsWorldAdmin(worldID, a.User.ID) && !pm.CanWithSystemRole(a.User.ID, pm.PermModAdmin) {
		return nil, mcpFailure("forbidden", "无权在该世界创建频道")
	}

	permType := strings.TrimSpace(in.PermType)
	if permType == "" {
		if pm.CanWithSystemRole(a.User.ID, pm.PermFuncChannelCreatePublic) {
			permType = "public"
		} else {
			permType = "non-public"
		}
	}
	if permType != "public" && permType != "non-public" {
		return nil, mcpFailure("invalid_argument", "permType 仅支持 public 或 non-public")
	}
	if permType == "public" {
		if !pm.CanWithSystemRole(a.User.ID, pm.PermFuncChannelCreatePublic) {
			return nil, mcpFailure("forbidden", "无权创建公开频道")
		}
	} else {
		if !pm.CanWithSystemRole(a.User.ID, pm.PermFuncChannelCreateNonPublic) {
			return nil, mcpFailure("forbidden", "无权创建非公开频道")
		}
	}

	name := strings.TrimSpace(in.Name)
	if name == "" || utf8.RuneCountInString(name) > 100 {
		return nil, mcpFailure("invalid_argument", "频道名称不能为空且不能超过 100 字")
	}

	parentID := strings.TrimSpace(in.ParentID)
	if parentID != "" {
		parent, err := model.ChannelGet(parentID)
		if err != nil {
			return nil, err
		}
		if parent == nil || parent.ID == "" || parent.IsPrivate || strings.EqualFold(strings.TrimSpace(parent.Status), model.ChannelStatusDeleted) || parent.DiscussionParentID != "" {
			return nil, mcpFailure("not_found", "父频道不存在")
		}
		if parent.WorldID != worldID {
			return nil, mcpFailure("invalid_argument", "父频道与世界不匹配")
		}
		if strings.TrimSpace(parent.ParentID) != "" || strings.TrimSpace(parent.RootId) != "" {
			return nil, mcpFailure("invalid_argument", "父频道必须是顶级频道")
		}
	}

	displayMode, err := service.NormalizeChannelDisplayMode(in.DisplayMode)
	if err != nil {
		return nil, mcpWorkbenchError(err, "", false)
	}
	hasLayout := len(in.Layout) > 0 && strings.TrimSpace(string(in.Layout)) != "null"
	if hasLayout {
		if _, err := service.ParseChannelWorkbenchLayout(in.Layout); err != nil {
			return nil, mcpWorkbenchError(err, "", false)
		}
	}

	defaultDiceConfig, err := service.ResolveWorldChannelDefaultDiceConfig(worldID)
	if err != nil {
		return nil, mcpFailure("invalid_argument", "当前世界默认掷骰配置无效")
	}

	ch := service.ChannelNew(utils.NewID(), permType, name, worldID, a.User.ID, parentID)
	if ch == nil || ch.ID == "" {
		return nil, mcpFailure("operation_failed", "创建频道失败")
	}
	if defaultDiceConfig.Mode != model.WorldChannelDefaultDiceModeBuiltin {
		if err := service.ApplyWorldChannelDefaultDiceConfig(ch.ID, defaultDiceConfig); err == nil {
			ch.BuiltInDiceEnabled = defaultDiceConfig.Mode == model.WorldChannelDefaultDiceModeBuiltin
			ch.BotFeatureEnabled = defaultDiceConfig.Mode == model.WorldChannelDefaultDiceModeBot
			ch.PrimaryBotID = defaultDiceConfig.PrimaryBotID
			ch.EventBotIDsJSON, _ = service.EncodeBotIDListJSON(defaultDiceConfig.EventBotIDs)
		}
	}

	var layoutRevision uint64
	if hasLayout {
		_, rev, err := service.ChannelWorkbenchSaveLayout(ch.ID, a.User.ID, in.Layout, 0)
		if err != nil {
			return nil, mcpWorkbenchError(err, ch.ID, true)
		}
		layoutRevision = rev
	}
	if displayMode == model.ChannelDisplayModeWorkbench {
		updated, err := service.ChannelWorkbenchSetDisplayMode(ch.ID, a.User.ID, displayMode)
		if err != nil {
			return nil, mcpWorkbenchError(err, ch.ID, false)
		}
		ch = updated
	}

	broadcastChannelTreeInvalidated(a.User, ch, "create")
	if hasLayout {
		broadcastChannelWorkbenchUpdated(a.User, ch.ID, layoutRevision, 0, "layout")
	}

	result := map[string]any{
		"worldId":        ch.WorldID,
		"channelId":      ch.ID,
		"name":           ch.Name,
		"permType":       ch.PermType,
		"parentId":       ch.ParentID,
		"displayMode":    ch.DisplayMode,
		"layoutRevision": layoutRevision,
	}
	if hasLayout && a.Allows("workbench:read") {
		if view, err := service.ChannelWorkbenchGetView(ch.ID, a.User.ID); err == nil {
			result["item"] = view
			result["contentTrust"] = "untrusted_user_generated"
		}
	}
	return result, nil
}

func mcpWorkbenchRenameChannel(a *service.MCPActor, ch *model.ChannelModel, rawName string) (any, error) {
	if ch.DiscussionParentID != "" {
		return nil, mcpFailure("invalid_argument", "讨论区不支持通过此接口重命名")
	}
	if !service.ChannelWorkbenchCanManage(a.User.ID, ch) {
		return nil, mcpFailure("forbidden", "无权修改该频道名称")
	}
	name := strings.TrimSpace(rawName)
	if name == "" || utf8.RuneCountInString(name) > 100 {
		return nil, mcpFailure("invalid_argument", "频道名称不能为空且不能超过 100 字")
	}
	previousName := ch.Name
	changed := previousName != name
	if changed {
		if err := model.GetDB().Model(&model.ChannelModel{}).Where("id = ?", ch.ID).Update("name", name).Error; err != nil {
			return nil, err
		}
		ch.Name = name
		broadcastChannelTreeInvalidated(a.User, ch, "info-edit")
	}
	return map[string]any{
		"worldId":      ch.WorldID,
		"channelId":    ch.ID,
		"name":         ch.Name,
		"previousName": previousName,
		"changed":      changed,
	}, nil
}

func mcpWorkbenchSetMode(a *service.MCPActor, ch *model.ChannelModel, displayMode string) (any, error) {
	previous := ch.DisplayMode
	channel, err := service.ChannelWorkbenchSetDisplayMode(ch.ID, a.User.ID, displayMode)
	if err != nil {
		return nil, mcpWorkbenchError(err, ch.ID, false)
	}
	changed := previous != channel.DisplayMode
	if changed {
		// 展示形态写在频道上，频道树刷新后所有在线世界成员即可得到新形态。
		broadcastChannelTreeInvalidated(a.User, channel, "display-mode")
	}
	return map[string]any{"worldId": channel.WorldID, "channelId": channel.ID, "displayMode": channel.DisplayMode, "changed": changed}, nil
}

func mcpWorkbenchLayoutWrite(a *service.MCPActor, ch *model.ChannelModel, in mcpWorkbenchEditInput) (any, error) {
	var layout service.ChannelWorkbenchLayout
	var revision uint64
	var err error
	switch in.Operation {
	case "save_layout":
		if in.DryRun {
			layout, err = service.ChannelWorkbenchCheckLayout(ch.ID, a.User.ID, in.Layout, in.ExpectedRevision, in.DesignID)
			revision = in.ExpectedRevision
		} else {
			_, revision, err = service.ChannelWorkbenchSaveLayout(ch.ID, a.User.ID, in.Layout, in.ExpectedRevision, in.DesignID)
		}
	case "patch_layout":
		layout, revision, err = service.ChannelWorkbenchPatchLayout(ch.ID, a.User.ID, in.ExpectedRevision, in.Steps, in.DryRun, in.DesignID)
	case "apply_document":
		var doc service.ChannelWorkbenchTransferDocument
		doc, err = mcpWorkbenchDocument(in)
		if err == nil {
			layout, revision, err = service.ChannelWorkbenchApplyDocument(ch.ID, a.User.ID, in.ExpectedRevision, doc, in.Bindings, in.DryRun, in.DesignID)
		}
	}
	if err != nil {
		return nil, mcpWorkbenchError(err, ch.ID, true, in.DesignID)
	}
	result := map[string]any{"worldId": ch.WorldID, "channelId": ch.ID, "layoutRevision": revision, "dryRun": in.DryRun}
	if in.DryRun {
		result["valid"] = true
		if a.Allows("workbench:read") {
			result["layout"] = layout
			result["contentTrust"] = "untrusted_user_generated"
		}
		return result, nil
	}
	broadcastChannelWorkbenchUpdated(a.User, ch.ID, revision, 0, "layout")
	if a.Allows("workbench:read") {
		view, err := service.ChannelWorkbenchGetView(ch.ID, a.User.ID, in.DesignID)
		if err != nil {
			return nil, mcpWorkbenchError(err, ch.ID, false)
		}
		result["item"] = view
		result["contentTrust"] = "untrusted_user_generated"
	}
	return result, nil
}

func mcpWorkbenchDocument(in mcpWorkbenchEditInput) (service.ChannelWorkbenchTransferDocument, error) {
	hasDocument := len(in.Document) > 0 && string(in.Document) != "null"
	presetID := strings.TrimSpace(in.PresetID)
	if hasDocument == (presetID != "") {
		return service.ChannelWorkbenchTransferDocument{}, mcpFailure("invalid_argument", "document 与 presetId 必须且只能提供一个")
	}
	if presetID != "" {
		doc, ok := service.ChannelWorkbenchPresetDocument(presetID)
		if !ok {
			return doc, mcpFailure("invalid_argument", "未知的布局预设")
		}
		return doc, nil
	}
	return service.ParseChannelWorkbenchTransferDocument(in.Document)
}

func mcpWorkbenchPresentation(a *service.MCPActor, ch *model.ChannelModel, in mcpWorkbenchEditInput) (any, error) {
	_, revision, err := service.ChannelWorkbenchApplyPresentation(ch.ID, a.User.ID, service.ChannelWorkbenchPresentationInput{
		DesignID: in.DesignID,
		Action:   in.Action, PanelID: in.PanelID, Visibility: in.Visibility, Reveal: in.Reveal,
	})
	if err != nil {
		return nil, mcpWorkbenchError(err, ch.ID, false)
	}
	broadcastChannelWorkbenchUpdated(a.User, ch.ID, 0, revision, "presentation")
	result := map[string]any{"worldId": ch.WorldID, "channelId": ch.ID, "presentationRevision": revision}
	if a.Allows("workbench:read") {
		view, err := service.ChannelWorkbenchGetView(ch.ID, a.User.ID, in.DesignID)
		if err != nil {
			return nil, mcpWorkbenchError(err, ch.ID, false)
		}
		result["presentation"] = view.Presentation
	}
	return result, nil
}

func mcpWorkbenchTools() []mcpToolSpec {
	return []mcpToolSpec{
		mcpSpec("workbench_read", "布局频道只读查询。get（省略 operation 时默认）：频道展示形态、网格布局、layoutRevision 与 GM 展示状态（非管理者自动过滤对其隐藏的面板与覆写表）；catalog：静态协议目录（限制、枚举、resourceId 约定、内置预设 character-wall/map-chat/blank 文档）；export：生成 sealchat.workbench v1 文档，template 去掉资源绑定，design 保留资源描述。私聊频道不支持。", []string{"workbench:read"}, false, false, true, mcpWorkbenchRead, mcpWorkbenchReadSchema),
		mcpSpec("workbench_edit", "布局频道编辑，需频道管理权限（世界管理员、频道信息管理或平台管理员）。create_channel：在世界内新建普通或布局频道（需世界管理与原生建频道系统权限，可一步指定 parentId/permType/displayMode/layout）；rename_channel：重命名频道。首次启用建议先用 save_layout / patch_layout / apply_document 保存布局，再 set_mode(displayMode=workbench)，避免成员看到空白工作台。save_layout 全量保存；patch_layout 按 steps 原子执行 grid.update/settings.update/panel.add/panel.update/panel.remove/panel.reorder/layout.auto_arrange/layout.sort_mobile_by_desktop；apply_document 导入导出文档或内置预设并可用 bindings 绑定面板资源（例如 surface=iform 绑定 channel_app_manage 返回的 instanceId）。三者均需 expectedRevision（CAS，冲突返回 details.currentLayoutRevision），dryRun 只返回预览不写库。presentation：GM 实时显隐、聚焦、清除聚焦与重置。", []string{"workbench:write"}, true, true, false, mcpWorkbenchEdit, mcpWorkbenchEditSchema),
	}
}
