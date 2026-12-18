package api

import (
	"bytes"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"

	"sealchat/utils"
)

func TestQoSPatch(t *testing.T) {
	cfg := &utils.AppConfig{QoS: utils.DefaultQoSConfig()}
	cfg.QoS.AssetConcurrency = 9
	got, err := mergeConfigPatchForWrite(cfg, []byte(`{"qos":{"enabled":true,"bandwidthMbps":4,"assetConcurrency":99}}`))
	if err != nil {
		t.Fatal(err)
	}
	if !got.QoS.Enabled || got.QoS.BandwidthMbps != 4 || got.QoS.AssetConcurrency != 9 {
		t.Fatal(got.QoS)
	}
	if cfg.QoS.Enabled {
		t.Fatal("live config mutated")
	}
	got.QoS.BandwidthMbps = 0
	if got.QoS.Validate() == nil {
		t.Fatal("accepted zero bandwidth")
	}
}

func TestQoSStreamLifecycle(t *testing.T) {
	t.Run("HTTP", func(t *testing.T) { testQoSStream(t, false) })
	t.Run("HTTPS", func(t *testing.T) { testQoSStream(t, true) })
}

func testQoSStream(t *testing.T, secure bool) {
	cfg := utils.DefaultQoSConfig()
	cfg.Enabled, cfg.BandwidthMbps, cfg.AssetConcurrency = true, 1, 1
	q := newHTTPQoS("/sub", cfg)
	app := fiber.New(fiber.Config{DisableStartupMessage: true})
	app.Use(q.middleware)
	body := bytes.Repeat([]byte("a"), 32000)
	app.Get("/sub/api/v1/attachment/:id", func(c *fiber.Ctx) error {
		c.Status(206).Set("Content-Range", "bytes 0-31999/50000")
		return c.SendStream(bytes.NewReader(body), len(body))
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var listener net.Listener = qosListener{ln}
	client := &http.Client{Timeout: 4 * time.Second}
	scheme := "http://"
	if secure {
		cert := httptest.NewTLSServer(http.NotFoundHandler())
		defer cert.Close()
		listener = tls.NewListener(listener, cert.TLS.Clone())
		client.Transport = cert.Client().Transport
		scheme = "https://"
	}
	go app.Listener(listener)
	defer app.Shutdown()
	defer client.CloseIdleConnections()
	url := scheme + ln.Addr().String() + "/sub/api/v1/attachment/a"
	start := time.Now()
	resp, err := client.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || !bytes.Equal(got, body) || resp.StatusCode != 206 || resp.Header.Get("Content-Range") == "" {
		t.Fatal("invalid partial response", err)
	}
	if time.Since(start) >= 350*time.Millisecond {
		t.Fatal("idle download was paced")
	}
	cfg.Enabled = false
	q.configure(cfg)
	resp, err = client.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	got, err = io.ReadAll(resp.Body)
	resp.Body.Close()
	q.flowMu.Lock()
	unchanged := q.bytes.Load() == 0 && q.flow.queue == nil
	q.flowMu.Unlock()
	if err != nil || !bytes.Equal(got, body) || !unchanged {
		t.Fatal("incorrect response after disabling QoS", err)
	}
	cfg.Enabled = true
	q.configure(cfg)
	driveCongestion(q, &cfg)
	start = time.Now()
	resp, err = client.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	got, err = io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || !bytes.Equal(got, body) || time.Since(start) < 350*time.Millisecond {
		t.Fatal("asset rate not enforced under chat contention", err)
	}
	resp, err = client.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	for deadline := time.Now().Add(time.Second); ; {
		q.mu.Lock()
		idle := q.active[asset] == 0 && len(q.users) == 0
		q.mu.Unlock()
		if idle {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("aborted stream leaked slot")
		}
		time.Sleep(time.Millisecond)
	}
}

func driveCongestion(q *httpQoS, cfg *utils.QoSConfig) {
	now := time.Now()
	p := &qosPeer{active: now}
	q.flow.peers[0] = p
	for range 2 {
		q.reportWrite(p, 120*time.Millisecond)
		q.adjust(now, 1250000, cfg)
		q.adjust(now.Add(qosTick), 1250000, cfg)
		now = now.Add(2 * qosTick)
	}
}

func TestQoSFeedback(t *testing.T) {
	cfg := utils.DefaultQoSConfig()
	cfg.Enabled, cfg.BandwidthMbps = true, 1
	q := newHTTPQoS("/", cfg)
	c := &WsSyncConn{qos: q, outbound: make(chan wsOutboundMessage, 2)}
	c.peer.Store(&qosPeer{user: "a"})
	if err := c.enqueueOutbound(wsOutboundMessage{reliableClass: wsReliableClassOther}); err != nil {
		t.Fatal(err)
	}
	if !q.flow.lastChat.IsZero() {
		t.Fatal("non-chat event triggered protection")
	}
	if err := c.enqueueOutbound(wsOutboundMessage{reliableClass: wsReliableClassMessageCreated}); err != nil {
		t.Fatal(err)
	}
	q.flowMu.Lock()
	registered := q.flow.peers[0] == c.peer.Load()
	q.flowMu.Unlock()
	if !registered {
		t.Fatal("new message did not register active user")
	}
	q.configure(utils.DefaultQoSConfig())
	q.configure(cfg)
	now := time.Now()
	a, b := &qosPeer{}, &qosPeer{}
	q.flow.peers[0], q.flow.peers[1] = a, b
	step := func(x, y time.Duration, want int64) {
		t.Helper()
		a.active, b.active = now, now
		if x >= 0 {
			q.reportWrite(a, x*time.Millisecond)
		}
		if y >= 0 {
			q.reportWrite(b, y*time.Millisecond)
		}
		q.adjust(now, 125000, &cfg)
		q.adjust(now.Add(qosTick), 125000, &cfg)
		now = now.Add(2 * qosTick)
		if got := q.rate.Load(); got != want {
			t.Fatalf("delays %d/%d: budget %d, want %d", x, y, got, want)
		}
	}
	step(0, 0, 0)
	step(150, 0, 0)
	step(150, 0, 0)
	step(60, 60, 0)
	step(0, 0, 0)
	step(60, 60, 0)
	step(60, 60, 100000)
	step(110, 110, 60000)
	step(-1, -1, 60000)
	step(5, 5, 66250)
	step(-1, -1, 66250)
	step(-1, -1, 66250)
	step(-1, -1, 0)
	for range 10 {
		a.active, b.active = now, now
		q.reportWrite(a, time.Second)
		q.reportWrite(b, time.Second)
		q.adjust(now, 125000, &cfg)
		q.adjust(now.Add(qosTick), 125000, &cfg)
		now = now.Add(2 * qosTick)
	}
	if q.rate.Load() != 12500 {
		t.Fatal("missing floor", q.rate.Load())
	}
}

func TestQoSPong(t *testing.T) {
	cfg := utils.DefaultQoSConfig()
	cfg.Enabled = true
	q := newHTTPQoS("/", cfg)
	p := &qosPeer{}
	token := string(q.ping(p))
	q.pong(p, "wrong", p.sent.Add(time.Millisecond))
	if p.fresh || token == "" {
		t.Fatal("unmatched pong accepted")
	}
	q.pong(p, token, p.sent.Add(200*time.Millisecond))
	if !p.fresh || p.delay != 0 {
		t.Fatal("base RTT treated as queueing")
	}
	token = string(q.ping(p))
	q.pong(p, token, p.sent.Add(260*time.Millisecond))
	if p.delay != 60*time.Millisecond {
		t.Fatal(p.delay)
	}
	q.pong(p, token, p.sent.Add(time.Second))
	if p.delay != 60*time.Millisecond {
		t.Fatal("replayed pong")
	}
}

func TestQoSStaggeredFeedback(t *testing.T) {
	cfg := utils.DefaultQoSConfig()
	cfg.Enabled = true
	q := newHTTPQoS("/", cfg)
	now := time.Now()
	for i := range 2 {
		p := &qosPeer{probe: make(chan struct{}, 1), active: now}
		q.flow.peers[i] = p
		token := string(q.ping(p))
		q.pong(p, token, p.sent.Add(150*time.Millisecond))
		p.fresh = false
	}
	for i := range 9 {
		p := q.flow.peers[(i+1)%2]
		if i > 0 {
			prev := q.flow.peers[i%2]
			select {
			case <-prev.probe:
			default:
				t.Fatal("missing staggered probe", i)
			}
			token := string(q.ping(prev))
			delay := 150 * time.Millisecond
			if prev == q.flow.peers[0] || i >= 5 {
				delay += 60 * time.Millisecond
			}
			q.pong(prev, token, prev.sent.Add(delay))
		}
		p.active = now
		q.adjust(now, 1250000, &cfg)
		if i < 7 && q.rate.Load() != 0 {
			t.Fatal("premature global reduction", i)
		}
		now = now.Add(qosTick)
	}
	if q.rate.Load() != 1000000 {
		t.Fatal("shared congestion not detected", q.rate.Load())
	}
	q.flow.lastChat = time.Now().Add(-qosActive)
	q.tick(q.cfg.Load())
	if q.rate.Load() != 0 || q.flow.queue != nil || !q.flow.lastTick.IsZero() {
		t.Fatal("chat expiry did not release the budget")
	}
}

func TestQoSWeightedQueue(t *testing.T) {
	var s qosQueue
	for i := range s.waiting {
		for range 100 {
			s.waiting[i] = append(s.waiting[i], qosGrant{size: 1000})
		}
	}
	for range 50 {
		s.take(1000)
	}
	if len(s.waiting[0]) != 60 || len(s.waiting[1]) != 90 {
		t.Fatal("not 4:1")
	}
	s.waiting[0] = nil
	for range 90 {
		s.take(1000)
	}
	if len(s.waiting[1]) != 0 {
		t.Fatal("bulk could not borrow")
	}
}

func TestQoSProbeLimit(t *testing.T) {
	cfg := utils.DefaultQoSConfig()
	cfg.Enabled = true
	q := newHTTPQoS("/", cfg)
	defer q.configure(utils.DefaultQoSConfig())
	now := time.Now()
	for _, user := range []string{"a", "a", "b", "c", "d", "e", "f", "g", "h", "i"} {
		q.chat(&qosPeer{user: user, probe: make(chan struct{}, 1)}, now)
	}
	q.flowMu.Lock()
	defer q.flowMu.Unlock()
	q.adjust(now, 1250000, &cfg)
	q.adjust(now.Add(qosTick), 1250000, &cfg)
	for i, p := range q.flow.peers {
		if p == nil || p.user != string(rune('a'+i)) || len(p.probe) != 1 {
			t.Fatal("unexpected peer", i)
		}
	}
}

func TestQoSSharePriority(t *testing.T) {
	cfg := utils.DefaultQoSConfig()
	cfg.Enabled, cfg.AssetConcurrency, cfg.AssetConcurrencyPerUser = true, 2, 1
	q := newHTTPQoS("/", cfg)
	first := q.acquire(asset, "a")
	borrowed := q.acquire(asset, "a")
	older := &httpLease{q: q, class: asset, user: "a", ready: make(chan struct{})}
	newer := &httpLease{q: q, class: asset, user: "b", ready: make(chan struct{})}
	q.waiting[asset] = []*httpLease{older, newer}
	borrowed.Close()
	select {
	case <-newer.ready:
	default:
		t.Fatal("borrower jumped ahead of user below share")
	}
	newer.Close()
	select {
	case <-older.ready:
	default:
		t.Fatal("unused slot not lent")
	}
	older.Close()
	first.Close()
}

func TestQoSBulkAndHotDisable(t *testing.T) {
	cfg := utils.DefaultQoSConfig()
	cfg.Enabled = true
	q := newHTTPQoS("/", cfg)
	driveCongestion(q, &cfg)
	l := &httpLease{class: asset}
	q.nextChunk(l, 1024)
	if q.flow.queue.next.IsZero() {
		t.Fatal("small asset entered the wrong budget")
	}
	l.sent = 256 * 1024
	until := time.Now().Add(time.Second)
	q.flow.queue.next = until
	done := make(chan struct{})
	go func() {
		q.nextChunk(l, 1024)
		close(done)
	}()
	for {
		q.flowMu.Lock()
		reserved := len(q.flow.queue.waiting[1]) == 1
		q.flowMu.Unlock()
		if reserved {
			break
		}
		if time.Now().After(until) {
			t.Fatal("large transfer did not reserve bulk budget")
		}
		time.Sleep(time.Millisecond)
	}
	cfg.Enabled = false
	q.configure(cfg)
	select {
	case <-done:
	case <-time.After(250 * time.Millisecond):
		t.Fatal("disable did not interrupt an outstanding bandwidth wait")
	}
	if q.flow.queue != nil || q.rate.Load() != 0 {
		t.Fatal("old reservations carried over after disable")
	}
}

func TestQoSIsolation(t *testing.T) {
	cfg := utils.DefaultQoSConfig()
	cfg.Enabled, cfg.AssetConcurrencyPerUser, cfg.AssetConcurrency = true, 1, 3
	q := newHTTPQoS("/", cfg)
	first := q.acquire(asset, "a")
	defer first.Close()
	borrowed := q.acquire(asset, "a")
	if borrowed == nil {
		t.Fatal("idle capacity unavailable")
	}
	defer borrowed.Close()
	other := q.acquire(asset, "b")
	defer other.Close()
	second := make(chan *httpLease, 1)
	go func() { second <- q.acquire(asset, "a") }()
	for _, class := range []trafficClass{framework, ordinary} {
		l := q.acquire(class, "b")
		if l == nil {
			t.Fatal("unrelated request blocked")
		}
		l.Close()
	}
	select {
	case <-second:
		t.Fatal("global limit bypassed")
	case <-time.After(30 * time.Millisecond):
	}
	cfg.Enabled = false
	q.configure(cfg)
	select {
	case l := <-second:
		if l == nil {
			t.Fatal("waiting request rejected")
		}
		l.Close()
	case <-time.After(time.Second):
		t.Fatal("disable did not wake waiter")
	}
}
