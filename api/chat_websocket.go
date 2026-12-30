package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	fastws "github.com/fasthttp/websocket"
	"github.com/gofiber/contrib/websocket"
	"github.com/gofiber/fiber/v2"

	"sealchat/model"
	"sealchat/protocol"
	"sealchat/service"
	"sealchat/service/metrics"
	"sealchat/service/perfprofiler"
	"sealchat/utils"
)

type ApiMsgPayload struct {
	Api  string          `json:"api"`
	Echo string          `json:"echo"`
	Data json.RawMessage `json:"data"`
}

var (
	wsDiagnosticSeq        atomic.Uint64
	errWSConnectionClosed  = errors.New("websocket connection closed")
	errWSOutboundQueueFull = errors.New("websocket outbound queue full: slow consumer")
)

const defaultWSOutboundQueueSize = utils.DefaultWebSocketOutboundQueueSize

const (
	maxWSCoalescedKeys               = 64
	wsReliableBurstBeforeCoalesced   = 32
	wsInteractiveQueueSize           = 32
	wsInteractiveBurstBeforeReliable = 8
)

type wsCoalescedEntry struct {
	message wsOutboundMessage
	seq     uint64
}

type wsOutboundDiagnosticTag uint8

const (
	wsOutboundDiagnosticNone wsOutboundDiagnosticTag = iota
	wsOutboundDiagnosticMessageCreateResponse
)

type wsReliableClass uint8

const (
	wsReliableClassOther wsReliableClass = iota
	wsReliableClassMessageCreated
	wsReliableClassMessageCreateResponse
	wsReliableClassBotEvent
)

type wsOutboundMessage struct {
	payload             []byte
	timeout             time.Duration
	result              chan error
	diagnosticTag       wsOutboundDiagnosticTag
	reliableClass       wsReliableClass
	enqueuedAtNs        int64
	queueDepthAtEnqueue int
}

type wsOutboundSocket interface {
	SetWriteDeadline(time.Time) error
	WriteMessage(int, []byte) error
	Close() error
}

type WsSyncConn struct {
	*websocket.Conn
	Mux sync.RWMutex

	diagnosticID        uint64
	closeReason         atomic.Pointer[string]
	outbound            chan wsOutboundMessage
	interactiveOutbound chan wsOutboundMessage
	done                chan struct{}
	closeDone           chan struct{}
	closeOnce           sync.Once
	outboundSocket      wsOutboundSocket
	qos                 *httpQoS
	peer                atomic.Pointer[qosPeer]
	coalescedMu         sync.Mutex
	coalesced           map[string]wsCoalescedEntry
	coalescedWake       chan struct{}
	coalescedSeq        uint64
}

func newWsSyncConn(raw *websocket.Conn, queueSize int) *WsSyncConn {
	return newChatConn(raw, queueSize, nil)
}

func newChatConn(raw *websocket.Conn, queueSize int, qos *httpQoS) *WsSyncConn {
	if queueSize <= 0 {
		queueSize = defaultWSOutboundQueueSize
	}
	var outboundSocket wsOutboundSocket
	if raw != nil {
		outboundSocket = raw
	}
	c := &WsSyncConn{
		diagnosticID:        wsDiagnosticSeq.Add(1),
		Conn:                raw,
		qos:                 qos,
		outbound:            make(chan wsOutboundMessage, queueSize),
		interactiveOutbound: make(chan wsOutboundMessage, wsInteractiveQueueSize),
		done:                make(chan struct{}),
		closeDone:           make(chan struct{}),
		outboundSocket:      outboundSocket,
		coalesced:           make(map[string]wsCoalescedEntry),
		coalescedWake:       make(chan struct{}, 1),
	}
	go c.outboundWriter()
	return c
}

func (c *WsSyncConn) WriteJSON(v interface{}) error {
	return c.WriteJSONWithTimeout(v, wsWriteTimeout)
}

func (c *WsSyncConn) WriteJSONWithTimeout(v interface{}, timeout time.Duration) error {
	return c.writeJSONWithDiagnostic(v, timeout, wsOutboundDiagnosticNone)
}

func (c *WsSyncConn) writeJSONWithDiagnostic(v any, timeout time.Duration, diagnosticTag wsOutboundDiagnosticTag) error {
	payload, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if c == nil || c.outbound == nil || c.done == nil {
		return errors.New("websocket connection unavailable")
	}
	result := make(chan error, 1)
	reliableClass := wsReliableClassOther
	if diagnosticTag == wsOutboundDiagnosticMessageCreateResponse {
		reliableClass = wsReliableClassMessageCreateResponse
	}
	if err := c.enqueueOutbound(wsOutboundMessage{payload: payload, timeout: timeout, result: result, diagnosticTag: diagnosticTag, reliableClass: reliableClass}); err != nil {
		return err
	}
	select {
	case err := <-result:
		return err
	case <-c.done:
		select {
		case err := <-result:
			return err
		default:
			return errWSConnectionClosed
		}
	}
}

func (c *WsSyncConn) EnqueueJSON(v any) error {
	return c.enqueueReliableJSON(wsReliableClassOther, v)
}

func (c *WsSyncConn) enqueueMessageCreateResponseJSON(v any) error {
	return c.enqueueInteractiveJSON(wsReliableClassMessageCreateResponse, wsOutboundDiagnosticMessageCreateResponse, v)
}

func (c *WsSyncConn) enqueueInteractiveJSON(class wsReliableClass, diagnosticTag wsOutboundDiagnosticTag, v any) error {
	payload, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if c == nil || c.interactiveOutbound == nil || c.done == nil {
		return errors.New("websocket connection unavailable")
	}
	return c.enqueueInteractiveOutbound(wsOutboundMessage{
		payload:       payload,
		timeout:       wsDataWriteTimeout,
		reliableClass: class,
		diagnosticTag: diagnosticTag,
	})
}

func (c *WsSyncConn) enqueueReliableJSON(class wsReliableClass, v any) error {
	payload, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if c == nil || c.outbound == nil || c.done == nil {
		return errors.New("websocket connection unavailable")
	}
	return c.enqueueOutbound(wsOutboundMessage{payload: payload, timeout: wsDataWriteTimeout, reliableClass: class})
}

func (c *WsSyncConn) enqueueOutbound(message wsOutboundMessage) error {
	if c.qos != nil && c.qos.cfg.Load().Enabled && message.reliableClass == wsReliableClassMessageCreated {
		now := time.Now()
		message.enqueuedAtNs = now.UnixNano()
		c.qos.chat(c.peer.Load(), now)
	}
	select {
	case <-c.done:
		return errWSConnectionClosed
	default:
	}
	select {
	case c.outbound <- message:
		perfprofiler.RecordWSReliableEnqueued(uint8(message.reliableClass))
		select {
		case <-c.done:
			return errWSConnectionClosed
		default:
			return nil
		}
	case <-c.done:
		return errWSConnectionClosed
	default:
		perfprofiler.RecordWSReliableQueueFull(message.diagnosticTag == wsOutboundDiagnosticMessageCreateResponse)
		_ = c.closeWithReason("reliable_queue_full")
		return errWSOutboundQueueFull
	}
}

func (c *WsSyncConn) enqueueInteractiveOutbound(message wsOutboundMessage) error {
	select {
	case <-c.done:
		return errWSConnectionClosed
	default:
	}
	if message.diagnosticTag == wsOutboundDiagnosticMessageCreateResponse {
		message.enqueuedAtNs = time.Now().UnixNano()
		message.queueDepthAtEnqueue = len(c.interactiveOutbound)
		if c.qos != nil {
			c.qos.chat(c.peer.Load(), time.Now())
		}
	}

	select {
	case c.interactiveOutbound <- message:
		perfprofiler.RecordWSReliableEnqueued(uint8(message.reliableClass))
		select {
		case <-c.done:
			return errWSConnectionClosed
		default:
			return nil
		}
	case <-c.done:
		return errWSConnectionClosed
	default:
		perfprofiler.RecordWSReliableQueueFull(message.diagnosticTag == wsOutboundDiagnosticMessageCreateResponse)
		_ = c.closeWithReason("interactive_queue_full")
		return errWSOutboundQueueFull
	}
}

func (c *WsSyncConn) EnqueueCoalescedJSON(key string, v any) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return errors.New("websocket coalesced key must not be empty")
	}
	if c == nil || c.done == nil || c.coalesced == nil || c.coalescedWake == nil {
		return errors.New("websocket connection unavailable")
	}
	select {
	case <-c.done:
		return errWSConnectionClosed
	default:
	}
	payload, err := json.Marshal(v)
	if err != nil {
		return err
	}
	c.coalescedMu.Lock()
	defer c.coalescedMu.Unlock()
	select {
	case <-c.done:
		return errWSConnectionClosed
	default:
	}
	_, exists := c.coalesced[key]
	if !exists && len(c.coalesced) >= maxWSCoalescedKeys {
		var oldestKey string
		var oldestSeq uint64
		for candidate, entry := range c.coalesced {
			if oldestKey == "" || entry.seq < oldestSeq {
				oldestKey, oldestSeq = candidate, entry.seq
			}
		}
		delete(c.coalesced, oldestKey)
		perfprofiler.RecordWSCoalescedEvicted()
	}
	c.coalescedSeq++
	c.coalesced[key] = wsCoalescedEntry{
		message: wsOutboundMessage{payload: payload, timeout: wsDataWriteTimeout},
		seq:     c.coalescedSeq,
	}
	perfprofiler.RecordWSCoalescedEnqueued()
	if exists {
		perfprofiler.RecordWSCoalescedReplaced()
	}
	select {
	case c.coalescedWake <- struct{}{}:
	default:
	}
	return nil
}

