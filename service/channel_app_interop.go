package service

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"sealchat/model"
	"sealchat/pkg/channelapp"
	"sealchat/pm"
	"sealchat/utils"
)

// App Interop: a real user, through app A (or an MCP credential), asks app
// B to perform an operation B explicitly exports. This file is the single
// service entry used by the frontend bridge, the Goja host, MCP and the
// CLI. It resolves targets, intersects every authorization layer and runs
// delegated executions on B's existing runtime; transports only supply a
// trusted caller.
//
// Authorization of every operation is the intersection of:
//  1. the real user's access to the target instance (and, for writes, the
//     right to act in the target channel / world);
//  2. the source app's approved import (app callers) or the MCP scopes;
//  3. the target app's approved export;
//  4. the target app's own business checks (ctx.executionUser);
//  5. the target instance's own approved backend capabilities;
//  6. read-only enforcement for read exports (runtime READ_ONLY).

const (
	ChannelAppInteropCallerApp = "app"
	ChannelAppInteropCallerMCP = "mcp"

	ChannelAppInteropBindingPersonal = "personal"
	ChannelAppInteropBindingInstance = "instance"

	channelAppInteropMaxCandidates  = 20
	channelAppInteropListDefault    = 50
	channelAppInteropListMax        = 100
	channelAppInteropEventPayload   = 16 * 1024
	channelAppInteropIdemTTL        = 10 * time.Minute
	channelAppInteropIdemMaxEntries = 4096
)

var (
	channelAppInteropAliasPattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	channelAppInteropRequestIDPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)
)

// ChannelAppInteropScopes are the MCP scopes of an MCP caller.
type ChannelAppInteropScopes struct {
	InvokeRead, InvokeWrite, StorageRead, StorageWrite bool
}

// ChannelAppInteropCaller is built by a transport from authenticated state
// only: never from request payloads.
type ChannelAppInteropCaller struct {
	Type      string
	Origin    string // frontend | backend | mcp (audit)
	UserID    string
	WorldID   string
	ChannelID string // trusted execution channel; "" when the caller has none
	// Source is the calling app instance (app callers only).
	Source *ResolvedChannelApp
	// BindingSourceID selects whose bindings an MCP caller uses/manages.
	BindingSourceID string
	// Delegated marks a caller that is itself a delegated execution.
	Delegated bool
	Scopes    *ChannelAppInteropScopes
	// Check re-validates the originating credential (session, execution,
	// connection, MCP actor). It runs before every target host operation.
	Check func() error
}

// ChannelAppInteropTarget selects a target. WorldID always comes from the
// caller; there is no way to name another world.
type ChannelAppInteropTarget struct {
	AppID      string `json:"appId,omitempty"`
	InstanceID string `json:"instanceId,omitempty"`
	ChannelID  string `json:"channelId,omitempty"`
	Scope      string `json:"scope,omitempty"`
	Binding    string `json:"binding,omitempty"`
}

// ChannelAppInteropScopeError asks the MCP layer for an extra scope.
type ChannelAppInteropScopeError struct{ Scope string }

func (e *ChannelAppInteropScopeError) Error() string { return "scope required: " + e.Scope }

type ChannelAppInteropCandidate struct {
	AppID      string  `json:"appId"`
	InstanceID string  `json:"instanceId"`
	Name       string  `json:"name"`
	Scope      string  `json:"scope"`
	ChannelID  *string `json:"channelId"`
}

// ChannelAppInteropHandle is the resolved target reference returned to SDKs.
type ChannelAppInteropHandle struct {
	ChannelAppInteropCandidate
	APIVersion *string `json:"apiVersion"`
	Version    string  `json:"version,omitempty"`
	ResolvedBy string  `json:"resolvedBy"`
}

func interopErr(code, format string, args ...any) *channelapp.Error {
	return channelapp.NewError(code, format, args...)
}

func interopErrDetails(code, message string, details map[string]any) *channelapp.Error {
	return &channelapp.Error{Code: code, Message: message, Details: details}
}

func interopCandidate(appID string, instance *model.ChannelIFormModel) ChannelAppInteropCandidate {
	name := strings.TrimSpace(instance.Name)
	if name == "" {
		name = appID
	}
	channelID := ""
	if instance.AppScope == model.ChannelAppScopeChannel {
		channelID = instance.ChannelID
	}
	return ChannelAppInteropCandidate{AppID: appID, InstanceID: instance.ID, Name: name, Scope: instance.AppScope, ChannelID: optionalString(channelID)}
}

// ---- caller validation ----

