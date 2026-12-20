package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/fasthttp/websocket"

	"sealchat/pkg/channelapp"
)

// Channel app egress: only origins declared in the manifest, with net.fetch
// or net.websocket approved, and only to public addresses unless the
// deployment lists an exact private exception. The check runs on the
// resolved address at dial time (and again on the connected socket), so DNS
// rebinding and redirects cannot reach other targets. Proxy environment
// variables are never used.
const (
	channelAppFetchBodyMax     = 1024 << 10
	channelAppFetchRedirectMax = 5
	channelAppDialTimeout      = 20 * time.Second
)

// channelAppEgressException is one deployment-approved private target:
// "host:port" (exact host name or IP) or "cidr:port".
type channelAppEgressException struct {
	host   string
	prefix netip.Prefix
	port   string
}

var channelAppEgressState = struct {
	sync.RWMutex
	exceptions []channelAppEgressException
	resolver   *net.Resolver
}{resolver: net.DefaultResolver}

// ParseChannelAppEgressExceptions validates the deployment allowlist.
func ParseChannelAppEgressExceptions(entries []string) ([]channelAppEgressException, error) {
	result := []channelAppEgressException{}
	for _, raw := range entries {
		entry := strings.TrimSpace(raw)
		if entry == "" {
			continue
		}
		host, port, err := net.SplitHostPort(entry)
		if err != nil {
			// CIDR with port: 10.0.0.0/8:8080
			index := strings.LastIndex(entry, ":")
			if index <= 0 {
				return nil, fmt.Errorf("channelApp.networkAllow 条目必须带端口：%s", entry)
			}
			host, port = entry[:index], entry[index+1:]
		}
		if number, err := strconv.Atoi(port); err != nil || number <= 0 || number > 65535 {
			return nil, fmt.Errorf("channelApp.networkAllow 端口无效：%s", entry)
		}
		exception := channelAppEgressException{port: port}
		if strings.Contains(host, "/") {
			prefix, err := netip.ParsePrefix(host)
			if err != nil {
				return nil, fmt.Errorf("channelApp.networkAllow 网段无效：%s", entry)
			}
			exception.prefix = prefix.Masked()
		} else {
			if host == "" {
				return nil, fmt.Errorf("channelApp.networkAllow 主机为空：%s", entry)
			}
			exception.host = strings.ToLower(strings.TrimSuffix(host, "."))
		}
		result = append(result, exception)
	}
	return result, nil
}

// SetChannelAppEgressExceptions installs the deployment allowlist.
func SetChannelAppEgressExceptions(entries []string) error {
	parsed, err := ParseChannelAppEgressExceptions(entries)
	if err != nil {
		return err
	}
	channelAppEgressState.Lock()
	channelAppEgressState.exceptions = parsed
	channelAppEgressState.Unlock()
	return nil
}

func channelAppPublicAddress(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsValid() || addr.IsUnspecified() || addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() || addr.IsInterfaceLocalMulticast() || addr.IsMulticast() {
		return false
	}
	for _, blocked := range channelAppBlockedPrefixes {
		if blocked.Contains(addr) {
			return false
		}
	}
	return true
}

var channelAppBlockedPrefixes = func() []netip.Prefix {
	result := []netip.Prefix{}
	for _, value := range []string{
		"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24",
		"203.0.113.0/24", "240.0.0.0/4", "255.255.255.255/32", "64:ff9b::/96", "64:ff9b:1::/48", "100::/64",
		"2001::/23", "2001:db8::/32", "2002::/16", "fc00::/7", "fec0::/10",
	} {
		result = append(result, netip.MustParsePrefix(value))
	}
	return result
}()

