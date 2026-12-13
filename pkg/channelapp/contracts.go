// Package channelapp is the in-process Goja executor for Channel App
// backends (backend/worker.js). It knows nothing about SealChat's database,
// Fiber or WebSocket layers: storage, messages, network and authorization are
// provided by a Host, which re-validates every call against the execution
// record it receives. Only the executor's own goroutine touches Goja values.
package channelapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"
)

// ExecutionKind is decided by the host entry point, never by script code.
type ExecutionKind string

const (
	// Foreground executions come from an authenticated browser session and
	// carry the real connection user plus an opaque lease.
	ExecutionForeground ExecutionKind = "foreground"
	// Background executions (events, timers, onStart, socket callbacks) have
	// no user, even when an event names an author.
	ExecutionBackground ExecutionKind = "background"
	// External executions come from the world-app token gateway; no user.
	ExecutionExternal ExecutionKind = "external"
	// Delegated executions run an exported RPC of this app on behalf of a
	// real user who reached it through another app or an MCP credential
	// (App Interop). They carry the user, a host-issued delegation lease and
	// the trusted caller; they can never start another delegation.
	ExecutionDelegated ExecutionKind = "delegated"
)

// Stable public error codes, shared with the Embed protocol and the Node
// adapter. Script errors never expose Go stacks, SQL or secrets.
const (
	CodeInvalidParams          = "INVALID_PARAMS"
	CodeCapabilityDenied       = "CAPABILITY_DENIED"
	CodePermissionDenied       = "PERMISSION_DENIED"
	CodeUserContextRequired    = "USER_CONTEXT_REQUIRED"
	CodeChannelContextRequired = "CHANNEL_CONTEXT_REQUIRED"
	CodeContextChanged         = "CONTEXT_CHANGED"
	CodeSessionExpired         = "SESSION_EXPIRED"
	CodeRevisionConflict       = "REVISION_CONFLICT"
	CodeRuntimeBusy            = "RUNTIME_BUSY"
	CodeTimeout                = "TIMEOUT"
	CodeNotSupported           = "NOT_SUPPORTED"
	CodeNotFound               = "NOT_FOUND"
	CodePayloadTooLarge        = "PAYLOAD_TOO_LARGE"
	CodeQuotaExceeded          = "QUOTA_EXCEEDED"
	CodeRateLimited            = "RATE_LIMITED"
	CodeConfigRequired         = "CONFIG_REQUIRED"
	CodeAppError               = "APP_ERROR"
	CodeInternal               = "INTERNAL_ERROR"

	// App Interop codes. Resolution errors never name inaccessible
	// instances; READ_ONLY and the call-chain codes come from the runtime.
	CodeReadOnly               = "READ_ONLY"
	CodeCallDepthExceeded      = "CALL_DEPTH_EXCEEDED"
	CodeCallCycleDetected      = "CALL_CYCLE_DETECTED"
	CodeAppNotFound            = "APP_NOT_FOUND"
	CodeAppAmbiguous           = "APP_AMBIGUOUS"
	CodeAppDisabled            = "APP_DISABLED"
	CodeAppNotReady            = "APP_NOT_READY"
	CodeInstanceNotFound       = "INSTANCE_NOT_FOUND"
	CodeInstanceMismatch       = "INSTANCE_MISMATCH"
	CodeAppBindingStale        = "APP_BINDING_STALE"
	CodeAppDependencyMissing   = "APP_DEPENDENCY_MISSING"
	CodeAppVersionIncompatible = "APP_VERSION_INCOMPATIBLE"
	CodeAppMethodNotFound      = "APP_METHOD_NOT_FOUND"
	CodeAppMethodNotExported   = "APP_METHOD_NOT_EXPORTED"
	CodeAppStorageDenied       = "APP_STORAGE_DENIED"
	CodeAppEventDenied         = "APP_EVENT_DENIED"
	CodeIdempotencyConflict    = "IDEMPOTENCY_CONFLICT"
	CodeResultUnknown          = "RESULT_UNKNOWN"
)

// PublicErrorCodes may cross the script boundary in either direction.
var PublicErrorCodes = []string{
	CodeInvalidParams, CodeCapabilityDenied, CodePermissionDenied, CodeUserContextRequired,
	CodeChannelContextRequired, CodeContextChanged, CodeSessionExpired, CodeRevisionConflict,
	CodeRuntimeBusy, CodeTimeout, CodeNotSupported, CodeNotFound, CodePayloadTooLarge,
	CodeQuotaExceeded, CodeRateLimited, CodeConfigRequired, CodeAppError, CodeInternal,
	CodeReadOnly, CodeCallDepthExceeded, CodeCallCycleDetected, CodeAppNotFound, CodeAppAmbiguous,
	CodeAppDisabled, CodeAppNotReady, CodeInstanceNotFound, CodeInstanceMismatch, CodeAppBindingStale,
	CodeAppDependencyMissing, CodeAppVersionIncompatible, CodeAppMethodNotFound, CodeAppMethodNotExported,
	CodeAppStorageDenied, CodeAppEventDenied, CodeIdempotencyConflict, CodeResultUnknown,
}

