package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"sealchat/model"
	"sealchat/pkg/channelapp"
	"sealchat/service"
)

// Channel app foreground sessions bind an iframe session to one real chat
// WebSocket connection, its user, its current channel, one app instance and
// one generation. Every backend.call gets its own lease that lives only for
// that call; the foreground action port accepts nothing else.
const (
	channelAppSessionTTL      = 2 * time.Hour
	channelAppSessionsPerConn = 16
	channelAppResultCacheTTL  = time.Minute
	channelAppResultCacheMax  = 64
	channelAppRequestIDMax    = 128
)

type channelAppSession struct {
	id          string
	conn        *WsSyncConn
	info        *ConnInfo
	user        *model.UserModel
	channelID   string
	instanceID  string
	generation  string
	expiresAt   time.Time
	closed      bool
	calls       map[string]*channelAppCall
	results     map[string]*channelAppCallResult
	completed   []string
	streamLease string
	nextFrame   time.Time
	// interopSubs holds the authorized app event subscriptions of this
	// session; they end with it.
	interopSubs map[string]*service.ChannelAppInteropSubscription
	// interopOnly sessions were opened for app interop only and cannot run
	// this app's own backend.
	interopOnly bool
}

type channelAppCall struct {
	lease   string
	cancel  context.CancelFunc
	request string
}

type channelAppCallResult struct {
	done     chan struct{}
	data     json.RawMessage
	err      *channelapp.Error
	finished time.Time
}

// Only completed IDs enter the FIFO. Pending duplicates must keep sharing
// their original execution even when a burst fills the replay cache.
// Caller holds channelAppSessions.
func (s *channelAppSession) trimResults(now time.Time) {
	for len(s.completed) > 0 {
		id := s.completed[0]
		if len(s.completed) <= channelAppResultCacheMax && now.Sub(s.results[id].finished) < channelAppResultCacheTTL {
			break
		}
		delete(s.results, id)
		s.completed[0] = ""
		s.completed = s.completed[1:]
	}
}

// channelAppActionMarker authorizes one channel_app:<instance>:... client id
// inside the foreground adapter; ordinary clients never carry it.
type channelAppActionMarker struct {
	instanceID string
	clientID   string
}

var channelAppSessions = struct {
	sync.Mutex
	byID   map[string]*channelAppSession
	byConn map[*WsSyncConn]map[string]*channelAppSession
	leases map[string]*channelAppSession
}{
	byID:   map[string]*channelAppSession{},
	byConn: map[*WsSyncConn]map[string]*channelAppSession{},
	leases: map[string]*channelAppSession{},
}

func channelAppRandomID(prefix string) string {
	buffer := make([]byte, 18)
	_, _ = rand.Read(buffer)
	return prefix + hex.EncodeToString(buffer)
}

// channelAppSessionValid checks the binding against the live connection.
// Caller holds channelAppSessions.
func channelAppSessionValid(session *channelAppSession) bool {
	if session == nil || session.closed || time.Now().After(session.expiresAt) || session.info == nil || session.conn == nil {
		return false
	}
	return session.info.User != nil && session.info.User.ID == session.user.ID && strings.TrimSpace(session.info.ChannelId) == session.channelID &&
		!session.info.IsGuest && !session.info.IsObserver
}

// closeChannelAppSessionLocked revokes a session and cancels its calls.
func closeChannelAppSessionLocked(session *channelAppSession) {
	if session.closed {
		return
	}
	session.closed = true
	for _, call := range session.calls {
		delete(channelAppSessions.leases, call.lease)
		call.cancel()
	}
	delete(channelAppSessions.byID, session.id)
	if items := channelAppSessions.byConn[session.conn]; items != nil {
		delete(items, session.id)
		if len(items) == 0 {
			delete(channelAppSessions.byConn, session.conn)
		}
	}
}

// channelAppCloseConnection revokes every session of a closed connection.
func channelAppCloseConnection(conn *WsSyncConn) {
	channelAppSessions.Lock()
	defer channelAppSessions.Unlock()
	for _, session := range channelAppSessions.byConn[conn] {
		closeChannelAppSessionLocked(session)
	}
}

// Switch and send share a per-connection gate. Never wait for that gate
// while holding the global session registry lock.
func (info *ConnInfo) switchChannelAppChannel(conn *WsSyncConn, channelID string) {
	info.channelAppActionMu.Lock()
	defer info.channelAppActionMu.Unlock()
	channelAppSessions.Lock()
	defer channelAppSessions.Unlock()
	if info.ChannelId == channelID {
		return
	}
	for _, session := range channelAppSessions.byConn[conn] {
		closeChannelAppSessionLocked(session)
	}
	info.ChannelId = channelID
}

