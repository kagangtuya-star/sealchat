package api

import (
	"crypto/tls"
	"net"
	"path"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gofiber/fiber/v2"

	"sealchat/utils"
)

type trafficClass int

const (
	ordinary trafficClass = iota
	framework
	asset
)

func classifyHTTP(p string) trafficClass {
	switch {
	case p == "/", p == "/index.html", p == "/api/v1/config", p == "/api/v1/user-signin",
		p == "/ws/seal", p == "/api/v1/ui-customizations/runtime":
		return framework
	case strings.HasPrefix(p, "/api/"):
		if strings.HasPrefix(p, "/api/v1/attachment/") && !strings.HasSuffix(p, "/meta") ||
			strings.HasPrefix(p, "/api/v1/attachments/") || strings.HasPrefix(p, "/api/v1/audio/stream/") ||
			strings.HasPrefix(p, "/api/v1/gallery/thumbs/") || strings.Contains(p, "/theater-appearance-assets/") ||
			strings.HasPrefix(p, "/api/v1/platform-fonts/") && (strings.HasSuffix(p, "/file") || strings.Contains(p, "/subset/")) ||
			strings.HasSuffix(p, "/download") {
			return asset
		}
	case strings.HasPrefix(p, "/assets/") && (strings.HasSuffix(p, ".js") || strings.HasSuffix(p, ".css")):
		return framework
	case path.Ext(p) != "":
		return asset
	}
	return ordinary
}

type httpQoS struct {
	root      string
	cfg       atomic.Pointer[utils.QoSConfig]
	flowMu    sync.Mutex
	flow      qosFlow
	bytes     atomic.Int64
	rate      atomic.Int64
	bulkUntil atomic.Int64
	chatting  atomic.Bool
	mu        sync.Mutex
	active    [3]int
	waiting   [3][]*httpLease
	users     map[string]int
}

func newHTTPQoS(root string, cfg utils.QoSConfig) *httpQoS {
	q := &httpQoS{root: strings.ToLower(strings.TrimSuffix(normalizeWebRoot(root), "/")), users: make(map[string]int)}
	q.configure(cfg)
	return q
}

func (q *httpQoS) configure(cfg utils.QoSConfig) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.flowMu.Lock()
	if old := q.cfg.Load(); old == nil || *old != cfg {
		q.setRate(0)
		q.chatting.Store(false)
		q.bulkUntil.Store(0)
		q.bytes.Store(0)
		q.flow = qosFlow{}
		q.cfg.Store(&cfg)
	}
	q.flowMu.Unlock()
	for class := range q.waiting {
		q.dispatch(trafficClass(class))
	}
}

type httpLease struct {
	q           *httpQoS
	class       trafficClass
	user        string
	conn        *qosConn
	ready       chan struct{}
	sent        int64
	restore     func()
	window      time.Time
	windowBytes int
}

func (q *httpQoS) limit(class trafficClass) int {
	cfg := q.cfg.Load()
	return [3]int{cfg.APIConcurrency, cfg.FrameworkConcurrency, cfg.AssetConcurrency}[class]
}

func (q *httpQoS) admit(l *httpLease) bool {
	cfg := q.cfg.Load()
	if cfg.Enabled && q.active[l.class] >= q.limit(l.class) {
		return false
	}
	q.active[l.class]++
	if l.user != "" {
		q.users[l.user]++
	}
	return true
}

// Prefer users below their share, then lend unused slots in arrival order.
func (q *httpQoS) dispatch(class trafficClass) {
	cfg := q.cfg.Load()
	for pass := 0; pass < 2; pass++ {
		for i := 0; i < len(q.waiting[class]); {
			l := q.waiting[class][i]
			if cfg.Enabled && q.active[class] >= q.limit(class) {
				return
			}
			if pass == 0 && l.user != "" && q.users[l.user] >= cfg.AssetConcurrencyPerUser {
				i++
				continue
			}
			q.admit(l)
			q.waiting[class] = slices.Delete(q.waiting[class], i, i+1)
			close(l.ready)
		}
	}
}

func (q *httpQoS) acquire(class trafficClass, user string) *httpLease {
	l := &httpLease{q: q, class: class, user: user}
	q.mu.Lock()
	if q.admit(l) {
		q.mu.Unlock()
		return l
	}
	if len(q.waiting[class]) >= 4*q.limit(class) {
		q.mu.Unlock()
		return nil
	}
	l.ready = make(chan struct{})
	q.waiting[class] = append(q.waiting[class], l)
	q.mu.Unlock()
	timeout := 2 * time.Second
	if class == asset {
		timeout = 6 * time.Second
	}
	select {
	case <-l.ready:
		return l
	case <-time.After(timeout):
		q.mu.Lock()
		defer q.mu.Unlock()
		if i := slices.Index(q.waiting[class], l); i >= 0 {
			q.waiting[class] = slices.Delete(q.waiting[class], i, i+1)
			return nil
		}
		return l // Already granted concurrently with timeout.
	}
}

