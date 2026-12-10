package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	fastws "github.com/fasthttp/websocket"
	"github.com/gofiber/contrib/websocket"
	"github.com/gofiber/fiber/v2"

	"sealchat/pkg/channelapp"
	"sealchat/service"
)

// External gateway of a world app: REST and WebSocket entries for one app
// instance, authenticated by the world app's single token. The token comes
// from `Authorization: Bearer` (REST and server-side WebSocket clients) or
// from the first frame of a browser WebSocket; it is never read from the URL.
// Every call becomes an external execution without user on the instance's
// existing runtime; scripts get bounded DTOs, never the Fiber context, the
// raw socket or arbitrary response headers of the main site.

const channelAppExternalAuthTimeout = 5 * time.Second

const (
	channelAppExternalMaxPending  = 64
	channelAppExternalSocketQueue = 64
	channelAppExternalMaxQuery    = 32
	channelAppExternalMaxHeaders  = 16
)

var channelAppExternalPendingSockets atomic.Int32

func bindChannelAppExternalRoutes(v1 fiber.Router) {
	v1.Get("/channel-apps/templates/:templateId/backend/ws", upgradeTemplateBackend)
	external := v1.Group("/channel-apps/:worldAppId/instances/:instanceId/external")
	external.All("/*", channelAppExternalEntry)
}

// isChannelAppExternalPath lets HeaderReceived cap external bodies early.
func isChannelAppExternalPath(requestURI string) bool {
	path := strings.SplitN(requestURI, "?", 2)[0]
	return strings.Contains(path, "/api/v1/channel-apps/") && strings.Contains(path, "/external")
}

func channelAppExternalStatus(code string) int {
	switch code {
	case channelapp.CodeInvalidParams, channelapp.CodeChannelContextRequired:
		return fiber.StatusBadRequest
	case channelapp.CodeCapabilityDenied, channelapp.CodePermissionDenied, channelapp.CodeUserContextRequired:
		return fiber.StatusForbidden
	case channelapp.CodeNotFound:
		return fiber.StatusNotFound
	case channelapp.CodeContextChanged, channelapp.CodeConfigRequired, channelapp.CodeRevisionConflict:
		return fiber.StatusConflict
	case channelapp.CodeSessionExpired:
		return fiber.StatusUnauthorized
	case channelapp.CodePayloadTooLarge:
		return fiber.StatusRequestEntityTooLarge
	case channelapp.CodeRateLimited, channelapp.CodeQuotaExceeded:
		return fiber.StatusTooManyRequests
	case channelapp.CodeRuntimeBusy:
		return fiber.StatusServiceUnavailable
	case channelapp.CodeTimeout:
		return fiber.StatusGatewayTimeout
	case channelapp.CodeNotSupported:
		return fiber.StatusNotImplemented
	}
	return fiber.StatusInternalServerError
}

func channelAppExternalPublicError(err error) *channelapp.Error {
	if errors.Is(err, service.ErrChannelAppExternalUnauthorized) {
		return service.ErrChannelAppExternalUnauthorized
	}
	failure := channelapp.AsError(err)
	if failure.Code == channelapp.CodeInternal {
		return &channelapp.Error{Code: channelapp.CodeInternal, Message: "internal error"}
	}
	return failure
}

func channelAppExternalHeaders(c *fiber.Ctx) {
	c.Set("Cache-Control", "no-store")
	c.Set("X-Content-Type-Options", "nosniff")
	c.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; sandbox")
}

func channelAppExternalFail(c *fiber.Ctx, err error, worldAppID, instanceID string, started time.Time) error {
	failure := channelAppExternalPublicError(err)
	status := channelAppExternalStatus(failure.Code)
	if errors.Is(err, service.ErrChannelAppExternalUnauthorized) {
		status = fiber.StatusUnauthorized
		c.Set("WWW-Authenticate", `Bearer realm="sealchat-channel-app"`)
	}
	// Access log: ids, method, duration and code only; never headers or body.
	log.Printf("channel-app external: app=%s instance=%s %s status=%d code=%s %dms", worldAppID, instanceID, c.Method(), status, failure.Code, time.Since(started).Milliseconds())
	channelAppExternalHeaders(c)
	return c.Status(status).JSON(map[string]any{"code": failure.Code, "message": failure.Message, "details": failure.Details})
}