// channelAppAddressAllowed decides one resolved address of host:port.
func channelAppAddressAllowed(host string, addr netip.Addr, port string) bool {
	addr = addr.Unmap()
	if channelAppPublicAddress(addr) {
		return true
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	channelAppEgressState.RLock()
	defer channelAppEgressState.RUnlock()
	for _, exception := range channelAppEgressState.exceptions {
		if exception.port != port {
			continue
		}
		if exception.host != "" && exception.host == host {
			return true
		}
		if exception.host != "" {
			if literal, err := netip.ParseAddr(exception.host); err == nil && literal.Unmap() == addr {
				return true
			}
		}
		if exception.prefix.IsValid() && exception.prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// channelAppDialContext resolves, checks every candidate, dials by IP and
// rechecks the connected address in Control.
func channelAppDialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	channelAppEgressState.RLock()
	resolver := channelAppEgressState.resolver
	channelAppEgressState.RUnlock()
	var candidates []netip.Addr
	if literal, err := netip.ParseAddr(host); err == nil {
		candidates = []netip.Addr{literal}
	} else {
		resolved, err := resolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, channelapp.NewError(channelapp.CodePermissionDenied, "network target could not be resolved")
		}
		candidates = resolved
	}
	var lastErr error = channelapp.NewError(channelapp.CodePermissionDenied, "network target is not allowed")
	for _, candidate := range candidates {
		if !channelAppAddressAllowed(host, candidate, port) {
			continue
		}
		dialer := &net.Dialer{Timeout: channelAppDialTimeout, Control: func(_, connected string, _ syscall.RawConn) error {
			connectedHost, connectedPort, err := net.SplitHostPort(connected)
			if err != nil {
				return err
			}
			addr, err := netip.ParseAddr(connectedHost)
			if err != nil || connectedPort != port || !channelAppAddressAllowed(host, addr, port) {
				return errors.New("PERMISSION_DENIED: network target is not allowed")
			}
			return nil
		}}
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(candidate.Unmap().String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

var channelAppHTTPTransport = &http.Transport{
	Proxy:                  nil,
	DialContext:            channelAppDialContext,
	ForceAttemptHTTP2:      true,
	TLSHandshakeTimeout:    channelAppDialTimeout,
	MaxResponseHeaderBytes: 64 << 10,
	MaxIdleConns:           32,
	IdleConnTimeout:        60 * time.Second,
}

// channelAppOrigin canonicalizes scheme://host[:port] for comparison with
// manifest network.origins; ws/wss map onto http/https.
func channelAppOrigin(target *url.URL) string {
	scheme := strings.ToLower(target.Scheme)
	switch scheme {
	case "ws":
		scheme = "http"
	case "wss":
		scheme = "https"
	}
	host := strings.ToLower(target.Hostname())
	port := target.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		return scheme + "://" + host + ":" + port
	}
	return scheme + "://" + host
}

func channelAppOriginAllowed(origins []string, target *url.URL) bool {
	if target == nil || target.User != nil || target.Hostname() == "" {
		return false
	}
	origin := channelAppOrigin(target)
	for _, allowed := range origins {
		parsed, err := url.Parse(strings.TrimSpace(allowed))
		if err == nil && channelAppOrigin(parsed) == origin {
			return true
		}
	}
	return false
}

var channelAppForbiddenHeaders = map[string]bool{
	"host": true, "connection": true, "content-length": true, "transfer-encoding": true, "upgrade": true,
	"proxy-authorization": true, "proxy-connection": true, "te": true, "trailer": true, "keep-alive": true,
	"cookie": true, "expect": true,
}

var channelAppResponseHeaders = []string{"Content-Type", "Content-Length", "ETag", "Last-Modified", "Cache-Control", "Date", "Retry-After", "Location"}

type channelAppFetchArgs struct {
	URL       string            `json:"url"`
	Method    string            `json:"method"`
	Headers   map[string]string `json:"headers"`
	Body      *string           `json:"body"`
	JSON      json.RawMessage   `json:"json"`
	TimeoutMs int               `json:"timeoutMs"`
}

func channelAppFetch(ctx context.Context, origins []string, raw json.RawMessage) (json.RawMessage, error) {
	var args channelAppFetchArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, channelapp.NewError(channelapp.CodeInvalidParams, "invalid fetch arguments")
	}
	return channelAppFetchRequest(ctx, origins, args, true)
}

func channelAppFetchRequest(ctx context.Context, origins []string, args channelAppFetchArgs, followRedirects bool) (json.RawMessage, error) {
	limits := ChannelAppRuntimeLimits()
	target, err := url.Parse(strings.TrimSpace(args.URL))
	if err != nil || (target.Scheme != "http" && target.Scheme != "https") {
		return nil, channelapp.NewError(channelapp.CodeInvalidParams, "url must be http(s)")
	}
	if !channelAppOriginAllowed(origins, target) {
		return nil, channelapp.NewError(channelapp.CodePermissionDenied, "origin is not declared in network.origins")
	}
	method := strings.ToUpper(strings.TrimSpace(args.Method))
	if method == "" {
		method = http.MethodGet
	}
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
	default:
		return nil, channelapp.NewError(channelapp.CodeInvalidParams, "unsupported method")
	}
	var body io.Reader
	contentType := ""
	switch {
	case len(args.JSON) > 0 && string(args.JSON) != "null":
		body, contentType = bytes.NewReader(args.JSON), "application/json"
		if len(args.JSON) > limits.MaxPayloadBytes {
			return nil, channelapp.NewError(channelapp.CodePayloadTooLarge, "request body is too large")
		}
	case args.Body != nil:
		if len(*args.Body) > limits.MaxPayloadBytes {
			return nil, channelapp.NewError(channelapp.CodePayloadTooLarge, "request body is too large")
		}
		body, contentType = strings.NewReader(*args.Body), "text/plain; charset=utf-8"
	}
	timeout := limits.CallTimeout
	if args.TimeoutMs > 0 && int64(args.TimeoutMs) < timeout.Milliseconds() {
		timeout = time.Duration(args.TimeoutMs) * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return nil, channelapp.NewError(channelapp.CodeInvalidParams, "invalid request")
	}
	if len(args.Headers) > 32 {
		return nil, channelapp.NewError(channelapp.CodeInvalidParams, "too many headers")
	}
	for name, value := range args.Headers {
		lower := strings.ToLower(strings.TrimSpace(name))
		if lower == "" || channelAppForbiddenHeaders[lower] || strings.HasPrefix(lower, "sec-") || strings.HasPrefix(lower, "proxy-") ||
			len(name) > 128 || len(value) > 4096 || strings.ContainsAny(value, "\r\n") {
			return nil, channelapp.NewError(channelapp.CodeInvalidParams, "header %q is not allowed", name)
		}
		request.Header.Set(name, value)
	}
	if contentType != "" && request.Header.Get("Content-Type") == "" {
		request.Header.Set("Content-Type", contentType)
	}
	request.Header.Set("User-Agent", "SealChat-ChannelApp/1")
	redirects := 0
	client := &http.Client{Transport: channelAppHTTPTransport, CheckRedirect: func(next *http.Request, _ []*http.Request) error {
		if !followRedirects {
			return http.ErrUseLastResponse
		}
		redirects++
		if redirects > channelAppFetchRedirectMax {
			return channelapp.NewError(channelapp.CodePermissionDenied, "too many redirects")
		}
		if !channelAppOriginAllowed(origins, next.URL) {
			return channelapp.NewError(channelapp.CodePermissionDenied, "redirect target is not declared in network.origins")
		}
		return nil
	}}
	response, err := client.Do(request)
	if err != nil {
		var typed *channelapp.Error
		if errors.As(err, &typed) {
			return nil, typed
		}
		if errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
			return nil, channelapp.NewError(channelapp.CodeTimeout, "network request timed out")
		}
		if strings.Contains(err.Error(), "PERMISSION_DENIED") {
			return nil, channelapp.NewError(channelapp.CodePermissionDenied, "network target is not allowed")
		}
		return nil, channelapp.NewError(channelapp.CodeAppError, "network request failed")
	}
	defer response.Body.Close()
	responseMax := max(channelAppFetchBodyMax, limits.MaxPayloadBytes)
	data, err := io.ReadAll(io.LimitReader(response.Body, int64(responseMax)+1))
	if err != nil {
		return nil, channelapp.NewError(channelapp.CodeAppError, "network response failed")
	}
	if len(data) > responseMax {
		return nil, channelapp.NewError(channelapp.CodePayloadTooLarge, "network response is too large")
	}
	headers := map[string]string{}
	for _, name := range channelAppResponseHeaders {
		if value := response.Header.Get(name); value != "" {
			headers[strings.ToLower(name)] = value
		}
	}
	result := map[string]any{"status": response.StatusCode, "ok": response.StatusCode >= 200 && response.StatusCode < 300, "headers": headers, "text": string(data)}
	if strings.Contains(strings.ToLower(response.Header.Get("Content-Type")), "json") && json.Valid(data) {
		result["json"] = json.RawMessage(data)
	}
	return json.Marshal(result)
}