// fasthttp closes request-local io.Closers after writing the response, including
// aborted streams. A handler defer would release a SendFile slot too early.
func (l *httpLease) Close() error {
	if l.restore != nil {
		l.restore()
	}
	if l.conn != nil {
		l.conn.lease.CompareAndSwap(l, nil)
	}
	q := l.q
	q.mu.Lock()
	q.active[l.class]--
	if l.user != "" {
		q.users[l.user]--
		if q.users[l.user] == 0 {
			delete(q.users, l.user)
		}
	}
	q.dispatch(l.class)
	q.mu.Unlock()
	return nil
}

type qosKey struct{}

func (q *httpQoS) middleware(c *fiber.Ctx) error {
	if !q.cfg.Load().Enabled {
		return c.Next()
	}
	p := strings.TrimPrefix(strings.ToLower(c.Path()), q.root)
	p = path.Clean("/" + p)
	if p == "/api/app-notify/v1/stream" {
		return c.Next()
	}
	class := classifyHTTP(p)
	if class == asset && (c.Method() == fiber.MethodGet || c.Method() == fiber.MethodHead) {
		if strings.HasPrefix(p, "/api/v1/audio/stream/") || strings.HasPrefix(p, "/api/v1/attachments/") ||
			strings.HasPrefix(p, "/api/v1/gallery/thumbs/") || strings.Contains(p, "/theater-appearance-assets/") {
			// These routes acquire their slot after existing authentication.
			return c.Next()
		}
		return q.assetMiddleware(c)
	}
	if class == asset {
		class = ordinary
	}
	return q.serve(c, class, "")
}

func (q *httpQoS) assetMiddleware(c *fiber.Ctx) error {
	if !q.cfg.Load().Enabled || c.Locals(qosKey{}) != nil {
		return c.Next()
	}
	key := "ip:" + getClientIP(c)
	if u := getCurUser(c); u != nil {
		key = "user:" + u.ID
	}
	return q.serve(c, asset, key)
}

func (q *httpQoS) serve(c *fiber.Ctx, class trafficClass, user string) error {
	l := q.acquire(class, user)
	if l == nil {
		c.Set("Retry-After", "2")
		c.Set("Cache-Control", "no-store")
		return c.Status(429).JSON(fiber.Map{"message": "服务器繁忙，请稍后重试"})
	}
	c.Locals(qosKey{}, l)
	err := c.Next()
	if c.Context().Hijacked() {
		c.Context().RemoveUserValue(qosKey{})
		_ = l.Close()
		return err
	}
	conn := c.Context().Conn()
	if tc, ok := conn.(*tls.Conn); ok {
		conn = tc.NetConn()
	}
	if qc, ok := conn.(*qosConn); ok {
		l.conn = qc
		qc.lease.Store(l)
	}
	return err
}

// Wrap below TLS so Fiber still sees a *tls.Conn and byte counts include
// compression, TLS records, file sends and chunked audio.
type qosListener struct{ net.Listener }

func (ln qosListener) Accept() (net.Conn, error) {
	c, err := ln.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &qosConn{Conn: c}, nil
}

type qosConn struct {
	net.Conn
	lease atomic.Pointer[httpLease]
}

func (c *qosConn) Write(b []byte) (int, error) {
	l := c.lease.Load()
	if l == nil {
		return c.Conn.Write(b)
	}
	written := 0
	for len(b) > 0 {
		if !l.q.cfg.Load().Enabled {
			n, err := c.Conn.Write(b)
			return written + n, err
		}
		n := l.q.nextChunk(l, len(b))
		if l.sent < qosSmallReply && l.sent+int64(n) >= qosSmallReply {
			l.restore = limitWriteAhead(c.Conn, l.q.cfg.Load().BandwidthMbps)
		}
		n, err := c.Conn.Write(b[:n])
		l.sent += int64(n)
		if l.class == asset || l.sent > qosSmallReply {
			l.q.bytes.Add(int64(n))
			l.recordBulk(n)
		}
		written += n
		if err != nil {
			return written, err
		}
		b = b[n:]
	}
	return written, nil
}
