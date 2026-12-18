package api

import (
	"testing"
	"time"

	"sealchat/utils"
)

func TestQoSBurstyLink(t *testing.T) {
	cfg := utils.DefaultQoSConfig()
	cfg.Enabled, cfg.BandwidthMbps = true, 3
	q := newHTTPQoS("/", cfg)
	now := time.Now()
	for i := range 2 {
		q.flow.peers[i] = &qosPeer{active: now}
	}
	for range 2 {
		q.adjust(now, 750000, &cfg)
		for _, p := range q.flow.peers[:2] {
			q.reportWrite(p, 120*time.Millisecond)
		}
		q.adjust(now.Add(qosTick), 0, &cfg)
		now = now.Add(2 * qosTick)
	}
	if rate := q.rate.Load(); rate == 0 || rate > 225000 {
		t.Fatalf("lost delayed feedback after a write burst: %d", rate)
	}
}

func TestQoSRecoveryDeadline(t *testing.T) {
	cfg := utils.DefaultQoSConfig()
	cfg.Enabled = true
	q := newHTTPQoS("/", cfg)
	q.setRate(125000)
	q.flow.lastTick = time.Now().Add(-qosTick)
	q.flow.lastSample = time.Now()
	q.flow.lastChat = time.Now().Add(-1900 * time.Millisecond)
	q.tick(q.cfg.Load())
	if q.rate.Load() != 0 {
		t.Fatal("next tick would miss the two-second deadline")
	}
}

func TestQoSLinkGuard(t *testing.T) {
	cfg := utils.DefaultQoSConfig()
	cfg.Enabled, cfg.BandwidthMbps = true, 3
	for _, bulk := range []bool{false, true} {
		q := newHTTPQoS("/", cfg)
		if bulk {
			l := &httpLease{q: q, sent: qosBulk, window: time.Now().Add(-120 * time.Millisecond)}
			l.recordBulk(32768)
		}
		now := time.Now()
		q.chat(&qosPeer{user: "a"}, now)
		if bulk {
			if q.rate.Load() != 37500 {
				t.Fatal("existing bulk write not interrupted")
			}
			q.flowMu.Lock()
			q.adjust(now.Add(qosTick), 37500, &cfg)
			q.adjust(now.Add(2*qosTick), 37500, &cfg)
			q.flowMu.Unlock()
			if q.rate.Load() != 262500 {
				t.Fatal("drain did not end after two ticks")
			}
		} else {
			l := &httpLease{class: asset}
			q.bytes.Store(20000)
			q.nextChunk(l, 1024)
			if q.rate.Load() != 0 {
				t.Fatal("light traffic was paced")
			}
			q.bytes.Store(80000)
			q.nextChunk(l, 1024)
			if q.rate.Load() != 318750 {
				t.Fatal("new download bypassed chat guard")
			}
		}
		q.configure(utils.DefaultQoSConfig())
		if q.chatting.Load() || q.rate.Load() != 0 {
			t.Fatal("stale chat guard after disable")
		}
	}
}