type channelAppSocketArgs struct {
	URL       string            `json:"url"`
	Protocols []string          `json:"protocols"`
	Headers   map[string]string `json:"headers"`
}

// channelAppSocket owns one outbound WebSocket; frames are delivered to the
// runtime via deliver, which never blocks (the runtime bounds its queue).
type channelAppSocket struct {
	conn            *websocket.Conn
	writeMu         sync.Mutex
	closeOnce       sync.Once
	done            chan struct{}
	maxPayloadBytes int
}

func channelAppConnect(ctx context.Context, origins []string, raw json.RawMessage, deliver func(channelapp.SocketEvent)) (*channelAppSocket, error) {
	var args channelAppSocketArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, channelapp.NewError(channelapp.CodeInvalidParams, "invalid websocket arguments")
	}
	target, err := url.Parse(strings.TrimSpace(args.URL))
	if err != nil || (target.Scheme != "ws" && target.Scheme != "wss") {
		return nil, channelapp.NewError(channelapp.CodeInvalidParams, "url must be ws(s)")
	}
	if !channelAppOriginAllowed(origins, target) {
		return nil, channelapp.NewError(channelapp.CodePermissionDenied, "origin is not declared in network.origins")
	}
	header := http.Header{}
	if len(args.Headers) > 32 || len(args.Protocols) > 8 {
		return nil, channelapp.NewError(channelapp.CodeInvalidParams, "too many headers or protocols")
	}
	for name, value := range args.Headers {
		lower := strings.ToLower(strings.TrimSpace(name))
		if lower == "" || channelAppForbiddenHeaders[lower] || strings.HasPrefix(lower, "sec-") || strings.HasPrefix(lower, "proxy-") ||
			lower == "origin" || len(name) > 128 || len(value) > 4096 || strings.ContainsAny(value, "\r\n") {
			return nil, channelapp.NewError(channelapp.CodeInvalidParams, "header %q is not allowed", name)
		}
		header.Set(name, value)
	}
	dialer := websocket.Dialer{
		NetDialContext:   channelAppDialContext,
		Proxy:            nil,
		HandshakeTimeout: channelAppDialTimeout,
		Subprotocols:     args.Protocols,
		ReadBufferSize:   4096,
		WriteBufferSize:  4096,
	}
	conn, response, err := dialer.DialContext(ctx, target.String(), header)
	if response != nil && response.Body != nil {
		_ = response.Body.Close()
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, channelapp.NewError(channelapp.CodeTimeout, "websocket connect timed out")
		}
		if strings.Contains(err.Error(), "PERMISSION_DENIED") {
			return nil, channelapp.NewError(channelapp.CodePermissionDenied, "network target is not allowed")
		}
		return nil, channelapp.NewError(channelapp.CodeAppError, "websocket connect failed")
	}
	limit := ChannelAppRuntimeLimits().MaxPayloadBytes
	conn.SetReadLimit(int64(limit))
	socket := &channelAppSocket{conn: conn, done: make(chan struct{}), maxPayloadBytes: limit}
	go socket.readLoop(deliver)
	return socket, nil
}

