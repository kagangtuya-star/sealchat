package service

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"sync"
	"time"

	"sealchat/model"
	"sealchat/pkg/channelapp"
	"sealchat/utils"
)

// ---- bindings ----

type ChannelAppInteropBindingDTO struct {
	Alias            string                      `json:"alias"`
	Level            string                      `json:"level"`
	SourceInstanceID string                      `json:"sourceInstanceId"`
	TargetAppID      string                      `json:"targetAppId"`
	TargetInstanceID string                      `json:"targetInstanceId"`
	Status           string                      `json:"status"`
	Target           *ChannelAppInteropCandidate `json:"target,omitempty"`
	UpdatedAt        int64                       `json:"updatedAt"`
}

func interopBindingLevel(item *model.ChannelAppInteropBindingModel) string {
	if item.UserID == "" {
		return ChannelAppInteropBindingInstance
	}
	return ChannelAppInteropBindingPersonal
}

func interopLookupBinding(c *ChannelAppInteropCaller, alias string) (*model.ChannelAppInteropBindingModel, string, error) {
	source := interopBindingSourceID(c)
	if source == "" {
		return nil, "", interopErr(channelapp.CodeInvalidParams, "binding resolution requires a source instance")
	}
	if !channelAppInteropAliasPattern.MatchString(alias) {
		return nil, "", interopErr(channelapp.CodeInvalidParams, "invalid binding alias")
	}
	if err := interopRequireBindingSource(c, source); err != nil {
		return nil, "", err
	}
	personal, err := model.ChannelAppInteropBindingGet(source, c.UserID, alias)
	if err != nil {
		return nil, "", interopErr(channelapp.CodeInternal, "binding lookup failed")
	}
	if personal != nil {
		return personal, ChannelAppInteropBindingPersonal, nil
	}
	shared, err := model.ChannelAppInteropBindingGet(source, "", alias)
	if err != nil {
		return nil, "", interopErr(channelapp.CodeInternal, "binding lookup failed")
	}
	if shared != nil {
		return shared, ChannelAppInteropBindingInstance, nil
	}
	return nil, "", nil
}

// interopBindingFresh reports APP_BINDING_STALE when the bound instance no
// longer exists or no longer belongs to the bound app in this world. A
// stale binding is never redirected to another instance.
func interopBindingFresh(c *ChannelAppInteropCaller, binding *model.ChannelAppInteropBindingModel) error {
	stale := interopErrDetails(channelapp.CodeAppBindingStale, "the bound instance no longer exists; choose a new instance",
		map[string]any{"binding": binding.Alias, "appId": binding.TargetAppID, "level": interopBindingLevel(binding)})
	instance, err := model.ChannelAppInstanceGet(binding.TargetInstanceID)
	if err != nil {
		return interopErr(channelapp.CodeInternal, "instance lookup failed")
	}
	if instance == nil || instance.WorldID != c.WorldID || instance.WorldAppID == "" {
		return stale
	}
	root, err := model.WorldChannelAppGetByID(instance.WorldAppID)
	if err != nil || root == nil || root.AppID != binding.TargetAppID || root.WorldID != c.WorldID {
		return stale
	}
	return nil
}

// interopRequireBindingSource: the binding source must be an app instance
// of this world the user can access (MCP callers name it explicitly).
func interopRequireBindingSource(c *ChannelAppInteropCaller, sourceID string) error {
	if c.Type == ChannelAppInteropCallerApp {
		return nil
	}
	instance, err := model.ChannelAppInstanceGet(sourceID)
	if err != nil || instance == nil || instance.WorldID != c.WorldID || instance.WorldAppID == "" || !interopInstanceAccessible(c.UserID, instance) {
		return interopErrDetails(channelapp.CodeInstanceNotFound, "source instance not found", map[string]any{"instanceId": sourceID})
	}
	return nil
}

func interopCanManageSource(c *ChannelAppInteropCaller, sourceID string) bool {
	instance, err := model.ChannelAppInstanceGet(sourceID)
	if err != nil || instance == nil {
		return false
	}
	if canManageWorldChannelApps(c.UserID, instance.WorldID) {
		return true
	}
	return instance.AppScope == model.ChannelAppScopeChannel && CanManageChannelAppInstances(c.UserID, instance.ChannelID)
}

