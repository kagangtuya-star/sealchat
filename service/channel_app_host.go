package service

import (
	"context"
	"encoding/json"
	"log"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"sealchat/model"
	"sealchat/pkg/channelapp"
	"sealchat/pm"
	"sealchat/utils"
)

// ChannelAppForegroundMessage is the bounded input of a user-initiated
// messages.send. Lease, user and channel come from the verified execution;
// the API adapter revalidates them against the live connection.
type ChannelAppForegroundMessage struct {
	Lease             string
	UserID            string
	ChannelID         string
	InstanceID        string
	Generation        string
	ExecutionID       string
	ActionSeq         int64
	Text              string
	ReplyTo           string
	IdentityID        string
	IdentityVariantID string
	ICMode            string
}

// ChannelAppForegroundActionPort performs user-attributed actions through the
// existing chat handlers. It is implemented in api and injected at startup so
// service never imports api.
type ChannelAppForegroundActionPort interface {
	SendMessage(ctx context.Context, request ChannelAppForegroundMessage) (json.RawMessage, error)
}

type channelAppPresencePort interface {
	ListOnline(ctx context.Context, lease, userID, channelID, instanceID, generation string) (json.RawMessage, error)
}

type channelAppScopedNotifier interface {
	ChannelEvent(owner model.ChannelExtensionStorageOwner, channelID string, scope ChannelExtensionScope, eventID, topic string, payload any, userID, senderID string)
}

// ChannelAppNotifier delivers backend storage/event changes to authorized
// frontends with the same payloads the WS storage/event commands use.
type ChannelAppNotifier interface {
	StorageChanged(owner model.ChannelExtensionStorageOwner, channelID string, scope ChannelExtensionScope, seq uint64, item *model.ChannelIFormStorageItem, op string)
	EventPublished(owner model.ChannelExtensionStorageOwner, channelID string, scope ChannelExtensionScope, eventID, topic string, payload any)
}

var channelAppPorts = struct {
	sync.RWMutex
	foreground ChannelAppForegroundActionPort
	notifier   ChannelAppNotifier
}{}

func SetChannelAppForegroundActionPort(port ChannelAppForegroundActionPort) {
	channelAppPorts.Lock()
	channelAppPorts.foreground = port
	channelAppPorts.Unlock()
}

func SetChannelAppNotifier(notifier ChannelAppNotifier) {
	channelAppPorts.Lock()
	channelAppPorts.notifier = notifier
	channelAppPorts.Unlock()
}

func channelAppForegroundPort() ChannelAppForegroundActionPort {
	channelAppPorts.RLock()
	defer channelAppPorts.RUnlock()
	return channelAppPorts.foreground
}

func channelAppNotifierPort() ChannelAppNotifier {
	channelAppPorts.RLock()
	defer channelAppPorts.RUnlock()
	return channelAppPorts.notifier
}

// Chat event names are owned by the platform; app code cannot publish them.
var channelAppReservedTopics = map[string]bool{
	"message.created": true, "message.updated": true, "message.deleted": true,
	"permissions.changed": true, "session.closed": true, "session.opened": true, "application.updated": true,
}

func ChannelAppReservedTopic(topic string) bool {
	return channelAppReservedTopics[strings.TrimSpace(topic)]
}

// These topics are authored only by the backend, never by an iframe.
func ChannelAppStreamCapability(topic string) string {
	if strings.HasPrefix(topic, "sc.rt.") || strings.HasPrefix(topic, "sc.gm.") {
		return channelapp.TargetRealtime
	}
	if strings.HasPrefix(topic, "sc.state.") {
		return channelapp.TargetStateRead
	}
	return ""
}