func channelAppExternalBearer(header string) (string, bool) {
	header = strings.TrimSpace(header)
	if header == "" {
		return "", false
	}
	scheme, token, ok := strings.Cut(header, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", true
	}
	return strings.TrimSpace(token), true
}

func channelAppExternalRoute(c *fiber.Ctx) (string, bool) {
	raw := c.Params("*")
	decoded, err := url.PathUnescape(raw)
	if err != nil {
		return "", false
	}
	path := "/" + strings.TrimPrefix(decoded, "/")
	return path, channelapp.ValidRoutePath(path)
}

func channelAppExternalEntry(c *fiber.Ctx) error {
	if websocket.IsWebSocketUpgrade(c) {
		return channelAppExternalUpgrade(c)
	}
	return channelAppExternalREST(c)
}

func channelAppExternalREST(c *fiber.Ctx) error {
	started := time.Now()
	worldAppID, instanceID := strings.TrimSpace(c.Params("worldAppId")), strings.TrimSpace(c.Params("instanceId"))
	method := strings.ToUpper(c.Method())
	switch method {
	case fiber.MethodGet, fiber.MethodPost, fiber.MethodPut, fiber.MethodPatch, fiber.MethodDelete:
	default:
		c.Set("Allow", "GET, POST, PUT, PATCH, DELETE")
		return channelAppExternalFail(c, channelapp.NewError(channelapp.CodeNotSupported, "method not allowed"), worldAppID, instanceID, started)
	}
	token, _ := channelAppExternalBearer(c.Get(fiber.HeaderAuthorization))
	if token == "" {
		return channelAppExternalFail(c, service.ErrChannelAppExternalUnauthorized, worldAppID, instanceID, started)
	}
	path, ok := channelAppExternalRoute(c)
	if !ok {
		return channelAppExternalFail(c, channelapp.NewError(channelapp.CodeNotFound, "unknown external route"), worldAppID, instanceID, started)
	}
	access, err := service.OpenChannelAppExternal(service.ChannelAppExternalRequest{
		WorldAppID: worldAppID, InstanceID: instanceID, ChannelID: c.Query("channel_id"), Token: token, Capability: channelapp.TargetExternalREST,
	})
	if err != nil {
		return channelAppExternalFail(c, err, worldAppID, instanceID, started)
	}
	defer access.Release()
	input, err := channelAppExternalRESTInput(c, method, path, access.ChannelID())
	if err != nil {
		return channelAppExternalFail(c, err, worldAppID, instanceID, started)
	}
	output, err := access.Invoke(c.UserContext(), method, path, input)
	if err != nil {
		return channelAppExternalFail(c, err, worldAppID, instanceID, started)
	}
	if err := channelAppExternalWriteResponse(c, output); err != nil {
		return channelAppExternalFail(c, err, worldAppID, instanceID, started)
	}
	return nil
}

// channelAppExternalRESTInput is the request DTO handed to the script:
// method, route path, query, target channel, content type and body (JSON
// when declared as JSON, text otherwise). No other request header is passed.
func channelAppExternalRESTInput(c *fiber.Ctx, method, path, channelID string) (json.RawMessage, error) {
	// Body() transparently decompresses the entire request before we can
	// enforce the external payload limit. This gateway accepts plain DTOs.
	if encoding := c.Get("Content-Encoding"); encoding != "" && !strings.EqualFold(encoding, "identity") {
		return nil, channelapp.NewError(channelapp.CodeInvalidParams, "content encoding is not supported")
	}
	body := c.BodyRaw()
	if len(body) > service.ChannelAppExternalMaxBytes {
		return nil, channelapp.NewError(channelapp.CodePayloadTooLarge, "body exceeds %d bytes", service.ChannelAppExternalMaxBytes)
	}
	query := map[string]string{}
	var queryErr error
	c.Context().QueryArgs().VisitAll(func(key, value []byte) {
		name := string(key)
		if _, seen := query[name]; seen {
			return
		}
		if len(query) >= channelAppExternalMaxQuery || !utf8.Valid(key) || !utf8.Valid(value) {
			queryErr = channelapp.NewError(channelapp.CodeInvalidParams, "too many or invalid query parameters")
			return
		}
		query[name] = string(value)
	})
	if queryErr != nil {
		return nil, queryErr
	}
	contentType := strings.ToLower(strings.TrimSpace(strings.SplitN(c.Get(fiber.HeaderContentType), ";", 2)[0]))
	input := map[string]any{"method": method, "path": path, "query": query, "channelId": nil, "contentType": contentType, "body": nil}
	if channelID != "" {
		input["channelId"] = channelID
	}
	if len(body) > 0 {
		if !utf8.Valid(body) {
			return nil, channelapp.NewError(channelapp.CodeInvalidParams, "body must be UTF-8 text or JSON")
		}
		if contentType == fiber.MIMEApplicationJSON || strings.HasSuffix(contentType, "+json") {
			if !json.Valid(body) {
				return nil, channelapp.NewError(channelapp.CodeInvalidParams, "body is not valid JSON")
			}
			input["body"] = json.RawMessage(append([]byte(nil), body...))
		} else {
			input["body"] = string(body)
		}
	}
	return json.Marshal(input)
}