// channelAppSyncConnection revokes sessions whose channel no longer matches
// the connection; called before each incoming command so that leaving and
// re-entering a channel never revives an older session.
func channelAppSyncConnection(conn *WsSyncConn, info *ConnInfo) {
	if info == nil {
		return
	}
	channelAppSessions.Lock()
	defer channelAppSessions.Unlock()
	for _, session := range channelAppSessions.byConn[conn] {
		if !channelAppSessionValid(session) {
			closeChannelAppSessionLocked(session)
		}
	}
}

func channelAppErrorText(err *channelapp.Error) string {
	if err.Message == "" {
		return err.Code
	}
	return err.Code + ": " + err.Message
}

type channelAppSessionOpenRequest struct {
	ChannelID  string `json:"channel_id"`
	InstanceID string `json:"instanceId"`
	Generation string `json:"generation"`
	// Purpose "interop" opens a session for apps.* only (no backend.call).
	Purpose string `json:"purpose"`
}

func apiChannelAppSessionOpen(ctx *ChatContext, data *channelAppSessionOpenRequest) (any, error) {
	if data == nil || strings.TrimSpace(data.InstanceID) == "" || ctx == nil || ctx.Conn == nil || ctx.ConnInfo == nil {
		return nil, errors.New("INVALID_PARAMS")
	}
	if ctx.IsReadOnly() {
		return nil, errors.New("PERMISSION_DENIED: read-only connection")
	}
	instanceID := strings.TrimSpace(data.InstanceID)
	capability := "backend.call"
	interopOnly := false
	switch strings.TrimSpace(data.Purpose) {
	case "", "backend":
	case "interop":
		capability, interopOnly = service.ChannelAppInteropFrontendCapability, true
	default:
		return nil, errors.New("INVALID_PARAMS: purpose")
	}
	_, channelID, err := resolveChannelExtensionScope(ctx, embedScopeRequest{ChannelID: data.ChannelID, Scope: service.ChannelExtensionScope{Type: model.ChannelExtensionScopeApp, ID: instanceID}}, capability)
	if err != nil {
		return nil, err
	}
	resolved, err := service.ResolveChannelAppInstance(instanceID)
	if err != nil || resolved == nil {
		return nil, errors.New("NOT_FOUND: app instance")
	}
	if generation := strings.TrimSpace(data.Generation); generation != "" && generation != resolved.Generation {
		return nil, errors.New("CONTEXT_CHANGED")
	}
	session := &channelAppSession{
		id: channelAppRandomID("cas_"), conn: ctx.Conn, info: ctx.ConnInfo, user: ctx.User, channelID: channelID,
		instanceID: instanceID, generation: resolved.Generation, expiresAt: time.Now().Add(channelAppSessionTTL),
		calls: map[string]*channelAppCall{}, results: map[string]*channelAppCallResult{}, interopOnly: interopOnly,
	}
	channelAppSessions.Lock()
	defer channelAppSessions.Unlock()
	items := channelAppSessions.byConn[ctx.Conn]
	if items == nil {
		items = map[string]*channelAppSession{}
		channelAppSessions.byConn[ctx.Conn] = items
	}
	if len(items) >= channelAppSessionsPerConn {
		return nil, errors.New("QUOTA_EXCEEDED: too many app sessions on this connection")
	}
	items[session.id] = session
	channelAppSessions.byID[session.id] = session
	return map[string]any{
		"sessionId": session.id, "generation": session.generation, "expiresAt": session.expiresAt.UnixMilli(),
		"backendStatus": service.ChannelAppBackendStatus(resolved),
		"runtimeLimits": channelAppClientLimits(service.ChannelAppRuntimeLimits()),
	}, nil
}

func channelAppClientLimits(limits channelapp.Limits) map[string]any {
	return map[string]any{
		"maxPayloadBytes": limits.MaxPayloadBytes,
		// A cold call can initialize a VM before its invocation is enqueued.
		"callTimeoutMs": limits.CallTimeout.Milliseconds(),
		"initBudgetMs":  limits.InitBudget.Milliseconds(),
		"maxPending":    limits.MaxPending,
	}
}

type channelAppSessionCloseRequest struct {
	SessionID string `json:"sessionId"`
}