func CanReceiveChannelAppStream(app *ResolvedChannelApp, topic, actorID, channelID string) bool {
	capability := ChannelAppStreamCapability(topic)
	if capability == "" {
		return true
	}
	if app == nil || !stringSetContains(ChannelAppBackendCapabilitiesFor(app), capability) {
		return false
	}
	return !strings.HasPrefix(topic, "sc.gm.") || canManageWorldChannelApps(actorID, app.Instance.WorldID) || CanManageChannelAppInstances(actorID, channelID)
}

var channelAppOpCapability = map[string]string{
	channelapp.OpStorageGet: "storage.read", channelapp.OpStorageList: "storage.read", channelapp.OpStorageSnapshot: "storage.read",
	channelapp.OpStorageSet: "storage.write", channelapp.OpStorageDelete: "storage.write",
	channelapp.OpEventsPublish: "events.publish", channelapp.OpSecretsGet: "secrets.read",
	channelapp.OpEventsPublishChannel: "events.publish", channelapp.OpEventsPublishTo: "events.publish",
	channelapp.OpPermissionsGet: "permissions.read", channelapp.OpMembersOnline: "members.read",
	channelapp.OpMessagesSend: "messages.send", channelapp.OpNetFetch: "net.fetch",
}

func channelAppExecutionChannel(resolved *ResolvedChannelApp, channelID string) error {
	if channelID == "" {
		return channelapp.NewError(channelapp.CodeChannelContextRequired, "this execution has no channel")
	}
	channel, err := model.ChannelGet(channelID)
	instance := resolved.Instance
	if err != nil || channel == nil || channel.WorldID != instance.WorldID || channel.Status != model.ChannelStatusActive ||
		(instance.AppScope == model.ChannelAppScopeChannel && instance.ChannelID != channelID) {
		return channelapp.NewError(channelapp.CodeContextChanged, "channel is not available")
	}
	return nil
}

func channelAppUserPermissions(resolved *ResolvedChannelApp, userID, channelID string) (*channelapp.UserPermissions, error) {
	if err := channelAppExecutionChannel(resolved, channelID); err != nil {
		return nil, err
	}
	if userID == "" || !CanReadChannelByUserId(userID, channelID) {
		return nil, channelapp.NewError(channelapp.CodePermissionDenied, "channel access denied")
	}
	var member model.WorldMemberModel
	if err := model.GetDB().Select("role").Where("world_id = ? AND user_id = ?", resolved.Instance.WorldID, userID).Limit(1).Find(&member).Error; err != nil {
		return nil, channelapp.NewError(channelapp.CodeInternal, "membership lookup failed")
	}
	return &channelapp.UserPermissions{
		WorldRole:        member.Role,
		CanManageWorld:   member.Role == model.WorldRoleOwner || member.Role == model.WorldRoleAdmin || pm.CanWithSystemRole(userID, pm.PermModAdmin),
		CanManageChannel: CanManageChannelAppInstances(userID, channelID),
		CanSendMessage: pm.CanWithChannelRole(userID, channelID, pm.PermFuncChannelTextSend, pm.PermFuncChannelTextSendAll) &&
			ChannelDiscussionCheckSend(userID, channelID, false) == nil,
	}, nil
}

// channelAppHost binds one runtime generation to its world app. Every call
// re-reads the world root, so disabling, archiving, approval changes and
// code updates take effect on the next Host operation.
type channelAppHost struct {
	instanceID string
	worldAppID string
	worldID    string
	generation string
	scope      ChannelExtensionScope
	owner      model.ChannelExtensionStorageOwner
	ownerChan  string
	secrets    atomic.Value // []string, for log masking
	logWindow  atomic.Int64
	logCount   atomic.Int64
}

func newChannelAppHost(resolved *ResolvedChannelApp) *channelAppHost {
	host := &channelAppHost{
		instanceID: resolved.Instance.ID, worldAppID: resolved.WorldApp.ID, worldID: resolved.Instance.WorldID,
		generation: resolved.Generation, scope: ChannelExtensionScope{Type: model.ChannelExtensionScopeApp, ID: resolved.Instance.ID},
		owner: resolved.StorageOwner(), ownerChan: resolved.Instance.ChannelID,
	}
	host.secrets.Store(channelAppSecretValues(resolved.WorldApp))
	return host
}

