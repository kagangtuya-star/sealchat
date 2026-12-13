package api

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"sealchat/model"
	"sealchat/pkg/channelapp"
	"sealchat/protocol"
	"sealchat/service"
)

// Frontend app interop runs on an existing channel app session: the session
// already binds the iframe to one live connection, user, channel, source
// instance and generation, so the source identity is never taken from the
// request. Calls are cancelled when the session closes (channel switch,
// disconnect, explicit close).
const channelAppInteropSubscriptionsPerSession = 32

type channelAppInteropRequest struct {
	SessionID  string          `json:"sessionId"`
	Generation string          `json:"generation"`
	Op         string          `json:"op"`
	Args       json.RawMessage `json:"args"`
}

var channelAppInteropFrontendOps = map[string]bool{
	channelapp.OpAppsList: true, channelapp.OpAppsResolve: true, channelapp.OpAppsDescribe: true, channelapp.OpAppsCall: true,
	channelapp.OpAppsStorageGet: true, channelapp.OpAppsStorageList: true, channelapp.OpAppsStorageSet: true, channelapp.OpAppsStorageDelete: true,
	channelapp.OpAppsBindingList: true, channelapp.OpAppsBindingSet: true, channelapp.OpAppsBindingDelete: true,
	channelapp.OpInteropPublish: true, "interop.subscribe": true, "interop.unsubscribe": true,
}

func channelAppInteropSubscriptionKey(instanceID, topic string) string {
	return instanceID + "\x00" + topic
}

// apiChannelAppInterop answers asynchronously like backend.call: a target
// RPC may run for the full call timeout and must not block the read loop.
func apiChannelAppInterop(ctx *ChatContext, msg []byte) {
	limits := service.ChannelAppRuntimeLimits()
	reply := func(data json.RawMessage, failure *channelapp.Error, retryable bool) {
		response := channelAppCallResponse{Echo: ctx.Echo, Retryable: retryable}
		if failure != nil {
			response.Err = channelAppErrorText(failure)
			response.Data = map[string]any{"code": failure.Code, "message": failure.Message, "details": failure.Details}
		} else {
			response.Data = data
		}
		_ = ctx.Conn.EnqueueJSON(&response)
	}
	var envelope struct {
		Data channelAppInteropRequest `json:"data"`
	}
	if len(msg) > limits.MaxPayloadBytes+8192 {
		reply(nil, channelapp.NewError(channelapp.CodePayloadTooLarge, "request is too large"), false)
		return
	}
	if err := json.Unmarshal(msg, &envelope); err != nil {
		reply(nil, channelapp.NewError(channelapp.CodeInvalidParams, "invalid request"), false)
		return
	}
	request := envelope.Data
	op := strings.TrimSpace(request.Op)
	if !channelAppInteropFrontendOps[op] {
		reply(nil, channelapp.NewError(channelapp.CodeNotSupported, "unsupported interop operation"), false)
		return
	}
	args, err := service.DecodeChannelAppInteropArgs(request.Args)
	if err != nil {
		reply(nil, channelapp.AsError(err), false)
		return
	}

	channelAppSessions.Lock()
	session := channelAppSessions.byID[strings.TrimSpace(request.SessionID)]
	if session == nil || session.conn != ctx.Conn || !channelAppSessionValid(session) {
		if session != nil && session.conn == ctx.Conn {
			closeChannelAppSessionLocked(session)
		}
		channelAppSessions.Unlock()
		reply(nil, channelapp.NewError(channelapp.CodeSessionExpired, "app session is not active"), true)
		return
	}
	if generation := strings.TrimSpace(request.Generation); generation != "" && generation != session.generation {
		channelAppSessions.Unlock()
		reply(nil, channelapp.NewError(channelapp.CodeContextChanged, "app generation changed"), false)
		return
	}
	if op == "interop.unsubscribe" {
		var removed bool
		for key, sub := range session.interopSubs {
			if (args.Target.InstanceID == "" || sub.TargetInstanceID == args.Target.InstanceID) &&
				(args.Target.AppID == "" || sub.TargetAppID == args.Target.AppID) && sub.Topic == strings.TrimSpace(args.Topic) {
				delete(session.interopSubs, key)
				removed = true
			}
		}
		channelAppSessions.Unlock()
		data, _ := json.Marshal(map[string]bool{"unsubscribed": removed})
		reply(data, nil, false)
		return
	}
	if len(session.calls) >= limits.MaxPending {
		channelAppSessions.Unlock()
		reply(nil, channelapp.NewError(channelapp.CodeRuntimeBusy, "too many app calls in this session"), false)
		return
	}
	callCtx, cancel := context.WithCancel(context.Background())
	call := &channelAppCall{lease: channelAppRandomID("cia_"), cancel: cancel}
	session.calls[call.lease] = call
	channelAppSessions.Unlock()

	go func() {
		defer cancel()
		data, err := runChannelAppInterop(callCtx, session, op, args)
		channelAppSessions.Lock()
		delete(session.calls, call.lease)
		channelAppSessions.Unlock()
		failure := channelapp.AsError(err)
		if failure != nil && failure.Code == channelapp.CodeInternal {
			failure = &channelapp.Error{Code: channelapp.CodeInternal, Message: "internal error"}
		}
		reply(data, failure, false)
	}()
}