func (c *WsSyncConn) popOldestCoalesced() (wsOutboundMessage, bool) {
	c.coalescedMu.Lock()
	defer c.coalescedMu.Unlock()
	var oldestKey string
	var oldest wsCoalescedEntry
	for key, entry := range c.coalesced {
		if oldestKey == "" || entry.seq < oldest.seq {
			oldestKey, oldest = key, entry
		}
	}
	if oldestKey == "" {
		return wsOutboundMessage{}, false
	}
	delete(c.coalesced, oldestKey)
	return oldest.message, true
}

func (c *WsSyncConn) outboundWriter() {
	defer func() {
		if recovered := recover(); recovered != nil {
			log.Printf("[WS] outbound writer panic: %v\n%s", recovered, debug.Stack())
			_ = c.closeWithReason("writer_panic")
		}
	}()

	interactiveBurst := 0
	nonCoalescedBurst := 0
	for {
		select {
		case <-c.done:
			return
		default:
		}
		var message wsOutboundMessage
		var ready bool
		if nonCoalescedBurst >= wsReliableBurstBeforeCoalesced {
			message, ready = c.popOldestCoalesced()
			nonCoalescedBurst = 0
			if ready {
				interactiveBurst = 0
			}
		}
		if !ready && interactiveBurst < wsInteractiveBurstBeforeReliable {
			select {
			case message = <-c.interactiveOutbound:
				ready = true
				interactiveBurst++
				nonCoalescedBurst++
			default:
			}
		}
		if !ready {
			select {
			case message = <-c.outbound:
				ready = true
				interactiveBurst = 0
				nonCoalescedBurst++
			default:
			}
		}
		if !ready {
			message, ready = c.popOldestCoalesced()
			if ready {
				interactiveBurst = 0
				nonCoalescedBurst = 0
			}
		}
		if !ready {
			select {
			case message = <-c.interactiveOutbound:
				ready = true
				interactiveBurst++
				nonCoalescedBurst++
			default:
			}
		}
		if !ready {
			select {
			case <-c.done:
				return
			case message = <-c.interactiveOutbound:
				interactiveBurst++
				nonCoalescedBurst++
			case message = <-c.outbound:
				interactiveBurst = 0
				nonCoalescedBurst++
			case <-c.coalescedWake:
				continue
			}
		}
		dequeueAt := time.Now().UnixNano()
		select {
		case <-c.done:
			if message.result != nil {
				message.result <- errWSConnectionClosed
			}
			if message.diagnosticTag == wsOutboundDiagnosticMessageCreateResponse {
				perfprofiler.RecordMessageResponseOutbound(dequeueAt-message.enqueuedAtNs, -1, message.queueDepthAtEnqueue, true)
				perfprofiler.RecordMessageResponseWrite(message.enqueuedAtNs)
			}
			return
		default:
		}
		socketStarted := time.Now().UnixNano()
		err := c.writeOutboundMessage(message)
		socketWriteNs := time.Now().UnixNano() - socketStarted
		if c.qos != nil && message.enqueuedAtNs != 0 && err == nil {
			c.qos.reportWrite(c.peer.Load(), time.Duration(dequeueAt-message.enqueuedAtNs+socketWriteNs))
		}
		if message.result != nil {
			message.result <- err
		}
		if message.diagnosticTag == wsOutboundDiagnosticMessageCreateResponse {
			perfprofiler.RecordMessageResponseOutbound(dequeueAt-message.enqueuedAtNs, socketWriteNs, message.queueDepthAtEnqueue, err != nil)
			perfprofiler.RecordMessageResponseWrite(message.enqueuedAtNs)
		}
		if err != nil {
			_ = c.closeWithReason("write_failed")
			return
		}
	}
}

func (c *WsSyncConn) writeOutboundMessage(message wsOutboundMessage) error {
	c.Mux.Lock()
	defer c.Mux.Unlock()

	select {
	case <-c.done:
		return errWSConnectionClosed
	default:
	}
	if c.outboundSocket == nil {
		return errors.New("websocket connection unavailable")
	}

	if message.timeout > 0 {
		if err := c.outboundSocket.SetWriteDeadline(time.Now().Add(message.timeout)); err != nil {
			return err
		}
		defer func() {
			_ = c.outboundSocket.SetWriteDeadline(time.Time{})
		}()
	}
	return c.outboundSocket.WriteMessage(websocket.TextMessage, message.payload)
}

func (c *WsSyncConn) Close() error {
	return c.closeWithReason("server_close")
}

func (c *WsSyncConn) closeWithReason(reason string) error {
	if c == nil {
		return nil
	}
	var closeErr error
	c.closeOnce.Do(func() {
		c.closeReason.Store(&reason)
		if c.done != nil {
			close(c.done)
		}
		if c.Mux.TryLock() {
			closeErr = c.closeSocketLocked()
			c.Mux.Unlock()
			if c.closeDone != nil {
				close(c.closeDone)
			}
			return
		}
		go func() {
			c.Mux.Lock()
			_ = c.closeSocketLocked()
			c.Mux.Unlock()
			if c.closeDone != nil {
				close(c.closeDone)
			}
		}()
	})
	return closeErr
}

func (c *WsSyncConn) readFailure(err error) (string, int) {
	if reason := c.closeReason.Load(); reason != nil {
		return *reason, 0
	}
	var closed *fastws.CloseError
	var network net.Error
	switch {
	case errors.As(err, &closed):
		if closed.Code == fastws.CloseAbnormalClosure {
			return "abnormal_close", closed.Code
		}
		return "peer_close", closed.Code
	case errors.As(err, &network) && network.Timeout():
		return "read_timeout", 0
	default:
		return "read_failed", 0
	}
}

// 只传入已匹配的路由名。池等待增量是全进程指标，不能当成本次请求的独占等待时间。
func (c *WsSyncConn) logSlowDispatch(op string, start time.Time, waitCount int64, waitDuration time.Duration) {
	elapsed := time.Since(start)
	if elapsed < time.Second {
		return
	}
	pool, _ := model.DBPoolStats()
	log.Printf("[WS] slow_dispatch conn=%d op=%s elapsed=%s pool_in_use=%d pool_max=%d global_pool_wait_count_delta=%d global_pool_wait_delta=%s",
		c.diagnosticID, op, elapsed, pool.InUse, pool.MaxOpenConnections, pool.WaitCount-waitCount, pool.WaitDuration-waitDuration)
}

// CloseAndWait lets the handler return only after socket writes and close have finished.
func (c *WsSyncConn) CloseAndWait() error {
	if c == nil {
		return nil
	}
	err := c.Close()
	if c.closeDone != nil {
		<-c.closeDone
	}
	return err
}

func (c *WsSyncConn) closeSocketLocked() error {
	if c.outboundSocket != nil {
		return c.outboundSocket.Close()
	}
	if c.Conn != nil {
		return c.Conn.Close()
	}
	return nil
}

type ConnInfo struct {
	User                         *model.UserModel
	Conn                         *WsSyncConn
	ClientAddr                   string
	LastPingTime                 int64
	LastAliveTime                int64
	LatencyMs                    int64
	ChannelId                    string
	channelAppActionMu           sync.Mutex
	WorldId                      string
	worldIDMu                    sync.RWMutex
	IsGuest                      bool
	IsObserver                   bool
	ObserverSlug                 string
	ObserverWorldID              string
	TypingEnabled                bool
	TypingState                  protocol.TypingState
	TypingContent                string
	TypingWhisperTo              string
	TypingUpdatedAt              int64
	TypingIcMode                 string
	TypingIdentityID             string
	TypingIdentityVariantID      string
	TypingOrderKey               float64
	TypingDraftID                string
	TypingStartedAt              int64
	TypingPlacementMode          string
	TypingPlacementMessageID     string
	Focused                      bool
	MobileBrowser                bool
	SuppressExternalNotification bool
	NotificationStateUpdatedAt   int64
	BotLastMessageContext        *utils.SyncMap[string, *protocol.MessageContext]
	BotLastMessageEvent          *utils.SyncMap[string, BotMessageEventMarker]
	BotLastWhisperTargets        *utils.SyncMap[string, []string]
	BotHiddenDicePending         *utils.SyncMap[string, *BotHiddenDicePending]
	botMessageContextMu          sync.Mutex
	embedMu                      sync.RWMutex
	embedSubscriptions           map[string]struct{}
	BotCharacterSupport          BotCharacterSupportState
	BotCharacterProbeOn          bool
	BotCharacterProbeFail        int
	theaterMu                    sync.RWMutex
	theaterSubscription          *theaterSubscription
	theaterQueue                 *theaterWriteQueue
	worldNoticeMu                sync.RWMutex
	worldNoticeVisibleWorldID    string
	worldNoticeVisibleChannels   map[string]struct{}
}