func channelAppSecretValues(app *model.WorldChannelAppModel) []string {
	secrets := map[string]string{}
	if app != nil && app.SecretsJSON != "" {
		_ = json.Unmarshal([]byte(app.SecretsJSON), &secrets)
	}
	values := []string{}
	for _, value := range secrets {
		if len(value) >= 4 {
			values = append(values, value)
		}
	}
	return values
}

// current revalidates the persisted authorization root of this generation.
func (h *channelAppHost) current() (*ResolvedChannelApp, error) {
	resolved, err := ResolveChannelAppInstance(h.instanceID)
	if err != nil || resolved == nil {
		return nil, channelapp.NewError(channelapp.CodeContextChanged, "app instance is no longer available")
	}
	if !resolved.WorldApp.Enabled || resolved.Generation != h.generation || resolved.Manifest.Backend == nil {
		return nil, channelapp.NewError(channelapp.CodeContextChanged, "app generation changed")
	}
	if err := requireActiveWorld(resolved.Instance.WorldID); err != nil {
		return nil, channelapp.NewError(channelapp.CodeContextChanged, "world is not active")
	}
	h.secrets.Store(channelAppSecretValues(resolved.WorldApp))
	return resolved, nil
}

// ChannelAppBackendCapabilitiesFor is backend declaration ∩ world approval.
func ChannelAppBackendCapabilitiesFor(resolved *ResolvedChannelApp) []string {
	result := []string{}
	if resolved == nil || resolved.Manifest.Backend == nil {
		return result
	}
	for _, capability := range resolved.Manifest.Backend.Capabilities {
		if stringSetContains(resolved.Approved, capability) {
			result = append(result, capability)
		}
	}
	return result
}

