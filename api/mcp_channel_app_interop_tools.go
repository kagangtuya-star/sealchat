package api

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"sealchat/pkg/channelapp"
	"sealchat/service"
)

// Runtime app interop for MCP. The caller is the authenticated MCP actor's
// real user: no External Token, no fake connection, online state or
// selected character. Target apps see a delegated execution whose
// caller.type is "mcp"; capabilities that need a live browser session
// return USER_CONTEXT_REQUIRED from the runtime. Each operation checks both
// the token scopes and the user's own world/channel permissions.

type mcpChannelAppInteropInput struct {
	Operation        string  `json:"operation"`
	WorldID          string  `json:"worldId"`
	AppID            string  `json:"appId,omitempty"`
	InstanceID       string  `json:"instanceId,omitempty"`
	ChannelID        string  `json:"channelId,omitempty" jsonschema:"世界级目标实例的执行频道（可选）；频道实例始终使用其所属频道"`
	Scope            string  `json:"scope,omitempty" jsonschema:"world | channel，仅用于缩小解析候选"`
	Binding          string  `json:"binding,omitempty" jsonschema:"绑定别名；需同时提供 sourceInstanceId"`
	SourceInstanceID string  `json:"sourceInstanceId,omitempty" jsonschema:"绑定所属的来源应用实例"`
	Method           string  `json:"method,omitempty"`
	Params           any     `json:"params,omitempty" jsonschema:"目标方法参数（任意 JSON）"`
	RequestID        string  `json:"requestId,omitempty" jsonschema:"写操作幂等键（1-128 个 [A-Za-z0-9._:-]）"`
	Key              string  `json:"key,omitempty"`
	Prefix           string  `json:"prefix,omitempty"`
	Cursor           string  `json:"cursor,omitempty"`
	Limit            int     `json:"limit,omitempty"`
	Value            any     `json:"value,omitempty" jsonschema:"写入值（任意 JSON，null 不允许）"`
	IfRevision       *uint64 `json:"ifRevision,omitempty" jsonschema:"条件写入：0 表示仅在不存在时创建"`
	Alias            string  `json:"alias,omitempty"`
	Level            string  `json:"level,omitempty" jsonschema:"personal（默认） | instance"`
}

const mcpInteropTarget = "appId instanceId channelId scope binding sourceInstanceId"

var mcpChannelAppInteropReadBranches = []mcpOperationBranch{
	{"list", "appId sourceInstanceId", "worldId"},
	{"resolve", mcpInteropTarget, "worldId"},
	{"describe", mcpInteropTarget, "worldId"},
	{"call", mcpInteropTarget + " params", "worldId method"},
	{"storage_get", mcpInteropTarget, "worldId key"},
	{"storage_list", mcpInteropTarget + " cursor limit", "worldId prefix"},
	{"binding_list", "", "worldId sourceInstanceId"},
}

var mcpChannelAppInteropWriteBranches = []mcpOperationBranch{
	{"call", mcpInteropTarget + " params requestId", "worldId method"},
	{"storage_set", mcpInteropTarget + " requestId", "worldId key value ifRevision"},
	{"storage_delete", mcpInteropTarget + " requestId", "worldId key ifRevision"},
	{"binding_set", "appId instanceId level", "worldId sourceInstanceId alias"},
	{"binding_delete", "level", "worldId sourceInstanceId alias"},
}

func mcpInteropCaller(a *service.MCPActor, in mcpChannelAppInteropInput) *service.ChannelAppInteropCaller {
	return &service.ChannelAppInteropCaller{
		Type: service.ChannelAppInteropCallerMCP, Origin: "mcp", UserID: a.User.ID, WorldID: strings.TrimSpace(in.WorldID),
		BindingSourceID: strings.TrimSpace(in.SourceInstanceID),
		Scopes: &service.ChannelAppInteropScopes{
			InvokeRead: a.Allows("channel_app:invoke:read"), InvokeWrite: a.Allows("channel_app:invoke:write"),
			StorageRead: a.Allows("channel_app:storage:read"), StorageWrite: a.Allows("channel_app:storage:write"),
		},
	}
}

func mcpInteropTargetOf(in mcpChannelAppInteropInput) service.ChannelAppInteropTarget {
	return service.ChannelAppInteropTarget{
		AppID: strings.TrimSpace(in.AppID), InstanceID: strings.TrimSpace(in.InstanceID), ChannelID: strings.TrimSpace(in.ChannelID),
		Scope: strings.TrimSpace(in.Scope), Binding: strings.TrimSpace(in.Binding),
	}
}

// mcpInteropError keeps the runtime's structured error code and details;
// missing token scopes become the standard insufficient_scope result.
func mcpInteropError(err error) error {
	if err == nil {
		return nil
	}
	var scopeErr *service.ChannelAppInteropScopeError
	if errors.As(err, &scopeErr) {
		return &mcpScopeRequiredError{scopes: []string{scopeErr.Scope}}
	}
	typed := channelapp.AsError(err)
	if typed.Code == channelapp.CodeInternal {
		return mcpFailure(channelapp.CodeInternal, "internal error")
	}
	details := map[string]any{}
	switch value := typed.Details.(type) {
	case map[string]any:
		details = value
	case nil:
	default:
		details["value"] = value
	}
	return mcpFailureWithDetails(typed.Code, typed.Message, details)
}