func interopBindingDTO(c *ChannelAppInteropCaller, item *model.ChannelAppInteropBindingModel) ChannelAppInteropBindingDTO {
	dto := ChannelAppInteropBindingDTO{Alias: item.Alias, Level: interopBindingLevel(item), SourceInstanceID: item.SourceInstanceID,
		TargetAppID: item.TargetAppID, TargetInstanceID: item.TargetInstanceID, Status: "ok", UpdatedAt: item.UpdatedAt.UnixMilli()}
	if err := interopBindingFresh(c, item); err != nil {
		dto.Status = "stale"
		return dto
	}
	instance, _ := model.ChannelAppInstanceGet(item.TargetInstanceID)
	if instance == nil || !interopInstanceAccessible(c.UserID, instance) {
		dto.Status = "inaccessible"
		dto.TargetInstanceID = ""
		return dto
	}
	candidate := interopCandidate(item.TargetAppID, instance)
	dto.Target = &candidate
	return dto
}

func ListChannelAppInteropBindings(ctx context.Context, c *ChannelAppInteropCaller) ([]ChannelAppInteropBindingDTO, error) {
	if err := c.validate(); err != nil {
		return nil, err
	}
	source := interopBindingSourceID(c)
	if source == "" {
		return nil, interopErr(channelapp.CodeInvalidParams, "sourceInstanceId is required")
	}
	if err := interopRequireBindingSource(c, source); err != nil {
		return nil, err
	}
	items, err := model.ChannelAppInteropBindingList(source, c.UserID)
	if err != nil {
		return nil, interopErr(channelapp.CodeInternal, "binding lookup failed")
	}
	result := make([]ChannelAppInteropBindingDTO, 0, len(items))
	for _, item := range items {
		result = append(result, interopBindingDTO(c, item))
	}
	return result, nil
}

func interopBindingLevelUser(c *ChannelAppInteropCaller, level string) (string, error) {
	switch level {
	case "", ChannelAppInteropBindingPersonal:
		return c.UserID, nil
	case ChannelAppInteropBindingInstance:
		return "", nil
	}
	return "", interopErr(channelapp.CodeInvalidParams, "level must be personal or instance")
}

// SetChannelAppInteropBinding stores alias → target instance. The target is
// resolved and checked as the current user; an instance-level binding needs
// management rights over the source instance. Only the reference is stored.
func SetChannelAppInteropBinding(ctx context.Context, c *ChannelAppInteropCaller, alias string, target ChannelAppInteropTarget, level string) (dto *ChannelAppInteropBindingDTO, err error) {
	started := time.Now()
	var res *interopResolution
	defer func() { interopAudit(c, res, "binding.set", alias, "", started, err) }()
	if !channelAppInteropAliasPattern.MatchString(alias) {
		return nil, interopErr(channelapp.CodeInvalidParams, "invalid binding alias")
	}
	if c.Type == ChannelAppInteropCallerMCP && (c.Scopes == nil || !c.Scopes.InvokeWrite) {
		return nil, &ChannelAppInteropScopeError{Scope: "channel_app:invoke:write"}
	}
	userID, err := interopBindingLevelUser(c, level)
	if err != nil {
		return nil, err
	}
	target.Binding = ""
	if res, err = resolveChannelAppInterop(c, target); err != nil {
		return nil, err
	}
	source := interopBindingSourceID(c)
	if source == "" {
		return nil, interopErr(channelapp.CodeInvalidParams, "sourceInstanceId is required")
	}
	if err := interopRequireBindingSource(c, source); err != nil {
		return nil, err
	}
	if userID == "" && !interopCanManageSource(c, source) {
		return nil, interopErr(channelapp.CodePermissionDenied, "instance bindings require managing the source instance")
	}
	item, err := model.ChannelAppInteropBindingUpsert(&model.ChannelAppInteropBindingModel{
		WorldID: c.WorldID, SourceInstanceID: source, UserID: userID, Alias: alias,
		TargetAppID: res.Target.WorldApp.AppID, TargetInstanceID: res.Target.Instance.ID, UpdatedBy: c.UserID,
	})
	if errors.Is(err, model.ErrChannelAppInteropBindingQuota) {
		return nil, interopErr(channelapp.CodeQuotaExceeded, "too many bindings")
	}
	if err != nil {
		return nil, interopErr(channelapp.CodeInternal, "binding write failed")
	}
	result := interopBindingDTO(c, item)
	return &result, nil
}