func (h *channelAppHost) Call(ctx context.Context, exec *channelapp.Execution, op string, args json.RawMessage) (json.RawMessage, error) {
	if !exec.Alive() {
		return nil, channelapp.NewError(channelapp.CodeSessionExpired, "execution has ended")
	}
	resolved, err := h.current()
	if err != nil {
		return nil, err
	}
	if info := exec.Info(); info.Kind == channelapp.ExecutionDelegated {
		if err := checkChannelAppDelegation(info, h.instanceID, h.generation); err != nil {
			return nil, err
		}
	}
	if channelapp.IsInteropOp(op) || op == channelapp.OpInteropPublish {
		return channelAppInteropHostOp(ctx, h, resolved, exec, op, args)
	}
	capabilities := ChannelAppBackendCapabilitiesFor(resolved)
	if capability, ok := channelAppOpCapability[op]; ok && !stringSetContains(capabilities, capability) {
		return nil, channelapp.NewError(channelapp.CodeCapabilityDenied, "%s is not approved for this app", capability)
	}
	var input map[string]json.RawMessage
	if len(args) > 0 {
		if err := json.Unmarshal(args, &input); err != nil {
			return nil, channelapp.NewError(channelapp.CodeInvalidParams, "arguments must be an object")
		}
	}
	text := func(name string) string {
		var value string
		_ = json.Unmarshal(input[name], &value)
		return strings.TrimSpace(value)
	}
	info := exec.Info()
	switch op {
	case channelapp.OpCapabilitiesList:
		return json.Marshal(capabilities)
	case channelapp.OpPermissionsGet, channelapp.OpMembersOnline:
		if op == channelapp.OpPermissionsGet && info.Kind == channelapp.ExecutionDelegated {
			p, err := interopUserPermissions(resolved, info.UserID, info.ChannelID)
			if err != nil {
				return nil, err
			}
			return json.Marshal(p)
		}
		if info.Kind != channelapp.ExecutionForeground || info.UserID == "" || info.Lease == "" {
			return nil, channelapp.NewError(channelapp.CodeUserContextRequired, "foreground execution required")
		}
		if op == channelapp.OpPermissionsGet {
			p, err := channelAppUserPermissions(resolved, info.UserID, info.ChannelID)
			if err != nil {
				return nil, err
			}
			return json.Marshal(p)
		}
		port, ok := channelAppForegroundPort().(channelAppPresencePort)
		if !ok {
			return nil, channelapp.NewError(channelapp.CodeNotSupported, "online members unavailable")
		}
		return port.ListOnline(ctx, info.Lease, info.UserID, info.ChannelID, h.instanceID, h.generation)
	case channelapp.OpStorageGet:
		item, err := model.ChannelExtensionStorageGetForOwner(h.owner, text("key"))
		if err != nil {
			return nil, channelAppStorageError(err)
		}
		if item == nil {
			return json.RawMessage("null"), nil
		}
		return json.Marshal(item)
	case channelapp.OpStorageSnapshot:
		ns, items, err := model.ChannelExtensionStorageSnapshotForOwner(h.owner)
		if err != nil {
			return nil, channelAppStorageError(err)
		}
		return json.Marshal(map[string]any{"seq": ns.Seq, "documents": items})
	case channelapp.OpStorageList:
		prefix, cursor := text("prefix"), text("cursor")
		if len(prefix) > model.EmbedStorageKeyMax || len(cursor) > model.EmbedStorageKeyMax {
			return nil, channelapp.NewError(channelapp.CodeInvalidParams, "prefix or cursor too long")
		}
		limit := 0
		_ = json.Unmarshal(input["limit"], &limit)
		ns, items, err := model.ChannelExtensionStorageListForOwner(h.owner, prefix, cursor, limit)
		if err != nil {
			return nil, channelAppStorageError(err)
		}
		if limit <= 0 || limit > 256 {
			limit = 256
		}
		next := ""
		if len(items) > 0 && len(items) == limit {
			next = items[len(items)-1].Key
		}
		return json.Marshal(map[string]any{"seq": ns.Seq, "items": items, "cursor": next, "next": next})
	case channelapp.OpStorageSet:
		ifRevision, err := channelAppOptionalRevision(input["ifRevision"])
		if err != nil {
			return nil, err
		}
		expiresAt, err := channelAppExpiresAt(input["expiresAt"])
		if err != nil {
			return nil, err
		}
		mutation, err := model.ChannelExtensionStorageSetForOwner(h.owner, text("key"), input["value"], ifRevision, h.actor(info), expiresAt)
		if err != nil {
			return nil, channelAppStorageError(err)
		}
		if mutation == nil || mutation.Item == nil || mutation.Namespace == nil {
			return nil, channelapp.NewError(channelapp.CodeInternal, "storage write failed")
		}
		if notifier := channelAppNotifierPort(); notifier != nil {
			notifier.StorageChanged(h.owner, h.ownerChan, h.scope, mutation.Namespace.Seq, mutation.Item, "set")
		}
		return json.Marshal(mutation.Item)
	case channelapp.OpStorageDelete:
		ifRevision, err := channelAppOptionalRevision(input["ifRevision"])
		if err != nil {
			return nil, err
		}
		mutation, err := model.ChannelExtensionStorageDeleteForOwner(h.owner, text("key"), ifRevision, h.actor(info))
		if err != nil {
			return nil, channelAppStorageError(err)
		}
		if mutation == nil || mutation.Namespace == nil {
			return nil, channelapp.NewError(channelapp.CodeInternal, "storage delete failed")
		}
		if mutation.Deleted && mutation.Item != nil {
			if notifier := channelAppNotifierPort(); notifier != nil {
				notifier.StorageChanged(h.owner, h.ownerChan, h.scope, mutation.Namespace.Seq, mutation.Item, "delete")
			}
		}
		result := map[string]any{"key": text("key"), "seq": mutation.Namespace.Seq, "deleted": mutation.Deleted}
		if mutation.Item != nil {
			result["revision"] = mutation.Item.Revision
		}
		return json.Marshal(result)
	case channelapp.OpEventsPublish, channelapp.OpEventsPublishChannel, channelapp.OpEventsPublishTo:
		topic := text("topic")
		if cap := ChannelAppStreamCapability(topic); cap != "" && (op == channelapp.OpEventsPublish || !stringSetContains(capabilities, cap)) {
			return nil, channelapp.NewError(channelapp.CodeCapabilityDenied, "stream must be approved and channel-scoped")
		}
		if !ChannelEmbedTopicPattern.MatchString(topic) || ChannelAppReservedTopic(topic) {
			return nil, channelapp.NewError(channelapp.CodeInvalidParams, "invalid or reserved topic")
		}
		raw := input["payload"]
		if len(raw) == 0 {
			raw = json.RawMessage("null")
		}
		if len(raw) > 16*1024 {
			return nil, channelapp.NewError(channelapp.CodePayloadTooLarge, "event payload is too large")
		}
		var payload any
		_ = json.Unmarshal(raw, &payload)
		eventID := utils.NewID()
		notifier := channelAppNotifierPort()
		if op != channelapp.OpEventsPublish {
			if err := channelAppExecutionChannel(resolved, info.ChannelID); err != nil {
				return nil, err
			}
			target := ""
			if op == channelapp.OpEventsPublishTo {
				target = text("userId")
				if target == "" || len(target) > 100 {
					return nil, channelapp.NewError(channelapp.CodeInvalidParams, "invalid recipient")
				}
			}
			scoped, ok := notifier.(channelAppScopedNotifier)
			if !ok {
				return nil, channelapp.NewError(channelapp.CodeNotSupported, "scoped events unavailable")
			}
			scoped.ChannelEvent(h.owner, info.ChannelID, h.scope, eventID, topic, payload, target, info.UserID)
		} else if notifier != nil {
			notifier.EventPublished(h.owner, h.ownerChan, h.scope, eventID, topic, payload)
		}
		return json.Marshal(map[string]any{"eventId": eventID})
	case channelapp.OpConfigGet:
		config := channelAppEffectiveConfig(resolved)
		if key := text("key"); key != "" {
			if value, ok := config[key]; ok {
				return json.Marshal(value)
			}
			return json.RawMessage("null"), nil
		}
		return json.Marshal(config)
	case channelapp.OpSecretsGet:
		key := text("key")
		field, ok := resolved.Manifest.ConfigSchema[key]
		if !ok || !field.Secret {
			return nil, channelapp.NewError(channelapp.CodeInvalidParams, "unknown secret %q", key)
		}
		secrets := map[string]string{}
		if resolved.WorldApp.SecretsJSON != "" {
			_ = json.Unmarshal([]byte(resolved.WorldApp.SecretsJSON), &secrets)
		}
		if value, ok := secrets[key]; ok && value != "" {
			return json.Marshal(value)
		}
		return json.RawMessage("null"), nil
	case channelapp.OpChannelGet:
		if info.ChannelID == "" {
			return nil, channelapp.NewError(channelapp.CodeChannelContextRequired, "this execution has no channel")
		}
		channel, err := model.ChannelGet(info.ChannelID)
		if err != nil || channel == nil || channel.WorldID != h.worldID || channel.Status != model.ChannelStatusActive {
			return nil, channelapp.NewError(channelapp.CodeContextChanged, "channel is not available")
		}
		return json.Marshal(map[string]any{"id": channel.ID, "name": channel.Name, "worldId": channel.WorldID})
	case channelapp.OpMessagesSend:
		if info.Kind != channelapp.ExecutionForeground || info.UserID == "" || info.Lease == "" {
			return nil, channelapp.NewError(channelapp.CodeUserContextRequired, "messages.send requires a foreground execution")
		}
		port := channelAppForegroundPort()
		if port == nil {
			return nil, channelapp.NewError(channelapp.CodeNotSupported, "foreground actions are unavailable")
		}
		message := ChannelAppForegroundMessage{
			Lease: info.Lease, UserID: info.UserID, ChannelID: info.ChannelID, InstanceID: h.instanceID, Generation: h.generation,
			ExecutionID: info.ID, ActionSeq: exec.NextActionSeq(), Text: text("text"), ReplyTo: text("replyTo"),
			IdentityID: text("identityId"), IdentityVariantID: text("identityVariantId"), ICMode: text("icMode"),
		}
		if message.Text == "" || len(message.Text) > 10000 {
			return nil, channelapp.NewError(channelapp.CodeInvalidParams, "text must be 1-10000 bytes")
		}
		if message.ICMode != "" && message.ICMode != "ic" && message.ICMode != "ooc" {
			return nil, channelapp.NewError(channelapp.CodeInvalidParams, "icMode must be ic or ooc")
		}
		return port.SendMessage(ctx, message)
	case channelapp.OpNetFetch:
		if text("url") == "sealchat:platform-backend" {
			id, platform := strings.CutPrefix(resolved.WorldApp.TemplateRef, "platform:")
			if !platform {
				return nil, channelapp.NewError(channelapp.CodePermissionDenied, "platform template required")
			}
			template, err := templateBackendRecord(id)
			if err != nil || !template.Enabled || template.Archived {
				return nil, channelapp.NewError(channelapp.CodeContextChanged, "platform template unavailable")
			}
			if template.ReverseBackendHash != "" {
				if !stringSetContains(capabilities, "platform.reverse") {
					return nil, channelapp.NewError(channelapp.CodeCapabilityDenied, "platform.reverse is not approved")
				}
				return callReverseBackend(ctx, template, resolved, info.ChannelID, args)
			}
			m := channelAppRuntimes
			m.mu.Lock()
			backend, ok := m.backends[resolved.WorldApp.TemplateRef]
			m.mu.Unlock()
			if !ok {
				return nil, channelapp.NewError(channelapp.CodePermissionDenied, "no platform backend bound to this template")
			}
			return backend.call(ctx, resolved, info.ChannelID, args)
		}
		return channelAppFetch(ctx, channelAppNetworkOrigins(resolved), args)
	case channelapp.OpExternalWSSend, channelapp.OpExternalWSClose:
		if !stringSetContains(capabilities, channelapp.TargetExternalWS) {
			return nil, channelapp.NewError(channelapp.CodeCapabilityDenied, "external.ws is not approved for this app")
		}
		return channelAppExternalSocketOp(h.instanceID, op, input)
	}
	return nil, channelapp.NewError(channelapp.CodeNotSupported, "%s is not supported by the backend host", op)
}