func (c *ChannelAppInteropCaller) callerKey() string {
	parts := []string{c.Type, c.UserID, c.WorldID, c.ChannelID}
	if c.Type == ChannelAppInteropCallerApp && c.Source != nil {
		parts = append(parts, c.Source.Instance.ID, c.Source.Generation)
	}
	data, _ := json.Marshal(parts)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Concurrent host calls share this snapshot. Revalidate it without mutating it.
func (c *ChannelAppInteropCaller) validate() error {
	if c == nil || c.UserID == "" {
		return interopErr(channelapp.CodeUserContextRequired, "app interop requires a real user")
	}
	if c.Delegated {
		return interopErr(channelapp.CodeCallDepthExceeded, "a delegated execution cannot call another app")
	}
	if c.Type != ChannelAppInteropCallerApp && c.Type != ChannelAppInteropCallerMCP {
		return interopErr(channelapp.CodeInvalidParams, "unknown caller")
	}
	if c.WorldID == "" || requireActiveWorld(c.WorldID) != nil {
		return interopErr(channelapp.CodeContextChanged, "world is not available")
	}
	if !IsWorldMember(c.WorldID, c.UserID) && !pm.CanWithSystemRole(c.UserID, pm.PermModAdmin) {
		return interopErr(channelapp.CodePermissionDenied, "world access denied")
	}
	if c.ChannelID != "" {
		channel, err := model.ChannelGet(c.ChannelID)
		if err != nil || channel == nil || channel.WorldID != c.WorldID || channel.Status != model.ChannelStatusActive {
			return interopErr(channelapp.CodeContextChanged, "channel is not available")
		}
		if !CanReadChannelByUserId(c.UserID, c.ChannelID) {
			return interopErr(channelapp.CodePermissionDenied, "channel access denied")
		}
	}
	if c.Type == ChannelAppInteropCallerApp {
		if c.Source == nil {
			return interopErr(channelapp.CodeContextChanged, "source app is not available")
		}
		current, err := ResolveChannelAppInstance(c.Source.Instance.ID)
		if err != nil || current == nil || !current.WorldApp.Enabled || current.Generation != c.Source.Generation || current.Instance.WorldID != c.WorldID {
			return interopErr(channelapp.CodeContextChanged, "source app changed")
		}
		if current.Instance.AppScope == model.ChannelAppScopeChannel && current.Instance.ChannelID != c.ChannelID {
			return interopErr(channelapp.CodeContextChanged, "source channel changed")
		}
	}
	if c.Check != nil {
		if err := c.Check(); err != nil {
			return channelapp.AsError(err)
		}
	}
	return nil
}

func interopHasCapability(resolved *ResolvedChannelApp, capability string) bool {
	return resolved != nil && stringSetContains(resolved.Approved, capability) && stringSetContains(channelAppInteropCapabilities(resolved.Manifest), capability)
}

func interopImport(source *ResolvedChannelApp, appID string) (ChannelAppInteropImport, bool) {
	if source == nil || source.Manifest.Interop == nil {
		return ChannelAppInteropImport{}, false
	}
	item, ok := source.Manifest.Interop.Imports[appID]
	return item, ok
}

func interopExports(resolved *ResolvedChannelApp) ChannelAppInteropExports {
	if resolved == nil || resolved.Manifest.Interop == nil || resolved.Manifest.Interop.Exports == nil {
		return ChannelAppInteropExports{}
	}
	return *resolved.Manifest.Interop.Exports
}

func interopAPIVersion(resolved *ResolvedChannelApp) string {
	if resolved == nil || resolved.Manifest.Interop == nil {
		return ""
	}
	return resolved.Manifest.Interop.APIVersion
}

// ---- resolution ----

type interopResolution struct {
	Caller        *ChannelAppInteropCaller
	Target        *ResolvedChannelApp
	ExecChannelID string
	ResolvedBy    string
}

func interopWorldApp(c *ChannelAppInteropCaller, appID string) (*model.WorldChannelAppModel, error) {
	if !channelAppIDPattern.MatchString(appID) {
		return nil, interopErr(channelapp.CodeInvalidParams, "invalid appId")
	}
	var required bool
	if c.Type == ChannelAppInteropCallerApp {
		item, ok := interopImport(c.Source, appID)
		if !ok {
			return nil, interopErrDetails(channelapp.CodeCapabilityDenied, "the calling app does not import this app", map[string]any{"appId": appID})
		}
		required = item.Required
	}
	root, err := model.WorldChannelAppGetByAppID(c.WorldID, appID)
	if err != nil {
		return nil, interopErr(channelapp.CodeInternal, "app lookup failed")
	}
	if root == nil {
		if c.Type == ChannelAppInteropCallerApp {
			return nil, interopErrDetails(channelapp.CodeAppDependencyMissing, "the imported app is not installed in this world", map[string]any{"appId": appID, "required": required})
		}
		return nil, interopErrDetails(channelapp.CodeAppNotFound, "no accessible app with this appId", map[string]any{"appId": appID})
	}
	if !root.Enabled {
		return nil, interopErrDetails(channelapp.CodeAppDisabled, "the app is disabled", map[string]any{"appId": appID})
	}
	return root, nil
}

func interopInstanceAccessible(userID string, instance *model.ChannelIFormModel) bool {
	if instance.AppScope == model.ChannelAppScopeWorld {
		return true // world membership was checked by validate
	}
	return CanReadChannelByUserId(userID, instance.ChannelID)
}

func interopCandidates(c *ChannelAppInteropCaller, root *model.WorldChannelAppModel, target ChannelAppInteropTarget) ([]*model.ChannelIFormModel, error) {
	instances, err := model.ChannelAppInstanceList(root.ID)
	if err != nil {
		return nil, interopErr(channelapp.CodeInternal, "instance lookup failed")
	}
	result := []*model.ChannelIFormModel{}
	readable := map[string]bool{}
	for _, instance := range instances {
		if instance.WorldID != c.WorldID {
			continue
		}
		if target.Scope != "" && instance.AppScope != target.Scope {
			continue
		}
		if target.ChannelID != "" && instance.AppScope == model.ChannelAppScopeChannel && instance.ChannelID != target.ChannelID {
			continue
		}
		if instance.AppScope == model.ChannelAppScopeChannel {
			if _, ok := readable[instance.ChannelID]; !ok {
				readable[instance.ChannelID] = CanReadChannelByUserId(c.UserID, instance.ChannelID)
			}
			if !readable[instance.ChannelID] {
				continue
			}
		}
		result = append(result, instance)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result, nil
}

func interopBindingSourceID(c *ChannelAppInteropCaller) string {
	if c.Type == ChannelAppInteropCallerApp && c.Source != nil {
		return c.Source.Instance.ID
	}
	return c.BindingSourceID
}

// resolveChannelAppInterop applies: explicit instanceId > personal binding
// > instance binding > the single accessible instance > APP_AMBIGUOUS.
func resolveChannelAppInterop(c *ChannelAppInteropCaller, target ChannelAppInteropTarget) (*interopResolution, error) {
	if err := c.validate(); err != nil {
		return nil, err
	}
	target.AppID, target.InstanceID = strings.TrimSpace(target.AppID), strings.TrimSpace(target.InstanceID)
	target.ChannelID, target.Binding = strings.TrimSpace(target.ChannelID), strings.TrimSpace(target.Binding)
	if target.Scope != "" && target.Scope != model.ChannelAppScopeWorld && target.Scope != model.ChannelAppScopeChannel {
		return nil, interopErr(channelapp.CodeInvalidParams, "scope must be world or channel")
	}
	for _, value := range []string{target.AppID, target.InstanceID, target.ChannelID, target.Binding} {
		if len(value) > 100 {
			return nil, interopErr(channelapp.CodeInvalidParams, "target field too long")
		}
	}
	resolvedBy := "instance"
	if target.InstanceID == "" && target.Binding != "" {
		binding, level, err := interopLookupBinding(c, target.Binding)
		if err != nil {
			return nil, err
		}
		if binding != nil {
			if target.AppID != "" && binding.TargetAppID != target.AppID {
				return nil, interopErrDetails(channelapp.CodeInstanceMismatch, "the binding points to another app", map[string]any{"binding": target.Binding, "appId": binding.TargetAppID})
			}
			target.AppID, target.InstanceID, resolvedBy = binding.TargetAppID, binding.TargetInstanceID, "binding:"+level
			if err := interopBindingFresh(c, binding); err != nil {
				return nil, err
			}
		} else if target.AppID == "" {
			return nil, interopErrDetails(channelapp.CodeAppNotFound, "no binding with this alias", map[string]any{"binding": target.Binding})
		}
	}
	if target.InstanceID != "" {
		instance, err := model.ChannelAppInstanceGet(target.InstanceID)
		if err != nil {
			return nil, interopErr(channelapp.CodeInternal, "instance lookup failed")
		}
		if instance == nil || instance.WorldID != c.WorldID || instance.WorldAppID == "" || !interopInstanceAccessible(c.UserID, instance) {
			return nil, interopErrDetails(channelapp.CodeInstanceNotFound, "instance not found", map[string]any{"instanceId": target.InstanceID})
		}
		root, err := model.WorldChannelAppGetByID(instance.WorldAppID)
		if err != nil || root == nil {
			return nil, interopErrDetails(channelapp.CodeInstanceNotFound, "instance not found", map[string]any{"instanceId": target.InstanceID})
		}
		if target.AppID != "" && root.AppID != target.AppID {
			return nil, interopErrDetails(channelapp.CodeInstanceMismatch, "the instance belongs to another app", map[string]any{"instanceId": target.InstanceID, "appId": target.AppID})
		}
		if _, err := interopWorldApp(c, root.AppID); err != nil {
			return nil, err
		}
		if (target.Scope != "" && instance.AppScope != target.Scope) || (target.ChannelID != "" && instance.AppScope == model.ChannelAppScopeChannel && instance.ChannelID != target.ChannelID) {
			return nil, interopErrDetails(channelapp.CodeInstanceMismatch, "the instance does not match the requested scope or channel", map[string]any{"instanceId": target.InstanceID})
		}
		return finishChannelAppInteropResolution(c, target, instance, root, resolvedBy)
	}
	if target.AppID == "" {
		return nil, interopErr(channelapp.CodeInvalidParams, "appId, instanceId or binding is required")
	}
	root, err := interopWorldApp(c, target.AppID)
	if err != nil {
		return nil, err
	}
	candidates, err := interopCandidates(c, root, target)
	if err != nil {
		return nil, err
	}
	switch len(candidates) {
	case 0:
		return nil, interopErrDetails(channelapp.CodeAppNotFound, "no accessible instance of this app", map[string]any{"appId": target.AppID})
	case 1:
		return finishChannelAppInteropResolution(c, target, candidates[0], root, "unique")
	}
	items := []ChannelAppInteropCandidate{}
	for _, candidate := range candidates {
		if len(items) >= channelAppInteropMaxCandidates {
			break
		}
		items = append(items, interopCandidate(root.AppID, candidate))
	}
	return nil, interopErrDetails(channelapp.CodeAppAmbiguous, "multiple accessible instances found; pass instanceId or use a binding",
		map[string]any{"appId": target.AppID, "candidates": items, "total": len(candidates)})
}

func finishChannelAppInteropResolution(c *ChannelAppInteropCaller, target ChannelAppInteropTarget, instance *model.ChannelIFormModel, root *model.WorldChannelAppModel, resolvedBy string) (*interopResolution, error) {
	resolved, err := resolveChannelAppWithRoot(instance, root)
	if err != nil {
		return nil, interopErrDetails(channelapp.CodeAppNotReady, "the app code is not available", map[string]any{"appId": root.AppID})
	}
	if c.Type == ChannelAppInteropCallerApp {
		if c.Source.WorldApp.AppID == root.AppID {
			return nil, interopErr(channelapp.CodeCallCycleDetected, "an app cannot call itself through interop")
		}
		item, _ := interopImport(c.Source, root.AppID)
		if !ChannelAppInteropVersionSatisfies(item.APIVersion, interopAPIVersion(resolved)) {
			return nil, interopErrDetails(channelapp.CodeAppVersionIncompatible, "the installed app does not satisfy the imported apiVersion",
				map[string]any{"appId": root.AppID, "required": item.APIVersion, "available": interopAPIVersion(resolved)})
		}
	}
	execChannel := c.ChannelID
	if instance.AppScope == model.ChannelAppScopeChannel {
		execChannel = instance.ChannelID
	} else if target.ChannelID != "" {
		channel, err := model.ChannelGet(target.ChannelID)
		if err != nil || channel == nil || channel.WorldID != c.WorldID || channel.Status != model.ChannelStatusActive || !CanReadChannelByUserId(c.UserID, target.ChannelID) {
			return nil, interopErr(channelapp.CodePermissionDenied, "channel access denied")
		}
		execChannel = target.ChannelID
	}
	return &interopResolution{Caller: c, Target: resolved, ExecChannelID: execChannel, ResolvedBy: resolvedBy}, nil
}

func (r *interopResolution) handle() *ChannelAppInteropHandle {
	return &ChannelAppInteropHandle{
		ChannelAppInteropCandidate: interopCandidate(r.Target.WorldApp.AppID, r.Target.Instance),
		APIVersion:                 optionalString(interopAPIVersion(r.Target)),
		Version:                    r.Target.Manifest.Version,
		ResolvedBy:                 r.ResolvedBy,
	}
}

// interopUserPermissions is the user's permission snapshot in the target
// execution channel; world instances without a channel only get the world
// role.
func interopUserPermissions(target *ResolvedChannelApp, userID, channelID string) (*channelapp.UserPermissions, error) {
	if channelID != "" {
		return channelAppUserPermissions(target, userID, channelID)
	}
	if target.Instance.AppScope != model.ChannelAppScopeWorld {
		return nil, interopErr(channelapp.CodeChannelContextRequired, "channel required")
	}
	var member model.WorldMemberModel
	if err := model.GetDB().Select("role").Where("world_id = ? AND user_id = ?", target.Instance.WorldID, userID).Limit(1).Find(&member).Error; err != nil {
		return nil, interopErr(channelapp.CodeInternal, "membership lookup failed")
	}
	admin := pm.CanWithSystemRole(userID, pm.PermModAdmin)
	if member.Role == "" && !admin {
		return nil, interopErr(channelapp.CodePermissionDenied, "world access denied")
	}
	return &channelapp.UserPermissions{
		WorldRole:      member.Role,
		CanManageWorld: member.Role == model.WorldRoleOwner || member.Role == model.WorldRoleAdmin || admin,
	}, nil
}

// interopRequireUser checks the user side of the intersection: read access
// to the target, and for writes the right to act where the target runs.
func (r *interopResolution) interopRequireUser(write bool) (*channelapp.UserPermissions, error) {
	perms, err := interopUserPermissions(r.Target, r.Caller.UserID, r.ExecChannelID)
	if err != nil {
		if typed := channelapp.AsError(err); typed.Code == channelapp.CodeContextChanged {
			return nil, interopErr(channelapp.CodePermissionDenied, "target channel is not available")
		}
		return nil, err
	}
	if write {
		allowed := perms.CanSendMessage
		if r.ExecChannelID == "" {
			allowed = perms.WorldRole == model.WorldRoleOwner || perms.WorldRole == model.WorldRoleAdmin || perms.WorldRole == model.WorldRoleMember || perms.CanManageWorld
		}
		if !allowed {
			return nil, interopErr(channelapp.CodePermissionDenied, "the user cannot modify data here")
		}
	}
	return perms, nil
}

// ---- RPC ----

func (r *interopResolution) authorizeRPC(method string) (ChannelAppInteropRPCExport, error) {
	export, ok := interopExports(r.Target).RPC[method]
	if !channelAppInteropMethodPattern.MatchString(method) || !ok {
		return export, interopErrDetails(channelapp.CodeAppMethodNotExported, "the method is not exported", map[string]any{"appId": r.Target.WorldApp.AppID, "method": method})
	}
	kind := "rpc.read"
	if export.Access == ChannelAppInteropAccessWrite {
		kind = "rpc.write"
	}
	if capability := ChannelAppInteropExportCapability(kind, method); !interopHasCapability(r.Target, capability) {
		return export, interopErrDetails(channelapp.CodeCapabilityDenied, "the target app's export is not approved", map[string]any{"side": "target", "capability": capability})
	}
	c := r.Caller
	if c.Type == ChannelAppInteropCallerApp {
		capability := ChannelAppInteropImportCapability(r.Target.WorldApp.AppID, "rpc", method)
		if !interopHasCapability(c.Source, capability) {
			return export, interopErrDetails(channelapp.CodeCapabilityDenied, "the calling app's import is not approved", map[string]any{"side": "source", "capability": capability})
		}
	} else if export.Access == ChannelAppInteropAccessWrite && (c.Scopes == nil || !c.Scopes.InvokeWrite) {
		return export, &ChannelAppInteropScopeError{Scope: "channel_app:invoke:write"}
	} else if c.Scopes == nil || (!c.Scopes.InvokeRead && !c.Scopes.InvokeWrite) {
		return export, &ChannelAppInteropScopeError{Scope: "channel_app:invoke:read"}
	}
	return export, nil
}

// delegation registry: one record per delegated invocation, checked by the
// target host before every operation and removed when the call returns.
type channelAppDelegation struct {
	userID     string
	instanceID string
	generation string
	check      func() error
}

var channelAppDelegations = struct {
	sync.Mutex
	items map[string]*channelAppDelegation
}{items: map[string]*channelAppDelegation{}}

func checkChannelAppDelegation(info channelapp.ExecutionInfo, instanceID, generation string) error {
	channelAppDelegations.Lock()
	record := channelAppDelegations.items[info.Lease]
	channelAppDelegations.Unlock()
	if record == nil || record.userID != info.UserID || record.instanceID != instanceID || record.generation != generation {
		return interopErr(channelapp.CodeSessionExpired, "the delegation has ended")
	}
	if err := record.check(); err != nil {
		return channelapp.AsError(err)
	}
	return nil
}

// InvokeChannelAppInterop runs an exported RPC of the target app as a
// delegated execution of the caller's user.
func InvokeChannelAppInterop(ctx context.Context, c *ChannelAppInteropCaller, target ChannelAppInteropTarget, method string, params json.RawMessage, requestID string) (result json.RawMessage, err error) {
	started := time.Now()
	var res *interopResolution
	defer func() { interopAudit(c, res, "call", method, requestID, started, err) }()
	if requestID != "" && !channelAppInteropRequestIDPattern.MatchString(requestID) {
		return nil, interopErr(channelapp.CodeInvalidParams, "invalid requestId")
	}
	res, err = resolveChannelAppInterop(c, target)
	if err != nil {
		return nil, err
	}
	export, err := res.authorizeRPC(method)
	if err != nil {
		return nil, err
	}
	write := export.Access == ChannelAppInteropAccessWrite
	perms, err := res.interopRequireUser(write)
	if err != nil {
		return nil, err
	}
	if err := channelAppInvocable(res.Target); err != nil {
		typed := channelapp.AsError(err)
		return nil, interopErrDetails(channelapp.CodeAppNotReady, "the target app backend is not ready", map[string]any{"appId": res.Target.WorldApp.AppID, "reason": typed.Code})
	}
	limits := ChannelAppRuntimeLimits()
	params = json.RawMessage(strings.TrimSpace(string(params)))
	if len(params) == 0 {
		params = json.RawMessage("null")
	}
	if len(params) > limits.MaxPayloadBytes {
		return nil, interopErr(channelapp.CodePayloadTooLarge, "params exceed %d bytes", limits.MaxPayloadBytes)
	}
	var decoded any
	if err := json.Unmarshal(params, &decoded); err != nil {
		return nil, interopErr(channelapp.CodeInvalidParams, "params must be JSON")
	}
	if schema, _ := compileChannelAppInteropSchema(export.InputSchema); schema != nil {
		if err := schema.Validate(decoded); err != nil {
			return nil, interopErrDetails(channelapp.CodeInvalidParams, "params do not match inputSchema", map[string]any{"reason": truncateUTF8(err.Error(), 300)})
		}
	}
	run := func() (json.RawMessage, error) {
		runtime, err := channelAppRuntimes.runtimeFor(res.Target, channelAppStartupActivation(res.Target))
		if err != nil {
			return nil, err
		}
		if !stringSetContains(runtime.Registrations().RPC, method) {
			return nil, interopErrDetails(channelapp.CodeAppMethodNotFound, "the target backend does not register this method", map[string]any{"method": method})
		}
		if !stringSetContains(ChannelAppBackendCapabilitiesFor(res.Target), "permissions.read") {
			perms = nil
		}
		lease := "dlg_" + utils.NewID()
		record := &channelAppDelegation{userID: c.UserID, instanceID: res.Target.Instance.ID, generation: res.Target.Generation, check: func() error {
			if ctx.Err() != nil {
				return interopErr(channelapp.CodeSessionExpired, "delegation cancelled")
			}
			if err := c.validate(); err != nil {
				return err
			}
			if _, err := res.authorizeRPC(method); err != nil {
				return interopErr(channelapp.CodeContextChanged, "interop authorization changed")
			}
			_, err := res.interopRequireUser(write)
			return err
		}}
		channelAppDelegations.Lock()
		channelAppDelegations.items[lease] = record
		channelAppDelegations.Unlock()
		defer func() {
			channelAppDelegations.Lock()
			delete(channelAppDelegations.items, lease)
			channelAppDelegations.Unlock()
		}()
		caller := &channelapp.Caller{Type: c.Type, ChannelID: c.ChannelID}
		if c.Type == ChannelAppInteropCallerApp {
			caller.AppID, caller.InstanceID = c.Source.WorldApp.AppID, c.Source.Instance.ID
		}
		raw, err := runtime.Invoke(ctx, channelapp.Invocation{
			Kind: channelapp.ExecutionDelegated, Target: channelapp.Target{Type: channelapp.TargetRPC, Name: method},
			UserID: c.UserID, Permissions: perms, ChannelID: res.ExecChannelID, Lease: lease, Input: params,
			Caller: caller, ReadOnly: !write, RequestID: requestID,
		})
		if err != nil {
			return nil, err
		}
		if err := record.check(); err != nil {
			return nil, err
		}
		if len(raw) > limits.MaxPayloadBytes {
			return nil, interopErr(channelapp.CodePayloadTooLarge, "result exceeds %d bytes", limits.MaxPayloadBytes)
		}
		if schema, _ := compileChannelAppInteropSchema(export.OutputSchema); schema != nil {
			var out any
			if len(raw) > 0 {
				_ = json.Unmarshal(raw, &out)
			}
			if err := schema.Validate(out); err != nil {
				return nil, interopErrDetails(channelapp.CodeAppError, "the result does not match outputSchema", map[string]any{"reason": truncateUTF8(err.Error(), 300)})
			}
		}
		if len(raw) == 0 {
			raw = json.RawMessage("null")
		}
		return raw, nil
	}
	if !write || requestID == "" {
		return run()
	}
	return interopIdempotent(ctx, interopIdemKey(c, res, "call", method, requestID), interopDigest(params), run)
}

// ---- idempotency ----

type interopIdemEntry struct {
	digest  string
	done    chan struct{}
	result  json.RawMessage
	err     *channelapp.Error
	unknown bool
	expires time.Time
}

var channelAppInteropIdem = struct {
	sync.Mutex
	items map[string]*interopIdemEntry
}{items: map[string]*interopIdemEntry{}}

func interopIdemKey(c *ChannelAppInteropCaller, res *interopResolution, op, name, requestID string) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{c.callerKey(), res.Target.Instance.ID, res.Target.Generation, res.ExecChannelID, op, name, requestID}, "\x00")))
	return hex.EncodeToString(sum[:])
}

