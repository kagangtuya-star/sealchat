package channelapp

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// MemoryHost is an in-memory Host with the contract semantics of the
// SealChat host: storage CAS/seq, capability checks, foreground-only
// messages and revocable leases. It backs the Goja checker, the Node/Goja
// parity fixtures and unit tests; production uses the service host.
type MemoryHost struct {
	mu      sync.Mutex
	docs    map[string]*memoryDocument
	seq     uint64
	revoked map[string]bool
	Config  map[string]any
	Secrets map[string]string
	// Capabilities limits operations when non-nil (approved ∩ declared).
	Capabilities map[string]bool
	Messages     []MemoryMessage
	Events       []MemoryEvent
	Frames       []MemoryFrame
	Logs         []string
	Calls        int
	// Interop, when set, serves apps.* and interop.* operations (tests and
	// the parity checker plug a fake resolver here).
	Interop func(ctx context.Context, exec *Execution, op string, args json.RawMessage) (json.RawMessage, error)
}

type memoryDocument struct {
	Value    json.RawMessage
	Revision uint64
}

// MemoryMessage records a messages.send performed for a foreground user.
type MemoryMessage struct {
	ExecutionID string `json:"executionId"`
	UserID      string `json:"userId"`
	ChannelID   string `json:"channelId"`
	Text        string `json:"text"`
	IdentityID  string `json:"identityId,omitempty"`
	ICMode      string `json:"icMode,omitempty"`
	ClientID    string `json:"clientId"`
}

type MemoryEvent struct {
	ChannelID string          `json:"channelId,omitempty"`
	UserID    string          `json:"userId,omitempty"`
	Topic     string          `json:"topic"`
	Payload   json.RawMessage `json:"payload"`
}

// MemoryFrame records external.ws.send / external.ws.close on a gateway
// connection; Close is set for a close.
type MemoryFrame struct {
	ConnectionID string `json:"connectionId"`
	Data         string `json:"data,omitempty"`
	Close        int    `json:"close,omitempty"`
}

// MemoryExternalFrameBytes mirrors the gateway frame limit.
const MemoryExternalFrameBytes = 64 * 1024

func NewMemoryHost() *MemoryHost {
	return &MemoryHost{docs: map[string]*memoryDocument{}, revoked: map[string]bool{}, Config: map[string]any{}, Secrets: map[string]string{}}
}

// RevokeLease simulates a closed session, channel switch or permission loss.
func (h *MemoryHost) RevokeLease(lease string) {
	h.mu.Lock()
	h.revoked[lease] = true
	h.mu.Unlock()
}

func (h *MemoryHost) MessagesSnapshot() []MemoryMessage {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]MemoryMessage(nil), h.Messages...)
}

func (h *MemoryHost) Log(exec *Execution, level, message string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.Logs) < 1000 {
		h.Logs = append(h.Logs, level+": "+message)
	}
}

var memoryOpCapability = map[string]string{
	OpStorageGet: "storage.read", OpStorageList: "storage.read", OpStorageSnapshot: "storage.read",
	OpStorageSet: "storage.write", OpStorageDelete: "storage.write",
	OpEventsPublish: "events.publish", OpSecretsGet: "secrets.read", OpMessagesSend: "messages.send",
	OpEventsPublishChannel: "events.publish", OpEventsPublishTo: "events.publish",
	OpPermissionsGet: "permissions.read", OpMembersOnline: "members.read",
	OpNetFetch: "net.fetch", OpExternalWSSend: TargetExternalWS, OpExternalWSClose: TargetExternalWS,
}

