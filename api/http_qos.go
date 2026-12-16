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

// Reserve small chunks on a shared timeline. An idle link can burst for 20 ms.
type bytePacer struct {
	mu   sync.Mutex
	next time.Time
}

func (p *bytePacer) wait(n int, bytesPerSec float64) {
	p.mu.Lock()
	now := time.Now()
	if floor := now.Add(-20 * time.Millisecond); p.next.Before(floor) {
		p.next = floor
	}
	p.next = p.next.Add(time.Duration(float64(n) * float64(time.Second) / bytesPerSec))
	until := p.next
	p.mu.Unlock()
	time.Sleep(time.Until(until))
}

type httpQoS struct {
	root          string
	cfg           atomic.Pointer[utils.QoSConfig]
	total, assets bytePacer
	mu            sync.Mutex
	active        [3]int
	waiting       [3][]*httpLease
	users         map[string]int
}

func newHTTPQoS(root string, cfg utils.QoSConfig) *httpQoS {
	q := &httpQoS{root: strings.ToLower(strings.TrimSuffix(normalizeWebRoot(root), "/")), users: make(map[string]int)}
	q.configure(cfg)
	return q
}

func (q *httpQoS) configure(cfg utils.QoSConfig) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.cfg.Store(&cfg)
	for class := range q.waiting {
		q.dispatch(trafficClass(class))
	}
}

type httpLease struct {
	q     *httpQoS
	class trafficClass
	user  string
	conn  *qosConn
	ready chan struct{}
}

func (q *httpQoS) limit(class trafficClass) int {
	cfg := q.cfg.Load()
	return [3]int{cfg.APIConcurrency, cfg.FrameworkConcurrency, cfg.AssetConcurrency}[class]
}

func (q *httpQoS) admit(l *httpLease) bool {
	cfg := q.cfg.Load()
	if cfg.Enabled && (q.active[l.class] >= q.limit(l.class) || l.user != "" && q.users[l.user] >= cfg.AssetConcurrencyPerUser) {
		return false
	}
	q.active[l.class]++
	if l.user != "" {
		q.users[l.user]++
	}
	return true
}

// Admit in arrival order, skipping clients already at their own cap.
func (q *httpQoS) dispatch(class trafficClass) {
	for i := 0; i < len(q.waiting[class]); {
		l := q.waiting[class][i]
		if !q.admit(l) {
			i++
			continue
		}
		q.waiting[class] = slices.Delete(q.waiting[class], i, i+1)
		close(l.ready)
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
		cfg := l.q.cfg.Load()
		if !cfg.Enabled {
			n, err := c.Conn.Write(b)
			return written + n, err
		}
		rate := float64(cfg.BandwidthMbps) * 125000
		n := min(len(b), 16*1024, max(512, int(rate/100)))
		if l.class == asset {
			l.q.assets.wait(n, rate*cfg.AssetRatio)
		}
		l.q.total.wait(n, rate*cfg.HTTPRatio)
		n, err := c.Conn.Write(b[:n])
		written += n
		if err != nil {
			return written, err
		}
		b = b[n:]
	}
	return written, nil
}