func isPublicErrorCode(code string) bool {
	for _, item := range PublicErrorCodes {
		if item == code {
			return true
		}
	}
	return false
}

// Error is the only error shape returned to callers and scripts.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Details any    `json:"details,omitempty"`
}

func (e *Error) Error() string {
	if e.Message == "" {
		return e.Code
	}
	return e.Code + ": " + e.Message
}

func NewError(code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// AsError maps any error to a public Error. Unknown errors become
// INTERNAL_ERROR without their text, so host internals never leak.
func AsError(err error) *Error {
	if err == nil {
		return nil
	}
	var typed *Error
	if errors.As(err, &typed) {
		return typed
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &Error{Code: CodeTimeout, Message: "execution deadline exceeded"}
	}
	if errors.Is(err, context.Canceled) {
		return &Error{Code: CodeSessionExpired, Message: "execution cancelled"}
	}
	message := err.Error()
	for _, code := range PublicErrorCodes {
		if message == code {
			return &Error{Code: code}
		}
		if strings.HasPrefix(message, code+":") {
			return &Error{Code: code, Message: strings.TrimSpace(strings.TrimPrefix(message, code+":"))}
		}
	}
	return &Error{Code: CodeInternal, Message: "internal error"}
}

// Invocation target types.
const (
	TargetRPC          = "rpc"
	TargetRealtime     = "realtime"
	TargetStateRead    = "state"
	TargetEvent        = "event"
	TargetExternalREST = "external.rest"
	TargetExternalWS   = "external.ws"
)

// External WebSocket callback names (Target.Name for TargetExternalWS).
const (
	ExternalWSOpen    = "open"
	ExternalWSMessage = "message"
	ExternalWSClose   = "close"
)

// Target selects one handler registered during module initialization.
type Target struct {
	Type   string `json:"type"`
	Name   string `json:"name,omitempty"`
	Method string `json:"method,omitempty"`
	Path   string `json:"path,omitempty"`
}

// Invocation is one host-initiated execution. UserID and Lease are only
// accepted for foreground and delegated executions and always come from the
// transport's authenticated connection or the host's delegation registry,
// never from Input. Caller, ReadOnly and RequestID are delegated-only.
type Invocation struct {
	Kind        ExecutionKind
	Target      Target
	UserID      string
	Permissions *UserPermissions `json:"-"`
	ChannelID   string
	Lease       string
	Input       json.RawMessage
	Caller      *Caller
	ReadOnly    bool
	RequestID   string
}

// Caller is the trusted origin of a delegated execution, built by the host.
// Type is "app" (another channel app instance) or "mcp".
type Caller struct {
	Type       string `json:"type"`
	AppID      string `json:"appId,omitempty"`
	InstanceID string `json:"instanceId,omitempty"`
	ChannelID  string `json:"channelId,omitempty"`
}

// UserPermissions is a host snapshot, never decoded from worker input.
type UserPermissions struct {
	WorldRole        string `json:"worldRole"`
	CanManageWorld   bool   `json:"canManageWorld"`
	CanManageChannel bool   `json:"canManageChannel"`
	CanSendMessage   bool   `json:"canSendMessage"`
}

// ExecutionInfo is the immutable description of one execution.
type ExecutionInfo struct {
	ID        string        `json:"id"`
	Kind      ExecutionKind `json:"kind"`
	Source    string        `json:"source"`
	UserID    string        `json:"userId,omitempty"`
	ChannelID string        `json:"channelId,omitempty"`
	Lease     string        `json:"-"`
	Deadline  time.Time     `json:"deadline"`
	Caller    *Caller       `json:"caller,omitempty"`
	ReadOnly  bool          `json:"readOnly,omitempty"`
	RequestID string        `json:"requestId,omitempty"`
}

// Execution is the unforgeable record behind one invocation, timer tick,
// event delivery or socket callback. Promise continuations keep the record
// that was current when they were registered; once it ends, Host calls made
// from it are rejected.
type Execution struct {
	info        ExecutionInfo
	permissions *UserPermissions
	ctx         context.Context
	cancel      context.CancelCauseFunc
	ended       atomic.Bool
	actions     atomic.Int64
}

func (e *Execution) Info() ExecutionInfo { return e.info }

// Context is cancelled when the execution ends, times out or is revoked.
func (e *Execution) Context() context.Context { return e.ctx }

func (e *Execution) Alive() bool { return e != nil && !e.ended.Load() && e.ctx.Err() == nil }

// NextActionSeq numbers side effects (for example message client IDs).
func (e *Execution) NextActionSeq() int64 { return e.actions.Add(1) }

func (e *Execution) end(cause error) {
	if e.ended.Swap(true) {
		return
	}
	e.cancel(cause)
}

// InstanceInfo identifies the logical instance a runtime serves. It is
// projected read-only into script contexts.
type InstanceInfo struct {
	InstanceID     string `json:"id"`
	AppID          string `json:"appId"`
	Scope          string `json:"scope"`
	WorldID        string `json:"worldId"`
	OwnerChannelID string `json:"ownerChannelId,omitempty"`
	Generation     string `json:"generation"`
}

// Host operations dispatched through Host.Call.
const (
	OpStorageGet           = "storage.get"
	OpStorageSet           = "storage.set"
	OpStorageDelete        = "storage.delete"
	OpStorageList          = "storage.list"
	OpStorageSnapshot      = "storage.snapshot"
	OpEventsPublish        = "events.publish"
	OpEventsPublishChannel = "events.publishChannel"
	OpEventsPublishTo      = "events.publishTo"
	OpPermissionsGet       = "permissions.getCurrent"
	OpMembersOnline        = "members.listOnline"
	OpCapabilitiesList     = "capabilities.list"
	OpConfigGet            = "config.get"
	OpSecretsGet           = "secrets.get"
	OpMessagesSend         = "messages.send"
	OpNetFetch             = "net.fetch"
	OpChannelGet           = "channel.get"
	OpExternalWSSend       = "external.ws.send"
	OpExternalWSClose      = "external.ws.close"

	// App Interop: the host resolves, authorizes and delegates; the runtime
	// only forwards JSON and enforces depth and read-only rules.
	OpAppsList          = "apps.list"
	OpAppsResolve       = "apps.resolve"
	OpAppsDescribe      = "apps.describe"
	OpAppsCall          = "apps.call"
	OpAppsStorageGet    = "apps.storage.get"
	OpAppsStorageList   = "apps.storage.list"
	OpAppsStorageSet    = "apps.storage.set"
	OpAppsStorageDelete = "apps.storage.delete"
	OpAppsBindingList   = "apps.binding.list"
	OpAppsBindingSet    = "apps.binding.set"
	OpAppsBindingDelete = "apps.binding.delete"
	OpInteropPublish    = "interop.publish"
)

// IsInteropOp reports whether op reaches another app instance. Delegated
// executions may not perform these (maximum delegation depth is one).
func IsInteropOp(op string) bool { return strings.HasPrefix(op, "apps.") }

// IsMutatingOp reports whether op can change data or cause a side effect
// outside the runtime. Read-only delegated executions are refused these.
func IsMutatingOp(op string) bool {
	switch op {
	case OpStorageSet, OpStorageDelete, OpEventsPublish, OpEventsPublishChannel, OpEventsPublishTo,
		OpMessagesSend, OpNetFetch, OpExternalWSSend, OpExternalWSClose,
		OpAppsCall, OpAppsStorageSet, OpAppsStorageDelete, OpAppsBindingSet, OpAppsBindingDelete, OpInteropPublish:
		return true
	}
	return false
}

// InteropEventTopic is the internal handler key for an imported app event,
// registered with sealchat.interop.on(appId, topic, handler).
func InteropEventTopic(appID, topic string) string { return "interop:" + appID + ":" + topic }

// Host implements the controlled Host API. Call runs on a host goroutine,
// receives only copyable JSON and must honour ctx (the execution context).
// It must re-check that exec is alive and authorized for op.
type Host interface {
	Call(ctx context.Context, exec *Execution, op string, args json.RawMessage) (json.RawMessage, error)
	// Connect opens an outbound WebSocket. dialCtx bounds only the dial; the
	// socket lives until the runtime closes it. deliver is non-blocking.
	Connect(dialCtx context.Context, exec *Execution, args json.RawMessage, deliver func(SocketEvent)) (Socket, error)
	// Log must not block; exec may be nil for module initialization.
	Log(exec *Execution, level, message string)
}

// Socket is a host-owned outbound WebSocket handle.
type Socket interface {
	Send(ctx context.Context, data string) error
	Close(code int, reason string) error
}

const (
	SocketEventMessage = "message"
	SocketEventClose   = "close"
)

// SocketEvent is delivered from a host goroutine and turned into a new
// background execution on the runtime goroutine.
type SocketEvent struct {
	Type   string `json:"type"`
	Data   string `json:"data,omitempty"`
	Code   int    `json:"code,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// RouteKey is one external REST registration.
type RouteKey struct {
	Method string `json:"method"`
	Path   string `json:"path"`
}

// Registrations is the handler table frozen after module initialization.
type Registrations struct {
	RPC          []string   `json:"rpc"`
	Events       []string   `json:"events"`
	ExternalREST []RouteKey `json:"externalRest"`
	ExternalWS   []string   `json:"externalWs"`
	OnStart      bool       `json:"onStart"`
}

// HasEvent reports whether topic has at least one background handler.
func (r Registrations) HasEvent(topic string) bool {
	for _, item := range r.Events {
		if item == topic {
			return true
		}
	}
	return false
}