func channelAppInteropSessionCheck(session *channelAppSession) func() error {
	return func() error {
		channelAppSessions.Lock()
		defer channelAppSessions.Unlock()
		if channelAppSessions.byID[session.id] != session || !channelAppSessionValid(session) {
			return channelapp.NewError(channelapp.CodeSessionExpired, "app session is not active")
		}
		return nil
	}
}

func runChannelAppInterop(ctx context.Context, session *channelAppSession, op string, args service.ChannelAppInteropArgs) (json.RawMessage, error) {
	source, err := service.ResolveChannelAppInstance(session.instanceID)
	if err != nil || source == nil {
		return nil, channelapp.NewError(channelapp.CodeContextChanged, "app instance is not available")
	}
	if source.Generation != session.generation {
		return nil, channelapp.NewError(channelapp.CodeContextChanged, "app generation changed")
	}
	check := channelAppInteropSessionCheck(session)
	if err := check(); err != nil {
		return nil, err
	}
	caller := &service.ChannelAppInteropCaller{
		Type: service.ChannelAppInteropCallerApp, Origin: "frontend", UserID: session.user.ID, WorldID: source.Instance.WorldID,
		ChannelID: session.channelID, Source: source, Check: check,
	}
	if op == "interop.subscribe" {
		topic := strings.TrimSpace(args.Topic)
		sub, err := service.SubscribeChannelAppInteropEvent(ctx, caller, args.Target, topic)
		if err != nil {
			return nil, err
		}
		channelAppSessions.Lock()
		defer channelAppSessions.Unlock()
		if session.closed {
			return nil, channelapp.NewError(channelapp.CodeSessionExpired, "app session is not active")
		}
		if session.interopSubs == nil {
			session.interopSubs = map[string]*service.ChannelAppInteropSubscription{}
		}
		key := channelAppInteropSubscriptionKey(sub.TargetInstanceID, sub.Topic)
		if session.interopSubs[key] == nil && len(session.interopSubs) >= channelAppInteropSubscriptionsPerSession {
			return nil, channelapp.NewError(channelapp.CodeQuotaExceeded, "too many app event subscriptions in this session")
		}
		session.interopSubs[key] = sub
		return json.Marshal(sub)
	}
	return service.ExecuteChannelAppInteropOp(ctx, caller, op, args)
}

type channelAppInteropDelivery struct {
	session *channelAppSession
	sub     *service.ChannelAppInteropSubscription
}

// InteropEventPublished delivers an app event to the frontend sessions that
// subscribed to it. Each delivery re-authorizes the subscription, so a
// revoked approval, a target update or lost channel access stops events
// without waiting for the iframe to resubscribe.
func (channelAppNotifier) InteropEventPublished(event service.ChannelAppInteropEvent) {
	key := channelAppInteropSubscriptionKey(event.InstanceID, event.Topic)
	channelAppSessions.Lock()
	deliveries := []channelAppInteropDelivery{}
	for _, session := range channelAppSessions.byID {
		if sub := session.interopSubs[key]; sub != nil {
			deliveries = append(deliveries, channelAppInteropDelivery{session, sub})
		}
	}
	channelAppSessions.Unlock()
	if len(deliveries) == 0 {
		return
	}
	go func() {
		for _, delivery := range deliveries {
			session, sub := delivery.session, delivery.sub
			if !service.ChannelAppInteropSubscriptionValid(sub, event) {
				channelAppSessions.Lock()
				if session.interopSubs[key] == sub {
					delete(session.interopSubs, key)
				}
				channelAppSessions.Unlock()
				continue
			}
			channelAppSessions.Lock()
			valid := channelAppSessionValid(session) && session.interopSubs[key] == sub
			channelAppSessions.Unlock()
			if !valid {
				continue
			}
			payload := &protocol.ChannelIFormEmbedEventPayload{
				EventID: event.EventID, ChannelID: session.channelID, ScopeType: model.ChannelExtensionScopeApp, ScopeID: session.instanceID,
				Topic: event.Topic, Op: "interop", At: event.At,
				Payload: map[string]any{"eventId": event.EventID, "appId": event.AppID, "instanceId": event.InstanceID, "topic": event.Topic, "payload": event.Payload, "at": event.At},
			}
			packet := struct {
				protocol.Event
				Op protocol.Opcode `json:"op"`
			}{Event: protocol.Event{Type: protocol.EventChannelIFormEmbed, Channel: &protocol.Channel{ID: session.channelID}, ChannelIFormEmbed: payload}, Op: protocol.OpEvent}
			_ = session.conn.EnqueueJSON(packet)
		}
	}()
}

var _ service.ChannelAppInteropNotifier = channelAppNotifier{}

// channelAppInteropTimeout bounds MCP interop calls that have no session.
func channelAppInteropTimeout() time.Duration {
	limits := service.ChannelAppRuntimeLimits()
	return limits.CallTimeout + limits.InitBudget + 2*time.Second
}