func interopDigest(parts ...json.RawMessage) string {
	hash := sha256.New()
	for _, part := range parts {
		var buffer bytes.Buffer
		if err := json.Compact(&buffer, part); err == nil {
			hash.Write(buffer.Bytes())
		} else {
			hash.Write(part)
		}
		hash.Write([]byte{0})
	}
	return hex.EncodeToString(hash.Sum(nil))
}

// interopIdempotent keeps one outcome per requestId (scoped to user,
// caller, target instance, operation and method) for channelAppInteropIdemTTL
// in this process. A duplicate waits for the first attempt; a different
// payload is IDEMPOTENCY_CONFLICT; an attempt whose outcome is unknown
// (timeout or cancellation after it was queued) answers RESULT_UNKNOWN and
// is never re-executed automatically. Failures before the target executed
// (busy runtime) release the requestId.
func interopIdempotent(ctx context.Context, key, digest string, run func() (json.RawMessage, error)) (json.RawMessage, error) {
	now := time.Now()
	store := &channelAppInteropIdem
	store.Lock()
	if entry := store.items[key]; entry != nil && (entry.expires.IsZero() || entry.expires.After(now)) {
		store.Unlock()
		if entry.digest != digest {
			return nil, interopErr(channelapp.CodeIdempotencyConflict, "requestId was already used with different parameters")
		}
		select {
		case <-entry.done:
		case <-ctx.Done():
			return nil, interopErr(channelapp.CodeResultUnknown, "the first request with this requestId is still running")
		}
		if entry.unknown {
			return nil, interopErr(channelapp.CodeResultUnknown, "the outcome of this requestId is unknown; check the target state before retrying with a new requestId")
		}
		if entry.err != nil {
			return nil, entry.err
		}
		return entry.result, nil
	}
	if len(store.items) >= channelAppInteropIdemMaxEntries {
		for k, entry := range store.items {
			if !entry.expires.IsZero() && !entry.expires.After(now) {
				delete(store.items, k)
			}
		}
		if len(store.items) >= channelAppInteropIdemMaxEntries {
			store.Unlock()
			return nil, interopErr(channelapp.CodeRuntimeBusy, "too many pending idempotent requests")
		}
	}
	entry := &interopIdemEntry{digest: digest, done: make(chan struct{})}
	store.items[key] = entry
	store.Unlock()
	result, err := run()
	store.Lock()
	entry.expires = time.Now().Add(channelAppInteropIdemTTL)
	if err != nil {
		typed := channelapp.AsError(err)
		switch typed.Code {
		case channelapp.CodeRuntimeBusy, channelapp.CodeAppMethodNotFound, channelapp.CodeContextChanged:
			entry.err = typed
			delete(store.items, key)
		case channelapp.CodeTimeout, channelapp.CodeSessionExpired:
			entry.unknown = true
			err = interopErrDetails(channelapp.CodeResultUnknown, "the call did not finish; its outcome is unknown", map[string]any{"cause": typed.Code})
		default:
			entry.err = typed
		}
	} else {
		entry.result = result
	}
	close(entry.done)
	store.Unlock()
	return result, err
}