func apiChannelAppSessionClose(ctx *ChatContext, data *channelAppSessionCloseRequest) (any, error) {
	if data == nil || ctx == nil {
		return nil, errors.New("INVALID_PARAMS")
	}
	channelAppSessions.Lock()
	defer channelAppSessions.Unlock()
	session := channelAppSessions.byID[strings.TrimSpace(data.SessionID)]
	if session != nil && session.conn == ctx.Conn {
		closeChannelAppSessionLocked(session)
	}
	return map[string]any{"closed": true}, nil
}

type channelAppCallRequest struct {
	SessionID  string          `json:"sessionId"`
	Method     string          `json:"method"`
	Params     json.RawMessage `json:"params"`
	RequestID  string          `json:"requestId"`
	Generation string          `json:"generation"`
}

type channelAppCallResponse struct {
	Echo      string `json:"echo"`
	Err       string `json:"err,omitempty"`
	Data      any    `json:"data"`
	Retryable bool   `json:"retryable,omitempty"`
}

func decodeChannelAppCall(msg []byte, limits channelapp.Limits) (channelAppCallRequest, *channelapp.Error) {
	var envelope struct {
		Data channelAppCallRequest `json:"data"`
	}
	if len(msg) > limits.MaxPayloadBytes+4096 {
		return envelope.Data, channelapp.NewError(channelapp.CodePayloadTooLarge, "request is too large")
	}
	if err := json.Unmarshal(msg, &envelope); err != nil {
		return envelope.Data, channelapp.NewError(channelapp.CodeInvalidParams, "invalid request")
	}
	request := envelope.Data
	if len(strings.TrimSpace(request.RequestID)) > channelAppRequestIDMax {
		return request, channelapp.NewError(channelapp.CodeInvalidParams, "invalid requestId")
	}
	if len(request.Params) > limits.MaxPayloadBytes {
		return request, channelapp.NewError(channelapp.CodePayloadTooLarge, "params are too large")
	}
	return request, nil
}

// apiChannelAppBackendCall validates synchronously and runs the invocation
// on its own goroutine, so the WebSocket read loop keeps serving close,
// channel switch and heartbeat while JavaScript or network I/O runs.
func apiChannelAppBackendCall(ctx *ChatContext, msg []byte) {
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
	request, failure := decodeChannelAppCall(msg, limits)
	if failure != nil {
		reply(nil, failure, false)
		return
	}
	requestID := strings.TrimSpace(request.RequestID)
	target := channelapp.Target{Type: channelapp.TargetRPC, Name: strings.TrimSpace(request.Method)}
	switch target.Name {
	case "$realtime":
		target.Type = channelapp.TargetRealtime
		requestID = ""
		if len(request.Params) > 16*1024 {
			reply(nil, channelapp.NewError(channelapp.CodePayloadTooLarge, "frame exceeds 16 KiB"), false)
			return
		}
	case "$state.get":
		target.Type = channelapp.TargetStateRead
	}
	channelAppSessions.Lock()
	session := channelAppSessions.byID[strings.TrimSpace(request.SessionID)]
	if session == nil || session.conn != ctx.Conn || !channelAppSessionValid(session) {
		if session != nil && session.conn == ctx.Conn {
			closeChannelAppSessionLocked(session)
		}
		channelAppSessions.Unlock()
		// No invocation was admitted. The host may open a fresh authorized
		// session and retry once; runtime failures never carry this marker.
		reply(nil, channelapp.NewError(channelapp.CodeSessionExpired, "app session is not active"), true)
		return
	}
	if session.interopOnly {
		channelAppSessions.Unlock()
		reply(nil, channelapp.NewError(channelapp.CodeCapabilityDenied, "this session was opened for app interop only"), false)
		return
	}
	if generation := strings.TrimSpace(request.Generation); generation != "" && generation != session.generation {
		channelAppSessions.Unlock()
		reply(nil, channelapp.NewError(channelapp.CodeContextChanged, "app generation changed"), false)
		return
	}
	session.trimResults(time.Now())
	if requestID != "" {
		if cached := session.results[requestID]; cached != nil {
			channelAppSessions.Unlock()
			go func() {
				<-cached.done
				reply(cached.data, cached.err, false)
			}()
			return
		}
	}
	busy := len(session.calls) >= limits.MaxPending
	if session.streamLease != "" {
		busy = len(session.calls)-1 >= limits.MaxPending
	}
	if target.Type == channelapp.TargetRealtime {
		// Never enqueue a stale frame behind a slow receiver.
		if session.streamLease != "" || time.Now().Before(session.nextFrame) {
			channelAppSessions.Unlock()
			reply(json.RawMessage(`{"dropped":true}`), nil, false)
			return
		}
		session.nextFrame = time.Now().Add(25 * time.Millisecond)
	} else if busy {
		channelAppSessions.Unlock()
		reply(nil, channelapp.NewError(channelapp.CodeRuntimeBusy, "too many backend calls in this session"), false)
		return
	}
	// The VM enforces CallTimeout starting at enqueue. Keep cancellation for
	// lease revocation without imposing a second, shorter transport deadline.
	var callCtx context.Context
	var cancel context.CancelFunc
	if target.Type == channelapp.TargetRealtime {
		callCtx, cancel = context.WithTimeout(context.Background(), min(limits.CallTimeout, 2*time.Second))
	} else {
		callCtx, cancel = context.WithCancel(context.Background())
	}
	call := &channelAppCall{lease: channelAppRandomID("cal_"), cancel: cancel, request: requestID}
	result := &channelAppCallResult{done: make(chan struct{})}
	session.calls[call.lease] = call
	if target.Type == channelapp.TargetRealtime {
		session.streamLease = call.lease
	}
	channelAppSessions.leases[call.lease] = session
	if requestID != "" {
		session.results[requestID] = result
	}
	invoke := service.ChannelAppInvokeRequest{InstanceID: session.instanceID, Generation: session.generation, Invocation: channelapp.Invocation{
		Kind: channelapp.ExecutionForeground, UserID: session.user.ID, ChannelID: session.channelID, Lease: call.lease,
		Target: target, Input: request.Params,
	}}
	channelAppSessions.Unlock()

	go func() {
		defer cancel()
		data, err := service.InvokeChannelApp(callCtx, invoke)
		failure := channelapp.AsError(err)
		if failure != nil && failure.Code == channelapp.CodeInternal {
			failure = &channelapp.Error{Code: channelapp.CodeInternal, Message: "internal error"}
		}
		channelAppSessions.Lock()
		delete(session.calls, call.lease)
		if session.streamLease == call.lease {
			session.streamLease = ""
		}
		delete(channelAppSessions.leases, call.lease)
		result.data, result.err, result.finished = data, failure, time.Now()
		if requestID != "" {
			session.completed = append(session.completed, requestID)
			session.trimResults(result.finished)
		}
		close(result.done)
		channelAppSessions.Unlock()
		reply(data, failure, false)
	}()
}