func DeleteChannelAppInteropBinding(ctx context.Context, c *ChannelAppInteropCaller, alias, level string) (deleted bool, err error) {
	started := time.Now()
	defer func() { interopAudit(c, nil, "binding.delete", alias, "", started, err) }()
	if c.Type == ChannelAppInteropCallerMCP && (c.Scopes == nil || !c.Scopes.InvokeWrite) {
		return false, &ChannelAppInteropScopeError{Scope: "channel_app:invoke:write"}
	}
	if err = c.validate(); err != nil {
		return false, err
	}
	if !channelAppInteropAliasPattern.MatchString(alias) {
		return false, interopErr(channelapp.CodeInvalidParams, "invalid binding alias")
	}
	userID, err := interopBindingLevelUser(c, level)
	if err != nil {
		return false, err
	}
	source := interopBindingSourceID(c)
	if source == "" {
		return false, interopErr(channelapp.CodeInvalidParams, "sourceInstanceId is required")
	}
	if err = interopRequireBindingSource(c, source); err != nil {
		return false, err
	}
	if userID == "" && !interopCanManageSource(c, source) {
		return false, interopErr(channelapp.CodePermissionDenied, "instance bindings require managing the source instance")
	}
	deleted, err = model.ChannelAppInteropBindingDelete(source, userID, alias)
	if err != nil {
		return false, interopErr(channelapp.CodeInternal, "binding delete failed")
	}
	return deleted, nil
}

// ---- events ----

// ChannelAppInteropEvent is one event published by a target app.
type ChannelAppInteropEvent struct {
	EventID          string          `json:"eventId"`
	WorldID          string          `json:"-"`
	AppID            string          `json:"appId"`
	InstanceID       string          `json:"instanceId"`
	Topic            string          `json:"topic"`
	Payload          json.RawMessage `json:"payload"`
	At               int64           `json:"at"`
	TargetGeneration string          `json:"-"`
}

// ChannelAppInteropNotifier delivers interop events to frontend
// subscriptions (implemented by the WebSocket layer).
type ChannelAppInteropNotifier interface {
	InteropEventPublished(event ChannelAppInteropEvent)
}

// ChannelAppInteropSubscription is the authorized state of one frontend
// subscription. Delivery re-checks it with ChannelAppInteropSubscriptionValid.
type ChannelAppInteropSubscription struct {
	ExecChannelID    string `json:"-"`
	UserID           string `json:"-"`
	WorldID          string `json:"-"`
	ChannelID        string `json:"-"`
	SourceInstanceID string `json:"sourceInstanceId"`
	SourceGeneration string `json:"-"`
	TargetAppID      string `json:"appId"`
	TargetInstanceID string `json:"instanceId"`
	TargetGeneration string `json:"-"`
	Topic            string `json:"topic"`
}

func interopAuthorizeEvent(res *interopResolution, topic string) error {
	if !ChannelEmbedTopicPattern.MatchString(topic) || !stringSetContains(interopExports(res.Target).Events, topic) {
		return interopErrDetails(channelapp.CodeAppEventDenied, "the event is not exported", map[string]any{"appId": res.Target.WorldApp.AppID, "topic": topic})
	}
	if !interopHasCapability(res.Target, ChannelAppInteropExportCapability("events", topic)) {
		return interopErrDetails(channelapp.CodeCapabilityDenied, "the target app's event export is not approved", map[string]any{"side": "target", "topic": topic})
	}
	c := res.Caller
	if c.Type != ChannelAppInteropCallerApp {
		return interopErr(channelapp.CodeNotSupported, "only app sessions can subscribe to app events")
	}
	if !interopHasCapability(c.Source, ChannelAppInteropImportCapability(res.Target.WorldApp.AppID, "events", topic)) {
		return interopErrDetails(channelapp.CodeCapabilityDenied, "the calling app's event import is not approved", map[string]any{"side": "source", "topic": topic})
	}
	_, err := res.interopRequireUser(false)
	return err
}

// SubscribeChannelAppInteropEvent authorizes a frontend subscription.
func SubscribeChannelAppInteropEvent(ctx context.Context, c *ChannelAppInteropCaller, target ChannelAppInteropTarget, topic string) (*ChannelAppInteropSubscription, error) {
	res, err := resolveChannelAppInterop(c, target)
	if err != nil {
		return nil, err
	}
	if err := interopAuthorizeEvent(res, topic); err != nil {
		return nil, err
	}
	return &ChannelAppInteropSubscription{
		UserID: c.UserID, WorldID: c.WorldID, ChannelID: c.ChannelID, ExecChannelID: res.ExecChannelID,
		SourceInstanceID: c.Source.Instance.ID, SourceGeneration: c.Source.Generation,
		TargetAppID: res.Target.WorldApp.AppID, TargetInstanceID: res.Target.Instance.ID, TargetGeneration: res.Target.Generation, Topic: topic,
	}, nil
}