var channelAppExternalHeaderName = regexp.MustCompile(`^(cache-control|etag|x-app-[a-z0-9-]{1,40})$`)

// channelAppExternalWriteResponse maps a handler result. An object with an
// integer `status` and only status/body/headers keys is a response envelope;
// anything else is a 200 JSON body. Bodies are JSON or plain text only, no
// redirects, cookies or main-site policy headers can be set.
func channelAppExternalWriteResponse(c *fiber.Ctx, output json.RawMessage) error {
	if len(output) > service.ChannelAppExternalMaxBytes {
		return channelapp.NewError(channelapp.CodePayloadTooLarge, "response exceeds %d bytes", service.ChannelAppExternalMaxBytes)
	}
	status, body, headers := fiber.StatusOK, output, map[string]string{}
	var envelope map[string]json.RawMessage
	if json.Unmarshal(output, &envelope) == nil && envelope != nil {
		var code int
		if raw, ok := envelope["status"]; ok && json.Unmarshal(raw, &code) == nil {
			extra := false
			for key := range envelope {
				if key != "status" && key != "body" && key != "headers" {
					extra = true
				}
			}
			if !extra {
				if code < 200 || code > 599 || (code >= 300 && code < 400) {
					return channelapp.NewError(channelapp.CodeAppError, "response status must be 2xx, 4xx or 5xx")
				}
				status, body = code, envelope["body"]
				if raw := envelope["headers"]; len(raw) > 0 && string(raw) != "null" {
					if err := json.Unmarshal(raw, &headers); err != nil || len(headers) > channelAppExternalMaxHeaders {
						return channelapp.NewError(channelapp.CodeAppError, "response headers must be a small string map")
					}
				}
			}
		}
	}
	channelAppExternalHeaders(c)
	for name, value := range headers {
		lower := strings.ToLower(strings.TrimSpace(name))
		if !channelAppExternalHeaderName.MatchString(lower) || len(value) > 256 || strings.ContainsAny(value, "\r\n\x00") {
			return channelapp.NewError(channelapp.CodeAppError, "response header %q is not allowed", name)
		}
		if lower != "cache-control" {
			c.Set(lower, value)
		}
	}
	c.Status(status)
	if status == fiber.StatusNoContent || len(body) == 0 || string(body) == "null" && status != fiber.StatusOK {
		return nil
	}
	var text string
	if len(body) > 0 && body[0] == '"' && json.Unmarshal(body, &text) == nil {
		c.Set(fiber.HeaderContentType, fiber.MIMETextPlainCharsetUTF8)
		return c.SendString(text)
	}
	c.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSONCharsetUTF8)
	return c.Send(body)
}

// External WebSocket frames are small JSON envelopes:
//
//	client: {"type":"auth","token"} (browser first frame), {"type":"message","data":"..."}, {"type":"ping"}
//	server: {"type":"ready","connectionId","instanceId","channelId"}, {"type":"message","data":"..."},
//	        {"type":"error","code","message"}, {"type":"pong"}
type channelAppExternalFrame struct {
	Type  string `json:"type"`
	Token string `json:"token,omitempty"`
	Data  string `json:"data"`
}

type channelAppExternalSocket struct {
	conn     *WsSyncConn
	mu       sync.Mutex
	detached bool
}

func (s *channelAppExternalSocket) Send(data string) error {
	return s.conn.EnqueueJSON(map[string]any{"type": "message", "data": data})
}

func (s *channelAppExternalSocket) Close(code int, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.detached {
		return
	}
	if s.conn.Conn != nil {
		_ = s.conn.Conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, reason), time.Now().Add(time.Second))
	}
	_ = s.conn.Close()
}