func (info *ConnInfo) setWorldNoticeVisibleChannels(worldID string, channels []*model.ChannelModel) {
	if info == nil {
		return
	}
	worldID = strings.TrimSpace(worldID)
	if worldID == "" {
		info.invalidateWorldNoticeVisibility()
		return
	}

	visibleChannels := make(map[string]struct{}, len(channels))
	for _, channel := range channels {
		if channel == nil {
			continue
		}
		channelID := strings.TrimSpace(channel.ID)
		if channelID != "" {
			visibleChannels[channelID] = struct{}{}
		}
	}

	info.worldNoticeMu.Lock()
	info.worldNoticeVisibleWorldID = worldID
	info.worldNoticeVisibleChannels = visibleChannels
	info.worldNoticeMu.Unlock()
}

func (info *ConnInfo) canReceiveWorldMessageNotice(worldID, channelID string) bool {
	if info == nil || info.IsGuest || info.IsObserver {
		return false
	}
	worldID = strings.TrimSpace(worldID)
	channelID = strings.TrimSpace(channelID)
	if worldID == "" || channelID == "" || info.currentWorldID() != worldID || info.ChannelId == channelID {
		return false
	}

	info.worldNoticeMu.RLock()
	defer info.worldNoticeMu.RUnlock()
	if info.worldNoticeVisibleWorldID != worldID || info.worldNoticeVisibleChannels == nil {
		return false
	}
	_, visible := info.worldNoticeVisibleChannels[channelID]
	return visible
}

func (info *ConnInfo) invalidateWorldNoticeVisibility() {
	if info == nil {
		return
	}
	info.worldNoticeMu.Lock()
	info.worldNoticeVisibleWorldID = ""
	info.worldNoticeVisibleChannels = nil
	info.worldNoticeMu.Unlock()
}

func (info *ConnInfo) invalidateWorldNoticeVisibilityForWorld(worldID string) {
	if info == nil {
		return
	}
	worldID = strings.TrimSpace(worldID)
	if worldID == "" {
		return
	}
	info.worldNoticeMu.Lock()
	if info.worldNoticeVisibleWorldID == worldID {
		info.worldNoticeVisibleWorldID = ""
		info.worldNoticeVisibleChannels = nil
	}
	info.worldNoticeMu.Unlock()
}

func invalidateWorldNoticeVisibilityForConnections(worldID string) {
	worldID = strings.TrimSpace(worldID)
	if worldID == "" || userId2ConnInfoGlobal == nil {
		return
	}
	userId2ConnInfoGlobal.Range(func(_ string, conns *utils.SyncMap[*WsSyncConn, *ConnInfo]) bool {
		if conns == nil {
			return true
		}
		conns.Range(func(_ *WsSyncConn, info *ConnInfo) bool {
			info.invalidateWorldNoticeVisibilityForWorld(worldID)
			return true
		})
		return true
	})
}

func invalidateWorldNoticeVisibilityForUser(userID, worldID string) {
	userID = strings.TrimSpace(userID)
	worldID = strings.TrimSpace(worldID)
	if userID == "" || worldID == "" || userId2ConnInfoGlobal == nil {
		return
	}
	conns, ok := userId2ConnInfoGlobal.Load(userID)
	if !ok || conns == nil {
		return
	}
	conns.Range(func(_ *WsSyncConn, info *ConnInfo) bool {
		info.invalidateWorldNoticeVisibilityForWorld(worldID)
		return true
	})
}

type BotHiddenDicePending struct {
	TargetUserID  string
	TargetUserIDs []string
	Count         int
	CreatedAt     int64
}

var commandTips utils.SyncMap[string, map[string]string]

var (
	channelUsersMapGlobal  *utils.SyncMap[string, *utils.SyncSet[string]]
	userId2ConnInfoGlobal  *utils.SyncMap[string, *utils.SyncMap[*WsSyncConn, *ConnInfo]]
	presenceBroadcastState = struct {
		sync.Mutex
		lastByChannel map[string]int64
		pending       map[string]struct{}
		timerActive   bool
	}{
		lastByChannel: map[string]int64{},
		pending:       map[string]struct{}{},
	}
	preAuthConnState = struct {
		total  atomic.Int64
		byAddr utils.SyncMap[string, *atomic.Int64]
	}{}
)

// 连接管理配置常量
const (
	// 每用户最大连接数，超出时关闭最旧连接
	maxConnectionsPerUser = 8
	// 同来源地址 guest 最大连接数，防止匿名连接风暴
	maxGuestConnectionsPerAddr = 16
	// 鉴权前必须完成 identify 的超时（秒）
	preAuthIdentifyTimeoutSeconds = 10
	// 全局鉴权前连接上限
	maxPreAuthConnectionsGlobal = 256
	// 同来源地址鉴权前连接上限
	maxPreAuthConnectionsPerAddr = 32
	// 全局健康检查间隔（秒）
	healthCheckIntervalSeconds = 60
	// 连接无心跳最大存活时间（秒）
	connectionMaxIdleSeconds = 180
	// BOT 连接健康检查间隔（秒）
	botHealthCheckIntervalSeconds = 15
	// BOT 连接无心跳最大存活时间（秒）
	botConnectionMaxIdleSeconds = 45
	// 同一频道在线态广播最小间隔（毫秒）
	channelPresenceBroadcastMinIntervalMs = int64(2000)
	// 在线态全量兜底广播间隔（秒）
	channelPresenceFullBroadcastIntervalSeconds = 30
	// 同步 WebSocket JSON 写超时
	wsWriteTimeout = 10 * time.Second
	// 已认证异步数据帧写超时；慢消费者应尽快断开，避免阻塞单连接 outboundWriter
	wsDataWriteTimeout = 3 * time.Second
	// 在线态变化合并广播窗口，降低 enter/leave/focus 抖动带来的广播风暴
	channelPresenceFlushDelay = 1500 * time.Millisecond
)

type wsConnectionSnapshot struct {
	AuthedConnections   int64 `json:"wsAuthedConnections"`
	PreAuthConnections  int64 `json:"wsPreAuthConnections"`
	TotalConnections    int64 `json:"wsTotalConnections"`
	GuestConnections    int64 `json:"wsGuestConnections"`
	ObserverConnections int64 `json:"wsObserverConnections"`
	AuthenticatedUsers  int64 `json:"wsAuthenticatedUsers"`
}

func addPreAuthConnection(addr string) (globalCount int64, addrCount int64) {
	globalCount = preAuthConnState.total.Add(1)
	if addr == "" {
		return globalCount, 0
	}
	counter, _ := preAuthConnState.byAddr.LoadOrStore(addr, &atomic.Int64{})
	addrCount = counter.Add(1)
	return globalCount, addrCount
}

func releasePreAuthConnection(addr string) {
	if next := preAuthConnState.total.Add(-1); next < 0 {
		preAuthConnState.total.Store(0)
	}
	if addr == "" {
		return
	}
	counter, ok := preAuthConnState.byAddr.Load(addr)
	if !ok || counter == nil {
		return
	}
	if counter.Add(-1) <= 0 {
		preAuthConnState.byAddr.Delete(addr)
	}
}

func getWsConnectionSnapshot() wsConnectionSnapshot {
	snapshot := wsConnectionSnapshot{
		PreAuthConnections: preAuthConnState.total.Load(),
	}
	connMap := getUserConnInfoMap()
	if connMap != nil {
		connMap.Range(func(_ string, userConnMap *utils.SyncMap[*WsSyncConn, *ConnInfo]) bool {
			hasConnection := false
			userConnMap.Range(func(_ *WsSyncConn, info *ConnInfo) bool {
				if info == nil {
					return true
				}
				snapshot.AuthedConnections++
				hasConnection = true
				if info.IsGuest {
					snapshot.GuestConnections++
				}
				if info.IsObserver {
					snapshot.ObserverConnections++
				}
				return true
			})
			if hasConnection {
				snapshot.AuthenticatedUsers++
			}
			return true
		})
	}
	snapshot.TotalConnections = snapshot.AuthedConnections + snapshot.PreAuthConnections
	return snapshot
}

func (info *ConnInfo) setWorldID(worldID string) {
	info.worldIDMu.Lock()
	info.WorldId = worldID
	info.worldIDMu.Unlock()
}

func (info *ConnInfo) currentWorldID() string {
	if info == nil {
		return ""
	}
	info.worldIDMu.RLock()
	worldID := info.WorldId
	info.worldIDMu.RUnlock()
	return worldID
}

// countOnlineUsersByWorld 统计各世界当前有 WebSocket 连接停留的唯一用户数（不含访客与观察者）。
func countOnlineUsersByWorld() map[string]int {
	result := map[string]int{}
	connMap := getUserConnInfoMap()
	if connMap == nil {
		return result
	}
	connMap.Range(func(_ string, userConnMap *utils.SyncMap[*WsSyncConn, *ConnInfo]) bool {
		worlds := map[string]struct{}{}
		userConnMap.Range(func(_ *WsSyncConn, info *ConnInfo) bool {
			if info == nil || info.IsGuest || info.IsObserver {
				return true
			}
			worldID := info.currentWorldID()
			if worldID != "" {
				worlds[worldID] = struct{}{}
			}
			return true
		})
		for worldID := range worlds {
			result[worldID]++
		}
		return true
	})
	return result
}