func (h *MemoryHost) Call(ctx context.Context, exec *Execution, op string, args json.RawMessage) (json.RawMessage, error) {
	if !exec.Alive() {
		return nil, NewError(CodeSessionExpired, "execution has ended")
	}
	if (IsInteropOp(op) || op == OpInteropPublish) && h.Interop != nil {
		return h.Interop(ctx, exec, op, args)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.Calls++
	info := exec.Info()
	if op == OpMessagesSend && info.Kind != ExecutionForeground {
		return nil, NewError(CodeUserContextRequired, "messages.send requires a foreground execution")
	}
	if capability, ok := memoryOpCapability[op]; ok && h.Capabilities != nil && !h.Capabilities[capability] {
		return nil, NewError(CodeCapabilityDenied, "%s is not approved", capability)
	}
	var input map[string]json.RawMessage
	if len(args) > 0 {
		if err := json.Unmarshal(args, &input); err != nil {
			return nil, NewError(CodeInvalidParams, "arguments must be an object")
		}
	}
	text := func(name string) string {
		var value string
		_ = json.Unmarshal(input[name], &value)
		return value
	}
	revision := func(name string) (*uint64, error) {
		raw, ok := input[name]
		if !ok || string(raw) == "null" {
			return nil, nil
		}
		var value uint64
		if err := json.Unmarshal(raw, &value); err != nil {
			return nil, NewError(CodeInvalidParams, "%s must be a non-negative integer", name)
		}
		return &value, nil
	}
	switch op {
	case OpStorageGet:
		doc := h.docs[text("key")]
		if doc == nil {
			return json.RawMessage("null"), nil
		}
		return json.Marshal(map[string]any{"key": text("key"), "value": doc.Value, "revision": doc.Revision})
	case OpStorageSet:
		key := text("key")
		value := input["value"]
		if key == "" || len(key) > 128 {
			return nil, NewError(CodeInvalidParams, "key must be 1-128 characters")
		}
		if len(value) == 0 {
			return nil, NewError(CodeInvalidParams, "value is required")
		}
		expected, err := revision("ifRevision")
		if err != nil {
			return nil, err
		}
		doc := h.docs[key]
		current := uint64(0)
		if doc != nil {
			current = doc.Revision
		}
		if expected != nil && *expected != current {
			return nil, &Error{Code: CodeRevisionConflict, Message: fmt.Sprintf("currentRevision=%d", current), Details: map[string]any{"currentRevision": current}}
		}
		h.seq++
		h.docs[key] = &memoryDocument{Value: value, Revision: current + 1}
		return json.Marshal(map[string]any{"key": key, "value": value, "revision": current + 1})
	case OpStorageDelete:
		key := text("key")
		expected, err := revision("ifRevision")
		if err != nil {
			return nil, err
		}
		doc := h.docs[key]
		current := uint64(0)
		if doc != nil {
			current = doc.Revision
		}
		if expected != nil && *expected != current {
			return nil, &Error{Code: CodeRevisionConflict, Message: fmt.Sprintf("currentRevision=%d", current), Details: map[string]any{"currentRevision": current}}
		}
		if doc != nil {
			h.seq++
			delete(h.docs, key)
		}
		return json.Marshal(map[string]any{"key": key, "deleted": doc != nil})
	case OpStorageList, OpStorageSnapshot:
		prefix := text("prefix")
		keys := make([]string, 0, len(h.docs))
		for key := range h.docs {
			if strings.HasPrefix(key, prefix) {
				keys = append(keys, key)
			}
		}
		sort.Strings(keys)
		items := make([]map[string]any, 0, len(keys))
		for _, key := range keys {
			items = append(items, map[string]any{"key": key, "value": h.docs[key].Value, "revision": h.docs[key].Revision})
		}
		if op == OpStorageSnapshot {
			return json.Marshal(map[string]any{"documents": items})
		}
		return json.Marshal(map[string]any{"items": items})
	case OpCapabilitiesList:
		list := []string{}
		for key, enabled := range h.Capabilities {
			if enabled {
				list = append(list, key)
			}
		}
		sort.Strings(list)
		return json.Marshal(list)
	case OpPermissionsGet, OpMembersOnline:
		if info.Kind != ExecutionForeground || info.UserID == "" {
			return nil, NewError(CodeUserContextRequired, "foreground execution required")
		}
		if h.revoked[info.Lease] {
			return nil, NewError(CodeSessionExpired, "session expired")
		}
		if op == OpMembersOnline {
			return json.RawMessage(`{"items":[],"truncated":false}`), nil
		}
		if exec.permissions == nil {
			return json.Marshal(UserPermissions{})
		}
		return json.Marshal(exec.permissions)
	case OpEventsPublish, OpEventsPublishChannel, OpEventsPublishTo:
		topic := text("topic")
		if !topicPattern.MatchString(topic) {
			return nil, NewError(CodeInvalidParams, "invalid topic")
		}
		event := MemoryEvent{Topic: topic, Payload: input["payload"]}
		if op != OpEventsPublish {
			if info.ChannelID == "" {
				return nil, NewError(CodeChannelContextRequired, "this execution has no channel")
			}
			event.ChannelID = info.ChannelID
			if op == OpEventsPublishTo {
				event.UserID = text("userId")
				if event.UserID == "" || len(event.UserID) > 100 {
					return nil, NewError(CodeInvalidParams, "invalid recipient")
				}
			}
		}
		h.Events = append(h.Events, event)
		if op == OpEventsPublish {
			return json.Marshal(map[string]any{"published": true})
		}
		return json.Marshal(map[string]any{"eventId": fmt.Sprintf("event-%d", len(h.Events))})
	case OpConfigGet:
		key := text("key")
		if key == "" {
			return json.Marshal(h.Config)
		}
		if value, ok := h.Config[key]; ok {
			return json.Marshal(value)
		}
		return json.RawMessage("null"), nil
	case OpSecretsGet:
		value, ok := h.Secrets[text("key")]
		if !ok {
			return json.RawMessage("null"), nil
		}
		return json.Marshal(value)
	case OpChannelGet:
		if info.ChannelID == "" {
			return nil, NewError(CodeChannelContextRequired, "this execution has no channel")
		}
		return json.Marshal(map[string]any{"id": info.ChannelID})
	case OpMessagesSend:
		if info.UserID == "" || info.Lease == "" || h.revoked[info.Lease] {
			return nil, NewError(CodeSessionExpired, "foreground session is no longer valid")
		}
		message := text("text")
		if strings.TrimSpace(message) == "" {
			return nil, NewError(CodeInvalidParams, "text is required")
		}
		icMode := text("icMode")
		if icMode != "" && icMode != "ic" && icMode != "ooc" {
			return nil, NewError(CodeInvalidParams, "icMode must be ic or ooc")
		}
		record := MemoryMessage{
			ExecutionID: info.ID, UserID: info.UserID, ChannelID: info.ChannelID, Text: message,
			IdentityID: text("identityId"), ICMode: icMode,
			ClientID: fmt.Sprintf("channel_app:test:%s:%d", info.ID, exec.NextActionSeq()),
		}
		h.Messages = append(h.Messages, record)
		return json.Marshal(map[string]any{"userId": record.UserID, "channelId": record.ChannelID, "text": record.Text})
	case OpExternalWSSend, OpExternalWSClose:
		connectionID := text("connectionId")
		if connectionID == "" {
			return nil, NewError(CodeNotFound, "external connection is closed")
		}
		frame := MemoryFrame{ConnectionID: connectionID}
		if op == OpExternalWSClose {
			frame.Close = 1000
			if raw := input["code"]; len(raw) > 0 && string(raw) != "null" {
				if err := json.Unmarshal(raw, &frame.Close); err != nil || (frame.Close != 1000 && (frame.Close < 4000 || frame.Close > 4999)) {
					return nil, NewError(CodeInvalidParams, "close code must be 1000 or 4000-4999")
				}
			}
		} else {
			if err := json.Unmarshal(input["data"], &frame.Data); err != nil {
				return nil, NewError(CodeInvalidParams, "send data must be a string")
			}
			if len(frame.Data) > MemoryExternalFrameBytes {
				return nil, NewError(CodePayloadTooLarge, "frame exceeds %d bytes", MemoryExternalFrameBytes)
			}
		}
		h.Frames = append(h.Frames, frame)
		return json.RawMessage("null"), nil
	}
	return nil, NewError(CodeNotSupported, "%s is not available in the memory host", op)
}

func (h *MemoryHost) Connect(context.Context, *Execution, json.RawMessage, func(SocketEvent)) (Socket, error) {
	return nil, NewError(CodeNotSupported, "net.connectWebSocket is not available in the memory host")
}