// channelAppExternalUpgradeState travels from the handshake to the socket
// goroutine through Fiber locals.
type channelAppExternalUpgradeState struct {
	request service.ChannelAppExternalRequest
	path    string
}

const channelAppExternalLocal = "channelAppExternal"

var channelAppExternalSocketHandler = websocket.New(func(raw *websocket.Conn) {
	state, _ := raw.Locals(channelAppExternalLocal).(*channelAppExternalUpgradeState)
	conn := newWsSyncConn(raw, channelAppExternalSocketQueue)
	socket := &channelAppExternalSocket{conn: conn}
	defer func() {
		socket.mu.Lock()
		defer socket.mu.Unlock()
		socket.detached = true
		_ = conn.CloseAndWait()
	}()
	if state == nil {
		return
	}
	raw.SetReadLimit(int64(service.ChannelAppExternalMaxBytes + 4096))
	var access *service.ChannelAppExternalAccess
	if state.request.Token != "" {
		opened, err := service.OpenChannelAppExternal(state.request)
		if err != nil {
			channelAppExternalReject(socket, err)
			return
		}
		access = opened
	} else {
		if channelAppExternalPendingSockets.Add(1) > channelAppExternalMaxPending {
			channelAppExternalPendingSockets.Add(-1)
			socket.Close(service.ChannelAppExternalCloseChanged, channelapp.CodeRuntimeBusy)
			return
		}
		access = channelAppExternalFirstFrame(raw, socket, state.request)
		channelAppExternalPendingSockets.Add(-1)
		if access == nil {
			return
		}
	}
	channelAppExternalServe(raw, conn, socket, access, state.path)
})

func channelAppExternalUpgrade(c *fiber.Ctx) error {
	started := time.Now()
	worldAppID, instanceID := strings.TrimSpace(c.Params("worldAppId")), strings.TrimSpace(c.Params("instanceId"))
	path, ok := channelAppExternalRoute(c)
	if !ok {
		return channelAppExternalFail(c, channelapp.NewError(channelapp.CodeNotFound, "unknown external route"), worldAppID, instanceID, started)
	}
	state := &channelAppExternalUpgradeState{path: strings.Clone(path), request: service.ChannelAppExternalRequest{
		WorldAppID: strings.Clone(worldAppID), InstanceID: strings.Clone(instanceID), ChannelID: strings.Clone(c.Query("channel_id")), Capability: channelapp.TargetExternalWS,
	}}
	// Server-side clients authenticate during the handshake: a present but
	// wrong header fails with 401 before the upgrade, and the socket
	// goroutine authenticates again so no access outlives a failed upgrade.
	// Browsers authenticate with their first frame.
	if token, present := channelAppExternalBearer(c.Get(fiber.HeaderAuthorization)); present {
		state.request.Token = strings.Clone(token)
		access, err := service.OpenChannelAppExternal(state.request)
		if err != nil {
			return channelAppExternalFail(c, err, worldAppID, instanceID, started)
		}
		access.Release()
	} else if channelAppExternalPendingSockets.Load() >= channelAppExternalMaxPending {
		return channelAppExternalFail(c, channelapp.NewError(channelapp.CodeRuntimeBusy, "too many unauthenticated connections"), worldAppID, instanceID, started)
	}
	c.Locals(channelAppExternalLocal, state)
	return channelAppExternalSocketHandler(c)
}

func channelAppExternalSendError(conn *WsSyncConn, err error) {
	failure := channelAppExternalPublicError(err)
	_ = conn.EnqueueJSON(map[string]any{"type": "error", "code": failure.Code, "message": failure.Message})
}

// channelAppExternalFirstFrame waits for {"type":"auth"} before anything
// about the world app or instance is resolved.
func channelAppExternalFirstFrame(raw *websocket.Conn, socket *channelAppExternalSocket, request service.ChannelAppExternalRequest) *service.ChannelAppExternalAccess {
	raw.SetReadLimit(1024)
	_ = raw.SetReadDeadline(time.Now().Add(channelAppExternalAuthTimeout))
	kind, message, err := raw.ReadMessage()
	if err != nil {
		socket.Close(service.ChannelAppExternalCloseRevoked, "authentication timeout")
		return nil
	}
	var frame channelAppExternalFrame
	if kind != websocket.TextMessage || json.Unmarshal(message, &frame) != nil || frame.Type != "auth" || strings.TrimSpace(frame.Token) == "" {
		socket.Close(service.ChannelAppExternalCloseRevoked, "authentication required")
		return nil
	}
	request.Token = frame.Token
	access, err := service.OpenChannelAppExternal(request)
	if err != nil {
		channelAppExternalReject(socket, err)
		return nil
	}
	_ = raw.SetReadDeadline(time.Time{})
	raw.SetReadLimit(int64(service.ChannelAppExternalMaxBytes + 4096))
	return access
}