// ChannelAppInteropSubscriptionValid re-authorizes a subscription at
// delivery time: both apps keep their generation (no update, disable or
// approval change), and the user can still read the target.
func ChannelAppInteropSubscriptionValid(sub *ChannelAppInteropSubscription, event ChannelAppInteropEvent) bool {
	if sub == nil || sub.TargetInstanceID != event.InstanceID || sub.Topic != event.Topic || sub.TargetGeneration != event.TargetGeneration {
		return false
	}
	source, err := ResolveChannelAppInstance(sub.SourceInstanceID)
	if err != nil || source == nil || source.Generation != sub.SourceGeneration {
		return false
	}
	caller := &ChannelAppInteropCaller{Type: ChannelAppInteropCallerApp, UserID: sub.UserID, WorldID: sub.WorldID, ChannelID: sub.ChannelID, Source: source}
	res, err := resolveChannelAppInterop(caller, ChannelAppInteropTarget{AppID: sub.TargetAppID, InstanceID: sub.TargetInstanceID, ChannelID: sub.ExecChannelID})
	if err != nil || res.Target.Generation != sub.TargetGeneration {
		return false
	}
	return interopAuthorizeEvent(res, sub.Topic) == nil
}

var channelAppInteropEventRate = struct {
	sync.Mutex
	windows map[string]*channelAppInteropRateWindow
}{windows: map[string]*channelAppInteropRateWindow{}}

type channelAppInteropRateWindow struct {
	start time.Time
	count int
}

const channelAppInteropEventsPerSecond = 20

func channelAppInteropEventAllow(instanceID string) bool {
	rate := &channelAppInteropEventRate
	rate.Lock()
	defer rate.Unlock()
	now := time.Now()
	window := rate.windows[instanceID]
	if window == nil || now.Sub(window.start) >= time.Second {
		if len(rate.windows) > 4096 {
			rate.windows = map[string]*channelAppInteropRateWindow{}
		}
		window = &channelAppInteropRateWindow{start: now}
		rate.windows[instanceID] = window
	}
	window.count++
	return window.count <= channelAppInteropEventsPerSecond
}

// PublishChannelAppInteropEvent publishes an exported event of publisher.
// Frontend subscribers get it through the notifier (re-authorized per
// delivery); importing backends get a background execution without a user.
// Delivery is best effort: no log, replay or exactly-once.
func PublishChannelAppInteropEvent(publisher *ResolvedChannelApp, topic string, payload json.RawMessage) (*ChannelAppInteropEvent, error) {
	if publisher == nil || !publisher.WorldApp.Enabled {
		return nil, interopErr(channelapp.CodeContextChanged, "app is not available")
	}
	if !ChannelEmbedTopicPattern.MatchString(topic) || !stringSetContains(interopExports(publisher).Events, topic) {
		return nil, interopErrDetails(channelapp.CodeAppEventDenied, "the event is not exported", map[string]any{"topic": topic})
	}
	if !interopHasCapability(publisher, ChannelAppInteropExportCapability("events", topic)) {
		return nil, interopErrDetails(channelapp.CodeCapabilityDenied, "the event export is not approved", map[string]any{"topic": topic})
	}
	payload = json.RawMessage(strings.TrimSpace(string(payload)))
	if len(payload) == 0 {
		payload = json.RawMessage("null")
	}
	if len(payload) > channelAppInteropEventPayload || !json.Valid(payload) {
		return nil, interopErr(channelapp.CodePayloadTooLarge, "event payload must be JSON of at most %d bytes", channelAppInteropEventPayload)
	}
	if !channelAppInteropEventAllow(publisher.Instance.ID) {
		return nil, interopErr(channelapp.CodeRateLimited, "too many interop events")
	}
	event := ChannelAppInteropEvent{EventID: "iev_" + utils.NewID(), WorldID: publisher.Instance.WorldID, AppID: publisher.WorldApp.AppID,
		InstanceID: publisher.Instance.ID, Topic: topic, Payload: payload, At: time.Now().UnixMilli(), TargetGeneration: publisher.Generation}
	if notifier, ok := channelAppNotifierPort().(ChannelAppInteropNotifier); ok {
		notifier.InteropEventPublished(event)
	}
	channelAppDispatchInteropEvent(event)
	return &event, nil
}