// ---- storage ----

func interopStorageReserved(key string) bool {
	return strings.HasPrefix(key, "scstate:") || strings.ContainsAny(key, "\x00\r\n")
}

// authorizeStorage returns nil when key (or, for list, the prefix) lies in
// an approved export prefix of the target and an approved import prefix of
// the source with sufficient access.
func (r *interopResolution) authorizeStorage(key string, write bool) error {
	denied := interopErrDetails(channelapp.CodeAppStorageDenied, "the key is outside the shared storage of this app", map[string]any{"appId": r.Target.WorldApp.AppID, "write": write})
	if key == "" || interopStorageReserved(key) {
		return denied
	}
	matched := false
	for _, rule := range interopExports(r.Target).Storage {
		if !strings.HasPrefix(key, rule.Prefix) || (write && rule.Access != ChannelAppInteropAccessReadWrite) {
			continue
		}
		kind := "storage.read"
		if write {
			kind = "storage.write"
		}
		if interopHasCapability(r.Target, ChannelAppInteropExportCapability(kind, rule.Prefix)) {
			matched = true
			break
		}
	}
	if !matched {
		return denied
	}
	c := r.Caller
	if c.Type == ChannelAppInteropCallerApp {
		item, _ := interopImport(c.Source, r.Target.WorldApp.AppID)
		matched = false
		for _, rule := range item.Storage {
			if !strings.HasPrefix(key, rule.Prefix) || (write && rule.Access != ChannelAppInteropAccessReadWrite) {
				continue
			}
			kind := "storage.read"
			if write {
				kind = "storage.write"
			}
			if interopHasCapability(c.Source, ChannelAppInteropImportCapability(r.Target.WorldApp.AppID, kind, rule.Prefix)) {
				matched = true
				break
			}
		}
		if !matched {
			return interopErrDetails(channelapp.CodeAppStorageDenied, "the calling app's storage import does not cover this key", map[string]any{"appId": r.Target.WorldApp.AppID, "write": write})
		}
	} else if write && (c.Scopes == nil || !c.Scopes.StorageWrite) {
		return &ChannelAppInteropScopeError{Scope: "channel_app:storage:write"}
	} else if c.Scopes == nil || (!c.Scopes.StorageRead && !c.Scopes.StorageWrite) {
		return &ChannelAppInteropScopeError{Scope: "channel_app:storage:read"}
	}
	_, err := r.interopRequireUser(write)
	return err
}

