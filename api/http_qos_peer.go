package api

import (
	"crypto/rand"
	"time"
)

type qosPeer struct {
	user   string
	probe  chan struct{}
	active time.Time
	delay  time.Duration
	fresh  bool
	token  string
	sent   time.Time
	minima [5]struct {
		minute int64
		rtt    time.Duration
	}
}

func (p *qosPeer) requestProbe() {
	select {
	case p.probe <- struct{}{}:
	default:
	}
}

func (q *httpQoS) ping(p *qosPeer) []byte {
	if p == nil || !q.cfg.Load().Enabled {
		return nil
	}
	var token [12]byte
	_, _ = rand.Read(token[:])
	q.flowMu.Lock()
	defer q.flowMu.Unlock()
	now := time.Now()
	if p.token != "" && now.Sub(p.sent) < 2*time.Second {
		return nil
	}
	p.token, p.sent = string(token[:]), now
	return token[:]
}

func (q *httpQoS) pong(p *qosPeer, token string, now time.Time) {
	if p == nil || token == "" {
		return
	}
	q.flowMu.Lock()
	defer q.flowMu.Unlock()
	if token != p.token {
		return
	}
	p.token = ""
	rtt := now.Sub(p.sent)
	if rtt <= 0 || rtt >= 2*time.Second || !q.cfg.Load().Enabled {
		return
	}
	minute := now.Unix() / 60
	slot := &p.minima[minute%5]
	if slot.minute != minute || slot.rtt == 0 || rtt < slot.rtt {
		slot.minute, slot.rtt = minute, rtt
	}
	base := rtt
	for _, sample := range p.minima {
		if sample.minute > minute-5 && sample.rtt > 0 {
			base = min(base, sample.rtt)
		}
	}
	p.delay = max(p.delay, rtt-base)
	p.fresh = true
}

func (q *httpQoS) reportWrite(p *qosPeer, delay time.Duration) {
	if p == nil || !q.cfg.Load().Enabled {
		return
	}
	q.flowMu.Lock()
	p.delay = max(p.delay, delay)
	p.fresh = true
	q.flowMu.Unlock()
}

func (q *httpQoS) removePeer(p *qosPeer) {
	q.flowMu.Lock()
	defer q.flowMu.Unlock()
	for i, current := range q.flow.peers {
		if current == p {
			q.flow.peers[i] = nil
		}
	}
}