func (s *channelAppSocket) readLoop(deliver func(channelapp.SocketEvent)) {
	defer close(s.done)
	for {
		kind, data, err := s.conn.ReadMessage()
		if err != nil {
			event := channelapp.SocketEvent{Type: channelapp.SocketEventClose, Code: websocket.CloseAbnormalClosure}
			var closeErr *websocket.CloseError
			if errors.As(err, &closeErr) {
				event.Code, event.Reason = closeErr.Code, closeErr.Text
			}
			_ = s.conn.Close()
			deliver(event)
			return
		}
		if kind == websocket.TextMessage || kind == websocket.BinaryMessage {
			deliver(channelapp.SocketEvent{Type: channelapp.SocketEventMessage, Data: string(data)})
		}
	}
}

func (s *channelAppSocket) Send(ctx context.Context, data string) error {
	if len(data) > s.maxPayloadBytes {
		return channelapp.NewError(channelapp.CodePayloadTooLarge, "frame is too large")
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	deadline := time.Now().Add(channelAppDialTimeout)
	if value, ok := ctx.Deadline(); ok && value.Before(deadline) {
		deadline = value
	}
	_ = s.conn.SetWriteDeadline(deadline)
	if err := s.conn.WriteMessage(websocket.TextMessage, []byte(data)); err != nil {
		return channelapp.NewError(channelapp.CodeAppError, "websocket send failed")
	}
	return nil
}

func (s *channelAppSocket) Close(code int, reason string) error {
	s.closeOnce.Do(func() {
		if code < 1000 || code > 4999 {
			code = websocket.CloseNormalClosure
		}
		if len(reason) > 120 {
			reason = reason[:120]
		}
		s.writeMu.Lock()
		_ = s.conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, reason), time.Now().Add(time.Second))
		s.writeMu.Unlock()
		_ = s.conn.Close()
	})
	return nil
}