func interopStorageActor(c *ChannelAppInteropCaller) string { return c.UserID }

type ChannelAppInteropStorageList struct {
	Items  []model.ChannelIFormStorageItem `json:"items"`
	Cursor string                          `json:"cursor"`
	Seq    uint64                          `json:"seq"`
}

func GetChannelAppInteropStorage(ctx context.Context, c *ChannelAppInteropCaller, target ChannelAppInteropTarget, key string) (item *model.ChannelIFormStorageItem, err error) {
	started := time.Now()
	var res *interopResolution
	defer func() { interopAudit(c, res, "storage.get", "", "", started, err) }()
	key = strings.TrimSpace(key)
	if res, err = resolveChannelAppInterop(c, target); err != nil {
		return nil, err
	}
	if err = res.authorizeStorage(key, false); err != nil {
		return nil, err
	}
	item, err = model.ChannelExtensionStorageGetForOwner(res.Target.StorageOwner(), key)
	if err != nil {
		return nil, channelAppStorageError(err)
	}
	return item, nil
}

var channelAppInteropCursorKey = func() []byte {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		panic(err)
	}
	return key
}()

type interopCursor struct {
	Target string `json:"t"`
	Caller string `json:"c"`
	Prefix string `json:"p"`
	After  string `json:"a"`
}