func shouldBroadcastChannelPresence(channelID string, nowMs int64) bool {
	if channelID == "" {
		return false
	}
	presenceBroadcastState.Lock()
	defer presenceBroadcastState.Unlock()
	last := presenceBroadcastState.lastByChannel[channelID]
	if last > 0 && nowMs-last < channelPresenceBroadcastMinIntervalMs {
		return false
	}
	presenceBroadcastState.lastByChannel[channelID] = nowMs
	return true
}

func scheduleChannelPresenceBroadcast(ctx *ChatContext, channelID string) {
	if ctx == nil || channelID == "" {
		return
	}
	presenceBroadcastState.Lock()
	presenceBroadcastState.pending[channelID] = struct{}{}
	if presenceBroadcastState.timerActive {
		presenceBroadcastState.Unlock()
		return
	}
	presenceBroadcastState.timerActive = true
	presenceBroadcastState.Unlock()

	go func() {
		timer := time.NewTimer(channelPresenceFlushDelay)
		defer timer.Stop()
		<-timer.C
		for {
			pending := drainPendingChannelPresenceBroadcasts()
			if len(pending) == 0 {
				return
			}
			now := time.Now().UnixMilli()
			for _, chID := range pending {
				if shouldBroadcastChannelPresence(chID, now) {
					ctx.BroadcastChannelPresenceNow(chID)
				}
			}
		}
	}()
}

func drainPendingChannelPresenceBroadcasts() []string {
	presenceBroadcastState.Lock()
	defer presenceBroadcastState.Unlock()
	if len(presenceBroadcastState.pending) == 0 {
		presenceBroadcastState.timerActive = false
		return nil
	}
	channels := make([]string, 0, len(presenceBroadcastState.pending))
	for chID := range presenceBroadcastState.pending {
		channels = append(channels, chID)
		delete(presenceBroadcastState.pending, chID)
	}
	return channels
}

func broadcastChannelPresenceForActiveChannels(
	channelUsersMap *utils.SyncMap[string, *utils.SyncSet[string]],
	userId2ConnInfo *utils.SyncMap[string, *utils.SyncMap[*WsSyncConn, *ConnInfo]],
	nowMs int64,
) int {
	if channelUsersMap == nil || userId2ConnInfo == nil {
		return 0
	}
	ctx := &ChatContext{
		ChannelUsersMap: channelUsersMap,
		UserId2ConnInfo: userId2ConnInfo,
	}
	broadcasted := 0
	channelUsersMap.Range(func(channelID string, users *utils.SyncSet[string]) bool {
		if channelID == "" || users == nil || users.Len() == 0 {
			return true
		}
		if !shouldBroadcastChannelPresence(channelID, nowMs) {
			return true
		}
		ctx.BroadcastChannelPresenceNow(channelID)
		broadcasted++
		return true
	})
	return broadcasted
}

func getChannelUsersMap() *utils.SyncMap[string, *utils.SyncSet[string]] {
	return channelUsersMapGlobal
}

func getUserConnInfoMap() *utils.SyncMap[string, *utils.SyncMap[*WsSyncConn, *ConnInfo]] {
	return userId2ConnInfoGlobal
}

const mobileNotificationStateTTL = 45 * time.Second

func isUserSuppressingExternalNotification(userID string) bool {
	connections := getUserConnInfoMap()
	if connections == nil {
		return false
	}
	userConnections, ok := connections.Load(strings.TrimSpace(userID))
	if !ok || userConnections == nil {
		return false
	}
	suppress := false
	now := time.Now().UnixMilli()
	userConnections.Range(func(_ *WsSyncConn, info *ConnInfo) bool {
		if info == nil || info.IsGuest || info.IsObserver || !info.SuppressExternalNotification {
			return true
		}
		if info.MobileBrowser && now-info.NotificationStateUpdatedAt > mobileNotificationStateTTL.Milliseconds() {
			return true
		}
		suppress = true
		return false
	})
	return suppress
}