func (h *channelAppHost) Connect(ctx context.Context, exec *channelapp.Execution, args json.RawMessage, deliver func(channelapp.SocketEvent)) (channelapp.Socket, error) {
	if !exec.Alive() {
		return nil, channelapp.NewError(channelapp.CodeSessionExpired, "execution has ended")
	}
	if info := exec.Info(); info.Kind == channelapp.ExecutionDelegated {
		if err := checkChannelAppDelegation(info, h.instanceID, h.generation); err != nil {
			return nil, err
		}
	}
	resolved, err := h.current()
	if err != nil {
		return nil, err
	}
	if !stringSetContains(ChannelAppBackendCapabilitiesFor(resolved), "net.websocket") {
		return nil, channelapp.NewError(channelapp.CodeCapabilityDenied, "net.websocket is not approved for this app")
	}
	return channelAppConnect(ctx, channelAppNetworkOrigins(resolved), args, deliver)
}

// Log records app output with instance/execution ids. Output is rate limited
// and configured secret values are masked; this is not a DLP system.
func (h *channelAppHost) Log(exec *channelapp.Execution, level, message string) {
	now := time.Now().Unix()
	if h.logWindow.Swap(now) != now {
		h.logCount.Store(0)
	}
	if h.logCount.Add(1) > 20 {
		return
	}
	if values, ok := h.secrets.Load().([]string); ok {
		for _, value := range values {
			message = strings.ReplaceAll(message, value, "***")
		}
	}
	executionID := ""
	if exec != nil {
		executionID = exec.Info().ID
	}
	log.Printf("channel-app: instance=%s generation=%s execution=%s level=%s %s", h.instanceID, h.generation, executionID, level, channelAppLogSanitizer.ReplaceAllString(message, " "))
}