func encodeInteropCursor(cursor interopCursor) string {
	payload, _ := json.Marshal(cursor)
	mac := hmac.New(sha256.New, channelAppInteropCursorKey)
	mac.Write(payload)
	return base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func decodeInteropCursor(value string) (interopCursor, bool) {
	var cursor interopCursor
	parts := strings.Split(value, ".")
	if len(parts) != 2 || len(value) > 1024 {
		return cursor, false
	}
	payload, err1 := base64.RawURLEncoding.DecodeString(parts[0])
	signature, err2 := base64.RawURLEncoding.DecodeString(parts[1])
	if err1 != nil || err2 != nil {
		return cursor, false
	}
	mac := hmac.New(sha256.New, channelAppInteropCursorKey)
	mac.Write(payload)
	if !hmac.Equal(signature, mac.Sum(nil)) || json.Unmarshal(payload, &cursor) != nil {
		return cursor, false
	}
	return cursor, true
}

// ListChannelAppInteropStorage lists keys under an authorized prefix. The
// namespace is read as one snapshot (at most 256 documents) and filtered in
// Go with an exact byte prefix, so SQL wildcards, collation and case cannot
// widen the match. The cursor is signed and bound to target, caller and
// prefix.
func ListChannelAppInteropStorage(ctx context.Context, c *ChannelAppInteropCaller, target ChannelAppInteropTarget, prefix, cursor string, limit int) (list *ChannelAppInteropStorageList, err error) {
	started := time.Now()
	var res *interopResolution
	defer func() { interopAudit(c, res, "storage.list", "", "", started, err) }()
	if res, err = resolveChannelAppInterop(c, target); err != nil {
		return nil, err
	}
	if len(prefix) > model.EmbedStorageKeyMax {
		return nil, interopErr(channelapp.CodeInvalidParams, "prefix too long")
	}
	if err = res.authorizeStorage(prefix, false); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = channelAppInteropListDefault
	}
	if limit > channelAppInteropListMax {
		limit = channelAppInteropListMax
	}
	after := ""
	if cursor != "" {
		decoded, ok := decodeInteropCursor(cursor)
		if !ok || decoded.Target != res.Target.Instance.ID || decoded.Caller != c.callerKey() || decoded.Prefix != prefix {
			return nil, interopErr(channelapp.CodeInvalidParams, "the cursor does not belong to this listing")
		}
		after = decoded.After
	}
	ns, items, err := model.ChannelExtensionStorageSnapshotForOwner(res.Target.StorageOwner())
	if err != nil {
		return nil, channelAppStorageError(err)
	}
	result := &ChannelAppInteropStorageList{Items: []model.ChannelIFormStorageItem{}, Seq: ns.Seq}
	for _, item := range items {
		if !strings.HasPrefix(item.Key, prefix) || item.Key <= after || interopStorageReserved(item.Key) {
			continue
		}
		if len(result.Items) == limit {
			result.Cursor = encodeInteropCursor(interopCursor{Target: res.Target.Instance.ID, Caller: c.callerKey(), Prefix: prefix, After: result.Items[len(result.Items)-1].Key})
			break
		}
		result.Items = append(result.Items, item)
	}
	sort.Slice(result.Items, func(i, j int) bool { return result.Items[i].Key < result.Items[j].Key })
	return result, nil
}

// interopFoldedKeyClash rejects writes whose key differs from an existing
// key only by case: on case-insensitive database collations they would hit
// the other (possibly unshared) document.
func interopFoldedKeyClash(owner model.ChannelExtensionStorageOwner, key string) error {
	_, items, err := model.ChannelExtensionStorageSnapshotForOwner(owner)
	if err != nil {
		return channelAppStorageError(err)
	}
	for _, item := range items {
		if item.Key != key && strings.EqualFold(item.Key, key) {
			return interopErr(channelapp.CodeAppStorageDenied, "the key collides with another key")
		}
	}
	return nil
}

type ChannelAppInteropStorageWrite struct {
	Key        string
	Value      json.RawMessage
	IfRevision *uint64
	Delete     bool
	RequestID  string
}

// MutateChannelAppInteropStorage performs one conditional set or delete on
// the target's own storage owner. IfRevision is mandatory (0 = create only),
// the actor is the real user, and the target's normal StorageChanged
// notification chain runs.
func MutateChannelAppInteropStorage(ctx context.Context, c *ChannelAppInteropCaller, target ChannelAppInteropTarget, write ChannelAppInteropStorageWrite) (result json.RawMessage, err error) {
	started := time.Now()
	var res *interopResolution
	op := "storage.set"
	if write.Delete {
		op = "storage.delete"
	}
	defer func() { interopAudit(c, res, op, "", write.RequestID, started, err) }()
	key := strings.TrimSpace(write.Key)
	if write.RequestID != "" && !channelAppInteropRequestIDPattern.MatchString(write.RequestID) {
		return nil, interopErr(channelapp.CodeInvalidParams, "invalid requestId")
	}
	if res, err = resolveChannelAppInterop(c, target); err != nil {
		return nil, err
	}
	if err = res.authorizeStorage(key, true); err != nil {
		return nil, err
	}
	if write.IfRevision == nil {
		return nil, interopErr(channelapp.CodeInvalidParams, "ifRevision is required for cross-app writes (0 creates only)")
	}
	owner := res.Target.StorageOwner()
	run := func() (json.RawMessage, error) {
		if err := interopFoldedKeyClash(owner, key); err != nil {
			return nil, err
		}
		var mutation *model.ChannelIFormStorageMutation
		var err error
		if write.Delete {
			mutation, err = model.ChannelExtensionStorageDeleteForOwner(owner, key, write.IfRevision, interopStorageActor(c))
		} else {
			mutation, err = model.ChannelExtensionStorageSetForOwner(owner, key, write.Value, write.IfRevision, interopStorageActor(c), nil)
		}
		if err != nil {
			return nil, channelAppStorageError(err)
		}
		if mutation == nil || mutation.Namespace == nil {
			return nil, interopErr(channelapp.CodeInternal, "storage write failed")
		}
		scope := ChannelExtensionScope{Type: model.ChannelExtensionScopeApp, ID: res.Target.Instance.ID}
		if notifier := channelAppNotifierPort(); notifier != nil && mutation.Item != nil {
			action := "set"
			if write.Delete {
				action = "delete"
			}
			notifier.StorageChanged(owner, res.Target.Instance.ChannelID, scope, mutation.Namespace.Seq, mutation.Item, action)
		}
		if write.Delete {
			return json.Marshal(map[string]any{"key": key, "deleted": mutation.Deleted, "seq": mutation.Namespace.Seq})
		}
		return json.Marshal(mutation.Item)
	}
	if write.RequestID == "" {
		return run()
	}
	revision, _ := json.Marshal(write.IfRevision)
	return interopIdempotent(ctx, interopIdemKey(c, res, op, key, write.RequestID), interopDigest(json.RawMessage(`"`+key+`"`), write.Value, revision), run)
}