// channelAppDispatchInteropEvent runs sealchat.interop.on handlers of
// importing backends in the same world as background executions.
func channelAppDispatchInteropEvent(event ChannelAppInteropEvent) {
	m := channelAppRuntimes
	publisher, err := ResolveChannelAppInstance(event.InstanceID)
	if err != nil || !publisher.WorldApp.Enabled || publisher.Generation != event.TargetGeneration {
		return
	}
	roots, err := model.WorldChannelAppList(event.WorldID)
	if err != nil {
		return
	}
	input, _ := json.Marshal(event)
	handler := channelapp.InteropEventTopic(event.AppID, event.Topic)
	for _, root := range roots {
		if !root.Enabled || root.AppID == event.AppID {
			continue
		}
		instances, err := model.ChannelAppInstanceList(root.ID)
		if err != nil {
			continue
		}
		for _, instance := range instances {
			resolved, err := resolveChannelAppWithRoot(instance, root)
			if err != nil || resolved.Manifest.Backend == nil || channelAppInvocable(resolved) != nil ||
				!interopHasCapability(resolved, ChannelAppInteropImportCapability(event.AppID, "events", event.Topic)) {
				continue
			}
			spec, ok := interopImport(resolved, event.AppID)
			if !ok || !ChannelAppInteropVersionSatisfies(spec.APIVersion, interopAPIVersion(publisher)) {
				continue
			}
			select {
			case m.events <- struct{}{}:
			default:
				log.Printf("channel-app: interop event %s dropped for instance=%s (dispatch queue full)", event.Topic, instance.ID)
				continue
			}
			m.wg.Add(1)
			go func(resolved *ResolvedChannelApp) {
				defer m.wg.Done()
				defer func() { <-m.events }()
				runtime, err := m.runtimeFor(resolved, channelAppStartupActivation(resolved))
				if err != nil || !runtime.Registrations().HasEvent(handler) {
					return
				}
				if _, err := runtime.Invoke(m.ctx, channelapp.Invocation{
					Kind: channelapp.ExecutionBackground, Target: channelapp.Target{Type: channelapp.TargetEvent, Name: handler}, Input: input,
				}); err != nil {
					log.Printf("channel-app: interop event %s instance=%s failed: %s", event.Topic, resolved.Instance.ID, channelapp.AsError(err).Code)
				}
			}(resolved)
		}
	}
}

// ---- Goja host adapter ----

// ChannelAppInteropArgs is the argument object of the apps.* operations.
type ChannelAppInteropArgs struct {
	Target     ChannelAppInteropTarget `json:"target"`
	AppID      string                  `json:"appId"`
	Method     string                  `json:"method"`
	Params     json.RawMessage         `json:"params"`
	RequestID  string                  `json:"requestId"`
	Key        string                  `json:"key"`
	Value      json.RawMessage         `json:"value"`
	IfRevision json.RawMessage         `json:"ifRevision"`
	Prefix     string                  `json:"prefix"`
	Cursor     string                  `json:"cursor"`
	Limit      int                     `json:"limit"`
	Alias      string                  `json:"alias"`
	Level      string                  `json:"level"`
	Topic      string                  `json:"topic"`
	Payload    json.RawMessage         `json:"payload"`
}

// channelAppInteropHostOp serves sealchat.apps.* and sealchat.interop.* for
// one backend execution. Only foreground executions carry a user; timers,
// events, startup and external executions get USER_CONTEXT_REQUIRED.
func channelAppInteropHostOp(ctx context.Context, h *channelAppHost, resolved *ResolvedChannelApp, exec *channelapp.Execution, op string, raw json.RawMessage) (json.RawMessage, error) {
	args, err := DecodeChannelAppInteropArgs(raw)
	if err != nil {
		return nil, err
	}
	info := exec.Info()
	if op == channelapp.OpInteropPublish {
		event, err := PublishChannelAppInteropEvent(resolved, args.Topic, args.Payload)
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{"eventId": event.EventID})
	}
	if info.Kind == channelapp.ExecutionDelegated {
		return nil, interopErr(channelapp.CodeCallDepthExceeded, "a delegated execution cannot call another app")
	}
	if info.Kind != channelapp.ExecutionForeground || info.UserID == "" || info.Lease == "" {
		return nil, interopErr(channelapp.CodeUserContextRequired, "app interop requires a foreground user execution")
	}
	caller := &ChannelAppInteropCaller{
		Type: ChannelAppInteropCallerApp, Origin: "backend", UserID: info.UserID, WorldID: resolved.Instance.WorldID,
		ChannelID: info.ChannelID, Source: resolved,
		Check: func() error {
			if !exec.Alive() {
				return interopErr(channelapp.CodeSessionExpired, "the calling execution has ended")
			}
			return nil
		},
	}
	return ExecuteChannelAppInteropOp(ctx, caller, op, args)
}