// On success the caller owns the action gate until message creation returns.
func lockChannelAppLease(lease string) (*channelAppSession, bool) {
	channelAppSessions.Lock()
	session := channelAppSessions.leases[lease]
	channelAppSessions.Unlock()
	if session == nil {
		return nil, false
	}
	session.info.channelAppActionMu.Lock()
	channelAppSessions.Lock()
	defer channelAppSessions.Unlock()
	if channelAppSessions.leases[lease] != session {
		session.info.channelAppActionMu.Unlock()
		return nil, false
	}
	if !channelAppSessionValid(session) {
		closeChannelAppSessionLocked(session)
		session.info.channelAppActionMu.Unlock()
		return nil, false
	}
	return session, true
}

// channelAppNotifier delivers backend storage and event changes through the
// same metadata-first gateway events as frontend writes.
type channelAppNotifier struct{}

func (channelAppNotifier) StorageChanged(owner model.ChannelExtensionStorageOwner, channelID string, scope service.ChannelExtensionScope, seq uint64, item *model.ChannelIFormStorageItem, op string) {
	if item == nil {
		return
	}
	broadcastEmbedStorageEvent(&ChatContext{}, channelID, &service.ResolvedChannelExtensionScope{Scope: scope, StorageOwner: owner}, seq, item, op, nil)
}

func (channelAppNotifier) EventPublished(owner model.ChannelExtensionStorageOwner, channelID string, scope service.ChannelExtensionScope, eventID, topic string, payload any) {
	dispatchEmbedOwnerEvent(owner, channelID, channelAppEventPayload(channelID, scope, eventID, topic, payload), true)
}

func (channelAppNotifier) ChannelEvent(owner model.ChannelExtensionStorageOwner, channelID string, scope service.ChannelExtensionScope, eventID, topic string, payload any, userID, senderID string) {
	event := channelAppEventPayload(channelID, scope, eventID, topic, payload)
	event.WorldID, event.OwnerScope = owner.WorldID, model.ChannelAppScopeChannel
	if owner.Kind == model.StorageOwnerAppWorld {
		event.OwnerScope = model.ChannelAppScopeWorld
	}
	dispatchEmbedEventTo(channelID, event, true, userID, senderID)
}