// ---- describe & list ----

type ChannelAppInteropMethodView struct {
	Name         string          `json:"name"`
	Access       string          `json:"access"`
	Description  string          `json:"description,omitempty"`
	InputSchema  json.RawMessage `json:"inputSchema,omitempty"`
	OutputSchema json.RawMessage `json:"outputSchema,omitempty"`
	Approved     bool            `json:"approved"`
	Allowed      bool            `json:"allowed"`
}

type ChannelAppInteropStorageView struct {
	Prefix      string `json:"prefix"`
	Access      string `json:"access"`
	Description string `json:"description,omitempty"`
	Approved    bool   `json:"approved"`
	CanRead     bool   `json:"canRead"`
	CanWrite    bool   `json:"canWrite"`
}

type ChannelAppInteropEventView struct {
	Topic    string `json:"topic"`
	Approved bool   `json:"approved"`
	Allowed  bool   `json:"allowed"`
}

type ChannelAppInteropDescription struct {
	*ChannelAppInteropHandle
	Exports struct {
		RPC     []ChannelAppInteropMethodView  `json:"rpc"`
		Storage []ChannelAppInteropStorageView `json:"storage"`
		Events  []ChannelAppInteropEventView   `json:"events"`
	} `json:"exports"`
	Caller struct {
		Type     string `json:"type"`
		CanWrite bool   `json:"canWrite"`
	} `json:"caller"`
}

func DescribeChannelAppInterop(ctx context.Context, c *ChannelAppInteropCaller, target ChannelAppInteropTarget) (*ChannelAppInteropDescription, error) {
	res, err := resolveChannelAppInterop(c, target)
	if err != nil {
		return nil, err
	}
	result := &ChannelAppInteropDescription{ChannelAppInteropHandle: res.handle()}
	result.Exports.RPC, result.Exports.Storage, result.Exports.Events = []ChannelAppInteropMethodView{}, []ChannelAppInteropStorageView{}, []ChannelAppInteropEventView{}
	_, writeErr := res.interopRequireUser(true)
	result.Caller.Type, result.Caller.CanWrite = c.Type, writeErr == nil
	exports := interopExports(res.Target)
	for _, name := range sortedKeys(exports.RPC) {
		method := exports.RPC[name]
		kind := "rpc.read"
		if method.Access == ChannelAppInteropAccessWrite {
			kind = "rpc.write"
		}
		_, denied := res.authorizeRPC(name)
		result.Exports.RPC = append(result.Exports.RPC, ChannelAppInteropMethodView{
			Name: name, Access: method.Access, Description: method.Description, InputSchema: method.InputSchema, OutputSchema: method.OutputSchema,
			Approved: interopHasCapability(res.Target, ChannelAppInteropExportCapability(kind, name)),
			Allowed:  denied == nil && (method.Access == ChannelAppInteropAccessRead || writeErr == nil),
		})
	}
	for _, rule := range exports.Storage {
		view := ChannelAppInteropStorageView{Prefix: rule.Prefix, Access: rule.Access, Description: rule.Description, Approved: interopHasCapability(res.Target, ChannelAppInteropExportCapability("storage.read", rule.Prefix))}
		view.CanRead = res.authorizeStorage(rule.Prefix, false) == nil
		view.CanWrite = rule.Access == ChannelAppInteropAccessReadWrite && res.authorizeStorage(rule.Prefix, true) == nil
		result.Exports.Storage = append(result.Exports.Storage, view)
	}
	for _, topic := range exports.Events {
		approved := interopHasCapability(res.Target, ChannelAppInteropExportCapability("events", topic))
		allowed := approved && c.Type == ChannelAppInteropCallerApp && interopHasCapability(c.Source, ChannelAppInteropImportCapability(res.Target.WorldApp.AppID, "events", topic))
		result.Exports.Events = append(result.Exports.Events, ChannelAppInteropEventView{Topic: topic, Approved: approved, Allowed: allowed})
	}
	return result, nil
}

// Dependency status values (UI, SDK list results, MCP).
const (
	ChannelAppInteropStatusReady          = "ready"
	ChannelAppInteropStatusNotInstalled   = "not_installed"
	ChannelAppInteropStatusDisabled       = "disabled"
	ChannelAppInteropStatusUnauthorized   = "unauthorized"
	ChannelAppInteropStatusIncompatible   = "version_incompatible"
	ChannelAppInteropStatusNotReady       = "not_ready"
	ChannelAppInteropStatusNoInstance     = "no_instance"
	ChannelAppInteropStatusAmbiguous      = "ambiguous"
	ChannelAppInteropStatusBindingStale   = "binding_stale"
	ChannelAppInteropStatusSelectRequired = ChannelAppInteropStatusAmbiguous
)

type ChannelAppInteropAppView struct {
	AppID      string                       `json:"appId"`
	Name       string                       `json:"name,omitempty"`
	Version    string                       `json:"version,omitempty"`
	APIVersion *string                      `json:"apiVersion"`
	Required   *bool                        `json:"required,omitempty"`
	Range      string                       `json:"requiredApiVersion,omitempty"`
	Status     string                       `json:"status"`
	Instances  []ChannelAppInteropCandidate `json:"instances"`
	Bindings   []string                     `json:"bindings,omitempty"`
}