// DecodeChannelAppInteropArgs decodes the shared argument object of the
// apps.* operations (Goja host, WebSocket bridge).
func DecodeChannelAppInteropArgs(raw json.RawMessage) (ChannelAppInteropArgs, error) {
	var args ChannelAppInteropArgs
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &args); err != nil {
			return args, interopErr(channelapp.CodeInvalidParams, "invalid arguments")
		}
	}
	return args, nil
}

// ExecuteChannelAppInteropOp runs one apps.* operation for an already
// authenticated caller. Every transport (backend runtime, frontend bridge,
// MCP) goes through here, so resolution and authorization stay identical.
func ExecuteChannelAppInteropOp(ctx context.Context, caller *ChannelAppInteropCaller, op string, args ChannelAppInteropArgs) (json.RawMessage, error) {
	var result any
	var err error
	switch op {
	case channelapp.OpInteropPublish:
		if err := caller.validate(); err != nil {
			return nil, err
		}
		if caller.Type != ChannelAppInteropCallerApp || caller.ChannelID == "" {
			return nil, interopErr(channelapp.CodePermissionDenied, "publishing requires an app session")
		}
		res := interopResolution{Caller: caller, Target: caller.Source, ExecChannelID: caller.ChannelID}
		if _, err := res.interopRequireUser(true); err != nil {
			return nil, err
		}
		event, err := PublishChannelAppInteropEvent(caller.Source, strings.TrimSpace(args.Topic), args.Payload)
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]string{"eventId": event.EventID})
	case channelapp.OpAppsList:
		result, err = ListChannelAppInterop(ctx, caller, args.AppID)
	case channelapp.OpAppsResolve:
		result, err = ResolveChannelAppInterop(ctx, caller, args.Target)
	case channelapp.OpAppsDescribe:
		result, err = DescribeChannelAppInterop(ctx, caller, args.Target)
	case channelapp.OpAppsCall:
		return InvokeChannelAppInterop(ctx, caller, args.Target, args.Method, args.Params, args.RequestID)
	case channelapp.OpAppsStorageGet:
		var item *model.ChannelIFormStorageItem
		item, err = GetChannelAppInteropStorage(ctx, caller, args.Target, args.Key)
		if err == nil && item == nil {
			return json.RawMessage("null"), nil
		}
		result = item
	case channelapp.OpAppsStorageList:
		result, err = ListChannelAppInteropStorage(ctx, caller, args.Target, args.Prefix, args.Cursor, args.Limit)
	case channelapp.OpAppsStorageSet, channelapp.OpAppsStorageDelete:
		revision, revErr := channelAppOptionalRevision(args.IfRevision)
		if revErr != nil {
			return nil, revErr
		}
		return MutateChannelAppInteropStorage(ctx, caller, args.Target, ChannelAppInteropStorageWrite{
			Key: args.Key, Value: args.Value, IfRevision: revision, Delete: op == channelapp.OpAppsStorageDelete, RequestID: args.RequestID,
		})
	case channelapp.OpAppsBindingList:
		result, err = ListChannelAppInteropBindings(ctx, caller)
	case channelapp.OpAppsBindingSet:
		result, err = SetChannelAppInteropBinding(ctx, caller, args.Alias, args.Target, args.Level)
	case channelapp.OpAppsBindingDelete:
		var deleted bool
		deleted, err = DeleteChannelAppInteropBinding(ctx, caller, args.Alias, args.Level)
		result = map[string]bool{"deleted": deleted}
	default:
		return nil, interopErr(channelapp.CodeNotSupported, "%s is not supported", op)
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(result)
}