func channelAppExternalReject(socket *channelAppExternalSocket, err error) {
	code := service.ChannelAppExternalCloseChanged
	if errors.Is(err, service.ErrChannelAppExternalUnauthorized) {
		code = service.ChannelAppExternalCloseRevoked
	}
	channelAppExternalCloseWithError(socket, err, code)
}

// channelAppExternalCloseWithError writes the final error frame directly,
// so it is not lost behind the close, then closes the socket.
func channelAppExternalCloseWithError(socket *channelAppExternalSocket, err error, code int) {
	failure := channelAppExternalPublicError(err)
	_ = socket.conn.WriteJSONWithTimeout(map[string]any{"type": "error", "code": failure.Code, "message": failure.Message}, time.Second)
	socket.Close(code, failure.Code)
}

// channelAppExternalServe runs one authenticated socket. Frames are handled
// in order; the access ends when the client leaves or the server revokes it.
func channelAppExternalServe(raw *websocket.Conn, conn *WsSyncConn, socket *channelAppExternalSocket, access *service.ChannelAppExternalAccess, path string) {
	closeCode, closeReason := websocket.CloseNormalClosure, ""
	defer func() { access.Close(closeCode, closeReason) }()
	connectionID, err := access.AttachSocket(path, socket)
	if err != nil {
		channelAppExternalCloseWithError(socket, err, service.ChannelAppExternalCloseChanged)
		access.Release()
		return
	}
	ready := map[string]any{"type": "ready", "connectionId": connectionID, "instanceId": access.InstanceID(), "channelId": nil}
	if channelID := access.ChannelID(); channelID != "" {
		ready["channelId"] = channelID
	}
	_ = conn.EnqueueJSON(ready)
	if err := access.Open(context.Background()); err != nil {
		channelAppExternalCloseWithError(socket, err, service.ChannelAppExternalCloseChanged)
		return
	}
	var controlWindow time.Time
	var controls int
	for {
		kind, message, err := raw.ReadMessage()
		if err != nil {
			var closeErr *fastws.CloseError
			if errors.As(err, &closeErr) {
				closeCode, closeReason = closeErr.Code, closeErr.Text
			} else {
				closeCode = websocket.CloseAbnormalClosure
			}
			return
		}
		var frame channelAppExternalFrame
		valid := kind == websocket.TextMessage && json.Unmarshal(message, &frame) == nil
		if !valid || frame.Type != "message" || len(frame.Data) > service.ChannelAppExternalMaxBytes {
			if time.Since(controlWindow) >= time.Second {
				controlWindow, controls = time.Now(), 0
			}
			controls++
			if controls > channelAppExternalSocketQueue {
				socket.Close(websocket.ClosePolicyViolation, channelapp.CodeRateLimited)
				return
			}
		}
		if !valid {
			channelAppExternalSendError(conn, channelapp.NewError(channelapp.CodeInvalidParams, "frames must be JSON text"))
			continue
		}
		switch frame.Type {
		case "ping":
			_ = conn.EnqueueJSON(map[string]any{"type": "pong"})
		case "message":
			if _, err := access.Message(context.Background(), frame.Data); err != nil {
				failure := channelAppExternalPublicError(err)
				if failure.Code == channelapp.CodeRateLimited {
					channelAppExternalCloseWithError(socket, failure, websocket.ClosePolicyViolation)
					return
				}
				if failure.Code == channelapp.CodeContextChanged || failure.Code == channelapp.CodeSessionExpired {
					code := service.ChannelAppExternalCloseChanged
					if revoked := access.Err(); revoked != nil && revoked.Code == channelapp.CodeSessionExpired {
						code = service.ChannelAppExternalCloseRevoked
					}
					channelAppExternalCloseWithError(socket, failure, code)
					return
				}
				channelAppExternalSendError(conn, failure)
			}
		default:
			channelAppExternalSendError(conn, channelapp.NewError(channelapp.CodeInvalidParams, "unknown frame type"))
		}
	}
}