// ListChannelAppInterop lists apps the caller can address. App callers see
// their imports (with dependency status); MCP callers see accessible instances.
func ListChannelAppInterop(ctx context.Context, c *ChannelAppInteropCaller, appID string) ([]*ChannelAppInteropAppView, error) {
	if err := c.validate(); err != nil {
		return nil, err
	}
	if source := interopBindingSourceID(c); source != "" {
		if err := interopRequireBindingSource(c, source); err != nil {
			return nil, err
		}
	}
	appIDs := []string{}
	if c.Type == ChannelAppInteropCallerApp {
		if c.Source.Manifest.Interop != nil {
			appIDs = sortedKeys(c.Source.Manifest.Interop.Imports)
		}
	} else {
		roots, err := model.WorldChannelAppList(c.WorldID)
		if err != nil {
			return nil, interopErr(channelapp.CodeInternal, "app lookup failed")
		}
		for _, root := range roots {
			appIDs = append(appIDs, root.AppID)
		}
		sort.Strings(appIDs)
	}
	result := []*ChannelAppInteropAppView{}
	for _, id := range appIDs {
		if appID != "" && id != appID {
			continue
		}
		view := interopAppView(c, id)
		if c.Type == ChannelAppInteropCallerMCP && len(view.Instances) == 0 {
			continue
		}
		result = append(result, view)
	}
	return result, nil
}

func interopAppView(c *ChannelAppInteropCaller, appID string) *ChannelAppInteropAppView {
	view := &ChannelAppInteropAppView{AppID: appID, Instances: []ChannelAppInteropCandidate{}}
	var item ChannelAppInteropImport
	if c.Type == ChannelAppInteropCallerApp {
		item, _ = interopImport(c.Source, appID)
		required := item.Required
		view.Required, view.Range = &required, item.APIVersion
	}
	root, _ := model.WorldChannelAppGetByAppID(c.WorldID, appID)
	if root == nil {
		view.Status = ChannelAppInteropStatusNotInstalled
		return view
	}
	if !root.Enabled {
		view.Status = ChannelAppInteropStatusDisabled
		return view
	}
	pkg, err := resolveWorldAppPackage(root)
	if err != nil {
		view.Status = ChannelAppInteropStatusNotReady
		return view
	}
	manifest, _ := EmbedPackageManifest(pkg)
	view.Name, view.Version = manifest.Name, manifest.Version
	if manifest.Interop != nil {
		view.APIVersion = optionalString(manifest.Interop.APIVersion)
	}
	candidates, _ := interopCandidates(c, root, ChannelAppInteropTarget{})
	for _, candidate := range candidates {
		if len(view.Instances) < channelAppInteropMaxCandidates {
			view.Instances = append(view.Instances, interopCandidate(appID, candidate))
		}
	}
	switch {
	case c.Type == ChannelAppInteropCallerApp && !ChannelAppInteropVersionSatisfies(item.APIVersion, func() string {
		if manifest.Interop == nil {
			return ""
		}
		return manifest.Interop.APIVersion
	}()):
		view.Status = ChannelAppInteropStatusIncompatible
	case c.Type == ChannelAppInteropCallerApp && !interopImportApproved(c.Source, appID, manifest, decodeStringList(root.ApprovedCapabilitiesJSON)):
		view.Status = ChannelAppInteropStatusUnauthorized
	case len(candidates) == 0:
		view.Status = ChannelAppInteropStatusNoInstance
	case len(candidates) > 1:
		view.Status = ChannelAppInteropStatusAmbiguous
	default:
		view.Status = ChannelAppInteropStatusReady
	}
	if source := interopBindingSourceID(c); source != "" {
		bindings, _ := model.ChannelAppInteropBindingList(source, c.UserID)
		for _, binding := range bindings {
			if binding.TargetAppID == appID && !stringSetContains(view.Bindings, binding.Alias) {
				view.Bindings = append(view.Bindings, binding.Alias)
			}
		}
	}
	return view
}

// interopImportApproved: every declared import item is approved on the
// source side and the matching export is approved on the target side.
func interopImportApproved(source *ResolvedChannelApp, appID string, target ChannelAppManifest, targetApproved []string) bool {
	item, ok := interopImport(source, appID)
	if !ok {
		return false
	}
	targetCaps := channelAppInteropCapabilities(target)
	has := func(capability string) bool {
		return stringSetContains(targetCaps, capability) && stringSetContains(targetApproved, capability)
	}
	exports := ChannelAppInteropExports{}
	if target.Interop != nil && target.Interop.Exports != nil {
		exports = *target.Interop.Exports
	}
	for _, name := range item.RPC {
		if !interopHasCapability(source, ChannelAppInteropImportCapability(appID, "rpc", name)) {
			return false
		}
		method, ok := exports.RPC[name]
		kind := "rpc.read"
		if method.Access == ChannelAppInteropAccessWrite {
			kind = "rpc.write"
		}
		if !ok || !has(ChannelAppInteropExportCapability(kind, name)) {
			return false
		}
	}
	for _, topic := range item.Events {
		if !interopHasCapability(source, ChannelAppInteropImportCapability(appID, "events", topic)) || !has(ChannelAppInteropExportCapability("events", topic)) {
			return false
		}
	}
	for _, rule := range item.Storage {
		if !interopHasCapability(source, ChannelAppInteropImportCapability(appID, "storage.read", rule.Prefix)) {
			return false
		}
	}
	return true
}

// ResolveChannelAppInterop is the SDK/MCP resolve entry.
func ResolveChannelAppInterop(ctx context.Context, c *ChannelAppInteropCaller, target ChannelAppInteropTarget) (*ChannelAppInteropHandle, error) {
	res, err := resolveChannelAppInterop(c, target)
	if err != nil {
		return nil, err
	}
	return res.handle(), nil
}

// ---- audit ----

func interopAudit(c *ChannelAppInteropCaller, res *interopResolution, op, method, requestID string, started time.Time, err error) {
	if c == nil {
		return
	}
	code := "OK"
	var scopeErr *ChannelAppInteropScopeError
	if errors.As(err, &scopeErr) {
		code = "SCOPE_REQUIRED"
	} else if err != nil {
		code = channelapp.AsError(err).Code
	}
	attrs := []any{"op", op, "callerType", c.Type, "origin", c.Origin, "actorUserId", c.UserID, "worldId", c.WorldID,
		"sourceChannelId", c.ChannelID, "resultCode", code, "durationMs", time.Since(started).Milliseconds()}
	if method != "" {
		attrs = append(attrs, "method", method)
	}
	if requestID != "" {
		attrs = append(attrs, "requestId", requestID)
	}
	if c.Source != nil {
		attrs = append(attrs, "sourceAppId", c.Source.WorldApp.AppID, "sourceInstanceId", c.Source.Instance.ID)
	}
	if res != nil && res.Target != nil {
		attrs = append(attrs, "targetAppId", res.Target.WorldApp.AppID, "targetInstanceId", res.Target.Instance.ID, "targetChannelId", res.ExecChannelID)
	}
	if err != nil {
		slog.Warn("channel_app_interop", attrs...)
		return
	}
	slog.Info("channel_app_interop", attrs...)
}