func websocketWorks(app *fiber.App, webUrl string, outboundQueueSize int, qos *httpQoS) {
	if outboundQueueSize <= 0 {
		outboundQueueSize = defaultWSOutboundQueueSize
	}
	channelUsersMap := &utils.SyncMap[string, *utils.SyncSet[string]]{}
	userId2ConnInfo := &utils.SyncMap[string, *utils.SyncMap[*WsSyncConn, *ConnInfo]]{}
	channelUsersMapGlobal = channelUsersMap
	userId2ConnInfoGlobal = userId2ConnInfo
	service.AppNotificationUserSuppressingExternal = isUserSuppressingExternalNotification

	// 在线态兜底广播：事件驱动为主，周期性全量广播用于状态收敛。
	go func() {
		ticker := time.NewTicker(channelPresenceFullBroadcastIntervalSeconds * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			now := time.Now().UnixMilli()
			broadcasted := broadcastChannelPresenceForActiveChannels(channelUsersMap, userId2ConnInfo, now)
			if broadcasted > 0 {
				log.Printf("[WS] 在线态兜底广播完成，频道数: %d", broadcasted)
			}
		}
	}()

	// Persistent character snapshots use client-owned data. Probe active clients once per minute;
	// unchanged content hashes require no response and therefore no database write.
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			channelUsersMap.Range(func(channelID string, users *utils.SyncSet[string]) bool {
				if strings.TrimSpace(channelID) == "" || users == nil || users.Len() == 0 {
					return true
				}
				items, err := service.CharacterSnapshotProbeList(channelID)
				if err != nil {
					return true
				}
				ctx := &ChatContext{ChannelUsersMap: channelUsersMap, UserId2ConnInfo: userId2ConnInfo}
				ctx.BroadcastEventInChannel(channelID, &protocol.Event{
					Type:                   protocol.EventCharacterSnapshotProbe,
					Channel:                &protocol.Channel{ID: channelID},
					CharacterSnapshotProbe: &protocol.CharacterSnapshotProbePayload{ChannelID: channelID, Items: items, ProbedAt: time.Now().UnixMilli()},
				})
				return true
			})
		}
	}()

	guestAllowedAPIs := map[string]struct{}{
		"channel.list":               {},
		"channel.favorite.list":      {},
		"channel.enter":              {},
		"channel.members_count":      {},
		"channel.member.list.online": {},
		"message.list":               {},
		"message.get":                {},
		"message.order.get":          {},
		"message.first":              {},
		"message.context":            {},
		"avatar.card.settings.get":   {},
		"world.character_state.list": {},
		"character.snapshot.list":    {},
		"theater.subscribe":          {},
		"theater.unsubscribe":        {},
	}

	normalizeRemoteAddr := func(addr string) string {
		if addr == "" {
			return ""
		}
		host, _, err := net.SplitHostPort(addr)
		if err == nil && host != "" {
			return host
		}
		return addr
	}

	countGuestConnectionsByAddr := func(addr string) int {
		if addr == "" {
			return 0
		}
		count := 0
		userId2ConnInfo.Range(func(_ string, connMap *utils.SyncMap[*WsSyncConn, *ConnInfo]) bool {
			connMap.Range(func(_ *WsSyncConn, info *ConnInfo) bool {
				if info != nil && info.IsGuest && info.ClientAddr == addr {
					count++
				}
				return true
			})
			return true
		})
		return count
	}

	clientEnter := func(c *WsSyncConn, body any, clientAddr string) (curUser *model.UserModel, curConnInfo *ConnInfo) {
		if body != nil {
			// 有身份信息
			m, ok := body.(map[string]any)
			if !ok {
				return nil, nil
			}
			tokenAny, exists := m["token"]
			if !exists {
				return nil, nil
			}
			token, ok := tokenAny.(string)
			if !ok {
				return nil, nil
			}
			token = strings.TrimSpace(token)
			observer := false
			observerSlug := ""
			observerWorldID := ""
			mobileBrowser := false
			suppressExternalNotification := true
			if value, ok := m["mobileBrowser"].(bool); ok {
				mobileBrowser = value
			}
			if value, ok := m["suppressExternalNotification"].(bool); ok {
				suppressExternalNotification = value
			}
			if observerRaw, exists := m["observer"]; exists {
				if observerValue, ok := observerRaw.(bool); ok {
					observer = observerValue
				}
			}
			if observerSlugRaw, exists := m["observerSlug"]; exists {
				if slugValue, ok := observerSlugRaw.(string); ok {
					observerSlug = strings.TrimSpace(slugValue)
				}
			}
			if observer && observerSlug != "" {
				world, _, err := service.ResolveWorldObserverLink(observerSlug)
				if err != nil || world == nil || strings.TrimSpace(world.ID) == "" {
					_ = c.WriteJSON(protocol.GatewayPayloadStructure{
						Op: protocol.OpReady,
						Body: map[string]any{
							"errorMsg": "observer link invalid",
						},
					})
					return nil, nil
				}
				observerWorldID = strings.TrimSpace(world.ID)
			}

			var user *model.UserModel
			var err error

			if token == "" {
				guestConnCount := countGuestConnectionsByAddr(clientAddr)
				if guestConnCount >= maxGuestConnectionsPerAddr {
					log.Printf("[WS] guest 来源连接数超限，拒绝连接: addr=%s count=%d", clientAddr, guestConnCount)
					_ = c.WriteJSON(protocol.GatewayPayloadStructure{
						Op: protocol.OpReady,
						Body: map[string]any{
							"errorMsg": "guest connection limit reached",
						},
					})
					return nil, nil
				}
				guestID := fmt.Sprintf("guest-%s", utils.NewIDWithLength(12))
				user = &model.UserModel{
					Username: "guest",
					Nickname: "Guest",
				}
				user.ID = guestID
				m, _ := userId2ConnInfo.LoadOrStore(user.ID, &utils.SyncMap[*WsSyncConn, *ConnInfo]{})
				curConnInfo = &ConnInfo{
					Conn:                         c,
					ClientAddr:                   clientAddr,
					LastPingTime:                 time.Now().UnixMilli(),
					LastAliveTime:                time.Now().UnixMilli(),
					User:                         user,
					IsGuest:                      true,
					IsObserver:                   observer,
					ObserverSlug:                 observerSlug,
					ObserverWorldID:              observerWorldID,
					TypingState:                  protocol.TypingStateSilent,
					TypingIcMode:                 "ic",
					Focused:                      true,
					MobileBrowser:                mobileBrowser,
					SuppressExternalNotification: suppressExternalNotification,
					NotificationStateUpdatedAt:   time.Now().UnixMilli(),
				}
				m.Store(c, curConnInfo)
				curUser = user
				if collector := metrics.Get(); collector != nil {
					collector.RecordConnectionOpened(user.ID)
					collector.RecordUserHeartbeat(user.ID)
				}
				_ = c.WriteJSON(protocol.GatewayPayloadStructure{
					Op: protocol.OpReady,
					Body: map[string]any{
						"user":  curUser,
						"guest": true,
					},
				})
				return
			}

			if len(token) == 32 {
				user, err = model.BotVerifyAccessToken(token)
			} else {
				user, err = model.UserVerifyAccessToken(token)
			}

			if err == nil {
				m, _ := userId2ConnInfo.LoadOrStore(user.ID, &utils.SyncMap[*WsSyncConn, *ConnInfo]{})

				if user.IsBot {
					closedCount := 0
					m.Range(func(conn *WsSyncConn, _ *ConnInfo) bool {
						if _, deleted := m.LoadAndDelete(conn); deleted {
							conn.Close()
							closedCount++
							if collector := metrics.Get(); collector != nil {
								collector.RecordConnectionClosed(user.ID)
							}
						}
						return true
					})
					if closedCount > 0 {
						log.Printf("[WS] bot %s 旧连接已清理: %d", user.ID, closedCount)
					}
				}

				// 检查并清理超限连接（保留 maxConnectionsPerUser-1 个，为新连接腾出空间）
				for m.Len() >= maxConnectionsPerUser {
					var oldestConn *WsSyncConn
					var oldestTime int64 = time.Now().UnixMilli() + 1
					m.Range(func(conn *WsSyncConn, info *ConnInfo) bool {
						lastAlive := info.LastAliveTime
						if lastAlive == 0 {
							lastAlive = info.LastPingTime
						}
						if lastAlive < oldestTime {
							oldestTime = lastAlive
							oldestConn = conn
						}
						return true
					})
					if oldestConn != nil {
						if _, deleted := m.LoadAndDelete(oldestConn); deleted {
							log.Printf("[WS] 用户 %s 连接数超限，关闭最旧连接", user.ID)
							oldestConn.Close()
							if collector := metrics.Get(); collector != nil {
								collector.RecordConnectionClosed(user.ID)
							}
						}
					} else {
						break
					}
				}

				curConnInfo = &ConnInfo{
					Conn:                         c,
					ClientAddr:                   clientAddr,
					LastPingTime:                 time.Now().UnixMilli(),
					LastAliveTime:                time.Now().UnixMilli(),
					User:                         user,
					IsObserver:                   observer,
					ObserverSlug:                 observerSlug,
					ObserverWorldID:              observerWorldID,
					TypingState:                  protocol.TypingStateSilent,
					TypingIcMode:                 "ic",
					Focused:                      true,
					MobileBrowser:                mobileBrowser,
					SuppressExternalNotification: suppressExternalNotification,
					NotificationStateUpdatedAt:   time.Now().UnixMilli(),
				}
				m.Store(c, curConnInfo)

				curUser = user
				if collector := metrics.Get(); collector != nil {
					collector.RecordConnectionOpened(user.ID)
					collector.RecordUserHeartbeat(user.ID)
				}
				_ = c.WriteJSON(protocol.GatewayPayloadStructure{
					Op: protocol.OpReady,
					Body: map[string]any{
						"user": curUser,
					},
				})
				return
			}
		}

		_ = c.WriteJSON(protocol.GatewayPayloadStructure{
			Op: protocol.OpReady,
			Body: map[string]any{
				"errorMsg": "no auth",
			},
		})
		return nil, nil
	}

	go func() {
		// 导入进度广播
		progressCh := service.SubscribeImportProgress()
		defer service.UnsubscribeImportProgress(progressCh)

		for event := range progressCh {
			// 广播到频道内的所有连接
			userId2ConnInfo.Range(func(userId string, connMap *utils.SyncMap[*WsSyncConn, *ConnInfo]) bool {
				connMap.Range(func(conn *WsSyncConn, info *ConnInfo) bool {
					if info.ChannelId == event.ChannelID {
						writeConnJSONAndPrune(connMap, conn, protocol.GatewayPayloadStructure{
							Op: protocol.OpEvent,
							Body: map[string]any{
								"type":      "chat-import-progress",
								"channelId": event.ChannelID,
								"progress":  event,
							},
						})
					}
					return true
				})
				return true
			})
		}
	}()

	// 全局连接健康检查，定期清理僵尸连接
	go func() {
		// 使用更短的间隔以支持 BOT 的 15s 检查周期
		ticker := time.NewTicker(botHealthCheckIntervalSeconds * time.Second)
		defer ticker.Stop()

		for range ticker.C {
			now := time.Now().UnixMilli()
			cleanedCount := 0

			userId2ConnInfo.Range(func(userId string, connMap *utils.SyncMap[*WsSyncConn, *ConnInfo]) bool {
				type staleEntry struct {
					conn           *WsSyncConn
					timeoutSeconds int64
				}
				var staleConns []staleEntry
				connMap.Range(func(conn *WsSyncConn, info *ConnInfo) bool {
					lastAlive := info.LastAliveTime
					if lastAlive == 0 {
						lastAlive = info.LastPingTime
					}
					// BOT 使用更短的超时阈值
					timeoutSeconds := int64(connectionMaxIdleSeconds)
					if info.User != nil && info.User.IsBot {
						timeoutSeconds = int64(botConnectionMaxIdleSeconds)
					}
					cutoff := now - (timeoutSeconds * 1000)
					if lastAlive < cutoff {
						staleConns = append(staleConns, staleEntry{conn: conn, timeoutSeconds: timeoutSeconds})
					}
					return true
				})

				for _, entry := range staleConns {
					if _, deleted := connMap.LoadAndDelete(entry.conn); deleted {
						log.Printf("[WS] 健康检查：关闭用户 %s 的僵尸连接（无心跳超 %d 秒）", userId, entry.timeoutSeconds)
						entry.conn.closeWithReason("idle_timeout")
						cleanedCount++
						if collector := metrics.Get(); collector != nil {
							collector.RecordConnectionClosed(userId)
						}
					}
				}
				return true
			})

			if cleanedCount > 0 {
				log.Printf("[WS] 健康检查完成，清理了 %d 个僵尸连接", cleanedCount)
			}
		}
	}()

	app.Use(joinWebPath(webUrl, "ws"), func(c *fiber.Ctx) error {
		// IsWebSocketUpgrade returns true if the client
		// requested upgrade to the WebSocket protocol.
		if websocket.IsWebSocketUpgrade(c) {
			c.Locals("allowed", true)
			return c.Next()
		}
		return fiber.ErrUpgradeRequired
	})

	app.Get(joinWebPath(webUrl, "ws/seal"), websocket.New(func(rawConn *websocket.Conn) {
		// websocket.Conn bindings https://pkg.go.dev/github.com/fasthttp/websocket?tab=doc#pkg-index
		var (
			msg         []byte
			err         error
			curUser     *model.UserModel
			curConnInfo *ConnInfo
		)
		c := newChatConn(rawConn, outboundQueueSize, qos)
		clientAddr := normalizeRemoteAddr(rawConn.RemoteAddr().String())
		preAuthReleased := false
		preAuthGlobalCount, preAuthAddrCount := addPreAuthConnection(clientAddr)
		setReadDeadline := func(authenticated bool) {
			timeout := time.Duration(preAuthIdentifyTimeoutSeconds) * time.Second
			if authenticated {
				timeout = time.Duration(connectionMaxIdleSeconds) * time.Second
			}
			_ = rawConn.SetReadDeadline(time.Now().Add(timeout))
		}
		if preAuthGlobalCount > maxPreAuthConnectionsGlobal || preAuthAddrCount > maxPreAuthConnectionsPerAddr {
			log.Printf("[WS] pre-auth 连接超限，拒绝连接: addr=%s global=%d addrCount=%d", clientAddr, preAuthGlobalCount, preAuthAddrCount)
			_ = c.WriteJSON(protocol.GatewayPayloadStructure{
				Op: protocol.OpReady,
				Body: map[string]any{
					"errorMsg": "too many pending websocket connections",
				},
			})
			_ = c.Close()
			releasePreAuthConnection(clientAddr)
			return
		}
		setReadDeadline(false)
		// 统一在 handler 退出时关闭底层连接，避免 read loop 退出后遗留 CLOSE_WAIT。
		defer func() {
			if !preAuthReleased {
				releasePreAuthConnection(clientAddr)
			}
			_ = c.CloseAndWait()
		}()

		lastFrame := time.Now()
		// 设置pong处理器，收到pong时更新连接活跃状态
		rawConn.SetPongHandler(func(appData string) error {
			lastFrame = time.Now()
			qos.pong(c.peer.Load(), appData, time.Now())
			if curConnInfo != nil {
				curConnInfo.LastAliveTime = time.Now().UnixMilli()
			}
			if curUser != nil {
				setReadDeadline(true)
			}
			return nil
		})

		// 启动ping goroutine，定期发送WebSocket ping帧检测连接是否存活。
		// handler 返回前必须等待它退出，避免框架回收 hijackConn 时仍有控制帧写入。
		pingDone := make(chan struct{})
		pingExited := make(chan struct{})
		probe := make(chan struct{}, 1)
		var bot atomic.Bool
		defer func() {
			close(pingDone)
			<-pingExited
			qos.removePeer(c.peer.Load())
		}()
		go func() {
			defer close(pingExited)
			for {
				// BOT 使用 15s ping 间隔，普通用户使用 30s
				interval := 30 * time.Second
				if bot.Load() {
					interval = time.Duration(botHealthCheckIntervalSeconds) * time.Second
				}
				select {
				case <-time.After(interval):
				case <-probe:
				case <-pingDone:
					return
				}
				payload := qos.ping(c.peer.Load())
				if err := rawConn.WriteControl(websocket.PingMessage, payload, time.Now().Add(wsDataWriteTimeout)); err != nil {
					_ = c.closeWithReason("ping_failed")
					return
				}
			}
		}()

		for {
			if _, msg, err = c.ReadMessage(); err != nil {
				reason, code := c.readFailure(err)
				log.Printf("[WS] disconnected conn=%d authenticated=%t reason=%s code=%d last_frame_age=%s",
					c.diagnosticID, curUser != nil, reason, code, time.Since(lastFrame))
				// 解析错误或超时
				break
			}
			lastFrame = time.Now()
			setReadDeadline(curUser != nil)
			if curConnInfo != nil {
				curConnInfo.LastAliveTime = time.Now().UnixMilli()
			}

			solved := false
			gatewayMsg := protocol.GatewayPayloadStructure{}
			err := json.Unmarshal(msg, &gatewayMsg)
			if err == nil {
				// 信令
				switch gatewayMsg.Op {
				case protocol.OpIdentify:
					if curUser != nil {
						log.Printf("[WS] duplicate identify from %s user=%s, ignored", clientAddr, curUser.ID)
						_ = c.WriteJSON(protocol.GatewayPayloadStructure{
							Op: protocol.OpReady,
							Body: map[string]any{
								"errorMsg": "already identified",
							},
						})
						solved = true
						break
					}
					before, _ := model.DBPoolStats()
					curUser, curConnInfo = clientEnter(c, gatewayMsg.Body, clientAddr)
					c.logSlowDispatch("identify", lastFrame, before.WaitCount, before.WaitDuration)
					if curUser == nil {
						_ = c.Close()
						return
					}
					bot.Store(curUser.IsBot)
					if !curUser.IsBot {
						p := &qosPeer{user: curUser.ID, probe: probe}
						c.peer.Store(p)
						if qos.cfg.Load().Enabled {
							p.requestProbe()
						}
					}
					if !preAuthReleased {
						releasePreAuthConnection(clientAddr)
						preAuthReleased = true
					}
					setReadDeadline(true)
					solved = true
				case protocol.OpPing:
					if curUser == nil {
						log.Printf("[WS] op ping before identify from %s, closing", clientAddr)
						_ = c.WriteJSON(protocol.GatewayPayloadStructure{
							Op: protocol.OpReady,
							Body: map[string]any{
								"errorMsg": "identify required",
							},
						})
						_ = c.Close()
						return
					}
					now := time.Now().UnixMilli()
					var activeChannel string
					focusChanged := false
					if info, ok := userId2ConnInfo.Load(curUser.ID); ok {
						if info2, ok := info.Load(c); ok {
							if bodyMap, ok := gatewayMsg.Body.(map[string]any); ok {
								if focusedRaw, exists := bodyMap["focused"]; exists {
									if focusedVal, ok := focusedRaw.(bool); ok {
										if info2.Focused != focusedVal {
											info2.Focused = focusedVal
											focusChanged = true
										}
									}
								}
								if mobileRaw, exists := bodyMap["mobileBrowser"]; exists {
									if mobileVal, ok := mobileRaw.(bool); ok {
										info2.MobileBrowser = mobileVal
									}
								}
								if suppressRaw, exists := bodyMap["suppressExternalNotification"]; exists {
									if suppressVal, ok := suppressRaw.(bool); ok {
										info2.SuppressExternalNotification = suppressVal
										info2.NotificationStateUpdatedAt = now
									}
								}
								if latencyRaw, exists := bodyMap["latency"]; exists {
									const maxReasonableLatencyMs int64 = 60_000
									var lat int64 = -1
									switch v := latencyRaw.(type) {
									case float64:
										lat = int64(v)
									case int:
										lat = int64(v)
									case int64:
										lat = v
									}
									if lat >= 0 && lat <= maxReasonableLatencyMs {
										info2.LatencyMs = lat
									}
								}
							}
							info2.LastPingTime = now
							info2.LastAliveTime = now
							activeChannel = info2.ChannelId
						}
					}
					if collector := metrics.Get(); collector != nil && curUser != nil {
						collector.RecordUserHeartbeat(curUser.ID)
					}
					_ = c.enqueueInteractiveJSON(wsReliableClassOther, wsOutboundDiagnosticNone, protocol.GatewayPayloadStructure{
						Op: protocol.OpPong,
					})
					// 仅在焦点状态变化时触发在线态广播，避免每次 ping 放大 CPU。
					if activeChannel != "" && focusChanged {
						if shouldBroadcastChannelPresence(activeChannel, now) {
							ctx := &ChatContext{
								ChannelUsersMap: channelUsersMap,
								UserId2ConnInfo: userId2ConnInfo,
							}
							ctx.BroadcastChannelPresence(activeChannel)
						}
					}
					solved = true
				case protocol.OpLatencyProbe:
					if curUser == nil {
						log.Printf("[WS] op latency probe before identify from %s, closing", clientAddr)
						_ = c.WriteJSON(protocol.GatewayPayloadStructure{
							Op: protocol.OpReady,
							Body: map[string]any{
								"errorMsg": "identify required",
							},
						})
						_ = c.Close()
						return
					}
					latencyBody := protocol.LatencyPayload{}
					if bodyMap, ok := gatewayMsg.Body.(map[string]any); ok {
						if idRaw, exists := bodyMap["id"]; exists {
							if v, ok := idRaw.(string); ok {
								latencyBody.ID = v
							}
						}
						if sentRaw, exists := bodyMap["clientSentAt"]; exists {
							switch v := sentRaw.(type) {
							case float64:
								latencyBody.ClientSentAt = int64(v)
							case int64:
								latencyBody.ClientSentAt = v
							case int:
								latencyBody.ClientSentAt = int64(v)
							}
						}
					}
					latencyBody.ServerSentAt = time.Now().UnixMilli()
					payload := protocol.GatewayPayloadStructure{Op: protocol.OpLatencyResult, Body: latencyBody}
					_ = c.enqueueInteractiveJSON(wsReliableClassOther, wsOutboundDiagnosticNone, payload)
					solved = true
				}
			}

			if !solved {
				if curUser == nil {
					log.Printf("[WS] api payload before identify from %s, closing", clientAddr)
					_ = c.WriteJSON(protocol.GatewayPayloadStructure{
						Op: protocol.OpReady,
						Body: map[string]any{
							"errorMsg": "identify required",
						},
					})
					_ = c.Close()
					return
				}
				apiMsg := ApiMsgPayload{}
				err := json.Unmarshal(msg, &apiMsg)
				before, _ := model.DBPoolStats()
				// A previous command may have switched channel; such app
				// sessions are revoked before anything else runs.
				channelAppSyncConnection(c, curConnInfo)

				ctx := &ChatContext{
					Conn:            c,
					User:            curUser,
					Echo:            apiMsg.Echo,
					ConnInfo:        curConnInfo,
					ChannelUsersMap: channelUsersMap,
					UserId2ConnInfo: userId2ConnInfo,
				}

				if err == nil {
					if ctx.IsReadOnly() {
						if _, ok := guestAllowedAPIs[apiMsg.Api]; !ok {
							_ = c.WriteJSON(&struct {
								Echo string `json:"echo"`
								Err  string `json:"err"`
							}{Echo: ctx.Echo, Err: "guest_readonly"})
							solved = true
						}
					}
					if solved {
						continue
					}

					// Handle BOT response (api field is empty)
					if apiMsg.Api == "" && apiMsg.Echo != "" {
						if HandleBotInteractionResponse(ctx, apiMsg.Echo, apiMsg.Data) {
							solved = true
							continue
						}
						if len(apiMsg.Data) > 0 && HandleCharacterResponse(apiMsg.Echo, apiMsg.Data) {
							solved = true
							continue
						}
					}

					// 频道相关的非自设API基本都是改为不再需要传入guild_id
					switch apiMsg.Api {
					case "world.presentation.control":
						apiWrap(ctx, msg, apiWorldPresentationControl)
						solved = true
					case "world.presentation.play":
						apiWrap(ctx, msg, apiWorldPresentationPlay)
						solved = true
					case "theater.subscribe":
						apiTheaterSubscribeWs(ctx, msg)
						solved = true
					case "theater.renderer.register":
						apiTheaterRendererRegisterWs(ctx, msg)
						solved = true
					case "theater.renderer.reply":
						apiTheaterRendererReplyWs(ctx, msg)
						solved = true
					case "theater.renderer.step":
						apiTheaterRendererStepWs(ctx, msg)
						solved = true
					case "theater.renderer.unregister":
						apiTheaterRendererUnregisterWs(ctx, msg)
						solved = true
					case "theater.unsubscribe":
						apiTheaterUnsubscribeWs(ctx, msg)
						solved = true
					case "theater.preload":
						apiTheaterPreloadWs(ctx, msg)
						solved = true
					case "theater.scene.audio":
						apiTheaterSceneAudioWs(ctx, msg)
						solved = true
					case "theater.pointer":
						apiTheaterPointerWs(ctx, msg)
						solved = true
					// Sticky Note APIs
					case "sticky-note.update":
						apiWrap(ctx, msg, apiStickyNoteUpdateWs)
						solved = true
					case "sticky-note.delete":
						apiWrap(ctx, msg, apiStickyNoteDeleteWs)
						solved = true
					case "sticky-note.push":
						apiWrap(ctx, msg, apiStickyNotePushWs)
						solved = true

					case "channel.create":
						apiWrap(ctx, msg, apiChannelCreate)
						solved = true
					case "channel.private.create":
						// 私聊
						apiWrap(ctx, msg, apiChannelPrivateCreate)
						solved = true
					case "channel.list":
						apiWrap(ctx, msg, apiChannelList)
						solved = true
					case "channel.favorite.list":
						apiWrap(ctx, msg, apiChannelFavoriteList)
						solved = true

					case "channel.members_count": // 自设API
						apiWrap(ctx, msg, apiChannelMemberCount)
						solved = true
					case "channel.member.list.online": // 自设API: 获取频道内在线用户
						apiWrap(ctx, msg, apiChannelMemberListOnline)
						solved = true
					case "channel.member.list": // 自设API: 获取频道成员
						apiWrap(ctx, msg, apiChannelMemberList)
						solved = true
					case "channel.extension.storage.get":
						apiWrap(ctx, msg, apiChannelExtensionStorageGet)
						solved = true
					case "channel.extension.storage.set":
						apiWrap(ctx, msg, apiChannelExtensionStorageSet)
						solved = true
					case "channel.extension.storage.delete":
						apiWrap(ctx, msg, apiChannelExtensionStorageDelete)
						solved = true
					case "channel.extension.storage.list":
						apiWrap(ctx, msg, apiChannelExtensionStorageList)
						solved = true
					case "channel.extension.storage.snapshot":
						apiWrap(ctx, msg, apiChannelExtensionStorageSnapshot)
						solved = true
					case "channel.extension.host":
						apiWrap(ctx, msg, apiChannelExtensionHost)
						solved = true
					case "channel.extension.events.publish":
						apiWrap(ctx, msg, apiChannelExtensionEventPublish)
						solved = true
					case "channel.extension.events.subscribe":
						apiWrap(ctx, msg, apiChannelExtensionEventSubscribe)
						solved = true
					case "channel.extension.session.open":
						apiWrap(ctx, msg, apiChannelAppSessionOpen)
						solved = true
					case "channel.extension.session.close":
						apiWrap(ctx, msg, apiChannelAppSessionClose)
						solved = true
					case "channel.extension.backend.call":
						// Responds asynchronously; never waits for JS here.
						apiChannelAppBackendCall(ctx, msg)
						solved = true
					case "channel.extension.interop":
						// Cross-app calls on an app session; asynchronous like backend.call.
						apiChannelAppInterop(ctx, msg)
						solved = true
					case "iform.storage.get":
						apiWrap(ctx, msg, apiIFormStorageGet)
						solved = true
					case "iform.storage.set":
						apiWrap(ctx, msg, apiIFormStorageSet)
						solved = true
					case "iform.storage.delete":
						apiWrap(ctx, msg, apiIFormStorageDelete)
						solved = true
					case "iform.storage.list":
						apiWrap(ctx, msg, apiIFormStorageList)
						solved = true
					case "iform.storage.snapshot":
						apiWrap(ctx, msg, apiIFormStorageSnapshot)
						solved = true
					case "iform.event.publish":
						apiWrap(ctx, msg, apiIFormEventPublish)
						solved = true
					case "iform.event.subscribe":
						apiWrap(ctx, msg, apiIFormEventSubscribe)
						solved = true
					case "channel.private.list": // 自设API：获取私聊频道
						apiWrap(ctx, msg, apiFriendChannelList)
						solved = true
						// 获取好友: https://satori.js.org/zh-CN/resources/user.html
					case "channel.enter":
						apiWrap(ctx, msg, apiChannelEnter)
						solved = true
					case "channel.dice.default.set":
						apiWrap(ctx, msg, apiChannelDefaultDiceUpdate)
						solved = true
					case "channel.feature.update":
						apiWrap(ctx, msg, apiChannelFeatureUpdate)
						solved = true
					case "channel.bot_whisper.forward.update":
						apiWrap(ctx, msg, apiChannelBotWhisperForwardUpdate)
						solved = true
						// case "guild.list":
					//	 apiChannelList(c, msg, apiMsg.Echo)
					//	 solved = true

					case "friend.request.list": // 自设api，获取申请加我的用户列表
						apiWrap(ctx, msg, apiFriendRequestList)
						solved = true
					case "friend.request.sender.list": // 自设api，获取申请加我的用户列表
						apiWrap(ctx, msg, apiFriendRequestSenderList)
						solved = true
					case "friend.request.create": // 自设api，添加好友
						apiWrap(ctx, msg, apiFriendRequestCreate)
						solved = true
					case "friend.delete": // 自设api，删除好友
						apiWrap(ctx, msg, apiFriendDelete)
						solved = true
					case "friend.approve":
						apiWrap(ctx, msg, apiFriendRequestApprove)
						solved = true

					case "message.create":
						apiWrap(ctx, msg, apiMessageCreate)
						solved = true
					case "message.forward.batch":
						apiWrap(ctx, msg, apiMessageForwardBatch)
						solved = true
					case "message.update":
						apiWrap(ctx, msg, apiMessageUpdateVersioned)
						solved = true
					case "message.appearance.preview":
						apiWrap(ctx, msg, apiMessageAppearancePreview)
						solved = true
					case "message.appearance.apply":
						apiWrap(ctx, msg, apiMessageAppearanceApply)
						solved = true
					case "widget.interact":
						apiWrap(ctx, msg, apiWidgetInteract)
						solved = true
					case "message.delete":
						apiWrap(ctx, msg, apiMessageDelete)
						solved = true
					case "message.remove":
						apiWrap(ctx, msg, apiMessageRemove)
						solved = true
					case "message.reorder":
						apiWrap(ctx, msg, apiMessageReorder)
						solved = true
					case "message.reorder.log":
						apiWrap(ctx, msg, apiLogMessageReorder)
						solved = true
					case "message.reorder.restore":
						apiWrap(ctx, msg, apiLogMessageReorderRestore)
						solved = true
					case "log.presence.update":
						apiWrap(ctx, msg, apiLogPresenceUpdate)
						solved = true
					case "log.presence.leave":
						apiWrap(ctx, msg, apiLogPresenceLeave)
						solved = true
					case "message.reorder.batch":
						apiWrap(ctx, msg, apiMessageReorderBatch)
						solved = true
					case "message.relocate.batch":
						apiWrap(ctx, msg, apiMessageRelocateBatch)
						solved = true
					case "message.list":
						apiWrap(ctx, msg, apiMessageList)
						solved = true
					case "message.get":
						apiWrap(ctx, msg, apiMessageGet)
						solved = true
					case "message.order.get":
						apiWrap(ctx, msg, apiMessageOrderGet)
						solved = true
					case "message.first":
						apiWrap(ctx, msg, apiMessageFirst)
						solved = true
					case "message.revoked.draft":
						apiWrap(ctx, msg, apiMessageRevokedDraft)
						solved = true
					case "message.context":
						apiWrap(ctx, msg, apiMessageContext)
						solved = true
					case "chat.export.test":
						apiWrap(ctx, msg, apiChatExportTest)
						solved = true
					case "message.archive":
						apiWrap(ctx, msg, apiMessageArchive)
						solved = true
					case "message.archive.before":
						apiWrap(ctx, msg, apiMessageArchiveBefore)
						solved = true
					case "message.unarchive":
						apiWrap(ctx, msg, apiMessageUnarchive)
						solved = true
					case "message.pin":
						apiWrap(ctx, msg, apiMessagePin)
						solved = true
					case "message.unpin":
						apiWrap(ctx, msg, apiMessageUnpin)
						solved = true
					case "message.pin.list":
						apiWrap(ctx, msg, apiMessagePinList)
						solved = true
					case "message.edit.history":
						apiWrap(ctx, msg, apiMessageEditHistory)
						solved = true
					case "message.typing":
						apiWrap(ctx, msg, apiMessageTyping)
						solved = true

					case "asset.upload":
						apiWrap(ctx, msg, apiAssetUpload)
						solved = true

					case "unread.count":
						apiWrap(ctx, msg, apiUnreadCount)

					case "guild.member.list":
						apiWrap(ctx, msg, apiGuildMemberList)
						solved = true

					case "bot.info.set_name":
						apiBotInfoSetName(ctx, msg)
						solved = true
					case "bot.command.register":
						apiBotCommandRegister(ctx, msg)
						solved = true
					case "bot.interact":
						apiBotInteractWs(ctx, msg)
						solved = true
					case "bot.nickname_sync.dispatch":
						apiBotNicknameSyncDispatch(ctx, msg)
						solved = true
					case "bot.channel_member.set_name":
						apiBotChannelMemberSetName(ctx, msg)
						solved = true

					// Character card APIs (SealChat ↔ SealDice RPC)
					case "character.get":
						apiCharacterGet(ctx, msg)
						solved = true
					case "character.set":
						apiCharacterSet(ctx, msg)
						solved = true
					case "character.list":
						apiCharacterList(ctx, msg)
						solved = true
					case "character.capability.test":
						apiCharacterCapabilityTest(ctx, msg)
						solved = true
					case "character.new":
						apiCharacterNew(ctx, msg)
						solved = true
					case "character.save":
						apiCharacterSave(ctx, msg)
						solved = true
					case "character.tag":
						apiCharacterTag(ctx, msg)
						solved = true
					case "character.untagAll":
						apiCharacterUntagAll(ctx, msg)
						solved = true
					case "character.load":
						apiCharacterLoad(ctx, msg)
						solved = true
					case "character.delete":
						apiCharacterDelete(ctx, msg)
						solved = true
					case "character.badge.broadcast":
						apiWrap(ctx, msg, apiCharacterBadgeBroadcast)
						solved = true
					case "character.badge.snapshot":
						apiWrap(ctx, msg, apiCharacterBadgeSnapshot)
						solved = true
					case "character.online.card.request":
						apiWrap(ctx, msg, apiCharacterOnlineCardRequest)
						solved = true
					case "character.online.card.broadcast":
						apiWrap(ctx, msg, apiCharacterOnlineCardBroadcast)
						solved = true
					case "character.online.card.snapshot":
						apiWrap(ctx, msg, apiCharacterOnlineCardSnapshot)
						solved = true
					case "character.snapshot.list":
						apiWrap(ctx, msg, apiCharacterSnapshotList)
						solved = true
					case "character.snapshot.upsert":
						apiWrap(ctx, msg, apiCharacterSnapshotUpsert)
						solved = true
					case "character.snapshot.clear":
						apiWrap(ctx, msg, apiCharacterSnapshotClear)
						solved = true
					case "character.snapshot.settings.get":
						apiWrap(ctx, msg, apiCharacterSnapshotSettingsGet)
						solved = true
					case "character.snapshot.settings.update":
						apiWrap(ctx, msg, apiCharacterSnapshotSettingsUpdate)
						solved = true
					case "character.snapshot.preference.get":
						apiWrap(ctx, msg, apiCharacterSnapshotPreferenceGet)
						solved = true
					case "character.snapshot.preference.update":
						apiWrap(ctx, msg, apiCharacterSnapshotPreferenceUpdate)
						solved = true
					case "avatar.card.settings.get":
						apiWrap(ctx, msg, apiAvatarCardSettingsGet)
						solved = true
					case "avatar.card.settings.update":
						apiWrap(ctx, msg, apiAvatarCardSettingsUpdate)
						solved = true
					case "avatar.card.bot_mutation.status":
						apiAvatarBotMutationStatusWs(ctx, msg)
						solved = true
					case "avatar.card.bot_mutation.delegate":
						apiAvatarBotMutationDelegateWs(ctx, msg)
						solved = true
					case "avatar.card.bot_mutation.respond":
						apiWrap(ctx, msg, apiAvatarBotMutationRespond)
						solved = true
					case "world.character_state.list":
						apiWrap(ctx, msg, apiWorldCharacterStateList)
						solved = true
					case "world.character_state.patch":
						apiWrap(ctx, msg, apiWorldCharacterStatePatch)
						solved = true
					case "character.remark.broadcast":
						apiWrap(ctx, msg, apiCharacterRemarkBroadcast)
						solved = true
					case "character.remark.snapshot":
						apiWrap(ctx, msg, apiCharacterRemarkSnapshot)
						solved = true
					case "auth.quick_login.approve":
						apiWrap(ctx, msg, apiQuickLoginApprove)
						solved = true
					case "auth.quick_login.deny":
						apiWrap(ctx, msg, apiQuickLoginDeny)
						solved = true
					}
					if solved {
						c.logSlowDispatch(apiMsg.Api, lastFrame, before.WaitCount, before.WaitDuration)
					}
				}
			}

			// 避免逐消息日志在高并发场景放大 CPU 与 IO 压力。
			// if err = c.WriteMessage(mt, msg); err != nil {
			//	log.Println("write:", err)
			//	break
			// }
		}

		// 连接断开，补发停止输入信令
		if curConnInfo != nil && curConnInfo.TypingEnabled && curConnInfo.ChannelId != "" && curUser != nil {
			ctx := &ChatContext{
				Conn:            c,
				User:            curUser,
				ConnInfo:        curConnInfo,
				ChannelUsersMap: channelUsersMap,
				UserId2ConnInfo: userId2ConnInfo,
			}

			channel, _ := model.ChannelGet(curConnInfo.ChannelId)
			if channel.ID != "" {
				channelData := channel.ToProtocolType()
				member, _ := model.MemberGetByUserIDAndChannelID(curUser.ID, curConnInfo.ChannelId, curUser.Nickname)

				event := &protocol.Event{
					Type:    protocol.EventTypingPreview,
					Channel: channelData,
					User:    curUser.ToProtocolType(),
					Typing: &protocol.TypingPreview{
						State:   protocol.TypingStateSilent,
						Enabled: false,
						Content: "",
						DraftID: curConnInfo.TypingDraftID,
					},
				}
				tone := curConnInfo.TypingIcMode
				if tone == "" {
					tone = "ic"
				}
				event.Typing.ICMode = tone
				event.Typing.Tone = tone
				if member != nil {
					event.Member = member.ToProtocolType()
				}

				ctx.BroadcastEventInChannelExcept(curConnInfo.ChannelId, []string{curUser.ID}, event)
			}

			curConnInfo.TypingEnabled = false
			curConnInfo.TypingState = protocol.TypingStateSilent
			curConnInfo.TypingContent = ""
			curConnInfo.TypingUpdatedAt = 0
			curConnInfo.TypingIcMode = "ic"
			curConnInfo.TypingIdentityID = ""
			curConnInfo.TypingIdentityVariantID = ""
			curConnInfo.TypingOrderKey = 0
			curConnInfo.TypingDraftID = ""
			curConnInfo.TypingStartedAt = 0
			curConnInfo.TypingPlacementMode = ""
			curConnInfo.TypingPlacementMessageID = ""
		}

		// 连接断开时删除该 conn 在所有用户映射中的残留，避免历史脏数据泄漏。
		if curConnInfo != nil {
			worldPresentationControllers.set(curConnInfo.ChannelId, c, false)
			curConnInfo.closeTheaterQueue()
		}
		dropLogPresence(c)
		channelAppCloseConnection(c)
		affectedUserIDs := map[string]struct{}{}
		affectedChannelIDs := map[string]struct{}{}
		if curConnInfo != nil && curConnInfo.ChannelId != "" {
			affectedChannelIDs[curConnInfo.ChannelId] = struct{}{}
		}
		userId2ConnInfo.Range(func(key string, value *utils.SyncMap[*WsSyncConn, *ConnInfo]) bool {
			if info, deleted := value.LoadAndDelete(c); deleted {
				affectedUserIDs[key] = struct{}{}
				if info != nil && info.ChannelId != "" {
					affectedChannelIDs[info.ChannelId] = struct{}{}
				}
			}
			return true
		})
		if collector := metrics.Get(); collector != nil {
			for userID := range affectedUserIDs {
				collector.RecordConnectionClosed(userID)
			}
		}
		presenceCleanupUsers := affectedUserIDs
		if len(presenceCleanupUsers) == 0 && curUser != nil {
			presenceCleanupUsers = map[string]struct{}{curUser.ID: {}}
		}
		ctx := &ChatContext{
			ChannelUsersMap: channelUsersMap,
			UserId2ConnInfo: userId2ConnInfo,
		}
		for chId := range affectedChannelIDs {
			value, ok := channelUsersMap.Load(chId)
			if !ok || value == nil {
				continue
			}
			changed := false
			for userID := range presenceCleanupUsers {
				if !value.Exists(userID) {
					continue
				}
				if !userHasChannelConnection(userID, chId, userId2ConnInfo, nil) {
					value.Delete(userID)
					changed = true
				}
			}
			if changed {
				ctx.BroadcastChannelPresence(chId)
			}
		}
	}, websocket.Config{
		EnableCompression: true,
	}))
}