var channelAppLogSanitizer = regexp.MustCompile(`[\r\n\t]+`)

func (h *channelAppHost) actor(info channelapp.ExecutionInfo) string {
	if (info.Kind == channelapp.ExecutionForeground || info.Kind == channelapp.ExecutionDelegated) && info.UserID != "" {
		return info.UserID
	}
	return "channel_app:" + h.instanceID
}

func channelAppNetworkOrigins(resolved *ResolvedChannelApp) []string {
	if resolved == nil || resolved.Manifest.Network == nil {
		return nil
	}
	return resolved.Manifest.Network.Origins
}

// channelAppEffectiveConfig returns non-secret config with schema defaults.
func channelAppEffectiveConfig(resolved *ResolvedChannelApp) map[string]any {
	stored := map[string]any{}
	if resolved.WorldApp.ConfigJSON != "" {
		_ = json.Unmarshal([]byte(resolved.WorldApp.ConfigJSON), &stored)
	}
	result := map[string]any{}
	for key, field := range resolved.Manifest.ConfigSchema {
		if field.Secret {
			continue
		}
		if value, ok := stored[key]; ok {
			result[key] = value
		} else if field.Default != nil {
			result[key] = field.Default
		}
	}
	return result
}

// channelAppMissingConfig lists required config or secrets without a value.
func channelAppMissingConfig(resolved *ResolvedChannelApp) []string {
	config := channelAppEffectiveConfig(resolved)
	secrets := map[string]string{}
	if resolved.WorldApp.SecretsJSON != "" {
		_ = json.Unmarshal([]byte(resolved.WorldApp.SecretsJSON), &secrets)
	}
	missing := []string{}
	for key, field := range resolved.Manifest.ConfigSchema {
		if !field.Required {
			continue
		}
		if field.Secret && secrets[key] == "" {
			missing = append(missing, key)
		} else if _, ok := config[key]; !field.Secret && !ok {
			missing = append(missing, key)
		}
	}
	return missing
}

var channelAppConflictRevision = regexp.MustCompile(`currentRevision=(\d+)`)

func channelAppStorageError(err error) error {
	typed := channelapp.AsError(err)
	if typed.Code == channelapp.CodeRevisionConflict {
		if match := channelAppConflictRevision.FindStringSubmatch(err.Error()); len(match) == 2 {
			if current, parseErr := strconv.ParseUint(match[1], 10, 64); parseErr == nil {
				typed = &channelapp.Error{Code: typed.Code, Message: typed.Message, Details: map[string]any{"currentRevision": current}}
			}
		}
	}
	return typed
}

func channelAppOptionalRevision(raw json.RawMessage) (*uint64, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var value uint64
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, channelapp.NewError(channelapp.CodeInvalidParams, "ifRevision must be a non-negative integer")
	}
	return &value, nil
}

func channelAppExpiresAt(raw json.RawMessage) (*time.Time, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var millis int64
	if err := json.Unmarshal(raw, &millis); err == nil {
		value := time.UnixMilli(millis)
		return &value, nil
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		if value, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(text)); err == nil {
			return &value, nil
		}
	}
	return nil, channelapp.NewError(channelapp.CodeInvalidParams, "expiresAt must be RFC3339 or Unix milliseconds")
}