func mcpChannelAppInteropRun(ctx context.Context, a *service.MCPActor, in mcpChannelAppInteropInput, write bool) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, channelAppInteropTimeout())
	defer cancel()
	caller := mcpInteropCaller(a, in)
	token, _ := ctx.Value(mcpCredentialContextKey{}).(string)
	resource, _ := ctx.Value(mcpResourceContextKey{}).(string)
	caller.Check = func() error {
		if ctx.Err() != nil {
			return channelapp.NewError(channelapp.CodeSessionExpired, "MCP request ended")
		}
		current, err := service.AuthenticateMCPCredential(token, mcpConfigSnapshot().MCP, resource)
		if err != nil || current.User.ID != a.User.ID || current.CredentialID != a.CredentialID || !current.Allows(a.Scopes...) {
			return channelapp.NewError(channelapp.CodePermissionDenied, "MCP authorization changed")
		}
		return nil
	}
	target := mcpInteropTargetOf(in)
	args := service.ChannelAppInteropArgs{
		Target: target, AppID: strings.TrimSpace(in.AppID), Method: strings.TrimSpace(in.Method), RequestID: strings.TrimSpace(in.RequestID),
		Key: in.Key, Prefix: in.Prefix, Cursor: in.Cursor, Limit: in.Limit, Alias: strings.TrimSpace(in.Alias), Level: strings.TrimSpace(in.Level),
	}
	if in.Params != nil {
		args.Params, _ = json.Marshal(in.Params)
	}
	if in.Value != nil {
		args.Value, _ = json.Marshal(in.Value)
	}
	if in.IfRevision != nil {
		args.IfRevision, _ = json.Marshal(*in.IfRevision)
	}
	var op string
	switch in.Operation {
	case "list":
		op = channelapp.OpAppsList
	case "resolve":
		op = channelapp.OpAppsResolve
	case "describe":
		op = channelapp.OpAppsDescribe
	case "call":
		op = channelapp.OpAppsCall
		if !write {
			// The read tool never runs a write export, even with a write token.
			caller.Scopes.InvokeWrite = false
			args.RequestID = ""
		}
	case "storage_get":
		op = channelapp.OpAppsStorageGet
	case "storage_list":
		op = channelapp.OpAppsStorageList
	case "storage_set":
		op = channelapp.OpAppsStorageSet
		if in.Value == nil {
			return nil, mcpFailure("invalid_argument", "value 必填")
		}
	case "storage_delete":
		op = channelapp.OpAppsStorageDelete
	case "binding_list":
		op = channelapp.OpAppsBindingList
	case "binding_set":
		op = channelapp.OpAppsBindingSet
	case "binding_delete":
		op = channelapp.OpAppsBindingDelete
	default:
		return nil, mcpFailure("invalid_argument", "未知 operation")
	}
	if !write && (op == channelapp.OpAppsBindingSet || op == channelapp.OpAppsBindingDelete ||
		op == channelapp.OpAppsStorageSet || op == channelapp.OpAppsStorageDelete) {
		return nil, mcpFailure("forbidden", "只读工具不能执行写操作")
	}
	if !write && (op == channelapp.OpAppsStorageGet || op == channelapp.OpAppsStorageList) {
		caller.Scopes.StorageWrite = false
	}
	raw, err := service.ExecuteChannelAppInteropOp(ctx, caller, op, args)
	if err != nil {
		return nil, mcpInteropError(err)
	}
	var result any
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, mcpFailure(channelapp.CodeInternal, "internal error")
	}
	if in.Operation == "call" {
		return map[string]any{"result": result}, nil
	}
	if result == nil {
		return map[string]any{"item": nil}, nil
	}
	if items, ok := result.([]any); ok {
		return map[string]any{"items": items}, nil
	}
	return result, nil
}

func mcpChannelAppInteropRead(ctx context.Context, a *service.MCPActor, in mcpChannelAppInteropInput) (any, error) {
	return mcpChannelAppInteropRun(ctx, a, in, false)
}

func mcpChannelAppInteropWrite(ctx context.Context, a *service.MCPActor, in mcpChannelAppInteropInput) (any, error) {
	return mcpChannelAppInteropRun(ctx, a, in, true)
}

func mcpChannelAppInteropTools() []mcpToolSpec {
	return []mcpToolSpec{
		mcpSpec("channel_app_interop_read", "同世界频道应用互操作（只读）。以凭据所属真实用户身份运行，不使用应用 External Token，不伪造前台连接。list：世界内应用、互操作 apiVersion、导出与对当前用户可见的实例；resolve：按 appId / instanceId / 绑定解析唯一实例，多实例返回 APP_AMBIGUOUS 与候选；describe：目标实例的导出（RPC 访问级别与 schema、Storage 前缀、事件）；call：仅调用 access=read 的导出方法（目标以 readOnly 委托执行运行，ctx.caller.type=mcp）；storage_get / storage_list：只读访问目标导出的 Storage 前缀（另需 channel_app:storage:read）；binding_list：列出 sourceInstanceId 的个人与实例级绑定。错误返回运行期错误码（如 APP_AMBIGUOUS、APP_METHOD_NOT_EXPORTED、APP_STORAGE_DENIED）与 details。", []string{"channel_app:invoke:read"}, false, false, true, mcpChannelAppInteropRead, mcpOperationSchema(mcpChannelAppInteropReadBranches)),
		mcpSpec("channel_app_interop_write", "同世界频道应用互操作（写入）。call：调用目标导出方法（含 access=write，需 channel_app:invoke:write，可选 requestId 幂等；超时返回 RESULT_UNKNOWN，不会自动重试）；storage_set / storage_delete：条件写入目标导出的 readwrite Storage 前缀（需 channel_app:storage:write，ifRevision 必填，0 表示仅创建）；binding_set / binding_delete：管理 sourceInstanceId 的个人绑定，或在具备实例管理权限时管理实例级绑定。写入需要用户在执行频道的发言权限或世界成员写权限。", []string{"channel_app:invoke:write"}, true, true, false, mcpChannelAppInteropWrite, mcpOperationSchema(mcpChannelAppInteropWriteBranches)),
	}
}
